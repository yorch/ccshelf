package orgcmd

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/doctor"
	"github.com/yorch/ccshelf/internal/policy"
)

// provider returns a CatalogProvider that serves dir, counting its calls.
func provider(dir string, err error, calls *int) clicore.CatalogProvider {
	return func(context.Context, *clicore.Context) (*clicore.CatalogData, error) {
		*calls++
		if err != nil {
			return nil, err
		}
		return &clicore.CatalogData{Root: dir, Source: "git https://example.com/acme/data.git at 1a2b3c4d5e6f"}, nil
	}
}

func TestSearchAndRecommendUseTheConfiguredSourceOutsideAnOrgRepo(t *testing.T) {
	org := copyExample(t)
	h := newHarness(t, "") // no --root; the working directory is an empty directory
	calls := 0
	h.catalog = provider(org, nil, &calls)

	r := h.run("search", "seo")
	if r.code != 0 || !strings.Contains(r.out, "seo-tools") {
		t.Fatalf("search: %d\n%s\n%s", r.code, r.out, r.err)
	}
	if !strings.Contains(r.err, "reading the cached catalog of git https://example.com/acme/data.git at 1a2b3c4d5e6f") {
		t.Errorf("no note about the source:\n%s", r.err)
	}
	_, data := decode(t, h.run("--json", "search", "seo").out)
	if data["source"] == "" || data["source"] == nil {
		t.Errorf("JSON carries no source: %v", data)
	}
	if j := h.run("--json", "search", "seo"); strings.Contains(j.err, "note:") {
		t.Errorf("a note in JSON mode: %s", j.err)
	}

	dir := project(t)
	rr := h.run("recommend", "--dir", dir)
	if rr.code != 0 || !strings.Contains(rr.out, "sre-kit@acme") {
		t.Fatalf("recommend: %d\n%s\n%s", rr.code, rr.out, rr.err)
	}
	if calls == 0 {
		t.Error("the provider was never asked")
	}
}

func TestCatalogCommandsPreferTheWorkingDirectoryAndExplicitRoot(t *testing.T) {
	org := copyExample(t)
	calls := 0
	// The working directory is an org repo: the provider is not consulted.
	h := newHarness(t, "")
	h.cwd = org
	h.catalog = provider(t.TempDir(), nil, &calls)
	if r := h.run("search", "seo"); r.code != 0 || calls != 0 || strings.Contains(r.err, "note:") {
		t.Errorf("cwd repo: code %d calls %d\n%s", r.code, calls, r.err)
	}
	// An explicit --root that is not an org repo fails; no fallback.
	h = newHarness(t, t.TempDir())
	h.catalog = provider(org, nil, &calls)
	if r := h.run("search", "seo"); r.code != 1 || calls != 0 {
		t.Errorf("explicit root: code %d calls %d\n%s", r.code, calls, r.err)
	}
}

func TestCatalogCommandsWithNothingAvailableSayWhatToDo(t *testing.T) {
	for name, prov := range map[string]clicore.CatalogProvider{
		"no provider": nil,
		"no catalog":  provider("", clicore.ErrNoCatalog, new(int)),
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "")
			h.catalog = prov
			for _, args := range [][]string{{"search", "seo"}, {"recommend", "--dir", t.TempDir()}} {
				r := h.run(args...)
				if r.code != 1 || !strings.Contains(r.err, "not an org data repo") || !strings.Contains(r.err, "--root") {
					t.Errorf("%v: code %d\n%s", args, r.code, r.err)
				}
				if prov != nil && !strings.Contains(r.err, "git source") {
					t.Errorf("%v: no hint about the git source:\n%s", args, r.err)
				}
			}
		})
	}
	// A provider that fails for another reason is reported, not hidden.
	h := newHarness(t, "")
	h.catalog = provider("", errors.New("configuration is broken"), new(int))
	if r := h.run("search", "seo"); r.code != 1 || !strings.Contains(r.err, "configuration is broken") {
		t.Errorf("provider error: %d\n%s", r.code, r.err)
	}
}

func TestDoctorPolicyRunsOutsideAnOrgRepo(t *testing.T) {
	// The launcher package tests the real setup check. This one has only a policy.
	setup := func(pol *policy.Policy) clicore.SetupProvider {
		return func(context.Context, *clicore.Context) (*clicore.SetupData, error) {
			return &clicore.SetupData{Report: &doctor.SetupReport{}, Policy: pol, Matrix: policy.Evaluate(pol, nil)}, nil
		}
	}
	h := newHarness(t, "")
	h.setup = setup(&policy.Policy{ManagedSourcesBehavior: "first-wins"})
	r := h.run("doctor", "--policy")
	if r.code != 0 || !strings.Contains(r.out, "capability matrix") {
		t.Fatalf("code %d\n%s\n%s", r.code, r.out, r.err)
	}
	if !strings.HasPrefix(r.out, "Checking the setup of this machine") {
		t.Errorf("the first line does not name the mode:\n%s", r.out)
	}
	j := h.run("--json", "doctor", "--policy")
	_, data := decode(t, j.out)
	if j.code != 0 || data["capabilities"] == nil {
		t.Fatalf("json: %d %v\n%s", j.code, data, j.err)
	}
	// An unreadable policy is still reported, and --strict still exits 3.
	h.setup = setup(&policy.Policy{Unreadable: true, Unknown: []string{"managed-settings.json: permission denied"}})
	if r := h.run("doctor", "--policy", "--strict"); r.code != 3 || !strings.Contains(r.out, "POL001") {
		t.Errorf("strict: %d\n%s", r.code, r.out)
	}
	// Without --policy, the same check runs, without the matrix.
	if r := h.run("doctor"); r.code != 0 || !strings.HasPrefix(r.out, "Checking the setup") || strings.Contains(r.out, "capability matrix") {
		t.Errorf("no --policy: %d\n%s%s", r.code, r.out, r.err)
	}
	// An explicit --root that is not an org data repo is still an error.
	h2 := newHarness(t, t.TempDir())
	h2.setup = h.setup
	if r := h2.run("doctor", "--policy"); r.code != 1 || !strings.Contains(r.err, "--setup works anywhere") {
		t.Errorf("explicit --root: %d\n%s", r.code, r.err)
	}
}

func TestDoctorModeSelection(t *testing.T) {
	calls := 0
	setup := func(context.Context, *clicore.Context) (*clicore.SetupData, error) {
		calls++
		return &clicore.SetupData{Report: &doctor.SetupReport{}}, nil
	}
	org := newHarness(t, "")
	org.setup = setup
	write(t, org.cwd, ".claude-plugin/marketplace.json", `{"name":"acme","owner":{"name":"x"},"plugins":[]}`)
	r := org.run("doctor")
	if calls != 0 || !strings.HasPrefix(r.err, "note: checking the org data repo ") || !strings.Contains(r.err, "ccshelf doctor --setup") {
		t.Errorf("org repo: calls %d code %d\n%s%s", calls, r.code, r.out, r.err)
	}
	_, data := decode(t, org.run("--json", "doctor").out)
	if data["mode"] != "org" || data["setup"] != nil {
		t.Errorf("org JSON: %v", data)
	}
	if r := org.run("doctor", "--setup"); r.code != 0 || calls != 1 {
		t.Errorf("--setup in an org repo: calls %d code %d\n%s", calls, r.code, r.err)
	}
	calls = 0
	for name, args := range map[string][]string{
		"root":  {"doctor", "--setup", "--root", org.cwd},
		"usage": {"doctor", "--setup", "--usage-file", "x"},
	} {
		h := newHarness(t, "")
		h.setup = setup
		if r := h.run(args...); r.code != 2 || calls != 0 {
			t.Errorf("%s: code %d calls %d\n%s", name, r.code, calls, r.err)
		}
	}
	// A broken org data repo and an org-only flag keep the org error.
	broken := newHarness(t, "")
	broken.setup = setup
	write(t, broken.cwd, ".claude-plugin/marketplace.json", `{`)
	if r := broken.run("doctor"); r.code != 1 || calls != 0 {
		t.Errorf("broken org repo: code %d calls %d", r.code, calls)
	}
	plain := newHarness(t, "")
	plain.setup = setup
	if r := plain.run("doctor", "--skills-dir", t.TempDir()); r.code != 1 || calls != 0 {
		t.Errorf("org-only flag outside a repo: code %d calls %d", r.code, calls)
	}
}
