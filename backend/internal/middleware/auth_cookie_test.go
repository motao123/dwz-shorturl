package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

// The admin console keeps its access token in an HttpOnly cookie. The Auth
// middleware must accept that cookie while still accepting Bearer for scripts.
func TestAuthMiddlewareAcceptsHttpOnlyCookie(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupTestConfig(t)

	access, _, err := pkg.GenerateTokens(7, "admin", []string{"super_admin"})
	if err != nil {
		t.Fatal(err)
	}

	run := func(withCookie bool) (int, bool) {
		w := httptest.NewRecorder()
		r := gin.New()
		passed := false
		r.GET("/me", Auth(), func(c *gin.Context) {
			passed = true
			c.Status(http.StatusOK)
		})
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		if withCookie {
			req.AddCookie(&http.Cookie{Name: pkg.AdminTokenCookie, Value: access})
		}
		r.ServeHTTP(w, req)
		return w.Code, passed
	}

	if code, passed := run(true); code != http.StatusOK || !passed {
		t.Fatalf("cookie auth: status=%d passed=%v, want 200/true", code, passed)
	}
	if code, passed := run(false); code != http.StatusUnauthorized || passed {
		t.Fatalf("missing credential: status=%d passed=%v, want 401/false", code, passed)
	}
}
