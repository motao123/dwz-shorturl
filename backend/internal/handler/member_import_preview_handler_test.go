package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

func memberImportPreviewRouter(h *MemberApiHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/member/api/links/import/preview", func(c *gin.Context) {
		c.Set("member_id", uint64(7))
		c.Next()
	}, h.PreviewImportLinks)
	return r
}

func TestMemberImportPreviewHandler(t *testing.T) {
	svc := &fakeMemberApiSvc{previewResult: &service.MemberImportPreviewResult{
		Total: 1, Valid: 1, Invalid: 0, Duplicate: 0,
		Rows: []service.MemberImportPreviewRow{{Index: 0, URL: "https://example.com/x", Status: "ok"}},
	}}
	r := memberImportPreviewRouter(NewMemberApiHandler(svc))
	w := doMemberJSON(r, http.MethodPost, "/member/api/links/import/preview", `{"content":"https://example.com/x,,,0"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !svc.previewCalled || svc.previewMember != 7 || svc.previewContent != "https://example.com/x,,,0" {
		t.Fatalf("service not called correctly: called=%v member=%d content=%q", svc.previewCalled, svc.previewMember, svc.previewContent)
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			Total     int                              `json:"total"`
			Valid     int                              `json:"valid"`
			Rows      []service.MemberImportPreviewRow `json:"rows"`
			TotalRows int                              `json:"total_rows"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env.Code != 0 || env.Data.Total != 1 || len(env.Data.Rows) != 1 || env.Data.Rows[0].URL != "https://example.com/x" {
		t.Fatalf("unexpected body: %s", w.Body.String())
	}
}

func TestMemberImportPreviewHandler_ValidationAndErrors(t *testing.T) {
	// Missing content → 400 before touching the service.
	svc := &fakeMemberApiSvc{}
	r := memberImportPreviewRouter(NewMemberApiHandler(svc))
	if w := doMemberJSON(r, http.MethodPost, "/member/api/links/import/preview", `{}`); w.Code != http.StatusBadRequest || svc.previewCalled {
		t.Fatalf("missing content: status=%d called=%v", w.Code, svc.previewCalled)
	}
	// Malformed JSON → 400.
	if w := doMemberJSON(r, http.MethodPost, "/member/api/links/import/preview", `{"content":`); w.Code != http.StatusBadRequest {
		t.Fatalf("malformed json: status=%d", w.Code)
	}
	// Service errors (unverified email, empty rows, too large) map to 400 envelopes.
	for _, svcErr := range []error{service.ErrEmailNotVerified, errString("no valid rows"), errString("import content too large")} {
		svcErrLocal := svcErr
		svc := &fakeMemberApiSvc{previewErr: svcErrLocal}
		w := doMemberJSON(memberImportPreviewRouter(NewMemberApiHandler(svc)), http.MethodPost, "/member/api/links/import/preview", `{"content":"x"}`)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), svcErrLocal.Error()) {
			t.Fatalf("service error %v: status=%d body=%s", svcErrLocal, w.Code, w.Body.String())
		}
	}
}

type errString string

func (e errString) Error() string { return string(e) }

var _ = httptest.NewRecorder
