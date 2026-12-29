package handler

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

func legacyBatchError(c *gin.Context, status int, msg string, result int, extra map[string]interface{}) {
	payload := map[string]interface{}{"code": 0, "msg": msg, "result": result}
	if extra != nil {
		payload["data"] = extra
	}
	legacyWriteJSON(c, status, payload)
}

// Batch handles POST /batch.php: logged-in member bulk creation with verified
// email + CSRF gates, per-line results, same-member URL reuse and the
// structured over-limit error (submitted / maximum / excess).
func (h *LegacyFrontHandler) Batch(c *gin.Context) {
	if c.Request.Method != http.MethodPost {
		c.Header("Allow", "POST")
		legacyWriteJSON(c, http.StatusMethodNotAllowed, map[string]interface{}{"code": 0, "msg": "method not allowed", "result": 10010})
		return
	}
	c.Header("Content-Type", "application/json; charset=utf-8")
	sess := loadLegacySession(c)
	member := h.currentMember(c, sess)
	if member == nil {
		legacyBatchError(c, http.StatusUnauthorized, "请先登录后再使用", 10015, nil)
		return
	}
	requireVerified := true
	if h.runtimeCfg != nil {
		requireVerified = h.runtimeCfg.Bool("member.batch_requires_verified", true)
	}
	if requireVerified && member.EmailVerified != 1 && member.PhoneVerified != 1 {
		legacyBatchError(c, http.StatusForbidden, "请先在会员中心验证邮箱或手机号后使用批量生成", 10022, nil)
		return
	}
	csrf := strings.TrimSpace(legacyPostString(c, "csrf"))
	if !legacyCSRFEqual(sess.CSRF, csrf) {
		legacyBatchError(c, http.StatusForbidden, "页面已过期，请刷新后重试", 10020, nil)
		return
	}

	raw := legacyPostString(c, "urls")
	domainRaw := strings.TrimSpace(legacyPostString(c, "domain"))
	password := legacyPostString(c, "password")
	if len(password) > 72 {
		legacyBatchError(c, http.StatusUnprocessableEntity, "访问密码过长（最多 72 字节）", 10008, nil)
		return
	}
	if len(raw) > 210000 {
		legacyBatchError(c, http.StatusRequestEntityTooLarge, "请求内容过大（上限约 200KB），请分批提交", 10011, nil)
		return
	}
	lines := legacySplitLines(raw)
	if len(lines) == 0 {
		legacyBatchError(c, http.StatusBadRequest, "请至少填写一条链接", 10001, nil)
		return
	}
	maxBatch := 100
	if h.runtimeCfg != nil {
		maxBatch = h.runtimeCfg.Int("batch.max_urls", 100)
	}
	if maxBatch < 1 {
		maxBatch = 1
	}
	if maxBatch > 1000 {
		maxBatch = 1000
	}
	if len(lines) > maxBatch {
		total := len(lines)
		excess := total - maxBatch
		legacyBatchError(c, http.StatusUnprocessableEntity,
			fmt.Sprintf("一次最多提交 %d 条，当前提交 %d 条，超出 %d 条。请删减后再提交，或拆成多次。", maxBatch, total, excess),
			10012, map[string]interface{}{"submitted": total, "maximum": maxBatch, "excess": excess})
		return
	}
	if !h.rateLimitFailOpen(c, "batch:"+c.ClientIP(), 100, 60, len(lines)) {
		c.Header("Retry-After", "60")
		legacyBatchError(c, http.StatusTooManyRequests, "请求过于频繁，请稍后再试", 10005, nil)
		return
	}

	var domainID *uint64
	if domainRaw != "" && legacyAllDigits(domainRaw) && member.ID > 0 {
		if id, err := strconv.ParseUint(domainRaw, 10, 64); err == nil && id > 0 {
			domainID = &id
		}
	}

	ip := c.ClientIP()
	results := make([]map[string]interface{}, 0, len(lines))
	for _, rawLine := range lines {
		u := strings.TrimSpace(rawLine)
		fail := func(msg string, result int) {
			results = append(results, map[string]interface{}{
				"url": u, "code": nil, "short_url": "", "msg": msg, "result": result,
			})
		}
		if msg, code := legacyValidateLongURL(u); code != 0 {
			fail(msg, code)
			continue
		}
		if vr := pkg.CheckURLViolation(u); vr.Status == pkg.ViolationBlocked {
			h.legacyLogViolation(u, vr.Reason, "batch", ip)
			fail("目标网址包含违规内容，已拦截", 10014)
			continue
		}

		scopeKey := "m:" + strconv.FormatUint(member.ID, 10)
		hash := legacyURLHash(u, scopeKey)
		var existing model.ShortUrl
		out := legacyCreateOutcome{}
		found := false
		if h.adminDB != nil {
			if err := h.adminDB.Where("url_hash = ? AND status = 1", hash).Limit(1).First(&existing).Error; err == nil {
				found = true
				out = legacyCreateOutcome{
					Code: existing.UID, ShortURL: h.legacyPublicShortURL(existing.UID, domainID, member.ID),
					Msg: "existence", Result: 1, State: "existing",
				}
			}
		}
		if !found {
			out = h.createLegacyShortURL(c, u, "", 0, domainID, member.ID, password, nil, nil, ip, "")
			if out.Result == 1 && out.State == "created" {
				h.dispatchEvent("link.created", map[string]interface{}{
					"id": out.Code, "uid": out.Code, "long_url": u, "short_url": out.ShortURL,
				})
			}
		}
		var codeVal interface{}
		if out.Result == 1 {
			codeVal = out.Code
		} else {
			codeVal = nil
		}
		results = append(results, map[string]interface{}{
			"url": u, "code": codeVal, "short_url": out.ShortURL, "msg": out.Msg, "result": out.Result,
		})
	}
	legacyWriteJSON(c, http.StatusOK, results)
}
