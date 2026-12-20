package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type ruleFakeSvc struct {
	service.ShortUrlService
	record *model.ShortUrl
	err    error
}

func (f *ruleFakeSvc) WithWorkspace(uint64) service.ShortUrlService { return f }
func (f *ruleFakeSvc) GetByID(uint64) (*model.ShortUrl, error)      { return f.record, f.err }

func ruleTestRouter(h *LinkRuleHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/short-urls/:id/rules", h.List)
	r.PUT("/short-urls/:id/rules", h.Replace)
	return r
}

func TestLinkRuleStoreRowConversion(t *testing.T) {
	row := model.LinkRule{
		ID: 3, Priority: 20, Enabled: true, Name: "mobile", Action: "ab",
		TargetURL: "", Conditions: `{"devices":["mobile"],"languages":["zh"]}`,
		Targets: `[{"url":"https://example.com/a","weight":30},{"url":"https://example.com/b","weight":70}]`,
	}
	spec, ok := ruleRowToSpec(row)
	if !ok || spec.ID != 3 || len(spec.Conditions.Devices) != 1 || len(spec.Targets) != 2 || spec.Targets[1].Weight != 70 {
		t.Fatalf("unexpected spec: ok=%v %+v", ok, spec)
	}
	dto := linkRuleToDTO(row)
	if dto.ID != 3 || dto.Action != "ab" || len(dto.Conditions.Languages) != 1 || len(dto.Targets) != 2 {
		t.Fatalf("unexpected dto: %+v", dto)
	}
	// Empty JSON columns are legal (no conditions / no targets).
	spec, ok = ruleRowToSpec(model.LinkRule{ID: 4, Enabled: true, Action: "redirect", TargetURL: "https://example.com"})
	if !ok || spec.ID != 4 || len(spec.Conditions.Devices) != 0 {
		t.Fatalf("empty columns should parse: ok=%v %+v", ok, spec)
	}
	// Corrupt JSON must be skipped rather than panic.
	if _, ok := ruleRowToSpec(model.LinkRule{ID: 5, Conditions: "{bad"}); ok {
		t.Error("corrupt conditions must be rejected")
	}
	if _, ok := ruleRowToSpec(model.LinkRule{ID: 6, Targets: "[bad"}); ok {
		t.Error("corrupt targets must be rejected")
	}
}

func TestLinkRuleStoreNilSafety(t *testing.T) {
	var store *LinkRuleStore
	if target, id := store.Evaluate("abc123", pkg.RedirectContext{}); target != "" || id != 0 {
		t.Errorf("nil store must not match: %q %d", target, id)
	}
	store.Invalidate("abc123") // must not panic
	if _, err := store.List(1); err == nil {
		t.Error("nil store List must fail")
	}
	if _, err := store.Replace(1, 1, "abc123", nil); err == nil {
		t.Error("nil store Replace must fail")
	}
	empty := &LinkRuleStore{}
	if _, err := empty.List(1); err == nil {
		t.Error("db-less store List must fail")
	}
	if _, err := empty.Replace(1, 1, "abc123", nil); err == nil {
		t.Error("db-less store Replace must fail")
	}
	if target, _ := empty.Evaluate("abc123", pkg.RedirectContext{}); target != "" {
		t.Error("db-less store must not match")
	}
}

func TestLinkRuleHandlerErrors(t *testing.T) {
	svc := &ruleFakeSvc{record: &model.ShortUrl{ID: 7, UID: "abc123", WorkspaceID: 1}}
	h := NewLinkRuleHandler(NewLinkRuleStore(nil, nil, nil), svc, nil)
	r := ruleTestRouter(h)

	// invalid id
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/short-urls/abc/rules", nil))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "40000") {
		t.Errorf("GET invalid id: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/short-urls/abc/rules", strings.NewReader(`{"rules":[]}`)))
	if w.Code != http.StatusBadRequest {
		t.Errorf("PUT invalid id: %d %s", w.Code, w.Body.String())
	}

	// store without db -> 500 after ownership lookup succeeds
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/short-urls/7/rules", nil))
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "failed to load rules") {
		t.Errorf("GET store error: %d %s", w.Code, w.Body.String())
	}

	// malformed body
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/short-urls/7/rules", strings.NewReader(`{"rules":`)))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "42200") {
		t.Errorf("PUT malformed body: %d %s", w.Code, w.Body.String())
	}

	// structural validation error (missing target)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/short-urls/7/rules", strings.NewReader(`{"rules":[{"enabled":true,"action":"redirect"}]}`)))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "目标地址") {
		t.Errorf("PUT validation error: %d %s", w.Code, w.Body.String())
	}

	// SSRF-safe URL validation: an unsupported scheme is rejected before any
	// store write (and without DNS lookups).
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/short-urls/7/rules", strings.NewReader(`{"rules":[{"enabled":true,"priority":10,"action":"redirect","target_url":"ftp://example.com/x"}]}`)))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "跳转目标地址不可用") {
		t.Errorf("PUT unsafe target: %d %s", w.Code, w.Body.String())
	}

	// ownership failure -> 404 for both verbs
	svc.err = errors.New("not found")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/short-urls/7/rules", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("GET missing link: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/short-urls/7/rules", strings.NewReader(`{"rules":[]}`)))
	if w.Code != http.StatusNotFound {
		t.Errorf("PUT missing link: %d %s", w.Code, w.Body.String())
	}

	// store failure on save (no db) -> 500
	svc.err = nil
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/short-urls/7/rules", strings.NewReader(`{"rules":[]}`)))
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "failed to save rules") {
		t.Errorf("PUT store failure: %d %s", w.Code, w.Body.String())
	}
}

func TestRedirectResolveTargetWithNilRules(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/r/abc123?utm_source=wechat", nil)

	h := &RedirectHandler{}
	if got := h.resolveRedirectTarget(c, nil, "abc123"); got != "" {
		t.Errorf("nil record must return empty target, got %q", got)
	}
	rec := &model.ShortUrl{UID: "abc123", LongURL: "https://example.com/default"}
	if got := h.resolveRedirectTarget(c, rec, "abc123"); got != "https://example.com/default" {
		t.Errorf("no rule store must keep default target, got %q", got)
	}
	if got := h.countryFor("203.0.113.45"); got != "" {
		t.Errorf("no click queue must return empty country, got %q", got)
	}
	h.SetLinkRules(nil)
	rec2 := &model.ShortUrl{UID: "abc123", LongURL: "https://example.com/default"}
	if got := h.resolveRedirectTarget(c, rec2, "abc123"); got != "https://example.com/default" {
		t.Errorf("nil rule store must keep default target, got %q", got)
	}
}

func TestLinkRuleDTOsEmpty(t *testing.T) {
	if out := linkRuleDTOs(nil); out == nil || len(out) != 0 {
		t.Errorf("nil rows should map to empty non-nil slice, got %#v", out)
	}
}
