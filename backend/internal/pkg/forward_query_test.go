package pkg

import "testing"

func TestAppendForwardQuery(t *testing.T) {
	cases := []struct {
		name   string
		target string
		query  string
		want   string
	}{
		{"empty query keeps target", "https://example.com/a", "", "https://example.com/a"},
		{"adds to plain target", "https://example.com/a", "utm_source=wechat&x=1", "https://example.com/a?utm_source=wechat&x=1"},
		{"strips leading question mark", "https://example.com/a", "?utm_source=wx", "https://example.com/a?utm_source=wx"},
		{"merges with existing target query and keeps target precedence", "https://example.com/a?x=1&utm_source=target", "x=2&utm_source=visitor&y=3", "https://example.com/a?utm_source=target&x=1&y=3"},
		{"keeps fragment", "https://example.com/a?x=1#frag", "y=2", "https://example.com/a?x=1&y=2#frag"},
		{"repeated incoming values preserved", "https://example.com/a", "tag=a&tag=b", "https://example.com/a?tag=a&tag=b"},
		{"malformed target returned unchanged", "not a url", "a=1", "not a url"},
		{"relative target returned unchanged", "/local/path", "a=1", "/local/path"},
		{"malformed query returned unchanged", "https://example.com/a", "%zz=1", "https://example.com/a"},
		{"empty key ignored", "https://example.com/a", "=1", "https://example.com/a"},
	}
	for _, tc := range cases {
		if got := AppendForwardQuery(tc.target, tc.query); got != tc.want {
			t.Errorf("%s: AppendForwardQuery(%q, %q) = %q, want %q", tc.name, tc.target, tc.query, got, tc.want)
		}
	}
}
