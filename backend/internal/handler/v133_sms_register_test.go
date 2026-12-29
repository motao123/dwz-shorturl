package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"dwz-admin/internal/model"
)

type v133SMSGateway struct {
	mu       sync.Mutex
	requests []map[string]interface{}
	status   int
	reply    string
}

func newV133SMSGateway(t *testing.T) (*v133SMSGateway, string) {
	t.Helper()
	g := &v133SMSGateway{
		status: http.StatusOK,
		reply:  `{"code":"00","message":"成功","data":{"taskId":"v133","createDate":"2026-12-29"}}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var m map[string]interface{}
		_ = json.Unmarshal(raw, &m)
		g.mu.Lock()
		g.requests = append(g.requests, m)
		status, reply := g.status, g.reply
		g.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return g, srv.URL
}

var v133CodeRE = regexp.MustCompile(`\d{6}`)

func (g *v133SMSGateway) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.requests)
}

func (g *v133SMSGateway) last() map[string]interface{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.requests) == 0 {
		return nil
	}
	return g.requests[len(g.requests)-1]
}

func (g *v133SMSGateway) lastCode() string {
	last := g.last()
	if last == nil {
		return ""
	}
	content, _ := last["content"].(string)
	return v133CodeRE.FindString(content)
}

func v133SeedConfig(t *testing.T, hf *legacyHarness, kv map[string]string) {
	t.Helper()
	for k, v := range kv {
		if err := hf.db.Create(&model.SystemConfig{ConfigKey: k, ConfigValue: v, ValueType: "string"}).Error; err != nil {
			t.Fatalf("seed %s: %v", k, err)
		}
	}
	hf.h.runtimeCfg.Invalidate()
}

func v133SetConfig(t *testing.T, hf *legacyHarness, key, value string) {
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

func v133SMSConfig(apiURL string) map[string]string {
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

func v133Bootstrap(t *testing.T, hf *legacyHarness) map[string]interface{} {
	t.Helper()
	jar := newJar(t)
	r := hf.request(jar, http.MethodGet, "/member.php", nil, nil)
	if r.status != http.StatusOK {
		t.Fatalf("bootstrap = %d %s", r.status, r.text())
	}
	data, _ := r.json()["data"].(map[string]interface{})
	if data == nil {
		t.Fatalf("bootstrap missing data: %s", r.text())
	}
	return data
}

func TestV133RegistrationClosed(t *testing.T) {
	hf := newLegacyHarness(t)
	v133SeedConfig(t, hf, map[string]string{"member.registration_enabled": "false"})
	if data := v133Bootstrap(t, hf); data["registration_enabled"] != false {
		t.Fatalf("bootstrap registration_enabled = %v, want false", data["registration_enabled"])
	}
	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)
	r := hf.memberPost(jar, csrf, url.Values{
		"action": {"register"}, "agree": {"1"}, "username": {"closed1"},
		"email": {"closed1@example.com"}, "password": {"Passw0rd123"},
	})
	if r.status != http.StatusForbidden || r.json()["result"] != float64(10030) || !strings.Contains(r.text(), "关闭") {
		t.Fatalf("closed registration = %d %s", r.status, r.text())
	}
	r = hf.memberPost(jar, csrf, url.Values{"action": {"send_sms_code"}, "phone": {"13800138000"}})
	if r.status != http.StatusForbidden || r.json()["result"] != float64(10030) {
		t.Fatalf("closed sms = %d %s", r.status, r.text())
	}
}

func TestV133SendSMSCodeRequiresSMSMode(t *testing.T) {
	hf := newLegacyHarness(t)
	gw, gwURL := newV133SMSGateway(t)
	v133SeedConfig(t, hf, v133SMSConfig(gwURL))

	// Default mode is email: the phone endpoint must explain that.
	if data := v133Bootstrap(t, hf); data["registration_mode"] != "email" || data["sms_available"] != true {
		t.Fatalf("bootstrap = %v", data)
	}
	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)
	r := hf.memberPost(jar, csrf, url.Values{"action": {"send_sms_code"}, "phone": {"13800138000"}})
	if r.status != http.StatusUnprocessableEntity || r.json()["result"] != float64(10032) || !strings.Contains(r.text(), "未开启手机号注册") {
		t.Fatalf("email-mode send = %d %s", r.status, r.text())
	}
	if gw.count() != 0 {
		t.Fatalf("gateway must not be called in email mode, got %d", gw.count())
	}

	// Switch to both: codes are allowed, stored and sent with the signature.
	v133SetConfig(t, hf, "member.registration_mode", "both")
	if data := v133Bootstrap(t, hf); data["registration_mode"] != "both" || data["sms_cooldown"] != float64(60) {
		t.Fatalf("bootstrap after mode=both: %v", data)
	}
	jar2 := newJar(t)
	_, csrf2 := hf.freshCSRF(jar2)
	r = hf.memberPost(jar2, csrf2, url.Values{"action": {"send_sms_code"}, "phone": {"138 0013 8000"}})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("send code = %d %s", r.status, r.text())
	}
	data, _ := r.json()["data"].(map[string]interface{})
	if data["cooldown"] != float64(60) {
		t.Fatalf("cooldown = %v, want 60", data["cooldown"])
	}
	if gw.count() != 1 {
		t.Fatalf("gateway calls = %d, want 1", gw.count())
	}
	last := gw.last()
	if last["mobiles"] != "13800138000" || last["account"] != "acct" {
		t.Fatalf("gateway payload = %v", last)
	}
	if content, _ := last["content"].(string); !strings.HasPrefix(content, "【测试】") || gw.lastCode() == "" {
		t.Fatalf("gateway content = %q", content)
	}

	// Second request inside the cooldown window is refused with retry seconds.
	r = hf.memberPost(jar2, csrf2, url.Values{"action": {"send_sms_code"}, "phone": {"13800138000"}})
	if r.status != http.StatusTooManyRequests || r.json()["result"] != float64(10005) || !strings.Contains(r.text(), "秒后再试") {
		t.Fatalf("cooldown response = %d %s", r.status, r.text())
	}

	// Missing CSRF is rejected before touching the gateway.
	r = hf.request(newJar(t), http.MethodPost, "/member.php", url.Values{"action": {"send_sms_code"}, "phone": {"13900139000"}}, nil)
	if r.status != http.StatusForbidden || r.json()["result"] != float64(10020) {
		t.Fatalf("csrf guard = %d %s", r.status, r.text())
	}
}

func TestV133PhoneRequiredRegistrationFlow(t *testing.T) {
	hf := newLegacyHarness(t)
	gw, gwURL := newV133SMSGateway(t)
	cfg := v133SMSConfig(gwURL)
	cfg["member.registration_mode"] = "phone"
	v133SeedConfig(t, hf, cfg)

	if data := v133Bootstrap(t, hf); data["registration_mode"] != "phone" {
		t.Fatalf("bootstrap mode = %v", data["registration_mode"])
	}
	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)

	// Email-style registration is refused under phone mode.
	r := hf.memberPost(jar, csrf, url.Values{
		"action": {"register"}, "agree": {"1"}, "username": {"phoneuser"},
		"email": {"phoneuser@example.com"}, "password": {"Passw0rd123"},
	})
	if r.status != http.StatusBadRequest || r.json()["result"] != float64(10032) {
		t.Fatalf("email register in phone mode = %d %s", r.status, r.text())
	}

	// Send code.
	r = hf.memberPost(jar, csrf, url.Values{"action": {"send_sms_code"}, "phone": {"13800138000"}})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("send code = %d %s", r.status, r.text())
	}
	code := gw.lastCode()
	if len(code) != 6 {
		t.Fatalf("code not captured: %q", code)
	}
	wrong := "000000"
	if wrong == code {
		wrong = "999999"
	}
	r = hf.memberPost(jar, csrf, url.Values{
		"action": {"register"}, "agree": {"1"}, "username": {"phoneuser"}, "password": {"Passw0rd123"},
		"phone": {"13800138000"}, "sms_code": {wrong},
	})
	if r.status != http.StatusBadRequest || r.json()["result"] != float64(10034) || !strings.Contains(r.text(), "验证码") {
		t.Fatalf("wrong code register = %d %s", r.status, r.text())
	}

	// Register with the correct code (no email field at all).
	r = hf.memberPost(jar, csrf, url.Values{
		"action": {"register"}, "agree": {"1"}, "username": {"phoneuser"}, "password": {"Passw0rd123"},
		"phone": {"13800138000"}, "sms_code": {code},
	})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("phone register = %d %s", r.status, r.text())
	}
	data, _ := r.json()["data"].(map[string]interface{})
	member, _ := data["member"].(map[string]interface{})
	if member["phone"] != "13800138000" || member["phone_verified"] != float64(1) || member["email"] != "" || member["username"] != "phoneuser" {
		t.Fatalf("registered member view = %v", member)
	}

	var row model.Member
	if err := hf.db.Where("username = ?", "phoneuser").First(&row).Error; err != nil {
		t.Fatalf("member row not created: %v", err)
	}
	if row.Phone != "13800138000" || row.PhoneVerified != 1 || row.Email != "sms_13800138000@phone.invalid" {
		t.Fatalf("stored member = phone=%q verified=%d email=%q", row.Phone, row.PhoneVerified, row.Email)
	}

	// The same phone number signs in with the password.
	loginJar := newJar(t)
	_, loginCSRF := hf.freshCSRF(loginJar)
	r = hf.memberPost(loginJar, loginCSRF, url.Values{
		"action": {"login"}, "username": {"13800138000"}, "password": {"Passw0rd123"},
	})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("phone login = %d %s", r.status, r.text())
	}
	if !strings.Contains(r.text(), "phoneuser") {
		t.Fatalf("phone login member = %s", r.text())
	}

	// Re-sending to a registered phone is refused before hitting the gateway.
	before := gw.count()
	r = hf.memberPost(loginJar, loginCSRF, url.Values{"action": {"send_sms_code"}, "phone": {"13800138000"}})
	if r.status != http.StatusBadRequest || r.json()["result"] != float64(10033) || gw.count() != before {
		t.Fatalf("registered phone sms = %d %s (gateway delta %d)", r.status, r.text(), gw.count()-before)
	}

	// Only the original code could be consumed once: a replay fails.
	r = hf.memberPost(loginJar, loginCSRF, url.Values{
		"action": {"register"}, "agree": {"1"}, "username": {"phoneuser2"}, "password": {"Passw0rd123"},
		"phone": {"13800138000"}, "sms_code": {code},
	})
	if r.status != http.StatusBadRequest || r.json()["result"] != float64(10034) {
		t.Fatalf("replayed code register = %d %s", r.status, r.text())
	}
}

func TestV133PhoneRequiredWithoutSMSConfigured(t *testing.T) {
	hf := newLegacyHarness(t)
	v133SeedConfig(t, hf, map[string]string{"member.registration_mode": "phone"})
	if data := v133Bootstrap(t, hf); data["sms_available"] != false {
		t.Fatalf("sms_available = %v, want false", data["sms_available"])
	}
	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)
	r := hf.memberPost(jar, csrf, url.Values{
		"action": {"register"}, "agree": {"1"}, "username": {"nosms"}, "password": {"Passw0rd123"},
		"phone": {"13800138000"}, "sms_code": {"123456"},
	})
	if r.status != http.StatusUnprocessableEntity || r.json()["result"] != float64(10031) || !strings.Contains(r.text(), "短信服务尚未配置") {
		t.Fatalf("phone mode without sms = %d %s", r.status, r.text())
	}
	r = hf.memberPost(jar, csrf, url.Values{"action": {"send_sms_code"}, "phone": {"13800138000"}})
	if r.status != http.StatusUnprocessableEntity || r.json()["result"] != float64(10031) {
		t.Fatalf("send code without sms = %d %s", r.status, r.text())
	}
}

func TestV133BothModeEmailAndPhone(t *testing.T) {
	hf := newLegacyHarness(t)
	gw, gwURL := newV133SMSGateway(t)
	cfg := v133SMSConfig(gwURL)
	cfg["member.registration_mode"] = "both"
	v133SeedConfig(t, hf, cfg)

	// Email registration keeps working.
	emailJar := newJar(t)
	reg, _ := hf.registerMember(emailJar, "bothmail", "Passw0rd123")
	if reg.status != http.StatusOK || reg.json()["result"] != float64(1) {
		t.Fatalf("email register in both mode = %d %s", reg.status, reg.text())
	}

	// Phone registration works too.
	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)
	r := hf.memberPost(jar, csrf, url.Values{"action": {"send_sms_code"}, "phone": {"13900139000"}})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("send code = %d %s", r.status, r.text())
	}
	code := gw.lastCode()
	r = hf.memberPost(jar, csrf, url.Values{
		"action": {"register"}, "agree": {"1"}, "username": {"bothphone"}, "password": {"Passw0rd123"},
		"phone": {"13900139000"}, "sms_code": {code}, "register_type": {"phone"},
	})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("phone register in both mode = %d %s", r.status, r.text())
	}
	var row model.Member
	if err := hf.db.Where("username = ?", "bothphone").First(&row).Error; err != nil {
		t.Fatalf("phone member not created: %v", err)
	}
	if row.Phone != "13900139000" || row.PhoneVerified != 1 {
		t.Fatalf("phone member row = %+v", row)
	}

	// Invalid phone numbers never reach the gateway.
	before := gw.count()
	r = hf.memberPost(jar, csrf, url.Values{"action": {"send_sms_code"}, "phone": {"12345"}})
	if r.status != http.StatusBadRequest || r.json()["result"] != float64(10032) {
		t.Fatalf("invalid phone send = %d %s", r.status, r.text())
	}
	if gw.count() != before {
		t.Fatalf("gateway must not be called for an invalid phone")
	}
}

func TestV133PhoneVerifiedUnlocksBatch(t *testing.T) {
	hf := newLegacyHarness(t)
	gw, gwURL := newV133SMSGateway(t)
	cfg := v133SMSConfig(gwURL)
	cfg["member.registration_mode"] = "phone"
	v133SeedConfig(t, hf, cfg)

	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)
	r := hf.memberPost(jar, csrf, url.Values{"action": {"send_sms_code"}, "phone": {"13700137000"}})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("send code = %d %s", r.status, r.text())
	}
	code := gw.lastCode()
	r = hf.memberPost(jar, csrf, url.Values{
		"action": {"register"}, "agree": {"1"}, "username": {"batchphone"}, "password": {"Passw0rd123"},
		"phone": {"13700137000"}, "sms_code": {code},
	})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("phone register = %d %s", r.status, r.text())
	}
	_, csrf2 := hf.freshCSRF(jar)
	// member.batch_requires_verified defaults to true; a phone-verified member
	// must not be told to verify an email they never had.
	r = hf.request(jar, http.MethodPost, "/batch.php", url.Values{
		"urls": {"https://example.com/phone-batch-1"}, "csrf": {csrf2},
	}, nil)
	if r.status == http.StatusForbidden && r.json()["result"] == float64(10022) && strings.Contains(r.text(), "验证邮箱") {
		t.Fatalf("phone-verified member still blocked from batch: %d %s", r.status, r.text())
	}
}

// v1.34: the site-wide daily budget is enforced across phones and both send
// flows, and the handler maps it to HTTP 429 / result 10005 without calling the
// gateway again.
func TestV134SendSMSCodeGlobalBudgetReturns429(t *testing.T) {
	hf := newLegacyHarness(t)
	gw, gwURL := newV133SMSGateway(t)
	cfg := v133SMSConfig(gwURL)
	cfg["member.registration_mode"] = "both"
	cfg["sms.global_daily_limit"] = "1"
	v133SeedConfig(t, hf, cfg)

	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)
	r := hf.memberPost(jar, csrf, url.Values{"action": {"send_sms_code"}, "phone": {"13800138000"}})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("first send = %d %s", r.status, r.text())
	}
	if gw.count() != 1 {
		t.Fatalf("gateway calls after first send = %d, want 1", gw.count())
	}
	// A different phone passes the per-phone caps but hits the site-wide budget.
	r = hf.memberPost(jar, csrf, url.Values{"action": {"send_sms_code"}, "phone": {"13900139000"}})
	if r.status != http.StatusTooManyRequests || r.json()["result"] != float64(10005) || !strings.Contains(r.text(), "总量") {
		t.Fatalf("global budget response = %d %s", r.status, r.text())
	}
	if gw.count() != 1 {
		t.Fatalf("budget rejection must not reach the gateway, calls=%d", gw.count())
	}
}

// v1.34: a legacy/public plain-HTTP endpoint must not be advertised as usable
// or reached. `sms_available` is false and the send endpoint answers 422/10031.
func TestV134InsecureSMSURLIsNotUsable(t *testing.T) {
	hf := newLegacyHarness(t)
	gw, _ := newV133SMSGateway(t)
	cfg := v133SMSConfig("http://120.26.69.132:7891/api/v1/send")
	cfg["member.registration_mode"] = "both"
	v133SeedConfig(t, hf, cfg)

	if data := v133Bootstrap(t, hf); data["sms_available"] != false {
		t.Fatalf("plain-HTTP SMS endpoint must not report sms_available: %v", data["sms_available"])
	}
	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)
	r := hf.memberPost(jar, csrf, url.Values{"action": {"send_sms_code"}, "phone": {"13800138000"}})
	if r.status != http.StatusUnprocessableEntity || r.json()["result"] != float64(10031) {
		t.Fatalf("plain-HTTP send response = %d %s", r.status, r.text())
	}
	if gw.count() != 0 {
		t.Fatalf("plain-HTTP endpoint must never be contacted, calls=%d", gw.count())
	}
}

// v1.34: two browser sessions racing to register the same phone with the same
// code must result in exactly one account. The conditional consume
// (ConsumeRegisterCodeIfMatches) is the gate; the loser keeps the 10034
// "验证码不正确或已过期" semantics.
func TestV134ConcurrentPhoneRegistrationConsumesCodeOnce(t *testing.T) {
	hf := newLegacyHarness(t)
	gw, gwURL := newV133SMSGateway(t)
	cfg := v133SMSConfig(gwURL)
	cfg["member.registration_mode"] = "phone"
	v133SeedConfig(t, hf, cfg)

	jar := newJar(t)
	_, csrf := hf.freshCSRF(jar)
	r := hf.memberPost(jar, csrf, url.Values{"action": {"send_sms_code"}, "phone": {"13800138000"}})
	if r.status != http.StatusOK || r.json()["result"] != float64(1) {
		t.Fatalf("send code = %d %s", r.status, r.text())
	}
	code := gw.lastCode()
	if len(code) != 6 {
		t.Fatalf("code not captured: %q", code)
	}

	type raceResult struct {
		status int
		result float64
		body   string
		err    error
	}
	const racers = 2
	jars := make([]http.CookieJar, racers)
	csrfs := make([]string, racers)
	usernames := []string{"raceone", "racetwo"}
	for i := 0; i < racers; i++ {
		jars[i] = newJar(t)
		_, csrfs[i] = hf.freshCSRF(jars[i])
	}
	results := make([]raceResult, racers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() {
				if rec := recover(); rec != nil {
					results[i].err = errors.New("panic in racing register")
				}
			}()
			<-start
			resp := hf.memberPost(jars[i], csrfs[i], url.Values{
				"action": {"register"}, "agree": {"1"}, "username": {usernames[i]}, "password": {"Passw0rd123"},
				"phone": {"13800138000"}, "sms_code": {code},
			})
			res, _ := resp.json()["result"].(float64)
			results[i] = raceResult{status: resp.status, result: res, body: resp.text()}
		}(i)
	}
	close(start)
	wg.Wait()

	successes := 0
	for i, res := range results {
		if res.err != nil {
			t.Fatalf("racer %d: %v", i, res.err)
		}
		if res.status == http.StatusOK && res.result == 1 {
			successes++
			continue
		}
		if res.status != http.StatusBadRequest || res.result != float64(10034) || !strings.Contains(res.body, "验证码") {
			t.Errorf("loser %d = %d %s, want 400/10034 with 验证码 message", i, res.status, res.body)
		}
	}
	if successes != 1 {
		t.Fatalf("exactly one concurrent registration must succeed, got %d: %+v", successes, results)
	}
	var count int64
	if err := hf.db.Model(&model.Member{}).Where("phone = ?", "13800138000").Count(&count).Error; err != nil {
		t.Fatalf("count members: %v", err)
	}
	if count != 1 {
		t.Fatalf("members with phone = %d, want exactly 1", count)
	}
}

// The members.phone unique index can still fire after the pre-check (e.g. a
// racing writer from another process). The handler maps that duplicate-key
// error to the readable "该手机号已注册" / 10033 response instead of the generic
// username/email message. This guards the error classification for both MySQL
// and SQLite error shapes.
func TestV134PhoneUniqueConflictIsReadable(t *testing.T) {
	if legacyPhoneUniqueConflict(nil) {
		t.Fatal("nil error must not be classified as a phone conflict")
	}
	cases := []struct {
		msg  string
		want bool
	}{
		{"Error 1062 (23000): Duplicate entry '13800138000' for key 'members.uniq_members_phone_unique'", true},
		{"Error 1062 (23000): Duplicate entry '13800138000' for key 'phone_unique'", true},
		{"UNIQUE constraint failed: members.phone", true},
		{"UNIQUE constraint failed: members.phone_unique", true},
		{"Error 1062 (23000): Duplicate entry 'bob' for key 'members.uk_username'", false},
		{"Error 1062 (23000): Duplicate entry 'bob@example.com' for key 'members.uk_email'", false},
		{"UNIQUE constraint failed: members.username", false},
		{"connection refused", false},
	}
	for _, tc := range cases {
		if got := legacyPhoneUniqueConflict(errors.New(tc.msg)); got != tc.want {
			t.Errorf("legacyPhoneUniqueConflict(%q) = %v, want %v", tc.msg, got, tc.want)
		}
	}
}
