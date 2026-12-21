package service

import (
	"strings"
	"testing"
)

const yourlsDumpSample = "-- MySQL dump 10.13  Distrib 8.0.36\n" +
	"/*!40101 SET @OLD_CHARACTER_SET_CLIENT=@@CHARACTER_SET_CLIENT */;\n" +
	"# phpMyAdmin SQL Dump\n" +
	"SET SQL_MODE = \"NO_AUTO_VALUE_ON_ZERO\";\n" +
	"CREATE TABLE `wp_yourls_options` (\n" +
	"  `option_name` varchar(64) NOT NULL,\n" +
	"  `option_value` text\n" +
	") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;\n" +
	"INSERT INTO `wp_yourls_options` VALUES ('db_version','1.9.2'),('next_id','3;4');\n" +
	"/*!40000 ALTER TABLE `wp_yourls_url` DISABLE KEYS */;\n" +
	"LOCK TABLES `wp_yourls_url` WRITE;\n" +
	"INSERT INTO `wp_yourls_url` VALUES " +
	"('abc123','https://example.com/a','Title A','2024-01-01 00:00:00','1.2.3.4',5)," +
	"('promo','https://example.com/b','It\\'s a \\\"test\\\" \\\\ path',NULL,'',0)," +
	"('def345','https://example.com/c','Line1\\nLine2',NULL,NULL,1);\n" +
	"UNLOCK TABLES;\n" +
	"-- Dump completed\n"

func TestParseYourlsSQLDumpStandardOrderAndAutodetect(t *testing.T) {
	for _, format := range []string{"sql", ""} {
		items, err := ParseForeignImport("yourls", format, yourlsDumpSample)
		if err != nil {
			t.Fatalf("format %q: %v", format, err)
		}
		if len(items) != 3 {
			t.Fatalf("format %q: got %d items, want 3: %+v", format, len(items), items)
		}
		if items[0].URL != "https://example.com/a" || items[0].Title != "Title A" || items[0].Custom != "abc123" {
			t.Errorf("item0 = %+v", items[0])
		}
		// Since v1.27 a 3-16 char lowercase keyword such as "promo" is a valid
		// custom code and is preserved; only invalid keywords are dropped (see
		// the "zz" case in TestParseYourlsSQLDumpColumnListAndVariants).
		if items[1].URL != "https://example.com/b" || items[1].Custom != "promo" || items[1].Title != `It's a "test" \ path` {
			t.Errorf("item1 = %+v", items[1])
		}
		if items[2].Custom != "def345" || items[2].Title != "Line1\nLine2" {
			t.Errorf("item2 = %+v", items[2])
		}
	}
}

func TestParseYourlsSQLDumpColumnListAndVariants(t *testing.T) {
	dump := "INSERT IGNORE INTO `db`.`yourls_url` (`url`, `title`, `keyword`, `clicks`) VALUES\n" +
		"('https://example.com/x','X title','ab12cd',3),\n" +
		"('https://example.com/y',NULL,'zz',0);\n"
	items, err := ParseForeignImport("yourls", "sql", dump)
	if err != nil {
		t.Fatalf("column list: %v", err)
	}
	if len(items) != 2 || items[0].URL != "https://example.com/x" || items[0].Title != "X title" || items[0].Custom != "ab12cd" {
		t.Fatalf("items = %+v", items)
	}
	if items[1].URL != "https://example.com/y" || items[1].Title != "" || items[1].Custom != "" {
		t.Errorf("item1 = %+v", items[1])
	}

	// Charset introducer, doubled quotes, double-quoted strings and a lower-case
	// insert without backticks are all accepted.
	quoted := "insert into wp_yourls_url values ('cd34ef','https://example.com/q','_binary ''quoted'' / _utf8mb4 \"double\"',0,0,0);"
	items, err = ParseForeignImport("yourls", "", quoted)
	if err != nil {
		t.Fatalf("quoted: %v", err)
	}
	if len(items) != 1 || items[0].Title != `_binary 'quoted' / _utf8mb4 "double"` {
		t.Errorf("quoted item = %+v", items)
	}

	// Format detection must not misclassify YOURLS CSV exports.
	csvItems, err := ParseForeignImport("yourls", "", "keyword,url,title\nabc123,https://example.com/csv,CSV title\n")
	if err != nil || len(csvItems) != 1 || csvItems[0].Custom != "abc123" {
		t.Fatalf("yourls csv still works: items=%+v err=%v", csvItems, err)
	}
}

func TestParseYourlsSQLDumpCharsetIntroducer(t *testing.T) {
	dump := "INSERT INTO `yourls_url` VALUES ('abc123','https://example.com/i',_binary 'intro title','2024-01-01 00:00:00','',0);"
	items, err := ParseForeignImport("yourls", "sql", dump)
	if err != nil {
		t.Fatalf("introducer: %v", err)
	}
	if len(items) != 1 || items[0].Title != "intro title" {
		t.Errorf("items = %+v", items)
	}
	// A leading underscore value that is not an introducer stays a literal.
	dump = "INSERT INTO `yourls_url` (url, title, keyword) VALUES ('https://example.com/u',_under,'abc123');"
	items, err = ParseForeignImport("yourls", "sql", dump)
	if err != nil || len(items) != 1 || items[0].Title != "_under" {
		t.Errorf("underscore literal: items=%+v err=%v", items, err)
	}
}

func TestParseYourlsSQLDumpErrors(t *testing.T) {
	cases := []struct {
		name    string
		format  string
		content string
		want    string
	}{
		{"no link table", "sql", "CREATE TABLE x (id int);\nINSERT INTO `wp_yourls_options` VALUES ('a','b');", "未在 SQL 文件中找到 YOURLS 链接表"},
		{"missing values", "sql", "INSERT INTO `yourls_url` (keyword, url) SELECT 'a','b';", "缺少 VALUES"},
		{"missing url column", "sql", "INSERT INTO `yourls_url` (keyword, title) VALUES ('a','b');", "缺少 url 列"},
		{"column count mismatch", "sql", "INSERT INTO `yourls_url` VALUES ('a','https://example.com');", "列数不匹配"},
		{"empty url", "sql", "INSERT INTO `yourls_url` VALUES ('a','', 't','x','',0);", "缺少 url 值"},
		{"unterminated string", "sql", "INSERT INTO `yourls_url` VALUES ('a','https://example.com/x','oops);", "未闭合"},
		{"bad tuple", "sql", "INSERT INTO `yourls_url` VALUES 'a';", "VALUES 格式不正确"},
		{"unexpected after tuple", "sql", "INSERT INTO `yourls_url` (url) VALUES ('https://example.com/a') x;", "意外字符"},
		{"bad ident list", "sql", "INSERT INTO `yourls_url` (url,) VALUES ('x');", "列名解析失败"},
		{"bad value", "sql", "INSERT INTO `yourls_url` (url) VALUES ('https://e.com/a' ;", "元组格式不正确"},
		{"unterminated backtick", "sql", "INSERT INTO `yourls_url VALUES ('a');", "未闭合"},
		{"bad format", "xml", "<x/>", "不支持的导入格式"},
		{"empty sql rows", "sql", "-- just a comment\nSELECT 1;", "未在 SQL 文件中找到 YOURLS 链接表"},
	}
	for _, tc := range cases {
		_, err := ParseForeignImport("yourls", tc.format, tc.content)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err=%v, want substring %q", tc.name, err, tc.want)
		}
	}

	// sql format is only valid for YOURLS.
	if _, err := ParseForeignImport("bitly", "sql", "INSERT INTO yourls_url VALUES ('a');"); err == nil || !strings.Contains(err.Error(), "仅支持 YOURLS") {
		t.Errorf("bitly sql error = %v", err)
	}
	// YOURLS dump with link table but zero rows.
	if _, err := ParseForeignImport("yourls", "sql", "CREATE TABLE `yourls_url` (id int);"); err == nil || !strings.Contains(err.Error(), "未在 SQL 文件中找到 YOURLS 链接表") {
		t.Errorf("empty yourls dump error = %v", err)
	}
	// Unterminated quote inside a skipped statement is still reported.
	if _, err := ParseForeignImport("yourls", "sql", "INSERT INTO `other` VALUES ('oops);"); err == nil || !strings.Contains(err.Error(), "未闭合") {
		t.Errorf("unterminated skipped statement error = %v", err)
	}
	if _, err := ParseForeignImport("yourls", "sql", "SELECT 'oops;"); err == nil || !strings.Contains(err.Error(), "未闭合") {
		t.Errorf("unterminated select error = %v", err)
	}
}

func TestLooksLikeSQLDump(t *testing.T) {
	for _, s := range []string{"-- dump", "/*!40101 SET x */;", "# c\nINSERT", "SET NAMES utf8;", "LOCK TABLES x WRITE;", "CREATE TABLE x", "INSERT INTO x", "  insert into x"} {
		if !looksLikeSQLDump(s) {
			t.Errorf("%q should look like SQL", s)
		}
	}
	for _, s := range []string{"", "   ", "url,title\nhttps://a", "[{\"url\":\"x\"}]", "{\"url\":\"x\"}"} {
		if looksLikeSQLDump(s) {
			t.Errorf("%q should not look like SQL", s)
		}
	}
}
