package handler

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	"dwz-admin/internal/model"

	"github.com/gin-gonic/gin"
)

// v1.41 special redirects (Shlink-style): per-domain fallback targets for
// invalid/unknown short codes, expired links and exhausted visit caps. Empty
// configuration keeps the historical branded 404/410 error pages. Fallback
// redirects are temporary (302), do not count as clicks and never bypass the
// password, not-started, disabled or invalid-target gates.

type fallbackKind int

const (
	fallbackInvalid fallbackKind = iota
	fallbackExpired
	fallbackExhausted
)

type domainFallbackConfig struct {
	InvalidURL   string
	ExpiredURL   string
	ExhaustedURL string
}

func fallbackURLForKind(cfg *domainFallbackConfig, kind fallbackKind) string {
	if cfg == nil {
		return ""
	}
	switch kind {
	case fallbackExpired:
		return cfg.ExpiredURL
	case fallbackExhausted:
		return cfg.ExhaustedURL
	default:
		return cfg.InvalidURL
	}
}

// requestHost normalises the Host header used to look up domain fallbacks:
// lowercase, port removed and trailing dot stripped.
func requestHost(c *gin.Context) string {
	raw := strings.TrimSpace(c.Request.Host)
	if raw == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	return strings.TrimSuffix(strings.ToLower(raw), ".")
}

func (h *RedirectHandler) fallbackConfigForHost(host string) *domainFallbackConfig {
	if h.db == nil || host == "" {
		return nil
	}
	var d model.Domain
	if err := h.db.Select("fallback_invalid_url", "fallback_expired_url", "fallback_exhausted_url").
		Where("LOWER(domain) = ?", host).First(&d).Error; err != nil {
		return nil
	}
	return &domainFallbackConfig{
		InvalidURL:   d.FallbackInvalidURL,
		ExpiredURL:   d.FallbackExpiredURL,
		ExhaustedURL: d.FallbackExhaustedURL,
	}
}

func (h *RedirectHandler) fallbackConfigForDomainID(id uint64) *domainFallbackConfig {
	if h.db == nil || id == 0 {
		return nil
	}
	var d model.Domain
	if err := h.db.Select("fallback_invalid_url", "fallback_expired_url", "fallback_exhausted_url").
		Where("id = ?", id).First(&d).Error; err != nil {
		return nil
	}
	return &domainFallbackConfig{
		InvalidURL:   d.FallbackInvalidURL,
		ExpiredURL:   d.FallbackExpiredURL,
		ExhaustedURL: d.FallbackExhaustedURL,
	}
}

// fallbackURL resolves the configured fallback target for this failure kind.
// Links bound to a domain use that domain's configuration; unbound links and
// unknown codes use the request host. Missing domains/DB errors degrade to the
// original error page rather than breaking the redirect pipeline.
func (h *RedirectHandler) fallbackURL(c *gin.Context, kind fallbackKind, record *model.ShortUrl) string {
	if h.db == nil {
		return ""
	}
	var cfg *domainFallbackConfig
	if record != nil && record.DomainID != nil && *record.DomainID != 0 {
		cfg = h.fallbackConfigForDomainID(*record.DomainID)
	} else {
		cfg = h.fallbackConfigForHost(requestHost(c))
	}
	return fallbackURLForKind(cfg, kind)
}

// isSafeFallbackTarget re-checks the stored URL before redirecting so legacy or
// manually edited rows can never emit a javascript:/data: Location header.
func isSafeFallbackTarget(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 || strings.ContainsAny(raw, "\r\n\t") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return false
	}
	return true
}

func setRedirectPrivacyHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store, private, max-age=0")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Robots-Tag", "noindex, nofollow")
}

// redirectFallback writes the configured 302 fallback when one exists. Returns
// false when no valid fallback is configured so the caller keeps its original
// branded error page and status code.
func (h *RedirectHandler) redirectFallback(c *gin.Context, kind fallbackKind, record *model.ShortUrl) bool {
	target := h.fallbackURL(c, kind, record)
	if !isSafeFallbackTarget(target) {
		return false
	}
	setRedirectPrivacyHeaders(c)
	c.Redirect(http.StatusFound, target)
	return true
}
