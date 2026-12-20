package handler

import (
	"net/http"
	"strconv"
	"strings"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// OGImageHandler serves uploaded Open Graph preview images (v1.20).
type OGImageHandler struct {
	db       *gorm.DB
	auditSvc service.AuditService
}

func NewOGImageHandler(db *gorm.DB, auditSvc service.AuditService) *OGImageHandler {
	return &OGImageHandler{db: db, auditSvc: auditSvc}
}

type uploadOGImageRequest struct {
	Data string `json:"data" binding:"required"`
}

// Upload stores a validated base64 image for the caller's workspace and returns
// its public URL (to be stored in short_urls.og_image).
func (h *OGImageHandler) Upload(c *gin.Context) {
	var req uploadOGImageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "data (base64 image data URL) is required")
		return
	}
	data, mime, err := service.DecodeOGImageDataURL(req.Data)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return
	}
	wsID := workspaceID(c)
	var count int64
	if err := h.db.Model(&model.OGImage{}).Where("workspace_id = ?", wsID).Count(&count).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to check image quota")
		return
	}
	if count >= service.OGImageMaxPerWorkspace {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "当前工作区上传的预览图片已达上限，请先删除不再使用的短链引用或稍后重试")
		return
	}
	token, err := service.NewOGImageToken()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to create image token")
		return
	}
	var userID *uint64
	if uid := c.GetUint64("user_id"); uid > 0 {
		userID = &uid
	}
	row := model.OGImage{
		WorkspaceID: wsID,
		Token:       token,
		Mime:        mime,
		SizeBytes:   uint32(len(data)),
		Data:        data,
		CreatedBy:   userID,
	}
	if err := h.db.Create(&row).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to store image")
		return
	}
	origin := strings.TrimRight(strings.TrimSpace(config.Get().Public.BaseURL), "/")
	if origin == "" {
		scheme := "http"
		if pkg.RequestIsHTTPS(c) {
			scheme = "https"
		}
		origin = scheme + "://" + c.Request.Host
	}
	url := origin + "/public/og-images/" + token
	auditLog(c, h.auditSvc, "short_url", "og_image_upload", 0, `{"size":`+strconv.Itoa(len(data))+`}`)
	pkg.Success(c, gin.H{
		"token":      token,
		"url":        url,
		"mime":       mime,
		"size_bytes": len(data),
	})
}

// Serve is the public, unauthenticated read endpoint for stored images. Tokens
// are unguessable; responses are immutable and explicitly typed so the URL can
// be handed to social crawlers as og:image.
func (h *OGImageHandler) Serve(c *gin.Context) {
	token := c.Param("token")
	if !service.IsOGImageToken(token) {
		c.Status(http.StatusNotFound)
		return
	}
	var row model.OGImage
	if err := h.db.Select("mime", "data").Where("token = ?", token).First(&row).Error; err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.Header("ETag", `"`+token+`"`)
	if strings.TrimSpace(c.GetHeader("If-None-Match")) == `"`+token+`"` {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, row.Mime, row.Data)
}
