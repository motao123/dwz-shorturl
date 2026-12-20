package pkg

import (
	"strings"
	"testing"
)

func TestNormalizeIPStorageMode(t *testing.T) {
	cases := map[string]string{
		"":          IPStorageTruncate,
		"full":      IPStorageFull,
		" FULL ":    IPStorageFull,
		"truncate":  IPStorageTruncate,
		"hash":      IPStorageHash,
		"none":      IPStorageNone,
		"bogus":     IPStorageTruncate,
		"anonymize": IPStorageTruncate,
	}
	for in, want := range cases {
		if got := NormalizeIPStorageMode(in); got != want {
			t.Errorf("NormalizeIPStorageMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMaskIP(t *testing.T) {
	if got := MaskIP("203.0.113.45", IPStorageFull, ""); got != "203.0.113.45" {
		t.Errorf("full: got %q", got)
	}
	if got := MaskIP("203.0.113.45", IPStorageTruncate, ""); got != "203.0.113.0" {
		t.Errorf("truncate ipv4: got %q, want 203.0.113.0", got)
	}
	if got := MaskIP("2001:db8:abcd:1234::1", IPStorageTruncate, ""); got != "2001:db8:abcd::" {
		t.Errorf("truncate ipv6: got %q, want 2001:db8:abcd::", got)
	}
	if got := MaskIP("::1", IPStorageTruncate, ""); got != "::" {
		t.Errorf("truncate ipv6 loopback: got %q, want ::", got)
	}
	if got := MaskIP("203.0.113.45", IPStorageNone, ""); got != "" {
		t.Errorf("none: got %q, want empty", got)
	}
	if got := MaskIP("not-an-ip", IPStorageTruncate, ""); got != "" {
		t.Errorf("truncate invalid: got %q, want empty", got)
	}
	if got := MaskIP("not-an-ip", IPStorageFull, ""); got != "not-an-ip" {
		t.Errorf("full invalid should be kept verbatim: got %q", got)
	}

	h1 := MaskIP("203.0.113.45", IPStorageHash, "secret-a")
	h2 := MaskIP("203.0.113.45", IPStorageHash, "secret-a")
	h3 := MaskIP("203.0.113.45", IPStorageHash, "secret-b")
	if !strings.HasPrefix(h1, "h:") || len(h1) != 34 {
		t.Fatalf("hash format: %q", h1)
	}
	if h1 != h2 {
		t.Errorf("hash must be deterministic for the same key: %q vs %q", h1, h2)
	}
	if h1 == h3 {
		t.Errorf("hash must change with the key: %q vs %q", h1, h3)
	}
	if strings.Contains(h1, "203") {
		t.Errorf("hash leaked the address: %q", h1)
	}
}
