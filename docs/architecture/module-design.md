# 模块设计

## 前端

前端使用 React、TypeScript、Vite、xterm.js 和 React Markdown。共享的 `SessionWorkspace` 互斥挂载 Terminal 或 Chat，并在请求模式切换前释放旧连接。`services/websocket` 负责相互独立的 Terminal 和 Chat WebSocket 生命周期、请求关联、回放游标、序列去重、有上限的指数重连以及 reset 处理。`components/terminal` 负责 xterm 渲染和输入；`features/chat` 负责纯事件 reducer、Markdown/GFM 对话记录、工具调用/结果配对、Composer 和停止生成。Browser Token 仅保留在内存中，且只在初始 attach 载荷中发送。

## Control Plane

Control Plane 模块路径：`github.com/remote-claude-code-hub/control-plane`。

- `cmd/server`：配置、SQLite、Host/Session 管理器、Agent 服务、HTTP 服务器和关闭流程的组合根。
- `internal/config`：严格模式的 YAML、外部 Token 文件和 SQLite 路径配置。
- `internal/storage`：嵌入式 SQL 迁移。
- `internal/storage/sqlite`：SQLite 连接、WAL/busy/外键配置和迁移执行器。
- `internal/host`：持久化 Host 记录和按连接跟踪代次（generation）。
- `internal/session`：业务 Session 模型、持久化存储、模式感知的创建/停止/重启/删除/切换生命周期、命令网关、Terminal/Chat attach 清理以及重连对账。
- `internal/agent`：Bearer 认证、注册、心跳、请求/响应关联、在关联处理前异步分发 ChatEvent、Text/Binary 命令路由、Session 事件分发和 Terminal 帧转发。
- `internal/terminal`：Browser 认证、Session/Host 所有权校验、Agent attach 命令、有界的 attach 前缓冲、有序回放、实时 Binary Frame 转发、resize/detach 和断连清理。
- `internal/chat`：Browser Chat 认证、Agent Chat 命令、带序列号的事务性 ChatEvent 存储、回放/待处理/实时事件的排序、去重和断连清理。
- `internal/websocket`：有界的 Text/Binary WebSocket 读取、同步写入，以及带 Origin 检查的 Browser 升级。
- `internal/api`：健康检查、Host、Workspace、Session、Browser Terminal 和 Browser Chat 路由；处理器仅负责 HTTP/WebSocket 转换。

Session Manager 定义其 Agent 网关接口，由 Agent Service 实现，从而避免反向业务依赖。Terminal 和 Chat Gateway 依赖窄化的 Agent 与 Session 所有权接口，而非数据库。源自 Agent 的更新包含 Host 所有权校验；只有属于已 attach Session 且符合当前模式的 Browser 输入才会被接受。Agent 断开会关闭受影响的 Browser attach，但不会停止远程 Session。

## Runtime Agent

Runtime Agent 模块路径：`github.com/remote-claude-code-hub/runtime-agent`。

- `cmd/agent`：配置、本地 SQLite、tmux 进程/Terminal/Chat/Session 管理器、WSS 传输和关闭流程的组合根。
- `internal/storage`：独立迁移、SQLite 初始化以及模式感知的重启状态归一化。
- `internal/session`：本地 Session 存储、当前活动 Claude UUID 绑定、持久化命令记录、互斥的 Terminal/Chat 生命周期、幂等性、代次校验、Terminal attach 恢复、Chat attach/send/interrupt、结构化命令分发和状态事件。
- `internal/chat`：有界 NDJSON 解码、Hub 自有事件映射、常驻 stdin 串行写入、同一时间仅一个在途轮次、中断、可关联的控制请求、动态命令/模型发现、用量快照、经确认的文件检查点恢复、直接执行 Linux 进程组、stderr 上限、激活屏障和父进程死亡清理。
- `internal/history`：观测 Claude 活动 Session 注册表、为 `--resume` 与 `--session-id` 的选择安全检查对话是否存在、规范化 UUID 校验、精确的项目 JSONL 所有权检查与删除，以及带原子替换和变更检测的共享历史过滤。
- `internal/process`：Process Manager 接口、遗留的直接进程测试实现，以及生产环境的 Linux `TmuxManager`；后者支持隔离 socket、pane 监控、resize、重新 attach 和清理。
- `internal/terminal`：Binary Frame 校验、按 Session 划分的流注册表、有界的 2 MiB 输出回放、attach/reset 语义、输入、resize、detach 和 tmux PTY 集成。
- `internal/connection`：WSS 生命周期、注册对账、心跳、Text/Binary 命令分发、Terminal 输入/输出路由、同步写入和事件接收器实现。
- `internal/agent`：进程级生命周期和传输关闭。

Session Manager 依赖 Process Manager、Chat Manager 和 Event Sink 接口，而不依赖 Gorilla WebSocket 或具体的 tmux 实现。它独占负责维护单活动进程约束，并按 handle、generation、PID 和 mode 丢弃过期的 Chat 回调。Browser detach 和 Agent 断开都不会停止远程进程。Agent 重启后，Terminal 记录从 `unknown` 开始，直至 tmux attach；Chat 记录从 `failed` 开始，直至显式 Resume。Agent Close 会停止 Chat 子进程，但不会销毁 tmux Terminal Session。Browser 模式切换使用 Control Plane API 命令和显式确认；Chat 斜杠命令使用独立的结构化控制消息，绝不调用 Terminal 文本解析。

## Terminal PoC

独立的 `poc/terminal` Go 模块保留了 Phase 3 针对 `direct-pty` 和 `tmux` 的 `Backend` 与 `Session` 对比证据。生产代码不导入 PoC 模块：Phase 4 在 `internal/process.ProcessManager` 背后实现选定的 tmux 后端，并将其连接到 `internal/terminal.Manager`。这既保留了 Session Manager 的进程边界，也使 PoC 场景保持可复现。

## 协议

40 个 JSON Schema Draft 2020-12 定义涵盖 Envelope、错误、注册、心跳、Session 生命周期和模式切换、Terminal 控制、Chat 命令/事件以及命令发现。`protocol/terminal/binary-frame.md` 是 Terminal 输入/输出字节、大小限制、序列规则和背压的权威定义。Chat 仅使用 JSON。协议始终独立于 Go 和 TypeScript。

## 依赖规则

```text
Control Plane HTTP 处理器 -> Session Manager -> Agent Gateway 接口
Control Plane Browser Terminal/Chat Gateway -> Agent Gateway / Session 所有权接口
Control Plane Agent 服务 -> Session Manager 事件 / Host Manager / Terminal + Chat Gateway
Runtime Agent Connection Manager -> Session Manager 接口 / Terminal Event Sink / Chat 事件
Runtime Agent Session Manager -> Process Manager / Chat Manager / Terminal Manager / 本地 Store / Event Sink 接口
Runtime Agent Terminal Manager -> tmux PTY / 按 Session 划分的有界输出缓存
Runtime Agent Chat Manager -> 直接 CLI 子进程 / 有界 NDJSON 适配器
前端 Terminal 或 Chat 面板 -> Browser WebSocket 服务 -> 对应的 Control Plane Gateway
```

两个服务都不会导入对方的内部包。Agent 存储与 Control Plane 存储绝不共享数据库。
