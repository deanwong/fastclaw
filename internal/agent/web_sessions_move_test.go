package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestSessionPrivateLogicalPath(t *testing.T) {
	const session = "s-1783171404175-bex7vy"
	cases := []struct {
		name        string
		fromProject string
		storePath   string
		wantLogical string
		wantOK      bool
	}{
		{"loose source keeps bare path", "", "main.cpp", "main.cpp", true},
		{"loose source empty path skipped", "", "", "", false},
		{"project source private file peeled", "p1", session + "/main.cpp", "main.cpp", true},
		{"project source nested private file", "p1", session + "/src/util.cpp", "src/util.cpp", true},
		{"project source root file skipped", "p1", "shared.txt", "", false},
		{"project source bare session dir skipped", "p1", session, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := sessionPrivateLogicalPath(tc.fromProject, session, tc.storePath)
			if got != tc.wantLogical || ok != tc.wantOK {
				t.Fatalf("sessionPrivateLogicalPath(%q,_,%q) = (%q,%v), want (%q,%v)",
					tc.fromProject, tc.storePath, got, ok, tc.wantLogical, tc.wantOK)
			}
		})
	}
}

// A loose session merged into a shared project must land its files at the
// project root (no phantom session subdir), so listProjectRoot surfaces
// them instead of hiding a marker-bearing session dir.
func TestMoveSessionFilesToScopeMergesLooseSessionIntoProjectRoot(t *testing.T) {
	ctx := context.Background()
	ws := newDirectFSStoreForTest(t)
	const (
		agentID = "agt-1"
		session = "s-abc"
		project = "proj-1"
	)
	ag := &Agent{name: agentID, agentID: agentID, workspaceStore: ws}
	putStoreObject(t, ctx, ws, agentID, "", session, "main.cpp", "int main(){}")
	putStoreObject(t, ctx, ws, agentID, "", session, "src/util.cpp", "util")

	if err := ag.moveSessionFilesToScope(ctx, "", session, project, ""); err != nil {
		t.Fatalf("moveSessionFilesToScope: %v", err)
	}

	// Files now live at the project root, listable via the project view.
	root, err := ws.List(ctx, agentID, project, "")
	if err != nil {
		t.Fatalf("List project root: %v", err)
	}
	got := map[string]bool{}
	for _, f := range root {
		got[f.Path] = true
	}
	for _, want := range []string{"main.cpp", "src/util.cpp"} {
		if !got[want] {
			t.Fatalf("project root missing %q; got %v", want, got)
		}
	}
	// Source loose session is drained.
	loose, err := ws.List(ctx, agentID, "", session)
	if err != nil {
		t.Fatalf("List loose session: %v", err)
	}
	if len(loose) != 0 {
		t.Fatalf("loose session still has files: %v", loose)
	}
}

func newDirectFSStoreForTest(t *testing.T) *workspace.DirectFSStore {
	t.Helper()
	ws, err := workspace.NewDirectFSStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	return ws
}

func putStoreObject(t *testing.T, ctx context.Context, ws workspace.Store, agentID, projectID, sessionID, p, body string) {
	t.Helper()
	if err := ws.Put(ctx, agentID, projectID, sessionID, p, strings.NewReader(body), int64(len(body)), "text/plain"); err != nil {
		t.Fatalf("Put %q: %v", p, err)
	}
}
