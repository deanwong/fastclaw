package setup

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/skills"
)

func TestNormalizeSkillDetailSourceTreatsRepoSourceAsSkillsSh(t *testing.T) {
	source, repo := normalizeSkillDetailSource("owner/repo", "")
	if source != "skills.sh" || repo != "owner/repo" {
		t.Fatalf("source, repo = %q, %q; want skills.sh, owner/repo", source, repo)
	}
}

func TestNormalizeSkillDetailSourceKeepsSkillHubSource(t *testing.T) {
	source, repo := normalizeSkillDetailSource("skillhub", "")
	if source != "skillhub" || repo != "" {
		t.Fatalf("source, repo = %q, %q; want skillhub, empty repo", source, repo)
	}
}

func TestHandleSkillDetailAcceptsRepoShapedSourceInInternetMode(t *testing.T) {
	t.Setenv("FASTCLAW_SKILL_REGISTRY", "internet")
	origSearch := searchSkillsSh
	searchSkillsSh = func(query string) ([]skills.SkillsShResult, error) {
		if query != "pdf" {
			t.Fatalf("query = %q, want pdf", query)
		}
		return []skills.SkillsShResult{
			{ID: "owner/repo/pdf", SkillID: "pdf", Name: "PDF", Source: "owner/repo", Installs: 7},
		}, nil
	}
	defer func() { searchSkillsSh = origSearch }()

	req := httptest.NewRequest(http.MethodGet, "/api/skills/detail?source=owner/repo&id=owner/repo/pdf&skillId=pdf", nil)
	rr := httptest.NewRecorder()
	NewServer(0).handleSkillDetail(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Source string                `json:"source"`
		Skill  skills.SkillHubResult `json:"skill"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Source != "skillssh" || resp.Skill.Source != "owner/repo" {
		t.Fatalf("response = %+v, want skillssh detail from owner/repo", resp)
	}
}
