# zmx-manager

Rolling upgrades for [zmx](https://zmx.sh/). The manager installs official zmx binaries and keeps each live session on the version that started it.

[Chinese documentation](README.zh-CN.md)

## Install

Run this in Bash or Zsh:

```sh
(set -o pipefail; curl -fsSL https://raw.githubusercontent.com/norbertm2050/zmx-manager/main/install.sh | sh) && export PATH="$HOME/.local/share/zmx-manager/bin:$PATH" && hash -r
```

The installer detects macOS or Linux and picks the ARM64 or x86-64 build. The last two steps activate the managed commands in the current shell, even when another zmx is already on `PATH`. For future terminals, put `~/.local/bin` ahead of any other zmx installation, or add the managed path shown above to your shell startup file. Run `zmx-manager status` to check which executable the shell finds. [Release downloads](https://github.com/norbertm2050/zmx-manager/releases/latest)

For a shared installation, download `install.sh` and run `sudo sh install.sh --system`. Put `/opt/zmx-manager/bin` on users' `PATH`. Users keep separate sessions, and an administrator runs `/opt/zmx-manager/bin/zmx-manager update` with `sudo`.

## Native Windows sessions

Install the native Windows build from PowerShell:

```powershell
irm https://raw.githubusercontent.com/norbertm2050/zmx-manager/main/install-windows-native.ps1 | iex
```

The installer detects Windows x64 or ARM64, verifies the SHA-256 checksum, installs `zmx.exe` under `%LOCALAPPDATA%\zmx\bin`, and adds that directory to the user PATH. Open a new CMD or PowerShell window afterward. You can choose a different install directory with `-InstallRoot`.

The installer downloads the [native Windows release](https://github.com/norbertm2050/zmx-manager/releases/tag/windows-v0.1.1). It uses Windows ConPTY to run CMD and PowerShell sessions on Windows 10 version 1809 or later.

```powershell
zmx attach work
zmx list
zmx attach work
```

The default shell is PowerShell. If PowerShell is unavailable, zmx starts CMD. Use `zmx attach work --shell cmd` or `zmx attach work --shell pwsh` when you want to select one explicitly. `zmx attach work command args...` follows the same command-after-session convention as Linux and macOS. `zmx run work command args...` sends a command without attaching. Press `Ctrl+\` to detach. You can also close the client window and reconnect to the same live shell. The session name appears in the prompt. This release includes `attach`, `run`, `list`, `detach`, `kill`, `send`, and `history`. The Linux and macOS version manager works with official upstream zmx releases. [Microsoft ConPTY documentation](https://learn.microsoft.com/en-us/windows/console/creating-a-pseudoconsole-session)

## Windows through WSL 2

Install a WSL 2 distribution such as Ubuntu with `wsl --install -d Ubuntu` if you need one. After setting up the Linux user, open the distribution and run the Linux installer above. To install from PowerShell, use:

```powershell
wsl.exe -d Ubuntu --exec bash -o pipefail -c 'curl -fsSL https://raw.githubusercontent.com/norbertm2050/zmx-manager/main/install.sh | sh'
```

Open Ubuntu in Windows Terminal and run `zmx-manager help` or `zmx attach work`. You can also download [install-windows.ps1](install-windows.ps1) and run it with `-Distribution Ubuntu` to install and verify zmx. WSL runs the Linux binaries on Windows. [WSL installation](https://learn.microsoft.com/en-us/windows/wsl/install) · [Upstream binaries](https://zmx.sh/getting-started#binaries)

## Upgrade without interrupting sessions

```sh
zmx attach work
zmx list
zmx-manager update
zmx-manager versions
```

After an update, reattaching to `work` uses the version that started it. Once the session ends, `zmx attach work` creates it with the current default. `zmx list` shows each session's version.

The manager checks for unused releases during an update, after terminating a session, and when you run `zmx-manager gc`. A detached session can end between commands, so cleanup happens on a later check. Shared installations need an administrator for cleanup across users. `zmx-manager rollback` restores the previous default and downloads it again if it has been cleaned up. The manager has no background service.

On macOS, upstream zmx 0.4.2 can leave its socket open after `kill`. Exit that session from inside it before reusing its name. [Upstream issue #113](https://github.com/neurosnap/zmx/issues/113)

## Tab completion

Load the scripts in your shell to complete both commands and session names.

- Bash: `eval "$(zmx-manager completions bash)"`
- Zsh: `autoload -Uz compinit; compinit; source <(zmx-manager completions zsh)`
- Fish: `zmx-manager completions fish | source`

For future terminals, add the corresponding line to your shell configuration. If your Zsh configuration already runs `compinit`, only add the `source` command. Terminal tabs and splits belong to your terminal emulator. [Upstream shell integration](https://zmx.sh/shell-integration)

## Session prompt

New interactive sessions show `[work]` by default in Bash, Zsh, and Fish. This also works for users of a shared installation. Conda keeps its environment label after the session name. The integration applies when `zmx attach work` launches the default shell. To use your own prompt integration, set `ZMX_MANAGER_PROMPT=0` before creating the session.

To add the label to an already-running Bash shell, load the Bash helper from the current installation:

```bash
source "$HOME/.local/share/zmx-manager/shell/prompt.bash"
```

For a system install, use `/opt/zmx-manager/shell/prompt.bash`. [Upstream prompt integration](https://zmx.sh/shell-integration#shell-prompt)

## Sessions created before installing the manager

Managed sessions upgrade automatically. If you started a session with a standalone zmx before installing the manager, run the original `zmx version` to find its version and `socket_dir`. Register that directory using the same original release.

```sh
zmx-manager install 0.4.2
zmx-manager adopt 0.4.2 /path/to/original/socket-directory
zmx-manager update
```

Registration leaves the existing daemon and socket in place. Use the same `ZMX_DIR` setting for registration and later commands if you set one. In a shared installation, an administrator installs the versions and each user registers their own directory. To switch between sessions on different versions from inside a session, detach and attach again from the outer terminal.

## Build from source

With Go 1.23 or newer, run `go build -trimpath -o zmx-manager .` followed by `./zmx-manager setup`.
