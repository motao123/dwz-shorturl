package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// TagRequest is the create payload for workspace tags (v1.40).
type TagRequest struct {
	Name  string `json:"name" binding:"required"`
	Color string `json:"color"`
}

// TagUpdateRequest renames/recolors an existing workspace tag.
type TagUpdateRequest struct {
	Name  string `json:"name" binding:"required"`
	Color string `json:"color"`
}

// BatchTagsRequest adds and/or removes tags across selected links. The two
// arrays must be disjoint.
type BatchTagsRequest struct {
	IDs          []uint64 `json:"ids" binding:"required,min=1"`
	AddTagIDs    []uint64 `json:"add_tag_ids"`
	RemoveTagIDs []uint64 `json:"remove_tag_ids"`
}

// parseTagIDsQuery parses the comma-separated tag_ids filter used by the admin
// and member link lists (AND semantics: a link must carry every listed tag).
func parseTagIDsQuery(raw string) []uint64 {
	out := make([]uint64, 0)
	seen := make(map[uint64]bool)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		v, err := strconv.ParseUint(part, 10, 64)
		if err != nil || v == 0 || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

func failTagError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrTagNotFound):
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, err.Error())
	case errors.Is(err, service.ErrShortURLNotFound), errors.Is(err, service.ErrMemberLinkNotFound):
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, err.Error())
	case errors.Is(err, service.ErrTagDBUnavailable):
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "标签服务暂不可用")
	default:
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
	}
}

// ---- admin console (short_urls.read / short_urls.update) ----

func (h *ShortUrlHandler) ListTags(c *gin.Context) {
	tags, err := h.scoped(c).ListTags()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "加载标签失败")
		return
	}
	pkg.Success(c, tags)
}

func (h *ShortUrlHandler) CreateTag(c *gin.Context) {
	var req TagRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "标签名称不能为空")
		return
	}
	tag, err := h.scoped(c).CreateTag(req.Name, req.Color)
	if err != nil {
		if errors.Is(err, service.ErrTagDBUnavailable) {
			pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "标签服务暂不可用")
			return
		}
		failTagError(c, err)
		return
	}
	auditLog(c, h.auditSvc, "tag", "tag_create", tag.ID, `{"name":`+strconv.Quote(tag.Name)+`}`)
	pkg.Success(c, tag)
}

func (h *ShortUrlHandler) UpdateTag(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	var req TagUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "标签名称不能为空")
		return
	}
	tag, err := h.scoped(c).UpdateTag(id, req.Name, req.Color)
	if err != nil {
		failTagError(c, err)
		return
	}
	auditLog(c, h.auditSvc, "tag", "tag_update", tag.ID, `{"name":`+strconv.Quote(tag.Name)+`}`)
	pkg.Success(c, tag)
}

func (h *ShortUrlHandler) DeleteTag(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	if err := h.scoped(c).DeleteTag(id); err != nil {
		failTagError(c, err)
		return
	}
	auditLog(c, h.auditSvc, "tag", "tag_delete", id, `{"deleted":true}`)
	pkg.Success(c, gin.H{"deleted": true})
}

func (h *ShortUrlHandler) BatchTags(c *gin.Context) {
	var req BatchTagsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "ids 不能为空")
		return
	}
	res, err := h.scoped(c).BatchSetLinkTags(req.IDs, req.AddTagIDs, req.RemoveTagIDs)
	if err != nil {
		failTagError(c, err)
		return
	}
	auditLog(c, h.auditSvc, "short_url", "short_url_batch_tags", 0,
		`{"updated":`+strconv.FormatInt(res.Updated, 10)+`,"added":`+strconv.FormatInt(res.Added, 10)+`,"removed":`+strconv.FormatInt(res.Removed, 10)+`}`)
	pkg.Success(c, res)
}

// ---- member console (own links only; list/create shared workspace tags) ----

func (h *MemberApiHandler) ListTags(c *gin.Context) {
	tags, err := h.svc.ListTags()
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "加载标签失败")
		return
	}
	pkg.Success(c, tags)
}

func (h *MemberApiHandler) CreateTag(c *gin.Context) {
	var req TagRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "标签名称不能为空")
		return
	}
	tag, err := h.svc.CreateTag(req.Name, req.Color)
	if err != nil {
		if errors.Is(err, service.ErrTagDBUnavailable) {
			pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "标签服务暂不可用")
			return
		}
		failTagError(c, err)
		return
	}
	pkg.Success(c, tag)
}

func (h *MemberApiHandler) BatchTagLinks(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	var req BatchTagsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "ids 不能为空")
		return
	}
	res, err := h.svc.BatchTagLinks(memberID, req.IDs, req.AddTagIDs, req.RemoveTagIDs)
	if err != nil {
		failTagError(c, err)
		return
	}
	pkg.Success(c, res)
}
