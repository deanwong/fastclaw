package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/spf13/cobra"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

// migrateChannelsCmd is a one-time CLI tool that copies every
// kind='channel' row from the configs table into the new channels
// table. It is intentionally self-contained — uses raw SQL rather
// than depending on store.ChannelRecord / Store.SaveChannel — so it
// works whether the channels code refactor has landed or not.
//
// Run order:
//
//	./fastclaw migrate-channels                   # dry-ish: copy only
//	./fastclaw migrate-channels --delete-source   # copy then delete old rows
//
// Re-running is safe; rows already present in `channels` (matched by
// UNIQUE (type, account_id)) are skipped.
func migrateChannelsCmd() *cobra.Command {
	var deleteSource bool
	var verbose bool
	cmd := &cobra.Command{
		Use:   "migrate-channels",
		Short: "One-time migration: copy kind='channel' rows from configs into the new channels table",
		Long: `Reads every configs row with kind='channel' and writes each (type, accountID)
pair as a row in the dedicated channels table. The old Accounts-map
multi-account layout is exploded — one account per row.

Pass --delete-source to remove the source configs rows after a successful
copy. Without the flag the tool only copies, leaving the originals so you
can inspect the result first.

Re-running the tool is safe: rows already present in channels are skipped
on the basis of the UNIQUE (type, account_id) constraint.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if verbose {
				slog.SetLogLoggerLevel(slog.LevelDebug)
			}

			env := config.LoadEnv()
			homeDir, _ := config.HomeDir()
			st, err := store.New(&store.StorageConfig{
				Type:        store.StorageType(env.Storage.Type),
				DSN:         env.Storage.DSN,
				AutoMigrate: false,
			}, homeDir)
			if err != nil {
				return fmt.Errorf("open store: %w", err)
			}
			defer st.Close()

			ds, ok := st.(*store.DBStore)
			if !ok {
				return fmt.Errorf("expected *store.DBStore backend, got %T", st)
			}

			ctx := context.Background()

			if err := requireChannelsTable(ctx, ds); err != nil {
				return err
			}

			report, err := migrateChannelsFromConfigs(ctx, ds)
			if err != nil {
				return err
			}

			fmt.Printf("\nMigration complete: %d imported, %d skipped, %d failed\n",
				report.Imported, report.Skipped, report.Failed)

			if deleteSource {
				if len(report.DeletableConfigIDs) == 0 {
					fmt.Println("Nothing to delete (no source rows found)")
				} else {
					n, err := deleteSourceConfigsRows(ctx, ds, report.DeletableConfigIDs)
					if err != nil {
						return fmt.Errorf("delete source rows: %w", err)
					}
					fmt.Printf("Deleted %d old configs rows (kind='channel')\n", n)
					if report.Failed > 0 {
						fmt.Printf("Preserved %d source rows because migration failed for them\n", report.Failed)
					}
				}
			} else if report.Imported > 0 {
				fmt.Println("\nTip: re-run with --delete-source to remove the old configs rows")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&deleteSource, "delete-source", false,
		"Delete kind='channel' rows from configs after a successful copy")
	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "Verbose (debug) logging")
	return cmd
}

func requireChannelsTable(ctx context.Context, ds *store.DBStore) error {
	var q string
	switch ds.Dialect() {
	case "postgres":
		q = `SELECT 1
			FROM information_schema.tables
			WHERE table_schema = current_schema() AND table_name = 'channels'
			LIMIT 1`
	default:
		q = `SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'channels' LIMIT 1`
	}
	var n int
	if err := ds.DB().QueryRowContext(ctx, q).Scan(&n); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("channels table does not exist; migrate schema first")
		}
		return fmt.Errorf("check channels table: %w", err)
	}
	return nil
}

type migrateChannelsReport struct {
	Imported           int
	Skipped            int
	Failed             int
	DeletableConfigIDs []string
}

// migrateChannelsFromConfigs reads every kind='channel' row and copies it
// to channels. Multi-account rows are exploded into one channels row per
// account. A source config row is deletable only when all of its accounts
// were migrated/skipped successfully.
func migrateChannelsFromConfigs(ctx context.Context, ds *store.DBStore) (migrateChannelsReport, error) {
	slog.Info("reading channel rows from configs table")
	cfgRows, err := ds.QueryAllConfigs(ctx, store.KindChannel)
	if err != nil {
		return migrateChannelsReport{}, fmt.Errorf("query configs: %w", err)
	}
	if len(cfgRows) == 0 {
		slog.Info("no kind='channel' rows found in configs — nothing to migrate")
		return migrateChannelsReport{}, nil
	}
	slog.Info("found channel config rows", "count", len(cfgRows))

	report := migrateChannelsReport{}
	for _, cfg := range cfgRows {
		n, sk, err := migrateOneConfigRow(ctx, ds, cfg)
		if err != nil {
			slog.Warn("migrate row failed, leaving source intact",
				"config_id", cfg.ID, "type", cfg.Name,
				"user", cfg.UserID, "agent", cfg.AgentID, "error", err)
			report.Failed++
			continue
		}
		report.Imported += n
		report.Skipped += sk
		report.DeletableConfigIDs = append(report.DeletableConfigIDs, cfg.ID)
	}
	return report, nil
}

// migrateOneConfigRow expands one configs row into 1..N channels rows.
// Each (type, account_id) collision with the channels table counts as a
// skip rather than an error.
func migrateOneConfigRow(ctx context.Context, ds *store.DBStore, cfg store.ConfigRecord) (imported, skipped int, err error) {
	// Parse data blob. We tolerate missing/garbage data — adapters
	// were already tolerant of empty configs in the legacy path.
	type acctBlob struct {
		BotToken    string `json:"botToken"`
		BaseURL     string `json:"baseUrl"`
		UserID      string `json:"userId"`
		EncryptKey  string `json:"encryptKey"`
		UseLongConn bool   `json:"useLongConn"`
	}
	var data struct {
		BotToken    string              `json:"botToken"`
		AppToken    string              `json:"appToken"`
		BaseURL     string              `json:"baseUrl"`
		EncryptKey  string              `json:"encryptKey"`
		UseLongConn bool                `json:"useLongConn"`
		Accounts    map[string]acctBlob `json:"accounts,omitempty"`
	}
	if blob, merr := json.Marshal(cfg.Data); merr == nil && len(blob) > 0 {
		_ = json.Unmarshal(blob, &data)
	}

	type rowOut struct {
		accountID      string
		botToken       string
		baseURL        string
		platformUserID string
		encryptKey     string
		useLongConn    bool
	}
	var rows []rowOut

	if len(data.Accounts) > 0 {
		for accountID, acct := range data.Accounts {
			tok := acct.BotToken
			if tok == "" {
				tok = data.BotToken
			}
			baseURL := acct.BaseURL
			if baseURL == "" {
				baseURL = data.BaseURL
			}
			encryptKey := acct.EncryptKey
			if encryptKey == "" {
				encryptKey = data.EncryptKey
			}
			rows = append(rows, rowOut{
				accountID:      accountID,
				botToken:       tok,
				baseURL:        baseURL,
				platformUserID: acct.UserID,
				encryptKey:     encryptKey,
				useLongConn:    acct.UseLongConn || data.UseLongConn,
			})
		}
	} else {
		// Legacy single-bot shape: credential_key was the accountID.
		accountID := cfg.CredentialKey
		if accountID == "" {
			accountID = cfg.Name // last-resort fallback
		}
		rows = append(rows, rowOut{
			accountID:   accountID,
			botToken:    data.BotToken,
			baseURL:     data.BaseURL,
			encryptKey:  data.EncryptKey,
			useLongConn: data.UseLongConn,
		})
	}

	tx, err := ds.DB().BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	for _, r := range rows {
		exists, err := channelExists(ctx, tx, ds, cfg.Name, r.accountID)
		if err != nil {
			return imported, skipped, fmt.Errorf("check existence: %w", err)
		}
		if exists {
			slog.Debug("channel already exists, skipping",
				"type", cfg.Name, "account", r.accountID)
			skipped++
			continue
		}

		id := stableChannelID(cfg.ID, r.accountID)
		now := time.Now().UTC()
		createdAt := cfg.CreatedAt
		if createdAt.IsZero() {
			createdAt = now
		}

		dataBlob, _ := json.Marshal(cfg.Data)
		if err := insertChannel(ctx, tx, ds, channelInsert{
			ID:             id,
			UserID:         cfg.UserID,
			AgentID:        cfg.AgentID,
			Type:           cfg.Name,
			AccountID:      r.accountID,
			Enabled:        cfg.Enabled,
			BotToken:       r.botToken,
			AppToken:       data.AppToken,
			BaseURL:        r.baseURL,
			PlatformUserID: r.platformUserID,
			EncryptKey:     r.encryptKey,
			UseLongConn:    r.useLongConn,
			Data:           string(dataBlob),
			CreatedAt:      createdAt,
			UpdatedAt:      now,
		}); err != nil {
			return imported, skipped, fmt.Errorf("insert %s/%s: %w", cfg.Name, r.accountID, err)
		}
		slog.Info("migrated channel",
			"type", cfg.Name, "account", r.accountID,
			"user", cfg.UserID, "agent", cfg.AgentID, "id", id)
		imported++
	}
	if err := tx.Commit(); err != nil {
		return imported, skipped, fmt.Errorf("commit tx: %w", err)
	}
	return imported, skipped, nil
}

type channelInsert struct {
	ID             string
	UserID         string
	AgentID        string
	Type           string
	AccountID      string
	Enabled        bool
	BotToken       string
	AppToken       string
	BaseURL        string
	PlatformUserID string
	EncryptKey     string
	UseLongConn    bool
	Data           string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type sqlRunner interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func insertChannel(ctx context.Context, runner sqlRunner, ds *store.DBStore, ci channelInsert) error {
	enabledInt := 0
	if ci.Enabled {
		enabledInt = 1
	}
	useLongConnInt := 0
	if ci.UseLongConn {
		useLongConnInt = 1
	}

	sql := fmt.Sprintf(`INSERT INTO channels
		(id, user_id, agent_id, type, account_id, enabled,
		 bot_token, app_token, base_url, platform_user_id, encrypt_key, use_long_conn,
		 data, created_at, updated_at)
		VALUES (%s, %s, %s, %s, %s, %s,
		        %s, %s, %s, %s, %s, %s,
		        %s, %s, %s)`,
		ph(ds, 1), ph(ds, 2), ph(ds, 3), ph(ds, 4), ph(ds, 5), ph(ds, 6),
		ph(ds, 7), ph(ds, 8), ph(ds, 9), ph(ds, 10), ph(ds, 11), ph(ds, 12),
		ph(ds, 13), ph(ds, 14), ph(ds, 15))

	_, err := runner.ExecContext(ctx, sql,
		ci.ID, ci.UserID, ci.AgentID, ci.Type, ci.AccountID, enabledInt,
		ci.BotToken, ci.AppToken, ci.BaseURL, ci.PlatformUserID, ci.EncryptKey, useLongConnInt,
		ci.Data, ci.CreatedAt, ci.UpdatedAt)
	return err
}

func channelExists(ctx context.Context, runner sqlRunner, ds *store.DBStore, channelType, accountID string) (bool, error) {
	q := fmt.Sprintf(`SELECT 1 FROM channels WHERE type = %s AND account_id = %s LIMIT 1`,
		ph(ds, 1), ph(ds, 2))
	var n int
	err := runner.QueryRowContext(ctx, q, channelType, accountID).Scan(&n)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return n == 1, nil
}

// ph returns the SQL parameter placeholder for the given dialect.
// Postgres wants $1, $2, …; SQLite/MySQL want ?.
func ph(ds *store.DBStore, n int) string {
	if ds.Dialect() == "postgres" {
		return fmt.Sprintf("$%d", n)
	}
	return "?"
}

// stableChannelID derives a deterministic id from the source config id
// and accountID, so re-running the tool produces the same ids and
// doesn't accumulate orphans.
func stableChannelID(configID, accountID string) string {
	sum := sha256.Sum256([]byte(configID + ":" + accountID))
	return "ch_" + hex.EncodeToString(sum[:10])
}

// deleteSourceConfigsRows removes only those source rows whose accounts
// all migrated or were already present in channels.
func deleteSourceConfigsRows(ctx context.Context, ds *store.DBStore, ids []string) (int, error) {
	for _, id := range ids {
		if err := ds.DeleteConfig(ctx, id); err != nil {
			return 0, fmt.Errorf("delete config %s: %w", id, err)
		}
		slog.Debug("deleted source config row", "id", id)
	}
	return len(ids), nil
}
