package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"dwz-admin/internal/pkg"
)

// Title scraping is best-effort, but real targets can take several seconds to
// return their first byte. Production measurements for lenghang.com from the
// server network showed TTFB between ~1s and ~10s; the old hard 5s client
// timeout surfaced raw Go errors to members. Keep the wait bounded while
// allowing slow origins to succeed, and retry once for transient gateway 5xx.
const (
	titleFetchTimeout      = 12 * time.Second
	titleFetchMaxAttempts  = 2
	titleFetchRetryDelay   = 250 * time.Millisecond
	titleFetchMaxBodyBytes = 128 * 1024
	titleFetchMaxRunes     = 64
)

var (
	titleTagRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	anyTagRe   = regexp.MustCompile(`<[^>]+>`)
)

// TitleFetchError is a user-facing title-fetch failure. Handler maps HTTPStatus
// so callers can distinguish a slow/unavailable target from an invalid URL.
// URL validation and SSRF errors keep their original sentinel errors and 400.
type TitleFetchError struct {
	HTTPStatus int
	Message    string
}

func (e *TitleFetchError) Error() string { return e.Message }

// FetchTitle fetches the page <title> for a member-provided URL. The URL is
// validated (including SSRF private-host rejection) before fetching; the fetch
// itself is bounded and best-effort so it can never block link creation.
func (s *memberApiService) FetchTitle(rawURL string) (string, error) {
	if err := validateURL(rawURL); err != nil {
		return "", err
	}
	// P1-5: the dialer also refuses private IPs at connect time, closing the
	// DNS-rebinding window between validation and fetch. Redirects are capped
	// and re-validated by the same safe client.
	return fetchTitleWithClient(pkg.NewSafeHTTPClient(titleFetchTimeout), rawURL)
}

// fetchTitleWithClient is split out so tests can inject a fake RoundTripper.
func fetchTitleWithClient(client *http.Client, rawURL string) (string, error) {
	var lastErr error
	for attempt := 1; attempt <= titleFetchMaxAttempts; attempt++ {
		title, retryable, err := fetchTitleOnce(client, rawURL)
		if err == nil {
			return title, nil
		}
		lastErr = err
		if !retryable || attempt == titleFetchMaxAttempts {
			break
		}
		time.Sleep(titleFetchRetryDelay)
	}
	return "", lastErr
}

func fetchTitleOnce(client *http.Client, rawURL string) (string, bool, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", false, &TitleFetchError{
			HTTPStatus: http.StatusBadRequest,
			Message:    "链接格式不正确，请输入完整的 http(s) 地址",
		}
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; dwz-shorturl-title/1.0)")
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		if isTitleFetchTimeout(err) {
			return "", false, &TitleFetchError{
				HTTPStatus: http.StatusGatewayTimeout,
				Message:    "目标网站响应超时，请稍后重试或手动填写标题",
			}
		}
		return "", false, &TitleFetchError{
			HTTPStatus: http.StatusBadGateway,
			Message:    "无法访问目标网站，请检查网址是否正确或稍后重试",
		}
	}
	defer resp.Body.Close()

	// A gateway/error page must not be mistaken for the destination's title
	// (e.g. an HTTP 522 response body often contains a generic <title>).
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retryable := resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests
		if resp.StatusCode >= 500 {
			return "", retryable, &TitleFetchError{
				HTTPStatus: http.StatusBadGateway,
				Message:    fmt.Sprintf("目标网站暂时不可用（HTTP %d），请稍后重试或手动填写标题", resp.StatusCode),
			}
		}
		return "", retryable, &TitleFetchError{
			HTTPStatus: http.StatusUnprocessableEntity,
			Message:    fmt.Sprintf("目标网站返回 HTTP %d，无法获取标题，请手动填写", resp.StatusCode),
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, titleFetchMaxBodyBytes))
	if err != nil {
		if isTitleFetchTimeout(err) {
			return "", false, &TitleFetchError{
				HTTPStatus: http.StatusGatewayTimeout,
				Message:    "目标网站响应超时，请稍后重试或手动填写标题",
			}
		}
		return "", false, &TitleFetchError{
			HTTPStatus: http.StatusBadGateway,
			Message:    "读取目标网页失败，请稍后重试或手动填写标题",
		}
	}
	title, ok := parseHTMLTitle(body)
	if !ok {
		return "", false, &TitleFetchError{
			HTTPStatus: http.StatusUnprocessableEntity,
			Message:    "未找到页面标题，请手动填写",
		}
	}
	if len([]rune(title)) > titleFetchMaxRunes {
		return "", false, &TitleFetchError{
			HTTPStatus: http.StatusUnprocessableEntity,
			Message:    "页面标题过长，请手动填写",
		}
	}
	return title, false, nil
}

func parseHTMLTitle(body []byte) (string, bool) {
	m := titleTagRe.FindSubmatch(body)
	if len(m) < 2 {
		return "", false
	}
	title := strings.TrimSpace(string(m[1]))
	title = anyTagRe.ReplaceAllString(title, "")
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return "", false
	}
	return title, true
}

func isTitleFetchTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
