package pkg

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Link health inspection (P1-5). This is deliberately an observation only:
// a failing destination is recorded for the admin review queue and never
// disables a short link on its own (same policy as deep violation scans).
//
// Requests go through the SSRF-safe client: private/loopback/metadata
// addresses are rejected at dial time and each redirect hop is re-validated
// (see NewSafeHTTPClient). Timeout and body inspection are tightly bounded so
// one slow target cannot stall the scheduler.
const (
	HealthStatusUnknown = "unknown"
	HealthStatusHealthy = "healthy"
	HealthStatusWarning = "warning"
	HealthStatusBroken  = "broken"

	// LinkHealthTimeout bounds one destination probe. Exported so the cron
	// worker and tests share the same budget.
	LinkHealthTimeout = 5 * time.Second

	linkHealthMaxBody     = 32 * 1024
	linkHealthFinalURLMax = 1024
	linkHealthErrorMax    = 255
)

// LinkHealthResult is the raw outcome of one probe.
type LinkHealthResult struct {
	// HTTPStatus is the final status code (0 when the request never got a
	// response, e.g. DNS failure, TLS error, timeout, redirect cap).
	HTTPStatus int
	// FinalURL is the address after redirects, truncated; empty on failure.
	FinalURL string
	// Err is a short, user-facing failure reason (truncated); empty on success.
	Err string
}

// NewLinkHealthClient returns the production client used by scheduled checks.
func NewLinkHealthClient() *http.Client {
	return NewSafeHTTPClient(LinkHealthTimeout)
}

// CheckLinkHealth probes rawURL once. The caller-supplied client is used as-is
// so tests can point at a local httptest server; production callers pass
// NewLinkHealthClient().
func CheckLinkHealth(ctx context.Context, client *http.Client, rawURL string) LinkHealthResult {
	var res LinkHealthResult
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		res.Err = "目标地址格式无效"
		return res
	}
	if client == nil {
		client = NewLinkHealthClient()
	}
	ctx, cancel := context.WithTimeout(ctx, LinkHealthTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		res.Err = truncateLinkHealthError(err.Error())
		return res
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; dwz-shorturl-link-health/1.0)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		res.Err = truncateLinkHealthError(err.Error())
		return res
	}
	defer resp.Body.Close()
	// Drain a bounded prefix so the connection can be reused/closed cleanly,
	// then discard: the body content is irrelevant for a health verdict.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, linkHealthMaxBody))

	res.HTTPStatus = resp.StatusCode
	if resp.Request != nil && resp.Request.URL != nil {
		res.FinalURL = truncateLinkHealthText(resp.Request.URL.String(), linkHealthFinalURLMax)
	}
	return res
}

// ClassifyLinkHealth turns one probe result into the persisted health state.
//
//   - 2xx/3xx: healthy, consecutive failure count resets to 0.
//   - 404/410: broken immediately (the resource is authoritatively gone).
//   - anything else (5xx, other 4xx, timeout, DNS/TLS error): warning on the
//     first failure and broken once two consecutive checks fail, so a single
//     transient blip does not flag a link as broken.
func ClassifyLinkHealth(res LinkHealthResult, prevFailCount int) (status string, failCount int) {
	if res.Err == "" && res.HTTPStatus >= 200 && res.HTTPStatus < 400 {
		return HealthStatusHealthy, 0
	}
	failCount = prevFailCount + 1
	if failCount < 1 {
		failCount = 1
	}
	if res.Err == "" && (res.HTTPStatus == http.StatusNotFound || res.HTTPStatus == http.StatusGone) {
		return HealthStatusBroken, failCount
	}
	if failCount >= 2 {
		return HealthStatusBroken, failCount
	}
	return HealthStatusWarning, failCount
}

// HealthErrorText returns the human-readable reason stored on the row.
func HealthErrorText(res LinkHealthResult) string {
	if res.Err != "" {
		return truncateLinkHealthError(res.Err)
	}
	if res.HTTPStatus >= 400 {
		label := "HTTP " + strconv.Itoa(res.HTTPStatus)
		if text := http.StatusText(res.HTTPStatus); text != "" {
			label += " " + text
		}
		return truncateLinkHealthError(label)
	}
	return ""
}

func truncateLinkHealthError(s string) string {
	s = strings.TrimSpace(s)
	return truncateLinkHealthText(s, linkHealthErrorMax)
}

func truncateLinkHealthText(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
