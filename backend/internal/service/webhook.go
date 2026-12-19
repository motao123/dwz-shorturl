package service

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

var (
	ErrWebhookNotFound         = errors.New("webhook not found")
	ErrWebhookDeliveryNotFound = errors.New("webhook delivery not found")
	ErrWebhookJobNotFound      = errors.New("webhook job not found")
	ErrWebhookJobNotRetryable  = errors.New("仅失败的投递任务可以重试")
)

// WebhookQueueSummary is the monitor page payload for the durable queue.
type WebhookQueueSummary struct {
	Available     bool               `json:"available"`
	Pending       int64              `json:"pending"`
	Processing    int64              `json:"processing"`
	Success24h    int64              `json:"success_24h"`
	Failed24h     int64              `json:"failed_24h"`
	LastSuccessAt *time.Time         `json:"last_success_at,omitempty"`
	RecentFailed  []model.WebhookJob `json:"recent_failed"`
}

type WebhookService interface {
	List() ([]model.WebhookSub, error)
	Create(name, url, events string, secret string, createdBy *uint64) (*model.WebhookSub, error)
	Delete(id uint64) error
	// Dispatch queues event for every active subscriber in workspaceID (0 means
	// all workspaces, used by system-level operational alerts).
	Dispatch(workspaceID uint64, event string, payload map[string]interface{})
	TestPing(webhookID uint64) (*model.WebhookDelivery, error)
	RetryDelivery(deliveryID uint64) (*model.WebhookDelivery, error)
	// RotateSecret generates a new HMAC signing secret and returns the updated
	// subscription (the caller surfaces sub.Secret once).
	RotateSecret(webhookID uint64) (*model.WebhookSub, error)
	ListDeliveries(page, perPage int, filters repository.WebhookDeliveryFilters) ([]model.WebhookDelivery, int64, error)
	// WithWorkspace returns a tenant-scoped view of the service.
	WithWorkspace(workspaceID uint64) WebhookService
	// WithQueue attaches the durable delivery queue; Start/Stop manage workers.
	WithQueue(q repository.WebhookQueueRepo) WebhookService
	Start()
	Stop()
	ListJobs(page, perPage int, filters repository.WebhookJobFilters) ([]model.WebhookJob, int64, error)
	RetryJob(jobID uint64) (*model.WebhookJob, error)
	QueueSummary() *WebhookQueueSummary
	QueueMetrics(now time.Time) (pending, processing, failed24h, success24h int64, ok bool)
}

// maxConcurrentDeliveries caps the number of in-flight webhook operations
// (both legacy direct deliveries and queue enqueue jobs).
const maxConcurrentDeliveries = 16

const (
	webhookWorkerCount    = 4
	webhookPollInterval   = 3 * time.Second
	webhookClaimBatch     = 5
	webhookLeaseDuration  = 45 * time.Second
	webhookJobMaxAttempts = 4
	webhookRetryBase      = 30 * time.Second
)

type webhookWorkerState struct {
	startOnce sync.Once
	stopOnce  sync.Once
	wg        sync.WaitGroup
	stopCh    chan struct{}
	wake      chan struct{}
	done      chan struct{}
	dropped   int64
}

type webhookService struct {
	repo        repository.WebhookRepo
	queue       repository.WebhookQueueRepo
	client      *http.Client
	sem         chan struct{}
	logger      *zap.Logger
	workspaceID uint64
	now         func() time.Time
	state       *webhookWorkerState
}

func NewWebhookService(repo repository.WebhookRepo, logger *zap.Logger) WebhookService {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &webhookService{
		repo: repo,
		// F4: outbound webhook delivery is server-side fetching of an
		// admin-supplied URL. Use the SSRF-safe client: it refuses to dial
		// private/loopback/link-local addresses at connect time (DNS rebinding
		// included) and re-validates every redirect hop, so a public URL that
		// 302s to http://169.254.169.254 or an internal service cannot be used
		// to reach the private network. Create() still validates the URL up
		// front for a clear error message.
		client: pkg.NewSafeHTTPClient(10 * time.Second),
		sem:    make(chan struct{}, maxConcurrentDeliveries),
		logger: logger,
		now:    time.Now,
		state: &webhookWorkerState{
			stopCh: make(chan struct{}),
			wake:   make(chan struct{}, 1),
			done:   make(chan struct{}),
		},
	}
}

func (s *webhookService) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *webhookService) WithWorkspace(workspaceID uint64) WebhookService {
	cp := *s
	cp.workspaceID = workspaceID
	return &cp
}

func (s *webhookService) effectiveWorkspace() uint64 {
	if s.workspaceID > 0 {
		return s.workspaceID
	}
	return DefaultWorkspaceID
}

func (s *webhookService) inWorkspace(sub *model.WebhookSub) bool {
	if sub == nil {
		return false
	}
	return s.workspaceID == 0 || sub.WorkspaceID == s.workspaceID
}

func (s *webhookService) WithQueue(q repository.WebhookQueueRepo) WebhookService {
	s.queue = q
	return s
}

func (s *webhookService) notifyWorker() {
	select {
	case s.state.wake <- struct{}{}:
	default:
	}
}

func (s *webhookService) Start() {
	if s.queue == nil || s.repo == nil {
		return
	}
	s.state.startOnce.Do(func() {
		for i := 0; i < webhookWorkerCount; i++ {
			s.state.wg.Add(1)
			go s.workerLoop()
		}
		s.logger.Info("webhook delivery workers started", zap.Int("workers", webhookWorkerCount))
	})
}

func (s *webhookService) Stop() {
	if s.queue == nil {
		return
	}
	s.state.stopOnce.Do(func() {
		close(s.state.stopCh)
	})
	done := make(chan struct{})
	go func() {
		s.state.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

func (s *webhookService) workerLoop() {
	defer s.state.wg.Done()
	ticker := time.NewTicker(webhookPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.state.stopCh:
			return
		case <-s.state.wake:
		case <-ticker.C:
		}
		s.drainDueJobs()
	}
}

func (s *webhookService) drainDueJobs() {
	if s.queue == nil {
		return
	}
	for {
		select {
		case <-s.state.stopCh:
			return
		default:
		}
		jobs, err := s.queue.ClaimDueJobs(s.clock(), webhookClaimBatch, webhookLeaseDuration)
		if err != nil {
			s.logger.Error("claim webhook jobs failed", zap.Error(err))
			return
		}
		if len(jobs) == 0 {
			return
		}
		for _, job := range jobs {
			s.processJob(job)
		}
	}
}

// webhookRetryDelay is the backoff sequence for queued jobs: 30s, 2m, 10m
// with the default 30s base (attempt is the just-failed attempt number).
func webhookRetryDelay(base time.Duration, attempt int) time.Duration {
	if base <= 0 {
		base = webhookRetryBase
	}
	switch {
	case attempt <= 1:
		return base
	case attempt == 2:
		return 4 * base
	default:
		return 20 * base
	}
}

func (s *webhookService) processJob(job model.WebhookJob) {
	if s.queue == nil {
		return
	}
	sub, err := s.repo.FindByID(job.WebhookID)
	if err != nil || sub == nil || sub.Status != 1 {
		_ = s.repo.CreateDelivery(&model.WebhookDelivery{
			WebhookID:    job.WebhookID,
			Event:        job.Event,
			Payload:      job.Payload,
			Attempt:      job.Attempts,
			Success:      0,
			ResponseBody: "webhook subscription missing or disabled",
		})
		_ = s.queue.MarkJobFailed(job.ID, s.clock(), 0, "webhook subscription missing or disabled")
		return
	}
	delivery := s.deliverOnce(*sub, job.Event, job.Payload, job.Attempts)
	_ = s.repo.CreateDelivery(delivery)
	if delivery.Success == 1 {
		if err := s.queue.MarkJobSuccess(job.ID, s.clock(), delivery.ResponseStatus); err != nil {
			s.logger.Warn("mark webhook job success failed", zap.Uint64("job_id", job.ID), zap.Error(err))
		}
		return
	}
	errMsg := "delivery failed"
	if delivery.ResponseStatus > 0 {
		errMsg = fmt.Sprintf("HTTP %d", delivery.ResponseStatus)
	} else if delivery.ResponseBody != "" {
		errMsg = delivery.ResponseBody
	}
	if job.MaxAttempts <= 0 {
		job.MaxAttempts = webhookJobMaxAttempts
	}
	if job.Attempts >= job.MaxAttempts {
		_ = s.queue.MarkJobFailed(job.ID, s.clock(), delivery.ResponseStatus, errMsg)
		return
	}
	next := s.clock().Add(webhookRetryDelay(webhookRetryBase, job.Attempts))
	_ = s.queue.MarkJobRetry(job.ID, next, delivery.ResponseStatus, errMsg)
}

func (s *webhookService) List() ([]model.WebhookSub, error) {
	subs, err := s.repo.ListByStatus(1)
	if err != nil || s.workspaceID == 0 {
		return subs, err
	}
	out := make([]model.WebhookSub, 0, len(subs))
	for _, sub := range subs {
		if sub.WorkspaceID == s.workspaceID {
			out = append(out, sub)
		}
	}
	return out, nil
}

func (s *webhookService) Create(name, url, events string, secret string, createdBy *uint64) (*model.WebhookSub, error) {
	// P1-5: reject webhook targets on private/internal hosts. A malicious admin
	// account could otherwise register 127.0.0.1:3306 or cloud metadata URLs.
	if err := validateURL(url); err != nil {
		return nil, errors.New("webhook url not allowed")
	}
	sub := &model.WebhookSub{
		WorkspaceID: s.effectiveWorkspace(),
		Name:        name,
		URL:         url,
		Events:      events,
		Secret:      secret,
		Status:      1,
		CreatedBy:   createdBy,
	}
	if err := s.repo.Create(sub); err != nil {
		return nil, err
	}
	return sub, nil
}

func (s *webhookService) Delete(id uint64) error {
	sub, err := s.repo.FindByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrWebhookNotFound
		}
		return err
	}
	if !s.inWorkspace(sub) {
		return ErrWebhookNotFound
	}
	return s.repo.Delete(id)
}

// ListDeliveries applies the tenant filter before querying delivery history.
func (s *webhookService) ListDeliveries(page, perPage int, filters repository.WebhookDeliveryFilters) ([]model.WebhookDelivery, int64, error) {
	if s.workspaceID > 0 {
		ws := s.workspaceID
		filters.WorkspaceID = &ws
	}
	return s.repo.ListDeliveries(page, perPage, filters)
}

// buildEnvelope renders the exact JSON body delivered to a subscriber.
func buildEnvelope(subID uint64, event string, payload map[string]interface{}, now time.Time) (string, error) {
	body := struct {
		ID        string                 `json:"id"`
		Event     string                 `json:"event"`
		Timestamp int64                  `json:"timestamp"`
		Data      map[string]interface{} `json:"data"`
	}{
		ID:        fmt.Sprintf("wh_%d_%d", subID, now.UnixNano()),
		Event:     event,
		Timestamp: now.Unix(),
		Data:      payload,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// Dispatch asynchronously delivers an event to all active webhooks subscribed
// to that event (optionally restricted to workspaceID; 0 = every workspace).
// With a durable queue wired, each event becomes a webhook_jobs row before any
// HTTP attempt so a restart or concurrent instance never loses it.
func (s *webhookService) Dispatch(workspaceID uint64, event string, payload map[string]interface{}) {
	subs, err := s.repo.ListByStatus(1)
	if err != nil {
		return
	}
	for _, sub := range subs {
		if workspaceID != 0 && sub.WorkspaceID != workspaceID {
			continue
		}
		if !subscribed(sub.Events, event) {
			continue
		}
		if s.queue == nil {
			select {
			case s.sem <- struct{}{}:
				go func(sub model.WebhookSub) {
					defer func() { <-s.sem }()
					safeDeliver(s.deliver, sub, event, payload)
				}(sub)
			default:
				atomic.AddInt64(&s.state.dropped, 1)
				s.logger.Warn("webhook dispatch dropped: concurrency limit reached",
					zap.String("event", event), zap.Uint64("webhook_id", sub.ID))
			}
			continue
		}
		select {
		case s.sem <- struct{}{}:
			go func(sub model.WebhookSub) {
				defer func() { <-s.sem }()
				raw, err := buildEnvelope(sub.ID, event, payload, s.clock())
				if err != nil {
					return
				}
				wsID := sub.WorkspaceID
				if wsID == 0 {
					wsID = DefaultWorkspaceID
				}
				now := s.clock()
				job := &model.WebhookJob{
					WorkspaceID:   wsID,
					WebhookID:     sub.ID,
					Event:         event,
					Payload:       raw,
					Status:        "pending",
					MaxAttempts:   webhookJobMaxAttempts,
					NextAttemptAt: &now,
				}
				if err := s.queue.CreateJob(job); err != nil {
					atomic.AddInt64(&s.state.dropped, 1)
					s.logger.Error("persist webhook job failed",
						zap.String("event", event), zap.Uint64("webhook_id", sub.ID), zap.Error(err))
					return
				}
				s.notifyWorker()
			}(sub)
		default:
			atomic.AddInt64(&s.state.dropped, 1)
			s.logger.Warn("webhook dispatch dropped: concurrency limit reached",
				zap.String("event", event), zap.Uint64("webhook_id", sub.ID))
		}
	}
}

// safeDeliver runs a legacy (no queue) webhook delivery in its own goroutine
// with panic recovery, so a misbehaving endpoint cannot crash the whole process.
func safeDeliver(fn func(model.WebhookSub, string, map[string]interface{}), sub model.WebhookSub, event string, payload map[string]interface{}) {
	defer func() {
		_ = recover()
	}()
	fn(sub, event, payload)
}

// deliver is the pre-queue direct path kept for deployments/tests without a
// durable queue attached: 3 in-memory attempts recorded after each try.
func (s *webhookService) deliver(sub model.WebhookSub, event string, payload map[string]interface{}) {
	raw, err := buildEnvelope(sub.ID, event, payload, s.clock())
	if err != nil {
		return
	}
	maxAttempts := 3
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		delivery := s.deliverOnce(sub, event, raw, attempt)
		_ = s.repo.CreateDelivery(delivery)
		if delivery.Success == 1 {
			return
		}
		if attempt < maxAttempts {
			time.Sleep(time.Duration(attempt) * time.Second)
		}
	}
}

// deliverOnce performs a single HTTP delivery attempt for a webhook subscriber,
// returning the populated delivery record (not yet persisted).
func (s *webhookService) deliverOnce(sub model.WebhookSub, event, body string, attempt int) *model.WebhookDelivery {
	delivery := &model.WebhookDelivery{
		WebhookID: sub.ID,
		Event:     event,
		Payload:   body,
		Attempt:   attempt,
	}
	req, err := http.NewRequest(http.MethodPost, sub.URL, bytes.NewReader([]byte(body)))
	if err != nil {
		delivery.ResponseBody = "request failed: " + err.Error()
		return delivery
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "dwz-shorturl-webhook/1.0")
	if sub.Secret != "" {
		mac := hmac.New(sha256.New, []byte(sub.Secret))
		mac.Write([]byte(body))
		req.Header.Set("X-Webhook-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := s.client.Do(req)
	if err != nil {
		delivery.ResponseBody = "request failed: " + err.Error()
		return delivery
	}
	defer resp.Body.Close()
	delivery.ResponseStatus = resp.StatusCode
	// Read at most 512 bytes but keep reading until the limit or EOF: a single
	// Body.Read may return a short chunk, which previously truncated the stored
	// response body.
	limited, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	delivery.ResponseBody = string(limited)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		delivery.Success = 1
	}
	return delivery
}

// TestPing sends a deterministic ping event to a webhook and returns the
// resulting delivery record, so admins can verify the endpoint and signature.
func (s *webhookService) TestPing(webhookID uint64) (*model.WebhookDelivery, error) {
	sub, err := s.repo.FindByID(webhookID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWebhookNotFound
		}
		return nil, err
	}
	if !s.inWorkspace(sub) {
		return nil, ErrWebhookNotFound
	}
	now := s.clock()
	raw, err := json.Marshal(struct {
		ID        string                 `json:"id"`
		Event     string                 `json:"event"`
		Timestamp int64                  `json:"timestamp"`
		Data      map[string]interface{} `json:"data"`
	}{
		ID:        fmt.Sprintf("ping_%d", now.UnixNano()),
		Event:     "ping",
		Timestamp: now.Unix(),
		Data:      map[string]interface{}{"message": "Webhook 配置测试", "webhook_id": sub.ID},
	})
	if err != nil {
		return nil, err
	}
	delivery := s.deliverOnce(*sub, "ping", string(raw), 1)
	if err := s.repo.CreateDelivery(delivery); err != nil {
		return nil, err
	}
	return delivery, nil
}

// RetryDelivery re-sends the exact payload of a previously recorded delivery to
// its webhook and returns the new delivery record.
func (s *webhookService) RetryDelivery(deliveryID uint64) (*model.WebhookDelivery, error) {
	old, err := s.repo.FindDeliveryByID(deliveryID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWebhookDeliveryNotFound
		}
		return nil, err
	}
	sub, err := s.repo.FindByID(old.WebhookID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWebhookNotFound
		}
		return nil, err
	}
	if !s.inWorkspace(sub) {
		return nil, ErrWebhookDeliveryNotFound
	}
	delivery := s.deliverOnce(*sub, old.Event, old.Payload, 1)
	if err := s.repo.CreateDelivery(delivery); err != nil {
		return nil, err
	}
	return delivery, nil
}

// subscribed reports whether the events JSON contains the given event.
func subscribed(eventsJSON, event string) bool {
	var events []string
	if err := json.Unmarshal([]byte(eventsJSON), &events); err != nil {
		return false
	}
	for _, e := range events {
		if e == event {
			return true
		}
	}
	return false
}

// RotateSecret replaces the signing secret with 32 random bytes (hex, 64 chars).
func (s *webhookService) RotateSecret(webhookID uint64) (*model.WebhookSub, error) {
	sub, err := s.repo.FindByID(webhookID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWebhookNotFound
		}
		return nil, err
	}
	if !s.inWorkspace(sub) {
		return nil, ErrWebhookNotFound
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	secret := hex.EncodeToString(buf)
	if err := s.repo.UpdateSecret(webhookID, secret); err != nil {
		return nil, err
	}
	now := time.Now()
	sub.Secret = secret
	sub.SecretRotatedAt = &now
	return sub, nil
}

func (s *webhookService) ListJobs(page, perPage int, filters repository.WebhookJobFilters) ([]model.WebhookJob, int64, error) {
	if s.queue == nil {
		return []model.WebhookJob{}, 0, nil
	}
	if s.workspaceID > 0 {
		ws := s.workspaceID
		filters.WorkspaceID = &ws
	}
	return s.queue.ListJobs(page, perPage, filters)
}

func (s *webhookService) RetryJob(jobID uint64) (*model.WebhookJob, error) {
	if s.queue == nil {
		return nil, ErrWebhookJobNotFound
	}
	job, err := s.queue.FindJobByID(jobID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWebhookJobNotFound
		}
		return nil, err
	}
	if s.workspaceID > 0 && job.WorkspaceID != s.workspaceID {
		return nil, ErrWebhookJobNotFound
	}
	if job.Status != "failed" {
		return nil, ErrWebhookJobNotRetryable
	}
	ok, err := s.queue.RequeueJob(job.ID, s.clock())
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrWebhookJobNotFound
	}
	now := s.clock()
	job.Status = "pending"
	job.Attempts = 0
	job.NextAttemptAt = &now
	job.LockedUntil = nil
	job.FinishedAt = nil
	job.LastError = ""
	job.LastHTTPStatus = 0
	s.notifyWorker()
	return job, nil
}

func (s *webhookService) QueueSummary() *WebhookQueueSummary {
	out := &WebhookQueueSummary{Available: false, RecentFailed: []model.WebhookJob{}}
	if s.queue == nil {
		return out
	}
	st, err := s.queue.Stats(s.clock())
	if err != nil {
		return out
	}
	out.Available = true
	out.Pending = st.Pending
	out.Processing = st.Processing
	out.Success24h = st.Success24h
	out.Failed24h = st.Failed24h
	out.LastSuccessAt = st.LastSuccessAt
	rows, _, err := s.queue.ListJobs(1, 5, repository.WebhookJobFilters{Status: "failed"})
	if err == nil {
		for i := range rows {
			rows[i].Payload = "" // summary never returns full payloads
		}
		out.RecentFailed = rows
	}
	return out
}

func (s *webhookService) QueueMetrics(now time.Time) (pending, processing, failed24h, success24h int64, ok bool) {
	if s.queue == nil {
		return 0, 0, 0, 0, false
	}
	st, err := s.queue.Stats(now)
	if err != nil || st == nil {
		return 0, 0, 0, 0, false
	}
	return st.Pending, st.Processing, st.Failed24h, st.Success24h, true
}
