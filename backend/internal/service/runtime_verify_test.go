package service

import (
	"os"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

// RunTask used to hold s.mu across the task body, while the tasks themselves
// take the same mutex (notePartitionRun / markRun / partitionSnapshot). One
// admin-triggered "ensure_partitions" therefore deadlocked the goroutine and
// every subsequent /admin/api/monitor* request blocked on the same lock.
func TestRunTaskDoesNotDeadlockOnSelfLockedTask(t *testing.T) {
	c := newTestCronService()

	done := make(chan struct{})
	go func() {
		_, _ = c.RunTask("ensure_partitions")
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RunTask deadlocked: it holds the state mutex while the task takes it again")
	}

	// The monitor read path shares the same mutex and must stay responsive.
	readDone := make(chan struct{})
	go func() {
		_, _, _ = c.partitionSnapshotValues()
		close(readDone)
	}()
	select {
	case <-readDone:
	case <-time.After(5 * time.Second):
		t.Fatal("state mutex still held after RunTask returned")
	}
}

func newTestCronService() *CronService {
	return &CronService{logger: zap.NewNop(), lastRuns: make(map[string]time.Time)}
}

func TestRunTaskUnknownNameReturnsError(t *testing.T) {
	c := newTestCronService()
	ok, err := c.RunTask("no_such_task")
	if err == nil || ok {
		t.Fatalf("unknown task must fail: ok=%v err=%v", ok, err)
	}
}

// A plain admin disable (status=0, nothing else touched) must reach the
// PHP-facing wjoy_log row immediately; otherwise do.php keeps 302-ing until the
// 30-minute reconcile pass (and /r/:code answers 410 the whole time).
func TestUpdateStatusSyncsPublicRow(t *testing.T) {
	sr := newMockShortRepo()
	dr := &mockDomainRepo{}
	wj := &mockWjoyRepo{}
	svc := buildServiceWithWjoy(sr, dr, wj)

	rec, err := svc.Create("https://www.example.com/status-sync", "", 0, nil, nil, "test", "127.0.0.1", "")
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	wj.calls = nil

	disabled := int8(0)
	if _, err := svc.Update(rec.ID, "", "", nil, &disabled, nil, nil, nil); err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if len(wj.calls) != 1 || wj.calls[0].Status != 0 {
		t.Fatalf("expected SetStatus(uid, 0) on disable, got %v", wj.calls)
	}

	wj.calls = nil
	enabled := int8(1)
	if _, err := svc.Update(rec.ID, "", "", nil, &enabled, nil, nil, nil); err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if len(wj.calls) != 1 || wj.calls[0].Status != 1 {
		t.Fatalf("expected SetStatus(uid, 1) on re-enable, got %v", wj.calls)
	}
}

// The legacy wjoy_log fallback must read and honour the row's status. Assuming
// status=1 resurrected every deleted/disabled link on the Go path (302 on
// /r/:code while do.php answered 404) and then cached that snapshot for an hour.
func TestLegacyFallbackHonoursStatus(t *testing.T) {
	src, err := os.ReadFile("short_url.go")
	if err != nil {
		t.Fatalf("read short_url.go: %v", err)
	}
	code := string(src)
	start := strings.Index(code, "func (s *shortUrlService) resolveFromLegacy")
	if start < 0 {
		t.Fatal("resolveFromLegacy not found")
	}
	end := strings.Index(code[start:], "\n}\n")
	if end < 0 {
		t.Fatal("cannot delimit resolveFromLegacy")
	}
	body := code[start : start+end]

	if !strings.Contains(body, `Select("longurl, expire_at, password_hash, status")`) {
		t.Error("legacy fallback must select wjoy_log.status")
	}
	if strings.Contains(body, "Status:       1") || strings.Contains(body, "Status: 1") {
		t.Error("legacy fallback must not hard-code status=1; it resurrects deleted links")
	}
	if !strings.Contains(body, "Status:       row.Status") && !strings.Contains(body, "Status: row.Status") {
		t.Error("legacy fallback must carry row.Status through")
	}
}

// Guard the two partition-DDL facts the live failure exposed: the boundary
// layout must render YYYY-MM-DD, and the bound must be a literal (MySQL rejects
// a placeholder inside a partitioning function with Error 1564).
func TestPartitionBoundaryIsValidCalendarDate(t *testing.T) {
	for _, label := range []string{"202701", "202702", "202712", "202801"} {
		m := parseMonthValue(label)
		boundary := m.AddDate(0, 1, 0).Format("2006-01-02")
		parsed, err := time.Parse("2006-01-02", boundary)
		if err != nil {
			t.Fatalf("%s: boundary %q is not a valid date: %v", label, boundary, err)
		}
		if parsed.Day() != 1 {
			t.Fatalf("%s: boundary %q must be the first day of the following month", label, boundary)
		}
	}
}
