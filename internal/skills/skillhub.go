package skills

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

const (
	defaultSkillHubBaseURL = "http://talentshub-dev.sit.saas.htsc"
	skillHubSearchPath     = "/ai_skillhub_service/api/v1/market/skills"
	skillHubDetailPath     = "/ai_skillhub_service/api/v1/market/skills"
	skillHubDownloadPath   = "/ai_skillhub_service/api/v1/skills/download"

	skillHubDefaultEnv      = "all"
	skillHubDefaultPage     = 1
	skillHubDefaultPageSize = 20
	skillHubDefaultSort     = "downloads"
	skillHubDefaultOrder    = "desc"
	skillHubSource          = "skillhub"
	skillHubUserIDHeader    = "X-User-Id"
	skillHubClientID        = "FASTCLAW"
)

type SkillHubResult struct {
	ID                          string `json:"id"`
	SkillID                     string `json:"skillId"`
	Name                        string `json:"name"`
	Title                       string `json:"title,omitempty"`
	InstallName                 string `json:"installName,omitempty"`
	Source                      string `json:"source"`
	Registry                    string `json:"registry,omitempty"`
	Channel                     string `json:"channel,omitempty"`
	Installs                    int    `json:"installs"`
	DownloadCount               int    `json:"downloadCount,omitempty"`
	Version                     string `json:"version,omitempty"`
	LatestVersion               string `json:"latestVersion,omitempty"`
	Description                 string `json:"description,omitempty"`
	DescriptionCn               string `json:"descriptionCn,omitempty"`
	Readme                      string `json:"readme,omitempty"`
	SkillName                   string `json:"skillName,omitempty"`
	SkillNameCn                 string `json:"skillNameCn,omitempty"`
	DisplayName                 string `json:"displayName,omitempty"`
	Category                    string `json:"category,omitempty"`
	SecondCategory              string `json:"secondCategory,omitempty"`
	Tags                        any    `json:"tags,omitempty"`
	Owner                       string `json:"owner,omitempty"`
	OwnerName                   string `json:"ownerName,omitempty"`
	BusinessOwnerID             string `json:"businessOwnerId,omitempty"`
	BusinessOwnerName           string `json:"businessOwnerName,omitempty"`
	Author                      string `json:"author,omitempty"`
	License                     string `json:"license,omitempty"`
	Dependencies                any    `json:"dependencies,omitempty"`
	EnvVars                     any    `json:"envVars,omitempty"`
	Files                       any    `json:"files,omitempty"`
	Checksum                    string `json:"checksum,omitempty"`
	DownloadURL                 string `json:"downloadUrl,omitempty"`
	Status                      string `json:"status,omitempty"`
	Permission                  *SkillPermission `json:"permission,omitempty"`
	PermissionApplicationStatus int    `json:"permissionApplicationStatus,omitempty"`
	CreatedAt                   string `json:"createdAt,omitempty"`
	UpdatedAt                   string `json:"updatedAt,omitempty"`
	LastUpdated                 string `json:"lastUpdated,omitempty"`
	PublishedAt                 string `json:"publishedAt,omitempty"`
	Type                        any    `json:"type,omitempty"`
	Versions                    any    `json:"versions,omitempty"`
}

type SkillPermission struct {
	Role        string `json:"role,omitempty"`
	GrantedAt   string `json:"grantedAt,omitempty"`
	GrantedBy   string `json:"grantedBy,omitempty"`
	GrantedByName string `json:"grantedByName,omitempty"`
}

type skillHubAPIResponse[T any] struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    T      `json:"data"`
	Success bool   `json:"success"`
}

func SearchSkillHub(ctx context.Context, query, workcode string) ([]SkillHubResult, error) {
	workcode = strings.TrimSpace(workcode)
	if workcode == "" {
		return nil, fmt.Errorf("skillhub userId required")
	}
	body := map[string]any{
		"keyword":  strings.TrimSpace(query),
		"env":      skillHubDefaultEnv,
		"page":     skillHubDefaultPage,
		"pageSize": skillHubDefaultPageSize,
		"sort":     skillHubDefaultSort,
		"order":    skillHubDefaultOrder,
	}
	req, err := newSkillHubJSONRequest(ctx, http.MethodPost, skillHubSearchPath, nil, body, workcode)
	if err != nil {
		return nil, err
	}
	resp, err := defaultHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("skillhub search: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("skillhub search HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var out skillHubAPIResponse[[]SkillHubResult]
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode skillhub search: %w", err)
	}
	if !skillHubOK(out.Code, out.Success) {
		return nil, fmt.Errorf("skillhub search failed: %s", out.Message)
	}
	results := out.Data
	for i := range results {
		results[i] = normalizeSkillHubResult(results[i])
	}
	return results, nil
}

func InstallFromSkillHub(ctx context.Context, name, version, workcode, targetDir string) (*Result, error) {
	name = strings.TrimSpace(name)
	workcode = strings.TrimSpace(workcode)
	if name == "" {
		return nil, fmt.Errorf("skill name required")
	}
	if workcode == "" {
		return nil, fmt.Errorf("skillhub userId required")
	}
	if strings.TrimSpace(version) == "" {
		detail, err := SkillHubDetail(ctx, name, "", workcode)
		if err != nil {
			return nil, err
		}
		version = firstNonEmpty(detail.LatestVersion, detail.Version)
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return nil, fmt.Errorf("skillhub has no published version for %q", name)
	}
	zipData, err := DownloadSkillHub(ctx, name, version, workcode)
	if err != nil {
		return nil, err
	}
	dirName := safeSkillHubDirName(name)
	dest := filepath.Join(targetDir, dirName)
	n, err := extractSkillHubZipToDir(zipData, dest)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, fmt.Errorf("skillhub archive for %q contained no files", name)
	}
	if _, err := os.Stat(filepath.Join(dest, "SKILL.md")); err != nil {
		return nil, fmt.Errorf("skillhub archive for %q missing SKILL.md at skill root", name)
	}
	return &Result{
		Source:       "skillhub",
		Name:         dirName,
		Version:      version,
		InstalledAt:  dest,
		FilesWritten: n,
	}, nil
}

func SkillHubDetail(ctx context.Context, name, version, workcode string) (SkillHubResult, error) {
	q := url.Values{}
	if version = strings.TrimSpace(version); version != "" {
		q.Set("version", version)
	}
	reqPath := skillHubDetailPath + "/" + url.PathEscape(name)
	req, err := newSkillHubJSONRequest(ctx, http.MethodGet, reqPath, q, nil, workcode)
	if err != nil {
		return SkillHubResult{}, err
	}
	resp, err := defaultHTTPClient().Do(req)
	if err != nil {
		return SkillHubResult{}, fmt.Errorf("skillhub detail: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return SkillHubResult{}, fmt.Errorf("skillhub detail HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var out skillHubAPIResponse[SkillHubResult]
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return SkillHubResult{}, fmt.Errorf("decode skillhub detail: %w", err)
	}
	if !skillHubOK(out.Code, out.Success) {
		return SkillHubResult{}, fmt.Errorf("skillhub detail failed: %s", out.Message)
	}
	return normalizeSkillHubResult(out.Data), nil
}

func DownloadSkillHub(ctx context.Context, name, version, workcode string) ([]byte, error) {
	q := url.Values{}
	reqPath := skillHubDownloadPath + "/" + url.PathEscape(name) + "/" + url.PathEscape(version)
	body := skillHubDownloadRequestBody()
	req, err := newSkillHubJSONRequest(ctx, http.MethodPost, reqPath, q, body, workcode)
	if err != nil {
		return nil, err
	}
	resp, err := defaultHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("skillhub download: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("skillhub download HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read skillhub download: %w", err)
	}
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mediaType == "application/json" {
		if decoded, ok := decodeSkillHubJSONDownload(data); ok {
			return decoded, nil
		}
	}
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("[")) || bytes.HasPrefix(bytes.TrimSpace(data), []byte("\"")) {
		if decoded, ok := decodeSkillHubJSONDownload(data); ok {
			return decoded, nil
		}
	}
	return data, nil
}

func skillHubDownloadRequestBody() map[string]any {
	return map[string]any{
		"clientId": skillHubClientID,
	}
}

func skillHubBaseURL() string {
	if v := strings.TrimSpace(config.LoadEnv().LLM.SkillHubBaseURL); v != "" {
		return v
	}
	return defaultSkillHubBaseURL
}

func SkillHubPermissionRequestURL() string {
	if v := strings.TrimSpace(config.LoadEnv().LLM.SkillHubPermissionRequestURL); v != "" {
		return v
	}
	return ""
}

func newSkillHubJSONRequest(ctx context.Context, method, relPath string, q url.Values, body any, workcode string) (*http.Request, error) {
	base := strings.TrimRight(skillHubBaseURL(), "/")
	u := base + relPath
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rc io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rc = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rc)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "*/*")
	if workcode = strings.TrimSpace(workcode); workcode != "" {
		req.Header.Set(skillHubUserIDHeader, workcode)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func skillHubOK(code string, success bool) bool {
	code = strings.TrimSpace(code)
	return success || code == "" || code == "200"
}

func normalizeSkillHubResult(r SkillHubResult) SkillHubResult {
	skillName := firstNonEmpty(r.SkillName, r.ID, r.SkillID, r.Name)
	displayName := firstNonEmpty(r.DisplayName, r.Title, r.SkillNameCn, r.Name, skillName)
	desc := firstNonEmpty(r.DescriptionCn, r.Description)
	r.ID = skillName
	r.SkillName = skillName
	r.SkillID = safeSkillHubDirName(skillName)
	r.InstallName = skillName
	r.Name = displayName
	r.DisplayName = displayName
	r.Title = firstNonEmpty(r.Title, displayName)
	r.Description = desc
	r.Source = skillHubSource
	r.Registry = skillHubSource
	r.Channel = skillHubSource
	if r.Installs == 0 {
		r.Installs = r.DownloadCount
	}
	if r.UpdatedAt == "" {
		r.UpdatedAt = firstNonEmpty(r.LastUpdated, r.PublishedAt, r.CreatedAt)
	}
	return r
}

func decodeSkillHubJSONDownload(data []byte) ([]byte, bool) {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		if decoded, err := base64.StdEncoding.DecodeString(s); err == nil {
			return decoded, true
		}
	}
	var chunks []string
	if err := json.Unmarshal(data, &chunks); err == nil {
		var b bytes.Buffer
		for _, chunk := range chunks {
			decoded, err := base64.StdEncoding.DecodeString(chunk)
			if err != nil {
				return nil, false
			}
			b.Write(decoded)
		}
		return b.Bytes(), true
	}
	var nums []byte
	if err := json.Unmarshal(data, &nums); err == nil {
		return nums, true
	}
	return nil, false
}

func extractSkillHubZipToDir(data []byte, destDir string) (int, error) {
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return 0, fmt.Errorf("bad zip: %w", err)
	}
	prefix := commonZipTopLevel(r.File)
	if err := os.RemoveAll(destDir); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return 0, err
	}
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return 0, err
	}
	written := 0
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := filepath.ToSlash(filepath.Clean(f.Name))
		if strings.HasPrefix(name, "../") || name == ".." || path.IsAbs(name) {
			continue
		}
		if prefix != "" {
			name = strings.TrimPrefix(name, prefix+"/")
		}
		if name == "" || strings.HasPrefix(name, "../") {
			continue
		}
		target := filepath.Join(destDir, filepath.FromSlash(name))
		absTarget, err := filepath.Abs(target)
		if err != nil {
			continue
		}
		if absTarget != absDest && !strings.HasPrefix(absTarget, absDest+string(filepath.Separator)) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return written, err
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			continue
		}
		if _, err := io.Copy(out, rc); err != nil {
			out.Close()
			rc.Close()
			return written, err
		}
		out.Close()
		rc.Close()
		written++
	}
	return written, nil
}

func commonZipTopLevel(files []*zip.File) string {
	common := ""
	seen := false
	for _, f := range files {
		if f.FileInfo().IsDir() {
			continue
		}
		name := filepath.ToSlash(filepath.Clean(f.Name))
		parts := strings.Split(name, "/")
		if len(parts) < 2 || parts[0] == "." || parts[0] == ".." {
			return ""
		}
		if !seen {
			common = parts[0]
			seen = true
			continue
		}
		if common != parts[0] {
			return ""
		}
	}
	if !seen {
		return ""
	}
	return common
}

func safeSkillHubDirName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.TrimPrefix(name, "@")
	name = strings.ReplaceAll(name, "/", "__")
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == '\\' || r == ':' || r == '\x00':
			continue
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "skillhub-skill"
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
