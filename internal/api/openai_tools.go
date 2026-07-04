package api

import (
	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

func openAIChatToolTrace(ag *agent.Agent, msg bus.InboundMessage) chatCompletionToolTrace {
	if ag == nil || ag.Sessions() == nil {
		return chatCompletionToolTrace{}
	}
	sess := ag.Sessions().Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	return openAIChatToolTraceFromMessages(sess.GetMessages())
}

func openAIChatToolTraceFromMessages(messages []provider.Message) chatCompletionToolTrace {
	idx := lastUserMessageIndex(messages)
	if idx < 0 {
		return chatCompletionToolTrace{}
	}
	var trace chatCompletionToolTrace
	for _, m := range messages[idx+1:] {
		switch m.Role {
		case "assistant":
			if len(m.ToolCalls) > 0 {
				trace.ToolCalls = append(trace.ToolCalls, m.ToolCalls...)
			}
		case "tool":
			if m.ToolCallID != "" {
				trace.ToolOutputs = append(trace.ToolOutputs, chatToolOutput{
					ToolCallID: m.ToolCallID,
					Name:       m.Name,
					Content:    m.Content,
					Metadata:   m.Metadata,
				})
			}
		}
	}
	return trace
}

func lastUserMessageIndex(messages []provider.Message) int {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" && messages[i].Origin == provider.OriginUser {
			return i
		}
	}
	return -1
}
