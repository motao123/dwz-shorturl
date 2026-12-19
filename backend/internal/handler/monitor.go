package handler

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// MailStatusProvider is the slice of *service.EmailService the monitor mail
// endpoint needs (kept as an interface so handler tests need no DB).
type MailStatusProvider interface {
	OutboxSummary(limit int) (*service.MailDeliverySummary, error)
}

// WebhookStatusProvider is the slice of *service.WebhookService used by the
// monitor "Webhook 投递" card.
type WebhookStatusProvider interface {
	QueueSummary() *service.WebhookQueueSummary
}

type MonitorHandler struct {
	svc      service.MonitorService
	auditSvc service.AuditService
	mail     MailStatusProvider
	webhooks WebhookStatusProvider
}

func NewMonitorHandler(svc service.MonitorService, auditSvc service.AuditService) *MonitorHandler {
	return &MonitorHandler{svc: svc, auditSvc: auditSvc}
}

// WithMail wires the delivery-log summary used by the monitor mail card.
func (h *MonitorHandler) WithMail(m MailStatusProvider) *MonitorHandler {
	h.mail = m
	return h
}

// WithWebhooks wires the durable webhook queue summary card.
func (h *MonitorHandler) WithWebhooks(w WebhookStatusProvider) *MonitorHandler {
	h.webhooks = w
	return h
}

// WebhookStatus reports the durable webhook queue depth and recent failures.
func (h *MonitorHandler) WebhookStatus(c *gin.Context) {
	if h.webhooks == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "Webhook 队列状态不可用")
		return
	}
	pkg.Success(c, h.webhooks.QueueSummary())
}

func (h *MonitorHandler) Status(c *gin.Context) {
	status, err := h.svc.Status()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "monitor query failed")
		return
	}
	pkg.Success(c, status)
}

// UpdateCheck reports the latest published GitHub release. It is a read-only
// convenience for the monitor page (explicit button); failures are returned as
// data, not HTTP errors, so a restricted network never breaks monitoring.
func (h *MonitorHandler) UpdateCheck(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	pkg.Success(c, pkg.CheckLatestRelease(ctx))
}

type RunTaskRequest struct {
	Name string `json:"name" binding:"required"`
}

// RunTask triggers a cron task on demand (admin op tool).
func (h *MonitorHandler) RunTask(c *gin.Context) {
	var req RunTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请填写任务名")
		return
	}
	ok, err := h.svc.RunTask(req.Name)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	// #25: 手工触发清理/维护任务会改动生产数据，事后要能查到是谁在何时跑的。
	auditLog(c, h.auditSvc, "monitor", "monitor_task_run", 0, `{"task":`+strconv.Quote(req.Name)+`}`)
	pkg.Success(c, gin.H{"task": req.Name, "ran": ok})
}

// MailStatus reports the durable mail outbox summary (24h counts + recent
// delivery rows with masked recipients). Read-only, gated by monitor.read.
func (h *MonitorHandler) MailStatus(c *gin.Context) {
	if h.mail == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "邮件投递状态不可用")
		return
	}
	sum, err := h.mail.OutboxSummary(10)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "查询邮件投递状态失败")
		return
	}
	pkg.Success(c, sum)
}

// BackupStatus reports the newest database backup and the last restore drill
// result (P2-3). Read-only host inspection, gated by monitor.read; the response
// carries derived facts only — never the absolute backup path.
func (h *MonitorHandler) BackupStatus(c *gin.Context) {
	status, err := h.svc.Status()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "backup status query failed")
		return
	}
	pkg.Success(c, status.Backup)
}

// LinkHealthStatus reports the latest destination health inspection summary
// (P1-5): counts by verdict plus up to five currently broken active links.
func (h *MonitorHandler) LinkHealthStatus(c *gin.Context) {
	sum, err := h.svc.LinkHealthStatus()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "link health status query failed")
		return
	}
	pkg.Success(c, sum)
}

// PartitionStatus reports the click_logs partition coverage and health without
// running any DDL. It is safe to poll.
func (h *MonitorHandler) PartitionStatus(c *gin.Context) {
	status, err := h.svc.PartitionStatus()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, err.Error())
		return
	}
	pkg.Success(c, status)
}

// EnsurePartitions creates any missing click_logs monthly partitions up to the
// requested horizon (defaults to the cron job's own 2-month target).
//
// The operation is idempotent and may partially succeed: each month is
// committed by its own ALTER, so a failure half-way keeps the months that were
// created. The response therefore carries both the created list and the
// post-run status/health so the operator sees exactly where it stopped.
func (h *MonitorHandler) EnsurePartitions(c *gin.Context) {
	months := 0
	if raw := c.Query("months"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 || v > 24 {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "months must be an integer between 0 and 24")
			return
		}
		months = v
	}
	// Dry-run lets an operator preview the months that would be created
	// without taking a DDL lock on a large table.
	if c.Query("dry_run") == "true" || c.Query("dry_run") == "1" {
		res, err := h.svc.PreviewEnsurePartitions(months)
		if err != nil {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
			return
		}
		pkg.Success(c, res)
		return
	}
	res, err := h.svc.EnsurePartitionsWithStatus(months)
	if err != nil {
		pkg.FailWithData(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error(), res)
		return
	}
	// #25: 这是真跑 DDL 的分支（dry-run 在上面已提前返回），补分区/删分区都要留痕。
	auditLog(c, h.auditSvc, "monitor", "monitor_partitions_ensure", 0,
		`{"months":`+strconv.Itoa(months)+`}`)
	pkg.Success(c, res)
}
