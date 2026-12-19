package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// fakeMonitorForBackup answers the monitor service with a canned backup card so
// the handler's response shape and path masking are testable without a DB.
type fakeMonitorForBackup struct {
	service.MonitorService
	status *service.MonitorStatus
	err    error
}

func (f *fakeMonitorForBackup) Status() (*service.MonitorStatus, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.status, nil
}

func newBackupMonitorHandler(st *service.MonitorStatus) *MonitorHandler {
	gin.SetMode(gin.TestMode)
	return NewMonitorHandler(&fakeMonitorForBackup{status: st}, nil)
}

func TestBackupStatusEndpointReturnsCard(t *testing.T) {
	h := newBackupMonitorHandler(&service.MonitorStatus{Backup: &service.BackupStatus{
		Configured: true, DirAvailable: true, BackupCount: 3, TotalSizeBytes: 4096,
		MaxAgeHours: 48, Databases: []string{"dwz_admin"}, AlertLevel: "ok",
	}})
	router := gin.New()
	router.GET("/admin/api/monitor/backup", h.BackupStatus)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/api/monitor/backup", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code int                   `json:"code"`
		Data *service.BackupStatus `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("bad payload: %v", err)
	}
	if env.Code != 0 || env.Data == nil || env.Data.BackupCount != 3 || env.Data.AlertLevel != "ok" {
		t.Fatalf("unexpected payload: %s", w.Body.String())
	}
}

// The card must render warnings for a missing backup directory and a failed
// drill, and it must never echo the absolute directory path.
func TestBackupStatusEndpointNeverLeaksPath(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	// One stale backup + a failed drill, so both alert branches are exercised.
	stale := filepath.Join(dir, "dwz_admin-20200101-000000.sql.gz")
	if err := os.WriteFile(stale, make([]byte, 64), 0o644); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	drill := `{"status":"fail","at":"` + old.Format(time.RFC3339) + `","message":"恢复后表数不足"}`
	if err := os.WriteFile(filepath.Join(dir, service.BackupDrillStatusFilename), []byte(drill), 0o644); err != nil {
		t.Fatal(err)
	}

	reader := &service.BackupStatusReader{Dir: dir, Now: func() time.Time { return now }}
	card := reader.Status()
	h := newBackupMonitorHandler(&service.MonitorStatus{Backup: card})
	router := gin.New()
	router.GET("/admin/api/monitor/backup", h.BackupStatus)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/api/monitor/backup", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	body := w.Body.String()
	if strings.Contains(body, dir) {
		t.Errorf("response leaks the absolute backup path: %s", body)
	}
	if !strings.Contains(body, `"alert_level":"critical"`) {
		t.Errorf("expected critical alert level: %s", body)
	}
	if !strings.Contains(body, "失败") {
		t.Errorf("expected the drill failure to be reported: %s", body)
	}
	var env struct {
		Data *service.BackupStatus `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data == nil || env.Data.Drill == nil || env.Data.Drill.Passed {
		t.Fatalf("drill must be reported as not passed: %+v", env.Data)
	}
}

func TestBackupStatusEndpointHandlesMissingCard(t *testing.T) {
	// A deployment without a backup reader has Backup == nil; the endpoint must
	// answer 200 with a null payload instead of erroring the whole monitor page.
	h := newBackupMonitorHandler(&service.MonitorStatus{})
	router := gin.New()
	router.GET("/admin/api/monitor/backup", h.BackupStatus)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/api/monitor/backup", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
}

// The monitor status payload must include the backup card, and the route must
// be gated by monitor.read (not monitor.update, which is for DDL/ops writes).
func TestBackupCardWiring(t *testing.T) {
	root := repoRootForHandler(t)
	routerSrc, err := os.ReadFile(filepath.Join(root, "backend", "internal", "router", "router.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(routerSrc),
		`scoped.GET("/monitor/backup", middleware.RequirePermission("monitor", "read"), h.Monitor.BackupStatus)`) {
		t.Error("router.go 缺少 monitor/backup 的权限绑定")
	}
	svcSrc, err := os.ReadFile(filepath.Join(root, "backend", "internal", "service", "monitor.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(svcSrc), "status.Backup = s.backups.Status()") {
		t.Error("monitor Status() 未填充备份卡片")
	}
	if !strings.Contains(string(svcSrc), `json:"backup,omitempty"`) {
		t.Error("MonitorStatus 缺少 backup 字段")
	}
}
