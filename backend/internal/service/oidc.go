package service

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// OIDC / SSO admin sign-in (v1.17).
//
// Flow (Authorization Code + PKCE S256):
//   1. GET /admin/api/auth/oidc/login    → state/nonce/code_verifier are sealed
//      into an HttpOnly cookie and the browser is sent to the IdP.
//   2. GET /admin/api/auth/oidc/callback → state is verified against the cookie,
//      the code is exchanged (client_secret_post when a secret is configured,
//      PKCE always), the ID token is verified against the discovered JWKS
//      (issuer / audience / expiry / nonce), and the external identity is
//      mapped to a local admin account:
//        - (issuer, subject) already bound  → that account;
//        - email matches an existing user   → bind it (refuse if it is already
//          bound to a different external identity);
//        - otherwise, when security.oidc_auto_create is on, create an account
//          with security.oidc_default_role; otherwise refuse.
//   3. The callback handler records the login session and issues the same
//      HttpOnly admin cookies as the password login.
//
// Everything is stateless across instances: discovery/JWKS are cached in
// memory, the login state lives in a signed cookie, and the account binding is
// persisted in users.oidc_issuer / users.oidc_subject.

// OIDCSettings is the resolved OIDC configuration (see RuntimeConfig.OIDCSettings).
type OIDCSettings struct {
	Enabled        bool
	Issuer         string
	ClientID       string
	ClientSecret   string
	Scopes         string
	DisplayName    string
	AutoCreate     bool
	DefaultRole    string
	AllowedDomains []string
}

// OIDCIdentity is the verified identity extracted from a validated ID token.
type OIDCIdentity struct {
	Subject           string
	Email             string
	EmailVerified     bool
	Name              string
	PreferredUsername string
}

type oidcDiscovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

type oidcTokenResponse struct {
	AccessToken string `json:"access_token"`
	IDToken     string `json:"id_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
}

// OIDCService is the protocol + account-mapping layer used by the OIDC handler.
type OIDCService interface {
	Settings() OIDCSettings
	// AuthorizeURL builds the IdP authorization endpoint URL for the PKCE flow.
	AuthorizeURL(ctx context.Context, state, nonce, verifier, redirectURI string) (string, error)
	// ExchangeAndVerify redeems the authorization code and validates the ID token
	// (signature via JWKS, issuer, audience, expiry, nonce).
	ExchangeAndVerify(ctx context.Context, code, verifier, redirectURI, nonce string) (*OIDCIdentity, error)
	// LoginOrProvision maps the verified identity to a local admin account and
	// mints an access/refresh token pair. The boolean reports whether a new
	// account was provisioned.
	LoginOrProvision(ctx context.Context, ident *OIDCIdentity, ip string) (*LoginResult, bool, error)
}

type cachedDiscovery struct {
	doc     oidcDiscovery
	expires time.Time
}

type jwkKeySet struct {
	keys   map[string]crypto.PublicKey
	single crypto.PublicKey
}

type cachedJWKS struct {
	set     *jwkKeySet
	expires time.Time
}

const (
	oidcCacheTTL      = 10 * time.Minute
	oidcClockLeeway   = 60 * time.Second
	oidcDefaultExpiry = 7200
)

var errOIDCUnknownKey = errors.New("oidc jwks: unknown signing key")

type oidcService struct {
	settingsFn func() OIDCSettings
	users      repository.UserRepo
	oidcUsers  repository.OIDCUserStore
	client     *http.Client
	now        func() time.Time

	mu        sync.Mutex
	discovery map[string]cachedDiscovery
	jwks      map[string]cachedJWKS
}

// NewOIDCService builds the OIDC service. settingsFn is evaluated per call so
// config changes in the admin console take effect on the next login attempt.
func NewOIDCService(settingsFn func() OIDCSettings, users repository.UserRepo, oidcUsers repository.OIDCUserStore) *oidcService {
	return &oidcService{
		settingsFn: settingsFn,
		users:      users,
		oidcUsers:  oidcUsers,
		client:     &http.Client{Timeout: 10 * time.Second},
		now:        time.Now,
		discovery:  map[string]cachedDiscovery{},
		jwks:       map[string]cachedJWKS{},
	}
}

// WithHTTPClient overrides the HTTP client (tests point it at an httptest IdP).
func (s *oidcService) WithHTTPClient(c *http.Client) *oidcService {
	if c != nil {
		s.client = c
	}
	return s
}

// WithClock overrides the clock used for cache expiry and token time checks.
func (s *oidcService) WithClock(now func() time.Time) *oidcService {
	if now != nil {
		s.now = now
	}
	return s
}

func (s *oidcService) Settings() OIDCSettings {
	if s == nil || s.settingsFn == nil {
		return OIDCSettings{}
	}
	return s.settingsFn()
}

func (s *oidcService) issuerKey(issuer string) string {
	return strings.TrimRight(strings.TrimSpace(issuer), "/")
}

func (s *oidcService) fetchJSON(ctx context.Context, method, target string, form url.Values, dst interface{}) error {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("oidc endpoint %s returned HTTP %d", target, resp.StatusCode)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("oidc endpoint %s returned invalid JSON: %w", target, err)
	}
	return nil
}

func (s *oidcService) discover(ctx context.Context, issuer string) (*oidcDiscovery, error) {
	key := s.issuerKey(issuer)
	if key == "" {
		return nil, errors.New("未配置 OIDC Issuer")
	}
	now := s.now()
	s.mu.Lock()
	if c, ok := s.discovery[key]; ok && now.Before(c.expires) {
		doc := c.doc
		s.mu.Unlock()
		return &doc, nil
	}
	s.mu.Unlock()

	var doc oidcDiscovery
	endpoint := key + "/.well-known/openid-configuration"
	if err := s.fetchJSON(ctx, http.MethodGet, endpoint, nil, &doc); err != nil {
		return nil, fmt.Errorf("读取 OIDC 发现文档失败：%w", err)
	}
	if doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" || doc.JWKSURI == "" {
		return nil, errors.New("OIDC 发现文档缺少 authorization_endpoint / token_endpoint / jwks_uri")
	}
	// Validate every URL points at http(s) so a malicious discovery document
	// cannot make the server fetch file:// or similar schemes.
	for _, u := range []string{doc.AuthorizationEndpoint, doc.TokenEndpoint, doc.JWKSURI} {
		parsed, perr := url.Parse(u)
		if perr != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, errors.New("OIDC 发现文档包含非法端点地址")
		}
	}
	s.mu.Lock()
	s.discovery[key] = cachedDiscovery{doc: doc, expires: now.Add(oidcCacheTTL)}
	s.mu.Unlock()
	return &doc, nil
}

func parseJWKS(raw []byte) (*jwkKeySet, error) {
	var doc struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			Use string `json:"use"`
			N   string `json:"n"`
			E   string `json:"e"`
			Crv string `json:"crv"`
			X   string `json:"x"`
			Y   string `json:"y"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	set := &jwkKeySet{keys: map[string]crypto.PublicKey{}}
	for _, k := range doc.Keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		var pub crypto.PublicKey
		switch k.Kty {
		case "RSA":
			nb, err1 := base64.RawURLEncoding.DecodeString(k.N)
			eb, err2 := base64.RawURLEncoding.DecodeString(k.E)
			if err1 != nil || err2 != nil || len(nb) == 0 || len(eb) == 0 {
				continue
			}
			e := 0
			for _, b := range eb {
				e = e<<8 | int(b)
			}
			if e < 3 {
				continue
			}
			pub = &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: e}
		case "EC":
			var curve elliptic.Curve
			switch k.Crv {
			case "P-256":
				curve = elliptic.P256()
			case "P-384":
				curve = elliptic.P384()
			case "P-521":
				curve = elliptic.P521()
			default:
				continue
			}
			xb, err1 := base64.RawURLEncoding.DecodeString(k.X)
			yb, err2 := base64.RawURLEncoding.DecodeString(k.Y)
			if err1 != nil || err2 != nil {
				continue
			}
			coordLen := (curve.Params().BitSize + 7) / 8
			if len(xb) != coordLen || len(yb) != coordLen {
				continue
			}
			point := make([]byte, 1+2*coordLen)
			point[0] = 0x04 // SEC 1 uncompressed point
			copy(point[1:1+coordLen], xb)
			copy(point[1+coordLen:], yb)
			ecKey, err := ecdsa.ParseUncompressedPublicKey(curve, point)
			if err != nil {
				continue
			}
			pub = ecKey
		default:
			continue
		}
		if k.Kid != "" {
			set.keys[k.Kid] = pub
		} else {
			set.single = pub
		}
	}
	if len(set.keys) == 0 && set.single == nil {
		return nil, errors.New("OIDC JWKS 中没有可用的签名公钥")
	}
	return set, nil
}

func (s *oidcService) getJWKS(ctx context.Context, issuer string, forceRefresh bool) (*jwkKeySet, error) {
	doc, err := s.discover(ctx, issuer)
	if err != nil {
		return nil, err
	}
	now := s.now()
	key := doc.JWKSURI
	if !forceRefresh {
		s.mu.Lock()
		if c, ok := s.jwks[key]; ok && now.Before(c.expires) {
			set := c.set
			s.mu.Unlock()
			return set, nil
		}
		s.mu.Unlock()
	}
	var raw json.RawMessage
	if err := s.fetchJSON(ctx, http.MethodGet, doc.JWKSURI, nil, &raw); err != nil {
		return nil, fmt.Errorf("读取 OIDC JWKS 失败：%w", err)
	}
	set, err := parseJWKS(raw)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.jwks[key] = cachedJWKS{set: set, expires: now.Add(oidcCacheTTL)}
	s.mu.Unlock()
	return set, nil
}

// PKCEChallenge returns BASE64URL(SHA256(verifier)) as required by RFC 7636 S256.
func PKCEChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (s *oidcService) AuthorizeURL(ctx context.Context, state, nonce, verifier, redirectURI string) (string, error) {
	st := s.Settings()
	if !st.Enabled {
		return "", errors.New("企业单点登录未启用")
	}
	doc, err := s.discover(ctx, st.Issuer)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(doc.AuthorizationEndpoint)
	if err != nil {
		return "", errors.New("OIDC authorization_endpoint 无效")
	}
	scopes := st.Scopes
	if scopes == "" {
		scopes = defaultOIDCScopes
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", st.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", scopes)
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", PKCEChallenge(verifier))
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (s *oidcService) ExchangeAndVerify(ctx context.Context, code, verifier, redirectURI, nonce string) (*OIDCIdentity, error) {
	st := s.Settings()
	if !st.Enabled {
		return nil, errors.New("企业单点登录未启用")
	}
	doc, err := s.discover(ctx, st.Issuer)
	if err != nil {
		return nil, err
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", st.ClientID)
	if verifier != "" {
		form.Set("code_verifier", verifier)
	}
	if st.ClientSecret != "" {
		form.Set("client_secret", st.ClientSecret)
	}
	var tok oidcTokenResponse
	if err := s.fetchJSON(ctx, http.MethodPost, doc.TokenEndpoint, form, &tok); err != nil {
		return nil, fmt.Errorf("换取 OIDC 令牌失败：%w", err)
	}
	if tok.IDToken == "" {
		return nil, errors.New("OIDC 令牌响应缺少 id_token（请确认 scope 包含 openid）")
	}
	return s.verifyIDToken(ctx, st, doc, tok.IDToken, nonce)
}

func claimString(claims jwt.MapClaims, key string) string {
	v, ok := claims[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case float64:
		return fmt.Sprintf("%.0f", t)
	}
	return ""
}

func claimBool(claims jwt.MapClaims, key string, fallback bool) bool {
	v, ok := claims[key]
	if !ok || v == nil {
		return fallback
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return strings.EqualFold(t, "true") || t == "1"
	case float64:
		return t != 0
	}
	return fallback
}

func (s *oidcService) verifyIDToken(ctx context.Context, st OIDCSettings, doc *oidcDiscovery, raw, nonce string) (*OIDCIdentity, error) {
	expectedIssuer := strings.TrimSpace(doc.Issuer)
	if expectedIssuer == "" {
		expectedIssuer = s.issuerKey(st.Issuer)
	}

	parse := func(forceRefresh bool) (*jwt.Token, error) {
		return jwt.Parse(raw, func(t *jwt.Token) (interface{}, error) {
			if _, ok := t.Method.(*jwt.SigningMethodRSA); !ok {
				if _, ok := t.Method.(*jwt.SigningMethodECDSA); !ok {
					return nil, fmt.Errorf("不支持的 ID Token 签名算法：%s", t.Method.Alg())
				}
			}
			set, kerr := s.getJWKS(ctx, st.Issuer, forceRefresh)
			if kerr != nil {
				return nil, kerr
			}
			kid, _ := t.Header["kid"].(string)
			if kid != "" {
				if pub, ok := set.keys[kid]; ok {
					return pub, nil
				}
				return nil, errOIDCUnknownKey
			}
			if set.single != nil {
				return set.single, nil
			}
			if len(set.keys) == 1 {
				for _, pub := range set.keys {
					return pub, nil
				}
			}
			return nil, errOIDCUnknownKey
		},
			jwt.WithValidMethods([]string{"RS256", "RS384", "RS512", "PS256", "ES256", "ES384", "ES512"}),
			jwt.WithIssuer(expectedIssuer),
			jwt.WithAudience(st.ClientID),
			jwt.WithTimeFunc(s.now),
			jwt.WithLeeway(oidcClockLeeway),
		)
	}

	token, err := parse(false)
	if err != nil && errors.Is(err, errOIDCUnknownKey) {
		// Key rotation: refetch JWKS once before giving up.
		token, err = parse(true)
	}
	if err != nil {
		return nil, fmt.Errorf("ID Token 校验失败：%w", err)
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, errors.New("ID Token 载荷格式无效")
	}
	sub := strings.TrimSpace(claimString(claims, "sub"))
	if sub == "" {
		return nil, errors.New("ID Token 缺少 sub 声明")
	}
	if nonce != "" {
		gotNonce := claimString(claims, "nonce")
		if subtle.ConstantTimeCompare([]byte(gotNonce), []byte(nonce)) != 1 {
			return nil, errors.New("ID Token nonce 不匹配，请重新登录")
		}
	}
	email := strings.ToLower(strings.TrimSpace(claimString(claims, "email")))
	if email == "" || !strings.Contains(email, "@") {
		return nil, errors.New("IdP 未返回邮箱地址（请确认 scope 包含 email）")
	}
	if !claimBool(claims, "email_verified", true) {
		return nil, errors.New("IdP 返回的邮箱未通过验证，无法用于单点登录")
	}
	return &OIDCIdentity{
		Subject:           sub,
		Email:             email,
		EmailVerified:     true,
		Name:              strings.TrimSpace(claimString(claims, "name")),
		PreferredUsername: strings.TrimSpace(claimString(claims, "preferred_username")),
	}, nil
}

func sanitizeOIDCUsername(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), "._-")
	if len(out) > 24 {
		out = out[:24]
	}
	if len(out) < 2 {
		return ""
	}
	return out
}

func (s *oidcService) uniqueUsername(ident *OIDCIdentity) string {
	base := sanitizeOIDCUsername(ident.PreferredUsername)
	if base == "" {
		parts := strings.Split(ident.Email, "@")
		base = sanitizeOIDCUsername(parts[0])
	}
	if base == "" {
		base = "oidc-user"
	}
	for i := 0; i < 20; i++ {
		name := base
		if i > 0 {
			name = fmt.Sprintf("%s-%d", base, i+1)
		}
		if u, err := s.users.FindByUsername(name); err != nil || u == nil {
			return name
		}
	}
	return base + "-" + strings.ToLower(uuid.NewString()[:6])
}

// LoginOrProvision maps a verified OIDC identity to a local admin account and
// returns a token pair (same shape as the password login path).
func (s *oidcService) LoginOrProvision(ctx context.Context, ident *OIDCIdentity, ip string) (*LoginResult, bool, error) {
	st := s.Settings()
	if !st.Enabled {
		return nil, false, errors.New("企业单点登录未启用")
	}
	if ident == nil {
		return nil, false, errors.New("单点登录身份为空")
	}
	email := strings.ToLower(strings.TrimSpace(ident.Email))
	at := strings.LastIndex(email, "@")
	if at <= 0 || at == len(email)-1 {
		return nil, false, errors.New("IdP 未返回有效邮箱地址")
	}
	if len(st.AllowedDomains) > 0 {
		domain := email[at+1:]
		allowed := false
		for _, d := range st.AllowedDomains {
			if strings.EqualFold(strings.TrimSpace(d), domain) {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, false, errors.New("该邮箱域名不在允许的单点登录范围内")
		}
	}
	issuer := s.issuerKey(st.Issuer)
	subject := strings.TrimSpace(ident.Subject)
	if subject == "" {
		return nil, false, errors.New("单点登录身份缺少 subject")
	}

	user, err := s.oidcUsers.FindByOIDC(issuer, subject)
	if err != nil {
		return nil, false, err
	}
	created := false
	if user == nil {
		existing, ferr := s.users.FindByEmail(email)
		if ferr == nil && existing != nil {
			if existing.OIDCSubject != "" && (existing.OIDCIssuer != issuer || existing.OIDCSubject != subject) {
				return nil, false, errors.New("该邮箱已绑定其他单点登录身份，请联系管理员处理")
			}
			if existing.Status != 1 {
				return nil, false, ErrUserDisabled
			}
			if existing.OIDCSubject == "" {
				if lerr := s.oidcUsers.LinkOIDC(existing.ID, issuer, subject); lerr != nil {
					return nil, false, lerr
				}
				existing.OIDCIssuer = issuer
				existing.OIDCSubject = subject
			}
			user = existing
		} else {
			if !st.AutoCreate {
				return nil, false, errors.New("该邮箱尚未创建管理员账号，且站点未开启 SSO 自动建号，请联系管理员")
			}
			display := strings.TrimSpace(ident.Name)
			if display == "" {
				display = strings.TrimSpace(ident.PreferredUsername)
			}
			if display == "" {
				display = email[:at]
			}
			if utf8.RuneCountInString(display) > 64 {
				display = string([]rune(display)[:64])
			}
			hash, herr := pkg.HashPassword(uuid.NewString())
			if herr != nil {
				return nil, false, herr
			}
			roleName := strings.TrimSpace(st.DefaultRole)
			if roleName == "" {
				roleName = defaultOIDCDefaultRole
			}
			newUser := &model.User{
				Username:     s.uniqueUsername(ident),
				Email:        email,
				PasswordHash: hash,
				DisplayName:  display,
				Status:       1,
				OIDCIssuer:   issuer,
				OIDCSubject:  subject,
			}
			if cerr := s.oidcUsers.CreateWithRole(newUser, roleName); cerr != nil {
				return nil, false, cerr
			}
			user = newUser
			created = true
		}
	}
	if user.Status != 1 {
		return nil, false, ErrUserDisabled
	}
	roles, err := s.users.GetRoles(user.ID)
	if err != nil {
		return nil, false, err
	}
	roleNames := make([]string, 0, len(roles))
	for _, r := range roles {
		roleNames = append(roleNames, r.Name)
	}
	sid := uuid.NewString()
	accessToken, refreshToken, err := pkg.GenerateTokensWithSession(user.ID, user.Username, roleNames, sid)
	if err != nil {
		return nil, false, err
	}
	_ = s.users.UpdateLastLogin(user.ID, ip)
	return &LoginResult{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresIn:    oidcDefaultExpiry,
		User:         buildUserInfo(user, roleNames),
		SessionID:    sid,
	}, created, nil
}
