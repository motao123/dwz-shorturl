package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// fakeMemberApiSvc embeds the interface so only the methods exercised by a test
// need to be implemented (v1.24 member growth / rules tests).
type fakeMemberApiSvc struct {
	service.MemberApiService

	createCalled bool
	createdOpts  service.LinkOptions
	createdGroup string
	createRecord *model.ShortUrl
	createErr    error

	updateCalled bool
	updatedID    uint64
	updatedOpts  []service.LinkUpdateOptions
	updateRecord *model.ShortUrl
	updateErr    error

	owned    *model.ShortUrl
	ownedErr error

	previewCalled  bool
	previewMember  uint64
	previewContent string
	previewResult  *service.MemberImportPreviewResult
	previewErr     error
}

func (f *fakeMemberApiSvc) PreviewImportLinks(memberID uint64, content string, ip string) (*service.MemberImportPreviewResult, error) {
	f.previewCalled = true
	f.previewMember = memberID
	f.previewContent = content
	if f.previewErr != nil {
		return nil, f.previewErr
	}
	if f.previewResult != nil {
		return f.previewResult, nil
	}
	return &service.MemberImportPreviewResult{}, nil
}

func (f *fakeMemberApiSvc) CreateLinkWithOptions(memberID uint64, url, title, custom string, expireDays int, ip, password string, domainID *uint64, options service.LinkOptions, group ...string) (*model.ShortUrl, error) {
	f.createCalled = true
	f.createdOpts = options
	if len(group) > 0 {
		f.createdGroup = group[0]
	}
	if f.createErr != nil {
		return nil, f.createErr
	}
	if f.createRecord != nil {
		return f.createRecord, nil
	}
	return &model.ShortUrl{ID: 99, UID: "mem001", LongURL: url, Title: title}, nil
}

func (f *fakeMemberApiSvc) UpdateLink(memberID, linkID uint64, longURL string, title *string, expireDays *int, password *string, opts ...service.LinkUpdateOptions) (*model.ShortUrl, error) {
	f.updateCalled = true
	f.updatedID = linkID
	f.updatedOpts = append([]service.LinkUpdateOptions(nil), opts...)
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	if f.updateRecord != nil {
		return f.updateRecord, nil
	}
	return &model.ShortUrl{ID: linkID, UID: "mem001", LongURL: longURL}, nil
}

func (f *fakeMemberApiSvc) GetOwnedLink(memberID, linkID uint64) (*model.ShortUrl, error) {
	if f.ownedErr != nil {
		return nil, f.ownedErr
	}
	if f.owned == nil {
		return nil, service.ErrMemberLinkNotFound
	}
	return f.owned, nil
}

func memberGrowthRouter(h *MemberApiHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	withMember := func(c *gin.Context) {
		c.Set("member_id", uint64(7))
		c.Next()
	}
	r.POST("/member/api/links", withMember, h.CreateLink)
	r.PUT("/member/api/links/:id", withMember, h.UpdateLink)
	return r
}

func doMemberJSON(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func TestMemberCreateLink_GrowthOptions(t *testing.T) {
	svc := &fakeMemberApiSvc{}
	r := memberGrowthRouter(NewMemberApiHandler(svc))
	w := doMemberJSON(r, http.MethodPost, "/member/api/links", `{
		"url":"https://example.com/member-growth",
		"title":"会员增长",
		"group_name":"活动",
		"max_visits":5,
		"forward_query":true,
		"og_title":" 会员预览标题 ",
		"og_description":"会员预览描述",
		"og_image":"https://example.com/og.png",
		"conv_track":true
	}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !svc.createCalled {
		t.Fatal("service was not called")
	}
	o := svc.createdOpts
	if !o.ForwardQuery || o.OGTitle != "会员预览标题" || o.OGDescription != "会员预览描述" ||
		o.OGImage != "https://example.com/og.png" || !o.ConvTrack {
		t.Fatalf("growth options not forwarded: %+v", o)
	}
	if o.MaxVisits == nil || *o.MaxVisits != 5 || svc.createdGroup != "活动" {
		t.Fatalf("existing limits/group regressed: %+v group=%q", o, svc.createdGroup)
	}
}

func TestMemberCreateLink_GrowthValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"og title too long", `{"url":"https://example.com/a","og_title":"` + strings.Repeat("标", 121) + `"}`},
		{"og description too long", `{"url":"https://example.com/a","og_description":"` + strings.Repeat("d", 256) + `"}`},
		{"og image private host", `{"url":"https://example.com/a","og_image":"http://127.0.0.1/og.png"}`},
		{"og image too long", `{"url":"https://example.com/a","og_image":"https://example.com/` + strings.Repeat("x", 2048) + `"}`},
		{"max visits zero", `{"url":"https://example.com/a","max_visits":0}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeMemberApiSvc{}
			r := memberGrowthRouter(NewMemberApiHandler(svc))
			w := doMemberJSON(r, http.MethodPost, "/member/api/links", tc.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status=%d want 400 body=%s", w.Code, w.Body.String())
			}
			if svc.createCalled {
				t.Fatal("service must not be called when validation fails")
			}
		})
	}
}

func TestMemberUpdateLink_GrowthOptionsThreeState(t *testing.T) {
	svc := &fakeMemberApiSvc{updateRecord: &model.ShortUrl{ID: 42, UID: "mem001", LongURL: "https://example.com/new"}}
	r := memberGrowthRouter(NewMemberApiHandler(svc))
	w := doMemberJSON(r, http.MethodPut, "/member/api/links/42", `{
		"long_url":"https://example.com/new",
		"forward_query":false,
		"og_title":"新标题",
		"og_image":"",
		"conv_track":true
	}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !svc.updateCalled || svc.updatedID != 42 || len(svc.updatedOpts) != 1 {
		t.Fatalf("update not forwarded: called=%v id=%d opts=%+v", svc.updateCalled, svc.updatedID, svc.updatedOpts)
	}
	o := svc.updatedOpts[0]
	if !o.ForwardQuerySet || o.ForwardQuery || !o.OGTitleSet || o.OGTitle != "新标题" ||
		!o.OGImageSet || o.OGImage != "" || !o.ConvTrackSet || !o.ConvTrack {
		t.Fatalf("growth update flags wrong: %+v", o)
	}
	if o.OGDescriptionSet {
		t.Fatalf("omitted og_description must stay unset: %+v", o)
	}

	// Plain edit (no growth keys) must not synthesize an options block.
	svc2 := &fakeMemberApiSvc{}
	r2 := memberGrowthRouter(NewMemberApiHandler(svc2))
	w = doMemberJSON(r2, http.MethodPut, "/member/api/links/42", `{"long_url":"https://example.com/plain"}`)
	if w.Code != http.StatusOK || !svc2.updateCalled || len(svc2.updatedOpts) != 0 {
		t.Fatalf("plain update: status=%d called=%v opts=%+v", w.Code, svc2.updateCalled, svc2.updatedOpts)
	}
}

func TestMemberUpdateLink_GrowthErrors(t *testing.T) {
	// Invalid OG payload: rejected before calling the service.
	svc := &fakeMemberApiSvc{}
	r := memberGrowthRouter(NewMemberApiHandler(svc))
	w := doMemberJSON(r, http.MethodPut, "/member/api/links/42", `{"long_url":"","og_title":"`+strings.Repeat("x", 121)+`"}`)
	if w.Code != http.StatusBadRequest || svc.updateCalled {
		t.Fatalf("invalid og title: status=%d called=%v", w.Code, svc.updateCalled)
	}

	// Foreign / missing link maps to 404 like the other member endpoints.
	svc2 := &fakeMemberApiSvc{updateErr: service.ErrMemberLinkNotFound}
	r2 := memberGrowthRouter(NewMemberApiHandler(svc2))
	w = doMemberJSON(r2, http.MethodPut, "/member/api/links/999", `{"long_url":"https://example.com/x"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing link: status=%d body=%s", w.Code, w.Body.String())
	}

	// Generic service error → 400 envelope.
	svc3 := &fakeMemberApiSvc{updateErr: errors.New("boom")}
	r3 := memberGrowthRouter(NewMemberApiHandler(svc3))
	w = doMemberJSON(r3, http.MethodPut, "/member/api/links/42", `{"long_url":"https://example.com/x"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("generic error: status=%d", w.Code)
	}
	var env struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env.Code == 0 {
		t.Fatalf("expected error envelope, got %s", w.Body.String())
	}
}

func TestIsOwnOGImageURLFor(t *testing.T) {
	token := strings.Repeat("a1", 24) // 48 hex chars
	cases := []struct {
		name string
		raw  string
		base string
		want bool
	}{
		{"same public host", "https://s.example.com/public/og-images/" + token, "https://s.example.com", true},
		{"base with trailing slash", "https://s.example.com/public/og-images/" + token, "https://s.example.com/", true},
		{"localhost deployment", "http://localhost:8080/public/og-images/" + token, "http://localhost:8080", true},
		{"host case insensitive", "https://S.Example.com/public/og-images/" + token, "https://s.example.com", true},
		{"different host", "https://cdn.example.com/public/og-images/" + token, "https://s.example.com", false},
		{"different port", "http://localhost:9999/public/og-images/" + token, "http://localhost:8080", false},
		{"short token", "http://localhost:8080/public/og-images/abc", "http://localhost:8080", false},
		{"non hex token", "http://localhost:8080/public/og-images/" + strings.Repeat("zz", 24), "http://localhost:8080", false},
		{"extra path", "http://localhost:8080/public/og-images/" + token + "/x", "http://localhost:8080", false},
		{"other path", "http://localhost:8080/admin/api/og-images/" + token, "http://localhost:8080", false},
		{"userinfo", "http://evil@localhost:8080/public/og-images/" + token, "http://localhost:8080", false},
		{"ftp scheme", "ftp://localhost:8080/public/og-images/" + token, "http://localhost:8080", false},
		{"empty base", "http://localhost:8080/public/og-images/" + token, "", false},
		{"empty raw", "", "http://localhost:8080", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isOwnOGImageURLFor(tc.raw, tc.base); got != tc.want {
				t.Errorf("isOwnOGImageURLFor(%q, %q) = %v want %v", tc.raw, tc.base, got, tc.want)
			}
		})
	}
}

func TestValidateOGFields_AllowsOwnUploadedImage(t *testing.T) {
	token := strings.Repeat("ab", 24)
	// Without a configured public base URL, an own-looking URL still goes
	// through SSRF validation: loopback is rejected. The unit-testable pure
	// matcher above covers the allow branch; this pins the safety fallback.
	if _, _, _, err := validateOGFields("", "", "http://127.0.0.1:8080/public/og-images/"+token); err == nil {
		t.Fatal("own-image path with loopback host and no configured base must still be rejected")
	}
	// Normal external URLs still pass (public literal IP avoids DNS in tests).
	if _, _, _, err := validateOGFields("标题", "描述", "https://93.184.216.34/og.png"); err != nil {
		t.Fatalf("public og image should pass: %v", err)
	}
}
