package handler

import (
	"testing"

	"dwz-admin/internal/pkg"
)

// A batch may contain several clicks on the same link; each one must be
// counted, otherwise short_urls.clicks drifts permanently below the number of
// click_logs rows.
func TestCountClicksPerURL(t *testing.T) {
	events := []ClickEvent{
		{ShortUrlID: 7},
		{ShortUrlID: 7},
		{ShortUrlID: 7},
		{ShortUrlID: 9},
		{ShortUrlID: 0, UID: "unresolved"}, // skipped
		{ShortUrlID: 9},
	}

	got := countClicksPerURL(events)

	if got[7] != 3 {
		t.Errorf("link 7: got %d clicks, want 3", got[7])
	}
	if got[9] != 2 {
		t.Errorf("link 9: got %d clicks, want 2", got[9])
	}
	if len(got) != 2 {
		t.Errorf("got %d entries, want 2 (unresolved events must be skipped)", len(got))
	}

	var total uint32
	for _, n := range got {
		total += n
	}
	if total != 5 {
		t.Errorf("total clicks %d, want 5", total)
	}
}

func TestCountClicksPerURLEmpty(t *testing.T) {
	if got := countClicksPerURL(nil); len(got) != 0 {
		t.Errorf("expected empty map, got %v", got)
	}
}

type stubAnalyticsPolicy struct {
	bots bool
	mode string
}

func (s stubAnalyticsPolicy) FilterBots() bool      { return s.bots }
func (s stubAnalyticsPolicy) IPStorageMode() string { return s.mode }

func TestClickQueueAnalyticsPolicyDefaultsAndOverride(t *testing.T) {
	q := &ClickQueue{}
	filterBots, mode := q.analyticsPolicy()
	if !filterBots || mode != pkg.IPStorageTruncate {
		t.Fatalf("default policy = (%v, %q), want (true, truncate)", filterBots, mode)
	}
	q.SetAnalyticsPolicy(stubAnalyticsPolicy{bots: false, mode: pkg.IPStorageNone})
	filterBots, mode = q.analyticsPolicy()
	if filterBots || mode != pkg.IPStorageNone {
		t.Fatalf("overridden policy = (%v, %q), want (false, none)", filterBots, mode)
	}
	// nil never clears a configured policy.
	q.SetAnalyticsPolicy(nil)
	if filterBots, mode = q.analyticsPolicy(); filterBots || mode != pkg.IPStorageNone {
		t.Fatalf("nil policy cleared configuration: (%v, %q)", filterBots, mode)
	}
}

func TestClickQueueStoredIPModes(t *testing.T) {
	q := &ClickQueue{}
	if got := q.storedIP("203.0.113.45", pkg.IPStorageTruncate); got != "203.0.113.0" {
		t.Errorf("truncate = %q, want 203.0.113.0", got)
	}
	if got := q.storedIP("203.0.113.45", pkg.IPStorageFull); got != "203.0.113.45" {
		t.Errorf("full = %q", got)
	}
	if got := q.storedIP("203.0.113.45", pkg.IPStorageNone); got != "" {
		t.Errorf("none = %q, want empty", got)
	}
	if got := q.storedIP("203.0.113.45", pkg.IPStorageHash); len(got) != 34 || got[:2] != "h:" {
		t.Errorf("hash = %q, want h:<32 hex>", got)
	}
}

func TestRedirectHandlerBotRequests(t *testing.T) {
	const botUA = "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
	const browserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

	h := &RedirectHandler{}
	if !h.isBotRequest(botUA) {
		t.Error("Googlebot must be treated as a bot with default policy")
	}
	if h.isBotRequest(browserUA) {
		t.Error("Chrome UA must not be treated as a bot")
	}
	h.SetAnalyticsPolicy(stubAnalyticsPolicy{bots: false, mode: pkg.IPStorageFull})
	if h.isBotRequest(botUA) {
		t.Error("filter disabled must let a bot UA through")
	}
}
