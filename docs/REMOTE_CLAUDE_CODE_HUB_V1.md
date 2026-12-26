# Remote Claude Code Hub

## V1 产品需求与技术实施说明

> 本文档是 Remote Claude Code Hub V1 的项目实施基准文档，供 Claude Code 直接读取并据此初始化项目、编写代码、执行测试和持续完善文档。
>
> **项目代号：** Remote Claude Code Hub\
> **版本：** V1.0\
> **文档状态：** V1 实施基线\
> **主要语言：** TypeScript、Go\
> **目标平台：** Web/PWA + Linux Runtime Host

***

# 0. 给 Claude Code 的执行指令

你现在作为本项目的技术负责人和核心开发工程师，负责从零开始实现 Remote Claude Code Hub。

请严格遵循本文档中的产品范围、技术选型和架构约束。

## 0.1 工作原则

1. 首先检查当前仓库状态，不要覆盖已有文件或已有实现。
2. 按照本文档确定的 Monorepo 结构组织代码。
3. 优先完成可运行、可测试的基础功能，不要一开始就实现所有复杂功能。
4. 前后端、Control Plane 和 Runtime Agent 必须保持模块边界清晰。
5. Control Plane 与 Runtime Agent 之间只能通过公开、语言无关的协议通信。
6. 不允许将 Go 内部结构体直接作为跨模块通信协议。
7. 所有重要功能都需要提供测试。
8. 每个开发阶段完成后，更新对应文档。
9. 不要为了未来可能的需求提前引入复杂架构。
10. 不要自行扩大 V1 的功能范围。

## 0.2 执行方式

按照以下顺序推进：

- Phase 0：项目初始化和基础工程结构。
- Phase 1：通信协议和 Runtime Agent 连接。
- Phase 2：Host 管理和 Session 生命周期。
- Phase 3：Terminal 和 PTY/tmux 技术验证。
- Phase 4：Web 前端和 Terminal 交互。
- Phase 5：Workspace 管理。
- Phase 6：基础 Agent Chat 能力评估与实现。
- Phase 7：安全加固、集成测试和部署。

**不要一次性生成整个项目的所有代码。**

每个阶段都应该先制定任务清单，完成实现、测试和文档更新，再进入下一个阶段。

如果遇到本文档尚未明确的技术问题：

- 优先选择简单、可维护的实现。
- 不要擅自改变已确定的架构。
- 对影响架构的决定建立 ADR。
- 对不确定的底层技术先编写 PoC 验证。
- 将无法确定的问题记录到 `docs/architecture/open-questions.md`。

***

# 1. 项目概述

## 1.1 项目背景

Claude Code 是一个运行在终端环境中的 AI 编程 Agent。

在实际开发中，用户可能需要在多台远端 Linux 服务器上运行 Claude Code，并从不同设备访问这些远端开发环境。

传统 SSH 使用方式存在一些问题：

- 多台服务器之间缺少统一的 Session 管理。
- 浏览器和移动设备访问不够方便。
- SSH 连接断开后，终端会话管理不够统一。
- 多个 Claude Code Session 难以集中管理。
- 缺少统一的 Web Terminal 和 Agent Chat 入口。
- 缺少远端 Host、Workspace 和 Session 的统一管理界面。

因此，需要开发一个统一的远程 Claude Code 管理平台。

## 1.2 产品定位

Remote Claude Code Hub 是一个基于 Web 的远程 AI 编程 Agent 管理平台。

用户通过 Web/PWA 访问 Control Plane，由 Control Plane 统一管理多台远端 Linux Runtime Host。

每台 Runtime Host 运行一个 Runtime Agent，负责管理本机 Claude Code CLI 进程、Session 和终端。

用户可以通过浏览器完成：

- 管理多台远端服务器。
- 创建和管理 Claude Code Session。
- 使用 Web Terminal 与 Claude Code 交互。
- 在浏览器断开后继续运行远端 Session。
- 重新连接已有 Session。
- 管理远端项目目录。
- 查看 Session 状态和基础运行信息。

## 1.3 V1 核心目标

V1 首先解决一个核心问题：

**让用户能够通过一个 Web 平台，稳定地管理和使用多台远端 Linux 服务器上的 Claude Code CLI。**

V1 不追求复杂的 Agent 编排，也不追求完整的远程文件系统能力。

优先保证：

1. 多 Host 管理。
2. 多 Session 管理。
3. 远端进程持续运行。
4. 浏览器断开后 Session 不退出。
5. Session 重连和有限终端输出恢复。
6. Web Terminal 交互体验。
7. 基础 Workspace 管理。
8. 系统稳定性和安全性。

***

# 2. V1 功能范围

## 2.1 必须实现

### Host 管理

- 添加 Runtime Host。
- Runtime Agent 主动注册到 Control Plane。
- 查看 Host 在线/离线状态。
- 查看 Agent 版本。
- 查看操作系统和架构。
- 查看最近心跳时间。
- 查看基础资源使用情况。
- 支持 Agent 认证和 Token 撤销。

### Session 管理

- 创建 Claude Code Session。
- 查看 Session 列表。
- 查看 Session 状态。
- 停止 Session。
- 查询 Session 运行信息。
- Session 与 Host 关联。
- Session 与 Workspace 关联。
- 支持多个 Session 并行运行。
- 浏览器断开不影响 Session 生命周期。
- 支持重新连接已有 Session。

### Web Terminal

- 使用 xterm.js 实现浏览器终端。
- 支持键盘输入。
- 支持终端输出。
- 支持终端尺寸调整。
- 支持 ANSI 颜色和常见终端控制序列。
- 支持断线重连。
- 支持有限终端输出缓存。
- 不同 Session 之间终端数据必须隔离。

### Workspace 管理

- 添加远端项目目录。
- 验证目录是否存在。
- 验证目录访问权限。
- 查看 Workspace 列表。
- 创建 Session 时选择 Workspace。
- 限制 Session 的工作目录范围。

### Agent Chat

Agent Chat 是目标能力，但不能假设 Claude Code CLI 的终端输出天然等价于结构化 Agent 事件。

需要先评估 Claude Code 官方支持的 CLI、SDK 或其他稳定接口。

优先验证能否获得：

- 用户输入。
- Agent 消息。
- 工具调用。
- 工具执行结果。
- 当前执行状态。
- 错误信息。
- Session 结束事件。

如果无法稳定获得结构化事件，V1 应优先交付可靠的 Web Terminal，不要通过不稳定的终端文本解析伪造完整 Chat 能力。

***

## 2.2 V1 暂不实现

以下功能不纳入 V1：

- Windows Runtime Agent。
- 本地 Windows 文件系统挂载到远端 Linux。
- SMB、SSHFS、NFS。
- 完整 Shared / Isolated / Filtered Workspace。
- Workspace Security Gateway 完整实现。
- MCP Tool Bridge。
- Docker 或 QEMU Sandbox。
- 多 Agent 协同。
- 复杂 Agent 编排。
- 跨设备文件系统访问。
- 自定义模型推理服务接入。

这些能力可以进入后续版本规划。

***

# 3. 技术选型

| 模块            | 技术                         | 说明               |
| :------------ | :------------------------- | :--------------- |
| 前端            | TypeScript                 | 类型系统             |
| 前端框架          | React                      | UI 框架            |
| 构建工具          | Vite                       | 前端构建             |
| Web 应用        | PWA                        | 支持桌面和移动设备访问      |
| Terminal      | xterm.js                   | 浏览器终端            |
| 后端            | Go                         | Control Plane    |
| Runtime Agent | Go                         | 远端进程和 Session 管理 |
| 数据库           | SQLite                     | V1 持久化           |
| 实时通信          | WebSocket                  | 双向通信             |
| 安全传输          | HTTPS/WSS                  | TLS 加密           |
| 通信协议          | JSON Schema + Binary Frame | 语言无关             |
| 远端平台          | Linux                      | V1 Runtime Host  |
| 进程管理          | Linux Process / PTY        | 需要进一步 PoC 验证     |

## 3.1 Go 作为主要后端语言的原因

V1 的核心任务包括：

- HTTP API。
- WebSocket。
- 并发连接管理。
- 远端 Agent 管理。
- Session 生命周期。
- Linux 进程管理。
- PTY 数据转发。
- SQLite 数据持久化。

Go 能够满足这些需求，同时降低系统开发和维护复杂度。

V1 不引入 Rust/C++ 作为主要开发语言。

未来如果需要更复杂的底层系统能力，可以独立替换 Runtime Agent，但必须保持协议兼容。

## 3.2 模块化单体

Control Plane 采用 Go 模块化单体架构。

V1 不拆分微服务，不引入 Kubernetes，不引入消息队列。

Control Plane 和 Runtime Agent 是两个独立 Go Module。

***

# 4. 总体系统架构

## 4.1 架构图

```
                   Browser / PWA
                         |
                  HTTPS / WSS
                         |
                         v
              +----------------------+
              |     Control Plane    |
              |----------------------|
              | HTTP API             |
              | Authentication       |
              | Host Manager         |
              | Agent Manager        |
              | Session Manager      |
              | Workspace Manager    |
              | Terminal Gateway     |
              | Event Manager        |
              | Audit Manager        |
              | SQLite               |
              +----------------------+
                         ^
                         |
                 WSS Long Connection
                         |
              +----------------------+
              |    Runtime Agent     |
              |----------------------|
              | Agent Lifecycle      |
              | Connection Manager   |
              | Session Manager      |
              | Process Manager      |
              | PTY Manager          |
              | Workspace Validator  |
              +----------------------+
                         |
                         v
                 Claude Code CLI
                         |
                         v
                    Linux PTY
```

## 4.2 通信原则

1. Browser 只连接 Control Plane。
2. Runtime Agent 主动连接 Control Plane。
3. Control Plane 不直接连接远端 Runtime Host 的公网端口。
4. Agent 和 Control Plane 之间使用 WSS。
5. Agent 不访问 Control Plane 数据库。
6. Agent 不直接向 Browser 提供服务。
7. 所有 Session 控制都通过 Control Plane 完成。

## 4.3 Agent 主动连接

Runtime Agent 启动后，主动建立：

```
wss://control-plane.example.com/ws/agent
```

优点：

- 远端 Linux Host 不需要开放公网入站端口。
- Control Plane 可以通过已有连接向 Agent 下发命令。
- 支持多台 Agent 同时在线。
- 简化远端服务器部署。

每个 Agent 保持一条逻辑上的长连接。

***

# 5. Monorepo 目录结构

项目使用 Monorepo。

根目录：

```
remote-claude-code-hub/
├── frontend/
├── control-plane/
├── runtime-agent/
├── protocol/
├── deploy/
├── scripts/
├── docs/
├── .github/
├── .gitignore
├── Makefile
├── README.md
└── LICENSE
```

## 5.1 Frontend

```
frontend/
├── public/
│   ├── icons/
│   ├── favicon.ico
│   └── manifest.webmanifest
├── src/
│   ├── app/
│   │   ├── App.tsx
│   │   ├── router.tsx
│   │   └── providers/
│   ├── assets/
│   ├── components/
│   │   ├── ui/
│   │   ├── layout/
│   │   ├── terminal/
│   │   └── common/
│   ├── features/
│   │   ├── auth/
│   │   ├── hosts/
│   │   ├── workspaces/
│   │   ├── sessions/
│   │   └── chat/
│   ├── hooks/
│   ├── services/
│   │   ├── api/
│   │   └── websocket/
│   ├── stores/
│   ├── types/
│   ├── utils/
│   └── styles/
├── index.html
├── package.json
├── tsconfig.json
├── vite.config.ts
└── .env.example
```

Frontend 使用 Feature-based 组织方式。

功能模块之间尽量避免直接依赖内部实现。

## 5.2 Control Plane

```
control-plane/
├── cmd/
│   └── server/
│       └── main.go
├── internal/
│   ├── api/
│   │   ├── handler/
│   │   ├── middleware/
│   │   └── router.go
│   ├── auth/
│   ├── host/
│   ├── agent/
│   ├── session/
│   ├── workspace/
│   ├── terminal/
│   ├── event/
│   ├── audit/
│   ├── websocket/
│   ├── storage/
│   │   ├── sqlite/
│   │   └── migrations/
│   └── config/
├── pkg/
│   └── logger/
├── configs/
│   └── config.example.yaml
├── go.mod
├── go.sum
└── Makefile
```

模块职责：

| 模块        | 职责                  |
| :-------- | :------------------ |
| api       | HTTP API 和请求处理      |
| auth      | 用户认证和 Token         |
| host      | Runtime Host 管理     |
| agent     | Agent 注册、认证、心跳、指令分发 |
| session   | Session 业务生命周期      |
| workspace | Workspace 管理        |
| terminal  | Terminal 数据转发       |
| event     | 事件分发                |
| audit     | 操作审计                |
| websocket | WebSocket 连接基础设施    |
| storage   | SQLite 和数据库迁移       |
| config    | 配置加载                |

注意：

`agent` 与 `websocket` 必须分离。

- websocket 负责连接、读写、断开和基础连接管理。
- agent 负责 Agent 注册、认证、心跳和业务指令。

## 5.3 Runtime Agent

```
runtime-agent/
├── cmd/
│   └── agent/
│       └── main.go
├── internal/
│   ├── agent/
│   │   ├── register.go
│   │   ├── heartbeat.go
│   │   └── lifecycle.go
│   ├── connection/
│   │   ├── websocket.go
│   │   ├── reconnect.go
│   │   └── transport.go
│   ├── session/
│   │   ├── manager.go
│   │   ├── lifecycle.go
│   │   ├── recovery.go
│   │   └── state.go
│   ├── process/
│   │   ├── manager.go
│   │   └── command.go
│   ├── pty/
│   │   ├── manager.go
│   │   ├── reader.go
│   │   └── writer.go
│   ├── terminal/
│   │   ├── input.go
│   │   ├── output.go
│   │   └── resize.go
│   ├── workspace/
│   │   └── validator.go
│   ├── heartbeat/
│   │   └── monitor.go
│   ├── storage/
│   └── config/
│       └── config.go
├── configs/
│   └── config.example.yaml
├── deploy/
│   └── systemd/
│       └── remote-claude-agent.service
├── go.mod
├── go.sum
└── Makefile
```

模块职责：

- Session Manager：业务 Session 生命周期、状态和恢复。
- Process Manager：Claude Code CLI 进程管理。
- PTY Manager：Linux PTY 创建、读写、尺寸调整。
- Connection Manager：Agent 与 Control Plane 的 WSS 长连接。
- Agent Lifecycle：注册、心跳和整体生命周期。
- Workspace Validator：工作目录权限和合法性验证。
- Storage：Agent 本地 Session 和命令记录持久化。

模块之间通过接口交互。

Session Manager 不直接处理 WebSocket。

PTY Manager 不直接访问 Control Plane 数据库。

## 5.4 Protocol

```
protocol/
├── README.md
├── VERSION
├── common/
│   ├── envelope.schema.json
│   ├── error.schema.json
│   └── capability.schema.json
├── agent/
│   ├── register.schema.json
│   ├── registered.schema.json
│   ├── heartbeat.schema.json
│   └── heartbeat-ack.schema.json
├── command/
│   ├── command.schema.json
│   └── command-result.schema.json
├── session/
│   ├── create.schema.json
│   ├── create-accepted.schema.json
│   ├── stop.schema.json
│   ├── state.schema.json
│   ├── exited.schema.json
│   └── list.schema.json
├── terminal/
│   ├── attach.schema.json
│   ├── input.schema.json
│   ├── output.schema.json
│   ├── resize.schema.json
│   └── binary-frame.md
├── workspace/
│   ├── validate.schema.json
│   └── list.schema.json
├── examples/
└── tests/
    ├── valid/
    └── invalid/
```

Protocol 不依赖任何具体编程语言。

JSON Schema 是协议定义的权威来源。

Go 和 TypeScript 可以根据协议生成类型，但不能反过来让 Go 结构体成为协议定义。

## 5.5 Deploy

```
deploy/
├── docker/
│   ├── Dockerfile.control-plane
│   └── docker-compose.yml
├── systemd/
│   └── remote-claude-agent.service
├── nginx/
│   └── remote-claude-hub.conf
└── scripts/
    ├── install-agent.sh
    └── uninstall-agent.sh
```

## 5.6 Docs

```
docs/
├── product/
│   ├── product-requirements.md
│   └── roadmap.md
├── architecture/
│   ├── overview.md
│   ├── module-design.md
│   ├── architecture-decisions.md
│   └── open-questions.md
├── technical/
│   ├── database-design.md
│   ├── agent-protocol.md
│   ├── session-lifecycle.md
│   ├── terminal-design.md
│   └── security-design.md
├── ui/
│   ├── design-system.md
│   └── page-design.md
└── deployment/
    └── deployment-guide.md
```

***

# 6. 模块依赖原则

必须遵循以下依赖关系：

```
Frontend
   |
   v
Control Plane API
   |
   v
Control Plane Business Modules
   |
   v
Protocol
   ^
   |
Runtime Agent Business Modules
   |
   v
Linux Process / PTY
```

具体要求：

1. Frontend 只依赖 Control Plane API 和协议定义。
2. Control Plane 不依赖 Runtime Agent 内部实现。
3. Runtime Agent 不访问 Control Plane 数据库。
4. Protocol 不依赖 Go、Rust、C++ 或 TypeScript。
5. Frontend 不直接连接 Runtime Agent。
6. Session 业务模型与进程实现分离。
7. Workspace 业务模型与 Linux 文件系统操作分离。
8. Terminal Gateway 与 Agent 连接管理分离。

***

# 7. Control Plane 与 Runtime Agent 通信协议

## 7.1 基础原则

- 使用 WebSocket Secure（WSS）。
- 控制消息采用 JSON。
- 终端数据采用 WebSocket Binary Frame。
- 所有控制消息采用统一 Envelope。
- 请求和响应通过 request\_id 关联。
- 消息通过 message\_id 唯一标识。
- Agent 支持重连。
- 命令处理支持幂等。
- 未知消息类型不能导致连接崩溃。

## 7.2 JSON 消息 Envelope

```
{
  "protocol_version": "1.0",
  "message_id": "msg_001",
  "request_id": "req_001",
  "type": "session.create",
  "timestamp": "2026-12-04T10:00:00Z",
  "payload": {}
}
```

字段：

| 字段                | 类型     | 说明             |
| :---------------- | :----- | :------------- |
| protocol\_version | string | 协议版本           |
| message\_id       | string | 消息唯一 ID        |
| request\_id       | string | 请求关联 ID，可选     |
| type              | string | 消息类型           |
| timestamp         | string | UTC 时间，RFC3339 |
| payload           | object | 业务数据           |

## 7.3 Agent 注册

消息类型：

- `agent.register`
- `agent.registered`

注册信息包括：

- agent\_id
- agent\_version
- hostname
- os
- architecture
- capabilities

Agent ID 必须稳定，不允许仅依赖 hostname。

Agent 注册必须进行身份认证，不能只信任 JSON 中的 agent\_id。

## 7.4 心跳

消息类型：

- `agent.heartbeat`
- `agent.heartbeat.ack`

建议默认：

| 参数     | 数值          |
| :----- | :---------- |
| 心跳间隔   | 15 秒        |
| 离线判定   | 连续 3 次未收到心跳 |
| 初始重连等待 | 1 秒         |
| 最大重连等待 | 30 秒        |

重连使用指数退避和随机抖动。

心跳可以携带：

- 当前 Session 数量。
- CPU 使用率。
- 内存使用情况。
- Agent 运行时间。

## 7.5 Session 消息

消息类型：

- `session.create`
- `session.create.accepted`
- `session.started`
- `session.stop`
- `session.stopped`
- `session.restart`
- `session.restart.accepted`
- `session.delete`
- `session.deleted`
- `session.state`
- `session.exited`
- `session.list`
- `session.list.result`

创建消息示例：

```
{
  "protocol_version": "1.0",
  "message_id": "msg_101",
  "request_id": "req_101",
  "type": "session.create",
  "timestamp": "2026-12-04T10:00:00Z",
  "payload": {
    "session_id": "session_001",
    "workspace_id": "workspace_001",
    "working_directory": "/data/projects/demo",
    "command": "claude",
    "environment": {},
    "terminal": {
      "cols": 120,
      "rows": 36
    }
  }
}
```

要求：

- session\_id 由 Control Plane 生成。
- Agent 不自行生成业务 Session ID。
- working\_directory 必须由 Agent 二次验证。
- command 必须使用受控的启动配置。
- 不允许前端直接传入任意 Shell 命令。
- environment 使用允许列表。
- Session 创建操作必须支持幂等。

## 7.6 Terminal 消息

控制消息：

- `terminal.attach`
- `terminal.attached`
- `terminal.resize`
- `terminal.detach`

终端数据：

- `terminal.input`
- `terminal.output`

普通控制消息使用 JSON Text Frame。

Terminal 数据使用 Binary Frame。

建议 Binary Frame：

```
+----------+---------+------+------------+---------+
| Magic    | Version | Type | Session ID | Payload |
| 2 Bytes  | 1 Byte  | 1B   | 16 Bytes   | Variable|
+----------+---------+------+------------+---------+
```

Type：

| Type | 说明              |
| :--- | :-------------- |
| 0x01 | Terminal Input  |
| 0x02 | Terminal Output |

具体字节序、Magic 值、最大帧长度、扩展机制和协议兼容规则需要在 `binary-frame.md` 中明确。

终端输出建议维护独立的 sequence，用于有限历史恢复和重复数据处理。

Terminal 数据必须有大小限制和背压控制。

## 7.7 Workspace 消息

- `workspace.validate`
- `workspace.validate.result`
- `workspace.list`
- `workspace.list.result`

Agent 必须验证：

- 路径是否存在。
- 是否为目录。
- 是否具有必要权限。
- 是否位于管理员允许的目录范围内。
- 是否命中禁止访问的系统目录。

不能直接信任前端提供的工作目录。

## 7.8 错误响应

统一错误结构：

```
{
  "protocol_version": "1.0",
  "message_id": "msg_201",
  "request_id": "req_101",
  "type": "error",
  "timestamp": "2026-12-04T10:00:03Z",
  "payload": {
    "code": "WORKSPACE_NOT_FOUND",
    "message": "Workspace directory does not exist",
    "retryable": false
  }
}
```

错误码至少包括：

- UNAUTHORIZED
- PROTOCOL\_VERSION\_UNSUPPORTED
- INVALID\_MESSAGE
- SESSION\_NOT\_FOUND
- SESSION\_ALREADY\_RUNNING
- WORKSPACE\_NOT\_FOUND
- WORKSPACE\_ACCESS\_DENIED
- PROCESS\_START\_FAILED
- RESOURCE\_LIMIT\_EXCEEDED
- INTERNAL\_ERROR

业务逻辑依赖错误码，不依赖 message 文本。

***

# 8. Session 生命周期设计

## 8.1 Session 状态

建议状态：

- creating
- running
- stopping
- stopped
- exited
- failed
- unknown

状态流转：

```
creating
   |
   v
running
   |
   v
stopping
   |
   v
stopped

running
   |
   v
exited

creating
   |
   v
failed
```

每个 Hub Session 表示一个持续任务，并在 Runtime 中绑定当前激活的 Claude UUID。创建时使用 `claude --session-id <uuid>`；在 Claude Code 内 `/resume` 切换后，Agent 通过 Claude 的 `sessions/<PID>.json` 注册表追踪并持久化新的激活 UUID。多个 Hub Session 可以绑定同一个 Claude UUID，与 Claude 允许从不同入口恢复同一历史保持一致。进程正常退出后，注册表消失属于预期清理，不得作为同步故障阻止恢复。stopped、exited、failed 再次打开时通过 `session.restart` 进入 creating，并使用 `claude --resume <uuid>` 恢复最后激活的 Claude 会话。新进程和 Terminal 输出流不复用旧进程，Restart 不恢复已销毁的终端历史画面。

所有状态的 Session 都可以通过 `session.delete` 删除。删除运行中 Session 时必须先停止远端进程；只有 Agent 确认 tmux 和本地记录清理完成后，Control Plane 才删除业务记录。`delete_history=true` 时，Agent 只清理删除时绑定 UUID 对应的项目 JSONL 和共享 history 中的精确匹配记录；之前切换过的其他历史保留，同目录其他 UUID、工作目录和全局配置不得受影响。清理失败时保留双端 Session 记录。Agent 离线时不能删除在线运行体的记录，也不能把 Session 标记成 stopped。

Host 状态与 Session 状态必须分开。

Host：

- online
- offline
- registering
- error

Session：

- creating
- running
- stopping
- stopped
- exited
- failed
- unknown

## 8.2 Session 数据归属

Control Plane 保存业务 Session 信息。

Runtime Agent 保存真实进程和终端运行信息。

Control Plane：

- Session ID。
- Host ID。
- Workspace ID。
- Session 状态。
- 创建时间。
- 更新时间。
- 用户归属。
- 审计信息。

Runtime Agent：

- Session ID。
- Process ID。
- 进程启动参数。
- 进程状态。
- PTY 或 tmux 信息。
- 工作目录。
- 本地恢复信息。

## 8.3 断线恢复

Agent 与 Control Plane 断开：

1. Host 标记为 offline。
2. Session 不直接标记为 stopped。
3. Agent 本地 Session 继续运行。
4. Agent 持续尝试重连。

Agent 重连：

1. 重新认证。
2. 重新注册。
3. 上报当前 Session 列表。
4. Control Plane 与 SQLite 中的记录进行对账。
5. 恢复 Session 路由。
6. 恢复终端订阅。

## 8.4 命令幂等

同一个 session.create 请求重复到达时，Agent 不得启动第二个进程。

Agent 需要保存命令执行记录：

```
CommandRecord
├── request_id
├── command_type
├── session_id
├── status
├── result
├── created_at
└── updated_at
```

需要考虑 Agent 重启后的幂等性，因此建议使用 Agent 本地 SQLite 持久化。

***

# 9. PTY 与 tmux 技术选型

这是 V1 必须完成的技术验证。

不能仅凭理论直接确定最终方案。

## 9.1 需要解决的问题

- 浏览器断开后 Claude Code 是否继续运行？
- Agent 进程重启后是否可以重新接管 Session？
- 终端尺寸是否可以动态调整？
- 是否能够恢复终端历史输出？
- 多个 Session 是否完全隔离？
- 进程异常退出后能否正确检测？
- tmux 是否能满足 xterm.js 的终端交互要求？

## 9.2 方案 A：直接 PTY

Go 创建 Linux PTY，启动 Claude Code。

优点：

- 架构简单。
- 可以直接控制 PTY。
- 不依赖 tmux。

缺点：

- Agent 重启后，PTY 的重新接管能力需要额外实现。
- 进程和 PTY 的恢复复杂。
- 需要自己处理更多底层生命周期问题。

## 9.3 方案 B：tmux

由 Runtime Agent 创建独立 tmux Session，在其中运行 Claude Code。

Go Agent 负责：

- 创建 tmux Session。
- 启动 Claude Code。
- 发送终端输入。
- 读取终端输出。
- 调整窗口尺寸。
- attach/detach。
- 监控进程状态。

优点：

- tmux 已提供 Session 持久化能力。
- Agent 与终端连接分离。
- Agent 重启后有机会重新连接已有 tmux Session。

缺点：

- 需要额外管理 tmux 进程。
- 需要处理终端尺寸和多客户端行为。
- 需要验证 tmux 与 xterm.js 的兼容性。

## 9.4 PoC 验证任务

必须实现独立 PoC：

```
poc/
└── terminal/
    ├── direct-pty/
    ├── tmux/
    └── README.md
```

测试场景：

1. 创建终端 Session。
2. 启动 Claude Code。
3. 浏览器断开。
4. 等待一段时间。
5. 重新连接。
6. 检查进程是否继续运行。
7. 手动终止 Agent。
8. 重新启动 Agent。
9. 检查能否重新接管 Session。
10. 测试多个 Session 并发。
11. 测试终端尺寸调整。
12. 测试输出缓存和恢复。

记录：

- 稳定性。
- CPU 和内存开销。
- 数据恢复能力。
- 代码复杂度。
- 运维复杂度。

最终通过 ADR 确定方案。

在验证完成前，PTY 与 tmux 应通过接口隔离，不能让业务 Session Manager 依赖某一种具体实现。

***

# 10. Agent Chat 设计

Agent Chat 是目标能力。

但是不能把普通终端文本输出直接当成结构化 Chat 消息。

优先研究 Claude Code 官方支持的结构化交互方式。

如果存在稳定接口，考虑建立独立的 Chat Adapter：

```
runtime-agent/internal/
└── chat/
    ├── adapter.go
    ├── events.go
    └── session.go
```

Chat Adapter 负责把底层 Agent 事件转换成平台统一的数据模型。

建议统一事件：

```
ChatEvent
├── event_id
├── session_id
├── type
├── timestamp
└── payload
```

事件类型可以包括：

- user\_message
- assistant\_message
- tool\_call
- tool\_result
- status\_change
- error
- completed

如果无法稳定实现结构化事件，V1 先交付 Web Terminal。

不要通过脆弱的文本正则解析模拟完整 Agent Chat。

***

# 11. 数据库设计

V1 使用 SQLite。

建议初始数据表：

## 11.1 users

| 字段             | 说明    |
| :------------- | :---- |
| id             | 用户 ID |
| username       | 用户名   |
| password\_hash | 密码哈希  |
| created\_at    | 创建时间  |
| updated\_at    | 更新时间  |

## 11.2 hosts

| 字段             | 说明          |
| :------------- | :---------- |
| id             | Host ID     |
| name           | Host 名称     |
| agent\_id      | Agent ID    |
| hostname       | 系统 hostname |
| os             | 操作系统        |
| architecture   | CPU 架构      |
| agent\_version | Agent 版本    |
| status         | 在线状态        |
| last\_seen\_at | 最近心跳        |
| created\_at    | 创建时间        |

## 11.3 agent\_credentials

| 字段          | 说明       |
| :---------- | :------- |
| id          | 凭证 ID    |
| agent\_id   | Agent ID |
| token\_hash | Token 哈希 |
| expires\_at | 过期时间     |
| revoked\_at | 撤销时间     |
| created\_at | 创建时间     |

不能明文保存 Agent Token。

## 11.4 workspaces

| 字段          | 说明           |
| :---------- | :----------- |
| id          | Workspace ID |
| host\_id    | 所属 Host      |
| name        | Workspace 名称 |
| path        | 远端目录         |
| created\_at | 创建时间         |
| updated\_at | 更新时间         |

## 11.5 sessions

| 字段                 | 说明           |
| :----------------- | :----------- |
| id                 | Session ID   |
| user\_id           | 创建用户         |
| host\_id           | 所属 Host      |
| workspace\_id      | 所属 Workspace |
| name               | Session 名称   |
| state              | Session 状态   |
| working\_directory | 工作目录         |
| process\_id        | 进程 ID，可空     |
| created\_at        | 创建时间         |
| updated\_at        | 更新时间         |
| exited\_at         | 退出时间，可空      |

## 11.6 audit\_logs

| 字段          | 说明      |
| :---------- | :------ |
| id          | 审计记录 ID |
| user\_id    | 用户      |
| host\_id    | Host    |
| session\_id | Session |
| action      | 操作类型    |
| metadata    | 操作元数据   |
| created\_at | 操作时间    |

## 11.7 设计原则

- 所有表使用明确主键。
- 外键关系清晰。
- 对高频查询字段建立索引。
- 使用数据库 Migration。
- 不允许业务代码直接拼接 SQL。
- SQLite 连接和并发写入需要正确配置。
- 时间统一使用 UTC。
- Agent 本地数据库与 Control Plane 数据库相互独立。

具体 SQL Schema 在 Phase 2 实现前进一步细化。

***

# 12. HTTP API 设计

API 前缀：

```
/api/v1
```

## 12.1 Authentication

```
POST /api/v1/auth/login
POST /api/v1/auth/logout
GET  /api/v1/auth/me
```

## 12.2 Hosts

```
GET    /api/v1/hosts
GET    /api/v1/hosts/{host_id}
POST   /api/v1/hosts
DELETE /api/v1/hosts/{host_id}
GET    /api/v1/hosts/{host_id}/status
```

## 12.3 Workspaces

```
GET    /api/v1/hosts/{host_id}/workspaces
POST   /api/v1/hosts/{host_id}/workspaces
GET    /api/v1/workspaces/{workspace_id}
DELETE /api/v1/workspaces/{workspace_id}
POST   /api/v1/workspaces/{workspace_id}/validate
```

## 12.4 Sessions

```
GET    /api/v1/sessions
POST   /api/v1/sessions
GET    /api/v1/sessions/{session_id}
POST   /api/v1/sessions/{session_id}/stop
POST   /api/v1/sessions/{session_id}/attach
GET    /api/v1/sessions/{session_id}/events
```

## 12.5 WebSocket

Browser 连接：

```
wss://server.example.com/ws/client
```

Agent 连接：

```
wss://server.example.com/ws/agent
```

WebSocket 需要进行身份认证和 Session 权限验证。

API 的具体请求和响应结构应该形成独立文档。

***

# 13. UI/UX 设计规范

## 13.1 核心设计目标

Remote Claude Code Hub 的 UI/UX 应以 Claude 官网（Claude.ai）和 Claude Desktop 的整体设计风格作为主要参考。

**设计目标：让熟悉 Claude 官网和 Claude Desktop 的用户，无需重新学习，就能自然地使用 Remote Claude Code Hub。**

不要将产品设计成传统的企业后台管理系统。

整体应当更像一个专业的 AI Agent 工作空间，而不是传统服务器运维控制台。

设计关键词：

- Minimalist：简约。
- Warm：温暖。
- Clean：干净。
- Spacious：宽松、有呼吸感。
- Professional：专业。
- Content-first：内容优先。
- Consistent：交互一致。

## 13.2 视觉风格

### 色彩

以 Claude Code Desktop 官方工作区配色为基准，并保持与 Claude 官网共用的暖色品牌体系一致。

采用以下基础色彩：

| 用途 | 颜色 |
|---|---|
| 主背景 | `#FFFFFF` |
| 侧边栏背景 | `#FBFBF9` |
| 内容卡片 | `#FFFFFF` |
| 主要文字 | `#0B0B0B` |
| 次要文字 | `#52514E` |
| 弱提示文字 | 小字号文字使用 `#73726C`；`#898781` 仅用于非文字装饰或禁用态 |
| 边框 | `rgba(0, 0, 0, 0.1)` |
| 主强调色 | `#D97757` |
| Hover / 当前选中项背景 | `#EDECE8` |

颜色值是初始设计参考，允许根据整体视觉效果微调。

避免：

- 大面积高饱和蓝色。
- 传统后台管理系统常见的蓝白配色。
- 过多彩色渐变。
- 过多阴影和边框。
- 不必要的装饰性元素。

状态颜色应保持克制：

- Online：柔和绿色。
- Offline：灰色。
- Error：柔和红色。
- Running：可以使用低饱和绿色或暖色状态提示。

### 字体

优先采用清晰、现代的无衬线字体。

建议：

- 系统 UI：Inter 或系统默认无衬线字体。
- 中文：优先使用系统中文字体。
- 代码和终端：JetBrains Mono 或系统等宽字体。

保持字体层级清晰，不要通过过多字号制造视觉噪声。

### 圆角和边框

- 卡片采用适度圆角。
- 按钮采用柔和圆角。
- 输入框和弹窗保持统一圆角。
- 边框使用低对比度暖灰色。
- 尽量减少厚重阴影。

## 13.3 整体布局

采用 Claude Desktop 类似的布局理念：

- 左侧导航栏。
- 中间主要工作区域。
- 需要时展示右侧辅助信息面板。
- 内容区域保持足够留白。
- 重要操作放在容易发现的位置。

桌面端建议布局：

```text
+-------------------------------------------------------------+
| Sidebar       | Main Content                  | Detail Panel |
|               |                               |              |
| Logo          | Page Header                   |              |
|               |                               |              |
| Dashboard     |                               |              |
|               |                               |              |
| Hosts         |       Main Workspace          |  Details     |
|               |                               |              |
| Workspaces    |                               |              |
|               |                               |              |
| Sessions      |                               |              |
|               |                               |              |
| Settings      |                               |              |
+-------------------------------------------------------------+
```

左侧导航栏应支持收起和展开。

移动端使用抽屉式导航，不要简单压缩桌面端布局。

## 13.4 导航结构

建议采用以下导航：

### Main

- Home
- Sessions
- Hosts
- Workspaces

### Settings

- General
- Security
- About

导航文字保持简短。

不要在一级导航中放入过多技术性选项。

Sessions 应作为核心功能入口，具有较高的导航优先级。

## 13.5 页面设计

### Home / Dashboard

不要设计成传统数据大屏。

重点展示用户最近的工作内容：

- 最近使用的 Session。
- 当前运行中的 Session。
- Host 在线状态。
- 最近访问的 Workspace。
- 快速创建 Session。

信息卡片保持简洁，避免大面积 KPI 数字和复杂图表。

### Hosts

采用简洁的列表或卡片布局。

每个 Host 展示：

- Host 名称。
- 主机地址或标识。
- 在线状态。
- 操作系统和架构。
- Agent 版本。
- 最近心跳时间。
- 活跃 Session 数量。

Host 详情可以通过详情面板或独立页面展示。

避免把 Host 页面设计成复杂的服务器监控大屏。

### Workspaces

采用文件夹或项目列表的视觉形式。

展示：

- Workspace 名称。
- 所属 Host。
- 远端项目目录。
- 最近使用时间。
- 验证状态。

提供清晰的添加 Workspace 操作。

### Sessions

这是产品的核心页面之一。

建议采用简洁的 Session 列表。

每个 Session 展示：

- Session 名称。
- 所属 Host。
- Workspace。
- 运行状态。
- 最近活动时间。

提供：

- New Session。
- Open Session。
- Stop Session。
- Reconnect。

Session 创建流程应尽量简单，避免一次性展示过多高级配置。

### Terminal Workspace

Terminal 是整个产品最重要的工作区域之一。

建议参考 Claude Desktop 的内容区域设计，并结合现代开发工具的布局。

布局：

```text
+-------------------------------------------------------------+
| Sidebar | Session Name                Host      Status       |
|         |---------------------------------------------------|
|         |                                                   |
|         |                                                   |
|         |                   Terminal                        |
|         |                                                   |
|         |                                                   |
|         |                                                   |
|         |---------------------------------------------------|
|         | Terminal Controls                                 |
+-------------------------------------------------------------+
```

要求：

- 终端占据主要内容区域。
- 使用 xterm.js。
- 终端背景与整体主题协调。
- 保留足够的终端显示空间。
- 顶部显示 Session 名称和状态。
- 提供重新连接和停止 Session 操作。
- 支持全屏模式。
- 支持终端尺寸调整。
- 支持明暗主题适配。

不要给终端增加过多无关的装饰。

### Agent Chat

如果结构化 Chat 能力经过验证，应尽量采用 Claude.ai 类似的对话布局。

要求：

- 对话内容区域居中。
- 消息间距舒适。
- 用户消息与 Assistant 消息区分清晰。
- 工具调用可以折叠展示。
- 工具执行过程可以展示状态。
- 支持 Markdown。
- 支持代码块和代码高亮。
- 输入区域固定在底部附近。
- 支持停止生成等必要操作。

Chat 和 Terminal 可以作为 Session 的不同交互视图，但必须共享同一个 Session 身份和生命周期。

如果 V1 尚未实现可靠的结构化 Chat，则优先显示 Terminal，不要用普通文本模拟 Agent 消息。

## 13.6 交互规范

### 按钮

- 主要操作使用暖色强调。
- 次要操作使用中性样式。
- 危险操作使用克制的红色。
- 按钮文字应明确表达动作。

### 弹窗

- 创建 Session 使用简洁弹窗或侧边面板。
- 删除和停止操作需要二次确认。
- 删除确认默认勾选“同时删除 Claude 历史”，明确提示该操作不可恢复；用户可取消勾选以仅删除 Hub Session。
- 不要为简单操作设计复杂多步骤流程。

### Loading

- 使用轻量加载动画。
- 操作过程中明确展示状态。
- 避免整页无意义闪烁。

### Empty State

没有 Host、Workspace 或 Session 时，应展示清晰的空状态和下一步操作入口。

### Toast

用于显示：

- 创建成功。
- 操作失败。
- Host 连接状态变化。
- Session 状态变化。

错误提示应说明原因，不能只显示操作失败。

## 13.7 响应式设计

桌面端优先。

同时适配：

- Desktop。
- Tablet。
- Mobile。

桌面端采用固定导航栏和主要内容区域。

移动端：

- 左侧导航改为抽屉。
- Session 列表适配窄屏。
- Terminal 保留横向空间。
- 操作按钮适当增大点击区域。
- 避免弹窗超出屏幕。

## 13.8 主题支持

V1 至少支持：

- Light Theme。
- Dark Theme。

默认使用 Light Theme。

Dark Theme 需要针对 Terminal 单独优化，确保终端文字和 ANSI 颜色可读。

用户主题偏好应持久化保存。

## 13.9 前端组件规范

尽量建立统一组件库：

```text
frontend/src/components/
├── ui/
│   ├── Button.tsx
│   ├── Input.tsx
│   ├── Dialog.tsx
│   ├── Dropdown.tsx
│   ├── Badge.tsx
│   ├── Avatar.tsx
│   ├── Tooltip.tsx
│   └── Toast.tsx
├── layout/
│   ├── AppLayout.tsx
│   ├── Sidebar.tsx
│   ├── Header.tsx
│   └── MainContent.tsx
├── terminal/
│   ├── TerminalView.tsx
│   └── TerminalToolbar.tsx
└── common/
```

不要在每个页面中重复实现相同的按钮、弹窗、输入框和状态展示。

## 13.10 UI 实现要求

Claude Code 实施时必须遵循：

1. 先建立 Design System，再开发具体页面。
2. 先完成整体布局，再逐步实现页面。
3. 所有页面保持一致的色彩、字体、圆角和间距。
4. 不允许直接套用传统 Admin Dashboard 模板。
5. 不允许使用大量渐变色和高饱和色。
6. 不允许为了填充页面而增加没有业务意义的卡片。
7. 优先使用简洁列表、留白和层级组织信息。
8. Terminal 页面优先保证实际使用体验。
9. 所有交互元素必须具有真实功能，不能只有视觉效果。
10. 使用组件化方式实现，避免页面代码过度耦合。

**最终验收标准：整个产品应该让用户感觉是在使用一个现代化的 Claude 风格 AI 工作空间，而不是传统的服务器后台管理系统。**

***

# 14. 安全设计

安全是 V1 的基本要求。

## 14.1 认证

- 用户登录认证。
- Agent 独立身份认证。
- Token 必须安全存储。
- Token 支持撤销和轮换。
- Agent 与用户身份体系分离。

## 14.2 通信

- HTTPS/WSS。
- 禁止明文传输凭证。
- 校验协议版本。
- 限制消息大小。
- 处理非法消息。
- 处理恶意或异常断开。

## 14.3 命令执行

禁止前端任意传入 Shell 命令。

Claude Code 的启动命令必须通过受控配置生成。

参数应该通过结构化参数传递，避免 Shell 字符串拼接。

## 14.4 Workspace

- 目录白名单。
- 路径规范化。
- 防止路径穿越。
- 校验目录权限。
- 限制敏感系统目录。
- Agent 本地再次验证。

## 14.5 Terminal

终端输入和输出需要进行权限检查。

用户只能访问自己有权限使用的 Host 和 Session。

## 14.6 审计

记录：

- 用户登录。
- Host 添加和删除。
- Session 创建。
- Session 停止。
- Terminal 连接。
- 高风险操作。
- Agent Token 撤销。

不能将密码、Token、API Key 等敏感信息写入日志。

## 14.7 外部服务合规

远端 Runtime Host 使用 Claude Code 时，必须遵循相应服务商的使用条款、账号要求和地区政策。

不能将远程连接设计成规避服务商政策的机制。

需要根据实际数据处理链路评估代码和项目数据的隐私、跨境传输和组织合规要求。

***

# 15. 部署架构

## 15.1 Control Plane

部署在一台具有公网访问能力的 Linux 服务器。

包含：

- Control Plane。
- SQLite。
- Nginx。
- HTTPS 证书。

V1 可以直接使用 systemd 部署 Go 二进制文件。

Docker 作为可选部署方式。

## 15.2 Runtime Agent

部署在每台远端 Linux Host。

使用 systemd 管理。

配置文件示例：

```
agent:
  id: "agent_001"
  name: "development-server"

control_plane:
  url: "wss://hub.example.com/ws/agent"
  allow_insecure: false

security:
  token_file: "/etc/remote-claude-agent/token"

runtime:
  data_dir: "/var/lib/remote-claude-agent"
  log_dir: "/var/log/remote-claude-agent"

workspace:
  allowed_directories:
    - "/data/projects"
    - "/home/developer/projects"

session:
  max_sessions: 5
  command: "claude"
  args: []
  environment: {}
```

配置中的 Token 必须通过安全方式注入，不能直接提交到 Git。

***

# 16. 非功能需求

## 16.1 稳定性

- Agent 自动重连。
- Session 生命周期与 Browser 连接分离。
- Agent 重启后尽可能恢复 Session 管理。
- Control Plane 重启后可以恢复数据库状态。
- Terminal 数据传输不能无限占用内存。
- 多 Session 之间互不影响。

## 16.2 性能

V1 初步目标：

- 单个 Control Plane 支持多台 Runtime Agent。
- 单台 Runtime Host 支持多个并行 Session。
- Terminal 输入应保持低延迟。
- 终端输出需要背压控制。
- 大量终端输出不能阻塞心跳。
- WebSocket 断线后可以自动重连。

具体并发数量和延迟目标，应通过实际测试确定，不要在没有基准测试的情况下承诺性能指标。

## 16.3 可维护性

- 模块化。
- 清晰接口。
- 统一错误处理。
- 统一日志。
- 单元测试。
- 集成测试。
- 协议测试。
- 数据库 Migration。
- 架构决策记录 ADR。

***

# 17. 开发阶段规划

## Phase 0：项目初始化

目标：建立可运行的 Monorepo 工程。

任务：

1. 初始化 Git 仓库。
2. 创建目录结构。
3. 初始化 React + TypeScript + Vite。
4. 初始化 Control Plane Go Module。
5. 初始化 Runtime Agent Go Module。
6. 创建 Protocol 基础目录。
7. 建立 Makefile。
8. 建立 README。
9. 建立基础 CI。
10. 建立代码格式化和测试命令。

验收：

- 前端可以启动。
- Control Plane 可以启动。
- Runtime Agent 可以启动。
- Go 单元测试可以执行。
- 项目结构完整。

## Phase 1：通信协议和 Agent 连接

目标：实现 Control Plane 和 Agent 之间的基础通信。

任务：

1. 定义 JSON Envelope。
2. 定义注册协议。
3. 定义心跳协议。
4. 定义错误协议。
5. 实现 Agent WSS 连接。
6. 实现 Agent 注册。
7. 实现 Agent 身份认证。
8. 实现心跳。
9. 实现重连。
10. 实现连接状态管理。
11. 实现协议 Schema 测试。

验收：

- Agent 可以主动连接 Control Plane。
- Agent 可以完成认证。
- Agent 可以注册。
- Control Plane 可以查看 Agent 在线状态。
- Agent 断开后可以重连。
- 心跳可以正确更新 Host 状态。

## Phase 2：Host 与 Session 管理

目标：实现基础远程 Session 生命周期。

任务：

1. Host 数据库模型。
2. Session 数据库模型。
3. Agent 本地 Session 存储。
4. Session 创建协议。
5. Session 停止协议。
6. Process Manager。
7. Session Manager。
8. Session 状态同步。
9. 命令幂等。
10. Agent 重连后的 Session 对账。

验收：

- 可以通过 Control Plane 创建 Session。
- Agent 能启动 Claude Code。
- Control Plane 可以查看 Session 状态。
- 可以停止 Session。
- 多个 Session 可以并行运行。
- 重复创建请求不会产生重复进程。

## Phase 3：PTY/tmux 技术验证

目标：确定 Session 持久化终端方案。

任务：

1. 编写 direct PTY PoC。
2. 编写 tmux PoC。
3. 测试浏览器断开。
4. 测试 Agent 重启。
5. 测试终端重新接管。
6. 测试终端尺寸调整。
7. 测试多个 Session。
8. 测试输出恢复。
9. 对比资源开销。
10. 建立 ADR 并确定最终方案。

验收：

- 有可重复执行的 PoC。
- 有测试结果。
- 有方案对比。
- 有最终 ADR。
- Session 与具体终端实现保持解耦。

## Phase 4：Web Terminal

目标：实现完整 Web Terminal。

任务：

1. 集成 xterm.js。
2. 实现 Browser WebSocket。
3. 实现 Control Plane Terminal Gateway。
4. 实现 Agent Terminal 数据传输。
5. 实现 Binary Frame。
6. 实现终端输入。
7. 实现终端输出。
8. 实现 resize。
9. 实现断线重连。
10. 实现有限输出缓存。
11. 实现终端权限控制。

验收：

- 浏览器能够操作远端 Claude Code。
- 终端 ANSI 颜色正常。
- 输入和输出正常。
- 浏览器刷新后能够重新连接。
- Browser 断开不影响 Session。
- 多 Session 数据隔离。

## Phase 5：Workspace 管理

目标：实现远端项目目录管理。

任务：

1. Workspace 数据模型。
2. Workspace API。
3. Agent 目录验证。
4. 目录权限校验。
5. 允许目录配置。
6. Workspace UI。
7. 创建 Session 时选择 Workspace。

验收：

- 可以添加 Workspace。
- 可以验证 Workspace。
- 可以选择 Workspace 创建 Session。
- 不允许访问未授权目录。

## Phase 6：Agent Chat

目标：验证并实现结构化 Agent Chat。

任务：

1. 研究 Claude Code 官方支持的结构化交互方式。
2. 确定 Chat Adapter。
3. 定义统一 ChatEvent。
4. 实现事件转换。
5. 实现前端 Chat UI。
6. 测试工具调用和结果展示。

如果无法可靠实现，则保留 Web Terminal 作为 V1 核心交互方式，并将 Chat 作为后续能力。

## Phase 7：部署与安全加固

任务：

1. Nginx 配置。
2. HTTPS/WSS。
3. Control Plane systemd。
4. Runtime Agent systemd。
5. Agent 安装脚本。
6. Agent 卸载脚本。
7. Token 管理。
8. 日志和审计。
9. 安全测试。
10. 集成测试。
11. 部署文档。

验收：

- Control Plane 可以部署。
- Runtime Agent 可以在新 Linux Host 安装。
- Agent 能够自动注册。
- Web 页面能够管理 Host 和 Session。
- 具备基本安全防护。

***

# 18. V1 最终验收标准

以下场景必须能够完整运行：

## 场景一：添加 Host

1. 用户在 Web 页面添加一台 Runtime Host。
2. Host 安装 Runtime Agent。
3. Agent 使用认证凭证连接 Control Plane。
4. Control Plane 显示 Host 在线。

## 场景二：创建 Session

1. 用户选择 Host。
2. 用户选择 Workspace。
3. 用户创建 Session。
4. Control Plane 生成 Session ID。
5. Agent 接收命令。
6. Agent 启动 Claude Code。
7. Control Plane 显示 Session running。

## 场景三：Terminal 交互

1. 用户打开 Session。
2. 浏览器建立 Terminal WebSocket。
3. 用户输入命令。
4. Runtime Agent 将数据写入 PTY。
5. Claude Code 输出内容。
6. 浏览器正常显示终端内容。

## 场景四：浏览器断开

1. 用户关闭浏览器。
2. Terminal 连接断开。
3. Claude Code 继续运行。
4. 用户重新打开浏览器。
5. 用户重新连接原 Session。
6. 可以继续操作原有 Claude Code。

## 场景五：Agent 重启

1. Claude Code 正在运行。
2. 手动重启 Runtime Agent。
3. Claude Code 应根据选定的终端承载方案继续运行。
4. Agent 重新连接 Control Plane。
5. Agent 上报当前 Session。
6. Control Plane 恢复 Session 状态。
7. 用户重新连接 Session。

## 场景六：多 Session

1. 同一台 Host 创建多个 Session。
2. 每个 Session 运行独立 Claude Code。
3. 每个 Session 有独立终端。
4. 输入和输出不能串线。
5. 停止一个 Session 不影响其他 Session。

## 场景七：Agent 离线

1. Agent 断开网络。
2. Control Plane 检测到 Host offline。
3. Session 状态变为未知或不可达，而不是直接 stopped。
4. Agent 恢复网络。
5. Agent 自动重连。
6. Control Plane 重新对账。

***

# 19. ADR 架构决策记录

以下为基线编制时的规划状态；各项决策的当前状态与实施结果以 [`architecture/architecture-decisions.md`](architecture/architecture-decisions.md) 为准。

| ADR     | 决策                             | 状态      |
| :------ | :----------------------------- | :------ |
| ADR-001 | 使用 Monorepo                    | 已确定     |
| ADR-002 | 前端采用 React + TypeScript + Vite | 已确定     |
| ADR-003 | Control Plane 使用 Go            | 已确定     |
| ADR-004 | Runtime Agent 使用 Go            | 已确定     |
| ADR-005 | 数据库使用 SQLite                   | 已确定     |
| ADR-006 | Agent 主动连接 Control Plane       | 已确定     |
| ADR-007 | 使用 WSS 长连接                     | 已确定     |
| ADR-008 | Protocol 独立于具体语言               | 已确定     |
| ADR-009 | Terminal 使用 xterm.js           | 已确定     |
| ADR-010 | 终端数据使用 Binary Frame            | 设计方向已确定 |
| ADR-011 | V1 不引入微服务                      | 已确定     |
| ADR-012 | V1 暂不实现本地文件挂载                  | 已确定     |
| ADR-013 | PTY 与 tmux 最终选型                | 待 PoC   |
| ADR-014 | Agent Chat 结构化接口               | 待验证     |
| ADR-015 | Agent 本地 Session 持久化方案         | 待细化     |

***

# 20. 后续版本规划

## V2

可以考虑：

- 结构化 Agent Chat 完善。
- 更完善的 Session 恢复。
- 更完善的 Workspace 隔离。
- MCP Tool Bridge。
- 更丰富的权限管理。
- Session 分享。
- 更多运行环境支持。

## V3

可以考虑：

- Windows Runtime Agent。
- 本地文件访问。
- 文件系统代理。
- Sandbox。
- 多 Agent 协同。
- 复杂 Agent 工作流。

这些能力不能提前影响 V1 的架构复杂度。

***

# 21. Claude Code 第一轮具体执行任务

现在开始执行项目初始化。

请按照以下步骤操作：

### Step 1：检查仓库

- 检查当前目录。
- 检查 Git 状态。
- 检查是否已有项目文件。
- 不要覆盖已有内容。

### Step 2：创建 Monorepo

创建本文档定义的基础目录结构。

不需要一次性创建所有空文件，只创建实际需要的目录和工程配置。

### Step 3：初始化前端

使用：

- React
- TypeScript
- Vite
- PWA
- xterm.js

建立最小可运行页面。

### Step 4：初始化 Control Plane

创建独立 Go Module。

实现：

- HTTP Server。
- 配置加载。
- Logger。
- 基础路由。
- Health Check。

接口：

```
GET /health
GET /api/v1/health
```

### Step 5：初始化 Runtime Agent

创建独立 Go Module。

实现：

- 配置加载。
- Logger。
- Agent Lifecycle。
- Connection Manager 接口。
- 基础启动和关闭流程。

此阶段不需要立即实现完整 WSS 通信。

### Step 6：建立 Protocol

定义：

- Envelope。
- Error。
- Agent Register。
- Agent Heartbeat。

提供 JSON Schema 和对应示例。

### Step 7：建立开发工具

在根目录 Makefile 中提供：

```
make dev
make build
make test
make lint
make clean
```

各命令应能够正确执行。

### Step 8：完善文档

创建：

- README.md
- docs/architecture/overview\.md
- docs/architecture/module-design.md
- docs/architecture/architecture-decisions.md
- docs/architecture/open-questions.md

### Step 9：运行测试

至少完成：

- 前端构建。
- Control Plane 编译。
- Runtime Agent 编译。
- Go 单元测试。
- Protocol Schema 校验。

### Step 10：输出阶段报告

完成后告诉我：

1. 创建了哪些目录和文件。
2. 当前技术架构。
3. 已完成的功能。
4. 执行过哪些测试。
5. 测试结果。
6. 目前有哪些未解决的问题。
7. 下一阶段建议实现什么。

**第一轮只完成 Phase 0，不要未经确认直接跳到完整业务开发。**

***

# 22. 最终开发原则

本项目最重要的不是尽可能多地使用技术，而是建立稳定、清晰、可扩展的远程 Claude Code Session 管理体系。

始终坚持：

1. 先保证远端 Session 稳定运行，再增加高级 Agent 能力。
2. 先保证 Terminal 可靠，再完善 Chat。
3. 先保证协议稳定，再考虑更换底层语言。
4. 先实现模块化单体，再考虑服务拆分。
5. 先验证技术方案，再固化架构。
6. 先完成 V1 核心需求，不提前实现 V2/V3。

**V1 的核心交付目标：用户能够通过浏览器，在多台远端 Linux 服务器上稳定创建、管理、连接和持续使用 Claude Code Session。**
