package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

func memberScopeRouter(memberID uint64, register func(*gin.RouterGroup)) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/member/api")
	g.Use(func(c *gin.Context) {
		c.Set("member_id", memberID)
		c.Next()
	})
	register(g)
	return r
}

func TestMemberBioPages_CRUDIsolationAndPublicView(t *testing.T) {
	db := newV121TestDB(t)
	h := NewBioHandler(db, nil)

	memberRoutes := func(g *gin.RouterGroup) {
		g.GET("/bio-pages", h.MemberList)
		g.GET("/bio-pages/:id", h.MemberGet)
		g.POST("/bio-pages", h.MemberCreate)
		g.PUT("/bio-pages/:id", h.MemberUpdate)
		g.DELETE("/bio-pages/:id", h.MemberDelete)
	}
	r7 := memberScopeRouter(7, memberRoutes)
	r8 := memberScopeRouter(8, memberRoutes)

	// Admin router: same pipeline as bioTestRouter plus a seeded admin user.
	gin.SetMode(gin.TestMode)
	ra := gin.New()
	ag := ra.Group("/admin/api/bio-pages")
	ag.Use(func(c *gin.Context) { c.Set("workspace_id", uint64(1)); c.Set("user_id", uint64(3)); c.Next() })
	ag.GET("", h.List)
	ag.GET("/:id", h.Get)
	ag.POST("", h.Create)
	ag.PUT("/:id", h.Update)
	ag.DELETE("/:id", h.Delete)
	ra.GET("/bio/:slug", h.View)
	ra.GET("/bio/:slug/go/:id", h.Go)
	ra.GET("/m8/bio/:slug", h.View)

	createBody := jsonBody(t, map[string]interface{}{
		"slug": "mem-bio", "title": "Member <One>", "bio": "hello", "theme": "light", "published": true,
		"links": []map[string]string{
			{"title": "Site", "url": "https://93.184.216.34/one", "description": "first"},
			{"title": "Docs", "url": "https://93.184.216.34/two", "description": "second"},
		},
	})
	w := doJSON(r7, http.MethodPost, "/member/api/bio-pages", createBody)
	if w.Code != http.StatusOK {
		t.Fatalf("member create = %d body=%s", w.Code, w.Body.String())
	}
	var page model.BioPage
	bioEnvelope(t, w, &page)
	if page.ID == 0 || page.MemberID != 7 || page.WorkspaceID != 1 || page.CreatedBy != nil || len(page.Links) != 2 {
		t.Fatalf("unexpected member page: %+v", page)
	}
	if page.Theme != "light" || !page.Published {
		t.Fatalf("theme/published mismatch: %+v", page)
	}
	firstID, secondID := page.Links[0].ID, page.Links[1].ID

	// Another member can neither reuse the global slug nor read/edit/delete it.
	if w := doJSON(r8, http.MethodPost, "/member/api/bio-pages", createBody); w.Code != http.StatusConflict {
		t.Errorf("member 8 duplicate slug = %d, want 409", w.Code)
	}
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, fmt.Sprintf("/member/api/bio-pages/%d", page.ID), ""},
		{http.MethodPut, fmt.Sprintf("/member/api/bio-pages/%d", page.ID), createBody},
		{http.MethodDelete, fmt.Sprintf("/member/api/bio-pages/%d", page.ID), ""},
	} {
		if w := doJSON(r8, tc.method, tc.path, tc.body); w.Code != http.StatusNotFound {
			t.Errorf("member 8 %s %s = %d, want 404", tc.method, tc.path, w.Code)
		}
	}
	// Empty list for the other member, [] not null.
	w = doJSON(r8, http.MethodGet, "/member/api/bio-pages", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"data":[]`) {
		t.Errorf("member 8 list should be []: %d %s", w.Code, w.Body.String())
	}

	// Admin workspace pool does not list or mutate member pages.
	w = doJSON(ra, http.MethodGet, "/admin/api/bio-pages", "")
	var adminList []model.BioPage
	bioEnvelope(t, w, &adminList)
	if len(adminList) != 0 {
		t.Fatalf("admin list leaked member pages: %+v", adminList)
	}
	if w := doJSON(ra, http.MethodGet, fmt.Sprintf("/admin/api/bio-pages/%d", page.ID), ""); w.Code != http.StatusNotFound {
		t.Errorf("admin get member page = %d, want 404", w.Code)
	}
	if w := doJSON(ra, http.MethodPut, fmt.Sprintf("/admin/api/bio-pages/%d", page.ID), createBody); w.Code != http.StatusNotFound {
		t.Errorf("admin update member page = %d, want 404", w.Code)
	}
	if w := doJSON(ra, http.MethodDelete, fmt.Sprintf("/admin/api/bio-pages/%d", page.ID), ""); w.Code != http.StatusNotFound {
		t.Errorf("admin delete member page = %d, want 404", w.Code)
	}

	// Public view escapes user content and counts link clicks / page views.
	pub := httptest.NewRecorder()
	ra.ServeHTTP(pub, httptest.NewRequest(http.MethodGet, "/bio/mem-bio", nil))
	if pub.Code != http.StatusOK || !strings.Contains(pub.Body.String(), "Member &lt;One&gt;") ||
		strings.Contains(pub.Body.String(), "Member <One>") || !strings.Contains(pub.Body.String(), "/bio/mem-bio/go/"+fmt.Sprint(firstID)) {
		t.Fatalf("public view mismatch: %d %.300s", pub.Code, pub.Body.String())
	}
	goResp := httptest.NewRecorder()
	ra.ServeHTTP(goResp, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/bio/mem-bio/go/%d", firstID), nil))
	if goResp.Code != http.StatusFound || goResp.Header().Get("Location") != "https://93.184.216.34/one" {
		t.Fatalf("public go = %d %q", goResp.Code, goResp.Header().Get("Location"))
	}
	// Member list/get reflect links, clicks and views.
	w = doJSON(r7, http.MethodGet, "/member/api/bio-pages", "")
	var mine []model.BioPage
	bioEnvelope(t, w, &mine)
	if len(mine) != 1 || mine[0].LinkCount != 2 || mine[0].ClickTotal != 1 || mine[0].Views != 1 {
		t.Fatalf("member list aggregate mismatch: %+v", mine)
	}
	w = doJSON(r7, http.MethodGet, fmt.Sprintf("/member/api/bio-pages/%d", page.ID), "")
	var got model.BioPage
	bioEnvelope(t, w, &got)
	if len(got.Links) != 2 || got.Links[0].ID != firstID || got.Links[1].ID != secondID {
		t.Fatalf("member get mismatch: %+v", got)
	}

	// Update: keep first link, drop second, add one, unpublish.
	upd := jsonBody(t, map[string]interface{}{
		"slug": "mem-bio", "title": "Updated", "bio": "new", "theme": "dark", "published": false,
		"links": []map[string]interface{}{
			{"id": firstID, "title": "Site 2", "url": "https://93.184.216.34/one-new", "description": "first-updated"},
			{"id": 999999, "title": "Fresh", "url": "https://93.184.216.34/three", "description": ""},
		},
	})
	w = doJSON(r7, http.MethodPut, fmt.Sprintf("/member/api/bio-pages/%d", page.ID), upd)
	if w.Code != http.StatusOK {
		t.Fatalf("member update = %d body=%s", w.Code, w.Body.String())
	}
	var updated model.BioPage
	bioEnvelope(t, w, &updated)
	if updated.Published || updated.Title != "Updated" || len(updated.Links) != 2 || updated.Links[0].ID != firstID || updated.Links[0].Clicks != 1 {
		t.Fatalf("member update mismatch: %+v", updated)
	}
	// Unpublished page is 404 on the public route.
	pub = httptest.NewRecorder()
	ra.ServeHTTP(pub, httptest.NewRequest(http.MethodGet, "/bio/mem-bio", nil))
	if pub.Code != http.StatusNotFound {
		t.Errorf("unpublished public view = %d, want 404", pub.Code)
	}

	// Admin page with another slug stays invisible to members and blocks member slug reuse.
	adminBody := jsonBody(t, map[string]interface{}{"slug": "adm-bio", "title": "Admin Page", "links": []map[string]string{{"title": "A", "url": "https://93.184.216.34/a"}}})
	w = doJSON(ra, http.MethodPost, "/admin/api/bio-pages", adminBody)
	if w.Code != http.StatusOK {
		t.Fatalf("admin create = %d body=%s", w.Code, w.Body.String())
	}
	var adminPage model.BioPage
	bioEnvelope(t, w, &adminPage)
	if adminPage.MemberID != 0 || adminPage.CreatedBy == nil || *adminPage.CreatedBy != 3 {
		t.Fatalf("admin page ownership mismatch: %+v", adminPage)
	}
	if w := doJSON(r7, http.MethodGet, fmt.Sprintf("/member/api/bio-pages/%d", adminPage.ID), ""); w.Code != http.StatusNotFound {
		t.Errorf("member get admin page = %d, want 404", w.Code)
	}
	if w := doJSON(r7, http.MethodPost, "/member/api/bio-pages", adminBody); w.Code != http.StatusConflict {
		t.Errorf("member create with admin slug = %d, want 409", w.Code)
	}

	// Member deletes own page; links follow; repeating returns 404.
	if w := doJSON(r7, http.MethodDelete, fmt.Sprintf("/member/api/bio-pages/%d", page.ID), ""); w.Code != http.StatusOK {
		t.Fatalf("member delete = %d body=%s", w.Code, w.Body.String())
	}
	if w := doJSON(r7, http.MethodDelete, fmt.Sprintf("/member/api/bio-pages/%d", page.ID), ""); w.Code != http.StatusNotFound {
		t.Errorf("second member delete = %d, want 404", w.Code)
	}
	var orphan int64
	if err := db.Model(&model.BioLink{}).Where("bio_page_id = ?", page.ID).Count(&orphan).Error; err != nil || orphan != 0 {
		t.Errorf("bio links not deleted: %d err=%v", orphan, err)
	}
	// Admin page still exists and public route works.
	pub = httptest.NewRecorder()
	ra.ServeHTTP(pub, httptest.NewRequest(http.MethodGet, "/bio/adm-bio", nil))
	if pub.Code != http.StatusOK || !strings.Contains(pub.Body.String(), "Admin Page") {
		t.Errorf("admin page should remain public: %d", pub.Code)
	}
}

func TestMemberUTMPresets_CRUDIsolationAndLimit(t *testing.T) {
	db := newV121TestDB(t)
	h := NewUTMPresetHandler(db, nil)

	utmRoutes := func(g *gin.RouterGroup) {
		g.GET("/utm-presets", h.MemberList)
		g.POST("/utm-presets", h.MemberCreate)
		g.PUT("/utm-presets/:id", h.MemberUpdate)
		g.DELETE("/utm-presets/:id", h.MemberDelete)
	}
	r7 := memberScopeRouter(7, utmRoutes)
	r8 := memberScopeRouter(8, utmRoutes)
	gin.SetMode(gin.TestMode)
	ra := gin.New()
	ag := ra.Group("/admin/api/utm-presets")
	ag.Use(func(c *gin.Context) { c.Set("workspace_id", uint64(1)); c.Set("user_id", uint64(5)); c.Next() })
	ag.GET("", h.List)
	ag.POST("", h.Create)
	ag.PUT("/:id", h.Update)
	ag.DELETE("/:id", h.Delete)

	preset := func(name string) string {
		return jsonBody(t, map[string]string{"name": name, "source": "newsletter", "medium": "email", "campaign": "launch"})
	}
	// Member 7 creates its own preset.
	w := doJSON(r7, http.MethodPost, "/member/api/utm-presets", preset("双十二"))
	if w.Code != http.StatusOK {
		t.Fatalf("member create preset = %d body=%s", w.Code, w.Body.String())
	}
	var p7 model.UTMPreset
	bioEnvelope(t, w, &p7)
	if p7.ID == 0 || p7.MemberID != 7 || p7.WorkspaceID != 1 || p7.CreatedBy != nil || p7.Source != "newsletter" {
		t.Fatalf("unexpected member preset: %+v", p7)
	}
	// Duplicate name inside the same member is rejected.
	if w := doJSON(r7, http.MethodPost, "/member/api/utm-presets", preset(" 双十二 ")); w.Code != http.StatusBadRequest {
		t.Errorf("duplicate member preset name = %d, want 400", w.Code)
	}
	// Another member and the admin workspace can both use the same name.
	w = doJSON(r8, http.MethodPost, "/member/api/utm-presets", preset("双十二"))
	if w.Code != http.StatusOK {
		t.Fatalf("member 8 same name = %d body=%s", w.Code, w.Body.String())
	}
	var p8 model.UTMPreset
	bioEnvelope(t, w, &p8)
	w = doJSON(ra, http.MethodPost, "/admin/api/utm-presets", preset("双十二"))
	if w.Code != http.StatusOK {
		t.Fatalf("admin same name = %d body=%s", w.Code, w.Body.String())
	}
	var pa model.UTMPreset
	bioEnvelope(t, w, &pa)
	if p8.ID == 0 || pa.ID == 0 || p8.MemberID != 8 || pa.MemberID != 0 {
		t.Fatalf("scopes mixed: p8=%+v pa=%+v", p8, pa)
	}
	if pa.CreatedBy == nil || *pa.CreatedBy != 5 {
		t.Errorf("admin preset created_by = %v", pa.CreatedBy)
	}

	// Each list only returns its own scope.
	w = doJSON(r7, http.MethodGet, "/member/api/utm-presets", "")
	var list7 []model.UTMPreset
	bioEnvelope(t, w, &list7)
	if len(list7) != 1 || list7[0].ID != p7.ID {
		t.Fatalf("member 7 list = %+v", list7)
	}
	w = doJSON(ra, http.MethodGet, "/admin/api/utm-presets", "")
	var listA []model.UTMPreset
	bioEnvelope(t, w, &listA)
	if len(listA) != 1 || listA[0].ID != pa.ID {
		t.Fatalf("admin list = %+v", listA)
	}

	// Cross-scope updates and deletes are 404 (IDs cannot be enumerated).
	crossName := preset("改个名")
	for _, tc := range []struct {
		r      *gin.Engine
		method string
		path   string
		body   string
	}{
		{r8, http.MethodPut, fmt.Sprintf("/member/api/utm-presets/%d", p7.ID), crossName},
		{r8, http.MethodDelete, fmt.Sprintf("/member/api/utm-presets/%d", p7.ID), ""},
		{ra, http.MethodPut, fmt.Sprintf("/admin/api/utm-presets/%d", p7.ID), crossName},
		{ra, http.MethodDelete, fmt.Sprintf("/admin/api/utm-presets/%d", p7.ID), ""},
		{r7, http.MethodPut, fmt.Sprintf("/member/api/utm-presets/%d", pa.ID), crossName},
		{r7, http.MethodDelete, fmt.Sprintf("/member/api/utm-presets/%d", pa.ID), ""},
	} {
		if w := doJSON(tc.r, tc.method, tc.path, tc.body); w.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", tc.method, tc.path, w.Code)
		}
	}

	// Owner updates and duplicate check inside own scope.
	w = doJSON(r7, http.MethodPut, fmt.Sprintf("/member/api/utm-presets/%d", p7.ID), preset("冬季活动"))
	if w.Code != http.StatusOK {
		t.Fatalf("owner update = %d body=%s", w.Code, w.Body.String())
	}
	var updated model.UTMPreset
	bioEnvelope(t, w, &updated)
	if updated.Name != "冬季活动" || updated.Source != "newsletter" || updated.ID != p7.ID {
		t.Fatalf("updated preset mismatch: %+v", updated)
	}
	// Create a second own preset, then renaming to the existing name must 400.
	w = doJSON(r7, http.MethodPost, "/member/api/utm-presets", preset("第二个"))
	if w.Code != http.StatusOK {
		t.Fatalf("second preset = %d body=%s", w.Code, w.Body.String())
	}
	var second model.UTMPreset
	bioEnvelope(t, w, &second)
	if w := doJSON(r7, http.MethodPut, fmt.Sprintf("/member/api/utm-presets/%d", second.ID), preset("冬季活动")); w.Code != http.StatusBadRequest {
		t.Errorf("rename to duplicate = %d, want 400", w.Code)
	}
	// Invalid input is validated the same way as the admin endpoints.
	if w := doJSON(r7, http.MethodPost, "/member/api/utm-presets", `{"name":"x"}`); w.Code != http.StatusBadRequest {
		t.Errorf("member preset without params = %d, want 400", w.Code)
	}

	// Owner deletes own preset; admin preset remains.
	if w := doJSON(r7, http.MethodDelete, fmt.Sprintf("/member/api/utm-presets/%d", p7.ID), ""); w.Code != http.StatusOK {
		t.Fatalf("owner delete = %d body=%s", w.Code, w.Body.String())
	}
	if w := doJSON(r7, http.MethodDelete, fmt.Sprintf("/member/api/utm-presets/%d", p7.ID), ""); w.Code != http.StatusNotFound {
		t.Errorf("second delete = %d, want 404", w.Code)
	}
	w = doJSON(ra, http.MethodGet, "/admin/api/utm-presets", "")
	listA = nil
	bioEnvelope(t, w, &listA)
	if len(listA) != 1 || listA[0].ID != pa.ID {
		t.Errorf("admin preset affected by member delete: %+v", listA)
	}

	// Per-member cap (100): seed to the cap for member 9 and expect a clear 400.
	r9 := memberScopeRouter(9, utmRoutes)
	rows := make([]model.UTMPreset, 0, utmPresetMemberLimit)
	for i := 0; i < utmPresetMemberLimit; i++ {
		rows = append(rows, model.UTMPreset{WorkspaceID: 1, MemberID: 9, Name: fmt.Sprintf("p%03d", i), Source: "s"})
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed presets: %v", err)
	}
	w = doJSON(r9, http.MethodPost, "/member/api/utm-presets", preset("over-limit"))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "最多保存 100 个") {
		t.Errorf("over-limit create = %d body=%s", w.Code, w.Body.String())
	}
}

// fakeOverviewMemberSvc captures the range parameters and returns canned data.
type fakeOverviewMemberSvc struct {
	service.MemberApiService
	days   int
	from   string
	to     string
	result *service.MemberOverview
	err    error
}

func (f *fakeOverviewMemberSvc) OverviewRange(memberID uint64, days int, from, to string) (*service.MemberOverview, error) {
	f.days, f.from, f.to = days, from, to
	if f.err != nil {
		return nil, f.err
	}
	if f.result != nil {
		return f.result, nil
	}
	return &service.MemberOverview{
		Days: 7, From: "2026-12-15", To: "2026-12-21",
		Trend: []service.MemberTrendPoint{}, Top: []service.MemberTopLink{},
		ReferrerTypes: []service.MemberDevice{}, Devices: []service.MemberDevice{},
		Browsers: []service.MemberDevice{}, Countries: []service.MemberDevice{},
	}, nil
}

func TestMemberOverviewAndExportStatsHandlers(t *testing.T) {
	svc := &fakeOverviewMemberSvc{}
	h := NewMemberApiHandler(svc)
	r := memberScopeRouter(7, func(g *gin.RouterGroup) {
		g.GET("/overview", h.Overview)
		g.GET("/stats/export", h.ExportStats)
	})

	// days=90 is forwarded; from/to default to empty.
	if w := doJSON(r, http.MethodGet, "/member/api/overview?days=90", ""); w.Code != http.StatusOK {
		t.Fatalf("overview 90 = %d %s", w.Code, w.Body.String())
	}
	if svc.days != 90 || svc.from != "" || svc.to != "" {
		t.Errorf("params = %d %q %q", svc.days, svc.from, svc.to)
	}
	// Unknown days value falls back to 7, explicit from/to are forwarded.
	if w := doJSON(r, http.MethodGet, "/member/api/overview?days=13&from=2026-12-01&to=2026-12-07", ""); w.Code != http.StatusOK {
		t.Fatalf("overview range = %d %s", w.Code, w.Body.String())
	}
	if svc.days != 7 || svc.from != "2026-12-01" || svc.to != "2026-12-07" {
		t.Errorf("range params = %d %q %q", svc.days, svc.from, svc.to)
	}
	// Invalid range -> 400 with the service message; other failures stay 500.
	svc.err = fmt.Errorf("%w：开始日期不能晚于结束日期", service.ErrInvalidOverviewRange)
	w := doJSON(r, http.MethodGet, "/member/api/overview?from=2026-12-10&to=2026-12-01", "")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "开始日期不能晚于结束日期") {
		t.Errorf("invalid range = %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(r, http.MethodGet, "/member/api/stats/export?from=2026-12-10&to=2026-12-01", ""); w.Code != http.StatusBadRequest {
		t.Errorf("export invalid range = %d, want 400", w.Code)
	}
	svc.err = errors.New("boom")
	if w := doJSON(r, http.MethodGet, "/member/api/overview", ""); w.Code != http.StatusInternalServerError {
		t.Errorf("overview failure = %d, want 500", w.Code)
	}
	if w := doJSON(r, http.MethodGet, "/member/api/stats/export", ""); w.Code != http.StatusInternalServerError {
		t.Errorf("export failure = %d, want 500", w.Code)
	}

	// CSV export carries metrics, comparison, trend, top links and breakdowns
	// with formula-injection protection.
	pct := 50.0
	svc.err = nil
	svc.result = &service.MemberOverview{
		Days: 3, From: "2026-12-19", To: "2026-12-21",
		TotalLinks: 2, TotalClicks: 10, PeriodClicks: 3, PreviousClicks: 2, ChangePercent: &pct,
		Trend:         []service.MemberTrendPoint{{Date: "2026-12-19", Clicks: 0}, {Date: "2026-12-20", Clicks: 1}, {Date: "2026-12-21", Clicks: 2}},
		Top:           []service.MemberTopLink{{UID: "abc123", Title: "=SUM(A1)", ShortURL: "https://s.example/abc123", Clicks: 2}},
		ReferrerTypes: []service.MemberDevice{{Device: "直接访问", Count: 3}},
		Devices:       []service.MemberDevice{{Device: "桌面端", Count: 2}},
		Browsers:      []service.MemberDevice{{Device: "Chrome", Count: 3}},
		Countries:     []service.MemberDevice{{Device: "CN", Count: 3}},
	}
	w = doJSON(r, http.MethodGet, "/member/api/stats/export?from=2026-12-19&to=2026-12-21", "")
	if w.Code != http.StatusOK {
		t.Fatalf("export = %d body=%s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/csv") {
		t.Errorf("content-type = %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "member_stats.csv") {
		t.Errorf("content-disposition = %q", cd)
	}
	body := w.Body.String()
	if !strings.HasPrefix(body, "\xEF\xBB\xBF") {
		t.Error("CSV export missing UTF-8 BOM")
	}
	for _, want := range []string{
		"统计区间,2026-12-19 ~ 2026-12-21", "短链总数,2", "累计点击,10", "周期内点击,3", "上期点击,2", "环比变化,50.0%",
		"2026-12-21,2", "点击 Top 10", `'=SUM(A1)`, "https://s.example/abc123",
		"来源类型分布", "访问设备分布", "浏览器分布", "国家/地区分布",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("CSV missing %q:\n%s", want, body)
		}
	}
	if svc.from != "2026-12-19" || svc.to != "2026-12-21" {
		t.Errorf("export params = %q %q", svc.from, svc.to)
	}
	// Nil ChangePercent renders an em dash rather than a bogus percentage.
	svc.result.ChangePercent = nil
	w = doJSON(r, http.MethodGet, "/member/api/stats/export", "")
	if !strings.Contains(w.Body.String(), "环比变化,—") {
		t.Errorf("nil change percent should render —: %.200s", w.Body.String())
	}
	// JSON-encoding sanity: Overview returns arrays, never null.
	for _, field := range []string{"trend", "top", "referrer_types", "devices", "browsers", "countries"} {
		raw, _ := json.Marshal(svc.result)
		var decoded map[string]json.RawMessage
		_ = json.Unmarshal(raw, &decoded)
		if string(decoded[field]) == "null" {
			t.Errorf("%s serialised as null", field)
		}
	}
}
