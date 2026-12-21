package handler

import (
	"crypto/rand"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"dwz-admin/internal/model"

	"github.com/gin-gonic/gin"
)

const legacyCodeSegment = `[a-z0-9][a-z0-9_-]{2,15}`

var (
	legacyFullCodeRE = regexp.MustCompile(`^` + legacyCodeSegment + `(?:/` + legacyCodeSegment + `){0,2}$`)
	legacyQueryUIDRE = regexp.MustCompile(`^` + legacyCodeSegment + `(?:/` + legacyCodeSegment + `){0,2}$`)
	legacyPathRRE    = regexp.MustCompile(`/r/((?:` + legacyCodeSegment + `)(?:/` + legacyCodeSegment + `){0,2})/?$`)
	legacyPathRE     = regexp.MustCompile(`/((?:` + legacyCodeSegment + `)(?:/` + legacyCodeSegment + `){0,2})/?$`)
	legacyTicketRE   = regexp.MustCompile(`^[A-Z2-7]+$`)
)

var legacyReportAllowedReasons = map[string]bool{
	"赌博博彩": true, "色情低俗": true, "暴恐内容": true, "诈骗钓鱼": true,
	"木马病毒": true, "盗版侵权": true, "其他违法": true,
}

// legacyReportExtractUID mirrors report.php report_extract_uid(): accepts a
// bare short code, /<code>, /r/<code>, /do.php?uid=<code>, or a full short URL.
func legacyReportExtractUID(target string) string {
	target = strings.TrimSpace(target)
	if legacyFullCodeRE.MatchString(target) {
		return target
	}
	parts, err := url.Parse(target)
	if err != nil {
		return ""
	}
	path := parts.Path
	if parts.RawQuery != "" {
		if q, qerr := url.ParseQuery(parts.RawQuery); qerr == nil {
			if uid := q.Get("uid"); uid != "" && legacyQueryUIDRE.MatchString(uid) {
				return uid
			}
		}
	}
	if m := legacyPathRRE.FindStringSubmatch(path); len(m) == 2 {
		return m[1]
	}
	if m := legacyPathRE.FindStringSubmatch(path); len(m) == 2 {
		return m[1]
	}
	return ""
}

// legacyReportNormalizeTicket uppercases, strips separators and validates the
// base32 alphabet. Invalid input returns "" (callers treat it as "not found"
// so the endpoint cannot be used as a ticket-enumeration oracle).
func legacyReportNormalizeTicket(raw string) string {
	t := strings.ToUpper(strings.TrimSpace(raw))
	t = strings.NewReplacer("-", "", " ", "").Replace(t)
	if t == "" || len(t) > 32 || !legacyTicketRE.MatchString(t) {
		return ""
	}
	return t
}

func legacyReportGenerateTicket() string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		now := time.Now().UnixNano()
		for i := range buf {
			buf[i] = byte(now >> uint(i%8*8))
		}
	}
	out := make([]byte, 16)
	for i, b := range buf {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out)
}

func legacyReportFeedbackLabel(result string) string {
	switch result {
	case "removed":
		return "已确认违规并处理"
	case "dismissed":
		return "未发现违规"
	case "need_info":
		return "需要补充信息"
	}
	return "处理中"
}

func legacyReportPublicStatus(row *model.ViolationReview) map[string]interface{} {
	result := row.FeedbackResult
	reviewed := row.Reviewed == 1
	var feedbackAt interface{}
	if row.FeedbackAt != nil {
		feedbackAt = legacyFormatTime(*row.FeedbackAt)
	}
	return map[string]interface{}{
		"ticket":       row.Ticket,
		"uid":          row.UID,
		"reviewed":     reviewed,
		"result":       result,
		"result_label": legacyReportFeedbackLabel(result),
		"note":         row.FeedbackNote,
		"feedback_at":  feedbackAt,
		"submitted_at": legacyFormatTime(row.CreatedAt),
	}
}

func legacyReportHTMLPage(ok bool, msg string, data map[string]interface{}, titleOverride string) string {
	title := titleOverride
	if title == "" {
		if ok {
			title = "举报已提交"
		} else {
			title = "提交未完成"
		}
	}
	icon := "⚠️"
	titleClass := "bad"
	if ok {
		icon = "✅"
		titleClass = "ok"
	}
	safeTitle := legacyHTMLEscape(title)
	safeMsg := legacyHTMLEscape(msg)
	ticketBlock := ""
	if ticket, _ := data["ticket"].(string); ticket != "" {
		ticketBlock = `<p class="ticket">查询编号：<b>` + legacyHTMLEscape(ticket) + `</b><br><span class="ticket-hint">请妥善保存，可凭它在举报页面查询处理进度与结果。</span></p>`
	}
	if status, ok := data["status"].(map[string]interface{}); ok {
		str := func(v interface{}) string {
			if s, ok := v.(string); ok {
				return s
			}
			return ""
		}
		stateLabel := "处理中"
		if reviewed, _ := status["reviewed"].(bool); reviewed {
			stateLabel = "已处理"
		}
		rows := [][2]string{
			{"被举报短码", str(status["uid"])},
			{"提交时间", str(status["submitted_at"])},
			{"处理状态", stateLabel},
			{"处理结果", str(status["result_label"])},
			{"处理说明", str(status["note"])},
			{"处理时间", str(status["feedback_at"])},
			{"查询编号", str(status["ticket"])},
		}
		var lines strings.Builder
		for _, row := range rows {
			if row[1] == "" {
				continue
			}
			lines.WriteString(`<li><span>` + legacyHTMLEscape(row[0]) + `</span><b>` + legacyHTMLEscape(row[1]) + `</b></li>`)
		}
		ticketBlock += `<ul class="lookup-list">` + lines.String() + `</ul>`
	}
	return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">` +
		`<meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<title>` + safeTitle + ` - 短网址</title>` +
		`<meta name="robots" content="noindex,nofollow">` +
		`<meta name="referrer" content="no-referrer">` +
		`<style>` + brandPageCSS + `</style></head>` +
		`<body class="brand-page"><div class="card">` +
		`<p class="ic">` + icon + `</p><h1 class="` + titleClass + `">` + safeTitle + `</h1>` +
		`<p>` + safeMsg + `</p>` + ticketBlock +
		`<div class="acts"><a class="primary" href="./">返回首页</a>` +
		`<a class="ghost" href="./report.html">继续举报 / 查看说明</a></div>` +
		`</div></body></html>`
}

func (h *LegacyFrontHandler) reportRespond(c *gin.Context, wantJSON bool, status, result int, msg string, data map[string]interface{}, title string) {
	ok := result == 1
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("X-Robots-Tag", "noindex, nofollow")
	if wantJSON {
		payload := map[string]interface{}{"code": 0, "msg": msg, "result": result}
		if ok {
			payload["code"] = 1
			if len(data) > 0 {
				payload["data"] = data
			}
		}
		legacyWriteJSON(c, status, payload)
		return
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Status(status)
	_, _ = c.Writer.WriteString(legacyReportHTMLPage(ok, msg, data, title))
}

// Report handles GET/POST /report.php: public abuse reporting with honeypot,
// same-origin check, per-IP rate limit, 24h dedup, 16-char query ticket, and
// the reporter-facing status lookup (JSON or branded HTML).
func (h *LegacyFrontHandler) Report(c *gin.Context) {
	method := strings.ToUpper(c.Request.Method)
	accept := c.GetHeader("Accept")
	wantJSON := c.Query("format") == "json" || legacyPostString(c, "format") == "json" ||
		strings.Contains(strings.ToLower(accept), "application/json")

	ticketRaw := c.Query("ticket")
	if ticketRaw == "" {
		ticketRaw = legacyPostString(c, "ticket")
	}
	isLookup := ticketRaw != "" || c.Query("action") == "lookup"

	if method == http.MethodGet || method == http.MethodHead {
		if isLookup {
			if !h.rateLimitFailOpen(c, "report-lookup:"+c.ClientIP(), 30, 600, 1) {
				c.Header("Retry-After", "600")
				h.reportRespond(c, wantJSON, http.StatusTooManyRequests, 10005, "查询过于频繁，请稍后再试", map[string]interface{}{}, "查询过于频繁")
				return
			}
			ticket := legacyReportNormalizeTicket(ticketRaw)
			var row model.ViolationReview
			found := false
			if ticket != "" && h.pdb() != nil {
				if err := h.pdb().Where("ticket = ?", ticket).Limit(1).First(&row).Error; err == nil {
					found = true
				}
			}
			if !found {
				h.reportRespond(c, wantJSON, http.StatusNotFound, 10027, "未找到对应的举报记录，请核对查询编号", map[string]interface{}{}, "未查到举报记录")
				return
			}
			status := legacyReportPublicStatus(&row)
			h.reportRespond(c, wantJSON, http.StatusOK, 1, "查询成功", map[string]interface{}{"status": status}, "举报处理结果")
			return
		}
		c.Redirect(http.StatusFound, "/report.html")
		return
	}
	if method != http.MethodPost {
		c.Header("Allow", "POST")
		h.reportRespond(c, wantJSON, http.StatusMethodNotAllowed, 10010, "method not allowed", nil, "")
		return
	}

	origin := strings.TrimSpace(c.GetHeader("Origin"))
	if origin != "" {
		originHost := ""
		if ou, err := url.Parse(origin); err == nil {
			originHost = strings.ToLower(ou.Hostname())
		}
		baseHost := ""
		base := h.publicBaseURL()
		if bu, err := url.Parse(base); err == nil {
			baseHost = strings.ToLower(bu.Hostname())
		}
		if originHost == "" || (baseHost != "" && originHost != baseHost) {
			h.reportRespond(c, wantJSON, http.StatusForbidden, 10020, "请求来源校验失败，请从本站举报页面提交", nil, "")
			return
		}
	}

	if !h.rateLimitFailOpen(c, "report:"+c.ClientIP(), 10, 3600, 1) {
		c.Header("Retry-After", "3600")
		h.reportRespond(c, wantJSON, http.StatusTooManyRequests, 10005, "提交过于频繁，请稍后再试", nil, "")
		return
	}

	if strings.TrimSpace(legacyPostString(c, "website")) != "" {
		h.reportRespond(c, wantJSON, http.StatusOK, 1, "举报已提交，感谢反馈", map[string]interface{}{"duplicate": false}, "")
		return
	}

	target := strings.TrimSpace(legacyPostString(c, "target"))
	reason := strings.TrimSpace(legacyPostString(c, "reason"))
	detail := strings.TrimSpace(legacyPostString(c, "detail"))
	contact := strings.TrimSpace(legacyPostString(c, "contact"))

	if target == "" {
		h.reportRespond(c, wantJSON, http.StatusBadRequest, 10001, "请填写被举报的短链地址或短码", nil, "")
		return
	}
	if len(target) > 512 {
		h.reportRespond(c, wantJSON, http.StatusBadRequest, 10002, "短链地址过长，请填写完整的短链或短码", nil, "")
		return
	}
	if !legacyReportAllowedReasons[reason] {
		h.reportRespond(c, wantJSON, http.StatusBadRequest, 10003, "请选择有效的违规类型", nil, "")
		return
	}
	if utf8.RuneCountInString(detail) > 500 {
		h.reportRespond(c, wantJSON, http.StatusBadRequest, 10004, "补充说明过长（最多 500 字）", nil, "")
		return
	}
	if utf8.RuneCountInString(contact) > 128 {
		h.reportRespond(c, wantJSON, http.StatusBadRequest, 10004, "联系方式过长（最多 128 字）", nil, "")
		return
	}
	uid := legacyReportExtractUID(target)
	if uid == "" {
		h.reportRespond(c, wantJSON, http.StatusBadRequest, 10002,
			"请填写有效的短链地址或短码（1-3 段，每段 3-16 位小写字母、数字、连字符或下划线）", nil, "")
		return
	}

	linkURL := ""
	if pdb := h.pdb(); pdb != nil {
		var row struct{ LongURL string }
		if err := pdb.Raw("SELECT longurl AS long_url FROM wjoy_log WHERE uid = ? LIMIT 1", uid).Scan(&row).Error; err == nil {
			linkURL = row.LongURL
		}
	}
	if linkURL == "" && h.adminDB != nil {
		var row struct{ LongURL string }
		if err := h.adminDB.Raw("SELECT long_url FROM short_urls WHERE uid = ? LIMIT 1", uid).Scan(&row).Error; err == nil {
			linkURL = row.LongURL
		}
	}
	if linkURL == "" {
		h.reportRespond(c, wantJSON, http.StatusNotFound, 10026, "未找到该短链，请确认短链地址或短码是否正确", map[string]interface{}{"uid": uid}, "")
		return
	}

	ip := c.ClientIP()
	if len(ip) > 45 {
		ip = ip[:45]
	}

	// Same IP + same uid pending report within 24h: return the existing row
	// (and its ticket, in case the reporter lost the first response).
	dedupCutoff := time.Now().Add(-24 * time.Hour)
	var dup struct{ ID uint64 }
	hasDup := false
	if pdb := h.pdb(); pdb != nil {
		if err := pdb.Raw("SELECT id FROM violation_reviews WHERE source = 'report' AND uid = ? AND ip = ? AND reviewed = 0 AND created_at >= ? LIMIT 1",
			uid, ip, dedupCutoff).Scan(&dup).Error; err == nil && dup.ID > 0 {
			hasDup = true
		}
	}
	if hasDup {
		dupTicket := ""
		if pdb := h.pdb(); pdb != nil {
			var trow struct{ Ticket string }
			_ = pdb.Raw("SELECT ticket FROM violation_reviews WHERE id = ? LIMIT 1", dup.ID).Scan(&trow).Error
			dupTicket = trow.Ticket
		}
		h.reportRespond(c, wantJSON, http.StatusOK, 1, "您已提交过该短链的举报，我们正在处理", map[string]interface{}{
			"duplicate": true, "id": dup.ID, "uid": uid, "ticket": dupTicket,
		}, "")
		return
	}

	ticket := legacyReportGenerateTicket()
	var newID int64
	pdb := h.pdb()
	if pdb == nil {
		h.reportRespond(c, wantJSON, http.StatusInternalServerError, 10010, "提交失败，请稍后重试", nil, "")
		return
	}
	sqlDB, err := pdb.DB()
	if err != nil {
		h.reportRespond(c, wantJSON, http.StatusInternalServerError, 10010, "提交失败，请稍后重试", nil, "")
		return
	}
	res, err := sqlDB.Exec(
		"INSERT INTO violation_reviews (url, uid, reason, detail, contact, ip, source, ticket, created_at) VALUES (?,?,?,?,?,?,?,?,?)",
		linkURL, uid, reason, detail, contact, ip, "report", ticket, time.Now())
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("report insert failed")
		}
		h.reportRespond(c, wantJSON, http.StatusInternalServerError, 10010, "提交失败，请稍后重试", nil, "")
		return
	}
	newID, _ = res.LastInsertId()
	h.dispatchEvent("violation.reported", map[string]interface{}{
		"id": newID, "uid": uid, "reason": reason, "ticket": ticket,
	})
	h.reportRespond(c, wantJSON, http.StatusOK, 1, "举报已提交，我们将在 48 小时内复核", map[string]interface{}{
		"duplicate": false, "id": newID, "uid": uid, "ticket": ticket,
	}, "")
}
