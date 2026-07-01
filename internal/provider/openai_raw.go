package provider

import "encoding/json"

func validOpenAIRawAssistant(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var msg struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return false
	}
	return msg.Role == "assistant"
}
