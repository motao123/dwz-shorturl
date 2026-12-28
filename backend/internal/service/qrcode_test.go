package service

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
)

// seedQRLinks stores n links directly in the mock repo, bypassing Create's
// hash bookkeeping (the QR path only ever calls FindByID).
func seedQRLinks(m *mockShortRepo, n int) []uint64 {
	ids := make([]uint64, 0, n)
	for i := 0; i < n; i++ {
		id := uint64(1000 + i)
		m.records[id] = &model.ShortUrl{
			ID:       id,
			UID:      uidSeq(i),
			LongURL:  "https://example.com/page/" + uidSeq(i),
			ShortURL: "https://s.example.com/" + uidSeq(i),
			Status:   1,
		}
		ids = append(ids, id)
	}
	return ids
}

func uidSeq(i int) string {
	const alphabet = "abcde010101"
	out := make([]byte, 6)
	for j := 0; j < 6; j++ {
		out[j] = alphabet[(i*7+j*3)%len(alphabet)]
	}
	// Make it unique per index by encoding i into the last two bytes.
	out[4] = alphabet[(i/10)%len(alphabet)]
	out[5] = alphabet[i%len(alphabet)]
	return string(out)
}

func TestNormalizeQRTargets(t *testing.T) {
	ids, err := NormalizeQRTargets([]uint64{3, 1, 3, 0, 2})
	if err != nil || len(ids) != 3 || ids[0] != 3 || ids[1] != 1 || ids[2] != 2 {
		t.Fatalf("dedupe/order broken: %v %v", ids, err)
	}
	if _, err := NormalizeQRTargets(nil); err == nil {
		t.Error("empty ids must be rejected")
	}
	if _, err := NormalizeQRTargets([]uint64{0, 0}); err == nil {
		t.Error("only-zero ids must be rejected")
	}
	many := make([]uint64, pkg.QRMaxBatch+1)
	for i := range many {
		many[i] = uint64(i + 1)
	}
	if _, err := NormalizeQRTargets(many); !errors.Is(err, ErrTooManyQRTargets) {
		t.Errorf("over-cap ids must return ErrTooManyQRTargets, got %v", err)
	}
	if _, err := NormalizeQRTargets(many[:pkg.QRMaxBatch]); err != nil {
		t.Errorf("exactly at cap must pass, got %v", err)
	}
}

func TestBuildQRCodeZipContents(t *testing.T) {
	items := []QRExportItem{
		{UID: "abc123", URL: "https://s.example.com/abc123"},
		{UID: "abc123", URL: "https://s.example.com/abc123"}, // duplicate name must not collide
		{UID: "../evil/x", URL: "https://s.example.com/evil"},
	}
	out, err := BuildQRCodeZip(items, pkg.QRCodeStyle{Size: 200})
	if err != nil {
		t.Fatalf("zip build failed: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out), int64(len(out)))
	if err != nil {
		t.Fatalf("not a valid zip: %v", err)
	}
	if len(zr.File) != 3 {
		t.Fatalf("file count = %d, want 3", len(zr.File))
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		if names[f.Name] {
			t.Errorf("duplicate entry name %q", f.Name)
		}
		names[f.Name] = true
		if strings.ContainsAny(f.Name, "/\\") {
			t.Errorf("entry name %q must not contain a path separator", f.Name)
		}
		if !strings.HasSuffix(f.Name, ".png") {
			t.Errorf("entry %q must be a .png", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		buf := new(bytes.Buffer)
		if _, err := buf.ReadFrom(rc); err != nil {
			t.Fatal(err)
		}
		rc.Close()
		if sig := buf.Bytes(); len(sig) < 8 || sig[1] != 'P' || sig[2] != 'N' || sig[3] != 'G' {
			t.Errorf("entry %q is not a PNG", f.Name)
		}
	}
	if !names["abc123.png"] || !names["abc123-2.png"] {
		t.Errorf("unexpected entry names: %v", names)
	}

	if _, err := BuildQRCodeZip(nil, pkg.QRCodeStyle{}); !errors.Is(err, ErrNoQRTarget) {
		t.Errorf("empty items must return ErrNoQRTarget, got %v", err)
	}
	if _, err := BuildQRCodeZip([]QRExportItem{{UID: "abc123", URL: "https://x.example/a"}}, pkg.QRCodeStyle{Size: 999999}); !errors.Is(err, pkg.ErrQRInvalidStyle) {
		t.Errorf("invalid style must return ErrQRInvalidStyle, got %v", err)
	}
}

func TestShortUrlServiceExportQRCodes(t *testing.T) {
	repo := newMockShortRepo()
	svc := buildService(repo, &mockDomainRepo{})
	ids := seedQRLinks(repo, 2)

	out, err := svc.ExportQRCodes([]uint64{ids[0], ids[1], 999999}, pkg.QRCodeStyle{Size: 256, Level: "H"})
	if err != nil {
		t.Fatalf("export failed: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out), int64(len(out)))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 2 {
		t.Fatalf("unknown id must be skipped, got %d entries", len(zr.File))
	}

	// Over-cap requests are refused before any rendering.
	many := make([]uint64, pkg.QRMaxBatch+5)
	for i := range many {
		many[i] = uint64(i + 1)
	}
	if _, err := svc.ExportQRCodes(many, pkg.QRCodeStyle{Size: 256}); !errors.Is(err, ErrTooManyQRTargets) {
		t.Errorf("over-cap must fail, got %v", err)
	}
	// Deleted / unknown only: nothing to export.
	if _, err := svc.ExportQRCodes([]uint64{424242}, pkg.QRCodeStyle{Size: 256}); !errors.Is(err, ErrNoQRTarget) {
		t.Errorf("no targets must fail with ErrNoQRTarget, got %v", err)
	}
	// Style errors surface as ErrQRInvalidStyle.
	if _, err := svc.ExportQRCodes(ids[:1], pkg.QRCodeStyle{Size: 256, Foreground: "red"}); !errors.Is(err, pkg.ErrQRInvalidStyle) {
		t.Errorf("invalid style must fail, got %v", err)
	}
}

func TestMemberQRExportOnlyOwnLinks(t *testing.T) {
	sr := newMockShortRepo()
	dr := &mockDomainRepo{}
	base := buildService(sr, dr)
	rec := &cacheRecordingService{ShortUrlService: base}
	mRepo := &memberRepoStub{member: &model.Member{ID: 7, Status: 1, EmailVerified: 1}}
	svc := NewMemberApiService(sr, nil, mRepo, nil, nil, rec).(*memberApiService)

	mine := uint64(7)
	other := uint64(8)
	sr.records[1] = &model.ShortUrl{ID: 1, UID: "abc123", ShortURL: "https://s.example.com/abc123", MemberID: &mine}
	sr.records[2] = &model.ShortUrl{ID: 2, UID: "abc124", ShortURL: "https://s.example.com/abc124", MemberID: &other}

	out, err := svc.ExportLinkQRCodes(7, []uint64{1, 2}, pkg.QRCodeStyle{Size: 256})
	if err != nil {
		t.Fatalf("member qr export failed: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out), int64(len(out)))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "abc123.png" {
		t.Fatalf("foreign link leaked into the archive: %v", zr.File)
	}
	if _, err := svc.ExportLinkQRCodes(7, []uint64{2}, pkg.QRCodeStyle{Size: 256}); !errors.Is(err, ErrNoQRTarget) {
		t.Errorf("foreign-only request must be ErrNoQRTarget, got %v", err)
	}
}

func TestBuildQRCodeZipFormats(t *testing.T) {
	items := []QRExportItem{{UID: "abc123", URL: "https://s.example.com/abc123"}}
	for _, tc := range []struct {
		format string
		ext    string
		magic  string
	}{
		{"svg", ".svg", "<svg"},
		{"pdf", ".pdf", "%PDF-1.4"},
	} {
		style := pkg.QRCodeStyle{Size: 200, Format: tc.format, Template: "card", Title: "活动"}
		if tc.format == "pdf" {
			style.Template = "plain"
		}
		out, err := BuildQRCodeZip(items, style)
		if err != nil {
			t.Fatalf("format %s: %v", tc.format, err)
		}
		zr, err := zip.NewReader(bytes.NewReader(out), int64(len(out)))
		if err != nil {
			t.Fatalf("format %s: invalid zip: %v", tc.format, err)
		}
		if len(zr.File) != 1 || zr.File[0].Name != "abc123"+tc.ext {
			t.Fatalf("format %s: unexpected entries: %v", tc.format, zr.File)
		}
		rc, _ := zr.File[0].Open()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(rc)
		rc.Close()
		if !strings.HasPrefix(buf.String(), tc.magic) {
			t.Errorf("format %s: content does not start with %q", tc.format, tc.magic)
		}
	}
}
