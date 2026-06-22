package enterpriseauth

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/scope"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	_ "modernc.org/sqlite"
)

func TestPlainHeaderResolver(t *testing.T) {
	resolver, err := NewPlainHeaderResolver(DefaultWorkcodeHeader)
	if err != nil {
		t.Fatalf("NewPlainHeaderResolver: %v", err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	if got, matched, err := resolver.Resolve(req); err != nil || matched || got != "" {
		t.Fatalf("miss: got workcode=%q matched=%v err=%v", got, matched, err)
	}
	req.Header.Set(DefaultWorkcodeHeader, " W001 ")
	got, matched, err := resolver.Resolve(req)
	if err != nil || !matched || got != "W001" {
		t.Fatalf("hit: got workcode=%q matched=%v err=%v", got, matched, err)
	}
}

func TestEncryptedHeaderResolver(t *testing.T) {
	const secret = "gnyNx0Aywr3I4PmHxiWrZMoLRNPJO1z2"
	resolver, err := NewEncryptedHeaderResolver(DefaultWorkcodeHeader, secret)
	if err != nil {
		t.Fatalf("NewEncryptedHeaderResolver: %v", err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	if got, matched, err := resolver.Resolve(req); err != nil || matched || got != "" {
		t.Fatalf("miss: got workcode=%q matched=%v err=%v", got, matched, err)
	}
	req.Header.Set(DefaultWorkcodeHeader, "OCo5guQOQqpDeLCJvzUo8SE6mSX1WzLRoDBJ1Esre4KbDw==")
	got, matched, err := resolver.Resolve(req)
	if err != nil || !matched || got != "020047" {
		t.Fatalf("decrypt: got workcode=%q matched=%v err=%v", got, matched, err)
	}
}

func TestEncryptedHeaderResolverHardFailsOnDecryptError(t *testing.T) {
	resolver, err := NewEncryptedHeaderResolver(DefaultWorkcodeHeader, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err != nil {
		t.Fatalf("NewEncryptedHeaderResolver: %v", err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set(DefaultWorkcodeHeader, "OCo5guQOQqpDeLCJvzUo8SE6mSX1WzLRoDBJ1Esre4KbDw==")
	got, matched, err := resolver.Resolve(req)
	if !matched || err == nil || got != "" {
		t.Fatalf("expected decrypt failure, got workcode=%q matched=%v err=%v", got, matched, err)
	}
}

func TestResolverChainHardFailsOnMatchedError(t *testing.T) {
	primary, err := NewEncryptedHeaderResolver(DefaultWorkcodeHeader, "gnyNx0Aywr3I4PmHxiWrZMoLRNPJO1z2")
	if err != nil {
		t.Fatalf("NewEncryptedHeaderResolver: %v", err)
	}
	fallback, err := NewPlainHeaderResolver(DefaultFallbackHeader)
	if err != nil {
		t.Fatalf("NewPlainHeaderResolver fallback: %v", err)
	}
	chain := NewResolverChain(primary, fallback)
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set(DefaultWorkcodeHeader, "not-base64")
	req.Header.Set(DefaultFallbackHeader, "W002")
	got, matched, err := chain.Resolve(req)
	if !matched || err == nil || got != "" {
		t.Fatalf("expected hard fail, got workcode=%q matched=%v err=%v", got, matched, err)
	}
}

func TestResolvedWorkcodeLogRateLimit(t *testing.T) {
	resolvedWorkcodeLogMu.Lock()
	resolvedWorkcodeLogTimes = map[string]time.Time{}
	resolvedWorkcodeLogMu.Unlock()

	now := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	key := resolvedWorkcodeLogKey("W001")
	if !shouldLogResolvedWorkcode(key, now) {
		t.Fatal("first resolved workcode log should pass")
	}
	if shouldLogResolvedWorkcode(resolvedWorkcodeLogKey(" W001 "), now.Add(30*time.Second)) {
		t.Fatal("duplicate resolved workcode log inside window should be suppressed")
	}
	if !shouldLogResolvedWorkcode(resolvedWorkcodeLogKey("W002"), now.Add(time.Minute)) {
		t.Fatal("different workcode should not be suppressed")
	}
	if !shouldLogResolvedWorkcode(key, now.Add(resolvedWorkcodeLogEvery)) {
		t.Fatal("resolved workcode log after window should pass")
	}
}

func TestReadGatewayConfig(t *testing.T) {
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("NewDBStore: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := scope.SaveSetting(context.Background(), db, "", "", GatewayConfigNamespace, map[string]interface{}{
		"headerName":     "x-db-encrypted",
		"secretKey":      "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		"fallbackHeader": "x-db-plain",
	}); err != nil {
		t.Fatalf("SaveSetting: %v", err)
	}
	cfg, err := ReadGatewayConfig(context.Background(), db, GatewayConfigOverrides{})
	if err != nil {
		t.Fatalf("ReadGatewayConfig: %v", err)
	}
	if cfg.HeaderName != "X-Db-Encrypted" || cfg.SecretKey != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" || cfg.FallbackHeader != "X-Db-Plain" {
		t.Fatalf("unexpected db cfg: %+v", cfg)
	}
	cfg, err = ReadGatewayConfig(context.Background(), db, GatewayConfigOverrides{
		SecretKey:      "cccccccccccccccccccccccccccccccc",
		FallbackHeader: "x-env-plain",
	})
	if err != nil {
		t.Fatalf("ReadGatewayConfig overrides: %v", err)
	}
	if cfg.SecretKey != "cccccccccccccccccccccccccccccccc" || cfg.FallbackHeader != "X-Env-Plain" {
		t.Fatalf("unexpected override cfg: %+v", cfg)
	}
}

func TestUserResolver(t *testing.T) {
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("NewDBStore: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	now := time.Now().UTC()
	user := &store.UserRecord{
		ID:           "u_gateway",
		Username:     "gw-user",
		Email:        "gw@example.com",
		PasswordHash: "",
		DisplayName:  "Gateway User",
		Role:         users.RoleUser,
		Status:       users.StatusActive,
		AuthSource:   users.AuthSourceCorpGateway,
		AgentQuota:   -1,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := db.CreateUser(context.Background(), user); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := db.UpsertExternalIdentity(context.Background(), &store.ExternalIdentityRecord{
		Provider:     ProviderCorpGateway,
		ExternalID:   "W123",
		UserID:       user.ID,
		Status:       "active",
		LastSyncedAt: now,
	}); err != nil {
		t.Fatalf("UpsertExternalIdentity: %v", err)
	}
	resolver, err := NewUserResolver(db)
	if err != nil {
		t.Fatalf("NewUserResolver: %v", err)
	}
	acct, err := resolver.Resolve(context.Background(), "W123")
	if err != nil {
		t.Fatalf("Resolve success: %v", err)
	}
	if acct.ID != user.ID || acct.AuthSource != users.AuthSourceCorpGateway {
		t.Fatalf("unexpected account: %+v", acct)
	}
	if _, err := resolver.Resolve(context.Background(), "missing"); err != ErrUserNotFound {
		t.Fatalf("missing user: got %v want %v", err, ErrUserNotFound)
	}
	user.Status = users.StatusDisabled
	if err := db.UpdateUser(context.Background(), user); err != nil {
		t.Fatalf("UpdateUser disabled: %v", err)
	}
	if _, err := resolver.Resolve(context.Background(), "W123"); err != ErrUserDisabled {
		t.Fatalf("disabled user: got %v want %v", err, ErrUserDisabled)
	}
}

func TestSyncServiceUpsertUser(t *testing.T) {
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("NewDBStore: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	svc, err := NewSyncService(db)
	if err != nil {
		t.Fatalf("NewSyncService: %v", err)
	}
	now := time.Now().UTC()
	acct, err := svc.UpsertUser(context.Background(), SyncInput{
		Workcode:     "W200",
		Username:     "worker200",
		Email:        "worker200@example.com",
		DisplayName:  "Worker 200",
		Status:       users.StatusActive,
		ProfileJSON:  `{"dept":"eng"}`,
		LastSyncedAt: now,
	})
	if err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	if acct.AuthSource != users.AuthSourceCorpGateway {
		t.Fatalf("auth source = %q, want %q", acct.AuthSource, users.AuthSourceCorpGateway)
	}
	acct2, err := svc.UpsertUser(context.Background(), SyncInput{
		Workcode:     "W200",
		Username:     "worker200",
		Email:        "worker200@example.com",
		DisplayName:  "Worker 200 Updated",
		Status:       users.StatusDisabled,
		LastSyncedAt: now.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	if acct2.ID != acct.ID {
		t.Fatalf("upsert should keep same user, got %q want %q", acct2.ID, acct.ID)
	}
	if acct2.Status != users.StatusDisabled {
		t.Fatalf("status = %q, want %q", acct2.Status, users.StatusDisabled)
	}
	if acct2.DisplayName != "Worker 200 Updated" {
		t.Fatalf("displayName = %q", acct2.DisplayName)
	}
}

func TestSyncFromSourceWithOptionsContinuesOnRowError(t *testing.T) {
	target, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("NewDBStore target: %v", err)
	}
	defer target.Close()
	if err := target.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate target: %v", err)
	}
	source, err := sql.Open("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open source: %v", err)
	}
	defer source.Close()
	seedEnterpriseDirectorySourceV1(t, source)

	svc, err := NewSyncService(target)
	if err != nil {
		t.Fatalf("NewSyncService: %v", err)
	}
	summary, err := svc.SyncFromSourceWithOptions(context.Background(), source, time.Now().UTC(), DirectorySyncOptions{
		ContinueOnRowError: true,
	})
	if err != nil {
		t.Fatalf("SyncFromSourceWithOptions: %v", err)
	}
	if summary.Total != 3 || summary.Created != 2 || summary.Updated != 0 || summary.Skipped != 1 || summary.Failed != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if len(summary.Errors) != 1 {
		t.Fatalf("errors len = %d, want 1", len(summary.Errors))
	}
	if summary.Errors[0].Workcode != "W002" || !strings.Contains(summary.Errors[0].Error(), "W002") {
		t.Fatalf("unexpected row error: %+v", summary.Errors[0])
	}
	if _, err := target.GetExternalIdentity(context.Background(), ProviderCorpGateway, "W001"); err != nil {
		t.Fatalf("W001 should be synced: %v", err)
	}
	if _, err := target.GetExternalIdentity(context.Background(), ProviderCorpGateway, "W003"); err != nil {
		t.Fatalf("W003 should be synced after skipped row: %v", err)
	}
	if _, err := target.GetExternalIdentity(context.Background(), ProviderCorpGateway, "W002"); err == nil {
		t.Fatal("W002 should be skipped")
	}
}

func TestSyncFromSourceWithOptionsV2ContinuesOnRowError(t *testing.T) {
	target, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("NewDBStore target: %v", err)
	}
	defer target.Close()
	if err := target.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate target: %v", err)
	}
	source, err := sql.Open("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open source: %v", err)
	}
	defer source.Close()
	seedEnterpriseDirectorySourceV2(t, source)

	svc, err := NewSyncServiceWithStrategy(target, SyncStrategyV2)
	if err != nil {
		t.Fatalf("NewSyncServiceWithStrategy: %v", err)
	}
	summary, err := svc.SyncFromSourceWithOptions(context.Background(), source, time.Now().UTC(), DirectorySyncOptions{
		ContinueOnRowError: true,
	})
	if err != nil {
		t.Fatalf("SyncFromSourceWithOptions: %v", err)
	}
	if summary.Total != 3 || summary.Created != 2 || summary.Updated != 0 || summary.Skipped != 1 || summary.Failed != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if len(summary.Errors) != 1 {
		t.Fatalf("errors len = %d, want 1", len(summary.Errors))
	}
	if summary.Errors[0].Workcode != "W002" || !strings.Contains(summary.Errors[0].Error(), "W002") {
		t.Fatalf("unexpected row error: %+v", summary.Errors[0])
	}
	if _, err := target.GetExternalIdentity(context.Background(), ProviderCorpGateway, "W001"); err != nil {
		t.Fatalf("W001 should be synced: %v", err)
	}
	if _, err := target.GetExternalIdentity(context.Background(), ProviderCorpGateway, "W003"); err != nil {
		t.Fatalf("W003 should be synced after skipped row: %v", err)
	}
	if _, err := target.GetExternalIdentity(context.Background(), ProviderCorpGateway, "W002"); err == nil {
		t.Fatal("W002 should be skipped")
	}
}

func TestNewSyncServiceWithStrategyRejectsInvalidStrategy(t *testing.T) {
	db, err := store.NewDBStore("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("NewDBStore: %v", err)
	}
	defer db.Close()
	if _, err := NewSyncServiceWithStrategy(db, "bad_mode"); err == nil {
		t.Fatal("expected invalid strategy error")
	}
}

func seedEnterpriseDirectorySourceV1(t *testing.T, db *sql.DB) {
	t.Helper()
	stmts := []string{
		`CREATE TABLE "OVW_INTERFACEDEPT" (
			"RESID_HR" TEXT, "NAME" TEXT, "PRESID_HR" TEXT, "PNAME" TEXT, "REMOVE_TAG" INTEGER, "EZID" INTEGER,
			"COCHAIR" TEXT, "COCHAIR2" TEXT, "VP" TEXT, "CITYNAME" TEXT, "AREA" INTEGER, "AREANAME" TEXT,
			"ORGTYPE" TEXT, "YYDEPCODE" TEXT, "AREAMANAGER" TEXT, "CITY" INTEGER, "MANAGER" TEXT, "MAJOR" TEXT
		)`,
		`CREATE TABLE "EVW_INTERFACEEMP" (
			"USERNAME" TEXT, "REALNAME" TEXT, "RESID" TEXT, "DEPARTMENT" TEXT, "DUTY" TEXT, "TELEPHONE" TEXT,
			"FAX" TEXT, "EMAIL" TEXT, "REMOVE_TAG" INTEGER, "SEQ" INTEGER, "EZID" INTEGER, "MOBILE" TEXT,
			"JOBID" INTEGER, "XTYPE" TEXT, "EMPTYPE" TEXT, "WORKCITY" TEXT, "TITLE" TEXT
		)`,
		`INSERT INTO "OVW_INTERFACEDEPT" ("RESID_HR", "NAME", "REMOVE_TAG") VALUES ('D001', 'Engineering', 1)`,
		`INSERT INTO "EVW_INTERFACEEMP" ("USERNAME", "REALNAME", "RESID", "DEPARTMENT", "EMAIL", "REMOVE_TAG", "SEQ")
			VALUES ('W001', 'Worker 1', 'D001', 'Engineering', 'same@example.com', 1, 3)`,
		`INSERT INTO "EVW_INTERFACEEMP" ("USERNAME", "REALNAME", "RESID", "DEPARTMENT", "EMAIL", "REMOVE_TAG", "SEQ")
			VALUES ('W002', 'Worker 2', 'D001', 'Engineering', 'same@example.com', 1, 2)`,
		`INSERT INTO "EVW_INTERFACEEMP" ("USERNAME", "REALNAME", "RESID", "DEPARTMENT", "EMAIL", "REMOVE_TAG", "SEQ")
			VALUES ('W003', 'Worker 3', 'D001', 'Engineering', 'unique@example.com', 1, 1)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seed source: %v\nSQL: %s", err, stmt)
		}
	}
}

func seedEnterpriseDirectorySourceV2(t *testing.T, db *sql.DB) {
	t.Helper()
	stmts := []string{
		`CREATE TABLE ht_employee_info (
			dc_business_date NUMERIC(8,0),
			dc_collect_date TIMESTAMP,
			username TEXT,
			realname TEXT,
			resid TEXT,
			department TEXT,
			duty TEXT,
			email TEXT,
			remove_tag INTEGER,
			emptype TEXT,
			title TEXT
		)`,
		`INSERT INTO ht_employee_info (username, realname, resid, department, email, remove_tag)
			VALUES ('W001', 'Worker 1', 'D001', 'Engineering', 'same@example.com', 1)`,
		`INSERT INTO ht_employee_info (username, realname, resid, department, email, remove_tag)
			VALUES ('W002', 'Worker 2', 'D001', 'Engineering', 'same@example.com', 1)`,
		`INSERT INTO ht_employee_info (username, realname, resid, department, email, remove_tag)
			VALUES ('W003', 'Worker 3', 'D001', 'Engineering', 'unique@example.com', 1)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seed source: %v\nSQL: %s", err, stmt)
		}
	}
}
