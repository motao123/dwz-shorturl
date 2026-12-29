package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
)

// v1.34 SMS password recovery tests. The helpers below are self-contained on
// purpose: the v1.33 SMS registration tests live in their own file and may
// evolve independently.

type v134SMSGateway struct {
	mu       sync.Mutex
	requests []map[string]interface{}
}

func newV134SMSGateway(t *testing.T) (*v134SMSGateway, string) {
	t.Helper()
	g := &v134SMSGateway{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var m map[string]interface{}
		_ = json.Unmarshal(raw, &m)
		g.mu.Lock()
		g.requests = append(g.requests, m)
		g.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":"00","message":"成功","data":{"taskId":"v134"}}`))
	}))
	t.Cleanup(srv.Close)
	return g, srv.URL
}

func (g *v134SMSGateway) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.requests)
}

func (g *v134SMSGateway) last() map[string]interface{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.requests) == 0 {
		return nil
	}
	return g.requests[len(g.requests)-1]
}

func (g *v134SMSGateway) lastCode() string {
	last := g.last()
	if last == nil {
		return ""
	}
	content, _ := last["content"].(string)
	return v134CodeRE.FindString(content)
}

var v134CodeRE = regexp.MustCompile(`\d{6}`)

func v134SeedConfig(t *testing.T, hf *legacyHarness, kv map[string]string) {
	t.Helper()
	for k, v := range kv {
		if err := hf.db.Create(&model.SystemConfig{ConfigKey: k, ConfigValue: v, ValueType: "string"}).Error; err != nil {
			t.Fatalf("seed %s: %v", k, err)
		}
	}
	hf.h.runtimeCfg.Invalidate()
}

func v134SetConfig(t *testing.T, hf *legacyHarness, key, value string) {
	t.Helper()
	res := hf.db.Model(&model.SystemConfig{}).Where("config_key = ?", key).Update("config_value", value)
	if res.Error != nil {
		t.Fatalf("update %s: %v", key, res.Error)
	}
	if res.RowsAffected == 0 {
		if err := hf.db.Create(&model.SystemConfig{ConfigKey: key, ConfigValue: value, ValueType: "string"}).Error; err != nil {
			t.Fatalf("create %s: %v", key, err)
		}
	}
	hf.h.runtimeCfg.Invalidate()
}

func v134SMSConfig(apiURL string) map[string]string {
	return map[string]string{
		"sms.enabled":       "true",
		"sms.api_url":       apiURL,
		"sms.account":       "acct",
		"sms.password":      "secret",
		"sms.sign":          "测试",
		"sms.send_interval": "60",
		"sms.code_ttl":      "300",
		"sms.daily_limit":   "5",
	}
}

// v134CreatePhoneMember inserts what v1.33 phone registration would store:
// normalised phone, verified flag and the synthetic placeholder email. Creating
// the row directly avoids depending on the generated phone_unique column (the
// harness is SQLite AutoMigrate) and on the shared registration cooldown that
// a real sign-up would leave on the same phone number.
func v134CreatePhoneMember(t *testing.T, hf *legacyHarness, username, phone, password string) *model.Member {
	t.Helper()
	hash, err := pkg.HashPassword(password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	m := model.Member{
		Username:      username,
		Email:         memberPhonePlaceholderEmail(phone),
		PasswordHash:  hash,
		Status:        1,
		Phone:         phone,
		PhoneVerified: 1,
		ResetToken:    "legacy-email-reset-token",
	}
	if err := hf.db.Create(&m).Error; err != nil {
		t.Fatalf("create member: %v", err)
	}
	return &m
}

func v134Login(t *testing.T, hf *legacyHarness, username, password string) (legacyResp, string, http.CookieJar) {
	t.Helper()
	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)
	r := hf.memberPost(jar, csrf, url.Values{"action": {"login"}, "username": {username}, "password": {password}})
	return r, csrf, jar
}

func v134Data(r legacyResp) map[string]interface{} {
	data, _ := r.json()["data"].(map[string]interface{})
	return data
}

// TestV134SMSPasswordResetEndToEnd walks the whole recovery journey: a member
// with a phone-linked account requests a reset code, a wrong code is rejected,
// the right code rotates the password and kills the old session, the old
// password stops working, the new one signs in, and the code cannot be replayed.
func TestV134SMSPasswordResetEndToEnd(t *testing.T) {
	hf := newLegacyHarness(t)
	gw, gwURL := newV134SMSGateway(t)
	v134SeedConfig(t, hf, v134SMSConfig(gwURL))
	// Password recovery must ignore both registration switches: close public
	// sign-up and keep registration_mode=email (the default).
	v134SetConfig(t, hf, "member.registration_enabled", "false")
	if data := v134Data(hf.request(newJar(t), http.MethodGet, "/member.php", nil, nil)); data["registration_enabled"] != false || data["registration_mode"] != "email" {
		t.Fatalf("bootstrap registration settings = %v", data)
	}

	const (
		phone       = "13800138000"
		oldPassword = "OldPassw0rd1"
		newPassword = "NewPassw0rd2"
	)
	member := v134CreatePhoneMember(t, hf, "resetuser", phone, oldPassword)

	// A real logged-in session that must be invalidated by the reset.
	loginResp, _, oldJar := v134Login(t, hf, "resetuser", oldPassword)
	if loginResp.status != http.StatusOK || loginResp.json()["result"] != float64(1) {
		t.Fatalf("pre-reset login = %d %s", loginResp.status, loginResp.text())
	}
	if data := v134Data(hf.request(oldJar, http.MethodGet, "/member.php", nil, nil)); data["member"] == nil {
		t.Fatalf("pre-reset session not logged in: %v", data["member"])
	}

	// A fresh, logged-out browser drives the recovery. No login is required.
	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)

	// 1) Send the reset code. The phone is submitted with spaces to prove the
	//    normalisation used by registration is shared here.
	r := hf.memberPost(jar, csrf, url.Values{"action": {"send_reset_sms_code"}, "phone": {"138 0013 8000"}})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("send reset code = %d %s", r.status, r.text())
	}
	data := v134Data(r)
	if data["cooldown"] != float64(60) || data["ttl"] != float64(300) {
		t.Fatalf("send reset data = %v, want cooldown=60 ttl=300", data)
	}
	if gw.count() != 1 {
		t.Fatalf("gateway calls after reset send = %d, want 1", gw.count())
	}
	if last := gw.last(); last["mobiles"] != phone || last["account"] != "acct" {
		t.Fatalf("gateway payload = %v", last)
	}
	resetCode := gw.lastCode()
	if len(resetCode) != 6 {
		t.Fatalf("reset code not captured: %q", resetCode)
	}

	// A second send inside the per-phone cooldown is mapped to 429 / 10005 and
	// does not reach the gateway or invalidate the code that was just issued.
	r = hf.memberPost(jar, csrf, url.Values{"action": {"send_reset_sms_code"}, "phone": {phone}})
	if r.status != http.StatusTooManyRequests || r.json()["result"] != float64(10005) || !strings.Contains(r.text(), "秒后再试") {
		t.Fatalf("cooldown send = %d %s", r.status, r.text())
	}
	if gw.count() != 1 {
		t.Fatalf("gateway calls after cooldown rejection = %d, want 1", gw.count())
	}

	// 2) Wrong code: 400 with a generic message; password must not change.
	wrong := "000000"
	if wrong == resetCode {
		wrong = "999999"
	}
	r = hf.memberPost(jar, csrf, url.Values{
		"action": {"reset_password_sms"}, "phone": {phone}, "sms_code": {wrong}, "password": {newPassword},
	})
	if r.status != http.StatusBadRequest || r.json()["result"] != float64(10034) || !strings.Contains(r.text(), "验证码不正确或已过期") {
		t.Fatalf("wrong code reset = %d %s", r.status, r.text())
	}
	var stillOld model.Member
	if err := hf.db.Where("id = ?", member.ID).First(&stillOld).Error; err != nil {
		t.Fatalf("reload member: %v", err)
	}
	if !pkg.CheckPassword(stillOld.PasswordHash, oldPassword) {
		t.Fatalf("wrong code changed the password hash")
	}

	// 3) Weak passwords are rejected before the code is touched (8-64 chars,
	//    letters + digits), so the user still has their one valid code.
	for _, weak := range []string{"short1", "onlyletters", "12345678"} {
		r = hf.memberPost(jar, csrf, url.Values{
			"action": {"reset_password_sms"}, "phone": {phone}, "sms_code": {resetCode}, "password": {weak},
		})
		if r.status != http.StatusBadRequest {
			t.Fatalf("weak password %q reset = %d %s", weak, r.status, r.text())
		}
	}

	// 4) Correct code + strong password resets the password.
	r = hf.memberPost(jar, csrf, url.Values{
		"action": {"reset_password_sms"}, "phone": {phone}, "sms_code": {resetCode}, "password": {newPassword},
	})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("reset password = %d %s", r.status, r.text())
	}
	if data := v134Data(r); data["must_login"] != true {
		t.Fatalf("reset data = %v, want must_login=true", data)
	}

	// 5) The successful reset does not sign the caller in automatically.
	if data := v134Data(hf.request(jar, http.MethodGet, "/member.php", nil, nil)); data["member"] != nil {
		t.Fatalf("reset auto-logged-in the browser: %v", data["member"])
	}

	// 6) Database effects: password rotated, reset_token cleared,
	//    token_version bumped and every session row revoked.
	var row model.Member
	if err := hf.db.Where("id = ?", member.ID).First(&row).Error; err != nil {
		t.Fatalf("reload member after reset: %v", err)
	}
	if !pkg.CheckPassword(row.PasswordHash, newPassword) {
		t.Fatalf("stored hash does not match the new password")
	}
	if pkg.CheckPassword(row.PasswordHash, oldPassword) {
		t.Fatalf("stored hash still matches the old password")
	}
	if row.ResetToken != "" || row.ResetExpiresAt != nil {
		t.Fatalf("reset token not cleared: token=%q expires=%v", row.ResetToken, row.ResetExpiresAt)
	}
	if row.TokenVersion != member.TokenVersion+1 {
		t.Fatalf("token_version = %d, want %d", row.TokenVersion, member.TokenVersion+1)
	}
	var activeSessions int64
	if err := hf.db.Model(&model.MemberSession{}).Where("member_id = ? AND revoked_at IS NULL", member.ID).Count(&activeSessions).Error; err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if activeSessions != 0 {
		t.Fatalf("active sessions after reset = %d, want 0", activeSessions)
	}

	// 7) The old logged-in session no longer authenticates.
	if data := v134Data(hf.request(oldJar, http.MethodGet, "/member.php", nil, nil)); data["member"] != nil {
		t.Fatalf("old session still valid after password reset: %v", data["member"])
	}

	// 8) The old password no longer signs in; the new one does.
	r, _, _ = v134Login(t, hf, "resetuser", oldPassword)
	if r.status != http.StatusUnauthorized || r.json()["result"] != float64(10018) {
		t.Fatalf("login with old password = %d %s", r.status, r.text())
	}
	r, _, newSessionJar := v134Login(t, hf, "resetuser", newPassword)
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("login with new password = %d %s", r.status, r.text())
	}
	if data := v134Data(hf.request(newSessionJar, http.MethodGet, "/member.php", nil, nil)); data["member"] == nil {
		t.Fatalf("session logged in with the new password is not valid")
	}
	// The phone number itself also signs in with the new password (v1.33 login).
	r, _, _ = v134Login(t, hf, phone, newPassword)
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("phone login with new password = %d %s", r.status, r.text())
	}

	// 9) The consumed code cannot be replayed, even with another new password.
	r = hf.memberPost(jar, csrf, url.Values{
		"action": {"reset_password_sms"}, "phone": {phone}, "sms_code": {resetCode}, "password": {"ReplayPassw0rd3"},
	})
	if r.status != http.StatusBadRequest || r.json()["result"] != float64(10034) || !strings.Contains(r.text(), "验证码不正确或已过期") {
		t.Fatalf("replayed reset code = %d %s", r.status, r.text())
	}
	var afterReplay model.Member
	if err := hf.db.Where("id = ?", member.ID).First(&afterReplay).Error; err != nil {
		t.Fatalf("reload member after replay: %v", err)
	}
	if !pkg.CheckPassword(afterReplay.PasswordHash, newPassword) {
		t.Fatalf("replayed code changed the password again")
	}
}

// TestV134ResetSendUnknownPhoneDoesNotEnumerate proves that an unregistered
// phone gets the exact same 200 envelope as a known one, never reaches the
// gateway and never reserves the phone's cooldown / daily quota.
func TestV134ResetSendUnknownPhoneDoesNotEnumerate(t *testing.T) {
	hf := newLegacyHarness(t)
	gw, gwURL := newV134SMSGateway(t)
	v134SeedConfig(t, hf, v134SMSConfig(gwURL))
	v134CreatePhoneMember(t, hf, "knownuser", "13800138000", "KnownPassw0rd1")

	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)

	const unknownPhone = "13900139000"
	unknownResp := hf.memberPost(jar, csrf, url.Values{"action": {"send_reset_sms_code"}, "phone": {unknownPhone}})
	if unknownResp.status != http.StatusOK || unknownResp.json()["result"] != float64(1) {
		t.Fatalf("send to unknown phone = %d %s", unknownResp.status, unknownResp.text())
	}
	if gw.count() != 0 {
		t.Fatalf("gateway called for an unknown phone: %d call(s)", gw.count())
	}

	knownResp := hf.memberPost(jar, csrf, url.Values{"action": {"send_reset_sms_code"}, "phone": {"13800138000"}})
	if knownResp.status != http.StatusOK || knownResp.json()["result"] != float64(1) {
		t.Fatalf("send to known phone = %d %s", knownResp.status, knownResp.text())
	}
	if gw.count() != 1 {
		t.Fatalf("gateway calls for known phone = %d, want 1", gw.count())
	}
	// Same status, msg, result and data: nothing distinguishes the two phones.
	if unknownResp.status != knownResp.status || unknownResp.json()["msg"] != knownResp.json()["msg"] ||
		unknownResp.json()["result"] != knownResp.json()["result"] || !reflect.DeepEqual(v134Data(unknownResp), v134Data(knownResp)) {
		t.Fatalf("unknown response leaks existence: unknown=%s known=%s", unknownResp.text(), knownResp.text())
	}
	if cooldown := v134Data(unknownResp)["cooldown"]; cooldown != float64(60) {
		t.Fatalf("unknown phone cooldown = %v, want default 60", cooldown)
	}

	// reset_password_sms uses the same generic 400 for an unknown phone and for
	// a wrong code on a known phone: no account-existence oracle there either.
	unknownReset := hf.memberPost(jar, csrf, url.Values{
		"action": {"reset_password_sms"}, "phone": {"13700137000"}, "sms_code": {"123456"}, "password": {"SomePassw0rd1"},
	})
	wrongKnown := hf.memberPost(jar, csrf, url.Values{
		"action": {"reset_password_sms"}, "phone": {"13800138000"}, "sms_code": {"123456"}, "password": {"SomePassw0rd1"},
	})
	for name, resp := range map[string]legacyResp{"unknown": unknownReset, "known": wrongKnown} {
		if resp.status != http.StatusBadRequest || resp.json()["result"] != float64(10034) || !strings.Contains(resp.text(), "验证码不正确或已过期") {
			t.Fatalf("%s reset = %d %s", name, resp.status, resp.text())
		}
	}
	if unknownReset.json()["msg"] != wrongKnown.json()["msg"] || unknownReset.json()["result"] != wrongKnown.json()["result"] {
		t.Fatalf("reset responses differ: unknown=%s known=%s", unknownReset.text(), wrongKnown.text())
	}

	// The unknown send did not reserve a cooldown (or daily count) for that
	// phone: the registration sender can immediately text it. If send_reset had
	// created a cooldown record, this would fail with 429 / cooldown instead.
	v134SetConfig(t, hf, "member.registration_mode", "both")
	before := gw.count()
	regSend := hf.memberPost(jar, csrf, url.Values{"action": {"send_sms_code"}, "phone": {unknownPhone}})
	if regSend.status != http.StatusOK || regSend.json()["result"] != float64(1) || gw.count() != before+1 {
		t.Fatalf("registration send after unknown reset send = %d %s (gateway delta %d)", regSend.status, regSend.text(), gw.count()-before)
	}
}

// TestV134ResetSMSNotConfiguredAndValidation covers the 10031 / 10032 / CSRF /
// password-policy guards that do not need a live gateway.
func TestV134ResetSMSNotConfiguredAndValidation(t *testing.T) {
	hf := newLegacyHarness(t)
	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)

	// SMS gateway is not configured by default.
	r := hf.memberPost(jar, csrf, url.Values{"action": {"send_reset_sms_code"}, "phone": {"13800138000"}})
	if r.status != http.StatusUnprocessableEntity || r.json()["result"] != float64(10031) || !strings.Contains(r.text(), "短信服务尚未配置") {
		t.Fatalf("send without sms = %d %s", r.status, r.text())
	}
	r = hf.memberPost(jar, csrf, url.Values{"action": {"reset_password_sms"}, "phone": {"13800138000"}, "sms_code": {"123456"}, "password": {"Passw0rd123"}})
	if r.status != http.StatusUnprocessableEntity || r.json()["result"] != float64(10031) {
		t.Fatalf("reset without sms = %d %s", r.status, r.text())
	}

	// Invalid phones are rejected with 10032 before the SMS config check.
	r = hf.memberPost(jar, csrf, url.Values{"action": {"send_reset_sms_code"}, "phone": {"12345"}})
	if r.status != http.StatusBadRequest || r.json()["result"] != float64(10032) {
		t.Fatalf("send invalid phone = %d %s", r.status, r.text())
	}
	r = hf.memberPost(jar, csrf, url.Values{"action": {"reset_password_sms"}, "phone": {"12345"}, "sms_code": {"123456"}, "password": {"Passw0rd123"}})
	if r.status != http.StatusBadRequest || r.json()["result"] != float64(10032) {
		t.Fatalf("reset invalid phone = %d %s", r.status, r.text())
	}

	// Password policy: 8-64 characters containing both a letter and a digit.
	for _, weak := range []string{"short1", "onlyletters", "12345678"} {
		r = hf.memberPost(jar, csrf, url.Values{"action": {"reset_password_sms"}, "phone": {"13800138000"}, "sms_code": {"123456"}, "password": {weak}})
		if r.status != http.StatusBadRequest || !strings.Contains(r.text(), "8-64") {
			t.Fatalf("reset weak password %q = %d %s", weak, r.status, r.text())
		}
	}

	// Missing CSRF is rejected before any validation.
	for _, form := range []url.Values{
		{"action": {"send_reset_sms_code"}, "phone": {"13800138000"}},
		{"action": {"reset_password_sms"}, "phone": {"13800138000"}, "sms_code": {"123456"}, "password": {"Passw0rd123"}},
	} {
		r = hf.request(newJar(t), http.MethodPost, "/member.php", form, nil)
		if r.status != http.StatusForbidden || r.json()["result"] != float64(10020) {
			t.Fatalf("csrf guard for %s = %d %s", form.Get("action"), r.status, r.text())
		}
	}

	// Both actions are POST-only mutations.
	for _, action := range []string{"send_reset_sms_code", "reset_password_sms"} {
		r = hf.request(newJar(t), http.MethodGet, "/member.php?action="+action, nil, nil)
		if r.status != http.StatusMethodNotAllowed {
			t.Fatalf("GET action=%s = %d %s", action, r.status, r.text())
		}
	}
}

// TestV134ResetSMSRateLimits checks the IP bucket on send (10 / 10 min, charged
// even for unknown phones) and the separate bucket on reset (20 / 10 min).
func TestV134ResetSMSRateLimits(t *testing.T) {
	hf := newLegacyHarness(t)
	gw, gwURL := newV134SMSGateway(t)
	v134SeedConfig(t, hf, v134SMSConfig(gwURL))

	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)
	for i := 0; i < 10; i++ {
		phone := fmt.Sprintf("139001390%02d", i)
		r := hf.memberPost(jar, csrf, url.Values{"action": {"send_reset_sms_code"}, "phone": {phone}})
		if r.status != http.StatusOK || r.json()["result"] != float64(1) {
			t.Fatalf("unknown-phone send #%d = %d %s", i+1, r.status, r.text())
		}
	}
	if gw.count() != 0 {
		t.Fatalf("unknown phones must never reach the gateway, got %d call(s)", gw.count())
	}
	r := hf.memberPost(jar, csrf, url.Values{"action": {"send_reset_sms_code"}, "phone": {"13900139010"}})
	if r.status != http.StatusTooManyRequests || r.json()["result"] != float64(10005) {
		t.Fatalf("11th send = %d %s, want 429/10005", r.status, r.text())
	}

	// reset_password_sms has its own per-IP bucket.
	pwJar := newJar(t)
	_, pwCSRF := hf.freshCSRF(pwJar)
	for i := 0; i < 20; i++ {
		r = hf.memberPost(pwJar, pwCSRF, url.Values{
			"action": {"reset_password_sms"}, "phone": {"13900139099"}, "sms_code": {"123456"}, "password": {"Passw0rd123"},
		})
		if r.status != http.StatusBadRequest || r.json()["result"] != float64(10034) {
			t.Fatalf("reset attempt #%d = %d %s", i+1, r.status, r.text())
		}
	}
	r = hf.memberPost(pwJar, pwCSRF, url.Values{
		"action": {"reset_password_sms"}, "phone": {"13900139099"}, "sms_code": {"123456"}, "password": {"Passw0rd123"},
	})
	if r.status != http.StatusTooManyRequests || r.json()["result"] != float64(10005) {
		t.Fatalf("21st reset attempt = %d %s, want 429/10005", r.status, r.text())
	}
}

// TestV134ResetSendMapsGlobalBudgetTo429 ensures the site-wide daily SMS budget
// (task-1's ErrSMSGlobalBudget) is surfaced by the reset sender as 429 / 10005
// without calling the gateway, just like the per-phone cooldown.
func TestV134ResetSendMapsGlobalBudgetTo429(t *testing.T) {
	hf := newLegacyHarness(t)
	gw, gwURL := newV134SMSGateway(t)
	cfg := v134SMSConfig(gwURL)
	cfg["sms.global_daily_limit"] = "1"
	v134SeedConfig(t, hf, cfg)
	v134CreatePhoneMember(t, hf, "budget1", "13800138000", "BudgetPassw0rd1")
	v134CreatePhoneMember(t, hf, "budget2", "13900139000", "BudgetPassw0rd1")

	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)
	r := hf.memberPost(jar, csrf, url.Values{"action": {"send_reset_sms_code"}, "phone": {"13800138000"}})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("first reset send = %d %s", r.status, r.text())
	}
	if gw.count() != 1 {
		t.Fatalf("gateway calls after first send = %d, want 1", gw.count())
	}
	// A different registered phone avoids the per-phone cooldown and runs into
	// the exhausted site-wide budget instead.
	r = hf.memberPost(jar, csrf, url.Values{"action": {"send_reset_sms_code"}, "phone": {"13900139000"}})
	if r.status != http.StatusTooManyRequests || r.json()["result"] != float64(10005) || !strings.Contains(r.text(), "上限") {
		t.Fatalf("global-budget reset send = %d %s", r.status, r.text())
	}
	if gw.count() != 1 {
		t.Fatalf("gateway called after the global budget was exhausted: %d call(s)", gw.count())
	}
}

// TestV134ResetCodeConsumeIsSingleUse races several consumers of the same
// reset code directly against the verifier: exactly one may win, and the code
// is then dead for the HTTP endpoint as well.
func TestV134ResetCodeConsumeIsSingleUse(t *testing.T) {
	hf := newLegacyHarness(t)
	gw, gwURL := newV134SMSGateway(t)
	v134SeedConfig(t, hf, v134SMSConfig(gwURL))
	const (
		phone       = "13800138000"
		oldPassword = "RaceOldPass1"
	)
	v134CreatePhoneMember(t, hf, "raceuser", phone, oldPassword)

	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)
	r := hf.memberPost(jar, csrf, url.Values{"action": {"send_reset_sms_code"}, "phone": {phone}})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("send reset code = %d %s", r.status, r.text())
	}
	code := gw.lastCode()
	if len(code) != 6 {
		t.Fatalf("reset code not captured: %q", code)
	}

	const racers = 8
	var wins int32
	var wg sync.WaitGroup
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if hf.h.sms.ConsumeResetCodeIfMatches(context.Background(), phone, code) {
				atomic.AddInt32(&wins, 1)
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("concurrent consumes = %d, want exactly 1", wins)
	}

	// The code is gone for the endpoint too and the password stays untouched.
	r = hf.memberPost(jar, csrf, url.Values{
		"action": {"reset_password_sms"}, "phone": {phone}, "sms_code": {code}, "password": {"RaceNewPass1"},
	})
	if r.status != http.StatusBadRequest || r.json()["result"] != float64(10034) || !strings.Contains(r.text(), "验证码不正确或已过期") {
		t.Fatalf("reset with consumed code = %d %s", r.status, r.text())
	}
	var row model.Member
	if err := hf.db.Where("phone = ?", phone).First(&row).Error; err != nil {
		t.Fatalf("reload member: %v", err)
	}
	if !pkg.CheckPassword(row.PasswordHash, oldPassword) {
		t.Fatalf("consumed code still changed the password")
	}
}
