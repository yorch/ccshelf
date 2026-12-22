# Architecture

Code layout of the tool repo, design principles and the Go stack. For the org data repo see [catalog-and-org-repo.md](catalog-and-org-repo.md).

## Code layout and principles
One Go module builds one binary. The `main` package is `cmd/ccshelf`, and all logic is in packages under `internal/`. The module has no public API. The packages, by part:

- **Command line:** `cli` (command tree and help), with `cli/clicore`, `cli/launcher`, `cli/orgcmd` and `cli/updatecmd`. `ui` handles prompts, output and exit codes.
- **Launcher:** `profile`, `settings`, `envpolicy`, `cache`, `trust`, `policy`, `claude`, `config`, `account` and `shellinit`.
- **Catalog and org data repo:** `catalog`, `marketplace`, `orgconfig`, `bundles`, `doctor`, `recommend`, `analytics` and `scaffold`.
- **Other:** `update`, `filelock` (the lock between ccshelf processes, used by `config` and `update`), `version`, and the test-only `e2e` and `testutil`.

Git plus CI is the registry. There is no server or database. `internal/update` (with `internal/cli/updatecmd`) implements the verified self-update. See [update.md](update.md).

### Design principles
1. **Never write shared state** (`~/.claude/settings.json`, `~/.claude.json`, plugin cache). The launcher writes only its own generated files (content-addressed, in its own cache dir, see [platform.md](platform.md)) and starts `claude`. The one exception is the opt-in `run --install-missing` flag (D-65). After you confirm, or with `--yes`, the launcher runs `claude plugin install --scope user`, and Claude Code changes its settings and plugin cache. This is what makes concurrent terminals safe and what mcpick-style tools probably lack {U}.
2. **Respect org policy.** Detect `disableSideloadFlags`, managed `enabledPlugins`, `strictKnownMarketplaces`. Report "blocked by policy". Never work around them.
3. **Prefer `--settings` (`enabledPlugins` masking + `skillOverrides`) over sideload flags**, since policy can disable `--plugin-dir`, `--agents` and `--mcp-config`. Use sideload flags only when policy allows.
4. **Everything cheap to delete.** Anthropic is shipping into this space. The manifest and catalog conventions are the durable parts. The launcher should be thin enough to delete if native profiles (#91770) ship.
5. **Catalog is derived**, never a second source of truth: `marketplace.json` + per-plugin sidecar files + git data.
6. **Lead the pitch with routing quality and clutter**, not token cost.

## Go stack
- One `ccshelf` binary with subcommands (project and command name `ccshelf`, see [project.md](project.md)). The command tree uses `cobra` (with `pflag`). `golang.org/x/term` and `golang.org/x/sys` handle the terminal and the platform calls. The rest is the standard library.
- TOML: `github.com/pelletier/go-toml/v2`.
- The JSON Schemas in `schema/` are for editors. ccshelf validates files with its own Go code, and tests compare the two.
- Git access for `git` sources: shell out to the user's `git` (inherits credential helper/SSH config, important for GHE) rather than embedding a git library.
- Catalog frontend: generated static HTML. Data in `catalog.json`.
- Release: `goreleaser`. CI runs the tests on macOS, Linux and Windows runners (see [platform.md](platform.md)).
- Tests: golden files for generated settings, a fake `claude` binary (`internal/testutil/fakeclaude`), opt-in real-`claude` integration test.
- [CONTRIBUTING.md](../../CONTRIBUTING.md) lists the dependencies and the rules for them.

## Repo layout
Tool repo (this one): `cmd/ internal/ schema/ action/ scripts/ site/ examples/ docs/`.
Org data repo: see [catalog-and-org-repo.md](catalog-and-org-repo.md), "Layout".
