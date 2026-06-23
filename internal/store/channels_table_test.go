package store

import (
	"context"
	"errors"
	"testing"
)

func TestChannelTableRoundTrip(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()

	ctx := context.Background()
	rec := &ChannelRecord{
		UserID:         "u_owner",
		AgentID:        "agt_demo",
		Type:           "feishu",
		AccountID:      "cli_demo",
		Enabled:        true,
		BotToken:       "app-secret",
		AppToken:       "app-token",
		BaseURL:        "https://example.test",
		PlatformUserID: "verify-token",
		EncryptKey:     "encrypt-key",
		UseLongConn:    true,
		SharedIdentity: true,
		Data: map[string]interface{}{
			"custom": "value",
		},
	}
	if err := db.SaveChannel(ctx, rec); err != nil {
		t.Fatalf("SaveChannel: %v", err)
	}
	if rec.ID == "" {
		t.Fatal("SaveChannel should assign id")
	}

	got, err := db.LookupChannel(ctx, "feishu", "cli_demo")
	if err != nil {
		t.Fatalf("LookupChannel: %v", err)
	}
	if got == nil {
		t.Fatal("LookupChannel returned nil")
	}
	if got.UserID != rec.UserID || got.AgentID != rec.AgentID {
		t.Fatalf("owner mismatch: got (%s,%s)", got.UserID, got.AgentID)
	}
	if !got.UseLongConn || !got.SharedIdentity || got.PlatformUserID != rec.PlatformUserID {
		t.Fatalf("field mismatch: %+v", got)
	}

	listed, err := db.ListChannels(ctx, rec.UserID, rec.AgentID)
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != rec.ID {
		t.Fatalf("ListChannels returned %+v", listed)
	}

	byUser, err := db.ListChannelsByUser(ctx, rec.UserID)
	if err != nil {
		t.Fatalf("ListChannelsByUser: %v", err)
	}
	if len(byUser) != 1 || byUser[0].AccountID != rec.AccountID {
		t.Fatalf("ListChannelsByUser returned %+v", byUser)
	}

	all, err := db.ListAllChannels(ctx)
	if err != nil {
		t.Fatalf("ListAllChannels: %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("ListAllChannels count=%d want 1", len(all))
	}

	legacy, err := db.LookupChannelByCredential(ctx, "feishu", "cli_demo")
	if err != nil {
		t.Fatalf("LookupChannelByCredential: %v", err)
	}
	if legacy == nil || legacy.Name != "feishu" || legacy.CredentialKey != "cli_demo" {
		t.Fatalf("legacy lookup returned %+v", legacy)
	}
}

func TestChannelTableUpsertAndDelete(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()

	ctx := context.Background()
	first := &ChannelRecord{
		UserID:    "u_one",
		AgentID:   "agt_demo",
		Type:      "telegram",
		AccountID: "demo_bot",
		Enabled:   true,
		BotToken:  "token-1",
	}
	if err := db.SaveChannel(ctx, first); err != nil {
		t.Fatalf("SaveChannel first: %v", err)
	}

	second := &ChannelRecord{
		UserID:    "u_two",
		AgentID:   "agt_other",
		Type:      "telegram",
		AccountID: "demo_bot",
		Enabled:   false,
		BotToken:  "token-2",
	}
	if err := db.SaveChannel(ctx, second); err != nil {
		t.Fatalf("SaveChannel second: %v", err)
	}

	all, err := db.ListAllChannels(ctx)
	if err != nil {
		t.Fatalf("ListAllChannels: %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("expected one upserted row, got %d", len(all))
	}
	got := all[0]
	if got.UserID != "u_two" || got.AgentID != "agt_other" || got.BotToken != "token-2" || got.Enabled {
		t.Fatalf("upsert mismatch: %+v", got)
	}

	if err := db.DeleteChannel(ctx, got.ID); err != nil {
		t.Fatalf("DeleteChannel: %v", err)
	}
	if _, err := db.GetChannel(ctx, got.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetChannel after delete error=%v, want ErrNotFound", err)
	}
}
