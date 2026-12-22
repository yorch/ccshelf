package launcher

import "testing"

func TestDiffMissingArgumentHintNamesBothProfiles(t *testing.T) {
	h := newHarness(t)
	if code := h.run("diff"); code != 2 {
		t.Fatalf("exit %d", code)
	}
	h.wantErr("ccshelf diff <profile-a> <profile-b>")
}
