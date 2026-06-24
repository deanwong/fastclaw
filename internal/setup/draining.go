package setup

import (
	"net/http"
	"strings"
)

func (s *Server) isDraining() bool {
	return s.shutdown != nil && s.shutdown.IsDraining()
}

func (s *Server) rejectNewWorkWhenDraining(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.isDraining() && s.isNewWorkRequest(r) {
			jsonResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "server is draining"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) isNewWorkRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	path := r.URL.Path
	if s.basePath != "" {
		if path == s.basePath {
			path = "/"
		} else if strings.HasPrefix(path, s.basePath+"/") {
			path = strings.TrimPrefix(path, s.basePath)
		}
	}
	switch {
	case path == "/api/chat" || path == "/api/chat/stream":
		return r.Method == http.MethodPost
	case path == "/v1/chat/completions":
		return r.Method == http.MethodPost
	case path == "/api/cron":
		return r.Method == http.MethodPost
	case strings.HasPrefix(path, "/api/cron/"):
		return isWriteMethod(r.Method)
	case strings.Contains(path, "/cron"):
		return isWriteMethod(r.Method)
	default:
		return false
	}
}

func isWriteMethod(method string) bool {
	return method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
}
