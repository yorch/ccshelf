package launcher

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/testutil"
)

func TestDoctorWarnsAboutMisspelledSkills(t *testing.T) {
	h := newHarness(t)
	testutil.WriteFile(t, filepath.Join(h.cwd, ".claude", "skills", "legacy-helper", "SKILL.md"), "x")
	h.writeProfile("base", "name = \"base\"\n[skills]\noff = [\"legacy-helpr\", \"some-builtin\"]\n")
	h.writeProfile("child", "name = \"child\"\nextends = [\"base\"]\n")
	h.mustRun("dry-run", "child")
	wantErrText(t, h, []string{"Did you mean legacy-helper? To correct it, run: ccshelf edit base"}, []string{"some-builtin"})
	n := 0
	o := h.doctorJSON(0)
	for _, f := range o.Findings {
		if f.Code != "DOC122" {
			continue
		}
		n++
		if f.Severity != "warning" || f.Profile != "base" || !strings.Contains(f.Message, "Did you mean legacy-helper?") || f.Hint != "run: ccshelf edit base" {
			t.Errorf("finding %+v", f)
		}
	}
	if n != 1 || o.area("profiles") != "warn" {
		t.Errorf("%d findings, area %s, want 1 and warn", n, o.area("profiles"))
	}
}
