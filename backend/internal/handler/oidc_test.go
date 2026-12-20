package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

func TestOIDCStateSignVerifyAndTamper(t *testing.T) {
	payload := oidcStatePayload{
		State: "state-abc", Nonce: "nonce-xyz", Verifier: "verifier-123",
		Redirect: "/admin/dashboard", ExpiresAt: 9999999999,
	}
	signed, err := signOIDCState(payload, "unit-secret")
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	parsed, err := parseOIDCState(signed, "unit-secret")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.State != payload.State || parsed.Nonce != payload.Nonce || parsed.Verifier != payload.Verifier || parsed.Redirect != payload.Redirect {
		t.Fatalf("round-trip mismatch: %+v", parsed)
	}
	// Tampered payload / wrong secret / malformed cookie must all fail.
	parts := strings.SplitN(signed, ".", 2)
	if _, err := parseOIDCState("x"+parts[0]+"."+parts[1], "unit-secret"); err == nil {
		t.Error("tampered payload must be rejected")
	}
	if _, err := parseOIDCState(signed, "other-secret"); err == nil {
		t.Error("wrong secret must be rejected")
	}
	if _, err := parseOIDCState("garbage", "unit-secret"); err == nil {
		t.Error("malformed cookie must be rejected")
	}
	if _, err := signOIDCState(payload, ""); err == nil {
		t.Error("empty signing secret must fail closed")
	}
}

func TestSanitizeOIDCRedirect(t *testing.T) {
	cases := map[string]string{
		"":                            oidcDefaultRedirect,
		"/admin/stats":                "/admin/stats",
		"/admin/dashboard?x=1":        "/admin/dashboard?x=1",
		"/admin":                      "/admin",
		"https://evil.example/x":      oidcDefaultRedirect,
		"//evil.example/x":            oidcDefaultRedirect,
		"/dashboard":                  oidcDefaultRedirect,
		"/admin//evil.example":        "/admin//evil.example",
		"javascript:alert(1)":         oidcDefaultRedirect,
		"/admin/x\r\nSet-Cookie: a=b": oidcDefaultRedirect,
	}
	for in, want := range cases {
		if got := sanitizeOIDCRedirect(in); got != want {
			t.Errorf("sanitizeOIDCRedirect(%q) = %q, want %q", in, got, want)
		}
	}
}

type fakeOIDCService struct {
	settings     service.OIDCSettings
	authorizeURL string
	ident        *service.OIDCIdentity
	result       *service.LoginResult
	created      bool
	exchangeErr  error
	loginErr     error

	lastState, lastNonce, lastVerifier, lastRedirect string
	lastCode, lastExchangedNonce                     string
}

func (f *fakeOIDCService) Settings() service.OIDCSettings { return f.settings }
func (f *fakeOIDCService) AuthorizeURL(_ context.Context, state, nonce, verifier, redirectURI string) (string, error) {
	f.lastState, f.lastNonce, f.lastVerifier, f.lastRedirect = state, nonce, verifier, redirectURI
	return f.authorizeURL + "?state=" + state, nil
}
func (f *fakeOIDCService) ExchangeAndVerify(_ context.Context, code, verifier, redirectURI, nonce string) (*service.OIDCIdentity, error) {
	f.lastCode, f.lastExchangedNonce = code, nonce
	if f.exchangeErr != nil {
		return nil, f.exchangeErr
	}
	return f.ident, nil
}
func (f *fakeOIDCService) LoginOrProvision(_ context.Context, ident *service.OIDCIdentity, ip string) (*service.LoginResult, bool, error) {
	if f.loginErr != nil {
		return nil, false, f.loginErr
	}
	return f.result, f.created, nil
}

func oidcTestRouter(h *OIDCHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/status", h.Status)
	r.GET("/login", h.Login)
	r.GET("/callback", h.Callback)
	return r
}

func TestOIDCHandlerStatusAndLoginDisabled(t *testing.T) {
	svc := &fakeOIDCService{settings: service.OIDCSettings{Enabled: false}}
	h := NewOIDCHandler(svc, nil, nil).WithStateSecret(func() string { return "unit-secret" })
	r := oidcTestRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/status", nil))
	if w.Code != 200 {
		t.Fatalf("status code = %d", w.Code)
	}
	var env struct {
		Code int                `json:"code"`
		Data OIDCStatusResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env.Data.Enabled {
		t.Fatalf("unexpected status body: %s", w.Body.String())
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("disabled login must return 404, got %d", w.Code)
	}

	svc.settings = service.OIDCSettings{Enabled: true, DisplayName: "企业 SSO"}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/status", nil))
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	if !env.Data.Enabled || env.Data.DisplayName != "企业 SSO" || env.Data.LoginURL != "/admin/api/auth/oidc/login" {
		t.Errorf("unexpected enabled status: %+v", env.Data)
	}
}

func TestOIDCHandlerFullFlowAndErrors(t *testing.T) {
	svc := &fakeOIDCService{
		settings:     service.OIDCSettings{Enabled: true, DisplayName: "企业 SSO"},
		authorizeURL: "https://idp.example.com/authorize",
		ident:        &service.OIDCIdentity{Subject: "sub-1", Email: "sso@example.com", EmailVerified: true},
		result: &service.LoginResult{
			AccessToken: "access-token-1", RefreshToken: "refresh-token-1", ExpiresIn: 7200,
			User: service.UserInfo{ID: 7, Username: "sso", Email: "sso@example.com", Roles: []string{"viewer"}},
		},
		created: true,
	}
	h := NewOIDCHandler(svc, nil, nil).
		WithStateSecret(func() string { return "unit-secret" }).
		WithBaseURL(func() string { return "https://s.example.com" })
	r := oidcTestRouter(h)

	// 1) Login: sets signed state cookie and redirects to the IdP.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login?redirect=/admin/stats", nil))
	if w.Code != http.StatusFound {
		t.Fatalf("login status = %d body=%s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	if !strings.HasPrefix(loc, "https://idp.example.com/authorize?state=") {
		t.Fatalf("unexpected authorize redirect: %s", loc)
	}
	var cookieVal string
	for _, ck := range w.Result().Cookies() {
		if ck.Name == oidcStateCookieName {
			cookieVal = ck.Value
		}
	}
	if cookieVal == "" {
		t.Fatal("state cookie was not set")
	}
	state, err := parseOIDCState(cookieVal, "unit-secret")
	if err != nil {
		t.Fatalf("parse state cookie: %v", err)
	}
	if state.Redirect != "/admin/stats" || state.State != svc.lastState || state.Nonce != svc.lastNonce || state.Verifier != svc.lastVerifier {
		t.Errorf("state cookie mismatch: %+v", state)
	}
	if svc.lastRedirect != "https://s.example.com/admin/api/auth/oidc/callback" {
		t.Errorf("redirect_uri = %q", svc.lastRedirect)
	}

	// 2) Callback with the matching state cookie: 302 to the admin page + cookies.
	req := httptest.NewRequest(http.MethodGet, "/callback?code=auth-code-1&state="+url.QueryEscape(state.State), nil)
	req.AddCookie(&http.Cookie{Name: oidcStateCookieName, Value: cookieVal})
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/admin/stats" {
		t.Fatalf("callback redirect = %d %q body=%s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	if svc.lastCode != "auth-code-1" || svc.lastExchangedNonce != state.Nonce {
		t.Errorf("exchange args: code=%q nonce=%q", svc.lastCode, svc.lastExchangedNonce)
	}
	var hasAccess, hasRefresh, cleared bool
	for _, ck := range w.Result().Cookies() {
		if ck.Name == pkg.AdminTokenCookie && ck.Value == "access-token-1" && ck.HttpOnly {
			hasAccess = true
		}
		if ck.Name == pkg.AdminRefreshCookie && ck.Value == "refresh-token-1" && ck.HttpOnly {
			hasRefresh = true
		}
		if ck.Name == oidcStateCookieName && ck.MaxAge < 0 {
			cleared = true
		}
	}
	if !hasAccess || !hasRefresh || !cleared {
		t.Errorf("session cookies not issued properly: access=%v refresh=%v state_cleared=%v", hasAccess, hasRefresh, cleared)
	}

	// 3) State mismatch -> redirect back to the login page with an error, no cookies.
	req = httptest.NewRequest(http.MethodGet, "/callback?code=x&state=other", nil)
	req.AddCookie(&http.Cookie{Name: oidcStateCookieName, Value: cookieVal})
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "/admin/login?oidc_error=") {
		t.Fatalf("state mismatch must redirect with error, got %d %q", w.Code, w.Header().Get("Location"))
	}
	// Open redirect attempt in ?redirect= is sanitised on login.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login?redirect=https://evil.example/pwn", nil))
	var sanitized string
	for _, ck := range w.Result().Cookies() {
		if ck.Name == oidcStateCookieName {
			sanitized = ck.Value
		}
	}
	st2, err := parseOIDCState(sanitized, "unit-secret")
	if err != nil || st2.Redirect != oidcDefaultRedirect {
		t.Errorf("open redirect not sanitised: %+v err=%v", st2, err)
	}
}

func TestOIDCHandlerCallbackErrorScenarios(t *testing.T) {
	newHandler := func(svc *fakeOIDCService) (*gin.Engine, string) {
		h := NewOIDCHandler(svc, nil, nil).
			WithStateSecret(func() string { return "unit-secret" }).
			WithBaseURL(func() string { return "https://s.example.com" })
		r := oidcTestRouter(h)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login", nil))
		var cookieVal string
		for _, ck := range w.Result().Cookies() {
			if ck.Name == oidcStateCookieName {
				cookieVal = ck.Value
			}
		}
		return r, cookieVal
	}

	baseSvc := func() *fakeOIDCService {
		return &fakeOIDCService{
			settings:     service.OIDCSettings{Enabled: true, DisplayName: "企业 SSO"},
			authorizeURL: "https://idp.example.com/authorize",
			ident:        &service.OIDCIdentity{Subject: "sub-1", Email: "sso@example.com", EmailVerified: true},
			result:       &service.LoginResult{AccessToken: "a", RefreshToken: "r", ExpiresIn: 7200, User: service.UserInfo{ID: 7}},
		}
	}

	// missing cookie
	svc := baseSvc()
	r, _ := newHandler(svc)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/callback?code=x&state=y", nil))
	assertOIDCErrorRedirect(t, w, "过期")

	// idp error (with valid state)
	svc = baseSvc()
	r, cookieVal := newHandler(svc)
	state, _ := parseOIDCState(cookieVal, "unit-secret")
	req := httptest.NewRequest(http.MethodGet, "/callback?error=access_denied&error_description=denied&state="+url.QueryEscape(state.State), nil)
	req.AddCookie(&http.Cookie{Name: oidcStateCookieName, Value: cookieVal})
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assertOIDCErrorRedirect(t, w, "身份提供方")

	// exchange failure
	svc = baseSvc()
	svc.exchangeErr = errors.New("boom")
	r, cookieVal = newHandler(svc)
	state, _ = parseOIDCState(cookieVal, "unit-secret")
	req = httptest.NewRequest(http.MethodGet, "/callback?code=x&state="+url.QueryEscape(state.State), nil)
	req.AddCookie(&http.Cookie{Name: oidcStateCookieName, Value: cookieVal})
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assertOIDCErrorRedirect(t, w, "校验失败")

	// provision failure
	svc = baseSvc()
	svc.loginErr = errors.New("域名受限")
	r, cookieVal = newHandler(svc)
	state, _ = parseOIDCState(cookieVal, "unit-secret")
	req = httptest.NewRequest(http.MethodGet, "/callback?code=x&state="+url.QueryEscape(state.State), nil)
	req.AddCookie(&http.Cookie{Name: oidcStateCookieName, Value: cookieVal})
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assertOIDCErrorRedirect(t, w, "域名受限")

	// expired state cookie
	expired, _ := signOIDCState(oidcStatePayload{State: "s", Nonce: "n", Verifier: "v", Redirect: "/admin/dashboard", ExpiresAt: 1}, "unit-secret")
	req = httptest.NewRequest(http.MethodGet, "/callback?code=x&state=s", nil)
	req.AddCookie(&http.Cookie{Name: oidcStateCookieName, Value: expired})
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assertOIDCErrorRedirect(t, w, "过期")
}

func assertOIDCErrorRedirect(t *testing.T, w *httptest.ResponseRecorder, wantMsg string) {
	t.Helper()
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	if !strings.HasPrefix(loc, "/admin/login?oidc_error=") {
		t.Fatalf("location = %q, want login redirect with oidc_error", loc)
	}
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("parse location: %v", err)
	}
	if msg := u.Query().Get("oidc_error"); !strings.Contains(msg, wantMsg) {
		t.Fatalf("oidc_error = %q, want substring %q", msg, wantMsg)
	}
	for _, ck := range w.Result().Cookies() {
		if ck.Name == pkg.AdminTokenCookie && ck.Value != "" {
			t.Fatal("error path must not issue an admin session cookie")
		}
	}
}

func TestStatsStreamWithoutRedis(t *testing.T) {
	h := NewStatsHandler(nil)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/stream", h.Stream)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "实时分析流不可用") {
		t.Errorf("nil redis stream: %d %s", w.Code, w.Body.String())
	}
}
