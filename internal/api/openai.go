package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

const (
	chatCompletionStreamTurnTimeout = 45 * time.Minute
	agentIDHeader                   = "x-agent-id"
	legacyAgentIDHeader             = "x-fastclaw-agent-id"
	sessionKeyHeader                = "x-session-key"
	legacySessionKeyHeader          = "x-fastclaw-session-key"
)

// HandleChatCompletions handles POST /v1/chat/completions.
func (s *Server) HandleChatCompletions(w http.ResponseWriter, r *http.Request) {
	var req chatCompletionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": map[string]string{"message": "invalid request body", "type": "invalid_request_error"},
		})
		return
	}

	if len(req.Messages) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": map[string]string{"message": "messages is required", "type": "invalid_request_error"},
		})
		return
	}

	// OpenAI's `user` body field, when present on an api_key call,
	// rebinds the identity to the corresponding app_user (lazy mint).
	// Header x-end-user does the same job pre-handler in the
	// auth middleware; we run this *after* the middleware so the body
	// value wins iff both are present (the body field is more
	// specific to this call than a static header). Errors here are
	// non-fatal — request continues under the unswitched identity.
	if req.User != "" && s.authResolver != nil {
		if ident, ok := auth.FromContext(r.Context()); ok {
			if next, swErr := s.authResolver.SwitchToAppUser(r.Context(), ident, req.User); swErr == nil {
				r = r.WithContext(auth.WithIdentity(r.Context(), next))
			}
		}
	}

	ident, ok := auth.FromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": map[string]string{"message": "unauthorized", "type": "authentication_error"},
		})
		return
	}
	if ident.AuthMethod != "apikey" || ident.APIKeyID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": map[string]string{"message": "api key required", "type": "authentication_error"},
		})
		return
	}
	authIdent := ident
	if subjectUserID, ok, err := s.resolveChatSubjectUserID(r); err != nil {
		status := http.StatusInternalServerError
		typ := "server_error"
		if errors.Is(err, store.ErrNotFound) {
			status = http.StatusNotFound
			typ = "not_found_error"
		}
		writeJSON(w, status, map[string]any{
			"error": map[string]string{"message": "subject user not found", "type": typ},
		})
		return
	} else if ok {
		ident.UserID = subjectUserID
		ident.ActAsUserID = ""
		r = r.WithContext(auth.WithIdentity(r.Context(), ident))
	}

	// Resolve the caller's user space (set by authMiddleware) and pick an
	// agent out of it.
	space, err := s.userSpaceFor(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": map[string]string{"message": err.Error(), "type": "authentication_error"},
		})
		return
	}

	// Body field beats header — same precedence as `user`. Lets app
	// callers send everything in one JSON without juggling headers.
	agentID := headerValue(r, agentIDHeader, legacyAgentIDHeader)
	if req.AgentID != "" {
		agentID = req.AgentID
	}
	ag := s.resolveAgentForRequest(r, space, authIdent, ident.EffectiveUserID(), agentID)
	if ag == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": map[string]string{"message": "agent not found", "type": "not_found_error"},
		})
		return
	}
	// Apikey ACL gate. UserSpaceFor loads every agent the owner has,
	// regardless of which subset this particular apikey is scoped to.
	// Without this check a type=agent apikey scoped to one agent
	// could pass `x-agent-id: <sibling>` (or omit it and
	// fall back to default / all[0]) and talk to any of the owner's
	// agents. The /v1/agents listing already filters by
	// CanAccessAgent — mirror that here so apikey scope is enforced
	// uniformly. Use 404 (not 403) so the response is identical to
	// the genuine "no such agent" case and the ACL doesn't leak the
	// existence of out-of-scope agents.
	if !authIdent.CanAccessAgent(ag.Name()) {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": map[string]string{"message": "agent not found", "type": "not_found_error"},
		})
		return
	}

	if err := validateChatAttachmentTransport(req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": map[string]string{"message": err.Error(), "type": "invalid_request_error", "code": "unsupported_chat_attachment_transport"},
		})
		return
	}

	sessionKey, projectID, ok := s.resolveAPIChatSession(w, r, ag.Name(), ident.EffectiveUserID())
	if !ok {
		return
	}

	// Extract the last user message
	var userText string
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "user" {
			userText = req.Messages[i].Content
			break
		}
	}
	if userText == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": map[string]string{"message": "no user message found", "type": "invalid_request_error"},
		})
		return
	}

	attachmentPaths, err := ag.WriteSessionAttachments(r.Context(), sessionKey, projectID, req.urlAttachments())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": map[string]string{"message": err.Error(), "type": "server_error"},
		})
		return
	}
	workspacePaths, err := workspaceAttachmentPaths(req.workspaceAttachments())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": map[string]string{"message": err.Error(), "type": "invalid_request_error", "code": "invalid_workspace_path"},
		})
		return
	}
	workspacePaths = append(attachmentPaths, workspacePaths...)
	if len(workspacePaths) > 0 {
		var b strings.Builder
		for _, p := range workspacePaths {
			b.WriteString("[Attached: /workspace/")
			b.WriteString(p)
			b.WriteString("]\n")
		}
		b.WriteString(userText)
		userText = b.String()
	}

	logx.Info(r.Context(), "chat completion request",
		"agent", ag.Name(),
		"session", sessionKey,
		"stream", req.Stream != nil && *req.Stream,
	)

	model := ag.Model()
	if req.Model != "" {
		model = req.Model
	}
	chatID := fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano())
	now := time.Now().Unix()

	isStream := req.Stream != nil && *req.Stream
	w.Header().Set(sessionKeyHeader, sessionKey)
	if isStream {
		s.streamResponseFromAgent(w, r, ag, sessionKey, projectID, ident.EffectiveUserID(), userText, req.inlineImageURLs(), req.Params, chatID, model, now)
	} else {
		reply := ag.HandleAPIChatBySessionKey(r.Context(), sessionKey, projectID, ident.EffectiveUserID(), userText, req.inlineImageURLs(), req.Params)
		trace := openAIChatToolTrace(ag, apiChatTraceMessage(sessionKey, projectID, ident.EffectiveUserID()))
		s.fullResponse(w, reply, chatID, model, now, sessionKey, trace)
	}
}

func headerValue(r *http.Request, name string, fallbackNames ...string) string {
	if v := strings.TrimSpace(r.Header.Get(name)); v != "" {
		return v
	}
	for _, fallback := range fallbackNames {
		if v := strings.TrimSpace(r.Header.Get(fallback)); v != "" {
			return v
		}
	}
	return ""
}

// resolveAgent picks an agent out of the caller's user space, preferring an
// explicit agent ID from the x-agent-id header and falling back to the default
// / first agent.
func resolveAgent(space *UserSpaceView, agentID string) *agent.Agent {
	mgr := space.Agents
	if agentID != "" {
		if ag := mgr.AgentByID(agentID); ag != nil {
			return ag
		}
	}
	if def := mgr.DefaultAgent(); def != nil {
		return def
	}
	all := mgr.All()
	if len(all) > 0 {
		return all[0]
	}
	return nil
}

func (s *Server) resolveAgentForRequest(r *http.Request, space *UserSpaceView, ident auth.Identity, targetUserID, agentID string) *agent.Agent {
	ag := resolveAgent(space, agentID)
	if ag != nil {
		return ag
	}
	injector, hasInjector := s.resolver.(AgentInjector)
	if !hasInjector {
		return nil
	}
	if targetUserID == "" {
		return nil
	}
	candidates := []string{}
	if agentID != "" {
		if !ident.CanAccessAgent(agentID) {
			return nil
		}
		candidates = append(candidates, agentID)
	} else if ident.AuthMethod == "apikey" {
		candidates = append(candidates, ident.APIKeyAgents...)
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if err := injector.EnsureAgent(r.Context(), targetUserID, candidate); err != nil {
			continue
		}
		if ag = resolveAgent(space, candidate); ag != nil {
			return ag
		}
	}
	return nil
}
