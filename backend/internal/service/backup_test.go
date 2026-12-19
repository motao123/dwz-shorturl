package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeBackup(t *testing.T, dir, name string, at time.Time, size int) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func fixedNow(t time.Time) func() time.Time { return func() time.Time { return t } }

func TestBackupStatusHealthy(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	writeBackup(t, dir, "dwz_admin-20261217-030000.sql.gz", now.Add(-6*time.Hour), 1024)
	writeBackup(t, dir, "dwz_public-20261217-030000.sql.gz", now.Add(-6*time.Hour), 2048)
	// A .part intermediate must be ignored (backup.sh writes those before verifying).
	writeBackup(t, dir, "dwz_admin-20261217-040000.sql.gz.part", now.Add(-1*time.Hour), 999)
	drill := map[string]any{"status": "pass", "at": now.Add(-24 * time.Hour).Format(time.RFC3339), "checked": []string{"dwz_admin", "dwz_public"}}
	b, _ := json.Marshal(drill)
	if err := os.WriteFile(filepath.Join(dir, BackupDrillStatusFilename), b, 0o644); err != nil {
		t.Fatal(err)
	}

	r := &BackupStatusReader{Dir: dir, Now: fixedNow(now)}
	st := r.Status()
	if !st.Configured || !st.DirAvailable {
		t.Fatalf("expected configured/available: %+v", st)
	}
	if st.BackupCount != 2 {
		t.Errorf("backup_count = %d, want 2 (.part must be ignored)", st.BackupCount)
	}
	if st.TotalSizeBytes != 3072 {
		t.Errorf("total_size = %d, want 3072", st.TotalSizeBytes)
	}
	if st.LatestSizeBytes != 1024 && st.LatestSizeBytes != 2048 {
		t.Errorf("latest size = %d", st.LatestSizeBytes)
	}
	if st.AgeHours == nil || *st.AgeHours < 5.9 || *st.AgeHours > 6.1 {
		t.Errorf("age_hours = %v, want ~6", st.AgeHours)
	}
	if len(st.Databases) != 2 || st.Databases[0] != "dwz_admin" || st.Databases[1] != "dwz_public" {
		t.Errorf("databases = %v", st.Databases)
	}
	if st.Drill == nil || !st.Drill.Passed || st.Drill.Stale {
		t.Errorf("drill should pass and be fresh: %+v", st.Drill)
	}
	if st.AlertLevel != backupAlertLevelOK || len(st.Alerts) != 0 {
		t.Errorf("expected ok/no alerts, got %s %v", st.AlertLevel, st.Alerts)
	}
	// The full path must never leak into the payload.
	serialized, _ := json.Marshal(st)
	if strings.Contains(string(serialized), dir) {
		t.Errorf("payload leaks the absolute backup path: %s", serialized)
	}
}

func TestBackupStatusMissingDirectory(t *testing.T) {
	r := &BackupStatusReader{Dir: filepath.Join(t.TempDir(), "nope")}
	st := r.Status()
	if st.DirAvailable || st.Configured {
		t.Errorf("missing dir must not report available: %+v", st)
	}
	if st.AlertLevel != backupAlertLevelCritical {
		t.Errorf("alert_level = %s, want critical", st.AlertLevel)
	}
	if len(st.Alerts) == 0 || !strings.Contains(st.Alerts[0], "备份目录") {
		t.Errorf("alerts = %v", st.Alerts)
	}
}

func TestBackupStatusEmptyDirectory(t *testing.T) {
	dir := t.TempDir()
	r := &BackupStatusReader{Dir: dir, Now: fixedNow(time.Now())}
	st := r.Status()
	if st.BackupCount != 0 || st.LatestAt != nil {
		t.Errorf("expected no backups: %+v", st)
	}
	if st.AlertLevel != backupAlertLevelCritical {
		t.Errorf("alert_level = %s, want critical", st.AlertLevel)
	}
	joined := strings.Join(st.Alerts, "|")
	if !strings.Contains(joined, "没有") {
		t.Errorf("missing 'no backups' alert: %v", st.Alerts)
	}
}

func TestBackupStatusStaleBackup(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	writeBackup(t, dir, "dwz_admin-20261210-030000.sql.gz", now.Add(-7*24*time.Hour), 100)
	r := &BackupStatusReader{Dir: dir, MaxAgeHours: 48, Now: fixedNow(now)}
	st := r.Status()
	if st.AgeHours == nil || *st.AgeHours < 167 {
		t.Fatalf("age_hours = %v, want ~168", st.AgeHours)
	}
	if st.AlertLevel != backupAlertLevelCritical {
		t.Errorf("stale backup must be critical, got %s", st.AlertLevel)
	}
	if !strings.Contains(strings.Join(st.Alerts, "|"), "过期") {
		t.Errorf("alerts should mention expiry: %v", st.Alerts)
	}
	// Custom threshold is honoured.
	r2 := &BackupStatusReader{Dir: dir, MaxAgeHours: 200, Now: fixedNow(now)}
	if got := r2.Status().AlertLevel; got == backupAlertLevelCritical {
		t.Errorf("with a 200h threshold the same backup must not be critical, got %s", got)
	}
}

func TestBackupStatusDrillFailureAndStaleness(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	writeBackup(t, dir, "dwz_admin-20261217-030000.sql.gz", now.Add(-2*time.Hour), 100)

	write := func(status string, at time.Time) {
		b, _ := json.Marshal(map[string]any{"status": status, "at": at.Format(time.RFC3339), "message": "恢复后表数不足"})
		if err := os.WriteFile(filepath.Join(dir, BackupDrillStatusFilename), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("fail", now.Add(-2*time.Hour))
	st := (&BackupStatusReader{Dir: dir, Now: fixedNow(now)}).Status()
	if st.Drill == nil || st.Drill.Passed {
		t.Fatalf("failed drill must not pass: %+v", st.Drill)
	}
	if st.AlertLevel != backupAlertLevelCritical {
		t.Errorf("failed drill must be critical, got %s", st.AlertLevel)
	}
	joined := strings.Join(st.Alerts, "|")
	if !strings.Contains(joined, "失败") || !strings.Contains(joined, "恢复后表数不足") {
		t.Errorf("alerts should carry the failure reason: %v", st.Alerts)
	}

	// A passing but old drill is stale -> warning, not critical (the backup itself is fine).
	write("pass", now.Add(-45*24*time.Hour))
	st = (&BackupStatusReader{Dir: dir, DrillMaxAgeDays: 30, Now: fixedNow(now)}).Status()
	if st.Drill == nil || !st.Drill.Stale || st.Drill.Passed {
		t.Fatalf("old drill must be stale and not passed: %+v", st.Drill)
	}
	if st.AlertLevel != backupAlertLevelWarning {
		t.Errorf("stale drill with a fresh backup must be warning, got %s", st.AlertLevel)
	}
	if !strings.Contains(strings.Join(st.Alerts, "|"), "过期") {
		t.Errorf("alerts should mention staleness: %v", st.Alerts)
	}
}

func TestBackupStatusDrillMissingIsWarning(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	writeBackup(t, dir, "dwz_admin-20261217-030000.sql.gz", now.Add(-1*time.Hour), 100)
	st := (&BackupStatusReader{Dir: dir, Now: fixedNow(now)}).Status()
	if st.Drill != nil {
		t.Errorf("no drill file must yield a nil drill: %+v", st.Drill)
	}
	if st.AlertLevel != backupAlertLevelWarning {
		t.Errorf("missing drill must be a warning, got %s", st.AlertLevel)
	}
	if !strings.Contains(strings.Join(st.Alerts, "|"), "恢复演练") {
		t.Errorf("alerts = %v", st.Alerts)
	}
}

// The drill file may also be an older key=value one-liner; the card must still
// render instead of reporting "no drill".
func TestBackupStatusDrillKeyValueFallback(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	writeBackup(t, dir, "dwz_admin-20261217-030000.sql.gz", now.Add(-1*time.Hour), 100)
	body := "status=pass\nat=2026-12-17 10:00:00\nmessage=ok\n"
	if err := os.WriteFile(filepath.Join(dir, BackupDrillStatusFilename), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	st := (&BackupStatusReader{Dir: dir, Now: fixedNow(now)}).Status()
	if st.Drill == nil || st.Drill.Status != "pass" {
		t.Fatalf("key=value drill file not parsed: %+v", st.Drill)
	}
	if st.Drill.At.IsZero() {
		t.Error("drill timestamp not parsed")
	}
}

func TestBackupDBNameParsing(t *testing.T) {
	cases := map[string]string{
		"dwz_admin-20261217-030000.sql.gz":  "dwz_admin",
		"1_xk7_cn-20261217-030000.sql.gz":   "1_xk7_cn",
		"dwz-public-20261217-030000.sql.gz": "dwz-public",
		"odd-name.sql.gz":                   "",
		"nodash.sql.gz":                     "",
		"db-2026-1217-030000.sql.gz":        "",
	}
	for in, want := range cases {
		if got := backupDBName(in); got != want {
			t.Errorf("backupDBName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBackupStatusReaderDefaults(t *testing.T) {
	r := &BackupStatusReader{}
	if r.dir() != BackupDefaultDir {
		t.Errorf("default dir = %q", r.dir())
	}
	if r.maxAgeHours() != BackupDefaultMaxAgeHours {
		t.Errorf("default maxAgeHours = %d", r.maxAgeHours())
	}
	if r.drillMaxAgeDays() != BackupDefaultDrillMaxAge {
		t.Errorf("default drillMaxAgeDays = %d", r.drillMaxAgeDays())
	}
	if got := r.drillFile("/x"); got != filepath.Join("/x", BackupDrillStatusFilename) {
		t.Errorf("default drill file = %q", got)
	}
	r2 := &BackupStatusReader{DrillFile: "/custom/drill.json"}
	if r2.drillFile("/x") != "/custom/drill.json" {
		t.Error("explicit drill_status_file must win")
	}
}

func TestBackupStatusReaderRecognizesEncryptedBackups(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	enc := filepath.Join(dir, "dwz-20261219-031500.sql.gz.enc")
	if err := os.WriteFile(enc, []byte("cipher"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(enc, now, now); err != nil {
		t.Fatal(err)
	}
	// Sidecars and partial files must never be counted as backups.
	_ = os.WriteFile(enc+".sha256", []byte("hash  dwz-20261219-031500.sql.gz.enc\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "dwz-20261219-031600.sql.gz.enc.part"), []byte("part"), 0o644)
	r := NewBackupStatusReader(dir, filepath.Join(dir, "restore_drill.json"), 48, 30)
	r.Now = func() time.Time { return now.Add(time.Hour) }
	st := r.Status()
	if st.BackupCount != 1 || st.LatestName != "dwz-20261219-031500.sql.gz.enc" || len(st.Databases) != 1 || st.Databases[0] != "dwz" {
		t.Fatalf("encrypted backup not recognized: %+v", st)
	}
	if st.AgeHours == nil || *st.AgeHours < 0.9 || *st.AgeHours > 1.1 {
		t.Fatalf("age = %v, want ~1h", st.AgeHours)
	}
}
