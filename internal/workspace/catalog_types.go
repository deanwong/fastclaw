package workspace

import "time"

type ScopeKind string

const (
	ScopeKindAgentRoot    ScopeKind = "agent_root"
	ScopeKindSession      ScopeKind = "session"
	ScopeKindProjectRoot  ScopeKind = "project_root"
	ScopeKindProjectSession ScopeKind = "project_session"
	ScopeKindProjectTree  ScopeKind = "project_tree"
	ScopeKindAgentTree    ScopeKind = "agent_tree"
)

type ViewKind string

const (
	ViewKindSession     ViewKind = "session_view"
	ViewKindProjectTree ViewKind = "project_tree_view"
	ViewKindAgentTree   ViewKind = "agent_tree_view"
)

type EventType string

const (
	EventTypeUpsert EventType = "upsert"
	EventTypeDelete EventType = "delete"
	EventTypeRename EventType = "rename"
	EventTypeMove   EventType = "move"
)

type ScopeRef struct {
	Kind      ScopeKind
	AgentID   string
	ProjectID string
	SessionID string
}

type ViewRef struct {
	Kind      ViewKind
	AgentID   string
	ProjectID string
	SessionID string
}

type FileRecord struct {
	ID               string
	AgentID          string
	ScopeKind        ScopeKind
	ProjectID        string
	SessionID        string
	LogicalPath      string
	DisplayName      string
	CurrentVersionID string
	SizeBytes        int64
	ContentType      string
	SHA256           string
	UpdatedAt        time.Time
	CreatedAt        time.Time
	DeletedAt        *time.Time
}

type FileVersionRecord struct {
	ID          string
	FileID      string
	VersionNo   int64
	BlobID      string
	SizeBytes   int64
	ContentType string
	SHA256      string
	ETag        string
	CreatedAt   time.Time
}

type BlobRecord struct {
	ID         string
	StorageKey string
	SizeBytes  int64
	SHA256     string
	ETag       string
	CreatedAt  time.Time
}

type HeadRecord struct {
	ScopeRef
	Revision  int64
	UpdatedAt time.Time
}

type ScopeEventRecord struct {
	ScopeRef
	Revision   int64
	FileID     string
	EventType  EventType
	OccurredAt time.Time
}

type SnapshotRecord struct {
	ViewRef
	Revision   int64
	StorageKey string
	SizeBytes  int64
	CreatedAt  time.Time
}

type FileDeltaEvent struct {
	ScopeEventRecord
	File *FileRecord
}
