package repository

import (
	"errors"
	"fmt"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SAMLUserStore persists the SAML 2.0 identity binding (v1.21). Mirrors the
// OIDCUserStore surface so the SAML login service stays unit-testable with a
// small in-memory fake instead of a database.
type SAMLUserStore interface {
	// FindBySAML returns the user bound to (issuer, subject), or (nil, nil) when
	// no such binding exists.
	FindBySAML(issuer, subject string) (*model.User, error)
	// LinkSAML binds an existing local account to an external SAML identity.
	LinkSAML(userID uint64, issuer, subject string) error
	// CreateWithRole inserts the user and grants the named role atomically.
	CreateWithRole(user *model.User, roleName string) error
	// FindBySCIMExternalID finds a user previously created by SCIM using the
	// IdP's externalId (v1.21 SCIM provisioning).
	FindBySCIMExternalID(externalID string) (*model.User, error)
}

type samlUserStore struct {
	db *gorm.DB
}

func NewSAMLUserStore(db *gorm.DB) SAMLUserStore {
	return &samlUserStore{db: db}
}

func (s *samlUserStore) FindBySAML(issuer, subject string) (*model.User, error) {
	var u model.User
	err := s.db.Where("saml_issuer = ? AND saml_subject = ?", issuer, subject).First(&u).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &u, nil
}

func (s *samlUserStore) LinkSAML(userID uint64, issuer, subject string) error {
	return s.db.Model(&model.User{}).Where("id = ?", userID).
		UpdateColumns(map[string]interface{}{"saml_issuer": issuer, "saml_subject": subject}).Error
}

func (s *samlUserStore) CreateWithRole(user *model.User, roleName string) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var role model.Role
		if err := tx.Where("name = ?", roleName).First(&role).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("默认角色不存在：%s", roleName)
			}
			return err
		}
		if err := tx.Create(user).Error; err != nil {
			return err
		}
		return tx.Table("user_roles").Create(map[string]interface{}{
			"user_id": user.ID,
			"role_id": role.ID,
		}).Error
	})
}

func (s *samlUserStore) FindBySCIMExternalID(externalID string) (*model.User, error) {
	if externalID == "" {
		return nil, nil
	}
	var u model.User
	err := s.db.Where("scim_external_id = ?", externalID).First(&u).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &u, nil
}

// SAMLKeyStore persists the single Service Provider signing keypair used to
// build stable SP metadata across replicas and restarts (v1.21).
type SAMLKeyStore interface {
	// GetOrCreateSPKey returns the stored keypair, invoking gen only when no row
	// exists yet. Concurrent callers converge on the same row (id=1).
	GetOrCreateSPKey(gen func() (*model.SamlSPKey, error)) (*model.SamlSPKey, error)
}

type samlKeyStore struct {
	db *gorm.DB
}

func NewSAMLKeyStore(db *gorm.DB) SAMLKeyStore {
	return &samlKeyStore{db: db}
}

func (s *samlKeyStore) GetOrCreateSPKey(gen func() (*model.SamlSPKey, error)) (*model.SamlSPKey, error) {
	var existing model.SamlSPKey
	err := s.db.First(&existing, 1).Error
	if err == nil {
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	generated, err := gen()
	if err != nil {
		return nil, err
	}
	generated.ID = 1
	if err := s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(generated).Error; err != nil {
		return nil, err
	}
	var stored model.SamlSPKey
	if err := s.db.First(&stored, 1).Error; err != nil {
		return nil, err
	}
	return &stored, nil
}
