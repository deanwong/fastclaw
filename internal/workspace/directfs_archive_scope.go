package workspace

func (s *DirectFSStore) LocalScopeDir(agentID, projectID, sessionID string) (string, bool) {
	if s == nil || agentID == "" {
		return "", false
	}
	root, err := s.scopeRoot(agentID, projectID, sessionID)
	if err != nil {
		return "", false
	}
	return root, true
}

func (s *DirectFSStore) SessionScopeDir(agentID, projectID, sessionID string) (string, bool) {
	if s == nil || agentID == "" || sessionID == "" {
		return "", false
	}
	root, err := s.scopeRoot(agentID, projectID, sessionID)
	if err != nil {
		return "", false
	}
	return root, true
}

var (
	_ LocalScoper   = (*DirectFSStore)(nil)
	_ SessionScoper = (*DirectFSStore)(nil)
)
