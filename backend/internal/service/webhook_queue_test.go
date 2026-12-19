package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"

	"gorm.io/gorm"
)

type fakeWebhookQueue struct {
	mu       sync.Mutex
	jobs     map[uint64]*model.WebhookJob
	nextID   uint64
	created  []model.WebhookJob
	success  []uint64
	retries  []uint64
	failed   []uint64
	stats    *repository.WebhookJobStats
	requeued []uint64
}

func newFakeWebhookQueue() *fakeWebhookQueue {
	return &fakeWebhookQueue{jobs: map[uint64]*model.WebhookJob{}, stats: &repository.WebhookJobStats{}}
}

func (q *fakeWebhookQueue) CreateJob(j *model.WebhookJob) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.nextID++
	j.ID = q.nextID
	cp := *j
	q.jobs[j.ID] = &cp
	q.created = append(q.created, cp)
	return nil
}
func (q *fakeWebhookQueue) ClaimDueJobs(time.Time, int, time.Duration) ([]model.WebhookJob, error) {
	return nil, nil
}
func (q *fakeWebhookQueue) MarkJobSuccess(id uint64, _ time.Time, _ int) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.success = append(q.success, id)
	if j, ok := q.jobs[id]; ok {
		j.Status = "success"
	}
	return nil
}
func (q *fakeWebhookQueue) MarkJobRetry(id uint64, next time.Time, status int, errMsg string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.retries = append(q.retries, id)
	if j, ok := q.jobs[id]; ok {
		j.Status = "pending"
		j.NextAttemptAt = &next
		j.LastError = errMsg
		j.LastHTTPStatus = status
	}
	return nil
}
func (q *fakeWebhookQueue) MarkJobFailed(id uint64, _ time.Time, status int, errMsg string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.failed = append(q.failed, id)
	if j, ok := q.jobs[id]; ok {
		j.Status = "failed"
		j.LastError = errMsg
	}
	return nil
}
func (q *fakeWebhookQueue) RequeueJob(id uint64, now time.Time) (bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	j, ok := q.jobs[id]
	if !ok || j.Status != "failed" {
		return false, nil
	}
	j.Status = "pending"
	j.Attempts = 0
	j.NextAttemptAt = &now
	q.requeued = append(q.requeued, id)
	return true, nil
}
func (q *fakeWebhookQueue) FindJobByID(id uint64) (*model.WebhookJob, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	j, ok := q.jobs[id]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	cp := *j
	return &cp, nil
}
func (q *fakeWebhookQueue) ListJobs(_, _ int, filters repository.WebhookJobFilters) ([]model.WebhookJob, int64, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := []model.WebhookJob{}
	for _, j := range q.jobs {
		if filters.Status != "" && j.Status != filters.Status {
			continue
		}
		if filters.WorkspaceID != nil && j.WorkspaceID != *filters.WorkspaceID {
			continue
		}
		out = append(out, *j)
	}
	return out, int64(len(out)), nil
}
func (q *fakeWebhookQueue) Stats(time.Time) (*repository.WebhookJobStats, error) {
	return q.stats, nil
}
func (q *fakeWebhookQueue) DeleteFinishedBefore(time.Time) (int64, error) { return 0, nil }

// webhookRepoWithWorkspaces extends fakeWebhookRepo with workspace-aware subs.
type queueListRepo struct {
	*fakeWebhookRepo
}

func (q *queueListRepo) ListByStatus(status int8) ([]model.WebhookSub, error) {
	out := []model.WebhookSub{}
	for _, s := range q.subs {
		if s.Status == status {
			out = append(out, *s)
		}
	}
	return out, nil
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}

func TestWebhookDispatchPersistsJobsPerWorkspace(t *testing.T) {
	repo := &fakeWebhookRepo{subs: map[uint64]*model.WebhookSub{
		1: {ID: 1, WorkspaceID: 1, Name: "ws1", URL: "https://example.com/1", Events: `["link.created"]`, Status: 1},
		2: {ID: 2, WorkspaceID: 2, Name: "ws2", URL: "https://example.com/2", Events: `["link.created"]`, Status: 1},
		3: {ID: 3, WorkspaceID: 1, Name: "other", URL: "https://example.com/3", Events: `["link.clicked"]`, Status: 1},
	}}
	queue := newFakeWebhookQueue()
	svc := NewWebhookService(repo, nil).WithQueue(queue)

	// workspace 1 event only reaches workspace 1's matching subscriber
	svc.Dispatch(1, "link.created", map[string]interface{}{"uid": "abc123"})
	waitFor(t, func() bool {
		queue.mu.Lock()
		defer queue.mu.Unlock()
		return len(queue.created) == 1
	})
	job := queue.created[0]
	if job.WorkspaceID != 1 || job.WebhookID != 1 || job.Status != "pending" || job.MaxAttempts != webhookJobMaxAttempts {
		t.Fatalf("unexpected job: %+v", job)
	}
	var payload map[string]interface{}
	if err := json.Unmarshal([]byte(job.Payload), &payload); err != nil || payload["event"] != "link.created" {
		t.Fatalf("payload envelope invalid: %s err=%v", job.Payload, err)
	}
	if data, _ := payload["data"].(map[string]interface{}); data["uid"] != "abc123" {
		t.Fatalf("payload data lost: %s", job.Payload)
	}

	// workspace 0 means system-wide: both workspaces' link.created subscribers
	svc.Dispatch(0, "link.created", map[string]interface{}{"uid": "sys"})
	waitFor(t, func() bool {
		queue.mu.Lock()
		defer queue.mu.Unlock()
		return len(queue.created) == 3
	})
}

func TestWebhookProcessJobSuccessAndBackoff(t *testing.T) {
	var status int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	repo := &fakeWebhookRepo{subs: map[uint64]*model.WebhookSub{
		1: {ID: 1, WorkspaceID: 1, Name: "hook", URL: srv.URL, Events: `["link.created"]`, Status: 1},
	}}
	queue := newFakeWebhookQueue()
	svc := NewWebhookService(repo, nil).WithQueue(queue).(*webhookService)
	// Local httptest server is loopback; use its own client to bypass SSRF guard
	// (the SSRF path is covered separately in webhook_test.go).
	svc.client = srv.Client()
	now := time.Now()
	svc.now = func() time.Time { return now }

	// 2xx → success
	status = 200
	svc.processJob(model.WebhookJob{ID: 10, WebhookID: 1, Event: "link.created", Payload: `{"event":"link.created"}`, Attempts: 1, MaxAttempts: 4})
	if len(queue.success) != 1 || len(repo.deliveries) != 1 || repo.deliveries[0].Success != 1 {
		t.Fatalf("success path: success=%v deliveries=%d", queue.success, len(repo.deliveries))
	}

	// 500 on attempt 1 → retry scheduled with 30s backoff
	status = 500
	svc.processJob(model.WebhookJob{ID: 11, WebhookID: 1, Event: "link.created", Payload: `{}`, Attempts: 1, MaxAttempts: 4})
	if len(queue.retries) != 1 || len(queue.failed) != 0 {
		t.Fatalf("retry path: retries=%v failed=%v", queue.retries, queue.failed)
	}
	if q := queue.retries[0]; q != 11 {
		t.Fatalf("retry job id = %d", q)
	}
	if got := webhookRetryDelay(webhookRetryBase, 1); got != 30*time.Second {
		t.Fatalf("backoff attempt1 = %v", got)
	}
	if got := webhookRetryDelay(webhookRetryBase, 3); got != 10*time.Minute {
		t.Fatalf("backoff attempt3 = %v", got)
	}

	// Exhausted attempts → failed
	svc.processJob(model.WebhookJob{ID: 12, WebhookID: 1, Event: "link.created", Payload: `{}`, Attempts: 4, MaxAttempts: 4})
	if len(queue.failed) != 1 || queue.failed[0] != 12 {
		t.Fatalf("exhausted path: failed=%v", queue.failed)
	}

	// Missing subscription → failed job, delivery recorded
	svc.processJob(model.WebhookJob{ID: 13, WebhookID: 999, Event: "link.created", Payload: `{}`, Attempts: 1, MaxAttempts: 4})
	if len(queue.failed) != 2 || queue.failed[1] != 13 {
		t.Fatalf("missing subscription: failed=%v", queue.failed)
	}
}

func TestWebhookRetryJobWorkspaceRules(t *testing.T) {
	repo := &fakeWebhookRepo{subs: map[uint64]*model.WebhookSub{
		1: {ID: 1, WorkspaceID: 1, Name: "ws1", URL: "https://example.com/1", Events: `["link.created"]`, Status: 1},
	}}
	queue := newFakeWebhookQueue()
	_ = queue.CreateJob(&model.WebhookJob{ID: 1, WorkspaceID: 1, WebhookID: 1, Event: "link.created", Payload: "{}", Status: "failed"})
	_ = queue.CreateJob(&model.WebhookJob{ID: 2, WorkspaceID: 2, WebhookID: 2, Event: "link.created", Payload: "{}", Status: "failed"})
	_ = queue.CreateJob(&model.WebhookJob{ID: 3, WorkspaceID: 1, WebhookID: 1, Event: "link.created", Payload: "{}", Status: "pending"})

	svc := NewWebhookService(repo, nil).WithQueue(queue)
	// wrong workspace cannot retry job 2
	if _, err := svc.WithWorkspace(1).RetryJob(2); err != ErrWebhookJobNotFound {
		t.Fatalf("cross-workspace retry: %v", err)
	}
	// non-failed job rejected
	if _, err := svc.WithWorkspace(1).RetryJob(3); err != ErrWebhookJobNotRetryable {
		t.Fatalf("pending retry: %v", err)
	}
	job, err := svc.WithWorkspace(1).RetryJob(1)
	if err != nil || job.Status != "pending" || job.Attempts != 0 {
		t.Fatalf("failed retry: job=%+v err=%v", job, err)
	}
}

func TestWebhookQueueSummary(t *testing.T) {
	repo := &fakeWebhookRepo{}
	queue := newFakeWebhookQueue()
	queue.stats = &repository.WebhookJobStats{Pending: 3, Processing: 1, Success24h: 7, Failed24h: 2}
	_ = queue.CreateJob(&model.WebhookJob{ID: 1, WorkspaceID: 1, WebhookID: 1, Event: "link.created", Payload: "secret-payload", Status: "failed"})
	svc := NewWebhookService(repo, nil).WithQueue(queue)
	sum := svc.QueueSummary()
	if !sum.Available || sum.Pending != 3 || sum.Processing != 1 || sum.Success24h != 7 || sum.Failed24h != 2 {
		t.Fatalf("summary: %+v", sum)
	}
	if len(sum.RecentFailed) != 1 || sum.RecentFailed[0].Payload != "" {
		t.Fatalf("summary must include recent failed without payload: %+v", sum.RecentFailed)
	}
	pending, processing, failed, success, ok := svc.QueueMetrics(time.Now())
	if !ok || pending != 3 || processing != 1 || failed != 2 || success != 7 {
		t.Fatalf("metrics: %d %d %d %d ok=%v", pending, processing, failed, success, ok)
	}
	// Without queue the summary is explicitly unavailable.
	if s := NewWebhookService(repo, nil).QueueSummary(); s.Available {
		t.Fatal("queue without repo must be unavailable")
	}
}
