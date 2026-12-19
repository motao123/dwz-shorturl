package handler

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type fakeTotpProvider struct {
	enabled     bool
	verifyErr   error
	provisioned bool
	disabled    bool
	enabledCode string
}

func (f *fakeTotpProvider) TotpStatus(uint64) (bool, error) { return f.enabled, nil }
func (f *fakeTotpProvider) ProvisionTotp(uint64) (string, string, error) {
	f.provisioned = true
	return "SECRET", "otpauth://totp/test", nil
}
func (f *fakeTotpProvider) EnableTotp(_ uint64, code, _ string) error {
	f.enabledCode = code
	f.enabled = true
	return nil
}
func (f *fakeTotpProvider) DisableTotp(uint64) error {
	f.disabled = true
	f.enabled = false
	return nil
}
func (f *fakeTotpProvider) VerifyTotp(uint64, string) error { return f.verifyErr }

type fakeAdminSessions struct {
	list         []service.AdminSessionView
	listErr      error
	revokeErr    error
	revoked      uint64
	revokeOthers int64
	revokeAll    int64
	sessionRev   string
	loginRecord  bool
}

func (f *fakeAdminSessions) RecordLogin(uint64, string, string, string, string, string, time.Time) error {
	f.loginRecord = true
	return nil
}
func (f *fakeAdminSessions) RecordRefresh(string, string, string, time.Time) error { return nil }
func (f *fakeAdminSessions) ListOwn(uint64, string) ([]service.AdminSessionView, error) {
	return f.list, f.listErr
}
func (f *fakeAdminSessions) RevokeOwn(_, rowID uint64, _ string) error {
	f.revoked = rowID
	return f.revokeErr
}
func (f *fakeAdminSessions) RevokeOwnOthers(uint64, string) (int64, error) {
	return f.revokeOthers, f.revokeErr
}
func (f *fakeAdminSessions) RevokeBySession(sid, _ string) error {
	f.sessionRev = sid
	return nil
}
func (f *fakeAdminSessions) AdminList(uint64) ([]service.AdminSessionView, error) {
	return f.list, f.listErr
}
func (f *fakeAdminSessions) AdminRevoke(_, rowID, _ uint64) error {
	f.revoked = rowID
	return f.revokeErr
}
func (f *fakeAdminSessions) AdminRevokeAll(uint64, uint64) (int64, error) {
	return f.revokeAll, f.revokeErr
}
func (f *fakeAdminSessions) RevokeAllForUser(uint64, string) (int64, error) {
	return f.revokeAll, f.revokeErr
}

func ensureHandlerTestConfig(t *testing.T) {
	t.Helper()
	if config.Get() != nil {
		return
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "jwt:\n  secret: handler-test-secret-0123456789abcdef\n  access_expiry: 2h\n  refresh_expiry: 168h\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.Init(path); err != nil {
		t.Fatal(err)
	}
}

func TestStepUpEndpointVerifiesTotpAndMintsScopedToken(t *testing.T) {
	ensureHandlerTestConfig(t)
	gin.SetMode(gin.TestMode)

	tp := &fakeTotpProvider{verifyErr: service.ErrTotpNotBound}
	h := NewAuthHandler(&fakeAuthService{}, nil).WithTotp(tp)
	c0, w0 := authTestContext(http.MethodPost, "/admin/api/auth/step-up", `{"code":"123456"}`)
	c0.Set("user_id", uint64(9))
	h.StepUp(c0)
	if w0.Code != http.StatusUnprocessableEntity || !strings.Contains(w0.Body.String(), "尚未绑定动态口令") {
		t.Fatalf("unbound account: status=%d body=%s", w0.Code, w0.Body.String())
	}

	tp.verifyErr = service.ErrTotpInvalid
	c1, w1 := authTestContext(http.MethodPost, "/admin/api/auth/step-up", `{"code":"123456"}`)
	c1.Set("user_id", uint64(9))
	h.StepUp(c1)
	if w1.Code != http.StatusBadRequest || !strings.Contains(w1.Body.String(), "动态验证码不正确") {
		t.Fatalf("invalid code: %d %s", w1.Code, w1.Body.String())
	}

	for _, bad := range []string{`{"code":"12ab56"}`, `{"code":"123"}`, `not-json`} {
		cw, ww := authTestContext(http.MethodPost, "/admin/api/auth/step-up", bad)
		cw.Set("user_id", uint64(9))
		h.StepUp(cw)
		if ww.Code != http.StatusBadRequest {
			t.Fatalf("bad payload %q: %d %s", bad, ww.Code, ww.Body.String())
		}
	}

	tp.verifyErr = nil
	c3, w3 := authTestContext(http.MethodPost, "/admin/api/auth/step-up", `{"code":"654321"}`)
	c3.Set("user_id", uint64(9))
	h.StepUp(c3)
	if w3.Code != http.StatusOK {
		t.Fatalf("valid code: %d %s", w3.Code, w3.Body.String())
	}
	// Extract the token from the JSON envelope without matching the whole body.
	start := strings.Index(w3.Body.String(), `"step_up_token":"`)
	if start < 0 {
		t.Fatalf("step_up_token missing: %s", w3.Body.String())
	}
	rest := w3.Body.String()[start+len(`"step_up_token":"`):]
	token := rest[:strings.Index(rest, `"`)]
	uid, exp, err := pkg.ParseStepUpToken(token)
	if err != nil || uid != 9 || time.Until(exp) < 9*time.Minute {
		t.Fatalf("step-up token invalid: uid=%d exp=%v err=%v", uid, exp, err)
	}
}

func TestSelfTotpEnrollmentAndPolicyGuards(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tp := &fakeTotpProvider{}
	h := NewAuthHandler(&fakeAuthService{}, nil).WithTotp(tp)

	c, w := authTestContext(http.MethodPost, "/admin/api/auth/totp/provision", `{}`)
	c.Set("user_id", uint64(9))
	h.ProvisionTotp(c)
	if w.Code != http.StatusOK || !tp.provisioned || !strings.Contains(w.Body.String(), "SECRET") {
		t.Fatalf("provision: %d %s", w.Code, w.Body.String())
	}

	// Short/invalid codes are rejected before touching the provider.
	for _, bad := range []string{`{"code":"12","secret":"S"}`, `{"code":"12ab56","secret":"S"}`, `{"code":"123456","secret":""}`} {
		cb, wb := authTestContext(http.MethodPost, "/admin/api/auth/totp/enable", bad)
		cb.Set("user_id", uint64(9))
		h.EnableTotp(cb)
		if wb.Code != http.StatusBadRequest {
			t.Fatalf("enable %q: %d %s", bad, wb.Code, wb.Body.String())
		}
	}
	ce, we := authTestContext(http.MethodPost, "/admin/api/auth/totp/enable", `{"code":"123456","secret":"SECRET"}`)
	ce.Set("user_id", uint64(9))
	h.EnableTotp(ce)
	if we.Code != http.StatusOK || tp.enabledCode != "123456" || !tp.enabled {
		t.Fatalf("enable: %d %s", we.Code, we.Body.String())
	}

	// Already enabled: provisioning again is refused.
	cp, wp := authTestContext(http.MethodPost, "/admin/api/auth/totp/provision", `{}`)
	cp.Set("user_id", uint64(9))
	h.ProvisionTotp(cp)
	if wp.Code != http.StatusUnprocessableEntity {
		t.Fatalf("provision while enabled: %d %s", wp.Code, wp.Body.String())
	}

	// Policy on: disabling is refused even with a valid code.
	h.WithSecurityPolicies(func() bool { return false }, func() bool { return true })
	tp.verifyErr = nil
	cd, wd := authTestContext(http.MethodDelete, "/admin/api/auth/totp", `{"code":"123456"}`)
	cd.Set("user_id", uint64(9))
	h.DisableTotp(cd)
	if wd.Code != http.StatusUnprocessableEntity || tp.disabled {
		t.Fatalf("policy on disable: %d %s", wd.Code, wd.Body.String())
	}

	// Policy off + wrong code: refused.
	h.WithSecurityPolicies(func() bool { return false }, func() bool { return false })
	tp.verifyErr = service.ErrTotpInvalid
	cd2, wd2 := authTestContext(http.MethodDelete, "/admin/api/auth/totp", `{"code":"123456"}`)
	cd2.Set("user_id", uint64(9))
	h.DisableTotp(cd2)
	if wd2.Code != http.StatusBadRequest || tp.disabled {
		t.Fatalf("wrong code disable: %d %s", wd2.Code, wd2.Body.String())
	}

	tp.verifyErr = nil
	cd3, wd3 := authTestContext(http.MethodDelete, "/admin/api/auth/totp", `{"code":"123456"}`)
	cd3.Set("user_id", uint64(9))
	h.DisableTotp(cd3)
	if wd3.Code != http.StatusOK || !tp.disabled {
		t.Fatalf("disable: %d %s", wd3.Code, wd3.Body.String())
	}
}

func TestOwnSessionEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fs := &fakeAdminSessions{list: []service.AdminSessionView{{ID: 3, Device: "Chrome", Current: true}}, revokeOthers: 2}
	h := NewAuthHandler(&fakeAuthService{}, nil).WithSessions(fs)

	c, w := authTestContext(http.MethodGet, "/admin/api/auth/sessions", "")
	c.Set("user_id", uint64(9))
	h.ListSessions(c)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"sessions"`) || !strings.Contains(w.Body.String(), "Chrome") {
		t.Fatalf("list sessions: %d %s", w.Code, w.Body.String())
	}

	cr, wr := authTestContext(http.MethodPost, "/admin/api/auth/sessions/revoke-others", `{}`)
	cr.Set("user_id", uint64(9))
	cr.Set("session_id", "sid-current")
	h.RevokeOtherSessions(cr)
	if wr.Code != http.StatusOK || !strings.Contains(wr.Body.String(), `"revoked":2`) {
		t.Fatalf("revoke others: %d %s", wr.Code, wr.Body.String())
	}

	fs.revokeErr = service.ErrAdminSessionCurrent
	c1, w1 := authTestContext(http.MethodDelete, "/admin/api/auth/sessions/3", "")
	c1.Set("user_id", uint64(9))
	c1.Params = gin.Params{{Key: "id", Value: "3"}}
	c1.Set("session_id", "sid-current")
	h.RevokeSession(c1)
	if w1.Code != http.StatusUnprocessableEntity {
		t.Fatalf("revoke current: %d %s", w1.Code, w1.Body.String())
	}

	fs.revokeErr = service.ErrAdminSessionNotFound
	c2, w2 := authTestContext(http.MethodDelete, "/admin/api/auth/sessions/99", "")
	c2.Set("user_id", uint64(9))
	c2.Params = gin.Params{{Key: "id", Value: "99"}}
	h.RevokeSession(c2)
	if w2.Code != http.StatusNotFound {
		t.Fatalf("revoke missing: %d %s", w2.Code, w2.Body.String())
	}

	fs.revokeErr = nil
	c3, w3 := authTestContext(http.MethodDelete, "/admin/api/auth/sessions/4", "")
	c3.Set("user_id", uint64(9))
	c3.Params = gin.Params{{Key: "id", Value: "4"}}
	h.RevokeSession(c3)
	if w3.Code != http.StatusOK || fs.revoked != 4 {
		t.Fatalf("revoke ok: %d %s revoked=%d", w3.Code, w3.Body.String(), fs.revoked)
	}

	fs.revokeErr = errors.New("boom")
	c4, w4 := authTestContext(http.MethodPost, "/admin/api/auth/sessions/revoke-others", `{}`)
	c4.Set("user_id", uint64(9))
	h.RevokeOtherSessions(c4)
	if w4.Code != http.StatusInternalServerError {
		t.Fatalf("revoke others failure: %d %s", w4.Code, w4.Body.String())
	}
}
