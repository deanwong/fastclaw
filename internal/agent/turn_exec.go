package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/observability"
	"github.com/fastclaw-ai/fastclaw/internal/privacy"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/sandbox"
	"github.com/fastclaw-ai/fastclaw/internal/session"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"go.opentelemetry.io/otel/trace"
)

// buildUserMessage flattens an inbound message into the user-role
// provider.Message that lands in session history. Tags Origin so
// goal-context continuations get recognized by the compaction /
// WebChatHistory / FTS filters (which check Origin != OriginUser),
// and merges PhotoURL (legacy IM single) + PhotoURLs (web multi)
// into one ContentParts slice. Image-only sends skip a leading
// empty text part because some upstreams reject content-less wire messages.
func buildUserMessage(msg bus.InboundMessage) provider.Message {
	origin := provider.OriginUser
	if msg.Source == bus.SourceGoalContext {
		origin = provider.OriginGoalContext
	}
	userText := msg.Text
	userMsg := provider.Message{
		Role:     "user",
		Content:  userText,
		Origin:   origin,
		Metadata: senderMetadata(msg),
	}
	imageURLs := msg.PhotoURLs
	if msg.PhotoURL != "" {
		imageURLs = append([]string{msg.PhotoURL}, imageURLs...)
	}
	if len(imageURLs) == 0 {
		return userMsg
	}
	userMsg.Content = ""
	var parts []provider.ContentPart
	if userText != "" {
		parts = append(parts, provider.ContentPart{Type: "text", Text: userText})
	}
	for _, u := range imageURLs {
		parts = append(parts, provider.ContentPart{
			Type: "image_url", ImageURL: &provider.ImageURL{URL: u, Detail: "auto"},
		})
	}
	userMsg.ContentParts = parts
	return userMsg
}

func (a *Agent) buildTurnMessages(msg bus.InboundMessage, opts TurnOptions, systemPrompt string, sessionMsgs []provider.Message, chatterMem *Memory) []provider.Message {
	messages := make([]provider.Message, 0, len(sessionMsgs)+5)
	messages = append(messages, provider.Message{Role: "system", Content: systemPrompt})
	if hints := renderChannelHintsForCaps(opts.ClientCaps, a.splitReplies); hints != "" {
		messages = append(messages, provider.Message{Role: "system", Content: hints})
	}
	if senderMsg := renderSender(msg); senderMsg != "" {
		messages = append(messages, provider.Message{Role: "system", Content: senderMsg})
	}
	if paramsMsg := renderClientParams(msg.Params); paramsMsg != "" {
		messages = append(messages, provider.Message{Role: "system", Content: paramsMsg})
	}
	if chatterMem != nil {
		if reminder := renderChatbotPersistenceReminder(a.promptMode, a.displayName, chatterMem.LoadUserFile(), chatterMem.LoadMemory()); reminder != "" {
			messages = append(messages, provider.Message{Role: "system", Content: reminder})
		}
	}
	messages = append(messages, sessionMsgs...)
	return messages
}

func (a *Agent) newBoundTurnState(ctx context.Context, msg bus.InboundMessage, sess *session.Session, requestID, chatterUID, skillsSummary string, skillDirs []string, disabledSkills map[string]bool) *tools.TurnState {
	turnState := a.registry.NewTurnState()
	turnState.RequestID = requestID
	turnState.CallerIsAdmin = a.isAdminChatter(msg)
	turnState.GoalSessionKey = sess.SessionKey()
	turnState.ChatterUserID = chatterUID
	turnState.SkillDirs = skillDirs
	turnState.DisabledSkills = disabledSkills
	turnState.SkillsSummary = skillsSummary
	return a.bindSession(ctx, turnState, msg.Channel, msg.ChatID, sess.SessionKey(), msg.ProjectID)
}

type preparedTurn struct {
	ctx        context.Context
	sess       *session.Session
	turnState  *tools.TurnState
	chatterMem *Memory
	messages   []provider.Message
	toolDefs   []provider.Tool
}

type preparedTurnSession struct {
	ctx           context.Context
	sess          *session.Session
	turnState     *tools.TurnState
	skillsSummary string
}

func (a *Agent) prepareTurnSession(ctx context.Context, msg bus.InboundMessage, sess *session.Session, turnID, requestID, chatterUID string) preparedTurnSession {
	ctx = sandbox.WithUserID(ctx, chatterUID)
	logx.Info(ctx, "turn: refreshing skills")
	skillsSummary, skillDirs, disabledSkills := a.refreshSkillsFromStoreWithContext(ctx, chatterUID, "turn_start")
	if sess == nil {
		sess = a.sessions.Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	}
	sess.SetChatter(chatterUID)
	sess.SetTurnID(turnID)
	turnState := a.newBoundTurnState(ctx, msg, sess, requestID, chatterUID, skillsSummary, skillDirs, disabledSkills)
	ctx = tools.WithTurnState(ctx, turnState)
	return preparedTurnSession{ctx: ctx, sess: sess, turnState: turnState, skillsSummary: skillsSummary}
}

func (a *Agent) finishPrepareTurn(ctx context.Context, req TurnRequest, prep preparedTurnSession, chatterUID string, logCompaction bool) preparedTurn {
	msg := req.Inbound
	a.hooks.Run(ctx, &HookContext{AgentName: a.name, Point: BeforeSystemPrompt, UserID: a.ownerUserID})
	chatterMem := a.memory.WithUserID(chatterUID)
	isolatedProjectSession := prep.turnState.ProjectID != "" &&
		prep.turnState.WorkspaceMode != store.ProjectWorkspaceModeShared
	systemPrompt := a.ctxBuilder.
		WithWorkspace(prep.turnState.WorkingDir).
		WithWorkspaceScope(isolatedProjectSession).
		WithSkillsSummary(prep.skillsSummary).
		BuildSystemPromptAs(chatterUID, chatterMem)
	a.logSystemPromptFingerprint(ctx, msg.Channel, msg.ChatID, chatterUID, systemPrompt)
	a.hooks.Run(ctx, &HookContext{AgentName: a.name, Point: AfterSystemPrompt, UserID: a.ownerUserID})

	prep.sess.Append(buildUserMessage(msg))

	sessionMsgs := prep.sess.GetMessages()
	budget := a.budgetForSession(prep.sess, sessionMsgs)
	compactResult, err := CompactMessages(sessionMsgs, budget.Used, budget.Threshold, a.homePath, a.provider, a.model, false)
	if err != nil {
		logx.Warn(ctx, "compaction error", "agent", a.name, "error", err)
	}
	if compactResult != nil && compactResult.Pruned {
		before := len(sessionMsgs)
		prep.sess.ReplaceMessages(compactResult.Messages)
		sessionMsgs = compactResult.Messages
		if logCompaction {
			logx.Info(ctx, "context compacted", "agent", a.name, "log_file", compactResult.LogFile)
		}
		// Notify the UI that an auto-compaction happened this turn. Recompute
		// the budget over the reduced set so the ring drops immediately
		// rather than waiting for the next response's real InputTokens.
		after := a.budgetForSession(prep.sess, sessionMsgs)
		emitContextStatus(ctx, after, true, before, len(sessionMsgs))
	}

	return preparedTurn{
		ctx:        ctx,
		sess:       prep.sess,
		turnState:  prep.turnState,
		chatterMem: chatterMem,
		messages:   a.buildTurnMessages(msg, req.Options, systemPrompt, sessionMsgs, chatterMem),
		toolDefs:   a.registry.DefinitionsForMode(builtinAllowForMode(a.promptMode)),
	}
}

func (a *Agent) handleTurn(ctx context.Context, req TurnRequest) (reply string) {
	ctx = req.AttachDelivery(ctx)
	active, loadErr := a.beginTurnContext(ctx, req)
	ctx = active.ctx
	msg := active.msg
	sess0 := active.sess
	if loadErr != "" {
		emitEvent(ctx, ChatEvent{Type: "content", Data: map[string]any{"content": loadErr}})
		return loadErr
	}
	tracer := a.runtimeTracerOrNoop()
	var turnErr error
	var prepSpan observability.SpanHandle
	prepSpanEnded := false
	defer active.cleanup()
	if !active.leaseHeld {
		reply = turnActiveMessage()
		emitEvent(ctx, ChatEvent{Type: "error", Data: map[string]any{"error": reply, "code": "turn_active"}})
		emitEvent(ctx, ChatEvent{Type: "done"})
		return reply
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			turnErr = fmt.Errorf("panic recovered: %v", recovered)
			logx.Error(ctx, "recovered panic in HandleMessage",
				"agent", a.name,
				"channel", msg.Channel,
				"chat_id", msg.ChatID,
				"panic", fmt.Sprint(recovered),
				"stack", string(debug.Stack()))
			if prepSpan != nil && !prepSpanEnded {
				prepSpan.End(turnErr)
				prepSpanEnded = true
			}
			reply = appendAndEmitTerminatedTurn(
				ctx,
				sess0,
				panicTerminationContent(),
				TurnTerminationReasonPanicRecovered,
				panicTerminationMessage(recovered),
				nil,
			).Content
		}
		if reply != "" && a.obsCfg.Capture.Output {
			active.handle.SetOutput(observability.RedactText(truncateObsText(reply, 2000), a.obsCfg.Redaction))
		}
		a.discardSandboxOnDeadline(ctx, msg.ProjectID, sess0.SessionKey())
		active.handle.End(turnErr)
	}()

	if tracer.Enabled() {
		if span := trace.SpanFromContext(ctx); span != nil && span.SpanContext().IsValid() {
			emitEvent(ctx, ChatEvent{Type: "trace_ref", Data: map[string]any{
				"trace_id": span.SpanContext().TraceID().String(),
				"span_id":  span.SpanContext().SpanID().String(),
			}})
		}
	}

	ctx, prepSpan = tracer.StartChild(ctx, observability.SpanContextPrepare, nil)
	if result := a.handleSlashCommand(msg); result.handled {
		prepSpan.End(nil)
		prepSpanEnded = true
		if result.reply != "" {
			emitEvent(ctx, ChatEvent{Type: "content", Data: map[string]any{"content": result.reply, "ephemeral": true}})
		}
		if result.continuationQueued {
			emitEvent(ctx, ChatEvent{Type: "turn_pending"})
		} else {
			emitEvent(ctx, ChatEvent{Type: "done"})
		}
		return result.reply
	}

	if isPlanMode(msg.Params) {
		if a.sessionHasActiveGoal(ctx, msg) {
			logx.Info(ctx, "ignoring plan-mode flag: session has an active goal",
				"agent", a.name, "chat_id", msg.ChatID)
			delete(msg.Params, "planMode")
		} else {
			prepSpan.End(nil)
			prepSpanEnded = true
			return a.handlePlanMode(ctx, msg)
		}
	}

	prepSession := a.prepareTurnSession(ctx, msg, active.sess, active.turnID, active.requestID, active.chatterUID)
	ctx = prepSession.ctx
	sess := prepSession.sess

	sess.BeginTurn()
	defer a.flushLeftoverSteer(ctx, sess, active.turnID)
	defer padOrphanToolResults(ctx, sess, active.turnID)

	prepared := a.finishPrepareTurn(ctx, req, prepSession, active.chatterUID, true)
	ctx = prepared.ctx

	prepSpan.End(nil)
	prepSpanEnded = true

	return newTurnRunner(a).Run(ctx, msg, prepared, active.handle).Reply
}

func (a *Agent) handleTurnStream(ctx context.Context, req TurnRequest) (stream *provider.StreamReader) {
	ctx = req.AttachDelivery(ctx)
	active, loadErr := a.beginTurnContext(ctx, req)
	ctx = active.ctx
	msg := active.msg
	sess0 := active.sess
	if loadErr != "" {
		emitEvent(ctx, ChatEvent{Type: "content", Data: map[string]any{"content": loadErr}})
		return a.stringStream(loadErr)
	}
	tracer := a.runtimeTracerOrNoop()
	cleanupOnReturn := true
	defer func() {
		if cleanupOnReturn {
			active.cleanup()
		}
	}()
	if !active.leaseHeld {
		text := turnActiveMessage()
		emitEvent(ctx, ChatEvent{Type: "error", Data: map[string]any{"error": text, "code": "turn_active"}})
		emitEvent(ctx, ChatEvent{Type: "done"})
		active.handle.End(fmt.Errorf("turn active"))
		return a.stringStream(text)
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			turnErr := fmt.Errorf("panic recovered: %v", recovered)
			logx.Error(ctx, "recovered panic in HandleMessageStream",
				"agent", a.name,
				"channel", msg.Channel,
				"chat_id", msg.ChatID,
				"panic", fmt.Sprint(recovered),
				"stack", string(debug.Stack()))
			content := appendAndEmitTerminatedTurn(
				ctx,
				sess0,
				panicTerminationContent(),
				TurnTerminationReasonPanicRecovered,
				panicTerminationMessage(recovered),
				nil,
			).Content
			if content != "" && a.obsCfg.Capture.Output {
				active.handle.SetOutput(observability.RedactText(truncateObsText(content, 2000), a.obsCfg.Redaction))
			}
			active.handle.End(turnErr)
			stream = a.stringStream(content)
		}
		a.discardSandboxOnDeadline(ctx, msg.ProjectID, sess0.SessionKey())
	}()
	if tracer.Enabled() {
		if span := trace.SpanFromContext(ctx); span != nil && span.SpanContext().IsValid() {
			emitEvent(ctx, ChatEvent{Type: "trace_ref", Data: map[string]any{
				"trace_id": span.SpanContext().TraceID().String(),
				"span_id":  span.SpanContext().SpanID().String(),
			}})
		}
	}

	if result := a.handleSlashCommand(msg); result.handled {
		if result.reply != "" && a.obsCfg.Capture.Output {
			active.handle.SetOutput(observability.RedactText(truncateObsText(result.reply, 2000), a.obsCfg.Redaction))
		}
		active.handle.End(nil)
		ch := make(chan provider.StreamChunk, 2)
		go func() {
			ch <- provider.StreamChunk{Content: result.reply, Done: true}
			close(ch)
		}()
		return provider.NewStreamReader(ch)
	}

	prepSession := a.prepareTurnSession(ctx, msg, active.sess, active.turnID, active.requestID, active.chatterUID)
	ctx = prepSession.ctx
	sess := prepSession.sess

	sess.BeginTurn()
	defer a.flushLeftoverSteer(ctx, sess, active.turnID)
	defer padOrphanToolResults(ctx, sess, active.turnID)

	prepared := a.finishPrepareTurn(ctx, req, prepSession, active.chatterUID, false)
	ctx = prepared.ctx
	stream = newStreamTurnRunner(a).RunStream(ctx, msg, prepared, active.handle)
	cleanupOnReturn = false
	return cleanupStreamReader(stream, active.cleanup)
}

type TurnResult struct {
	Reply             string
	TerminationReason TurnTerminationReason
	ToolCallCount     int
	IterationCount    int
}

type ModelCallRequest struct {
	Messages []provider.Message
	Tools    []provider.Tool
}

type ModelCaller interface {
	Complete(ctx context.Context, req ModelCallRequest) (*provider.Response, error)
}

type ToolExecutor interface {
	Execute(ctx context.Context, calls []provider.ToolCall, workingDir string) []toolCallResult
}

type agentModelCaller struct {
	agent *Agent
}

func (c agentModelCaller) Complete(ctx context.Context, req ModelCallRequest) (*provider.Response, error) {
	return c.agent.streamChatToResponse(ctx, req.Messages, req.Tools)
}

type agentChatModelCaller struct {
	agent *Agent
}

func (c agentChatModelCaller) Complete(ctx context.Context, req ModelCallRequest) (*provider.Response, error) {
	ctx = c.agent.contextWithProviderWorkcodeResolver(ctx)
	return c.agent.provider.Chat(ctx, req.Messages, req.Tools, c.agent.model, c.agent.maxTokens, c.agent.temperature)
}

type agentToolExecutor struct {
	agent *Agent
}

func (e agentToolExecutor) Execute(ctx context.Context, calls []provider.ToolCall, workingDir string) []toolCallResult {
	return e.agent.engine.executeToolsConcurrently(ctx, e.agent.registry, calls, workingDir, e.agent.runtimeTracerOrNoop(), e.agent.obsCfg)
}

type turnRunner struct {
	agent        *Agent
	modelCaller  ModelCaller
	toolExecutor ToolExecutor
}

func newTurnRunner(agent *Agent) turnRunner {
	return turnRunner{
		agent:        agent,
		modelCaller:  agentModelCaller{agent: agent},
		toolExecutor: agentToolExecutor{agent: agent},
	}
}

func newStreamTurnRunner(agent *Agent) turnRunner {
	runner := newTurnRunner(agent)
	runner.modelCaller = agentChatModelCaller{agent: agent}
	return runner
}

func cleanupStreamReader(sr *provider.StreamReader, cleanup func()) *provider.StreamReader {
	if sr == nil || cleanup == nil {
		return sr
	}
	out := make(chan provider.StreamChunk, 64)
	wrapped := provider.NewStreamReader(out)
	go func() {
		defer cleanup()
		defer close(out)
		for {
			chunk, ok := sr.Next()
			if !ok {
				break
			}
			out <- chunk
		}
		if err := sr.Err(); err != nil {
			wrapped.SetErr(err)
		}
	}()
	return wrapped
}

func (r turnRunner) Run(ctx context.Context, msg bus.InboundMessage, prepared preparedTurn, turnHandle observability.TurnHandle) TurnResult {
	a := r.agent
	sess := prepared.sess
	chatterMem := prepared.chatterMem
	var replyParts []string

	if a.provider == nil {
		logx.Error(ctx, "agent has no provider configured", "agent", a.name, "model", a.model)
		noProviderMsg := "Agent is not configured with a usable LLM provider. Check that cfg.Providers contains the prefix referenced by model `" + a.model + "`."
		appendAndEmitTerminatedTurn(ctx, sess, noProviderMsg, TurnTerminationReasonProviderMissing, noProviderMsg, nil)
		return TurnResult{Reply: noProviderMsg, TerminationReason: TurnTerminationReasonProviderMissing}
	}

	outcome := r.runCore(ctx, msg, prepared, turnHandle, coreRunHooks{
		onToolContent: func(content string) {
			replyParts = append(replyParts, content)
		},
		onFinal: func(ctx context.Context, resp *provider.Response, messages *[]provider.Message, state *turnRunState, iteration int) (bool, any) {
			done, result := r.handleTextResponse(ctx, msg, sess, chatterMem, turnHandle, state, messages, &replyParts, resp, iteration)
			return done, result
		},
	})
	if outcome.result != nil {
		return outcome.result.(TurnResult)
	}
	return r.forceFinalDelivery(ctx, msg, sess, chatterMem, turnHandle, outcome.messages, replyParts, outcome.state)
}

func (r turnRunner) RunStream(ctx context.Context, msg bus.InboundMessage, prepared preparedTurn, turnHandle observability.TurnHandle) *provider.StreamReader {
	a := r.agent
	sess := prepared.sess
	chatterMem := prepared.chatterMem
	if a.provider == nil {
		noProviderMsg := "Agent is not configured with a usable LLM provider. Check that cfg.Providers contains the prefix referenced by model `" + a.model + "`."
		appendAndEmitTerminatedTurn(ctx, sess, noProviderMsg, TurnTerminationReasonProviderMissing, noProviderMsg, nil)
		if noProviderMsg != "" && a.obsCfg.Capture.Output {
			turnHandle.SetOutput(observability.RedactText(truncateObsText(noProviderMsg, 2000), a.obsCfg.Redaction))
		}
		turnHandle.End(fmt.Errorf("no provider"))
		return a.stringStream(noProviderMsg)
	}

	outcome := r.runCore(ctx, msg, prepared, turnHandle, coreRunHooks{
		onFinal: func(ctx context.Context, resp *provider.Response, messages *[]provider.Message, state *turnRunState, _ int) (bool, any) {
			return true, r.streamFinalResponse(ctx, msg, sess, chatterMem, turnHandle, *messages, prepared.toolDefs, state.totalToolCalls, resp.Content)
		},
	})
	if outcome.result != nil {
		switch result := outcome.result.(type) {
		case *provider.StreamReader:
			return result
		case TurnResult:
			turnHandle.End(nil)
			return a.stringStream(result.Reply)
		default:
			turnHandle.End(fmt.Errorf("unexpected stream runner result %T", result))
			return a.stringStream("")
		}
	}

	logx.Warn(ctx, "max tool iterations reached — streaming forced final delivery", "agent", a.name, "max", a.maxToolIterations)
	return a.streamFinalDeliveryAfterCap(ctx, msg, outcome.messages, sess, outcome.state.totalToolCalls, chatterMem, outcome.state.terminationReason, turnHandle)
}

type toolCallSig struct {
	name string
	hash [32]byte
}

type turnRunState struct {
	lastSig           toolCallSig
	consecutiveCount  int
	totalToolCalls    int
	allFailedRounds   int
	terminationReason TurnTerminationReason
	terminalToolKind  tools.ToolErrorKind
	terminalToolName  string
	terminalToolError string
	stopIterations    bool
}

const failedRoundsLimit = 3

type coreFinalHandler func(ctx context.Context, resp *provider.Response, messages *[]provider.Message, state *turnRunState, iteration int) (bool, any)

type coreRunHooks struct {
	onToolContent func(content string)
	onFinal       coreFinalHandler
}

type runCoreOutcome struct {
	result   any
	messages []provider.Message
	state    turnRunState
}

func (r turnRunner) runCore(ctx context.Context, msg bus.InboundMessage, prepared preparedTurn, turnHandle observability.TurnHandle, hooks coreRunHooks) runCoreOutcome {
	a := r.agent
	messages := prepared.messages
	toolDefs := prepared.toolDefs
	state := turnRunState{terminationReason: TurnTerminationReasonIterationCap}

	for i := 0; i < a.maxToolIterations; i++ {
		done, result := r.runIteration(ctx, msg, prepared.sess, prepared.turnState, turnHandle, &state, &messages, toolDefs, i, hooks)
		if done {
			return runCoreOutcome{result: result, messages: messages, state: state}
		}
		if state.stopIterations {
			break
		}
	}
	return runCoreOutcome{messages: messages, state: state}
}

func (r turnRunner) callModel(ctx context.Context, msg bus.InboundMessage, turnState *tools.TurnState, state *turnRunState, messages []provider.Message, toolDefs []provider.Tool) (*provider.Response, error) {
	a := r.agent
	hcBefore := &HookContext{AgentName: a.name, Point: BeforeModelCall, Messages: messages, Channel: msg.Channel, AccountID: msg.AccountID, ChatID: msg.ChatID, UserID: a.ownerUserID}
	a.hooks.Run(ctx, hcBefore)

	llmMessages := messages
	if a.piiScrubEnabled {
		llmMessages = privacy.ScrubMessages(messages)
	}
	callTools := toolDefs
	if state.allFailedRounds >= failedRoundsLimit {
		logx.Warn(ctx, "disabling tools after consecutive failed rounds", "agent", a.name, "failed_rounds", state.allFailedRounds)
		callTools = nil
		llmMessages = append(llmMessages, provider.Message{
			Role: "system",
			Content: fmt.Sprintf(
				"The last %d rounds of tool calls all failed (HTTP errors or empty results). Stop calling tools and answer the user directly with what you know — explain that authoritative sources weren't reachable and provide your best-effort response based on training knowledge, clearly marked as unverified.",
				state.allFailedRounds,
			),
		})
	}
	dumpLLMRequest(a.name, a.model, llmMessages, callTools)
	resp, err := r.modelCaller.Complete(ctx, ModelCallRequest{Messages: llmMessages, Tools: callTools})

	// Context-overflow recovery: if the request exceeded the model's window,
	// force-compact the conversation tail (leaving the leading system block
	// intact) and retry ONCE. Estimator undercounts can let a turn slip past
	// the pre-send budget check and only fail here — this turns a hard error
	// into a degraded-but-working turn. One retry only; a second overflow
	// falls through to the caller's termination path.
	if provider.IsContextOverflow(err) {
		if retried, ok := r.compactAndRetryOnOverflow(ctx, msg, turnState, state, llmMessages, callTools); ok {
			resp, err = retried, nil
		}
	}

	hcAfter := &HookContext{AgentName: a.name, Point: AfterModelCall, Messages: messages, Response: resp, Error: err, StartTime: hcBefore.StartTime, Channel: msg.Channel, AccountID: msg.AccountID, ChatID: msg.ChatID, UserID: a.ownerUserID, GoalSessionKey: turnState.GoalSessionKey}
	a.hooks.Run(ctx, hcAfter)
	return resp, err
}

// compactAndRetryOnOverflow force-compacts the conversation tail of llmMessages
// (preserving the leading system block) and re-issues the model call once.
// Returns (response, true) on a successful retry, (nil, false) if compaction
// couldn't shrink the payload or the retry also failed — the caller then
// surfaces the original overflow error.
func (r turnRunner) compactAndRetryOnOverflow(ctx context.Context, msg bus.InboundMessage, turnState *tools.TurnState, state *turnRunState, llmMessages []provider.Message, callTools []provider.Tool) (*provider.Response, bool) {
	a := r.agent
	// Split off the leading system messages — buildTurnMessages front-loads
	// them and CompactMessages assumes a conversation list, not a system
	// preamble.
	head := 0
	for head < len(llmMessages) && llmMessages[head].Role == "system" {
		head++
	}
	tail := llmMessages[head:]
	if len(tail) == 0 {
		return nil, false // nothing but system prompt — can't shrink here
	}
	// force=true, threshold from the model window. Used is irrelevant under
	// force but pass the estimate for the log line.
	result, cErr := CompactMessages(tail, EstimateTokens(tail), a.effectiveContextWindow(), a.homePath, a.provider, a.model, true)
	if cErr != nil || result == nil || !result.Pruned || len(result.Messages) >= len(tail) {
		return nil, false
	}
	logx.Warn(ctx, "context overflow: compacted and retrying",
		"agent", a.name, "messages_before", len(tail), "messages_after", len(result.Messages))

	retryMessages := make([]provider.Message, 0, head+len(result.Messages))
	retryMessages = append(retryMessages, llmMessages[:head]...)
	retryMessages = append(retryMessages, result.Messages...)

	dumpLLMRequest(a.name, a.model, retryMessages, callTools)
	resp, err := r.modelCaller.Complete(ctx, ModelCallRequest{Messages: retryMessages, Tools: callTools})
	if err != nil {
		logx.Error(ctx, "context overflow: retry after compaction still failed", "agent", a.name, "error", err)
		return nil, false
	}
	return resp, true
}

// dumpLLMRequest appends the full LLM-bound payload to a dedicated file
// when FASTCLAW_DUMP_LLM is set. Default path is ~/.fastclaw/logs/llm-dump.log
// (overridable via FASTCLAW_DUMP_LLM_FILE) — separate from gateway.log so
// the multi-thousand-line system prompt doesn't drown structured slog
// entries, and tail-able regardless of whether the gateway runs under air,
// daemon, or as a foreground process.
//
// Multi-line content is written as one block per turn (not per-line slog
// calls) so timestamps don't shred the system prompt.
func dumpLLMRequest(agentName, model string, messages []provider.Message, tools []provider.Tool) {
	if os.Getenv("FASTCLAW_DUMP_LLM") == "" {
		return
	}
	path := os.Getenv("FASTCLAW_DUMP_LLM_FILE")
	if path == "" {
		logsDir, err := config.RuntimeLogsDir()
		if err != nil {
			return
		}
		path = logsDir + "/llm-dump.log"
	}
	_ = os.MkdirAll(filepathDir(path), 0o755)

	var b strings.Builder
	fmt.Fprintf(&b, "\n=== LLM REQUEST  ts=%s  agent=%s  model=%s  messages=%d  tools=%d ===\n",
		time.Now().Format(time.RFC3339Nano), agentName, model, len(messages), len(tools))
	for i, m := range messages {
		fmt.Fprintf(&b, "--- msg[%d] role=%s ---\n", i, m.Role)
		// Prefer Content; fall back to ContentParts for multimodal turns
		// (image_url stubs keep logs readable instead of dumping data URLs).
		content := m.Content
		if content == "" && len(m.ContentParts) > 0 {
			var pb strings.Builder
			for _, p := range m.ContentParts {
				switch p.Type {
				case "text":
					pb.WriteString(p.Text)
				case "image_url":
					pb.WriteString("[image_url]")
				default:
					fmt.Fprintf(&pb, "[%s]", p.Type)
				}
				pb.WriteString("\n")
			}
			content = pb.String()
		}
		if content != "" {
			b.WriteString(content)
			if !strings.HasSuffix(content, "\n") {
				b.WriteString("\n")
			}
		}
		for _, tc := range m.ToolCalls {
			fmt.Fprintf(&b, "[tool_call name=%s args=%s]\n", tc.Function.Name, tc.Function.Arguments)
		}
	}
	if len(tools) > 0 {
		names := make([]string, 0, len(tools))
		for _, t := range tools {
			names = append(names, t.Function.Name)
		}
		fmt.Fprintf(&b, "--- tools (%d) ---\n%s\n", len(tools), strings.Join(names, ", "))
	}
	b.WriteString("=== END LLM REQUEST ===\n")

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		// Fall back to stderr so the dump isn't silently lost.
		fmt.Fprint(os.Stderr, b.String())
		return
	}
	defer f.Close()
	_, _ = f.WriteString(b.String())
}

func (r turnRunner) runIteration(
	ctx context.Context,
	msg bus.InboundMessage,
	sess *session.Session,
	turnState *tools.TurnState,
	turnHandle observability.TurnHandle,
	state *turnRunState,
	messages *[]provider.Message,
	toolDefs []provider.Tool,
	i int,
	hooks coreRunHooks,
) (bool, any) {
	a := r.agent
	logx.Info(ctx, "agent loop iteration",
		"agent", a.name,
		"iteration", i+1,
		"channel", msg.Channel,
		"chat_id", msg.ChatID,
	)

	iterCtx, iterSpan := a.runtimeTracerOrNoop().StartChild(ctx, observability.SpanReactIteration, map[string]any{
		observability.AttrFCIterationIndex:  i + 1,
		observability.AttrFCAllFailedRounds: state.allFailedRounds,
	})

	resp, err := r.callModel(iterCtx, msg, turnState, state, *messages, toolDefs)

	if err != nil {
		logx.Error(ctx, "LLM chat failed", "agent", a.name, "error", err)
		reason, terminationContent, terminationMessage := terminationForModelErrorWithImages(ctx, err, "Sorry, I encountered an error processing your request.", *messages)
		terminationExtra := map[string]any(nil)
		if reason == TurnTerminationReasonUserCancelled {
			terminationContent, terminationExtra = userCancelledTerminationContentForTurn(ctx)
		}
		appendAndEmitTerminatedTurn(ctx, sess, terminationContent, reason, terminationMessage, terminationExtra)
		iterSpan.End(err)
		return true, TurnResult{Reply: terminationContent, TerminationReason: reason, ToolCallCount: state.totalToolCalls, IterationCount: i + 1}
	}
	a.meterTokens(ctx, sess, resp.Usage)
	a.maybeRecoverToolCalls(resp)

	if !resp.HasToolCalls() {
		done, result := hooks.onFinal(ctx, resp, messages, state, i)
		iterSpan.End(nil)
		return done, result
	}

	if resp.Content != "" {
		appendTurnOutputContent(ctx, resp.Content)
		_ = emitTurnEvent(ctx, TurnEvent{Type: "content", Data: map[string]any{"content": resp.Content}})
		if hooks.onToolContent != nil {
			hooks.onToolContent(resp.Content)
		}
	}
	for _, tc := range resp.ToolCalls {
		_ = emitTurnEvent(ctx, TurnEvent{Type: "tool_call", Data: map[string]any{
			"id":        tc.ID,
			"name":      tc.Function.Name,
			"arguments": tc.Function.Arguments,
		}})
	}

	assistantMsg := provider.Message{
		Role:         "assistant",
		Content:      resp.Content,
		ToolCalls:    resp.ToolCalls,
		Thinking:     resp.Thinking,
		Timestamp:    time.Now().UnixMilli(),
		RawAssistant: resp.RawAssistant,
	}
	sess.Append(assistantMsg)
	resetTurnOutput(ctx)
	*messages = append(*messages, assistantMsg)

	if r.detectToolLoop(ctx, sess, state, resp.ToolCalls, messages) {
		state.terminationReason = TurnTerminationReasonLoopDetected
		state.stopIterations = true
		iterSpan.SetAttrs(map[string]any{observability.AttrFCLoopDetected: true})
		iterSpan.End(nil)
		return false, nil
	}

	r.executeTools(ctx, msg, sess, turnState, state, resp.ToolCalls, messages)
	if resp.FinishReason == "length" {
		logx.Warn(ctx, "model output truncated at max_tokens",
			"agent", a.name, "model", a.model,
			"tool_calls", len(resp.ToolCalls))
	}
	if steer := sess.DrainSteer(); len(steer) > 0 {
		*messages = a.appendSteer(ctx, sess, *messages, steer)
	}
	if isTurnContextCanceled(ctx, ctx.Err()) {
		terminationContent, terminationExtra := userCancelledTerminationContentForTurn(ctx)
		content := appendAndEmitTerminatedTurn(ctx, sess, terminationContent, TurnTerminationReasonUserCancelled, userCancelledTerminationMessage(), terminationExtra).Content
		iterSpan.End(ctx.Err())
		turnHandle.SetToolCallCount(state.totalToolCalls)
		turnHandle.SetIterationCount(i + 1)
		return true, TurnResult{Reply: content, TerminationReason: TurnTerminationReasonUserCancelled, ToolCallCount: state.totalToolCalls, IterationCount: i + 1}
	}
	iterSpan.End(nil)
	return false, nil
}

func (r turnRunner) handleTextResponse(
	ctx context.Context,
	msg bus.InboundMessage,
	sess *session.Session,
	chatterMem *Memory,
	turnHandle observability.TurnHandle,
	state *turnRunState,
	messages *[]provider.Message,
	replyParts *[]string,
	resp *provider.Response,
	i int,
) (bool, TurnResult) {
	asst := provider.Message{Role: "assistant", Content: resp.Content, Thinking: resp.Thinking, Timestamp: time.Now().UnixMilli(), RawAssistant: resp.RawAssistant}
	sess.Append(asst)
	appendTurnOutputContent(ctx, resp.Content)
	resetTurnOutput(ctx)
	_ = emitTurnEvent(ctx, TurnEvent{Type: "content", Data: map[string]any{"content": resp.Content}})
	if resp.Content != "" {
		*replyParts = append(*replyParts, resp.Content)
	}
	if steer := sess.DrainSteer(); len(steer) > 0 {
		if resp.Content != "" {
			*messages = append(*messages, asst)
		}
		*messages = r.agent.appendSteer(ctx, sess, *messages, steer)
		return false, TurnResult{}
	}
	_ = emitTurnEvent(ctx, TurnEvent{Type: "done"})
	r.agent.runPostTurn(ctx, msg, *messages, state.totalToolCalls, chatterMem)
	turnHandle.SetToolCallCount(state.totalToolCalls)
	turnHandle.SetIterationCount(i + 1)
	return true, TurnResult{
		Reply:             joinReplyParts(*replyParts),
		TerminationReason: "",
		ToolCallCount:     state.totalToolCalls,
		IterationCount:    i + 1,
	}
}

func (r turnRunner) detectToolLoop(ctx context.Context, sess *session.Session, state *turnRunState, calls []provider.ToolCall, messages *[]provider.Message) bool {
	for _, tc := range calls {
		sig := toolCallSig{name: tc.Function.Name, hash: sha256.Sum256([]byte(tc.Function.Arguments))}
		if sig.name == state.lastSig.name && sig.hash == state.lastSig.hash {
			state.consecutiveCount++
		} else {
			state.consecutiveCount = 1
			state.lastSig = sig
		}
		if state.consecutiveCount >= 3 {
			logx.Warn(ctx, "tool loop detected", "agent", r.agent.name, "tool", tc.Function.Name)
			warnMsg := provider.Message{
				Role:    "system",
				Content: "Loop detected: you called the same tool with the same arguments 3 times. Please try a different approach.",
			}
			sess.Append(warnMsg)
			*messages = append(*messages, warnMsg)
			return true
		}
	}
	return false
}

func (r turnRunner) forceFinalDelivery(ctx context.Context, msg bus.InboundMessage, sess *session.Session, chatterMem *Memory, turnHandle observability.TurnHandle, messages []provider.Message, replyParts []string, state turnRunState) TurnResult {
	a := r.agent
	logx.Warn(ctx, "max tool iterations reached — forcing final delivery", "agent", a.name, "max", a.maxToolIterations)
	finalMessages := append(messages, forcedFinalDeliveryNudge(state.terminationReason, a.maxToolIterations))
	if a.piiScrubEnabled {
		finalMessages = privacy.ScrubMessages(finalMessages)
	}
	finalContent := ""
	finalResp, finalErr := r.modelCaller.Complete(ctx, ModelCallRequest{Messages: finalMessages})
	if finalErr != nil && isTurnContextTimeout(ctx, finalErr) {
		content := appendAndEmitTerminatedTurn(ctx, sess, contextTimeoutTerminationContent(), TurnTerminationReasonContextTimeout, contextTimeoutTerminationMessage(), nil).Content
		turnHandle.SetToolCallCount(state.totalToolCalls)
		turnHandle.SetIterationCount(a.maxToolIterations)
		return TurnResult{Reply: content, TerminationReason: TurnTerminationReasonContextTimeout, ToolCallCount: state.totalToolCalls, IterationCount: a.maxToolIterations}
	}
	if finalErr == nil {
		finalContent = finalResp.Content
		a.meterTokens(ctx, sess, finalResp.Usage)
	}
	if finalContent == "" {
		finalContent = forcedFinalDeliveryFallback(state.terminationReason, a.maxToolIterations)
	}
	if !TryClaimTopLevelTurnTermination(ctx) {
		return TurnResult{Reply: joinReplyParts(replyParts), TerminationReason: state.terminationReason, ToolCallCount: state.totalToolCalls, IterationCount: a.maxToolIterations}
	}
	capMeta := forcedFinalDeliveryMetadata(state.terminationReason, a.maxToolIterations)
	sess.Append(provider.Message{Role: "assistant", Content: finalContent, Metadata: capMeta, Timestamp: time.Now().UnixMilli()})
	_ = emitTurnEvent(ctx, TurnEvent{Type: "content", Data: map[string]any{"content": finalContent, "metadata": capMeta}})
	terminationExtra := map[string]any(nil)
	if state.terminationReason == TurnTerminationReasonIterationCap {
		terminationExtra = map[string]any{"maxIterations": a.maxToolIterations}
	}
	emitTurnTerminated(ctx, state.terminationReason, forcedFinalDeliveryTerminationMessage(state.terminationReason, a.maxToolIterations), terminationExtra)
	if finalContent != "" {
		replyParts = append(replyParts, finalContent)
	}
	_ = emitTurnEvent(ctx, TurnEvent{Type: "done"})
	turnHandle.SetToolCallCount(state.totalToolCalls)
	turnHandle.SetIterationCount(a.maxToolIterations)
	a.runPostTurn(ctx, msg, messages, state.totalToolCalls, chatterMem)
	return TurnResult{Reply: joinReplyParts(replyParts), TerminationReason: state.terminationReason, ToolCallCount: state.totalToolCalls, IterationCount: a.maxToolIterations}
}

func (r turnRunner) streamFinalResponse(ctx context.Context, inboundMsg bus.InboundMessage, sess *session.Session, chatterMem *Memory, turnHandle observability.TurnHandle, messages []provider.Message, toolDefs []provider.Tool, toolCallCount int, fallbackContent string) *provider.StreamReader {
	a := r.agent
	ctx = a.contextWithProviderWorkcodeResolver(ctx)
	sr, err := a.provider.ChatStream(ctx, messages, toolDefs, a.model, a.maxTokens, a.temperature)
	if err != nil {
		logx.Error(ctx, "LLM stream failed, falling back", "agent", a.name, "error", err)
		msg := provider.Message{Role: "assistant", Content: fallbackContent}
		sess.Append(msg)
		a.runPostTurn(ctx, inboundMsg, append(messages, msg), toolCallCount, chatterMem)
		if fallbackContent != "" && a.obsCfg.Capture.Output {
			turnHandle.SetOutput(observability.RedactText(truncateObsText(fallbackContent, 2000), a.obsCfg.Redaction))
		}
		turnHandle.End(err)
		return a.stringStream(fallbackContent)
	}

	outCh := make(chan provider.StreamChunk, 64)
	outReader := provider.NewStreamReader(outCh)
	capturedObsCfg := a.obsCfg
	go func() {
		defer close(outCh)
		var full strings.Builder
		replyPersisted := false
		var endErr error
		defer func() {
			if recovered := recover(); recovered != nil {
				endErr = fmt.Errorf("panic recovered: %v", recovered)
				logx.Error(ctx, "recovered panic in HandleMessageStream final-response goroutine",
					"agent", a.name,
					"channel", inboundMsg.Channel,
					"chat_id", inboundMsg.ChatID,
					"panic", fmt.Sprint(recovered),
					"stack", string(debug.Stack()))
				if !replyPersisted {
					content := strings.TrimSpace(full.String())
					if content == "" {
						content = panicTerminationContent()
					}
					appendAndEmitTerminatedTurn(ctx, sess, content, TurnTerminationReasonPanicRecovered, panicTerminationMessage(recovered), nil)
				}
			}
			if finalText := full.String(); finalText != "" && capturedObsCfg.Capture.Output {
				turnHandle.SetOutput(observability.RedactText(truncateObsText(finalText, 2000), capturedObsCfg.Redaction))
			}
			turnHandle.End(endErr)
		}()
		var thinking, thinkingSig string
		var rawAssistant json.RawMessage
		var streamUsage provider.Usage
		streamDone := false
		for {
			chunk, ok := sr.Next()
			if !ok {
				break
			}
			shouldForward := !streamDone
			if chunk.Done && chunk.Content == "" && full.Len() == 0 && fallbackContent != "" {
				chunk.Content = fallbackContent
			}
			if chunk.Content != "" {
				full.WriteString(chunk.Content)
				appendTurnOutput(ctx, chunk.Content)
			}
			if chunk.Done {
				streamDone = true
			}
			if chunk.Thinking != "" {
				thinking = chunk.Thinking
			}
			if chunk.ThinkingSignature != "" {
				thinkingSig = chunk.ThinkingSignature
			}
			if len(chunk.RawAssistant) > 0 {
				rawAssistant = chunk.RawAssistant
			}
			if chunk.Usage.InputTokens > 0 || chunk.Usage.OutputTokens > 0 ||
				chunk.Usage.CacheReadTokens > 0 || chunk.Usage.CacheCreationTokens > 0 {
				streamUsage = chunk.Usage
			}
			if shouldForward {
				select {
				case outCh <- chunk:
				default:
					select {
					case outCh <- chunk:
					case <-ctx.Done():
						if errors.Is(ctx.Err(), context.DeadlineExceeded) {
							content := strings.TrimSpace(full.String())
							if content == "" {
								content = contextTimeoutTerminationContent()
							}
							appendAndEmitTerminatedTurn(ctx, sess, content, TurnTerminationReasonContextTimeout, contextTimeoutTerminationMessage(), nil)
							replyPersisted = true
							endErr = ctx.Err()
						}
						return
					}
				}
			}
		}
		if err := sr.Err(); err != nil {
			reason, terminationContent, terminationMessage := terminationContentForStreamErrorWithImages(ctx, err, full.String(), "Sorry, I encountered an error processing your request.", messages)
			terminationExtra := map[string]any(nil)
			if reason == TurnTerminationReasonUserCancelled {
				terminationContent, terminationExtra = userCancelledTerminationContentForTurn(ctx)
			}
			appendAndEmitTerminatedTurn(ctx, sess, terminationContent, reason, terminationMessage, terminationExtra)
			replyPersisted = true
			endErr = err
			return
		}
		a.meterTokens(ctx, sess, streamUsage)
		resp := &provider.Response{
			Content:      full.String(),
			Thinking:     thinking,
			Usage:        streamUsage,
			RawAssistant: rawAssistant,
		}
		scrubRecoveredToolCallMarkup(resp)
		_ = emitTurnEvent(ctx, TurnEvent{Type: "content", Data: map[string]any{"content": resp.Content}})
		msg := provider.Message{Role: "assistant", Content: resp.Content, Thinking: resp.Thinking}
		switch {
		case len(resp.RawAssistant) > 0:
			msg.RawAssistant = resp.RawAssistant
		case thinking != "":
			if raw, err := json.Marshal(map[string]string{
				"type":      "thinking",
				"thinking":  thinking,
				"signature": thinkingSig,
			}); err == nil {
				msg.RawAssistant = raw
			}
		}
		if HasTopLevelTurnTerminationClaimed(ctx) {
			replyPersisted = true
			return
		}
		sess.Append(msg)
		replyPersisted = true
		a.runPostTurn(ctx, inboundMsg, append(messages, msg), toolCallCount, chatterMem)
	}()
	return outReader
}

func (r turnRunner) executeTools(ctx context.Context, msg bus.InboundMessage, sess *session.Session, turnState *tools.TurnState, state *turnRunState, calls []provider.ToolCall, messages *[]provider.Message) {
	a := r.agent
	ctx = tools.WithInvocationContext(ctx, tools.InvocationContext{
		AgentName: a.name,
		UserID:    a.ownerUserID,
		Channel:   msg.Channel,
		AccountID: msg.AccountID,
		ChatID:    msg.ChatID,
	})
	toolStartByID := make(map[string]time.Time, len(calls))
	for _, tc := range calls {
		toolStart := time.Now()
		toolStartByID[tc.ID] = toolStart
		a.hooks.Run(ctx, &HookContext{
			AgentName:  a.name,
			Point:      BeforeToolCall,
			ToolName:   tc.Function.Name,
			ToolCallID: tc.ID,
			ToolArgs:   tc.Function.Arguments,
			StartTime:  toolStart,
			Channel:    msg.Channel,
			AccountID:  msg.AccountID,
			ChatID:     msg.ChatID,
			UserID:     a.ownerUserID,
		})
	}

	executeCalls, deferredCalls := r.applyParallelCap(ctx, calls)
	logx.Info(ctx, "executing tools concurrently", "agent", a.name, "count", len(executeCalls))
	results := r.toolExecutor.Execute(ctx, executeCalls, turnState.WorkingDir)
	for _, tc := range deferredCalls {
		results = append(results, toolCallResult{
			toolCallID: tc.ID,
			toolName:   tc.Function.Name,
			result: fmt.Sprintf(
				"Deferred — this turn's parallel-tool cap is %d, and you emitted %d. Re-issue this exact call next round if you still need it; you'll have the other tools' results to inform the decision then.",
				a.maxParallelToolCalls, len(calls),
			),
		})
	}
	results = padMissingToolResults(results, calls)

	roundAllFailed := len(results) > 0
	for idx, result := range results {
		state.totalToolCalls++
		tc := calls[idx]
		resultContent, meta := extractToolMeta(result.result)
		// If this specific tool call's arguments were truncated and
		// repaired by the provider layer, attach the recovery hint
		// directly to its tool result instead of injecting a user-role
		// message (which shows up in the chat UI). The hint lives in
		// the tool channel where it is tied to tool_call_id and is
		// normally less prominent in the UI.
		if tc.Function.Truncated {
			resultContent = resultContent + "\n\n" + truncationNoticeText()
		}
		resultContent = a.capToolResultContent(ctx, toolResultArtifactRequestFor(ctx, result, tc.ID, turnState.WorkingDir, turnState.ProjectID, turnState.SessionID), resultContent)
		a.hooks.Run(ctx, &HookContext{
			AgentName:      a.name,
			Point:          AfterToolCall,
			ToolName:       result.toolName,
			ToolCallID:     tc.ID,
			ToolArgs:       tc.Function.Arguments,
			ToolResult:     resultContent,
			Error:          result.err,
			StartTime:      toolStartByID[tc.ID],
			Channel:        msg.Channel,
			AccountID:      msg.AccountID,
			ChatID:         msg.ChatID,
			UserID:         a.ownerUserID,
			GoalSessionKey: turnState.GoalSessionKey,
			IsPlanMode:     isPlanMode(msg.Params),
			Source:         msg.Source,
		})
		if result.err != nil {
			logx.Warn(ctx, "tool execution error", "agent", a.name, "name", result.toolName, "error", result.err)
		}
		kind, terminal := result.errorKind, result.terminal
		if kind == "" || !terminal {
			kind, terminal = classifyToolResult(result.err, resultContent)
		}
		if terminal && state.terminationReason != TurnTerminationReasonTerminalTool {
			state.terminationReason = TurnTerminationReasonTerminalTool
			state.terminalToolKind = kind
			state.terminalToolName = result.toolName
			state.terminalToolError = firstNonEmptyLine(resultContent)
			state.stopIterations = true
			if meta == nil {
				meta = map[string]any{}
			}
			meta["errorKind"] = string(kind)
			meta["terminal"] = true
			logx.Warn(ctx, "terminal tool error observed",
				"agent", a.name,
				"name", result.toolName,
				"kind", kind,
				"error", state.terminalToolError)
		}
		if isFailedToolResult(result.err, resultContent) {
			a.registry.RecordToolFailureWithContext(ctx, result.toolName, tc.Function.Arguments, toolFailureSummary(result.err, resultContent))
		} else {
			roundAllFailed = false
		}
		if a.ftsStore != nil {
			_ = a.ftsStore.Index(a.name, msg.ChatID, "tool:"+result.toolName, resultContent, time.Now())
		}
		if mediaPaths := extractMediaPaths(resultContent); len(mediaPaths) > 0 {
			a.sendMediaFiles(ctx, msg, mediaPaths)
		}
		toolMsg := provider.Message{Role: "tool", Content: resultContent, ToolCallID: tc.ID, Name: result.toolName, Metadata: meta}
		sess.Append(toolMsg)
		*messages = append(*messages, toolMsg)

		evt := map[string]any{"id": tc.ID, "name": result.toolName, "result": resultContent}
		if meta != nil {
			evt["metadata"] = meta
		}
		_ = emitTurnEvent(ctx, TurnEvent{Type: "tool_result", Data: evt})
	}
	if roundAllFailed {
		state.allFailedRounds++
	} else {
		state.allFailedRounds = 0
	}
}

func classifyToolResult(err error, content string) (tools.ToolErrorKind, bool) {
	if kind, terminal := tools.ClassifyToolError(err); terminal {
		return kind, true
	}
	return tools.ClassifyToolErrorText(content)
}

func (r turnRunner) applyParallelCap(ctx context.Context, calls []provider.ToolCall) ([]provider.ToolCall, []provider.ToolCall) {
	a := r.agent
	if a.maxParallelToolCalls <= 0 || len(calls) <= a.maxParallelToolCalls {
		return calls, nil
	}
	logx.Info(ctx, "deferring tool calls beyond parallel cap", "agent", a.name, "cap", a.maxParallelToolCalls, "deferred", len(calls)-a.maxParallelToolCalls)
	return calls[:a.maxParallelToolCalls], calls[a.maxParallelToolCalls:]
}

func padMissingToolResults(results []toolCallResult, calls []provider.ToolCall) []toolCallResult {
	if len(results) >= len(calls) {
		return results
	}
	padded := make([]toolCallResult, len(calls))
	gotByID := make(map[string]toolCallResult, len(results))
	for _, result := range results {
		gotByID[result.toolCallID] = result
	}
	for i, tc := range calls {
		if result, ok := gotByID[tc.ID]; ok {
			padded[i] = result
			continue
		}
		padded[i] = toolCallResult{
			toolCallID: tc.ID,
			toolName:   tc.Function.Name,
			result:     "tool execution did not return a result",
			err:        fmt.Errorf("missing executor response for %s", tc.ID),
		}
	}
	return padded
}

// streamFinalDeliveryAfterCap runs one extra ChatStream with tools
// disabled and a synthesis nudge, then persists the assistant message
// with iteration-cap metadata so the chat UI can badge the bubble.
// Returned StreamReader matches the contract of the normal "final
// response" branch above so callers don't need a special case.
func (a *Agent) streamFinalDeliveryAfterCap(ctx context.Context, inboundMsg bus.InboundMessage, messages []provider.Message, sess *session.Session, toolCallCount int, chatterMem *Memory, terminationReason TurnTerminationReason, turnHandle observability.TurnHandle) *provider.StreamReader {
	capMeta := forcedFinalDeliveryMetadata(terminationReason, a.maxToolIterations)
	terminationMessage := forcedFinalDeliveryTerminationMessage(terminationReason, a.maxToolIterations)
	finalMessages := append(messages, forcedFinalDeliveryNudge(terminationReason, a.maxToolIterations))
	ctx = a.contextWithProviderWorkcodeResolver(ctx)
	sr, err := a.provider.ChatStream(ctx, finalMessages, nil, a.model, a.maxTokens, a.temperature)
	if err != nil {
		if isTurnContextTimeout(ctx, err) {
			content := appendAndEmitTerminatedTurn(ctx, sess, contextTimeoutTerminationContent(), TurnTerminationReasonContextTimeout, contextTimeoutTerminationMessage(), nil).Content
			turnHandle.End(err)
			return a.stringStream(content)
		}
		fallback := forcedFinalDeliveryFallback(terminationReason, a.maxToolIterations)
		if !TryClaimTopLevelTurnTermination(ctx) {
			turnHandle.End(err)
			return a.stringStream(fallback)
		}
		fallbackMsg := provider.Message{Role: "assistant", Content: fallback, Metadata: capMeta, Timestamp: time.Now().UnixMilli()}
		sess.Append(fallbackMsg)
		_ = emitTurnEvent(ctx, TurnEvent{Type: "content", Data: map[string]any{"content": fallback, "metadata": capMeta}})
		terminationExtra := map[string]any(nil)
		if terminationReason == TurnTerminationReasonIterationCap {
			terminationExtra = map[string]any{"maxIterations": a.maxToolIterations}
		}
		emitTurnTerminated(ctx, terminationReason, terminationMessage, terminationExtra)
		a.runPostTurn(ctx, inboundMsg, append(messages, fallbackMsg), toolCallCount, chatterMem)
		if fallback != "" && a.obsCfg.Capture.Output {
			turnHandle.SetOutput(observability.RedactText(truncateObsText(fallback, 2000), a.obsCfg.Redaction))
		}
		turnHandle.End(err)
		return a.stringStream(fallback)
	}

	outCh := make(chan provider.StreamChunk, 64)
	outReader := provider.NewStreamReader(outCh)
	capObsCfg := a.obsCfg
	go func() {
		defer close(outCh)
		var full strings.Builder
		replyPersisted := false
		var endErr error
		defer func() {
			if recovered := recover(); recovered != nil {
				endErr = fmt.Errorf("panic recovered: %v", recovered)
				logx.Error(ctx, "recovered panic in streamFinalDeliveryAfterCap goroutine",
					"agent", a.name,
					"channel", inboundMsg.Channel,
					"chat_id", inboundMsg.ChatID,
					"panic", fmt.Sprint(recovered),
					"stack", string(debug.Stack()))
				if !replyPersisted {
					content := strings.TrimSpace(full.String())
					if content == "" {
						content = panicTerminationContent()
					}
					appendAndEmitTerminatedTurn(ctx, sess, content, TurnTerminationReasonPanicRecovered, panicTerminationMessage(recovered), nil)
				}
			}
			if finalText := full.String(); finalText != "" && capObsCfg.Capture.Output {
				turnHandle.SetOutput(observability.RedactText(truncateObsText(finalText, 2000), capObsCfg.Redaction))
			}
			turnHandle.End(endErr)
		}()
		var thinking, thinkingSig string
		var rawAssistant json.RawMessage
		var streamUsage provider.Usage
		streamDone := false
		for {
			chunk, ok := sr.Next()
			if !ok {
				break
			}
			shouldForward := !streamDone
			if chunk.Content != "" {
				full.WriteString(chunk.Content)
				appendTurnOutput(ctx, chunk.Content)
			}
			if chunk.Done {
				streamDone = true
			}
			if chunk.Thinking != "" {
				thinking = chunk.Thinking
			}
			if chunk.ThinkingSignature != "" {
				thinkingSig = chunk.ThinkingSignature
			}
			if len(chunk.RawAssistant) > 0 {
				rawAssistant = chunk.RawAssistant
			}
			if chunk.Usage.InputTokens > 0 || chunk.Usage.OutputTokens > 0 ||
				chunk.Usage.CacheReadTokens > 0 || chunk.Usage.CacheCreationTokens > 0 {
				streamUsage = chunk.Usage
			}
			if shouldForward {
				select {
				case outCh <- chunk:
				default:
					select {
					case outCh <- chunk:
					case <-ctx.Done():
						if errors.Is(ctx.Err(), context.DeadlineExceeded) {
							content := strings.TrimSpace(full.String())
							if content == "" {
								content = contextTimeoutTerminationContent()
							}
							appendAndEmitTerminatedTurn(ctx, sess, content, TurnTerminationReasonContextTimeout, contextTimeoutTerminationMessage(), nil)
							replyPersisted = true
							endErr = ctx.Err()
						}
						return
					}
				}
			}
		}
		if err := sr.Err(); err != nil {
			reason, terminationContent, terminationMessage := terminationContentForStreamError(ctx, err, full.String(), forcedFinalDeliveryFallback(terminationReason, a.maxToolIterations))
			terminationExtra := map[string]any(nil)
			if reason == TurnTerminationReasonUserCancelled {
				terminationContent, terminationExtra = userCancelledTerminationContentForTurn(ctx)
			}
			appendAndEmitTerminatedTurn(ctx, sess, terminationContent, reason, terminationMessage, terminationExtra)
			replyPersisted = true
			endErr = err
			return
		}
		a.meterTokens(ctx, sess, streamUsage)
		resp := &provider.Response{
			Content:      full.String(),
			Thinking:     thinking,
			Usage:        streamUsage,
			RawAssistant: rawAssistant,
		}
		scrubRecoveredToolCallMarkup(resp)
		content := resp.Content
		if content == "" {
			content = forcedFinalDeliveryFallback(terminationReason, a.maxToolIterations)
		}
		finalMsg := provider.Message{
			Role:      "assistant",
			Content:   content,
			Thinking:  resp.Thinking,
			Metadata:  capMeta,
			Timestamp: time.Now().UnixMilli(),
		}
		switch {
		case len(resp.RawAssistant) > 0:
			finalMsg.RawAssistant = resp.RawAssistant
		case thinking != "":
			if raw, err := json.Marshal(map[string]string{
				"type":      "thinking",
				"thinking":  thinking,
				"signature": thinkingSig,
			}); err == nil {
				finalMsg.RawAssistant = raw
			}
		}
		if !TryClaimTopLevelTurnTermination(ctx) {
			replyPersisted = true
			return
		}
		sess.AppendForTurn(store.TurnIDFromContext(ctx), finalMsg)
		resetTurnOutput(ctx)
		replyPersisted = true
		_ = emitTurnEvent(ctx, TurnEvent{Type: "content", Data: map[string]any{
			"content":  "",
			"metadata": capMeta,
		}})
		terminationExtra := map[string]any(nil)
		if terminationReason == TurnTerminationReasonIterationCap {
			terminationExtra = map[string]any{"maxIterations": a.maxToolIterations}
		}
		emitTurnTerminated(ctx, terminationReason, terminationMessage, terminationExtra)
		sess.MarkTerminal(store.TurnIDFromContext(ctx))
		a.runPostTurn(ctx, inboundMsg, append(messages, finalMsg), toolCallCount, chatterMem)
	}()
	return outReader
}

// capReachedNudge is the system message we append before the forced
// final delivery turn. Spells out two things: (a) tools are disabled
// for this call so don't try, (b) deliver the structured output the
// user asked for from whatever was already gathered, marking gaps
// explicitly rather than skipping fields. The model was generally
// burning the entire budget on exploration without ever circling back
// to synthesis — surfacing the constraint explicitly is the cheapest
// nudge that produces a usable artifact.
func capReachedNudge(maxIterations int) provider.Message {
	return provider.Message{
		Role: "system",
		Content: fmt.Sprintf(
			"You've used all %d tool-call iterations available for this turn. Tools are now disabled for this final response — do not attempt to call any. Synthesize what you've already gathered into the most complete deliverable you can: if the user asked for a structured artifact (table, list, ICP summary, email drafts, etc.), produce it now from the existing tool results. For any fields you couldn't resolve, mark them as 'unknown' / 'not found' / 'partial' rather than dropping rows or skipping the structure — give the user something usable plus an honest note about what's missing. Do not apologize without delivering content.",
			maxIterations,
		),
	}
}

// truncationNoticeText returns the suffix appended to a tool result when
// that tool call's arguments were truncated by the upstream LLM and
// repaired by the provider layer. It lives inside the tool result (role
// "tool") instead of a user message so the chat UI does not surface it
// as a separate bubble.
func truncationNoticeText() string {
	return "[System notice] This tool call's arguments were truncated due to max_tokens and have been repaired. " +
		"The actual content may be incomplete. " +
		"If this was write_file or edit_file, read the file and use edit_file to insert or append the missing content at the exact location. " +
		"For other tools, call the same tool again to finish the remaining work."
}

func forcedFinalDeliveryNudge(reason TurnTerminationReason, maxIterations int) provider.Message {
	if reason == TurnTerminationReasonLoopDetected {
		return provider.Message{
			Role:    "system",
			Content: "Tool-loop detected: you repeated the same tool call with the same arguments 3 times. Tools are now disabled for this final response — do not attempt to call any. Synthesize what you've already gathered into the most complete deliverable you can, and explicitly mark any remaining gaps as unknown or partial.",
		}
	}
	if reason == TurnTerminationReasonTerminalTool {
		return provider.Message{
			Role:    "system",
			Content: "A terminal tool error occurred in the previous tool result. Tools are now disabled for this final response — do not attempt to call any. Explain the blocking condition to the user and give the required user/admin action. Do not suggest trying alternate tools in this turn.",
		}
	}
	return capReachedNudge(maxIterations)
}

func forcedFinalDeliveryTerminationMessage(reason TurnTerminationReason, maxIterations int) string {
	if reason == TurnTerminationReasonLoopDetected {
		return "The turn stopped after the agent repeated the same tool call 3 times."
	}
	if reason == TurnTerminationReasonTerminalTool {
		return "The turn stopped after a terminal tool error."
	}
	return fmt.Sprintf("The turn stopped after reaching the %d tool-call limit.", maxIterations)
}

func forcedFinalDeliveryFallback(reason TurnTerminationReason, maxIterations int) string {
	if reason == TurnTerminationReasonLoopDetected {
		return "I stopped because I detected the same tool call repeating 3 times. The response above is synthesized from the partial results gathered before the loop was cut off."
	}
	if reason == TurnTerminationReasonTerminalTool {
		return "I stopped because a tool returned a terminal error. Please address the blocking condition before asking me to continue."
	}
	return fmt.Sprintf("I've reached the maximum number of tool iterations (%d) and couldn't synthesize a final response. The work above represents what I gathered before hitting the limit.", maxIterations)
}

func forcedFinalDeliveryMetadata(reason TurnTerminationReason, maxIterations int) map[string]any {
	if reason == TurnTerminationReasonIterationCap {
		return iterationCapMetadata(maxIterations)
	}
	if reason == TurnTerminationReasonLoopDetected || reason == TurnTerminationReasonTerminalTool {
		return terminationMetadata(reason, forcedFinalDeliveryTerminationMessage(reason, maxIterations), nil)
	}
	return terminationMetadata(reason, forcedFinalDeliveryTerminationMessage(reason, maxIterations), nil)
}
