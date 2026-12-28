package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
)

func newCollabTestApp(t *testing.T) (*gin.Engine, *gorm.DB, service.ShortUrlService, service.AuditService) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if config.Get() == nil {
		path := filepath.Join(t.TempDir(), "config.yaml")
		body := "jwt:\n  secret: test-secret-for-unit-tests-only\n  member_secret: test-member-secret-for-unit-tests\npublic:\n  base_url: http://example.test\n"
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("write test config: %v", err)
		}
		if err := config.Init(path); err != nil {
			t.Fatalf("init test config: %v", err)
		}
	}
	db := newV121TestDB(t)
	if err := db.AutoMigrate(&model.Domain{}); err != nil {
		t.Fatalf("automigrate domain: %v", err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:0"})
	svc := service.NewShortUrlService(
		repository.NewShortUrlRepo(db),
		rdb,
		db,
		nil,
		repository.NewDomainRepo(db),
		nil,
	)
	auditSvc := service.NewAuditService(repository.NewAuditRepo(db))
	shortH := NewShortUrlHandler(svc, nil, config.RateLimitConfig{}, auditSvc, nil)
	collab := NewLinkCollabHandler(svc, auditSvc)
	r := gin.New()
	withCtx := func(c *gin.Context) {
		c.Set("workspace_id", uint64(service.DefaultWorkspaceID))
		c.Set("user_id", uint64(1))
		c.Next()
	}
	r.POST("/admin/api/short-urls", withCtx, shortH.Create)
	r.PUT("/admin/api/short-urls/:id", withCtx, shortH.Update)
	r.GET("/admin/api/short-urls/:id/history", withCtx, collab.History)
	r.POST("/admin/api/short-urls/batch-replace", withCtx, collab.BatchReplace)
	return r, db, svc, auditSvc
}

type collabEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func collabRequest(t *testing.T, r *gin.Engine, method, target, body string) (*httptest.ResponseRecorder, collabEnvelope) {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var env collabEnvelope
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	return rec, env
}

func createCollabLink(t *testing.T, r *gin.Engine, payload string) model.ShortUrl {
	t.Helper()
	rec, env := collabRequest(t, r, http.MethodPost, "/admin/api/short-urls", payload)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create link failed: %d %s", rec.Code, rec.Body.String())
	}
	var out model.ShortUrl
	if err := json.Unmarshal(env.Data, &out); err != nil {
		t.Fatalf("decode created link: %v", err)
	}
	return out
}

func TestLinkNotesThreeStateAndHistory(t *testing.T) {
	r, db, _, _ := newCollabTestApp(t)
	created := createCollabLink(t, r, `{
		"url":"https://93.184.216.34/notes-demo",
		"title":"备注演示",
		"notes":"  投放负责人：小王  ",
		"interstitial_enabled":true,"interstitial_title":"即将前往","interstitial_delay":4,
		"pixels":[{"type":"meta","id":"123456"}]
	}`)
	if created.Notes != "投放负责人：小王" {
		t.Errorf("create notes = %q", created.Notes)
	}
	if !created.InterstitialEnabled || created.InterstitialDelay != 4 || len(created.Pixels) != 1 {
		t.Errorf("create must persist interstitial/pixels: %+v", created)
	}
	if created.Notes == "" || !strings.Contains(created.ShortURL, "/"+created.UID) {
		t.Errorf("unexpected created link: %+v", created)
	}

	// Edit with notes omitted keeps the existing memo (three-state).
	rec, env := collabRequest(t, r, http.MethodPut, fmt.Sprintf("/admin/api/short-urls/%d", created.ID), `{"title":"备注演示 v2"}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("update without notes failed: %d %s", rec.Code, rec.Body.String())
	}
	var afterKeep model.ShortUrl
	_ = json.Unmarshal(env.Data, &afterKeep)
	if afterKeep.Notes != "投放负责人：小王" || afterKeep.Title != "备注演示 v2" {
		t.Errorf("notes should be kept when omitted: %+v", afterKeep)
	}

	// Empty string clears the memo.
	rec, env = collabRequest(t, r, http.MethodPut, fmt.Sprintf("/admin/api/short-urls/%d", created.ID), `{"notes":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear notes failed: %d %s", rec.Code, rec.Body.String())
	}
	var afterClear model.ShortUrl
	_ = json.Unmarshal(env.Data, &afterClear)
	if afterClear.Notes != "" {
		t.Errorf("notes should be cleared, got %q", afterClear.Notes)
	}

	// Over-long memo rejected.
	long := strings.Repeat("长", maxLinkNotesRunes+1)
	rec, _ = collabRequest(t, r, http.MethodPut, fmt.Sprintf("/admin/api/short-urls/%d", created.ID), `{"notes":"`+long+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("over-long notes = %d, want 400", rec.Code)
	}

	// History returns the audit trail, newest first.
	rec, env = collabRequest(t, r, http.MethodGet, fmt.Sprintf("/admin/api/short-urls/%d/history", created.ID), "")
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("history failed: %d %s", rec.Code, rec.Body.String())
	}
	var history []model.AuditLog
	if err := json.Unmarshal(env.Data, &history); err != nil {
		t.Fatalf("decode history: %v", err)
	}
	if len(history) < 3 {
		t.Fatalf("history entries = %d, want >= 3 (create + 2 updates)", len(history))
	}
	if history[0].Action != "short_url_update" || history[len(history)-1].Action != "short_url_create" {
		t.Errorf("history order unexpected: first=%s last=%s", history[0].Action, history[len(history)-1].Action)
	}
	var auditCount int64
	db.Model(&model.AuditLog{}).Where("resource = ? AND resource_id = ?", "short_url", fmt.Sprintf("%d", created.ID)).Count(&auditCount)
	if auditCount < 3 {
		t.Errorf("audit rows = %d, want >= 3", auditCount)
	}

	// Unknown link -> 404.
	if rec, _ := collabRequest(t, r, http.MethodGet, "/admin/api/short-urls/999999/history", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown link history = %d, want 404", rec.Code)
	}
}

func TestBatchReplaceDryRunApplyAndValidation(t *testing.T) {
	r, db, svc, _ := newCollabTestApp(t)
	l1 := createCollabLink(t, r, `{"url":"https://93.184.216.34/old/page1"}`)
	l2 := createCollabLink(t, r, `{"url":"https://93.184.216.34/old/page2"}`)
	l3 := createCollabLink(t, r, `{"url":"https://93.184.216.35/keep"}`)

	body := fmt.Sprintf(`{"ids":[%d,%d,%d],"old":"https://93.184.216.34/old","new":"https://93.184.216.34/new","dry_run":true}`, l1.ID, l2.ID, l3.ID)
	rec, env := collabRequest(t, r, http.MethodPost, "/admin/api/short-urls/batch-replace", body)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("dry run failed: %d %s", rec.Code, rec.Body.String())
	}
	var preview service.BatchReplaceResult
	_ = json.Unmarshal(env.Data, &preview)
	if !preview.DryRun || preview.Matched != 2 || preview.Unchanged != 1 || preview.Updated != 0 || len(preview.Items) != 2 {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	if preview.Items[0].After != "https://93.184.216.34/new/page1" || !preview.Items[0].Valid {
		t.Errorf("unexpected preview item: %+v", preview.Items[0])
	}
	// Dry run must not write anything.
	var stillOld model.ShortUrl
	db.First(&stillOld, l1.ID)
	if stillOld.LongURL != "https://93.184.216.34/old/page1" {
		t.Errorf("dry run modified long_url: %s", stillOld.LongURL)
	}

	// Apply.
	body = fmt.Sprintf(`{"ids":[%d,%d,%d],"old":"https://93.184.216.34/old","new":"https://93.184.216.34/new"}`, l1.ID, l2.ID, l3.ID)
	rec, env = collabRequest(t, r, http.MethodPost, "/admin/api/short-urls/batch-replace", body)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("apply failed: %d %s", rec.Code, rec.Body.String())
	}
	var applied service.BatchReplaceResult
	_ = json.Unmarshal(env.Data, &applied)
	if applied.Updated != 2 || applied.Matched != 2 || applied.DryRun {
		t.Fatalf("unexpected apply result: %+v", applied)
	}
	var updated model.ShortUrl
	db.First(&updated, l1.ID)
	if updated.LongURL != "https://93.184.216.34/new/page1" || updated.URLHash == stillOld.URLHash {
		t.Errorf("link not rewritten correctly: %+v", updated)
	}
	// Per-link replacement history is recorded with before/after detail.
	_, env = collabRequest(t, r, http.MethodGet, fmt.Sprintf("/admin/api/short-urls/%d/history", l1.ID), "")
	var history []model.AuditLog
	_ = json.Unmarshal(env.Data, &history)
	foundReplace := false
	for _, h := range history {
		if h.Action == "short_url_batch_replace" && h.Detail != nil &&
			strings.Contains(string(*h.Detail), "https://93.184.216.34/new/page1") {
			foundReplace = true
		}
	}
	if !foundReplace {
		t.Errorf("batch replace history entry missing: %+v", history)
	}

	// Collision with another link's target is rejected atomically.
	lA := createCollabLink(t, r, `{"url":"https://93.184.216.34/alpha"}`)
	lB := createCollabLink(t, r, `{"url":"https://93.184.216.34/beta"}`)
	_ = lB
	rec, env = collabRequest(t, r, http.MethodPost, "/admin/api/short-urls/batch-replace",
		fmt.Sprintf(`{"ids":[%d],"old":"alpha","new":"beta"}`, lA.ID))
	if rec.Code != http.StatusBadRequest || env.Code == 0 {
		t.Fatalf("collision replace should be rejected: %d %s", rec.Code, rec.Body.String())
	}
	var collided model.ShortUrl
	db.First(&collided, lA.ID)
	if collided.LongURL != "https://93.184.216.34/alpha" {
		t.Errorf("failed replace must not modify the link: %s", collided.LongURL)
	}

	// Invalid resulting URL fails the dry-run preview and blocks execution.
	rec, env = collabRequest(t, r, http.MethodPost, "/admin/api/short-urls/batch-replace",
		fmt.Sprintf(`{"ids":[%d],"old":"https://","new":"ftp://","dry_run":true}`, l1.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("invalid preview status = %d", rec.Code)
	}
	var invalidPreview service.BatchReplaceResult
	_ = json.Unmarshal(env.Data, &invalidPreview)
	if invalidPreview.Skipped != 1 || len(invalidPreview.Items) != 1 || invalidPreview.Items[0].Valid {
		t.Errorf("invalid preview = %+v", invalidPreview)
	}
	rec, env = collabRequest(t, r, http.MethodPost, "/admin/api/short-urls/batch-replace",
		fmt.Sprintf(`{"ids":[%d],"old":"https://","new":"ftp://"}`, l1.ID))
	if rec.Code != http.StatusBadRequest || env.Code == 0 {
		t.Fatalf("invalid apply should fail: %d %s", rec.Code, rec.Body.String())
	}

	// Validation: empty old / identical old & new / unknown ids.
	if rec, _ := collabRequest(t, r, http.MethodPost, "/admin/api/short-urls/batch-replace", fmt.Sprintf(`{"ids":[%d],"old":"   ","new":"x"}`, l1.ID)); rec.Code != http.StatusBadRequest {
		t.Errorf("empty old = %d, want 400", rec.Code)
	}
	if rec, _ := collabRequest(t, r, http.MethodPost, "/admin/api/short-urls/batch-replace", fmt.Sprintf(`{"ids":[%d],"old":"a","new":"a"}`, l1.ID)); rec.Code != http.StatusBadRequest {
		t.Errorf("same old/new = %d, want 400", rec.Code)
	}

	// Cross-workspace ids are skipped and never modified.
	other, err := svc.WithWorkspace(2).Create("https://93.184.216.34/old/ws2", "", 0, nil, nil, "admin", "127.0.0.1", "")
	if err != nil {
		t.Fatalf("create ws2 link: %v", err)
	}
	rec, env = collabRequest(t, r, http.MethodPost, "/admin/api/short-urls/batch-replace",
		fmt.Sprintf(`{"ids":[%d],"old":"old","new":"new","dry_run":true}`, other.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("cross-workspace preview = %d", rec.Code)
	}
	var cross service.BatchReplaceResult
	_ = json.Unmarshal(env.Data, &cross)
	if cross.Matched != 0 || cross.Skipped != 1 {
		t.Errorf("cross-workspace preview = %+v", cross)
	}
	var untouched model.ShortUrl
	db.First(&untouched, other.ID)
	if untouched.LongURL != "https://93.184.216.34/old/ws2" {
		t.Errorf("cross-workspace link modified: %s", untouched.LongURL)
	}
}
