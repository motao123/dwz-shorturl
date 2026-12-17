package pkg

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func resetUpdateCheckForTest(t *testing.T) {
	t.Helper()
	updateCheckMu.Lock()
	updateCheckCache = nil
	oldEndpoint := updateCheckEndpoint
	updateCheckMu.Unlock()
	t.Cleanup(func() {
		updateCheckMu.Lock()
		updateCheckCache = nil
		updateCheckEndpoint = oldEndpoint
		updateCheckMu.Unlock()
	})
}

func TestCheckLatestReleaseParsesAndCaches(t *testing.T) {
	resetUpdateCheckForTest(t)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if got := r.Header.Get("User-Agent"); got == "" {
			t.Errorf("missing User-Agent")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v9.9.9","html_url":"https://github.com/example/repo/releases/tag/v9.9.9","published_at":"2026-12-17T00:00:00Z"}`))
	}))
	defer srv.Close()
	updateCheckEndpoint = srv.URL

	first := CheckLatestRelease(context.Background())
	if first.Error != "" || first.LatestTag != "v9.9.9" || first.Cached {
		t.Fatalf("unexpected first result: %+v", first)
	}
	if first.ReleaseURL == "" || first.PublishedAt == "" {
		t.Fatalf("release metadata missing: %+v", first)
	}

	second := CheckLatestRelease(context.Background())
	if second.Error != "" || !second.Cached || second.LatestTag != "v9.9.9" {
		t.Fatalf("expected cached result, got %+v", second)
	}
	if calls != 1 {
		t.Fatalf("expected 1 upstream call, got %d", calls)
	}
}

func TestCheckLatestReleaseFailureNotCached(t *testing.T) {
	resetUpdateCheckForTest(t)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer srv.Close()
	updateCheckEndpoint = srv.URL

	first := CheckLatestRelease(context.Background())
	if first.Error == "" || first.LatestTag != "" {
		t.Fatalf("expected error result, got %+v", first)
	}
	_ = CheckLatestRelease(context.Background())
	if calls != 2 {
		t.Fatalf("failures must not be cached; calls=%d", calls)
	}
}

func TestCheckLatestReleaseRejectsBadJSON(t *testing.T) {
	resetUpdateCheckForTest(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not-json`))
	}))
	defer srv.Close()
	updateCheckEndpoint = srv.URL

	res := CheckLatestRelease(context.Background())
	if res.Error == "" {
		t.Fatalf("expected format error, got %+v", res)
	}
}

func TestCachedUpdateExpires(t *testing.T) {
	resetUpdateCheckForTest(t)
	updateCheckCache = &UpdateCheckResult{LatestTag: "v1.0.0", CheckedAt: time.Now().Add(-7 * time.Hour)}
	if got := cachedUpdate(time.Now()); got != nil {
		t.Fatalf("expected cache miss after ttl, got %+v", got)
	}
}
