package service

import (
	"fmt"
	"strings"

	"dwz-admin/internal/pkg"
)

// Import preview (v1.23).
//
// The admin import wizard shows a validation report before anything is
// written. PreviewImport mirrors the per-row decisions of BatchImport /
// createWithTitle as closely as possible without touching the database:
//
//   - empty URL, SSRF/DNS validation, expiry policy and custom-code policy;
//   - violation rules: blocked URLs fail, review hits only carry a warning
//     (a real import would additionally enqueue them for manual review);
//   - existing links: same URL + empty/identical custom → "duplicate" (import
//     reuses the existing code); same URL + different custom → error;
//   - intra-batch duplicates: identical URLs reuse the first row's outcome
//     (first row ok/duplicate → later rows are duplicates; first row failed →
//     later rows fail with the same message), matching BatchImport's seen map;
//   - custom code collisions: an existing link or an earlier importable row
//     with the same custom code → ErrCustomCodeTaken.

// ImportPreviewRow is one row's pre-import validation result.
type ImportPreviewRow struct {
	Index       int    `json:"index"`
	URL         string `json:"url"`
	Title       string `json:"title,omitempty"`
	Custom      string `json:"custom,omitempty"`
	Status      string `json:"status"` // ok | duplicate | error
	Message     string `json:"message,omitempty"`
	Warning     string `json:"warning,omitempty"`
	ExistingUID string `json:"existing_uid,omitempty"`
}

// ImportPreviewResult summarises a preview request.
type ImportPreviewResult struct {
	Total     int                `json:"total"`
	Valid     int                `json:"valid"`
	Invalid   int                `json:"invalid"`
	Duplicate int                `json:"duplicate"`
	Rows      []ImportPreviewRow `json:"rows"`
}

// PreviewImport validates import rows without writing anything. domainID and
// createdBy use the same semantics as BatchImport (owner scope, domain check).
func (s *shortUrlService) PreviewImport(items []ImportItem, domainID *uint64, createdBy *uint64, ip string) *ImportPreviewResult {
	res := &ImportPreviewResult{Total: len(items), Rows: make([]ImportPreviewRow, 0, len(items))}
	domainErr := s.ValidateDomain(domainID)
	scopeKey := s.urlScope(nil, createdBy)

	// firstOutcome tracks the first occurrence of each target URL exactly like
	// BatchImport's seen / seenErr maps: later rows with the same URL reuse the
	// earlier result (success or error) without being validated again.
	type firstOutcome struct {
		index int
		err   string
		uid   string
	}
	seenURL := make(map[string]firstOutcome, len(items))
	seenCustom := make(map[string]int, len(items))

	for i, it := range items {
		row := ImportPreviewRow{
			Index:  i,
			URL:    strings.TrimSpace(it.URL),
			Title:  strings.TrimSpace(it.Title),
			Custom: strings.TrimSpace(it.Custom),
		}
		fail := func(msg string) {
			row.Status = "error"
			row.Message = msg
			if row.URL != "" {
				seenURL[row.URL] = firstOutcome{index: i, err: msg}
			}
			res.Invalid++
			res.Rows = append(res.Rows, row)
		}

		if row.URL == "" {
			fail("url is empty")
			continue
		}
		if first, ok := seenURL[row.URL]; ok {
			if first.err != "" {
				fail(first.err)
				continue
			}
			row.Status = "duplicate"
			row.ExistingUID = first.uid
			row.Message = fmt.Sprintf("与第 %d 行目标 URL 相同，将复用首条导入结果", first.index+1)
			res.Duplicate++
			res.Rows = append(res.Rows, row)
			continue
		}

		if err := validateURL(row.URL); err != nil {
			fail(err.Error())
			continue
		}
		violation := pkg.CheckURLViolation(row.URL)
		if violation.Status == pkg.ViolationBlocked {
			fail("url blocked: " + violation.Reason)
			continue
		}
		if violation.Status == pkg.ViolationReview {
			row.Warning = "命中人工复核规则，导入后将进入违规审核队列"
		}
		expireDays := it.ExpireDays
		// longURL is passed empty so preview never queues a violation review row
		// (violation handling is evaluated separately above).
		if err := s.ValidateCreatePolicy("", row.Custom, &expireDays, "import", ip); err != nil {
			fail(err.Error())
			continue
		}
		if domainErr != nil {
			fail(domainErr.Error())
			continue
		}

		if existing, err := s.repo.FindByHash(urlHash(row.URL, scopeKey)); err == nil && existing != nil {
			if row.Custom != "" && row.Custom != existing.UID {
				fail("url already has a short link, cannot use different custom code")
				continue
			}
			row.Status = "duplicate"
			row.ExistingUID = existing.UID
			row.Message = "目标 URL 已有短链，将复用已有短码"
			seenURL[row.URL] = firstOutcome{index: i, uid: existing.UID}
			res.Duplicate++
			res.Rows = append(res.Rows, row)
			continue
		}
		if row.Custom != "" {
			if firstIdx, ok := seenCustom[row.Custom]; ok {
				fail(fmt.Sprintf("%s（与第 %d 行自定义短码重复）", ErrCustomCodeTaken.Error(), firstIdx+1))
				continue
			}
			if existing, err := s.repo.FindByUID(row.Custom); err == nil && existing != nil {
				fail(ErrCustomCodeTaken.Error())
				continue
			}
		}

		row.Status = "ok"
		seenURL[row.URL] = firstOutcome{index: i}
		if row.Custom != "" {
			seenCustom[row.Custom] = i
		}
		res.Rows = append(res.Rows, row)
	}
	res.Valid = res.Total - res.Invalid
	return res
}
