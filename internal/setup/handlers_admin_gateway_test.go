package setup

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/users"
)

func TestGatewayManagedUserCannotSelfManageLocalAccount(t *testing.T) {
	ctx := context.Background()
	s, resolver, _, _ := newAuthTestServer(t, ctx)
	acct, err := s.accounts.Create(ctx, users.CreateInput{
		Username:   "gateway-user",
		Email:      "gateway@example.test",
		Role:       users.RoleUser,
		AuthSource: users.AuthSourceCorpGateway,
	})
	if err != nil {
		t.Fatalf("Create gateway user: %v", err)
	}

	updateReq := authTestJSONRequest(t, ctx, resolver, http.MethodPut, "/api/me", acct.ID, `{"displayName":"New Name","avatarUrl":""}`)
	updateRR := httptest.NewRecorder()
	s.authMiddleware(s.handleUpdateMe)(updateRR, updateReq)
	if updateRR.Code != http.StatusForbidden {
		t.Fatalf("update status = %d, want %d", updateRR.Code, http.StatusForbidden)
	}

	passwordReq := authTestJSONRequest(t, ctx, resolver, http.MethodPost, "/api/me/password", acct.ID, `{"oldPassword":"unused-password","newPassword":"next-password"}`)
	passwordRR := httptest.NewRecorder()
	s.authMiddleware(s.handleChangeMyPassword)(passwordRR, passwordReq)
	if passwordRR.Code != http.StatusForbidden {
		t.Fatalf("password status = %d, want %d", passwordRR.Code, http.StatusForbidden)
	}
}

func authTestJSONRequest(t *testing.T, ctx context.Context, resolver interface {
	IssueSession(context.Context, string) (*http.Cookie, error)
}, method, path, userID, body string) *http.Request {
	t.Helper()
	cookie, err := resolver.IssueSession(ctx, userID)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	return req
}
