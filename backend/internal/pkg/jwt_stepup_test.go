package pkg

import (
	"errors"
	"testing"
	"time"
)

func TestGenerateTokensWithSessionCarriesSID(t *testing.T) {
	setupJWTTestConfig(t)

	access, refresh, err := GenerateTokensWithSession(7, "admin", []string{"super_admin"}, "sid-123")
	if err != nil {
		t.Fatal(err)
	}
	ac, err := ParseToken(access)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := ParseToken(refresh)
	if err != nil {
		t.Fatal(err)
	}
	if ac.SessionID != "sid-123" || rc.SessionID != "sid-123" {
		t.Fatalf("sid not carried: access=%q refresh=%q", ac.SessionID, rc.SessionID)
	}
	if ac.ID == rc.ID {
		t.Fatalf("access and refresh must keep distinct jti")
	}

	// Legacy helper stays sid-less so existing callers / tests are unaffected.
	legacy, _, err := GenerateTokens(7, "admin", nil)
	if err != nil {
		t.Fatal(err)
	}
	lc, err := ParseToken(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if lc.SessionID != "" {
		t.Fatalf("GenerateTokens must not invent a sid, got %q", lc.SessionID)
	}
}

func TestStepUpTokenRoundTripAndTypeIsolation(t *testing.T) {
	setupJWTTestConfig(t)

	token, exp, err := GenerateStepUpToken(42, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(exp) < 9*time.Minute {
		t.Fatalf("unexpected expiry %v", exp)
	}
	uid, gotExp, err := ParseStepUpToken(token)
	if err != nil {
		t.Fatal(err)
	}
	if uid != 42 || !gotExp.After(time.Now()) {
		t.Fatalf("uid=%d exp=%v", uid, gotExp)
	}

	// Access/refresh tokens must never be accepted as step-up proof, and a
	// step-up token must never pass the ordinary auth token-type gate.
	access, refresh, err := GenerateTokens(42, "admin", []string{"super_admin"})
	if err != nil {
		t.Fatal(err)
	}
	for name, tok := range map[string]string{"access": access, "refresh": refresh, "empty": ""} {
		if _, _, err := ParseStepUpToken(tok); err == nil {
			t.Errorf("%s token accepted as step-up proof", name)
		}
	}
	sc, err := ParseToken(token)
	if err != nil {
		t.Fatal(err)
	}
	if sc.TokenType != TokenTypeStepUp {
		t.Fatalf("token_type = %q, want %q", sc.TokenType, TokenTypeStepUp)
	}
	if sc.TokenType == TokenTypeAccess {
		t.Fatal("step-up token must not look like an access token")
	}
}

func TestStepUpTokenRejectsWrongUserAndExpiry(t *testing.T) {
	setupJWTTestConfig(t)

	if _, _, err := GenerateStepUpToken(0, time.Minute); err == nil {
		t.Fatal("user 0 must be rejected")
	}
	if _, _, err := GenerateStepUpToken(1, 0); err == nil {
		t.Fatal("non-positive ttl must be rejected")
	}

	token, _, err := GenerateStepUpToken(5, 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	if _, _, err := ParseStepUpToken(token); !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("expired step-up token: got %v, want ErrTokenExpired", err)
	}
}
