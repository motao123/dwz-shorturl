package handler

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"
	"time"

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
	// Generate lightweight demo click history so the dashboard, trend chart and
	// geographic breakdown are immediately populated (v1.30 onboarding polish).
	// All rows point at demo short_url_id values and are removed by Cleanup.
	clickTotal := h.seedDemoClicks(created)
	auditLog(c, h.auditSvc, "short_url", "demo_seed", 0, `{"count":`+strconv.Itoa(len(created))+`,"clicks":`+strconv.Itoa(clickTotal)+`}`)
	pkg.Success(c, gin.H{"created": len(created), "existing": 0, "clicks": clickTotal, "links": demoRows(created)})
}

// seedDemoClicks inserts deterministic demo click logs across the last 7 days
// for freshly seeded demo links, and updates each link's clicks counter so the
// list and overview cards agree with the click-log based charts.
func (h *DemoHandler) seedDemoClicks(created []model.ShortUrl) int {
	now := time.Now()
	countries := []string{"CN", "CN", "CN", "CN", "US", "SG", "JP", "DE"}
	referers := []string{
		"https://www.baidu.com/s?wd=demo",
		"https://www.google.com/",
		"https://mp.weixin.qq.com/",
		"https://weibo.com/",
		"",
	}
	agents := []string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15",
	}
	total := 0
	for linkIdx, record := range created {
		logs := make([]model.ClickLog, 0, 48)
		for dayIdx := 0; dayIdx < 7; dayIdx++ {
			daysAgo := 6 - dayIdx
			cnt := 4 + (linkIdx*3+dayIdx*2)%6 // 4..9 clicks per day per link
			for j := 0; j < cnt; j++ {
				k := linkIdx*10 + dayIdx*3 + j
				ts := now.Add(-time.Duration(j) * time.Minute)
				if daysAgo > 0 {
					ts = now.AddDate(0, 0, -daysAgo).Add(-time.Duration(j*17) * time.Minute)
				}
				logs = append(logs, model.ClickLog{
					ShortUrlID: record.ID,
					IP:         "203.0.113." + strconv.Itoa(10+(k%180)),
					UserAgent:  agents[k%len(agents)],
					Referer:    referers[k%len(referers)],
					Country:    countries[k%len(countries)],
					IsBot:      false,
					CreatedAt:  ts,
				})
			}
		}
		if len(logs) == 0 {
			continue
		}
		if err := h.db.Create(&logs).Error; err != nil {
			continue
		}
		_ = h.db.Model(&model.ShortUrl{}).Where("id = ?", record.ID).
			UpdateColumn("clicks", len(logs)).Error
		total += len(logs)
	}
	return total
}

func (h *DemoHandler) Cleanup(c *gin.Context) {
	wsID := workspaceID(c)
	var rows []model.ShortUrl
	if err := h.db.Where("workspace_id = ? AND is_demo = 1", wsID).Find(&rows).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to load demo data")
		return
	}
	ids := make([]uint64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	if len(ids) > 0 {
		// Demo click history is owned by the demo links; remove it first so the
		// statistics return to their pre-demo baseline after cleanup.
		_ = h.db.Where("short_url_id IN ?", ids).Delete(&model.ClickLog{}).Error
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
