package setup

import (
	"context"
	"errors"
	"net/http"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/webchatadmission"
)

func (s *Server) acquireWebChatAdmission(w http.ResponseWriter, r *http.Request, flusher http.Flusher, uid, agentID, sessionID string) (*webchatadmission.Lease, bool) {
	if s.chatAdmission == nil {
		return &webchatadmission.Lease{}, true
	}
	limits := s.chatAdmission.Limits()
	admissionCtx := r.Context()
	var cancel context.CancelFunc
	if limits.QueueWaitTimeout > 0 {
		admissionCtx, cancel = context.WithTimeout(r.Context(), limits.QueueWaitTimeout)
	}
	if cancel != nil {
		defer cancel()
	}
	req := webchatadmission.Request{UserID: uid, AgentID: agentID, SessionID: sessionID}
	lease, decision, err := s.chatAdmission.Acquire(admissionCtx, req, func(state webchatadmission.QueueState) {
		if state.Decision == webchatadmission.DecisionAdmitted {
			return
		}
		eventType := "queue_update"
		if state.Decision == webchatadmission.DecisionQueued && state.WaitMs == 0 {
			eventType = "queued"
		}
		if state.Decision == webchatadmission.DecisionRejected {
			eventType = "error"
		}
		forwardEvent(w, flusher, agent.EventEnvelope{Seq: -1, Event: agent.ChatEvent{
			Type: eventType,
			Data: admissionEventData(state),
		}})
	})
	if err != nil {
		s.writeAdmissionWaitError(w, r, flusher, decision, agentID, sessionID, err)
		return nil, false
	}
	if lease == nil {
		logx.Warn(r.Context(), "web chat admission rejected",
			"decision", decision,
			"agent", agentID,
			"session", sessionID)
		forwardEvent(w, flusher, agent.EventEnvelope{Seq: -1, Event: agent.ChatEvent{Type: "done"}})
		return nil, false
	}
	if decision == webchatadmission.DecisionQueued {
		forwardEvent(w, flusher, agent.EventEnvelope{Seq: -1, Event: agent.ChatEvent{
			Type: "queue_admitted",
			Data: map[string]any{"decision": webchatadmission.DecisionAdmitted},
		}})
	}
	logx.Info(r.Context(), "web chat admission granted",
		"decision", decision,
		"agent", agentID,
		"session", sessionID)
	return lease, true
}

func (s *Server) acquireImmediateWebChatAdmission(w http.ResponseWriter, r *http.Request, uid, agentID, sessionID string) (*webchatadmission.Lease, bool) {
	if s.chatAdmission == nil {
		return &webchatadmission.Lease{}, true
	}
	req := webchatadmission.Request{UserID: uid, AgentID: agentID, SessionID: sessionID}
	lease, state, ok := s.chatAdmission.TryAcquire(req)
	if ok {
		logx.Info(r.Context(), "web chat immediate admission granted",
			"agent", agentID,
			"session", sessionID)
		return lease, true
	}
	logx.Warn(r.Context(), "web chat immediate admission rejected",
		"reason", state.Reason,
		"agent", agentID,
		"session", sessionID)
	data := admissionEventData(state)
	data["ok"] = false
	data["error"] = data["message"]
	data["code"] = "web_chat_admission_busy"
	jsonResponse(w, http.StatusTooManyRequests, data)
	return nil, false
}

func (s *Server) writeAdmissionWaitError(w http.ResponseWriter, r *http.Request, flusher http.Flusher, decision, agentID, sessionID string, err error) {
	code := "web_chat_queue_cancelled"
	msg := "The queued chat request was cancelled before it started."
	if errors.Is(err, context.DeadlineExceeded) {
		code = "web_chat_queue_timeout"
		msg = "当前排队时间较长，本次消息未开始处理。请稍后重试。"
	}
	logx.Warn(r.Context(), "web chat admission wait ended",
		"decision", decision,
		"code", code,
		"agent", agentID,
		"session", sessionID,
		"error", err)
	forwardEvent(w, flusher, agent.EventEnvelope{Seq: -1, Event: agent.ChatEvent{Type: "error", Data: map[string]any{
		"code":    code,
		"message": msg,
	}}})
	forwardEvent(w, flusher, agent.EventEnvelope{Seq: -1, Event: agent.ChatEvent{Type: "done"}})
}

func admissionEventData(state webchatadmission.QueueState) map[string]any {
	data := map[string]any{
		"decision":             state.Decision,
		"reason":               state.Reason,
		"position":             state.Position,
		"vmRunning":            state.VMRunning,
		"vmQueued":             state.VMQueued,
		"userRunning":          state.UserRunning,
		"userQueued":           state.UserQueued,
		"agentRunning":         state.AgentRunning,
		"agentQueued":          state.AgentQueued,
		"vmRunningMax":         state.VMRunningMax,
		"vmQueuedMax":          state.VMQueuedMax,
		"userRunningMaxPerVM":  state.UserRunningMaxPerVM,
		"userQueuedMaxPerVM":   state.UserQueuedMaxPerVM,
		"agentRunningMaxPerVM": state.AgentRunningMaxPerVM,
		"agentQueuedMaxPerVM":  state.AgentQueuedMaxPerVM,
		"waitMs":               state.WaitMs,
		"retryAfterSeconds":    10,
		"estimatedWaitSeconds": estimateQueueWaitSeconds(state.Position),
	}
	if state.Decision == webchatadmission.DecisionRejected {
		data["code"] = "web_chat_queue_full"
		data["message"] = admissionRejectMessage(state.Reason)
	}
	return data
}

func estimateQueueWaitSeconds(position int) int {
	if position <= 0 {
		return 0
	}
	return position * 5
}

func admissionRejectMessage(reason string) string {
	switch reason {
	case webchatadmission.ReasonUserRunningFull, webchatadmission.ReasonUserQueueFull:
		return "你当前已有多个对话在排队或运行，请等待其中一个完成后再发送。"
	case webchatadmission.ReasonAgentRunningFull, webchatadmission.ReasonAgentQueueFull:
		return "这个 agent 当前使用人数较多，请稍后再试。"
	default:
		return "当前请求过多，请稍后重试。"
	}
}
