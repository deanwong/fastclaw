package openapi

import (
	"net/http"

	v1 "github.com/fastclaw-ai/fastclaw/internal/api/openapi/v1"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

type RouteWrapper func(http.HandlerFunc) http.HandlerFunc

type Server struct {
	store              store.Store
	workspace          workspace.Store
	allowAgentDelete   bool
	allowSubjectUserID bool
}

type Deps struct {
	Store              store.Store
	WorkspaceStore     workspace.Store
	AllowAgentDelete   bool
	AllowSubjectUserID bool
}

func NewServer(deps Deps) *Server {
	return &Server{
		store:              deps.Store,
		workspace:          deps.WorkspaceStore,
		allowAgentDelete:   deps.AllowAgentDelete,
		allowSubjectUserID: deps.AllowSubjectUserID,
	}
}

func (s *Server) RegisterRoutes(mux *http.ServeMux, wrap RouteWrapper) {
	if s == nil {
		return
	}
	v1.New(s.store, s.workspace, v1.Options{
		AllowAgentDelete:   s.allowAgentDelete,
		AllowSubjectUserID: s.allowSubjectUserID,
	}).RegisterRoutes(mux, wrap)
}
