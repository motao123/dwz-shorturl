package service

import (
	"fmt"
	"testing"
	"time"

	"dwz-admin/internal/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newTodoTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:todo_scope_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sqlite handle: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(
		&model.Domain{}, &model.ShortUrl{}, &model.WebhookSub{},
		&model.WebhookDelivery{}, &model.WebhookJob{}, &model.EmailDelivery{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

// TestTodoSummaryScopesWorkspaceOwnedItems guards multi-tenant isolation of the
// dashboard workbench: a viewer in the demo workspace must not see counts from
// the production workspace for domains, webhooks or short links.
func TestTodoSummaryScopesWorkspaceOwnedItems(t *testing.T) {
	db := newTodoTestDB(t)
	now := time.Now()
	soon := now.Add(5 * 24 * time.Hour)
	old := now.Add(-time.Hour)
	past := now.Add(-time.Hour)

	mustCreate := func(v any) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatalf("seed %T: %v", v, err)
		}
	}

	// Workspace 1 (production-like): noisy data that must never leak into ws 2.
	mustCreate(&model.Domain{WorkspaceID: 1, Domain: "prod.example.com", Status: 1, SSLExpireAt: &soon})
	mustCreate(&model.ShortUrl{WorkspaceID: 1, UID: "expired01", URLHash: "h-exp-1", LongURL: "https://example.com/expired", Status: 1, ExpireAt: &past, HealthStatus: "ok"})
	mustCreate(&model.ShortUrl{WorkspaceID: 1, UID: "broken001", URLHash: "h-brk-1", LongURL: "https://example.com/broken", Status: 1, HealthStatus: "broken"})
	webhook1 := &model.WebhookSub{WorkspaceID: 1, Name: "prod-hook", URL: "https://example.com/hook", Events: "[]", Secret: "s1", Status: 1}
	mustCreate(webhook1)
	webhook2 := &model.WebhookSub{WorkspaceID: 2, Name: "demo-hook", URL: "https://example.com/demo-hook", Events: "[]", Secret: "s2", Status: 1}
	mustCreate(webhook2)
	mustCreate(&model.WebhookDelivery{WebhookID: webhook1.ID, Event: "link.created", Payload: "{}", Success: 0, CreatedAt: now.Add(-time.Hour)})
	mustCreate(&model.WebhookDelivery{WebhookID: webhook1.ID, Event: "link.created", Payload: "{}", Success: 0, CreatedAt: now.Add(-2 * time.Hour)})
	mustCreate(&model.WebhookDelivery{WebhookID: webhook2.ID, Event: "link.created", Payload: "{}", Success: 0, CreatedAt: now.Add(-time.Hour)})
	mustCreate(&model.WebhookJob{WorkspaceID: 1, WebhookID: webhook1.ID, Event: "link.created", Payload: "{}", Status: "failed", FinishedAt: &old})
	mustCreate(&model.WebhookJob{WorkspaceID: 2, WebhookID: webhook2.ID, Event: "link.created", Payload: "{}", Status: "failed", FinishedAt: &old})
	mustCreate(&model.EmailDelivery{Kind: "report", Recipient: "prod@example.com", Subject: "x", Status: "failed", Attempts: 1, MaxAttempts: 1, UpdatedAt: now})

	// Workspace 2 (demo): one expiring domain, one expired link, one broken link.
	mustCreate(&model.Domain{WorkspaceID: 2, Domain: "demo.example.com", Status: 1, SSLExpireAt: &soon})
	mustCreate(&model.ShortUrl{WorkspaceID: 2, UID: "demoexpired", URLHash: "h-exp-2", LongURL: "https://example.com/demo-expired", Status: 1, ExpireAt: &past, HealthStatus: "ok"})
	mustCreate(&model.ShortUrl{WorkspaceID: 2, UID: "demobroken1", URLHash: "h-brk-2", LongURL: "https://example.com/demo-broken", Status: 1, HealthStatus: "broken"})

	svc := NewTodoService(db, nil, nil, nil)
	sum, err := svc.Summary(2)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	got := map[string]int64{}
	for _, it := range sum.Items {
		got[it.Key] = it.Count
	}
	if got["domain_ssl"] != 1 {
		t.Errorf("domain_ssl = %d, want 1 (only ws2 expiring domain)", got["domain_ssl"])
	}
	if got["expired_links"] != 1 {
		t.Errorf("expired_links = %d, want 1 (only ws2 expired link)", got["expired_links"])
	}
	if got["link_health"] != 1 {
		t.Errorf("link_health = %d, want 1 (only ws2 broken link)", got["link_health"])
	}
	if got["webhooks"] != 1 {
		t.Errorf("webhooks = %d, want 1 failed delivery in ws2 only", got["webhooks"])
	}
	if got["webhook_jobs"] != 1 {
		t.Errorf("webhook_jobs = %d, want 1 failed job in ws2 only", got["webhook_jobs"])
	}
	// Global modules are still counted globally; the handler filters them by
	// permission (mail_failed is monitor.read, which a demo role never has).
	if got["mail_failed"] != 1 {
		t.Errorf("mail_failed = %d, want global count 1", got["mail_failed"])
	}
}
