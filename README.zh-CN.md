# zmx-manager

给 [zmx](https://zmx.sh/) 做无感升级的小工具。它安装官方发行的 zmx 程序，每个运行中的会话继续使用创建它的版本。

[英文文档](README.md)

## 一行安装

在 Bash 或 Zsh 中运行：

```sh
(set -o pipefail; curl -fsSL https://raw.githubusercontent.com/norbertm2050/zmx-manager/main/install.sh | sh) && export PATH="$HOME/.local/share/zmx-manager/bin:$PATH" && hash -r
```

安装脚本会自动识别 macOS、Linux 和 ARM64、x86-64 架构。命令的最后两步会让当前终端优先使用管理器，即使此前已装有另一份 zmx。要在新终端也生效，可把 `~/.local/bin` 排在其他 zmx 的路径之前，或把上面的路径设置加入终端配置。`zmx-manager status` 会显示当前找到的 zmx。 [发布包](https://github.com/norbertm2050/zmx-manager/releases/latest)

多用户机器上，下载 `install.sh` 后运行 `sudo sh install.sh --system`。各用户将 `/opt/zmx-manager/bin` 加入自己的 `PATH` 后即可独立使用。管理员通过 `sudo /opt/zmx-manager/bin/zmx-manager update` 升级。

## 在 Windows 上通过 WSL 2 使用

还没有 WSL 2 发行版时，可运行 `wsl --install -d Ubuntu` 安装 Ubuntu。设置好 Linux 用户后，打开该发行版，运行上面的 Linux 安装命令。也可以在 PowerShell 里安装：

```powershell
wsl.exe -d Ubuntu --exec bash -o pipefail -c 'curl -fsSL https://raw.githubusercontent.com/norbertm2050/zmx-manager/main/install.sh | sh'
```

在 Windows 终端打开 Ubuntu 后，运行 `zmx-manager help` 或 `zmx attach work`。也可以下载 [install-windows.ps1](install-windows.ps1)，带 `-Distribution Ubuntu` 参数运行，安装器会验证 zmx 能否在该发行版启动。WSL 在 Windows 上运行 Linux 版程序。 [微软 WSL 安装说明](https://learn.microsoft.com/zh-cn/windows/wsl/install) · [zmx 上游发布包](https://zmx.sh/getting-started#binaries)

## 无感升级

```sh
zmx attach work
zmx list
zmx-manager update
zmx-manager versions
```

升级后，重新连接仍在运行的 `work` 会用原来的 zmx 版本。会话结束后，再执行 `zmx attach work` 会用当前默认版本新建同名会话。`zmx list` 显示每个会话的版本。

更新、结束会话或执行 `zmx-manager gc` 时，管理器会检查并清理无人使用的旧版本。已断开的会话若自行退出，清理会在后续检查时进行。系统级安装由管理员跨用户检查清理。`zmx-manager rollback` 可以恢复上一次的默认版本，已清理的程序会自动重新下载。管理器没有常驻后台服务。

macOS 上的上游 zmx 0.4.2 有一个已知问题，`kill` 可能无法关闭旧套接字。需要重建这类会话时，先在旧会话内执行 `exit`。 [上游问题 #113](https://github.com/neurosnap/zmx/issues/113)

## Tab 补全

在相应的终端中加载脚本，即可补全两个命令和会话名称。

- Bash：`eval "$(zmx-manager completions bash)"`
- Zsh：`autoload -Uz compinit; compinit; source <(zmx-manager completions zsh)`
- Fish：`zmx-manager completions fish | source`

要在新终端中自动启用，将对应命令加入终端配置。如果 Zsh 已经运行过 `compinit`，只加 `source` 命令即可。终端标签页和分屏由终端模拟器提供。 [上游终端集成文档](https://zmx.sh/shell-integration)

## 在 Bash 提示符显示会话名

安装 zmx-manager 后，下载提示符脚本：

```bash
curl -fsSL https://raw.githubusercontent.com/norbertm2050/zmx-manager/main/shell/prompt.bash -o "$HOME/.local/share/zmx-manager/prompt.bash"
```

在 `~/.bashrc` 的提示符设置和 Conda 初始化之后加入：

```bash
source "$HOME/.local/share/zmx-manager/prompt.bash"
```

Conda 显示当前环境时，提示符会像 `[work] (base) user@host:~$` 一样，把会话名放在最左边。在已经运行的会话中也可以执行上面的命令，下一个提示符就会生效。 [上游提示符说明](https://zmx.sh/shell-integration#shell-prompt)

## 安装管理器之前启动的会话

用本工具创建的会话会自动保留原版本。如果会话是在安装管理器之前用独立的 zmx 启动的，可以运行原来的 `zmx version` 查看版本和 `socket_dir`，再登记该目录。例如原版本为 0.4.2：

```sh
zmx-manager install 0.4.2
zmx-manager adopt 0.4.2 /旧会话的套接字目录
zmx-manager update
```

登记会保留正在运行的会话和套接字。若原先设置了 `ZMX_DIR`，登记和日常使用时请沿用同一设置。系统级安装由管理员安装相应版本，各用户登记自己的旧目录。在会话内部要切换到其他版本的会话时，先断开，再从外层终端重新连接。

## 从源码构建

安装 Go 1.23 或更新版本后，运行 `go build -trimpath -o zmx-manager .`，再运行 `./zmx-manager setup`。
