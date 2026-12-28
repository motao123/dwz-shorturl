package handler

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// QRExportRequest is the body of POST /admin/api/short-urls/qrcodes.
//
// The logo is uploaded inline as base64 (data URL or bare base64); there is
// deliberately no logo_url field, so the server never fetches a remote image
// (that would be an SSRF primitive reachable by any admin session).
type QRExportRequest struct {
	IDs        []uint64 `json:"ids"`
	Size       int      `json:"size"`
	Margin     *int     `json:"margin"`
	Foreground string   `json:"foreground"`
	Background string   `json:"background"`
	Level      string   `json:"level"`
	// Logo is optional; "data:image/png;base64,..." or bare base64. Same value
	// the admin UI's file picker produces after size/type validation.
	Logo string `json:"logo"`
	// v1.31 QR 2.0：输出格式（png/svg/pdf）、SVG 模板（plain/card/poster）、
	// 模块样式（square/rounded/dots）与模板文案。
	Format   string `json:"format"`
	Template string `json:"template"`
	Shape    string `json:"shape"`
	Title    string `json:"title"`
	Caption  string `json:"caption"`
}

// parseQRCodeStyle turns the request into a validated style. Kept separate from
// the handler so the rules (ranges, colours, logo sniffing) are unit-testable
// without an HTTP round-trip.
func parseQRCodeStyle(req QRExportRequest) (pkg.QRCodeStyle, error) {
	style := pkg.QRCodeStyle{
		Size:       req.Size,
		Margin:     pkg.QRDefaultMargin,
		Foreground: req.Foreground,
		Background: req.Background,
		Level:      req.Level,
		Format:     req.Format,
		Template:   req.Template,
		Shape:      req.Shape,
		Title:      req.Title,
		Caption:    req.Caption,
	}
	if req.Margin != nil {
		style.Margin = *req.Margin
	}
	logo, err := pkg.DecodeLogoDataURL(req.Logo)
	if err != nil {
		return style, err
	}
	style.Logo = logo
	return pkg.NormalizeQRCodeStyle(style)
}

// ExportQRCodes renders the selected links as a zip of PNG QR codes.
//
// Access: short_urls.read (exporting a QR you can already see is a read, not a
// write). Bounded by the per-user rate limit and the hard cap on ids in
// service.NormalizeQRTargets.
func (h *ShortUrlHandler) ExportQRCodes(c *gin.Context) {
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

	// One token per link, same budget as batch writes: rendering is CPU work and
	// a 50-link request must not be free to repeat.
	if h.rl != nil {
		userID := c.GetUint64("user_id")
		key := "qr-export:" + strconv.FormatUint(userID, 10)
		ok, err := h.rl.AllowN(c.Request.Context(), key, h.rlCfg.BatchMax, len(ids), time.Duration(h.rlCfg.BatchWindow)*time.Second)
		if err != nil {
			pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "rate limit check failed")
			return
		}
		if !ok {
			pkg.Fail(c, http.StatusTooManyRequests, pkg.CodeRateLimit, "二维码导出过于频繁，请稍后再试")
			return
		}
	}

	payload, err := h.scoped(c).ExportQRCodes(ids, style)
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

	filename := service.QRExportFileName(time.Now())
	c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "application/zip", payload)
	auditLog(c, h.auditSvc, "short_url", "short_url_qr_export", 0,
		`{"count":`+strconv.Itoa(len(ids))+`,"size":`+strconv.Itoa(style.Size)+`,"level":"`+style.Level+`"}`)
}
