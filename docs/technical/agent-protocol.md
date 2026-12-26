# Agent 协议

## 范围

第 1 阶段 支持 Agent 身份验证、注册、心跳、错误响应、断连处理和重连。第 6 阶段 增加了模式切换和结构化 Chat。`protocol/` 下的 JSON Schema 文件是权威定义；本文描述传输行为，而不取代这些定义。

## 端点和身份验证

Runtime Agent 向 `/ws/agent` 发起 WSS 升级。HTTP 请求必须包含：

```text
Authorization: Bearer <token>
```

Control Plane 使用恒定时间比较来比对已配置令牌和所提供令牌的 SHA-256 哈希。缺少凭据或凭据无效时，在升级前返回 HTTP 401。如果未配置 引导令牌，端点返回 HTTP 503。

令牌从外部文件加载，绝不会序列化到协议载荷中，也不会写入日志。第 1 阶段 使用一个 引导令牌；每个 Agent 的持久凭据、吊销和轮换属于 第 7 阶段 的工作。

## 外层结构

每条控制消息都使用协议版本 `1.0`，并包含：

- `message_id`：非空的唯一消息标识符。
- `request_id`：可选的关联标识符。注册响应会复制注册请求标识符。
- `type`：消息类型。
- `timestamp`：UTC RFC3339 时间戳。
- `payload`：特定于消息的 JSON 对象。

Control Plane 将控制消息限制为 64 KiB。不支持的版本会收到 `PROTOCOL_VERSION_UNSUPPORTED`；格式错误或未知的消息会收到 `INVALID_MESSAGE`。未知消息不会终止原本有效的连接。

## 注册流程

1. Runtime Agent 使用 Bearer 身份验证建立 WSS。
2. Runtime Agent 发送 `agent.register`，其中包含稳定的 `agent_id`、版本、主机名、`linux` 操作系统、架构和能力。
3. Control Plane 验证载荷，将该连接的 Host 标记为在线，并返回 `agent.registered`。
4. 响应包含相同的 `agent_id`、`accepted: true` 和 `heartbeat_interval_seconds: 15`。
5. 首条消息失败、注册无效或身份被拒绝会关闭连接。Agent 按重连退避策略等待。

当前 Runtime Agent 会宣告 `session`、`terminal`、`chat` 和 `workspace` 能力。Workspace 命令使用相同的外层结构和请求关联机制：`workspace.validate` 返回由 Agent 解析的规范路径，而 `workspace.list` 仅返回已配置的允许列表根路径。

## 心跳流程

1. Runtime Agent 每 15 秒发送一次 `agent.heartbeat`。
2. 当前载荷包含 `agent_id`、值为零的 `session_count` 和进程 `uptime_seconds`；资源指标仍为可选项。
3. Control Plane 验证载荷中的 Agent ID 是否与已注册连接匹配。
4. 有效心跳会更新 `status: online` 和 `last_seen_at`，然后返回 `agent.heartbeat.ack`。
5. Control Plane 的读取截止时间为 45 秒：连续错过三次默认心跳会关闭连接，并将 Host 标记为离线。

Session 和 Workspace 命令共享此控制循环。Terminal 流式传输使用同一条经过身份验证的 Agent 连接，并采用有界帧和串行写入；Terminal 流量不得阻塞心跳处理。

## 断连和重连

套接字错误、关闭或心跳超时都会将 Host 标记为离线。Runtime Agent 按指数退避策略等待，退避时间从 1 秒增至 30 秒，并加入 50–100% 的随机抖动，然后重新连接并再次注册。注册被接受后会重置退避时间。

Control Plane 的每次注册都会获得一个单调递增的连接代次。心跳和离线更新必须与该代次匹配，以防旧连接的清理将新连接标记为离线。

Host 状态可通过以下端点获取：

```text
GET /api/v1/hosts
GET /api/v1/hosts/{host_id}
```

Host、Workspace 和 Session 记录会持久保存。注册会触发 Session 核对；Host 离线绝不能被解释为其远程进程已停止的证据。

## Session 模式切换

`session.switch_mode` 携带 `session_id` 和 `mode=terminal|chat`；其接受响应包含最终的模式、状态和进程 ID。对于同一个 Hub Session，Terminal 和 Chat 绝不会并发运行。Agent 会停止旧进程并等待其退出，然后使用相同的 Claude UUID 启动目标进程。相同模式的请求具有幂等性。停止结果不确定时会变为 `unknown`，且不会启动目标进程；目标进程启动失败时会持久保存目标模式和 `failed` 状态。

`terminal.attach` 和 `chat.attach` 仅用于订阅。模式不匹配时返回 `SESSION_MODE_MISMATCH`；attach 绝不会切换或重启进程。

## 结构化 Chat

Browser Chat 使用 `/ws/chat`，并使用 `chat.attach`、`chat.send`、`chat.stop`、`chat.commands.list`、`chat.command` 和 `chat.detach`。Browser Token 仅出现在初始 attach 载荷中，不会转发给 Agent。Control Plane 验证 Session/Host 归属，然后通过现有且经过身份验证的 Agent 连接转发 Agent 命令。

- `chat.send` 包含 `client_message_id` 和文本。Runtime 分配规范的 Claude user UUID，将其作为 `claude_message_id` 公开，并用它关联检查点。`chat.send.accepted` 表示输入已写入，并不表示 Claude 已完成处理。
- `chat.stop` 写入官方中断控制请求。`chat.stop.accepted` 不会停止 Hub Session，也不会更改其 PID、模式、UUID 或运行状态。
- `chat.commands.list` 返回当前命令和模型目录。目录响应的作用域为单个请求，不会作为 ChatEvent 持久保存。不支持这些功能的旧端点会降级为空白命令 UI，而不会断开普通 Chat。
- `chat.command` 携带 `client_command_id`、经过验证的命令名和结构化参数。`chat.command.accepted` 仅确认已接受。最终结果以具有相同客户端命令 ID 的持久 `command_result` 事件送达。重复发送正在执行的命令会共享其结果；重复发送已完成的命令会返回缓存结果，而不会再次执行。
- `/model` 使用官方模型切换控制，并广播解析后的模型。`/usage` 使用官方用量快照；缺少速率限制数据时，不会将 token/成本总量表示为订阅限额。
- `/rewind` 要求真实的 user UUID 和明确确认。Runtime 会先执行文件 dry-run，再实际恢复，同时阻止新的对话轮次和并发 rewind。它仅恢复符合条件的文件；对话历史、Bash 更改和大多数 Subagent 编辑保持不变。
- Agent `chat.event` 是异步消息，其 `request_id` 必须为空。Control Plane 会在命令关联之前处理它，因此它不会消耗接受响应。
- 事件类型包括 `user_message`、`assistant_message`、`tool_call`、`tool_result`、`status_change`、`error`、`completed` 和 `command_result`。不公开思考过程和部分 token 事件。完成事件可能包含官方成本、token 和各模型用量。

Control Plane 为每个 Session 分配单调递增的 `sequence`，在广播前提交事件，对 `event_id` 去重，并拒绝以不同内容重复使用同一 ID。`chat.attach.after_sequence` 是不含该序号的游标。重放事件与 attach 前的待处理事件会先排序和去重，再进行实时投递。游标超过最新序号时，会请求重置并完整重放。序号在重连、模式切换、文件恢复和 Agent 重启后仍然保留；删除 Session 会删除其 ChatEvent。Browser 断开会清除待处理命令的归属，并且绝不会自动重新提交结果未知的命令。
