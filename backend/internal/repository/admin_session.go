package repository

import (
	"errors"
	"time"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
)

// AdminSessionRepo persists administrator login sessions so each device can be
// listed and revoked individually (or all at once) from the admin console.
type AdminSessionRepo interface {
	Create(s *model.AdminSession) error
	FindBySessionID(sid string) (*model.AdminSession, error)
	// UpdateTokens records the rotated access/refresh jti pair and extends the
	// session expiry to match the new refresh token.
	UpdateTokens(sid, accessJTI, refreshJTI string, expiresAt time.Time) error
	// Touch updates last_active_at (throttled by callers) for an active row.
	Touch(sid string, now time.Time) error
	// ListActive returns rows not revoked and not expired, newest activity first.
	ListActive(userID uint64, now time.Time) ([]model.AdminSession, error)
	FindByIDForUser(id, userID uint64) (*model.AdminSession, error)
	// RevokeByID marks one row revoked and returns the rows actually revoked.
	RevokeByID(id, userID uint64, at time.Time, actorID *uint64, reason string) ([]model.AdminSession, error)
	// RevokeOthers marks every active session of userID except keepSID revoked.
	RevokeOthers(userID uint64, keepSID string, at time.Time, actorID *uint64, reason string) ([]model.AdminSession, error)
	// RevokeAll marks every active session of userID revoked.
	RevokeAll(userID uint64, at time.Time, actorID *uint64, reason string) ([]model.AdminSession, error)
	// RevokeBySessionID marks one session (looked up by JWT sid) revoked.
	RevokeBySessionID(sid string, at time.Time, reason string) ([]model.AdminSession, error)
	// DeleteExpiredBefore removes rows expired before cutoff (housekeeping).
	DeleteExpiredBefore(cutoff time.Time) (int64, error)
}

type adminSessionRepo struct {
	db *gorm.DB
}

func NewAdminSessionRepo(db *gorm.DB) AdminSessionRepo {
	return &adminSessionRepo{db: db}
}

var errAdminSessionDBUnavailable = errors.New("database unavailable")

func (r *adminSessionRepo) Create(s *model.AdminSession) error {
	if r.db == nil {
		return errAdminSessionDBUnavailable
	}
	if s.CreatedAt.IsZero() {
		s.CreatedAt = time.Now()
	}
	if s.LastActiveAt.IsZero() {
		s.LastActiveAt = s.CreatedAt
	}
	return r.db.Create(s).Error
}

func (r *adminSessionRepo) FindBySessionID(sid string) (*model.AdminSession, error) {
	if r.db == nil {
		return nil, errAdminSessionDBUnavailable
	}
	var s model.AdminSession
	if err := r.db.Where("session_id = ?", sid).First(&s).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *adminSessionRepo) UpdateTokens(sid, accessJTI, refreshJTI string, expiresAt time.Time) error {
	if r.db == nil {
		return errAdminSessionDBUnavailable
	}
	return r.db.Model(&model.AdminSession{}).
		Where("session_id = ? AND revoked_at IS NULL", sid).
		Updates(map[string]interface{}{
			"access_jti":  accessJTI,
			"refresh_jti": refreshJTI,
			"expires_at":  expiresAt,
		}).Error
}

func (r *adminSessionRepo) Touch(sid string, now time.Time) error {
	if r.db == nil {
		return nil
	}
	return r.db.Model(&model.AdminSession{}).
		Where("session_id = ? AND revoked_at IS NULL", sid).
		UpdateColumn("last_active_at", now).Error
}

func (r *adminSessionRepo) ListActive(userID uint64, now time.Time) ([]model.AdminSession, error) {
	if r.db == nil {
		return []model.AdminSession{}, nil
	}
	var list []model.AdminSession
	err := r.db.Where("user_id = ? AND revoked_at IS NULL AND expires_at > ?", userID, now).
		Order("last_active_at DESC, id DESC").Find(&list).Error
	return list, err
}

func (r *adminSessionRepo) FindByIDForUser(id, userID uint64) (*model.AdminSession, error) {
	if r.db == nil {
		return nil, errAdminSessionDBUnavailable
	}
	var s model.AdminSession
	if err := r.db.Where("id = ? AND user_id = ?", id, userID).First(&s).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *adminSessionRepo) revokeWhere(where string, args []interface{}, at time.Time, actorID *uint64, reason string) ([]model.AdminSession, error) {
	if r.db == nil {
		return nil, errAdminSessionDBUnavailable
	}
	var revoked []model.AdminSession
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var rows []model.AdminSession
		if err := tx.Where("revoked_at IS NULL AND "+where, args...).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			revoked = []model.AdminSession{}
			return nil
		}
		ids := make([]uint64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		updates := map[string]interface{}{
			"revoked_at":    at,
			"revoke_reason": reason,
		}
		if actorID != nil {
			updates["revoked_by"] = *actorID
		}
		if err := tx.Model(&model.AdminSession{}).Where("id IN ? AND revoked_at IS NULL", ids).Updates(updates).Error; err != nil {
			return err
		}
		revoked = rows
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i := range revoked {
		t := at
		revoked[i].RevokedAt = &t
		revoked[i].RevokeReason = reason
		if actorID != nil {
			v := *actorID
			revoked[i].RevokedBy = &v
		}
	}
	return revoked, nil
}

func (r *adminSessionRepo) RevokeByID(id, userID uint64, at time.Time, actorID *uint64, reason string) ([]model.AdminSession, error) {
	return r.revokeWhere("id = ? AND user_id = ?", []interface{}{id, userID}, at, actorID, reason)
}

func (r *adminSessionRepo) RevokeOthers(userID uint64, keepSID string, at time.Time, actorID *uint64, reason string) ([]model.AdminSession, error) {
	return r.revokeWhere("user_id = ? AND session_id <> ?", []interface{}{userID, keepSID}, at, actorID, reason)
}

func (r *adminSessionRepo) RevokeAll(userID uint64, at time.Time, actorID *uint64, reason string) ([]model.AdminSession, error) {
	return r.revokeWhere("user_id = ?", []interface{}{userID}, at, actorID, reason)
}

func (r *adminSessionRepo) RevokeBySessionID(sid string, at time.Time, reason string) ([]model.AdminSession, error) {
	return r.revokeWhere("session_id = ?", []interface{}{sid}, at, nil, reason)
}

func (r *adminSessionRepo) DeleteExpiredBefore(cutoff time.Time) (int64, error) {
	if r.db == nil {
		return 0, nil
	}
	res := r.db.Where("expires_at < ?", cutoff).Delete(&model.AdminSession{})
	return res.RowsAffected, res.Error
}
