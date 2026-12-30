package handler

import (
	"net/http"
	"time"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// NotificationSummary is the notification center payload derived from the
// live todo workbench. Only items with count > 0 that the caller may see are
// returned.
type NotificationSummary struct {
	Items       []service.TodoItem `json:"items"`
	Total       int64              `json:"total"`
	Pending     int                `json:"pending"`
	GeneratedAt time.Time          `json:"generated_at"`
}

// NotificationHandler serves GET /admin/api/notifications.
type NotificationHandler struct {
	todo service.TodoService
}

func NewNotificationHandler(todo service.TodoService) *NotificationHandler {
	return &NotificationHandler{todo: todo}
}

// notificationPermission maps a todo item key to the RBAC permission needed
// to see it in the notification center.
var notificationPermission = map[string]string{
	"violations":    "violations.read",
	"domain_ssl":    "domains.read",
	"webhooks":      "webhooks.read",
	"webhook_jobs":  "webhooks.read",
	"members":       "members.read",
	"expired_links": "short_urls.read",
	"link_health":   "short_urls.read",
	"mail_failed":   "monitor.read",
}

// filterTodoByPermission returns a copy of summary containing only items the
// caller has permission to see. dropZero removes all-clear rows (used by the
// notification bell, which only lists actionable items), while the dashboard
// workbench keeps zero-count rows for permitted modules so operators can see
// that everything is healthy.
func filterTodoByPermission(c *gin.Context, summary *service.TodoSummary, dropZero bool) *service.TodoSummary {
	out := &service.TodoSummary{Items: []service.TodoItem{}}
	if summary == nil {
		return out
	}
	out.GeneratedAt = summary.GeneratedAt
	for _, item := range summary.Items {
		if dropZero && item.Count <= 0 {
			continue
		}
		perm, known := notificationPermission[item.Key]
		if !known {
			continue
		}
		if !adminHasPermission(c, perm) {
			continue
		}
		out.Items = append(out.Items, item)
		out.Total += item.Count
	}
	return out
}

func adminHasPermission(c *gin.Context, required string) bool {
	if v, ok := c.Get("roles"); ok {
		if roles, ok := v.([]string); ok {
			for _, r := range roles {
				if r == "super_admin" {
					return true
				}
			}
		}
	}
	if v, ok := c.Get("permissions"); ok {
		if perms, ok := v.([]string); ok {
			for _, p := range perms {
				if p == required || p == "*" {
					return true
				}
			}
		}
	}
	return false
}

// List returns the caller's actionable notifications (unprocessed violations,
// expiring domain certificates, failed webhook deliveries, unverified members,
// stale expired links, broken destinations, failed mail deliveries).
func (h *NotificationHandler) List(c *gin.Context) {
	if h.todo == nil {
		pkg.Fail(c, http.StatusServiceUnavailable, pkg.CodeInternalError, "通知服务不可用")
		return
	}
	summary, err := h.todo.Summary(workspaceID(c))
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "通知查询失败")
		return
	}
	filtered := filterTodoByPermission(c, summary, true)
	out := NotificationSummary{
		Items:       filtered.Items,
		Total:       filtered.Total,
		GeneratedAt: filtered.GeneratedAt,
	}
	out.Pending = len(out.Items)
	pkg.Success(c, out)
}
