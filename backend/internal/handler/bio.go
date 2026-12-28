package handler

import (
	"errors"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Link-in-bio pages (v1.21): workspace-scoped public profile pages served by
// Go at /bio/:slug with an ordered list of link buttons. Every outbound link is
// proxied through /bio/:slug/go/:id so clicks can be counted without touching
// the short-link namespace.

const (
	bioMaxLinks      = 50
	bioSlugMaxLength = 48
)

var (
	bioSlugRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,46}[a-z0-9]$`)
	bioAvatarRe = regexp.MustCompile(`^/public/og-images/[A-Za-z0-9_-]{12,48}$`)
)

// BioHandler serves the admin CRUD and the public link-in-bio pages.
type BioHandler struct {
	db      *gorm.DB
	audit   service.AuditService
	baseURL func() string
}

func NewBioHandler(db *gorm.DB, auditSvc service.AuditService) *BioHandler {
	return &BioHandler{db: db, audit: auditSvc}
}

// WithBaseURL overrides the configured public base URL (tests).
func (h *BioHandler) WithBaseURL(fn func() string) *BioHandler {
	h.baseURL = fn
	return h
}

func (h *BioHandler) configuredBase() string {
	if h.baseURL != nil {
		return strings.TrimRight(strings.TrimSpace(h.baseURL()), "/")
	}
	if cfg := config.Get(); cfg != nil {
		return strings.TrimRight(strings.TrimSpace(cfg.Public.BaseURL), "/")
	}
	return ""
}

func (h *BioHandler) requestBase(c *gin.Context) string {
	if base := h.configuredBase(); base != "" {
		return base
	}
	scheme := "http"
	if pkg.RequestIsHTTPS(c) {
		scheme = "https"
	}
	return scheme + "://" + c.Request.Host
}

type BioLinkInput struct {
	ID          uint64 `json:"id"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
}

type BioPageInput struct {
	Slug      string         `json:"slug"`
	Title     string         `json:"title"`
	Bio       string         `json:"bio"`
	AvatarURL string         `json:"avatar_url"`
	Theme     string         `json:"theme"`
	Published *bool          `json:"published"`
	Links     []BioLinkInput `json:"links"`
	// v1.32 Bio 2.0: appearance, contact card, social icons, lead form.
	AccentColor     string           `json:"accent_color"`
	ButtonStyle     string           `json:"button_style"`
	Company         string           `json:"company"`
	Role            string           `json:"role"`
	Location        string           `json:"location"`
	ContactEmail    string           `json:"contact_email"`
	ContactPhone    string           `json:"contact_phone"`
	Socials         []BioSocialInput `json:"socials"`
	LeadFormEnabled *bool            `json:"lead_form_enabled"`
	LeadFormTitle   string           `json:"lead_form_title"`
	LeadFormNote    string           `json:"lead_form_note"`
}

func validateBioSlug(slug string) (string, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if slug == "" {
		return "", errors.New("请填写主页短路径（slug）")
	}
	if len(slug) < 2 || len(slug) > bioSlugMaxLength || !bioSlugRe.MatchString(slug) {
		return "", errors.New("主页短路径需为 2–48 位小写字母、数字或连字符，且不能以连字符开头或结尾")
	}
	return slug, nil
}

func validateBioAvatar(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > 2048 {
		return "", errors.New("头像地址不能超过 2048 个字符")
	}
	// External avatar URLs are intentionally rejected: the site CSP only allows
	// same-origin images, and uploaded /public/og-images/:token assets are
	// already validated as raster images. The admin UI uploads avatars through
	// the existing OG image endpoint.
	if !bioAvatarRe.MatchString(raw) {
		return "", errors.New("头像仅支持通过「上传图片」生成的本站图片地址")
	}
	return raw, nil
}

func validateBioPageInput(in BioPageInput) (BioPageInput, error) {
	slug, err := validateBioSlug(in.Slug)
	if err != nil {
		return in, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return in, errors.New("请填写主页标题")
	}
	if utf8.RuneCountInString(title) > 100 {
		return in, errors.New("主页标题不能超过 100 个字符")
	}
	bio := strings.TrimSpace(in.Bio)
	if utf8.RuneCountInString(bio) > 500 {
		return in, errors.New("简介不能超过 500 个字符")
	}
	avatar, err := validateBioAvatar(in.AvatarURL)
	if err != nil {
		return in, err
	}
	theme := strings.ToLower(strings.TrimSpace(in.Theme))
	switch theme {
	case "", "light":
		theme = "light"
	case "dark", "auto":
	default:
		return in, errors.New("主题仅支持 light / dark / auto")
	}
	var links []BioLinkInput
	if in.Links != nil {
		if len(in.Links) > bioMaxLinks {
			return in, fmt.Errorf("链接最多 %d 个", bioMaxLinks)
		}
		links = make([]BioLinkInput, 0, len(in.Links))
		for i, l := range in.Links {
			lt := strings.TrimSpace(l.Title)
			lu := strings.TrimSpace(l.URL)
			ld := strings.TrimSpace(l.Description)
			if lt == "" {
				return in, fmt.Errorf("第 %d 个链接缺少标题", i+1)
			}
			if utf8.RuneCountInString(lt) > 100 {
				return in, fmt.Errorf("第 %d 个链接标题不能超过 100 个字符", i+1)
			}
			if lu == "" {
				return in, fmt.Errorf("第 %d 个链接缺少目标地址", i+1)
			}
			if len(lu) > 2048 {
				return in, fmt.Errorf("第 %d 个链接地址不能超过 2048 个字符", i+1)
			}
			if err := service.ValidateURL(lu); err != nil {
				return in, fmt.Errorf("第 %d 个链接地址不可用：%v", i+1, err)
			}
			if utf8.RuneCountInString(ld) > 255 {
				return in, fmt.Errorf("第 %d 个链接说明不能超过 255 个字符", i+1)
			}
			links = append(links, BioLinkInput{ID: l.ID, Title: lt, URL: lu, Description: ld})
		}
	}
	accent, err := normalizeBioAccent(in.AccentColor)
	if err != nil {
		return in, err
	}
	buttonStyle, err := normalizeBioButtonStyle(in.ButtonStyle)
	if err != nil {
		return in, err
	}
	company, err := normalizeBioContactText("公司/组织", in.Company)
	if err != nil {
		return in, err
	}
	role, err := normalizeBioContactText("职位/头衔", in.Role)
	if err != nil {
		return in, err
	}
	location, err := normalizeBioContactText("所在地", in.Location)
	if err != nil {
		return in, err
	}
	contactEmail, err := normalizeBioContactEmail(in.ContactEmail)
	if err != nil {
		return in, err
	}
	contactPhone, err := normalizeBioContactPhone(in.ContactPhone)
	if err != nil {
		return in, err
	}
	socials, err := normalizeBioSocials(in.Socials)
	if err != nil {
		return in, err
	}
	leadTitle := strings.TrimSpace(in.LeadFormTitle)
	if utf8.RuneCountInString(leadTitle) > bioLeadFormTitleMax {
		return in, fmt.Errorf("留资表单标题不能超过 %d 个字符", bioLeadFormTitleMax)
	}
	leadNote := strings.TrimSpace(in.LeadFormNote)
	if utf8.RuneCountInString(leadNote) > bioLeadFormNoteMax {
		return in, fmt.Errorf("留资表单说明不能超过 %d 个字符", bioLeadFormNoteMax)
	}
	in.Slug, in.Title, in.Bio, in.AvatarURL, in.Theme = slug, title, bio, avatar, theme
	in.Links = links
	in.AccentColor, in.ButtonStyle = accent, buttonStyle
	in.Company, in.Role, in.Location = company, role, location
	in.ContactEmail, in.ContactPhone = contactEmail, contactPhone
	// Reset Socials to nil when empty so GORM stores the canonical "[]".
	if len(socials) > 0 {
		in.Socials = make([]BioSocialInput, 0, len(socials))
		for _, s := range socials {
			in.Socials = append(in.Socials, BioSocialInput{Platform: s.Platform, URL: s.URL})
		}
	} else {
		in.Socials = nil
	}
	in.LeadFormTitle, in.LeadFormNote = leadTitle, leadNote
	return in, nil
}

func bioSocialsToModel(in []BioSocialInput) model.BioSocialList {
	if len(in) == 0 {
		return nil
	}
	out := make(model.BioSocialList, 0, len(in))
	for _, s := range in {
		out = append(out, model.BioSocial{Platform: s.Platform, URL: s.URL})
	}
	return out
}

// bioScope separates admin workspace pages (member_id = 0) from member-center
// pages owned by a single member (v1.26). Every query applies the scope so
// neither side can list, read, edit or delete the other side's pages.
type bioScope struct {
	workspaceID uint64
	memberID    uint64
	byMember    bool
}

const bioMemberWorkspaceID uint64 = 1 // members live in the default workspace

func adminBioScope(c *gin.Context) bioScope { return bioScope{workspaceID: workspaceID(c)} }

func memberBioScope(c *gin.Context) bioScope {
	return bioScope{memberID: c.GetUint64("member_id"), byMember: true}
}

func (s bioScope) filter(q *gorm.DB) *gorm.DB {
	if s.byMember {
		return q.Where("member_id = ?", s.memberID)
	}
	return q.Where("workspace_id = ? AND member_id = 0", s.workspaceID)
}

// List returns the workspace's bio pages with link count + click totals.
func (h *BioHandler) List(c *gin.Context) { h.listPages(c, adminBioScope(c)) }

// MemberList returns the signed-in member's own bio pages (v1.26).
func (h *BioHandler) MemberList(c *gin.Context) { h.listPages(c, memberBioScope(c)) }

func (h *BioHandler) listPages(c *gin.Context, scope bioScope) {
	pages := make([]model.BioPage, 0)
	if err := scope.filter(h.db.Model(&model.BioPage{})).Order("id DESC").Find(&pages).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "查询个人主页失败")
		return
	}
	if len(pages) > 0 {
		ids := make([]uint64, 0, len(pages))
		for i := range pages {
			ids = append(ids, pages[i].ID)
		}
		var rows []struct {
			BioPageID  uint64
			LinkCount  int64
			ClickTotal uint64
		}
		_ = h.db.Model(&model.BioLink{}).
			Select("bio_page_id, COUNT(*) AS link_count, COALESCE(SUM(clicks), 0) AS click_total").
			Where("bio_page_id IN ?", ids).
			Group("bio_page_id").Scan(&rows).Error
		agg := make(map[uint64]struct {
			linkCount  int64
			clickTotal uint64
		}, len(rows))
		for _, r := range rows {
			agg[r.BioPageID] = struct {
				linkCount  int64
				clickTotal uint64
			}{r.LinkCount, r.ClickTotal}
		}
		for i := range pages {
			if a, ok := agg[pages[i].ID]; ok {
				pages[i].LinkCount = a.linkCount
				pages[i].ClickTotal = a.clickTotal
			}
		}
		var leadRows []struct {
			BioPageID uint64
			LeadCount int64
		}
		_ = h.db.Model(&model.BioLead{}).
			Select("bio_page_id, COUNT(*) AS lead_count").
			Where("bio_page_id IN ?", ids).
			Group("bio_page_id").Scan(&leadRows).Error
		leadAgg := make(map[uint64]int64, len(leadRows))
		for _, r := range leadRows {
			leadAgg[r.BioPageID] = r.LeadCount
		}
		for i := range pages {
			pages[i].LeadCount = leadAgg[pages[i].ID]
		}
	}
	pkg.Success(c, pages)
}

// Get returns one page and its ordered links.
func (h *BioHandler) Get(c *gin.Context) { h.getPage(c, adminBioScope(c)) }

// MemberGet returns one page owned by the signed-in member (others -> 404).
func (h *BioHandler) MemberGet(c *gin.Context) { h.getPage(c, memberBioScope(c)) }

func (h *BioHandler) getPage(c *gin.Context, scope bioScope) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "个人主页不存在")
		return
	}
	var page model.BioPage
	if err := scope.filter(h.db.Model(&model.BioPage{})).Where("id = ?", id).First(&page).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "个人主页不存在")
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "查询个人主页失败")
		return
	}
	links := make([]model.BioLink, 0)
	if err := h.db.Where("bio_page_id = ?", page.ID).Order("sort_order ASC, id ASC").Find(&links).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "查询个人主页链接失败")
		return
	}
	page.Links = links
	page.LinkCount = int64(len(links))
	for _, l := range links {
		page.ClickTotal += l.Clicks
	}
	var leadCount int64
	_ = h.db.Model(&model.BioLead{}).Where("bio_page_id = ?", page.ID).Count(&leadCount).Error
	page.LeadCount = leadCount
	pkg.Success(c, page)
}

func bioSlugTaken(db *gorm.DB, slug string, excludeID uint64) (bool, error) {
	q := db.Model(&model.BioPage{}).Where("slug = ?", slug)
	if excludeID > 0 {
		q = q.Where("id <> ?", excludeID)
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

// Create adds a bio page and its links in one transaction.
func (h *BioHandler) Create(c *gin.Context) { h.createPage(c, adminBioScope(c)) }

// MemberCreate adds a bio page owned by the signed-in member (v1.26).
func (h *BioHandler) MemberCreate(c *gin.Context) { h.createPage(c, memberBioScope(c)) }

func (h *BioHandler) createPage(c *gin.Context, scope bioScope) {
	var in BioPageInput
	if err := c.ShouldBindJSON(&in); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请求体不是合法 JSON")
		return
	}
	in, err := validateBioPageInput(in)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return
	}
	taken, err := bioSlugTaken(h.db, in.Slug, 0)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "检查短路径失败")
		return
	}
	if taken {
		pkg.Fail(c, http.StatusConflict, pkg.CodeValidation, "该主页短路径已被占用，请更换")
		return
	}
	published := true
	if in.Published != nil {
		published = *in.Published
	}
	leadFormEnabled := false
	if in.LeadFormEnabled != nil {
		leadFormEnabled = *in.LeadFormEnabled
	}
	page := model.BioPage{
		WorkspaceID:     scope.workspaceID,
		MemberID:        scope.memberID,
		Slug:            in.Slug,
		Title:           in.Title,
		Bio:             in.Bio,
		AvatarURL:       in.AvatarURL,
		Theme:           in.Theme,
		Published:       published,
		AccentColor:     in.AccentColor,
		ButtonStyle:     in.ButtonStyle,
		Company:         in.Company,
		Role:            in.Role,
		Location:        in.Location,
		ContactEmail:    in.ContactEmail,
		ContactPhone:    in.ContactPhone,
		Socials:         bioSocialsToModel(in.Socials),
		LeadFormEnabled: leadFormEnabled,
		LeadFormTitle:   in.LeadFormTitle,
		LeadFormNote:    in.LeadFormNote,
	}
	if scope.byMember {
		page.WorkspaceID = bioMemberWorkspaceID
	} else {
		uid := c.GetUint64("user_id")
		page.CreatedBy = &uid
	}
	links := make([]model.BioLink, 0, len(in.Links))
	for i, l := range in.Links {
		links = append(links, model.BioLink{
			Title: l.Title, URL: l.URL, Description: l.Description, SortOrder: i,
		})
	}
	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&page).Error; err != nil {
			return err
		}
		for i := range links {
			links[i].BioPageID = page.ID
			if err := tx.Create(&links[i]).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate") {
			pkg.Fail(c, http.StatusConflict, pkg.CodeValidation, "该主页短路径已被占用，请更换")
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "创建个人主页失败")
		return
	}
	page.Links = links
	page.LinkCount = int64(len(links))
	if !scope.byMember {
		auditLog(c, h.audit, "bio_page", "bio_page_create", page.ID, `{"slug":`+strconv.Quote(page.Slug)+`}`)
	}
	pkg.Success(c, page)
}

// Update edits a page and reconciles its links (preserving click counts for
// links whose id is kept).
func (h *BioHandler) Update(c *gin.Context) { h.updatePage(c, adminBioScope(c)) }

// MemberUpdate edits one page owned by the signed-in member (v1.26).
func (h *BioHandler) MemberUpdate(c *gin.Context) { h.updatePage(c, memberBioScope(c)) }

func (h *BioHandler) updatePage(c *gin.Context, scope bioScope) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "个人主页不存在")
		return
	}
	var page model.BioPage
	if err := scope.filter(h.db.Model(&model.BioPage{})).Where("id = ?", id).First(&page).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "个人主页不存在")
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "查询个人主页失败")
		return
	}
	var in BioPageInput
	if err := c.ShouldBindJSON(&in); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "请求体不是合法 JSON")
		return
	}
	// Links omitted on edit keeps the existing list; normalize nil after validation
	// by only touching links when the request actually provided the field.
	linksProvided := in.Links != nil
	if !linksProvided {
		in.Links = []BioLinkInput{}
	}
	in, err = validateBioPageInput(in)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, err.Error())
		return
	}
	taken, err := bioSlugTaken(h.db, in.Slug, page.ID)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "检查短路径失败")
		return
	}
	if taken {
		pkg.Fail(c, http.StatusConflict, pkg.CodeValidation, "该主页短路径已被占用，请更换")
		return
	}
	published := page.Published
	if in.Published != nil {
		published = *in.Published
	}
	leadFormEnabled := page.LeadFormEnabled
	if in.LeadFormEnabled != nil {
		leadFormEnabled = *in.LeadFormEnabled
	}
	socials := bioSocialsToModel(in.Socials)
	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.BioPage{}).Where("id = ?", page.ID).Updates(map[string]interface{}{
			"slug":              in.Slug,
			"title":             in.Title,
			"bio":               in.Bio,
			"avatar_url":        in.AvatarURL,
			"theme":             in.Theme,
			"published":         published,
			"accent_color":      in.AccentColor,
			"button_style":      in.ButtonStyle,
			"company":           in.Company,
			"role":              in.Role,
			"location":          in.Location,
			"contact_email":     in.ContactEmail,
			"contact_phone":     in.ContactPhone,
			"socials":           socials,
			"lead_form_enabled": leadFormEnabled,
			"lead_form_title":   in.LeadFormTitle,
			"lead_form_note":    in.LeadFormNote,
		}).Error; err != nil {
			return err
		}
		if !linksProvided {
			return nil
		}
		var existing []model.BioLink
		if err := tx.Where("bio_page_id = ?", page.ID).Find(&existing).Error; err != nil {
			return err
		}
		existingByID := make(map[uint64]model.BioLink, len(existing))
		for _, l := range existing {
			existingByID[l.ID] = l
		}
		keep := make(map[uint64]bool, len(in.Links))
		for i, l := range in.Links {
			if l.ID > 0 {
				if _, ok := existingByID[l.ID]; ok {
					if err := tx.Model(&model.BioLink{}).Where("id = ?", l.ID).Updates(map[string]interface{}{
						"title":       l.Title,
						"url":         l.URL,
						"description": l.Description,
						"sort_order":  i,
					}).Error; err != nil {
						return err
					}
					keep[l.ID] = true
					continue
				}
			}
			row := model.BioLink{
				BioPageID: page.ID, Title: l.Title, URL: l.URL, Description: l.Description, SortOrder: i,
			}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		for _, l := range existing {
			if !keep[l.ID] {
				if err := tx.Where("id = ?", l.ID).Delete(&model.BioLink{}).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate") {
			pkg.Fail(c, http.StatusConflict, pkg.CodeValidation, "该主页短路径已被占用，请更换")
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "更新个人主页失败")
		return
	}
	page.Slug, page.Title, page.Bio, page.AvatarURL, page.Theme, page.Published = in.Slug, in.Title, in.Bio, in.AvatarURL, in.Theme, published
	page.AccentColor, page.ButtonStyle = in.AccentColor, in.ButtonStyle
	page.Company, page.Role, page.Location = in.Company, in.Role, in.Location
	page.ContactEmail, page.ContactPhone = in.ContactEmail, in.ContactPhone
	page.Socials = socials
	page.LeadFormEnabled, page.LeadFormTitle, page.LeadFormNote = leadFormEnabled, in.LeadFormTitle, in.LeadFormNote
	links := make([]model.BioLink, 0)
	_ = h.db.Where("bio_page_id = ?", page.ID).Order("sort_order ASC, id ASC").Find(&links).Error
	page.Links = links
	page.LinkCount = int64(len(links))
	for _, l := range links {
		page.ClickTotal += l.Clicks
	}
	if !scope.byMember {
		auditLog(c, h.audit, "bio_page", "bio_page_update", page.ID, `{"slug":`+strconv.Quote(page.Slug)+`}`)
	}
	pkg.Success(c, page)
}

// Delete removes a page and all of its links.
func (h *BioHandler) Delete(c *gin.Context) { h.deletePage(c, adminBioScope(c)) }

// MemberDelete removes one page owned by the signed-in member (v1.26).
func (h *BioHandler) MemberDelete(c *gin.Context) { h.deletePage(c, memberBioScope(c)) }

func (h *BioHandler) deletePage(c *gin.Context, scope bioScope) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "个人主页不存在")
		return
	}
	var page model.BioPage
	if err := scope.filter(h.db.Model(&model.BioPage{})).Where("id = ?", id).First(&page).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "个人主页不存在")
			return
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "查询个人主页失败")
		return
	}
	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("bio_page_id = ?", page.ID).Delete(&model.BioLink{}).Error; err != nil {
			return err
		}
		return tx.Delete(&model.BioPage{}, page.ID).Error
	})
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "删除个人主页失败")
		return
	}
	if !scope.byMember {
		auditLog(c, h.audit, "bio_page", "bio_page_delete", page.ID, `{"slug":`+strconv.Quote(page.Slug)+`}`)
	}
	pkg.Success(c, gin.H{"deleted": true})
}

// renderBioNotFound returns a minimal branded 404 page using the shared brand
// CSS (whose inline hash is whitelisted by the nginx CSP).
func renderBioNotFound(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Robots-Tag", "noindex, nofollow")
	body := `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>个人主页不存在 · 短网址</title><style>` + brandPageCSS + `</style></head>
<body class="brand-page"><div class="card"><h1>个人主页不存在</h1>
<p>这个个人主页可能尚未发布、已停用或地址有误。</p>
<div class="actions"><a class="btn" href="/">返回短网址首页</a></div></div></body></html>`
	c.Data(http.StatusNotFound, "text/html; charset=utf-8", []byte(body))
}

// View serves the public link-in-bio page (server-rendered HTML, no JS).
func (h *BioHandler) View(c *gin.Context) {
	slug := strings.ToLower(strings.TrimSpace(c.Param("slug")))
	if slug == "" || len(slug) > bioSlugMaxLength || !bioSlugRe.MatchString(slug) {
		renderBioNotFound(c)
		return
	}
	var page model.BioPage
	if err := h.db.Where("slug = ? AND published = ?", slug, true).First(&page).Error; err != nil {
		renderBioNotFound(c)
		return
	}
	links := make([]model.BioLink, 0)
	_ = h.db.Where("bio_page_id = ?", page.ID).Order("sort_order ASC, id ASC").Find(&links).Error
	// Best-effort view counter; failures never break the page.
	_ = h.db.Model(&model.BioPage{}).Where("id = ?", page.ID).
		UpdateColumn("views", gorm.Expr("views + 1")).Error

	base := h.requestBase(c)
	canonical := base + "/bio/" + page.Slug
	title := page.Title
	desc := page.Bio
	if desc == "" {
		desc = title + " 的个人主页"
	}
	classes := "bio bio--" + page.Theme
	if cls := bioAccentClass(page.AccentColor); cls != "" {
		classes += " bio--accent-" + cls
	}
	switch page.ButtonStyle {
	case "pill", "square":
		classes += " bio--btn-" + page.ButtonStyle
	}
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">`)
	b.WriteString(`<meta name="viewport" content="width=device-width,initial-scale=1">`)
	b.WriteString(`<title>` + html.EscapeString(title) + `</title>`)
	b.WriteString(`<meta name="description" content="` + html.EscapeString(desc) + `">`)
	b.WriteString(`<meta property="og:title" content="` + html.EscapeString(title) + `">`)
	b.WriteString(`<meta property="og:description" content="` + html.EscapeString(desc) + `">`)
	b.WriteString(`<meta property="og:url" content="` + html.EscapeString(canonical) + `">`)
	b.WriteString(`<meta property="og:type" content="profile">`)
	if page.AvatarURL != "" {
		b.WriteString(`<meta property="og:image" content="` + html.EscapeString(base+page.AvatarURL) + `">`)
	}
	b.WriteString(`<link rel="canonical" href="` + html.EscapeString(canonical) + `">`)
	// Cache-busting query: /assets/ is served with a 30-day immutable policy, so
	// a style refresh (v1.32 Bio 2.0) needs a new URL for returning visitors.
	b.WriteString(`<link rel="stylesheet" href="` + html.EscapeString(base+"/assets/bio.css?v=132") + `">`)
	b.WriteString(`</head><body class="` + html.EscapeString(classes) + `"><main class="bio-card">`)
	if page.AvatarURL != "" {
		b.WriteString(`<img class="bio-avatar" src="` + html.EscapeString(page.AvatarURL) + `" alt="">`)
	} else {
		initial := "B"
		if r := []rune(strings.TrimSpace(page.Title)); len(r) > 0 {
			initial = string(r[0])
		}
		b.WriteString(`<div class="bio-avatar bio-avatar--fallback" aria-hidden="true">` + html.EscapeString(initial) + `</div>`)
	}
	b.WriteString(`<h1 class="bio-title">` + html.EscapeString(page.Title) + `</h1>`)
	if page.Bio != "" {
		b.WriteString(`<p class="bio-desc">` + html.EscapeString(page.Bio) + `</p>`)
	}
	// v1.32 Bio 2.0: contact card (role · company / location / email / phone).
	if page.Role != "" || page.Company != "" {
		line := strings.TrimSpace(page.Role)
		if page.Company != "" {
			if line != "" {
				line += " · "
			}
			line += page.Company
		}
		b.WriteString(`<p class="bio-role">` + html.EscapeString(line) + `</p>`)
	}
	if page.Location != "" {
		b.WriteString(`<p class="bio-meta">` + html.EscapeString(page.Location) + `</p>`)
	}
	if page.ContactEmail != "" || page.ContactPhone != "" {
		b.WriteString(`<p class="bio-contact">`)
		if page.ContactEmail != "" {
			b.WriteString(`<a class="bio-contact-link" href="mailto:` + html.EscapeString(page.ContactEmail) + `">` + html.EscapeString(page.ContactEmail) + `</a>`)
		}
		if page.ContactPhone != "" {
			b.WriteString(`<a class="bio-contact-link" href="tel:` + html.EscapeString(strings.ReplaceAll(page.ContactPhone, " ", "")) + `">` + html.EscapeString(page.ContactPhone) + `</a>`)
		}
		b.WriteString(`</p>`)
	}
	if len(page.Socials) > 0 {
		b.WriteString(`<nav class="bio-socials" aria-label="社交与联系方式">`)
		for _, s := range page.Socials {
			def, ok := bioSocialPlatformByKey(s.Platform)
			if !ok {
				continue
			}
			icon := `<svg class="bio-social-icon" viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">` + def.Icon + `</svg>`
			switch def.Kind {
			case "text":
				tip := def.Label + "：" + s.URL
				b.WriteString(`<span class="bio-social bio-social--text" role="img" aria-label="` + html.EscapeString(tip) + `" title="` + html.EscapeString(tip) + `">` + icon + `<span class="bio-social-handle">` + html.EscapeString(s.URL) + `</span></span>`)
			case "email":
				b.WriteString(`<a class="bio-social" href="` + html.EscapeString(s.URL) + `" aria-label="` + html.EscapeString(def.Label) + `" title="` + html.EscapeString(def.Label) + `">` + icon + `</a>`)
			default:
				b.WriteString(`<a class="bio-social" href="` + html.EscapeString(s.URL) + `" target="_blank" rel="noopener noreferrer" aria-label="` + html.EscapeString(def.Label) + `" title="` + html.EscapeString(def.Label) + `">` + icon + `</a>`)
			}
		}
		b.WriteString(`</nav>`)
	}
	b.WriteString(`<nav class="bio-links" aria-label="链接列表">`)
	for _, l := range links {
		href := base + "/bio/" + page.Slug + "/go/" + strconv.FormatUint(l.ID, 10)
		b.WriteString(`<a class="bio-link" href="` + html.EscapeString(href) + `" rel="noopener">`)
		b.WriteString(`<span class="bio-link-title">` + html.EscapeString(l.Title) + `</span>`)
		if l.Description != "" {
			b.WriteString(`<span class="bio-link-desc">` + html.EscapeString(l.Description) + `</span>`)
		}
		b.WriteString(`</a>`)
	}
	if len(links) == 0 {
		b.WriteString(`<p class="bio-empty">还没有添加链接</p>`)
	}
	b.WriteString(`</nav>`)
	hasContact := page.Company != "" || page.Role != "" || page.Location != "" || page.ContactEmail != "" || page.ContactPhone != ""
	if hasContact || len(links) > 0 {
		b.WriteString(`<div class="bio-actions"><a class="bio-vcard" href="` + html.EscapeString(base+"/bio/"+page.Slug+"/vcard") + `" rel="nofollow">保存联系人</a></div>`)
	}
	if page.LeadFormEnabled {
		leadTitle := page.LeadFormTitle
		if leadTitle == "" {
			leadTitle = "联系我"
		}
		b.WriteString(`<section class="bio-lead" id="lead">`)
		b.WriteString(`<h2 class="bio-lead-title">` + html.EscapeString(leadTitle) + `</h2>`)
		if page.LeadFormNote != "" {
			b.WriteString(`<p class="bio-lead-note">` + html.EscapeString(page.LeadFormNote) + `</p>`)
		}
		switch c.Query("lead") {
		case "ok":
			b.WriteString(`<p class="bio-lead-msg bio-lead-msg--ok" role="status">已收到，感谢联系！</p>`)
		case "error":
			b.WriteString(`<p class="bio-lead-msg bio-lead-msg--err" role="alert">请填写称呼以及邮箱或电话后再提交。</p>`)
		}
		action := base + "/bio/" + page.Slug + "/lead"
		b.WriteString(`<form class="bio-lead-form" method="post" action="` + html.EscapeString(action) + `">`)
		b.WriteString(`<label class="bio-field"><span class="bio-field-label">称呼</span><input class="bio-input" type="text" name="name" maxlength="100" required autocomplete="name"></label>`)
		b.WriteString(`<label class="bio-field"><span class="bio-field-label">邮箱</span><input class="bio-input" type="email" name="email" maxlength="120" autocomplete="email"></label>`)
		b.WriteString(`<label class="bio-field"><span class="bio-field-label">电话</span><input class="bio-input" type="tel" name="phone" maxlength="40" autocomplete="tel"></label>`)
		b.WriteString(`<label class="bio-field"><span class="bio-field-label">留言</span><textarea class="bio-input bio-textarea" name="message" rows="3" maxlength="1000"></textarea></label>`)
		b.WriteString(`<div class="bio-hp" aria-hidden="true"><label>网站<input type="text" name="website" tabindex="-1" autocomplete="off"></label></div>`)
		b.WriteString(`<button class="bio-submit" type="submit">提交</button></form></section>`)
	}
	b.WriteString(`<footer class="bio-foot">Powered by DWZ 短网址</footer></main></body></html>`)
	c.Header("Cache-Control", "no-store, private, max-age=0")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(b.String()))
}

// Go counts a click on a bio link and redirects to its destination.
func (h *BioHandler) Go(c *gin.Context) {
	slug := strings.ToLower(strings.TrimSpace(c.Param("slug")))
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 || slug == "" {
		renderBioNotFound(c)
		return
	}
	var link model.BioLink
	res := h.db.Table("bio_links AS bl").
		Joins("JOIN bio_pages AS bp ON bp.id = bl.bio_page_id").
		Where("bl.id = ? AND bp.slug = ? AND bp.published = ?", id, slug, true).
		Select("bl.*").Limit(1).Scan(&link)
	if res.Error != nil || res.RowsAffected == 0 || link.ID == 0 {
		renderBioNotFound(c)
		return
	}
	if err := service.ValidateURL(link.URL); err != nil {
		renderBioNotFound(c)
		return
	}
	_ = h.db.Model(&model.BioLink{}).Where("id = ?", link.ID).
		UpdateColumn("clicks", gorm.Expr("clicks + 1")).Error
	c.Header("Cache-Control", "no-store, private, max-age=0")
	c.Header("Referrer-Policy", "no-referrer")
	c.Redirect(http.StatusFound, link.URL)
}
