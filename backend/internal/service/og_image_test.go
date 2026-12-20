package service

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func tinyPNGDataURL(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestDecodeOGImageDataURL(t *testing.T) {
	raw, mime, err := DecodeOGImageDataURL(tinyPNGDataURL(t))
	if err != nil || mime != "image/png" || len(raw) == 0 {
		t.Fatalf("valid png rejected: mime=%q err=%v", mime, err)
	}
	cases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"svg markup", "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg onload=alert(1)></svg>`))},
		{"mime mismatch", "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nrest"))},
		{"not base64", "data:image/png,abc"},
		{"garbage png", "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("not a real image at all"))},
		{"webp truncated", "data:image/webp;base64," + base64.StdEncoding.EncodeToString([]byte("RIFF\x00\x00\x00\x00WEBP"))},
	}
	for _, tc := range cases {
		if _, _, err := DecodeOGImageDataURL(tc.raw); err == nil {
			t.Errorf("%s: expected rejection", tc.name)
		}
	}
	// Oversized payload is rejected before decoding.
	huge := "data:image/png;base64," + strings.Repeat("A", (OGImageMaxBytes+16)*2)
	if _, _, err := DecodeOGImageDataURL(huge); err == nil || !strings.Contains(err.Error(), "KB") {
		t.Errorf("oversized image should be rejected, got %v", err)
	}
}

func TestOGImageTokenHelpers(t *testing.T) {
	tok, err := NewOGImageToken()
	if err != nil {
		t.Fatal(err)
	}
	if !IsOGImageToken(tok) {
		t.Fatalf("generated token not accepted: %q", tok)
	}
	for _, bad := range []string{"", "short", strings.ToUpper(tok), strings.Repeat("z", 48), tok + "a"} {
		if IsOGImageToken(bad) {
			t.Errorf("bad token accepted: %q", bad)
		}
	}
}
