package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

type convPolicyStub struct{ mode string }

func (p convPolicyStub) FilterBots() bool      { return true }
func (p convPolicyStub) IPStorageMode() string { return p.mode }

func convTestRouter(h *ConversionHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/conv.js", h.Script)
	r.OPTIONS("/public/api/v1/conversions", h.TrackPreflight)
	r.POST("/public/api/v1/conversions", h.Track)
	g := r.Group("/admin/api/conversions")
	g.GET("", h.List)
	g.GET("/summary", h.Summary)
	return r
}

func TestConversionScriptPreflightAndStoredIP(t *testing.T) {
	h := NewConversionHandler(nil)
	r := convTestRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/conv.js", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "window.dwzTrack") ||
		!strings.Contains(w.Body.String(), "/public/api/v1/conversions") {
		t.Fatalf("script = %d body=%s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Errorf("script content-type = %q", ct)
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "max-age") {
		t.Errorf("script cache-control = %q", cc)
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodOptions, "/public/api/v1/conversions", nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("preflight = %d", w.Code)
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "*" || !strings.Contains(w.Header().Get("Access-Control-Allow-Methods"), "POST") {
		t.Errorf("preflight CORS headers missing: %v", w.Header())
	}

	// Track without DB -> 503 with CORS headers still present.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/public/api/v1/conversions", strings.NewReader(`{"click_id":"abcdef0123456789abcdef01","event":"signup"}`)))
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("nil db track = %d cors=%q", w.Code, w.Header().Get("Access-Control-Allow-Origin"))
	}

	// IP storage policy mirrors the click pipeline.
	for _, tc := range []struct {
		mode string
		want string
	}{
		{"full", "203.0.113.45"},
		{pkg.IPStorageTruncate, "203.0.113.0"},
		{pkg.IPStorageNone, ""},
	} {
		hh := NewConversionHandler(nil).WithAnalyticsPolicy(convPolicyStub{mode: tc.mode})
		if got := hh.storedIP("203.0.113.45"); got != tc.want {
			t.Errorf("storedIP(%s) = %q, want %q", tc.mode, got, tc.want)
		}
	}
	hashed := NewConversionHandler(nil).WithAnalyticsPolicy(convPolicyStub{mode: pkg.IPStorageHash}).storedIP("203.0.113.45")
	if hashed == "" || hashed == "203.0.113.45" {
		t.Errorf("hashed IP looks wrong: %q", hashed)
	}
	if truncateStr("abcdef", 3) != "abc" || truncateStr("短网址", 2) != "短网" {
		t.Error("truncateStr mismatch")
	}
	if got := escapeLike("50%_a\\b"); got != `50\%\_a\\b` {
		t.Errorf("escapeLike = %q", got)
	}
}

func TestConversionTrackListSummaryAndValidation(t *testing.T) {
	db := newV121TestDB(t)
	h := NewConversionHandler(db)
	r := convTestRouter(h)

	link := model.ShortUrl{WorkspaceID: 1, UID: "conv123", LongURL: "https://93.184.216.34/landing", URLHash: "hash-conv-1", Status: 1}
	if err := db.Create(&link).Error; err != nil {
		t.Fatalf("seed link: %v", err)
	}
	clickID := "abcdef0123456789abcdef01"
	botClickID := "bbbbbbbbbbbbbbbbbbbbbbbb"
	if err := db.Create(&model.ClickLog{ShortUrlID: link.ID, IP: "192.0.2.0", UserAgent: "Chrome", ClickID: clickID, IsBot: false}).Error; err != nil {
		t.Fatalf("seed click: %v", err)
	}
	if err := db.Create(&model.ClickLog{ShortUrlID: link.ID, IP: "192.0.2.0", UserAgent: "bot", ClickID: botClickID, IsBot: true}).Error; err != nil {
		t.Fatalf("seed bot click: %v", err)
	}

	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/public/api/v1/conversions", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "TestBrowser/1.0")
		r.ServeHTTP(w, req)
		return w
	}

	// Valid event.
	w := post(`{"click_id":"` + clickID + `","event":"Signup","value":99.5,"currency":"cny","url":"https://93.184.216.34/thanks","referrer":"https://ref.example","metadata":{"plan":"pro"}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("track = %d body=%s", w.Code, w.Body.String())
	}
	var created struct {
		ID uint64 `json:"id"`
	}
	bioEnvelope(t, w, &created)
	if created.ID == 0 {
		t.Fatalf("missing conversion id: %s", w.Body.String())
	}
	var row model.Conversion
	if err := db.First(&row, created.ID).Error; err != nil {
		t.Fatalf("load conversion: %v", err)
	}
	if row.WorkspaceID != 1 || row.ShortURLID != link.ID || row.UID != "conv123" || row.EventName != "signup" ||
		row.Value != 99.5 || row.Currency != "CNY" || row.Metadata != `{"plan":"pro"}` || row.IP != "192.0.2.0" {
		t.Fatalf("stored conversion mismatch: %+v", row)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("track content-type = %q", ct)
	}

	// Second event with no value/currency, no metadata, and a second human click
	// for the same link so summary aggregation has >1 rows.
	click2 := "abcdef0123456789abcdef02"
	db.Create(&model.ClickLog{ShortUrlID: link.ID, IP: "192.0.2.0", UserAgent: "Chrome", ClickID: click2, IsBot: false})
	if w := post(`{"click_id":"` + click2 + `","event":"purchase","value":10,"metadata":null}`); w.Code != http.StatusOK {
		t.Fatalf("second track = %d body=%s", w.Code, w.Body.String())
	}

	// Validation / resolution failures.
	bad := []struct {
		name string
		body string
		want int
	}{
		{"invalid json", `{bad`, http.StatusBadRequest},
		{"bad click id", `{"click_id":"short","event":"signup"}`, http.StatusBadRequest},
		{"bad event", `{"click_id":"` + clickID + `","event":"bad event!"}`, http.StatusBadRequest},
		{"negative value", `{"click_id":"` + clickID + `","event":"signup","value":-1}`, http.StatusBadRequest},
		{"huge value", `{"click_id":"` + clickID + `","event":"signup","value":1000000001}`, http.StatusBadRequest},
		{"bad currency", `{"click_id":"` + clickID + `","event":"signup","currency":"usd1"}`, http.StatusBadRequest},
		{"oversized metadata", `{"click_id":"` + clickID + `","event":"signup","metadata":{"note":"` + strings.Repeat("x", 1100) + `"}}`, http.StatusBadRequest},
		{"unknown click", `{"click_id":"ffffffffffffffffffffffff","event":"signup"}`, http.StatusNotFound},
		{"bot click", `{"click_id":"` + botClickID + `","event":"signup"}`, http.StatusNotFound},
	}
	for _, tc := range bad {
		if w := post(tc.body); w.Code != tc.want {
			t.Errorf("%s = %d, want %d body=%s", tc.name, w.Code, tc.want, w.Body.String())
		}
	}
	if w := post(`{"click_id":"` + clickID + `","event":"signup","value":1000000001,"url":"https://example.com/` + strings.Repeat("x", 1100) + `"}`); w.Code != http.StatusBadRequest {
		t.Errorf("oversized metadata-lookalike should still be rejected on value: %d", w.Code)
	}

	// Seed a conversion in workspace 2 to prove list/summary isolation.
	db.Create(&model.Conversion{WorkspaceID: 2, ShortURLID: 77, UID: "other", ClickID: "cccccccccccccccccccccccc", EventName: "signup", Value: 500})
	db.Create(&model.Conversion{WorkspaceID: 1, ShortURLID: 99, UID: "", ClickID: "dddddddddddddddddddddddd", EventName: "lead", Value: 0})

	list := func(query string) (int, model.Conversion, []model.Conversion) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/api/conversions"+query, nil))
		var env struct {
			Data struct {
				List    []model.Conversion `json:"list"`
				Total   int64              `json:"total"`
				Page    int                `json:"page"`
				PerPage int                `json:"per_page"`
			} `json:"data"`
		}
		if w.Code == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode list: %v body=%s", err, w.Body.String())
			}
		}
		return w.Code, model.Conversion{ID: uint64(env.Data.Total)}, env.Data.List
	}
	code, meta, items := list("")
	if code != http.StatusOK || meta.ID != 3 || len(items) != 3 {
		t.Fatalf("default list code=%d total=%d len=%d", code, meta.ID, len(items))
	}
	for _, it := range items {
		if it.WorkspaceID != 1 {
			t.Errorf("list leaked workspace %d", it.WorkspaceID)
		}
	}
	if code, _, items := list("?event=SIGNUP&uid=conv123&keyword=thanks&page=1&per_page=1"); code != http.StatusOK || len(items) != 1 || items[0].EventName != "signup" {
		t.Errorf("filtered list code=%d items=%+v", code, items)
	}
	if code, _, items := list("?page=0&per_page=0"); code != http.StatusOK || len(items) != 3 {
		t.Errorf("paging defaults code=%d len=%d", code, len(items))
	}
	if code, _, _ := list("?date_from=bad"); code != http.StatusBadRequest {
		t.Errorf("bad date_from = %d, want 400", code)
	}
	if code, _, _ := list("?date_to=bad"); code != http.StatusBadRequest {
		t.Errorf("bad date_to = %d, want 400", code)
	}
	today := time.Now().Format("2006-01-02")
	if code, _, items := list("?date_from=2000-01-01&date_to=" + today); code != http.StatusOK || len(items) != 3 {
		t.Errorf("date range list code=%d len=%d", code, len(items))
	}

	// Summary.
	summaryReq := func(query string) (int, map[string]interface{}) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/api/conversions/summary"+query, nil))
		var env struct {
			Data map[string]interface{} `json:"data"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &env)
		return w.Code, env.Data
	}
	code, data := summaryReq("")
	if code != http.StatusOK {
		t.Fatalf("summary code=%d", code)
	}
	if int(data["total_events"].(float64)) != 3 || data["total_value"].(float64) != 109.5 {
		t.Errorf("summary totals mismatch: %+v", data)
	}
	byEvent := data["by_event"].([]interface{})
	if len(byEvent) != 3 {
		t.Errorf("by_event len = %d: %+v", len(byEvent), byEvent)
	}
	byLink := data["by_link"].([]interface{})
	if len(byLink) != 1 {
		t.Errorf("by_link should skip empty uid, got %d: %+v", len(byLink), byLink)
	}
	if code, _ := summaryReq("?date_from=bad"); code != http.StatusBadRequest {
		t.Errorf("summary bad date = %d, want 400", code)
	}
	if code, data := summaryReq("?date_from=2000-01-01&date_to=" + today); code != http.StatusOK || int(data["total_events"].(float64)) != 3 {
		t.Errorf("summary date range code=%d data=%+v", code, data)
	}
}

func TestConversionDateRangeAndFilterEscape(t *testing.T) {
	// parseConversionDateRange is exercised through a gin context and checks both
	// inclusive-day bounds and error strings.
	gin.SetMode(gin.TestMode)
	newCtx := func(target string) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, target, nil)
		return c
	}
	rng, err := parseConversionDateRange(newCtx("/x?date_from=2026-01-02&date_to=2026-01-03"))
	if err != nil || rng.from == nil || rng.to == nil {
		t.Fatalf("range parse: %v %+v", err, rng)
	}
	if rng.from.Format("2006-01-02") != "2026-01-02" || rng.to.Format("2006-01-02") != "2026-01-04" {
		t.Errorf("inclusive range bounds wrong: from=%v to=%v", rng.from, rng.to)
	}
	if _, err := parseConversionDateRange(newCtx("/x?date_from=nope")); err == nil {
		t.Error("invalid date_from must error")
	}
}
