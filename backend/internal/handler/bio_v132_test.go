package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"dwz-admin/internal/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func TestBioV132ValidationHelpers(t *testing.T) {
	if got, err := normalizeBioAccent(" #DB2777 "); err != nil || got != "#db2777" {
		t.Fatalf("accent normalize = %q, %v", got, err)
	}
	if got, err := normalizeBioAccent(""); err != nil || got != "" {
		t.Fatalf("empty accent should be allowed: %q %v", got, err)
	}
	if _, err := normalizeBioAccent("#123456"); err == nil {
		t.Error("non-preset accent must be rejected")
	}
	if bioAccentClass("#db2777") != "rose" {
		t.Errorf("accent class = %q, want rose", bioAccentClass("#db2777"))
	}

	if s, err := normalizeBioButtonStyle(""); err != nil || s != "rounded" {
		t.Errorf("default button style = %q %v", s, err)
	}
	if s, err := normalizeBioButtonStyle("PILL"); err != nil || s != "pill" {
		t.Errorf("pill button style = %q %v", s, err)
	}
	if _, err := normalizeBioButtonStyle("diamond"); err == nil {
		t.Error("unknown button style must be rejected")
	}

	socials, err := normalizeBioSocials([]BioSocialInput{
		{Platform: " GitHub ", URL: " https://github.com/motao123 "},
		{Platform: "email", URL: "hi@example.com"},
		{Platform: "wechat", URL: "wxid_demo"},
	})
	if err != nil {
		t.Fatalf("valid socials rejected: %v", err)
	}
	if len(socials) != 3 || socials[0].Platform != "github" || socials[1].URL != "mailto:hi@example.com" || socials[2].URL != "wxid_demo" {
		t.Fatalf("unexpected normalized socials: %+v", socials)
	}
	bad := [][]BioSocialInput{
		{{Platform: "myspace", URL: "https://example.com"}},
		{{Platform: "github", URL: "javascript:alert(1)"}},
		{{Platform: "github", URL: "https://github.com/a"}, {Platform: "github", URL: "https://github.com/b"}},
		{{Platform: "email", URL: "not-an-email"}},
		{{Platform: "website", URL: "https://user:pass@example.com"}},
		{{Platform: "wechat", URL: "   "}},
	}
	for i, list := range bad {
		if _, err := normalizeBioSocials(list); err == nil {
			t.Errorf("bad social set %d should be rejected", i)
		}
	}
	many := make([]BioSocialInput, bioMaxSocials+1)
	for i := range many {
		many[i] = BioSocialInput{Platform: bioSocialPlatforms[i%len(bioSocialPlatforms)].Key, URL: "https://example.com"}
	}
	if _, err := normalizeBioSocials(many); err == nil {
		t.Error("more than bioMaxSocials must be rejected")
	}

	if _, err := normalizeBioContactEmail("bad@@example.com"); err == nil {
		t.Error("invalid contact email must be rejected")
	}
	if _, err := normalizeBioContactPhone("abc"); err == nil {
		t.Error("invalid contact phone must be rejected")
	}
	if p, err := normalizeBioContactPhone("+86 138-0000-0000"); err != nil || p == "" {
		t.Errorf("valid phone rejected: %q %v", p, err)
	}
}

func TestBioV132VCardEscapingAndFolding(t *testing.T) {
	if got := vcardEscape(`a,b;c\d` + "\n" + "e"); got != `a\,b\;c\\d\n`+"e" {
		t.Errorf("vcardEscape = %q", got)
	}
	long := "NOTE:" + strings.Repeat("中文备注", 40)
	folded := foldVCardLine(long)
	for _, line := range strings.Split(folded, "\r\n") {
		if len(line) > 76 {
			t.Fatalf("folded line exceeds 76 octets: %d", len(line))
		}
	}
	if !strings.Contains(folded, "\r\n ") {
		t.Error("long line should be folded with CRLF + space")
	}
	if strings.ReplaceAll(folded, "\r\n ", "") != long {
		t.Error("folding must not alter the content")
	}
	if got := csvSafeCell("=cmd()"); got != "'=cmd()" {
		t.Errorf("csvSafeCell formula must be neutralised, got %q", got)
	}
	if got := csvSafeCell("正常文本"); got != "正常文本" {
		t.Errorf("csvSafeCell must keep plain text, got %q", got)
	}
}

func newBioV132TestApp(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := newV121TestDB(t)
	h := NewBioHandler(db, nil).WithBaseURL(func() string { return "https://s.example.com" })
	r := gin.New()
	r.POST("/admin/api/bio-pages", h.Create)
	r.PUT("/admin/api/bio-pages/:id", h.Update)
	r.GET("/admin/api/bio-pages/:id", h.Get)
	r.GET("/admin/api/bio-pages/:id/leads", h.AdminLeads)
	r.GET("/admin/api/bio-pages/:id/leads/export", h.AdminLeadExport)
	r.DELETE("/admin/api/bio-pages/:id/leads/:leadId", h.AdminLeadDelete)
	r.GET("/bio/:slug", h.View)
	r.GET("/bio/:slug/vcard", h.VCard)
	r.POST("/bio/:slug/lead", h.LeadSubmit)
	return r, db
}

type bioV132Envelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func bioV132Request(t *testing.T, r *gin.Engine, method, target, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestBioV132CreateRenderVCardAndLeads(t *testing.T) {
	r, db := newBioV132TestApp(t)
	createBody := `{
		"slug":"v132-demo","title":"林小满","bio":"独立开发者，做小而美的工具。",
		"theme":"light","accent_color":"#db2777","button_style":"pill",
		"company":"小满工作室","role":"独立开发者","location":"西安",
		"contact_email":"me@example.com","contact_phone":"+86 138-0000-0000",
		"socials":[{"platform":"github","url":"https://github.com/example"},{"platform":"email","url":"hi@example.com"},{"platform":"wechat","url":"xm_2026"}],
		"lead_form_enabled":true,"lead_form_title":"合作咨询","lead_form_note":"留下需求，24 小时内回复。",
		"links":[{"title":"作品集","url":"https://93.184.216.34/work","description":"2026 精选"}]
	}`
	rec := bioV132Request(t, r, http.MethodPost, "/admin/api/bio-pages", "application/json", createBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("create status = %d body=%s", rec.Code, rec.Body.String())
	}
	var env bioV132Envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Code != 0 {
		t.Fatalf("create envelope = %+v err=%v", env, err)
	}
	var created model.BioPage
	if err := json.Unmarshal(env.Data, &created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if created.ID == 0 || created.AccentColor != "#db2777" || created.ButtonStyle != "pill" ||
		len(created.Socials) != 3 || created.Socials[1].URL != "mailto:hi@example.com" ||
		!created.LeadFormEnabled || created.LeadFormTitle != "合作咨询" {
		t.Fatalf("unexpected created page: %+v", created)
	}

	// Public page: accent class, pill button class, social icons, contact card,
	// vCard link and the script-free lead form.
	page := bioV132Request(t, r, http.MethodGet, "/bio/v132-demo", "", "")
	if page.Code != http.StatusOK {
		t.Fatalf("public page status = %d", page.Code)
	}
	html := page.Body.String()
	for _, want := range []string{
		`class="bio bio--light bio--accent-rose bio--btn-pill"`,
		`https://github.com/example`, `mailto:hi@example.com`, `xm_2026`,
		`独立开发者 · 小满工作室`, `西安`, `me@example.com`, `tel:+86138-0000-0000`,
		`/bio/v132-demo/vcard`, `合作咨询`, `留下需求，24 小时内回复。`,
		`<form class="bio-lead-form" method="post" action="https://s.example.com/bio/v132-demo/lead">`,
		`name="website"`, `bio.css?v=132`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("public page missing %q", want)
		}
	}

	// vCard download.
	vcard := bioV132Request(t, r, http.MethodGet, "/bio/v132-demo/vcard", "", "")
	if vcard.Code != http.StatusOK {
		t.Fatalf("vcard status = %d", vcard.Code)
	}
	if ct := vcard.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/vcard") {
		t.Errorf("vcard content-type = %q", ct)
	}
	if cd := vcard.Header().Get("Content-Disposition"); !strings.Contains(cd, `filename="v132-demo.vcf"`) {
		t.Errorf("vcard disposition = %q", cd)
	}
	vc := vcard.Body.String()
	for _, want := range []string{"BEGIN:VCARD\r\n", "VERSION:3.0\r\n", "FN:林小满\r\n", "ORG:小满工作室\r\n", "TITLE:独立开发者\r\n",
		"EMAIL;TYPE=INTERNET:me@example.com\r\n", "URL:https://s.example.com/bio/v132-demo\r\n", "URL:https://93.184.216.34/work\r\n", "END:VCARD\r\n"} {
		if !strings.Contains(vc, want) {
			t.Errorf("vcard missing %q\n%s", want, vc)
		}
	}

	// Lead submission succeeds and redirects with a status flag.
	form := url.Values{"name": {"张三"}, "email": {"zhang@example.com"}, "phone": {"13800000000"}, "message": {"想咨询报价"}}
	sub := bioV132Request(t, r, http.MethodPost, "/bio/v132-demo/lead", "application/x-www-form-urlencoded", form.Encode())
	if sub.Code != http.StatusSeeOther || sub.Header().Get("Location") != "/bio/v132-demo?lead=ok#lead" {
		t.Fatalf("lead submit = %d loc=%q", sub.Code, sub.Header().Get("Location"))
	}
	var leads []model.BioLead
	if err := db.Where("bio_page_id = ?", created.ID).Find(&leads).Error; err != nil || len(leads) != 1 {
		t.Fatalf("leads after submit = %d err=%v", len(leads), err)
	}
	if leads[0].Name != "张三" || leads[0].Email != "zhang@example.com" || leads[0].WorkspaceID != 1 {
		t.Errorf("unexpected lead row: %+v", leads[0])
	}

	// Honeypot submissions are acknowledged but never stored.
	trap := url.Values{"name": {"Bot"}, "email": {"bot@example.com"}, "website": {"http://spam.example"}}
	trapRec := bioV132Request(t, r, http.MethodPost, "/bio/v132-demo/lead", "application/x-www-form-urlencoded", trap.Encode())
	if trapRec.Code != http.StatusSeeOther || !strings.Contains(trapRec.Header().Get("Location"), "lead=ok") {
		t.Fatalf("honeypot response = %d loc=%q", trapRec.Code, trapRec.Header().Get("Location"))
	}
	var count int64
	db.Model(&model.BioLead{}).Where("bio_page_id = ?", created.ID).Count(&count)
	if count != 1 {
		t.Fatalf("honeypot must not store rows, count=%d", count)
	}

	// Missing name / contact details redirects back with an error flag.
	badForm := url.Values{"name": {""}, "email": {"a@b.co"}}
	badRec := bioV132Request(t, r, http.MethodPost, "/bio/v132-demo/lead", "application/x-www-form-urlencoded", badForm.Encode())
	if badRec.Code != http.StatusSeeOther || badRec.Header().Get("Location") != "/bio/v132-demo?lead=error#lead" {
		t.Fatalf("invalid lead response = %d loc=%q", badRec.Code, badRec.Header().Get("Location"))
	}
	db.Model(&model.BioLead{}).Where("bio_page_id = ?", created.ID).Count(&count)
	if count != 1 {
		t.Fatalf("invalid lead must not store rows, count=%d", count)
	}

	// Status banner renders when redirected back.
	okPage := bioV132Request(t, r, http.MethodGet, "/bio/v132-demo?lead=ok", "", "")
	if !strings.Contains(okPage.Body.String(), "已收到，感谢联系") {
		t.Error("lead=ok should render the success banner")
	}
	errPage := bioV132Request(t, r, http.MethodGet, "/bio/v132-demo?lead=error", "", "")
	if !strings.Contains(errPage.Body.String(), "请填写称呼以及邮箱或电话") {
		t.Error("lead=error should render the error banner")
	}

	// Admin lead inbox: list -> export -> delete.
	listRec := bioV132Request(t, r, http.MethodGet, "/admin/api/bio-pages/1/leads?page=1&per_page=20", "", "")
	var listEnv struct {
		Code int `json:"code"`
		Data struct {
			List  []model.BioLead `json:"list"`
			Total int64           `json:"total"`
			Page  int             `json:"page"`
		} `json:"data"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listEnv); err != nil || listEnv.Code != 0 || len(listEnv.Data.List) != 1 || listEnv.Data.Total != 1 {
		t.Fatalf("lead list = %s err=%v", listRec.Body.String(), err)
	}

	exportRec := bioV132Request(t, r, http.MethodGet, "/admin/api/bio-pages/1/leads/export", "", "")
	if exportRec.Code != http.StatusOK || !strings.HasPrefix(exportRec.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("export = %d ct=%q", exportRec.Code, exportRec.Header().Get("Content-Type"))
	}
	exportBody := exportRec.Body.String()
	if !strings.HasPrefix(exportBody, "\xEF\xBB\xBF") || !strings.Contains(exportBody, "称呼,邮箱,电话,留言") || !strings.Contains(exportBody, "张三") {
		t.Errorf("unexpected csv export: %q", exportBody)
	}

	delRec := bioV132Request(t, r, http.MethodDelete, "/admin/api/bio-pages/1/leads/1", "", "")
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete lead = %d %s", delRec.Code, delRec.Body.String())
	}
	db.Model(&model.BioLead{}).Count(&count)
	if count != 0 {
		t.Fatalf("lead not deleted, count=%d", count)
	}
	// Deleting the same lead again is a 404.
	again := bioV132Request(t, r, http.MethodDelete, "/admin/api/bio-pages/1/leads/1", "", "")
	if again.Code != http.StatusNotFound {
		t.Errorf("second delete = %d, want 404", again.Code)
	}
}

func TestBioV132LeadsDisabledAndWorkspaceIsolation(t *testing.T) {
	r, db := newBioV132TestApp(t)
	// Workspace 2 page; the default-workspace admin must not manage it.
	other := model.BioPage{WorkspaceID: 2, Slug: "other-ws", Title: "别的工作区", Published: true, LeadFormEnabled: true}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("seed other page: %v", err)
	}
	if rec := bioV132Request(t, r, http.MethodGet, "/admin/api/bio-pages/2/leads", "", ""); rec.Code != http.StatusNotFound {
		t.Errorf("cross-workspace lead list = %d, want 404", rec.Code)
	}
	if rec := bioV132Request(t, r, http.MethodGet, "/admin/api/bio-pages/2/leads/export", "", ""); rec.Code != http.StatusNotFound {
		t.Errorf("cross-workspace lead export = %d, want 404", rec.Code)
	}

	// Lead form disabled -> public POST answers 404 and stores nothing.
	disabled := model.BioPage{WorkspaceID: 1, Slug: "no-form", Title: "未开启留资", Published: true, LeadFormEnabled: false}
	if err := db.Create(&disabled).Error; err != nil {
		t.Fatalf("seed disabled page: %v", err)
	}
	form := url.Values{"name": {"李四"}, "email": {"lisi@example.com"}}
	rec := bioV132Request(t, r, http.MethodPost, "/bio/no-form/lead", "application/x-www-form-urlencoded", form.Encode())
	if rec.Code != http.StatusNotFound {
		t.Errorf("disabled lead form = %d, want 404", rec.Code)
	}
	var n int64
	db.Model(&model.BioLead{}).Count(&n)
	if n != 0 {
		t.Errorf("disabled form stored %d leads", n)
	}

	// Invalid social payload is rejected by create validation.
	badCreate := `{"slug":"bad-social","title":"坏图标","socials":[{"platform":"github","url":"ftp://example.com"}]}`
	if rec := bioV132Request(t, r, http.MethodPost, "/admin/api/bio-pages", "application/json", badCreate); rec.Code != http.StatusBadRequest {
		t.Errorf("bad social create = %d, want 400", rec.Code)
	}
}
