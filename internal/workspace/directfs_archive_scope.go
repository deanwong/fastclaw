package workspace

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

var _ SessionScoper = (*DirectFSStore)(nil)
