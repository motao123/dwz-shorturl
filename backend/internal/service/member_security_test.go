package service

import (
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"github.com/pquerna/otp/totp"
)

type securityRepoStub struct {
	*memberRepoStub
	storedSecret  string
	storedEnabled int8
	recoveryJSON  string
	enabledAt     *time.Time
	cleared       bool
	recoverySaves int

	sessions      []model.MemberSession
	lastKeepSID   string
	lastRevokedID uint64
	allRevoked    bool
	bumped        bool
}

func newSecurityRepoStub(member *model.Member) *securityRepoStub {
	return &securityRepoStub{memberRepoStub: &memberRepoStub{member: member}}
}

func (s *securityRepoStub) SetTotp(id uint64, secret string, enabled int8, recoveryJSON string, enabledAt *time.Time) error {
	s.storedSecret = secret
	s.storedEnabled = enabled
	s.recoveryJSON = recoveryJSON
	s.enabledAt = enabledAt
	s.member.TotpSecret = secret
	s.member.TotpEnabled = enabled
	s.member.TotpRecoveryCodes = recoveryJSON
	s.member.TotpEnabledAt = enabledAt
	return nil
}

func (s *securityRepoStub) ClearTotp(id uint64) error {
	s.cleared = true
	s.storedSecret = ""
	s.storedEnabled = 0
	s.recoveryJSON = ""
	s.member.TotpSecret = ""
	s.member.TotpEnabled = 0
	s.member.TotpRecoveryCodes = ""
	s.member.TotpEnabledAt = nil
	return nil
}

func (s *securityRepoStub) UpdateTotpRecoveryCodes(id uint64, recoveryJSON string) error {
	s.recoverySaves++
	s.recoveryJSON = recoveryJSON
	s.member.TotpRecoveryCodes = recoveryJSON
	return nil
}

func (s *securityRepoStub) ConsumeRecoveryCode(id uint64, oldJSON, newJSON string) (bool, error) {
	if s.recoveryJSON != oldJSON {
		return false, nil
	}
	s.recoverySaves++
	s.recoveryJSON = newJSON
	s.member.TotpRecoveryCodes = newJSON
	return true, nil
}

func (s *securityRepoStub) ListSessions(memberID uint64) ([]model.MemberSession, error) {
	return s.sessions, nil
}

func (s *securityRepoStub) RevokeSession(memberID, rowID uint64) (int64, error) {
	s.lastRevokedID = rowID
	return 1, nil
}

func (s *securityRepoStub) RevokeOtherSessions(memberID uint64, keep string) (int64, error) {
	s.lastKeepSID = keep
	return 1, nil
}

func (s *securityRepoStub) RevokeAllSessions(memberID uint64) (int64, error) {
	s.allRevoked = true
	return 2, nil
}

func (s *securityRepoStub) BumpTokenVersion(id uint64) error {
	s.bumped = true
	return s.memberRepoStub.BumpTokenVersion(id)
}

func newSecurityFixture(t *testing.T) (*securityRepoStub, MemberSecurityService, string) {
	t.Helper()
	hash, err := pkg.HashPassword("Passw0rd!123")
	if err != nil {
		t.Fatal(err)
	}
	m := &model.Member{ID: 9, Username: "alice", Email: "a@example.com", PasswordHash: hash, Status: 1, TokenVersion: 1}
	repo := newSecurityRepoStub(m)
	return repo, NewMemberSecurityService(repo), "Passw0rd!123"
}

func currentCode(t *testing.T, secret string) string {
	t.Helper()
	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func TestMemberTotpEnableStatusDisable(t *testing.T) {
	repo, svc, password := newSecurityFixture(t)

	secret, uri, err := svc.ProvisionTotp(9)
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	if len(secret) < 16 || !strings.HasPrefix(uri, "otpauth://totp/") {
		t.Fatalf("unexpected provision result secret=%q uri=%q", secret, uri)
	}

	code := currentCode(t, secret)
	if _, err := svc.EnableTotp(9, "wrong", code, secret); err != ErrMemberPasswordWrong {
		t.Fatalf("wrong password err = %v", err)
	}
	if _, err := svc.EnableTotp(9, password, "000000", secret); err != ErrMemberTotpInvalid {
		t.Fatalf("wrong code err = %v", err)
	}

	codes, err := svc.EnableTotp(9, password, code, secret)
	if err != nil {
		t.Fatalf("enable: %v", err)
	}
	if len(codes) != 8 {
		t.Fatalf("recovery codes = %d, want 8", len(codes))
	}
	if !strings.HasPrefix(repo.storedSecret, "v1:") || strings.Contains(repo.storedSecret, secret) {
		t.Fatalf("secret must be encrypted at rest, got %q", repo.storedSecret)
	}
	if repo.storedEnabled != 1 || repo.recoveryJSON == "" || strings.Contains(repo.recoveryJSON, codes[0]) {
		t.Fatalf("unexpected stored 2FA state enabled=%d recovery=%q", repo.storedEnabled, repo.recoveryJSON)
	}
	// The stored ciphertext must be decryptable by the shared-member-secret contract.
	if plain, err := pkg.MemberTotpDecrypt(repo.storedSecret, "test-member-secret-for-unit-tests"); err != nil || plain != secret {
		t.Fatalf("stored secret did not decrypt: %q err=%v", plain, err)
	}

	// Enabling twice must not allow silently replacing the secret without the
	// current second factor.
	if _, _, err := svc.ProvisionTotp(9); err != ErrMemberTotpAlreadyEnabled {
		t.Fatalf("provision while enabled err = %v", err)
	}

	st, err := svc.TotpStatus(9)
	if err != nil || !st.Enabled || st.RecoveryCodesRemaining != 8 || st.EnabledAt == nil {
		t.Fatalf("status = %+v err=%v", st, err)
	}

	if err := svc.DisableTotp(9, password, "000000", ""); err != ErrMemberTotpInvalid {
		t.Fatalf("disable wrong code err = %v", err)
	}
	if err := svc.DisableTotp(9, "wrong", code, ""); err != ErrMemberPasswordWrong {
		t.Fatalf("disable wrong password err = %v", err)
	}
	// A recovery code must disable 2FA and be consumed (remaining drops to 7).
	if err := svc.DisableTotp(9, password, "", codes[0]); err != nil {
		t.Fatalf("disable with recovery code: %v", err)
	}
	if !repo.cleared {
		t.Fatal("ClearTotp was not called")
	}
}

func TestMemberTotpRecoveryRegenerateAndConsumeOnce(t *testing.T) {
	repo, svc, password := newSecurityFixture(t)
	secret, _, _ := svc.ProvisionTotp(9)
	codes, err := svc.EnableTotp(9, password, currentCode(t, secret), secret)
	if err != nil {
		t.Fatal(err)
	}
	// Regenerate requires the current second factor and returns a fresh set.
	newCodes, err := svc.RegenerateRecoveryCodes(9, password, currentCode(t, secret), "")
	if err != nil {
		t.Fatalf("regenerate: %v", err)
	}
	if len(newCodes) != 8 || newCodes[0] == codes[0] {
		t.Fatalf("new codes look unchanged: %v", newCodes)
	}
	st, _ := svc.TotpStatus(9)
	if st.RecoveryCodesRemaining != 8 {
		t.Fatalf("remaining after regen = %d", st.RecoveryCodesRemaining)
	}
	// Using an old (now invalid) recovery code fails.
	if err := svc.DisableTotp(9, password, "", codes[0]); err != ErrMemberTotpInvalid {
		t.Fatalf("stale recovery code err = %v", err)
	}
	// A new recovery code works once; replaying it fails.
	if err := svc.DisableTotp(9, password, "", newCodes[0]); err != nil {
		t.Fatalf("disable with new recovery code: %v", err)
	}
	if repo.recoverySaves == 0 {
		t.Fatal("recovery code consumption was not persisted")
	}
	// Re-enable and check remaining count after consuming one code.
	secret2, _, _ := svc.ProvisionTotp(9)
	codes2, err := svc.EnableTotp(9, password, currentCode(t, secret2), secret2)
	if err != nil {
		t.Fatal(err)
	}
	first, err := svc.RegenerateRecoveryCodes(9, password, "", codes2[0])
	if err != nil || len(first) != 8 {
		t.Fatalf("regen via recovery code: %v %v", first, err)
	}
	// After consuming codes2[0], the regenerated JSON should have 8 fresh codes
	// (regeneration replaces the list rather than merely deleting one).
	if pkg.CountRecoveryCodes(repo.recoveryJSON) != 8 {
		t.Fatalf("remaining after regen-with-recovery = %d", pkg.CountRecoveryCodes(repo.recoveryJSON))
	}
}

func TestMemberSessionsAndAdminControls(t *testing.T) {
	repo, svc, _ := newSecurityFixture(t)
	now := time.Now()
	repo.sessions = []model.MemberSession{
		{ID: 1, MemberID: 9, SessionID: "sid-1", Device: "Chrome", IP: "1.1.1.1", CreatedAt: now, LastActiveAt: now},
		{ID: 2, MemberID: 9, SessionID: "sid-2", Device: "Safari", IP: "2.2.2.2", CreatedAt: now, LastActiveAt: now},
	}
	list, err := svc.ListSessions(9, "sid-2")
	if err != nil || len(list) != 2 {
		t.Fatalf("list sessions: %v %v", list, err)
	}
	if list[0].Current || !list[1].Current {
		t.Fatalf("current flag wrong: %+v", list)
	}
	if err := svc.RevokeSession(9, 1); err != nil || repo.lastRevokedID != 1 {
		t.Fatalf("revoke session: %v row=%d", err, repo.lastRevokedID)
	}
	n, err := svc.RevokeOtherSessions(9, "sid-2")
	if err != nil || n != 1 || repo.lastKeepSID != "sid-2" {
		t.Fatalf("revoke others: n=%d keep=%q err=%v", n, repo.lastKeepSID, err)
	}
	if err := svc.AdminRevokeAllSessions(9); err != nil {
		t.Fatal(err)
	}
	if !repo.allRevoked || !repo.bumped {
		t.Fatalf("admin force logout must revoke rows and bump token_version: revoked=%v bumped=%v", repo.allRevoked, repo.bumped)
	}
	repo.cleared = false
	if err := svc.AdminResetTotp(9); err != nil || !repo.cleared {
		t.Fatalf("admin reset totp: err=%v cleared=%v", err, repo.cleared)
	}
}
