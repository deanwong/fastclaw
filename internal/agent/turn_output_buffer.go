package agent

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	defaultTurnOutputBufferMaxBytes = 64 * 1024
	turnOutputBufferMaxBytesEnv     = "FASTCLAW_TURN_OUTPUT_BUFFER_MAX_BYTES"
)

type turnOutputBufferKey struct{}

type turnOutputBuffer struct {
	mu        sync.Mutex
	maxBytes  int
	content   strings.Builder
	truncated bool
	hasDeltas bool
}

func newTurnOutputBuffer(maxBytes int) *turnOutputBuffer {
	return &turnOutputBuffer{maxBytes: maxBytes}
}

func turnOutputBufferMaxBytesFromEnv() int {
	raw := strings.TrimSpace(os.Getenv(turnOutputBufferMaxBytesEnv))
	if raw == "" {
		return defaultTurnOutputBufferMaxBytes
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return defaultTurnOutputBufferMaxBytes
	}
	return n
}

func contextWithTurnOutputBuffer(ctx context.Context, maxBytes int) context.Context {
	return context.WithValue(ctx, turnOutputBufferKey{}, newTurnOutputBuffer(maxBytes))
}

func turnOutputBufferFromContext(ctx context.Context) *turnOutputBuffer {
	buf, _ := ctx.Value(turnOutputBufferKey{}).(*turnOutputBuffer)
	return buf
}

func appendTurnOutput(ctx context.Context, content string) {
	if buf := turnOutputBufferFromContext(ctx); buf != nil {
		buf.Append(content)
	}
}

func appendTurnOutputContent(ctx context.Context, content string) {
	if buf := turnOutputBufferFromContext(ctx); buf != nil {
		buf.AppendContent(content)
	}
}

func turnOutputSnapshot(ctx context.Context) (string, bool) {
	if buf := turnOutputBufferFromContext(ctx); buf != nil {
		return buf.Snapshot()
	}
	return "", false
}

func resetTurnOutput(ctx context.Context) {
	if buf := turnOutputBufferFromContext(ctx); buf != nil {
		buf.Reset()
	}
}

func (b *turnOutputBuffer) Append(content string) {
	if b == nil || content == "" || b.maxBytes <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.hasDeltas = true
	b.appendLocked(content)
}

func (b *turnOutputBuffer) AppendContent(content string) {
	if b == nil || content == "" || b.maxBytes <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.hasDeltas {
		b.hasDeltas = false
		return
	}
	existing := b.content.String()
	if existing == content {
		return
	}
	if existing != "" && strings.HasSuffix(existing, content) {
		return
	}
	b.appendLocked(content)
}

func (b *turnOutputBuffer) appendLocked(content string) {
	remaining := b.maxBytes - b.content.Len()
	if remaining <= 0 {
		b.truncated = true
		return
	}
	if len(content) <= remaining {
		b.content.WriteString(content)
		return
	}
	b.content.WriteString(truncateUTF8(content, remaining))
	b.truncated = true
}

func (b *turnOutputBuffer) Snapshot() (string, bool) {
	if b == nil {
		return "", false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.content.String(), b.truncated
}

func (b *turnOutputBuffer) Reset() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.content.Reset()
	b.truncated = false
	b.hasDeltas = false
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.ValidString(s[:maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}
