package setup

import "testing"

func TestWorkspaceScopeFromAggregatePath(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		projectID   string
		sessionID   string
		logicalPath string
	}{
		{
			name:        "session",
			path:        "sessions/s-1/todo.md",
			sessionID:   "s-1",
			logicalPath: "todo.md",
		},
		{
			name:        "project session",
			path:        "projects/p-1/s-1/testing-02.md",
			projectID:   "p-1",
			sessionID:   "s-1",
			logicalPath: "testing-02.md",
		},
		{
			name:        "project root",
			path:        "projects/p-1/shared.md",
			projectID:   "p-1",
			logicalPath: "shared.md",
		},
		{
			name:        "agent root",
			path:        "notes/root.md",
			logicalPath: "notes/root.md",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectID, sessionID, logicalPath := workspaceScopeFromAggregatePath(tt.path)
			if projectID != tt.projectID || sessionID != tt.sessionID || logicalPath != tt.logicalPath {
				t.Fatalf("scope = (%q, %q, %q), want (%q, %q, %q)",
					projectID, sessionID, logicalPath, tt.projectID, tt.sessionID, tt.logicalPath)
			}
		})
	}
}
