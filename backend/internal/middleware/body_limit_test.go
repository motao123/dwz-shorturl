package middleware

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func bodyLimitRouter(limit int64) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(BodyLimit(limit))
	r.POST("/echo", func(c *gin.Context) {
		buf := new(bytes.Buffer)
		_, _ = buf.ReadFrom(c.Request.Body)
		c.String(http.StatusOK, buf.String())
	})
	return r
}

// A declared Content-Length over the cap is rejected up front: no body read,
// no memory spent on a request we already know we will not accept.
func TestBodyLimitRejectsOversizedContentLength(t *testing.T) {
	r := bodyLimitRouter(16)

	req := httptest.NewRequest(http.MethodPost, "/echo", bytes.NewReader(bytes.Repeat([]byte("a"), 64)))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
}

// Chunked uploads carry no Content-Length, so the limit must be enforced on the
// reader too — otherwise the header check is trivially bypassed.
func TestBodyLimitEnforcesOnReaderWhenLengthUnknown(t *testing.T) {
	r := bodyLimitRouter(16)

	req := httptest.NewRequest(http.MethodPost, "/echo", bytes.NewReader(bytes.Repeat([]byte("a"), 64)))
	req.ContentLength = -1 // simulate chunked transfer
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	// MaxBytesReader makes the read fail, so the handler never sees the full
	// body; what matters is that it did not come back with the 64-byte payload.
	if rec.Body.Len() >= 64 {
		t.Fatalf("oversized chunked body was read in full (%d bytes)", rec.Body.Len())
	}
}

func TestBodyLimitAllowsNormalRequests(t *testing.T) {
	r := bodyLimitRouter(1 << 20)

	req := httptest.NewRequest(http.MethodPost, "/echo", bytes.NewReader([]byte("hello")))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != "hello" {
		t.Fatalf("status = %d body = %q, want 200 hello", rec.Code, rec.Body.String())
	}
}
