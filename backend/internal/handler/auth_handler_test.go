package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type fakeAuthService struct {
	loginResult *service.LoginResult
	loginErr    error
	refreshRes  *service.LoginResult
	refreshErr  error
	me          *service.UserInfo
	meErr       error
	lastRefresh string
}

func (f *fakeAuthService) Login(username, password, totpCode, ip string) (*service.LoginResult, error) {
	return f.loginResult, f.loginErr
}

func (f *fakeAuthService) Refresh(refreshToken string) (*service.LoginResult, error) {
	f.lastRefresh = refreshToken
	return f.refreshRes, f.refreshErr
}

func (f *fakeAuthService) GetMe(userID uint64) (*service.UserInfo, error) {
	return f.me, f.meErr
}

func authTestContext(method, target, body string) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	c.Request = req
	return c, w
}

func TestAuthHandlerLoginSuccessSetsSessionCookies(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeAuthService{loginResult: &service.LoginResult{
		AccessToken:  "access-123",
		RefreshToken: "refresh-456",
		ExpiresIn:    7200,
		User:         service.UserInfo{ID: 1, Username: "admin"},
	}}
	h := NewAuthHandler(svc, nil)
	c, w := authTestContext(http.MethodPost, "/admin/api/auth/login", `{"username":"admin","password":"secret"}`)
	h.Login(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	cookies := w.Result().Cookies()
	got := map[string]*http.Cookie{}
	for _, ck := range cookies {
		got[ck.Name] = ck
	}
	for _, name := range []string{pkg.AdminTokenCookie, pkg.AdminRefreshCookie} {
		ck := got[name]
		if ck == nil {
			t.Fatalf("missing cookie %s; cookies=%v", name, cookies)
		}
		if !ck.HttpOnly {
			t.Errorf("cookie %s must be HttpOnly", name)
		}
		if ck.SameSite != http.SameSiteLaxMode {
			t.Errorf("cookie %s SameSite = %v, want Lax", name, ck.SameSite)
		}
		if ck.Path != pkg.AdminCookiePath {
			t.Errorf("cookie %s Path = %q, want %q", name, ck.Path, pkg.AdminCookiePath)
		}
	}
	if got[pkg.AdminTokenCookie].Value != "access-123" || got[pkg.AdminRefreshCookie].Value != "refresh-456" {
		t.Errorf("cookie values do not match login result")
	}
}

func TestAuthHandlerLoginValidationAndErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)

	h := NewAuthHandler(&fakeAuthService{}, nil)
	c, w := authTestContext(http.MethodPost, "/admin/api/auth/login", `{bad-json`)
	h.Login(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("malformed body status = %d, want 400", w.Code)
	}

	h = NewAuthHandler(&fakeAuthService{loginErr: service.ErrInvalidCredentials}, nil)
	c, w = authTestContext(http.MethodPost, "/admin/api/auth/login", `{"username":"admin","password":"wrong"}`)
	h.Login(c)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), service.ErrInvalidCredentials.Error()) {
		t.Fatalf("bad credentials = %d %s", w.Code, w.Body.String())
	}

	h = NewAuthHandler(&fakeAuthService{loginErr: pkg.ErrTotpRequired}, nil)
	c, w = authTestContext(http.MethodPost, "/admin/api/auth/login", `{"username":"admin","password":"ok"}`)
	h.Login(c)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"totp_required":true`) {
		t.Fatalf("totp required = %d %s", w.Code, w.Body.String())
	}
}

func TestAuthHandlerRefreshUsesBodyOrCookie(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeAuthService{refreshRes: &service.LoginResult{
		AccessToken: "new-access", RefreshToken: "new-refresh", ExpiresIn: 3600,
	}}
	h := NewAuthHandler(svc, nil)

	c, w := authTestContext(http.MethodPost, "/admin/api/auth/refresh", `{}`)
	h.Refresh(c)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("missing refresh token status = %d, want 401", w.Code)
	}

	c, w = authTestContext(http.MethodPost, "/admin/api/auth/refresh", `{"refresh_token":"body-rt"}`)
	h.Refresh(c)
	if w.Code != http.StatusOK || svc.lastRefresh != "body-rt" {
		t.Fatalf("body refresh = %d token=%q body=%s", w.Code, svc.lastRefresh, w.Body.String())
	}

	// The admin console sends an empty JSON body and relies on the HttpOnly cookie.
	c, w = authTestContext(http.MethodPost, "/admin/api/auth/refresh", `{}`)
	c.Request.AddCookie(&http.Cookie{Name: pkg.AdminRefreshCookie, Value: "cookie-rt"})
	h.Refresh(c)
	if w.Code != http.StatusOK || svc.lastRefresh != "cookie-rt" {
		t.Fatalf("cookie refresh = %d token=%q", w.Code, svc.lastRefresh)
	}

	svc.refreshErr = errors.New("refresh revoked")
	c, w = authTestContext(http.MethodPost, "/admin/api/auth/refresh", `{"refresh_token":"bad"}`)
	h.Refresh(c)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked refresh status = %d, want 401", w.Code)
	}
}

func TestAuthHandlerLogoutClearsCookies(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewAuthHandler(&fakeAuthService{}, nil)
	c, w := authTestContext(http.MethodPost, "/admin/api/auth/logout", `{}`)
	c.Set("user_id", uint64(1))
	c.Set("token_jti", "jti-1")
	c.Set("token_exp", time.Now().Add(time.Hour))
	h.Logout(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	joined := strings.Join(w.Header().Values("Set-Cookie"), "\n")
	for _, want := range []string{pkg.AdminTokenCookie + "=;", pkg.AdminRefreshCookie + "=;"} {
		if !strings.Contains(joined, want) {
			t.Errorf("logout Set-Cookie missing cleared cookie %q: %v", want, w.Header().Values("Set-Cookie"))
		}
	}
}

func TestAuthHandlerGetMe(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewAuthHandler(&fakeAuthService{me: &service.UserInfo{ID: 2, Username: "alice"}}, nil)
	c, w := authTestContext(http.MethodGet, "/admin/api/auth/me", "")
	c.Set("user_id", uint64(2))
	h.GetMe(c)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"username":"alice"`) {
		t.Fatalf("me = %d %s", w.Code, w.Body.String())
	}

	h = NewAuthHandler(&fakeAuthService{meErr: errors.New("missing")}, nil)
	c, w = authTestContext(http.MethodGet, "/admin/api/auth/me", "")
	c.Set("user_id", uint64(99))
	h.GetMe(c)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing user status = %d, want 404", w.Code)
	}
}
