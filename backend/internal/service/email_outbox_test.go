package service

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
)

type fakeOutboxStore struct {
	mu     sync.Mutex
	rows   []model.EmailDelivery
	nextID uint64
}

func (f *fakeOutboxStore) Create(d *model.EmailDelivery) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	d.ID = f.nextID
	if d.Status == "" {
		d.Status = "pending"
	}
	if d.MaxAttempts <= 0 {
		d.MaxAttempts = 3
	}
	cp := *d
	f.rows = append(f.rows, cp)
	return nil
}

func (f *fakeOutboxStore) ClaimDue(now time.Time, limit int) ([]model.EmailDelivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]model.EmailDelivery, 0, limit)
	for i := range f.rows {
		r := &f.rows[i]
		if r.Status != "pending" || r.NextAttemptAt == nil || r.NextAttemptAt.After(now) {
			continue
		}
		r.Status = "sending"
		r.Attempts++
		out = append(out, *r)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (f *fakeOutboxStore) MarkSent(id uint64, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.rows {
		if f.rows[i].ID == id {
			f.rows[i].Status = "sent"
			f.rows[i].SentAt = &at
			f.rows[i].Body = ""
			f.rows[i].LastError = ""
			f.rows[i].NextAttemptAt = nil
		}
	}
	return nil
}

func (f *fakeOutboxStore) MarkRetry(id uint64, next time.Time, errMsg string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.rows {
		if f.rows[i].ID == id {
			f.rows[i].Status = "pending"
			f.rows[i].NextAttemptAt = &next
			f.rows[i].LastError = errMsg
		}
	}
	return nil
}

func (f *fakeOutboxStore) MarkFailed(id uint64, errMsg string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.rows {
		if f.rows[i].ID == id {
			f.rows[i].Status = "failed"
			f.rows[i].LastError = errMsg
			f.rows[i].Body = ""
			f.rows[i].NextAttemptAt = nil
		}
	}
	return nil
}

func (f *fakeOutboxStore) ListRecent(limit int) ([]model.EmailDelivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.rows)
	if n > limit {
		n = limit
	}
	out := make([]model.EmailDelivery, 0, n)
	for i := len(f.rows) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, f.rows[i])
	}
	return out, nil
}

func (f *fakeOutboxStore) Stats(now time.Time) (*repository.EmailOutboxStats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := &repository.EmailOutboxStats{}
	since := now.Add(-24 * time.Hour)
	for _, r := range f.rows {
		switch r.Status {
		case "pending":
			st.Pending++
		case "sending":
			st.Sending++
		case "sent":
			if r.SentAt != nil && !r.SentAt.Before(since) {
				st.Sent24h++
			}
			if r.SentAt != nil && (st.LastSentAt == nil || r.SentAt.After(*st.LastSentAt)) {
				cp := *r.SentAt
				st.LastSentAt = &cp
			}
		case "failed":
			if r.UpdatedAt.IsZero() || !r.UpdatedAt.Before(since) {
				st.Failed24h++
			}
		}
	}
	return st, nil
}

func (f *fakeOutboxStore) DeleteOlderThan(cutoff time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var kept []model.EmailDelivery
	var deleted int64
	for _, r := range f.rows {
		if (r.Status == "sent" || r.Status == "failed") && r.CreatedAt.Before(cutoff) {
			deleted++
			continue
		}
		kept = append(kept, r)
	}
	f.rows = kept
	return deleted, nil
}

func (f *fakeOutboxStore) row(id uint64) model.EmailDelivery {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.ID == id {
			return r
		}
	}
	return model.EmailDelivery{}
}

// Without the worker goroutine, drive processing synchronously so assertions
// are deterministic.
func manualEmailService(store *fakeOutboxStore) *EmailService {
	svc := NewEmailService(testSMTPConfig("smtp.example.com", 465), nil).WithOutbox(store)
	svc.startOnce.Do(func() {})
	return svc
}

func TestEmailOutbox_PersistsThenDelivers(t *testing.T) {
	store := &fakeOutboxStore{}
	svc := manualEmailService(store)
	var delivered int
	svc.sendFn = func(to, subject, body string) error {
		if to != "member@example.com" || subject != "主题" || body != "正文" {
			t.Fatalf("unexpected send args: %q %q %q", to, subject, body)
		}
		delivered++
		return nil
	}
	if err := svc.EnqueueKind("expiry_reminder", "member@example.com", "主题", "正文"); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	row := store.row(1)
	if row.Status != "pending" || row.Kind != "expiry_reminder" || row.Body != "正文" || row.Attempts != 0 {
		t.Fatalf("pending row = %+v", row)
	}
	svc.processOutboxBatch()
	row = store.row(1)
	if delivered != 1 || row.Status != "sent" || row.Attempts != 1 || row.Body != "" || row.SentAt == nil {
		t.Fatalf("after delivery row = %+v delivered=%d", row, delivered)
	}
}

func TestEmailOutbox_RetriesWithBackoffThenFailsPermanently(t *testing.T) {
	store := &fakeOutboxStore{}
	svc := manualEmailService(store)
	svc.outboxRetryBase = time.Minute
	var calls int
	svc.sendFn = func(string, string, string) error {
		calls++
		return errors.New("smtp temporary failure")
	}
	if err := svc.EnqueueKind("verification", "member@example.com", "验证邮箱", "link"); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	svc.processOutboxBatch()
	row := store.row(1)
	if calls != 1 || row.Status != "pending" || row.Attempts != 1 || row.LastError != "smtp temporary failure" || row.Body != "link" {
		t.Fatalf("first failure row = %+v calls=%d", row, calls)
	}
	if row.NextAttemptAt == nil || row.NextAttemptAt.Before(time.Now().Add(50*time.Second)) {
		t.Fatalf("first retry should be scheduled ~1m later, got %v", row.NextAttemptAt)
	}

	// Make row due again: second failure backs off ~2m.
	due := time.Now().Add(-time.Second)
	store.mu.Lock()
	store.rows[0].NextAttemptAt = &due
	store.mu.Unlock()
	svc.processOutboxBatch()
	row = store.row(1)
	if calls != 2 || row.Status != "pending" || row.Attempts != 2 {
		t.Fatalf("second failure row = %+v calls=%d", row, calls)
	}
	if row.NextAttemptAt == nil || row.NextAttemptAt.Before(time.Now().Add(90*time.Second)) {
		t.Fatalf("second retry should be ~2m later, got %v", row.NextAttemptAt)
	}

	// Third attempt reaches maxAttempts=3 -> failed, body cleared.
	store.mu.Lock()
	store.rows[0].NextAttemptAt = &due
	store.mu.Unlock()
	svc.processOutboxBatch()
	row = store.row(1)
	if calls != 3 || row.Status != "failed" || row.Attempts != 3 || row.Body != "" || row.LastError == "" {
		t.Fatalf("final failure row = %+v calls=%d", row, calls)
	}
	// A failed row is never retried again.
	svc.processOutboxBatch()
	if calls != 3 {
		t.Fatalf("failed row retried again, calls=%d", calls)
	}
}

func TestEmailOutbox_SyncSendRecordsTerminalRows(t *testing.T) {
	store := &fakeOutboxStore{}
	svc := NewEmailService(testSMTPConfig("smtp.example.com", 465), nil).WithOutbox(store)
	svc.sendFn = func(string, string, string) error { return nil }
	if err := svc.SendKind("test_mail", "info@example.com", "测试", "body"); err != nil {
		t.Fatalf("send: %v", err)
	}
	row := store.row(1)
	if row.Status != "sent" || row.Kind != "test_mail" || row.Attempts != 1 || row.Body != "" || row.SentAt == nil {
		t.Fatalf("sync sent row = %+v", row)
	}

	svc.sendFn = func(string, string, string) error { return errors.New("smtp auth: 535") }
	if err := svc.SendKind("password_reset", "info@example.com", "重置", "body"); err == nil {
		t.Fatal("expected send error")
	}
	row = store.row(2)
	if row.Status != "failed" || !strings.Contains(row.LastError, "535") || row.Body != "" {
		t.Fatalf("sync failed row = %+v", row)
	}

	sum, err := svc.OutboxSummary(10)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if !sum.Enabled || !sum.OutboxAvailable || sum.Sent24h != 1 || sum.Failed24h != 1 || len(sum.Recent) != 2 || sum.LastSentAt == nil {
		t.Fatalf("summary = %+v", sum)
	}
	if got := sum.Recent[0].Recipient; got != "i***@example.com" {
		t.Fatalf("recent recipient must be masked, got %q", got)
	}
	if pending, failed, sent, _, ok := svc.OutboxMetrics(time.Now()); !ok || pending != 0 || failed != 1 || sent != 1 {
		t.Fatalf("metrics = %d/%d/%d ok=%v", pending, failed, sent, ok)
	}
}

func TestEmailOutbox_ResumesPendingRowsAfterRestart(t *testing.T) {
	store := &fakeOutboxStore{}
	now := time.Now().Add(-time.Minute)
	_ = store.Create(&model.EmailDelivery{Kind: "expiry_reminder", Recipient: "a@example.com", Subject: "s", Body: "b", Status: "pending", MaxAttempts: 3, NextAttemptAt: &now})
	svc := manualEmailService(store)
	svc.sendFn = func(string, string, string) error { return nil }
	svc.processOutboxBatch()
	if row := store.row(1); row.Status != "sent" {
		t.Fatalf("pending row from previous process should be delivered, got %+v", row)
	}
}

func configSMTPForTests() config.SMTPConfig {
	return testSMTPConfig("smtp.example.com", 465)
}

func TestEmailOutbox_SummaryWithoutStore(t *testing.T) {
	svc := NewEmailService(configSMTPForTests(), nil)
	sum, err := svc.OutboxSummary(5)
	if err != nil || sum.OutboxAvailable || !sum.Enabled || len(sum.Recent) != 0 {
		t.Fatalf("summary without store = %+v err=%v", sum, err)
	}
	if _, _, _, _, ok := svc.OutboxMetrics(time.Now()); ok {
		t.Fatal("metrics must be unavailable without outbox")
	}
}
