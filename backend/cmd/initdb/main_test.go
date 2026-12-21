package main

import (
	"fmt"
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
