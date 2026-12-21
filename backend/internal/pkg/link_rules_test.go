package pkg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRedirectRulesContract runs the shared dual-stack contract cases
// (tests/contracts/redirect_rules_cases.json). The PHP test suite loads the
// very same file and runs it against includes/link_rules.php, so any semantic
// drift between Go /r/:code and PHP do.php fails one side immediately.
func TestRedirectRulesContract(t *testing.T) {
	path := filepath.Join("..", "..", "..", "tests", "contracts", "redirect_rules_cases.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read contract cases: %v", err)
	}
	var doc struct {
		Version int `json:"version"`
		Cases   []struct {
			Name    string `json:"name"`
			Context struct {
				UID            string              `json:"uid"`
				UA             string              `json:"ua"`
				AcceptLanguage string              `json:"accept_language"`
				IP             string              `json:"ip"`
				Country        string              `json:"country"`
				Query          map[string][]string `json:"query"`
			} `json:"context"`
			Rules  []LinkRuleSpec `json:"rules"`
			Expect struct {
				Target  string `json:"target"`
				RuleID  uint64 `json:"rule_id"`
				Matched bool   `json:"matched"`
			} `json:"expect"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse contract cases: %v", err)
	}
	if len(doc.Cases) < 40 {
		t.Fatalf("contract file looks truncated: %d cases", len(doc.Cases))
	}
	for _, tc := range doc.Cases {
		ctx := RedirectContext{
			UID:            tc.Context.UID,
			UserAgent:      tc.Context.UA,
			AcceptLanguage: tc.Context.AcceptLanguage,
			IP:             tc.Context.IP,
			Country:        tc.Context.Country,
			Query:          tc.Context.Query,
		}
		target, ruleID, matched := EvaluateLinkRules(tc.Rules, ctx)
		if target != tc.Expect.Target || ruleID != tc.Expect.RuleID || matched != tc.Expect.Matched {
			t.Errorf("case %q: got (target=%q id=%d matched=%v), want (target=%q id=%d matched=%v)",
				tc.Name, target, ruleID, matched, tc.Expect.Target, tc.Expect.RuleID, tc.Expect.Matched)
		}
	}
}

func TestDetectDevice(t *testing.T) {
	cases := map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1": "mobile",
		"Mozilla/5.0 (iPad; CPU OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1":          "tablet",
		"Mozilla/5.0 (Linux; Android 14; Pixel Tablet) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36":                     "tablet",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36":                   "mobile",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36":                         "desktop",
		"": "desktop",
	}
	for ua, want := range cases {
		if got := DetectDevice(ua); got != want {
			t.Errorf("DetectDevice(%q) = %q, want %q", ua, got, want)
		}
	}
}

func TestMatchLanguageEdgeCases(t *testing.T) {
	if MatchLanguage("", nil) != true {
		t.Error("no language conditions must match")
	}
	if MatchLanguage("", []string{"zh"}) {
		t.Error("empty header must not match a language condition")
	}
	if !MatchLanguage("fr;q=0.5, zh-CN;q=0.9", []string{"zh"}) {
		t.Error("zh-CN should match zh even when not the first entry")
	}
	if MatchLanguage("zh-CN;q=0", []string{"zh"}) {
		t.Error("q=0 must be rejected")
	}
	if MatchLanguage("zh-CN;q=abc", []string{"zh"}) {
		t.Error("malformed q must be treated as unacceptable")
	}
	if !MatchLanguage("zh_CN", []string{"zh-cn"}) {
		t.Error("underscore tags normalise to dash")
	}
	if MatchLanguage("zhx", []string{"zh"}) {
		t.Error("prefix match requires a dash boundary")
	}
}

func TestMatchIPEdgeCases(t *testing.T) {
	if MatchIP("", []string{"0.0.0.0/0"}) {
		t.Error("empty IP must not match")
	}
	if !MatchIP("10.1.2.3", []string{"10.1.0.0/16"}) {
		t.Error("v4 CIDR hit")
	}
	if MatchIP("10.2.0.1", []string{"10.1.0.0/16"}) {
		t.Error("v4 CIDR miss")
	}
	if !MatchIP("2001:db8::1", []string{"2001:db8::/32"}) {
		t.Error("v6 CIDR hit")
	}
	if !MatchIP("::ffff:203.0.113.9", []string{"203.0.113.0/24"}) {
		t.Error("v4-mapped v6 must match v4 CIDR")
	}
	if !MatchIP("203.0.113.9", []string{"203.0.113.9"}) {
		t.Error("exact IP match")
	}
	if MatchIP("203.0.113.9", []string{"not-a-cidr", "203.0.113.10"}) {
		t.Error("bad entries must not match")
	}
}

func TestNormalizeLinkRuleSpec(t *testing.T) {
	spec, err := NormalizeLinkRuleSpec(LinkRuleSpec{
		Name:     "  移动端微信  ",
		Priority: 10,
		Enabled:  true,
		Conditions: LinkRuleConditions{
			Devices:   []string{"MOBILE", "mobile", " Tablet "},
			Languages: []string{"ZH_cn", "zh-cn", "en"},
			Countries: []string{"cn", " us "},
			IPs:       []string{"203.0.113.9", "203.0.113.0/24"},
			Query:     []LinkRuleQuery{{Key: " utm_source ", Op: " EQ ", Value: "wechat"}},
		},
		Action:    " REDIRECT ",
		TargetURL: "  https://example.com/m  ",
		Targets:   []LinkRuleTarget{{URL: "https://ignored.example.com", Weight: 5}},
	})
	if err != nil {
		t.Fatalf("valid rule rejected: %v", err)
	}
	if spec.Name != "移动端微信" || spec.Action != "redirect" || spec.TargetURL != "https://example.com/m" {
		t.Errorf("unexpected normalisation: %+v", spec)
	}
	if len(spec.Targets) != 0 {
		t.Errorf("redirect action must drop targets: %+v", spec.Targets)
	}
	if got := strings.Join(spec.Conditions.Devices, ","); got != "mobile,tablet" {
		t.Errorf("devices = %q", got)
	}
	if got := strings.Join(spec.Conditions.Languages, ","); got != "zh-cn,en" {
		t.Errorf("languages = %q", got)
	}
	if got := strings.Join(spec.Conditions.Countries, ","); got != "CN,US" {
		t.Errorf("countries = %q", got)
	}
	if got := strings.Join(spec.Conditions.IPs, ","); got != "203.0.113.9,203.0.113.0/24" {
		t.Errorf("ips = %q", got)
	}
	if q := spec.Conditions.Query[0]; q.Key != "utm_source" || q.Op != "eq" || q.Value != "wechat" {
		t.Errorf("query = %+v", q)
	}

	// A/B normalisation clears target_url and keeps trims/weights.
	ab, err := NormalizeLinkRuleSpec(LinkRuleSpec{
		Priority: 5, Enabled: true, Action: "ab",
		TargetURL: "https://example.com/ignored",
		Targets:   []LinkRuleTarget{{URL: " https://example.com/a ", Weight: 30}, {URL: "https://example.com/b", Weight: 70}},
	})
	if err != nil {
		t.Fatalf("valid ab rule rejected: %v", err)
	}
	if ab.TargetURL != "" || len(ab.Targets) != 2 || ab.Targets[0].URL != "https://example.com/a" {
		t.Errorf("unexpected ab normalisation: %+v", ab)
	}
}

func TestNormalizeLinkRuleSpecRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		spec LinkRuleSpec
		want string
	}{
		{"long name", LinkRuleSpec{Name: strings.Repeat("规", 101), Action: "redirect", TargetURL: "https://example.com"}, "规则名称"},
		{"priority high", LinkRuleSpec{Priority: 1001, Action: "redirect", TargetURL: "https://example.com"}, "优先级"},
		{"priority negative", LinkRuleSpec{Priority: -1, Action: "redirect", TargetURL: "https://example.com"}, "优先级"},
		{"bad device", LinkRuleSpec{Conditions: LinkRuleConditions{Devices: []string{"watch"}}, Action: "redirect", TargetURL: "https://example.com"}, "设备类型"},
		{"bad language", LinkRuleSpec{Conditions: LinkRuleConditions{Languages: []string{"zh-CN-extra-long"}}, Action: "redirect", TargetURL: "https://example.com"}, "语言代码"},
		{"bad country", LinkRuleSpec{Conditions: LinkRuleConditions{Countries: []string{"CHN"}}, Action: "redirect", TargetURL: "https://example.com"}, "国家"},
		{"bad ip", LinkRuleSpec{Conditions: LinkRuleConditions{IPs: []string{"999.1.1.1"}}, Action: "redirect", TargetURL: "https://example.com"}, "IP 地址"},
		{"bad cidr", LinkRuleSpec{Conditions: LinkRuleConditions{IPs: []string{"10.0.0.0/33"}}, Action: "redirect", TargetURL: "https://example.com"}, "IP 网段"},
		{"empty query key", LinkRuleSpec{Conditions: LinkRuleConditions{Query: []LinkRuleQuery{{Key: "a b", Op: "eq", Value: "x"}}}, Action: "redirect", TargetURL: "https://example.com"}, "查询参数名"},
		{"bad query op", LinkRuleSpec{Conditions: LinkRuleConditions{Query: []LinkRuleQuery{{Key: "a", Op: "regex", Value: "x"}}}, Action: "redirect", TargetURL: "https://example.com"}, "操作符"},
		{"present with value", LinkRuleSpec{Conditions: LinkRuleConditions{Query: []LinkRuleQuery{{Key: "a", Op: "present", Value: "x"}}}, Action: "redirect", TargetURL: "https://example.com"}, "不需要匹配值"},
		{"long query value", LinkRuleSpec{Conditions: LinkRuleConditions{Query: []LinkRuleQuery{{Key: "a", Op: "eq", Value: strings.Repeat("x", 513)}}}, Action: "redirect", TargetURL: "https://example.com"}, "512"},
		{"missing target", LinkRuleSpec{Action: "redirect"}, "目标地址"},
		{"long target", LinkRuleSpec{Action: "redirect", TargetURL: "https://example.com/" + strings.Repeat("x", 2048)}, "2048"},
		{"unknown action", LinkRuleSpec{Action: "proxy", TargetURL: "https://example.com"}, "规则动作"},
		{"ab no targets", LinkRuleSpec{Action: "ab"}, "至少需要一个目标"},
		{"ab empty url", LinkRuleSpec{Action: "ab", Targets: []LinkRuleTarget{{URL: " ", Weight: 1}}}, "不能为空"},
		{"ab bad weight", LinkRuleSpec{Action: "ab", Targets: []LinkRuleTarget{{URL: "https://example.com", Weight: 0}}}, "权重"},
		{"ab weight high", LinkRuleSpec{Action: "ab", Targets: []LinkRuleTarget{{URL: "https://example.com", Weight: 1001}}}, "权重"},
	}
	for _, tc := range cases {
		_, err := NormalizeLinkRuleSpec(tc.spec)
		if err == nil {
			t.Errorf("%s: expected rejection", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %q does not mention %q", tc.name, err.Error(), tc.want)
		}
	}

	// Too many rules / targets are rejected at the collection level.
	tooMany := make([]LinkRuleSpec, LinkRuleMaxRulesPerLink+1)
	for i := range tooMany {
		tooMany[i] = LinkRuleSpec{Enabled: true, Action: "redirect", TargetURL: "https://example.com"}
	}
	if _, err := ValidateLinkRules(tooMany); err == nil || !strings.Contains(err.Error(), "最多配置") {
		t.Errorf("too many rules should fail, got %v", err)
	}
	tooManyTargets := make([]LinkRuleTarget, LinkRuleMaxTargets+1)
	for i := range tooManyTargets {
		tooManyTargets[i] = LinkRuleTarget{URL: "https://example.com", Weight: 1}
	}
	if _, err := NormalizeLinkRuleSpec(LinkRuleSpec{Action: "ab", Targets: tooManyTargets}); err == nil {
		t.Error("too many A/B targets should fail")
	}

	// Error of a later rule carries the 1-based index.
	_, err := ValidateLinkRules([]LinkRuleSpec{
		{Enabled: true, Action: "redirect", TargetURL: "https://example.com"},
		{Enabled: true, Action: "redirect"},
	})
	if err == nil || !strings.Contains(err.Error(), "第 2 条规则") {
		t.Errorf("expected indexed error, got %v", err)
	}
}

func TestLinkRuleURLs(t *testing.T) {
	urls := LinkRuleURLs([]LinkRuleSpec{
		{Action: "redirect", TargetURL: " https://example.com/r "},
		{Action: "ab", Targets: []LinkRuleTarget{{URL: "https://example.com/a", Weight: 1}, {URL: "https://example.com/b", Weight: 1}}},
		{Action: "redirect", TargetURL: ""},
	})
	if len(urls) != 3 || urls[0] != "https://example.com/r" || urls[1] != "https://example.com/a" || urls[2] != "https://example.com/b" {
		t.Errorf("unexpected urls: %v", urls)
	}
}

// TestPickABTargetDeterministic pins the crc32(uid|ip) bucket formula.
// The HTTP integration suite only asserts "hits a configured A/B target and is
// sticky" because nginx overwrites X-Forwarded-For with the proxy-observed peer
// address (anti-spoofing); the exact deterministic mapping stays locked here.
func TestPickABTargetDeterministic(t *testing.T) {
	targets := []LinkRuleTarget{
		{URL: "https://example.com/a", Weight: 50},
		{URL: "https://example.com/b", Weight: 50},
	}
	cases := []struct {
		uid, ip, want string
	}{
		{"abc123", "203.0.113.5", "https://example.com/a"},      // bucket 14
		{"abtest0001", "203.0.113.45", "https://example.com/b"}, // bucket 71
		{"case0", "203.0.113.5", "https://example.com/b"},       // bucket 96
		{"case1", "203.0.113.5", "https://example.com/a"},       // bucket 9
	}
	for _, tc := range cases {
		got, ok := PickABTarget(targets, tc.uid, tc.ip)
		if !ok || got != tc.want {
			t.Errorf("PickABTarget(%q, %q) = (%q, %v), want (%q, true)", tc.uid, tc.ip, got, ok, tc.want)
		}
	}
	// Sticky: the same visitor always lands on the same target.
	if again, ok := PickABTarget(targets, "abc123", "203.0.113.5"); !ok || again != "https://example.com/a" {
		t.Errorf("PickABTarget not sticky: (%q, %v)", again, ok)
	}
	// Weighted: empty URLs and zero weights are skipped; weights shift buckets.
	weighted := []LinkRuleTarget{
		{URL: "", Weight: 100},
		{URL: "https://example.com/x", Weight: 30},
		{URL: "https://example.com/y", Weight: 70},
	}
	if got, ok := PickABTarget(weighted, "abc123", "203.0.113.5"); !ok || got != "https://example.com/x" {
		t.Errorf("weighted PickABTarget = (%q, %v), want x", got, ok)
	}
	if got, ok := PickABTarget(weighted, "case0", "203.0.113.5"); !ok || got != "https://example.com/y" {
		t.Errorf("weighted PickABTarget(case0) = (%q, %v), want y", got, ok)
	}
}

func TestPickABTargetDegenerate(t *testing.T) {
	if _, ok := PickABTarget(nil, "u", "1.1.1.1"); ok {
		t.Error("nil targets must not match")
	}
	if _, ok := PickABTarget([]LinkRuleTarget{{URL: "", Weight: 10}, {URL: "https://example.com", Weight: 0}}, "u", "1.1.1.1"); ok {
		t.Error("no positive weighted target must not match")
	}
}
