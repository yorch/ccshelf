package updatecmd

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/ui"
	"github.com/yorch/ccshelf/internal/update"
	"github.com/yorch/ccshelf/internal/update/updatetest"
)

func has(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Errorf("output lacks %q:\n%s", want, got)
	}
}

func hasNot(t *testing.T, got, bad string) {
	t.Helper()
	if strings.Contains(got, bad) {
		t.Errorf("output must not contain %q:\n%s", bad, got)
	}
}

func downloads(h *harness) int {
	n := 0
	for _, p := range h.srv.Hits() {
		if strings.Contains(p, "/releases/download/") {
			n++
		}
	}
	return n
}

func TestCheck(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.publish("v0.2.0")

	h.mustRun("update", "--check")
	has(t, h.out.String(), "current: 0.1.0")
	has(t, h.out.String(), "latest:  0.2.0")
	has(t, h.out.String(), "an update is available: ")
	has(t, h.out.String(), "/releases/tag/v0.2.0")
	has(t, h.out.String(), "run: ccshelf update")
	if downloads(h) != 0 {
		t.Error("--check must not download anything")
	}
	if h.exeContent() != string(fakeBinary("0.1.0")) {
		t.Error("--check changed the binary")
	}

	h.mustRun("--json", "update", "--check")
	kind, data := h.envelope()
	if kind != "update" || data["action"] != "check" || data["current"] != "0.1.0" || data["latest"] != "0.2.0" ||
		data["updateAvailable"] != true || data["installMethod"] != "manual" || !strings.HasSuffix(data["releaseUrl"].(string), "/releases/tag/v0.2.0") {
		t.Errorf("envelope = %v %v", kind, data)
	}

	// Up to date: exit 0 as well.
	h.cur = "0.2.0"
	h.mustRun("update", "--check")
	has(t, h.out.String(), "ccshelf is up to date")
	h.mustRun("--json", "update", "--check")
	if _, data := h.envelope(); data["updateAvailable"] != false {
		t.Errorf("up to date envelope = %v", data)
	}
	// A development build shows the latest for reference.
	h.cur = "dev"
	h.mustRun("update", "--check")
	has(t, h.out.String(), "development build")
}

func TestCheckFailureIsExitOne(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.srv.Handler = nil
	// Nothing published: the server answers 404 for "latest".
	code := h.run("update", "--check")
	if code != ui.ExitFailure {
		t.Fatalf("exit = %d, want 1", code)
	}
	has(t, h.errb.String(), "hint: ")
}

func TestUpdateYes(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.publish("v0.2.0")
	h.mustRun("update", "--yes")
	if h.exeContent() != string(fakeBinary("0.2.0")) {
		t.Fatalf("exe = %q", h.exeContent())
	}
	b, _ := os.ReadFile(h.exe + ".old")
	if string(b) != string(fakeBinary("0.1.0")) {
		t.Errorf("backup = %q", b)
	}
	e := h.errb.String()
	has(t, e, "updated ccshelf 0.1.0 -> 0.2.0")
	has(t, e, "SHA-256 (ccshelf did not find cosign")
	has(t, e, "ccshelf update --rollback")
	if h.out.Len() != 0 {
		t.Errorf("stdout must stay empty for a human run, got %q", h.out)
	}

	// JSON: only the envelope on stdout.
	h2 := newHarness(t, "0.1.0")
	h2.publish("v0.2.0")
	h2.mustRun("--json", "update", "--yes")
	kind, data := h2.envelope()
	if kind != "update" || data["action"] != "updated" || data["signature"] != "none" || data["backup"] != h2.exe+".old" || data["executable"] != h2.exe {
		t.Errorf("envelope = %v %v", kind, data)
	}
	hasNot(t, h2.errb.String(), "downloading")
}

func TestUpdateUpToDate(t *testing.T) {
	h := newHarness(t, "0.2.0")
	h.publish("v0.2.0")
	h.mustRun("update")
	has(t, h.errb.String(), "up to date")
	if downloads(h) != 0 {
		t.Error("nothing to download")
	}
	h.mustRun("--json", "update")
	if _, data := h.envelope(); data["action"] != "up-to-date" {
		t.Errorf("envelope = %v", data)
	}
	// Even without --yes and without a terminal: nothing to confirm.
	h.mustRun("--no-interactive", "update")
}

func TestNonInteractiveNeedsYes(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.publish("v0.2.0")
	code := h.run("update")
	if code != ui.ExitUsage {
		t.Fatalf("exit = %d, want 2", code)
	}
	has(t, h.errb.String(), "--yes")
	if h.exeContent() != string(fakeBinary("0.1.0")) || downloads(h) != 0 {
		t.Error("nothing may be downloaded or replaced without --yes")
	}
	if code := h.run("--no-interactive", "update"); code != ui.ExitUsage {
		t.Errorf("--no-interactive: exit %d", code)
	}
	if code := h.run("--json", "update"); code != ui.ExitUsage {
		t.Errorf("--json without --yes: exit %d", code)
	}
}

func TestInteractiveConfirm(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.publish("v0.2.0")

	h.prompt = ui.NewScripted(false)
	h.mustRun("update")
	has(t, h.errb.String(), "ccshelf 0.1.0 -> 0.2.0")
	has(t, h.errb.String(), "release notes: ")
	has(t, h.errb.String(), "not updated")
	if h.exeContent() != string(fakeBinary("0.1.0")) || downloads(h) != 0 {
		t.Error("a declined update changed something")
	}

	sc := ui.NewScripted(true)
	h.prompt = sc
	h.mustRun("update")
	if err := sc.Done(); err != nil {
		t.Error(err)
	}
	if h.exeContent() != string(fakeBinary("0.2.0")) {
		t.Error("not updated")
	}
	// R6: the equivalent flag command.
	has(t, h.errb.String(), "Equivalent: ccshelf update --version v0.2.0 --yes --config ")
	if len(sc.Asked) != 1 || !strings.Contains(sc.Asked[0], "0.2.0") {
		t.Errorf("asked %v", sc.Asked)
	}
}

func TestInteractiveAbort(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.publish("v0.2.0")
	h.prompt = ui.NewScripted(ui.ErrAborted)
	if code := h.run("update"); code != ui.ExitInterrupted {
		t.Errorf("exit = %d, want 130", code)
	}
}

func TestDryRun(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.publish("v0.2.0")
	h.mustRun("update", "--dry-run")
	o := h.out.String()
	has(t, o, "dry run: ccshelf 0.1.0 -> 0.2.0")
	has(t, o, "/releases/download/v0.2.0/"+updatetest.ArchiveName("v0.2.0", runtime.GOOS, runtime.GOARCH))
	has(t, o, "SHA-256 against checksums.txt")
	has(t, o, "cosign was not found")
	has(t, o, h.exe)
	if downloads(h) != 0 || h.exeContent() != string(fakeBinary("0.1.0")) {
		t.Error("--dry-run changed or downloaded something")
	}
	h.mustRun("--json", "update", "--dry-run")
	if _, data := h.envelope(); data["action"] != "dry-run" || data["signature"] != "none" || data["executable"] != h.exe {
		t.Errorf("envelope = %v", data)
	}
	// With cosign available the plan says so.
	h.opt.LookCosign = func() (string, bool) { return "/usr/bin/cosign", true }
	h.mustRun("update", "--dry-run")
	has(t, h.out.String(), "cosign signature of checksums.txt (/usr/bin/cosign)")
	has(t, h.out.String(), "signer:   https://github.com/yorch/ccshelf/.github/workflows/release.yml@refs/tags/v0.2.0")
	hasNot(t, h.out.String(), "asset_hosts")
	// A configured asset host and signer are shown in the plan.
	h.writeConfig("cosign_identity_repo = \"acme/fork\"\nasset_hosts = [\"assets.ghe.example.com\"]\n")
	h.mustRun("update", "--dry-run")
	has(t, h.out.String(), "from [update] asset_hosts: assets.ghe.example.com")
	has(t, h.out.String(), "signer:   https://github.com/acme/fork/")
}

func TestVersionFlag(t *testing.T) {
	h := newHarness(t, "0.2.0")
	h.publish("v0.1.0")
	h.publish("v0.2.0")
	h.publish("v0.3.0")
	h.srv.SetLatest("v0.3.0")

	h.mustRun("update", "--version", "v0.3.0", "--yes")
	if h.exeContent() != string(fakeBinary("0.3.0")) {
		t.Fatal("not installed")
	}
	// Downgrade: refused, with the flag named, and nothing changes.
	h.cur = "0.3.0"
	code := h.run("update", "--version", "v0.1.0", "--yes")
	if code != ui.ExitUsage {
		t.Fatalf("downgrade exit = %d, want 2", code)
	}
	has(t, h.errb.String(), "--allow-downgrade")
	if h.exeContent() != string(fakeBinary("0.3.0")) {
		t.Error("a refused downgrade changed the binary")
	}
	h.mustRun("update", "--version", "v0.1.0", "--allow-downgrade", "--yes")
	if h.exeContent() != string(fakeBinary("0.1.0")) {
		t.Error("allowed downgrade not installed")
	}
	// Bad versions and impossible combinations are usage errors. (The running
	// version is 0.1.0 now, so v0.2.0 would be a plain upgrade without them.)
	h.cur = "0.1.0"
	for _, args := range [][]string{
		{"update", "--version", "banana"},
		{"update", "--version", "v1"},
		{"update", "--version", "v0.2.0", "--prerelease", "--yes"},
		{"update", "--rollback", "--check", "--yes"},
		{"update", "--rollback", "--version", "v0.2.0", "--yes"},
		{"update", "--rollback", "--prerelease", "--yes"},
		{"update", "--rollback", "--allow-downgrade", "--yes"},
		{"update", "--rollback", "--require-signature", "--yes"},
	} {
		if code := h.run(args...); code != ui.ExitUsage {
			t.Errorf("%v: exit %d, want 2 (%s)", args, code, h.errb)
		}
	}
	if code := h.run("update", "extra"); code == 0 {
		t.Error("a stray argument must be rejected")
	}
	// A version that does not exist is a failure with a hint.
	if code := h.run("update", "--version", "v9.9.9", "--yes"); code != ui.ExitFailure {
		t.Errorf("unknown version: exit %d", code)
	}
	has(t, h.errb.String(), "v9.9.9")
}

func TestPrerelease(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.publish("v0.2.0")
	h.publish("v0.3.0-rc.1")
	h.srv.SetLatest("v0.2.0")
	h.mustRun("update", "--check")
	has(t, h.out.String(), "latest:  0.2.0")
	h.mustRun("update", "--check", "--prerelease")
	has(t, h.out.String(), "latest:  0.3.0-rc.1")
}

func TestFailuresChangeNothing(t *testing.T) {
	t.Run("server error", func(t *testing.T) {
		h := newHarness(t, "0.1.0")
		h.publish("v0.2.0")
		h.srv.Handler = func(w http.ResponseWriter, _ *http.Request) bool {
			w.WriteHeader(http.StatusBadGateway)
			return true
		}
		if code := h.run("update", "--yes"); code != ui.ExitFailure {
			t.Errorf("exit = %d, want 1", code)
		}
		has(t, h.errb.String(), "hint: check your network")
		if h.exeContent() != string(fakeBinary("0.1.0")) {
			t.Error("the binary changed")
		}
	})
	t.Run("wrong checksum", func(t *testing.T) {
		h := newHarness(t, "0.1.0")
		r := h.publish("v0.2.0")
		name := updatetest.ArchiveName("v0.2.0", runtime.GOOS, runtime.GOARCH)
		r.Assets["checksums.txt"] = []byte(strings.Repeat("0", 64) + "  " + name + "\n")
		if code := h.run("update", "--yes"); code != ui.ExitFailure {
			t.Errorf("exit = %d, want 1", code)
		}
		has(t, h.errb.String(), "checksum mismatch")
		has(t, h.errb.String(), "nothing was changed")
		if h.exeContent() != string(fakeBinary("0.1.0")) {
			t.Error("the binary changed")
		}
		if _, err := os.Stat(h.exe + ".old"); err == nil {
			t.Error("a backup exists although nothing was replaced")
		}
	})
	t.Run("require-signature without cosign", func(t *testing.T) {
		h := newHarness(t, "0.1.0")
		h.publish("v0.2.0")
		if code := h.run("update", "--yes", "--require-signature"); code != ui.ExitFailure {
			t.Errorf("exit = %d, want 1", code)
		}
		has(t, h.errb.String(), "cosign")
		if downloads(h) != 0 {
			t.Error("downloaded before the signature requirement was met")
		}
	})
	t.Run("a cosign that rejects the signature", func(t *testing.T) {
		h := newHarness(t, "0.1.0")
		r := h.publish("v0.2.0")
		r.Assets["checksums.txt.sigstore.json"] = []byte("{}")
		h.opt.LookCosign = func() (string, bool) { return "/fake/cosign", true }
		h.opt.VerifyCosign = func(context.Context, string, []string, string, string, string, string) error {
			return update.ErrSignature
		}
		if code := h.run("update", "--yes"); code != ui.ExitFailure {
			t.Errorf("exit = %d, want 1", code)
		}
		has(t, h.errb.String(), "signature")
		if h.exeContent() != string(fakeBinary("0.1.0")) {
			t.Error("the binary changed")
		}
	})
	t.Run("the real network is never reached", func(t *testing.T) {
		h := newHarness(t, "0.1.0")
		// Without [update], the defaults name github.com. The test client
		// refuses it.
		if err := os.WriteFile(h.cfgPath, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if code := h.run("update", "--check"); code != ui.ExitFailure {
			t.Errorf("exit = %d", code)
		}
		has(t, h.errb.String(), "test network guard")
	})
}

func TestPackageManagedAndDev(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Homebrew rule is for darwin and linux")
	}
	t.Run("homebrew", func(t *testing.T) {
		h := newHarness(t, "0.1.0")
		h.publish("v0.2.0")
		cellar := filepath.Join(t.TempDir(), "Cellar", "ccshelf", "0.1.0", "bin")
		if err := os.MkdirAll(cellar, 0o755); err != nil {
			t.Fatal(err)
		}
		exe := filepath.Join(cellar, "ccshelf")
		if err := os.WriteFile(exe, fakeBinary("0.1.0"), 0o755); err != nil {
			t.Fatal(err)
		}
		h.exe = exe
		code := h.run("update", "--yes")
		if code != ui.ExitFailure {
			t.Fatalf("exit = %d, want 1", code)
		}
		has(t, h.errb.String(), "hint: run: brew upgrade ccshelf")
		has(t, h.errb.String(), "--force")
		if h.exeContent() != string(fakeBinary("0.1.0")) {
			t.Error("a package-managed binary was replaced")
		}
		// --check says the right command.
		h.mustRun("update", "--check")
		has(t, h.out.String(), "installed with homebrew, so run: brew upgrade ccshelf")
		h.mustRun("update", "--yes", "--force")
		if h.exeContent() != string(fakeBinary("0.2.0")) {
			t.Error("--force did not replace it")
		}
	})
	t.Run("dev build", func(t *testing.T) {
		h := newHarness(t, "dev")
		h.publish("v0.2.0")
		if code := h.run("update", "--yes"); code != ui.ExitFailure {
			t.Fatalf("exit = %d, want 1", code)
		}
		has(t, h.errb.String(), "development build")
		h.mustRun("update", "--yes", "--force")
		if h.exeContent() != string(fakeBinary("0.2.0")) {
			t.Error("--force did not replace the development build")
		}
	})
}

func TestNotWritableGivesTheExactCommand(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs Unix permissions and a non-root user")
	}
	h := newHarness(t, "0.1.0")
	h.publish("v0.2.0")
	if err := os.Chmod(h.binDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(h.binDir, 0o700) })
	if code := h.run("update", "--yes"); code != ui.ExitFailure {
		t.Fatalf("exit = %d, want 1\n%s", code, h.errb)
	}
	has(t, h.errb.String(), "hint: you cannot write to "+h.binDir+", so run: sudo -H "+h.exe+" update --yes --version v0.2.0 --config "+h.cfgPath)
	if downloads(h) != 0 {
		t.Error("downloaded into an unwritable directory")
	}
}

func TestElevatedAdvice(t *testing.T) {
	for _, tc := range []struct {
		name  string
		goos  string
		dir   string
		flags flags
		plan  *update.Plan
		want  string
	}{
		{
			"unix latest", "linux", "/usr/local/bin",
			flags{},
			&update.Plan{Exe: "/usr/local/bin/ccshelf", Target: update.Release{Tag: "v0.2.0"}},
			"you cannot write to /usr/local/bin, so run: sudo -H /usr/local/bin/ccshelf update --yes --version v0.2.0",
		},
		{
			"unix pinned", "darwin", "/opt/x y",
			flags{version: "v0.5.0"},
			&update.Plan{Exe: "/opt/x y/ccshelf", Target: update.Release{Tag: "v0.5.0"}},
			"sudo -H '/opt/x y/ccshelf' update --yes --version v0.5.0",
		},
		{
			"unix rollback", "linux", "/usr/local/bin",
			flags{rollback: true},
			nil,
			"run: sudo -H /usr/local/bin/ccshelf update --rollback --yes",
		},
		{
			"unix with every consent flag", "linux", "/usr/local/bin",
			flags{force: true, allowDowngrade: true, requireSignature: true, version: "v0.1.0"},
			&update.Plan{Exe: "/usr/local/bin/ccshelf", Target: update.Release{Tag: "v0.1.0"}},
			"sudo -H /usr/local/bin/ccshelf update --yes --version v0.1.0 --force --allow-downgrade --require-signature",
		},
		{
			"unix flags without a named version", "linux", "/usr/local/bin",
			flags{force: true, requireSignature: true},
			&update.Plan{Exe: "/usr/local/bin/ccshelf", Target: update.Release{Tag: "v0.2.0"}},
			"update --yes --version v0.2.0 --force --require-signature",
		},
		{
			"unix rollback forced", "linux", "/usr/local/bin",
			flags{rollback: true, force: true},
			nil,
			"sudo -H /usr/local/bin/ccshelf update --rollback --yes --force",
		},
		{
			"windows", "windows", `C:\Program Files\ccshelf`,
			flags{},
			&update.Plan{Exe: `C:\Program Files\ccshelf\ccshelf.exe`, Target: update.Release{Tag: "v0.2.0"}},
			`run this in a terminal started as Administrator: `,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && tc.goos != "windows" {
				t.Skip("Unix shell command rendering is exercised on Unix runners")
			}
			setConfigHome(t, t.TempDir()) // no configuration file
			cc := &clicore.Context{Env: &clicore.Env{GOOS: tc.goos}, G: &clicore.Globals{}}
			got := elevatedAdvice(cc, tc.dir, &tc.flags, tc.plan)
			if strings.Contains(got, "--config") {
				t.Errorf("advice names a configuration file that does not exist: %q", got)
			}
			if !strings.Contains(got, tc.want) {
				t.Errorf("advice = %q, want it to contain %q", got, tc.want)
			}
			if tc.goos == "windows" && (strings.Contains(got, "sudo") || !strings.Contains(got, "ccshelf.exe") || !strings.Contains(got, "update --yes --version v0.2.0")) {
				t.Errorf("windows advice = %q", got)
			}
		})
	}
}

func setConfigHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
}

// The elevated process can have another home directory, so the printed command
// names the configuration file: without it the download source and the signer
// would silently become the defaults.
func TestElevatedAdviceCarriesTheConfiguration(t *testing.T) {
	dir := t.TempDir()
	setConfigHome(t, dir)
	path := filepath.Join(dir, "ccshelf", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	env := &clicore.Env{GOOS: runtime.GOOS}
	plan := &update.Plan{Exe: "/usr/local/bin/ccshelf", Target: update.Release{Tag: "v0.2.0"}}
	has(t, elevatedAdvice(&clicore.Context{Env: env, G: &clicore.Globals{}}, "/usr/local/bin", &flags{}, plan), path)
	// A --config of the user is made absolute.
	abs, err := filepath.Abs("mine.toml")
	if err != nil {
		t.Fatal(err)
	}
	got := elevatedAdvice(&clicore.Context{Env: env, G: &clicore.Globals{ConfigPath: "mine.toml"}}, "/usr/local/bin", &flags{}, plan)
	has(t, got, "--config")
	has(t, got, abs)
}

// The latest release can be older than the running one (a withdrawn release).
// --allow-downgrade alone installs it.
func TestAllowDowngradeInstallsAnOlderLatest(t *testing.T) {
	h := newHarness(t, "0.3.0")
	h.publish("v0.2.0")
	h.mustRun("update", "--yes")
	has(t, h.errb.String(), "up to date")
	if h.exeContent() != string(fakeBinary("0.3.0")) {
		t.Fatal("a downgrade without --allow-downgrade")
	}
	h.mustRun("update", "--allow-downgrade", "--yes")
	if h.exeContent() != string(fakeBinary("0.2.0")) {
		t.Errorf("--allow-downgrade did not install the older latest: %q", h.exeContent())
	}
}

// A mistake outside [update] must not move the download source or the signer
// back to the defaults. A mistake in [update] stops the command.
func TestBrokenConfigKeepsTheUpdateSettings(t *testing.T) {
	appendConfig := func(t *testing.T, h *harness, text string) {
		t.Helper()
		b, err := os.ReadFile(h.cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(h.cfgPath, append(b, text...), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("outside [update]", func(t *testing.T) {
		h := newHarness(t, "0.1.0")
		h.publish("v0.2.0")
		h.writeConfig("cosign_identity_repo = \"acme/ccshelf\"\n")
		appendConfig(t, h, "[launch]\nbogus = 1\n")
		h.opt.LookCosign = func() (string, bool) { return "/usr/bin/cosign", true }
		h.mustRun("update", "--dry-run")
		has(t, h.errb.String(), "uses only its [update] section")
		has(t, h.out.String(), h.srv.URL())
		has(t, h.out.String(), "signer:   https://github.com/acme/ccshelf/")
	})
	for name, text := range map[string]string{"in [update]": "bogus = 1\n", "syntax": "[launch\n"} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "0.2.0")
			h.publish("v0.3.0")
			appendConfig(t, h, text)
			if code := h.run("update", "--yes"); code != ui.ExitFailure {
				t.Fatalf("exit = %d, want 1\n%s", code, h.errb)
			}
			has(t, h.errb.String(), "cannot read the [update] settings")
			has(t, h.errb.String(), "--config "+os.DevNull)
			if h.hits() != 0 || h.exeContent() != string(fakeBinary("0.2.0")) {
				t.Error("continued with the default source")
			}
			// The hint works: the defaults name github.com, which the test
			// client refuses.
			h.g.ConfigPath = os.DevNull
			if code := h.run("update", "--check", "--config", os.DevNull); code != ui.ExitFailure {
				t.Errorf("exit = %d", code)
			}
			has(t, h.errb.String(), "test network guard: refusing api.github.com")
			// A rollback needs no download source.
			if err := os.WriteFile(h.exe+".old", fakeBinary("0.1.0"), 0o755); err != nil {
				t.Fatal(err)
			}
			h.mustRun("update", "--rollback", "--yes", "--config", h.cfgPath)
			if h.exeContent() != string(fakeBinary("0.1.0")) {
				t.Error("a broken configuration blocked the rollback")
			}
		})
	}
}

// [update] require_signature makes cosign mandatory without a flag, and no
// flag turns it off.
func TestConfigRequireSignature(t *testing.T) {
	h := newHarness(t, "0.1.0")
	h.publish("v0.2.0")
	h.writeConfig("require_signature = true\n")
	for _, args := range [][]string{
		{"update", "--yes"},
		{"update", "--yes", "--force", "--allow-downgrade"},
		{"update", "--yes", "--require-signature=false"},
		{"update", "--dry-run"},
	} {
		if code := h.run(args...); code != ui.ExitFailure {
			t.Fatalf("%v: exit = %d, want 1\n%s", args, code, h.errb)
		}
		has(t, h.errb.String(), "[update] require_signature needs cosign")
	}
	if h.hits() != 0 || h.exeContent() != string(fakeBinary("0.1.0")) {
		t.Error("the update went on without a signature check")
	}
	h.mustRun("update", "--check")
	h.writeConfig("require_signature = false\n")
	if code := h.run("update", "--yes", "--require-signature"); code != ui.ExitFailure {
		t.Errorf("the flag must win over a false setting: exit %d", code)
	}
	h.mustRun("update", "--yes")
}

func TestDowngradeIsRefusedBeforeAsking(t *testing.T) {
	h := newHarness(t, "0.3.0")
	h.publish("v0.1.0")
	h.publish("v0.3.0")
	sc := ui.NewScripted() // no answer: any question is a failure
	h.prompt = sc
	if code := h.run("update", "--version", "v0.1.0"); code != ui.ExitUsage {
		t.Fatalf("exit = %d, want 2\n%s", code, h.errb)
	}
	if len(sc.Asked) != 0 {
		t.Errorf("asked %v: a downgrade must be refused before the confirmation", sc.Asked)
	}
	has(t, h.errb.String(), "--allow-downgrade")
	if h.hits() > 2 || downloads(h) != 0 {
		t.Errorf("nothing may be downloaded: %v", h.srv.Hits())
	}
}

func TestPlainHTTPBaseURLIsRefusedWhateverTheConfigSays(t *testing.T) {
	h := newHarness(t, "0.1.0")
	c := &command{opt: h.opt}
	c.opt.AllowLoopbackHTTP = false
	cfg := config.Default()
	cfg.Update.BaseURL = "http://127.0.0.1:9" // built in memory, past the config check
	env := &clicore.Env{Getenv: func(string) string { return "" }, Environ: func() []string { return nil }, Now: time.Now, GOOS: "linux"}
	if _, err := c.newUpdater(&clicore.Context{Env: env, G: &h.g}, cfg); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("newUpdater = %v, want a refusal of plain http", err)
	}
	cfg.Update.BaseURL = h.srv.URL()
	if _, err := c.newUpdater(&clicore.Context{Env: env, G: &h.g}, cfg); err != nil {
		t.Errorf("https base URL refused: %v", err)
	}
}

// --force reinstalls the running version and overrides the package-manager
// refusal, but never installs an older "latest" release: that needs
// --allow-downgrade.
func TestForceNeverImpliesDowngrade(t *testing.T) {
	h := newHarness(t, "0.3.0")
	h.publish("v0.2.0")
	h.srv.SetLatest("v0.2.0")
	h.prompt = ui.NewScripted()
	if code := h.run("update", "--force", "--yes"); code != ui.ExitUsage {
		t.Fatalf("exit = %d, want 2\n%s", code, h.errb)
	}
	has(t, h.errb.String(), "--allow-downgrade")
	if h.exeContent() != string(fakeBinary("0.3.0")) || downloads(h) != 0 {
		t.Fatal("a refused downgrade must download and change nothing")
	}
	h.mustRun("update", "--force", "--allow-downgrade", "--yes")
	if h.exeContent() != string(fakeBinary("0.2.0")) {
		t.Fatalf("--force --allow-downgrade did not install: %q", h.exeContent())
	}
}

// The signer identity handed to cosign never depends on base_url (the mirror
// only moves bytes); only an explicit [update] cosign_identity_repo changes it.
func TestCosignIdentityDoesNotFollowBaseURL(t *testing.T) {
	const upstream = "https://github.com/yorch/ccshelf/.github/workflows/release.yml@refs/tags/v0.2.0"
	run := func(t *testing.T, extra string) (identity string) {
		t.Helper()
		h := newHarness(t, "0.1.0")
		r := h.publish("v0.2.0")
		r.Assets["checksums.txt.sigstore.json"] = []byte("{}")
		h.writeConfig(extra)
		h.opt.LookCosign = func() (string, bool) { return "/fake/cosign", true }
		h.opt.VerifyCosign = func(_ context.Context, _ string, _ []string, _, _, id, issuer string) error {
			identity = id
			if issuer != update.OIDCIssuer {
				t.Errorf("issuer = %q", issuer)
			}
			return nil
		}
		h.mustRun("update", "--yes")
		return identity
	}
	t.Run("a mirror host and a foreign repository in base_url", func(t *testing.T) {
		// The harness base_url is a loopback mirror (a non-github host).
		if got := run(t, ""); got != upstream {
			t.Errorf("identity = %q, want %q", got, upstream)
		}
	})
	t.Run("an explicit signer repository", func(t *testing.T) {
		got := run(t, "cosign_identity_repo = \"acme/ccshelf-fork\"\n")
		if want := "https://github.com/acme/ccshelf-fork/.github/workflows/release.yml@refs/tags/v0.2.0"; got != want {
			t.Errorf("identity = %q, want %q", got, want)
		}
	})
}

func TestBaseURLRepoPathDoesNotChangeTheSigner(t *testing.T) {
	h := newHarness(t, "0.1.0")
	c := &command{opt: h.opt}
	cfg := config.Default()
	cfg.Update.BaseURL = "https://github.com/evil/ccshelf"
	env := &clicore.Env{Getenv: func(string) string { return "" }, Environ: func() []string { return nil }, Now: time.Now, GOOS: "linux"}
	u, err := c.newUpdater(&clicore.Context{Env: env, G: &h.g}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if u.Source.Repo != "evil/ccshelf" {
		t.Fatalf("download repo = %q", u.Source.Repo)
	}
	if got := u.Source.CosignIdentity("v1.0.0"); !strings.HasPrefix(got, "https://github.com/yorch/ccshelf/") {
		t.Errorf("identity = %q: base_url must not choose the signer", got)
	}
}

// --require-signature is decided before the network, the dry run and the
// confirmation: without cosign nothing may get as far as a plan or a question.
func TestRequireSignatureIsCheckedFirst(t *testing.T) {
	for name, args := range map[string][]string{
		"dry-run":     {"update", "--dry-run", "--require-signature"},
		"interactive": {"update", "--require-signature"},
		"yes":         {"update", "--yes", "--require-signature"},
		"up to date":  {"update", "--require-signature", "--version", "v0.1.0"},
		"force":       {"update", "--force", "--dry-run", "--require-signature"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "0.1.0")
			h.publish("v0.2.0")
			sc := ui.NewScripted() // any question is a failure
			h.prompt = sc
			if code := h.run(args...); code != ui.ExitFailure {
				t.Fatalf("exit = %d, want 1\nstdout:\n%s\nstderr:\n%s", code, h.out, h.errb)
			}
			has(t, h.errb.String(), "--require-signature needs cosign")
			hasNot(t, h.out.String(), "dry run")
			hasNot(t, h.errb.String(), "equivalent")
			if len(sc.Asked) != 0 {
				t.Errorf("asked %v before the signature requirement was checked", sc.Asked)
			}
			if h.hits() != 0 {
				t.Errorf("%d requests before the signature requirement was checked", h.hits())
			}
		})
	}
	t.Run("with cosign the dry run proceeds", func(t *testing.T) {
		h := newHarness(t, "0.1.0")
		h.publish("v0.2.0")
		h.opt.LookCosign = func() (string, bool) { return "/usr/bin/cosign", true }
		h.mustRun("update", "--dry-run", "--require-signature")
		has(t, h.out.String(), "dry run")
	})
	t.Run("check only reports", func(t *testing.T) {
		h := newHarness(t, "0.1.0")
		h.publish("v0.2.0")
		h.mustRun("update", "--check", "--require-signature")
	})
}

// The command printed after an interactive confirmation must do the same thing
// when replayed: every flag that widened what the update may do is repeated.
func TestEquivalentCommandReplays(t *testing.T) {
	replay := func(t *testing.T, h *harness, printed string) int {
		t.Helper()
		var args []string
		for _, l := range strings.Split(printed, "\n") {
			if rest, ok := strings.CutPrefix(l, "Equivalent: ccshelf "); ok {
				args = strings.Fields(rest) // no argument here holds a space
				for i, a := range args {
					args[i] = strings.Trim(a, `'"`) // a Windows path is quoted for its backslashes
				}
			}
		}
		if len(args) == 0 || args[0] != "update" {
			t.Fatalf("no equivalent command in:\n%s", printed)
		}
		h.prompt = ui.NewScripted() // the replay must not need a question
		return h.run(args...)
	}
	for name, tc := range map[string]struct {
		cur     string
		publish []string
		args    []string
		want    []string // flags that must appear in the printed command
		after   string
	}{
		"force on a dev build": {"dev", []string{"v0.2.0"}, []string{"update", "--force"}, []string{"--force", "--version v0.2.0", "--yes"}, "0.2.0"},
		"allow-downgrade":      {"0.3.0", []string{"v0.2.0", "v0.3.0"}, []string{"update", "--version", "v0.2.0", "--allow-downgrade"}, []string{"--allow-downgrade"}, "0.2.0"},
		"force and downgrade":  {"0.3.0", []string{"v0.2.0"}, []string{"update", "--force", "--allow-downgrade", "--version", "v0.2.0"}, []string{"--force", "--allow-downgrade"}, "0.2.0"},
		"require-signature":    {"0.1.0", []string{"v0.2.0"}, []string{"update", "--require-signature"}, []string{"--require-signature"}, "0.2.0"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, tc.cur)
			signed := strings.Contains(strings.Join(tc.args, " "), "--require-signature")
			if signed {
				h.opt.LookCosign = func() (string, bool) { return "/fake/cosign", true }
				h.opt.VerifyCosign = func(context.Context, string, []string, string, string, string, string) error { return nil }
			}
			for _, v := range tc.publish {
				r := h.publish(v)
				if signed {
					r.Assets["checksums.txt.sigstore.json"] = []byte("{}")
				}
			}
			h.prompt = ui.NewScripted(true)
			h.mustRun(tc.args...)
			printed := h.errb.String()
			for _, w := range tc.want {
				has(t, printed, w)
			}
			if h.exeContent() != string(fakeBinary(tc.after)) {
				t.Fatalf("first run: exe = %q", h.exeContent())
			}
			// Put the original binary back and replay the printed command.
			if err := os.WriteFile(h.exe, fakeBinary(tc.cur), 0o755); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(h.exe + ".old")
			if code := replay(t, h, printed); code != 0 {
				t.Fatalf("replayed command exited %d\n%s", code, h.errb)
			}
			if h.exeContent() != string(fakeBinary(tc.after)) {
				t.Errorf("replay: exe = %q, want version %s", h.exeContent(), tc.after)
			}
		})
	}
}

// A typo in --config must not select the default source and signer.
func TestMissingExplicitConfigIsRefused(t *testing.T) {
	h := newHarness(t, "0.2.0")
	h.publish("v0.3.0")
	typo := filepath.Join(t.TempDir(), "typo.toml")
	for _, args := range [][]string{{"--check"}, {"--dry-run"}, {"--yes"}} {
		if code := h.run(append([]string{"--config", typo, "update"}, args...)...); code != ui.ExitFailure {
			t.Fatalf("%v: exit = %d, want 1\n%s", args, code, h.errb)
		}
		has(t, h.errb.String(), typo+" does not exist")
		has(t, h.errb.String(), "--config "+os.DevNull)
		hasNot(t, h.errb.String(), "test network guard") // no request was tried
	}
	// An empty file asks for the defaults on purpose. They name github.com,
	// which the test client refuses.
	empty := filepath.Join(t.TempDir(), "empty.toml")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.run("--config", empty, "update", "--check")
	has(t, h.errb.String(), "test network guard: refusing api.github.com")
	// A rollback needs no download source.
	if err := os.WriteFile(h.exe+".old", fakeBinary("0.1.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.mustRun("--config", typo, "update", "--rollback", "--yes")
	has(t, h.errb.String(), "a rollback does not use them")
	if h.exeContent() != string(fakeBinary("0.1.0")) {
		t.Error("not rolled back")
	}
}

func TestMissingDefaultConfigUsesTheDefaults(t *testing.T) {
	h := newHarness(t, "0.2.0")
	setConfigHome(t, t.TempDir())
	h.run("--config=", "update", "--check")
	has(t, h.errb.String(), "test network guard: refusing api.github.com")
}
