# Launcher: invocation, shared state and accounts

Design description. Stage 0 (macOS only) tested masking via `--settings`, `--setting-sources`, `--strict-mcp-config`, auth under those flags, and parallel runs. Everything else here is design intent or inference from the docs, marked as such. `ccshelf` is the chosen command name.

## 1. Invocation flow: `ccshelf run sre -- --resume`
The launcher is a compiler plus a process starter. It is never in the data path: it doesn't proxy or intercept the conversation.

1. **Resolve the profile** (pure file work):
   - Read config and the source list.
   - Find `sre`.
   - Follow `extends`.
   - Produce one resolved profile (plugins, skill overrides, MCP servers, session defaults).
2. **Look at the machine** (read-only):
   - `claude plugin list --json` for installed plugin ids, install paths and scopes.
   - Managed-settings files and other policy signals.
   - Report profile plugins that aren't installed, with the `ccshelf run --install-missing` command. When `claude plugin marketplace list --json` does not list the marketplace, first print the `/plugin marketplace add` command. It has the URL of a configured git source only when the `.claude-plugin/marketplace.json` of that source has the name of the marketplace. Otherwise the message says to ask for the source. ccshelf never adds a marketplace. Never install silently. With `run --install-missing[=id,id]` (D-65), print the install commands, ask (or take `--yes`), then run `claude plugin install --scope user <id>` for each plugin whose marketplace is already added. The policy check comes first: ccshelf does not install a plugin that managed policy blocks, and installs nothing when policy stops the launch. When the local copy of the marketplace does not list the plugin, do not offer an install. Suggest the nearest name instead ([profiles.md](profiles.md), "Names that look wrong").
3. **Compile into generated files**:
   - A settings file. Its `enabledPlugins` sets `false` for every installed plugin not in the profile (default-deny, regenerated each run so new installs don't leak). It sets `true` for the profile's plugins (whether `true` is needed is untested). The file also has `skillOverrides` for standalone skills, and `env`/`model`/`outputStyle` defaults. `effort` is not a settings key. The launcher passes it as a flag.
   - An MCP config file when the profile uses `strict` (its servers, or an empty list).
   - The launcher names files by a hash of their content and writes them atomically into its cache dir, so concurrent runs share or never collide.
   ```json
   {
     "enabledPlugins": {
       "design-kit@acme": true, "sre-kit@acme": true,
       "seo-tools@acme": false, "frontend-design@claude-plugins-official": false
     },
     "skillOverrides": { "legacy-helper": "off" },
     "env": { "CCSHELF_PROFILE": "sre" }
   }
   ```
4. **Build the command line**:
   ```
   claude --mcp-config <cache>/mcp-<hash>.json                       # only if the profile adds MCP servers
          --strict-mcp-config                                         # if the profile uses strict
          --setting-sources project,local                             # if inherit_user_settings = false
          --append-system-prompt-file <path>                          # if the profile sets one
          --add-dir <cache>/instructions-<hash>                       # if the profile has instructions
          --effort high                                               # if the profile sets it
          --settings <cache>/settings-<hash>.json                     # always, and always last
          --resume                                                    # passthrough args
   ```
   The order matters. `--mcp-config` and `--add-dir` are variadic in `claude`: each one takes every argument up to the next option. If one of them came last, `claude` would read a prompt that the user passes through as one more config file or directory, and would exit 1 {R} (2.1.354). `--settings` takes exactly one value, so it always ends the generated part. The launcher does not write a `--` separator, because `claude` would then read passthrough options as text.
   A profile `model` is the `model` key of the settings file, not a flag.

   With instructions, the launcher also sets `CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1` in the environment of `claude` and in the `env` of the generated settings file. The settings entry is needed because a settings `env` value beats the process environment, and the `--settings` file beats project and user settings {V} ([stage 0 addendum](../research/instructions-stage0.md#addendum-settings-precedence-and-session-reads-2026-10-09)). Managed settings beat `--settings`. If managed settings turn the variable off, the instructions do not load. The launcher cannot change that (R3). It reads the managed `env` entry of this one variable and prints a warning at launch. Other managed `env` entries are not read. The detection is best effort. It does not see server-managed settings. Under `managedSourcesBehavior: "merge"`, the reader of ccshelf lets the `env` map of a higher tier replace the whole `env` map of a lower tier. How Claude Code merges `env` across tiers is {U}. A profile cannot set the variable itself, because the profile env allowlist refuses `CLAUDE_CODE_` names. A profile without instructions gets no new key. The directory `<cache>/instructions-<hash>` holds one file, `CLAUDE.md`, with the joined instructions of the profile (mode 0500 for the directory and 0400 for the file). The name carries the SHA-256 of the content. Without the variable, `--add-dir` does not load CLAUDE.md {V} ([stage 0 note](../research/instructions-stage0.md)). Claude Code can edit an added directory {V}. The launcher builds the directory read-only (directory mode 0500, file mode 0400; on Windows the file gets the read-only attribute and the directory stays writable {U}). This stops an accidental write only. The same user can change the modes. Before every launch the launcher therefore checks that the directory is a real directory (no link or junction) that the user owns, with mode 0500 on Unix, and that it holds exactly one regular file named `CLAUDE.md` (no link, mode 0400 on Unix) with the expected bytes. If the check fails, the launcher rebuilds the directory in a temporary directory and renames it into place. If the content is right and the modes are wrong, the launcher probes the cache file system with a temporary file. If the file system ignores file modes (some network and FAT file systems), the launcher accepts the directory on the content check alone, does not rebuild it (a rebuild would replace the directory under running sessions) and prints one warning that the directory is not read-only. A directory with wrong content is rebuilt on every file system. A `--add-dir` in the passthrough arguments gets a warning, because the variable also loads CLAUDE.md files from the directories that the user adds.

   The generated settings file hides plugins, skills, connectors and other MCP servers (`enabledPlugins`, `skillOverrides`, `disableClaudeAiConnectors`, `deniedMcpServers` with full server names). So the core path uses no sideload flags. The launcher **validates the generated JSON before every launch**, because Claude Code ignores an invalid settings file silently (exit 0, no message). With `inherit_user_settings = false` it adds `--setting-sources project,local` (this drops the user layer, and the launcher re-adds only what the profile sets). If policy blocks a flag or key, behavior follows `[policy] on_blocked` (`warn` drops that part, `fail` refuses).
5. **Start `claude` and step aside**: `exec` on Unix, spawn and wait on Windows (see [platform.md](platform.md), "Starting `claude`"). Passthrough works for non-interactive use: `ccshelf run sre -- -p "summarize this repo"`.
6. **Write nothing shared**: it does not write `~/.claude/settings.json`, `~/.claude.json` or the plugin cache (Claude Code rewrites its own state as usual). The one exception is the opt-in `run --install-missing` flag (step 2). It has Claude Code install plugins at user scope, which changes the settings and plugin cache of the account.

Concurrency: two terminals produce two command lines pointing at two immutable files, so neither reads anything the other wrote (tested on macOS with three parallel sessions).

What breaks if Claude Code changes the instructions route: the route depends on `--add-dir`, on the variable `CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD` and on the rule that an added directory loads `CLAUDE.md`. If Claude Code removes or renames the variable, the instructions are silently absent from the session. The stage 0 runs used `-p` mode only {V}. For interactive mode the docs say the same CLAUDE.md hierarchy loads, but no interactive run was made {U}. The built-in Explore and Plan subagents skip CLAUDE.md, so they do not see the instructions {V}. In `-p` mode without compaction, Claude Code did not read the added CLAUDE.md again during the session, not even for a subagent that started later {V}. After compaction, the docs say that Claude Code re-injects the project-root CLAUDE.md from disk {V}, so an added-directory CLAUDE.md may be read from disk again, and an edit during a session could then reach that session {U}. The read-only directory and the check before launch repair the file for the next launch. They do not protect the running session. Open points, all {U}: whether Claude Code reloads skills or rules from the added directory during a session; whether a user `settings.json` env value of 0 turns the loading off (inferred from the precedence, not run); and whether the CLAUDE.md files of project `permissions.additionalDirectories` load when the variable is set. A real-`claude` check of the init event cannot show the instructions, so the opt-in integration test must ask the model for a marker phrase.

What breaks if Claude Code changes: the design depends on `--settings` honoring `enabledPlugins`, `skillOverrides`, `disableClaudeAiConnectors` and `deniedMcpServers`, and on `claude plugin list --json`. ccshelf does not read the Claude Code version and does not gate a feature on it. Run the real-`claude` init-event test against new releases.

## 2. What is shared between profiles
Without an account (section 3), the launcher never sets `CLAUDE_CONFIG_DIR`, so all profiles use the same `~/.claude` and `~/.claude.json`. Profiles in one account share the rows below. Auth and parallel runs were tested. The rest is inferred from how `CLAUDE_CONFIG_DIR` is documented.

| Thing | Shared? | Notes |
|---|---|---|
| Auth (login) | Yes | Tested: OAuth works with the flags used. Log in once. |
| Projects and folder trust | Yes | Common per-project state in `~/.claude.json`. |
| Session history | Yes, mixed | Transcripts are per project, not tagged by profile. `/resume` lists sessions from all profiles. Resuming under a different profile loads that session with different plugins (untested). |
| Auto memory and CLAUDE.md | Yes | Per project, not per profile. Per-profile memory is not possible without a separate config dir (#91770 asks for it natively). **Decision: shared is fine.** A profile can add its own CLAUDE.md-style text with `[instructions]`. That text is generated per launch and does not change your files. |
| User settings | Yes by default | Permissions, hooks, model, statusline stay in effect because masking merges per key. With `inherit_user_settings = false` they are dropped. Auth still works (tested). |
| Plugin install cache | Yes | One copy of each plugin. Profiles only change what's enabled. Avoids the duplication and "corrupted" warnings of config-dir-per-profile. |
| claude.ai connector auth | Yes | Connected once. `strict` hides connectors for a session without affecting their auth. |

Not hidden by a profile: a repo's own `.claude/skills/`, `.claude/agents/` and `.claude/settings.json` still apply. Its `.mcp.json` also applies, unless the profile uses `strict`, which drops project `.mcp.json` servers too. `strict` degrades to a `deniedMcpServers` list in two cases:
- Managed policy blocks `--strict-mcp-config` and the profile has `on_blocked = "warn"`. With `on_blocked = "fail"`, the launcher exits.
- The org protects an MCP server the profile does not provide.

The list holds the installed plugins' servers (never the profile's own or protected ones). The launcher then warns that servers from the user's own settings or project files stay available. Plugin masking outranks project settings (`--settings` has higher precedence).

A profile is a **loading filter, not a security or identity boundary**: profiles share credentials, history and memory.

## 3. Combining profiles with accounts (decided: document it)
Two independent axes:
- **Profile** = which plugins/skills/MCP are active (task-based). Launcher feature, shared state.
- **Account** = which Claude Code identity and data directory is used (work vs personal, different login). Done with a separate `CLAUDE_CONFIG_DIR`.

An account switch isolates credentials, user settings, installed plugins and marketplaces, history, memory and plugin cache. A profile then filters within that account.

### Three ways to combine, from least to most built-in
1. **Honor the environment (works from day one).** The launcher inherits the environment, and its own `claude plugin list --json` call runs under the same environment. So `CLAUDE_CONFIG_DIR=~/.claude-work ccshelf run sre` just works, and so does any existing account switcher (e.g. quinnjr/claude-code-profiles, shell aliases) that sets that variable first. **Requirement:** the launcher never unsets an existing `CLAUDE_CONFIG_DIR`, and only an explicit `--account` flag replaces it (D-24).
2. **Built-in accounts (nicer UX).** Config names accounts and the launcher sets the variable for the child:
   ```toml
   # ~/.config/ccshelf/config.toml
   default_account = "work"            # top-level key; omit to use Claude Code's default dir

   [accounts.work]
   config_dir = "~/.claude-work"       # sets CLAUDE_CONFIG_DIR for the child
   [accounts.personal]
   config_dir = "~/.claude-personal"
   ```
   Usage: `ccshelf run --account personal sre`. ccshelf flags go before the profile name. Everything after it is passed to `claude`, and a known ccshelf flag there is rejected. A profile may pin a default with the top-level `account = "work"` field.
3. **Delegate to an existing tool.** Keep using a config-dir switcher and run `ccshelf` inside it (way 1).

### Which account a command uses
`config.ResolveAccount` picks the account in this order (D-24):
1. The `--account` flag. It wins over an existing `CLAUDE_CONFIG_DIR`, because the flag is the stated intent for this run. ccshelf prints a warning that says so.
2. An existing `CLAUDE_CONFIG_DIR` in the environment. ccshelf passes it through unchanged. When a profile `account` or `default_account` would apply, ccshelf ignores it and prints a warning that names it.
3. The `account` field of the profile.
4. `default_account` in `config.toml`.
5. None: Claude Code's default directory. ccshelf does not set the variable.

**The name `claude-default` is reserved** for Claude Code's default directory, which holds the original login. It works for `--account` and for the `account` field of a profile, so that login stays reachable when `default_account` names another account. Its rules:
- ccshelf never sets the variable for it, because Claude Code keeps the login and `.claude.json` in another place when the variable is set, also when it names `~/.claude`. When `--account claude-default` replaces an existing `CLAUDE_CONFIG_DIR`, ccshelf removes the variable from the environment of the child. `dry-run` prints `env -u CLAUDE_CONFIG_DIR` (`unset_env` in JSON).
- It cannot be the value of `default_account`. Unset `default_account` instead.
- An account that a configuration already has under this name wins, so an older configuration keeps its meaning. `account add` refuses the name for a new account.

An empty `--account ""` is a usage error (exit 2). It never means "no account", because an unset shell variable would then choose a login without a word.

`--account` is a global flag, so every command accepts it. The launcher commands that open the profile sources (`ls`, `show`, `diff`, `edit`, `new`, `trust`, `shell-init`, `dry-run` and `run`) resolve the account in this order. Their `claude plugin list` calls run under that account. `doctor --installed` also resolves the account in this order, without step 3, because no profile applies. It prints the same warnings and runs `claude plugin list` under that account. Before it reads the profile, `run` uses the flag, the environment or `default_account`. Then it applies the profile's `account` field. A `plugin` profile source is read before that step. If the profile then selects another account, `run` refuses with exit 2 and tells you to pass `--account` explicitly. An unknown account name is a usage error (exit 2) that lists the known names. `dry-run` puts the variable in the command that it prints. The equivalent command that ccshelf prints after a prompt keeps `--account`.

### Managing accounts
- **`ccshelf account add <name>`** adds an account. The steps:
  1. It checks the name: lower-case letters, digits and hyphens, at most 32. An account is a name, never a path.
  2. It checks the directory (`--dir`, default `~/.claude-<name>`). The directory must be absolute after `~` and `$VAR` expansion. It must not be `~/.claude`, inside it or above it. It must not go through a symlink or belong to another account. If it exists, it must be empty or already this account's directory. For another directory with content (for example one that `account rm` kept), the error tells you to add `config_dir` under `[accounts.<name>]` with `ccshelf config edit`.
  3. It creates the directory with mode 0700 and saves the account in `config.toml`. `--default` also sets `default_account`.
  4. It prints the one-time steps that you run yourself: start `claude` with the variable set, `/login`, then the marketplace adds (`--marketplace`, repeatable) and plugin installs (`--plugin name@marketplace`, repeatable) inside the account.
- **`ccshelf account ls`** lists the accounts and marks the default. When there is at least one account, it also lists `claude-default` (`builtin` in JSON).
- **`ccshelf account rm <name>`** removes the account from `config.toml`. When it was the default, `default_account` becomes unset. The directory, with its login, plugins and history, is never deleted.
- **`ccshelf init --account-name <name>`** (with `--account-dir`) adds an account during setup. The `init` wizard also offers one.
- **`ccshelf config set default_account <name>`** changes the default. You can change the accounts themselves only with `account add`, `account rm` or `config edit` (see [cli.md](cli.md)).

The launcher never reads, copies or moves credentials, never touches the macOS Keychain and never deletes an account directory.

### What changes per account
- **Installed plugins and marketplaces are per config dir**, so each account must install its plugins (`/plugin marketplace add ...` and installs) separately. The launcher's installed-plugin list is also per account. A profile can list plugins that exist in one account but not another. `run` then warns "plugin <id> is not installed and was not written", and `doctor --installed` reports DOC008.
- **Plugin cache is duplicated per account.** Do not symlink `plugins/` between accounts: that triggers "corrupted" warnings (#82272, #85325). Accept the duplication, or evaluate `CLAUDE_CODE_PLUGIN_SEED_DIR` (a read-only pre-populated plugin dir for containers, where plugins still must be enabled) as a way to dedupe. Untested.
- **Org profiles are shared across accounts**, because they come from the profile sources, not from the config dir. The `plugin` source type needs the data-only plugin installed in each account that uses it. `git` and `dir` sources work in any account.
- **Auth storage differs by OS** (see [platform.md](platform.md), "Facts from the docs"). Either way each account has its own login.
- **Managed settings still apply to every account** (Claude Code reads them from system paths).
- **Base preferences diverge**: the user layer (`settings.json`) is per account, while profile settings arrive through `--settings` and are common to all accounts.

### Unverified, to test (O-12)
The automated tests use a fake `claude`. They check the account choice and the environment of the child. These Claude Code behaviors still need a real second config dir:
- `claude plugin list --json` under a non-default `CLAUDE_CONFIG_DIR` returns that dir's plugins (expected).
- Masking, `--strict-mcp-config` and `--setting-sources` behave the same under a second config dir.
- Whether a second login is needed to run the test: a human has to do the interactive `/login` in the second dir (e.g. in the prompt: `! CLAUDE_CONFIG_DIR=~/.claude-test claude`). Then Stage 0 tests can be repeated against it.
- Seed-dir dedupe behavior.

### Hazards a profile does not remove (from the review round; reported, not all tested)
- **A profile session can change global state.** `/plugin` enable and disable, and `claude plugin enable` (user scope by default), write the user's `enabledPlugins`. Enabling a masked plugin inside a profile session does nothing there (the command-line settings win) but enables it everywhere else. `/skills` writes `.claude/settings.local.json`.
- **Default-deny is not airtight mid-session.** Plugins installed or synced after launch load on `/reload-plugins` and are not in the mask. Closing the `/plugin` panel runs `/reload-plugins`. Synced plugins also sync in the background after start.
- **`--resume` and `--continue` across profiles.** The recorded system prompt, including an appended prompt, is reused on resume until compaction. The old transcript lists the other profile's skills and agents. The launcher should warn when the profile differs from the one that started the session.
- **Project plugins.** Default-deny also masks plugins a repo enables in its own `.claude/settings.json` and plugins under `.claude/skills/` (`@skills-dir`). The installed list must be built in the session's working directory, and a `project_plugins = keep|mask` option is needed.
- **Sessions that don't use the launcher** (IDE extensions, the desktop app, and probably agent-team teammates) see everything. A VS Code setting, `claudeCode.claudeProcessWrapper`, could run the launcher as a wrapper (unverified).

