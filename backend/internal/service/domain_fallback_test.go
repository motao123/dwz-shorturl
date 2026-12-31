package service

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newDomainFallbackDB(t *testing.T) (*gorm.DB, DomainService, *model.Domain) {
	t.Helper()
	dsn := fmt.Sprintf("file:domain_fallback_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Domain{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	row := &model.Domain{WorkspaceID: 1, Domain: "fallback.example.com", Scheme: "https", Name: "旧备注", Project: "旧项目", Status: 1, Priority: 10}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("seed domain: %v", err)
	}
	return db, NewDomainService(repository.NewDomainRepo(db)).WithWorkspace(1), row
}

func TestDomainFallbackSettingsNormalizeAndPersist(t *testing.T) {
	db, svc, row := newDomainFallbackDB(t)

	updated, err := svc.Update(row.ID, "", "", "", "", nil, nil, DomainFallbackSettings{
		InvalidURL:   " https://example.com/404?from=short ",
		ExpiredURL:   "https://example.com/expired#top",
		ExhaustedURL: "http://example.com/limit",
	})
	if err != nil {
		t.Fatalf("update fallbacks: %v", err)
	}
	if updated.FallbackInvalidURL != "https://example.com/404?from=short" ||
		updated.FallbackExpiredURL != "https://example.com/expired#top" ||
		updated.FallbackExhaustedURL != "http://example.com/limit" {
		t.Fatalf("persisted fallbacks = %+v", updated)
	}
	var stored model.Domain
	if err := db.First(&stored, row.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.FallbackInvalidURL != "https://example.com/404?from=short" || stored.FallbackExhaustedURL != "http://example.com/limit" {
		t.Fatalf("stored fallbacks = %+v", stored)
	}

	// A plain domain update without fallback settings must keep them intact.
	status := int8(0)
	priority := 20
	plain, err := svc.Update(row.ID, "fallback2.example.com", "http", "新备注", "新项目", &status, &priority)
	if err != nil {
		t.Fatalf("plain update: %v", err)
	}
	if plain.Domain != "fallback2.example.com" || plain.Name != "新备注" || plain.Status != 0 || plain.Priority != 20 {
		t.Fatalf("base fields not updated: %+v", plain)
	}
	if plain.FallbackInvalidURL != "https://example.com/404?from=short" || plain.FallbackExpiredURL != "https://example.com/expired#top" || plain.FallbackExhaustedURL != "http://example.com/limit" {
		t.Fatalf("plain update cleared fallbacks: %+v", plain)
	}

	// Empty strings clear every fallback (opt-out back to the 404/410 pages).
	cleared, err := svc.Update(row.ID, "", "", "", "", nil, nil, DomainFallbackSettings{})
	if err != nil {
		t.Fatalf("clear fallbacks: %v", err)
	}
	if cleared.FallbackInvalidURL != "" || cleared.FallbackExpiredURL != "" || cleared.FallbackExhaustedURL != "" {
		t.Fatalf("fallbacks were not cleared: %+v", cleared)
	}
}

func TestDomainFallbackSettingsValidationIsAtomic(t *testing.T) {
	db, svc, row := newDomainFallbackDB(t)
	bad := []DomainFallbackSettings{
		{InvalidURL: "javascript:alert(1)"},
		{ExpiredURL: "ftp://example.com/x"},
		{ExhaustedURL: "https://"},
		{InvalidURL: "https://user:pass@example.com/x"},
		{ExpiredURL: "https://example.com/" + strings.Repeat("a", 2040)},
		{ExhaustedURL: "https://example.com/a\nb"},
	}
	for _, fb := range bad {
		if _, err := svc.Update(row.ID, "changed.example.com", "http", "changed", "changed", nil, nil, fb); err == nil {
			t.Errorf("expected validation error for %+v", fb)
		}
	}
	// Validation happens before the single row write: no base field leaked.
	var stored model.Domain
	if err := db.First(&stored, row.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Domain != "fallback.example.com" || stored.Name != "旧备注" || stored.Project != "旧项目" {
		t.Fatalf("invalid fallback update partially persisted base fields: %+v", stored)
	}
}

func TestDomainFallbackUpdateWorkspaceIsolation(t *testing.T) {
	_, svc, row := newDomainFallbackDB(t)
	ws2 := svc.WithWorkspace(2)
	if _, err := ws2.Update(row.ID, "", "", "", "", nil, nil, DomainFallbackSettings{InvalidURL: "https://example.com/404"}); err == nil {
		t.Fatal("cross-workspace fallback update unexpectedly succeeded")
	}
	if _, err := ws2.Update(row.ID, "x.example.com", "https", "", "", nil, nil); err == nil {
		t.Fatal("cross-workspace plain update unexpectedly succeeded")
	}
}

func TestDomainCreateWithFallbackSettings(t *testing.T) {
	db, svc, _ := newDomainFallbackDB(t)

	created, err := svc.Create("create-fb.example.com", "https", "新域名", "新项目", 5, DomainFallbackSettings{
		InvalidURL:   " https://example.com/404 ",
		ExhaustedURL: "https://example.com/limit",
	})
	if err != nil {
		t.Fatalf("create with fallbacks: %v", err)
	}
	if created.FallbackInvalidURL != "https://example.com/404" || created.FallbackExpiredURL != "" || created.FallbackExhaustedURL != "https://example.com/limit" {
		t.Fatalf("created fallbacks = %+v", created)
	}
	var stored model.Domain
	if err := db.First(&stored, created.ID).Error; err != nil {
		t.Fatalf("load created domain: %v", err)
	}
	if stored.FallbackInvalidURL != "https://example.com/404" || stored.FallbackExhaustedURL != "https://example.com/limit" {
		t.Fatalf("stored created fallbacks = %+v", stored)
	}

	// An unsafe fallback is rejected before anything is persisted.
	if _, err := svc.Create("bad-fb.example.com", "https", "", "", 0, DomainFallbackSettings{InvalidURL: "javascript:alert(1)"}); err == nil {
		t.Fatal("expected unsafe fallback to be rejected on create")
	}
	var n int64
	if err := db.Model(&model.Domain{}).Where("domain = ?", "bad-fb.example.com").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("invalid fallback created %d rows", n)
	}
}
