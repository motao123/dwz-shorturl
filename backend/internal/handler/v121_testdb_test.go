package handler

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newV121TestDB opens an isolated in-memory SQLite database (pure Go driver, no
// CGO) migrated with the tables the v1.21 handlers touch. It lets the CRUD
// handlers be exercised end-to-end without a MySQL server, keeping the Go
// coverage ratchet honest for the new features.
func newV121TestDB(t *testing.T) *gorm.DB {
	t.Helper()
	name := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	dsn := fmt.Sprintf("file:%s_%d?mode=memory&cache=shared", name, time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sqlite handle: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	models := []interface{}{
		&model.User{}, &model.Role{}, &model.WorkspaceMember{},
		&model.ShortUrl{}, &model.ClickLog{}, &model.Conversion{},
		&model.Tag{}, &model.ShortUrlTag{},
		&model.BioPage{}, &model.BioLink{}, &model.BioLead{},
		&model.LinkRule{}, &model.OGImage{}, &model.UTMPreset{},
		&model.AuditLog{},
	}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS user_roles (
		user_id INTEGER NOT NULL, role_id INTEGER NOT NULL, PRIMARY KEY (user_id, role_id))`).Error; err != nil {
		t.Fatalf("create user_roles: %v", err)
	}
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS role_permissions (
		role_id INTEGER NOT NULL, permission_id INTEGER NOT NULL, PRIMARY KEY (role_id, permission_id))`).Error; err != nil {
		t.Fatalf("create role_permissions: %v", err)
	}
	return db
}

func seedRole(t *testing.T, db *gorm.DB, name string, system bool, perms ...uint64) model.Role {
	t.Helper()
	role := model.Role{Name: name, DisplayName: name, IsSystem: 0}
	if system {
		role.IsSystem = 1
	}
	if err := db.Create(&role).Error; err != nil {
		t.Fatalf("seed role %s: %v", name, err)
	}
	for _, pid := range perms {
		if err := db.Exec("INSERT INTO role_permissions (role_id, permission_id) VALUES (?, ?)", role.ID, pid).Error; err != nil {
			t.Fatalf("seed role permission: %v", err)
		}
	}
	return role
}
