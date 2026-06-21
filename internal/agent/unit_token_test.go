package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestUnitTokenClientToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/unittoken/api/permission-sets/153/token" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-123abc" {
			t.Fatalf("Authorization = %q", got)
		}
		if got := r.Header.Get("X-External-User-Id"); got != "025287" {
			t.Fatalf("X-External-User-Id = %q", got)
		}
		_, _ = w.Write([]byte(`{"code":0,"message":"success","data":{"token":"jwt-token"}}`))
	}))
	defer srv.Close()

	client, err := newUnitTokenClient(config.UnitTokenCfg{
		Enabled:         true,
		Endpoint:        srv.URL + "/unittoken",
		PermissionSetID: "153",
		ScenarioKey:     "sk-123abc",
	})
	if err != nil {
		t.Fatalf("newUnitTokenClient: %v", err)
	}
	if got := client.EnvKey(); got != defaultUnitTokenEnvKey {
		t.Fatalf("EnvKey = %q", got)
	}
	token, err := client.Token(context.Background(), "025287")
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if token != "jwt-token" {
		t.Fatalf("token = %q", token)
	}
}

func TestUnitTokenClientRequiresDataToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"message":"success","data":{}}`))
	}))
	defer srv.Close()

	client, err := newUnitTokenClient(config.UnitTokenCfg{
		Enabled:         true,
		Endpoint:        srv.URL,
		PermissionSetID: "153",
		ScenarioKey:     "sk-123abc",
	})
	if err != nil {
		t.Fatalf("newUnitTokenClient: %v", err)
	}
	if _, err := client.Token(context.Background(), "025287"); err == nil {
		t.Fatalf("expected missing data.token error")
	}
}
