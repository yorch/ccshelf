package launcher

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yorch/ccshelf/internal/ui"
)

func TestLsRefreshShowsAMovedRef(t *testing.T) {
	h, rem := newBranchHarness(t, "")
	h.trustBranchSeo(t)
	rem.head = branchSHA2
	h.mustRun("ls")
	if strings.Contains(h.errb.String(), "now points to") {
		t.Errorf("plain ls does not read the head:\n%s", h.errb)
	}
	h.mustRun("ls", "--refresh")
	for _, want := range []string{"branch main", "now points to commit 222222222222", "you trusted 111111111111", "untrusted update of: seo.", "ccshelf trust <profile>"} {
		if !strings.Contains(h.errb.String(), want) {
			t.Errorf("lacks %q:\n%s", want, h.errb)
		}
	}
	h.mustRun("--config", h.configFile(), "ls", "--refresh")
	word, err := ui.QuotePOSIX(h.configFile())
	if err != nil {
		t.Fatal(err)
	}
	if want := "ccshelf --config " + word + " trust <profile>"; !strings.Contains(h.errb.String(), want) {
		t.Errorf("lacks %q:\n%s", want, h.errb)
	}
	h.g.ConfigPath = ""
	h.mustRun("ls", "--refresh", "--json")
	var doc struct {
		Data []lsRow `json:"data"`
	}
	if err := json.Unmarshal(h.out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	for _, r := range doc.Data {
		if (r.Update != nil) != (r.Name == "seo") {
			t.Errorf("%s: update %+v", r.Name, r.Update)
		}
		if r.Name == "seo" && (r.Update.Commit != branchSHA2 || r.Update.TrustedCommit != branchSHA1 || r.Update.Ref != "branch:main") {
			t.Errorf("update = %+v", r.Update)
		}
	}
	if got := recordedCommit(t, "seo"); got != branchSHA1 {
		t.Errorf("ls changed the trust record: %s", got)
	}
}
