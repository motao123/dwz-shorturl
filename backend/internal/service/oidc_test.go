package service

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"

	"github.com/golang-jwt/jwt/v5"
)

// --- in-memory user repo / OIDC store fakes ---------------------------------

type oidcFakeUserRepo struct {
	repository.UserRepo
	mu     sync.Mutex
	users  map[uint64]*model.User
	roles  map[uint64][]model.Role
	nextID uint64
}

func newOIDCFakeUserRepo() *oidcFakeUserRepo {
	return &oidcFakeUserRepo{users: map[uint64]*model.User{}, roles: map[uint64][]model.Role{}, nextID: 1}
}

func (f *oidcFakeUserRepo) addUser(u *model.User, roleNames ...string) *model.User {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u.ID == 0 {
		u.ID = f.nextID
		f.nextID++
	}
	f.users[u.ID] = u
	for i, name := range roleNames {
		f.roles[u.ID] = append(f.roles[u.ID], model.Role{ID: uint64(i + 1), Name: name})
	}
	return u
}

func (f *oidcFakeUserRepo) FindByUsername(name string) (*model.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.users {
		if strings.EqualFold(u.Username, name) {
			return u, nil
		}
	}
	return nil, errors.New("not found")
}

func (f *oidcFakeUserRepo) FindByEmail(email string) (*model.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.users {
		if strings.EqualFold(u.Email, email) {
			return u, nil
		}
	}
	return nil, errors.New("not found")
}

func (f *oidcFakeUserRepo) FindByID(id uint64) (*model.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[id]; ok {
		return u, nil
	}
	return nil, errors.New("not found")
}

func (f *oidcFakeUserRepo) GetRoles(userID uint64) ([]model.Role, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.roles[userID], nil
}

func (f *oidcFakeUserRepo) UpdateLastLogin(id uint64, ip string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[id]; ok {
		u.LastLoginIP = ip
	}
	return nil
}

type oidcFakeStore struct {
	users     *oidcFakeUserRepo
	bindings  map[string]uint64
	linkCnt   int
	createCnt int
	lastRole  string
}

func newOIDCFakeStore(users *oidcFakeUserRepo) *oidcFakeStore {
	return &oidcFakeStore{users: users, bindings: map[string]uint64{}}
}

func oidcBindKey(issuer, subject string) string { return issuer + "|" + subject }

func (s *oidcFakeStore) FindByOIDC(issuer, subject string) (*model.User, error) {
	id, ok := s.bindings[oidcBindKey(issuer, subject)]
	if !ok {
		return nil, nil
	}
	return s.users.users[id], nil
}

func (s *oidcFakeStore) LinkOIDC(userID uint64, issuer, subject string) error {
	s.bindings[oidcBindKey(issuer, subject)] = userID
	s.linkCnt++
	if u, ok := s.users.users[userID]; ok {
		u.OIDCIssuer = issuer
		u.OIDCSubject = subject
	}
	return nil
}

func (s *oidcFakeStore) CreateWithRole(user *model.User, roleName string) error {
	user.ID = s.users.nextID
	s.users.nextID++
	s.users.users[user.ID] = user
	s.users.roles[user.ID] = []model.Role{{ID: 9, Name: roleName}}
	s.bindings[oidcBindKey(user.OIDCIssuer, user.OIDCSubject)] = user.ID
	s.createCnt++
	s.lastRole = roleName
	return nil
}

// --- mock IdP ----------------------------------------------------------------

type mockOIDP struct {
	srv          *httptest.Server
	key          *rsa.PrivateKey
	kid          string
	clientID     string
	clientSecret string

	mu         sync.Mutex
	verifier   string // expected code_verifier for any code
	nonce      string
	claims     map[string]interface{}
	expire     time.Time
	tokenCalls int
}

func newMockOIDP(t *testing.T) *mockOIDP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	m := &mockOIDP{
		key: key, kid: "k1", clientID: "dwz-console", clientSecret: "s3cret",
		claims: map[string]interface{}{
			"sub": "sub-001", "email": "sso@example.com", "email_verified": true,
			"name": "SSO 用户", "preferred_username": "ssouser",
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 m.srv.URL,
			"authorization_endpoint": m.srv.URL + "/authorize",
			"token_endpoint":         m.srv.URL + "/token",
			"jwks_uri":               m.srv.URL + "/jwks",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		kid := m.kid
		m.mu.Unlock()
		n := base64.RawURLEncoding.EncodeToString(m.key.N.Bytes())
		e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(m.key.E)).Bytes())
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"keys": []map[string]string{
				{"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256", "n": n, "e": e},
			},
		})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "form", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.tokenCalls++
		if r.PostForm.Get("grant_type") != "authorization_code" || r.PostForm.Get("code") != "good-code" {
			http.Error(w, "bad code", http.StatusBadRequest)
			return
		}
		if r.PostForm.Get("client_id") != m.clientID || r.PostForm.Get("client_secret") != m.clientSecret {
			http.Error(w, "bad client", http.StatusUnauthorized)
			return
		}
		if m.verifier != "" && r.PostForm.Get("code_verifier") != m.verifier {
			http.Error(w, "bad verifier", http.StatusBadRequest)
			return
		}
		now := time.Now()
		exp := m.expire
		if exp.IsZero() {
			exp = now.Add(10 * time.Minute)
		}
		claims := jwt.MapClaims{
			"iss": m.srv.URL, "aud": m.clientID, "iat": now.Unix(), "exp": exp.Unix(),
			"nonce": m.nonce,
		}
		for k, v := range m.claims {
			if v == nil {
				delete(claims, k)
			} else {
				claims[k] = v
			}
		}
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		tok.Header["kid"] = m.kid
		signed, err := tok.SignedString(m.key)
		if err != nil {
			http.Error(w, "sign", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"access_token": "at", "id_token": signed, "token_type": "Bearer", "expires_in": 3600,
		})
	})
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockOIDP) settings() OIDCSettings {
	return OIDCSettings{
		Enabled: true, Issuer: m.srv.URL, ClientID: m.clientID, ClientSecret: m.clientSecret,
		Scopes: "openid profile email", DisplayName: "测试 SSO", AutoCreate: true, DefaultRole: "viewer",
	}
}

// --- tests -------------------------------------------------------------------

func TestOIDCAuthorizeURLUsesPKCEAndDiscovery(t *testing.T) {
	idp := newMockOIDP(t)
	svc := NewOIDCService(idp.settings, nil, nil)
	authURL, err := svc.AuthorizeURL(context.Background(), "state-1", "nonce-1", "verifier-1", "https://s.example.com/admin/api/auth/oidc/callback")
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parse auth url: %v", err)
	}
	if !strings.HasPrefix(authURL, idp.srv.URL+"/authorize?") {
		t.Fatalf("unexpected endpoint: %s", authURL)
	}
	q := u.Query()
	want := map[string]string{
		"response_type": "code", "client_id": idp.clientID, "scope": "openid profile email",
		"state": "state-1", "nonce": "nonce-1", "redirect_uri": "https://s.example.com/admin/api/auth/oidc/callback",
		"code_challenge": PKCEChallenge("verifier-1"), "code_challenge_method": "S256",
	}
	for k, v := range want {
		if q.Get(k) != v {
			t.Errorf("query %s = %q, want %q", k, q.Get(k), v)
		}
	}

	disabled := NewOIDCService(func() OIDCSettings { return OIDCSettings{Enabled: false} }, nil, nil)
	if _, err := disabled.AuthorizeURL(context.Background(), "s", "n", "v", "u"); err == nil {
		t.Error("disabled service must refuse to build an authorize URL")
	}
}

func TestOIDCExchangeAndVerify(t *testing.T) {
	idp := newMockOIDP(t)
	idp.verifier = "verifier-1"
	idp.nonce = "nonce-1"
	users := newOIDCFakeUserRepo()
	store := newOIDCFakeStore(users)
	svc := NewOIDCService(idp.settings, users, store)

	ident, err := svc.ExchangeAndVerify(context.Background(), "good-code", "verifier-1", "https://s.example.com/cb", "nonce-1")
	if err != nil {
		t.Fatalf("ExchangeAndVerify: %v", err)
	}
	if ident.Subject != "sub-001" || ident.Email != "sso@example.com" || ident.Name != "SSO 用户" || ident.PreferredUsername != "ssouser" {
		t.Fatalf("unexpected identity: %+v", ident)
	}

	// Wrong nonce must fail.
	if _, err := svc.ExchangeAndVerify(context.Background(), "good-code", "verifier-1", "https://s.example.com/cb", "wrong-nonce"); err == nil {
		t.Error("nonce mismatch must be rejected")
	}
	// Wrong PKCE verifier: mock IdP rejects the token request.
	if _, err := svc.ExchangeAndVerify(context.Background(), "good-code", "wrong-verifier", "https://s.example.com/cb", "nonce-1"); err == nil {
		t.Error("PKCE verifier mismatch must be rejected")
	}
	// Wrong authorization code.
	if _, err := svc.ExchangeAndVerify(context.Background(), "bad-code", "verifier-1", "https://s.example.com/cb", "nonce-1"); err == nil {
		t.Error("bad code must be rejected")
	}

	// Expired ID token.
	idp.mu.Lock()
	idp.expire = time.Now().Add(-10 * time.Minute)
	idp.mu.Unlock()
	if _, err := svc.ExchangeAndVerify(context.Background(), "good-code", "verifier-1", "https://s.example.com/cb", "nonce-1"); err == nil {
		t.Error("expired id_token must be rejected")
	}
	idp.mu.Lock()
	idp.expire = time.Time{}
	idp.mu.Unlock()

	// Unverified email is refused.
	idp.mu.Lock()
	idp.claims["email_verified"] = false
	idp.mu.Unlock()
	if _, err := svc.ExchangeAndVerify(context.Background(), "good-code", "verifier-1", "https://s.example.com/cb", "nonce-1"); err == nil || !strings.Contains(err.Error(), "邮箱未通过验证") {
		t.Errorf("unverified email must be rejected, got %v", err)
	}
	idp.mu.Lock()
	idp.claims["email_verified"] = true
	idp.mu.Unlock()

	// Missing email claim is refused.
	idp.mu.Lock()
	idp.claims["email"] = nil
	idp.mu.Unlock()
	if _, err := svc.ExchangeAndVerify(context.Background(), "good-code", "verifier-1", "https://s.example.com/cb", "nonce-1"); err == nil || !strings.Contains(err.Error(), "邮箱") {
		t.Errorf("missing email must be rejected, got %v", err)
	}
}

func TestOIDCKeyRotationRefetchesJWKS(t *testing.T) {
	idp := newMockOIDP(t)
	idp.verifier = "verifier-1"
	idp.nonce = "nonce-1"
	users := newOIDCFakeUserRepo()
	svc := NewOIDCService(idp.settings, users, newOIDCFakeStore(users))

	// First call warms the JWKS cache with kid=k1.
	if _, err := svc.ExchangeAndVerify(context.Background(), "good-code", "verifier-1", "https://s.example.com/cb", "nonce-1"); err != nil {
		t.Fatalf("warmup failed: %v", err)
	}
	// Rotate the signing key: new key material and a new kid.
	newKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	idp.mu.Lock()
	idp.key = newKey
	idp.kid = "k2"
	idp.mu.Unlock()
	if _, err := svc.ExchangeAndVerify(context.Background(), "good-code", "verifier-1", "https://s.example.com/cb", "nonce-1"); err != nil {
		t.Fatalf("key rotation must trigger a JWKS refresh: %v", err)
	}
}

func TestOIDCLoginOrProvisionLifecycle(t *testing.T) {
	idp := newMockOIDP(t)
	users := newOIDCFakeUserRepo()
	store := newOIDCFakeStore(users)
	svc := NewOIDCService(idp.settings, users, store)
	ctx := context.Background()
	ident := &OIDCIdentity{Subject: "sub-001", Email: "sso@example.com", EmailVerified: true, Name: "SSO 用户", PreferredUsername: "ssouser"}

	// 1) First login provisions an account with the default role and mints tokens.
	res, created, err := svc.LoginOrProvision(ctx, ident, "203.0.113.9")
	if err != nil || !created {
		t.Fatalf("first login: created=%v err=%v", created, err)
	}
	if store.lastRole != "viewer" || store.createCnt != 1 {
		t.Errorf("expected viewer role provisioning, role=%q creates=%d", store.lastRole, store.createCnt)
	}
	if res.User.Username != "ssouser" || res.User.Email != "sso@example.com" || len(res.User.Roles) != 1 || res.User.Roles[0] != "viewer" {
		t.Errorf("unexpected user info: %+v", res.User)
	}
	if res.SessionID == "" || res.AccessToken == "" || res.RefreshToken == "" {
		t.Errorf("expected session id and token pair: %+v", res)
	}
	claims, perr := pkg.ParseToken(res.AccessToken)
	if perr != nil || claims.UserID != res.User.ID || claims.SessionID != res.SessionID {
		t.Errorf("access token invalid: claims=%+v err=%v", claims, perr)
	}
	// Provisioned accounts must not be usable with a password: the stored hash
	// is a bcrypt hash of a random secret, never an empty string.
	u := users.users[res.User.ID]
	if u.PasswordHash == "" || pkg.CheckPassword(u.PasswordHash, "") {
		t.Error("provisioned user must carry a non-empty random password hash")
	}
	if u.OIDCIssuer != idp.srv.URL || u.OIDCSubject != "sub-001" {
		t.Errorf("binding not persisted: %+v", u)
	}

	// 2) Second login reuses the bound account (no second provision).
	res2, created2, err := svc.LoginOrProvision(ctx, ident, "203.0.113.9")
	if err != nil || created2 {
		t.Fatalf("second login: created=%v err=%v", created2, err)
	}
	if res2.User.ID != res.User.ID || store.createCnt != 1 {
		t.Errorf("login must be idempotent: id1=%d id2=%d creates=%d", res.User.ID, res2.User.ID, store.createCnt)
	}

	// 3) An existing local account with the same email is linked, not duplicated.
	existing := users.addUser(&model.User{Username: "localadmin", Email: "boss@example.com", Status: 1, DisplayName: "老板"}, "admin")
	before := users.nextID
	res3, created3, err := svc.LoginOrProvision(ctx, &OIDCIdentity{Subject: "sub-boss", Email: "BOSS@example.com", EmailVerified: true}, "203.0.113.10")
	if err != nil || created3 {
		t.Fatalf("email link login: created=%v err=%v", created3, err)
	}
	if res3.User.ID != existing.ID || users.nextID != before || store.linkCnt != 1 {
		t.Errorf("existing account must be linked without creating: id=%d want=%d nextID=%d links=%d", res3.User.ID, existing.ID, users.nextID, store.linkCnt)
	}
	if res3.User.Roles[0] != "admin" {
		t.Errorf("linked account keeps its roles, got %v", res3.User.Roles)
	}

	// 4) An email bound to a different external identity is refused.
	if _, _, err := svc.LoginOrProvision(ctx, &OIDCIdentity{Subject: "sub-attacker", Email: "boss@example.com", EmailVerified: true}, "203.0.113.11"); err == nil || !strings.Contains(err.Error(), "已绑定其他") {
		t.Errorf("conflicting binding must be refused, got %v", err)
	}

	// 5) Domain allow-list.
	restricted := NewOIDCService(func() OIDCSettings {
		st := idp.settings()
		st.AllowedDomains = []string{"corp.example.com"}
		return st
	}, users, store)
	if _, _, err := restricted.LoginOrProvision(ctx, &OIDCIdentity{Subject: "sub-x", Email: "x@other.com", EmailVerified: true}, "203.0.113.12"); err == nil || !strings.Contains(err.Error(), "域名") {
		t.Errorf("domain outside allow-list must be refused, got %v", err)
	}

	// 6) Auto-create disabled refuses unknown emails.
	noAuto := NewOIDCService(func() OIDCSettings {
		st := idp.settings()
		st.AutoCreate = false
		return st
	}, users, store)
	if _, _, err := noAuto.LoginOrProvision(ctx, &OIDCIdentity{Subject: "sub-new", Email: "new@example.com", EmailVerified: true}, "203.0.113.13"); err == nil || !strings.Contains(err.Error(), "未开启") {
		t.Errorf("auto-create disabled must refuse new users, got %v", err)
	}

	// 7) Disabled accounts cannot sign in via OIDC.
	user := users.addUser(&model.User{Username: "frozen", Email: "frozen@example.com", Status: 0, OIDCIssuer: idp.srv.URL, OIDCSubject: "sub-frozen"}, "viewer")
	store.bindings[oidcBindKey(idp.srv.URL, "sub-frozen")] = user.ID
	if _, _, err := svc.LoginOrProvision(ctx, &OIDCIdentity{Subject: "sub-frozen", Email: "frozen@example.com", EmailVerified: true}, "203.0.113.14"); !errors.Is(err, ErrUserDisabled) {
		t.Errorf("disabled user must be refused, got %v", err)
	}

	// 8) Disabled service refuses everything.
	off := NewOIDCService(func() OIDCSettings { return OIDCSettings{Enabled: false} }, users, store)
	if _, _, err := off.LoginOrProvision(ctx, ident, "203.0.113.15"); err == nil {
		t.Error("disabled service must refuse login")
	}
}

func TestOIDCUsernameCollisionSuffix(t *testing.T) {
	idp := newMockOIDP(t)
	users := newOIDCFakeUserRepo()
	users.addUser(&model.User{Username: "ssouser", Email: "taken@example.com", Status: 1})
	store := newOIDCFakeStore(users)
	svc := NewOIDCService(idp.settings, users, store)
	res, created, err := svc.LoginOrProvision(context.Background(), &OIDCIdentity{
		Subject: "sub-2", Email: "another@example.com", EmailVerified: true, PreferredUsername: "ssouser",
	}, "203.0.113.16")
	if err != nil || !created {
		t.Fatalf("login: %v created=%v", err, created)
	}
	if res.User.Username == "ssouser" || !strings.HasPrefix(res.User.Username, "ssouser-") {
		t.Errorf("colliding username must get a suffix, got %q", res.User.Username)
	}
}
