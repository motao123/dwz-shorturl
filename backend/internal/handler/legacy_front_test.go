package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/middleware"
	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/pquerna/otp/totp"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ---------------------------------------------------------------------------
// Test harness: in-memory SQLite + httptest server wired exactly like
// cmd/server (legacy public front on the historical URLs + /r/:code).
// ---------------------------------------------------------------------------

type legacyMemBucket struct {
	n      int64
	expiry time.Time
}

type legacyMemCounter struct {
	mu sync.Mutex
	m  map[string]*legacyMemBucket
}

func newLegacyMemCounter() *legacyMemCounter {
	return &legacyMemCounter{m: map[string]*legacyMemBucket{}}
}

func (c *legacyMemCounter) IncrBy(_ context.Context, key string, n int64) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.m[key]
	if b == nil {
		b = &legacyMemBucket{}
		c.m[key] = b
	}
	b.n += n
	return b.n, nil
}

func (c *legacyMemCounter) Expire(_ context.Context, key string, ttl time.Duration) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if b := c.m[key]; b != nil {
		b.expiry = time.Now().Add(ttl)
		return true, nil
	}
	return false, nil
}

func (c *legacyMemCounter) TTL(_ context.Context, key string) (time.Duration, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := c.m[key]
	if b == nil {
		return -2, nil
	}
	if b.expiry.IsZero() {
		return -1, nil
	}
	d := time.Until(b.expiry)
	if d <= 0 {
		return -2, nil
	}
	return d, nil
}

func (c *legacyMemCounter) Delete(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, key)
	return nil
}

func (c *legacyMemCounter) Get(_ context.Context, key string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if b := c.m[key]; b != nil {
		return b.n, nil
	}
	return 0, nil
}

type legacyDBResolver struct{ db *gorm.DB }

func (r legacyDBResolver) ResolveByUID(uid string) (*model.ShortUrl, error) {
	var rec model.ShortUrl
	if err := r.db.Where("uid = ?", uid).Limit(1).First(&rec).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("short url not found")
		}
		return nil, err
	}
	if rec.StartAt != nil && rec.StartAt.After(time.Now()) {
		return nil, errors.New("short url not started")
	}
	if rec.ExpireAt != nil && rec.ExpireAt.Before(time.Now()) {
		return nil, errors.New("short url expired")
	}
	if rec.Status != 1 {
		return nil, errors.New("short url disabled")
	}
	return &rec, nil
}

type legacyHarness struct {
	t       *testing.T
	db      *gorm.DB
	h       *LegacyFrontHandler
	server  *httptest.Server
	queue   *ClickQueue
	counter *legacyMemCounter
}

func newLegacyHarness(t *testing.T) *legacyHarness {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ensureHandlerTestConfig(t)
	prevSecret := config.Get().JWT.MemberSecret
	prevBase := config.Get().Public.BaseURL
	prevProxies := config.Get().Public.TrustedProxies
	config.Get().JWT.MemberSecret = "legacy-test-member-secret-0123456789abcdef"
	config.Get().Public.BaseURL = "http://example.test"
	config.Get().Public.TrustedProxies = []string{"127.0.0.1"}
	t.Cleanup(func() {
		config.Get().JWT.MemberSecret = prevSecret
		config.Get().Public.BaseURL = prevBase
		config.Get().Public.TrustedProxies = prevProxies
	})

	dsn := fmt.Sprintf("file:legacy_front_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Member{}, &model.MemberSession{}, &model.ShortUrl{}, &model.Domain{}, &model.SystemConfig{}, &model.ViolationReview{}, &model.ClickLog{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS wjoy_log (
		Id INTEGER PRIMARY KEY AUTOINCREMENT, uid TEXT, longurl TEXT, url_hash TEXT,
		clicks INTEGER DEFAULT 0, created_at DATETIME, expire_at DATETIME, status INTEGER DEFAULT 1, password_hash TEXT)`).Error; err != nil {
		t.Fatalf("create wjoy_log: %v", err)
	}

	clickQueue := NewClickQueue(db, zap.NewNop())
	t.Cleanup(clickQueue.Stop)
	redirect := NewRedirectHandler(legacyDBResolver{db: db}, nil, db, zap.NewNop(), clickQueue)
	counter := newLegacyMemCounter()
	limiter := pkg.NewRateLimiterWithCounter(counter)
	cfgRepo := repository.NewConfigRepo(db)
	runtimeCfg := service.NewRuntimeConfig(cfgRepo, nil)

	h := NewLegacyFrontHandler(LegacyFrontDeps{
		AdminDB:     db,
		PublicDB:    db,
		MemberRepo:  repository.NewMemberRepo(db),
		WjoyLogRepo: repository.NewWjoyLogRepo(db),
		RuntimeCfg:  runtimeCfg,
		Limiter:     limiter,
		WebhookSvc:  nil,
		Redirect:    redirect,
		Logger:      zap.NewNop(),
		BaseURL:     "http://example.test",
	})
	h.rumLog = t.TempDir() + "/rum.jsonl"

	engine := gin.New()
	engine.Use(middleware.RequestID())
	engine.GET("/r/*code", redirect.Redirect)
	engine.POST("/r/*code", redirect.Redirect)
	engine.Any("/api.php", h.API)
	engine.Any("/batch.php", h.Batch)
	engine.Any("/member.php", h.Member)
	engine.Any("/report.php", h.Report)
	engine.Any("/do.php", h.Do)
	engine.Any("/index.php", h.Home)
	engine.Any("/sitemap.php", h.Sitemap)
	engine.Any("/sitemap.xml", h.Sitemap)
	engine.Any("/rum.php", h.RUM)
	engine.Any("/stats.php", h.Stats)
	engine.GET("/", h.Home)
	engine.HEAD("/", h.Home)
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return &legacyHarness{t: t, db: db, h: h, server: srv, queue: clickQueue, counter: counter}
}

type legacyResp struct {
	status int
	header http.Header
	body   []byte
}

func (r legacyResp) text() string { return string(r.body) }
func (r legacyResp) json() map[string]interface{} {
	var m map[string]interface{}
	_ = json.Unmarshal(r.body, &m)
	return m
}
func (r legacyResp) array() []interface{} {
	var a []interface{}
	_ = json.Unmarshal(r.body, &a)
	return a
}
func (r legacyResp) h(name string) string { return r.header.Get(name) }
func (r legacyResp) cookie(name string) *http.Cookie {
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func (hf *legacyHarness) request(jar http.CookieJar, method, path string, form url.Values, headers map[string]string) legacyResp {
	hf.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, hf.server.URL+path, body)
	if err != nil {
		hf.t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/131.0.0.0 Safari/537.36")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		hf.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return legacyResp{status: resp.StatusCode, header: resp.Header, body: raw}
}

func newJar(t *testing.T) http.CookieJar {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return jar
}

func (hf *legacyHarness) freshCSRF(jar http.CookieJar) (legacyResp, string) {
	r := hf.request(jar, http.MethodGet, "/member.php", nil, nil)
	data, _ := r.json()["data"].(map[string]interface{})
	csrf, _ := data["csrf"].(string)
	return r, csrf
}

func (hf *legacyHarness) memberPost(jar http.CookieJar, csrf string, form url.Values) legacyResp {
	if form == nil {
		form = url.Values{}
	}
	if csrf != "" {
		form.Set("csrf", csrf)
	}
	return hf.request(jar, http.MethodPost, "/member.php", form, nil)
}

func (hf *legacyHarness) registerMember(jar http.CookieJar, username, password string) (legacyResp, string) {
	_, csrf := hf.freshCSRF(jar)
	r := hf.memberPost(jar, csrf, url.Values{
		"action": {"register"}, "agree": {"1"}, "username": {username},
		"email": {username + "@example.com"}, "password": {password},
	})
	return r, csrf
}

func (hf *legacyHarness) seedPublicConfig(key, value string) {
	hf.t.Helper()
	if err := hf.db.Create(&model.SystemConfig{ConfigKey: key, ConfigValue: value, ValueType: "string", IsPublic: 1}).Error; err != nil {
		hf.t.Fatal(err)
	}
}

// ---------------------------------------------------------------------------
// member.php
// ---------------------------------------------------------------------------

func TestLegacyMemberBootstrapCookiesAndMethods(t *testing.T) {
	hf := newLegacyHarness(t)
	jar := newJar(t)
	r := hf.request(jar, http.MethodGet, "/member.php", nil, map[string]string{"X-Request-ID": "legacy-member-test-0001"})
	if r.status != 200 {
		t.Fatalf("GET /member.php = %d body=%s", r.status, r.text())
	}
	j := r.json()
	data, _ := j["data"].(map[string]interface{})
	if j["code"] != float64(1) || j["result"] != float64(1) || data["member"] != nil {
		t.Fatalf("bootstrap payload unexpected: %s", r.text())
	}
	csrf, _ := data["csrf"].(string)
	if len(csrf) != 32 {
		t.Fatalf("csrf length = %d", len(csrf))
	}
	if _, has := data["token"]; has {
		t.Fatal("bootstrap must not expose a token field")
	}
	sessCk := r.cookie("dwz_member")
	if sessCk == nil || !sessCk.HttpOnly || sessCk.SameSite != http.SameSiteLaxMode {
		t.Fatalf("dwz_member cookie flags wrong: %+v", sessCk)
	}
	tokCk := r.cookie("dwz_member_token")
	if tokCk == nil || tokCk.Value != "" || tokCk.MaxAge >= 0 {
		t.Fatalf("unauthenticated bootstrap must clear dwz_member_token, got %+v", tokCk)
	}
	if ct := r.h("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("content-type = %q", ct)
	}
	if cc := r.h("Cache-Control"); !strings.Contains(cc, "no-store") || !strings.Contains(cc, "private") {
		t.Errorf("cache-control = %q", cc)
	}
	if r.h("Pragma") != "no-cache" {
		t.Errorf("pragma = %q", r.h("Pragma"))
	}
	if rid := r.h("X-Request-ID"); rid != "legacy-member-test-0001" {
		t.Errorf("request id should be honoured, got %q", rid)
	}

	// Secure cookie when the request arrived over HTTPS.
	httpsJar := newJar(t)
	r2 := hf.request(httpsJar, http.MethodGet, "/member.php", nil, map[string]string{"X-Forwarded-Proto": "https"})
	ck := r2.cookie("dwz_member")
	if ck == nil || !ck.Secure {
		t.Fatalf("X-Forwarded-Proto https should mark session cookie Secure: %+v", ck)
	}

	// Method gates.
	if r := hf.request(nil, http.MethodGet, "/api.php", nil, nil); r.status != 405 || !strings.Contains(r.h("Allow"), "POST") {
		t.Errorf("GET /api.php = %d allow=%q", r.status, r.h("Allow"))
	}
	if r := hf.request(nil, http.MethodGet, "/batch.php", nil, nil); r.status != 405 || !strings.Contains(r.h("Allow"), "POST") {
		t.Errorf("GET /batch.php = %d allow=%q", r.status, r.h("Allow"))
	}
	if r := hf.request(nil, http.MethodOptions, "/member.php", nil, nil); r.status != 204 || !strings.Contains(r.h("Allow"), "GET") || !strings.Contains(r.h("Allow"), "POST") {
		t.Errorf("OPTIONS /member.php = %d allow=%q", r.status, r.h("Allow"))
	}
	if r := hf.request(nil, http.MethodGet, "/member.php?action=register", nil, nil); r.status != 405 || r.json()["result"] != float64(10010) {
		t.Errorf("GET write action = %d %s", r.status, r.text())
	}
	jar2 := newJar(t)
	if r := hf.request(jar2, http.MethodGet, "/member.php?action=my_links", nil, nil); r.status != 401 || r.json()["result"] != float64(10015) {
		t.Errorf("GET my_links anonymous = %d %s", r.status, r.text())
	}
	// GET write action via PUT/DELETE also rejected.
	if r := hf.request(nil, http.MethodPut, "/member.php", nil, nil); r.status != 405 {
		t.Errorf("PUT /member.php = %d", r.status)
	}
}

func TestLegacyMemberRegisterLoginPasswordEmailAndClose(t *testing.T) {
	hf := newLegacyHarness(t)
	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)

	// CSRF missing → 403
	if r := hf.memberPost(jar, "", url.Values{"action": {"register"}}); r.status != 403 || r.json()["result"] != float64(10020) {
		t.Fatalf("register without CSRF = %d %s", r.status, r.text())
	}
	// missing agreement
	if r := hf.memberPost(jar, csrf, url.Values{"action": {"register"}, "username": {"noagree"}, "email": {"noagree@example.com"}, "password": {"Passw0rd!123"}}); r.status != 400 || r.json()["result"] != float64(10021) {
		t.Fatalf("register without agree = %d %s", r.status, r.text())
	}
	// weak password (no digit)
	if r := hf.memberPost(jar, csrf, url.Values{"action": {"register"}, "agree": {"1"}, "username": {"weakuser"}, "email": {"weak@example.com"}, "password": {"weakpassword"}}); r.status != 400 || r.json()["result"] != float64(10016) {
		t.Fatalf("register weak password = %d %s", r.status, r.text())
	}
	// invalid username chars and email
	if r := hf.memberPost(jar, csrf, url.Values{"action": {"register"}, "agree": {"1"}, "username": {"a"}, "email": {"a@example.com"}, "password": {"Passw0rd!123"}}); r.status != 400 || r.json()["result"] != float64(10016) {
		t.Errorf("short username accepted: %d %s", r.status, r.text())
	}
	if r := hf.memberPost(jar, csrf, url.Values{"action": {"register"}, "agree": {"1"}, "username": {"bad mail"}, "email": {"a@example.com"}, "password": {"Passw0rd!123"}}); r.status != 400 || r.json()["result"] != float64(10016) {
		t.Errorf("bad username accepted: %d %s", r.status, r.text())
	}
	if r := hf.memberPost(jar, csrf, url.Values{"action": {"register"}, "agree": {"1"}, "username": {"mailbad"}, "email": {"not-an-email"}, "password": {"Passw0rd!123"}}); r.status != 400 || r.json()["result"] != float64(10016) {
		t.Errorf("bad email accepted: %d %s", r.status, r.text())
	}

	// Successful registration → auto login + JWT cookie only (no token JSON).
	reg, _ := hf.registerMember(jar, "legacyuser", "Passw0rd!123")
	regJSON := reg.json()
	regData, _ := regJSON["data"].(map[string]interface{})
	member, _ := regData["member"].(map[string]interface{})
	if reg.status != 200 || regJSON["result"] != float64(1) || member["username"] != "legacyuser" || member["email_verified"] != float64(0) {
		t.Fatalf("register failed: %d %s", reg.status, reg.text())
	}
	if _, has := regData["token"]; has {
		t.Fatal("register JSON must not expose token")
	}
	if _, has := regData["member"].(map[string]interface{})["token_version"]; !has {
		t.Fatal("member view missing token_version")
	}
	tokCk := reg.cookie("dwz_member_token")
	if tokCk == nil || !tokCk.HttpOnly || tokCk.SameSite != http.SameSiteLaxMode || tokCk.Value == "" || strings.Count(tokCk.Value, ".") != 2 {
		t.Fatalf("register token cookie wrong: %+v", tokCk)
	}
	memberJWT := tokCk.Value
	claims, err := pkg.ParseMemberToken(memberJWT)
	if err != nil || claims.MemberID != uint64(member["id"].(float64)) || claims.Username != "legacyuser" {
		t.Fatalf("issued JWT invalid: %+v err=%v", claims, err)
	}
	if claims.ID == "" {
		t.Fatal("issued JWT must carry a jti bound to member_sessions")
	}

	// Duplicate registration uses unified message (no enumeration).
	jarDup := newJar(t)
	_, csrfDup := hf.freshCSRF(jarDup)
	dup := hf.memberPost(jarDup, csrfDup, url.Values{"action": {"register"}, "agree": {"1"}, "username": {"legacyuser"}, "email": {"other@example.com"}, "password": {"Passw0rd!123"}})
	if dup.status != 400 || dup.json()["result"] != float64(10017) || !strings.Contains(dup.text(), "注册信息已被占用") {
		t.Fatalf("duplicate register = %d %s", dup.status, dup.text())
	}

	// Logged-in session bootstrap returns member and refreshes token cookie.
	rSess, csrfSession := hf.freshCSRF(jar)
	sessData, _ := rSess.json()["data"].(map[string]interface{})
	sessMember, _ := sessData["member"].(map[string]interface{})
	if rSess.status != 200 || sessMember["username"] != "legacyuser" || csrfSession == "" {
		t.Fatalf("session bootstrap failed: %d %s", rSess.status, rSess.text())
	}
	if sessData["require_registration"] != false || sessData["batch_max"] != float64(100) {
		t.Errorf("session flags unexpected: %v", sessData)
	}
	// A second CSRF fetch keeps the same token (stable across tabs/pages).
	_, csrfAgain := hf.freshCSRF(jar)
	if csrfAgain != csrfSession {
		t.Errorf("csrf rotated between GETs: %q vs %q", csrfSession, csrfAgain)
	}

	// Logout revokes only the current jti; old JWT dies immediately.
	logout := hf.memberPost(jar, csrfSession, url.Values{"action": {"logout"}})
	if logout.status != 200 || logout.json()["result"] != float64(1) {
		t.Fatalf("logout = %d %s", logout.status, logout.text())
	}
	if ck := logout.cookie("dwz_member_token"); ck == nil || ck.MaxAge >= 0 {
		t.Errorf("logout should clear token cookie: %+v", ck)
	}
	if _, err := pkg.ParseMemberToken(memberJWT); err == nil {
		// JWT parsing itself still succeeds (signed), but token_version/jti
		// validation must reject it. Verify through the handler + member_sessions.
		if _, cur := func() (legacyResp, *model.Member) {
			return hf.request(jar, http.MethodGet, "/member.php", nil, nil), hf.h.findActiveMemberByID(claims.MemberID)
		}(); cur == nil {
			t.Fatal("expected member present in DB")
		}
	}
	// Reusing the old JWT via Authorization on /member/api/me is covered by
	// member_security_test.py; here verify the old session cookie yields nil.
	rAfter := hf.request(jar, http.MethodGet, "/member.php", nil, nil)
	afterData, _ := rAfter.json()["data"].(map[string]interface{})
	if afterData["member"] != nil {
		t.Fatalf("logged-out session still authenticated: %s", rAfter.text())
	}

	// Login with wrong password / unknown user / correct password.
	jarLogin := newJar(t)
	_, csrfLogin := hf.freshCSRF(jarLogin)
	wrong := hf.memberPost(jarLogin, csrfLogin, url.Values{"action": {"login"}, "username": {"legacyuser"}, "password": {"WrongPass9"}})
	if wrong.status != 401 || wrong.json()["result"] != float64(10018) {
		t.Fatalf("wrong password login = %d %s", wrong.status, wrong.text())
	}
	unknown := hf.memberPost(jarLogin, csrfLogin, url.Values{"action": {"login"}, "username": {"nouser"}, "password": {"WrongPass9"}})
	if unknown.status != 401 || unknown.json()["result"] != float64(10018) {
		t.Fatalf("unknown user login = %d %s", unknown.status, unknown.text())
	}
	okLogin := hf.memberPost(jarLogin, csrfLogin, url.Values{"action": {"login"}, "username": {"legacyuser"}, "password": {"Passw0rd!123"}})
	okData, _ := okLogin.json()["data"].(map[string]interface{})
	if okLogin.status != 200 || okLogin.json()["result"] != float64(1) || okLogin.cookie("dwz_member_token") == nil || okData["member"] == nil {
		t.Fatalf("login failed: %d %s", okLogin.status, okLogin.text())
	}
	if _, has := okData["token"]; has {
		t.Fatal("login JSON must not expose token")
	}
	loginJWT := okLogin.cookie("dwz_member_token").Value
	_ = loginJWT

	// Change password: wrong current, weak new, missing 2FA not applicable.
	if r := hf.memberPost(jarLogin, csrfLogin, url.Values{"action": {"change_password"}, "current_password": {"WrongPass9"}, "new_password": {"NewPassw0rd!456"}}); r.status != 422 || r.json()["result"] != float64(10022) {
		t.Fatalf("change_password wrong current = %d %s", r.status, r.text())
	}
	if r := hf.memberPost(jarLogin, csrfLogin, url.Values{"action": {"change_password"}, "current_password": {"Passw0rd!123"}, "new_password": {"short"}}); r.status != 422 || r.json()["result"] != float64(10021) {
		t.Fatalf("change_password weak new = %d %s", r.status, r.text())
	}
	// Reload session because currentMember check happens per request; jarLogin is valid.
	// csrfLogin stays valid because we keep calling fresh session? Use fresh CSRF for safety.
	_, csrfLogin = hf.freshCSRF(jarLogin)
	chg := hf.memberPost(jarLogin, csrfLogin, url.Values{"action": {"change_password"}, "current_password": {"Passw0rd!123"}, "new_password": {"NewPassw0rd!456"}})
	chgData, _ := chg.json()["data"].(map[string]interface{})
	if chg.status != 200 || chgData["must_login"] != true || chg.cookie("dwz_member_token").MaxAge >= 0 {
		t.Fatalf("change_password = %d %s", chg.status, chg.text())
	}
	if r := hf.request(jarLogin, http.MethodGet, "/member.php", nil, nil); func() bool {
		d, _ := r.json()["data"].(map[string]interface{})
		return d["member"] != nil
	}() {
		t.Fatal("session must be destroyed after password change")
	}

	// Old password fails, new password logs in.
	jarPw := newJar(t)
	_, csrfPw := hf.freshCSRF(jarPw)
	if r := hf.memberPost(jarPw, csrfPw, url.Values{"action": {"login"}, "username": {"legacyuser"}, "password": {"Passw0rd!123"}}); r.status != 401 {
		t.Fatalf("old password still works: %d", r.status)
	}
	login2 := hf.memberPost(jarPw, csrfPw, url.Values{"action": {"login"}, "username": {"legacyuser"}, "password": {"NewPassw0rd!456"}})
	if login2.status != 200 {
		t.Fatalf("new password login failed: %d %s", login2.status, login2.text())
	}

	// Change email validation and success.
	_, csrfPw = hf.freshCSRF(jarPw)
	if r := hf.memberPost(jarPw, csrfPw, url.Values{"action": {"change_email"}, "password": {"WrongPass9"}, "email": {"x@example.com"}}); r.status != 422 || r.json()["result"] != float64(10022) {
		t.Errorf("change_email wrong password = %d %s", r.status, r.text())
	}
	if r := hf.memberPost(jarPw, csrfPw, url.Values{"action": {"change_email"}, "password": {"NewPassw0rd!456"}, "email": {"not-an-email"}}); r.status != 422 || r.json()["result"] != float64(10023) {
		t.Errorf("change_email invalid = %d %s", r.status, r.text())
	}
	chgEmail := hf.memberPost(jarPw, csrfPw, url.Values{"action": {"change_email"}, "password": {"NewPassw0rd!456"}, "email": {"Legacy.New@Example.com"}})
	chgEmailData, _ := chgEmail.json()["data"].(map[string]interface{})
	if chgEmail.status != 200 || chgEmailData["must_login"] != true {
		t.Fatalf("change_email = %d %s", chgEmail.status, chgEmail.text())
	}
	// New login uses new email? Login is by username; verify profile via session.
	jarEmail := newJar(t)
	_, csrfEmail := hf.freshCSRF(jarEmail)
	if r := hf.memberPost(jarEmail, csrfEmail, url.Values{"action": {"login"}, "username": {"legacyuser"}, "password": {"NewPassw0rd!456"}}); r.status != 200 {
		t.Fatalf("login after email change: %d %s", r.status, r.text())
	}
	rMe := hf.request(jarEmail, http.MethodGet, "/member.php", nil, nil)
	me, _ := func() (map[string]interface{}, bool) {
		d, _ := rMe.json()["data"].(map[string]interface{})
		m, ok := d["member"].(map[string]interface{})
		return m, ok
	}()
	if me["email"] != "legacy.new@example.com" || me["email_verified"] != float64(0) {
		t.Fatalf("email change not reflected: %v", me)
	}

	// Create a link owned by this member to test my_links + close_account cascade.
	linkForm := url.Values{"url": {"https://example.com/owned-close"}, "csrf": {csrfEmail}}
	createResp := hf.request(jarEmail, http.MethodPost, "/api.php", linkForm, nil)
	ownedUID, _ := createResp.json()["code"].(string)
	if createResp.status != 200 || ownedUID == "" {
		t.Fatalf("member link create failed: %d %s", createResp.status, createResp.text())
	}
	// my_links via GET with session.
	myLinks := hf.request(jarEmail, http.MethodGet, "/member.php?action=my_links&page=1&per_page=10", nil, nil)
	myData, _ := myLinks.json()["data"].(map[string]interface{})
	list, _ := myData["list"].([]interface{})
	if myLinks.status != 200 || len(list) != 1 || myData["total"] != float64(1) {
		t.Fatalf("my_links mismatch: %d %s", myLinks.status, myLinks.text())
	}
	first, _ := list[0].(map[string]interface{})
	if first["uid"] != ownedUID || !strings.HasSuffix(first["short_url"].(string), "/"+ownedUID) {
		t.Errorf("my_links row wrong: %v", first)
	}

	// Close account: confirm must be exact, password checked after confirm.
	_, csrfEmail = hf.freshCSRF(jarEmail)
	if r := hf.memberPost(jarEmail, csrfEmail, url.Values{"action": {"close_account"}, "password": {"NewPassw0rd!456"}, "confirm": {"delete"}}); r.status != 422 || r.json()["result"] != float64(10025) {
		t.Fatalf("close wrong confirm = %d %s", r.status, r.text())
	}
	if r := hf.memberPost(jarEmail, csrfEmail, url.Values{"action": {"close_account"}, "password": {"WrongPass9"}, "confirm": {"DELETE"}}); r.status != 422 || r.json()["result"] != float64(10022) {
		t.Fatalf("close wrong password = %d %s", r.status, r.text())
	}
	closed := hf.memberPost(jarEmail, csrfEmail, url.Values{"action": {"close_account"}, "password": {"NewPassw0rd!456"}, "confirm": {"DELETE"}})
	if closed.status != 200 || closed.json()["result"] != float64(1) {
		t.Fatalf("close account = %d %s", closed.status, closed.text())
	}
	var row model.ShortUrl
	if err := hf.db.Where("uid = ?", ownedUID).First(&row).Error; err != nil || row.Status != 0 {
		t.Errorf("owned link not disabled: %+v err=%v", row, err)
	}
	var wstatus int
	_ = hf.db.Raw("SELECT status FROM wjoy_log WHERE uid = ?", ownedUID).Scan(&wstatus).Error
	if wstatus != 0 {
		t.Errorf("wjoy_log status not disabled: %d", wstatus)
	}
	// Closed account cannot log in again.
	jarDead := newJar(t)
	_, csrfDead := hf.freshCSRF(jarDead)
	dead := hf.memberPost(jarDead, csrfDead, url.Values{"action": {"login"}, "username": {"legacyuser"}, "password": {"NewPassw0rd!456"}})
	if dead.status != 401 || dead.json()["result"] != float64(10019) {
		t.Fatalf("closed account login = %d %s", dead.status, dead.text())
	}
}

func TestLegacyMemberTwoFactorAndRateLimits(t *testing.T) {
	hf := newLegacyHarness(t)
	jar := newJar(t)
	reg, _ := hf.registerMember(jar, "totpuser", "Passw0rd!123")
	if reg.status != 200 {
		t.Fatalf("register: %d %s", reg.status, reg.text())
	}
	var m model.Member
	if err := hf.db.Where("username = ?", "totpuser").First(&m).Error; err != nil {
		t.Fatal(err)
	}

	// Enable TOTP for the member the same way the Go security service stores it.
	secret, err := pkg.GenerateTotpSecretFor(m.Username)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := pkg.MemberTotpEncrypt(secret, config.Get().JWT.MemberSecret)
	if err != nil {
		t.Fatal(err)
	}
	codes, _ := pkg.GenerateRecoveryCodes(8)
	codesJSON, _ := pkg.RecoveryCodesJSON(codes)
	if err := hf.h.memberRepo.SetTotp(m.ID, enc, 1, codesJSON, nil); err != nil {
		t.Fatal(err)
	}

	jar2 := newJar(t)
	_, csrf2 := hf.freshCSRF(jar2)
	need := hf.memberPost(jar2, csrf2, url.Values{"action": {"login"}, "username": {"totpuser"}, "password": {"Passw0rd!123"}})
	needData, _ := need.json()["data"].(map[string]interface{})
	if need.status != 401 || need.json()["result"] != float64(10026) || needData["totp_required"] != true {
		t.Fatalf("2FA required response wrong: %d %s", need.status, need.text())
	}
	wrong := hf.memberPost(jar2, csrf2, url.Values{"action": {"login"}, "username": {"totpuser"}, "password": {"Passw0rd!123"}, "totp_code": {"000000"}})
	if wrong.status != 401 || wrong.json()["result"] != float64(10027) {
		t.Fatalf("wrong TOTP = %d %s", wrong.status, wrong.text())
	}
	code, err := legacyTestTOTP(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	good := hf.memberPost(jar2, csrf2, url.Values{"action": {"login"}, "username": {"totpuser"}, "password": {"Passw0rd!123"}, "totp_code": {code}})
	if good.status != 200 || good.cookie("dwz_member_token") == nil {
		t.Fatalf("correct TOTP login = %d %s", good.status, good.text())
	}

	// Recovery code: loose formatting works once, replay fails.
	jar3 := newJar(t)
	_, csrf3 := hf.freshCSRF(jar3)
	loose := strings.ToLower(strings.ReplaceAll(codes[0], "-", " "))
	rec := hf.memberPost(jar3, csrf3, url.Values{"action": {"login"}, "username": {"totpuser"}, "password": {"Passw0rd!123"}, "recovery_code": {loose}})
	if rec.status != 200 {
		t.Fatalf("recovery code login = %d %s", rec.status, rec.text())
	}
	jar4 := newJar(t)
	_, csrf4 := hf.freshCSRF(jar4)
	replay := hf.memberPost(jar4, csrf4, url.Values{"action": {"login"}, "username": {"totpuser"}, "password": {"Passw0rd!123"}, "recovery_code": {codes[0]}})
	if replay.status != 401 || replay.json()["result"] != float64(10027) {
		t.Fatalf("recovery replay = %d %s", replay.status, replay.text())
	}

	// Sensitive action requires second factor; success requires a fresh TOTP.
	_, csrf2 = hf.freshCSRF(jar2)
	noSF := hf.memberPost(jar2, csrf2, url.Values{"action": {"change_password"}, "current_password": {"Passw0rd!123"}, "new_password": {"NewPassw0rd!456"}})
	noSFData, _ := noSF.json()["data"].(map[string]interface{})
	if noSF.status != 422 || noSF.json()["result"] != float64(10026) || noSFData["totp_required"] != true {
		t.Fatalf("change_password without 2FA = %d %s", noSF.status, noSF.text())
	}
	badSF := hf.memberPost(jar2, csrf2, url.Values{"action": {"change_password"}, "current_password": {"Passw0rd!123"}, "new_password": {"NewPassw0rd!456"}, "totp_code": {"000000"}})
	if badSF.status != 422 || badSF.json()["result"] != float64(10027) {
		t.Fatalf("change_password wrong 2FA = %d %s", badSF.status, badSF.text())
	}
	code2, _ := legacyTestTOTP(secret, time.Now())
	okSF := hf.memberPost(jar2, csrf2, url.Values{"action": {"change_password"}, "current_password": {"Passw0rd!123"}, "new_password": {"NewPassw0rd!456"}, "totp_code": {code2}})
	if okSF.status != 200 {
		t.Fatalf("change_password with 2FA = %d %s", okSF.status, okSF.text())
	}

	// Per-IP login rate limit (20/min) and account lockout (8 failures).
	hf.counter = newLegacyMemCounter()
	hf.h.limiter = pkg.NewRateLimiterWithCounter(hf.counter)
	jarRL := newJar(t)
	_, csrfRL := hf.freshCSRF(jarRL)
	got429 := false
	for i := 0; i < 25; i++ {
		r := hf.memberPost(jarRL, csrfRL, url.Values{"action": {"login"}, "username": {"rluser"}, "password": {"WrongPass9"}})
		if r.status == 429 {
			got429 = true
			break
		}
	}
	if !got429 {
		t.Fatal("member.login IP limiter did not trigger 429")
	}

	// Account lockout is fail-closed and bounded to 8 attempts/15min.
	hf.counter = newLegacyMemCounter()
	hf.h.limiter = pkg.NewRateLimiterWithCounter(hf.counter)
	hf.registerMember(newJar(t), "lockuser", "Passw0rd!123")
	jarLock := newJar(t)
	_, csrfLock := hf.freshCSRF(jarLock)
	var lockResp legacyResp
	for i := 0; i < 9; i++ {
		lockResp = hf.memberPost(jarLock, csrfLock, url.Values{"action": {"login"}, "username": {"lockuser"}, "password": {"WrongPass9"}})
	}
	if lockResp.json()["result"] != float64(10021) || !strings.Contains(lockResp.text(), "临时锁定") {
		t.Fatalf("account lockout response = %d %s", lockResp.status, lockResp.text())
	}

	// Register IP rate limit (10/h).
	hf.counter = newLegacyMemCounter()
	hf.h.limiter = pkg.NewRateLimiterWithCounter(hf.counter)
	jarReg := newJar(t)
	_, csrfReg := hf.freshCSRF(jarReg)
	var regRL legacyResp
	for i := 0; i < 12; i++ {
		regRL = hf.memberPost(jarReg, csrfReg, url.Values{"action": {"register"}, "agree": {"0"}})
	}
	if regRL.status != 429 || regRL.json()["result"] != float64(10005) {
		t.Fatalf("register IP limiter response = %d %s", regRL.status, regRL.text())
	}
}

// legacyTestTOTP generates a 6-digit TOTP from a base32 secret using the same
// library the server validates with.
func legacyTestTOTP(secret string, at time.Time) (string, error) {
	return totp.GenerateCode(secret, at)
}

// ---------------------------------------------------------------------------
// api.php
// ---------------------------------------------------------------------------

func TestLegacyAPICreateGuestAndValidation(t *testing.T) {
	hf := newLegacyHarness(t)
	target := "https://example.com/legacy-guest"
	r := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {target}}, nil)
	j := r.json()
	uid, _ := j["code"].(string)
	token, _ := j["claim_token"].(string)
	if r.status != 200 || j["result"] != float64(1) || j["state"] != "created" || len(uid) != 6 || len(token) != 48 {
		t.Fatalf("guest create = %d %s", r.status, r.text())
	}
	if !strings.HasPrefix(j["short_url"].(string), "http://example.test/") {
		t.Errorf("short_url = %v", j["short_url"])
	}
	// claim_token hash stored (never plaintext) and password hash bcrypt.
	var row model.ShortUrl
	if err := hf.db.Where("uid = ?", uid).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.ClaimTokenHash != legacySHA256Hex(token) || row.ClaimTokenHash == token {
		t.Errorf("claim token hash mismatch: %q", row.ClaimTokenHash)
	}
	if row.MemberID != nil || row.Source != "web" || row.WorkspaceID != 1 {
		t.Errorf("guest row fields wrong: %+v", row)
	}
	var wrow struct{ UID string }
	if err := hf.db.Raw("SELECT uid FROM wjoy_log WHERE uid = ?", uid).Scan(&wrow).Error; err != nil || wrow.UID != uid {
		t.Errorf("wjoy_log mirror missing: %v %q", err, wrow.UID)
	}

	// Repeat submit returns same uid, state existence and no claim_token.
	r2 := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {target}}, nil)
	j2 := r2.json()
	if r2.status != 200 || j2["state"] != "existence" || j2["code"] != uid {
		t.Fatalf("repeat submit = %d %s", r2.status, r2.text())
	}
	if _, has := j2["claim_token"]; has {
		t.Fatalf("repeat submit leaked claim_token: %s", r2.text())
	}

	// txt format returns only the short URL.
	txtTarget := "https://example.com/legacy-txt"
	rTxt := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {txtTarget}, "format": {"txt"}}, nil)
	body := strings.TrimSpace(rTxt.text())
	if rTxt.status != 200 || !strings.HasPrefix(body, "http") || strings.Contains(body, "claim_token") || strings.Contains(body, "\n") {
		t.Fatalf("txt output = %d %q", rTxt.status, body)
	}

	// Password-protected + expire days persisted.
	rPw := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {"https://example.com/legacy-pw"}, "password": {"Pw1234!"}, "expire": {"7"}}, nil)
	pwUID, _ := rPw.json()["code"].(string)
	if rPw.status != 200 || pwUID == "" {
		t.Fatalf("pw create = %d %s", rPw.status, rPw.text())
	}
	var pwRow model.ShortUrl
	if err := hf.db.Where("uid = ?", pwUID).First(&pwRow).Error; err != nil {
		t.Fatal(err)
	}
	if pwRow.PasswordHash == "" || pwRow.PasswordHash == "Pw1234!" || !strings.HasPrefix(pwRow.PasswordHash, "$2") {
		t.Errorf("password not hashed: %q", pwRow.PasswordHash)
	}
	if pwRow.ExpireAt == nil || !pwRow.ExpireAt.After(time.Now().Add(6*24*time.Hour)) {
		t.Errorf("expire_at not persisted: %v", pwRow.ExpireAt)
	}

	// Custom code success + conflict + format + reserved.
	customCode := "promo" + legacyRandomHex(4)
	rCustom := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {"https://example.com/legacy-custom"}, "custom": {customCode}}, nil)
	if rCustom.status != 200 || rCustom.json()["code"] != customCode {
		t.Fatalf("custom create = %d %s", rCustom.status, rCustom.text())
	}
	rConflict := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {"https://example.com/legacy-custom-2"}, "custom": {customCode}}, nil)
	if rConflict.status != 409 || rConflict.json()["result"] != float64(10007) {
		t.Fatalf("custom conflict = %d %s", rConflict.status, rConflict.text())
	}
	rHashConflict := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {"https://example.com/legacy-custom"}, "custom": {"othercode1"}}, nil)
	if rHashConflict.status != 409 || rHashConflict.json()["result"] != float64(10013) {
		t.Fatalf("hash+custom conflict = %d %s", rHashConflict.status, rHashConflict.text())
	}
	for _, badCustom := range []string{"ab", "ABCDEF", "member", "promo/bad path!"} {
		rr := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {"https://example.com/legacy-bad-custom"}, "custom": {badCustom}}, nil)
		if rr.status != 422 || rr.json()["result"] != float64(10006) {
			t.Errorf("custom %q accepted: %d %s", badCustom, rr.status, rr.text())
		}
	}

	// URL / expire / limits validation (reset the API bucket so the validation
	// matrix is not cut short by the 20/min anonymous limit).
	hf.counter = newLegacyMemCounter()
	hf.h.limiter = pkg.NewRateLimiterWithCounter(hf.counter)
	cases := []struct {
		name   string
		form   url.Values
		status int
		result float64
	}{
		{"empty url", url.Values{"url": {""}}, 400, 10001},
		{"javascript", url.Values{"url": {"javascript:alert(1)"}}, 400, 10002},
		{"space in url", url.Values{"url": {"https://example.com/a b"}}, 400, 10002},
		{"private host", url.Values{"url": {"http://127.0.0.1/x"}}, 400, 10004},
		{"bad expire", url.Values{"url": {"https://example.com/e1"}, "expire": {"3"}}, 422, 10008},
		{"bad max_visits zero", url.Values{"url": {"https://example.com/e2"}, "max_visits": {"0"}}, 422, 10008},
		{"bad max_visits text", url.Values{"url": {"https://example.com/e3"}, "max_visits": {"abc"}}, 422, 10008},
		{"bad start_at", url.Values{"url": {"https://example.com/e4"}, "start_at": {"not-a-date"}}, 422, 10008},
		{"start_at after expire", url.Values{"url": {"https://example.com/e5"}, "expire": {"1"}, "start_at": {"2099-01-01 00:00:00"}}, 422, 10008},
		{"violation blocked", url.Values{"url": {"https://example.com/casino-win"}}, 422, 10014},
	}
	for _, tc := range cases {
		rr := hf.request(nil, http.MethodPost, "/api.php", tc.form, nil)
		if rr.status != tc.status || rr.json()["result"] != tc.result {
			t.Errorf("%s: got %d %s, want %d result %v", tc.name, rr.status, rr.text(), tc.status, tc.result)
		}
	}
	// Violation was logged for manual review.
	var vcount int64
	_ = hf.db.Model(&model.ViolationReview{}).Where("source = ? AND url LIKE ?", "api", "%casino-win%").Count(&vcount).Error
	if vcount != 1 {
		t.Errorf("blocked URL not recorded in violation_reviews: %d", vcount)
	}

	// start_at + max_visits persist on the admin row.
	future := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	rLim := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {"https://example.com/legacy-lim"}, "max_visits": {"1"}, "start_at": {future}}, nil)
	limUID, _ := rLim.json()["code"].(string)
	if rLim.status != 200 || limUID == "" {
		t.Fatalf("limited create = %d %s", rLim.status, rLim.text())
	}
	var limRow model.ShortUrl
	_ = hf.db.Where("uid = ?", limUID).First(&limRow).Error
	if limRow.MaxVisits == nil || *limRow.MaxVisits != 1 || limRow.StartAt == nil {
		t.Errorf("limit fields not persisted: %+v", limRow)
	}

	// Renewal: expired existing link with expire>0 extends expire_at.
	var expired model.ShortUrl
	_ = hf.db.Where("uid = ?", pwUID).First(&expired).Error
	past := time.Now().Add(-24 * time.Hour)
	_ = hf.db.Model(&model.ShortUrl{}).Where("id = ?", expired.ID).Update("expire_at", past).Error
	_ = hf.db.Table("wjoy_log").Where("uid = ?", pwUID).Update("expire_at", past).Error
	renew := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {"https://example.com/legacy-pw"}, "expire": {"7"}}, nil)
	if renew.status != 200 || renew.json()["state"] != "renewed" || renew.json()["code"] != pwUID {
		t.Fatalf("expired renewal = %d %s", renew.status, renew.text())
	}
}

func TestLegacyAPIMemberSessionCSRFAndDomain(t *testing.T) {
	hf := newLegacyHarness(t)
	// Seed a bound domain for the logged-in member.
	dom := model.Domain{WorkspaceID: 1, Domain: "s.example.net", Scheme: "https", Status: 1}
	if err := hf.db.Create(&dom).Error; err != nil {
		t.Fatal(err)
	}
	jar := newJar(t)
	reg, _ := hf.registerMember(jar, "apiuser", "Passw0rd!123")
	if reg.status != 200 {
		t.Fatalf("register: %d %s", reg.status, reg.text())
	}
	var m model.Member
	_ = hf.db.Where("username = ?", "apiuser").First(&m).Error
	_, csrf := hf.freshCSRF(jar)
	target := "https://example.com/member-owned-target"

	if r := hf.request(jar, http.MethodPost, "/api.php", url.Values{"url": {target}}, nil); r.status != 403 || r.json()["result"] != float64(10020) {
		t.Fatalf("member api without csrf = %d %s", r.status, r.text())
	}
	r := hf.request(jar, http.MethodPost, "/api.php", url.Values{"url": {target}, "csrf": {csrf}, "domain": {fmt.Sprint(dom.ID)}}, nil)
	j := r.json()
	uid, _ := j["code"].(string)
	if r.status != 200 || j["result"] != float64(1) || uid == "" {
		t.Fatalf("member api create = %d %s", r.status, r.text())
	}
	if strings.Contains(r.text(), "claim_token") {
		t.Errorf("member create must not return claim_token: %s", r.text())
	}
	if j["short_url"] != "https://s.example.net/"+uid {
		t.Errorf("domain short_url = %v", j["short_url"])
	}
	var row model.ShortUrl
	_ = hf.db.Where("uid = ?", uid).First(&row).Error
	if row.MemberID == nil || *row.MemberID != m.ID || row.DomainID == nil || *row.DomainID != dom.ID {
		t.Errorf("member ownership/domain not persisted: %+v", row)
	}
	// Anonymous caller cannot use domain selection.
	rAnon := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {"https://example.com/anon-domain-ignored"}, "domain": {fmt.Sprint(dom.ID)}}, nil)
	if strings.Contains(rAnon.json()["short_url"].(string), "s.example.net") {
		t.Errorf("anonymous domain should be ignored: %v", rAnon.json()["short_url"])
	}
}

func TestLegacyAPIConfigSwitches(t *testing.T) {
	hf := newLegacyHarness(t)
	if err := hf.db.Create(&model.SystemConfig{ConfigKey: "shorturl.require_registration", ConfigValue: "true", ValueType: "bool"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := hf.db.Create(&model.SystemConfig{ConfigKey: "shorturl.allow_custom_code", ConfigValue: "false", ValueType: "bool"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := hf.db.Create(&model.SystemConfig{ConfigKey: "shorturl.default_expire_days", ConfigValue: "7", ValueType: "int"}).Error; err != nil {
		t.Fatal(err)
	}
	hf.h.runtimeCfg = service.NewRuntimeConfig(repository.NewConfigRepo(hf.db), nil)

	if r := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {"https://example.com/anon-blocked"}}, nil); r.status != 401 || r.json()["result"] != float64(10015) {
		t.Fatalf("require_registration gate = %d %s", r.status, r.text())
	}
	jar := newJar(t)
	if reg, _ := hf.registerMember(jar, "cfguser", "Passw0rd!123"); reg.status != 200 {
		t.Fatalf("register: %d", reg.status)
	}
	_, csrf := hf.freshCSRF(jar)
	if r := hf.request(jar, http.MethodPost, "/api.php", url.Values{"url": {"https://example.com/m-custom-block"}, "custom": {"mycode123"}, "csrf": {csrf}}, nil); r.status != 422 || r.json()["result"] != float64(10006) || !strings.Contains(r.text(), "关闭自定义短码") {
		t.Fatalf("allow_custom_code gate = %d %s", r.status, r.text())
	}
	// Default expire from config (7 days) applied when expire omitted.
	r := hf.request(jar, http.MethodPost, "/api.php", url.Values{"url": {"https://example.com/m-default-expire"}, "csrf": {csrf}}, nil)
	uid, _ := r.json()["code"].(string)
	if r.status != 200 || uid == "" {
		t.Fatalf("member create with default expire = %d %s", r.status, r.text())
	}
	var row model.ShortUrl
	_ = hf.db.Where("uid = ?", uid).First(&row).Error
	if row.ExpireAt == nil || !row.ExpireAt.After(time.Now().Add(6*24*time.Hour)) {
		t.Errorf("default_expire_days not applied: %v", row.ExpireAt)
	}
}

// ---------------------------------------------------------------------------
// batch.php
// ---------------------------------------------------------------------------

func TestLegacyBatchFlow(t *testing.T) {
	hf := newLegacyHarness(t)
	jar := newJar(t)
	// Anonymous → 401.
	if r := hf.request(nil, http.MethodPost, "/batch.php", url.Values{"urls": {"https://example.com/x"}, "csrf": {"x"}}, nil); r.status != 401 || r.json()["result"] != float64(10015) {
		t.Fatalf("anonymous batch = %d %s", r.status, r.text())
	}
	reg, _ := hf.registerMember(jar, "batchuser", "Passw0rd!123")
	if reg.status != 200 {
		t.Fatalf("register: %d %s", reg.status, reg.text())
	}
	_, csrf := hf.freshCSRF(jar)
	// Unverified email gate.
	if r := hf.request(jar, http.MethodPost, "/batch.php", url.Values{"urls": {"https://example.com/b1"}, "csrf": {csrf}}, nil); r.status != 403 || r.json()["result"] != float64(10022) {
		t.Fatalf("unverified batch = %d %s", r.status, r.text())
	}
	// Admin verifies the email.
	if err := hf.db.Model(&model.Member{}).Where("username = ?", "batchuser").Update("email_verified", 1).Error; err != nil {
		t.Fatal(err)
	}
	// Missing CSRF → 403.
	if r := hf.request(jar, http.MethodPost, "/batch.php", url.Values{"urls": {"https://example.com/b1"}}, nil); r.status != 403 || r.json()["result"] != float64(10020) {
		t.Fatalf("batch without csrf = %d %s", r.status, r.text())
	}
	// Password too long.
	longPw := strings.Repeat("x", 73)
	if r := hf.request(jar, http.MethodPost, "/batch.php", url.Values{"urls": {"https://example.com/b1"}, "password": {longPw}, "csrf": {csrf}}, nil); r.status != 422 || r.json()["result"] != float64(10008) {
		t.Fatalf("batch long password = %d %s", r.status, r.text())
	}
	// Empty urls.
	if r := hf.request(jar, http.MethodPost, "/batch.php", url.Values{"urls": {"  \n  "}, "csrf": {csrf}}, nil); r.status != 400 || r.json()["result"] != float64(10001) {
		t.Fatalf("batch empty = %d %s", r.status, r.text())
	}
	// Huge payload.
	big := strings.Repeat("https://example.com/x\n", 12000)
	if r := hf.request(jar, http.MethodPost, "/batch.php", url.Values{"urls": {big}, "csrf": {csrf}}, nil); r.status != 413 || r.json()["result"] != float64(10011) {
		t.Fatalf("batch too large = %d %s", r.status, r.text())
	}
	// Over the configured limit by one (batch.max_urls default 100).
	var lines []string
	for i := 0; i < 101; i++ {
		lines = append(lines, fmt.Sprintf("https://example.com/over-%d", i))
	}
	over := hf.request(jar, http.MethodPost, "/batch.php", url.Values{"urls": {strings.Join(lines, "\n")}, "csrf": {csrf}}, nil)
	overData, _ := over.json()["data"].(map[string]interface{})
	if over.status != 422 || over.json()["result"] != float64(10012) || overData["submitted"] != float64(101) || overData["maximum"] != float64(100) || overData["excess"] != float64(1) {
		t.Fatalf("batch over limit = %d %s", over.status, over.text())
	}

	// Mixed batch: valid, valid, invalid, duplicate, blocked, password.
	b1 := "https://example.com/batch-a"
	b2 := "https://example.com/batch-b"
	b3 := "https://example.com/batch-pw"
	form := url.Values{
		"urls": {strings.Join([]string{b1, b2, "not-a-url", b1, "https://example.com/casino"}, "\n")},
		"csrf": {csrf},
	}
	rr := hf.request(jar, http.MethodPost, "/batch.php", form, nil)
	items := rr.array()
	if rr.status != 200 || len(items) != 5 {
		t.Fatalf("batch mixed = %d %s", rr.status, rr.text())
	}
	first, _ := items[0].(map[string]interface{})
	second, _ := items[1].(map[string]interface{})
	third, _ := items[2].(map[string]interface{})
	fourth, _ := items[3].(map[string]interface{})
	fifth, _ := items[4].(map[string]interface{})
	if first["result"] != float64(1) || second["result"] != float64(1) || fourth["result"] != float64(1) || fourth["code"] != first["code"] {
		t.Fatalf("batch success/reuse mismatch: %s", rr.text())
	}
	if third["result"] == float64(1) || third["code"] != nil || !strings.Contains(fmt.Sprint(third["msg"]), "格式") {
		t.Errorf("batch invalid row wrong: %v", third)
	}
	if fifth["result"] != float64(10014) {
		t.Errorf("batch blocked row wrong: %v", fifth)
	}
	if strings.Contains(rr.text(), "claim_token") {
		t.Errorf("batch must not expose claim_token")
	}
	// Password-protected batch link shows unlock page on both paths.
	pwBatch := hf.request(jar, http.MethodPost, "/batch.php", url.Values{"urls": {b3}, "password": {"BatchP@ss1"}, "csrf": {csrf}}, nil)
	pwItems := pwBatch.array()
	if pwBatch.status != 200 || len(pwItems) != 1 {
		t.Fatalf("batch pw = %d %s", pwBatch.status, pwBatch.text())
	}
	pwItem, _ := pwItems[0].(map[string]interface{})
	pwCode, _ := pwItem["code"].(string)
	if pwCode == "" {
		t.Fatalf("batch pw code missing: %s", pwBatch.text())
	}
	doPage := hf.request(nil, http.MethodGet, "/do.php?uid="+pwCode, nil, nil)
	if doPage.status != 200 || !strings.Contains(doPage.text(), "此链接受密码保护") {
		t.Errorf("batch pw do.php page = %d", doPage.status)
	}
	goPage := hf.request(nil, http.MethodGet, "/r/"+pwCode, nil, nil)
	if goPage.status != 200 || !strings.Contains(strings.ToLower(goPage.text()), "password") {
		t.Errorf("batch pw /r page = %d", goPage.status)
	}

	// Batch rate limit cost: 100/min; a fresh counter and a 101-line request
	// is rejected before the max_urls check only when max_urls is raised.
	hf.counter = newLegacyMemCounter()
	hf.h.limiter = pkg.NewRateLimiterWithCounter(hf.counter)
	_ = hf.db.Create(&model.SystemConfig{ConfigKey: "batch.max_urls", ConfigValue: "1000", ValueType: "int"}).Error
	hf.h.runtimeCfg = service.NewRuntimeConfig(repository.NewConfigRepo(hf.db), nil)
	many := make([]string, 101)
	for i := range many {
		many[i] = fmt.Sprintf("https://example.com/rl-%d", i)
	}
	rl := hf.request(jar, http.MethodPost, "/batch.php", url.Values{"urls": {strings.Join(many, "\n")}, "csrf": {csrf}}, nil)
	if rl.status != 429 || rl.json()["result"] != float64(10005) || rl.h("Retry-After") != "60" {
		t.Fatalf("batch rate limit = %d ra=%q %s", rl.status, rl.h("Retry-After"), rl.text())
	}
}

// ---------------------------------------------------------------------------
// report.php
// ---------------------------------------------------------------------------

func TestLegacyReportFlow(t *testing.T) {
	hf := newLegacyHarness(t)
	// Create a short link to report.
	create := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {"https://example.com/report-target"}}, nil)
	uid, _ := create.json()["code"].(string)
	if uid == "" {
		t.Fatalf("seed link failed: %s", create.text())
	}
	payload := func() url.Values {
		return url.Values{
			"target":  {"http://example.test/" + uid},
			"reason":  {"诈骗钓鱼"},
			"detail":  {"页面伪装成银行登录页，要求填写卡号"},
			"contact": {"reporter@example.com"},
		}
	}
	jsonHeaders := map[string]string{"Accept": "application/json"}

	// Cross-origin rejected before rate limiting.
	r := hf.request(nil, http.MethodPost, "/report.php", payload(), map[string]string{"Origin": "https://evil.example", "Accept": "application/json"})
	if r.status != 403 || r.json()["result"] != float64(10020) {
		t.Fatalf("cross-origin report = %d %s", r.status, r.text())
	}
	// Format / unknown / reason / detail validations.
	if r := hf.request(nil, http.MethodPost, "/report.php", url.Values{"target": {"not a short link!"}, "reason": {"诈骗钓鱼"}}, jsonHeaders); r.status != 400 || r.json()["result"] != float64(10002) {
		t.Errorf("invalid target = %d %s", r.status, r.text())
	}
	if r := hf.request(nil, http.MethodPost, "/report.php", url.Values{"target": {"zzzzzz"}, "reason": {"诈骗钓鱼"}}, jsonHeaders); r.status != 404 || r.json()["result"] != float64(10026) {
		t.Errorf("unknown uid = %d %s", r.status, r.text())
	}
	if r := hf.request(nil, http.MethodPost, "/report.php", url.Values{"target": {uid}, "reason": {"不存在的类型"}}, jsonHeaders); r.status != 400 || r.json()["result"] != float64(10003) {
		t.Errorf("invalid reason = %d %s", r.status, r.text())
	}
	if r := hf.request(nil, http.MethodPost, "/report.php", url.Values{"target": {uid}, "reason": {"诈骗钓鱼"}, "detail": {strings.Repeat("x", 501)}}, jsonHeaders); r.status != 400 || r.json()["result"] != float64(10004) {
		t.Errorf("long detail = %d %s", r.status, r.text())
	}
	if r := hf.request(nil, http.MethodPost, "/report.php", url.Values{"target": {uid}, "reason": {"诈骗钓鱼"}, "contact": {strings.Repeat("y", 129)}}, jsonHeaders); r.status != 400 || r.json()["result"] != float64(10004) {
		t.Errorf("long contact = %d %s", r.status, r.text())
	}
	if r := hf.request(nil, http.MethodPost, "/report.php", url.Values{"target": {""}, "reason": {"诈骗钓鱼"}}, jsonHeaders); r.status != 400 || r.json()["result"] != float64(10001) {
		t.Errorf("empty target = %d %s", r.status, r.text())
	}
	if r := hf.request(nil, http.MethodPost, "/report.php", url.Values{"target": {strings.Repeat("a", 513)}, "reason": {"诈骗钓鱼"}}, jsonHeaders); r.status != 400 || r.json()["result"] != float64(10002) {
		t.Errorf("too long target = %d %s", r.status, r.text())
	}
	// Missing fields (DefaultForm) → still validation error.
	if r := hf.request(nil, http.MethodPost, "/report.php", url.Values{"reason": {"其他"}}, jsonHeaders); r.status != 400 || r.json()["result"] != float64(10001) {
		t.Errorf("no accept/missing target = %d %s", r.status, r.text())
	}

	// Valid JSON submit (fresh bucket: validation probes above also consumed
	// rate-limit slots, and report.php limits before validating).
	hf.counter = newLegacyMemCounter()
	hf.h.limiter = pkg.NewRateLimiterWithCounter(hf.counter)
	ok := hf.request(nil, http.MethodPost, "/report.php", payload(), jsonHeaders)
	okJ := ok.json()
	okData, _ := okJ["data"].(map[string]interface{})
	ticket, _ := okData["ticket"].(string)
	reportID := okData["id"]
	if ok.status != 200 || okJ["code"] != float64(1) || okData["duplicate"] != false || len(ticket) != 16 || reportID == nil {
		t.Fatalf("report submit = %d %s", ok.status, ok.text())
	}
	// Dedup same IP+uid pending within 24h returns same id/ticket.
	dup := hf.request(nil, http.MethodPost, "/report.php", payload(), jsonHeaders)
	dupData, _ := dup.json()["data"].(map[string]interface{})
	if dup.status != 200 || dupData["duplicate"] != true || dupData["id"] != reportID || dupData["ticket"] != ticket {
		t.Fatalf("report dedup = %d %s", dup.status, dup.text())
	}
	// HTML success page + ticket displayed.
	htmlResp := hf.request(nil, http.MethodPost, "/report.php", payload(), map[string]string{"Accept": "text/html"})
	if htmlResp.status != 200 || !strings.Contains(htmlResp.h("Content-Type"), "text/html") || !strings.Contains(htmlResp.text(), "举报已提交") || !strings.Contains(htmlResp.text(), "查询编号") || !strings.Contains(htmlResp.text(), "返回首页") {
		t.Fatalf("report HTML = %d %s", htmlResp.status, htmlResp.text())
	}
	// Honeypot pretends success without inserting.
	trap := hf.request(nil, http.MethodPost, "/report.php", url.Values{"target": {uid}, "reason": {"其他违法"}, "website": {"http://spam.example"}}, jsonHeaders)
	if trap.status != 200 || trap.json()["code"] != float64(1) {
		t.Fatalf("honeypot = %d %s", trap.status, trap.text())
	}
	var count int64
	_ = hf.db.Model(&model.ViolationReview{}).Where("source = ? AND uid = ?", "report", uid).Count(&count).Error
	if count != 1 {
		t.Errorf("expected exactly one queued report, got %d", count)
	}
	var row model.ViolationReview
	_ = hf.db.Where("ticket = ?", ticket).First(&row).Error
	if row.URL != "https://example.com/report-target" || row.Reason != "诈骗钓鱼" || row.Contact != "reporter@example.com" || row.Reviewed != 0 {
		t.Errorf("stored report row wrong: %+v", row)
	}

	// Lookup: lower-case ticket via JSON; never leaks reporter PII.
	lookup := hf.request(nil, http.MethodGet, "/report.php?ticket="+strings.ToLower(ticket)+"&format=json", nil, nil)
	status, _ := func() (map[string]interface{}, bool) {
		d, _ := lookup.json()["data"].(map[string]interface{})
		s, ok := d["status"].(map[string]interface{})
		return s, ok
	}()
	if lookup.status != 200 || lookup.json()["code"] != float64(1) || status["ticket"] != ticket || status["reviewed"] != false || status["result"] != "" {
		t.Fatalf("report lookup = %d %s", lookup.status, lookup.text())
	}
	if strings.Contains(lookup.text(), "reporter@example.com") || strings.Contains(lookup.text(), "页面伪装成银行登录页") || strings.Contains(lookup.text(), row.IP) {
		t.Fatalf("lookup leaked private fields: %s", lookup.text())
	}
	for _, bad := range []string{"AAAAAAAAAAAAAAAA", "not-a-ticket!!"} {
		rr := hf.request(nil, http.MethodGet, "/report.php?ticket="+url.QueryEscape(bad)+"&format=json", nil, nil)
		if rr.status != 404 || rr.json()["result"] != float64(10027) {
			t.Errorf("lookup %q = %d %s", bad, rr.status, rr.text())
		}
	}
	// After admin feedback, lookup shows result + label + note.
	now := time.Now()
	_ = hf.db.Model(&model.ViolationReview{}).Where("ticket = ?", ticket).Updates(map[string]interface{}{
		"reviewed": 1, "feedback_result": "removed", "feedback_note": "已核实并停止该短链跳转", "feedback_at": now,
	}).Error
	lookup2 := hf.request(nil, http.MethodGet, "/report.php?ticket="+ticket+"&format=json", nil, nil)
	status2, _ := func() (map[string]interface{}, bool) {
		d, _ := lookup2.json()["data"].(map[string]interface{})
		s, ok := d["status"].(map[string]interface{})
		return s, ok
	}()
	if status2["reviewed"] != true || status2["result"] != "removed" || status2["result_label"] != "已确认违规并处理" || status2["note"] != "已核实并停止该短链跳转" {
		t.Fatalf("report lookup after feedback = %s", lookup2.text())
	}
	// HTML lookup page.
	htmlLookup := hf.request(nil, http.MethodGet, "/report.php?ticket="+ticket, nil, nil)
	if htmlLookup.status != 200 || !strings.Contains(htmlLookup.text(), "举报处理结果") || !strings.Contains(htmlLookup.text(), "已确认违规并处理") {
		t.Fatalf("HTML lookup = %d %s", htmlLookup.status, htmlLookup.text())
	}
	// GET without ticket → redirect to the static form page.
	redirect := hf.request(nil, http.MethodGet, "/report.php", nil, nil)
	if redirect.status != 302 || redirect.h("Location") != "/report.html" {
		t.Errorf("GET /report.php = %d location=%q", redirect.status, redirect.h("Location"))
	}
	// Other methods → 405.
	if r := hf.request(nil, http.MethodPut, "/report.php", nil, nil); r.status != 405 || r.h("Allow") != "POST" {
		t.Errorf("PUT /report.php = %d allow=%q", r.status, r.h("Allow"))
	}
	// Rate limit: 10/hour per IP. Reset the bucket so the quota assertions are
	// deterministic, then 10 successful submissions pass and the 11th is 429.
	hf.counter = newLegacyMemCounter()
	hf.h.limiter = pkg.NewRateLimiterWithCounter(hf.counter)
	for i := 0; i < 10; i++ {
		if r := hf.request(nil, http.MethodPost, "/report.php", payload(), jsonHeaders); r.status != 200 {
			t.Fatalf("report within quota iter %d = %d %s", i, r.status, r.text())
		}
	}
	limited := hf.request(nil, http.MethodPost, "/report.php", payload(), jsonHeaders)
	if limited.status != 429 || limited.json()["result"] != float64(10005) || limited.h("Retry-After") != "3600" {
		t.Fatalf("report rate limit = %d ra=%q %s", limited.status, limited.h("Retry-After"), limited.text())
	}
	// Lookup has its own IP bucket; exhaust it (30/10min).
	hf.counter = newLegacyMemCounter()
	hf.h.limiter = pkg.NewRateLimiterWithCounter(hf.counter)
	lookupLimited := legacyResp{}
	for i := 0; i < 32; i++ {
		lookupLimited = hf.request(nil, http.MethodGet, "/report.php?ticket="+ticket+"&format=json", nil, nil)
		if lookupLimited.status == 429 {
			break
		}
	}
	if lookupLimited.status != 429 || lookupLimited.h("Retry-After") != "600" {
		t.Fatalf("lookup rate limit = %d ra=%q %s", lookupLimited.status, lookupLimited.h("Retry-After"), lookupLimited.text())
	}
}

func TestLegacyReportExtractAndTicketHelpers(t *testing.T) {
	cases := map[string]string{
		"abc123":                                 "abc123",
		"seg/abc123":                             "seg/abc123",
		"http://example.test/abc123":             "abc123",
		"https://example.test/r/abc123":          "abc123",
		"https://example.test/do.php?uid=abc123": "abc123",
		"https://example.test/r/promo/2026/":     "promo/2026",
		"not a link":                             "",
		"https://example.test/":                  "",
	}
	for in, want := range cases {
		if got := legacyReportExtractUID(in); got != want {
			t.Errorf("extractUID(%q) = %q, want %q", in, got, want)
		}
	}
	if got := legacyReportNormalizeTicket(" ab-cd ef "); got != "ABCDEF" {
		t.Errorf("normalize ticket = %q", got)
	}
	if got := legacyReportNormalizeTicket("bad!ticket"); got != "" {
		t.Errorf("invalid ticket normalized: %q", got)
	}
	if t1 := legacyReportGenerateTicket(); len(t1) != 16 || legacyReportNormalizeTicket(t1) != t1 {
		t.Errorf("generated ticket invalid: %q", t1)
	}
	if legacyReportFeedbackLabel("removed") != "已确认违规并处理" || legacyReportFeedbackLabel("dismissed") != "未发现违规" || legacyReportFeedbackLabel("need_info") != "需要补充信息" || legacyReportFeedbackLabel("") != "处理中" {
		t.Error("feedback label mapping wrong")
	}
}

// ---------------------------------------------------------------------------
// do.php (via the shared redirect pipeline)
// ---------------------------------------------------------------------------

func TestLegacyDoRedirectAndPasswordUnlock(t *testing.T) {
	hf := newLegacyHarness(t)
	target := "https://example.com/do-target"
	create := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {target}}, nil)
	uid, _ := create.json()["code"].(string)
	if uid == "" {
		t.Fatalf("seed failed")
	}

	// Normal redirect via do.php with query forwarding (uid excluded).
	_ = hf.db.Model(&model.ShortUrl{}).Where("uid = ?", uid).Update("forward_query", true).Error
	r := hf.request(nil, http.MethodGet, "/do.php?uid="+uid+"&utm_source=wx&keep=1", nil, nil)
	if r.status != 302 || r.h("Location") != target+"?keep=1&utm_source=wx" || r.h("Referrer-Policy") != "no-referrer" || !strings.Contains(r.h("X-Robots-Tag"), "noindex") || !strings.Contains(r.h("Cache-Control"), "no-store") {
		t.Fatalf("do.php redirect = %d loc=%q headers=%v", r.status, r.h("Location"), r.header)
	}
	// Malformed / unknown codes → branded 404.
	for _, bad := range []string{"", "ab", "../etc/passwd", "ABCDEF", "abc12345"} {
		rr := hf.request(nil, http.MethodGet, "/do.php?uid="+url.QueryEscape(bad), nil, nil)
		if rr.status != 404 || !strings.Contains(rr.h("Content-Type"), "text/html") || !strings.Contains(rr.text(), "短链不存在") {
			t.Errorf("malformed %q = %d %s", bad, rr.status, rr.text())
		}
	}
	// Disabled → 410.
	_ = hf.db.Model(&model.ShortUrl{}).Where("uid = ?", uid).Update("status", 0).Error
	rDis := hf.request(nil, http.MethodGet, "/do.php?uid="+uid, nil, nil)
	if rDis.status != 410 || !strings.Contains(rDis.text(), "这个短链已被停用") {
		t.Errorf("disabled do.php = %d %s", rDis.status, rDis.text())
	}
	_ = hf.db.Model(&model.ShortUrl{}).Where("uid = ?", uid).Update("status", 1).Error
	// Expired → 410.
	past := time.Now().Add(-time.Hour)
	_ = hf.db.Model(&model.ShortUrl{}).Where("uid = ?", uid).Update("expire_at", past).Error
	rExp := hf.request(nil, http.MethodGet, "/do.php?uid="+uid, nil, nil)
	if rExp.status != 410 || !strings.Contains(rExp.text(), "已过期") {
		t.Errorf("expired do.php = %d %s", rExp.status, rExp.text())
	}
	_ = hf.db.Model(&model.ShortUrl{}).Where("uid = ?", uid).Update("expire_at", nil).Error

	// Password protected: page, wrong password, unlock (Secure under https), redirect to /r/<uid>.
	pwTarget := "https://example.com/do-pw"
	pwCreate := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {pwTarget}, "password": {"Pw1234!"}}, nil)
	pwUID, _ := pwCreate.json()["code"].(string)
	if pwUID == "" {
		t.Fatalf("pw seed failed")
	}
	page := hf.request(nil, http.MethodGet, "/do.php?uid="+pwUID, nil, nil)
	if page.status != 200 || !strings.Contains(page.text(), "此链接受密码保护") {
		t.Fatalf("password page = %d", page.status)
	}
	wrong := hf.request(nil, http.MethodPost, "/do.php?uid="+pwUID, url.Values{"password": {"bad"}}, nil)
	if wrong.status != 200 || !strings.Contains(wrong.text(), "密码错误") {
		t.Fatalf("wrong password = %d %s", wrong.status, wrong.text())
	}
	jar := newJar(t)
	unlock := hf.request(jar, http.MethodPost, "/do.php?uid="+pwUID, url.Values{"password": {"Pw1234!"}}, map[string]string{"X-Forwarded-Proto": "https"})
	ck := unlock.cookie("dwz_plink_" + pwUID)
	if unlock.status != 302 || !strings.HasSuffix(unlock.h("Location"), "/"+pwUID) || ck == nil || !ck.Secure || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unlock = %d loc=%q cookie=%+v", unlock.status, unlock.h("Location"), ck)
	}
	// Unlocked cookie authorises the redirect.
	follow := hf.request(jar, http.MethodGet, "/do.php?uid="+pwUID, nil, nil)
	if follow.status != 302 || follow.h("Location") != pwTarget {
		t.Fatalf("unlocked redirect = %d loc=%q", follow.status, follow.h("Location"))
	}
}

// ---------------------------------------------------------------------------
// index.php (+ home_render), sitemap.php, rum.php, stats.php
// ---------------------------------------------------------------------------

func TestLegacyHomeRenderAndHandler(t *testing.T) {
	tpl := `<title>old</title><meta name="keywords" content="old"><meta name="description" content="old"><meta name="robots" content="old">` +
		`<link rel="canonical" href="/"><meta property="og:title" content="old"><meta property="og:description" content="old">` +
		`<meta property="og:url" content="/"><meta property="og:site_name" content="old"><meta property="og:image" content="old">` +
		`<meta property="og:image:alt" content="old"><meta name="twitter:card" content="old"><meta name="twitter:image" content="old">` +
		`<meta name="twitter:title" content="old"><meta name="twitter:description" content="old">` +
		`<script type="application/ld+json">{"old":1}</script>` +
		`<meta name="baidu-site-verification" content="old"><meta name="google-site-verification" content="old"><meta name="msvalidate.01" content="old">` +
		`<p id="seo-copyright">old</p><p id="seo-filing">old</p>` +
		`<!-- 百度统计 --><script>hm</script>` +
		`<!-- Google Analytics --><script>gtag</script></body>`
	cfg := map[string]string{
		"site.name": "测试站点", "seo.title": `标题 <b>&"`, "seo.description": "描述内容", "seo.keywords": "短网址,短链",
		"seo.robots": "noindex", "seo.og_title": "", "seo.og_image": "/assets/og.png", "seo.twitter_card": "summary",
		"site.copyright": "版权 © X", "site.icp": "陕ICP备00000000号", "site.police_icp": "陕公网安备1号", "site.contact_email": "hi@example.com",
		"seo.baidu_verify": "codeva-XYZ", "seo.google_verify": "", "seo.bing_verify": "",
		"seo.baidu_tongji_id": "", "seo.ga_id": "",
	}
	out := renderLegacyHome(tpl, cfg, "https://links.example.com/")
	for _, want := range []string{
		"<title>标题 &lt;b&gt;&amp;&#34;</title>", `content="https://links.example.com/assets/og.png"`,
		`name="robots" content="noindex"`, `name="baidu-site-verification" content="codeva-XYZ"`,
		`href="https://links.example.com/"`, `og:url" content="https://links.example.com/"`,
		`"url":"https://links.example.com/"`, `"name":"测试站点"`, `"@type":"WebApplication"`,
		`<p id="seo-copyright">版权 © X</p>`, `mailto:hi@example.com`, `陕ICP备00000000号`, `陕公网安备1号`,
		`og:site_name" content="测试站点"`, `twitter:card" content="summary"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered home missing %q\n%s", want, out)
		}
	}
	for _, gone := range []string{"<title>old</title>", `name="keywords" content="old"`, "百度统计", "Google Analytics", "msvalidate.01", "codeva-old", "PLACEHOLDER"} {
		if strings.Contains(out, gone) {
			t.Errorf("rendered home should not contain %q", gone)
		}
	}
	// Configured analytics IDs substitute the placeholders.
	withStats := renderLegacyHome(`<!-- 百度统计 --><script>PLACEHOLDER_BAIDU_TONGJI_ID</script><!-- Google Analytics --><script>G-PLACEHOLDER</script></body>`,
		map[string]string{"seo.baidu_tongji_id": "abc_123-!", "seo.ga_id": "ABC-123"}, "")
	if !strings.Contains(withStats, "abc_123-") || !strings.Contains(withStats, "G-ABC-123") {
		t.Errorf("analytics placeholders not replaced: %q", withStats)
	}

	// Handler: reads public config from DB and renders the embedded template.
	hf := newLegacyHarness(t)
	hf.seedPublicConfig("site.name", "真实站点")
	hf.seedPublicConfig("seo.title", "真实标题")
	hf.seedPublicConfig("site.icp", "陕ICP备12345678号")
	_ = hf.db.Create(&model.SystemConfig{ConfigKey: "seo.description", ConfigValue: "隐藏描述", IsPublic: 0}).Error
	r := hf.request(nil, http.MethodGet, "/", nil, nil)
	if r.status != 200 || !strings.Contains(r.text(), "<title>真实标题</title>") || !strings.Contains(r.text(), "陕ICP备12345678号") || !strings.Contains(r.text(), `href="http://example.test/"`) {
		t.Fatalf("home handler = %d %.400s", r.status, r.text())
	}
	if !strings.Contains(r.text(), "public-i18n.js") || !strings.Contains(r.text(), "app.min.js") {
		t.Error("home render dropped script tags")
	}
	if strings.Contains(r.text(), "<!-- 百度统计 -->") || strings.Contains(r.text(), "hm.baidu.com") || strings.Contains(r.text(), "googletagmanager.com") {
		t.Error("default empty analytics IDs should remove script blocks")
	}
	r2 := hf.request(nil, http.MethodGet, "/index.php", nil, nil)
	if r2.status != 200 || r2.text() != r.text() {
		t.Errorf("/index.php should render the same homepage")
	}
}

func TestLegacySitemapRUMAndStats(t *testing.T) {
	hf := newLegacyHarness(t)

	// Sitemap with valid base URL.
	sm := hf.request(nil, http.MethodGet, "/sitemap.xml", nil, nil)
	if sm.status != 200 || !strings.Contains(sm.h("Content-Type"), "application/xml") || !strings.Contains(sm.text(), "<loc>http://example.test/</loc>") || !strings.Contains(sm.text(), "/api.en.html") || !strings.Contains(sm.text(), "hreflang=\"en\"") || !strings.Contains(sm.text(), "/site/") {
		t.Fatalf("sitemap = %d %s", sm.status, sm.text())
	}
	sm2 := hf.request(nil, http.MethodGet, "/sitemap.php", nil, nil)
	if sm2.status != 200 || sm2.text() != sm.text() {
		t.Errorf("/sitemap.php should match /sitemap.xml")
	}
	// Invalid base URL → 503 empty urlset.
	hf.h.baseURL = "not-a-url"
	bad := hf.request(nil, http.MethodGet, "/sitemap.xml", nil, nil)
	if bad.status != 503 || !strings.Contains(bad.text(), "<urlset/>") {
		t.Errorf("invalid base sitemap = %d %s", bad.status, bad.text())
	}
	hf.h.baseURL = "http://example.test"

	// RUM: valid beacon appended to log file, malformed/oversized/non-POST → 204.
	beacon := `{"m":"cwv","lcp":1234.5678,"cls":0.0123,"inp":45.6,"ttfb":12.3456,"url":"/page?x=1"}`
	rr := hf.request(nil, http.MethodPost, "/rum.php", nil, map[string]string{"Content-Type": "application/json"})
	_ = rr
	// request helper only sends forms; use raw HTTP for JSON body.
	rawResp := func(method, body string) *http.Response {
		req, _ := http.NewRequest(method, hf.server.URL+"/rum.php", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	resp := rawResp(http.MethodPost, beacon)
	if resp.StatusCode != 204 || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("RUM beacon = %d cc=%q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	rawBytes, err := os.ReadFile(hf.h.rumLog)
	if err != nil {
		t.Fatalf("rum log: %v", err)
	}
	raw := string(rawBytes)
	if !strings.Contains(raw, `"lcp":1234.568`) || !strings.Contains(raw, `"url":"/page?x=1"`) || !strings.Contains(raw, `"cls":0.012`) {
		t.Errorf("rum record wrong: %s", raw)
	}
	if strings.Contains(raw, `"m"`) {
		t.Errorf("rum record should store only normalized metrics: %s", raw)
	}
	for _, badBody := range []string{`not-json`, `{"m":"other"}`, `{"m":"cwv","url":"` + strings.Repeat("a", 3000) + `"}`} {
		if rr := rawResp(http.MethodPost, badBody); rr.StatusCode != 204 {
			t.Errorf("bad RUM body status = %d", rr.StatusCode)
		}
	}
	if rr := rawResp(http.MethodGet, ""); rr.StatusCode != 204 {
		t.Errorf("GET /rum.php = %d", rr.StatusCode)
	}
	// DND: rate limiter denies after 30 (fresh counter).
	hf.counter = newLegacyMemCounter()
	hf.h.limiter = pkg.NewRateLimiterWithCounter(hf.counter)
	limited := false
	for i := 0; i < 40; i++ {
		resp, err := http.Post(hf.server.URL+"/rum.php", "application/json", bytes.NewBufferString(beacon))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 204 {
			limited = true
		}
	}
	if limited {
		t.Error("RUM must always answer 204 even when rate limited")
	}

	// Stats: disabled by default → 404.
	if st := hf.request(nil, http.MethodGet, "/stats.php", nil, nil); st.status != 404 || st.text() != "Not Found" {
		t.Fatalf("disabled stats = %d %q", st.status, st.text())
	}
	hf.h.stats = config.StatsConfig{Enabled: true, Token: ""}
	if st := hf.request(nil, http.MethodGet, "/stats.php", nil, nil); st.status != 404 {
		t.Fatalf("stats without token must refuse: %d", st.status)
	}
	hf.h.stats = config.StatsConfig{Enabled: true, Token: "secret-stats-token"}
	if st := hf.request(nil, http.MethodGet, "/stats.php", nil, nil); st.status != 404 {
		t.Fatalf("stats without credential = %d", st.status)
	}
	if st := hf.request(nil, http.MethodGet, "/stats.php", nil, map[string]string{"X-Stats-Token": "wrong"}); st.status != 404 {
		t.Fatalf("stats wrong credential = %d", st.status)
	}
	// Seed a link with clicks via api.php + wjoy_log row (wjoyLogRepo creates it).
	cr := hf.request(nil, http.MethodPost, "/api.php", url.Values{"url": {"https://example.com/stats-secret?token=abc"}}, nil)
	suid, _ := cr.json()["code"].(string)
	_ = hf.db.Table("wjoy_log").Where("uid = ?", suid).Updates(map[string]interface{}{"clicks": 5}).Error
	st := hf.request(nil, http.MethodGet, "/stats.php", nil, map[string]string{"X-Stats-Token": "secret-stats-token"})
	if st.status != 200 || !strings.Contains(st.text(), "短链统计") || !strings.Contains(st.text(), "?[redacted]") || strings.Contains(st.text(), "token=abc") || !strings.Contains(st.text(), suid) {
		t.Fatalf("stats page = %d %.400s", st.status, st.text())
	}
	// Authorization: Bearer also works.
	st2 := hf.request(nil, http.MethodGet, "/stats.php", nil, map[string]string{"Authorization": "Bearer secret-stats-token"})
	if st2.status != 200 {
		t.Errorf("stats Bearer auth = %d", st2.status)
	}
	// Legacy base64 target display; redact helper.
	enc := base64.StdEncoding.EncodeToString([]byte("https://example.com/base?q=1#frag"))
	if got := legacyRedactURL(enc); got != "https://example.com/base?[redacted]#[redacted]" {
		t.Errorf("legacyRedactURL(base64) = %q", got)
	}
	if got := legacyRedactURL("::bad"); got != "[invalid URL]" {
		t.Errorf("redact invalid = %q", got)
	}
	if got := legacyRedactURL("https://user:pass@example.com:8443/p?q=1#f"); got != "https://[redacted]@example.com:8443/p?[redacted]#[redacted]" {
		t.Errorf("redact url = %q", got)
	}
}
