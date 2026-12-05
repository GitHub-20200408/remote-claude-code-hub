# Session 固定 Claude UUID、自动恢复与历史删除

## Context

当前删除只清理 Hub 双端数据库和 tmux，服务器上的 Claude 历史会持续堆积。同时，现有 Restart 每次都会生成新的 Claude 原生 UUID，无法表达“一个 Hub Session 就是一个持续任务”。

本次将模型调整为：**一个 Hub Session 固定对应一个 Claude UUID；再次打开自动恢复该 UUID；Delete 可选择只删除这个 UUID 的历史。** 不引入 UUID 集合或独立历史管理页，不进入 Phase 5/6，不提交代码。

## 1. 固定 UUID 并恢复同一任务

- 直接在 Runtime 初始化 Schema 的 `sessions` 表中定义非空、唯一的 `claude_session_id`；Control Plane 无需保存该内部字段。
- Create 时使用 `crypto/rand` 生成标准 UUID，随 Runtime Session 一并持久化，再启动：
  `claude --session-id <uuid>`。
- stopped/exited/failed 后 Restart 读取原 UUID，启动：
  `claude --resume <uuid>`。
  不重新生成 UUID，不使用 `--continue` 或 `--fork-session`。
- 复用现有 ProcessManager/TmuxManager，仅扩展内部启动参数传递；参数继续通过现有 `shellQuote` 安全拼接，不开放客户端传参。
- 在 Runtime 配置校验中拒绝 `session.args` 内的 `--session-id`、`--resume`、`--continue`、`--fork-session` 及对应等号形式，避免覆盖 Hub 的一对一语义。
- 统一打开语义：running/unknown 仍附着现有进程；stopped/exited/failed 的 Open 自动走 Restart，并通过 `--resume` 恢复同一 UUID。前端不再把它表达为启动一个无关的新任务。
- Terminal 仍按现有逻辑创建新进程和新数据流；恢复的是 Claude 会话历史，不重建已销毁的终端输出。

### 预发布数据处理

产品尚未上线，不实现旧 Session 迁移、UUID 重绑定、可空字段或兼容分支。直接调整初始化 Schema；验证环境使用新建的临时数据库，既有开发数据库不作为兼容对象。

关键文件：
- `runtime-agent/internal/storage/migrations/001_init.sql`
- `runtime-agent/internal/session/model.go`
- `runtime-agent/internal/session/store.go`
- `runtime-agent/internal/session/manager.go`
- `runtime-agent/internal/process/manager.go`
- `runtime-agent/internal/process/tmux_linux.go`
- `runtime-agent/internal/config/config.go`

## 2. 删除指定 UUID 的历史

### API 与协议

- REST 扩展为 `DELETE /api/v1/sessions/{id}?delete_history=true`；省略时默认 `false`，非法布尔值返回 400。
- `session.delete` payload 增加显式 `delete_history` 布尔值。
- `session.deleted` 增加 `history_deleted` 布尔值，供 Runtime 幂等重放；REST 成功仍返回空 204。
- 保留现有 Host 在线检查、先 Agent 确认后 Control Plane 删除，以及 Control Plane 记录不存在时返回 204 的行为。

### Runtime 清理顺序

1. 查询 Session 及其非空固定 UUID。
2. 停止目标 Claude/tmux 并关闭 Terminal。
3. 只清理该 UUID 的历史：
   - `CLAUDE_CONFIG_DIR/projects/*/<uuid>.jsonl` 中经元数据验证属于该 UUID 和原始 cwd 的文件；
   - 共享 `CLAUDE_CONFIG_DIR/history.jsonl` 中同时匹配该 UUID 和 cwd/project 的记录。
4. 清理成功后，才执行现有 `DeleteWithCommand` 事务，删除 Runtime Session 并保存 command tombstone。
5. Runtime 返回 `session.deleted`，Control Plane 随后删除自身记录。

历史文件不存在视为已清理，包括“只有共享 history 记录、没有项目 JSONL”的情况。项目 JSONL 删除成功但共享 history 清理失败时，保留双端 Session；重试会跳过已不存在的文件。

停止成功但历史清理失败时，Runtime 将 Session 更新为 `stopped` 并发送 `session.stopped`，避免界面仍错误显示 running。任何清理失败都不得发生 Control Plane 单边删除。

### 文件安全边界

- UUID 只取 Runtime 数据库且必须 canonical 校验，客户端不能传文件路径。
- 配置根目录取实际启动环境中的 `CLAUDE_CONFIG_DIR`；未设置时使用有效 HOME 下的 `.claude`。
- 不依赖项目目录名反向解码 cwd；扫描 projects 的直接子目录寻找精确 UUID 文件，并验证 JSONL 元数据中的 `sessionId/cwd`。发现冲突或无法证明归属时失败关闭。
- 使用 `Lstat` 拒绝软链和非普通文件；禁止 `RemoveAll`，不删除 projects 整目录。
- 共享 history 逐行保留非匹配原始内容，通过同目录临时文件和原子 rename 替换；清理期间发现文件身份、长度或修改时间变化则返回可重试错误。文档注明 V1 无法与不受 Hub 控制的外部 Claude 进程建立完整跨进程写锁。
- 不删除其他 UUID、项目 memory、settings、plugins、cache、`.claude.json` 或 backups。

新增 Runtime Session 历史清理组件及针对性测试，并在 `cmd/agent/main.go` 注入实际配置根目录。

## 3. 前端交互

- 删除确认框新增“同时删除 Claude 历史”勾选项，**默认勾选**，允许取消。
- 明确提示：将删除该任务固定 UUID 对应的服务器历史，操作不可恢复；工作目录和其他 Claude 会话不受影响。
- `deleteSession` 传递布尔参数；成功 Toast 根据选项区分“Session 与 Claude 历史已删除”或“仅 Session 记录已删除”。
- 清理失败时保留 Session 并展示可重试错误，不得显示成功。
- Sessions、Home 和 Terminal 的再次打开入口统一使用“打开/恢复任务”语义；内部复用现有 Restart API，成功后自动连接 Terminal。
- 停止/重启提示改为“之后可恢复同一 Claude 会话”，不再描述为无关的新任务。

关键文件：
- `frontend/src/app/App.tsx`
- `frontend/src/services/api/client.ts`
- `frontend/src/styles/index.css`

## 4. 协议、文档与测试

更新：
- `protocol/session/delete.schema.json`、`deleted.schema.json` 及对应 examples。
- `protocol/README.md`、`docs/technical/session-lifecycle.md`、`docs/technical/terminal-transport.md` 和 V1 主文档中的生命周期说明。

补充测试：
- Runtime 非空 Schema、UUID 持久化、Create/Restart 参数及固定 UUID 不变。
- 配置冲突参数、清理失败保留记录、tombstone 重放。
- 历史清理：无项目文件、只有共享记录、错误 sessionId/cwd、软链、非普通文件、同 cwd 其他 UUID 原样保留。
- Control Plane 查询参数和协议传递、错误映射、双端删除顺序。
- 前端默认勾选、取消勾选、API 参数和失败提示。

## Verification

1. 本机执行完整 `npm run build && npm run test && npm run lint` 和 `git diff --check`。
2. 在 q@build 执行 Runtime/Control Plane 全量 Linux 测试及相关 race 检查。
3. 使用真实 Claude Code 2.1.337 验证：
   - Create 绑定 UUID A，并产生可识别的历史内容；
   - Stop 后 Restart，确认命令使用 `--resume A`，Claude 能读取 A 的上下文；
   - 再次产生内容后仍写入 A，未生成新 UUID；
   - 同 cwd 准备独立 UUID B，Delete A 且 `delete_history=true`；
   - A 的项目 JSONL 和共享 history 匹配记录消失，B 的对应内容及 `.claude.json` 等保持不变；
   - REST 204、后续 GET 404、tmux/Runtime 记录清理和相同请求 ID 重放正常。
4. 使用全新的临时 Runtime 数据库验证，不测试或保留旧 Session 兼容路径。
5. 浏览器工具可用时验证删除勾选和再次打开的实际点击；若不可用，明确区分前端测试与真实 API/WebSocket 验证，不虚报浏览器结果。
