package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

type fakeForwardResolver struct {
	links map[string]*model.ShortUrl
}

func (f *fakeForwardResolver) ResolveByUID(uid string) (*model.ShortUrl, error) {
	if rec, ok := f.links[uid]; ok {
		return rec, nil
	}
	return nil, errors.New("short url not found")
}

// appendForwardPath keeps the target's own query/fragment and appends the
// captured path segments after the code.
func TestAppendForwardPath(t *testing.T) {
	cases := []struct{ target, extra, want string }{
		{"https://example.com", "/docs/guide", "https://example.com/docs/guide"},
		{"https://example.com/", "/docs", "https://example.com/docs"},
		{"https://example.com/base", "/docs", "https://example.com/base/docs"},
		{"https://example.com/base?x=1#frag", "/docs", "https://example.com/base/docs?x=1#frag"},
		{"https://example.com/", "", "https://example.com/"},
	}
	for _, tc := range cases {
		if got := appendForwardPath(tc.target, tc.extra); got != tc.want {
			t.Errorf("appendForwardPath(%q, %q) = %q, want %q", tc.target, tc.extra, got, tc.want)
		}
	}
}

// Exact multi-segment codes win over prefix forwarding; a single-segment link
// with forward_path captures the remaining path; without the flag the extra
// path is a 404.
func TestResolveWithForwardPath(t *testing.T) {
	h := &RedirectHandler{svc: &fakeForwardResolver{links: map[string]*model.ShortUrl{
		"abc123":     {UID: "abc123", LongURL: "https://example.com/a", ForwardPath: true, Status: 1},
		"promo":      {UID: "promo", LongURL: "https://example.com/p", ForwardPath: true, Status: 1},
		"promo/2026": {UID: "promo/2026", LongURL: "https://example.com/exact", ForwardPath: false, Status: 1},
		"plain123":   {UID: "plain123", LongURL: "https://example.com/plain", ForwardPath: false, Status: 1},
	}}}
	cases := []struct {
		code      string
		wantUID   string
		wantExtra string
		wantErr   bool
	}{
		{"abc123", "abc123", "", false},
		{"abc123/docs/guide", "abc123", "/docs/guide", false},
		{"abc123/docs/guide.html", "abc123", "/docs/guide.html", false}, // dots allowed in the extra path
		{"promo/2026", "promo/2026", "", false},                         // exact code wins
		{"promo/2026/07", "promo", "/2026/07", false},                   // exact missing -> prefix forwarding
		{"plain123/docs", "", "", true},                                 // prefix exists but forward_path is off
		{"zzz999/docs", "", "", true},                                   // nothing matches
	}
	for _, tc := range cases {
		rec, extra, err := h.resolveWithForwardPath(tc.code)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%q: expected error, got record %+v", tc.code, rec)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: unexpected error %v", tc.code, err)
			continue
		}
		if rec.UID != tc.wantUID || extra != tc.wantExtra {
			t.Errorf("%q: got uid=%q extra=%q, want uid=%q extra=%q", tc.code, rec.UID, extra, tc.wantUID, tc.wantExtra)
		}
	}
}

// End-to-end redirect through the wildcard route: /r/<code>/extra/path appends
// the extra path to the stored destination.
func TestRedirectForwardsExtraPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &RedirectHandler{svc: &fakeForwardResolver{links: map[string]*model.ShortUrl{
		"abc123": {UID: "abc123", LongURL: "https://example.com/a", ForwardPath: true, Status: 1},
	}}}
	h.clickQueue = &ClickQueue{ch: make(chan ClickEvent, 4)}
	r := gin.New()
	r.GET("/r/*code", h.Redirect)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/r/abc123/docs/guide?utm_source=x", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302, body=%s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Location"); got != "https://example.com/a/docs/guide" {
		t.Fatalf("Location = %q", got)
	}
	select {
	case ev := <-h.clickQueue.ch:
		if ev.UID != "abc123" {
			t.Errorf("click event uid = %q, want abc123", ev.UID)
		}
	default:
		t.Fatal("click event was not enqueued")
	}
}

// A multi-segment exact code resolves via the wildcard route as-is.
func TestRedirectMultiSegmentExact(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &RedirectHandler{svc: &fakeForwardResolver{links: map[string]*model.ShortUrl{
		"promo/2026": {UID: "promo/2026", LongURL: "https://example.com/promo", Status: 1},
	}}}
	h.clickQueue = &ClickQueue{ch: make(chan ClickEvent, 4)}
	r := gin.New()
	r.GET("/r/*code", h.Redirect)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/r/promo/2026", nil))
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302, body=%s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Location"); got != "https://example.com/promo" {
		t.Fatalf("Location = %q", got)
	}
}

func TestIsPlausibleCodePath(t *testing.T) {
	ok := []string{"abc123", "promo/2026", "abc123/docs/guide.html", "abc123/file.name?x=1"}
	for _, code := range ok {
		if !pkg.IsPlausibleCodePath(code) {
			t.Errorf("IsPlausibleCodePath(%q) = false, want true", code)
		}
	}
	bad := []string{"", "ab", "AB/def", "abcdefghijklmnopq/2026", "-abc/x", "a b/c", "/abc/def"}
	for _, code := range bad {
		if pkg.IsPlausibleCodePath(code) {
			t.Errorf("IsPlausibleCodePath(%q) = true, want false", code)
		}
	}
}

func TestUnlockCookieNameSanitisesSlash(t *testing.T) {
	if got := unlockCookieName("promo/2026"); got != "dwz_plink_promo~2026" {
		t.Errorf("unlockCookieName = %q", got)
	}
	if got := unlockCookieName("abc123"); got != "dwz_plink_abc123" {
		t.Errorf("unlockCookieName(single) = %q", got)
	}
	if !pkg.CustomCodePattern.MatchString("promo/2026") {
		t.Error("multi-segment pattern should match promo/2026")
	}
}
