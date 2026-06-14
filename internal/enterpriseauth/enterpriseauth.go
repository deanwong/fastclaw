package enterpriseauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

const (
	ProviderCorpGateway   = users.AuthSourceCorpGateway
	DefaultWorkcodeHeader = "X-Workcode"
	DefaultFallbackHeader = "X-Employee-Workcode"
	StatusActive          = users.StatusActive
)

var (
	ErrUserNotFound  = errors.New("enterpriseauth: user not found")
	ErrUserDisabled  = errors.New("enterpriseauth: user disabled")
	ErrInvalidConfig = errors.New("enterpriseauth: invalid resolver configuration")
)

// WorkcodeResolver extracts one canonical workcode from a request.
//
// matched=false means this resolver does not apply and the chain should keep
// going. matched=true with err!=nil is a hard failure and must stop the chain.
type WorkcodeResolver interface {
	Resolve(r *http.Request) (workcode string, matched bool, err error)
}

type ResolverChain struct {
	resolvers []WorkcodeResolver
}

func NewResolverChain(resolvers ...WorkcodeResolver) *ResolverChain {
	var filtered []WorkcodeResolver
	for _, resolver := range resolvers {
		if resolver != nil {
			filtered = append(filtered, resolver)
		}
	}
	return &ResolverChain{resolvers: filtered}
}

func (c *ResolverChain) Resolve(r *http.Request) (string, bool, error) {
	if c == nil {
		return "", false, nil
	}
	for _, resolver := range c.resolvers {
		workcode, matched, err := resolver.Resolve(r)
		if !matched {
			continue
		}
		if err != nil {
			return "", true, err
		}
		workcode = strings.TrimSpace(workcode)
		if workcode == "" {
			return "", true, errors.New("enterpriseauth: empty workcode")
		}
		return workcode, true, nil
	}
	return "", false, nil
}

type PlainHeaderResolver struct {
	headerName string
}

func NewPlainHeaderResolver(headerName string) (*PlainHeaderResolver, error) {
	headerName = strings.TrimSpace(headerName)
	if headerName == "" {
		return nil, ErrInvalidConfig
	}
	return &PlainHeaderResolver{headerName: http.CanonicalHeaderKey(headerName)}, nil
}

func (r *PlainHeaderResolver) Resolve(req *http.Request) (string, bool, error) {
	if req == nil {
		return "", false, nil
	}
	raw := req.Header.Values(r.headerName)
	if len(raw) == 0 {
		return "", false, nil
	}
	if len(raw) > 1 {
		return "", true, fmt.Errorf("enterpriseauth: multiple values for header %s", r.headerName)
	}
	workcode := strings.TrimSpace(raw[0])
	if workcode == "" {
		return "", true, fmt.Errorf("enterpriseauth: empty %s header", r.headerName)
	}
	return workcode, true, nil
}

type UserResolver struct {
	store store.Store
}

func NewUserResolver(st store.Store) (*UserResolver, error) {
	if st == nil {
		return nil, errors.New("enterpriseauth.NewUserResolver: store is required")
	}
	return &UserResolver{store: st}, nil
}

func (r *UserResolver) Resolve(ctx context.Context, workcode string) (*users.Account, error) {
	workcode = strings.TrimSpace(workcode)
	if workcode == "" {
		return nil, ErrUserNotFound
	}
	identity, err := r.store.GetExternalIdentity(ctx, ProviderCorpGateway, workcode)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	userRecord, err := r.store.GetUser(ctx, identity.UserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	if userRecord.Status != users.StatusActive {
		return nil, ErrUserDisabled
	}
	if userRecord.AuthSource != users.AuthSourceCorpGateway {
		return nil, fmt.Errorf("enterpriseauth: user %s has unexpected auth_source %q", userRecord.ID, userRecord.AuthSource)
	}
	return (&users.Account{
		ID:          userRecord.ID,
		Username:    userRecord.Username,
		Email:       userRecord.Email,
		DisplayName: userRecord.DisplayName,
		Role:        userRecord.Role,
		Status:      userRecord.Status,
		AuthSource:  userRecord.AuthSource,
		APIKeyID:    userRecord.APIKeyID,
		ExternalID:  userRecord.ExternalID,
		AvatarURL:   userRecord.AvatarURL,
		AgentQuota:  userRecord.AgentQuota,
		CreatedAt:   userRecord.CreatedAt,
		UpdatedAt:   userRecord.UpdatedAt,
	}), nil
}
