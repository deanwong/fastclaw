package enterpriseauth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

const (
	SyncStrategyV1 = "hr_sync_v1"
	SyncStrategyV2 = "hr_sync_v2"
)

type SyncService struct {
	store        store.Store
	accounts     *users.Accounts
	syncStrategy string
}

type SyncInput struct {
	Workcode     string
	Username     string
	Email        string
	DisplayName  string
	Status       string
	ProfileJSON  string
	LastSyncedAt time.Time
}

type DirectorySyncSummary struct {
	Total    int
	Created  int
	Updated  int
	Disabled int
	Skipped  int
	Failed   int
	Errors   []DirectorySyncRowError
}

type DirectorySyncOptions struct {
	ContinueOnRowError bool
}

type DirectorySyncRowError struct {
	Row      int
	Workcode string
	Err      error
}

func (e DirectorySyncRowError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("row %d workcode %q", e.Row, e.Workcode)
	}
	return fmt.Sprintf("row %d workcode %q: %v", e.Row, e.Workcode, e.Err)
}

type syncEmployee struct {
	Workcode       string
	DisplayName    string
	DepartmentCode string
	DepartmentName string
	Duty           string
	Email          string
	Status         string
	ProfileJSON    string
	SkipCreate     bool
}

type syncEmployeeFunc func(syncEmployee) error

func NewSyncService(st store.Store) (*SyncService, error) {
	return NewSyncServiceWithStrategy(st, SyncStrategyV1)
}

func NewSyncServiceWithStrategy(st store.Store, strategy string) (*SyncService, error) {
	if st == nil {
		return nil, errors.New("enterpriseauth.NewSyncService: store is required")
	}
	accounts, err := users.NewAccounts(st)
	if err != nil {
		return nil, err
	}
	normalized, err := normalizeSyncStrategy(strategy)
	if err != nil {
		return nil, err
	}
	return &SyncService{
		store:        st,
		accounts:     accounts,
		syncStrategy: normalized,
	}, nil
}

// SyncFromSource applies one full upstream snapshot onto local gateway-managed
// users. The source tables are full-refresh, but local application is
// incremental:
//   - if (provider="corp_gateway", external_id=workcode) is missing locally,
//     create a new user + mapping
//   - if the mapping already exists, update the existing local user in place
//   - if source remove_tag=0, mark that local user disabled
//
// It deliberately does NOT disable or delete users simply because they are
// absent from today's snapshot. Upstream data is soft-delete only, so local
// disablement follows remove_tag rather than set-difference against the
// previous sync.
func (s *SyncService) SyncFromSource(ctx context.Context, src SyncSource, syncedAt time.Time) (DirectorySyncSummary, error) {
	return s.SyncFromSourceWithOptions(ctx, src, syncedAt, DirectorySyncOptions{})
}

func (s *SyncService) SyncFromSourceWithOptions(ctx context.Context, src SyncSource, syncedAt time.Time, opts DirectorySyncOptions) (DirectorySyncSummary, error) {
	if src == nil {
		return DirectorySyncSummary{}, errors.New("enterpriseauth.SyncService.SyncFromSource: source db is required")
	}
	if syncedAt.IsZero() {
		syncedAt = time.Now().UTC()
	}
	var summary DirectorySyncSummary
	row := 0
	if err := s.forEachEmployee(ctx, src, func(employee syncEmployee) error {
		row++
		summary.Total++
		existing, err := s.store.GetExternalIdentity(ctx, ProviderCorpGateway, strings.TrimSpace(employee.Workcode))
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("enterpriseauth.SyncService.SyncFromSource: check existing identity for row %d: %w", row, err)
		}
		userID := ""
		if existing == nil && employee.SkipCreate {
			userRecord, err := s.findUserForSyncEmployee(ctx, employee)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					summary.Skipped++
					return nil
				}
				return fmt.Errorf("enterpriseauth.SyncService.SyncFromSource: check target user for row %d: %w", row, err)
			}
			userID = userRecord.ID
		}
		if _, err := s.upsertUser(ctx, SyncInput{
			Workcode:     employee.Workcode,
			Username:     employee.Workcode,
			Email:        employee.Email,
			DisplayName:  employee.DisplayName,
			Status:       employee.Status,
			ProfileJSON:  employee.ProfileJSON,
			LastSyncedAt: syncedAt,
		}, userID); err != nil {
			if opts.ContinueOnRowError {
				summary.Skipped++
				summary.Failed++
				summary.Errors = append(summary.Errors, DirectorySyncRowError{
					Row:      row,
					Workcode: employee.Workcode,
					Err:      err,
				})
				return nil
			}
			return fmt.Errorf("enterpriseauth.SyncService.SyncFromSource: sync workcode %q: %w", employee.Workcode, err)
		}
		if existing != nil || userID != "" {
			summary.Updated++
		} else {
			summary.Created++
		}
		if employee.Status == users.StatusDisabled {
			summary.Disabled++
		}
		return nil
	}); err != nil {
		return summary, err
	}
	return summary, nil
}

func (s *SyncService) loadEmployees(ctx context.Context, src SyncSource) ([]syncEmployee, error) {
	var employees []syncEmployee
	if err := s.forEachEmployee(ctx, src, func(employee syncEmployee) error {
		employees = append(employees, employee)
		return nil
	}); err != nil {
		return nil, err
	}
	return employees, nil
}

func (s *SyncService) forEachEmployee(ctx context.Context, src SyncSource, fn syncEmployeeFunc) error {
	switch s.syncStrategy {
	case SyncStrategyV1:
		return forEachDirectoryEmployeeV1(ctx, src, fn)
	case SyncStrategyV2:
		return forEachDirectoryEmployeeV2(ctx, src, fn)
	default:
		return fmt.Errorf("enterpriseauth.SyncService.loadEmployees: unsupported sync strategy %q", s.syncStrategy)
	}
}

func normalizeSyncStrategy(strategy string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(strategy)) {
	case "", SyncStrategyV1:
		return SyncStrategyV1, nil
	case SyncStrategyV2:
		return SyncStrategyV2, nil
	default:
		return "", fmt.Errorf("enterpriseauth: invalid sync strategy %q", strategy)
	}
}

func (s *SyncService) UpsertUser(ctx context.Context, in SyncInput) (*users.Account, error) {
	return s.upsertUser(ctx, in, "")
}

func (s *SyncService) upsertUser(ctx context.Context, in SyncInput, userID string) (*users.Account, error) {
	workcode := strings.TrimSpace(in.Workcode)
	if workcode == "" {
		return nil, errors.New("enterpriseauth.SyncService.UpsertUser: workcode is required")
	}
	username, email := normalizeSyncIdentity(workcode, in.Username, in.Email)
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = users.StatusActive
	}
	if status != users.StatusActive && status != users.StatusDisabled {
		return nil, errors.New("enterpriseauth.SyncService.UpsertUser: invalid status")
	}
	existing, err := s.store.GetExternalIdentity(ctx, ProviderCorpGateway, workcode)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if existing != nil {
		userRecord, err := s.store.GetUser(ctx, existing.UserID)
		if err != nil {
			return nil, err
		}
		userRecord.Username = username
		userRecord.Email = email
		userRecord.DisplayName = strings.TrimSpace(in.DisplayName)
		userRecord.Status = status
		userRecord.AuthSource = users.AuthSourceCorpGateway
		if err := s.store.UpdateUser(ctx, userRecord); err != nil {
			return nil, err
		}
		existing.Status = status
		existing.ProfileJSON = in.ProfileJSON
		existing.LastSyncedAt = in.LastSyncedAt
		if err := s.store.UpsertExternalIdentity(ctx, existing); err != nil {
			return nil, err
		}
		return s.accounts.Get(ctx, userRecord.ID)
	}
	if userID != "" {
		userRecord, err := s.store.GetUser(ctx, userID)
		if err != nil {
			return nil, err
		}
		userRecord.Username = username
		userRecord.Email = email
		userRecord.DisplayName = strings.TrimSpace(in.DisplayName)
		userRecord.Status = status
		userRecord.AuthSource = users.AuthSourceCorpGateway
		if err := s.store.UpdateUser(ctx, userRecord); err != nil {
			return nil, err
		}
		if err := s.store.UpsertExternalIdentity(ctx, &store.ExternalIdentityRecord{
			Provider:     ProviderCorpGateway,
			ExternalID:   workcode,
			UserID:       userRecord.ID,
			Status:       status,
			ProfileJSON:  in.ProfileJSON,
			LastSyncedAt: in.LastSyncedAt,
		}); err != nil {
			return nil, err
		}
		return s.accounts.Get(ctx, userRecord.ID)
	}
	acct, err := s.accounts.Create(ctx, users.CreateInput{
		Username:    username,
		Email:       email,
		DisplayName: strings.TrimSpace(in.DisplayName),
		Role:        users.RoleUser,
		AuthSource:  users.AuthSourceCorpGateway,
	})
	if err != nil {
		return nil, err
	}
	if status == users.StatusDisabled {
		if _, err := s.accounts.Update(ctx, acct.ID, "", "", status, nil); err != nil {
			return nil, err
		}
		acct, err = s.accounts.Get(ctx, acct.ID)
		if err != nil {
			return nil, err
		}
	}
	if err := s.store.UpsertExternalIdentity(ctx, &store.ExternalIdentityRecord{
		Provider:     ProviderCorpGateway,
		ExternalID:   workcode,
		UserID:       acct.ID,
		Status:       status,
		ProfileJSON:  in.ProfileJSON,
		LastSyncedAt: in.LastSyncedAt,
	}); err != nil {
		return nil, err
	}
	return acct, nil
}

func (s *SyncService) findUserForSyncEmployee(ctx context.Context, employee syncEmployee) (*store.UserRecord, error) {
	username, email := normalizeSyncIdentity(employee.Workcode, employee.Workcode, employee.Email)
	if userRecord, err := s.store.GetUserByLogin(ctx, username); err == nil {
		return userRecord, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if email == username {
		return nil, store.ErrNotFound
	}
	return s.store.GetUserByLogin(ctx, email)
}

func normalizeSyncIdentity(workcode, username, email string) (string, string) {
	username = strings.TrimSpace(username)
	if username == "" {
		username = workcode
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		email = strings.ToLower(strings.TrimSpace(workcode)) + "@corp-gateway.local"
	}
	return username, email
}
