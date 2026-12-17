package repository

import (
	"time"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
)

// MemberRepo reads/writes the public frontend `members` table (a separate DB
// from the admin `dwz_admin` database).
type MemberRepo interface {
	FindByID(id uint64) (*model.Member, error)
	FindByEmail(email string) (*model.Member, error)
	FindByResetToken(token string) (*model.Member, error)
	SetResetToken(id uint64, token string, expiresAt *time.Time) error
	BumpTokenVersion(id uint64) error
	SetVerifyToken(id uint64, token string, expiresAt *time.Time) error
	FindByVerifyToken(token string) (*model.Member, error)
	MarkVerified(id uint64) error
	List(page, perPage int, keyword string, status *int8) ([]model.Member, int64, error)
	UpdateStatus(id uint64, status int8) error
	ResetPassword(id uint64, hash string) error
	Delete(id uint64) error
	// CountUnverified counts active members whose email is still unverified.
	CountUnverified() (int64, error)

	// Member security: TOTP enrollment state and per-device login sessions.
	SetTotp(id uint64, secret string, enabled int8, recoveryJSON string, enabledAt *time.Time) error
	ClearTotp(id uint64) error
	UpdateTotpRecoveryCodes(id uint64, recoveryJSON string) error
	// ConsumeRecoveryCode swaps the stored recovery-code JSON only when it
	// still equals oldJSON, preventing two concurrent requests from spending
	// the same one-time code.
	ConsumeRecoveryCode(id uint64, oldJSON, newJSON string) (bool, error)
	CreateSession(s *model.MemberSession) error
	// TouchSession validates that the token's jti belongs to an active
	// (non-revoked) session of memberID and refreshes last_active_at at most
	// once a minute. It returns (false, nil) when the session is missing or
	// revoked, and a non-nil error only for storage failures.
	TouchSession(sessionID string, memberID uint64) (bool, error)
	ListSessions(memberID uint64) ([]model.MemberSession, error)
	RevokeSession(memberID, sessionRowID uint64) (int64, error)
	RevokeOtherSessions(memberID uint64, keepSessionID string) (int64, error)
	RevokeAllSessions(memberID uint64) (int64, error)
}

type memberRepo struct {
	db *gorm.DB
}

func NewMemberRepo(db *gorm.DB) MemberRepo {
	return &memberRepo{db: db}
}

func (r *memberRepo) FindByID(id uint64) (*model.Member, error) {
	if r.db == nil {
		return nil, gorm.ErrRecordNotFound
	}
	var m model.Member
	err := r.db.First(&m, id).Error
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (r *memberRepo) FindByEmail(email string) (*model.Member, error) {
	if r.db == nil {
		return nil, gorm.ErrRecordNotFound
	}
	var m model.Member
	err := r.db.Where("email = ?", email).First(&m).Error
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (r *memberRepo) FindByResetToken(token string) (*model.Member, error) {
	if r.db == nil {
		return nil, gorm.ErrRecordNotFound
	}
	var m model.Member
	err := r.db.Where("reset_token = ?", token).First(&m).Error
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (r *memberRepo) SetResetToken(id uint64, token string, expiresAt *time.Time) error {
	if r.db == nil {
		return nil
	}
	return r.db.Model(&model.Member{}).Where("id = ?", id).
		Updates(map[string]interface{}{"reset_token": token, "reset_expires_at": expiresAt}).Error
}

func (r *memberRepo) BumpTokenVersion(id uint64) error {
	if r.db == nil {
		return nil
	}
	return r.db.Model(&model.Member{}).Where("id = ?", id).
		UpdateColumn("token_version", gorm.Expr("token_version + 1")).Error
}

func (r *memberRepo) SetVerifyToken(id uint64, token string, expiresAt *time.Time) error {
	if r.db == nil {
		return nil
	}
	return r.db.Model(&model.Member{}).Where("id = ?", id).
		Updates(map[string]interface{}{"verify_token": token, "verify_expires_at": expiresAt}).Error
}

func (r *memberRepo) FindByVerifyToken(token string) (*model.Member, error) {
	if r.db == nil {
		return nil, gorm.ErrRecordNotFound
	}
	var m model.Member
	err := r.db.Where("verify_token = ?", token).First(&m).Error
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (r *memberRepo) MarkVerified(id uint64) error {
	if r.db == nil {
		return nil
	}
	return r.db.Model(&model.Member{}).Where("id = ?", id).
		Updates(map[string]interface{}{"email_verified": 1, "verify_token": "", "verify_expires_at": nil}).Error
}

func (r *memberRepo) List(page, perPage int, keyword string, status *int8) ([]model.Member, int64, error) {
	var members []model.Member
	var total int64
	if r.db == nil {
		return members, total, nil
	}

	query := r.db.Model(&model.Member{})
	if keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("username LIKE ? OR email LIKE ?", like, like)
	}
	if status != nil {
		query = query.Where("status = ?", *status)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * perPage
	if err := query.Offset(offset).Limit(perPage).Order("id DESC").Find(&members).Error; err != nil {
		return nil, 0, err
	}

	return members, total, nil
}

func (r *memberRepo) UpdateStatus(id uint64, status int8) error {
	return r.db.Model(&model.Member{}).Where("id = ?", id).Update("status", status).Error
}

func (r *memberRepo) ResetPassword(id uint64, hash string) error {
	return r.db.Model(&model.Member{}).Where("id = ?", id).Update("password_hash", hash).Error
}

func (r *memberRepo) Delete(id uint64) error {
	return r.db.Delete(&model.Member{}, id).Error
}

func (r *memberRepo) CountUnverified() (int64, error) {
	if r.db == nil {
		return 0, nil
	}
	var n int64
	err := r.db.Model(&model.Member{}).Where("status = 1 AND email_verified = 0").Count(&n).Error
	return n, err
}

func (r *memberRepo) SetTotp(id uint64, secret string, enabled int8, recoveryJSON string, enabledAt *time.Time) error {
	if r.db == nil {
		return nil
	}
	return r.db.Model(&model.Member{}).Where("id = ?", id).
		Updates(map[string]interface{}{
			"totp_secret":         secret,
			"totp_enabled":        enabled,
			"totp_recovery_codes": recoveryJSON,
			"totp_enabled_at":     enabledAt,
		}).Error
}

func (r *memberRepo) ClearTotp(id uint64) error {
	if r.db == nil {
		return nil
	}
	return r.db.Model(&model.Member{}).Where("id = ?", id).
		Updates(map[string]interface{}{
			"totp_secret":         "",
			"totp_enabled":        0,
			"totp_recovery_codes": "",
			"totp_enabled_at":     nil,
		}).Error
}

func (r *memberRepo) UpdateTotpRecoveryCodes(id uint64, recoveryJSON string) error {
	if r.db == nil {
		return nil
	}
	return r.db.Model(&model.Member{}).Where("id = ?", id).
		Update("totp_recovery_codes", recoveryJSON).Error
}

func (r *memberRepo) ConsumeRecoveryCode(id uint64, oldJSON, newJSON string) (bool, error) {
	if r.db == nil {
		return false, nil
	}
	res := r.db.Model(&model.Member{}).
		Where("id = ? AND totp_recovery_codes = ?", id, oldJSON).
		Update("totp_recovery_codes", newJSON)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

func (r *memberRepo) CreateSession(s *model.MemberSession) error {
	if r.db == nil {
		return nil
	}
	if s.CreatedAt.IsZero() {
		s.CreatedAt = time.Now()
	}
	if s.LastActiveAt.IsZero() {
		s.LastActiveAt = s.CreatedAt
	}
	return r.db.Create(s).Error
}

func (r *memberRepo) TouchSession(sessionID string, memberID uint64) (bool, error) {
	if r.db == nil || sessionID == "" {
		return false, nil
	}
	var s model.MemberSession
	err := r.db.Where("session_id = ? AND member_id = ?", sessionID, memberID).First(&s).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, nil
		}
		return false, err
	}
	if s.RevokedAt != nil {
		return false, nil
	}
	// Throttle writes: last_active_at precision beyond a minute is not useful
	// and a write on every API call would double the DB load of member reads.
	if time.Since(s.LastActiveAt) > time.Minute {
		now := time.Now()
		if err := r.db.Model(&model.MemberSession{}).
			Where("id = ? AND revoked_at IS NULL", s.ID).
			Update("last_active_at", now).Error; err != nil {
			return true, nil
		}
	}
	return true, nil
}

func (r *memberRepo) ListSessions(memberID uint64) ([]model.MemberSession, error) {
	var list []model.MemberSession
	if r.db == nil {
		return list, nil
	}
	err := r.db.Where("member_id = ? AND revoked_at IS NULL", memberID).
		Order("last_active_at DESC, id DESC").Find(&list).Error
	return list, err
}

func (r *memberRepo) RevokeSession(memberID, sessionRowID uint64) (int64, error) {
	if r.db == nil {
		return 0, nil
	}
	now := time.Now()
	res := r.db.Model(&model.MemberSession{}).
		Where("id = ? AND member_id = ? AND revoked_at IS NULL", sessionRowID, memberID).
		Update("revoked_at", now)
	return res.RowsAffected, res.Error
}

func (r *memberRepo) RevokeOtherSessions(memberID uint64, keepSessionID string) (int64, error) {
	if r.db == nil {
		return 0, nil
	}
	now := time.Now()
	q := r.db.Model(&model.MemberSession{}).Where("member_id = ? AND revoked_at IS NULL", memberID)
	if keepSessionID != "" {
		q = q.Where("session_id <> ?", keepSessionID)
	}
	res := q.Update("revoked_at", now)
	return res.RowsAffected, res.Error
}

func (r *memberRepo) RevokeAllSessions(memberID uint64) (int64, error) {
	if r.db == nil {
		return 0, nil
	}
	now := time.Now()
	res := r.db.Model(&model.MemberSession{}).
		Where("member_id = ? AND revoked_at IS NULL", memberID).
		Update("revoked_at", now)
	return res.RowsAffected, res.Error
}
