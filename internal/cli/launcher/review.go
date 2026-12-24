package launcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/yorch/ccshelf/internal/cache"
	"github.com/yorch/ccshelf/internal/names"
	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/trust"
)

// review prints what a person must judge before trusting the closure of v. For
// a closure that changed, it looks for the trusted version in the cache, so
// that the review can show the old values. It never uses the network. The caller
// calls recap directly before it asks the question.
func (s *session) review(ctx context.Context, w io.Writer, v trust.Verdict, full bool) (recap func()) {
	o := trust.ReviewOptions{GOOS: s.cc.GOOS, Width: s.cc.Mode.Width, Full: full, OldText: cachedPrompt}
	if !full && v.AcceptedFor == "" {
		// For a commit that another profile accepted, "ccshelf trust" could
		// show a newer commit, so no command is named.
		o.FullCommand = commandLine(s.cc, "trust", v.Profile, "--full")
	}
	if v.Accepted != nil {
		o.Previous = s.previousVersions(ctx, v)
	}
	v.Review(w, o)
	return func() { v.Recap(w, o) }
}

// cachedPrompt returns the system prompt that a run wrote to the cache, by its
// digest. The caller compares the digest of the content.
func cachedPrompt(digest string) ([]byte, bool) {
	if len(digest) != 64 {
		return nil, false
	}
	dir, err := cache.Dir()
	if err != nil {
		return nil, false
	}
	b, err := cache.ReadFile(dir, "prompt-"+digest[:32]+".md")
	return b, err == nil
}

// previousVersions resolves the profile, and each profile that its trust
// record names, from the cached checkouts of the commits in that record. The
// cache gives only verified checkouts, and nothing is fetched. A checkout that
// is missing leaves the source as it is now. The result is a set of
// candidates: the review uses a value only when it has the recorded digest.
func (s *session) previousVersions(ctx context.Context, v trust.Verdict) []*profile.Resolved {
	newGit := s.l.opt.NewGit
	if newGit == nil {
		newGit = defaultGit
	}
	commits := map[string]string{}
	for _, r := range v.Accepted.Sources {
		if names.FullSHA.MatchString(r.Commit) {
			commits[r.Source] = r.Commit
		}
	}
	if len(v.Accepted.Sources) == 0 && names.FullSHA.MatchString(v.Accepted.Commit) {
		commits[v.Accepted.Source] = v.Accepted.Commit
	}
	sources := slices.Clone(s.sources)
	for i, src := range sources {
		sc, ok := s.gitConf[src.ID()]
		commit := commits["git:"+sc.URL]
		if !ok || commit == "" || commit == src.Commit() {
			continue
		}
		g, err := newGit(gitOptions(sc, s.cfg.Trust.RequirePin))
		if err != nil {
			continue
		}
		if cp, ok := g.(cachedPreparer); ok && cp.PrepareCached(ctx, commit) == nil {
			sources[i] = g
		}
	}
	profiles := []string{v.Profile}
	for _, it := range v.Accepted.Items {
		if it.Kind == profile.ItemProfile && it.Name != v.Profile {
			profiles = append(profiles, it.Name)
		}
	}
	var out []*profile.Resolved
	for _, n := range profiles {
		if r, err := profile.Resolve(n, sources, profile.ResolveOptions{AllowProject: s.proj.Allowed}); err == nil {
			out = append(out, r)
		}
	}
	return out
}

// projectFilesName is the cache file that remembers the files of each project
// folder that the user trusted, by the content hash of the folder. The trust
// file stores only that hash. The list only explains a later change. Without
// it, the review says that the earlier files are not known.
const projectFilesName = "project-files.json"

const (
	maxProjectFilesBytes = 4 << 20
	maxProjectSnapshots  = 32
)

type projectSnapshot struct {
	At    time.Time         `json:"at"`
	Files map[string]string `json:"files"` // path below .ccshelf -> digest
}

func loadProjectSnapshots() map[string]projectSnapshot {
	out := map[string]projectSnapshot{}
	dir, err := cache.Dir()
	if err != nil {
		return out
	}
	b, err := cache.ReadState(dir, projectFilesName, maxProjectFilesBytes)
	if err != nil {
		return out
	}
	if err := json.Unmarshal(b, &out); err != nil || out == nil {
		return map[string]projectSnapshot{}
	}
	return out
}

// saveProjectSnapshot is best effort: without the list, the next review shows
// all files and says that the earlier ones are not known.
func saveProjectSnapshot(hash string, files []trust.ProjectFile, now time.Time) {
	dir, err := cache.Dir()
	if err != nil {
		return
	}
	all := loadProjectSnapshots()
	snap := projectSnapshot{At: now.UTC(), Files: map[string]string{}}
	for _, f := range files {
		snap.Files[f.Path] = f.Digest
	}
	all[hash] = snap
	for {
		b, err := json.Marshal(all)
		if err != nil {
			return
		}
		if len(all) <= maxProjectSnapshots && len(b) < maxProjectFilesBytes {
			_ = cache.WriteState(dir, projectFilesName, append(b, '\n'))
			return
		}
		oldest := ""
		for h, p := range all {
			if h != hash && (oldest == "" || p.At.Before(all[oldest].At)) {
				oldest = h
			}
		}
		if oldest == "" {
			return
		}
		delete(all, oldest)
	}
}

// reviewProjectFiles lists the profiles and files of a project folder, and
// what changed since the user trusted it, when the earlier files are known.
// files and hash come from one read of the folder.
func reviewProjectFiles(w io.Writer, width int, ps *trust.ProjectStore, root, hash string, files []trust.ProjectFile) {
	var profiles []string
	for _, f := range files {
		if n, ok := strings.CutPrefix(f.Path, "profiles/"); ok && !strings.HasPrefix(n, ".") && !strings.Contains(n, "/") {
			if n, ok = strings.CutSuffix(n, ".toml"); ok {
				profiles = append(profiles, trust.NameText(n))
			}
		}
	}
	if len(profiles) == 0 {
		fmt.Fprintln(w, "Profiles: none")
	} else {
		trust.WriteItem(w, width, "Profiles: ", strings.Join(profiles, ", "))
	}
	trusted := ""
	for _, r := range ps.List() {
		if r.Path == root {
			trusted = r.ContentHash
		}
	}
	old, known := loadProjectSnapshots()[trusted]
	known = known && trusted != ""
	show := func(state, path, size string) {
		if known {
			state = fmt.Sprintf("%-9s ", state)
		} else {
			state = ""
		}
		trust.WriteItem(w, width, "  "+state, trust.NameText(path)+size)
	}
	switch {
	case trusted == hash:
		fmt.Fprintln(w, "You trust this content already. Files:")
	case known:
		fmt.Fprintln(w, "Files, compared with the content that you trusted before:")
	case trusted != "":
		fmt.Fprintln(w, "The folder changed since you trusted it. The earlier file list is not available,\nso these are all the files:")
	default:
		fmt.Fprintln(w, "Files:")
	}
	now := map[string]bool{}
	for _, f := range files {
		now[f.Path] = true
		state := "unchanged"
		switch was, had := old.Files[f.Path]; {
		case !had:
			state = "new"
		case was != f.Digest:
			state = "changed"
		}
		show(state, f.Path, fmt.Sprintf(" (%d bytes)", f.Size))
	}
	if known {
		var gone []string
		for p := range old.Files {
			if !now[p] {
				gone = append(gone, p)
			}
		}
		slices.Sort(gone)
		for _, p := range gone {
			show("removed", p, "")
		}
	}
	fmt.Fprintln(w, "This step only lets ccshelf load the profiles. Each profile needs its own review\nbefore it runs.")
}
