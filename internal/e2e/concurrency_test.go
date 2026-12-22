package e2e

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/yorch/ccshelf/internal/config"
)

func TestConcurrentRunsOfDifferentProfiles(t *testing.T) {
	s := newSandbox(t)
	s.writeProfile("alpha", "name = \"alpha\"\n[plugins]\ninclude = [\"design-kit@acme\"]\n")
	s.writeProfile("beta", "name = \"beta\"\n[plugins]\ninclude = [\"sre-kit@acme\"]\n[session]\neffort = \"low\"\n")
	// Keep each fake alive long enough that the runs overlap.
	s.Setenv("FAKE_CLAUDE_SLEEP", "400")

	const rounds = 4
	type out struct {
		profile string
		r       result
		err     error
	}
	var wg sync.WaitGroup
	results := make(chan out, 2*rounds)
	start := make(chan struct{})
	for i := 0; i < rounds; i++ {
		for _, p := range []string{"alpha", "beta"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				r, err := s.try(context.Background(), s.Work, "", "run", p)
				results <- out{p, r, err}
			}()
		}
	}
	close(start)
	wg.Wait()
	close(results)
	for o := range results {
		if o.err != nil || o.r.Code != 0 {
			t.Errorf("run %s: %v exit %d\n%s", o.profile, o.err, o.r.Code, o.r.Stderr)
		}
	}

	files := map[string]string{} // profile -> settings path
	for _, inv := range s.launches() {
		st := settingsOf(t, inv)
		env, _ := st["env"].(map[string]any)
		prof, _ := env["CCSHELF_PROFILE"].(string)
		path := argAfter(inv.Argv, "--settings")
		if prev, ok := files[prof]; ok && prev != path {
			t.Errorf("profile %s used two different settings files (%s, %s)", prof, prev, path)
		}
		files[prof] = path
		ep := enabledPlugins(t, st)
		switch prof {
		case "alpha":
			if !ep["design-kit@acme"] || ep["sre-kit@acme"] {
				t.Errorf("alpha settings = %v", ep)
			}
		case "beta":
			if ep["design-kit@acme"] || !ep["sre-kit@acme"] {
				t.Errorf("beta settings = %v", ep)
			}
			if argAfter(inv.Argv, "--effort") != "low" {
				t.Errorf("beta lost its effort: %v", inv.Argv)
			}
		default:
			t.Errorf("settings of an unknown profile %q", prof)
		}
	}
	if len(files) != 2 || files["alpha"] == files["beta"] {
		t.Errorf("settings files = %v, want two distinct", files)
	}
	if n := len(s.launches()); n != 2*rounds {
		t.Errorf("launches = %d, want %d", n, 2*rounds)
	}
}

// Parallel commands that change the configuration build on each other: every
// one that reports success is in the file.
func TestConcurrentConfigWritesKeepEveryChange(t *testing.T) {
	s := newSandbox(t)
	const n = 6
	var cmds [][]string
	for i := range n {
		// The first ones also race to create the file.
		cmds = append(cmds, []string{"account", "add", fmt.Sprintf("a%d", i)})
	}
	parallel := func(cmds [][]string) {
		t.Helper()
		var wg sync.WaitGroup
		for _, args := range cmds {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if r, err := s.try(context.Background(), s.Work, "", args...); err != nil || r.Code != 0 {
					t.Errorf("%v: %v exit %d\n%s", args, err, r.Code, r.Stderr)
				}
			}()
		}
		wg.Wait()
	}
	parallel(cmds)
	cmds = nil
	for i := range n {
		cmds = append(cmds, []string{"config", "source", "add", "--dir", filepath.Join(s.root, fmt.Sprintf("team%d", i))})
	}
	cmds = append(cmds, []string{"config", "set", "update.mode", "notify"}, []string{"account", "rm", "a0"})
	parallel(cmds)
	cfg, err := config.Load(filepath.Join(s.ConfigDir(), "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Accounts) != n-1 || len(cfg.Sources) != n || cfg.Update.Mode != "notify" {
		t.Errorf("%d accounts, %d sources, mode %q. Want %d, %d and notify", len(cfg.Accounts), len(cfg.Sources), cfg.Update.Mode, n-1, n)
	}
}
