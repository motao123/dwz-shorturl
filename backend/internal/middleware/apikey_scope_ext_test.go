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

// analytics.read is a standalone scope: it must not be implied by the short
// URL scopes, and it must not grant any short URL access on its own.
func TestApiKeyHasScope_AnalyticsReadIsStandalone(t *testing.T) {
	if apiKeyHasScope([]string{string(ScopeShortURLsCreate), string(ScopeShortURLsRead)}, ScopeAnalyticsRead) {
		t.Fatal("short URL scopes must not imply analytics.read")
	}
	if !apiKeyHasScope([]string{string(ScopeAnalyticsRead)}, ScopeAnalyticsRead) {
		t.Fatal("analytics.read grant must pass")
	}
	if apiKeyHasScope([]string{string(ScopeAnalyticsRead)}, ScopeShortURLsRead) {
		t.Fatal("analytics.read must not imply short_urls.read")
	}
	if !apiKeyHasScope([]string{wildcardScope}, ScopeAnalyticsRead) {
		t.Fatal("wildcard must grant analytics.read")
	}
}
