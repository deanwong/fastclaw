package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/observability"
)

const mcpLogPayloadMaxBytes = 2048

var mcpLogRedaction = observability.RedactionConfig{
	Mode:         "strict",
	MaxTextBytes: mcpLogPayloadMaxBytes,
}

func logMCPRPCRequest(ctx context.Context, method string, params interface{}) {
	logx.Info(ctx, "mcp rpc request",
		"method", method,
		"params", safeMCPLogValue(params),
	)
}

func logMCPRPCResponse(ctx context.Context, method string, result json.RawMessage) {
	logx.Info(ctx, "mcp rpc response",
		"method", method,
		"result", safeMCPLogJSON(result),
	)
}

func logMCPRPCError(ctx context.Context, method string, rpcErr *jsonRPCError) {
	if rpcErr == nil {
		return
	}
	logx.Warn(ctx, "mcp rpc error",
		"method", method,
		"code", rpcErr.Code,
		"message", safeMCPLogText(rpcErr.Message),
	)
}

func logMCPRPCTransportError(ctx context.Context, method string, err error) {
	if err == nil {
		return
	}
	logx.Warn(ctx, "mcp rpc transport error",
		"method", method,
		"error", safeMCPLogText(err.Error()),
	)
}

func safeMCPLogValue(v interface{}) string {
	if v == nil {
		return ""
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return safeMCPLogText(err.Error())
	}
	return safeMCPLogJSON(raw)
}

func safeMCPLogJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	return observability.RedactJSON(string(raw), mcpLogRedaction)
}

func safeMCPLogText(text string) string {
	text = observability.RedactText(text, mcpLogRedaction)
	if len(text) <= mcpLogPayloadMaxBytes {
		return text
	}
	b := []byte(text)[:mcpLogPayloadMaxBytes]
	for !utf8.Valid(b) && len(b) > 0 {
		b = b[:len(b)-1]
	}
	return strings.TrimSpace(string(b)) + "…[truncated]"
}
