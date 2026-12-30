package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/config"
	"dwz-admin/internal/handler"
	"dwz-admin/internal/repository"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// newWiredEngine exercises the real Setup() route table with zero-value
// handlers. Every protected route must reject an anonymous request in the
// middleware chain before the (nil-dependency) handler body is reached.
func newWiredEngine(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	handlers := &Handlers{
		Auth:                &handler.AuthHandler{},
		ShortUrl:            &handler.ShortUrlHandler{},
		User:                &handler.UserHandler{},
		Role:                &handler.RoleHandler{},
		Stats:               &handler.StatsHandler{},
		Config:              &handler.ConfigHandler{},
		Audit:               &handler.AuditHandler{},
		ApiKey:              &handler.ApiKeyHandler{},
		Redirect:            &handler.RedirectHandler{},
		Domain:              &handler.DomainHandler{},
		Member:              &handler.MemberHandler{},
		Violation:           &handler.ViolationHandler{},
		Monitor:             &handler.MonitorHandler{},
		Webhook:             &handler.WebhookHandler{},
		MemberApi:           &handler.MemberApiHandler{},
		MemberSecurity:      &handler.MemberSecurityHandler{},
		Metrics:             &handler.MetricsHandler{},
		Todo:                &handler.TodoHandler{},
		Search:              &handler.SearchHandler{},
		Notification:        &handler.NotificationHandler{},
		Workspace:           &handler.WorkspaceHandler{},
		NotificationChannel: &handler.NotificationChannelHandler{},
	}
	Setup(engine, handlers,
		func(uint64) ([]string, error) { return nil, nil },
		zap.NewNop(),
		&config.Config{},
		repository.NewApiKeyRepo(nil),
		nil,
		repository.NewMemberRepo(nil),
		nil,
		nil,
	)
	return engine
}

func TestSetupRegistersSecuritySensitiveRoutes(t *testing.T) {
	engine := newWiredEngine(t)
	routes := map[string]bool{}
	for _, r := range engine.Routes() {
		routes[r.Method+" "+r.Path] = true
	}
	if len(routes) < 60 {
		t.Fatalf("registered %d routes, want >= 60 (Setup wiring may be truncated)", len(routes))
	}
	want := []string{
		"GET /health",
		"GET /r/*code",
		"POST /r/*code",
		"POST /public/api/short-urls",
		"GET /public/api/short-urls",
		"GET /public/api/short-urls/:uid",
		"POST /public/api/short-urls/:uid/renew",
		"DELETE /public/api/short-urls/:uid",
		"GET /member/api/overview",
		"POST /member/api/links/claim",
		"POST /member/api/links/batch-action",
		"POST /member/api/links/import/preview",
		"GET /member/api/conversions",
		"GET /member/api/conversions/summary",
		"GET /member/api/links/:id/rules",
		"PUT /member/api/links/:id/rules",
		"POST /member/api/og-images",
		"POST /admin/api/auth/login",
		"POST /admin/api/auth/refresh",
		"POST /admin/api/auth/logout",
		"POST /admin/api/auth/step-up",
		"GET /admin/api/auth/sessions",
		"POST /admin/api/auth/sessions/revoke-others",
		"DELETE /admin/api/auth/sessions/:id",
		"GET /admin/api/auth/totp",
		"POST /admin/api/auth/totp/provision",
		"POST /admin/api/auth/totp/enable",
		"DELETE /admin/api/auth/totp",
		"GET /admin/api/users/:id/sessions",
		"DELETE /admin/api/users/:id/sessions",
		"DELETE /admin/api/users/:id/sessions/:sid",
		"GET /admin/api/todo",
		"GET /admin/api/configs/history",
		"POST /admin/api/configs/history/:id/rollback",
		"GET /admin/api/notification-channels",
		"POST /admin/api/notification-channels",
		"PUT /admin/api/notification-channels/:id",
		"DELETE /admin/api/notification-channels/:id",
		"POST /admin/api/notification-channels/:id/test",
		"GET /admin/api/notification-channels/gateway-token",
		"GET /admin/api/notification-channels/gateway-config",
		"GET /admin/api/tags",
		"POST /admin/api/tags",
		"PUT /admin/api/tags/:id",
		"DELETE /admin/api/tags/:id",
		"POST /admin/api/short-urls/batch-tags",
		"GET /member/api/tags",
		"POST /member/api/tags",
		"POST /member/api/links/batch-tags",
		"POST /admin/api/api-keys/:id/rotate",
		"PUT /admin/api/api-keys/:id/ips",
		"POST /admin/api/webhooks/:id/rotate-secret",
		"POST /admin/api/violations/batch-review",
		"GET /admin/api/search",
		"GET /admin/api/stats/utm",
		"GET /admin/api/notifications",
		"GET /admin/api/monitor/link-health",
		"GET /admin/api/monitor/webhooks",
		"GET /admin/api/webhooks/jobs",
		"POST /admin/api/webhooks/jobs/:id/retry",
		"GET /admin/api/workspaces",
		"POST /admin/api/workspaces",
		"PUT /admin/api/workspaces/:id",
		"DELETE /admin/api/workspaces/:id",
		"GET /admin/api/workspaces/:id/members",
		"POST /admin/api/workspaces/:id/members",
		"PUT /admin/api/workspaces/:id/members/:uid",
		"DELETE /admin/api/workspaces/:id/members/:uid",
		"POST /public/api/v1/short-urls",
		"POST /public/api/v1/short-urls/batch",
		"GET /public/api/v1/short-urls",
		"GET /public/api/v1/short-urls/:uid",
		"POST /public/api/v1/short-urls/:uid/renew",
		"DELETE /public/api/v1/short-urls/:uid",
	}
	for _, route := range want {
		if !routes[route] {
			t.Errorf("route %q is not registered", route)
		}
	}
}

func TestSetupMiddlewareRejectsAnonymousAccess(t *testing.T) {
	engine := newWiredEngine(t)
	cases := []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodGet, "/health", "", http.StatusOK},
		{http.MethodGet, "/admin/api/auth/me", "", http.StatusUnauthorized},
		{http.MethodGet, "/admin/api/short-urls", "", http.StatusUnauthorized},
		{http.MethodGet, "/admin/api/configs", "", http.StatusUnauthorized},
		{http.MethodPut, "/admin/api/configs", `{}`, http.StatusUnauthorized},
		{http.MethodGet, "/admin/api/monitor", "", http.StatusUnauthorized},
		{http.MethodGet, "/admin/api/stats/utm", "", http.StatusUnauthorized},
		{http.MethodGet, "/admin/api/notification-channels", "", http.StatusUnauthorized},
		{http.MethodPost, "/admin/api/notification-channels", `{}`, http.StatusUnauthorized},
		{http.MethodPut, "/admin/api/notification-channels/1", `{}`, http.StatusUnauthorized},
		{http.MethodDelete, "/admin/api/notification-channels/1", "", http.StatusUnauthorized},
		{http.MethodPost, "/admin/api/notification-channels/1/test", "", http.StatusUnauthorized},
		{http.MethodGet, "/admin/api/notification-channels/gateway-token", "", http.StatusUnauthorized},
		{http.MethodGet, "/admin/api/tags", "", http.StatusUnauthorized},
		{http.MethodPost, "/admin/api/tags", `{"name":"x"}`, http.StatusUnauthorized},
		{http.MethodPut, "/admin/api/tags/1", `{"name":"y"}`, http.StatusUnauthorized},
		{http.MethodDelete, "/admin/api/tags/1", "", http.StatusUnauthorized},
		{http.MethodPost, "/admin/api/short-urls/batch-tags", `{"ids":[1],"add_tag_ids":[1]}`, http.StatusUnauthorized},
		// The gateway config endpoint is outside admin auth but must reject a
		// request without its derived bearer token.
		{http.MethodGet, "/admin/api/notification-channels/gateway-config", "", http.StatusUnauthorized},
		{http.MethodGet, "/admin/api/todo", "", http.StatusUnauthorized},
		{http.MethodGet, "/member/api/me", "", http.StatusUnauthorized},
		{http.MethodGet, "/member/api/links", "", http.StatusUnauthorized},
		{http.MethodGet, "/member/api/tags", "", http.StatusUnauthorized},
		{http.MethodPost, "/member/api/tags", `{"name":"x"}`, http.StatusUnauthorized},
		{http.MethodPost, "/member/api/links/batch-tags", `{"ids":[1],"add_tag_ids":[1]}`, http.StatusUnauthorized},
		{http.MethodPost, "/member/api/links/claim", `{"links":[]}`, http.StatusUnauthorized},
		{http.MethodGet, "/public/api/short-urls", "", http.StatusUnauthorized},
		{http.MethodPost, "/public/api/short-urls", `{}`, http.StatusUnauthorized},
		{http.MethodGet, "/public/api/v1/short-urls", "", http.StatusUnauthorized},
		{http.MethodPost, "/public/api/v1/short-urls", `{}`, http.StatusUnauthorized},
		{http.MethodGet, "/admin/api/search", "", http.StatusUnauthorized},
		{http.MethodGet, "/admin/api/notifications", "", http.StatusUnauthorized},
		{http.MethodGet, "/admin/api/monitor/link-health", "", http.StatusUnauthorized},
		{http.MethodPost, "/admin/api/auth/login", `{bad-json`, http.StatusBadRequest},
		{http.MethodGet, "/does-not-exist", "", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			engine.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d; body=%s", w.Code, tc.want, w.Body.String())
			}
		})
	}
}
