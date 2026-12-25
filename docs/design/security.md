# Security and policy

Security requirements SR1 to SR5 (added after the security review) and the managed-policy model (R3).

## Present status
SR1 to SR5 are implemented and released. The tool stays in adversarial review, and we know of no independent security audit. The threat model and the way to report a problem are in [SECURITY.md](../../SECURITY.md). The question "is it safe to use?" has its own page for reviewers: [Is ccshelf safe?](../guides/security-review.md).

Known limits:
- The trust review does not list the hooks and MCP servers inside a plugin.
- The closure pins the name of a plugin, not its version.
- The installer and `ccshelf update` check the signature only when `cosign` is present, unless you require it.
- A user can undo each ccshelf setting on their own machine. Only the managed settings of Claude Code enforce a rule.

## Security requirements (SR1 to SR5)
**History:** added 2026-10-06 after the security review. The verdict of the review was that the trust model was "not acceptable as written". That verdict was about the first design, before any product code. The review required SR1 to SR3 before a first release, and SR4 and SR5 before anyone runs the tool in corporate CI. It also required a written threat model and a `SECURITY.md` before the repo goes public. I verified the settings-file claim underneath SR1 (see [stage0.md](../research/stage0.md)): a `--settings` file can switch a session to `bypassPermissions`.

**SR1: closed profile schema.** The generator writes only an allowlist of settings keys: `enabledPlugins`, `skillOverrides`, `disableClaudeAiConnectors`, `deniedMcpServers`, `model`, `outputStyle` and env names that pass the env allowlist (`internal/envpolicy`). The env allowlist accepts **only** these names:
- Names in the `CCSHELF_VAR_<NAME>` namespace.
- Names ending in `_REF`.
- `CCSHELF_PROFILE`.

The launcher alone also writes one more name, `CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD`, with the value `"1"` only. It writes the name only when the profile has instructions, and never from a profile. The validator accepts no other value and no other `CLAUDE_CODE_` name.

As defense in depth, the env policy first applies a denylist of known-dangerous prefixes such as `ANTHROPIC_`, `NODE_`, `PYTHON`, `JAVA_`, `LD_`, suffixes such as `_OPTIONS`, and exact names. The launcher passes `effort` as a command-line flag, not as a settings key. A profile can never write `permissions`, `hooks`, `apiKeyHelper`, `*McpServers` allow lists or `disableAllHooks`. Otherwise a profile's env alone could redirect every prompt and file to another endpoint or run code at process start. MCP server definitions are not part of a profile: a profile names servers, and the definitions live in a reviewed registry in the org data repo. A golden test proves that no profile, however crafted, produces a key outside the allowlist.

**SR2: trust the resolved closure, pinned by commit SHA.** A shared profile cannot carry permissions, hooks, auth or endpoint settings (SR1). But it still selects plugins and MCP servers that run code, so loading one is effectively running code from that source.
- Every non-personal source needs explicit trust. The launcher loads org profiles only from sources already trusted by the org (a pinned git ref, an explicit git branch, later an allowlisted marketplace). Project sources (a `.ccshelf/` folder in a cloned repo) are **off by default**, and the user trusts them per repo (path plus hash, like direnv `allow`). A project source can never define MCP commands, env, prompt text or instructions. Otherwise a malicious repository could run code through the launcher while skipping Claude Code's own workspace trust and per-server MCP approval.
- The lockfile (`~/.config/ccshelf/lock.json`) hashes the **fully resolved closure**: the profile, its `extends` parents, the MCP registry entries it references, the prompt file bytes and the source commit SHA. A change to `mcp/registry.toml` that alters what `figma` runs changes the hash.
- The lockfile has one entry per profile and source. The source of a project profile includes a hash of the real path of its folder, so two repositories with a profile of the same name have separate entries. An entry from an older ccshelf without that hash never matches, and the profile needs trust once more.
- For a closure that includes a non-personal (org or project) source, every change needs trust again: `ccshelf trust <profile>` shows a diff and asks. This includes identity-only edits such as `description`, `when_to_use`, `model` or `effort`. A personal-only closure is always trusted. A closure never trusted before still prompts on a terminal.
- The review starts with a summary in plain words. The programs that run on this machine come first, with the full command. Then come the plugins, the texts for the model, the names of the environment variables that the profile sets and that MCP servers read, and the session settings. An MCP server counts as unchanged on this machine only when each field that applies there is the same. The details follow:
  - The text of each prompt and instructions file, or a line diff from the trusted text. A text longer than 40 rows is cut, and the review says so and names the file. `ccshelf trust <profile> --full` cuts nothing.
  - The old and the new value of each changed field. The lockfile stores digests of the texts, MCP entries and identity fields, not their values. ccshelf reads the old values from the cached checkout of the trusted commit (or a cached prompt), with no network. It uses an old value only when its digest is the one in the lockfile. Otherwise the review says that the old value is not available.
  - For a new personal profile that extends a shared profile which the user trusts at the same commit and content, only what is new. `--full` shows everything. The profile still needs its own trust.
- All text in the review is untrusted. ccshelf replaces control, bidirectional and invisible characters, starts each line of file text with `|`, and breaks long lines itself, so a text cannot look like a line of ccshelf. Invisible characters include variation selectors and the other default-ignorable characters of Unicode. Only one U+FE0F directly after an emoji stays. A name that is not plain (a path, an output style, a protected server) is quoted, and each space in it is visible. Runs of spaces are visible in every value. The review shows the in-memory content that the accepted hash covers. The trust check refuses a closure whose texts or MCP entries do not match its items.
- Directly before the question, ccshelf repeats the most important points in a few lines, because a long review moves its summary off the screen: the programs that run on this machine (or their number and "listed above" when they do not fit), the numbers of plugins, texts and environment variables, and a set or changed model and effort.
- `ccshelf trust --project` lists the files and profile names of the folder. The list and the hash come from one read. When a private cache file holds the earlier list, each file is marked new, changed, removed or unchanged. `project-trust.json` keeps its format.
- The details of a change list risky items first and mark them:
  - every profile's controls (plugins, skills, MCP servers and controls, `extends`, account, `inherit_user_settings`, `session.env`, prompt file name, `on_blocked`)
  - registry entries
  - prompt text
  - every effective instructions file, with its content hash and its position in the join order
  - plugin includes (plugins carry hooks and MCP).

  Only the identity item (name, description, owner, status, `when_to_use`, `avoid_when`, `model`, `effort`) is not risky. With `[trust] on_change = "fail"` a changed or moved closure exits 4 even on a terminal.
- When trust is granted, ccshelf resolves a tag to a commit SHA and stores it in the lockfile. `run` uses the pinned commit (from the cache, without network, when it is already fetched). Only `ccshelf trust` and `ccshelf ls --refresh` notice a tag that later points elsewhere, and they show it as an untrusted update. Recommend tag-protection rulesets on the org data repo. Once a day, ccshelf prunes cache files older than the retention age. It never prunes the checkouts a lock pins.
- A source can track a **branch** only through the explicit `branch` key (D-55). The `ref` key still refuses branch names.
  - Trust stays per commit. ccshelf resolves the branch head to a commit SHA, and every new commit on the branch is an untrusted update (`TagMoved`, shown as "the branch ... now points to").
  - Each profile runs the commit that it trusted. If that checkout is not in the cache, ccshelf fetches it by that commit id, never by the head.
  - `run` uses the trusted commit with no network. At most once per `trust.branch_check_interval` (default 24h), it checks the branch head with one `git ls-remote`.
  - A moved head starts a question only in a terminal, and never with `--yes` or `on_change = "fail"`. Without a terminal, ccshelf keeps the trusted commit and prints one line that names `ccshelf trust`. A failed check never blocks the run.
  - A commit that another profile accepted is offered to a profile that still runs an older commit of the same branch source (D-58). ccshelf reads only the trust lockfile and the verified cached checkout for it: no `git ls-remote`, and the candidate is a commit that a lockfile record holds, never a head. It must be a strict descendant of the commit in use, proven offline, so a rollback or a force-pushed commit is never offered. The profile runs it only after its own trust, with the same rules as a moved head. A decline is remembered in the private cache for one interval.
  - `run --refresh`, `ccshelf trust` and `ccshelf ls --refresh` check the head now. Then `on_change = "fail"` exits 4, as for a moved tag.
  - Recommend branch protection with required reviews on the tracked branch. Whoever can push to it can change what the next review shows.
  - Adding a branch source, or switching a source to a branch, is a weakening change in `ccshelf config`.
- `search` and `recommend` may read the catalog of a configured git source before anything from it is trusted. They prefer a trusted commit. Otherwise they prepare the source as `ls` does, print a note that nothing is trusted at that commit, and set `untrusted` in `--json`. A catalog read runs nothing, records no trust and does not change what `run` accepts. Its text is untrusted and is sanitized for the terminal.
- Compile from the same in-memory bytes that were hashed (no re-read), to close the gap between accepting and running.
- Non-interactive and CI runs fail closed (exit 4). `--yes` never accepts trust (R6).
- The launcher never bypasses org policy.

**SR3: no shadowing, protected controls.** A project profile can never shadow a profile from another source (a collision is an error), and two org sources cannot define the same name. A personal profile may shadow an org profile of the same name because the user owns it (the listing marks it "shadows"). The org config (`ccshelf.toml`) declares `[protect] plugins` and `[protect] mcp` (audit, secret-scanning or required servers) that are never masked. A protected id that matches no plugin protects nothing. `ccshelf lint` therefore reports an id that is not in the marketplace it names (CAT063, error), and `ccshelf doctor` reports it too (DOC013, warning). For a marketplace that the org data repo does not hold, they cannot check the id. `lint` then gives an info finding, which `--strict` accepts, and `doctor` lists the id as not checked. ccshelf reads the org config from the pinned tree of a git source, so a git source without one gets a visible warning. The lists are part of the trust closure, so a change to them needs re-trust. If a source is unreachable, ccshelf continues to enforce its last-known lists from the lockfile and from the protection record (below) for every profile. A configuration change that drops a source and its lists is a weakening change: ccshelf names what is lost and needs a confirmation (see [cli.md](cli.md)). `ccshelf config source pin` fetches the new ref to compare the lists, and asks only when protection is lost or when it cannot compare. That fetch has the same checks as a run, records no trust, and does not change the commit that another run uses. The result is about the commit that the command names. If the tag moves later, the protection record applies. A broken org config stops the command. `inherit_user_settings = false` drops the user settings layer that normally enables plugins. With it, the generator writes protected and policy-locked plugins as enabled, never off. Shared profiles cannot set `inherit_user_settings = false`, because that drops the user's deny rules, hooks and MCP. Personal profiles can set it, with a warning that lists what is dropped. Only managed settings with `allowManagedHooksOnly`, `allowManagedPermissionRulesOnly` and `disableBypassPermissionsMode` are real enforcement. The docs must say so.

**The protection record (extends SR3, D-90).** While the user trusts no profile of a git source, each run reads the commit that the tag or branch names at that time. `protection.json`, next to `lock.json`, remembers for each git source what it protected when ccshelf last read it: the commit, the ref, and the names of the plugins and MCP servers.
- The key is the normalized repository address with the folder, without the ref. A pin that somebody edits by hand is therefore compared too. The address holds no user name or password of an `https` URL.
- When a source no longer lists a recorded name, the name stays protected for every profile. Each command that prepares the sources prints one warning. The warning names the source, both commits, the names and the command that accepts the change. A warning lists at most 20 names. The commands that accept the change show all of them. There is no question and no new exit code. The closure and its hash do not change, so a hash is the same on each machine.
- New names enter the record without a message. A name that another source protects now gives no warning, and it stays in the record.
- These actions accept a smaller list:
  - `ccshelf config source pin <n>` with the present or a new ref, after a confirmation or `--yes`.
  - Trust in a profile of the source, because the review shows each lost name.
  - The removal of the source, which also removes its entry.
- After another confirmed configuration change, the record gets the new lists only when ccshelf could read them exactly. Otherwise the old names stay.
- While the user trusts a profile of the source, the trusted commit decides. A newer commit that only a refresh reads does not change the record. A profile that runs an older trusted commit of a branch keeps the lists of that commit.
- The offline fallback to an older cached commit never changes the record. The recorded names stay protected.
- The file has mode 0600, a closed and versioned format, and limits for size and entries. ccshelf writes it atomically under a lock and does not follow a symlink. If ccshelf cannot read or write it, it prints a warning and the run continues. It never replaces a file that it cannot read.
- Limits:
  - The first read of a source has nothing to compare with.
  - An address or a folder that somebody edits by hand can be a new source, so nothing is compared. Spellings that differ only in the case of the host, a final `/` or `.git` are the same source. An `https` and an `ssh` address, or `Acme/org` and `acme/org`, are different sources.
  - When the configuration has one repository folder twice, both pins share one entry. The warning then names the first one.
  - ccshelf cannot record a source with more than 5000 plugins or 5000 MCP servers. It prints a warning, keeps the old entry and still records the other sources.
  - All configuration files of one user share the record. Two files with different pins of one repository can therefore warn again after an accept, each time that a run with the other file records the longer list. The removal of the source from one file removes the entry for all files. The next run with another file then has nothing to compare with.
  - The record does not cover `dir` and `plugin` sources.
  - A process of the same user can change the file.

**SR4: private, verified local artifacts.**
- Cache directory mode 0700 (owner-only ACL on Windows) and files 0600, created with exclusive-create and no-follow.
- Re-hash a content-addressed file before reuse.
- Refuse a cache directory owned by another user or reached through a symlink.
- Never write resolved secrets to disk or argv. Prefer `--append-system-prompt-file`, which keeps prompt text off the process list.
- Redact values (key names only) in `dry-run`, `show` and `doctor` output. People paste this output into issues.
- Treat the instructions directory as untrusted at every launch. Claude Code can edit a directory given with `--add-dir` {V}. Before each launch the launcher checks that `<cache>/instructions-<hash>` is a real directory that the user owns, holds exactly one regular file `CLAUDE.md` (no link) and that the file hashes to the name. Otherwise it rebuilds the directory atomically. The directory has mode 0500 and the file mode 0400 on Unix, and the check requires both. This stops accidental writes only, because a process of the same user can change the modes. The check runs at launch. It cannot stop an edit during a session, and the next launch repairs it. In `-p` mode without compaction, an edit during a session did not change what that session saw {V}. After compaction, Claude Code may read the file from disk again, so an edit could reach that session {U}. The next launch repairs the file ([stage 0 addendum](../research/instructions-stage0.md#addendum-settings-precedence-and-session-reads-2026-10-09)). See [launcher.md](launcher.md), step 4.
- Confine every path a profile names (prompt files, parents) to its source root, with no `..` and no symlinks.

**Output style (extends SR1 and SR2).**
- `session.output_style` writes the allowlisted key `outputStyle`. The value is a name that matches a closed pattern. It is part of the controls item of the closure, which is always risky, because a custom style can replace the coding instructions of the system prompt.
- The profile pins a name, not content. A style file with the same name in a project, in the user directory or in a plugin can shadow the built-in style {V for a project file}. See [profiles.md](profiles.md), "Output style".
- A project profile may set the key. A repository can already set `outputStyle` in its own `.claude/settings.json` and add style files, so the key gives it no new power.

**Instructions (extends SR2 and SR4).**
- A shared profile can send text into the context of the model through `[instructions]`, so the text is part of the trusted closure. A change to a file, the file list or the order needs trust again.
- An `@` import token in an instructions file is refused when the profile resolves. Claude Code would expand the token into the content of another file, for example a file outside the profile. The extractor of Claude Code 2.1.295 runs its pattern on each text token of a Markdown lexer and skips only code tokens {V} ([stage 0 note](../research/instructions-stage0.md#extractor-in-the-claude-code-2-1-295-binary-2026-10-09)). A check that copies the lexer is not safe: review found inputs that the lexer reads as text but a code-span or fence rule hides. The check therefore reads raw characters and has no code span or fence exemption, so the tokenization does not matter. It allows an `@` only after a letter or digit, or after an odd number of backslashes. The remaining assumption is that no Markdown construct starts a text token right after a letter or digit that precedes the `@` {R}. It refuses the character references of `@` and also a byte order mark, front matter and a lone carriage return (see [profiles.md](profiles.md), "Instructions"). The resolver checks each file and the joined text. The limitation: `@` in code needs a backslash.
- The generated `CLAUDE.md` starts with a fixed header, and the closure pins the header. The header keeps the first instruction file from becoming front matter.
- `inherit = false` drops the files of the ancestors of the profile only. A profile cannot drop the instructions of an unrelated parent.
- `CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD` is global. When it is set, Claude Code also loads CLAUDE.md files from directories that the user adds with their own `--add-dir` {V}. The launcher warns when the passthrough arguments contain `--add-dir`.
- The launcher writes the variable into the generated settings `env` as well as the process environment, so project settings cannot turn it off {V}. Only the launcher can write it: the profile env allowlist refuses `CLAUDE_CODE_` names, and the settings validator accepts the variable with the value `1` only. Managed settings beat the `--settings` file, and the launcher never bypasses policy (R3). It warns when managed settings turn the variable off. Other managed `env` entries are not read, and the policy reader keeps no env value. The detection is best effort: it does not see server-managed settings, and under `managedSourcesBehavior: "merge"` the reader lets a higher tier `env` map replace a lower tier map, while the real merge of Claude Code is {U}.
- The launcher prunes cache entries that were not used for 30 days, including instructions directories. A session that runs longer than that may lose the directory. A new launch rebuilds it.

**SR5: hardened CI and releases.** The reusable Action is pinned by **full commit SHA**, and the Action embeds the expected SHA-256 of the binary it downloads. Releases carry keyless signatures (cosign) and SLSA provenance on github.com, with offline-verifiable bundles for GHE Server mirrors. The project also has:
- An SBOM, `-trimpath` builds, `govulncheck` and Dependabot.
- Minimal dependencies (standard library plus one TOML library).
- Branch protection and two-maintainer release approval on the public repo.
- An OpenSSF Scorecard.

Org data repo workflows (the starter template applies these rules, see [catalog-and-org-repo.md](catalog-and-org-repo.md), "CI workflows"):
- Use `permissions: {}` at the top level and grant permissions per job (`contents: write` only for tagging, and `pages` and `id-token` only for the catalog).
- Keep secrets (for example an Analytics API key) in a protected environment deployable only from `main`. Do not send secrets to fork pull requests.
- Never interpolate `${{ }}` values from plugin names, versions, descriptions or sidecars into shell. Pass them through `env:` and validate them (for example against semver).
- Require code-owner review and at least two approvals through a ruleset, and dismiss stale reviews.
- Add `/.github/` to `CODEOWNERS`.
- Do not publish PR preview artifacts. They are built from untrusted content.

The catalog site renders sidecar and marketplace text with `textContent` and a strict CSP. It renders Markdown with raw HTML off and only `http` and `https` links. The publish step fails unless Pages visibility is private or internal.

**Updates (D-40).** The tool never contacts the network on its own. `ccshelf update` is explicit, and the automatic check (`[update] mode`) is off by default and opt-in. An update:
- Is downloaded over HTTPS without credentials.
- Must match the SHA-256 in `checksums.txt` of the same release.
- Must also pass `cosign verify-blob` against the release workflow's exact identity when cosign is installed (`--require-signature` or `[update] require_signature = true` makes cosign mandatory).
- Is extracted as the single expected entry into a private file next to the binary.
- Is run once with `version --json` before it replaces anything.
- Never replaces a binary a package manager owns.

The automatic `install` mode is limited to the same major version, stable releases and never a downgrade. See [update.md](update.md).

**Smaller items to track:**
- Trust fatigue (the review starts with a summary, but a long review can still tire the reader).
- `ccshelf init --git-url <url>` must only write source entries and never trust anything.
- An account must be a name, never a path.
- Employer approval before the repo goes public.
- Outside contributors' code running in corporate CI is why SHA pinning is mandatory.

## Policy spectrum and open source (R3, R4)
Decided 2026-10-06. The user's org **does enforce managed settings** (exact keys not yet known), and the tool must also work with no policy and with partial policy. It will be used inside the org and released as **open source**.

**R3: the launcher is capability-driven, not tier-driven.** Instead of hard-coding "strict" and "loose" modes, it probes each capability and degrades per feature:

| Capability | Needed for | If blocked |
|---|---|---|
| `--settings` masking (`enabledPlugins`, `skillOverrides`, env) | plugin/skill filtering | Core feature. If even this fails, refuse and explain. |
| `disableClaudeAiConnectors` and `deniedMcpServers` in the generated settings (valid in any settings file) | hiding claude.ai connectors and MCP servers | Not sideload flags, so they work under `disableSideloadFlags`. `deniedMcpServers` needs full server names (for example `plugin:context7:context7`, `claude.ai Shopify`). Short names do not match. If policy rejects a key, warn that those servers stay active. |
| `--mcp-config` (optionally with `--strict-mcp-config`) | adding servers the profile defines | Skip adding them and warn. (`--strict-mcp-config` alone, without `--mcp-config`, also yields zero MCP servers.) |
| `--plugin-dir` / `CLAUDE_CODE_PLUGIN_DIRS` | session-only plugins (none are generated by default, per the standalone-skills decision) | Skip those plugins and suggest packaging them in the marketplace. |
| `--agents` | profile-defined subagents | Skip. |
| `--setting-sources` | dropping the user layer | Fall back to per-key masking (`inherit_user_settings = true` behavior). |
| Force-enabled plugins (managed `enabledPlugins: true`) | masking | Can't be masked. List them in `show`/`doctor` as "always on by policy". |

- Each profile feature maps to a required capability, and `[policy] on_blocked` (`warn` or `fail`) decides what happens.
- **Detection:** read managed-settings sources per OS as best-effort: files, and the Windows registry policy location documented for Claude Code. Also read the "required by your org" marker that `claude plugin list --json` reports for force-enabled plugins. Detecting a blocked flag by its exit code is **not feasible**. The launcher runs `claude` with inherited stdio and cannot read its error, exit 1 is ambiguous, and a `-p` probe costs roughly 22-28k tokens. Where a probe is unavoidable, cache the result per Claude Code version. The core path needs no sideload flags, so most of the matrix never has to be probed. `ccshelf doctor --policy` prints the capability matrix (available / blocked / unknown). "Unknown" is a valid state, since server-managed settings can't be read reliably.
- **MCP servers and marketplaces of a profile.** `run` and `doctor --policy` use one evaluation (`internal/policy/match.go`), so they agree. Each server that the profile adds and each marketplace of its plugins is blocked, allowed or unknown. A blocked one is named in the warning, and `on_blocked = "fail"` stops the launch with exit code 3. `doctor` reports it as POL005 (server) or POL006 (marketplace). An unknown one is always a warning only (POL007 in `doctor`). The rules, read in the official docs on 2026-12-24:
  - The deny list wins: a server that matches `deniedMcpServers` "stays blocked even if it's on the allowlist" {V}.
  - `serverName` is an "exact match only; wildcards are not expanded". `serverCommand` compares "every argument, in order". `serverUrl` accepts `*`, and a host without `*` and without a port matches the default port only {V}.
  - In `allowedMcpServers`, a `serverName` match counts for a remote server "only when the allowlist contains no `serverUrl` entries". The same holds for a stdio server and `serverCommand` {V}.
  - An `allowedMcpServers` entry whose `serverName` has characters other than letters, digits, `-` and `_` is not a documented form, so a match of it is unknown {U}.
  - "Allowlist entries from every settings scope combine" unless `allowManagedMcpServersOnly` is on {V}. ccshelf does not read the other settings files. Thus a server that is missing from the managed allowlist is blocked with the lock and unknown without it.
  - `strictKnownMarketplaces` matches the source exactly, with `ref` and `path`. `blockedMarketplaces` is checked first and also matches other spellings of a github.com repository. `owner/*`, `hostPattern` and `pathPattern` entries work in both {V}.
  - When a list blocks the marketplace of a protected plugin, `run` says that policy blocks the plugin. It does not say that the plugin stays enabled.
  - The lists also cover plugins that are already installed: "At session start: Claude Code checks installed marketplace plugins again" and a list can stop one from loading {V}. We did not test this with the real `claude`.
  - ccshelf gets the source of a marketplace from `claude plugin marketplace list --json`, and only when a managed list needs it. `doctor` does this only with `--installed` or in its setup check. Without that listing it uses managed `extraKnownMarketplaces`. A marketplace with no known source is unknown.
  - These stay unknown, because the docs or the visible data do not decide them {U}: a `${VAR}` reference that differs from the text of the other side, a `serverUrl` pattern without a scheme, a regular expression that Go cannot compile, a blocklist entry that names another spelling on a host other than github.com, an entry with a `path`, and a source type that ccshelf does not know.
  - Not covered: MCP servers that plugins bring, and `deniedMcpServers` in the user's own settings.
- **Never bypass policy.** This holds in every mode, including open-source use.
- **Cases to test:** no policy, permissive policy (e.g. only `strictKnownMarketplaces`), sideload blocked, force-enabled plugins, and both. Each needs a fixture (a fake managed-settings file plus the fake `claude` that mimics the exit-1 behavior).
