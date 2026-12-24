# Acme Claude Code profiles

This is the **org data repo** of Acme: the profiles developers start Claude Code with, and the CI that checks them. It has no plugin marketplace and no plugin catalog (`[catalog] enabled = false` in `ccshelf.toml`). You manage it with [ccshelf](https://github.com/yorch/ccshelf). `ccshelf catalog init --profiles-only` generated it.

## Layout

```
profiles/<name>.toml               profile manifests (a set of plugins, skills and MCP servers per role)
mcp/registry.toml                  MCP servers that profiles may name (optional)
prompts/<name>.md                  system prompt files that profiles may use (optional)
ccshelf.toml                       org configuration: lint rules, protected plugins and MCP servers
.github/CODEOWNERS                 who reviews what
.github/workflows/validate.yml     runs ccshelf lint on pull requests
```

## Set up (once)

- [x] **ccshelf is pinned** in the workflow. To upgrade, run `ccshelf catalog init . --ccshelf-ref <sha> --ccshelf-version <tag>`. It changes only a workflow that you did not edit since a ccshelf release wrote it. For any other workflow it prints the lines to edit: change the commit SHA, its trailing comment and `version:` together. Use the commit titled `chore: pin checksums for <tag>` on `main`, not the release commit: only that commit holds the checksums that pin the binary. The [history of `action/pins.txt`](https://github.com/yorch/ccshelf/commits/main/action/pins.txt) lists these commits (if it has none for a tag, choose another version), and [Which commit to pin](https://github.com/yorch/ccshelf/blob/main/action/README.md#which-commit-to-pin) explains why. Optionally, set the repository variable `CCSHELF_SHA256_LINUX_AMD64` to the archive hash from the release's `checksums.txt`.
- [ ] **Protect the repository.** Require code-owner review on the default branch (`main`). The platform team owns `.github/`, so nobody else can change the workflow or CODEOWNERS.
- [ ] **Decide who the platform owners are.** `@acme/platform` own everything that decides what runs on developer machines: profiles, the MCP registry, prompts, the workflow and this configuration.
- [ ] **Choose which plugins and MCP servers nobody may mask.** List them under `[protect]` in `ccshelf.toml`.

## Add a profile

1. Create `profiles/<name>.toml` (`name` must equal the file name without `.toml`). `profiles/example.toml.sample`, when it was generated, shows the format. ccshelf has no built-in profiles: the roles are your choice.
2. Run `ccshelf lint` to check it.
3. Open a pull request. CI runs `ccshelf lint`.
4. Developers add this repository as a profile source (`ccshelf init`, or `ccshelf config source add`) and start Claude Code with `ccshelf run <name>`.

## Everyday commands

```
ccshelf lint                          check the profiles, the MCP registry and ownership
```

`ccshelf compile` and `ccshelf catalog build` need a plugin marketplace and refuse to run here. To publish a plugin catalog later, remove `enabled = false` from `[catalog]` and run `ccshelf catalog init` again without `--profiles-only`.

## GitHub Enterprise Server

The workflow uses no host name. On GitHub Enterprise Server the administrator must allow or mirror the actions it uses.

Documentation: <https://github.com/yorch/ccshelf>.
