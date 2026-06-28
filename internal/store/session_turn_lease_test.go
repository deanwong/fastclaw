package store

import (
	"context"
	"testing"
	"time"
)

func TestSessionTurnLeaseRenewAndStopPolling(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()
	ctx := context.Background()

	held, err := db.AcquireSessionTurnLease(ctx, "u", "a", "s", "turn-1", "holder-1", time.Second)
	if err != nil {
		t.Fatalf("AcquireSessionTurnLease: %v", err)
	}
	if !held {
		t.Fatal("AcquireSessionTurnLease held=false")
	}
	rec, err := db.RenewSessionTurnLease(ctx, "u", "a", "s", "turn-1", "holder-1", time.Minute)
	if err != nil {
		t.Fatalf("RenewSessionTurnLease: %v", err)
	}
	if rec.TurnID != "turn-1" || rec.HolderID != "holder-1" || rec.StopRequested {
		t.Fatalf("renewed lease mismatch: %#v", rec)
	}
	if !rec.ExpiresAt.After(time.Now().UTC().Add(30 * time.Second)) {
		t.Fatalf("renew did not extend expiry enough: %s", rec.ExpiresAt)
	}

	if _, err := db.RequestSessionTurnStop(ctx, "u", "a", "s", "turn-1", "user_cancelled"); err != nil {
		t.Fatalf("RequestSessionTurnStop: %v", err)
	}
	rec, err = db.RenewSessionTurnLease(ctx, "u", "a", "s", "turn-1", "holder-1", time.Minute)
	if err != nil {
		t.Fatalf("RenewSessionTurnLease after stop: %v", err)
	}
	if !rec.StopRequested || rec.StopReason != "user_cancelled" {
		t.Fatalf("renew did not return stop request: %#v", rec)
	}
}
