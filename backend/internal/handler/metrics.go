package handler

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
)

// MetricsHandler exposes a minimal Prometheus text-format endpoint.
//
// Why hand-rolled instead of prometheus/client_golang: the project needs six
// numbers scraped by an external agent, not a full instrumentation framework.
// Pulling in the client library would add a dependency tree (and a second
// registry to keep in sync) for what is a ~60-line string builder. The output
// below is the standard text exposition format, so any Prometheus-compatible
// scraper reads it unchanged.
//
// Scraped metrics (all prefixed dwz_):
//
//	dwz_up                       1 when the process is serving
//	dwz_goroutines               current goroutine count
//	dwz_db_up                    1 when the admin DB answers a ping
//	dwz_public_db_up             1 when the public DB answers a ping (same as db_up in single-DB mode)
//	dwz_redis_configured         1 when Redis is configured (a Redis address is set)
//	dwz_redis_up                 1 when Redis answers a ping
//	dwz_click_queue_pending      events waiting to be flushed
//	dwz_click_queue_capacity     queue buffer size
//	dwz_clicks_dropped_total     clicks lost because the queue was full
//	dwz_clicks_persisted_total   clicks successfully written
//	dwz_clicks_failed_total      clicks whose insert failed
//	dwz_sms_sent_total           verification SMS accepted by the gateway
//	dwz_sms_send_failed_total    verification SMS the gateway/transport failed to send
//	dwz_sms_budget_rejected_total verification SMS refused because the site-wide daily budget was exhausted
//
// Suggested alerts (see deploy/prometheus/alert-rules.yml):
//   - dwz_clicks_dropped_total increasing  → queue saturated, clicks are being lost
//   - dwz_sms_send_failed_total increasing → gateway down/credentials/balance problem
//   - dwz_sms_budget_rejected_total increasing → daily SMS budget exhausted
//   - dwz_up == 0                          → process down
//   - dwz_db_up == 0 for 1m                → admin DB unreachable
//
// MailMetricsProvider exposes mail outbox counters to /metrics.
type MailMetricsProvider interface {
	OutboxMetrics(now time.Time) (pending, failed24h, sent24h int64, lastSent *time.Time, ok bool)
}

// WebhookMetricsProvider exposes the durable webhook queue counters.
type WebhookMetricsProvider interface {
	QueueMetrics(now time.Time) (pending, processing, failed24h, success24h int64, ok bool)
}

type MetricsHandler struct {
	db       *gorm.DB
	publicDB *gorm.DB
	rdb      *redis.Client
	// redisConfigured distinguishes "Redis was intentionally not configured"
	// from "Redis is configured but unreachable" (#58). Before this, the
	// dwz_redis_up gauge read 0 in both cases, so the RedisDown alert fired
	// permanently on deployments without Redis — alert fatigue that trains
	// operators to ignore the rule (and the real outage hides behind it).
	redisConfigured bool
	clickQueue      *ClickQueue
	mail            MailMetricsProvider
	webhooks        WebhookMetricsProvider
	backups         *service.BackupStatusReader
	// smsMetrics reads the process-wide SMS counters maintained by the service
	// layer. Overridable in tests; nil falls back to service.SMSMetricsSnapshot.
	smsMetrics func() (sent, sendFailed, budgetRejected int64)
	startedAt  time.Time
	scrapes    int64
}

func NewMetricsHandler(db, publicDB *gorm.DB, rdb *redis.Client, redisConfigured bool, clickQueue *ClickQueue) *MetricsHandler {
	return &MetricsHandler{
		db:              db,
		publicDB:        publicDB,
		rdb:             rdb,
		redisConfigured: redisConfigured,
		clickQueue:      clickQueue,
		smsMetrics:      service.SMSMetricsSnapshot,
		startedAt:       time.Now(),
	}
}

// WithMail wires the durable mail outbox counters (gauge omissions when nil).
func (h *MetricsHandler) WithMail(m MailMetricsProvider) *MetricsHandler {
	h.mail = m
	return h
}

// WithWebhooks wires the durable webhook queue gauges.
func (h *MetricsHandler) WithWebhooks(w WebhookMetricsProvider) *MetricsHandler {
	h.webhooks = w
	return h
}

// WithBackups wires backup / restore-drill freshness gauges. Metrics are
// exported only when a backup directory is explicitly configured, so installs
// that never enabled backup keep no permanently-firing backup alerts.
func (h *MetricsHandler) WithBackups(r *service.BackupStatusReader) *MetricsHandler {
	h.backups = r
	return h
}

// Metrics renders the exposition. It is deliberately cheap: one DB ping and one
// Redis ping, both short-timeout, so a scrape never piles up.
func (h *MetricsHandler) Metrics(c *gin.Context) {
	atomic.AddInt64(&h.scrapes, 1)

	var b strings.Builder
	writeMetric := func(name, help, typ string, value float64, labels string) {
		fmt.Fprintf(&b, "# HELP %s %s\n", name, help)
		fmt.Fprintf(&b, "# TYPE %s %s\n", name, typ)
		if labels != "" {
			fmt.Fprintf(&b, "%s{%s} %g\n", name, labels, value)
		} else {
			fmt.Fprintf(&b, "%s %g\n", name, value)
		}
	}

	writeMetric("dwz_up", "1 when the process is serving requests.", "gauge", 1, "")
	writeMetric("dwz_goroutines", "Current number of goroutines.", "gauge", float64(runtime.NumGoroutine()), "")
	writeMetric("dwz_uptime_seconds", "Seconds since the process started serving.", "gauge", time.Since(h.startedAt).Seconds(), "")

	// DB reachability: the single most useful alert signal (the redirect path is
	// useless without the admin DB even though the process stays "up").
	dbUp := 0.0
	if h.db != nil {
		if sqlDB, err := h.db.DB(); err == nil && sqlDB != nil {
			if pingErr := sqlDB.Ping(); pingErr == nil {
				dbUp = 1
			}
		}
	}
	writeMetric("dwz_db_up", "1 when the admin database answers a ping.", "gauge", dbUp, "")

	// Public DB reachability (#58). In single-DB mode this is the same handle,
	// so it reads the same value; in split-DB mode a public-DB outage (which
	// silently breaks redirects/stats) is otherwise invisible on /metrics.
	if h.publicDB != nil && h.publicDB != h.db {
		pubUp := 0.0
		if sqlDB, err := h.publicDB.DB(); err == nil && sqlDB != nil {
			if pingErr := sqlDB.Ping(); pingErr == nil {
				pubUp = 1
			}
		}
		writeMetric("dwz_public_db_up", "1 when the public database answers a ping.", "gauge", pubUp, "")
	}

	// Redis reachability, split into "configured" and "up" (#58) so an
	// unconfigured Redis is not mistaken for an outage.
	redisConfigured := 0.0
	if h.redisConfigured {
		redisConfigured = 1
	}
	writeMetric("dwz_redis_configured", "1 when Redis is configured (address set).", "gauge", redisConfigured, "")

	redisUp := 0.0
	if h.rdb != nil {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if err := h.rdb.Ping(ctx).Err(); err == nil {
			redisUp = 1
		}
	}
	writeMetric("dwz_redis_up", "1 when Redis answers a ping (0 when unconfigured/unreachable).", "gauge", redisUp, "")

	// Click queue: drops are the actionable signal, so they are exported as a
	// counter (alert on rate) rather than a gauge.
	if h.clickQueue != nil {
		st := h.clickQueue.Stats()
		writeMetric("dwz_click_queue_pending", "Click events waiting to be flushed.", "gauge", float64(st.Pending), "")
		writeMetric("dwz_click_queue_capacity", "Click queue buffer size.", "gauge", float64(st.Capacity), "")
		writeMetric("dwz_clicks_dropped_total", "Clicks dropped because the queue was full.", "counter", float64(st.Dropped), "")
		writeMetric("dwz_clicks_persisted_total", "Clicks successfully written to click_logs.", "counter", float64(st.Persisted), "")
		writeMetric("dwz_clicks_failed_total", "Clicks whose database insert failed.", "counter", float64(st.Failed), "")
		writeMetric("dwz_clicks_bot_ignored_total", "Bot/preview/monitor clicks recorded as is_bot=1 and excluded from stats.", "counter", float64(st.BotsIgnored), "")
	}

	// Durable mail outbox: backlog + 24h failure counts are the actionable
	// signals (a rising failure count means resets/verifications are not
	// reaching members).
	if h.mail != nil {
		pending, failed24h, sent24h, lastSent, ok := h.mail.OutboxMetrics(time.Now())
		if ok {
			writeMetric("dwz_mail_outbox_pending", "Mail deliveries pending or currently sending.", "gauge", float64(pending), "")
			writeMetric("dwz_mail_failed_24h", "Mail deliveries that failed permanently in the last 24 hours.", "gauge", float64(failed24h), "")
			writeMetric("dwz_mail_sent_24h", "Mail deliveries sent in the last 24 hours.", "gauge", float64(sent24h), "")
			ts := 0.0
			if lastSent != nil && !lastSent.IsZero() {
				ts = float64(lastSent.Unix())
			}
			writeMetric("dwz_mail_last_sent_timestamp_seconds", "Unix timestamp of the newest successfully sent email (0 when none).", "gauge", ts, "")
		}
	}

	// Durable webhook queue: pending/processing depth and 24h outcome counts.
	if h.webhooks != nil {
		pending, processing, failed24h, success24h, ok := h.webhooks.QueueMetrics(time.Now())
		if ok {
			writeMetric("dwz_webhook_jobs_pending", "Webhook delivery jobs waiting to be claimed.", "gauge", float64(pending), "")
			writeMetric("dwz_webhook_jobs_processing", "Webhook delivery jobs currently being processed.", "gauge", float64(processing), "")
			writeMetric("dwz_webhook_jobs_failed_24h", "Webhook delivery jobs that exhausted retries in the last 24 hours.", "gauge", float64(failed24h), "")
			writeMetric("dwz_webhook_jobs_success_24h", "Webhook delivery jobs delivered successfully in the last 24 hours.", "gauge", float64(success24h), "")
		}
	}

	// SMS verification delivery (v1.34): always exported, even when SMS is
	// disabled, so counters start at 0 and `increase(...) > 0` alerts never
	// depend on a deployment toggle. Sent/failed/budget-rejected are shared by
	// the registration and password-reset flows.
	smsMetrics := h.smsMetrics
	if smsMetrics == nil {
		smsMetrics = service.SMSMetricsSnapshot
	}
	smsSent, smsFailed, smsBudgetRejected := smsMetrics()
	writeMetric("dwz_sms_sent_total", "Verification SMS messages accepted by the gateway.", "counter", float64(smsSent), "")
	writeMetric("dwz_sms_send_failed_total", "Verification SMS messages the gateway or transport failed to send.", "counter", float64(smsFailed), "")
	writeMetric("dwz_sms_budget_rejected_total", "Verification SMS messages refused because the site-wide daily budget was exhausted.", "counter", float64(smsBudgetRejected), "")

	// Backup / restore-drill freshness (only when backup.dir is configured so
	// deployments without backups do not carry permanently firing alerts).
	if h.backups != nil && strings.TrimSpace(h.backups.Dir) != "" {
		st := h.backups.Status()
		backupTS := 0.0
		if st.LatestAt != nil {
			backupTS = float64(st.LatestAt.Unix())
		}
		writeMetric("dwz_backup_last_success_timestamp_seconds", "Unix timestamp of the newest database backup (0 when none).", "gauge", backupTS, "")
		drillTS := 0.0
		drillPassed := 0.0
		if st.Drill != nil && strings.EqualFold(st.Drill.Status, "pass") && !st.Drill.At.IsZero() {
			drillTS = float64(st.Drill.At.Unix())
			drillPassed = 1
		}
		writeMetric("dwz_restore_drill_passed", "1 when the latest restore drill passed.", "gauge", drillPassed, "")
		writeMetric("dwz_restore_drill_last_success_timestamp_seconds", "Unix timestamp of the latest passing restore drill (0 when none).", "gauge", drillTS, "")
	}

	c.Header("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	c.String(http.StatusOK, b.String())
}
