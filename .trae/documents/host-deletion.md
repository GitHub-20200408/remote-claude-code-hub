# Host 安全删除实施计划

## Context

当前 Host 由 Runtime Agent 按 `agent_id` 自动注册，同一台机器可存在多个 Agent ID。系统只有 Host 查询和 Add Host 说明，没有删除能力。用户要求增加删除，并明确选择：**仅离线可删除**；关联 Session/Workspace 必须在确认框中展示，删除只清理 Hub 元数据，不宣称停止远端进程或删除 Claude 历史。

## 删除规则

- 在线 Host 禁止删除，前端禁用按钮并提示先停止 Runtime Agent；后端仍强制校验。
- 数据库状态为 offline 但 Manager 仍有活动连接时，同样返回 `HOST_ONLINE`，采用 fail-closed。
- 离线 Host 删除前显示所有状态的 Session、Workspace 数量；运行中 Session 额外提示离线状态可能不代表远端真实进程状态。
- 确认后在一个 SQLite 事务中删除 Sessions → Workspaces → Host；ChatEvents 由现有 `ON DELETE CASCADE` 清理，无需 migration。
- 不删除远端工作目录、Runtime 本地记录、远端进程/tmux 或 Claude JSONL/history。Agent 若重新连接会重新注册，因此提示用户先停止 Agent。
- Host 不存在或重复删除返回 204，保持幂等。

## 实施步骤

### 1. Control Plane 领域逻辑与在线状态

关键文件：

- `control-plane/internal/host/manager.go`
- `control-plane/internal/host/manager_test.go`
- `control-plane/cmd/server/main.go`

增加 `host.APIError`、`DeletionSummary` 和 `Manager.Delete`。删除全程持有现有 `m.mu`，事务内重新读取 Host，检查 DB status 和 `connections[agentID]`；统计 Session、Workspace、ChatEvent。有关联但未确认时返回 `409 HOST_DELETE_CONFIRMATION_REQUIRED` 和统计；确认后按顺序删除并提交。事务内只使用 `tx`，避免单连接 SQLite 自我阻塞。任一步失败完整回滚，两个 Host 的数据互不影响。

增加启动时 `MarkAllOffline`，在 Control Plane 接受新 Agent 连接前修正上一次进程退出遗留的 online 状态；新注册和心跳仍按现有 connection generation 规则工作。

### 2. HTTP API

关键文件：

- `control-plane/internal/api/handler/host.go`
- `control-plane/internal/api/router.go`
- `control-plane/internal/api/hosts_test.go`

注册：

```text
DELETE /api/v1/hosts/{host_id}?confirm=true
```

行为：非法 confirm 返回 400；在线/活动连接返回 409；有关联未确认返回 409 和计数；确认成功或 Host 不存在返回空 204。沿用现有 APIError JSON 风格，不增加 WebSocket 协议消息或数据库请求记录。

### 3. 前端删除入口与确认

关键文件：

- `frontend/src/services/api/client.ts`
- `frontend/src/features/hosts/HostsPage.tsx`
- `frontend/src/app/App.tsx`
- `frontend/src/styles/index.css`
- 对应测试

`deleteHost` 使用编码后的 Host ID、`confirm=true`、DELETE 和 Idempotency-Key。HostsPage 每行增加删除按钮：在线禁用并说明原因；离线可用；删除中防重复提交。

App 打开 Dialog 时调用现有 `listWorkspaces(host.id)` 获取真实 Workspace 数，Session 从已加载列表统计所有状态。加载中或加载失败禁止确认，忽略关闭 Dialog 后的迟到响应。Dialog 明确删除数量、Hub ChatEvents 会一并删除、远端目录/进程/Claude 历史不会清理由此操作清理。

成功后过滤 hosts、sessions、workspaces 及 previous refs；若当前选中 Session 属于目标 Host，清理 selectedID/activeToken 并退出其工作区。失败保留列表、Dialog 和选择状态，显示真实错误。

### 4. 文档

更新 README API/配置说明、`docs/technical/database-design.md` 与 `docs/technical/session-lifecycle.md`，记录离线限制、事务顺序、ChatEvent 级联、远端副作用边界和 Agent 重连重新注册行为。

## 验证

1. Host Manager：在线、假离线但有连接、未确认计数、确认删除、ChatEvent 级联、事务回滚、双 Host 隔离、重复删除、启动 MarkAllOffline。
2. API：400/409/204、错误响应计数、删除后 Get 404、重复 DELETE 204。
3. 前端：在线按钮禁用、Workspace 加载/失败 gating、确认 pending、成功后关联状态与选中 Session 清理、Client URL/Header。
4. 运行 Control Plane 全量普通/race/vet/build、前端全量测试/build/lint。
5. 真实浏览器 E2E：在线 Host 不可删；临时 Agent 离线后确认关联数量并删除；验证 Host/Session/Workspace/ChatEvent 清理、远端测试目录保留、正式 Host 不受影响；更新 `http://127.0.0.1:5176` 预览。不主动提交代码。
