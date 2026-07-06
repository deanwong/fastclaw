package v1

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/enterpriseauth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

const subjectWorkcodeHeader = "x-subject-workcode"
const subjectUserIDHeader = "x-subject-user-id"

type Server struct {
	store              store.Store
	workspace          workspace.Store
	subjects           *enterpriseauth.UserResolver
	allowAgentDelete   bool
	allowSubjectUserID bool
}

type Options struct {
	AllowAgentDelete   bool
	AllowSubjectUserID bool
}

func New(st store.Store, ws workspace.Store, opts Options) *Server {
	var subjects *enterpriseauth.UserResolver
	if st != nil {
		subjects, _ = enterpriseauth.NewUserResolver(st)
	}
	return &Server{
		store:              st,
		workspace:          ws,
		subjects:           subjects,
		allowAgentDelete:   opts.AllowAgentDelete,
		allowSubjectUserID: opts.AllowSubjectUserID,
	}
}

func (s *Server) RegisterRoutes(mux *http.ServeMux, wrap func(http.HandlerFunc) http.HandlerFunc) {
	if mux == nil || wrap == nil {
		return
	}
	mux.HandleFunc("GET /v1/agents", wrap(s.handleListAgents))
	mux.HandleFunc("POST /v1/agents", wrap(s.handleCreateAgent))
	mux.HandleFunc("GET /v1/agents/{agent_id}", wrap(s.handleGetAgent))
	mux.HandleFunc("PATCH /v1/agents/{agent_id}", wrap(s.handleUpdateAgent))
	mux.HandleFunc("DELETE /v1/agents/{agent_id}", wrap(s.handleDeleteAgent))

	mux.HandleFunc("GET /v1/agents/{agent_id}/sessions", wrap(s.withSubject(s.handleListSessions)))
	mux.HandleFunc("POST /v1/agents/{agent_id}/sessions", wrap(s.withSubject(s.handleCreateSession)))
	mux.HandleFunc("PATCH /v1/agents/{agent_id}/sessions/{session_id}", wrap(s.withSubject(s.handleRenameSession)))
	mux.HandleFunc("DELETE /v1/agents/{agent_id}/sessions/{session_id}", wrap(s.withSubject(s.handleDeleteSession)))
	mux.HandleFunc("GET /v1/agents/{agent_id}/sessions/{session_id}/messages", wrap(s.withSubject(s.handleListMessages)))

	mux.HandleFunc("GET /v1/agents/{agent_id}/markdown/{name}", wrap(s.handleGetMarkdown))
	mux.HandleFunc("PUT /v1/agents/{agent_id}/markdown/{name}", wrap(s.handlePutMarkdown))
	mux.HandleFunc("DELETE /v1/agents/{agent_id}/markdown/{name}", wrap(s.handleDeleteMarkdown))
	mux.HandleFunc("GET /v1/agents/{agent_id}/workspace/files", wrap(s.withSubject(s.handleListWorkspaceFiles)))
	mux.HandleFunc("POST /v1/agents/{agent_id}/workspace/files/upload", wrap(s.withSubject(s.handleUploadWorkspaceFile)))
	mux.HandleFunc("GET /v1/agents/{agent_id}/workspace/files/content", wrap(s.withSubject(s.handleGetWorkspaceFileContent)))
	mux.HandleFunc("GET /v1/agents/{agent_id}/workspace/files/download", wrap(s.withSubject(s.handleDownloadWorkspaceFile)))
}

type subjectKey struct{}

type Subject struct {
	UserID       string `json:"user_id"`
	ExternalType string `json:"external_type"`
	ExternalID   string `json:"external_id"`
	Provider     string `json:"provider,omitempty"`
}

func (s *Server) withSubject(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		subj, ok := s.resolveSubject(w, r)
		if !ok {
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), subjectKey{}, subj)))
	}
}

func subjectFromContext(ctx context.Context) (Subject, bool) {
	v, ok := ctx.Value(subjectKey{}).(Subject)
	return v, ok
}

func (s *Server) resolveSubject(w http.ResponseWriter, r *http.Request) (Subject, bool) {
	workcode := strings.TrimSpace(r.Header.Get(subjectWorkcodeHeader))
	if workcode != "" {
		return s.resolveSubjectWorkcode(w, r, workcode)
	}
	if s.allowSubjectUserID {
		userID := strings.TrimSpace(r.Header.Get(subjectUserIDHeader))
		if userID != "" {
			return s.resolveSubjectUserID(w, r, userID)
		}
	}
	if s.allowSubjectUserID {
		writeError(w, http.StatusBadRequest, "subject workcode or user id is required", "invalid_request_error", "subject_required")
		return Subject{}, false
	}
	writeError(w, http.StatusBadRequest, "subject workcode is required", "invalid_request_error", "subject_required")
	return Subject{}, false
}

func (s *Server) resolveSubjectWorkcode(w http.ResponseWriter, r *http.Request, workcode string) (Subject, bool) {
	if workcode == "" {
		writeError(w, http.StatusBadRequest, "subject workcode is required", "invalid_request_error", "subject_required")
		return Subject{}, false
	}
	if s.subjects == nil {
		writeError(w, http.StatusInternalServerError, "subject resolver not configured", "server_error", "subject_resolver_not_configured")
		return Subject{}, false
	}
	acct, err := s.subjects.Resolve(r.Context(), workcode)
	if err != nil {
		if errors.Is(err, enterpriseauth.ErrUserNotFound) || errors.Is(err, enterpriseauth.ErrUserDisabled) {
			writeError(w, http.StatusNotFound, "subject user not found", "not_found_error", "subject_not_found")
			return Subject{}, false
		}
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "subject_resolve_failed")
		return Subject{}, false
	}
	return Subject{UserID: acct.ID, ExternalType: "workcode", ExternalID: workcode, Provider: users.AuthSourceCorpGateway}, true
}

func (s *Server) resolveSubjectUserID(w http.ResponseWriter, r *http.Request, userID string) (Subject, bool) {
	if userID == "" {
		writeError(w, http.StatusBadRequest, "subject user id is required", "invalid_request_error", "subject_required")
		return Subject{}, false
	}
	if s.store == nil {
		writeError(w, http.StatusInternalServerError, "subject resolver not configured", "server_error", "subject_resolver_not_configured")
		return Subject{}, false
	}
	rec, err := s.store.GetUser(r.Context(), userID)
	if err != nil || rec == nil || rec.Status != users.StatusActive {
		writeError(w, http.StatusNotFound, "subject user not found", "not_found_error", "subject_not_found")
		return Subject{}, false
	}
	return Subject{UserID: rec.ID, ExternalType: "user_id", ExternalID: rec.ID}, true
}

func (s *Server) requireStore(w http.ResponseWriter) bool {
	if s.store == nil {
		writeError(w, http.StatusInternalServerError, "store not configured", "server_error", "store_not_configured")
		return false
	}
	return true
}

func requireAdminKey(w http.ResponseWriter, r *http.Request) (auth.Identity, bool) {
	ident, ok := auth.FromContext(r.Context())
	if !ok || ident.AuthMethod != "apikey" || ident.APIKeyType != users.APIKeyTypeAdmin {
		writeError(w, http.StatusForbidden, "admin api key required", "permission_error", "admin_api_key_required")
		return auth.Identity{}, false
	}
	return ident, true
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, message, typ, code string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{
		"message": message,
		"type":    typ,
		"code":    code,
	}})
}

type sortOption struct {
	Field string `json:"field"`
	Order string `json:"order"`
}

type pagerResponse struct {
	Total      int        `json:"total"`
	PageNo     int        `json:"pageno"`
	PageSize   int        `json:"pagesize"`
	HasNext    bool       `json:"hasnext"`
	SortOption sortOption `json:"sort_option"`
	Data       any        `json:"data"`
}

func newID(prefix string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + strings.TrimRight(base64.RawURLEncoding.EncodeToString(b[:]), "="), nil
}

func encodeCursor(parts ...any) string {
	if len(parts) == 0 {
		return ""
	}
	data, _ := json.Marshal(parts)
	return base64.RawURLEncoding.EncodeToString(data)
}

func decodeIntCursor(raw string) (*int64, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, err
	}
	var parts []int64
	if err := json.Unmarshal(data, &parts); err == nil {
		if len(parts) == 0 {
			return nil, fmt.Errorf("empty cursor")
		}
		return &parts[0], nil
	}
	var single int64
	if err := json.Unmarshal(data, &single); err != nil {
		return nil, err
	}
	return &single, nil
}

type tupleCursor struct {
	Timestamp int64
	ID        string
}

func decodeTupleCursor(raw string) (*tupleCursor, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, err
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(data, &parts); err != nil {
		return nil, err
	}
	if len(parts) < 2 {
		return nil, fmt.Errorf("invalid cursor")
	}
	var ts int64
	if err := json.Unmarshal(parts[0], &ts); err != nil {
		return nil, err
	}
	var id string
	if err := json.Unmarshal(parts[1], &id); err != nil {
		return nil, err
	}
	if id == "" {
		return nil, fmt.Errorf("invalid cursor")
	}
	return &tupleCursor{Timestamp: ts, ID: id}, nil
}

func unixTime(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}
