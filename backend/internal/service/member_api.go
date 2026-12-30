package service

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

var ErrMemberLinkNotFound = errors.New("member link not found")
var ErrEmailNotVerified = errors.New("邮箱未验证")

// ErrInvalidOverviewRange marks invalid from/to query parameters on the member
// data center overview (v1.26); handlers map it to HTTP 400.
var ErrInvalidOverviewRange = errors.New("统计区间不合法")

// MemberLinkStat is the per-link click analytics for a member's own short link.
type MemberLinkStat struct {
	UID           string             `json:"uid"`
	Total         int64              `json:"total"`
	Trend         []MemberTrendPoint `json:"trend"`
	Referrers     []MemberReferrer   `json:"referrers"`
	ReferrerTypes []MemberDevice     `json:"referrer_types"`
	Devices       []MemberDevice     `json:"devices"`
	Browsers      []MemberDevice     `json:"browsers"`
	Countries     []MemberDevice     `json:"countries"`
}

type MemberTrendPoint struct {
	Date   string `json:"date"`
	Clicks int64  `json:"clicks"`
}

type MemberReferrer struct {
	Referrer string `json:"referrer"`
	Count    int64  `json:"count"`
}

type MemberDevice struct {
	Device string `json:"device"`
	Count  int64  `json:"count"`
}

// MemberTopLink is one row of the member data center's top-links ranking.
type MemberTopLink struct {
	UID      string `json:"uid"`
	Title    string `json:"title"`
	ShortURL string `json:"short_url"`
	Clicks   int64  `json:"clicks"`
}

// MemberOverview aggregates the member's own click analytics across all of
// their links: daily trend, top links, referrer types, devices and countries.
type MemberOverview struct {
	Days         int    `json:"days"`
	From         string `json:"from"`
	To           string `json:"to"`
	TotalLinks   int64  `json:"total_links"`
	TotalClicks  int64  `json:"total_clicks"`
	PeriodClicks int64  `json:"period_clicks"`
	// PreviousClicks is the click count of the equally long period directly
	// before [From, To]; ChangePercent is nil when that period had no clicks
	// (showing "+100%" from zero is misleading), otherwise rounded to 0.1.
	PreviousClicks int64              `json:"previous_clicks"`
	ChangePercent  *float64           `json:"change_percent"`
	Trend          []MemberTrendPoint `json:"trend"`
	Top            []MemberTopLink    `json:"top"`
	ReferrerTypes  []MemberDevice     `json:"referrer_types"`
	Devices        []MemberDevice     `json:"devices"`
	Browsers       []MemberDevice     `json:"browsers"`
	Countries      []MemberDevice     `json:"countries"`
}

type MemberApiService interface {
	ListLinks(memberID uint64, page, perPage int, keyword, status, group string, tagIDs []uint64) ([]model.ShortUrl, int64, error)
	CreateLink(memberID uint64, url, title, custom string, expireDays int, ip, password string, domainID *uint64, group ...string) (*model.ShortUrl, error)
	CreateLinkWithOptions(memberID uint64, url, title, custom string, expireDays int, ip, password string, domainID *uint64, options LinkOptions, group ...string) (*model.ShortUrl, error)
	// BatchOperate applies group / delete / renew to a set of the member's own
	// links (action = "group" | "delete" | "renew").
	BatchOperate(memberID uint64, ids []uint64, action, groupName string, expireDays int) (int64, error)
	// ClaimLinks transfers ownership of guest-created links to the logged-in
	// member. Each item must carry the one-time claim token issued at creation;
	// the public uid alone is never sufficient.
	ClaimLinks(memberID uint64, items []MemberClaimItem) (*MemberClaimResult, error)
	BatchCreateLinks(memberID uint64, urls []string, ip string) ([]MemberBatchResult, error)
	DeleteLink(memberID, linkID uint64) error
	Me(memberID uint64) (*model.Member, error)
	GetLinkStats(memberID uint64, uid string) (*MemberLinkStat, error)
	UpdateLinkExpiry(memberID, linkID uint64, expireDays int) (*model.ShortUrl, error)
	// UpdateLink edits the member's own link. The optional LinkUpdateOptions
	// carries the v1.19/v1.21 growth fields (forward_query / Open Graph /
	// conv_track) with three-state Set flags, mirroring the admin edit path.
	UpdateLink(memberID, linkID uint64, longURL string, title *string, expireDays *int, password *string, opts ...LinkUpdateOptions) (*model.ShortUrl, error)
	// GetOwnedLink returns a link only when it belongs to the member (used by
	// the member-scoped conditional redirect rule endpoints, v1.24).
	GetOwnedLink(memberID, linkID uint64) (*model.ShortUrl, error)
	Summary(memberID uint64) (*MemberSummary, error)
	Overview(memberID uint64, days int) (*MemberOverview, error)
	// OverviewRange is Overview with an optional inclusive [from, to] date
	// range (YYYY-MM-DD, max 366 days). When from/to are empty it behaves
	// exactly like Overview(days).
	OverviewRange(memberID uint64, days int, from, to string) (*MemberOverview, error)
	ExportLinks(memberID uint64) ([]byte, error)
	// ExportLinkQRCodes renders a zip of PNG QR codes for the member's own links.
	ExportLinkQRCodes(memberID uint64, ids []uint64, style pkg.QRCodeStyle) ([]byte, error)
	RenewExpiring(memberID uint64, expireDays int) (int64, *PublicSyncError, error)
	FetchTitle(url string) (string, error)
	ImportLinks(memberID uint64, content string, ip string) (*MemberImportResult, error)
	// PreviewImportLinks validates the same CSV payload as ImportLinks without
	// writing anything (v1.25 member import wizard step 2).
	PreviewImportLinks(memberID uint64, content string, ip string) (*MemberImportPreviewResult, error)
	RequestPasswordReset(email string) error
	ResetPassword(token, password string) error
	SendVerification(email string) error
	VerifyEmail(token string) error
	// BatchMaxURLs is the effective per-request cap for the bulk endpoints,
	// resolved from the batch.max_urls runtime switch so the member console and
	// the admin/public paths enforce the same number (#50/#63).
	BatchMaxURLs() int
	// v1.40 member-side tags: list the default workspace's tag pool, create new
	// tags, and batch add/remove tags on the member's own links.
	ListTags() ([]model.Tag, error)
	CreateTag(name, color string) (*model.Tag, error)
	BatchTagLinks(memberID uint64, ids, addTagIDs, removeTagIDs []uint64) (*BatchTagResult, error)
}

// MemberSummary is the member console overview dashboard.
type MemberSummary struct {
	TotalLinks  int64 `json:"total_links"`
	TotalClicks int64 `json:"total_clicks"`
	MonthNew    int64 `json:"month_new"`
	// BatchMaxUrls is the effective per-request batch cap (batch.max_urls), so
	// the console stops hard-coding 100 in its own validation (#50/#63).
	BatchMaxUrls int `json:"batch_max_urls"`
	// ExpiringSoon counts active links expiring within 7 days, surfaced as a
	// renewal reminder on the overview.
	ExpiringSoon int64 `json:"expiring_soon"`
}

// MemberBatchResult is one row of a batch create result.
type MemberBatchResult struct {
	URL      string `json:"url"`
	UID      string `json:"uid"`
	ShortURL string `json:"short_url"`
	Error    string `json:"error,omitempty"`
}

// MemberImportMaxRows is the fallback bound for one import call. The effective
// bound is batch.max_urls (see BatchMaxURLs), so an operator who raises the cap
// gets it on every bulk path instead of only on some (#50/#63). When the input
// exceeds the cap the extra rows are skipped and Truncated is set so the caller
// can warn the user instead of silently assuming everything was imported.
const MemberImportMaxRows = 100

// MemberClaimItem is one claim attempt: the public short code plus the
// one-time secret returned when that guest link was created.
type MemberClaimItem struct {
	UID        string `json:"uid"`
	ClaimToken string `json:"claim_token"`
}

// MemberClaimResult reports the outcome of claiming guest-created short links.
type MemberClaimResult struct {
	Claimed []string `json:"claimed"`
	Skipped []string `json:"skipped"`
	Failed  []string `json:"failed"`
}

type MemberImportResult struct {
	Items     []MemberBatchResult `json:"items"`
	TotalRows int                 `json:"total_rows"`
	Processed int                 `json:"processed"`
	Truncated bool                `json:"truncated"`
}

type memberApiService struct {
	shortUrlRepo repository.ShortUrlRepo
	wjoyLog      repository.WjoyLogRepo
	memberRepo   repository.MemberRepo
	db           *gorm.DB
	email        *EmailService
	shortUrlSvc  ShortUrlService
}

func NewMemberApiService(shortUrlRepo repository.ShortUrlRepo, wjoyLog repository.WjoyLogRepo, memberRepo repository.MemberRepo, db *gorm.DB, email *EmailService, shortUrlSvc ShortUrlService) MemberApiService {
	return &memberApiService{shortUrlRepo: shortUrlRepo, wjoyLog: wjoyLog, memberRepo: memberRepo, db: db, email: email, shortUrlSvc: shortUrlSvc}
}

// invalidateCache drops the redirect cache entry for uid. Member write paths
// live outside shortUrlService, so without this the /r/:code path keeps serving
// the pre-edit snapshot (deleted links keep redirecting, edited targets keep the
// old destination) for up to the 1h TTL while do.php already shows the new state
// — the two redirect paths disagree (#63).
// BatchMaxURLs delegates to the shared runtime switch; without a resolver it
// falls back to the documented default so behaviour is unchanged in tests.
func (s *memberApiService) BatchMaxURLs() int {
	if s.shortUrlSvc != nil {
		if rc := s.shortUrlSvc.Settings(); rc != nil {
			return rc.BatchMaxURLs()
		}
	}
	return DefaultBatchMaxURLs()
}

func (s *memberApiService) invalidateCache(uid string) {
	if s.shortUrlSvc != nil && uid != "" {
		s.shortUrlSvc.InvalidateCache(uid)
	}
}

func (s *memberApiService) ListLinks(memberID uint64, page, perPage int, keyword, status, group string, tagIDs []uint64) ([]model.ShortUrl, int64, error) {
	filters := repository.ShortUrlFilters{MemberID: &memberID, Keyword: strings.TrimSpace(keyword), TagIDs: tagIDs}
	filters.GroupName = strings.TrimSpace(group)
	now := time.Now()

	switch status {
	case "active":
		one := int8(1)
		filters.Status = &one
	case "expired":
		// status=2 (cron) OR expire_at already passed but not yet marked.
		return s.listByStatus(memberID, page, perPage, keyword, "expired", now, filters.GroupName, tagIDs)
	case "expiring":
		return s.listByStatus(memberID, page, perPage, keyword, "expiring", now, filters.GroupName, tagIDs)
	case "disabled":
		zero := int8(0)
		filters.Status = &zero
	}
	// Member-facing lists get the same short_url fill as admin queries, so a link
	// bound to its own domain shows that domain instead of the deployment
	// default (#30).
	urls, total, err := s.shortUrlRepo.List(page, perPage, filters)
	s.shortUrlSvc.FillShortURLs(urls)
	_ = fillLinkTags(s.db, urls)
	return urls, total, err
}

// listByStatus runs a custom query for statuses that can't be expressed with the
// simple status column filter (expired / expiring-soon).
func (s *memberApiService) listByStatus(memberID uint64, page, perPage int, keyword, status string, now time.Time, group string, tagIDs []uint64) ([]model.ShortUrl, int64, error) {
	query := s.db.Model(&model.ShortUrl{}).Where("member_id = ? AND deleted_at IS NULL", memberID)
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := "%" + kw + "%"
		query = query.Where("(uid LIKE ? OR long_url LIKE ? OR title LIKE ?)", like, like, like)
	}
	if strings.TrimSpace(group) != "" {
		query = query.Where("group_name = ?", strings.TrimSpace(group))
	}
	for _, tid := range tagIDs {
		query = query.Where("EXISTS (SELECT 1 FROM short_url_tags st WHERE st.short_url_id = short_urls.id AND st.tag_id = ?)", tid)
	}
	switch status {
	case "expired":
		query = query.Where("status = 2 OR (expire_at IS NOT NULL AND expire_at < ?)", now)
	case "expiring":
		week := now.AddDate(0, 0, 7)
		query = query.Where("status = 1 AND expire_at IS NOT NULL AND expire_at >= ? AND expire_at <= ?", now, week)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []model.ShortUrl
	err := query.Order("created_at DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&list).Error
	s.shortUrlSvc.FillShortURLs(list)
	_ = fillLinkTags(s.db, list)
	return list, total, err
}

func (s *memberApiService) CreateLink(memberID uint64, url, title, custom string, expireDays int, ip, password string, domainID *uint64, group ...string) (*model.ShortUrl, error) {
	return s.CreateLinkWithOptions(memberID, url, title, custom, expireDays, ip, password, domainID, LinkOptions{}, group...)
}

// CreateLinkWithOptions is CreateLink with scheduling/visit-cap settings.
// Kept separate so existing callers/tests of CreateLink stay source-compatible
// while admin/public/member write paths share one option shape.
func (s *memberApiService) CreateLinkWithOptions(memberID uint64, url, title, custom string, expireDays int, ip, password string, domainID *uint64, options LinkOptions, group ...string) (*model.ShortUrl, error) {
	groupName := ""
	if len(group) > 0 {
		groupName = normalizeGroupName(group[0])
	}
	record, err := s.createLink(memberID, url, title, custom, expireDays, ip, password, domainID, groupName, options)
	if record != nil {
		s.shortUrlSvc.FillShortURL(record)
	}
	return record, err
}

// normalizeGroupName trims and caps a member group label (empty clears it).
func normalizeGroupName(raw string) string {
	g := strings.TrimSpace(raw)
	if g == "" {
		return ""
	}
	r := []rune(g)
	if len(r) > 32 {
		r = r[:32]
	}
	return string(r)
}

// createLink holds the creation logic. Callers use CreateLink, which additionally
// fills short_url (#30).
func (s *memberApiService) createLink(memberID uint64, url, title, custom string, expireDays int, ip, password string, domainID *uint64, groupName string, options LinkOptions) (*model.ShortUrl, error) {
	url = trimSpace(url)
	if err := validateURL(url); err != nil {
		return nil, err
	}
	custom = trimSpace(custom)
	// #63: this path used to hand-roll its own validation and therefore skipped
	// every governance switch the admin console and the public API honour —
	// violation rules, the expiry whitelist and the "允许自定义短码" gate. It now
	// calls the same policy function so the three create paths cannot drift.
	if s.shortUrlSvc != nil {
		if err := s.shortUrlSvc.ValidateCreatePolicy(url, custom, &expireDays, "member", ip); err != nil {
			return nil, err
		}
	} else if custom != "" {
		if err := validateCustomCode(custom); err != nil {
			return nil, err
		}
	}
	hash := urlHash(url, urlScopeKey(&memberID, nil))

	if existing, err := s.shortUrlRepo.FindByHash(hash); err == nil && existing != nil {
		if custom != "" && custom != existing.UID {
			return nil, errors.New("url already has a short link, cannot use different custom code")
		}
		// Same renew semantics as the public API path.
		if s.shortUrlSvc != nil {
			s.shortUrlSvc.RenewIfExpired(existing, expireDays)
		}
		fillLinkTagsOne(s.db, existing)
		return existing, nil
	}

	// 复用已有短链不占配额、也不改域名，所以校验放在去重分支之后（#41）。
	if s.shortUrlSvc != nil {
		if err := s.shortUrlSvc.ValidateDomain(domainID); err != nil {
			return nil, err
		}
		if err := s.shortUrlSvc.CheckMemberQuota(memberID); err != nil {
			return nil, err
		}
	}
	createWS := uint64(DefaultWorkspaceID)
	if len(options.TagIDs) > 0 {
		if _, err := validateTagIDs(s.db, createWS, options.TagIDs); err != nil {
			return nil, err
		}
	}

	passwordHash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}

	var expireAt *time.Time
	if expireDays > 0 {
		exp := time.Now().Add(time.Duration(expireDays) * 24 * time.Hour)
		expireAt = &exp
	}
	if err := pkg.ValidateLinkWindow(options.StartAt, expireAt); err != nil {
		return nil, err
	}

	attempts := 12
	if custom != "" {
		attempts = 1
	}
	for attempt := 0; attempt < attempts; attempt++ {
		var uid string
		if custom != "" {
			uid = custom
		} else {
			// #63: every attempt carries a random salt, matching the admin/public
			// path. Deriving attempt 0 as md5(url + scope) let anyone who knew the
			// long URL compute another member's short code offline.
			salt := fmt.Sprintf("|%d|%s", attempt, pkg.GenerateRandomCode(8))
			uid = pkg.ShortURL(url + urlScopeSeparator + urlScopeKey(&memberID, nil) + salt)
		}
		record := model.ShortUrl{
			UID:           uid,
			LongURL:       url,
			Title:         strings.TrimSpace(title),
			GroupName:     groupName,
			URLHash:       hash,
			MemberID:      &memberID,
			DomainID:      domainID,
			Status:        1,
			ExpireAt:      expireAt,
			StartAt:       options.StartAt,
			MaxVisits:     options.MaxVisits,
			ForwardQuery:  options.ForwardQuery,
			ForwardPath:   options.ForwardPath,
			OGTitle:       options.OGTitle,
			OGDescription: options.OGDescription,
			OGImage:       options.OGImage,
			ConvTrack:     options.ConvTrack,
			PasswordHash:  passwordHash,
			Source:        "member",
			IP:            ip,
		}
		if err := s.shortUrlRepo.CreateWithDomainCount(&record); err == nil {
			if len(options.TagIDs) > 0 {
				if tagErr := replaceLinkTags(s.db, createWS, record.ID, options.TagIDs); tagErr != nil {
					return nil, tagErr
				}
			}
			fillLinkTagsOne(s.db, &record)
			if s.wjoyLog != nil {
				_ = s.wjoyLog.Create(record.UID, record.LongURL, record.URLHash, record.ExpireAt, record.PasswordHash)
			}
			// A custom code may have belonged to a previously deleted link whose
			// "disabled" verdict is still cached; drop it so /r/:code serves the new row.
			s.invalidateCache(record.UID)
			return &record, nil
		} else if !isDuplicateError(err) {
			return nil, err
		}
		if existing, findErr := s.shortUrlRepo.FindByHash(hash); findErr == nil && existing != nil {
			if s.shortUrlSvc != nil {
				s.shortUrlSvc.RenewIfExpired(existing, expireDays)
			}
			fillLinkTagsOne(s.db, existing)
			return existing, nil
		}
		if custom != "" {
			return nil, ErrCustomCodeTaken
		}
	}
	return nil, ErrCodeCollision
}

// ExportLinks returns the member's links as a CSV document (all rows, not
// paginated) for download.
// ExportLinkQRCodes renders a zip of PNG QR codes for links that belong to the
// member. Ids owned by someone else are silently skipped (never disclosed), so
// the archive can only ever contain the caller's own links.
func (s *memberApiService) ExportLinkQRCodes(memberID uint64, ids []uint64, style pkg.QRCodeStyle) ([]byte, error) {
	targets, err := NormalizeQRTargets(ids)
	if err != nil {
		return nil, err
	}
	items := make([]QRExportItem, 0, len(targets))
	for _, id := range targets {
		rec, err := s.shortUrlRepo.FindByID(id)
		if err != nil {
			continue
		}
		if rec.MemberID == nil || *rec.MemberID != memberID {
			continue
		}
		if rec.ShortURL == "" {
			s.shortUrlSvc.FillShortURL(rec)
		}
		if rec.ShortURL == "" {
			continue
		}
		items = append(items, QRExportItem{UID: rec.UID, URL: rec.ShortURL})
	}
	if len(items) == 0 {
		return nil, ErrNoQRTarget
	}
	return BuildQRCodeZip(items, style)
}

func (s *memberApiService) ExportLinks(memberID uint64) ([]byte, error) {
	filters := repository.ShortUrlFilters{MemberID: &memberID}
	urls, _, err := s.shortUrlRepo.List(1, 10000, filters)
	if err != nil {
		return nil, err
	}
	s.shortUrlSvc.FillShortURLs(urls)
	_ = fillLinkTags(s.db, urls)

	var buf bytes.Buffer
	// UTF-8 BOM so Excel does not read the Chinese title column as GBK (#63 audit).
	buf.WriteString("\xEF\xBB\xBF")
	buf.WriteString("uid,short_url,long_url,title,clicks,expire_at,created_at,tags\n")
	for _, u := range urls {
		expireAt := ""
		if u.ExpireAt != nil {
			expireAt = u.ExpireAt.Format(time.RFC3339)
		}
		line := fmt.Sprintf("%s,\"%s\",\"%s\",\"%s\",%d,%s,%s,\"%s\"\n",
			u.UID, u.ShortURL, csvSafeCell(u.LongURL), csvSafeCell(u.Title), u.Clicks, expireAt, u.CreatedAt.Format(time.RFC3339), csvSafeCell(LinkTagSummary(u.Tags)))
		buf.WriteString(line)
	}
	return buf.Bytes(), nil
}

// Summary returns aggregate link counts for the member's console.
func (s *memberApiService) Summary(memberID uint64) (*MemberSummary, error) {
	res := &MemberSummary{}
	monthStart := time.Now().AddDate(0, 0, -30).Format("2006-01-02")

	var total int64
	if err := s.db.Model(&model.ShortUrl{}).Where("member_id = ? AND deleted_at IS NULL", memberID).Count(&total).Error; err != nil {
		return nil, err
	}
	res.TotalLinks = total

	var clicks int64
	if err := s.db.Model(&model.ShortUrl{}).
		Where("member_id = ? AND deleted_at IS NULL", memberID).
		Select("COALESCE(SUM(clicks), 0)").Scan(&clicks).Error; err != nil {
		return nil, err
	}
	res.TotalClicks = clicks

	var monthNew int64
	if err := s.db.Model(&model.ShortUrl{}).
		Where("member_id = ? AND deleted_at IS NULL AND created_at >= ?", memberID, monthStart).
		Count(&monthNew).Error; err != nil {
		return nil, err
	}
	res.MonthNew = monthNew
	res.BatchMaxUrls = s.BatchMaxURLs()

	now := time.Now()
	var expiringSoon int64
	if err := s.db.Model(&model.ShortUrl{}).
		Where("member_id = ? AND deleted_at IS NULL AND status = 1 AND expire_at IS NOT NULL AND expire_at >= ? AND expire_at <= ?",
			memberID, now, now.AddDate(0, 0, 7)).
		Count(&expiringSoon).Error; err == nil {
		res.ExpiringSoon = expiringSoon
	}

	return res, nil
}

// parseMemberOverviewRange resolves the inclusive day range for the member
// data center. days accepts 7 / 30 / 90 (anything else falls back to 7, the
// pre-v1.26 contract); an explicit from/to pair overrides days and must be two
// valid YYYY-MM-DD dates, ordered, not in the future and at most 366 days.
func parseMemberOverviewRange(days int, from, to string, now time.Time) (time.Time, time.Time, error) {
	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if from != "" || to != "" {
		if from == "" || to == "" {
			return time.Time{}, time.Time{}, fmt.Errorf("%w：from 与 to 必须同时提供", ErrInvalidOverviewRange)
		}
		f, fErr := time.ParseInLocation("2006-01-02", from, loc)
		t, tErr := time.ParseInLocation("2006-01-02", to, loc)
		if fErr != nil || tErr != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("%w：日期格式需为 YYYY-MM-DD", ErrInvalidOverviewRange)
		}
		if f.After(t) {
			return time.Time{}, time.Time{}, fmt.Errorf("%w：开始日期不能晚于结束日期", ErrInvalidOverviewRange)
		}
		if t.After(today) {
			return time.Time{}, time.Time{}, fmt.Errorf("%w：结束日期不能晚于今天", ErrInvalidOverviewRange)
		}
		span := int(t.Sub(f).Hours()/24) + 1
		if span > 366 {
			return time.Time{}, time.Time{}, fmt.Errorf("%w：统计区间不能超过 366 天", ErrInvalidOverviewRange)
		}
		return f, t, nil
	}
	if days != 30 && days != 90 {
		days = 7
	}
	return today.AddDate(0, 0, -(days - 1)), today, nil
}

// Overview builds the member data center for the legacy days parameter.
func (s *memberApiService) Overview(memberID uint64, days int) (*MemberOverview, error) {
	return s.OverviewRange(memberID, days, "", "")
}

// OverviewRange builds the member data center over the selected day range:
// click trend, previous-period comparison, top links, referrer types, devices,
// browsers and countries. Every query is scoped to the member's own short_url
// ids and excludes bot clicks (is_bot = 0).
func (s *memberApiService) OverviewRange(memberID uint64, days int, from, to string) (*MemberOverview, error) {
	now := time.Now()
	fromDay, toDay, err := parseMemberOverviewRange(days, from, to, now)
	if err != nil {
		return nil, err
	}
	span := int(toDay.Sub(fromDay).Hours()/24) + 1
	loc := now.Location()
	// 每个切片都先初始化为空切片而不是 nil：Go 的 nil 切片序列化成 JSON 的
	// `null`，前端 `overview.trend.length` / `v-for="p in overview.trend"` 会直接
	// TypeError 把整个数据中心页面打成白屏（数据为空的新会员必现）。
	// 契约上这些字段是「数组」，空的时候必须是 []。
	res := &MemberOverview{
		Days:          span,
		From:          fromDay.Format("2006-01-02"),
		To:            toDay.Format("2006-01-02"),
		Trend:         []MemberTrendPoint{},
		Top:           []MemberTopLink{},
		ReferrerTypes: []MemberDevice{},
		Devices:       []MemberDevice{},
		Browsers:      []MemberDevice{},
		Countries:     []MemberDevice{},
	}
	if s.db == nil {
		return res, nil
	}

	var links []model.ShortUrl
	if err := s.db.Model(&model.ShortUrl{}).
		Select("id, uid, title, clicks, domain_id").
		Where("member_id = ? AND deleted_at IS NULL", memberID).
		Find(&links).Error; err != nil {
		return nil, err
	}
	res.TotalLinks = int64(len(links))
	ids := make([]uint64, 0, len(links))
	byID := make(map[uint64]model.ShortUrl, len(links))
	var totalClicks int64
	for _, l := range links {
		ids = append(ids, l.ID)
		byID[l.ID] = l
		totalClicks += int64(l.Clicks)
	}
	res.TotalClicks = totalClicks
	if len(ids) == 0 {
		return res, nil
	}

	// selected range [rangeStart, rangeEnd) and the equally long period right
	// before it [prevStart, rangeStart).
	rangeStart := fromDay
	rangeEnd := toDay.AddDate(0, 0, 1)
	prevStart := fromDay.AddDate(0, 0, -span)

	// Top links by clicks in the selected range.
	type topRow struct {
		ShortURLID uint64
		Clicks     int64
	}
	var topRows []topRow
	if err := s.db.Model(&model.ClickLog{}).
		Select("short_url_id, COUNT(*) as clicks").
		Where("short_url_id IN ? AND created_at >= ? AND created_at < ? AND is_bot = 0", ids, rangeStart, rangeEnd).
		Group("short_url_id").Order("clicks DESC").Limit(10).
		Scan(&topRows).Error; err != nil {
		return nil, err
	}
	records := make([]model.ShortUrl, 0, len(topRows))
	clickByID := make(map[uint64]int64, len(topRows))
	for _, r := range topRows {
		if l, ok := byID[r.ShortURLID]; ok {
			records = append(records, l)
			clickByID[r.ShortURLID] = r.Clicks
		}
	}
	if len(records) > 0 {
		if s.shortUrlSvc != nil {
			s.shortUrlSvc.FillShortURLs(records)
		}
		for _, l := range records {
			res.Top = append(res.Top, MemberTopLink{
				UID: l.UID, Title: l.Title, ShortURL: l.ShortURL, Clicks: clickByID[l.ID],
			})
		}
	}

	// Previous period click count for the period-over-period comparison.
	var prevClicks int64
	if err := s.db.Model(&model.ClickLog{}).
		Where("short_url_id IN ? AND created_at >= ? AND created_at < ? AND is_bot = 0", ids, prevStart, rangeStart).
		Count(&prevClicks).Error; err != nil {
		return nil, err
	}
	res.PreviousClicks = prevClicks

	// Breakdowns + daily trend over the selected range. Trend buckets are
	// computed in Go from created_at so the same query works on MySQL and the
	// SQLite handler test database without dialect-specific date formatting.
	type clickRow struct {
		CreatedAt time.Time
		Referer   string
		Country   string
		UserAgent string
	}
	var rows []clickRow
	if err := s.db.Model(&model.ClickLog{}).
		Select("created_at, referer, country, user_agent").
		Where("short_url_id IN ? AND created_at >= ? AND created_at < ? AND is_bot = 0", ids, rangeStart, rangeEnd).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	byDate := make(map[string]int64, span)
	refTypes := map[string]int64{}
	devices := map[string]int64{}
	browsers := map[string]int64{}
	countries := map[string]int64{}
	for _, r := range rows {
		byDate[r.CreatedAt.In(loc).Format("2006-01-02")]++
		refTypes[pkg.ClassifyReferer(r.Referer)]++
		devices[classifyDevice(r.UserAgent)]++
		browsers[classifyBrowser(r.UserAgent)]++
		cc := strings.ToUpper(strings.TrimSpace(r.Country))
		if cc == "" {
			cc = "UNKNOWN"
		}
		countries[cc]++
	}
	for i := 0; i < span; i++ {
		d := fromDay.AddDate(0, 0, i).Format("2006-01-02")
		c := byDate[d]
		res.Trend = append(res.Trend, MemberTrendPoint{Date: d, Clicks: c})
		res.PeriodClicks += c
	}
	if prevClicks > 0 {
		pct := math.Round((float64(res.PeriodClicks-prevClicks)/float64(prevClicks))*1000) / 10
		res.ChangePercent = &pct
	}
	res.ReferrerTypes = sortedDevices(refTypes)
	res.Devices = sortedDevices(devices)
	res.Browsers = sortedDevices(browsers)
	res.Countries = sortedDevices(countries)

	return res, nil
}

func sortedDevices(m map[string]int64) []MemberDevice {
	out := make([]MemberDevice, 0, len(m))
	for k, v := range m {
		out = append(out, MemberDevice{Device: k, Count: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	return out
}

// RenewExpiring renews (extend by expireDays) all of the member's links that
// are already expired or expiring within 7 days. Returns the number renewed and
// keeps short_urls + wjoy_log in sync.
//
// The public wjoy_log mirror is updated per row and its failures are collected
// instead of silently dropped: a member who renews a link expects it to keep
// working on the PHP path too, so the partial failure is reported back (the
// reconcile_dual_write cron retries the sync within 30 minutes).
func (s *memberApiService) RenewExpiring(memberID uint64, expireDays int) (int64, *PublicSyncError, error) {
	if expireDays <= 0 {
		return 0, nil, errors.New("expire_days must be positive")
	}
	if s.shortUrlSvc != nil {
		if err := s.shortUrlSvc.ValidateCreatePolicy("", "", &expireDays, "member_renew_expiring", ""); err != nil {
			return 0, nil, err
		}
	}
	now := time.Now()
	week := now.AddDate(0, 0, 7)
	expireAt := now.Add(time.Duration(expireDays) * 24 * time.Hour)

	var list []model.ShortUrl
	err := s.db.Model(&model.ShortUrl{}).
		Where("member_id = ? AND deleted_at IS NULL", memberID).
		Where("(status = 2 OR (expire_at IS NOT NULL AND expire_at < ?)) OR (status = 1 AND expire_at IS NOT NULL AND expire_at <= ?)",
			now, week).
		Find(&list).Error
	if err != nil {
		return 0, nil, err
	}

	renewed := int64(0)
	failedUIDs := make([]string, 0, 4)
	var firstErr error
	for i := range list {
		rec := &list[i]
		rec.ExpireAt = &expireAt
		rec.Status = 1
		rec.ReminderSentAt = nil // 续期后允许再次触发到期提醒
		if err := s.shortUrlRepo.Update(rec); err != nil {
			continue
		}
		s.invalidateCache(rec.UID)
		if s.wjoyLog != nil {
			updateErr := s.wjoyLog.Update(rec.UID, rec.LongURL, rec.URLHash, rec.ExpireAt, nil)
			var statusErr error
			if updateErr == nil {
				statusErr = s.wjoyLog.SetStatus(rec.UID, 1)
			}
			if syncErr := errors.Join(updateErr, statusErr); syncErr != nil {
				failedUIDs = append(failedUIDs, rec.UID)
				if firstErr == nil {
					firstErr = syncErr
				}
			}
		}
		renewed++
	}
	if len(failedUIDs) > 0 {
		return renewed, &PublicSyncError{Op: "member_renew_expiring", UIDs: failedUIDs, Err: firstErr}, nil
	}
	return renewed, nil, nil
}

// UpdateLink edits one of the member's own short links (target URL, title and
// optionally expiry). Ownership is enforced and the public wjoy_log row is kept
// in sync so the primary PHP path serves the updated target.
func (s *memberApiService) UpdateLink(memberID, linkID uint64, longURL string, title *string, expireDays *int, password *string, opts ...LinkUpdateOptions) (*model.ShortUrl, error) {
	record, err := s.shortUrlRepo.FindByID(linkID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMemberLinkNotFound
		}
		return nil, err
	}
	if record.MemberID == nil || *record.MemberID != memberID {
		return nil, ErrMemberLinkNotFound
	}

	// v1.40: validate requested tags before any column is written.
	var upd LinkUpdateOptions
	if len(opts) > 0 {
		upd = opts[0]
	}
	updateWS := record.WorkspaceID
	if updateWS == 0 {
		updateWS = DefaultWorkspaceID
	}
	if upd.TagIDsSet {
		if _, err := validateTagIDs(s.db, updateWS, upd.TagIDs); err != nil {
			return nil, err
		}
	}

	longURL = strings.TrimSpace(longURL)
	if longURL != "" {
		if err := validateURL(longURL); err != nil {
			return nil, err
		}
	}
	// #63: same governance gates as the admin edit path (#31): repointing a link
	// at a blocked destination or setting an expiry outside the whitelist was
	// only checked on the admin side. Fields the member is not changing are
	// passed empty/nil so their current values are not re-validated.
	if s.shortUrlSvc != nil {
		checkURL, checkExpire := "", (*int)(nil)
		if longURL != "" && longURL != record.LongURL {
			checkURL = longURL
		}
		if expireDays != nil {
			checkExpire = expireDays
		}
		if checkURL != "" || checkExpire != nil {
			if err := s.shortUrlSvc.ValidateCreatePolicy(checkURL, "", checkExpire, "member_update", ""); err != nil {
				return nil, err
			}
		}
	}
	if longURL != "" {
		record.LongURL = longURL
		record.URLHash = urlHash(longURL, urlScopeKey(record.MemberID, record.CreatedBy))
	}
	// password is a three-state pointer: nil keeps the current protection, ""
	// clears it and any other value replaces it with a fresh bcrypt hash.
	if password != nil {
		ph, err := hashPassword(*password)
		if err != nil {
			return nil, err
		}
		record.PasswordHash = ph
	}
	// title is a three-state pointer: nil keeps the current title, an empty
	// string clears it and any other value replaces it.
	if title != nil {
		record.Title = strings.TrimSpace(*title)
	}
	if expireDays != nil {
		if *expireDays > 0 {
			exp := time.Now().Add(time.Duration(*expireDays) * 24 * time.Hour)
			record.ExpireAt = &exp
		} else {
			// Permanent: clear the expiry and re-activate the link so the public
			// path stops returning 410 for a link the UI reports as enabled.
			record.ExpireAt = nil
		}
		record.Status = 1
		record.ReminderSentAt = nil // 改有效期后允许再次触发到期提醒
	}

	// Only persist the fields the member actually changed instead of saving the
	// whole record, so a concurrent admin edit is not silently overwritten.
	updates := map[string]interface{}{
		"long_url": record.LongURL,
		"url_hash": record.URLHash,
		"title":    record.Title,
	}
	if password != nil {
		updates["password_hash"] = record.PasswordHash
	}
	if expireDays != nil {
		updates["expire_at"] = record.ExpireAt
		updates["status"] = record.Status
		updates["reminder_sent_at"] = record.ReminderSentAt
	}
	// v1.24: growth options share the admin three-state update semantics
	// (Set flags distinguish "leave unchanged" from "clear").
	if len(opts) > 0 {
		if upd.ForwardQuerySet {
			record.ForwardQuery = upd.ForwardQuery
			updates["forward_query"] = upd.ForwardQuery
		}
		if upd.ForwardPathSet {
			record.ForwardPath = upd.ForwardPath
			updates["forward_path"] = upd.ForwardPath
		}
		if upd.OGTitleSet {
			record.OGTitle = upd.OGTitle
			updates["og_title"] = upd.OGTitle
		}
		if upd.OGDescriptionSet {
			record.OGDescription = upd.OGDescription
			updates["og_description"] = upd.OGDescription
		}
		if upd.OGImageSet {
			record.OGImage = upd.OGImage
			updates["og_image"] = upd.OGImage
		}
		if upd.ConvTrackSet {
			record.ConvTrack = upd.ConvTrack
			updates["conv_track"] = upd.ConvTrack
		}
	}
	if err := s.shortUrlRepo.UpdatesByID(record.ID, updates); err != nil {
		return nil, err
	}
	if upd.TagIDsSet {
		if err := replaceLinkTags(s.db, updateWS, record.ID, upd.TagIDs); err != nil {
			return nil, err
		}
	}
	s.invalidateCache(record.UID)
	// Refresh the returned record so the caller sees the persisted state.
	record, err = s.shortUrlRepo.FindByID(linkID)
	if err != nil {
		return nil, err
	}
	fillLinkTagsOne(s.db, record)
	if s.wjoyLog != nil {
		var passwordHash *string
		if password != nil {
			passwordHash = &record.PasswordHash
		}
		if err := s.wjoyLog.Update(record.UID, record.LongURL, record.URLHash, record.ExpireAt, passwordHash); err != nil {
			return record, &PublicSyncError{Op: "member_update", UIDs: []string{record.UID}, Err: err}
		}
		if expireDays != nil && record.Status == 1 {
			if err := s.wjoyLog.SetStatus(record.UID, 1); err != nil {
				return record, &PublicSyncError{Op: "member_update", UIDs: []string{record.UID}, Err: err}
			}
		}
	}
	return record, nil
}

// GetOwnedLink returns a link only when it belongs to the given member. It is
// used by the member-scoped conditional redirect rule endpoints (v1.24) so a
// member can never read or write another member's rules.
func (s *memberApiService) GetOwnedLink(memberID, linkID uint64) (*model.ShortUrl, error) {
	record, err := s.shortUrlRepo.FindByID(linkID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMemberLinkNotFound
		}
		return nil, err
	}
	if record.MemberID == nil || *record.MemberID != memberID {
		return nil, ErrMemberLinkNotFound
	}
	return record, nil
}

// RequestPasswordReset generates a reset token for a member's email, stores it
// (30-min expiry) and emails a reset link. Always returns nil for unknown emails
// to avoid account enumeration.
func (s *memberApiService) RequestPasswordReset(email string) error {
	m, err := s.memberRepo.FindByEmail(strings.TrimSpace(email))
	if err != nil {
		// 统一行为：邮箱不存在也返回成功，避免枚举
		return nil
	}
	token := pkg.GenerateRandomCode(24)
	expiresAt := time.Now().Add(30 * time.Minute)
	if err := s.memberRepo.SetResetToken(m.ID, token, &expiresAt); err != nil {
		return err
	}
	if s.email == nil || !s.email.Enabled() {
		// 面向用户的引导型文案：说清「不可用」以及「找谁」，避免用户以为是自己邮箱的问题。
		return errors.New("邮件服务未配置，暂无法发送重置邮件，请联系管理员")
	}
	link := emailBaseURL() + "/member/reset?token=" + token
	body := "您好，\n\n我们收到重置您短链账号密码的请求。请点击以下链接设置新密码（30 分钟内有效）：\n\n" + link + "\n\n如果不是您本人操作，请忽略此邮件。\n—— 短网址"
	return s.email.SendKind("password_reset", m.Email, "重置密码 - 短网址", body)
}

// ResetPassword validates a reset token and sets a new password. Also bumps
// token_version to invalidate all previously issued JWTs.
func (s *memberApiService) ResetPassword(token, password string) error {
	if len(password) < 8 || !regexp.MustCompile(`[A-Za-z]`).MatchString(password) || !regexp.MustCompile(`[0-9]`).MatchString(password) {
		return errors.New("密码需 8-64 位且同时包含字母和数字")
	}
	m, err := s.memberRepo.FindByResetToken(token)
	if err != nil {
		return errors.New("重置链接无效或已过期")
	}
	if m.ResetExpiresAt == nil || m.ResetExpiresAt.Before(time.Now()) {
		return errors.New("重置链接已过期，请重新申请")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := s.memberRepo.ResetPassword(m.ID, string(hash)); err != nil {
		return err
	}
	_ = s.memberRepo.SetResetToken(m.ID, "", nil) // 使用后清除令牌
	// 使旧 JWT 全部失效
	_ = s.memberRepo.BumpTokenVersion(m.ID)
	_, _ = s.memberRepo.RevokeAllSessions(m.ID)
	return nil
}

// SendVerification generates a verification token for a member's email, stores
// it (24h expiry) and emails a verification link. Unknown emails are silent.
func (s *memberApiService) SendVerification(email string) error {
	m, err := s.memberRepo.FindByEmail(strings.TrimSpace(email))
	if err != nil {
		return nil
	}
	if m.EmailVerified == 1 {
		return errors.New("该邮箱已验证")
	}
	token := pkg.GenerateRandomCode(24)
	expiresAt := time.Now().Add(24 * time.Hour)
	if err := s.memberRepo.SetVerifyToken(m.ID, token, &expiresAt); err != nil {
		return err
	}
	if s.email == nil || !s.email.Enabled() {
		return errors.New("邮件服务未配置，验证邮件无法发送，请联系管理员")
	}
	link := emailBaseURL() + "/member/verify?token=" + token
	body := "您好，\n\n感谢注册短链账号。请点击以下链接验证您的邮箱（24 小时内有效）：\n\n" + link + "\n\n如果这不是您的操作，请忽略此邮件。\n—— 短网址"
	return s.email.SendKind("verification", m.Email, "验证邮箱 - 短网址", body)
}

// VerifyEmail marks a member's email as verified using their token.
func (s *memberApiService) VerifyEmail(token string) error {
	m, err := s.memberRepo.FindByVerifyToken(token)
	if err != nil {
		return errors.New("验证链接无效或已过期")
	}
	if m.VerifyExpiresAt == nil || m.VerifyExpiresAt.Before(time.Now()) {
		return errors.New("验证链接已过期，请重新申请")
	}
	return s.memberRepo.MarkVerified(m.ID)
}

// ImportLinks imports links from CSV text. Each line: url,title,custom,expire_days
// (expire_days and the rest optional). Mirrors the admin CSV import columns.
// Row parsing and the content cap are shared with PreviewImportLinks so the
// wizard preview always describes what the real import will do.
func (s *memberApiService) ImportLinks(memberID uint64, content string, ip string) (*MemberImportResult, error) {
	// #8: the same "邮箱已验证" gate as BatchCreateLinks. Import used to call
	// CreateLink directly and skipped the check, so an unverified registration
	// could still bulk-produce up to MemberImportMaxRows links per request —
	// the admin switch member.batch_requires_verified was honoured on one bulk
	// path and ignored on the other. Both now go through requireVerified.
	if err := s.requireVerified(memberID); err != nil {
		return nil, err
	}
	if len(content) > memberImportMaxContentBytes {
		return nil, errors.New("import content too large")
	}
	rows := parseMemberImportRows(content)
	if len(rows) == 0 {
		return nil, errors.New("no valid rows")
	}
	maxRows := s.BatchMaxURLs()
	if maxRows <= 0 {
		maxRows = DefaultBatchMaxURLs()
	}
	results := make([]MemberBatchResult, 0, 16)
	for _, r := range rows {
		row := MemberBatchResult{URL: r.URL}
		record, err := s.CreateLink(memberID, r.URL, r.Title, r.Custom, r.ExpireDays, ip, "", nil)
		if err != nil {
			row.Error = err.Error()
		} else {
			row.UID = record.UID
			row.ShortURL = record.ShortURL
		}
		results = append(results, row)
		if len(results) >= maxRows {
			break
		}
	}
	return &MemberImportResult{
		Items:     results,
		TotalRows: len(rows),
		Processed: len(results),
		Truncated: len(rows) > len(results),
	}, nil
}

// BatchCreateLinks creates multiple short links for a member, one per line.
// Each result row carries the short URL or the error for that URL.
func (s *memberApiService) BatchCreateLinks(memberID uint64, urls []string, ip string) ([]MemberBatchResult, error) {
	// 批量创建需邮箱已验证（防垃圾账号批量刷链）
	if err := s.requireVerified(memberID); err != nil {
		return nil, err
	}
	results := make([]MemberBatchResult, 0, len(urls))
	for _, raw := range urls {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		row := MemberBatchResult{URL: u}
		record, err := s.CreateLink(memberID, u, "", "", 0, ip, "", nil)
		if err != nil {
			row.Error = err.Error()
		} else {
			row.UID = record.UID
			row.ShortURL = record.ShortURL
		}
		results = append(results, row)
	}
	return results, nil
}

// requireVerified enforces the "email verified before bulk creation" rule that
// member.batch_requires_verified advertises. It is shared by every bulk entry
// point so a new one cannot silently bypass the gate again (#8): BatchCreateLinks
// and ImportLinks both call it.
func (s *memberApiService) requireVerified(memberID uint64) error {
	m, err := s.memberRepo.FindByID(memberID)
	if err != nil {
		return err
	}
	// v1.33: a member verified by SMS (phone registration) satisfies the gate
	// even though they have no real mailbox yet.
	if m.EmailVerified != 1 && m.PhoneVerified != 1 {
		return ErrEmailNotVerified
	}
	return nil
}

func (s *memberApiService) DeleteLink(memberID, linkID uint64) error {
	record, err := s.shortUrlRepo.FindByID(linkID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrMemberLinkNotFound
		}
		return err
	}
	if record.MemberID == nil || *record.MemberID != memberID {
		return ErrMemberLinkNotFound
	}
	if err := s.shortUrlRepo.SoftDeleteWithDomainCount(record); err != nil {
		return err
	}
	s.invalidateCache(record.UID)
	// Disable the public wjoy_log row so the primary PHP path stops serving it.
	// Same rationale as the admin path: the local row is already gone, so a sync
	// failure is reported (not rolled back) and surfaced to the member — ignoring
	// it would leave the link reachable through PHP while the member console
	// reports it deleted.
	if s.wjoyLog != nil {
		if err := s.wjoyLog.SetStatus(record.UID, 0); err != nil {
			return &PublicSyncError{Op: "member_delete", UIDs: []string{record.UID}, Err: err}
		}
	}
	return nil
}

// UpdateLinkExpiry changes the expiry of one of the member's own short links.
// expireDays <= 0 clears the expiry (permanent). Ownership is enforced.
func (s *memberApiService) UpdateLinkExpiry(memberID, linkID uint64, expireDays int) (*model.ShortUrl, error) {
	record, err := s.shortUrlRepo.FindByID(linkID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMemberLinkNotFound
		}
		return nil, err
	}
	if record.MemberID == nil || *record.MemberID != memberID {
		return nil, ErrMemberLinkNotFound
	}

	if s.shortUrlSvc != nil {
		if err := s.shortUrlSvc.ValidateCreatePolicy("", "", &expireDays, "member_update_expiry", ""); err != nil {
			return nil, err
		}
	}

	var expireAt *time.Time
	if expireDays > 0 {
		exp := time.Now().Add(time.Duration(expireDays) * 24 * time.Hour)
		expireAt = &exp
		// Re-enable a link that was marked expired/disabled by the cron or a delete.
		record.Status = 1
		record.ReminderSentAt = nil // 续期后允许再次触发到期提醒
	}
	record.ExpireAt = expireAt

	if err := s.shortUrlRepo.Update(record); err != nil {
		return nil, err
	}
	s.invalidateCache(record.UID)
	if s.wjoyLog != nil {
		// The local row is already committed, so a mirror failure cannot be rolled
		// back — it is reported instead of ignored, otherwise the console would
		// show the new expiry while the PHP path still serves the old one.
		if err := s.wjoyLog.UpdateExpiry(record.UID, expireAt); err != nil {
			return record, &PublicSyncError{Op: "member_update_expiry", UIDs: []string{record.UID}, Err: err}
		}
		if expireDays > 0 {
			if err := s.wjoyLog.SetStatus(record.UID, 1); err != nil {
				return record, &PublicSyncError{Op: "member_update_expiry", UIDs: []string{record.UID}, Err: err}
			}
		}
	}
	return record, nil
}

func (s *memberApiService) Me(memberID uint64) (*model.Member, error) {
	m, err := s.memberRepo.FindByID(memberID)
	if err != nil {
		return nil, ErrMemberNotFound
	}
	return m, nil
}

// GetLinkStats returns click analytics for one of the member's own short links.
// Ownership is enforced: the link must belong to memberID.
func (s *memberApiService) GetLinkStats(memberID uint64, uid string) (*MemberLinkStat, error) {
	record, err := s.shortUrlRepo.FindByUID(uid)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMemberLinkNotFound
		}
		return nil, err
	}
	if record.MemberID == nil || *record.MemberID != memberID {
		return nil, ErrMemberLinkNotFound
	}

	stat := &MemberLinkStat{UID: uid}
	if s.db == nil {
		return stat, nil
	}

	if err := s.db.Model(&model.ClickLog{}).Where("short_url_id = ? AND is_bot = 0", record.ID).Count(&stat.Total).Error; err != nil {
		return nil, err
	}

	// Referrer type breakdown (search / social / direct / other).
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
	for t, c := range refTypes {
		stat.ReferrerTypes = append(stat.ReferrerTypes, MemberDevice{Device: t, Count: c})
	}
	sort.Slice(stat.ReferrerTypes, func(i, j int) bool { return stat.ReferrerTypes[i].Count > stat.ReferrerTypes[j].Count })

	// Trend over the last 7 days.
	since := time.Now().AddDate(0, 0, -6).Format("2006-01-02")
	type trendRow struct {
		Date   string
		Clicks int64
	}
	var trendRows []trendRow
	if err := s.db.Model(&model.ClickLog{}).
		Select("DATE_FORMAT(created_at, '%Y-%m-%d') as date, COUNT(*) as clicks").
		Where("short_url_id = ? AND created_at >= ? AND is_bot = 0", record.ID, since).
		Group("date").
		Order("date ASC").
		Scan(&trendRows).Error; err != nil {
		return nil, err
	}
	for _, r := range trendRows {
		stat.Trend = append(stat.Trend, MemberTrendPoint(r))
	}

	// Top referrers.
	type refRow struct {
		Referrer string
		Count    int64
	}
	var refRows []refRow
	if err := s.db.Model(&model.ClickLog{}).
		Select("referer, COUNT(*) as count").
		Where("short_url_id = ? AND is_bot = 0", record.ID).
		Group("referer").
		Order("count DESC").
		Limit(10).
		Scan(&refRows).Error; err != nil {
		return nil, err
	}
	for _, r := range refRows {
		stat.Referrers = append(stat.Referrers, MemberReferrer(r))
	}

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
		stat.Devices = append(stat.Devices, MemberDevice{Device: device, Count: count})
	}
	sort.Slice(stat.Devices, func(i, j int) bool { return stat.Devices[i].Count > stat.Devices[j].Count })
	for browser, count := range browsers {
		stat.Browsers = append(stat.Browsers, MemberDevice{Device: browser, Count: count})
	}
	sort.Slice(stat.Browsers, func(i, j int) bool { return stat.Browsers[i].Count > stat.Browsers[j].Count })

	// Country distribution (ISO alpha-2, GeoIP resolution at click time).
	type countryRow struct {
		Country string
		Count   int64
	}
	var countryRows []countryRow
	if err := s.db.Model(&model.ClickLog{}).
		Select("country, COUNT(*) as count").
		Where("short_url_id = ? AND country <> '' AND is_bot = 0", record.ID).
		Group("country").
		Order("count DESC").
		Limit(12).
		Scan(&countryRows).Error; err != nil {
		return nil, err
	}
	for _, r := range countryRows {
		stat.Countries = append(stat.Countries, MemberDevice{Device: r.Country, Count: r.Count})
	}

	return stat, nil
}

// classifyDevice buckets a user-agent string into a coarse device category.
func classifyDevice(ua string) string {
	ua = strings.ToLower(ua)
	switch {
	case strings.Contains(ua, "ipad") || strings.Contains(ua, "tablet"):
		return "平板"
	case strings.Contains(ua, "mobile") || strings.Contains(ua, "android") || strings.Contains(ua, "iphone"):
		return "手机"
	default:
		return "桌面"
	}
}

// classifyBrowser buckets a user-agent string into a browser brand. WeChat is
// common for Chinese users, so it gets its own bucket.
func classifyBrowser(ua string) string {
	u := strings.ToLower(ua)
	switch {
	case strings.Contains(u, "micromessenger") || strings.Contains(u, "wechat"):
		return "微信"
	case strings.Contains(u, "edg/"):
		return "Edge"
	case strings.Contains(u, "firefox") && !strings.Contains(u, "seamonkey"):
		return "Firefox"
	case strings.Contains(u, "opr/") || strings.Contains(u, "opera"):
		return "Opera"
	case strings.Contains(u, "chrome") && !strings.Contains(u, "edg/"):
		return "Chrome"
	case strings.Contains(u, "safari") && !strings.Contains(u, "chrome"):
		return "Safari"
	case strings.Contains(u, "ucbrowser"):
		return "UC"
	case strings.Contains(u, "qqbrowser"):
		return "QQ 浏览器"
	default:
		return "其他"
	}
}

func trimSpace(s string) string {
	return strings.TrimSpace(s)
}

// emailBaseURL resolves the public base URL used in outbound emails. It follows
// the public.base_url config and trims trailing slashes so link concatenation
// stays consistent. An empty result means "not configured": callers must then
// omit the link rather than fall back to any hard-coded domain, which would
// steer the operator's users onto a third-party site (#20).
func emailBaseURL() string {
	return strings.TrimRight(strings.TrimSpace(config.Get().Public.BaseURL), "/")
}

// BatchOperate applies one bulk action to the member's own links.
func (s *memberApiService) BatchOperate(memberID uint64, ids []uint64, action, groupName string, expireDays int) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("请选择要操作的短链")
	}
	if len(ids) > 200 {
		return 0, errors.New("一次最多操作 200 条短链")
	}
	var affected int64
	for _, id := range ids {
		rec, err := s.shortUrlRepo.FindByID(id)
		if err != nil || rec == nil || rec.MemberID == nil || *rec.MemberID != memberID {
			continue
		}
		switch action {
		case "group":
			if err := s.shortUrlRepo.UpdatesByID(id, map[string]interface{}{"group_name": normalizeGroupName(groupName)}); err == nil {
				affected++
			}
		case "delete":
			if err := s.DeleteLink(memberID, id); err == nil {
				affected++
			}
		case "renew":
			if expireDays <= 0 || expireDays > 3650 {
				return 0, errors.New("续期天数不合法")
			}
			if _, err := s.UpdateLinkExpiry(memberID, id, expireDays); err == nil {
				affected++
			}
		default:
			return 0, errors.New("不支持的操作类型")
		}
	}
	return affected, nil
}

// ClaimLinks transfers guest-created links to memberID.
//
// Security contract (F1): the uid is public by design — anyone who receives a
// short link knows it. Ownership therefore requires the one-time claim token
// issued to the browser that created the guest link, stored only as a SHA-256
// hash. Only unowned links created through the PHP guest frontend
// (source='web', created_by/api_key_id/member_id all NULL) are claimable;
// admin-created and API-key-created links can never be claimed. Tokens are
// cleared after a successful claim so they cannot be replayed.
func (s *memberApiService) ClaimLinks(memberID uint64, items []MemberClaimItem) (*MemberClaimResult, error) {
	res := &MemberClaimResult{Claimed: []string{}, Skipped: []string{}, Failed: []string{}}
	if len(items) == 0 {
		return res, nil
	}
	if len(items) > 100 {
		items = items[:100]
	}
	seen := map[string]bool{}
	for _, item := range items {
		uid := strings.TrimSpace(item.UID)
		token := strings.TrimSpace(item.ClaimToken)
		if uid == "" || token == "" || seen[uid] {
			continue
		}
		seen[uid] = true
		rec, err := s.shortUrlRepo.FindByUID(uid)
		if err != nil || rec == nil {
			res.Failed = append(res.Failed, uid)
			continue
		}
		if rec.MemberID != nil {
			if *rec.MemberID == memberID {
				res.Skipped = append(res.Skipped, uid)
			} else {
				res.Failed = append(res.Failed, uid)
			}
			continue
		}
		// Only unowned guest links from the public PHP frontend are claimable.
		// Admin-created links (created_by set), public-API links (api_key_id
		// set) and links without a claim token (legacy rows) are rejected.
		if rec.CreatedBy != nil || rec.APIKeyID != nil || rec.Source != "web" || rec.ClaimTokenHash == "" {
			res.Failed = append(res.Failed, uid)
			continue
		}
		sum := sha256.Sum256([]byte(token))
		expected := hex.EncodeToString(sum[:])
		if subtle.ConstantTimeCompare([]byte(rec.ClaimTokenHash), []byte(expected)) != 1 {
			res.Failed = append(res.Failed, uid)
			continue
		}
		if err := s.shortUrlRepo.UpdatesByID(rec.ID, map[string]interface{}{
			"member_id":        memberID,
			"claim_token_hash": "",
		}); err != nil {
			res.Failed = append(res.Failed, uid)
			continue
		}
		res.Claimed = append(res.Claimed, uid)
	}
	return res, nil
}

// ---- v1.40 member-side tags ----

// ListTags returns the default workspace's tag pool for the member console.
// Member-created links live in the default workspace, so members share the
// same labels as the default workspace's admins (workspace-level taxonomy).
func (s *memberApiService) ListTags() ([]model.Tag, error) {
	return listTags(s.db, DefaultWorkspaceID)
}

// CreateTag lets a member add a new label to the default workspace pool.
// Renaming/deleting shared tags stays admin-only so one member cannot break
// another member's labels.
func (s *memberApiService) CreateTag(name, color string) (*model.Tag, error) {
	return createTag(s.db, DefaultWorkspaceID, name, color)
}

// BatchTagLinks adds/removes tags on links owned by memberID. Ownership is
// checked per link before delegating to the shared batch helper; foreign ids
// are reported as ErrMemberLinkNotFound and never disclosed.
func (s *memberApiService) BatchTagLinks(memberID uint64, ids, addTagIDs, removeTagIDs []uint64) (*BatchTagResult, error) {
	if len(ids) == 0 {
		return nil, errors.New("ids 不能为空")
	}
	if len(ids) > maxBatchTagLinks {
		return nil, fmt.Errorf("too many ids; maximum is %d", maxBatchTagLinks)
	}
	seen := make(map[uint64]bool, len(ids))
	owned := make([]uint64, 0, len(ids))
	ws := uint64(0)
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		rec, err := s.shortUrlRepo.FindByID(id)
		if err != nil || rec.MemberID == nil || *rec.MemberID != memberID {
			return nil, ErrMemberLinkNotFound
		}
		w := rec.WorkspaceID
		if w == 0 {
			w = DefaultWorkspaceID
		}
		if ws == 0 {
			ws = w
		} else if ws != w {
			return nil, errors.New("选中的短链不属于同一工作区")
		}
		owned = append(owned, id)
	}
	if ws == 0 {
		ws = DefaultWorkspaceID
	}
	return batchSetLinkTags(s.db, ws, owned, addTagIDs, removeTagIDs)
}
