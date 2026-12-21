package service

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newOverviewTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:overview_%d?mode=memory&cache=shared", time.Now().UnixNano())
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
	if err := db.AutoMigrate(&model.ShortUrl{}, &model.ClickLog{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func TestMemberOverviewRange_DayBucketsComparisonAndIsolation(t *testing.T) {
	db := newOverviewTestDB(t)
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	day := func(offset int) time.Time { return today.AddDate(0, 0, offset) }

	member7, member8 := uint64(7), uint64(8)
	mine := model.ShortUrl{MemberID: &member7, UID: "mineaa", URLHash: "hash-a", LongURL: "https://example.com/a", Title: "A", Status: 1, Clicks: 5}
	other := model.ShortUrl{MemberID: &member7, UID: "minebb", URLHash: "hash-b", LongURL: "https://example.com/b", Title: "B", Status: 1, Clicks: 3}
	stranger := model.ShortUrl{MemberID: &member8, UID: "otherc", URLHash: "hash-c", LongURL: "https://example.com/c", Title: "C", Status: 1, Clicks: 9}
	for _, row := range []*model.ShortUrl{&mine, &other, &stranger} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed link: %v", err)
		}
	}
	clicks := []model.ClickLog{
		// Selected range [today-5, today]: A on -1 and today, B on -2, plus a bot.
		{ShortUrlID: mine.ID, Referer: "https://www.google.com/search?q=x", UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/131.0 Safari/537.36", Country: "CN", CreatedAt: day(-1)},
		{ShortUrlID: mine.ID, Referer: "", UserAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0) AppleWebKit/605.1.15 Version/18.0 Mobile/15E148 Safari/604.1", Country: "US", CreatedAt: day(0)},
		{ShortUrlID: other.ID, Referer: "https://twitter.com/x", UserAgent: "Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/131.0 Mobile Safari/537.36", Country: "JP", CreatedAt: day(-2)},
		{ShortUrlID: mine.ID, UserAgent: "Googlebot/2.1", IsBot: true, Country: "DE", CreatedAt: day(-1)},
		// Previous equally long range [today-11, today-6]: two human clicks.
		{ShortUrlID: mine.ID, UserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/131.0 Safari/537.36", Country: "CN", CreatedAt: day(-6)},
		{ShortUrlID: other.ID, UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Firefox/130.0", Country: "CN", CreatedAt: day(-7)},
		// Another member's link in the selected range must never leak.
		{ShortUrlID: stranger.ID, UserAgent: "Mozilla/5.0 Chrome/131.0", Country: "FR", CreatedAt: day(-1)},
	}
	for i := range clicks {
		if err := db.Create(&clicks[i]).Error; err != nil {
			t.Fatalf("seed click: %v", err)
		}
	}
	svc := &memberApiService{db: db}
	from := day(-5).Format("2006-01-02")
	to := day(0).Format("2006-01-02")

	res, err := svc.OverviewRange(7, 30, from, to)
	if err != nil {
		t.Fatalf("OverviewRange: %v", err)
	}
	if res.Days != 6 || res.From != from || res.To != to {
		t.Fatalf("range mismatch: %+v", res)
	}
	if res.TotalLinks != 2 || res.TotalClicks != 8 || res.PeriodClicks != 3 || res.PreviousClicks != 2 {
		t.Fatalf("counts mismatch: links=%d total=%d period=%d prev=%d", res.TotalLinks, res.TotalClicks, res.PeriodClicks, res.PreviousClicks)
	}
	if res.ChangePercent == nil || *res.ChangePercent != 50 {
		t.Fatalf("change percent = %v, want 50", res.ChangePercent)
	}
	if len(res.Trend) != 6 {
		t.Fatalf("trend length = %d, want 6", len(res.Trend))
	}
	want := map[string]int64{day(-5).Format("2006-01-02"): 0, day(-4).Format("2006-01-02"): 0, day(-3).Format("2006-01-02"): 0, day(-2).Format("2006-01-02"): 1, day(-1).Format("2006-01-02"): 1, day(0).Format("2006-01-02"): 1}
	for _, p := range res.Trend {
		if want[p.Date] != p.Clicks {
			t.Errorf("trend[%s] = %d, want %d", p.Date, p.Clicks, want[p.Date])
		}
	}
	if len(res.Top) != 2 || res.Top[0].UID != "mineaa" || res.Top[0].Clicks != 2 || res.Top[1].UID != "minebb" || res.Top[1].Clicks != 1 {
		t.Fatalf("top mismatch: %+v", res.Top)
	}
	sum := func(items []MemberDevice) int64 {
		var n int64
		for _, it := range items {
			n += it.Count
		}
		return n
	}
	if sum(res.ReferrerTypes) != 3 || sum(res.Devices) != 3 || sum(res.Browsers) != 3 || sum(res.Countries) != 3 {
		t.Fatalf("breakdowns must contain only the 3 human clicks of this member: ref=%v dev=%v browser=%v country=%v",
			res.ReferrerTypes, res.Devices, res.Browsers, res.Countries)
	}
	country := map[string]int64{}
	for _, c := range res.Countries {
		country[c.Device] = c.Count
	}
	if country["CN"] != 1 || country["US"] != 1 || country["JP"] != 1 || country["DE"] != 0 || country["FR"] != 0 {
		t.Fatalf("country breakdown leaked bot/other member: %v", country)
	}
}

func TestMemberOverviewRange_PreviousZeroLeavesChangePercentNil(t *testing.T) {
	db := newOverviewTestDB(t)
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	member9 := uint64(9)
	link := model.ShortUrl{MemberID: &member9, UID: "onlyone", URLHash: "hash-x", LongURL: "https://example.com/x", Status: 1}
	if err := db.Create(&link).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ClickLog{ShortUrlID: link.ID, UserAgent: "Mozilla/5.0 Chrome/131.0", CreatedAt: today}).Error; err != nil {
		t.Fatal(err)
	}
	svc := &memberApiService{db: db}
	res, err := svc.Overview(9, 7)
	if err != nil {
		t.Fatal(err)
	}
	if res.Days != 7 || len(res.Trend) != 7 || res.PeriodClicks != 1 || res.PreviousClicks != 0 || res.ChangePercent != nil {
		t.Fatalf("unexpected 7d overview: %+v", res)
	}
	// Legacy unknown days value keeps the historical 7-day fallback.
	res, err = svc.Overview(9, 13)
	if err != nil || res.Days != 7 || len(res.Trend) != 7 {
		t.Fatalf("days=13 should fall back to 7: %+v err=%v", res, err)
	}
	// v1.26 supports days=90 as well.
	res, err = svc.Overview(9, 90)
	if err != nil || res.Days != 90 || len(res.Trend) != 90 {
		t.Fatalf("days=90 mismatch: days=%d len=%d err=%v", res.Days, len(res.Trend), err)
	}
	// Empty member still returns [] (not null) for every breakdown.
	empty, err := svc.Overview(12345, 30)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Trend == nil || empty.Top == nil || empty.ReferrerTypes == nil || empty.Devices == nil || empty.Browsers == nil || empty.Countries == nil {
		t.Fatal("empty overview returned nil slices")
	}
}

func TestParseMemberOverviewRange_Errors(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	cases := []struct {
		days     int
		from, to string
	}{
		{0, "2026-12-01", ""},
		{0, "", "2026-12-01"},
		{0, "2026/12/01", "2026-12-02"},
		{0, "2026-12-10", "2026-12-01"},
		{0, "2026-12-01", "2026-12-22"},
		{0, "2026-01-01", "2026-12-21"}, // 355 days ok? 2026 not leap: Jan1..Dec21 = 355; add 2025 for >366
		{0, "2024-01-01", "2026-01-02"},
	}
	for i, tc := range cases {
		_, _, err := parseMemberOverviewRange(tc.days, tc.from, tc.to, now)
		if tc.from == "2026-01-01" && tc.to == "2026-12-21" {
			if err != nil {
				t.Errorf("case %d (355 days) should be allowed: %v", i, err)
			}
			continue
		}
		if !errors.Is(err, ErrInvalidOverviewRange) {
			t.Errorf("case %d (%q..%q) error = %v, want ErrInvalidOverviewRange", i, tc.from, tc.to, err)
		}
	}
	// Exact 366-day window is accepted (2024 leap year: Jan 1 .. Dec 31).
	f, to, err := parseMemberOverviewRange(0, "2024-01-01", "2024-12-31", time.Date(2024, 12, 31, 8, 0, 0, 0, time.Local))
	if err != nil || f.Format("2006-01-02") != "2024-01-01" || to.Format("2006-01-02") != "2024-12-31" {
		t.Fatalf("366-day range should pass: %v %v %v", f, to, err)
	}
	if _, _, err := parseMemberOverviewRange(0, "2026-12-01", "2026-12-22", now); err == nil || !strings.Contains(err.Error(), "结束日期不能晚于今天") {
		t.Fatalf("future end error = %v", err)
	}
}
