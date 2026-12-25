# CLI and interaction model

Command set and the interactive and flag-based interaction model (R6).

## CLI sketch
- `run [--refresh] <profile> [-- claude args]` (`--refresh` checks tracked branches for a new commit now). Flags of ccshelf go before the profile name
- `ls`
- `show <p>` (resolved closure and overrides. A token estimate is not built)
- `diff <a> <b>`
- `dry-run <p>` (prints exact `claude` command)
- `init` (create config, optionally from an org data repo URL, pinned with `--ref` or tracking `--branch`)
- `new <p> [--scope user|project] [--from <p2>]`
- `edit <p>`
- `trust <p> [--full]`, `trust --project` (a summary, the details, a short recap, then the question, see [security.md](security.md), SR2)
- `account add <name> [--dir] [--default] [--marketplace] [--plugin]`, `account ls`, `account rm <name>` (named accounts, see [launcher.md](launcher.md), section 3). The global `--account <name>` picks one for any command.
- `config [show|path|source ls|add|pin|rm|set|unset|edit]` (change the configuration after `init`, see below)
- `shell-init <bash|zsh|fish|pwsh>`
- `compile [--check]`
- `lint`
- `catalog init [dir]`
- `catalog build`
- `search <q>`
- `recommend` (rule-based, no LLM)
- `doctor [--setup] [--policy]` (outside an org data repo: the setup of this machine. In one: overlap, unused, deprecated-in-use, stale owners. Both: policy shadowing and the capability matrix. See "The two checks of `doctor`")
- `update [--check] [--version vX.Y.Z] [--prerelease] [--dry-run] [--require-signature] [--rollback] [--yes] [--force] [--allow-downgrade]` (verified self-update, see [update.md](update.md)).

### The two checks of `doctor`
`ccshelf doctor` has two modes, and its first line says which one runs.

| Mode | When | What it checks |
|---|---|---|
| org | In the root of an org data repo, or with `--root <dir>` | The catalog and the profiles of the org |
| setup | Elsewhere, or with `--setup` | The setup of this machine |

- In org mode the first line is a note on stderr, so stdout stays as it was. In setup mode it is the first line of stdout.
- `--setup` with `--root`, `--usage-file`, `--usage-api`, `--usage-days` or `--skills-dir` is a usage error.
- A directory with a broken `ccshelf.toml` or marketplace file keeps the error of the org mode. An explicit `--root` that is not an org data repo is an error too.

The setup mode has these rules:
1. **Read only.** It writes nothing (no cache entry, no trust record, no update state), uses no network and starts no install. The automatic update does not run after it.
2. **Git sources come from the cache.** It uses the commit that a run would use. Without a trusted commit, it uses the newest cached one. `ccshelf ls --refresh` refreshes the sources. It only reads the protection record, and DOC123 names what a source no longer protects.
3. **It agrees with `run`.** It builds the same session, and it evaluates managed policy with the same function (`launchNeeds` in `internal/cli/launcher/run.go`). It names the profiles that `run` refuses.
4. **One problem does not stop the rest.** Each source has a time limit, and so has each call of `claude`. It asks `claude` each question once for each account. After a timeout it does not ask again.
5. **Each area gets `ok`, `warn`, `error` or `skipped`.** The areas are claude, config, accounts, sources, profiles, plugins, policy and update. Each finding has a stable code (DOC101 to DOC123, or POL001 to POL007).

The severity follows the effect on a run. A profile that needs trust is information. A policy block on a profile that the user does not trust yet is a warning, because `run` stops at the trust check first.

The exit codes are the same in both modes: 3 when managed policy blocks something that a profile needs, else 1 for another error finding, else 0. Warnings keep 0.

With `--json`, the kind stays `doctor`. The field `mode` is `org` or `setup`. In setup mode the object `setup` holds `areas`, `sources` and `profiles`. The other fields are the same in both modes.

## Interaction model (R6)
**Requirement R6 (decided 2026-10-06):** the CLI supports both an **interactive mode** (prompts, pickers and wizards) and a **flag and option based mode**. Neither replaces the other.

### Rules
1. **Flags are the contract.** Every command is fully usable with flags and arguments alone, for scripts, CI, shell aliases and documentation. Interactive mode is an additional front-end over the same command definitions, never the only way to do something.
2. **When interactive mode is used.** Only when all of these are true:
   - stdin, stdout and stderr are all terminals (prompts go to stderr)
   - `--no-interactive` is not set
   - the `CI` environment variable is not set
   - the terminal is not `dumb`.

   Otherwise a missing required value is an error, never a prompt. The error names the missing flags and exits with code 2 (usage).
3. **Flags beat prompts.** The CLI does not ask again for a value given on the command line. Interactive mode only asks for what is missing.
4. **Parity.** Every interactive flow ends by printing the equivalent flag-based command line (for example `Equivalent: ccshelf new sre --from base --plugin sre-kit@acme`), so a script can replay a session.
5. **Trust prompts fail closed.** To accept a changed profile closure (any change, with risky items marked), the user must give one of these: an explicit interactive confirmation, or an explicit flag that names what is accepted. An example of the flag: `ccshelf trust sre --accept <closure-hash>`. `--yes` never accepts trust, and non-TTY and CI runs never default to allow (see the trust model in [profiles.md](profiles.md), "Profile sources and sharing").
6. **No prompts after `claude` starts.** The launcher prompts only before it starts `claude`. It restores the terminal to its original state before it starts or replaces itself with `claude`, so Claude Code's own terminal handling is untouched.
7. **Machine-readable output.**
   - Every command supports `--json` (stable schema, versioned) and a plain text format, with the exceptions in "JSON output" below.
   - `show --json` and `diff` use the effective value of a field that a profile does not set. In `mcp`, `claudeai_connectors` is `keep` and `strict` is `false`, and the `defaults` array lists the fields that fell back to these values. A profile that leaves a field unset and a profile that sets the default value give the same `diff` result. `diff` also compares the definition of each MCP server and the value of each environment variable that both profiles have. It prints only the name of an entry that differs (`changed` in `--json`), never the value.
   - The CLI honors `NO_COLOR` and `--no-color`.
   - When stderr is not a terminal, the CLI writes no color codes to it, unless `ui.color` is `always`.
   - Color is never the only carrier of meaning.
   - `--plain` gives a line-oriented prompt mode for screen readers and dumb terminals.
8. **Stable exit codes** (0 success, 1 failure, 2 usage error, 3 blocked by policy, 4 needs trust, 130 interrupted), documented, so scripts can react.
9. **Shell completion** for bash, zsh, fish and PowerShell comes from the same command definitions. It also completes profile and account names:
   - It reads the configuration, local directory sources and a trusted project folder only. It does not fetch, prompt or write.
   - It does not offer the profiles of `git` or `plugin` sources.
   - An error gives no candidates.
   - The bash script uses the bash-completion package when it is loaded. Without the package, the script reads the words itself, so it also works on a minimal system and in the bash 3.2 of macOS.
10. **Command groups.** A group such as `account` or `config source` prints its help when it has no argument. An unknown subcommand exits 2.

### JSON output
With `--json`, a command that succeeds writes one JSON document on stdout: `{"version": 1, "kind": "<kind>", "data": ...}`. Within a version, `data` can get new fields, but no field goes away or changes its type. Fields marked with `?` are absent when they are empty. A character that a terminal obeys or hides is written as a `\u` escape. `--json` never asks a question.

A command that fails writes one document of kind `error` on stderr. The exit code is the same as without `--json`. `lint`, `compile --check`, `doctor`, `catalog build` and `ls --refresh` can write their result on stdout and still fail because of what they found.

| Kind | Command | Fields of `data` |
|---|---|---|
| `error` | a command that fails (on stderr) | `message`, `hint?`, `code`, `data?`, `warnings?`, `notices?` |
| `profiles` | `ls` | a list of `name`, `description?`, `owner?`, `status?`, `kind`, `source`, `tracks?`, `shadows`, `conflict`, `error?`, `update?` |
| `profile` | `show` | the resolved profile, with `closure_hash`, `closure`, `trust` and `warnings` |
| `diff` | `diff` | `a`, `b`, `identical`, `lists`, `scalars` |
| `dry-run` | `dry-run` | `profile`, `account?`, `command`, `env?`, `unset_env?`, `settings`, `mcp_config?`, `prompt_file?`, `instructions_dir?`, `warnings` |
| `new` | `new` | `name`, `scope` (`user` or `project`), `path`, `created` |
| `edit-path` | `edit --path` | `profile`, `path` |
| `trust` | `trust`, `trust --accept` | `profile`, `closure_hash`, `already_trusted`, `review?` |
| `trust-project` | `trust --project --accept` | `path`, `folder_hash`, `already_trusted`, `enabled`, `review?` |
| `trust-revoke` | `trust --revoke` | `profile?`, or `project_path?` with `--project` |
| `init` | `init` | `path`, `created`, `changed`, `backup?`, `profiles_dir`, `sources`, `update_mode`, `account?` (`name`, `dir`, `created`, `steps`) |
| `config-path` | `config path`, `config edit --path` | `path`, `exists` |
| `config` | `config show` | `path`, `exists`, `sources`, `trust`, `update`, `catalog`, `accounts`, `default_account?`, `claude`, `ui` |
| `config-sources` | `config source ls` | a list of `number`, `type`, `name?`, `url?`, `ref?`, `branch?`, `trusted_commit?`, `path?`, `plugin?`, `marketplace?`, `state` (`ok`, `not-cached`, `unavailable` or `unknown`) |
| `config-change` | `config source add`, `pin` and `rm`, `config set` and `unset` | `path`, `changed`, `backup?`, `weakening`, `comments_dropped`, `nothing_fetched_or_trusted`, and for `pin` `checked_commit?`, `protection?` |
| `accounts` | `account ls` | a list of `name`, `config_dir`, `default`, `exists`, `builtin` (true for `claude-default`) |
| `account-add` | `account add` | `name`, `dir`, `created`, `persisted`, `default`, `steps`, `comments_dropped` |
| `account-rm` | `account rm` | `name`, `config_dir`, `was_default`, `directory_deleted`, `comments_dropped` |
| `lint` | `lint` | `summary`, `findings` |
| `doctor` | `doctor` | `mode`, `summary`, `findings`, `skipped`, `capabilities?`, `policy_sources?`, `setup?` |
| `compile` | `compile` | `check`, `changed`, `bundles`, `skipped`, `drift`, `notes`, `written` |
| `catalog-build` | `catalog build` | `out`, `files`, `pruned?`, `kept?`, `plugins`, `profiles`, `lint` |
| `catalog-init` | `catalog init` | `dir`, `mode`, `dry_run`, `entries`, `written`, `overwritten`, `backups`, `suggestions`, `refused`, `git_init`, `notes`, `todo` |
| `search` | `search` | `source?`, `untrusted?`, `query`, `matches` |
| `recommend` | `recommend` | `source?`, `untrusted?`, `dir`, `recommendations` |
| `update` | `update` | `action`, `current`, `latest?`, `updateAvailable`, and more in [update.md](update.md) |
| `version` | `version` | `version`, `commit`, `date`, `goVersion`, `os`, `arch` |

- **Warnings.** After a success, warnings and other notices are text on stderr, as without `--json`. After a failure, stderr holds only the `error` document. Its `warnings` list holds the text of each `warn:` line, and `notices` holds the other lines.
- **Unavailable sources.** A source that ccshelf cannot download or read, and that is not in the cache, is a warning in `ls`, `show` and `dry-run`. They exit 0. What the source protected when ccshelf last read it stays protected. If ccshelf never read it, its protection is not known. A script has two ways to find this:
  - `ls --refresh` contacts the remotes. It writes the list and then exits 1 when it could not refresh or read a source, also when an older copy is in the cache.
  - `config source ls --json` uses no network and does not start `claude`. Its `state` says whether a run can use the source now without a download: `ok`, `not-cached` (a git source that is not downloaded), `unavailable`, or `unknown` for a `plugin` source. Only this command gives the field.
- **Interruption.** Ctrl+C while a command reads the sources exits 130. The command prints no list and no warning about the protection of a source.
- **Trust without `--accept`.** `trust <profile>` exits 2 and writes nothing on stdout. In the `error` document, `data` holds `profile`, `closure_hash` and `review` (the text of the review). With `--project`, `data` holds `path`, `folder_hash` and `review`. A hash that does not match gives the same `data` and exits 4. To accept, give the hash to `--accept`.
- **Exceptions.** `run` starts `claude` and writes no result of its own. `completion` and `shell-init` print a script. `--help` prints text, and so does a command group without a subcommand, except `config`, which gives an `error`.

### Keyboard prompts (D-46)
`Select` and `MultiSelect` questions use an inline keyboard picker when stdin is a capable, file-backed terminal. The keys:
- up/down navigate without wrapping
- Enter chooses or submits
- Space toggles a multi-selection
- typing filters a filterable question (Backspace erases, Ctrl+U clears).

A multi-selection survives filtering, including an empty result, and returns the original option indexes in ascending order. Frames stay within 100 columns, 14 rows and 10 visible options, further bounded by the real terminal size. The picker sanitizes and caps each external segment, so a hostile profile cannot forge or overflow a prompt line.

The picker falls back to the numbered line prompt described above whenever the keyboard path cannot be trusted:
- `--plain`
- a non-TTY
- `CI`
- `--json`
- a redirected or non-file prompt stream
- an unsupported raw/VT console
- a terminal too small for the full key legend.

Both paths honor `NO_COLOR`/`--no-color` (the keyboard output contains no color escapes). Both cancel with the existing interrupted mapping (Ctrl+C, Ctrl+D, EOF, context/signal cancellation). The keyboard picker also cancels with Escape and Ctrl+Z.

Text and yes/no questions, and the numbered line prompt, read a whole line that the terminal edits. Thus Escape does not cancel them. When the answer to a text or yes/no question contains the code of Escape or an arrow key, the prompt says to press Ctrl+C and asks again.

Before returning, spawning or replacing itself with `claude`, a keyboard prompt restores the terminal to its original state (raw input and scoped output). It reports a restoration failure rather than ignoring it. A Linux PTY test asserts the exact before/after state and that the next reader still receives its whole line. The prompt reads input by synchronous polling on Linux/macOS and by Win32 console events on Windows, so no background reader is left behind. A resize during a picker exits safely with a `retry with --plain` hint instead of redrawing with stale dimensions.

A picker answers with the highlighted row on Enter, including a question that has no opt-in default (`HasDefault`). The numbered line prompt remains the strict form, which re-asks a question without a default.

### Wizards and write confirmations (D-47)
The full `init` and `new` wizards gather only what flags did not provide. Then they print a sanitized summary of exactly what they will write and ask a **default-no** confirmation (`Write this configuration?`, `Create this profile? (does not grant trust)`). The command-local `--yes` answers only that write question. It never accepts trust, and on its own it neither starts nor suppresses the wizard. Declining, aborting or cancelling before the gate writes nothing (the wizard re-checks a canceled read immediately before the first write). A declined confirmation exits 1, so that a script sees that nothing was done. It prints the command's own message (`canceled: nothing was written` for `new`, `configuration not written` for `init`) without `error:`, because the user chose it. An abort or cancel (Escape, Ctrl+C, Ctrl+D) prints `canceled` and keeps the interrupted code 130. The `init` wizard starts with one line that says that the setup is optional and that Enter skips a question. It ends with the next command to run, and `new` does the same for a personal profile.

The equivalent command replays the run prompt-free:
- `init` records `--update-mode <effective> --yes` (plus `--force` when used).
- `new` records `--scope`, `--yes` and `--no-interactive` with its content flags.

Every equivalent command repeats `--config` when it was given.

A partial-flag run prints no equivalent command because it asked nothing.

### `config`: change the configuration after `init` (D-50)
`init` creates `config.toml`, and it is the only command that replaces a whole file (with `--force`). `account add` also creates the file when it is missing. `init --force` keeps the previous file as `config.toml.bak`, also when that file is invalid. It keeps the `[update]` section and names the other settings that it drops. When it drops a source that protects plugins or MCP servers, it needs the same confirmation as `config source rm` (see "Lost protection" below). When the file is invalid, it cannot name them, so it needs that confirmation too, and it keeps `[update]` only if it can read that section. `init` checks the sources and the account before it writes anything. Everything after setup goes through `ccshelf config`, which works with flags alone:
- `config path`
- `config show` (sources numbered from 1, `--json` kind `config`)
- `config source ls|add|pin|rm`
- `config set|unset <key> [value]`
- `config edit`.

In a terminal, bare `ccshelf config` is a menu (add a source, change a pin, remove a source, change a setting, open in the editor). The menu returns after each action, including a declined write or a refused change (it reports the problem). Only Done or an interrupt leaves it. With no terminal or `--no-interactive` it prints help and exits 2. A command that lacks a value (`source add` with no source flag, `source pin`/`rm` with no number, `set` with no key) asks only on a terminal. Otherwise it exits 2 and names the flag.

- **Allowlist.** `set` and `unset` accept only `trust.on_change`, `trust.require_pin`, `trust.trust_project_profiles`, `trust.branch_check_interval`, `update.mode`, `update.interval`, `catalog.remote_url`, `default_account`, `ui.color` and `ui.interactive`. The same validator that the file uses checks each one. The commands refuse these keys with exit 2 and a pointer to the dedicated command or to `config edit`, because they widen what ccshelf trusts or runs:
  - accounts
  - sources
  - `claude.path`
  - the update source (`update.base_url`, `update.cosign_identity_repo`, `update.asset_hosts`).
- **Repeated setup (`--if-missing`).** `init`, `new` and `config source add` refuse something that already exists. With `--if-missing`, a request that already holds is a success (exit 0). The command says so and writes nothing, so a setup script can run again. When something exists but differs, the command still fails, changes nothing and names the difference.
  - `init` compares only what its flags name: the sources, the account with its directory, and the update mode. `--if-missing` does not combine with `--force`.
  - `new` compares the values of the whole profile with its content flags, not comments or layout. Without content flags, an existing file is enough.
  - `config source add` needs the same ref, branch, folder and marketplace.
- **Write confirmation.** Like the wizards above, a write shows the changed lines (before and after) and asks a default-no `Write this configuration?`. `--yes` answers only that question, and declining exits 1 with `configuration not written`. Without a terminal, the command writes a non-weakening change without asking. Nothing here records trust. Only `config source pin` uses the network (see "Lost protection" below). No command in this group touches `lock.json` or `project-trust.json`. `source pin`, `source rm` and `edit` update `protection.json`. In a terminal the wizard path prints the equivalent flag command, ending in `--yes`.
- **Weakening changes.** These need `--yes` when there is no terminal (exit 2 naming `--yes`) and always print a warning:
  - `trust.require_pin` turned off
  - `trust.trust_project_profiles` turned on
  - `update.mode` set to `install`
  - `update.require_signature` turned off
  - a new or re-pinned git source whose ref is not a tag or full commit id (possible only while `require_pin` is off)
  - a git source that is added with `--branch`, or switched to a branch or to another branch (D-55). The branch can move, but every new commit still needs trust.

  A change to what is trusted to supply code or releases also weakens:
  - `claude.path`
  - `update.base_url`
  - `update.cosign_identity_repo`
  - a new `update.asset_hosts` entry
  - the `marketplace` of an existing plugin source
  - the URL of an existing git source (compared by position when the number of sources is unchanged, so a removal is not flagged, but a one-step swap of sources is flagged, conservatively)
  - any new `dir` source whose path contains a variable, anywhere in the path (ccshelf reads the variable at every run).

  Lost protection also weakens (SR3): a source goes, moves to another repository, folder or plugin, or gets another ref or branch, and a plugin or MCP server that its org config protects is then not protected by another source.
  - This applies to `source rm`, `source pin`, `config edit` and `init --force`. The message names the plugins and MCP servers. In `init --force`, `--yes` confirms it too.
  - The check reads local files only, except in `config source pin`. A `git` source is read from its verified cache, at the trusted commit or at the full commit id in `ref`. Otherwise the names come from the newest cached commit, and the message says so.
  - When ccshelf cannot read the org config (nothing is cached, the folder does not exist, the file is invalid), the message says that it cannot check, and the change needs the same confirmation. This is always so for a `plugin` source, because only `claude` can locate the installed plugin. The plugin itself is protected and is named.
  - For a new ref or branch, ccshelf compares the lists of the old and the new commit, and asks only for a real loss. `config edit` and `init --force` compare only when both are cached. Otherwise the message says that ccshelf cannot check the new commit and names `config source pin`, and the change needs the same confirmation. A source that is known to protect nothing needs none.
  - `config source pin` fetches what it needs for the comparison, from the git address of the source, with the checks and limits of a run. The time limit for all fetches together is 2 minutes. When the remote is not reachable, the message first says to check the network and run the command again. `--yes` is the second choice, because ccshelf then does not know whether the version exists or what it protects.
    - A commit that a run would use without network access (a full commit id or the trusted commit) comes from the cache when it is there. Then the command does not use the network. For any other ref it asks the remote, so it sees where a tag points now. It also fetches the old ref when the cache does not hold it.
    - The fetched checkout goes to a temporary folder. It moves into the cache only when the new pin is written. A refused pin therefore does not change the commit that a later run falls back to. The command records no trust.
    - When the remote answers and does not have the ref, the command exits 1 and writes nothing, also with `--yes`.
    - When the fetch fails for another reason (no network, no access, a broken org config), the command prints a warning with the reason and uses only the cache, as `config edit` does.
    - `--offline` skips the network. The command then does not check that the ref exists.
    - When no protection is lost, the command asks no question about it. It prints the short commit that it checked and the next commands (`ccshelf ls`, `ccshelf trust <profile>`).
    - With `--json`, the result has `checked_commit` (absent when the new lists could not be read) and `protection`: `kept`, `lost` or `unknown`. `nothing_fetched_or_trusted` is `false` when the command used the network.
  - The old lists include the names in the protection record (see [security.md](security.md), SR3), so a moved tag that the user did not accept is also a loss.
  - `config source pin` with the ref or branch that the source already has accepts a smaller list after a moved tag (D-90). It fetches the ref, compares it with the record, asks (or needs `--yes`), and changes no configuration. When nothing is recorded for the source, or the record is empty, it uses no network. When it cannot fetch the ref, it prints a warning, keeps the old protection and exits 0.
  - When the existing file is invalid, nobody can tell what its sources protect. `init --force` and `config edit` say so and need the same confirmation.

  These changes are not weakening:
  - going back to a stricter or default value
  - changing `trust.on_change`
  - removing a source that is known to protect nothing
  - adding a pinned source (a new source still needs trust before any of its profiles run).
- **Unavailable `dir` sources.** `config source add` and `init` accept a `dir` source whose variable is not set or whose folder does not exist, and print a warning. In a later command such a source is unavailable, like a git source that cannot be fetched: the command prints a warning and the other sources still work.
- **Missing `--config` file.** A command that uses the configuration stops when `--config` names a file that does not exist (exit 1, with a hint). The defaults have none of the sources, accounts and protected plugins of the intended file, so a typo would drop them. `init` and `account add` still create the file, `config path` prints its name, and commands that do not use the configuration (`version`, `completion`, `--help`) still work. A missing default file gives the defaults.
- **Profiles that stop working.** `config source rm` names the personal profiles that extend a profile of the removed source. It reads local files only, so it does not name a profile when the source is not in the cache or is a `plugin` source.
- **Next step.** `new` names `ccshelf trust <name>` as the next step when a run of the new profile needs trust, for example because it extends a shared profile. Otherwise it names `ccshelf run <name>`.
- **Branches (D-55).** `init --git-url`, `config source add --git-url` and `config source pin` take `--branch <name>` instead of `--ref`. Giving both is a usage error (exit 2). `pin` can switch a source between a tag or commit and a branch, and it clears the other key. In a wizard, the question for a tag or commit also accepts `branch:NAME`, and the printed equivalent command uses `--branch`. `init` also prints the weakening warning for a branch. It never asks for `--yes` because of it, because `init` keeps its meaning for `--yes` (the write in the full wizard). `run` and `dry-run` take `--refresh` (see [profiles.md](profiles.md), "Tracking a branch"). `trust.branch_check_interval` takes a duration from 1h to 8760h and is not a weakening change.
- **Files.**
  - The file must already exist (exit 1 with a hint to run `init`).
  - A write re-encodes the struct, so **comments and layout are lost**. The summary says so when the file has a `#` comment. The command keeps the previous file as `config.toml.bak` (0600, replaced atomically, a symlink at either name is refused).
  - Every ccshelf command that writes the file holds an exclusive operating-system lock on `config.toml.lock` next to it (mode 0600, never deleted). A command that asks nothing takes the lock before it reads the file, so parallel commands build on each other and all changes land. A command that prompts takes the lock only for the write, never during a prompt. `config source pin` never holds the lock during a fetch. When it asks nothing, it takes the lock after the fetch and reads the file again. If the source changed meanwhile, it writes nothing (exit 1). A command waits 15 seconds at most for the lock, and then exits 1 without a write.
  - The command compares the bytes read at the start again just before the write. If the file changed meanwhile (an editor, or another command while a prompt was open), nothing is written (exit 1, `changed while editing`). When ccshelf cannot take the lock, only a command that has something to write fails. It never writes without the lock.
  - The confirmation diff compares the file as it is with the exact bytes about to be written, so dropped comments, added empty tables and any layout change are visible.
  - The command validates paths (`~`, `$VAR` in account directories and `claude.path`) as they would expand, but writes them as the user wrote them, so a `set` changes only its own lines. `account add` and `rm` use the same unexpanded, checked save: they keep `config.toml.bak` and refuse to write when the file changed since they read it. An existing entry and an explicit `--dir` keep the text that the user wrote, and the default directory is written as an absolute path. An `account add` that changes nothing writes nothing. When an `account add` or `account rm` writes over a file that has comments, it prints `warning: wrote <path> without its comments (the previous file, with the comments, is kept as <path>.bak)` on stderr after the write. The backup holds the comments. It prints no warning for a skipped write, a new file or a file without comments. With `--json`, `account add` and `account rm` set `comments_dropped`. `account rm --json` writes kind `account-rm` with `name`, `config_dir`, `was_default`, `directory_deleted` (always `false`) and `comments_dropped` (D-64). A missing file is created by `account add`, which names the new file on stderr, and the create is refused if the file appeared since it was read.
  - The command refuses duplicate sources (same type and repository, directory or plugin id) with a hint to use `source pin` or `source rm`. It compares git URLs after lower-casing the host and dropping a trailing `/` and `.git`, and `git@host:p` equals `ssh://git@host/p`. Another folder (`--path`) of the same repository is a different source.
  - Validation errors name sources from 1, like `show` and `ls`.
- **`config edit`** opens a copy (0600, created exclusively in the config folder) in `$VISUAL` or `$EDITOR` and checks it like the real file. Only if the copy is valid does it replace `config.toml` with the text exactly as saved (comments kept, previous file in `.bak`). For an invalid copy, the command prints the errors (with line and column when the parser gives one, and value errors name the key). It leaves the original untouched, keeps the copy and exits 1. If the editor fails, the command keeps the copy and prints its path, as for an invalid copy. A new `config edit` starts from the current file, so copy the fix over. `config edit` may repair a currently invalid file, needs a terminal (`--path` prints the path instead), and does not create a missing file.

### Human-readable presentation (D-42)
The CLI uses restrained presentation: task-grouped root help, a short getting-started sequence, readable labels, and explicit `hint:` lines rather than banners or emoji. Root help groups commands into profiles, discovery and diagnostics, org data repo maintenance, and setup and utilities. Usage errors point to the failing command's `--help` unless a more specific recovery hint or missing-value instruction is already available.

Tables keep their aligned layout at normal widths. When the terminal cannot fit even the minimum column widths, they switch to wrapped, labeled records separated by blank lines, retaining values rather than truncating them. The fallback also works with `--plain`. Piped output has no terminal-width limit and retains the aligned layout. A terminal only one column wide cannot display a two-column character, so that character becomes `?` in the fallback.

An empty profile or account list, a search with no matches, and an empty recommendation result are successful results on stdout, with a next-step `hint:`. Diagnostics and prompts remain on stderr. JSON keeps its existing envelope, collection types and exit codes, without human-only empty-state text. Scripts should use `--json` rather than parse presentation layouts.

### `update` (D-40)
`ccshelf update` follows the rules above. Its flags, confirmation, `Equivalent:` line, exit codes, `--json` output, trust model and the automatic update (`[update]` keys, terminal and `CI` conditions, `CCSHELF_NO_UPDATE_CHECK`) are in [update.md](update.md).

### Scope for the first release
Interactive:
- a profile picker when `ccshelf run` or bare `ccshelf` is run in a terminal without a name (filter as you type)
- a `new` wizard (name, user/project location, parent, multi-select of installed plugins, standalone skills to hide, MCP servers) ending in a default-no creation confirmation
- an `init` wizard (config location, profile sources, optional account, update mode) ending in a default-no write confirmation
- the `trust` diff-and-confirm
- `edit` opens `$EDITOR`.

Not in scope for the first release: a full-screen dashboard or persistent TUI manager.

### Design implications
- **One command tree** (a single source for flags, help, completion and prompts) and a thin prompt layer behind an interface (`Prompter`), so tests can feed scripted answers to flows.
- **Library choice** is deferred to implementation, with constraints:
  - static binary, no cgo
  - works on Windows consoles (Windows Terminal and legacy conhost, with a plain fallback)
  - minimal dependencies (supply-chain surface)
  - no network use.
- **Testing:** non-interactive behavior with golden files on every OS. Interactive flows with the scripted `Prompter` in unit tests plus a small pty smoke test per OS (ConPTY on Windows).
- **Cross-platform:** raw-mode terminal handling differs per OS. The terminal restore of rule 6 interacts with the Windows spawn-and-wait versus Unix `exec` choice.
- **Security:** prompts must not echo secrets, and an interactive default must never be less safe than the flag default. The implementation:
  - A question has no default unless it opts in (`HasDefault`).
  - Trust confirmations use `ConfirmRisky`, which has no default and needs the typed word `yes`.
  - Labels, hints and errors are single-line sanitized, so a hostile profile cannot forge a prompt line.
  - The terminal's echo state is restored when a secret prompt is cancelled.

  The `CI` variable set to any non-empty value (including `false`) disables prompts. `ccshelf` flags placed after the profile name (they would go to `claude`) exit 2 with a hint, `edit` needs a terminal, and `ls --refresh` re-resolves moved tags and tracked branches. It prints one line on stderr for each ref that now points to another commit than the trusted one, with the profiles that it changes. With `--json`, such a profile has an `update` object (`source`, `ref`, `trusted_commit`, `commit`). When `ls --refresh` cannot refresh or read a source, it exits 1 after the list. In the printed equivalent command, the CLI redacts secret-looking flags and the argument after one.

## `catalog init`: set up an org data repo
`ccshelf catalog init [dir]` creates a new org data repo, or adds the missing pieces to an existing marketplace repo. It never changes an existing file silently (see [catalog-and-org-repo.md](catalog-and-org-repo.md), "Setting up the data repo"). It follows the interaction rules above:

- **Flags are the contract.**
  - `--marketplace-name`, `--org`, `--owner`, `--platform-owners` (repeatable or comma separated)
  - `--ccshelf-ref`, `--ccshelf-version`, `--runner-label`, `--default-branch`
  - `--mode new|adopt`, `--sidecars stub|none`
  - `--profiles-only`: a repo of profiles with no marketplace or catalog. `--marketplace-name`, `--owner` and `--sidecars stub` are then usage errors. The printed `Equivalent:` command keeps it. In a terminal, when the flag is not given, the wizard asks "Does this repo hold only profiles (no plugin marketplace or catalog)?" before the marketplace-name question. The default is no. It does not ask when a marketplace exists (the default file or one in `catalog.marketplaces`), when `--marketplace-name`, `--owner`, `--sidecars stub` or `--no-config` is given, or when an existing `ccshelf.toml` would make the answer yes impossible. An existing `ccshelf.toml` with `enabled = false` means profiles-only, with or without a terminal: ccshelf prints a note and does not ask. Without a terminal there is no question.
  - `--example-profile`
  - the `--no-<group>` flags (`--no-config`, `--no-marketplace`, `--no-sidecars`, `--no-codeowners`, `--no-workflows`, `--no-readme`, `--no-gitattributes`, `--no-gitignore`)
  - `--dry-run`, `--yes`, `--force`, `--write-suggestions`
  - `--quiet` (do not print the suggested lines of `needs-merge` files, which stay in `--json`)
  - `--git-init`
  - the global `--json` (data kind `catalog-init`) and `--root` (the directory when no argument is given).
- **Required values.** The command needs:
  - the marketplace name (unless an existing `marketplace.json` has it or the marketplace and README are skipped)
  - the platform owners (unless `ccshelf.toml` and CODEOWNERS both exist or are skipped).

  On a terminal, the command asks for missing values. It derives defaults from the directory name, an existing CODEOWNERS catch-all or the organization in the `origin` remote URL (read-only). It asks once for a missing action pin. Without a terminal (or with `CI`, `--no-interactive` or `--json`) a missing value exits 2 and names every missing flag, `--yes` included.
- **Confirmation.** Without `--yes` a terminal run shows the plan and asks `Write these files?` (default no). A non-interactive run needs `--yes`, or `--dry-run` to print the plan and write nothing. `--yes` confirms the plan only. It has nothing to do with trust.
- **Parity.** An interactive run ends with the `Equivalent:` line on stderr (every value that was chosen, plus `--yes`, or `--dry-run` when that was the choice).
- **Exit codes.**
  - 0 on success (including `nothing to do` and a plan with `needs-merge` entries).
  - 2 for an invalid or missing flag value and for a refused target argument (`..`, the file system root, the home directory or a directory above it, `~/.claude`, `$CLAUDE_CONFIG_DIR`, ccshelf's config and cache directories, the tool repository).
  - 1 for a file system condition: the target or a parent is a symbolic link or not a directory, a conflict such as an existing `.bak` or a directory where a file belongs, a write error (the files written are listed, and removed again when this run created them), a declined confirmation, `git init` failing.
  - 130 when interrupted.
- **Scope.** Nothing is committed, pushed or fetched. `--git-init` runs only `git init` (initial branch `main`) and only when there is no `.git`.

### Reading a published catalog
Outside an org data repo, `ccshelf search` can retrieve the published `catalog.json` when `[catalog].remote_url` is set in the user's `~/.config/ccshelf/config.toml` (or the platform's config directory). For each search it fetches over HTTPS, caps the response at 8 MiB, and requires the current catalog format version. This setting takes precedence over the configured profile sources for search and profile recommendations. Plugin recommendations still need the org data repo's marketplace relevance rules. `catalog build` and the org check of `doctor` still use org data repo files.
