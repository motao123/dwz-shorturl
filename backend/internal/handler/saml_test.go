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
	"time"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type fakeSAMLService struct {
	settings     service.SAMLSettings
	metadata     []byte
	metadataErr  error
	authReq      *service.SAMLAuthRequest
	buildErr     error
	ident        *service.SAMLIdentity
	parseErr     error
	loginResult  *service.LoginResult
	created      bool
	loginErr     error
	lastRelay    string
	lastBase     string
	lastPossible []string
}

func (f *fakeSAMLService) Settings() service.SAMLSettings { return f.settings }
func (f *fakeSAMLService) BuildAuthRequest(_ context.Context, baseURL, relayState string) (*service.SAMLAuthRequest, error) {
	f.lastBase, f.lastRelay = baseURL, relayState
	if f.buildErr != nil {
		return nil, f.buildErr
	}
	return f.authReq, nil
}
func (f *fakeSAMLService) ParseResponse(_ context.Context, baseURL string, _ *http.Request, possibleRequestIDs []string) (*service.SAMLIdentity, error) {
	f.lastBase, f.lastPossible = baseURL, possibleRequestIDs
	if f.parseErr != nil {
		return nil, f.parseErr
	}
	return f.ident, nil
}
func (f *fakeSAMLService) Metadata(_ context.Context, baseURL string) ([]byte, error) {
	f.lastBase = baseURL
	return f.metadata, f.metadataErr
}
func (f *fakeSAMLService) LoginOrProvision(_ context.Context, _ *service.SAMLIdentity, _ string) (*service.LoginResult, bool, error) {
	if f.loginErr != nil {
		return nil, false, f.loginErr
	}
	return f.loginResult, f.created, nil
}

func samlTestRouter(h *SAMLHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/status", h.Status)
	r.GET("/metadata", h.Metadata)
	r.GET("/login", h.Login)
	r.POST("/acs", h.ACS)
	return r
}

func TestSAMLStateSignVerifyAndTamper(t *testing.T) {
	payload := samlStatePayload{RequestID: "id-1", Relay: "relay", Redirect: "/admin/dashboard", ExpiresAt: 9999999999}
	signed, err := signSAMLState(payload, "secret-1")
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	parsed, err := parseSAMLState(signed, "secret-1")
	if err != nil || parsed.RequestID != payload.RequestID || parsed.Relay != payload.Relay || parsed.Redirect != payload.Redirect {
		t.Fatalf("parse round-trip: %+v err=%v", parsed, err)
	}
	parts := strings.SplitN(signed, ".", 2)
	for _, tc := range []struct{ token, secret string }{
		{"x" + parts[0] + "." + parts[1], "secret-1"},
		{signed, "other-secret"},
		{"garbage", "secret-1"},
		{"", "secret-1"},
	} {
		if _, err := parseSAMLState(tc.token, tc.secret); err == nil {
			t.Errorf("token %q secret %q should fail", tc.token[:min(8, len(tc.token))], tc.secret)
		}
	}
	if _, err := signSAMLState(payload, ""); err == nil {
		t.Error("empty secret must fail")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestSAMLHandlerStatusMetadataLogin(t *testing.T) {
	svc := &fakeSAMLService{settings: service.SAMLSettings{Enabled: false}, metadata: []byte("<EntityDescriptor/>")}
	h := NewSAMLHandler(svc, nil, nil).WithStateSecret(func() string { return "unit-secret" }).
		WithBaseURL(func() string { return "https://s.example.com" })
	r := samlTestRouter(h)

	// Status disabled/enabled.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/status", nil))
	var env struct {
		Code int                `json:"code"`
		Data SAMLStatusResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env.Data.Enabled {
		t.Fatalf("disabled status: %s", w.Body.String())
	}
	svc.settings = service.SAMLSettings{Enabled: true, DisplayName: "Corp SAML"}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/status", nil))
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	if !env.Data.Enabled || env.Data.DisplayName != "Corp SAML" || env.Data.LoginURL != "/admin/api/auth/saml/login" {
		t.Errorf("enabled status: %+v", env.Data)
	}
	svc.settings.DisplayName = ""
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/status", nil))
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	if env.Data.DisplayName == "" {
		t.Error("empty display name must fall back to default")
	}

	// Metadata success + error + nil service.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metadata", nil))
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/samlmetadata+xml; charset=utf-8" || w.Body.String() != "<EntityDescriptor/>" {
		t.Fatalf("metadata = %d ct=%q body=%s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	if svc.lastBase != "https://s.example.com" {
		t.Errorf("metadata baseURL = %q", svc.lastBase)
	}
	svc.metadataErr = errors.New("boom")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metadata", nil))
	if w.Code != http.StatusInternalServerError {
		t.Errorf("metadata error = %d", w.Code)
	}
	nilH := NewSAMLHandler(nil, nil, nil)
	nilR := samlTestRouter(nilH)
	w = httptest.NewRecorder()
	nilR.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metadata", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("nil metadata = %d, want 404", w.Code)
	}

	// Login disabled -> 404.
	svc.settings.Enabled = false
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("disabled login = %d, want 404", w.Code)
	}

	// Login build failure -> redirects with sso_error.
	svc.settings.Enabled = true
	svc.buildErr = errors.New("idp down")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login?redirect=/admin/stats", nil))
	if w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "/admin/login?sso_error=") {
		t.Errorf("login build error = %d loc=%q", w.Code, w.Header().Get("Location"))
	}

	// Login success sets state cookie and redirects to IdP.
	svc.buildErr = nil
	svc.authReq = &service.SAMLAuthRequest{RequestID: "id-abc", RedirectURL: "https://idp.example.com/sso?SAMLRequest=x&RelayState=y"}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login?redirect=/admin/stats", nil))
	if w.Code != http.StatusFound || w.Header().Get("Location") != svc.authReq.RedirectURL {
		t.Fatalf("login = %d loc=%q body=%s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("login cache-control = %q", w.Header().Get("Cache-Control"))
	}
	var stateCookie *http.Cookie
	for _, ck := range w.Result().Cookies() {
		if ck.Name == samlStateCookieName {
			stateCookie = ck
		}
	}
	if stateCookie == nil || stateCookie.HttpOnly != true || stateCookie.Path != samlStateCookiePath {
		t.Fatalf("state cookie missing or wrong attrs: %+v", stateCookie)
	}
	payload, err := parseSAMLState(stateCookie.Value, "unit-secret")
	if err != nil || payload.RequestID != "id-abc" || payload.Redirect != "/admin/stats" || payload.Relay != svc.lastRelay || payload.Relay == "" {
		t.Fatalf("state payload mismatch: %+v err=%v", payload, err)
	}
	// Unsafe redirect is sanitized to default.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login?redirect=https://evil.example", nil))
	for _, ck := range w.Result().Cookies() {
		if ck.Name == samlStateCookieName {
			stateCookie = ck
		}
	}
	payload, _ = parseSAMLState(stateCookie.Value, "unit-secret")
	if payload.Redirect != oidcDefaultRedirect {
		t.Errorf("redirect not sanitized: %q", payload.Redirect)
	}
	// Signing secret missing -> redirect error.
	noSecret := NewSAMLHandler(svc, nil, nil).WithStateSecret(func() string { return "" })
	w = httptest.NewRecorder()
	samlTestRouter(noSecret).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login", nil))
	if w.Code != http.StatusFound || !strings.Contains(w.Header().Get("Location"), "sso_error") {
		t.Errorf("missing secret login = %d loc=%q", w.Code, w.Header().Get("Location"))
	}

	// HTTP-POST binding fallback: auto-submitting form page with nonce CSP.
	svc.authReq = &service.SAMLAuthRequest{
		RequestID:   "id-post",
		PostFormURL: "https://idp.example.com/sso?tenant=1&x=2",
		SAMLRequest: "PHNhbWxwOkF1dGhuUmVxdWVzdC8+",
		RelayState:  `relay-&<>"`,
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login?redirect=/admin/stats", nil))
	body := w.Body.String()
	csp := w.Header().Get("Content-Security-Policy")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("post login = %d ct=%q body=%s", w.Code, w.Header().Get("Content-Type"), body)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("post login headers: cache=%q referrer=%q", w.Header().Get("Cache-Control"), w.Header().Get("Referrer-Policy"))
	}
	nonce := ""
	if i := strings.Index(csp, "script-src 'nonce-"); i >= 0 {
		rest := csp[i+len("script-src 'nonce-"):]
		if j := strings.IndexByte(rest, '\''); j > 0 {
			nonce = rest[:j]
		}
	}
	if nonce == "" || !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "form-action https://idp.example.com") {
		t.Errorf("post login CSP wrong: %q", csp)
	}
	for _, want := range []string{
		`<form id="saml-post-form" method="post" action="https://idp.example.com/sso?tenant=1&amp;x=2">`,
		`name="SAMLRequest" value="PHNhbWxwOkF1dGhuUmVxdWVzdC8+"`,
		`name="RelayState" value="relay-&amp;&lt;&gt;&#34;"`,
		`<script nonce="` + nonce + `">document.getElementById('saml-post-form').submit();</script>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("post login body missing %q:\n%s", want, body)
		}
	}
	// The state cookie must be persisted for the ACS POST-back.
	var postCookie *http.Cookie
	for _, ck := range w.Result().Cookies() {
		if ck.Name == samlStateCookieName {
			postCookie = ck
		}
	}
	if postCookie == nil {
		t.Fatalf("post login missing state cookie")
	}
	if payload, perr := parseSAMLState(postCookie.Value, "unit-secret"); perr != nil || payload.RequestID != "id-post" {
		t.Errorf("post login state payload: %+v err=%v", payload, perr)
	}
	// Over HTTPS the state cookie switches to SameSite=None; Secure so the
	// IdP's cross-site POST to /acs carries it.
	wHTTPS := httptest.NewRecorder()
	httpsReq := httptest.NewRequest(http.MethodGet, "https://s.example.com/login", nil)
	r.ServeHTTP(wHTTPS, httpsReq)
	var httpsCookie *http.Cookie
	for _, ck := range wHTTPS.Result().Cookies() {
		if ck.Name == samlStateCookieName {
			httpsCookie = ck
		}
	}
	if httpsCookie == nil || !httpsCookie.Secure || httpsCookie.SameSite != http.SameSiteNoneMode {
		t.Errorf("https state cookie attrs: %+v", httpsCookie)
	}
	// Half-built POST request (missing endpoint / SAMLRequest) is rejected.
	for _, bad := range []*service.SAMLAuthRequest{
		{RequestID: "id-x", PostFormURL: "https://idp.example.com/sso"},
		{RequestID: "id-x", SAMLRequest: "abc"},
		{RequestID: "id-x", PostFormURL: "javascript:alert(1)", SAMLRequest: "abc"},
	} {
		svc.authReq = bad
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/login", nil))
		if w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "/admin/login?sso_error=") {
			t.Errorf("bad post auth request %+v -> %d %q", bad, w.Code, w.Header().Get("Location"))
		}
	}
}

func TestSAMLHandlerACSErrorsAndSuccess(t *testing.T) {
	newHandler := func(svc *fakeSAMLService) (*SAMLHandler, *gin.Engine) {
		h := NewSAMLHandler(svc, nil, nil).WithStateSecret(func() string { return "unit-secret" }).
			WithBaseURL(func() string { return "https://s.example.com" })
		return h, samlTestRouter(h)
	}
	enabled := service.SAMLSettings{Enabled: true}
	validCookie := func(relay string, exp int64) *http.Cookie {
		signed, err := signSAMLState(samlStatePayload{RequestID: "id-1", Relay: relay, Redirect: "/admin/stats", ExpiresAt: exp}, "unit-secret")
		if err != nil {
			t.Fatalf("sign state: %v", err)
		}
		return &http.Cookie{Name: samlStateCookieName, Value: signed}
	}
	postACS := func(r *gin.Engine, ck *http.Cookie, form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/acs", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if ck != nil {
			req.AddCookie(ck)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	isLoginErr := func(w *httptest.ResponseRecorder) bool {
		return w.Code == http.StatusFound && strings.HasPrefix(w.Header().Get("Location"), "/admin/login?sso_error=")
	}

	// Disabled / nil service -> login error.
	disabledSvc := &fakeSAMLService{settings: service.SAMLSettings{Enabled: false}}
	_, r := newHandler(disabledSvc)
	if w := postACS(r, validCookie("r", time.Now().Add(time.Minute).Unix()), url.Values{"SAMLResponse": {"x"}}); !isLoginErr(w) {
		t.Errorf("disabled ACS = %d %q", w.Code, w.Header().Get("Location"))
	}
	nilR := samlTestRouter(NewSAMLHandler(nil, nil, nil))
	if w := postACS(nilR, validCookie("r", time.Now().Add(time.Minute).Unix()), url.Values{"SAMLResponse": {"x"}}); !isLoginErr(w) {
		t.Errorf("nil svc ACS = %d", w.Code)
	}

	svc := &fakeSAMLService{settings: enabled}
	h, r := newHandler(svc)
	_ = h

	// Missing cookie, tampered cookie, expired cookie, RelayState mismatch, missing SAMLResponse.
	if w := postACS(r, nil, url.Values{"SAMLResponse": {"x"}, "RelayState": {"r"}}); !isLoginErr(w) {
		t.Errorf("missing cookie = %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := postACS(r, &http.Cookie{Name: samlStateCookieName, Value: "tampered.value"}, url.Values{"SAMLResponse": {"x"}, "RelayState": {"r"}}); !isLoginErr(w) {
		t.Errorf("tampered cookie = %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := postACS(r, validCookie("r", time.Now().Add(-time.Minute).Unix()), url.Values{"SAMLResponse": {"x"}, "RelayState": {"r"}}); !isLoginErr(w) {
		t.Errorf("expired cookie = %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := postACS(r, validCookie("r1", time.Now().Add(time.Minute).Unix()), url.Values{"SAMLResponse": {"x"}, "RelayState": {"r2"}}); !isLoginErr(w) {
		t.Errorf("relay mismatch = %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := postACS(r, validCookie("r", time.Now().Add(time.Minute).Unix()), url.Values{"RelayState": {"r"}}); !isLoginErr(w) {
		t.Errorf("missing response = %d %q", w.Code, w.Header().Get("Location"))
	}

	// ParseResponse error.
	svc.parseErr = errors.New("bad signature")
	if w := postACS(r, validCookie("r", time.Now().Add(time.Minute).Unix()), url.Values{"SAMLResponse": {"x"}, "RelayState": {"r"}}); !isLoginErr(w) {
		t.Errorf("parse error = %d %q", w.Code, w.Header().Get("Location"))
	}
	// LoginOrProvision error.
	svc.parseErr = nil
	svc.ident = &service.SAMLIdentity{Issuer: "idp", Subject: "sub", Email: "sso@example.com"}
	svc.loginErr = errors.New("该邮箱已绑定其他 SAML 身份")
	if w := postACS(r, validCookie("r", time.Now().Add(time.Minute).Unix()), url.Values{"SAMLResponse": {"x"}, "RelayState": {"r"}}); !isLoginErr(w) {
		t.Errorf("login error = %d %q", w.Code, w.Header().Get("Location"))
	}

	// Success: redirects to sanitized target, clears state cookie and sets admin cookies.
	svc.loginErr = nil
	svc.created = true
	svc.loginResult = &service.LoginResult{
		AccessToken: "access-token", RefreshToken: "refresh-token", ExpiresIn: 7200,
		User: service.UserInfo{ID: 5, Username: "samluser", Email: "sso@example.com"},
	}
	w := postACS(r, validCookie("r", time.Now().Add(time.Minute).Unix()), url.Values{"SAMLResponse": {"x"}, "RelayState": {"r"}})
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/admin/stats" {
		t.Fatalf("acs success = %d loc=%q body=%s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	if len(svc.lastPossible) != 1 || svc.lastPossible[0] != "id-1" || svc.lastBase != "https://s.example.com" {
		t.Errorf("ParseResponse args: possible=%v base=%q", svc.lastPossible, svc.lastBase)
	}
	cookieNames := map[string]*http.Cookie{}
	for _, ck := range w.Result().Cookies() {
		cookieNames[ck.Name] = ck
	}
	if ck := cookieNames[pkg.AdminTokenCookie]; ck == nil || ck.Value != "access-token" || ck.HttpOnly != true {
		t.Errorf("admin access cookie missing/wrong: %+v", ck)
	}
	if ck := cookieNames[pkg.AdminRefreshCookie]; ck == nil || ck.Value != "refresh-token" {
		t.Errorf("admin refresh cookie missing/wrong: %+v", ck)
	}
	if ck := cookieNames[samlStateCookieName]; ck == nil || ck.MaxAge >= 0 {
		t.Errorf("state cookie should be cleared: %+v", ck)
	}
}
