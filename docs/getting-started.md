# Getting started

This page takes you from nothing to a running profile in about five minutes. A **profile** is a named set of plugins, standalone skills and MCP servers. `ccshelf run` starts `claude` with exactly that set, so each terminal can run a different one.

Your organization already has profiles, and a colleague sent you a git URL? Read [Join an organization](guides/join-organization.md) instead.

The examples use a fictional organization called `acme` and fictional plugin names. They are mockups of the format, not captured output. Replace them with your own marketplace and plugins.

## 1. Install ccshelf

You need Claude Code (`claude`) on this machine.

Linux and macOS (WSL counts as Linux). This installs into `~/.local/bin` and needs `curl`:

```sh
curl -fsSL https://github.com/yorch/ccshelf/releases/latest/download/install.sh | sh
```

Windows PowerShell. This installs into `%LOCALAPPDATA%\Programs\ccshelf`:

```powershell
irm https://github.com/yorch/ccshelf/releases/latest/download/install.ps1 | iex
```

Both installers check the SHA-256 sum of the download before they install anything. They need no administrator rights. If the directory is not on your `PATH`, the installer says so. The [install section of the README](../README.md#install) has more options, such as a fixed version. Then check the result:

```sh
ccshelf version
```

You can also build from source. The same section shows how.

**Windows:** ccshelf needs `claude.exe`. It does not start a `claude.cmd` file, which an npm installation can create. If ccshelf finds only that file, it says so. Set `CCSHELF_CLAUDE` to the full path of `claude.exe`.

## 2. Install the plugins in Claude Code

A profile chooses which installed plugins are active. It does not install them. All profiles share the plugins that are installed in your Claude Code configuration.

Inside Claude Code, add the marketplace once and install a plugin:

```text
/plugin marketplace add acme/plugins
/plugin install sre-kit@acme
```

`/plugin marketplace add <source>` adds a marketplace and `/plugin install name@marketplace` installs a plugin from it {V}. You can skip this step. Step 5 shows how ccshelf installs the plugins for you.

## 3. Create your first profile

```sh
ccshelf new sre-night --plugin sre-kit@acme
```

This writes a personal profile file. Add `--description`, `--model` or more `--plugin` flags to put more in it. In a terminal, `ccshelf new` with no flags asks for the values and prints the equivalent command.

Check what the profile does before you run it:

```sh
ccshelf ls
ccshelf show sre-night
ccshelf dry-run sre-night
```

- `ls` lists the profiles of every source.
- `show` prints the resolved plugins, MCP servers and the closure that a trust decision pins.
- `dry-run` prints the exact `claude` command and starts nothing.

## 4. Run it

```sh
ccshelf run sre-night
```

ccshelf starts `claude` with a generated settings file in its own cache directory. The plugins that the profile does not name are masked for that session. Other terminals, and plain `claude`, keep the full set. ccshelf itself writes only its own files, and nothing in `~/.claude`. The one exception is the opt-in `--install-missing` flag in step 5.

Put the flags of ccshelf before the profile name. Everything after the profile name goes to `claude` unchanged. For example, `--resume` goes to `claude`:

```sh
ccshelf run sre-night --resume
```

### Turn a skill off in one profile

A **standalone skill** is a skill in `~/.claude/skills`, not one from a plugin. All of them stay on in a profile unless you turn them off. To disable a skill in a new profile, name it with `--skill-off`:

```sh
ccshelf new notes --plugin docs-writer@acme --skill-off legacy-helper
```

For a profile that exists, open it with `ccshelf edit sre-night` and add the name to the list:

```toml
[skills]
off = ["legacy-helper"]
```

The skill is off only in sessions of that profile. ccshelf does not delete the skill, and plain `claude` and your other profiles keep it. You cannot turn off one skill of a plugin in this way. Leave the whole plugin out of the profile instead.

## 5. If a plugin is not installed

When a profile names a plugin that Claude Code does not list, `ccshelf run` prints a warning with the install command:

```text
warn: plugin sre-kit@acme is in the profile but not installed. To install it, run: ccshelf run --install-missing sre-night. Or install it inside Claude Code with: /plugin install sre-kit@acme
```

When the marketplace is not added, the warning first gives the `/plugin marketplace add` command.

In a terminal, it then asks whether to start anyway. You have two ways to fix this.

**Install the plugin yourself** with `/plugin install` inside Claude Code, as in step 2.

**Let ccshelf install it.** Add `--install-missing`:

```sh
ccshelf run --install-missing sre-night
```

ccshelf prints each command that it will run, then asks you to confirm. After you confirm, it runs `claude plugin install --scope user <id>` for every missing plugin. Claude Code then changes its own settings and plugin cache. It then starts the profile. For a script, or to skip the question, add `--yes`:

```sh
ccshelf run --install-missing --yes sre-night
```

To install only some plugins, name them with `=`. Each one must be in the profile:

```sh
ccshelf run --install-missing=sre-kit@acme --yes sre-night
```

Rules of `--install-missing`:

- It installs only from a marketplace that you already added. It never adds a marketplace.
- It runs the install in ccshelf's cache directory and not in your project.
- It runs after the trust check, and it does not work with a profile from a project source.
- `--yes` installs plugins without a question. A plugin can run code through hooks and MCP servers, so use `--yes` only for profiles that you trust.
- Managed policy still applies, because Claude Code does the install. When Claude Code refuses a plugin, ccshelf prints a warning and starts as it does without the flag.
- `dry-run` has no `--install-missing` flag and never installs anything.

## 6. Use the profiles of your organization

An organization keeps its profiles in a git repository, the org data repo. Add it as a profile source:

```sh
ccshelf init --git-url git@ghe.example.com:acme/claude-marketplace.git --ref v2026.10.1
```

`init` creates the configuration file. If you already have one, add the source to it:

```sh
ccshelf config source add --git-url git@ghe.example.com:acme/claude-marketplace.git --ref v2026.10.1
```

`ccshelf init --force` replaces the whole file instead. It drops your accounts and other sources, and keeps the previous file as `config.toml.bak`.

[Join an organization](guides/join-organization.md) explains each step, the marketplace and how to read the review. In short, list the profiles and trust the one you want to use:

```sh
ccshelf ls
ccshelf trust sre
ccshelf run sre
```

`ccshelf trust sre` shows what the profile runs, with the text of its prompts, and asks you to confirm. In a script, you name exactly what you accept with `ccshelf trust sre --accept <closure-hash>`. `--yes` never accepts trust.

If your organization publishes a bundle for the profile, one command installs all of its plugins. Inside Claude Code, run `/plugin install profile-sre@acme`. A **profile bundle** is a generated plugin whose only content is the list of plugins of the profile. It does not activate anything. You still start the session with `ccshelf run sre`.

If you run an org data repo yourself, see [Run ccshelf for your organization](guides/run-for-organization.md).

## 7. Use your own MCP servers in a personal profile

A profile names MCP servers. The definitions are in a separate file, the **registry**. For personal profiles, create it here:

- macOS and Linux: `~/.config/ccshelf/mcp/registry.toml`
- Windows: `%APPDATA%\ccshelf\mcp\registry.toml`

```toml
[servers.linear]
type = "http"
url = "https://mcp.linear.example/v1"

[servers.issues]
type = "stdio"
command = "npx"
args = ["-y", "@acme-example/issues-mcp@1.0.0"]
env_refs = ["ISSUES_TOKEN_REF"]

[servers.issues.windows]
command = "cmd"
args = ["/c", "npx", "-y", "@acme-example/issues-mcp@1.0.0"]
```

Then name the servers in a profile:

```sh
ccshelf new writing --plugin docs-writer@acme --mcp issues --mcp linear
```

- `env_refs` lists names of environment variables, never values. A name must end in `_REF` or start with `CCSHELF_VAR_`. ccshelf writes `${ISSUES_TOKEN_REF}` into the generated file, and Claude Code replaces it with the value from your shell {V}. Set the variable before you run the profile.
- If your server reads another name, such as `ISSUES_TOKEN`, start it with a small script of your own that sets it.
- The `windows` table replaces the command on Windows. `macos` and `linux` tables work in the same way.
- Servers that you added with `claude mcp add` stay available, and a profile cannot name them. To load only the servers of the profile, add `strict = true` under `[mcp]` in the profile. Then copy each server that you still need into the registry.

## 8. More than one Claude account

You can use two accounts, for example one for work and one for yourself. Create the second account and follow the one-time steps that the command prints to log in:

```sh
ccshelf account add work
ccshelf run --account work sre-night
```

Each account has its own configuration directory, so each account needs its own plugin installs.

To use the new account in every run, make it the default with `ccshelf config set default_account work`.

**To go back to your original login**, select `claude-default` for one run (after v0.11.2), or remove the default account:

```sh
ccshelf run --account claude-default sre-night
ccshelf config unset default_account
```

Plain `claude` always uses your original login, unless you set `CLAUDE_CONFIG_DIR` yourself. See the [launcher design](design/launcher.md) for the details.

## 9. Keep ccshelf up to date

```sh
ccshelf update
```

The command verifies the new release before it replaces the binary, and it can roll back. Automatic checks are off unless you turn them on. To remove ccshelf, see [Uninstall ccshelf](guides/uninstall.md).

## Where to go next

- [ccshelf and /plugin](guides/ccshelf-and-plugin.md): the difference, and when you do not need ccshelf.
- [Join an organization](guides/join-organization.md): from a git URL to a running profile.
- [Run ccshelf for your organization](guides/run-for-organization.md): for the team that publishes profiles.
- [Is ccshelf safe?](guides/security-review.md): facts for security reviewers.
- [Scripts and CI](guides/scripting.md): exit codes, JSON output and trust without a question.
- [Uninstall ccshelf](guides/uninstall.md): remove everything.
- [Command reference](reference/cli.md): every command, flag and exit code.
- [Launcher design](design/launcher.md): what a profile shares and what it changes.
- [Profiles](design/profiles.md): the profile file format and how trust works.
- [Security](design/security.md): the rules that ccshelf keeps, and what it never does.
- [Decision log](DECISIONS.md): why ccshelf works the way it does.
