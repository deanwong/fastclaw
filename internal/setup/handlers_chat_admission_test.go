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
	"github.com/fastclaw-ai/fastclaw/internal/webchatadmission"
)

func TestHandleChatStreamAdmissionQueueFullReturnsSSEError(t *testing.T) {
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

	enabled := true
	admission := webchatadmission.NewLocal(config.WebChatAdmissionCfg{
		Enabled:             &enabled,
		VMRunningMax:        1,
		VMQueuedMax:         1,
		UserRunningMaxPerVM: 2,
		UserQueuedMaxPerVM:  2,
	})
	s.SetWebChatAdmission(admission)
	runningLease, _, err := admission.Acquire(ctx, webchatadmission.Request{UserID: regularUser.ID, AgentID: "agent-a", SessionID: "held-running"}, nil)
	if err != nil {
		t.Fatalf("Acquire running: %v", err)
	}
	defer runningLease.Release()
	queueCtx, cancelQueued := context.WithCancel(ctx)
	defer cancelQueued()
	go func() {
		_, _, _ = admission.Acquire(queueCtx, webchatadmission.Request{UserID: regularUser.ID, AgentID: "agent-a", SessionID: "held-queued"}, nil)
	}()
	waitForAdmissionQueue(t, admission, 1)

	body, err := json.Marshal(chatRequest{AgentID: "agent-a", SessionID: "session-1", Message: "hello"})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	req := authTestJSONRequest(t, ctx, resolver, http.MethodPost, "/api/chat/stream", regularUser.ID, string(body))
	rr := httptest.NewRecorder()
	s.authMiddleware(s.handleChatStream)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 body=%s", rr.Code, rr.Body.String())
	}
	got := rr.Body.String()
	if !strings.Contains(got, `"type":"error"`) || !strings.Contains(got, `"code":"web_chat_queue_full"`) {
		t.Fatalf("SSE body missing queue full error: %s", got)
	}
	select {
	case <-prov.startedCh:
		t.Fatal("provider started despite admission rejection")
	default:
	}
}

func TestHandleChatAdmissionRejectsImmediateWhenBusy(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, regularUser := newAuthTestServer(t, ctx)
	prov := &chatAdmissionTestProvider{startedCh: make(chan struct{})}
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

	enabled := true
	admission := webchatadmission.NewLocal(config.WebChatAdmissionCfg{
		Enabled:             &enabled,
		VMRunningMax:        1,
		VMQueuedMax:         1,
		UserRunningMaxPerVM: 2,
		UserQueuedMaxPerVM:  2,
	})
	s.SetWebChatAdmission(admission)
	runningLease, _, err := admission.Acquire(ctx, webchatadmission.Request{UserID: regularUser.ID, AgentID: "agent-a", SessionID: "held-running"}, nil)
	if err != nil {
		t.Fatalf("Acquire running: %v", err)
	}
	defer runningLease.Release()

	body, err := json.Marshal(chatRequest{AgentID: "agent-a", SessionID: "session-1", Message: "hello"})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	req := authTestJSONRequest(t, ctx, resolver, http.MethodPost, "/api/chat", regularUser.ID, string(body))
	rr := httptest.NewRecorder()
	s.authMiddleware(s.handleChat)(rr, req)
	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 body=%s", rr.Code, rr.Body.String())
	}
	got := rr.Body.String()
	if !strings.Contains(got, `"code":"web_chat_admission_busy"`) || !strings.Contains(got, `"reason":"vm_running_full"`) {
		t.Fatalf("body missing admission busy error: %s", got)
	}
	select {
	case <-prov.startedCh:
		t.Fatal("provider started despite immediate admission rejection")
	default:
	}
}

func TestHandlePatchWebChatAdmissionPersistsAndUpdatesRuntime(t *testing.T) {
	ctx := context.Background()
	s, resolver, adminUser, _ := newAuthTestServer(t, ctx)
	body := `{"vmRunningMax":3,"vmQueuedMax":4,"queueStatusIntervalSec":1}`
	req := authTestJSONRequest(t, ctx, resolver, http.MethodPatch, "/api/admin/web-chat/admission", adminUser.ID, body)
	rr := httptest.NewRecorder()
	s.requireSuperAdmin(s.handlePatchWebChatAdmission)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 body=%s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK     bool `json:"ok"`
		Limits struct {
			VMRunningMax           int `json:"vmRunningMax"`
			VMQueuedMax            int `json:"vmQueuedMax"`
			QueueStatusIntervalSec int `json:"queueStatusIntervalSec"`
		} `json:"limits"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("Decode response: %v", err)
	}
	if !resp.OK || resp.Limits.VMRunningMax != 3 || resp.Limits.VMQueuedMax != 4 || resp.Limits.QueueStatusIntervalSec != 1 {
		t.Fatalf("response = %+v", resp)
	}
	if snap := s.chatAdmission.Snapshot(); snap.VMRunningMax != 3 || snap.VMQueuedMax != 4 {
		t.Fatalf("snapshot = %+v", snap)
	}
	rec, err := s.dataStore.GetConfigByName(ctx, store.KindSetting, "", "", webChatAdmissionNamespace)
	if err != nil {
		t.Fatalf("GetConfigByName: %v", err)
	}
	if rec.Data["vmRunningMax"] != float64(3) || rec.Data["vmQueuedMax"] != float64(4) {
		t.Fatalf("stored data = %+v", rec.Data)
	}
}

func TestHandlePutWebChatAdmissionReplacesWithDefaults(t *testing.T) {
	ctx := context.Background()
	s, resolver, adminUser, _ := newAuthTestServer(t, ctx)

	patchReq := authTestJSONRequest(t, ctx, resolver, http.MethodPatch, "/api/admin/web-chat/admission", adminUser.ID, `{"vmRunningMax":3}`)
	patchRR := httptest.NewRecorder()
	s.requireSuperAdmin(s.handlePatchWebChatAdmission)(patchRR, patchReq)
	if patchRR.Code != http.StatusOK {
		t.Fatalf("patch status = %d body=%s", patchRR.Code, patchRR.Body.String())
	}

	putReq := authTestJSONRequest(t, ctx, resolver, http.MethodPut, "/api/admin/web-chat/admission", adminUser.ID, `{"vmQueuedMax":9}`)
	putRR := httptest.NewRecorder()
	s.requireSuperAdmin(s.handlePutWebChatAdmission)(putRR, putReq)
	if putRR.Code != http.StatusOK {
		t.Fatalf("put status = %d body=%s", putRR.Code, putRR.Body.String())
	}
	snap := s.chatAdmission.Snapshot()
	if snap.VMRunningMax != 50 || snap.VMQueuedMax != 9 {
		t.Fatalf("snapshot = %+v", snap)
	}
}

type chatAdmissionTestProvider struct {
	startedCh chan struct{}
}

func (p *chatAdmissionTestProvider) Chat(ctx context.Context, messages []provider.Message, tools []provider.Tool, model string, maxTokens int, temperature float64) (*provider.Response, error) {
	select {
	case <-p.startedCh:
	default:
		close(p.startedCh)
	}
	return &provider.Response{Content: "ok"}, nil
}

func (p *chatAdmissionTestProvider) ChatStream(ctx context.Context, messages []provider.Message, tools []provider.Tool, model string, maxTokens int, temperature float64) (*provider.StreamReader, error) {
	select {
	case <-p.startedCh:
	default:
		close(p.startedCh)
	}
	ch := make(chan provider.StreamChunk, 2)
	ch <- provider.StreamChunk{Content: "ok"}
	ch <- provider.StreamChunk{Done: true}
	close(ch)
	return provider.NewStreamReader(ch), nil
}

func waitForAdmissionQueue(t *testing.T, admission *webchatadmission.Local, queued int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if admission.Snapshot().VMQueued == queued {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("queued count = %d, want %d", admission.Snapshot().VMQueued, queued)
}
