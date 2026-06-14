// Package workspace implements the catalog-backed workspace runtime used for
// agent-generated artifacts (generated PDFs/images/audio, downloaded files,
// intermediate data, ...).
//
// Metadata lives in SQL via the catalog; file bytes live in a BlobStore
// backend (local disk or S3-compatible object storage); runtime-visible trees
// are materialized from catalog state.
//
// Keep this package free of runtime deps on tools/handlers so sandbox code
// and agent code can share the same Store without pulling each other in.
package workspace

import (
	"context"
	"errors"
	"io"
	"time"
)

// Store is the catalog-backed workspace facade used by the rest of the
// application. Implementations MUST be concurrency-safe — two pods may hit the
// same key at once.
//
// Paths are agent-relative logical or materialized paths (e.g. "report.pdf",
// "images/cover.png", or for project chat views "session-id/report.pdf").
// Absolute paths are never passed in.
type Store interface {
	Put(ctx context.Context, agentID, projectID, sessionID, path string, r io.Reader, size int64, contentType string) error

	Get(ctx context.Context, agentID, projectID, sessionID, path string) (io.ReadCloser, error)

	Stat(ctx context.Context, agentID, projectID, sessionID, path string) (*ObjectInfo, error)

	List(ctx context.Context, agentID, projectID, sessionID string) ([]ObjectInfo, error)

	Delete(ctx context.Context, agentID, projectID, sessionID, path string) error

	// Move relocates a session's entire workspace from one (project,
	// session) scope to another. Used when a chat is dragged in or out
	// of a project: the session_id stays the same, only the projectID
	// changes (one of fromProjectID / toProjectID is "" for loose).
	// Implementations MUST refuse to overwrite a non-empty destination —
	// returning ErrMoveDestinationExists — so a slip can't merge two
	// chats' files. fromSessionID and toSessionID are usually equal
	// but kept as separate args in case a future caller wants to
	// rename the session at the same time. No-op if the source scope
	// has no objects.
	Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error

	SignedURL(ctx context.Context, agentID, projectID, sessionID, path string, ttl time.Duration) (string, error)
}

// MaterializedStore is implemented by stores that can provide a fully
// materialized local workspace tree for a runtime view.
type MaterializedStore interface {
	MaterializeScope(ctx context.Context, agentID, projectID, sessionID string) (root string, revision int64, err error)
}

// ObjectInfo describes one stored object. Fields not known by a particular
// backend are zero.
type ObjectInfo struct {
	Path        string    // agent-relative
	Size        int64     // bytes, -1 when unknown
	ContentType string    // e.g. "image/png"
	ModTime     time.Time // UTC
}

// Common errors. Implementations should wrap these with fmt.Errorf("%w: ...")
// when adding context, so callers can still errors.Is() match.
var (
	ErrNotFound              = errors.New("workspace: object not found")
	ErrSignedURLUnsupported  = errors.New("workspace: signed URLs not supported by this backend")
	ErrMoveDestinationExists = errors.New("workspace: move destination already exists")
)
