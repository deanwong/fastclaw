package workspace

import (
	"context"
	"database/sql"
)

func (s *FileService) ensureMoveDestinationEmpty(ctx context.Context, tx *sql.Tx, scope ScopeRef) error {
	var destCount int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM workspace_files WHERE agent_id = `+s.catalog.ph(1)+` AND scope_kind = `+s.catalog.ph(2)+` AND project_id = `+s.catalog.ph(3)+`
		  AND session_id = `+s.catalog.ph(4)+` AND deleted_at IS NULL`,
		scope.AgentID, string(scope.Kind), scope.ProjectID, scope.SessionID).Scan(&destCount); err != nil {
		return err
	}
	if destCount > 0 {
		return ErrMoveDestinationExists
	}
	return nil
}
