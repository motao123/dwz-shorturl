package model

import (
	"sync"
	"testing"

	"gorm.io/gorm/schema"
)

// TestUserOIDCColumnsMatchMigration guards against GORM's default naming
// strategy splitting acronyms (OIDCSubject -> o_id_c_subject). The migration
// add_oidc.sql creates oidc_subject / oidc_issuer, so the model fields must
// carry explicit column tags; v1.17.0 shipped without them and E2E caught the
// resulting "Unknown column 'o_id_c_subject'" failure.
func TestUserOIDCColumnsMatchMigration(t *testing.T) {
	s, err := schema.Parse(&User{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatalf("parse user schema: %v", err)
	}
	for field, want := range map[string]string{
		"OIDCSubject":    "oidc_subject",
		"OIDCIssuer":     "oidc_issuer",
		"SAMLSubject":    "saml_subject",
		"SAMLIssuer":     "saml_issuer",
		"SCIMExternalID": "scim_external_id",
		"SCIMUserName":   "scim_user_name",
	} {
		f := s.LookUpField(field)
		if f == nil {
			t.Fatalf("User.%s field not found in schema", field)
		}
		if f.DBName != want {
			t.Errorf("User.%s maps to column %q, want %q (must match add_oidc.sql)", field, f.DBName, want)
		}
	}
}
