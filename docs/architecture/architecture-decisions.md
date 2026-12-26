# 架构决策

V1 基线确定了以下决策。Phase 6 通过官方 Claude 结构化 CLI 接口和共享的 Terminal/Chat Session 生命周期落实了 ADR-014。

| ADR | 决策 | 状态 | 当前影响 |
| --- | --- | --- | --- |
| ADR-001 | 使用单仓库（Monorepo） | 已接受 | 前端、服务、协议、部署和文档共用一个仓库。 |
| ADR-002 | React + TypeScript + Vite | 已接受 | 前端工具链和最小应用使用此技术栈。 |
| ADR-003 | Control Plane 使用 Go | 已接受 | 采用模块化单体布局的独立 Go 模块。 |
| ADR-004 | Runtime Agent 使用 Go | 已接受 | 每个 Linux Runtime Host 使用独立的 Go 模块。 |
| ADR-005 | V1 持久化使用 SQLite | 已接受 | Control Plane 的 Host/Session 状态使用由迁移管理的 SQLite。 |
| ADR-006 | Agent 主动连接 Control Plane | 已接受 | Runtime Agent 主动发起连接；不存在公开入站的 Agent 服务。 |
| ADR-007 | 使用 WSS 长连接 | 已接受 | 已实现经认证的 WSS、心跳、命令路由和重连。 |
| ADR-008 | 协议与语言无关 | 已接受 | 40 个 JSON Schema 和语言中立的 Binary Frame 规范是权威定义，并经过测试夹具验证。 |
| ADR-009 | Browser Terminal 使用 xterm.js | 已接受 | xterm.js 已集成到 Browser Terminal，支持 Binary Frame、resize、回放和重连。 |
| ADR-010 | Terminal 数据使用 Binary Frame | 已接受 | 已实现带版本的 20 字节头部、大端输出序列号、64 KiB 载荷上限、有界回放和 reset 语义。 |
| ADR-011 | V1 不采用微服务 | 已接受 | Control Plane 仍为一个模块化单体。 |
| ADR-012 | V1 不挂载本地文件系统 | 已接受 | 不引入挂载或远程文件系统功能。 |
| ADR-013 | 使用 tmux 实现持久 Session Terminal | 已接受 | 生产 Session 在 Agent 管理的 tmux Session 中运行，支持 PTY attach、有界输出回放和重启后重新 attach。 |
| ADR-014 | 结构化 Agent Chat 接口 | 已接受 | 官方 CLI NDJSON 提供 Chat 事件；Terminal 和 Chat 共享一个 Session，但同一时间只运行一种模式。 |
| ADR-015 | Agent 本地 Session 持久化使用 SQLite | 已接受 | 独立的本地 Session 和命令记录可跨 Agent 重启持久保存；Terminal 通过 tmux attach 恢复，活动 Chat 则变为 failed，等待显式 Resume。 |

变更已接受的决策需要明确的 ADR，不得在功能开发过程中顺带修改。

## ADR-013：使用 tmux 实现持久 Session Terminal

**状态：** 已于 2026-12-04 接受。

**背景：** V1 要求客户端断开后 Session 继续运行、Agent 进程重启后可重新 attach、支持 resize、多 Session 隔离、输出恢复和异常退出检测。direct PTY 和 tmux 均已在相同接口后实现，并在 Ubuntu 22.04 上使用 Go 1.27.4、tmux 3.2a 和 Claude Code 2.1.336 完成测试。

**证据：** 全部 8 个共享场景和 2 个真实 Claude Code 启动冒烟测试均通过。direct PTY 保留了退出状态且使用更少资源，但在实际 Agent 进程终止后，其新建 Backend 会返回 `ErrNotFound`，也不具备输出历史能力。tmux 可在 Agent 重启后重新 attach，继续输入/输出，恢复先前的输出和 ANSI 序列，并通过 resize 和隔离测试。在最终的 3 个 Session、1,000 轮 I/O 样本中，相比 direct PTY，tmux 增加了一个服务器进程、5,760 KiB RSS 和 17.871 ms 启动延迟。这些只是冒烟测量，不构成性能保证。

**决策：** 使用 tmux 实现 V1 持久 Session Terminal。每个 Session 映射到 Agent 管理的隔离 socket 上具有唯一名称的 tmux Session。Attach 客户端使用 `TERM=xterm-256color` 的 PTY；禁用 tmux 状态行，使客户端与 pane 尺寸一致。客户端必须先观察到 attach 重绘，再发送输入。Runtime Agent 将通过 Terminal 接口访问 tmux，而不是让业务 Session Manager 依赖 tmux 命令。

**影响：** tmux 是 Runtime Host 的依赖项，包含在一键安装脚本中。Phase 4 实现生产后端、有界输出处理、Browser WebSocket 和 Binary Frame 传输、Terminal Token 权限检查以及重连行为。Agent 的有界实时缓存取代 `capture-pane`，用于正常重连；Agent 重启则使用 reset 和 tmux 重绘。direct PTY 仍保留在 `poc/terminal` 中作为可复现证据，但不是选定的持久 Terminal 后端。

## ADR-014：使用官方 Claude CLI NDJSON 实现结构化 Agent Chat

**状态：** 已于 2026-12-07 接受。

**背景：** Phase 6 要求提供 Assistant Markdown、工具调用/结果、错误和完成信息，而不是从 Terminal 文本中推断这些信息。Chat 必须与 Terminal 共享 Hub Session、Workspace 和活动 Claude UUID，同时保留 Stop/Restart/Delete 和重连行为。

**证据：** Claude Code 2.1.337 PoC 验证了 `stream-json` 输入/输出、同一 PID 上的多轮对话、保留 UUID 的 `--resume`、工具事件，以及 `control_request` 中断后成功进行下一轮对话。Linux 普通测试/race 测试套件和 Browser E2E 均通过。真实 E2E 覆盖了 Terminal↔Chat 切换、Markdown 和 Read 工具渲染、具有唯一连续序列号的 42 事件回放、停止生成、Agent 优雅/强制重启、显式 Resume、tmux 重新 attach、Stop/Delete 以及 ChatEvent 级联清理。

**决策：** Runtime Agent 直接管理 `claude -p --input-format stream-json --output-format stream-json --verbose --resume <uuid>`。它仅将稳定的 NDJSON 内容块映射为 Hub 自有事件；思考和 Token 噪声事件会被丢弃。Hub Session 持久化 `mode=terminal|chat`。切换会关闭 Browser 对端，停止旧模式，等待退出，并在目标模式中恢复同一个 Claude UUID。Terminal 使用 tmux；Chat 使用带父进程死亡清理的直接进程组。Control Plane 先为每个 ChatEvent 提交 Session 内序列号，再进行广播，并在重连后提供回放。

**影响：** 不引入 Node/Python SDK、Terminal 文本解析器、全局权限绕过或部分 Token 渲染器。`chat.send.accepted` 和 `chat.stop.accepted` 确认的是 stdin 写入，而非轮次完成。一个 Chat 进程同一时间只有一个在途轮次。回放涵盖 Control Plane 已接收并提交的事件；不承诺 Agent 硬崩溃场景下的精确一次投递，也不承诺离线出站日志。在 Restart 或模式切换前，Runtime 会安全检查 Claude 项目历史。已有对话使用 `--resume`；对没有对话记录的 UUID，则使用 `--session-id` 启动，因此空 Terminal/Chat 切换无需依赖 stderr 解析即可保留 UUID。

## ADR-015：通过结构化 Chat 命令暴露经验证的 Claude 控制功能

**状态：** 已于 2026-12-08 接受。

**背景：** Chat 用户需要 Claude Code 斜杠命令工作流，但不能将控制命令变成模型提示词。初始范围包括命令发现、`/model`、`/usage`，以及通过 `/rewind` 恢复文件检查点；不假定实现完整的交互式 TUI 对等能力。

**证据：** 隔离的 Claude Code 2.1.337 PoC 捕获了真实的 `initialize`、`set_model`、`get_usage` 和 `rewind_files` 控制响应。初始化返回命令和模型目录。模型变更会影响下一轮对话，而无效模型会返回结构化错误且不改变模型。用量信息包含 Session 总量和模型用量；测试账户未返回速率限制数据。检查点功能在 `CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING=true`、`--replay-user-messages` 和调用方提供的用户 UUID 下可用。文件 dry-run 和实际恢复均返回结构化结果，且文件恢复后对话保持完整。基于 Claude Code 2.1.358 的 Browser E2E 还验证了模型切换、真实用量、Read/Edit/Write、经确认的文件恢复、字节级一致的文件结果、不变的对话上下文和连续回放。一个 `system/permission_denied` 字符串消息测试夹具暴露了提前按消息对象解码的问题，该问题已修复；兼容性修复后，完整的 Runtime 普通测试/race 测试套件均通过。

**决策：** 保留 Go Runtime 的原始 NDJSON/控制传输，而不增加 SDK 边车（sidecar）。`chat.commands.list` 返回非持久化的能力目录。`chat.command` 使用客户端命令 ID 和结构化参数；接受确认与异步、持久化的 `command_result` 分离。Runtime 按请求 ID 关联 `control_response`，并处理超时、迟到响应和进程退出路径。Hub 生成的 Claude 用户 UUID 将 Chat 消息与检查点关联。Rewind 需要显式确认和空闲 Session，先执行 dry-run 再恢复，且绝不重写 ChatEvent 或 Claude 对话历史。

**影响：** 模型标签和用量值来自 Claude 响应，而非 Browser 输入。缺失的订阅限制会报告为不可用，而不是根据 Token 用量推断。Chat 中的 `/rewind` 仅恢复符合条件的文件：不回滚对话上下文、Bash 变更或大多数 Subagent 编辑。重复提交已完成的命令 ID 会返回缓存结果，不会再次执行副作用；已断连的命令绝不会自动重试。在每种斜杠命令都具有经过验证的结构化或提示词支持的执行路径之前，其他斜杠命令仍不可用。
