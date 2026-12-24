package launcher

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/yorch/ccshelf/internal/cache"
	"github.com/yorch/ccshelf/internal/claude"
	"github.com/yorch/ccshelf/internal/cli/clicore"
	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/marketplace"
	"github.com/yorch/ccshelf/internal/profile"
	"github.com/yorch/ccshelf/internal/ui"
)

// rootMarketplaceFile is the file that Claude Code reads when the user adds a
// repository as a marketplace {V}. The other files of catalog.marketplaces do
// not count, because "/plugin marketplace add <repository>" does not read them.
const rootMarketplaceFile = ".claude-plugin/marketplace.json"

// listMarketplaces lists the marketplaces that the user added, once per
// invocation. It runs in the cache directory, not the project, so a project
// cannot add or shadow a marketplace (SR3). It keeps a failure too, so that a
// claude that hangs costs one timeout. Only a canceled command is not kept.
func (s *session) listMarketplaces(ctx context.Context, bin string) ([]claude.Marketplace, error) {
	if s.marketplacesListed {
		return s.marketplaces, s.marketplacesErr
	}
	dir, err := cache.Dir()
	if err != nil {
		return nil, err
	}
	list, err := claude.ListMarketplaces(ctx, bin, dir, s.env)
	if ctx.Err() != nil {
		return nil, err
	}
	s.marketplaces, s.marketplacesErr, s.marketplacesListed = list, err, true
	return list, err
}

// missingAdvice returns one message per marketplace for the plugins of the
// profile that claude does not list. Each message says what is missing and
// gives the commands that fix it, in order. ccshelf never adds a marketplace
// itself.
func (s *session) missingAdvice(ctx context.Context, bin string, r *profile.Resolved, installed, missing []string) ([]string, error) {
	var out, order []string
	byMkt := map[string][]string{}
	for _, id := range missing {
		if !validPluginID(id) {
			out = append(out, fmt.Sprintf("plugin %q is in the profile but not installed (and is not a valid plugin id)", ui.SanitizeLine(id)))
			continue
		}
		_, mkt := claude.SplitID(id)
		if byMkt[mkt] == nil {
			order = append(order, mkt)
		}
		byMkt[mkt] = append(byMkt[mkt], id)
	}
	if len(order) == 0 {
		return out, nil
	}
	// An error leaves the state unknown, and the message says so.
	list, lerr := s.listMarketplaces(ctx, bin)
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("listing marketplaces: %w", err)
	}
	count := map[string]int{}
	for _, m := range list {
		count[m.Name]++
	}
	// --install-missing refuses a profile from a project source.
	project := slices.ContainsFunc(r.Chain, func(f *profile.File) bool { return f.Source.Kind() == profile.KindProject })
	for _, mkt := range order {
		var ids, near []string
		for _, id := range byMkt[mkt] {
			state, meant := checkPlugin(id, installed, list, lerr)
			if state == pluginUnlisted {
				// An install cannot work, so the message does not offer it.
				out = append(out, fmt.Sprintf("plugin %s is in the profile but not installed, and your local copy of marketplace %s does not list it.%s %s. If the plugin is new, first run inside Claude Code: /plugin marketplace update %s",
					id, mkt, didYouMean(meant), correctName(s, r, func(m *profile.Manifest) bool { return slices.Contains(m.Plugins.Include, id) }), mkt))
				continue
			}
			ids, near = append(ids, id), append(near, meant)
		}
		if len(ids) == 0 {
			continue
		}
		subject, them := "plugin "+ids[0]+" is", "it"
		if len(ids) > 1 {
			subject, them = "plugins "+strings.Join(ids, ", ")+" are", "them"
		}
		native := "inside Claude Code with: /plugin install " + strings.Join(ids, " and /plugin install ")
		install := "install " + them + " " + native
		// ccshelf does not install an npm package, or from a marketplace that
		// is listed more than once.
		flag := !project && mkt != "npm" && count[mkt] <= 1
		if flag {
			install = "run: " + s.installCommand(r.Name)
		}
		addCmd, ask := "/plugin marketplace add "+s.marketplaceURL(mkt), ""
		if strings.HasSuffix(addCmd, " ") {
			addCmd += "<source>"
			ask = fmt.Sprintf(" Ask the owner of the profile for the source of marketplace %s.", mkt)
		}
		msg := subject + " in the profile but not installed"
		switch {
		case mkt == "npm" || (lerr == nil && count[mkt] > 0):
			switch {
			case flag && !s.install.On:
				msg += ". To install " + them + ", " + install + ". Or install " + them + " " + native
			default:
				// With --install-missing, ccshelf already tried.
				msg += ". Install " + them + " " + native
			}
			if meant := didYouMean(near...); meant != "" {
				msg += "." + meant
			}
		case lerr != nil:
			msg += fmt.Sprintf(". ccshelf cannot tell whether marketplace %s is added.%s If it is not, first add it inside Claude Code with: %s. Then %s", mkt, ask, addCmd, install)
		default:
			msg += fmt.Sprintf(", and marketplace %s is not added.%s%s Add it inside Claude Code with: %s. Then %s", mkt, didYouMean(near...), ask, addCmd, install)
		}
		out = append(out, msg)
	}
	return out, nil
}

// installCommand is the command that installs the missing plugins of a profile.
func (s *session) installCommand(name string) string {
	args := []string{"run", "--install-missing"}
	if s.cc.G.Account != "" {
		args = append(args, "--account", s.cc.G.Account)
	}
	return commandLine(s.cc, append(args, name)...)
}

// marketplaceURL returns the repository URL of the configured git source that
// is the marketplace named mkt, or "" when that is not certain: no source has
// that name in the marketplace file at the root of its repository, or sources
// with different URLs do.
func (s *session) marketplaceURL(mkt string) string {
	found := ""
	for _, src := range s.sources {
		l, ok := src.(interface{ Locator() string })
		if !ok || !s.gitIDs[src.ID()] || src.Root() == "" {
			continue
		}
		cfg, _, err := orgConfigOf(src)
		if err != nil || !cfg.Catalog.Enabled {
			continue
		}
		m, err := marketplace.LoadFile(src.Root(), rootMarketplaceFile)
		if err != nil || m.Name != mkt {
			continue
		}
		url := strings.TrimPrefix(l.Locator(), "git:")
		if config.ValidateGitURL(url) != nil || strings.ContainsAny(url, " \t") || (found != "" && found != url) {
			return ""
		}
		found = url
	}
	return ui.SanitizeLine(found)
}

// commandLine renders a ccshelf command that the user can copy. It adds
// --config, so that the command uses the same configuration file.
func commandLine(cc *clicore.Context, args ...string) string {
	words := []string{"ccshelf"}
	if cc.G.ConfigPath != "" {
		words = append(words, "--config", cc.G.ConfigPath)
	}
	words = append(words, args...)
	line, err := ui.Join(shell(cc), words)
	if err != nil {
		return strings.Join(append([]string{"ccshelf"}, args...), " ")
	}
	return line
}

// printNext names the next command after a success. It prints nothing with
// --json.
func printNext(cc *clicore.Context, what, command string) {
	if !cc.Mode.JSON {
		fmt.Fprintf(cc.Streams.Err, "Next, %s: %s\n", what, ui.SanitizeLine(command))
	}
}

// printNextSource names the next commands after a profile source was added.
func printNextSource(cc *clicore.Context) {
	printNext(cc, "list the profiles", commandLine(cc, "ls"))
	printNext(cc, "review a profile before you run it", commandLine(cc, "trust")+" <profile>")
}
