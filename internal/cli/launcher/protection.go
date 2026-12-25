package launcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/names"
	"github.com/yorch/ccshelf/internal/orgconfig"
	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/trust"
)

// lostProtection lists, in words, the plugins and MCP servers that lose their
// protection (SR3) when the configuration changes from before to after. It is
// the part of a weakening change that config.Weakening cannot see, because the
// [protect] lists are in the org config of each source.
//
// A source is gone when after has no source at the same place
// (config.SameSource). A source is re-pinned when after has it with another ref
// or branch. The org config at the new ref can protect less, and nobody reviews
// it for a personal profile, so the lists are compared when both are cached
// ("config source pin" fetches them, see checkPin). A
// name that a source in after also protects is not lost. When ccshelf cannot
// read what a source protects, the result says so, and the caller asks for the
// same confirmation. A re-pinned source that is known to protect nothing needs
// none. Nothing here uses the network or starts claude.
func (l *launcher) lostProtection(ctx context.Context, cc *clicore.Context, before, after *config.Config) ([]string, error) {
	return l.compareProtection(ctx, cc, before, after, nil)
}

// compareProtection is lostProtection. A check, when it is not nil, already
// read the old and the new lists of the source that "config source pin"
// changes (see checkPin).
func (l *launcher) compareProtection(ctx context.Context, cc *clicore.Context, before, after *config.Config, check *pinCheck) ([]string, error) {
	// changed maps the index of a source to its index in after, or to -1 when
	// the source is gone. A source with the same pin is not in it.
	changed := map[int]int{}
	for i, b := range before.Sources {
		same := func(a config.SourceConfig) bool { return config.SameSource(a, b) }
		samePin := func(a config.SourceConfig) bool { return same(a) && a.Ref == b.Ref && a.Branch == b.Branch }
		switch {
		case check.covers(i):
			changed[i] = i // a pin changes no position
		case !slices.ContainsFunc(after.Sources, samePin):
			changed[i] = slices.IndexFunc(after.Sources, same)
		}
	}
	if len(changed) == 0 {
		return nil, nil
	}
	old, next := l.offlineSession(cc, before), l.offlineSession(cc, after)
	var record map[config.GitIdentity]trust.Protection
	if slices.ContainsFunc(before.Sources, func(sc config.SourceConfig) bool { return sc.Type == config.SourceGit }) {
		record, _ = l.protection(cc) // it warns
		l.compared = record
	}
	var kept orgconfig.Protect
	exact := make([]bool, len(after.Sources))
	for i, sc := range after.Sources {
		// A list that is not exact counts as not protected. The plugin of a
		// plugin source is always exact.
		var p orgconfig.Protect
		var err error
		if check.covers(i) {
			p, err = check.next.protect, check.next.err
		} else {
			p, err = next.declaredProtection(ctx, i)
		}
		exact[i] = err == nil
		if err != nil && sc.Type != config.SourcePlugin {
			continue
		}
		kept.Plugins = append(kept.Plugins, p.Plugins...)
		kept.MCP = append(kept.MCP, p.MCP...)
	}
	var out []string
	for i, sc := range before.Sources {
		to, ok := changed[i]
		if !ok {
			continue
		}
		label := fmt.Sprintf("source %d (%s %s)", i+1, sc.Type, sc.SourceLocation())
		var p orgconfig.Protect
		var err error
		if check.covers(i) {
			p, err = check.old.protect, check.old.err
		} else {
			p, err = old.declaredProtection(ctx, i)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if sc.Type == config.SourceGit {
			// A moved tag can protect less than before, and the user did not
			// accept that yet.
			was := record[sc.GitIdentity()]
			p.Plugins, p.MCP = append(slices.Clone(p.Plugins), was.Plugins...), append(slices.Clone(p.MCP), was.MCP...)
		}
		plugins, mcp := without(p.Plugins, kept.Plugins), without(p.MCP, kept.MCP)
		cause := "without " + label
		if to >= 0 {
			pin := pinLabel(after.Sources[to])
			if !exact[to] {
				if err == nil && len(plugins)+len(mcp) == 0 {
					continue
				}
				why := "no trusted or pinned commit of it is cached"
				if check.covers(to) && check.next.fetchFailed {
					why = "ccshelf could not fetch and read it"
				}
				msg := fmt.Sprintf("ccshelf cannot check what %s protects at %s, because %s", label, pin, why)
				if len(plugins) > 0 {
					msg += ". These plugins can lose their protection: " + strings.Join(plugins, ", ")
				}
				if len(mcp) > 0 {
					msg += ". These MCP servers can lose their protection: " + strings.Join(mcp, ", ")
				}
				if check == nil && sc.Type == config.SourceGit {
					msg += ". To fetch the new ref and compare, use: ccshelf config source pin"
				}
				out = append(out, msg)
				continue
			}
			cause = fmt.Sprintf("with %s at %s", label, pin)
		}
		if len(plugins) > 0 {
			out = append(out, fmt.Sprintf("%s, these plugins lose their protection: %s", cause, strings.Join(plugins, ", ")))
		}
		if len(mcp) > 0 {
			out = append(out, fmt.Sprintf("%s, these MCP servers lose their protection: %s", cause, strings.Join(mcp, ", ")))
		}
		if err != nil {
			out = append(out, fmt.Sprintf("ccshelf cannot check everything that %s protects: %v", label, err))
		}
	}
	return out, nil
}

// invalidConfigReason is the weakening reason for a change that replaces a
// configuration that does not parse: nobody can tell what its sources protect.
func invalidConfigReason(path string) string {
	return fmt.Sprintf("%s is invalid, so ccshelf cannot check which plugins and MCP servers its sources protect", path)
}

// without returns the sorted names of list that are not in drop.
func without(list, drop []string) []string {
	return slices.DeleteFunc(uniqSorted(list), func(n string) bool { return slices.Contains(drop, n) })
}

// offlineSession is a session that only reads what local sources declare. It
// prints nothing.
func (l *launcher) offlineSession(cc *clicore.Context, cfg *config.Config) *session {
	env := *cc.Env
	env.Streams.Err = io.Discard
	quiet := *cc
	quiet.Env = &env
	return &session{l: l, cc: &quiet, cfg: cfg}
}

// declaredProtection returns what source i of the configuration protects, read
// from local files only. With an error, the lists hold what is known, and they
// may be incomplete.
func (s *session) declaredProtection(ctx context.Context, i int) (orgconfig.Protect, error) {
	sc := s.cfg.Sources[i]
	switch sc.Type {
	case config.SourceDir:
		p, err := sc.ResolvedPath()
		if err != nil {
			return orgconfig.Protect{}, err
		}
		if personal, err := profile.PersonalDir(); err == nil && sameDir(p, personal, s.cc.GOOS) {
			// A run uses this folder as the personal profiles, which protect
			// nothing.
			return orgconfig.Protect{}, nil
		}
		src := s.orgDirSource(i, p)
		oc, found, err := orgConfigOf(src)
		switch {
		case err != nil:
			return orgconfig.Protect{}, err
		case !found && src.Root() == "":
			return orgconfig.Protect{}, errors.New("the folder cannot be read")
		case !found && dirMissing(p):
			return orgconfig.Protect{}, errNoSourceDir
		}
		return oc.Protect, nil
	case config.SourceGit:
		return s.cachedProtection(ctx, sc)
	case config.SourcePlugin:
		// A run protects the plugin that carries the profiles. Its org config
		// is in the installed plugin, which only claude can locate.
		return orgconfig.Protect{Plugins: []string{sc.Plugin}}, errors.New("this command does not read the org config of an installed plugin")
	}
	return orgconfig.Protect{}, fmt.Errorf("unknown type %q", sc.Type)
}

// runCommit returns the commit of a git source that a run uses without asking
// the remote: the full commit id in ref, or the trusted commit. It is "" when
// a run resolves the ref on the remote.
func (s *session) runCommit(sc config.SourceConfig) string {
	if sha := strings.ToLower(sc.Ref); names.FullSHA.MatchString(sha) {
		return sha
	}
	return s.lockedCommit(sc)
}

// cachedProtection reads the protect lists of a git source from its verified
// cache. The commit that a run uses without network access (the trusted commit,
// or the ref when it is a full commit id) gives the exact lists. Otherwise the
// newest cached checkout gives names, but the pinned ref may protect more, so
// the result also has an error.
func (s *session) cachedProtection(ctx context.Context, sc config.SourceConfig) (orgconfig.Protect, error) {
	none := orgconfig.Protect{}
	newGit := s.l.opt.NewGit
	if newGit == nil {
		newGit = defaultGit
	}
	opts := gitOptions(sc, s.cfg.Trust.RequirePin)
	opts.Peek = true
	g, err := newGit(opts)
	if err != nil {
		return none, err
	}
	cp, ok := g.(cachedPreparer)
	if !ok {
		return none, errors.New("the source has no local cache")
	}
	read := func(commit string) (orgconfig.Protect, bool) {
		if cp.PrepareCached(ctx, commit) != nil {
			return none, false
		}
		oc, _, err := orgConfigOf(g)
		if err != nil {
			return none, false
		}
		return oc.Protect, true
	}
	if commit := s.runCommit(sc); commit != "" {
		if p, ok := read(commit); ok {
			return p, nil
		}
	}
	if cl, ok := g.(cachedLister); ok {
		commits, err := cl.CachedCommits()
		if err != nil {
			return none, err
		}
		for _, c := range commits {
			if p, ok := read(c); ok {
				return p, fmt.Errorf("no trusted commit of %s is cached, so the names come from the newest cached commit %s", pinLabel(sc), shortSHA(c))
			}
		}
	}
	return none, fmt.Errorf("no usable copy of %s is cached, and this command fetches nothing", pinLabel(sc))
}
