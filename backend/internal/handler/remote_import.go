package handler

import (
	"errors"
	"net/http"
	"strings"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// RemoteImportRequest asks the server to pull links from a third-party
// short-link provider API and import them into the caller's workspace (v1.20).
type RemoteImportRequest struct {
	Source   string  `json:"source" binding:"required"`
	BaseURL  string  `json:"base_url" binding:"required"`
	APIKey   string  `json:"api_key" binding:"required"`
	DomainID *uint64 `json:"domain_id"`
	// MaxItems caps how many rows are fetched (default/max 500).
	MaxItems int `json:"max_items"`
}

// ImportRemote pulls links from Shlink / Kutt / Bitly over their REST APIs,
// then funnels them through the same batch import pipeline as file uploads.
func (h *ShortUrlHandler) ImportRemote(c *gin.Context) {
	var req RemoteImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "source, base_url and api_key are required")
		return
	}
	req.BaseURL = strings.TrimSpace(req.BaseURL)
	req.APIKey = strings.TrimSpace(req.APIKey)
	userID := c.GetUint64("user_id")

	fetched, err := service.FetchRemoteImport(c.Request.Context(), req.Source, req.BaseURL, req.APIKey, req.MaxItems)
	if err != nil {
		status := http.StatusBadRequest
		code := pkg.CodeValidation
		if errors.Is(err, service.ErrRemoteSourceUnsupported) {
			code = pkg.CodeValidation
		}
		pkg.Fail(c, status, code, err.Error())
		return
	}
	if len(fetched.Items) == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "远端没有可导入的短链")
		return
	}
	h.finishImport(c, fetched.Items, req.DomainID, userID)
}
