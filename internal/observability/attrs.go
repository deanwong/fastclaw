package observability

// Langfuse standard OTLP attribute keys.
// These follow the Langfuse OpenTelemetry semantic conventions for v3+.
// See: https://langfuse.com/docs/integrations/opentelemetry
const (
	// AttrLangfuseUserID maps to Langfuse trace "user".
	AttrLangfuseUserID = "langfuse.user.id"
	// AttrLangfuseSessionID maps to Langfuse session aggregation.
	AttrLangfuseSessionID = "langfuse.session.id"
	// AttrLangfuseTraceName is the Langfuse trace name (displayed in UI).
	AttrLangfuseTraceName = "langfuse.trace.name"
	// AttrLangfuseTraceID overrides the Langfuse trace ID when set.
	AttrLangfuseTraceID = "langfuse.trace.id"
	// AttrLangfuseRelease is the release/version tag on the trace.
	AttrLangfuseRelease = "langfuse.release"
	// AttrLangfuseEnvironment is the deployment environment.
	AttrLangfuseEnvironment = "langfuse.environment"
	// AttrLangfuseTags is a JSON-encoded string array of trace tags.
	AttrLangfuseTags = "langfuse.trace.tags"
	// AttrLangfuseInputTokens is input token count on a generation span.
	AttrLangfuseInputTokens = "gen_ai.usage.input_tokens"
	// AttrLangfuseOutputTokens is output token count on a generation span.
	AttrLangfuseOutputTokens = "gen_ai.usage.output_tokens"

	// AttrLangfuseTraceInput is the user-visible trace-level input string.
	AttrLangfuseTraceInput = "langfuse.trace.input"
	// AttrLangfuseTraceOutput is the user-visible trace-level output string.
	AttrLangfuseTraceOutput = "langfuse.trace.output"

	// AttrLangfuseObsInput is the observation-level input (JSON string).
	AttrLangfuseObsInput = "langfuse.observation.input"
	// AttrLangfuseObsOutput is the observation-level output (JSON string).
	AttrLangfuseObsOutput = "langfuse.observation.output"
	// AttrLangfuseObsType controls how Langfuse renders the observation.
	// Values: "SPAN" | "GENERATION" | "EVENT" (case-insensitive accepted by Langfuse v3).
	AttrLangfuseObsType = "langfuse.observation.type"
	// AttrLangfuseObsName overrides the observation name in Langfuse UI.
	AttrLangfuseObsName = "langfuse.observation.name"
	// AttrLangfuseObsModel is the model name on generation observations.
	AttrLangfuseObsModel = "langfuse.observation.model.name"
)

// GenAI semantic convention attribute keys (OTel Gen AI).
const (
	AttrGenAISystem        = "gen_ai.system"
	AttrGenAIRequestModel  = "gen_ai.request.model"
	AttrGenAIResponseModel = "gen_ai.response.model"
)

// FastClaw internal attribute keys.
const (
	AttrFCAgentID       = "fastclaw.agent.id"
	AttrFCAgentName     = "fastclaw.agent.name"
	AttrFCOwnerUserID   = "fastclaw.owner_user_id"
	AttrFCChatterUserID = "fastclaw.chatter_user_id"
	AttrFCSessionID     = "fastclaw.session.id"
	AttrFCSessionKey    = "fastclaw.session.key"
	AttrFCChannel       = "fastclaw.channel"
	AttrFCAccountID     = "fastclaw.account_id"
	AttrFCChatID        = "fastclaw.chat_id"
	AttrFCProjectID     = "fastclaw.project_id"
	AttrFCSource        = "fastclaw.source"
	AttrFCPromptMode    = "fastclaw.prompt_mode"
	AttrFCTurnID        = "fastclaw.turn.id"
	AttrFCModel         = "fastclaw.model"

	AttrFCIterationIndex  = "fastclaw.iteration.index"
	AttrFCIterationCount  = "fastclaw.iteration.count"
	AttrFCToolCallCount   = "fastclaw.tool_call.count"
	AttrFCAllFailedRounds = "fastclaw.all_failed_rounds"
	AttrFCLoopDetected    = "fastclaw.loop_detected"
	AttrFCForcedDelivery  = "fastclaw.forced_final_delivery"
	AttrFCCapReached      = "fastclaw.cap_reached"

	AttrFCToolName    = "fastclaw.tool.name"
	AttrFCToolIsError = "fastclaw.tool.is_error"

	AttrFCSkillName      = "fastclaw.skill.name"
	AttrFCSkillLayer     = "fastclaw.skill.layer"
	AttrFCSkillOperation = "fastclaw.skill.operation"
	AttrFCSkillMode      = "fastclaw.skill.mode"
	AttrFCSkillCount     = "fastclaw.skill.count"
	AttrFCSkillSetHash   = "fastclaw.skill.set_hash"
	AttrFCRefreshReason  = "fastclaw.skill.refresh_reason"
	AttrFCSkillBytes     = "fastclaw.skill.bytes"
	AttrFCSkillPath      = "fastclaw.skill.path"

	AttrFCSubagentMaxIter = "fastclaw.subagent.max_iterations"

	AttrFCStreaming        = "fastclaw.generation.streaming"
	AttrFCThinkingPresent  = "fastclaw.generation.thinking_present"
	AttrFCToolsRequested   = "fastclaw.generation.tools_requested"
	AttrFCCacheReadTokens  = "fastclaw.generation.cache_read_tokens"
	AttrFCCacheWriteTokens = "fastclaw.generation.cache_write_tokens"
)

// Span names used across the codebase.
const (
	SpanAgentTurn           = "agent.turn"
	SpanContextPrepare      = "context.prepare"
	SpanReactIteration      = "react.iteration"
	SpanLLMGeneration       = "llm.generation"
	SpanPostTurn            = "post_turn"
	SpanSubagentRun         = "subagent.run"
	SpanSubagentIteration   = "subagent.iteration"
	SpanSkillCatalogRefresh = "skill.catalog_refresh"
	SpanSkillLoad           = "skill.load"
	SpanSkillExec           = "skill.exec"
	SpanSkillInstallSync    = "skill.install_sync"
)
