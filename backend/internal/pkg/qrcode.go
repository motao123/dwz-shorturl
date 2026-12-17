package pkg

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"net/http"
	"strings"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/qr"
)

// Limits for the QR export. They are constants rather than operator tunables so
// the worst case of a single request stays bounded (count × pixel count).
const (
	QRMaxBatch       = 50
	QRMinSize        = 128
	QRMaxSize        = 1024
	QRMaxMargin      = 10
	QRDefaultSize    = 320
	QRDefaultMargin  = 2
	QRMaxLogoBytes   = 256 << 10
	QRMaxLogoPixels  = 2048
	QRDefaultFGColor = "#000000"
	QRDefaultBGColor = "#ffffff"
)

// ErrQRInvalidStyle wraps every style/logo validation failure so handlers can
// answer 422 instead of 500.
var ErrQRInvalidStyle = errors.New("invalid qr style")

// QRCodeStyle is the operator-facing customisation of a generated QR code.
type QRCodeStyle struct {
	Size       int    // rendered width/height in px
	Margin     int    // quiet zone in modules
	Foreground string // #RRGGBB
	Background string // #RRGGBB
	// Level is the error correction level: L, M, Q or H. A centre logo covers
	// modules, so H is recommended when a logo is used.
	Level string
	// Logo holds decoded image bytes (png/jpeg/gif). It is never fetched from a
	// URL: callers can only supply bytes, which removes the SSRF surface a
	// "logo_url" field would have created.
	Logo []byte
}

// NormalizeQRCodeStyle fills defaults and validates every field.
func NormalizeQRCodeStyle(in QRCodeStyle) (QRCodeStyle, error) {
	out := in
	if out.Size == 0 {
		out.Size = QRDefaultSize
	}
	if out.Size < QRMinSize || out.Size > QRMaxSize {
		return out, fmt.Errorf("%w: 尺寸需在 %d-%d 之间", ErrQRInvalidStyle, QRMinSize, QRMaxSize)
	}
	if out.Margin < 0 || out.Margin > QRMaxMargin {
		return out, fmt.Errorf("%w: 边距需在 0-%d 之间", ErrQRInvalidStyle, QRMaxMargin)
	}
	if out.Foreground == "" {
		out.Foreground = QRDefaultFGColor
	}
	if out.Background == "" {
		out.Background = QRDefaultBGColor
	}
	if !isHexColor(out.Foreground) || !isHexColor(out.Background) {
		return out, fmt.Errorf("%w: 颜色必须是 #RRGGBB", ErrQRInvalidStyle)
	}
	if strings.EqualFold(out.Foreground, out.Background) {
		return out, fmt.Errorf("%w: 前景色与背景色不能相同", ErrQRInvalidStyle)
	}
	out.Level = strings.ToUpper(strings.TrimSpace(out.Level))
	if out.Level == "" {
		out.Level = "M"
	}
	switch out.Level {
	case "L", "M", "Q", "H":
	default:
		return out, fmt.Errorf("%w: 纠错级别只能是 L/M/Q/H", ErrQRInvalidStyle)
	}
	if err := ValidateLogoImage(out.Logo); err != nil {
		return out, err
	}
	return out, nil
}

func isHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// ValidateLogoImage accepts empty (no logo) or a small, well-formed raster image.
// SVG is rejected on purpose: it is a script carrier, and the composite path
// only understands raster formats anyway.
func ValidateLogoImage(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if len(data) > QRMaxLogoBytes {
		return fmt.Errorf("%w: Logo 图片不能超过 %dKB", ErrQRInvalidStyle, QRMaxLogoBytes>>10)
	}
	ct := http.DetectContentType(data)
	switch ct {
	case "image/png", "image/jpeg", "image/gif":
	default:
		return fmt.Errorf("%w: Logo 仅支持 PNG/JPEG/GIF 图片", ErrQRInvalidStyle)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%w: Logo 图片无法解析", ErrQRInvalidStyle)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > QRMaxLogoPixels || cfg.Height > QRMaxLogoPixels {
		return fmt.Errorf("%w: Logo 尺寸过大（最大 %dx%d）", ErrQRInvalidStyle, QRMaxLogoPixels, QRMaxLogoPixels)
	}
	return nil
}

// DecodeLogoDataURL accepts "data:image/...;base64,<b64>" or bare base64.
// Any URL-looking value is rejected: the server only ever consumes bytes the
// caller uploaded, never fetches a remote logo (no SSRF).
func DecodeLogoDataURL(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if strings.Contains(raw, "://") {
		return nil, fmt.Errorf("%w: 不接受远程 Logo 地址，请直接上传图片", ErrQRInvalidStyle)
	}
	if strings.HasPrefix(strings.ToLower(raw), "data:") {
		idx := strings.Index(raw, ",")
		if idx < 0 || !strings.Contains(strings.ToLower(raw[:idx]), ";base64") {
			return nil, fmt.Errorf("%w: Logo data URL 必须是 base64 编码", ErrQRInvalidStyle)
		}
		raw = raw[idx+1:]
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("%w: Logo base64 解码失败", ErrQRInvalidStyle)
	}
	if err := ValidateLogoImage(data); err != nil {
		return nil, err
	}
	return data, nil
}

func qrErrorCorrection(level string) qr.ErrorCorrectionLevel {
	switch strings.ToUpper(level) {
	case "L":
		return qr.L
	case "Q":
		return qr.Q
	case "H":
		return qr.H
	default:
		return qr.M
	}
}

func parseHexColor(s string) color.RGBA {
	var r, g, b uint8
	_, _ = fmt.Sscanf(s[1:], "%02x%02x%02x", &r, &g, &b)
	return color.RGBA{R: r, G: g, B: b, A: 255}
}

// RenderQRCodePNG renders content as a PNG QR code using the given style.
func RenderQRCodePNG(content string, style QRCodeStyle) ([]byte, error) {
	if strings.TrimSpace(content) == "" {
		return nil, fmt.Errorf("%w: 二维码内容为空", ErrQRInvalidStyle)
	}
	st, err := NormalizeQRCodeStyle(style)
	if err != nil {
		return nil, err
	}
	code, err := qr.Encode(content, qrErrorCorrection(st.Level), qr.Auto)
	if err != nil {
		return nil, err
	}
	bounds := code.Bounds()
	modules := bounds.Dx()
	total := modules + 2*st.Margin
	// Integer module size keeps every module identical; a fractional scale makes
	// the code harder to scan. The canvas is then padded to exactly st.Size.
	scale := st.Size / total
	if scale < 1 {
		scale = 1
	}
	side := total * scale
	if side > st.Size {
		side = st.Size
	}

	fg := parseHexColor(st.Foreground)
	bg := parseHexColor(st.Background)
	canvas := image.NewRGBA(image.Rect(0, 0, st.Size, st.Size))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)

	offset := (st.Size - side) / 2
	for y := 0; y < modules; y++ {
		for x := 0; x < modules; x++ {
			if isDark(code, bounds.Min.X+x, bounds.Min.Y+y) {
				rect := image.Rect(
					offset+(x+st.Margin)*scale,
					offset+(y+st.Margin)*scale,
					offset+(x+st.Margin+1)*scale,
					offset+(y+st.Margin+1)*scale,
				)
				draw.Draw(canvas, rect, &image.Uniform{C: fg}, image.Point{}, draw.Src)
			}
		}
	}

	if len(st.Logo) > 0 {
		if err := drawLogo(canvas, st.Logo); err != nil {
			return nil, err
		}
	}
	return encodePNG(canvas)
}

func isDark(code barcode.Barcode, x, y int) bool {
	r, g, b, _ := code.At(x, y).RGBA()
	return r+g+b < 0x18000
}

// drawLogo composites the logo at the centre, on a small light plate so the
// code keeps a clean margin around the artwork.
func drawLogo(canvas *image.RGBA, logo []byte) error {
	img, err := decodeLogo(logo)
	if err != nil {
		return err
	}
	side := logoBoxSide(canvas.Bounds().Dx())
	plate := logoBoxSide(side) // the plate is larger than the logo itself
	cx, cy := canvas.Bounds().Dx()/2, canvas.Bounds().Dy()/2
	plateRect := image.Rect(cx-plate/2, cy-plate/2, cx-plate/2+plate, cy-plate/2+plate)
	draw.Draw(canvas, plateRect, image.NewUniform(color.White), image.Point{}, draw.Src)

	lb := img.Bounds()
	srcW, srcH := lb.Dx(), lb.Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil
	}
	// Fit inside a square of `side`, preserving aspect ratio.
	w, h := side, side
	if srcW > srcH {
		h = side * srcH / srcW
	} else if srcH > srcW {
		w = side * srcW / srcH
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	left, top := cx-w/2, cy-h/2
	// Nearest-neighbour scaling: the logo is a small icon on a lossless code, so
	// resampling quality is irrelevant and a hand-rolled loop avoids pulling in
	// golang.org/x/image just for this.
	for y := 0; y < h; y++ {
		sy := lb.Min.Y + y*srcH/h
		for x := 0; x < w; x++ {
			sx := lb.Min.X + x*srcW/w
			src := color.NRGBAModel.Convert(img.At(sx, sy)).(color.NRGBA)
			if src.A == 0 {
				continue
			}
			canvas.Set(left+x, top+y, alphaOver(src, canvas.RGBAAt(left+x, top+y)))
		}
	}
	return nil
}

// alphaOver composites src over dst using the source-over operator.
func alphaOver(src color.NRGBA, dst color.RGBA) color.RGBA {
	if src.A == 255 {
		return color.RGBA{R: src.R, G: src.G, B: src.B, A: 255}
	}
	a := uint32(src.A)
	outA := a + uint32(dst.A)*(255-a)/255
	if outA == 0 {
		return color.RGBA{}
	}
	blend := func(s, d uint8) uint8 {
		return uint8((uint32(s)*a + uint32(d)*uint32(dst.A)*(255-a)/255) / outA)
	}
	return color.RGBA{R: blend(src.R, dst.R), G: blend(src.G, dst.G), B: blend(src.B, dst.B), A: uint8(outA)}
}

func logoBoxSide(size int) int {
	s := int(math.Round(float64(size) * 0.34))
	if s < 8 {
		s = 8
	}
	return s
}

func decodeLogo(data []byte) (image.Image, error) {
	ct := http.DetectContentType(data)
	switch ct {
	case "image/png":
		return png.Decode(bytes.NewReader(data))
	case "image/jpeg":
		return jpeg.Decode(bytes.NewReader(data))
	case "image/gif":
		return gif.Decode(bytes.NewReader(data))
	}
	return nil, fmt.Errorf("%w: Logo 仅支持 PNG/JPEG/GIF 图片", ErrQRInvalidStyle)
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
