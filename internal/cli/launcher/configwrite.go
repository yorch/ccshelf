package launcher

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/ui"
)

// cfgFile is an existing configuration file as it was read: the exact bytes
// (the write is refused if they change) and what they parse to.
type cfgFile struct {
	path string
	raw  []byte
	cfg  *config.Config
	// unlock releases the configuration lock. It is nil when the command did
	// not take the lock before it read the file.
	unlock func()
	// lockErr is why the lock could not be taken before the read. It matters
	// only to a command that then has something to write.
	lockErr error
	// invalid is true when raw does not parse. cfg is then the defaults.
	invalid bool
}

// close releases the lock that openConfigFile took, if any.
func (f *cfgFile) close() {
	if f.unlock != nil {
		f.unlock()
	}
}

// asksNothing reports whether a "config" subcommand runs without a prompt:
// there is no terminal, or --yes is given and complete says that no value is
// missing. Only then can it hold the configuration lock from the read to the
// write.
func asksNothing(cc *clicore.Context, yes, complete bool) bool {
	return !canPrompt(cc) || (yes && complete)
}

// lockConfig takes the lock of the configuration file (see config.Lock).
func lockConfig(ctx context.Context, path string) (func(), error) {
	release, err := config.Lock(ctx, path)
	switch {
	case errors.Is(err, config.ErrLocked):
		return nil, ui.Failure(withHint(fmt.Errorf("%w, nothing written", err), "run the command again when the other command is done"))
	case err != nil:
		return nil, fmt.Errorf("locking the configuration: %w", err)
	}
	return release, nil
}

// openConfigFile reads the configuration for a command that changes it. With
// lock, it takes the configuration lock first, and the caller must close the
// result. When it cannot take the lock, it still reads the file, so that a
// usage error or a change without effect ends as usual. The write then fails. A missing file is a failure with a hint: only ccshelf init and
// ccshelf account add create the file.
func openConfigFile(ctx context.Context, cc *clicore.Context, lock bool) (*cfgFile, error) {
	path, err := configPath(cc)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, ui.Failure(withHint(fmt.Errorf("there is no configuration file at %s", ui.SanitizeLine(path)),
			"create it first with: ccshelf init"))
	case err != nil:
		return nil, ui.Failure(fmt.Errorf("checking %s: %w", ui.SanitizeLine(path), err))
	case fi.Mode()&fs.ModeSymlink != 0:
		return nil, ui.Failure(withHint(fmt.Errorf("%s is a symbolic link", ui.SanitizeLine(path)),
			"ccshelf never replaces a link. Point --config at the real file"))
	case !fi.Mode().IsRegular():
		return nil, ui.Failure(fmt.Errorf("%s is not a regular file", ui.SanitizeLine(path)))
	}
	f := &cfgFile{path: path}
	if lock {
		f.unlock, f.lockErr = lockConfig(ctx, path)
		if ctx.Err() != nil {
			f.close()
			return nil, ctx.Err()
		}
	}
	if f.raw, err = config.ReadFile(path); err != nil {
		f.close()
		return nil, ui.Failure(err)
	}
	if f.cfg, err = config.ParseUnexpanded(f.raw, path); err != nil {
		f.close()
		return nil, ui.Failure(withHint(err, "fix it with: ccshelf config edit"))
	}
	return f, nil
}

// clone returns a deep copy of the configuration, safe to change.
func (f *cfgFile) clone() *config.Config {
	c := *f.cfg
	c.Sources = append([]config.SourceConfig(nil), f.cfg.Sources...)
	c.Update.AssetHosts = append([]string(nil), f.cfg.Update.AssetHosts...)
	c.Accounts = make(map[string]config.Account, len(f.cfg.Accounts))
	for k, v := range f.cfg.Accounts {
		c.Accounts[k] = v
	}
	return &c
}

// writePlan is one change to the configuration file.
type writePlan struct {
	file *cfgFile
	// next is the new configuration, encoded on write (comments are lost).
	next *config.Config
	// nextRaw, for "config edit", is the new text, written as it is.
	nextRaw []byte
	// note is printed under the summary, for example that nothing is fetched.
	note string
	yes  bool
	// pin, for "config source pin", is what the command learned about the
	// source before it took the lock.
	pin *pinCheck
	// rec, when set, means the change was gathered by prompts: the equivalent
	// flag command is printed after a successful write.
	rec *ui.Recorder
}

type changeResult struct {
	Path           string   `json:"path"`
	Changed        bool     `json:"changed"`
	Backup         string   `json:"backup,omitempty"`
	Weakening      []string `json:"weakening"`
	CommentsLost   bool     `json:"comments_dropped"`
	NothingFetched bool     `json:"nothing_fetched_or_trusted"`
	// Only for "config source pin" with a new ref or branch: the commit whose
	// lists were compared (empty when none could be read), and the result.
	CheckedCommit string `json:"checked_commit,omitempty"`
	Protection    string `json:"protection,omitempty"`
}

// commit shows what changes, asks when there is a terminal, and writes. It is
// the single path of every writing "config" subcommand.
func (l *launcher) commitConfig(ctx context.Context, cc *clicore.Context, w *writePlan) error {
	f := w.file
	next := w.next
	var data []byte
	var same bool
	if w.nextRaw != nil {
		var err error
		if next, err = config.ParseUnexpanded(w.nextRaw, f.path); err != nil {
			return ui.Failure(err)
		}
		data = w.nextRaw
		same = string(w.nextRaw) == string(f.raw)
	} else {
		if err := next.ValidateUnexpanded(); err != nil {
			return invalidChange(err)
		}
		var err error
		if data, err = config.EncodeUnexpanded(next); err != nil {
			return ui.Failure(err)
		}
		cur, err := config.EncodeUnexpanded(f.cfg)
		if err != nil {
			return ui.Failure(err)
		}
		same = string(cur) == string(data)
	}
	// The diff is between the file as it is and the exact bytes that would be
	// written, so whatever re-encoding changes (comments, layout, empty
	// tables) is visible.
	before, after := splitLines(string(f.raw)), splitLines(string(data))
	res := changeResult{Path: f.path, Weakening: []string{}, NothingFetched: true}
	diff := diffLines(before, after)
	if same && w.pin != nil {
		return l.acceptPin(ctx, cc, w, next, res)
	}
	if same {
		return finishNoChange(cc, res)
	}
	res.Changed = true
	res.Weakening = append(res.Weakening, config.Weakening(f.cfg, next)...)
	lost, err := l.compareProtection(ctx, cc, f.cfg, next, w.pin)
	if err != nil {
		return err
	}
	note := w.note
	if w.pin != nil {
		res.NothingFetched = !w.pin.network
		res.CheckedCommit, res.Protection = w.pin.next.commit, w.pin.result(lost)
		if res.CheckedCommit != "" {
			checked := fmt.Sprintf("Checked %s at commit %s.", pinLabel(next.Sources[w.pin.index]), shortSHA(res.CheckedCommit))
			if res.Protection == protectionKept {
				checked += " No plugin or MCP server loses its protection."
			}
			note = checked + " " + note
		}
	}
	res.Weakening = append(res.Weakening, lost...)
	if f.invalid {
		res.Weakening = append(res.Weakening, invalidConfigReason(f.path))
	}
	res.CommentsLost = w.nextRaw == nil && config.HasComment(f.raw)
	weak := len(res.Weakening) > 0
	interactive := canPrompt(cc)

	unreachable := w.pin != nil && w.pin.next.unreachable
	if weak && !interactive && !w.yes {
		if unreachable {
			return ui.Usage(pinNotChecked(res.Weakening))
		}
		return ui.Usage(weakeningNeedsYes(res.Weakening))
	}
	if interactive || weak {
		out := cc.Streams.Err
		fmt.Fprintf(out, "Change to %s (nothing has been written):\n", ui.SanitizeLine(f.path))
		const maxShown = 60
		for i, ln := range diff {
			if i == maxShown {
				fmt.Fprintf(out, "  ... and %d more changed lines\n", len(diff)-maxShown)
				break
			}
			fmt.Fprintf(out, "  %s\n", ui.SanitizeLine(ln))
		}
		if note != "" {
			fmt.Fprintf(out, "  %s\n", ui.SanitizeLine(note))
		}
	}
	warnWeakening(cc, res.Weakening)
	if res.CommentsLost {
		warnCommentsDropped(cc, f.path)
	}
	if interactive && !w.yes {
		if unreachable {
			fmt.Fprintln(cc.Streams.Err, "ccshelf did not check that the new version exists. To check it, answer n. Then check the network and your access to the repository, and run the command again.")
		}
		if err := confirmConfigWrite(ctx, cc); err != nil {
			return err
		}
	}
	// A cancellation must be seen after the last prompt and before the write,
	// even if a prompter answered after its context ended.
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.lockErr != nil {
		return f.lockErr
	}
	if f.unlock == nil {
		release, err := lockConfig(ctx, f.path)
		if err != nil {
			return err
		}
		defer release()
	}
	if beforeConfigSave != nil {
		beforeConfigSave()
	}
	res.Backup, err = config.SaveRawChecked(f.path, data, f.raw)
	switch {
	case errors.Is(err, config.ErrChangedWhileEditing):
		return ui.Failure(withHint(fmt.Errorf("%s changed while editing, nothing written", ui.SanitizeLine(f.path)),
			"run the command again to start from the current file"))
	case err != nil:
		return ui.Failure(fmt.Errorf("writing the configuration: %w", err))
	}
	l.recordChangeOrWarn(ctx, cc, f.cfg, next, w.pin)
	if cc.Mode.JSON {
		return ui.WriteJSON(cc.Streams.Out, "config-change", res)
	}
	okf(cc, "wrote %s", f.path)
	okf(cc, "the previous file is kept as %s", config.BackupPath(f.path))
	if note != "" && !(interactive || weak) {
		fmt.Fprintf(cc.Streams.Err, "  %s\n", ui.SanitizeLine(note))
	}
	if w.rec != nil {
		printEquivalent(cc, w.rec)
	}
	return nil
}

// invalidChange is the refusal of a change that makes the configuration
// invalid.
func invalidChange(err error) error {
	return ui.Usage(fmt.Errorf("configuration: %s", renumberSources(err.Error())))
}

// weakeningNeedsYes is the refusal of a weakening change without a terminal and
// without --yes.
func weakeningNeedsYes(reasons []string) error {
	return withHint(fmt.Errorf("this change weakens a security setting and needs --yes: %s", ui.SanitizeLine(strings.Join(reasons, ", and "))),
		"re-run with --yes to confirm it, or leave it as it is")
}

// pinNotChecked is weakeningNeedsYes for a pin whose new version could not be
// fetched. A second try is better than --yes.
func pinNotChecked(reasons []string) error {
	return withHint(fmt.Errorf("ccshelf could not check the new version, so nothing is written: %s", ui.SanitizeLine(strings.Join(reasons, ", and "))),
		"check the network and your access to the repository, and run the command again. To write the new version without a check, add --yes. ccshelf then does not know whether the version exists or what it protects")
}

func warnWeakening(cc *clicore.Context, reasons []string) {
	for _, reason := range reasons {
		warnf(cc, "this weakens a security setting: %s", ui.SanitizeLine(reason))
	}
}

// confirmConfigWrite asks the default-no question before a write.
func confirmConfigWrite(ctx context.Context, cc *clicore.Context) error {
	write, err := cc.Prompt.Confirm(ctx, "Write this configuration?", false)
	if err != nil {
		return err
	}
	if !write {
		return ui.Declined("configuration not written. To write it, run the command again and answer y")
	}
	return nil
}

// warnCommentsDropped warns that writing the configuration dropped its
// comments. The previous file is kept as the backup.
func warnCommentsDropped(cc *clicore.Context, path string) {
	warnf(cc, "%s has comments, and they are dropped when the file is written again (the previous file is kept as %s)",
		ui.SanitizeLine(path), ui.SanitizeLine(config.BackupPath(path)))
}

var sourceIndexRe = regexp.MustCompile(`sources\[(\d+)\]`)

// renumberSources rewrites the 0-based "sources[2]" of validation errors as
// "source 3", the numbering of config show, ls, pin and rm.
func renumberSources(msg string) string {
	return sourceIndexRe.ReplaceAllStringFunc(msg, func(m string) string {
		n, _ := strconv.Atoi(m[len("sources[") : len(m)-1])
		return "source " + strconv.Itoa(n+1)
	})
}

func finishNoChange(cc *clicore.Context, res changeResult) error {
	if cc.Mode.JSON {
		return ui.WriteJSON(cc.Streams.Out, "config-change", res)
	}
	okf(cc, "no change: the configuration already has this, so nothing is written")
	return nil
}

func splitLines(s string) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
}

// diffLines returns the lines that differ, "- " for removed and "+ " for
// added, using the longest common subsequence so that repeated lines such as
// "type = \"git\"" are matched in order.
func diffLines(a, b []string) []string {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	sa, sb := a[pre:], b[pre:]
	suf := 0
	for suf < len(sa) && suf < len(sb) && sa[len(sa)-1-suf] == sb[len(sb)-1-suf] {
		suf++
	}
	sa, sb = sa[:len(sa)-suf], sb[:len(sb)-suf]
	var out []string
	if len(sa)*len(sb) > 4_000_000 {
		for _, s := range sa {
			out = append(out, "- "+s)
		}
		for _, s := range sb {
			out = append(out, "+ "+s)
		}
		return out
	}
	n, m := len(sa), len(sb)
	lcs := make([][]int32, n+1)
	for i := range lcs {
		lcs[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case sa[i] == sb[j]:
				lcs[i][j] = lcs[i+1][j+1] + 1
			case lcs[i+1][j] >= lcs[i][j+1]:
				lcs[i][j] = lcs[i+1][j]
			default:
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && sa[i] == sb[j]:
			i++
			j++
		case i < n && (j == m || lcs[i+1][j] >= lcs[i][j+1]):
			out = append(out, "- "+sa[i])
			i++
		default:
			out = append(out, "+ "+sb[j])
			j++
		}
	}
	return out
}
