package skills

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractSkillHubZipToDirStripsCommonTopLevel(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("bundle/SKILL.md")
	if err != nil {
		t.Fatalf("Create SKILL.md: %v", err)
	}
	if _, err := w.Write([]byte("# Demo\n")); err != nil {
		t.Fatalf("Write SKILL.md: %v", err)
	}
	w, err = zw.Create("bundle/scripts/run.sh")
	if err != nil {
		t.Fatalf("Create script: %v", err)
	}
	if _, err := w.Write([]byte("echo ok\n")); err != nil {
		t.Fatalf("Write script: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("Close zip: %v", err)
	}

	dest := filepath.Join(t.TempDir(), "demo")
	n, err := extractSkillHubZipToDir(buf.Bytes(), dest)
	if err != nil {
		t.Fatalf("extractSkillHubZipToDir: %v", err)
	}
	if n != 2 {
		t.Fatalf("files written = %d, want 2", n)
	}
	if _, err := os.Stat(filepath.Join(dest, "SKILL.md")); err != nil {
		t.Fatalf("SKILL.md not at skill root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "scripts", "run.sh")); err != nil {
		t.Fatalf("script not extracted: %v", err)
	}
}

func TestNormalizeSkillHubResultKeepsOriginalIDAndSafeSkillID(t *testing.T) {
	got := normalizeSkillHubResult(SkillHubResult{
		SkillName:     "@ht-skills/weather-skill",
		DisplayName:   "天气技能",
		DescriptionCn: "查询天气",
		DownloadCount: 12,
	})
	if got.ID != "@ht-skills/weather-skill" {
		t.Fatalf("ID = %q", got.ID)
	}
	if got.SkillID != "ht-skills__weather-skill" {
		t.Fatalf("SkillID = %q", got.SkillID)
	}
	if got.Name != "天气技能" || got.Description != "查询天气" || got.Installs != 12 {
		t.Fatalf("unexpected normalized result: %+v", got)
	}
}

func TestNewSkillHubJSONRequestSendsWorkcodeHeaderOnly(t *testing.T) {
	req, err := newSkillHubJSONRequest(
		context.Background(),
		http.MethodPost,
		skillHubSearchPath,
		nil,
		map[string]any{"keyword": "天气"},
		"W12345",
	)
	if err != nil {
		t.Fatalf("newSkillHubJSONRequest: %v", err)
	}
	if got := req.Header.Get(skillHubUserIDHeader); got != "W12345" {
		t.Fatalf("%s header = %q, want W12345", skillHubUserIDHeader, got)
	}
	if got := req.URL.Query().Get("userId"); got != "" {
		t.Fatalf("query userId = %q, want empty", got)
	}
	var body map[string]any
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if _, ok := body["userId"]; ok {
		t.Fatalf("body should not contain userId: %#v", body)
	}
	if got := body["keyword"]; got != "天气" {
		t.Fatalf("keyword = %v, want 天气", got)
	}
	if _, ok := body["request"]; ok {
		t.Fatalf("search body should not wrap SkillListRequest in request: %#v", body)
	}
}

func TestSkillHubDetailRequestUsesVersionQueryAndWorkcodeHeader(t *testing.T) {
	q := url.Values{}
	q.Set("version", "1.2.3")
	req, err := newSkillHubJSONRequest(
		context.Background(),
		http.MethodGet,
		skillHubDetailPath+"/"+url.PathEscape("@ht-skills/weather-skill"),
		q,
		nil,
		"W12345",
	)
	if err != nil {
		t.Fatalf("newSkillHubJSONRequest: %v", err)
	}
	if got := req.Header.Get(skillHubUserIDHeader); got != "W12345" {
		t.Fatalf("%s header = %q, want W12345", skillHubUserIDHeader, got)
	}
	if got := req.URL.Query().Get("version"); got != "1.2.3" {
		t.Fatalf("version query = %q, want 1.2.3", got)
	}
	if got := req.URL.Query().Get("userId"); got != "" {
		t.Fatalf("query userId = %q, want empty", got)
	}
	if req.Body != nil {
		t.Fatalf("detail request should not have body")
	}
}

func TestSkillHubDownloadRequestBodyIncludesClientID(t *testing.T) {
	body := skillHubDownloadRequestBody()
	if _, ok := body["requestBody"]; ok {
		t.Fatalf("download body should not wrap SkillDownloadRequest in requestBody: %#v", body)
	}
	if got := body["clientId"]; got != skillHubClientID {
		t.Fatalf("clientId = %v, want %s", got, skillHubClientID)
	}
}
