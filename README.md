# zmx-manager

一个适用于 macOS 和 Linux 的 [zmx](https://zmx.sh/) 小工具。日常用 `zmx` 管理终端会话，用 `zmxctl` 安装、升级和回滚 zmx。升级后，已有会话继续用原版本连接，新会话用新版。

## 安装

```sh
curl -fLO https://raw.githubusercontent.com/norbertm2050/zmx-manager/v0.1.0/install.sh
sh install.sh
export PATH="$HOME/.local/share/zmx-manager/bin:$PATH"
zmxctl help
```

支持 Apple Silicon、Intel Mac 和 ARM64、x86_64 Linux。普通用户安装无需 sudo。要让新的终端也能找到命令，把 `export PATH=…` 加到自己的 Shell 配置。指定 zmx 版本可以运行 `sh install.sh 0.4.2`。也可以直接下载对应平台的发布包，解压后运行 `./zmxctl setup`。 [发布包](https://github.com/norbertm2050/zmx-manager/releases/latest)

多用户机器上，管理员运行 `sudo sh install.sh --system`，用户将 `/opt/zmx-manager/bin` 加入 PATH 后直接使用 `zmx`。共享的是程序，每个用户有独立的会话目录。管理员用 `sudo /opt/zmx-manager/bin/zmxctl update` 升级。

## 日常使用

```sh
zmx attach work    # 创建或重新连接
zmx list           # 查看会话及各自的 zmx 版本
zmx history work   # 打印会话历史
zmxctl check       # 检查上游稳定版
zmxctl update      # 升级新会话默认使用的版本
zmxctl rollback    # 恢复上一次默认版本
```

关闭终端窗口或按 `Ctrl+\` 可断开连接并保留会话。再次执行 `zmx attach work` 会选用原版本。主动执行 `zmx kill work` 后，再创建同名会话时会使用当前默认版本。

macOS 上的上游 zmx 0.4.2 有一个已知问题。结束会话时，`zmx kill` 可能卡在清理旧 socket 的步骤。需要结束该版本的会话时，先在会话内运行 `exit`，再重新连接同名会话。 [上游问题 #113](https://github.com/neurosnap/zmx/issues/113)

`zmxctl status` 显示当前默认版本和 PATH 实际找到的 `zmx`。如果你已有 Homebrew 或手动安装的 zmx，请检查 PATH 顺序。运行 `zmx help` 查看上游命令，运行 `zmxctl help` 查看管理命令。

## 接入已经运行的旧会话

先用旧的 `zmx version` 确认版本和 `socket_dir`，再让管理器使用同一版本对接该目录。例如旧版为 0.4.2 时：

```sh
zmxctl install 0.4.2
zmxctl adopt 0.4.2 /实际的旧版/socket_dir
zmxctl update
zmx list
```

系统安装时，管理员负责安装旧版本和升级，普通用户各自执行 `adopt`。请核对旧版本，管理器依照你提供的版本连接旧会话。它会保留原有 socket 和旧客户端，不会清理历史版本。如果原来配置了 `ZMX_DIR`，在相同配置下运行 `adopt` 和日常命令，每个自定义值对应一组独立的托管会话。

跨版本切换会话时，先断开，再从外层终端运行 `zmx attach`。设置了 `ZMX_SESSION_PREFIX` 时也用这个方式切换。各会话可用的参数取决于创建它的 zmx 版本。需要显式调用某个托管版本时，使用 `zmxctl exec VERSION COMMAND`。

## 从源码构建

```sh
go build -trimpath -o zmxctl .
./zmxctl setup
```

需要 Go 1.23 或更新版本。安装器从 zmx 官方站点下载发布包并检查 SHA-256。 [上游安装文档](https://zmx.sh/getting-started)
