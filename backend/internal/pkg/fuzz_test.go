package pkg

import (
	"encoding/json"
	"strings"
	"testing"
)

// Fuzz targets for the parsers that sit directly on untrusted input (route
// planning item 4.5: rule parsing and short-code handling had no fuzz
// coverage). `go test` runs every seed corpus entry, so these are also normal
// regression tests; `go test -fuzz=FuzzXxx -fuzztime=10s` explores further.

func FuzzCustomCodeValidation(f *testing.F) {
	for _, seed := range []string{
		"abc123", "a", "ab", "abc", "spring-sale", "2026_promo", "member", "admin",
		"abcdefghijklmnop", "abcdefghijklmnopq", "-abc", "_abc", "abc-", "ABC123",
		"abc_def-123", "a b c", "../../etc", "abc/def", "promo/2026", "abc/def/ghi",
		"abc/def/ghi/jkl", "ab/cdef", "admin/promo", "日本語", "",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, code string) {
		valid := IsValidCustomCode(code)
		format := CustomCodePattern.MatchString(code)
		if valid != (format && !IsReservedShortCode(code)) {
			t.Fatalf("IsValidCustomCode(%q)=%v inconsistent with format=%v reserved=%v", code, valid, format, IsReservedShortCode(code))
		}
		if valid {
			if len(code) < 3 || len(code) > MaxCustomCodeLength {
				t.Fatalf("valid code %q has length %d outside 3-%d", code, len(code), MaxCustomCodeLength)
			}
			if strings.Count(code, "/") > 2 {
				t.Fatalf("valid code %q has more than 3 segments", code)
			}
			if IsReservedShortCode(code) {
				t.Fatalf("reserved code %q reported valid", code)
			}
			// A valid code must survive the redirect format gate unchanged.
			if !CustomCodePattern.MatchString(code) {
				t.Fatalf("valid code %q rejected by format gate", code)
			}
		}
	})
}

func FuzzShortCodeGeneration(f *testing.F) {
	for _, seed := range []string{"", "https://example.com/a", "a", "\x00\xff", "中文", "x|1|abc"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		code := ShortURL(input)
		if len(code) != 6 {
			t.Fatalf("ShortURL(%q) length = %d, want 6", input, len(code))
		}
		for _, c := range []byte(code) {
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '5')) {
				t.Fatalf("ShortURL(%q)=%q contains %q outside a-z0-5", input, code, c)
			}
		}
		for _, n := range []int{-1, 0, 1, 6, 8, 32} {
			r := GenerateRandomCode(n)
			want := n
			if want <= 0 {
				want = 6
			}
			if len(r) != want {
				t.Fatalf("GenerateRandomCode(%d) length = %d, want %d", n, len(r), want)
			}
			for _, c := range []byte(r) {
				if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '5')) {
					t.Fatalf("GenerateRandomCode(%d)=%q contains %q outside a-z0-5", n, r, c)
				}
			}
		}
	})
}

func FuzzLinkRulesEvaluation(f *testing.F) {
	for _, seed := range []string{
		`[]`,
		`[{"priority":1,"action":"redirect","conditions":{"devices":["mobile"]},"target_url":"https://example.com/m"}]`,
		`[{"priority":1,"action":"ab","conditions":{"countries":["CN"]},"targets":[{"url":"https://a.test","weight":1},{"url":"https://b.test","weight":2}]}]`,
		`[{"action":"redirect","conditions":{"query":[{"key":"k","op":"present"}]},"target_url":"javascript:alert(1)"}]`,
		`[{"action":"redirect","conditions":{"ips":["10.0.0.0/8","::1"]},"target_url":"https://example.com/ip"}]`,
		`null`, `{"not":"an array"}`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		var specs []LinkRuleSpec
		if err := json.Unmarshal([]byte(raw), &specs); err != nil {
			return
		}
		normalized, err := ValidateLinkRules(specs)
		if err != nil {
			return
		}
		ctx := RedirectContext{
			UserAgent:      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)",
			AcceptLanguage: "en-US,en;q=0.9",
			Country:        "CN",
			IP:             "203.0.113.9",
			Query:          map[string][]string{"k": {"v"}},
			UID:            "abc123",
		}
		target, _, _ := EvaluateLinkRules(normalized, ctx)
		if target != "" && len(target) > linkRuleMaxURL*2 {
			// Sanity bound only: no panic, no runaway output.
			t.Fatalf("target unexpectedly large: %d bytes", len(target))
		}
		_ = LinkRuleURLs(normalized)
	})
}
