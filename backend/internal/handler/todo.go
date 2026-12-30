package handler

import (
	"net/http"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type TodoHandler struct {
	svc service.TodoService
}

func NewTodoHandler(svc service.TodoService) *TodoHandler {
	return &TodoHandler{svc: svc}
}

func (h *TodoHandler) Summary(c *gin.Context) {
	summary, err := h.svc.Summary(workspaceID(c))
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "todo query failed")
		return
	}
	pkg.Success(c, filterTodoByPermission(c, summary, false))
}
