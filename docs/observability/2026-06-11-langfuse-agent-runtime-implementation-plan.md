# FastClaw Langfuse Runtime Observability Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 FastClaw 增加基于 OpenTelemetry 的 Langfuse runtime 可观测主链路，并把 skill 相关观测纳入统一 trace/observation 模型。

**Architecture:** 新增 `internal/observability` 作为独立基础设施层，在 gateway/bootstrap 负责初始化 tracer provider，在入口层创建 turn trace，在 provider 装饰器中统一生成 generation，在 tool / skill / subagent 锚点上补 observation。内部现有 `session_events`、`usage.Meter`、SSE 保持不变，Langfuse 仅作为外部观测平面。

**Tech Stack:** Go 1.25、OpenTelemetry Go SDK、OTLP/HTTP exporter、现有 FastClaw gateway/agent/provider/tools 架构。

---

## 文件结构

### 新增文件

- Create: `internal/observability/config.go`
  - 负责观测配置结构、默认值、导出器类型、capture/redaction 选项。
- Create: `internal/observability/attrs.go`
  - 统一封装 `langfuse.*` 和内部 `fastclaw.*` 属性命名。
- Create: `internal/observability/context.go`
  - 定义 turn metadata、trace context 注入/提取、span attribute 复制。
- Create: `internal/observability/noop.go`
  - 定义关闭观测时的空实现，避免主链路分支散落。
- Create: `internal/observability/bootstrap.go`
  - 初始化 tracer provider、OTLP exporter、resource attributes、flush/shutdown。
- Create: `internal/observability/tracer.go`
  - 定义 `RuntimeTracer` 接口与 `StartTurn` / `StartChild` / `RecordEvent` 封装。
- Create: `internal/observability/provider.go`
  - 提供 `provider.Provider` 装饰器，统一 generation 埋点。
- Create: `internal/observability/redact.go`
  - 负责消息、tool payload、metadata、附件元信息的脱敏和截断。
- Create: `internal/observability/skill.go`
  - 负责 `skill.catalog_refresh`、`skill.load`、`skill.install_sync`、`skill.exec` 元数据封装。
- Create: `internal/observability/config_test.go`
- Create: `internal/observability/provider_test.go`
- Create: `internal/observability/redact_test.go`
- Create: `internal/observability/tracer_test.go`

### 修改文件

- Modify: `internal/config/config.go`
  - 新增 `ObservabilityCfg` 挂到全局 `Config`。
- Modify: `internal/config/env.go`
  - 新增 `FASTCLAW_OBSERVABILITY_*`、`FASTCLAW_LANGFUSE_*` 环境变量读取。
- Modify: `internal/gateway/gateway.go`
  - gateway boot 时初始化 observability provider，shutdown 时 flush。
- Modify: `internal/agent/manager.go`
  - 在 `buildAgent` 中包装 provider，并把 runtime tracer 注入 agent。
- Modify: `internal/agent/loop.go`
  - 入口 turn 级 helper、`context.prepare`、`skill.catalog_refresh`、`post_turn`、`trace_ref` 锚点。
- Modify: `internal/agent/sdkbridge.go`
  - tool 执行链路补统一 tool observation 元数据。
- Modify: `internal/agent/subagent.go`
  - 创建 `subagent.run` / `subagent.iteration` 观测。
- Modify: `internal/agent/tools/load_skill.go`
  - 为 `load_skill` 增强 skill-specific 观测字段。
- Modify: `internal/agent/tools/exec.go`
  - 识别 `/skills/<name>/` 模式，补 `skill.exec` 元数据。
- Modify: `internal/agent/skills.go`
  - 在 `refreshSkillsFromStore` / `ReloadWorkspaceFiles` 注入 `skill.catalog_refresh` 元数据。
- Modify: `internal/agent/bundled_skills.go`
  - 在 bundled install/upgrade/skip 路径暴露 `skill.install_sync` 锚点。
- Modify: `docs/observability/2026-06-11-langfuse-agent-runtime-design.md`
  - 保持总览图、层级图和实现计划入口一致。

### 可选新增测试文件

- Create: `internal/agent/tools/exec_observability_test.go`
- Create: `internal/agent/skills_observability_test.go`
- Create: `internal/agent/subagent_observability_test.go`
- Create: `internal/gateway/observability_test.go`

---

### Task 1: 同步设计文档总览图

**Files:**
- Modify: `docs/observability/2026-06-11-langfuse-agent-runtime-design.md`

- [ ] **Step 1: 校对 6.2 Mermaid 总览图与 8.3 skill 观测设计保持一致**

```mermaid
flowchart LR
    A[Web/API/IM/Cron Entry] --> B[RuntimeTracer StartTurn]
    B --> C[agent.turn Root Span]
    C --> D[context.prepare Span]
    D --> D1[skill.catalog_refresh]
    C --> E[react.iteration Span]
    E --> F[llm.generation]
    E --> G[tool.exec spans]
    E --> G1[skill.load]
    E --> G2[skill.exec]
    E --> H[subagent.run span]
    C --> I[post_turn Span]
    C --> J[ChatEvent projector]
    J --> K[session_events]
    N[Skill Install or Sync Lifecycle] --> N1[skill.install_sync spans]
    C --> L[OTel Batch Exporter]
    N1 --> L
    L --> M[Langfuse OTLP Endpoint]
```

- [ ] **Step 2: 校对 8.1 per-turn 层级图与 6.2 总览图语义一致**

```text
agent.turn
  ├─ context.prepare
  │    └─ skill.catalog_refresh
  ├─ react.iteration[1]
  │    ├─ llm.generation
  │    ├─ tool.read_file
  │    ├─ tool.web_fetch
  │    ├─ skill.load(name=find-skills)
  │    ├─ skill.exec(name=find-skills)   # 可选
  │    └─ subagent.run
  ├─ react.iteration[2]
  │    ├─ llm.generation
  │    ├─ tool.exec
  │    ├─ skill.load(name=skill-creator)
  │    └─ skill.exec(name=skill-creator) # 可选
  └─ post_turn
```

- [ ] **Step 3: 检查文档无诊断错误**

Run: `go test ./... >/dev/null 2>&1 || true`
Expected: 本步骤不依赖代码实现，文档本身无编辑器诊断即可；如需单独验证，使用编辑器 diagnostics 为准。

- [ ] **Step 4: 提交文档同步**

```bash
git add docs/observability/2026-06-11-langfuse-agent-runtime-design.md
git commit -m "docs: sync langfuse observability diagrams"
```

### Task 2: 新增 observability 模块骨架

**Files:**
- Create: `internal/observability/config.go`
- Create: `internal/observability/attrs.go`
- Create: `internal/observability/context.go`
- Create: `internal/observability/noop.go`
- Create: `internal/observability/tracer.go`
- Create: `internal/observability/config_test.go`
- Create: `internal/observability/tracer_test.go`

- [ ] **Step 1: 定义观测配置结构与默认值**

```go
package observability

type ExporterKind string

const (
	ExporterNoop            ExporterKind = "noop"
	ExporterLangfuseOTLPHTTP ExporterKind = "langfuse_otlp_http"
	ExporterOTLPHTTP        ExporterKind = "otlp_http"
)

type CaptureConfig struct {
	Input        bool
	Output       bool
	ToolArgs     bool
	ToolResult   bool
	Thinking     bool
	Attachments  bool
}

type RedactionConfig struct {
	Mode string
	MaxTextBytes int
}

type Config struct {
	Enabled      bool
	Exporter     ExporterKind
	OTLPEndpoint string
	ServiceName  string
	Environment  string
	SampleRatio  float64
	TraceLink    bool
	Capture      CaptureConfig
	Redaction    RedactionConfig
}
```

- [ ] **Step 2: 定义统一 tracer 接口与空实现**

```go
package observability

import "context"

type TurnMeta struct {
	TurnID        string
	AgentID       string
	AgentName     string
	OwnerUserID   string
	ChatterUserID string
	SessionID     string
	Channel       string
	Source        string
	PromptMode    string
}

type RuntimeTracer interface {
	Enabled() bool
	StartTurn(ctx context.Context, meta TurnMeta) (context.Context, TurnHandle)
	StartChild(ctx context.Context, name string, attrs map[string]any) (context.Context, SpanHandle)
	RecordEvent(ctx context.Context, name string, attrs map[string]any)
	Shutdown(ctx context.Context) error
}
```

- [ ] **Step 3: 定义 trace attrs 注入和提取工具**

```go
package observability

type TraceAttrs struct {
	UserID      string
	SessionID   string
	TraceName   string
	Release     string
	Environment string
	Tags        []string
	Metadata    map[string]any
}
```

- [ ] **Step 4: 先写通过空实现的单元测试**

```go
func TestNoopTracerStartTurnDoesNotPanic(t *testing.T) {
	tr := NewNoopTracer()
	ctx, turn := tr.StartTurn(context.Background(), TurnMeta{TurnID: "t-1"})
	if ctx == nil || turn == nil {
		t.Fatal("noop tracer should return non-nil context and handle")
	}
}
```

- [ ] **Step 5: 运行窄测试**

Run: `go test ./internal/observability -run 'TestNoopTracerStartTurnDoesNotPanic|TestDefaultConfig' -v`
Expected: PASS

- [ ] **Step 6: 提交骨架模块**

```bash
git add internal/observability
git commit -m "feat: add observability module skeleton"
```

### Task 3: 接入配置与 gateway bootstrap 生命周期

**Files:**
- Modify: `internal/config/config.go`
- Modify: `internal/config/env.go`
- Create: `internal/observability/bootstrap.go`
- Modify: `internal/gateway/gateway.go`
- Test: `internal/observability/config_test.go`
- Test: `internal/gateway/observability_test.go`

- [ ] **Step 1: 在全局配置中新增 ObservabilityCfg**

```go
type ObservabilityCfg struct {
	Enabled      bool   `json:"enabled,omitempty"`
	Exporter     string `json:"exporter,omitempty"`
	OTLPEndpoint string `json:"otlpEndpoint,omitempty"`
	Environment  string `json:"environment,omitempty"`
	ServiceName  string `json:"serviceName,omitempty"`
	SampleRatio  float64 `json:"sampleRatio,omitempty"`
	TraceLink    bool   `json:"traceLink,omitempty"`
}
```

- [ ] **Step 2: 在 EnvConfig 中新增 FASTCLAW_OBSERVABILITY_* 读取**

```go
type EnvObservability struct {
	Enabled      bool
	Exporter     string
	OTLPEndpoint string
	Environment  string
	ServiceName  string
	SampleRatio  float64
	LangfuseBaseURL string
	LangfusePublicKey string
	LangfuseSecretKey string
}
```

- [ ] **Step 3: 在 bootstrap.go 封装 provider 初始化与 shutdown**

```go
func Bootstrap(cfg Config, version string) (RuntimeTracer, error) {
	if !cfg.Enabled {
		return NewNoopTracer(), nil
	}
	// 初始化 resource / exporter / tracer provider
	return newOTelTracer(cfg, version)
}
```

- [ ] **Step 4: 在 Gateway 上持有 RuntimeTracer，并在 Run/关闭路径 flush**

```go
type Gateway struct {
	// ...existing fields...
	tracer observability.RuntimeTracer
}
```

- [ ] **Step 5: 写初始化与关闭的测试**

```go
func TestBootstrapDisabledReturnsNoop(t *testing.T) {
	tr, err := Bootstrap(Config{Enabled: false}, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.ValueOf(tr).IsValid() {
		t.Fatal("expected valid tracer")
	}
}
```

- [ ] **Step 6: 运行窄测试**

Run: `go test ./internal/observability ./internal/gateway -run 'TestBootstrapDisabledReturnsNoop|TestGateway.*Observability' -v`
Expected: PASS

- [ ] **Step 7: 提交 gateway/bootstrap 接入**

```bash
git add internal/config/config.go internal/config/env.go internal/gateway/gateway.go internal/observability/bootstrap.go internal/observability/config_test.go internal/gateway/observability_test.go
git commit -m "feat: bootstrap observability in gateway"
```

### Task 4: 入口层 turn trace 与 context.prepare / post_turn 锚点

**Files:**
- Modify: `internal/setup/handlers.go`
- Modify: `internal/api/openai.go`
- Modify: `internal/gateway/gateway.go`
- Modify: `internal/agent/loop.go`
- Test: `internal/agent/loop_observability_test.go`

- [ ] **Step 1: 在 Web/API/bus 三类入口统一构造 TurnMeta**

```go
meta := observability.TurnMeta{
	TurnID:        sessionKey,
	AgentID:       ag.Name(),
	OwnerUserID:   ag.OwnerUserID(),
	ChatterUserID: uid,
	SessionID:     sessionKey,
	Channel:       channel,
	Source:        msg.Source,
}
```

- [ ] **Step 2: 在入口层启动 trace，并把 ctx 传入 HandleMessage / HandleMessageStream**

```go
traceCtx, turn := tracer.StartTurn(r.Context(), meta)
defer turn.End(nil)
reply := ag.HandleMessage(traceCtx, msg)
```

- [ ] **Step 3: 在 `HandleMessage` / `HandleMessageStream` 内包住 context.prepare**

```go
ctx, prep := a.runtimeTracer.StartChild(ctx, "context.prepare", nil)
defer prep.End(nil)
```

- [ ] **Step 4: 在 `runPostTurn` 路径包住 `post_turn` span，并预留 trace_ref 写回钩子**

```go
ctx, post := a.runtimeTracer.StartChild(ctx, "post_turn", map[string]any{"tool_call_count": totalToolCalls})
defer post.End(nil)
```

- [ ] **Step 5: 写 turn 级 smoke test**

```go
func TestHandleMessageStartsTurnChildrenWhenTracerEnabled(t *testing.T) {
	// fake tracer 记录 span 名称，断言出现 context.prepare 与 post_turn
}
```

- [ ] **Step 6: 运行窄测试**

Run: `go test ./internal/agent ./internal/api ./internal/setup ./internal/gateway -run 'TestHandleMessageStartsTurnChildrenWhenTracerEnabled|TestHandleChatCompletions.*Observability' -v`
Expected: PASS

- [ ] **Step 7: 提交入口 trace 接入**

```bash
git add internal/setup/handlers.go internal/api/openai.go internal/gateway/gateway.go internal/agent/loop.go internal/agent/loop_observability_test.go
git commit -m "feat: add turn tracing to runtime entrypoints"
```

### Task 5: provider 装饰器统一 generation 埋点

**Files:**
- Create: `internal/observability/provider.go`
- Modify: `internal/agent/manager.go`
- Test: `internal/observability/provider_test.go`

- [ ] **Step 1: 实现 provider 装饰器接口**

```go
type ObservedProvider struct {
	next   provider.Provider
	tracer RuntimeTracer
	agent  ProviderAgentMeta
}
```

- [ ] **Step 2: 在 Chat / ChatStream 中统一生成 `llm.generation`**

```go
ctx, gen := p.tracer.StartChild(ctx, "llm.generation", map[string]any{
	"model": p.agent.Model,
	"provider_key": p.agent.ProviderKey,
})
defer gen.End(err)
```

- [ ] **Step 3: 把 usage / input / output / streaming / thinking 写入 generation metadata**

```go
attrs := map[string]any{
	"streaming": streaming,
	"thinking_present": resp.Thinking != "",
	"tool_count_requested": len(resp.ToolCalls),
}
```

- [ ] **Step 4: 在 `buildAgent` 中包装 provider**

```go
rawProv := providerForAgent(rc, prov)
wrappedProv := observability.WrapProvider(rawProv, m.opts.runtimeTracer, observability.ProviderAgentMeta{AgentID: rc.ID, Model: rc.Model})
ag := NewAgentWithSkillsCfg(rc, wrappedProv, mb, homeDir, m.opts.globalSkillsCfg)
```

- [ ] **Step 5: 先写 provider 装饰器测试**

```go
func TestObservedProviderChatCreatesGeneration(t *testing.T) {
	// fake provider + fake tracer
}
```

- [ ] **Step 6: 运行窄测试**

Run: `go test ./internal/observability ./internal/agent -run 'TestObservedProviderChatCreatesGeneration|TestBuildAgentWrapsProvider' -v`
Expected: PASS

- [ ] **Step 7: 提交 generation 装饰器**

```bash
git add internal/observability/provider.go internal/observability/provider_test.go internal/agent/manager.go
git commit -m "feat: instrument provider generations"
```

### Task 6: tool、skill.load、skill.exec 统一观测

**Files:**
- Modify: `internal/agent/sdkbridge.go`
- Modify: `internal/agent/tools/load_skill.go`
- Modify: `internal/agent/tools/exec.go`
- Create: `internal/agent/tools/exec_observability_test.go`
- Modify: `internal/agent/tools/load_skill_test.go`

- [ ] **Step 1: 在 toolAdapter.Call 外围创建 generic `tool.<name>` span**

```go
ctx, span := tracer.StartChild(ctx, "tool."+t.name, map[string]any{"tool_name": t.name})
defer span.End(err)
```

- [ ] **Step 2: 对 `load_skill` 增强 skill 元数据返回**

```go
type LoadedSkillMeta struct {
	Name       string
	ResolvedDir string
	Bytes      int
	Layer      string
}
```

- [ ] **Step 3: 在 `exec` 中识别 `/skills/<name>/` 模式并补 `skill.exec` 标记**

```go
func detectSkillExec(command string) (string, bool) {
	// 从 /skills/<name>/main.py 或等价路径提取 <name>
}
```

- [ ] **Step 4: 为 `tool.load_skill` 和 `tool.exec` 添加 skill-specific metadata**

```go
attrs["skill_name"] = skillName
attrs["skill_mode"] = "on_demand"
```

- [ ] **Step 5: 写 skill 相关窄测试**

```go
func TestLoadSkillEmitsSkillMetadata(t *testing.T) {}
func TestDetectSkillExecParsesMountedSkillPath(t *testing.T) {}
```

- [ ] **Step 6: 运行窄测试**

Run: `go test ./internal/agent/tools ./internal/agent -run 'TestLoadSkillEmitsSkillMetadata|TestDetectSkillExecParsesMountedSkillPath|TestToolAdapter.*Observability' -v`
Expected: PASS

- [ ] **Step 7: 提交 tool/skill 观测**

```bash
git add internal/agent/sdkbridge.go internal/agent/tools/load_skill.go internal/agent/tools/exec.go internal/agent/tools/load_skill_test.go internal/agent/tools/exec_observability_test.go
git commit -m "feat: instrument tool and skill observations"
```

### Task 7: skill.catalog_refresh 与 skill.install_sync

**Files:**
- Modify: `internal/agent/skills.go`
- Modify: `internal/agent/loop.go`
- Modify: `internal/agent/bundled_skills.go`
- Create: `internal/agent/skills_observability_test.go`

- [ ] **Step 1: 为 skill 集合生成稳定摘要和 hash**

```go
func skillSetFingerprint(skills []Skill) string {
	// name + layer 稳定序列化后 hash
}
```

- [ ] **Step 2: 在 `refreshSkillsFromStore` 中记录 `skill.catalog_refresh`**

```go
attrs := map[string]any{
	"skill_count": len(skills),
	"skill_names": names,
	"skill_set_hash": skillSetFingerprint(skills),
	"refresh_reason": "turn_start",
}
```

- [ ] **Step 3: 在 `ReloadWorkspaceFiles` 中记录 `refresh_reason = reload_workspace`**

```go
attrs["refresh_reason"] = "reload_workspace"
```

- [ ] **Step 4: 在 bundled install/upgrade/skip 路径增加 `skill.install_sync` 事件锚点**

```go
tracer.RecordEvent(ctx, "skill.install_sync", map[string]any{
	"skill_name": skillName,
	"operation": "upgrade",
	"path": skillTarget,
})
```

- [ ] **Step 5: 写窄测试**

```go
func TestSkillSetFingerprintStableAcrossOrder(t *testing.T) {}
func TestRefreshSkillsFromStorePublishesCatalogRefresh(t *testing.T) {}
```

- [ ] **Step 6: 运行窄测试**

Run: `go test ./internal/agent -run 'TestSkillSetFingerprintStableAcrossOrder|TestRefreshSkillsFromStorePublishesCatalogRefresh|TestInstallBundledSkills.*' -v`
Expected: PASS

- [ ] **Step 7: 提交 skill catalog/install sync**

```bash
git add internal/agent/skills.go internal/agent/loop.go internal/agent/bundled_skills.go internal/agent/skills_observability_test.go
git commit -m "feat: instrument skill catalog and install sync"
```

### Task 8: subagent、trace_ref、ChatEvent 高价值投影

**Files:**
- Modify: `internal/agent/subagent.go`
- Modify: `internal/agent/events.go`
- Create: `internal/observability/skill.go`
- Create: `internal/agent/subagent_observability_test.go`

- [ ] **Step 1: 在 `RunSubagent` 外围创建 `subagent.run`**

```go
ctx, span := tracer.StartChild(ctx, "subagent.run", map[string]any{"max_iterations": maxIterations})
defer span.End(err)
```

- [ ] **Step 2: 在每轮 subagent loop 创建 `subagent.iteration`**

```go
ctx, iter := tracer.StartChild(ctx, "subagent.iteration", map[string]any{"iteration": i + 1})
defer iter.End(nil)
```

- [ ] **Step 3: 增加 `trace_ref` 事件结构与投影 helper**

```go
emitEvent(ctx, ChatEvent{Type: "trace_ref", Data: map[string]any{"trace_id": traceID, "turn_id": turnID}})
```

- [ ] **Step 4: 限定只把高价值 ChatEvent 投影到 tracer**

```go
switch evt.Type {
case "error", "turn_pending", "subagent_progress", "trace_ref":
	tracer.RecordEvent(ctx, evt.Type, evt.Data)
}
```

- [ ] **Step 5: 写窄测试**

```go
func TestRunSubagentCreatesNestedSpans(t *testing.T) {}
func TestEmitEventProjectsHighValueEventsOnly(t *testing.T) {}
```

- [ ] **Step 6: 运行窄测试**

Run: `go test ./internal/agent ./internal/observability -run 'TestRunSubagentCreatesNestedSpans|TestEmitEventProjectsHighValueEventsOnly' -v`
Expected: PASS

- [ ] **Step 7: 提交 subagent 与 trace_ref**

```bash
git add internal/agent/subagent.go internal/agent/events.go internal/observability/skill.go internal/agent/subagent_observability_test.go
git commit -m "feat: instrument subagent and trace ref events"
```

### Task 9: 端到端验证与文档收尾

**Files:**
- Modify: `docs/observability/2026-06-11-langfuse-agent-runtime-design.md`
- Modify: `docs/observability/2026-06-11-langfuse-agent-runtime-implementation-plan.md`

- [ ] **Step 1: 运行 observability 相关窄测试集合**

Run: `go test ./internal/observability ./internal/agent ./internal/agent/tools ./internal/api ./internal/gateway ./internal/setup -run 'Observability|Skill|Subagent|LoadSkill' -v`
Expected: PASS

- [ ] **Step 2: 运行一次构建验证无编译回归**

Run: `make build`
Expected: `0` exit code

- [ ] **Step 3: 手工验证清单**

```text
1. Web 对话产生 agent.turn + llm.generation
2. 带 tool 的 turn 产生 tool.* span
3. 调用 load_skill 时产生 skill.load
4. 通过 exec 运行 /skills/<name>/main.py 时产生 skill.exec
5. subagent turn 产生 subagent.run / subagent.iteration
6. trace_ref 能从 session_events / SSE 看到
```

- [ ] **Step 4: 收尾提交**

```bash
git add docs/observability/2026-06-11-langfuse-agent-runtime-design.md docs/observability/2026-06-11-langfuse-agent-runtime-implementation-plan.md
git commit -m "docs: finalize langfuse observability implementation plan"
```

---

## Self-Review

### 规格覆盖

- 已覆盖 turn trace、generation、tool、subagent、skill、trace_ref、config/bootstrap、降级与验证路径。
- 未进入 Prompt Management、Evals、历史回灌实现，和设计文档中的非目标保持一致。

### 占位检查

- 未使用 TBD/TODO/后续补充 等占位语句。
- 每个任务都给出了目标文件、最小代码骨架或命令、以及验证方式。

### 命名一致性

- 统一使用 `agent.turn`、`context.prepare`、`llm.generation`、`skill.catalog_refresh`、`skill.load`、`skill.exec`、`skill.install_sync`、`subagent.run`、`subagent.iteration`。

## 执行说明

当前只完成任务拆解与计划落盘，不开始代码实现。
