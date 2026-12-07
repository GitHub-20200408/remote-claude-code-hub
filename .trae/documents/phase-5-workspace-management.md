# Phase 5：Workspace 管理实施计划

## Context

Phase 4 已完成并提交。当前 Session 仍允许前端直接填写任意 `working_directory`，Runtime 的 `allowed_directories` 尚未接入，Control Plane 也没有 Workspace 元数据、API 和页面。按照 V1 Phase 5，需要让 Workspace 成为 Host 下受验证、可复用的项目目录，并以它作为新 Session 的唯一目录来源，阻止未授权路径。仅实施 Phase 5，不进入 Agent Chat，不主动提交代码。

已确认决策：空白名单拒绝所有 Workspace/Session 创建与恢复；软链解析后的真实路径必须仍在白名单内；被 Session 引用的 Workspace 禁止删除且绝不删除远端目录。

## 1. 协议与数据模型

- 在 `protocol/workspace/` 增加 `validate`、`validate.result`、`list`、`list.result` Schema、正例和负例，并接入 `scripts/validate-protocol.mjs`。`workspace.list.result` 返回 Agent 配置的白名单根，不提供递归目录浏览。
- Control Plane 新增 `002_workspaces.sql`：`id/host_id/name/path/created_at/updated_at/last_validated_at/last_validation_error`，Host 与规范化后的 path 建唯一约束和查询索引。`last_used_at` 由关联 Sessions 的最近更新时间推导，不重复存储。
- Workspace 的 `path` 保存 Agent 返回的 canonical path。新 Session 必须提供 `workspace_id`，由 Control Plane 解析 Host 和 path；响应仍保留 `workspace_id/working_directory`。不为旧 Session 做 Workspace 数据回填或旧创建请求兼容。

## 2. Runtime Agent 目录验证与消息

- 新增 `runtime-agent/internal/workspace/validator.go`，集中实现：绝对路径与 `filepath.Clean`、`EvalSymlinks`、基于 `filepath.Rel` 的目录包含判断、敏感系统目录拒绝、目录存在性以及当前 Agent 用户的读/写/进入权限检查。
- 白名单根同样规范化；空列表或解析失败均失败关闭。允许软链，但只有最终目标仍位于白名单内才通过。该机制只限制 Session cwd，不宣称是文件系统沙箱。
- 在 `runtime-agent/internal/connection/websocket.go` 接入 `workspace.validate/list`，复用现有 envelope、request_id 和错误响应；成功结果返回 canonical path，白名单列表只暴露管理员配置的根目录。
- 在 `runtime-agent/internal/session/manager.go` 的 Create 和 Restart 启动 tmux前再次调用同一 Validator，替换目前仅 `os.Stat` 的 `validateCreate`；失败时不得创建 tmux或把 Session 标记为 running。
- 在 `runtime-agent/internal/config/config.go`、`cmd/agent/main.go` 和示例 YAML 接入 Validator，补充空列表、非法根和真实目录测试。

## 3. Control Plane API 与 Session 集成

- 新增 `control-plane/internal/workspace/{model,store,manager}.go`，复用现有 SQLite、UTC、幂等和 `agent.Service.SendCommand` 模式。Agent 独占文件系统裁决，Control Plane 负责 Host 归属、元数据和持久化验证状态。
- 在 `control-plane/internal/api/handler` 与 `api/router.go` 实现：
  - `GET/POST /api/v1/hosts/{host_id}/workspaces`
  - `GET /api/v1/workspaces/{workspace_id}`
  - `DELETE /api/v1/workspaces/{workspace_id}`
  - `POST /api/v1/workspaces/{workspace_id}/validate`
- 添加前必须经 Agent 验证成功；重验持久化最新状态/错误。Host 离线返回可重试错误，不能伪造验证成功。任何状态 Session 引用时删除均返回 409，且只删除元数据，不触碰远端目录。
- 修改 `control-plane/internal/session/manager.go`：Create 根据 Workspace 注入 Host/path，Restart 先解析并重新验证 Workspace，再发送现有受控命令；不允许请求直接覆盖 Host 或 working_directory。

## 4. 前端 Workspace 页面与 Session 选择

- 扩展 `frontend/src/services/api/client.ts` 的 Workspace 类型及按 Host list/create/get/delete/validate 调用；`CreateSessionRequest` 改为提交 `workspace_id`。
- 启用 `Sidebar.tsx` 的 Workspaces 导航，在 `App.tsx` 接入资源加载、页面、添加/重验/删除状态和 Toast。
- 新增 `features/workspaces/WorkspacesPage.tsx` 与创建弹窗：按 Host 展示名称、canonical path、验证状态、最近使用，提供页内 Add Workspace、重新验证和删除；复用现有记录列表、EmptyState、Dialog 和删除确认模式。
- 修改 `NewSessionDialog.tsx`：先选 Host，再加载该 Host 的 Workspace，只能选择验证有效的条目，移除任意目录文本输入。Home/Sessions 页内创建入口保持不变。
- 补充 Vitest/API/页面测试和必要样式，不实现递归目录浏览器。

## 5. 验证

1. 协议 AJV 正反例；Agent Validator 表驱动测试：空白名单、相对路径、`..`、同级前缀混淆、文件/不存在目录、权限不足、敏感目录、软链入/出白名单。
2. Control Plane Store/API/Session 测试：迁移重开、Host 错配、离线、验证状态、删除引用 409、Create/Restart 使用 Workspace canonical path、越权时无进程/tmux。
3. Runtime 全量 `test`、`test -race`、`vet`；前端 `build`、`test`、`lint`。
4. 在 `q@build` 使用全新隔离数据库和显式白名单验证真实 Workspace CRUD、路径攻击、Agent 重启，以及真实 Claude Code 的 Workspace 创建、停止、恢复。
5. 真实浏览器验证 Workspaces 添加/重验/删除、Host 过滤选择、无有效 Workspace 时禁止创建，以及越权目录的错误展示和页面刷新。
