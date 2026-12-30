package router

import (
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/handler"
	"dwz-admin/internal/middleware"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type Handlers struct {
	Auth           *handler.AuthHandler
	ShortUrl       *handler.ShortUrlHandler
	User           *handler.UserHandler
	Role           *handler.RoleHandler
	Stats          *handler.StatsHandler
	Config         *handler.ConfigHandler
	Audit          *handler.AuditHandler
	ApiKey         *handler.ApiKeyHandler
	Redirect       *handler.RedirectHandler
	Domain         *handler.DomainHandler
	Member         *handler.MemberHandler
	Violation      *handler.ViolationHandler
	Monitor        *handler.MonitorHandler
	Webhook        *handler.WebhookHandler
	MemberApi      *handler.MemberApiHandler
	MemberSecurity *handler.MemberSecurityHandler
	Metrics        *handler.MetricsHandler
	Todo           *handler.TodoHandler
	Search         *handler.SearchHandler
	Notification   *handler.NotificationHandler
	Workspace      *handler.WorkspaceHandler
	LinkRule       *handler.LinkRuleHandler
	OIDC           *handler.OIDCHandler
	OGImage        *handler.OGImageHandler
	UTMPreset      *handler.UTMPresetHandler
	Demo           *handler.DemoHandler
	GeoIP          *handler.GeoIPHandler
	ReportSchedule *handler.ReportScheduleHandler
	// v1.21
	SAML       *handler.SAMLHandler
	SCIM       *handler.SCIMHandler
	Bio        *handler.BioHandler
	Conversion *handler.ConversionHandler
	// v1.32
	LinkCollab *handler.LinkCollabHandler
	MCP        *handler.MCPHandler
	// v1.38
	NotificationChannel *handler.NotificationChannelHandler
	// Legacy fronts the retired PHP public entry points on their historical
	// URLs (/api.php, /batch.php, /member.php, /report.php, /do.php, /index.php,
	// /sitemap.php, /rum.php, /stats.php) now served by Go.
	Legacy *handler.LegacyFrontHandler
}

func Setup(engine *gin.Engine, h *Handlers, permFunc func(uint64) ([]string, error), logger *zap.Logger, cfg *config.Config, apiKeyRepo repository.ApiKeyRepo, rateLimiter *pkg.RateLimiter, memberRepo repository.MemberRepo, runtimeCfg *service.RuntimeConfig, workspaceResolver middleware.WorkspaceResolver) {
	// 高风险操作二次验证（security.admin_step_up）：策略关闭时直接放行，
	// 开启后敏感路由要求携带动态口令换取的短期凭据（X-Admin-Step-Up）。
	stepUp := middleware.AdminStepUp(func() bool { return runtimeCfg != nil && runtimeCfg.AdminStepUp() })
	// Global middleware
	engine.Use(middleware.RequestID())
	engine.Use(middleware.CORS(cfg))
	engine.Use(middleware.Logger(logger))
	engine.Use(middleware.Recovery(logger))
	// Cap the request body at the innermost layer: nginx already limits it, but
	// direct installs (宝塔/裸机) have nothing in front of the Go process.
	engine.Use(middleware.BodyLimit(middleware.DefaultBodyLimit))

	// Public redirect route. POST is needed for password-protected links: the
	// unlock interstitial posts the password back to the same short URL.
	// v1.28: multi-segment codes (/r/promo/2026) and extra path forwarding
	// (/r/abc123/docs/guide) need a catch-all; the handler strips the leading
	// slash and validates the code format itself.
	engine.GET("/r/*code", h.Redirect.Redirect)
	engine.POST("/r/*code", h.Redirect.Redirect)

	// Single-stack public front (v1.29): the PHP files are gone; these routes
	// keep the historical URLs working on the Go backend.
	if h.Legacy != nil {
		engine.Any("/api.php", h.Legacy.API)
		engine.Any("/batch.php", h.Legacy.Batch)
		engine.Any("/member.php", h.Legacy.Member)
		engine.Any("/report.php", h.Legacy.Report)
		engine.Any("/do.php", h.Legacy.Do)
		engine.Any("/index.php", h.Legacy.Home)
		engine.Any("/sitemap.php", h.Legacy.Sitemap)
		engine.Any("/sitemap.xml", h.Legacy.Sitemap)
		engine.Any("/rum.php", h.Legacy.RUM)
		engine.Any("/stats.php", h.Legacy.Stats)
		engine.GET("/", h.Legacy.Home)
		engine.HEAD("/", h.Legacy.Home)
	}

	// SAML 2.0 SSO (v1.21): registered directly on the engine (before the
	// /admin/api group's same-origin middleware) because the ACS endpoint is a
	// cross-site POST form submitted by the IdP.
	engine.GET("/admin/api/auth/saml/status", h.SAML.Status)
	engine.GET("/admin/api/auth/saml/metadata", h.SAML.Metadata)
	engine.GET("/admin/api/auth/saml/login", middleware.RateLimitByIP(rateLimiter, "admin-saml", 30, time.Minute), h.SAML.Login)
	engine.POST("/admin/api/auth/saml/acs", middleware.RateLimitByIP(rateLimiter, "admin-saml", 30, time.Minute), h.SAML.ACS)

	// SCIM 2.0 provisioning (v1.21): static bearer token; disabled unless
	// security.scim_enabled=true with a token of at least 16 characters.
	scim := engine.Group("/scim/v2")
	scim.Use(h.SCIM.RequireToken())
	{
		scim.GET("/ServiceProviderConfig", h.SCIM.ServiceProviderConfig)
		scim.GET("/Schemas", h.SCIM.Schemas)
		scim.GET("/ResourceTypes", h.SCIM.ResourceTypes)
		scim.GET("/Users", h.SCIM.ListUsers)
		scim.POST("/Users", h.SCIM.CreateUser)
		scim.GET("/Users/:id", h.SCIM.GetUser)
		scim.PUT("/Users/:id", h.SCIM.ReplaceUser)
		scim.PATCH("/Users/:id", h.SCIM.PatchUser)
		scim.DELETE("/Users/:id", h.SCIM.DeleteUser)
		scim.GET("/Groups", h.SCIM.ListGroups)
		scim.POST("/Groups", h.SCIM.CreateGroup)
		scim.GET("/Groups/:id", h.SCIM.GetGroup)
		scim.PUT("/Groups/:id", h.SCIM.ReplaceGroup)
		scim.PATCH("/Groups/:id", h.SCIM.PatchGroup)
		scim.DELETE("/Groups/:id", h.SCIM.DeleteGroup)
	}

	// Link-in-bio public pages + conversion tracking snippet/collector (v1.21).
	engine.GET("/bio/:slug", h.Bio.View)
	engine.GET("/bio/:slug/go/:id", h.Bio.Go)
	// v1.32 Bio 2.0: vCard download + script-free lead-capture form POST
	// (rate-limited per IP; the honeypot field drops bots silently).
	engine.GET("/bio/:slug/vcard", h.Bio.VCard)
	engine.POST("/bio/:slug/lead", middleware.RateLimitByIP(rateLimiter, "bio-lead", 20, time.Minute), h.Bio.LeadSubmit)
	engine.GET("/conv.js", h.Conversion.Script)
	engine.OPTIONS("/public/api/v1/conversions", h.Conversion.TrackPreflight)
	engine.POST("/public/api/v1/conversions",
		middleware.RateLimitByIP(rateLimiter, "conversion-track", 120, time.Minute),
		h.Conversion.Track)

	// Public API (API-key authenticated)
	//
	// #42: every route declares the scope its key must hold. RequireApiKey
	// authenticates and loads the key's permissions; ScopeApiKey enforces them.
	// Until this was wired, the api_keys.permissions column was written by the
	// create endpoint, shown in the admin UI, and never consulted — so a key
	// created with no permissions could call every endpoint here.
	// P1-7: versioned public API. /public/api/v1/* is the canonical contract;
	// the unversioned /public/api/* routes remain as deprecated aliases that
	// send the same responses plus Deprecation/Link headers. The two blocks are
	// intentionally registered literally (not via a loop helper) so the
	// OpenAPI generator's AST walk captures both path sets.
	public := engine.Group("/public/api", middleware.APIVersion("v1", true, "/public/api/v1/"))
	{
		public.POST("/short-urls",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeShortURLsCreate),
			h.ShortUrl.CreatePublic)
		public.POST("/short-urls/batch",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeShortURLsBatch),
			h.ShortUrl.BatchCreatePublic)
		public.GET("/short-urls",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeShortURLsRead),
			h.ShortUrl.ListPublic)
		public.GET("/short-urls/:uid",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeShortURLsRead),
			h.ShortUrl.GetPublic)
		public.POST("/short-urls/:uid/renew",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeShortURLsUpdate),
			h.ShortUrl.RenewPublic)
		public.DELETE("/short-urls/:uid",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeShortURLsDelete),
			h.ShortUrl.DeletePublic)
		// Read-only analytics scoped to the API key's workspace (analytics.read).
		public.GET("/analytics/overview",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicOverview)
		public.GET("/analytics/trend",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicTrend)
		public.GET("/analytics/top",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicTopN)
		public.GET("/analytics/countries",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicCountries)
		public.GET("/analytics/provinces",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicProvinces)
		public.GET("/analytics/cities",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicCities)
		public.GET("/analytics/referrer-types",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicReferrerTypes)
		public.GET("/analytics/links/:id",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicLinkStats)
		public.GET("/analytics/clicks",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicClicks)
	}

	publicV1 := engine.Group("/public/api/v1", middleware.APIVersion("v1", false, ""))
	{
		publicV1.POST("/short-urls",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeShortURLsCreate),
			h.ShortUrl.CreatePublic)
		publicV1.POST("/short-urls/batch",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeShortURLsBatch),
			h.ShortUrl.BatchCreatePublic)
		publicV1.GET("/short-urls",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeShortURLsRead),
			h.ShortUrl.ListPublic)
		publicV1.GET("/short-urls/:uid",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeShortURLsRead),
			h.ShortUrl.GetPublic)
		publicV1.POST("/short-urls/:uid/renew",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeShortURLsUpdate),
			h.ShortUrl.RenewPublic)
		publicV1.DELETE("/short-urls/:uid",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeShortURLsDelete),
			h.ShortUrl.DeletePublic)
		// Read-only analytics scoped to the API key's workspace (analytics.read).
		publicV1.GET("/analytics/overview",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicOverview)
		publicV1.GET("/analytics/trend",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicTrend)
		publicV1.GET("/analytics/top",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicTopN)
		publicV1.GET("/analytics/countries",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicCountries)
		publicV1.GET("/analytics/provinces",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicProvinces)
		publicV1.GET("/analytics/cities",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicCities)
		publicV1.GET("/analytics/referrer-types",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicReferrerTypes)
		publicV1.GET("/analytics/links/:id",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicLinkStats)
		publicV1.GET("/analytics/clicks",
			middleware.RequireApiKey(apiKeyRepo, rateLimiter),
			middleware.ScopeApiKey(middleware.ScopeAnalyticsRead),
			h.Stats.PublicClicks)
	}

	// Reporter-facing report status lookup (P2-2). Unauthenticated by design: the
	// query ticket IS the credential, and the response carries no reporter
	// metadata (no IP, no contact, no internal memo). IP-rate-limited because the
	// only abuse shape here is guessing tickets.
	// Public read-only Open Graph preview images (v1.20): tokens are unguessable
	// and responses are immutable, so the URL can be given to social crawlers.
	engine.GET("/public/og-images/:token", h.OGImage.Serve)

	engine.GET("/public/api/report-status",
		middleware.RateLimitByIP(rateLimiter, "report-status", 30, 10*time.Minute),
		h.Violation.PublicReportStatus)

	// 公开只读统计分享（v1.31）：分享 token 即凭证；JSON 与品牌化只读页均无需登录。
	engine.GET("/public/api/v1/stats/share/:token",
		middleware.RateLimitByIP(rateLimiter, "share-stats", 60, time.Minute),
		h.Stats.SharedStats)
	engine.GET("/share/:token",
		middleware.RateLimitByIP(rateLimiter, "share-stats-page", 120, time.Minute),
		h.Stats.SharedStatsPage)

	// MCP 端点（v1.32）：AI 助手通过 JSON-RPC 2.0 over HTTP 读写短链与统计。
	// 复用 API Key 鉴权（X-API-Key / Bearer）与按 Key 限流，工具级 scope 在
	// handler 内按 api_key_permissions 校验，数据限定在 Key 所属工作区。
	engine.POST("/mcp", middleware.RequireApiKey(apiKeyRepo, rateLimiter), h.MCP.Handle)

	// Member API (public registered users, authenticated by member JWT)
	member := engine.Group("/member/api")

	// #36: every write here can be authenticated by the member cookie alone, so a
	// cross-site request that the browser is willing to send also carries the
	// credential. Registered before the group's other middleware so the four
	// public auth POSTs below are covered too.
	member.Use(middleware.RequireSameSiteOrigin(func() string { return config.Get().Public.BaseURL }))

	// #8/#37: the member API is the only externally reachable group that had no
	// limiter at all. The quota comes from the config catalog so an operator can
	// tune it without a redeploy; the identity is the member token once
	// authenticated, falling back to the client IP on the public auth routes.
	memberRate := middleware.NewMemberRateLimiter(rateLimiter, func() (int, time.Duration) {
		if runtimeCfg == nil {
			return 120, time.Minute
		}
		return runtimeCfg.MemberRateLimit()
	})

	// Public member auth routes (no JWT required): password reset flow.
	// Rate-limited by IP: these are the enumeration / mail-bomb surface.
	member.POST("/auth/forgot-password", middleware.RateLimitMember(memberRate), h.MemberApi.RequestPasswordReset)
	member.POST("/auth/reset-password", middleware.RateLimitMember(memberRate), h.MemberApi.ResetPassword)
	member.POST("/auth/send-verification", middleware.RateLimitMember(memberRate), h.MemberApi.SendVerification)
	member.POST("/auth/verify-email", middleware.RateLimitMember(memberRate), h.MemberApi.VerifyEmail)

	member.Use(middleware.MemberAuth(memberRepo.FindByID, memberRepo))
	member.Use(middleware.RateLimitMember(memberRate))
	{
		member.GET("/me", h.MemberApi.Me)
		member.GET("/summary", h.MemberApi.Summary)
		member.GET("/overview", h.MemberApi.Overview)
		member.GET("/links", h.MemberApi.ListLinks)
		member.GET("/links/export", h.MemberApi.ExportLinks)
		// Batch QR export (ZIP of PNGs) for the member's own links.
		member.POST("/links/qrcodes", h.MemberApi.ExportLinkQRCodes)
		member.POST("/links", h.MemberApi.CreateLink)
		member.POST("/links/batch", h.MemberApi.BatchCreateLinks)
		member.POST("/links/fetch-title", h.MemberApi.FetchTitle)
		member.POST("/links/import", h.MemberApi.ImportLinks)
		// v1.25 会员导入预览（与正式导入同解析/同上限、不落库）与本人短链转化数据
		member.POST("/links/import/preview", h.MemberApi.PreviewImportLinks)
		member.POST("/links/batch-action", h.MemberApi.BatchLinks)
		// v1.40 链接多标签：会员可查看/新建工作区标签并批量打标（仅本人短链）
		member.GET("/tags", h.MemberApi.ListTags)
		member.POST("/tags", h.MemberApi.CreateTag)
		member.POST("/links/batch-tags", h.MemberApi.BatchTagLinks)
		member.POST("/links/claim", h.MemberApi.ClaimLinks)
		member.POST("/links/renew-expiring", h.MemberApi.RenewExpiring)
		member.PUT("/links/:id", h.MemberApi.UpdateLink)
		member.DELETE("/links/:id", h.MemberApi.DeleteLink)
		member.PUT("/links/:id/expiry", h.MemberApi.UpdateLinkExpiry)
		// Route params under /links share the :id wildcard name: gin's tree
		// rejects mixing :uid and :id at the same prefix (v1.24).
		member.GET("/links/:id/stats", h.MemberApi.GetLinkStats)
		// v1.24 会员增长能力对齐：本人短链的条件跳转规则与预览图片本地上传
		member.GET("/links/:id/rules", h.LinkRule.MemberList)
		member.PUT("/links/:id/rules", h.LinkRule.MemberReplace)
		member.POST("/og-images", h.OGImage.MemberUpload)
		member.GET("/conversions", h.Conversion.MemberList)
		member.GET("/conversions/summary", h.Conversion.MemberSummary)
		// v1.26 会员中心体验对齐：统计 CSV 导出、会员级 UTM 预设、会员个人主页（均仅本人数据）
		member.GET("/stats/export", h.MemberApi.ExportStats)
		member.GET("/utm-presets", h.UTMPreset.MemberList)
		member.POST("/utm-presets", h.UTMPreset.MemberCreate)
		member.PUT("/utm-presets/:id", h.UTMPreset.MemberUpdate)
		member.DELETE("/utm-presets/:id", h.UTMPreset.MemberDelete)
		member.GET("/bio-pages", h.Bio.MemberList)
		member.GET("/bio-pages/:id", h.Bio.MemberGet)
		member.POST("/bio-pages", h.Bio.MemberCreate)
		member.PUT("/bio-pages/:id", h.Bio.MemberUpdate)
		member.DELETE("/bio-pages/:id", h.Bio.MemberDelete)
		// v1.32 会员个人主页留资线索（仅本人主页）
		member.GET("/bio-pages/:id/leads", h.Bio.MemberLeads)
		member.GET("/bio-pages/:id/leads/export", h.Bio.MemberLeadExport)
		member.DELETE("/bio-pages/:id/leads/:leadId", h.Bio.MemberLeadDelete)

		// Member 2FA (TOTP) and login device/session management.
		member.GET("/security/totp", h.MemberSecurity.TotpStatus)
		member.POST("/security/totp/provision", h.MemberSecurity.ProvisionTotp)
		member.POST("/security/totp/enable", h.MemberSecurity.EnableTotp)
		member.POST("/security/totp/disable", h.MemberSecurity.DisableTotp)
		member.POST("/security/totp/recovery-codes", h.MemberSecurity.RegenerateRecoveryCodes)
		member.GET("/security/sessions", h.MemberSecurity.ListSessions)
		member.POST("/security/sessions/revoke-others", h.MemberSecurity.RevokeOtherSessions)
		member.DELETE("/security/sessions/:id", h.MemberSecurity.RevokeSession)
	}

	// Admin API group. The console authenticates with HttpOnly cookies, so a
	// cross-site form/fetch could otherwise ride the victim's cookie. Origin
	// (or Referer) checking closes that path; Bearer clients without an Origin
	// header are unaffected.
	admin := engine.Group("/admin/api")
	admin.Use(middleware.RequireSameSiteOrigin(func() string { return config.Get().Public.BaseURL }))
	{
		// Public auth routes (rate-limited to slow brute-force)
		admin.POST("/auth/login", middleware.RateLimitByIP(rateLimiter, "admin-login", 10, time.Minute), h.Auth.Login)
		// OIDC / SSO admin login (v1.17): status for the login page button, then
		// the Authorization Code + PKCE redirect flow. GET requests bypass the
		// same-origin guard, which is what lets an IdP-initiated callback work.
		admin.GET("/auth/oidc/status", h.OIDC.Status)
		admin.GET("/auth/oidc/login", middleware.RateLimitByIP(rateLimiter, "admin-oidc", 30, time.Minute), h.OIDC.Login)
		admin.GET("/auth/oidc/callback", middleware.RateLimitByIP(rateLimiter, "admin-oidc", 30, time.Minute), h.OIDC.Callback)
		// Refresh is public: the refresh token in the body is the credential, and
		// the frontend calls it without a (possibly expired) Bearer header. The
		// handler itself verifies the token type and signature.
		admin.POST("/auth/refresh", middleware.RateLimitByIP(rateLimiter, "admin-refresh", 30, time.Minute), h.Auth.Refresh)

		// Public domain routes (no auth required) - registered before /:id to avoid route conflict
		admin.GET("/domains/active", h.Domain.Active)
		// Local Alertmanager notification gateway pulls enabled channel configs
		// with a bearer token derived from jwt.member_secret (no admin session).
		admin.GET("/notification-channels/gateway-config",
			middleware.RateLimitByIP(rateLimiter, "notify-gateway-config", 120, time.Minute),
			h.NotificationChannel.GatewayConfig)

		// Authenticated routes
		auth := admin.Group("")
		auth.Use(middleware.Auth())
		auth.Use(middleware.LoadPermissions(permFunc))
		// 公开只读演示账号：除退出登录外拒绝一切非安全方法，防止利用
		// 工作区创建、TOTP/会话自助接口等无权限点路由写入数据。
		auth.Use(middleware.DemoReadOnly())
		{
			// Auth
			auth.POST("/auth/logout", h.Auth.Logout)
			auth.GET("/auth/me", h.Auth.GetMe)
			// 高风险操作二次验证：用当前动态口令换取 10 分钟有效的凭据。
			auth.POST("/auth/step-up", h.Auth.StepUp)
			// 登录设备管理（当前账号）
			auth.GET("/auth/sessions", h.Auth.ListSessions)
			auth.POST("/auth/sessions/revoke-others", h.Auth.RevokeOtherSessions)
			auth.DELETE("/auth/sessions/:id", h.Auth.RevokeSession)
			// 自助两步验证（当前账号）
			auth.GET("/auth/totp", h.Auth.TotpStatus)
			auth.POST("/auth/totp/provision", h.Auth.ProvisionTotp)
			auth.POST("/auth/totp/enable", h.Auth.EnableTotp)
			auth.DELETE("/auth/totp", h.Auth.DisableTotp)

			// 团队 / 多租户工作区管理（不经过工作区上下文中间件：尚无工作区的用户也要能创建）
			workspaces := auth.Group("/workspaces")
			{
				workspaces.GET("", h.Workspace.List)
				workspaces.POST("", h.Workspace.Create)
				workspaces.PUT("/:id", h.Workspace.Update)
				workspaces.DELETE("/:id", stepUp, h.Workspace.Delete)
				workspaces.GET("/:id/members", h.Workspace.ListMembers)
				workspaces.POST("/:id/members", stepUp, h.Workspace.AddMember)
				workspaces.PUT("/:id/members/:uid", stepUp, h.Workspace.UpdateMember)
				workspaces.DELETE("/:id/members/:uid", stepUp, h.Workspace.RemoveMember)
			}

			// 以下业务路由统一经过工作区上下文（X-Workspace-Id，缺省为默认工作区）
			scoped := auth.Group("")
			scoped.Use(middleware.WorkspaceContext(workspaceResolver))

			// Short URLs
			// v1.40 链接多标签：工作区级标签池（读取需 short_urls.read，维护需
			// short_urls.update；成员端只读/新建，改名删除仅管理台）。
			tags := scoped.Group("/tags")
			{
				tags.GET("", middleware.RequirePermission("short_urls", "read"), h.ShortUrl.ListTags)
				tags.POST("", middleware.RequirePermission("short_urls", "update"), h.ShortUrl.CreateTag)
				tags.PUT("/:id", middleware.RequirePermission("short_urls", "update"), h.ShortUrl.UpdateTag)
				tags.DELETE("/:id", middleware.RequirePermission("short_urls", "update"), h.ShortUrl.DeleteTag)
			}

			shortUrls := scoped.Group("/short-urls")
			{
				shortUrls.GET("", middleware.RequirePermission("short_urls", "read"), h.ShortUrl.List)
				shortUrls.GET("/export", middleware.RequirePermission("short_urls", "export"), h.ShortUrl.Export)
				// Batch QR export: ZIP of PNG QR codes for the selected links.
				shortUrls.POST("/qrcodes", middleware.RequirePermission("short_urls", "read"), h.ShortUrl.ExportQRCodes)
				shortUrls.GET("/:id", middleware.RequirePermission("short_urls", "read"), h.ShortUrl.GetByID)
				shortUrls.GET("/:id/check", middleware.RequirePermission("short_urls", "read"), h.ShortUrl.CheckLink)
				shortUrls.POST("", middleware.RequirePermission("short_urls", "create"), h.ShortUrl.Create)
				shortUrls.POST("/batch-create", middleware.RequirePermission("short_urls", "create"), h.ShortUrl.BatchCreate)
				shortUrls.POST("/import", middleware.RequirePermission("short_urls", "create"), h.ShortUrl.Import)
				// Dry-run validation for the admin import wizard (v1.23): same input
				// as /import, returns per-row status without writing anything.
				shortUrls.POST("/import/preview", middleware.RequirePermission("short_urls", "create"), h.ShortUrl.ImportPreview)
				// 远端 API 导入（v1.20）：从 Shlink / Kutt / Bitly 的 REST API 直接拉取短链。
				shortUrls.POST("/import-remote", middleware.RequirePermission("short_urls", "create"), h.ShortUrl.ImportRemote)
				shortUrls.POST("/batch-delete", middleware.RequirePermission("short_urls", "delete"), stepUp, h.ShortUrl.BatchDelete)
				shortUrls.POST("/batch-update", middleware.RequirePermission("short_urls", "update"), stepUp, h.ShortUrl.BatchUpdate)
				shortUrls.POST("/batch-tags", middleware.RequirePermission("short_urls", "update"), h.ShortUrl.BatchTags)
				// v1.32 批量查找替换（dry_run=true 仅预览不写库）与链接变更历史。
				shortUrls.POST("/batch-replace", middleware.RequirePermission("short_urls", "update"), stepUp, h.LinkCollab.BatchReplace)
				shortUrls.GET("/:id/history", middleware.RequirePermission("short_urls", "read"), h.LinkCollab.History)
				shortUrls.PUT("/:id", middleware.RequirePermission("short_urls", "update"), h.ShortUrl.Update)
				shortUrls.DELETE("/:id", middleware.RequirePermission("short_urls", "delete"), stepUp, h.ShortUrl.Delete)
				shortUrls.POST("/:id/restore", middleware.RequirePermission("short_urls", "update"), h.ShortUrl.Restore)
				// 条件重定向规则（v1.16）：读取需 short_urls.read，保存需 short_urls.update。
				shortUrls.GET("/:id/rules", middleware.RequirePermission("short_urls", "read"), h.LinkRule.List)
				shortUrls.PUT("/:id/rules", middleware.RequirePermission("short_urls", "update"), h.LinkRule.Replace)
				// 公开只读统计分享（v1.31）：启用/停用链接级分享 token。
				shortUrls.POST("/:id/public-stats", middleware.RequirePermission("short_urls", "update"), h.ShortUrl.EnablePublicStats)
				shortUrls.DELETE("/:id/public-stats", middleware.RequirePermission("short_urls", "update"), h.ShortUrl.DisablePublicStats)
			}

			// Domains
			domains := scoped.Group("/domains")
			{
				domains.GET("", middleware.RequirePermission("domains", "read"), h.Domain.List)
				domains.GET("/:id", middleware.RequirePermission("domains", "read"), h.Domain.GetByID)
				domains.POST("", middleware.RequirePermission("domains", "create"), h.Domain.Create)
				domains.PUT("/:id", middleware.RequirePermission("domains", "update"), h.Domain.Update)
				domains.DELETE("/:id", middleware.RequirePermission("domains", "delete"), stepUp, h.Domain.Delete)
				domains.POST("/:id/check", middleware.RequirePermission("domains", "update"), h.Domain.Check)
				domains.PUT("/batch-status", middleware.RequirePermission("domains", "update"), stepUp, h.Domain.BatchStatus)
			}

			// Stats
			stats := scoped.Group("/stats")
			{
				stats.GET("/overview", middleware.RequirePermission("stats", "read"), h.Stats.Overview)
				stats.GET("/export", middleware.RequirePermission("stats", "export"), h.Stats.Export)
				stats.GET("/trend", middleware.RequirePermission("stats", "read"), h.Stats.Trend)
				stats.GET("/top", middleware.RequirePermission("stats", "read"), h.Stats.TopN)
				stats.GET("/recent", middleware.RequirePermission("stats", "read"), h.Stats.Recent)
				stats.GET("/link/:id", middleware.RequirePermission("stats", "read"), h.Stats.LinkStats)
				stats.GET("/countries", middleware.RequirePermission("stats", "read"), h.Stats.Countries)
				stats.GET("/provinces", middleware.RequirePermission("stats", "read"), h.Stats.Provinces)
				stats.GET("/cities", middleware.RequirePermission("stats", "read"), h.Stats.Cities)
				stats.GET("/referrer-types", middleware.RequirePermission("stats", "read"), h.Stats.ReferrerTypes)
				stats.GET("/utm", middleware.RequirePermission("stats", "read"), h.Stats.UTMStats)
				// 实时分析 SSE（v1.17）：按当前工作区推送已记录的非机器人点击。
				stats.GET("/stream", middleware.RequirePermission("stats", "read"), h.Stats.Stream)
			}

			// 定时邮件报表（v1.20）：读取需 stats.read，创建/修改/删除/立即发送需 stats.export。
			reportSchedules := scoped.Group("/report-schedules")
			{
				reportSchedules.GET("", middleware.RequirePermission("stats", "read"), h.ReportSchedule.List)
				reportSchedules.POST("", middleware.RequirePermission("stats", "export"), h.ReportSchedule.Create)
				reportSchedules.PUT("/:id", middleware.RequirePermission("stats", "export"), h.ReportSchedule.Update)
				reportSchedules.DELETE("/:id", middleware.RequirePermission("stats", "export"), h.ReportSchedule.Delete)
				reportSchedules.POST("/:id/run", middleware.RequirePermission("stats", "export"), h.ReportSchedule.RunNow)
			}

			// UTM 预设模板（v1.20）：工作区级复用，一次保存多次套用。
			utmPresets := scoped.Group("/utm-presets")
			{
				utmPresets.GET("", middleware.RequirePermission("short_urls", "read"), h.UTMPreset.List)
				utmPresets.POST("", middleware.RequirePermission("short_urls", "update"), h.UTMPreset.Create)
				utmPresets.PUT("/:id", middleware.RequirePermission("short_urls", "update"), h.UTMPreset.Update)
				utmPresets.DELETE("/:id", middleware.RequirePermission("short_urls", "update"), h.UTMPreset.Delete)
			}

			// Open Graph 预览图片本地上传（v1.20）：存储于 og_images 表，
			// 通过 /public/og-images/:token 公网只读提供。
			scoped.POST("/og-images", middleware.RequirePermission("short_urls", "update"), h.OGImage.Upload)

			// Link-in-bio 聚合主页（v1.21）：工作区级个人主页 CRUD，公网 /bio/:slug SSR。
			bioPages := scoped.Group("/bio-pages")
			{
				bioPages.GET("", middleware.RequirePermission("short_urls", "read"), h.Bio.List)
				bioPages.GET("/:id", middleware.RequirePermission("short_urls", "read"), h.Bio.Get)
				bioPages.POST("", middleware.RequirePermission("short_urls", "create"), h.Bio.Create)
				bioPages.PUT("/:id", middleware.RequirePermission("short_urls", "update"), h.Bio.Update)
				bioPages.DELETE("/:id", middleware.RequirePermission("short_urls", "delete"), h.Bio.Delete)
				// v1.32 Bio 2.0 留资线索：查看 / 导出 / 删除（工作区隔离）
				bioPages.GET("/:id/leads", middleware.RequirePermission("short_urls", "read"), h.Bio.AdminLeads)
				bioPages.GET("/:id/leads/export", middleware.RequirePermission("short_urls", "export"), h.Bio.AdminLeadExport)
				bioPages.DELETE("/:id/leads/:leadId", middleware.RequirePermission("short_urls", "delete"), h.Bio.AdminLeadDelete)
			}

			// 转化归因与目标事件（v1.21）：事件明细与按事件/短链汇总，工作区隔离。
			conversions := scoped.Group("/conversions")
			{
				conversions.GET("", middleware.RequirePermission("stats", "read"), h.Conversion.List)
				conversions.GET("/summary", middleware.RequirePermission("stats", "read"), h.Conversion.Summary)
			}

			// 新装示例数据（v1.20）：一键生成/清理当前工作区的演示短链，仅影响 is_demo=1 的行。
			scoped.POST("/demo/seed", middleware.RequirePermission("short_urls", "create"), h.Demo.Seed)
			scoped.DELETE("/demo/cleanup", middleware.RequirePermission("short_urls", "delete"), h.Demo.Cleanup)

			// System monitoring
			scoped.GET("/todo", middleware.RequirePermission("stats", "read"), h.Todo.Summary)
			// Global admin search + notification center (P1-6): per-group
			// visibility is enforced by the handlers from loaded permissions.
			scoped.GET("/search", h.Search.Search)
			scoped.GET("/notifications", h.Notification.List)
			scoped.GET("/monitor", middleware.RequirePermission("monitor", "read"), h.Monitor.Status)
			scoped.GET("/monitor/update-check", middleware.RequirePermission("monitor", "read"), h.Monitor.UpdateCheck)
			scoped.POST("/monitor/run-task", middleware.RequirePermission("monitor", "update"), h.Monitor.RunTask)
			scoped.POST("/monitor/ensure-partitions", middleware.RequirePermission("monitor", "update"), h.Monitor.EnsurePartitions)
			// Read-only partition coverage, safe to poll (no DDL).
			scoped.GET("/monitor/partitions", middleware.RequirePermission("monitor", "read"), h.Monitor.PartitionStatus)
			// P2-3: newest backup + last restore drill result (derived facts only,
			// the backup directory path is never returned).
			scoped.GET("/monitor/backup", middleware.RequirePermission("monitor", "read"), h.Monitor.BackupStatus)
			// 邮件投递状态：持久化 outbox 的 24 小时统计与最近投递（收件人脱敏、不返回正文）。
			scoped.GET("/monitor/mail", middleware.RequirePermission("monitor", "read"), h.Monitor.MailStatus)
			// 短链健康巡检摘要（目标站可达性与失效短链清单，P1-5）。
			scoped.GET("/monitor/link-health", middleware.RequirePermission("monitor", "read"), h.Monitor.LinkHealthStatus)
			// Webhook 持久化投递队列摘要。
			scoped.GET("/monitor/webhooks", middleware.RequirePermission("monitor", "read"), h.Monitor.WebhookStatus)
			// GeoIP 一键检测（v1.20）：探测 ip2region 数据库是否存在并用样例 IP 解析国家。
			scoped.GET("/system/geoip-check", middleware.RequirePermission("monitor", "read"), h.GeoIP.Check)

			// Users
			users := scoped.Group("/users")
			{
				users.GET("", middleware.RequirePermission("users", "read"), h.User.List)
				users.GET("/:id", middleware.RequirePermission("users", "read"), h.User.GetByID)
				users.POST("", middleware.RequirePermission("users", "create"), stepUp, h.User.Create)
				users.PUT("/:id", middleware.RequirePermission("users", "update"), stepUp, h.User.Update)
				users.PUT("/:id/password", middleware.RequirePermission("users", "update"), stepUp, h.User.ResetPassword)
				users.PUT("/:id/roles", middleware.RequirePermission("users", "assign_roles"), stepUp, h.User.AssignRoles)
				users.DELETE("/:id", middleware.RequirePermission("users", "delete"), stepUp, h.User.Delete)
				// 2FA (TOTP) management
				users.GET("/:id/totp", middleware.RequirePermission("users", "read"), h.User.TotpStatus)
				users.POST("/:id/totp/provision", middleware.RequirePermission("users", "update"), h.User.ProvisionTotp)
				users.POST("/:id/totp/enable", middleware.RequirePermission("users", "update"), stepUp, h.User.EnableTotp)
				users.DELETE("/:id/totp", middleware.RequirePermission("users", "update"), stepUp, h.User.DisableTotp)
				// 登录设备管理（其他管理员）
				users.GET("/:id/sessions", middleware.RequirePermission("users", "read"), h.User.ListSessions)
				users.DELETE("/:id/sessions", middleware.RequirePermission("users", "update"), stepUp, h.User.RevokeAllSessions)
				users.DELETE("/:id/sessions/:sid", middleware.RequirePermission("users", "update"), stepUp, h.User.RevokeSession)
			}

			// Public members (registered users on the PHP frontend).
			members := scoped.Group("/members")
			{
				members.GET("", middleware.RequirePermission("members", "read"), h.Member.List)
				members.PUT("/:id/status", middleware.RequirePermission("members", "update"), stepUp, h.Member.UpdateStatus)
				members.PUT("/:id/verify-email", middleware.RequirePermission("members", "update"), stepUp, h.Member.VerifyEmail)
				members.PUT("/:id/password", middleware.RequirePermission("members", "update"), stepUp, h.Member.ResetPassword)
				members.DELETE("/:id", middleware.RequirePermission("members", "delete"), stepUp, h.Member.Delete)
				// Member login sessions / force logout and 2FA reset.
				members.GET("/:id/sessions", middleware.RequirePermission("members", "read"), h.MemberSecurity.AdminListSessions)
				members.DELETE("/:id/sessions", middleware.RequirePermission("members", "update"), stepUp, h.MemberSecurity.AdminRevokeAllSessions)
				members.DELETE("/:id/sessions/:sid", middleware.RequirePermission("members", "update"), stepUp, h.MemberSecurity.AdminRevokeSession)
				members.POST("/:id/totp/reset", middleware.RequirePermission("members", "update"), stepUp, h.MemberSecurity.AdminResetTotp)
			}

			// Violation reviews (blocked URLs awaiting moderation).
			violations := scoped.Group("/violations")
			{
				violations.GET("", middleware.RequirePermission("violations", "read"), h.Violation.List)
				violations.POST("/batch-review", middleware.RequirePermission("violations", "update"), h.Violation.BatchReview)
				violations.POST("/batch-delete", middleware.RequirePermission("violations", "delete"), stepUp, h.Violation.BatchDelete)
				violations.PUT("/:id/review", middleware.RequirePermission("violations", "update"), h.Violation.MarkReviewed)
				// P2-2: reporter-facing outcome of a report (removed / dismissed /
				// need_info) plus the optional notification email.
				violations.PUT("/:id/feedback", middleware.RequirePermission("violations", "update"), h.Violation.SetFeedback)
				violations.GET("/notification-status", middleware.RequirePermission("violations", "read"), h.Violation.NotificationStatus)
				violations.DELETE("/:id", middleware.RequirePermission("violations", "delete"), stepUp, h.Violation.Delete)
			}

			// Roles
			roles := scoped.Group("/roles")
			{
				roles.GET("", middleware.RequirePermission("roles", "read"), h.Role.List)
				roles.POST("", middleware.RequirePermission("roles", "create"), stepUp, h.Role.Create)
				roles.PUT("/:id", middleware.RequirePermission("roles", "update"), stepUp, h.Role.Update)
				roles.PUT("/:id/permissions", middleware.RequirePermission("roles", "update"), stepUp, h.Role.SetPermissions)
				roles.GET("/:id/permissions", middleware.RequirePermission("roles", "read"), h.Role.GetPermissions)
				roles.DELETE("/:id", middleware.RequirePermission("roles", "delete"), stepUp, h.Role.Delete)
			}

			// Permissions
			scoped.GET("/permissions", middleware.RequirePermission("roles", "read"), h.Role.GetAllPermissions)

			// System Configs
			configs := scoped.Group("/configs")
			{
				configs.GET("", middleware.RequirePermission("configs", "read"), h.Config.GetAll)
				configs.GET("/history", middleware.RequirePermission("configs", "read"), h.Config.ListHistory)
				configs.POST("/history/:id/rollback", middleware.RequirePermission("configs", "update"), stepUp, h.Config.RollbackHistory)
				configs.PUT("", middleware.RequirePermission("configs", "update"), stepUp, h.Config.BatchUpdate)
				// 测试发信：用当前生效的 SMTP 配置发一封探测邮件，仅授予可改配置的角色。
				configs.POST("/mail/test", middleware.RequirePermission("configs", "update"), stepUp, h.Config.SendTestMail)
			}

			// 通知设置（v1.38）：多渠道告警通知渠道 CRUD、测试发送与网关令牌。
			// 复用 configs 权限；写操作与测试发送沿用 configs 的二次验证策略。
			notificationChannels := scoped.Group("/notification-channels")
			{
				notificationChannels.GET("", middleware.RequirePermission("configs", "read"), h.NotificationChannel.List)
				notificationChannels.GET("/gateway-token", middleware.RequirePermission("configs", "update"), h.NotificationChannel.GatewayToken)
				notificationChannels.POST("", middleware.RequirePermission("configs", "update"), stepUp, h.NotificationChannel.Create)
				notificationChannels.PUT("/:id", middleware.RequirePermission("configs", "update"), stepUp, h.NotificationChannel.Update)
				notificationChannels.DELETE("/:id", middleware.RequirePermission("configs", "update"), stepUp, h.NotificationChannel.Delete)
				notificationChannels.POST("/:id/test", middleware.RequirePermission("configs", "update"), stepUp, h.NotificationChannel.Test)
			}

			// Audit Logs
			auditLogs := scoped.Group("/audit-logs")
			{
				auditLogs.GET("", middleware.RequirePermission("audit", "read"), h.Audit.List)
				auditLogs.GET("/anomalies", middleware.RequirePermission("audit", "read"), h.Audit.Anomalies)
				auditLogs.GET("/export", middleware.RequirePermission("audit", "read"), h.Audit.Export)
				auditLogs.GET("/:id", middleware.RequirePermission("audit", "read"), h.Audit.GetByID)
			}

			// API Keys
			apiKeys := scoped.Group("/api-keys")
			{
				apiKeys.GET("", middleware.RequirePermission("api_keys", "read"), h.ApiKey.List)
				apiKeys.POST("", middleware.RequirePermission("api_keys", "create"), stepUp, h.ApiKey.Create)
				apiKeys.DELETE("/:id", middleware.RequirePermission("api_keys", "revoke"), stepUp, h.ApiKey.Revoke)
				apiKeys.POST("/:id/rotate", middleware.RequirePermission("api_keys", "update"), stepUp, h.ApiKey.Rotate)
				apiKeys.PUT("/:id/ips", middleware.RequirePermission("api_keys", "update"), stepUp, h.ApiKey.UpdateIPs)
				apiKeys.GET("/:id/stats", middleware.RequirePermission("api_keys", "read"), h.ApiKey.GetStats)
			}

			// Webhooks
			webhooks := scoped.Group("/webhooks")
			{
				webhooks.GET("", middleware.RequirePermission("webhooks", "read"), h.Webhook.List)
				webhooks.POST("", middleware.RequirePermission("webhooks", "create"), stepUp, h.Webhook.Create)
				webhooks.DELETE("/:id", middleware.RequirePermission("webhooks", "revoke"), stepUp, h.Webhook.Delete)
				webhooks.POST("/:id/ping", middleware.RequirePermission("webhooks", "update"), h.Webhook.TestPing)
				webhooks.GET("/deliveries", middleware.RequirePermission("webhooks", "read"), h.Webhook.ListDeliveries)
				webhooks.POST("/deliveries/:id/retry", middleware.RequirePermission("webhooks", "update"), h.Webhook.RetryDelivery)
				webhooks.GET("/jobs", middleware.RequirePermission("webhooks", "read"), h.Webhook.ListJobs)
				webhooks.POST("/jobs/:id/retry", middleware.RequirePermission("webhooks", "update"), stepUp, h.Webhook.RetryJob)
				webhooks.POST("/:id/rotate-secret", middleware.RequirePermission("webhooks", "update"), stepUp, h.Webhook.RotateSecret)
			}
		}
	}

	// Health check (detailed)
	engine.GET("/health", h.Redirect.Health)

	// Prometheus-format metrics for an external scraper. Registered outside the
	// admin API group so a scrape needs no auth token; deployments that expose
	// this port publicly should restrict /metrics at the proxy (see
	// nginx.example.conf, which allows only the monitoring network).
	if h.Metrics != nil {
		engine.GET("/metrics", h.Metrics.Metrics)
	}
}
