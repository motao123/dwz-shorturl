package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/pkg"
)

// Remote (API-based) third-party importers (v1.20).
//
// The file importer covers exported CSV/JSON dumps; this file pulls links
// directly from a third-party instance's REST API so a migration can happen
// without exporting a file first. Supported providers:
//
//	shlink  GET {base}/rest/v3/short-urls?page=N&itemsPerPage=100   X-Api-Key
//	kutt    GET {base}/api/v2/links?page=N&limit=100                X-Api-Key
//	bitly   GET {base}/v4/bitlinks?size=100&page=N                  Bearer token
//
// YOURLS is intentionally file-only: its core API exposes no endpoint that
// lists all links. Every fetched page is decoded with the same field-alias
// parser used by the file importer and capped at 500 rows per request.

const (
	remoteImportPageSize    = 100
	remoteImportMaxItems    = 500
	remoteImportMaxPages    = 10
	remoteImportHTTPTimeout = 15 * time.Second
)

// RemoteImportResult is the parsed outcome of a remote import fetch.
type RemoteImportResult struct {
	Items     []ImportItem
	Pages     int
	Truncated bool
}

// ErrRemoteSourceUnsupported marks sources that cannot be pulled over an API.
var ErrRemoteSourceUnsupported = errors.New("source is not supported for remote import")

// FetchRemoteImport validates the target URL through the SSRF policy and pulls
// links from the provider's API using a DNS/redirect-guarded HTTP client.
func FetchRemoteImport(ctx context.Context, source, baseURL, apiKey string, maxItems int) (*RemoteImportResult, error) {
	if _, err := NormalizeRemoteSource(source); err != nil {
		return nil, err
	}
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return nil, errors.New("base_url 不能为空")
	}
	if err := ValidateURL(baseURL); err != nil {
		return nil, fmt.Errorf("base_url 未通过安全校验：%v", err)
	}
	return fetchRemoteImport(ctx, pkg.NewSafeHTTPClient(remoteImportHTTPTimeout), source, baseURL, apiKey, maxItems)
}

// NormalizeRemoteSource validates the source identifier for remote imports.
func NormalizeRemoteSource(source string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(source))
	switch s {
	case "shlink", "kutt", "bitly":
		return s, nil
	case "yourls":
		return "", fmt.Errorf("%w：YOURLS 核心 API 不支持列出全部链接，请使用导出文件导入", ErrRemoteSourceUnsupported)
	default:
		return "", fmt.Errorf("%w：%s（远端拉取支持 shlink / kutt / bitly）", ErrRemoteSourceUnsupported, source)
	}
}

// fetchRemoteImport is the testable core: it takes any HTTP client and does not
// re-run ValidateURL, so unit tests can point base_url at an httptest server.
func fetchRemoteImport(ctx context.Context, client *http.Client, source, baseURL, apiKey string, maxItems int) (*RemoteImportResult, error) {
	src, err := NormalizeRemoteSource(source)
	if err != nil {
		return nil, err
	}
	if maxItems <= 0 || maxItems > remoteImportMaxItems {
		maxItems = remoteImportMaxItems
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return nil, errors.New("base_url 不能为空")
	}
	if _, err := url.ParseRequestURI(base); err != nil {
		return nil, errors.New("base_url 格式不正确")
	}

	result := &RemoteImportResult{Items: make([]ImportItem, 0)}
	for page := 1; page <= remoteImportMaxPages; page++ {
		endpoint := remoteImportPageURL(src, base, page)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, fmt.Errorf("构造远端请求失败：%v", err)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "dwz-shorturl-importer/1.0")
		switch src {
		case "shlink":
			req.Header.Set("X-Api-Key", apiKey)
		case "kutt":
			req.Header.Set("X-API-Key", apiKey)
		case "bitly":
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("远端请求失败：%v", err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("读取远端响应失败：%v", readErr)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			snippet := strings.TrimSpace(string(body))
			if len(snippet) > 160 {
				snippet = snippet[:160]
			}
			return nil, fmt.Errorf("远端接口返回 HTTP %d：%s", resp.StatusCode, snippet)
		}
		result.Pages = page
		items, parseErr := ParseForeignImport(src, "json", string(body))
		if parseErr != nil {
			return nil, fmt.Errorf("远端响应解析失败：%v", parseErr)
		}
		if len(items) == 0 {
			break
		}
		remaining := maxItems - len(result.Items)
		if len(items) > remaining {
			result.Items = append(result.Items, items[:remaining]...)
			result.Truncated = true
			break
		}
		result.Items = append(result.Items, items...)
		if len(result.Items) >= maxItems {
			// We hit the cap while the last page was still full: there may be
			// more rows upstream, so flag the result as truncated.
			if len(items) >= remoteImportPageSize {
				result.Truncated = true
			}
			break
		}
		if len(items) < remoteImportPageSize {
			break
		}
		if page == remoteImportMaxPages {
			result.Truncated = true
		}
	}
	return result, nil
}

func remoteImportPageURL(source, base string, page int) string {
	switch source {
	case "shlink":
		return base + "/rest/v3/short-urls?page=" + strconv.Itoa(page) + "&itemsPerPage=" + strconv.Itoa(remoteImportPageSize)
	case "kutt":
		return base + "/api/v2/links?page=" + strconv.Itoa(page) + "&limit=" + strconv.Itoa(remoteImportPageSize)
	default: // bitly
		return base + "/v4/bitlinks?size=" + strconv.Itoa(remoteImportPageSize) + "&page=" + strconv.Itoa(page)
	}
}
