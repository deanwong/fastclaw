package api

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func (s *Server) resolveAPIChatSession(w http.ResponseWriter, r *http.Request, agentID, userID string) (string, string, bool) {
	if s.store == nil {
		sessionKey := headerValue(r, sessionKeyHeader, legacySessionKeyHeader)
		if sessionKey == "" {
			sessionKey = newAPISessionKey()
		}
		return sessionKey, "", true
	}
	sessionKey := headerValue(r, sessionKeyHeader, legacySessionKeyHeader)
	if sessionKey == "" {
		sessionKey = newAPISessionKey()
		err := s.store.SaveSession(r.Context(), userID, agentID, sessionKey, &store.SessionRecord{
			Channel: "api",
			ChatID:  sessionKey,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": map[string]string{"message": err.Error(), "type": "server_error", "code": "create_session_failed"},
			})
			return "", "", false
		}
		return sessionKey, "", true
	}
	rec, err := s.store.GetSession(r.Context(), userID, agentID, sessionKey)
	if err != nil {
		status := http.StatusInternalServerError
		typ := "server_error"
		code := "get_session_failed"
		msg := err.Error()
		if errors.Is(err, store.ErrNotFound) {
			status = http.StatusNotFound
			typ = "not_found_error"
			code = "session_not_found"
			msg = "session not found"
		}
		writeJSON(w, status, map[string]any{
			"error": map[string]string{"message": msg, "type": typ, "code": code},
		})
		return "", "", false
	}
	if rec.Channel != "api" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": map[string]string{"message": "session_key exists outside api channel", "type": "conflict_error", "code": "session_channel_conflict"},
		})
		return "", "", false
	}
	return sessionKey, rec.ProjectID, true
}

func newAPISessionKey() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "s-" + fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return "s-" + fmt.Sprintf("%d-", time.Now().UnixMilli()) + strings.ToLower(base64.RawURLEncoding.EncodeToString(b[:]))
}

func apiChatTraceMessage(sessionKey, projectID, userID string) bus.InboundMessage {
	return bus.InboundMessage{
		Channel:   "api",
		ChatID:    sessionKey,
		UserID:    userID,
		ProjectID: projectID,
		PeerKind:  "dm",
	}
}
