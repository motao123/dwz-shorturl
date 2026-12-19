package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Backup conventions shared with deploy/backup.sh and deploy/restore.sh:
//
//	backup.sh            writes <dir>/<dbname>-<YYYYMMDD-HHMMSS>.sql.gz
//	restore.sh --check   writes <dir>/restore_drill.json (see deploy/restore.sh)
//
// The monitor card reads those two locations. The absolute path is NEVER
// returned to the client: an admin session is not a shell session, and a path
// leak discloses the host's layout to anyone holding a read permission.
const (
	BackupDefaultDir          = "/www/server/dwz-admin/backups"
	BackupFileSuffix          = ".sql.gz"
	BackupEncryptedSuffix     = ".sql.gz.enc"
	BackupDrillStatusFilename = "restore_drill.json"
	BackupDefaultMaxAgeHours  = 48
	BackupDefaultDrillMaxAge  = 30
	backupMaxFilesToScan      = 500
	backupAlertLevelOK        = "ok"
	backupAlertLevelWarning   = "warning"
	backupAlertLevelCritical  = "critical"
)

// BackupStatus is the monitor card's payload. Everything in it is derived from
// the backup directory / drill status file and is safe to show an operator
// without exposing the host's filesystem layout.
type BackupStatus struct {
	// Configured is false when no backup directory was found at all.
	Configured bool `json:"configured"`
	// DirAvailable reports whether the backup directory exists and is readable.
	DirAvailable bool `json:"dir_available"`
	// BackupCount is how many <db>-<stamp>.sql.gz files are present.
	BackupCount int `json:"backup_count"`
	// TotalSizeBytes is the summed size of those files.
	TotalSizeBytes int64 `json:"total_size_bytes"`
	// LatestAt / LatestSizeBytes / LatestName describe the newest backup. The
	// name is the bare file name (never a full path).
	LatestAt        *time.Time `json:"latest_at"`
	LatestSizeBytes int64      `json:"latest_size_bytes"`
	LatestName      string     `json:"latest_name,omitempty"`
	// AgeHours is how old the newest backup is (nil when there is none).
	AgeHours *float64 `json:"age_hours,omitempty"`
	// Databases lists the distinct database name prefixes seen among backups,
	// so an operator can tell "only one of the two DBs is being backed up".
	Databases []string `json:"databases"`
	// MaxAgeHours is the freshness threshold in force.
	MaxAgeHours int `json:"max_age_hours"`

	// Restore drill result (deploy/restore.sh --check).
	Drill *BackupDrillStatus `json:"drill,omitempty"`

	// AlertLevel is ok / warning / critical; Alerts lists every reason so the
	// UI can explain exactly what is wrong instead of showing a bare red badge.
	AlertLevel string   `json:"alert_level"`
	Alerts     []string `json:"alerts,omitempty"`
}

// BackupDrillStatus mirrors the JSON written by deploy/restore.sh --check.
type BackupDrillStatus struct {
	// Status is "pass" or "fail".
	Status string `json:"status"`
	// At is when the drill finished.
	At time.Time `json:"at"`
	// DurationSeconds is how long the drill took (optional).
	DurationSeconds int `json:"duration_seconds,omitempty"`
	// Checked lists the databases the drill restored.
	Checked []string `json:"checked,omitempty"`
	// Message is the operator-facing summary / failure reason.
	Message string `json:"message,omitempty"`
	// TablesRestored is the restored table count when reported.
	TablesRestored int `json:"tables_restored,omitempty"`
	// AgeDays is how long ago the drill ran.
	AgeDays float64 `json:"age_days"`
	// Stale is true when the drill is older than the configured window.
	Stale bool `json:"stale"`
	// Passed is a convenience flag for the UI (status == "pass" && !stale).
	Passed bool `json:"passed"`
}

// backupFile is one parsed <db>-<stamp>.sql.gz entry.
type backupFile struct {
	name    string
	db      string
	modTime time.Time
	size    int64
}

// BackupStatusReader reads the backup directory and the drill status file.
// It is a struct (not free functions) so tests can point it at a temp dir.
type BackupStatusReader struct {
	// Dir is the configured backup directory ("" = deployment default).
	Dir string
	// DrillFile overrides the drill status file location ("" = <Dir>/restore_drill.json).
	DrillFile string
	// MaxAgeHours is the freshness threshold (<=0 = default 48h).
	MaxAgeHours int
	// DrillMaxAgeDays is the drill freshness window (<=0 = default 30 days).
	DrillMaxAgeDays int
	// Now is injectable for deterministic tests.
	Now func() time.Time
}

// NewBackupStatusReader builds a reader from the config values.
func NewBackupStatusReader(dir, drillFile string, maxAgeHours, drillMaxAgeDays int) *BackupStatusReader {
	return &BackupStatusReader{
		Dir:             dir,
		DrillFile:       drillFile,
		MaxAgeHours:     maxAgeHours,
		DrillMaxAgeDays: drillMaxAgeDays,
		Now:             time.Now,
	}
}

func (r *BackupStatusReader) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *BackupStatusReader) dir() string {
	if strings.TrimSpace(r.Dir) != "" {
		return r.Dir
	}
	return BackupDefaultDir
}

func (r *BackupStatusReader) drillFile(dir string) string {
	if strings.TrimSpace(r.DrillFile) != "" {
		return r.DrillFile
	}
	return filepath.Join(dir, BackupDrillStatusFilename)
}

func (r *BackupStatusReader) maxAgeHours() int {
	if r.MaxAgeHours > 0 {
		return r.MaxAgeHours
	}
	return BackupDefaultMaxAgeHours
}

func (r *BackupStatusReader) drillMaxAgeDays() int {
	if r.DrillMaxAgeDays > 0 {
		return r.DrillMaxAgeDays
	}
	return BackupDefaultDrillMaxAge
}

// Status reads everything and derives the alert level. It never returns an
// error: a missing directory is itself a finding the card must render.
//
// Severity rules:
//
//	critical — no readable backup directory, no backups at all, newest backup
//	           older than MaxAgeHours, or the latest restore drill failed;
//	warning  — no drill on record yet, or the drill result is stale;
//	ok       — fresh backup + fresh passing drill.
func (r *BackupStatusReader) Status() *BackupStatus {
	now := r.now()
	dir := r.dir()
	st := &BackupStatus{
		MaxAgeHours: r.maxAgeHours(),
		Databases:   []string{},
	}

	alerts := []string{}
	level := backupAlertLevelOK
	raise := func(lvl, msg string) {
		alerts = append(alerts, msg)
		if lvl == backupAlertLevelCritical {
			level = backupAlertLevelCritical
		} else if level == backupAlertLevelOK {
			level = lvl
		}
	}

	files, dirErr := r.scanDir(dir)
	switch {
	case dirErr != nil:
		st.DirAvailable = false
		raise(backupAlertLevelCritical, "备份目录不存在或不可读：请运行 deploy/backup.sh 并配置定时任务")
	default:
		st.DirAvailable = true
		st.Configured = true
		st.BackupCount = len(files)
		seen := map[string]bool{}
		for _, f := range files {
			st.TotalSizeBytes += f.size
			if f.db != "" {
				seen[f.db] = true
			}
		}
		if len(seen) > 0 {
			dbs := make([]string, 0, len(seen))
			for d := range seen {
				dbs = append(dbs, d)
			}
			sort.Strings(dbs)
			st.Databases = dbs
		}
		if len(files) == 0 {
			raise(backupAlertLevelCritical, "备份目录中没有备份文件（.sql.gz / .sql.gz.enc）：请检查 deploy/backup.sh 与定时任务")
		} else {
			latest := files[0] // scanDir sorts newest first
			at := latest.modTime
			st.LatestAt = &at
			st.LatestSizeBytes = latest.size
			st.LatestName = latest.name
			age := now.Sub(at).Hours()
			if age < 0 {
				age = 0
			}
			st.AgeHours = &age
			if age > float64(st.MaxAgeHours) {
				raise(backupAlertLevelCritical,
					"最近备份已过期：超过 "+strconv.Itoa(r.maxAgeHours())+" 小时未更新，请检查定时备份任务")
			}
		}
	}

	drill, drillErr := r.readDrill(r.drillFile(dir), now)
	switch {
	case drillErr != nil:
		raise(backupAlertLevelWarning, "尚未找到恢复演练记录：请运行 deploy/restore.sh --check")
	default:
		st.Drill = drill
		if !strings.EqualFold(drill.Status, "pass") {
			raise(backupAlertLevelCritical, "最近一次恢复演练失败："+msgOr(drill.Message, "详见 deploy/restore.sh 输出"))
		} else if drill.Stale {
			raise(backupAlertLevelWarning,
				"恢复演练结果已过期：超过 "+strconv.Itoa(r.drillMaxAgeDays())+" 天未重新演练")
		}
	}

	st.Alerts = alerts
	st.AlertLevel = level
	return st
}

// scanDir lists <db>-<stamp>.sql.gz files newest first. Ignored: .part
// intermediates (backup.sh writes those before verifying) and anything that is
// not a regular file.
func (r *BackupStatusReader) scanDir(dir string) ([]backupFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]backupFile, 0, 16)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, BackupFileSuffix) && !strings.HasSuffix(name, BackupEncryptedSuffix) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, backupFile{
			name:    name,
			db:      backupDBName(name),
			modTime: info.ModTime(),
			size:    info.Size(),
		})
		if len(out) >= backupMaxFilesToScan {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].modTime.Equal(out[j].modTime) {
			return out[i].name > out[j].name
		}
		return out[i].modTime.After(out[j].modTime)
	})
	return out, nil
}

// backupDBName extracts the database prefix from
// "<db>-<YYYYMMDD>-<HHMMSS>.sql.gz". Anything not matching the convention
// still counts as a backup; its db is left empty so it never pollutes the
// Databases list.
func backupDBName(name string) string {
	base := strings.TrimSuffix(name, BackupEncryptedSuffix)
	if base == name {
		base = strings.TrimSuffix(name, BackupFileSuffix)
	}
	// The file ends with "-<YYYYMMDD>-<HHMMSS>": 8 digits, a dash, 6 digits.
	if len(base) < 16 {
		return ""
	}
	datePart := base[len(base)-15 : len(base)-7]
	sep := base[len(base)-7]
	timePart := base[len(base)-6:]
	if sep != '-' || !isAllDigits(datePart) || !isAllDigits(timePart) {
		return ""
	}
	if len(base) < 17 || base[len(base)-16] != '-' {
		return ""
	}
	return base[:len(base)-16]
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// readDrill parses the restore drill status file. The two supported shapes are
// the current JSON object and (for older deployments) a single-line
// `key=value` file written by an ad-hoc script; both are handled so an operator
// does not have to touch the file to get the card working.
func (r *BackupStatusReader) readDrill(path string, now time.Time) (*BackupDrillStatus, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Status          string    `json:"status"`
		At              time.Time `json:"at"`
		FinishedAt      time.Time `json:"finished_at"`
		DurationSeconds int       `json:"duration_seconds"`
		Checked         []string  `json:"checked"`
		Message         string    `json:"message"`
		TablesRestored  int       `json:"tables_restored"`
	}
	trimmed := strings.TrimSpace(string(data))
	if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
		// Fall back to key=value lines (status=pass / at=... / message=...).
		kv := map[string]string{}
		for _, line := range strings.Split(trimmed, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			i := strings.Index(line, "=")
			if i <= 0 {
				continue
			}
			kv[strings.ToLower(strings.TrimSpace(line[:i]))] = strings.TrimSpace(line[i+1:])
		}
		if len(kv) == 0 {
			return nil, err
		}
		raw.Status = kv["status"]
		raw.Message = kv["message"]
		if ts, perr := parseBackupTime(kv["at"]); perr == nil {
			raw.At = ts
		}
	} else if raw.At.IsZero() && !raw.FinishedAt.IsZero() {
		raw.At = raw.FinishedAt
	}

	at := raw.At
	if at.IsZero() {
		// A status file without a timestamp is still usable: fall back to the
		// file's own mtime so the card can show "when" instead of "unknown".
		if info, err := os.Stat(path); err == nil {
			at = info.ModTime()
		}
	}
	ageDays := 0.0
	if !at.IsZero() {
		ageDays = now.Sub(at).Hours() / 24
		if ageDays < 0 {
			ageDays = 0
		}
	}
	maxDays := r.drillMaxAgeDays()
	d := &BackupDrillStatus{
		Status:          strings.ToLower(strings.TrimSpace(raw.Status)),
		At:              at,
		DurationSeconds: raw.DurationSeconds,
		Checked:         raw.Checked,
		Message:         raw.Message,
		TablesRestored:  raw.TablesRestored,
		AgeDays:         ageDays,
		Stale:           ageDays > float64(maxDays),
	}
	if d.Status == "" {
		d.Status = "unknown"
	}
	d.Passed = strings.EqualFold(d.Status, "pass") && !d.Stale
	return d, nil
}

// parseBackupTime accepts RFC3339 or "2006-01-02 15:04:05".
func parseBackupTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, os.ErrInvalid
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.ParseInLocation("2006-01-02 15:04:05", s, time.Local)
}

func msgOr(msg, fallback string) string {
	if strings.TrimSpace(msg) == "" {
		return fallback
	}
	return msg
}
