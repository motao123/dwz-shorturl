package middleware

import (
	"strings"

	"github.com/gin-gonic/gin"
)

// APIVersion stamps every response with the public API contract version
// (X-DWZ-API-Version). Legacy unversioned aliases additionally get
// Deprecation: true and a Link header pointing at the equivalent /v1 path so
// API-key clients can migrate without guessing the replacement URL.
func APIVersion(version string, deprecated bool, successorPrefix string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-DWZ-API-Version", version)
		if deprecated {
			c.Header("Deprecation", "true")
			c.Header("X-DWZ-API-Deprecated", "true")
			if successorPrefix != "" {
				path := strings.TrimPrefix(c.Request.URL.Path, "/")
				if idx := strings.Index(path, "public/api/"); idx >= 0 {
					path = path[idx+len("public/api/"):]
				}
				c.Header("Link", "<"+successorPrefix+path+">; rel=\"successor-version\"")
			}
		}
		c.Next()
	}
}
