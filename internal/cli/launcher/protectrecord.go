package launcher

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/names"
	"github.com/yorch/ccshelf/internal/orgconfig"
	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/profile/gitsource"
	"github.com/yorch/ccshelf/internal/trust"
	"github.com/yorch/ccshelf/internal/ui"
)

// This file remembers what each git source protected when ccshelf last read it
// (trust.Protection). While the user trusts no profile of a source, each run
// reads the commit that the tag or branch names at that time. The record is
// then the only thing that can tell that a moved tag protects less (SR3).

// gitRead is a git source of the session that was read.
type gitRead struct {
	src    profile.Source
	sc     config.SourceConfig
	number int // the position in the configuration, from 1
}

// protectLoss is what a git source protected before and does not declare at the
// commit that the session read. The names stay protected.
type protectLoss struct {
	read gitRead
	was  trust.Protection
	// commit is the commit that lacks plugins and mcp.
	commit       string
	plugins, mcp []string
	// review is true when a normal run uses another, trusted commit. Then the
	// review of a profile accepts the change, not a new pin.
	review bool
}

func (p protectLoss) names() string { return protectedNames(p.plugins, p.mcp) }

// maxWarnNames is how many names a warning of each run lists. A source chooses
// the names, so it could otherwise fill the terminal. The commands that accept
// a smaller list show all of them.
const maxWarnNames = 20

// protectedNames renders "plugin a@b, MCP server c" for a warning.
func protectedNames(plugins, mcp []string) string {
	var out []string
	for _, n := range plugins {
		out = append(out, "plugin "+n)
	}
	for _, n := range mcp {
		out = append(out, "MCP server "+n)
	}
	if more := len(out) - maxWarnNames; more > 0 {
		out = append(out[:maxWarnNames], fmt.Sprintf("and %d more", more))
	}
	return strings.Join(out, ", ")
}

// what says what the source lost, for the warning and for doctor.
func (p protectLoss) what() string {
	at := func(commit, ref string) string {
		if commit == ref {
			return "commit " + shortSHA(commit)
		}
		if b, ok := strings.CutPrefix(ref, config.BranchRefPrefix); ok {
			ref = "branch " + b
		}
		return "commit " + shortSHA(commit) + " (" + ref + ")"
	}
	than := "at " + at(p.was.Commit, p.was.Ref)
	if p.was.Commit == p.commit {
		than = "before" // the tag moved, protected something else, and moved back
	}
	return ui.SanitizeLine(fmt.Sprintf("source %d (git %s) protects less at %s than %s. ccshelf still protects: %s",
		p.read.number, p.read.sc.URL, at(p.commit, p.read.sc.TrustRef()), than, p.names()))
}

// accept is the command that accepts the smaller list.
func (p protectLoss) accept(cc *clicore.Context) string {
	if p.review {
		return commandLine(cc, "trust") + " <profile>"
	}
	flag, v := "--ref", p.read.sc.Ref
	if p.read.sc.Branch != "" {
		flag, v = "--branch", p.read.sc.Branch
	}
	return commandLine(cc, "config", "source", "pin", strconv.Itoa(p.read.number), flag, v)
}

// protection returns the protection record. After an error it warns once, and
// the result is empty. Nothing then replaces the file.
func (l *launcher) protection(cc *clicore.Context) (map[config.GitIdentity]trust.Protection, error) {
	p, err := config.ProtectionPath()
	if err == nil {
		var all map[config.GitIdentity]trust.Protection
		if all, err = trust.ReadProtection(p); err == nil {
			return all, nil
		}
	}
	if !l.protectWarned {
		l.protectWarned = true
		warnf(cc, "%s", recordProblem(err))
	}
	return nil, err
}

func recordProblem(err error) string {
	return fmt.Sprintf("ccshelf cannot read what your git sources protected before: %s. It cannot tell when a source protects less. Correct or remove the file", ui.SanitizeLine(err.Error()))
}

func updateProtection(change func(map[config.GitIdentity]trust.Protection)) (map[config.GitIdentity]trust.Protection, error) {
	p, err := config.ProtectionPath()
	if err != nil {
		return nil, err
	}
	return trust.UpdateProtection(p, change)
}

// declared is what the source protects at the commit that was read. It reports
// false when the commit is not known.
func (r gitRead) declared() (trust.Protection, bool) {
	c, ok := r.src.(interface{ Commit() string })
	if !ok || !names.FullSHA.MatchString(c.Commit()) {
		return trust.Protection{}, false
	}
	oc, _, err := orgConfigOf(r.src)
	if err != nil {
		return trust.Protection{}, false
	}
	return protectionAt(r.sc, c.Commit(), oc.Protect), true
}

func protectionAt(sc config.SourceConfig, commit string, p orgconfig.Protect) trust.Protection {
	return trust.Protection{
		Source: sc.GitIdentity(), Ref: sc.TrustRef(), Commit: commit,
		Plugins: uniqSorted(p.Plugins), MCP: uniqSorted(p.MCP),
	}
}

// runTrusted returns the trusted commit that a plain run uses for sc, whatever
// this session refreshes or pins, or "" when a run asks the remote.
func (s *session) runTrusted(sc config.SourceConfig) string {
	if sc.Branch == "" && (!s.cfg.Trust.RequirePin || names.FullSHA.MatchString(strings.ToLower(sc.Ref))) {
		return ""
	}
	if c := s.lockedCommits(sc); len(c) > 0 {
		return c[0]
	}
	return ""
}

// compareWithRecord compares each git source that was read with the record. It
// keeps the names that a source lost, and it updates the record. The closure
// never depends on the result, so its hash stays the same on each machine.
//
//   - The commit that a plain run uses is compared and recorded.
//   - Any other commit (a refresh while another commit is trusted) is compared
//     and not recorded. Otherwise the trusted commit would seem to lose what
//     only the newer commit protects.
//   - A commit that this profile trusted, older than the newest trusted one,
//     keeps its own lists. The user accepted them.
//   - The commit of an offline fallback says nothing about the ref. The
//     recorded names stay, without a message, and the record does not change.
func (s *session) compareWithRecord() {
	if len(s.gitReads) == 0 {
		return
	}
	if s.record == nil && s.recordErr == nil {
		s.record, s.recordErr = s.l.protection(s.cc)
	}
	if s.recordErr != nil {
		return
	}
	type item struct {
		gitRead
		now           trust.Protection
		quiet, review bool
	}
	var items []item
	record := map[config.GitIdentity]trust.Protection{}
	for _, r := range s.gitReads {
		now, ok := r.declared()
		if !ok {
			continue
		}
		trusted := s.runTrusted(r.sc)
		it := item{gitRead: r, now: now, quiet: s.unconfirmed[r.src.ID()]}
		if !it.quiet && trusted != "" && trusted != now.Commit {
			if r.sc.Branch != "" && s.pinned[branchLocator(r.sc)] == now.Commit {
				if lost, ok := s.l.lost[now.Source]; ok {
					// The first session of this run said that these stay.
					s.lost = append(s.lost, lost)
				}
				continue
			}
			it.review = true
		}
		// Two pins of one repository folder share an entry of the record, so it
		// holds what any of them protects.
		if i := slices.IndexFunc(items, func(o item) bool { return o.now.Source == now.Source }); i >= 0 {
			o := &items[i]
			o.now.Plugins, o.now.MCP = uniqSorted(append(slices.Clone(o.now.Plugins), now.Plugins...)), uniqSorted(append(slices.Clone(o.now.MCP), now.MCP...))
			o.quiet, o.review = o.quiet || it.quiet, o.review || it.review
			continue
		}
		items = append(items, it)
	}
	for _, it := range items {
		if old, ok := s.record[it.now.Source]; !it.quiet && !it.review && (!ok || !old.Merge(it.now, trust.Protection{}).Equal(old)) {
			record[it.now.Source] = it.now
		}
	}
	if len(record) > 0 && s.check == nil && s.lockErr == nil {
		var tooBig error
		after, err := updateProtection(func(all map[config.GitIdentity]trust.Protection) {
			for _, it := range items {
				id := it.now.Source
				now, ok := record[id]
				if !ok {
					continue
				}
				if old, ok := all[id]; ok {
					now = old.Merge(now, trust.Protection{})
				}
				// One source with too many names must not stop the record of
				// the others.
				if e := now.Validate(); e != nil {
					tooBig = fmt.Errorf("source %d (git %s): %w", it.number, it.sc.URL, e)
					continue
				}
				all[id] = now
			}
		})
		if err == nil {
			s.record, err = after, tooBig
		}
		if err != nil {
			for _, now := range record {
				if now.Protects() || s.record[now.Source].Protects() {
					s.warn("ccshelf cannot save what your git sources protect now: %s. A later run may not tell when a source protects less", ui.SanitizeLine(err.Error()))
					break
				}
			}
		}
	}
	for _, it := range items {
		was, ok := s.record[it.now.Source]
		if !ok {
			continue
		}
		lost := protectLoss{read: it.gitRead, was: was, commit: it.now.Commit, review: it.review}
		lost.plugins, lost.mcp = was.Missing(it.now)
		// A name that another source declares now is still protected.
		lost.plugins, lost.mcp = without(lost.plugins, s.pinPlugins), without(lost.mcp, s.pinMCP)
		if len(lost.plugins)+len(lost.mcp) == 0 {
			continue
		}
		s.lost = append(s.lost, lost)
		if it.quiet {
			continue
		}
		if s.l.lost == nil {
			s.l.lost = map[config.GitIdentity]protectLoss{}
		}
		msg := fmt.Sprintf("%s. To accept the smaller list, run: %s", lost.what(), lost.accept(s.cc))
		if said, ok := s.l.lost[was.Source]; ok && said.what() == lost.what() {
			s.warnings = append(s.warnings, msg) // printed by an earlier session of this run
		} else {
			s.warn("%s", msg)
		}
		s.l.lost[was.Source] = lost
	}
}

// guardProtected sets what the settings must never mask: what the sources
// declare now, the last known lists of unavailable sources, and what a source
// lost without the consent of the user.
func (s *session) guardProtected() {
	plugins, mcp := slices.Clone(s.pinPlugins), slices.Clone(s.pinMCP)
	plugins, mcp = append(plugins, s.assumedPlugins...), append(mcp, s.assumedMCP...)
	for _, l := range s.lost {
		plugins, mcp = append(plugins, l.plugins...), append(mcp, l.mcp...)
	}
	s.protectedPlugins, s.protectedMCP = uniqSorted(plugins), uniqSorted(mcp)
}

// inChain reports whether r has a profile of src.
func inChain(r *profile.Resolved, src profile.Source) bool {
	return slices.ContainsFunc(r.Chain, func(f *profile.File) bool { return f.Source != nil && f.Source.ID() == src.ID() })
}

// reviewLosses adds to the review of r what the sources of r no longer protect.
// The closure of a first review cannot show it, because it has only what is
// protected now.
// It skips a name that the changes of v already show.
func (s *session) reviewLosses(w io.Writer, r *profile.Resolved, v trust.Verdict) {
	for _, l := range s.lost {
		if !inChain(r, l.read.src) || s.unconfirmed[l.read.src.ID()] {
			continue
		}
		for _, n := range l.plugins {
			s.reviewLoss(w, v, l.read, "plugin", itemProtectPlugin, n)
		}
		for _, n := range l.mcp {
			s.reviewLoss(w, v, l.read, "MCP server", itemProtectMCP, n)
		}
	}
}

func (s *session) reviewLoss(w io.Writer, v trust.Verdict, g gitRead, what, kind, name string) {
	if !slices.ContainsFunc(v.Changes, func(c trust.Change) bool {
		return c.Kind == trust.Removed && c.Item.Kind == kind && c.Item.Name == name
	}) {
		fmt.Fprintf(w, "Less protection: source %d (git %s) protected %s %s before. If you trust this profile, any profile can turn it off.\n",
			g.number, ui.SanitizeLine(g.sc.URL), what, ui.SanitizeLine(name))
	}
}

// acceptLosses updates the record after the user trusted r. Only the names that
// reviewLosses showed leave it.
func (s *session) acceptLosses(r *profile.Resolved) {
	if s.recordErr != nil {
		return
	}
	type change struct{ now, accepted trust.Protection }
	changes := map[config.GitIdentity]change{}
	for _, g := range s.gitReads {
		now, ok := g.declared()
		if !ok || !inChain(r, g.src) || s.unconfirmed[g.src.ID()] {
			continue
		}
		c := change{now: now}
		for _, l := range s.lost {
			if l.was.Source == now.Source {
				c.accepted.Plugins, c.accepted.MCP = l.plugins, l.mcp
			}
		}
		changes[now.Source] = c
	}
	if len(changes) == 0 {
		return
	}
	after, err := updateProtection(func(all map[config.GitIdentity]trust.Protection) {
		for id, c := range changes {
			next := c.now
			if old, ok := all[id]; ok {
				next = old.Merge(c.now, c.accepted)
			}
			all[id] = next
		}
	})
	if err != nil {
		s.warn("trust is recorded, but ccshelf cannot save what the source protects now: %s", ui.SanitizeLine(err.Error()))
	} else {
		s.record = after
	}
	s.lost = slices.DeleteFunc(s.lost, func(l protectLoss) bool {
		_, ok := changes[l.was.Source]
		return ok
	})
	for id := range changes {
		delete(s.l.lost, id)
	}
	s.guardProtected()
}

// remembered returns the recorded lists of a source that is not available. The
// second result is false when nothing is known.
func (s *session) remembered(sc config.SourceConfig) (trust.Protection, bool) {
	if sc.Type != config.SourceGit {
		return trust.Protection{}, false
	}
	if s.record == nil && s.recordErr == nil {
		s.record, s.recordErr = s.l.protection(s.cc)
	}
	p, ok := s.record[sc.GitIdentity()]
	return p, ok
}

// recordChange updates the record after a confirmed change of the
// configuration. A source that is gone leaves it. A source with a new pin gets
// the lists of that pin when they are known exactly. Otherwise the old names
// stay, so that the next run with a network names a real loss.
func (l *launcher) recordChange(ctx context.Context, cc *clicore.Context, before, after *config.Config, check *pinCheck) error {
	if !slices.ContainsFunc(before.Sources, func(sc config.SourceConfig) bool { return sc.Type == config.SourceGit }) {
		return nil
	}
	next := l.offlineSession(cc, after)
	set := map[config.GitIdentity]trust.Protection{}
	var gone []config.GitIdentity
	for i, b := range before.Sources {
		if b.Type != config.SourceGit {
			continue
		}
		id := b.GitIdentity()
		same := func(a config.SourceConfig) bool { return config.SameSource(a, b) }
		to := slices.IndexFunc(after.Sources, same)
		if check.covers(i) {
			to = i // a pin changes no position
		}
		switch {
		case to < 0:
			gone = append(gone, id)
			continue
		case !check.covers(i) && slices.ContainsFunc(after.Sources, func(a config.SourceConfig) bool {
			return same(a) && a.Ref == b.Ref && a.Branch == b.Branch
		}):
			continue
		}
		var st pinState
		if check.covers(i) {
			st = check.next
		} else {
			st = next.cachedState(ctx, after.Sources[to])
		}
		if st.err == nil && names.FullSHA.MatchString(st.commit) {
			set[id] = protectionAt(after.Sources[to], st.commit, st.protect)
		}
	}
	if len(set)+len(gone) == 0 {
		return nil
	}
	_, err := updateProtection(func(all map[config.GitIdentity]trust.Protection) {
		// Another process can add names while a question is open. The user did
		// not see those, so they stay.
		for _, id := range gone {
			if plugins, mcp := all[id].Missing(l.compared[id]); len(plugins)+len(mcp) == 0 {
				delete(all, id)
			}
		}
		for id, p := range set {
			if old, ok := all[id]; ok {
				p = old.Merge(p, l.compared[id])
			}
			all[id] = p
		}
	})
	return err
}

// recordChangeOrWarn is recordChange after the configuration was written.
func (l *launcher) recordChangeOrWarn(ctx context.Context, cc *clicore.Context, before, after *config.Config, check *pinCheck) {
	if err := l.recordChange(ctx, cc, before, after, check); err != nil {
		warnf(cc, "the configuration is written, but ccshelf cannot save what the sources protect now: %s", ui.SanitizeLine(err.Error()))
	}
}

// acceptPin is "config source pin" with the pin that the source already has. It
// changes no configuration. It compares the record with what the pin protects
// now, and accepts a smaller list after a confirmation.
func (l *launcher) acceptPin(ctx context.Context, cc *clicore.Context, w *writePlan, next *config.Config, res changeResult) error {
	check, label := w.pin, pinLabel(next.Sources[w.pin.index])
	res.NothingFetched, res.CheckedCommit = !check.network, check.next.commit
	if check.next.err != nil {
		res.Protection = protectionUnknown
		warnf(cc, "ccshelf cannot check what %s protects now, so everything that source %d protected before stays protected", ui.SanitizeLine(label), check.index+1)
		return finishNoChange(cc, res)
	}
	lost, err := l.compareProtection(ctx, cc, w.file.cfg, next, check)
	if err != nil {
		return err
	}
	res.Weakening, res.Protection = append(res.Weakening, lost...), check.result(lost)
	if len(lost) > 0 {
		if !w.yes && !canPrompt(cc) {
			return ui.Usage(weakeningNeedsYes(lost))
		}
		warnWeakening(cc, lost)
		if !w.yes {
			ok, err := cc.Prompt.Confirm(ctx, "Accept that the source protects less?", false)
			if err != nil {
				return err
			}
			if !ok {
				return ui.Declined("not accepted, so ccshelf still protects these. To accept, run the command again and answer y")
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := l.recordChange(ctx, cc, w.file.cfg, next, check); err != nil {
		return ui.Failure(fmt.Errorf("saving what the source protects now: %w", err))
	}
	if len(lost) > 0 {
		okf(cc, "ccshelf now protects only what source %d declares at commit %s", check.index+1, shortSHA(res.CheckedCommit))
	}
	return finishNoChange(cc, res)
}

// checkSamePin is checkPin for a source that keeps its pin. The lists before
// are the recorded ones. It returns nil when the record has no name, because
// there is then nothing to lose.
func (l *launcher) checkSamePin(ctx context.Context, cc *clicore.Context, cfg *config.Config, idx int, offline bool) (*pinCheck, error) {
	all, err := l.protection(cc)
	if err != nil {
		return nil, nil //nolint:nilerr // protection warned, and nothing can be compared
	}
	was := all[cfg.Sources[idx].GitIdentity()]
	if !was.Protects() {
		return nil, nil
	}
	c := &pinCheck{index: idx, old: pinState{protect: orgconfig.Protect{Plugins: was.Plugins, MCP: was.MCP}, commit: was.Commit}}
	fctx, cancel := context.WithTimeout(ctx, gitsource.DefaultTimeout)
	defer cancel()
	if err := l.checkNext(ctx, fctx, cc, cfg, c, offline); err != nil {
		return nil, err
	}
	return c, nil
}
