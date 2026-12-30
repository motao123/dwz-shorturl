package pkg

import (
	"strings"
	"testing"
)

func TestNotifyConfigEncryptRoundTrip(t *testing.T) {
	plain := `{"url":"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc","at_all":true}`
	secret := "member-secret-0123456789abcdef"
	enc, err := NotifyConfigEncrypt(plain, secret)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if !strings.HasPrefix(enc, "v1:") || strings.Contains(enc, "qyapi") {
		t.Fatalf("unexpected ciphertext: %q", enc)
	}
	dec, err := NotifyConfigDecrypt(enc, secret)
	if err != nil || dec != plain {
		t.Fatalf("decrypt = %q, %v; want %q", dec, err, plain)
	}
	if _, err := NotifyConfigDecrypt(enc, "other-secret"); err == nil {
		t.Fatal("decrypt with wrong secret must fail")
	}
	if _, err := NotifyConfigDecrypt("v1:not-base64", secret); err == nil {
		t.Fatal("tampered ciphertext must fail")
	}
	if _, err := NotifyConfigEncrypt("", secret); err == nil {
		t.Fatal("empty config must fail")
	}
	if _, err := NotifyConfigEncrypt("{}", ""); err == nil {
		t.Fatal("empty member secret must fail")
	}
}

func TestNotifyGatewayTokenStableAndKeyed(t *testing.T) {
	a := NotifyGatewayToken("secret-a")
	b := NotifyGatewayToken("secret-a")
	c := NotifyGatewayToken("secret-b")
	if len(a) != 64 || a != b || a == c {
		t.Fatalf("tokens not stable/keyed: %q %q %q", a, b, c)
	}
	if NotifyGatewayToken("") != "" {
		t.Fatal("empty secret must produce empty token")
	}
}
