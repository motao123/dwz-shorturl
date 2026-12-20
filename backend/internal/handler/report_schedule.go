package handler

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// ReportScheduleHandler manages scheduled e-mail analytics reports (v1.20).
type ReportScheduleHandler struct {
	db       *gorm.DB
	email    *service.EmailService
	auditSvc service.AuditService
}

func NewReportScheduleHandler(db *gorm.DB, auditSvc service.AuditService) *ReportScheduleHandler {
	return &ReportScheduleHandler{db: db, auditSvc: auditSvc}
}

// WithEmail wires the EmailService used for manual "run now" triggers; the cron
// runner receives the same instance at construction time.
func (h *ReportScheduleHandler) WithEmail(email *service.EmailService) *ReportScheduleHandler {
	h.email = email
	return h
}

type reportScheduleRequest struct {
	Name       string `json:"name" binding:"required"`
	Frequency  string `json:"frequency" binding:"required"`
	Recipients string `json:"recipients" binding:"required"`
	Enabled    *bool  `json:"enabled"`
}

type reportScheduleValidateError string

func (e reportScheduleValidateError) Error() string { return string(e) }

func validateReportSchedule(req reportScheduleRequest, now time.Time) (name, freq, recipients string, next time.Time, err error) {
	name = strings.TrimSpace(req.Name)
	if name == "" {
		return "", "", "", time.Time{}, reportScheduleValidateError("报表名称不能为空")
	}
	if utf8.RuneCountInString(name) > 64 {
		return "", "", "", time.Time{}, reportScheduleValidateError("报表名称不能超过 64 个字符")
	}
	freq = service.NormalizeReportFrequency(req.Frequency)
	if freq == "" {
		return "", "", "", time.Time{}, reportScheduleValidateError("发送频率仅支持 daily / weekly / monthly")
	}
	list, parseErr := service.ParseReportRecipients(req.Recipients)
	if parseErr != nil {
		return "", "", "", time.Time{}, reportScheduleValidateError(parseErr.Error())
	}
	recipients = strings.Join(list, ",")
	next = service.NextReportRun(freq, now)
	return name, freq, recipients, next, nil
}

func (h *ReportScheduleHandler) List(c *gin.Context) {
	rows := make([]model.ReportSchedule, 0)
	if err := h.db.Where("workspace_id = ?", workspaceID(c)).Order("id DESC").Limit(100).Find(&rows).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to list report schedules")
		return
	}
	pkg.Success(c, rows)
}

func (h *ReportScheduleHandler) Create(c *gin.Context) {
	var req reportScheduleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "name, frequency and recipients are required")
		return
	}
	now := time.Now()
	name, freq, recipients, next, err := validateReportSchedule(req, now)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return
	}
	row := model.ReportSchedule{
		WorkspaceID: workspaceID(c),
		Name:        name,
		Frequency:   freq,
		Recipients:  recipients,
		Enabled:     req.Enabled == nil || *req.Enabled,
		NextRunAt:   next,
	}
	if uid := c.GetUint64("user_id"); uid > 0 {
		row.CreatedBy = &uid
	}
	if err := h.db.Create(&row).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to create report schedule")
		return
	}
	auditLog(c, h.auditSvc, "stats", "report_schedule_update", row.ID, `{"action":"create"}`)
	pkg.Success(c, row)
}

func (h *ReportScheduleHandler) Update(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	var req reportScheduleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "name, frequency and recipients are required")
		return
	}
	wsID := workspaceID(c)
	var existing model.ReportSchedule
	if err := h.db.Where("id = ? AND workspace_id = ?", id, wsID).First(&existing).Error; err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "report schedule not found")
		return
	}
	now := time.Now()
	name, freq, recipients, next, valErr := validateReportSchedule(req, now)
	if valErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, valErr.Error())
		return
	}
	enabled := existing.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if freq == existing.Frequency {
		// Keep the existing cadence unless it is being (re-)enabled after lapsing.
		next = existing.NextRunAt
		if enabled && (!existing.Enabled || next.Before(now)) {
			next = service.NextReportRun(freq, now)
		}
	}
	updates := map[string]interface{}{
		"name": name, "frequency": freq, "recipients": recipients, "enabled": enabled, "next_run_at": next,
	}
	if err := h.db.Model(&model.ReportSchedule{}).Where("id = ? AND workspace_id = ?", id, wsID).Updates(updates).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to update report schedule")
		return
	}
	existing.Name, existing.Frequency, existing.Recipients, existing.Enabled, existing.NextRunAt = name, freq, recipients, enabled, next
	auditLog(c, h.auditSvc, "stats", "report_schedule_update", existing.ID, `{"action":"update"}`)
	pkg.Success(c, existing)
}

func (h *ReportScheduleHandler) Delete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	res := h.db.Where("id = ? AND workspace_id = ?", id, workspaceID(c)).Delete(&model.ReportSchedule{})
	if res.Error != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to delete report schedule")
		return
	}
	if res.RowsAffected == 0 {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "report schedule not found")
		return
	}
	auditLog(c, h.auditSvc, "stats", "report_schedule_update", id, `{"action":"delete"}`)
	pkg.Success(c, gin.H{"deleted": true})
}

// RunNow sends a schedule immediately (used for testing SMTP and for the
// console's "立即发送" button). It never bypasses the EmailService's
// configured-SMTP check; without SMTP the returned schedule records why.
func (h *ReportScheduleHandler) RunNow(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	wsID := workspaceID(c)
	var row model.ReportSchedule
	if err := h.db.Where("id = ? AND workspace_id = ?", id, wsID).First(&row).Error; err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "report schedule not found")
		return
	}
	service.RunReportSchedule(h.db, h.email, &row, time.Now())
	auditLog(c, h.auditSvc, "stats", "report_schedule_run", row.ID, `{"id":`+strconv.FormatUint(row.ID, 10)+`}`)
	pkg.Success(c, row)
}
