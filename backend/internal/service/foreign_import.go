package service

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"dwz-admin/internal/pkg"
)

// Third-party short-link importers (v1.18).
//
// Parses exported links from Bitly / YOURLS / Kutt / Shlink into the generic
// ImportItem rows consumed by BatchImport, so every import shares the same
// validation, dedup, rate-limit and per-row error report. Column/field names
// are matched case-insensitively after stripping spaces, underscores and
// dashes, which covers the commonly documented exports and API payloads:
//
//	Bitly  CSV/JSON  long_url / Link / target / url      title / Title      custom / slug / back_half
//	YOURLS CSV/JSON  url / long_url                      title / Title      keyword
//	Kutt   JSON/CSV  target / url                        description/title  customurl / slug
//	Shlink JSON/CSV  longUrl / Long URL / target / url   title / Title      shortCode / short code / slug
//
// Exports that only carry a full short URL (e.g. Shlink "Short URL" or Bitly
// "Link" without a long URL column) fall back to using that value as the
// target URL; a custom code is derived from the last path segment when it
// looks like a valid DWZ short code, otherwise left empty (auto-generated).

// NormalizeForeignSource maps user input to the supported source identifiers.
func NormalizeForeignSource(source string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(source))
	switch s {
	case "", "generic":
		return "", nil
	case "bitly", "yourls", "kutt", "shlink":
		return s, nil
	}
	return "", fmt.Errorf("不支持的导入来源：%s（可选 generic / bitly / yourls / kutt / shlink）", source)
}

// ParseForeignImport converts a third-party export (CSV, JSON, or — for YOURLS
// — a mysqldump/phpMyAdmin SQL dump) into generic import items. format may be
// empty, in which case it is inferred from the content (leading '[' or '{' →
// JSON, SQL statement keywords → SQL for YOURLS, otherwise CSV).
func ParseForeignImport(source, format, content string) ([]ImportItem, error) {
	src, err := NormalizeForeignSource(source)
	if err != nil {
		return nil, err
	}
	if src == "" {
		return nil, errors.New("缺少导入来源")
	}
	content = strings.TrimSpace(strings.TrimPrefix(content, "\ufeff"))
	if content == "" {
		return nil, errors.New("导入内容为空")
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		switch {
		case strings.HasPrefix(content, "[") || strings.HasPrefix(content, "{"):
			format = "json"
		case src == "yourls" && looksLikeSQLDump(content):
			format = "sql"
		default:
			format = "csv"
		}
	}
	switch format {
	case "json":
		return parseForeignJSON(src, content)
	case "csv":
		return parseForeignCSV(src, content)
	case "sql":
		if src != "yourls" {
			return nil, errors.New("sql 格式仅支持 YOURLS 导出文件（source=yourls）")
		}
		items, err := parseYourlsSQLDump(content)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			return nil, errors.New("YOURLS SQL 导出文件中没有可导入的链接行")
		}
		return items, nil
	default:
		return nil, fmt.Errorf("不支持的导入格式：%s（可选 csv / json，YOURLS 另支持 sql）", format)
	}
}

func normalizeImportKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(s, "\ufeff")))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var (
	foreignURLKeys      = []string{"longurl", "url", "target", "destination", "longlink", "href", "link"}
	foreignTitleKeys    = []string{"title", "description", "name", "note", "remark"}
	foreignCustomKeys   = []string{"custom", "slug", "customurl", "keyword", "shortcode", "backhalf", "alias", "code"}
	foreignShortURLKeys = []string{"shorturl", "shortlink", "bitlink", "address"}
)

func pickImportField(row map[string]string, keys []string) string {
	for _, k := range keys {
		if v, ok := row[k]; ok {
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		}
	}
	return ""
}

func hasAnyImportHeader(headers map[string]bool, keys []string) bool {
	for _, k := range keys {
		if headers[k] {
			return true
		}
	}
	return false
}

// deriveForeignCustom turns a slug or full short URL into a DWZ custom code
// candidate. Invalid candidates are dropped (the link is imported with an
// auto-generated code) instead of failing the whole row.
func deriveForeignCustom(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// v1.28: a bare slug may itself contain slashes (multi-segment codes such
	// as "promo/2026"). Try it literally first when the value is neither a URL
	// (no scheme) nor host-like (no dot, e.g. "s.test/my-01").
	literal := strings.ToLower(strings.Trim(raw, " \t/"))
	if !strings.Contains(raw, "://") && !strings.Contains(literal, ".") && !strings.ContainsAny(literal, "?#") {
		if pkg.IsValidCustomCode(literal) {
			return literal
		}
		return ""
	}
	if strings.Contains(raw, "://") || strings.ContainsAny(raw, "/?") {
		trimmed := raw
		if i := strings.IndexAny(trimmed, "?#"); i >= 0 {
			trimmed = trimmed[:i]
		}
		trimmed = strings.TrimRight(trimmed, "/")
		if i := strings.LastIndex(trimmed, "/"); i >= 0 {
			raw = trimmed[i+1:]
		} else {
			raw = trimmed
		}
	}
	raw = strings.ToLower(strings.Trim(raw, " \t/"))
	if pkg.IsValidCustomCode(raw) {
		return raw
	}
	return ""
}

func foreignItemFromRow(row map[string]string) ImportItem {
	it := ImportItem{
		URL:        pickImportField(row, foreignURLKeys),
		Title:      pickImportField(row, foreignTitleKeys),
		Custom:     deriveForeignCustom(pickImportField(row, foreignCustomKeys)),
		ExpireDays: 0,
	}
	if it.Custom == "" {
		// Shlink / export sheets often only carry the existing full short URL.
		if short := pickImportField(row, foreignShortURLKeys); short != "" {
			it.Custom = deriveForeignCustom(short)
		}
	}
	return it
}

func parseForeignCSV(source, content string) ([]ImportItem, error) {
	reader := csv.NewReader(strings.NewReader(content))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true

	header, err := reader.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("导入内容为空")
		}
		return nil, fmt.Errorf("CSV 表头解析失败：%w", err)
	}
	keys := make([]string, len(header))
	present := make(map[string]bool, len(header))
	for i, h := range header {
		k := normalizeImportKey(h)
		keys[i] = k
		if k != "" {
			present[k] = true
		}
	}
	if !hasAnyImportHeader(present, foreignURLKeys) {
		return nil, fmt.Errorf("%s CSV 未识别到链接列（需要 long_url / target / url / link 等表头）；请确认首行是表头", source)
	}

	items := make([]ImportItem, 0, 16)
	for {
		rec, rerr := reader.Read()
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return nil, fmt.Errorf("CSV 解析失败：%w", rerr)
		}
		row := make(map[string]string, len(keys))
		nonEmpty := false
		for i, val := range rec {
			if i >= len(keys) || keys[i] == "" {
				continue
			}
			val = strings.TrimSpace(val)
			if val != "" {
				nonEmpty = true
			}
			row[keys[i]] = val
		}
		if !nonEmpty {
			continue
		}
		items = append(items, foreignItemFromRow(row))
	}
	return items, nil
}

func jsonScalarString(v interface{}) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return t.String()
	case float64:
		if t == float64(int64(t)) {
			return fmt.Sprintf("%d", int64(t))
		}
		return fmt.Sprintf("%g", t)
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

func extractForeignJSONRows(source string, raw []byte) ([]map[string]interface{}, error) {
	var doc interface{}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("JSON 解析失败：%w", err)
	}
	switch t := doc.(type) {
	case []interface{}:
		rows := make([]map[string]interface{}, 0, len(t))
		for _, el := range t {
			if m, ok := el.(map[string]interface{}); ok {
				rows = append(rows, m)
			}
		}
		return rows, nil
	case map[string]interface{}:
		// Shlink API export: {"shortUrls":{"data":[...]}}
		if su, ok := t["shortUrls"].(map[string]interface{}); ok {
			if data, ok := su["data"].([]interface{}); ok {
				return mapsFromInterfaces(data), nil
			}
		}
		for _, key := range []string{"data", "items", "links", "list"} {
			if arr, ok := t[key].([]interface{}); ok {
				return mapsFromInterfaces(arr), nil
			}
		}
		return nil, fmt.Errorf("%s JSON 结构不支持：需要链接数组或 shortUrls.data 数组", source)
	default:
		return nil, fmt.Errorf("%s JSON 结构不支持：需要对象数组", source)
	}
}

func mapsFromInterfaces(arr []interface{}) []map[string]interface{} {
	rows := make([]map[string]interface{}, 0, len(arr))
	for _, el := range arr {
		if m, ok := el.(map[string]interface{}); ok {
			rows = append(rows, m)
		}
	}
	return rows
}

func parseForeignJSON(source, content string) ([]ImportItem, error) {
	rows, err := extractForeignJSONRows(source, []byte(content))
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []ImportItem{}, nil
	}
	// Verify the document actually carries a recognizable link field before
	// emitting empty-URL rows (gives a clear error instead of N "url is empty").
	sawURL := false
	items := make([]ImportItem, 0, len(rows))
	for _, rawRow := range rows {
		row := make(map[string]string, len(rawRow))
		for k, v := range rawRow {
			nk := normalizeImportKey(k)
			if nk == "" {
				continue
			}
			if s := jsonScalarString(v); s != "" {
				row[nk] = s
			}
		}
		item := foreignItemFromRow(row)
		if item.URL != "" {
			sawURL = true
		}
		items = append(items, item)
	}
	if !sawURL {
		return nil, fmt.Errorf("%s JSON 未找到链接字段（需要 long_url / target / url / link 等键）", source)
	}
	return items, nil
}
