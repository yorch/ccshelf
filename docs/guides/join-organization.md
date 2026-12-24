# Join an organization

A colleague sent you a git URL and told you to use ccshelf. This page takes you from that URL to a running profile, and explains the trust question that you answer on the way.

The examples use the fictional organization `acme`. Use the URL and the tag that your colleague gave you.

You need three things:

- `claude` (Claude Code) on this machine, with a login.
- `ccshelf`. [Getting started, step 1](../getting-started.md#1-install-ccshelf) has the install command.
- Read access to the repository with your own `git`. If `git ls-remote <url>` works without a question, ccshelf works too. ccshelf uses your SSH keys and credential helpers, and it never asks for a password itself.

## 1. Add the organization

```sh
ccshelf init --git-url git@ghe.example.com:acme/claude-marketplace.git --ref v2026.10.1
```

`--ref` pins a tag or a full commit. If your organization tells you to follow a branch, use `--branch main` instead. If you have a ccshelf configuration already, `init` stops and prints the `ccshelf config source add` command that adds the source to it.

This command writes your configuration file. It downloads nothing and trusts nothing.

## 2. Find a profile

```sh
ccshelf ls
ccshelf search accessibility
ccshelf recommend
```

- `ls` lists the profiles. A profile such as `base` is only a parent for others, and its description says so.
- `search` finds plugins in the catalog of the organization.
- `recommend` looks at file names and a few manifest files in the current directory and suggests plugins and profiles.

The first of these commands downloads the repository into the ccshelf cache. `search` and `recommend` print a note that you trust nothing yet. They only read the catalog. They need an organization that keeps its plugin catalog in the same repository.

## 3. Review and trust the profile

```sh
ccshelf trust frontend
```

A profile can start programs on your machine and can give instructions to the model. Thus ccshelf shows what the profile does and asks you once. This is the start of a real review of the example repository:

```text
Summary:
  Programs that run on this machine: 1
    figma: npx -y @acme-example/figma-mcp@1.0.0
  Plugins: 2
    design-kit@acme, docs-writer@acme
    A plugin can also run programs (hooks, MCP servers). This review does not
    list them.
  Texts for the model (shown below): 1
    system prompt file prompts/frontend.md (6 lines)
  Environment variables that the profile sets: 1 (FIGMA_TOKEN_REF)
```

How to read it:

1. **Programs** are the most important part. Each line is a command that runs with your user account. Check that you know the package and its source.
2. **Plugins** come from a marketplace. The review names them and does not look inside them. To see their hooks and MCP servers, open the plugin in `/plugin` before you install it.
3. **Texts for the model** follow in full, with `|` at the start of each line. Look for instructions that you would not give yourself.
4. **Environment variables** show names only.
5. **Settings of the session** say what the profile turns off, for example the claude.ai connectors.

Only the word `yes` accepts. Enter, `y` and Ctrl+C refuse, and nothing changes. If you do not understand a line, refuse and ask the owner of the profile. `ccshelf show frontend` prints the owner.

## 4. Run it

```sh
ccshelf run frontend
```

Everything after the profile name goes to `claude`:

```sh
ccshelf run frontend "fix the button"
```

Other terminals and plain `claude` keep your usual set of plugins.

## 5. Install missing plugins

A profile selects plugins. It does not install them. When a plugin is missing, `run` prints a warning with the next command. There are two cases.

**The marketplace is not added.** Add it once inside Claude Code. The warning prints the exact address when the repository of your organization is also its marketplace:

```text
/plugin marketplace add git@ghe.example.com:acme/claude-marketplace.git
```

**Only the plugin is missing.** Let ccshelf ask Claude Code to install it:

```sh
ccshelf run --install-missing frontend
```

ccshelf prints each install command and asks before it runs them. This changes your Claude Code settings, because Claude Code does the install. [Getting started, step 5](../getting-started.md#5-if-a-plugin-is-not-installed) has the details.

If you see that a plugin "is protected and stays enabled", your organization decided that no profile can turn it off. You do not need to do anything.

## 6. Get updates

**With a tag** (`--ref`), nothing changes until you move the pin. ccshelf does not announce a new tag, so your organization has to tell you. Then run:

```sh
ccshelf config source pin 1 --ref v2026.11.0
ccshelf trust frontend
```

`1` is the number of the source in `ccshelf config source ls`. ccshelf downloads the new version and checks it. If the version does not exist, nothing changes. If the new version protects fewer plugins, ccshelf names them and asks you to confirm.

**If the host cannot be reached**, ccshelf cannot make this check. It then asks you to confirm, or stops and asks for `--yes`. The best answer is no: nothing changes and the version that you trust still runs. Check your network or VPN, and run the command again later.

- `--yes` accepts the change without the check. You then do not see a mistyped version or a lost protection.
- `--offline` does not try the network at all. It is for a machine that never reaches the host.

**With a branch** (`--branch`), `run` looks for a new commit at most once a day. In a terminal it shows what changed and asks. If you say no, your session starts with the version that you trusted before.

## 7. When ccshelf asks for trust again

Trust covers the exact content that you reviewed. Any change in it asks again. Common reasons are:

- You moved the pin, or the branch has a new commit.
- You made a personal profile that extends a shared one. It needs its own review, which shows only what is new.
- Your organization changed the list of protected plugins.

The review then shows only the difference, with old and new values:

```text
  Programs that run on this machine: 1 changed
    figma (changed)
      was: npx -y @acme-example/figma-mcp@1.0.0
      now: npx -y @acme-example/figma-mcp@1.1.0
```

If a tag shows other content and nobody announced a new version, do not accept. A tag must not move. Ask your platform team. The commit that you trusted before still runs while the pin stays the same.

## Make your own variant

Extend the profile of your organization. Do not copy it:

```sh
ccshelf new my-frontend --from frontend --plugin seo-tools@acme
ccshelf trust my-frontend
```

## Common problems

| What you see | What to do |
|---|---|
| You do not know what is wrong | Run `ccshelf doctor` outside the org data repo. It checks your setup, changes nothing and prints the next command for each problem |
| `needs trust` and exit code 4 | Run `ccshelf trust <profile>` in a terminal |
| `profile not found` | Run `ccshelf ls`. If the source has a warning, check the URL and your git access |
| The source cannot be reached | Test with `git ls-remote <url>`. A profile that you trusted before still runs without a network |
| You want to leave | Run `ccshelf config source rm 1`. Your personal profiles that extend a profile of the organization then stop working. Delete them, or remove the `extends` line with `ccshelf edit <profile>`. To remove everything, see [Uninstall ccshelf](uninstall.md) |

## Related pages

- [Is ccshelf safe? For security reviewers](security-review.md)
- [ccshelf and /plugin](ccshelf-and-plugin.md): what each one does.
- [Command reference](../reference/cli.md)
