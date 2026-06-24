package sandbox

import "testing"

func TestShouldSkipWorkspaceSnapshotPath(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{path: "node_modules/pkg/index.js", want: true},
		{path: "nested/node_modules/pkg/index.js", want: true},
		{path: ".next/cache/file", want: true},
		{path: ".git/config", want: false},
		{path: ".yarn/cache/pkg.zip", want: true},
		{path: "/workspace/node_modules/pkg/index.js", want: true},
		{path: `nested\node_modules\pkg\index.js`, want: true},
		{path: "src/index.ts", want: false},
		{path: "dist/app.js", want: false},
		{path: "build/output.js", want: false},
		{path: ".yarn/releases/yarn.cjs", want: false},
	}

	for _, tt := range tests {
		if got := shouldSkipWorkspaceSnapshotPath(tt.path); got != tt.want {
			t.Fatalf("shouldSkipWorkspaceSnapshotPath(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}
