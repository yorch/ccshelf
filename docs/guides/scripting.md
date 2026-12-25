# Use ccshelf in scripts and CI

This page is for people who call ccshelf from a script, a setup tool or a CI job. It covers exit codes, JSON output, trust without a question, environment variables and scripts that run twice.

Every command works with flags alone. ccshelf asks a question only when it runs in a terminal. In a script, a missing value is an error, not a prompt. To be sure, add `--no-interactive`. `--json` and a non-empty `CI` variable also turn off questions (even `CI=false`).

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success |
| 1 | Failure, or findings from `lint`, `doctor` or `compile --check` |
| 2 | Usage error: a wrong flag, a missing value, or a confirmation that needs `--yes` |
| 3 | Managed policy blocks something, and the profile has `on_blocked = "fail"`. `doctor` gives this code for each policy block that it finds |
| 4 | The profile needs trust |
| 130 | Interrupted |

**`ccshelf run` returns the exit code of `claude`** after `claude` starts. Thus a code 4 from `run` can come from ccshelf or from `claude`. To tell them apart, check first:

```sh
ccshelf dry-run frontend >/dev/null || exit $?
ccshelf run frontend -p "summarize the open TODO comments"
```

`dry-run` makes the same checks as `run` and prints the command, but does not start `claude`. If it fails, ccshelf is the reason.

## stdout and stderr

- **stdout** holds the result: a table, a path or a JSON document.
- **stderr** holds everything else: `ok:`, `warn:`, `note:`, `error:` and `hint:` lines.

`run` leaves both streams to `claude`. ccshelf writes its own warnings to stderr before `claude` starts. Do not parse the tables. Their layout can change. Use `--json`.

## JSON output

`--json` works before or after the command name. Each result is one document on stdout:

```json
{
  "version": 1,
  "kind": "config-path",
  "data": {
    "path": "/home/ana/.config/ccshelf/config.toml",
    "exists": true
  }
}
```

`kind` names the shape of `data`. Within one `version`, new fields can appear, so ignore the fields that you do not know.

| Group | Commands with a JSON result |
|---|---|
| Read | `ls`, `show`, `diff`, `dry-run`, `search`, `recommend`, `version`, `account ls`, `config show`, `config path`, `config source ls` |
| Check | `lint`, `doctor`, `compile --check` |
| Write | `config set`, `config unset`, `config source add`, `pin` and `rm`, `account add`, `account rm`, `update`, `compile`, `catalog init`, `catalog build` |
| Write, after v0.11.2 | `init`, `new`, `trust`, `trust --revoke`, `trust --project`, `edit --path`, `config edit --path` |

In v0.11.2 and earlier, the last group prints text on stdout, also with `--json`. `shell-init` and `completion` always print shell code. `run` has no JSON result of its own.

An error is one JSON document too, but on **stderr**, and stdout stays empty:

```json
{
  "version": 1,
  "kind": "error",
  "data": {
    "message": "profile not found: \"nope\"",
    "hint": "ccshelf ls lists the available profiles",
    "code": 2
  }
}
```

After v0.11.2, the error document also holds the warnings of the command, in `warnings` and `notices`. In v0.11.2 and earlier, those are plain lines before the document. After a success, warnings are plain lines on stderr in every version. So keep the streams apart. Never use `2>&1` with a JSON parser.

`lint`, `doctor` and `compile --check` print their JSON result on stdout also when they find something and exit 1.

## Trust without a question

`--yes` never accepts trust. A script must name the exact content that it accepts, by its hash.

**A person reviews, the script accepts.** The person runs `ccshelf show frontend --json`, or reads the review, and puts the hash in the script:

```sh
ccshelf trust frontend --accept d1dbf8d4ef2aec7f7b2ec90e6c56016e4dfecc402735a2bc45be12eada6b50c0
```

The command accepts the hash with or without the prefix `sha256:`. If the content is different, it exits 4 and accepts nothing. If the hash is already trusted, it exits 0. The hash covers the resolved profile and the source commit, so it is the same on each machine with the same source URL, pin and protected plugins. It changes with each new pin.

**Read the state first.**

```sh
state="$(ccshelf show frontend --json | jq -r '.data.trust')"
hash="$(ccshelf show frontend --json | jq -r '.data.closure_hash')"
echo "$state $hash"
```

`trust` is `trusted` when the profile can run, and for example `new` or `changed` when it needs a review. The list `.data.closure` has the items, and `risky` marks those that can run code or steer the model.

Do not pass the hash from `show` directly to `trust --accept`. Such a script accepts everything, and the trust check then protects nobody.

A personal profile that extends no shared profile needs no trust.

## What --yes means

`--yes` confirms a write or an install that a terminal would ask about:

- a configuration change that weakens security, such as the removal of a source that protects plugins.
- `run --install-missing`, which installs plugins.
- `update`, and the files that `catalog init` writes.

Without it, such a command stops with an error and writes nothing. It never confirms trust, and it does not replace a missing value.

## A setup script that can run twice

`init`, `new` and `config source add` refuse to replace something that exists, so a second run fails. With `--if-missing` (after v0.11.2), a request that already holds is a success. `account add` with the same name succeeds again.

```sh
#!/bin/sh
set -eu
ccshelf init --git-url git@ghe.example.com:acme/claude-marketplace.git --ref v2026.10.1 --if-missing
ccshelf ls --refresh >/dev/null
ccshelf account add work
ccshelf new sre-night --plugin sre-kit@acme --if-missing
```

`ccshelf ls --refresh` downloads the source, so that later commands know its protected plugins. After v0.11.2, it exits 1 when it cannot refresh or read a source, and `set -e` then stops the script. Thus the script needs the network on each run. Do not use `ccshelf ls` without `--refresh` for this step, because it exits 0 in that case.

### When a source cannot be reached

A source that cannot be reached does not stop the other commands. `ls`, `show`, `dry-run` and `run` use the copy in the cache. After v0.12.0, what the source protected when ccshelf last read it also stays protected. If the source was never downloaded, they still work with your other profiles and exit 0, but **without the protection of that source**. A `warn:` line on stderr says so. A profile can then turn off a plugin that the source protects.

To read the state without a network, use `ccshelf config source ls --json` (after v0.11.2). The `state` of each source is `ok`, `not-cached`, `unavailable`, or `unknown` for a plugin source.

`--if-missing` never changes something that differs. If the machine has another pin or another profile with that name, the command fails and names the difference. So a real problem stays visible.

## Move a pin in a script

```sh
ccshelf config source pin 1 --ref v2026.11.0
```

The command downloads the new version and compares the protected plugins. It needs `--yes` only when protection is lost, or when it cannot compare. A version that does not exist is an error, also with `--yes`. Use `--offline` on a machine without a network. In v0.11.2 and earlier, the command does not download, so a source with protected plugins always needs `--yes`.

**A script that repeats the same pin can fail.** After v0.12.0, `config source pin` also compares when the source already has that ref. If somebody moved the tag to a version that protects less, the command exits 2 without `--yes`, and the message names the plugins and MCP servers. The old protection stays until a person accepts the change. Do not add `--yes` to such a script only to make it pass, because it then accepts each later loss too.

`trust --accept` with the correct hash also accepts the smaller list of that source. The hash does not cover what this machine protected before. The review on stdout has a line `Less protection:` for each lost name, or shows it as a change, so keep that output in the log.

## Environment variables

| Variable | Effect |
|---|---|
| `CLAUDE_CONFIG_DIR` | The Claude Code directory to use. See the order below |
| `CCSHELF_CLAUDE` | Path of the `claude` program. `--claude` and `claude.path` in the configuration win over it |
| `CCSHELF_NO_UPDATE_CHECK` | Turns off the automatic update check |
| `CCSHELF_ANALYTICS_KEY` | Admin key for `doctor --usage-api` only |
| `XDG_CONFIG_HOME`, `XDG_CACHE_HOME` | Parent of the ccshelf directories on macOS and Linux (absolute paths only). Windows uses `APPDATA` and `LOCALAPPDATA` |
| `CI` | Any non-empty value turns off questions and the automatic update check |
| `NO_COLOR` | Turns off color |
| `VISUAL`, `EDITOR` | The editor for `edit` and `config edit` |
| `GIT_SSH_COMMAND` | Passed to `git`. ccshelf removes most other `GIT_*` variables |

ccshelf sets `CCSHELF_PROFILE` to the profile name in the session, so hooks and status lines can read it.

**Which account wins**, from first to last:

1. The flag `--account <name>`. The name `claude-default` selects the default directory of Claude Code (after v0.11.2).
2. `CLAUDE_CONFIG_DIR` in the environment.
3. `account` in the profile.
4. `default_account` in the configuration.
5. The default directory of Claude Code, `~/.claude`.

When 1 replaces 2, ccshelf prints a warning.

## Run many at the same time

You can start many `ccshelf run` commands in parallel. They share no temporary file: the name of each generated file is a hash of its content. Commands that change `config.toml` wait for each other for up to 15 seconds.

For fully separate jobs, give each job its own `XDG_CONFIG_HOME` and `XDG_CACHE_HOME`, or its own `HOME`.

## In a CI job

- Install a pinned version: `install.sh --version v0.11.2`. Add `--require-signature` if `cosign` is there.
- To check an org data repo, use the [GitHub Action](../../action/README.md). It runs `lint`, `compile --check` and `catalog build`.
- `run` needs `claude`, a login for it and the plugins on the runner. Use `ccshelf run --install-missing --yes <profile>` only for a profile that you trust, because plugins run code.
- Do not turn off trust to make a job pass. Commit the accepted hash next to the pin, and review both in one pull request.

## Related pages

- [Command reference](../reference/cli.md): every flag.
- [CLI design](../design/cli.md): the full contract of the output.
- [For security reviewers](security-review.md)
