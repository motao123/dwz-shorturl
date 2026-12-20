package handler

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProbeGeoIPMissing(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.db")
	res := probeGeoIP(missing, []string{filepath.Join(dir, "other.db")})
	if res.Ready || res.Exists || res.Error == "" {
		t.Fatalf("expected not ready with error, got %+v", res)
	}
	if res.ConfiguredPath != missing {
		t.Fatalf("configured path not echoed: %+v", res)
	}
}

func TestProbeGeoIPCorrupt(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "ip2region.db")
	if err := os.WriteFile(bad, []byte("not a real ip2region database"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := probeGeoIP("", []string{bad})
	if res.Ready {
		t.Fatalf("corrupt db must not be ready: %+v", res)
	}
	if !res.Exists || res.SizeBytes == 0 || res.Error == "" {
		t.Fatalf("expected exists with load error, got %+v", res)
	}
}
