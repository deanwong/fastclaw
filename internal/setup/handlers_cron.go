package setup

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/cron"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

// --- Per-agent cron jobs (DB-backed) ---
//
// The legacy /api/cron set below reads jobs out of the user's flat
// fastclaw.json (cfg.CronJobs) — that's the install-time, statically-
// configured catalog. Agents that schedule work at runtime via the
// create_cron_job tool persist into the cron_jobs DB table instead, and
// the cron.Scheduler (which actually fires them) only watches the DB.
// So those agent-authored jobs were invisible to the dashboard.
// handleListAgentCronJobs surfaces them at /api/agents/{id}/cron.

type agentCronAccessResult struct {
	userID    string
	manageAll bool
}

func (s *Server) handleListAgentCronJobs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	access, ok := s.agentCronAccess(w, r, id)
	if !ok {
		return
	}
	jobs, err := s.dataStore.ListCronJobsByAgent(r.Context(), id)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if jobs == nil {
		jobs = []store.CronJobRecord{}
	}
	if !access.manageAll {
		jobs = filterCronJobsForUser(jobs, access.userID)
	}
	jsonResponse(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Server) handleDeleteAgentCronJob(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	jobID := r.PathValue("jobId")
	access, ok := s.agentCronAccess(w, r, id)
	if !ok {
		return
	}
	// Verify the job belongs to this agent before deleting; non-owner
	// chatters are further scoped to rows they created.
	job, err := s.dataStore.GetCronJob(r.Context(), jobID)
	if err != nil || job == nil || job.AgentID != id {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "job not found for this agent"})
		return
	}
	if !access.canManageJob(job) {
		jsonResponse(w, http.StatusForbidden, map[string]any{"error": "not your scheduled task"})
		return
	}
	if err := s.dataStore.DeleteCronJob(r.Context(), jobID); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleToggleAgentCronJob(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	jobID := r.PathValue("jobId")
	access, ok := s.agentCronAccess(w, r, id)
	if !ok {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid request"})
		return
	}
	job, err := s.dataStore.GetCronJob(r.Context(), jobID)
	if err != nil || job == nil || job.AgentID != id {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "job not found for this agent"})
		return
	}
	if !access.canManageJob(job) {
		jsonResponse(w, http.StatusForbidden, map[string]any{"error": "not your scheduled task"})
		return
	}
	job.Enabled = req.Enabled
	if err := s.dataStore.SaveCronJob(r.Context(), job); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "job": job})
}

func (s *Server) agentCronAccess(w http.ResponseWriter, r *http.Request, agentID string) (agentCronAccessResult, bool) {
	uid := s.effectiveUserID(r)
	if uid == "" {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return agentCronAccessResult{}, false
	}
	if !s.requireAgentReadable(w, r, agentID) {
		return agentCronAccessResult{}, false
	}
	return agentCronAccessResult{
		userID:    uid,
		manageAll: s.agentCronManageAll(r, agentID),
	}, true
}

func (s *Server) agentCronManageAll(r *http.Request, agentID string) bool {
	rec, err := s.dataStore.GetAgent(r.Context(), agentID)
	if err != nil || rec == nil {
		return false
	}
	uid := s.effectiveUserID(r)
	ident, _ := auth.FromContext(r.Context())
	if rec.UserID == uid || ident.CanAdminPlatform() {
		return true
	}
	if ident.AuthMethod == "apikey" && ident.Role != users.RoleAppUser && ident.CanAccessAgent(agentID) {
		return true
	}
	return false
}

func (a agentCronAccessResult) canManageJob(job *store.CronJobRecord) bool {
	if a.manageAll {
		return true
	}
	return job != nil && job.UserID != "" && job.UserID == a.userID
}

func filterCronJobsForUser(jobs []store.CronJobRecord, userID string) []store.CronJobRecord {
	out := make([]store.CronJobRecord, 0, len(jobs))
	for _, job := range jobs {
		if job.UserID == userID {
			out = append(out, job)
		}
	}
	return out
}

// --- Cron Jobs ---

func (s *Server) handleListCronJobs(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.loadUserConfig(r)
	if err != nil {
		jsonResponse(w, http.StatusOK, []any{})
		return
	}

	var jobs []map[string]any
	for i, job := range cfg.CronJobs {
		jobs = append(jobs, map[string]any{
			"id":       fmt.Sprintf("%d", i),
			"name":     job.Name,
			"type":     job.Type,
			"schedule": job.Schedule,
			"agentId":  job.AgentID,
			"channel":  job.Channel,
			"chatId":   job.ChatID,
			"message":  job.Message,
			"enabled":  true,
		})
	}
	if jobs == nil {
		jsonResponse(w, http.StatusOK, []any{})
		return
	}
	jsonResponse(w, http.StatusOK, jobs)
}

func (s *Server) handleCreateCronJob(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Schedule string `json:"schedule"`
		AgentID  string `json:"agentId"`
		Channel  string `json:"channel"`
		ChatID   string `json:"chatId"`
		Message  string `json:"message"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}

	cfg, err := s.loadUserConfig(r)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	cfg.CronJobs = append(cfg.CronJobs, config.CronJob{
		Name:     req.Name,
		Type:     req.Type,
		Schedule: req.Schedule,
		AgentID:  req.AgentID,
		Channel:  req.Channel,
		ChatID:   req.ChatID,
		Message:  req.Message,
	})

	if err := s.saveUserConfig(r, cfg); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUpdateCronJob(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	var idx int
	if _, err := fmt.Sscanf(idStr, "%d", &idx); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid id"})
		return
	}

	var req struct {
		Enabled *bool `json:"enabled,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}

	// For now, just acknowledge — cron enable/disable would need scheduler integration
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteCronJob(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	var idx int
	if _, err := fmt.Sscanf(idStr, "%d", &idx); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid id"})
		return
	}

	cfg, err := s.loadUserConfig(r)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	if idx < 0 || idx >= len(cfg.CronJobs) {
		jsonResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": "job not found"})
		return
	}

	cfg.CronJobs = append(cfg.CronJobs[:idx], cfg.CronJobs[idx+1:]...)

	if err := s.saveUserConfig(r, cfg); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCreateAgentCronJob(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	access, ok := s.agentCronAccess(w, r, id)
	if !ok {
		return
	}
	var req struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Schedule string `json:"schedule"`
		Channel  string `json:"channel"`
		Message  string `json:"message"`
		Timezone string `json:"timezone"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid request"})
		return
	}

	if strings.TrimSpace(req.Timezone) == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "timezone is required"})
		return
	}
	loc, err := time.LoadLocation(req.Timezone)
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "timezone must be a valid IANA name"})
		return
	}
	jobType := strings.TrimSpace(req.Type)
	if jobType == "" {
		jobType = "cron"
	}
	now := time.Now()
	var nextRun time.Time
	switch jobType {
	case "once":
		t, err := time.Parse(time.RFC3339, req.Schedule)
		if err != nil {
			t, err = time.ParseInLocation("2006-01-02T15:04", req.Schedule, loc)
			if err != nil {
				t, err = time.ParseInLocation("2006-01-02T15:04:05", req.Schedule, loc)
				if err != nil {
					jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "once schedule must be ISO datetime (e.g. 2026-05-06T15:30)"})
					return
				}
			}
		}
		nextRun = t
	case "interval":
		dur, err := time.ParseDuration(req.Schedule)
		if err != nil {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid interval (e.g. '30m', '1h')"})
			return
		}
		nextRun = now.Add(dur)
	default:
		var err error
		nextRun, err = cron.NextOccurrenceInWithError(req.Schedule, now, loc)
		if err != nil {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid cron expression"})
			return
		}
	}

	job := &store.CronJobRecord{
		ID:       uuid.New().String(),
		UserID:   access.userID,
		AgentID:  id,
		Name:     req.Name,
		Type:     jobType,
		Schedule: req.Schedule,
		Channel:  req.Channel,
		Message:  req.Message,
		Timezone: req.Timezone,
		NextRun:  &nextRun,
		Enabled:  true,
	}

	if err := s.dataStore.SaveCronJob(r.Context(), job); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "job": job})
}
