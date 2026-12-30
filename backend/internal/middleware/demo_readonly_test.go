package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func runDemoReadOnly(t *testing.T, method, path string, roles []string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("roles", roles)
		c.Next()
	})
	ok := func(c *gin.Context) { c.Status(http.StatusOK) }
	r.Any("/admin/api/short-urls", DemoReadOnly(), ok)
	r.POST("/admin/api/auth/logout", DemoReadOnly(), ok)
	r.POST("/admin/api/auth/step-up", DemoReadOnly(), ok)
	req := httptest.NewRequest(method, path, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestDemoReadOnlyAllowsReads(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
		w := runDemoReadOnly(t, method, "/admin/api/short-urls", []string{DemoReadOnlyRole})
		if w.Code != http.StatusOK {
			t.Fatalf("%s read: code=%d body=%s", method, w.Code, w.Body.String())
		}
	}
}

func TestDemoReadOnlyBlocksMutations(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		w := runDemoReadOnly(t, method, "/admin/api/short-urls", []string{DemoReadOnlyRole})
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s mutation: code=%d body=%s", method, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "只读演示账号") {
			t.Fatalf("%s mutation: unexpected body=%s", method, w.Body.String())
		}
	}
}

func TestDemoReadOnlyAllowsLogoutOnly(t *testing.T) {
	if w := runDemoReadOnly(t, http.MethodPost, "/admin/api/auth/logout", []string{DemoReadOnlyRole}); w.Code != http.StatusOK {
		t.Fatalf("logout: code=%d body=%s", w.Code, w.Body.String())
	}
	if w := runDemoReadOnly(t, http.MethodPost, "/admin/api/auth/step-up", []string{DemoReadOnlyRole}); w.Code != http.StatusForbidden {
		t.Fatalf("step-up should stay blocked: code=%d", w.Code)
	}
}

func TestDemoReadOnlyDoesNotAffectOtherRoles(t *testing.T) {
	for _, roles := range [][]string{{"super_admin"}, {"operator"}, {"viewer"}, nil} {
		w := runDemoReadOnly(t, http.MethodPost, "/admin/api/short-urls", roles)
		if w.Code != http.StatusOK {
			t.Fatalf("roles=%v: code=%d body=%s", roles, w.Code, w.Body.String())
		}
	}
}

func TestDemoReadOnlyBlocksEvenWithOtherRoles(t *testing.T) {
	w := runDemoReadOnly(t, http.MethodPost, "/admin/api/short-urls", []string{"super_admin", DemoReadOnlyRole})
	if w.Code != http.StatusForbidden {
		t.Fatalf("mixed roles: code=%d body=%s", w.Code, w.Body.String())
	}
}
