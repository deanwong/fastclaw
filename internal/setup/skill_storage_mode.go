package setup

import "github.com/fastclaw-ai/fastclaw/internal/workspace"

func (s *Server) usesSharedHomeSkills() bool {
	if s == nil {
		return false
	}
	return workspace.UsesSharedHomeSkills(s.workspaceStore)
}

func (s *Server) usesWorkspaceSkillBundles() bool {
	return s != nil && s.workspaceStore != nil && !s.usesSharedHomeSkills()
}
