# Remote Claude Code Hub

**[English](README.md) | [简体中文](README.zh-CN.md)**

Remote Claude Code Hub 是一个用于管理远端 Linux 主机上 Claude Code 会话的 Web/PWA 平台。仓库目前包含**已完成的 Phase 6 结构化 Agent Chat**，支持 Terminal/Chat 互斥切换、Workspace 校验、ChatEvent 持久化重放和基于 tmux 的 Claude Code Session；同时包含 **Phase 7 生产部署资产**。完整 V1 多用户安全加固尚未完成。

产品与实施的权威基线见 [`docs/REMOTE_CLAUDE_CODE_HUB_V1.md`](docs/REMOTE_CLAUDE_CODE_HUB_V1.md)。

## 架构

- **前端：** React、TypeScript、Vite、PWA，提供 Host/Workspace/Session 管理、互斥的 xterm.js Terminal 与 Markdown Chat、工具详情、停止生成、resize、重放和重连。
- **Control Plane：** Go 模块化单体，持久化 Host/Workspace/Session、ChatEvent 序列与重放，提供管理 API、Agent 命令路由和重连对账。
- **Runtime Agent：** Go 模块，支持 WSS 传输、独立 SQLite、Workspace 白名单校验、tmux Terminal、官方 CLI NDJSON Chat 子进程、模式切换、命令幂等和按模式恢复。
- **协议：** 40 个语言无关的 JSON Schema，以及带版本号的 Terminal Binary Frame 规范。
- **Terminal PoC：** 保留独立的 direct-PTY 与 tmux Go 实现作为 Phase 3 验证证据；ADR-013 已选择 tmux 作为生产后端。

浏览器只连接 Control Plane。Runtime Agent 主动通过 WSS 建立连接。两个 SQLite 数据库相互独立，Runtime Agent 不访问 Control Plane 存储。

## 仓库结构

```text
remote-claude-code-hub/
├── frontend/          # Web/PWA 应用
├── control-plane/     # Control Plane Go 模块与 SQLite migrations
├── runtime-agent/     # Runtime Agent Go 模块与本地 SQLite migrations
├── poc/terminal/      # 独立的 direct-PTY 与 tmux Phase 3 PoC
├── protocol/          # JSON Schema 与协议测试样例
├── deploy/            # 生产 Nginx、systemd、Token 与备份资产
├── scripts/           # 仓库开发脚本
├── docs/              # 产品、架构与技术文档
└── .github/workflows/ # 持续集成
```

## 环境要求

- Node.js 22.12 或更高版本，以及 npm
- Go 1.23 或更高版本
- GNU Make

## 安装依赖

```sh
npm install
npm --prefix frontend install
go -C control-plane mod download
go -C runtime-agent mod download
go -C poc/terminal mod download
```

## 开发命令

```sh
make dev
make build
make test
make lint
make clean
```

未安装 Make 时，可使用等价的 `npm run dev|build|test|lint|clean` 命令。

## HTTP 与 Agent 端点

```text
GET  /health
GET  /api/v1/health
GET  /api/v1/hosts
GET  /api/v1/hosts/{host_id}
DELETE /api/v1/hosts/{host_id}?confirm=true
GET  /api/v1/hosts/{host_id}/workspaces
POST /api/v1/hosts/{host_id}/workspaces
GET  /api/v1/workspaces/{workspace_id}
DELETE /api/v1/workspaces/{workspace_id}
POST /api/v1/workspaces/{workspace_id}/validate
GET  /api/v1/sessions
POST /api/v1/sessions
GET  /api/v1/sessions/{session_id}
POST /api/v1/sessions/{session_id}/stop
POST /api/v1/sessions/{session_id}/restart
POST /api/v1/sessions/{session_id}/switch-mode
DELETE /api/v1/sessions/{session_id}
GET  /ws/agent
GET  /ws/terminal
GET  /ws/chat
```

`POST /api/v1/sessions` 只接受 `host_id`、`name` 和 `workspace_id`，不接受命令或任意 `working_directory`。Control Plane 会从已验证 Workspace 解析 Host 和规范化工作目录，生成 Session ID，并向 Agent 下发固定逻辑命令 `claude`。使用 `Idempotency-Key` 可以安全重试创建请求，避免生成重复 Session。

只有 Runtime Agent 停止且 Host 离线后才能删除 Host。对于仍有关联资源的 Host，未确认请求返回 `409 HOST_DELETE_CONFIRMATION_REQUIRED` 以及 Session/Workspace/ChatEvent 数量；`confirm=true` 在一个事务中删除 Host、其 Session 和 Workspace，并级联清理 Hub ChatEvent。Host 不存在时返回 204。该操作不会停止远端进程，也不会删除远端工作目录、Runtime Agent 记录、tmux Session 或 Claude 历史。Agent 重新连接后会再次注册 Host。

Runtime Agent 使用管理员配置的可执行文件、参数和环境变量，不接受任意 Shell 命令或单次请求的环境覆盖。

## 配置

示例文件：

- `frontend/.env.example`
- `control-plane/configs/config.example.yaml`
- `runtime-agent/configs/config.example.yaml`

使用本地配置运行：

```sh
go -C control-plane run ./cmd/server -config configs/config.yaml
go -C runtime-agent run ./cmd/agent -config configs/config.yaml
```

Control Plane 默认存储路径为 `./data/control-plane.db`。Agent 数据库默认为其 `runtime.data_dir` 下的 `agent.db`。Agent 认证使用 Control Plane 的 `agent_auth.token_file` 和 Runtime Agent 的 `security.token_file`，两个引导 Token 文件必须包含相同内容。Terminal 和 Chat 使用 `browser_auth.token_file` 中的 Browser Token，并且只在首条 attach 消息中提交。生产环境 Agent URL 必须使用 `wss://`；本地开发使用 `ws://` 时必须显式设置 `control_plane.allow_insecure: true`。

`data/` 下的本地配置、数据库和 Token 文件均被 Git 忽略。不得提交凭证或 Agent Token。生产部署还需要为 API 配置 Nginx Basic Auth、VPN 或 IP 白名单等外围保护，详见[生产部署与验收](docs/technical/production-deployment.md)。

## 协议验证

```sh
npm run test:protocol
```

验证器会编译全部 40 个 Schema，并校验正向和反向测试样例。详见 [Agent 协议](docs/technical/agent-protocol.md)与 [Session 生命周期](docs/technical/session-lifecycle.md)。

## 文档

- [架构概览](docs/architecture/overview.md)
- [模块设计](docs/architecture/module-design.md)
- [架构决策](docs/architecture/architecture-decisions.md)
- [数据库设计](docs/technical/database-design.md)
- [Session 生命周期](docs/technical/session-lifecycle.md)
- [Terminal 传输](docs/technical/terminal-transport.md)
- [Terminal PTY/tmux PoC](poc/terminal/README.md)
- [Runtime Host 工具安装与迁移](docs/technical/runtime-host-setup.md)
- [生产部署与验收](docs/technical/production-deployment.md)
- [开放问题](docs/architecture/open-questions.md)

## 当前阶段与后续工作

Phase 6 已完成：Terminal 和 Chat 共享一个 Hub Session、Host、Workspace 和 Claude UUID，但不会同时运行。模式切换会停止旧模式，并使用相同 UUID 恢复目标模式。结构化 Chat 支持 Markdown/GFM、工具调用与结果、多轮生成、停止生成、持久化重放，以及 Agent 重启后的显式恢复。Terminal tmux 恢复、Session 停止/删除历史语义和 Workspace 校验继续有效。

Phase 7 部署资产现已覆盖 Nginx HTTPS/WSS、systemd 安全加固、Token 生成与轮换、Agent 安装卸载，以及 WAL 安全的 SQLite 备份恢复。生产切换前必须按部署手册配置外围 API 鉴权并完成验收。真实域名与证书部署、完整用户身份、Session 所有权、独立凭证生命周期和性能加固仍是后续工作。
