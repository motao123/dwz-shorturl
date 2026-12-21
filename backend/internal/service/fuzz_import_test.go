package service

import (
	"testing"

	"dwz-admin/internal/pkg"
)

// Fuzz targets for the third-party import parsers (route planning item 4.5).
// These parsers consume arbitrary user-uploaded CSV / JSON / SQL dumps, so the
// contract under fuzzing is: never panic, and never return an invalid custom
// code (invalid slugs must be dropped so the link falls back to auto-generation).

func FuzzParseForeignImport(f *testing.F) {
	f.Add([]byte("url,title,custom\nhttps://example.com/a,Title,abc123\n"))
	f.Add([]byte(`[{"long_url":"https://example.com/a","title":"T","back_half":"promo"}]`))
	f.Add([]byte("INSERT INTO `yourls_url` VALUES ('abc','https://example.com/x','T',NULL,'',0);"))
	f.Add([]byte("target\tcustomurl\tdescription\nhttps://example.com/x\tkutt01\tK\n"))
	f.Add([]byte("Short URL,Long URL,Title\nhttps://s.test/abc123,https://example.com/a,A\n"))
	f.Add([]byte("\ufeffurl,title,custom\r\n\"https://example.com/q,1\",\"a\"\"b\",x-y_z\r\n"))
	f.Add([]byte(""))
	f.Fuzz(func(t *testing.T, content []byte) {
		for _, source := range []string{"bitly", "yourls", "kutt", "shlink", "generic"} {
			for _, format := range []string{"", "csv", "json", "sql"} {
				items, err := ParseForeignImport(source, format, string(content))
				if err != nil {
					continue
				}
				for _, item := range items {
					if item.Custom != "" && !pkg.IsValidCustomCode(item.Custom) {
						t.Fatalf("%s/%s produced invalid custom code %q", source, format, item.Custom)
					}
				}
			}
		}
	})
}

func FuzzParseYourlsSQLDump(f *testing.F) {
	f.Add("INSERT INTO `yourls_url` VALUES ('abc','https://example.com/a','Title',NULL,'',0);")
	f.Add("INSERT INTO `db`.`wp_yourls_url` (`url`,`keyword`,`title`) VALUES ('https://example.com/b','promo','P'),('https://example.com/c','ab','C');")
	f.Add("CREATE TABLE x (id int);\n-- comment\nLOCK TABLES `yourls_url` WRITE;")
	f.Add("INSERT INTO yourls_url VALUES ('a\\'b','https://example.com/q','It\\\\\\'s',1,2,3),;")
	f.Add("INSERT INTO other_table VALUES ('x','y');")
	f.Fuzz(func(t *testing.T, dump string) {
		items, err := ParseForeignImport("yourls", "sql", dump)
		if err != nil {
			return
		}
		for _, item := range items {
			if item.Custom != "" && !pkg.IsValidCustomCode(item.Custom) {
				t.Fatalf("invalid custom code %q parsed from dump", item.Custom)
			}
		}
	})
}
