package pkg

import (
	"testing"
	"time"
)

func TestDetectOSAndBrowser(t *testing.T) {
	uas := []struct {
		name   string
		ua     string
		wantOS string
		wantBr string
	}{
		{
			name:   "iphone safari",
			ua:     "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
			wantOS: "ios", wantBr: "safari",
		},
		{
			name:   "wechat android webview",
			ua:     "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/131.0.0.0 Mobile Safari/537.36 MicroMessenger/8.0.50",
			wantOS: "android", wantBr: "wechat",
		},
		{
			name:   "windows chrome edge",
			ua:     "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0",
			wantOS: "windows", wantBr: "edge",
		},
		{
			name:   "macos firefox",
			ua:     "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7; rv:132.0) Gecko/20100101 Firefox/132.0",
			wantOS: "macos", wantBr: "firefox",
		},
		{
			name:   "harmonyos huawei browser",
			ua:     "Mozilla/5.0 (Phone; OpenHarmony 5.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/114.0.0.0 Safari/537.36 ArkWeb/4.1.6.1 Mobile",
			wantOS: "harmonyos", wantBr: "chrome",
		},
		{
			name:   "weibo in-app",
			ua:     "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Weibo (iPhone; iOS 18.0)",
			wantOS: "ios", wantBr: "weibo",
		},
		{
			name:   "empty",
			ua:     "",
			wantOS: "other", wantBr: "other",
		},
	}
	for _, tc := range uas {
		if got := DetectOS(tc.ua); got != tc.wantOS {
			t.Errorf("%s: DetectOS = %q, want %q", tc.name, got, tc.wantOS)
		}
		if got := DetectBrowser(tc.ua); got != tc.wantBr {
			t.Errorf("%s: DetectBrowser = %q, want %q", tc.name, got, tc.wantBr)
		}
	}
}

func TestMatchReferer(t *testing.T) {
	cases := []struct {
		ref      string
		patterns []string
		want     bool
	}{
		{"https://www.baidu.com/s?wd=demo", []string{"baidu.com"}, true},
		{"https://mp.weixin.qq.com/s/abc", []string{"weixin.qq.com"}, true},
		{"https://evilbaidu.com/", []string{"baidu.com"}, false},
		{"", []string{"baidu.com"}, false},
		{"https://news.ycombinator.com/item", []string{"*.ycombinator.com"}, true},
		{"https://google.com/", []string{"bing.com", "google.com"}, true},
	}
	for _, tc := range cases {
		if got := MatchReferer(tc.ref, tc.patterns); got != tc.want {
			t.Errorf("MatchReferer(%q, %v) = %v, want %v", tc.ref, tc.patterns, got, tc.want)
		}
	}
}

func TestEvaluateLinkRulesScheduleAndRegion(t *testing.T) {
	// Monday 2026-12-28 10:30 local time.
	now := time.Date(2026, 12, 28, 10, 30, 0, 0, time.Local)
	ctx := RedirectContext{
		UID:       "promo",
		UserAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 Version/18.1 Mobile/15E148 Safari/604.1",
		IP:        "1.2.3.4",
		Country:   "CN",
		Province:  "广东省",
		City:      "深圳市",
		Referer:   "https://mp.weixin.qq.com/s/abc",
		Now:       now,
	}
	rules := []LinkRuleSpec{
		{
			ID:       1,
			Priority: 10,
			Enabled:  true,
			Conditions: LinkRuleConditions{
				OS:         []string{"ios"},
				Browsers:   []string{"safari"},
				Weekdays:   []int{1, 2, 3, 4, 5},
				TimeRanges: []LinkRuleTimeRange{{Start: "09:00", End: "18:00"}},
				DateRange:  &LinkRuleDateRange{Start: "2026-12-01", End: "2026-12-31"},
				Referers:   []string{"weixin.qq.com"},
				Provinces:  []string{"广东"},
				Cities:     []string{"深圳"},
			},
			Action:    LinkRuleActionRedirect,
			TargetURL: "https://example.com/ios-shenzhen",
		},
	}
	target, id, ok := EvaluateLinkRules(rules, ctx)
	if !ok || id != 1 || target != "https://example.com/ios-shenzhen" {
		t.Fatalf("expected rule 1 match, got ok=%v id=%d target=%q", ok, id, target)
	}

	// Each negative variation must fall through to the default.
	negatives := []struct {
		name string
		mod  func(*RedirectContext)
	}{
		{"wrong weekday", func(c *RedirectContext) { c.Now = now.AddDate(0, 0, 1) }}, // Tuesday? 12-28 is Monday -> +1 Tuesday still in weekdays; use Sunday
		{"outside time", func(c *RedirectContext) { c.Now = time.Date(2026, 12, 28, 19, 0, 0, 0, time.Local) }},
		{"outside date", func(c *RedirectContext) { c.Now = time.Date(2027, 1, 5, 10, 30, 0, 0, time.Local) }},
		{"wrong province", func(c *RedirectContext) { c.Province = "浙江省" }},
		{"wrong browser", func(c *RedirectContext) {
			c.UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/131.0.0.0 Safari/537.36"
		}},
		{"wrong referer", func(c *RedirectContext) { c.Referer = "https://example.com/" }},
	}
	// Fix the first negative to a real Sunday.
	negatives[0].mod = func(c *RedirectContext) {
		c.Now = time.Date(2026, 12, 27, 10, 30, 0, 0, time.Local) // Sunday
	}
	for _, tc := range negatives {
		cp := ctx
		tc.mod(&cp)
		if _, _, matched := EvaluateLinkRules(rules, cp); matched {
			t.Errorf("%s: rule should not match", tc.name)
		}
	}

	// Overnight time window wraps across midnight.
	wrapRule := []LinkRuleSpec{{
		ID: 2, Priority: 10, Enabled: true,
		Conditions: LinkRuleConditions{TimeRanges: []LinkRuleTimeRange{{Start: "22:00", End: "06:00"}}},
		Action:     LinkRuleActionRedirect, TargetURL: "https://example.com/night",
	}}
	for _, tc := range []struct {
		hour, minute int
		want         bool
	}{
		{22, 0, true}, {23, 15, true}, {3, 0, true}, {5, 59, true}, {6, 0, true},
		{6, 1, false}, {12, 15, false}, {21, 59, false},
	} {
		c := RedirectContext{UID: "x", Now: time.Date(2026, 12, 28, tc.hour, tc.minute, 0, 0, time.Local)}
		_, _, matched := EvaluateLinkRules(wrapRule, c)
		if matched != tc.want {
			t.Errorf("wrap window %02d:%02d: matched=%v want %v", tc.hour, tc.minute, matched, tc.want)
		}
	}
}

func TestNormalizeLinkRuleSpecV131(t *testing.T) {
	spec := LinkRuleSpec{
		Priority: 10,
		Enabled:  true,
		Conditions: LinkRuleConditions{
			OS:         []string{" iOS ", "ios", "HarmonyOS"},
			Browsers:   []string{"WeChat", "wechat", "Safari"},
			Weekdays:   []int{5, 1, 5, 0},
			TimeRanges: []LinkRuleTimeRange{{Start: "09:00", End: "18:00"}, {Start: "09:00", End: "18:00"}},
			DateRange:  &LinkRuleDateRange{Start: "2026-01-01", End: ""},
			Referers:   []string{"https://mp.weixin.qq.com/s/x", "*.baidu.com"},
			Provinces:  []string{"广东省", "广东"},
			Cities:     []string{"深圳市"},
		},
		Action:    LinkRuleActionRedirect,
		TargetURL: "https://example.com/a",
	}
	clean, err := NormalizeLinkRuleSpec(spec)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	c := clean.Conditions
	if len(c.OS) != 2 || c.OS[0] != "ios" || c.OS[1] != "harmonyos" {
		t.Errorf("os = %v", c.OS)
	}
	if len(c.Browsers) != 2 || c.Browsers[0] != "wechat" || c.Browsers[1] != "safari" {
		t.Errorf("browsers = %v", c.Browsers)
	}
	if len(c.Weekdays) != 3 || c.Weekdays[0] != 0 || c.Weekdays[1] != 1 || c.Weekdays[2] != 5 {
		t.Errorf("weekdays = %v", c.Weekdays)
	}
	if len(c.TimeRanges) != 1 {
		t.Errorf("time ranges = %v", c.TimeRanges)
	}
	if c.DateRange == nil || c.DateRange.Start != "2026-01-01" || c.DateRange.End != "" {
		t.Errorf("date range = %+v", c.DateRange)
	}
	if len(c.Referers) != 2 || c.Referers[0] != "mp.weixin.qq.com" || c.Referers[1] != "baidu.com" {
		t.Errorf("referers = %v", c.Referers)
	}
	if len(c.Provinces) != 1 || c.Provinces[0] != "广东省" {
		t.Errorf("provinces = %v", c.Provinces)
	}

	bad := []LinkRuleSpec{
		{Conditions: LinkRuleConditions{OS: []string{"beos"}}, Action: "redirect", TargetURL: "https://example.com"},
		{Conditions: LinkRuleConditions{Browsers: []string{"netscape"}}, Action: "redirect", TargetURL: "https://example.com"},
		{Conditions: LinkRuleConditions{Weekdays: []int{7}}, Action: "redirect", TargetURL: "https://example.com"},
		{Conditions: LinkRuleConditions{TimeRanges: []LinkRuleTimeRange{{Start: "25:00", End: "10:00"}}}, Action: "redirect", TargetURL: "https://example.com"},
		{Conditions: LinkRuleConditions{TimeRanges: []LinkRuleTimeRange{{Start: "10:00", End: "10:00"}}}, Action: "redirect", TargetURL: "https://example.com"},
		{Conditions: LinkRuleConditions{DateRange: &LinkRuleDateRange{Start: "2026-13-01"}}, Action: "redirect", TargetURL: "https://example.com"},
		{Conditions: LinkRuleConditions{DateRange: &LinkRuleDateRange{Start: "2026-12-31", End: "2026-01-01"}}, Action: "redirect", TargetURL: "https://example.com"},
		{Conditions: LinkRuleConditions{Referers: []string{"not a host!"}}, Action: "redirect", TargetURL: "https://example.com"},
	}
	for i, sp := range bad {
		if _, err := NormalizeLinkRuleSpec(sp); err == nil {
			t.Errorf("bad spec %d should fail validation", i)
		}
	}
}

func TestParseRegion(t *testing.T) {
	reg := ParseRegion("中国|0|广东省|深圳市|电信")
	if reg.Country != "CN" || reg.Province != "广东省" || reg.City != "深圳市" {
		t.Errorf("unexpected region: %+v", reg)
	}
	reg = ParseRegion("美国|0|0|0|0")
	if reg.Country != "US" || reg.Province != "" || reg.City != "" {
		t.Errorf("unexpected overseas region: %+v", reg)
	}
	reg = ParseRegion("")
	if reg.Country != "" || reg.Province != "" || reg.City != "" {
		t.Errorf("empty region should be zero, got %+v", reg)
	}
}
