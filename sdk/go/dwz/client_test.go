package dwz

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func envelopeJSON(data interface{}) string {
	raw, _ := json.Marshal(map[string]interface{}{"code": 0, "msg": "success", "data": data})
	return string(raw)
}

func TestClientCreateGetListDelete(t *testing.T) {
	type call struct {
		method string
		path   string
		query  string
		key    string
		ver    string
		body   map[string]interface{}
	}
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]interface{}
		_ = json.Unmarshal(raw, &body)
		calls = append(calls, call{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("X-API-Key"), r.Header.Get("X-DWZ-API-Version"), body})
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/public/api/v1/short-urls":
			_, _ = io.WriteString(w, envelopeJSON(map[string]interface{}{
				"id": 7, "uid": "abc123", "short_url": "https://s.example/abc123", "long_url": "https://example.com/a",
			}))
		case r.Method == http.MethodGet && r.URL.Path == "/public/api/v1/short-urls/abc123":
			_, _ = io.WriteString(w, envelopeJSON(map[string]interface{}{"id": 7, "uid": "abc123", "clicks": 5}))
		case r.Method == http.MethodGet && r.URL.Path == "/public/api/v1/short-urls":
			_, _ = io.WriteString(w, envelopeJSON(map[string]interface{}{
				"list": []map[string]interface{}{{"uid": "abc123"}}, "total": 1, "page": 2, "per_page": 10,
			}))
		case r.Method == http.MethodDelete && r.URL.Path == "/public/api/v1/short-urls/abc123":
			_, _ = io.WriteString(w, envelopeJSON(map[string]interface{}{"deleted": true}))
		default:
			http.Error(w, "unexpected", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL+"/", " dwz_secret_key ")
	ctx := context.Background()

	created, err := c.CreateShortURL(ctx, CreateShortURLRequest{URL: "https://example.com/a", Custom: "abc123"})
	if err != nil {
		t.Fatalf("CreateShortURL: %v", err)
	}
	if created.UID != "abc123" || created.ShortURL != "https://s.example/abc123" || created.ID != 7 {
		t.Fatalf("unexpected created link: %+v", created)
	}
	if len(calls) != 1 || calls[0].key != "dwz_secret_key" || calls[0].body["url"] != "https://example.com/a" || calls[0].body["custom"] != "abc123" {
		t.Fatalf("unexpected first call: %+v", calls[0])
	}

	got, err := c.GetShortURL(ctx, "abc123")
	if err != nil || got.Clicks != 5 || got.UID != "abc123" {
		t.Fatalf("GetShortURL: %+v err=%v", got, err)
	}
	list, err := c.ListShortURLs(ctx, 2, 10)
	if err != nil || list.Total != 1 || len(list.List) != 1 || list.Page != 2 {
		t.Fatalf("ListShortURLs: %+v err=%v", list, err)
	}
	if calls[2].query != "page=2&per_page=10" {
		t.Errorf("list query = %q", calls[2].query)
	}
	if err := c.DeleteShortURL(ctx, "abc123"); err != nil {
		t.Fatalf("DeleteShortURL: %v", err)
	}
	for _, cl := range calls {
		if cl.ver != APIVersion {
			t.Errorf("X-DWZ-API-Version = %q, want %q", cl.ver, APIVersion)
		}
	}
}

func TestClientAnalyticsAndErrors(t *testing.T) {
	var lastPath, lastQuery, lastKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath, lastQuery, lastKey = r.URL.Path, r.URL.RawQuery, r.Header.Get("X-API-Key")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/public/api/v1/analytics/overview":
			_, _ = io.WriteString(w, envelopeJSON(map[string]interface{}{
				"total_urls": 3, "total_clicks": 42, "today_new": 1, "today_clicks": 6, "active_rate": 0.5,
			}))
		case "/public/api/v1/analytics/trend":
			_, _ = io.WriteString(w, envelopeJSON([]map[string]interface{}{{"label": "2026-12-20", "clicks": 6}}))
		case "/public/api/v1/analytics/top":
			_, _ = io.WriteString(w, envelopeJSON([]map[string]interface{}{{"id": 1, "uid": "abc123", "short_url": "https://s.example/abc123", "clicks": 6}}))
		case "/public/api/v1/analytics/countries":
			_, _ = io.WriteString(w, envelopeJSON([]map[string]interface{}{{"label": "CN", "clicks": 5}}))
		case "/public/api/v1/analytics/referrer-types":
			_, _ = io.WriteString(w, envelopeJSON([]map[string]interface{}{{"label": "直接访问", "clicks": 4}}))
		case "/public/api/v1/analytics/clicks":
			_, _ = io.WriteString(w, envelopeJSON(map[string]interface{}{
				"list":  []map[string]interface{}{{"id": 1, "short_url_id": 9, "uid": "abc123", "short_url": "https://s.example/abc123", "clicked_at": "2026-12-20T10:00:00Z", "ip": "203.0.113.0", "user_agent": "Chrome", "referer": "", "country": "CN"}},
				"total": 1, "page": 1, "per_page": 20,
			}))
		case "/public/api/v1/analytics/links/9":
			_, _ = io.WriteString(w, envelopeJSON(map[string]interface{}{"uid": "abc123", "total": 6, "trend": []map[string]interface{}{{"label": "d1", "clicks": 6}}}))
		case "/public/api/v1/short-urls/denied":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"code":40300,"msg":"forbidden scope","data":{"scope":"analytics.read"}}`)
		default:
			http.Error(w, "unexpected", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "dwz_key")
	ctx := context.Background()

	ov, err := c.AnalyticsOverview(ctx)
	if err != nil || ov.TotalClicks != 42 || ov.TotalURLs != 3 {
		t.Fatalf("overview: %+v err=%v", ov, err)
	}
	if lastPath != "/public/api/v1/analytics/overview" || lastKey != "dwz_key" {
		t.Errorf("path/key = %s / %s", lastPath, lastKey)
	}
	trend, err := c.AnalyticsTrend(ctx, "day", 7, "", "")
	if err != nil || len(trend) != 1 || trend[0].Clicks != 6 {
		t.Fatalf("trend: %+v err=%v", trend, err)
	}
	if lastQuery != "days=7&granularity=day" {
		t.Errorf("trend query = %q", lastQuery)
	}
	top, err := c.AnalyticsTop(ctx, 10)
	if err != nil || len(top) != 1 || top[0].UID != "abc123" || lastQuery != "limit=10" {
		t.Fatalf("top: %+v err=%v query=%s", top, err, lastQuery)
	}
	if countries, err := c.AnalyticsCountries(ctx, 5); err != nil || len(countries) != 1 || lastQuery != "limit=5" {
		t.Fatalf("countries: %+v err=%v", countries, err)
	}
	if refs, err := c.AnalyticsReferrerTypes(ctx, 8); err != nil || len(refs) != 1 || lastQuery != "limit=8" {
		t.Fatalf("referrers: %+v err=%v", refs, err)
	}
	stats, err := c.AnalyticsLink(ctx, 9)
	if err != nil || stats.Total != 6 || len(stats.Trend) != 1 || lastPath != "/public/api/v1/analytics/links/9" {
		t.Fatalf("link stats: %+v err=%v", stats, err)
	}

	clicks, err := c.AnalyticsClicks(ctx, ClicksQuery{UID: "abc123", DateFrom: "2026-12-01", DateTo: "2026-12-20", Page: 1, PerPage: 20})
	if err != nil || clicks.Total != 1 || len(clicks.List) != 1 || clicks.List[0].UID != "abc123" || clicks.List[0].Country != "CN" || clicks.PerPage != 20 {
		t.Fatalf("clicks: %+v err=%v", clicks, err)
	}
	if lastPath != "/public/api/v1/analytics/clicks" || lastQuery != "date_from=2026-12-01&date_to=2026-12-20&page=1&per_page=20&uid=abc123" {
		t.Errorf("clicks path/query = %s / %s", lastPath, lastQuery)
	}

	// Non-2xx responses surface as *APIError with code/status/message/data.
	_, err = c.GetShortURL(ctx, "denied")
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %v", err)
	}
	if apiErr.Status != http.StatusForbidden || apiErr.Code != 40300 || apiErr.Message != "forbidden scope" || len(apiErr.Data) == 0 {
		t.Errorf("unexpected APIError: %+v", apiErr)
	}
	if apiErr.Error() == "" || !contains(apiErr.Error(), "40300") {
		t.Errorf("error text = %q", apiErr.Error())
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
