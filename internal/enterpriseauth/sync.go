package enterpriseauth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

type SyncService struct {
	store    store.Store
	accounts *users.Accounts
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

func NewSyncService(st store.Store) (*SyncService, error) {
	if st == nil {
		return nil, errors.New("enterpriseauth.NewSyncService: store is required")
	}
	accounts, err := users.NewAccounts(st)
	if err != nil {
		return nil, err
	}
	return &SyncService{store: st, accounts: accounts}, nil
}

func (s *SyncService) UpsertUser(ctx context.Context, in SyncInput) (*users.Account, error) {
	workcode := strings.TrimSpace(in.Workcode)
	if workcode == "" {
		return nil, errors.New("enterpriseauth.SyncService.UpsertUser: workcode is required")
	}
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
		userRecord.Username = strings.TrimSpace(in.Username)
		userRecord.Email = strings.ToLower(strings.TrimSpace(in.Email))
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
	acct, err := s.accounts.Create(ctx, users.CreateInput{
		Username:    strings.TrimSpace(in.Username),
		Email:       strings.ToLower(strings.TrimSpace(in.Email)),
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
