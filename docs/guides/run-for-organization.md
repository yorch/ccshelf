# Run ccshelf for your organization

This page is for the platform team that publishes profiles and a plugin catalog. You create one private git repository, the **org data repo**. It holds the profiles, the MCP server definitions and the catalog data. It can also be your Claude Code marketplace.

The examples use the fictional organization `acme`. Members read [Join an organization](join-organization.md).

## 1. Create the repository

Look first, then write:

```sh
ccshelf catalog init ./acme-claude --marketplace-name acme --org "Acme Corp" --platform-owners @acme/platform --dry-run
ccshelf catalog init ./acme-claude --marketplace-name acme --org "Acme Corp" --platform-owners @acme/platform --git-init --yes
```

The command never changes an existing file without `--force`, so you can also run it in a marketplace repository that you have already. For a repository without a marketplace, use `--profiles-only` and leave out `--marketplace-name`. That repository has no catalog, no bundles and no `release` workflow. The [example repository](../../examples/org-data-repo/README.md) shows a complete result.

Keep the repository **private or internal**. It names your tools and your people.

## 2. Pin ccshelf in the workflows

The generated workflows use the ccshelf Action. Pin it to a full commit SHA and a version. Both values are in [action/README.md](../../action/README.md#which-commit-to-pin), which also says why the commit of the release itself is the wrong one.

```sh
cd acme-claude
ccshelf catalog init . --ccshelf-ref 12df7ce4d4a5dde7d4a51c7a766edadac3ccf1af --ccshelf-version v0.11.2 --yes
```

Run the same command with new values to upgrade later. It updates each workflow that you did not edit and keeps a `.bak` copy. For a workflow that you edited, it prints the lines to change.

## 3. Add profiles and MCP servers

- A profile is a file `profiles/<name>.toml`. The [manifest format](../design/profiles.md) lists the fields.
- The definition of an MCP server is in `mcp/registry.toml`, a file that you create. A profile only names it.
- `ccshelf.toml` holds the settings of the repository, including the protected plugins.

After each change, run:

```sh
ccshelf compile
ccshelf lint
```

`compile` writes a profile bundle for each profile. For a new bundle, `lint` reports `CAT050` and prints the entry to paste into `marketplace.json`.

To try a profile before you publish it, add your checkout as a local source: `ccshelf config source add --dir "$PWD/profiles"`. If you have no ccshelf configuration yet, run `ccshelf init --dir "$PWD/profiles"` instead.

## 4. Protect what must stay on

```toml
# ccshelf.toml
[protect]
plugins = ["audit-logger@acme"]
```

No profile can turn off a protected plugin, and this includes the personal profiles of your members. A wrong name is a lint error (`CAT063`).

This is a guard against mistakes, **not enforcement**. A member can remove your source or start `claude` directly. To enforce a plugin, use the managed settings of Claude Code. [For security reviewers](security-review.md#what-your-organization-controls) compares the two.

## 5. Protect the repository

- [ ] Require a pull request, code-owner review and the `validate` workflow on the default branch.
- [ ] Give `profiles/`, `prompts/`, `mcp/` and `ccshelf.toml` an owner in `CODEOWNERS`. These files decide what runs on the machines of your members.
- [ ] Block updates and deletion of the tags `v*`. Members pin them, and a tag must not move.
- [ ] Do not restrict tag creation in the same rule, because the `release` workflow creates the tags with its own token.

## 6. Publish the catalog

The `catalog` workflow builds a static site on each push and publishes it to GitHub Pages. It refuses to publish when Pages is public or when it cannot read the visibility.

1. Open Settings, then Pages, and set the source to GitHub Actions.
2. Set the visibility to private or internal. If your plan does not have this, use an internal static host instead. The comment at the top of the workflow says which steps to replace.
3. Preview the site on your machine:

```sh
ccshelf catalog build --out dist/catalog
```

Members do not need the site for `ccshelf search` and `ccshelf recommend`. Both read the repository.

## 7. GitHub Enterprise Server checklist

We have not tested this list on a real GHE Server {U}. Tell us what differs.

- [ ] **Runner:** set the repository variable `RUNNER_LABEL` to the label of your runners. The default is `ubuntu-latest`. The runner needs `curl`, `jq` and `gh`.
- [ ] **Actions:** mirror the ccshelf Action and the `actions/*` actions that the workflows name, with `actions-sync` or GitHub Connect. Keep the commit SHAs.
- [ ] **Preview artifact:** set the variable `UPLOAD_PREVIEW` to `false` on versions before 3.13, which do not have the needed artifact service.
- [ ] **Binary download:** if runners cannot reach `github.com`, mirror the release files under `<base-url>/v<version>/` and add the `base-url` input to the ccshelf steps. After that edit, `catalog init` no longer updates the workflow for you.
- [ ] **Updates for members:** members can set `base_url` under `[update]` in their configuration to your mirror.
- [ ] **Git access:** members need SSH keys or a credential helper for your server.

[action/README.md](../../action/README.md) has the details of the inputs and of offline use.

## 8. Release a new version

The `release` workflow creates a tag such as `v2026.11.0` from the default branch. It runs once per month, and you can start it by hand in the Actions tab.

Members pin a version, so a release changes nothing for them until they move the pin. **ccshelf does not announce new tags.** Tell them yourself.

If you want members to see each change without a message, let them follow a branch (`--branch main`). ccshelf then shows each new commit for review, at most once a day. The cost: each merged change asks each member again.

## 9. Tell your members

A first message that you can copy (a mockup, change the names):

```text
We publish shared Claude Code profiles with ccshelf.
1. Install ccshelf (link to the install page).
2. ccshelf init --git-url git@ghe.example.com:acme/claude-marketplace.git --ref v2026.10.1
3. In Claude Code: /plugin marketplace add git@ghe.example.com:acme/claude-marketplace.git
4. ccshelf ls, then ccshelf trust <profile>. Read the review and type yes.
5. ccshelf run --install-missing <profile>
Questions about a profile go to its owner (ccshelf show <profile>).
```

For a new version:

```text
Version v2026.11.0 of our profiles is ready. Changes: figma server 1.1.0, new sre prompt.
  ccshelf config source pin 1 --ref v2026.11.0
  ccshelf trust <profile>
The review shows exactly these changes. If you see something else, do not accept, and tell us.
```

The last line is important. The review protects people only when they know what to expect.

## 10. Keep it healthy

- `ccshelf doctor` in the repository finds stale reviews, missing owners and overlaps.
- `ccshelf doctor` on the machine of a member checks the setup of that machine, with the trust state, missing plugins and managed policy. It changes nothing and uses no network.
- ccshelf has no telemetry, so it cannot tell you who uses which profile.

## Related pages

- [Catalog and org repo](../design/catalog-and-org-repo.md): the structure of the repository and why.
- [Use ccshelf in scripts and CI](scripting.md)
