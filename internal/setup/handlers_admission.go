package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/scope"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/webchatadmission"
)

const webChatAdmissionNamespace = "webChatAdmission"

type webChatAdmissionUpdateRequest struct {
	Enabled                *bool `json:"enabled,omitempty"`
	VMRunningMax           *int  `json:"vmRunningMax,omitempty"`
	VMQueuedMax            *int  `json:"vmQueuedMax,omitempty"`
	UserRunningMaxPerVM    *int  `json:"userRunningMaxPerVM,omitempty"`
	UserQueuedMaxPerVM     *int  `json:"userQueuedMaxPerVM,omitempty"`
	AgentRunningMaxPerVM   *int  `json:"agentRunningMaxPerVM,omitempty"`
	AgentQueuedMaxPerVM    *int  `json:"agentQueuedMaxPerVM,omitempty"`
	QueueWaitTimeoutSec    *int  `json:"queueWaitTimeoutSec,omitempty"`
	QueueStatusIntervalSec *int  `json:"queueStatusIntervalSec,omitempty"`
}

func readSystemWebChatAdmissionCfg(st store.Store) config.WebChatAdmissionCfg {
	var out config.WebChatAdmissionCfg
	if st != nil {
		_ = scope.SettingInto(context.Background(), st, webChatAdmissionNamespace, "", "", &out)
	}
	return out
}

func (s *Server) handleGetWebChatAdmission(w http.ResponseWriter, r *http.Request) {
	if s.chatAdmission == nil {
		jsonResponse(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	jsonResponse(w, http.StatusOK, s.chatAdmission.Snapshot())
}

func (s *Server) handlePutWebChatAdmission(w http.ResponseWriter, r *http.Request) {
	s.handleWriteWebChatAdmission(w, r, false)
}

func (s *Server) handlePatchWebChatAdmission(w http.ResponseWriter, r *http.Request) {
	s.handleWriteWebChatAdmission(w, r, true)
}

func (s *Server) handleWriteWebChatAdmission(w http.ResponseWriter, r *http.Request, mergeExisting bool) {
	if s.dataStore == nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "store not configured"})
		return
	}
	var req webChatAdmissionUpdateRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	cfg := config.WebChatAdmissionCfg{}
	if mergeExisting {
		cfg = readSystemWebChatAdmissionCfg(s.dataStore)
	}
	next, err := applyWebChatAdmissionUpdate(cfg, req)
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	limits := webchatadmission.Normalize(next)
	normalizedCfg := webChatAdmissionCfgFromLimits(limits)
	rec := &store.ConfigRecord{
		Kind:    store.KindSetting,
		Name:    webChatAdmissionNamespace,
		Enabled: true,
		Data:    toMap(normalizedCfg),
	}
	if err := s.dataStore.SaveConfig(r.Context(), rec); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if s.chatAdmission == nil {
		s.chatAdmission = webchatadmission.NewLocal(normalizedCfg)
	} else {
		s.chatAdmission.Update(normalizedCfg)
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"ok":       true,
		"limits":   s.chatAdmission.Limits(),
		"snapshot": s.chatAdmission.Snapshot(),
	})
}

func applyWebChatAdmissionUpdate(base config.WebChatAdmissionCfg, req webChatAdmissionUpdateRequest) (config.WebChatAdmissionCfg, error) {
	out := base
	if req.Enabled != nil {
		out.Enabled = req.Enabled
	}
	if err := setPositiveInt("vmRunningMax", req.VMRunningMax, &out.VMRunningMax); err != nil {
		return out, err
	}
	if err := setPositiveInt("vmQueuedMax", req.VMQueuedMax, &out.VMQueuedMax); err != nil {
		return out, err
	}
	if err := setPositiveInt("userRunningMaxPerVM", req.UserRunningMaxPerVM, &out.UserRunningMaxPerVM); err != nil {
		return out, err
	}
	if err := setPositiveInt("userQueuedMaxPerVM", req.UserQueuedMaxPerVM, &out.UserQueuedMaxPerVM); err != nil {
		return out, err
	}
	if err := setPositiveInt("agentRunningMaxPerVM", req.AgentRunningMaxPerVM, &out.AgentRunningMaxPerVM); err != nil {
		return out, err
	}
	if err := setPositiveInt("agentQueuedMaxPerVM", req.AgentQueuedMaxPerVM, &out.AgentQueuedMaxPerVM); err != nil {
		return out, err
	}
	if err := setPositiveInt("queueWaitTimeoutSec", req.QueueWaitTimeoutSec, &out.QueueWaitTimeoutSec); err != nil {
		return out, err
	}
	if err := setPositiveInt("queueStatusIntervalSec", req.QueueStatusIntervalSec, &out.QueueStatusIntervalSec); err != nil {
		return out, err
	}
	return out, nil
}

func setPositiveInt(name string, value *int, dst *int) error {
	if value == nil {
		return nil
	}
	if *value <= 0 {
		return fmt.Errorf("%s must be > 0", name)
	}
	*dst = *value
	return nil
}

func webChatAdmissionCfgFromLimits(limits webchatadmission.Limits) config.WebChatAdmissionCfg {
	enabled := limits.Enabled
	return config.WebChatAdmissionCfg{
		Enabled:                &enabled,
		VMRunningMax:           limits.VMRunningMax,
		VMQueuedMax:            limits.VMQueuedMax,
		UserRunningMaxPerVM:    limits.UserRunningMaxPerVM,
		UserQueuedMaxPerVM:     limits.UserQueuedMaxPerVM,
		AgentRunningMaxPerVM:   limits.AgentRunningMaxPerVM,
		AgentQueuedMaxPerVM:    limits.AgentQueuedMaxPerVM,
		QueueWaitTimeoutSec:    limits.QueueWaitTimeoutSec,
		QueueStatusIntervalSec: limits.QueueStatusSec,
	}
}
