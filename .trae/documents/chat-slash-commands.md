# Chat 斜杠命令实施计划

## Context

当前 Chat 会把 `/model`、`/usage`、`/rewind` 当普通用户消息发送，既不会执行对应功能，还可能错误进入 generating 状态。目标是在现有结构化 Chat 中提供命令发现、参数输入、执行反馈和必要确认，尽量复用 Claude Code 官方能力。

不承诺与 TUI 全部命令完全等价：官方 Agent SDK 的文件恢复不会回滚对话，也不能撤销 Bash 或多数 Subagent 改动；`/usage` 的订阅额度只有在官方结构化数据实际可用时才展示。未完成验证的能力明确标记或隐藏，不解析 TUI 文本、不伪造结果。

## 推荐方案

继续使用现有 Go Runtime 直接驱动 CLI 的 raw NDJSON/control protocol，不引入 Node SDK sidecar。先通过真实 Claude Code PoC 锁定线上协议，再实现“非持久化命令目录 + 独立命令请求 + 持久化命令结果”。首批覆盖命令菜单、`/model`、`/usage` 和文件级 `/rewind`，为后续 prompt 类技能及其他控制命令保留扩展点。

### 1. 真实接口 PoC 闸门

在隔离配置、隔离工作区和临时文件上使用当前 Claude Code 2.1.337 采集原始 NDJSON，不先改产品代码：

- **命令发现**：确认 init/控制响应是否包含可用 slash commands、描述、参数与模型选项；记录出现时机和版本约束。不能发现时只列出已有实测执行器的命令，不硬编码伪造全量目录。
- **`/model`**：验证 streaming input 下 `set_model` 对应的 control request/response、错误响应、下一轮实际模型，以及 Restart/Resume 后的状态。模型列表不可发现时接受用户输入的模型别名，不写死型号。
- **`/usage`**：确认 result 中 usage、cost、model usage 的真实字段，并单独验证 session cost、plan limits、activity 是否存在官方结构化来源。turn token/cost 不得冒充订阅额度；无来源的区块不展示。
- **`/rewind`**：验证 checkpoint 启用参数、`replay-user-messages`、真实 user message UUID 与 Hub `client_message_id` 的稳定关联，以及 rewind 请求/响应、迟到响应和重复请求。无法关联到真实 checkpoint 的消息不能作为恢复目标。
- 覆盖未知命令、无效参数、控制请求超时、进程退出和旧版本不支持。PoC 未通过的命令不进入可执行列表。

### 2. 协议与兼容性

在 `protocol/chat/` 增加独立消息定义并更新 fixtures、`scripts/validate-protocol.mjs`：

- `chat.commands.list` / `chat.commands.list.result`：按当前进程实时发现命令；不写入 ChatEvent，避免 replay 旧目录。
- `chat.command` / `chat.command.accepted`：包含 `client_command_id`、命令名和结构化参数；accepted 仅表示请求已接受，不表示执行完成。
- 新 `command_result` ChatEvent：包含命令关联 ID、成功/失败状态和类型化结果；模型变化继续通过持久化 `status_change.model` 广播。
- 按需扩展 `user_message` 的真实 Claude UUID、`completed` 的官方 usage/cost 字段；字段以 PoC 为准，旧事件保持可回放。
- 在 attach/list 协商能力；旧 Agent 或不支持版本返回稳定 `COMMAND_UNSUPPORTED`，前端隐藏命令入口而非断开 Chat。
- 同步收敛 `protocol/common/error.schema.json` 中已使用但遗漏的 Chat 错误码。

### 3. Runtime 执行层

关键文件：

- `runtime-agent/internal/chat/session.go`
- `runtime-agent/internal/chat/adapter.go`
- `runtime-agent/internal/chat/events.go`
- `runtime-agent/internal/session/manager.go`
- `runtime-agent/internal/connection/websocket.go`
- `runtime-agent/internal/config/config.go`

实施要点：

- 复用 `Session.writeJSON`、`readStdout`、generation/PID 校验，增加 `request_id → pending command` 关联、`control_response` 解码、超时与退出清理；不再把控制响应当普通噪声忽略。
- 为命令定义窄执行接口和白名单。`/model`、`/usage`、文件恢复不调用 `Session.Send`，因此不会生成虚假的 user_message/generating；只有官方确认 prompt-backed 的技能才可复用 Send。
- `/model` 成功后以官方响应或后续 init/result 的真实模型为准，发出模型状态；不直接相信浏览器传入值。
- `/usage` 原样映射官方字段，按“本轮/本会话/订阅额度”分块，缺失数据不推测。
- 文件恢复仅在 idle 状态执行，后端强制校验有效 checkpoint UUID 和确认标记；复用 Session 生命周期串行化，防止与 Stop/Restart/SwitchMode 交错。
- Chat 启动时按 PoC 启用 checkpoint 与 user UUID replay；既有历史没有可用 checkpoint 时返回明确错误。
- `client_command_id` 用于幂等关联。断线后清理浏览器 pending 并提示“结果未知”，只通过持久化事件恢复已完成结果，绝不自动重发文件恢复命令。

### 4. Control Plane 持久化与广播

关键文件：

- `control-plane/internal/chat/gateway.go`
- `control-plane/internal/chat/messages.go`
- `control-plane/internal/chat/model.go`
- `control-plane/internal/chat/store.go`
- `control-plane/internal/storage/migrations/`
- `control-plane/internal/agent/service.go`

复用 `validatePeerSession`、Host ownership 和 `AgentGateway.SendCommand` correlation。命令目录请求直接返回；命令结果沿用先提交数据库、再广播的顺序，所有 browser peers 看到相同 sequence。

新增 migration 扩展 `chat_events` 类型约束，保留旧数据。文件恢复不删除或重写 `chat_events`，不回退 sequence、不改变 Claude UUID；追加结果事件说明恢复目标与实际效果，使实时连接和 replay 一致。

### 5. 前端命令体验

关键文件：

- `frontend/src/services/websocket/chatConnection.ts`
- `frontend/src/features/chat/ChatPanel.tsx`
- `frontend/src/features/chat/chatReducer.ts`
- `frontend/src/features/chat/ChatTranscript.tsx`
- `frontend/src/components/ui/Dialog.tsx`
- `frontend/src/styles/index.css`

实施要点：

- 在 Composer 中，只有消息以 `/` 开头时打开命令菜单，支持过滤、上下方向键、Tab/Enter 选择、Escape 关闭及输入法保护；菜单打开时 Enter 不直接发送普通消息。
- 目录来自当前 Runtime 能力，显示描述、参数要求及不可用原因；旧端无能力时不影响普通 Chat。
- `ChatConnection` 为 list/command 增加独立 pending/callback，区分 accepted、最终结果和连接错误，断线不自动重放命令。
- 增加系统命令结果卡片。`/usage` 使用结构化定义列表；`/model` 更新可见模型状态，不让旧 completion 摘要遮住新模型。
- `/rewind` 打开 Hub 自己的确认界面：列出已关联真实 UUID 的用户消息，明确“只恢复文件，不回滚对话；不覆盖 Bash 和多数 Subagent 改动”。复用 Dialog/Button，执行期间防止重复提交。
- 修正 reducer 的未知事件处理：即使暂不识别事件类型，也推进 `lastSequence` 和去重状态，避免新增事件触发永久 sequence gap。
- 保持 append-only transcript；文件恢复后追加拿结果，不假装 Claude 对话也已回滚。

## 后续扩展边界

同一命令目录和执行框架可逐步接入 `/compact`、`/plan`、`/clear`、自定义 Skills 等，但每个命令必须分类为 prompt-backed 或独立控制命令并单独验证。依赖交互式 TUI、账号网页或系统对话框的能力继续引导到 Terminal/对应设置页，不为了“覆盖率”模拟。

## 验证

1. **协议**：正反向 fixtures、Schema 校验、旧版本/未知命令和错误码测试。
2. **Runtime**：control response 关联、乱序/迟到/重复响应、超时、进程退出、模型切换后继续多轮、checkpoint UUID 关联、无效恢复目标及旧 generation 过滤。
3. **Control Plane**：新 migration、事件去重、连续 sequence、replay、多 peer 一致性、断线后完成结果不重复执行。
4. **前端**：命令菜单键盘与移动端、pending/disabled、确认框、模型/usage 结果、live 与 replay reducer 一致性；运行 `npm run build`、`npm test`、`npm run lint`。
5. **真实 E2E**：在隔离工作区验证 `/model` 下一轮实际生效；核对 `/usage` 每个展示字段的官方来源；通过 Write/Edit 产生文件变更后按 UUID 恢复并检查文件字节，确认 Bash 改动保留、对话仍可继续；双浏览器、刷新和断线场景均无重复执行。
6. 回归普通 Send、Stop generating、Stop/Restart、Terminal/Chat 切换与空会话启动，更新架构和协议文档。保留 `http://127.0.0.1:5176` 预览，不主动提交代码。

## Sources

- [Claude Code Commands](https://code.claude.com/docs/en/commands)
- [Agent SDK Configuration](https://code.claude.com/docs/en/agent-sdk/configuration)
- [Agent SDK File Checkpointing](https://code.claude.com/docs/en/agent-sdk/file-checkpointing)
- [Claude Code Headless Mode](https://code.claude.com/docs/en/headless)
