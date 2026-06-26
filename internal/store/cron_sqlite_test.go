package store

import (
	"context"
	"testing"
	"time"
)

func openTestDB(t *testing.T) *DBStore {
	t.Helper()
	db, err := NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestCronJobSQLiteRoundTrip(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()

	ctx := context.Background()

	// Create a cron job with a future NextRun (simulates "once" type)
	futureTime := time.Now().Add(5 * time.Minute).UTC()
	job := &CronJobRecord{
		ID:        "test-once-1",
		AgentID:   "user-test",
		Name:      "test reminder",
		Type:      "once",
		Schedule:  futureTime.Format(time.RFC3339),
		Message:   "remind me",
		Channel:   "pinclaw",
		ChatID:    "web-ui",
		Timezone:  "UTC",
		Enabled:   true,
		NextRun:   &futureTime,
		CreatedAt: time.Now().UTC(),
	}
	if err := db.SaveCronJob(ctx, job); err != nil {
		t.Fatalf("save cron job: %v", err)
	}

	// Verify: GetDueCronJobs with a time BEFORE NextRun should return nothing
	earlyTime := time.Now().UTC()
	due, err := db.GetDueCronJobs(ctx, earlyTime)
	if err != nil {
		t.Fatalf("GetDueCronJobs (early): %v", err)
	}
	if len(due) != 0 {
		t.Errorf("expected 0 due jobs before NextRun, got %d", len(due))
	}

	// Verify: GetDueCronJobs with a time AFTER NextRun should return the job
	lateTime := futureTime.Add(time.Minute)
	due, err = db.GetDueCronJobs(ctx, lateTime)
	if err != nil {
		t.Fatalf("GetDueCronJobs (late): %v", err)
	}
	if len(due) != 1 {
		t.Fatalf("expected 1 due job after NextRun, got %d", len(due))
	}
	if due[0].ID != "test-once-1" {
		t.Errorf("expected job ID test-once-1, got %s", due[0].ID)
	}

	// Verify: GetNextDueTime should return the job's NextRun
	nextDue, err := db.GetNextDueTime(ctx)
	if err != nil {
		t.Fatalf("GetNextDueTime: %v", err)
	}
	if nextDue.IsZero() {
		t.Fatal("GetNextDueTime returned zero time")
	}
	diff := nextDue.Sub(futureTime)
	if diff < -time.Second || diff > time.Second {
		t.Errorf("GetNextDueTime should match NextRun. got=%v want=%v diff=%v", nextDue, futureTime, diff)
	}

	// Verify: DeleteCronJob works
	if err := db.DeleteCronJob(ctx, "test-once-1"); err != nil {
		t.Fatalf("DeleteCronJob: %v", err)
	}
	due, err = db.GetDueCronJobs(ctx, lateTime)
	if err != nil {
		t.Fatalf("GetDueCronJobs (after delete): %v", err)
	}
	if len(due) != 0 {
		t.Errorf("expected 0 jobs after delete, got %d", len(due))
	}
}

func TestCronJobSQLiteInterval(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()

	ctx := context.Background()
	now := time.Now().UTC()
	nextRun := now.Add(30 * time.Minute)

	job := &CronJobRecord{
		ID:        "test-interval-1",
		AgentID:   "user-test",
		Name:      "interval test",
		Type:      "interval",
		Schedule:  "30m",
		Message:   "check",
		Channel:   "pinclaw",
		ChatID:    "web-ui",
		Timezone:  "UTC",
		Enabled:   true,
		NextRun:   &nextRun,
		CreatedAt: now,
	}
	if err := db.SaveCronJob(ctx, job); err != nil {
		t.Fatalf("save: %v", err)
	}

	// UpdateCronJobRun then verify next_run changed
	newNextRun := now.Add(60 * time.Minute)
	if err := db.UpdateCronJobRun(ctx, "test-interval-1", now, newNextRun); err != nil {
		t.Fatalf("UpdateCronJobRun: %v", err)
	}

	// Job should not be due at now+45m
	due, err := db.GetDueCronJobs(ctx, now.Add(45*time.Minute))
	if err != nil {
		t.Fatalf("GetDueCronJobs: %v", err)
	}
	if len(due) != 0 {
		t.Errorf("job with next_run=now+60m should not be due at now+45m, got %d", len(due))
	}

	// But should be due at now+61m
	due, err = db.GetDueCronJobs(ctx, now.Add(61*time.Minute))
	if err != nil {
		t.Fatalf("GetDueCronJobs: %v", err)
	}
	if len(due) != 1 {
		t.Errorf("job with next_run=now+60m should be due at now+61m, got %d", len(due))
	}
}

func TestCronJobSQLiteRoundTripPreservesNonUTCInstant(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()

	ctx := context.Background()
	sh, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}
	nextRun := time.Date(2026, 6, 26, 9, 0, 0, 0, sh)
	createdAt := time.Date(2026, 6, 25, 18, 0, 0, 0, sh)
	job := &CronJobRecord{
		ID:        "test-shanghai-1",
		AgentID:   "agent-test",
		Name:      "shanghai daily",
		Type:      "cron",
		Schedule:  "0 9 * * *",
		Message:   "check",
		Channel:   "web",
		ChatID:    "web-ui",
		Timezone:  "Asia/Shanghai",
		Enabled:   true,
		NextRun:   &nextRun,
		CreatedAt: createdAt,
	}
	if err := db.SaveCronJob(ctx, job); err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := db.GetCronJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.NextRun == nil {
		t.Fatal("next run missing")
	}
	if !got.NextRun.Equal(nextRun) {
		t.Fatalf("next_run instant changed: got %v want %v", got.NextRun, nextRun)
	}
	if !got.CreatedAt.Equal(createdAt) {
		t.Fatalf("created_at instant changed: got %v want %v", got.CreatedAt, createdAt)
	}

	due, err := db.GetDueCronJobs(ctx, nextRun.Add(-time.Minute))
	if err != nil {
		t.Fatalf("GetDueCronJobs before: %v", err)
	}
	if len(due) != 0 {
		t.Fatalf("job should not be due before next_run, got %d", len(due))
	}
	due, err = db.GetDueCronJobs(ctx, nextRun.Add(time.Minute))
	if err != nil {
		t.Fatalf("GetDueCronJobs after: %v", err)
	}
	if len(due) != 1 || due[0].ID != job.ID {
		t.Fatalf("due jobs = %v, want %s", due, job.ID)
	}
}

func TestCronJobSQLiteClaimDueJobsHonorsLimitAndLocks(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()

	ctx := context.Background()
	now := time.Now().UTC()
	for i, id := range []string{"claim-1", "claim-2", "claim-3"} {
		nextRun := now.Add(time.Duration(i) * time.Second)
		if err := db.SaveCronJob(ctx, &CronJobRecord{
			ID:        id,
			AgentID:   "agent-test",
			Name:      id,
			Type:      "interval",
			Schedule:  "1m",
			Message:   "check",
			Channel:   "web",
			ChatID:    "web-ui",
			Timezone:  "UTC",
			Enabled:   true,
			NextRun:   &nextRun,
			CreatedAt: now,
		}); err != nil {
			t.Fatalf("save %s: %v", id, err)
		}
	}

	claimed, err := db.ClaimDueCronJobs(ctx, now.Add(time.Minute), "replica-a", 2)
	if err != nil {
		t.Fatalf("ClaimDueCronJobs first: %v", err)
	}
	if len(claimed) != 2 {
		t.Fatalf("first claim got %d jobs, want 2", len(claimed))
	}
	if claimed[0].ID != "claim-1" || claimed[1].ID != "claim-2" {
		t.Fatalf("first claim order = %v, want claim-1, claim-2", []string{claimed[0].ID, claimed[1].ID})
	}

	claimed, err = db.ClaimDueCronJobs(ctx, now.Add(time.Minute), "replica-b", 10)
	if err != nil {
		t.Fatalf("ClaimDueCronJobs second: %v", err)
	}
	if len(claimed) != 1 || claimed[0].ID != "claim-3" {
		t.Fatalf("second claim got %v, want only claim-3", claimed)
	}

	claimed, err = db.ClaimDueCronJobs(ctx, now.Add(time.Minute), "replica-c", 10)
	if err != nil {
		t.Fatalf("ClaimDueCronJobs third: %v", err)
	}
	if len(claimed) != 0 {
		t.Fatalf("third claim got %d jobs, want 0", len(claimed))
	}
}

func TestCronJobSQLiteClaimDueJobsRejectsInvalidLimit(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()

	_, err := db.ClaimDueCronJobs(context.Background(), time.Now().UTC(), "replica-a", 0)
	if err == nil {
		t.Fatal("ClaimDueCronJobs with zero limit should fail")
	}
}

func TestCronJobSQLiteClaimDueJobsReclaimsAfterRunUpdate(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()

	ctx := context.Background()
	now := time.Now().UTC()
	if err := db.SaveCronJob(ctx, &CronJobRecord{
		ID:        "claim-reclaim",
		AgentID:   "agent-test",
		Name:      "reclaim",
		Type:      "interval",
		Schedule:  "1h",
		Message:   "check",
		Channel:   "web",
		ChatID:    "web-ui",
		Timezone:  "UTC",
		Enabled:   true,
		NextRun:   &now,
		CreatedAt: now,
	}); err != nil {
		t.Fatalf("save: %v", err)
	}

	claimed, err := db.ClaimDueCronJobs(ctx, now, "replica-a", 10)
	if err != nil {
		t.Fatalf("ClaimDueCronJobs first: %v", err)
	}
	if len(claimed) != 1 {
		t.Fatalf("first claim got %d jobs, want 1", len(claimed))
	}

	nextRun := now.Add(time.Hour)
	if err := db.UpdateCronJobRun(ctx, "claim-reclaim", now, nextRun); err != nil {
		t.Fatalf("UpdateCronJobRun: %v", err)
	}

	claimed, err = db.ClaimDueCronJobs(ctx, now.Add(30*time.Minute), "replica-b", 10)
	if err != nil {
		t.Fatalf("ClaimDueCronJobs before next run: %v", err)
	}
	if len(claimed) != 0 {
		t.Fatalf("claim before next run got %d jobs, want 0", len(claimed))
	}

	claimed, err = db.ClaimDueCronJobs(ctx, now.Add(2*time.Hour), "replica-c", 10)
	if err != nil {
		t.Fatalf("ClaimDueCronJobs after next run: %v", err)
	}
	if len(claimed) != 1 || claimed[0].ID != "claim-reclaim" {
		t.Fatalf("claim after next run got %v, want claim-reclaim", claimed)
	}
}
