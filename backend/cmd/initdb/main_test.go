package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func initTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:initdb_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	stmts := []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY AUTOINCREMENT, username TEXT UNIQUE, email TEXT, password_hash TEXT, display_name TEXT, status INTEGER, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE roles (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE)`,
		`CREATE TABLE user_roles (user_id INTEGER, role_id INTEGER, PRIMARY KEY (user_id, role_id))`,
		`CREATE TABLE workspace_members (id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER, user_id INTEGER, role TEXT, created_at DATETIME, updated_at DATETIME, UNIQUE (workspace_id, user_id))`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestLoadInitConfigValidation(t *testing.T) {
	t.Setenv("APP_SECRET_KEY", "")
	t.Setenv("DWZ_CONFIG_DIR", t.TempDir())
	t.Setenv("DB_PASSWORD", "")
	t.Setenv("ADMIN_PASSWORD", "AdminPass#2026")
	t.Setenv("DB_NAME", "bad-name!")
	c, err := loadInitConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.validateAndFill(); err == nil || !strings.Contains(err.Error(), "DB_PASSWORD") {
		t.Fatalf("expected DB_PASSWORD error, got %v", err)
	}
	t.Setenv("DB_PASSWORD", "secret")
	t.Setenv("DB_NAME", "dwz_ok")
	t.Setenv("ADMIN_PASSWORD", "short")
	c, _ = loadInitConfig()
	if err := c.validateAndFill(); err == nil || !strings.Contains(err.Error(), "至少 8 位") {
		t.Fatalf("expected weak admin password error, got %v", err)
	}
	t.Setenv("ADMIN_PASSWORD", "AdminPass#2026")
	t.Setenv("TRUSTED_PROXIES", `["127.0.0.1","999.999.1.1","10.0.0.0/8"]`)
	c, _ = loadInitConfig()
	if err := c.validateAndFill(); err != nil {
		t.Fatal(err)
	}
	if len(c.AppKey) != 64 {
		t.Fatalf("random APP_SECRET_KEY length = %d, want 64", len(c.AppKey))
	}
	if len(c.TrustedProxies) != 2 {
		t.Fatalf("invalid proxy entries should be filtered, got %v", c.TrustedProxies)
	}
	y := buildYAML(c)
	for _, want := range []string{"public_db:", "member_secret:", "trusted_proxies:", "geoip:", "format: json"} {
		if !strings.Contains(y, want) {
			t.Errorf("yaml missing %q", want)
		}
	}
	if got := parseTrustedProxies("not-json"); len(got) != 2 || got[0] != "127.0.0.1" {
		t.Errorf("fallback trusted proxies = %v", got)
	}
}

// v1.39.1: when APP_SECRET_KEY is omitted from .env, initdb must preserve the
// existing config.yaml jwt secret instead of rotating it on every container
// recreation (which logged users out, invalidated member TOTP and broke
// member_secret-encrypted notification channels + the alert gateway token).
func TestValidateAndFillPreservesExistingAppKey(t *testing.T) {
	dir := t.TempDir()
	const existing = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cfg := "jwt:\n  secret: \"" + existing + "\"\n  member_secret: \"" + existing + "\"\npublic:\n  base_url: http://localhost\n"
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_SECRET_KEY", "")
	t.Setenv("DWZ_CONFIG_DIR", dir)
	t.Setenv("DB_PASSWORD", "dbpass")
	t.Setenv("ADMIN_PASSWORD", "AdminPass#2026")
	t.Setenv("DB_NAME", "dwz")
	c, err := loadInitConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.validateAndFill(); err != nil {
		t.Fatalf("validateAndFill: %v", err)
	}
	if c.AppKey != existing {
		t.Fatalf("initdb rotated the existing jwt secret (len=%d)", len(c.AppKey))
	}
	y := buildYAML(c)
	if strings.Count(y, existing) != 2 {
		t.Fatalf("buildYAML did not keep existing secret for both jwt fields")
	}
	// Explicit APP_SECRET_KEY still wins (supports intentional rotation).
	const explicit = "abcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcd"
	t.Setenv("APP_SECRET_KEY", explicit)
	c, err = loadInitConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.validateAndFill(); err != nil {
		t.Fatalf("validateAndFill explicit: %v", err)
	}
	if c.AppKey != explicit {
		t.Fatalf("explicit APP_SECRET_KEY was not used")
	}
}

func TestExistingAppKeyFromConfigFallbacks(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		body string
		want string
	}{
		{"member_secret wins", "jwt:\n  secret: legacysecret\n  member_secret: \"membersecret\"\n", "membersecret"},
		{"single quoted", "jwt:\n  member_secret: 'single-secret'\n", "single-secret"},
		{"fallback to secret", "jwt:\n  secret: only-secret # comment\n", "only-secret"},
		{"missing", "public:\n  base_url: http://localhost\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := existingAppKeyFromConfig(dir); got != tc.want {
				t.Fatalf("existingAppKeyFromConfig = %q, want %q", got, tc.want)
			}
		})
	}
	if got := existingAppKeyFromConfig(filepath.Join(dir, "missing")); got != "" {
		t.Fatalf("missing config dir = %q, want empty", got)
	}
}

func TestCreateAdminAccountCreateResetAndBind(t *testing.T) {
	db := initTestDB(t)
	if err := db.Exec("INSERT INTO roles (id, name) VALUES (1, 'super_admin')").Error; err != nil {
		t.Fatal(err)
	}
	c := &initConfig{AdminUser: "admin", AdminMail: "admin@example.com", AdminPass: "AdminPass#2026"}
	if err := createAdminAccount(db, c); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	var row struct {
		ID           uint64
		PasswordHash string
		Status       int
	}
	if err := db.Raw("SELECT id, password_hash, status FROM users WHERE username='admin'").Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.ID == 0 || row.Status != 1 || !strings.HasPrefix(row.PasswordHash, "$2") {
		t.Fatalf("unexpected admin row: %+v", row)
	}
	firstHash := row.PasswordHash
	var roleCount, wsCount int
	_ = db.Raw("SELECT COUNT(*) FROM user_roles WHERE user_id=? AND role_id=1", row.ID).Scan(&roleCount).Error
	_ = db.Raw("SELECT COUNT(*) FROM workspace_members WHERE workspace_id=1 AND user_id=? AND role='owner'", row.ID).Scan(&wsCount).Error
	if roleCount != 1 || wsCount != 1 {
		t.Fatalf("admin bindings missing: role=%d ws=%d", roleCount, wsCount)
	}

	// Idempotent re-run keeps the existing password.
	c.AdminPass = "AnotherPass#2027"
	if err := createAdminAccount(db, c); err != nil {
		t.Fatal(err)
	}
	var after string
	_ = db.Raw("SELECT password_hash FROM users WHERE username='admin'").Scan(&after).Error
	if after != firstHash {
		t.Fatal("admin password changed without RESET_ADMIN_PASSWORD")
	}

	// Explicit reset updates the hash and re-binds the same account (no dupes).
	c.ResetAdmin = true
	if err := createAdminAccount(db, c); err != nil {
		t.Fatal(err)
	}
	_ = db.Raw("SELECT password_hash FROM users WHERE username='admin'").Scan(&after).Error
	if after == firstHash {
		t.Fatal("reset flag did not change the password hash")
	}
	var userCount int
	_ = db.Raw("SELECT COUNT(*) FROM users").Scan(&userCount).Error
	if userCount != 1 {
		t.Fatalf("reset must not create a second user, count=%d", userCount)
	}
}
