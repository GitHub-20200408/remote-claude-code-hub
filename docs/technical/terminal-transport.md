# Terminal 传输

## 数据路径

```text
xterm.js
  | 通过 WebSocket 传输 JSON 控制消息和 Binary Frame
  v
Control Plane Terminal Gateway
  | 通过经过身份验证的 Agent WebSocket 传输 JSON 控制消息和 Binary Frame
  v
Runtime Agent Session Manager / Terminal Manager
  | PTY 挂接
  v
Agent 管理的 tmux Session -> Claude Code CLI
```

Browser 连接只能到达 Control Plane。Terminal 数据绝不会绕过 Agent 连接，也不会从 Browser 直接传往 tmux。

## 控制消息

- `terminal.attach` / `terminal.attached` 建立或恢复终端流。
- `terminal.resize` 更改所挂接 PTY 和 tmux 窗口的大小，最大限制为 500 列、200 行。
- `terminal.detach` 释放 Browser 路由，而不停止 Agent 终端读取器、tmux Session 或 Claude 进程。

控制消息使用通用 JSON Envelope。输入和输出使用 [Binary Frame v1](../../protocol/terminal/binary-frame.md)，具有 20 字节大端标头、可变长度 Session ID、输出序号，且每帧载荷最大为 64 KiB。

## 身份验证和路由

Browser 仅在首个 `terminal.attach` 载荷中发送其 Browser Token。Control Plane 使用恒定时间比较，将其与从 `browser_auth.token_file` 加载的令牌进行比较，然后在将 attach 转发给 Agent 之前移除该令牌。URL、Binary Frame、示例或日志中均不接受令牌。

这是 V1 的单个管理 Terminal 凭据，而不是按用户划分的身份验证或 Session 归属。完整身份和令牌生命周期加固仍属于 第 7 阶段 的工作。

Control Plane 将每个 Browser 挂接绑定到 Session 及其 Host。它会拒绝发往其他 Session 的输入、来自其他 Agent 的输出以及未知的 Session 路由。Agent 仅接受发往本地已挂接 tmux Session 的输入。Session 状态事件保留现有的 Host 归属检查。

## 输出缓存、重放和背压

- 每个 Agent 终端流在内存中最多保留 2 MiB 的最近输出。
- 对于每个新的 Agent 终端流，输出序号均从 1 开始。
- `after_sequence` 请求重放晚于 Browser 最后应用帧的输出。
- 在 attach 响应尚未完成时，Control Plane 最多缓冲 2 MiB，然后在切换到实时转发之前对待处理输出排序并去重。
- 已应用序号的重放帧和实时帧会被丢弃。
- 写入截止时间为五秒。缓慢或失败的连接会被关闭，而不是创建无界队列。

`reset=true` 表示 Browser 必须先清除 xterm.js 并将其本地序号重置为零，再应用输出。当请求的序号超前于 Agent 流或早于保留的缓存时，就会发生重置。

## 断连和 Agent 重启

关闭 Browser 标签页不会停止 Claude：Agent 会保持其 tmux attach 读取器和有界缓存运行。重新打开 Browser 时，会重放缓存中保留的缺失输出，并继续输入/输出。

Agent 进程重启会销毁其内存缓存和终端流状态，但 tmux Session 会保留。下次 attach 时，Agent 恢复进程监控，将本地 Session 从 `unknown` 更改为 `running`，挂接新的 PTY，并返回 `reset=true`。Browser 清除内容并显示 tmux 重绘画面。对于 Agent 停机期间产生的输出，超出当前 tmux 终端画面之外的部分不予保证。

停止 Session 仅终止其指定名称的 tmux Session、关闭其终端读取器，并保留现有的已停止状态和命令幂等性行为。窗格自然退出时，会在可用的情况下记录 `pane_dead_status`，并发出 `session.exited`。

重启不同于重连：它仅适用于处于 `stopped`（已停止）、`exited`（已退出）或 `failed`（失败）状态的 Session。Control Plane 关闭旧的 Browser 挂接，Browser 在重启后打开新的 Terminal 连接。Claude 保留 Session 的稳定 UUID：已有对话使用 `--resume <uuid>` 启动，而空对话使用 `--session-id <uuid>` 启动。历史检查失败时不会启动替代进程。新的 Agent 流从序号 1 开始；`reset=true` 会在重放前清除 xterm。删除 Session 会以不可重试的错误关闭其 Browser 挂接，并在 Control Plane 记录删除后拒绝迟到的输出。可选的 Claude 历史删除不会改变 Terminal 序号或重放规则。

## 验证

第 4 阶段 的测试层次包括：

- 两个 Go 模块和 TypeScript 中的 Binary Frame 格式错误输入、限制和序号测试。
- Browser Gateway 身份验证、Host 归属、输入 Session 验证、attach 时排序和重复抑制测试。
- Runtime attach、有界缓存、重放、大小调整、detach 和 WebSocket 消息测试。
- 真实 Linux tmux 进程测试，涵盖重复创建、重启后 attach、自然退出和隔离停止。
- 完整的 REST -> Agent -> tmux -> Browser WebSocket 测试，涵盖确定性的终端输入/输出、大小调整、重连、真实 Agent 重启和真实 Claude Code 输出。
- 针对 Control Plane 和 Runtime Agent Terminal 路径的 Linux 竞态测试。
- 前端编解码器、重连/重置、渲染、lint 和生产构建检查。

Workspace 允许列表强制执行、完整用户身份、TLS 部署和结构化 Chat 不在 第 4 阶段 范围内。
