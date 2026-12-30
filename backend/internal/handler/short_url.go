package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type ShortUrlHandler struct {
	svc        service.ShortUrlService
	rl         *pkg.RateLimiter
	rlCfg      config.RateLimitConfig
	auditSvc   service.AuditService
	webhookSvc service.WebhookService
}

func NewShortUrlHandler(svc service.ShortUrlService, rl *pkg.RateLimiter, rlCfg config.RateLimitConfig, auditSvc service.AuditService, webhookSvc service.WebhookService) *ShortUrlHandler {
	return &ShortUrlHandler{svc: svc, rl: rl, rlCfg: rlCfg, auditSvc: auditSvc, webhookSvc: webhookSvc}
}

// scoped returns the short-URL service scoped to the request workspace.
func (h *ShortUrlHandler) scoped(c *gin.Context) service.ShortUrlService {
	return h.svc.WithWorkspace(workspaceID(c))
}

// scopedPublic returns the service scoped to the workspace owning the API key.
func (h *ShortUrlHandler) scopedPublic(c *gin.Context) service.ShortUrlService {
	return h.svc.WithWorkspace(apiKeyWorkspace(c))
}

type CreateShortUrlRequest struct {
	URL        string  `json:"url" binding:"required"`
	Custom     string  `json:"custom"`
	ExpireDays int     `json:"expire_days"`
	DomainID   *uint64 `json:"domain_id"`
	Password   string  `json:"password"`
	// StartAt delays activation (empty = active immediately; YYYY-MM-DD HH:MM:SS
	// or RFC3339). MaxVisits caps redirects (1 = one-time link; omitted = unlimited).
	StartAt   string `json:"start_at"`
	MaxVisits *int64 `json:"max_visits"`
	// v1.19 增长能力：查询参数透传与 Open Graph 链接预览
	ForwardQuery  bool   `json:"forward_query"`
	ForwardPath   bool   `json:"forward_path"`
	OGTitle       string `json:"og_title"`
	OGDescription string `json:"og_description"`
	OGImage       string `json:"og_image"`
	// v1.21 转化追踪：开启后跳转目标附带 dwz_cid 点击标识
	ConvTrack bool `json:"conv_track"`
	// v1.31 营销闭环：跳转中间页 + 图片像素信标
	InterstitialEnabled bool              `json:"interstitial_enabled"`
	InterstitialTitle   string            `json:"interstitial_title"`
	InterstitialMessage string            `json:"interstitial_message"`
	InterstitialDelay   int               `json:"interstitial_delay"`
	Pixels              []model.LinkPixel `json:"pixels"`
	// v1.32 internal memo
	Notes string `json:"notes"`
	// v1.40 link tags: existing workspace tag ids to attach on creation.
	TagIDs []uint64 `json:"tag_ids"`
}

type BatchCreateRequest struct {
	// No `max=100` binding here: the effective cap is the runtime switch
	// batch.max_urls (1..1000, default 100), and a static validator made the
	// admin setting unreachable — raising it to 500 still rejected at 101 (#50/#63).
	URLs     []string `json:"urls" binding:"required,min=1"`
	DomainID *uint64  `json:"domain_id"`
}

// batchMaxURLs resolves the effective per-request batch cap. Falls back to the
// documented default when no runtime config is attached (unit tests).
func batchMaxURLs(svc service.ShortUrlService) int {
	if svc != nil {
		if rc := svc.Settings(); rc != nil {
			return rc.BatchMaxURLs()
		}
	}
	return service.DefaultBatchMaxURLs()
}

type UpdateShortUrlRequest struct {
	LongURL    string  `json:"long_url"`
	Title      string  `json:"title"`
	ExpireDays *int    `json:"expire_days"`
	Status     *int8   `json:"status"`
	CategoryID *uint64 `json:"category_id"`
	DomainID   *uint64 `json:"domain_id"`
	// Password: 省略=不修改；"" = 清除密码；非空 = 设置新密码
	Password *string `json:"password"`
	// StartAt/MaxVisits: 省略=不修改；start_at="" 清除生效时间；max_visits=0 清除次数上限。
	StartAt   *string `json:"start_at"`
	MaxVisits *int64  `json:"max_visits"`
	// v1.19 增长能力（三态：nil=不修改；空串=清除）：
	ForwardQuery  *bool   `json:"forward_query"`
	ForwardPath   *bool   `json:"forward_path"`
	OGTitle       *string `json:"og_title"`
	OGDescription *string `json:"og_description"`
	OGImage       *string `json:"og_image"`
	ConvTrack     *bool   `json:"conv_track"`
	// v1.31 中间页与像素（三态：nil=不修改；空串/空数组=清除）
	InterstitialEnabled *bool              `json:"interstitial_enabled"`
	InterstitialTitle   *string            `json:"interstitial_title"`
	InterstitialMessage *string            `json:"interstitial_message"`
	InterstitialDelay   *int               `json:"interstitial_delay"`
	Pixels              *[]model.LinkPixel `json:"pixels"`
	// v1.32 内部备注（三态：nil=不修改；空串=清除）
	Notes *string `json:"notes"`
	// v1.40 标签（三态：nil=不修改；空数组=清空；非空=替换为指定标签）
	TagIDs *[]uint64 `json:"tag_ids"`
}

type BatchDeleteRequest struct {
	IDs []uint64 `json:"ids" binding:"required,min=1"`
}

// CheckLink performs a lightweight HEAD request to the short link's target to
// report whether it is currently reachable. Never mutates anything.
func (h *ShortUrlHandler) CheckLink(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	record, err := h.scoped(c).GetByID(id)
	if err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
		return
	}

	// P1-5: refuse to probe private/internal hosts. The URL is re-validated here
	// (it may predate creation-time checks), and the dialer additionally blocks
	// private IPs in case DNS rebinds between validation and connect.
	if err := service.ValidateURL(record.LongURL); err != nil {
		pkg.Success(c, gin.H{"id": id, "url": record.LongURL, "ok": false, "status": 0, "error": "url not allowed for health check"})
		return
	}
	// Redirects are capped at 3 hops: an unbounded 302 chain would otherwise
	// pin a connection slot until the 5s timeout expires.
	client := pkg.NewSafeHTTPClient(5 * time.Second)
	req, err := http.NewRequest(http.MethodHead, record.LongURL, nil)
	if err != nil {
		pkg.Success(c, gin.H{"id": id, "url": record.LongURL, "ok": false, "status": 0, "error": err.Error()})
		return
	}
	req.Header.Set("User-Agent", "dwz-shorturl-healthcheck/1.0")
	resp, err := client.Do(req)
	if err != nil {
		pkg.Success(c, gin.H{"id": id, "url": record.LongURL, "ok": false, "status": 0, "error": err.Error()})
		return
	}
	defer resp.Body.Close()
	ok := resp.StatusCode >= 200 && resp.StatusCode < 400
	pkg.Success(c, gin.H{"id": id, "url": record.LongURL, "ok": ok, "status": resp.StatusCode})
}

// parseCreateLinkOptions validates the optional scheduling/visit-cap fields
// shared by admin create and the API-key public create endpoint.
func parseCreateLinkOptions(startAt string, maxVisits *int64) (service.LinkOptions, error) {
	var opt service.LinkOptions
	t, err := pkg.ParseLinkStartAt(startAt)
	if err != nil {
		return opt, err
	}
	opt.StartAt = t
	if maxVisits != nil {
		if *maxVisits < 1 || *maxVisits > pkg.MaxVisitsLimit {
			return opt, errors.New("最大访问次数需为 1-1000000 的整数")
		}
		v := uint32(*maxVisits)
		opt.MaxVisits = &v
	}
	return opt, nil
}

// validateOGFields normalises and validates the optional link-preview (Open
// Graph) fields. The image URL goes through the same SSRF-safe validator as
// destination URLs so og:image cannot point at internal services.
func validateOGFields(title, description, image string) (string, string, string, error) {
	title = strings.TrimSpace(title)
	description = strings.TrimSpace(description)
	image = strings.TrimSpace(image)
	if utf8.RuneCountInString(title) > 120 {
		return "", "", "", errors.New("预览标题不能超过 120 个字符")
	}
	if utf8.RuneCountInString(description) > 255 {
		return "", "", "", errors.New("预览描述不能超过 255 个字符")
	}
	if len(image) > 2048 {
		return "", "", "", errors.New("预览图片地址不能超过 2048 个字符")
	}
	if image != "" && !isOwnOGImageURL(image) {
		if err := service.ValidateURL(image); err != nil {
			return "", "", "", errors.New("预览图片地址不可用：" + err.Error())
		}
	}
	return title, description, image, nil
}

// isOwnOGImageURL reports whether raw is an image URL produced by this
// deployment's own /public/og-images/<token> upload endpoint. Those URLs skip
// the generic SSRF host check: in local / intranet deployments the configured
// public base URL is a loopback or private address, and the URL the admin or
// member console just received from the upload API would otherwise be rejected
// when saved on a link. The token shape is validated and the host must match
// the configured public base exactly (never another internal host).
func isOwnOGImageURL(raw string) bool {
	baseURL := ""
	if cfg := config.Get(); cfg != nil {
		baseURL = cfg.Public.BaseURL
	}
	return isOwnOGImageURLFor(raw, baseURL)
}

// isOwnOGImageURLFor is the pure form of isOwnOGImageURL (explicit base URL)
// so the matching rules can be unit-tested without a loaded config.
func isOwnOGImageURLFor(raw, baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return false
	}
	const prefix = "/public/og-images/"
	if !strings.HasPrefix(u.Path, prefix) || !service.IsOGImageToken(strings.TrimPrefix(u.Path, prefix)) {
		return false
	}
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || base.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, base.Host)
}

// growthFields carries the v1.19/v1.21 link growth options shared by the admin
// console, the public API and the member console.
type growthFields struct {
	ForwardQuery  bool
	ForwardPath   bool
	OGTitle       string
	OGDescription string
	OGImage       string
	ConvTrack     bool
}

// applyGrowthCreate validates and copies growth options onto creation options.
func applyGrowthCreate(opt *service.LinkOptions, in growthFields) error {
	title, desc, img, err := validateOGFields(in.OGTitle, in.OGDescription, in.OGImage)
	if err != nil {
		return err
	}
	opt.ForwardQuery = in.ForwardQuery
	opt.ForwardPath = in.ForwardPath
	opt.OGTitle, opt.OGDescription, opt.OGImage = title, desc, img
	opt.ConvTrack = in.ConvTrack
	return nil
}

func applyCreateGrowthOptions(opt *service.LinkOptions, req CreateShortUrlRequest) error {
	return applyGrowthCreate(opt, growthFields{
		ForwardQuery:  req.ForwardQuery,
		ForwardPath:   req.ForwardPath,
		OGTitle:       req.OGTitle,
		OGDescription: req.OGDescription,
		OGImage:       req.OGImage,
		ConvTrack:     req.ConvTrack,
	})
}

// mergeGrowthUpdate merges optional growth fields into o using the shared
// three-state semantics (nil = unchanged, "" = clear). It reports whether any
// growth field was supplied so callers can keep an empty option slice intact.
func mergeGrowthUpdate(o *service.LinkUpdateOptions, forwardQuery *bool, forwardPath *bool, ogTitle, ogDescription, ogImage *string, convTrack *bool) (bool, error) {
	if forwardQuery == nil && forwardPath == nil && ogTitle == nil && ogDescription == nil && ogImage == nil && convTrack == nil {
		return false, nil
	}
	if forwardQuery != nil {
		o.ForwardQuerySet = true
		o.ForwardQuery = *forwardQuery
	}
	if forwardPath != nil {
		o.ForwardPathSet = true
		o.ForwardPath = *forwardPath
	}
	if convTrack != nil {
		o.ConvTrackSet = true
		o.ConvTrack = *convTrack
	}
	title, desc, img := "", "", ""
	if ogTitle != nil {
		title = *ogTitle
	}
	if ogDescription != nil {
		desc = *ogDescription
	}
	if ogImage != nil {
		img = *ogImage
	}
	title, desc, img, err := validateOGFields(title, desc, img)
	if err != nil {
		return false, err
	}
	if ogTitle != nil {
		o.OGTitleSet = true
		o.OGTitle = title
	}
	if ogDescription != nil {
		o.OGDescriptionSet = true
		o.OGDescription = desc
	}
	if ogImage != nil {
		o.OGImageSet = true
		o.OGImage = img
	}
	return true, nil
}

func applyUpdateGrowthOptions(opts []service.LinkUpdateOptions, req UpdateShortUrlRequest) ([]service.LinkUpdateOptions, error) {
	var o service.LinkUpdateOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	changed, err := mergeGrowthUpdate(&o, req.ForwardQuery, req.ForwardPath, req.OGTitle, req.OGDescription, req.OGImage, req.ConvTrack)
	if err != nil {
		return nil, err
	}
	if !changed {
		return opts, nil
	}
	return []service.LinkUpdateOptions{o}, nil
}

// parseUpdateLinkOptions maps the three-state update fields (nil = unchanged,
// zero/empty = clear, value = set) onto the service option type.
func parseUpdateLinkOptions(startAt *string, maxVisits *int64) ([]service.LinkUpdateOptions, error) {
	if startAt == nil && maxVisits == nil {
		return nil, nil
	}
	var o service.LinkUpdateOptions
	if startAt != nil {
		o.StartAtSet = true
		if strings.TrimSpace(*startAt) != "" {
			t, err := pkg.ParseLinkStartAt(*startAt)
			if err != nil {
				return nil, err
			}
			o.StartAt = t
		}
	}
	if maxVisits != nil {
		o.MaxVisitsSet = true
		if *maxVisits != 0 {
			if *maxVisits < 1 || *maxVisits > pkg.MaxVisitsLimit {
				return nil, errors.New("最大访问次数需为 1-1000000 的整数（0 表示清除上限）")
			}
			v := uint32(*maxVisits)
			o.MaxVisits = &v
		}
	}
	return []service.LinkUpdateOptions{o}, nil
}

func (h *ShortUrlHandler) Create(c *gin.Context) {
	var req CreateShortUrlRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "url 不能为空")
		return
	}

	userID := c.GetUint64("user_id")

	// QUOTA-01: per-user rate limit on single-link creation.
	if h.rl != nil {
		key := "user:" + strconv.FormatUint(userID, 10)
		ok, err := h.rl.Allow(c.Request.Context(), key, h.rlCfg.SingleMax, time.Duration(h.rlCfg.SingleWindow)*time.Second)
		if err != nil {
			pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "rate limit check failed")
			return
		}
		if !ok {
			pkg.Fail(c, http.StatusTooManyRequests, pkg.CodeRateLimit, "请求过于频繁，请稍后再试")
			return
		}
	}

	linkOpts, optErr := parseCreateLinkOptions(req.StartAt, req.MaxVisits)
	if optErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, optErr.Error())
		return
	}
	if gErr := applyCreateGrowthOptions(&linkOpts, req); gErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, gErr.Error())
		return
	}
	if iErr := applyCreateInterstitial(req, &linkOpts); iErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, iErr.Error())
		return
	}
	if nErr := applyCreateNotes(req, &linkOpts); nErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, nErr.Error())
		return
	}
	linkOpts.TagIDs = req.TagIDs
	record, err := h.scoped(c).Create(req.URL, req.Custom, req.ExpireDays, req.DomainID, &userID, "admin", c.ClientIP(), req.Password, linkOpts)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}

	auditLog(c, h.auditSvc, "short_url", "short_url_create", record.ID, `{"uid":`+strconv.Quote(record.UID)+`}`)
	h.dispatchCreated(record)
	pkg.Success(c, record)
}

// dispatchCreated fires the link.created webhook event for a newly created link
// inside the link's own workspace only.
func (h *ShortUrlHandler) dispatchCreated(record *model.ShortUrl) {
	if h.webhookSvc == nil {
		return
	}
	ws := record.WorkspaceID
	if ws == 0 {
		ws = service.DefaultWorkspaceID
	}
	h.webhookSvc.Dispatch(ws, "link.created", map[string]interface{}{
		"id":        record.ID,
		"uid":       record.UID,
		"long_url":  record.LongURL,
		"short_url": record.ShortURL,
	})
}

// dispatchLinkEvent fires a lifecycle webhook event (link.updated /
// link.deleted) for record inside the given/its own workspace. The payload
// mirrors link.created so subscribers can reuse one parser.
func (h *ShortUrlHandler) dispatchLinkEvent(workspaceID uint64, event string, record *model.ShortUrl) {
	if h.webhookSvc == nil || record == nil {
		return
	}
	ws := workspaceID
	if ws == 0 {
		ws = record.WorkspaceID
	}
	if ws == 0 {
		ws = service.DefaultWorkspaceID
	}
	h.webhookSvc.Dispatch(ws, event, map[string]interface{}{
		"id":        record.ID,
		"uid":       record.UID,
		"title":     record.Title,
		"long_url":  record.LongURL,
		"short_url": record.ShortURL,
		"status":    record.Status,
	})
}

// CreatePublic creates a short URL through the API-key-authenticated public
// endpoint. The caller is not a logged-in admin user, so created_by is nil and
// source is "api".
func (h *ShortUrlHandler) CreatePublic(c *gin.Context) {
	var req CreateShortUrlRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "url 不能为空")
		return
	}

	linkOpts, optErr := parseCreateLinkOptions(req.StartAt, req.MaxVisits)
	if optErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, optErr.Error())
		return
	}
	if gErr := applyCreateGrowthOptions(&linkOpts, req); gErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, gErr.Error())
		return
	}
	record, err := h.scopedPublic(c).CreatePublicAPIForKey(c.GetUint64("api_key_id"), req.URL, req.Custom, req.ExpireDays, req.DomainID, c.ClientIP(), req.Password, linkOpts)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}

	h.dispatchCreated(record)
	pkg.Success(c, gin.H{
		"id":         record.ID,
		"uid":        record.UID,
		"short_url":  record.ShortURL,
		"long_url":   record.LongURL,
		"expire_at":  record.ExpireAt,
		"created_at": record.CreatedAt,
	})
}

// batchResultRow pairs a created short URL with its position in the request
// input. The embedded ShortUrl keeps the previous response shape (record fields
// are inlined) while Index lets callers locate the row unambiguously.
type batchResultRow struct {
	Index int `json:"index"`
	*model.ShortUrl
}

// BatchCreatePublic batch-creates short URLs through the API-key-authenticated
// public endpoint. Returns per-row results and errors.
func (h *ShortUrlHandler) BatchCreatePublic(c *gin.Context) {
	var req BatchCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "urls 数组不能为空")
		return
	}
	if max := batchMaxURLs(h.svc); len(req.URLs) > max {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation,
			"too many urls; maximum is "+strconv.Itoa(max))
		return
	}

	outcomes := h.scopedPublic(c).BatchCreatePublicAPIForKey(c.GetUint64("api_key_id"), req.URLs, req.DomainID, c.ClientIP())

	out := make([]gin.H, 0, len(outcomes))
	errItems := make([]gin.H, 0)
	errList := make([]string, 0)
	for _, o := range outcomes {
		if o.Err != nil {
			// 同时返回结构化 error_items（携带输入下标）与兼容的字符串列表，
			// 便于调用方按行定位失败原因。
			errItems = append(errItems, gin.H{"index": o.Index, "message": o.Err.Error()})
			errList = append(errList, strconv.Itoa(o.Index)+": "+o.Err.Error())
			continue
		}
		if o.Record == nil {
			continue
		}
		out = append(out, gin.H{
			"index":     o.Index,
			"uid":       o.Record.UID,
			"short_url": o.Record.ShortURL,
			"long_url":  o.Record.LongURL,
		})
		h.dispatchCreated(o.Record)
	}
	pkg.Success(c, gin.H{
		"results":     out,
		"errors":      errList,
		"error_items": errItems,
		"total":       len(out),
	})
}

func (h *ShortUrlHandler) BatchCreate(c *gin.Context) {
	var req BatchCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "urls 数组不能为空")
		return
	}
	if max := batchMaxURLs(h.svc); len(req.URLs) > max {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation,
			"too many urls; maximum is "+strconv.Itoa(max))
		return
	}

	userID := c.GetUint64("user_id")

	// QUOTA-01: per-user batch rate limit, charging one token per URL.
	if h.rl != nil {
		key := "batch:" + strconv.FormatUint(userID, 10)
		ok, err := h.rl.AllowN(c.Request.Context(), key, h.rlCfg.BatchMax, len(req.URLs), time.Duration(h.rlCfg.BatchWindow)*time.Second)
		if err != nil {
			pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "rate limit check failed")
			return
		}
		if !ok {
			pkg.Fail(c, http.StatusTooManyRequests, pkg.CodeRateLimit, "批量请求过于频繁，请稍后再试")
			return
		}
	}

	outcomes := h.scoped(c).BatchCreate(req.URLs, req.DomainID, &userID, c.ClientIP())

	// results 仅包含成功行，但每项带 index 明确对应输入下标；
	// error_items 同样带 index，调用方无需依赖两个数组的下标对齐。
	// 记录体保持原有完整字段（仅额外增加 index），不破坏既有调用方。
	results := make([]batchResultRow, 0, len(outcomes))
	errList := make([]string, 0)
	errItems := make([]gin.H, 0)
	for _, o := range outcomes {
		if o.Err != nil {
			errItems = append(errItems, gin.H{"index": o.Index, "message": o.Err.Error()})
			errList = append(errList, strconv.Itoa(o.Index)+": "+o.Err.Error())
			continue
		}
		if o.Record == nil {
			continue
		}
		results = append(results, batchResultRow{Index: o.Index, ShortUrl: o.Record})
		h.dispatchCreated(o.Record)
	}

	pkg.Success(c, gin.H{
		"results":     results,
		"errors":      errList,
		"error_items": errItems,
		"total":       len(results),
	})
	auditLog(c, h.auditSvc, "short_url", "short_url_batch_create", 0, `{"count":`+strconv.Itoa(len(results))+`}`)
}

type ImportRequest struct {
	// Format: 通用导入（source 为空/generic）时必填 csv 或 json；三方导出器可省略，
	// 由后端按内容自动识别（[ 或 { 开头视为 JSON，SQL 语句开头且 source=yourls
	// 视为 SQL 导出文件，否则 CSV）。YOURLS 另支持格式 sql（mysqldump 导出文件）。
	Format  string `json:"format" binding:"omitempty,oneof=csv json sql"`
	Content string `json:"content" binding:"required"`
	// Source: 导入来源。generic（默认）走通用 CSV/JSON；bitly / yourls / kutt /
	// shlink 按对应平台导出文件的表头或字段别名解析（v1.18）。
	Source   string  `json:"source" binding:"omitempty,oneof=generic bitly yourls kutt shlink"`
	DomainID *uint64 `json:"domain_id"`
}

// parseImportItems resolves the source, parses the payload and enforces the
// row limit. Shared by the real import and the dry-run preview so both accept
// exactly the same input; the JSON binding itself stays in each handler so the
// OpenAPI generator can derive the request schema (ImportRequest) for both.
func parseImportItems(c *gin.Context, req ImportRequest) ([]service.ImportItem, bool) {
	source, srcErr := service.NormalizeForeignSource(req.Source)
	if srcErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, srcErr.Error())
		return nil, false
	}
	var items []service.ImportItem
	var err error
	if source == "" {
		if strings.TrimSpace(req.Format) == "" {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "format (csv|json) and content are required")
			return nil, false
		}
		items, err = parseImportRows(req.Format, req.Content)
	} else {
		items, err = service.ParseForeignImport(source, req.Format, req.Content)
	}
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return nil, false
	}
	if len(items) == 0 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "no valid rows to import")
		return nil, false
	}
	if len(items) > 500 {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "max 500 rows per import")
		return nil, false
	}
	return items, true
}

// Import parses CSV/JSON (or third-party export) content and batch-creates short URLs.
func (h *ShortUrlHandler) Import(c *gin.Context) {
	var req ImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "format (csv|json) and content are required")
		return
	}
	items, ok := parseImportItems(c, req)
	if !ok {
		return
	}
	h.finishImport(c, items, req.DomainID, c.GetUint64("user_id"))
}

// ImportPreview validates import rows and reports what would happen without
// creating any links (v1.23 import wizard step 2). It shares request parsing
// and row limits with Import and never writes to the database.
func (h *ShortUrlHandler) ImportPreview(c *gin.Context) {
	var req ImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "format (csv|json) and content are required")
		return
	}
	items, ok := parseImportItems(c, req)
	if !ok {
		return
	}
	userID := c.GetUint64("user_id")
	result := h.scoped(c).PreviewImport(items, req.DomainID, &userID, c.ClientIP())
	pkg.Success(c, result)
}

// finishImport applies the shared per-user import rate limit, batch-creates the
// parsed rows and returns the per-row report. Both the file importer and the
// remote API importer funnel through here so validation, dedup, workspace
// scoping and audit behave identically.
func (h *ShortUrlHandler) finishImport(c *gin.Context, items []service.ImportItem, domainID *uint64, userID uint64) {
	if h.rl != nil {
		key := "import:" + strconv.FormatUint(userID, 10)
		ok, err := h.rl.AllowN(c.Request.Context(), key, h.rlCfg.BatchMax, len(items), time.Duration(h.rlCfg.BatchWindow)*time.Second)
		if err != nil {
			pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "rate limit check failed")
			return
		}
		if !ok {
			pkg.Fail(c, http.StatusTooManyRequests, pkg.CodeRateLimit, "导入过于频繁，请稍后再试")
			return
		}
	}

	outcomes := h.scoped(c).BatchImport(items, domainID, &userID, c.ClientIP())
	results := make([]batchResultRow, 0, len(outcomes))
	errList := make([]string, 0)
	errItems := make([]gin.H, 0)
	for _, o := range outcomes {
		if o.Err != nil {
			errItems = append(errItems, gin.H{"index": o.Index, "message": o.Err.Error()})
			errList = append(errList, strconv.Itoa(o.Index)+": "+o.Err.Error())
			continue
		}
		if o.Record == nil {
			continue
		}
		results = append(results, batchResultRow{Index: o.Index, ShortUrl: o.Record})
		h.dispatchCreated(o.Record)
	}
	pkg.Success(c, gin.H{
		"results":     results,
		"errors":      errList,
		"error_items": errItems,
		"total":       len(results),
	})
	auditLog(c, h.auditSvc, "short_url", "short_url_import", 0, `{"count":`+strconv.Itoa(len(results))+`}`)
}

// parseImportRows converts CSV/JSON content into import items.
func parseImportRows(format, content string) ([]service.ImportItem, error) {
	if format == "json" {
		var items []service.ImportItem
		if err := json.Unmarshal([]byte(content), &items); err != nil {
			return nil, errors.New("invalid JSON: " + err.Error())
		}
		return items, nil
	}
	// CSV: header optional; columns url,title,custom,expire_days
	lines := strings.Split(strings.TrimSpace(content), "\n")
	items := make([]service.ImportItem, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Split(line, ",")
		it := service.ImportItem{URL: strings.TrimSpace(fields[0])}
		if len(fields) > 1 {
			it.Title = strings.TrimSpace(fields[1])
		}
		if len(fields) > 2 {
			it.Custom = strings.TrimSpace(fields[2])
		}
		if len(fields) > 3 {
			if days, err := strconv.Atoi(strings.TrimSpace(fields[3])); err == nil {
				it.ExpireDays = days
			}
		}
		items = append(items, it)
	}
	return items, nil
}

func (h *ShortUrlHandler) GetByID(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	record, err := h.scoped(c).GetByID(id)
	if err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
		return
	}

	pkg.Success(c, record)
}

type BatchUpdateRequest struct {
	IDs        []uint64 `json:"ids" binding:"required,min=1"`
	Status     *int8    `json:"status"`
	ExpireDays *int     `json:"expire_days"`
}

func (h *ShortUrlHandler) BatchUpdate(c *gin.Context) {
	var req BatchUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "ids 不能为空")
		return
	}
	updated, err := h.scoped(c).BatchUpdate(req.IDs, req.Status, req.ExpireDays)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	auditLog(c, h.auditSvc, "short_url", "short_url_batch_update", 0, `{"count":`+strconv.FormatInt(updated, 10)+`}`)
	pkg.Success(c, gin.H{"updated": updated})
}

func (h *ShortUrlHandler) Update(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	var req UpdateShortUrlRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid request body")
		return
	}

	updateOpts, optErr := parseUpdateLinkOptions(req.StartAt, req.MaxVisits)
	if optErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, optErr.Error())
		return
	}
	updateOpts, gErr := applyUpdateGrowthOptions(updateOpts, req)
	if gErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, gErr.Error())
		return
	}
	updateOpts, iErr := applyUpdateInterstitial(updateOpts, req)
	if iErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, iErr.Error())
		return
	}
	updateOpts, nErr := applyUpdateNotes(updateOpts, req)
	if nErr != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, nErr.Error())
		return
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
	record, err := h.scoped(c).Update(id, req.LongURL, req.Title, req.ExpireDays, req.Status, req.CategoryID, req.DomainID, req.Password, updateOpts...)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}

	auditLog(c, h.auditSvc, "short_url", "short_url_update", id, `{"uid":`+strconv.Quote(record.UID)+`}`)
	h.dispatchLinkEvent(record.WorkspaceID, "link.updated", record)
	pkg.Success(c, record)
}

func (h *ShortUrlHandler) Delete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	// Fetch before deleting so the link.deleted event can carry uid/urls.
	var deletedRecord *model.ShortUrl
	if rec, getErr := h.scoped(c).GetByID(id); getErr == nil {
		deletedRecord = rec
	}
	if err := h.scoped(c).Delete(id); err != nil {
		// A PublicSyncError means the admin-side delete succeeded but the public
		// wjoy_log mirror did not. Report it as a partial success so the operator
		// sees the affected UID and knows the periodic reconcile will retry,
		// instead of an opaque 400 that hides the successful local delete.
		var syncErr *service.PublicSyncError
		if errors.As(err, &syncErr) {
			auditLog(c, h.auditSvc, "short_url", "short_url_delete", id, `{"public_sync_failed":true}`)
			h.dispatchLinkEvent(workspaceID(c), "link.deleted", deletedRecord)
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

	auditLog(c, h.auditSvc, "short_url", "short_url_delete", id, "")
	h.dispatchLinkEvent(workspaceID(c), "link.deleted", deletedRecord)
	pkg.Success(c, gin.H{"deleted": true, "public_sync": true})
}

func (h *ShortUrlHandler) BatchDelete(c *gin.Context) {
	var req BatchDeleteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "ids 数组不能为空")
		return
	}

	if err := h.scoped(c).BatchDelete(req.IDs); err != nil {
		// Local rows are already deleted; only the public wjoy_log mirror failed.
		// Return a partial success carrying the affected UIDs so the console can
		// report "local delete done, public sync pending" instead of a 400.
		var syncErr *service.PublicSyncError
		if errors.As(err, &syncErr) {
			auditLog(c, h.auditSvc, "short_url", "short_url_batch_delete", 0, `{"count":`+strconv.Itoa(len(req.IDs))+`,"public_sync_failed":true}`)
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

	auditLog(c, h.auditSvc, "short_url", "short_url_batch_delete", 0, `{"count":`+strconv.Itoa(len(req.IDs))+`}`)
	pkg.Success(c, gin.H{"deleted": true, "public_sync": true})
}

// Restore undeletes a soft-deleted short URL (回收站恢复).
func (h *ShortUrlHandler) Restore(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}

	record, err := h.scoped(c).Restore(id)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}

	auditLog(c, h.auditSvc, "short_url", "short_url_restore", id, `{"uid":`+strconv.Quote(record.UID)+`}`)
	pkg.Success(c, record)
}

// parseShortUrlFilters is the ONE place admin short-link filters are read from
// the query string. List and Export must share it: Export used to parse only
// keyword+status, so an operator who filtered by date or category and exported
// got the whole table instead of the rows on screen, and the "共 N 条" in the UI
// never matched the file (#26).
func parseShortUrlFilters(c *gin.Context) repository.ShortUrlFilters {
	filters := repository.ShortUrlFilters{
		Keyword:        c.Query("keyword"),
		IncludeDeleted: c.Query("include_deleted") == "1",
	}

	if s := c.Query("status"); s != "" {
		v, err := strconv.ParseInt(s, 10, 8)
		if err == nil {
			status := int8(v)
			filters.Status = &status
		}
	}

	if cid := c.Query("category_id"); cid != "" {
		v, err := strconv.ParseUint(cid, 10, 64)
		if err == nil {
			filters.CategoryID = &v
		}
	}

	if did := c.Query("domain_id"); did != "" {
		v, err := strconv.ParseUint(did, 10, 64)
		if err == nil {
			filters.DomainID = &v
		}
	}

	// 归属维度（#43）：repo 层早就支持按创建者/所属会员筛，但 handler 从不解析，
	// 「看某管理员 / 某会员名下的短链」这个治理动作因此只能改数据库来做。
	if cb := c.Query("created_by"); cb != "" {
		v, err := strconv.ParseUint(cb, 10, 64)
		if err == nil {
			filters.CreatedBy = &v
		}
	}

	if mid := c.Query("member_id"); mid != "" {
		v, err := strconv.ParseUint(mid, 10, 64)
		if err == nil {
			filters.MemberID = &v
		}
	}

	if df := c.Query("date_from"); df != "" {
		t, err := time.Parse("2006-01-02", df)
		if err == nil {
			filters.DateFrom = &t
		}
	}

	if dt := c.Query("date_to"); dt != "" {
		t, err := time.Parse("2006-01-02", dt)
		if err == nil {
			// Include the full day
			end := t.Add(24*time.Hour - time.Millisecond)
			filters.DateTo = &end
		}
	}

	// 健康状态筛选（P1-5）：只接受已知枚举，避免把任意字符串带进 SQL 条件。
	if health := c.Query("health"); health != "" {
		switch health {
		case pkg.HealthStatusUnknown, pkg.HealthStatusHealthy, pkg.HealthStatusWarning, pkg.HealthStatusBroken:
			filters.Health = health
		}
	}
	if raw := c.Query("tag_ids"); raw != "" {
		filters.TagIDs = parseTagIDsQuery(raw)
	}

	filters.Sort = c.Query("sort")
	filters.Order = c.Query("order")
	return filters
}

func (h *ShortUrlHandler) List(c *gin.Context) {
	page, perPage := pkg.ParsePagination(c)
	filters := parseShortUrlFilters(c)

	list, total, err := h.scoped(c).List(page, perPage, filters)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "query failed")
		return
	}

	pkg.Paginated(c, list, total, page, perPage)
}

func (h *ShortUrlHandler) Export(c *gin.Context) {
	// #26: 与 List 共用同一份筛选解析，导出必须等于屏幕上看到的那些行。
	data, err := h.scoped(c).Export(parseShortUrlFilters(c))
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "export failed")
		return
	}

	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", "attachment; filename=short_urls_export.csv")
	c.Data(http.StatusOK, "text/csv; charset=utf-8", data)
}

// ListPublic lists links created by the calling API key.
func (h *ShortUrlHandler) ListPublic(c *gin.Context) {
	page, perPage := pkg.ParsePagination(c)
	list, total, err := h.scopedPublic(c).ListPublicAPI(c.GetUint64("api_key_id"), page, perPage)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "query failed")
		return
	}
	pkg.Paginated(c, list, total, page, perPage)
}

// GetPublic returns one link created by the calling API key.
func (h *ShortUrlHandler) GetPublic(c *gin.Context) {
	record, err := h.scopedPublic(c).GetPublicAPI(c.GetUint64("api_key_id"), c.Param("uid"))
	if err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
		return
	}
	pkg.Success(c, record)
}

type PublicRenewRequest struct {
	ExpireDays int `json:"expire_days" binding:"required,min=1"`
}

// RenewPublic extends the expiry of a link owned by the calling API key.
func (h *ShortUrlHandler) RenewPublic(c *gin.Context) {
	var req PublicRenewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "expire_days 必须为正整数")
		return
	}
	record, err := h.scopedPublic(c).RenewPublicAPI(c.GetUint64("api_key_id"), c.Param("uid"), req.ExpireDays)
	if err != nil {
		if errors.Is(err, service.ErrPublicAPINotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
			return
		}
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	pkg.Success(c, gin.H{
		"uid":       record.UID,
		"short_url": record.ShortURL,
		"expire_at": record.ExpireAt,
	})
}

// DeletePublic soft-deletes a link owned by the calling API key.
func (h *ShortUrlHandler) DeletePublic(c *gin.Context) {
	var deletedRecord *model.ShortUrl
	if rec, getErr := h.scopedPublic(c).GetPublicAPI(c.GetUint64("api_key_id"), c.Param("uid")); getErr == nil {
		deletedRecord = rec
	}
	if err := h.scopedPublic(c).DeletePublicAPI(c.GetUint64("api_key_id"), c.Param("uid")); err != nil {
		if errors.Is(err, service.ErrPublicAPINotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "delete failed")
		return
	}
	h.dispatchLinkEvent(apiKeyWorkspace(c), "link.deleted", deletedRecord)
	pkg.Success(c, gin.H{"deleted": true})
}

// sharePublicURL builds the absolute public stats share URL for a token.
func sharePublicURL(c *gin.Context, token string) string {
	if token == "" {
		return ""
	}
	base := ""
	if cfg := config.Get(); cfg != nil {
		base = strings.TrimRight(strings.TrimSpace(cfg.Public.BaseURL), "/")
	}
	if base == "" {
		scheme := "http"
		if pkg.RequestIsHTTPS(c) {
			scheme = "https"
		}
		base = scheme + "://" + c.Request.Host
	}
	return base + "/share/" + token
}

// EnablePublicStats enables the link's public read-only stats share page and
// returns its token/URL (idempotent: an existing token is reused).
func (h *ShortUrlHandler) EnablePublicStats(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	record, err := h.scoped(c).SetPublicStatsShare(id, true)
	if err != nil {
		if errors.Is(err, service.ErrShortURLNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
			return
		}
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	auditLog(c, h.auditSvc, "short_url", "short_url_public_stats_enable", id, `{"uid":`+strconv.Quote(record.UID)+`}`)
	pkg.Success(c, gin.H{
		"enabled":   true,
		"token":     record.PublicStatsToken,
		"url":       sharePublicURL(c, record.PublicStatsToken),
		"short_url": record.ShortURL,
	})
}

// DisablePublicStats revokes the link's public stats share token (the old
// share URL starts returning 404 immediately).
func (h *ShortUrlHandler) DisablePublicStats(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	record, err := h.scoped(c).SetPublicStatsShare(id, false)
	if err != nil {
		if errors.Is(err, service.ErrShortURLNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
			return
		}
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	auditLog(c, h.auditSvc, "short_url", "short_url_public_stats_disable", id, `{"uid":`+strconv.Quote(record.UID)+`}`)
	pkg.Success(c, gin.H{"enabled": false, "token": "", "url": "", "short_url": record.ShortURL})
}
