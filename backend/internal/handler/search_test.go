package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type fakeSearchProvider struct {
	gotQuery     string
	gotPerms     []string
	gotSuper     bool
	gotWorkspace uint64
	calls        int
	res          *service.SearchResult
	err          error
}

func (f *fakeSearchProvider) Search(query string, perms []string, super bool, workspaceID uint64) (*service.SearchResult, error) {
	f.calls++
	f.gotQuery, f.gotPerms, f.gotSuper = query, perms, super
	f.gotWorkspace = workspaceID
	return f.res, f.err
}

func searchCtx(method, path string, perms []string, roles []string) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, path, nil)
	if perms != nil {
		c.Set("permissions", perms)
	}
	if roles != nil {
		c.Set("roles", roles)
	}
	return c, w
}

func TestSearchRejectsTooShortQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeSearchProvider{res: &service.SearchResult{Groups: []service.SearchGroup{}}}
	h := NewSearchHandler(svc)
	for _, q := range []string{"", "a", " a "} {
		c, w := searchCtx(http.MethodGet, "/admin/api/search?q="+url.QueryEscape(q), []string{"*"}, []string{"admin"})
		h.Search(c)
		if w.Code != http.StatusOK || svc.calls != 0 {
			t.Fatalf("q=%q: status=%d calls=%d", q, w.Code, svc.calls)
		}
		var env struct {
			Code int                   `json:"code"`
			Data *service.SearchResult `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env.Data == nil || env.Data.Total != 0 || len(env.Data.Groups) != 0 {
			t.Fatalf("q=%q: unexpected payload %s", q, w.Body.String())
		}
	}
}

func TestSearchPassesPermissionsAndSuperFlag(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeSearchProvider{res: &service.SearchResult{
		Query: "abc", Total: 1,
		Groups: []service.SearchGroup{{Key: "short_urls", Label: "短链", Items: []service.SearchItem{{ID: 1, Title: "abc", Path: "/short-urls?keyword=abc"}}}},
	}}
	h := NewSearchHandler(svc)

	c, w := searchCtx(http.MethodGet, "/admin/api/search?q=abc", []string{"short_urls.read"}, []string{"operator"})
	h.Search(c)
	if w.Code != http.StatusOK || svc.calls != 1 || svc.gotQuery != "abc" || svc.gotSuper {
		t.Fatalf("status=%d calls=%d query=%q super=%v", w.Code, svc.calls, svc.gotQuery, svc.gotSuper)
	}
	if len(svc.gotPerms) != 1 || svc.gotPerms[0] != "short_urls.read" {
		t.Fatalf("perms = %v", svc.gotPerms)
	}
	if body := w.Body.String(); !strings.Contains(body, `"groups"`) || !strings.Contains(body, `"/short-urls?keyword=abc"`) {
		t.Fatalf("payload missing groups/path: %s", body)
	}

	c, _ = searchCtx(http.MethodGet, "/admin/api/search?q=abc", nil, []string{"super_admin"})
	h.Search(c)
	if !svc.gotSuper {
		t.Fatal("super_admin role must be forwarded as super=true")
	}

	svc.err = errors.New("db down")
	c, w = searchCtx(http.MethodGet, "/admin/api/search?q=abc", []string{"*"}, nil)
	h.Search(c)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("provider error status = %d", w.Code)
	}
}
