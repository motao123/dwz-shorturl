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

func newOGImageCleanupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:og_cleanup_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.OGImage{}, &model.ShortUrl{}, &model.BioPage{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

// TestCleanupOrphanOGImagesKeepsBioAvatars guards a data-loss regression:
// avatar uploads live in og_images but are referenced from
// bio_pages.avatar_url, not short_urls.og_image. The nightly orphan cleanup
// must not delete an avatar still used by a bio page.
func TestCleanupOrphanOGImagesKeepsBioAvatars(t *testing.T) {
	db := newOGImageCleanupTestDB(t)
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	cutoff := now.Add(-24 * time.Hour)

	const (
		linkToken = "aaaaaaaaaaaaaaaaaaaaaaaa"
		bioToken  = "bbbbbbbbbbbbbbbbbbbbbbbb"
		deadToken = "cccccccccccccccccccccccc"
		newToken  = "dddddddddddddddddddddddd"
	)
	for _, tc := range []struct {
		token   string
		created time.Time
	}{
		{linkToken, old},
		{bioToken, old},
		{deadToken, old},
		{newToken, now},
	} {
		img := model.OGImage{Token: tc.token, Mime: "image/png", SizeBytes: 3, Data: []byte("png"), CreatedAt: tc.created}
		if err := db.Create(&img).Error; err != nil {
			t.Fatalf("create image %s: %v", tc.token, err)
		}
	}
	link := model.ShortUrl{WorkspaceID: 1, UID: "ogtest", LongURL: "https://example.com/og", URLHash: "hash-ogtest", Status: 1, OGImage: "/public/og-images/" + linkToken}
	if err := db.Create(&link).Error; err != nil {
		t.Fatalf("create link: %v", err)
	}
	page := model.BioPage{WorkspaceID: 1, Slug: "avatar-owner", Title: "Avatar owner", AvatarURL: "/public/og-images/" + bioToken}
	if err := db.Create(&page).Error; err != nil {
		t.Fatalf("create bio page: %v", err)
	}

	removed, err := CleanupOrphanOGImages(db, cutoff, 100)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1 (only the unreferenced old image)", removed)
	}
	for token, want := range map[string]bool{
		linkToken: true, bioToken: true, newToken: true, deadToken: false,
	} {
		var count int64
		if err := db.Model(&model.OGImage{}).Where("token = ?", token).Count(&count).Error; err != nil {
			t.Fatalf("count %s: %v", token, err)
		}
		if got := count == 1; got != want {
			t.Errorf("token %s exists = %v, want %v", token, got, want)
		}
	}
}
