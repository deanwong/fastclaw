package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

func TestAgentCronHandlersScopeJobsToChatter(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, owner := newAuthTestServer(t, ctx)
	chatter := createAuthTestUser(t, ctx, s.accounts, "cron-chatter", "user")

	agent := &store.AgentRecord{
		ID:         "agt_cron_scope",
		UserID:     owner.ID,
		Name:       "Cron Scope",
		Visibility: store.AgentVisibilityPublic,
	}
	if err := s.dataStore.SaveAgent(ctx, agent); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	now := time.Now().UTC()
	next := now.Add(time.Hour)
	for _, job := range []*store.CronJobRecord{
		{
			ID:        "cron-owner",
			UserID:    owner.ID,
			AgentID:   agent.ID,
			Name:      "owner task",
			Type:      "interval",
			Schedule:  "1h",
			Message:   "owner",
			Channel:   "web",
			ChatID:    "owner-chat",
			Timezone:  "UTC",
			Enabled:   true,
			NextRun:   &next,
			CreatedAt: now,
		},
		{
			ID:        "cron-chatter",
			UserID:    chatter.ID,
			AgentID:   agent.ID,
			Name:      "chatter task",
			Type:      "interval",
			Schedule:  "30m",
			Message:   "chatter",
			Channel:   "web",
			ChatID:    "chatter-chat",
			Timezone:  "UTC",
			Enabled:   true,
			NextRun:   &next,
			CreatedAt: now,
		},
	} {
		if err := s.dataStore.SaveCronJob(ctx, job); err != nil {
			t.Fatalf("SaveCronJob(%s): %v", job.ID, err)
		}
	}

	listHandler := s.authMiddleware(s.handleListAgentCronJobs)
	deleteHandler := s.authMiddleware(s.handleDeleteAgentCronJob)
	toggleHandler := s.authMiddleware(s.handleToggleAgentCronJob)
	createHandler := s.authMiddleware(s.handleCreateAgentCronJob)

	t.Run("chatter sees only own jobs", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/"+agent.ID+"/cron", chatter.ID)
		req.SetPathValue("id", agent.ID)
		listHandler(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
		}
		body := rr.Body.String()
		if !strings.Contains(body, "chatter task") || strings.Contains(body, "owner task") {
			t.Fatalf("chatter list body = %s, want only chatter task", body)
		}
	})

	t.Run("owner sees all jobs", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := authTestRequest(t, ctx, resolver, http.MethodGet, "/api/agents/"+agent.ID+"/cron", owner.ID)
		req.SetPathValue("id", agent.ID)
		listHandler(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
		}
		body := rr.Body.String()
		if !strings.Contains(body, "chatter task") || !strings.Contains(body, "owner task") {
			t.Fatalf("owner list body = %s, want both tasks", body)
		}
	})

	t.Run("chatter cannot mutate another user's job", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			method  string
			handler http.HandlerFunc
			body    string
		}{
			{name: "delete", method: http.MethodDelete, handler: deleteHandler},
			{name: "toggle", method: http.MethodPut, handler: toggleHandler, body: `{"enabled":false}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rr := httptest.NewRecorder()
				req := cronAuthRequest(t, ctx, resolver, tc.method, "/api/agents/"+agent.ID+"/cron/cron-owner", chatter.ID, tc.body)
				req.SetPathValue("id", agent.ID)
				req.SetPathValue("jobId", "cron-owner")
				tc.handler(rr, req)
				if rr.Code != http.StatusForbidden {
					t.Fatalf("status = %d, body = %s, want 403", rr.Code, rr.Body.String())
				}
			})
		}
	})

	t.Run("chatter-created job is owned by chatter", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := cronAuthRequest(t, ctx, resolver, http.MethodPost, "/api/agents/"+agent.ID+"/cron", chatter.ID, `{
			"name":"created by chatter",
			"type":"interval",
			"schedule":"15m",
			"channel":"web",
			"message":"from ui",
			"timezone":"UTC"
		}`)
		req.SetPathValue("id", agent.ID)
		createHandler(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
		}
		var resp struct {
			Job store.CronJobRecord `json:"job"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode create response: %v", err)
		}
		if resp.Job.UserID != chatter.ID {
			t.Fatalf("created job userID = %q, want %q", resp.Job.UserID, chatter.ID)
		}
	})

	t.Run("api key end-user is scoped as chatter", func(t *testing.T) {
		if s.apikeys == nil {
			t.Fatal("apikeys not configured")
		}
		_, token, err := s.apikeys.Create(ctx, owner.ID, "cron-agent-key", users.APIKeyTypeAgent, []string{agent.ID})
		if err != nil {
			t.Fatalf("Create apikey: %v", err)
		}

		rr := httptest.NewRecorder()
		createReq := httptest.NewRequest(http.MethodPost, "/api/agents/"+agent.ID+"/cron", bytes.NewBufferString(`{
			"name":"app user task",
			"type":"interval",
			"schedule":"20m",
			"channel":"api",
			"message":"from app user",
			"timezone":"UTC"
		}`))
		createReq.Header.Set("Authorization", "Bearer "+token)
		createReq.Header.Set(auth.EndUserHeader, "external-cron-user")
		createReq.SetPathValue("id", agent.ID)
		createHandler(rr, createReq)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
		}
		var createResp struct {
			Job store.CronJobRecord `json:"job"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &createResp); err != nil {
			t.Fatalf("decode create response: %v", err)
		}
		if createResp.Job.UserID == "" || createResp.Job.UserID == owner.ID {
			t.Fatalf("app-user job userID = %q, want non-owner app user", createResp.Job.UserID)
		}

		listRR := httptest.NewRecorder()
		listReq := httptest.NewRequest(http.MethodGet, "/api/agents/"+agent.ID+"/cron", nil)
		listReq.Header.Set("Authorization", "Bearer "+token)
		listReq.Header.Set(auth.EndUserHeader, "external-cron-user")
		listReq.SetPathValue("id", agent.ID)
		listHandler(listRR, listReq)
		if listRR.Code != http.StatusOK {
			t.Fatalf("list status = %d, body = %s", listRR.Code, listRR.Body.String())
		}
		body := listRR.Body.String()
		if strings.Contains(body, "owner task") || !strings.Contains(body, "app user task") {
			t.Fatalf("app-user list body = %s, want only app-user task", body)
		}
	})
}

func TestCreateAgentCronJobValidatesAndUsesTimezone(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, owner := newAuthTestServer(t, ctx)
	agent := &store.AgentRecord{
		ID:         "agt_cron_tz",
		UserID:     owner.ID,
		Name:       "Cron TZ",
		Visibility: store.AgentVisibilityPrivate,
	}
	if err := s.dataStore.SaveAgent(ctx, agent); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	createHandler := s.authMiddleware(s.handleCreateAgentCronJob)

	t.Run("invalid timezone rejected", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := cronAuthRequest(t, ctx, resolver, http.MethodPost, "/api/agents/"+agent.ID+"/cron", owner.ID, `{
			"name":"bad tz",
			"type":"interval",
			"schedule":"15m",
			"channel":"web",
			"message":"from ui",
			"timezone":"Not/AZone"
		}`)
		req.SetPathValue("id", agent.ID)
		createHandler(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, body = %s, want 400", rr.Code, rr.Body.String())
		}
	})

	t.Run("once without offset uses supplied timezone", func(t *testing.T) {
		rr := httptest.NewRecorder()
		req := cronAuthRequest(t, ctx, resolver, http.MethodPost, "/api/agents/"+agent.ID+"/cron", owner.ID, `{
			"name":"shanghai once",
			"type":"once",
			"schedule":"2099-06-26T09:30",
			"channel":"web",
			"message":"from ui",
			"timezone":"Asia/Shanghai"
		}`)
		req.SetPathValue("id", agent.ID)
		createHandler(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
		}
		var resp struct {
			Job store.CronJobRecord `json:"job"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		sh, err := time.LoadLocation("Asia/Shanghai")
		if err != nil {
			t.Fatalf("load Asia/Shanghai: %v", err)
		}
		want := time.Date(2099, 6, 26, 9, 30, 0, 0, sh)
		if resp.Job.NextRun == nil || !resp.Job.NextRun.Equal(want) {
			t.Fatalf("nextRun = %v, want %v", resp.Job.NextRun, want)
		}
		if resp.Job.Timezone != "Asia/Shanghai" {
			t.Fatalf("timezone = %q, want Asia/Shanghai", resp.Job.Timezone)
		}
	})
}

func cronAuthRequest(t *testing.T, ctx context.Context, resolver interface {
	IssueSession(context.Context, string) (*http.Cookie, error)
}, method, path, userID, body string) *http.Request {
	t.Helper()

	cookie, err := resolver.IssueSession(ctx, userID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.AddCookie(cookie)
	return req
}
