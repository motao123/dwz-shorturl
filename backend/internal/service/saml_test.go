package service

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"dwz-admin/internal/model"

	"github.com/crewjam/saml"
)

// --- fakes ------------------------------------------------------------------

type samlFakeStore struct {
	users     *oidcFakeUserRepo
	bindings  map[string]uint64
	createCnt int
	linkCnt   int
	lastRole  string
}

func newSAMLFakeStore(users *oidcFakeUserRepo) *samlFakeStore {
	return &samlFakeStore{users: users, bindings: map[string]uint64{}}
}

func samlBindKey(issuer, subject string) string { return issuer + "|" + subject }

func (s *samlFakeStore) FindBySAML(issuer, subject string) (*model.User, error) {
	id, ok := s.bindings[samlBindKey(issuer, subject)]
	if !ok {
		return nil, nil
	}
	return s.users.users[id], nil
}

func (s *samlFakeStore) LinkSAML(userID uint64, issuer, subject string) error {
	s.bindings[samlBindKey(issuer, subject)] = userID
	s.linkCnt++
	if u, ok := s.users.users[userID]; ok {
		u.SAMLIssuer = issuer
		u.SAMLSubject = subject
	}
	return nil
}

func (s *samlFakeStore) CreateWithRole(user *model.User, roleName string) error {
	user.ID = s.users.nextID
	s.users.nextID++
	s.users.users[user.ID] = user
	s.users.roles[user.ID] = []model.Role{{ID: 7, Name: roleName}}
	s.bindings[samlBindKey(user.SAMLIssuer, user.SAMLSubject)] = user.ID
	s.createCnt++
	s.lastRole = roleName
	return nil
}

func (s *samlFakeStore) FindBySCIMExternalID(string) (*model.User, error) { return nil, nil }

type samlFakeKeyStore struct {
	key  *model.SamlSPKey
	gens int32
	err  error
}

func (k *samlFakeKeyStore) GetOrCreateSPKey(gen func() (*model.SamlSPKey, error)) (*model.SamlSPKey, error) {
	if k.err != nil {
		return nil, k.err
	}
	if k.key == nil {
		atomic.AddInt32(&k.gens, 1)
		generated, err := gen()
		if err != nil {
			return nil, err
		}
		k.key = generated
	}
	return k.key, nil
}

func samlTestMetadataXML(entityID, ssoURL string, redirect bool) string {
	services := ""
	if redirect {
		services += `<SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="` + ssoURL + `"/>`
	}
	services += `<SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" Location="` + ssoURL + `"/>`
	return `<?xml version="1.0" encoding="UTF-8"?>
<EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="` + entityID + `">
  <IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">
    ` + services + `
  </IDPSSODescriptor>
</EntityDescriptor>`
}

func samlInlineSettings() func() SAMLSettings {
	return func() SAMLSettings {
		return SAMLSettings{
			Enabled:        true,
			IDPMetadataXML: samlTestMetadataXML("https://idp.example.com", "https://idp.example.com/sso", true),
			DisplayName:    "Corp SAML",
			AutoCreate:     true,
			DefaultRole:    "operator",
			AttrEmail:      "email",
			AttrName:       "displayName",
		}
	}
}

// --- tests ------------------------------------------------------------------

func TestSAMLServiceMetadataAndAuthRequest(t *testing.T) {
	users := newOIDCFakeUserRepo()
	keys := &samlFakeKeyStore{}
	svc := NewSAMLService(samlInlineSettings(), users, newSAMLFakeStore(users), keys)
	ctx := context.Background()

	xmlData, err := svc.Metadata(ctx, "https://s.example.com/")
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	meta := string(xmlData)
	for _, want := range []string{
		`entityID="https://s.example.com/admin/api/auth/saml/metadata"`,
		`Location="https://s.example.com/admin/api/auth/saml/acs"`,
		`urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST`,
		`X509Certificate`,
	} {
		if !strings.Contains(meta, want) {
			t.Errorf("SP metadata missing %q:\n%s", want, meta)
		}
	}
	if atomic.LoadInt32(&keys.gens) != 1 {
		t.Errorf("SP key generated %d times, want 1", keys.gens)
	}

	req, err := svc.BuildAuthRequest(ctx, "https://s.example.com", "relay-1")
	if err != nil {
		t.Fatalf("BuildAuthRequest: %v", err)
	}
	if req.RequestID == "" || !strings.HasPrefix(req.RequestID, "id-") {
		t.Errorf("unexpected request id: %q", req.RequestID)
	}
	u, err := url.Parse(req.RedirectURL)
	if err != nil || u.Host != "idp.example.com" || u.Path != "/sso" {
		t.Fatalf("redirect URL = %q err=%v", req.RedirectURL, err)
	}
	q := u.Query()
	if q.Get("RelayState") != "relay-1" || q.Get("SAMLRequest") == "" {
		t.Errorf("redirect query wrong: %v", q)
	}
	// Second call reuses cached SP key / parsed metadata (no extra keygen).
	if _, err := svc.Metadata(ctx, "https://s.example.com"); err != nil {
		t.Fatalf("second metadata: %v", err)
	}
	if atomic.LoadInt32(&keys.gens) != 1 {
		t.Errorf("SP key regenerated: %d", keys.gens)
	}

	// Custom SP Entity ID + disabled still renders metadata (needed to configure the IdP).
	custom := NewSAMLService(func() SAMLSettings {
		return SAMLSettings{Enabled: false, SPEntityID: "urn:custom:sp", IDPMetadataXML: samlTestMetadataXML("idp", "https://idp/sso", true)}
	}, users, newSAMLFakeStore(users), &samlFakeKeyStore{})
	xmlCustom, err := custom.Metadata(ctx, "https://s.example.com")
	if err != nil || !strings.Contains(string(xmlCustom), `entityID="urn:custom:sp"`) {
		t.Errorf("custom entity metadata: err=%v xml=%s", err, string(xmlCustom))
	}
	if _, err := custom.BuildAuthRequest(ctx, "https://s.example.com", "r"); err == nil {
		t.Error("disabled settings must reject BuildAuthRequest")
	}

	// Empty base URL.
	if _, err := svc.Metadata(ctx, "  "); err == nil {
		t.Error("empty base URL must fail")
	}

	// IdP that only advertises HTTP-POST SSO falls back to a POST form request.
	postOnly := NewSAMLService(func() SAMLSettings {
		return SAMLSettings{Enabled: true, IDPMetadataXML: samlTestMetadataXML("https://idp.example.com", "https://idp.example.com/sso", false)}
	}, users, newSAMLFakeStore(users), &samlFakeKeyStore{})
	postReq, err := postOnly.BuildAuthRequest(ctx, "https://s.example.com", "relay-post")
	if err != nil {
		t.Fatalf("POST-only IdP should fall back to HTTP-POST binding, got %v", err)
	}
	if postReq.RedirectURL != "" || postReq.PostFormURL != "https://idp.example.com/sso" || postReq.SAMLRequest == "" || postReq.RelayState != "relay-post" {
		t.Fatalf("unexpected POST auth request: %+v", postReq)
	}
	decoded, derr := base64.StdEncoding.DecodeString(postReq.SAMLRequest)
	if derr != nil || !strings.Contains(string(decoded), "AuthnRequest") || !strings.Contains(string(decoded), postReq.RequestID) ||
		!strings.Contains(string(decoded), "https://s.example.com/admin/api/auth/saml/acs") {
		t.Errorf("decoded POST SAMLRequest invalid: err=%v xml=%s", derr, string(decoded))
	}
	// Metadata without any usable SSO binding is rejected.
	noSSO := NewSAMLService(func() SAMLSettings {
		return SAMLSettings{Enabled: true, IDPMetadataXML: `<?xml version="1.0"?>
<EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="https://idp.example.com">
  <IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol"></IDPSSODescriptor>
</EntityDescriptor>`}
	}, users, newSAMLFakeStore(users), &samlFakeKeyStore{})
	if _, err := noSSO.BuildAuthRequest(ctx, "https://s.example.com", "r"); err == nil || !strings.Contains(err.Error(), "单点登录端点") {
		t.Errorf("metadata without SSO binding should be rejected, got %v", err)
	}
	// Non-http(s) POST binding location is rejected.
	badPost := NewSAMLService(func() SAMLSettings {
		return SAMLSettings{Enabled: true, IDPMetadataXML: strings.Replace(
			samlTestMetadataXML("https://idp.example.com", "javascript:alert(1)", false), "HTTP-Redirect", "HTTP-None", 1)}
	}, users, newSAMLFakeStore(users), &samlFakeKeyStore{})
	if _, err := badPost.BuildAuthRequest(ctx, "https://s.example.com", "r"); err == nil {
		t.Error("non-http POST binding location must be rejected")
	}

	// Key store error propagates.
	badKeys := &samlFakeKeyStore{err: errors.New("db down")}
	if _, err := NewSAMLService(samlInlineSettings(), users, newSAMLFakeStore(users), badKeys).Metadata(ctx, "https://s.example.com"); err == nil {
		t.Error("key store failure must surface")
	}
	// Invalid inline XML.
	badXML := NewSAMLService(func() SAMLSettings {
		return SAMLSettings{Enabled: true, IDPMetadataXML: "<not-metadata"}
	}, users, newSAMLFakeStore(users), &samlFakeKeyStore{})
	if _, err := badXML.BuildAuthRequest(ctx, "https://s.example.com", "r"); err == nil {
		t.Error("invalid metadata XML must fail")
	}
	noIDP := NewSAMLService(func() SAMLSettings {
		return SAMLSettings{Enabled: true, IDPMetadataXML: `<EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="x"></EntityDescriptor>`}
	}, users, newSAMLFakeStore(users), &samlFakeKeyStore{})
	if _, err := noIDP.BuildAuthRequest(ctx, "https://s.example.com", "r"); err == nil {
		t.Error("metadata without IDPSSODescriptor must fail")
	}
}

func TestSAMLServiceMetadataURLFetchAndCache(t *testing.T) {
	users := newOIDCFakeUserRepo()
	var hits int32
	var metadataBody atomic.Value
	metadataBody.Store(samlTestMetadataXML("https://idp.example.com", "https://idp.example.com/sso", true))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.URL.Path == "/fail" {
			http.Error(w, "nope", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(metadataBody.Load().(string)))
	}))
	defer srv.Close()

	svc := NewSAMLService(func() SAMLSettings {
		return SAMLSettings{Enabled: true, IDPMetadataURL: srv.URL + "/metadata"}
	}, users, newSAMLFakeStore(users), &samlFakeKeyStore{}).WithHTTPClient(srv.Client())
	req, err := svc.BuildAuthRequest(context.Background(), "https://s.example.com", "relay")
	if err != nil || req.RedirectURL == "" {
		t.Fatalf("metadata URL fetch failed: err=%v req=%+v", err, req)
	}
	if _, err := svc.BuildAuthRequest(context.Background(), "https://s.example.com", "relay2"); err != nil {
		t.Fatalf("cached fetch: %v", err)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Errorf("metadata should be cached; hits=%d", hits)
	}

	// Inline overrides URL? When both set, URL wins (documented precedence) — test URL error path.
	failSvc := NewSAMLService(func() SAMLSettings {
		return SAMLSettings{Enabled: true, IDPMetadataURL: srv.URL + "/fail"}
	}, users, newSAMLFakeStore(users), &samlFakeKeyStore{}).WithHTTPClient(srv.Client())
	if _, err := failSvc.BuildAuthRequest(context.Background(), "https://s.example.com", "r"); err == nil {
		t.Error("HTTP 500 metadata fetch must fail")
	}
	badScheme := NewSAMLService(func() SAMLSettings {
		return SAMLSettings{Enabled: true, IDPMetadataURL: "file:///etc/passwd"}
	}, users, newSAMLFakeStore(users), &samlFakeKeyStore{})
	if _, err := badScheme.BuildAuthRequest(context.Background(), "https://s.example.com", "r"); err == nil {
		t.Error("non-http metadata URL must fail")
	}
	noMetadata := NewSAMLService(func() SAMLSettings {
		return SAMLSettings{Enabled: true}
	}, users, newSAMLFakeStore(users), &samlFakeKeyStore{})
	if _, err := noMetadata.BuildAuthRequest(context.Background(), "https://s.example.com", "r"); err == nil {
		t.Error("missing metadata config must fail")
	}
}

func TestSAMLExtractIdentity(t *testing.T) {
	assertion := &saml.Assertion{
		Issuer:  saml.Issuer{Value: " https://idp.example.com "},
		Subject: &saml.Subject{NameID: &saml.NameID{Value: "sub-123"}},
		AttributeStatements: []saml.AttributeStatement{{
			Attributes: []saml.Attribute{
				{Name: "urn:oid:0.9.2342.19200300.100.1.3", Values: []saml.AttributeValue{{Value: "user@example.com"}}},
				{Name: "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/displayname", Values: []saml.AttributeValue{{Value: "SAML User"}}},
			},
		}},
	}
	ident, err := extractSAMLIdentity(assertion, "email", "displayName")
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if ident.Issuer != "https://idp.example.com" || ident.Subject != "sub-123" || ident.Email != "user@example.com" || ident.Name != "SAML User" {
		t.Fatalf("identity mismatch: %+v", ident)
	}
	// NameID as email fallback + friendly name attribute.
	nameIDEmail := &saml.Assertion{
		Issuer:  saml.Issuer{Value: "idp"},
		Subject: &saml.Subject{NameID: &saml.NameID{Value: "fallback@example.com"}},
		AttributeStatements: []saml.AttributeStatement{{
			Attributes: []saml.Attribute{{FriendlyName: "mail", Values: []saml.AttributeValue{{Value: ""}, {Value: "ignored"}}}},
		}},
	}
	ident, err = extractSAMLIdentity(nameIDEmail, "", "")
	if err != nil {
		t.Fatalf("extract fallback: %v", err)
	}
	if ident.Email != "ignored" {
		// A non-empty mail attribute wins over the NameID fallback.
		t.Errorf("email = %q, want ignored", ident.Email)
	}
	onlyNameID := &saml.Assertion{Subject: &saml.Subject{NameID: &saml.NameID{Value: "only@example.com"}}}
	ident, err = extractSAMLIdentity(onlyNameID, "email", "displayName")
	if err != nil || ident.Email != "only@example.com" {
		t.Errorf("NameID fallback email = %+v err=%v", ident, err)
	}
	// Errors.
	if _, err := extractSAMLIdentity(nil, "email", "displayName"); err == nil {
		t.Error("nil assertion must fail")
	}
	if _, err := extractSAMLIdentity(&saml.Assertion{}, "email", "displayName"); err == nil {
		t.Error("missing subject must fail")
	}
	if _, err := extractSAMLIdentity(&saml.Assertion{Subject: &saml.Subject{NameID: &saml.NameID{Value: " "}}}, "email", "displayName"); err == nil {
		t.Error("empty NameID must fail")
	}
	if _, err := extractSAMLIdentity(&saml.Assertion{Subject: &saml.Subject{NameID: &saml.NameID{Value: "sub"}}}, "email", "displayName"); err == nil {
		t.Error("missing email must fail")
	}
	if normalizeSAMLAttrName("urn:oid:1.2.3:Email-Address") != "emailaddress" {
		t.Errorf("normalize attr = %q", normalizeSAMLAttrName("urn:oid:1.2.3:Email-Address"))
	}
}

func TestSAMLParseResponseRejectsBadInput(t *testing.T) {
	users := newOIDCFakeUserRepo()
	svc := NewSAMLService(samlInlineSettings(), users, newSAMLFakeStore(users), &samlFakeKeyStore{})
	req := httptest.NewRequest(http.MethodPost, "/admin/api/auth/saml/acs", strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	_ = req.ParseForm()
	if _, err := svc.ParseResponse(context.Background(), "https://s.example.com", req, []string{"id-1"}); err == nil {
		t.Error("missing SAMLResponse must fail")
	}
	form := url.Values{}
	form.Set("SAMLResponse", base64.StdEncoding.EncodeToString([]byte("<Response/>")))
	req = httptest.NewRequest(http.MethodPost, "/admin/api/auth/saml/acs", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	_ = req.ParseForm()
	if _, err := svc.ParseResponse(context.Background(), "https://s.example.com", req, []string{"id-1"}); err == nil {
		t.Error("malformed SAMLResponse must fail verification")
	}
}

func TestSAMLLoginOrProvisionLifecycle(t *testing.T) {
	users := newOIDCFakeUserRepo()
	store := newSAMLFakeStore(users)
	svc := NewSAMLService(samlInlineSettings(), users, store, &samlFakeKeyStore{})
	ctx := context.Background()
	ident := &SAMLIdentity{Issuer: "https://idp.example.com/", Subject: "sub-1", Email: "New@Example.com", Name: "New User"}

	res, created, err := svc.LoginOrProvision(ctx, ident, "203.0.113.9")
	if err != nil || !created {
		t.Fatalf("first login: res=%+v created=%v err=%v", res, created, err)
	}
	if res.User.Email != "new@example.com" || res.User.Roles[0] != "operator" || res.AccessToken == "" || res.RefreshToken == "" || res.SessionID == "" {
		t.Errorf("login result mismatch: %+v", res)
	}
	if store.createCnt != 1 || store.lastRole != "operator" {
		t.Errorf("provision counters: create=%d role=%q", store.createCnt, store.lastRole)
	}
	if res.User.Username == "" || res.User.Username == "New@Example.com" {
		t.Errorf("unexpected username: %q", res.User.Username)
	}

	// Second login reuses the binding.
	res2, created, err := svc.LoginOrProvision(ctx, ident, "203.0.113.9")
	if err != nil || created || res2.User.ID != res.User.ID {
		t.Errorf("second login: res=%+v created=%v err=%v", res2, created, err)
	}

	// Existing local account with matching email gets bound.
	existing := users.addUser(&model.User{Username: "localuser", Email: "local@example.com", Status: 1}, "viewer")
	res3, created, err := svc.LoginOrProvision(ctx, &SAMLIdentity{Issuer: "https://idp.example.com", Subject: "sub-local", Email: "local@example.com", Name: "Local"}, "1.2.3.4")
	if err != nil || created || res3.User.ID != existing.ID || store.linkCnt != 1 {
		t.Errorf("email bind: res=%+v created=%v err=%v links=%d", res3, created, err, store.linkCnt)
	}
	if existing.SAMLSubject != "sub-local" || existing.SAMLIssuer != "https://idp.example.com" {
		t.Errorf("binding not recorded on existing user: %+v", existing)
	}

	// Same email bound to a different SAML subject → conflict.
	if _, _, err := svc.LoginOrProvision(ctx, &SAMLIdentity{Issuer: "https://idp.example.com", Subject: "sub-other", Email: "local@example.com"}, "1.2.3.4"); err == nil || !strings.Contains(err.Error(), "已绑定") {
		t.Errorf("conflicting binding must be refused, got %v", err)
	}

	// Disabled account.
	disabled := users.addUser(&model.User{Username: "disabled", Email: "disabled@example.com", Status: 0}, "viewer")
	if _, _, err := svc.LoginOrProvision(ctx, &SAMLIdentity{Issuer: "https://idp.example.com", Subject: "sub-dis", Email: disabled.Email}, "1.2.3.4"); !errors.Is(err, ErrUserDisabled) {
		t.Errorf("disabled account error = %v", err)
	}

	// Domain allow-list.
	restricted := NewSAMLService(func() SAMLSettings {
		st := samlInlineSettings()()
		st.AllowedDomains = []string{"corp.example.com"}
		return st
	}, users, store, &samlFakeKeyStore{})
	if _, _, err := restricted.LoginOrProvision(ctx, &SAMLIdentity{Issuer: "idp", Subject: "s-x", Email: "x@other.com"}, "1.2.3.4"); err == nil || !strings.Contains(err.Error(), "域名") {
		t.Errorf("domain restriction: %v", err)
	}
	if _, _, err := restricted.LoginOrProvision(ctx, &SAMLIdentity{Issuer: "idp", Subject: "s-corp", Email: "c@CORP.example.com", Name: "Corp"}, "1.2.3.4"); err != nil {
		t.Errorf("allowed domain case-insensitive: %v", err)
	}

	// Auto-create off refuses unknown email, allows existing.
	noAuto := NewSAMLService(func() SAMLSettings {
		st := samlInlineSettings()()
		st.AutoCreate = false
		return st
	}, users, store, &samlFakeKeyStore{})
	if _, _, err := noAuto.LoginOrProvision(ctx, &SAMLIdentity{Issuer: "idp", Subject: "s-new", Email: "brandnew@example.com"}, "1.2.3.4"); err == nil || !strings.Contains(err.Error(), "未开启") {
		t.Errorf("auto-create off: %v", err)
	}
	if _, _, err := noAuto.LoginOrProvision(ctx, &SAMLIdentity{Issuer: "https://idp.example.com", Subject: "sub-local", Email: "local@example.com"}, "1.2.3.4"); err != nil {
		t.Errorf("auto-create off existing user: %v", err)
	}

	// Empty default role falls back to viewer.
	fallback := NewSAMLService(func() SAMLSettings {
		st := samlInlineSettings()()
		st.DefaultRole = ""
		return st
	}, users, store, &samlFakeKeyStore{})
	if _, _, err := fallback.LoginOrProvision(ctx, &SAMLIdentity{Issuer: "idp", Subject: "s-fallback", Email: "fallback-role@example.com"}, "1.2.3.4"); err != nil || store.lastRole != "viewer" {
		t.Errorf("default role fallback: err=%v role=%q", err, store.lastRole)
	}

	// Input validation + disabled.
	if _, _, err := svc.LoginOrProvision(ctx, nil, "1.2.3.4"); err == nil {
		t.Error("nil identity must fail")
	}
	for _, bad := range []*SAMLIdentity{
		{Issuer: "idp", Subject: "s", Email: "bad"},
		{Issuer: "", Subject: "s", Email: "a@b.com"},
		{Issuer: "idp", Subject: " ", Email: "a@b.com"},
	} {
		if _, _, err := svc.LoginOrProvision(ctx, bad, "1.2.3.4"); err == nil {
			t.Errorf("invalid identity %+v must fail", bad)
		}
	}
	off := NewSAMLService(func() SAMLSettings { return SAMLSettings{Enabled: false} }, users, store, &samlFakeKeyStore{})
	if _, _, err := off.LoginOrProvision(ctx, ident, "1.2.3.4"); err == nil {
		t.Error("disabled SAML must refuse login")
	}

	// Username collision gets a numeric suffix.
	users.addUser(&model.User{Username: "collide", Email: "taken@example.com", Status: 1}, "viewer")
	resCollision, created, err := svc.LoginOrProvision(ctx, &SAMLIdentity{Issuer: "https://idp.example.com", Subject: "sub-collide", Email: "collide@example.com", Name: "collide"}, "1.2.3.4")
	if err != nil || !created || resCollision.User.Username != "collide-2" {
		t.Errorf("collision suffix: user=%+v created=%v err=%v", resCollision, created, err)
	}
}

func TestSAMLMetadataCacheInvalidationKey(t *testing.T) {
	// A changed inline XML must not reuse the previous cached EntityDescriptor
	// even when the first 64 bytes are identical.
	users := newOIDCFakeUserRepo()
	current := samlTestMetadataXML("https://idp-a.example.com", "https://idp-a.example.com/sso", true)
	svc := NewSAMLService(func() SAMLSettings {
		return SAMLSettings{Enabled: true, IDPMetadataXML: current}
	}, users, newSAMLFakeStore(users), &samlFakeKeyStore{})
	req, err := svc.BuildAuthRequest(context.Background(), "https://s.example.com", "r")
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	if !strings.Contains(req.RedirectURL, "idp-a.example.com") {
		t.Fatalf("unexpected redirect: %s", req.RedirectURL)
	}
	current = samlTestMetadataXML("https://idp-b.example.com", "https://idp-b.example.com/sso", true)
	req, err = svc.BuildAuthRequest(context.Background(), "https://s.example.com", "r")
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if !strings.Contains(req.RedirectURL, "idp-b.example.com") {
		t.Fatalf("inline metadata change should invalidate cache, got %s", req.RedirectURL)
	}
}
