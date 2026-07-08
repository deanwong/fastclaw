package enterpriseauth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	_ "modernc.org/sqlite"
)

type countingSyncSource struct {
	db              *sql.DB
	employeeQueries int
}

func (s *countingSyncSource) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if strings.Contains(query, "FROM ht_employee_info") {
		s.employeeQueries++
	}
	return s.db.QueryContext(ctx, query, args...)
}

func TestLoadDirectoryEmployeesV2ReadsInBatches(t *testing.T) {
	db, err := sql.Open("sqlite", "file:enterpriseauth_v2_batch?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open source: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE ht_employee_info (
		username TEXT,
		realname TEXT,
		resid TEXT,
		department TEXT,
		duty TEXT,
		email TEXT,
		remove_tag INTEGER,
		emptype TEXT,
		title TEXT
	)`); err != nil {
		t.Fatalf("create source table: %v", err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("begin seed tx: %v", err)
	}
	stmt, err := tx.Prepare(`INSERT INTO ht_employee_info (username, realname, resid, department, email, remove_tag)
		VALUES (?, ?, ?, ?, ?, 1)`)
	if err != nil {
		t.Fatalf("prepare seed insert: %v", err)
	}
	for i := 0; i < directoryEmployeesV2BatchSize+3; i++ {
		workcode := fmt.Sprintf("W%05d", i)
		if _, err := stmt.Exec(workcode, "Worker "+workcode, "D001", "Engineering", strings.ToLower(workcode)+"@example.com"); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			t.Fatalf("insert source employee: %v", err)
		}
	}
	if err := stmt.Close(); err != nil {
		_ = tx.Rollback()
		t.Fatalf("close seed stmt: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit seed tx: %v", err)
	}

	src := &countingSyncSource{db: db}
	employees, err := loadDirectoryEmployeesV2(context.Background(), src)
	if err != nil {
		t.Fatalf("loadDirectoryEmployeesV2: %v", err)
	}
	if len(employees) != directoryEmployeesV2BatchSize+3 {
		t.Fatalf("employees len = %d, want %d", len(employees), directoryEmployeesV2BatchSize+3)
	}
	if src.employeeQueries != 2 {
		t.Fatalf("employee queries = %d, want 2", src.employeeQueries)
	}
}

func TestSyncFromSourceV2SkipsDisabledMissingTargetUser(t *testing.T) {
	target, err := store.NewDBStore("sqlite", "file:enterpriseauth_v2_skip_disabled?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("NewDBStore target: %v", err)
	}
	defer target.Close()
	if err := target.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate target: %v", err)
	}
	accounts, err := users.NewAccounts(target)
	if err != nil {
		t.Fatalf("NewAccounts: %v", err)
	}
	existing, err := accounts.Create(context.Background(), users.CreateInput{
		Username:    "W010",
		Email:       "old010@example.com",
		Password:    "secret123",
		DisplayName: "Old Worker 10",
		Role:        users.RoleUser,
	})
	if err != nil {
		t.Fatalf("create existing target user: %v", err)
	}

	source, err := sql.Open("sqlite", "file:enterpriseauth_v2_skip_source?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open source: %v", err)
	}
	defer source.Close()
	seedEnterpriseDirectorySourceV2Rows(t, source, []v2SourceEmployee{
		{Workcode: "W010", DisplayName: "Worker 10", DepartmentCode: "D001", DepartmentName: "Engineering", Email: "worker010@example.com", RemoveTag: 0},
		{Workcode: "W011", DisplayName: "Worker 11", DepartmentCode: "D001", DepartmentName: "Engineering", Email: "worker011@example.com", RemoveTag: 0},
	})

	svc, err := NewSyncServiceWithStrategy(target, SyncStrategyV2)
	if err != nil {
		t.Fatalf("NewSyncServiceWithStrategy: %v", err)
	}
	summary, err := svc.SyncFromSource(context.Background(), source, time.Now().UTC())
	if err != nil {
		t.Fatalf("SyncFromSource: %v", err)
	}
	if summary.Total != 2 || summary.Created != 0 || summary.Updated != 1 || summary.Disabled != 1 || summary.Skipped != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	updated, err := accounts.Get(context.Background(), existing.ID)
	if err != nil {
		t.Fatalf("get updated target user: %v", err)
	}
	if updated.Status != users.StatusDisabled || updated.AuthSource != users.AuthSourceCorpGateway {
		t.Fatalf("updated user status/auth = %q/%q", updated.Status, updated.AuthSource)
	}
	if updated.Email != "worker010@example.com" || updated.DisplayName != "Worker 10" {
		t.Fatalf("updated user identity = email:%q display:%q", updated.Email, updated.DisplayName)
	}
	if _, err := target.GetExternalIdentity(context.Background(), ProviderCorpGateway, "W010"); err != nil {
		t.Fatalf("W010 external identity should be upserted: %v", err)
	}
	if _, err := target.GetExternalIdentity(context.Background(), ProviderCorpGateway, "W011"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("W011 external identity err = %v, want ErrNotFound", err)
	}
	if _, err := target.GetUserByLogin(context.Background(), "W011"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("W011 user err = %v, want ErrNotFound", err)
	}
}

type v2SourceEmployee struct {
	Workcode       string
	DisplayName    string
	DepartmentCode string
	DepartmentName string
	Email          string
	RemoveTag      int
}

func seedEnterpriseDirectorySourceV2Rows(t *testing.T, db *sql.DB, employees []v2SourceEmployee) {
	t.Helper()
	if _, err := db.Exec(`CREATE TABLE ht_employee_info (
		username TEXT,
		realname TEXT,
		resid TEXT,
		department TEXT,
		duty TEXT,
		email TEXT,
		remove_tag INTEGER,
		emptype TEXT,
		title TEXT
	)`); err != nil {
		t.Fatalf("create source table: %v", err)
	}
	stmt, err := db.Prepare(`INSERT INTO ht_employee_info (username, realname, resid, department, email, remove_tag)
		VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		t.Fatalf("prepare seed insert: %v", err)
	}
	defer stmt.Close()
	for _, employee := range employees {
		if _, err := stmt.Exec(
			employee.Workcode,
			employee.DisplayName,
			employee.DepartmentCode,
			employee.DepartmentName,
			employee.Email,
			employee.RemoveTag,
		); err != nil {
			t.Fatalf("insert source employee %q: %v", employee.Workcode, err)
		}
	}
}
