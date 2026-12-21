package migration

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"gorm.io/gorm"
)

// ApplyLegacySchema is the Go port of the retired
// backend/migrations/php/legacy_schema.php. It performs the data-dependent
// legacy wjoy_log migration that cannot be expressed as plain SQL:
//
//  1. create missing legacy columns (url_hash / clicks / created_at / expire_at)
//  2. decode base64-encoded legacy targets and backfill url_hash = MD5(longurl)
//  3. create the unique indexes only when the data has no duplicates/empties
//
// It is non-destructive (never drops tables or rows) and idempotent. The
// migration is registered as php/legacy_schema.sql; cmd/migrate dispatches that
// key here instead of executing it as plain SQL.
func ApplyLegacySchema(db *gorm.DB, dryRun bool, logf func(string, ...interface{})) error {
	if logf == nil {
		logf = func(format string, args ...interface{}) { fmt.Printf(format+"\n", args...) }
	}
	m := db.Migrator()
	if !m.HasTable("wjoy_log") {
		return fmt.Errorf("未找到 wjoy_log 表；全新安装请运行统一迁移（cmd/migrate）")
	}
	dialect := db.Dialector.Name()
	sqlite := dialect == "sqlite"

	type colDef struct {
		name   string
		mysql  string
		sqlite string
	}
	columns := []colDef{
		{"url_hash", "char(32) NOT NULL DEFAULT '' AFTER `longurl`", "char(32) NOT NULL DEFAULT ''"},
		{"clicks", "int unsigned NOT NULL DEFAULT 0 AFTER `url_hash`", "int NOT NULL DEFAULT 0"},
		{"created_at", "timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP AFTER `clicks`", "datetime"},
		{"expire_at", "datetime DEFAULT NULL AFTER `created_at`", "datetime DEFAULT NULL"},
	}
	for _, col := range columns {
		if m.HasColumn("wjoy_log", col.name) {
			logf("列 %s 已存在", col.name)
			continue
		}
		def := col.mysql
		if sqlite {
			def = col.sqlite
		}
		sql := fmt.Sprintf("ALTER TABLE `wjoy_log` ADD COLUMN `%s` %s", col.name, def)
		if dryRun {
			logf("[dry-run] 添加列 %s: %s", col.name, sql)
			continue
		}
		if err := db.Exec(sql).Error; err != nil {
			return fmt.Errorf("添加列 %s失败：%w", col.name, err)
		}
		logf("添加列 %s", col.name)
	}
	if dryRun {
		logf("dry-run 不扫描或修改 URL 数据，也不创建依赖数据状态的唯一索引")
		return nil
	}

	type legacyRow struct {
		ID      uint64 `gorm:"column:Id"`
		LongURL string `gorm:"column:longurl"`
	}
	var rows []legacyRow
	if err := db.Table("wjoy_log").Select("`Id`, `longurl`").Order("`Id`").Find(&rows).Error; err != nil {
		return fmt.Errorf("读取旧数据失败：%w", err)
	}
	converted, hashed, invalid, hashConflicts := 0, 0, 0, 0
	for _, row := range rows {
		stored := row.LongURL
		plain := DecodeLegacyURL(stored)
		if !isValidHTTPURL(plain) {
			invalid++
			continue
		}
		sum := md5.Sum([]byte(plain))
		hash := hex.EncodeToString(sum[:])
		err := db.Exec("UPDATE `wjoy_log` SET `longurl` = ?, `url_hash` = ? WHERE `Id` = ?", plain, hash, row.ID).Error
		if err != nil {
			if isDuplicateErr(err) {
				hashConflicts++
				continue
			}
			return fmt.Errorf("更新 Id=%d 失败：%w", row.ID, err)
		}
		if plain != stored {
			converted++
		}
		hashed++
	}
	logf("URL 迁移完成：%d 条 base64 转为明文，%d 条写入哈希，%d 条无效/非 HTTP(S) 数据保持不变，%d 条因现有唯一哈希冲突保持不变",
		converted, hashed, invalid, hashConflicts)

	count := func(sql, desc string) (int64, error) {
		var n int64
		if err := db.Raw(sql).Scan(&n).Error; err != nil {
			return 0, fmt.Errorf("%s失败：%w", desc, err)
		}
		return n, nil
	}
	uidDuplicates, err := count("SELECT COUNT(*) FROM (SELECT `uid` FROM `wjoy_log` WHERE `uid` IS NOT NULL AND `uid` <> '' GROUP BY `uid` HAVING COUNT(*) > 1) AS d", "统计重复短码")
	if err != nil {
		return err
	}
	hashDuplicates, err := count("SELECT COUNT(*) FROM (SELECT `url_hash` FROM `wjoy_log` WHERE `url_hash` <> '' GROUP BY `url_hash` HAVING COUNT(*) > 1) AS d", "统计重复 URL")
	if err != nil {
		return err
	}
	emptyUIDs, err := count("SELECT COUNT(*) FROM `wjoy_log` WHERE `uid` IS NULL OR `uid` = ''", "统计空短码")
	if err != nil {
		return err
	}
	emptyHashes, err := count("SELECT COUNT(*) FROM `wjoy_log` WHERE `url_hash` = ''", "统计空哈希")
	if err != nil {
		return err
	}

	addIndex := func(name, mysqlDDL, sqliteDDL string) error {
		if m.HasIndex("wjoy_log", name) {
			return nil
		}
		sql := mysqlDDL
		if sqlite {
			sql = sqliteDDL
		}
		if err := db.Exec(sql).Error; err != nil {
			return fmt.Errorf("创建索引 %s 失败：%w", name, err)
		}
		logf("创建索引 %s", name)
		return nil
	}

	indexFailure := false
	if !m.HasIndex("wjoy_log", "uniq_uid") {
		if uidDuplicates == 0 && emptyUIDs == 0 {
			if err := addIndex("uniq_uid",
				"ALTER TABLE `wjoy_log` ADD UNIQUE KEY `uniq_uid` (`uid`)",
				"CREATE UNIQUE INDEX `uniq_uid` ON `wjoy_log` (`uid`)"); err != nil {
				return err
			}
		} else {
			logf("无法创建 uniq_uid：存在 %d 组重复短码、%d 条空短码，请人工处理后重跑迁移", uidDuplicates, emptyUIDs)
			indexFailure = true
		}
	}
	if !m.HasIndex("wjoy_log", "uniq_hash") {
		if hashDuplicates == 0 && emptyHashes == 0 {
			if err := addIndex("uniq_hash",
				"ALTER TABLE `wjoy_log` ADD UNIQUE KEY `uniq_hash` (`url_hash`)",
				"CREATE UNIQUE INDEX `uniq_hash` ON `wjoy_log` (`url_hash`)"); err != nil {
				return err
			}
		} else {
			logf("无法创建 uniq_hash：存在 %d 组重复 URL、%d 条空哈希；数据未删除，请人工决定如何合并后重跑迁移", hashDuplicates, emptyHashes)
			indexFailure = true
		}
	}
	if err := addIndex("idx_created_at",
		"ALTER TABLE `wjoy_log` ADD KEY `idx_created_at` (`created_at`)",
		"CREATE INDEX `idx_created_at` ON `wjoy_log` (`created_at`)"); err != nil {
		return err
	}
	if err := addIndex("idx_clicks",
		"ALTER TABLE `wjoy_log` ADD KEY `idx_clicks` (`clicks`)",
		"CREATE INDEX `idx_clicks` ON `wjoy_log` (`clicks`)"); err != nil {
		return err
	}
	if indexFailure {
		return fmt.Errorf("迁移未完成：必需的唯一索引未全部安装。修复以上数据问题后重新运行迁移")
	}
	logf("迁移完成。未删除任何表或记录。")
	return nil
}

var legacyHTTPPrefixRE = regexp.MustCompile(`(?i)^https?://`)

// DecodeLegacyURL mirrors the PHP decodeLegacyUrl helper: plain http(s) URLs
// pass through; a base64 payload is decoded only when re-encoding is canonical
// and the decoded value is a valid http(s) URL.
func DecodeLegacyURL(value string) string {
	if legacyHTTPPrefixRE.MatchString(value) {
		return value
	}
	var decoded []byte
	var err error
	if strings.HasSuffix(value, "=") || len(value)%4 == 0 {
		decoded, err = base64.StdEncoding.DecodeString(value)
	}
	if err != nil || decoded == nil {
		decoded, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(value, "="))
	}
	if err != nil {
		return value
	}
	if strings.TrimRight(base64.StdEncoding.EncodeToString(decoded), "=") != strings.TrimRight(value, "=") {
		return value
	}
	plain := string(decoded)
	if !isValidHTTPURL(plain) {
		return value
	}
	return plain
}

func isValidHTTPURL(raw string) bool {
	if raw == "" || strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return legacyHTTPPrefixRE.MatchString(raw)
}

func isDuplicateErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "1062") || strings.Contains(msg, "Duplicate entry") ||
		strings.Contains(msg, "UNIQUE constraint failed")
}
