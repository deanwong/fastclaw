package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestPlatformAssistantEnsureCreatesAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	s, resolver, admin, _ := newAuthTestServer(t, ctx)

	req := authTestRequest(t, ctx, resolver, http.MethodPost, "/api/admin/agents/platform-assistant/ensure", admin.ID)
	req.Body = ioBody(`{"visibility":"public"}`)
	rr := httptest.NewRecorder()
	s.requireSuperAdmin(s.handleEnsurePlatformAssistant)(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("ensure status = %d, want %d body=%s", rr.Code, http.StatusCreated, rr.Body.String())
	}
	var created struct {
		Agent struct {
			ID         string `json:"id"`
			Visibility string `json:"visibility"`
			IsPublic   bool   `json:"isPublic"`
			UserID     string `json:"userId"`
		} `json:"agent"`
		Created bool `json:"created"`
	}
	if err := json.NewDecoder(bytes.NewReader(rr.Body.Bytes())).Decode(&created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if !created.Created || created.Agent.ID != PlatformAssistantAgentID || created.Agent.UserID != admin.ID {
		t.Fatalf("created response = %+v", created)
	}
	if created.Agent.Visibility != store.AgentVisibilityPublic || !created.Agent.IsPublic {
		t.Fatalf("visibility = %q public=%v, want public/true", created.Agent.Visibility, created.Agent.IsPublic)
	}
	marker, err := s.dataStore.GetConfigByName(ctx, store.KindSetting, "", "", platformAssistantMarkerName)
	if err != nil || marker == nil {
		t.Fatalf("marker missing: %v", err)
	}
	if marker.Data["agentId"] != PlatformAssistantAgentID {
		t.Fatalf("marker agentId = %v", marker.Data["agentId"])
	}

	req = authTestRequest(t, ctx, resolver, http.MethodPost, "/api/admin/agents/platform-assistant/ensure", admin.ID)
	req.Body = ioBody(`{"visibility":"private"}`)
	rr = httptest.NewRecorder()
	s.requireSuperAdmin(s.handleEnsurePlatformAssistant)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("ensure existing status = %d, want %d body=%s", rr.Code, http.StatusOK, rr.Body.String())
	}
	var existing struct {
		Agent struct {
			Visibility string `json:"visibility"`
		} `json:"agent"`
		Created bool `json:"created"`
	}
	if err := json.NewDecoder(bytes.NewReader(rr.Body.Bytes())).Decode(&existing); err != nil {
		t.Fatalf("decode existing: %v", err)
	}
	if existing.Created || existing.Agent.Visibility != store.AgentVisibilityPublic {
		t.Fatalf("existing response = %+v", existing)
	}
}

func TestPlatformAssistantEnsureRejectsNonAdminAndConflicts(t *testing.T) {
	ctx := context.Background()
	s, resolver, admin, regular := newAuthTestServer(t, ctx)

	req := authTestRequest(t, ctx, resolver, http.MethodPost, "/api/admin/agents/platform-assistant/ensure", regular.ID)
	req.Body = ioBody(`{}`)
	rr := httptest.NewRecorder()
	s.requireSuperAdmin(s.handleEnsurePlatformAssistant)(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("non-admin status = %d, want %d", rr.Code, http.StatusForbidden)
	}

	if err := s.dataStore.SaveAgent(ctx, &store.AgentRecord{
		ID:         PlatformAssistantAgentID,
		UserID:     regular.ID,
		Name:       "Conflicting",
		Visibility: store.AgentVisibilityPrivate,
	}); err != nil {
		t.Fatalf("SaveAgent conflict: %v", err)
	}
	req = authTestRequest(t, ctx, resolver, http.MethodPost, "/api/admin/agents/platform-assistant/ensure", admin.ID)
	req.Body = ioBody(`{}`)
	rr = httptest.NewRecorder()
	s.requireSuperAdmin(s.handleEnsurePlatformAssistant)(rr, req)
	if rr.Code != http.StatusConflict {
		t.Fatalf("fixed-id conflict status = %d, want %d body=%s", rr.Code, http.StatusConflict, rr.Body.String())
	}
}

func TestPlatformAssistantPatchRestrictedACL(t *testing.T) {
	ctx := context.Background()
	s, resolver, admin, regular := newAuthTestServer(t, ctx)

	ensureReq := authTestRequest(t, ctx, resolver, http.MethodPost, "/api/admin/agents/platform-assistant/ensure", admin.ID)
	ensureReq.Body = ioBody(`{}`)
	ensureRR := httptest.NewRecorder()
	s.requireSuperAdmin(s.handleEnsurePlatformAssistant)(ensureRR, ensureReq)
	if ensureRR.Code != http.StatusCreated {
		t.Fatalf("ensure status = %d body=%s", ensureRR.Code, ensureRR.Body.String())
	}

	group := &store.GroupRecord{
		ID:     "grp_platform_staff",
		Scope:  store.GroupScopeSystem,
		UserID: "",
		Name:   "Platform Staff",
	}
	if err := s.dataStore.SaveGroup(ctx, group); err != nil {
		t.Fatalf("SaveGroup: %v", err)
	}
	if err := s.dataStore.SetGroupMembers(ctx, group.ID, []store.GroupMemberRecord{{GroupID: group.ID, UserID: regular.ID, Role: "member"}}); err != nil {
		t.Fatalf("SetGroupMembers: %v", err)
	}

	patchReq := authTestRequest(t, ctx, resolver, http.MethodPatch, "/api/admin/agents/platform-assistant", admin.ID)
	patchReq.Body = ioBody(`{"description":"Shared assistant","visibility":"restricted","acl":[{"principalType":"group","principalId":"grp_platform_staff"}]}`)
	patchRR := httptest.NewRecorder()
	s.requireSuperAdmin(s.handlePatchPlatformAssistant)(patchRR, patchReq)
	if patchRR.Code != http.StatusOK {
		t.Fatalf("patch status = %d want %d body=%s", patchRR.Code, http.StatusOK, patchRR.Body.String())
	}
	rec, err := s.dataStore.GetAgent(ctx, PlatformAssistantAgentID)
	if err != nil {
		t.Fatalf("GetAgent: %v", err)
	}
	if rec.Visibility != store.AgentVisibilityRestricted {
		t.Fatalf("visibility = %q, want restricted", rec.Visibility)
	}
	if desc, _ := rec.Config["description"].(string); desc != "Shared assistant" {
		t.Fatalf("description = %q", desc)
	}
	ok, err := s.dataStore.UserCanAccessAgentACL(ctx, PlatformAssistantAgentID, regular.ID)
	if err != nil || !ok {
		t.Fatalf("UserCanAccessAgentACL = %v, %v; want true, nil", ok, err)
	}
}

func TestPlatformAssistantDeleteIsProtected(t *testing.T) {
	ctx := context.Background()
	s, resolver, admin, _ := newAuthTestServer(t, ctx)

	ensureReq := authTestRequest(t, ctx, resolver, http.MethodPost, "/api/admin/agents/platform-assistant/ensure", admin.ID)
	ensureReq.Body = ioBody(`{}`)
	ensureRR := httptest.NewRecorder()
	s.requireSuperAdmin(s.handleEnsurePlatformAssistant)(ensureRR, ensureReq)
	if ensureRR.Code != http.StatusCreated {
		t.Fatalf("ensure status = %d body=%s", ensureRR.Code, ensureRR.Body.String())
	}

	deleteReq := authTestRequest(t, ctx, resolver, http.MethodDelete, "/api/agents/"+PlatformAssistantAgentID, admin.ID)
	deleteReq.SetPathValue("id", PlatformAssistantAgentID)
	deleteRR := httptest.NewRecorder()
	s.authMiddleware(s.handleDeleteAgent)(deleteRR, deleteReq)
	if deleteRR.Code != http.StatusConflict {
		t.Fatalf("delete status = %d, want %d body=%s", deleteRR.Code, http.StatusConflict, deleteRR.Body.String())
	}
	if rec, err := s.dataStore.GetAgent(ctx, PlatformAssistantAgentID); err != nil || rec == nil {
		t.Fatalf("platform assistant deleted, rec=%v err=%v", rec, err)
	}
}

func ioBody(s string) io.ReadCloser {
	return io.NopCloser(bytes.NewBufferString(s))
}
