package migration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// write creates a fixture file, creating parent directories as needed.
func write(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func keys(files []File) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Key)
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The real repository layout, as scanned by cmd/migrate: backend/migrations is
// the root and php/ is the namespaced sub-directory.
func realScopes() [][2]string {
	return [][2]string{
		{"backend/migrations", ""},
		{"backend/migrations/php", "php/"},
	}
}

var realBase = []string{
	"schema.sql",
	"add_missing_columns.sql",
	"add_password_hash.sql",
	"add_domains.sql",
	"add_webhooks.sql",
	"add_totp.sql",
	"optimize_domain_indexes.sql",
	"public_schema.sql",
}

// A brand-new file with no declared position must still be discovered, applied
// last, and flagged — that is the whole point of dropping the hard-coded list.
func TestDiscoverPicksUpUnknownFile(t *testing.T) {
	root := t.TempDir()
	write(t, root, "backend/migrations/schema.sql", "CREATE TABLE t (id INT);")
	write(t, root, "backend/migrations/public_schema.sql", "CREATE TABLE w (id INT);")
	write(t, root, "backend/migrations/php/add_members.sql", "-- migrate: after public_schema.sql\nCREATE TABLE m (id INT);")
	write(t, root, "backend/migrations/brand_new.sql", "ALTER TABLE t ADD COLUMN x INT;")

	files, err := Discover(root, realScopes(), []string{"schema.sql", "public_schema.sql"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	got := keys(files)
	want := []string{"schema.sql", "public_schema.sql", "php/add_members.sql", "brand_new.sql"}
	if !equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if !files[3].Unclassified {
		t.Fatalf("new file should be flagged unclassified: %+v", files[3])
	}
	if files[2].Target != TargetPublic {
		t.Fatalf("php/ scope must target the public db, got %q", files[2].Target)
	}
}

// The `-- migrate: after <version>` directive inserts a file right after its
// anchor, which is how the bundled set declares its order.
func TestOverrideDirectiveInsertsAfterAnchor(t *testing.T) {
	root := t.TempDir()
	write(t, root, "backend/migrations/schema.sql", "SELECT 1;")
	write(t, root, "backend/migrations/add_missing_columns.sql", "SELECT 1;")
	write(t, root, "backend/migrations/extra.sql", "-- migrate: after add_missing_columns.sql\nSELECT 1;")

	files, err := Discover(root, [][2]string{{"backend/migrations", ""}}, []string{"schema.sql", "add_missing_columns.sql"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	got := keys(files)
	want := []string{"schema.sql", "add_missing_columns.sql", "extra.sql"}
	if !equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

// An "after" anchor that does not exist is a hard error: silently dropping the
// migration would reproduce the very bug this registry removes.
func TestOverrideWithUnknownAnchorFails(t *testing.T) {
	root := t.TempDir()
	write(t, root, "backend/migrations/schema.sql", "SELECT 1;")
	write(t, root, "backend/migrations/extra.sql", "-- migrate: after nope.sql\nSELECT 1;")

	if _, err := Discover(root, [][2]string{{"backend/migrations", ""}}, []string{"schema.sql"}, nil); err == nil {
		t.Fatal("expected error for unknown anchor, got nil")
	}
}

// Namespaced scopes must not collide with bare backend file names.
func TestKeyNamespacingAvoidsCollision(t *testing.T) {
	root := t.TempDir()
	write(t, root, "backend/migrations/add_members.sql", "SELECT 1;")
	write(t, root, "backend/migrations/php/add_members.sql", "SELECT 1;")

	files, err := Discover(root, realScopes(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	got := keys(files)
	want := []string{"add_members.sql", "php/add_members.sql"}
	if !equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

// The single-stack cleanup removed the last PHP migration script: discovery
// must ignore stray .php files instead of trying to run them through a PHP
// interpreter that no longer exists.
func TestDiscoveryIgnoresPHPFiles(t *testing.T) {
	root := t.TempDir()
	write(t, root, "backend/migrations/php/a.sql", "SELECT 1;")
	write(t, root, "backend/migrations/php/b.php", "<?php\n/**\n * -- migrate: after php/a.sql\n */\n")

	files, err := Discover(root, realScopes(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := keys(files); !equal(got, []string{"php/a.sql"}) {
		t.Fatalf("order = %v, want [php/a.sql]", got)
	}
}

// The real repository layout must always discover every bundled migration; this
// is the regression guard against a new file being silently ignored.
func TestRealRepoDiscoversEverything(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	files, err := Discover(root, realScopes(), realBase, nil)
	if err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{}
	for _, f := range files {
		seen[f.Key] = true
	}
	for _, want := range []string{
		"schema.sql", "public_schema.sql",
		"php/scope_url_hash.sql", "php/add_webhook_queue.sql",
		"php/add_violation_reviews.sql", "php/add_members.sql",
		"php/legacy_schema.sql", "php/migrate_wjoy_log.sql",
		"add_violation_report_fields.sql",
		"add_v133_sms_registration.sql", "add_v134_sms_hardening.sql",
		"add_v138_notification_channels.sql",
		"add_v139_utm_attribution.sql",
		"add_v140_link_tags.sql",
		"add_v141_special_redirects.sql",
	} {
		if !seen[want] {
			t.Errorf("migration %s was not discovered (got %v)", want, keys(files))
		}
	}
	if len(files) < 14 {
		t.Errorf("expected at least 14 migrations, got %d: %v", len(files), keys(files))
	}
	// scope_url_hash must come after public_schema (it rewrites wjoy_log rows).
	idx := map[string]int{}
	for i, f := range files {
		idx[f.Key] = i
	}
	if idx["php/scope_url_hash.sql"] < idx["public_schema.sql"] {
		t.Errorf("php/scope_url_hash.sql must be applied after public_schema.sql")
	}
}

// The real apply order is a hard contract, not an implementation detail: each of
// these relations was a real bug found by running the tool against MySQL.
func TestRealRepoApplyOrderContract(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	files, err := Discover(root, realScopes(), realBase, nil)
	if err != nil {
		t.Fatal(err)
	}

	pos := map[string]int{}
	for i, f := range files {
		pos[f.Key] = i
	}

	// Each pair is "must be applied before".
	before := [][2]string{
		// add_missing_columns supplies the member_id column the other backfills
		// anchor on and the schema.sql baseline does not guarantee on old DBs.
		{"add_missing_columns.sql", "add_domains.sql"},
		// public_schema.sql creates wjoy_log, which everything PHP-side touches.
		{"public_schema.sql", "php/legacy_schema.sql"},
		// legacy_schema.sql backfills wjoy_log.url_hash, which scope_url_hash
		// then rewrites; without it the rewrite fails on an unknown column.
		{"php/legacy_schema.sql", "php/scope_url_hash.sql"},
		// migrate_wjoy_log copies legacy rows into short_urls; scope_url_hash
		// must run after so those copied rows also get scoped hashes.
		{"php/migrate_wjoy_log.sql", "php/scope_url_hash.sql"},
		// F3: add_p1_p2/add_p2 ALTER domains/webhooks/short_urls, so they must
		// run after the base files that CREATE those tables (add_domains.sql,
		// add_webhooks.sql). Before the fix they hung off drop_stats_hourly.sql
		// and ran before add_webhooks.sql, silently skipping secret_rotated_at.
		{"add_webhooks.sql", "add_p1_p2_enhancements.sql"},
		{"add_webhooks.sql", "add_p2_enhancements.sql"},
		// F1/F3 repair migrations must run after add_p2_enhancements.sql so they
		// cover both fresh installs (column already added) and existing installs
		// (where add_p2 was recorded as applied before the table existed).
		{"add_p2_enhancements.sql", "fix_webhook_secret_column.sql"},
		{"add_p2_enhancements.sql", "add_guest_claim_token.sql"},
		// report intake fields ALTER violation_reviews (created by the php base).
		{"php/add_violation_reviews.sql", "add_violation_report_fields.sql"},
		// link scheduling / visit caps ALTER short_urls, created by the base.
		{"add_missing_columns.sql", "add_link_limits.sql"},
		// member 2FA / sessions ALTER members, created by the PHP base migration.
		{"php/add_members.sql", "php/add_member_security.sql"},
		// P2-2: report feedback columns ALTER violation_reviews and query ticket,
		// so they must land after the report intake fields exist.
		{"add_violation_report_fields.sql", "add_violation_feedback.sql"},
		// site/SEO default rows depend on system_configs (schema.sql) and the ops catalog.
		{"add_ops_config_catalog.sql", "add_site_seo_config.sql"},
		// mail catalog rows extend the same config catalog.
		{"add_site_seo_config.sql", "add_smtp_config.sql"},
		// admin 2FA policy row + durable email outbox follow the mail catalog.
		{"add_smtp_config.sql", "add_admin_require_2fa.sql"},
		{"add_admin_require_2fa.sql", "add_email_outbox.sql"},
		// link health columns extend short_urls after the outbox table.
		{"add_email_outbox.sql", "add_link_health.sql"},
		// v1.32 Bio 2.0 / leads need bio_pages, created by v1.21 — anchoring the
		// v1.32 file on the unrelated v1.31 marketing migration put it *before*
		// v1.21 in the resolved order (v1.31 hangs off add_site_seo_config) and
		// fresh installs failed with "Table 'bio_pages' doesn't exist".
		{"add_v121_enterprise_growth.sql", "add_v132_bio_collab.sql"},
		// v1.33 SMS registration extends members (created by the php base) and
		// seeds system_configs after v1.32 so upgrades and fresh installs agree.
		{"add_v132_bio_collab.sql", "add_v133_sms_registration.sql"},
		// v1.34 SMS hardening builds on the members.phone column and the sms.*
		// config rows seeded by v1.33; it must never run before them.
		{"add_v133_sms_registration.sql", "add_v134_sms_hardening.sql"},
		// v1.38 notification channels only depend on the v1.34 hardening chain.
		{"add_v134_sms_hardening.sql", "add_v138_notification_channels.sql"},
		// v1.39 UTM click snapshots extend click_logs (created by the base schema).
		{"add_v138_notification_channels.sql", "add_v139_utm_attribution.sql"},
		// v1.40 link multi-tags create the new tags/short_url_tags tables after v1.39.
		{"add_v139_utm_attribution.sql", "add_v140_link_tags.sql"},
		// v1.41 special redirects extend the domains table after v1.40.
		{"add_v140_link_tags.sql", "add_v141_special_redirects.sql"},
	}
	for _, pair := range before {
		a, okA := pos[pair[0]]
		b, okB := pos[pair[1]]
		if !okA || !okB {
			t.Errorf("missing migration in contract: %s -> %s", pair[0], pair[1])
			continue
		}
		if a >= b {
			t.Errorf("%s (index %d) must come before %s (index %d)", pair[0], a, pair[1], b)
		}
	}

	// Unclassified files are applied last, which is only acceptable for a file
	// whose position has not been declared yet. The bundled set must be clean.
	for _, f := range files {
		if f.Unclassified {
			t.Errorf("%s is unclassified; declare its position with '-- migrate: after <version>'", f.Key)
		}
	}
}

// TestEveryMigrationDeclaresItsPosition is the regression guard for the bug this
// contract exists to prevent, caught a second time: a new migration was added
// without a `-- migrate: after` directive and CI stayed green, because
// TestRealRepoApplyOrderContract only asserts a handful of hard-coded pairs and
// an unclassified file is quietly appended last.
//
// Every bundled migration must therefore either be listed in realBase or carry
// an explicit directive. Adding a file without one now fails CI instead of
// relying on a reviewer remembering.
func TestEveryMigrationDeclaresItsPosition(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	files, err := Discover(root, realScopes(), realBase, nil)
	if err != nil {
		t.Fatal(err)
	}

	declared := map[string]bool{}
	for _, k := range realBase {
		declared[k] = true
	}

	for _, f := range files {
		if f.Override != "" {
			continue
		}
		if declared[f.Key] {
			continue
		}
		// php/ files are ordered by the base+append contract checked above; the
		// rule below applies to the backend/migrations directory, which is where
		// hand-added forward DDL lands.
		if f.Scope != "backend/migrations" {
			continue
		}
		t.Errorf("%s has no declared apply position: add '-- migrate: after <version>' "+
			"as its first line, or add it to realBase in this test", f.Key)
	}
}

// v1.34: the SMS hardening migration must be anchored after v1.33, idempotent,
// and must stop recommending the old plain-HTTP IP fallback. This guard reads
// the SQL source directly because the migration is only executed against
// MySQL/MariaDB in deployments, not in unit tests.
func TestV134SMSHardeningMigration(t *testing.T) {
	body := readRepoFile(t, "backend", "migrations", "add_v134_sms_hardening.sql")
	if !strings.HasPrefix(body, "-- migrate: after add_v133_sms_registration.sql") {
		t.Fatalf("add_v134_sms_hardening.sql must declare '-- migrate: after add_v133_sms_registration.sql' on its first line")
	}
	for _, want := range []string{
		// Unique non-empty phone via a STORED generated column + unique index
		// (works on MySQL 8 and MariaDB; NULL values do not collide).
		"phone_unique",
		"GENERATED ALWAYS AS (NULLIF(phone, '''')) STORED",
		"uniq_members_phone_unique",
		// Every DDL step must be guarded so re-running the migration is safe.
		"information_schema.COLUMNS",
		"information_schema.STATISTICS",
		"SELECT 1",
		// Site-wide daily budget row.
		"INSERT IGNORE INTO `system_configs`",
		"'sms.global_daily_limit'",
		"'500'",
		// api_url description now documents HTTPS-only (loopback test exception).
		"UPDATE `system_configs`",
		"WHERE `config_key` = 'sms.api_url'",
		"必须使用 HTTPS",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("add_v134_sms_hardening.sql must contain %q", want)
		}
	}
	for _, banned := range []string{"120.26.69.132", "http://"} {
		if strings.Contains(body, banned) {
			t.Errorf("add_v134_sms_hardening.sql must not keep the HTTP fallback %q", banned)
		}
	}
}

// v1.38: notification channels are stored encrypted and the migration must be
// anchored after the v1.34 chain, idempotent, and free of plaintext credential
// columns.
func TestV138NotificationChannelsMigration(t *testing.T) {
	body := readRepoFile(t, "backend", "migrations", "add_v138_notification_channels.sql")
	if !strings.HasPrefix(body, "-- migrate: after add_v134_sms_hardening.sql") {
		t.Fatalf("add_v138_notification_channels.sql must declare '-- migrate: after add_v134_sms_hardening.sql' on its first line")
	}
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS `notification_channels`",
		"`name` varchar(64) NOT NULL",
		"`type` varchar(32) NOT NULL",
		"`enabled` tinyint(1) NOT NULL DEFAULT 1",
		"`config_enc` text NOT NULL",
		"KEY `idx_notification_channels_type` (`type`)",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("add_v138_notification_channels.sql must contain %q", want)
		}
	}
	// Secrets must only ever be persisted inside config_enc, never as dedicated
	// plaintext columns.
	for _, banned := range []string{"webhook_url", "bot_token", "app_token", "`config` text", "`config` json"} {
		if strings.Contains(strings.ToLower(body), strings.ToLower(banned)) {
			t.Errorf("add_v138_notification_channels.sql must not define plaintext credential column %q", banned)
		}
	}
}

// v1.39: UTM attribution snapshots add five nullable/default-empty columns to
// click_logs (which is RANGE-partitioned) and must be idempotent; historical
// rows must not be backfilled from the current target URL.
func TestV139UTMAttributionMigration(t *testing.T) {
	body := readRepoFile(t, "backend", "migrations", "add_v139_utm_attribution.sql")
	if !strings.HasPrefix(body, "-- migrate: after add_v138_notification_channels.sql") {
		t.Fatalf("add_v139_utm_attribution.sql must declare '-- migrate: after add_v138_notification_channels.sql' on its first line")
	}
	for _, col := range []string{"utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content"} {
		if !strings.Contains(body, "COLUMN_NAME = '"+col+"'") {
			t.Errorf("migration must guard existence of click_logs.%s", col)
		}
		if !strings.Contains(body, "ADD COLUMN "+col+" VARCHAR(128) NOT NULL DEFAULT ''''") {
			t.Errorf("migration must add click_logs.%s as VARCHAR(128) NOT NULL DEFAULT ''", col)
		}
	}
	if !strings.Contains(body, "information_schema.COLUMNS") {
		t.Error("migration must be idempotent (information_schema.COLUMNS guard)")
	}
	// No UPDATE/backfill statements: old clicks stay untagged rather than being
	// rewritten to the link's current UTM parameters.
	for _, banned := range []string{"UPDATE click_logs", "UPDATE `click_logs`", "short_urls SET utm"} {
		if strings.Contains(strings.ToUpper(body), strings.ToUpper(banned)) {
			t.Errorf("migration must not backfill historical clicks (%q)", banned)
		}
	}
}

// v1.40: link multi-tags introduce a workspace-scoped tags table and a
// short_url_tags join table. Both must be idempotent, short_urls (partitioned)
// must not be altered, and no foreign keys may block partition maintenance.
func TestV140LinkTagsMigration(t *testing.T) {
	body := readRepoFile(t, "backend", "migrations", "add_v140_link_tags.sql")
	if !strings.HasPrefix(body, "-- migrate: after add_v139_utm_attribution.sql") {
		t.Fatalf("add_v140_link_tags.sql must declare '-- migrate: after add_v139_utm_attribution.sql' on its first line")
	}
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS `tags`",
		"`workspace_id` bigint unsigned NOT NULL DEFAULT 1",
		"`name` varchar(32) NOT NULL",
		"`color` varchar(16) NOT NULL DEFAULT ''",
		"UNIQUE KEY `uk_tags_workspace_name` (`workspace_id`, `name`)",
		"CREATE TABLE IF NOT EXISTS `short_url_tags`",
		"`short_url_id` bigint unsigned NOT NULL",
		"`tag_id` bigint unsigned NOT NULL",
		"PRIMARY KEY (`short_url_id`, `tag_id`)",
		"KEY `idx_short_url_tags_tag` (`tag_id`)",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("add_v140_link_tags.sql must contain %q", want)
		}
	}
	if strings.Contains(strings.ToLower(body), "alter table short_urls") {
		t.Error("v1.40 must not alter the partitioned short_urls table")
	}
	if strings.Contains(strings.ToLower(body), "foreign key") {
		t.Error("v1.40 join table must not use foreign keys (short_urls is partitioned)")
	}
}

// v1.41: special redirects add three optional fallback columns to domains. The
// migration must be idempotent and must not touch short links or other tables.
func TestV141SpecialRedirectsMigration(t *testing.T) {
	body := readRepoFile(t, "backend", "migrations", "add_v141_special_redirects.sql")
	if !strings.HasPrefix(body, "-- migrate: after add_v140_link_tags.sql") {
		t.Fatalf("add_v141_special_redirects.sql must declare '-- migrate: after add_v140_link_tags.sql' on its first line")
	}
	for _, col := range []string{"fallback_invalid_url", "fallback_expired_url", "fallback_exhausted_url"} {
		if !strings.Contains(body, "COLUMN_NAME = '"+col+"'") {
			t.Errorf("migration must guard existence of domains.%s", col)
		}
		if !strings.Contains(body, "ADD COLUMN "+col+" VARCHAR(2048) NOT NULL DEFAULT ''''") {
			t.Errorf("migration must add domains.%s as VARCHAR(2048) NOT NULL DEFAULT ''", col)
		}
	}
	if !strings.Contains(body, "information_schema.COLUMNS") {
		t.Error("migration must be idempotent (information_schema.COLUMNS guard)")
	}
	for _, banned := range []string{"UPDATE domains", "UPDATE `domains`", "ALTER TABLE short_urls"} {
		if strings.Contains(strings.ToUpper(body), strings.ToUpper(banned)) {
			t.Errorf("migration must not modify existing rows or short_urls (%q)", banned)
		}
	}
}

// Every bundled migration must be reachable from the version key an older tool
// would have recorded, otherwise an upgrade would re-run an already-applied
// rewrite (or report a false pending entry for it).
func TestLegacyKeysCoverHistoricalNames(t *testing.T) {
	cases := map[string]string{
		"040_scope_url_hash.sql":      "php/scope_url_hash.sql",
		"140_migrate_wjoy_log.sql":    "php/migrate_wjoy_log.sql",
		"070_add_domains.sql":         "add_domains.sql",
		"100_add_missing_columns.sql": "add_missing_columns.sql",
		"php/legacy_schema.php":       "php/legacy_schema.sql",
		"legacy_schema.php":           "php/legacy_schema.sql",
	}
	for legacy, current := range cases {
		found := false
		for _, a := range LegacyKeys(current) {
			if a == legacy {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("LegacyKeys(%q) does not cover the historical name %q", current, legacy)
		}
	}
	if got := LegacyKeys("php/add_members.sql"); len(got) == 0 {
		t.Error("LegacyKeys must not be empty")
	}
}

// TestWebhookTableDDLIncludesRotatedAt guards F3 at the schema-source level:
// a fresh database creates webhooks from add_webhooks.sql, so the table DDL
// itself must contain secret_rotated_at even if an earlier migration skipped
// its ALTER. The repair migration must also exist to upgrade older databases.
func TestWebhookTableDDLIncludesRotatedAt(t *testing.T) {
	ddl := readRepoFile(t, "backend", "migrations", "add_webhooks.sql")
	if !strings.Contains(ddl, "secret_rotated_at") {
		t.Fatal("add_webhooks.sql must create webhooks.secret_rotated_at for fresh installs")
	}
	repair := readRepoFile(t, "backend", "migrations", "fix_webhook_secret_column.sql")
	if !strings.Contains(repair, "secret_rotated_at") || !strings.Contains(repair, "ALTER TABLE webhooks ADD COLUMN secret_rotated_at") {
		t.Fatal("fix_webhook_secret_column.sql must idempotently add webhooks.secret_rotated_at")
	}
	claim := readRepoFile(t, "backend", "migrations", "add_guest_claim_token.sql")
	if !strings.Contains(claim, "claim_token_hash") || !strings.Contains(claim, "ALTER TABLE short_urls ADD COLUMN claim_token_hash") {
		t.Fatal("add_guest_claim_token.sql must add short_urls.claim_token_hash")
	}
	security := readRepoFile(t, "backend", "migrations", "php", "add_member_security.sql")
	for _, want := range []string{"totp_secret", "totp_enabled", "totp_recovery_codes", "totp_enabled_at", "CREATE TABLE IF NOT EXISTS `member_sessions`", "session_id"} {
		if !strings.Contains(security, want) {
			t.Fatalf("add_member_security.sql must contain %q", want)
		}
	}
}

// P2-2: the reporter-facing feedback columns must exist as an idempotent
// migration, and the fresh-install schema (install.sql + the public bootstrap)
// must carry them too — otherwise a fresh database silently lacks the columns
// the admin feedback endpoint writes and every feedback save fails at runtime.
func TestViolationFeedbackSchemaIsComplete(t *testing.T) {
	feedback := readRepoFile(t, "backend", "migrations", "add_violation_feedback.sql")
	for _, want := range []string{
		"ticket", "feedback_result", "feedback_note", "feedback_at",
		"notify_status", "notify_at", "notify_error", "uniq_ticket",
	} {
		if !strings.Contains(feedback, want) {
			t.Fatalf("add_violation_feedback.sql must contain %q", want)
		}
	}
	if !strings.Contains(feedback, "information_schema.COLUMNS") {
		t.Fatal("add_violation_feedback.sql must be idempotent (guard every column with information_schema)")
	}
	for _, path := range [][]string{
		{"install.sql"},
		{"deploy", "scripts", "init_public_db.sql"},
	} {
		body := readRepoFile(t, append([]string{}, path...)...)
		for _, want := range []string{"ticket", "feedback_result", "feedback_note", "notify_status", "uniq_ticket"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s must create violation_reviews.%s for fresh installs", filepath.Join(path...), want)
			}
		}
	}
}
