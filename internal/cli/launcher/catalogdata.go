package launcher

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/marketplace"
	"github.com/yorch/ccshelf/internal/names"
	"github.com/yorch/ccshelf/internal/orgconfig"
	"github.com/yorch/ccshelf/internal/ui"
)

// CatalogProvider returns the launcher's implementation of
// clicore.CatalogProvider: it finds catalog data for search and recommend
// outside an org data repo checkout. It fetches an explicit catalog.remote_url
// first. Otherwise it reads the configured sources from disk. It uses only
// opt.NewGit for profile sources.
//
// Remote catalogs require HTTPS and are size and format checked. Without that
// setting, a dir source is used as it is and a git source is used from its
// verified cache, at a commit that the trust model accepted. When no source
// gives a catalog that way, a git source with no usable accepted commit is
// prepared as "ls" prepares it (a fetch, or the offline fallback), and the
// result is marked Untrusted unless the user trusts a profile at that commit.
// Reading the catalog runs nothing and records no trust. It tries the sources
// in order. When none has a catalog, it returns clicore.ErrNoCatalog.
func CatalogProvider(opt Options) clicore.CatalogProvider {
	l := &launcher{opt: opt}
	return l.catalogData
}

func (l *launcher) catalogData(ctx context.Context, cc *clicore.Context) (*clicore.CatalogData, error) {
	cfg, _, err := loadConfig(cc)
	if err != nil {
		return nil, err
	}
	cwd, err := cc.Getwd()
	if err != nil {
		return nil, fmt.Errorf("working directory: %w", err)
	}
	s := &session{l: l, cc: cc, cfg: cfg, cwd: cwd, gitIDs: map[string]bool{}, branchFresh: map[string]bool{}}
	if cfg.Catalog.RemoteURL != "" {
		return l.fetchCatalog(ctx, cfg.Catalog.RemoteURL)
	}
	newGit := l.opt.NewGit
	if newGit == nil {
		newGit = defaultGit
	}
	var unprepared []int // git sources with no accepted commit in the cache
	for i, sc := range cfg.Sources {
		var root, label string
		untrusted := false
		switch sc.Type {
		case config.SourceDir:
			p, err := sc.ResolvedPath()
			if err != nil {
				continue
			}
			root, label = s.orgDirSource(i, p).Root(), "dir "+ui.SanitizeLine(p)
		case config.SourceGit:
			g, err := newGit(gitOptions(sc, cfg.Trust.RequirePin))
			if err != nil {
				continue
			}
			commit := s.cachedCheckout(ctx, g, sc)
			if commit == "" {
				unprepared = append(unprepared, i)
				continue
			}
			root, label, untrusted = g.Root(), gitCatalogLabel(sc, commit), !s.trustedAt(sc, commit)
		default:
			continue // plugin sources have no cached copy of the org data repo
		}
		if root != "" && hasCatalogData(root) {
			return &clicore.CatalogData{Root: root, Source: label, Untrusted: untrusted}, nil
		}
	}
	if len(unprepared) > 0 {
		// The accepted commits are unknown, so nothing may be called untrusted.
		if s.lockEntries(); s.lockErr != nil {
			return nil, fmt.Errorf("trust lockfile: %w", s.lockErr)
		}
	}
	var failed error
	for _, i := range unprepared {
		sc := cfg.Sources[i]
		g, err := s.prepareForCatalog(ctx, newGit, sc)
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		if err != nil {
			err = fmt.Errorf("source %d (git %s) is unavailable: %w", i+1, ui.SanitizeLine(sc.URL), err)
			if failed != nil {
				warnf(cc, "%s", ui.SanitizeLine(err.Error()))
				continue
			}
			failed = err
			continue
		}
		commit := ""
		if v, ok := g.(interface{ Commit() string }); ok {
			commit = v.Commit()
		}
		if g.Root() == "" || !hasCatalogData(g.Root()) {
			continue
		}
		if failed != nil {
			warnf(cc, "%s", ui.SanitizeLine(failed.Error()))
		}
		return &clicore.CatalogData{Root: g.Root(), Source: gitCatalogLabel(sc, commit), Untrusted: !s.trustedAt(sc, commit)}, nil
	}
	if failed != nil {
		return nil, withHint(failed, "check the network and the source (ccshelf config source ls), then run: ccshelf ls")
	}
	return nil, clicore.ErrNoCatalog
}

// prepareForCatalog prepares a git source that has no accepted commit in the
// cache. An accepted commit that is only missing from the cache is fetched
// again by its id. Otherwise it does what "ls" does.
func (s *session) prepareForCatalog(ctx context.Context, newGit GitFactory, sc config.SourceConfig) (PreparedSource, error) {
	if locked := s.lockedCommits(sc); len(locked) > 0 {
		if g, err := newGit(gitOptions(sc, s.cfg.Trust.RequirePin)); err == nil {
			if ap, ok := g.(commitPreparer); ok && ap.PrepareAt(ctx, locked[0]) == nil {
				return g, nil
			}
		}
	}
	return s.prepareGit(ctx, newGit, sc)
}

func gitCatalogLabel(sc config.SourceConfig, commit string) string {
	return fmt.Sprintf("git %s at %s", ui.SanitizeLine(sc.URL), shortSHA(commit))
}

// trustedAt reports whether the user trusts a profile of the git source at
// commit.
func (s *session) trustedAt(sc config.SourceConfig, commit string) bool {
	return slices.Contains(s.lockedCommits(sc), commit)
}

// cachedCheckout prepares g from a verified checkout already in the cache,
// without network access, and returns the commit it used ("" when none). It
// reads only a commit the user accepted: the one a full-SHA ref names, else
// the commits the trust lockfile recorded for the tag, the most recent first.
func (s *session) cachedCheckout(ctx context.Context, g PreparedSource, sc config.SourceConfig) string {
	cp, ok := g.(cachedPreparer)
	if !ok {
		return ""
	}
	for _, commit := range s.catalogCommits(sc) {
		if cp.PrepareCached(ctx, commit) == nil {
			return commit
		}
	}
	return ""
}

// catalogCommits lists the commits a catalog read may use for a git source.
func (s *session) catalogCommits(sc config.SourceConfig) []string {
	if ref := strings.ToLower(sc.Ref); names.FullSHA.MatchString(ref) {
		return []string{ref}
	}
	return s.lockedCommits(sc)
}

// hasCatalogData reports whether root holds an org config that parses and a
// readable first marketplace file, which is what search and recommend need
// (and what makes a directory an org data repo).
func hasCatalogData(root string) bool {
	cfg, _, err := orgconfig.Find(root)
	if err != nil || !cfg.Catalog.Enabled || len(cfg.Catalog.Marketplaces) == 0 {
		return false
	}
	_, err = marketplace.LoadFile(root, cfg.Catalog.Marketplaces[0])
	return err == nil
}
