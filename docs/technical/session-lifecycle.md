# Session 生命周期

## 创建

1. 客户端向 `/api/v1/sessions` 发送包含 `host_id`、`name` 和 `workspace_id` 的 POST 请求；任意 `working_directory` 输入都会被拒绝。
2. Control Plane 验证 Workspace 的归属和验证状态，解析其规范路径，并确认 Host 在线。可选的 `Idempotency-Key` 会在重试时返回现有 Session。
3. Control Plane 生成 `session_id` 和命令 `request_id`，然后在派发前将 Workspace 规范路径和 `creating` 状态持久保存。
4. Runtime Agent 验证固定的 `claude` 逻辑命令、环境限制和 Session 数量限制，并根据自身的规范路径、权限、符号链接、敏感路径和允许列表检查来验证 Workspace 路径。
5. Agent 在启动任何内容之前检查其持久化命令记录和现有 Session。重复请求返回已保存的接受结果。
6. Agent 在进程启动前生成初始 Claude UUID，并将其与 `mode=terminal` 一起随 Session 持久保存。Process Manager 使用 `--session-id <uuid>` 启动由管理员配置的可执行文件；任意客户端参数都会被拒绝。如果管理员参数会覆盖 Session 身份、恢复行为或结构化 I/O（`--session-id`、`--resume`、`--continue`、`--fork-session`、`-p/--print` 以及输入/输出格式选项），则会在启动时被拒绝。存储的 UUID 表示当前活动的 Claude 对话；当用户在 Claude Code 内恢复另一个对话时，该 UUID 可能会改变。
7. Agent 持久保存 `running` 状态，保存已接受的命令结果，返回 `session.create.accepted`，并发出包含进程 ID 和模式的 `session.started`。
8. Control Plane 验证 Host 归属，并将业务 Session 更新为 `running`。

进程启动前的失败会变为 `failed`。派发后的传输失败在创建期间会变为 `failed`，在停止期间会变为 `unknown`；它绝不会被视为远程进程已终止的证据。

## 并行 Session

每个 Session 都有独立的进程映射条目、工作目录、退出通知和状态记录。停止一个 Session 不会向另一个 Session 发送信号。配置的 `max_sessions` 限制本地活动 Session 的数量；超出限制的请求返回 `RESOURCE_LIMIT_EXCEEDED`。

## 停止

Control Plane 持久保存 `stopping` 状态并发送 `session.stop`。Agent 持久保存相同状态，仅向目标 Terminal tmux Session 或 Chat 进程组发送信号，使用请求上下文等待其完成通知，持久保存 `stopped` 状态，并返回 `session.stopped`。如果中断失败或宽限期到期，则使用强制终止。

重复的停止请求返回已保存的结果。处于终态的 Session 可通过 HTTP API 安全地再次停止。

## 重启

处于 `stopped`（已停止）、`exited`（已退出）或 `failed`（失败）状态的 Session 可以通过 `POST /api/v1/sessions/{id}/restart` 重新打开。Control Plane 首先通过 Agent 重新验证 Workspace，然后重置旧的进程和退出字段，关闭现有 Browser 挂接，并发送包含请求 ID 的 `session.restart`。Agent 重新验证存储的工作目录，并在启动替代进程之前安全地检查 Claude 历史。已有对话使用 `--resume <uuid>` 启动；没有 user/assistant 对话记录的 UUID 使用 `--session-id <uuid>` 启动。检查失败时不会启动进程。成功后，Agent 保存已接受的命令结果，并发出包含新进程 ID 的 `session.started`。

重启会在新进程中以持久保存的模式恢复同一个 Claude 任务。它绝不会生成替代 UUID，也不会使用 `--fork-session`。Terminal 创建序号从零开始的新流；Chat 保留其 Control Plane ChatEvent 历史和序号。Agent 重启不会自动恢复 Chat：活动 Chat 记录会变为 `failed`，需要执行此显式 Restart/Resume 操作。

## Terminal/Chat 模式切换

`POST /api/v1/sessions/{id}/switch-mode` 接受 `terminal` 或 `chat`，并支持 `Idempotency-Key`。Control Plane 和 Agent 重新验证 Workspace 归属/路径，关闭两类 Browser 挂接，并将切换与 Create/Stop/Restart/Delete/Attach 串行执行。相同模式的请求具有幂等性。

对于实际切换，Agent 会在停止任何内容之前检查活动 UUID 是否有持久化的对话记录。然后停止旧模式并等待确认退出，再启动目标模式。已有历史使用 `claude --resume <uuid>`；空对话使用 `claude --session-id <uuid>`，无需解析错误文本即可保留相同的 UUID。Terminal 在 tmux 中运行；Chat 作为直接启动的 CLI NDJSON 子进程运行。同一个 Hub Session 绝不会同时存在第二个并发进程。检查失败或旧进程停止结果不确定时，会保留旧模式而不启动目标进程；目标进程启动失败时，会将目标模式持久保存为 `failed`，且不会静默重启旧模式。

Terminal attach 可以恢复 `unknown` 状态的 tmux Session。Chat attach 仅验证已经运行的 Chat 进程。`chat.stop` 是停止生成操作，而不是此处的 Session 生命周期停止操作。

## 删除

`DELETE /api/v1/sessions/{id}` 接受任何 Session 状态。可选的 `delete_history=true` 查询参数还会删除绑定的 Claude UUID 历史；省略或设为 false 时保留历史。Control Plane 要求 Host 在线，并等待 `session.deleted` 后才删除其业务记录。如果远程进程处于活动状态，Agent 会停止 Terminal tmux Session 或 Chat 进程，并等待清理完成后再删除。不存在的进程视为已经清理。Control Plane 删除 Session 时会级联删除其 ChatEvent。

对于历史删除，Agent 会验证存储的规范 UUID，并且仅删除项目中携带该 `sessionId` 的 JSONL 记录；每个存在的 `cwd` 字段必须与 Session 工作目录匹配，而 `type=mode` 等仅含元数据的记录可以省略 `cwd`。它还会删除共享 `history.jsonl` 中同时匹配该 UUID 和项目的条目。文件缺失或条目已不存在均视为成功。项目目录、其他 UUID、工作目录、`.claude.json`、备份、设置和缓存绝不会被删除。符号链接、非普通文件、元数据冲突以及清理期间共享文件发生更改，都会按失败关闭策略处理。

只有在请求的历史清理成功后，Agent 才会在一个事务中删除本地 Session 行并存储包含 `history_deleted` 的删除命令结果。其 `command_records` 墓碑记录会保留，因此在 Session 行消失后，相同请求 ID 仍可重放 `session.deleted`。如果 Session 已不存在，Control Plane 也返回 204。如果 Host 离线或 Agent 失败，则保留 Control Plane 记录。如果停止进程后清理失败，Agent 会记录并发出 `stopped`，保留 Session，并允许重试相同的删除操作。

历史根目录依次取决于 `CLAUDE_CONFIG_DIR`、已配置的 `HOME/.claude`，然后是 Agent 的有效主目录。显式设置的 `CLAUDE_CONFIG_DIR` 和 `HOME` 覆盖值必须是绝对路径，以便每个 Session 都解析到相同的根目录。

共享历史使用同目录原子替换和变更检测。V1 不声称能与 Hub 控制范围之外的外部 Claude 进程实现完整的跨进程写锁。

## Host 元数据删除

`DELETE /api/v1/hosts/{host_id}` 不同于 Session 删除，绝不会联系 Runtime Agent。Host 必须离线且没有活动 Agent 连接；否则请求会因 `409 HOST_ONLINE` 而失败。请先停止 Runtime Agent，因为重连会再次注册同一个 Host。

如果 Host 拥有 Session 或 Workspace，未经确认的请求会返回 `409 HOST_DELETE_CONFIRMATION_REQUIRED`，并附带 Session、Workspace 和 ChatEvent 数量。`?confirm=true` 会在一个 Control Plane 事务中删除 Session、Workspace 和 Host；删除 Session 会级联删除 Hub ChatEvent。Host 不存在和重复删除均返回 204。

此操作仅删除 Hub 元数据。它不会停止远程进程或 tmux Session，也不会删除 Runtime Agent 记录、工作目录或 Claude JSONL/历史。标记为离线的 Host 可能仍有远程进程，因此确认对话框中的运行中 Session 数量是在提醒检查远程主机，而不是进程状态的证据。

## Chat 命令和文件检查点

Chat 使用 `--replay-user-messages` 和 `CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING=true` 启动。Runtime 分配写入每个 user 帧的 UUID，因此 Hub user 消息无需扫描 Claude 的私有转录文件即可识别官方文件检查点。重放文本的确认不会创建第二条 Hub user 事件。

模型和用量命令使用关联的控制请求，不会创建正在执行的模型对话轮次。文件恢复要求 Chat 进程处于空闲状态、具有规范的 user UUID，并获得明确确认。Runtime 在返回接受响应之前将恢复标记为进行中，拒绝新的对话轮次和并发 rewind，先执行 dry-run 再实际恢复，然后释放保护锁。Stop/Restart/SwitchMode 保留其现有的生命周期串行化；进程退出会结束待处理的控制请求，而不会启动替代进程或重试副作用。

文件检查点 API 不会回退对话上下文，也不涵盖任意 Bash 更改或大多数 Subagent 编辑。Control Plane 将 `command_result` 追加到同一事件流，并保留序号和 Claude UUID。重复发送已完成的客户端命令 ID 会获得其缓存结果，而不会再次恢复。Browser 断开会令待处理操作的结果变为未知，并且绝不会触发自动重新提交。

## 意外退出

Process Wait 记录真实的退出码。除非 Session 正在按预期停止，否则 Agent 会持久保存 `exited` 状态并发出 `session.exited`。Control Plane 记录进程 ID、退出码和退出时间戳。

## 重连核对

每次注册被接受后，Agent 都会发送包含所有本地 Session 的 `session.list.result`。Control Plane 更新匹配的 Host 所属记录。Agent 报告中缺少的活动 Control Plane 记录会变为 `unknown`，而不是 `stopped`。

Agent 重启会按模式规范化活动的本地记录。Terminal 记录变为 `unknown`；Terminal attach 会重新发现指定名称的 tmux Session，恢复窗格监控，持久保存 `running` 状态，并发出 `session.started`。如果 tmux Session 已不存在，attach 会失败，而不会虚构运行状态。活动 Chat 记录变为 `failed`，因为直接子进程句柄无法恢复；只有显式 Resume 才会启动一个替代 Chat 进程。无论采用哪条路径，Control Plane ChatEvent 重放仍然可用。

## 范围外

生产级 tmux 生命周期、结构化 Chat、Terminal/Chat 切换、有界重放、大小调整、重启后重新挂接、停止生成和 Workspace 允许列表强制执行均已实现。完整的用户身份、按用户划分的 Session 归属、生产级 TLS 加固和部署仍属于 第 7 阶段 的工作。
