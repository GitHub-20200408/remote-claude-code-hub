# 终端 PTY/tmux PoC

这是隔离的第 3 阶段概念验证（PoC）。它是一个独立的 Go 模块，不会被 Runtime Agent（运行时代理）导入。两种实现都满足相同的 `terminal.Backend` 和 `terminal.Session` 接口，因此业务 Session Manager（会话管理器）不依赖任何一种终端技术。

**结果：**所有计划的 Linux 场景以及两项真实 Claude Code 启动冒烟测试均已通过。ADR-013 选择 tmux 作为持久 Session 终端；生产集成仍属于第 4 阶段范围。

## 范围

自动化测试套件涵盖：

1. 终端创建、输入、输出和正常退出。
2. Agent 进程保持存活时，客户端断开并重新连接。
3. 实际终止 Agent 测试进程，然后重新附着终端。
4. 终端从 80x24 调整为 100x40，并在 Session 内使用 `stty` 验证。
5. 多个相互隔离的 Session。
6. 输出历史与 ANSI 转义序列恢复，包括在支持的情况下于 Agent 重启后恢复历史。
7. 异常子进程退出检测；direct PTY 还会验证退出状态 7。
8. 三个 Session 的启动延迟、进程数、常驻内存，以及每个 Session 完成 1,000 轮输入/输出后的累计 CPU 时钟节拍数。

测试使用确定性的辅助进程。可选冒烟测试启动真实的 `claude` 可执行文件，但不自动执行登录或发送提示词。Browser（浏览器）和 xterm.js 集成属于第 4 阶段；本 PoC 验证 PTY 字节流和 ANSI 历史，而不是浏览器用户界面（UI）。

## 环境要求与安装

- Linux x86_64 或 ARM64，Go 1.23 或更高版本。
- 确定性辅助进程需要 `stty` 和 `/usr/bin/env`。
- tmux 测试套件要求 `PATH` 中存在 `tmux`。
- 可选：真实 Claude Code 冒烟测试要求 `PATH` 中存在 `claude`。

使用 `deploy/install-runtime-tools.sh` 进行可重复安装。参见 [Runtime Host 环境搭建](../../docs/technical/runtime-host-setup.md)。

## 运行

```sh
cd poc/terminal
go test -v -count=1 ./direct-pty
go test -v -count=1 ./tmux
```

仅在已配置的 Linux Runtime Host 上运行真实 Claude Code 启动冒烟测试：

```sh
RCCH_POC_CLAUDE=1 go test -v -count=1 -run TestClaudeCodeStartup ./direct-pty
RCCH_POC_CLAUDE=1 go test -v -count=1 -run TestClaudeCodeStartup ./tmux
```

资源子测试记录 `startup`、`processes`、`rss_kb` 和 `cpu_ticks`。CPU 时钟节拍数是 Linux 调度器的原始时钟节拍数，只能在同一主机上比较。资源计数包括支撑 Session 运行的进程和 tmux 服务器；不包括 Go 测试运行器及 tmux attach 客户端。

## 测试环境

- Ubuntu 22.04，Linux 6.8，x86_64。
- Go 1.27.4。
- tmux 3.2a。
- Claude Code 2.1.336。
- 执行日期：2026-12-04。

## 场景结果

| 场景 | direct PTY | tmux |
| --- | --- | --- |
| 创建、输入/输出、正常退出 | 通过 | 通过 |
| 客户端断开/重新连接 | 通过；使用同一个存活 Backend | 通过；使用一个新附着的客户端 |
| 实际重启 Agent 进程 | 通过预期限制检查：新 Backend 返回 `terminal.ErrNotFound`；无法重新附着 | 通过；新 Agent 进程附着到现有 Session 并继续输入/输出 |
| 输出恢复 | 通过预期限制检查：由于 direct PTY 没有历史存储，返回 `terminal.ErrUnsupported` | 通过；`capture-pane` 恢复先前输出并保留 ANSI 转义序列，包括 Agent 重启后的恢复 |
| 从 80x24 调整为 100x40 | 通过 | 禁用 tmux 状态行后通过 |
| 多个相互隔离的 Session | 通过 | 通过；在隔离的套接字上使用独立命名的 tmux Session |
| 异常退出 | 通过；保留退出状态 7 | 通过；窗格和 Session 退出时附着客户端终止，不假设子进程退出码会传播 |
| 真实 Claude Code 启动 | 通过 | 通过 |

Browser 断开通过关闭终端客户端或解除其附着来表示，同时 Agent 保持存活。本阶段未实现 Browser WebSocket 或 xterm.js UI。真实 Claude Code 验证是启动冒烟测试，而非自动化提示词或账户流程测试。

## 资源对比

三个 Session 保持存活、每个 Session 完成 1,000 轮 I/O 后，在同一主机上取得的最终样本：

| 指标 | direct PTY | tmux | 观察到的 tmux 差异 |
| --- | ---: | ---: | ---: |
| 三个 Session 的启动 | 3.576 ms | 21.447 ms | +17.871 ms |
| 支撑进程数 | 3 | 4 | +1 个 tmux 服务器 |
| 常驻内存 | 13,820 KiB | 19,580 KiB | +5,760 KiB（约 5.6 MiB） |
| 采样累计 CPU 时钟节拍 | 0 | 6 | +6 个时钟节拍 |

这些是 PoC 冒烟测量，不是容量基准测试或性能保证。采样到 direct PTY 的时钟节拍数为 0，表示低于采样分辨率，并不表示 CPU 消耗为零。

## 实现与运维发现

- Direct PTY 更精简且不依赖 tmux，但替代的新 Agent 进程无法重新发现旧的 PTY 主设备，因此不满足必需的重启后重新附着能力。
- tmux 增加了服务器进程、软件包依赖以及更高的启动和内存成本，但提供了所需的持久性和输出恢复能力。
- tmux attach 必须使用兼容的 `TERM`；PoC 使用 `xterm-256color`，因为非交互式 SSH 否则可能提供 `TERM=dumb`。
- tmux 状态行已禁用，因此 80x24 客户端会获得 80x24 窗格，而不是 80x23 窗格。
- 客户端等待附着重绘完成后再发送输入，无需任意休眠即可避免初始化竞态。
- 解除附着与异步关闭 PTY 均具有幂等性；关闭已关闭的 PTY 不视为解除附着失败。

## 决策

ADR-013 选择 **tmux** 用于第 4 阶段的持久终端集成。决定性因素是已验证的 Agent 重启后重新附着能力和 ANSI 历史恢复能力。为这些能力，接受测量所得的一个额外进程和约 5.6 MiB 内存开销。

第 3 阶段的生产 Runtime Agent 保持不变。第 4 阶段必须通过终端接口集成 tmux，增加有界输出处理，并实现 Browser WebSocket、二进制帧（Binary Frame）、输入/输出、大小调整、权限及重连行为。Direct PTY 仍是有效的 PoC 参考实现，但不被选用于持久 V1 Session。
