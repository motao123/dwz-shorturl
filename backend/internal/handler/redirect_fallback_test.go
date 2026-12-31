package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"dwz-admin/internal/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type fallbackFakeResolver struct {
	rec *model.ShortUrl
	err error
}

func (f *fallbackFakeResolver) ResolveByUID(uid string) (*model.ShortUrl, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.rec == nil {
		return nil, errors.New("short url not found")
	}
	return f.rec, nil
}

func newFallbackDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newV121TestDB(t)
	if err := db.AutoMigrate(&model.Domain{}); err != nil {
		t.Fatalf("automigrate domain: %v", err)
	}
	return db
}

func seedFallbackDomain(t *testing.T, db *gorm.DB, domain, invalid, expired, exhausted string) model.Domain {
	t.Helper()
	row := model.Domain{
		WorkspaceID: 1, Domain: domain, Scheme: "https", Name: "fallback test", Status: 1, Priority: 10,
		FallbackInvalidURL: invalid, FallbackExpiredURL: expired, FallbackExhaustedURL: exhausted,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed domain: %v", err)
	}
	return row
}

func fallbackRedirect(t *testing.T, h *RedirectHandler, host, path string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/r/*code", h.Redirect)
	req := httptest.NewRequest(http.MethodGet, "http://"+host+path, nil)
	req.Host = host
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0) Chrome/120 Safari/537.36")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestFallbackUnknownCodeUsesHostConfig(t *testing.T) {
	db := newFallbackDB(t)
	seedFallbackDomain(t, db, "fallback.example.com", "https://example.com/invalid", "https://example.com/expired", "https://example.com/exhausted")
	h := &RedirectHandler{svc: &fallbackFakeResolver{}, db: db, clickQueue: &ClickQueue{ch: make(chan ClickEvent, 8)}}

	// No fallback configured for this host → historical 404 error page.
	w := fallbackRedirect(t, h, "other.example.com", "/r/missing123")
	if w.Code != http.StatusNotFound {
		t.Fatalf("other host status = %d, want 404", w.Code)
	}
	// Configured host → 302 to invalid fallback, no click recorded.
	w = fallbackRedirect(t, h, "fallback.example.com", "/r/missing123")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "https://example.com/invalid" {
		t.Fatalf("fallback status=%d loc=%q body=%s", w.Code, w.Header().Get("Location"), w.Body.String()[:120])
	}
	if len(h.clickQueue.ch) != 0 {
		t.Fatalf("fallback redirect must not enqueue clicks, pending=%d", len(h.clickQueue.ch))
	}
	if w.Header().Get("Cache-Control") != "no-store, private, max-age=0" || w.Header().Get("X-Robots-Tag") != "noindex, nofollow" {
		t.Fatalf("fallback missing privacy headers: %v", w.Header())
	}
	// Host matching is case-insensitive and ignores the port.
	w = fallbackRedirect(t, h, "FALLBACK.EXAMPLE.COM:8088", "/r/missing123")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "https://example.com/invalid" {
		t.Fatalf("normalised host fallback status=%d loc=%q", w.Code, w.Header().Get("Location"))
	}
	// Malformed code paths also use the invalid fallback.
	w = fallbackRedirect(t, h, "fallback.example.com", "/r/ab")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "https://example.com/invalid" {
		t.Fatalf("malformed code fallback status=%d loc=%q", w.Code, w.Header().Get("Location"))
	}
}

func TestFallbackExpiredAndGates(t *testing.T) {
	db := newFallbackDB(t)
	seedFallbackDomain(t, db, "fallback.example.com", "https://example.com/invalid", "https://example.com/expired", "https://example.com/exhausted")

	// Expired error → expired fallback.
	h := &RedirectHandler{svc: &fallbackFakeResolver{err: errors.New("short url expired")}, db: db}
	w := fallbackRedirect(t, h, "fallback.example.com", "/r/expired01")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "https://example.com/expired" {
		t.Fatalf("expired fallback status=%d loc=%q", w.Code, w.Header().Get("Location"))
	}
	// Disabled / not-started / invalid-target keep their original gates and
	// never use any fallback, even though all three are configured.
	for _, tc := range []struct {
		err  string
		code int
	}{
		{"short url disabled", http.StatusGone},
		{"short url not started", http.StatusForbidden},
		{"short url invalid target", http.StatusGone},
	} {
		h := &RedirectHandler{svc: &fallbackFakeResolver{err: errors.New(tc.err)}, db: db}
		w := fallbackRedirect(t, h, "fallback.example.com", "/r/gated123")
		if w.Code != tc.code {
			t.Fatalf("%q status=%d, want %d", tc.err, w.Code, tc.code)
		}
	}
	// Defensive expiry check on a returned record (cache/stale snapshot).
	past := time.Now().Add(-time.Hour)
	rec := &model.ShortUrl{ID: 1, UID: "expired02", Status: 1, ExpireAt: &past, LongURL: "https://example.com/landing"}
	h = &RedirectHandler{svc: &fallbackFakeResolver{rec: rec}, db: db}
	w = fallbackRedirect(t, h, "fallback.example.com", "/r/expired02")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "https://example.com/expired" {
		t.Fatalf("defensive expiry fallback status=%d loc=%q", w.Code, w.Header().Get("Location"))
	}
	// Disabled record (Status=0) keeps 404, even with fallbacks configured.
	disabled := &model.ShortUrl{ID: 2, UID: "disabled1", Status: 0, LongURL: "https://example.com/landing"}
	h = &RedirectHandler{svc: &fallbackFakeResolver{rec: disabled}, db: db}
	w = fallbackRedirect(t, h, "fallback.example.com", "/r/disabled1")
	if w.Code != http.StatusNotFound || w.Header().Get("Location") != "" {
		t.Fatalf("disabled link status=%d loc=%q, want 404 without fallback", w.Code, w.Header().Get("Location"))
	}
}

func TestFallbackExhaustedUsesLinkDomainAndHost(t *testing.T) {
	db := newFallbackDB(t)
	bound := seedFallbackDomain(t, db, "bound.example.com", "", "", "https://example.com/bound-exhausted")
	seedFallbackDomain(t, db, "host.example.com", "", "", "https://example.com/host-exhausted")
	one := uint32(1)
	// Capped link already at its visit limit and bound to domain 1.
	link := model.ShortUrl{WorkspaceID: 1, UID: "exhaust1", LongURL: "https://example.com/target", URLHash: "hash-exhaust1", Status: 1, MaxVisits: &one, VisitCount: 1, DomainID: &bound.ID}
	if err := db.Create(&link).Error; err != nil {
		t.Fatalf("seed capped link: %v", err)
	}
	h := &RedirectHandler{svc: &fallbackFakeResolver{rec: &link}, db: db, clickQueue: &ClickQueue{ch: make(chan ClickEvent, 8)}}
	// Request host differs, but the link's own domain config takes precedence.
	w := fallbackRedirect(t, h, "host.example.com", "/r/exhaust1")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "https://example.com/bound-exhausted" {
		t.Fatalf("bound-domain exhausted fallback status=%d loc=%q", w.Code, w.Header().Get("Location"))
	}
	if len(h.clickQueue.ch) != 0 {
		t.Fatalf("exhausted fallback must not enqueue clicks, pending=%d", len(h.clickQueue.ch))
	}
	var after model.ShortUrl
	if err := db.First(&after, link.ID).Error; err != nil || after.VisitCount != 1 {
		t.Fatalf("exhausted fallback changed visit_count: %d err=%v", after.VisitCount, err)
	}

	// Unbound link (DomainID nil) uses the request host config.
	unbound := model.ShortUrl{WorkspaceID: 1, UID: "exhaust2", LongURL: "https://example.com/target2", URLHash: "hash-exhaust2", Status: 1, MaxVisits: &one, VisitCount: 1}
	if err := db.Create(&unbound).Error; err != nil {
		t.Fatalf("seed unbound capped link: %v", err)
	}
	h = &RedirectHandler{svc: &fallbackFakeResolver{rec: &unbound}, db: db}
	w = fallbackRedirect(t, h, "host.example.com", "/r/exhaust2")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "https://example.com/host-exhausted" {
		t.Fatalf("host exhausted fallback status=%d loc=%q", w.Code, w.Header().Get("Location"))
	}
	// Without any fallback on that host, exhausted keeps 410.
	w = fallbackRedirect(t, h, "no-config.example.com", "/r/exhaust2")
	if w.Code != http.StatusGone || w.Header().Get("Location") != "" {
		t.Fatalf("no-config exhausted status=%d loc=%q, want 410", w.Code, w.Header().Get("Location"))
	}
}

func TestFallbackOffAndInvalidStoredTarget(t *testing.T) {
	db := newFallbackDB(t)
	// Domain exists but fallbacks are all empty (default closed).
	seedFallbackDomain(t, db, "empty.example.com", "", "", "")
	h := &RedirectHandler{svc: &fallbackFakeResolver{err: errors.New("short url expired")}, db: db}
	if w := fallbackRedirect(t, h, "empty.example.com", "/r/expired03"); w.Code != http.StatusGone {
		t.Fatalf("default closed expired status=%d, want 410", w.Code)
	}
	h.svc = &fallbackFakeResolver{}
	if w := fallbackRedirect(t, h, "empty.example.com", "/r/missing456"); w.Code != http.StatusNotFound {
		t.Fatalf("default closed missing status=%d, want 404", w.Code)
	}

	// A manually corrupted / legacy unsafe fallback is ignored at redirect time.
	seedFallbackDomain(t, db, "unsafe.example.com", "javascript:alert(1)", "data:text/html,x", "ftp://example.com/x")
	h = &RedirectHandler{svc: &fallbackFakeResolver{err: errors.New("short url expired")}, db: db}
	if w := fallbackRedirect(t, h, "unsafe.example.com", "/r/expired04"); w.Code != http.StatusGone || w.Header().Get("Location") != "" {
		t.Fatalf("unsafe fallback must be ignored, status=%d loc=%q", w.Code, w.Header().Get("Location"))
	}
	h.svc = &fallbackFakeResolver{}
	if w := fallbackRedirect(t, h, "unsafe.example.com", "/r/missing789"); w.Code != http.StatusNotFound || w.Header().Get("Location") != "" {
		t.Fatalf("unsafe invalid fallback must be ignored, status=%d loc=%q", w.Code, w.Header().Get("Location"))
	}

	// Nil DB preserves the historical behaviour for existing test fixtures.
	h = &RedirectHandler{svc: &fallbackFakeResolver{}}
	if w := fallbackRedirect(t, h, "fallback.example.com", "/r/missing000"); w.Code != http.StatusNotFound {
		t.Fatalf("nil DB missing status=%d, want 404", w.Code)
	}
}

func TestFallbackDoesNotAffectSuccessfulRedirect(t *testing.T) {
	db := newFallbackDB(t)
	seedFallbackDomain(t, db, "fallback.example.com", "https://example.com/invalid", "https://example.com/expired", "https://example.com/exhausted")
	rec := model.ShortUrl{ID: 1, UID: "normal001", Status: 1, LongURL: "https://example.com/landing"}
	h := &RedirectHandler{svc: &fallbackFakeResolver{rec: &rec}, db: db, clickQueue: &ClickQueue{ch: make(chan ClickEvent, 8)}}
	w := fallbackRedirect(t, h, "fallback.example.com", "/r/normal001")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "https://example.com/landing" {
		t.Fatalf("normal redirect status=%d loc=%q", w.Code, w.Header().Get("Location"))
	}
	if len(h.clickQueue.ch) != 1 {
		t.Fatalf("normal redirect must still enqueue one click, pending=%d", len(h.clickQueue.ch))
	}
}
