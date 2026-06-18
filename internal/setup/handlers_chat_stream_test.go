package setup

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/api"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type chatStreamTestResolver struct {
	space *api.UserSpaceView
}

func (r *chatStreamTestResolver) UserSpaceFor(userID string) (*api.UserSpaceView, error) {
	return r.space, nil
}
func (r *chatStreamTestResolver) LocalAgentManager() *agent.Manager { return nil }
func (r *chatStreamTestResolver) IsCloudMode() bool                 { return true }

type disconnectAwareProvider struct {
	startedCh  chan struct{}
	releaseCh  chan struct{}
	canceledCh chan error
}

func (p *disconnectAwareProvider) Chat(ctx context.Context, messages []provider.Message, tools []provider.Tool, model string, maxTokens int, temperature float64) (*provider.Response, error) {
	return nil, context.Canceled
}

func (p *disconnectAwareProvider) ChatStream(ctx context.Context, messages []provider.Message, tools []provider.Tool, model string, maxTokens int, temperature float64) (*provider.StreamReader, error) {
	select {
	case <-p.startedCh:
	default:
		close(p.startedCh)
	}
	select {
	case <-ctx.Done():
		select {
		case p.canceledCh <- ctx.Err():
		default:
		}
		return nil, ctx.Err()
	case <-p.releaseCh:
		ch := make(chan provider.StreamChunk, 2)
		go func() {
			ch <- provider.StreamChunk{Content: "ok"}
			ch <- provider.StreamChunk{Done: true}
			close(ch)
		}()
		return provider.NewStreamReader(ch), nil
	}
}

func TestEmitTerminationFallbackPersistsTimeoutReason(t *testing.T) {
	ctx := context.Background()
	s, _, _, regularUser := newAuthTestServer(t, ctx)
	hub := agent.NewEventHub()
	if err := s.dataStore.SaveAgent(ctx, &store.AgentRecord{
		ID:         "agent-a",
		UserID:     regularUser.ID,
		Name:       "agent-a",
		Visibility: store.AgentVisibilityPrivate,
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}

	rec := &store.SessionRecord{
		Channel:   "web",
		ChatID:    "session-1",
		ProjectID: "",
		Messages: []store.SessionMessage{{
			Role:      "user",
			Content:   "hello",
			Timestamp: time.Now(),
		}},
		UpdatedAt: time.Now(),
	}
	if err := s.dataStore.SaveSession(ctx, regularUser.ID, "agent-a", "session-1", rec); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	fallbackCtx := agent.ContextWithStream(ctx, nil, s.dataStore, hub, regularUser.ID, "agent-a", "session-1")
	envs := emitTerminationFallback(
		fallbackCtx,
		s.dataStore,
		hub,
		regularUser.ID,
		"agent-a",
		"session-1",
		"Server timeout.",
		agent.TurnTerminationReasonContextTimeout,
		"The turn hit the server timeout before the agent finished.",
		map[string]any{"timeoutMinutes": 45},
	)
	if len(envs) != 3 {
		t.Fatalf("env count = %d, want 3", len(envs))
	}
	if envs[0].Event.Type != "content" {
		t.Fatalf("first event = %q, want content", envs[0].Event.Type)
	}
	if envs[1].Event.Type != "turn_terminated" {
		t.Fatalf("second event = %q, want turn_terminated", envs[1].Event.Type)
	}
	if envs[2].Event.Type != "done" {
		t.Fatalf("third event = %q, want done", envs[2].Event.Type)
	}

	stored, err := s.dataStore.GetSession(ctx, regularUser.ID, "agent-a", "session-1")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if len(stored.Messages) == 0 {
		t.Fatal("expected stored session messages")
	}
	last := stored.Messages[len(stored.Messages)-1]
	if last.Role != "assistant" {
		t.Fatalf("last role = %q, want assistant", last.Role)
	}
	if last.Metadata == nil {
		t.Fatal("missing termination metadata on stored assistant message")
	}
	if got := last.Metadata["terminationReason"]; got != "context_timeout" {
		t.Fatalf("terminationReason = %#v, want context_timeout", got)
	}

	events, err := s.dataStore.ListSessionEventsSince(ctx, regularUser.ID, "agent-a", "session-1", -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	if len(events) < 3 {
		t.Fatalf("event count = %d, want at least 3", len(events))
	}
	var sawContent bool
	var sawTimeout bool
	var sawDone bool
	for _, evt := range events {
		if evt.Type == "content" {
			sawContent = true
		}
		if evt.Type == "turn_terminated" && strings.Contains(string(evt.Data), "context_timeout") {
			sawTimeout = true
		}
		if evt.Type == "done" {
			sawDone = true
		}
	}
	if !sawTimeout {
		t.Fatalf("context_timeout turn_terminated event missing: %#v", events)
	}
	if !sawContent {
		t.Fatalf("content event missing after timeout fallback: %#v", events)
	}
	if !sawDone {
		t.Fatalf("done event missing after timeout fallback: %#v", events)
	}
}

func TestEmitTerminationFallbackClaimsOnce(t *testing.T) {
	ctx := context.Background()
	s, _, _, regularUser := newAuthTestServer(t, ctx)
	hub := agent.NewEventHub()
	if err := s.dataStore.SaveAgent(ctx, &store.AgentRecord{
		ID:         "agent-a",
		UserID:     regularUser.ID,
		Name:       "agent-a",
		Visibility: store.AgentVisibilityPrivate,
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	rec := &store.SessionRecord{
		Channel:   "web",
		ChatID:    "session-1",
		ProjectID: "",
		Messages: []store.SessionMessage{{
			Role:      "user",
			Content:   "hello",
			Timestamp: time.Now(),
		}},
		UpdatedAt: time.Now(),
	}
	if err := s.dataStore.SaveSession(ctx, regularUser.ID, "agent-a", "session-1", rec); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	fallbackCtx := agent.ContextWithStream(ctx, nil, s.dataStore, hub, regularUser.ID, "agent-a", "session-1")
	first := emitTerminationFallback(
		fallbackCtx,
		s.dataStore,
		hub,
		regularUser.ID,
		"agent-a",
		"session-1",
		"Server timeout.",
		agent.TurnTerminationReasonContextTimeout,
		"The turn hit the server timeout before the agent finished.",
		map[string]any{"timeoutMinutes": 45},
	)
	second := emitTerminationFallback(
		fallbackCtx,
		s.dataStore,
		hub,
		regularUser.ID,
		"agent-a",
		"session-1",
		"Server timeout.",
		agent.TurnTerminationReasonContextTimeout,
		"The turn hit the server timeout before the agent finished.",
		map[string]any{"timeoutMinutes": 45},
	)
	if len(first) != 3 {
		t.Fatalf("first env count = %d, want 3", len(first))
	}
	if len(second) != 0 {
		t.Fatalf("second env count = %d, want 0", len(second))
	}

	stored, err := s.dataStore.GetSession(ctx, regularUser.ID, "agent-a", "session-1")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	assistantCount := 0
	for _, msg := range stored.Messages {
		if msg.Role == "assistant" {
			assistantCount++
		}
	}
	if assistantCount != 1 {
		t.Fatalf("assistant message count = %d, want 1", assistantCount)
	}

	events, err := s.dataStore.ListSessionEventsSince(ctx, regularUser.ID, "agent-a", "session-1", -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	terminatedCount := 0
	for _, evt := range events {
		if evt.Type == "turn_terminated" {
			terminatedCount++
		}
	}
	if terminatedCount != 1 {
		t.Fatalf("turn_terminated count = %d, want 1", terminatedCount)
	}
}

func TestWatchDetachedTurnTimeoutPersistsFallback(t *testing.T) {
	ctx := context.Background()
	s, _, _, regularUser := newAuthTestServer(t, ctx)
	hub := agent.NewEventHub()
	if err := s.dataStore.SaveAgent(ctx, &store.AgentRecord{
		ID:         "agent-a",
		UserID:     regularUser.ID,
		Name:       "agent-a",
		Visibility: store.AgentVisibilityPrivate,
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	rec := &store.SessionRecord{
		Channel:   "web",
		ChatID:    "session-1",
		ProjectID: "",
		Messages: []store.SessionMessage{{
			Role:      "user",
			Content:   "hello",
			Timestamp: time.Now(),
		}},
		UpdatedAt: time.Now(),
	}
	if err := s.dataStore.SaveSession(ctx, regularUser.ID, "agent-a", "session-1", rec); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	watchCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	watchCtx = agent.ContextWithStream(watchCtx, nil, s.dataStore, hub, regularUser.ID, "agent-a", "session-1")
	watchDetachedTurnTimeout(watchCtx, func() {}, make(chan struct{}), s.dataStore, hub, regularUser.ID, "agent-a", "session-1", agentTurnTimeout)

	stored, err := s.dataStore.GetSession(ctx, regularUser.ID, "agent-a", "session-1")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	last := stored.Messages[len(stored.Messages)-1]
	if last.Role != "assistant" {
		t.Fatalf("last role = %q, want assistant", last.Role)
	}
	if last.Metadata == nil {
		t.Fatal("missing termination metadata on watchdog fallback message")
	}
	if got := last.Metadata["terminationReason"]; got != "context_timeout" {
		t.Fatalf("terminationReason = %#v, want context_timeout", got)
	}

	events, err := s.dataStore.ListSessionEventsSince(ctx, regularUser.ID, "agent-a", "session-1", -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	terminatedCount := 0
	for _, evt := range events {
		if evt.Type == "turn_terminated" && strings.Contains(string(evt.Data), "context_timeout") {
			terminatedCount++
		}
	}
	if terminatedCount != 1 {
		t.Fatalf("context_timeout turn_terminated count = %d, want 1", terminatedCount)
	}
}

func TestHandleChatStreamClientDisconnectKeepsAgentRunning(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, regularUser := newAuthTestServer(t, ctx)
	prov := &disconnectAwareProvider{
		startedCh:  make(chan struct{}),
		releaseCh:  make(chan struct{}),
		canceledCh: make(chan error, 1),
	}
	mgr, err := agent.NewManager(nil, nil, nil, agent.WithUserID(regularUser.ID))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	rc := config.ResolvedAgent{
		ID:        "agent-a",
		UserID:    regularUser.ID,
		Home:      t.TempDir(),
		Workspace: t.TempDir(),
		Model:     "test/model",
	}
	if err := mgr.AddAgent(rc, prov, nil); err != nil {
		t.Fatalf("AddAgent: %v", err)
	}
	s.SetUserResolver(&chatStreamTestResolver{space: &api.UserSpaceView{UserID: regularUser.ID, Agents: mgr}})

	body, err := json.Marshal(chatRequest{AgentID: "agent-a", SessionID: "session-1", Message: "hello"})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	req := authTestJSONRequest(t, ctx, resolver, http.MethodPost, "/api/chat/stream", regularUser.ID, string(body))
	clientCtx, cancelClient := context.WithCancel(req.Context())
	defer cancelClient()
	req = req.WithContext(clientCtx)
	rr := httptest.NewRecorder()

	handler := s.authMiddleware(s.handleChatStream)
	handlerDone := make(chan struct{})
	go func() {
		defer close(handlerDone)
		handler(rr, req)
	}()

	select {
	case <-prov.startedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("provider did not start")
	}

	cancelClient()

	select {
	case <-handlerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not return after client disconnect")
	}

	select {
	case err := <-prov.canceledCh:
		t.Fatalf("agent context canceled immediately on client disconnect: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	close(prov.releaseCh)
	select {
	case <-time.After(500 * time.Millisecond):
	case <-prov.canceledCh:
	}
}
