# 待决问题

以下问题在 Phase 6 之后仍有意保持未决。

| 问题 | 计划阶段 | 所需证据或产出 |
| --- | --- | --- |
| 现实可行的并发和延迟目标是什么？ | Phase 7 加固 | 集成/负载测试的测量结果；不作缺乏依据的性能承诺。 |
| bootstrap Token 应如何演进为按 Agent 轮换和吊销？ | Phase 7 | 持久化凭据设计、Token 哈希/吊销行为、轮换流程和安全测试。 |

Agent 本地 Session 和命令持久化使用 SQLite。ADR-013、Binary Frame v1 和 ADR-014 结构化 Chat 均已实现，并通过真实 Claude Code 验证。Chat 回放仅限于 Control Plane 已提交的事件；不承诺 Agent 硬崩溃场景下的精确一次投递。完整的用户身份体系和按用户划分的 Session 所有权仍属于 Phase 7 加固工作。
