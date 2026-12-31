package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func newDomainHandlerApp(t *testing.T) (*gin.Engine, *gorm.DB, model.Domain) {
	t.Helper()
	db := newV121TestDB(t)
	if err := db.AutoMigrate(&model.Domain{}); err != nil {
		t.Fatalf("automigrate domain: %v", err)
	}
	row := model.Domain{WorkspaceID: 1, Domain: "fallback.example.com", Scheme: "https", Name: "原始备注", Project: "原始项目", Status: 1, Priority: 10}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed domain: %v", err)
	}
	svc := service.NewDomainService(repository.NewDomainRepo(db))
	h := NewDomainHandler(svc, nil)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	withCtx := func(c *gin.Context) {
		c.Set("workspace_id", uint64(1))
		c.Set("user_id", uint64(1))
		c.Next()
	}
	r.PUT("/admin/api/domains/:id", withCtx, h.Update)
	r.POST("/admin/api/domains", withCtx, h.Create)
	return r, db, row
}

func putDomainJSON(t *testing.T, r *gin.Engine, id string, body string) (*httptest.ResponseRecorder, collabEnvelope) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/admin/api/domains/"+id, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env collabEnvelope
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	return w, env
}

func TestDomainUpdateFallbackPointersAndMerge(t *testing.T) {
	r, db, row := newDomainHandlerApp(t)
	id := jsonTagUint(row.ID)

	// Full update with all fallbacks configured.
	w, env := putDomainJSON(t, r, id, `{
		"domain":"fallback.example.com","scheme":"https","name":"新备注","project":"新项目","status":1,"priority":10,
		"fallback_invalid_url":"https://example.com/invalid",
		"fallback_expired_url":"https://example.com/expired",
		"fallback_exhausted_url":"https://example.com/exhausted"
	}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("full fallback update failed: %d %s", w.Code, w.Body.String())
	}
	var out model.Domain
	if err := json.Unmarshal(env.Data, &out); err != nil {
		t.Fatalf("decode domain: %v", err)
	}
	if out.FallbackInvalidURL != "https://example.com/invalid" || out.FallbackExpiredURL != "https://example.com/expired" || out.FallbackExhaustedURL != "https://example.com/exhausted" {
		t.Fatalf("fallback fields = %+v", out)
	}

	// Fallback-only update: omitted fallback fields are preserved, and base
	// name/project are not wiped.
	w, env = putDomainJSON(t, r, id, `{"fallback_expired_url":"https://example.com/expired-v2"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("fallback-only update failed: %d %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(env.Data, &out)
	if out.FallbackInvalidURL != "https://example.com/invalid" || out.FallbackExpiredURL != "https://example.com/expired-v2" || out.FallbackExhaustedURL != "https://example.com/exhausted" {
		t.Fatalf("partial fallback merge = %+v", out)
	}
	if out.Name != "新备注" || out.Project != "新项目" {
		t.Fatalf("fallback-only update wiped base fields: name=%q project=%q", out.Name, out.Project)
	}

	// Explicit empty string clears one fallback while keeping the others.
	w, env = putDomainJSON(t, r, id, `{"fallback_invalid_url":""}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("clearing one fallback failed: %d %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(env.Data, &out)
	if out.FallbackInvalidURL != "" || out.FallbackExpiredURL != "https://example.com/expired-v2" || out.FallbackExhaustedURL != "https://example.com/exhausted" {
		t.Fatalf("single fallback clear = %+v", out)
	}

	// Invalid fallback URL is rejected without modifying any persisted field.
	w, env = putDomainJSON(t, r, id, `{
		"domain":"should-not-save.example.com","scheme":"http","name":"不应保存","project":"不应保存","priority":99,
		"fallback_invalid_url":"javascript:alert(1)"
	}`)
	if w.Code != http.StatusBadRequest || env.Code == 0 {
		t.Fatalf("unsafe fallback should be rejected: %d %s", w.Code, w.Body.String())
	}
	var stored model.Domain
	if err := db.First(&stored, row.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Domain != "fallback.example.com" || stored.Name != "新备注" || stored.FallbackInvalidURL != "" || stored.FallbackExpiredURL != "https://example.com/expired-v2" {
		t.Fatalf("invalid fallback update was partially persisted: %+v", stored)
	}
}

func TestDomainCreateWithFallbackURLs(t *testing.T) {
	r, db, _ := newDomainHandlerApp(t)

	post := func(body string) (*httptest.ResponseRecorder, collabEnvelope) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/admin/api/domains", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var env collabEnvelope
		_ = json.Unmarshal(w.Body.Bytes(), &env)
		return w, env
	}

	w, env := post(`{
		"domain":"created-fb.example.com","scheme":"https","name":"新域名","project":"项目","priority":5,
		"fallback_invalid_url":"https://example.com/404",
		"fallback_expired_url":"https://example.com/expired",
		"fallback_exhausted_url":"https://example.com/exhausted"
	}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create with fallbacks failed: %d %s", w.Code, w.Body.String())
	}
	var out model.Domain
	if err := json.Unmarshal(env.Data, &out); err != nil {
		t.Fatalf("decode created domain: %v", err)
	}
	if out.FallbackInvalidURL != "https://example.com/404" ||
		out.FallbackExpiredURL != "https://example.com/expired" ||
		out.FallbackExhaustedURL != "https://example.com/exhausted" {
		t.Fatalf("created fallbacks = %+v", out)
	}
	var stored model.Domain
	if err := db.Where("domain = ?", "created-fb.example.com").First(&stored).Error; err != nil {
		t.Fatalf("created domain not persisted: %v", err)
	}
	if stored.FallbackInvalidURL != "https://example.com/404" || stored.FallbackExhaustedURL != "https://example.com/exhausted" {
		t.Fatalf("stored created fallbacks = %+v", stored)
	}

	// Unsafe URL: rejected and no row written.
	w, env = post(`{"domain":"bad-fb.example.com","scheme":"https","fallback_expired_url":"javascript:alert(1)"}`)
	if w.Code != http.StatusBadRequest || env.Code == 0 {
		t.Fatalf("unsafe create fallback should be rejected: %d %s", w.Code, w.Body.String())
	}
	var n int64
	if err := db.Model(&model.Domain{}).Where("domain = ?", "bad-fb.example.com").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("rejected create persisted %d rows", n)
	}
}
