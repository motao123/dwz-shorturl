package service

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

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

func TestSMSConfigDefaultsAndBounds(t *testing.T) {
	rc := NewRuntimeConfig(&cfgRepoStub{}, nil)
	cfg := rc.SMSConfig()
	if cfg.Configured() {
		t.Fatal("sms gateway must default to unconfigured (disabled)")
	}
	if cfg.APIURL != defaultSMSAPIURL || cfg.Template != defaultSMSTemplate {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.CodeTTL != 300 || cfg.SendInterval != 60 || cfg.DailyLimit != 10 {
		t.Fatalf("unexpected numeric defaults: %+v", cfg)
	}

	bad := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySMSEnabled, "true"),
		row(KeySMSAccount, "acc"),
		row(KeySMSPassword, "pwd"),
		row(KeySMSCodeTTL, "999999"),
		row(KeySMSSendInterval, "1"),
		row(KeySMSDailyLimit, "0"),
	}}, nil)
	got := bad.SMSConfig()
	if got.CodeTTL != defaultSMSCodeTTL || got.SendInterval != defaultSMSSendInterval || got.DailyLimit != defaultSMSDailyLimit {
		t.Fatalf("out-of-range values must fall back to defaults: %+v", got)
	}
	if !got.Configured() {
		t.Fatal("configured gateway must report ready")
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
