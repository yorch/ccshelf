package shellinit

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestGeneratePowershellAlias(t *testing.T) {
	a, err := Generate("powershell", "windows", []string{"sre"}, winExe)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Generate(Pwsh, "windows", []string{"sre"}, winExe)
	if err != nil || a != b {
		t.Errorf("alias differs: %v\n%s", err, a)
	}
}

func TestPwshForwardsPipelineInput(t *testing.T) {
	s, err := Generate(Pwsh, "windows", []string{"sre"}, winExe)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, "$MyInvocation.ExpectingInput) { $input | & ") {
		t.Errorf("no pipeline forwarding: %s", s)
	}
}

func TestWriteCmdShimsOffWindowsSaysWhy(t *testing.T) {
	_, err := WriteCmdShims(t.TempDir(), []string{"sre"}, "/usr/bin/ccshelf")
	if err == nil || !strings.Contains(err.Error(), "run on Windows") {
		t.Errorf("err = %v", err)
	}
}

func TestWriteCmdShimsSyncs(t *testing.T) {
	old := syncFile
	t.Cleanup(func() { syncFile = old })
	syncFile = func(*os.File) error { return errors.New("disk gone") }
	dir := t.TempDir()
	if _, err := WriteCmdShims(dir, []string{"sre"}, winExe); err == nil || !strings.Contains(err.Error(), "disk gone") {
		t.Errorf("err = %v", err)
	}
	if e, err := os.ReadDir(dir); err != nil || len(e) != 0 {
		t.Errorf("left behind: %v %v", e, err)
	}
}
