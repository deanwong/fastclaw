package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestRegisterRoutesHonorsAgentsEndpointDisable(t *testing.T) {
	srv := NewServer(nil, nil, &config.GatewayCfg{})
	srv.gatewayCfg.HTTP.Endpoints.Agents.Enabled = false
	mux := http.NewServeMux()

	srv.RegisterRoutes(mux)

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/v1/agents", nil))
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /v1/agents status = %d, want 405 from OPTIONS-only route; body = %s", rr.Code, rr.Body.String())
	}
	if allow := rr.Header().Get("Allow"); strings.Contains(allow, http.MethodGet) {
		t.Fatalf("Allow = %q, disabled agents route must not allow GET", allow)
	}
}
