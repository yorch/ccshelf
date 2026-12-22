package scaffold

import (
	"strings"
	"testing"
)

const validatePath = ".github/workflows/validate.yml"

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

func TestRepinLeavesAnotherPin(t *testing.T) {
	m := newMem(nil)
	applyPlan(t, m, baseParams())
	old := readMem(t, m, validatePath)
	p := baseParams()
	p.CcshelfRef = strings.Repeat("d", 40)
	plan := applyPlan(t, m, p)
	if e := entryOf(t, plan, validatePath); e.Action != ActionSkip || readMem(t, m, validatePath) != old {
		t.Errorf("a pinned workflow changed without --force: %s", e.Action)
	}
	p.Force = true
	plan = applyPlan(t, m, p)
	if e := entryOf(t, plan, validatePath); e.Action != ActionOverwrite {
		t.Errorf("--force: %s", e.Action)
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
