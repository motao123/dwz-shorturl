package repository

import (
	"errors"
	"fmt"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
)

// OIDCUserStore persists the external OIDC identity binding (v1.17). Kept as a
// narrow interface so the OIDC login service can be unit-tested with an
// in-memory fake and without a database.
type OIDCUserStore interface {
	// FindByOIDC returns the user bound to (issuer, subject), or (nil, nil) when
	// no such binding exists.
	FindByOIDC(issuer, subject string) (*model.User, error)
	// LinkOIDC binds an existing local account to an external identity.
	LinkOIDC(userID uint64, issuer, subject string) error
	// CreateWithRole inserts the user and grants the named role atomically.
	// Returns a descriptive error when the role does not exist.
	CreateWithRole(user *model.User, roleName string) error
}

type oidcUserStore struct {
	db *gorm.DB
}

func NewOIDCUserStore(db *gorm.DB) OIDCUserStore {
	return &oidcUserStore{db: db}
}

func (s *oidcUserStore) FindByOIDC(issuer, subject string) (*model.User, error) {
	var u model.User
	err := s.db.Where("oidc_issuer = ? AND oidc_subject = ?", issuer, subject).First(&u).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &u, nil
}

func (s *oidcUserStore) LinkOIDC(userID uint64, issuer, subject string) error {
	return s.db.Model(&model.User{}).Where("id = ?", userID).
		UpdateColumns(map[string]interface{}{"oidc_issuer": issuer, "oidc_subject": subject}).Error
}

func (s *oidcUserStore) CreateWithRole(user *model.User, roleName string) error {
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
