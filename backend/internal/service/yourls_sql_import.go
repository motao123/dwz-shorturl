package service

import (
	"errors"
	"fmt"
	"strings"
)

// YOURLS SQL dump importer (v1.22).
//
// YOURLS core has no API endpoint that lists every link, so the reliable way to
// migrate a YOURLS instance is to import the `yourls_url` table dumped by
// mysqldump / phpMyAdmin (.sql). This parser reads the dump as plain text — it
// never executes SQL — and extracts `INSERT INTO <prefix>yourls_url` rows:
//
//	INSERT INTO `wp_yourls_url` VALUES
//	  ('abc','https://example.com/a','Title A','2024-01-01 00:00:00','1.2.3.4',5),
//	  ('def','https://example.com/b','Title B',NULL,'',0);
//
// Both explicit column lists and the standard YOURLS column order
// (keyword, url, title, timestamp, ip, clicks) are supported. Values may be
// single/double quoted with backslash or doubled-quote escapes, NULL, or bare
// literals. Other statements (CREATE TABLE, LOCK TABLES, SET, comments, and
// INSERTs for non-link tables such as yourls_options) are skipped safely.

const yourlsURLTableName = "yourls_url"

// defaultYourlsColumns matches the YOURLS core table column order.
var defaultYourlsColumns = []string{"keyword", "url", "title", "timestamp", "ip", "clicks"}

type sqlDumpScanner struct {
	s string
	i int
}

func (p *sqlDumpScanner) eof() bool { return p.i >= len(p.s) }

func (p *sqlDumpScanner) peek() byte {
	if p.eof() {
		return 0
	}
	return p.s[p.i]
}

// skipSpaceAndComments advances past whitespace, `-- ` / `#` line comments and
// `/* ... */` block comments (including MySQL conditional comments).
func (p *sqlDumpScanner) skipSpaceAndComments() {
	for !p.eof() {
		c := p.s[p.i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			p.i++
		case c == '-' && p.i+1 < len(p.s) && p.s[p.i+1] == '-':
			p.i += 2
			for !p.eof() && p.s[p.i] != '\n' {
				p.i++
			}
		case c == '#':
			for !p.eof() && p.s[p.i] != '\n' {
				p.i++
			}
		case c == '/' && p.i+1 < len(p.s) && p.s[p.i+1] == '*':
			p.i += 2
			for p.i+1 < len(p.s) && !(p.s[p.i] == '*' && p.s[p.i+1] == '/') {
				p.i++
			}
			if p.i+1 < len(p.s) {
				p.i += 2
			} else {
				p.i = len(p.s)
			}
		default:
			return
		}
	}
}

func isSQLIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '$'
}

// matchKeyword consumes kw (case-insensitive) when it sits on a word boundary.
func (p *sqlDumpScanner) matchKeyword(kw string) bool {
	p.skipSpaceAndComments()
	if p.i+len(kw) > len(p.s) || !strings.EqualFold(p.s[p.i:p.i+len(kw)], kw) {
		return false
	}
	if p.i+len(kw) < len(p.s) && isSQLIdentChar(p.s[p.i+len(kw)]) {
		return false
	}
	p.i += len(kw)
	return true
}

// skipQuoted advances past a quoted string/identifier starting at the opening
// quote. Backslash escapes and doubled quotes are both honoured.
func (p *sqlDumpScanner) skipQuoted(quote byte) error {
	p.i++ // opening quote
	for !p.eof() {
		c := p.s[p.i]
		if c == '\\' {
			p.i += 2
			continue
		}
		if c == quote {
			if p.i+1 < len(p.s) && p.s[p.i+1] == quote {
				p.i += 2
				continue
			}
			p.i++
			return nil
		}
		p.i++
	}
	return errors.New("SQL 导出文件存在未闭合的引号")
}

// skipStatement advances to just after the next statement terminator `;`.
func (p *sqlDumpScanner) skipStatement() error {
	for !p.eof() {
		c := p.s[p.i]
		switch c {
		case '\'', '"', '`':
			if err := p.skipQuoted(c); err != nil {
				return err
			}
		case '-':
			if p.i+1 < len(p.s) && p.s[p.i+1] == '-' {
				for !p.eof() && p.s[p.i] != '\n' {
					p.i++
				}
			} else {
				p.i++
			}
		case '#':
			for !p.eof() && p.s[p.i] != '\n' {
				p.i++
			}
		case '/':
			if p.i+1 < len(p.s) && p.s[p.i+1] == '*' {
				p.i += 2
				for p.i+1 < len(p.s) && !(p.s[p.i] == '*' && p.s[p.i+1] == '/') {
					p.i++
				}
				if p.i+1 < len(p.s) {
					p.i += 2
				} else {
					p.i = len(p.s)
				}
			} else {
				p.i++
			}
		case ';':
			p.i++
			return nil
		default:
			p.i++
		}
	}
	return nil
}

// readIdentifierPart reads one bare or backtick-quoted identifier.
func (p *sqlDumpScanner) readIdentifierPart() (string, error) {
	p.skipSpaceAndComments()
	if p.eof() {
		return "", errors.New("SQL 语句不完整")
	}
	if p.peek() == '`' {
		p.i++
		var b strings.Builder
		for !p.eof() {
			c := p.s[p.i]
			if c == '`' {
				if p.i+1 < len(p.s) && p.s[p.i+1] == '`' {
					b.WriteByte('`')
					p.i += 2
					continue
				}
				p.i++
				return b.String(), nil
			}
			b.WriteByte(c)
			p.i++
		}
		return "", errors.New("SQL 导出文件存在未闭合的反引号")
	}
	start := p.i
	for !p.eof() && isSQLIdentChar(p.s[p.i]) {
		p.i++
	}
	if p.i == start {
		return "", fmt.Errorf("SQL 语句中出现意外字符 %q", string(p.s[p.i]))
	}
	return p.s[start:p.i], nil
}

// readTableName reads `schema`.`table` / table and returns the final table name.
func (p *sqlDumpScanner) readTableName() (string, error) {
	name, err := p.readIdentifierPart()
	if err != nil {
		return "", err
	}
	for {
		p.skipSpaceAndComments()
		if p.eof() || p.peek() != '.' {
			return name, nil
		}
		p.i++
		name, err = p.readIdentifierPart()
		if err != nil {
			return "", err
		}
	}
}

// readIdentifierList reads `(col1, `col2`, ...)`.
func (p *sqlDumpScanner) readIdentifierList() ([]string, error) {
	p.skipSpaceAndComments()
	if p.peek() != '(' {
		return nil, errors.New("SQL 列表缺少左括号")
	}
	p.i++
	cols := make([]string, 0, 6)
	for {
		col, err := p.readIdentifierPart()
		if err != nil {
			return nil, err
		}
		cols = append(cols, col)
		p.skipSpaceAndComments()
		switch p.peek() {
		case ',':
			p.i++
		case ')':
			p.i++
			return cols, nil
		default:
			return nil, errors.New("SQL 列名列表格式不正确")
		}
	}
}

type sqlValue struct {
	text   string
	isNull bool
}

// readSQLString reads a quoted SQL string value and decodes MySQL escapes.
func (p *sqlDumpScanner) readSQLString(quote byte) (string, error) {
	p.i++ // opening quote
	var b strings.Builder
	for !p.eof() {
		c := p.s[p.i]
		if c == '\\' {
			if p.i+1 >= len(p.s) {
				return "", errors.New("SQL 导出文件存在未闭合的字符串")
			}
			next := p.s[p.i+1]
			switch next {
			case '0':
				b.WriteByte(0)
			case 'b':
				b.WriteByte('\b')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'Z':
				b.WriteByte(26)
			default:
				b.WriteByte(next)
			}
			p.i += 2
			continue
		}
		if c == quote {
			if p.i+1 < len(p.s) && p.s[p.i+1] == quote {
				b.WriteByte(quote)
				p.i += 2
				continue
			}
			p.i++
			return b.String(), nil
		}
		b.WriteByte(c)
		p.i++
	}
	return "", errors.New("SQL 导出文件存在未闭合的字符串")
}

// readSQLValue reads one tuple value: quoted string (optionally introduced by a
// charset marker such as _binary or _utf8mb4), NULL, or a bare literal.
func (p *sqlDumpScanner) readSQLValue() (sqlValue, error) {
	p.skipSpaceAndComments()
	if p.eof() {
		return sqlValue{}, errors.New("SQL VALUES 元组不完整")
	}
	c := p.peek()
	if c == '\'' || c == '"' {
		s, err := p.readSQLString(c)
		if err != nil {
			return sqlValue{}, err
		}
		return sqlValue{text: s}, nil
	}
	// Charset introducer, e.g. _binary '...' or _utf8mb4"..."
	if c == '_' {
		start := p.i
		p.i++
		for !p.eof() && isSQLIdentChar(p.s[p.i]) {
			p.i++
		}
		p.skipSpaceAndComments()
		if p.peek() == '\'' || p.peek() == '"' {
			s, err := p.readSQLString(p.peek())
			if err != nil {
				return sqlValue{}, err
			}
			return sqlValue{text: s}, nil
		}
		// Not an introducer: rewind and treat as a bare literal below.
		p.i = start
	}
	// Bare literal (number, 0x.. hex, function call, etc.) up to , or ).
	start := p.i
	depth := 0
	for !p.eof() {
		ch := p.s[p.i]
		if ch == '\'' || ch == '"' {
			if err := p.skipQuoted(ch); err != nil {
				return sqlValue{}, err
			}
			continue
		}
		if ch == '(' {
			depth++
		} else if ch == ')' {
			if depth == 0 {
				break
			}
			depth--
		} else if ch == ',' && depth == 0 {
			break
		}
		p.i++
	}
	raw := strings.TrimSpace(p.s[start:p.i])
	if raw == "" {
		return sqlValue{}, errors.New("SQL VALUES 中存在空值")
	}
	if strings.EqualFold(raw, "NULL") {
		return sqlValue{isNull: true}, nil
	}
	return sqlValue{text: raw}, nil
}

// readValueTuple reads `(v1, v2, ...)` and returns its values.
func (p *sqlDumpScanner) readValueTuple() ([]sqlValue, error) {
	p.skipSpaceAndComments()
	if p.peek() != '(' {
		return nil, errors.New("SQL VALUES 缺少左括号")
	}
	p.i++
	vals := make([]sqlValue, 0, 6)
	for {
		v, err := p.readSQLValue()
		if err != nil {
			return nil, err
		}
		vals = append(vals, v)
		p.skipSpaceAndComments()
		switch p.peek() {
		case ',':
			p.i++
		case ')':
			p.i++
			return vals, nil
		default:
			return nil, errors.New("SQL VALUES 元组格式不正确")
		}
	}
}

// yourlsItemFromValues maps one YOURLS row onto an ImportItem using the shared
// foreign field aliases (keyword → custom code, url → target, title → title).
func yourlsItemFromValues(cols []string, vals []sqlValue) (ImportItem, error) {
	row := make(map[string]string, 3)
	for i, raw := range cols {
		if i >= len(vals) || vals[i].isNull {
			continue
		}
		key := normalizeImportKey(raw)
		switch key {
		case "url", "title", "keyword":
			row[key] = vals[i].text
		}
	}
	if strings.TrimSpace(row["url"]) == "" {
		return ImportItem{}, errors.New("YOURLS 链接行缺少 url 值")
	}
	return foreignItemFromRow(row), nil
}

// parseInsertStatement parses an INSERT statement whose leading INSERT keyword
// has already been consumed by the caller. It returns the parsed rows plus
// whether the statement targets a yourls_url table.
func (p *sqlDumpScanner) parseInsertStatement() ([]ImportItem, bool, error) {
	for {
		p.skipSpaceAndComments()
		saved := p.i
		matched := false
		for _, opt := range []string{"LOW_PRIORITY", "DELAYED", "HIGH_PRIORITY", "IGNORE"} {
			if p.matchKeyword(opt) {
				matched = true
				break
			}
			p.i = saved
		}
		if !matched {
			break
		}
	}
	if !p.matchKeyword("INTO") {
		return nil, false, p.skipStatement()
	}
	table, err := p.readTableName()
	if err != nil {
		return nil, false, err
	}
	if !strings.HasSuffix(strings.ToLower(table), yourlsURLTableName) {
		return nil, false, p.skipStatement()
	}

	p.skipSpaceAndComments()
	cols := defaultYourlsColumns
	if p.peek() == '(' {
		explicit, cerr := p.readIdentifierList()
		if cerr != nil {
			return nil, false, fmt.Errorf("YOURLS 表 INSERT 列名解析失败：%w", cerr)
		}
		cols = explicit
	}
	hasURL := false
	for _, c := range cols {
		if normalizeImportKey(c) == "url" {
			hasURL = true
			break
		}
	}
	if !hasURL {
		return nil, false, errors.New("YOURLS 表 INSERT 缺少 url 列")
	}
	if !p.matchKeyword("VALUES") {
		return nil, true, errors.New("YOURLS 表 INSERT 缺少 VALUES 子句（仅支持 INSERT ... VALUES 导出）")
	}

	items := make([]ImportItem, 0, 16)
	for {
		p.skipSpaceAndComments()
		if p.peek() != '(' {
			return nil, true, errors.New("YOURLS 表 INSERT 的 VALUES 格式不正确")
		}
		vals, verr := p.readValueTuple()
		if verr != nil {
			return nil, true, fmt.Errorf("YOURLS 表 INSERT 第 %d 行解析失败：%w", len(items)+1, verr)
		}
		if len(vals) != len(cols) {
			return nil, true, fmt.Errorf("YOURLS 表 INSERT 第 %d 行列数不匹配（列 %d 个，值 %d 个）", len(items)+1, len(cols), len(vals))
		}
		item, ierr := yourlsItemFromValues(cols, vals)
		if ierr != nil {
			return nil, true, fmt.Errorf("YOURLS 表 INSERT 第 %d 行无效：%w", len(items)+1, ierr)
		}
		items = append(items, item)
		p.skipSpaceAndComments()
		switch p.peek() {
		case ',':
			p.i++
		case ';':
			p.i++
			return items, true, nil
		default:
			if p.eof() {
				return items, true, nil
			}
			return nil, true, fmt.Errorf("YOURLS 表 INSERT 第 %d 行后出现意外字符 %q", len(items), string(p.peek()))
		}
	}
}

// looksLikeSQLDump reports whether content is a SQL dump rather than CSV/JSON.
func looksLikeSQLDump(content string) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	upper := strings.ToUpper(trimmed)
	for _, prefix := range []string{"--", "/*", "#", "SET ", "LOCK ", "CREATE ", "DROP ", "INSERT ", "REPLACE "} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return false
}

// parseYourlsSQLDump scans a YOURLS SQL dump and returns the rows found in
// INSERT statements targeting `<prefix>yourls_url`.
func parseYourlsSQLDump(content string) ([]ImportItem, error) {
	p := &sqlDumpScanner{s: strings.TrimPrefix(content, "\ufeff")}
	items := make([]ImportItem, 0, 16)
	foundTable := false
	for {
		p.skipSpaceAndComments()
		if p.eof() {
			break
		}
		saved := p.i
		if p.matchKeyword("INSERT") {
			stmtItems, isYourls, err := p.parseInsertStatement()
			if err != nil {
				return nil, err
			}
			if isYourls {
				foundTable = true
				items = append(items, stmtItems...)
			}
			continue
		}
		p.i = saved
		if err := p.skipStatement(); err != nil {
			return nil, err
		}
	}
	if !foundTable {
		return nil, fmt.Errorf("未在 SQL 文件中找到 YOURLS 链接表（*%s）的 INSERT 数据；请确认导出的是 YOURLS 数据库", yourlsURLTableName)
	}
	return items, nil
}
