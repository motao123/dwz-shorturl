package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// 1x1 transparent PNG (same fixture as the integration suite).
const testOGPNGDataURL = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func ogImageTestRouter(h *OGImageHandler, memberID, adminID uint64) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/member/api/og-images", func(c *gin.Context) {
		if memberID > 0 {
			c.Set("member_id", memberID)
		}
		c.Next()
	}, h.MemberUpload)
	r.POST("/admin/api/og-images", func(c *gin.Context) {
		if adminID > 0 {
			c.Set("user_id", adminID)
			c.Set("workspace_id", uint64(1))
		}
		c.Next()
	}, h.Upload)
	r.GET("/public/og-images/:token", h.Serve)
	return r
}

func TestMemberOGImageUpload_StoresWithMemberID(t *testing.T) {
	db := newV121TestDB(t)
	h := NewOGImageHandler(db, nil)
	r := ogImageTestRouter(h, 7, 0)

	w := doMemberJSON(r, http.MethodPost, "/member/api/og-images", `{"data":"`+testOGPNGDataURL+`"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("upload status=%d body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Data struct {
			Token     string `json:"token"`
			URL       string `json:"url"`
			Mime      string `json:"mime"`
			SizeBytes int    `json:"size_bytes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response: %v (%s)", err, w.Body.String())
	}
	if len(env.Data.Token) != 48 || env.Data.Mime != "image/png" || env.Data.SizeBytes == 0 ||
		!strings.HasSuffix(env.Data.URL, "/public/og-images/"+env.Data.Token) {
		t.Fatalf("unexpected upload payload: %+v", env.Data)
	}
	var row model.OGImage
	if err := db.Where("token = ?", env.Data.Token).First(&row).Error; err != nil {
		t.Fatalf("row missing: %v", err)
	}
	if row.MemberID == nil || *row.MemberID != 7 || row.WorkspaceID != service.DefaultWorkspaceID || row.CreatedBy != nil {
		t.Fatalf("member upload row fields wrong: %+v", row)
	}

	// Public read-only endpoint serves the member-uploaded image.
	req := httptest.NewRequest(http.MethodGet, "/public/og-images/"+env.Data.Token, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || rec.Body.Len() == 0 {
		t.Fatalf("serve member image: status=%d ct=%q len=%d", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
}

func TestMemberOGImageUpload_ValidationAndAuth(t *testing.T) {
	db := newV121TestDB(t)
	h := NewOGImageHandler(db, nil)

	// Unauthenticated (no member_id in context) → 401.
	unauth := ogImageTestRouter(h, 0, 0)
	if w := doMemberJSON(unauth, http.MethodPost, "/member/api/og-images", `{"data":"`+testOGPNGDataURL+`"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status=%d body=%s", w.Code, w.Body.String())
	}

	r := ogImageTestRouter(h, 7, 0)
	bad := []struct {
		name string
		body string
	}{
		{"missing data", `{}`},
		{"not an image", `{"data":"data:text/plain;base64,aGVsbG8="}`},
		{"svg rejected", `{"data":"data:image/svg+xml;base64,PHN2Zz48L3N2Zz4="}`},
		{"bad base64", `{"data":"data:image/png;base64,***"}`},
		{"mime mismatch", `{"data":"data:image/jpeg;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="}`},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if w := doMemberJSON(r, http.MethodPost, "/member/api/og-images", tc.body); w.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
		})
	}
	var count int64
	if err := db.Model(&model.OGImage{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("rejected uploads must not persist rows: count=%d err=%v", count, err)
	}
}

func TestMemberOGImageUpload_QuotaIsolatedFromWorkspace(t *testing.T) {
	db := newV121TestDB(t)
	h := NewOGImageHandler(db, nil)
	r := ogImageTestRouter(h, 7, 1)

	// Fill 50 member rows → cap reached (OGImageMaxPerMember).
	for i := 0; i < service.OGImageMaxPerMember; i++ {
		mid := uint64(7)
		row := model.OGImage{WorkspaceID: service.DefaultWorkspaceID, MemberID: &mid,
			Token: fmt.Sprintf("%048x", i+1), Mime: "image/png", SizeBytes: 1, Data: []byte{1}}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed member image %d: %v", i, err)
		}
	}
	if w := doMemberJSON(r, http.MethodPost, "/member/api/og-images", `{"data":"`+testOGPNGDataURL+`"}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "上限") {
		t.Fatalf("member quota not enforced: status=%d body=%s", w.Code, w.Body.String())
	}

	// A different member still has their own quota.
	rOther := ogImageTestRouter(h, 8, 0)
	if w := doMemberJSON(rOther, http.MethodPost, "/member/api/og-images", `{"data":"`+testOGPNGDataURL+`"}`); w.Code != http.StatusOK {
		t.Fatalf("other member should upload: status=%d body=%s", w.Code, w.Body.String())
	}

	// Admin (workspace 1) quota is unaffected by member uploads: 200 admin rows
	// fill it, while the 50 member rows are excluded.
	for i := 0; i < service.OGImageMaxPerWorkspace; i++ {
		row := model.OGImage{WorkspaceID: 1, Token: fmt.Sprintf("a%047x", i+1), Mime: "image/png", SizeBytes: 1, Data: []byte{1}}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed admin image %d: %v", i, err)
		}
	}
	if w := doMemberJSON(r, http.MethodPost, "/admin/api/og-images", `{"data":"`+testOGPNGDataURL+`"}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "上限") {
		t.Fatalf("workspace quota not enforced: status=%d body=%s", w.Code, w.Body.String())
	}

	// Remove one admin image → the admin upload succeeds again even though the
	// member rows still exist (quota queries are isolated by member_id).
	if err := db.Where("workspace_id = ? AND member_id IS NULL", 1).Limit(1).Delete(&model.OGImage{}).Error; err != nil {
		t.Fatalf("free admin quota: %v", err)
	}
	if w := doMemberJSON(r, http.MethodPost, "/admin/api/og-images", `{"data":"`+testOGPNGDataURL+`"}`); w.Code != http.StatusOK {
		t.Fatalf("admin upload after freeing quota: status=%d body=%s", w.Code, w.Body.String())
	}
	var adminRow model.OGImage
	if err := db.Where("workspace_id = ? AND member_id IS NULL", 1).Order("id DESC").First(&adminRow).Error; err != nil {
		t.Fatalf("admin row missing: %v", err)
	}
	if adminRow.MemberID != nil || adminRow.CreatedBy == nil || *adminRow.CreatedBy != 1 {
		t.Fatalf("admin upload row fields wrong: %+v", adminRow)
	}
}
