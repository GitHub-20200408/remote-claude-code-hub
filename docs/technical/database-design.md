# 数据库设计

## 原则

两个服务都使用 SQLite，每个进程使用一个已配置的连接，并启用外键、五秒忙等待超时和 WAL 日志。SQL 迁移嵌入在二进制文件中，按文件名顺序以事务方式应用。迁移版本记录在 `schema_migrations` 中。

Control Plane 和 Runtime Agent 数据库在物理上相互独立。不存在跨数据库查询或共享的 ORM 结构。时间值以 UTC RFC3339Nano 文本存储。

## Control Plane

### hosts

存储稳定的 Agent/Host 身份、主机名、操作系统、架构、Agent 版本、在线状态、上次心跳和初始注册时间。`agent_id` 唯一。Control Plane 每次启动时，都会在接受 Agent 连接之前将先前在线的 Host 标记为离线；注册和心跳会使当前代次恢复在线。

删除 Host 必须同时满足数据库状态为离线且没有活动 Agent 连接。存在关联数据时，未经确认的请求会返回其 Session、Workspace 和 ChatEvent 数量，而不更改数据。经确认的删除会持有 Host 管理器锁，并使用一个 SQLite 事务依次删除 Session、Workspace，最后删除 Host。ChatEvent 通过其 Session 外键级联删除。任何失败都会回滚整个操作；删除不存在的 Host 具有幂等性。无需迁移。

### workspaces

存储 Workspace ID、Host 归属、显示名称、由 Agent 解析的规范路径、验证时间戳/错误和时间戳。`(host_id, path)` 唯一。`last_used_at` 根据关联的 Session 推导，而不是冗余存储。任何被 Session 引用的 Workspace 都不能删除；删除操作绝不会修改远程目录。

### sessions

存储由 Control Plane 生成的 Session ID、HTTP 请求 ID、Host、可选 Workspace 引用、名称、`terminal/chat` 模式、状态、工作目录、进程 ID、退出码和时间戳。新 Session 需要经过验证的 Workspace，并默认为 Terminal。`request_id` 唯一，用于保证 HTTP 幂等性。索引覆盖 Host、状态和 Workspace 查询。

Control Plane 存储业务归属和生命周期状态。它不会假定 Host 断连就意味着远程进程已停止。

### chat_events

存储由 Hub 管理的结构化 Chat 事件，以 `(session_id, sequence)` 为主键，并保证 `event_id` 全局唯一。载荷为 JSON，时间戳使用 UTC RFC3339Nano。Control Plane 分配每个 Session 的下一个序号，并在广播前提交。ID 相同的重复事件具有幂等性；内容冲突则会被拒绝。重放时从排他游标之后开始，按序号排序。Session 外键使用 `ON DELETE CASCADE`；ChatEvent 序号不会因重连、模式切换、文件恢复或 Agent 重启而重置。

迁移 `003_chat.sql` 创建仅追加的事件日志。迁移 `004_chat_commands.sql` 重建其类型约束以添加 `command_result`，同时原样复制每条现有事件。文件恢复会追加一条结果，绝不会删除或重新编号先前的事件。此表有意不包含命令目录和待处理请求状态，因为它们仅描述当前 Claude 进程。

## Runtime Agent

### sessions

存储由 Control Plane 生成的 Session ID、可选 Workspace ID、`terminal/chat` 模式、本地状态、规范工作目录、进程 ID、退出码和时间戳。Agent 启动时，活动 Terminal 记录会变为 `unknown`，以便通过 tmux attach 恢复；活动 Chat 记录会变为 `failed`，需要显式 Resume。

### command_records

存储 `request_id`、命令类型、Session ID、状态和序列化结果。请求 ID 唯一，使创建、停止、重启、删除和模式切换的重试在 Agent 重启后仍然安全。重复发送已接受的创建或切换请求会返回已存储的结果，而不会启动第二个进程。

## 延后处理的数据库结构工作

用户归属、Agent 凭据持久化/吊销、审计日志和持久化的 Terminal 输出历史将在各自阶段添加，而不是现在创建未使用的表。第 6 阶段 会在 Control Plane 中持久保存结构化 ChatEvent，但不会添加 Agent 端的离线出站事件日志。
