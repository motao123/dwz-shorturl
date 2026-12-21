package handler

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Conversion attribution / conversion goals (v1.21).
//
// Flow:
//  1. A short link with conv_track=true appends ?dwz_cid=<24-hex> to its
//     redirect target and stores the same id in click_logs.click_id.
//  2. The destination page includes <script src="https://short-host/conv.js">,
//     which exposes window.dwzTrack(event, { value, currency, url, metadata }).
//  3. The script POSTs the event + click id to /public/api/v1/conversions.
//     The server resolves the click (must be a recorded human click) back to
//     its short link + workspace and stores the conversion.
//  4. Admins inspect events and per-event / per-link summaries in the console.

const (
	convMaxBodyBytes = 8 << 10
	convMaxValue     = 1e9
	convScript       = `(function () {
  var s = document.currentScript;
  var base = '';
  try { base = new URL(s && s.src ? s.src : location.href).pathname.replace(/\/conv\.js(?:\?.*)?$/, ''); } catch (e) { base = ''; }
  function clickId() {
    var m = String(location.search || '').match(/[?&]dwz_cid=([A-Fa-f0-9]{16,32})/);
    return m ? m[1] : '';
  }
  function track(event, opts) {
    opts = opts || {};
    var cid = clickId();
    var payload = {
      click_id: cid,
      event: String(event || ''),
      value: typeof opts.value === 'number' ? opts.value : Number(opts.value || 0),
      currency: opts.currency || '',
      url: opts.url || String(location.href),
      referrer: opts.referrer || String(document.referrer || ''),
      metadata: opts.metadata || null
    };
    var body = JSON.stringify(payload);
    var endpoint = base + '/public/api/v1/conversions';
    if (navigator.sendBeacon) {
      try {
        var blob = new Blob([body], { type: 'application/json' });
        if (navigator.sendBeacon(endpoint, blob)) return true;
      } catch (e) { /* fall through to fetch */ }
    }
    try {
      fetch(endpoint, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: body, keepalive: true, mode: 'cors' }).catch(function () {});
    } catch (e) { /* best effort */ }
    return true;
  }
  window.dwzTrack = track;
})();`
)

var (
	convClickIDRe  = regexp.MustCompile(`^[a-f0-9]{16,32}$`)
	convEventRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_.:-]{0,63}$`)
	convCurrencyRe = regexp.MustCompile(`^[A-Z]{3}$`)
)

type ConversionHandler struct {
	db     *gorm.DB
	policy AnalyticsPolicy
}

func NewConversionHandler(db *gorm.DB) *ConversionHandler {
	return &ConversionHandler{db: db, policy: defaultAnalyticsPolicy{}}
}

func (h *ConversionHandler) WithAnalyticsPolicy(p AnalyticsPolicy) *ConversionHandler {
	if p != nil {
		h.policy = p
	}
	return h
}

// Script serves the drop-in destination-page snippet (GET /conv.js).
func (h *ConversionHandler) Script(c *gin.Context) {
	c.Header("Cache-Control", "public, max-age=300")
	c.Header("Content-Type", "application/javascript; charset=utf-8")
	c.String(http.StatusOK, convScript)
}

func setConvCORS(c *gin.Context) {
	c.Header("Access-Control-Allow-Origin", "*")
	c.Header("Access-Control-Allow-Methods", "POST, OPTIONS")
	c.Header("Access-Control-Allow-Headers", "Content-Type")
	c.Header("Access-Control-Max-Age", "86400")
}

// TrackPreflight answers CORS preflight for cross-origin conversion posts.
func (h *ConversionHandler) TrackPreflight(c *gin.Context) {
	setConvCORS(c)
	c.Status(http.StatusNoContent)
}

type conversionTrackRequest struct {
	ClickID  string          `json:"click_id"`
	Event    string          `json:"event"`
	Value    float64         `json:"value"`
	Currency string          `json:"currency"`
	URL      string          `json:"url"`
	Referrer string          `json:"referrer"`
	Metadata json.RawMessage `json:"metadata"`
}

// Track records a conversion event reported from a landing page.
func (h *ConversionHandler) Track(c *gin.Context) {
	setConvCORS(c)
	if h.db == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "conversion tracking unavailable")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, convMaxBodyBytes)
	var req conversionTrackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid conversion payload")
		return
	}
	clickID := strings.ToLower(strings.TrimSpace(req.ClickID))
	if !convClickIDRe.MatchString(clickID) {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid click_id")
		return
	}
	event := strings.ToLower(strings.TrimSpace(req.Event))
	if !convEventRe.MatchString(event) {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid event name")
		return
	}
	if math.IsNaN(req.Value) || math.IsInf(req.Value, 0) || req.Value < 0 || req.Value > convMaxValue {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid value")
		return
	}
	currency := strings.ToUpper(strings.TrimSpace(req.Currency))
	if currency != "" && !convCurrencyRe.MatchString(currency) {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid currency")
		return
	}
	pageURL := strings.TrimSpace(req.URL)
	if len([]rune(pageURL)) > 1024 {
		pageURL = string([]rune(pageURL)[:1024])
	}
	referrer := strings.TrimSpace(req.Referrer)
	if len([]rune(referrer)) > 512 {
		referrer = string([]rune(referrer)[:512])
	}
	metadata := ""
	if raw := strings.TrimSpace(string(req.Metadata)); raw != "" && raw != "null" {
		var generic interface{}
		if err := json.Unmarshal([]byte(raw), &generic); err != nil {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "metadata must be valid JSON")
			return
		}
		if len(raw) > 1024 {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "metadata too large")
			return
		}
		metadata = raw
	}

	// Resolve the click back to a human click_logs row + owning short link.
	// Bot rows and deleted links are never creditable.
	var clickRow struct {
		ShortURLID  uint64
		UID         string
		WorkspaceID uint64
	}
	err := h.db.Table("click_logs AS cl").
		Joins("JOIN short_urls AS su ON su.id = cl.short_url_id AND su.deleted_at IS NULL").
		Where("cl.click_id = ? AND cl.is_bot = 0", clickID).
		Order("cl.id DESC").Limit(1).
		Select("cl.short_url_id AS short_url_id, su.uid AS uid, su.workspace_id AS workspace_id").
		Scan(&clickRow).Error
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to resolve click")
		return
	}
	if clickRow.ShortURLID == 0 {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "click_id not found")
		return
	}

	conv := model.Conversion{
		WorkspaceID: clickRow.WorkspaceID,
		ShortURLID:  clickRow.ShortURLID,
		UID:         clickRow.UID,
		ClickID:     clickID,
		EventName:   event,
		Value:       req.Value,
		Currency:    currency,
		URL:         pageURL,
		Referrer:    referrer,
		Metadata:    metadata,
		IP:          h.storedIP(c.ClientIP()),
		UserAgent:   truncateStr(c.Request.UserAgent(), 512),
	}
	if err := h.db.Create(&conv).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to store conversion")
		return
	}
	pkg.Success(c, gin.H{"id": conv.ID})
}

func truncateStr(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// storedIP applies the same analytics.ip_storage_mode privacy policy as the
// click pipeline.
func (h *ConversionHandler) storedIP(ip string) string {
	mode := pkg.IPStorageTruncate
	if h.policy != nil {
		mode = h.policy.IPStorageMode()
	}
	if mode != pkg.IPStorageHash {
		return pkg.MaskIP(ip, mode, "")
	}
	hashKey := ""
	if cfg := config.Get(); cfg != nil {
		hashKey = cfg.JWT.MemberSecret
		if hashKey == "" {
			hashKey = cfg.JWT.Secret
		}
	}
	return pkg.MaskIP(ip, mode, hashKey)
}

type conversionDateRange struct {
	from *time.Time
	to   *time.Time
}

func parseConversionDateRange(c *gin.Context) (conversionDateRange, error) {
	var out conversionDateRange
	if raw := strings.TrimSpace(c.Query("date_from")); raw != "" {
		t, err := time.ParseInLocation("2006-01-02", raw, time.Local)
		if err != nil {
			return out, errors.New("date_from 格式应为 YYYY-MM-DD")
		}
		out.from = &t
	}
	if raw := strings.TrimSpace(c.Query("date_to")); raw != "" {
		t, err := time.ParseInLocation("2006-01-02", raw, time.Local)
		if err != nil {
			return out, errors.New("date_to 格式应为 YYYY-MM-DD")
		}
		next := t.AddDate(0, 0, 1)
		out.to = &next
	}
	return out, nil
}

func escapeLike(s string) string {
	r := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_")
	return r.Replace(s)
}

// conversionBase builds the scoped conversions query shared by the list and
// summary endpoints. memberID == 0 is the admin workspace scope (workspace_id);
// memberID > 0 restricts rows to short links owned by that member (v1.25).
// Ownership uses short_urls.member_id instead of workspace_id so members only
// ever see conversions attributed to their own links.
func (h *ConversionHandler) conversionBase(c *gin.Context, memberID uint64, rangeR conversionDateRange) *gorm.DB {
	q := h.db.Model(&model.Conversion{})
	if memberID > 0 {
		q = q.Where("short_url_id IN (SELECT id FROM short_urls WHERE member_id = ?)", memberID)
	} else {
		q = q.Where("workspace_id = ?", workspaceID(c))
	}
	if rangeR.from != nil {
		q = q.Where("created_at >= ?", *rangeR.from)
	}
	if rangeR.to != nil {
		q = q.Where("created_at < ?", *rangeR.to)
	}
	return q
}

// listConversions serves both GET /admin/api/conversions (memberID == 0) and
// GET /member/api/conversions (memberID > 0).
func (h *ConversionHandler) listConversions(c *gin.Context, memberID uint64) {
	rangeR, err := parseConversionDateRange(c)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	perPage, _ := strconv.Atoi(c.DefaultQuery("per_page", "20"))
	if perPage < 1 {
		perPage = 20
	}
	if perPage > 100 {
		perPage = 100
	}
	filters := func() *gorm.DB {
		q := h.conversionBase(c, memberID, rangeR)
		if ev := strings.ToLower(strings.TrimSpace(c.Query("event"))); ev != "" {
			q = q.Where("event_name = ?", ev)
		}
		if uid := strings.TrimSpace(c.Query("uid")); uid != "" {
			q = q.Where("uid = ?", uid)
		}
		if kw := strings.TrimSpace(c.Query("keyword")); kw != "" {
			like := "%" + escapeLike(kw) + "%"
			q = q.Where("uid LIKE ? OR url LIKE ? OR event_name LIKE ?", like, like, like)
		}
		return q
	}
	var total int64
	if err := filters().Count(&total).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to count conversions")
		return
	}
	list := make([]model.Conversion, 0)
	lq := filters()
	if memberID > 0 {
		// Member responses omit visitor network identifiers (IP / User-Agent):
		// members only need attribution facts for their own links.
		lq = lq.Select("id, workspace_id, short_url_id, uid, click_id, event_name, value, currency, url, referrer, metadata, created_at")
	}
	if err := lq.Order("id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&list).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to list conversions")
		return
	}
	pkg.Success(c, gin.H{"list": list, "total": total, "page": page, "per_page": perPage})
}

// List returns paginated conversion events for the current workspace.
func (h *ConversionHandler) List(c *gin.Context) { h.listConversions(c, 0) }

// MemberList returns paginated conversion events for the signed-in member's
// own short links (v1.25).
func (h *ConversionHandler) MemberList(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	if memberID == 0 {
		pkg.Fail(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "member login required")
		return
	}
	h.listConversions(c, memberID)
}

// summaryConversions serves both GET /admin/api/conversions/summary
// (memberID == 0) and GET /member/api/conversions/summary (memberID > 0).
func (h *ConversionHandler) summaryConversions(c *gin.Context, memberID uint64) {
	rangeR, err := parseConversionDateRange(c)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return
	}
	base := func() *gorm.DB {
		return h.conversionBase(c, memberID, rangeR)
	}
	var totals struct {
		TotalEvents int64
		TotalValue  float64
	}
	if err := base().Select("COUNT(*) AS total_events, COALESCE(SUM(value), 0) AS total_value").Scan(&totals).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to aggregate conversions")
		return
	}
	type eventRow struct {
		EventName  string  `json:"event_name" gorm:"column:event_name"`
		Count      int64   `json:"count" gorm:"column:cnt"`
		TotalValue float64 `json:"total_value" gorm:"column:total_value"`
	}
	type linkRow struct {
		UID        string  `json:"uid" gorm:"column:uid"`
		Count      int64   `json:"count" gorm:"column:cnt"`
		TotalValue float64 `json:"total_value" gorm:"column:total_value"`
	}
	byEvent := make([]eventRow, 0)
	if err := base().Select("event_name, COUNT(*) AS cnt, COALESCE(SUM(value), 0) AS total_value").
		Group("event_name").Order("total_value DESC, cnt DESC").Limit(50).Scan(&byEvent).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to aggregate conversions")
		return
	}
	byLink := make([]linkRow, 0)
	if err := base().Select("uid, COUNT(*) AS cnt, COALESCE(SUM(value), 0) AS total_value").
		Where("uid <> ''").Group("uid").Order("total_value DESC, cnt DESC").Limit(50).Scan(&byLink).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to aggregate conversions")
		return
	}
	pkg.Success(c, gin.H{
		"total_events": totals.TotalEvents,
		"total_value":  totals.TotalValue,
		"by_event":     byEvent,
		"by_link":      byLink,
	})
}

// Summary aggregates conversions by event name and by short link for the
// current workspace.
func (h *ConversionHandler) Summary(c *gin.Context) { h.summaryConversions(c, 0) }

// MemberSummary aggregates conversions for the signed-in member's own short
// links (v1.25).
func (h *ConversionHandler) MemberSummary(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	if memberID == 0 {
		pkg.Fail(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "member login required")
		return
	}
	h.summaryConversions(c, memberID)
}
