package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

func (s *Server) streamResponseFromAgent(w http.ResponseWriter, r *http.Request, ag *agent.Agent, sessionKey, projectID, userID, text string, imageURLs []string, params map[string]any, chatID, model string, created int64) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(http.StatusOK)

	flusher, ok := w.(http.Flusher)

	agentCtx, cancelAgent := context.WithTimeout(context.WithoutCancel(r.Context()), chatCompletionStreamTurnTimeout)
	sr := ag.HandleAPIChatBySessionKeyStream(agentCtx, sessionKey, projectID, userID, text, imageURLs, params)
	msg := apiChatTraceMessage(sessionKey, projectID, userID)
	trace := openAIChatToolTrace(ag, msg)
	defer cancelAgent()

	s.writeSSESessionChunk(w, chatID, model, created, sessionKey)
	if ok {
		flusher.Flush()
	}

	s.writeSSEChunk(w, chatID, model, created, "assistant", "", nil)
	if ok {
		flusher.Flush()
	}
	if len(trace.ToolCalls) > 0 {
		s.writeSSEToolCallChunk(w, chatID, model, created, trace.ToolCalls)
		if ok {
			flusher.Flush()
		}
	}
	if len(trace.ToolOutputs) > 0 {
		s.writeSSEToolOutputChunk(w, chatID, model, created, trace.ToolOutputs)
		if ok {
			flusher.Flush()
		}
	}

	streamDone := false
	for {
		chunk, more := sr.Next()
		if chunk.Content != "" && !streamDone {
			s.writeSSEChunk(w, chatID, model, created, "", chunk.Content, nil)
			if ok {
				flusher.Flush()
			}
		}
		if chunk.Done {
			streamDone = true
		}
		if !more {
			break
		}
	}

	done := "stop"
	s.writeSSEChunk(w, chatID, model, created, "", "", &done)
	fmt.Fprint(w, "data: [DONE]\n\n")
	if ok {
		flusher.Flush()
	}
}

func (s *Server) writeSSEChunk(w http.ResponseWriter, id, model string, created int64, role, content string, finishReason *string) {
	s.writeSSEDelta(w, id, model, created, "", chunkDelta{Role: role, Content: content}, finishReason)
}

func (s *Server) writeSSESessionChunk(w http.ResponseWriter, id, model string, created int64, sessionKey string) {
	s.writeSSEDelta(w, id, model, created, sessionKey, chunkDelta{}, nil)
}

func (s *Server) writeSSEToolCallChunk(w http.ResponseWriter, id, model string, created int64, calls []provider.ToolCall) {
	deltas := make([]chatToolCallDelta, 0, len(calls))
	for i, call := range calls {
		deltas = append(deltas, chatToolCallDelta{
			Index:    i,
			ID:       call.ID,
			Type:     call.Type,
			Function: call.Function,
		})
	}
	s.writeSSEDelta(w, id, model, created, "", chunkDelta{ToolCalls: deltas}, nil)
}

func (s *Server) writeSSEToolOutputChunk(w http.ResponseWriter, id, model string, created int64, outputs []chatToolOutput) {
	s.writeSSEDelta(w, id, model, created, "", chunkDelta{ToolOutputs: outputs}, nil)
}

func (s *Server) writeSSEDelta(w http.ResponseWriter, id, model string, created int64, sessionKey string, delta chunkDelta, finishReason *string) {
	chunk := chatCompletionChunk{
		ID:         id,
		Object:     "chat.completion.chunk",
		Created:    created,
		Model:      model,
		SessionKey: sessionKey,
		Choices: []chunkChoice{
			{
				Index:        0,
				Delta:        delta,
				FinishReason: finishReason,
			},
		},
	}
	data, _ := json.Marshal(chunk)
	fmt.Fprintf(w, "data: %s\n\n", data)
}

func (s *Server) fullResponse(w http.ResponseWriter, reply, chatID, model string, created int64, sessionKey string, trace chatCompletionToolTrace) {
	resp := chatCompletionResponse{
		ID:         chatID,
		Object:     "chat.completion",
		Created:    created,
		Model:      model,
		SessionKey: sessionKey,
		Choices: []completionChoice{
			{
				Index: 0,
				Message: chatMessage{
					Role:        "assistant",
					Content:     reply,
					ToolCalls:   trace.ToolCalls,
					ToolOutputs: trace.ToolOutputs,
				},
				FinishReason: "stop",
			},
		},
		Usage: completionUsage{
			PromptTokens:     0,
			CompletionTokens: 0,
			TotalTokens:      0,
		},
	}
	writeJSON(w, http.StatusOK, resp)
}
