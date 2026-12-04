# Runtime Host 工具安装与迁移

本文档对应一键安装脚本 `deploy/install-runtime-tools.sh`，用于准备 Phase 3 PoC 和后续 Runtime Agent 所需的 Linux 工具。

## 安装内容

默认安装并验证：

- **Go**：默认从 `https://go.dev` 获取当前稳定版；也可用 `GO_VERSION=go1.23.12` 明确指定版本。
- **tmux**：通过系统包管理器安装。
- **stty**：由 `coreutils` 提供。
- **Git、curl、CA 证书**：用于源码、模块下载及 HTTPS 访问。
- **Claude Code**：仅在当前用户找不到 `claude` 时，使用 `https://claude.ai/install.sh` 官方安装器。

Go 安装在 `$HOME/.local/go<版本>`，不会覆盖 `/usr/local/go` 或其他系统 Go。`go` 和 `gofmt` 通过 `$HOME/.local/bin` 下的符号链接提供。Claude Code 保持其官方默认安装位置。

脚本不会安装或配置 Agent Token，不会读取 Claude 凭据，也不会执行系统全量升级。

## 支持范围

- Linux x86_64 或 ARM64。
- Debian/Ubuntu（`apt-get`）、Fedora/RHEL 及兼容发行版（`dnf` 或 `yum`）。
- 默认以普通 Runtime 用户执行；安装系统包时会通过 `sudo` 请求权限。
- 已验证脚本语法的 Shell 为 Bash。

## 一键安装

在仓库根目录执行：

```sh
bash deploy/install-runtime-tools.sh
```

根据提示输入当前用户的 sudo 密码。不要把密码写入脚本、命令参数、文档或 Git。

指定 Go 版本：

```sh
GO_VERSION=go1.23.12 bash deploy/install-runtime-tools.sh
```

脚本可重复执行：已存在的同版本 Go 和已安装的 Claude Code 不会重复安装；系统包由包管理器保证幂等。脚本会在 `$HOME/.profile` 添加一次 PATH 配置，新登录会话自动生效。当前 Shell 可立即执行：

```sh
export PATH="$HOME/.local/bin:$PATH"
```

## 无 sudo 环境

以下模式只安装用户级 Go 和缺失的 Claude Code，**不会安装 tmux 或 stty**：

```sh
RCCH_SKIP_SYSTEM_PACKAGES=1 bash deploy/install-runtime-tools.sh
```

完整 tmux 验证仍需要管理员安装系统包：

```sh
sudo apt-get update
sudo apt-get install -y tmux coreutils git curl ca-certificates
```

dnf/yum 主机使用对应的包管理命令。

## 验证

```sh
export PATH="$HOME/.local/bin:$PATH"
go version
tmux -V
stty --version
claude --version
```

随后可运行 Phase 3 PoC：

```sh
cd poc/terminal
go test -v -count=1 ./direct-pty
go test -v -count=1 ./tmux
```

真实 Claude Code 启动冒烟测试要求当前用户已完成 Claude Code 登录：

```sh
RCCH_POC_CLAUDE=1 go test -v -count=1 -run TestClaudeCodeStartup ./direct-pty
RCCH_POC_CLAUDE=1 go test -v -count=1 -run TestClaudeCodeStartup ./tmux
```

## 迁移到其他服务器

1. 将仓库或 `deploy/install-runtime-tools.sh` 复制到目标 Linux 主机。
2. 以运行 Runtime Agent 的同一个用户执行脚本。
3. 新开 SSH 会话或导出 PATH 后执行验证命令。
4. 单独配置 Claude Code 登录和 Agent Token；二者不属于工具安装脚本。

## `q@build` 初始环境

2026-12-04 初始检查结果：Ubuntu 22.04 x86_64，已有 `/usr/bin/stty` 和 `/home/q/.local/bin/claude`（2.1.336），Go 与 tmux 未安装。随后通过脚本的用户级模式安装了 Go 1.27.4，并保留现有 Claude Code。

现有 SSH 会话不能免密使用 sudo，因此系统包通过用户的交互式 sudo 安装完成，不能通过自动化脚本秘密传递密码。最终环境为 Go 1.27.4、tmux 3.2a、stty 8.32、Claude Code 2.1.336；direct PTY 与 tmux 全部场景及真实 Claude Code 启动测试均已通过。
