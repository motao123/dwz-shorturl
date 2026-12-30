// Command initdb is the Go replacement for the retired deploy/docker/init.php
// one-shot installer. It runs in the init image / Helm init Job and performs
// the same idempotent bootstrap:
//
//  1. wait for MySQL and create the database when missing
//  2. write /app/configs/config.yaml (shared with the backend container)
//  3. download the GeoIP ip2region database when absent (best-effort)
//  4. run the unified migrate tool (all migrations, including php/*.sql)
//  5. create the first administrator (username / password from the environment)
//
// It refuses weak or missing credentials, never prints secrets beyond the
// operator-supplied admin password notice, and exits non-zero on any failure so
// the orchestrator stops at "not ready" instead of "looks up".
package main

import (
	"bufio"
	"context"
	cryptorand "crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/pkg"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	dbNameRE       = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	trustedProxyRE = regexp.MustCompile(`^[0-9a-fA-F:./]+$`)
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func logLine(msg string) { fmt.Printf("[OK]  %s\n", msg) }

func logErr(msg string) { fmt.Fprintf(os.Stderr, "[ERR] %s\n", msg) }

func fatal(msg string) {
	logErr(msg)
	os.Exit(1)
}

func yamlQuote(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return `"` + v + `"`
}

func parseTrustedProxies(raw string) []string {
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		list = nil
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		v = strings.TrimSpace(v)
		if v == "" || !trustedProxyRE.MatchString(v) {
			continue
		}
		if strings.Contains(v, "/") {
			if _, _, err := net.ParseCIDR(v); err != nil {
				continue
			}
		} else if net.ParseIP(v) == nil {
			continue
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return []string{"127.0.0.1", "172.16.0.0/12"}
	}
	return out
}

type initConfig struct {
	DBHost, DBUser, DBPass, DBName  string
	DBPort                          int
	PublicBaseURL                   string
	RedisAddr, RedisPass            string
	AdminUser, AdminPass, AdminMail string
	AppKey                          string
	ResetAdmin                      bool
	BackupDir                       string
	TrustedProxies                  []string
	SMTPHost, SMTPUser, SMTPPass    string
	SMTPFrom, SMTPFromName          string
	SMTPPort                        int
	SMTPSSL                         bool
	GeoDir, GeoDst, GeoPath         string
	ConfigDir                       string
	MigrateBin, MigrationsDir       string
	DBWaitSeconds                   int
}

func loadInitConfig() (*initConfig, error) {
	c := &initConfig{
		DBHost:         envOr("DB_HOST", "mysql"),
		DBUser:         envOr("DB_USER", "dwz"),
		DBPass:         os.Getenv("DB_PASSWORD"),
		DBName:         envOr("DB_NAME", "dwz"),
		PublicBaseURL:  strings.TrimRight(envOr("PUBLIC_BASE_URL", "http://localhost"), "/"),
		RedisAddr:      envOr("REDIS_ADDR", "redis:6379"),
		RedisPass:      os.Getenv("REDIS_PASSWORD"),
		AdminUser:      envOr("ADMIN_USERNAME", "admin"),
		AdminPass:      os.Getenv("ADMIN_PASSWORD"),
		AdminMail:      envOr("ADMIN_EMAIL", "admin@localhost"),
		AppKey:         os.Getenv("APP_SECRET_KEY"),
		ResetAdmin:     os.Getenv("RESET_ADMIN_PASSWORD") == "1",
		BackupDir:      os.Getenv("BACKUP_DIR"),
		TrustedProxies: parseTrustedProxies(envOr("TRUSTED_PROXIES", `["127.0.0.1", "172.16.0.0/12"]`)),
		SMTPHost:       os.Getenv("SMTP_HOST"),
		SMTPUser:       os.Getenv("SMTP_USER"),
		SMTPPass:       os.Getenv("SMTP_PASSWORD"),
		SMTPFrom:       os.Getenv("SMTP_FROM"),
		SMTPFromName:   envOr("SMTP_FROM_NAME", "短网址"),
		ConfigDir:      envOr("DWZ_CONFIG_DIR", "/app/configs"),
		MigrateBin:     envOr("DWZ_MIGRATE_BIN", "/usr/local/bin/migrate"),
		MigrationsDir:  envOr("DWZ_MIGRATIONS_DIR", "/app/backend/migrations"),
	}
	port, err := strconv.Atoi(envOr("DB_PORT", "3306"))
	if err != nil {
		return nil, fmt.Errorf("DB_PORT 非法")
	}
	c.DBPort = port
	smtpPort, err := strconv.Atoi(envOr("SMTP_PORT", "465"))
	if err != nil {
		smtpPort = 465
	}
	c.SMTPPort = smtpPort
	sslRaw := strings.ToLower(strings.TrimSpace(envOr("SMTP_SSL", "true")))
	c.SMTPSSL = sslRaw != "0" && sslRaw != "false" && sslRaw != "no"
	if c.SMTPFrom == "" {
		c.SMTPFrom = c.SMTPUser
	}
	wait, err := strconv.Atoi(envOr("DB_WAIT_SECONDS", "120"))
	if err != nil || wait < 1 {
		wait = 120
	}
	c.DBWaitSeconds = wait

	geoDir := strings.TrimRight(envOr("GEOIP_DIR", "/app/data"), "/")
	c.GeoDir = geoDir
	if geoDir != "" {
		c.GeoDst = geoDir + "/ip2region.db"
	}
	c.GeoPath = envOr("GEOIP_DB_PATH", c.GeoDst)
	return c, nil
}

func (c *initConfig) validateAndFill() error {
	if c.DBPass == "" {
		return errors.New("缺少 DB_PASSWORD。请在 .env 中设置（见 deploy/.env.example）。")
	}
	if c.AdminPass == "" {
		return errors.New("缺少 ADMIN_PASSWORD。一键部署必须显式设置管理员初始密码，不提供默认弱口令。")
	}
	if len(c.AdminPass) < 8 {
		return errors.New("ADMIN_PASSWORD 至少 8 位。")
	}
	if !dbNameRE.MatchString(c.DBName) {
		return errors.New("DB_NAME 只允许字母/数字/下划线。")
	}
	if c.AppKey == "" {
		// Preserve an existing deployment's jwt secret/config.yaml instead of
		// silently rotating on every init container recreation. Rotating
		// invalidates admin/member sessions and password-link cookies, makes
		// member TOTP secrets unreadable and breaks member_secret-encrypted
		// notification channel configs + the alert gateway token. Only generate
		// a fresh key on a first-time install (or when the existing value is a
		// known insecure placeholder).
		if existing := existingAppKeyFromConfig(c.ConfigDir); existing != "" && !isPlaceholderAppKey(existing) {
			c.AppKey = existing
			logLine("未提供 APP_SECRET_KEY，沿用现有 config.yaml 中的密钥（不会轮换已有会话/加密数据）；建议在 .env 固定 APP_SECRET_KEY。")
		} else {
			buf := make([]byte, 32)
			if _, err := cryptorand.Read(buf); err != nil {
				return fmt.Errorf("生成 APP_SECRET_KEY 失败：%w", err)
			}
			c.AppKey = hex.EncodeToString(buf)
			logLine("未提供 APP_SECRET_KEY，本次随机生成（容器重建后会失效，建议在 .env 中固定）。")
		}
	}
	return nil
}

// existingAppKeyFromConfig reads jwt.member_secret (falling back to jwt.secret)
// from an existing config.yaml. Returning the previous key lets initdb avoid
// rotating user-visible secrets on upgrades when APP_SECRET_KEY was not pinned.
func existingAppKeyFromConfig(configDir string) string {
	if strings.TrimSpace(configDir) == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(configDir, "config.yaml"))
	if err != nil {
		return ""
	}
	inJWT := false
	fallback := ""
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			inJWT = strings.HasPrefix(strings.TrimSpace(line), "jwt:")
			continue
		}
		if !inJWT {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "member_secret:") {
			if v := unquoteInitScalar(strings.TrimPrefix(trimmed, "member_secret:")); v != "" {
				return v
			}
		}
		if strings.HasPrefix(trimmed, "secret:") {
			if v := unquoteInitScalar(strings.TrimPrefix(trimmed, "secret:")); v != "" {
				fallback = v
			}
		}
	}
	return fallback
}

func unquoteInitScalar(raw string) string {
	raw = strings.TrimSpace(raw)
	if i := strings.Index(raw, " #"); i >= 0 {
		raw = strings.TrimSpace(raw[:i])
	}
	if len(raw) >= 2 {
		if (raw[0] == '"' && raw[len(raw)-1] == '"') || (raw[0] == '\'' && raw[len(raw)-1] == '\'') {
			raw = raw[1 : len(raw)-1]
		}
	}
	return strings.TrimSpace(raw)
}

func isPlaceholderAppKey(key string) bool {
	switch key {
	case "change-me-to-random-32-bytes!!", "change-me-in-production-32bytes!":
		return true
	}
	return false
}

// buildYAML renders the shared backend config.yaml (0644 in the shared volume;
// the backend runs as an unprivileged user and must be able to read it).
func buildYAML(c *initConfig) string {
	marshalProxies, _ := json.Marshal(c.TrustedProxies)
	var b strings.Builder
	b.WriteString("server:\n")
	b.WriteString("  port: 8080\n")
	b.WriteString("  mode: release\n")
	b.WriteString("database:\n")
	b.WriteString("  host: " + yamlQuote(c.DBHost) + "\n")
	b.WriteString("  port: " + strconv.Itoa(c.DBPort) + "\n")
	b.WriteString("  user: " + yamlQuote(c.DBUser) + "\n")
	b.WriteString("  password: " + yamlQuote(c.DBPass) + "\n")
	b.WriteString("  dbname: " + yamlQuote(c.DBName) + "\n")
	b.WriteString("  charset: utf8mb4\n")
	b.WriteString("public_db:\n")
	b.WriteString("  host: " + yamlQuote(c.DBHost) + "\n")
	b.WriteString("  port: " + strconv.Itoa(c.DBPort) + "\n")
	b.WriteString("  user: " + yamlQuote(c.DBUser) + "\n")
	b.WriteString("  password: " + yamlQuote(c.DBPass) + "\n")
	b.WriteString("  dbname: " + yamlQuote(c.DBName) + "\n")
	b.WriteString("  charset: utf8mb4\n")
	b.WriteString("jwt:\n")
	b.WriteString("  secret: " + yamlQuote(c.AppKey) + "\n")
	b.WriteString("  member_secret: " + yamlQuote(c.AppKey) + "\n")
	b.WriteString("public:\n")
	b.WriteString("  base_url: " + yamlQuote(c.PublicBaseURL) + "\n")
	b.WriteString("  trusted_proxies: " + string(marshalProxies) + "\n")
	b.WriteString("redis:\n")
	b.WriteString("  addr: " + yamlQuote(c.RedisAddr) + "\n")
	b.WriteString("  password: " + yamlQuote(c.RedisPass) + "\n")
	b.WriteString("rate_limit:\n")
	b.WriteString("  single_max: 20\n")
	b.WriteString("  single_window: 60\n")
	b.WriteString("  batch_max: 100\n")
	b.WriteString("  batch_window: 60\n")
	b.WriteString("log:\n")
	b.WriteString("  level: info\n")
	b.WriteString("  format: json\n")
	b.WriteString("smtp:\n")
	b.WriteString("  host: " + yamlQuote(c.SMTPHost) + "\n")
	b.WriteString("  port: " + strconv.Itoa(c.SMTPPort) + "\n")
	b.WriteString("  user: " + yamlQuote(c.SMTPUser) + "\n")
	b.WriteString("  password: " + yamlQuote(c.SMTPPass) + "\n")
	b.WriteString("  from: " + yamlQuote(c.SMTPFrom) + "\n")
	b.WriteString("  from_name: " + yamlQuote(c.SMTPFromName) + "\n")
	b.WriteString("  ssl: " + strconv.FormatBool(c.SMTPSSL) + "\n")
	b.WriteString("geoip:\n")
	b.WriteString("  db_path: " + yamlQuote(c.GeoPath) + "\n")
	if c.BackupDir != "" {
		b.WriteString("backup:\n")
		b.WriteString("  dir: " + yamlQuote(c.BackupDir) + "\n")
		b.WriteString("  drill_status_file: " + yamlQuote(strings.TrimRight(c.BackupDir, "/")+"/restore_drill.json") + "\n")
		b.WriteString("  max_age_hours: 48\n")
		b.WriteString("  drill_max_age_days: 30\n")
	}
	return b.String()
}

var mysqlDriverConfig = func() *mysqldriver.Config {
	cfg := mysqldriver.NewConfig()
	cfg.Net = "tcp"
	cfg.Params = map[string]string{"charset": "utf8mb4"}
	cfg.ParseTime = true
	cfg.Loc = time.Local
	cfg.MultiStatements = true
	return cfg
}

func dsnFor(host string, port int, user, pass, dbName string) string {
	cfg := mysqlDriverConfig()
	cfg.User = user
	cfg.Passwd = pass
	cfg.Addr = fmt.Sprintf("%s:%d", host, port)
	cfg.DBName = dbName
	return cfg.FormatDSN()
}

func quoteIdent(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// waitForDatabase blocks until MySQL answers a ping or the deadline expires.
func waitForDatabase(c *initConfig) (*sql.DB, error) {
	raw, err := sql.Open("mysql", dsnFor(c.DBHost, c.DBPort, c.DBUser, c.DBPass, ""))
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(time.Duration(c.DBWaitSeconds) * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err = raw.PingContext(ctx)
		cancel()
		if err == nil {
			return raw, nil
		}
		if time.Now().After(deadline) {
			raw.Close()
			return nil, fmt.Errorf("等待 MySQL 超时：%v", err)
		}
		time.Sleep(2 * time.Second)
	}
}

func ensureDatabase(raw *sql.DB, c *initConfig) error {
	if _, err := raw.Exec("CREATE DATABASE IF NOT EXISTS " + quoteIdent(c.DBName) + " DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"); err != nil {
		return fmt.Errorf("创建/选择数据库失败：%w", err)
	}
	return nil
}

func openGorm(c *initConfig) (*gorm.DB, error) {
	return gorm.Open(mysql.Open(dsnFor(c.DBHost, c.DBPort, c.DBUser, c.DBPass, c.DBName)), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
}

// downloadGeoIP fetches the ip2region v1 database when it is absent. Failures
// are logged as warnings and never block the deployment.
func downloadGeoIP(c *initConfig) {
	if c.GeoDst == "" {
		return
	}
	if _, err := os.Stat(c.GeoDst); err == nil {
		logLine("GeoIP 数据库已存在：" + c.GeoDst)
		return
	}
	if err := os.MkdirAll(c.GeoDir, 0o755); err != nil {
		logErr("⚠️ GeoIP 目录创建失败（不影响启动）：" + err.Error())
		return
	}
	url := strings.TrimSpace(os.Getenv("GEOIP_DB_URL"))
	if url == "" {
		url = "https://raw.githubusercontent.com/lionsoul2014/ip2region/5f9bf8d8d3297bed6c48ad4bd93cf04da660edb6/data/ip2region.db"
	}
	client := &http.Client{
		Timeout: 90 * time.Second,
		Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
		},
	}
	resp, err := client.Get(url)
	if err != nil {
		logErr("⚠️ GeoIP 数据库下载失败（不影响启动）：" + err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		logErr(fmt.Sprintf("⚠️ GeoIP 数据库下载失败（不影响启动）：HTTP %d", resp.StatusCode))
		return
	}
	tmp := c.GeoDst + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		logErr("⚠️ GeoIP 临时文件写入失败（不影响启动）：" + err.Error())
		return
	}
	n, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil || n <= 1000000 {
		_ = os.Remove(tmp)
		logErr("⚠️ GeoIP 数据库下载不完整（不影响启动）")
		return
	}
	_ = os.Chmod(tmp, 0o644)
	if err := os.Rename(tmp, c.GeoDst); err != nil {
		_ = os.Remove(tmp)
		logErr("⚠️ GeoIP 数据库落盘失败（不影响启动）：" + err.Error())
		return
	}
	logLine(fmt.Sprintf("GeoIP 数据库已就绪（ip2region.db，%.1fMB），点击国家/地区统计开箱可用", float64(n)/(1024*1024)))
}

// runMigrations executes the unified migrate binary and streams its output.
func runMigrations(c *initConfig, yamlPath string) error {
	cmd := exec.Command(c.MigrateBin, "-config", yamlPath, "-migrations", c.MigrationsDir, "-all")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动迁移工具失败：%w", err)
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		if line := scanner.Text(); line != "" {
			logLine(line)
		}
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("迁移失败（%v），请查看上方输出", err)
	}
	return nil
}

func isSQLite(db *gorm.DB) bool { return db.Dialector.Name() == "sqlite" }

func insertIgnore(db *gorm.DB, table string, columns []string, values ...interface{}) error {
	placeholders := strings.TrimRight(strings.Repeat("?,", len(columns)), ",")
	verb := "INSERT IGNORE"
	if isSQLite(db) {
		verb = "INSERT OR IGNORE"
	}
	sqlText := fmt.Sprintf("%s INTO `%s` (%s) VALUES (%s)", verb, table, strings.Join(columns, ","), placeholders)
	return db.Exec(sqlText, values...).Error
}

// createAdminAccount creates the operator-supplied administrator (or resets
// its password when reset=true), binds super_admin and joins workspace 1.
func createAdminAccount(db *gorm.DB, c *initConfig) error {
	hash, err := pkg.HashPassword(c.AdminPass)
	if err != nil {
		return fmt.Errorf("生成密码哈希失败：%w", err)
	}
	var existing struct{ ID uint64 }
	found := false
	if err := db.Table("users").Select("id").Where("username = ?", c.AdminUser).Limit(1).Take(&existing).Error; err == nil {
		found = true
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("查询管理员失败：%w", err)
	}
	if found && !c.ResetAdmin {
		logLine(fmt.Sprintf("管理员 %s 已存在，保留现有密码（如需重置请设 RESET_ADMIN_PASSWORD=1）", c.AdminUser))
		return nil
	}
	if found {
		if err := db.Exec("UPDATE users SET password_hash = ?, status = 1 WHERE username = ?", hash, c.AdminUser).Error; err != nil {
			return fmt.Errorf("重置管理员密码失败：%w", err)
		}
		logLine(fmt.Sprintf("已重置管理员 %s 的密码", c.AdminUser))
		return nil
	}
	now := time.Now()
	var adminID int64
	if isSQLite(db) {
		res := db.Exec("INSERT INTO users (username, email, password_hash, display_name, status, created_at, updated_at) VALUES (?,?,?,?,1,?,?)",
			c.AdminUser, c.AdminMail, hash, "系统管理员", now, now)
		if res.Error != nil {
			return fmt.Errorf("创建管理员失败：%w", res.Error)
		}
		_ = db.Raw("SELECT id FROM users WHERE username = ?", c.AdminUser).Scan(&adminID).Error
	} else {
		sqlDB, err := db.DB()
		if err != nil {
			return err
		}
		res, err := sqlDB.Exec("INSERT INTO users (username, email, password_hash, display_name, status, created_at, updated_at) VALUES (?,?,?,?,1,?,?)",
			c.AdminUser, c.AdminMail, hash, "系统管理员", now, now)
		if err != nil {
			return fmt.Errorf("创建管理员失败：%w", err)
		}
		adminID, _ = res.LastInsertId()
	}
	logLine(fmt.Sprintf("已创建管理员 %s（id=%d）", c.AdminUser, adminID))

	var roleID uint64
	if err := db.Table("roles").Select("id").Where("name = ?", "super_admin").Limit(1).Scan(&roleID).Error; err == nil && roleID > 0 {
		if err := insertIgnore(db, "user_roles", []string{"user_id", "role_id"}, adminID, roleID); err != nil {
			logLine("授予角色失败：" + err.Error())
		} else {
			logLine(fmt.Sprintf("已授予 %s 角色 super_admin（role_id=%d）", c.AdminUser, roleID))
		}
	} else {
		logLine("未找到 super_admin 角色，跳过授权（请检查 seed 数据）")
	}
	if err := insertIgnore(db, "workspace_members", []string{"workspace_id", "user_id", "role", "created_at", "updated_at"}, 1, adminID, "owner", now, now); err != nil {
		logLine("加入默认工作区失败：" + err.Error())
	} else {
		logLine(fmt.Sprintf("已将 %s 加入默认工作区（owner）", c.AdminUser))
	}
	return nil
}

func main() {
	c, err := loadInitConfig()
	if err != nil {
		fatal(err.Error())
	}
	if err := c.validateAndFill(); err != nil {
		fatal(err.Error())
	}

	raw, err := waitForDatabase(c)
	if err != nil {
		fatal(err.Error())
	}
	defer raw.Close()
	logLine(fmt.Sprintf("已连接 MySQL %s:%d", c.DBHost, c.DBPort))
	if err := ensureDatabase(raw, c); err != nil {
		fatal(err.Error())
	}
	logLine(fmt.Sprintf("数据库就绪：%s（单库模式：管理表与公共表同库）", c.DBName))

	if err := os.MkdirAll(c.ConfigDir, 0o700); err != nil {
		fatal(fmt.Sprintf("无法创建配置目录 %s：%v", c.ConfigDir, err))
	}
	yamlPath := filepath.Join(c.ConfigDir, "config.yaml")
	if err := os.WriteFile(yamlPath, []byte(buildYAML(c)), 0o644); err != nil {
		fatal(fmt.Sprintf("写入 %s 失败：%v", yamlPath, err))
	}
	_ = os.Chmod(yamlPath, 0o644)
	_ = os.Chmod(c.ConfigDir, 0o755)
	logLine("已生成迁移用 config.yaml（0644，backend 容器 app 用户可读）")

	downloadGeoIP(c)
	if c.SMTPHost == "" || c.SMTPUser == "" || c.SMTPPass == "" {
		logLine("⚠️ 未配置 SMTP：会员「忘记密码」与邮箱验证不可用（批量生成需邮箱已验证）。")
		logLine("   如需启用，请在 .env 填写 SMTP_HOST / SMTP_USER / SMTP_PASSWORD 后重启 init 容器。")
	} else {
		logLine(fmt.Sprintf("📧 SMTP 已配置：%s:%d（发件人 %s）", c.SMTPHost, c.SMTPPort, c.SMTPFrom))
	}

	if err := runMigrations(c, yamlPath); err != nil {
		fatal(err.Error())
	}
	logLine("数据库迁移完成")

	db, err := openGorm(c)
	if err != nil {
		fatal("连接数据库失败：" + err.Error())
	}
	if err := createAdminAccount(db, c); err != nil {
		fatal(err.Error())
	}
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}

	logLine("============================================================")
	logLine(" 初始化完成 —— 可以直接登录使用了")
	logLine(fmt.Sprintf("   管理台地址 : %s/admin/", c.PublicBaseURL))
	logLine(fmt.Sprintf("   登录账号   : %s", c.AdminUser))
	logLine("   登录密码   : （即 .env 中的 ADMIN_PASSWORD）")
	logLine(fmt.Sprintf("   单库模式   : 管理表与公共表同库（%s）", c.DBName))
	logLine("============================================================")
	logLine("提示：登录后请立即在「系统设置」中修改密码；首次登录建议开启两步验证。")
}
