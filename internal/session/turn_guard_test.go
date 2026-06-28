package session

import (
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

func TestAppendForTurnRejectsTerminalTurn(t *testing.T) {
	s := &Session{}
	s.SetTurnID("turn-1")
	s.BeginTurn()
	s.MarkTerminal("turn-1")

	if ok := s.AppendForTurn("turn-1", provider.Message{Role: "assistant", Content: "late"}); ok {
		t.Fatal("AppendForTurn should reject terminal turn")
	}
	if got := s.GetMessages(); len(got) != 0 {
		t.Fatalf("messages = %v, want none", got)
	}
}

func TestAppendRejectsTerminalTurn(t *testing.T) {
	s := &Session{}
	s.SetTurnID("turn-1")
	s.BeginTurn()
	s.MarkTerminal("turn-1")

	s.Append(provider.Message{Role: "assistant", Content: "late"})

	if got := s.GetMessages(); len(got) != 0 {
		t.Fatalf("messages = %v, want none", got)
	}
}

func TestAppendForTurnRejectsStaleTurn(t *testing.T) {
	s := &Session{}
	s.SetTurnID("turn-1")
	s.BeginTurn()
	s.SetTurnID("turn-2")
	s.BeginTurn()

	if ok := s.AppendForTurn("turn-1", provider.Message{Role: "assistant", Content: "late"}); ok {
		t.Fatal("AppendForTurn should reject stale turn")
	}
	if got := s.GetMessages(); len(got) != 0 {
		t.Fatalf("messages = %v, want none", got)
	}
}

func TestBeginTurnResetsTerminalStateForNewTurn(t *testing.T) {
	s := &Session{}
	s.SetTurnID("turn-1")
	s.BeginTurn()
	s.MarkTerminal("turn-1")
	s.SetTurnID("turn-2")
	s.BeginTurn()

	if ok := s.AppendForTurn("turn-2", provider.Message{Role: "assistant", Content: "ok"}); !ok {
		t.Fatal("AppendForTurn should accept the new active turn")
	}
	got := s.GetMessages()
	if len(got) != 1 || got[0].Content != "ok" {
		t.Fatalf("messages = %v, want new turn message", got)
	}
}
