package launcher

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yorch/ccshelf/internal/cache"
	"github.com/yorch/ccshelf/internal/claude"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/marketplace"
	"github.com/yorch/ccshelf/internal/names"
	"github.com/yorch/ccshelf/internal/policy"
	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/ui"
)

// A name that ccshelf cannot find is only a warning: the user can install the
// plugin or the skill later. Every check reads local files and the lists of
// claude, never the network.

// pluginState is what ccshelf knows about a plugin that is not installed.
type pluginState int

const (
	// pluginUnknown: ccshelf cannot tell.
	pluginUnknown pluginState = iota
	// pluginListed: the local copy of its marketplace lists the plugin.
	pluginListed
	// pluginUnlisted: the local copy of its marketplace does not list it.
	pluginUnlisted
	// marketplaceAbsent: the user did not add its marketplace.
	marketplaceAbsent
)

// checkPlugin returns the state of a plugin that is not installed, and the
// plugin id that the user probably meant, or "". It suggests a name only when
// the id is known to be absent, because a plugin with a similar name can be a
// different and correct one.
func checkPlugin(id string, installed []string, markets []claude.Marketplace, listErr error) (pluginState, string) {
	name, mkt := claude.SplitID(id)
	if listErr != nil || policy.NotMarketplace(mkt) {
		return pluginUnknown, ""
	}
	known := slices.Clone(installed)
	state, added := marketplaceAbsent, 0
	for _, m := range markets {
		if m.Name == mkt {
			added++
			state = pluginUnknown
		}
		if m.InstallLocation == "" {
			continue
		}
		file, err := marketplace.LoadFile(m.InstallLocation, rootMarketplaceFile)
		if err != nil {
			continue
		}
		for _, p := range file.Plugins {
			known = append(known, p.Name+"@"+m.Name)
		}
		if m.Name == mkt {
			_, listed := file.Plugin(name)
			_, renamed := file.Renames[name]
			state = pluginUnlisted
			if listed || renamed {
				state = pluginListed
			}
		}
	}
	if added > 1 {
		state = pluginUnknown
	}
	if state == pluginListed || state == pluginUnknown {
		return state, ""
	}
	return state, names.NearestPluginID(id, known)
}

// didYouMean renders a suggestion as a sentence that starts with a space, or "".
func didYouMean(suggestions ...string) string {
	var known []string
	for _, s := range suggestions {
		if s = ui.SanitizeLine(s); s != "" && !slices.Contains(known, s) {
			known = append(known, s)
		}
	}
	if len(known) == 0 {
		return ""
	}
	return " Did you mean " + strings.Join(known, " and ") + "?"
}

// warnPluginTypos warns about each plugin of ids that is not installed and that
// no marketplace of the user lists. It is silent when claude cannot be asked.
func (s *session) warnPluginTypos(ctx context.Context, ids []string) {
	if len(ids) == 0 {
		return
	}
	bin, err := s.locate()
	if err != nil {
		return
	}
	dir, err := cache.Dir()
	if err != nil {
		return
	}
	list, _, err := (&claude.InstalledCache{Dir: dir, Now: s.cc.Now}).List(ctx, bin, s.cwd, s.env)
	if err != nil {
		return
	}
	var installed []string
	for _, p := range list {
		installed = append(installed, p.ID)
	}
	var seen []string
	for _, id := range ids {
		if slices.Contains(installed, id) || slices.Contains(seen, id) || !validPluginID(id) {
			continue
		}
		seen = append(seen, id)
		markets, lerr := s.listMarketplaces(ctx, bin)
		state, near := checkPlugin(id, installed, markets, lerr)
		_, mkt := claude.SplitID(id)
		switch state {
		case pluginUnlisted:
			warnf(s.cc, "plugin %s is not installed, and your local copy of marketplace %s does not list it.%s", id, mkt, didYouMean(near))
		case marketplaceAbsent:
			warnf(s.cc, "plugin %s is not installed, and marketplace %s is not added.%s", id, mkt, didYouMean(near))
		case pluginListed, pluginUnknown:
		}
	}
}

// correctName says how to correct a name in the profile of the chain for which
// lists is true.
func correctName(s *session, r *profile.Resolved, lists func(*profile.Manifest) bool) string {
	for _, f := range r.Chain {
		if !lists(f.Manifest) {
			continue
		}
		if f.Source.Kind() == profile.KindPersonal {
			return "Correct the name with: " + commandLine(s.cc, "edit", f.Name)
		}
		return "Ask the owner of profile " + ui.SanitizeLine(f.Name) + " to correct the name"
	}
	return "Correct the name in the profile"
}

// standaloneSkills lists the standalone skills and commands that ccshelf finds
// in the configuration directory of Claude Code and in the project. ok is false
// when it cannot read one of the directories.
func (s *session) standaloneSkills() (found []string, ok bool) {
	base, err := config.DefaultClaudeDir()
	switch {
	case s.choice.FromEnv:
		base = s.cc.Getenv(config.EnvConfigDir)
	case s.choice.SetEnv:
		base = s.choice.Account.ConfigDir
	case err != nil:
		return nil, false
	}
	bases := []string{base}
	for dir := s.cwd; ; dir = filepath.Dir(dir) {
		bases = append(bases, filepath.Join(dir, ".claude"))
		if filepath.Dir(dir) == dir {
			break
		}
	}
	for _, b := range bases {
		skills, err := os.ReadDir(filepath.Join(b, "skills"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, false
		}
		for _, e := range skills {
			// Stat follows a symlinked skill directory, as Claude Code does.
			if fi, err := os.Stat(filepath.Join(b, "skills", e.Name(), "SKILL.md")); err == nil && fi.Mode().IsRegular() {
				found = append(found, e.Name())
			}
		}
		err = filepath.WalkDir(filepath.Join(b, "commands"), func(_ string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if name, is := strings.CutSuffix(e.Name(), ".md"); is && !e.IsDir() {
				found = append(found, name)
			}
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, false
		}
	}
	return found, true
}

// skillTypos returns a message for each skill of listed that ccshelf does not
// find. Claude Code ignores an unknown name without a word, so the skill that
// the user meant stays on. found cannot be complete: ccshelf does not know the
// skills that Claude Code includes. With nearOnly, it returns only the messages
// that have a suggestion.
func skillTypos(listed, found []string, nearOnly bool) []string {
	var out, seen []string
	for _, name := range listed {
		// A name with ":" belongs to a plugin or a folder of commands.
		if strings.Contains(name, ":") || slices.Contains(found, name) || slices.Contains(seen, name) {
			continue
		}
		seen = append(seen, name)
		near := names.Nearest(name, found)
		if near == "" && nearOnly {
			continue
		}
		msg := fmt.Sprintf("ccshelf finds no standalone skill %s for this account or project.", ui.SanitizeLine(name))
		if near != "" {
			msg += didYouMean(near)
		} else {
			msg += " It can be a skill that Claude Code includes. If the name is wrong, the setting has no effect."
		}
		out = append(out, strings.TrimSuffix(msg, "."))
	}
	return out
}

// manifestSkills lists the skills that the profile changes.
func manifestSkills(m *profile.Manifest) []string {
	return slices.Concat(m.Skills.Off, m.Skills.NameOnly)
}

// warnTypos checks the names in one profile file, after new or edit.
func (s *session) warnTypos(ctx context.Context, m *profile.Manifest) {
	s.warnPluginTypos(ctx, slices.Concat(m.Plugins.Include, m.Plugins.Exclude))
	if skills := manifestSkills(m); len(skills) > 0 {
		if found, ok := s.standaloneSkills(); ok {
			for _, msg := range skillTypos(skills, found, false) {
				warnf(s.cc, "%s", msg)
			}
		}
	}
}

// skillTypo is a skill name that is probably wrong.
type skillTypo struct {
	// profile is the profile whose file names the skill.
	profile, message string
	// fix is "run: <command>", or "" when the file is not the user's own.
	fix string
}

// warning is the text of a run.
func (t skillTypo) warning() string {
	if t.fix == "" {
		return t.message
	}
	return t.message + " To correct it, " + t.fix
}

// runSkillTypos is the check of the skills before a run. A skill that ccshelf
// does not find can be correct: Claude Code includes some skills, and a shared
// profile can name a skill that only some of its users have. So a message at
// each run needs more evidence: a similar name. The setup check uses it too.
func (s *session) runSkillTypos(r *profile.Resolved) []skillTypo {
	var out []skillTypo
	var found []string
	read := false
	for _, f := range r.Chain {
		skills := manifestSkills(f.Manifest)
		if len(skills) == 0 {
			continue
		}
		if !read {
			var ok bool
			if found, ok = s.standaloneSkills(); !ok {
				return nil
			}
			read = true
		}
		fix := ""
		if f.Source.Kind() == profile.KindPersonal {
			fix = "run: " + commandLine(s.cc, "edit", f.Name)
		}
		for _, msg := range skillTypos(skills, found, true) {
			out = append(out, skillTypo{profile: f.Name, message: msg, fix: fix})
		}
	}
	return out
}
