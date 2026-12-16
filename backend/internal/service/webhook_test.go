package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
)

// fakeWebhookRepo is an in-memory WebhookRepo for delivery/SSRF tests.
type fakeWebhookRepo struct {
	subs       map[uint64]*model.WebhookSub
	deliveries []*model.WebhookDelivery
}

func (f *fakeWebhookRepo) ListByStatus(status int8) ([]model.WebhookSub, error) {
	out := make([]model.WebhookSub, 0, len(f.subs))
	for _, s := range f.subs {
		if s.Status == status {
			out = append(out, *s)
		}
	}
	return out, nil
}

func (f *fakeWebhookRepo) FindByID(id uint64) (*model.WebhookSub, error) {
	s, ok := f.subs[id]
	if !ok {
		return nil, errors.New("not found")
	}
	cp := *s
	return &cp, nil
}

func (f *fakeWebhookRepo) Create(sub *model.WebhookSub) error {
	if f.subs == nil {
		f.subs = map[uint64]*model.WebhookSub{}
	}
	if sub.ID == 0 {
		sub.ID = uint64(len(f.subs) + 1)
	}
	cp := *sub
	f.subs[sub.ID] = &cp
	return nil
}

func (f *fakeWebhookRepo) Delete(id uint64) error {
	delete(f.subs, id)
	return nil
}

func (f *fakeWebhookRepo) CreateDelivery(d *model.WebhookDelivery) error {
	f.deliveries = append(f.deliveries, d)
	return nil
}

func (f *fakeWebhookRepo) FindDeliveryByID(id uint64) (*model.WebhookDelivery, error) {
	for _, d := range f.deliveries {
		if d.ID == id {
			return d, nil
		}
	}
	return nil, errors.New("not found")
}

func (f *fakeWebhookRepo) UpdateSecret(id uint64, secret string) error {
	if s, ok := f.subs[id]; ok {
		s.Secret = secret
		now := time.Now()
		s.SecretRotatedAt = &now
	}
	return nil
}

func (f *fakeWebhookRepo) ListDeliveries(page, perPage int, filters repository.WebhookDeliveryFilters) ([]model.WebhookDelivery, int64, error) {
	return nil, 0, nil
}

// F4: Create() must reject loopback/private/metadata targets up front.
func TestWebhookCreateRejectsPrivateTargets(t *testing.T) {
	repo := &fakeWebhookRepo{}
	svc := NewWebhookService(repo, nil)
	for _, raw := range []string{
		"http://127.0.0.1:8080/health",
		"http://10.0.0.5/hook",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]/hook",
		"http://localhost/hook",
	} {
		if _, err := svc.Create("bad", raw, `["ping"]`, "", nil); err == nil {
			t.Errorf("Create(%q) succeeded, want rejection", raw)
		}
	}
	if len(repo.subs) != 0 {
		t.Fatalf("rejected targets must not be persisted, got %d", len(repo.subs))
	}
}

// F4: even if a private URL is already in the database (legacy row, DNS
// rebinding, or a bypassed write), delivery must be blocked at dial time and
// the internal server must never receive a request.
func TestWebhookPingBlocksStoredPrivateTarget(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	repo := &fakeWebhookRepo{subs: map[uint64]*model.WebhookSub{
		1: {ID: 1, Name: "internal", URL: srv.URL + "/hook", Events: `["ping"]`, Status: 1},
	}}
	svc := NewWebhookService(repo, nil)
	delivery, err := svc.TestPing(1)
	if err != nil {
		t.Fatalf("TestPing returned error: %v", err)
	}
	if delivery.Success != 0 || delivery.ResponseStatus != 0 {
		t.Fatalf("private target must not succeed, got success=%d status=%d body=%q", delivery.Success, delivery.ResponseStatus, delivery.ResponseBody)
	}
	if n := atomic.LoadInt32(&hits); n != 0 {
		t.Fatalf("internal server received %d request(s); SSRF guard did not block the dial", n)
	}
}

// F4: the webhook service must use the redirect-validating client, so a public
// URL that redirects to a private/metadata address is refused before the
// follow-up request is sent.
func TestWebhookClientUsesSafeRedirectPolicy(t *testing.T) {
	svc := NewWebhookService(&fakeWebhookRepo{}, nil).(*webhookService)
	if svc.client.CheckRedirect == nil {
		t.Fatal("webhook client has no redirect policy; redirect-based SSRF is possible")
	}
	for _, raw := range []string{
		"http://127.0.0.1:8080/health",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.5/",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		req := &http.Request{URL: u}
		if err := svc.client.CheckRedirect(req, nil); err == nil {
			t.Errorf("webhook client allowed redirect to %s", raw)
		}
	}
	// Public target on the first hop is allowed.
	u, _ := url.Parse("https://93.184.216.34/")
	if err := svc.client.CheckRedirect(&http.Request{URL: u}, nil); err != nil {
		t.Errorf("webhook client rejected public redirect target: %v", err)
	}
}
