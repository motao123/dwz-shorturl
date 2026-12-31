package handler

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/middleware"
	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// --- Click event queueing (replaces bare goroutines) ---

// ClickEvent represents a single click to be persisted asynchronously.
type ClickEvent struct {
	ShortUrlID  uint64
	WorkspaceID uint64 // owning workspace, used to route link.clicked webhooks
	UID         string // used as fallback lookup if ShortUrlID is 0
	IP          string
	UserAgent   string
	Referer     string
	// ClickID is the conversion attribution id appended as dwz_cid when the
	// link has conv_track enabled (v1.21); empty for ordinary clicks.
	ClickID string
	// UTM snapshot parsed from the final redirect target (v1.39).
	UTMSource   string
	UTMMedium   string
	UTMCampaign string
	UTMTerm     string
	UTMContent  string
}

// AnalyticsPolicy is the runtime configuration the click pipeline consults:
// whether automated traffic is filtered out of stats/counters and how visitor
// IPs are persisted. service.RuntimeConfig implements it; tests inject a stub.
type AnalyticsPolicy interface {
	FilterBots() bool
	IPStorageMode() string
}

// defaultAnalyticsPolicy matches the seeded system_configs defaults
// (analytics.filter_bots=true, analytics.ip_storage_mode=truncate) so a queue or
// handler constructed without wiring behaves exactly like a fresh deployment.
type defaultAnalyticsPolicy struct{}

func (defaultAnalyticsPolicy) FilterBots() bool      { return true }
func (defaultAnalyticsPolicy) IPStorageMode() string { return pkg.IPStorageTruncate }

// ClickQueue is a buffered, non-blocking channel-backed click event queue.
type ClickQueue struct {
	ch           chan ClickEvent
	db           *gorm.DB
	logger       *zap.Logger
	geoCountry   func(ip string) string // optional GeoIP country (ISO alpha-2)
	geoCache     sync.Map               // ip → country, bounded by geoCacheCap
	geoRegionFn  func(ip string) pkg.GeoRegion
	geoRegionMap sync.Map // ip → pkg.GeoRegion, bounded by geoCacheCap
	wg           sync.WaitGroup
	stopCtx      context.Context
	cancel       context.CancelFunc
	mu           sync.Mutex
	onClick      func(uid string, workspaceID uint64) // optional webhook callback per click
	onHumanClick func(uid string, workspaceID uint64) // optional realtime stream publisher (human clicks only)
	policy       AnalyticsPolicy                      // bot filter + IP storage mode

	// Counters exposed through /metrics. They are the ones an operator actually
	// needs to alert on: a rising drop count means the queue is saturated (and
	// clicks are being lost), a rising persisted count shows the drain rate.
	dropped     int64 // events discarded because the queue was full
	persisted   int64 // events successfully written to click_logs
	failed      int64 // events whose insert failed (dropped after retries)
	botsIgnored int64 // bot events recorded with is_bot=1 and left out of counters/webhooks
}

const (
	clickQueueSize = 2048
	geoCacheCap    = 4096
)

func NewClickQueue(db *gorm.DB, logger *zap.Logger) *ClickQueue {
	ctx, cancel := context.WithCancel(context.Background())
	q := &ClickQueue{
		ch:      make(chan ClickEvent, clickQueueSize),
		db:      db,
		logger:  logger,
		stopCtx: ctx,
		cancel:  cancel,
		policy:  defaultAnalyticsPolicy{},
	}
	q.wg.Add(1)
	go q.worker()
	return q
}

// SetGeoCountry registers the GeoIP country resolver (ip → ISO 3166-1 alpha-2,
// "" when unknown). Results are cached per IP to keep the redirect hot path cheap.
func (q *ClickQueue) SetGeoCountry(fn func(ip string) string) {
	q.geoCountry = fn
}

// SetGeoRegion registers the GeoIP region resolver (country + province + city,
// v1.31). When set it supersedes SetGeoCountry: clicks persist province/city
// alongside country and rule evaluation can target provinces and cities.
func (q *ClickQueue) SetGeoRegion(fn func(ip string) pkg.GeoRegion) {
	q.geoRegionFn = fn
}

// SetAnalyticsPolicy wires the runtime-config resolver for bot filtering and IP
// storage mode. Safe to call before the server starts; nil keeps the defaults.
func (q *ClickQueue) SetAnalyticsPolicy(p AnalyticsPolicy) {
	if p != nil {
		q.policy = p
	}
}

func (q *ClickQueue) analyticsPolicy() (filterBots bool, ipMode string) {
	if q.policy == nil {
		return true, pkg.IPStorageTruncate
	}
	return q.policy.FilterBots(), q.policy.IPStorageMode()
}

// storedIP masks the visitor IP according to analytics.ip_storage_mode. Hash
// mode keys the HMAC with the deployment secret so pseudonyms are stable for
// the same visitor but cannot be rainbow-tabled across installations.
func (q *ClickQueue) storedIP(ip, mode string) string {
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

// regionFor returns the cached (or resolved) GeoIP region for an IP. When only
// the legacy country resolver is registered the province/city stay empty.
func (q *ClickQueue) regionFor(ip string) pkg.GeoRegion {
	if ip == "" {
		return pkg.GeoRegion{}
	}
	if q.geoRegionFn != nil {
		if v, ok := q.geoRegionMap.Load(ip); ok {
			return v.(pkg.GeoRegion)
		}
		reg := q.geoRegionFn(ip)
		if size := q.regionCacheLen(); size > geoCacheCap {
			q.geoRegionMap.Range(func(k, _ interface{}) bool {
				q.geoRegionMap.Delete(k)
				return false
			})
		}
		q.geoRegionMap.Store(ip, reg)
		return reg
	}
	return pkg.GeoRegion{Country: q.countryFor(ip)}
}

func (q *ClickQueue) regionCacheLen() int {
	n := 0
	q.geoRegionMap.Range(func(_, _ interface{}) bool {
		n++
		return true
	})
	return n
}

// countryFor returns the cached (or resolved) country for an IP.
func (q *ClickQueue) countryFor(ip string) string {
	if q.geoRegionFn != nil {
		return q.regionFor(ip).Country
	}
	if q.geoCountry == nil || ip == "" {
		return ""
	}
	if v, ok := q.geoCache.Load(ip); ok {
		return v.(string)
	}
	c := q.geoCountry(ip)
	if size := q.cacheLen(); size > geoCacheCap {
		q.geoCache.Range(func(k, _ interface{}) bool {
			q.geoCache.Delete(k)
			return false // 清空后停止遍历
		})
	}
	q.geoCache.Store(ip, c)
	return c
}

func (q *ClickQueue) cacheLen() int {
	n := 0
	q.geoCache.Range(func(_, _ interface{}) bool {
		n++
		return true
	})
	return n
}

// SetOnClick registers a callback invoked once per recorded click (used to
// dispatch link.clicked webhooks). Safe to call before the server starts.
func (q *ClickQueue) SetOnClick(fn func(uid string, workspaceID uint64)) {
	q.mu.Lock()
	q.onClick = fn
	q.mu.Unlock()
}

// SetOnHumanClick registers a callback invoked for each recorded non-bot click
// (used to publish realtime analytics events to Redis Pub/Sub, v1.17). Safe to
// call before the server starts; nil disables publishing.
func (q *ClickQueue) SetOnHumanClick(fn func(uid string, workspaceID uint64)) {
	q.mu.Lock()
	q.onHumanClick = fn
	q.mu.Unlock()
}

// Enqueue sends a click event non-blockingly. If the queue is full the
// event is dropped (with a warning log) instead of blocking the request.
func (q *ClickQueue) Enqueue(evt ClickEvent) {
	select {
	case q.ch <- evt:
	default:
		atomic.AddInt64(&q.dropped, 1)
		q.logger.Warn("click queue full, dropping event", zap.String("uid", evt.UID))
	}
}

// ClickQueueStats is a point-in-time snapshot of the queue's counters, used by
// /metrics and the health endpoint.
type ClickQueueStats struct {
	Pending     int
	Capacity    int
	Dropped     int64
	Persisted   int64
	Failed      int64
	BotsIgnored int64
}

// Stats returns the current queue counters.
func (q *ClickQueue) Stats() ClickQueueStats {
	return ClickQueueStats{
		Pending:     len(q.ch),
		Capacity:    cap(q.ch),
		Dropped:     atomic.LoadInt64(&q.dropped),
		Persisted:   atomic.LoadInt64(&q.persisted),
		Failed:      atomic.LoadInt64(&q.failed),
		BotsIgnored: atomic.LoadInt64(&q.botsIgnored),
	}
}

func (q *ClickQueue) PendingCount() int {
	return len(q.ch)
}

func (q *ClickQueue) Stop() {
	q.cancel()
	close(q.ch)
	q.wg.Wait()
}

// worker consumes events from the channel in batches.
func (q *ClickQueue) worker() {
	defer q.wg.Done()

	const (
		batchSize     = 100
		flushInterval = 2 * time.Second
	)

	batch := make([]ClickEvent, 0, batchSize)
	ticker := time.NewTicker(flushInterval)
	defer ticker.Stop()

	flush := func() {
		if len(batch) == 0 {
			return
		}
		q.persist(batch)
		batch = batch[:0] // reuse underlying array
	}

	for {
		select {
		case evt, ok := <-q.ch:
			if !ok {
				flush()
				return
			}
			batch = append(batch, evt)
			if len(batch) >= batchSize {
				flush()
			}

		case <-ticker.C:
			flush()
		}
	}
}

// persist writes a batch of click events to the database.
func (q *ClickQueue) persist(events []ClickEvent) {
	// Resolve any zero IDs via uid lookup
	for i := range events {
		if events[i].ShortUrlID == 0 && events[i].UID != "" {
			var row struct {
				ID          uint64
				WorkspaceID uint64
			}
			if err := q.db.Model(&model.ShortUrl{}).Select("id, workspace_id").
				Where("uid = ?", events[i].UID).Limit(1).Scan(&row).Error; err == nil && row.ID > 0 {
				events[i].ShortUrlID = row.ID
				if events[i].WorkspaceID == 0 {
					events[i].WorkspaceID = row.WorkspaceID
				}
			}
		}
	}

	// Batch insert click logs. Bot rows are kept with is_bot=1 for transparency
	// but excluded from counters, webhooks and (downstream) every stats query.
	filterBots, ipMode := q.analyticsPolicy()
	clickLogs := make([]*model.ClickLog, 0, len(events))
	uidToID := make(map[string]uint64, len(events))
	uidToWorkspace := make(map[string]uint64, len(events))
	humanEvents := make([]ClickEvent, 0, len(events))
	for _, e := range events {
		if e.ShortUrlID == 0 {
			continue // could not resolve, skip
		}
		isBot := filterBots && pkg.IsBotUserAgent(e.UserAgent)
		reg := q.regionFor(e.IP)
		clickLogs = append(clickLogs, &model.ClickLog{
			ShortUrlID:  e.ShortUrlID,
			IP:          q.storedIP(e.IP, ipMode), // country resolves from the raw IP first
			UserAgent:   e.UserAgent,
			Referer:     e.Referer,
			Country:     reg.Country,
			Province:    reg.Province,
			City:        reg.City,
			ClickID:     e.ClickID,
			UTMSource:   e.UTMSource,
			UTMMedium:   e.UTMMedium,
			UTMCampaign: e.UTMCampaign,
			UTMTerm:     e.UTMTerm,
			UTMContent:  e.UTMContent,
			IsBot:       isBot,
		})
		if isBot {
			atomic.AddInt64(&q.botsIgnored, 1)
			continue
		}
		humanEvents = append(humanEvents, e)
		uidToID[e.UID] = e.ShortUrlID
		if e.WorkspaceID > 0 {
			uidToWorkspace[e.UID] = e.WorkspaceID
		}
	}

	// Fire the per-click webhook callback (link.clicked) for each recorded click.
	q.mu.Lock()
	onClick := q.onClick
	onHumanClick := q.onHumanClick
	q.mu.Unlock()
	if onClick != nil {
		for uid := range uidToID {
			onClick(uid, uidToWorkspace[uid])
		}
	}
	// Realtime analytics stream: only human (non-bot) clicks are published so
	// the live card and the dashboard agree with the statistics.
	if onHumanClick != nil {
		for _, e := range humanEvents {
			ws := e.WorkspaceID
			if ws == 0 {
				ws = uidToWorkspace[e.UID]
			}
			onHumanClick(e.UID, ws)
		}
	}

	if len(clickLogs) > 0 {
		if err := q.db.CreateInBatches(clickLogs, 100).Error; err != nil {
			q.logger.Error("batch insert click logs failed", zap.Error(err))
			atomic.AddInt64(&q.failed, int64(len(clickLogs)))
		} else {
			atomic.AddInt64(&q.persisted, int64(len(clickLogs)))
		}
	}

	// Increment click counters. Multiple clicks on the same link may land in
	// the same batch, so count them per short_url_id and add the real number
	// (clicks + n). Deduplicating ids and incrementing by 1 each would
	// permanently undercount the counter relative to the click_logs rows.
	for id, n := range countClicksPerURL(humanEvents) {
		if err := q.db.Model(&model.ShortUrl{}).
			Where("id = ?", id).
			UpdateColumn("clicks", gorm.Expr("clicks + ?", n)).Error; err != nil {
			q.logger.Error("increment clicks failed",
				zap.Uint64("id", id), zap.Uint32("count", n), zap.Error(err))
		}
	}
}

// countClicksPerURL aggregates a batch of click events into
// short_url_id -> number of clicks. Events without a resolvable id are skipped.
func countClicksPerURL(events []ClickEvent) map[uint64]uint32 {
	counts := make(map[uint64]uint32, len(events))
	for _, e := range events {
		if e.ShortUrlID != 0 {
			counts[e.ShortUrlID]++
		}
	}
	return counts
}

// --- Redirect Handler ---

type RedirectHandler struct {
	svc        ShortUrlResolver
	rdb        *redis.Client
	db         *gorm.DB
	logger     *zap.Logger
	clickQueue *ClickQueue
	// 密码保护短链的尝试限流（P2-12）：此前可无限次尝试，没有任何节流。
	// 复用限流器实现（Redis 计数），Redis 不可用时退化为不限流（保证跳转可用）。
	pwLimiter *pkg.RateLimiter
	policy    AnalyticsPolicy
	// linkRules evaluates conditional redirect rules (v1.16); nil disables the
	// feature (every request keeps the link's default long URL).
	linkRules *LinkRuleStore
}

// passwordAttemptMax / passwordAttemptWindow：每个 IP + 短码 60 秒内最多 5 次。
// 阈值取「够正常人手误」且「远低于暴力破解成本」。
const (
	passwordAttemptMax    = 5
	passwordAttemptWindow = time.Minute
)

// ShortUrlResolver is the minimal interface the redirect handler needs
// (decoupled from the full ShortUrlService to keep redirect.go testable).
type ShortUrlResolver interface {
	ResolveByUID(uid string) (*model.ShortUrl, error)
}

func NewRedirectHandler(svc ShortUrlResolver, rdb *redis.Client, db *gorm.DB, logger *zap.Logger, clickQueue *ClickQueue) *RedirectHandler {
	h := &RedirectHandler{
		svc:        svc,
		rdb:        rdb,
		db:         db,
		logger:     logger,
		clickQueue: clickQueue,
		policy:     defaultAnalyticsPolicy{},
	}
	if rdb != nil {
		h.pwLimiter = pkg.NewRateLimiter(rdb)
	}
	return h
}

// SetAnalyticsPolicy wires the runtime-config resolver used to decide whether a
// request is automated traffic (bots must not consume visit caps).
func (h *RedirectHandler) SetAnalyticsPolicy(p AnalyticsPolicy) {
	if p != nil {
		h.policy = p
	}
}

func (h *RedirectHandler) isBotRequest(ua string) bool {
	filterBots := true
	if h.policy != nil {
		filterBots = h.policy.FilterBots()
	}
	return filterBots && pkg.IsBotUserAgent(ua)
}

// SetLinkRules wires the conditional redirect rule store (v1.16). Safe to
// call before the server starts; nil keeps plain single-destination redirects.
func (h *RedirectHandler) SetLinkRules(store *LinkRuleStore) {
	h.linkRules = store
}

// countryFor resolves the visitor's ISO country code through the click queue's
// geo resolver (same cached lookup the click pipeline uses). Returns "" when
// GeoIP is not configured.
func (h *RedirectHandler) countryFor(ip string) string {
	if h.clickQueue == nil || ip == "" {
		return ""
	}
	return h.clickQueue.countryFor(ip)
}

// regionFor resolves the visitor's GeoIP region (country/province/city) through
// the click queue's cached resolver. Empty when GeoIP is not configured.
func (h *RedirectHandler) regionFor(ip string) pkg.GeoRegion {
	if h.clickQueue == nil || ip == "" {
		return pkg.GeoRegion{}
	}
	return h.clickQueue.regionFor(ip)
}

// resolveRedirectTarget applies conditional redirect rules (device / language
// / country / IP / query, plus weighted A/B) for the visitor. Returns the
// link's default long URL when no rule matches or no rule store is wired.
func (h *RedirectHandler) resolveRedirectTarget(c *gin.Context, record *model.ShortUrl, code string) string {
	if record == nil {
		return ""
	}
	target := record.LongURL
	if h.linkRules == nil {
		return target
	}
	ip := c.ClientIP()
	reg := h.regionFor(ip)
	if override, _ := h.linkRules.Evaluate(code, pkg.RedirectContext{
		UID:            code,
		UserAgent:      c.Request.UserAgent(),
		AcceptLanguage: c.GetHeader("Accept-Language"),
		IP:             ip,
		Country:        reg.Country,
		Province:       reg.Province,
		City:           reg.City,
		Referer:        c.GetHeader("Referer"),
		Query:          c.Request.URL.Query(),
		Now:            time.Now(),
	}); override != "" {
		target = override
	}
	return target
}

// passwordAttemptAllowed consumes one attempt for (client IP, short code).
// A nil limiter (no Redis) means "unlimited" so the redirect path never breaks.
func (h *RedirectHandler) passwordAttemptAllowed(c *gin.Context, uid string) bool {
	if h.pwLimiter == nil {
		return true
	}
	key := "pwtry:" + c.ClientIP() + ":" + uid
	ok, err := h.pwLimiter.Allow(c.Request.Context(), key, passwordAttemptMax, passwordAttemptWindow)
	if err != nil {
		// 限流器故障不应把访客挡在门外（可用性优先），记录后放行
		if h.logger != nil {
			h.logger.Warn("password attempt limiter failed", zap.Error(err))
		}
		return true
	}
	return ok
}

// resolveWithForwardPath resolves the request path code to a link. An exact
// match always wins. Otherwise the longest slash prefix that names a link with
// forward_path enabled is used, and the remaining path segments are returned as
// extraPath so the caller can append them to the redirect destination.
func (h *RedirectHandler) resolveWithForwardPath(code string) (*model.ShortUrl, string, error) {
	firstErr := errors.New("short url not found")
	// Exact lookups only make sense when the full path is itself a valid code;
	// "/abc123/docs/guide.html" carries an extra path (dot allowed) and must go
	// straight to the prefix-forwarding scan below.
	if pkg.CustomCodePattern.MatchString(code) {
		record, err := h.svc.ResolveByUID(code)
		if err == nil {
			return record, "", nil
		}
		firstErr = err
		if !contains(strings.ToLower(err.Error()), "not found") {
			return nil, "", err
		}
	}
	for i := strings.LastIndexByte(code, '/'); i > 0; i = strings.LastIndexByte(code[:i], '/') {
		prefix := code[:i]
		if len(prefix) > pkg.MaxCustomCodeLength || !pkg.CustomCodePattern.MatchString(prefix) {
			continue
		}
		rec, perr := h.svc.ResolveByUID(prefix)
		if perr != nil {
			// A disabled/expired prefix link answers 410/403 rather than 404, as
			// if the visitor had hit that link directly.
			if !contains(strings.ToLower(perr.Error()), "not found") && contains(strings.ToLower(firstErr.Error()), "not found") {
				firstErr = perr
			}
			continue
		}
		if rec.ForwardPath {
			return rec, code[i:], nil
		}
	}
	return nil, "", firstErr
}

// appendForwardPath appends the extra path segments captured after the short
// code to the resolved target, keeping the target's own query/fragment intact.
func appendForwardPath(target, extraPath string) string {
	if extraPath == "" {
		return target
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return strings.TrimRight(target, "/") + extraPath
	}
	u.Path = strings.TrimRight(u.Path, "/") + extraPath
	u.RawPath = ""
	return u.String()
}

func (h *RedirectHandler) Redirect(c *gin.Context) {
	// The wildcard route captures everything after /r/, including a leading
	// slash; multi-segment codes keep their internal slashes ("promo/2026").
	code := strings.TrimPrefix(c.Param("code"), "/")
	h.redirectCode(c, code)
}

// redirectCode evaluates one short code through the shared redirect pipeline.
// /r/:code calls it with the wildcard capture; the legacy-compatible /do.php
// route calls it after mapping ?uid=<code> (and stripping uid from the query
// string). Keeping both on the same code path is what guarantees the two public
// entry points share password pages, visit caps, rules, forwarding and click
// accounting.
func (h *RedirectHandler) redirectCode(c *gin.Context, code string) {
	// The first path segment must look like a short code. The remainder is
	// either further code segments or an extra path forwarded to the target
	// (which may contain dots and other path characters, e.g. /docs/guide.html),
	// so only the first segment is format-checked here; reservation of top-level
	// names happens at creation time while legacy rows must keep resolving.
	if !pkg.IsPlausibleCodePath(code) {
		if h.redirectFallback(c, fallbackInvalid, nil) {
			return
		}
		renderErrorPage(c, http.StatusNotFound, errorPageNotFound)
		return
	}

	record, extraPath, err := h.resolveWithForwardPath(code)
	if err != nil {
		msg := err.Error()
		switch {
		case contains(msg, "not started"):
			renderErrorPage(c, http.StatusForbidden, errorPageNotStarted)
			return
		case contains(msg, "expired"):
			if h.redirectFallback(c, fallbackExpired, nil) {
				return
			}
			renderErrorPage(c, http.StatusGone, errorPageExpired)
			return
		case contains(msg, "disabled"):
			renderErrorPage(c, http.StatusGone, errorPageDisabled)
			return
		case contains(msg, "invalid"), contains(msg, "not allowed"):
			// 面向站长：目标 URL 未通过安全校验，与「已过期」区分文案
			renderErrorPage(c, http.StatusGone, errorPageInvalidTarget)
			return
		default:
			if h.redirectFallback(c, fallbackInvalid, nil) {
				return
			}
			renderErrorPage(c, http.StatusNotFound, errorPageNotFound)
			return
		}
	}

	// Resolved link code: for forwarded extra paths this is the stored uid, not
	// the full request path (visit caps, rules and click logs key on the row).
	linkCode := record.UID

	// Password-protected links: serve an unlock page until the visitor presents
	// the correct password. Clicks are only counted once the link is actually
	// redirected (the enqueue below), so password-page views don't pollute stats.
	if record.PasswordHash != "" {
		if !passwordUnlocked(c, linkCode) {
			if c.Request.Method == http.MethodPost {
				if !h.passwordAttemptAllowed(c, linkCode) {
					c.Header("Retry-After", strconv.Itoa(int(passwordAttemptWindow.Seconds())))
					c.Data(http.StatusTooManyRequests, "text/html; charset=utf-8",
						[]byte(renderPasswordPage(linkCode, "尝试次数过多，请稍后再试")))
					return
				}
				pw := c.PostForm("password")
				if bcrypt.CompareHashAndPassword([]byte(record.PasswordHash), []byte(pw)) == nil {
					setPasswordUnlockCookie(c, linkCode)
					// Re-request as GET; the freshly set cookie authorises the redirect.
					c.Redirect(http.StatusFound, c.Request.URL.Path)
					return
				}
				c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(renderPasswordPage(linkCode, "密码错误，请重试")))
				return
			}
			c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(renderPasswordPage(linkCode, "")))
			return
		}
	}

	// Defensive re-check: never serve a soft-deleted or expired record even if
	// the cache/DB layer handed one back (mirrors PHP do.php's explicit checks).
	if record.Status != 1 {
		// Status 2 (soft-expired row) qualifies for the expired fallback; a
		// deliberately disabled link (0) keeps the ordinary error page.
		if record.Status == 2 && h.redirectFallback(c, fallbackExpired, record) {
			return
		}
		renderErrorPage(c, http.StatusNotFound, errorPageNotFound)
		return
	}
	if record.ExpireAt != nil && !record.ExpireAt.After(time.Now()) {
		if h.redirectFallback(c, fallbackExpired, record) {
			return
		}
		renderErrorPage(c, http.StatusGone, errorPageExpired)
		return
	}

	// Visit caps: enforce only for capped links. The conditional UPDATE is the
	// atomic gate both redirect paths share (PHP do.php does the same against
	// short_urls), so concurrent requests cannot exceed max_visits. A 0-row
	// result can also mean the cap was cleared concurrently on a stale cache
	// entry; re-read max_visits before declaring the link exhausted.
	// Automated clients must not burn a capped link's visit allowance: skip the
	// atomic consume for bots (the enqueued event is recorded with is_bot=1 and
	// excluded from counters/webhooks by the click queue).
	isBot := h.isBotRequest(c.Request.UserAgent())
	if record.MaxVisits != nil && !isBot {
		allowed, capErr := h.consumeVisit(c, linkCode)
		if capErr != nil {
			if h.logger != nil {
				h.logger.Error("visit cap check failed", zap.String("uid", linkCode), zap.Error(capErr))
			}
			renderErrorPage(c, http.StatusServiceUnavailable, errorPageUnavailable)
			return
		}
		if !allowed {
			if h.redirectFallback(c, fallbackExhausted, record) {
				return
			}
			renderErrorPage(c, http.StatusGone, errorPageExhausted)
			return
		}
	}

	// Conditional redirect rules (v1.16): the first matching enabled rule may
	// override the destination (device / language / country / IP / query, and
	// weighted A/B). Evaluated after the password gate and the atomic visit-cap
	// consume so one-time links keep their single-use semantics.
	target := h.resolveRedirectTarget(c, record, linkCode)

	// Extra path forwarding (v1.28): /<code>/docs/guide appends /docs/guide to
	// the destination when the link has forward_path enabled.
	if extraPath != "" {
		target = appendForwardPath(target, extraPath)
	}

	// Query parameter passthrough (v1.19): merge the visitor's query string into
	// the final target; parameters already present on the target win.
	if record.ForwardQuery {
		target = pkg.AppendForwardQuery(target, c.Request.URL.RawQuery)
	}

	// Conversion attribution (v1.21): tracked links carry a per-click id in the
	// destination query string (dwz_cid) that the drop-in /conv.js snippet posts
	// back with conversion events. Bots never receive an id and are never
	// credited.
	clickID := ""
	if record.ConvTrack && !isBot {
		if id, idErr := pkg.NewClickID(); idErr == nil {
			clickID = id
			target = pkg.AppendTrackingParam(target, "dwz_cid", id)
		} else if h.logger != nil {
			h.logger.Warn("click id generation failed", zap.Error(idErr))
		}
	}

	// Open Graph link previews (v1.19): when the link defines custom preview
	// metadata and the visitor is a crawler / chat link-previewer, answer with
	// an HTML page carrying og:* tags instead of a 302. Real browsers still 302.
	if (record.OGTitle != "" || record.OGDescription != "" || record.OGImage != "") && pkg.IsBotUserAgent(c.Request.UserAgent()) {
		h.renderLinkPreviewPage(c, record, target)
		return
	}

	// Interstitial page + pixel beacons (v1.31): when enabled, human visitors
	// first see a branded countdown page (meta refresh + continue button, no
	// scripts) that fires the configured image beacons before landing on the
	// target. Bots skip it so crawlers/link previews still see a direct 302.
	if record.InterstitialEnabled && !isBot {
		h.enqueueClick(c, record, linkCode, clickID, target)
		h.renderInterstitialPage(c, record, target, clickID)
		return
	}

	// Cache/privacy headers on the redirect response (v1.20 parity): PHP do.php
	// has always sent these on its 302, and now that do.php may delegate to
	// /r/:code both stacks must answer with the same anti-caching / no-referrer /
	// noindex headers (also asserted by php_entry_test).
	setRedirectPrivacyHeaders(c)

	// Enqueue click event (non-blocking)
	h.enqueueClick(c, record, linkCode, clickID, target)

	c.Redirect(http.StatusFound, target)
}

// enqueueClick queues one click event for the record. Shared by the plain
// redirect path and the interstitial page path so both count identically.
func (h *RedirectHandler) enqueueClick(c *gin.Context, record *model.ShortUrl, linkCode, clickID, target string) {
	if h.clickQueue == nil {
		return
	}
	utm := pkg.ExtractUTMParams(target)
	h.clickQueue.Enqueue(ClickEvent{
		ShortUrlID:  record.ID,
		WorkspaceID: record.WorkspaceID,
		UID:         linkCode,
		IP:          c.ClientIP(),
		UserAgent:   c.Request.UserAgent(),
		Referer:     c.GetHeader("Referer"),
		ClickID:     clickID,
		UTMSource:   utm.Source,
		UTMMedium:   utm.Medium,
		UTMCampaign: utm.Campaign,
		UTMTerm:     utm.Term,
		UTMContent:  utm.Content,
	})
}

// renderInterstitialPage serves the v1.31 branded interstitial with a
// script-free countdown (meta refresh + continue link) and the configured image
// beacons. nginx switches the CSP for these responses based on X-Dwz-Policy so
// external pixel images are allowed while scripts stay blocked.
func (h *RedirectHandler) renderInterstitialPage(c *gin.Context, record *model.ShortUrl, target, clickID string) {
	title := strings.TrimSpace(record.InterstitialTitle)
	if title == "" {
		title = strings.TrimSpace(record.Title)
	}
	if title == "" {
		title = "即将前往目标页面"
	}
	delay := record.InterstitialDelay
	if delay < 1 || delay > interstitialMaxDelay {
		delay = interstitialDefaultDelay
	}
	msg := strings.TrimSpace(record.InterstitialMessage)
	if msg == "" {
		msg = "页面将在 " + strconv.Itoa(delay) + " 秒后自动跳转，你也可以点击下方按钮立即继续。"
	}
	shortURL := ""
	if config.Get() != nil {
		shortURL = service.PublicShortURL(record.UID)
	}
	cid := clickID
	if cid == "" {
		if id, err := pkg.NewClickID(); err == nil {
			cid = id
		}
	}
	beacons := linkPixelBeacons(record.Pixels, target, shortURL, cid)
	pixelHTML := ""
	for _, u := range beacons {
		pixelHTML += `<img src="` + html.EscapeString(u) + `" width="1" height="1" alt="" referrerpolicy="no-referrer">` + "\n"
	}
	hostLine := ""
	if u, err := url.Parse(target); err == nil && u.Host != "" {
		hostLine = `<p class="slogan">目标站点：` + html.EscapeString(u.Host) + `</p>`
	}
	body := `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + html.EscapeString(title) + `</title>
<meta name="robots" content="noindex">
<meta name="referrer" content="no-referrer">
<meta http-equiv="refresh" content="` + strconv.Itoa(delay) + `;url=` + html.EscapeString(target) + `">
<style>` + brandPageCSS + `</style></head><body class="brand-page"><div class="card">
<p class="icon">🔗</p>
<h1>` + html.EscapeString(title) + `</h1>
<p class="sub">` + html.EscapeString(msg) + `</p>
<div class="actions"><a class="btn" href="` + html.EscapeString(target) + `" rel="noreferrer">立即继续</a></div>
` + hostLine + `
` + pixelHTML + `
<p class="slogan">短网址 · 一次生成，随处链接</p>
</div></body></html>`
	c.Header("Cache-Control", "no-store, private, max-age=0")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Robots-Tag", "noindex, nofollow")
	c.Header("X-Dwz-Policy", "interstitial")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(body))
}

// consumeVisit atomically consumes one visit for a capped link. It returns
// (false, nil) only when the cap is present and already reached.
func (h *RedirectHandler) consumeVisit(c *gin.Context, code string) (bool, error) {
	if h.db == nil {
		return true, nil
	}
	ctx := c.Request.Context()
	for attempt := 0; attempt < 2; attempt++ {
		res := h.db.WithContext(ctx).Exec(
			"UPDATE short_urls SET visit_count = visit_count + 1 WHERE uid = ? AND deleted_at IS NULL AND status = 1 AND max_visits IS NOT NULL AND visit_count < max_visits",
			code,
		)
		if res.Error != nil {
			return false, res.Error
		}
		if res.RowsAffected > 0 {
			return true, nil
		}
		var row struct {
			MaxVisits  *uint32
			VisitCount uint32
		}
		query := h.db.WithContext(ctx).Raw(
			"SELECT max_visits, visit_count FROM short_urls WHERE uid = ? AND deleted_at IS NULL LIMIT 1",
			code,
		).Scan(&row)
		if query.Error != nil {
			return false, query.Error
		}
		if query.RowsAffected == 0 {
			return false, nil
		}
		if row.MaxVisits == nil {
			// Cap removed after this request resolved a stale cache entry.
			return true, nil
		}
		if row.VisitCount >= *row.MaxVisits {
			return false, nil
		}
		// Lost a race with another UPDATE that may have released capacity;
		// retry once, then treat as exhausted to avoid over-serving.
	}
	return false, nil
}

// unlockCookieName returns the per-link password-unlock cookie name. Cookie
// names are HTTP tokens, so the slash in a multi-segment uid ("promo/2026") is
// replaced by "~" consistently for set and read.
func unlockCookieName(uid string) string {
	return "dwz_plink_" + strings.ReplaceAll(uid, "/", "~")
}

const unlockCookieTTL = 30 * 24 * time.Hour

// setPasswordUnlockCookie issues a signed "unlocked" cookie for a link. The HMAC
// is keyed with the member secret shared between PHP and Go, so both redirect
// paths honour the same cookie.
func setPasswordUnlockCookie(c *gin.Context, uid string) {
	secret := config.Get().JWT.MemberSecret
	if secret == "" {
		return
	}
	expiry := time.Now().Add(unlockCookieTTL).Unix()
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%s.%d", uid, expiry)
	token := fmt.Sprintf("%d.%x", expiry, mac.Sum(nil))
	// Secure 与管理员会话 cookie 走同一判定（F6）：只看 Request.TLS 会在
	// 反向代理终止 TLS 时恒为 false，而这枚 cookie 本身就是「已解锁」凭据。
	// Use net/http directly so SameSite=Lax is always emitted: the gin helper
	// leaves SameSite unset (browser-dependent), while PHP's do.php issues the
	// same cookie with SameSite=Lax. Both redirect paths must agree now that
	// do.php can delegate to /r/:code (v1.20).
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     unlockCookieName(uid),
		Value:    token,
		MaxAge:   int(unlockCookieTTL.Seconds()),
		Path:     "/",
		Secure:   pkg.RequestIsHTTPS(c),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// passwordUnlocked reports whether the request carries a valid unlock cookie.
func passwordUnlocked(c *gin.Context, uid string) bool {
	secret := config.Get().JWT.MemberSecret
	if secret == "" {
		return false
	}
	raw, err := c.Cookie(unlockCookieName(uid))
	if err != nil || raw == "" {
		return false
	}
	parts := strings.SplitN(raw, ".", 2)
	if len(parts) != 2 {
		return false
	}
	expiry, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > expiry {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%s.%d", uid, expiry)
	expected := fmt.Sprintf("%d.%x", expiry, mac.Sum(nil))
	return hmac.Equal([]byte(raw), []byte(expected))
}

// renderLinkPreviewPage serves the Open Graph preview document for crawlers and
// chat link-previewers when a link defines custom preview metadata (v1.19).
// Only escaped text + metadata are emitted: the external og:image URL is never
// embedded as an <img> (CSP img-src stays 'self' data:), crawlers read it from
// the meta tag.
func (h *RedirectHandler) renderLinkPreviewPage(c *gin.Context, record *model.ShortUrl, target string) {
	shortURL := service.PublicShortURL(record.UID)
	title := record.OGTitle
	if title == "" {
		title = record.Title
	}
	if title == "" {
		title = "短网址"
	}
	desc := record.OGDescription
	if desc == "" {
		desc = target
	}
	card := "summary"
	if record.OGImage != "" {
		card = "summary_large_image"
	}
	meta := `<meta property="og:title" content="` + html.EscapeString(title) + `">
<meta property="og:description" content="` + html.EscapeString(desc) + `">
<meta property="og:url" content="` + html.EscapeString(shortURL) + `">
<meta property="og:type" content="website">
<meta name="twitter:card" content="` + card + `">
<meta name="twitter:title" content="` + html.EscapeString(title) + `">
<meta name="twitter:description" content="` + html.EscapeString(desc) + `">`
	if record.OGImage != "" {
		meta += `
<meta property="og:image" content="` + html.EscapeString(record.OGImage) + `">
<meta name="twitter:image" content="` + html.EscapeString(record.OGImage) + `">`
	}
	body := `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + html.EscapeString(title) + `</title>
<meta name="robots" content="noindex">
` + meta + `
<style>` + brandPageCSS + `</style></head><body class="brand-page"><div class="card">
<h1>` + html.EscapeString(title) + `</h1>
<p>` + html.EscapeString(desc) + `</p>
<div class="actions"><a class="btn" href="` + html.EscapeString(target) + `">继续访问</a></div>
<p class="slogan">短网址 · 一次生成，随处链接</p>
</div></body></html>`
	c.Header("Cache-Control", "no-store, private, max-age=0")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(body))
}

// renderPasswordPage returns a lightweight, mobile-friendly unlock page. The
// form posts the password back to the same short URL; no third-party assets.
func renderPasswordPage(uid, errMsg string) string {
	// Escape every interpolation: callers may pass arbitrary strings in the
	// future, so treat them as untrusted (PHP's password_page_html does the same).
	safeErr := html.EscapeString(errMsg)
	title := "请输入访问密码"
	msg := ""
	if errMsg != "" {
		title = safeErr
		msg = `<p class="err">` + safeErr + `</p>`
	}
	// 样式来自共享的 assets/brand.css（见 brand_page_css.go），与 PHP 侧
	// password_page_html 使用同一份文本；不再各自拼一份 CSS，避免两条跳转路径漂移。
	return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + title + ` - 短网址</title>
<meta name="robots" content="noindex">
<style>` + brandPageCSS + `</style></head><body class="brand-page"><form class="card" method="post" action="">
<p class="lock">🔒</p><h1>此链接受密码保护</h1><p class="sub">请输入访问密码以继续</p>
` + msg + `<input type="password" name="password" placeholder="访问密码" required autofocus autocomplete="off">
<button type="submit">解锁访问</button>
<a class="brand" href="./">← 返回短网址首页</a>
</form></body></html>`
}

// Error page kinds. Kept as an enum so both the handler and tests can reference
// them without string matching.
type errorPageKind int

const (
	errorPageNotFound errorPageKind = iota
	errorPageExpired
	errorPageDisabled
	errorPageInvalidTarget
	errorPageNotStarted
	errorPageExhausted
	errorPageUnavailable
)

// errorPageContent maps a kind to the visitor-facing (title, description) pair.
// Expired/disabled are visitor-facing; invalid target is intended for the site
// owner but is shown to the visitor too (the owner is usually the one testing).
func errorPageContent(kind errorPageKind) (string, string, string) {
	switch kind {
	case errorPageExpired:
		return "这个短链已过期", "链接的有效期已结束。请联系分享者重新生成一条。", "⏳"
	case errorPageDisabled:
		return "这个短链已被停用", "分享者或平台已停用该链接。如有疑问请联系分享者。", "🚫"
	case errorPageInvalidTarget:
		return "这个短链暂时无法访问", "目标地址未通过安全检查（可能指向内网或非法站点）。如果这是你自己的链接，请重新创建。", "⚠️"
	case errorPageNotStarted:
		return "这个短链尚未生效", "短链尚未到生效时间，请稍后再访问。", "⏳"
	case errorPageExhausted:
		return "这个短链已达到访问次数上限", "该短链已达到分享者设置的访问次数上限。", "🚫"
	case errorPageUnavailable:
		return "服务暂时不可用", "服务器出了点问题，请稍后重试。", "🛠️"
	default:
		return "短链不存在", "这个短码没有对应的链接，可能输入有误或已被删除。", "🔍"
	}
}

// renderErrorPage writes a branded, dark-mode-aware error page instead of a bare
// text body. The short-link landing page is the first screen a visitor sees
// after clicking a shared link, so it carries the same brand as the homepage.
func renderErrorPage(c *gin.Context, status int, kind errorPageKind) {
	title, desc, icon := errorPageContent(kind)
	// Quote the request id on the error page: the response header is often lost
	// when visitors screenshot/report a broken link, and support can match this
	// line against the nginx access log / Go structured logs directly. The id is
	// validated by RequestID middleware, escaped again here for defence in depth.
	traceLine := ""
	if reqID := c.GetString(middleware.RequestIDContextKey); reqID != "" {
		traceLine = `<p class="trace">请求编号：` + html.EscapeString(reqID) + `</p>` + "\n"
	}
	body := `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + html.EscapeString(title) + ` - 短网址</title>
<meta name="robots" content="noindex">
<meta name="referrer" content="no-referrer">
<style>` + brandPageCSS + `</style></head><body class="brand-page"><div class="card">
<p class="icon">` + icon + `</p>
<h1>` + html.EscapeString(title) + `</h1>
<p>` + html.EscapeString(desc) + `</p>
<div class="actions">
<a class="btn" href="/">返回首页</a>
<a class="btn ghost" href="/#single">重新生成短链</a>
</div>
` + traceLine + `<p class="slogan">短网址 · 一次生成，随处链接</p>
</div></body></html>`
	c.Data(status, "text/html; charset=utf-8", []byte(body))
}

// Health is the public liveness/readiness probe.
//
// It used to answer 200 no matter what: the only signal was a nested DB/Redis
// block, and the response also leaked connection-pool counters and raw Redis
// error strings to anyone on the internet. An orchestrator reading the status
// code therefore always believed the service was fine, while DSN/host details
// travelled out unauthenticated.
//
// Now: the status code is meaningful (200 when the admin DB answers a ping,
// 503 otherwise), the body carries no internal detail, and the rich
// diagnostics remain on /metrics (restricted at the proxy) and the
// authenticated /admin/api/monitor endpoint.
func (h *RedirectHandler) Health(c *gin.Context) {
	healthy := true
	if h.db != nil {
		sqlDB, err := h.db.DB()
		if err != nil || sqlDB == nil {
			healthy = false
		} else {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
			if pingErr := sqlDB.PingContext(ctx); pingErr != nil {
				healthy = false
			}
			cancel()
		}
	}
	if healthy {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
		return
	}
	c.JSON(http.StatusServiceUnavailable, gin.H{"status": "degraded"})
}

// --- helpers ---

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || containsFold(s, substr))
}

func containsFold(s, substr string) bool {
	ls := []byte(s)
	lsub := []byte(substr)
	for i := 0; i+len(lsub) <= len(ls); i++ {
		match := true
		for j := 0; j < len(lsub); j++ {
			if toLower(ls[i+j]) != toLower(lsub[j]) {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func toLower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}
