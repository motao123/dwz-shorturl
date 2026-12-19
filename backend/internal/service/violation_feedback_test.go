package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"gorm.io/gorm"
)

// fakeViolationRepo is an in-memory ViolationRepo covering the feedback path.
type fakeViolationRepo struct {
	mu       sync.Mutex
	rows     map[uint64]*model.ViolationReview
	notified map[uint64]string
}

func newFakeViolationRepo(rows ...*model.ViolationReview) *fakeViolationRepo {
	r := &fakeViolationRepo{rows: map[uint64]*model.ViolationReview{}, notified: map[uint64]string{}}
	for _, row := range rows {
		cp := *row
		r.rows[row.ID] = &cp
	}
	return r
}

func (r *fakeViolationRepo) List(int, int, *int8, string) ([]model.ViolationReview, int64, error) {
	return nil, 0, nil
}
func (r *fakeViolationRepo) FindByID(id uint64) (*model.ViolationReview, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v, ok := r.rows[id]; ok {
		cp := *v
		return &cp, nil
	}
	return nil, gorm.ErrRecordNotFound
}
func (r *fakeViolationRepo) Create(v *model.ViolationReview) error { return nil }
func (r *fakeViolationRepo) MarkReviewed(uint64, string) error     { return nil }
func (r *fakeViolationRepo) Delete(uint64) error                   { return nil }
func (r *fakeViolationRepo) MarkReviewedBatch([]uint64, string) (int64, error) {
	return 0, nil
}
func (r *fakeViolationRepo) DeleteBatch([]uint64) (int64, error) { return 0, nil }

func (r *fakeViolationRepo) FindByTicket(ticket string) (*model.ViolationReview, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ticket == "" {
		return nil, gorm.ErrRecordNotFound
	}
	for _, v := range r.rows {
		if v.Ticket == ticket {
			cp := *v
			return &cp, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeViolationRepo) SetFeedback(id uint64, result, note, notifyStatus, notifyError string) error {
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
		v.Reviewed = 1
		if v.ReviewedAt == nil {
			v.ReviewedAt = &now
		}
	}
	if notifyStatus != "" {
		v.NotifyAt = &now
	}
	return nil
}

func (r *fakeViolationRepo) MarkNotified(id uint64, status, errMsg string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.notified[id] = status
	if v, ok := r.rows[id]; ok {
		v.NotifyStatus = status
		v.NotifyError = errMsg
	}
	return nil
}

// fakeNotifier captures the last email without any SMTP dependency.
type fakeNotifier struct {
	mu       sync.Mutex
	enabled  bool
	fail     error
	sent     []string
	subjects []string
	bodies   []string
	done     chan struct{}
}

func (f *fakeNotifier) Enabled() bool { return f.enabled }
func (f *fakeNotifier) Send(to, subject, body string) error {
	f.mu.Lock()
	f.sent = append(f.sent, to)
	f.subjects = append(f.subjects, subject)
	f.bodies = append(f.bodies, body)
	f.mu.Unlock()
	if f.done != nil {
		defer func() {
			select {
			case <-f.done:
			default:
				close(f.done)
			}
		}()
	}
	return f.fail
}

// countingCounter satisfies pkg.Counter so the notification limiter is testable.
type countingCounter struct {
	mu sync.Mutex
	n  map[string]int64
}

func (c *countingCounter) IncrBy(_ context.Context, key string, n int64) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == nil {
		c.n = map[string]int64{}
	}
	c.n[key] += n
	return c.n[key], nil
}
func (c *countingCounter) Expire(context.Context, string, time.Duration) (bool, error) {
	return true, nil
}
func (c *countingCounter) TTL(context.Context, string) (time.Duration, error) {
	return -1 * time.Second, nil
}
func (c *countingCounter) Delete(context.Context, string) error       { return nil }
func (c *countingCounter) Get(context.Context, string) (int64, error) { return 0, nil }

func TestNewReportTicketAndNormalize(t *testing.T) {
	tk, err := NewReportTicket()
	if err != nil {
		t.Fatal(err)
	}
	if len(tk) != 16 {
		t.Fatalf("ticket length = %d, want 16 (%q)", len(tk), tk)
	}
	tk2, _ := NewReportTicket()
	if tk == tk2 {
		t.Fatal("two tickets must differ")
	}
	norm, err := NormalizeTicket(" " + strings.ToLower(tk[:4]) + "-" + strings.ToLower(tk[4:]) + " ")
	if err != nil || norm != tk {
		t.Fatalf("normalize failed: %q %v", norm, err)
	}
	for _, bad := range []string{"", "   ", "K7Q2M4XZ!B3N5V7A", strings.Repeat("A", 33), "0123"} {
		if _, err := NormalizeTicket(bad); !errors.Is(err, ErrViolationTicketNotFound) {
			t.Errorf("ticket %q must be rejected, got %v", bad, err)
		}
	}
}

func TestNormalizeFeedbackInput(t *testing.T) {
	for _, ok := range []string{"removed", "dismissed", "need_info", " REMOVED "} {
		if _, err := NormalizeFeedbackInput(FeedbackInput{Result: ok}); err != nil {
			t.Errorf("result %q must be accepted: %v", ok, err)
		}
	}
	if _, err := NormalizeFeedbackInput(FeedbackInput{}); err == nil {
		t.Error("empty result must be rejected")
	}
	if _, err := NormalizeFeedbackInput(FeedbackInput{Result: "deleted"}); err == nil {
		t.Error("unknown result must be rejected")
	}
	if _, err := NormalizeFeedbackInput(FeedbackInput{Result: "removed", Note: strings.Repeat("长", 501)}); err == nil {
		t.Error("over-long note must be rejected")
	}
	if out, err := NormalizeFeedbackInput(FeedbackInput{Result: " removed ", Note: "  已处理  "}); err != nil || out.Result != "removed" || out.Note != "已处理" {
		t.Errorf("normalization failed: %+v %v", out, err)
	}
}

func TestLooksLikeEmail(t *testing.T) {
	if !LooksLikeEmail("reporter@example.com") {
		t.Error("valid email rejected")
	}
	for _, bad := range []string{"", "   ", "微信 abc123", "a@b.com\r\nBcc: x@y.com", "a@b", "Name <a@b.com>", strings.Repeat("a", 130) + "@b.com"} {
		if LooksLikeEmail(bad) {
			t.Errorf("%q must not be treated as an email recipient", bad)
		}
	}
}

// The feedback the reporter reads back must never contain reporter metadata or
// the internal moderation memo.
func TestPublicStatusOmitsReporterPrivacy(t *testing.T) {
	now := time.Now()
	row := &model.ViolationReview{
		ID: 1, Ticket: "K7Q2M4XZ6B3N5V7A", UID: "abc123", Reviewed: 1,
		IP: "203.0.113.9", Contact: "reporter@example.com", Detail: "我的举报详情",
		Note:           "内部备注：这个人经常乱举报",
		FeedbackResult: FeedbackRemoved, FeedbackNote: "已停止跳转", FeedbackAt: &now,
	}
	pub := PublicStatus(row)
	if pub.Result != FeedbackRemoved || pub.ResultLabel != "已确认违规并处理" || pub.Note != "已停止跳转" || !pub.Reviewed {
		t.Fatalf("unexpected public view: %+v", pub)
	}
	joined := strings.Join([]string{pub.Ticket, pub.UID, pub.Result, pub.ResultLabel, pub.Note}, "|")
	for _, secret := range []string{"203.0.113.9", "reporter@example.com", "我的举报详情", "经常乱举报"} {
		if strings.Contains(joined, secret) {
			t.Errorf("public status leaks %q: %s", secret, joined)
		}
	}
	if PublicStatus(nil) != nil {
		t.Error("nil row must project to nil")
	}
}

func TestFeedbackBodyIncludesTicketAndNote(t *testing.T) {
	row := &model.ViolationReview{UID: "abc123", Ticket: "K7Q2M4XZ6B3N5V7A", FeedbackResult: FeedbackRemoved}
	body := FeedbackBody(row, "已核实并停止跳转")
	for _, want := range []string{"abc123", "已确认违规并处理", "已核实并停止跳转", "K7Q2M4XZ6B3N5V7A"} {
		if !strings.Contains(body, want) {
			t.Errorf("email body missing %q:\n%s", want, body)
		}
	}
}

func TestSetFeedbackPersistsOutwardAnswer(t *testing.T) {
	repo := newFakeViolationRepo(&model.ViolationReview{ID: 5, Ticket: "AAAA", UID: "abc123", Contact: "reporter@example.com"})
	svc := NewViolationService(repo)
	rec, err := svc.SetFeedback(5, FeedbackInput{Result: "removed", Note: "已处理"}, 9, nil)
	if err != nil {
		t.Fatalf("SetFeedback failed: %v", err)
	}
	if rec.FeedbackResult != "removed" || rec.FeedbackNote != "已处理" || rec.FeedbackAt == nil {
		t.Fatalf("feedback not persisted: %+v", rec)
	}
	// 回填结果意味着审核完成：对外状态必须显示已处理，且不能出现「有结果仍处理中」。
	if rec.Reviewed != 1 || rec.ReviewedAt == nil {
		t.Fatalf("feedback must mark the report reviewed: %+v", rec)
	}
	if pub := PublicStatus(rec); !pub.Reviewed || pub.Result != "removed" {
		t.Fatalf("public status after feedback = %+v", pub)
	}
	if rec.NotifyStatus != "" {
		t.Errorf("notify not requested but status = %q", rec.NotifyStatus)
	}
	// Unknown id -> ErrViolationNotFound, invalid input -> validation error.
	if _, err := svc.SetFeedback(404, FeedbackInput{Result: "removed"}, 9, nil); !errors.Is(err, ErrViolationNotFound) {
		t.Errorf("unknown id must return ErrViolationNotFound, got %v", err)
	}
	if _, err := svc.SetFeedback(5, FeedbackInput{Result: "nope"}, 9, nil); err == nil {
		t.Error("invalid result must be rejected")
	}
}

// Notify without SMTP must not fail the moderation write: it is recorded as
// skipped with a reason so the admin list tells the truth.
func TestSetFeedbackNotifySkippedWithoutSMTP(t *testing.T) {
	repo := newFakeViolationRepo(&model.ViolationReview{ID: 6, Contact: "reporter@example.com"})
	svc := NewViolationService(repo)
	rec, err := svc.SetFeedback(6, FeedbackInput{Result: "dismissed", Notify: true}, 9, nil)
	if err != nil {
		t.Fatalf("notify failure must not fail the write: %v", err)
	}
	if rec.NotifyStatus != "skipped" || !strings.Contains(rec.NotifyError, "SMTP") {
		t.Fatalf("expected skipped+reason, got %q / %q", rec.NotifyStatus, rec.NotifyError)
	}
}

// A non-email contact is never used as a mail recipient.
func TestSetFeedbackNotifySkippedForNonEmailContact(t *testing.T) {
	notifier := &fakeNotifier{enabled: true, done: make(chan struct{})}
	repo := newFakeViolationRepo(&model.ViolationReview{ID: 7, Contact: "微信 abc123"})
	svc := NewViolationService(repo).WithNotifierInterface(notifier)
	rec, err := svc.SetFeedback(7, FeedbackInput{Result: "removed", Notify: true}, 9, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec.NotifyStatus != "skipped" || !strings.Contains(rec.NotifyError, "邮箱") {
		t.Fatalf("expected skipped for non-email contact, got %q / %q", rec.NotifyStatus, rec.NotifyError)
	}
	if len(notifier.sent) != 0 {
		t.Errorf("no mail must be sent for a non-email contact, sent %v", notifier.sent)
	}
}

func TestSetFeedbackSendsNotificationOffRequestPath(t *testing.T) {
	notifier := &fakeNotifier{enabled: true, done: make(chan struct{})}
	repo := newFakeViolationRepo(&model.ViolationReview{
		ID: 8, UID: "abc123", Ticket: "K7Q2M4XZ6B3N5V7A", Contact: "reporter@example.com",
	})
	svc := NewViolationService(repo).WithNotifierInterface(notifier)
	rec, err := svc.SetFeedback(8, FeedbackInput{Result: "removed", Note: "已停止跳转", Notify: true}, 9, nil)
	if err != nil {
		t.Fatalf("SetFeedback failed: %v", err)
	}
	if rec.NotifyStatus != "pending" {
		t.Fatalf("notify status = %q, want pending", rec.NotifyStatus)
	}
	select {
	case <-notifier.done:
	case <-time.After(2 * time.Second):
		t.Fatal("notification goroutine did not run")
	}
	notifier.mu.Lock()
	defer notifier.mu.Unlock()
	if len(notifier.sent) != 1 || notifier.sent[0] != "reporter@example.com" {
		t.Fatalf("unexpected recipients: %v", notifier.sent)
	}
	if !strings.Contains(notifier.bodies[0], "已确认违规并处理") || !strings.Contains(notifier.bodies[0], "K7Q2M4XZ6B3N5V7A") {
		t.Errorf("email body missing outcome/ticket:\n%s", notifier.bodies[0])
	}
	// Give the background write-back a moment to land.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		repo.mu.Lock()
		got := repo.notified[8]
		repo.mu.Unlock()
		if got == "sent" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("notify status was not written back as sent")
}

// A failing SMTP send must not fail the write and must be recorded as failed.
func TestSetFeedbackNotificationFailureIsRecorded(t *testing.T) {
	notifier := &fakeNotifier{enabled: true, fail: errors.New("535 auth failed"), done: make(chan struct{})}
	repo := newFakeViolationRepo(&model.ViolationReview{ID: 9, Contact: "reporter@example.com"})
	svc := NewViolationService(repo).WithNotifierInterface(notifier)
	rec, err := svc.SetFeedback(9, FeedbackInput{Result: "dismissed", Notify: true}, 9, nil)
	if err != nil {
		t.Fatalf("SMTP failure must not fail the moderation write: %v", err)
	}
	if rec.FeedbackResult != "dismissed" {
		t.Errorf("feedback lost on notify failure: %+v", rec)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		repo.mu.Lock()
		v := repo.rows[9]
		status, errMsg := v.NotifyStatus, v.NotifyError
		repo.mu.Unlock()
		if status == "failed" {
			if !strings.Contains(errMsg, "535") {
				t.Errorf("failure reason not recorded: %q", errMsg)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("failed notification was not recorded")
}

// The per-report dedup window and the per-admin limiter both suppress a repeat
// notification instead of mailing the reporter again.
func TestSetFeedbackNotificationDedupAndLimiter(t *testing.T) {
	sent := time.Now()
	notifier := &fakeNotifier{enabled: true, done: make(chan struct{})}
	repo := newFakeViolationRepo(&model.ViolationReview{
		ID: 10, Contact: "reporter@example.com", NotifyStatus: "sent", NotifyAt: &sent,
	})
	svc := NewViolationService(repo).WithNotifierInterface(notifier)
	rec, err := svc.SetFeedback(10, FeedbackInput{Result: "removed", Notify: true}, 9, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec.NotifyStatus != "skipped" || !strings.Contains(rec.NotifyError, "24 小时") {
		t.Fatalf("repeat notify within window must be skipped, got %q / %q", rec.NotifyStatus, rec.NotifyError)
	}
	if len(notifier.sent) != 0 {
		t.Errorf("duplicate mail sent: %v", notifier.sent)
	}

	// Per-admin budget: 31 requests within the hour -> the last one is skipped.
	repo2 := newFakeViolationRepo()
	for i := uint64(1); i <= 31; i++ {
		repo2.rows[i] = &model.ViolationReview{ID: i, Contact: "reporter@example.com"}
	}
	notifier2 := &fakeNotifier{enabled: true, done: make(chan struct{})}
	svc2 := NewViolationService(repo2).WithNotifierInterface(notifier2)
	limiter := pkg.NewRateLimiterWithCounter(&countingCounter{})
	last := ""
	for i := uint64(1); i <= 31; i++ {
		rec, err := svc2.SetFeedback(i, FeedbackInput{Result: "removed", Notify: true}, 42, limiter)
		if err != nil {
			t.Fatalf("request %d failed: %v", i, err)
		}
		last = rec.NotifyStatus
	}
	if last != "skipped" {
		t.Errorf("31st notification must be rate-limited, got %q", last)
	}
}

func TestPublicStatusByTicket(t *testing.T) {
	repo := newFakeViolationRepo(&model.ViolationReview{
		ID: 11, Ticket: "K7Q2M4XZ6B3N5V7A", UID: "abc123", Reviewed: 1,
		FeedbackResult: FeedbackDismissed, FeedbackNote: "未发现违规",
		IP: "203.0.113.9", Contact: "reporter@example.com", Note: "内部备注",
	})
	svc := NewViolationService(repo)
	status, err := svc.PublicStatusByTicket("k7q2-m4xz6b3n5v7a")
	if err != nil {
		t.Fatalf("lookup failed: %v", err)
	}
	if status.UID != "abc123" || status.Result != FeedbackDismissed || status.ResultLabel != "未发现违规" {
		t.Fatalf("unexpected status: %+v", status)
	}
	// Every failure mode collapses to the same error.
	for _, bad := range []string{"", "not-a-ticket!", "AAAA", "ZZZZZZZZZZZZZZZZ"} {
		if _, err := svc.PublicStatusByTicket(bad); !errors.Is(err, ErrViolationTicketNotFound) {
			t.Errorf("ticket %q must yield ErrViolationTicketNotFound, got %v", bad, err)
		}
	}
}
