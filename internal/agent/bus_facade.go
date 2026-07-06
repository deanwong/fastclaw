package agent

import (
	"context"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

// HandleMessage processes an inbound bus message through the ReAct loop.
func (a *Agent) HandleMessage(ctx context.Context, msg bus.InboundMessage) string {
	return a.handleTurn(ctx, newBufferedTurnRequest(msg))
}

// HandleMessageStream processes an inbound bus message through the ReAct loop
// and returns a StreamReader for the final response. Tool call iterations use
// non-streaming Chat; the final text response uses ChatStream for true SSE
// streaming.
func (a *Agent) HandleMessageStream(ctx context.Context, msg bus.InboundMessage) *provider.StreamReader {
	return a.handleTurnStream(ctx, newStreamTurnRequest(msg))
}

// HandleAPIChatBySessionKey runs an OpenAPI chat turn against an existing
// canonical session key. The API channel is explicit, while chatID mirrors
// sessionKey so downstream route metadata stays isolated from web/IM channels.
func (a *Agent) HandleAPIChatBySessionKey(ctx context.Context, sessionKey, projectID, userID, text string, imageURLs []string, params map[string]any) string {
	msg := apiSessionMessage(sessionKey, projectID, userID, text, imageURLs, params)
	return a.handleTurn(ctx, newBufferedTurnRequest(msg).WithSession(a.sessions.GetByKeyWithRoute(sessionKey, "api", "", sessionKey, projectID)))
}

// HandleAPIChatBySessionKeyStream is the streaming counterpart to
// HandleAPIChatBySessionKey.
func (a *Agent) HandleAPIChatBySessionKeyStream(ctx context.Context, sessionKey, projectID, userID, text string, imageURLs []string, params map[string]any) *provider.StreamReader {
	msg := apiSessionMessage(sessionKey, projectID, userID, text, imageURLs, params)
	return a.handleTurnStream(ctx, newStreamTurnRequest(msg).WithSession(a.sessions.GetByKeyWithRoute(sessionKey, "api", "", sessionKey, projectID)))
}

func apiSessionMessage(sessionKey, projectID, userID, text string, imageURLs []string, params map[string]any) bus.InboundMessage {
	return bus.InboundMessage{
		Channel:   "api",
		ChatID:    sessionKey,
		UserID:    userID,
		ProjectID: projectID,
		Text:      text,
		PeerKind:  "dm",
		Params:    params,
		PhotoURLs: imageURLs,
	}
}

// SteerInbound buffers a steering message for an in-flight turn keyed by
// the inbound message's (channel, accountID, chatID, projectID) -- the
// SAME fields HandleMessage resolves the session with (NOT the
// taskqueue's per-agent accountID), so the pointer matches the running
// turn. `text` is the already-formatted body the Submit path would have
// delivered (e.g. the group `\[name\]:` prefix). Returns false when no
// turn is active so the caller falls back to taskQueue.Submit.
func (a *Agent) SteerInbound(msg bus.InboundMessage, text string) bool {
	sess := a.sessions.Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	return sess.PushSteerIfActive(provider.Message{
		Role:      "user",
		Content:   text,
		Metadata:  senderMetadata(msg),
		Timestamp: time.Now().UnixMilli(),
	})
}
