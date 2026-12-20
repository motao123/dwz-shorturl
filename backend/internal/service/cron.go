package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"github.com/robfig/cron/v3"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// CronService manages scheduled background tasks.
type CronService struct {
	cron     *cron.Cron
	db       *gorm.DB
	publicDB *gorm.DB // public frontend DB (members) for expiry reminders
	logger   *zap.Logger
	email    *EmailService
	mu       sync.RWMutex
	lastRuns map[string]time.Time
	// runMu serialises admin-triggered runs with each other. It is deliberately
	// separate from mu: mu guards state that the tasks themselves read/write.
	runMu sync.Mutex

	// partition maintenance observability (guarded by mu)
	partitionLastRunAt      time.Time
	partitionCreatedLastRun int
	partitionLastError      string
	partitionLastErrorAt    time.Time
	partitionFailures       int
	partitionAlert          PartitionAlertFunc
	// webhookHook emits lifecycle webhook events from background tasks
	// (link.expired, link.health_broken). nil disables emission.
	webhookHook func(workspaceID uint64, event string, payload map[string]interface{})

	// deep violation scan state. A separate mutex keeps the (network-bound)
	// scan from holding s.mu while other callers read LastRun.
	deepMu         sync.Mutex
	deepScanCursor uint64

	// link health inspection state (network-bound, same isolation as deep scan).
	healthMu     sync.Mutex
	healthCursor uint64
}

// NewCronService creates and returns a CronService. Tasks are registered
// immediately but not started until Start() is called.
func NewCronService(db *gorm.DB, publicDB *gorm.DB, logger *zap.Logger, email *EmailService) *CronService {
	c := cron.New()

	svc := &CronService{
		cron:     c,
		db:       db,
		publicDB: publicDB,
		logger:   logger,
		email:    email,
		lastRuns: make(map[string]time.Time),
	}

	svc.registerTasks()

	return svc
}

// LastRun returns the last run time for a named task, or zero time if it has
// never run. Safe for concurrent access.
func (s *CronService) LastRun(name string) time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastRuns[name]
}

// markRun records a task execution time.
func (s *CronService) markRun(name string) {
	s.mu.Lock()
	s.lastRuns[name] = time.Now()
	s.mu.Unlock()
}

func (s *CronService) registerTasks() {
	// Task 1: Mark expired short URLs as status=2 (expired)
	// Runs every hour on the hour.
	if _, err := s.cron.AddFunc("0 * * * *", s.task("mark_expired", func() { s.markExpiredLinks() })); err != nil {
		s.logger.Error("failed to register mark-expired task", zap.Error(err))
	}

	// Task 2: Clean up old click_logs rows older than 90 days
	// Runs at 03:00 daily.
	if _, err := s.cron.AddFunc("0 3 * * *", s.task("cleanup_click_logs", func() { s.cleanupOldClickLogs() })); err != nil {
		s.logger.Error("failed to register click-log cleanup task", zap.Error(err))
	}

	// (The former aggregate_stats / cleanup_stats pair was removed: it wrote
	// stats_hourly every 10 minutes and pruned it nightly, but no query in the
	// repository ever read that table — stats.go aggregates click_logs directly.
	// A scheduled job that costs writes and disk while feeding nothing is worse
	// than no job: it looks like an optimisation that does not exist. The table
	// and its retention switch are dropped by
	// backend/migrations/drop_stats_hourly.sql.)

	// Task 5: Email members whose short links expire within 7 days.
	// Runs at 09:00 daily.
	if _, err := s.cron.AddFunc("0 9 * * *", s.task("remind_expiring", func() { s.remindExpiring() })); err != nil {
		s.logger.Error("failed to register expiry reminder task", zap.Error(err))
	}

	// Task 6: Reconcile the short_urls ↔ wjoy_log dual-write so a transient
	// write failure on one side no longer silently forks the data.
	// Runs every 30 minutes.
	if _, err := s.cron.AddFunc("*/30 * * * *", s.task("reconcile_dual_write", func() { s.reconcileDualWrite() })); err != nil {
		s.logger.Error("failed to register dual-write reconciliation task", zap.Error(err))
	}

	// Task 7: Keep the public wjoy_log.clicks counter in sync with
	// short_urls.clicks (the single source of truth), so the PHP stats page
	// shows Go-served clicks too. Runs daily at 04:00.
	if _, err := s.cron.AddFunc("0 4 * * *", s.task("reconcile_clicks", func() { s.reconcileClicks() })); err != nil {
		s.logger.Error("failed to register click-counter reconciliation task", zap.Error(err))
	}

	// Task 8: Ensure click_logs has a partition for the next two months so new
	// rows never fall into the catch-all p_future partition. Runs daily at 03:15.
	if _, err := s.cron.AddFunc("15 3 * * *", s.task("ensure_partitions", func() { s.ensureClickLogsPartitions() })); err != nil {
		s.logger.Error("failed to register partition maintenance task", zap.Error(err))
	}

	// Task 9: Deep violation detection. Re-scans a bounded batch of live links
	// every 6 hours, fetching each page through the SSRF-safe client and
	// flagging body keyword matches for human review. This also covers the
	// "existing link turns bad later" case that creation-time URL checks miss.
	if _, err := s.cron.AddFunc("0 */6 * * *", s.task("scan_violations_deep", func() { s.scanViolationsDeep() })); err != nil {
		s.logger.Error("failed to register deep violation scan task", zap.Error(err))
	}

	// Task 10: Prune audit logs older than the configured retention. Without
	// this the evidence table grows without bound on long-running installs.
	if _, err := s.cron.AddFunc("45 3 * * *", s.task("cleanup_audit_logs", func() { s.cleanupOldAuditLogs() })); err != nil {
		s.logger.Error("failed to register audit-log cleanup task", zap.Error(err))
	}

	// Task 11: Prune member login-device rows after 180 days (matches the
	// privacy policy retention statement). Runs daily at 03:50.
	if _, err := s.cron.AddFunc("50 3 * * *", s.task("cleanup_member_sessions", func() { s.cleanupMemberSessions() })); err != nil {
		s.logger.Error("failed to register member-session cleanup task", zap.Error(err))
	}

	// Task 12: Link health inspection (P1-5). Probes a bounded batch of active
	// links every 2 hours through the SSRF-safe client and records HTTP status /
	// errors for manual review. Never disables a link automatically.
	if _, err := s.cron.AddFunc("0 */2 * * *", s.task("check_link_health", func() { s.checkLinkHealth() })); err != nil {
		s.logger.Error("failed to register link health check task", zap.Error(err))
	}

	// Task 13: Prune finished webhook queue jobs older than 30 days.
	if _, err := s.cron.AddFunc("40 3 * * *", s.task("cleanup_webhook_jobs", func() { s.cleanupWebhookJobs() })); err != nil {
		s.logger.Error("failed to register webhook job cleanup task", zap.Error(err))
	}

	// Task 14 (v1.20): Deliver due scheduled analytics e-mail reports. Every 10
	// minutes so daily/weekly/monthly schedules fire close to their 09:00 slot.
	if _, err := s.cron.AddFunc("*/10 * * * *", s.task("send_report_schedules", func() { s.sendScheduledReports() })); err != nil {
		s.logger.Error("failed to register scheduled report task", zap.Error(err))
	}

	// Task 15 (v1.20): Remove uploaded OG preview images that are older than 24h
	// and no longer referenced by any short link (including soft-deleted rows).
	if _, err := s.cron.AddFunc("30 3 * * *", s.task("cleanup_og_images", func() { s.cleanupOGImages() })); err != nil {
		s.logger.Error("failed to register OG image cleanup task", zap.Error(err))
	}
}

// sendScheduledReports executes every enabled report schedule whose next_run_at
// has passed (bounded batch). RunReportSchedule advances next_run_at and records
// a status even when SMTP is not configured, so a misconfiguration never causes
// a retry storm.
func (s *CronService) sendScheduledReports() {
	if s.db == nil {
		return
	}
	now := time.Now()
	var due []model.ReportSchedule
	if err := s.db.Where("enabled = ? AND next_run_at <= ?", true, now).
		Order("next_run_at ASC").Limit(50).Find(&due).Error; err != nil {
		s.logger.Warn("send_report_schedules query failed", zap.Error(err))
		return
	}
	for i := range due {
		status := RunReportSchedule(s.db, s.email, &due[i], now)
		s.logger.Info("scheduled report processed",
			zap.Uint64("schedule_id", due[i].ID),
			zap.String("status", status))
	}
}

// cleanupOGImages deletes uploaded preview images with no remaining references.
func (s *CronService) cleanupOGImages() {
	if s.db == nil {
		return
	}
	removed, err := CleanupOrphanOGImages(s.db, time.Now().Add(-24*time.Hour), 500)
	if err != nil {
		s.logger.Warn("cleanup_og_images failed", zap.Error(err))
		return
	}
	if removed > 0 {
		s.logger.Info("cleanup_og_images completed", zap.Int("deleted", removed))
	}
}

// cleanupWebhookJobs removes terminal webhook_jobs rows older than 30 days.
// Pending / processing rows are never touched (the worker owns them).
func (s *CronService) cleanupWebhookJobs() {
	if s.db == nil {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -30)
	res := s.db.Where("status IN ? AND finished_at IS NOT NULL AND finished_at < ?", []string{"success", "failed"}, cutoff).
		Delete(&model.WebhookJob{})
	if res.Error != nil {
		s.logger.Warn("cleanup webhook_jobs failed", zap.Error(res.Error))
		return
	}
	s.logger.Info("cleanup webhook_jobs completed", zap.Int64("deleted", res.RowsAffected))
}

// cleanupMemberSessions deletes member_sessions rows that have been revoked
// or inactive for more than 180 days. Member JWTs live 24h, so an active row
// untouched for 180 days can never back a valid token again.
func (s *CronService) cleanupMemberSessions() {
	if s.publicDB == nil {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -180)
	res := s.publicDB.Exec("DELETE FROM member_sessions WHERE (revoked_at IS NOT NULL AND revoked_at < ?) OR (last_active_at < ?)", cutoff, cutoff)
	if res.Error != nil {
		s.logger.Warn("cleanup member_sessions failed", zap.Error(res.Error))
		return
	}
	s.logger.Info("cleanup member_sessions completed", zap.Int64("deleted", res.RowsAffected))
}

// Retention defaults for analytics tables. Both are overridable at runtime via
// system_configs so an operator can shorten or extend retention without a
// redeploy; an out-of-range or unparseable value falls back to the default
// rather than deleting more (or less) than intended.
const (
	defaultClickLogRetentionDays = 90
	// Audit logs are evidence: keep them longer than analytics (180 days) and
	// let operators tune the value from the config page.
	defaultAuditRetentionDays = 180

	// Guard rails: below 1 day the nightly job would erase fresh data, and a
	// value that large is almost certainly a typo.
	minRetentionDays = 1
	maxRetentionDays = 3650

	configKeyClickLogRetention = "analytics.click_logs_retention_days"
	configKeyAuditRetention    = "analytics.audit_log_retention_days"
)

// retentionDays resolves a retention override from system_configs, clamping it
// into the sane range and falling back to the caller's default. A missing row,
// an empty value, or a non-numeric value all mean "use the default" — never
// "delete nothing" or "delete everything".
func (s *CronService) retentionDays(key string, fallback int) int {
	var row model.SystemConfig
	err := s.db.Where("config_key = ?", key).First(&row).Error
	if err != nil || strings.TrimSpace(row.ConfigValue) == "" {
		return fallback
	}
	n, convErr := strconv.Atoi(strings.TrimSpace(row.ConfigValue))
	if convErr != nil {
		s.logger.Warn("retention config is not a number, using default",
			zap.String("key", key),
			zap.String("value", row.ConfigValue),
			zap.Int("default_days", fallback))
		return fallback
	}
	if n < minRetentionDays || n > maxRetentionDays {
		s.logger.Warn("retention config out of range, using default",
			zap.String("key", key),
			zap.Int("value", n),
			zap.Int("default_days", fallback))
		return fallback
	}
	return n
}

// safe wraps a background task body so a panic inside a cron job cannot crash
// the whole process (cron invokes jobs synchronously on its own goroutine).
func safe(name string, logger *zap.Logger, fn func()) func() {
	return func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("task panicked",
					zap.String("task", name),
					zap.Any("panic", r),
					zap.Stack("stack"))
			}
		}()
		fn()
	}
}

// taskLockName is the MySQL named mutex guarding a cron task across replicas.
// A single named lock would serialise unrelated tasks, and a per-task name means
// two replicas skip the SAME task while different tasks still run in parallel.
func taskLockName(task string) string { return "dwz_cron_" + task }

// tryTaskLock takes a non-blocking GET_LOCK on a pinned connection. A dedicated
// connection is required: the lock is per-session in MySQL, and running the
// task's queries off the pool would release it on whichever connection the
// pool hands out next.
//
// Non-blocking (timeout 0) is deliberate: if another replica is running this
// task right now, the correct behaviour is to skip this tick, not to queue
// behind it and then repeat the work twice.
func (s *CronService) tryTaskLock(task string) (func(), bool) {
	if s.db == nil {
		return func() {}, true
	}
	sqlDB, err := s.db.DB()
	if err != nil || sqlDB == nil {
		// No usable *sql.DB (unit tests with a stubbed dialector): run without
		// the cross-process guard rather than skipping every task.
		return func() {}, true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		s.logger.Warn("cron lock: cannot pin a connection, running unguarded",
			zap.String("task", task), zap.Error(err))
		return func() {}, true
	}
	var got sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, 0)", taskLockName(task)).Scan(&got); err != nil {
		_ = conn.Close()
		s.logger.Warn("cron lock: GET_LOCK failed, running unguarded",
			zap.String("task", task), zap.Error(err))
		return func() {}, true
	}
	if !got.Valid || got.Int64 != 1 {
		_ = conn.Close()
		return nil, false
	}
	return func() {
		_, _ = conn.ExecContext(context.Background(), "SELECT RELEASE_LOCK(?)", taskLockName(task))
		_ = conn.Close()
	}, true
}

// task wraps a scheduled job: panic-safe, cross-replica safe, and it records the
// run time only when it actually ran.
//
// Before this, a second backend replica ran every job as well: remind_expiring
// mailed the same member twice, aggregate_stats / reconcile_* raced on the same
// rows. cmd/migrate already guarded its DDL with GET_LOCK; cron had nothing.
func (s *CronService) task(name string, fn func()) func() {
	return safe(name, s.logger, func() {
		release, acquired := s.tryTaskLock(name)
		if !acquired {
			s.logger.Info("cron task skipped: another instance is running it",
				zap.String("task", name))
			return
		}
		defer release()
		s.markRun(name)
		fn()
	})
}

// Start begins the cron scheduler. This is non-blocking.
func (s *CronService) Start() {
	s.cron.Start()
	s.logger.Info("cron scheduler started")
}

// Stop gracefully stops the cron scheduler.
func (s *CronService) Stop() context.Context {
	s.logger.Info("stopping cron scheduler...")
	ctx := s.cron.Stop()
	<-ctx.Done()
	s.logger.Info("cron scheduler stopped")
	return ctx
}

// --- Task implementations ---

// markExpiredLinks sets status=2 for short_urls that have passed their
// expire_at timestamp and are still active (status=1), then emits a
// link.expired webhook event per newly expired link (workspace-scoped).
func (s *CronService) markExpiredLinks() {
	now := time.Now()
	var expired []model.ShortUrl
	if err := s.db.Select("id", "workspace_id", "uid", "title", "long_url", "expire_at", "status").
		Where("status = 1 AND expire_at IS NOT NULL AND expire_at < ?", now).
		Order("id ASC").Limit(2000).Find(&expired).Error; err != nil {
		s.logger.Error("mark-expired task failed", zap.Error(err))
		return
	}
	if len(expired) == 0 {
		return
	}
	ids := make([]uint64, 0, len(expired))
	for i := range expired {
		ids = append(ids, expired[i].ID)
	}
	result := s.db.Model(&model.ShortUrl{}).
		Where("id IN ? AND status = 1", ids).
		Update("status", 2)
	if result.Error != nil {
		s.logger.Error("mark-expired task failed", zap.Error(result.Error))
		return
	}
	if result.RowsAffected > 0 {
		s.logger.Info("marked expired links", zap.Int64("count", result.RowsAffected))
	}
	for i := range expired {
		link := expired[i]
		payload := map[string]interface{}{
			"id":        link.ID,
			"uid":       link.UID,
			"title":     link.Title,
			"long_url":  link.LongURL,
			"short_url": PublicShortURL(link.UID),
		}
		if link.ExpireAt != nil {
			payload["expire_at"] = link.ExpireAt
		}
		s.emitWebhook(link.WorkspaceID, "link.expired", payload)
	}
}

// cleanupOldClickLogs removes click_logs rows older than the configured
// retention period. The period used to be hard-coded to 90 days, which forced
// anyone needing shorter (privacy / disk) or longer (year-over-year analysis)
// retention to patch and redeploy; it is now read from system_configs on every
// run, so a change takes effect at the next nightly job with no restart.
func (s *CronService) cleanupOldClickLogs() {
	days := s.retentionDays(configKeyClickLogRetention, defaultClickLogRetentionDays)
	threshold := time.Now().AddDate(0, 0, -days)
	result := s.db.Where("created_at < ?", threshold).
		Delete(&model.ClickLog{})
	if result.Error != nil {
		s.logger.Error("click-log cleanup task failed", zap.Error(result.Error))
		return
	}
	if result.RowsAffected > 0 {
		s.logger.Info("cleaned up old click logs",
			zap.Int64("deleted", result.RowsAffected),
			zap.Time("threshold", threshold),
			zap.Int("retention_days", days),
		)
	}
}

func (s *CronService) cleanupOldAuditLogs() {
	days := s.retentionDays(configKeyAuditRetention, defaultAuditRetentionDays)
	threshold := time.Now().AddDate(0, 0, -days)
	result := s.db.Where("created_at < ?", threshold).Delete(&model.AuditLog{})
	if result.Error != nil {
		s.logger.Error("audit-log cleanup task failed", zap.Error(result.Error))
		return
	}
	if result.RowsAffected > 0 {
		s.logger.Info("cleaned up old audit_logs rows",
			zap.Int64("deleted", result.RowsAffected),
			zap.Time("threshold", threshold),
			zap.Int("retention_days", days),
		)
	}
}

// RunTask executes a named task synchronously (for admin-triggered runs and
// tests). Returns false when the name is unknown.
//
// Manual runs are serialised by runMu, NOT by s.mu: the tasks themselves take
// s.mu (notePartitionRun, markRun, partitionSnapshot), so holding the state
// lock across the call deadlocks the goroutine and — because every monitor
// endpoint then blocks on the same mutex — takes the whole admin API down.
func (s *CronService) RunTask(name string) (bool, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	var unknown bool
	switch name {
	case "mark_expired":
		s.markExpiredLinks()
	case "cleanup_click_logs":
		s.cleanupOldClickLogs()
	case "remind_expiring":
		s.remindExpiring()
	case "reconcile_dual_write":
		s.reconcileDualWrite()
	case "reconcile_clicks":
		s.reconcileClicks()
	case "ensure_partitions":
		s.ensureClickLogsPartitions()
	case "cleanup_audit_logs":
		s.cleanupOldAuditLogs()
	case "scan_violations_deep":
		s.scanViolationsDeep()
	case "check_link_health":
		s.checkLinkHealth()
	case "cleanup_webhook_jobs":
		s.cleanupWebhookJobs()
	default:
		unknown = true
	}
	if unknown {
		return false, fmt.Errorf("unknown task: %s", name)
	}
	s.markRun(name)
	return true, nil
}

const (
	// Bound one scan pass so a large installation cannot monopolise the worker.
	// With a cursor that advances across passes, every live link is eventually
	// re-checked without a full-table fetch in a single run.
	deepScanBatchSize = 100
	deepScanSource    = "deep_scan"
)

// scanViolationsDeep performs one bounded pass of deep content inspection.
// It only creates review records; it never disables a link automatically,
// because body keyword matches have a real false-positive rate.
func (s *CronService) scanViolationsDeep() {
	if s.db == nil || s.publicDB == nil {
		s.logger.Debug("deep violation scan skipped: database not configured")
		return
	}
	if !s.deepMu.TryLock() {
		s.logger.Warn("deep violation scan skipped: previous pass still running")
		return
	}
	defer s.deepMu.Unlock()

	keywords := pkg.BlockedKeywords()
	if len(keywords) == 0 {
		return
	}

	query := func(cursor uint64) ([]model.ShortUrl, error) {
		var links []model.ShortUrl
		q := s.db.Where("status = 1 AND id > ?", cursor).Order("id ASC").Limit(deepScanBatchSize)
		// Respect expiry: no point fetching a page nobody can reach any more.
		q = q.Where("expire_at IS NULL OR expire_at > ?", time.Now())
		err := q.Find(&links).Error
		return links, err
	}

	links, err := query(s.deepScanCursor)
	if err != nil {
		s.logger.Error("deep violation scan: query failed", zap.Error(err))
		return
	}
	if len(links) == 0 && s.deepScanCursor != 0 {
		// Wrap around so old links are re-checked on later passes.
		s.deepScanCursor = 0
		links, err = query(0)
		if err != nil {
			s.logger.Error("deep violation scan: wrapped query failed", zap.Error(err))
			return
		}
	}

	for _, link := range links {
		res, matched, err := pkg.ScanPageBody(link.LongURL, keywords)
		if err != nil {
			s.logger.Debug("deep violation scan: fetch failed",
				zap.String("uid", link.UID), zap.Error(err))
			continue
		}
		if !matched {
			continue
		}

		var existing int64
		if err := s.publicDB.Model(&model.ViolationReview{}).
			Where("url = ? AND source = ?", link.LongURL, deepScanSource).
			Count(&existing).Error; err != nil {
			s.logger.Warn("deep violation scan: dedupe check failed", zap.Error(err))
			continue
		}
		if existing > 0 {
			continue
		}

		review := model.ViolationReview{
			URL:      link.LongURL,
			Reason:   truncateDeepReason("正文关键词命中: " + res.Keyword),
			Source:   deepScanSource,
			Reviewed: 0,
		}
		if err := s.publicDB.Create(&review).Error; err != nil {
			s.logger.Error("deep violation scan: failed to record review",
				zap.String("uid", link.UID), zap.Error(err))
			continue
		}
		s.logger.Warn("deep violation scan flagged link for review",
			zap.String("uid", link.UID), zap.String("keyword", res.Keyword))
	}

	if len(links) > 0 {
		s.deepScanCursor = links[len(links)-1].ID
	}
}

// truncateDeepReason keeps the reason within the violation_reviews.reason
// column (size 64) by counting runes, so a multi-byte keyword is never cut in
// the middle of a character.
func truncateDeepReason(reason string) string {
	const maxRunes = 60
	runes := []rune(reason)
	if len(runes) <= maxRunes {
		return reason
	}
	return string(runes[:maxRunes])
}

const (
	// Bound one health pass so a large installation cannot monopolise the
	// worker; the cursor walks the table across passes.
	linkHealthBatchSize = 20
	linkHealthWorkers   = 4
)

// checkLinkHealth performs one bounded pass of destination health probing
// (P1-5). Each pass checks up to linkHealthBatchSize active, unexpired links
// in id order, advancing a cursor that wraps around so every live link is
// eventually re-checked without a full-table scan in one run.
//
// Results are observations only: a broken destination is stored on the row for
// the admin list/health card/todo, never auto-disabled.
func (s *CronService) checkLinkHealth() {
	if s.db == nil {
		return
	}
	if !s.healthMu.TryLock() {
		s.logger.Warn("link health check skipped: previous pass still running")
		return
	}
	defer s.healthMu.Unlock()

	now := time.Now()
	loadBatch := func(cursor uint64) ([]model.ShortUrl, error) {
		var links []model.ShortUrl
		err := s.db.Where("status = 1 AND (expire_at IS NULL OR expire_at > ?) AND id > ?", now, cursor).
			Order("id ASC").Limit(linkHealthBatchSize).Find(&links).Error
		return links, err
	}
	links, err := loadBatch(s.healthCursor)
	if err != nil {
		s.logger.Error("link health check: query failed", zap.Error(err))
		return
	}
	if len(links) == 0 && s.healthCursor != 0 {
		// Wrap around so old links are re-checked on later passes.
		s.healthCursor = 0
		links, err = loadBatch(0)
		if err != nil {
			s.logger.Error("link health check: wrapped query failed", zap.Error(err))
			return
		}
	}
	if len(links) == 0 {
		return
	}

	client := pkg.NewLinkHealthClient()
	sem := make(chan struct{}, linkHealthWorkers)
	var wg sync.WaitGroup
	var mu sync.Mutex
	counts := map[string]int{}
	for i := range links {
		link := links[i]
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()

			res := pkg.CheckLinkHealth(context.Background(), client, link.LongURL)
			status, failCount := pkg.ClassifyLinkHealth(res, link.HealthFailCount)
			updates := map[string]interface{}{
				"health_status":      status,
				"health_http_status": res.HTTPStatus,
				"health_error":       pkg.HealthErrorText(res),
				"health_final_url":   res.FinalURL,
				"health_fail_count":  failCount,
				"health_checked_at":  time.Now(),
			}
			if err := s.db.Model(&model.ShortUrl{}).
				Where("id = ? AND deleted_at IS NULL", link.ID).
				UpdateColumns(updates).Error; err != nil {
				s.logger.Warn("link health check: update failed", zap.String("uid", link.UID), zap.Error(err))
				return
			}
			mu.Lock()
			counts[status]++
			mu.Unlock()
			if status == pkg.HealthStatusBroken && link.HealthStatus != pkg.HealthStatusBroken {
				s.logger.Warn("link health check flagged broken destination",
					zap.String("uid", link.UID),
					zap.Int("http_status", res.HTTPStatus),
					zap.String("error", pkg.HealthErrorText(res)))
				s.emitWebhook(link.WorkspaceID, "link.health_broken", map[string]interface{}{
					"id":          link.ID,
					"uid":         link.UID,
					"title":       link.Title,
					"long_url":    link.LongURL,
					"short_url":   PublicShortURL(link.UID),
					"http_status": res.HTTPStatus,
					"error":       pkg.HealthErrorText(res),
					"final_url":   res.FinalURL,
				})
			}
		}()
	}
	wg.Wait()
	s.healthCursor = links[len(links)-1].ID
	s.logger.Info("link health check pass finished",
		zap.Int("checked", len(links)),
		zap.Int("healthy", counts[pkg.HealthStatusHealthy]),
		zap.Int("warning", counts[pkg.HealthStatusWarning]),
		zap.Int("broken", counts[pkg.HealthStatusBroken]))
}

// remindExpiring emails members whose short links expire within 7 days. Each
// link is reminded at most once (guarded by reminder_sent_at). The email is
// sent to the member's address and lists their expiring links.
func (s *CronService) remindExpiring() {
	if s.email == nil || !s.email.Enabled() {
		s.logger.Debug("expiry reminder skipped: smtp not configured")
		return
	}
	now := time.Now()
	window := now.AddDate(0, 0, 7)

	type linkRow struct {
		MemberID uint64
		UID      string
		LongURL  string
		ExpireAt *time.Time
	}
	// Query expiring links from the admin DB (short_urls).
	var rows []linkRow
	err := s.db.Table("short_urls").
		Select("member_id, uid, long_url, expire_at").
		Where("deleted_at IS NULL AND status = 1").
		Where("expire_at IS NOT NULL AND expire_at >= ? AND expire_at <= ?", now, window).
		Where("reminder_sent_at IS NULL").
		Scan(&rows).Error
	if err != nil {
		s.logger.Error("expiry reminder query failed", zap.Error(err))
		return
	}
	if len(rows) == 0 {
		return
	}

	// Resolve member emails/usernames from the public DB (members) in one batch.
	emailMap := map[uint64]string{}
	nameMap := map[uint64]string{}
	if s.publicDB != nil {
		memberIDs := make([]uint64, 0, len(rows))
		seen := map[uint64]bool{}
		for _, r := range rows {
			if !seen[r.MemberID] {
				seen[r.MemberID] = true
				memberIDs = append(memberIDs, r.MemberID)
			}
		}
		type memRow struct {
			ID       uint64
			Email    string
			Username string
		}
		var mems []memRow
		if err := s.publicDB.Table("members").Where("id IN ?", memberIDs).Scan(&mems).Error; err != nil {
			s.logger.Error("expiry reminder member lookup failed", zap.Error(err))
			return
		}
		for _, m := range mems {
			emailMap[m.ID] = m.Email
			nameMap[m.ID] = m.Username
		}
	}

	// Group by member.
	byMember := map[uint64]*struct {
		Email    string
		Username string
		Links    []linkRow
	}{}
	for _, r := range rows {
		g, ok := byMember[r.MemberID]
		if !ok {
			g = &struct {
				Email    string
				Username string
				Links    []linkRow
			}{Email: emailMap[r.MemberID], Username: nameMap[r.MemberID]}
			byMember[r.MemberID] = g
		}
		g.Links = append(g.Links, r)
	}

	sent := 0
	failed := 0
	for mid, g := range byMember {
		if g.Email == "" {
			continue
		}
		subject := fmt.Sprintf("您的 %d 条短链即将过期", len(g.Links))
		var b strings.Builder
		fmt.Fprintf(&b, "尊敬的 %s，您好：\n\n以下短链将在 7 天内过期，请及时续期以免失效：\n\n", g.Username)
		for _, l := range g.Links {
			exp := "未知"
			if l.ExpireAt != nil {
				exp = l.ExpireAt.Format("2006-01-02 15:04")
			}
			fmt.Fprintf(&b, "· %s（%s）到期时间：%s\n", l.LongURL, l.UID, exp)
		}
		// 会员中心链接只在配置了站点地址时才写：硬编码域名会把运维的用户送到别人的站（#20）。
		if base := emailBaseURL(); base != "" {
			fmt.Fprintf(&b, "\n登录会员中心可一键续期：%s/member/\n", base)
		}
		b.WriteString("\n—— 短网址")

		// Bulk reminders go through the bounded async queue (retries + timeout)
		// so one slow SMTP host does not serialize/block the daily cron job.
		if err := s.email.EnqueueKind("expiry_reminder", g.Email, subject, b.String()); err != nil {
			s.logger.Error("expiry reminder email enqueue failed",
				zap.Uint64("member_id", mid),
				zap.String("to", maskEmail(g.Email)),
				zap.Error(err))
			failed++
			continue
		}
		// Mark all this member's reminded links.
		for _, l := range g.Links {
			if err := s.db.Table("short_urls").Where("uid = ?", l.UID).Update("reminder_sent_at", now).Error; err != nil {
				s.logger.Warn("mark reminder failed", zap.String("uid", l.UID), zap.Error(err))
			}
		}
		sent++
	}
	s.logger.Info("expiry reminder done", zap.Int("members", sent), zap.Int("failed", failed), zap.Int("links", len(rows)))
}

// reconcileClicks syncs the public wjoy_log.clicks counter from the admin
// short_urls.clicks (single source of truth). The PHP redirect path increments
// both, but the Go /r/:code path only increments short_urls.clicks, so without
// this the PHP-era stats page would undercount Go-served clicks.
func (s *CronService) reconcileClicks() {
	if s.publicDB == nil {
		s.logger.Debug("click-counter reconciliation skipped: public_db not configured")
		return
	}
	type clickRow struct {
		UID    string
		Clicks int64
	}
	var rows []clickRow
	if err := s.db.Table("short_urls").
		Select("uid, clicks").
		Where("deleted_at IS NULL").
		Scan(&rows).Error; err != nil {
		s.logger.Error("click-counter reconcile: short_urls scan failed", zap.Error(err))
		return
	}
	if len(rows) == 0 {
		return
	}
	synced := 0
	for _, r := range rows {
		res := s.publicDB.Table("wjoy_log").
			Where("uid = ? AND clicks <> ?", r.UID, r.Clicks).
			Update("clicks", r.Clicks)
		if res.Error != nil {
			s.logger.Error("click-counter reconcile: wjoy_log update failed", zap.String("uid", r.UID), zap.Error(res.Error))
			continue
		}
		synced += int(res.RowsAffected)
	}
	if synced > 0 {
		s.logger.Info("click-counter reconcile done", zap.Int("rows_synced", synced), zap.Int("total", len(rows)))
	}
}

// --- click_logs partition introspection ---------------------------------
//
// Every statement below is a package-level constant: the information_schema
// reads take the table name as a bound parameter and the schema is resolved by
// MySQL's own DATABASE(), so no caller-supplied string is ever concatenated
// into SQL text. The DDL that has to interpolate an identifier (MySQL rejects
// placeholders there) is guarded by validatePartitionName instead.

// partitionTableName is the only table whose partitions are inspected here.
const partitionTableName = "click_logs"

// selectPartitionRowsStmt lists the partition shape of a table.
const selectPartitionRowsStmt = `SELECT PARTITION_NAME,
		PARTITION_METHOD,
		PARTITION_DESCRIPTION,
		TABLE_ROWS
	   FROM information_schema.PARTITIONS
	  WHERE TABLE_SCHEMA = DATABASE()
	    AND TABLE_NAME = ?
	  ORDER BY PARTITION_ORDINAL_POSITION`

// selectLatestPartitionStmt is the cheap "newest monthly partition" probe.
const selectLatestPartitionStmt = `SELECT MAX(PARTITION_NAME) FROM information_schema.PARTITIONS
	   WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?
	     AND PARTITION_NAME REGEXP ?`

// monthPartitionNamePattern is the parameter for the REGEXP above, kept next to
// it so the two can never drift apart.
const monthPartitionNamePattern = "^p[0-9]{6}$"

// clickLogsPartitions reads the partition rows of click_logs.
func (s *CronService) clickLogsPartitions() ([]partitionRow, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not configured")
	}
	var rows []partitionRow
	if err := s.db.Raw(selectPartitionRowsStmt, partitionTableName).Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// selectFutureRowsAfterStmt counts the rows stranded in the catch-all: those
// whose created_at is past the newest monthly partition's upper bound. The
// partition name and cut-off are the only two inputs and both are bound
// parameters (the cut-off is a TO_DAYS value, see partitionCoveredUntil).
const selectFutureRowsAfterStmt = `SELECT COUNT(*) FROM click_logs PARTITION (p_future)
	   WHERE TO_DAYS(created_at) > ?`

// clickLogsPartitionStatus probes whether cut-off detection can run at all.
func (s *CronService) clickLogsPartitionStatus() (bool, error) {
	if s.db == nil {
		return false, fmt.Errorf("database not configured")
	}
	var latest *string
	if err := s.db.Raw(selectLatestPartitionStmt, partitionTableName, monthPartitionNamePattern).
		Scan(&latest).Error; err != nil {
		return false, err
	}
	return true, nil
}

// monthBoundaryLayout is how a RANGE partition's TO_DAYS bound is stored.
const monthBoundaryLayout = "2006-01-02"

// partitionCutoff returns the "if a row lands in p_future it must not be newer
// than this" date, expressed in TO_DAYS units exactly like the schema's
// VALUES LESS THAN. It is partitionCoveredUntil applied to the newest monthly
// partition, so the monitor and any other caller cannot disagree about where
// the covered window ends.
func (s *CronService) partitionCutoff() (int64, bool) {
	rows, err := s.clickLogsPartitions()
	if err != nil {
		return 0, false
	}
	latest, ok := latestMonthPartition(rows)
	if !ok {
		return 0, false
	}
	return partitionCoveredUntil(rows, latest)
}

// latestMonthPartition returns the name of the newest pYYYYMM partition in the
// row set ("" when there is none).
func latestMonthPartition(rows []partitionRow) (string, bool) {
	var latest time.Time
	found := false
	for _, r := range rows {
		if r.PartitionName == nil {
			continue
		}
		t, ok := parseMonthPartition(*r.PartitionName)
		if !ok {
			continue
		}
		if !found || t.After(latest) {
			latest, found = t, true
		}
	}
	if !found {
		return "", false
	}
	return latest.Format("p200601"), true
}

// partitionCoveredUntil turns a month partition's information_schema upper bound
// into the last TO_DAYS value that partition still covers.
//
// The bound is the first day of the FOLLOWING month, so the covered window ends
// one day earlier. Reading the value back from PARTITION_DESCRIPTION (metadata
// written by MySQL, not a string this package built) means a partition that was
// re-created or repaired by hand is still measured by its real bound. ok is
// false when the name is unknown or the bound is not parseable; callers must
// then skip the check rather than invent a date.
func partitionCoveredUntil(rows []partitionRow, month string) (int64, bool) {
	boundary, ok := partitionBoundaryTO_DAYS(rows, month)
	if !ok || boundary <= 0 {
		return 0, false
	}
	return boundary - 1, true
}

// partitionBoundaryTO_DAYS extracts the TO_DAYS upper bound of one month
// partition from the information_schema row set.
func partitionBoundaryTO_DAYS(rows []partitionRow, name string) (int64, bool) {
	for _, r := range rows {
		if r.PartitionName == nil || *r.PartitionName != name || r.PartitionDescription == nil {
			continue
		}
		return parseTO_DAYS(*r.PartitionDescription)
	}
	return 0, false
}

// parseTO_DAYS converts a partition description like TO_DAYS('2026-10-01') (or
// the bare 739736 MySQL may report) into its numeric value.
func parseTO_DAYS(desc string) (int64, bool) {
	desc = strings.TrimSpace(desc)
	if open := strings.Index(desc, "TO_DAYS("); open >= 0 {
		desc = desc[open+len("TO_DAYS("):]
		desc = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(desc, ")"), "'"))
		desc = strings.Trim(desc, "'")
		if t, err := time.ParseInLocation(monthBoundaryLayout, desc, time.Local); err == nil {
			return timeToDays(t), true
		}
		return 0, false
	}
	n, err := strconv.ParseInt(strings.Trim(desc, "'"), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// mysqlEpochToDays is MySQL's TO_DAYS() value for the Unix epoch: MySQL counts
// days from year 0, day 0, and 1970-01-01 is its 719528th day. Verified against
// two values from the MySQL manual (TO_DAYS('2007-10-07') = 733321 and
// TO_DAYS('2008-10-07') = 733687) as well as the epoch.
const mysqlEpochToDays = 719528

// timeToDays converts a date to the same TO_DAYS() scale the schema stores its
// RANGE partition bounds in, so an upper bound from information_schema can be
// compared against "now". Both sides go through this one conversion, so the
// constant above cancels out of every comparison and only needs to be right in
// the sense of matching MySQL - which the anchors in the test pin down.
func timeToDays(t time.Time) int64 {
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	epoch := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	return int64(d.Sub(epoch).Hours()/24) + mysqlEpochToDays
}

// Partition maintenance: coverage state, idempotent catch-up and alerting.
//
// click_logs is RANGE partitioned by month, and the catch-all p_future
// partition is split with REORGANIZE as the calendar advances. That task used
// to only write a log line, so a failing ALTER (DDL lock, full disk, revoked
// privilege, MySQL version differences) was invisible: month partitions ran
// out, every new row fell into p_future and the table silently degraded into
// one huge unpartitioned table, breaking partition pruning for both stats
// queries and the retention cleanup. The state below is what makes that
// observable and self-healing.

const (
	// partitionAheadMonths is how many months ahead of "now" must already have
	// a dedicated partition. This is the coverage target: if the newest monthly
	// partition is further back than now + partitionAheadMonths, new rows are
	// at risk of landing in p_future.
	partitionAheadMonths = 2
	// partitionAlertThreshold is the number of consecutive failures before the
	// monitor raises a hard (critical) alert.
	partitionAlertThreshold = 2
	// partitionMaxAheadMonths bounds the manual "catch up to N months" request.
	partitionMaxAheadMonths = 12
)

// partitionMismatch carries the "the table exists, but it is not the partitioned
// shape we expect" cases detected during inspection.
const (
	partitionMismatchNotPartitioned = "table_not_partitioned"
	partitionMismatchNoFuture       = "future_partition_missing"
)

// PartitionStatus describes how far click_logs monthly RANGE partitions
// currently reach, plus the last maintenance outcome. It is exposed through the
// monitor API so a silently-failing ALTER TABLE no longer hides behind a log
// line.
type PartitionStatus struct {
	Table string `json:"table"`
	// Available is false when the table is missing or not RANGE partitioned.
	Available bool `json:"available"`
	// Months is the sorted list of monthly partitions (pYYYYMM) that exist.
	Months []string `json:"months"`
	// EarliestMonth / LatestMonth bound the monthly partition range.
	EarliestMonth string `json:"earliest_month"`
	LatestMonth   string `json:"latest_month"`
	// RequiredMonth is the horizon that must exist (now + partitionAheadMonths).
	RequiredMonth string `json:"required_month"`
	// BehindMonths is how many months the coverage lags the horizon; 0 = healthy.
	BehindMonths int `json:"behind_months"`
	// PendingMonths lists the months the next reconcile would create.
	PendingMonths []string `json:"pending_months"`
	// FutureRows counts rows in p_future and FutureRatio is its share of the
	// table (4 decimals). Sustained growth means new rows are no longer landing
	// in a real monthly partition.
	FutureRows  int64   `json:"future_rows"`
	TotalRows   int64   `json:"total_rows"`
	FutureRatio float64 `json:"future_ratio"`
	// UncoveredRows counts rows in p_future whose click time is NEWER than the
	// newest monthly partition's upper bound. Those rows are outside the range
	// monthly maintenance can ever re-file: REORGANIZE only splits a month whose
	// boundary is above them, so they stay in the catch-all (and stay unpruned)
	// until someone extends coverage past them. Growth here means the catch-all
	// has become a data-loss surface, not just a scheduling lag.
	UncoveredRows int64 `json:"uncovered_rows"`
	// CoveredUntil is the newest created_at (in MySQL TO_DAYS units) that still
	// belongs to a monthly partition; a p_future row past it is stranded.
	CoveredUntil int64 `json:"covered_until,omitempty"`
	// HasFuture is true when the p_future catch-all exists; REORGANIZE needs it.
	HasFuture bool `json:"has_future"`
	// Mismatch names a structural problem ("table_not_partitioned",
	// "future_partition_missing"), empty when the shape is as expected.
	Mismatch string `json:"mismatch,omitempty"`
	Healthy  bool   `json:"healthy"`
	// LastError is the most recent maintenance failure (empty when healthy).
	LastError string `json:"last_error,omitempty"`
	// LastErrorAt is when the last failure happened.
	LastErrorAt *time.Time `json:"last_error_at,omitempty"`
	// LastRunAt is the most recent successful/attempted maintenance run.
	LastRunAt *time.Time `json:"last_run_at,omitempty"`
	// CreatedLastRun is how many partitions the last run created.
	CreatedLastRun int `json:"created_last_run"`
	// ConsecutiveFailures drives alerting: >= alertThreshold marks the task as
	// failing so the monitor flags it red instead of silently succeeding.
	ConsecutiveFailures int `json:"consecutive_failures"`
	// Failing is the alert signal (consecutive failures past the threshold or a
	// structural mismatch that blocks maintenance).
	Failing bool `json:"failing"`
	// AlertLevel is "ok", "warning" or "critical" for the monitor badge.
	AlertLevel string `json:"alert_level"`
	// Alerts lists every reason behind AlertLevel, human readable.
	Alerts []string `json:"alerts,omitempty"`
}

// InspectClickLogsPartitions reports the current partition coverage without
// mutating anything. Used by the monitor endpoint and by tests. It never
// returns nil and never panics on a missing database: the read-only monitor
// path has to keep rendering even while the DB is unavailable.
func (s *CronService) InspectClickLogsPartitions() *PartitionStatus {
	return inspectPartitionStatus(s.db, s.logger, s.partitionSnapshot(), time.Now())
}

// partitionSnapshot is the maintenance bookkeeping recorded by notePartitionRun.
type partitionSnapshot struct {
	lastRunAt      time.Time
	createdLastRun int
	lastError      string
	lastErrorAt    time.Time
	failures       int
}

func (s *CronService) partitionSnapshot() partitionSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return partitionSnapshot{
		lastRunAt:      s.partitionLastRunAt,
		createdLastRun: s.partitionCreatedLastRun,
		lastError:      s.partitionLastError,
		lastErrorAt:    s.partitionLastErrorAt,
		failures:       s.partitionFailures,
	}
}

// inspectPartitionStatus is the pure, DB-shape-agnostic core of the inspection
// so it can be unit-tested: every branch is driven by the row set it is handed.
func inspectPartitionStatus(db *gorm.DB, logger *zap.Logger, snap partitionSnapshot, now time.Time) *PartitionStatus {
	st := &PartitionStatus{Table: "click_logs"}
	if logger == nil {
		logger = zap.NewNop()
	}

	// Report the last maintenance outcome first so it survives even when the
	// coverage query below cannot run (DB down / not configured).
	st.LastError = snap.lastError
	st.ConsecutiveFailures = snap.failures
	if !snap.lastErrorAt.IsZero() {
		t := snap.lastErrorAt
		st.LastErrorAt = &t
	}
	if !snap.lastRunAt.IsZero() {
		t := snap.lastRunAt
		st.LastRunAt = &t
	}
	st.CreatedLastRun = snap.createdLastRun

	if db == nil {
		// A nil *gorm.DB would panic on the query below; the read-only monitor
		// path must keep rendering while the DB is unavailable.
		st.LastError = orDefault(st.LastError, "database not configured")
		st.AlertLevel = "critical"
		st.Alerts = []string{"数据库未配置，无法检查 click_logs 分区"}
		st.Failing = true
		return st
	}

	var rows []partitionRow
	// The table name is a bound parameter and the schema is DATABASE(), so the
	// statement text is a constant that carries no caller input.
	err := db.Raw(selectPartitionRowsStmt, partitionTableName).Scan(&rows).Error
	if err != nil {
		// Coverage is unknown, but the last known failure bookkeeping stays
		// visible so an operator still sees why maintenance broke.
		st.LastError = "partition check failed: " + err.Error()
		st.AlertLevel = "critical"
		st.Alerts = append(st.Alerts, "分区状态查询失败："+err.Error())
		st.Failing = true
		return st
	}
	if len(rows) == 0 {
		// information_schema knows nothing about click_logs: table missing.
		st.LastError = orDefault(st.LastError, "click_logs 表不存在")
		st.AlertLevel = "critical"
		st.Alerts = append(st.Alerts, "click_logs 表不存在，无法进行分区维护")
		st.Failing = true
		return st
	}

	st.Available = true
	for _, r := range rows {
		if r.PartitionMethod == nil || *r.PartitionMethod != "RANGE" {
			st.Available = false
		}
		if r.PartitionName == nil {
			continue
		}
		name := *r.PartitionName
		if isFuturePartition(name, r.PartitionDescription) {
			st.HasFuture = true
		}
		if t, ok := parseMonthPartition(name); ok {
			st.Months = append(st.Months, name)
			if st.EarliestMonth == "" || t.Before(parseMonthValue(st.EarliestMonth)) {
				st.EarliestMonth = name
			}
			if st.LatestMonth == "" || t.After(parseMonthValue(st.LatestMonth)) {
				st.LatestMonth = name
			}
		}
		if r.TableRows != nil {
			st.TotalRows += *r.TableRows
			if isFuturePartition(name, r.PartitionDescription) {
				st.FutureRows += *r.TableRows
			}
		}
	}
	sort.Strings(st.Months)

	required := monthStart(now.AddDate(0, partitionAheadMonths, 0))
	st.RequiredMonth = required.Format("200601")

	var latest time.Time
	if st.LatestMonth != "" {
		latest = parseMonthValue(st.LatestMonth)
	}
	st.PendingMonths = pendingPartitionMonths(latest, now, partitionAheadMonths)
	st.BehindMonths = len(st.PendingMonths)
	if latest.IsZero() {
		st.BehindMonths = monthsBetween(monthStart(now), required) + 1
	}

	if st.TotalRows > 0 {
		st.FutureRatio = float64(st.FutureRows) / float64(st.TotalRows)
	}

	// p_future rows that sit ABOVE the newest month's bound cannot be moved back
	// into a month partition by REORGANIZE (it can only split a boundary above
	// them), so they are counted separately: this is the difference between "the
	// calendar ran ahead" and "rows are stranded".
	//
	// The partitioning function is TO_DAYS(created_at) (see schema.sql), so the
	// same expression is used here; created_at is NOT NULL by schema, and a row
	// that somehow has no value can never compare as "after the bound".
	if st.HasFuture && st.FutureRows > 0 && st.LatestMonth != "" {
		coveredUntil, ok := partitionCoveredUntil(rows, st.LatestMonth)
		st.CoveredUntil = coveredUntil
		if ok {
			var uncovered int64
			if err := db.Raw(selectFutureRowsAfterStmt, partitionTableName, st.CoveredUntil).Scan(&uncovered).Error; err != nil {
				// Measurement failed: keep the field at 0 rather than fail the
				// whole inspection, the coverage part is still valid.
				logger.Warn("click_logs p_future cut-off check failed", zap.String("table", st.Table), zap.Error(err))
			} else {
				st.UncoveredRows = uncovered
			}
		}
	}

	// Structural problems have to be reported separately from "just behind":
	// maintenance cannot run at all without RANGE partitioning and p_future.
	if !st.Available {
		st.Mismatch = partitionMismatchNotPartitioned
	} else if !st.HasFuture {
		st.Mismatch = partitionMismatchNoFuture
	}

	// Alerting: repeated failures, structural mismatch, lagging coverage and
	// p_future overflow each contribute. Any alert is also logged so a
	// log-based rule can fire without polling the API.
	level := "ok"
	failing := false
	addAlert := func(critical bool, msg string) {
		st.Alerts = append(st.Alerts, msg)
		if critical && level != "critical" {
			level = "critical"
		} else if !critical && level == "ok" {
			level = "warning"
		}
	}
	if snap.failures >= partitionAlertThreshold {
		failing = true
		addAlert(true, fmt.Sprintf("分区维护任务连续失败 %d 次，新数据可能已写入 p_future", snap.failures))
	} else if snap.failures > 0 {
		addAlert(false, "分区维护任务最近一次执行失败，将在下个周期重试")
	}
	if st.Mismatch != "" {
		failing = true
		switch st.Mismatch {
		case partitionMismatchNotPartitioned:
			addAlert(true, "click_logs 未按 RANGE 分区，分区裁剪与自动扩展均失效")
		case partitionMismatchNoFuture:
			addAlert(true, "缺少 p_future 兜底分区，无法通过 REORGANIZE 新增月份分区")
		}
	}
	if st.BehindMonths > 0 {
		addAlert(st.Mismatch != "", fmt.Sprintf(
			"分区仅覆盖至 %s，落后目标月 %s 共 %d 个月（待建：%s）",
			orDefault(st.LatestMonth, "无月度分区"), st.RequiredMonth, st.BehindMonths, strings.Join(st.PendingMonths, ", ")))
	}
	if st.FutureRatio >= 0.1 && st.FutureRows > 0 {
		failing = true
		addAlert(true, fmt.Sprintf("p_future 已积累 %d 行（占比 %.2f%%），存在未按月分区的数据",
			st.FutureRows, st.FutureRatio*100))
	}
	if st.UncoveredRows > 0 {
		failing = true
		addAlert(true, fmt.Sprintf(
			"p_future 中有 %d 行晚于最新月度分区 %s 的上界，REORGANIZE 无法将其并入月度分区，需人工扩充分区后迁移",
			st.UncoveredRows, st.LatestMonth))
	}
	if len(st.Alerts) == 0 {
		st.AlertLevel = "ok"
	} else {
		st.AlertLevel = level
	}
	st.Failing = failing
	st.Healthy = st.Available && st.HasFuture && st.BehindMonths == 0 && st.UncoveredRows == 0 && !st.Failing

	// Failure state is logged on inspection as well as on the write path, so an
	// operator tailing the logs sees the alert even between cron windows.
	for _, a := range st.Alerts {
		logger.Warn("click_logs partition alert", zap.String("table", st.Table), zap.String("level", st.AlertLevel), zap.String("detail", a))
	}
	return st
}

// EnsurePartitionsAhead idempotently creates every missing click_logs month
// partition up to `months` ahead of now. It returns how many partitions were
// created and records the outcome for the monitor. Re-running is a no-op and
// every month is committed by its own ALTER, so a failure half-way still keeps
// the months that were already created.
func (s *CronService) EnsurePartitionsAhead(months int) (int, error) {
	months = normaliseAheadMonths(months)
	created, err := s.ensureClickLogsPartitionsAhead(months)
	s.notePartitionRun(created, err)
	if err != nil {
		s.logger.Error("partition creation failed", zap.Error(err))
		// Emit the alert immediately: waiting for the next cron window would
		// leave the failure invisible for up to 24h.
		if st := s.InspectClickLogsPartitions(); len(st.Alerts) > 0 {
			s.logger.Error("click_logs partition maintenance failed",
				zap.Strings("alerts", st.Alerts),
				zap.Int("consecutive_failures", st.ConsecutiveFailures),
				zap.Int("months_behind", st.BehindMonths),
				zap.Error(err))
		}
		return len(created), err
	}
	if len(created) > 0 {
		s.logger.Info("click_logs partitions created",
			zap.Int("count", len(created)),
			zap.Strings("months", created),
			zap.String("coverage_until", s.partitionCoverage()),
			zap.Int("ahead_months", months))
	}
	return len(created), nil
}

// partitionCoverage is a best-effort "newest monthly partition" label for logs.
//
// The table is a bound parameter rather than a literal, and the monthly shape is
// filtered through parseMonthPartition on the rows instead of a REGEXP built
// from the same string: the query text is static, so there is no identifier or
// literal that could carry caller input into the statement.
func (s *CronService) partitionCoverage() string {
	if s.db == nil {
		return ""
	}
	if _, err := s.clickLogsPartitionStatus(); err != nil {
		return ""
	}
	rows, err := s.clickLogsPartitions()
	if err != nil {
		return ""
	}
	latest := ""
	var latestMonth time.Time
	for _, r := range rows {
		if r.PartitionName == nil {
			continue
		}
		t, ok := parseMonthPartition(*r.PartitionName)
		if !ok {
			continue
		}
		if latest == "" || t.After(latestMonth) {
			latest, latestMonth = *r.PartitionName, t
		}
	}
	return latest
}

// ensureClickLogsPartitionsAhead performs the DDL. Every month boundary is the
// first day of the FOLLOWING month, matching the schema's
// `PARTITION pYYYYMM VALUES LESS THAN (TO_DAYS('<next month>-01'))` layout.
// Idempotency comes from reading the existing coverage first, so an already
// covered month is never re-created (a duplicate partition name is a hard MySQL
// error).
func (s *CronService) ensureClickLogsPartitionsAhead(ahead int) ([]string, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database not configured")
	}
	st := inspectPartitionStatus(s.db, s.logger, partitionSnapshot{}, time.Now())
	if st.LastError != "" && !st.Available {
		return nil, fmt.Errorf("%s", st.LastError)
	}
	if st.Mismatch != "" {
		switch st.Mismatch {
		case partitionMismatchNotPartitioned:
			return nil, fmt.Errorf("click_logs is not RANGE partitioned; cannot extend monthly partitions")
		case partitionMismatchNoFuture:
			return nil, fmt.Errorf("click_logs has no p_future catch-all partition; REORGANIZE is not possible")
		}
	}

	pending := pendingPartitionMonths(parseMonthValue(st.LatestMonth), time.Now(), ahead)
	var created []string
	for _, name := range pending {
		pname := "p" + name
		// MySQL forbids placeholders for identifiers, so the partition name has
		// to be interpolated. Validate it against the pYYYYMM whitelist right
		// before the interpolation instead of relying on the caller, so the DDL
		// below can never receive anything but "p" + six digits even if the
		// generator changes or a name is fed in from elsewhere.
		if err := validatePartitionName(pname); err != nil {
			return created, err
		}
		month := parseMonthValue(name)
		// Boundary for partition pYYYYMM is the first day of the FOLLOWING month.
		// The layout must be 2006-01-02: with "2006-01-01" Go renders the day into
		// the day slot and the offset into the "-01" literal part, so Jan 1 came
		// out as "2027-02-02" and every partition boundary was a month too wide.
		boundary := month.AddDate(0, 1, 0).Format("2006-01-02")
		ddl, err := partitionReorganizeDDL(pname, boundary)
		if err != nil {
			return created, err
		}
		if err := s.db.Exec(ddl).Error; err != nil {
			return created, &partitionCreateError{month: pname, boundary: boundary, err: err}
		}
		created = append(created, pname)
	}
	return created, nil
}

// partitionCreateError carries the month whose ALTER failed, so partial
// progress can be reported precisely.
type partitionCreateError struct {
	month    string
	boundary string
	err      error
}

func (e *partitionCreateError) Error() string {
	return fmt.Sprintf("create partition %s (VALUES LESS THAN TO_DAYS('%s')): %v", e.month, e.boundary, e.err)
}

func (e *partitionCreateError) Unwrap() error { return e.err }

// ensureClickLogsPartitions keeps the monthly RANGE partitions of click_logs
// ahead of the calendar (the cron entry point) and surfaces the outcome through
// the monitor, not just a log line.
func (s *CronService) ensureClickLogsPartitions() {
	if _, err := s.EnsurePartitionsAhead(partitionAheadMonths); err != nil {
		// EnsurePartitionsAhead already logged the detailed alert.
		return
	}
}

// notePartitionRun records the outcome of a maintenance attempt. Consecutive
// failures are counted so the monitor can escalate instead of treating every
// failure as a fresh, equally-expected event.
func (s *CronService) notePartitionRun(created []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.partitionLastRunAt = time.Now()
	s.partitionCreatedLastRun = len(created)
	if err != nil {
		s.partitionFailures++
		s.partitionLastError = err.Error()
		s.partitionLastErrorAt = time.Now()
		return
	}
	s.partitionFailures = 0
	s.partitionLastError = ""
	s.partitionLastErrorAt = time.Time{}
}

// --- pure partition helpers (unit-tested without a database) ---

// partitionRow mirrors the information_schema.PARTITIONS columns we read. The
// explicit column tags are required: gorm scans raw-SQL results by name, and the
// service queries these columns directly (no model/schema involved).
type partitionRow struct {
	PartitionName        *string `gorm:"column:PARTITION_NAME"`
	PartitionMethod      *string `gorm:"column:PARTITION_METHOD"`
	PartitionDescription *string `gorm:"column:PARTITION_DESCRIPTION"`
	TableRows            *int64  `gorm:"column:TABLE_ROWS"`
}

// monthStart floors a timestamp to the first day of its month at local midnight.
func monthStart(t time.Time) time.Time {
	t = t.In(time.Local)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.Local)
}

// parseMonth parses a "YYYYMM" (or "pYYYYMM") label into a month start. Invalid
// input yields the zero time.
func parseMonth(v string) time.Time {
	v = strings.TrimPrefix(v, "p")
	t, err := time.ParseInLocation("200601", v, time.Local)
	if err != nil {
		return time.Time{}
	}
	return monthStart(t)
}

// parseMonthValue is parseMonth with a "" → zero-time passthrough.
func parseMonthValue(v string) time.Time {
	return parseMonth(v)
}

// parseMonthPartition accepts only the pYYYYMM partition naming scheme. A
// partition called "p000000" is not a month and is rejected.
func parseMonthPartition(name string) (time.Time, bool) {
	if len(name) != 7 || name[0] != 'p' {
		return time.Time{}, false
	}
	for i := 1; i < len(name); i++ {
		if name[i] < '0' || name[i] > '9' {
			return time.Time{}, false
		}
	}
	if name == "p000000" {
		return time.Time{}, false
	}
	t := parseMonth(name[1:])
	if t.IsZero() {
		return time.Time{}, false
	}
	return t, true
}

// isFuturePartition recognises the catch-all partition by name or by its
// MAXVALUE upper bound (the schema names it p_future).
func isFuturePartition(name string, description *string) bool {
	if strings.EqualFold(name, "p_future") {
		return true
	}
	return description != nil && strings.EqualFold(strings.TrimSpace(*description), "MAXVALUE")
}

// monthsBetween counts whole months from a to b (0 when a is not before b).
func monthsBetween(a, b time.Time) int {
	a, b = monthStart(a), monthStart(b)
	diff := (b.Year()-a.Year())*12 + int(b.Month()) - int(a.Month())
	if diff < 0 {
		return 0
	}
	return diff
}

// partitionNameRe is the only shape a month partition name may take. The DDL in
// ensureClickLogsPartitionsAhead interpolates the name (MySQL does not accept a
// placeholder for an identifier), so this whitelist is the guard that keeps the
// statement non-injectable.
var partitionNameRe = regexp.MustCompile(`^p[0-9]{6}$`)

// validatePartitionName rejects anything that is not a pYYYYMM month partition
// name. It is deliberately the last check before the identifier is spliced into
// the ALTER TABLE statement.
func validatePartitionName(name string) error {
	if !partitionNameRe.MatchString(name) {
		return fmt.Errorf("refusing to use %q as a partition name: expected pYYYYMM", name)
	}
	return nil
}

// partitionBoundaryDateRe pins the TO_DAYS bound to a plain YYYY-MM-DD literal.
var partitionBoundaryDateRe = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// partitionReorganizeDDL renders the REORGANIZE statement for a monthly
// partition. Both the name and the boundary are validated at the interpolation
// site, so the DDL can never receive an arbitrary identifier or value even if
// the caller changes.
//
// The bound must be a literal, not a placeholder: MySQL (8.0 and MariaDB alike)
// rejects a prepared parameter inside a partitioning function with
// "Error 1564 (HY000): This partition function is not allowed", which made
// every monthly ALTER fail and click_logs stuck behind the calendar.
func partitionReorganizeDDL(name, boundary string) (string, error) {
	if err := validatePartitionName(name); err != nil {
		return "", err
	}
	if !partitionBoundaryDateRe.MatchString(boundary) {
		return "", fmt.Errorf("refusing to use %q as a partition boundary: expected YYYY-MM-DD", boundary)
	}
	return `ALTER TABLE click_logs REORGANIZE PARTITION p_future INTO (
		PARTITION ` + name + ` VALUES LESS THAN (TO_DAYS('` + boundary + `')),
		PARTITION p_future VALUES LESS THAN MAXVALUE
	)`, nil
}

// pendingPartitionMonths returns the pYYYYMM names that must be created so
// coverage reaches now + ahead, ascending.
//
// When no month partition exists yet (initial setup on a table that was created
// without any, or a table whose monthly partitions were all reorganised away)
// the run starts at the current month and creates a gap-free range up to the
// target. That is deterministic and keeps the requirement "任意时刻手动触发均
// 可补齐缺失月份" satisfied: whatever the starting point, the end state is the
// same and re-running changes nothing.
//
// History is deliberately NOT back-filled: `REORGANIZE PARTITION p_future` can
// only split the rows that are actually stored in p_future, so a month that
// predates the first existing partition could only be created empty, and rows
// already sitting in an older month partition cannot be moved without a data
// rebuild (see the maintainer's local partition-maintenance notes, not shipped).
func pendingPartitionMonths(latest time.Time, now time.Time, ahead int) []string {
	if ahead <= 0 {
		ahead = partitionAheadMonths
	}
	cur := monthStart(now)
	target := cur.AddDate(0, ahead, 0)

	next := latest.AddDate(0, 1, 0)
	if latest.IsZero() || next.Before(cur) {
		// No month partition yet, or coverage is in the past: start at the
		// current month so every month up to the target exists.
		next = cur
	}

	var out []string
	for !next.After(target) {
		out = append(out, next.Format("200601"))
		next = next.AddDate(0, 1, 0)
	}
	return out
}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// reconcileDualWrite back-fills rows missing from either side of the
// short_urls ↔ wjoy_log dual-write, and re-syncs the active/disabled status.
// Both directions are bounded to the last 12 hours and use existence checks
// before insert, so the task is safe to run repeatedly and cheap on large
// tables. This is the compensating mechanism for the best-effort dual-write:
// a transient DB failure on one side no longer permanently forks the data.
func (s *CronService) reconcileDualWrite() {
	if s.publicDB == nil {
		s.logger.Debug("dual-write reconciliation skipped: public_db not configured")
		return
	}
	window := time.Now().Add(-12 * time.Hour)

	// --- Direction 1: admin short_urls → public wjoy_log ---
	type adminRow struct {
		UID       string
		LongURL   string
		URLHash   string
		ExpireAt  *time.Time
		Status    int8
		Deleted   *time.Time `gorm:"column:deleted_at"`
		CreatedAt time.Time
	}
	var adminRows []adminRow
	if err := s.db.Unscoped().Table("short_urls").
		Select("uid, long_url, url_hash, expire_at, status, deleted_at, created_at").
		Where("created_at >= ? OR updated_at >= ? OR deleted_at >= ?", window, window, window).
		Limit(2000).
		Scan(&adminRows).Error; err != nil {
		s.logger.Error("reconcile: admin short_urls scan failed", zap.Error(err))
		return
	}
	if len(adminRows) > 0 {
		uids := make([]string, 0, len(adminRows))
		for _, r := range adminRows {
			uids = append(uids, r.UID)
		}
		var existUIDs []string
		if err := s.publicDB.Table("wjoy_log").Where("uid IN ?", uids).Pluck("uid", &existUIDs).Error; err != nil {
			s.logger.Error("reconcile: wjoy_log lookup failed", zap.Error(err))
			return
		}
		exists := make(map[string]bool, len(existUIDs))
		for _, u := range existUIDs {
			exists[u] = true
		}
		inserted := 0
		synced := 0
		for _, r := range adminRows {
			targetStatus := int8(1)
			if r.Status != 1 || r.Deleted != nil {
				targetStatus = 0
			}
			if !exists[r.UID] {
				// Only materialise active rows into the PHP table; disabled /
				// deleted links have nothing to serve on the PHP path.
				if targetStatus == 0 {
					continue
				}
				if err := s.publicDB.Exec(
					`INSERT IGNORE INTO wjoy_log (uid, longurl, url_hash, expire_at, status, created_at)
					 VALUES (?, ?, ?, ?, 1, ?)`,
					r.UID, r.LongURL, r.URLHash, r.ExpireAt, r.CreatedAt).Error; err != nil {
					s.logger.Error("reconcile: insert into wjoy_log failed", zap.String("uid", r.UID), zap.Error(err))
					continue
				}
				inserted++
			} else if exists[r.UID] {
				// Sync status so PHP do.php honours admin disable/expire.
				if err := s.publicDB.Table("wjoy_log").Where("uid = ?", r.UID).Update("status", targetStatus).Error; err != nil {
					s.logger.Error("reconcile: sync wjoy_log status failed", zap.String("uid", r.UID), zap.Error(err))
					continue
				}
				synced++
			}
		}
		if inserted > 0 || synced > 0 {
			s.logger.Info("reconcile admin→public done", zap.Int("inserted", inserted), zap.Int("status_synced", synced))
		}
	}

	// --- Direction 2: public wjoy_log → admin short_urls ---
	type publicRow struct {
		UID      string
		LongURL  string `gorm:"column:longurl"` // legacy column has no underscore
		ExpireAt *time.Time
	}
	var publicRows []publicRow
	if err := s.publicDB.Table("wjoy_log").
		Select("uid, longurl, expire_at").
		Where("created_at >= ?", window).
		Where("longurl LIKE 'http%'").
		Limit(2000).
		Scan(&publicRows).Error; err != nil {
		s.logger.Error("reconcile: wjoy_log scan failed", zap.Error(err))
		return
	}
	if len(publicRows) > 0 {
		uids := make([]string, 0, len(publicRows))
		for _, r := range publicRows {
			uids = append(uids, r.UID)
		}
		var existUIDs []string
		if err := s.db.Table("short_urls").Where("uid IN ?", uids).Pluck("uid", &existUIDs).Error; err != nil {
			s.logger.Error("reconcile: short_urls lookup failed", zap.Error(err))
			return
		}
		exists := make(map[string]bool, len(existUIDs))
		for _, u := range existUIDs {
			exists[u] = true
		}
		inserted := 0
		for _, r := range publicRows {
			if exists[r.UID] {
				continue
			}
			if err := s.db.Exec(
				`INSERT IGNORE INTO short_urls (uid, long_url, url_hash, expire_at, source, status, created_at)
				 VALUES (?, ?, MD5(?), ?, 'web', 1, ?)`,
				r.UID, r.LongURL, r.LongURL, r.ExpireAt, time.Now()).Error; err != nil {
				s.logger.Error("reconcile: insert into short_urls failed", zap.String("uid", r.UID), zap.Error(err))
				continue
			}
			inserted++
		}
		if inserted > 0 {
			s.logger.Info("reconcile public→admin done", zap.Int("inserted", inserted))
		}
	}
}

// InspectClickLogsPartitionsContext is InspectClickLogsPartitions bound to a
// caller-supplied context, so the monitor endpoint cannot hang on a slow
// information_schema query.
func (s *CronService) InspectClickLogsPartitionsContext(ctx context.Context) *PartitionStatus {
	return inspectPartitionStatus(s.db.WithContext(ctx), s.logger, s.partitionSnapshot(), time.Now())
}

// partitionSnapshotValues exposes the maintenance bookkeeping as plain values
// (monitor cron table): last run, last error, consecutive failures.
func (s *CronService) partitionSnapshotValues() (time.Time, string, int) {
	snap := s.partitionSnapshot()
	return snap.lastRunAt, snap.lastError, snap.failures
}

func orTime(v, fallback time.Time) time.Time {
	if v.IsZero() {
		return fallback
	}
	return v
}

// PartitionReconcileResult describes what a catch-up attempt did (or would do,
// for a dry run). The created list is the interesting part for a partial
// failure: every month in it is already committed.
type PartitionReconcileResult struct {
	// Created lists the months (pYYYYMM) materialised by this run, ascending.
	Created []string `json:"created"`
	// Pending lists the months that still need to be created after this run.
	Pending []string `json:"pending"`
	// DryRun is true when no DDL was executed.
	DryRun bool `json:"dry_run"`
	// FailedMonth is the month whose ALTER failed, empty on success.
	FailedMonth string `json:"failed_month,omitempty"`
	// Error is the failure message, mirrored into the body for partial
	// successes so the UI can explain a non-200 response.
	Error string `json:"error,omitempty"`
	// Status is the post-run coverage snapshot.
	Status *PartitionStatus `json:"status,omitempty"`
	// Alerts / AlertLevel carry the post-run health signal.
	Alerts     []string `json:"alerts,omitempty"`
	AlertLevel string   `json:"alert_level,omitempty"`
}

// PreviewEnsurePartitions reports what EnsurePartitionsWithStatus would create
// without taking any DDL lock. Useful before running it against a large table.
func (s *CronService) PreviewEnsurePartitions(months int) (*PartitionReconcileResult, error) {
	months = normaliseAheadMonths(months)
	if s.db == nil {
		return nil, fmt.Errorf("database not configured")
	}
	st := s.InspectClickLogsPartitions()
	if st.LastError != "" && !st.Available {
		return nil, fmt.Errorf("%s", st.LastError)
	}
	pending := pendingPartitionMonths(parseMonthValue(st.LatestMonth), time.Now(), months)
	res := &PartitionReconcileResult{DryRun: true, Status: st, Alerts: st.Alerts, AlertLevel: st.AlertLevel}
	for _, m := range pending {
		res.Created = append(res.Created, "p"+m)
	}
	res.Pending = st.PendingMonths
	return res, nil
}

// EnsurePartitionsWithStatus runs the catch-up and reports the resulting
// coverage. It is the same operation as EnsurePartitionsAhead plus a status
// snapshot, so the manual entry point and the cron task cannot drift apart.
func (s *CronService) EnsurePartitionsWithStatus(months int) (*PartitionReconcileResult, error) {
	months = normaliseAheadMonths(months)
	created, err := s.ensureClickLogsPartitionsAhead(months)
	s.notePartitionRun(created, err)

	res := &PartitionReconcileResult{Created: created}
	if err != nil {
		res.Error = err.Error()
		res.FailedMonth = failedMonthFromError(err)
		s.logger.Error("partition creation failed", zap.Error(err))
	}

	// Always return the post-run snapshot: on failure it shows the progress
	// made before the error, and with it the remaining gap.
	st := s.InspectClickLogsPartitions()
	res.Status = st
	res.Pending = st.PendingMonths
	res.Alerts = st.Alerts
	res.AlertLevel = st.AlertLevel
	if len(res.Alerts) > 0 {
		// One consolidated log line, so the alert path does not depend on the
		// monitor page being open.
		s.firePartitionAlert(res, st)
		s.logger.Warn("click_logs partition maintenance finished with alerts",
			zap.Strings("alerts", res.Alerts),
			zap.Int("created", len(res.Created)),
			zap.String("failed_month", res.FailedMonth),
			zap.Int("months_behind", st.BehindMonths),
			zap.Int64("future_rows", st.FutureRows),
			zap.Float64("future_ratio", st.FutureRatio))
	}
	if err != nil {
		return res, err
	}
	if len(res.Created) > 0 {
		s.logger.Info("click_logs partitions created",
			zap.Int("count", len(res.Created)),
			zap.Strings("months", res.Created),
			zap.String("coverage_until", st.LatestMonth))
	}
	return res, nil
}

func normaliseAheadMonths(months int) int {
	if months <= 0 {
		return partitionAheadMonths
	}
	if months > partitionMaxAheadMonths {
		return partitionMaxAheadMonths
	}
	return months
}

// failedMonthFromError extracts the pYYYYMM partition name from a
// partitionCreateError, empty when the error carries no month information.
func failedMonthFromError(err error) string {
	var pce *partitionCreateError
	if errors.As(err, &pce) {
		return pce.month
	}
	return ""
}

// PartitionAlertFunc is invoked whenever a maintenance run finishes with
// concerns, so the alert can reach an outbound channel instead of only the
// server log.
type PartitionAlertFunc func(res *PartitionReconcileResult, st *PartitionStatus)

// SetWebhookDispatchHook registers the callback used to emit lifecycle webhook
// events (link.expired, link.health_broken) from background tasks. nil disables.
func (s *CronService) SetWebhookDispatchHook(fn func(workspaceID uint64, event string, payload map[string]interface{})) {
	s.mu.Lock()
	s.webhookHook = fn
	s.mu.Unlock()
}

func (s *CronService) emitWebhook(workspaceID uint64, event string, payload map[string]interface{}) {
	s.mu.RLock()
	fn := s.webhookHook
	s.mu.RUnlock()
	if fn == nil {
		return
	}
	if workspaceID == 0 {
		workspaceID = DefaultWorkspaceID
	}
	fn(workspaceID, event, payload)
}

// SetPartitionAlertHook registers the alerting callback (nil disables it).
// main.go wires this to the webhook dispatcher, which means a failing ALTER
// notifies subscribers instead of degrading silently.
func (s *CronService) SetPartitionAlertHook(fn PartitionAlertFunc) {
	s.mu.Lock()
	s.partitionAlert = fn
	s.mu.Unlock()
}

// firePartitionAlert reports an unhealthy result to the registered hook. It is
// best-effort: alerting must never fail the maintenance path.
func (s *CronService) firePartitionAlert(res *PartitionReconcileResult, st *PartitionStatus) {
	if st == nil || len(st.Alerts) == 0 {
		return
	}
	s.mu.RLock()
	hook := s.partitionAlert
	s.mu.RUnlock()
	if hook == nil {
		return
	}
	hook(res, st)
}
