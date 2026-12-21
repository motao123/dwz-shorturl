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

// UTMPresetHandler manages reusable UTM templates (v1.20). Admin presets are
// workspace-scoped (member_id = 0); since v1.26 members can also save their own
// presets from the member center, scoped by member_id and invisible to the
// workspace pool.
type UTMPresetHandler struct {
	db       *gorm.DB
	auditSvc service.AuditService
}

const utmPresetMemberLimit = 100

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

// presetScope limits queries to either the workspace admin pool (member_id = 0)
// or one member's private presets (v1.26).
func (h *UTMPresetHandler) presetScope(c *gin.Context, byMember bool) *gorm.DB {
	q := h.db.Model(&model.UTMPreset{})
	if byMember {
		return q.Where("member_id = ?", c.GetUint64("member_id"))
	}
	return q.Where("workspace_id = ? AND member_id = 0", workspaceID(c))
}

func (h *UTMPresetHandler) List(c *gin.Context) { h.listPresets(c, false) }

func (h *UTMPresetHandler) MemberList(c *gin.Context) { h.listPresets(c, true) }

func (h *UTMPresetHandler) listPresets(c *gin.Context, byMember bool) {
	rows := make([]model.UTMPreset, 0)
	if err := h.presetScope(c, byMember).Order("id DESC").Limit(200).Find(&rows).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to list utm presets")
		return
	}
	pkg.Success(c, rows)
}

func (h *UTMPresetHandler) Create(c *gin.Context) { h.createPreset(c, false) }

func (h *UTMPresetHandler) MemberCreate(c *gin.Context) { h.createPreset(c, true) }

func (h *UTMPresetHandler) createPreset(c *gin.Context, byMember bool) {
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
	if byMember {
		memberID := c.GetUint64("member_id")
		var total int64
		if err := h.db.Model(&model.UTMPreset{}).Where("member_id = ?", memberID).Count(&total).Error; err != nil {
			pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to count utm presets")
			return
		}
		if total >= utmPresetMemberLimit {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "最多保存 100 个 UTM 预设，请先删除不用的预设")
			return
		}
		row.MemberID = memberID
		row.WorkspaceID = 1
	} else {
		row.WorkspaceID = workspaceID(c)
	}
	var dup int64
	if err := h.presetScope(c, byMember).Where("name = ?", row.Name).Count(&dup).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to check preset name")
		return
	}
	if dup > 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "同名 UTM 预设已存在")
		return
	}
	if !byMember {
		if uid := c.GetUint64("user_id"); uid > 0 {
			row.CreatedBy = &uid
		}
	}
	if err := h.db.Create(&row).Error; err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate") {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "同名 UTM 预设已存在")
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to create utm preset")
		return
	}
	if !byMember {
		auditLog(c, h.auditSvc, "short_url", "utm_preset_update", row.ID, `{"action":"create"}`)
	}
	pkg.Success(c, row)
}

func (h *UTMPresetHandler) Update(c *gin.Context) { h.updatePreset(c, false) }

func (h *UTMPresetHandler) MemberUpdate(c *gin.Context) { h.updatePreset(c, true) }

func (h *UTMPresetHandler) updatePreset(c *gin.Context, byMember bool) {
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
	var existing model.UTMPreset
	if err := h.presetScope(c, byMember).Where("id = ?", id).First(&existing).Error; err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "utm preset not found")
		return
	}
	var dup int64
	if err := h.presetScope(c, byMember).Where("name = ? AND id <> ?", row.Name, id).Count(&dup).Error; err != nil {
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
	if err := h.presetScope(c, byMember).Where("id = ?", id).Updates(updates).Error; err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate") {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "同名 UTM 预设已存在")
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to update utm preset")
		return
	}
	existing.Name, existing.Source, existing.Medium = row.Name, row.Source, row.Medium
	existing.Campaign, existing.Term, existing.Content = row.Campaign, row.Term, row.Content
	if !byMember {
		auditLog(c, h.auditSvc, "short_url", "utm_preset_update", existing.ID, `{"action":"update"}`)
	}
	pkg.Success(c, existing)
}

func (h *UTMPresetHandler) Delete(c *gin.Context) { h.deletePreset(c, false) }

func (h *UTMPresetHandler) MemberDelete(c *gin.Context) { h.deletePreset(c, true) }

func (h *UTMPresetHandler) deletePreset(c *gin.Context, byMember bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	res := h.presetScope(c, byMember).Where("id = ?", id).Delete(&model.UTMPreset{})
	if res.Error != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to delete utm preset")
		return
	}
	if res.RowsAffected == 0 {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "utm preset not found")
		return
	}
	if !byMember {
		auditLog(c, h.auditSvc, "short_url", "utm_preset_update", id, `{"action":"delete"}`)
	}
	pkg.Success(c, gin.H{"deleted": true})
}
