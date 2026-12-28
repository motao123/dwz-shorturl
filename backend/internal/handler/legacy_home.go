package handler

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/config"

	"github.com/gin-gonic/gin"
)

// web_index.html is a byte-for-byte synced copy of the repository's index.html
// (ops/build_assets.mjs keeps the two identical, a Go test locks it). Embedding
// it means the backend image does not need the web root mounted to render the
// homepage, and a deployment cannot drift from the asset-versioned template.
//
//go:embed web_index.html
var legacyHomeTemplate string

var (
	homeTitleRE     = regexp.MustCompile(`(?s)<title>[^<]*</title>`)
	homeKeywordsRE  = regexp.MustCompile(`<meta name="keywords" content="[^"]*">`)
	homeDescRE      = regexp.MustCompile(`<meta name="description" content="[^"]*">`)
	homeRobotsRE    = regexp.MustCompile(`<meta name="robots" content="[^"]*">`)
	homeOGTitleRE   = regexp.MustCompile(`<meta property="og:title" content="[^"]*">`)
	homeOGDescRE    = regexp.MustCompile(`<meta property="og:description" content="[^"]*">`)
	homeOGSiteRE    = regexp.MustCompile(`<meta property="og:site_name" content="[^"]*">`)
	homeOGImageRE   = regexp.MustCompile(`<meta property="og:image" content="[^"]*">`)
	homeOGImageAlt  = regexp.MustCompile(`<meta property="og:image:alt" content="[^"]*">`)
	homeTWCardRE    = regexp.MustCompile(`<meta name="twitter:card" content="[^"]*">`)
	homeTWImageRE   = regexp.MustCompile(`<meta name="twitter:image" content="[^"]*">`)
	homeTWTitleRE   = regexp.MustCompile(`<meta name="twitter:title" content="[^"]*">`)
	homeTWDescRE    = regexp.MustCompile(`<meta name="twitter:description" content="[^"]*">`)
	homeLDJSONRE    = regexp.MustCompile(`(?s)<script type="application/ld\+json">.*?</script>`)
	homeBaiduStatRE = regexp.MustCompile(`(?s)\s*<!-- 百度统计 -->.*?</script>\s*`)
	homeGAStatRE    = regexp.MustCompile(`(?s)\s*<!-- Google Analytics -->.*?</body>`)
	homeCopyrightRE = regexp.MustCompile(`(?s)<p id="seo-copyright">.*?</p>`)
	homeFilingRE    = regexp.MustCompile(`(?s)<p id="seo-filing">.*?</p>\s*`)
	homeSitemapBase = regexp.MustCompile(`(?i)^https?://`)
	statsAuthBearer = regexp.MustCompile(`(?i)^Bearer\s+(.+)$`)

	legacySanitizeBaiduRE = regexp.MustCompile(`[^A-Za-z0-9_-]`)
	legacySanitizeGAIDRE  = regexp.MustCompile(`[^A-Za-z0-9-]`)
)

// replaceFirstRE replaces only the first match of re in src (PHP's
// preg_replace(..., ..., ..., 1)).
func replaceFirstRE(re *regexp.Regexp, src, repl string) string {
	loc := re.FindStringIndex(src)
	if loc == nil {
		return src
	}
	return src[:loc[0]] + repl + src[loc[1]:]
}

// renderLegacyHome is the Go port of includes/home_render.php. It is a pure
// function so the SEO/site-config contract can be unit-tested without a DB.
func renderLegacyHome(template string, configs map[string]string, publicBaseURL string) string {
	html := template
	cfg := func(key, def string) string {
		if v, ok := configs[key]; ok {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				return trimmed
			}
		}
		return def
	}
	esc := legacyHTMLEscape

	origin := strings.TrimRight(publicBaseURL, "/")
	absolute := func(raw string) string {
		u := strings.TrimSpace(raw)
		if u == "" {
			return ""
		}
		if homeSitemapBase.MatchString(u) || strings.HasPrefix(u, "//") {
			return u
		}
		path := "/" + strings.TrimLeft(u, "/")
		if origin != "" {
			return origin + path
		}
		return path
	}

	siteName := cfg("site.name", "DWZ 短网址")
	seoTitle := cfg("seo.title", "DWZ 短网址 - 自托管链接管理与归因平台")
	seoDesc := cfg("seo.description", "面向国内团队的自托管链接管理与归因平台：短链生成、条件分流与 A/B、转化归因、二维码物料、个人主页、团队工作区与单点登录，一条命令私有化部署。")
	seoKeywords := cfg("seo.keywords", "短链接,短网址,自托管短链,链接管理,链接归因,短链平台,条件跳转,二维码生成,个人主页,网址缩短,营销短链,私有化部署")
	seoRobots := cfg("seo.robots", "index, follow, max-image-preview:large")
	ogTitle := cfg("seo.og_title", seoTitle)
	ogDesc := cfg("seo.og_description", seoDesc)
	ogImage := absolute(cfg("seo.og_image", "/assets/og-cover.png"))
	twitterCard := cfg("seo.twitter_card", "summary_large_image")
	copyright := cfg("site.copyright", "© 2020–2026 DWZ ShortURL")
	icp := cfg("site.icp", "")
	policeIcp := cfg("site.police_icp", "")
	contactEmail := cfg("site.contact_email", "")

	html = replaceFirstRE(homeTitleRE, html, "<title>"+esc(seoTitle)+"</title>")
	html = replaceFirstRE(homeKeywordsRE, html, `<meta name="keywords" content="`+esc(seoKeywords)+`">`)
	html = replaceFirstRE(homeDescRE, html, `<meta name="description" content="`+esc(seoDesc)+`">`)
	html = replaceFirstRE(homeRobotsRE, html, `<meta name="robots" content="`+esc(seoRobots)+`">`)

	metaReplacements := []struct {
		re   *regexp.Regexp
		repl string
	}{
		{homeOGTitleRE, `<meta property="og:title" content="` + esc(ogTitle) + `">`},
		{homeOGDescRE, `<meta property="og:description" content="` + esc(ogDesc) + `">`},
		{homeOGSiteRE, `<meta property="og:site_name" content="` + esc(siteName) + `">`},
		{homeOGImageRE, `<meta property="og:image" content="` + esc(ogImage) + `">`},
		{homeOGImageAlt, `<meta property="og:image:alt" content="` + esc(ogTitle) + `">`},
		{homeTWCardRE, `<meta name="twitter:card" content="` + esc(twitterCard) + `">`},
		{homeTWImageRE, `<meta name="twitter:image" content="` + esc(ogImage) + `">`},
		{homeTWTitleRE, `<meta name="twitter:title" content="` + esc(ogTitle) + `">`},
		{homeTWDescRE, `<meta name="twitter:description" content="` + esc(ogDesc) + `">`},
	}
	for _, m := range metaReplacements {
		html = replaceFirstRE(m.re, html, m.repl)
	}

	// Structured data: rebuild the WebApplication JSON-LD from config.
	ldURL := "/"
	if origin != "" {
		ldURL = origin + "/"
	}
	ld := struct {
		Context             string `json:"@context"`
		Type                string `json:"@type"`
		Name                string `json:"name"`
		URL                 string `json:"url"`
		Description         string `json:"description"`
		ApplicationCategory string `json:"applicationCategory"`
		OperatingSystem     string `json:"operatingSystem"`
		Offers              struct {
			Type          string `json:"@type"`
			Price         string `json:"price"`
			PriceCurrency string `json:"priceCurrency"`
		} `json:"offers"`
		FeatureList []string `json:"featureList"`
	}{
		Context:             "https://schema.org",
		Type:                "WebApplication",
		Name:                siteName,
		URL:                 ldURL,
		Description:         seoDesc,
		ApplicationCategory: "UtilitiesApplication",
		OperatingSystem:     "Any",
		FeatureList:         []string{"自定义短码", "短链有效期管理", "访问密码保护", "批量生成", "二维码生成", "点击统计"},
	}
	ld.Offers.Type = "Offer"
	ld.Offers.Price = "0"
	ld.Offers.PriceCurrency = "CNY"
	if raw, err := json.Marshal(ld); err == nil {
		html = replaceFirstRE(homeLDJSONRE, html,
			"<script type=\"application/ld+json\">\n  "+string(raw)+"\n  </script>")
	}

	// Webmaster verification metas: emit only when configured, remove otherwise.
	for _, pair := range [][2]string{
		{"baidu-site-verification", cfg("seo.baidu_verify", "")},
		{"google-site-verification", cfg("seo.google_verify", "")},
		{"msvalidate.01", cfg("seo.bing_verify", "")},
	} {
		re := regexp.MustCompile(`<meta name="` + regexp.QuoteMeta(pair[0]) + `" content="[^"]*">`)
		repl := ""
		if pair[1] != "" {
			repl = `<meta name="` + pair[0] + `" content="` + esc(pair[1]) + `">`
		}
		html = replaceFirstRE(re, html, repl)
	}

	// Absolute canonical / og:url when the deployment knows its public origin.
	if origin != "" {
		safe := esc(origin)
		html = strings.ReplaceAll(html, `<link rel="canonical" href="/">`, `<link rel="canonical" href="`+safe+`/">`)
		html = strings.ReplaceAll(html, `<meta property="og:url" content="/">`, `<meta property="og:url" content="`+safe+`/">`)
		html = strings.ReplaceAll(html, `"url": "/",`, `"url": "`+safe+`/",`)
	}

	// Analytics: strip the whole block when no ID is configured, otherwise
	// substitute the placeholder (mirrors includes/home_render.php).
	baiduID := legacySanitizeBaiduRE.ReplaceAllString(cfg("seo.baidu_tongji_id", ""), "")
	if baiduID == "" {
		html = replaceFirstRE(homeBaiduStatRE, html, "\n")
	} else {
		html = strings.ReplaceAll(html, "PLACEHOLDER_BAIDU_TONGJI_ID", baiduID)
	}
	gaID := cfg("seo.ga_id", "")
	if gaID != "" && !strings.HasPrefix(strings.ToLower(gaID), "g-") {
		gaID = "G-" + gaID
	}
	gaID = legacySanitizeGAIDRE.ReplaceAllString(gaID, "")
	if gaID == "" {
		html = replaceFirstRE(homeGAStatRE, html, "\n</body>")
	} else {
		html = strings.ReplaceAll(html, "G-PLACEHOLDER", gaID)
	}

	// Footer: copyright and filing/contact line.
	html = replaceFirstRE(homeCopyrightRE, html, `<p id="seo-copyright">`+esc(copyright)+`</p>`)
	filingParts := make([]string, 0, 3)
	if contactEmail != "" {
		filingParts = append(filingParts, `<a href="mailto:`+esc(contactEmail)+`">`+esc(contactEmail)+`</a>`)
	}
	if policeIcp != "" {
		filingParts = append(filingParts, esc(policeIcp))
	}
	if icp != "" {
		filingParts = append(filingParts, `<a href="https://beian.miit.gov.cn/" rel="nofollow noopener" target="_blank">`+esc(icp)+`</a>`)
	}
	filingHTML := ""
	if len(filingParts) > 0 {
		filingHTML = `<p id="seo-filing">` + strings.Join(filingParts, ` <span aria-hidden="true">·</span> `) + `</p>`
	}
	html = replaceFirstRE(homeFilingRE, html, filingHTML+"\n      ")
	return html
}

// Home serves GET / and /index.php: the static index.html template rendered
// with the public system_configs values (site name, SEO meta, analytics IDs,
// filing footer), exactly like the retired PHP index.php.
func (h *LegacyFrontHandler) Home(c *gin.Context) {
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Frame-Options", "SAMEORIGIN")
	c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
	configs := map[string]string{}
	if h.adminDB != nil {
		var rows []struct {
			ConfigKey   string
			ConfigValue string
		}
		if err := h.adminDB.Table("system_configs").
			Select("config_key, config_value").
			Where("is_public = 1").
			Order("config_key").
			Scan(&rows).Error; err == nil {
			for _, r := range rows {
				configs[r.ConfigKey] = r.ConfigValue
			}
		}
	}
	origin := h.baseURL
	if origin == "" {
		if cfg := config.Get(); cfg != nil {
			origin = strings.TrimRight(cfg.Public.BaseURL, "/")
		}
	}
	page := renderLegacyHome(legacyHomeTemplate, configs, origin)
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(page))
}

var legacySitemapURLEscape = map[byte]string{
	'&': "&amp;", '<': "&lt;", '>': "&gt;", '"': "&quot;", '\'': "&#39;",
}

func legacyXMLEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if repl, ok := legacySitemapURLEscape[s[i]]; ok {
			b.WriteString(repl)
		} else {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// Sitemap serves /sitemap.xml and /sitemap.php: a small static urlset listing
// the content pages (homepage, bilingual API reference, product site). Short
// codes are intentionally excluded (302 jump pages + user-generated content).
func (h *LegacyFrontHandler) Sitemap(c *gin.Context) {
	base := strings.TrimRight(strings.TrimSpace(h.baseURL), "/")
	if base == "" {
		if cfg := config.Get(); cfg != nil {
			base = strings.TrimRight(strings.TrimSpace(cfg.Public.BaseURL), "/")
		}
	}
	valid := base != "" && homeSitemapBase.MatchString(base) && !strings.ContainsAny(base, "<>\"'&")
	if valid {
		u, err := url.Parse(base)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			valid = false
		}
	}
	const emptyURLSet = `<?xml version="1.0" encoding="UTF-8"?><urlset/>`
	if !valid {
		c.Header("Content-Type", "application/xml; charset=utf-8")
		c.Header("Cache-Control", "no-store, private, max-age=0")
		c.String(http.StatusServiceUnavailable, emptyURLSet)
		return
	}
	baseXML := legacyXMLEscape(base)
	today := time.Now().Format("2006-01-02")
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	b.WriteString("<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\" xmlns:xhtml=\"http://www.w3.org/1999/xhtml\">\n")
	b.WriteString("  <url>\n")
	b.WriteString("    <loc>" + baseXML + "/</loc>\n")
	b.WriteString("    <lastmod>" + today + "</lastmod>\n")
	b.WriteString("    <changefreq>daily</changefreq>\n")
	b.WriteString("    <priority>1.0</priority>\n")
	b.WriteString("  </url>\n")
	writeAlternate := func(loc, priority string) {
		b.WriteString("  <url>\n")
		b.WriteString("    <loc>" + baseXML + loc + "</loc>\n")
		b.WriteString("    <lastmod>" + today + "</lastmod>\n")
		b.WriteString("    <changefreq>weekly</changefreq>\n")
		b.WriteString("    <priority>" + priority + "</priority>\n")
		b.WriteString("    <xhtml:link rel=\"alternate\" hreflang=\"zh-CN\" href=\"" + baseXML + "/api.html\"/>\n")
		b.WriteString("    <xhtml:link rel=\"alternate\" hreflang=\"en\" href=\"" + baseXML + "/api.en.html\"/>\n")
		b.WriteString("    <xhtml:link rel=\"alternate\" hreflang=\"x-default\" href=\"" + baseXML + "/api.html\"/>\n")
		b.WriteString("  </url>\n")
	}
	writeAlternate("/api.html", "0.8")
	writeAlternate("/api.en.html", "0.7")
	b.WriteString("  <url>\n")
	b.WriteString("    <loc>" + baseXML + "/site/</loc>\n")
	b.WriteString("    <lastmod>" + today + "</lastmod>\n")
	b.WriteString("    <changefreq>weekly</changefreq>\n")
	b.WriteString("    <priority>0.6</priority>\n")
	b.WriteString("  </url>\n")
	b.WriteString("</urlset>\n")
	c.Header("Content-Type", "application/xml; charset=utf-8")
	c.Header("Cache-Control", "no-store, private, max-age=0")
	_, _ = c.Writer.WriteString(b.String())
}

// defaultRUMLogPath returns where RUM beacons are appended (PHP used
// logs/rum.jsonl relative to the web root; DWZ_RUM_LOG overrides it).
func defaultRUMLogPath() string {
	if p := strings.TrimSpace(os.Getenv("DWZ_RUM_LOG")); p != "" {
		return p
	}
	return filepath.Join("logs", "rum.jsonl")
}

type legacyRUMRecord struct {
	TS   string      `json:"ts"`
	LCP  interface{} `json:"lcp"`
	CLS  interface{} `json:"cls"`
	INP  interface{} `json:"inp"`
	TTFB interface{} `json:"ttfb"`
	URL  string      `json:"url"`
	UA   string      `json:"ua"`
}

func legacyRUMNumber(v interface{}) interface{} {
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return nil
		}
		return math.Round(n*1000) / 1000
	case json.Number:
		f, err := n.Float64()
		if err != nil {
			return nil
		}
		return math.Round(f*1000) / 1000
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
			return math.Round(f*1000) / 1000
		}
	}
	return nil
}

func legacyTruncateBytes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max]
}

func appendLegacyRUMLog(path string, rec legacyRUMRecord) {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	if st, err := os.Stat(path); err == nil && st.Size() > 8*1024*1024 {
		_ = os.Rename(path, path+".1")
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(raw, '\n'))
}

// RUM receives Core Web Vitals beacons from the public frontend (sendBeacon).
// It never stores cookies or IPs (IP only feeds the rate limiter) and always
// answers 204 so telemetry can never affect a visitor's page.
func (h *LegacyFrontHandler) RUM(c *gin.Context) {
	c.Header("Content-Type", "application/json; charset=utf-8")
	c.Header("Cache-Control", "no-store")
	if c.Request.Method != http.MethodPost {
		c.Status(http.StatusNoContent)
		return
	}
	if !h.rateLimitFailOpen(c, "rum:"+c.ClientIP(), 30, 60, 1) {
		c.Status(http.StatusNoContent)
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 2049))
	if err != nil || len(body) > 2048 {
		c.Status(http.StatusNoContent)
		return
	}
	var m map[string]interface{}
	if err := json.Unmarshal(body, &m); err != nil || m["m"] != "cwv" {
		c.Status(http.StatusNoContent)
		return
	}
	rec := legacyRUMRecord{
		TS:   time.Now().Format(time.RFC3339),
		LCP:  legacyRUMNumber(m["lcp"]),
		CLS:  legacyRUMNumber(m["cls"]),
		INP:  legacyRUMNumber(m["inp"]),
		TTFB: legacyRUMNumber(m["ttfb"]),
		URL:  legacyTruncateBytes(legacyStringValue(m["url"]), 200),
		UA:   legacyTruncateBytes(c.Request.UserAgent(), 120),
	}
	appendLegacyRUMLog(h.rumLog, rec)
	c.Status(http.StatusNoContent)
}

func legacyStringValue(v interface{}) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

// legacyDecodeDisplayURL mirrors PHP stats.php displayUrl(): plain http(s)
// URLs pass through; legacy base64-encoded targets are decoded only when the
// encoding is canonical and yields a valid URL.
func legacyDecodeDisplayURL(value string) string {
	if homeSitemapBase.MatchString(value) {
		return value
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		decoded, err := enc.DecodeString(value)
		if err != nil {
			continue
		}
		if base64.StdEncoding.EncodeToString(decoded) == value || base64.RawStdEncoding.EncodeToString(decoded) == strings.TrimRight(value, "=") {
			s := string(decoded)
			if u, perr := url.Parse(s); perr == nil && u.Scheme != "" && u.Host != "" {
				return s
			}
		}
	}
	return value
}

func legacyRedactURL(value string) string {
	u, err := url.Parse(legacyDecodeDisplayURL(value))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "[invalid URL]"
	}
	out := strings.ToLower(u.Scheme) + "://"
	if u.User != nil {
		out += "[redacted]@"
	}
	out += u.Hostname()
	if p := u.Port(); p != "" {
		out += ":" + p
	}
	if u.Path != "" {
		out += u.Path
	} else {
		out += "/"
	}
	if u.RawQuery != "" {
		out += "?[redacted]"
	}
	if u.Fragment != "" {
		out += "#[redacted]"
	}
	return out
}

// Stats is the optional token-protected operations page (the old stats.php).
// Disabled by default; enabling without a token still returns 404 so the page
// can never be served unauthenticated.
func (h *LegacyFrontHandler) Stats(c *gin.Context) {
	if !h.stats.Enabled {
		c.String(http.StatusNotFound, "Not Found")
		return
	}
	token := strings.TrimSpace(h.stats.Token)
	if token == "" {
		c.String(http.StatusNotFound, "Not Found")
		return
	}
	provided := strings.TrimSpace(c.GetHeader("X-Stats-Token"))
	if provided == "" {
		if m := statsAuthBearer.FindStringSubmatch(strings.TrimSpace(c.GetHeader("Authorization"))); len(m) == 2 {
			provided = strings.TrimSpace(m[1])
		}
	}
	if provided == "" || !subtleCompare(token, provided) {
		c.String(http.StatusNotFound, "Not Found")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("X-Robots-Tag", "noindex, nofollow")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "no-referrer")
	base := strings.TrimRight(strings.TrimSpace(h.baseURL), "/")
	if base == "" {
		if cfg := config.Get(); cfg != nil {
			base = strings.TrimRight(strings.TrimSpace(cfg.Public.BaseURL), "/")
		}
	}
	if base == "" || !homeSitemapBase.MatchString(base) {
		c.String(http.StatusInternalServerError, "统计服务缺少 public_base_url 配置")
		return
	}
	db := h.pdb()
	if db == nil {
		c.String(http.StatusInternalServerError, "统计服务暂时不可用")
		return
	}
	type linkRow struct {
		UID       string
		LongURL   string `gorm:"column:longurl"`
		Clicks    uint64
		CreatedAt time.Time
	}
	var totalLinks, totalClicks int64
	if err := db.Table("wjoy_log").Count(&totalLinks).Error; err != nil {
		c.String(http.StatusInternalServerError, "统计服务暂时不可用")
		return
	}
	_ = db.Table("wjoy_log").Select("COALESCE(SUM(clicks),0)").Scan(&totalClicks)
	var top, recent []linkRow
	_ = db.Table("wjoy_log").Select("uid, longurl, clicks, created_at").Order("clicks DESC").Limit(10).Scan(&top).Error
	_ = db.Table("wjoy_log").Select("uid, longurl, clicks, created_at").Order("created_at DESC").Limit(20).Scan(&recent).Error

	baseSlash := base + "/"
	renderRows := func(rows []linkRow) string {
		if len(rows) == 0 {
			return `<tr><td colspan="4" class="empty">暂无数据</td></tr>`
		}
		var b strings.Builder
		for _, r := range rows {
			href := legacyHTMLEscape(baseSlash + r.UID)
			b.WriteString(`<tr><td class="code"><a href="` + href + `" target="_blank" rel="noopener noreferrer">` + legacyHTMLEscape(r.UID) + `</a></td><td class="url">` + legacyHTMLEscape(legacyRedactURL(r.LongURL)) + `</td><td class="number">` + strconv.FormatUint(r.Clicks, 10) + `</td><td class="date">` + legacyHTMLEscape(legacyFormatTime(r.CreatedAt)) + `</td></tr>`)
		}
		return b.String()
	}
	page := `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex,nofollow">
<title>短链统计 - dwz-shorturl</title>
<link rel="stylesheet" href="./assets/tokens.min.css">
<link rel="stylesheet" href="./assets/stats.min.css">
</head>
<body>
<div class="shell">
  <header class="topbar">
    <a class="brand" href="index.html"><span class="brand-mark" aria-hidden="true">↗</span><span>短网址</span></a>
    <span>运营统计</span>
  </header>
  <main>
    <p class="eyebrow">PRIVATE ANALYTICS</p>
    <h1>短链统计</h1>
    <p class="intro">查看短链规模、累计点击和近期创建情况。目标网址中的查询参数已隐藏。</p>
    <div class="cards" aria-label="统计摘要">
      <div class="card"><div class="metric">` + strconv.FormatInt(totalLinks, 10) + `</div><div class="metric-label">短链总数</div></div>
      <div class="card"><div class="metric">` + strconv.FormatInt(totalClicks, 10) + `</div><div class="metric-label">累计点击</div></div>
    </div>
    <section class="section" aria-labelledby="top-title">
      <h2 id="top-title">热门短链（点击 Top 10）</h2>
      <div class="table-wrap" tabindex="0" role="region" aria-labelledby="top-title">
        <table>
          <caption>点击量最高的十条短链</caption>
          <thead><tr><th scope="col">短链</th><th scope="col">目标地址（查询参数已隐藏）</th><th scope="col" class="number">点击</th><th scope="col">创建时间</th></tr></thead>
          <tbody>` + renderRows(top) + `</tbody>
        </table>
      </div>
    </section>
    <section class="section" aria-labelledby="recent-title">
      <h2 id="recent-title">最近创建（20 条）</h2>
      <div class="table-wrap" tabindex="0" role="region" aria-labelledby="recent-title">
        <table>
          <caption>最近创建的二十条短链</caption>
          <thead><tr><th scope="col">短链</th><th scope="col">目标地址（查询参数已隐藏）</th><th scope="col" class="number">点击</th><th scope="col">创建时间</th></tr></thead>
          <tbody>` + renderRows(recent) + `</tbody>
        </table>
      </div>
    </section>
  </main>
  <a class="back" href="index.html">← 返回生成页</a>
</div>
</body>
</html>`
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(page))
}
