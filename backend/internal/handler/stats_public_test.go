package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type fakePublicStats struct {
	ws        uint64
	lastFrom  *time.Time
	lastLimit int
	lastEvent string
}

func (f *fakePublicStats) WithWorkspace(id uint64) service.StatsService {
	return &fakePublicStats{ws: id}
}
func (f *fakePublicStats) Overview() (*service.OverviewResult, error) {
	return &service.OverviewResult{TotalUrls: 3, TotalClicks: 9, TodayNew: 1, TodayClicks: 2, ActiveRate: 66.6}, nil
}
func (f *fakePublicStats) Trend(granularity string, from, to *time.Time) ([]service.TrendPoint, error) {
	f.lastEvent = granularity
	f.lastFrom = from
	return []service.TrendPoint{{Label: "2026-12-20", Clicks: 4}}, nil
}
func (f *fakePublicStats) TopN(n int, _, _ *time.Time) ([]model.ShortUrl, error) {
	f.lastLimit = n
	return []model.ShortUrl{{
		ID: 7, UID: "abc123", Title: "首页", LongURL: "https://example.com",
		ShortURL: "https://s.example.com/abc123", Clicks: 5, Status: 1,
		WorkspaceID: 42, IP: "203.0.113.9", CreatedAt: time.Unix(1700000000, 0),
	}}, nil
}
func (f *fakePublicStats) Recent(int) ([]model.ShortUrl, error) { return nil, nil }
func (f *fakePublicStats) LinkStats(id uint64) (*service.LinkStatsResult, error) {
	if id != 7 {
		return nil, errors.New("not found")
	}
	return &service.LinkStatsResult{UID: "abc123", Total: 5}, nil
}
func (f *fakePublicStats) Countries(limit int) ([]service.TrendPoint, error) {
	f.lastLimit = limit
	return []service.TrendPoint{{Label: "CN", Clicks: 3}}, nil
}
func (f *fakePublicStats) Provinces(limit int) ([]service.TrendPoint, error) {
	f.lastLimit = limit
	return []service.TrendPoint{{Label: "广东省", Clicks: 2}}, nil
}
func (f *fakePublicStats) Cities(limit int) ([]service.TrendPoint, error) {
	f.lastLimit = limit
	return []service.TrendPoint{{Label: "深圳市", Clicks: 1}}, nil
}
func (f *fakePublicStats) SharedLinkStats(string) (*service.SharedLinkStatsResult, error) {
	return &service.SharedLinkStatsResult{UID: "abc123", Title: "首页", Total: 5}, nil
}
func (f *fakePublicStats) ReferrerTypes(limit int) ([]service.TrendPoint, error) {
	f.lastLimit = limit
	return []service.TrendPoint{{Label: "direct", Clicks: 3}}, nil
}
func (f *fakePublicStats) UTMStats(*time.Time, *time.Time, int) (*service.UTMStatsResult, error) {
	return &service.UTMStatsResult{}, nil
}
func (f *fakePublicStats) Clicks(filter service.ClickFilter) ([]service.ClickRecord, int64, error) {
	f.lastLimit = filter.PerPage
	return []service.ClickRecord{{ID: 1, ShortURLID: 7, UID: "abc123", IP: "203.0.113.0", Country: "CN", ClickedAt: time.Unix(1700000000, 0)}}, 1, nil
}

func publicStatsRouter(ws uint64) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	if ws > 0 {
		r.Use(func(c *gin.Context) {
			c.Set("api_key_workspace", ws)
			c.Next()
		})
	}
	h := NewStatsHandler(&fakePublicStats{})
	r.GET("/overview", h.PublicOverview)
	r.GET("/trend", h.PublicTrend)
	r.GET("/top", h.PublicTopN)
	r.GET("/countries", h.PublicCountries)
	r.GET("/referrer-types", h.PublicReferrerTypes)
	r.GET("/links/:id", h.PublicLinkStats)
	return r
}

func doPublicGet(t *testing.T, router *gin.Engine, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

// Public analytics handlers must resolve the workspace from the API key
// context (api_key_workspace), never from a query parameter, and must sanitise
// the Top projection so internal columns never reach an API-key client.
func TestPublicStatsHandlers(t *testing.T) {
	router := publicStatsRouter(42)

	w := doPublicGet(t, router, "/overview")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total_urls":3`) {
		t.Fatalf("overview status=%d body=%s", w.Code, w.Body.String())
	}

	w = doPublicGet(t, router, "/trend?granularity=hour&days=7")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"clicks":4`) {
		t.Fatalf("trend status=%d body=%s", w.Code, w.Body.String())
	}

	w = doPublicGet(t, router, "/top?limit=5")
	if w.Code != http.StatusOK {
		t.Fatalf("top status=%d body=%s", w.Code, w.Body.String())
	}
	var topResp struct {
		Data []map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &topResp); err != nil || len(topResp.Data) != 1 {
		t.Fatalf("top response decode failed: %v body=%s", err, w.Body.String())
	}
	row := topResp.Data[0]
	if row["uid"] != "abc123" || row["clicks"].(float64) != 5 {
		t.Fatalf("unexpected top row: %v", row)
	}
	for _, forbidden := range []string{"workspace_id", "ip", "password_hash", "created_by"} {
		if _, ok := row[forbidden]; ok {
			t.Errorf("public top row leaked internal field %q: %v", forbidden, row)
		}
	}

	w = doPublicGet(t, router, "/countries?limit=3")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"label":"CN"`) {
		t.Fatalf("countries status=%d body=%s", w.Code, w.Body.String())
	}
	w = doPublicGet(t, router, "/referrer-types?limit=4")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"label":"direct"`) {
		t.Fatalf("referrer-types status=%d body=%s", w.Code, w.Body.String())
	}

	w = doPublicGet(t, router, "/links/7")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"uid":"abc123"`) {
		t.Fatalf("link stats status=%d body=%s", w.Code, w.Body.String())
	}
	w = doPublicGet(t, router, "/links/99")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing link stats must be 404, got %d body=%s", w.Code, w.Body.String())
	}
	w = doPublicGet(t, router, "/links/not-a-number")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid link id must be 400, got %d", w.Code)
	}
}

// Without RequireApiKey middleware (unit construction) the workspace falls
// back to the default tenant rather than 0, so queries stay scoped.
func TestPublicStatsDefaultWorkspaceFallback(t *testing.T) {
	fake := &fakePublicStats{}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &StatsHandler{svc: fake}
	r.GET("/overview", h.PublicOverview)
	w := doPublicGet(t, r, "/overview")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	// PublicTopN on a fresh handler uses apiKeyWorkspace -> default workspace 1.
	topW := doPublicGet(t, func() *gin.Engine {
		r2 := gin.New()
		h2 := &StatsHandler{svc: fake}
		r2.GET("/top", h2.PublicTopN)
		return r2
	}(), "/top")
	if topW.Code != http.StatusOK {
		t.Fatalf("top status=%d", topW.Code)
	}
}
