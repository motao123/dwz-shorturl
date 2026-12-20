package service

import (
	"strings"
	"testing"
)

func TestParseForeignImportBitlyCSVAndJSON(t *testing.T) {
	csvBody := "Long URL,Title,Tags,Back half,Created\n" +
		"https://example.com/a,着陆页 A,spring,abc123,2026-01-01\n" +
		"https://example.com/b,Landing B,,bad!!,2026-01-02\n"
	items, err := ParseForeignImport("bitly", "csv", csvBody)
	if err != nil {
		t.Fatalf("bitly csv: %v", err)
	}
	if len(items) != 2 || items[0].URL != "https://example.com/a" || items[0].Title != "着陆页 A" || items[0].Custom != "abc123" {
		t.Fatalf("unexpected first row: %+v", items[0])
	}
	if items[1].URL != "https://example.com/b" || items[1].Custom != "" {
		t.Errorf("invalid back-half must be dropped: %+v", items[1])
	}

	jsonBody := `[{"link":"https://bit.ly/xyz","long_url":"https://example.com/c","title":"C 页面","tags":["x"]}]`
	items, err = ParseForeignImport("bitly", "", jsonBody) // format inferred
	if err != nil {
		t.Fatalf("bitly json: %v", err)
	}
	if len(items) != 1 || items[0].URL != "https://example.com/c" || items[0].Title != "C 页面" {
		t.Fatalf("unexpected json row: %+v", items)
	}
}

func TestParseForeignImportYOURLSCSV(t *testing.T) {
	body := "\xef\xbb\xbf" + "keyword,url,title,timestamp,clicks,ip\n" +
		"promo01,https://example.com/promo,活动页,1700000000,3,1.2.3.4\n"
	items, err := ParseForeignImport("yourls", "csv", body)
	if err != nil {
		t.Fatalf("yourls csv: %v", err)
	}
	if len(items) != 1 || items[0].URL != "https://example.com/promo" || items[0].Title != "活动页" || items[0].Custom != "promo01" {
		t.Fatalf("unexpected yourls item: %+v", items)
	}
}

func TestParseForeignImportKuttJSONAndCSV(t *testing.T) {
	jsonBody := `[{"target":"https://example.com/k1","customurl":"kutt001","description":"Kutt 链接"},{"target":"https://example.com/k2","slug":"another2"}]`
	items, err := ParseForeignImport("kutt", "json", jsonBody)
	if err != nil {
		t.Fatalf("kutt json: %v", err)
	}
	if len(items) != 2 || items[0].URL != "https://example.com/k1" || items[0].Custom != "kutt001" || items[0].Title != "Kutt 链接" || items[1].Custom != "another2" {
		t.Fatalf("unexpected kutt items: %+v", items)
	}
	csvBody := "target,slug,description\nhttps://example.com/k3,slug123,\"含,逗号的标题\"\n"
	items, err = ParseForeignImport("kutt", "csv", csvBody)
	if err != nil || len(items) != 1 || items[0].URL != "https://example.com/k3" || items[0].Custom != "slug123" || items[0].Title != "含,逗号的标题" {
		t.Fatalf("kutt csv: %+v err=%v", items, err)
	}
}

func TestParseForeignImportShlinkNestedJSONAndCSV(t *testing.T) {
	nested := `{"shortUrls":{"data":[
		{"shortCode":"sh0001","longUrl":"https://example.com/s1","title":"Shlink 1","visitsCount":10},
		{"shortCode":"sh0002","longUrl":"https://example.com/s2","title":"","visitsCount":0}
	],"pagination":{"totalCount":2}}}`
	items, err := ParseForeignImport("shlink", "json", nested)
	if err != nil {
		t.Fatalf("shlink nested json: %v", err)
	}
	if len(items) != 2 || items[0].URL != "https://example.com/s1" || items[0].Custom != "sh0001" || items[0].Title != "Shlink 1" || items[1].Custom != "sh0002" {
		t.Fatalf("unexpected shlink json items: %+v", items)
	}

	csvBody := "Short URL,Long URL,Title,Tags,Visits\nhttps://s.example/short02,https://example.com/s3,页面三,,\n"
	items, err = ParseForeignImport("shlink", "csv", csvBody)
	if err != nil {
		t.Fatalf("shlink csv: %v", err)
	}
	if len(items) != 1 || items[0].URL != "https://example.com/s3" || items[0].Custom != "short02" || items[0].Title != "页面三" {
		t.Fatalf("unexpected shlink csv items: %+v", items)
	}
}

func TestParseForeignImportErrors(t *testing.T) {
	if _, err := NormalizeForeignSource("bitbucket"); err == nil || !strings.Contains(err.Error(), "不支持的导入来源") {
		t.Errorf("unknown source must fail, got %v", err)
	}
	if src, err := NormalizeForeignSource(" Generic "); err != nil || src != "" {
		t.Errorf("generic must normalize to empty, got %q %v", src, err)
	}
	if _, err := ParseForeignImport("bitly", "csv", "foo,bar\n1,2\n"); err == nil || !strings.Contains(err.Error(), "未识别到链接列") {
		t.Errorf("missing url column must fail, got %v", err)
	}
	if _, err := ParseForeignImport("kutt", "json", `{"nope":1}`); err == nil || !strings.Contains(err.Error(), "结构不支持") {
		t.Errorf("unexpected json shape must fail, got %v", err)
	}
	if _, err := ParseForeignImport("bitly", "json", `[{"title":"only title"}]`); err == nil || !strings.Contains(err.Error(), "未找到链接字段") {
		t.Errorf("json without url field must fail, got %v", err)
	}
	if _, err := ParseForeignImport("bitly", "xml", "x"); err == nil || !strings.Contains(err.Error(), "不支持的导入格式") {
		t.Errorf("bad format must fail, got %v", err)
	}
	if _, err := ParseForeignImport("yourls", "csv", "url,title\n"); err != nil {
		t.Errorf("header-only csv should return empty list, got %v", err)
	} else if _, err := ParseForeignImport("yourls", "csv", strings.Repeat(" ", 10)); err == nil {
		t.Error("blank content must fail")
	}
}
