package pkg

import (
	"net/url"
	"strings"
	"testing"
)

func TestNewClickID(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		id, err := NewClickID()
		if err != nil {
			t.Fatalf("NewClickID: %v", err)
		}
		if len(id) != 24 {
			t.Errorf("click id length = %d, want 24 (%q)", len(id), id)
		}
		for _, r := range id {
			if (r < 'a' || r > 'f') && (r < '0' || r > '9') {
				t.Errorf("click id %q contains non-lowercase-hex character %q", id, r)
			}
		}
		if seen[id] {
			t.Errorf("duplicate click id generated: %q", id)
		}
		seen[id] = true
	}
}

func TestAppendTrackingParam(t *testing.T) {
	cases := []struct {
		name, target, key, value, want string
	}{
		{"no query", "https://example.com/page", "dwz_cid", "abc123", "https://example.com/page?dwz_cid=abc123"},
		{"preserve existing params", "https://example.com/page?a=1&b=two", "dwz_cid", "abc123", "https://example.com/page?a=1&b=two&dwz_cid=abc123"},
		{"replace same key", "https://example.com/page?dwz_cid=old&a=1", "dwz_cid", "new", "https://example.com/page?a=1&dwz_cid=new"},
		{"preserve fragment", "https://example.com/page?b=1#section", "dwz_cid", "abc123", "https://example.com/page?b=1&dwz_cid=abc123#section"},
		{"port preserved", "https://example.com:8443/p?x=1", "dwz_cid", "z", "https://example.com:8443/p?dwz_cid=z&x=1"},
		{"malformed target unchanged", "//example.com/page", "dwz_cid", "z", "//example.com/page"},
		{"non-http unchanged", "ftp://example.com/page", "dwz_cid", "z", "ftp://example.com/page"},
		{"empty target unchanged", "", "dwz_cid", "z", ""},
		{"empty key unchanged", "https://example.com/page", "", "z", "https://example.com/page"},
		{"unparseable unchanged", "https://exa mple.com/%zz", "dwz_cid", "z", "https://exa mple.com/%zz"},
	}
	for _, tc := range cases {
		if got := AppendTrackingParam(tc.target, tc.key, tc.value); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	// The generated URL must round-trip with both old and new params readable.
	got := AppendTrackingParam("https://example.com/path?a=1&a=2", "dwz_cid", "deadbeef")
	u, err := url.Parse(got)
	if err != nil {
		t.Fatalf("parse result: %v", err)
	}
	q := u.Query()
	if q.Get("dwz_cid") != "deadbeef" || len(q["a"]) != 2 {
		t.Errorf("query lost params: %v", q)
	}
	if !strings.HasPrefix(got, "https://example.com/path?") {
		t.Errorf("path changed: %q", got)
	}
}
