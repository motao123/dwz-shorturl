package middleware

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"github.com/gin-gonic/gin"
)

type fakeMemberSessionStore struct {
	active bool
	err    error
	calls  int
	gotSID string
	gotUID uint64
}

func (f *fakeMemberSessionStore) TouchSession(sessionID string, memberID uint64) (bool, error) {
	f.calls++
	f.gotSID, f.gotUID = sessionID, memberID
	return f.active, f.err
}

func runMemberAuth(t *testing.T, token string, member *model.Member, store *fakeMemberSessionStore) (int, bool, *gin.Context) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	setupTestConfig(t)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/member/api/me", nil)
	c.Request.Header.Set("X-Member-Token", token)
	getMember := func(uint64) (*model.Member, error) { return member, nil }
	var handler gin.HandlerFunc
	if store != nil {
		handler = MemberAuth(getMember, store)
	} else {
		handler = MemberAuth(getMember)
	}
	handler(c)
	return w.Code, c.IsAborted(), c
}

func TestMemberAuthSessionState(t *testing.T) {
	member := &model.Member{ID: 9, Username: "m", Status: 1, TokenVersion: 3}
	// Legacy helper: tokenVersion 3 + jti.
	tokenV3, err := pkg.GenerateMemberTokenWithSession(9, "m", 3, "sess-abc")
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := pkg.GenerateMemberTokenWithSession(9, "m", 3, "")
	if err != nil {
		t.Fatal(err)
	}
	wrongVersion, err := pkg.GenerateMemberTokenWithSession(9, "m", 2, "sess-abc")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		token      string
		member     *model.Member
		store      *fakeMemberSessionStore
		wantStatus int
		wantAbort  bool
	}{
		{"活跃会话放行", tokenV3, member, &fakeMemberSessionStore{active: true}, http.StatusOK, false},
		{"已吊销设备会话 401", tokenV3, member, &fakeMemberSessionStore{active: false}, http.StatusUnauthorized, true},
		{"会话存储故障 fail-closed 503", tokenV3, member, &fakeMemberSessionStore{err: errors.New("db down")}, http.StatusServiceUnavailable, true},
		{"带 jti 但未接入会话存储 401", tokenV3, member, nil, http.StatusUnauthorized, true},
		{"旧版无 jti 令牌不查会话仍可用", legacy, member, &fakeMemberSessionStore{active: false}, http.StatusOK, false},
		{"token_version 不匹配 401", wrongVersion, member, &fakeMemberSessionStore{active: true}, http.StatusUnauthorized, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, aborted, c := runMemberAuth(t, tc.token, tc.member, tc.store)
			if code != tc.wantStatus || aborted != tc.wantAbort {
				t.Fatalf("status=%d aborted=%v, want %d/%v", code, aborted, tc.wantStatus, tc.wantAbort)
			}
			if tc.store != nil && tc.name == "活跃会话放行" {
				if tc.store.gotSID != "sess-abc" || tc.store.gotUID != 9 {
					t.Fatalf("store got (%q,%d)", tc.store.gotSID, tc.store.gotUID)
				}
				if got := c.GetString("member_session_id"); got != "sess-abc" {
					t.Fatalf("context member_session_id = %q", got)
				}
			}
		})
	}
}

// The browser transport is the HttpOnly cookie set by PHP member.php: it alone
// (no X-Member-Token / Authorization header) must authenticate, and the cookie
// name is a cross-language contract with member.php (dwz_member_token).
func TestMemberAuthReadsHttpOnlyCookie(t *testing.T) {
	if MemberTokenCookie != "dwz_member_token" {
		t.Fatalf("MemberTokenCookie = %q, want dwz_member_token", MemberTokenCookie)
	}
	gin.SetMode(gin.TestMode)
	setupTestConfig(t)
	member := &model.Member{ID: 12, Username: "cookieuser", Status: 1, TokenVersion: 4}
	token, err := pkg.GenerateMemberTokenWithSession(12, "cookieuser", 4, "sess-cookie")
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/member/api/me", nil)
	c.Request.AddCookie(&http.Cookie{Name: MemberTokenCookie, Value: token})
	store := &fakeMemberSessionStore{active: true}
	MemberAuth(func(uint64) (*model.Member, error) { return member, nil }, store)(c)
	if w.Code != http.StatusOK || c.IsAborted() {
		t.Fatalf("cookie auth rejected: status=%d aborted=%v", w.Code, c.IsAborted())
	}
	if got := c.GetUint64("member_id"); got != 12 {
		t.Fatalf("materialized member_id = %d, want 12", got)
	}
	if store.gotSID != "sess-cookie" || store.gotUID != 12 {
		t.Fatalf("store got (%q,%d), want (sess-cookie,12)", store.gotSID, store.gotUID)
	}
}

// Clearing the cookie (logout / password change sends an empty value) or
// omitting it entirely must fail closed with 401 so no anonymous request can
// fall through to a member handler.
func TestMemberAuthRejectsMissingOrEmptyCookie(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupTestConfig(t)
	member := &model.Member{ID: 12, Username: "cookieuser", Status: 1, TokenVersion: 4}
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
	}{
		{"无 Cookie", nil},
		{"空 Cookie 值", &http.Cookie{Name: MemberTokenCookie, Value: ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/member/api/me", nil)
			if tc.cookie != nil {
				c.Request.AddCookie(tc.cookie)
			}
			MemberAuth(func(uint64) (*model.Member, error) { return member, nil }, &fakeMemberSessionStore{active: true})(c)
			if w.Code != http.StatusUnauthorized || !c.IsAborted() {
				t.Fatalf("status=%d aborted=%v, want 401/true", w.Code, c.IsAborted())
			}
		})
	}
}
