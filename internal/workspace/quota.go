package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

var ErrQuotaExceeded = errors.New("workspace: quota exceeded")

type QuotaSubject struct {
	UserID    string
	AgentID   string
	ProjectID string
	SessionID string
}

type quotaSubjectKey struct{}

func WithQuotaSubject(ctx context.Context, subject QuotaSubject) context.Context {
	if subject.UserID == "" {
		return ctx
	}
	return context.WithValue(ctx, quotaSubjectKey{}, subject)
}

func QuotaSubjectFromContext(ctx context.Context) (QuotaSubject, bool) {
	if ctx == nil {
		return QuotaSubject{}, false
	}
	subject, ok := ctx.Value(quotaSubjectKey{}).(QuotaSubject)
	if !ok || subject.UserID == "" {
		return QuotaSubject{}, false
	}
	return subject, true
}

type QuotaUsageStore interface {
	GetWorkspaceFSQuotaSettings(ctx context.Context) (store.WorkspaceFSQuotaSettings, error)
	GetWorkspaceFSUserQuota(ctx context.Context, userID string) (*store.WorkspaceFSUserQuota, error)
	EvaluateWorkspaceFSUserQuota(ctx context.Context, userID string) (*store.WorkspaceFSUserQuota, error)
	SetWorkspaceFSUserQuotaState(ctx context.Context, userID, state string, evaluatedBytes int64, reason string) error
}

type quotaGuardedStore struct {
	next  Store
	quota QuotaUsageStore
}

func NewQuotaGuardedStore(next Store, quota QuotaUsageStore) Store {
	if next == nil || quota == nil {
		return next
	}
	return &quotaGuardedStore{next: next, quota: quota}
}

func (s *quotaGuardedStore) Put(ctx context.Context, agentID, projectID, sessionID, p string, r io.Reader, size int64, contentType string) error {
	subject, ok := QuotaSubjectFromContext(ctx)
	if ok {
		if err := s.checkPut(ctx, subject, agentID, projectID, sessionID, p, size); err != nil {
			return err
		}
	}
	return s.next.Put(ctx, agentID, projectID, sessionID, p, r, size, contentType)
}

func (s *quotaGuardedStore) checkPut(ctx context.Context, subject QuotaSubject, agentID, projectID, sessionID, p string, size int64) error {
	settings, err := s.quota.GetWorkspaceFSQuotaSettings(ctx)
	if err != nil {
		return fmt.Errorf("workspace quota settings lookup: %w", err)
	}
	quota, err := s.quota.GetWorkspaceFSUserQuota(ctx, subject.UserID)
	if err != nil {
		return fmt.Errorf("workspace quota lookup: %w", err)
	}
	effective := store.EffectiveWorkspaceFSQuota(settings, quota)
	if !store.WorkspaceFSQuotaActive(settings, quota) {
		return nil
	}
	if effective.EnforcementMode == store.WorkspaceFSQuotaModeBlock && quota.State == store.WorkspaceFSQuotaStateBlocked {
		return fmt.Errorf("%w: workspace quota exceeded; delete or archive files, or contact an admin", ErrQuotaExceeded)
	}
	evaluated, err := s.quota.EvaluateWorkspaceFSUserQuota(ctx, subject.UserID)
	if err != nil {
		return fmt.Errorf("workspace quota evaluate: %w", err)
	}
	effective = store.EffectiveWorkspaceFSQuota(settings, evaluated)
	if effective.EnforcementMode == store.WorkspaceFSQuotaModeBlock && evaluated.State == store.WorkspaceFSQuotaStateBlocked {
		return fmt.Errorf("%w: workspace quota exceeded; delete or archive files, or contact an admin", ErrQuotaExceeded)
	}
	if size < 0 {
		size = 0
	}
	delta := size
	if existing, err := s.next.Stat(ctx, agentID, projectID, sessionID, p); err == nil && existing != nil && existing.Size > 0 {
		delta = size - existing.Size
		if delta < 0 {
			delta = 0
		}
	}
	predicted := evaluated.LastEvaluatedBytes + delta
	if predicted < effective.HardLimitBytes {
		return nil
	}
	state, reason := store.WorkspaceFSQuotaEvaluationState(
		effective.HardLimitBytes,
		effective.EnforcementMode,
		predicted,
	)
	if err := s.quota.SetWorkspaceFSUserQuotaState(ctx, subject.UserID, state, predicted, reason); err != nil {
		return fmt.Errorf("workspace quota state update: %w", err)
	}
	decision := "monitor_allowed"
	if effective.EnforcementMode == store.WorkspaceFSQuotaModeBlock {
		decision = "block_rejected"
	}
	logx.Warn(ctx, "workspace quota put would exceed",
		"user_id", subject.UserID,
		"agent_id", agentID,
		"project_id", projectID,
		"session_id", sessionID,
		"path", p,
		"size", size,
		"delta", delta,
		"predicted_bytes", predicted,
		"hard_limit_bytes", effective.HardLimitBytes,
		"mode", effective.EnforcementMode,
		"decision", decision,
	)
	if effective.EnforcementMode == store.WorkspaceFSQuotaModeBlock {
		return fmt.Errorf("%w: workspace quota exceeded; delete or archive files, or contact an admin", ErrQuotaExceeded)
	}
	return nil
}

func (s *quotaGuardedStore) Get(ctx context.Context, agentID, projectID, sessionID, p string) (io.ReadCloser, error) {
	return s.next.Get(ctx, agentID, projectID, sessionID, p)
}

func (s *quotaGuardedStore) Stat(ctx context.Context, agentID, projectID, sessionID, p string) (*ObjectInfo, error) {
	return s.next.Stat(ctx, agentID, projectID, sessionID, p)
}

func (s *quotaGuardedStore) List(ctx context.Context, agentID, projectID, sessionID string) ([]ObjectInfo, error) {
	return s.next.List(ctx, agentID, projectID, sessionID)
}

func (s *quotaGuardedStore) Delete(ctx context.Context, agentID, projectID, sessionID, p string) error {
	return s.next.Delete(ctx, agentID, projectID, sessionID, p)
}

func (s *quotaGuardedStore) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	return s.next.Move(ctx, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID)
}

func (s *quotaGuardedStore) SignedURL(ctx context.Context, agentID, projectID, sessionID, p string, ttl time.Duration) (string, error) {
	return s.next.SignedURL(ctx, agentID, projectID, sessionID, p, ttl)
}

func (s *quotaGuardedStore) BackendName() string {
	if backend, ok := s.next.(interface{ BackendName() string }); ok {
		return backend.BackendName()
	}
	return ""
}

func (s *quotaGuardedStore) Close() error {
	if backend, ok := s.next.(interface{ Close() error }); ok {
		return backend.Close()
	}
	return nil
}

func (s *quotaGuardedStore) RuntimeView(ctx context.Context, view ViewRef) (RuntimeView, error) {
	if backend, ok := s.next.(WorkspaceBackend); ok {
		return backend.RuntimeView(ctx, view)
	}
	return RuntimeView{}, ErrNotFound
}

func (s *quotaGuardedStore) CurrentViewRevision(ctx context.Context, agentID, projectID, sessionID string) (ViewRevision, error) {
	if backend, ok := s.next.(WorkspaceBackend); ok {
		return backend.CurrentViewRevision(ctx, agentID, projectID, sessionID)
	}
	return ViewRevision{}, ErrNotFound
}

func (s *quotaGuardedStore) SkillStorageMode() SkillStorageMode {
	if p, ok := s.next.(SkillStorageModeProvider); ok {
		return p.SkillStorageMode()
	}
	return SkillStorageWorkspaceBundles
}

func (s *quotaGuardedStore) LocalScopeDir(agentID, projectID, sessionID string) (string, bool) {
	if scoper, ok := s.next.(LocalScoper); ok {
		return scoper.LocalScopeDir(agentID, projectID, sessionID)
	}
	return "", false
}

func (s *quotaGuardedStore) SessionScopeDir(agentID, projectID, sessionID string) (string, bool) {
	if scoper, ok := s.next.(SessionScoper); ok {
		return scoper.SessionScopeDir(agentID, projectID, sessionID)
	}
	return "", false
}
