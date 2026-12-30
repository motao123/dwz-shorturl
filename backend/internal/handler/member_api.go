package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type MemberApiHandler struct {
	svc service.MemberApiService
}

func NewMemberApiHandler(svc service.MemberApiService) *MemberApiHandler {
	return &MemberApiHandler{svc: svc}
}

type MemberCreateLinkRequest struct {
	URL        string `json:"url" binding:"required"`
	Title      string `json:"title"`
	GroupName  string `json:"group_name"`
	Custom     string `json:"custom"`
	ExpireDays int    `json:"expire_days"`
	Password   string `json:"password"`
	// DomainID: 管理端配置的域名池域名。nil 表示使用主域名。
	DomainID *uint64 `json:"domain_id"`
	// StartAt/MaxVisits: optional activation time and redirect cap.
	StartAt   string `json:"start_at"`
	MaxVisits *int64 `json:"max_visits"`
	// v1.24 增长能力（与管理台 / 公开 API 对齐）：查询参数透传、Open Graph
	// 链接预览与转化追踪。
	ForwardQuery  bool   `json:"forward_query"`
	ForwardPath   bool   `json:"forward_path"`
	OGTitle       string `json:"og_title"`
	OGDescription string `json:"og_description"`
	OGImage       string `json:"og_image"`
	ConvTrack     bool   `json:"conv_track"`
	// v1.40 标签：本次创建要附加的工作区标签 ID。
	TagIDs []uint64 `json:"tag_ids"`
}

func (h *MemberApiHandler) Me(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	member, err := h.svc.Me(memberID)
	if err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "member not found")
		return
	}
	pkg.Success(c, member)
}

func (h *MemberApiHandler) ExportLinks(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	data, err := h.svc.ExportLinks(memberID)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "export failed")
		return
	}
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="my_links.csv"`)
	c.Data(http.StatusOK, "text/csv; charset=utf-8", data)
}

func (h *MemberApiHandler) Summary(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	summary, err := h.svc.Summary(memberID)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "query failed")
		return
	}
	pkg.Success(c, summary)
}

// memberOverviewDays normalises the legacy days parameter (7 / 30 / 90; any
// other value keeps the historical fallback of 7 days).
func memberOverviewDays(c *gin.Context) int {
	days := 7
	if raw := c.Query("days"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && (v == 30 || v == 90) {
			days = v
		}
	}
	return days
}

// Overview returns the member's data center analytics (trend, previous-period
// comparison, top links, referrer/device/browser/country breakdowns) scoped to
// their own links. v1.26 adds `days=90` and an explicit inclusive `from`/`to`
// date range (YYYY-MM-DD, max 366 days).
func (h *MemberApiHandler) Overview(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	overview, err := h.svc.OverviewRange(memberID, memberOverviewDays(c), c.Query("from"), c.Query("to"))
	if err != nil {
		if errors.Is(err, service.ErrInvalidOverviewRange) {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "query failed")
		return
	}
	pkg.Success(c, overview)
}

// ExportStats downloads the member data center as CSV (UTF-8 BOM) using the
// same range parameters as Overview: days=7|30|90 or from=&to=.
func (h *MemberApiHandler) ExportStats(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	overview, err := h.svc.OverviewRange(memberID, memberOverviewDays(c), c.Query("from"), c.Query("to"))
	if err != nil {
		if errors.Is(err, service.ErrInvalidOverviewRange) {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "query failed")
		return
	}
	var b strings.Builder
	b.WriteString("\xEF\xBB\xBF") // UTF-8 BOM so Excel opens Chinese correctly
	b.WriteString("DWZ 会员数据导出\n")
	b.WriteString("指标,值\n")
	b.WriteString("统计区间," + overview.From + " ~ " + overview.To + "\n")
	b.WriteString("统计天数," + strconv.Itoa(overview.Days) + "\n")
	b.WriteString("短链总数," + strconv.FormatInt(overview.TotalLinks, 10) + "\n")
	b.WriteString("累计点击," + strconv.FormatInt(overview.TotalClicks, 10) + "\n")
	b.WriteString("周期内点击," + strconv.FormatInt(overview.PeriodClicks, 10) + "\n")
	b.WriteString("上期点击," + strconv.FormatInt(overview.PreviousClicks, 10) + "\n")
	change := "—"
	if overview.ChangePercent != nil {
		change = strconv.FormatFloat(*overview.ChangePercent, 'f', 1, 64) + "%"
	}
	b.WriteString("环比变化," + change + "\n")
	b.WriteString("\n点击趋势\n日期,点击\n")
	for _, p := range overview.Trend {
		b.WriteString(p.Date + "," + strconv.FormatInt(p.Clicks, 10) + "\n")
	}
	b.WriteString("\n点击 Top 10\n排名,短码,标题,短链,点击\n")
	for i, u := range overview.Top {
		b.WriteString(strconv.Itoa(i+1) + "," + csvCell(u.UID) + "," + csvCell(u.Title) + "," +
			csvCell(u.ShortURL) + "," + strconv.FormatInt(u.Clicks, 10) + "\n")
	}
	writeBreakdown := func(title, column string, items []service.MemberDevice) {
		b.WriteString("\n" + title + "\n" + column + ",点击\n")
		for _, item := range items {
			b.WriteString(csvCell(item.Device) + "," + strconv.FormatInt(item.Count, 10) + "\n")
		}
	}
	writeBreakdown("来源类型分布", "来源类型", overview.ReferrerTypes)
	writeBreakdown("访问设备分布", "设备", overview.Devices)
	writeBreakdown("浏览器分布", "浏览器", overview.Browsers)
	writeBreakdown("国家/地区分布", "国家/地区", overview.Countries)

	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="member_stats.csv"`)
	c.Data(http.StatusOK, "text/csv; charset=utf-8", []byte(b.String()))
}

func (h *MemberApiHandler) ListLinks(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	page, perPage := pkg.ParsePagination(c)
	tagIDs := parseTagIDsQuery(c.Query("tag_ids"))
	list, total, err := h.svc.ListLinks(memberID, page, perPage, c.Query("keyword"), c.Query("status"), c.Query("group"), tagIDs)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "query failed")
		return
	}
	pkg.Paginated(c, list, total, page, perPage)
}

func (h *MemberApiHandler) CreateLink(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	var req MemberCreateLinkRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "url 不能为空")
		return
	}
	linkOpts, optErr := parseCreateLinkOptions(req.StartAt, req.MaxVisits)
	if optErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, optErr.Error())
		return
	}
	if growthErr := applyGrowthCreate(&linkOpts, growthFields{
		ForwardQuery:  req.ForwardQuery,
		ForwardPath:   req.ForwardPath,
		OGTitle:       req.OGTitle,
		OGDescription: req.OGDescription,
		OGImage:       req.OGImage,
		ConvTrack:     req.ConvTrack,
	}); growthErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, growthErr.Error())
		return
	}
	linkOpts.TagIDs = req.TagIDs
	record, err := h.svc.CreateLinkWithOptions(memberID, req.URL, req.Title, req.Custom, req.ExpireDays, c.ClientIP(), req.Password, req.DomainID, linkOpts, req.GroupName)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, gin.H{
		"id":        record.ID,
		"uid":       record.UID,
		"short_url": record.ShortURL,
		"long_url":  record.LongURL,
		"title":     record.Title,
	})
}

func (h *MemberApiHandler) GetLinkStats(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	// The route param is :id since v1.24 (gin forbids mixing :uid and :id under
	// the same /links prefix); accept the legacy name for direct callers.
	uid := c.Param("id")
	if uid == "" {
		uid = c.Param("uid")
	}
	if uid == "" {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid uid")
		return
	}
	stat, err := h.svc.GetLinkStats(memberID, uid)
	if err != nil {
		if errors.Is(err, service.ErrMemberLinkNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "link not found")
			return
		}
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, stat)
}

type ForgotPasswordRequest struct {
	Email string `json:"email" binding:"required,email"`
}

type SendVerificationRequest struct {
	Email string `json:"email" binding:"required,email"`
}

type VerifyEmailRequest struct {
	Token string `json:"token" binding:"required"`
}

func (h *MemberApiHandler) SendVerification(c *gin.Context) {
	var req SendVerificationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请填写邮箱")
		return
	}
	if err := h.svc.SendVerification(req.Email); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, gin.H{"sent": true})
}

func (h *MemberApiHandler) VerifyEmail(c *gin.Context) {
	var req VerifyEmailRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "token 不能为空")
		return
	}
	if err := h.svc.VerifyEmail(req.Token); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, nil)
}

type MemberResetPasswordRequest struct {
	Token    string `json:"token" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// RequestPasswordReset sends a reset email (public, no auth).
func (h *MemberApiHandler) RequestPasswordReset(c *gin.Context) {
	var req ForgotPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请填写邮箱")
		return
	}
	if err := h.svc.RequestPasswordReset(req.Email); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	// 统一成功，避免枚举
	pkg.Success(c, gin.H{"sent": true})
}

func (h *MemberApiHandler) ResetPassword(c *gin.Context) {
	var req MemberResetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "token and password are required")
		return
	}
	if err := h.svc.ResetPassword(req.Token, req.Password); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, nil)
}

type FetchTitleRequest struct {
	URL string `json:"url" binding:"required"`
}

func (h *MemberApiHandler) FetchTitle(c *gin.Context) {
	var req FetchTitleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "url 不能为空")
		return
	}
	title, err := h.svc.FetchTitle(req.URL)
	if err != nil {
		var titleErr *service.TitleFetchError
		if errors.As(err, &titleErr) {
			code := pkg.CodeBadRequest
			switch {
			case titleErr.HTTPStatus >= 500:
				code = pkg.CodeInternalError
			case titleErr.HTTPStatus == http.StatusUnprocessableEntity:
				code = pkg.CodeValidation
			}
			pkg.Fail(c, titleErr.HTTPStatus, code, titleErr.Message)
			return
		}
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, gin.H{"title": title})
}

type MemberImportRequest struct {
	Content string `json:"content" binding:"required"`
}

func (h *MemberApiHandler) ImportLinks(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	var req MemberImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "content 不能为空")
		return
	}
	result, err := h.svc.ImportLinks(memberID, req.Content, c.ClientIP())
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, result)
}

// PreviewImportLinks validates a member CSV import without writing anything
// (v1.25 import wizard step 2). It accepts the same body as ImportLinks and
// shares parsing/limits with the real import.
func (h *MemberApiHandler) PreviewImportLinks(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	var req MemberImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "content 不能为空")
		return
	}
	result, err := h.svc.PreviewImportLinks(memberID, req.Content, c.ClientIP())
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, result)
}

type MemberBatchCreateRequest struct {
	URLs []string `json:"urls" binding:"required"`
}

func (h *MemberApiHandler) BatchCreateLinks(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	var req MemberBatchCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "urls 不能为空")
		return
	}
	// Same cap as the public batch endpoint: batch.max_urls (1..1000). It was
	// hard-coded to 100 here, so raising the admin setting had no effect on the
	// member console (#50/#63).
	if max := h.svc.BatchMaxURLs(); len(req.URLs) > max {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest,
			"too many urls; maximum is "+strconv.Itoa(max))
		return
	}
	results, err := h.svc.BatchCreateLinks(memberID, req.URLs, c.ClientIP())
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, results)
}

type RenewExpiringRequest struct {
	ExpireDays int `json:"expire_days"`
}

func (h *MemberApiHandler) RenewExpiring(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	var req RenewExpiringRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.ExpireDays <= 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "expire_days 不能为空")
		return
	}
	renewed, syncErr, err := h.svc.RenewExpiring(memberID, req.ExpireDays)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	// Renewals are already persisted locally; a partial mirror failure is
	// reported so the member knows some links may still fail on the PHP path.
	payload := gin.H{"renewed": renewed}
	if syncErr != nil {
		payload["public_sync_failed"] = true
		payload["sync_failed_uids"] = syncErr.UIDs
		payload["warning"] = syncErr.Error()
	}
	pkg.Success(c, payload)
}

type MemberUpdateLinkRequest struct {
	LongURL string `json:"long_url"`
	// Title is a three-state pointer: omitted keeps the current title, "" clears
	// it and any other value replaces it.
	Title      *string `json:"title"`
	ExpireDays *int    `json:"expire_days"`
	// Password follows the same three-state convention: nil keeps the current
	// protection, "" clears it, non-empty sets a new access password.
	Password *string `json:"password"`
	// v1.24 增长能力（三态：nil=不修改；空串/false 之外的显式值才修改）。
	ForwardQuery  *bool   `json:"forward_query"`
	ForwardPath   *bool   `json:"forward_path"`
	OGTitle       *string `json:"og_title"`
	OGDescription *string `json:"og_description"`
	OGImage       *string `json:"og_image"`
	ConvTrack     *bool   `json:"conv_track"`
	// v1.40 标签（三态：nil=不修改；空数组=清空；非空=替换）
	TagIDs *[]uint64 `json:"tag_ids"`
}

func (h *MemberApiHandler) UpdateLink(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	var req MemberUpdateLinkRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid request")
		return
	}
	var updateOpts []service.LinkUpdateOptions
	var growth service.LinkUpdateOptions
	changed, growthErr := mergeGrowthUpdate(&growth, req.ForwardQuery, req.ForwardPath, req.OGTitle, req.OGDescription, req.OGImage, req.ConvTrack)
	if growthErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, growthErr.Error())
		return
	}
	if changed {
		updateOpts = []service.LinkUpdateOptions{growth}
	}
	if req.TagIDs != nil {
		o := service.LinkUpdateOptions{}
		if len(updateOpts) > 0 {
			o = updateOpts[0]
		}
		o.TagIDsSet = true
		o.TagIDs = *req.TagIDs
		updateOpts = []service.LinkUpdateOptions{o}
	}
	record, err := h.svc.UpdateLink(memberID, id, req.LongURL, req.Title, req.ExpireDays, req.Password, updateOpts...)
	if err != nil {
		if errors.Is(err, service.ErrMemberLinkNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "link not found")
			return
		}
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, record)
}

type UpdateLinkExpiryRequest struct {
	ExpireDays int `json:"expire_days"`
}

func (h *MemberApiHandler) UpdateLinkExpiry(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	var req UpdateLinkExpiryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid request")
		return
	}
	record, err := h.svc.UpdateLinkExpiry(memberID, id, req.ExpireDays)
	if err != nil {
		if errors.Is(err, service.ErrMemberLinkNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "link not found")
			return
		}
		// Local expiry is saved but the public mirror failed: return a partial
		// success so the member can trigger a manual retry if needed.
		var syncErr *service.PublicSyncError
		if errors.As(err, &syncErr) && record != nil {
			pkg.Success(c, gin.H{
				"id":                 record.ID,
				"uid":                record.UID,
				"expire_at":          record.ExpireAt,
				"public_sync_failed": true,
				"sync_failed_uids":   syncErr.UIDs,
				"warning":            syncErr.Error(),
			})
			return
		}
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, gin.H{
		"id":        record.ID,
		"uid":       record.UID,
		"expire_at": record.ExpireAt,
	})
}

func (h *MemberApiHandler) DeleteLink(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	if err := h.svc.DeleteLink(memberID, id); err != nil {
		if errors.Is(err, service.ErrMemberLinkNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "link not found")
			return
		}
		// Local delete succeeded but the public mirror failed: report a partial
		// success so the member is not told the delete outright failed, and the
		// compensation cron can retry the wjoy_log sync.
		var syncErr *service.PublicSyncError
		if errors.As(err, &syncErr) {
			pkg.Success(c, gin.H{
				"deleted":            true,
				"public_sync_failed": true,
				"sync_failed_uids":   syncErr.UIDs,
				"warning":            syncErr.Error(),
			})
			return
		}
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, gin.H{"deleted": true, "public_sync": true})
}

type MemberBatchRequest struct {
	IDs        []uint64 `json:"ids" binding:"required"`
	Action     string   `json:"action" binding:"required"`
	GroupName  string   `json:"group_name"`
	ExpireDays int      `json:"expire_days"`
}

// BatchLinks applies group / delete / renew to selected links owned by the member.
func (h *MemberApiHandler) BatchLinks(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	var req MemberBatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "ids 与 action 不能为空")
		return
	}
	affected, err := h.svc.BatchOperate(memberID, req.IDs, req.Action, req.GroupName, req.ExpireDays)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, gin.H{"affected": affected})
}

type MemberClaimRequest struct {
	Links []service.MemberClaimItem `json:"links" binding:"required,min=1,max=100"`
}

// ClaimLinks saves guest-created short links to the member's account.
// Each link must include the claim_token returned when it was created; a bare
// uid is rejected so knowing a public short code cannot take over a link.
func (h *MemberApiHandler) ClaimLinks(c *gin.Context) {
	memberID := c.GetUint64("member_id")
	var req MemberClaimRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "links 不能为空，且每项需包含 uid 与 claim_token")
		return
	}
	for _, item := range req.Links {
		if strings.TrimSpace(item.UID) == "" || strings.TrimSpace(item.ClaimToken) == "" {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "uid 与 claim_token 不能为空")
			return
		}
	}
	result, err := h.svc.ClaimLinks(memberID, req.Links)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, result)
}
