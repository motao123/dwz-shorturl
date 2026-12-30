package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/handler"
	"dwz-admin/internal/middleware"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/router"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func main() {
	// Load configuration
	configPath := "configs/config.yaml" // production config (gitignored)
	if envPath := os.Getenv("CONFIG_PATH"); envPath != "" {
		configPath = envPath
	}
	// Fallback to example config if production config doesn't exist
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		configPath = "configs/config.example.yaml"
	}
	if err := config.Init(configPath); err != nil {
		fmt.Fprintf(os.Stderr, "failed to load config: %v\n", err)
		os.Exit(1)
	}
	cfg := config.Get()

	// P0-3: refuse to boot with a known-default JWT secret. Anyone who knows the
	// placeholder value can forge a super_admin token, so a weak secret is worse
	// than no secret at all: fail fast with an explicit remediation message.
	if isInsecureJWTSecret(cfg.JWT.Secret) {
		fmt.Fprintf(os.Stderr, "FATAL: jwt.secret is still set to an insecure default value.\n"+
			"Generate a strong random secret (e.g. `openssl rand -hex 32`) and set it in\n"+
			"configs/config.yaml under jwt.secret (or via DWZ_JWT_SECRET) before starting.\n")
		os.Exit(1)
	}

	// The member secret is shared with the PHP frontend: it signs member JWTs and
	// password-link unlock cookies. An empty value used to boot "successfully"
	// while every /member/api call returned 401 and password links never unlocked,
	// which made source deployments look broken for no visible reason. Fail fast.
	if isInsecureMemberSecret(cfg.JWT.MemberSecret) {
		fmt.Fprintf(os.Stderr, "FATAL: jwt.member_secret is empty or an insecure placeholder.\n"+
			"Set a random value in configs/config.yaml (jwt.member_secret); the single\n"+
			"Go stack uses it for member JWTs and password-link unlock cookies.\n"+
			"Generate one with: cd backend && go run ./cmd/genkeys\n")
		os.Exit(1)
	}

	// Initialize logger
	zapLogger := initLogger(cfg.Log.Level, cfg.Log.File, cfg.Log.Format)
	defer zapLogger.Sync()

	// Weak-but-non-placeholder secrets still work, so warn instead of refusing
	// to boot (upgrading an existing deployment must not be blocked by this).
	if len(cfg.JWT.Secret) < 32 {
		zapLogger.Warn("jwt.secret is shorter than 32 bytes; use a longer random value")
	}
	if len(cfg.JWT.MemberSecret) < 32 {
		zapLogger.Warn("jwt.member_secret is shorter than 32 bytes; use a longer random value")
	}

	// public.base_url is no longer defaulted to any domain (#20). Without it the
	// API returns relative short-link addresses and expiry emails omit the member
	// center link — correct, but almost never what an operator intended, so say so.
	if strings.TrimSpace(cfg.Public.BaseURL) == "" {
		zapLogger.Warn("public.base_url is empty: short links will be returned as relative addresses",
			zap.String("remediation", "set public.base_url in configs/config.yaml to your own site origin"))
	}

	// Initialize database
	db := initDB(cfg, zapLogger)

	// Initialize public frontend DB (members table lives here, separate schema)
	publicDB := initPublicDB(cfg, zapLogger)

	// Initialize Redis
	rdb := initRedis(cfg)

	// Redis 同时存会话吊销记录（jwt:revoked_before:* / jwt:blacklist:*）、
	// 限流桶（rl:*）与跳转缓存（shorturl:*）。驱逐策略若为 allkeys-* / volatile-*，
	// 内存吃紧时被禁账号的吊销水位线可能被当缓存驱逐 —— 旧令牌「复活」。
	// 这里只告警不阻断（Redis 权限可能不允许 CONFIG GET），把风险摆到启动日志里。
	warnRedisEvictionPolicy(rdb, zapLogger)

	// 会话吊销：登出作废单个 jti；禁用账号、重置密码、改角色按用户水位线作废其全部在授凭证。
	// redis.addr 留空 = 该部署没有吊销能力，检查恒为放行；配置了却连不上属于"不可用"，
	// 由鉴权中间件按拒绝处理（#38/#42）。
	revocation := service.NewSessionRevocation(rdb, cfg.Redis.Addr != "").WithLogger(zapLogger)
	middleware.SetSessionRevocationCheck(revocation.Checker())

	// 管理员登录设备会话：每个登录会话写一行 admin_sessions，JWT 的 sid 声明关联；
	// 下线设备后中间件立即拒绝，刷新令牌也不能再续期。
	adminSessionRepo := repository.NewAdminSessionRepo(db)
	adminSessions := service.NewAdminSessionService(adminSessionRepo, revocation, zapLogger)
	middleware.SetAdminSessionCheck(adminSessions.CheckActive)

	// Initialize click event queue (buffered channel + batch worker)
	clickQueue := handler.NewClickQueue(db, zapLogger)
	zapLogger.Info("click queue initialized", zap.Int("capacity", 2048))

	// GeoIP country resolution: resolve click source country from IP using an
	// ip2region v1 database. Explicit config (geoip.db_path) wins; otherwise the
	// paths provisioned by the deploy scripts are probed so a stock install gets
	// country analytics out of the box (the init container downloads the db into
	// the shared geoip volume, bare-metal installs can drop it under data/).
	geoPath := strings.TrimSpace(cfg.GeoIP.DBPath)
	if geoPath == "" {
		for _, candidate := range []string{"/app/data/ip2region.db", "data/ip2region.db"} {
			if st, statErr := os.Stat(candidate); statErr == nil && !st.IsDir() {
				geoPath = candidate
				break
			}
		}
	}
	if geoPath != "" {
		geo, err := pkg.NewIp2Region(geoPath)
		if err != nil {
			zapLogger.Warn("geoip database failed to load; country resolution disabled",
				zap.String("path", geoPath), zap.Error(err))
		} else {
			clickQueue.SetGeoRegion(func(ip string) pkg.GeoRegion {
				region, err := geo.Search(ip)
				if err != nil {
					return pkg.GeoRegion{}
				}
				return pkg.ParseRegion(region)
			})
			zapLogger.Info("geoip country/province/city resolution enabled", zap.String("path", geoPath))
		}
	} else {
		zapLogger.Info("geoip database not found; country resolution disabled (set geoip.db_path or place /app/data/ip2region.db)")
	}

	// Initialize repositories
	userRepo := repository.NewUserRepo(db)
	roleRepo := repository.NewRoleRepo(db)
	shortUrlRepo := repository.NewShortUrlRepo(db)
	auditRepo := repository.NewAuditRepo(db)
	configRepo := repository.NewConfigRepo(db)
	apiKeyRepo := repository.NewApiKeyRepo(db)
	domainRepo := repository.NewDomainRepo(db)
	memberRepo := repository.NewMemberRepo(publicDB)
	violationRepo := repository.NewViolationRepo(publicDB)
	wjoyLogRepo := repository.NewWjoyLogRepo(publicDB)
	webhookRepo := repository.NewWebhookRepo(db)
	webhookQueueRepo := repository.NewWebhookQueueRepo(db)
	workspaceRepo := repository.NewWorkspaceRepo(db)
	notificationChannelRepo := repository.NewNotificationChannelRepo(db)

	// Runtime governance switches (#4): one resolver, consulted by the create path,
	// and invalidated whenever the admin UI saves a config so a toggle takes effect
	// at once instead of after the cache TTL.
	runtimeCfg := service.NewRuntimeConfig(configRepo, zapLogger)
	// Click pipeline privacy/trust policy: bot filtering + IP storage mode are
	// runtime-tunable, so the queue resolves them through the same cached config.
	clickQueue.SetAnalyticsPolicy(runtimeCfg)

	// Mail + cron resolve SMTP on every send through runtimeCfg: settings saved
	// on the admin "系统配置" page take effect on the next send (or test send)
	// without restarting containers, while SMTP_* env / config.yaml remains the
	// fallback for installs that never configure mail in the UI.
	outboxRepo := repository.NewEmailOutboxRepo(db)
	emailSvc := service.NewEmailService(cfg.SMTP, zapLogger).WithConfigProvider(func() config.SMTPConfig {
		return runtimeCfg.SMTP(cfg.SMTP)
	}).WithOutbox(outboxRepo)
	cronSvc := service.NewCronService(db, publicDB, zapLogger, emailSvc)
	emailSvc.Start()

	// Initialize services
	authSvc := service.NewAuthService(userRepo, roleRepo).WithSessionCheck(revocation.Checker()).
		WithAdminSessionCheck(adminSessions.CheckActive).
		WithTwoFactorPolicy(func() bool { return runtimeCfg.AdminRequire2FA() })
	shortUrlSvc := service.NewShortUrlService(shortUrlRepo, rdb, db, wjoyLogRepo, domainRepo, violationRepo).
		WithSettings(runtimeCfg)
	userSvc := service.NewUserService(userRepo).WithSessionRevocation(revocation, zapLogger).
		WithAdminSessionRevoker(adminSessions.RevokeAllForUser)
	roleSvc := service.NewRoleService(roleRepo)
	statsSvc := service.NewStatsService(shortUrlRepo, db)
	configSvc := service.NewConfigService(configRepo).WithRuntimeConfig(runtimeCfg)
	auditSvc := service.NewAuditService(auditRepo).WithLogger(zapLogger).WithDB(db)
	// #40: the API-key service needs the super_admin resolver so its ownership
	// guard can let a super_admin manage any key while still refusing everybody
	// else. Without it the guard stays strict (owner-only), which is safe.
	apiKeySvc := service.NewApiKeyService(apiKeyRepo).
		WithSuperAdminChecker(userSvc.IsSuperAdmin)
	domainSvc := service.NewDomainService(domainRepo)
	memberSvc := service.NewMemberService(memberRepo).WithPurge(repository.NewMemberPurgeRepo(db, publicDB), zapLogger)
	violationSvc := service.NewViolationService(violationRepo).WithNotifier(emailSvc, zapLogger)
	// P2-3: backup/restore-drill status card. The reader never returns the
	// absolute directory to clients; it only derives age/size/count facts.
	backupReader := service.NewBackupStatusReader(
		cfg.Backup.Dir, cfg.Backup.DrillStatusFile, cfg.Backup.MaxAgeHours, cfg.Backup.DrillMaxAgeDays)
	monitorSvc := service.NewMonitorService(db, rdb, clickQueue, cronSvc, zapLogger).WithBackupReader(backupReader)
	webhookSvc := service.NewWebhookService(webhookRepo, zapLogger).WithQueue(webhookQueueRepo)
	webhookSvc.Start()
	notificationChannelSvc := service.NewNotificationChannelService(notificationChannelRepo, cfg.JWT.MemberSecret, nil)
	// Background lifecycle events: expired links and newly broken destinations.
	cronSvc.SetWebhookDispatchHook(func(workspaceID uint64, event string, payload map[string]interface{}) {
		webhookSvc.Dispatch(workspaceID, event, payload)
	})
	workspaceSvc := service.NewWorkspaceService(workspaceRepo, userRepo)
	// Fresh installs create the first administrator from cmd/initdb / createadmin
	// after the migrations have run, so add_workspaces.sql's backfill cannot
	// see that account and the default workspace ends up with zero members.
	// Repair that once at boot; it never touches a workspace that has members.
	if n, err := workspaceSvc.EnsureDefaultWorkspaceMembers(); err != nil {
		zapLogger.Warn("默认工作区成员回填失败", zap.Error(err))
	} else if n > 0 {
		zapLogger.Info("已将未加入默认工作区的用户回填为成员", zap.Int64("count", n))
	}
	memberApiSvc := service.NewMemberApiService(shortUrlRepo, wjoyLogRepo, memberRepo, db, emailSvc, shortUrlSvc)
	todoSvc := service.NewTodoService(db, violationRepo, domainRepo, memberRepo)

	// Dispatch link.clicked webhooks when clicks are recorded (workspace-scoped).
	clickQueue.SetOnClick(func(uid string, workspaceID uint64) {
		if workspaceID == 0 {
			workspaceID = service.DefaultWorkspaceID
		}
		webhookSvc.Dispatch(workspaceID, "link.clicked", map[string]interface{}{
			"uid":       uid,
			"short_url": service.PublicShortURL(uid),
		})
	})
	// Realtime analytics stream (v1.17): publish each recorded human click to
	// Redis Pub/Sub so every connected console receives it over SSE. The PHP
	// do.php path publishes to the same channel (record_click_analytics).
	clickQueue.SetOnHumanClick(func(uid string, workspaceID uint64) {
		if workspaceID == 0 {
			workspaceID = service.DefaultWorkspaceID
		}
		payload, _ := json.Marshal(map[string]interface{}{
			"workspace_id": workspaceID,
			"uid":          uid,
			"short_url":    service.PublicShortURL(uid),
			"at":           time.Now().Unix(),
		})
		if rdb != nil {
			if err := rdb.Publish(context.Background(), handler.ClickStreamChannel, payload).Err(); err != nil {
				zapLogger.Debug("publish realtime click failed", zap.String("uid", uid), zap.Error(err))
			}
		}
	})

	// click_logs partition maintenance alerts. The cron task used to only write
	// a log line, so a failing ALTER (DDL lock, full disk, revoked privilege)
	// could exhaust the month partitions unnoticed and silently degrade
	// click_logs into one huge p_future table. Alerts now reach the same webhook
	// channel as other operational events, and the state is exposed on
	// /admin/api/monitor/partitions.
	cronSvc.SetPartitionAlertHook(func(res *service.PartitionReconcileResult, st *service.PartitionStatus) {
		payload := map[string]interface{}{
			"table":                st.Table,
			"level":                st.AlertLevel,
			"alerts":               st.Alerts,
			"coverage_until":       st.LatestMonth,
			"target_month":         st.RequiredMonth,
			"months_behind":        st.BehindMonths,
			"pending_months":       st.PendingMonths,
			"future_rows":          st.FutureRows,
			"future_ratio":         st.FutureRatio,
			"consecutive_failures": st.ConsecutiveFailures,
		}
		if res != nil {
			payload["created"] = res.Created
			payload["failed_month"] = res.FailedMonth
		}
		event := "system.partition_alert"
		if st.AlertLevel == "ok" {
			event = "system.partition_ok"
		}
		webhookSvc.Dispatch(0, event, payload)
	})

	// Rate limiter (Redis-backed, shared across handlers)
	rateLimiter := pkg.NewRateLimiter(rdb)

	// Account-level lockout for admin login: the per-IP limiter in the router
	// only bounds a single source address, so the username counter is what
	// actually caps a distributed brute-force run against a known account.
	authSvc.WithLoginLimiter(rateLimiter)

	// Initialize handlers
	redirectHandler := handler.NewRedirectHandler(shortUrlSvc, rdb, db, zapLogger, clickQueue)
	redirectHandler.SetAnalyticsPolicy(runtimeCfg)
	// Conditional redirect rules (v1.16): shared store feeds both the admin API
	// and the redirect hot path (Redis-cached per link uid).
	linkRuleStore := handler.NewLinkRuleStore(db, rdb, zapLogger)
	redirectHandler.SetLinkRules(linkRuleStore)

	handlers := &router.Handlers{
		Auth: handler.NewAuthHandler(authSvc, revocation).
			WithSessions(adminSessions).
			WithTotp(userSvc).
			WithLimiter(rateLimiter).
			WithSecurityPolicies(
				func() bool { return runtimeCfg.AdminRequire2FA() },
				func() bool { return runtimeCfg.AdminStepUp() },
			).
			WithAudit(auditSvc),
		ShortUrl: handler.NewShortUrlHandler(shortUrlSvc, rateLimiter, cfg.RateLimit, auditSvc, webhookSvc),
		User: handler.NewUserHandler(userSvc, auditSvc).
			WithTwoFactorPolicy(func() bool { return runtimeCfg.AdminRequire2FA() }).
			WithStepUpPolicy(func() bool { return runtimeCfg.AdminStepUp() }).
			WithSessions(adminSessions).
			WithWorkspaceMembership(workspaceSvc),
		Role:      handler.NewRoleHandler(roleSvc, auditSvc),
		Stats:     handler.NewStatsHandler(statsSvc).WithRedis(rdb),
		Config:    handler.NewConfigHandler(configSvc, auditSvc).WithMail(emailSvc).WithLimiter(rateLimiter).WithTotpChecker(userSvc.TotpStatus),
		Audit:     handler.NewAuditHandler(auditSvc),
		ApiKey:    handler.NewApiKeyHandler(apiKeySvc, auditSvc),
		Redirect:  redirectHandler,
		Domain:    handler.NewDomainHandler(domainSvc, auditSvc),
		Member:    handler.NewMemberHandler(memberSvc, auditSvc),
		Violation: handler.NewViolationHandler(violationSvc, auditSvc).WithLimiter(rateLimiter),
		Monitor:   handler.NewMonitorHandler(monitorSvc, auditSvc).WithMail(emailSvc).WithWebhooks(webhookSvc),
		Webhook:   handler.NewWebhookHandler(webhookSvc, auditSvc),
		MemberApi: handler.NewMemberApiHandler(memberApiSvc),
		MemberSecurity: handler.NewMemberSecurityHandler(
			service.NewMemberSecurityService(memberRepo), auditSvc),
		Metrics: handler.NewMetricsHandler(db, publicDB, rdb, cfg.Redis.Addr != "", clickQueue).
			WithMail(emailSvc).WithWebhooks(webhookSvc).WithBackups(backupReader),
		Todo:         handler.NewTodoHandler(todoSvc),
		Search:       handler.NewSearchHandler(service.NewSearchService(db)),
		Notification: handler.NewNotificationHandler(todoSvc),
		Workspace:    handler.NewWorkspaceHandler(workspaceSvc, auditSvc).WithWebhooks(webhookSvc),
		NotificationChannel: handler.NewNotificationChannelHandler(notificationChannelSvc, auditSvc).
			WithLimiter(rateLimiter).
			WithGatewayToken(pkg.NotifyGatewayToken(cfg.JWT.MemberSecret)),
		LinkRule: handler.NewLinkRuleHandler(linkRuleStore, shortUrlSvc, auditSvc).WithMemberService(memberApiSvc),
		OIDC: handler.NewOIDCHandler(
			service.NewOIDCService(runtimeCfg.OIDCSettings, userRepo, repository.NewOIDCUserStore(db)),
			adminSessions, auditSvc).
			WithBaseURL(func() string {
				if c := config.Get(); c != nil {
					return c.Public.BaseURL
				}
				return ""
			}).
			WithLogger(zapLogger),
		OGImage:        handler.NewOGImageHandler(db, auditSvc),
		UTMPreset:      handler.NewUTMPresetHandler(db, auditSvc),
		Demo:           handler.NewDemoHandler(db, shortUrlSvc, auditSvc),
		GeoIP:          handler.NewGeoIPHandler(),
		ReportSchedule: handler.NewReportScheduleHandler(db, auditSvc).WithEmail(emailSvc),
		SAML: handler.NewSAMLHandler(
			service.NewSAMLService(runtimeCfg.SAMLSettings, userRepo, repository.NewSAMLUserStore(db), repository.NewSAMLKeyStore(db)),
			adminSessions, auditSvc).
			WithBaseURL(func() string {
				if c := config.Get(); c != nil {
					return c.Public.BaseURL
				}
				return ""
			}).
			WithLogger(zapLogger),
		SCIM:       handler.NewSCIMHandler(db, userSvc, workspaceSvc, runtimeCfg.SCIMSettings).WithLogger(zapLogger),
		Bio:        handler.NewBioHandler(db, auditSvc),
		Conversion: handler.NewConversionHandler(db).WithAnalyticsPolicy(runtimeCfg),
		LinkCollab: handler.NewLinkCollabHandler(shortUrlSvc, auditSvc),
		MCP:        handler.NewMCPHandler(db, shortUrlSvc, statsSvc),
		Legacy: handler.NewLegacyFrontHandler(handler.LegacyFrontDeps{
			AdminDB:     db,
			PublicDB:    publicDB,
			MemberRepo:  memberRepo,
			WjoyLogRepo: wjoyLogRepo,
			RuntimeCfg:  runtimeCfg,
			Limiter:     rateLimiter,
			Redis:       rdb,
			WebhookSvc:  webhookSvc,
			Redirect:    redirectHandler,
			Logger:      zapLogger,
			BaseURL:     cfg.Public.BaseURL,
			Stats:       cfg.Stats,
		}),
	}

	// Permission loader function for RBAC middleware
	permFunc := service.NewPermissionFunc(authSvc)

	// Setup Gin engine
	gin.SetMode(cfg.Server.Mode)
	engine := gin.New()

	// P0-4: only honor X-Forwarded-For from trusted reverse proxies (nginx).
	// With an empty list, ClientIP() falls back to the direct peer address, so
	// all traffic behind a local nginx would collapse to 127.0.0.1 and per-IP
	// rate limiting would stop working. Production must list the proxy IPs here
	// (e.g. ["127.0.0.1"]) — otherwise attackers can spoof X-Forwarded-For to
	// bypass the login brute-force limiter.
	if err := engine.SetTrustedProxies(cfg.Public.TrustedProxies); err != nil {
		zapLogger.Fatal("invalid trusted_proxies configuration", zap.Error(err))
	}

	// 工作区解析器：把 service 层的 ResolveWorkspace 适配为中间件签名。
	workspaceResolver := func(userID uint64, super bool, requestedID uint64) (uint64, string, bool, error) {
		ws, role, allowed, err := workspaceSvc.ResolveWorkspace(userID, super, requestedID)
		// "No workspace joined yet" is a permission outcome (403), not a server error.
		if errors.Is(err, service.ErrWorkspaceNoAccess) {
			return 0, "", false, nil
		}
		if err != nil || !allowed || ws == nil {
			return 0, "", allowed, err
		}
		return ws.ID, role, true, nil
	}

	// Register routes
	router.Setup(engine, handlers, permFunc, zapLogger, cfg, apiKeyRepo, rateLimiter, memberRepo, runtimeCfg, workspaceResolver)

	// Create HTTP server
	addr := fmt.Sprintf(":%d", cfg.Server.Port)
	srv := &http.Server{
		Addr:    addr,
		Handler: engine,
		// Timeouts: without them a slow-loris client (or a stuck upstream)
		// holds a connection open forever. A reverse proxy in front hides this
		// on the recommended deployment, but a bare-metal / 宝塔 install is
		// exposed directly. ReadHeaderTimeout is the one that actually stops a
		// Slowloris attack; the others bound a normal request's lifetime.
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		// Cap the request head so a client cannot make the server buffer
		// unlimited headers/method bytes. nginx sets client_max_body_size too,
		// this is the inner line of defence.
		MaxHeaderBytes: 1 << 20,
	}

	// Start cron scheduler
	cronSvc.Start()
	defer func() {
		cronSvc.Stop()
	}()

	// Start server in goroutine
	go func() {
		zapLogger.Info("server starting", zap.String("addr", addr))
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			zapLogger.Fatal("server failed", zap.Error(err))
		}
	}()

	// Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	zapLogger.Info("shutting down server...")

	// 1. Stop HTTP server (no new requests)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		zapLogger.Fatal("server forced to shutdown", zap.Error(err))
	}

	// 2. Stop click queue (flush remaining events)
	zapLogger.Info("flushing click queue...")
	clickQueue.Stop()
	zapLogger.Info("click queue stopped")

	// 2b. Stop webhook queue workers (in-flight jobs finish within lease)
	webhookSvc.Stop()
	zapLogger.Info("webhook workers stopped")

	// 3. Close Redis
	if err := rdb.Close(); err != nil {
		zapLogger.Warn("failed to close redis", zap.Error(err))
	}

	// 4. Close DB
	if sqlDB, err := db.DB(); err == nil {
		if err := sqlDB.Close(); err != nil {
			zapLogger.Warn("failed to close database", zap.Error(err))
		}
	}
	if publicDB != nil {
		if sqlDB, err := publicDB.DB(); err == nil {
			if err := sqlDB.Close(); err != nil {
				zapLogger.Warn("failed to close public database", zap.Error(err))
			}
		}
	}

	zapLogger.Info("server exited gracefully")
}

// insecureJWTSecrets are placeholder values shipped in example configs and the
// docker-compose defaults. A deployment still using any of these is vulnerable
// to token forgery and must not start.
var insecureJWTSecrets = []string{
	"change-me-to-random-32-bytes!!",
	"change-me-in-production-32bytes!",
}

func isInsecureJWTSecret(secret string) bool {
	for _, s := range insecureJWTSecrets {
		if secret == s {
			return true
		}
	}
	return false
}

// isInsecureMemberSecret reports values that must never be accepted as the
// shared PHP/Go HMAC key. Empty is fatal too: the PHP side silently signs with
// an empty key and the Go side rejects every member token, so the member center
// breaks without an obvious cause.
func isInsecureMemberSecret(secret string) bool {
	s := strings.TrimSpace(secret)
	if s == "" || isInsecureJWTSecret(s) {
		return true
	}
	return false
}

func initLogger(level, file, format string) *zap.Logger {
	var zapLevel zapcore.Level
	switch level {
	case "debug":
		zapLevel = zapcore.DebugLevel
	case "warn":
		zapLevel = zapcore.WarnLevel
	case "error":
		zapLevel = zapcore.ErrorLevel
	default:
		zapLevel = zapcore.InfoLevel
	}

	var cores []zapcore.Core

	// stdout is the container log stream; `log.format: json` makes it parseable by
	// Loki/ELK without a file in between (#59). Unknown values fall back to
	// console rather than silently producing no output at all.
	encoderConfig := zap.NewProductionEncoderConfig()
	var stdoutEncoder zapcore.Encoder
	if strings.EqualFold(strings.TrimSpace(format), "json") {
		stdoutEncoder = zapcore.NewJSONEncoder(encoderConfig)
	} else {
		stdoutEncoder = zapcore.NewConsoleEncoder(encoderConfig)
	}
	cores = append(cores, zapcore.NewCore(stdoutEncoder, zapcore.AddSync(os.Stdout), zapLevel))

	// File encoder (if configured)
	if file != "" {
		f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err == nil {
			fileEncoder := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig())
			cores = append(cores, zapcore.NewCore(fileEncoder, zapcore.AddSync(f), zapLevel))
		}
	}

	core := zapcore.NewTee(cores...)
	return zap.New(core, zap.AddCaller(), zap.AddStacktrace(zapcore.ErrorLevel))
}

func initDB(cfg *config.Config, zapLogger *zap.Logger) *gorm.DB {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=%s&parseTime=True&loc=Local",
		cfg.Database.User,
		cfg.Database.Password,
		cfg.Database.Host,
		cfg.Database.Port,
		cfg.Database.DBName,
		cfg.Database.Charset,
	)

	gormLogger := logger.Default.LogMode(logger.Warn)

	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger: gormLogger,
	})
	if err != nil {
		zapLogger.Fatal("failed to connect database", zap.Error(err))
	}

	sqlDB, err := db.DB()
	if err != nil {
		zapLogger.Fatal("failed to get sql.DB", zap.Error(err))
	}

	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetMaxOpenConns(100)
	sqlDB.SetConnMaxLifetime(time.Hour)

	// NOTE: AutoMigrate is disabled. Use the SQL migration files in
	// backend/migrations/ via `go run ./cmd/migrate`
	// (schema.sql baseline + add_* backfills + php/ side migrations).
	// This prevents GORM from altering columns/indexes that were carefully
	// defined in the hand-written DDL.

	zapLogger.Info("database connected",
		zap.String("host", cfg.Database.Host),
		zap.Int("port", cfg.Database.Port),
		zap.String("dbname", cfg.Database.DBName),
	)

	return db
}

// warnRedisEvictionPolicy logs a loud warning when Redis is configured with an
// eviction policy that may drop session-revocation keys. Composes ship
// `noeviction`; this catches hand-rolled Redis or an operator changing it back
// to the old `allkeys-lru`.
func warnRedisEvictionPolicy(rdb *redis.Client, logger *zap.Logger) {
	if rdb == nil || logger == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// CONFIG GET replies with [key, value] pairs; v8 exposes it as a flat slice.
	got, err := rdb.ConfigGet(ctx, "maxmemory-policy").Result()
	if err != nil || len(got) < 2 {
		return // CONFIG may be disabled/renamed in managed Redis; stay silent
	}
	p := strings.TrimSpace(fmt.Sprintf("%v", got[1]))
	if p == "" || p == "noeviction" {
		return
	}
	logger.Warn("redis maxmemory-policy may evict session revocation records; use noeviction",
		zap.String("maxmemory-policy", p),
		zap.String("why", "jwt:revoked_before:*/jwt:blacklist:*/rl:* share this instance with the redirect cache"))
}

func initRedis(cfg *config.Config) *redis.Client {
	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.Redis.Addr,
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := rdb.Ping(ctx).Err(); err != nil {
		fmt.Fprintf(os.Stderr, "warning: redis connection failed: %v\n", err)
	}

	return rdb
}

// initPublicDB opens the public frontend database (where the `members` table
// lives). Unlike the admin DB, it is optional: if not configured, the member
// management feature reports empty results instead of failing to boot.
func initPublicDB(cfg *config.Config, zapLogger *zap.Logger) *gorm.DB {
	if cfg.PublicDB.User == "" || cfg.PublicDB.DBName == "" {
		zapLogger.Warn("public_db not configured; member management disabled")
		return nil
	}
	return initDBSql(cfg.PublicDB, zapLogger)
}

func initDBSql(cfg config.DatabaseConfig, zapLogger *zap.Logger) *gorm.DB {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=%s&parseTime=True&loc=Local",
		cfg.User, cfg.Password, cfg.Host, cfg.Port, cfg.DBName, cfg.Charset,
	)
	gormLogger := logger.Default.LogMode(logger.Warn)
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: gormLogger})
	if err != nil {
		zapLogger.Fatal("failed to connect database", zap.Error(err))
	}
	sqlDB, err := db.DB()
	if err != nil {
		zapLogger.Fatal("failed to get sql.DB", zap.Error(err))
	}
	sqlDB.SetMaxIdleConns(5)
	sqlDB.SetMaxOpenConns(30)
	sqlDB.SetConnMaxLifetime(time.Hour)
	zapLogger.Info("database connected",
		zap.String("host", cfg.Host), zap.Int("port", cfg.Port), zap.String("dbname", cfg.DBName))
	return db
}
