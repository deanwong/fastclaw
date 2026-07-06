package setup

import (
	"context"
	"errors"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

const archivedChatSessionMessage = "This session has been archived. Restore it before continuing the conversation."

type chatSessionArchiveState struct {
	Archived bool
	Message  string
	Reason   string
}

func (s *Server) chatSessionArchiveState(ctx context.Context, userID, agentID, sessionID string) (chatSessionArchiveState, error) {
	if s.dataStore == nil || userID == "" || agentID == "" || sessionID == "" {
		return chatSessionArchiveState{}, nil
	}
	rec, err := s.dataStore.GetSessionArchive(ctx, userID, agentID, sessionID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return chatSessionArchiveState{}, nil
		}
		return chatSessionArchiveState{}, err
	}
	if rec.ArchiveStatus != store.SessionArchiveStatusArchived {
		return chatSessionArchiveState{}, nil
	}
	return chatSessionArchiveState{
		Archived: true,
		Message:  archivedChatSessionMessage,
		Reason:   "session_archived",
	}, nil
}

func (s *Server) blockArchivedChatSession(ctx context.Context, userID, agentID, sessionID string) (chatSessionArchiveState, bool, error) {
	state, err := s.chatSessionArchiveState(ctx, userID, agentID, sessionID)
	if err != nil || !state.Archived {
		return state, false, err
	}
	logx.Info(ctx, "archived chat session blocked",
		"user", userID,
		"agent", agentID,
		"session", sessionID,
		"reason", state.Reason)
	return state, true, nil
}
