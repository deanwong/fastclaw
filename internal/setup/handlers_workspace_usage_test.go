package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestWorkspaceUsageAdminRoutes(t *testing.T) {
	ctx := context.Background()
	s, resolver, adminUser, regularUser := newAuthTestServer(t, ctx)
	db := s.dataStore.(*store.DBStore)
	now := time.Now().UTC()
	if err := db.UpsertWorkspaceFSSessionUsage(ctx, &store.WorkspaceFSSessionUsage{
		UserID:       regularUser.ID,
		AgentID:      "agt-usage",
		SessionID:    "s-usage",
		State:        store.WorkspaceFSUsageHot,
		HotSizeBytes: 123,
		FileCount:    2,
		ScannedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		t.Fatalf("seed usage: %v", err)
	}
	s.port = freeTCPPort(t)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- s.Run(runCtx) }()
	baseURL := "http://127.0.0.1:" + strconv.Itoa(s.port)
	waitForSetupServer(t, baseURL, errCh)

	regularCookie, err := resolver.IssueSession(ctx, regularUser.ID)
	if err != nil {
		t.Fatalf("IssueSession regular: %v", err)
	}
	regularResp := workspaceUsageRequest(t, http.MethodGet, baseURL+"/api/admin/workspace-usage", regularCookie, nil)
	regularResp.Body.Close()
	if regularResp.StatusCode != http.StatusForbidden {
		t.Fatalf("regular status = %d, want 403", regularResp.StatusCode)
	}

	adminCookie, err := resolver.IssueSession(ctx, adminUser.ID)
	if err != nil {
		t.Fatalf("IssueSession admin: %v", err)
	}
	adminResp := workspaceUsageRequest(t, http.MethodGet, baseURL+"/api/admin/workspace-usage", adminCookie, nil)
	defer adminResp.Body.Close()
	if adminResp.StatusCode != http.StatusOK {
		t.Fatalf("admin status = %d, want 200", adminResp.StatusCode)
	}
	var overview struct {
		Totals struct {
			HotSizeBytes int64 `json:"hotSizeBytes"`
			SessionCount int64 `json:"sessionCount"`
		} `json:"totals"`
		TopUsers []store.WorkspaceFSUsageRank `json:"topUsers"`
	}
	if err := json.NewDecoder(adminResp.Body).Decode(&overview); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if overview.Totals.HotSizeBytes != 123 || overview.Totals.SessionCount != 1 {
		t.Fatalf("overview totals = %+v", overview.Totals)
	}
	if len(overview.TopUsers) != 1 || overview.TopUsers[0].Key != regularUser.ID {
		t.Fatalf("topUsers = %+v", overview.TopUsers)
	}

	quotaResp := workspaceUsageRequest(t, http.MethodPut, baseURL+"/api/admin/workspace-usage/users/"+regularUser.ID+"/quota", adminCookie, []byte(`{"hardLimitBytes":200,"enforcementMode":"monitor"}`))
	defer quotaResp.Body.Close()
	if quotaResp.StatusCode != http.StatusOK {
		t.Fatalf("quota status = %d, want 200", quotaResp.StatusCode)
	}
	quota, err := db.GetWorkspaceFSUserQuota(ctx, regularUser.ID)
	if err != nil {
		t.Fatalf("GetWorkspaceFSUserQuota: %v", err)
	}
	if !quota.HasOverride || quota.HardLimitBytes != 200 || quota.EnforcementMode != store.WorkspaceFSQuotaModeMonitor || quota.UpdatedBy != adminUser.ID {
		t.Fatalf("quota = %+v", quota)
	}

	settingsResp := workspaceUsageRequest(t, http.MethodGet, baseURL+"/api/admin/workspace-usage/settings", adminCookie, nil)
	defer settingsResp.Body.Close()
	if settingsResp.StatusCode != http.StatusOK {
		t.Fatalf("settings status = %d, want 200", settingsResp.StatusCode)
	}
	var settings struct {
		HardLimitBytes  int64  `json:"hardLimitBytes"`
		EnforcementMode string `json:"enforcementMode"`
	}
	if err := json.NewDecoder(settingsResp.Body).Decode(&settings); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if settings.HardLimitBytes != 0 || settings.EnforcementMode != store.WorkspaceFSQuotaModeOff {
		t.Fatalf("settings = %+v, want zero global policy by default", settings)
	}

	enableResp := workspaceUsageRequest(t, http.MethodPut, baseURL+"/api/admin/workspace-usage/settings", adminCookie, []byte(`{"hardLimitBytes":300,"enforcementMode":"block"}`))
	defer enableResp.Body.Close()
	if enableResp.StatusCode != http.StatusOK {
		t.Fatalf("enable settings status = %d, want 200", enableResp.StatusCode)
	}

	quotaUsersResp := workspaceUsageRequest(t, http.MethodGet, baseURL+"/api/admin/workspace-usage/quota-users", adminCookie, nil)
	defer quotaUsersResp.Body.Close()
	if quotaUsersResp.StatusCode != http.StatusOK {
		t.Fatalf("quota users status = %d, want 200", quotaUsersResp.StatusCode)
	}
	var quotaUsers struct {
		Items []struct {
			UserID          string `json:"userId"`
			EnforcementMode string `json:"enforcementMode"`
		} `json:"items"`
		Settings struct {
			HardLimitBytes  int64  `json:"hardLimitBytes"`
			EnforcementMode string `json:"enforcementMode"`
		} `json:"settings"`
	}
	if err := json.NewDecoder(quotaUsersResp.Body).Decode(&quotaUsers); err != nil {
		t.Fatalf("decode quota users: %v", err)
	}
	if quotaUsers.Settings.HardLimitBytes != 300 || quotaUsers.Settings.EnforcementMode != store.WorkspaceFSQuotaModeBlock {
		t.Fatalf("quota users settings = %+v", quotaUsers.Settings)
	}
	found := false
	for _, item := range quotaUsers.Items {
		if item.UserID == regularUser.ID && item.EnforcementMode == store.WorkspaceFSQuotaModeMonitor {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("quota users = %+v", quotaUsers)
	}

	clearResp := workspaceUsageRequest(t, http.MethodPut, baseURL+"/api/admin/workspace-usage/users/"+regularUser.ID+"/quota", adminCookie, []byte(`{"hardLimitBytes":0,"enforcementMode":"off","hasOverride":false}`))
	defer clearResp.Body.Close()
	if clearResp.StatusCode != http.StatusOK {
		t.Fatalf("clear quota status = %d, want 200", clearResp.StatusCode)
	}
	quota, err = db.GetWorkspaceFSUserQuota(ctx, regularUser.ID)
	if err != nil {
		t.Fatalf("GetWorkspaceFSUserQuota after clear: %v", err)
	}
	if quota.HasOverride || quota.HardLimitBytes != 0 || quota.EnforcementMode != store.WorkspaceFSQuotaModeOff {
		t.Fatalf("quota after clear = %+v", quota)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop")
	}
}

func workspaceUsageRequest(t *testing.T, method, url string, cookie *http.Cookie, body []byte) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := setupRouteTestHTTPClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	return resp
}

func TestWorkspaceUsageAdminArchivesSession(t *testing.T) {
	ctx := context.Background()
	s, resolver, adminUser, regularUser := newWorkspaceArchiveTestServer(t, ctx)
	const agentID = "agt-archive"
	const sessionKey = "session/raw"
	seedWorkspaceArchiveSession(t, ctx, s, regularUser.ID, agentID, sessionKey)

	s.port = freeTCPPort(t)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- s.Run(runCtx) }()
	baseURL := "http://127.0.0.1:" + strconv.Itoa(s.port)
	waitForSetupServer(t, baseURL, errCh)

	adminCookie, err := resolver.IssueSession(ctx, adminUser.ID)
	if err != nil {
		t.Fatalf("IssueSession admin: %v", err)
	}
	resp := workspaceUsageRequest(t, http.MethodPost,
		baseURL+"/api/admin/workspace-usage/users/"+regularUser.ID+"/sessions/archive",
		adminCookie,
		[]byte(`{"agentId":"`+agentID+`","sessionKey":"`+sessionKey+`"}`),
	)
	assertWorkspaceArchiveResponse(t, resp)
	assertWorkspaceArchiveCleaned(t, ctx, s, regularUser.ID, agentID, sessionKey)

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop")
	}
}

func TestWorkspaceUsageUserArchivesOwnSession(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, regularUser := newWorkspaceArchiveTestServer(t, ctx)
	const agentID = "agt-archive-user"
	const sessionKey = "session/user/raw"
	seedWorkspaceArchiveSession(t, ctx, s, regularUser.ID, agentID, sessionKey)

	s.port = freeTCPPort(t)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- s.Run(runCtx) }()
	baseURL := "http://127.0.0.1:" + strconv.Itoa(s.port)
	waitForSetupServer(t, baseURL, errCh)

	userCookie, err := resolver.IssueSession(ctx, regularUser.ID)
	if err != nil {
		t.Fatalf("IssueSession regular: %v", err)
	}
	resp := workspaceUsageRequest(t, http.MethodPost,
		baseURL+"/api/me/workspace-usage/sessions/archive",
		userCookie,
		[]byte(`{"agentId":"`+agentID+`","sessionKey":"`+sessionKey+`"}`),
	)
	assertWorkspaceArchiveResponse(t, resp)
	assertWorkspaceArchiveCleaned(t, ctx, s, regularUser.ID, agentID, sessionKey)

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop")
	}
}

func TestWorkspaceUsageUserCannotArchiveAnotherUsersSession(t *testing.T) {
	ctx := context.Background()
	s, resolver, adminUser, regularUser := newWorkspaceArchiveTestServer(t, ctx)
	const agentID = "agt-archive-denied"
	const sessionKey = "session/owned-by-admin"
	seedWorkspaceArchiveSession(t, ctx, s, adminUser.ID, agentID, sessionKey)

	s.port = freeTCPPort(t)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- s.Run(runCtx) }()
	baseURL := "http://127.0.0.1:" + strconv.Itoa(s.port)
	waitForSetupServer(t, baseURL, errCh)

	userCookie, err := resolver.IssueSession(ctx, regularUser.ID)
	if err != nil {
		t.Fatalf("IssueSession regular: %v", err)
	}
	resp := workspaceUsageRequest(t, http.MethodPost,
		baseURL+"/api/me/workspace-usage/sessions/archive",
		userCookie,
		[]byte(`{"agentId":"`+agentID+`","sessionKey":"`+sessionKey+`"}`),
	)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("archive other user status = %d, want 404", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop")
	}
}

func newWorkspaceArchiveTestServer(t *testing.T, ctx context.Context) (*Server, *auth.Resolver, *users.Account, *users.Account) {
	t.Helper()
	s, resolver, adminUser, regularUser := newAuthTestServer(t, ctx)
	db := s.dataStore.(*store.DBStore)
	root := t.TempDir()
	direct, err := workspace.NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	rt := &workspace.WorkspaceRuntime{Store: direct, Backend: direct}
	if err := rt.ConfigureSessionArchive(
		config.SessionArchiveCfg{Enabled: true, IdleDays: 7},
		"directfs/workspaces",
		db,
		workspace.NewLocalBlobStore(filepath.Join(root, "archives")),
		"bucket",
	); err != nil {
		t.Fatalf("ConfigureSessionArchive: %v", err)
	}
	s.SetWorkspace(rt)
	return s, resolver, adminUser, regularUser
}

func seedWorkspaceArchiveSession(t *testing.T, ctx context.Context, s *Server, userID, agentID, sessionKey string) {
	t.Helper()
	db := s.dataStore.(*store.DBStore)
	direct, ok := s.workspace.Store.(*workspace.DirectFSStore)
	if !ok {
		t.Fatalf("workspace store = %T, want *workspace.DirectFSStore", s.workspace.Store)
	}
	if err := db.SaveSession(ctx, userID, agentID, sessionKey, &store.SessionRecord{
		UpdatedAt: time.Now().Add(-8 * 24 * time.Hour),
		Messages:  []store.SessionMessage{{Role: "user", Content: "hi", Timestamp: time.Now()}},
	}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if err := direct.Put(ctx, agentID, "", sessionKey, "notes/a.txt", strings.NewReader("payload"), 7, "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	now := time.Now().UTC()
	if err := db.UpsertWorkspaceFSSessionUsage(ctx, &store.WorkspaceFSSessionUsage{
		UserID:       userID,
		AgentID:      agentID,
		SessionID:    sessionKey,
		State:        store.WorkspaceFSUsageHot,
		HotSizeBytes: 7,
		FileCount:    1,
		ScannedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		t.Fatalf("seed usage: %v", err)
	}
}

func assertWorkspaceArchiveResponse(t *testing.T, resp *http.Response) {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("archive status = %d, want 200", resp.StatusCode)
	}
	var body struct {
		Archived bool                        `json:"archived"`
		Archive  *store.SessionArchiveRecord `json:"archive"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode archive response: %v", err)
	}
	if !body.Archived || body.Archive == nil || body.Archive.ArchiveStatus != store.SessionArchiveStatusArchived {
		t.Fatalf("archive response = %+v", body)
	}
}

func assertWorkspaceArchiveCleaned(t *testing.T, ctx context.Context, s *Server, userID, agentID, sessionKey string) {
	t.Helper()
	db := s.dataStore.(*store.DBStore)
	direct, ok := s.workspace.Store.(*workspace.DirectFSStore)
	if !ok {
		t.Fatalf("workspace store = %T, want *workspace.DirectFSStore", s.workspace.Store)
	}
	if _, err := direct.Get(ctx, agentID, "", sessionKey, "notes/a.txt"); err == nil {
		t.Fatal("DirectFS file still exists after manual archive")
	}
	sessions, err := db.ListWorkspaceFSSessionUsage(ctx, store.WorkspaceFSSessionUsageQuery{UserID: userID})
	if err != nil {
		t.Fatalf("ListWorkspaceFSSessionUsage: %v", err)
	}
	if len(sessions) != 1 || sessions[0].State != store.WorkspaceFSUsageNotPresent || sessions[0].HotSizeBytes != 0 {
		t.Fatalf("usage after archive = %+v", sessions)
	}
}
