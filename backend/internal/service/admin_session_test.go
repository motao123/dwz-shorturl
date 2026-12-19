package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
)

type fakeAdminSessionRepo struct {
	rows    []*model.AdminSession
	nextID  uint64
	touched []string
}

func (f *fakeAdminSessionRepo) Create(s *model.AdminSession) error {
	f.nextID++
	cp := *s
	cp.ID = f.nextID
	f.rows = append(f.rows, &cp)
	return nil
}

func (f *fakeAdminSessionRepo) FindBySessionID(sid string) (*model.AdminSession, error) {
	for _, r := range f.rows {
		if r.SessionID == sid {
			cp := *r
			return &cp, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (f *fakeAdminSessionRepo) UpdateTokens(sid, accessJTI, refreshJTI string, expiresAt time.Time) error {
	for _, r := range f.rows {
		if r.SessionID == sid {
			r.AccessJTI = accessJTI
			r.RefreshJTI = refreshJTI
			r.ExpiresAt = expiresAt
		}
	}
	return nil
}

func (f *fakeAdminSessionRepo) Touch(sid string, now time.Time) error {
	f.touched = append(f.touched, sid)
	for _, r := range f.rows {
		if r.SessionID == sid && r.RevokedAt == nil {
			r.LastActiveAt = now
		}
	}
	return nil
}

func (f *fakeAdminSessionRepo) ListActive(userID uint64, now time.Time) ([]model.AdminSession, error) {
	out := []model.AdminSession{}
	for _, r := range f.rows {
		if r.UserID == userID && r.RevokedAt == nil && r.ExpiresAt.After(now) {
			out = append(out, *r)
		}
	}
	return out, nil
}

func (f *fakeAdminSessionRepo) FindByIDForUser(id, userID uint64) (*model.AdminSession, error) {
	for _, r := range f.rows {
		if r.ID == id && r.UserID == userID {
			cp := *r
			return &cp, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (f *fakeAdminSessionRepo) revoke(match func(*model.AdminSession) bool, at time.Time, actorID *uint64, reason string) []model.AdminSession {
	revoked := []model.AdminSession{}
	for _, r := range f.rows {
		if r.RevokedAt == nil && match(r) {
			t := at
			r.RevokedAt = &t
			r.RevokeReason = reason
			if actorID != nil {
				v := *actorID
				r.RevokedBy = &v
			}
			revoked = append(revoked, *r)
		}
	}
	return revoked
}

func (f *fakeAdminSessionRepo) RevokeByID(id, userID uint64, at time.Time, actorID *uint64, reason string) ([]model.AdminSession, error) {
	return f.revoke(func(r *model.AdminSession) bool { return r.ID == id && r.UserID == userID }, at, actorID, reason), nil
}

func (f *fakeAdminSessionRepo) RevokeOthers(userID uint64, keepSID string, at time.Time, actorID *uint64, reason string) ([]model.AdminSession, error) {
	return f.revoke(func(r *model.AdminSession) bool { return r.UserID == userID && r.SessionID != keepSID }, at, actorID, reason), nil
}

func (f *fakeAdminSessionRepo) RevokeAll(userID uint64, at time.Time, actorID *uint64, reason string) ([]model.AdminSession, error) {
	return f.revoke(func(r *model.AdminSession) bool { return r.UserID == userID }, at, actorID, reason), nil
}

func (f *fakeAdminSessionRepo) RevokeBySessionID(sid string, at time.Time, reason string) ([]model.AdminSession, error) {
	return f.revoke(func(r *model.AdminSession) bool { return r.SessionID == sid }, at, nil, reason), nil
}

func (f *fakeAdminSessionRepo) DeleteExpiredBefore(cutoff time.Time) (int64, error) {
	kept := f.rows[:0]
	var removed int64
	for _, r := range f.rows {
		if r.ExpiresAt.Before(cutoff) {
			removed++
			continue
		}
		kept = append(kept, r)
	}
	f.rows = kept
	return removed, nil
}

type fakeSessionRevoker struct {
	blacklisted []string
	revokedUser []uint64
}

func (f *fakeSessionRevoker) BlacklistToken(ctx context.Context, jti string, expiresAt time.Time) error {
	f.blacklisted = append(f.blacklisted, jti)
	return nil
}

func (f *fakeSessionRevoker) RevokeUser(ctx context.Context, userID uint64) error {
	f.revokedUser = append(f.revokedUser, userID)
	return nil
}

func newTestAdminSessionService(t *testing.T) (*adminSessionService, *fakeAdminSessionRepo, *fakeSessionRevoker, *time.Time) {
	t.Helper()
	repo := &fakeAdminSessionRepo{}
	rev := &fakeSessionRevoker{}
	svc := NewAdminSessionService(repo, nil, nil).(*adminSessionService)
	svc.rev = rev
	// Align the injected clock with wall time: blacklistRows uses time.Now()
	// to cap jti TTLs, so a hard-coded past "now" makes future expiries look
	// already expired and hides refresh-jti blacklisting.
	now := time.Now()
	svc.now = func() time.Time { return now }
	return svc, repo, rev, &now
}

func TestAdminSessionLifecycle(t *testing.T) {
	svc, repo, rev, now := newTestAdminSessionService(t)
	exp := now.Add(7 * 24 * time.Hour)
	if err := svc.RecordLogin(1, "sid-a", "acc-a", "ref-a", "203.0.113.1", "Mozilla/5.0 Chrome/120", exp); err != nil {
		t.Fatal(err)
	}
	if len(repo.rows) != 1 || repo.rows[0].Device != "Chrome" || repo.rows[0].IP != "203.0.113.1" {
		t.Fatalf("unexpected session row: %+v", repo.rows)
	}

	// Active right after login.
	if active, err := svc.CheckActive(context.Background(), "sid-a"); err != nil || !active {
		t.Fatalf("active=%v err=%v", active, err)
	}
	// Second request inside the minute must not touch the row again.
	before := len(repo.touched)
	if _, err := svc.CheckActive(context.Background(), "sid-a"); err != nil {
		t.Fatal(err)
	}
	if len(repo.touched) != before {
		t.Fatalf("last_active_at touch should be throttled: %d -> %d", before, len(repo.touched))
	}

	// Unknown sid is inactive (not an error).
	if active, err := svc.CheckActive(context.Background(), "sid-missing"); err != nil || active {
		t.Fatalf("missing sid: active=%v err=%v", active, err)
	}
	// Empty sid (legacy token) passes through.
	if active, err := svc.CheckActive(context.Background(), ""); err != nil || !active {
		t.Fatalf("empty sid must be accepted: active=%v err=%v", active, err)
	}

	// Expiry makes the session inactive.
	*now = exp.Add(time.Second)
	if active, _ := svc.CheckActive(context.Background(), "sid-a"); active {
		t.Fatal("expired session reported active")
	}
	if len(rev.blacklisted) != 0 {
		t.Fatalf("no token should be blacklisted yet: %v", rev.blacklisted)
	}
}

func TestAdminSessionRefreshRotatesJTI(t *testing.T) {
	svc, repo, _, now := newTestAdminSessionService(t)
	exp := now.Add(7 * 24 * time.Hour)
	if err := svc.RecordLogin(1, "sid-a", "acc-old", "ref-old", "", "Firefox", exp); err != nil {
		t.Fatal(err)
	}
	newExp := now.Add(8 * 24 * time.Hour)
	if err := svc.RecordRefresh("sid-a", "acc-new", "ref-new", newExp); err != nil {
		t.Fatal(err)
	}
	if repo.rows[0].AccessJTI != "acc-new" || repo.rows[0].RefreshJTI != "ref-new" || !repo.rows[0].ExpiresAt.Equal(newExp) {
		t.Fatalf("tokens not rotated: %+v", repo.rows[0])
	}
}

func TestAdminSessionListAndRevokeOwn(t *testing.T) {
	svc, repo, rev, now := newTestAdminSessionService(t)
	exp := now.Add(7 * 24 * time.Hour)
	_ = svc.RecordLogin(1, "sid-current", "acc-1", "ref-1", "10.0.0.1", "Chrome", exp)
	_ = svc.RecordLogin(1, "sid-other", "acc-2", "ref-2", "10.0.0.2", "Safari", exp)
	_ = svc.RecordLogin(2, "sid-other-user", "acc-3", "ref-3", "10.0.0.3", "Chrome", exp)

	list, err := svc.ListOwn(1, "sid-current")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("want 2 own sessions, got %d", len(list))
	}
	current := 0
	for _, s := range list {
		if s.Current {
			current++
		}
	}
	if current != 1 {
		t.Fatalf("exactly one session must be current, got %d", current)
	}

	// Current session cannot be revoked from the device list.
	currentRowID := uint64(0)
	otherRowID := uint64(0)
	for _, r := range repo.rows {
		if r.SessionID == "sid-current" {
			currentRowID = r.ID
		}
		if r.SessionID == "sid-other" {
			otherRowID = r.ID
		}
	}
	if err := svc.RevokeOwn(1, currentRowID, "sid-current"); !errors.Is(err, ErrAdminSessionCurrent) {
		t.Fatalf("revoking current session: %v", err)
	}
	if err := svc.RevokeOwn(1, otherRowID, "sid-current"); err != nil {
		t.Fatal(err)
	}
	if active, _ := svc.CheckActive(context.Background(), "sid-other"); active {
		t.Fatal("revoked session still active")
	}
	if active, _ := svc.CheckActive(context.Background(), "sid-other-user"); !active {
		t.Fatal("other user's session must be untouched")
	}
	if len(rev.blacklisted) != 2 {
		t.Fatalf("revoking a session must blacklist access+refresh jti, got %v", rev.blacklisted)
	}
	if err := svc.RevokeOwn(1, otherRowID, "sid-current"); !errors.Is(err, ErrAdminSessionNotFound) {
		t.Fatalf("already revoked row: %v", err)
	}
}

func TestAdminSessionRevokeOthersKeepsCurrent(t *testing.T) {
	svc, _, rev, now := newTestAdminSessionService(t)
	exp := now.Add(time.Hour)
	_ = svc.RecordLogin(3, "sid-keep", "a1", "r1", "", "Chrome", exp)
	_ = svc.RecordLogin(3, "sid-drop1", "a2", "r2", "", "Chrome", exp)
	_ = svc.RecordLogin(3, "sid-drop2", "a3", "r3", "", "Chrome", exp)

	n, err := svc.RevokeOwnOthers(3, "sid-keep")
	if err != nil || n != 2 {
		t.Fatalf("revoked=%d err=%v, want 2", n, err)
	}
	if active, _ := svc.CheckActive(context.Background(), "sid-keep"); !active {
		t.Fatal("current session must stay active")
	}
	if active, _ := svc.CheckActive(context.Background(), "sid-drop1"); active {
		t.Fatal("other session still active")
	}
	if len(rev.blacklisted) != 4 {
		t.Fatalf("want 4 blacklisted jtis, got %d", len(rev.blacklisted))
	}
}

func TestAdminSessionAdminRevokeAndRevokeAll(t *testing.T) {
	svc, repo, rev, now := newTestAdminSessionService(t)
	exp := now.Add(time.Hour)
	_ = svc.RecordLogin(5, "sid-1", "a1", "r1", "", "Chrome", exp)
	_ = svc.RecordLogin(5, "sid-2", "a2", "r2", "", "Chrome", exp)

	rows, _ := svc.AdminList(5)
	if len(rows) != 2 || rows[0].Current {
		t.Fatalf("admin list: %+v", rows)
	}
	if err := svc.AdminRevoke(5, rows[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	if repo.rows[0].RevokedBy == nil || *repo.rows[0].RevokedBy != 1 || repo.rows[0].RevokeReason != "admin_revoked" {
		t.Fatalf("revoke metadata missing: %+v", repo.rows[0])
	}
	left, _ := svc.AdminList(5)
	if len(left) != 1 {
		t.Fatalf("one session should remain, got %d", len(left))
	}

	n, err := svc.AdminRevokeAll(5, 1)
	if err != nil || n != 1 {
		t.Fatalf("revoke all: n=%d err=%v", n, err)
	}
	if len(rev.revokedUser) != 1 || rev.revokedUser[0] != 5 {
		t.Fatalf("revoke-all must bump the user watermark, got %v", rev.revokedUser)
	}
	if left, _ := svc.AdminList(5); len(left) != 0 {
		t.Fatalf("all sessions should be revoked, got %d", len(left))
	}

	// RevokeAllForUser is the hook used after account changes.
	_ = svc.RecordLogin(5, "sid-3", "a3", "r3", "", "Chrome", exp)
	n, err = svc.RevokeAllForUser(5, "password_reset")
	if err != nil || n != 1 {
		t.Fatalf("RevokeAllForUser: n=%d err=%v", n, err)
	}
}

func TestAdminSessionRevokeBySessionAndRecordEdgeCases(t *testing.T) {
	svc, _, rev, now := newTestAdminSessionService(t)
	// Empty sid never persists.
	if err := svc.RecordLogin(1, "", "a", "r", "", "", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordRefresh("", "a", "r", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	_ = svc.RecordLogin(1, "sid-logout", "a1", "r1", "", "", now.Add(time.Hour))
	if err := svc.RevokeBySession("sid-logout", "logout"); err != nil {
		t.Fatal(err)
	}
	if active, _ := svc.CheckActive(context.Background(), "sid-logout"); active {
		t.Fatal("logged-out session still active")
	}
	if len(rev.blacklisted) != 2 {
		t.Fatalf("logout revoke should blacklist both jtis, got %v", rev.blacklisted)
	}
}
