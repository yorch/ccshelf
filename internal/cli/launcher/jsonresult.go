package launcher

import (
	"bytes"
	"io"
	"strings"

	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/ui"
)

// The data of the --json results of the commands that write. The kinds and the
// fields are part of the contract in docs/design/cli.md, "JSON output".

// trustResult is the data of kind "trust".
type trustResult struct {
	Profile        string `json:"profile"`
	ClosureHash    string `json:"closure_hash"`
	AlreadyTrusted bool   `json:"already_trusted"`
	// Review is the text that a run without --json prints on stdout.
	Review string `json:"review,omitempty"`
}

// trustProjectResult is the data of kind "trust-project".
type trustProjectResult struct {
	Path           string `json:"path"`
	FolderHash     string `json:"folder_hash"`
	AlreadyTrusted bool   `json:"already_trusted"`
	// Enabled is trust.trust_project_profiles. When it is false, the profiles
	// of the folder stay off.
	Enabled bool   `json:"enabled"`
	Review  string `json:"review,omitempty"`
}

// trustRevokeResult is the data of kind "trust-revoke". It has one of the two.
type trustRevokeResult struct {
	Profile     string `json:"profile,omitempty"`
	ProjectPath string `json:"project_path,omitempty"`
}

// newResult is the data of kind "new".
type newResult struct {
	Name    string `json:"name"`
	Scope   string `json:"scope"`
	Path    string `json:"path"`
	Created bool   `json:"created"`
}

// initResult is the data of kind "init".
type initResult struct {
	Path        string            `json:"path"`
	Created     bool              `json:"created"`
	Changed     bool              `json:"changed"`
	Backup      string            `json:"backup,omitempty"`
	ProfilesDir string            `json:"profiles_dir"`
	Sources     []configSourceRow `json:"sources"`
	UpdateMode  string            `json:"update_mode"`
	Account     *initAccount      `json:"account,omitempty"`
}

type initAccount struct {
	Name    string   `json:"name"`
	Dir     string   `json:"dir"`
	Created bool     `json:"created"`
	Steps   []string `json:"steps"`
}

// editPathResult is the data of kind "edit-path".
type editPathResult struct {
	Profile string `json:"profile"`
	Path    string `json:"path"`
}

// writeResult writes v as the result of a command that was given --json. It
// writes nothing otherwise.
func writeResult(cc *clicore.Context, kind string, v any) error {
	if !cc.Mode.JSON {
		return nil
	}
	return ui.WriteJSON(cc.Streams.Out, kind, v)
}

// reviewText receives the text of a trust review. With --json, stdout holds
// one JSON document, so the text goes into the result or the error instead.
type reviewText struct {
	io.Writer
	buf *bytes.Buffer
}

func newReviewText(cc *clicore.Context) reviewText {
	if !cc.Mode.JSON {
		return reviewText{Writer: cc.Streams.Out}
	}
	b := &bytes.Buffer{}
	return reviewText{Writer: b, buf: b}
}

// text returns the held text, or "" when it went to stdout.
func (r reviewText) text() string {
	if r.buf == nil {
		return ""
	}
	return strings.TrimRight(r.buf.String(), "\n")
}

// dataError adds machine-readable data to an error. Only --json shows it.
type dataError struct {
	error
	data map[string]any
}

// Unwrap keeps the exit code and the hint of the wrapped error.
func (e dataError) Unwrap() error { return e.error }

// ErrorData returns the data for the JSON error.
func (e dataError) ErrorData() map[string]any { return e.data }
