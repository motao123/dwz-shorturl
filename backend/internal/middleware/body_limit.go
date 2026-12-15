package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// DefaultBodyLimit is the largest request body the Go server will read.
//
// The reverse proxy in front already sets client_max_body_size (10m), but a
// bare-metal / 宝塔 install talks to the Go server directly, where without this
// cap a single client can make the process buffer arbitrary memory. 4 MiB sits
// well above the largest legitimate payload (CSV import is capped at ~210KB,
// batch at 1000 URLs of max legal length) and well below anything that
// threatens the process.
const DefaultBodyLimit int64 = 4 << 20

// BodyLimit rejects request bodies larger than maxBytes and wraps the reader so
// the limit is enforced even when Content-Length is absent (chunked uploads).
// JSON handlers calling ShouldBindJSON get a read error past the limit, which
// they already surface as a 400.
func BodyLimit(maxBytes int64) gin.HandlerFunc {
	if maxBytes <= 0 {
		maxBytes = DefaultBodyLimit
	}
	return func(c *gin.Context) {
		if c.Request.ContentLength > maxBytes {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{
				"code": 413,
				"msg":  "请求体过大",
			})
			return
		}
		if c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		}
		c.Next()
	}
}
