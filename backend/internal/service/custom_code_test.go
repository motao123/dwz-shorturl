package service

import (
	"errors"
	"testing"

	"dwz-admin/internal/pkg"
)

// v1.28 custom short-code contract: 1-3 slash-separated segments of 3-16
// chars of [a-z0-9_-] starting with a letter or digit, minus the reserved
// top-level path names. v1.27 allowed only a single 3-16 char segment.
func TestValidateCustomCodeUnifiedRule(t *testing.T) {
	valid := []string{
		"abc", "abc123", "a0b1c2d3", "spring-sale", "2026_promo", "a-b_c9",
		"abcdefghijklmnop", // 16 chars, upper bound
		"promo", "my-link", "x1y", "abc-", "abc_",
		"promo/2026", "abc/def", "spring-sale/2026/launch", // multi-segment (v1.28)
		"abcdefghijklmnop/abcdefghijklmnop/abcdefghijklmnop", // 3x16 + 2 slashes = 50 chars, upper bound
	}
	for _, code := range valid {
		if err := validateCustomCode(code); err != nil {
			t.Errorf("validateCustomCode(%q) = %v, want nil", code, err)
		}
		if !pkg.IsValidCustomCode(code) {
			t.Errorf("pkg.IsValidCustomCode(%q) = false, want true", code)
		}
	}
	formatBad := []string{
		"", "a", "ab", "abcdefghijklmnopq", // too short / 17 chars
		"ABC123", "Promo1", "-abc", "_abc", "abc def",
		"abc.def", "café", "abc?", "abc%20", "/abc", "abc/", "abc//def",
		"ab/def", "abc/de", "/abc/def", "abc/def/", "abc/def/ghi/jkl", // 4 segments
		"abcdefghijklmnop/abcdefghijklmnop/abcdefghijklmnop/x",
	}
	for _, code := range formatBad {
		if err := validateCustomCode(code); !errors.Is(err, ErrCustomCodeFormat) {
			t.Errorf("validateCustomCode(%q) = %v, want ErrCustomCodeFormat", code, err)
		}
	}
	reserved := []string{
		"admin", "member", "api", "bio", "public", "scim", "assets", "site",
		"health", "metrics", "includes", "migrations", "logs", "backend",
		"frontend", "deploy", "docs", "ops", "media",
		// Multi-segment codes are checked on their first segment.
		"admin/promo", "member/2026", "assets/logo",
	}
	for _, code := range reserved {
		if err := validateCustomCode(code); !errors.Is(err, ErrCustomCodeReserved) {
			t.Errorf("validateCustomCode(%q) = %v, want ErrCustomCodeReserved", code, err)
		}
		if pkg.IsValidCustomCode(code) {
			t.Errorf("pkg.IsValidCustomCode(%q) = true for reserved name", code)
		}
	}
	// Prefix-matching reserved names stay usable: only the exact top-level
	// segment is shadowed by the app's own routes.
	for _, code := range []string{"admin-panel", "member2026", "site-map", "api-docs", "admin-panel/2026"} {
		if err := validateCustomCode(code); err != nil {
			t.Errorf("validateCustomCode(%q) = %v, want nil", code, err)
		}
	}
}

// The redirect gate is format-only: links created before v1.27 (or legacy
// custom codes that happen to be reserved names) must keep resolving.
func TestCustomCodePatternIsFormatOnlyForRedirects(t *testing.T) {
	for _, code := range []string{"abc123", "member", "assets", "spring-sale", "2026_promo", "abcdefghijklmnop", "promo/2026", "abc/def", "abc/def/ghi"} {
		if !pkg.CustomCodePattern.MatchString(code) {
			t.Errorf("redirect format gate rejected %q", code)
		}
	}
	for _, code := range []string{"ab", "a", "ABCDEF", "ab/cdef", "abc/de", "abc//def", "abc/def/ghi/jkl", "abcdefghijklmnopq", "abc.def"} {
		if pkg.CustomCodePattern.MatchString(code) {
			t.Errorf("redirect format gate accepted %q", code)
		}
	}
}

func TestDeriveForeignCustomRespectsUnifiedRule(t *testing.T) {
	cases := map[string]string{
		"spring-sale":          "spring-sale", // hyphen now allowed
		"promo":                "promo",       // 5 chars now allowed
		"abcdefghijklmnop":     "abcdefghijklmnop",
		"abcdefghijklmnopq":    "", // 17 chars rejected
		"ab":                   "", // too short
		"member":               "", // reserved path
		"https://s.test/my-01": "my-01",
		"Promo/2026":           "promo/2026", // multi-segment survives lowercase
		"admin/promo":          "",           // reserved first segment
		"Bad!":                 "",           // invalid char survives lowercase
	}
	for raw, want := range cases {
		if got := deriveForeignCustom(raw); got != want {
			t.Errorf("deriveForeignCustom(%q) = %q, want %q", raw, got, want)
		}
	}
}
