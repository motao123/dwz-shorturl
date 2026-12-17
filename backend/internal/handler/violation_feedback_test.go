package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// fakeViolationRepoForHandler is a minimal in-memory repo driving the handler
// tests. It mirrors the repository contract the handler depends on.
type fakeViolationRepoForHandler struct {
	mu       sync.Mutex
	rows     map[uint64]*model.ViolationReview
	byTicket map[string]uint64
	notified string
}

func (r *fakeViolationRepoForHandler) List(int, int, *int8, string) ([]model.ViolationReview, int64, error) {
	return nil, 0, nil
}
func (r *fakeViolationRepoForHandler) FindByID(id uint64) (*model.ViolationReview, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v, ok := r.rows[id]; ok {
		cp := *v
		return &cp, nil
	}
	return nil, gorm.ErrRecordNotFound
}
func (r *fakeViolationRepoForHandler) Create(*model.ViolationReview) error { return nil }
func (r *fakeViolationRepoForHandler) MarkReviewed(uint64, string) error   { return nil }
func (r *fakeViolationRepoForHandler) Delete(uint64) error                 { return nil }
func (r *fakeViolationRepoForHandler) MarkReviewedBatch([]uint64, string) (int64, error) {
	return 0, nil
}
func (r *fakeViolationRepoForHandler) DeleteBatch([]uint64) (int64, error) { return 0, nil }

func (r *fakeViolationRepoForHandler) FindByTicket(ticket string) (*model.ViolationReview, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.byTicket[ticket]
	if !ok || ticket == "" {
		return nil, gorm.ErrRecordNotFound
	}
	cp := *r.rows[id]
	return &cp, nil
}

func (r *fakeViolationRepoForHandler) SetFeedback(id uint64, result, note, notifyStatus, notifyError string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.rows[id]
	if !ok {
		return gorm.ErrRecordNotFound
	}
	v.FeedbackResult = result
	v.FeedbackNote = note
	v.NotifyStatus = notifyStatus
	v.NotifyError = notifyError
	now := time.Now()
	if result != "" {
		v.FeedbackAt = &now
	}
	return nil
}

func (r *fakeViolationRepoForHandler) MarkNotified(id uint64, status, errMsg string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.notified = status
	if v, ok := r.rows[id]; ok {
		v.NotifyStatus = status
		v.NotifyError = errMsg
	}
	return nil
}

// fakeAuditForFeedback records audit writes so the tests can assert the
// moderation feedback is traceable.
type fakeAuditForFeedback struct {
	mu      sync.Mutex
	actions []string
	details []string
}

func (f *fakeAuditForFeedback) Log(_ *uint64, action, _, _, detail, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, action)
	f.details = append(f.details, detail)
	return nil
}
func (f *fakeAuditForFeedback) List(int, int, repository.AuditFilters) ([]model.AuditLog, int64, error) {
	return nil, 0, nil
}
func (f *fakeAuditForFeedback) GetByID(uint64) (*model.AuditLog, error) { return nil, nil }
func (f *fakeAuditForFeedback) Anomalies() ([]service.AuditAnomaly, error) {
	return nil, nil
}
func (f *fakeAuditForFeedback) WithLogger(*zap.Logger) service.AuditService { return f }
func (f *fakeAuditForFeedback) WithDB(*gorm.DB) service.AuditService        { return f }

var _ service.AuditService = (*fakeAuditForFeedback)(nil)

func newFeedbackHandler(t *testing.T, rows ...*model.ViolationReview) (*ViolationHandler, *fakeViolationRepoForHandler, *fakeAuditForFeedback) {
	t.Helper()
	repo := &fakeViolationRepoForHandler{rows: map[uint64]*model.ViolationReview{}, byTicket: map[string]uint64{}}
	for _, r := range rows {
		cp := *r
		repo.rows[r.ID] = &cp
		if r.Ticket != "" {
			repo.byTicket[r.Ticket] = r.ID
		}
	}
	audit := &fakeAuditForFeedback{}
	svc := service.NewViolationService(repo)
	return NewViolationHandler(svc, audit), repo, audit
}

func putFeedback(h *ViolationHandler, id string, body string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.PUT("/admin/api/violations/:id/feedback", func(c *gin.Context) {
		c.Set("user_id", uint64(3))
		h.SetFeedback(c)
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/admin/api/violations/"+id+"/feedback", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	return w
}

func TestSetFeedbackHandlerPersistsAndAudits(t *testing.T) {
	h, repo, audit := newFeedbackHandler(t, &model.ViolationReview{
		ID: 1, URL: "https://example.com/x", UID: "abc123", Ticket: "K7Q2M4XZ6B3N5V7A",
		Contact: "reporter@example.com",
	})
	w := putFeedback(h, "1", `{"result":"removed","note":"已停止跳转","notify":false}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			FeedbackResult string `json:"feedback_result"`
			FeedbackNote   string `json:"feedback_note"`
			NotifyStatus   string `json:"notify_status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("bad response: %v", err)
	}
	if env.Code != 0 || env.Data.FeedbackResult != "removed" || env.Data.FeedbackNote != "已停止跳转" {
		t.Fatalf("unexpected response: %s", w.Body.String())
	}
	repo.mu.Lock()
	stored := repo.rows[1]
	repo.mu.Unlock()
	if stored.FeedbackResult != "removed" || stored.FeedbackNote != "已停止跳转" {
		t.Errorf("feedback not stored: %+v", stored)
	}
	if len(audit.actions) != 1 || audit.actions[0] != "violation_feedback" {
		t.Errorf("audit not written: %v", audit.actions)
	}
	if !strings.Contains(audit.details[0], "removed") {
		t.Errorf("audit detail missing the result: %s", audit.details[0])
	}
}

func TestSetFeedbackHandlerRejectsInvalidPayload(t *testing.T) {
	h, repo, audit := newFeedbackHandler(t, &model.ViolationReview{ID: 1})
	cases := []struct{ name, body string }{
		{"malformed json", `{"result":`},
		{"missing result", `{}`},
		{"unknown result", `{"result":"deleted"}`},
		{"over-long note", `{"result":"removed","note":"` + strings.Repeat("长", 501) + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := putFeedback(h, "1", tc.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
			}
		})
	}
	repo.mu.Lock()
	got := repo.rows[1].FeedbackResult
	repo.mu.Unlock()
	if got != "" {
		t.Errorf("invalid request must not modify the row, got %q", got)
	}
	if len(audit.actions) != 0 {
		t.Errorf("no audit entry expected for rejected requests: %v", audit.actions)
	}
	// Unknown id -> 404; non-numeric id -> 400.
	if w := putFeedback(h, "404", `{"result":"removed"}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown id status = %d, want 404", w.Code)
	}
	if w := putFeedback(h, "abc", `{"result":"removed"}`); w.Code != http.StatusBadRequest {
		t.Errorf("non-numeric id status = %d, want 400", w.Code)
	}
}

// The optional notification must never break the moderation write: with no SMTP
// configured the result is still saved and the notification is marked skipped.
func TestSetFeedbackHandlerNotifyWithoutSMTPIsSkippedNotFailed(t *testing.T) {
	h, repo, _ := newFeedbackHandler(t, &model.ViolationReview{ID: 2, Contact: "reporter@example.com"})
	w := putFeedback(h, "2", `{"result":"dismissed","notify":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	repo.mu.Lock()
	row := repo.rows[2]
	repo.mu.Unlock()
	if row.FeedbackResult != "dismissed" {
		t.Errorf("feedback lost when notify is impossible: %+v", row)
	}
	if row.NotifyStatus != "skipped" {
		t.Errorf("notify_status = %q, want skipped", row.NotifyStatus)
	}
}

// The public lookup must never echo reporter privacy or the internal memo.
func TestPublicReportStatusOmitsPrivacy(t *testing.T) {
	h, _, _ := newFeedbackHandler(t, &model.ViolationReview{
		ID: 3, UID: "abc124", Ticket: "K7Q2M4XZ6B3N5V7A", Reviewed: 1,
		IP: "203.0.113.9", Contact: "reporter@example.com", Detail: "举报详情",
		Note: "内部备注", FeedbackResult: "removed", FeedbackNote: "已处理",
	})
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/public/api/report-status", h.PublicReportStatus)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/public/api/report-status?ticket=k7q2m4xz6b3n5v7a", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, secret := range []string{"203.0.113.9", "reporter@example.com", "举报详情", "内部备注"} {
		if strings.Contains(body, secret) {
			t.Errorf("public report status leaks %q: %s", secret, body)
		}
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			Ticket      string `json:"ticket"`
			UID         string `json:"uid"`
			Result      string `json:"result"`
			ResultLabel string `json:"result_label"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.Ticket != "K7Q2M4XZ6B3N5V7A" || env.Data.UID != "abc124" || env.Data.Result != "removed" {
		t.Fatalf("unexpected payload: %s", body)
	}
}

func TestPublicReportStatusRejectsUnknownAndMalformedTickets(t *testing.T) {
	h, _, _ := newFeedbackHandler(t, &model.ViolationReview{ID: 3, Ticket: "K7Q2M4XZ6B3N5V7A"})
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/public/api/report-status", h.PublicReportStatus)
	for _, q := range []string{"", "?ticket=", "?ticket=not-a-ticket!", "?ticket=AAAAAAAAAAAAAAAA", "?ticket=0123"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/public/api/report-status"+q, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("query %q -> status %d, want 404", q, w.Code)
		}
		var env struct {
			Msg string `json:"msg"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &env)
		if !strings.Contains(env.Msg, "未找到") {
			t.Errorf("query %q -> msg %q, want the generic not-found text", q, env.Msg)
		}
	}
}

func TestNotificationStatusEndpoint(t *testing.T) {
	h, _, _ := newFeedbackHandler(t)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/admin/api/violations/notification-status", h.NotificationStatus)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/api/violations/notification-status", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

// The feedback routes must be permission-gated and the public lookup must not
// live inside the authenticated admin/member groups.
func TestViolationFeedbackRoutesAreGuarded(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRootForHandler(t), "backend", "internal", "router", "router.go"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	for _, want := range []string{
		`violations.PUT("/:id/feedback", middleware.RequirePermission("violations", "update"), h.Violation.SetFeedback)`,
		`violations.GET("/notification-status", middleware.RequirePermission("violations", "read"), h.Violation.NotificationStatus)`,
		`engine.GET("/public/api/report-status"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("router.go 缺少举报反馈路由绑定: %s", want)
		}
	}
	// The public lookup must be rate limited (ticket guessing is the only abuse).
	if !strings.Contains(body, `middleware.RateLimitByIP(rateLimiter, "report-status"`) {
		t.Error("public report-status route is not rate limited")
	}
	// And it must NOT sit inside the authenticated admin group.
	adminBlock := body[strings.Index(body, `admin := engine.Group("/admin/api")`):]
	if strings.Contains(adminBlock, "PublicReportStatus") {
		t.Error("PublicReportStatus must not be mounted inside the admin group")
	}
}
