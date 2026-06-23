package main

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/enterpriseauth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestEnterpriseAuthSyncCmd_Flags(t *testing.T) {
	cmd := enterpriseAuthSyncCmd()
	if !cmd.SilenceUsage {
		t.Fatal("sync command should silence usage on runtime errors")
	}

	tests := []struct {
		name       string
		wantDefVal string
	}{
		{name: "source-type", wantDefVal: string(store.StorageSQLite)},
		{name: "source-dsn", wantDefVal: ""},
		{name: "target-type", wantDefVal: string(store.StorageSQLite)},
		{name: "target-dsn", wantDefVal: ""},
		{name: "continue-on-row-error", wantDefVal: "false"},
	}

	for _, tt := range tests {
		flag := cmd.Flags().Lookup(tt.name)
		if flag == nil {
			t.Fatalf("missing --%s flag", tt.name)
		}
		if flag.DefValue != tt.wantDefVal {
			t.Fatalf("--%s default = %q, want %q", tt.name, flag.DefValue, tt.wantDefVal)
		}
	}
}

func TestPrintEnterpriseAuthSyncSummary(t *testing.T) {
	summary := enterpriseauth.DirectorySyncSummary{
		Total:    3,
		Created:  1,
		Updated:  2,
		Disabled: 1,
	}

	var out bytes.Buffer
	printEnterpriseAuthSyncSummary(&out, "prefix", summary)

	got := out.String()
	for _, want := range []string{"prefix", "total=3", "created=1", "updated=2", "disabled=1", "skipped=0", "failed=0"} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary output %q missing %q", got, want)
		}
	}
}

func TestEnterpriseAuthSyncErrorIncludesPartialSummary(t *testing.T) {
	err := enterpriseAuthSyncError(enterpriseauth.DirectorySyncSummary{Total: 2, Created: 1}, errors.New("boom"))
	if err == nil {
		t.Fatal("expected error")
	}
	got := err.Error()
	for _, want := range []string{"total=2", "created=1", "updated=0", "disabled=0", "skipped=0", "failed=0", "boom"} {
		if !strings.Contains(got, want) {
			t.Fatalf("error %q missing %q", got, want)
		}
	}
}

func TestOpenEnterpriseTargetDBDoesNotMigrateExplicitTarget(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "target.db")
	db, err := openEnterpriseTargetDB(string(store.StorageSQLite), "file:"+dbPath)
	if err != nil {
		t.Fatalf("openEnterpriseTargetDB: %v", err)
	}
	defer db.Close()

	exists, err := sqliteTableExists(db, "users")
	if err != nil {
		t.Fatalf("check users table: %v", err)
	}
	if exists {
		t.Fatal("users table exists; explicit enterpriseauth target was migrated")
	}
}

func TestPrintEnterpriseAuthSyncRowErrors(t *testing.T) {
	var out bytes.Buffer
	printEnterpriseAuthSyncRowErrors(&out, []enterpriseauth.DirectorySyncRowError{
		{Row: 2, Workcode: "W002", Err: errors.New("duplicate key")},
	})

	got := out.String()
	for _, want := range []string{"skipped enterprise directory row", "row 2", "W002", "duplicate key"} {
		if !strings.Contains(got, want) {
			t.Fatalf("row error output %q missing %q", got, want)
		}
	}
}
