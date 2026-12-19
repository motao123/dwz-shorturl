package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestAPIVersionHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	v1 := router.Group("/public/api/v1", APIVersion("v1", false, ""))
	v1.GET("/short-urls", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	legacy := router.Group("/public/api", APIVersion("v1", true, "/public/api/v1/"))
	legacy.GET("/short-urls/:uid", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/public/api/v1/short-urls", nil))
	if got := w.Header().Get("X-DWZ-API-Version"); got != "v1" {
		t.Fatalf("v1 version header = %q", got)
	}
	if w.Header().Get("Deprecation") != "" || w.Header().Get("Link") != "" {
		t.Fatalf("canonical v1 must not be marked deprecated: %v", w.Header())
	}

	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/public/api/short-urls/abc", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("legacy path status = %d, want 200", w.Code)
	}
	if w.Header().Get("Deprecation") != "true" || w.Header().Get("X-DWZ-API-Deprecated") != "true" {
		t.Fatalf("legacy must carry deprecation headers: %v", w.Header())
	}
	if got := w.Header().Get("Link"); got != `</public/api/v1/short-urls/abc>; rel="successor-version"` {
		t.Fatalf("legacy successor Link = %q", got)
	}
	if got := w.Header().Get("X-DWZ-API-Version"); got != "v1" {
		t.Fatalf("legacy version header = %q", got)
	}
}
