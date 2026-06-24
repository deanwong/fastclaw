package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestCronToolScopesJobsToChatter(t *testing.T) {
	ctx := context.Background()
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("NewDBStore: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := db.SaveAgent(ctx, &store.AgentRecord{ID: "agt-cron", UserID: "owner", Name: "Cron Agent"}); err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}

	r := NewRegistry(t.TempDir(), t.TempDir())
	r.SetOwnerUserID("owner")
	RegisterCronTools(r, db, "owner", "agt-cron")

	chatterCtx := WithTurnState(ctx, &TurnState{
		ChatterUserID:  "chatter",
		MessageChannel: "web",
		MessageChatID:  "chat-chatter",
		CallerIsAdmin:  false,
		GoalSessionKey: "session-chatter",
		failures:       &turnFailureState{},
	})
	ownerCtx := WithTurnState(ctx, &TurnState{
		ChatterUserID:  "owner",
		MessageChannel: "web",
		MessageChatID:  "chat-owner",
		CallerIsAdmin:  true,
		GoalSessionKey: "session-owner",
		failures:       &turnFailureState{},
	})

	if _, err := callToolWithContext(t, r, chatterCtx, "create_cron_job", `{"name":"chatter task","type":"interval","schedule":"30m","message":"ping chatter"}`); err != nil {
		t.Fatalf("create chatter cron: %v", err)
	}
	if _, err := callToolWithContext(t, r, ownerCtx, "create_cron_job", `{"name":"owner task","type":"interval","schedule":"45m","message":"ping owner"}`); err != nil {
		t.Fatalf("create owner cron: %v", err)
	}

	chatterList, err := callToolWithContext(t, r, chatterCtx, "list_cron_jobs", `{}`)
	if err != nil {
		t.Fatalf("list chatter cron: %v", err)
	}
	if strings.Contains(chatterList, "owner task") || !strings.Contains(chatterList, "chatter task") {
		t.Fatalf("chatter list = %s, want only chatter task", chatterList)
	}

	ownerList, err := callToolWithContext(t, r, ownerCtx, "list_cron_jobs", `{}`)
	if err != nil {
		t.Fatalf("list owner cron: %v", err)
	}
	if !strings.Contains(ownerList, "owner task") || !strings.Contains(ownerList, "chatter task") {
		t.Fatalf("owner/admin list = %s, want both tasks", ownerList)
	}

	var jobs []store.CronJobRecord
	if err := json.Unmarshal([]byte(ownerList), &jobs); err != nil {
		t.Fatalf("decode owner list: %v\n%s", err, ownerList)
	}
	var ownerJobID string
	for _, job := range jobs {
		if job.Name == "owner task" {
			ownerJobID = job.ID
			break
		}
	}
	if ownerJobID == "" {
		t.Fatal("owner task id not found")
	}
	if _, err := callToolWithContext(t, r, chatterCtx, "delete_cron_job", `{"id":"`+ownerJobID+`"}`); err == nil {
		t.Fatal("non-admin chatter deleted owner cron job")
	}
}
