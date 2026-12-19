package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

var (
	// ErrAdminSessionNotFound is returned when a session row does not belong to
	// the target user or was already revoked/expired.
	ErrAdminSessionNotFound = errors.New("登录会话不存在或已下线")
	// ErrAdminSessionCurrent prevents revoking the session making the request
	// from the device list (logout is the explicit path for that).
	ErrAdminSessionCurrent = errors.New("当前登录会话请使用退出登录")
)

// AdminSessionView is one login device shown to an administrator.
type AdminSessionView struct {
	ID           uint64    `json:"id"`
	IP           string    `json:"ip"`
	UserAgent    string    `json:"user_agent"`
	Device       string    `json:"device"`
	CreatedAt    time.Time `json:"created_at"`
	LastActiveAt time.Time `json:"last_active_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	Current      bool      `json:"current"`
}

// AdminSessionService owns administrator login sessions: recording a row on
// login, validating the sid carried by every JWT, and listing / revoking
// devices from the account menu or the user management page.
type AdminSessionService interface {
	RecordLogin(userID uint64, sid, accessJTI, refreshJTI, ip, userAgent string, expiresAt time.Time) error
	RecordRefresh(sid, accessJTI, refreshJTI string, expiresAt time.Time) error
	// CheckActive implements the middleware lookup: false when the sid has no
	// row, was revoked, or has expired; an error means the store is unavailable
	// and callers must fail closed (503), not treat it as "still valid".
	CheckActive(ctx context.Context, sid string) (bool, error)
	ListOwn(userID uint64, currentSID string) ([]AdminSessionView, error)
	RevokeOwn(userID, sessionRowID uint64, currentSID string) error
	RevokeOwnOthers(userID uint64, currentSID string) (int64, error)
	AdminList(userID uint64) ([]AdminSessionView, error)
	AdminRevoke(userID, sessionRowID, actorID uint64) error
	AdminRevokeAll(userID, actorID uint64) (int64, error)
	// RevokeAllForUser marks every active session revoked after an account
	// change (disable / password reset / role change) — wired as a hook so the
	// device list does not keep showing dead sessions.
	RevokeAllForUser(userID uint64, reason string) (int64, error)
	// RevokeBySession revokes the session identified by a JWT sid (logout).
	RevokeBySession(sid, reason string) error
}

type adminSessionService struct {
	repo   repository.AdminSessionRepo
	rev    adminSessionRevoker
	logger *zap.Logger
	now    func() time.Time

	mu      sync.Mutex
	touched map[string]time.Time
}

// adminSessionRevoker is the subset of *SessionRevocation used here (an
// interface so tests can assert jti blacklisting without Redis).
type adminSessionRevoker interface {
	BlacklistToken(ctx context.Context, jti string, expiresAt time.Time) error
	RevokeUser(ctx context.Context, userID uint64) error
}

func NewAdminSessionService(repo repository.AdminSessionRepo, rev *SessionRevocation, logger *zap.Logger) AdminSessionService {
	if logger == nil {
		logger = zap.NewNop()
	}
	var rv adminSessionRevoker
	if rev != nil {
		rv = rev
	}
	return &adminSessionService{
		repo:    repo,
		rev:     rv,
		logger:  logger,
		now:     time.Now,
		touched: map[string]time.Time{},
	}
}

func (s *adminSessionService) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *adminSessionService) RecordLogin(userID uint64, sid, accessJTI, refreshJTI, ip, userAgent string, expiresAt time.Time) error {
	if sid == "" {
		return nil
	}
	if userAgent == "" {
		userAgent = ""
	}
	if len(userAgent) > 255 {
		userAgent = userAgent[:255]
	}
	now := s.clock()
	row := &model.AdminSession{
		UserID:       userID,
		SessionID:    sid,
		AccessJTI:    accessJTI,
		RefreshJTI:   refreshJTI,
		IP:           ip,
		UserAgent:    userAgent,
		Device:       pkg.DeviceNameFromUA(userAgent),
		CreatedAt:    now,
		LastActiveAt: now,
		ExpiresAt:    expiresAt,
	}
	if err := s.repo.Create(row); err != nil {
		return err
	}
	// Housekeeping: keep only recently expired rows for troubleshooting.
	_, _ = s.repo.DeleteExpiredBefore(now.AddDate(0, 0, -30))
	return nil
}

func (s *adminSessionService) RecordRefresh(sid, accessJTI, refreshJTI string, expiresAt time.Time) error {
	if sid == "" {
		return nil
	}
	return s.repo.UpdateTokens(sid, accessJTI, refreshJTI, expiresAt)
}

func (s *adminSessionService) CheckActive(ctx context.Context, sid string) (bool, error) {
	if sid == "" {
		return true, nil
	}
	if s.repo == nil {
		return true, nil
	}
	row, err := s.repo.FindBySessionID(sid)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	now := s.clock()
	if row.RevokedAt != nil || !row.ExpiresAt.After(now) {
		return false, nil
	}
	// Throttle last_active_at writes to once per minute per session: admin
	// pages issue a handful of API calls, no need to update each one.
	s.mu.Lock()
	last, seen := s.touched[sid]
	update := !seen || now.Sub(last) >= time.Minute
	if update {
		if len(s.touched) >= 4096 {
			s.touched = map[string]time.Time{}
		}
		s.touched[sid] = now
	}
	s.mu.Unlock()
	if update {
		_ = s.repo.Touch(sid, now)
	}
	return true, nil
}

func (s *adminSessionService) views(rows []model.AdminSession, currentSID string) []AdminSessionView {
	out := make([]AdminSessionView, 0, len(rows))
	for _, r := range rows {
		out = append(out, AdminSessionView{
			ID:           r.ID,
			IP:           r.IP,
			UserAgent:    r.UserAgent,
			Device:       r.Device,
			CreatedAt:    r.CreatedAt,
			LastActiveAt: r.LastActiveAt,
			ExpiresAt:    r.ExpiresAt,
			Current:      currentSID != "" && r.SessionID == currentSID,
		})
	}
	return out
}

func (s *adminSessionService) ListOwn(userID uint64, currentSID string) ([]AdminSessionView, error) {
	rows, err := s.repo.ListActive(userID, s.clock())
	if err != nil {
		return nil, err
	}
	return s.views(rows, currentSID), nil
}

// blacklistRows adds every revoked session's access/refresh jti to the Redis
// blacklist as defence in depth alongside the admin_sessions row check.
func (s *adminSessionService) blacklistRows(rows []model.AdminSession) {
	if s.rev == nil || len(rows) == 0 {
		return
	}
	ctx := context.Background()
	accessTTL := 2 * time.Hour
	refreshTTL := 7 * 24 * time.Hour
	if cfg := config.Get(); cfg != nil {
		if cfg.JWT.AccessExpiry > 0 {
			accessTTL = cfg.JWT.AccessExpiry
		}
		if cfg.JWT.RefreshExpiry > 0 {
			refreshTTL = cfg.JWT.RefreshExpiry
		}
	}
	now := time.Now()
	for _, row := range rows {
		if row.AccessJTI != "" {
			if err := s.rev.BlacklistToken(ctx, row.AccessJTI, now.Add(accessTTL)); err != nil {
				s.logger.Warn("admin session access jti blacklist failed", zap.Uint64("session_id", row.ID), zap.Error(err))
			}
		}
		if row.RefreshJTI != "" {
			exp := now.Add(refreshTTL)
			if !row.ExpiresAt.IsZero() && row.ExpiresAt.Before(exp) {
				exp = row.ExpiresAt
			}
			if exp.After(now) {
				if err := s.rev.BlacklistToken(ctx, row.RefreshJTI, exp); err != nil {
					s.logger.Warn("admin session refresh jti blacklist failed", zap.Uint64("session_id", row.ID), zap.Error(err))
				}
			}
		}
	}
}

func (s *adminSessionService) RevokeOwn(userID, sessionRowID uint64, currentSID string) error {
	row, err := s.repo.FindByIDForUser(sessionRowID, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrAdminSessionNotFound
		}
		return err
	}
	if row.RevokedAt != nil || !row.ExpiresAt.After(s.clock()) {
		return ErrAdminSessionNotFound
	}
	if currentSID != "" && row.SessionID == currentSID {
		return ErrAdminSessionCurrent
	}
	rows, err := s.repo.RevokeByID(sessionRowID, userID, s.clock(), nil, "user_revoked")
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return ErrAdminSessionNotFound
	}
	s.blacklistRows(rows)
	return nil
}

func (s *adminSessionService) RevokeOwnOthers(userID uint64, currentSID string) (int64, error) {
	if currentSID == "" {
		// Legacy token without a sid: nothing identifies "this" device, so only
		// revoke every tracked session; the caller's own token stays valid.
		return s.AdminRevokeAll(userID, userID)
	}
	rows, err := s.repo.RevokeOthers(userID, currentSID, s.clock(), nil, "user_revoked_others")
	if err != nil {
		return 0, err
	}
	s.blacklistRows(rows)
	return int64(len(rows)), nil
}

func (s *adminSessionService) AdminList(userID uint64) ([]AdminSessionView, error) {
	rows, err := s.repo.ListActive(userID, s.clock())
	if err != nil {
		return nil, err
	}
	return s.views(rows, ""), nil
}

func (s *adminSessionService) AdminRevoke(userID, sessionRowID, actorID uint64) error {
	row, err := s.repo.FindByIDForUser(sessionRowID, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrAdminSessionNotFound
		}
		return err
	}
	if row.RevokedAt != nil || !row.ExpiresAt.After(s.clock()) {
		return ErrAdminSessionNotFound
	}
	var actor *uint64
	if actorID != 0 {
		actor = &actorID
	}
	rows, err := s.repo.RevokeByID(sessionRowID, userID, s.clock(), actor, "admin_revoked")
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return ErrAdminSessionNotFound
	}
	s.blacklistRows(rows)
	return nil
}

func (s *adminSessionService) revokeUserWatermark(userID uint64) {
	if s.rev == nil || userID == 0 {
		return
	}
	if err := s.rev.RevokeUser(context.Background(), userID); err != nil {
		s.logger.Warn("admin session user watermark revoke failed", zap.Uint64("user_id", userID), zap.Error(err))
	}
}

func (s *adminSessionService) AdminRevokeAll(userID, actorID uint64) (int64, error) {
	var actor *uint64
	if actorID != 0 {
		actor = &actorID
	}
	rows, err := s.repo.RevokeAll(userID, s.clock(), actor, "admin_revoked_all")
	if err != nil {
		return 0, err
	}
	s.blacklistRows(rows)
	// Also bumps the per-user watermark so tokens minted before this release
	// (no sid claim) are logged out too.
	s.revokeUserWatermark(userID)
	return int64(len(rows)), nil
}

func (s *adminSessionService) RevokeAllForUser(userID uint64, reason string) (int64, error) {
	if userID == 0 {
		return 0, nil
	}
	if reason == "" {
		reason = "account_changed"
	}
	rows, err := s.repo.RevokeAll(userID, s.clock(), nil, reason)
	if err != nil {
		return 0, err
	}
	s.blacklistRows(rows)
	return int64(len(rows)), nil
}

func (s *adminSessionService) RevokeBySession(sid, reason string) error {
	if sid == "" {
		return nil
	}
	if reason == "" {
		reason = "logout"
	}
	rows, err := s.repo.RevokeBySessionID(sid, s.clock(), reason)
	if err != nil {
		return err
	}
	s.blacklistRows(rows)
	return nil
}
