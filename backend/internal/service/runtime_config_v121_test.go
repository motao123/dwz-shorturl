package service

import (
	"strings"
	"testing"

	"dwz-admin/internal/model"
)

func TestRuntimeConfigSAMLSettings(t *testing.T) {
	// Defaults: disabled with usable defaults, even when no metadata exists.
	rc := NewRuntimeConfig(&cfgRepoStub{}, nil)
	st := rc.SAMLSettings()
	if st.Enabled || st.AutoCreate != true || st.DefaultRole != "viewer" || st.AttrEmail != "email" || st.AttrName != "displayName" || st.DisplayName != defaultSAMLDisplayName {
		t.Errorf("SAML defaults mismatch: %+v", st)
	}

	// Enabled but missing metadata stays disabled; URL alone enables.
	rc = NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySAMLEnabled, "true"),
	}}, nil)
	if rc.SAMLSettings().Enabled {
		t.Error("enabled without metadata must be forced off")
	}
	rc = NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySAMLEnabled, "true"),
		row(KeySAMLMetadataURL, " https://idp.example.com/metadata "),
		row(KeySAMLSPEntityID, " urn:sp "),
		row(KeySAMLDisplayName, " Corp SSO "),
		row(KeySAMLAutoCreate, "false"),
		row(KeySAMLDefaultRole, " admin "),
		row(KeySAMLAllowedDomains, " Example.com , ,corp.example.com "),
		row(KeySAMLAttrEmail, " mail "),
		row(KeySAMLAttrName, " cn "),
	}}, nil)
	st = rc.SAMLSettings()
	if !st.Enabled || st.IDPMetadataURL != "https://idp.example.com/metadata" || st.SPEntityID != "urn:sp" ||
		st.DisplayName != "Corp SSO" || st.AutoCreate || st.DefaultRole != "admin" ||
		len(st.AllowedDomains) != 2 || st.AllowedDomains[0] != "example.com" || st.AllowedDomains[1] != "corp.example.com" ||
		st.AttrEmail != "mail" || st.AttrName != "cn" {
		t.Errorf("SAML parsed settings mismatch: %+v", st)
	}
	// Inline XML alone enables; blank optional strings fall back to defaults.
	rc = NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySAMLEnabled, "1"),
		row(KeySAMLMetadataXML, "<EntityDescriptor/>"),
		row(KeySAMLDisplayName, "  "),
		row(KeySAMLDefaultRole, ""),
		row(KeySAMLAttrEmail, ""),
		row(KeySAMLAttrName, ""),
	}}, nil)
	st = rc.SAMLSettings()
	if !st.Enabled || st.IDPMetadataXML != "<EntityDescriptor/>" || st.DisplayName != defaultSAMLDisplayName ||
		st.DefaultRole != "viewer" || st.AttrEmail != "email" || st.AttrName != "displayName" || !st.AutoCreate {
		t.Errorf("SAML inline settings mismatch: %+v", st)
	}
	// Nil receiver returns safe defaults.
	var nilRC *RuntimeConfig
	if st := nilRC.SAMLSettings(); st.Enabled || st.DefaultRole != "viewer" {
		t.Errorf("nil SAMLSettings = %+v", st)
	}
}

func TestRuntimeConfigSCIMSettings(t *testing.T) {
	rc := NewRuntimeConfig(&cfgRepoStub{}, nil)
	st := rc.SCIMSettings()
	if st.Enabled || st.Token != "" || st.DefaultRole != "viewer" {
		t.Errorf("SCIM defaults mismatch: %+v", st)
	}

	// Short tokens keep SCIM disabled even when the switch is on.
	short := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySCIMEnabled, "true"),
		row(KeySCIMToken, "short-token"),
		row(KeySCIMDefaultRole, "operator"),
	}}, nil).SCIMSettings()
	if short.Enabled || short.Token != "short-token" || short.DefaultRole != "operator" {
		t.Errorf("short token should stay disabled: %+v", short)
	}
	// 16-character token enables it.
	long := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySCIMEnabled, "true"),
		row(KeySCIMToken, strings.Repeat("a", minSCIMTokenLength)),
	}}, nil).SCIMSettings()
	if !long.Enabled || long.Token != strings.Repeat("a", minSCIMTokenLength) {
		t.Errorf("valid token settings: %+v", long)
	}
	// Explicitly disabled with a good token stays off; blank role falls back.
	off := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{
		row(KeySCIMEnabled, "false"),
		row(KeySCIMToken, strings.Repeat("b", 32)),
		row(KeySCIMDefaultRole, "  "),
	}}, nil).SCIMSettings()
	if off.Enabled || off.DefaultRole != "viewer" {
		t.Errorf("disabled SCIM settings: %+v", off)
	}
	var nilRC *RuntimeConfig
	if st := nilRC.SCIMSettings(); st.Enabled || st.DefaultRole != "viewer" {
		t.Errorf("nil SCIMSettings = %+v", st)
	}
}
