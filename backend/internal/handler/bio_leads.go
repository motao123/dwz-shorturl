package handler

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Bio 2.0 (v1.32): public lead-capture form submission, vCard download and the
// admin/member lead inbox APIs (list / delete / CSV export). Everything public
// is SSR + plain HTML form POST — no script runs on /bio pages.

// bioLeadStatusRedirect redirects back to the public page anchor with a status
// flag. 303 turns the form POST into a GET so refresh never re-submits.
func bioLeadRedirect(c *gin.Context, slug, status string) {
	c.Redirect(http.StatusSeeOther, "/bio/"+slug+"?lead="+status+"#lead")
}

func bioLeadValidPhone(phone string) bool {
	return phone == "" || bioPhoneRe.MatchString(phone)
}

// LeadSubmit stores a contact-form submission from the public bio page.
func (h *BioHandler) LeadSubmit(c *gin.Context) {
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
	if !page.LeadFormEnabled {
		renderBioNotFound(c)
		return
	}
	// Honeypot: bots fill every input, humans never see the "website" field.
	// Pretend success and drop the row so the bot gets no signal.
	if strings.TrimSpace(c.PostForm("website")) != "" {
		bioLeadRedirect(c, page.Slug, "ok")
		return
	}
	name := strings.TrimSpace(c.PostForm("name"))
	email := strings.TrimSpace(c.PostForm("email"))
	phone := strings.TrimSpace(c.PostForm("phone"))
	message := strings.TrimSpace(c.PostForm("message"))
	valid := name != "" && utf8.RuneCountInString(name) <= bioLeadNameMax &&
		(email != "" || phone != "") &&
		utf8.RuneCountInString(email) <= bioLeadEmailMax && (email == "" || bioEmailRe.MatchString(email)) &&
		bioLeadValidPhone(phone) && utf8.RuneCountInString(message) <= bioLeadMessageMax
	if !valid {
		bioLeadRedirect(c, page.Slug, "error")
		return
	}
	ua := c.GetHeader("User-Agent")
	if len(ua) > 255 {
		ua = ua[:255]
	}
	lead := model.BioLead{
		BioPageID:   page.ID,
		WorkspaceID: page.WorkspaceID,
		MemberID:    page.MemberID,
		Name:        name,
		Email:       email,
		Phone:       phone,
		Message:     message,
		IP:          c.ClientIP(),
		UserAgent:   ua,
	}
	if err := h.db.Create(&lead).Error; err != nil {
		bioLeadRedirect(c, page.Slug, "error")
		return
	}
	bioLeadRedirect(c, page.Slug, "ok")
}

// VCard serves the page as a downloadable vCard 3.0 contact file.
func (h *BioHandler) VCard(c *gin.Context) {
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
	canonical := h.requestBase(c) + "/bio/" + page.Slug
	card := buildBioVCard(&page, links, canonical)
	c.Header("Cache-Control", "no-store, private, max-age=0")
	c.Header("Content-Disposition", `attachment; filename="`+page.Slug+`.vcf"`)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "text/vcard; charset=utf-8", []byte(card))
}

// findScopedBioPage loads :id within the caller's scope or writes the error.
func (h *BioHandler) findScopedBioPage(c *gin.Context, scope bioScope) (*model.BioPage, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "个人主页不存在")
		return nil, false
	}
	var page model.BioPage
	if err := scope.filter(h.db.Model(&model.BioPage{})).Where("id = ?", id).First(&page).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "个人主页不存在")
			return nil, false
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "查询个人主页失败")
		return nil, false
	}
	return &page, true
}

func (h *BioHandler) listLeads(c *gin.Context, scope bioScope) {
	page, ok := h.findScopedBioPage(c, scope)
	if !ok {
		return
	}
	pg, perPage := pkg.ParsePagination(c)
	var total int64
	if err := h.db.Model(&model.BioLead{}).Where("bio_page_id = ?", page.ID).Count(&total).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "查询留资记录失败")
		return
	}
	leads := make([]model.BioLead, 0)
	if err := h.db.Where("bio_page_id = ?", page.ID).Order("id DESC").
		Offset((pg - 1) * perPage).Limit(perPage).Find(&leads).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "查询留资记录失败")
		return
	}
	pkg.Paginated(c, leads, total, pg, perPage)
}

func (h *BioHandler) deleteLead(c *gin.Context, scope bioScope) {
	page, ok := h.findScopedBioPage(c, scope)
	if !ok {
		return
	}
	leadID, err := strconv.ParseUint(c.Param("leadId"), 10, 64)
	if err != nil || leadID == 0 {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "留资记录不存在")
		return
	}
	res := h.db.Where("id = ? AND bio_page_id = ?", leadID, page.ID).Delete(&model.BioLead{})
	if res.Error != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "删除留资记录失败")
		return
	}
	if res.RowsAffected == 0 {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "留资记录不存在")
		return
	}
	if !scope.byMember {
		auditLog(c, h.audit, "bio_page", "bio_lead_delete", page.ID, `{"lead_id":`+strconv.FormatUint(leadID, 10)+`}`)
	}
	pkg.Success(c, gin.H{"deleted": true})
}

func (h *BioHandler) exportLeads(c *gin.Context, scope bioScope) {
	page, ok := h.findScopedBioPage(c, scope)
	if !ok {
		return
	}
	leads := make([]model.BioLead, 0)
	if err := h.db.Where("bio_page_id = ?", page.ID).Order("id DESC").Limit(bioLeadExportMax).Find(&leads).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "导出留资记录失败")
		return
	}
	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF") // UTF-8 BOM so Excel opens Chinese headers correctly
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"称呼", "邮箱", "电话", "留言", "来源 IP", "提交时间"})
	for _, l := range leads {
		_ = w.Write([]string{
			csvSafeCell(l.Name),
			csvSafeCell(l.Email),
			csvSafeCell(l.Phone),
			csvSafeCell(l.Message),
			l.IP,
			l.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "导出留资记录失败")
		return
	}
	filename := fmt.Sprintf("bio-%s-leads.csv", page.Slug)
	c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "text/csv; charset=utf-8", buf.Bytes())
}

// AdminLeads lists lead submissions for a workspace bio page.
func (h *BioHandler) AdminLeads(c *gin.Context) { h.listLeads(c, adminBioScope(c)) }

// MemberLeads lists lead submissions for one of the member's own bio pages.
func (h *BioHandler) MemberLeads(c *gin.Context) { h.listLeads(c, memberBioScope(c)) }

// AdminLeadDelete removes one lead row of a workspace bio page.
func (h *BioHandler) AdminLeadDelete(c *gin.Context) { h.deleteLead(c, adminBioScope(c)) }

// MemberLeadDelete removes one lead row of a member-owned bio page.
func (h *BioHandler) MemberLeadDelete(c *gin.Context) { h.deleteLead(c, memberBioScope(c)) }

// AdminLeadExport downloads the leads of a workspace bio page as CSV.
func (h *BioHandler) AdminLeadExport(c *gin.Context) { h.exportLeads(c, adminBioScope(c)) }

// MemberLeadExport downloads the leads of a member-owned bio page as CSV.
func (h *BioHandler) MemberLeadExport(c *gin.Context) { h.exportLeads(c, memberBioScope(c)) }
