package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"strings"

	"github.com/gin-gonic/gin"
)

// RequestIDContextKey is the gin context key holding the per-request trace id.
const RequestIDContextKey = "request_id"

// RequestID propagates or generates an X-Request-ID for every request. Incoming
// ids are honored only when they look like a bounded token (8–64 chars of
// [A-Za-z0-9_-]) so a client cannot inject log-breaking content; otherwise a
// fresh 16-hex-char id is generated. The id is echoed on the response so a user
// can quote it when reporting an error.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader("X-Request-ID")
		if !validRequestID(id) {
			buf := make([]byte, 8)
			if _, err := rand.Read(buf); err == nil {
				id = hex.EncodeToString(buf)
			} else {
				id = "req-fallback"
			}
		}
		c.Set(RequestIDContextKey, id)
		c.Writer.Header().Set("X-Request-ID", id)
		// API responses carry tenant/session data (permissions, keys, stats):
		// never let a shared browser/proxy cache store them. Static files and
		// short-link redirects keep their own caching policy.
		path := c.Request.URL.Path
		if strings.HasPrefix(path, "/admin/api/") || strings.HasPrefix(path, "/member/api/") || strings.HasPrefix(path, "/public/api/") {
			c.Header("Cache-Control", "no-store")
		}
		c.Next()
	}
}

func validRequestID(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
			continue
		}
		return false
	}
	return true
}
