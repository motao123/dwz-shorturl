package service

import (
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"

	"gorm.io/gorm"
)

type OverviewResult struct {
	TotalUrls   int64   `json:"total_urls"`
	TotalClicks int64   `json:"total_clicks"`
	TodayNew    int64   `json:"today_new"`
	TodayClicks int64   `json:"today_clicks"`
	ActiveRate  float64 `json:"active_rate"`
}

type TrendPoint struct {
	Label  string `json:"label"`
	Clicks int64  `json:"clicks"`
	// NewURLs counts short links created inside the same time bucket. It is
	// only filled by Trend (other aggregations leave it at zero) and is
	// omitted from JSON when absent so existing consumers are unaffected.
	NewURLs int64 `json:"new_urls,omitempty"`
}

// LinkStatsResult is per-link click analytics for the admin console.
type LinkStatsResult struct {
	UID           string       `json:"uid"`
	Total         int64        `json:"total"`
	Trend         []TrendPoint `json:"trend"`
	Referrers     []TrendPoint `json:"referrers"`
	ReferrerTypes []TrendPoint `json:"referrer_types"`
	Devices       []TrendPoint `json:"devices"`
	Browsers      []TrendPoint `json:"browsers"`
	Countries     []TrendPoint `json:"countries"`
	Provinces     []TrendPoint `json:"provinces"`
	Cities        []TrendPoint `json:"cities"`
}

// SharedLinkStatsResult is the sanitised public projection served on a link's
// read-only statistics share page (v1.31). It carries no owner / workspace /
// raw referer / IP data.
type SharedLinkStatsResult struct {
	UID           string       `json:"uid"`
	Title         string       `json:"title"`
	ShortURL      string       `json:"short_url"`
	Total         int64        `json:"total"`
	Trend         []TrendPoint `json:"trend"`
	Countries     []TrendPoint `json:"countries"`
	Provinces     []TrendPoint `json:"provinces"`
	Cities        []TrendPoint `json:"cities"`
	Devices       []TrendPoint `json:"devices"`
	Browsers      []TrendPoint `json:"browsers"`
	ReferrerTypes []TrendPoint `json:"referrer_types"`
	UpdatedAt     time.Time    `json:"updated_at"`
}

// UTMStatRow is one dimension value (e.g. utm_source=wechat) in the UTM
// attribution report (v1.39). Values are keyed by currency so amounts in
// different currencies are never summed together.
type UTMStatRow struct {
	Label       string             `json:"label"`
	Clicks      int64              `json:"clicks"`
	Conversions int64              `json:"conversions"`
	Values      map[string]float64 `json:"values,omitempty"`
}

// UTMStatsResult is the admin UTM attribution report (v1.39): clicks are taken
// from click_logs.utm_* snapshots and conversions are joined through
// conversions.click_id = click_logs.click_id. Historical clicks without UTM
// values are reported under 未标记 and are never backfilled.
type UTMStatsResult struct {
	TotalClicks      int64        `json:"total_clicks"`
	TaggedClicks     int64        `json:"tagged_clicks"`
	UntaggedClicks   int64        `json:"untagged_clicks"`
	TotalConversions int64        `json:"total_conversions"`
	Sources          []UTMStatRow `json:"sources"`
	Mediums          []UTMStatRow `json:"mediums"`
	Campaigns        []UTMStatRow `json:"campaigns"`
	Terms            []UTMStatRow `json:"terms"`
	Contents         []UTMStatRow `json:"contents"`
}

type StatsService interface {
	Overview() (*OverviewResult, error)
	Trend(granularity string, dateFrom, dateTo *time.Time) ([]TrendPoint, error)
	TopN(n int, dateFrom, dateTo *time.Time) ([]model.ShortUrl, error)
	Recent(n int) ([]model.ShortUrl, error)
	LinkStats(shortURLID uint64) (*LinkStatsResult, error)
	// Countries returns the top traffic-source countries across all links.
	Countries(limit int) ([]TrendPoint, error)
	// Provinces / Cities return the top Chinese province / city sources across
	// all links (GeoIP, 30-day window, v1.31).
	Provinces(limit int) ([]TrendPoint, error)
	Cities(limit int) ([]TrendPoint, error)
	// SharedLinkStats resolves a public stats share token to the sanitised
	// statistics of that link (v1.31). gorm.ErrRecordNotFound when unknown.
	SharedLinkStats(token string) (*SharedLinkStatsResult, error)
	// ReferrerTypes returns the global referrer-type breakdown.
	ReferrerTypes(limit int) ([]TrendPoint, error)
	// UTMStats aggregates clicks and conversion attribution by the UTM snapshot
	// captured on each click (v1.39). dateFrom/dateTo are optional; the caller
	// may pass nil to include all stored click history.
	UTMStats(dateFrom, dateTo *time.Time, limit int) (*UTMStatsResult, error)
	// Clicks returns a paginated list of human (non-bot) click records for the
	// current workspace, optionally filtered by link uid / id and date range.
	Clicks(filter ClickFilter) ([]ClickRecord, int64, error)
	// WithWorkspace returns a tenant-scoped view of the stats service.
	WithWorkspace(workspaceID uint64) StatsService
}

// ClickFilter narrows the click-log listing used by the public analytics API.
type ClickFilter struct {
	UID      string
	LinkID   uint64
	DateFrom *time.Time
	DateTo   *time.Time
	Page     int
	PerPage  int
}

// ClickRecord is the sanitised public projection of one click_logs row. Only
// non-bot rows are ever returned; the stored IP already follows the configured
// analytics.ip_storage_mode policy (truncate / hash / none).
type ClickRecord struct {
	ID         uint64    `json:"id"`
	ShortURLID uint64    `json:"short_url_id"`
	UID        string    `json:"uid"`
	ShortURL   string    `json:"short_url"`
	ClickedAt  time.Time `json:"clicked_at"`
	IP         string    `json:"ip"`
	UserAgent  string    `json:"user_agent"`
	Referer    string    `json:"referer"`
	Country    string    `json:"country"`
	Province   string    `json:"province,omitempty"`
	City       string    `json:"city,omitempty"`
}

type statsService struct {
	shortUrlRepo repository.ShortUrlRepo
	db           *gorm.DB
	workspaceID  uint64
}

// WithWorkspace returns a shallow copy scoped to one workspace.
func (s *statsService) WithWorkspace(workspaceID uint64) StatsService {
	cp := *s
	cp.workspaceID = workspaceID
	return &cp
}

// workspaceClickLogs returns the click_logs base query restricted to the
// workspace's links when the service is scoped.
func (s *statsService) workspaceClickLogs() *gorm.DB {
	q := s.db.Model(&model.ClickLog{}).Where("is_bot = 0")
	if s.workspaceID > 0 {
		q = q.Where("short_url_id IN (?)", s.db.Model(&model.ShortUrl{}).Select("id").Where("workspace_id = ?", s.workspaceID))
	}
	return q
}

func NewStatsService(shortUrlRepo repository.ShortUrlRepo, db *gorm.DB) StatsService {
	return &statsService{shortUrlRepo: shortUrlRepo, db: db}
}

func (s *statsService) Overview() (*OverviewResult, error) {
	if s.workspaceID > 0 {
		return s.scopedOverview()
	}
	totalUrls, err := s.shortUrlRepo.Count()
	if err != nil {
		return nil, err
	}

	todayNew, err := s.shortUrlRepo.CountToday()
	if err != nil {
		return nil, err
	}

	// Total clicks across all short URLs
	var totalClicks int64
	err = s.db.Model(&model.ShortUrl{}).Select("COALESCE(SUM(clicks), 0)").Scan(&totalClicks).Error
	if err != nil {
		return nil, err
	}

	// Count today's clicks from click_logs
	var todayClicks int64
	today := time.Now().Format("2006-01-02")
	err = s.db.Model(&model.ClickLog{}).Where("is_bot = 0").
		Where("DATE(created_at) = ?", today).
		Count(&todayClicks).Error
	if err != nil {
		return nil, err
	}

	// Active rate: percentage of URLs with clicks > 0
	var activeCount int64
	err = s.db.Model(&model.ShortUrl{}).Where("clicks > 0").Count(&activeCount).Error
	if err != nil {
		return nil, err
	}

	var activeRate float64
	if totalUrls > 0 {
		activeRate = float64(activeCount) / float64(totalUrls) * 100
	}

	return &OverviewResult{
		TotalUrls:   totalUrls,
		TotalClicks: totalClicks,
		TodayNew:    todayNew,
		TodayClicks: todayClicks,
		ActiveRate:  activeRate,
	}, nil
}

// scopedOverview aggregates only the current workspace's links and clicks.
func (s *statsService) scopedOverview() (*OverviewResult, error) {
	ws := s.workspaceID
	var totalUrls, todayNew, totalClicks, todayClicks, activeCount int64
	if err := s.db.Model(&model.ShortUrl{}).Where("workspace_id = ?", ws).Count(&totalUrls).Error; err != nil {
		return nil, err
	}
	today := time.Now().Format("2006-01-02")
	if err := s.db.Model(&model.ShortUrl{}).
		Where("workspace_id = ? AND DATE(created_at) = ?", ws, today).
		Count(&todayNew).Error; err != nil {
		return nil, err
	}
	if err := s.db.Model(&model.ShortUrl{}).Where("workspace_id = ?", ws).
		Select("COALESCE(SUM(clicks), 0)").Scan(&totalClicks).Error; err != nil {
		return nil, err
	}
	if err := s.workspaceClickLogs().Where("DATE(created_at) = ?", today).Count(&todayClicks).Error; err != nil {
		return nil, err
	}
	if err := s.db.Model(&model.ShortUrl{}).Where("workspace_id = ? AND clicks > 0", ws).Count(&activeCount).Error; err != nil {
		return nil, err
	}
	var activeRate float64
	if totalUrls > 0 {
		activeRate = float64(activeCount) / float64(totalUrls) * 100
	}
	return &OverviewResult{
		TotalUrls:   totalUrls,
		TotalClicks: totalClicks,
		TodayNew:    todayNew,
		TodayClicks: todayClicks,
		ActiveRate:  activeRate,
	}, nil
}

func (s *statsService) Trend(granularity string, dateFrom, dateTo *time.Time) ([]TrendPoint, error) {
	results := make([]TrendPoint, 0)

	var format string
	switch granularity {
	case "hour":
		format = "%Y-%m-%d %H:00"
	case "month":
		format = "%Y-%m"
	default:
		format = "%Y-%m-%d"
	}

	type row struct {
		Date   string
		Clicks int64
	}
	var rows []row

	clickQuery := s.workspaceClickLogs()
	if dateFrom != nil {
		clickQuery = clickQuery.Where("created_at >= ?", *dateFrom)
	}
	if dateTo != nil {
		clickQuery = clickQuery.Where("created_at <= ?", *dateTo)
	}
	if err := clickQuery.
		Select("DATE_FORMAT(created_at, ?) as date, COUNT(*) as clicks", format).
		Group("date").
		Order("date ASC").
		Scan(&rows).Error; err != nil {
		return results, err
	}

	// New short links created inside the same buckets. Merged into the click
	// series so the dashboard can plot both on the same x-axis.
	type bucketRow struct {
		Date    string
		NewURLs int64
	}
	var bucketRows []bucketRow

	newQuery := s.db.Model(&model.ShortUrl{})
	if s.workspaceID > 0 {
		newQuery = newQuery.Where("workspace_id = ?", s.workspaceID)
	}
	if dateFrom != nil {
		newQuery = newQuery.Where("created_at >= ?", *dateFrom)
	}
	if dateTo != nil {
		newQuery = newQuery.Where("created_at <= ?", *dateTo)
	}
	if err := newQuery.
		Select("DATE_FORMAT(created_at, ?) as date, COUNT(*) as new_urls", format).
		Group("date").
		Scan(&bucketRows).Error; err != nil {
		return results, err
	}

	newByLabel := make(map[string]int64, len(bucketRows))
	for _, r := range bucketRows {
		newByLabel[r.Date] = r.NewURLs
	}

	// Preserve every bucket that has either clicks or new links, ordered by
	// time. Click buckets are already ascending; merge the remainder.
	seen := make(map[string]bool, len(rows)+len(bucketRows))
	for _, r := range rows {
		seen[r.Date] = true
		results = append(results, TrendPoint{
			Label:   r.Date,
			Clicks:  r.Clicks,
			NewURLs: newByLabel[r.Date],
		})
	}
	missing := make([]string, 0)
	for _, r := range bucketRows {
		if !seen[r.Date] {
			missing = append(missing, r.Date)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		for _, label := range missing {
			results = append(results, TrendPoint{Label: label, NewURLs: newByLabel[label]})
		}
		sort.Slice(results, func(i, j int) bool { return results[i].Label < results[j].Label })
	}

	return results, nil
}

func (s *statsService) TopN(n int, dateFrom, dateTo *time.Time) ([]model.ShortUrl, error) {
	if n <= 0 || n > 100 {
		n = 10
	}
	if s.workspaceID > 0 {
		urls, err := s.scopedTopN(n, dateFrom, dateTo)
		if err != nil {
			return nil, err
		}
		s.fillAddresses(urls)
		return urls, nil
	}
	urls, err := s.shortUrlRepo.FindTopN(n, dateFrom, dateTo)
	if err != nil {
		return nil, err
	}
	s.fillAddresses(urls)
	return urls, nil
}

func (s *statsService) scopedTopN(n int, dateFrom, dateTo *time.Time) ([]model.ShortUrl, error) {
	var urls []model.ShortUrl
	ws := s.workspaceID
	if dateFrom != nil || dateTo != nil {
		logQuery := s.db.Model(&model.ClickLog{}).Where("is_bot = 0").Select("short_url_id, COUNT(*) AS clicks")
		if dateFrom != nil {
			logQuery = logQuery.Where("created_at >= ?", *dateFrom)
		}
		if dateTo != nil {
			logQuery = logQuery.Where("created_at <= ?", *dateTo)
		}
		logQuery = logQuery.Group("short_url_id")
		err := s.db.Model(&model.ShortUrl{}).
			Joins("JOIN (?) AS lc ON lc.short_url_id = short_urls.id", logQuery).
			Where("short_urls.workspace_id = ?", ws).
			Select("short_urls.*, lc.clicks AS clicks").
			Order("lc.clicks DESC").Limit(n).Find(&urls).Error
		return urls, err
	}
	err := s.db.Model(&model.ShortUrl{}).Where("workspace_id = ?", ws).
		Order("clicks DESC").Limit(n).Find(&urls).Error
	return urls, err
}

func (s *statsService) Recent(n int) ([]model.ShortUrl, error) {
	if n <= 0 || n > 100 {
		n = 20
	}
	if s.workspaceID > 0 {
		var urls []model.ShortUrl
		if err := s.db.Model(&model.ShortUrl{}).Where("workspace_id = ?", s.workspaceID).
			Order("created_at DESC").Limit(n).Find(&urls).Error; err != nil {
			return nil, err
		}
		s.fillAddresses(urls)
		return urls, nil
	}
	urls, err := s.shortUrlRepo.FindRecent(n)
	if err != nil {
		return nil, err
	}
	s.fillAddresses(urls)
	return urls, nil
}

// fillAddresses gives dashboard rows the same absolute short_url the list
// endpoints return, so the stats view can link out without inventing a host (#30).
func (s *statsService) fillAddresses(urls []model.ShortUrl) {
	if len(urls) == 0 {
		return
	}
	var domains []model.Domain
	if err := s.db.Find(&domains).Error; err != nil {
		return
	}
	applyShortURLs(urls, domainsFromList(domains), config.Get().Public.BaseURL)
}

// LinkStats returns per-link click analytics (total, 7-day trend, top referrers).
func (s *statsService) LinkStats(shortURLID uint64) (*LinkStatsResult, error) {
	record, err := s.shortUrlRepo.FindByID(shortURLID)
	if err != nil {
		return nil, err
	}
	if s.workspaceID > 0 && record.WorkspaceID != s.workspaceID {
		return nil, gorm.ErrRecordNotFound
	}
	res := &LinkStatsResult{UID: record.UID}

	if err := s.db.Model(&model.ClickLog{}).Where("short_url_id = ? AND is_bot = 0", record.ID).Count(&res.Total).Error; err != nil {
		return nil, err
	}

	since := time.Now().AddDate(0, 0, -6).Format("2006-01-02")
	type row struct {
		Date   string
		Clicks int64
	}
	var trendRows []row
	if err := s.db.Model(&model.ClickLog{}).
		Select("DATE(created_at) as date, COUNT(*) as clicks").
		Where("short_url_id = ? AND created_at >= ? AND is_bot = 0", record.ID, since).
		Group("date").
		Order("date ASC").
		Scan(&trendRows).Error; err != nil {
		return nil, err
	}
	for _, r := range trendRows {
		res.Trend = append(res.Trend, TrendPoint{Label: r.Date, Clicks: r.Clicks})
	}

	var refRows []row
	if err := s.db.Model(&model.ClickLog{}).
		Select("referer as date, COUNT(*) as clicks").
		Where("short_url_id = ? AND is_bot = 0", record.ID).
		Group("referer").
		Order("clicks DESC").
		Limit(10).
		Scan(&refRows).Error; err != nil {
		return nil, err
	}
	for _, r := range refRows {
		res.Referrers = append(res.Referrers, TrendPoint{Label: r.Date, Clicks: r.Clicks})
	}

	// Referrer type breakdown (search / social / direct / other) from the
	// referer column, classified in memory.
	var refs []string
	if err := s.db.Model(&model.ClickLog{}).
		Where("short_url_id = ? AND is_bot = 0", record.ID).
		Pluck("referer", &refs).Error; err != nil {
		return nil, err
	}
	refTypes := map[string]int64{}
	for _, ref := range refs {
		refTypes[pkg.ClassifyReferer(ref)]++
	}
	for t, count := range refTypes {
		res.ReferrerTypes = append(res.ReferrerTypes, TrendPoint{Label: t, Clicks: count})
	}
	sort.Slice(res.ReferrerTypes, func(i, j int) bool { return res.ReferrerTypes[i].Clicks > res.ReferrerTypes[j].Clicks })

	// Device breakdown from user_agent (TEXT column, Pluck into []string).
	var uas []string
	if err := s.db.Model(&model.ClickLog{}).
		Where("short_url_id = ? AND is_bot = 0", record.ID).
		Pluck("user_agent", &uas).Error; err != nil {
		return nil, err
	}
	devices := map[string]int64{}
	browsers := map[string]int64{}
	for _, ua := range uas {
		devices[classifyDevice(ua)]++
		browsers[classifyBrowser(ua)]++
	}
	for device, count := range devices {
		res.Devices = append(res.Devices, TrendPoint{Label: device, Clicks: count})
	}
	sort.Slice(res.Devices, func(i, j int) bool { return res.Devices[i].Clicks > res.Devices[j].Clicks })
	for browser, count := range browsers {
		res.Browsers = append(res.Browsers, TrendPoint{Label: browser, Clicks: count})
	}
	sort.Slice(res.Browsers, func(i, j int) bool { return res.Browsers[i].Clicks > res.Browsers[j].Clicks })

	// Country distribution (ISO alpha-2, from GeoIP resolution at click time).
	type countryRow struct {
		Country string
		Clicks  int64
	}
	var countryRows []countryRow
	if err := s.db.Model(&model.ClickLog{}).
		Select("country, COUNT(*) as clicks").
		Where("short_url_id = ? AND country <> '' AND is_bot = 0", record.ID).
		Group("country").
		Order("clicks DESC").
		Limit(12).
		Scan(&countryRows).Error; err != nil {
		return nil, err
	}
	for _, r := range countryRows {
		res.Countries = append(res.Countries, TrendPoint{Label: r.Country, Clicks: r.Clicks})
	}
	res.Provinces = s.linkRegionBreakdown(record.ID, "province", 12)
	res.Cities = s.linkRegionBreakdown(record.ID, "city", 12)

	return res, nil
}

// linkRegionBreakdown returns the province or city breakdown of one link.
func (s *statsService) linkRegionBreakdown(linkID uint64, column string, limit int) []TrendPoint {
	if column != "province" && column != "city" {
		return nil
	}
	type row struct {
		Label  string
		Clicks int64
	}
	var rows []row
	if err := s.db.Model(&model.ClickLog{}).
		Select(column+" AS label, COUNT(*) AS clicks").
		Where("short_url_id = ? AND is_bot = 0 AND "+column+" <> ''", linkID).
		Group(column).
		Order("clicks DESC").
		Limit(limit).
		Scan(&rows).Error; err != nil {
		return nil
	}
	out := make([]TrendPoint, 0, len(rows))
	for _, r := range rows {
		out = append(out, TrendPoint{Label: r.Label, Clicks: r.Clicks})
	}
	return out
}

// regionBreakdown returns the top province or city sources across the scoped
// workspace's links over the last 30 days.
func (s *statsService) regionBreakdown(column string, limit int) ([]TrendPoint, error) {
	if column != "province" && column != "city" {
		return []TrendPoint{}, errors.New("unsupported region column")
	}
	if limit <= 0 || limit > 50 {
		limit = 12
	}
	since := time.Now().AddDate(0, 0, -30)
	type row struct {
		Label  string
		Clicks int64
	}
	var rows []row
	if err := s.workspaceClickLogs().
		Select(column+" AS label, COUNT(*) AS clicks").
		Where("created_at >= ? AND "+column+" <> ''", since).
		Group(column).
		Order("clicks DESC").
		Limit(limit).
		Scan(&rows).Error; err != nil {
		return []TrendPoint{}, err
	}
	out := make([]TrendPoint, 0, len(rows))
	for _, r := range rows {
		out = append(out, TrendPoint{Label: r.Label, Clicks: r.Clicks})
	}
	return out, nil
}

// Provinces returns the top province sources across all links (30 days).
func (s *statsService) Provinces(limit int) ([]TrendPoint, error) {
	return s.regionBreakdown("province", limit)
}

// Cities returns the top city sources across all links (30 days).
func (s *statsService) Cities(limit int) ([]TrendPoint, error) {
	return s.regionBreakdown("city", limit)
}

// SharedLinkStats resolves a public stats share token (32 lowercase hex chars)
// to the sanitised statistics of the matching active link.
func (s *statsService) SharedLinkStats(token string) (*SharedLinkStatsResult, error) {
	token = strings.ToLower(strings.TrimSpace(token))
	if len(token) != 32 {
		return nil, gorm.ErrRecordNotFound
	}
	for _, c := range token {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return nil, gorm.ErrRecordNotFound
		}
	}
	var record model.ShortUrl
	if err := s.db.Where("public_stats_token = ? AND deleted_at IS NULL AND status = 1", token).
		Limit(1).Find(&record).Error; err != nil {
		return nil, err
	}
	if record.ID == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	scoped := s.WithWorkspace(record.WorkspaceID)
	ls, err := scoped.LinkStats(record.ID)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(record.Title)
	if title == "" {
		title = record.UID
	}
	shortURL := "/" + record.UID
	if cfg := config.Get(); cfg != nil && strings.TrimSpace(cfg.Public.BaseURL) != "" {
		shortURL = strings.TrimRight(cfg.Public.BaseURL, "/") + "/" + record.UID
	}
	return &SharedLinkStatsResult{
		UID:           record.UID,
		Title:         title,
		ShortURL:      shortURL,
		Total:         ls.Total,
		Trend:         ls.Trend,
		Countries:     ls.Countries,
		Provinces:     ls.Provinces,
		Cities:        ls.Cities,
		Devices:       ls.Devices,
		Browsers:      ls.Browsers,
		ReferrerTypes: ls.ReferrerTypes,
		UpdatedAt:     time.Now(),
	}, nil
}

// Countries returns the top traffic-source countries across all links, ranked
// by click count. A 30-day window keeps the aggregation bounded.
func (s *statsService) Countries(limit int) ([]TrendPoint, error) {
	if limit <= 0 || limit > 50 {
		limit = 12
	}
	since := time.Now().AddDate(0, 0, -30)
	type row struct {
		Country string
		Clicks  int64
	}
	var rows []row
	if err := s.workspaceClickLogs().
		Select("country, COUNT(*) as clicks").
		Where("created_at >= ? AND country <> ''", since).
		Group("country").
		Order("clicks DESC").
		Limit(limit).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]TrendPoint, 0, len(rows))
	for _, r := range rows {
		out = append(out, TrendPoint{Label: r.Country, Clicks: r.Clicks})
	}
	return out, nil
}

// ReferrerTypes returns the global referrer-type breakdown across all links.
func (s *statsService) ReferrerTypes(limit int) ([]TrendPoint, error) {
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	since := time.Now().AddDate(0, 0, -30)
	var refs []string
	if err := s.workspaceClickLogs().
		Where("created_at >= ?", since).
		Limit(50000).
		Pluck("referer", &refs).Error; err != nil {
		return nil, err
	}
	types := map[string]int64{}
	for _, ref := range refs {
		types[pkg.ClassifyReferer(ref)]++
	}
	out := make([]TrendPoint, 0, len(types))
	for t, c := range types {
		out = append(out, TrendPoint{Label: t, Clicks: c})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Clicks > out[j].Clicks })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// UTMStats aggregates human clicks and conversion attribution by the UTM
// snapshot stored on each click (v1.39). Click counts are grouped by
// click_logs; conversion counts/values are joined via click_id and grouped by
// conversion currency. Bot clicks are always excluded and workspaces never
// leak into each other.
func (s *statsService) UTMStats(dateFrom, dateTo *time.Time, limit int) (*UTMStatsResult, error) {
	if limit <= 0 {
		limit = 8
	}
	if limit > 50 {
		limit = 50
	}
	res := &UTMStatsResult{
		Sources:   []UTMStatRow{},
		Mediums:   []UTMStatRow{},
		Campaigns: []UTMStatRow{},
		Terms:     []UTMStatRow{},
		Contents:  []UTMStatRow{},
	}
	sourceAgg := map[string]*utmAggregate{}
	mediumAgg := map[string]*utmAggregate{}
	campaignAgg := map[string]*utmAggregate{}
	termAgg := map[string]*utmAggregate{}
	contentAgg := map[string]*utmAggregate{}

	type utmClickRow struct {
		UTMSource   string `gorm:"column:utm_source"`
		UTMMedium   string `gorm:"column:utm_medium"`
		UTMCampaign string `gorm:"column:utm_campaign"`
		UTMTerm     string `gorm:"column:utm_term"`
		UTMContent  string `gorm:"column:utm_content"`
		Clicks      int64  `gorm:"column:clicks"`
	}
	clickQuery := s.db.Table("click_logs AS cl").
		Select("cl.utm_source, cl.utm_medium, cl.utm_campaign, cl.utm_term, cl.utm_content, COUNT(*) AS clicks").
		Where("cl.is_bot = 0")
	if s.workspaceID > 0 {
		clickQuery = clickQuery.Where("cl.short_url_id IN (?)",
			s.db.Model(&model.ShortUrl{}).Select("id").Where("workspace_id = ?", s.workspaceID))
	}
	if dateFrom != nil {
		clickQuery = clickQuery.Where("cl.created_at >= ?", *dateFrom)
	}
	if dateTo != nil {
		clickQuery = clickQuery.Where("cl.created_at <= ?", *dateTo)
	}
	var clickRows []utmClickRow
	if err := clickQuery.
		Group("cl.utm_source, cl.utm_medium, cl.utm_campaign, cl.utm_term, cl.utm_content").
		Scan(&clickRows).Error; err != nil {
		return nil, err
	}
	for _, row := range clickRows {
		if row.Clicks <= 0 {
			continue
		}
		res.TotalClicks += row.Clicks
		utm := pkg.UTMParams{
			Source: row.UTMSource, Medium: row.UTMMedium, Campaign: row.UTMCampaign,
			Term: row.UTMTerm, Content: row.UTMContent,
		}
		if utm.HasAny() {
			res.TaggedClicks += row.Clicks
		} else {
			res.UntaggedClicks += row.Clicks
		}
		addUTMClick(sourceAgg, row.UTMSource, row.Clicks)
		addUTMClick(mediumAgg, row.UTMMedium, row.Clicks)
		addUTMClick(campaignAgg, row.UTMCampaign, row.Clicks)
		addUTMClick(termAgg, row.UTMTerm, row.Clicks)
		addUTMClick(contentAgg, row.UTMContent, row.Clicks)
	}

	type utmConversionRow struct {
		UTMSource   string  `gorm:"column:utm_source"`
		UTMMedium   string  `gorm:"column:utm_medium"`
		UTMCampaign string  `gorm:"column:utm_campaign"`
		UTMTerm     string  `gorm:"column:utm_term"`
		UTMContent  string  `gorm:"column:utm_content"`
		Currency    string  `gorm:"column:currency"`
		Conversions int64   `gorm:"column:conversions"`
		TotalValue  float64 `gorm:"column:total_value"`
	}
	convQuery := s.db.Table("conversions AS cv").
		Joins("JOIN click_logs AS cl ON cl.click_id = cv.click_id AND cl.is_bot = 0").
		Select("cl.utm_source, cl.utm_medium, cl.utm_campaign, cl.utm_term, cl.utm_content, " +
			"cv.currency AS currency, COUNT(*) AS conversions, COALESCE(SUM(cv.value), 0) AS total_value").
		Where("cv.click_id <> ''")
	if s.workspaceID > 0 {
		convQuery = convQuery.Where("cv.workspace_id = ?", s.workspaceID)
	}
	if dateFrom != nil {
		convQuery = convQuery.Where("cv.created_at >= ?", *dateFrom)
	}
	if dateTo != nil {
		convQuery = convQuery.Where("cv.created_at <= ?", *dateTo)
	}
	var convRows []utmConversionRow
	if err := convQuery.
		Group("cl.utm_source, cl.utm_medium, cl.utm_campaign, cl.utm_term, cl.utm_content, cv.currency").
		Scan(&convRows).Error; err != nil {
		return nil, err
	}
	for _, row := range convRows {
		if row.Conversions <= 0 {
			continue
		}
		res.TotalConversions += row.Conversions
		addUTMConversion(sourceAgg, row.UTMSource, row.Conversions, row.TotalValue, row.Currency)
		addUTMConversion(mediumAgg, row.UTMMedium, row.Conversions, row.TotalValue, row.Currency)
		addUTMConversion(campaignAgg, row.UTMCampaign, row.Conversions, row.TotalValue, row.Currency)
		addUTMConversion(termAgg, row.UTMTerm, row.Conversions, row.TotalValue, row.Currency)
		addUTMConversion(contentAgg, row.UTMContent, row.Conversions, row.TotalValue, row.Currency)
	}
	res.Sources = utmRows(sourceAgg, limit)
	res.Mediums = utmRows(mediumAgg, limit)
	res.Campaigns = utmRows(campaignAgg, limit)
	res.Terms = utmRows(termAgg, limit)
	res.Contents = utmRows(contentAgg, limit)
	return res, nil
}

const utmUntaggedLabel = "未标记"

type utmAggregate struct {
	clicks      int64
	conversions int64
	values      map[string]float64
}

func utmLabel(label string) string {
	label = strings.TrimSpace(label)
	if label == "" {
		return utmUntaggedLabel
	}
	return label
}

func addUTMClick(m map[string]*utmAggregate, label string, clicks int64) {
	key := utmLabel(label)
	agg := m[key]
	if agg == nil {
		agg = &utmAggregate{}
		m[key] = agg
	}
	agg.clicks += clicks
}

func addUTMConversion(m map[string]*utmAggregate, label string, conversions int64, value float64, currency string) {
	key := utmLabel(label)
	agg := m[key]
	if agg == nil {
		agg = &utmAggregate{}
		m[key] = agg
	}
	agg.conversions += conversions
	if agg.values == nil {
		agg.values = map[string]float64{}
	}
	agg.values[currency] += value
}

func utmRows(m map[string]*utmAggregate, limit int) []UTMStatRow {
	rows := make([]UTMStatRow, 0, len(m))
	for label, agg := range m {
		row := UTMStatRow{Label: label, Clicks: agg.clicks, Conversions: agg.conversions}
		if len(agg.values) > 0 {
			row.Values = make(map[string]float64, len(agg.values))
			for currency, value := range agg.values {
				row.Values[currency] = math.Round(value*100) / 100
			}
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Clicks != rows[j].Clicks {
			return rows[i].Clicks > rows[j].Clicks
		}
		if rows[i].Conversions != rows[j].Conversions {
			return rows[i].Conversions > rows[j].Conversions
		}
		return rows[i].Label < rows[j].Label
	})
	if len(rows) > limit {
		rows = rows[:limit]
	}
	return rows
}

// Clicks lists human click records for the scoped workspace (v1.20). Bot rows
// are always excluded so the public API agrees with every other analytics
// aggregation (all of which filter is_bot = 0).
func (s *statsService) Clicks(filter ClickFilter) ([]ClickRecord, int64, error) {
	page := filter.Page
	if page < 1 {
		page = 1
	}
	perPage := filter.PerPage
	if perPage <= 0 {
		perPage = 20
	}
	if perPage > 100 {
		perPage = 100
	}
	build := func() *gorm.DB {
		q := s.db.Table("click_logs AS cl").
			Joins("JOIN short_urls AS su ON su.id = cl.short_url_id").
			Where("cl.is_bot = 0")
		if s.workspaceID > 0 {
			q = q.Where("su.workspace_id = ?", s.workspaceID)
		}
		if filter.UID != "" {
			q = q.Where("su.uid = ?", filter.UID)
		}
		if filter.LinkID > 0 {
			q = q.Where("su.id = ?", filter.LinkID)
		}
		if filter.DateFrom != nil {
			q = q.Where("cl.created_at >= ?", *filter.DateFrom)
		}
		if filter.DateTo != nil {
			q = q.Where("cl.created_at <= ?", *filter.DateTo)
		}
		return q
	}
	var total int64
	if err := build().Count(&total).Error; err != nil {
		return nil, 0, err
	}
	type row struct {
		ID         uint64
		ShortURLID uint64
		UID        string
		CreatedAt  time.Time
		IP         string
		UserAgent  string
		Referer    string
		Country    string
		Province   string
		City       string
	}
	rows := make([]row, 0)
	if err := build().Select("cl.id AS id, cl.short_url_id AS short_url_id, su.uid AS uid, cl.created_at AS created_at, cl.ip AS ip, cl.user_agent AS user_agent, cl.referer AS referer, cl.country AS country, cl.province AS province, cl.city AS city").
		Order("cl.id DESC").
		Limit(perPage).Offset((page - 1) * perPage).
		Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]ClickRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, ClickRecord{
			ID:         r.ID,
			ShortURLID: r.ShortURLID,
			UID:        r.UID,
			ShortURL:   PublicShortURL(r.UID),
			ClickedAt:  r.CreatedAt,
			IP:         r.IP,
			UserAgent:  r.UserAgent,
			Referer:    r.Referer,
			Country:    r.Country,
			Province:   r.Province,
			City:       r.City,
		})
	}
	return out, total, nil
}
