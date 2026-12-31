package handler

import (
	"net/http"
	"strconv"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type DomainHandler struct {
	svc      service.DomainService
	auditSvc service.AuditService
}

func NewDomainHandler(svc service.DomainService, auditSvc service.AuditService) *DomainHandler {
	return &DomainHandler{svc: svc, auditSvc: auditSvc}
}

// scoped returns the tenant-scoped domain service.
func (h *DomainHandler) scoped(c *gin.Context) service.DomainService {
	return h.svc.WithWorkspace(workspaceID(c))
}

type CreateDomainRequest struct {
	Domain   string `json:"domain" binding:"required"`
	Scheme   string `json:"scheme"`
	Name     string `json:"name"`
	Project  string `json:"project"`
	Priority int    `json:"priority"`
	// v1.41 special redirects: optional per-domain fallback targets (empty =
	// keep the historical 404/410 error pages).
	FallbackInvalidURL   string `json:"fallback_invalid_url"`
	FallbackExpiredURL   string `json:"fallback_expired_url"`
	FallbackExhaustedURL string `json:"fallback_exhausted_url"`
}

type UpdateDomainRequest struct {
	Domain   string `json:"domain"`
	Scheme   string `json:"scheme"`
	Name     string `json:"name"`
	Project  string `json:"project"`
	Status   *int8  `json:"status"`
	Priority *int   `json:"priority"`
	// v1.41 special redirects: omitted = unchanged, "" = clear, URL = 302 on
	// unknown/invalid code, expired link or exhausted visit cap respectively.
	FallbackInvalidURL   *string `json:"fallback_invalid_url"`
	FallbackExpiredURL   *string `json:"fallback_expired_url"`
	FallbackExhaustedURL *string `json:"fallback_exhausted_url"`
}

type BatchStatusRequest struct {
	IDs    []uint64 `json:"ids" binding:"required,min=1"`
	Status int8     `json:"status"`
}

// ActiveDomain is the public projection returned by the /active endpoint.
type ActiveDomain struct {
	ID       uint64 `json:"id"`
	Domain   string `json:"domain"`
	Scheme   string `json:"scheme"`
	Name     string `json:"name"`
	Priority int    `json:"priority"`
}

func (h *DomainHandler) List(c *gin.Context) {
	var status *int8
	if s := c.Query("status"); s != "" {
		if v, err := strconv.ParseInt(s, 10, 8); err == nil {
			st := int8(v)
			status = &st
		}
	}

	domains, err := h.scoped(c).List(status)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "query failed")
		return
	}

	pkg.Success(c, domains)
}

func (h *DomainHandler) GetByID(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	domain, err := h.scoped(c).GetByID(id)
	if err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "domain not found")
		return
	}

	pkg.Success(c, domain)
}

func (h *DomainHandler) Create(c *gin.Context) {
	var req CreateDomainRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请填写域名")
		return
	}

	domain, err := h.scoped(c).Create(req.Domain, req.Scheme, req.Name, req.Project, req.Priority, service.DomainFallbackSettings{
		InvalidURL:   req.FallbackInvalidURL,
		ExpiredURL:   req.FallbackExpiredURL,
		ExhaustedURL: req.FallbackExhaustedURL,
	})
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}

	auditLog(c, h.auditSvc, "domain", "domain_create", domain.ID, `{"domain":`+strconv.Quote(domain.Domain)+`}`)
	pkg.Success(c, domain)
}

func (h *DomainHandler) Update(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	var req UpdateDomainRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid request body")
		return
	}

	hasFallbackUpdate := req.FallbackInvalidURL != nil || req.FallbackExpiredURL != nil || req.FallbackExhaustedURL != nil
	var fallback service.DomainFallbackSettings
	if hasFallbackUpdate {
		// Merge omitted fallback fields with the current values so a partial
		// update never silently clears an existing fallback. The service still
		// validates everything before the single domain row write.
		current, gerr := h.scoped(c).GetByID(id)
		if gerr != nil {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, gerr.Error())
			return
		}
		fallback = service.DomainFallbackSettings{
			InvalidURL:   current.FallbackInvalidURL,
			ExpiredURL:   current.FallbackExpiredURL,
			ExhaustedURL: current.FallbackExhaustedURL,
		}
		// A fallback-only request (no base fields at all) must not wipe the
		// domain's name/project; Update sets those unconditionally.
		if req.Domain == "" && req.Scheme == "" && req.Name == "" && req.Project == "" && req.Status == nil && req.Priority == nil {
			req.Name = current.Name
			req.Project = current.Project
		}
		if req.FallbackInvalidURL != nil {
			fallback.InvalidURL = *req.FallbackInvalidURL
		}
		if req.FallbackExpiredURL != nil {
			fallback.ExpiredURL = *req.FallbackExpiredURL
		}
		if req.FallbackExhaustedURL != nil {
			fallback.ExhaustedURL = *req.FallbackExhaustedURL
		}
	}

	var domain *model.Domain
	if hasFallbackUpdate {
		domain, err = h.scoped(c).Update(id, req.Domain, req.Scheme, req.Name, req.Project, req.Status, req.Priority, fallback)
	} else {
		domain, err = h.scoped(c).Update(id, req.Domain, req.Scheme, req.Name, req.Project, req.Status, req.Priority)
	}
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}

	auditLog(c, h.auditSvc, "domain", "domain_update", id, "")
	if hasFallbackUpdate {
		auditLog(c, h.auditSvc, "domain", "domain_fallbacks_update", id,
			`{"invalid":`+strconv.FormatBool(fallback.InvalidURL != "")+
				`,"expired":`+strconv.FormatBool(fallback.ExpiredURL != "")+
				`,"exhausted":`+strconv.FormatBool(fallback.ExhaustedURL != "")+`}`)
	}
	pkg.Success(c, domain)
}

func (h *DomainHandler) Delete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	if err := h.scoped(c).Delete(id); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}

	auditLog(c, h.auditSvc, "domain", "domain_delete", id, "")
	pkg.Success(c, nil)
}

func (h *DomainHandler) Check(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	// Re-fetch after the (synchronous) check to return fresh statuses.
	if err := h.scoped(c).CheckDomain(id); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}

	auditLog(c, h.auditSvc, "domain", "domain_check", id, "")
	domain, err := h.scoped(c).GetByID(id)
	if err != nil {
		pkg.Success(c, gin.H{"id": id})
		return
	}

	pkg.Success(c, domain)
}

func (h *DomainHandler) BatchStatus(c *gin.Context) {
	var req BatchStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "ids 数组不能为空")
		return
	}

	var failed []uint64
	for _, id := range req.IDs {
		_, err := h.scoped(c).Update(id, "", "", "", "", &req.Status, nil)
		if err != nil {
			failed = append(failed, id)
		} else {
			auditLog(c, h.auditSvc, "domain", "domain_batch_status", id, `{"status":`+strconv.Itoa(int(req.Status))+`}`)
		}
	}

	pkg.Success(c, gin.H{
		"updated": len(req.IDs) - len(failed),
		"failed":  failed,
	})
}

// Active is a public endpoint returning the list of active domains with a
// minimal projection (id, domain, scheme, name, priority).
func (h *DomainHandler) Active(c *gin.Context) {
	active := int8(1)
	// Public route (no auth): expose the default workspace's active domains only.
	domains, err := h.svc.WithWorkspace(service.DefaultWorkspaceID).List(&active)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "query failed")
		return
	}

	list := make([]ActiveDomain, 0, len(domains))
	for _, d := range domains {
		scheme := d.Scheme
		if scheme == "" {
			scheme = "https"
		}
		list = append(list, ActiveDomain{
			ID:       d.ID,
			Domain:   d.Domain,
			Scheme:   scheme,
			Name:     d.Name,
			Priority: d.Priority,
		})
	}

	pkg.Success(c, list)
}
