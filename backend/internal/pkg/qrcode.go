package pkg

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"net/http"
	"strings"
	"unicode/utf8"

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
	// v1.31: output format (png default / svg / pdf), SVG template
	// (plain / card / poster) and module shape (square / rounded / dots).
	Format   string
	Template string
	Shape    string
	// Title / Caption are rendered by the SVG card and poster templates.
	Title   string
	Caption string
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
	out.Format = strings.ToLower(strings.TrimSpace(out.Format))
	if out.Format == "" {
		out.Format = "png"
	}
	switch out.Format {
	case "png", "svg", "pdf":
	default:
		return out, fmt.Errorf("%w: 导出格式只能是 png/svg/pdf", ErrQRInvalidStyle)
	}
	out.Template = strings.ToLower(strings.TrimSpace(out.Template))
	if out.Template == "" {
		out.Template = "plain"
	}
	switch out.Template {
	case "plain", "card", "poster":
	default:
		return out, fmt.Errorf("%w: 二维码模板只能是 plain/card/poster", ErrQRInvalidStyle)
	}
	out.Shape = strings.ToLower(strings.TrimSpace(out.Shape))
	if out.Shape == "" {
		out.Shape = "square"
	}
	switch out.Shape {
	case "square", "rounded", "dots":
	default:
		return out, fmt.Errorf("%w: 二维码样式只能是 square/rounded/dots", ErrQRInvalidStyle)
	}
	out.Title = strings.TrimSpace(out.Title)
	out.Caption = strings.TrimSpace(out.Caption)
	if utf8.RuneCountInString(out.Title) > 60 {
		return out, fmt.Errorf("%w: 二维码标题不能超过 60 个字符", ErrQRInvalidStyle)
	}
	if utf8.RuneCountInString(out.Caption) > 120 {
		return out, fmt.Errorf("%w: 二维码说明不能超过 120 个字符", ErrQRInvalidStyle)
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

// RenderQRCodeSVG renders a vector SVG QR code (v1.31). The SVG uses a
// module-unit viewBox so it stays crisp at any print size; Shape selects
// square / rounded / dot modules and Template adds a card / poster frame with
// the optional Title / Caption text. A centre logo is embedded as a base64
// raster data URI (never fetched remotely).
func RenderQRCodeSVG(content string, style QRCodeStyle) ([]byte, error) {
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

	title := st.Title
	caption := st.Caption
	if st.Template == "card" && title == "" {
		title = "扫码访问"
	}
	if (st.Template == "card" || st.Template == "poster") && caption == "" {
		caption = content
		if utf8.RuneCountInString(caption) > 60 {
			caption = string([]rune(caption)[:60]) + "…"
		}
	}
	// Plain SVG only renders text when the caller explicitly provides it.
	if st.Template == "plain" && title == "" && caption == "" {
		caption = ""
	}

	const pad = 4.0
	qrX, qrY := 0.0, 0.0
	var widthUnits, heightUnits float64
	titleY, captionY := 0.0, 0.0
	switch st.Template {
	case "card":
		qrX, qrY = pad, pad
		widthUnits = float64(total) + 2*pad
		heightUnits = widthUnits + 10
		titleY = widthUnits - 0.6
		captionY = widthUnits + 4.6
	case "poster":
		widthUnits = float64(total) + 14
		qrX, qrY = 7, 12
		heightUnits = qrY + float64(total) + 10
		titleY = 6.6
		captionY = qrY + float64(total) + 4.4
	default:
		widthUnits = float64(total)
		cursor := float64(total)
		if title != "" {
			titleY = cursor + 3.5
			cursor += 5.5
		}
		if caption != "" {
			captionY = cursor + 2.9
			cursor += 4.2
		}
		heightUnits = cursor
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %.2f %.2f" role="img" aria-label="QR code">`,
		st.Size, int(math.Round(float64(st.Size)*heightUnits/widthUnits)), widthUnits, heightUnits)
	switch st.Template {
	case "card":
		fmt.Fprintf(&b, `<rect x="0.15" y="0.15" width="%.2f" height="%.2f" rx="2" fill="%s" stroke="%s" stroke-width="0.3"/>`,
			widthUnits-0.3, heightUnits-0.3, html.EscapeString(st.Background), html.EscapeString(st.Foreground))
	case "poster":
		fmt.Fprintf(&b, `<rect x="0" y="0" width="%.2f" height="%.2f" rx="1.6" fill="#155eef"/>`, widthUnits, heightUnits)
		fmt.Fprintf(&b, `<rect x="2.4" y="9.4" width="%.2f" height="%.2f" rx="1.8" fill="%s"/>`,
			widthUnits-4.8, heightUnits-11.8, html.EscapeString(st.Background))
	default:
		fmt.Fprintf(&b, `<rect x="0" y="0" width="%.2f" height="%.2f" fill="%s"/>`, widthUnits, heightUnits, html.EscapeString(st.Background))
	}
	// QR background (quiet zone) + modules.
	fmt.Fprintf(&b, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="%s"/>`,
		qrX, qrY, float64(total), float64(total), html.EscapeString(st.Background))
	for y := 0; y < modules; y++ {
		for x := 0; x < modules; x++ {
			if !isDark(code, bounds.Min.X+x, bounds.Min.Y+y) {
				continue
			}
			mx := qrX + float64(st.Margin+x)
			my := qrY + float64(st.Margin+y)
			switch st.Shape {
			case "dots":
				fmt.Fprintf(&b, `<circle cx="%.2f" cy="%.2f" r="0.44" fill="%s"/>`, mx+0.5, my+0.5, html.EscapeString(st.Foreground))
			case "rounded":
				fmt.Fprintf(&b, `<rect x="%.2f" y="%.2f" width="0.96" height="0.96" rx="0.32" fill="%s"/>`, mx+0.02, my+0.02, html.EscapeString(st.Foreground))
			default:
				fmt.Fprintf(&b, `<rect x="%.2f" y="%.2f" width="1" height="1" fill="%s"/>`, mx, my, html.EscapeString(st.Foreground))
			}
		}
	}
	if len(st.Logo) > 0 {
		side := float64(total) * 0.28
		plate := side * 1.28
		cx := qrX + float64(total)/2
		cy := qrY + float64(total)/2
		fmt.Fprintf(&b, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" rx="0.8" fill="#ffffff"/>`,
			cx-plate/2, cy-plate/2, plate, plate)
		mime := http.DetectContentType(st.Logo)
		dataURI := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(st.Logo)
		fmt.Fprintf(&b, `<image x="%.2f" y="%.2f" width="%.2f" height="%.2f" href="%s" preserveAspectRatio="xMidYMid meet"/>`,
			cx-side/2, cy-side/2, side, side, html.EscapeString(dataURI))
	}
	fonts := `-apple-system,BlinkMacSystemFont,'Segoe UI','PingFang SC','Microsoft YaHei',sans-serif`
	if title != "" {
		titleColor := "#101828"
		if st.Template == "poster" {
			titleColor = "#ffffff"
		}
		fmt.Fprintf(&b, `<text x="%.2f" y="%.2f" text-anchor="middle" font-family="%s" font-size="%.2f" font-weight="700" fill="%s">%s</text>`,
			widthUnits/2, titleY, fonts, titleFontSize(st.Template), html.EscapeString(title), titleColor)
	}
	if caption != "" {
		captionColor := "#667085"
		if st.Template == "poster" {
			captionColor = "#475467"
		}
		fmt.Fprintf(&b, `<text x="%.2f" y="%.2f" text-anchor="middle" font-family="%s" font-size="1.55" fill="%s">%s</text>`,
			widthUnits/2, captionY, fonts, captionColor, html.EscapeString(caption))
	}
	b.WriteString(`</svg>`)
	return []byte(b.String()), nil
}

func titleFontSize(template string) float64 {
	switch template {
	case "poster":
		return 3.4
	case "card":
		return 2.5
	default:
		return 2.0
	}
}

// RenderQRCodePDF renders a single-page PDF with the QR code embedded as a
// high-quality JPEG image. The page is sized to the QR plus a 24pt margin so it
// prints on labels/posters without cropping. PDF keeps a flat raster layout;
// use the SVG templates for vector card/poster artwork.
func RenderQRCodePDF(content string, style QRCodeStyle) ([]byte, error) {
	if strings.TrimSpace(content) == "" {
		return nil, fmt.Errorf("%w: 二维码内容为空", ErrQRInvalidStyle)
	}
	pngStyle := style
	pngStyle.Format = "png"
	pngBytes, err := RenderQRCodePNG(content, pngStyle)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, err
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, img, &jpeg.Options{Quality: 92}); err != nil {
		return nil, err
	}
	w := float64(img.Bounds().Dx())
	h := float64(img.Bounds().Dy())
	const margin = 24.0
	pageW, pageH := w+2*margin, h+2*margin
	contentStream := fmt.Sprintf("q\n%.2f 0 0 %.2f %.2f %.2f cm\n/Im0 Do\nQ\n", w, h, margin, margin)

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, 0, 6)
	writeObj := func(body string, stream []byte) {
		offsets = append(offsets, buf.Len())
		buf.WriteString(body)
		if stream != nil {
			buf.WriteString("stream\n")
			buf.Write(stream)
			buf.WriteString("\nendstream\n")
		}
		buf.WriteString("endobj\n")
	}
	writeObj("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\n", nil)
	writeObj("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\n", nil)
	writeObj(fmt.Sprintf("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 5 0 R >>\n", pageW, pageH), nil)
	writeObj(fmt.Sprintf("4 0 obj\n<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\n",
		img.Bounds().Dx(), img.Bounds().Dy(), jpg.Len()), jpg.Bytes())
	writeObj(fmt.Sprintf("5 0 obj\n<< /Length %d >>\n", len(contentStream)), []byte(contentStream))

	xrefPos := buf.Len()
	buf.WriteString("xref\n0 6\n")
	buf.WriteString("0000000000 65535 f \n")
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefPos)
	return buf.Bytes(), nil
}
