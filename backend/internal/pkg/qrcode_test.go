package pkg

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 220, G: 40, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestNormalizeQRCodeStyleDefaultsAndRanges(t *testing.T) {
	st, err := NormalizeQRCodeStyle(QRCodeStyle{})
	if err != nil {
		t.Fatalf("empty style must be accepted with defaults: %v", err)
	}
	if st.Size != QRDefaultSize || st.Level != "M" || st.Foreground != QRDefaultFGColor || st.Background != QRDefaultBGColor {
		t.Fatalf("unexpected defaults: %+v", st)
	}
	for _, bad := range []QRCodeStyle{
		{Size: QRMinSize - 1},
		{Size: QRMaxSize + 1},
		{Margin: -1},
		{Margin: QRMaxMargin + 1},
		{Foreground: "black"},
		{Foreground: "#12345"},
		{Foreground: "#gggggg"},
		{Foreground: "#112233", Background: "#112233"},
		{Foreground: "#112233", Background: "#11223"},
		{Foreground: "#112233", Background: "#1122345"},
		{Level: "X"},
	} {
		if _, err := NormalizeQRCodeStyle(bad); err == nil {
			t.Errorf("style %+v must be rejected", bad)
		}
	}
	ok, err := NormalizeQRCodeStyle(QRCodeStyle{Size: 512, Margin: 4, Foreground: "#00FF00", Background: "#FFFFFF", Level: "h"})
	if err != nil || ok.Level != "H" || ok.Size != 512 || ok.Margin != 4 {
		t.Fatalf("valid style rejected: %+v %v", ok, err)
	}
}

func TestValidateLogoImage(t *testing.T) {
	if err := ValidateLogoImage(nil); err != nil {
		t.Fatalf("no logo must be allowed: %v", err)
	}
	pngData := testPNG(t, 16, 16)
	if err := ValidateLogoImage(pngData); err != nil {
		t.Fatalf("valid png rejected: %v", err)
	}
	// SVG is a script carrier and must never pass, even though it sniffs as text.
	if err := ValidateLogoImage([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)); err == nil {
		t.Error("svg logo must be rejected")
	}
	if err := ValidateLogoImage([]byte("GIF89a")); err == nil {
		t.Error("truncated gif must be rejected")
	}
	big := bytes.Repeat([]byte{0x89, 'P', 'N', 'G'}, (QRMaxLogoBytes>>2)+2)
	if err := ValidateLogoImage(big); err == nil {
		t.Error("oversized logo must be rejected")
	}
	// A huge-but-valid png exceeds the pixel cap.
	if err := ValidateLogoImage(testPNG(t, QRMaxLogoPixels+1, 4)); err == nil {
		t.Error("logo exceeding the pixel cap must be rejected")
	}
}

func TestDecodeLogoDataURLRejectsRemoteFetch(t *testing.T) {
	for _, raw := range []string{
		"https://evil.example/logo.png",
		"http://127.0.0.1:8080/logo.png",
		"data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=",
		"data:image/png;base64,not-base64!!",
		"data:image/png,raw-not-base64",
		"AAA",
	} {
		if _, err := DecodeLogoDataURL(raw); err == nil {
			t.Errorf("logo %q must be rejected", raw)
		}
	}
	if b, err := DecodeLogoDataURL(""); err != nil || b != nil {
		t.Fatalf("empty logo must pass through: %v %v", b, err)
	}
	b64 := base64.StdEncoding.EncodeToString(testPNG(t, 8, 8))
	got, err := DecodeLogoDataURL("data:image/png;base64," + b64)
	if err != nil || len(got) == 0 {
		t.Fatalf("data URL rejected: %v", err)
	}
	if got2, err := DecodeLogoDataURL(b64); err != nil || len(got2) != len(got) {
		t.Fatalf("bare base64 must decode identically: %v", err)
	}
}

func TestRenderQRCodePNG(t *testing.T) {
	out, err := RenderQRCodePNG("https://example.com/abc123", QRCodeStyle{Size: 256, Margin: 2, Foreground: "#112233", Background: "#ffffff", Level: "M"})
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("output is not a valid png: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 256 || b.Dy() != 256 {
		t.Fatalf("size = %dx%d, want 256x256", b.Dx(), b.Dy())
	}
	// The requested foreground colour must actually appear, and the corner
	// module must honour the quiet zone.
	foundFG := false
	for y := 0; y < 256 && !foundFG; y++ {
		for x := 0; x < 256; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if uint8(r>>8) == 0x11 && uint8(g>>8) == 0x22 && uint8(b>>8) == 0x33 {
				foundFG = true
				break
			}
		}
	}
	if !foundFG {
		t.Error("custom foreground colour never used")
	}
	r, g, b, _ := img.At(0, 0).RGBA()
	if uint8(r>>8) != 0xff || uint8(g>>8) != 0xff || uint8(b>>8) != 0xff {
		t.Error("quiet zone must be background coloured")
	}

	if _, err := RenderQRCodePNG("   ", QRCodeStyle{}); err == nil {
		t.Error("blank content must be rejected")
	}
	if _, err := RenderQRCodePNG("x", QRCodeStyle{Size: 999999}); err == nil {
		t.Error("out-of-range size must be rejected")
	}
}

func TestRenderQRCodePNGWithLogo(t *testing.T) {
	plain, err := RenderQRCodePNG("https://example.com/abc123", QRCodeStyle{Size: 384, Level: "H"})
	if err != nil {
		t.Fatal(err)
	}
	withLogo, err := RenderQRCodePNG("https://example.com/abc123", QRCodeStyle{Size: 384, Level: "H", Logo: testPNG(t, 32, 32)})
	if err != nil {
		t.Fatalf("logo render failed: %v", err)
	}
	if bytes.Equal(plain, withLogo) {
		t.Fatal("logo did not change the output")
	}
	img, err := png.Decode(bytes.NewReader(withLogo))
	if err != nil {
		t.Fatal(err)
	}
	cx, cy := 192, 192
	r, g, b, _ := img.At(cx, cy).RGBA()
	if uint8(r>>8) != 220 || uint8(g>>8) != 40 || uint8(b>>8) != 40 {
		t.Errorf("logo centre = (%d,%d,%d), want the logo pixel colour", uint8(r>>8), uint8(g>>8), uint8(b>>8))
	}
	// Invalid logo bytes are rejected at validation time, not silently ignored.
	if _, err := RenderQRCodePNG("https://example.com/x", QRCodeStyle{Size: 256, Logo: []byte("nope")}); err == nil || !strings.Contains(err.Error(), "invalid qr style") {
		t.Errorf("invalid logo must fail validation, got %v", err)
	}
}

func TestRenderQRCodeSVG(t *testing.T) {
	style := QRCodeStyle{
		Size: 320, Margin: 2, Foreground: "#112233", Background: "#ffffff", Level: "H",
		Format: "svg", Template: "card", Shape: "dots",
		Title: "活动 <扫码>", Caption: "https://example.com/a?b=1&c=2",
		Logo: testPNG(t, 32, 32),
	}
	out, err := RenderQRCodeSVG("https://example.com/abc123", style)
	if err != nil {
		t.Fatalf("svg render: %v", err)
	}
	svg := string(out)
	for _, want := range []string{
		`<svg xmlns="http://www.w3.org/2000/svg"`,
		`viewBox="0 0 `, `<circle `, `活动 &lt;扫码&gt;`,
		`https://example.com/a?b=1&amp;c=2`, `<image `, `data:image/png;base64,`,
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("svg missing %q", want)
		}
	}
	if strings.Contains(svg, "<script") {
		t.Error("svg must not contain scripts")
	}

	// rounded + poster
	poster, err := RenderQRCodeSVG("https://example.com/abc123", QRCodeStyle{Format: "svg", Template: "poster", Shape: "rounded", Title: "海报"})
	if err != nil {
		t.Fatalf("poster render: %v", err)
	}
	if !strings.Contains(string(poster), "rx=\"0.32\"") || !strings.Contains(string(poster), "#155eef") {
		t.Error("poster/rounded shape markers missing")
	}

	for _, st := range []QRCodeStyle{
		{Format: "bmp"},
		{Template: "flyer"},
		{Shape: "triangle"},
		{Title: strings.Repeat("长", 61)},
		{Caption: strings.Repeat("长", 121)},
	} {
		if _, err := RenderQRCodeSVG("https://example.com/x", st); err == nil {
			t.Errorf("invalid style %+v should be rejected", st)
		}
	}
	if _, err := RenderQRCodeSVG("  ", QRCodeStyle{}); err == nil {
		t.Error("empty content must be rejected")
	}
}

func TestRenderQRCodePDF(t *testing.T) {
	out, err := RenderQRCodePDF("https://example.com/abc123", QRCodeStyle{Size: 256, Level: "M", Format: "pdf"})
	if err != nil {
		t.Fatalf("pdf render: %v", err)
	}
	pdf := string(out)
	for _, want := range []string{"%PDF-1.4", "/Type /Catalog", "/Subtype /Image", "/Filter /DCTDecode", "startxref", "%%EOF"} {
		if !strings.Contains(pdf, want) {
			t.Errorf("pdf missing %q", want)
		}
	}
	if !strings.HasPrefix(pdf, "%PDF-1.4") || !strings.HasSuffix(strings.TrimSpace(pdf), "%%EOF") {
		t.Error("pdf header/footer malformed")
	}
	// xref offset must point at the literal xref table.
	idx := strings.LastIndex(pdf, "startxref")
	if idx < 0 {
		t.Fatal("missing startxref")
	}
	var off int
	if _, err := fmt.Sscanf(pdf[idx:], "startxref\n%d", &off); err != nil {
		t.Fatalf("parse startxref: %v", err)
	}
	if off <= 0 || off >= len(pdf) || !strings.HasPrefix(pdf[off:], "xref") {
		t.Errorf("startxref offset %d does not point at xref table", off)
	}
	if _, err := RenderQRCodePDF("   ", QRCodeStyle{}); err == nil {
		t.Error("empty content must be rejected")
	}
}
