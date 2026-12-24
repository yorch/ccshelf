# ccshelf and /plugin: what is the difference?

Claude Code already has `/plugin`. This page says what Claude Code does itself, what ccshelf adds, and when you do not need ccshelf.

**In one sentence:** `/plugin` installs plugins and turns them on or off in your settings, and ccshelf picks a different set of the installed plugins for each terminal, without a change to those settings.

ccshelf does not replace `/plugin`. You still install plugins with it. ccshelf is an unofficial project and is not affiliated with Anthropic.

## What Claude Code does itself

We checked these statements in the official documentation on 2026-12-24.

- `/plugin marketplace add` adds a marketplace from a GitHub repository, a git URL, a local path or a hosted JSON file {V}.
- `/plugin install name@marketplace` installs a plugin. You choose a scope: you in every project (user), everyone in a repository (project), or you in one repository (local) {V}.
- `/plugin` and `claude plugin enable` or `disable` turn a plugin on or off. They write the choice to the settings file of a scope {V}. Thus the choice also applies to your next sessions in that scope.
- `claude --settings <file-or-json>` changes settings for one session only {V}. ccshelf uses this official flag.
- A plugin can depend on other plugins, and Claude Code installs them with it {V}.
- Managed settings let an organization force, block and restrict plugins {V}.

## What ccshelf adds

| You want to | Claude Code alone | With ccshelf |
|---|---|---|
| Install a plugin | `/plugin install` | The same. `run --install-missing` calls it for you |
| Use one set of plugins in every session of a project | Project or local scope | Not needed |
| Use a different set in two terminals of the same project | Write a settings file for each set and pass `--settings`. Name every plugin that must be off | `ccshelf run <profile>` |
| Keep new plugins out of a set | Update your settings file after each install | A profile turns off every installed plugin that it does not name |
| Choose MCP servers, model, effort and extra instructions with the set | Several flags | One profile file |
| Share a set with a team | Commit `.claude/settings.json` in each repository | One git repository of profiles, with a review and a pinned version |
| See who owns a plugin and when to use it | The plugin list with descriptions | A catalog with owner, status and review date |

## When you do not need ccshelf

- You have a few plugins and want all of them in every session.
- Each of your projects needs one fixed set. Install the plugins at project or local scope.
- You want one unusual session now and then. Use `claude --settings` with a small JSON file.
- You want to enforce a rule. Use managed settings. ccshelf cannot enforce anything.
- You use Claude Code only in an IDE extension, in the desktop app or in the cloud. ccshelf starts `claude` in a terminal.

ccshelf helps when you change tasks during the day, when you have many plugins, or when a team needs shared and reviewed sets.

## How they work together

1. Install plugins with `/plugin`. Leave them on.
2. Create a profile that names the plugins for a task: `ccshelf new sre-night --plugin sre-kit@acme`.
3. Start it: `ccshelf run sre-night`. The other installed plugins are off in this session.
4. Start plain `claude` when you want everything.

Three points to know:

- If you change a plugin with `/plugin` **inside** a ccshelf session, Claude Code saves the change for your other sessions too. The current session keeps the choice of the profile {R}.
- A plugin that managed settings force on stays on. ccshelf reports it.
- A **profile bundle** (`profile-sre@acme`) is a normal plugin that only depends on others. `/plugin install profile-sre@acme` installs the whole set. It does not start the profile.

## Related pages

- [Getting started](../getting-started.md)
- [Launcher design](../design/launcher.md): the exact `claude` command that ccshelf builds.
- [Uninstall ccshelf](uninstall.md): your plugins stay installed.
