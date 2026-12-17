package service

import (
	"errors"
	"strings"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"

	"gorm.io/gorm"
)

var (
	ErrMemberPasswordWrong        = errors.New("密码不正确")
	ErrMemberTotpAlreadyEnabled   = errors.New("两步验证已开启，请先关闭后再重新绑定")
	ErrMemberTotpNotEnabled       = errors.New("尚未开启两步验证")
	ErrMemberTotpInvalid          = errors.New("两步验证码不正确")
	ErrMemberSecondFactorRequired = errors.New("请输入两步验证码或恢复码")
	ErrMemberSessionNotFound      = errors.New("登录会话不存在或已失效")
	ErrMemberTotpConfigMissing    = errors.New("两步验证密钥未配置，请联系管理员")
)

// MemberTotpStatus is returned to the member console security page.
type MemberTotpStatus struct {
	Enabled                bool       `json:"enabled"`
	EnabledAt              *time.Time `json:"enabled_at,omitempty"`
	RecoveryCodesRemaining int        `json:"recovery_codes_remaining"`
}

// MemberSessionView is one login device shown to the member or an admin.
type MemberSessionView struct {
	ID           uint64    `json:"id"`
	IP           string    `json:"ip"`
	UserAgent    string    `json:"user_agent"`
	Device       string    `json:"device"`
	CreatedAt    time.Time `json:"created_at"`
	LastActiveAt time.Time `json:"last_active_at"`
	Current      bool      `json:"current"`
}

// MemberSecurityService owns member 2FA (TOTP + recovery codes) and login
// device/session management, shared by the member console and the admin API.
type MemberSecurityService interface {
	TotpStatus(memberID uint64) (*MemberTotpStatus, error)
	ProvisionTotp(memberID uint64) (secret, uri string, err error)
	EnableTotp(memberID uint64, password, code, secret string) ([]string, error)
	DisableTotp(memberID uint64, password, code, recoveryCode string) error
	RegenerateRecoveryCodes(memberID uint64, password, code, recoveryCode string) ([]string, error)

	ListSessions(memberID uint64, currentSessionID string) ([]MemberSessionView, error)
	RevokeSession(memberID, sessionRowID uint64) error
	RevokeOtherSessions(memberID uint64, currentSessionID string) (int64, error)

	// Admin operations
	AdminListSessions(memberID uint64) ([]MemberSessionView, error)
	AdminRevokeSession(memberID, sessionRowID uint64) error
	AdminRevokeAllSessions(memberID uint64) error
	AdminResetTotp(memberID uint64) error
}

type memberSecurityService struct {
	repo repository.MemberRepo
}

func NewMemberSecurityService(repo repository.MemberRepo) MemberSecurityService {
	return &memberSecurityService{repo: repo}
}

func (s *memberSecurityService) findMember(memberID uint64) (*model.Member, error) {
	m, err := s.repo.FindByID(memberID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMemberNotFound
		}
		return nil, err
	}
	return m, nil
}

func memberTotpSecret() string {
	cfg := config.Get()
	if cfg == nil {
		return ""
	}
	return cfg.JWT.MemberSecret
}

func (s *memberSecurityService) TotpStatus(memberID uint64) (*MemberTotpStatus, error) {
	m, err := s.findMember(memberID)
	if err != nil {
		return nil, err
	}
	enabled := m.TotpEnabled == 1 && m.TotpSecret != ""
	st := &MemberTotpStatus{Enabled: enabled}
	if enabled {
		st.EnabledAt = m.TotpEnabledAt
		st.RecoveryCodesRemaining = pkg.CountRecoveryCodes(m.TotpRecoveryCodes)
	}
	return st, nil
}

func (s *memberSecurityService) ProvisionTotp(memberID uint64) (string, string, error) {
	m, err := s.findMember(memberID)
	if err != nil {
		return "", "", err
	}
	if m.TotpEnabled == 1 {
		return "", "", ErrMemberTotpAlreadyEnabled
	}
	account := m.Username
	if account == "" {
		account = m.Email
	}
	secret, err := pkg.GenerateTotpSecretFor(account)
	if err != nil {
		return "", "", err
	}
	return secret, pkg.TotpSecretURI(secret, account), nil
}

func (s *memberSecurityService) EnableTotp(memberID uint64, password, code, secret string) ([]string, error) {
	m, err := s.findMember(memberID)
	if err != nil {
		return nil, err
	}
	if m.TotpEnabled == 1 {
		return nil, ErrMemberTotpAlreadyEnabled
	}
	if !pkg.CheckPassword(m.PasswordHash, password) {
		return nil, ErrMemberPasswordWrong
	}
	secret = strings.TrimSpace(secret)
	code = strings.TrimSpace(code)
	if secret == "" || !pkg.ValidateTotp(code, secret) {
		return nil, ErrMemberTotpInvalid
	}
	memberSecret := memberTotpSecret()
	if memberSecret == "" {
		return nil, ErrMemberTotpConfigMissing
	}
	enc, err := pkg.MemberTotpEncrypt(secret, memberSecret)
	if err != nil {
		return nil, ErrMemberTotpConfigMissing
	}
	codes, err := pkg.GenerateRecoveryCodes(8)
	if err != nil {
		return nil, err
	}
	codesJSON, err := pkg.RecoveryCodesJSON(codes)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if err := s.repo.SetTotp(m.ID, enc, 1, codesJSON, &now); err != nil {
		return nil, err
	}
	return codes, nil
}

// verifySecondFactor validates a TOTP code or spends one recovery code.
// Exactly one of code / recoveryCode is normally supplied; either is accepted.
func (s *memberSecurityService) verifySecondFactor(m *model.Member, code, recoveryCode string) error {
	if m.TotpEnabled != 1 || m.TotpSecret == "" {
		return ErrMemberTotpNotEnabled
	}
	code = strings.TrimSpace(code)
	recoveryCode = strings.TrimSpace(recoveryCode)
	if code == "" && recoveryCode == "" {
		return ErrMemberSecondFactorRequired
	}
	if code != "" {
		secret, err := pkg.MemberTotpDecrypt(m.TotpSecret, memberTotpSecret())
		if err == nil && pkg.ValidateTotp(code, secret) {
			return nil
		}
	}
	if recoveryCode != "" {
		oldJSON := m.TotpRecoveryCodes
		nextJSON, ok := pkg.ConsumeRecoveryCode(oldJSON, recoveryCode)
		if ok {
			consumed, err := s.repo.ConsumeRecoveryCode(m.ID, oldJSON, nextJSON)
			if err != nil {
				return err
			}
			if consumed {
				return nil
			}
			return ErrMemberTotpInvalid
		}
	}
	return ErrMemberTotpInvalid
}

func (s *memberSecurityService) DisableTotp(memberID uint64, password, code, recoveryCode string) error {
	m, err := s.findMember(memberID)
	if err != nil {
		return err
	}
	if !pkg.CheckPassword(m.PasswordHash, password) {
		return ErrMemberPasswordWrong
	}
	if err := s.verifySecondFactor(m, code, recoveryCode); err != nil {
		return err
	}
	return s.repo.ClearTotp(m.ID)
}

func (s *memberSecurityService) RegenerateRecoveryCodes(memberID uint64, password, code, recoveryCode string) ([]string, error) {
	m, err := s.findMember(memberID)
	if err != nil {
		return nil, err
	}
	if !pkg.CheckPassword(m.PasswordHash, password) {
		return nil, ErrMemberPasswordWrong
	}
	if err := s.verifySecondFactor(m, code, recoveryCode); err != nil {
		return nil, err
	}
	codes, err := pkg.GenerateRecoveryCodes(8)
	if err != nil {
		return nil, err
	}
	codesJSON, err := pkg.RecoveryCodesJSON(codes)
	if err != nil {
		return nil, err
	}
	if err := s.repo.UpdateTotpRecoveryCodes(m.ID, codesJSON); err != nil {
		return nil, err
	}
	return codes, nil
}

func sessionViews(list []model.MemberSession, currentSessionID string) []MemberSessionView {
	out := make([]MemberSessionView, 0, len(list))
	for _, s := range list {
		out = append(out, MemberSessionView{
			ID:           s.ID,
			IP:           s.IP,
			UserAgent:    s.UserAgent,
			Device:       s.Device,
			CreatedAt:    s.CreatedAt,
			LastActiveAt: s.LastActiveAt,
			Current:      currentSessionID != "" && s.SessionID == currentSessionID,
		})
	}
	return out
}

func (s *memberSecurityService) ListSessions(memberID uint64, currentSessionID string) ([]MemberSessionView, error) {
	if _, err := s.findMember(memberID); err != nil {
		return nil, err
	}
	list, err := s.repo.ListSessions(memberID)
	if err != nil {
		return nil, err
	}
	return sessionViews(list, currentSessionID), nil
}

func (s *memberSecurityService) RevokeSession(memberID, sessionRowID uint64) error {
	affected, err := s.repo.RevokeSession(memberID, sessionRowID)
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrMemberSessionNotFound
	}
	return nil
}

func (s *memberSecurityService) RevokeOtherSessions(memberID uint64, currentSessionID string) (int64, error) {
	if _, err := s.findMember(memberID); err != nil {
		return 0, err
	}
	return s.repo.RevokeOtherSessions(memberID, currentSessionID)
}

func (s *memberSecurityService) AdminListSessions(memberID uint64) ([]MemberSessionView, error) {
	if _, err := s.findMember(memberID); err != nil {
		return nil, err
	}
	list, err := s.repo.ListSessions(memberID)
	if err != nil {
		return nil, err
	}
	return sessionViews(list, ""), nil
}

func (s *memberSecurityService) AdminRevokeSession(memberID, sessionRowID uint64) error {
	if _, err := s.findMember(memberID); err != nil {
		return err
	}
	affected, err := s.repo.RevokeSession(memberID, sessionRowID)
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrMemberSessionNotFound
	}
	return nil
}

// AdminRevokeAllSessions force-logs-out every device: session rows are marked
// revoked AND token_version is bumped so legacy jti-less tokens die too.
func (s *memberSecurityService) AdminRevokeAllSessions(memberID uint64) error {
	if _, err := s.findMember(memberID); err != nil {
		return err
	}
	if _, err := s.repo.RevokeAllSessions(memberID); err != nil {
		return err
	}
	return s.repo.BumpTokenVersion(memberID)
}

func (s *memberSecurityService) AdminResetTotp(memberID uint64) error {
	if _, err := s.findMember(memberID); err != nil {
		return err
	}
	return s.repo.ClearTotp(memberID)
}
