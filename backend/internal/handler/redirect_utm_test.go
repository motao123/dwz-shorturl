package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"dwz-admin/internal/model"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

func redirectUTMEvent(t *testing.T, link model.ShortUrl, requestTarget string) (string, ClickEvent) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	h := &RedirectHandler{svc: &fakeForwardResolver{links: map[string]*model.ShortUrl{link.UID: &link}}}
	h.clickQueue = &ClickQueue{ch: make(chan ClickEvent, 4)}
	r := gin.New()
	r.GET("/r/*code", h.Redirect)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, requestTarget, nil))
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302, body=%s", w.Code, w.Body.String())
	}
	select {
	case ev := <-h.clickQueue.ch:
		return w.Header().Get("Location"), ev
	default:
		t.Fatal("click event was not enqueued")
		return "", ClickEvent{}
	}
}

func TestRedirectCapturesUTMFromFinalTarget(t *testing.T) {
	link := model.ShortUrl{
		UID: "utm12345", Status: 1,
		LongURL: "https://example.com/landing?utm_source=wechat&utm_medium=social&utm_campaign=spring%202026&utm_term=short&utm_content=bannerA",
	}
	loc, ev := redirectUTMEvent(t, link, "/r/utm12345")
	if loc != link.LongURL {
		t.Fatalf("Location = %q, want %q", loc, link.LongURL)
	}
	want := ClickEvent{UTMSource: "wechat", UTMMedium: "social", UTMCampaign: "spring 2026", UTMTerm: "short", UTMContent: "bannerA"}
	if ev.UTMSource != want.UTMSource || ev.UTMMedium != want.UTMMedium || ev.UTMCampaign != want.UTMCampaign ||
		ev.UTMTerm != want.UTMTerm || ev.UTMContent != want.UTMContent {
		t.Fatalf("captured UTM = (%q,%q,%q,%q,%q), want %+v", ev.UTMSource, ev.UTMMedium, ev.UTMCampaign, ev.UTMTerm, ev.UTMContent, want)
	}
}

// Visitor query params on the short URL are NOT UTM attribution unless the link
// has forward_query enabled and they actually become part of the final target.
func TestRedirectDoesNotCaptureVisitorUTMWithoutForwardQuery(t *testing.T) {
	link := model.ShortUrl{UID: "utm12345", Status: 1, LongURL: "https://example.com/landing"}
	loc, ev := redirectUTMEvent(t, link, "/r/utm12345?utm_source=visitor&utm_campaign=spoof")
	if loc != link.LongURL {
		t.Fatalf("Location = %q, want %q", loc, link.LongURL)
	}
	if ev.UTMSource != "" || ev.UTMCampaign != "" {
		t.Fatalf("visitor UTM must not be captured without forward_query: %+v", ev)
	}
}

func TestRedirectCapturesUTMAfterForwardQuery(t *testing.T) {
	link := model.ShortUrl{UID: "utm12345", Status: 1, LongURL: "https://example.com/landing?keep=1", ForwardQuery: true}
	loc, ev := redirectUTMEvent(t, link, "/r/utm12345?utm_source=wechat&utm_medium=social")
	parsed, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("invalid Location %q: %v", loc, err)
	}
	q := parsed.Query()
	if q.Get("utm_source") != "wechat" || q.Get("utm_medium") != "social" || q.Get("keep") != "1" {
		t.Fatalf("forwarded Location = %q", loc)
	}
	if ev.UTMSource != "wechat" || ev.UTMMedium != "social" || ev.UTMCampaign != "" {
		t.Fatalf("captured UTM after forward_query = %+v", ev)
	}
}

func TestClickQueuePersistCopiesUTM(t *testing.T) {
	db := newV121TestDB(t)
	link := model.ShortUrl{WorkspaceID: 1, UID: "utmq1234", LongURL: "https://example.com/?utm_source=wechat", URLHash: "hash-utmq", Status: 1}
	if err := db.Create(&link).Error; err != nil {
		t.Fatalf("create link: %v", err)
	}
	q := &ClickQueue{db: db, logger: zap.NewNop(), ch: make(chan ClickEvent, 4)}
	q.persist([]ClickEvent{{
		ShortUrlID: link.ID, WorkspaceID: 1, UID: link.UID, IP: "203.0.113.9",
		UserAgent: "Mozilla/5.0 (Windows NT 10.0) Chrome/131 Safari/537.36",
		UTMSource: "wechat", UTMMedium: "social", UTMCampaign: "spring", UTMTerm: "short", UTMContent: "bannerA",
	}})
	if q.Stats().Persisted != 1 {
		t.Fatalf("persisted = %d, want 1", q.Stats().Persisted)
	}
	var row model.ClickLog
	if err := db.Where("short_url_id = ?", link.ID).First(&row).Error; err != nil {
		t.Fatalf("load click log: %v", err)
	}
	if row.UTMSource != "wechat" || row.UTMMedium != "social" || row.UTMCampaign != "spring" || row.UTMTerm != "short" || row.UTMContent != "bannerA" {
		raw, _ := json.Marshal(row)
		t.Fatalf("persisted click log UTM = %s", raw)
	}
	var updated model.ShortUrl
	if err := db.First(&updated, link.ID).Error; err != nil || updated.Clicks != 1 {
		t.Fatalf("link clicks = %d, err=%v; want 1", updated.Clicks, err)
	}
}
