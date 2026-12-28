package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// v1.32 collaboration endpoints: internal notes on links (handled through the
// short-url handler), bulk find-and-replace and per-link change history.

const maxLinkNotesRunes = 500

// normalizeLinkNotes trims and length-checks the link's internal memo.
func normalizeLinkNotes(raw string) (string, error) {
	notes := strings.TrimSpace(raw)
	if utf8.RuneCountInString(notes) > maxLinkNotesRunes {
		return "", fmt.Errorf("备注不能超过 %d 个字符", maxLinkNotesRunes)
	}
	return notes, nil
}

// applyCreateNotes copies the memo into the create options.
func applyCreateNotes(req CreateShortUrlRequest, opt *service.LinkOptions) error {
	notes, err := normalizeLinkNotes(req.Notes)
	if err != nil {
		return err
	}
	opt.Notes = notes
	return nil
}

// applyUpdateNotes implements the three-state update semantics: an omitted
// notes field leaves the existing memo untouched, an empty string clears it.
func applyUpdateNotes(opts []service.LinkUpdateOptions, req UpdateShortUrlRequest) ([]service.LinkUpdateOptions, error) {
	if req.Notes == nil {
		return opts, nil
	}
	notes, err := normalizeLinkNotes(*req.Notes)
	if err != nil {
		return nil, err
	}
	var o service.LinkUpdateOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	o.NotesSet = true
	o.Notes = notes
	return []service.LinkUpdateOptions{o}, nil
}

// LinkCollabHandler serves bulk find-and-replace and per-link history.
type LinkCollabHandler struct {
	svc   service.ShortUrlService
	audit service.AuditService
}

func NewLinkCollabHandler(svc service.ShortUrlService, auditSvc service.AuditService) *LinkCollabHandler {
	return &LinkCollabHandler{svc: svc, audit: auditSvc}
}

// BatchReplaceRequest describes a bulk target-URL find-and-replace.
type BatchReplaceRequest struct {
	IDs    []uint64 `json:"ids" binding:"required,min=1"`
	Old    string   `json:"old" binding:"required"`
	New    string   `json:"new"`
	DryRun bool     `json:"dry_run"`
}

// BatchReplace previews (dry_run=true) or applies (dry_run=false) a
// find-and-replace over the selected links' target URLs.
func (h *LinkCollabHandler) BatchReplace(c *gin.Context) {
	var req BatchReplaceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "ids 不能为空且需填写要查找的文本")
		return
	}
	ws := workspaceID(c)
	res, err := h.svc.WithWorkspace(ws).BatchReplace(req.IDs, req.Old, req.New, req.DryRun)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	if !req.DryRun && res.Updated > 0 {
		for _, it := range res.Items {
			detail, _ := json.Marshal(map[string]string{"before": it.Before, "after": it.After})
			auditLog(c, h.audit, "short_url", "short_url_batch_replace", it.ID, string(detail))
		}
		pkg.Success(c, res)
		return
	}
	pkg.Success(c, res)
}

// History returns the audit trail for one short link.
func (h *LinkCollabHandler) History(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	logs, err := h.svc.WithWorkspace(workspaceID(c)).LinkHistory(id, 50)
	if err != nil {
		if errors.Is(err, service.ErrShortURLNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "查询变更历史失败")
		return
	}
	pkg.Success(c, logs)
}
