package service

import (
	"strings"
	"testing"
)

func TestPreviewImportMirrorsBatchImportDecisions(t *testing.T) {
	sr := newMockShortRepo()
	dr := &mockDomainRepo{}
	svc := buildService(sr, dr)

	// Seed existing links covering the three "existing URL" branches:
	//   existing  → custom ab12cd; existing2 → auto code; existing3 → custom bd12ac.
	for _, seed := range []struct{ url, custom string }{
		{"https://example.com/existing", "ab12cd"},
		{"https://example.com/existing2", ""},
		{"https://example.com/existing3", "bd12ac"},
	} {
		if _, err := svc.Create(seed.url, seed.custom, 0, nil, nil, "test", "127.0.0.1", ""); err != nil {
			t.Fatalf("seed create %s: %v", seed.url, err)
		}
	}
	before := len(sr.records)

	items := []ImportItem{
		{URL: "https://example.com/new-a", Title: "A", Custom: "cd34ef"}, // 0 ok
		{URL: "https://example.com/new-a", Title: "A again"},             // 1 in-batch duplicate of 0
		{URL: "https://example.com/existing"},                            // 2 existing URL, no custom → duplicate
		{URL: "https://example.com/existing2", Custom: "ef01ab"},         // 3 existing URL + different custom → error
		{URL: "https://example.com/existing3", Custom: "bd12ac"},         // 4 existing URL + same custom → duplicate
		{URL: "   "},                      // 5 empty url
		{URL: "http://127.0.0.1/private"}, // 6 SSRF blocked
		{URL: "https://example.com/bad-custom", Custom: "BAD"},                 // 7 invalid custom format
		{URL: "https://example.com/taken-custom", Custom: "ab12cd"},            // 8 custom taken by existing link
		{URL: "https://example.com/dup-custom-1", Custom: "gh23ij"},            // 9 ok, owns gh78ij
		{URL: "https://example.com/dup-custom-2", Custom: "gh23ij"},            // 10 custom duplicate of 9
		{URL: "https://example.com/casino", Title: "blocked"},                  // 11 violation keyword
		{URL: "https://example.com/new-a", Custom: "zz11yy", Title: "third A"}, // 12 duplicate URL reuses first even with other custom
	}
	res := svc.PreviewImport(items, nil, nil, "127.0.0.1")

	if res.Total != len(items) || len(res.Rows) != len(items) {
		t.Fatalf("total=%d rows=%d want %d", res.Total, len(res.Rows), len(items))
	}
	wantStatus := []string{
		"ok", "duplicate", "duplicate", "error", "duplicate",
		"error", "error", "error", "error", "ok",
		"error", "error", "duplicate",
	}
	for i, want := range wantStatus {
		if res.Rows[i].Status != want {
			t.Errorf("row %d status=%q want %q (row=%+v)", i, res.Rows[i].Status, want, res.Rows[i])
		}
	}
	if res.Rows[0].Index != 0 || res.Rows[12].Index != 12 {
		t.Errorf("index not preserved: %+v %+v", res.Rows[0], res.Rows[12])
	}
	if res.Rows[1].ExistingUID != "" || !strings.Contains(res.Rows[1].Message, "第 1 行") {
		t.Errorf("row1 in-batch duplicate message = %+v", res.Rows[1])
	}
	if res.Rows[2].ExistingUID != "ab12cd" || !strings.Contains(res.Rows[2].Message, "已有短链") {
		t.Errorf("row2 existing duplicate = %+v", res.Rows[2])
	}
	if !strings.Contains(res.Rows[3].Message, "cannot use different custom code") {
		t.Errorf("row3 message = %q", res.Rows[3].Message)
	}
	if res.Rows[4].ExistingUID != "bd12ac" || res.Rows[4].Status != "duplicate" {
		t.Errorf("row4 same-custom duplicate = %+v", res.Rows[4])
	}
	if res.Rows[5].Message != "url is empty" {
		t.Errorf("row5 message = %q", res.Rows[5].Message)
	}
	if res.Rows[6].Message == "" {
		t.Errorf("row6 SSRF message = %q", res.Rows[6].Message)
	}
	if res.Rows[7].Message != ErrCustomCodeFormat.Error() {
		t.Errorf("row7 message = %q", res.Rows[7].Message)
	}
	if res.Rows[8].Message != ErrCustomCodeTaken.Error() {
		t.Errorf("row8 message = %q", res.Rows[8].Message)
	}
	if !strings.Contains(res.Rows[10].Message, ErrCustomCodeTaken.Error()) || !strings.Contains(res.Rows[10].Message, "第 10 行") {
		t.Errorf("row10 message = %q", res.Rows[10].Message)
	}
	if !strings.Contains(res.Rows[11].Message, "url blocked") {
		t.Errorf("row11 message = %q", res.Rows[11].Message)
	}
	if res.Rows[12].Status != "duplicate" || !strings.Contains(res.Rows[12].Message, "第 1 行") {
		t.Errorf("row12 should reuse row 0: %+v", res.Rows[12])
	}

	// Valid (importable) = 0,1,2,4,9,12 → 6; invalid = 7; duplicate = 1,2,4,12 → 4.
	const wantValid, wantInvalid, wantDup = 6, 7, 4
	if res.Valid != wantValid || res.Invalid != wantInvalid || res.Duplicate != wantDup {
		t.Errorf("counts valid=%d invalid=%d duplicate=%d, want %d/%d/%d", res.Valid, res.Invalid, res.Duplicate, wantValid, wantInvalid, wantDup)
	}
	if len(sr.records) != before {
		t.Errorf("preview must not create rows: before=%d after=%d", before, len(sr.records))
	}
}

func TestPreviewImportFailedFirstURLTaintsDuplicates(t *testing.T) {
	sr := newMockShortRepo()
	svc := buildService(sr, &mockDomainRepo{})
	res := svc.PreviewImport([]ImportItem{
		{URL: "http://127.0.0.1/blocked"},
		{URL: "http://127.0.0.1/blocked"},
	}, nil, nil, "127.0.0.1")
	if res.Total != 2 || res.Valid != 0 || res.Invalid != 2 {
		t.Fatalf("counts = %+v", res)
	}
	if res.Rows[0].Status != "error" || res.Rows[1].Status != "error" || res.Rows[1].Message != res.Rows[0].Message {
		t.Errorf("duplicate of failed URL must fail with the same message: %+v", res.Rows)
	}
	if len(sr.records) != 0 {
		t.Errorf("preview wrote rows: %d", len(sr.records))
	}
}

func TestPreviewImportEmptyAndMixed(t *testing.T) {
	sr := newMockShortRepo()
	svc := buildService(sr, &mockDomainRepo{})
	res := svc.PreviewImport(nil, nil, nil, "127.0.0.1")
	if res.Total != 0 || res.Valid != 0 || res.Invalid != 0 || len(res.Rows) != 0 {
		t.Errorf("empty preview = %+v", res)
	}
}
