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

type agentSkillPacksResponse struct {
	OK        bool            `json:"ok"`
	Available []skillPackInfo `json:"available"`
	Selected  []string        `json:"selected"`
	Error     string          `json:"error"`
}

// authBodyRequest builds a session-authenticated request carrying a JSON body.
func authBodyRequest(t *testing.T, ctx context.Context, resolver interface {
	IssueSession(context.Context, string) (*http.Cookie, error)
}, method, path, userID string, body io.Reader) *http.Request {
	t.Helper()
	cookie, err := resolver.IssueSession(ctx, userID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}
	req := httptest.NewRequest(method, path, body)
	req.AddCookie(cookie)
	return req
}

// seedSkillPack registers a pack in the system-scope registry via the
// admin create handler so agent-owner requests can see it as available.
func seedSkillPack(t *testing.T, ctx context.Context, s *Server, resolver interface {
	IssueSession(context.Context, string) (*http.Cookie, error)
}, adminID, packID string) {
	t.Helper()
	body := bytes.NewBufferString(`{"id":"` + packID + `","title":"` + packID + `"}`)
	req := authBodyRequest(t, ctx, resolver, http.MethodPost, "/api/skillpacks", adminID, body)
	rr := httptest.NewRecorder()
	s.authMiddleware(s.handleCreateSkillPack)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("seed pack %q status = %d body=%s", packID, rr.Code, rr.Body.String())
	}
}

func TestGetAgentSkillPacksNoRowMeansGlobalOnly(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	ctx := context.Background()
	s, resolver, _, owner := newAuthTestServer(t, ctx)
	if err := s.dataStore.SaveAgent(ctx, &store.AgentRecord{
		ID:     "agt_packs",
		UserID: owner.ID,
		Name:   "Packs Agent",
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}

	req := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/agt_packs/skillpacks", owner.ID)
	req.SetPathValue("id", "agt_packs")
	rr := httptest.NewRecorder()
	s.authMiddleware(s.handleGetAgentSkillPacks)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rr.Code, rr.Body.String())
	}
	var resp agentSkillPacksResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !resp.OK {
		t.Fatalf("ok = false: %s", resp.Error)
	}
	// selected carries only EXTRA packs; global is never listed there (it
	// always loads). With no selection, that's an empty list.
	if len(resp.Selected) != 0 {
		t.Fatalf("selected = %v, want [] (global is implicit)", resp.Selected)
	}
	// global still appears in `available`, first and flagged reserved, so
	// the UI can render it as a locked always-on row.
	if len(resp.Available) == 0 || resp.Available[0].ID != "global" || !resp.Available[0].Reserved {
		t.Fatalf("available = %+v, want reserved global first", resp.Available)
	}
}

func TestSetAgentSkillPacksPersistsSelection(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	ctx := context.Background()
	s, resolver, admin, owner := newAuthTestServer(t, ctx)
	if err := s.dataStore.SaveAgent(ctx, &store.AgentRecord{
		ID:     "agt_sel",
		UserID: owner.ID,
		Name:   "Selection Agent",
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	seedSkillPack(t, ctx, s, resolver, admin.ID, "research")

	seedSkillPack(t, ctx, s, resolver, admin.ID, "legal")

	// "global" is stripped (it always loads, never persisted); dupes are
	// collapsed; extra-pack order is preserved.
	body := bytes.NewBufferString(`{"packs":["research","global","legal","research"]}`)
	putReq := authBodyRequest(t, ctx, resolver, http.MethodPut, "/api/agents/agt_sel/skillpacks", owner.ID, body)
	putReq.SetPathValue("id", "agt_sel")
	putRR := httptest.NewRecorder()
	s.authMiddleware(s.handleSetAgentSkillPacks)(putRR, putReq)
	if putRR.Code != http.StatusOK {
		t.Fatalf("put status = %d body=%s", putRR.Code, putRR.Body.String())
	}
	var putResp struct {
		OK       bool     `json:"ok"`
		Selected []string `json:"selected"`
	}
	if err := json.Unmarshal(putRR.Body.Bytes(), &putResp); err != nil {
		t.Fatalf("decode put: %v", err)
	}
	// global stripped, de-duped, order preserved.
	if len(putResp.Selected) != 2 || putResp.Selected[0] != "research" || putResp.Selected[1] != "legal" {
		t.Fatalf("selected = %v, want [research legal]", putResp.Selected)
	}

	// GET reflects the persisted selection (extra packs only).
	getReq := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/agt_sel/skillpacks", owner.ID)
	getReq.SetPathValue("id", "agt_sel")
	getRR := httptest.NewRecorder()
	s.authMiddleware(s.handleGetAgentSkillPacks)(getRR, getReq)
	if getRR.Code != http.StatusOK {
		t.Fatalf("get status = %d body=%s", getRR.Code, getRR.Body.String())
	}
	var getResp agentSkillPacksResponse
	if err := json.Unmarshal(getRR.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("decode get: %v", err)
	}
	if len(getResp.Selected) != 2 || getResp.Selected[0] != "research" || getResp.Selected[1] != "legal" {
		t.Fatalf("persisted selected = %v, want [research legal]", getResp.Selected)
	}

	// The selection lands in the relation table, not the configs table.
	rel, err := s.dataStore.ListAgentSkillPacks(ctx, "agt_sel")
	if err != nil {
		t.Fatalf("ListAgentSkillPacks: %v", err)
	}
	if len(rel) != 2 || rel[0] != "research" || rel[1] != "legal" {
		t.Fatalf("relation table = %v, want [research legal]", rel)
	}
}

func TestSetAgentSkillPacksRejectsUnknownAndNonOwner(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	ctx := context.Background()
	s, resolver, _, owner := newAuthTestServer(t, ctx)
	other := createAuthTestUser(t, ctx, s.accounts, "pack-other", "user")
	if err := s.dataStore.SaveAgent(ctx, &store.AgentRecord{
		ID:     "agt_guard",
		UserID: owner.ID,
		Name:   "Guard Agent",
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}

	// Unknown pack id rejected.
	badReq := authBodyRequest(t, ctx, resolver, http.MethodPut, "/api/agents/agt_guard/skillpacks", owner.ID, bytes.NewBufferString(`{"packs":["does-not-exist"]}`))
	badReq.SetPathValue("id", "agt_guard")
	badRR := httptest.NewRecorder()
	s.authMiddleware(s.handleSetAgentSkillPacks)(badRR, badReq)
	if badRR.Code != http.StatusBadRequest {
		t.Fatalf("unknown pack status = %d body=%s, want 400", badRR.Code, badRR.Body.String())
	}

	// Non-owner forbidden.
	forbReq := authBodyRequest(t, ctx, resolver, http.MethodPut, "/api/agents/agt_guard/skillpacks", other.ID, bytes.NewBufferString(`{"packs":["global"]}`))
	forbReq.SetPathValue("id", "agt_guard")
	forbRR := httptest.NewRecorder()
	s.authMiddleware(s.handleSetAgentSkillPacks)(forbRR, forbReq)
	if forbRR.Code != http.StatusForbidden {
		t.Fatalf("non-owner status = %d body=%s, want 403", forbRR.Code, forbRR.Body.String())
	}
}

func TestSetAgentSkillPacksEmptyListMeansGlobalOnly(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	ctx := context.Background()
	s, resolver, admin, owner := newAuthTestServer(t, ctx)
	if err := s.dataStore.SaveAgent(ctx, &store.AgentRecord{
		ID:     "agt_empty",
		UserID: owner.ID,
		Name:   "Empty Agent",
	}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	seedSkillPack(t, ctx, s, resolver, admin.ID, "research")

	// Seed a selection, then clear it.
	set := func(body string) {
		req := authBodyRequest(t, ctx, resolver, http.MethodPut, "/api/agents/agt_empty/skillpacks", owner.ID, bytes.NewBufferString(body))
		req.SetPathValue("id", "agt_empty")
		rr := httptest.NewRecorder()
		s.authMiddleware(s.handleSetAgentSkillPacks)(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("put status = %d body=%s", rr.Code, rr.Body.String())
		}
	}
	set(`{"packs":["research"]}`)
	set(`{"packs":[]}`)

	// An empty selection clears every relation row — the agent falls back
	// to global only (global is never stored, it always loads).
	selected, err := s.agentSelectedExtraPacks(
		authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/agt_empty/skillpacks", owner.ID),
		"agt_empty",
	)
	if err != nil {
		t.Fatalf("agentSelectedExtraPacks: %v", err)
	}
	if len(selected) != 0 {
		t.Fatalf("selected = %v, want empty (global only)", selected)
	}
}

func TestListSkillPackAgentsReturnsOnlyReferencingAgents(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	ctx := context.Background()
	s, resolver, admin, owner := newAuthTestServer(t, ctx)
	seedSkillPack(t, ctx, s, resolver, admin.ID, "research")
	for _, a := range []struct{ id, name string }{
		{"agt_uses", "Uses Research"},
		{"agt_skips", "Skips Research"},
	} {
		if err := s.dataStore.SaveAgent(ctx, &store.AgentRecord{
			ID:     a.id,
			UserID: owner.ID,
			Name:   a.name,
		}); err != nil {
			t.Fatalf("SaveAgent %s: %v", a.id, err)
		}
	}

	// agt_uses selects research; agt_skips selects only global.
	setPacks := func(agentID, body string) {
		req := authBodyRequest(t, ctx, resolver, http.MethodPut, "/api/agents/"+agentID+"/skillpacks", owner.ID, bytes.NewBufferString(body))
		req.SetPathValue("id", agentID)
		rr := httptest.NewRecorder()
		s.authMiddleware(s.handleSetAgentSkillPacks)(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("set packs %s status=%d body=%s", agentID, rr.Code, rr.Body.String())
		}
	}
	setPacks("agt_uses", `{"packs":["global","research"]}`)
	setPacks("agt_skips", `{"packs":["global"]}`)

	req := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/skillpacks/research/agents", admin.ID)
	req.SetPathValue("id", "research")
	rr := httptest.NewRecorder()
	s.authMiddleware(s.handleListSkillPackAgents)(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK     bool `json:"ok"`
		Agents []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !resp.OK {
		t.Fatal("ok = false")
	}
	if len(resp.Agents) != 1 || resp.Agents[0].ID != "agt_uses" {
		t.Fatalf("agents = %+v, want only agt_uses", resp.Agents)
	}
}

func TestListSkillPackAgentsRequiresAdmin(t *testing.T) {
	t.Setenv("FASTCLAW_HOME", t.TempDir())
	ctx := context.Background()
	s, resolver, _, owner := newAuthTestServer(t, ctx)

	req := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/skillpacks/research/agents", owner.ID)
	req.SetPathValue("id", "research")
	rr := httptest.NewRecorder()
	s.authMiddleware(s.handleListSkillPackAgents)(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 for non-admin", rr.Code)
	}
}
