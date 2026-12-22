package profile_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	toml "github.com/pelletier/go-toml/v2"

	"github.com/yorch/ccshelf/internal/catalog/catalogtest"
	"github.com/yorch/ccshelf/internal/names"
	"github.com/yorch/ccshelf/internal/profile"
)

// schemaProblems validates a TOML manifest against schema.
func schemaProblems(t *testing.T, schema map[string]any, raw []byte) []string {
	t.Helper()
	var doc map[string]any
	if err := toml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return catalogtest.Validate(schema, v)
}

// parserOnly lists the invalid fixtures whose rule the schema does not state,
// with the reason. "syntax" is not TOML, so it has no document to validate.
var parserOnly = map[string]string{
	"syntax":               "not TOML",
	"deprecated-no-super":  "rule across two keys",
	"super-not-deprecated": "rule across two keys",
	"include-exclude":      "rule across two lists",
	"skill-conflict":       "rule across two lists",
	"control-chars":        "free text",
	"env-newline-value":    "free text",
}

func TestSchemaAgreesWithTheParserOnFixtures(t *testing.T) {
	schema := catalogtest.LoadSchema(t, "profile.schema.json")
	for _, kind := range []string{"valid", "invalid"} {
		files, err := filepath.Glob(filepath.Join("testdata", kind, "*.toml"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no %s fixtures: %v", kind, err)
		}
		for _, f := range files {
			name := strings.TrimSuffix(filepath.Base(f), ".toml")
			t.Run(kind+"/"+name, func(t *testing.T) {
				if name == "syntax" {
					return
				}
				raw, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				probs := schemaProblems(t, schema, raw)
				_, listed := parserOnly[name]
				if wantProblems := kind == "invalid" && !listed; wantProblems != (len(probs) > 0) {
					t.Errorf("schema problems = %v, want problems: %t", probs, wantProblems)
				}
			})
		}
	}
}

func TestSchemaAgreesWithTheParserOnValues(t *testing.T) {
	schema := catalogtest.LoadSchema(t, "profile.schema.json")
	const arn = "arn:aws:bedrock:us-east-1:123456789012:inference-profile/us.anthropic.claude-sonnet-4-5-20250929-v1:0"
	model := func(m string) string { return fmt.Sprintf("name = \"x\"\n[session]\nmodel = %q\n", m) }
	skill := func(s string) string { return fmt.Sprintf("name = \"x\"\n[skills]\noff = [%q]\n", s) }
	prompt := func(p string) string {
		return "name = \"x\"\n[session]\nappend_system_prompt_file = \"" + p + "\"\n"
	}
	files := func(p string) string { return "name = \"x\"\n[instructions]\nfiles = [\"" + p + "\"]\n" }
	for name, tt := range map[string]struct {
		toml string
		ok   bool
	}{
		"model alias":              {model("opus[1m]"), true},
		"model arn":                {model(arn), true},
		"model leading slash":      {model("/x"), false},
		"model leading dash":       {model("-x"), false},
		"model 128":                {model(strings.Repeat("m", 128)), true},
		"model 129":                {model(strings.Repeat("m", 129)), false},
		"skill 256":                {skill(strings.Repeat("s", 256)), true},
		"skill 257":                {skill(strings.Repeat("s", 257)), false},
		"prompt":                   {prompt("prompts/a b/é.md"), true},
		"prompt escape":            {prompt(`prompts/x\u001b[2Jz.md`), false},
		"prompt tab":               {prompt(`prompts/x\tz.md`), false},
		"prompt newline":           {prompt(`prompts/x\nz.md`), false},
		"prompt C1":                {prompt(`prompts/x\u009bz.md`), false},
		"prompt bidi":              {prompt(`prompts/x\u202ez.md`), false},
		"prompt zero width":        {prompt(`prompts/x\u200bz.md`), false},
		"instructions escape":      {files(`prompts/x\u001b[2Jz.md`), false},
		"instructions":             {files(`prompts/x.md`), true},
		"env value too long":       {"name = \"x\"\n[session.env]\nA_REF = \"" + strings.Repeat("v", 4097) + "\"\n", false},
		"env value at the maximum": {"name = \"x\"\n[session.env]\nA_REF = \"" + strings.Repeat("v", 4096) + "\"\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := profile.Parse([]byte(tt.toml), ""); (err == nil) != tt.ok {
				t.Errorf("parser: %v, want ok = %t", err, tt.ok)
			}
			if probs := schemaProblems(t, schema, []byte(tt.toml)); (len(probs) == 0) != tt.ok {
				t.Errorf("schema: %v, want ok = %t", probs, tt.ok)
			}
		})
	}
}

func TestSchemaPatternsAreTheSharedOnes(t *testing.T) {
	schema := catalogtest.LoadSchema(t, "profile.schema.json")
	at := func(path ...string) any {
		var v any = schema
		for _, p := range path {
			v = v.(map[string]any)[p]
		}
		return v
	}
	if got := at("properties", "session", "properties", "model", "pattern"); got != names.Model.String() {
		t.Errorf("model pattern = %v, want %s", got, names.Model)
	}
	if got := at("$defs", "skillName", "pattern"); got != names.Skill.String() {
		t.Errorf("skill pattern = %v, want %s", got, names.Skill)
	}
	for def, want := range map[string]string{"pluginId": names.PluginID.String(), "profileName": names.Profile.String()} {
		if got := at("$defs", def, "pattern"); got != want {
			t.Errorf("schema %s pattern = %v, want %s", def, got, want)
		}
	}
	if got := at("properties", "account", "pattern"); got != names.Account.String() {
		t.Errorf("schema account pattern = %v, want %s", got, names.Account)
	}
}
