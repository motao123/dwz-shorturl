package service

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"dwz-admin/internal/pkg"
)

// Member import preview (v1.25).
//
// The member console import dialog shows a validation report before writing
// anything, mirroring the admin wizard (v1.23). PreviewImportLinks shares the
// CSV parsing, content cap and row cap with ImportLinks and simulates the
// per-row decisions of CreateLink without touching the database:
//
//   - URL/SSRF validation, violation rules (blocked → error, review → warning);
//   - expiry / custom-code governance (ValidateCreatePolicy with an empty URL
//     so a review hit can never queue a violation row from a preview);
//   - existing link for the same member (URL hash scoped to the member): same
//     URL with an empty or identical custom code reuses the existing link
//     (status duplicate + existing_uid), a different custom code is an error;
//   - earlier importable rows in the same batch: a repeated URL reuses the
//     first row's outcome (with the same custom-code conflict rule), a custom
//     code already used by an existing link or an earlier importable row is
//     rejected as taken.

// memberImportMaxContentBytes bounds the raw CSV payload accepted by both the
// member import and its preview (kept at the historical 210000 byte limit).
const memberImportMaxContentBytes = 210000

// memberImportRow is one parsed data line of the member CSV format
// (url,title,custom,expire_days). Plain comma splitting and quote trimming
// mirror the historical ImportLinks implementation exactly.
type memberImportRow struct {
	URL        string
	Title      string
	Custom     string
	ExpireDays int
}

// parseMemberImportRows extracts the non-empty, non-comment rows whose URL
// column is non-empty, preserving input order.
func parseMemberImportRows(content string) []memberImportRow {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	rows := make([]memberImportRow, 0, len(lines))
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ",")
		url := strings.TrimSpace(parts[0])
		if url == "" {
			continue
		}
		// Skip the header row of the downloadable template
		// ("url,title,custom,expire_days"): data rows always carry a URL in the
		// first column, so a literal "url,title" prefix can only be the header.
		if strings.EqualFold(url, "url") && len(parts) > 1 && strings.EqualFold(strings.TrimSpace(parts[1]), "title") {
			continue
		}
		row := memberImportRow{URL: url}
		if len(parts) > 1 {
			row.Title = strings.Trim(strings.TrimSpace(parts[1]), `"`)
		}
		if len(parts) > 2 {
			row.Custom = strings.Trim(strings.TrimSpace(parts[2]), `"`)
		}
		if len(parts) > 3 {
			row.ExpireDays, _ = strconv.Atoi(strings.TrimSpace(parts[3]))
		}
		rows = append(rows, row)
	}
	return rows
}

// MemberImportPreviewRow is one row's pre-import validation result.
type MemberImportPreviewRow struct {
	Index       int    `json:"index"`
	URL         string `json:"url"`
	Title       string `json:"title,omitempty"`
	Custom      string `json:"custom,omitempty"`
	ExpireDays  int    `json:"expire_days,omitempty"`
	Status      string `json:"status"` // ok | duplicate | error
	Message     string `json:"message,omitempty"`
	Warning     string `json:"warning,omitempty"`
	ExistingUID string `json:"existing_uid,omitempty"`
}

// MemberImportPreviewResult summarises a preview request. Total/Valid/Invalid/
// Duplicate describe the previewed rows; TotalRows/Processed/Truncated mirror
// the batch cap fields of MemberImportResult so the UI can warn when the input
// exceeds the per-request row limit.
type MemberImportPreviewResult struct {
	Total     int                      `json:"total"`
	Valid     int                      `json:"valid"`
	Invalid   int                      `json:"invalid"`
	Duplicate int                      `json:"duplicate"`
	Rows      []MemberImportPreviewRow `json:"rows"`
	TotalRows int                      `json:"total_rows"`
	Processed int                      `json:"processed"`
	Truncated bool                     `json:"truncated"`
}

// PreviewImportLinks validates the member CSV import without writing anything.
func (s *memberApiService) PreviewImportLinks(memberID uint64, content string, ip string) (*MemberImportPreviewResult, error) {
	if err := s.requireVerified(memberID); err != nil {
		return nil, err
	}
	if len(content) > memberImportMaxContentBytes {
		return nil, errors.New("import content too large")
	}
	rows := parseMemberImportRows(content)
	if len(rows) == 0 {
		return nil, errors.New("no valid rows")
	}
	maxRows := s.BatchMaxURLs()
	if maxRows <= 0 {
		maxRows = DefaultBatchMaxURLs()
	}
	processed := rows
	if len(processed) > maxRows {
		processed = processed[:maxRows]
	}
	res := &MemberImportPreviewResult{
		Total:     len(processed),
		Rows:      make([]MemberImportPreviewRow, 0, len(processed)),
		TotalRows: len(rows),
		Processed: len(processed),
		Truncated: len(rows) > len(processed),
	}
	scopeKey := urlScopeKey(&memberID, nil)

	// firstImportable records the first importable row for a URL. uid is known
	// only when that row carried an explicit custom code; an auto-generated code
	// is unknown before the real import runs.
	type firstImportable struct {
		index    int
		uid      string
		uidKnown bool
	}
	seenURL := make(map[string]firstImportable, len(processed))
	seenCustom := make(map[string]int, len(processed))

	for i, r := range processed {
		row := MemberImportPreviewRow{
			Index:      i,
			URL:        r.URL,
			Title:      r.Title,
			Custom:     r.Custom,
			ExpireDays: r.ExpireDays,
		}
		fail := func(msg string) {
			row.Status = "error"
			row.Message = msg
			res.Invalid++
			res.Rows = append(res.Rows, row)
		}

		if err := validateURL(r.URL); err != nil {
			fail(err.Error())
			continue
		}
		violation := pkg.CheckURLViolation(r.URL)
		if violation.Status == pkg.ViolationBlocked {
			fail("url blocked: " + violation.Reason)
			continue
		}
		if violation.Status == pkg.ViolationReview {
			row.Warning = "命中人工复核规则，导入后将进入违规审核队列"
		}
		expireDays := r.ExpireDays
		// longURL is empty so preview never queues a violation review row;
		// violation handling is evaluated separately above (same as v1.23).
		if s.shortUrlSvc != nil {
			if err := s.shortUrlSvc.ValidateCreatePolicy("", r.Custom, &expireDays, "member", ip); err != nil {
				fail(err.Error())
				continue
			}
		} else if r.Custom != "" {
			if err := validateCustomCode(r.Custom); err != nil {
				fail(err.Error())
				continue
			}
		}

		// Existing link for this member (URL hash is member-scoped).
		if existing, err := s.shortUrlRepo.FindByHash(urlHash(r.URL, scopeKey)); err == nil && existing != nil {
			if r.Custom != "" && r.Custom != existing.UID {
				fail("url already has a short link, cannot use different custom code")
				continue
			}
			row.Status = "duplicate"
			row.ExistingUID = existing.UID
			row.Message = "目标 URL 已有短链，将复用已有短码"
			seenURL[r.URL] = firstImportable{index: i, uid: existing.UID, uidKnown: true}
			res.Duplicate++
			res.Rows = append(res.Rows, row)
			continue
		}
		// Earlier importable row with the same URL in this batch.
		if first, ok := seenURL[r.URL]; ok {
			if r.Custom != "" && (!first.uidKnown || r.Custom != first.uid) {
				fail("url already has a short link, cannot use different custom code")
				continue
			}
			row.Status = "duplicate"
			if first.uidKnown {
				row.ExistingUID = first.uid
			}
			row.Message = fmt.Sprintf("与第 %d 行目标 URL 相同，将复用首条导入结果", first.index+1)
			res.Duplicate++
			res.Rows = append(res.Rows, row)
			continue
		}
		if r.Custom != "" {
			if firstIdx, ok := seenCustom[r.Custom]; ok {
				fail(fmt.Sprintf("%s（与第 %d 行自定义短码重复）", ErrCustomCodeTaken.Error(), firstIdx+1))
				continue
			}
			if existing, err := s.shortUrlRepo.FindByUID(r.Custom); err == nil && existing != nil {
				fail(ErrCustomCodeTaken.Error())
				continue
			}
		}

		row.Status = "ok"
		seenURL[r.URL] = firstImportable{index: i, uid: r.Custom, uidKnown: r.Custom != ""}
		if r.Custom != "" {
			seenCustom[r.Custom] = i
		}
		res.Rows = append(res.Rows, row)
	}
	res.Valid = res.Total - res.Invalid
	return res, nil
}
