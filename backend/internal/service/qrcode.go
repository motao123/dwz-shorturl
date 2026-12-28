package service

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"

	"dwz-admin/internal/pkg"
)

// ErrNoQRTarget means none of the requested ids resolved to an exportable link
// (deleted, owned by someone else, or simply unknown).
var ErrNoQRTarget = errors.New("no exportable links")

// ErrTooManyQRTargets is returned before any rendering work happens.
var ErrTooManyQRTargets = errors.New("too many links for qr export")

// QRExportItem is one rendered link: the short code names the file, the URL is
// what gets encoded.
type QRExportItem struct {
	UID string
	URL string
}

// NormalizeQRTargets dedupes the requested ids, preserving order, and enforces
// the per-request cap. The cap is the first thing checked so a huge payload is
// rejected before any per-record lookup.
func NormalizeQRTargets(ids []uint64) ([]uint64, error) {
	seen := make(map[uint64]bool, len(ids))
	out := make([]uint64, 0, len(ids))
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("ids 不能为空")
	}
	if len(out) > pkg.QRMaxBatch {
		return nil, fmt.Errorf("%w（最多 %d 条）", ErrTooManyQRTargets, pkg.QRMaxBatch)
	}
	return out, nil
}

// BuildQRCodeZip renders one file per item (PNG / SVG / PDF according to the
// style format) and packages them into a zip.
//
// Every file is named after the short code (which is already restricted to
// [a-z0-9][a-z0-9_-]{2,15}), so nothing caller-controlled ever becomes a path
// component (no "/", ".", "?" or "%").
func BuildQRCodeZip(items []QRExportItem, style pkg.QRCodeStyle) ([]byte, error) {
	if len(items) == 0 {
		return nil, ErrNoQRTarget
	}
	st, err := pkg.NormalizeQRCodeStyle(style)
	if err != nil {
		return nil, err
	}
	ext := ".png"
	switch st.Format {
	case "svg":
		ext = ".svg"
	case "pdf":
		ext = ".pdf"
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	used := map[string]int{}
	for _, it := range items {
		url := strings.TrimSpace(it.URL)
		if url == "" {
			continue
		}
		name := qrFileName(it.UID, used, ext)
		itemStyle := st
		if itemStyle.Template != "plain" && itemStyle.Template != "" {
			if itemStyle.Title == "" {
				itemStyle.Title = "扫码访问"
			}
			if itemStyle.Caption == "" {
				itemStyle.Caption = url
				if r := []rune(itemStyle.Caption); len(r) > 60 {
					itemStyle.Caption = string(r[:60]) + "…"
				}
			}
		}
		var data []byte
		var rerr error
		switch st.Format {
		case "svg":
			data, rerr = pkg.RenderQRCodeSVG(url, itemStyle)
		case "pdf":
			data, rerr = pkg.RenderQRCodePDF(url, itemStyle)
		default:
			data, rerr = pkg.RenderQRCodePNG(url, st)
		}
		if rerr != nil {
			_ = zw.Close()
			return nil, rerr
		}
		fh := &zip.FileHeader{Name: name, Method: zip.Deflate}
		fh.Modified = time.Now()
		w, err := zw.CreateHeader(fh)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if buf.Len() == 0 {
		return nil, ErrNoQRTarget
	}
	return buf.Bytes(), nil
}

// qrFileName derives a safe, unique zip entry name from the short code.
func qrFileName(uid string, used map[string]int, ext string) string {
	safe := make([]rune, 0, len(uid))
	for _, r := range strings.ToLower(uid) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			safe = append(safe, r)
		}
	}
	base := string(safe)
	if base == "" {
		base = "qrcode"
	}
	used[base]++
	if n := used[base]; n > 1 {
		base = fmt.Sprintf("%s-%d", base, n)
	}
	if ext == "" {
		ext = ".png"
	}
	return base + ext
}

// QRExportFileName is the download name offered to the browser.
func QRExportFileName(now time.Time) string {
	return fmt.Sprintf("qrcodes-%s.zip", now.Format("20060102-150405"))
}
