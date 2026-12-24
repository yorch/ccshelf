# Run ccshelf for your organization

This page is for the platform team that publishes profiles and a plugin catalog. You create one private git repository, the **org data repo**. It holds the profiles, the MCP server definitions and the catalog data. It can also be your Claude Code marketplace. Steps 1 to 6 take you from an empty folder to a published catalog.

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

## 3. Add plugins, profiles and MCP servers

Work in the folder of the repository. `ccshelf.toml` holds its settings, including the protected plugins.

### Add a plugin

The catalog lists the plugins of your marketplace, so it is empty until you add one. A plugin needs four things.

**1. The plugin itself**, in `plugins/<name>/`. This is a small one with one skill:

```json
{
  "name": "sre-kit",
  "description": "Runbooks and skills for incident response.",
  "author": { "name": "Acme SRE" }
}
```

Save that as `plugins/sre-kit/.claude-plugin/plugin.json`, and the skill as `plugins/sre-kit/skills/incident-response/SKILL.md`:

```text
---
name: incident-response
description: Steps to find the cause of an incident. Use it when a service is down.
---

Read the runbook of the service first. Then collect the logs.
```

**2. An entry** in the `plugins` list of `.claude-plugin/marketplace.json`, with a description of at least 30 characters:

```json
{
  "name": "sre-kit",
  "source": "./plugins/sre-kit",
  "description": "Runbooks and skills for incident response at Acme."
}
```

**3. A sidecar**, `catalog/plugins/sre-kit.toml`. It holds the data of the catalog. `owner` and `status` are required:

```toml
owner = "@acme/sre"
status = "active"
when_to_use = ["incident response", "postmortems"]
avoid_when = ["routine deploy checks"]
review_by = "2027-05-15"
```

**4. An owner** in `.github/CODEOWNERS`. Put the line above the rules of the platform team, because the last line that matches wins:

```text
/plugins/sre-kit/                  @acme/sre
```

### Add an MCP server

An MCP server is defined in `mcp/registry.toml`, a file that you create. A profile only names it.

```toml
[servers.pagerduty-ro]
type = "http"
url = "https://pagerduty-mcp.acme.example/v1"
```

[Getting started, step 7](../getting-started.md#7-use-your-own-mcp-servers-in-a-personal-profile) shows a server that starts a command, environment variables and the table for Windows.

### Add a profile

A profile is a file `profiles/<name>.toml`. The [manifest format](../design/profiles.md) lists the fields. This is `profiles/sre.toml`:

```toml
name = "sre"
description = "Incident response for the Acme services"
owner = "@acme/sre"

[plugins]
include = ["sre-kit@acme"]

[mcp]
servers = ["pagerduty-ro"]
```

### Check your changes

After each change, run:

```sh
ccshelf compile
ccshelf lint
```

`compile` writes a profile bundle for each profile. For a new bundle, `lint` reports `CAT050` and prints the entry to paste into the `plugins` list of `marketplace.json`. Then run `ccshelf lint` again until it finds nothing.

### Try it before you publish

Add your checkout as a local source. On a machine without a ccshelf configuration, use `init`:

```sh
ccshelf init --dir "$PWD/profiles"
```

If you have a configuration already, use this command instead:

```sh
ccshelf config source add --dir "$PWD/profiles"
```

Then review and check the profile:

```sh
ccshelf trust sre
ccshelf dry-run sre
```

## 4. Protect what must stay on

`ccshelf.toml` has a `[protect]` table already, with its lines commented out. Uncomment `plugins` under `[protect]` and fill in your plugins. Do not add a second `[protect]` line, because the file is then not valid. The line looks like this:

```toml
plugins = ["audit-logger@acme"]
```

Name only plugins that are in your marketplace.

No profile can turn off a protected plugin, and this includes the personal profiles of your members. A wrong name is a lint error (`CAT063`).

This is a guard against mistakes, **not enforcement**. A member can remove your source or start `claude` directly. To enforce a plugin, use the managed settings of Claude Code. [For security reviewers](security-review.md#what-your-organization-controls) compares the two.

## 5. Push and protect the repository

Commit your files. ccshelf never commits or pushes for you:

```sh
git add .
git commit -m "feat: add the first plugin and profile"
```

Create an empty **private or internal** repository on your git host, without a README. Then push to it:

```sh
git remote add origin git@ghe.example.com:acme/claude-marketplace.git
git push -u origin HEAD
```

The first run of the `catalog` workflow fails until you set up Pages in step 6. After the push, protect the repository:

- [ ] Require a pull request, code-owner review and the `validate` workflow on the default branch.
- [ ] Give `profiles/`, `prompts/`, `mcp/` and `ccshelf.toml` an owner in `CODEOWNERS`. These files decide what runs on the machines of your members.
- [ ] Block updates and deletion of the tags `v*`. Members pin them, and a tag must not move.
- [ ] Do not restrict tag creation in the same rule, because the `release` workflow creates the tags with its own token.

## 6. Publish the catalog

The `catalog` workflow builds a static site on each push and publishes it to GitHub Pages. It refuses to publish when Pages is public or when it cannot read the visibility.

1. Open Settings, then Pages, and set the source to GitHub Actions.
2. Set the visibility to private or internal. If your plan does not have this, use an internal static host instead. The comment at the top of the workflow says which steps to replace.
3. In the Actions tab, run the failed `catalog` workflow again. The next push to the default branch also starts it.

To see the site before you push, build it on your machine and open `dist/catalog/index.html`:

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

The `release` workflow creates a tag such as `v2026.11.0` from the default branch. It runs once per month, and you can start it by hand in the Actions tab. Start it by hand once, so that your members have a first version to pin.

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
