package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// HITLStore is the narrow persistence interface the request_human_input tool
// needs. Satisfied by store.Store (DBStore) in production.
type HITLStore interface {
	CreateHITLRequest(ctx context.Context, r HITLStoreRecord) error
	GetHITLRequest(ctx context.Context, requestID string) (HITLStoreRecord, error)
}

// HITLStoreRecord mirrors store.HITLRequestRecord. Defined here to avoid
// the tools→store→agent circular import. The caller casts when wiring.
type HITLStoreRecord interface {
	GetID() string
	GetStatus() string
	GetResponse() string
}

// HITLEventEmitter is a callback the tool calls to push a "hitl_request"
// event onto the active SSE stream. Provided at registration time by the
// agent package so tools doesn't need to import agent.
type HITLEventEmitter func(ctx context.Context, requestID, prompt, schema string)

// HITLCreateFn creates a HITL row in the store. Provided as a closure
// so the tools package doesn't need to import store directly.
type HITLCreateFn func(ctx context.Context, id, sessionKey, turnNonce, prompt, schema string, expiresAt time.Time) error

// HITLPollFn polls a HITL row by ID until it is submitted, times out,
// or the context is cancelled.
type HITLPollFn func(ctx context.Context, id string) (response string, err error)

// RegisterHITLTool registers the request_human_input tool on the registry.
// It requires:
//   - createFn: creates the HITLRequestRecord in the DB
//   - pollFn:   polls until the human submits a response (or ctx is done)
//   - emitFn:   pushes the "hitl_request" SSE event to the browser
func RegisterHITLTool(r *Registry, createFn HITLCreateFn, pollFn HITLPollFn, emitFn HITLEventEmitter) {
	r.Register(
		"request_human_input",
		`Pause the task and ask the human for input before continuing.
The agent emits a form in the chat UI; when the human submits it the tool returns
their response and the agent continues with that data.
Use this for: collecting required credentials, confirming destructive actions,
choosing between options that require human judgment, or gathering parameters
that only the user knows (e.g. budget, deadline, target email address).
Do NOT use this for questions you can answer yourself or that are in the
provided context.`,
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"prompt": map[string]any{
					"type":        "string",
					"description": "The question or instruction shown to the human. Be specific and concise.",
				},
				"schema": map[string]any{
					"type":        "string",
					"description": `Optional JSON schema for a structured form. Format: {"fields":[{"name":"x","label":"X","type":"text|select|textarea|checkbox","options":["a","b"],"required":true}]}. Omit for a single free-text reply.`,
				},
				"timeout_seconds": map[string]any{
					"type":        "integer",
					"description": "How long to wait for the human's response (default 300, max 3600).",
					"default":     300,
				},
			},
			"required":             []string{"prompt"},
			"additionalProperties": false,
		},
		makeHITLToolFunc(createFn, pollFn, emitFn),
	)
}

func makeHITLToolFunc(createFn HITLCreateFn, pollFn HITLPollFn, emitFn HITLEventEmitter) ToolFunc {
	return func(ctx context.Context, args json.RawMessage) (string, error) {
		var a struct {
			Prompt         string `json:"prompt"`
			Schema         string `json:"schema"`
			TimeoutSeconds int    `json:"timeout_seconds"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return "", fmt.Errorf("request_human_input: parse args: %w", err)
		}
		if a.Prompt == "" {
			return "", errors.New("request_human_input: prompt is required")
		}
		timeout := a.TimeoutSeconds
		if timeout <= 0 {
			timeout = 300
		}
		if timeout > 3600 {
			timeout = 3600
		}

		// Extract TurnNonce and SessionKey from context.
		ts := TurnStateFromContext(ctx)
		sessionKey := ""
		turnNonce := ""
		if ts != nil {
			sessionKey = ts.GoalSessionKey
			turnNonce = ts.TurnNonce
		}

		// Generate a stable request ID.
		requestID := fmt.Sprintf("hitl-%s-%d", turnNonce, time.Now().UnixMilli())
		if len(requestID) > 64 {
			requestID = requestID[:64]
		}

		expiresAt := time.Now().Add(time.Duration(timeout) * time.Second)

		// Persist the request so the HTTP handler can find it.
		if createFn != nil {
			if err := createFn(ctx, requestID, sessionKey, turnNonce, a.Prompt, a.Schema, expiresAt); err != nil {
				slog.Warn("request_human_input: create failed, continuing without persistence",
					"request_id", requestID, "error", err)
			}
		}

		// Emit the SSE event so the frontend shows the form.
		if emitFn != nil {
			emitFn(ctx, requestID, a.Prompt, a.Schema)
		}

		// Block until the human responds, timeout, or caller aborts.
		if pollFn == nil {
			return `{"status":"unavailable","message":"HITL polling not configured"}`, nil
		}
		response, err := pollFn(ctx, requestID)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return `{"status":"cancelled","message":"Request cancelled or timed out"}`, nil
			}
			return "", fmt.Errorf("request_human_input: poll error: %w", err)
		}

		// Return the human's response as a JSON object for easy parsing.
		out, _ := json.Marshal(map[string]any{
			"status":   "submitted",
			"response": response,
		})
		return string(out), nil
	}
}
