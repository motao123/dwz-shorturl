package pkg

import (
	"net"
	"strings"

	"dwz-admin/internal/config"

	"github.com/gin-gonic/gin"
)

// RequestIsHTTPS reports whether the browser-facing request was made over HTTPS.
//
// The direct TLS bit is authoritative, but in the recommended deployment nginx
// terminates TLS (or an outer proxy terminates it before nginx) and forwards
// plain HTTP to Go, so X-Forwarded-Proto is the only signal left. Trusting that
// header unconditionally lets any client mark itself as "https" and receive a
// Secure cookie over plain HTTP; therefore it is only honoured when the direct
// peer is a configured trusted proxy (public.trusted_proxies) — the same list
// gin already uses for ClientIP. Every cookie the backend issues calls this so
// the admin session and the password-unlock cookie cannot drift apart (F6).
func RequestIsHTTPS(c *gin.Context) bool {
	if c.Request.TLS != nil {
		return true
	}
	if !peerIsTrustedProxy(c.Request.RemoteAddr, config.Get()) {
		return false
	}
	proto := c.GetHeader("X-Forwarded-Proto")
	// Multiple proxies produce a comma-separated chain; the left-most entry is
	// the protocol the browser actually used.
	if i := strings.IndexByte(proto, ','); i >= 0 {
		proto = proto[:i]
	}
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}

// peerIsTrustedProxy matches the direct peer address against the configured
// trusted proxy list (exact IP or CIDR).
func peerIsTrustedProxy(remoteAddr string, cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return false
	}
	for _, entry := range cfg.Public.TrustedProxies {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if _, network, err := net.ParseCIDR(entry); err == nil {
			if network.Contains(ip) {
				return true
			}
			continue
		}
		if other := net.ParseIP(entry); other != nil && other.Equal(ip) {
			return true
		}
	}
	return false
}
