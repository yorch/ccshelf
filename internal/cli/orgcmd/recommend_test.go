package orgcmd

import (
	"context"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/catalog"
	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/ui"
)

// project makes a fictional infrastructure project directory.
func project(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	write(t, d, "main.tf", "terraform {}\n")
	write(t, d, "kustomization.yaml", "resources: []\n")
	return d
}

func TestRecommend(t *testing.T) {
	h := newHarness(t, copyExample(t))
	dir := project(t)
	r := h.run("recommend", "--dir", dir)
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.err)
	}
	if !strings.Contains(r.out, "sre-kit@acme") || !strings.Contains(r.out, "KIND") {
		t.Errorf("out:\n%s", r.out)
	}

	j := h.run("--json", "recommend", "--dir", dir)
	kind, data := decode(t, j.out)
	recs, _ := data["recommendations"].([]any)
	if kind != "recommend" || len(recs) == 0 {
		t.Fatalf("json: %v %v", kind, data)
	}
	first := recs[0].(map[string]any)
	if first["kind"] == "" || first["name"] == "" || first["score"].(float64) <= 0 {
		t.Errorf("first = %v", first)
	}
	again := h.run("--json", "recommend", "--dir", dir)
	if again.out != j.out {
		t.Error("recommend is not deterministic")
	}
	one := h.run("--json", "recommend", "--dir", dir, "--limit", "1")
	if _, d := decode(t, one.out); len(d["recommendations"].([]any)) != 1 {
		t.Errorf("limit: %v", d)
	}
}

func TestRecommendEmptyAndErrors(t *testing.T) {
	h := newHarness(t, copyExample(t))
	empty := t.TempDir()
	if r := h.run("recommend", "--dir", empty); r.code != 0 || !strings.Contains(r.out, "no suggestions") {
		t.Errorf("empty dir: %d %s", r.code, r.out)
	}
	if _, d := decode(t, h.run("--json", "recommend", "--dir", empty).out); d["recommendations"] == nil {
		t.Error("recommendations must be [] not null")
	}
	if r := h.run("recommend", "--dir", empty+"-missing"); r.code != 1 || !strings.Contains(r.err, "project directory") {
		t.Errorf("missing dir: %d %s", r.code, r.err)
	}
	if r := h.run("recommend", "--limit", "-2"); r.code != ui.ExitUsage {
		t.Errorf("negative limit: %d", r.code)
	}
	// Default directory is the working directory.
	h.cwd = project(t)
	if r := h.run("recommend"); r.code != 0 || !strings.Contains(r.out, "sre-kit@acme") {
		t.Errorf("cwd default: %d %s", r.code, r.out)
	}
}

// The starter's frontend profile says "React, CSS and accessibility work" only
// in its description. A React project must find it, and unrelated projects must
// not.
func TestRecommendFindsAProfileByDescription(t *testing.T) {
	h := newHarness(t, copyExample(t))
	profiles := func(files map[string]string) []string {
		t.Helper()
		dir := t.TempDir()
		for name, body := range files {
			write(t, dir, name, body)
		}
		r := h.run("--json", "recommend", "--limit", "0", "--dir", dir)
		if r.code != 0 {
			t.Fatalf("%d %s", r.code, r.err)
		}
		_, data := decode(t, r.out)
		var out []string
		for _, x := range data["recommendations"].([]any) {
			if m := x.(map[string]any); m["kind"] == "profile" {
				out = append(out, m["name"].(string))
			}
		}
		return out
	}
	react := map[string]string{"package.json": `{"dependencies":{"react":"^18"}}`, "src/App.tsx": "x", "src/app.css": "x"}
	if got := strings.Join(profiles(react), ","); got != "frontend" {
		t.Errorf("React project: %q, want frontend", got)
	}
	if got := strings.Join(profiles(map[string]string{"package.json": `{"dependencies":{"react":"^18"}}`}), ","); got != "frontend" {
		t.Errorf("React project without JSX files: %q, want frontend", got)
	}
	for name, files := range map[string]map[string]string{
		"go with a docs page": {"go.mod": "module example.com/x\n", "main.go": "package main", "docs/index.html": "x", "docs/site.css": "x", "Makefile": "all:\n", "README.md": "x"},
		"python":              {"pyproject.toml": "[project]\n", "app/content.py": "x", "docs/search.md": "x"},
		"rust":                {"Cargo.toml": "[package]\n", "src/main.rs": "x", "style.yaml": "x"},
	} {
		if got := profiles(files); len(got) != 0 {
			t.Errorf("%s: suggested %v", name, got)
		}
	}
}

// A published catalog.json lists the plugins of each profile, so they count
// there as they do in a checkout.
func TestRecommendUsesThePluginsOfAPublishedCatalog(t *testing.T) {
	h := newHarness(t, "")
	h.catalog = func(context.Context, *clicore.Context) (*clicore.CatalogData, error) {
		return &clicore.CatalogData{Source: "https://example.com/catalog.json", Catalog: &catalog.Catalog{
			Plugins:  []catalog.Entry{{Name: "ui-kit", Marketplace: "acme", Tags: []string{"react", "css"}}},
			Profiles: []catalog.ProfileInfo{{Name: "team", Plugins: []string{"ui-kit@acme"}}, {Name: "other"}},
		}}, nil
	}
	dir := t.TempDir()
	write(t, dir, "package.json", `{"dependencies":{"react":"^18"}}`)
	write(t, dir, "src/App.tsx", "x")
	write(t, dir, "src/app.css", "x")
	r := h.run("recommend", "--dir", dir)
	if r.code != 0 || !strings.Contains(r.out, "the included plugin ui-kit@acme mentions") || strings.Contains(r.out, "other") {
		t.Fatalf("%d\n%s\n%s", r.code, r.out, r.err)
	}
}
