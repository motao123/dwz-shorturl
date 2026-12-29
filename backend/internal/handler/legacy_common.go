package handler

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// LegacyFrontHandler serves the public entry points that used to be PHP files
// (api.php / batch.php / member.php / report.php / do.php / index.php /
// sitemap.php / rum.php / stats.php). The URLs are kept byte-for-byte so
// existing clients, bookmarks and integration suites continue to work, but
// every request is now executed by the Go backend — the PHP runtime has been
// removed from the deployment (v1.29 single stack).
type LegacyFrontHandler struct {
	adminDB     *gorm.DB
	publicDB    *gorm.DB
	memberRepo  repository.MemberRepo
	wjoyLogRepo repository.WjoyLogRepo
	runtimeCfg  *service.RuntimeConfig
	limiter     *pkg.RateLimiter
	rdb         *redis.Client
	webhookSvc  service.WebhookService
	redirect    *RedirectHandler
	logger      *zap.Logger
	baseURL     string
	stats       config.StatsConfig
	rumLog      string
	// sms drives the phone verification-code lifecycle (v1.33). Wired from
	// Redis + RuntimeConfig in NewLegacyFrontHandler unless injected in tests.
	sms *service.SMSVerifier
}

// LegacyFrontDeps carries the collaborators wired in cmd/server. Keeping the
// struct explicit makes it easy to construct in tests and impossible to forget
// a dependency when wiring a new entry point.
type LegacyFrontDeps struct {
	AdminDB     *gorm.DB
	PublicDB    *gorm.DB
	MemberRepo  repository.MemberRepo
	WjoyLogRepo repository.WjoyLogRepo
	RuntimeCfg  *service.RuntimeConfig
	Limiter     *pkg.RateLimiter
	Redis       *redis.Client
	WebhookSvc  service.WebhookService
	Redirect    *RedirectHandler
	Logger      *zap.Logger
	BaseURL     string
	Stats       config.StatsConfig
	// SMS is optional; tests inject a verifier, production builds one from
	// RuntimeCfg + Redis so verification state is shared across instances.
	SMS *service.SMSVerifier
}

// NewLegacyFrontHandler builds the single-stack public front handler.
func NewLegacyFrontHandler(d LegacyFrontDeps) *LegacyFrontHandler {
	logger := d.Logger
	if logger == nil {
		logger = zap.NewNop()
	}
	sms := d.SMS
	if sms == nil {
		sms = service.NewSMSVerifier(d.RuntimeCfg, d.Redis, logger)
	}
	return &LegacyFrontHandler{
		adminDB:     d.AdminDB,
		publicDB:    d.PublicDB,
		memberRepo:  d.MemberRepo,
		wjoyLogRepo: d.WjoyLogRepo,
		runtimeCfg:  d.RuntimeCfg,
		limiter:     d.Limiter,
		rdb:         d.Redis,
		webhookSvc:  d.WebhookSvc,
		redirect:    d.Redirect,
		logger:      logger,
		baseURL:     strings.TrimRight(d.BaseURL, "/"),
		stats:       d.Stats,
		rumLog:      defaultRUMLogPath(),
		sms:         sms,
	}
}

// pdb returns the public-schema database (members / wjoy_log / violation_reviews),
// falling back to the admin handle when a deployment only configured one DB.
func (h *LegacyFrontHandler) pdb() *gorm.DB {
	if h.publicDB != nil {
		return h.publicDB
	}
	return h.adminDB
}

func (h *LegacyFrontHandler) dispatchEvent(event string, payload map[string]interface{}) {
	if h.webhookSvc == nil {
		return
	}
	// 0 = every workspace: the legacy front had no workspace concept and used to
	// fan out to every active subscriber.
	h.webhookSvc.Dispatch(0, event, payload)
}

// publicBaseURL resolves the configured public origin for the legacy front.
func (h *LegacyFrontHandler) publicBaseURL() string {
	if h.baseURL != "" {
		return strings.TrimRight(h.baseURL, "/")
	}
	if cfg := config.Get(); cfg != nil {
		return strings.TrimRight(cfg.Public.BaseURL, "/")
	}
	return ""
}

// legacyPublicShortURL builds the absolute short address for a uid, honouring
// a member-selected bound domain exactly like public_short_url() did in PHP.
func (h *LegacyFrontHandler) legacyPublicShortURL(uid string, domainID *uint64, memberID uint64) string {
	if domainID != nil && *domainID > 0 && memberID > 0 && h.adminDB != nil {
		var row struct {
			Domain string
			Scheme string
		}
		err := h.adminDB.Table("domains").
			Select("domain, scheme").
			Where("id = ? AND status = 1 AND deleted_at IS NULL", *domainID).
			Limit(1).Scan(&row).Error
		if err == nil && row.Domain != "" {
			scheme := row.Scheme
			if scheme == "" {
				scheme = "https"
			}
			if regexp.MustCompile(`^[a-zA-Z0-9.-]+$`).MatchString(row.Domain) && strings.Contains(row.Domain, ".") {
				return scheme + "://" + row.Domain + "/" + uid
			}
		}
	}
	base := h.baseURL
	if base == "" {
		if cfg := config.Get(); cfg != nil {
			base = strings.TrimRight(cfg.Public.BaseURL, "/")
		}
	}
	if base == "" {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return base + "/" + uid
}

// ---------------------------------------------------------------------------
// Small JSON / random / escaping helpers shared by the legacy endpoints.
// ---------------------------------------------------------------------------

func legacyRandomHex(bytesLen int) string {
	buf := make([]byte, bytesLen)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand failing is not recoverable in any meaningful way; fall
		// back to a time-derived value so a token is still unpredictable
		// enough to avoid a hard failure on a single request.
		return hex.EncodeToString([]byte(time.Now().Format("150405.000000000")))
	}
	return hex.EncodeToString(buf)
}

// legacyWriteJSON renders JSON with PHP's JSON_UNESCAPED_UNICODE |
// JSON_UNESCAPED_SLASHES semantics (no HTML escaping, trailing newline
// trimmed), matching the wire format legacy clients and tests expect.
func legacyWriteJSON(c *gin.Context, status int, v interface{}) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err == nil {
		raw := bytes.TrimRight(buf.Bytes(), "\n")
		c.Header("Content-Type", "application/json; charset=utf-8")
		c.Status(status)
		_, _ = c.Writer.Write(raw)
		return
	}
	c.Header("Content-Type", "application/json; charset=utf-8")
	c.Status(status)
	_, _ = c.Writer.Write([]byte(`{"code":0,"msg":"encode error","result":10010}`))
}

// legacyFormString reads a form/query value the way PHP's $_POST / $_REQUEST
// do (first value, string only).
func legacyPostString(c *gin.Context, key string) string {
	if c.Request.Method == http.MethodPost || c.Request.Method == http.MethodPut || c.Request.Method == http.MethodPatch {
		if err := c.Request.ParseForm(); err == nil {
			if vals, ok := c.Request.PostForm[key]; ok && len(vals) > 0 {
				return vals[0]
			}
		}
	}
	return ""
}

func legacyRequestString(c *gin.Context, key string) string {
	if v := legacyPostString(c, key); v != "" {
		return v
	}
	return c.Query(key)
}

// legacyHTTPS follows the same rule as pkg.RequestIsHTTPS: direct TLS wins,
// and X-Forwarded-Proto is honoured only from a configured trusted proxy so a
// client cannot talk itself into a Secure cookie over plain HTTP.
func legacyHTTPS(c *gin.Context) bool { return pkg.RequestIsHTTPS(c) }

// ---------------------------------------------------------------------------
// Legacy session: a signed cookie holding the same tiny state PHP kept in
// $_SESSION (member id, jti, token_version, csrf). Keeping it client-side and
// HMAC-signed avoids a server-side session store while preserving the exact
// semantics: CSRF persists across requests until logout, login rotates the jti,
// and session validity is still checked against members/member_sessions on
// every request.
// ---------------------------------------------------------------------------

const legacySessionCookieName = "dwz_member"
const legacyMemberTokenCookie = "dwz_member_token"

type legacySession struct {
	MemberID     uint64 `json:"mid,omitempty"`
	JTI          string `json:"jti,omitempty"`
	TokenVersion int    `json:"tv,omitempty"`
	CSRF         string `json:"csrf"`
}

func legacyMemberSecret() string {
	if cfg := config.Get(); cfg != nil {
		return cfg.JWT.MemberSecret
	}
	return ""
}

func newLegacySession() *legacySession {
	return &legacySession{CSRF: legacyRandomHex(16)}
}

func (s *legacySession) encode(secret string) string {
	payload, _ := json.Marshal(s)
	body := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func decodeLegacySession(raw, secret string) (*legacySession, bool) {
	parts := strings.SplitN(raw, ".", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0]))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, false
	}
	var s legacySession
	if err := json.Unmarshal(payload, &s); err != nil {
		return nil, false
	}
	if s.CSRF == "" {
		s.CSRF = legacyRandomHex(16)
	}
	return &s, true
}

// loadLegacySession returns the verified session cookie or a fresh one. A
// tampered cookie is treated as absent (new anonymous session).
func loadLegacySession(c *gin.Context) *legacySession {
	raw, err := c.Cookie(legacySessionCookieName)
	if err == nil && raw != "" {
		if s, ok := decodeLegacySession(raw, legacyMemberSecret()); ok {
			return s
		}
	}
	return newLegacySession()
}

func setLegacySessionCookie(c *gin.Context, s *legacySession) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     legacySessionCookieName,
		Value:    s.encode(legacyMemberSecret()),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   legacyHTTPS(c),
	})
}

func clearLegacySessionCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     legacySessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   legacyHTTPS(c),
	})
}

func setLegacyMemberTokenCookie(c *gin.Context, token string) {
	ck := &http.Cookie{
		Name:     legacyMemberTokenCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   legacyHTTPS(c),
	}
	if token == "" {
		ck.MaxAge = -1
	}
	http.SetCookie(c.Writer, ck)
}

func legacyCSRFEqual(want, got string) bool {
	if want == "" || got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

// subtleCompare is a constant-time string equality helper (used for bearer
// tokens where a timing side channel would help an attacker guess the secret).
func subtleCompare(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// ---------------------------------------------------------------------------
// Member helpers shared by member.php / batch.php / api.php.
// ---------------------------------------------------------------------------

// legacyMemberView mirrors the column subset PHP's member_current() returned:
// password hashes and TOTP secrets are never included.
type legacyMemberView struct {
	ID            uint64 `json:"id"`
	Username      string `json:"username"`
	Email         string `json:"email"`
	Status        int8   `json:"status"`
	EmailVerified int8   `json:"email_verified"`
	Phone         string `json:"phone"`
	PhoneVerified int8   `json:"phone_verified"`
	TokenVersion  int    `json:"token_version"`
	TotpEnabled   int8   `json:"totp_enabled"`
	CreatedAt     string `json:"created_at"`
}

func legacyFormatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}

func legacyFormatTimePtr(t *time.Time) interface{} {
	if t == nil || t.IsZero() {
		return nil
	}
	return legacyFormatTime(*t)
}

// ---------------------------------------------------------------------------
// URL validation / paging helpers.
// ---------------------------------------------------------------------------

var legacyEmailPattern = regexp.MustCompile(`^[A-Za-z0-9.!#$%&'*+/=?^_` + "`" + `{|}~-]+@[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)+$`)

func legacyValidEmail(s string) bool {
	if len(s) == 0 || len(s) > 254 {
		return false
	}
	return legacyEmailPattern.MatchString(s)
}

// legacyValidateLongURL mirrors validate_long_url() from the PHP front:
// empty / too long / malformed / SSRF-blocked / DNS-unresolved are mapped to
// the legacy numeric result codes the public API documented.
func legacyValidateLongURL(raw string) (string, int) {
	if raw == "" {
		return "链接不能为空", 10001
	}
	if len(raw) > 2048 {
		return "链接过长，请缩短后重试", 10002
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] <= 0x20 || raw[i] == 0x7f {
			return "链接格式不正确，请输入完整的 http(s) 地址", 10002
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil {
		return "链接格式不正确，请输入完整的 http(s) 地址", 10002
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "链接格式不正确，请输入完整的 http(s) 地址", 10002
	}
	if p := u.Port(); p != "" {
		n, perr := strconv.Atoi(p)
		if perr != nil || n < 1 || n > 65535 {
			return "链接格式不正确，请输入完整的 http(s) 地址", 10002
		}
	}
	if err := service.ValidateURL(raw); err != nil {
		switch {
		case errors.Is(err, service.ErrSSRFBlocked):
			return "该地址不允许被缩短（内网/本机/云元数据地址）", 10004
		case errors.Is(err, service.ErrDNSResolve):
			return "域名无法解析，请检查拼写是否正确", 10005
		case errors.Is(err, service.ErrURLTooLong):
			return "链接过长，请缩短后重试", 10002
		default:
			return "链接格式不正确，请输入完整的 http(s) 地址", 10002
		}
	}
	return "", 0
}

// rateLimitFailOpen consumes cost from the fixed-window bucket and treats a
// limiter outage as "allow" (main-journey limits must not take the site down).
func (h *LegacyFrontHandler) rateLimitFailOpen(c *gin.Context, key string, max, windowSeconds, cost int) bool {
	if h.limiter == nil {
		return true
	}
	ok, err := h.limiter.AllowN(c.Request.Context(), key, max, cost, time.Duration(windowSeconds)*time.Second)
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("legacy rate limiter unavailable; allowing request",
				zap.String("bucket", key), zap.Error(err))
		}
		return true
	}
	return ok
}

// rateLimitFailClosed is for security controls (account lockout, TOTP attempt
// budget, per-account sensitive actions): a limiter outage refuses the attempt
// rather than silently disabling the protection.
func (h *LegacyFrontHandler) rateLimitFailClosed(c *gin.Context, key string, max, windowSeconds, cost int) bool {
	if h.limiter == nil {
		return true
	}
	ok, err := h.limiter.AllowN(c.Request.Context(), key, max, cost, time.Duration(windowSeconds)*time.Second)
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("legacy security limiter unavailable; refusing attempt",
				zap.String("bucket", key), zap.Error(err))
		}
		return false
	}
	return ok
}

func (h *LegacyFrontHandler) rateLimitReset(c *gin.Context, key string) {
	if h.limiter == nil {
		return
	}
	_ = h.limiter.Reset(c.Request.Context(), key)
}

// legacyHTTPStatusForResult maps a legacy api.php result code to its HTTP
// status (api.php: custom-code taken/conflict -> 409, other create failures ->
// 500; validation failures pass their own status before reaching this).
func legacyHTTPStatusForResult(result int) int {
	if result == 1 {
		return http.StatusOK
	}
	if result == 10007 || result == 10013 {
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

func legacyHTMLEscape(s string) string { return html.EscapeString(s) }

// legacyNormalizeNewlines splits text on any Unicode newline sequence (PHP's
// preg_split('/\R+/')) and drops empty pieces, mirroring batch.php.
func legacySplitLines(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	re := regexp.MustCompile(`\r\n|[\r\n\v\f\x{85}\x{2028}\x{2029}]`)
	parts := re.Split(raw, -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
