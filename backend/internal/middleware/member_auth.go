package middleware

import (
	"net/http"
	"strings"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

// MemberTokenCookie is the HttpOnly cookie name used to carry the member JWT.
// Reading it as a fallback makes the console survive page reloads even when the
// frontend cannot persist the token in the header (XSS-safer transport).
const MemberTokenCookie = "dwz_member_token"

// MemberSessionStore validates the per-login session identified by the token's
// jti. Implemented by repository.MemberRepo. It is optional so tests and
// deployments without a member DB keep working; tokens carrying a jti are
// rejected when no store is wired (fail-closed).
type MemberSessionStore interface {
	TouchSession(sessionID string, memberID uint64) (bool, error)
}

// MemberAuth authenticates a public member via a member JWT (issued by the PHP
// frontend on login). Browsers carry the token only in the HttpOnly cookie
// (dwz_member_token) set by member.php; API clients may still send it via the
// Authorization: Bearer or X-Member-Token header. When getMember is provided the
// member's token_version is verified so logged-out JWTs are rejected. When
// sessions is provided, a jti-bearing token must also map to an active
// (non-revoked) member_sessions row so single-device logout and admin forced
// logout take effect immediately.
func MemberAuth(getMember func(uint64) (*model.Member, error), sessions ...MemberSessionStore) gin.HandlerFunc {
	var store MemberSessionStore
	if len(sessions) > 0 {
		store = sessions[0]
	}
	return func(c *gin.Context) {
		tokenStr := c.GetHeader("X-Member-Token")
		if tokenStr == "" {
			auth := c.GetHeader("Authorization")
			if strings.HasPrefix(auth, "Bearer ") {
				tokenStr = strings.TrimPrefix(auth, "Bearer ")
			}
		}
		if tokenStr == "" {
			if cookie, err := c.Cookie(MemberTokenCookie); err == nil {
				tokenStr = cookie
			}
		}
		if tokenStr == "" {
			pkg.Fail(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "missing member token")
			c.Abort()
			return
		}
		claims, err := pkg.ParseMemberToken(tokenStr)
		if err != nil {
			pkg.Fail(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "invalid member token")
			c.Abort()
			return
		}
		if getMember != nil {
			member, err := getMember(claims.MemberID)
			if err != nil || member.TokenVersion != claims.TokenVersion || member.Status != 1 {
				pkg.Fail(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "invalid member token")
				c.Abort()
				return
			}
		}
		if claims.ID != "" {
			if store == nil {
				pkg.Fail(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "invalid member token")
				c.Abort()
				return
			}
			active, err := store.TouchSession(claims.ID, claims.MemberID)
			if err != nil {
				// Fail closed: a DB outage must not silently resurrect a
				// revoked device session.
				pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "session check unavailable")
				c.Abort()
				return
			}
			if !active {
				pkg.Fail(c, http.StatusUnauthorized, pkg.CodeUnauthorized, "member session revoked")
				c.Abort()
				return
			}
		}
		c.Set("member_id", claims.MemberID)
		c.Set("member_username", claims.Username)
		c.Set("member_session_id", claims.ID)
		c.Next()
	}
}
