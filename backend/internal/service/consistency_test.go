package service

import (
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
)

// CSV exports: Excel on Windows reads a BOM-less file as GBK and mojibakes the
// Chinese title column. The stats export had the BOM; the admin link export and
// the member export did not, so the same site produced readable CSVs from one
// button and garbage from the other.
func TestCSVExportsCarryUTF8BOM(t *testing.T) {
	sr := newMockShortRepo()
	dr := &mockDomainRepo{}
	svc := buildService(sr, dr).(*shortUrlService)

	// The mock's List returns nothing, so drive the header only: the BOM must be
	// the very first bytes regardless of row count.
	sr.listFn = func(repository.ShortUrlFilters) []model.ShortUrl {
		return []model.ShortUrl{{UID: "abc123", LongURL: "https://example.com", Title: "标题", Status: 1}}
	}
	out, err := svc.Export(repository.ShortUrlFilters{})
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	if !strings.HasPrefix(string(out), "\xEF\xBB\xBF") {
		t.Fatalf("admin export is missing the UTF-8 BOM: %q", string(out[:min(12, len(out))]))
	}
}

// RenewIfExpired only touched the admin row: the public API / admin console
// reported the renewed link while do.php still read the expired wjoy_log row and
// answered 410. Both stores must be updated together.
func TestRenewIfExpiredSyncsPublicMirror(t *testing.T) {
	sr := newMockShortRepo()
	dr := &mockDomainRepo{}
	wj := &mockWjoyRepo{}
	svc := buildServiceWithWjoy(sr, dr, wj)

	past := time.Now().Add(-time.Hour)
	rec := &model.ShortUrl{
		ID:       5,
		UID:      "abc123",
		LongURL:  "https://example.com/a",
		URLHash:  urlHash("https://example.com/a", "w:0"),
		Status:   2,
		ExpireAt: &past,
	}
	if err := sr.Create(rec); err != nil {
		t.Fatal(err)
	}

	svc.RenewIfExpired(rec, 7)

	if rec.Status != 1 {
		t.Fatalf("status = %d, want 1 after renew", rec.Status)
	}
	if len(wj.calls) == 0 || wj.calls[len(wj.calls)-1].UID != "abc123" || wj.calls[len(wj.calls)-1].Status != 1 {
		t.Fatalf("wjoy_log was not re-enabled on renew: %+v", wj.calls)
	}
}
