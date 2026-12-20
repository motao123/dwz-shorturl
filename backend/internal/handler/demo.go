package handler

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// DemoHandler provides one-click sample data for first-run onboarding (v1.20).
// Seeded links carry short_urls.is_demo=1 and unique targets, so they never
// collide with real links; cleanup only removes demo rows in the caller's
// workspace. Both actions are workspace-scoped and audited.
type DemoHandler struct {
	db       *gorm.DB
	svc      service.ShortUrlService
	auditSvc service.AuditService
}

func NewDemoHandler(db *gorm.DB, svc service.ShortUrlService, auditSvc service.AuditService) *DemoHandler {
	return &DemoHandler{db: db, svc: svc, auditSvc: auditSvc}
}

type demoSeedSpec struct {
	Path  string
	Title string
}

var demoSeedSpecs = []demoSeedSpec{
	{"/", "示例 · 产品首页"},
	{"/pricing", "示例 · 价格方案"},
	{"/launch-2026", "示例 · 新品发布会"},
	{"/docs/quickstart", "示例 · 快速上手文档"},
}

func demoRandomSuffix() string {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return "demo"
	}
	return hex.EncodeToString(buf)
}

func (h *DemoHandler) Seed(c *gin.Context) {
	wsID := workspaceID(c)
	userID := c.GetUint64("user_id")
	scoped := h.svc.WithWorkspace(wsID)

	var existing []model.ShortUrl
	if err := h.db.Where("workspace_id = ? AND is_demo = 1", wsID).Find(&existing).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to check demo data")
		return
	}
	if len(existing) > 0 {
		// Idempotent: a second click returns the links that are already there
		// instead of piling up duplicate demo rows.
		pkg.Success(c, gin.H{"created": 0, "existing": len(existing), "links": demoRows(existing)})
		return
	}

	suffix := demoRandomSuffix()
	created := make([]model.ShortUrl, 0, len(demoSeedSpecs))
	for i, spec := range demoSeedSpecs {
		target := "https://example.com" + spec.Path + "?dwz_demo=" + suffix + "-" + string(rune('a'+i))
		record, err := scoped.Create(target, "", 0, nil, &userID, "web", c.ClientIP(), "")
		if err != nil {
			continue
		}
		_ = h.db.Model(&model.ShortUrl{}).Where("id = ?", record.ID).Updates(map[string]interface{}{
			"title":   spec.Title,
			"is_demo": true,
		}).Error
		record.Title = spec.Title
		record.IsDemo = true
		created = append(created, *record)
	}
	if len(created) == 0 {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to create demo links")
		return
	}
	auditLog(c, h.auditSvc, "short_url", "demo_seed", 0, `{"count":`+strconv.Itoa(len(created))+`}`)
	pkg.Success(c, gin.H{"created": len(created), "existing": 0, "links": demoRows(created)})
}

func (h *DemoHandler) Cleanup(c *gin.Context) {
	wsID := workspaceID(c)
	var rows []model.ShortUrl
	if err := h.db.Where("workspace_id = ? AND is_demo = 1", wsID).Find(&rows).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to load demo data")
		return
	}
	scoped := h.svc.WithWorkspace(wsID)
	deleted := 0
	for _, row := range rows {
		if err := scoped.Delete(row.ID); err != nil {
			continue
		}
		deleted++
	}
	// Safety net: if a demo row could not go through the service (e.g. its
	// public mirror row was already gone), hard-remove the flagged rows so the
	// workspace is actually clean after the user clicks "清理示例数据".
	var remaining int64
	_ = h.db.Model(&model.ShortUrl{}).Where("workspace_id = ? AND is_demo = 1", wsID).Count(&remaining).Error
	if remaining > 0 {
		hard := h.db.Unscoped().Where("workspace_id = ? AND is_demo = 1", wsID).Delete(&model.ShortUrl{})
		if hard.Error == nil {
			deleted += int(hard.RowsAffected)
		}
	}
	auditLog(c, h.auditSvc, "short_url", "demo_cleanup", 0, `{"count":`+strconv.Itoa(deleted)+`}`)
	pkg.Success(c, gin.H{"deleted": deleted})
}

type demoLinkRow struct {
	ID       uint64 `json:"id"`
	UID      string `json:"uid"`
	ShortURL string `json:"short_url"`
	Title    string `json:"title"`
}

func demoRows(rows []model.ShortUrl) []demoLinkRow {
	out := make([]demoLinkRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, demoLinkRow{
			ID: r.ID, UID: r.UID, ShortURL: service.PublicShortURL(r.UID), Title: r.Title,
		})
	}
	return out
}
