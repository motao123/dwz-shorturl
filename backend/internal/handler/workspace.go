package handler

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// WorkspaceHandler exposes team workspace management. These routes are
// authenticated but intentionally registered before the workspace-scoping
// middleware: a user with no workspace must still be able to list or create one.
type WorkspaceHandler struct {
	svc        service.WorkspaceService
	auditSvc   service.AuditService
	webhookSvc service.WebhookService
}

func NewWorkspaceHandler(svc service.WorkspaceService, auditSvc service.AuditService) *WorkspaceHandler {
	return &WorkspaceHandler{svc: svc, auditSvc: auditSvc}
}

// WithWebhooks enables workspace.member_changed webhook events (optional so
// tests constructing the handler without a webhook service keep working).
func (h *WorkspaceHandler) WithWebhooks(svc service.WebhookService) *WorkspaceHandler {
	h.webhookSvc = svc
	return h
}

func (h *WorkspaceHandler) emitMemberChanged(workspaceID uint64, action string, userID uint64, role string) {
	if h.webhookSvc == nil {
		return
	}
	h.webhookSvc.Dispatch(workspaceID, "workspace.member_changed", map[string]interface{}{
		"workspace_id": workspaceID,
		"action":       action,
		"user_id":      userID,
		"role":         role,
	})
}

// workspaceID returns the active workspace resolved by WorkspaceContext,
// falling back to the default workspace for unscoped routes / unit tests.
func workspaceID(c *gin.Context) uint64 {
	if c != nil {
		if v := c.GetUint64("workspace_id"); v > 0 {
			return v
		}
	}
	return service.DefaultWorkspaceID
}

// apiKeyWorkspace returns the workspace owning the API key authenticated by
// RequireApiKey middleware (default workspace when absent).
func apiKeyWorkspace(c *gin.Context) uint64 {
	if c != nil {
		if v := c.GetUint64("api_key_workspace"); v > 0 {
			return v
		}
	}
	return service.DefaultWorkspaceID
}

func isSuperAdminContext(c *gin.Context) bool {
	if c == nil {
		return false
	}
	if roles, ok := c.Get("roles"); ok {
		if rs, ok := roles.([]string); ok {
			for _, r := range rs {
				if r == "super_admin" {
					return true
				}
			}
		}
	}
	return false
}

func failWorkspace(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrWorkspaceNotFound), errors.Is(err, service.ErrWorkspaceMemberNotFound):
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, err.Error())
	case errors.Is(err, service.ErrWorkspaceForbidden), errors.Is(err, service.ErrWorkspaceNoAccess):
		pkg.Fail(c, http.StatusForbidden, pkg.CodeForbidden, err.Error())
	case errors.Is(err, service.ErrWorkspaceNameRequired),
		errors.Is(err, service.ErrWorkspaceRoleInvalid),
		errors.Is(err, service.ErrWorkspaceMemberExists),
		errors.Is(err, service.ErrWorkspaceUserNotFound),
		errors.Is(err, service.ErrWorkspaceLastOwner),
		errors.Is(err, service.ErrWorkspaceDefaultLocked):
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
	default:
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "工作区操作失败，请稍后重试")
	}
}

func (h *WorkspaceHandler) List(c *gin.Context) {
	list, err := h.svc.List(c.GetUint64("user_id"), isSuperAdminContext(c))
	if err != nil {
		failWorkspace(c, err)
		return
	}
	pkg.Success(c, list)
}

type workspaceRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (h *WorkspaceHandler) Create(c *gin.Context) {
	var req workspaceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请填写工作区名称")
		return
	}
	ws, err := h.svc.Create(c.GetUint64("user_id"), req.Name, req.Description)
	if err != nil {
		failWorkspace(c, err)
		return
	}
	auditLog(c, h.auditSvc, "workspace", "workspace_create", ws.ID, `{"name":`+strconv.Quote(ws.Name)+`}`)
	pkg.Success(c, ws)
}

func (h *WorkspaceHandler) Update(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	var req workspaceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请求格式不正确")
		return
	}
	ws, err := h.svc.Update(c.GetUint64("user_id"), isSuperAdminContext(c), id, req.Name, req.Description)
	if err != nil {
		failWorkspace(c, err)
		return
	}
	auditLog(c, h.auditSvc, "workspace", "workspace_update", id, `{"name":`+strconv.Quote(ws.Name)+`}`)
	pkg.Success(c, ws)
}

func (h *WorkspaceHandler) Delete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	if err := h.svc.Delete(c.GetUint64("user_id"), isSuperAdminContext(c), id); err != nil {
		failWorkspace(c, err)
		return
	}
	auditLog(c, h.auditSvc, "workspace", "workspace_delete", id, "")
	pkg.Success(c, nil)
}

func (h *WorkspaceHandler) ListMembers(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	members, err := h.svc.ListMembers(c.GetUint64("user_id"), isSuperAdminContext(c), id)
	if err != nil {
		failWorkspace(c, err)
		return
	}
	pkg.Success(c, gin.H{"members": members})
}

type workspaceMemberRequest struct {
	Login string `json:"login"`
	Role  string `json:"role"`
}

func (h *WorkspaceHandler) AddMember(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	var req workspaceMemberRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Login) == "" {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请填写要添加的管理员用户名或邮箱")
		return
	}
	member, err := h.svc.AddMember(c.GetUint64("user_id"), isSuperAdminContext(c), id, req.Login, req.Role)
	if err != nil {
		failWorkspace(c, err)
		return
	}
	auditLog(c, h.auditSvc, "workspace", "workspace_member_add", id,
		fmt.Sprintf(`{"user_id":%d,"role":%s}`, member.UserID, strconv.Quote(member.Role)))
	h.emitMemberChanged(id, "added", member.UserID, member.Role)
	pkg.Success(c, member)
}

type workspaceMemberRoleRequest struct {
	Role string `json:"role"`
}

func (h *WorkspaceHandler) UpdateMember(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	uid, err := strconv.ParseUint(c.Param("uid"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid user id")
		return
	}
	var req workspaceMemberRoleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请选择角色")
		return
	}
	if err := h.svc.UpdateMemberRole(c.GetUint64("user_id"), isSuperAdminContext(c), id, uid, req.Role); err != nil {
		failWorkspace(c, err)
		return
	}
	auditLog(c, h.auditSvc, "workspace", "workspace_member_role", id,
		fmt.Sprintf(`{"user_id":%d,"role":%s}`, uid, strconv.Quote(req.Role)))
	h.emitMemberChanged(id, "role_changed", uid, req.Role)
	pkg.Success(c, nil)
}

func (h *WorkspaceHandler) RemoveMember(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	uid, err := strconv.ParseUint(c.Param("uid"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid user id")
		return
	}
	if err := h.svc.RemoveMember(c.GetUint64("user_id"), isSuperAdminContext(c), id, uid); err != nil {
		failWorkspace(c, err)
		return
	}
	auditLog(c, h.auditSvc, "workspace", "workspace_member_remove", id, fmt.Sprintf(`{"user_id":%d}`, uid))
	h.emitMemberChanged(id, "removed", uid, "")
	pkg.Success(c, nil)
}
