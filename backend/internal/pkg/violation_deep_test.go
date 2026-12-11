package pkg

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVisiblePageText(t *testing.T) {
	body := `<html><head><title>T</title><style>.a{color:red}</style></head>` +
		`<body><script>alert('博彩网站')</script><p>正常 &amp; 内容</p>` +
		`<div hidden>彩票</div><p>Hello   world</p></body></html>`
	text := VisiblePageText([]byte(body))
	for _, want := range []string{"正常 & 内容", "Hello world"} {
		if !strings.Contains(text, want) {
			t.Errorf("visible text missing %q: %q", want, text)
		}
	}
	// Script/style bodies are never visible to a visitor and must not create
	// false matches. CSS attributes like `hidden` are intentionally NOT parsed:
	// keyword-stuffed hidden divs are exactly what this scanner should catch.
	for _, hidden := range []string{"alert", "博彩网站"} {
		if strings.Contains(text, hidden) {
			t.Errorf("script/style content leaked into visible text: %q", text)
		}
	}
}

func TestScanPageBodyWithClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/clean":
			_, _ = w.Write([]byte(`<html><body><h1>Example News</h1></body></html>`))
		case "/dirty":
			_, _ = w.Write([]byte(`<html><body><h1>欢迎来到博彩平台</h1></body></html>`))
		case "/in-script-only":
			_, _ = w.Write([]byte(`<html><body><script>var x="博彩";</script><p>clean</p></body></html>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	for _, tc := range []struct {
		path    string
		matched bool
	}{
		{"/clean", false},
		{"/dirty", true},
		{"/in-script-only", false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			res, matched, err := ScanPageBodyWithClient(srv.URL+tc.path, []string{"博彩"}, srv.Client())
			if err != nil {
				t.Fatal(err)
			}
			if matched != tc.matched {
				t.Fatalf("matched = %v, want %v (keyword=%q, text=%q)", matched, tc.matched, res.Keyword, res.Text)
			}
			if matched && res.Keyword != "博彩" {
				t.Errorf("keyword = %q, want 博彩", res.Keyword)
			}
		})
	}
}

func TestScanPageBodyRejectsInvalidTarget(t *testing.T) {
	for _, raw := range []string{"", "not-a-url", "ftp://example.com/x", "http:///missing-host"} {
		if _, _, err := ScanPageBodyWithClient(raw, []string{"x"}, http.DefaultClient); err == nil {
			t.Errorf("expected error for %q", raw)
		}
	}
}
