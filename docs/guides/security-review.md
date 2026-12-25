# Is ccshelf safe? For security reviewers

This page is for the person who must decide if ccshelf is safe to install at work. It gives the facts in one place: what ccshelf writes, which hosts it contacts, which programs it starts, what an organization can control, and what it cannot.

## The short answer

ccshelf is a local command-line tool that starts Claude Code with a chosen set of plugins. It has no server, no background service and no telemetry. It runs with the rights of the user and needs no administrator rights.

It is **not a security boundary**. A profile is a convenience filter, and a user can always start `claude` without ccshelf. If you must enforce a rule, use the managed settings of Claude Code. ccshelf reads them and does not bypass them.

The main risk is the content that a profile selects. Plugins and MCP servers run code on the machine of the developer. ccshelf adds a review and a pin to that step. It does not make an unsafe plugin safe.

ccshelf is before version 1.0. The project reviews its own code, and we know of no independent security audit.

## What ccshelf writes, and where

| What | macOS and Linux | Windows |
|---|---|---|
| Configuration: `config.toml`, `config.toml.bak`, `lock.json` (trust), `project-trust.json`, `protection.json` (what each git source protected, after v0.12.0), `profiles/`, and lock files `*.lock` | `~/.config/ccshelf` | `%APPDATA%\ccshelf` |
| Cache: generated settings, MCP and prompt files, checkouts of profile sources, the plugin list, timestamps | `~/.cache/ccshelf` | `%LOCALAPPDATA%\ccshelf` |
| Account directories, only with `ccshelf account add` or `ccshelf init --account-name` | `~/.claude-<name>`, or the directory you give | `%USERPROFILE%\.claude-<name>`, or the directory you give |
| The binary and its previous version `ccshelf.old`, only with the installer or `ccshelf update` | `~/.local/bin` by default | `%LOCALAPPDATA%\Programs\ccshelf` by default |

`$XDG_CONFIG_HOME` and `$XDG_CACHE_HOME` replace the first two locations on macOS and Linux when they hold an absolute path. ccshelf creates its files for the user only (mode 0600, and 0700 for directories). It checks each generated file and each checkout again before each use.

Some commands also write where you point them:

- `ccshelf new --scope project` writes into `.ccshelf/profiles` of the repository.
- `compile`, `catalog init` and `catalog build` write into the org data repo or the output directory.
- `shell-init --write-cmd-shims` writes `.cmd` files into the directory that you name.

### Does ccshelf change settings.json?

ccshelf itself never writes `~/.claude/settings.json`, any other file in `~/.claude`, or `~/.claude.json`. There is one way in which it causes a change there. `ccshelf run --install-missing` runs `claude plugin install` after a confirmation (or with `--yes`), and Claude Code then changes its settings and plugin cache.

Generated settings hold only a fixed list of keys. A profile cannot write permissions, hooks, authentication or endpoint settings. [Security and policy](../design/security.md#security-requirements-sr1-to-sr5) has the list.

ccshelf never reads or copies the login of Claude Code, and it does not resolve secret references. A profile holds references, such as `op://dev/figma/token`. The limit: ccshelf does not detect a real secret that somebody types into a profile in place of a reference. Such a value goes into the generated settings file.

## Which hosts ccshelf contacts, and when

With no git source and the default configuration, `run`, `ls`, `show` and `dry-run` make no network connection.

| When | Host | What it sends |
|---|---|---|
| For a git source: first use, a new pin, `ccshelf trust`, `ls --refresh`, `run --refresh`, and at most once per day for a tracked branch. **Until you trust a profile at the present tag or branch, each command that reads the profiles asks the host.** With `require_pin = false`, a tag is always asked for | The git host in your configuration, through your own `git`, over HTTPS or SSH only | What `git` sends, with your git credentials |
| `ccshelf update`, or the automatic check if you turn it on (off by default) | `api.github.com`, `github.com` and three `githubusercontent.com` hosts for downloads. Or the server in `[update] base_url`, and the hosts in `[update] asset_hosts` | HTTPS `GET` requests with the ccshelf version. No credentials and no identifier |
| The signature check, when `cosign` is installed | The Sigstore services that `cosign` uses | What `cosign` sends |
| `ccshelf search` and `recommend`, only with `[catalog] remote_url` | The host in that URL | One HTTPS `GET` request |
| `ccshelf doctor --usage-api` | `api.anthropic.com` | The admin key from `CCSHELF_ANALYTICS_KEY` |

The installer downloads from `github.com`, or from the mirror in `--base-url`. Claude Code, its plugins and its MCP servers make their own connections. ccshelf does not see or filter them.

## Which programs ccshelf starts

- `claude`: to list plugins and marketplaces, to read its version (`doctor`), to install plugins with `--install-missing`, and to start the session. On macOS and Linux, the `claude` process replaces the ccshelf process.
- `git`: for git sources and for some org data repo commands. ccshelf turns off git hooks and the password prompts of `git` for the fetch of a source. `git` can start `ssh` and your credential helper, and these can still ask you.
- `cosign`: for `ccshelf update`, when it is on `PATH`.
- `$VISUAL` or `$EDITOR`: for `edit` and `config edit`.
- The new ccshelf binary: `update` runs it once to check its version before it replaces the old one.
- `/usr/bin/plutil` on macOS: to read managed preferences.

ccshelf starts each program directly, without a shell. The MCP servers and hooks of a session are started by Claude Code, not by ccshelf.

## What your organization controls

| Control | Where | What it does |
|---|---|---|
| Review of profiles, prompts and MCP servers | `CODEOWNERS` and branch rules of your org data repo | Decides what developers can be asked to trust |
| Pins | `ref` in the configuration of the user | A tag or commit. Trust is bound to the commit and the content, so a moved tag cannot change a profile that the user trusted. Before the first trust, ccshelf follows the tag, but a moved tag cannot silently drop protection (see "Known limits") |
| Protected plugins and MCP servers | `[protect]` in `ccshelf.toml` of your org data repo | No profile turns them off while the user has your source configured and ccshelf can read it. If ccshelf cannot read it, the lists that the user trusted before, and the lists that ccshelf last read, still apply. If ccshelf never read the source on this machine, there is no protection. Commands still work, and ccshelf prints a warning (see "Known limits") |
| `on_blocked = "fail"` | `[policy]` in a profile | ccshelf refuses to start (exit code 3) when it can see that managed policy blocks something the profile needs. The default `warn` starts without it |
| Managed settings of Claude Code | Your device management | The only real enforcement. It covers sessions with and without ccshelf |

These managed settings of Claude Code are useful {V}:

- `strictKnownMarketplaces` lists the allowed marketplaces.
- `disableSideloadFlags` rejects `--mcp-config`, `--plugin-dir` and similar flags.
- `allowManagedHooksOnly` limits hooks to those that you manage.
- `enabledPlugins` with `true` forces a plugin on, and with `false` blocks it.

With `disableSideloadFlags`, ccshelf still selects plugins, but it cannot add the MCP servers of a profile.

`ccshelf doctor --policy` prints, on any machine, which managed settings ccshelf found and which features they block. It cannot read settings that the claude.ai admin console delivers, and it says so.

## What a user can undo

**ccshelf has no machine-level configuration.** Every setting is in files that the user owns. An administrator cannot lock them with ccshelf. A user can:

- start `claude` directly, without a profile and without your protected list.
- remove your source, which removes its protection. ccshelf names the plugins that lose protection and asks (or needs `--yes`), but it does not stop the user.
- turn off `require_pin`, allow project profiles, or give another `--config` file.
- write a personal profile with `inherit_user_settings = false`. It drops the hooks, deny rules and MCP servers in the user settings. ccshelf prints a warning. A shared profile cannot do this.
- trust a profile without reading it.

Therefore, do not use `[protect]` as your only audit control. Force the audit plugin on with managed `enabledPlugins`.

## How releases are signed and checked

- A release needs a merged release pull request. The design also requires two approvals of a protected environment. That approval is a setting of the GitHub repository, so you cannot confirm it from the code.
- Each release has archives, `checksums.txt`, a keyless `cosign` signature of that file, an SBOM for each archive and a GitHub build provenance attestation.
- The installer and `ccshelf update` always check the SHA-256 sum of the archive. They check the signature **only when `cosign` is on `PATH`**. Without it, the sum shows a damaged download, but not a hostile release server. The installer says so.
- To make the signature mandatory, use `--require-signature`, or set `require_signature = true` under `[update]` in `config.toml`.
- The binaries are not notarized for macOS and not signed with Authenticode for Windows.

[SECURITY.md](../../SECURITY.md#verifying-a-release) has the commands that verify a release by hand, and the way to report a vulnerability. For a fleet, verify one release, publish it on an internal host, and turn off `ccshelf update` checks (they are off by default).

## Known limits

- The trust review does **not** list the hooks, MCP servers and programs inside a plugin. It names the plugin only. Review plugins in the marketplace repository.
- A pin of the org data repo does not pin the installed plugins. Claude Code installs and updates them from the marketplace.
- A tag or branch can move to a commit that protects less. After v0.12.0, ccshelf remembers what each git source protected. It keeps the old protection, prints a warning in each run, and names the command that accepts the change. The first read on a machine has nothing to compare with, and `dir` and `plugin` sources are not covered. In v0.12.0 and earlier, protection can change without a message while the user trusts no profile of your source. Pin a full commit id, or block tag updates in the repository.
- An unreachable source does not stop ccshelf. If it was never downloaded on this machine, nothing is known about its protected plugins. `run` then starts your other profiles **without its protection** and prints a warning on stderr. To check a machine first, use `ccshelf ls --refresh`. After v0.11.2, it exits 1 when it cannot refresh or read a source.
- An MCP command such as `npx -y some-package` runs what the package registry serves. Pin the version in the command.
- Policy detection is best effort. ccshelf reports what it cannot tell as unknown, and `on_blocked = "fail"` does not stop on unknown.
- Default-deny works at launch. A plugin that somebody installs during a session can load in it.
- Sessions that do not start through ccshelf (IDE extensions, the desktop app) see all plugins.
- The automated tests use a fake `claude`. Real Claude Code was tested by hand on macOS. [Platform support](../design/platform.md) has the details.
- ccshelf accepts a configuration file that other users can write. Keep the directory private.

## A checklist for approval

- [ ] Read this page and [SECURITY.md](../../SECURITY.md).
- [ ] Verify one release by hand, with its signature.
- [ ] Decide which rules need managed settings, and test them with `ccshelf doctor --policy`.
- [ ] Set code-owner review and tag protection on the org data repo.
- [ ] Decide who reviews a new plugin or MCP server.
- [ ] Tell developers what to do when ccshelf asks for trust. [Join an organization](join-organization.md) explains it.
