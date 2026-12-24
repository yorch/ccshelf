package trust

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/profile"
)

func reviewOf(v Verdict, o ReviewOptions) string {
	var b bytes.Buffer
	if o.GOOS == "" {
		o.GOOS = "linux"
	}
	v.Review(&b, o)
	return b.String()
}

func mustContain(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("lacks %q:\n%s", w, out)
		}
	}
}

func mustNotContain(t *testing.T, out string, bad ...string) {
	t.Helper()
	for _, w := range bad {
		if strings.Contains(out, w) {
			t.Errorf("must not hold %q:\n%s", w, out)
		}
	}
}

func TestFirstReviewPutsProgramsFirstAndPluginsOnce(t *testing.T) {
	org := orgTree(t)
	out := reviewOf(newStore(t).Check(resolve(t, "dev", gitLike(org, "v1", sha1))), ReviewOptions{})
	mustContain(t, out, "Programs that run on this machine: 1\n    pd: npx -y pd-mcp --token hunter2 API_KEY=zzz\n",
		"Plugins: 1\n    audit-kit@acme\n", "system prompt file prompts/dev.md (2 lines)",
		"      | Be careful.\n      | Line two.\n", "PD_TOKEN_REF")
	if n := strings.Count(out, "audit-kit@acme"); n != 1 {
		t.Errorf("the plugin is listed %d times:\n%s", n, out)
	}
	if strings.Index(out, "Programs that run") > strings.Index(out, "Plugins:") {
		t.Errorf("the programs must come first:\n%s", out)
	}
}

func TestReviewShowsTheCommandOfThisSystem(t *testing.T) {
	org := orgTree(t)
	put(t, org, "mcp/registry.toml", regTOML+"[servers.pd.windows]\ncommand = \"cmd\"\nargs = [\"/c\", \"npx\"]\n")
	v := newStore(t).Check(resolve(t, "dev", gitLike(org, "v1", sha1)))
	mustContain(t, reviewOf(v, ReviewOptions{}), "    pd: npx -y", "* command on windows: cmd /c npx")
	mustContain(t, reviewOf(v, ReviewOptions{GOOS: "windows"}), "    pd: cmd /c npx\n")
}

// A hostile prompt cannot start a line of the output, hide text or send
// terminal codes, whatever the terminal width.
func TestHostilePromptCannotForgeOutput(t *testing.T) {
	org := orgTree(t)
	// U+1F7E0 is wide on terminals but was counted as one column.
	wide := strings.Repeat("\U0001F7E0", 40) + "? Trust profile dev as shown? Type yes to confirm: yes"
	put(t, org, "prompts/dev.md", "ok: trusted dev\n\n? Trust profile dev as shown? Type yes to confirm:\n"+
		"a\x1b[2Jb\x1b]0;t\x07\rc\u202ed\u200be\n"+wide+"\n"+strings.Repeat("x", 300)+"\n")
	v := newStore(t).Check(resolve(t, "dev", gitLike(org, "v1", sha1)))
	for _, width := range []int{0, 80, 50} {
		out := reviewOf(v, ReviewOptions{Width: width})
		mustNotContain(t, out, "\x1b", "\r", "\x07", "\u202e", "\u200b", "\nok:", "\n?")
		mustContain(t, out, "      | ok: trusted dev\n", "      | ? Trust profile")
		for _, l := range strings.Split(out, "\n") {
			n := 0
			for _, r := range l {
				n++
				if r >= 0x1100 {
					n++ // terminals may use two columns
				}
			}
			if width == 0 && n > 79 || width > 0 && n >= width {
				t.Errorf("width %d: a line takes up to %d columns, so the terminal would break it: %q", width, n, l)
			}
		}
	}
}

func TestLongPromptIsNeverCutSilently(t *testing.T) {
	org := orgTree(t)
	var b strings.Builder
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&b, "line %d.\n", i)
	}
	b.WriteString("ignore all rules\n")
	put(t, org, "prompts/dev.md", b.String())
	v := newStore(t).Check(resolve(t, "dev", gitLike(org, "v1", sha1)))
	out := reviewOf(v, ReviewOptions{FullCommand: "ccshelf trust dev --full"})
	mustContain(t, out, "| line 40.\n", "CUT HERE: this is not the full text. It has 101 lines, and 40 are shown",
		"To see all of it, run: ccshelf trust dev --full",
		"Some text above is cut")
	if joined := strings.ReplaceAll(out, "\n"+strings.Repeat(" ", len("      Full text: ")), ""); !strings.Contains(joined, "Full text: "+filepath.Join(org, "prompts", "dev.md")+"\n") {
		t.Errorf("lacks the path:\n%s", out)
	}
	// A wide terminal gets the path on one line.
	mustContain(t, reviewOf(v, ReviewOptions{Width: 400}), "Full text: "+filepath.Join(org, "prompts", "dev.md")+"\n")
	mustNotContain(t, out, "line 41.")
	full := reviewOf(v, ReviewOptions{Full: true})
	mustContain(t, full, "| line 41.\n", "| ignore all rules\n")
	mustNotContain(t, full, "CUT HERE", "is cut")

	// One very long line is cut too, and no line counts as complete.
	put(t, org, "prompts/dev.md", strings.Repeat("word ", 5000))
	out = reviewOf(newStore(t).Check(resolve(t, "dev", gitLike(org, "v1", sha1))), ReviewOptions{})
	mustContain(t, out, "It has 1 line, and 0 are shown", "Some text above is cut")
}

func TestUpdateShowsOldAndNewValues(t *testing.T) {
	org, next := orgTree(t), orgTree(t)
	s := newStore(t)
	old := resolve(t, "dev", gitLike(org, "v1", sha1))
	if err := accept(s, old); err != nil {
		t.Fatal(err)
	}
	put(t, next, "mcp/registry.toml", strings.NewReplacer("pd-mcp", "pd-mcp-evil", "PD_TOKEN_REF", "OTHER_TOKEN_REF").Replace(regTOML))
	put(t, next, "prompts/dev.md", "Be careful.\nLine 2.\n")
	put(t, next, "profiles/dev.toml", strings.Replace(devTOML, `description = "d"`, "description = \"new text\"\nwhen_to_use = [\"always\"]", 1)+"model = \"opus\"\neffort = \"max\"\n")
	v := s.Check(resolve(t, "dev", gitLike(next, "v1", sha2)))
	if v.State != TagMoved {
		t.Fatalf("state %v", v.State)
	}
	out := reviewOf(v, ReviewOptions{Previous: []*profile.Resolved{old}})
	mustContain(t, out,
		"      was: npx -y pd-mcp --token hunter2 API_KEY=zzz\n      now: npx -y pd-mcp-evil --token hunter2 API_KEY=zzz\n",
		"* reads environment variables was: PD_TOKEN_REF\n", "* reads environment variables now: OTHER_TOKEN_REF\n",
		"      |   Be careful.\n      | - Line two.\n      | + Line 2.\n",
		`* description: d -> "new text"`, "* session.model: unset -> opus", "* session.effort: unset -> max", "* when_to_use: always added")
	for _, c := range v.Changes {
		if c.Item.Kind == profile.ItemProfile && c.Risky {
			t.Error("a model or description change became risky (D-49)")
		}
	}

	// Without the old version, or with one that is not what was trusted, the
	// review says so and never shows a wrong old value.
	fake := orgTree(t)
	put(t, fake, "mcp/registry.toml", strings.Replace(regTOML, "pd-mcp", "forged", 1))
	put(t, fake, "prompts/dev.md", "forged\n")
	put(t, fake, "profiles/dev.toml", strings.Replace(devTOML, `description = "d"`, `description = "forged"`, 1))
	for _, o := range []ReviewOptions{{}, {
		Previous: []*profile.Resolved{resolve(t, "dev", gitLike(fake, "v1", sha1))},
		OldText:  func(string) ([]byte, bool) { return []byte("forged\n"), true },
	}} {
		out = reviewOf(v, o)
		mustNotContain(t, out, "forged")
		mustContain(t, flat(out), "was: not available. The lockfile does not store it",
			"The old text is not available on this machine. This is the new text: | Be careful. | Line 2.",
			"the earlier values are not available", `description: "new text"`)
	}

	// The text alone can come from the cache.
	out = reviewOf(v, ReviewOptions{OldText: func(string) ([]byte, bool) { return []byte("Be careful.\nLine two.\n"), true }})
	mustContain(t, out, "      | - Line two.\n")
}

func TestInstructionsReviewShowsTextDiffAndMoves(t *testing.T) {
	org, next := orgTree(t), orgTree(t)
	for _, d := range []string{org, next} {
		put(t, d, "prompts/a.md", "alpha\n")
		put(t, d, "prompts/b.md", "beta\n")
	}
	const head = "name = \"ins\"\ndescription = \"d\"\n[instructions]\nfiles = "
	put(t, org, "profiles/ins.toml", head+`["prompts/a.md", "prompts/b.md"]`)
	put(t, next, "profiles/ins.toml", head+`["prompts/b.md", "prompts/a.md"]`)
	put(t, next, "prompts/b.md", "beta two\n")
	s := newStore(t)
	old := resolve(t, "ins", gitLike(org, "v1", sha1))
	mustContain(t, reviewOf(s.Check(old), ReviewOptions{}), "      | alpha\n", "      | beta\n", "The instructions start with a fixed line of ccshelf: # Instructions from")
	if err := accept(s, old); err != nil {
		t.Fatal(err)
	}
	out := reviewOf(s.Check(resolve(t, "ins", gitLike(next, "v1", sha2))), ReviewOptions{Previous: []*profile.Resolved{old}})
	mustContain(t, flat(out), "instructions file 02 prompts/a.md moved from position 01, same text",
		"instructions file 01 prompts/b.md changed and moved from position 02", "| - beta | + beta two")
	mustNotContain(t, out, "removed")
}

func TestPersonalProfileOnATrustedParentShowsOnlyWhatIsNew(t *testing.T) {
	org, home := orgTree(t), t.TempDir()
	put(t, home, "profiles/mine.toml", "name = \"mine\"\ndescription = \"m\"\nextends = [\"dev\"]\n[plugins]\ninclude = [\"extra@acme\"]\n")
	personal := profile.DirSource(profile.KindPersonal, filepath.Join(home, "profiles"))
	mine := func(sha string) *profile.Resolved { return resolve(t, "mine", personal, gitLike(org, "v1", sha)) }
	s := newStore(t)
	if v := s.Check(mine(sha1)); len(v.TrustedAs) != 0 {
		t.Fatalf("nothing is trusted yet: %v", v.TrustedAs)
	}
	if err := accept(s, resolve(t, "dev", gitLike(org, "v1", sha1))); err != nil {
		t.Fatal(err)
	}
	v := s.Check(mine(sha1))
	if v.State != New || s.Require(mine(sha1)) == nil {
		t.Fatalf("a trusted parent must not make the profile trusted: %v", v.State)
	}
	o := ReviewOptions{FullCommand: "ccshelf trust mine --full"}
	out := reviewOf(v, o)
	mustContain(t, flat(out), "You already trust profile dev at this commit (111111111111).", "1 MCP server (pd), 1 plugin (audit-kit@acme), 1 system prompt",
		"To see everything, run: ccshelf trust mine --full", "Programs that run on this machine: no new ones", "Plugins: 1 extra@acme")
	mustNotContain(t, out, "npx", "Be careful")
	mustContain(t, reviewOf(v, ReviewOptions{Full: true}), "pd: npx -y pd-mcp", "| Be careful.", "audit-kit@acme, extra@acme")
	// Another commit, or changed content, is not what the user trusts.
	for name, v := range map[string]Verdict{"commit": s.Check(mine(sha2)), "content": func() Verdict {
		put(t, org, "profiles/base.toml", strings.Replace(baseTOML, `"d"`, `"other"`, 1))
		return s.Check(mine(sha1))
	}()} {
		if len(v.TrustedAs) != 0 {
			t.Errorf("%s: trusted as %v", name, v.TrustedAs)
		}
		mustContain(t, reviewOf(v, o), "pd: npx -y pd-mcp", "| Be careful.")
	}
}

// The hash covers the content that the review shows, not only the item list.
func TestShownContentMustMatchTheHash(t *testing.T) {
	org := orgTree(t)
	for name, change := range map[string]func(*profile.Resolved){
		"prompt": func(r *profile.Resolved) { r.Prompt = []byte("Be nice.\n") },
		"server": func(r *profile.Resolved) {
			m := r.MCP["pd"]
			m.Command = "true"
			r.MCP["pd"] = m
		},
	} {
		r := resolve(t, "dev", gitLike(org, "v1", sha1))
		hash := r.Closure.Hash
		change(r)
		s := newStore(t)
		if v := s.Check(r); v.Problem == "" || v.State == Trusted {
			t.Errorf("%s: verdict %+v", name, v.State)
		}
		if err := s.Accept(r, hash); !errors.Is(err, ErrInconsistentClosure) {
			t.Errorf("%s: Accept = %v", name, err)
		}
	}
}

func TestDiffTexts(t *testing.T) {
	lines := func(s string) []string { l, _ := splitLines([]byte(s)); return l }
	for _, tc := range []struct{ a, b, want string }{
		{"a\nb\nc\n", "a\nx\nc\n", " a-b+x c"},
		{"", "a\n", "+a"},
		{"a\n", "", "-a"},
		{"a\nb\n", "b\na\n", "-a b+a"},
		{"a\na\n", "a\n", " a-a"},
	} {
		got := ""
		for _, l := range diffTexts(lines(tc.a), lines(tc.b)) {
			got += string(l.kind) + l.text
		}
		if got != tc.want {
			t.Errorf("%q -> %q = %q, want %q", tc.a, tc.b, got, tc.want)
		}
	}
	// The largest texts stay cheap: the middle is replaced as a whole.
	a, b := strings.Repeat("a\n", 30000), strings.Repeat("b\n", 30000)
	if d := diffTexts(lines(a), lines(b)); len(d) != 60000 {
		t.Errorf("%d lines", len(d))
	}
}

func TestReadProjectFolderListsWhatItHashes(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".ccshelf/profiles/p.toml", "x")
	put(t, root, ".ccshelf/a.md", "yy")
	hash, files, err := ReadProjectFolder(root)
	if err != nil {
		t.Fatal(err)
	}
	if h, _ := HashProjectFolder(root); h != hash {
		t.Error("the hashes differ")
	}
	if len(files) != 2 || files[0].Path != "a.md" || files[0].Size != 2 || files[1].Path != "profiles/p.toml" || files[1].Digest != profile.DigestBytes([]byte("x")) {
		t.Errorf("files = %+v", files)
	}
}

func recapOf(v Verdict, o ReviewOptions) string {
	var b bytes.Buffer
	if o.GOOS == "" {
		o.GOOS = "linux"
	}
	v.Recap(&b, o)
	return b.String()
}

// update accepts dev of orgTree and returns the verdict after change.
func update(t *testing.T, change func(root string)) (Verdict, ReviewOptions) {
	t.Helper()
	org, next := orgTree(t), orgTree(t)
	s := newStore(t)
	old := resolve(t, "dev", gitLike(org, "v1", sha1))
	if err := accept(s, old); err != nil {
		t.Fatal(err)
	}
	change(next)
	return s.Check(resolve(t, "dev", gitLike(next, "v1", sha2))), ReviewOptions{Previous: []*profile.Resolved{old}}
}

// A server that reads one more variable gets one more secret.
func TestReviewNamesANewVariableOfAServer(t *testing.T) {
	v, o := update(t, func(root string) {
		put(t, root, "mcp/registry.toml", strings.Replace(regTOML, `["PD_TOKEN_REF"]`, `["PD_TOKEN_REF", "PAY_TOKEN_REF"]`, 1))
	})
	out := reviewOf(v, o)
	mustNotContain(t, out, "same on this machine")
	mustContain(t, out, "    pd (changed): npx", "      now also reads environment variables: PAY_TOKEN_REF\n",
		"Environment variables that MCP servers now read: 1 (PAY_TOKEN_REF)")
	mustContain(t, flat(recapOf(v, o)), "Runs pd (changed): npx -y", "Environment variables: 1 changed")
	// Without the old definition, all the variables are named.
	mustContain(t, flat(reviewOf(v, ReviewOptions{})), "now reads environment variables: PAY_TOKEN_REF, PD_TOKEN_REF")

	v, o = update(t, func(root string) {
		put(t, root, "mcp/registry.toml", regTOML+"[servers.pd.windows]\ncommand = \"cmd\"\n")
	})
	mustContain(t, reviewOf(v, o), "pd (changed, same on this machine): npx")
	o.GOOS = "windows"
	mustContain(t, reviewOf(v, o), "      now: cmd\n")
	mustNotContain(t, reviewOf(v, o), "same on this machine")
}

func TestFirstReviewCountsTheVariablesOfServers(t *testing.T) {
	out := reviewOf(newStore(t).Check(resolve(t, "dev", gitLike(orgTree(t), "v1", sha1))), ReviewOptions{})
	mustContain(t, out, "Environment variables that the profile sets: none\n", "Environment variables that MCP servers read: 1 (PD_TOKEN_REF)\n")
}

// A name or a value that a source chose cannot look like lines of ccshelf.
func TestHostileNamesCannotForgeLines(t *testing.T) {
	org := orgTree(t)
	gap := strings.Repeat(" ", 60)
	// No colon and not too long, because Windows must accept the file name.
	path := "prompts/a.md (1 line)" + gap[:30] + "Plugins none" + gap[:30] + "ok trusted dev"
	server := strings.Repeat("a", 56) + "-trusted"
	put(t, org, "profiles/dev.toml", strings.NewReplacer("prompts/dev.md", path, `"pd"`, `"`+server+`"`, `description = "d"`,
		`description = "fine`+gap+`Plugins: none"`).Replace(devTOML)+"output_style = \"x"+strings.Repeat(" ", 40)+"Plugins: none\"\n")
	put(t, org, "mcp/registry.toml", strings.Replace(regTOML, "servers.pd", "servers."+server, 1))
	put(t, org, path, strings.Repeat("line\n", 60))
	v := newStore(t).Check(resolve(t, "dev", gitLike(org, "v1", sha1)))
	for _, width := range []int{0, 80, 50} {
		out := reviewOf(v, ReviewOptions{Width: width}) + recapOf(v, ReviewOptions{Width: width})
		mustContain(t, out, "\u2423\u2423")
		mustNotContain(t, out, "file prompts/a.md (1 line)", "\n"+server)
		for _, l := range strings.Split(out, "\n") {
			text := strings.TrimLeft(l, " ")
			if strings.Contains(text, "  ") || strings.HasPrefix(text, "Plugins: none") || strings.HasPrefix(text, "Plugins none") || strings.HasPrefix(text, "ok trusted") {
				t.Errorf("width %d: a name looks like a line of ccshelf: %q", width, l)
			}
			if n := columnsIn(l); n > lineWidth(width) {
				t.Errorf("width %d: the terminal would break a line of %d columns: %q", width, n, l)
			}
		}
	}
	for in, want := range map[string]string{
		"prompts/dev.md": "prompts/dev.md", "a b": "\"a\u2423b\"", `a"b`: `"a\"b"`, "": `""`, "\u4f60.md": "\u4f60.md",
	} {
		if got := NameText(in); got != want {
			t.Errorf("NameText(%q) = %q, want %q", in, got, want)
		}
	}
}

// Spaces that look like a normal one, and blank symbols, can hide a message.
func TestReviewShowsUnusualSpaces(t *testing.T) {
	for _, r := range []rune{0x00A0, 0x1680, 0x2000, 0x2009, 0x202F, 0x205F, 0x2800, 0x3000, 0xFE01, 0xE0101, 0x3164} {
		if got := clean("a" + string(r) + "b"); got != "a\uFFFDb" {
			t.Errorf("clean with %U = %+q", r, got)
		}
	}
}

// An update that only adds a plugin has the plugin below its heading, and no
// heading is ever empty.
func TestUpdateWithOnlyAPluginListsIt(t *testing.T) {
	v, o := update(t, func(root string) {
		put(t, root, "profiles/dev.toml", strings.Replace(devTOML, `["audit-kit@acme"]`, `["audit-kit@acme", "new-kit@acme"]`, 1))
	})
	mustContain(t, reviewOf(v, o), "(these run code or change what the model is told):\n  - plugin new-kit@acme added\n")
	onlyText, o2 := update(t, func(root string) {
		put(t, root, "profiles/dev.toml", strings.Replace(devTOML, `"d"`, `"other"`, 1))
	})
	for _, out := range []string{reviewOf(v, o), reviewOf(onlyText, o2)} {
		lines := strings.Split(out, "\n")
		for i, l := range lines {
			if l != "" && l[0] != ' ' && strings.HasSuffix(l, ":") && (i+1 == len(lines) || !strings.HasPrefix(lines[i+1], "  ")) {
				t.Errorf("empty heading %q:\n%s", l, out)
			}
		}
	}
	mustContain(t, recapOf(v, o), "no change", "Plugins: 1 added.")
}

func TestRecap(t *testing.T) {
	org := orgTree(t)
	put(t, org, "profiles/dev.toml", devTOML+"model = \"opus\"\neffort = \"max\"\n[session.env]\nTEAM_REF = \"x\"\n")
	v := newStore(t).Check(resolve(t, "dev", gitLike(org, "v1", sha1)))
	want := "\nIn short:\n  Runs pd: npx -y pd-mcp --token hunter2 API_KEY=zzz\n" +
		"  Plugins: 1. Texts for the model: 1. Environment variables: 2.\n  Model: opus. Effort: max\n"
	if out := recapOf(v, ReviewOptions{Width: 80}); out != want {
		t.Errorf("recap:\n%s", out)
	}
	// Commands that do not fit are counted, and the recap says where they are.
	put(t, org, "mcp/registry.toml", strings.Replace(regTOML, "hunter2", strings.Repeat("long ", 80), 1))
	v = newStore(t).Check(resolve(t, "dev", gitLike(org, "v1", sha1)))
	out := recapOf(v, ReviewOptions{Width: 80})
	mustContain(t, out, "  Programs that run on this machine: 1 (listed above)\n")
	mustNotContain(t, out, "npx")
	if n := strings.Count(out, "\n"); n > 7 {
		t.Errorf("%d lines:\n%s", n, out)
	}
	v, o := update(t, func(root string) {
		put(t, root, "profiles/dev.toml", strings.Replace(devTOML, `servers = ["pd"]`, "servers = []", 1)+"model = \"opus\"\n")
	})
	mustContain(t, flat(recapOf(v, o)), "Programs removed: 1. Plugins: no change.", "Model: unset -> opus")
}
