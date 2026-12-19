package middleware

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func runWorkspaceContext(t *testing.T, resolver WorkspaceResolver, header string) (*httptest.ResponseRecorder, *gin.Context) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	var captured *gin.Context
	r.GET("/scoped", func(c *gin.Context) {
		c.Set("user_id", uint64(7))
		c.Set("roles", []string{"admin"})
	}, WorkspaceContext(resolver), func(c *gin.Context) {
		captured = c
		c.Status(http.StatusOK)
	})
	req := httptest.NewRequest(http.MethodGet, "/scoped", nil)
	if header != "" {
		req.Header.Set("X-Workspace-Id", header)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w, captured
}

func TestWorkspaceContextFallsBackToDefaultWithoutResolver(t *testing.T) {
	w, c := runWorkspaceContext(t, nil, "")
	if w.Code != http.StatusOK || c == nil || c.GetUint64("workspace_id") != 1 {
		t.Fatalf("nil resolver: code=%d ctx=%v", w.Code, c)
	}
}

func TestWorkspaceContextResolvesAndSetsContext(t *testing.T) {
	var gotReq uint64
	var gotSuper bool
	resolver := func(userID uint64, super bool, requested uint64) (uint64, string, bool, error) {
		gotReq = requested
		gotSuper = super
		if requested == 99 {
			return 0, "", false, nil
		}
		return 5, "admin", true, nil
	}
	w, c := runWorkspaceContext(t, resolver, "5")
	if w.Code != http.StatusOK || c == nil {
		t.Fatalf("allowed: code=%d body=%s", w.Code, w.Body.String())
	}
	if gotReq != 5 || gotSuper || c.GetUint64("workspace_id") != 5 || c.GetString("workspace_role") != "admin" {
		t.Fatalf("unexpected resolution: req=%d super=%v ws=%d role=%q", gotReq, gotSuper, c.GetUint64("workspace_id"), c.GetString("workspace_role"))
	}

	w, c = runWorkspaceContext(t, resolver, "99")
	if w.Code != http.StatusForbidden || c != nil || !strings.Contains(w.Body.String(), "无权访问该工作区") {
		t.Fatalf("denied workspace: code=%d body=%s", w.Code, w.Body.String())
	}

	w, _ = runWorkspaceContext(t, resolver, "abc")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid header: code=%d", w.Code)
	}

	w, _ = runWorkspaceContext(t, func(uint64, bool, uint64) (uint64, string, bool, error) {
		return 0, "", false, errors.New("db down")
	}, "5")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("resolver error: code=%d", w.Code)
	}
}
