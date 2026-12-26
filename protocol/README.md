# 协议

本协议以 JSON Schema Draft 2020-12 作为权威且与语言无关的定义。Go 和 TypeScript 类型不得取代这些 Schema。

## 当前范围

通用消息与 Agent（代理）连接消息：

- `Envelope`（消息封装）与稳定的错误定义。
- `agent.register` / `agent.registered`。
- `agent.heartbeat` / `agent.heartbeat.ack`。

Session（会话）生命周期消息：

- `session.create` / `session.create.accepted` / `session.started`。
- `session.stop` / `session.stopped`。
- `session.restart` / `session.restart.accepted`，随后是 `session.started`。
- `session.delete` / `session.deleted`。
- `session.exited`。
- `session.list` / `session.list.result`。
- `session.switch_mode` / `session.switch_mode.accepted`。

Terminal（终端）消息：

- `terminal.attach` / `terminal.attached`。
- `terminal.resize` 和 `terminal.detach`。
- 作为 WebSocket 二进制帧（Binary Frames）传输的 `terminal.input` 和 `terminal.output`。

Chat（聊天）消息：

- `chat.attach` / `chat.attached` 和 `chat.detach`。
- `chat.send` / `chat.send.accepted`。
- `chat.stop` / `chat.stop.accepted`。
- `chat.commands.list` / `chat.commands.list.result`。
- `chat.command` / `chat.command.accepted`。
- 异步 `chat.event`，覆盖用户消息、助手消息、工具调用/结果、状态、错误、完成及结构化命令结果。

Workspace（工作区）消息：

- `workspace.validate` / `workspace.validate.result`。
- `workspace.list` / `workspace.list.result`，公开配置的允许列表根目录，而不是浏览目录。

创建 Schema 将 `command` 固定为 `claude`；任意 Shell 命令不在协议范围内。Session ID 由 Control Plane（控制面）生成。每个 Runtime Session 绑定当前活跃的 Claude UUID：创建时使用 `--session-id`，后续重启时根据历史检查结果选择 `--resume`（存在有效对话）或 `--session-id`（空对话）；检查失败时不启动替代进程。通过 `/resume` 切换会更新该绑定。Agent 按 `request_id` 持久化命令结果，并在每次注册后通过 `session.list.result` 报告本地 Session 状态。终端输出采用独立的单调递增序列和有界重放；[二进制帧 v1（Binary Frame v1）](terminal/binary-frame.md) 定义了权威的字节布局、限制、背压、重置和兼容性规则。

示例位于 `examples/`；负向测试夹具位于 `tests/invalid/`。在仓库根目录运行 `npm run test:protocol`。当前连接、Session、Terminal、Chat 和 Workspace 范围共验证 40 个 Schema、42 个有效示例和 25 个无效测试夹具。重启和删除命令复用持久化的 `request_id` 记录，以实现 Agent 的幂等重试，包括本地 Session 行已删除后的删除操作。`session.delete` 携带 `delete_history`；`session.deleted` 报告绑定的 Claude UUID 历史记录是否已删除。Workspace 验证返回由 Agent 解析的规范化路径；验证失败使用 `WORKSPACE_NOT_FOUND` 或 `WORKSPACE_ACCESS_DENIED`。
