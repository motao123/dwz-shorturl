package service

import (
	"context"
	"database/sql"
	"fmt"
	"runtime"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"github.com/go-redis/redis/v8"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// MonitorService aggregates system health and background task status for a
// monitoring page.
type MonitorService interface {
	Status() (*MonitorStatus, error)
	RunTask(name string) (bool, error)
	// EnsurePartitionsWithStatus idempotently creates missing click_logs monthly
	// partitions up to `months` ahead of now and returns the post-run coverage
	// snapshot plus the alert state (partial progress survives a mid-way
	// failure, so the caller can report exactly how far it got).
	EnsurePartitionsWithStatus(months int) (*PartitionReconcileResult, error)
	// PreviewEnsurePartitions lists the months a catch-up would create, without
	// taking the DDL lock (dry run).
	PreviewEnsurePartitions(months int) (*PartitionReconcileResult, error)
	// PartitionStatus reports the click_logs partition coverage (read-only).
	PartitionStatus() (*PartitionStatus, error)
	// WithBackupReader attaches the backup/drill status reader (P2-3).
	WithBackupReader(r *BackupStatusReader) MonitorService
	// LinkHealthStatus summarizes the latest destination health inspection
	// across active links (P1-5), read-only.
	LinkHealthStatus() (*LinkHealthSummary, error)
}

// BrokenLinkView is one active link whose destination is currently broken.
type BrokenLinkView struct {
	ID               uint64     `json:"id"`
	UID              string     `json:"uid"`
	ShortURL         string     `json:"short_url"`
	LongURL          string     `json:"long_url"`
	HealthHTTPStatus int        `json:"health_http_status"`
	HealthError      string     `json:"health_error"`
	HealthCheckedAt  *time.Time `json:"health_checked_at"`
}

// LinkHealthSummary aggregates the health verdicts of active, unexpired links.
type LinkHealthSummary struct {
	Available     bool             `json:"available"`
	Healthy       int64            `json:"healthy"`
	Warning       int64            `json:"warning"`
	Broken        int64            `json:"broken"`
	Unknown       int64            `json:"unknown"`
	ActiveTotal   int64            `json:"active_total"`
	LastCheckedAt *time.Time       `json:"last_checked_at"`
	RecentBroken  []BrokenLinkView `json:"recent_broken"`
}

type MonitorStatus struct {
	Uptime     string       `json:"uptime"`
	StartTime  time.Time    `json:"start_time"`
	Goroutines int          `json:"goroutines"`
	DB         *DBStatus    `json:"db"`
	Redis      *RedisStatus `json:"redis"`
	Queue      *QueueStatus `json:"queue"`
	Cron       []CronStatus `json:"cron"`
	// Partitions reports click_logs monthly partition coverage so an operator
	// can see at a glance whether the maintenance task is keeping up.
	Partitions *PartitionStatus `json:"partitions"`
	// Backup reports the newest database backup and the last restore drill
	// result, read from the deployment's backup directory (P2-3). The absolute
	// path is never included.
	Backup *BackupStatus `json:"backup,omitempty"`
}

type DBStatus struct {
	Healthy   bool   `json:"healthy"`
	OpenConns int    `json:"open_conns"`
	InUse     int    `json:"in_use"`
	Idle      int    `json:"idle"`
	Error     string `json:"error,omitempty"`
}

type RedisStatus struct {
	Healthy bool   `json:"healthy"`
	Error   string `json:"error,omitempty"`
}

type QueueStatus struct {
	Pending int `json:"pending"`
}

type CronStatus struct {
	Name    string    `json:"name"`
	LastRun time.Time `json:"last_run"`
	// Failed is true when the task's most recent run errored. Only the
	// partition task tracks its outcome today (a failed ALTER TABLE must not
	// look like a healthy task).
	Failed bool `json:"failed,omitempty"`
	// Error carries the last failure message, when known.
	Error string `json:"error,omitempty"`
	// ConsecutiveFailures counts failures since the last success; the monitor
	// turns this red past the alert threshold.
	ConsecutiveFailures int `json:"consecutive_failures,omitempty"`
}

type monitorService struct {
	db        *gorm.DB
	rdb       *redis.Client
	startTime time.Time
	queue     ClickQueueStats
	cron      *CronService
	logger    *zap.Logger
	// backups reads the deployment backup directory / drill status file. Nil
	// disables the backup card (Status then omits it) so deployments without a
	// backup directory on this host are unaffected.
	backups *BackupStatusReader
}

// ClickQueueStats is the minimal interface the monitor needs from the click
// queue (keeps monitor decoupled from the concrete handler type).
type ClickQueueStats interface {
	PendingCount() int
}

func NewMonitorService(db *gorm.DB, rdb *redis.Client, queue ClickQueueStats, cron *CronService, logger *zap.Logger) MonitorService {
	return &monitorService{
		db:        db,
		rdb:       rdb,
		startTime: time.Now(),
		queue:     queue,
		cron:      cron,
		logger:    logger,
	}
}

// WithBackupReader attaches the backup/drill status reader (P2-3).
func (s *monitorService) WithBackupReader(r *BackupStatusReader) MonitorService {
	s.backups = r
	return s
}

func (s *monitorService) RunTask(name string) (bool, error) {
	if s.cron == nil {
		return false, fmt.Errorf("cron not available")
	}
	ok, err := s.cron.RunTask(name)
	if err != nil {
		return false, err
	}
	return ok, nil
}

// EnsurePartitionsWithStatus lets an operator fix a lagging partition horizon on
// demand instead of waiting for the next daily cron window, and returns the
// resulting coverage so the UI can show exactly what happened (including partial
// progress when an ALTER fails half-way). It is idempotent: months that already
// exist are never re-created.
func (s *monitorService) EnsurePartitionsWithStatus(months int) (*PartitionReconcileResult, error) {
	if s.cron == nil {
		return nil, fmt.Errorf("cron not available")
	}
	return s.cron.EnsurePartitionsWithStatus(months)
}

// PreviewEnsurePartitions reports what a catch-up would do, without DDL.
func (s *monitorService) PreviewEnsurePartitions(months int) (*PartitionReconcileResult, error) {
	if s.cron == nil {
		return nil, fmt.Errorf("cron not available")
	}
	return s.cron.PreviewEnsurePartitions(months)
}

// PartitionStatus reports the click_logs partition coverage without DDL.
func (s *monitorService) PartitionStatus() (*PartitionStatus, error) {
	if s.cron == nil {
		return nil, fmt.Errorf("cron not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.cron.InspectClickLogsPartitionsContext(ctx), nil
}

func (s *monitorService) Status() (*MonitorStatus, error) {
	status := &MonitorStatus{
		StartTime:  s.startTime,
		Uptime:     time.Since(s.startTime).Round(time.Second).String(),
		Goroutines: runtime.NumGoroutine(),
	}

	// DB
	//
	// #29: this used to report Healthy unconditionally, with no Ping and no code
	// path that could ever set Error. The monitor page therefore showed a green
	// database while /metrics in the same process correctly reported
	// dwz_db_up = 0 — two views of one fact that disagreed. Ping it.
	if s.db != nil {
		ds := &DBStatus{Healthy: true}
		sqlDB, err := s.db.DB()
		if err != nil || sqlDB == nil {
			ds.Healthy = false
			if err != nil {
				ds.Error = err.Error()
			} else {
				ds.Error = "database handle unavailable"
			}
		} else {
			stats := sqlDB.Stats()
			ds.OpenConns = stats.OpenConnections
			ds.InUse = stats.InUse
			ds.Idle = stats.Idle

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			if pingErr := sqlDB.PingContext(ctx); pingErr != nil {
				ds.Healthy = false
				ds.Error = pingErr.Error()
			}
			cancel()
		}
		status.DB = ds
	}

	// Redis
	if s.rdb != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		rs := &RedisStatus{Healthy: true}
		if err := s.rdb.Ping(ctx).Err(); err != nil {
			rs.Healthy = false
			rs.Error = err.Error()
		}
		status.Redis = rs
	}

	// Queue
	if s.queue != nil {
		status.Queue = &QueueStatus{Pending: s.queue.PendingCount()}
	}

	// Click-log partition coverage / maintenance health.
	if s.cron != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		status.Partitions = s.cron.InspectClickLogsPartitionsContext(ctx)
		cancel()
	}

	// Cron
	if s.cron != nil {
		lastRun, lastErr, failures := s.cron.partitionSnapshotValues()
		status.Cron = []CronStatus{
			{Name: "mark_expired", LastRun: s.cron.LastRun("mark_expired")},
			{Name: "cleanup_click_logs", LastRun: s.cron.LastRun("cleanup_click_logs")},
			{Name: "remind_expiring", LastRun: s.cron.LastRun("remind_expiring")},
			{Name: "reconcile_dual_write", LastRun: s.cron.LastRun("reconcile_dual_write")},
			{Name: "reconcile_clicks", LastRun: s.cron.LastRun("reconcile_clicks")},
			{
				Name:                "ensure_partitions",
				LastRun:             orTime(lastRun, s.cron.LastRun("ensure_partitions")),
				Failed:              lastErr != "",
				Error:               lastErr,
				ConsecutiveFailures: failures,
			},
			{Name: "check_link_health", LastRun: s.cron.LastRun("check_link_health")},
			{Name: "cleanup_webhook_jobs", LastRun: s.cron.LastRun("cleanup_webhook_jobs")},
		}
	}

	// Backup / restore drill status (P2-3). read-only host inspection; a failure
	// is reported inside the card, never as a monitor error.
	if s.backups != nil {
		status.Backup = s.backups.Status()
	}

	return status, nil
}

// LinkHealthStatus summarizes the latest health verdicts of active links for
// the monitor card (P1-5). Unexpired, enabled links only; the recent list is
// capped at 5 broken rows. A nil DB returns Available=false rather than an
// error so the endpoint stays usable in degraded deployments.
func (s *monitorService) LinkHealthStatus() (*LinkHealthSummary, error) {
	out := &LinkHealthSummary{Available: s.db != nil, RecentBroken: []BrokenLinkView{}}
	if s.db == nil {
		return out, nil
	}
	now := time.Now()
	active := func(q *gorm.DB) *gorm.DB {
		return q.Where("deleted_at IS NULL AND status = 1 AND (expire_at IS NULL OR expire_at > ?)", now)
	}
	var rows []struct {
		HealthStatus string
		Count        int64
	}
	if err := active(s.db.Model(&model.ShortUrl{})).
		Select("health_status, COUNT(*) AS count").
		Group("health_status").Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		switch row.HealthStatus {
		case pkg.HealthStatusHealthy:
			out.Healthy = row.Count
		case pkg.HealthStatusWarning:
			out.Warning = row.Count
		case pkg.HealthStatusBroken:
			out.Broken = row.Count
		default:
			out.Unknown += row.Count
		}
		out.ActiveTotal += row.Count
	}
	var last sql.NullTime
	if err := active(s.db.Model(&model.ShortUrl{})).
		Select("MAX(health_checked_at)").Scan(&last).Error; err != nil {
		return nil, err
	}
	if last.Valid {
		t := last.Time
		out.LastCheckedAt = &t
	}
	var broken []model.ShortUrl
	if err := active(s.db.Model(&model.ShortUrl{})).
		Where("health_status = ?", pkg.HealthStatusBroken).
		Order("health_checked_at DESC, id DESC").Limit(5).Find(&broken).Error; err != nil {
		return nil, err
	}
	for _, link := range broken {
		out.RecentBroken = append(out.RecentBroken, BrokenLinkView{
			ID:               link.ID,
			UID:              link.UID,
			ShortURL:         PublicShortURL(link.UID),
			LongURL:          link.LongURL,
			HealthHTTPStatus: link.HealthHTTPStatus,
			HealthError:      link.HealthError,
			HealthCheckedAt:  link.HealthCheckedAt,
		})
	}
	return out, nil
}
