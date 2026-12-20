package repository

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newSAMLSQLiteDB(t *testing.T) *gorm.DB {
	t.Helper()
	name := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	dsn := fmt.Sprintf("file:%s_%d?mode=memory&cache=shared", name, time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.User{}, &model.Role{}, &model.SamlSPKey{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS user_roles (
		user_id INTEGER NOT NULL, role_id INTEGER NOT NULL, PRIMARY KEY (user_id, role_id))`).Error; err != nil {
		t.Fatalf("create user_roles: %v", err)
	}
	return db
}

func TestSAMLUserStoreLifecycle(t *testing.T) {
	db := newSAMLSQLiteDB(t)
	store := NewSAMLUserStore(db)

	if u, err := store.FindBySAML("issuer", "subject"); err != nil || u != nil {
		t.Fatalf("empty lookup: u=%+v err=%v", u, err)
	}

	if err := store.CreateWithRole(&model.User{Username: "norole", Email: "n@x.com", PasswordHash: "x", Status: 1}, "ghost"); err == nil || !strings.Contains(err.Error(), "默认角色不存在") {
		t.Errorf("missing role should fail with descriptive error, got %v", err)
	}

	role := model.Role{Name: "operator", DisplayName: "Operator"}
	if err := db.Create(&role).Error; err != nil {
		t.Fatalf("seed role: %v", err)
	}
	user := &model.User{
		Username: "samluser", Email: "saml@example.com", PasswordHash: "x", Status: 1,
		SAMLIssuer: "https://idp.example.com", SAMLSubject: "sub-001",
		SCIMExternalID: "scim-ext-1",
	}
	if err := store.CreateWithRole(user, "operator"); err != nil {
		t.Fatalf("CreateWithRole: %v", err)
	}
	if user.ID == 0 {
		t.Fatal("CreateWithRole should populate user.ID")
	}
	var roleRows int64
	db.Table("user_roles").Where("user_id = ? AND role_id = ?", user.ID, role.ID).Count(&roleRows)
	if roleRows != 1 {
		t.Errorf("user_roles rows = %d, want 1", roleRows)
	}

	got, err := store.FindBySAML("https://idp.example.com", "sub-001")
	if err != nil || got == nil || got.ID != user.ID {
		t.Fatalf("FindBySAML: got=%+v err=%v", got, err)
	}
	if got, err := store.FindBySAML("https://other", "sub-001"); err != nil || got != nil {
		t.Errorf("FindBySAML wrong issuer: got=%+v err=%v", got, err)
	}

	second := &model.User{Username: "linked", Email: "linked@example.com", PasswordHash: "x", Status: 1}
	if err := db.Create(second).Error; err != nil {
		t.Fatalf("seed second user: %v", err)
	}
	if err := store.LinkSAML(second.ID, "https://idp.example.com", "sub-002"); err != nil {
		t.Fatalf("LinkSAML: %v", err)
	}
	got, err = store.FindBySAML("https://idp.example.com", "sub-002")
	if err != nil || got == nil || got.ID != second.ID {
		t.Errorf("FindBySAML after Link: got=%+v err=%v", got, err)
	}

	got, err = store.FindBySCIMExternalID("scim-ext-1")
	if err != nil || got == nil || got.ID != user.ID {
		t.Errorf("FindBySCIMExternalID: got=%+v err=%v", got, err)
	}
	if got, err := store.FindBySCIMExternalID(""); err != nil || got != nil {
		t.Errorf("empty SCIM external id: got=%+v err=%v", got, err)
	}
	if got, err := store.FindBySCIMExternalID("missing"); err != nil || got != nil {
		t.Errorf("missing SCIM external id: got=%+v err=%v", got, err)
	}
}

func TestSAMLKeyStoreGetOrCreate(t *testing.T) {
	db := newSAMLSQLiteDB(t)
	store := NewSAMLKeyStore(db)

	gens := 0
	gen := func() (*model.SamlSPKey, error) {
		gens++
		return &model.SamlSPKey{KeyPEM: "key-" + fmt.Sprint(gens), CertPEM: "cert-" + fmt.Sprint(gens)}, nil
	}
	first, err := store.GetOrCreateSPKey(gen)
	if err != nil || first == nil || first.ID != 1 || first.KeyPEM != "key-1" {
		t.Fatalf("first GetOrCreate: %+v err=%v", first, err)
	}
	second, err := store.GetOrCreateSPKey(gen)
	if err != nil || second == nil || second.KeyPEM != "key-1" || gens != 1 {
		t.Errorf("second GetOrCreate: %+v err=%v gens=%d", second, err, gens)
	}
	if _, err := store.GetOrCreateSPKey(func() (*model.SamlSPKey, error) { return nil, errors.New("boom") }); err != nil {
		t.Errorf("existing row should be returned before calling generator: %v", err)
	}
}

func TestSAMLKeyStoreGeneratorError(t *testing.T) {
	db := newSAMLSQLiteDB(t)
	store := NewSAMLKeyStore(db)
	if _, err := store.GetOrCreateSPKey(func() (*model.SamlSPKey, error) { return nil, errors.New("gen boom") }); err == nil {
		t.Error("generator error must propagate")
	}
}
