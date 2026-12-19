package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

func stepUpTestEngine(enabled func() bool, pass *bool) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/sensitive", func(c *gin.Context) {
		// Simulate Auth having populated the caller identity.
		c.Set("user_id", uint64(7))
	}, AdminStepUp(enabled), func(c *gin.Context) {
		if pass != nil {
			*pass = true
		}
		c.Status(http.StatusOK)
	})
	return r
}

func TestAdminStepUpPassesThroughWhenPolicyOff(t *testing.T) {
	passed := false
	r := stepUpTestEngine(func() bool { return false }, &passed)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/sensitive", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !passed {
		t.Fatalf("policy off must not block: status=%d passed=%v body=%s", w.Code, passed, w.Body.String())
	}
}

func TestAdminStepUpRequiresMatchingFreshToken(t *testing.T) {
	setupTestConfig(t)
	r := stepUpTestEngine(func() bool { return true }, nil)

	do := func(token string) (int, string) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/sensitive", nil)
		if token != "" {
			req.Header.Set("X-Admin-Step-Up", token)
		}
		r.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}

	if code, body := do(""); code != http.StatusPreconditionRequired || !strings.Contains(body, `"step_up_required":true`) || !strings.Contains(body, `"code":42800`) {
		t.Fatalf("missing step-up token: %d %s", code, body)
	}
	if code, body := do("not-a-jwt"); code != http.StatusPreconditionRequired {
		t.Fatalf("garbage token: %d %s", code, body)
	}

	// A valid access token is not a step-up proof.
	access, _, err := pkg.GenerateTokens(7, "admin", []string{"super_admin"})
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := do(access); code != http.StatusPreconditionRequired {
		t.Fatalf("access token accepted as step-up: %d", code)
	}

	// A step-up token minted for another user must not authorize user 7.
	other, _, err := pkg.GenerateStepUpToken(99, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := do(other); code != http.StatusPreconditionRequired {
		t.Fatalf("step-up token bound to another user accepted: %d", code)
	}

	// The right token for user 7 passes.
	good, _, err := pkg.GenerateStepUpToken(7, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := do(good); code != http.StatusOK {
		t.Fatalf("valid step-up token rejected: %d %s", code, body)
	}
}
