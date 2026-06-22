package enterpriseauth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/scope"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

const (
	ProviderCorpGateway      = users.AuthSourceCorpGateway
	GatewayConfigNamespace   = "enterpriseauth.gateway"
	DefaultWorkcodeHeader    = "X-EIPGW-USERID"
	DefaultFallbackHeader    = "iv-user"
	DefaultGatewaySecretKey  = ""
	gatewayHeaderNonceSize   = 12
	gatewayHeaderTagSizeBits = 128
	resolvedWorkcodeLogEvery = 1 * time.Minute
	StatusActive             = users.StatusActive
)

var (
	ErrUserNotFound          = errors.New("enterpriseauth: user not found")
	ErrUserDisabled          = errors.New("enterpriseauth: user disabled")
	ErrInvalidConfig         = errors.New("enterpriseauth: invalid resolver configuration")
	resolvedWorkcodeLogMu    sync.Mutex
	resolvedWorkcodeLogTimes = map[string]time.Time{}
)

// GatewayConfig is the system-scope setting stored under
// kind=setting/name=enterpriseauth.gateway.
//
// Example data:
//
//	{
//	  "headerName": "X-EIPGW-USERID",
//	  "secretKey":  "32-byte-secret-here",
//	  "fallbackHeader": "iv-user"
//	}
type GatewayConfig struct {
	HeaderName     string `json:"headerName"`
	SecretKey      string `json:"secretKey"`
	FallbackHeader string `json:"fallbackHeader"`
}

// GatewayConfigOverrides are bootstrap-time overrides sourced from env.
// Non-empty values win over the DB row so operators can still pin secrets
// from deployment manifests when they don't want runtime edits.
type GatewayConfigOverrides struct {
	HeaderName     string
	SecretKey      string
	FallbackHeader string
}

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

// ReadGatewayConfig loads the system-scope enterprise gateway auth setting and
// overlays any bootstrap-time overrides on top. Blank header names fall back to
// the package defaults so a partially-populated row still works.
func ReadGatewayConfig(ctx context.Context, st store.Store, overrides GatewayConfigOverrides) (GatewayConfig, error) {
	cfg := GatewayConfig{
		HeaderName:     DefaultWorkcodeHeader,
		SecretKey:      DefaultGatewaySecretKey,
		FallbackHeader: DefaultFallbackHeader,
	}
	if st != nil {
		if err := scope.SettingInto(ctx, st, GatewayConfigNamespace, "", "", &cfg); err != nil {
			return GatewayConfig{}, err
		}
	}
	cfg = normalizeGatewayConfig(cfg)
	if v := strings.TrimSpace(overrides.HeaderName); v != "" {
		cfg.HeaderName = http.CanonicalHeaderKey(v)
	}
	if v := strings.TrimSpace(overrides.SecretKey); v != "" {
		cfg.SecretKey = v
	}
	if v := strings.TrimSpace(overrides.FallbackHeader); v != "" {
		cfg.FallbackHeader = http.CanonicalHeaderKey(v)
	}
	return cfg, nil
}

// ResolveConfiguredHeaders resolves one workcode using the current gateway
// config. It only validates the encrypted resolver when the configured header
// is actually present, so a missing/invalid secret does not break cookie or
// apikey auth on unrelated requests.
func ResolveConfiguredHeaders(req *http.Request, cfg GatewayConfig) (string, bool, error) {
	if req == nil {
		return "", false, nil
	}
	cfg = normalizeGatewayConfig(cfg)
	if len(req.Header.Values(cfg.HeaderName)) > 0 {
		if strings.TrimSpace(cfg.SecretKey) == "" {
			return "", true, errors.New("enterpriseauth: gateway secret not configured")
		}
		resolver, err := NewEncryptedHeaderResolver(cfg.HeaderName, cfg.SecretKey)
		if err != nil {
			return "", true, err
		}
		return resolver.Resolve(req)
	}
	if len(req.Header.Values(cfg.FallbackHeader)) > 0 {
		resolver, err := NewPlainHeaderResolver(cfg.FallbackHeader)
		if err != nil {
			return "", true, err
		}
		return resolver.Resolve(req)
	}
	return "", false, nil
}

func normalizeGatewayConfig(cfg GatewayConfig) GatewayConfig {
	cfg.HeaderName = strings.TrimSpace(cfg.HeaderName)
	if cfg.HeaderName == "" {
		cfg.HeaderName = DefaultWorkcodeHeader
	}
	cfg.HeaderName = http.CanonicalHeaderKey(cfg.HeaderName)
	cfg.SecretKey = strings.TrimSpace(cfg.SecretKey)
	cfg.FallbackHeader = strings.TrimSpace(cfg.FallbackHeader)
	if cfg.FallbackHeader == "" {
		cfg.FallbackHeader = DefaultFallbackHeader
	}
	cfg.FallbackHeader = http.CanonicalHeaderKey(cfg.FallbackHeader)
	return cfg
}

type PlainHeaderResolver struct {
	headerName string
}

type EncryptedHeaderResolver struct {
	headerName string
	secretKey  string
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
	logResolvedWorkcode(req, r.headerName, workcode)
	return workcode, true, nil
}

func NewEncryptedHeaderResolver(headerName, secretKey string) (*EncryptedHeaderResolver, error) {
	headerName = strings.TrimSpace(headerName)
	secretKey = strings.TrimSpace(secretKey)
	if headerName == "" || secretKey == "" {
		return nil, ErrInvalidConfig
	}
	if len(secretKey) != 32 {
		return nil, fmt.Errorf("enterpriseauth: gateway secret length should be 32, got %d", len(secretKey))
	}
	return &EncryptedHeaderResolver{
		headerName: http.CanonicalHeaderKey(headerName),
		secretKey:  secretKey,
	}, nil
}

func (r *EncryptedHeaderResolver) Resolve(req *http.Request) (string, bool, error) {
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
	encrypted := strings.TrimSpace(raw[0])
	if encrypted == "" {
		return "", true, fmt.Errorf("enterpriseauth: empty %s header", r.headerName)
	}
	workcode, err := decryptGatewayWorkcode(encrypted, r.secretKey)
	if err != nil {
		return "", true, err
	}
	logResolvedWorkcode(req, r.headerName, workcode)
	return workcode, true, nil
}

func logResolvedWorkcode(req *http.Request, headerName, workcode string) {
	key := resolvedWorkcodeLogKey(workcode)
	if !shouldLogResolvedWorkcode(key, time.Now()) {
		return
	}
	logx.Info(req.Context(), "enterprise auth workcode resolved", resolverLogAttrs(req, headerName, workcode)...)
}

func shouldLogResolvedWorkcode(key string, now time.Time) bool {
	resolvedWorkcodeLogMu.Lock()
	defer resolvedWorkcodeLogMu.Unlock()

	if last, ok := resolvedWorkcodeLogTimes[key]; ok && now.Sub(last) < resolvedWorkcodeLogEvery {
		return false
	}
	resolvedWorkcodeLogTimes[key] = now
	for k, t := range resolvedWorkcodeLogTimes {
		if now.Sub(t) >= resolvedWorkcodeLogEvery {
			delete(resolvedWorkcodeLogTimes, k)
		}
	}
	return true
}

func resolvedWorkcodeLogKey(workcode string) string {
	return strings.TrimSpace(workcode)
}

func resolverLogAttrs(req *http.Request, headerName, workcode string) []any {
	attrs := []any{
		"workcode", workcode,
		"header", headerName,
	}
	if req == nil {
		return attrs
	}
	if ip := clientIP(req); ip != "" {
		attrs = append(attrs, "client_ip", ip)
	}
	if req.RemoteAddr != "" {
		attrs = append(attrs, "remote_addr", req.RemoteAddr)
	}
	if userAgent := strings.TrimSpace(req.UserAgent()); userAgent != "" {
		attrs = append(attrs, "user_agent", userAgent)
	}
	return attrs
}

func clientIP(req *http.Request) string {
	if req == nil {
		return ""
	}
	for _, header := range []string{"X-Forwarded-For", "X-Real-IP"} {
		value := strings.TrimSpace(req.Header.Get(header))
		if value == "" {
			continue
		}
		if header == "X-Forwarded-For" {
			value = strings.TrimSpace(strings.Split(value, ",")[0])
		}
		if value != "" {
			return value
		}
	}
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err == nil {
		return host
	}
	return strings.TrimSpace(req.RemoteAddr)
}

func decryptGatewayWorkcode(encryptedWorkcode, secretKey string) (string, error) {
	if encryptedWorkcode == "" {
		return "", errors.New("enterpriseauth: empty encrypted workcode")
	}
	if secretKey == "" {
		return "", errors.New("enterpriseauth: empty gateway secret")
	}
	if len(secretKey) != 32 {
		return "", fmt.Errorf("enterpriseauth: gateway secret length should be 32, got %d", len(secretKey))
	}
	data, err := base64.StdEncoding.DecodeString(encryptedWorkcode)
	if err != nil {
		return "", fmt.Errorf("enterpriseauth: base64 decode gateway workcode: %w", err)
	}
	if len(data) <= gatewayHeaderNonceSize {
		return "", errors.New("enterpriseauth: encrypted gateway payload too short")
	}
	nonce := data[:gatewayHeaderNonceSize]
	ciphertext := data[gatewayHeaderNonceSize:]
	block, err := aes.NewCipher([]byte(secretKey))
	if err != nil {
		return "", fmt.Errorf("enterpriseauth: init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCMWithTagSize(block, gatewayHeaderTagSizeBits/8)
	if err != nil {
		return "", fmt.Errorf("enterpriseauth: init gcm cipher: %w", err)
	}
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("enterpriseauth: decrypt gateway workcode: %w", err)
	}
	workcode := strings.TrimSpace(string(plaintext))
	if workcode == "" {
		return "", errors.New("enterpriseauth: decrypted workcode is empty")
	}
	return workcode, nil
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
