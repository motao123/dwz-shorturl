package service

import (
	"errors"
	"testing"

	"dwz-admin/internal/pkg"
)

// v1.27 custom short-code contract: 3-16 chars of [a-z0-9_-] starting with a
// letter or digit, minus the reserved top-level path names. The old rule only
// allowed 6-8 chars of [a-z0-5], which rejected ordinary slugs such as
// "promo" or "spring-sale" even though the admin form advertised 3-16 chars.
func TestValidateCustomCodeUnifiedRule(t *testing.T) {
	valid := []string{
		"abc", "abc123", "a0b1c2d3", "spring-sale", "2026_promo", "a-b_c9",
		"abcdefghijklmnop", // 16 chars, upper bound
		"promo", "my-link", "x1y", "abc-", "abc_",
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
		"ABC123", "Promo1", "-abc", "_abc", "abc def", "abc/def",
		"abc.def", "café", "abc?", "abc%20",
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
	for _, code := range []string{"admin-panel", "member2026", "site-map", "api-docs"} {
		if err := validateCustomCode(code); err != nil {
			t.Errorf("validateCustomCode(%q) = %v, want nil", code, err)
		}
	}
}

// The redirect gate is format-only: links created before v1.27 (or legacy
// custom codes that happen to be reserved names) must keep resolving.
func TestCustomCodePatternIsFormatOnlyForRedirects(t *testing.T) {
	for _, code := range []string{"abc123", "member", "assets", "spring-sale", "2026_promo", "abcdefghijklmnop"} {
		if !pkg.CustomCodePattern.MatchString(code) {
			t.Errorf("redirect format gate rejected %q", code)
		}
	}
	for _, code := range []string{"ab", "a", "ABCDEF", "abc/def", "abcdefghijklmnopq", "abc.def"} {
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
		"Bad!":                 "", // invalid char survives lowercase
	}
	for raw, want := range cases {
		if got := deriveForeignCustom(raw); got != want {
			t.Errorf("deriveForeignCustom(%q) = %q, want %q", raw, got, want)
		}
	}
}
