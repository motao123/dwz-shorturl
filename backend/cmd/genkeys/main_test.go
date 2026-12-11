package main

import (
	"strings"
	"testing"
)

func TestRandomSecret(t *testing.T) {
	a, err := randomSecret()
	if err != nil {
		t.Fatal(err)
	}
	b, err := randomSecret()
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != keyBytes*2 {
		t.Fatalf("secret length = %d, want %d hex chars", len(a), keyBytes*2)
	}
	if a == b {
		t.Fatal("two generated secrets are identical")
	}
	if strings.Trim(a, "0123456789abcdef") != "" {
		t.Fatalf("secret is not lowercase hex: %q", a)
	}
}
