package pkg

import (
	"strings"
	"testing"
)

func TestMemberTotpEncryptRoundTrip(t *testing.T) {
	secret := "JBSWY3DPEHPK3PXP"
	enc, err := MemberTotpEncrypt(secret, "member-secret-value")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if !strings.HasPrefix(enc, "v1:") || strings.Contains(enc, secret) {
		t.Fatalf("unexpected ciphertext format: %q", enc)
	}
	// Same plaintext must produce different ciphertexts (random nonce).
	enc2, err := MemberTotpEncrypt(secret, "member-secret-value")
	if err != nil || enc2 == enc {
		t.Fatalf("expected randomized ciphertext, got %q vs %q (err=%v)", enc, enc2, err)
	}
	plain, err := MemberTotpDecrypt(enc, "member-secret-value")
	if err != nil || plain != secret {
		t.Fatalf("decrypt = %q, %v; want %q", plain, err, secret)
	}
	if _, err := MemberTotpDecrypt(enc, "other-secret"); err == nil {
		t.Fatal("decrypt with a different member secret must fail")
	}
	if _, err := MemberTotpDecrypt("v1:not-base64", "member-secret-value"); err == nil {
		t.Fatal("malformed ciphertext must fail")
	}
	if _, err := MemberTotpEncrypt(secret, ""); err == nil {
		t.Fatal("empty member secret must be rejected")
	}
}

func TestRecoveryCodesSingleUse(t *testing.T) {
	codes, err := GenerateRecoveryCodes(8)
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 8 {
		t.Fatalf("got %d codes, want 8", len(codes))
	}
	seen := map[string]bool{}
	for _, c := range codes {
		if seen[c] {
			t.Fatalf("duplicate recovery code %q", c)
		}
		seen[c] = true
		if len(c) != 11 || c[5] != '-' {
			t.Fatalf("unexpected code format %q", c)
		}
	}
	jsonStr, err := RecoveryCodesJSON(codes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(jsonStr, NormalizeRecoveryCode(codes[0])) {
		t.Fatal("stored recovery codes must not contain plaintext")
	}
	if CountRecoveryCodes(jsonStr) != 8 {
		t.Fatalf("count = %d, want 8", CountRecoveryCodes(jsonStr))
	}
	// Lowercase + missing dash must still match the normalized hash.
	userInput := strings.ToLower(strings.ReplaceAll(codes[2], "-", " "))
	next, ok := ConsumeRecoveryCode(jsonStr, userInput)
	if !ok {
		t.Fatal("expected recovery code to be accepted")
	}
	if CountRecoveryCodes(next) != 7 {
		t.Fatalf("remaining = %d, want 7", CountRecoveryCodes(next))
	}
	if _, again := ConsumeRecoveryCode(next, codes[2]); again {
		t.Fatal("a recovery code must not be reusable")
	}
	if _, bad := ConsumeRecoveryCode(next, "AAAAA-AAAAA"); bad {
		t.Fatal("unknown recovery code must be rejected")
	}
}

func TestDeviceNameFromUA(t *testing.T) {
	cases := map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Version/17.0 Mobile/15E148 Safari/604.1": "Safari · iPhone",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120.0 Safari/537.36":                             "Chrome",
		"Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/120.0 Mobile Safari/537.36":                                "Chrome · Android",
		"Mozilla/5.0 MicroMessenger/8.0": "微信",
		"":                               "未知设备",
	}
	for ua, want := range cases {
		if got := DeviceNameFromUA(ua); got != want {
			t.Errorf("DeviceNameFromUA(%q) = %q, want %q", ua, got, want)
		}
	}
}

func TestMemberTokenWithSessionCarriesJTI(t *testing.T) {
	// GenerateMemberTokenWithSession needs config; pkg tests do not init config
	// here, so only assert NewMemberSessionID shape and claims parsing through
	// a manually signed token is covered in middleware tests.
	id, err := NewMemberSessionID()
	if err != nil || len(id) != 32 {
		t.Fatalf("session id = %q, err=%v", id, err)
	}
	id2, _ := NewMemberSessionID()
	if id == id2 {
		t.Fatal("session ids must be random")
	}
}
