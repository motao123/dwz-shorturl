package service

import (
	"fmt"
	"strings"
	"testing"

	"dwz-admin/internal/model"
)

// v1.25: the member console import wizard previews rows before writing. These
// tests pin the preview decisions against the real CreateLink/ImportLinks
// semantics (same parser, same URL scope, same custom-code rules) and verify
// that a preview never writes anything.

func TestPreviewImportLinks_BasicAndValidation(t *testing.T) {
	svc, _, sr := newMemberFixture(t, nil, nil)
	content := strings.Join([]string{
		"# 注释行",
		"url,title,custom,expire_days",
		"",
		"https://example.com/a,标题A,,7",
		"ftp://bad.example.com/x,坏协议,,",
		"https://www.bet365.com/x,封禁域名,,",
		"https://example.com/b,坏短码,BAD,",
	}, "\n")
	res, err := svc.PreviewImportLinks(7, content, "1.1.1.1")
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if res.Total != 4 || res.Valid != 1 || res.Invalid != 3 || res.Duplicate != 0 {
		t.Fatalf("unexpected counts: %+v", res)
	}
	if res.TotalRows != 4 || res.Processed != 4 || res.Truncated {
		t.Fatalf("unexpected batch fields: %+v", res)
	}
	if res.Rows[0].Status != "ok" || res.Rows[0].Title != "标题A" || res.Rows[0].URL != "https://example.com/a" {
		t.Fatalf("row0 = %+v", res.Rows[0])
	}
	if res.Rows[1].Status != "error" || res.Rows[1].Message == "" {
		t.Fatalf("invalid URL row must fail: %+v", res.Rows[1])
	}
	if res.Rows[2].Status != "error" || !strings.Contains(res.Rows[2].Message, "url blocked") {
		t.Fatalf("blocked domain row must fail with blocked reason: %+v", res.Rows[2])
	}
	if res.Rows[3].Status != "error" || res.Rows[3].Message != ErrCustomCodeFormat.Error() {
		t.Fatalf("bad custom code row = %+v want %q", res.Rows[3], ErrCustomCodeFormat.Error())
	}
	if n := len(sr.records); n != 0 {
		t.Fatalf("preview must not write rows, got %d records", n)
	}
	if _, err := sr.FindByHash(urlHash("https://example.com/a", urlScopeKey(ptrUint64(7), nil))); err == nil {
		t.Fatal("preview must not create the ok row")
	}
}

func ptrUint64(v uint64) *uint64 { return &v }

func TestPreviewImportLinks_ExistingLinkDuplicatesAndConflicts(t *testing.T) {
	svc, _, sr := newMemberFixture(t, nil, nil)
	if _, err := svc.CreateLink(7, "https://example.com/existing", "旧", "abc123", 0, "1.1.1.1", "", nil); err != nil {
		t.Fatalf("seed existing: %v", err)
	}
	content := strings.Join([]string{
		"https://example.com/existing,,,",
		"https://example.com/existing,,abc123,",
		"https://example.com/existing,,ef12ab,",
		"https://example.com/existing,再次重复,,",
	}, "\n")
	res, err := svc.PreviewImportLinks(7, content, "1.1.1.1")
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if res.Total != 4 || res.Valid != 3 || res.Invalid != 1 || res.Duplicate != 3 {
		t.Fatalf("unexpected counts: %+v", res)
	}
	for _, i := range []int{0, 1, 3} {
		row := res.Rows[i]
		if row.Status != "duplicate" || row.ExistingUID != "abc123" || row.Message == "" {
			t.Fatalf("row%d should reuse abc123: %+v", i, row)
		}
	}
	if res.Rows[2].Status != "error" || !strings.Contains(res.Rows[2].Message, "short link") {
		t.Fatalf("different custom code on existing URL must fail: %+v", res.Rows[2])
	}
	// Preview wrote nothing: still only the seeded record.
	if n := len(sr.records); n != 1 {
		t.Fatalf("preview must not write rows, got %d records", n)
	}
}

func TestPreviewImportLinks_BatchCollisions(t *testing.T) {
	svc, _, _ := newMemberFixture(t, nil, nil)
	content := strings.Join([]string{
		"https://example.com/new1,首条,gh23ij,0",
		"https://example.com/new1,第二条,,",
		"https://example.com/new1,冲突,kk22jj,0",
		"https://example.com/new2,,gh23ij,0",
		"https://example.com/new3,,abc123,0",
	}, "\n")
	res, err := svc.PreviewImportLinks(7, content, "1.1.1.1")
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if res.Total != 5 || res.Valid != 3 || res.Invalid != 2 || res.Duplicate != 1 {
		t.Fatalf("unexpected counts: %+v", res)
	}
	if res.Rows[0].Status != "ok" {
		t.Fatalf("row0 should be ok: %+v", res.Rows[0])
	}
	if res.Rows[1].Status != "duplicate" || res.Rows[1].ExistingUID != "gh23ij" || !strings.Contains(res.Rows[1].Message, "第 1 行") {
		t.Fatalf("row1 should reuse row0's custom code: %+v", res.Rows[1])
	}
	if res.Rows[2].Status != "error" || !strings.Contains(res.Rows[2].Message, "short link") {
		t.Fatalf("row2 different custom code on repeated URL must fail: %+v", res.Rows[2])
	}
	if res.Rows[3].Status != "error" || !strings.Contains(res.Rows[3].Message, ErrCustomCodeTaken.Error()) || !strings.Contains(res.Rows[3].Message, "第 1 行") {
		t.Fatalf("row3 duplicate custom code in batch must fail: %+v", res.Rows[3])
	}
	if res.Rows[4].Status != "ok" {
		t.Fatalf("row4 should be ok: %+v", res.Rows[4])
	}
}

func TestPreviewImportLinks_CustomCodeTakenByOtherOwner(t *testing.T) {
	svc, _, sr := newMemberFixture(t, nil, nil)
	other := uint64(8)
	if err := sr.Create(&model.ShortUrl{UID: "tak123", LongURL: "https://example.com/other", URLHash: "other-hash", MemberID: &other}); err != nil {
		t.Fatalf("seed other link: %v", err)
	}
	res, err := svc.PreviewImportLinks(7, "https://example.com/mine,,tak123,", "1.1.1.1")
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if len(res.Rows) != 1 || res.Rows[0].Status != "error" || res.Rows[0].Message != ErrCustomCodeTaken.Error() {
		t.Fatalf("custom code owned by another member must be rejected: %+v", res.Rows)
	}
}

func TestPreviewImportLinks_BatchCapAndTruncation(t *testing.T) {
	svc, _, _ := newMemberFixture(t, nil, nil)
	max := svc.BatchMaxURLs()
	var b strings.Builder
	for i := 0; i < max+2; i++ {
		fmt.Fprintf(&b, "https://example.com/cap-%d,行%d,,0\n", i, i)
	}
	res, err := svc.PreviewImportLinks(7, b.String(), "1.1.1.1")
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if res.TotalRows != max+2 || res.Processed != max || res.Total != max || len(res.Rows) != max || !res.Truncated {
		t.Fatalf("truncation fields wrong: total=%d processed=%d rows=%d total_rows=%d truncated=%v",
			res.Total, res.Processed, len(res.Rows), res.TotalRows, res.Truncated)
	}
	if res.Rows[max-1].Index != max-1 || res.Rows[max-1].Status != "ok" {
		t.Fatalf("last previewed row = %+v", res.Rows[max-1])
	}
}

func TestPreviewImportLinks_NoRowsAndLimits(t *testing.T) {
	svc, _, _ := newMemberFixture(t, nil, nil)
	if _, err := svc.PreviewImportLinks(7, "# only comments\n\n,,\n", "1.1.1.1"); err == nil || !strings.Contains(err.Error(), "no valid rows") {
		t.Fatalf("empty content err = %v", err)
	}
	big := strings.Repeat("a", memberImportMaxContentBytes+1)
	if _, err := svc.PreviewImportLinks(7, big, "1.1.1.1"); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("oversized content err = %v", err)
	}
	// Unverified members cannot preview either (same gate as the real import).
	svc.memberRepo = &memberRepoStub{member: &model.Member{ID: 7, Status: 1, EmailVerified: 0}}
	if _, err := svc.PreviewImportLinks(7, "https://example.com/a,,,", "1.1.1.1"); err == nil || !strings.Contains(err.Error(), "邮箱未验证") {
		t.Fatalf("unverified member err = %v", err)
	}
}

func TestPreviewImportLinks_MatchesImportLinks(t *testing.T) {
	svc, _, _ := newMemberFixture(t, nil, nil)
	content := "https://example.com/same,标题,,0\nftp://bad,,\nhttps://example.com/same,,\n"
	preview, err := svc.PreviewImportLinks(7, content, "1.1.1.1")
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if preview.Total != 3 || preview.Valid != 2 || preview.Invalid != 1 || preview.Duplicate != 1 ||
		preview.Rows[0].Status != "ok" || preview.Rows[1].Status != "error" || preview.Rows[2].Status != "duplicate" {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	imp, err := svc.ImportLinks(7, content, "1.1.1.1")
	if err != nil {
		t.Fatalf("import failed: %v", err)
	}
	if len(imp.Items) != 3 || imp.TotalRows != 3 || imp.Processed != 3 || imp.Truncated {
		t.Fatalf("unexpected import meta: %+v", imp)
	}
	if imp.Items[0].Error != "" || imp.Items[0].UID == "" {
		t.Fatalf("item0 = %+v", imp.Items[0])
	}
	if imp.Items[1].Error == "" {
		t.Fatalf("item1 should fail: %+v", imp.Items[1])
	}
	if imp.Items[2].Error != "" || imp.Items[2].UID != imp.Items[0].UID {
		t.Fatalf("item2 should reuse item0's uid %q: %+v", imp.Items[0].UID, imp.Items[2])
	}
}
