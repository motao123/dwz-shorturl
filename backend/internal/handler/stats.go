package handler

import (
	"errors"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
)

type StatsHandler struct {
	svc service.StatsService
	// rdb backs the realtime analytics SSE stream (v1.17): click events are
	// published to ClickStreamChannel and fanned out to connected consoles.
	rdb *redis.Client
}

func NewStatsHandler(svc service.StatsService) *StatsHandler {
	return &StatsHandler{svc: svc}
}

// WithRedis wires the Redis client used by GET /admin/api/stats/stream. Nil
// keeps the endpoint unavailable (503) instead of panicking.
func (h *StatsHandler) WithRedis(rdb *redis.Client) *StatsHandler {
	h.rdb = rdb
	return h
}

// scoped returns the tenant-scoped stats service.
func (h *StatsHandler) scoped(c *gin.Context) service.StatsService {
	return h.svc.WithWorkspace(workspaceID(c))
}

func (h *StatsHandler) Overview(c *gin.Context) {
	result, err := h.scoped(c).Overview()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get overview")
		return
	}

	pkg.Success(c, result)
}

func (h *StatsHandler) Trend(c *gin.Context) {
	granularity := c.DefaultQuery("granularity", "day")
	dateFrom, dateTo := queryDateRange(c)

	// #28: the dashboard sends `days: 7` and the handler used to ignore it, so a
	// chart titled "近 7 日" actually plotted the entire history and scanned every
	// partition. `days` is now honoured when no explicit range was given.
	if dateFrom == nil && dateTo == nil {
		if raw := c.Query("days"); raw != "" {
			if d, err := strconv.Atoi(raw); err == nil && d > 0 && d <= 3650 {
				from := time.Now().AddDate(0, 0, -d)
				dateFrom = &from
			}
		}
	}

	result, err := h.scoped(c).Trend(granularity, dateFrom, dateTo)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get trend")
		return
	}

	pkg.Success(c, result)
}

// queryLimit reads a list-size parameter, accepting both `limit` (used by the
// frontend) and the legacy `n` name. Without this the frontend's `limit` was
// silently dropped and Top/Recent always returned the default size.
func queryLimit(c *gin.Context, fallback int) int {
	for _, key := range []string{"limit", "n"} {
		if raw := c.Query(key); raw != "" {
			if v, err := strconv.Atoi(raw); err == nil && v > 0 {
				return v
			}
		}
	}
	return fallback
}

// queryDateRange parses the shared date_from/date_to (YYYY-MM-DD) filters.
func queryDateRange(c *gin.Context) (dateFrom, dateTo *time.Time) {
	if df := c.Query("date_from"); df != "" {
		if t, err := time.Parse("2006-01-02", df); err == nil {
			dateFrom = &t
		}
	}
	if dt := c.Query("date_to"); dt != "" {
		if t, err := time.Parse("2006-01-02", dt); err == nil {
			end := t.Add(24*time.Hour - time.Millisecond)
			dateTo = &end
		}
	}
	return dateFrom, dateTo
}

func (h *StatsHandler) TopN(c *gin.Context) {
	n := queryLimit(c, 10)
	dateFrom, dateTo := queryDateRange(c)

	result, err := h.scoped(c).TopN(n, dateFrom, dateTo)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get top urls")
		return
	}

	pkg.Success(c, result)
}

func (h *StatsHandler) LinkStats(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	result, err := h.scoped(c).LinkStats(id)
	if err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
		return
	}
	pkg.Success(c, result)
}

func (h *StatsHandler) Recent(c *gin.Context) {
	n := queryLimit(c, 20)

	result, err := h.scoped(c).Recent(n)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get recent urls")
		return
	}

	pkg.Success(c, result)
}

// Countries returns the global traffic-source country distribution (30 days).
func (h *StatsHandler) Countries(c *gin.Context) {
	limit := queryLimit(c, 12)
	result, err := h.scoped(c).Countries(limit)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get country distribution")
		return
	}
	pkg.Success(c, result)
}

// Provinces returns the global province distribution (30 days).
func (h *StatsHandler) Provinces(c *gin.Context) {
	limit := queryLimit(c, 12)
	result, err := h.scoped(c).Provinces(limit)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get province distribution")
		return
	}
	pkg.Success(c, result)
}

// Cities returns the global city distribution (30 days).
func (h *StatsHandler) Cities(c *gin.Context) {
	limit := queryLimit(c, 12)
	result, err := h.scoped(c).Cities(limit)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get city distribution")
		return
	}
	pkg.Success(c, result)
}

// ReferrerTypes returns the global referrer-type breakdown (30 days).
func (h *StatsHandler) ReferrerTypes(c *gin.Context) {
	limit := queryLimit(c, 8)
	result, err := h.scoped(c).ReferrerTypes(limit)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get referrer types")
		return
	}
	pkg.Success(c, result)
}

// UTMStats returns the UTM attribution report (v1.39): click counts plus
// conversion counts/value-by-currency grouped by source / medium / campaign /
// term / content. Without an explicit date range the last 30 days are used.
func (h *StatsHandler) UTMStats(c *gin.Context) {
	dateFrom, dateTo := queryDateRange(c)
	if dateFrom == nil && dateTo == nil {
		from := time.Now().AddDate(0, 0, -30)
		dateFrom = &from
	}
	limit := queryLimit(c, 8)
	if limit > 20 {
		limit = 20
	}
	result, err := h.scoped(c).UTMStats(dateFrom, dateTo, limit)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get utm analytics")
		return
	}
	pkg.Success(c, result)
}

// Export writes the currently filtered analytics as CSV. The permission for
// this route (stats.export) was removed in v1.0.0 because it had no handler —
// this is the handler that makes the switch meaningful again. It reuses the
// exact same date/granularity parsing as the on-screen charts.
func (h *StatsHandler) Export(c *gin.Context) {
	granularity := c.DefaultQuery("granularity", "day")
	dateFrom, dateTo := queryDateRange(c)

	overview, err := h.scoped(c).Overview()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get overview")
		return
	}
	trend, err := h.scoped(c).Trend(granularity, dateFrom, dateTo)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get trend")
		return
	}
	top, err := h.scoped(c).TopN(50, dateFrom, dateTo)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get top links")
		return
	}

	var b strings.Builder
	b.WriteString("\xEF\xBB\xBF") // UTF-8 BOM: Excel otherwise mojibakes Chinese.
	b.WriteString("DWZ 统计分析导出\n")
	b.WriteString("指标,值\n")
	b.WriteString("短链总数," + strconv.FormatInt(overview.TotalUrls, 10) + "\n")
	b.WriteString("累计点击," + strconv.FormatInt(overview.TotalClicks, 10) + "\n")
	b.WriteString("今日新增," + strconv.FormatInt(overview.TodayNew, 10) + "\n")
	b.WriteString("今日点击," + strconv.FormatInt(overview.TodayClicks, 10) + "\n")
	b.WriteString("\n趋势（" + granularity + "）\n时间,点击,新增短链\n")
	for _, p := range trend {
		b.WriteString(csvCell(p.Label) + "," + strconv.FormatInt(p.Clicks, 10) + "," + strconv.FormatInt(p.NewURLs, 10) + "\n")
	}
	b.WriteString("\n点击 Top 50\n排名,短码,标题,目标地址,点击\n")
	for i, u := range top {
		b.WriteString(strconv.Itoa(i+1) + "," + csvCell(u.UID) + "," + csvCell(u.Title) + "," +
			csvCell(u.LongURL) + "," + strconv.FormatUint(uint64(u.Clicks), 10) + "\n")
	}
	// v1.20: the export now also carries the geo and referrer-type breakdowns
	// shown on the analytics page, so a scheduled/offline report has the same
	// dimensions as the console instead of only the trend + top tables.
	if countries, cErr := h.scoped(c).Countries(50); cErr == nil {
		b.WriteString("\n国家/地区分布\n国家/地区,点击\n")
		for _, p := range countries {
			b.WriteString(csvCell(p.Label) + "," + strconv.FormatInt(p.Clicks, 10) + "\n")
		}
	}
	if referrers, rErr := h.scoped(c).ReferrerTypes(50); rErr == nil {
		b.WriteString("\n来源类型分布\n来源类型,点击\n")
		for _, p := range referrers {
			b.WriteString(csvCell(p.Label) + "," + strconv.FormatInt(p.Clicks, 10) + "\n")
		}
	}
	if provinces, pErr := h.scoped(c).Provinces(50); pErr == nil && len(provinces) > 0 {
		b.WriteString("\n省份分布\n省份,点击\n")
		for _, p := range provinces {
			b.WriteString(csvCell(p.Label) + "," + strconv.FormatInt(p.Clicks, 10) + "\n")
		}
	}
	if cities, pErr := h.scoped(c).Cities(50); pErr == nil && len(cities) > 0 {
		b.WriteString("\n城市分布\n城市,点击\n")
		for _, p := range cities {
			b.WriteString(csvCell(p.Label) + "," + strconv.FormatInt(p.Clicks, 10) + "\n")
		}
	}

	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", "attachment; filename=stats_export.csv")
	c.Data(http.StatusOK, "text/csv; charset=utf-8", []byte(b.String()))
}

// csvCell quotes a CSV field and neutralises formula injection — it used to
// only escape quotes, so a link title beginning with "=" was exported as a
// live formula (F7). Delegates to the shared helper so all exports agree.
func csvCell(s string) string {
	return `"` + pkg.CSVSafeCell(s) + `"`
}

// --- Public read-only analytics API (API-key authenticated) ---
//
// These endpoints expose the same tenant-scoped aggregations as the admin
// console to API keys holding the analytics.read scope. The workspace always
// comes from the authenticated key (api_key_workspace), never from a request
// parameter, so a key can only ever read its own workspace's data.

func (h *StatsHandler) publicScoped(c *gin.Context) service.StatsService {
	return h.svc.WithWorkspace(apiKeyWorkspace(c))
}

func (h *StatsHandler) PublicOverview(c *gin.Context) {
	result, err := h.publicScoped(c).Overview()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get overview")
		return
	}
	pkg.Success(c, result)
}

func (h *StatsHandler) PublicTrend(c *gin.Context) {
	granularity := c.DefaultQuery("granularity", "day")
	dateFrom, dateTo := queryDateRange(c)
	if dateFrom == nil && dateTo == nil {
		if raw := c.Query("days"); raw != "" {
			if d, err := strconv.Atoi(raw); err == nil && d > 0 && d <= 3650 {
				from := time.Now().AddDate(0, 0, -d)
				dateFrom = &from
			}
		}
	}
	result, err := h.publicScoped(c).Trend(granularity, dateFrom, dateTo)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get trend")
		return
	}
	pkg.Success(c, result)
}

// publicTopRow is the sanitised projection returned by the public API: unlike
// the admin console it omits internal fields (owner ids, password state,
// workspace plumbing, mirror sync metadata).
type publicTopRow struct {
	ID        uint64     `json:"id"`
	UID       string     `json:"uid"`
	ShortURL  string     `json:"short_url"`
	LongURL   string     `json:"long_url"`
	Title     string     `json:"title"`
	Clicks    uint32     `json:"clicks"`
	Status    int8       `json:"status"`
	ExpireAt  *time.Time `json:"expire_at"`
	CreatedAt time.Time  `json:"created_at"`
}

func (h *StatsHandler) PublicTopN(c *gin.Context) {
	n := queryLimit(c, 10)
	dateFrom, dateTo := queryDateRange(c)
	rows, err := h.publicScoped(c).TopN(n, dateFrom, dateTo)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get top urls")
		return
	}
	out := make([]publicTopRow, 0, len(rows))
	for _, u := range rows {
		out = append(out, publicTopRow{
			ID: u.ID, UID: u.UID, ShortURL: u.ShortURL, LongURL: u.LongURL,
			Title: u.Title, Clicks: u.Clicks, Status: u.Status,
			ExpireAt: u.ExpireAt, CreatedAt: u.CreatedAt,
		})
	}
	pkg.Success(c, out)
}

func (h *StatsHandler) PublicCountries(c *gin.Context) {
	limit := queryLimit(c, 12)
	result, err := h.publicScoped(c).Countries(limit)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get country distribution")
		return
	}
	pkg.Success(c, result)
}

func (h *StatsHandler) PublicProvinces(c *gin.Context) {
	limit := queryLimit(c, 12)
	result, err := h.publicScoped(c).Provinces(limit)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get province distribution")
		return
	}
	pkg.Success(c, result)
}

func (h *StatsHandler) PublicCities(c *gin.Context) {
	limit := queryLimit(c, 12)
	result, err := h.publicScoped(c).Cities(limit)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get city distribution")
		return
	}
	pkg.Success(c, result)
}

// SharedStats serves the unauthenticated JSON view of a link's public
// read-only statistics share (v1.31). The share token itself is the credential.
func (h *StatsHandler) SharedStats(c *gin.Context) {
	result, err := h.svc.SharedLinkStats(c.Param("token"))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "分享链接不存在或已关闭")
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to load shared stats")
		return
	}
	pkg.Success(c, result)
}

// SharedStatsPage renders the branded server-side HTML share page. It uses no
// scripts: charts are native <progress> bars, so the strict CSP (hash-only
// inline style, script-src 'self') applies unchanged.
func (h *StatsHandler) SharedStatsPage(c *gin.Context) {
	result, err := h.svc.SharedLinkStats(c.Param("token"))
	if err != nil {
		renderErrorPage(c, http.StatusNotFound, errorPageNotFound)
		return
	}
	esc := html.EscapeString
	shortLink := ""
	if result.ShortURL != "" {
		shortLink = `<p class="share-link">短链地址：<a href="` + esc(result.ShortURL) + `" rel="noreferrer">` + esc(result.ShortURL) + `</a></p>`
	}
	body := `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + esc(result.Title) + ` · 链接访问数据</title>
<meta name="robots" content="noindex, nofollow">
<style>` + brandPageCSS + `</style></head><body class="brand-page"><main class="share-page">
<header class="share-head">
<p class="share-eyebrow">LINK ANALYTICS</p>
<h1>` + esc(result.Title) + `</h1>
` + shortLink + `
<div class="share-total"><b>` + strconv.FormatInt(result.Total, 10) + `</b><span>累计点击（已排除机器人）</span></div>
</header>
<section class="share-card"><h2>近 7 天点击趋势</h2>` + shareListHTML(result.Trend, "近 7 天暂无点击") + `</section>
<section class="share-card"><h2>访问来源</h2><div class="share-grid">
<div><h2>来源类型</h2>` + shareListHTML(result.ReferrerTypes, "暂无来源数据") + `</div>
<div><h2>访问设备</h2>` + shareListHTML(result.Devices, "暂无设备数据") + `</div>
<div><h2>浏览器</h2>` + shareListHTML(result.Browsers, "暂无浏览器数据") + `</div>
</div></section>
<section class="share-card"><h2>地域分布</h2><div class="share-grid">
<div><h2>国家 / 地区</h2>` + shareListHTML(result.Countries, "暂无国家数据") + `</div>
<div><h2>省份</h2>` + shareListHTML(result.Provinces, "暂无省份数据") + `</div>
<div><h2>城市</h2>` + shareListHTML(result.Cities, "暂无城市数据") + `</div>
</div></section>
<footer class="share-foot">数据更新于 ` + result.UpdatedAt.In(time.Local).Format("2006-01-02 15:04") + ` · 由 <a href="/">DWZ 短网址</a> 提供公开只读统计</footer>
</main></body></html>`
	c.Header("Cache-Control", "public, max-age=60")
	c.Header("X-Robots-Tag", "noindex, nofollow")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(body))
}

// shareListHTML renders one breakdown as native <progress> bars (no inline
// styles, so it works under the hash-only CSP).
func shareListHTML(items []service.TrendPoint, empty string) string {
	if len(items) == 0 {
		return `<p class="share-empty">` + html.EscapeString(empty) + `</p>`
	}
	var max int64 = 1
	for _, it := range items {
		if it.Clicks > max {
			max = it.Clicks
		}
	}
	var b strings.Builder
	b.WriteString(`<ul class="share-list">`)
	for _, it := range items {
		b.WriteString(`<li><div class="share-row"><b>` + html.EscapeString(it.Label) + `</b><span>` +
			strconv.FormatInt(it.Clicks, 10) + `</span></div><progress max="` + strconv.FormatInt(max, 10) +
			`" value="` + strconv.FormatInt(it.Clicks, 10) + `"></progress></li>`)
	}
	b.WriteString(`</ul>`)
	return b.String()
}

func (h *StatsHandler) PublicReferrerTypes(c *gin.Context) {
	limit := queryLimit(c, 8)
	result, err := h.publicScoped(c).ReferrerTypes(limit)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to get referrer types")
		return
	}
	pkg.Success(c, result)
}

func (h *StatsHandler) PublicLinkStats(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	result, err := h.publicScoped(c).LinkStats(id)
	if err != nil {
		// Includes links owned by another workspace: scoped lookup returns
		// not-found rather than leaking their existence.
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
		return
	}
	pkg.Success(c, result)
}

// PublicClicks lists human click records for the API key's workspace (v1.20).
// Filters: uid (short code), link_id, date_from/date_to (YYYY-MM-DD), page,
// per_page (1..100). Bot traffic is always excluded.
func (h *StatsHandler) PublicClicks(c *gin.Context) {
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
	filter := service.ClickFilter{
		UID:     strings.TrimSpace(c.Query("uid")),
		Page:    page,
		PerPage: perPage,
	}
	if raw := strings.TrimSpace(c.Query("link_id")); raw != "" {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || id == 0 {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid link_id")
			return
		}
		filter.LinkID = id
	}
	filter.DateFrom, filter.DateTo = queryDateRange(c)
	list, total, err := h.publicScoped(c).Clicks(filter)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to list clicks")
		return
	}
	pkg.Success(c, gin.H{
		"list":     list,
		"total":    total,
		"page":     page,
		"per_page": perPage,
	})
}
