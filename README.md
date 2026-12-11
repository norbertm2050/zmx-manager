# zmx-manager

Rolling upgrades for [zmx](https://zmx.sh/). The manager installs official zmx binaries and keeps each live session on the version that started it.

[Chinese documentation](README.zh-CN.md)

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/norbertm2050/zmx-manager/main/install.sh | sh
```

The installer detects macOS or Linux and picks the ARM64 or x86-64 build. It adds `zmx` and `zmx-manager` to `~/.local/bin` when those paths are available. If that directory is outside your shell's `PATH`, add it once. Run `zmx-manager help` for commands and `zmx help` for the native zmx interface. [Release downloads](https://github.com/norbertm2050/zmx-manager/releases/latest)

To share an installation, run the installer with `sudo sh -s -- --system` on the right side of the pipe. Add `/opt/zmx-manager/bin` to users' `PATH`. Users keep separate sessions, and an administrator runs `/opt/zmx-manager/bin/zmx-manager update` with `sudo`.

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
