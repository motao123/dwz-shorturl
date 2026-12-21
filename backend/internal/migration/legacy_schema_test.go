package migration

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestDecodeLegacyURL(t *testing.T) {
	plain := "https://example.com/plain"
	if got := DecodeLegacyURL(plain); got != plain {
		t.Fatalf("plain URL changed: %q", got)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte("https://example.com/legacy"))
	if got := DecodeLegacyURL(encoded); got != "https://example.com/legacy" {
		t.Fatalf("base64 legacy URL not decoded: %q", got)
	}
	// Non-canonical encoding and non-URL payloads must be left untouched.
	if got := DecodeLegacyURL("not-base64!!"); got != "not-base64!!" {
		t.Fatalf("invalid base64 changed: %q", got)
	}
	notURL := base64.StdEncoding.EncodeToString([]byte("hello world"))
	if got := DecodeLegacyURL(notURL); got != notURL {
		t.Fatalf("non-URL payload changed: %q", got)
	}
	if got := DecodeLegacyURL("javascript:alert(1)"); got != "javascript:alert(1)" {
		t.Fatalf("non-http scheme changed: %q", got)
	}
}

func legacyTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:legacy_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.Exec("CREATE TABLE wjoy_log (Id INTEGER PRIMARY KEY AUTOINCREMENT, uid TEXT, longurl TEXT)").Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func TestApplyLegacySchemaBackfillsAndIndexes(t *testing.T) {
	db := legacyTestDB(t)
	legacyURL := base64.StdEncoding.EncodeToString([]byte("https://example.com/legacy"))
	if err := db.Exec("INSERT INTO wjoy_log (uid, longurl) VALUES (?, ?)", "abc123", legacyURL).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO wjoy_log (uid, longurl) VALUES (?, ?)", "def456", "https://example.com/plain").Error; err != nil {
		t.Fatal(err)
	}
	var logs []string
	logf := func(format string, args ...interface{}) { logs = append(logs, fmt.Sprintf(format, args...)) }
	if err := ApplyLegacySchema(db, false, logf); err != nil {
		t.Fatalf("ApplyLegacySchema: %v", err)
	}
	var row struct {
		LongURL string `gorm:"column:longurl"`
		URLHash string `gorm:"column:url_hash"`
	}
	if err := db.Raw("SELECT longurl, url_hash FROM wjoy_log WHERE uid='abc123'").Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.LongURL != "https://example.com/legacy" || len(row.URLHash) != 32 {
		t.Fatalf("legacy row not normalized: %+v", row)
	}
	m := db.Migrator()
	for _, idx := range []string{"uniq_uid", "uniq_hash", "idx_created_at", "idx_clicks"} {
		if !m.HasIndex("wjoy_log", idx) {
			t.Errorf("index %s missing after migration", idx)
		}
	}
	// Idempotent: a second run is a no-op.
	if err := ApplyLegacySchema(db, false, nil); err != nil {
		t.Fatalf("second ApplyLegacySchema: %v", err)
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "URL 迁移完成") || !strings.Contains(joined, "迁移完成") {
		t.Errorf("expected migration summary in logs, got %q", joined)
	}
}

func TestApplyLegacySchemaDryRunAndRefusesDuplicateIndex(t *testing.T) {
	db := legacyTestDB(t)
	if err := db.Exec("INSERT INTO wjoy_log (uid, longurl) VALUES ('dup001', 'https://example.com/a'), ('dup001', 'https://example.com/b')").Error; err != nil {
		t.Fatal(err)
	}
	if err := ApplyLegacySchema(db, true, func(string, ...interface{}) {}); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if db.Migrator().HasColumn("wjoy_log", "url_hash") {
		t.Fatal("dry run must not alter the table")
	}
	if err := ApplyLegacySchema(db, false, func(string, ...interface{}) {}); err == nil {
		t.Fatal("expected duplicate uid to fail unique index installation")
	}
	// Nothing was deleted.
	var n int64
	_ = db.Raw("SELECT COUNT(*) FROM wjoy_log").Scan(&n).Error
	if n != 2 {
		t.Fatalf("migration must not delete rows, count=%d", n)
	}
	// A missing wjoy_log table is a clear error, not a partial migration.
	empty := legacyTestDB(t)
	_ = empty.Exec("DROP TABLE wjoy_log").Error
	if err := ApplyLegacySchema(empty, false, func(string, ...interface{}) {}); err == nil {
		t.Fatal("expected error when wjoy_log is missing")
	}
}
