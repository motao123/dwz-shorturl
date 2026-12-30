package service

import (
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"
)

type fakeReportStats struct{ ws uint64 }

func (f *fakeReportStats) WithWorkspace(id uint64) StatsService { return &fakeReportStats{ws: id} }
func (f *fakeReportStats) Overview() (*OverviewResult, error) {
	return &OverviewResult{TotalUrls: 4, TotalClicks: 40, TodayNew: 1, TodayClicks: 3}, nil
}
func (f *fakeReportStats) Trend(string, *time.Time, *time.Time) ([]TrendPoint, error) {
	return []TrendPoint{{Label: "2026-12-20", Clicks: 12, NewURLs: 2}}, nil
}
func (f *fakeReportStats) TopN(int, *time.Time, *time.Time) ([]model.ShortUrl, error) {
	return []model.ShortUrl{{UID: "abc123", Title: "<script>x</script>", Clicks: 9, ShortURL: "https://s.example/abc123"}}, nil
}
func (f *fakeReportStats) Recent(int) ([]model.ShortUrl, error) { return nil, nil }
func (f *fakeReportStats) LinkStats(uint64) (*LinkStatsResult, error) {
	return &LinkStatsResult{}, nil
}
func (f *fakeReportStats) Countries(int) ([]TrendPoint, error) {
	return []TrendPoint{{Label: "中国", Clicks: 7}}, nil
}
func (f *fakeReportStats) Provinces(int) ([]TrendPoint, error) { return nil, nil }
func (f *fakeReportStats) Cities(int) ([]TrendPoint, error)    { return nil, nil }
func (f *fakeReportStats) SharedLinkStats(string) (*SharedLinkStatsResult, error) {
	return nil, nil
}
func (f *fakeReportStats) ReferrerTypes(int) ([]TrendPoint, error) {
	return []TrendPoint{{Label: "direct", Clicks: 5}}, nil
}
func (f *fakeReportStats) UTMStats(*time.Time, *time.Time, int) (*UTMStatsResult, error) {
	return &UTMStatsResult{}, nil
}
func (f *fakeReportStats) Clicks(ClickFilter) ([]ClickRecord, int64, error) { return nil, 0, nil }

func TestParseReportRecipients(t *testing.T) {
	list, err := ParseReportRecipients("A@Example.com, b@example.com; a@example.com\n c@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0] != "a@example.com" || list[2] != "c@example.com" {
		t.Fatalf("unexpected list: %v", list)
	}
	tooMany := ""
	for i := 0; i < 11; i++ {
		tooMany += "u" + string(rune('a'+i)) + "@example.com,"
	}
	for _, bad := range []string{"", "not-an-email", "a@b.com, bad", tooMany} {
		if _, err := ParseReportRecipients(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestNextReportRun(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	// Sunday 2026-12-20 16:00 local
	now := time.Date(2026, 12, 20, 16, 0, 0, 0, loc)
	if got := NextReportRun("daily", now); !got.Equal(time.Date(2026, 12, 21, 9, 0, 0, 0, loc)) {
		t.Errorf("daily = %v", got)
	}
	if got := NextReportRun("weekly", now); !got.Equal(time.Date(2026, 12, 21, 9, 0, 0, 0, loc)) {
		t.Errorf("weekly should be next Monday 09:00, got %v", got)
	}
	if got := NextReportRun("monthly", now); !got.Equal(time.Date(2027, 1, 1, 9, 0, 0, 0, loc)) {
		t.Errorf("monthly = %v", got)
	}
	early := time.Date(2026, 12, 21, 8, 0, 0, 0, loc) // Monday before 09:00
	if got := NextReportRun("daily", early); !got.Equal(time.Date(2026, 12, 21, 9, 0, 0, 0, loc)) {
		t.Errorf("daily before 9am = %v", got)
	}
	if got := NextReportRun("weekly", early); !got.Equal(time.Date(2026, 12, 21, 9, 0, 0, 0, loc)) {
		t.Errorf("weekly Monday before 9am = %v", got)
	}
	if NormalizeReportFrequency("YEARLY") != "" || NormalizeReportFrequency(" Daily ") != "daily" {
		t.Errorf("frequency normalization failed")
	}
}

func TestBuildReportEmailEscapesAndScopes(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	subject, body, err := BuildReportEmail("周报<测试>", "weekly", 42, &fakeReportStats{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(subject, "周报") || !strings.Contains(subject, "#42") || !strings.Contains(subject, "2026-12-20") {
		t.Errorf("unexpected subject: %s", subject)
	}
	for _, want := range []string{"统计区间 2026-12-13 ~ 2026-12-20", "2026-12-20", "abc123", "中国", "direct"} {
		if !strings.Contains(body, want) {
			t.Errorf("report body missing %q", want)
		}
	}
	if strings.Contains(body, "<script>x</script>") {
		t.Errorf("report body must escape HTML in link titles")
	}
	if !strings.Contains(body, "&lt;script&gt;x&lt;/script&gt;") {
		t.Errorf("escaped title not found")
	}
}
