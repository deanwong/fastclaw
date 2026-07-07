package config

import "testing"

func TestLoadEnvReadsMaaSAPIType(t *testing.T) {
	t.Setenv("FASTCLAW_MAAS_API_TYPE", "openai-chat-root")

	cfg := LoadEnv()

	if got := cfg.LLM.MaaSAPIType; got != "openai-chat-root" {
		t.Fatalf("MaaSAPIType = %q, want openai-chat-root", got)
	}
}

func TestApplyProviderDefaultsLockedMaaSTransportUsesEnvAPIType(t *testing.T) {
	t.Setenv("FASTCLAW_MAAS_VENDOR_ID", DefaultMaaSVendorID)
	t.Setenv("FASTCLAW_MAAS_API_BASE", "http://litellm.example.com")
	t.Setenv("FASTCLAW_MAAS_API_TYPE", "openai-chat-root")

	pc := ApplyProviderDefaults(DefaultMaaSVendorID, ProviderConfig{
		VendorID:  VendorTalentsView,
		ProfileID: "talentsview_test",
		APIBase:   "https://old.example.com/v1",
		APIType:   "openai-chat",
		AuthType:  "api-key",
	})

	if got := pc.APIBase; got != "http://litellm.example.com" {
		t.Fatalf("APIBase = %q, want deployment base", got)
	}
	if got := pc.APIType; got != "openai-chat-root" {
		t.Fatalf("APIType = %q, want deployment type", got)
	}
	if got := pc.AuthType; got != "bearer-token" {
		t.Fatalf("AuthType = %q, want bearer-token", got)
	}
}
