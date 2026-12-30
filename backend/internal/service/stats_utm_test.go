package service

import (
	"fmt"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newUTMStatsDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:stats_utm_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.ShortUrl{}, &model.ClickLog{}, &model.Conversion{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func TestUTMStatsAttribution(t *testing.T) {
	db := newUTMStatsDB(t)
	now := time.Now()
	mkLink := func(ws uint64, uid string) model.ShortUrl {
		rec := model.ShortUrl{WorkspaceID: ws, UID: uid, LongURL: "https://example.com/" + uid, URLHash: "utm-" + uid, Status: 1}
		if err := db.Create(&rec).Error; err != nil {
			t.Fatalf("create link: %v", err)
		}
		return rec
	}
	link1 := mkLink(1, "utm001")
	link2 := mkLink(1, "utm002")
	link3 := mkLink(2, "utm003")

	click := func(linkID uint64, clickID, source, medium, campaign, term, content string, bot bool, at time.Time) {
		rec := model.ClickLog{
			ShortUrlID: linkID, IP: "203.0.113.9", UserAgent: "Mozilla/5.0", IsBot: bot, CreatedAt: at,
			ClickID: clickID, UTMSource: source, UTMMedium: medium, UTMCampaign: campaign, UTMTerm: term, UTMContent: content,
		}
		if err := db.Create(&rec).Error; err != nil {
			t.Fatalf("create click: %v", err)
		}
	}
	// Workspace 1: 3 tagged clicks + 2 untagged clicks (within last 7 days).
	click(link1.ID, "aaaaaaaaaaaaaaaa", "wechat", "social", "spring", "short", "banner1", false, now.Add(-2*time.Hour))
	click(link1.ID, "bbbbbbbbbbbbbbbb", "wechat", "social", "spring", "short", "banner1", false, now.Add(-90*time.Minute))
	click(link1.ID, "cccccccccccccccc", "wechat", "social", "spring", "short", "banner1", false, now.Add(-80*time.Minute))
	click(link2.ID, "dddddddddddddddd", "", "", "", "", "", false, now.Add(-70*time.Minute))
	click(link2.ID, "eeeeeeeeeeeeeeee", "", "", "", "", "", false, now.Add(-60*time.Minute))
	// Excluded: bot click, old click outside the window, and another workspace.
	click(link1.ID, "ffffffffffffffff", "wechat", "social", "spring", "short", "banner1", true, now.Add(-30*time.Minute))
	click(link1.ID, "1111111111111111", "old-channel", "email", "old-campaign", "", "", false, now.Add(-40*24*time.Hour))
	click(link3.ID, "2222222222222222", "wechat", "social", "spring", "", "", false, now.Add(-30*time.Minute))

	conv := func(ws, linkID uint64, uid, clickID, name string, value float64, currency string, at time.Time) {
		rec := model.Conversion{
			WorkspaceID: ws, ShortURLID: linkID, UID: uid, ClickID: clickID, EventName: name,
			Value: value, Currency: currency, CreatedAt: at,
		}
		if err := db.Create(&rec).Error; err != nil {
			t.Fatalf("create conversion: %v", err)
		}
	}
	conv(1, link1.ID, link1.UID, "aaaaaaaaaaaaaaaa", "purchase", 100, "CNY", now.Add(-50*time.Minute))
	conv(1, link1.ID, link1.UID, "bbbbbbbbbbbbbbbb", "purchase", 50, "CNY", now.Add(-40*time.Minute))
	conv(1, link1.ID, link1.UID, "cccccccccccccccc", "purchase", 20, "USD", now.Add(-30*time.Minute))
	conv(1, link2.ID, link2.UID, "dddddddddddddddd", "purchase", 30, "CNY", now.Add(-20*time.Minute))
	// Excluded: another workspace, an old conversion outside the window, and a
	// conversion whose click_id does not match any human click.
	conv(2, link3.ID, link3.UID, "2222222222222222", "purchase", 999, "USD", now.Add(-20*time.Minute))
	conv(1, link1.ID, link1.UID, "1111111111111111", "purchase", 777, "CNY", now.Add(-40*24*time.Hour))
	conv(1, link1.ID, link1.UID, "9999999999999999", "purchase", 555, "CNY", now.Add(-20*time.Minute))

	svc := NewStatsService(repository.NewShortUrlRepo(db), db).WithWorkspace(1)
	from := now.Add(-7 * 24 * time.Hour)
	to := now.Add(time.Hour)
	got, err := svc.UTMStats(&from, &to, 10)
	if err != nil {
		t.Fatalf("UTMStats: %v", err)
	}
	if got.TotalClicks != 5 || got.TaggedClicks != 3 || got.UntaggedClicks != 2 {
		t.Fatalf("click totals = total:%d tagged:%d untagged:%d, want 5/3/2", got.TotalClicks, got.TaggedClicks, got.UntaggedClicks)
	}
	if got.TotalConversions != 4 {
		t.Fatalf("TotalConversions = %d, want 4", got.TotalConversions)
	}
	assertUTMRow(t, got.Sources, 0, "wechat", 3, 3, map[string]float64{"CNY": 150, "USD": 20})
	assertUTMRow(t, got.Sources, 1, "未标记", 2, 1, map[string]float64{"CNY": 30})
	assertUTMRow(t, got.Mediums, 0, "social", 3, 3, map[string]float64{"CNY": 150, "USD": 20})
	assertUTMRow(t, got.Campaigns, 0, "spring", 3, 3, map[string]float64{"CNY": 150, "USD": 20})
	assertUTMRow(t, got.Terms, 0, "short", 3, 3, map[string]float64{"CNY": 150, "USD": 20})
	assertUTMRow(t, got.Contents, 0, "banner1", 3, 3, map[string]float64{"CNY": 150, "USD": 20})

	// Limit is applied per dimension; clicks still rank first.
	limited, err := svc.UTMStats(&from, &to, 1)
	if err != nil {
		t.Fatalf("UTMStats limit: %v", err)
	}
	if len(limited.Sources) != 1 || limited.Sources[0].Label != "wechat" || len(limited.Campaigns) != 1 {
		t.Fatalf("limit did not apply per dimension: sources=%+v campaigns=%+v", limited.Sources, limited.Campaigns)
	}
	// With no date range, the old click/conversion are included under their own UTM.
	all, err := svc.UTMStats(nil, nil, 10)
	if err != nil {
		t.Fatalf("UTMStats all: %v", err)
	}
	if all.TotalClicks != 6 || all.TotalConversions != 5 {
		t.Fatalf("all-time totals = clicks:%d conversions:%d, want 6/5", all.TotalClicks, all.TotalConversions)
	}
	if len(all.Sources) != 3 || all.Sources[2].Label != "old-channel" || all.Sources[2].Clicks != 1 {
		t.Fatalf("all-time sources = %+v, want old-channel included as third row", all.Sources)
	}
}

func assertUTMRow(t *testing.T, rows []UTMStatRow, idx int, label string, clicks, conversions int64, values map[string]float64) {
	t.Helper()
	if len(rows) <= idx {
		t.Fatalf("missing row %d (%s) in %+v", idx, label, rows)
	}
	row := rows[idx]
	if row.Label != label || row.Clicks != clicks || row.Conversions != conversions {
		t.Fatalf("row %d = %+v, want label=%q clicks=%d conversions=%d", idx, row, label, clicks, conversions)
	}
	if len(values) == 0 {
		if len(row.Values) != 0 {
			t.Fatalf("row %s values = %v, want none", label, row.Values)
		}
		return
	}
	for currency, want := range values {
		if got := row.Values[currency]; got != want {
			t.Fatalf("row %s value[%s] = %v, want %v (all=%v)", label, currency, got, want, row.Values)
		}
	}
}
