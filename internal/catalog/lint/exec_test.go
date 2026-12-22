package lint

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/catalog/catalogtest"
)

const fxMCPRule = "/plugins/*/.mcp.json               @acme/platform\n"

func TestWildcardTeamRuleLosesPlatformReview(t *testing.T) {
	r := mutated(t, nil, func(root string) {
		catalogtest.Replace(t, root, fxCO, fxMCPRule, fxMCPRule+"/plugins/sre-*  @acme/sre\n")
	})
	if !has(r, "CAT042", Error, "sre-kit", "/plugins/sre-kit/hooks/hooks.json (owners: @acme/sre)") {
		t.Fatalf("lost platform review not reported:\n%s", FormatText(r))
	}
}

func TestEntryDeclaredConfigNeedsPlatformOwner(t *testing.T) {
	r := mutated(t, nil, func(root string) {
		catalogtest.Replace(t, root, fxMkt, `"name": "design-kit",`, `"name": "design-kit", "mcpServers": "./custom/m.json",`)
		catalogtest.Write(t, root, "plugins/design-kit/custom/m.json", `{"mcpServers":{}}`)
	})
	if !has(r, "CAT042", Error, "design-kit", "/plugins/design-kit/custom/m.json") {
		t.Fatalf("config file of the marketplace entry not checked:\n%s", FormatText(r))
	}
}

func TestBinNeedsPlatformOwner(t *testing.T) {
	bin := func(co string) *Report {
		return mutated(t, nil, func(root string) {
			catalogtest.Write(t, root, "plugins/design-kit/bin/git", "#!/bin/sh\n")
			catalogtest.Write(t, root, "plugins/design-kit/bin/ls", "#!/bin/sh\n")
			catalogtest.Replace(t, root, fxCO, fxMCPRule, fxMCPRule+co)
		})
	}
	r := bin("")
	if n := len(codes(r)["CAT042"]); n != 1 || !has(r, "CAT042", Error, "design-kit", "/plugins/design-kit/bin/git") {
		t.Fatalf("want one CAT042 for bin/, got %d:\n%s", n, FormatText(r))
	}
	if !has(r, "CAT041", Info, "design-kit", "executables in bin/") {
		t.Errorf("bin/ not listed:\n%s", FormatText(r))
	}
	// Rules for the present files do not cover a file added later.
	r = bin("/plugins/*/bin/git @acme/platform\n/plugins/*/bin/ls @acme/platform\n")
	if !has(r, "CAT042", Error, "design-kit", "new files in /plugins/design-kit/bin/") {
		t.Errorf("new files in bin/ not reported:\n%s", FormatText(r))
	}
	if r = bin("/plugins/*/bin/ @acme/platform\n"); len(codes(r)["CAT042"]) != 0 {
		t.Errorf("platform-owned bin/ still reported:\n%s", FormatText(r))
	}
}

func TestBrokenSidecarIsNotMissing(t *testing.T) {
	r := mutated(t, nil, func(root string) {
		p := "catalog/plugins/sre-kit.toml"
		catalogtest.Write(t, root, p, "bogus = 1\n"+catalogtest.Read(t, root, p))
	})
	if !has(r, "CAT012", Error, "sre-kit", "") || has(r, "CAT010", Error, "sre-kit", "") {
		t.Fatalf("want CAT012 without CAT010:\n%s", FormatText(r))
	}
}

func TestInspectErrorNamesThePluginOnce(t *testing.T) {
	r := mutated(t, nil, func(root string) {
		catalogtest.Write(t, root, "plugins/design-kit/.claude-plugin/plugin.json", `[]`)
	})
	for _, f := range codes(r)["CAT033"] {
		if strings.Count(f.Message, "design-kit\":") != 1 {
			t.Errorf("message = %s", f.Message)
		}
	}
	if len(codes(r)["CAT033"]) != 1 {
		t.Errorf("want one CAT033:\n%s", FormatText(r))
	}
}

// Git stores a symlink as a file, so a rule for bin/ covers neither the link
// nor the directory that it leads to.
func TestSymlinkedExecPathsNeedPlatformOwner(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs privileges on Windows")
	}
	lint := func(rules string) *Report {
		return mutated(t, nil, func(root string) {
			catalogtest.Write(t, root, "plugins/design-kit/tools/git", "#!/bin/sh\n")
			catalogtest.Write(t, root, "plugins/design-kit/cfg/hooks.json", `{"hooks":{}}`)
			for link, target := range map[string]string{"bin": "tools", "hooks": "cfg"} {
				if err := os.Symlink(target, filepath.Join(root, "plugins", "design-kit", link)); err != nil {
					t.Fatal(err)
				}
			}
			catalogtest.Replace(t, root, fxCO, fxMCPRule, fxMCPRule+"/plugins/*/bin/ @acme/platform\n"+rules)
		})
	}
	r := lint("")
	for _, p := range []string{"bin", "tools/git", "hooks", "cfg/hooks.json"} {
		if !has(r, "CAT042", Error, "design-kit", " /plugins/design-kit/"+p+" (") {
			t.Errorf("%s not reported:\n%s", p, FormatText(r))
		}
	}
	r = lint("/plugins/*/bin @acme/platform\n/plugins/*/hooks @acme/platform\n/plugins/*/cfg/ @acme/platform\n/plugins/*/tools/git @acme/platform\n")
	if n := len(codes(r)["CAT042"]); n != 1 || !has(r, "CAT042", Error, "design-kit", "new files in /plugins/design-kit/tools/") {
		t.Errorf("want one CAT042 for new files:\n%s", FormatText(r))
	}
	r = lint("/plugins/*/bin @acme/platform\n/plugins/*/hooks @acme/platform\n/plugins/*/cfg/ @acme/platform\n/plugins/*/tools/ @acme/platform\n")
	if len(codes(r)["CAT042"]) != 0 {
		t.Errorf("platform-owned links still reported:\n%s", FormatText(r))
	}
}
