package handler

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// SearchProvider is the slice of service.SearchService the handler needs
// (interface so handler tests run without a database).
type SearchProvider interface {
	Search(query string, perms []string, super bool, workspaceID uint64) (*service.SearchResult, error)
}

type SearchHandler struct {
	svc SearchProvider
}

func NewSearchHandler(svc SearchProvider) *SearchHandler {
	return &SearchHandler{svc: svc}
}

// Search is the global admin search endpoint (GET /admin/api/search?q=…).
// Requires authentication only; the service filters each resource group by the
// caller's RBAC permissions. Queries shorter than two characters return an
// empty result instead of scanning the tables.
func (h *SearchHandler) Search(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if utf8.RuneCountInString(q) < 2 {
		pkg.Success(c, &service.SearchResult{Query: q, Groups: []service.SearchGroup{}})
		return
	}
	if h.svc == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "搜索服务不可用")
		return
	}
	var perms []string
	if v, ok := c.Get("permissions"); ok {
		perms, _ = v.([]string)
	}
	super := false
	if v, ok := c.Get("roles"); ok {
		if roles, ok := v.([]string); ok {
			for _, r := range roles {
				if r == "super_admin" {
					super = true
					break
				}
			}
		}
	}
	res, err := h.svc.Search(q, perms, super, workspaceID(c))
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "搜索失败，请稍后重试")
		return
	}
	pkg.Success(c, res)
}
