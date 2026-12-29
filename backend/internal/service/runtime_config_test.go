package service

import (
	"errors"
	"strings"
	"testing"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
)

type cfgRepoStub struct {
	rows []model.SystemConfig
	err  error
}

func (c *cfgRepoStub) GetAll() ([]model.SystemConfig, error) {
	if c.err != nil {
		return nil, c.err
	}
	return c.rows, nil
}
func (c *cfgRepoStub) GetByKey(string) (*model.SystemConfig, error) { return nil, errors.New("nf") }
func (c *cfgRepoStub) Upsert(*model.SystemConfig) error             { return nil }
func (c *cfgRepoStub) BatchUpdate([]model.SystemConfig) error       { return nil }
func (c *cfgRepoStub) AddHistory([]model.SystemConfigHistory) error { return nil }
func (c *cfgRepoStub) ListHistory(int) ([]model.SystemConfigHistory, error) {
	return nil, nil
}
func (c *cfgRepoStub) FindHistoryByID(uint64) (*model.SystemConfigHistory, error) {
	return nil, errors.New("nf")
}

func row(key, value string) model.SystemConfig {
	return model.SystemConfig{ConfigKey: key, ConfigValue: value}
}

// TestRuntimeConfig_DefaultsMatchPHP makes sure an unconfigured deployment
// behaves the same on the Go path as on the PHP path, so shipping config
// awareness does not silently change behaviour for existing installs.
func TestRuntimeConfig_DefaultsMatchPHP(t *testing.T) {
	rc := NewRuntimeConfig(&cfgRepoStub{}, nil)

	if !rc.AllowCustomCode() {
		t.Error("allow_custom_code should default to true (PHP default)")
	}
	if rc.RequireRegistration() {
		t.Error("require_registration should default to false (PHP default)")
	}
	if got := rc.BatchMaxURLs(); got != defaultBatchMaxURLs {
		t.Errorf("batch max default = %d, want %d", got, defaultBatchMaxURLs)
	}
	for _, d := range []int{0, 1, 7, 30, 365} {
		if !rc.IsExpireDaysAllowed(d) {
			t.Errorf("expire_days %d should be allowed by default", d)
		}
	}
	if rc.IsExpireDaysAllowed(999999) {
		t.Error("999999 days must not be allowed")
	}
}

// TestRuntimeConfig_ReadsOperatorsValues is the core of #4: the switches the
// admin UI writes must actually reach the Go runtime.
func TestRuntimeConfig_ReadsOperatorsValues(t *testing.T) {
	rc := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeyAllowCustomCode, "false"),
		row(KeyRequireRegistration, "true"),
		row(KeyBatchMaxURLs, "250"),
		row(KeyAllowedExpireDays, "[0,1,30]"),
	}}, nil)

	if rc.AllowCustomCode() {
		t.Error("allow_custom_code=false was ignored")
	}
	if !rc.RequireRegistration() {
		t.Error("require_registration=true was ignored")
	}
	if got := rc.BatchMaxURLs(); got != 250 {
		t.Errorf("batch max = %d, want 250", got)
	}
	if rc.IsExpireDaysAllowed(7) {
		t.Error("7 should no longer be allowed once the whitelist is [0,1,30]")
	}
	if !rc.IsExpireDaysAllowed(30) {
		t.Error("30 should be allowed by [0,1,30]")
	}
}

// TestRuntimeConfig_CommaForm covers the PHP-style comma list as well as the
// JSON array the config catalog stores, since both have existed in this repo.
func TestRuntimeConfig_CommaForm(t *testing.T) {
	rc := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeyAllowedExpireDays, "0, 7,365"),
	}}, nil)

	for _, d := range []int{0, 7, 365} {
		if !rc.IsExpireDaysAllowed(d) {
			t.Errorf("expire_days %d should be allowed", d)
		}
	}
	if rc.IsExpireDaysAllowed(1) {
		t.Error("1 should not be allowed")
	}
}

// TestRuntimeConfig_InvalidValuesFallBack guards the "never delete more than
// intended" style of failure: a garbage value must not turn into a live-but-wrong
// setting (e.g. a batch cap of 0 rejecting every request).
func TestRuntimeConfig_InvalidValuesFallBack(t *testing.T) {
	rc := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeyBatchMaxURLs, "not-a-number"),
		row(KeyAllowedExpireDays, "[1,x]"),
	}}, nil)

	if got := rc.BatchMaxURLs(); got != defaultBatchMaxURLs {
		t.Errorf("garbage batch max = %d, want default %d", got, defaultBatchMaxURLs)
	}
	if !rc.IsExpireDaysAllowed(7) {
		t.Error("garbage whitelist should fall back to the default list")
	}
}

// TestRuntimeConfig_InvalidateMakesChangeImmediate proves the config save path
// can drop the cache; without it a toggle would appear saved but stay inert.
func TestRuntimeConfig_InvalidateMakesChangeImmediate(t *testing.T) {
	repo := &cfgRepoStub{rows: []model.SystemConfig{row(KeyAllowCustomCode, "true")}}
	rc := NewRuntimeConfig(repo, nil)

	if !rc.AllowCustomCode() {
		t.Fatal("expected the initial value to be read")
	}
	repo.rows = []model.SystemConfig{row(KeyAllowCustomCode, "false")}
	if !rc.AllowCustomCode() {
		t.Fatal("cache should still hold the old value (true) before Invalidate")
	}
	rc.Invalidate()
	if rc.AllowCustomCode() {
		t.Error("after Invalidate the new value (false) must be visible")
	}
}

// TestRuntimeConfig_DBErrorIsLoudAndConservative verifies the degraded path:
// when system_configs cannot be read the dangerous switches close, not open.
func TestRuntimeConfig_DBErrorIsLoudAndConservative(t *testing.T) {
	rc := NewRuntimeConfig(&cfgRepoStub{err: errors.New("db down")}, nil)

	if rc.AllowCustomCode() {
		t.Error("with an unreadable config, custom codes must be refused (fail-closed)")
	}
	if !rc.RequireRegistration() {
		t.Error("with an unreadable config, anonymous creation must be refused")
	}
	if rc.LoadError() == nil {
		t.Error("LoadError must surface the degraded state")
	}
}

// TestRuntimeConfig_MemberRateLimit covers the #8/#37 quota resolver: the admin
// UI must be able to tune both numbers, illegal values must fall back (not
// silently disable the gate), and an explicit 0 must stay 0 because that is the
// documented "unlimited" opt-out.
func TestRuntimeConfig_MemberRateLimit(t *testing.T) {
	// Defaults: an install that never opened the config page still gets a bound.
	rc := NewRuntimeConfig(&cfgRepoStub{}, nil)
	if max, window := rc.MemberRateLimit(); max != defaultMemberRateMax || window.Seconds() != defaultMemberRateWindow {
		t.Fatalf("defaults = (%d, %v), want (%d, %ds)",
			max, window, defaultMemberRateMax, defaultMemberRateWindow)
	}

	// Operator values win.
	rc = NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeyMemberRateMax, "30"),
		row(KeyMemberRateWindow, "120"),
	}}, nil)
	if max, window := rc.MemberRateLimit(); max != 30 || window.Seconds() != 120 {
		t.Fatalf("operator values = (%d, %v), want (30, 120s)", max, window)
	}

	// Explicit 0 is the documented opt-out and must survive.
	rc = NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{row(KeyMemberRateMax, "0")}}, nil)
	if max, _ := rc.MemberRateLimit(); max != 0 {
		t.Fatalf("explicit 0 must mean unlimited, got %d", max)
	}

	// Garbage must fall back to the default, never to "unlimited".
	rc = NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeyMemberRateMax, "abc"),
		row(KeyMemberRateWindow, "-5"),
	}}, nil)
	if max, window := rc.MemberRateLimit(); max != defaultMemberRateMax || window.Seconds() != defaultMemberRateWindow {
		t.Fatalf("garbage values = (%d, %v), want defaults", max, window)
	}

	// An absurd window is clamped back to the default so a typo cannot create a
	// window that rejects every request.
	rc = NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{row(KeyMemberRateWindow, "999999")}}, nil)
	if _, window := rc.MemberRateLimit(); window.Seconds() != defaultMemberRateWindow {
		t.Fatalf("absurd window = %v, want default %ds", window, defaultMemberRateWindow)
	}
}

func TestRuntimeConfig_SMTPFallsBackToStaticWhenCatalogEmpty(t *testing.T) {
	static := config.SMTPConfig{Host: "env.example.com", Port: 465, SSL: true, User: "env@example.com", Password: "env-pass", From: "env@example.com"}
	rc := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySMTPEnabled, "true"),
		row(KeySMTPHost, ""),
	}}, nil)
	if got := rc.SMTP(static); got != static {
		t.Fatalf("empty catalog host must keep static config, got %+v", got)
	}
}

func TestRuntimeConfig_SMTPCatalogOverridesStatic(t *testing.T) {
	static := config.SMTPConfig{Host: "old.example.com", Port: 25, User: "old", Password: "old", From: "old@example.com"}
	rc := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySMTPEnabled, "true"),
		row(KeySMTPHost, "smtp.exmail.qq.com"),
		row(KeySMTPPort, "465"),
		row(KeySMTPSSL, "true"),
		row(KeySMTPUser, "info@endgo.top"),
		row(KeySMTPPassword, "secret"),
		row(KeySMTPFrom, ""),
		row(KeySMTPFromName, "短网址"),
	}}, nil)
	got := rc.SMTP(static)
	want := config.SMTPConfig{Host: "smtp.exmail.qq.com", Port: 465, SSL: true, User: "info@endgo.top", Password: "secret", From: "info@endgo.top", FromName: "短网址"}
	if got != want {
		t.Fatalf("SMTP() = %+v, want %+v", got, want)
	}
}

func TestRuntimeConfig_SMTPDefaultsAndInvalidValues(t *testing.T) {
	rc := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySMTPHost, "smtp.example.com"),
		row(KeySMTPPort, "not-a-port"),
		row(KeySMTPSSL, "not-a-bool"),
		row(KeySMTPUser, "user@example.com"),
		row(KeySMTPPassword, "pw"),
	}}, nil)
	got := rc.SMTP(config.SMTPConfig{})
	if got.Port != 465 || !got.SSL || got.From != "user@example.com" || got.FromName != "短网址" {
		t.Fatalf("defaults not applied: %+v", got)
	}

	rc = NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySMTPHost, "smtp.example.com"),
		row(KeySMTPPort, "587"),
		row(KeySMTPSSL, "false"),
		row(KeySMTPFrom, "sender@example.com"),
		row(KeySMTPFromName, "自定义发件人"),
	}}, nil)
	got = rc.SMTP(config.SMTPConfig{})
	if got.Port != 587 || got.SSL || got.From != "sender@example.com" || got.FromName != "自定义发件人" {
		t.Fatalf("explicit values not honored: %+v", got)
	}
}

func TestRuntimeConfig_SMTPDisabledSwitchWins(t *testing.T) {
	static := config.SMTPConfig{Host: "env.example.com", User: "u", Password: "p"}
	rc := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySMTPEnabled, "false"),
		row(KeySMTPHost, "smtp.exmail.qq.com"),
		row(KeySMTPUser, "info@endgo.top"),
		row(KeySMTPPassword, "secret"),
	}}, nil)
	if got := rc.SMTP(static); got != (config.SMTPConfig{}) {
		t.Fatalf("smtp.enabled=false must disable both catalog and static config, got %+v", got)
	}
}

func TestRuntimeConfig_AnalyticsTrustDefaultsAndOverrides(t *testing.T) {
	rc := NewRuntimeConfig(&cfgRepoStub{}, nil)
	if !rc.FilterBots() {
		t.Error("analytics.filter_bots should default to true")
	}
	if got := rc.IPStorageMode(); got != "truncate" {
		t.Errorf("analytics.ip_storage_mode default = %q, want truncate", got)
	}
	var nilRC *RuntimeConfig
	if !nilRC.FilterBots() || nilRC.IPStorageMode() != "truncate" {
		t.Error("nil RuntimeConfig must fall back to safe analytics defaults")
	}

	rc = NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeyFilterBots, "false"),
		row(KeyIPStorageMode, " HASH "),
	}}, nil)
	if rc.FilterBots() {
		t.Error("explicit analytics.filter_bots=false was ignored")
	}
	if got := rc.IPStorageMode(); got != "hash" {
		t.Errorf("normalized ip mode = %q, want hash", got)
	}

	// Unknown mode must never silently disable masking: fall back to truncate.
	rc = NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{row(KeyIPStorageMode, "bogus")}}, nil)
	if got := rc.IPStorageMode(); got != "truncate" {
		t.Errorf("invalid ip mode = %q, want truncate fallback", got)
	}
}

func TestRuntimeConfig_OIDCSettings(t *testing.T) {
	rc := NewRuntimeConfig(&cfgRepoStub{}, nil)
	st := rc.OIDCSettings()
	if st.Enabled || st.AutoCreate != true || st.Scopes != "openid profile email" || st.DefaultRole != "viewer" || st.DisplayName == "" {
		t.Fatalf("unexpected OIDC defaults: %+v", st)
	}
	var nilRC *RuntimeConfig
	if nilRC.OIDCSettings().Enabled {
		t.Error("nil RuntimeConfig must keep OIDC disabled")
	}

	// Enabled flag without issuer/client id stays disabled (fail closed).
	rc = NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeyOIDCEnabled, "true"),
	}}, nil)
	if rc.OIDCSettings().Enabled {
		t.Error("OIDC must stay disabled without issuer/client id")
	}

	rc = NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeyOIDCEnabled, "true"),
		row(KeyOIDCIssuer, " https://accounts.example.com "),
		row(KeyOIDCClientID, " dwz-console "),
		row(KeyOIDCClientSecret, "top-secret"),
		row(KeyOIDCScopes, "openid email"),
		row(KeyOIDCDisplayName, "公司 SSO"),
		row(KeyOIDCAutoCreate, "false"),
		row(KeyOIDCDefaultRole, "operator"),
		row(KeyOIDCAllowedDomains, "Example.com, corp.example.com ,"),
	}}, nil)
	st = rc.OIDCSettings()
	if !st.Enabled || st.Issuer != "https://accounts.example.com" || st.ClientID != "dwz-console" || st.ClientSecret != "top-secret" {
		t.Errorf("OIDC core settings not resolved: %+v", st)
	}
	if st.Scopes != "openid email" || st.DisplayName != "公司 SSO" || st.AutoCreate || st.DefaultRole != "operator" {
		t.Errorf("OIDC behaviour settings not resolved: %+v", st)
	}
	if len(st.AllowedDomains) != 2 || st.AllowedDomains[0] != "example.com" || st.AllowedDomains[1] != "corp.example.com" {
		t.Errorf("allowed domains = %v", st.AllowedDomains)
	}
}

func TestValidateSMSAPIURL(t *testing.T) {
	valid := []string{
		"https://ffsms.0654.cn/api/v1/send",
		"https://sms.example.com:8443/send?x=1",
		"  https://sms.example.com/send  ",
		"http://localhost:8080/api/v1/send",
		"http://localhost./api/v1/send",
		"http://127.0.0.1:18080/api/v1/send",
		"http://127.1.2.3:7891/api/v1/send",
		"http://[::1]:8080/api/v1/send",
	}
	for _, raw := range valid {
		if err := ValidateSMSAPIURL(raw); err != nil {
			t.Errorf("ValidateSMSAPIURL(%q) = %v, want nil", raw, err)
		}
	}
	invalid := []string{
		"",
		"   ",
		"http://120.26.69.132:7891/api/v1/send",
		"http://sms.example.com/api/v1/send",
		"http://127.0.0.1.evil.example/send",
		"http://localhost.evil.example/send",
		"ftp://sms.example.com/send",
		"https://",
		"https://:443/send",
		"//sms.example.com/send",
		"not-a-url",
		"javascript:alert(1)",
	}
	for _, raw := range invalid {
		if err := ValidateSMSAPIURL(raw); err == nil {
			t.Errorf("ValidateSMSAPIURL(%q) = nil, want rejection", raw)
		}
	}
}

// validSMSConfigSnapshot is a complete effective config for an enabled
// gateway; each test mutates exactly one aspect under test.
func validSMSConfigSnapshot() map[string]string {
	return map[string]string{
		KeySMSEnabled:          "true",
		KeySMSAPIURL:           "https://ffsms.0654.cn/api/v1/send",
		KeySMSAccount:          "acct",
		KeySMSPassword:         "secret",
		KeySMSSign:             "短网址",
		KeySMSTemplate:         "您的验证码为 {code}，{minutes} 分钟内有效，请勿泄露给他人。",
		KeySMSCodeTTL:          "300",
		KeySMSSendInterval:     "60",
		KeySMSDailyLimit:       "10",
		KeySMSGlobalDailyLimit: "500",
		KeyRegistrationMode:    "email",
	}
}

func TestValidateSMSConfigSnapshotAcceptsConsistentSnapshots(t *testing.T) {
	if err := ValidateSMSConfigSnapshot(validSMSConfigSnapshot()); err != nil {
		t.Fatalf("complete enabled snapshot rejected: %v", err)
	}
	if err := ValidateSMSConfigSnapshot(nil); err != nil {
		t.Fatalf("empty snapshot (defaults: email registration, SMS off) rejected: %v", err)
	}
	disabled := map[string]string{
		KeySMSEnabled:       "false",
		KeyRegistrationMode: "email",
	}
	if err := ValidateSMSConfigSnapshot(disabled); err != nil {
		t.Fatalf("disabled SMS with email mode rejected: %v", err)
	}
	both := map[string]string{KeyRegistrationMode: "both"}
	if err := ValidateSMSConfigSnapshot(both); err != nil {
		t.Fatalf("both mode without SMS enabled rejected: %v", err)
	}
	// Values are trimmed/case-normalised the same way RuntimeConfig resolves them.
	for _, mode := range []string{"EMAIL", " Both ", "phone"} {
		snap := validSMSConfigSnapshot()
		snap[KeyRegistrationMode] = mode
		if err := ValidateSMSConfigSnapshot(snap); err != nil {
			t.Errorf("registration mode %q with complete SMS rejected: %v", mode, err)
		}
	}
	// Missing optional numeric rows fall back to documented defaults (valid).
	snap := validSMSConfigSnapshot()
	for _, key := range []string{KeySMSCodeTTL, KeySMSSendInterval, KeySMSDailyLimit, KeySMSGlobalDailyLimit} {
		delete(snap, key)
	}
	if err := ValidateSMSConfigSnapshot(snap); err != nil {
		t.Fatalf("missing numeric rows should fall back to defaults, got %v", err)
	}
	// Explicit boundary values are all accepted.
	boundaries := []struct{ key, value string }{
		{KeySMSCodeTTL, "60"}, {KeySMSCodeTTL, "3600"},
		{KeySMSSendInterval, "10"}, {KeySMSSendInterval, "3600"},
		{KeySMSDailyLimit, "1"}, {KeySMSDailyLimit, "100"},
		{KeySMSGlobalDailyLimit, "0"}, {KeySMSGlobalDailyLimit, "100000"},
		{KeySMSGlobalDailyLimit, "500"},
	}
	for _, b := range boundaries {
		snap := validSMSConfigSnapshot()
		snap[b.key] = b.value
		if err := ValidateSMSConfigSnapshot(snap); err != nil {
			t.Errorf("%s=%s at boundary rejected: %v", b.key, b.value, err)
		}
	}
	// Loopback HTTP is accepted while enabled so the admin can point a local
	// test gateway at the built-in test server.
	snap = validSMSConfigSnapshot()
	snap[KeySMSAPIURL] = "http://127.0.0.1:18080/api/v1/send"
	if err := ValidateSMSConfigSnapshot(snap); err != nil {
		t.Fatalf("loopback HTTP URL rejected: %v", err)
	}
	// Phone-only registration is valid when SMS is completely enabled.
	snap = validSMSConfigSnapshot()
	snap[KeyRegistrationMode] = "phone"
	if err := ValidateSMSConfigSnapshot(snap); err != nil {
		t.Fatalf("phone mode with complete SMS rejected: %v", err)
	}
}

func TestValidateSMSConfigSnapshotRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(map[string]string)
		wantSub string
	}{
		{"invalid registration mode", func(s map[string]string) { s[KeyRegistrationMode] = "carrier-pigeon" }, "注册方式"},
		{"invalid registration mode sms", func(s map[string]string) { s[KeyRegistrationMode] = "sms" }, "注册方式"},
		{"enabled without API URL", func(s map[string]string) { delete(s, KeySMSAPIURL) }, "短信接口地址"},
		{"enabled with empty API URL", func(s map[string]string) { s[KeySMSAPIURL] = "  " }, "短信接口地址"},
		{"enabled with public plain HTTP URL", func(s map[string]string) { s[KeySMSAPIURL] = "http://120.26.69.132:7891/api/v1/send" }, "HTTPS"},
		{"enabled with plain HTTP domain", func(s map[string]string) { s[KeySMSAPIURL] = "http://sms.example.com/send" }, "HTTPS"},
		{"enabled without account", func(s map[string]string) { delete(s, KeySMSAccount) }, "账号"},
		{"enabled with blank account", func(s map[string]string) { s[KeySMSAccount] = "  " }, "账号"},
		{"enabled without password", func(s map[string]string) { delete(s, KeySMSPassword) }, "密码"},
		{"enabled with blank password", func(s map[string]string) { s[KeySMSPassword] = " " }, "密码"},
		{"enabled without sign", func(s map[string]string) { delete(s, KeySMSSign) }, "签名"},
		{"enabled with blank sign", func(s map[string]string) { s[KeySMSSign] = " " }, "签名"},
		{"enabled without template", func(s map[string]string) { delete(s, KeySMSTemplate) }, "模板"},
		{"enabled template missing {code}", func(s map[string]string) { s[KeySMSTemplate] = "您的验证码已发送" }, "{code}"},
		{"negative code ttl", func(s map[string]string) { s[KeySMSCodeTTL] = "-1" }, "验证码有效期"},
		{"code ttl too high", func(s map[string]string) { s[KeySMSCodeTTL] = "3601" }, "验证码有效期"},
		{"code ttl not a number", func(s map[string]string) { s[KeySMSCodeTTL] = "abc" }, "验证码有效期"},
		{"send interval too low", func(s map[string]string) { s[KeySMSSendInterval] = "9" }, "发送间隔"},
		{"send interval too high", func(s map[string]string) { s[KeySMSSendInterval] = "3601" }, "发送间隔"},
		{"daily limit zero", func(s map[string]string) { s[KeySMSDailyLimit] = "0" }, "每日上限"},
		{"daily limit too high", func(s map[string]string) { s[KeySMSDailyLimit] = "101" }, "每日上限"},
		{"daily limit not a number", func(s map[string]string) { s[KeySMSDailyLimit] = "ten" }, "每日上限"},
		{"negative global limit", func(s map[string]string) { s[KeySMSGlobalDailyLimit] = "-1" }, "全站每日发送上限"},
		{"global limit too high", func(s map[string]string) { s[KeySMSGlobalDailyLimit] = "100001" }, "全站每日发送上限"},
		{"global limit not a number", func(s map[string]string) { s[KeySMSGlobalDailyLimit] = "many" }, "全站每日发送上限"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := validSMSConfigSnapshot()
			tc.mutate(snap)
			err := ValidateSMSConfigSnapshot(snap)
			if err == nil {
				t.Fatalf("snapshot accepted, want error containing %q", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error = %q, want it to contain %q", err, tc.wantSub)
			}
		})
	}
}

// Forcing phone-only registration while SMS is not completely enabled would
// lock every new visitor out of registration, so the save path must refuse it.
func TestValidateSMSConfigSnapshotRequiresCompleteSMSForPhoneMode(t *testing.T) {
	// Mode only, no SMS rows at all (fresh DB / partial payload).
	if err := ValidateSMSConfigSnapshot(map[string]string{KeyRegistrationMode: "phone"}); err == nil ||
		!strings.Contains(err.Error(), "强制手机号注册") || !strings.Contains(err.Error(), "短信") {
		t.Fatalf("phone mode without SMS error = %v, want Chinese phone+SMS requirement", err)
	}

	// SMS explicitly disabled but otherwise filled in.
	disabled := validSMSConfigSnapshot()
	disabled[KeySMSEnabled] = "false"
	disabled[KeyRegistrationMode] = "phone"
	if err := ValidateSMSConfigSnapshot(disabled); err == nil ||
		!strings.Contains(err.Error(), "强制手机号注册") || !strings.Contains(err.Error(), "未开启") {
		t.Fatalf("phone mode with disabled SMS error = %v", err)
	}

	// Enabled but incomplete (missing sign / template placeholder).
	for _, missing := range []string{KeySMSPassword, KeySMSSign, KeySMSTemplate, KeySMSAccount, KeySMSAPIURL} {
		snap := validSMSConfigSnapshot()
		snap[KeyRegistrationMode] = "phone"
		delete(snap, missing)
		if err := ValidateSMSConfigSnapshot(snap); err == nil || !strings.Contains(err.Error(), "强制手机号注册") {
			t.Errorf("phone mode with missing %s error = %v, want phone-mode rejection", missing, err)
		}
	}

	// A complete enabled config passes.
	ok := validSMSConfigSnapshot()
	ok[KeyRegistrationMode] = "phone"
	if err := ValidateSMSConfigSnapshot(ok); err != nil {
		t.Fatalf("complete phone-mode snapshot rejected: %v", err)
	}
}
