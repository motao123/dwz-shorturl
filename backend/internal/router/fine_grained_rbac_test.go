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
