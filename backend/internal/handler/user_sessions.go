package handler

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// ListSessions lists one administrator's active login devices.
// Route: GET /admin/api/users/:id/sessions (users.read).
func (h *UserHandler) ListSessions(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	if h.sessions == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "登录设备管理暂不可用")
		return
	}
	if err := h.svc.AssertCanActOn(actorID(c), id); err != nil {
		pkg.Fail(c, guardStatus(err), pkg.CodeForbidden, err.Error())
		return
	}
	if _, err := h.svc.GetByID(id); err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "用户不存在")
		return
	}
	list, err := h.sessions.AdminList(id)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "加载登录设备失败")
		return
	}
	pkg.Success(c, gin.H{"sessions": list})
}

// RevokeSession force-logs out one device of another administrator.
// Route: DELETE /admin/api/users/:id/sessions/:sid (users.update).
func (h *UserHandler) RevokeSession(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	sid, err := strconv.ParseUint(c.Param("sid"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "无效的会话编号")
		return
	}
	if h.sessions == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "登录设备管理暂不可用")
		return
	}
	actor := actorID(c)
	if err := h.svc.AssertCanActOn(actor, id); err != nil {
		pkg.Fail(c, guardStatus(err), pkg.CodeForbidden, err.Error())
		return
	}
	if err := h.sessions.AdminRevoke(id, sid, actor); err != nil {
		if errors.Is(err, service.ErrAdminSessionNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, err.Error())
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "强制下线失败，请稍后重试")
		return
	}
	auditLog(c, h.auditSvc, "user", "admin_user_session_revoke", id, fmt.Sprintf(`{"session_id":%d}`, sid))
	pkg.Success(c, nil)
}

// RevokeAllSessions force-logs out every device of another administrator.
// Route: DELETE /admin/api/users/:id/sessions (users.update).
func (h *UserHandler) RevokeAllSessions(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	if h.sessions == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "登录设备管理暂不可用")
		return
	}
	actor := actorID(c)
	if err := h.svc.AssertCanActOn(actor, id); err != nil {
		pkg.Fail(c, guardStatus(err), pkg.CodeForbidden, err.Error())
		return
	}
	n, err := h.sessions.AdminRevokeAll(id, actor)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "强制下线失败，请稍后重试")
		return
	}
	auditLog(c, h.auditSvc, "user", "admin_user_sessions_revoke", id, fmt.Sprintf(`{"count":%d}`, n))
	pkg.Success(c, gin.H{"revoked": n})
}
