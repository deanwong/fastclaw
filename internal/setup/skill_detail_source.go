package setup

import "strings"

func normalizeSkillDetailSource(source, repo string) (string, string) {
	source = strings.TrimSpace(source)
	repo = strings.TrimSpace(repo)
	switch source {
	case "", "auto", "skillssh", "skills.sh":
		return source, repo
	}
	if repo == "" && looksLikeSkillsShRepoSource(source) {
		return "skills.sh", source
	}
	return source, repo
}

func looksLikeSkillsShRepoSource(source string) bool {
	if strings.Contains(source, "://") || strings.ContainsAny(source, " \t\r\n") {
		return false
	}
	parts := strings.Split(source, "/")
	return len(parts) >= 2 && parts[0] != "" && parts[1] != ""
}
