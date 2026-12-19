package middleware

import (
	"net/http"

	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

// AdminStepUp guards high-risk administrator mutations when the operator has
// enabled the "security.admin_step_up" policy.
//
// The browser obtains a short-lived token from POST /admin/api/auth/step-up
// (which verifies the operator's TOTP code) and sends it in the
// X-Admin-Step-Up header. The frontend request interceptor catches HTTP 428
// with data.step_up_required, prompts for the code once, and replays the
// request. When the policy is off (the default) every request passes through
// unchanged, so existing deployments and API clients keep working.
func AdminStepUp(enabled func() bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if enabled == nil || !enabled() {
			c.Next()
			return
		}
		userID := c.GetUint64("user_id")
		token := c.GetHeader("X-Admin-Step-Up")
		tokenUser, _, err := pkg.ParseStepUpToken(token)
		if err != nil || userID == 0 || tokenUser != userID {
			pkg.FailWithData(c, http.StatusPreconditionRequired, pkg.CodeStepUpRequired,
				"此操作涉及敏感变更，请先输入动态口令完成二次验证",
				gin.H{"step_up_required": true})
			c.Abort()
			return
		}
		c.Next()
	}
}
