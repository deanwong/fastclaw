package provider

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestParseErrorEnvelope(t *testing.T) {
	cfg := &config.ErrorEnvelopeConfig{
		Enabled:   true,
		CodeField: "code",
		MsgField:  "msg",
		Handlers: map[int]string{
			809: "当前 API key 没有可用资源",
			400: "{{.error.message}}",
		},
	}

	tests := []struct {
		name    string
		body    string
		wantOK  bool
		wantMsg string
	}{
		{
			name:    "MaaS apiKey missing resource",
			body:    `{"code":809,"msg":"当前apiKey没有资源","data":null}`,
			wantOK:  true,
			wantMsg: "当前 API key 没有可用资源",
		},
		{
			name:    "MaaS nested model error",
			body:    `{"code":400,"msg":"{\"error\":{\"code\":\"InvalidParameter\",\"message\":\"Model do not support image input.\"}}","data":null}`,
			wantOK:  true,
			wantMsg: "Model do not support image input.",
		},
		{
			name:    "success code 200 is not an error",
			body:    `{"code":200,"msg":"ok","data":null}`,
			wantOK:  false,
			wantMsg: "",
		},
		{
			name:    "success code 0 is not an error",
			body:    `{"code":0,"msg":"ok","data":null}`,
			wantOK:  false,
			wantMsg: "",
		},
		{
			name:    "missing code field",
			body:    `{"msg":"something"}`,
			wantOK:  false,
			wantMsg: "",
		},
		{
			name:    "not JSON",
			body:    "this is not json",
			wantOK:  false,
			wantMsg: "",
		},
		{
			name:    "fallback to raw msg",
			body:    `{"code":500,"msg":"internal server error","data":null}`,
			wantOK:  true,
			wantMsg: "internal server error",
		},
		{
			name:    "code as string",
			body:    `{"code":"429","msg":"rate limited","data":null}`,
			wantOK:  true,
			wantMsg: "rate limited",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, ok := parseErrorEnvelope([]byte(tt.body), cfg)
			if ok != tt.wantOK {
				t.Fatalf("parseErrorEnvelope() ok = %v, want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			got := resolveErrorMessage(env, cfg)
			if got != tt.wantMsg {
				t.Fatalf("resolveErrorMessage() = %q, want %q", got, tt.wantMsg)
			}
		})
	}
}

func TestHandlePossibleErrorEnvelope(t *testing.T) {
	p := &OpenAIProvider{
		errorEnvelope: &config.ErrorEnvelopeConfig{
			Enabled:   true,
			CodeField: "code",
			MsgField:  "msg",
			Handlers: map[int]string{
				809: "当前 API key 没有可用资源",
			},
		},
	}

	t.Run("json error envelope returns APIError", func(t *testing.T) {
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"code":809,"msg":"当前apiKey没有资源","data":null}`)),
		}
		err := p.handlePossibleErrorEnvelope(resp)
		if err == nil {
			t.Fatal("expected error")
		}
		apiErr, ok := err.(*APIError)
		if !ok {
			t.Fatalf("expected *APIError, got %T", err)
		}
		if apiErr.StatusCode != 200 {
			t.Fatalf("status code = %d, want 200", apiErr.StatusCode)
		}
		if apiErr.Message != "当前 API key 没有可用资源" {
			t.Fatalf("message = %q, want %q", apiErr.Message, "当前 API key 没有可用资源")
		}
	})

	t.Run("text/event-stream returns nil", func(t *testing.T) {
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader("data: hello\n\n")),
		}
		if err := p.handlePossibleErrorEnvelope(resp); err != nil {
			t.Fatalf("expected nil, got %v", err)
		}
	})

	t.Run("disabled config returns nil", func(t *testing.T) {
		disabled := &OpenAIProvider{errorEnvelope: &config.ErrorEnvelopeConfig{Enabled: false}}
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"code":809,"msg":"err"}`)),
		}
		if err := disabled.handlePossibleErrorEnvelope(resp); err != nil {
			t.Fatalf("expected nil, got %v", err)
		}
	})
}

func TestErrorEnvelopeForTalentsView(t *testing.T) {
	env := config.ErrorEnvelopeForVendor(config.VendorTalentsView)
	if env == nil {
		t.Fatal("expected ErrorEnvelope to be set for TalentsView")
	}
	if !env.Enabled {
		t.Fatal("expected ErrorEnvelope.Enabled = true")
	}
	if env.Handlers[809] == "" {
		t.Fatal("expected handler for code 809")
	}
}

func TestErrorEnvelopeForOpenAI(t *testing.T) {
	env := config.ErrorEnvelopeForVendor(config.VendorOpenAI)
	if env != nil {
		t.Fatalf("expected no ErrorEnvelope for OpenAI, got %+v", env)
	}
}
