# Phase 6：结构化 Agent Chat

## Context

Phase 5 已完成并提交（`ddcf96b`）。当前 Session 只有 tmux Web Terminal，无法提供可靠的 Assistant 消息、工具调用和结果视图。Phase 6 的目标是在**同一 Hub Session** 内增加结构化 Chat，同时保持 Workspace、Claude UUID、Stop/Restart/Delete 和 Terminal 恢复语义。

已在 `q@build` 使用 Claude Code 2.1.337 完成真实 PoC：

- `claude -p --output-format stream-json --verbose` 输出 NDJSON，包含 `system.init`、Assistant `text/tool_use`、`tool_result` 和最终 `result`。
- `--resume` 保留同一 Claude UUID并恢复上下文。
- `--input-format stream-json` 的持久进程可连续接收两轮消息，PID/UUID 不变。
- Go Runtime 可直接管理官方 CLI 子进程，无需引入 Node/Python SDK。
- 官方资料：[Agent SDK overview](https://platform.claude.com/docs/en/agent-sdk/overview)、[Streaming input](https://platform.claude.com/docs/en/agent-sdk/streaming-vs-single-mode)、[Streaming output](https://platform.claude.com/docs/en/agent-sdk/streaming-output)、[Sessions](https://platform.claude.com/docs/en/agent-sdk/sessions)。

已确认决策：**Terminal 与 Chat 不并发运行；切换时停止当前模式，再以相同 Claude UUID `--resume` 到目标模式。** 不解析 Terminal/TUI 文本，不展示 thinking/thinking_tokens，不进入 Phase 7。

## 1. 前置验证与现有竞争修复

1. 在隔离目录补做 CLI `control_request` interrupt PoC：验证 `control_response`、最终 `result`、下一轮输入；若不可靠则暂停 UI 实施并重新评估官方接口。
2. 修复 [process/manager.go](d:\workspace\tools\remote-claude-code-hub\runtime-agent\internal\process\manager.go) 与 `tmux_linux.go`：先从 map 删除匹配进程再关闭 Done，Start/Get 拒绝已结束句柄。
3. 修复 [session/manager.go](d:\workspace\tools\remote-claude-code-hub\runtime-agent\internal\session\manager.go) 的 `waitForExit/tracker`：按 PID/句柄/generation 校验，旧退出不得关闭新 Terminal、取消新 tracker 或覆盖新 PID 状态。
4. 用确定性交错测试覆盖“旧退出晚于新启动”和“Stop 后立即 Start”。

## 2. 协议、模式与持久化

### Session mode

- 双端 Session/Started/AgentState 增加 `mode=terminal|chat`，Create 继续默认 Terminal。
- Runtime 新增 `002_session_mode.sql`；Control Plane 新增 `003_chat.sql`，已有记录迁移为 `terminal`。
- Runtime `Restart` 按已持久化 mode 恢复；Agent 重启后 Terminal 走现有 unknown→tmux attach，活动 Chat 标记 failed，必须由用户显式 Resume。

### 显式模式切换

- Browser：`POST /api/v1/sessions/{id}/switch-mode`，Body `{"mode":"chat|terminal"}`，使用 Idempotency-Key。
- Agent：`session.switch_mode` / `session.switch_mode.accepted`，校验 Session ID、目标 mode、PID。
- `terminal.attach/chat.attach` 只建立订阅；异模式返回 `SESSION_MODE_MISMATCH`，自动重连不得产生进程副作用。
- 同 mode 切换幂等；running 异模式执行 `stopping(old)→creating(target)→running(target)`。旧进程停止结果不确定则 unknown 且不得启动第二个进程；新进程启动失败则 target mode + failed，不隐式回退。

### Chat 消息

新增 JSON Schema、正例、负例并注册 `validate-protocol.mjs`：

- Browser `/ws/chat`：`chat.attach/attached/send/send.accepted/stop/stop.accepted/event/detach/error`。
- Agent：`chat.attach/send/stop` 命令和异步 `chat.event`；异步事件不带 `request_id`。
- `chat.send.accepted` 只表示已写入 stdin，不等待回答完成；`chat.stop.accepted` 只表示 interrupt 已写入。
- `chat.stop` 是停止生成，不是 Session Stop。

ChatEvent 字段：`event_id/session_id/type/timestamp/payload`；Control Plane 持久化后增加每 Session 单调 `sequence`。V1 类型：`user_message/assistant_message/tool_call/tool_result/status_change/error/completed`。Assistant 使用完整 content block，不启用 partial/delta；result 文本不重复渲染。

## 3. Runtime Chat Adapter 与单进程生命周期

新增 `runtime-agent/internal/chat/`：

- `events.go`：Hub 内部事件，不暴露 Claude SDK 类型。
- `adapter.go`：有界 NDJSON 读取、stdout/stderr 分离、未知事件容错、损坏结构/UUID 不匹配报错；过滤 thinking，按 block 顺序映射 text/tool_use/tool_result/result。
- `session.go`：持久 stdin 写锁、单 generation 单 in-flight turn、事件 generation 校验、interrupt 关联、有界 stderr。
- Linux 进程实现：独立进程组与 `Pdeathsig`；Agent Close/异常退出不得留下 Chat 孤儿。非 Linux 仅返回 unsupported，不实施 Windows Agent。

修改 Runtime Session/Connection/Main：

- 抽取 mode-aware start/stop helper，Terminal 使用 tmux，Chat 使用直接子进程；SwitchMode 与 Create/Stop/Restart/Delete/Attach 共用操作锁。
- 切换前重新验证 Workspace；Terminal→Chat 先同步 registry 中最后活跃 UUID，Chat 以 NDJSON `session_id` 校验绑定，不运行 Terminal registry tracker。
- Chat 启动先落库 PID/running，再激活 stdout 回调；旧 generation 输出和退出全部丢弃。
- Stop/Delete 能清理 Chat；DeleteHistory 仍只针对当前 Claude UUID。Agent Close 只清 Chat，不破坏 tmux Terminal。
- `chat.send` 顺序：校验 generation/非 busy→写 stdin→发 user_message→accepted；completed 后同 PID 可继续下一轮。
- 配置拒绝管理员覆盖 `-p/--print/--input-format/--output-format`；capability 增加 `chat`。
- V1 不新增权限审批 UI，不启用全局 bypassPermissions；按 CLI 非交互权限语义展示拒绝/错误。

## 4. Control Plane Chat Gateway 与可靠 Replay

修改 Session model/store/manager、Agent service、Terminal Gateway、Router 和 server wiring；新增 `control-plane/internal/chat/`。

- `/ws/chat` 复用 `UpgradeBrowser`、Browser Token、Host/Session ownership；Token 不转发给 Agent。
- Agent 读取循环在 command correlation 前处理 `chat.event`，空 request_id 不进入 pending，避免事件抢占 accepted。
- `chat_events` 保存 `(session_id,sequence)`、唯一 `event_id`、type、JSON payload、timestamp，Session 删除级联清理 Hub ChatEvent。
- 上行事件先校验 Host/mode，再事务落库，后广播；重复 event_id 幂等，同 ID 不同内容拒绝。非 Chat mode 的迟到事件不得污染新流。
- attach 流程：注册未 ready peer→Agent 无副作用校验→读取 replay→发送 attached/replay→排序去重 pending→激活 live。
- `after_sequence` 为排他游标；超前游标 reset 后全量恢复。sequence 跨浏览器重连、模式切换、Agent 重启不归零。
- Stop/Restart/Delete/SwitchMode 关闭该 Session 的 Terminal 与 Chat browser peers；detach 只退订，不停止进程。
- V1 保证 Control Plane 已接收事件的持久化 replay，不宣称 Agent 硬崩溃瞬间 exactly-once，不新增离线 outbound journal。

## 5. 前端同一 Session 工作区

新增共享 `SessionWorkspace`、ChatConnection、`features/chat/` 和样式；修改 [App.tsx](d:\workspace\tools\remote-claude-code-hub\frontend\src\app\App.tsx)、TerminalPanel/Toolbar、API client。

- 保持 `AppView='terminal'` 表示已打开 Session，不新增平行 Chat 页面。
- 共享 Toolbar/全屏和 Chat/Terminal 页签；TerminalPanel 与 ChatPanel **互斥挂载**。
- 切换先 dispose 旧 WebSocket/取消重连，再调用 switch-mode；成功后按返回 Session.mode 挂载目标 Panel。迟到响应不得污染其他 Session。
- ChatConnection 复用 Terminal 的同源 URL、退避、stale socket 和 dispose 模式，但使用独立 JSON pending map、sequence/replay；断线的 send 不自动重放。
- 纯 reducer 处理 event_id 去重、sequence 缺口、Assistant block 顺序和 tool_use_id 配对；生成完成不等于 Session stopped。
- 使用 `react-markdown + remark-gfm`，禁 raw HTML；工具调用/结果用 details 折叠，Composer 固定底部，支持明暗主题和移动布局。
- Stop generating 仅发送 `chat.stop`；Toolbar Stop 继续停止整个 Session。
- 创建入口仍默认 Terminal；Resume/重连根据 Session.mode 打开正确视图。

## 6. 测试与真实验收

### 自动化

- Runtime：真实采集的 NDJSON fixtures、完整/多块/工具事件、thinking 过滤、非法/超长输入、两轮同 PID、interrupt、generation、进程竞争、双向切换、Stop/Delete、Agent Close 无孤儿。
- Control Plane：migration、事件唯一/连续 sequence、跨 Host/mode 拒绝、correlation 交错、Token/Origin、replay+live 无缺口、断线重连、统一 close。
- Frontend：ChatConnection、reducer、Markdown 安全、工具配对、模式切换 dispose 顺序、Stop generating 与 Session Stop 分离；保留 Terminal/Workspace 全部测试。
- 执行根目录 build/test/lint，两个 Go 模块在 Linux 运行全量 test/race/vet。

### `q@build` 真实验收

保持现有 `5176` 预览不中断，先用独立数据库、端口和 tmux socket验收：

1. Terminal→Chat：旧 tmux/PID 消失，新 Chat PID 不同、UUID 相同，无并发进程。
2. 两轮对话与 Markdown：同 PID/UUID，accepted 早于 completed，无 thinking。
3. Workspace 内只读工具调用：tool_call/tool_result/Assistant 顺序及折叠正确。
4. 刷新/断网/模式切换：ChatEvent replay 无重复、乱序或 sequence 归零。
5. Stop generating：PID/mode/UUID/Session running 不变，下一轮可继续；Session Stop 才停止进程。
6. Chat→Terminal→Chat：历史保留、无旧事件覆盖新状态、无 Chat 孤儿。
7. Agent 优雅/强制重启：Chat 不自动重启且无可恢复旧句柄，显式 Resume 只产生一个新进程；Terminal tmux 接管不回归。
8. Stop/Delete：保留或删除 Claude 历史语义不变，Hub chat_events 随 Session 清理。

通过后更新 ADR-014、协议/架构/生命周期/README 和 open questions；不主动提交，等待用户确认。
