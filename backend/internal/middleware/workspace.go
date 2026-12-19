package middleware

import (
	"net/http"
	"strconv"
	"strings"

	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

// WorkspaceResolver resolves the active workspace for an authenticated admin.
// allowed=false means the caller may not access the requested workspace (or is
// not a member of any workspace); err is reserved for store failures.
type WorkspaceResolver func(userID uint64, superAdmin bool, requestedID uint64) (workspaceID uint64, role string, allowed bool, err error)

// WorkspaceContext resolves the tenant boundary for every scoped admin route.
// The active workspace comes from the X-Workspace-Id header (set by the admin
// console from the user's workspace switcher); omitting it selects the
// caller's default workspace (default workspace 1 for super_admin). Handlers
// read it via c.GetUint64("workspace_id").
func WorkspaceContext(resolver WorkspaceResolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		requested := uint64(0)
		if raw := strings.TrimSpace(c.GetHeader("X-Workspace-Id")); raw != "" {
			v, err := strconv.ParseUint(raw, 10, 64)
			if err != nil || v == 0 {
				pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "工作区参数无效")
				c.Abort()
				return
			}
			requested = v
		}

		// Unit tests / deployments without a workspace resolver keep the legacy
		// single-tenant behaviour: everything belongs to the default workspace.
		if resolver == nil {
			c.Set("workspace_id", uint64(1))
			c.Set("workspace_role", "owner")
			c.Next()
			return
		}

		userID := c.GetUint64("user_id")
		super := false
		if roles, ok := c.Get("roles"); ok {
			if rs, ok := roles.([]string); ok {
				for _, r := range rs {
					if r == "super_admin" {
						super = true
						break
					}
				}
			}
		}

		wsID, role, allowed, err := resolver(userID, super, requested)
		if err != nil {
			pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "工作区信息加载失败，请稍后重试")
			c.Abort()
			return
		}
		if !allowed || wsID == 0 {
			pkg.Fail(c, http.StatusForbidden, pkg.CodeForbidden, "无权访问该工作区，或工作区已停用")
			c.Abort()
			return
		}
		c.Set("workspace_id", wsID)
		c.Set("workspace_role", role)
		c.Next()
	}
}
