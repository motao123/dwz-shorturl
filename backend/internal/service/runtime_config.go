package service

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"

	"go.uber.org/zap"
)

// RuntimeConfig resolves the governance switches an administrator changes in
// the admin UI ("系统配置") into values the Go request path actually reads.
//
// Why this exists (#4): the admin UI exposed at least four switches —
// shorturl.allow_custom_code, shorturl.require_registration, batch.max_urls and
// short_url.allowed_expire_days — that PHP read but the Go side never consulted.
// An operator could turn custom codes off, watch the toggle show "关闭", and the
// member API would keep accepting them. A control plane that lies is worse than
// no control plane, so the switches are now resolved here and consulted by
// short_url.go / member_api.go.
//
// The values are cached for a short TTL: these are read on the hot create path,
// and a 60s staleness window is the right trade for not issuing a query per
// request. A read failure is deliberately NOT fail-open in the dangerous
// direction — see each getter for its default.
type RuntimeConfig struct {
	repo   repository.ConfigRepo
	logger *zap.Logger

	ttl time.Duration

	mu       sync.RWMutex
	loadedAt time.Time
	values   map[string]string
	loadErr  error
}

// Defaults mirror the PHP side (includes/function.php, api.php, batch.php) and
// the seed data, so a deployment that has never opened the config page behaves
// the same on both stacks.
const (
	defaultAllowCustomCode     = true
	defaultRequireRegistration = false
	defaultBatchMaxURLs        = 100
	defaultAllowedExpireDays   = "0,1,7,30,365"

	// Member API quota defaults (#8/#37). 120 requests / 60s per member token is
	// deliberately generous: it must not break the console's own burst (a page
	// load issues several calls), while still bounding an authenticated client
	// that loops the create endpoint. Operators can tune both from the config
	// page; 0 in api_rate_max disables the limit.
	defaultMemberRateMax = 120
	// defaultMemberMaxLinks is the per-member live-link cap when the operator
	// hasn't set member.max_links (#41). Finite on purpose: "unlimited by
	// default" is what let fresh registrations mass-produce phishing links.
	defaultMemberMaxLinks   = 1000
	defaultMemberRateWindow = 60
	minMemberRateWindow     = 1
	maxMemberRateWindow     = 3600

	// Guard rails for the switches an operator can set. A zero/negative batch
	// size would reject every batch request, so it falls back to the default.
	minBatchMaxURLs = 1
	maxBatchMaxURLs = 1000
)

// System config keys, shared with the admin UI catalog.
const (
	KeyAllowCustomCode     = "shorturl.allow_custom_code"
	KeyRequireRegistration = "shorturl.require_registration"
	KeyBatchMaxURLs        = "batch.max_urls"
	KeyAllowedExpireDays   = "short_url.allowed_expire_days"
	KeyMemberRateMax       = "member.api_rate_max"
	// KeyMemberMaxLinks caps how many live links one member account may hold (#41).
	KeyMemberMaxLinks   = "member.max_links"
	KeyMemberRateWindow = "member.api_rate_window"

	// SMTP delivery settings maintained from the admin "系统配置" page. Once a
	// host is saved here it overrides the deployment's SMTP_* env / config.yaml,
	// so mail can be enabled or changed without recreating containers.
	KeySMTPEnabled  = "smtp.enabled"
	KeySMTPHost     = "smtp.host"
	KeySMTPPort     = "smtp.port"
	KeySMTPSSL      = "smtp.ssl"
	KeySMTPUser     = "smtp.user"
	KeySMTPPassword = "smtp.password"
	KeySMTPFrom     = "smtp.from"
	KeySMTPFromName = "smtp.from_name"

	// SMS verification settings (v1.33): 0654 SMS channel 3. Maintained from
	// the admin "系统配置 → 短信服务" group; sms.password is masked on read.
	KeySMSEnabled      = "sms.enabled"
	KeySMSAPIURL       = "sms.api_url"
	KeySMSAccount      = "sms.account"
	KeySMSPassword     = "sms.password"
	KeySMSSign         = "sms.sign"
	KeySMSTemplate     = "sms.template"
	KeySMSCodeTTL      = "sms.code_ttl"
	KeySMSSendInterval = "sms.send_interval"
	KeySMSDailyLimit   = "sms.daily_limit"
	// KeySMSGlobalDailyLimit caps the total number of SMS messages the whole
	// site may send per calendar day (0 = unlimited). Unlike sms.daily_limit
	// (per phone), this one bounds the bill if the endpoint is abused.
	KeySMSGlobalDailyLimit = "sms.global_daily_limit"

	// Member registration switches (v1.33): registration_enabled closes public
	// sign-ups; registration_mode is email / both / phone.
	KeyRegistrationEnabled = "member.registration_enabled"
	KeyRegistrationMode    = "member.registration_mode"

	// KeyAdminRequire2FA enforces TOTP enrollment for admin sign-in. Off by
	// default; enabling it requires the actor to have TOTP enabled already.
	KeyAdminRequire2FA = "security.admin_require_2fa"
	// KeyAdminStepUp requires a fresh TOTP re-verification before high-risk
	// admin mutations (config changes, deletes, secret rotation, ...). Off by
	// default so existing automation keeps working after an upgrade.
	KeyAdminStepUp = "security.admin_step_up"

	// KeyFilterBots toggles bot/crawler filtering for click analytics. On by
	// default: a link pasted into a chat app triggers link-preview fetches and
	// uptime probes hit it periodically — counting those makes every dashboard
	// wrong and lets a probe exhaust a visit-capped link.
	KeyFilterBots = "analytics.filter_bots"
	// KeyIPStorageMode controls how visitor IPs are stored in click_logs
	// (pkg.IPStorage* values). Defaults to truncate (network prefix only).
	KeyIPStorageMode = "analytics.ip_storage_mode"

	// OIDC / SSO admin login (v1.17). Off by default; enabling requires an
	// issuer and client id (plus a secret for confidential clients).
	KeyOIDCEnabled        = "security.oidc_enabled"
	KeyOIDCIssuer         = "security.oidc_issuer"
	KeyOIDCClientID       = "security.oidc_client_id"
	KeyOIDCClientSecret   = "security.oidc_client_secret"
	KeyOIDCScopes         = "security.oidc_scopes"
	KeyOIDCDisplayName    = "security.oidc_display_name"
	KeyOIDCAutoCreate     = "security.oidc_auto_create"
	KeyOIDCDefaultRole    = "security.oidc_default_role"
	KeyOIDCAllowedDomains = "security.oidc_allowed_domains"

	// SAML 2.0 SSO admin login (v1.21). Off by default; enabling requires an
	// IdP metadata URL or metadata XML.
	KeySAMLEnabled        = "security.saml_enabled"
	KeySAMLMetadataURL    = "security.saml_idp_metadata_url"
	KeySAMLMetadataXML    = "security.saml_idp_metadata_xml"
	KeySAMLSPEntityID     = "security.saml_sp_entity_id"
	KeySAMLDisplayName    = "security.saml_display_name"
	KeySAMLAutoCreate     = "security.saml_auto_create"
	KeySAMLDefaultRole    = "security.saml_default_role"
	KeySAMLAllowedDomains = "security.saml_allowed_domains"
	KeySAMLAttrEmail      = "security.saml_attr_email"
	KeySAMLAttrName       = "security.saml_attr_name"

	// SCIM 2.0 user/group provisioning (v1.21). Off by default; enabling
	// requires a bearer token of at least 16 characters.
	KeySCIMEnabled     = "security.scim_enabled"
	KeySCIMToken       = "security.scim_token"
	KeySCIMDefaultRole = "security.scim_default_role"

	defaultFilterBots = true

	defaultOIDCScopes      = "openid profile email"
	defaultOIDCDisplayName = "企业单点登录"
	defaultOIDCDefaultRole = "viewer"

	defaultSAMLDisplayName = "企业单点登录 (SAML)"
	defaultSAMLAttrEmail   = "email"
	defaultSAMLAttrName    = "displayName"
	defaultSCIMDefaultRole = "viewer"
	// minSCIMTokenLength keeps a trivially guessable bearer token from exposing
	// the provisioning API. Shorter values disable SCIM instead of half-opening it.
	minSCIMTokenLength = 16

	defaultSMTPPort     = 465
	defaultSMTPFromName = "短网址"

	// v1.33 SMS gateway (0654 SMS channel 3) and registration defaults.
	defaultSMSAPIURL       = "https://ffsms.0654.cn/api/v1/send"
	defaultSMSTemplate     = "您的验证码为 {code}，{minutes} 分钟内有效，请勿泄露给他人。"
	defaultSMSCodeTTL      = 300
	defaultSMSSendInterval = 60
	defaultSMSDailyLimit   = 10
	// defaultSMSGlobalDailyLimit is the site-wide daily SMS budget (0 = no cap).
	defaultSMSGlobalDailyLimit = 500
	// Guard rails for operator-tunable SMS limits so a typo cannot turn the
	// verification endpoint into a free SMS relay (or an unusable form).
	minSMSCodeTTL          = 60
	maxSMSCodeTTL          = 3600
	minSMSSendInterval     = 10
	maxSMSSendInterval     = 3600
	minSMSDailyLimit       = 1
	maxSMSDailyLimit       = 100
	minSMSGlobalDailyLimit = 0
	maxSMSGlobalDailyLimit = 100000
	// defaultRegistrationMode keeps the historical behaviour (username + email).
	defaultRegistrationMode = "email"
)

// NewRuntimeConfig builds a resolver. A nil repo yields defaults for everything,
// which keeps tests and any deployment without the admin DB working.
func NewRuntimeConfig(repo repository.ConfigRepo, logger *zap.Logger) *RuntimeConfig {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &RuntimeConfig{
		repo:   repo,
		logger: logger,
		ttl:    60 * time.Second,
		values: map[string]string{},
	}
}

// Invalidate forces the next read to hit the database. The admin config handler
// calls this after a successful update so a toggle takes effect immediately
// instead of up to one TTL later.
func (r *RuntimeConfig) Invalidate() {
	r.mu.Lock()
	r.loadedAt = time.Time{}
	r.mu.Unlock()
}

func (r *RuntimeConfig) snapshot() map[string]string {
	r.mu.RLock()
	loaded := !r.loadedAt.IsZero()
	fresh := loaded && time.Since(r.loadedAt) < r.ttl
	values := r.values
	err := r.loadErr
	r.mu.RUnlock()
	if fresh && err == nil {
		return values
	}

	next := map[string]string{}
	var loadErr error
	if r.repo != nil {
		configs, dbErr := r.repo.GetAll()
		if dbErr != nil {
			loadErr = dbErr
		} else {
			for _, c := range configs {
				next[c.ConfigKey] = c.ConfigValue
			}
		}
	}

	r.mu.Lock()
	r.values = next
	r.loadErr = loadErr
	r.loadedAt = time.Now()
	r.mu.Unlock()

	if loadErr != nil {
		// Loud, not silent: a degraded read is exactly the condition that used to
		// make the admin UI silently fail-open without a trace.
		r.logger.Error("读取 system_configs 失败，治理开关回退到默认值（最严）",
			zap.Error(loadErr))
		return nil
	}
	return next
}

// lookup distinguishes "row absent" from "row present but empty" so callers can
// apply their own default without an empty string masquerading as "off".
func (r *RuntimeConfig) lookup(key string) (string, bool) {
	values := r.snapshot()
	if values == nil {
		return "", false
	}
	v, ok := values[key]
	return strings.TrimSpace(v), ok
}

// String returns the runtime config value for key, falling back to def when
// the row is absent, empty, or system_configs cannot be read. It mirrors the
// legacy PHP helpers (system_config_string / system_config_int /
// system_config_bool) used by the single-stack public front (api.php,
// batch.php, member.php, report.php): empty means "use the default", and bool
// is true only for 1/true/on (case-insensitive).
func (r *RuntimeConfig) String(key, def string) string {
	v, ok := r.lookup(key)
	if !ok || v == "" {
		return def
	}
	return v
}

// Int returns a numeric config value or def when absent / non-numeric.
func (r *RuntimeConfig) Int(key string, def int) int {
	v, ok := r.lookup(key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

// Bool returns a boolean config value using the PHP system_config_bool
// semantics (only "1"/"true"/"on" are true, anything else is false); absent or
// empty returns def.
func (r *RuntimeConfig) Bool(key string, def bool) bool {
	v, ok := r.lookup(key)
	if !ok || v == "" {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "on":
		return true
	default:
		return false
	}
}

// AllowCustomCode reports whether custom short codes are accepted.
//
// On a config-read failure this returns false (the restrictive side): if we
// cannot tell whether the gate is closed, we do not accept a caller-supplied
// code. Callers that must distinguish the two conditions can check LoadError.
func (r *RuntimeConfig) AllowCustomCode() bool {
	v, ok := r.lookup(KeyAllowCustomCode)
	if !ok || v == "" {
		if r.LoadError() != nil {
			return false
		}
		return defaultAllowCustomCode
	}
	return parseBool(v, defaultAllowCustomCode)
}

// RequireRegistration reports whether anonymous (unregistered) callers are
// barred from creating links.
func (r *RuntimeConfig) RequireRegistration() bool {
	v, ok := r.lookup(KeyRequireRegistration)
	if !ok || v == "" {
		if r.LoadError() != nil {
			// Treat "unknown" as "registration required": the safe direction for a
			// governance gate. A false negative here lets anonymous abuse through.
			return true
		}
		return defaultRequireRegistration
	}
	return parseBool(v, false)
}

// DefaultBatchMaxURLs is the documented default cap, exported so handlers without
// a runtime-config resolver (unit tests) reject at the same number as production.
func DefaultBatchMaxURLs() int { return defaultBatchMaxURLs }

// BatchMaxURLs is the per-request cap for the batch endpoints, clamped to a
// sane range. The admin UI used to accept 1..1000 here while the frontend
// hard-coded 100, so raising it had no effect (#50); the number is now resolved
// once and handed back to callers instead of duplicated.
func (r *RuntimeConfig) BatchMaxURLs() int {
	v, ok := r.lookup(KeyBatchMaxURLs)
	if !ok || v == "" {
		return defaultBatchMaxURLs
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < minBatchMaxURLs || n > maxBatchMaxURLs {
		r.logger.Warn("batch.max_urls 取值非法，使用默认值",
			zap.String("value", v), zap.Int("default", defaultBatchMaxURLs))
		return defaultBatchMaxURLs
	}
	return n
}

// AllowedExpireDays returns the whitelist of permitted expiry values (in days,
// 0 = permanent). It mirrors the PHP whitelist that only existed on that side
// (#62), so the two create paths agree on what "允许的有效期" means.
func (r *RuntimeConfig) AllowedExpireDays() []int {
	v, ok := r.lookup(KeyAllowedExpireDays)
	if !ok || v == "" {
		return defaultExpireDaysList()
	}
	days, parsed := parseExpireDays(v)
	if !parsed || len(days) == 0 {
		r.logger.Warn("short_url.allowed_expire_days 取值非法，使用默认白名单",
			zap.String("value", v))
		return defaultExpireDaysList()
	}
	return days
}

// IsExpireDaysAllowed reports whether the requested value is on the whitelist.
func (r *RuntimeConfig) IsExpireDaysAllowed(days int) bool {
	for _, d := range r.AllowedExpireDays() {
		if d == days {
			return true
		}
	}
	return false
}

// LoadError exposes the last config-read error so callers can surface a degraded
// state (e.g. an admin banner) instead of silently running on defaults.
func (r *RuntimeConfig) LoadError() error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.values == nil {
		return errors.New("system_configs 不可用")
	}
	return r.loadErr
}

func defaultExpireDaysList() []int { return []int{0, 1, 7, 30, 365} }

// parseExpireDays accepts both the JSON-array form stored by the config catalog
// (`[0,1,7,30,365]`) and the comma form used by PHP (`0,1,7,30,365`).
func parseExpireDays(raw string) ([]int, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	if s == "" {
		return nil, false
	}
	parts := strings.Split(s, ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, false
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// MemberRateLimit returns the per-member quota as (max, window). max <= 0 means
// unlimited. Values outside the sane range fall back to the default rather than
// silently disabling the gate, and the window is clamped to 1..3600s so a typo
// cannot produce a 1ns window that rejects everything.
func (r *RuntimeConfig) MemberRateLimit() (int, time.Duration) {
	max := defaultMemberRateMax
	if v, ok := r.lookup(KeyMemberRateMax); ok && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			r.logger.Warn("member.api_rate_max 取值非法，使用默认值",
				zap.String("value", v), zap.Int("default", defaultMemberRateMax))
		} else {
			max = n
		}
	}

	window := defaultMemberRateWindow
	if v, ok := r.lookup(KeyMemberRateWindow); ok && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < minMemberRateWindow || n > maxMemberRateWindow {
			r.logger.Warn("member.api_rate_window 取值非法，使用默认值",
				zap.String("value", v), zap.Int("default", defaultMemberRateWindow))
		} else {
			window = n
		}
	}

	return max, time.Duration(window) * time.Second
}

// MemberMaxLinks is the per-member cap on live links (0 = unlimited). A value
// that isn't a number falls back to the default rather than silently lifting the
// cap, matching how MemberRateLimit treats a typo.
func (r *RuntimeConfig) MemberMaxLinks() int {
	if r == nil {
		return defaultMemberMaxLinks
	}
	v, ok := r.lookup(KeyMemberMaxLinks)
	if !ok || v == "" {
		return defaultMemberMaxLinks
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		r.logger.Warn("member.max_links 取值非法，使用默认值",
			zap.String("value", v), zap.Int("default", defaultMemberMaxLinks))
		return defaultMemberMaxLinks
	}
	return n
}

// SMTP resolves the outgoing mail configuration for one send.
//
// Resolution order:
//  1. smtp.enabled = false in the admin catalog disables mail delivery outright.
//  2. A non-empty smtp.host in the catalog (saved from the admin UI) is the
//     complete configuration; empty optional fields fall back to their defaults
//     (port 465, SSL on, from = user, from_name = 短网址).
//  3. Otherwise the static deployment config (SMTP_* env / config.yaml) stays
//     authoritative, so installations configured before this catalog existed
//     keep sending after an upgrade with no migration step required.
func (r *RuntimeConfig) SMTP(static config.SMTPConfig) config.SMTPConfig {
	if r == nil {
		return static
	}
	if v, ok := r.lookup(KeySMTPEnabled); ok && v != "" && !parseBool(v, true) {
		return config.SMTPConfig{}
	}
	host, ok := r.lookup(KeySMTPHost)
	if !ok || host == "" {
		return static
	}
	cfg := config.SMTPConfig{
		Host:     host,
		Port:     defaultSMTPPort,
		SSL:      true,
		FromName: defaultSMTPFromName,
	}
	if v, ok := r.lookup(KeySMTPPort); ok && v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 65535 {
			cfg.Port = n
		} else {
			r.logger.Warn("smtp.port 取值非法，使用默认值", zap.String("value", v), zap.Int("default", defaultSMTPPort))
		}
	}
	if v, ok := r.lookup(KeySMTPSSL); ok && v != "" {
		cfg.SSL = parseBool(v, true)
	}
	if v, _ := r.lookup(KeySMTPUser); v != "" {
		cfg.User = v
	}
	if v, _ := r.lookup(KeySMTPPassword); v != "" {
		cfg.Password = v
	}
	if v, _ := r.lookup(KeySMTPFrom); v != "" {
		cfg.From = v
	}
	if v, _ := r.lookup(KeySMTPFromName); v != "" {
		cfg.FromName = v
	}
	if cfg.From == "" {
		cfg.From = cfg.User
	}
	return cfg
}

// AdminRequire2FA reports whether every admin account must have TOTP enrolled
// to sign in. Unset/empty defaults to false so existing deployments keep their
// current login behaviour after an upgrade.
func (r *RuntimeConfig) AdminRequire2FA() bool {
	if r == nil {
		return false
	}
	v, ok := r.lookup(KeyAdminRequire2FA)
	if !ok || v == "" {
		return false
	}
	return parseBool(v, false)
}

// AdminStepUp reports whether high-risk admin mutations require a fresh TOTP
// re-verification. Unset/empty defaults to false so upgrades never lock out
// existing workflows.
func (r *RuntimeConfig) AdminStepUp() bool {
	if r == nil {
		return false
	}
	v, ok := r.lookup(KeyAdminStepUp)
	if !ok || v == "" {
		return false
	}
	return parseBool(v, false)
}

// FilterBots reports whether automated traffic (crawlers, link previews,
// monitors, headless browsers, scripted HTTP clients) must be excluded from
// click stats/counters, visit caps and link.clicked webhooks. Defaults to true;
// an empty/unreadable config keeps the safe default rather than counting noise.
func (r *RuntimeConfig) FilterBots() bool {
	if r == nil {
		return defaultFilterBots
	}
	v, ok := r.lookup(KeyFilterBots)
	if !ok || v == "" {
		return defaultFilterBots
	}
	return parseBool(v, defaultFilterBots)
}

// IPStorageMode returns the normalized visitor IP storage policy
// (full / truncate / hash / none). Defaults to truncate when unset or invalid.
func (r *RuntimeConfig) IPStorageMode() string {
	if r == nil {
		return pkg.IPStorageTruncate
	}
	v, ok := r.lookup(KeyIPStorageMode)
	if !ok || v == "" {
		return pkg.IPStorageTruncate
	}
	return pkg.NormalizeIPStorageMode(v)
}

// OIDCSettings resolves the live OIDC / SSO login configuration from
// system_configs. Disabled unless security.oidc_enabled is true and both the
// issuer and client id are non-empty.
func (r *RuntimeConfig) OIDCSettings() OIDCSettings {
	st := OIDCSettings{
		Scopes:      defaultOIDCScopes,
		DisplayName: defaultOIDCDisplayName,
		DefaultRole: defaultOIDCDefaultRole,
		AutoCreate:  true,
	}
	if r == nil {
		return st
	}
	if v, ok := r.lookup(KeyOIDCEnabled); ok && v != "" {
		st.Enabled = parseBool(v, false)
	}
	if v, ok := r.lookup(KeyOIDCIssuer); ok {
		st.Issuer = strings.TrimSpace(v)
	}
	if v, ok := r.lookup(KeyOIDCClientID); ok {
		st.ClientID = strings.TrimSpace(v)
	}
	if v, ok := r.lookup(KeyOIDCClientSecret); ok {
		st.ClientSecret = strings.TrimSpace(v)
	}
	if v, ok := r.lookup(KeyOIDCScopes); ok && strings.TrimSpace(v) != "" {
		st.Scopes = strings.TrimSpace(v)
	}
	if v, ok := r.lookup(KeyOIDCDisplayName); ok && strings.TrimSpace(v) != "" {
		st.DisplayName = strings.TrimSpace(v)
	}
	if v, ok := r.lookup(KeyOIDCAutoCreate); ok && v != "" {
		st.AutoCreate = parseBool(v, true)
	}
	if v, ok := r.lookup(KeyOIDCDefaultRole); ok && strings.TrimSpace(v) != "" {
		st.DefaultRole = strings.TrimSpace(v)
	}
	if v, ok := r.lookup(KeyOIDCAllowedDomains); ok && v != "" {
		for _, part := range strings.Split(v, ",") {
			if d := strings.ToLower(strings.TrimSpace(part)); d != "" {
				st.AllowedDomains = append(st.AllowedDomains, d)
			}
		}
	}
	if st.Issuer == "" || st.ClientID == "" {
		st.Enabled = false
	}
	return st
}

func parseBool(v string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "on", "yes", "启用":
		return true
	case "0", "false", "off", "no", "禁用":
		return false
	}
	return fallback
}

// SCIMSettings is the resolved SCIM 2.0 provisioning configuration (v1.21).
type SCIMSettings struct {
	Enabled     bool
	Token       string
	DefaultRole string
}

// SAMLSettings resolves the live SAML 2.0 configuration from system_configs.
// Disabled unless security.saml_enabled is true and either an IdP metadata URL
// or metadata XML is configured.
func (r *RuntimeConfig) SAMLSettings() SAMLSettings {
	st := SAMLSettings{
		DisplayName: defaultSAMLDisplayName,
		AutoCreate:  true,
		DefaultRole: defaultOIDCDefaultRole,
		AttrEmail:   defaultSAMLAttrEmail,
		AttrName:    defaultSAMLAttrName,
	}
	if r == nil {
		return st
	}
	if v, ok := r.lookup(KeySAMLEnabled); ok && v != "" {
		st.Enabled = parseBool(v, false)
	}
	if v, ok := r.lookup(KeySAMLMetadataURL); ok {
		st.IDPMetadataURL = strings.TrimSpace(v)
	}
	if v, ok := r.lookup(KeySAMLMetadataXML); ok {
		st.IDPMetadataXML = strings.TrimSpace(v)
	}
	if v, ok := r.lookup(KeySAMLSPEntityID); ok {
		st.SPEntityID = strings.TrimSpace(v)
	}
	if v, ok := r.lookup(KeySAMLDisplayName); ok && strings.TrimSpace(v) != "" {
		st.DisplayName = strings.TrimSpace(v)
	}
	if v, ok := r.lookup(KeySAMLAutoCreate); ok && v != "" {
		st.AutoCreate = parseBool(v, true)
	}
	if v, ok := r.lookup(KeySAMLDefaultRole); ok && strings.TrimSpace(v) != "" {
		st.DefaultRole = strings.TrimSpace(v)
	}
	if v, ok := r.lookup(KeySAMLAllowedDomains); ok && v != "" {
		for _, part := range strings.Split(v, ",") {
			if d := strings.ToLower(strings.TrimSpace(part)); d != "" {
				st.AllowedDomains = append(st.AllowedDomains, d)
			}
		}
	}
	if v, ok := r.lookup(KeySAMLAttrEmail); ok && strings.TrimSpace(v) != "" {
		st.AttrEmail = strings.TrimSpace(v)
	}
	if v, ok := r.lookup(KeySAMLAttrName); ok && strings.TrimSpace(v) != "" {
		st.AttrName = strings.TrimSpace(v)
	}
	if st.IDPMetadataURL == "" && st.IDPMetadataXML == "" {
		st.Enabled = false
	}
	return st
}

// SCIMSettings resolves the SCIM 2.0 provisioning configuration. SCIM stays
// disabled unless explicitly enabled AND a token of at least 16 characters is
// configured, so an operator cannot accidentally expose provisioning with an
// empty or trivially short bearer credential.
func (r *RuntimeConfig) SCIMSettings() SCIMSettings {
	st := SCIMSettings{DefaultRole: defaultSCIMDefaultRole}
	if r == nil {
		return st
	}
	if v, ok := r.lookup(KeySCIMEnabled); ok && v != "" {
		st.Enabled = parseBool(v, false)
	}
	if v, ok := r.lookup(KeySCIMToken); ok {
		st.Token = strings.TrimSpace(v)
	}
	if v, ok := r.lookup(KeySCIMDefaultRole); ok && strings.TrimSpace(v) != "" {
		st.DefaultRole = strings.TrimSpace(v)
	}
	if len(st.Token) < minSCIMTokenLength {
		st.Enabled = false
	}
	return st
}

// SMSConfig is the resolved SMS gateway configuration (v1.33). The values come
// from the admin "系统配置 → 短信服务" group; defaults keep the gateway off
// until an operator fills in the account and password.
type SMSConfig struct {
	Enabled          bool
	APIURL           string
	Account          string
	Password         string
	Sign             string
	Template         string
	CodeTTL          int // 验证码有效期（秒）
	SendInterval     int // 同一手机号发送间隔（秒）
	DailyLimit       int // 同一手机号每日发送上限
	GlobalDailyLimit int // 全站每日发送上限（0=不限制）
}

// Configured reports whether the SMS gateway has everything it needs to send.
// A half-filled form (enabled without credentials, signature or a {code}
// template) behaves like a disabled one, and a non-HTTPS API URL (other than a
// loopback address used by local tests) never counts as configured.
func (c SMSConfig) Configured() bool {
	return c.Enabled &&
		ValidateSMSAPIURL(c.APIURL) == nil &&
		strings.TrimSpace(c.Account) != "" &&
		strings.TrimSpace(c.Password) != "" &&
		strings.TrimSpace(c.Sign) != "" &&
		strings.Contains(c.Template, "{code}")
}

// SMSConfig resolves the SMS gateway settings with bounded fallbacks so an
// out-of-range operator value falls back to the default instead of disabling
// the rate limits that protect the endpoint.
func (r *RuntimeConfig) SMSConfig() SMSConfig {
	cfg := SMSConfig{
		APIURL:           defaultSMSAPIURL,
		Template:         defaultSMSTemplate,
		CodeTTL:          defaultSMSCodeTTL,
		SendInterval:     defaultSMSSendInterval,
		DailyLimit:       defaultSMSDailyLimit,
		GlobalDailyLimit: defaultSMSGlobalDailyLimit,
	}
	if r == nil {
		return cfg
	}
	cfg.Enabled = r.Bool(KeySMSEnabled, false)
	if v := r.String(KeySMSAPIURL, ""); v != "" {
		cfg.APIURL = v
	}
	cfg.Account = r.String(KeySMSAccount, "")
	cfg.Password = r.String(KeySMSPassword, "")
	cfg.Sign = r.String(KeySMSSign, "")
	if v := r.String(KeySMSTemplate, ""); v != "" {
		cfg.Template = v
	}
	if v := r.Int(KeySMSCodeTTL, defaultSMSCodeTTL); v >= minSMSCodeTTL && v <= maxSMSCodeTTL {
		cfg.CodeTTL = v
	}
	if v := r.Int(KeySMSSendInterval, defaultSMSSendInterval); v >= minSMSSendInterval && v <= maxSMSSendInterval {
		cfg.SendInterval = v
	}
	if v := r.Int(KeySMSDailyLimit, defaultSMSDailyLimit); v >= minSMSDailyLimit && v <= maxSMSDailyLimit {
		cfg.DailyLimit = v
	}
	if v := r.Int(KeySMSGlobalDailyLimit, defaultSMSGlobalDailyLimit); v >= minSMSGlobalDailyLimit && v <= maxSMSGlobalDailyLimit {
		cfg.GlobalDailyLimit = v
	}
	return cfg
}

// ValidateSMSAPIURL enforces the v1.34 transport rule for the SMS gateway: the
// endpoint must use HTTPS. Plain HTTP is tolerated only for local development
// and tests, i.e. when the host is localhost or a loopback IP (127.0.0.0/8,
// ::1). The old public HTTP IP fallback is intentionally no longer accepted:
// account credentials and verification codes must not travel in clear text.
func ValidateSMSAPIURL(raw string) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return errors.New("短信接口地址不能为空，请填写 HTTPS 地址")
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" || u.Hostname() == "" {
		return errors.New("短信接口地址格式不正确，请填写完整的 HTTPS 地址")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		// HTTPS is always acceptable, including for loopback test servers
		// fronted by TLS.
		return nil
	case "http":
		if isLoopbackSMSHost(u.Hostname()) {
			return nil
		}
		return errors.New("短信接口地址必须使用 HTTPS（仅 localhost / 回环地址允许 HTTP 用于本地测试）")
	default:
		return errors.New("短信接口地址必须使用 HTTPS（仅 localhost / 回环地址允许 HTTP 用于本地测试）")
	}
}

func isLoopbackSMSHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "localhost" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// ValidateSMSConfigSnapshot validates the effective configuration after a
// BatchUpdate has merged the existing rows with the incoming (mask-resolved)
// values. BatchUpdate saves many keys at once, so a per-key check is not
// enough: enabling SMS with half a configuration, or switching registration to
// phone-only while SMS is disabled, would otherwise leave the public
// registration page in a state nobody can complete.
//
// It returns a user-facing Chinese error; a nil error means the snapshot is
// consistent and safe to persist.
func ValidateSMSConfigSnapshot(values map[string]string) error {
	mode := ""
	if raw, ok := values[KeyRegistrationMode]; ok {
		mode = strings.ToLower(strings.TrimSpace(raw))
		switch mode {
		case "", "email", "both", "phone":
		default:
			return errors.New("注册方式取值无效：仅支持仅邮箱注册（email）、邮箱或手机号均可（both）或强制手机号注册（phone）")
		}
	}

	enabled := parseBool(values[KeySMSEnabled], false)
	if enabled || mode == "phone" {
		if err := validateSMSEnabledSnapshot(values); err != nil {
			if mode == "phone" {
				return fmt.Errorf("强制手机号注册要求先完整启用短信服务：%s", err)
			}
			return err
		}
	}
	return nil
}

// validateSMSEnabledSnapshot requires a complete, working gateway when
// sms.enabled is on. The checks mirror SMSConfig.Configured() but report the
// exact field instead of silently falling back, so an operator can fix the
// form in one pass.
func validateSMSEnabledSnapshot(values map[string]string) error {
	if !parseBool(values[KeySMSEnabled], false) {
		return errors.New("短信服务未开启")
	}
	apiURL := strings.TrimSpace(values[KeySMSAPIURL])
	if err := ValidateSMSAPIURL(apiURL); err != nil {
		return err
	}
	if strings.TrimSpace(values[KeySMSAccount]) == "" {
		return errors.New("短信接口账号不能为空")
	}
	if strings.TrimSpace(values[KeySMSPassword]) == "" {
		return errors.New("短信接口密码不能为空")
	}
	if strings.TrimSpace(values[KeySMSSign]) == "" {
		return errors.New("短信签名不能为空")
	}
	template := strings.TrimSpace(values[KeySMSTemplate])
	if template == "" {
		return errors.New("验证码短信模板不能为空")
	}
	if !strings.Contains(template, "{code}") {
		return errors.New("验证码短信模板必须包含 {code} 占位符，否则用户无法收到验证码")
	}
	for _, rule := range []struct {
		key   string
		label string
		min   int
		max   int
	}{
		{KeySMSCodeTTL, "验证码有效期", minSMSCodeTTL, maxSMSCodeTTL},
		{KeySMSSendInterval, "同一手机号发送间隔", minSMSSendInterval, maxSMSSendInterval},
		{KeySMSDailyLimit, "同一手机号每日上限", minSMSDailyLimit, maxSMSDailyLimit},
		{KeySMSGlobalDailyLimit, "全站每日发送上限", minSMSGlobalDailyLimit, maxSMSGlobalDailyLimit},
	} {
		raw := strings.TrimSpace(values[rule.key])
		if raw == "" {
			// Runtime falls back to the documented default, which is valid.
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			return fmt.Errorf("%s必须是整数（%d-%d）", rule.label, rule.min, rule.max)
		}
		if n < rule.min || n > rule.max {
			return fmt.Errorf("%s必须在 %d-%d 之间", rule.label, rule.min, rule.max)
		}
	}
	return nil
}

// RegistrationEnabled reports whether public self-service registration is open.
// A missing row means "open" (historical behaviour). When system_configs cannot
// be read at all the gate fails closed, matching RequireRegistration.
func (r *RuntimeConfig) RegistrationEnabled() bool {
	if r == nil {
		return true
	}
	v, ok := r.lookup(KeyRegistrationEnabled)
	if !ok || v == "" {
		return r.LoadError() == nil
	}
	return parseBool(v, true)
}

// RegistrationMode returns how new members may register (v1.33):
//
//	email — username + email + password (historical behaviour, default)
//	both  — email registration OR phone + SMS verification code
//	phone — phone + SMS verification code is mandatory
//
// Unknown values fall back to email so a typo cannot lock everyone out.
func (r *RuntimeConfig) RegistrationMode() string {
	if r == nil {
		return defaultRegistrationMode
	}
	switch strings.ToLower(strings.TrimSpace(r.String(KeyRegistrationMode, defaultRegistrationMode))) {
	case "both":
		return "both"
	case "phone":
		return "phone"
	default:
		return defaultRegistrationMode
	}
}
