package launcher

import (
	"errors"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/ui"
)

const longGitError = `resolving tag "v1.1.0": git ls-remote failed: Warning: Permanently added 'x' to the list of known hosts. | ssh: Could not resolve hostname x: Name or service not known | fatal: Could not read from remote repository. | Please make sure you have the correct access rights | and the repository exists.`

func TestUnreachablePinSaysToTryAgainFirst(t *testing.T) {
	h, rem := pinHarness(t)
	before := h.readConfig()
	rem.asideErr = errors.New(longGitError)
	h.wantCode(2, pinArgs("--ref", "v1.1.0")...)
	wantErrText(t, h, []string{"git ls-remote failed: ssh: Could not resolve hostname x: Name or service not known. It uses", "whether the version exists"},
		[]string{"correct access rights", "known hosts", "re-run with --yes"})
	e := h.errb.String()
	if again, yes := strings.Index(e, "check the network"), strings.Index(e, "--yes"); again < 0 || yes < again {
		t.Errorf("the second try must come before --yes:\n%s", e)
	}
	h.prompt = ui.NewScripted(false)
	h.wantCode(1, pinArgs("--ref", "v1.1.0")...)
	h.wantErr("To check it, answer n. Then check the network")
	if h.readConfig() != before {
		t.Error("the file changed")
	}
}

func TestNewFromASharedProfileNamesTrust(t *testing.T) {
	h := newHarness(t)
	h.useOrg(h.exampleOrg())
	h.mustRun("new", "my-seo", "--from", "seo")
	wantErrText(t, h, []string{"ccshelf trust my-seo"}, []string{"ccshelf run my-seo"})
	if code := h.run("run", "my-seo"); code != ui.ExitTrust {
		t.Errorf("run exits %d, so the next step is wrong", code)
	}
	for _, args := range [][]string{{"new", "own"}, {"new", "child", "--from", "own"}} {
		h.mustRun(args...)
		wantErrText(t, h, []string{"ccshelf run " + args[1]}, []string{"ccshelf trust"})
		h.mustRun("run", args[1])
	}
}

func TestSourceRmNamesProfilesThatStopWorking(t *testing.T) {
	h, rem := pinHarness(t)
	h.writeProfile("own", "name = \"own\"\n")
	h.writeProfile("my-seo", "name = \"my-seo\"\nextends = [\"seo\"]\n")
	h.writeProfile("deep", "name = \"deep\"\nextends = [\"my-seo\"]\n")
	h.writeProfile("broken", "name = \"broken\"\nextends = [\"nope\"]\n")
	h.mustRun("config", "source", "rm", "1", "--yes")
	wantErrText(t, h, []string{"extend a profile of the source: deep, my-seo."}, []string{"own", "broken"})
	if got := rem.fetched(); len(got) != 0 {
		t.Errorf("network calls %v", got)
	}

	h.writeConfig(gitConf)
	for _, n := range []string{"my-seo", "deep"} {
		h.writeProfile(n, "name = \""+n+"\"\n")
	}
	h.mustRun("config", "source", "rm", "1", "--yes")
	wantErrText(t, h, nil, []string{"do not work"})
}
