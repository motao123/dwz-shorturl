package handler

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"

	"github.com/gin-gonic/gin"
)

func conversionTestRouter(h *ConversionHandler, memberID uint64) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	withMember := func(c *gin.Context) {
		if memberID > 0 {
			c.Set("member_id", memberID)
		}
		c.Next()
	}
	r.GET("/member/api/conversions", withMember, h.MemberList)
	r.GET("/member/api/conversions/summary", withMember, h.MemberSummary)
	r.GET("/admin/api/conversions", h.List)
	r.GET("/admin/api/conversions/summary", h.Summary)
	return r
}

func seedConversionFixture(t *testing.T) (*ConversionHandler, uint64) {
	t.Helper()
	db := newV121TestDB(t)
	seven, eight := uint64(7), uint64(8)
	a := model.ShortUrl{UID: "memaa1", LongURL: "https://example.com/a", URLHash: "h-a", MemberID: &seven, WorkspaceID: 1}
	b := model.ShortUrl{UID: "mem8b2", LongURL: "https://example.com/b", URLHash: "h-b", MemberID: &eight, WorkspaceID: 1}
	adm := model.ShortUrl{UID: "adm123", LongURL: "https://example.com/admin", URLHash: "h-adm", WorkspaceID: 1}
	for _, row := range []*model.ShortUrl{&a, &b, &adm} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed short url: %v", err)
		}
	}
	convs := []model.Conversion{
		{WorkspaceID: 1, ShortURLID: a.ID, UID: "memaa1", ClickID: "c1", EventName: "signup", Value: 100, Currency: "CNY",
			URL: "https://example.com/a?utm=1", Referrer: "https://ref.example", Metadata: `{"plan":"pro"}`,
			IP: "1.2.3.0", UserAgent: "UA-SECRET", CreatedAt: time.Now().Add(-2 * time.Hour)},
		{WorkspaceID: 1, ShortURLID: a.ID, UID: "memaa1", ClickID: "c2", EventName: "purchase", Value: 50.5, Currency: "CNY",
			URL: "https://example.com/a/checkout", IP: "1.2.3.0", UserAgent: "UA-SECRET", CreatedAt: time.Now().Add(-time.Hour)},
		{WorkspaceID: 1, ShortURLID: b.ID, UID: "mem8b2", ClickID: "c3", EventName: "signup", Value: 999, Currency: "USD",
			URL: "https://example.com/b", CreatedAt: time.Now().Add(-30 * time.Minute)},
		{WorkspaceID: 1, ShortURLID: adm.ID, UID: "adm123", ClickID: "c4", EventName: "signup", Value: 777,
			URL: "https://example.com/admin", CreatedAt: time.Now()},
	}
	for i := range convs {
		if err := db.Create(&convs[i]).Error; err != nil {
			t.Fatalf("seed conversion: %v", err)
		}
	}
	return NewConversionHandler(db), a.ID
}

type convListEnvelope struct {
	Code int `json:"code"`
	Data struct {
		List    []model.Conversion `json:"list"`
		Total   int64              `json:"total"`
		Page    int                `json:"page"`
		PerPage int                `json:"per_page"`
	} `json:"data"`
}

func getConvList(t *testing.T, r *gin.Engine, method, path string) (*httptest.ResponseRecorder, convListEnvelope) {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	r.ServeHTTP(w, req)
	var env convListEnvelope
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode list: %v body=%s", err, w.Body.String())
		}
	}
	return w, env
}

func TestMemberConversions_ListScopedAndPrivate(t *testing.T) {
	h, _ := seedConversionFixture(t)
	r := conversionTestRouter(h, 7)

	w, env := getConvList(t, r, http.MethodGet, "/member/api/conversions")
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}
	if env.Data.Total != 2 || len(env.Data.List) != 2 || env.Data.Page != 1 || env.Data.PerPage != 20 {
		t.Fatalf("unexpected list envelope: %+v", env.Data)
	}
	// Newest first: purchase then signup; only member 7's links.
	if env.Data.List[0].EventName != "purchase" || env.Data.List[1].EventName != "signup" {
		t.Fatalf("ordering/scope wrong: %+v", env.Data.List)
	}
	for _, row := range env.Data.List {
		if row.UID != "memaa1" {
			t.Fatalf("foreign link leaked: %+v", row)
		}
		if row.IP != "" || row.UserAgent != "" {
			t.Fatalf("member response must omit visitor IP/UA: %+v", row)
		}
	}
	// Raw JSON must not contain the visitor network identifiers either.
	if body := w.Body.String(); strings.Contains(body, "UA-SECRET") || strings.Contains(body, "1.2.3.0") {
		t.Fatalf("member response leaked IP/UA: %s", body)
	}

	// Filters: event, uid + keyword, pagination, date range.
	w, env = getConvList(t, r, http.MethodGet, "/member/api/conversions?event=signup")
	if w.Code != http.StatusOK || env.Data.Total != 1 || env.Data.List[0].EventName != "signup" {
		t.Fatalf("event filter: %d %+v", w.Code, env.Data)
	}
	w, env = getConvList(t, r, http.MethodGet, "/member/api/conversions?uid=memaa1&keyword=checkout")
	if w.Code != http.StatusOK || env.Data.Total != 1 || env.Data.List[0].EventName != "purchase" {
		t.Fatalf("uid+keyword filter: %d %+v", w.Code, env.Data)
	}
	w, env = getConvList(t, r, http.MethodGet, "/member/api/conversions?per_page=1&page=2")
	if w.Code != http.StatusOK || env.Data.Total != 2 || len(env.Data.List) != 1 || env.Data.List[0].EventName != "signup" {
		t.Fatalf("pagination: %d %+v", w.Code, env.Data)
	}
	w, env = getConvList(t, r, http.MethodGet, "/member/api/conversions?date_from=2099-01-01")
	if w.Code != http.StatusOK || env.Data.Total != 0 || len(env.Data.List) != 0 {
		t.Fatalf("future date filter: %d %+v", w.Code, env.Data)
	}
	if w, _ := getConvList(t, r, http.MethodGet, "/member/api/conversions?date_from=bad"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad date should 400: %d", w.Code)
	}

	// A second member only sees their own link's conversion.
	_, env8 := getConvList(t, conversionTestRouter(h, 8), http.MethodGet, "/member/api/conversions")
	if env8.Data.Total != 1 || len(env8.Data.List) != 1 || env8.Data.List[0].UID != "mem8b2" {
		t.Fatalf("member 8 scope wrong: %+v", env8.Data)
	}

	// Admin workspace list still returns all four rows of workspace 1 (refactor
	// regression check) and keeps the visitor network fields for admins.
	w, envAdmin := getConvList(t, conversionTestRouter(h, 0), http.MethodGet, "/admin/api/conversions")
	if w.Code != http.StatusOK || envAdmin.Data.Total != 4 || len(envAdmin.Data.List) != 4 {
		t.Fatalf("admin list changed: %d %+v", w.Code, envAdmin.Data)
	}
	if !strings.Contains(w.Body.String(), "UA-SECRET") {
		t.Fatalf("admin list should keep user_agent: %s", w.Body.String())
	}
}

func TestMemberConversions_SummaryScoped(t *testing.T) {
	h, _ := seedConversionFixture(t)
	r := conversionTestRouter(h, 7)

	type summaryEnv struct {
		Code int `json:"code"`
		Data struct {
			TotalEvents int64   `json:"total_events"`
			TotalValue  float64 `json:"total_value"`
			ByEvent     []struct {
				EventName  string  `json:"event_name"`
				Count      int64   `json:"count"`
				TotalValue float64 `json:"total_value"`
			} `json:"by_event"`
			ByLink []struct {
				UID        string  `json:"uid"`
				Count      int64   `json:"count"`
				TotalValue float64 `json:"total_value"`
			} `json:"by_link"`
		} `json:"data"`
	}
	fetch := func(engine *gin.Engine, path string) (*httptest.ResponseRecorder, summaryEnv) {
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		var env summaryEnv
		if w.Code == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode summary: %v body=%s", err, w.Body.String())
			}
		}
		return w, env
	}

	w, env := fetch(r, "/member/api/conversions/summary")
	if w.Code != http.StatusOK {
		t.Fatalf("summary status=%d body=%s", w.Code, w.Body.String())
	}
	if env.Data.TotalEvents != 2 || math.Abs(env.Data.TotalValue-150.5) > 0.001 {
		t.Fatalf("summary totals wrong: %+v", env.Data)
	}
	if len(env.Data.ByEvent) != 2 || len(env.Data.ByLink) != 1 {
		t.Fatalf("summary groups wrong: %+v", env.Data)
	}
	if env.Data.ByLink[0].UID != "memaa1" || env.Data.ByLink[0].Count != 2 || math.Abs(env.Data.ByLink[0].TotalValue-150.5) > 0.001 {
		t.Fatalf("by_link wrong: %+v", env.Data.ByLink)
	}
	// Event names must not include other members' rows (both are signup, so the
	// scoped total of 100 proves isolation; the second event is purchase 50.5).
	got := map[string]float64{}
	for _, ev := range env.Data.ByEvent {
		got[ev.EventName] = ev.TotalValue
	}
	if math.Abs(got["signup"]-100) > 0.001 || math.Abs(got["purchase"]-50.5) > 0.001 {
		t.Fatalf("by_event values wrong: %+v", got)
	}

	_, env8 := fetch(conversionTestRouter(h, 8), "/member/api/conversions/summary")
	if env8.Data.TotalEvents != 1 || math.Abs(env8.Data.TotalValue-999) > 0.001 || len(env8.Data.ByLink) != 1 || env8.Data.ByLink[0].UID != "mem8b2" {
		t.Fatalf("member 8 summary wrong: %+v", env8.Data)
	}

	_, envAdmin := fetch(conversionTestRouter(h, 0), "/admin/api/conversions/summary")
	if envAdmin.Data.TotalEvents != 4 || math.Abs(envAdmin.Data.TotalValue-1926.5) > 0.001 {
		t.Fatalf("admin summary changed: %+v", envAdmin.Data)
	}
	if w, _ := fetch(r, "/member/api/conversions/summary?date_from=bad"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad date summary should 400: %d", w.Code)
	}
}

func TestMemberConversions_RequiresMember(t *testing.T) {
	h, _ := seedConversionFixture(t)
	r := conversionTestRouter(h, 0)
	for _, path := range []string{"/member/api/conversions", "/member/api/conversions/summary"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s without member_id: status=%d body=%s", path, w.Code, w.Body.String())
		}
	}
}
