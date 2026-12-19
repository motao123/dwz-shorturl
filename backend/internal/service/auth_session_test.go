package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
)

func sessionAuthFixture(t *testing.T) (*authService, string, string) {
	t.Helper()
	hash, err := pkg.HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	repo := &fakeUserRepo{
		user:  &model.User{ID: 1, Username: "admin", PasswordHash: hash, Status: 1},
		roles: []model.Role{{Name: "super_admin"}},
	}
	svc := NewAuthService(repo, fakeRoleRepo{})
	res, err := svc.Login("admin", "correct-horse-battery", "", "203.0.113.9")
	if err != nil {
		t.Fatal(err)
	}
	return svc, res.AccessToken, res.RefreshToken
}

func TestLoginMintsSessionBoundTokens(t *testing.T) {
	_, access, refresh := sessionAuthFixture(t)
	ac, err := pkg.ParseToken(access)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := pkg.ParseToken(refresh)
	if err != nil {
		t.Fatal(err)
	}
	if ac.SessionID == "" || ac.SessionID != rc.SessionID {
		t.Fatalf("both tokens must share a non-empty sid: access=%q refresh=%q", ac.SessionID, rc.SessionID)
	}
}

func TestRefreshHonoursAdminSessionState(t *testing.T) {
	svc, access, refresh := sessionAuthFixture(t)
	claims, _ := pkg.ParseToken(access)
	sid := claims.SessionID

	// Active session: refresh succeeds and preserves the sid.
	svc.WithAdminSessionCheck(func(ctx context.Context, got string) (bool, error) {
		if got != sid {
			t.Errorf("checker saw sid %q, want %q", got, sid)
		}
		return true, nil
	})
	res, err := svc.Refresh(refresh)
	if err != nil {
		t.Fatalf("active session refresh failed: %v", err)
	}
	if res.SessionID != sid {
		t.Fatalf("refresh changed sid: got %q want %q", res.SessionID, sid)
	}
	newAccess, _ := pkg.ParseToken(res.AccessToken)
	newRefresh, _ := pkg.ParseToken(res.RefreshToken)
	if newAccess.SessionID != sid || newRefresh.SessionID != sid {
		t.Fatal("rotated tokens must keep the original sid")
	}

	// Revoked session: refresh is refused.
	svc.WithAdminSessionCheck(func(ctx context.Context, got string) (bool, error) { return false, nil })
	if _, err := svc.Refresh(refresh); err == nil || !strings.Contains(err.Error(), "登录会话已下线") {
		t.Fatalf("revoked session refresh: %v", err)
	}

	// Store failure: fail closed rather than minting tokens.
	svc.WithAdminSessionCheck(func(ctx context.Context, got string) (bool, error) {
		return false, errors.New("db down")
	})
	if _, err := svc.Refresh(refresh); err == nil || !strings.Contains(err.Error(), "校验暂时不可用") {
		t.Fatalf("store failure refresh: %v", err)
	}
}
