package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type ViolationHandler struct {
	svc      service.ViolationService
	auditSvc service.AuditService
	// limiter bounds how often one admin may trigger notification emails.
	limiter *pkg.RateLimiter
}

func NewViolationHandler(svc service.ViolationService, auditSvc service.AuditService) *ViolationHandler {
	return &ViolationHandler{svc: svc, auditSvc: auditSvc}
}

type MarkReviewedRequest struct {
	Note string `json:"note"`
}

// FeedbackRequest is the admin payload for answering a report's author.
// Result is one of removed / dismissed / need_info; Notify opts into the
// optional (and rate-limited) outcome email.
type FeedbackRequest struct {
	Result string `json:"result"`
	Note   string `json:"note"`
	Notify bool   `json:"notify"`
}

func (h *ViolationHandler) List(c *gin.Context) {
	page, perPage := pkg.ParsePagination(c)
	keyword := c.Query("keyword")
	var reviewed *int8
	if s := c.Query("reviewed"); s != "" {
		if v, err := strconv.ParseInt(s, 10, 8); err == nil {
			st := int8(v)
			reviewed = &st
		}
	}

	list, total, err := h.svc.List(page, perPage, reviewed, keyword)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "query failed")
		return
	}

	pkg.Paginated(c, list, total, page, perPage)
}

func (h *ViolationHandler) MarkReviewed(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	var req MarkReviewedRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid request body")
		return
	}

	if err := h.svc.MarkReviewed(id, req.Note); err != nil {
		if errors.Is(err, service.ErrViolationNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "record not found")
			return
		}
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}

	h.audit(c, "violation_review", id, fmt.Sprintf(`{"note":%s}`, strconv.Quote(req.Note)))
	pkg.Success(c, nil)
}

// WithLimiter wires the rate limiter used by the optional notification email.
func (h *ViolationHandler) WithLimiter(rl *pkg.RateLimiter) *ViolationHandler {
	h.limiter = rl
	return h
}

// SetFeedback records the reporter-facing outcome of a report (P2-2). The
// moderation memo (note) stays internal; this writes the separate outward
// feedback fields the reporter can read back with their query ticket.
func (h *ViolationHandler) SetFeedback(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	var req FeedbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid request body")
		return
	}
	userID := c.GetUint64("user_id")
	rec, err := h.svc.SetFeedback(id, service.FeedbackInput{
		Result: req.Result,
		Note:   req.Note,
		Notify: req.Notify,
	}, userID, h.limiter)
	if err != nil {
		if errors.Is(err, service.ErrViolationNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "record not found")
			return
		}
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return
	}
	h.audit(c, "violation_feedback", id, string(mustJSON(gin.H{
		"result":        rec.FeedbackResult,
		"notify":        req.Notify,
		"notify_status": rec.NotifyStatus,
	})))
	pkg.Success(c, gin.H{
		"id":              rec.ID,
		"feedback_result": rec.FeedbackResult,
		"feedback_note":   rec.FeedbackNote,
		"feedback_at":     rec.FeedbackAt,
		"notify_status":   rec.NotifyStatus,
		"notify_error":    rec.NotifyError,
	})
}

// PublicReportStatus answers a reporter's own lookup by query ticket. It is
// mounted on the unauthenticated report endpoint, so it must never echo the
// reporter's IP/contact or the internal moderation memo — PublicReportStatus
// simply has no such fields.
func (h *ViolationHandler) PublicReportStatus(c *gin.Context) {
	ticket := c.Query("ticket")
	if ticket == "" {
		if body, ok := c.GetPostForm("ticket"); ok {
			ticket = body
		}
	}
	status, err := h.svc.PublicStatusByTicket(ticket)
	if err != nil {
		// One indistinguishable answer for malformed and unknown tickets: telling
		// them apart would turn this endpoint into a ticket-enumeration oracle.
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "未找到对应的举报记录，请核对查询编号")
		return
	}
	pkg.Success(c, status)
}

// NotificationStatus reports whether the optional outcome email is usable, so
// the admin UI can disable the checkbox with an explanation instead of letting
// an admin tick a box that will always be skipped.
func (h *ViolationHandler) NotificationStatus(c *gin.Context) {
	pkg.Success(c, gin.H{"enabled": h.svc.NotificationConfigured()})
}

type BatchViolationRequest struct {
	IDs  []uint64 `json:"ids"`
	Note string   `json:"note"`
}

func (h *ViolationHandler) BatchReview(c *gin.Context) {
	var req BatchViolationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid request body")
		return
	}
	affected, err := h.svc.BatchMarkReviewed(req.IDs, req.Note)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	detail, _ := json.Marshal(gin.H{"ids": req.IDs, "note": req.Note, "affected": affected})
	h.audit(c, "violation_batch_review", 0, string(detail))
	pkg.Success(c, gin.H{"affected": affected})
}

func (h *ViolationHandler) BatchDelete(c *gin.Context) {
	var req BatchViolationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid request body")
		return
	}
	affected, err := h.svc.BatchDelete(req.IDs)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	detail, _ := json.Marshal(gin.H{"ids": req.IDs, "affected": affected})
	h.audit(c, "violation_batch_delete", 0, string(detail))
	pkg.Success(c, gin.H{"affected": affected})
}

func (h *ViolationHandler) Delete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	if err := h.svc.Delete(id); err != nil {
		if errors.Is(err, service.ErrViolationNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "record not found")
			return
		}
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}

	h.audit(c, "violation_delete", id, `{"action":"delete"}`)
	pkg.Success(c, nil)
}

// mustJSON marshals a small audit payload; a failure is impossible for the
// map[string]interface{} values used here and degrades to "{}" rather than ""
// so the audit column never ends up with a NULL-looking blob.
func mustJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// audit records the action to the audit log (best-effort).
func (h *ViolationHandler) audit(c *gin.Context, action string, resourceID uint64, detail string) {
	if h.auditSvc == nil {
		return
	}
	uid := c.GetUint64("user_id")
	_ = h.auditSvc.Log(&uid, action, "violation", strconv.FormatUint(resourceID, 10), detail, c.ClientIP(), c.GetHeader("User-Agent"))
}
