package handler

import (
	"errors"
	"net/http"
	"time"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// ExportLinkQRCodes mirrors the admin batch QR export for the member console.
// Only the caller's own links are rendered (see
// memberApiService.ExportLinkQRCodes); other ids are skipped, never disclosed.
func (h *MemberApiHandler) ExportLinkQRCodes(c *gin.Context) {
	var req QRExportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid request body")
		return
	}
	ids, err := service.NormalizeQRTargets(req.IDs)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return
	}
	style, err := parseQRCodeStyle(req)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return
	}

	payload, err := h.svc.ExportLinkQRCodes(c.GetUint64("member_id"), ids, style)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrNoQRTarget):
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "选中的短链均不可用（已删除或不存在）")
		case errors.Is(err, pkg.ErrQRInvalidStyle):
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		case errors.Is(err, service.ErrTooManyQRTargets):
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		default:
			pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "qr export failed")
		}
		return
	}
	c.Header("Content-Disposition", `attachment; filename="`+service.QRExportFileName(time.Now())+`"`)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "application/zip", payload)
}
