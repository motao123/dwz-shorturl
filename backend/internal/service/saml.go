package service

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"encoding/xml"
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

	"github.com/crewjam/saml"
	"github.com/crewjam/saml/samlsp"
	"github.com/google/uuid"
)

// SAML 2.0 SSO admin sign-in (v1.21).
//
// Flow (HTTP-Redirect or HTTP-POST AuthnRequest, HTTP-POST Response):
//   1. GET /admin/api/auth/saml/login    → an AuthnRequest is generated (its ID
//      plus RelayState and post-login redirect are sealed into an HttpOnly cookie).
//      With the HTTP-Redirect binding the browser is 302-redirected to the IdP
//      SSO endpoint; when the IdP metadata only advertises HTTP-POST the handler
//      serves a nonce-protected auto-submitting form page instead.
//   2. POST /admin/api/auth/saml/acs     → RelayState is checked against the
//      cookie, the signed assertion is verified by crewjam/saml (IdP certificate
//      from metadata, audience, time conditions, InResponseTo), and the external
//      identity is mapped to a local admin account exactly like OIDC:
//        - (issuer, subject) already bound  → that account;
//        - email matches an existing user   → bind it (refuse if already bound to
//          a different identity);
//        - otherwise, when security.saml_auto_create is on, create an account
//          with security.saml_default_role; otherwise refuse.
//   3. The ACS handler records the login session and issues the same HttpOnly
//      admin cookies as the password / OIDC login paths.

// SAMLSettings is the resolved SAML configuration (see RuntimeConfig.SAMLSettings).
type SAMLSettings struct {
	Enabled        bool
	IDPMetadataURL string
	IDPMetadataXML string
	SPEntityID     string
	DisplayName    string
	AutoCreate     bool
	DefaultRole    string
	AllowedDomains []string
	AttrEmail      string
	AttrName       string
}

// SAMLIdentity is the verified identity extracted from a validated assertion.
type SAMLIdentity struct {
	Issuer  string
	Subject string
	Email   string
	Name    string
}

// SAMLAuthRequest is the result of building an AuthnRequest.
//
// Exactly one delivery mode is populated:
//   - HTTP-Redirect binding (preferred): RedirectURL carries the signed
//     AuthnRequest as query parameters and the browser is 302-redirected;
//   - HTTP-POST binding (fallback for IdPs whose metadata only advertises a
//     POST SingleSignOnService): PostFormURL + SAMLRequest + RelayState are
//     rendered by the handler as an auto-submitting HTML form.
type SAMLAuthRequest struct {
	RequestID   string
	RedirectURL string
	PostFormURL string
	SAMLRequest string
	RelayState  string
}

// SAMLService is the protocol + account-mapping layer used by the SAML handler.
type SAMLService interface {
	Settings() SAMLSettings
	// BuildAuthRequest creates a signed/authn request bound to relayState and
	// returns the IdP redirect URL + request ID (stored in the state cookie).
	BuildAuthRequest(ctx context.Context, baseURL, relayState string) (*SAMLAuthRequest, error)
	// ParseResponse validates the POST-back SAMLResponse (signature via IdP
	// metadata certificate, audience, conditions, InResponseTo) and extracts the
	// identity attributes.
	ParseResponse(ctx context.Context, baseURL string, r *http.Request, possibleRequestIDs []string) (*SAMLIdentity, error)
	// Metadata renders this SP's EntityDescriptor so the IdP can be configured
	// with the ACS URL and certificate.
	Metadata(ctx context.Context, baseURL string) ([]byte, error)
	// LoginOrProvision maps the verified identity to a local admin account and
	// mints an access/refresh token pair (same shape as password login).
	LoginOrProvision(ctx context.Context, ident *SAMLIdentity, ip string) (*LoginResult, bool, error)
}

type cachedIDPMetadata struct {
	meta    *saml.EntityDescriptor
	expires time.Time
}

type samlService struct {
	settingsFn func() SAMLSettings
	users      repository.UserRepo
	samlUsers  repository.SAMLUserStore
	keyStore   repository.SAMLKeyStore
	client     *http.Client
	now        func() time.Time

	mu        sync.Mutex
	idpCache  map[string]cachedIDPMetadata
	spKey     *rsa.PrivateKey
	spCert    *x509.Certificate
	keyLoaded bool
}

const (
	samlMetadataCacheTTL = 10 * time.Minute
	samlClockLeeway      = 60 * time.Second
	samlDefaultExpiry    = 7200
	samlMetadataMaxBytes = 2 << 20
)

// NewSAMLService builds the SAML service. settingsFn is evaluated per call so
// config changes in the admin console take effect on the next login attempt.
func NewSAMLService(settingsFn func() SAMLSettings, users repository.UserRepo, samlUsers repository.SAMLUserStore, keyStore repository.SAMLKeyStore) *samlService {
	return &samlService{
		settingsFn: settingsFn,
		users:      users,
		samlUsers:  samlUsers,
		keyStore:   keyStore,
		client:     &http.Client{Timeout: 10 * time.Second},
		now:        time.Now,
		idpCache:   map[string]cachedIDPMetadata{},
	}
}

// WithHTTPClient overrides the HTTP client used to fetch IdP metadata (tests).
func (s *samlService) WithHTTPClient(c *http.Client) *samlService {
	if c != nil {
		s.client = c
	}
	return s
}

// WithClock overrides the clock used for cache expiry (tests).
func (s *samlService) WithClock(now func() time.Time) *samlService {
	if now != nil {
		s.now = now
	}
	return s
}

func (s *samlService) Settings() SAMLSettings {
	if s == nil || s.settingsFn == nil {
		return SAMLSettings{}
	}
	return s.settingsFn()
}

// generateSAMLSPKeyPair creates a 2048-bit RSA key and a 10-year self-signed
// certificate for the Service Provider. IdPs validate signatures/certificates
// presented in SP metadata against this certificate.
func generateSAMLSPKeyPair() (*model.SamlSPKey, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "DWZ ShortURL SAML SP", Organization: []string{"DWZ ShortURL"}},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return &model.SamlSPKey{KeyPEM: string(keyPEM), CertPEM: string(certPEM)}, nil
}

func parseSAMLSPKeyPair(keyPEM, certPEM string) (*rsa.PrivateKey, *x509.Certificate, error) {
	keyBlock, _ := pem.Decode([]byte(keyPEM))
	if keyBlock == nil {
		return nil, nil, errors.New("SAML SP 私钥不是合法 PEM")
	}
	var key *rsa.PrivateKey
	if parsed, err := x509.ParsePKCS1PrivateKey(keyBlock.Bytes); err == nil {
		key = parsed
	} else if parsedAny, err2 := x509.ParsePKCS8PrivateKey(keyBlock.Bytes); err2 == nil {
		rsaKey, ok := parsedAny.(*rsa.PrivateKey)
		if !ok {
			return nil, nil, errors.New("SAML SP 私钥不是 RSA 密钥")
		}
		key = rsaKey
	} else {
		return nil, nil, fmt.Errorf("解析 SAML SP 私钥失败：%v", err)
	}
	certBlock, _ := pem.Decode([]byte(certPEM))
	if certBlock == nil {
		return nil, nil, errors.New("SAML SP 证书不是合法 PEM")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("解析 SAML SP 证书失败：%w", err)
	}
	return key, cert, nil
}

// loadSPKey loads the persisted SP keypair (or generates one when no key store
// is wired, e.g. unit tests) and caches the parsed form in memory.
func (s *samlService) loadSPKey() (*rsa.PrivateKey, *x509.Certificate, error) {
	s.mu.Lock()
	if s.keyLoaded && s.spKey != nil && s.spCert != nil {
		key, cert := s.spKey, s.spCert
		s.mu.Unlock()
		return key, cert, nil
	}
	s.mu.Unlock()

	var stored *model.SamlSPKey
	if s.keyStore != nil {
		k, err := s.keyStore.GetOrCreateSPKey(generateSAMLSPKeyPair)
		if err != nil {
			return nil, nil, err
		}
		stored = k
	} else {
		k, err := generateSAMLSPKeyPair()
		if err != nil {
			return nil, nil, err
		}
		stored = k
	}
	key, cert, err := parseSAMLSPKeyPair(stored.KeyPEM, stored.CertPEM)
	if err != nil {
		return nil, nil, err
	}

	s.mu.Lock()
	s.spKey, s.spCert, s.keyLoaded = key, cert, true
	s.mu.Unlock()
	return key, cert, nil
}

// idpMetadata returns the parsed IdP EntityDescriptor, caching metadata fetched
// over HTTP for 10 minutes. Inline XML is parsed on every change (cache keyed
// by content) so config edits apply immediately.
func (s *samlService) idpMetadata(ctx context.Context) (*saml.EntityDescriptor, error) {
	st := s.Settings()
	rawURL := strings.TrimSpace(st.IDPMetadataURL)
	inline := strings.TrimSpace(st.IDPMetadataXML)
	if rawURL == "" && inline == "" {
		return nil, errors.New("未配置 SAML IdP 元数据地址或 XML")
	}
	cacheKey := rawURL
	if rawURL == "" {
		// Cache inline metadata by the hash of the full XML so editing any byte in
		// the configured metadata takes effect on the next login attempt.
		sum := sha256.Sum256([]byte(inline))
		cacheKey = "inline:" + hex.EncodeToString(sum[:])
	}
	now := s.now()
	s.mu.Lock()
	if cached, ok := s.idpCache[cacheKey]; ok && now.Before(cached.expires) {
		meta := cached.meta
		s.mu.Unlock()
		return meta, nil
	}
	s.mu.Unlock()

	var data []byte
	if rawURL != "" {
		parsed, err := url.Parse(rawURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, errors.New("SAML IdP 元数据地址必须是 http(s) URL")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/samlmetadata+xml, application/xml, text/xml, */*")
		client := s.client
		if client == nil {
			client = &http.Client{Timeout: 10 * time.Second}
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("读取 SAML IdP 元数据失败：%w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("读取 SAML IdP 元数据失败：HTTP %d", resp.StatusCode)
		}
		data, err = io.ReadAll(io.LimitReader(resp.Body, samlMetadataMaxBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > samlMetadataMaxBytes {
			return nil, errors.New("SAML IdP 元数据超过 2MB 上限")
		}
	} else {
		data = []byte(inline)
	}
	meta, err := samlsp.ParseMetadata(data)
	if err != nil {
		return nil, fmt.Errorf("解析 SAML IdP 元数据失败：%w", err)
	}
	if len(meta.IDPSSODescriptors) == 0 {
		return nil, errors.New("SAML IdP 元数据缺少 IDPSSODescriptor")
	}
	s.mu.Lock()
	s.idpCache[cacheKey] = cachedIDPMetadata{meta: meta, expires: now.Add(samlMetadataCacheTTL)}
	s.mu.Unlock()
	return meta, nil
}

// serviceProvider builds the crewjam ServiceProvider for this request base URL.
func (s *samlService) serviceProvider(ctx context.Context, baseURL string, needIDP bool) (*saml.ServiceProvider, error) {
	st := s.Settings()
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return nil, errors.New("站点访问地址未配置，无法生成 SAML 回调地址")
	}
	metaURL, err := url.Parse(base + "/admin/api/auth/saml/metadata")
	if err != nil {
		return nil, err
	}
	acsURL, err := url.Parse(base + "/admin/api/auth/saml/acs")
	if err != nil {
		return nil, err
	}
	key, cert, err := s.loadSPKey()
	if err != nil {
		return nil, err
	}
	entityID := strings.TrimSpace(st.SPEntityID)
	if entityID == "" {
		entityID = metaURL.String()
	}
	sp := &saml.ServiceProvider{
		EntityID:        entityID,
		Key:             key,
		Certificate:     cert,
		MetadataURL:     *metaURL,
		AcsURL:          *acsURL,
		HTTPClient:      s.client,
		SignatureMethod: "",
	}
	if needIDP {
		idp, err := s.idpMetadata(ctx)
		if err != nil {
			return nil, err
		}
		sp.IDPMetadata = idp
	}
	return sp, nil
}

// BuildAuthRequest produces the IdP login request. HTTP-Redirect binding is
// preferred (it works under the strict CSP of the admin console); when the IdP
// metadata only advertises the HTTP-POST SingleSignOnService the request is
// returned as form fields instead, and the handler renders a nonce-protected
// auto-submitting form page.
func (s *samlService) BuildAuthRequest(ctx context.Context, baseURL, relayState string) (*SAMLAuthRequest, error) {
	if !s.Settings().Enabled {
		return nil, errors.New("SAML 单点登录未启用")
	}
	sp, err := s.serviceProvider(ctx, baseURL, true)
	if err != nil {
		return nil, err
	}
	if sso := sp.GetSSOBindingLocation(saml.HTTPRedirectBinding); sso != "" {
		authReq, err := sp.MakeAuthenticationRequest(sso, saml.HTTPRedirectBinding, saml.HTTPPostBinding)
		if err != nil {
			return nil, err
		}
		redirectURL, err := authReq.Redirect(relayState, sp)
		if err != nil {
			return nil, err
		}
		return &SAMLAuthRequest{RequestID: authReq.ID, RedirectURL: redirectURL.String()}, nil
	}
	postSSO := strings.TrimSpace(sp.GetSSOBindingLocation(saml.HTTPPostBinding))
	if postSSO == "" {
		return nil, errors.New("SAML IdP 元数据未提供 HTTP-Redirect 或 HTTP-POST 单点登录端点")
	}
	if u, perr := url.Parse(postSSO); perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("SAML IdP 元数据中的 HTTP-POST 单点登录端点不是合法的 http(s) URL")
	}
	authReq, err := sp.MakeAuthenticationRequest(postSSO, saml.HTTPPostBinding, saml.HTTPPostBinding)
	if err != nil {
		return nil, err
	}
	raw, err := xml.Marshal(authReq)
	if err != nil {
		return nil, fmt.Errorf("序列化 SAML AuthnRequest 失败：%w", err)
	}
	return &SAMLAuthRequest{
		RequestID:   authReq.ID,
		PostFormURL: postSSO,
		SAMLRequest: base64.StdEncoding.EncodeToString(raw),
		RelayState:  relayState,
	}, nil
}

// ParseResponse validates the SAMLResponse POST-back and extracts identity data.
func (s *samlService) ParseResponse(ctx context.Context, baseURL string, r *http.Request, possibleRequestIDs []string) (*SAMLIdentity, error) {
	sp, err := s.serviceProvider(ctx, baseURL, true)
	if err != nil {
		return nil, err
	}
	sp.AllowIDPInitiated = false
	assertion, err := sp.ParseResponse(r, possibleRequestIDs)
	if err != nil {
		return nil, err
	}
	st := s.Settings()
	return extractSAMLIdentity(assertion, st.AttrEmail, st.AttrName)
}

// Metadata renders this SP's EntityDescriptor as indented XML.
func (s *samlService) Metadata(ctx context.Context, baseURL string) ([]byte, error) {
	sp, err := s.serviceProvider(ctx, baseURL, false)
	if err != nil {
		return nil, err
	}
	out, err := xml.MarshalIndent(sp.Metadata(), "", "  ")
	if err != nil {
		return nil, err
	}
	return out, nil
}

// normalizeSAMLAttrName maps attribute names from any common IdP naming style
// (plain "email", "displayName", URNs / URLs like urn:oid / claims URIs) onto a
// lowercase alphanumeric key so lookups do not depend on a single IdP vendor.
func normalizeSAMLAttrName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if i := strings.LastIndexAny(s, "/:#"); i >= 0 {
		s = s[i+1:]
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func pickSAMLAttribute(attrs map[string][]string, configured string, fallbacks ...string) string {
	candidates := append([]string{configured}, fallbacks...)
	for _, c := range candidates {
		key := normalizeSAMLAttrName(c)
		if key == "" {
			continue
		}
		for _, v := range attrs[key] {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

// extractSAMLIdentity reads the email / display name / subject from a validated
// assertion. The NameID is used as the stable external subject; the NameID is
// also accepted as the email when it looks like an email address (common for
// IdPs configured with the emailAddress NameID format).
func extractSAMLIdentity(assertion *saml.Assertion, attrEmail, attrName string) (*SAMLIdentity, error) {
	if assertion == nil {
		return nil, errors.New("SAML 断言为空")
	}
	if assertion.Subject == nil || assertion.Subject.NameID == nil || strings.TrimSpace(assertion.Subject.NameID.Value) == "" {
		return nil, errors.New("SAML 断言缺少 NameID")
	}
	nameID := strings.TrimSpace(assertion.Subject.NameID.Value)
	attrs := map[string][]string{}
	for _, stmt := range assertion.AttributeStatements {
		for _, attr := range stmt.Attributes {
			values := make([]string, 0, len(attr.Values))
			for _, v := range attr.Values {
				if strings.TrimSpace(v.Value) != "" {
					values = append(values, strings.TrimSpace(v.Value))
				}
			}
			if len(values) == 0 {
				continue
			}
			for _, name := range []string{attr.Name, attr.FriendlyName} {
				key := normalizeSAMLAttrName(name)
				if key == "" {
					continue
				}
				attrs[key] = append(attrs[key], values...)
			}
		}
	}
	email := pickSAMLAttribute(attrs, attrEmail, "email", "mail", "emailaddress", "emailaddresses", "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress", "urn:oid:0.9.2342.19200300.100.1.3")
	if email == "" && strings.Contains(nameID, "@") {
		email = nameID
	}
	if email == "" {
		return nil, errors.New("SAML 断言未包含邮箱属性，请检查 IdP 属性映射")
	}
	name := pickSAMLAttribute(attrs, attrName, "displayname", "displayName", "name", "cn", "fullname", "givenname", "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/name", "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/givenname")
	return &SAMLIdentity{
		Issuer:  strings.TrimSpace(assertion.Issuer.Value),
		Subject: nameID,
		Email:   email,
		Name:    name,
	}, nil
}

func sanitizeSAMLUsername(raw string) string {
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

func (s *samlService) uniqueSAMLUsername(ident *SAMLIdentity) string {
	base := sanitizeSAMLUsername(ident.Name)
	if base == "" {
		parts := strings.Split(ident.Email, "@")
		base = sanitizeSAMLUsername(parts[0])
	}
	if base == "" {
		base = "saml-user"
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

// LoginOrProvision maps a verified SAML identity to a local admin account and
// returns a token pair (same shape as the password / OIDC login paths).
func (s *samlService) LoginOrProvision(ctx context.Context, ident *SAMLIdentity, ip string) (*LoginResult, bool, error) {
	st := s.Settings()
	if !st.Enabled {
		return nil, false, errors.New("SAML 单点登录未启用")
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
	issuer := strings.TrimRight(strings.TrimSpace(ident.Issuer), "/")
	subject := strings.TrimSpace(ident.Subject)
	if issuer == "" {
		return nil, false, errors.New("SAML 断言缺少 Issuer")
	}
	if subject == "" {
		return nil, false, errors.New("SAML 断言缺少 NameID")
	}

	user, err := s.samlUsers.FindBySAML(issuer, subject)
	if err != nil {
		return nil, false, err
	}
	created := false
	if user == nil {
		existing, ferr := s.users.FindByEmail(email)
		if ferr == nil && existing != nil {
			if existing.SAMLSubject != "" && (existing.SAMLIssuer != issuer || existing.SAMLSubject != subject) {
				return nil, false, errors.New("该邮箱已绑定其他 SAML 身份，请联系管理员处理")
			}
			if existing.Status != 1 {
				return nil, false, ErrUserDisabled
			}
			if existing.SAMLSubject == "" {
				if lerr := s.samlUsers.LinkSAML(existing.ID, issuer, subject); lerr != nil {
					return nil, false, lerr
				}
				existing.SAMLIssuer = issuer
				existing.SAMLSubject = subject
			}
			user = existing
		} else {
			if !st.AutoCreate {
				return nil, false, errors.New("该邮箱尚未创建管理员账号，且站点未开启 SAML 自动建号，请联系管理员")
			}
			display := strings.TrimSpace(ident.Name)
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
				Username:     s.uniqueSAMLUsername(ident),
				Email:        email,
				PasswordHash: hash,
				DisplayName:  display,
				Status:       1,
				SAMLIssuer:   issuer,
				SAMLSubject:  subject,
			}
			if cerr := s.samlUsers.CreateWithRole(newUser, roleName); cerr != nil {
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
		ExpiresIn:    samlDefaultExpiry,
		User:         buildUserInfo(user, roleNames),
		SessionID:    sid,
	}, created, nil
}
