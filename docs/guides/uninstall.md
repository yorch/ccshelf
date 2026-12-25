# Uninstall ccshelf

This page removes ccshelf completely: the binary, the shell lines, the configuration, the cache and, if you want, the account directories. ccshelf has no uninstall command. It has no background service, so there is nothing to stop.

Your Claude Code login, history, settings and plugins stay. After the removal, plain `claude` works as before.

## 1. Look at what you have

Do this while ccshelf still works:

```sh
ccshelf config path
ccshelf account ls
command -v ccshelf
```

The commands print the configuration file, the account directories and the location of the binary. In PowerShell, use `(Get-Command ccshelf).Source` for the last one.

## 2. Remove the shell lines

If you added one of these lines to a startup file, delete it:

| Shell | File | Line to delete |
|---|---|---|
| bash | `~/.bashrc` or `~/.bash_profile` | `eval "$(ccshelf shell-init bash)"` and `source <(ccshelf completion bash)`. With bash 3.2 (macOS), the second line is `eval "$(ccshelf completion bash)"` |
| zsh | `~/.zshrc` | `eval "$(ccshelf shell-init zsh)"` and `source <(ccshelf completion zsh)` |
| fish | `~/.config/fish/config.fish` | `ccshelf shell-init fish \| source` and `ccshelf completion fish \| source` |
| PowerShell | the file in `$PROFILE` | `ccshelf shell-init pwsh \| Out-String \| Invoke-Expression`, and the same with `completion powershell` |

If you saved a completion script to a file, delete that file. If you used `shell-init cmd --write-cmd-shims <dir>`, delete the `cs-*.cmd` files in that directory. Also delete a `PATH` line that you added only for ccshelf. The installer does not edit your startup files.

## 3. Remove the binary

If a package manager or `go install` installed ccshelf, use the same tool to remove it. Otherwise delete the binary and the copy that `ccshelf update` keeps.

macOS and Linux:

```sh
rm -f ~/.local/bin/ccshelf ~/.local/bin/ccshelf.old
```

Windows PowerShell:

```powershell
Remove-Item -Recurse "$env:LOCALAPPDATA\Programs\ccshelf"
```

If you installed with `-AddToPath`, remove that directory from your user `PATH` too (Settings, "Edit environment variables for your account").

Use your own directory if you installed with `--bin-dir` or `-BinDir`. On Windows, that directory can hold other programs. Then delete only `ccshelf.exe` and `ccshelf.exe.old`.

## 4. Remove the configuration and the cache

The configuration directory holds **your personal profiles**. Copy `profiles`, `prompts` and `mcp` first if you want to keep them.

| | macOS and Linux | Windows |
|---|---|---|
| Configuration, profiles, trust records and the record of protected plugins | `~/.config/ccshelf` | `%APPDATA%\ccshelf` |
| Cache | `~/.cache/ccshelf` | `%LOCALAPPDATA%\ccshelf` |

macOS uses the same paths as Linux, not `~/Library`. If `XDG_CONFIG_HOME` or `XDG_CACHE_HOME` is set, look there.

macOS and Linux:

```sh
rm -rf ~/.config/ccshelf ~/.cache/ccshelf
```

Windows PowerShell:

```powershell
Remove-Item -Recurse "$env:APPDATA\ccshelf"
Remove-Item -Recurse "$env:LOCALAPPDATA\ccshelf"
```

Close the sessions that you started with ccshelf before you delete the cache. They use files in it.

## 5. Decide about account directories

`ccshelf account add work` created a directory such as `~/.claude-work`. It holds the login, history, settings and plugins of that account. ccshelf never deletes it.

- **Keep it** if you still use the account. Start it without ccshelf: `CLAUDE_CONFIG_DIR=~/.claude-work claude`.
- **Delete it** if you do not need it. Run `/logout` in that account first, because Claude Code can keep the login outside the directory (on macOS, in the Keychain) {R}. Then delete the directory. You cannot undo this, and the history is lost.

Do not delete `~/.claude`. It belongs to Claude Code.

## 6. Remove what Claude Code installed

`ccshelf run --install-missing` asked Claude Code to install plugins. They stay installed, and they are now on in every session. To remove one, use `/plugin` inside Claude Code, or your shell:

```sh
claude plugin uninstall sre-kit@acme
```

Remove a marketplace that you no longer need with `claude plugin marketplace remove acme`. This can also uninstall the plugins that you installed from it {V}.

## Repositories

A `.ccshelf` folder in a repository belongs to that repository. Do not delete it for other people. Without ccshelf, it has no effect.

## Remove only a part

| You want to | Do this |
|---|---|
| Delete one personal profile | Delete the file that `ccshelf edit <profile> --path` prints |
| Leave an organization | `ccshelf config source ls`, then `ccshelf config source rm <n>`. Then delete or change each personal profile that extends a profile of that organization, because it does not work without it |
| Withdraw trust from a profile | `ccshelf trust --revoke <profile>` |
| Forget an account, but keep its directory | `ccshelf account rm <name>` |
| Go back to the previous ccshelf version | `ccshelf update --rollback` |
