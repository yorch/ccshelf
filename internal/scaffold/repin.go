package scaffold

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/yorch/ccshelf/internal/ui"
	semver "github.com/yorch/ccshelf/internal/update"
)

// PinSHAHint says which commit SHA to give as --ccshelf-ref. The action guide
// ("Which commit to pin" in action/README.md) is the full text.
const PinSHAHint = `Use the SHA of the commit "chore: pin checksums for <tag>" on main, not of the release commit: ` + PinSHAPage + ` lists these commits (see "Which commit to pin" in action/README.md of the ccshelf repository). If the list has no such commit for a tag, choose another version`

// PinSHAPage is the history of action/pins.txt, which lists those commits.
const PinSHAPage = "https://github.com/yorch/ccshelf/commits/main/action/pins.txt"

// workflowValues are the values that the generator writes into a workflow.
type workflowValues struct {
	Pin            pin
	Runner, Branch string
}

func (b *builder) renderWorkflow(name string, v workflowValues) ([]byte, error) {
	return b.renderTemplate(name+".yml.tmpl", v)
}

func (b *builder) renderTemplate(tmpl string, v workflowValues) ([]byte, error) {
	return render(tmpl, view{Pin: v.Pin, Comment: b.comment(v.Pin), Runner: v.Runner, Branch: v.Branch, ProfilesOnly: b.p.ProfilesOnly})
}

// The text of an existing workflow is untrusted. These patterns only find
// candidates. Every value must also pass the validator of its flag.
var (
	genSHARe     = regexp.MustCompile(`yorch/ccshelf/action@([0-9a-f]{40}) `)
	genVersionRe = regexp.MustCompile(`(?m)^ +version: (\S+)\r?$`)
	genRunnerRe  = regexp.MustCompile(`vars\.RUNNER_LABEL \|\| '([^'\r\n]*)' \}\}`)
	genBranchRe  = regexp.MustCompile(`(?m)^ +branches: \["([^"\r\n]*)"\]\r?$`)
)

// recognize reads the generator's values back from an existing workflow. ok is
// true only when the generator of this version or of an earlier release writes
// exactly these bytes for those values, with LF or CRLF line ends, so nobody
// edited anything else.
func (b *builder) recognize(name string, data []byte) (v workflowValues, isCRLF, ok bool) {
	first := func(re *regexp.Regexp) string {
		if m := re.FindSubmatch(data); m != nil {
			return string(m[1])
		}
		return ""
	}
	v = workflowValues{Pin: pin{SHA: first(genSHARe), Version: first(genVersionRe)}, Runner: first(genRunnerRe), Branch: first(genBranchRe)}
	if v.Branch == "" {
		v.Branch = b.p.branch() // validate.yml names no branch
	}
	if !shaRe.MatchString(v.Pin.SHA) || !ValidVersion(v.Pin.Version) || !ValidRunnerLabel(v.Runner) || !ValidBranch(v.Branch) {
		return workflowValues{}, false, false
	}
	v.Pin.NeedSHA, v.Pin.NeedVersion = v.Pin.SHA == zeroSHA, v.Pin.Version == unknownTag
	v.Pin.Pinned = !v.Pin.NeedSHA && !v.Pin.NeedVersion
	for _, tmpl := range workflowTemplates(name, b.p.ProfilesOnly) {
		gen, err := b.renderTemplate(tmpl, v)
		switch {
		case err != nil:
		case bytes.Equal(data, gen):
			return v, false, true
		case bytes.Equal(data, crlf(gen)):
			return v, true, true
		}
	}
	return workflowValues{}, false, false
}

// workflowTemplates lists the current template of a workflow and then its
// legacy templates. Each file in templates/legacy is a verbatim copy of a
// template that a release had, named <workflow>.<last release with it>.yml.tmpl.
// A re-pin recognizes the output of these templates and writes the current one.
//
// Before you change templates/validate.yml.tmpl or templates/catalog.yml.tmpl,
// copy the released file to templates/legacy. TestWorkflowTemplateHistory fails
// until you do. It also fails when a code change alters what a legacy template
// renders. Never edit a legacy file.
func workflowTemplates(name string, profilesOnly bool) []string {
	out := []string{name + ".yml.tmpl"}
	old, err := fs.Glob(templates, "templates/legacy/"+name+".*.yml.tmpl")
	if err != nil {
		return out // not reachable: the pattern is valid
	}
	for _, f := range old {
		// A template from before --profiles-only cannot be the source of a
		// profiles-only workflow.
		if data, err := templates.ReadFile(f); err == nil && (!profilesOnly || bytes.Contains(data, []byte(".ProfilesOnly"))) {
			out = append(out, strings.TrimPrefix(f, "templates/"))
		}
	}
	return out
}

// replaceableBackup returns the bytes of an existing <path>.bak that an
// overwrite of old may replace, or nil when there is none. ok is false when the
// backup can hold an edit that exists nowhere else.
func (b *builder) replaceableBackup(path string, old []byte) (bak []byte, ok bool) {
	bak, err := b.fs.ReadFile(path+BackupSuffix, maxReadSize)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, true
	case err != nil:
		return nil, false
	case bytes.Equal(bak, old):
		return bak, true
	}
	if name, isWorkflow := strings.CutPrefix(path, ".github/workflows/"); isWorkflow {
		_, _, ok = b.recognize(strings.TrimSuffix(name, ".yml"), bak)
	}
	return bak, ok
}

// repin turns the skip of an existing workflow into an overwrite when the run
// gives a complete pin and the file differs from the output of the generator
// only in the generator's own values. The new file always comes from the current
// template. This is the only change to an existing
// file without --force. The file keeps its runner label and branch unless a flag
// names others. Any other file stays as it is, with a note about its pin.
func (b *builder) repin(name string) {
	path := ".github/workflows/" + name + ".yml"
	if name == "release" || (b.p.CcshelfRef == "" && b.p.CcshelfVersion == "" && !b.p.Force) {
		return
	}
	i := slices.IndexFunc(b.plan.Entries, func(e Entry) bool { return e.Path == path })
	if i < 0 {
		return
	}
	e, pn := &b.plan.Entries[i], b.p.pin()
	if e.Action == ActionOverwrite { // --force
		if uses := findPins(e.Old); len(uses) > 0 {
			e.Reason += pinChange(uses[0].pin(), pn)
		}
		return
	}
	if e.Action != ActionSkip || b.p.Force {
		return
	}
	old, err := b.fs.ReadFile(path, maxReadSize)
	if err != nil {
		b.keepPin(path, "ccshelf did not read the file ("+ui.SanitizeLine(err.Error())+"). Set the pin in it by hand")
		return
	}
	was, isCRLF, ok := b.recognize(name, old)
	if !ok || !pn.Pinned {
		b.notePin(path, old, pn)
		return
	}
	next := workflowValues{pn, was.Runner, was.Branch}
	if b.p.RunnerLabel != "" {
		next.Runner = b.p.RunnerLabel
	}
	if b.p.DefaultBranch != "" && b.p.BranchSource == "" {
		next.Branch = b.p.DefaultBranch
	}
	if next == was {
		if e.Reason != "up to date" {
			e.Reason = "exists; left alone, the pin is up to date"
		}
		return
	}
	want, err := b.renderWorkflow(name, next)
	if err != nil {
		return
	}
	if isCRLF {
		want = crlf(want)
	}
	bak, ok := b.replaceableBackup(path, old)
	if !ok {
		e.Action, e.Reason = actionConflict, backupConflict(path)
		return
	}
	fi, err := b.fs.Lstat(path)
	if err != nil {
		return
	}
	e.Action, e.Content, e.Old, e.OldMode, e.OldBackup = ActionOverwrite, want, old, fi.Mode().Perm(), bak
	e.Reason = "nobody edited it since catalog init wrote it. It saves the old file as " + path + BackupSuffix + pinChange(was.Pin, pn)
}

// pinChange describes a change of the pin for the plan. It names a downgrade.
func pinChange(from, to pin) string {
	if from.SHA == to.SHA && from.Version == to.Version {
		return ""
	}
	s := ". The ccshelf pin changes from " + from.String() + " to " + to.String()
	if from.NeedVersion || to.NeedVersion || from.Version == to.Version {
		return s
	}
	a, aerr := semver.ParseVersion(from.Version)
	z, zerr := semver.ParseVersion(to.Version)
	switch {
	case aerr != nil || zerr != nil:
		return s + ". ccshelf cannot tell which version is newer"
	case z.Compare(a) < 0:
		return s + ". This is a DOWNGRADE to an older version"
	}
	return s
}

// String describes a pin with values that passed their validators only.
func (p pin) String() string {
	if p.SHA == zeroSHA && p.Version == unknownTag {
		return "the placeholder"
	}
	v, sha := p.Version, "commit "
	switch {
	case v == "":
		v = "an unreadable version"
	case p.NeedVersion:
		v = "no version"
	}
	switch p.SHA {
	case "":
		sha = "no full commit SHA"
	case zeroSHA:
		sha = "the placeholder SHA"
	default:
		sha += p.SHA
	}
	return v + " (" + sha + ")"
}

// usedPin is one use of the ccshelf action in a workflow. An empty SHA or
// Version means that the value is absent or not valid.
type usedPin struct {
	SHA, Version string
	Lines        []int // the uses line and the version line, 1-based
}

func (u usedPin) pin() pin {
	return pin{SHA: u.SHA, Version: u.Version, NeedSHA: u.SHA == zeroSHA, NeedVersion: u.Version == unknownTag}
}

var (
	// The action can come from a mirror, so the owner and the name can differ.
	usesRe       = regexp.MustCompile(`^\s*(?:-\s+)?uses:\s*["']?[^\s"'#@]*ccshelf[^\s"'#@]*@([^\s"'#]+)`)
	stepRe       = regexp.MustCompile(`^\s*-\s`)
	useVersionRe = regexp.MustCompile(`^\s*version:\s*["']?([^\s"'#]+)`)
)

// findPins lists the uses of the ccshelf action in a workflow that a person may
// have edited. It reads lines, not YAML: the result is only for messages.
func findPins(data []byte) []usedPin {
	var out []usedPin
	open := false // inside a step that uses the action
	for i, l := range strings.Split(string(data), "\n") {
		if m := usesRe.FindStringSubmatch(l); m != nil {
			u := usedPin{Lines: []int{i + 1}}
			if shaRe.MatchString(m[1]) {
				u.SHA = m[1]
			}
			out, open = append(out, u), true
			continue
		}
		if stepRe.MatchString(l) {
			open = false
		}
		if m := useVersionRe.FindStringSubmatch(l); m != nil && open {
			u := &out[len(out)-1]
			u.Lines = append(u.Lines, i+1)
			if ValidVersion(m[1]) {
				u.Version = m[1]
			}
			open = false
		}
	}
	return out
}

// Limits of the lists in a note.
const (
	maxNotePins  = 3
	maxNoteLines = 20
)

// notePin says that the workflow at path keeps its pin, when that pin differs
// from the requested one.
func (b *builder) notePin(path string, data []byte, pn pin) {
	uses := findPins(data)
	if len(uses) == 0 {
		if bytes.Contains(data, []byte("ccshelf")) {
			b.keepPin(path, "ccshelf found no use of its action in the file. Set the version in it by hand")
		}
		return
	}
	var pins, lines []string
	same := true
	for _, u := range uses {
		same = same && (pn.NeedSHA || u.SHA == pn.SHA) && (pn.NeedVersion || u.Version == pn.Version)
		if s := u.pin().String(); !slices.Contains(pins, s) {
			pins = append(pins, s)
		}
		for _, l := range u.Lines {
			lines = append(lines, strconv.Itoa(l))
		}
	}
	if same {
		return
	}
	has := "It has " + capped(pins, maxNotePins, " and ") + ". "
	if !pn.Pinned {
		b.keepPin(path, has+"A new pin needs both --ccshelf-ref with a full commit SHA and --ccshelf-version")
		return
	}
	b.keepPin(path, has+"The file is not exactly what this or an earlier release of ccshelf writes: somebody edited it, or a newer version of ccshelf wrote it. To change the pin by hand, set the commit SHA, its comment and the version to "+pn.String()+" in these lines: "+capped(lines, maxNoteLines, ", "))
}

func (b *builder) keepPin(path, why string) {
	b.plan.PinKeptFiles = append(b.plan.PinKeptFiles, path)
	b.note("the ccshelf pin in %s was NOT changed. %s", path, why)
}

func capped(s []string, limit int, sep string) string {
	if len(s) <= limit {
		return strings.Join(s, sep)
	}
	return strings.Join(s[:limit], sep) + fmt.Sprintf(" and %d more", len(s)-limit)
}

func crlf(data []byte) []byte { return bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n")) }
