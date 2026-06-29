# Agent Split Notes

| File | Boundary |
|---|---|
| `loop.go` | `Agent` 主体、构造与剩余基础设施；不再承载完整 turn 执行链。 |
| `turn.go` | turn 基础模型与生命周期：`TurnRequest`、`TurnOptions`、`TurnDelivery`、`activeTurnContext`。 |
| `turn_exec.go` | turn 执行主链：prepare、slash/plan 分流、runner、tool iteration、stream path、forced final delivery。 |
| `turn_sink.go` | turn 输出事件边界：`TurnEvent`、`TurnSink`、buffered/composite/context sink。 |
| `turn_termination.go` | turn 终止语义：termination metadata、错误分类、timeout/cancel/panic/final append。 |
| `post_turn_hooks.go` | turn 完成后的旁路副作用：FTS、AutoPersist、SkillsLearner。 |
| `web_facade.go` | Web 输入进入 turn 的 facade：web chat、stream、steer、session token recovery。 |
| `web_sessions.go` | Web 会话控制面：history、list、rename、delete、move。 |
| `bus_facade.go` | bus/channel 入口 facade：`HandleMessage`、`HandleMessageStream`、inbound steer。 |
| `channel_policy.go` | client/channel 差异策略：caps、sender/client params、split reply/media 相关 hint。 |
| `agent_config.go` | Agent runtime config/accessor：prompt mode、tool allowlist、workspace/home、热更新。 |
| `agent_skills.go` | skills hydration 与 context reload：skills summary、workspace store refresh、builder rebuild。 |

