package enterpriseauth

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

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
