package handler

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

// legacyCreateOutcome is the result of creating/reusing a short link through
// the legacy front. Result is 1 on success or one of the documented 100xx
// error codes; State is created / existence / renewed.
type legacyCreateOutcome struct {
	Code     string
	ShortURL string
	Msg      string
	Result   int
	State    string
}

const legacyCustomCodeFormatMsg = "自定义短码格式错误（需为 1-3 段、每段 3-16 位小写字母、数字、连字符或下划线，且以字母或数字开头；不能使用系统保留路径）"

func legacyValidExpireDays(days int) bool {
	switch days {
	case 0, 1, 7, 30, 365:
		return true
	}
	return false
}

// legacyLogViolation records a blocked URL into the review queue (best-effort).
func (h *LegacyFrontHandler) legacyLogViolation(rawURL, reason, source, ip string) {
	pdb := h.pdb()
	if pdb == nil {
		return
	}
	if len(ip) > 45 {
		ip = ip[:45]
	}
	if len(reason) > 64 {
		reason = reason[:64]
	}
	if source != "api" && source != "batch" {
		source = "api"
	}
	_ = pdb.Exec("INSERT INTO violation_reviews (url, reason, ip, source) VALUES (?,?,?,?)",
		rawURL, reason, ip, source).Error
}

// createLegacyShortURL is the Go port of the PHP create_short_url() +
// sync_short_url_to_admin() pair: scoped url_hash dedup, renewal semantics,
// per-attempt random salted codes, bcrypt password storage, claim-token hash,
// short_urls insert and wjoy_log mirror.
func (h *LegacyFrontHandler) createLegacyShortURL(
	c *gin.Context,
	longURL, custom string, expireDays int, domainID *uint64, memberID uint64,
	password string, startAt *time.Time, maxVisits *uint32, ip, claimTokenHash string,
) legacyCreateOutcome {
	custom = strings.TrimSpace(custom)
	if custom != "" && !pkg.IsValidCustomCode(custom) {
		return legacyCreateOutcome{Msg: legacyCustomCodeFormatMsg, Result: 10006}
	}
	if !legacyValidExpireDays(expireDays) {
		return legacyCreateOutcome{Msg: "有效期仅支持 0、1、7、30 或 365 天", Result: 10008}
	}
	password = strings.TrimSpace(password)
	if len(password) > 72 {
		return legacyCreateOutcome{Msg: "访问密码过长（最多 72 字节）", Result: 10008}
	}
	if h.adminDB == nil {
		return legacyCreateOutcome{Msg: "failure", Result: 10003}
	}

	scopeKey := "w:0"
	if memberID > 0 {
		scopeKey = "m:" + strconv.FormatUint(memberID, 10)
	}
	hash := legacyURLHash(longURL, scopeKey)
	now := time.Now()

	reuse := func(existing *model.ShortUrl) legacyCreateOutcome {
		if custom != "" && custom != existing.UID {
			return legacyCreateOutcome{Msg: "该网址已有短链，不能改用其他自定义短码", Result: 10013}
		}
		wasExpired := existing.ExpireAt != nil && !existing.ExpireAt.After(now)
		if wasExpired && expireDays > 0 {
			exp := now.Add(time.Duration(expireDays) * 24 * time.Hour)
			res := h.adminDB.Model(&model.ShortUrl{}).Where("id = ?", existing.ID).Update("expire_at", exp)
			if res.Error != nil {
				return legacyCreateOutcome{Msg: "failure", Result: 10003}
			}
			if h.wjoyLogRepo != nil {
				_ = h.wjoyLogRepo.UpdateExpiry(existing.UID, &exp)
			}
			h.legacyInvalidateCache(c, existing.UID)
			return legacyCreateOutcome{
				Code: existing.UID, ShortURL: h.legacyPublicShortURL(existing.UID, domainID, memberID),
				Msg: "renewed", Result: 1, State: "renewed",
			}
		}
		return legacyCreateOutcome{
			Code: existing.UID, ShortURL: h.legacyPublicShortURL(existing.UID, domainID, memberID),
			Msg: "existence", Result: 1, State: "existence",
		}
	}

	var existing model.ShortUrl
	if err := h.adminDB.Where("url_hash = ?", hash).Limit(1).First(&existing).Error; err == nil {
		return reuse(&existing)
	}

	passwordHash := ""
	if password != "" {
		hashBytes, err := pkg.HashPassword(password)
		if err != nil {
			return legacyCreateOutcome{Msg: "failure", Result: 10003}
		}
		passwordHash = hashBytes
	}
	var expireAt *time.Time
	if expireDays > 0 {
		exp := now.Add(time.Duration(expireDays) * 24 * time.Hour)
		expireAt = &exp
	}
	var memberPtr *uint64
	if memberID > 0 {
		id := memberID
		memberPtr = &id
	}
	if len(ip) > 45 {
		ip = ip[:45]
	}

	attempts := 12
	if custom != "" {
		attempts = 1
	}
	for attempt := 0; attempt < attempts; attempt++ {
		uid := custom
		if uid == "" {
			salt := "|" + strconv.Itoa(attempt) + "|" + legacyRandomHex(8)
			uid = pkg.ShortURL(longURL + salt)
		}
		record := model.ShortUrl{
			WorkspaceID:    1,
			UID:            uid,
			LongURL:        longURL,
			URLHash:        hash,
			DomainID:       domainID,
			Clicks:         0,
			Status:         1,
			ExpireAt:       expireAt,
			StartAt:        startAt,
			MaxVisits:      maxVisits,
			PasswordHash:   passwordHash,
			MemberID:       memberPtr,
			Source:         "web",
			IP:             ip,
			ClaimTokenHash: claimTokenHash,
			HealthStatus:   "unknown",
		}
		err := h.adminDB.Create(&record).Error
		if err == nil {
			if h.wjoyLogRepo != nil {
				_ = h.wjoyLogRepo.Create(record.UID, record.LongURL, record.URLHash, record.ExpireAt, record.PasswordHash)
			}
			h.legacyInvalidateCache(c, record.UID)
			return legacyCreateOutcome{
				Code: record.UID, ShortURL: h.legacyPublicShortURL(record.UID, domainID, memberID),
				Msg: "success", Result: 1, State: "created",
			}
		}
		if !legacyIsDuplicateError(err) {
			return legacyCreateOutcome{Msg: "failure", Result: 10003}
		}
		// Duplicate key: either this URL already got a row (race / expired
		// reuse) or the custom code itself is taken by another URL.
		var raced model.ShortUrl
		if ferr := h.adminDB.Where("url_hash = ?", hash).Limit(1).First(&raced).Error; ferr == nil {
			return reuse(&raced)
		}
		if custom != "" {
			return legacyCreateOutcome{Msg: "自定义短码已被占用", Result: 10007}
		}
	}
	return legacyCreateOutcome{Msg: "短码生成冲突，请重试", Result: 10009}
}

// legacyURLHash is MD5(longURL + 0x1F + scope) — byte-identical to PHP
// url_scope_hash() and the Go service.urlHash().
func legacyURLHash(longURL, scopeKey string) string {
	sum := md5.Sum([]byte(longURL + "\x1f" + scopeKey))
	return hex.EncodeToString(sum[:])
}

func (h *LegacyFrontHandler) legacyInvalidateCache(c *gin.Context, uid string) {
	if h.rdb == nil || uid == "" {
		return
	}
	ctx := c.Request.Context()
	_ = h.rdb.Del(ctx, "shorturl:"+uid).Err()
}

func legacySHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// legacyAPIResult renders the api.php envelope. format=txt prints only the
// short URL (success) or the error message (failure); JSON uses
// code=uid|0, msg, result and optional short_url/state/claim_token.
func legacyAPIResult(c *gin.Context, format string, ok bool, code, msg string, result, status int, shortURL, state, claimToken string) {
	if format == "txt" {
		body := msg
		if ok {
			if shortURL != "" {
				body = shortURL
			} else {
				body = code
			}
		}
		c.Header("Content-Type", "text/plain; charset=utf-8")
		c.Status(status)
		_, _ = c.Writer.WriteString(body)
		return
	}
	var codeVal interface{} = 0
	if ok {
		codeVal = code
	}
	payload := map[string]interface{}{"code": codeVal, "msg": msg, "result": result}
	if shortURL != "" {
		payload["short_url"] = shortURL
	}
	if state != "" {
		payload["state"] = state
	}
	if claimToken != "" {
		payload["claim_token"] = claimToken
	}
	legacyWriteJSON(c, status, payload)
}

// legacyParseStartAt accepts the date formats PHP's strtotime handled in
// practice for api.php: RFC3339 (with zone) or site-local "YYYY-MM-DD HH:MM:SS"
// / ISO variants.
func legacyParseStartAt(raw string) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	layouts := []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func legacyAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// API handles POST /api.php: the legacy single-link creation endpoint (form
// encoded, JSON or txt output) used by the public homepage and existing API
// clients. Anonymous calls get a one-time claim_token on first creation;
// logged-in member sessions must supply the session CSRF token.
func (h *LegacyFrontHandler) API(c *gin.Context) {
	format := legacyPostString(c, "format")
	if c.Request.Method != http.MethodPost {
		c.Header("Allow", "POST")
		legacyWriteJSON(c, http.StatusMethodNotAllowed, map[string]interface{}{"code": 0, "msg": "method not allowed", "result": 10010})
		return
	}
	sess := loadLegacySession(c)
	sessionMember := h.currentMember(c, sess)
	memberID := uint64(0)
	if sessionMember != nil {
		memberID = sessionMember.ID
	}
	if format != "txt" {
		c.Header("Content-Type", "application/json; charset=utf-8")
	}

	if memberID > 0 {
		csrf := strings.TrimSpace(legacyPostString(c, "csrf"))
		if !legacyCSRFEqual(sess.CSRF, csrf) {
			legacyAPIResult(c, format, false, "", "页面已过期，请刷新后重试", 10020, http.StatusForbidden, "", "", "")
			return
		}
	}

	anonMax := 20
	anonWindow := 60
	if h.runtimeCfg != nil {
		anonMax = h.runtimeCfg.Int("shorturl.anon_rate_max", 20)
		anonWindow = h.runtimeCfg.Int("shorturl.anon_rate_window", 60)
	}
	if !h.rateLimitFailOpen(c, "api:"+c.ClientIP(), anonMax, anonWindow, 1) {
		c.Header("Retry-After", "60")
		legacyAPIResult(c, format, false, "", "请求过于频繁，请稍后再试", 10005, http.StatusTooManyRequests, "", "", "")
		return
	}

	longURL := strings.TrimSpace(legacyPostString(c, "url"))
	custom := strings.TrimSpace(legacyPostString(c, "custom"))
	password := legacyPostString(c, "password")
	domainRaw := strings.TrimSpace(legacyPostString(c, "domain"))

	if custom != "" && h.runtimeCfg != nil && !h.runtimeCfg.AllowCustomCode() {
		legacyAPIResult(c, format, false, "", "站点已关闭自定义短码，请使用系统生成的短码", 10006, http.StatusUnprocessableEntity, "", "", "")
		return
	}
	if memberID == 0 && h.runtimeCfg != nil && h.runtimeCfg.RequireRegistration() {
		legacyAPIResult(c, format, false, "", "当前站点已开启「仅注册使用」，请先注册或登录后再生成短链", 10015, http.StatusUnauthorized, "", "", "")
		return
	}

	if msg, code := legacyValidateLongURL(longURL); code != 0 {
		legacyAPIResult(c, format, false, "", msg, code, http.StatusBadRequest, "", "", "")
		return
	}
	if vr := pkg.CheckURLViolation(longURL); vr.Status == pkg.ViolationBlocked {
		h.legacyLogViolation(longURL, vr.Reason, "api", c.ClientIP())
		legacyAPIResult(c, format, false, "", "目标网址包含违规内容，已拦截", 10014, http.StatusUnprocessableEntity, "", "", "")
		return
	}
	if custom != "" && !pkg.IsValidCustomCode(custom) {
		legacyAPIResult(c, format, false, "", legacyCustomCodeFormatMsg, 10006, http.StatusUnprocessableEntity, "", "", "")
		return
	}

	expireDays := 0
	if h.runtimeCfg != nil {
		expireDays = h.runtimeCfg.Int("shorturl.default_expire_days", 0)
	}
	if raw := legacyPostString(c, "expire"); raw != "" {
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil || !legacyValidExpireDays(n) {
			legacyAPIResult(c, format, false, "", "有效期仅支持 0、1、7、30 或 365 天", 10008, http.StatusUnprocessableEntity, "", "", "")
			return
		}
		expireDays = n
	}

	var maxVisits *uint32
	if raw := strings.TrimSpace(legacyPostString(c, "max_visits")); raw != "" {
		if !legacyAllDigits(raw) {
			legacyAPIResult(c, format, false, "", "最大访问次数需为 1-1000000 的整数", 10008, http.StatusUnprocessableEntity, "", "", "")
			return
		}
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || n < 1 || n > 1000000 {
			legacyAPIResult(c, format, false, "", "最大访问次数需为 1-1000000 的整数", 10008, http.StatusUnprocessableEntity, "", "", "")
			return
		}
		v := uint32(n)
		maxVisits = &v
	}

	var startAt *time.Time
	if raw := strings.TrimSpace(legacyPostString(c, "start_at")); raw != "" {
		parsed, ok := legacyParseStartAt(raw)
		if !ok {
			legacyAPIResult(c, format, false, "", "生效时间格式不正确（如 2026-12-20 09:00:00）", 10008, http.StatusUnprocessableEntity, "", "", "")
			return
		}
		if expireDays > 0 && !parsed.Before(time.Now().Add(time.Duration(expireDays)*24*time.Hour)) {
			legacyAPIResult(c, format, false, "", "生效时间必须早于过期时间", 10008, http.StatusUnprocessableEntity, "", "", "")
			return
		}
		startAt = &parsed
	}

	var domainID *uint64
	if domainRaw != "" && legacyAllDigits(domainRaw) && memberID > 0 {
		if id, err := strconv.ParseUint(domainRaw, 10, 64); err == nil && id > 0 {
			domainID = &id
		}
	}

	claimToken := ""
	claimHash := ""
	if memberID == 0 {
		claimToken = legacyRandomHex(24)
		claimHash = legacySHA256Hex(claimToken)
	}

	out := h.createLegacyShortURL(c, longURL, custom, expireDays, domainID, memberID, password, startAt, maxVisits, c.ClientIP(), claimHash)
	if out.Result == 1 && out.State == "created" {
		h.dispatchEvent("link.created", map[string]interface{}{
			"id":        out.Code,
			"uid":       out.Code,
			"long_url":  longURL,
			"short_url": out.ShortURL,
		})
	}
	status := legacyHTTPStatusForResult(out.Result)
	if out.Result == 1 {
		returnedToken := ""
		if memberID == 0 && out.State == "created" {
			returnedToken = claimToken
		}
		legacyAPIResult(c, format, true, out.Code, out.Msg, 1, status, out.ShortURL, out.State, returnedToken)
		return
	}
	legacyAPIResult(c, format, false, "", out.Msg, out.Result, status, "", "", "")
}
