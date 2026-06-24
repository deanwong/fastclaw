package sandboxtokens

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestHTSkillClientToken(t *testing.T) {
	t.Setenv("TALENTS_HUB_SERVER", "http://placeholder")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/ai_skillhub_service/api/v1/auth/token" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("clientId"); got != "CLI" {
			t.Fatalf("clientId = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Fatalf("Content-Type = %q", got)
		}
		if got := r.Header.Get("X-user-id"); got != "025287" {
			t.Fatalf("X-user-id = %q", got)
		}
		_, _ = w.Write([]byte(`{"code":"200","message":"Token 签发成功","data":{"accessToken":"jwt-token"},"success":true}`))
	}))
	defer srv.Close()
	t.Setenv("TALENTS_HUB_SERVER", srv.URL)

	client, err := NewHTSkillClient(config.HTSkillTokenCfg{Enabled: true, ClientID: "CLI"})
	if err != nil {
		t.Fatalf("NewHTSkillClient: %v", err)
	}
	if got := client.EnvKey(); got != DefaultHTSkillEnvKey {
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

func TestHTSkillClientRequiresAccessToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":"200","message":"Token 签发成功","data":{},"success":true}`))
	}))
	defer srv.Close()
	t.Setenv("TALENTS_HUB_SERVER", srv.URL)

	client, err := NewHTSkillClient(config.HTSkillTokenCfg{Enabled: true, ClientID: "CLI"})
	if err != nil {
		t.Fatalf("NewHTSkillClient: %v", err)
	}
	if _, err := client.Token(context.Background(), "025287"); err == nil {
		t.Fatalf("expected missing data.accessToken error")
	}
}

func TestHTSkillClientSkipsWhenServerMissing(t *testing.T) {
	t.Setenv("TALENTS_HUB_SERVER", "")

	client, err := NewHTSkillClient(config.HTSkillTokenCfg{Enabled: true, ClientID: "CLI"})
	if err != nil {
		t.Fatalf("NewHTSkillClient: %v", err)
	}
	token, err := client.Token(context.Background(), "025287")
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if token != "" {
		t.Fatalf("token = %q, want empty", token)
	}
}

func TestHTSkillClientDisabledWhenNotEnabled(t *testing.T) {
	client, err := NewHTSkillClient(config.HTSkillTokenCfg{ClientID: "CLI"})
	if err != nil {
		t.Fatalf("NewHTSkillClient: %v", err)
	}
	if client != nil {
		t.Fatal("expected nil client when htskill token is not enabled")
	}
}

func TestHTSkillClientRequiresClientIDWhenEnabled(t *testing.T) {
	client, err := NewHTSkillClient(config.HTSkillTokenCfg{Enabled: true})
	if err == nil {
		t.Fatal("expected missing clientId error")
	}
	if client != nil {
		t.Fatal("expected nil client when clientId is missing")
	}
}
