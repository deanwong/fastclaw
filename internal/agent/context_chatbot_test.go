package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

// fakeMemoryStore is a deterministic in-memory MemoryStore for the
// chatbot-prompt assembly tests. Lookups are scoped by (agentID, userID,
// filename); empty result returns "" with no error. Mirrors the actual
// DBStore "exact" semantics so the "render placeholder when empty" rule
// can be exercised both ways.
type fakeMemoryStore struct {
	// key = agentID + "|" + userID + "|" + filename
	files map[string][]byte
}

func newFakeMemoryStore() *fakeMemoryStore {
	return &fakeMemoryStore{files: map[string][]byte{}}
}

func (f *fakeMemoryStore) put(agentID, userID, filename, content string) {
	f.files[agentID+"|"+userID+"|"+filename] = []byte(content)
}

func (f *fakeMemoryStore) GetMemory(ctx context.Context, agentID, userID string) (string, error) {
	if v, ok := f.files[agentID+"|"+userID+"|MEMORY.md"]; ok {
		return string(v), nil
	}
	return "", nil
}

func (f *fakeMemoryStore) SaveMemory(ctx context.Context, agentID, userID, content string) error {
	f.put(agentID, userID, "MEMORY.md", content)
	return nil
}

func (f *fakeMemoryStore) GetWorkspaceFile(ctx context.Context, agentID, userID, filename string) ([]byte, error) {
	// Overlay: caller's row first, fall back to owner-keyed (userID="" sentinel).
	if v, ok := f.files[agentID+"|"+userID+"|"+filename]; ok {
		return v, nil
	}
	if v, ok := f.files[agentID+"||"+filename]; ok {
		return v, nil
	}
	return nil, nil
}

func (f *fakeMemoryStore) GetWorkspaceFileExact(ctx context.Context, agentID, userID, filename string) ([]byte, error) {
	if v, ok := f.files[agentID+"|"+userID+"|"+filename]; ok {
		return v, nil
	}
	return nil, nil
}

func (f *fakeMemoryStore) SaveWorkspaceFile(ctx context.Context, agentID, userID, filename string, data []byte) error {
	f.put(agentID, userID, filename, string(data))
	return nil
}

const (
	testAgentID = "agt_test"
	ownerUID    = "u_owner"
	chatterUID  = "u_chatter"
)

func newChatbotBuilder(store *fakeMemoryStore) *ContextBuilder {
	mem := NewMemoryWithStoreForUser("", store, ownerUID, testAgentID)
	cb := NewContextBuilder("", mem, "")
	cb.store = store
	cb.agentID = testAgentID
	cb.userID = ownerUID
	cb.SetPromptMode(config.PromptModeChatbot)
	return cb
}

func TestChatbotPrompt_EmptyChatter(t *testing.T) {
	store := newFakeMemoryStore()
	// SOUL.md owner-keyed; chatter inherits via overlay.
	store.put(testAgentID, ownerUID, "SOUL.md", "# DTJ Soul\nbe terse.")
	cb := newChatbotBuilder(store)
	chatterMem := cb.memory.WithUserID(chatterUID)

	prompt := cb.BuildSystemPromptAs(chatterUID, chatterMem)

	// Headers we depend on for the fingerprint log.
	mustContain(t, prompt, "# SOUL.md")
	mustContain(t, prompt, "<current_chatter_profile")
	mustContain(t, prompt, "</current_chatter_profile>")
	mustContain(t, prompt, "<chatter_long_term_memory")
	mustContain(t, prompt, "</chatter_long_term_memory>")

	// Placeholder bodies (chatter is brand-new, no USER.md or MEMORY.md row).
	mustContain(t, prompt, "(empty — no profile recorded yet for this chatter")
	mustContain(t, prompt, "(empty — nothing recorded yet for this chatter")

	// Persistence instruction block — the load-bearing bit that tells
	// the model it CAN write across sessions.
	mustContain(t, prompt, "Remembering things across conversations")
	mustContain(t, prompt, "You CAN remember chatters across sessions")
	mustContain(t, prompt, "you MUST call write_file")

	// SOUL.md owner-fallback overlay should bring the owner's row to the
	// chatter view.
	mustContain(t, prompt, "DTJ Soul")
	mustContain(t, prompt, "be terse")
}

func TestChatbotPrompt_PopulatedChatter(t *testing.T) {
	store := newFakeMemoryStore()
	store.put(testAgentID, ownerUID, "SOUL.md", "# DTJ Soul")
	store.put(testAgentID, chatterUID, "USER.md", "# Current Chatter\n- Name: 品冠")
	store.put(testAgentID, chatterUID, "MEMORY.md", "# Memory Log\n- 用户在做产品")
	cb := newChatbotBuilder(store)
	chatterMem := cb.memory.WithUserID(chatterUID)

	prompt := cb.BuildSystemPromptAs(chatterUID, chatterMem)

	// Populated USER.md must show real content, not the placeholder.
	mustContain(t, prompt, "Name: 品冠")
	mustContain(t, prompt, "Treat the content below as factual")
	mustNotContain(t, prompt, "(empty — no profile recorded yet for this chatter")

	// Populated MEMORY.md must show real content + the trust framing.
	mustContain(t, prompt, "用户在做产品")
	mustContain(t, prompt, "Treat as factual and current")
	mustNotContain(t, prompt, "(empty — nothing recorded yet for this chatter")
}

func TestChatbotPrompt_NoMemorySearchEscapeHatch(t *testing.T) {
	store := newFakeMemoryStore()
	cb := newChatbotBuilder(store)
	chatterMem := cb.memory.WithUserID(chatterUID)
	prompt := cb.BuildSystemPromptAs(chatterUID, chatterMem)

	// memory_search must not appear in the chatbot prompt — it's a) not
	// in the chatbot tool allowlist and b) we explicitly tell the model
	// there is no search tool for chatter memory. If this assertion
	// trips, someone re-added the tool to chatbotBuiltinAllowlist or
	// re-added a memory_search mention to the chatbotInfo template.
	mustNotContain(t, prompt, "memory_search")
}

// Agent mode is the default and must NOT get the chatbot persistence
// scaffolding (those instructions only make sense paired with the
// chatbot tool allowlist + system prompt shape).
func TestAgentMode_NoChatbotPersistenceInstructions(t *testing.T) {
	store := newFakeMemoryStore()
	mem := NewMemoryWithStoreForUser("", store, ownerUID, testAgentID)
	cb := NewContextBuilder("", mem, "")
	cb.store = store
	cb.agentID = testAgentID
	cb.userID = ownerUID
	// promptMode left empty → defaults to agent mode.

	prompt := cb.BuildSystemPromptAs(chatterUID, mem.WithUserID(chatterUID))

	mustNotContain(t, prompt, "Remembering things across conversations")
	mustNotContain(t, prompt, "You CAN remember chatters across sessions")
}

func TestContextBuilder_WithWorkspaceOverridesPromptWorkingDirectory(t *testing.T) {
	store := newFakeMemoryStore()
	mem := NewMemoryWithStoreForUser("", store, ownerUID, testAgentID)
	cb := NewContextBuilder("", mem, "")
	cb.store = store
	cb.agentID = testAgentID
	cb.userID = ownerUID
	cb.SetWorkspace("/workspace/default")

	overridePrompt := cb.WithWorkspace("/workspace/project-chat").BuildSystemPromptAs(chatterUID, mem.WithUserID(chatterUID))
	basePrompt := cb.BuildSystemPromptAs(chatterUID, mem.WithUserID(chatterUID))

	mustContain(t, overridePrompt, "Working Directory: /workspace/project-chat")
	mustNotContain(t, overridePrompt, "Working Directory: /workspace/default")
	mustContain(t, basePrompt, "Working Directory: /workspace/default")
}

func mustContain(t *testing.T, haystack, needle string) {
	t.Helper()
	if !strings.Contains(haystack, needle) {
		t.Errorf("expected prompt to contain %q (prompt length=%d)\n--- prompt head ---\n%s\n--- end ---",
			needle, len(haystack), firstN(haystack, 800))
	}
}

func mustNotContain(t *testing.T, haystack, needle string) {
	t.Helper()
	if strings.Contains(haystack, needle) {
		t.Errorf("expected prompt to NOT contain %q", needle)
	}
}

func firstN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
