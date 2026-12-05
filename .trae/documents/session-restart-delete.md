# Session 重启与删除生命周期

## Context

当前 `Stop` 会销毁 tmux，但前端仍允许打开或 Reconnect，最终由 Runtime Agent 返回 `SESSION_NOT_RUNNING`。双端也没有删除能力，导致已结束的测试记录不断累积。

用户已确认：
- stopped Session 可以基于同一 Session ID、Host 和工作目录重新启动 Claude Code。
- 所有状态的 Session 都可删除；运行中删除时先停止远端进程。
- 重启使用新进程、新 Terminal 输出流，不承诺恢复已销毁的历史画面。

## 生命周期约束

- Open：`running`；`unknown` 仅按现有逻辑尝试发现并接管仍存在的 tmux。
- Restart：`stopped`、`exited`、`failed`，执行 `stopped/exited/failed → creating → running`。
- Reconnect：仅用于已有运行体的 Browser/WebSocket 重连，不再伪装成进程重启。
- Delete：所有状态均可删除，但 Host/Agent 离线时保留记录并返回明确错误，不能只删除 Control Plane 记录。
- 删除成功不增加 `deleted` 运行状态；Session 记录被移除。Agent 本地 `command_records` 作为删除命令的幂等 tombstone 保留。

## 实施步骤

### 1. 协议与命令幂等

新增并注册 4 个 Schema 及正例：
- `session.restart` / `session.restart.accepted`
- `session.delete` / `session.deleted`

复用 `session.started` 通知重启后的 PID 和 running 状态。协议总数从 18 增至 22。

调整 Control Plane `Gateway.SendCommand` 和 Agent Service，使调用方传入 REST `Idempotency-Key` 对应的 request ID；Terminal attach 沿用 Browser 请求的 request ID。Runtime 新命令必须先查 `command_records` 再查 Session，保证删除后的同键重试仍返回原 `session.deleted` 结果。

关键文件：
- `protocol/session/`
- `protocol/examples/`
- `scripts/validate-protocol.mjs`
- `control-plane/internal/agent/service.go`
- `runtime-agent/internal/connection/websocket.go`

### 2. Runtime Agent 重启与删除

在现有 `commandMu` 下实现 `Restart`、`Delete`，复用 Create/Stop 的受控启动、进程等待和事件发送逻辑。

- `ResetForStart`：保留 ID、Workspace、目录和创建时间，清空旧 PID、exit code、exited_at，并进入 creating。
- Restart 先确保旧 tmux/Terminal stream 已关闭，再以相同命令和目录调用 `ProcessManager.Start`；成功后保存 accepted 命令结果并发送 `session.started`。
- Delete 对任意状态先执行停止；进程或 tmux 不存在视为已清理。等待旧 monitor 完成后关闭 Terminal，最后事务性删除 Session 并保存 Deleted 命令结果。
- 修改 `TmuxManager.Stop`：内存 map 缺失时先 `Attach` 按确定名称发现真实 tmux，再 kill；这样 Agent 重启后的 unknown Session 也能可靠删除。
- 保持旧 monitor 的 Session/PID 身份检查，验证延迟退出不会覆盖重启状态或误杀新 tmux。

关键文件：
- `runtime-agent/internal/session/manager.go`
- `runtime-agent/internal/session/store.go`
- `runtime-agent/internal/process/tmux_linux.go`
- `runtime-agent/internal/process/manager.go`（保持其他 ProcessManager 实现一致）

### 3. Control Plane REST 与状态持久化

新增：
- `POST /api/v1/sessions/{id}/restart`，成功返回 Session。
- `DELETE /api/v1/sessions/{id}`，成功返回 204；已不存在的 Session 也返回 204。

Restart 仅接受 stopped/exited/failed，校验 Host 在线，关闭旧 Browser attachment，重置启动字段并发送 `session.restart`；派发结果不确定时标记 unknown，不伪造 stopped。

Delete 校验 Host 在线并发送 `session.delete`，只有收到匹配的 `session.deleted` 后才删除 Control Plane 记录。状态冲突/离线返回 409，Agent 失败返回 502，超时返回 504，缺失重启目标返回 404。

关键文件：
- `control-plane/internal/session/manager.go`
- `control-plane/internal/session/store.go`
- `control-plane/internal/api/handler/session.go`
- `control-plane/internal/api/router.go`
- `control-plane/cmd/server/main.go`

### 4. Terminal 连接与新输出流

给 Terminal Gateway 增加 `CloseSession`，通过窄接口注入 Session Manager：
- Restart 前以非重试错误关闭旧 attachment，避免在 creating/restart 期间自动重连旧进程。
- Delete 后关闭所有同 Session Browser attachment，移除路由并拒绝迟到输出。

前端重启成功后创建新的 TerminalConnection（通过 Terminal revision/key），令 `lastSequence=0`。Runtime 重启前关闭旧 stream；新 stream 第一次 attach 使用 `after_sequence=0`，返回 `reset=true` 并清屏，输出序号重新从 1 开始。

关键文件：
- `control-plane/internal/terminal/gateway.go`
- `runtime-agent/internal/terminal/manager.go`
- `frontend/src/services/websocket/terminalConnection.ts`
- `frontend/src/components/terminal/TerminalPanel.tsx`

### 5. 前端统一操作

在 Session 状态工具中集中定义 `canOpen`、`canRestart`、`canDelete`，避免 Home、Sessions 和 Terminal 各自判断。

- stopped/exited/failed 显示 Restart，不再显示会失败的 Open/Reconnect。
- running/unknown 保持 Open；只有已有运行体时显示 Reconnect。
- 所有状态提供 Delete；运行中删除的确认文案明确“先停止远端 Claude，再删除双端记录”。
- Token 弹窗同时支持待 Open 和待 Restart 操作。
- Restart 成功后更新 Session 并打开新的 Terminal；Delete 成功后移除列表记录，若删除的是当前 Session 则 dispose Terminal 并返回 Sessions。
- 复用现有 Button、Dialog、Toast，不增加平行页面或虚假操作。

关键文件：
- `frontend/src/services/api/client.ts`（支持 restart、DELETE 204）
- `frontend/src/app/App.tsx`
- `frontend/src/features/home/HomePage.tsx`
- `frontend/src/features/sessions/SessionsPage.tsx`
- `frontend/src/features/sessions/sessionMeta.ts`
- `frontend/src/components/terminal/TerminalToolbar.tsx`

### 6. 文档

更新 V1 状态机、协议清单、Session 生命周期、模块设计和 Terminal Transport，明确 Stop、Reconnect、Restart、Delete 的不同语义，以及删除幂等 tombstone 和离线限制。

## 验证

1. 协议：22 个 Schema 与对应正例通过，非法状态和字段仍被拒绝。
2. Runtime 单测/Linux tmux 测试：重启清空旧退出字段、同键不重复启动、unknown 删除、真实 tmux 清理、删除后同键重放、旧 monitor 隔离。
3. Control Plane 测试：Restart 状态约束、Delete 离线保留、Agent ACK 后才删除、204 幂等、Browser attachment 关闭。
4. 前端测试：各状态按钮、Token 后续操作、重启新连接、删除成功/失败、DELETE 204。
5. 执行 `make build && make test && make lint`、双端 Linux race 测试和 `git diff --check`。
6. 在 `q@build` 用真实 Claude Code 验证：
   - Create → Stop → Restart，同 ID、不同 PID，新 Terminal 输入输出正常。
   - 删除运行中 Session 后 tmux 消失，双端 Session 行均删除。
   - 另一个 Browser 在删除后退出且不重连。
   - Agent 重启形成的 unknown Session 也能删除。
