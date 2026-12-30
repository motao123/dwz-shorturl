package middleware

import (
	"net/http"

	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

// DemoReadOnlyRole is the role name assigned to the shared public read-only
// demo account. Accounts holding it may only perform safe (read) requests.
const DemoReadOnlyRole = "demo_readonly"

// DemoReadOnly blocks every non-safe request from an account holding
// DemoReadOnlyRole. Logout stays available so a visitor can end their session.
// It must run after Auth, which puts the role names into the gin context.
//
// The RBAC permission set already prevents direct mutations, but some
// self-service routes (workspace creation, TOTP enrollment, session revocation)
// are intentionally available to any authenticated administrator. The demo
// account must not be able to use those either, so this guard is enforced
// independently of route-level permissions.
func DemoReadOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			c.Next()
			return
		}
		if !hasDemoReadOnlyRole(c) {
			c.Next()
			return
		}
		if c.Request.Method == http.MethodPost && c.Request.URL.Path == "/admin/api/auth/logout" {
			c.Next()
			return
		}
		pkg.Fail(c, http.StatusForbidden, pkg.CodeForbidden, "只读演示账号不允许修改数据")
		c.Abort()
	}
}

func hasDemoReadOnlyRole(c *gin.Context) bool {
	roles, ok := c.Get("roles")
	if !ok {
		return false
	}
	list, ok := roles.([]string)
	if !ok {
		return false
	}
	for _, role := range list {
		if role == DemoReadOnlyRole {
			return true
		}
	}
	return false
}
