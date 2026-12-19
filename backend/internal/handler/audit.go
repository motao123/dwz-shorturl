package handler

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type AuditHandler struct {
	svc service.AuditService
}

func NewAuditHandler(svc service.AuditService) *AuditHandler {
	return &AuditHandler{svc: svc}
}

func parseAuditFilters(c *gin.Context) repository.AuditFilters {
	ws := workspaceID(c)
	filters := repository.AuditFilters{
		WorkspaceID: &ws,
		Action:      c.Query("action"),
	}

	if uid := c.Query("user_id"); uid != "" {
		v, err := strconv.ParseUint(uid, 10, 64)
		if err == nil {
			filters.UserID = &v
		}
	}

	if df := c.Query("date_from"); df != "" {
		t, err := time.Parse("2006-01-02", df)
		if err == nil {
			filters.DateFrom = &t
		}
	}

	if dt := c.Query("date_to"); dt != "" {
		t, err := time.Parse("2006-01-02", dt)
		if err == nil {
			end := t.Add(24*time.Hour - time.Millisecond)
			filters.DateTo = &end
		}
	}

	return filters
}

func (h *AuditHandler) List(c *gin.Context) {
	page, perPage := pkg.ParsePagination(c)
	filters := parseAuditFilters(c)

	list, total, err := h.svc.List(page, perPage, filters)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "query failed")
		return
	}

	pkg.Paginated(c, list, total, page, perPage)
}

// Anomalies returns suspicious-activity heuristics shown as a banner on the
// audit log page.
func (h *AuditHandler) Anomalies(c *gin.Context) {
	rows, err := h.svc.Anomalies()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "anomaly query failed")
		return
	}
	pkg.Success(c, rows)
}

// Export streams the currently filtered audit logs as CSV (UTF-8 with BOM so
// Excel opens Chinese headers correctly). Capped at 10000 rows to keep a single
// export from monopolising the DB connection.
func (h *AuditHandler) Export(c *gin.Context) {
	filters := parseAuditFilters(c)
	const pageSize = 500
	const maxRows = 10000

	var all []model.AuditLog
	for page := 1; len(all) < maxRows; page++ {
		list, total, err := h.svc.List(page, pageSize, filters)
		if err != nil {
			pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "query failed")
			return
		}
		all = append(all, list...)
		if len(list) < pageSize || int64(len(all)) >= total {
			break
		}
	}
	if len(all) > maxRows {
		all = all[:maxRows]
	}

	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="audit-logs.csv"`)
	_, _ = c.Writer.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(c.Writer)
	_ = w.Write([]string{"ID", "时间", "用户ID", "操作", "资源", "资源ID", "IP", "User-Agent", "详情"})
	for _, log := range all {
		uid := ""
		if log.UserID != nil {
			uid = strconv.FormatUint(*log.UserID, 10)
		}
		detail := ""
		if log.Detail != nil {
			detail = string(*log.Detail)
		}
		// IP / User-Agent / detail are attacker-influenced (X-Forwarded-For,
		// User-Agent header), so every field goes through the formula guard (F7).
		_ = w.Write([]string{
			strconv.FormatUint(log.ID, 10),
			log.CreatedAt.Format("2006-01-02 15:04:05"),
			pkg.CSVGuardPrefix(uid),
			pkg.CSVGuardPrefix(log.Action),
			pkg.CSVGuardPrefix(log.Resource),
			pkg.CSVGuardPrefix(log.ResourceID),
			pkg.CSVGuardPrefix(log.IP),
			pkg.CSVGuardPrefix(log.UserAgent),
			pkg.CSVGuardPrefix(detail),
		})
	}
	w.Flush()
}

func (h *AuditHandler) GetByID(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	log, err := h.svc.GetByID(id)
	if err != nil || log.WorkspaceID != workspaceID(c) {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "audit log not found")
		return
	}

	pkg.Success(c, log)
}

// auditLog records an admin action to the audit log (best-effort). It is safe
// to call when auditSvc is nil.
func auditLog(c *gin.Context, auditSvc service.AuditService, resource, action string, resourceID uint64, detail string) {
	if auditSvc == nil {
		return
	}
	uid := c.GetUint64("user_id")
	if wl, ok := auditSvc.(interface {
		LogWorkspace(workspaceID uint64, userID *uint64, action, resource, resourceID, detail, ip, ua string) error
	}); ok {
		_ = wl.LogWorkspace(workspaceID(c), &uid, action, resource, strconv.FormatUint(resourceID, 10), detail, c.ClientIP(), c.GetHeader("User-Agent"))
		return
	}
	_ = auditSvc.Log(&uid, action, resource, strconv.FormatUint(resourceID, 10), detail, c.ClientIP(), c.GetHeader("User-Agent"))
}
