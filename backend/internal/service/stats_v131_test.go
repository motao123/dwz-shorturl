package service

import (
	"errors"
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

func newV131StatsDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:stats_v131_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.ShortUrl{}, &model.ClickLog{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func TestRegionStatsAndSharedLinkStats(t *testing.T) {
	db := newV131StatsDB(t)
	now := time.Now()
	mk := func(ws uint64, uid string, clicks int, province, city, country, ref, ua string) model.ShortUrl {
		rec := model.ShortUrl{
			WorkspaceID: ws, UID: uid, LongURL: "https://example.com/" + uid, URLHash: "hash-" + uid,
			Status: 1, Clicks: uint32(clicks), Title: "标题 " + uid,
		}
		if err := db.Create(&rec).Error; err != nil {
			t.Fatalf("create link: %v", err)
		}
		logs := make([]model.ClickLog, 0, clicks)
		for i := 0; i < clicks; i++ {
			logs = append(logs, model.ClickLog{
				ShortUrlID: rec.ID, IP: "203.0.113.9", UserAgent: ua, Referer: ref,
				Country: country, Province: province, City: city, IsBot: false, CreatedAt: now.Add(-time.Hour),
			})
		}
		// One bot click must never be counted.
		logs = append(logs, model.ClickLog{
			ShortUrlID: rec.ID, IP: "203.0.113.10", UserAgent: "Googlebot", Country: country,
			Province: province, City: city, IsBot: true, CreatedAt: now.Add(-time.Hour),
		})
		if err := db.Create(&logs).Error; err != nil {
			t.Fatalf("create click logs: %v", err)
		}
		return rec
	}
	linkA := mk(1, "linkA001", 3, "广东省", "深圳市", "CN", "https://chatgpt.com/", "Mozilla/5.0 (iPhone) Safari/604.1")
	mk(1, "linkB001", 2, "浙江省", "杭州市", "CN", "https://www.baidu.com/", "Mozilla/5.0 (Windows NT 10.0) Chrome/131 Safari/537.36")
	// Another workspace's click must never leak into workspace 1 aggregates.
	mk(2, "other001", 5, "四川省", "成都市", "CN", "", "Mozilla/5.0 (Macintosh) Firefox/132.0")
	linkA.PublicStatsToken = "0123456789abcdef0123456789abcdef"
	if err := db.Save(&linkA).Error; err != nil {
		t.Fatalf("save token: %v", err)
	}

	svc := NewStatsService(repository.NewShortUrlRepo(db), db).WithWorkspace(1)

	provinces, err := svc.Provinces(12)
	if err != nil {
		t.Fatalf("provinces: %v", err)
	}
	if len(provinces) != 2 || provinces[0].Label != "广东省" || provinces[0].Clicks != 3 || provinces[1].Label != "浙江省" {
		t.Fatalf("unexpected provinces: %+v", provinces)
	}
	cities, err := svc.Cities(12)
	if err != nil || len(cities) != 2 || cities[0].Label != "深圳市" || cities[0].Clicks != 3 {
		t.Fatalf("unexpected cities: %+v err=%v", cities, err)
	}

	ls, err := svc.LinkStats(linkA.ID)
	if err != nil {
		t.Fatalf("link stats: %v", err)
	}
	if len(ls.Provinces) != 1 || ls.Provinces[0].Label != "广东省" || len(ls.Cities) != 1 || ls.Cities[0].Label != "深圳市" {
		t.Fatalf("unexpected link region stats: %+v / %+v", ls.Provinces, ls.Cities)
	}
	if len(ls.ReferrerTypes) == 0 || ls.ReferrerTypes[0].Label != "AI 助手" {
		t.Fatalf("linkA referrer types should classify ChatGPT as AI 助手: %+v", ls.ReferrerTypes)
	}

	shared, err := svc.SharedLinkStats("0123456789ABCDEF0123456789abcdef")
	if err != nil {
		t.Fatalf("shared stats: %v", err)
	}
	if shared.UID != "linkA001" || shared.Title != "标题 linkA001" || shared.Total != 3 {
		t.Fatalf("unexpected shared stats: %+v", shared)
	}
	if len(shared.Provinces) != 1 || shared.Provinces[0].Label != "广东省" || len(shared.ReferrerTypes) == 0 {
		t.Fatalf("shared stats breakdown missing: %+v", shared)
	}
	if len(shared.Cities) != 1 || shared.Cities[0].Label != "深圳市" {
		t.Fatalf("shared cities missing: %+v", shared.Cities)
	}
	if shared.ShortURL == "" {
		t.Error("shared short_url should not be empty")
	}
	for _, p := range shared.Provinces {
		if p.Label == "四川省" {
			t.Fatal("shared stats leaked another workspace's clicks")
		}
	}

	badTokens := []string{"", "short", strings.Repeat("z", 32), strings.Repeat("a", 33)}
	for _, bad := range badTokens {
		if _, err := svc.SharedLinkStats(bad); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("SharedLinkStats(%q) err=%v, want ErrRecordNotFound", bad, err)
		}
	}
	// Revoking the token (disabling share) must stop resolving immediately.
	linkA.PublicStatsToken = ""
	if err := db.Save(&linkA).Error; err != nil {
		t.Fatalf("clear token: %v", err)
	}
	if _, err := svc.SharedLinkStats("0123456789abcdef0123456789abcdef"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("revoked token err=%v, want ErrRecordNotFound", err)
	}
}
