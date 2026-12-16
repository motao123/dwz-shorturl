package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRequestID_GeneratesAndPropagates(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(RequestID())
	var got string
	r.GET("/x", func(c *gin.Context) {
		got = c.GetString(RequestIDContextKey)
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
	if w.Header().Get("X-Request-ID") == "" || got == "" || w.Header().Get("X-Request-ID") != got {
		t.Fatalf("expected generated request id echoed, header=%q ctx=%q", w.Header().Get("X-Request-ID"), got)
	}

	// A well-formed incoming id is preserved.
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("X-Request-ID", "trace-abc-123")
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req)
	if got != "trace-abc-123" {
		t.Fatalf("expected incoming id preserved, got %q", got)
	}

	// Malformed ids (CRLF injection attempt) are replaced.
	req3 := httptest.NewRequest(http.MethodGet, "/x", nil)
	req3.Header.Set("X-Request-ID", "bad id with spaces")
	w3 := httptest.NewRecorder()
	r.ServeHTTP(w3, req3)
	if got == "bad id with spaces" || got == "" {
		t.Fatalf("expected malformed id replaced, got %q", got)
	}
}
