package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/model"

	"github.com/gin-gonic/gin"
)

func bioTestRouter(h *BioHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/admin/api/bio-pages")
	g.GET("", h.List)
	g.GET("/:id", h.Get)
	g.POST("", h.Create)
	g.PUT("/:id", h.Update)
	g.DELETE("/:id", h.Delete)
	r.GET("/bio/:slug", h.View)
	r.GET("/bio/:slug/go/:id", h.Go)
	return r
}

func jsonBody(t *testing.T, v interface{}) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(raw)
}

func doJSON(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "192.0.2.10:1234"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func bioEnvelope(t *testing.T, w *httptest.ResponseRecorder, dst interface{}) {
	t.Helper()
	var env struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope (%d): %v body=%s", w.Code, err, w.Body.String())
	}
	if dst != nil && len(env.Data) > 0 {
		if err := json.Unmarshal(env.Data, dst); err != nil {
			t.Fatalf("decode data: %v raw=%s", err, string(env.Data))
		}
	}
}

func TestBioValidationHelpers(t *testing.T) {
	goodSlugs := []string{"ab", "about", "team-links-2026", strings.Repeat("a", 48)}
	for _, s := range goodSlugs {
		if _, err := validateBioSlug(s); err != nil {
			t.Errorf("slug %q should be valid: %v", s, err)
		}
	}
	badSlugs := []string{"", "a", "-ab", "ab-", "a b", "中文", strings.Repeat("a", 49)}
	for _, s := range badSlugs {
		if _, err := validateBioSlug(s); err == nil {
			t.Errorf("slug %q should be rejected", s)
		}
	}
	if v, err := validateBioAvatar(""); err != nil || v != "" {
		t.Errorf("empty avatar should pass: %v", err)
	}
	if v, err := validateBioAvatar("/public/og-images/abcdefghijklmnopqrstuvwx"); err != nil || v == "" {
		t.Errorf("og-image avatar should pass: %v", err)
	}
	for _, bad := range []string{"https://evil.example/a.png", "/public/og-images/short", "javascript:alert(1)", "/public/og-images/" + strings.Repeat("a", 60)} {
		if _, err := validateBioAvatar(bad); err == nil {
			t.Errorf("avatar %q should be rejected", bad)
		}
	}
	// validateBioPageInput normalizes theme and validates links.
	in, err := validateBioPageInput(BioPageInput{
		Slug: " Team-Links ", Title: " Team ", Bio: " hi ", Theme: "",
		Links: []BioLinkInput{{Title: " Site ", URL: " https://93.184.216.34/a ", Description: " d "}},
	})
	if err != nil {
		t.Fatalf("valid input rejected: %v", err)
	}
	if in.Slug != "team-links" || in.Title != "Team" || in.Theme != "light" || in.Links[0].URL != "https://93.184.216.34/a" {
		t.Fatalf("normalization mismatch: %+v", in)
	}
	cases := []BioPageInput{
		{Slug: "ok", Title: ""},
		{Slug: "ok", Title: strings.Repeat("标", 101)},
		{Slug: "ok", Title: "T", Bio: strings.Repeat("长", 501)},
		{Slug: "ok", Title: "T", Theme: "neon"},
		{Slug: "ok", Title: "T", Links: []BioLinkInput{{Title: "", URL: "https://93.184.216.34/a"}}},
		{Slug: "ok", Title: "T", Links: []BioLinkInput{{Title: "x", URL: "ftp://example.com/a"}}},
		{Slug: "ok", Title: "T", Links: []BioLinkInput{{Title: "x", URL: "http://127.0.0.1/a"}}},
		{Slug: "ok", Title: "T", Links: []BioLinkInput{{Title: "x", URL: "https://93.184.216.34/a", Description: strings.Repeat("d", 256)}}},
	}
	for i, c := range cases {
		if _, err := validateBioPageInput(c); err == nil {
			t.Errorf("case %d should be rejected", i)
		}
	}
	tooMany := make([]BioLinkInput, bioMaxLinks+1)
	for i := range tooMany {
		tooMany[i] = BioLinkInput{Title: "t", URL: "https://93.184.216.34/a"}
	}
	if _, err := validateBioPageInput(BioPageInput{Slug: "ok", Title: "T", Links: tooMany}); err == nil {
		t.Error("more than bioMaxLinks must be rejected")
	}
}

func TestBioHandlerCRUDPublicAndIsolation(t *testing.T) {
	db := newV121TestDB(t)
	h := NewBioHandler(db, nil)
	r := bioTestRouter(h)

	// Create page with two links (link 1 gets a click before update).
	createBody := jsonBody(t, map[string]interface{}{
		"slug": "about-me", "title": "About <Me>", "bio": "hello bio", "theme": "dark", "published": true,
		"links": []map[string]string{
			{"title": "Site", "url": "https://93.184.216.34/one", "description": "first"},
			{"title": "Docs", "url": "https://93.184.216.34/two", "description": "second"},
		},
	})
	w := doJSON(r, http.MethodPost, "/admin/api/bio-pages", createBody)
	if w.Code != http.StatusOK {
		t.Fatalf("create = %d body=%s", w.Code, w.Body.String())
	}
	var page model.BioPage
	bioEnvelope(t, w, &page)
	if page.ID == 0 || page.Slug != "about-me" || page.Theme != "dark" || len(page.Links) != 2 {
		t.Fatalf("unexpected created page: %+v", page)
	}
	firstID, secondID := page.Links[0].ID, page.Links[1].ID

	// Duplicate slug -> 409.
	if w := doJSON(r, http.MethodPost, "/admin/api/bio-pages", createBody); w.Code != http.StatusConflict {
		t.Errorf("duplicate slug = %d, want 409", w.Code)
	}
	// Invalid payload -> 400; malformed JSON -> 400.
	if w := doJSON(r, http.MethodPost, "/admin/api/bio-pages", `{"slug":"x"}`); w.Code != http.StatusBadRequest {
		t.Errorf("invalid create = %d, want 400", w.Code)
	}
	if w := doJSON(r, http.MethodPost, "/admin/api/bio-pages", `{bad`); w.Code != http.StatusBadRequest {
		t.Errorf("bad json = %d, want 400", w.Code)
	}

	// Public view: 200 escaped HTML, increments views.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/bio/about-me", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "About &lt;Me&gt;") ||
		!strings.Contains(w.Body.String(), "/bio/about-me/go/"+fmt.Sprint(firstID)) ||
		strings.Contains(w.Body.String(), "About <Me>") {
		t.Fatalf("public view unexpected: %d body=%.300s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "text/html") {
		t.Errorf("content-type = %q", w.Header().Get("Content-Type"))
	}
	// Unknown / malformed slug -> 404 branded page.
	for _, bad := range []string{"/bio/nope-nope", "/bio/Bad_Slug"} {
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, bad, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", bad, w.Code)
		}
	}

	// Public Go counts the click and redirects.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/bio/about-me/go/%d", firstID), nil))
	if w.Code != http.StatusFound || w.Header().Get("Location") != "https://93.184.216.34/one" {
		t.Fatalf("go = %d location=%q", w.Code, w.Header().Get("Location"))
	}
	// Wrong slug / bad id / missing id -> 404.
	for _, path := range []string{
		fmt.Sprintf("/bio/wrong-slug/go/%d", firstID),
		"/bio/about-me/go/999999",
		"/bio/about-me/go/notanid",
	} {
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", path, w.Code)
		}
	}

	// List reflects counts/clicks/views.
	w = doJSON(r, http.MethodGet, "/admin/api/bio-pages", "")
	var list []model.BioPage
	bioEnvelope(t, w, &list)
	if len(list) != 1 || list[0].LinkCount != 2 || list[0].ClickTotal != 1 || list[0].Views < 1 {
		t.Fatalf("list aggregate mismatch: %+v", list)
	}

	// Get loads ordered links.
	w = doJSON(r, http.MethodGet, fmt.Sprintf("/admin/api/bio-pages/%d", page.ID), "")
	var got model.BioPage
	bioEnvelope(t, w, &got)
	if len(got.Links) != 2 || got.Links[0].ID != firstID || got.LinkCount != 2 || got.ClickTotal != 1 {
		t.Fatalf("get mismatch: %+v", got)
	}
	// Unknown id / bad id -> 404.
	for _, path := range []string{"/admin/api/bio-pages/9999", "/admin/api/bio-pages/abc"} {
		if w := doJSON(r, http.MethodGet, path, ""); w.Code != http.StatusNotFound {
			t.Errorf("get %s = %d, want 404", path, w.Code)
		}
	}

	// Update: keep link 1 (click preserved), drop link 2, add a new link, block all.
	updateBody := jsonBody(t, map[string]interface{}{
		"slug": "about-me", "title": "New Title", "bio": "updated", "avatar_url": "/public/og-images/abcdefghijklmnopqrstuvwx",
		"theme": "auto", "published": false,
		"links": []map[string]interface{}{
			{"id": firstID, "title": "Site 2", "url": "https://93.184.216.34/one-new", "description": "first-updated"},
			{"id": 88888, "title": "Fresh", "url": "https://93.184.216.34/three", "description": ""},
		},
	})
	w = doJSON(r, http.MethodPut, fmt.Sprintf("/admin/api/bio-pages/%d", page.ID), updateBody)
	if w.Code != http.StatusOK {
		t.Fatalf("update = %d body=%s", w.Code, w.Body.String())
	}
	var updated model.BioPage
	bioEnvelope(t, w, &updated)
	if updated.Published || updated.Title != "New Title" || len(updated.Links) != 2 || updated.Links[0].ID != firstID || updated.Links[0].Clicks != 1 {
		t.Fatalf("updated page mismatch: %+v", updated)
	}
	if updated.Links[0].Title != "Site 2" || updated.Links[1].Title != "Fresh" {
		t.Fatalf("updated link order mismatch: %+v", updated.Links)
	}
	var oldLink model.BioLink
	if err := db.First(&oldLink, secondID).Error; err == nil {
		t.Error("removed link should be deleted")
	}

	// Unpublished page -> public 404.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/bio/about-me", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("unpublished view = %d, want 404", w.Code)
	}

	// Update without links keeps links; duplicate slug conflict; unknown/malformed.
	keepBody := jsonBody(t, map[string]interface{}{"slug": "about-me", "title": "Keep", "bio": "", "published": true})
	w = doJSON(r, http.MethodPut, fmt.Sprintf("/admin/api/bio-pages/%d", page.ID), keepBody)
	if w.Code != http.StatusOK {
		t.Fatalf("update keep = %d body=%s", w.Code, w.Body.String())
	}
	bioEnvelope(t, w, &updated)
	if len(updated.Links) != 2 {
		t.Errorf("update without links should keep existing links, got %d", len(updated.Links))
	}
	if w := doJSON(r, http.MethodPut, fmt.Sprintf("/admin/api/bio-pages/%d", page.ID), `{bad`); w.Code != http.StatusBadRequest {
		t.Errorf("update bad json = %d", w.Code)
	}
	if w := doJSON(r, http.MethodPut, fmt.Sprintf("/admin/api/bio-pages/%d", page.ID), `{"slug":"a","title":"t"}`); w.Code != http.StatusBadRequest {
		t.Errorf("update invalid slug = %d", w.Code)
	}
	if w := doJSON(r, http.MethodPut, "/admin/api/bio-pages/9999", keepBody); w.Code != http.StatusNotFound {
		t.Errorf("update unknown = %d", w.Code)
	}
	// Conflict slug on update with a second page.
	w = doJSON(r, http.MethodPost, "/admin/api/bio-pages", jsonBody(t, map[string]interface{}{
		"slug": "second", "title": "Second", "published": true,
	}))
	var second model.BioPage
	bioEnvelope(t, w, &second)
	if w := doJSON(r, http.MethodPut, fmt.Sprintf("/admin/api/bio-pages/%d", second.ID), keepBody); w.Code != http.StatusConflict {
		t.Errorf("update slug conflict = %d, want 409", w.Code)
	}

	// Workspace isolation: a page in workspace 2 is invisible from workspace 1.
	other := model.BioPage{WorkspaceID: 2, Slug: "other-ws", Title: "Other", Theme: "light", Published: true}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("seed other ws: %v", err)
	}
	w = doJSON(r, http.MethodGet, "/admin/api/bio-pages", "")
	var ws1List []model.BioPage
	bioEnvelope(t, w, &ws1List)
	for _, p := range ws1List {
		if p.ID == other.ID {
			t.Error("workspace 1 list leaked workspace 2 page")
		}
	}
	if w := doJSON(r, http.MethodPut, fmt.Sprintf("/admin/api/bio-pages/%d", other.ID), keepBody); w.Code != http.StatusNotFound {
		t.Errorf("cross-workspace update = %d, want 404", w.Code)
	}
	if w := doJSON(r, http.MethodDelete, fmt.Sprintf("/admin/api/bio-pages/%d", other.ID), ""); w.Code != http.StatusNotFound {
		t.Errorf("cross-workspace delete = %d, want 404", w.Code)
	}

	// Delete existing page, then delete again -> 404.
	w = doJSON(r, http.MethodDelete, fmt.Sprintf("/admin/api/bio-pages/%d", page.ID), "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete = %d body=%s", w.Code, w.Body.String())
	}
	var linkCount int64
	db.Model(&model.BioLink{}).Where("bio_page_id = ?", page.ID).Count(&linkCount)
	if linkCount != 0 {
		t.Errorf("deleted page still has %d links", linkCount)
	}
	if w := doJSON(r, http.MethodDelete, fmt.Sprintf("/admin/api/bio-pages/%d", page.ID), ""); w.Code != http.StatusNotFound {
		t.Errorf("delete again = %d, want 404", w.Code)
	}
	if w := doJSON(r, http.MethodDelete, "/admin/api/bio-pages/abc", ""); w.Code != http.StatusNotFound {
		t.Errorf("delete bad id = %d, want 404", w.Code)
	}
}
