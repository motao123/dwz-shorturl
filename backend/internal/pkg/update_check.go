package pkg

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// UpdateCheckResult is the latest published release as seen by the admin
// console. Failures are reported in Error (HTTP 200) so the UI can show a
// non-blocking "check failed" state instead of breaking the monitor page.
type UpdateCheckResult struct {
	LatestTag   string    `json:"latest_tag"`
	ReleaseURL  string    `json:"release_url,omitempty"`
	PublishedAt string    `json:"published_at,omitempty"`
	CheckedAt   time.Time `json:"checked_at"`
	Cached      bool      `json:"cached"`
	Error       string    `json:"error,omitempty"`
}

const defaultUpdateRepo = "motao123/dwz-shorturl"

var (
	// endpoint is swappable in tests (httptest server); production resolves
	// GitHub's public API for the fixed repository (env override is validated).
	updateCheckEndpoint = ""
	updateCheckTTL      = 6 * time.Hour
	updateCheckClient   = &http.Client{Timeout: 4 * time.Second}
	updateCheckMu       sync.Mutex
	updateCheckCache    *UpdateCheckResult
	repoNameRe          = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
)

func updateEndpoint() string {
	if updateCheckEndpoint != "" {
		return updateCheckEndpoint
	}
	repo := strings.TrimSpace(os.Getenv("DWZ_UPDATE_REPO"))
	if !repoNameRe.MatchString(repo) {
		repo = defaultUpdateRepo
	}
	return "https://api.github.com/repos/" + repo + "/releases/latest"
}

// CheckLatestRelease returns the newest GitHub release with a short in-memory
// cache. It performs a single fixed outbound request (no user-controlled URL),
// never blocks longer than the client timeout, and never caches failures.
func CheckLatestRelease(ctx context.Context) UpdateCheckResult {
	now := time.Now()
	if cached := cachedUpdate(now); cached != nil {
		return *cached
	}

	endpoint := updateEndpoint()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return UpdateCheckResult{CheckedAt: now, Error: "构造更新检查请求失败"}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "dwz-shorturl-update-check")

	resp, err := updateCheckClient.Do(req)
	if err != nil {
		return UpdateCheckResult{CheckedAt: now, Error: "无法连接更新服务"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return UpdateCheckResult{CheckedAt: now, Error: fmt.Sprintf("更新服务返回 HTTP %d", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return UpdateCheckResult{CheckedAt: now, Error: "读取更新信息失败"}
	}
	var release struct {
		TagName     string `json:"tag_name"`
		HTMLURL     string `json:"html_url"`
		PublishedAt string `json:"published_at"`
	}
	if err := json.Unmarshal(body, &release); err != nil || strings.TrimSpace(release.TagName) == "" {
		return UpdateCheckResult{CheckedAt: now, Error: "更新信息格式异常"}
	}
	result := UpdateCheckResult{
		LatestTag:   strings.TrimSpace(release.TagName),
		ReleaseURL:  release.HTMLURL,
		PublishedAt: release.PublishedAt,
		CheckedAt:   now,
	}
	updateCheckMu.Lock()
	copy := result
	updateCheckCache = &copy
	updateCheckMu.Unlock()
	return result
}

func cachedUpdate(now time.Time) *UpdateCheckResult {
	updateCheckMu.Lock()
	defer updateCheckMu.Unlock()
	if updateCheckCache == nil || now.Sub(updateCheckCache.CheckedAt) > updateCheckTTL {
		return nil
	}
	copy := *updateCheckCache
	copy.Cached = true
	return &copy
}
