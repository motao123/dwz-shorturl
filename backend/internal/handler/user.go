package handler

import (
	"errors"
	"net/http"
	"strconv"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type UserHandler struct {
	svc      service.UserService
	auditSvc service.AuditService
	// sessions 查看 / 强制下线其他管理员的登录设备。
	sessions AdminSessionStore
	// require2FA reports the live mandatory admin 2FA policy. While on, TOTP
	// cannot be unbound (doing so would block the account's next sign-in).
	require2FA func() bool
	// stepUpRequired reports the high-risk step-up policy. While on, unbinding
	// TOTP would leave the account unable to pass re-verification.
	stepUpRequired func() bool
	// workspaces adds newly created administrators to the creator's workspace.
	workspaces interface {
		EnsureMember(workspaceID, userID uint64, role string) error
	}
}

// WithWorkspaceMembership wires workspace auto-membership for new users.
func (h *UserHandler) WithWorkspaceMembership(w interface {
	EnsureMember(workspaceID, userID uint64, role string) error
}) *UserHandler {
	h.workspaces = w
	return h
}

func NewUserHandler(svc service.UserService, auditSvc service.AuditService) *UserHandler {
	return &UserHandler{svc: svc, auditSvc: auditSvc}
}

// WithTwoFactorPolicy wires the mandatory admin 2FA policy into TOTP removal.
func (h *UserHandler) WithTwoFactorPolicy(fn func() bool) *UserHandler {
	h.require2FA = fn
	return h
}

// WithStepUpPolicy wires the high-risk step-up policy into TOTP removal.
func (h *UserHandler) WithStepUpPolicy(fn func() bool) *UserHandler {
	h.stepUpRequired = fn
	return h
}

// WithSessions wires admin device-session listing / revocation for users.
func (h *UserHandler) WithSessions(s AdminSessionStore) *UserHandler {
	h.sessions = s
	return h
}

type CreateUserRequest struct {
	Username    string   `json:"username" binding:"required,min=2,max=32"`
	Email       string   `json:"email" binding:"required,email"`
	Password    string   `json:"password" binding:"required,min=6"`
	DisplayName string   `json:"display_name"`
	RoleIDs     []uint64 `json:"role_ids"`
}

type UpdateUserRequest struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	AvatarURL   string `json:"avatar_url"`
	Status      *int8  `json:"status"`
}

type ResetPasswordRequest struct {
	Password string `json:"password" binding:"required,min=6"`
}

type AssignRolesRequest struct {
	RoleIDs []uint64 `json:"role_ids" binding:"required"`
}

// actorID returns the authenticated administrator's user id as set by the Auth
// middleware. 0 means "no identity" (internal call), which the service treats as
// unchecked — the HTTP surface always has an identity, so guards always apply.
func actorID(c *gin.Context) uint64 {
	if v, ok := c.Get("user_id"); ok {
		switch t := v.(type) {
		case uint64:
			return t
		case int:
			return uint64(t)
		case float64:
			return uint64(t)
		}
	}
	return 0
}

func (h *UserHandler) Create(c *gin.Context) {
	var req CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid request: "+err.Error())
		return
	}

	user, err := h.svc.Create(req.Username, req.Email, req.Password, req.DisplayName)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}

	// 创建时可顺带分配角色，避免调用方必须再补一次 /users/:id/roles。
	if len(req.RoleIDs) > 0 {
		if err := h.svc.AssignRolesAs(actorID(c), user.ID, req.RoleIDs); err != nil {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "user created but assign roles failed: "+err.Error())
			return
		}
	}

	// 新管理员默认加入创建者当前工作区（作为普通成员，后续可由工作区所有者调整）。
	if h.workspaces != nil {
		_ = h.workspaces.EnsureMember(workspaceID(c), user.ID, service.WorkspaceRoleMember)
	}
	auditLog(c, h.auditSvc, "user", "user_create", user.ID, `{"username":`+strconv.Quote(user.Username)+`}`)
	pkg.Success(c, user)
}

func (h *UserHandler) Update(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	var req UpdateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid request body")
		return
	}

	user, err := h.svc.UpdateAs(actorID(c), id, req.Email, req.DisplayName, req.AvatarURL, req.Status)
	if err != nil {
		pkg.Fail(c, guardStatus(err), pkg.CodeForbidden, err.Error())
		return
	}

	auditLog(c, h.auditSvc, "user", "user_update", id, "")
	pkg.Success(c, user)
}

func (h *UserHandler) Delete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	if err := h.svc.DeleteAs(actorID(c), id); err != nil {
		pkg.Fail(c, guardStatus(err), pkg.CodeForbidden, err.Error())
		return
	}

	auditLog(c, h.auditSvc, "user", "user_delete", id, "")
	pkg.Success(c, nil)
}

func (h *UserHandler) GetByID(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	user, err := h.svc.GetByID(id)
	if err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "user not found")
		return
	}

	pkg.Success(c, user)
}

func (h *UserHandler) List(c *gin.Context) {
	page, perPage := pkg.ParsePagination(c)
	keyword := c.Query("keyword")

	list, total, err := h.svc.List(page, perPage, keyword)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "query failed")
		return
	}

	pkg.Paginated(c, list, total, page, perPage)
}

// TotpStatus reports whether the user has 2FA enabled.
func (h *UserHandler) TotpStatus(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	enabled, err := h.svc.TotpStatus(id)
	if err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "user not found")
		return
	}
	pkg.Success(c, gin.H{"enabled": enabled})
}

// ProvisionTotp generates a fresh TOTP secret + otpauth URI for enrollment.
// The secret is NOT persisted until EnableTotp validates a code.
func (h *UserHandler) ProvisionTotp(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	secret, uri, err := h.svc.ProvisionTotp(id)
	if err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "user not found")
		return
	}
	pkg.Success(c, gin.H{"secret": secret, "uri": uri})
}

// EnableTotp validates a TOTP code against the provisioned secret and persists it.
type EnableTotpRequest struct {
	Code   string `json:"code" binding:"required"`
	Secret string `json:"secret" binding:"required"`
}

func (h *UserHandler) EnableTotp(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	var req EnableTotpRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "code and secret are required")
		return
	}
	if err := h.svc.EnableTotpAs(actorID(c), id, req.Code, req.Secret); err != nil {
		pkg.Fail(c, guardStatus(err), pkg.CodeForbidden, err.Error())
		return
	}
	auditLog(c, h.auditSvc, "user", "user_totp_enable", id, "")
	pkg.Success(c, nil)
}

// DisableTotp clears the user's TOTP secret (2FA off).
func (h *UserHandler) DisableTotp(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	if (h.require2FA != nil && h.require2FA()) || (h.stepUpRequired != nil && h.stepUpRequired()) {
		pkg.Fail(c, http.StatusUnprocessableEntity, pkg.CodeValidation, "已开启安全策略（强制两步验证或高风险操作二次验证），关闭对应策略前不可解绑动态口令")
		return
	}
	if err := h.svc.DisableTotpAs(actorID(c), id); err != nil {
		pkg.Fail(c, guardStatus(err), pkg.CodeForbidden, err.Error())
		return
	}
	auditLog(c, h.auditSvc, "user", "user_totp_disable", id, "")
	pkg.Success(c, nil)
}

func (h *UserHandler) ResetPassword(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	var req ResetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请填写密码（至少 6 位）")
		return
	}

	if err := h.svc.ResetPasswordAs(actorID(c), id, req.Password); err != nil {
		pkg.Fail(c, guardStatus(err), pkg.CodeForbidden, err.Error())
		return
	}

	auditLog(c, h.auditSvc, "user", "user_password_reset", id, "")
	pkg.Success(c, nil)
}

func (h *UserHandler) AssignRoles(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	var req AssignRolesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "role_ids 不能为空")
		return
	}

	if err := h.svc.AssignRolesAs(actorID(c), id, req.RoleIDs); err != nil {
		pkg.Fail(c, guardStatus(err), pkg.CodeForbidden, err.Error())
		return
	}

	auditLog(c, h.auditSvc, "user", "user_roles", id, "")
	pkg.Success(c, nil)
}

// guardStatus maps a privilege-guard error to 403 and everything else to 400.
func guardStatus(err error) int {
	if err == nil {
		return http.StatusOK
	}
	switch {
	case errors.Is(err, service.ErrPrivilegeEscalation),
		errors.Is(err, service.ErrSuperAdminOnly):
		return http.StatusForbidden
	}
	return http.StatusBadRequest
}
