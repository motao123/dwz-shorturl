package service

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dwz-admin/internal/model"
)

type smsGatewayRequest struct {
	Account string `json:"account"`
	Pwd     string `json:"pwd"`
	Mobiles string `json:"mobiles"`
	Content string `json:"content"`
}

func smsTestRuntime(extra ...model.SystemConfig) *RuntimeConfig {
	rows := []model.SystemConfig{
		row(KeySMSEnabled, "true"),
		row(KeySMSAccount, "test-account"),
		row(KeySMSPassword, "plain-secret"),
		row(KeySMSSign, "短网址"),
		row(KeySMSSendInterval, "60"),
		row(KeySMSCodeTTL, "300"),
		row(KeySMSDailyLimit, "3"),
	}
	rows = append(rows, extra...)
	return NewRuntimeConfig(&cfgRepoStub{rows: rows}, nil)
}

// smsMockGateway stands in for the 0654 channel-3 endpoint and records every
// request so tests can assert the wire contract (account / MD5 pwd / mobiles /
// content) and extract the generated code from the SMS body.
type smsMockGateway struct {
	mu       sync.Mutex
	requests []smsGatewayRequest
	status   int
	reply    string
}

func newSMSMockGateway(t *testing.T) (*smsMockGateway, string) {
	t.Helper()
	g := &smsMockGateway{status: http.StatusOK, reply: `{"code":"00","message":"成功","data":{"taskId":"t1","createDate":"2026-12-29"}}`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req smsGatewayRequest
		_ = json.Unmarshal(raw, &req)
		g.mu.Lock()
		g.requests = append(g.requests, req)
		status, reply := g.status, g.reply
		g.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return g, srv.URL
}

func (g *smsMockGateway) last() smsGatewayRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.requests) == 0 {
		return smsGatewayRequest{}
	}
	return g.requests[len(g.requests)-1]
}

func (g *smsMockGateway) setFailure(status int, reply string) {
	g.mu.Lock()
	g.status, g.reply = status, reply
	g.mu.Unlock()
}

func (g *smsMockGateway) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.requests)
}

// smsTestFixedClock pins the verifier's calendar day so budget/day-key tests
// cannot flake when they happen to straddle local midnight.
func smsTestFixedClock(v *SMSVerifier, day string) {
	at, err := time.ParseInLocation("20060102", day, time.Local)
	if err != nil {
		panic(err)
	}
	v.now = func() time.Time { return at.Add(12 * time.Hour) }
}

func TestSMSConfigDefaultsAndBounds(t *testing.T) {
	rc := NewRuntimeConfig(&cfgRepoStub{}, nil)
	cfg := rc.SMSConfig()
	if cfg.Configured() {
		t.Fatal("sms gateway must default to unconfigured (disabled)")
	}
	if cfg.APIURL != defaultSMSAPIURL || cfg.Template != defaultSMSTemplate {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.CodeTTL != 300 || cfg.SendInterval != 60 || cfg.DailyLimit != 10 || cfg.GlobalDailyLimit != 500 {
		t.Fatalf("unexpected numeric defaults: %+v", cfg)
	}

	bad := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySMSEnabled, "true"),
		row(KeySMSAccount, "acc"),
		row(KeySMSPassword, "pwd"),
		row(KeySMSSign, "测试"),
		row(KeySMSCodeTTL, "999999"),
		row(KeySMSSendInterval, "1"),
		row(KeySMSDailyLimit, "0"),
		row(KeySMSGlobalDailyLimit, "100001"),
	}}, nil)
	got := bad.SMSConfig()
	if got.CodeTTL != defaultSMSCodeTTL || got.SendInterval != defaultSMSSendInterval ||
		got.DailyLimit != defaultSMSDailyLimit || got.GlobalDailyLimit != defaultSMSGlobalDailyLimit {
		t.Fatalf("out-of-range values must fall back to defaults: %+v", got)
	}
	if !got.Configured() {
		t.Fatal("configured gateway must report ready")
	}

	// 0 is the documented "unlimited" opt-out for the site-wide budget and must
	// survive resolution instead of falling back to the default.
	unlimited := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySMSGlobalDailyLimit, "0"),
	}}, nil)
	if got := unlimited.SMSConfig(); got.GlobalDailyLimit != 0 {
		t.Fatalf("explicit 0 global limit must mean unlimited, got %d", got.GlobalDailyLimit)
	}
}

func TestSMSRegistrationConfigDefaults(t *testing.T) {
	rc := NewRuntimeConfig(&cfgRepoStub{}, nil)
	if !rc.RegistrationEnabled() {
		t.Fatal("registration must default to open")
	}
	if rc.RegistrationMode() != "email" {
		t.Fatalf("registration mode default = %q, want email", rc.RegistrationMode())
	}
	closed := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeyRegistrationEnabled, "false"),
		row(KeyRegistrationMode, "phone"),
	}}, nil)
	if closed.RegistrationEnabled() {
		t.Fatal("registration_enabled=false must close registration")
	}
	if closed.RegistrationMode() != "phone" {
		t.Fatalf("mode = %q, want phone", closed.RegistrationMode())
	}
	bogus := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{row(KeyRegistrationMode, "carrier-pigeon")}}, nil)
	if bogus.RegistrationMode() != "email" {
		t.Fatalf("unknown mode must fall back to email, got %q", bogus.RegistrationMode())
	}
}

func TestNormalizePhoneAndValidity(t *testing.T) {
	for in, want := range map[string]string{
		"13800138000":     "13800138000",
		"138 0013 8000":   "13800138000",
		"+8613800138000":  "13800138000",
		"8613800138000":   "13800138000",
		"138-0013-8000":   "13800138000",
		"  13912345678  ": "13912345678",
	} {
		if got := NormalizePhone(in); got != want {
			t.Errorf("NormalizePhone(%q) = %q, want %q", in, got, want)
		}
	}
	for _, ok := range []string{"13800138000", "19912345678", "14712345678"} {
		if !ValidChinaMobile(ok) {
			t.Errorf("%s should be valid", ok)
		}
	}
	for _, bad := range []string{"", "12800138000", "1380013800", "138001380000", "1380013800a", "23800138000"} {
		if ValidChinaMobile(bad) {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestSMSVerifierSendRegisterCode(t *testing.T) {
	gw, url := newSMSMockGateway(t)
	rc := smsTestRuntime(row(KeySMSAPIURL, url))
	v := NewSMSVerifier(rc, nil, nil)
	ctx := context.Background()

	cooldown, err := v.SendRegisterCode(ctx, "13800138000")
	if err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if cooldown != 60 {
		t.Fatalf("cooldown = %d, want 60", cooldown)
	}
	req := gw.last()
	if req.Account != "test-account" || req.Mobiles != "13800138000" {
		t.Fatalf("unexpected gateway request: %+v", req)
	}
	sum := md5.Sum([]byte("plain-secret"))
	if req.Pwd != hex.EncodeToString(sum[:]) {
		t.Fatalf("pwd = %q, want MD5 of plain secret", req.Pwd)
	}
	if !strings.HasPrefix(req.Content, "【短网址】") || !strings.Contains(req.Content, "5 分钟") {
		t.Fatalf("content missing sign/template: %q", req.Content)
	}
	code, _ := v.store.Get(ctx, smsCodeKey("13800138000"))
	if len(code) != 6 {
		t.Fatalf("stored code = %q, want 6 digits", code)
	}
	if !strings.Contains(req.Content, code) {
		t.Fatalf("content %q must contain code %s", req.Content, code)
	}

	// A second request inside the interval must be refused with retry seconds.
	if _, err := v.SendRegisterCode(ctx, "13800138000"); err == nil {
		t.Fatal("expected cooldown error")
	} else {
		var cd *SMSCooldownError
		if !errors.As(err, &cd) || cd.RetryAfter <= 0 {
			t.Fatalf("error = %v, want *SMSCooldownError with retry seconds", err)
		}
	}

	// Pre-hashed (32 hex) passwords are passed through untouched.
	rc2 := smsTestRuntime(row(KeySMSAPIURL, url), row(KeySMSPassword, strings.Repeat("a", 32)))
	rc2.Invalidate()
	v2 := NewSMSVerifier(rc2, nil, nil)
	if _, err := v2.SendRegisterCode(ctx, "13900139000"); err != nil {
		t.Fatalf("send with md5 pwd failed: %v", err)
	}
	if got := gw.last().Pwd; got != strings.Repeat("a", 32) {
		t.Fatalf("pre-hashed password modified: %q", got)
	}
}

func TestSMSVerifierGatewayFailureReleasesCooldown(t *testing.T) {
	gw, url := newSMSMockGateway(t)
	rc := smsTestRuntime(row(KeySMSAPIURL, url))
	v := NewSMSVerifier(rc, nil, nil)
	ctx := context.Background()

	gw.setFailure(http.StatusOK, `{"code":"06","message":"余额不足"}`)
	if _, err := v.SendRegisterCode(ctx, "13800138000"); err == nil || !strings.Contains(err.Error(), "余额不足") {
		t.Fatalf("error = %v, want gateway balance message", err)
	}
	if code, _ := v.store.Get(ctx, smsCodeKey("13800138000")); code != "" {
		t.Fatalf("failed send must not keep code, got %q", code)
	}
	if ttl, _ := v.store.TTL(ctx, smsCooldownKey("13800138000")); ttl > 0 {
		t.Fatalf("failed send must release the cooldown, ttl=%v", ttl)
	}
	if raw, _ := v.store.Get(ctx, smsDailyKey("13800138000", v.now().Format("20060102"))); raw != "" {
		t.Fatalf("failed send must release the per-phone daily slot, got %q", raw)
	}
	// The failed attempt must not lock the user out: the next call is allowed.
	gw.setFailure(http.StatusOK, `{"code":"00","message":"成功"}`)
	if _, err := v.SendRegisterCode(ctx, "13800138000"); err != nil {
		t.Fatalf("retry after failure should succeed, got %v", err)
	}
}

func TestSMSVerifierDisabledAndDailyLimit(t *testing.T) {
	_, url := newSMSMockGateway(t)
	ctx := context.Background()

	disabled := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySMSEnabled, "false"), row(KeySMSAccount, "a"), row(KeySMSPassword, "b"), row(KeySMSAPIURL, url),
	}}, nil)
	if _, err := NewSMSVerifier(disabled, nil, nil).SendRegisterCode(ctx, "13800138000"); !errors.Is(err, ErrSMSNotConfigured) {
		t.Fatalf("disabled gateway error = %v, want ErrSMSNotConfigured", err)
	}

	rc := smsTestRuntime(row(KeySMSAPIURL, url), row(KeySMSDailyLimit, "1"))
	v := NewSMSVerifier(rc, nil, nil)
	if _, err := v.SendRegisterCode(ctx, "13800138000"); err != nil {
		t.Fatalf("first send: %v", err)
	}
	// Drop the cooldown to isolate the daily budget.
	_ = v.store.Del(ctx, smsCooldownKey("13800138000"))
	if _, err := v.SendRegisterCode(ctx, "13800138000"); !errors.Is(err, ErrSMSDailyLimit) {
		t.Fatalf("second send error = %v, want ErrSMSDailyLimit", err)
	}
	// A daily-limit rejection must release the cooldown it reserved; otherwise
	// the retry would report a cooldown error instead of the real limit.
	if ttl, _ := v.store.TTL(ctx, smsCooldownKey("13800138000")); ttl > 0 {
		t.Fatalf("daily-limit rejection left the cooldown behind, ttl=%v", ttl)
	}
	if _, err := v.SendRegisterCode(ctx, "13800138000"); !errors.Is(err, ErrSMSDailyLimit) {
		t.Fatalf("retry after daily-limit rejection = %v, want ErrSMSDailyLimit (cooldown must be released)", err)
	}
}

// Concurrent sends for the same phone must be gated by the atomic cooldown
// reservation: exactly one reaches the gateway, the rest get a cooldown error,
// and no rejected request consumes daily or site-wide quota.
func TestSMSVerifierConcurrentSamePhoneOnlyOneSend(t *testing.T) {
	gw, url := newSMSMockGateway(t)
	ctx := context.Background()
	rc := smsTestRuntime(
		row(KeySMSAPIURL, url),
		row(KeySMSSendInterval, "60"),
		row(KeySMSDailyLimit, "5"),
		row(KeySMSGlobalDailyLimit, "10"),
	)
	v := NewSMSVerifier(rc, nil, nil)
	smsTestFixedClock(v, "20261229")
	phone := "13800138000"
	beforeSent, beforeFailed, beforeRejected := SMSMetricsSnapshot()

	const workers = 32
	var (
		sent     int32
		cooldown int32
		dailyErr int32
		budget   int32
		other    int32
		wg       sync.WaitGroup
	)
	start := make(chan struct{})
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			<-start
			_, err := v.SendRegisterCode(ctx, phone)
			var cd *SMSCooldownError
			switch {
			case err == nil:
				atomic.AddInt32(&sent, 1)
			case errors.As(err, &cd):
				if cd.RetryAfter <= 0 {
					atomic.AddInt32(&other, 1)
					return
				}
				atomic.AddInt32(&cooldown, 1)
			case errors.Is(err, ErrSMSDailyLimit):
				atomic.AddInt32(&dailyErr, 1)
			case errors.Is(err, ErrSMSGlobalBudget):
				atomic.AddInt32(&budget, 1)
			default:
				atomic.AddInt32(&other, 1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if sent != 1 {
		t.Fatalf("successful sends = %d, want exactly 1 (cooldown must be atomic)", sent)
	}
	if cooldown != workers-1 || dailyErr != 0 || budget != 0 || other != 0 {
		t.Fatalf("outcomes: success=%d cooldown=%d dailyLimit=%d budget=%d other=%d; want 1/%d/0/0/0",
			sent, cooldown, dailyErr, budget, other, workers-1)
	}
	if gw.count() != 1 {
		t.Fatalf("gateway calls = %d, want 1", gw.count())
	}
	if ttl, _ := v.store.TTL(ctx, smsCooldownKey(phone)); ttl <= 0 {
		t.Fatalf("successful send must keep the cooldown, ttl=%v", ttl)
	}
	if raw, _ := v.store.Get(ctx, smsDailyKey(phone, "20261229")); raw != "1" {
		t.Fatalf("per-phone daily counter = %q, want 1 (losers must not consume quota)", raw)
	}
	if raw, _ := v.store.Get(ctx, smsGlobalKey("20261229")); raw != "1" {
		t.Fatalf("global budget counter = %q, want 1 (losers must not consume budget)", raw)
	}
	afterSent, afterFailed, afterRejected := SMSMetricsSnapshot()
	if afterSent-beforeSent != 1 || afterFailed-beforeFailed != 0 || afterRejected-beforeRejected != 0 {
		t.Fatalf("metrics deltas = sent %d failed %d rejected %d, want 1/0/0",
			afterSent-beforeSent, afterFailed-beforeFailed, afterRejected-beforeRejected)
	}
}

func TestSMSVerifierVerifyAndConsume(t *testing.T) {
	gw, url := newSMSMockGateway(t)
	rc := smsTestRuntime(row(KeySMSAPIURL, url))
	v := NewSMSVerifier(rc, nil, nil)
	ctx := context.Background()
	if _, err := v.SendRegisterCode(ctx, "13800138000"); err != nil {
		t.Fatalf("send: %v", err)
	}
	code, _ := v.store.Get(ctx, smsCodeKey("13800138000"))
	if code == "" {
		t.Fatal("code not stored")
	}
	_ = gw

	if ok, _ := v.VerifyRegisterCode(ctx, "13800138000", "000000"); ok || code == "000000" {
		// 000000 has a 1-in-a-million chance of matching; skip only in that case.
		if code != "000000" {
			t.Fatal("wrong code must not verify")
		}
	}
	if ok, msg := v.VerifyRegisterCode(ctx, "13800138000", code); !ok || msg != "" {
		t.Fatalf("correct code rejected: %q", msg)
	}
	v.ConsumeRegisterCode(ctx, "13800138000")
	if ok, _ := v.VerifyRegisterCode(ctx, "13800138000", code); ok {
		t.Fatal("consumed code must not verify again")
	}
}

func TestSMSVerifierBurnsCodeAfterTooManyAttempts(t *testing.T) {
	_, url := newSMSMockGateway(t)
	rc := smsTestRuntime(row(KeySMSAPIURL, url))
	v := NewSMSVerifier(rc, nil, nil)
	ctx := context.Background()
	if _, err := v.SendRegisterCode(ctx, "13800138000"); err != nil {
		t.Fatalf("send: %v", err)
	}
	stored, _ := v.store.Get(ctx, smsCodeKey("13800138000"))
	wrong := "111111"
	if stored == wrong {
		wrong = "222222"
	}
	for i := 0; i < smsMaxVerifyAttempts; i++ {
		if ok, _ := v.VerifyRegisterCode(ctx, "13800138000", wrong); ok {
			t.Fatal("wrong code accepted")
		}
	}
	if ok, _ := v.VerifyRegisterCode(ctx, "13800138000", stored); ok {
		t.Fatal("code must be burned after the attempt budget is exhausted")
	}
}

func TestBuildSMSCodeContent(t *testing.T) {
	cfg := SMSConfig{Sign: "短网址", Template: "验证码 {code}，{minutes} 分钟内有效", CodeTTL: 180}
	got := buildSMSCodeContent(cfg, "123456")
	if got != "【短网址】验证码 123456，3 分钟内有效" {
		t.Fatalf("content = %q", got)
	}
	// Template already carrying a signature bracket must not gain a second one.
	cfg.Template = "【已有签名】验证码 {code}"
	if got := buildSMSCodeContent(cfg, "654321"); got != "【已有签名】验证码 654321" {
		t.Fatalf("content = %q", got)
	}
	// No sign configured: plain template.
	cfg.Sign = ""
	cfg.Template = ""
	if got := buildSMSCodeContent(cfg, "111222"); got != "您的验证码为 111222，3 分钟内有效，请勿泄露给他人。" {
		t.Fatalf("default content = %q", got)
	}
}

func TestSMSConfigConfiguredRequiresCompletenessAndHTTPS(t *testing.T) {
	base := SMSConfig{
		Enabled:          true,
		APIURL:           "https://ffsms.0654.cn/api/v1/send",
		Account:          "acct",
		Password:         "pwd",
		Sign:             "测试",
		Template:         "验证码 {code}",
		CodeTTL:          300,
		SendInterval:     60,
		DailyLimit:       10,
		GlobalDailyLimit: 500,
	}
	if !base.Configured() {
		t.Fatal("complete HTTPS configuration must be usable")
	}
	cases := map[string]func(*SMSConfig){
		"disabled":              func(c *SMSConfig) { c.Enabled = false },
		"plain HTTP public IP":  func(c *SMSConfig) { c.APIURL = "http://120.26.69.132:7891/api/v1/send" },
		"plain HTTP domain":     func(c *SMSConfig) { c.APIURL = "http://sms.example.com/api/v1/send" },
		"empty API URL":         func(c *SMSConfig) { c.APIURL = "" },
		"missing account":       func(c *SMSConfig) { c.Account = "  " },
		"missing password":      func(c *SMSConfig) { c.Password = "" },
		"missing sign":          func(c *SMSConfig) { c.Sign = "" },
		"empty template":        func(c *SMSConfig) { c.Template = "" },
		"template without code": func(c *SMSConfig) { c.Template = "您的验证码已发送" },
	}
	for name, mutate := range cases {
		cfg := base
		mutate(&cfg)
		if cfg.Configured() {
			t.Errorf("%s: incomplete configuration must not count as configured", name)
		}
	}
	for _, loopback := range []string{
		"http://127.0.0.1:18080/api/v1/send",
		"http://localhost:18080/api/v1/send",
		"http://[::1]:18080/api/v1/send",
	} {
		cfg := base
		cfg.APIURL = loopback
		if !cfg.Configured() {
			t.Errorf("loopback HTTP %q must stay usable for local tests", loopback)
		}
	}
}

func TestMemorySMSCodeStoreCompareAndDeleteAndDecr(t *testing.T) {
	ctx := context.Background()
	s := newMemorySMSCodeStore()
	if err := s.Set(ctx, "k", "123456", time.Minute); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.CompareAndDelete(ctx, "k", "000000"); err != nil || ok {
		t.Fatalf("wrong value compare-and-delete = (%v, %v), want (false, nil)", ok, err)
	}
	if v, _ := s.Get(ctx, "k"); v != "123456" {
		t.Fatalf("failed compare-and-delete must not remove the code, got %q", v)
	}
	if ok, err := s.CompareAndDelete(ctx, "k", "123456"); err != nil || !ok {
		t.Fatalf("matching compare-and-delete = (%v, %v), want (true, nil)", ok, err)
	}
	if v, _ := s.Get(ctx, "k"); v != "" {
		t.Fatalf("compared value still stored: %q", v)
	}
	if ok, _ := s.CompareAndDelete(ctx, "k", "123456"); ok {
		t.Fatal("second compare-and-delete of the same value must fail")
	}

	// Decr clamps at zero and removes the key rather than leaving a negative or
	// zero counter behind.
	if n, _ := s.Incr(ctx, "budget", time.Minute); n != 1 {
		t.Fatalf("incr = %d, want 1", n)
	}
	if n, _ := s.Decr(ctx, "budget"); n != 0 {
		t.Fatalf("decr = %d, want 0", n)
	}
	if v, _ := s.Get(ctx, "budget"); v != "" {
		t.Fatalf("budget key must be removed once released to zero, got %q", v)
	}
	if n, _ := s.Decr(ctx, "budget"); n != 0 {
		t.Fatalf("decr of a missing key = %d, want 0", n)
	}
}

func TestMemorySMSCodeStoreSetNXIsAtomic(t *testing.T) {
	ctx := context.Background()
	s := newMemorySMSCodeStore()
	if ok, err := s.SetNX(ctx, "lock", "first", time.Minute); err != nil || !ok {
		t.Fatalf("first SetNX = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := s.SetNX(ctx, "lock", "second", time.Minute); err != nil || ok {
		t.Fatalf("second SetNX on a live key = (%v, %v), want (false, nil)", ok, err)
	}
	if v, _ := s.Get(ctx, "lock"); v != "first" {
		t.Fatalf("failed SetNX must not overwrite the holder's value, got %q", v)
	}
	if ttl, _ := s.TTL(ctx, "lock"); ttl <= 0 {
		t.Fatalf("SetNX must set a TTL, got %v", ttl)
	}
	if err := s.Del(ctx, "lock"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.SetNX(ctx, "lock", "again", time.Minute); !ok {
		t.Fatal("SetNX after release must succeed")
	}

	// Expired keys must be treated as absent so a stale cooldown cannot block.
	if ok, _ := s.SetNX(ctx, "short", "x", 10*time.Millisecond); !ok {
		t.Fatal("SetNX on a fresh key failed")
	}
	time.Sleep(20 * time.Millisecond)
	if ok, _ := s.SetNX(ctx, "short", "y", time.Minute); !ok {
		t.Fatal("SetNX on an expired key must succeed")
	}

	// Only one goroutine may acquire the same key.
	const workers = 32
	var wins int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			<-start
			if ok, _ := s.SetNX(ctx, "race", "x", time.Minute); ok {
				atomic.AddInt32(&wins, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if wins != 1 {
		t.Fatalf("concurrent SetNX winners = %d, want exactly 1", wins)
	}
}

func TestSMSVerifierConsumeIfMatchesIsAtomic(t *testing.T) {
	_, url := newSMSMockGateway(t)
	ctx := context.Background()
	phone := "13800138000"

	for _, reset := range []bool{false, true} {
		name := "register"
		if reset {
			name = "reset"
		}
		t.Run(name, func(t *testing.T) {
			rc := smsTestRuntime(row(KeySMSAPIURL, url))
			v := NewSMSVerifier(rc, nil, nil)
			smsTestFixedClock(v, "20261229")
			var err error
			if reset {
				_, err = v.SendResetCode(ctx, phone)
			} else {
				_, err = v.SendRegisterCode(ctx, phone)
			}
			if err != nil {
				t.Fatalf("send: %v", err)
			}
			codeKey, _ := smsCodeKeys(phone, reset)
			code, _ := v.store.Get(ctx, codeKey)
			if code == "" {
				t.Fatal("code not stored")
			}
			wrong := "000000"
			if code == wrong {
				wrong = "111111"
			}
			// A wrong code never consumes the valid one.
			var wrongOK bool
			if reset {
				wrongOK = v.ConsumeResetCodeIfMatches(ctx, phone, wrong)
			} else {
				wrongOK = v.ConsumeRegisterCodeIfMatches(ctx, phone, wrong)
			}
			if wrongOK {
				t.Fatal("wrong code must not consume the stored code")
			}
			if got, _ := v.store.Get(ctx, codeKey); got != code {
				t.Fatalf("wrong-code attempt removed the valid code: %q", got)
			}

			const workers = 64
			var wins int32
			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(workers)
			for i := 0; i < workers; i++ {
				go func() {
					defer wg.Done()
					<-start
					var ok bool
					if reset {
						ok = v.ConsumeResetCodeIfMatches(ctx, phone, code)
					} else {
						ok = v.ConsumeRegisterCodeIfMatches(ctx, phone, code)
					}
					if ok {
						atomic.AddInt32(&wins, 1)
					}
				}()
			}
			close(start)
			wg.Wait()
			if wins != 1 {
				t.Fatalf("concurrent conditional consumes succeeded %d times, want exactly 1", wins)
			}
			// Neither flow can verify the code afterwards.
			if ok, _ := v.VerifyRegisterCode(ctx, phone, code); ok {
				t.Fatal("register code still verifies after conditional consume")
			}
			if ok, _ := v.VerifyResetCode(ctx, phone, code); ok {
				t.Fatal("reset code still verifies after conditional consume")
			}
			if v.ConsumeRegisterCodeIfMatches(ctx, phone, code) || v.ConsumeResetCodeIfMatches(ctx, phone, code) {
				t.Fatal("already consumed code must never consume twice")
			}
			if v.ConsumeRegisterCodeIfMatches(ctx, phone, "  ") {
				t.Fatal("empty code must never consume")
			}
		})
	}
}

func TestSMSVerifierResetFlowUsesIndependentKeysAndSharedLimits(t *testing.T) {
	gw, url := newSMSMockGateway(t)
	ctx := context.Background()
	phone := "13800138000"
	rc := smsTestRuntime(
		row(KeySMSAPIURL, url),
		row(KeySMSSendInterval, "60"),
		row(KeySMSDailyLimit, "2"),
		row(KeySMSGlobalDailyLimit, "10"),
	)
	v := NewSMSVerifier(rc, nil, nil)
	smsTestFixedClock(v, "20261229")

	if _, err := v.SendRegisterCode(ctx, phone); err != nil {
		t.Fatalf("register send: %v", err)
	}
	regCode, _ := v.store.Get(ctx, smsCodeKey(phone))
	if regCode == "" {
		t.Fatal("registration code not stored")
	}

	// Cooldown is shared between the two flows.
	if _, err := v.SendResetCode(ctx, phone); err == nil {
		t.Fatal("reset send must respect the registration cooldown")
	} else {
		var cd *SMSCooldownError
		if !errors.As(err, &cd) || cd.RetryAfter <= 0 {
			t.Fatalf("reset cooldown error = %v, want *SMSCooldownError", err)
		}
	}
	if gw.count() != 1 {
		t.Fatalf("gateway calls = %d, want 1 (cooldown must not reach the gateway)", gw.count())
	}

	// Release only the cooldown: the reset code may now be sent and must not
	// overwrite the registration code.
	_ = v.store.Del(ctx, smsCooldownKey(phone))
	if _, err := v.SendResetCode(ctx, phone); err != nil {
		t.Fatalf("reset send after cooldown: %v", err)
	}
	resetCode, _ := v.store.Get(ctx, smsResetCodeKey(phone))
	if resetCode == "" {
		t.Fatal("reset code not stored under its own key")
	}
	if got, _ := v.store.Get(ctx, smsCodeKey(phone)); got != regCode {
		t.Fatalf("reset send overwrote the registration code: %q -> %q", regCode, got)
	}
	if gw.count() != 2 {
		t.Fatalf("gateway calls = %d, want 2", gw.count())
	}

	// Each code only verifies through its own flow.
	if ok, msg := v.VerifyRegisterCode(ctx, phone, regCode); !ok {
		t.Fatalf("registration code rejected after reset send: %s", msg)
	}
	if ok, msg := v.VerifyResetCode(ctx, phone, resetCode); !ok {
		t.Fatalf("reset code rejected: %s", msg)
	}
	if regCode != resetCode {
		if ok, _ := v.VerifyResetCode(ctx, phone, regCode); ok {
			t.Fatal("registration code must not verify as a reset code")
		}
		if ok, _ := v.VerifyRegisterCode(ctx, phone, resetCode); ok {
			t.Fatal("reset code must not verify as a registration code")
		}
	}

	// The per-phone daily limit is shared: two messages were sent today.
	_ = v.store.Del(ctx, smsCooldownKey(phone))
	if _, err := v.SendRegisterCode(ctx, phone); !errors.Is(err, ErrSMSDailyLimit) {
		t.Fatalf("shared daily-limit error = %v, want ErrSMSDailyLimit", err)
	}
	if _, err := v.SendResetCode(ctx, phone); !errors.Is(err, ErrSMSDailyLimit) {
		t.Fatalf("shared daily-limit error (reset) = %v, want ErrSMSDailyLimit", err)
	}
	if gw.count() != 2 {
		t.Fatalf("rate-limited sends must not reach the gateway, calls=%d", gw.count())
	}

	// Consuming one flow's code leaves the other flow's code intact.
	if !v.ConsumeResetCodeIfMatches(ctx, phone, resetCode) {
		t.Fatal("reset code conditional consume failed")
	}
	if got, _ := v.store.Get(ctx, smsCodeKey(phone)); got != regCode {
		t.Fatalf("consuming the reset code touched the registration code: %q", got)
	}
}

func TestSMSVerifierResetAttemptsAreIsolatedAndBurn(t *testing.T) {
	_, url := newSMSMockGateway(t)
	ctx := context.Background()
	phone := "13900139000"
	rc := smsTestRuntime(row(KeySMSAPIURL, url), row(KeySMSSendInterval, "10"), row(KeySMSDailyLimit, "10"))
	v := NewSMSVerifier(rc, nil, nil)
	smsTestFixedClock(v, "20261229")
	// Seed both codes directly: this test is about attempt counters, not sending.
	if err := v.store.Set(ctx, smsCodeKey(phone), "123456", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := v.store.Set(ctx, smsResetCodeKey(phone), "654321", time.Minute); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < smsMaxVerifyAttempts; i++ {
		if ok, _ := v.VerifyResetCode(ctx, phone, "111111"); ok {
			t.Fatal("wrong reset code accepted")
		}
	}
	if ok, _ := v.VerifyResetCode(ctx, phone, "654321"); ok {
		t.Fatal("reset code must be burned after its own attempt budget is exhausted")
	}
	// Registration code and its attempt counter are untouched.
	if ok, msg := v.VerifyRegisterCode(ctx, phone, "123456"); !ok {
		t.Fatalf("registration code must survive reset attempts: %s", msg)
	}
	for i := 0; i < smsMaxVerifyAttempts-1; i++ {
		if ok, _ := v.VerifyRegisterCode(ctx, phone, "111111"); ok {
			t.Fatal("wrong register code accepted")
		}
	}
	if ok, msg := v.VerifyRegisterCode(ctx, phone, "123456"); !ok {
		t.Fatalf("registration attempt budget was affected by reset guesses: %s", msg)
	}
}

func TestSMSVerifierGlobalDailyBudgetSharedAndReleased(t *testing.T) {
	gw, url := newSMSMockGateway(t)
	ctx := context.Background()
	rc := smsTestRuntime(
		row(KeySMSAPIURL, url),
		row(KeySMSSendInterval, "10"),
		row(KeySMSDailyLimit, "5"),
		row(KeySMSGlobalDailyLimit, "2"),
	)
	v := NewSMSVerifier(rc, nil, nil)
	smsTestFixedClock(v, "20261229")
	phoneA, phoneB, phoneC := "13800138000", "13900139000", "13700137000"

	if _, err := v.SendRegisterCode(ctx, phoneA); err != nil {
		t.Fatalf("register send A: %v", err)
	}
	if _, err := v.SendResetCode(ctx, phoneB); err != nil {
		t.Fatalf("reset send B: %v", err)
	}
	if gw.count() != 2 {
		t.Fatalf("gateway calls = %d, want 2", gw.count())
	}

	// Budget is shared across both flows: the third message is refused.
	for name, send := range map[string]func(context.Context, string) (int, error){
		"register": v.SendRegisterCode,
		"reset":    v.SendResetCode,
	} {
		if _, err := send(ctx, phoneC); !errors.Is(err, ErrSMSGlobalBudget) {
			t.Fatalf("%s over-budget error = %v, want ErrSMSGlobalBudget", name, err)
		}
	}
	if gw.count() != 2 {
		t.Fatalf("budget-rejected sends must not reach the gateway, calls=%d", gw.count())
	}
	if code, _ := v.store.Get(ctx, smsCodeKey(phoneC)); code != "" {
		t.Fatalf("budget rejection left a registration code behind: %q", code)
	}
	if code, _ := v.store.Get(ctx, smsResetCodeKey(phoneC)); code != "" {
		t.Fatalf("budget rejection left a reset code behind: %q", code)
	}
	if ttl, _ := v.store.TTL(ctx, smsCooldownKey(phoneC)); ttl > 0 {
		t.Fatalf("budget rejection left a cooldown behind (ttl=%v)", ttl)
	}
	if raw, _ := v.store.Get(ctx, smsDailyKey(phoneC, "20261229")); raw != "" {
		t.Fatalf("budget rejection left a per-phone daily slot behind: %q", raw)
	}
	if raw, _ := v.store.Get(ctx, smsGlobalKey("20261229")); raw != "2" {
		t.Fatalf("global budget counter after rejections = %q, want 2 (each rejection must release its slot)", raw)
	}

	// A failed gateway call must release the reserved slot so a retry fits.
	gw2, url2 := newSMSMockGateway(t)
	rc2 := smsTestRuntime(
		row(KeySMSAPIURL, url2),
		row(KeySMSSendInterval, "10"),
		row(KeySMSGlobalDailyLimit, "1"),
	)
	v2 := NewSMSVerifier(rc2, nil, nil)
	smsTestFixedClock(v2, "20261229")
	gw2.setFailure(http.StatusOK, `{"code":"06","message":"余额不足"}`)
	if _, err := v2.SendRegisterCode(ctx, "13600136000"); err == nil {
		t.Fatal("expected gateway failure")
	}
	if raw, _ := v2.store.Get(ctx, smsGlobalKey("20261229")); raw != "" {
		t.Fatalf("failed send must release the reserved budget, counter=%q", raw)
	}
	if raw, _ := v2.store.Get(ctx, smsDailyKey("13600136000", "20261229")); raw != "" {
		t.Fatalf("failed send must release the per-phone daily slot, counter=%q", raw)
	}
	gw2.setFailure(http.StatusOK, `{"code":"00","message":"成功"}`)
	if _, err := v2.SendRegisterCode(ctx, "13600136000"); err != nil {
		t.Fatalf("retry after released budget should succeed: %v", err)
	}
	if gw2.count() != 2 {
		t.Fatalf("gateway calls after retry = %d, want 2", gw2.count())
	}
}

func TestSMSVerifierGlobalBudgetConcurrentReservations(t *testing.T) {
	gw, url := newSMSMockGateway(t)
	ctx := context.Background()
	const limit = 5
	const workers = 40
	rc := smsTestRuntime(
		row(KeySMSAPIURL, url),
		row(KeySMSSendInterval, "10"),
		row(KeySMSDailyLimit, "5"),
		row(KeySMSGlobalDailyLimit, "5"),
	)
	v := NewSMSVerifier(rc, nil, nil)
	smsTestFixedClock(v, "20261229")

	beforeSent, _, beforeRejected := SMSMetricsSnapshot()
	phones := make([]string, workers)
	for i := range phones {
		phones[i] = fmt.Sprintf("138%08d", i)
	}
	var successes, rejected, other int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(phone string) {
			defer wg.Done()
			<-start
			_, err := v.SendRegisterCode(ctx, phone)
			switch {
			case err == nil:
				atomic.AddInt32(&successes, 1)
			case errors.Is(err, ErrSMSGlobalBudget):
				atomic.AddInt32(&rejected, 1)
			default:
				atomic.AddInt32(&other, 1)
			}
		}(phones[i])
	}
	close(start)
	wg.Wait()

	if successes != limit {
		t.Fatalf("successful sends = %d, want exactly the budget limit %d (other errors: %d)", successes, limit, other)
	}
	if rejected != workers-limit || other != 0 {
		t.Fatalf("rejected = %d (want %d), other errors = %d", rejected, workers-limit, other)
	}
	if gw.count() != limit {
		t.Fatalf("gateway calls = %d, want %d", gw.count(), limit)
	}
	if raw, _ := v.store.Get(ctx, smsGlobalKey("20261229")); raw != "5" {
		t.Fatalf("global budget counter after concurrent sends = %q, want 5", raw)
	}
	afterSent, _, afterRejected := SMSMetricsSnapshot()
	if got := afterSent - beforeSent; got != limit {
		t.Errorf("sent counter delta = %d, want %d", got, limit)
	}
	if got := afterRejected - beforeRejected; got != workers-limit {
		t.Errorf("budget-rejected counter delta = %d, want %d", got, workers-limit)
	}
}

func TestSMSVerifierGlobalBudgetZeroMeansUnlimited(t *testing.T) {
	_, url := newSMSMockGateway(t)
	ctx := context.Background()
	rc := smsTestRuntime(
		row(KeySMSAPIURL, url),
		row(KeySMSSendInterval, "10"),
		row(KeySMSDailyLimit, "5"),
		row(KeySMSGlobalDailyLimit, "0"),
	)
	v := NewSMSVerifier(rc, nil, nil)
	smsTestFixedClock(v, "20261229")
	for i, phone := range []string{"13800138001", "13800138002", "13800138003"} {
		if _, err := v.SendRegisterCode(ctx, phone); err != nil {
			t.Fatalf("send %d with unlimited budget: %v", i, err)
		}
	}
	if raw, _ := v.store.Get(ctx, smsGlobalKey("20261229")); raw != "" {
		t.Fatalf("global budget key must not be used when limit=0, got %q", raw)
	}
}

func TestSMSVerifierRejectsPlainHTTPAndRedirects(t *testing.T) {
	ctx := context.Background()

	// Loopback HTTP remains usable for local test gateways.
	_, loopbackURL := newSMSMockGateway(t)
	loopbackRC := smsTestRuntime(row(KeySMSAPIURL, loopbackURL), row(KeySMSSendInterval, "10"))
	if _, err := NewSMSVerifier(loopbackRC, nil, nil).SendRegisterCode(ctx, "13800138000"); err != nil {
		t.Fatalf("loopback HTTP gateway must remain usable for local tests: %v", err)
	}

	// A public plain-HTTP endpoint (the old fallback) is never configured.
	publicRC := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySMSEnabled, "true"),
		row(KeySMSAccount, "acct"),
		row(KeySMSPassword, "pwd"),
		row(KeySMSSign, "测试"),
		row(KeySMSAPIURL, "http://120.26.69.132:7891/api/v1/send"),
	}}, nil)
	if publicRC.SMSConfig().Configured() {
		t.Fatal("public plain-HTTP endpoint must not count as configured")
	}
	if _, err := NewSMSVerifier(publicRC, nil, nil).SendRegisterCode(ctx, "13800138000"); !errors.Is(err, ErrSMSNotConfigured) {
		t.Fatalf("public plain-HTTP send error = %v, want ErrSMSNotConfigured", err)
	}
	// Defence in depth: send() itself refuses a non-HTTPS public URL.
	if err := NewSMSVerifier(publicRC, nil, nil).send(ctx, publicRC.SMSConfig(), "13800138000", "x"); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("send() over public plain HTTP error = %v, want HTTPS refusal", err)
	}

	// Redirects are never followed: the 3xx itself is a send failure and the
	// redirect target never receives credentials.
	var targetHits int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&targetHits, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":"00","message":"成功"}`))
	}))
	t.Cleanup(target.Close)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
	}))
	t.Cleanup(redirector.Close)
	redirRC := smsTestRuntime(row(KeySMSAPIURL, redirector.URL), row(KeySMSSendInterval, "10"))
	rv := NewSMSVerifier(redirRC, nil, nil)
	if _, err := rv.SendRegisterCode(ctx, "13800138000"); err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatalf("redirect send error = %v, want HTTP 302 failure", err)
	}
	if hits := atomic.LoadInt32(&targetHits); hits != 0 {
		t.Fatalf("redirect target was contacted %d times; redirects must not be followed", hits)
	}
	if ttl, _ := rv.store.TTL(ctx, smsCooldownKey("13800138000")); ttl > 0 {
		t.Fatalf("redirect failure left the cooldown active (ttl=%v)", ttl)
	}
	if code, _ := rv.store.Get(ctx, smsCodeKey("13800138000")); code != "" {
		t.Fatalf("redirect failure left a code stored: %q", code)
	}
}

func TestSMSMetricsCountSentFailedAndBudgetRejected(t *testing.T) {
	ctx := context.Background()
	gw, url := newSMSMockGateway(t)
	rc := smsTestRuntime(
		row(KeySMSAPIURL, url),
		row(KeySMSSendInterval, "10"),
		row(KeySMSDailyLimit, "5"),
		row(KeySMSGlobalDailyLimit, "3"),
	)
	v := NewSMSVerifier(rc, nil, nil)
	smsTestFixedClock(v, "20261229")

	beforeSent, beforeFailed, beforeRejected := SMSMetricsSnapshot()
	if _, err := v.SendRegisterCode(ctx, "13800138000"); err != nil {
		t.Fatalf("register send: %v", err)
	}
	if _, err := v.SendResetCode(ctx, "13900139000"); err != nil {
		t.Fatalf("reset send: %v", err)
	}
	// One gateway failure: it must count as failed and release its budget slot.
	gw.setFailure(http.StatusOK, `{"code":"06","message":"余额不足"}`)
	if _, err := v.SendRegisterCode(ctx, "13700137000"); err == nil {
		t.Fatal("expected gateway failure")
	}
	gw.setFailure(http.StatusOK, `{"code":"00","message":"成功"}`)
	// The released slot allows one more success (budget now 3/3)...
	if _, err := v.SendResetCode(ctx, "13600136000"); err != nil {
		t.Fatalf("send after released budget: %v", err)
	}
	// ...and the next one is rejected by the global budget.
	if _, err := v.SendRegisterCode(ctx, "13500135000"); !errors.Is(err, ErrSMSGlobalBudget) {
		t.Fatalf("over-budget error = %v, want ErrSMSGlobalBudget", err)
	}

	afterSent, afterFailed, afterRejected := SMSMetricsSnapshot()
	if got := afterSent - beforeSent; got != 3 {
		t.Errorf("sent counter delta = %d, want 3 (2 first sends + 1 after release)", got)
	}
	if got := afterFailed - beforeFailed; got != 1 {
		t.Errorf("send-failed counter delta = %d, want 1", got)
	}
	if got := afterRejected - beforeRejected; got != 1 {
		t.Errorf("budget-rejected counter delta = %d, want 1", got)
	}
}
