# 当前激活 Claude UUID 绑定

## Context

Hub Session 表示持续运行的任务，而不是创建时那一次 Claude 历史。用户可以在 Claude Code 内通过 `/resume` 切换历史会话，因此当前固定 UUID 的实现会导致 Stop/Restart 恢复到旧历史、Delete 删除旧历史。目标是持续追踪当前激活 UUID，并只对该 UUID 执行恢复和删除。不保留旧 Session 数据兼容，不改前端交互或 Control Plane 协议。

## 实现

1. **读取 Claude 官方会话注册表**
   - 新增 `runtime-agent/internal/history/session_registry.go`，只读 `$CLAUDE_CONFIG_DIR/sessions/<pane_pid>.json` 的白名单字段：`pid`、`sessionId`、`cwd`、`procStart`。
   - 与现有 `history.NewCleaner` 共用已经解析的绝对配置根目录，在 `cmd/agent/main.go` 注入 Runtime；不读取消息正文、Terminal 文本或猜测最新 JSONL。
   - 文件缺失/短暂半写时稍后重试；拒绝软链、非普通文件、超限内容，以及 PID、cwd、UUID、进程启动身份不匹配的记录。使用 pane PID 与 `/proc` 启动信息排除进程重启后的陈旧 PID 文件。
   - 保留现有 `history.Cleaner.Delete`，删除目标仍是单个 UUID 的项目 JSONL 与共享 `history.jsonl` 精确记录。

2. **独立追踪当前 UUID**
   - 在 `session.Manager` 管理每个 Hub Session 的短周期 tracker。Create、Restart、Terminal 重新 Attach 成功并取得 pane PID 后启动；重复 Attach 不重复启动，进程 PID 改变时取消旧 tracker。
   - tracker 只提交经过校验且不同于当前值的 UUID。`Store` 增加带 Hub Session ID、PID、旧 UUID 条件的原子更新，过期 tracker 不得覆盖新进程状态；A→B→A 必须允许。
   - 观测失败不影响 Terminal 和进程运行，后续继续重试。多个 Hub Session 可以绑定同一个 Claude UUID，与 Claude 本身允许从不同入口恢复同一历史保持一致；每个 Hub Session 独立保存自己的当前绑定，勾选历史删除仍只处理删除时的绑定 UUID。
   - 测试 Manager 默认不启动真实观测器，避免现有 helper 进程访问开发者 HOME；生产入口显式注入。

3. **生命周期最终同步**
   - Stop/Delete 在 tracker 停止后、Claude 进程仍存活时进行最后一次注册表同步，再读取最新 Store 记录。
   - Agent 重启后通过现有 tmux Attach 恢复 pane PID 和 tracker。Stop/Delete 遇到已脱离内存的 tmux 进程时先 Attach，再最终同步。
   - Restart 始终使用最新持久化 UUID 执行 `claude --resume <uuid>`，不生成替代 UUID，不使用 `--fork-session`。
   - Delete 在历史清理前重新读取当前 UUID，只删除该激活历史；此前切换过的 A 历史保留。保留现有停止、清理失败可重试、tombstone 重放及 Control Plane 确认后删除顺序。
   - 进程自然退出时停止 tracker 并完成同步。若进程/注册表已消失且存在未确认切换，不删历史的 Stop/Delete 可继续；勾选历史删除不得猜测清理旧 UUID，应返回可重试错误并保留 Session。

4. **文档语义**
   - 更新 `docs/REMOTE_CLAUDE_CODE_HUB_V1.md`、`docs/technical/session-lifecycle.md`、`docs/architecture/module-design.md`，把“不变 UUID”改为“当前激活 UUID”。
   - `claude_session_id` 字段仍只存当前绑定，不保存历史 UUID 集合；预发布初始化 Schema 不增加旧数据迁移。无需新增 Wire 消息或前端显示。

## 验证

- 单元测试：注册表缺失/半写/软链/非法元数据/PID 复用，A→B→A、过期 PID 更新、UUID 共享、Agent 重连恢复、Stop/Restart 最新绑定、Delete 只清理最新 UUID、失败重试和 tombstone 幂等。
- Linux 执行 Runtime 全量 test/race/vet，前端 build/test/lint 和协议校验保持通过。
- 使用 `q@build` 的隔离 Claude Code 2.1.337：先确认 `/resume` 前后注册表确实更新且进程身份字段稳定；创建同一 Hub 任务 A→B，验证 DB 当前 UUID 为 B、Stop/Restart 恢复 B；再切回 A 验证回切。最终勾选删除当前 UUID，验证当前项目 JSONL/共享 history 清除，另一次历史及全局配置保留。
- 验证自然退出与 Agent 重启后的追踪；同 cwd 双 Hub 选择同一 UUID 时双方都能同步当前绑定，正常退出后可恢复最后确认的 UUID。
- 浏览器补验 Resume 与默认勾选删除流程。未经用户要求不提交代码，不进入 Phase 5/6。
