package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

func runAdminSessionAuth(t *testing.T, token string) (int, string, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	gotSID := ""
	r.GET("/me", Auth(), func(c *gin.Context) {
		gotSID = c.GetString("session_id")
		c.Status(http.StatusOK)
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r.ServeHTTP(w, req)
	return w.Code, w.Body.String(), gotSID
}

func TestAuthMiddlewareRejectsRevokedAdminSession(t *testing.T) {
	setupTestConfig(t)
	old := adminSessionCheck
	defer func() { adminSessionCheck = old }()

	token, _, err := pkg.GenerateTokensWithSession(7, "admin", []string{"super_admin"}, "sid-device-1")
	if err != nil {
		t.Fatal(err)
	}

	var seenSID string
	adminSessionCheck = func(ctx context.Context, sid string) (bool, error) {
		seenSID = sid
		return true, nil
	}
	if code, body, sid := runAdminSessionAuth(t, token); code != http.StatusOK || sid != "sid-device-1" {
		t.Fatalf("active session: status=%d body=%s ctxSID=%q seen=%q", code, body, sid, seenSID)
	}

	adminSessionCheck = func(ctx context.Context, sid string) (bool, error) { return false, nil }
	if code, body, _ := runAdminSessionAuth(t, token); code != http.StatusUnauthorized || !strings.Contains(body, "登录会话已被下线") {
		t.Fatalf("revoked session must be 401: %d %s", code, body)
	}

	adminSessionCheck = func(ctx context.Context, sid string) (bool, error) { return false, errors.New("db down") }
	if code, body, _ := runAdminSessionAuth(t, token); code != http.StatusServiceUnavailable {
		t.Fatalf("session store failure must fail closed with 503: %d %s", code, body)
	}
}

func TestAuthMiddlewareSkipsSessionCheckForLegacyTokens(t *testing.T) {
	setupTestConfig(t)
	old := adminSessionCheck
	defer func() { adminSessionCheck = old }()

	called := false
	adminSessionCheck = func(ctx context.Context, sid string) (bool, error) {
		called = true
		return false, nil
	}

	// Tokens minted before sid existed carry no session id and must keep working.
	legacy, _, err := pkg.GenerateTokens(7, "admin", nil)
	if err != nil {
		t.Fatal(err)
	}
	if code, body, _ := runAdminSessionAuth(t, legacy); code != http.StatusOK {
		t.Fatalf("legacy token rejected: %d %s", code, body)
	}
	if called {
		t.Fatal("legacy token without sid must not call the admin session checker")
	}
}
