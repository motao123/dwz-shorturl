package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// UTMPresetHandler manages workspace-scoped reusable UTM templates (v1.20).
// The short-link form's UTM builder lists these presets and can apply or save
// them in one click, keeping campaign naming consistent across a team.
type UTMPresetHandler struct {
	db       *gorm.DB
	auditSvc service.AuditService
}

func NewUTMPresetHandler(db *gorm.DB, auditSvc service.AuditService) *UTMPresetHandler {
	return &UTMPresetHandler{db: db, auditSvc: auditSvc}
}

type utmPresetRequest struct {
	Name     string `json:"name" binding:"required"`
	Source   string `json:"source"`
	Medium   string `json:"medium"`
	Campaign string `json:"campaign"`
	Term     string `json:"term"`
	Content  string `json:"content"`
}

func normalizeUTMPreset(req utmPresetRequest) (model.UTMPreset, error) {
	row := model.UTMPreset{
		Name:     strings.TrimSpace(req.Name),
		Source:   strings.TrimSpace(req.Source),
		Medium:   strings.TrimSpace(req.Medium),
		Campaign: strings.TrimSpace(req.Campaign),
		Term:     strings.TrimSpace(req.Term),
		Content:  strings.TrimSpace(req.Content),
	}
	if row.Name == "" {
		return row, errors.New("预设名称不能为空")
	}
	if utf8.RuneCountInString(row.Name) > 64 {
		return row, errors.New("预设名称不能超过 64 个字符")
	}
	for _, f := range []struct {
		label string
		val   string
	}{{"source", row.Source}, {"medium", row.Medium}, {"campaign", row.Campaign}, {"term", row.Term}, {"content", row.Content}} {
		if utf8.RuneCountInString(f.val) > 128 {
			return row, errors.New("UTM 参数 " + f.label + " 不能超过 128 个字符")
		}
	}
	if row.Source == "" && row.Medium == "" && row.Campaign == "" && row.Term == "" && row.Content == "" {
		return row, errors.New("至少填写一个 UTM 参数")
	}
	return row, nil
}

func (h *UTMPresetHandler) List(c *gin.Context) {
	rows := make([]model.UTMPreset, 0)
	if err := h.db.Where("workspace_id = ?", workspaceID(c)).Order("id DESC").Limit(200).Find(&rows).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to list utm presets")
		return
	}
	pkg.Success(c, rows)
}

func (h *UTMPresetHandler) Create(c *gin.Context) {
	var req utmPresetRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "name is required")
		return
	}
	row, err := normalizeUTMPreset(req)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return
	}
	wsID := workspaceID(c)
	var dup int64
	if err := h.db.Model(&model.UTMPreset{}).Where("workspace_id = ? AND name = ?", wsID, row.Name).Count(&dup).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to check preset name")
		return
	}
	if dup > 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "同名 UTM 预设已存在")
		return
	}
	row.WorkspaceID = wsID
	if uid := c.GetUint64("user_id"); uid > 0 {
		row.CreatedBy = &uid
	}
	if err := h.db.Create(&row).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to create utm preset")
		return
	}
	auditLog(c, h.auditSvc, "short_url", "utm_preset_update", row.ID, `{"action":"create"}`)
	pkg.Success(c, row)
}

func (h *UTMPresetHandler) Update(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	var req utmPresetRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "name is required")
		return
	}
	row, err := normalizeUTMPreset(req)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return
	}
	wsID := workspaceID(c)
	var existing model.UTMPreset
	if err := h.db.Where("id = ? AND workspace_id = ?", id, wsID).First(&existing).Error; err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "utm preset not found")
		return
	}
	var dup int64
	if err := h.db.Model(&model.UTMPreset{}).Where("workspace_id = ? AND name = ? AND id <> ?", wsID, row.Name, id).Count(&dup).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to check preset name")
		return
	}
	if dup > 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "同名 UTM 预设已存在")
		return
	}
	updates := map[string]interface{}{
		"name": row.Name, "source": row.Source, "medium": row.Medium,
		"campaign": row.Campaign, "term": row.Term, "content": row.Content,
	}
	if err := h.db.Model(&model.UTMPreset{}).Where("id = ? AND workspace_id = ?", id, wsID).Updates(updates).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to update utm preset")
		return
	}
	existing.Name, existing.Source, existing.Medium = row.Name, row.Source, row.Medium
	existing.Campaign, existing.Term, existing.Content = row.Campaign, row.Term, row.Content
	auditLog(c, h.auditSvc, "short_url", "utm_preset_update", existing.ID, `{"action":"update"}`)
	pkg.Success(c, existing)
}

func (h *UTMPresetHandler) Delete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	wsID := workspaceID(c)
	res := h.db.Where("id = ? AND workspace_id = ?", id, wsID).Delete(&model.UTMPreset{})
	if res.Error != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to delete utm preset")
		return
	}
	if res.RowsAffected == 0 {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "utm preset not found")
		return
	}
	auditLog(c, h.auditSvc, "short_url", "utm_preset_update", id, `{"action":"delete"}`)
	pkg.Success(c, gin.H{"deleted": true})
}
