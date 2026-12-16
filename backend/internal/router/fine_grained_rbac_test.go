package router

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Webhooks, violations, members and monitor used to borrow api_keys/audit/users/
// stats permissions respectively, so no role could be granted one without the
// other. Pin the split so a future edit cannot silently reintroduce the coupling.
func TestFineGrainedRBACResources(t *testing.T) {
	root := repoRootForRouter(t)
	src, err := os.ReadFile(filepath.Join(root, "backend", "internal", "router", "router.go"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)

	for _, want := range []string{
		`RequirePermission("webhooks", "read")`,
		`RequirePermission("webhooks", "create")`,
		`RequirePermission("webhooks", "revoke")`,
		`RequirePermission("violations", "read")`,
		`RequirePermission("violations", "update")`,
		`RequirePermission("violations", "delete")`,
		`RequirePermission("members", "read")`,
		`RequirePermission("members", "update")`,
		`RequirePermission("members", "delete")`,
		`RequirePermission("monitor", "read")`,
		`RequirePermission("monitor", "update")`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("router.go no longer contains %s", want)
		}
	}

	for _, stale := range []string{
		"Reuses the `users` permission resource",
		"Uses the audit resource",
		`webhooks.GET("", middleware.RequirePermission("api_keys"`,
		`violations.GET("", middleware.RequirePermission("audit"`,
		`members.GET("", middleware.RequirePermission("users"`,
		`auth.GET("/monitor", middleware.RequirePermission("stats"`,
	} {
		if strings.Contains(body, stale) {
			t.Errorf("router.go still contains stale shared-resource wiring: %s", stale)
		}
	}
}

// F8：API Key / Webhook 的更新类操作此前复用 create 权限点 —— 只被授予「创建」
// 的角色也能轮换密钥、改 IP 白名单、重放投递、重发签名密钥，超出「创建」语义。
// 这里逐个钉住这些路由绑定的权限点，避免有人「顺手」改回 create。
func TestApiKeyAndWebhookUpdatesUseUpdatePermission(t *testing.T) {
	root := repoRootForRouter(t)
	src, err := os.ReadFile(filepath.Join(root, "backend", "internal", "router", "router.go"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)

	for _, want := range []string{
		`apiKeys.POST("/:id/rotate", middleware.RequirePermission("api_keys", "update")`,
		`apiKeys.PUT("/:id/ips", middleware.RequirePermission("api_keys", "update")`,
		`webhooks.POST("/:id/ping", middleware.RequirePermission("webhooks", "update")`,
		`webhooks.POST("/deliveries/:id/retry", middleware.RequirePermission("webhooks", "update")`,
		`webhooks.POST("/:id/rotate-secret", middleware.RequirePermission("webhooks", "update")`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("router.go 缺少 F8 权限绑定: %s", want)
		}
	}

	// 仍然是「创建」权限的路由不能被一起改掉（创建本身就该是 create）。
	for _, keep := range []string{
		`apiKeys.POST("", middleware.RequirePermission("api_keys", "create")`,
		`webhooks.POST("", middleware.RequirePermission("webhooks", "create")`,
	} {
		if !strings.Contains(body, keep) {
			t.Errorf("router.go 的创建路由不应改绑权限点: %s", keep)
		}
	}
}

// 新权限点必须在权限表里有对应行、并镜像授予内置角色，否则升级后 admin
// 会突然无法轮换密钥（控制面与权限表各说一套）。
func TestUpdatePermissionsAreSeededAndGranted(t *testing.T) {
	root := repoRootForRouter(t)
	migBytes, err := os.ReadFile(filepath.Join(root, "backend", "migrations", "add_api_key_webhook_update_permissions.sql"))
	if err != nil {
		t.Fatal(err)
	}
	mig := string(migBytes)
	for _, want := range []string{
		"('api_keys', 'update'",
		"('webhooks', 'update'",
		"r.`name` = 'super_admin'",
		"r.`name` = 'admin'",
	} {
		if !strings.Contains(mig, want) {
			t.Errorf("迁移 add_api_key_webhook_update_permissions.sql 缺少 %q", want)
		}
	}
	seedBytes, err := os.ReadFile(filepath.Join(root, "backend", "migrations", "seed_builtin_role_permissions.sql"))
	if err != nil {
		t.Fatal(err)
	}
	seed := string(seedBytes)
	if !strings.Contains(seed, `p.`+"`resource`"+` = 'api_keys'   AND p.`+"`action`"+` IN ('create', 'read', 'update', 'revoke')`) {
		t.Error("seed_builtin_role_permissions.sql 未把 api_keys.update 授予 admin")
	}
	if !strings.Contains(seed, `p.`+"`resource`"+` = 'webhooks'   AND p.`+"`action`"+` IN ('create', 'read', 'update', 'revoke')`) {
		t.Error("seed_builtin_role_permissions.sql 未把 webhooks.update 授予 admin")
	}
	// operator / viewer 明确不得持有 update（提权面收口）。
	for _, role := range []string{"operator", "viewer"} {
		if strings.Contains(seed, "'api_keys'   AND p.`action` IN ('create', 'read', 'update', 'revoke'))\n)\nWHERE r.`name` = '"+role+"'") {
			t.Errorf("%s 不应被授予 api_keys.update", role)
		}
	}
}
