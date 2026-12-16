package middleware

import "testing"

func TestApiKeyHasScope_ManagementScopes(t *testing.T) {
	perms := []string{string(ScopeShortURLsRead), string(ScopeShortURLsUpdate)}
	if !apiKeyHasScope(perms, ScopeShortURLsRead) || !apiKeyHasScope(perms, ScopeShortURLsUpdate) {
		t.Fatal("granted management scopes must pass")
	}
	if apiKeyHasScope(perms, ScopeShortURLsDelete) {
		t.Fatal("ungranted delete scope must be denied")
	}
	if apiKeyHasScope(perms, ScopeShortURLsCreate) {
		t.Fatal("read/update must not imply create")
	}
	// create implies batch, but not management scopes.
	if apiKeyHasScope([]string{string(ScopeShortURLsCreate)}, ScopeShortURLsRead) {
		t.Fatal("create must not imply read")
	}
	if !apiKeyHasScope([]string{wildcardScope}, ScopeShortURLsDelete) {
		t.Fatal("wildcard must grant every scope")
	}
}
