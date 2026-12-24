package scaffold

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
)

const (
	validatePath = ".github/workflows/validate.yml"
	catalogPath  = ".github/workflows/catalog.yml"
)

var shaA, shaD = strings.Repeat("a", 40), strings.Repeat("d", 40)

// initUnpinned writes a repo whose workflows have the placeholder pin.
func initUnpinned(t *testing.T) *memFS {
	t.Helper()
	m := newMem(nil)
	p := baseParams()
	p.CcshelfRef, p.CcshelfVersion = "", ""
	applyPlan(t, m, p)
	return m
}

func applyPlan(t *testing.T, m *memFS, p Params) *Plan {
	t.Helper()
	plan, err := Build(m, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(m, plan, ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	return plan
}

func readMem(t *testing.T, m *memFS, path string) string {
	t.Helper()
	b, err := m.ReadFile(path, maxReadSize)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRepinPristineWorkflow(t *testing.T) {
	for _, tc := range []struct{ name, eol, ref, ver string }{
		{"lf", "\n", "", ""},
		{"crlf", "\r\n", "", ""},
		{"first run had only the version", "\n", "", "v0.0.9"},
		{"first run had only the sha", "\n", strings.Repeat("c", 40), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMem(nil)
			p := baseParams()
			p.CcshelfRef, p.CcshelfVersion = tc.ref, tc.ver
			applyPlan(t, m, p)
			old := strings.ReplaceAll(readMem(t, m, validatePath), "\n", tc.eol)
			m.put(validatePath, old)

			want := baseParams()
			plan := applyPlan(t, m, want)
			e := entryOf(t, plan, validatePath)
			if e.Action != ActionOverwrite {
				t.Fatalf("action %s (%s), want overwrite", e.Action, e.Reason)
			}
			got := readMem(t, m, validatePath)
			if !strings.Contains(got, "action@"+want.CcshelfRef) || strings.Contains(got, "Refuse to run") {
				t.Errorf("not pinned:\n%s", got)
			}
			if crlfs := strings.Count(got, "\r\n"); (tc.eol == "\r\n") != (crlfs == strings.Count(got, "\n")) {
				t.Errorf("line ends changed: %d CRLF", crlfs)
			}
			if readMem(t, m, validatePath+BackupSuffix) != old {
				t.Error("no backup of the old file")
			}
			if len(plan.UnpinnedFiles) != 0 || len(plan.Todos) != 0 {
				t.Errorf("unpinned %v, todos %v", plan.UnpinnedFiles, plan.Todos)
			}
		})
	}
}

func TestRepinLeavesEditedWorkflow(t *testing.T) {
	m := initUnpinned(t)
	edited := readMem(t, m, validatePath) + "# mine\n"
	m.put(validatePath, edited)
	plan := applyPlan(t, m, baseParams())
	if e := entryOf(t, plan, validatePath); e.Action != ActionSkip {
		t.Errorf("action %s", e.Action)
	}
	if readMem(t, m, validatePath) != edited {
		t.Error("an edited workflow changed")
	}
	if n := strings.Join(plan.Notes, "\n"); !strings.Contains(n, validatePath) || !strings.Contains(n, "by hand") {
		t.Errorf("notes = %s", n)
	}
	todo := strings.Join(plan.Todos, "\n")
	if !strings.Contains(todo, "edit the file") || strings.Contains(todo, "run catalog init again") {
		t.Errorf("todos = %s", todo)
	}
}

// pinParams are baseParams with another pin.
func pinParams(digit, version string) Params {
	p := baseParams()
	p.CcshelfRef, p.CcshelfVersion = strings.Repeat(digit, 40), version
	return p
}

func TestRepinReplacesAnotherPin(t *testing.T) {
	for _, tc := range []struct {
		name, version, eol string
		downgrade          bool
	}{
		{"upgrade", "v0.10.0", "\n", false},
		{"upgrade crlf", "v0.10.0", "\r\n", false},
		{"downgrade", "v0.0.9", "\n", true},
		{"downgrade to a pre-release", "v0.1.0-rc.1", "\n", true},
		{"same version, another commit", "v0.1.0", "\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMem(nil)
			first := baseParams()
			first.RunnerLabel, first.DefaultBranch = "linux-runners", "trunk"
			applyPlan(t, m, first)
			for _, f := range []string{validatePath, catalogPath} {
				m.put(f, strings.ReplaceAll(readMem(t, m, f), "\n", tc.eol))
			}
			next := pinParams("d", tc.version)
			next.DefaultBranch, next.BranchSource = "feature", "HEAD" // detected, not given
			plan := applyPlan(t, m, next)
			for _, f := range []string{validatePath, catalogPath} {
				e := entryOf(t, plan, f)
				if e.Action != ActionOverwrite || !strings.Contains(e.Reason, "from v0.1.0 (commit "+shaA+") to "+tc.version+" (commit "+shaD+")") {
					t.Fatalf("%s: %s (%s)", f, e.Action, e.Reason)
				}
				if strings.Contains(e.Reason, "DOWNGRADE") != tc.downgrade {
					t.Errorf("%s: downgrade not reported right: %s", f, e.Reason)
				}
				got := readMem(t, m, f)
				if strings.Contains(got, first.CcshelfRef) || !strings.Contains(got, "action@"+next.CcshelfRef+" # "+tc.version) || !strings.Contains(got, "'linux-runners'") {
					t.Errorf("%s:\n%s", f, got)
				}
				if tc.eol == "\r\n" && strings.Count(got, "\r\n") != strings.Count(got, "\n") {
					t.Errorf("%s: line ends changed", f)
				}
			}
			if !strings.Contains(readMem(t, m, catalogPath), `branches: ["trunk"]`) {
				t.Error("a detected branch replaced the branch of the file")
			}
			if len(plan.PinKeptFiles) != 0 {
				t.Errorf("kept %v", plan.PinKeptFiles)
			}
			// The same run again changes nothing.
			if again, err := Build(m, next); err != nil || again.Changes() || len(again.PinKeptFiles) != 0 {
				t.Errorf("second run: %v %+v", err, again)
			}
		})
	}
}

// legacyOutput renders a released workflow template.
func legacyOutput(t *testing.T, tmpl string, p Params) string {
	t.Helper()
	b := &builder{p: &p}
	data, err := b.renderTemplate(tmpl, workflowValues{p.pin(), p.runner(), p.branch()})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Every released template counts as unedited, and the new file comes from the
// current template.
func TestRepinRewritesWorkflowsOfEarlierReleases(t *testing.T) {
	placeholder, onlyVersion, pinned := baseParams(), baseParams(), baseParams()
	placeholder.CcshelfRef, placeholder.CcshelfVersion = "", ""
	onlyVersion.CcshelfRef = ""
	for state, was := range map[string]Params{"placeholder": placeholder, "version only": onlyVersion, "pinned": pinned} {
		for _, profilesOnly := range []bool{false, true} {
			was.RunnerLabel = "linux-runners"
			next := pinParams("d", "v0.12.0")
			was.ProfilesOnly, next.ProfilesOnly = profilesOnly, profilesOnly
			if profilesOnly {
				was.MarketplaceName, next.MarketplaceName = "", ""
			}
			names := []string{"validate", "catalog"}
			if profilesOnly {
				names = names[:1]
			}
			for _, name := range names {
				tmpls := workflowTemplates(name, profilesOnly)
				if len(tmpls) < 2 {
					t.Fatalf("no legacy template of %s", name)
				}
				for _, tmpl := range tmpls {
					for _, eol := range []string{"\n", "\r\n"} {
						m := newMem(nil)
						applyPlan(t, m, was)
						f := ".github/workflows/" + name + ".yml"
						old := strings.ReplaceAll(legacyOutput(t, tmpl, was), "\n", eol)
						m.put(f, old)
						plan := applyPlan(t, m, next)
						want := next
						want.RunnerLabel = was.RunnerLabel
						if got := readMem(t, m, f); got != strings.ReplaceAll(legacyOutput(t, name+".yml.tmpl", want), "\n", eol) {
							t.Errorf("%s %s profilesOnly=%v eol=%q: %s\n%v", state, tmpl, profilesOnly, eol, entryOf(t, plan, f).Reason, plan.Notes)
						}
						// One edited byte is enough to leave the file alone.
						m.put(f, old+" ")
						if err := m.Remove(f + BackupSuffix); err != nil {
							t.Fatal(err)
						}
						if plan = applyPlan(t, m, next); len(plan.PinKeptFiles) != 1 || readMem(t, m, f) != old+" " {
							t.Errorf("%s: an edited file changed", tmpl)
						}
					}
				}
			}
		}
	}
}

// A run with the pin that an older file already has changes nothing.
func TestSamePinKeepsAnOlderTemplate(t *testing.T) {
	m := newMem(nil)
	applyPlan(t, m, baseParams())
	m.put(validatePath, legacyOutput(t, "legacy/validate.v0.11.2.yml.tmpl", baseParams()))
	plan, err := Build(m, baseParams())
	if err != nil || plan.Changes() || len(plan.PinKeptFiles) != 0 {
		t.Errorf("%v %+v", err, plan)
	}
}

// TestWorkflowTemplateHistory guards the recognition of released workflows. The
// lists hold a digest of the output of each template, oldest first and the
// current one last.
//
// It fails after a change of a workflow template (or of code that alters its
// output). Then do this:
//  1. Copy the template of the last release to
//     templates/legacy/<workflow>.<release>.yml.tmpl, and never edit it.
//  2. Append the new digest. Replace the last digest only when no release had
//     that output.
func TestWorkflowTemplateHistory(t *testing.T) {
	history := map[string][]struct{ tmpl, sum string }{
		"validate": {
			{"legacy/validate.v0.5.0.yml.tmpl", "ccfc23477080b30d"},
			{"legacy/validate.v0.6.0.yml.tmpl", "df073e473c214e8b"},
			{"legacy/validate.v0.11.0.yml.tmpl", "fb0f34eec56d7eea"},
			{"legacy/validate.v0.11.2.yml.tmpl", "5a420b0b57540237"},
			{"validate.yml.tmpl", "018f7789a8252486"},
		},
		"catalog": {
			{"legacy/catalog.v0.6.0.yml.tmpl", "b9954ae5ccbc942e"},
			{"catalog.yml.tmpl", "48917060b40792d6"}, // since v0.7.0
		},
	}
	for name, entries := range history {
		if got := workflowTemplates(name, false); len(got) != len(entries) {
			t.Errorf("%s: templates %v, but the history has %d", name, got, len(entries))
		}
		for _, e := range entries {
			h := sha256.New()
			for _, version := range []string{"", "v0.1.0"} {
				for _, ref := range []string{"", shaA} {
					for _, profilesOnly := range []bool{false, true} {
						h.Write([]byte(legacyOutput(t, e.tmpl, Params{CcshelfRef: ref, CcshelfVersion: version, ProfilesOnly: profilesOnly})))
					}
				}
			}
			if sum := hex.EncodeToString(h.Sum(nil))[:16]; sum != e.sum {
				t.Errorf("%s renders another text (digest %s, want %s). If a release had the old text, keep a copy in templates/legacy: see the comment of this test", e.tmpl, sum, e.sum)
			}
		}
	}
}

// --force replaces a backup only when it holds no edit.
func TestForceAfterARepin(t *testing.T) {
	m := initUnpinned(t)
	applyPlan(t, m, baseParams())
	const edited = "name: mine\n"
	m.put(validatePath, edited)
	p := baseParams()
	p.Force = true
	applyPlan(t, m, p)
	if readMem(t, m, validatePath+BackupSuffix) != edited || readMem(t, m, validatePath) == edited {
		t.Error("--force did not replace the file and save the edit")
	}
	// The same bytes in both files: nothing can be lost.
	m.put(validatePath, edited)
	applyPlan(t, m, p)
	m.put(validatePath, "name: other\n")
	if _, err := Build(m, p); err == nil || !strings.Contains(err.Error(), "can hold your edits") {
		t.Errorf("an edited backup must stop --force: %v", err)
	}
}

func TestRepinAppliesGivenRunnerAndBranch(t *testing.T) {
	m := newMem(nil)
	applyPlan(t, m, baseParams())
	p := pinParams("d", "v0.2.0")
	p.RunnerLabel, p.DefaultBranch = "big", "trunk"
	applyPlan(t, m, p)
	if s := readMem(t, m, catalogPath); !strings.Contains(s, "'big'") || !strings.Contains(s, `["trunk"]`) {
		t.Errorf("flags ignored:\n%s", s)
	}
}

// Placeholder, first pin, second pin: the backup of the first re-pin is an
// unedited workflow too, so it does not stop the second. Another backup does.
func TestRepinTwiceReplacesItsOwnBackup(t *testing.T) {
	m := initUnpinned(t)
	applyPlan(t, m, baseParams())
	one := readMem(t, m, validatePath)
	applyPlan(t, m, pinParams("d", "v0.2.0"))
	if readMem(t, m, validatePath+BackupSuffix) != one {
		t.Error("the backup is not the previous file")
	}
	m.put(validatePath+BackupSuffix, "mine\n")
	if _, err := Build(m, pinParams("e", "v0.3.0")); err == nil || !strings.Contains(err.Error(), BackupSuffix) {
		t.Errorf("err = %v", err)
	}
	// A backup that changes after the plan is not replaced.
	m.put(validatePath+BackupSuffix, one)
	plan, err := Build(m, pinParams("e", "v0.3.0"))
	if err != nil {
		t.Fatal(err)
	}
	m.put(validatePath+BackupSuffix, "mine\n")
	if _, err := Apply(m, plan, ApplyOptions{}); err == nil || readMem(t, m, validatePath+BackupSuffix) != "mine\n" {
		t.Errorf("err = %v", err)
	}
}

func TestRepinSaysThatAnEditedFileKeepsItsPin(t *testing.T) {
	sha := baseParams().CcshelfRef
	for _, tc := range []struct{ name, old, new, want string }{
		{"added comment", "name: validate\n", "name: validate\n# mine\n", "It has v0.1.0 (commit " + shaA + "). "},
		{"other lint flags", "args: lint --format github", "args: lint --strict", "It has v0.1.0 (commit " + shaA + "). "},
		{"mirror", "yorch/ccshelf/action@", "platform/ccshelf-action/action@", "It has v0.1.0 (commit " + shaA + "). "},
		{"tag as ref", "@" + sha, "@v0.1.0", "It has v0.1.0 (no full commit SHA). "},
		{"hostile version", "version: v0.1.0", "version: v0.1.0\x1b[31m$(id)", "It has an unreadable version (commit " + shaA + "). "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMem(nil)
			applyPlan(t, m, baseParams())
			edited := strings.ReplaceAll(readMem(t, m, validatePath), tc.old, tc.new)
			m.put(validatePath, edited)
			plan := applyPlan(t, m, pinParams("d", "v0.2.0"))
			if e := entryOf(t, plan, validatePath); e.Action != ActionSkip || readMem(t, m, validatePath) != edited {
				t.Fatalf("an edited workflow changed: %s", e.Action)
			}
			if len(plan.PinKeptFiles) != 1 || plan.PinKeptFiles[0] != validatePath {
				t.Errorf("kept = %v", plan.PinKeptFiles)
			}
			var lines []string
			for i, l := range strings.Split(edited, "\n") {
				if strings.Contains(l, "ccshelf/action@") || strings.Contains(l, "ccshelf-action/action@") || strings.HasPrefix(l, "          version:") {
					lines = append(lines, strconv.Itoa(i+1))
				}
			}
			n := strings.Join(plan.Notes, "\n")
			for _, want := range []string{validatePath + " was NOT changed", tc.want, "to v0.2.0 (commit " + shaD + ") in these lines: " + strings.Join(lines, ", ")} {
				if !strings.Contains(n, want) {
					t.Errorf("no %q in notes:\n%s", want, n)
				}
			}
			if strings.Contains(n, "$(id)") {
				t.Errorf("untrusted text in notes: %q", n)
			}
		})
	}
}

func TestIncompletePinOnAPinnedWorkflow(t *testing.T) {
	m := newMem(nil)
	applyPlan(t, m, baseParams())
	p := Params{CcshelfRef: "v0.2.0"}
	plan, err := Build(m, p)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Join(plan.Notes, "\n"); plan.Changes() || len(plan.PinKeptFiles) != 2 || !strings.Contains(n, "needs both --ccshelf-ref") {
		t.Errorf("kept %v, notes %s", plan.PinKeptFiles, n)
	}
}

func TestForceReportsADowngrade(t *testing.T) {
	m := newMem(nil)
	applyPlan(t, m, baseParams())
	p := pinParams("d", "v0.0.9")
	p.Force = true
	plan := applyPlan(t, m, p)
	if e := entryOf(t, plan, validatePath); e.Action != ActionOverwrite || !strings.Contains(e.Reason, "DOWNGRADE") {
		t.Errorf("%s (%s)", e.Action, e.Reason)
	}
}

func TestUnpinnedExistingWorkflowLeavesATodo(t *testing.T) {
	m := initUnpinned(t)
	plan, err := Build(m, Params{})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.UnpinnedFiles) != 2 || !strings.Contains(strings.Join(plan.Todos, "\n"), "--ccshelf-ref") {
		t.Errorf("unpinned %v, todos %v", plan.UnpinnedFiles, plan.Todos)
	}
}

func TestForceNeverResetsASidecar(t *testing.T) {
	m := newMem(map[string]string{"plugins/a/.claude-plugin/plugin.json": `{"name":"a"}`})
	applyPlan(t, m, baseParams())
	const path = "catalog/plugins/a.toml"
	m.put(path, "owner = \"@acme/a\"\nstatus = \"active\"\n")
	p := baseParams()
	p.Force = true
	plan := applyPlan(t, m, p)
	if e := entryOf(t, plan, path); e.Action != ActionSkip {
		t.Errorf("--force plans %s for a sidecar", e.Action)
	}
	if !strings.Contains(readMem(t, m, path), "active") {
		t.Error("the sidecar was reset")
	}
}

func TestAttributesCatchAllGoesToTheTop(t *testing.T) {
	m := newMem(map[string]string{".gitattributes": "*.bat text eol=crlf\n"})
	plan, err := Build(m, baseParams())
	if err != nil {
		t.Fatal(err)
	}
	s := string(entryOf(t, plan, ".gitattributes").Suggestion)
	if !strings.Contains(s, "at the TOP") || !strings.Contains(s, "\n#   * text=auto eol=lf\n") || strings.Contains(s, "\n* text=auto") {
		t.Errorf("suggestion:\n%s", s)
	}
}

func TestNoteForForeignWorkflow(t *testing.T) {
	m := newMem(map[string]string{validatePath: "name: validate\non: [push]\n"})
	plan, err := Build(m, baseParams())
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Join(plan.Notes, "\n"); !strings.Contains(n, validatePath) || !strings.Contains(n, "ccshelf lint") {
		t.Errorf("notes = %s", n)
	}
}

func TestReadmeOfAPinnedRepo(t *testing.T) {
	for _, profilesOnly := range []bool{false, true} {
		p := baseParams()
		if p.ProfilesOnly = profilesOnly; profilesOnly {
			p.MarketplaceName = ""
		}
		plan, err := Build(Empty(), p)
		if err != nil {
			t.Fatal(err)
		}
		if s := string(entryOf(t, plan, "README.md").Content); strings.Contains(s, "all-zero") || !strings.Contains(s, "ccshelf is pinned") {
			t.Errorf("profilesOnly=%v:\n%s", profilesOnly, s)
		}
	}
}

func TestWithinFoldsCaseForDescendants(t *testing.T) {
	old := foldCase
	t.Cleanup(func() { foldCase = old })
	foldCase = true
	if !within("/Home/u/.CLAUDE/org", "/home/u/.claude") {
		t.Error("a differently cased descendant is not inside")
	}
}
