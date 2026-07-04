package setup

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestProjectAPIWorkspaceMode(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, owner := newAuthTestServer(t, ctx)

	agent := &store.AgentRecord{
		ID:         "agt_proj_mode",
		UserID:     owner.ID,
		Name:       "Proj Mode",
		Visibility: store.AgentVisibilityPublic,
	}
	if err := s.dataStore.SaveAgent(ctx, agent); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}

	createHandler := s.authMiddleware(s.handleCreateProject)
	updateHandler := s.authMiddleware(s.handleUpdateProject)

	create := func(t *testing.T, body string) (int, map[string]any) {
		t.Helper()
		rr := httptest.NewRecorder()
		req := authTestRequest(t, ctx, resolver, http.MethodPost, "/api/agents/"+agent.ID+"/projects", owner.ID)
		req.SetPathValue("id", agent.ID)
		req.Body = io.NopCloser(strings.NewReader(body))
		createHandler(rr, req)
		var out map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return rr.Code, out
	}

	t.Run("create with shared mode persists", func(t *testing.T) {
		code, out := create(t, `{"name":"Shared P","workspaceMode":"shared"}`)
		if code != http.StatusOK {
			t.Fatalf("status = %d, body=%v", code, out)
		}
		if out["workspaceMode"] != "shared" {
			t.Errorf("workspaceMode = %v, want shared", out["workspaceMode"])
		}
	})

	t.Run("create without mode defaults to isolated_sessions", func(t *testing.T) {
		code, out := create(t, `{"name":"Default P"}`)
		if code != http.StatusOK {
			t.Fatalf("status = %d, body=%v", code, out)
		}
		if out["workspaceMode"] != "isolated_sessions" {
			t.Errorf("workspaceMode = %v, want isolated_sessions", out["workspaceMode"])
		}
	})

	t.Run("create with invalid mode is rejected", func(t *testing.T) {
		code, _ := create(t, `{"name":"Bad P","workspaceMode":"nope"}`)
		if code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", code)
		}
	})

	t.Run("PATCH cannot change mode", func(t *testing.T) {
		_, created := create(t, `{"name":"Immutable P","workspaceMode":"isolated_sessions"}`)
		pid, _ := created["id"].(string)
		if pid == "" {
			t.Fatalf("no project id in create response: %v", created)
		}

		rr := httptest.NewRecorder()
		req := authTestRequest(t, ctx, resolver, http.MethodPatch, "/api/agents/"+agent.ID+"/projects/"+pid, owner.ID)
		req.SetPathValue("id", agent.ID)
		req.SetPathValue("pid", pid)
		req.Body = io.NopCloser(strings.NewReader(`{"workspaceMode":"shared"}`))
		updateHandler(rr, req)
		if rr.Code != http.StatusConflict {
			t.Fatalf("mode change status = %d, want 409; body=%s", rr.Code, rr.Body.String())
		}

		// A no-op PATCH echoing the same mode is allowed, and a
		// name-only edit must leave the mode untouched.
		rr = httptest.NewRecorder()
		req = authTestRequest(t, ctx, resolver, http.MethodPatch, "/api/agents/"+agent.ID+"/projects/"+pid, owner.ID)
		req.SetPathValue("id", agent.ID)
		req.SetPathValue("pid", pid)
		req.Body = io.NopCloser(strings.NewReader(`{"name":"Renamed","workspaceMode":"isolated_sessions"}`))
		updateHandler(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("no-op mode PATCH status = %d, want 200; body=%s", rr.Code, rr.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		if out["workspaceMode"] != "isolated_sessions" || out["name"] != "Renamed" {
			t.Errorf("unexpected patched project: %v", out)
		}
	})
}

