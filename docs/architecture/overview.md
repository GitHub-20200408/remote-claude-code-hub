# 架构概览

## 状态

Phase 6 在同一个 Hub Session 中增加了结构化 Agent Chat，与 Web Terminal 共用该 Session。官方 Claude CLI NDJSON 提供 Assistant Markdown、工具调用/结果、状态、错误和完成信息。Terminal 与 Chat 互斥切换，同时保留 Host、Workspace、Claude UUID、Stop/Restart/Delete、重连和持久化语义。Phase 5 的 Workspace 校验和 Phase 4 的 tmux Terminal 行为保持不变。Phase 7 增加了生产部署资产，涵盖 Nginx HTTPS/WSS、systemd 加固、Token 生命周期、Agent 安装以及 WAL 安全的 SQLite 备份/恢复；正式切换和完整的多用户身份体系仍是未来工作。

## 当前拓扑

```text
Browser / PWA（Host/Session UI + xterm.js + 结构化 Chat）
      |
  HTTPS / WSS
      |
      v
Control Plane（Go 模块化单体）
  HTTP API / Agent 命令路由 / Session Manager
  Terminal + Chat Gateway / Host Manager / SQLite 业务状态 + ChatEvent 状态
      ^
      | 经认证的 WSS、命令、事件、对账
      |
Runtime Agent（Go，每个 Linux Host 一个）
  Session Manager / tmux Process Manager / Chat Adapter / SQLite 本地状态
      |
      +--> Agent 管理的 tmux Session 中的 Claude Code CLI（Terminal）
      +--> Claude Code CLI stream-json 子进程（Chat）
```

Browser 绝不直接连接 Runtime Agent。Control Plane 与 Agent 的 SQLite 数据库彼此独立。Agent 代码绝不导入 Control Plane 内部包，也不访问其数据库。

## 已实现组件

| 组件 | 当前实现 | 明确延后 |
| --- | --- | --- |
| 前端 | React/TypeScript/Vite/PWA、Host/Workspace/Session UI、互斥的 Terminal/Chat 工作区、xterm.js、Markdown/GFM、工具详情、重连与回放 | 完整的用户身份体系 |
| Control Plane | 持久化的 Host/Workspace/Session 记录与 API、模式切换、命令关联、Terminal/Chat Gateway、所有权校验、ChatEvent 持久化与回放 | 完整的用户认证、手动创建/更新 Host |
| Runtime Agent | WSS 传输、本地 SQLite、Workspace 校验、tmux Terminal 生命周期、直接 Chat 子进程、NDJSON 映射、中断、模式感知的恢复 | 除 Session cwd 校验之外的文件系统沙箱 |
| 协议 | 40 个 schema，以及用于连接、Session、Terminal、Chat 和 Workspace 的 Binary Frame v1 | 部分结果/Token 流式传输 |
| Terminal PoC | 独立的 direct-PTY/tmux 实现、全部 Linux 场景、资源对比、真实 Claude Code 启动、已接受的 ADR-013 | 生产代码使用选定的 tmux 后端 |

## 模块边界

1. `agent` 负责 Agent 身份、命令路由和连接所有权；`websocket` 负责传输 I/O。
2. Control Plane 的 `session` 拥有业务状态，并校验每个 Agent 事件都属于其上报的 Host。
3. Runtime Agent 的 `session` 拥有业务生命周期和幂等性；不处理 WebSocket 细节。
4. Runtime Agent 的 `process` 负责操作系统进程执行和退出通知。
5. Connection Manager 通过接口调用 Session 方法，并将写入与心跳流量串行化。
6. Session ID 由 Control Plane 生成。Browser 请求不能选择可执行文件，也不能注入环境变量。
7. Control Plane 的 Terminal/Chat Gateway 对 Browser attach 进行认证，并将流量绑定到 Session/Host 所有权。Agent Terminal Manager 处理 tmux 流；Chat Adapter 处理 NDJSON 子进程，无需解析 TUI 输出。
8. Control Plane Chat Store 先提交带序列号的事件，再向 Browser 广播，并在重连后回放已提交的历史。

## 生命周期与恢复

Workspace 创建和重新校验会要求所属 Agent 解析规范化路径，并验证目录是否存在、权限、敏感路径规则、符号链接范围约束以及已配置的允许列表根目录。允许列表为空时，拒绝所有 Workspace 校验。删除仍被任何 Session 引用的 Workspace 会返回 `409`，且绝不会删除远程目录。

创建 Session 需要同一 Host 下已通过校验的 Workspace；Control Plane 将其规范化路径持久化到一条 `creating` 记录中，再进行分发，且不接受 Browser 提供的工作目录。Agent 在启动 tmux 前重新校验该路径，保存自己的 `creating` 记录，启动受控可执行文件，持久化为 `running`，返回 `session.create.accepted`，并发出 `session.started`。Control Plane 和 Agent 都会在 Restart 前重新校验 Workspace；校验失败时不会启动替代进程。

Stop 将业务状态改为 `stopping`，只向目标进程发送信号，持久化为 `stopped`，并返回 `session.stopped`。进程意外退出会产生 `session.exited`。Host 离线绝不意味着 Session 已停止。

每次注册后，Agent 都会发送 `session.list.result`。Control Plane 更新已上报的 Session，并将未上报的活动 Session 标记为 `unknown`。Agent 重启后，Terminal 记录会变为 `unknown`，直至 tmux attach 恢复监控并恢复为 `running`；活动 Chat 记录会变为 `failed`，直至显式 Resume 启动一个新的直接子进程。Browser detach 不会让远程进程退出。Agent 重启后，Terminal 回放使用 reset 和 tmux 重绘；Chat 回放使用 Control Plane 持久化的 ChatEvent，并保持每个 Session 内的序列号稳定。
