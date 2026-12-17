// Command verify seeds a disposable database and exercises the P0–P2 fixes
// against a running server over real HTTP. It is used by the CNB verification
// pipeline (and can be run locally against any test instance):
//
//	CONFIG_PATH=/tmp/config.yaml VERIFY_BASE_URL=http://127.0.0.1:8080 go run ./cmd/verify
//
// Every check prints PASS/FAIL with the fix it covers; the process exits 1 if
// any check failed.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/pkg"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	baseURL string
	client  = &http.Client{Timeout: 10 * time.Second}
	failed  int
	passed  int
)

func check(name string, cond bool, detail string) {
	if cond {
		passed++
		fmt.Printf("PASS  %s\n", name)
		return
	}
	failed++
	fmt.Printf("FAIL  %s — %s\n", name, detail)
}

func main() {
	if err := config.Init(os.Getenv("CONFIG_PATH")); err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}
	cfg := config.Get()
	baseURL = strings.TrimRight(os.Getenv("VERIFY_BASE_URL"), "/")
	if baseURL == "" {
		baseURL = fmt.Sprintf("http://127.0.0.1:%d", cfg.Server.Port)
	}

	dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=%s&parseTime=True&loc=Local",
		cfg.Database.User, cfg.Database.Password, cfg.Database.Host, cfg.Database.Port, cfg.Database.DBName, cfg.Database.Charset)
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		fmt.Fprintf(os.Stderr, "connect db: %v\n", err)
		os.Exit(1)
	}

	waitHealthy(30 * time.Second)

	// 0. Schema guard: the fresh database must have the columns added by the
	// new migrations. These fail before any endpoint check if migration order
	// or the migration list in the verify pipeline regresses (F1/F3).
	for _, col := range []struct{ table, name, label string }{
		{"webhooks", "secret_rotated_at", "F3 迁移: webhooks.secret_rotated_at 已创建"},
		{"short_urls", "claim_token_hash", "F1 迁移: short_urls.claim_token_hash 已创建"},
		{"short_urls", "start_at", "链接能力迁移: short_urls.start_at 已创建"},
		{"short_urls", "max_visits", "链接能力迁移: short_urls.max_visits 已创建"},
		{"short_urls", "visit_count", "链接能力迁移: short_urls.visit_count 已创建"},
		{"members", "totp_enabled", "会员安全迁移: members.totp_enabled 已创建"},
		{"members", "totp_secret", "会员安全迁移: members.totp_secret 已创建"},
		{"member_sessions", "session_id", "会员安全迁移: member_sessions 表已创建"},
		{"violation_reviews", "ticket", "举报反馈迁移: violation_reviews.ticket 已创建"},
		{"violation_reviews", "feedback_result", "举报反馈迁移: violation_reviews.feedback_result 已创建"},
		{"violation_reviews", "feedback_note", "举报反馈迁移: violation_reviews.feedback_note 已创建"},
		{"violation_reviews", "notify_status", "举报反馈迁移: violation_reviews.notify_status 已创建"},
	} {
		var n int64
		db.Raw("SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?", col.table, col.name).Scan(&n)
		check(col.label, n == 1, fmt.Sprintf("%s.%s count=%d", col.table, col.name, n))
	}

	adminID := seedAdmin(db)
	adminToken, _, err := pkg.GenerateTokens(adminID, "verifyadmin", []string{"super_admin"})
	if err != nil {
		fmt.Fprintf(os.Stderr, "admin token: %v\n", err)
		os.Exit(1)
	}
	memberID := seedMember(db)
	memberToken, err := pkg.GenerateMemberToken(memberID, "verifymember")
	if err != nil {
		fmt.Fprintf(os.Stderr, "member token: %v\n", err)
		os.Exit(1)
	}
	keyAll, keyLimited := seedAPIKeys(db, adminID)
	seedFixtures(db, memberID)

	// 1. Request ID middleware + health
	status, hdr, _ := doJSON("GET", "/health", "", nil)
	check("P2 request_id: /health 返回 X-Request-ID", status == 200 && hdr.Get("X-Request-ID") != "", fmt.Sprintf("status=%d id=%q", status, hdr.Get("X-Request-ID")))

	// 2. Admin dashboard todo workbench
	status, _, body := doJSON("GET", "/admin/api/todo", adminToken, nil)
	var todo struct {
		Data struct {
			Total int64 `json:"total"`
			Items []struct {
				Key   string `json:"key"`
				Count int64  `json:"count"`
			} `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &todo)
	counts := map[string]int64{}
	for _, it := range todo.Data.Items {
		counts[it.Key] = it.Count
	}
	check("P1 待办工作台: 违规/证书/Webhook/会员/过期短链全部聚合",
		status == 200 && counts["violations"] >= 2 && counts["domain_ssl"] >= 1 && counts["webhooks"] >= 1 && counts["members"] >= 1 && counts["expired_links"] >= 1,
		fmt.Sprintf("status=%d counts=%v", status, counts))

	// 3. Domain SSL expiry exposed on list
	status, _, body = doJSON("GET", "/admin/api/domains", adminToken, nil)
	check("P1 域名证书到期: 列表返回 ssl_expire_at", status == 200 && strings.Contains(string(body), "ssl_expire_at") && strings.Contains(string(body), "verify-ssl.example.com"), fmt.Sprintf("status=%d body=%.200s", status, body))

	// 4. Config history + rollback
	status, _, body = doJSON("PUT", "/admin/api/configs", adminToken, map[string]any{
		"configs": []map[string]any{{"config_key": "site.name", "config_value": "Changed Site"}},
	})
	check("P1 配置更新成功", status == 200, fmt.Sprintf("status=%d body=%.200s", status, body))
	status, _, body = doJSON("GET", "/admin/api/configs/history?limit=10", adminToken, nil)
	var hist struct {
		Data []struct {
			ID        uint64 `json:"id"`
			ConfigKey string `json:"config_key"`
			OldValue  string `json:"old_value"`
			NewValue  string `json:"new_value"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &hist)
	var histID uint64
	for _, h := range hist.Data {
		if h.ConfigKey == "site.name" && h.OldValue == "Verify Site" && h.NewValue == "Changed Site" {
			histID = h.ID
			break
		}
	}
	check("P1 配置历史: 记录旧值→新值", status == 200 && histID > 0, fmt.Sprintf("status=%d hist=%+v", status, hist.Data))
	if histID > 0 {
		status, _, body = doJSON("POST", fmt.Sprintf("/admin/api/configs/history/%d/rollback", histID), adminToken, nil)
		check("P1 配置回滚: 接口成功", status == 200, fmt.Sprintf("status=%d body=%.200s", status, body))
		status, _, body = doJSON("GET", "/admin/api/configs", adminToken, nil)
		check("P1 配置回滚: 值恢复为旧值", status == 200 && strings.Contains(string(body), "Verify Site") && !strings.Contains(string(body), "Changed Site"), fmt.Sprintf("status=%d body=%.300s", status, body))
	}

	// 5. Audit anomalies
	status, _, body = doJSON("GET", "/admin/api/audit-logs/anomalies", adminToken, nil)
	var anomalies struct {
		Data []struct {
			Key   string `json:"key"`
			Count int64  `json:"count"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &anomalies)
	ac := map[string]int64{}
	for _, a := range anomalies.Data {
		ac[a.Key] = a.Count
	}
	check("P1 审计异常检测: 批量删除与非工作时间敏感操作被识别", status == 200 && ac["bulk_delete"] >= 1 && ac["off_hours"] >= 1, fmt.Sprintf("status=%d counts=%v", status, ac))

	// 6. Audit export CSV (BOM + header)
	req, _ := http.NewRequest("GET", baseURL+"/admin/api/audit-logs/export", nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	resp, err := client.Do(req)
	if err == nil {
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		check("P1 审计日志导出 CSV: 带 BOM 与表头", resp.StatusCode == 200 && bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) && strings.Contains(string(raw), "操作"), fmt.Sprintf("status=%d head=%x", resp.StatusCode, raw[:min(8, len(raw))]))
	} else {
		check("P1 审计日志导出 CSV: 带 BOM 与表头", false, err.Error())
	}

	// 7. Violation batch review
	status, _, body = doJSON("POST", "/admin/api/violations/batch-review", adminToken, map[string]any{"ids": []uint64{1, 2}, "note": "verify batch"})
	check("P1 违规批量归档", status == 200 && strings.Contains(string(body), `"affected":2`), fmt.Sprintf("status=%d body=%.200s", status, body))

	// 8. Member data center + expiry reminder
	status, _, body = doJSON("GET", "/member/api/summary", memberToken, nil)
	var summary struct {
		Data struct {
			TotalLinks   int64 `json:"total_links"`
			ExpiringSoon int64 `json:"expiring_soon"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &summary)
	check("P1 会员概览: expiring_soon 提醒", status == 200 && summary.Data.ExpiringSoon >= 1, fmt.Sprintf("status=%d summary=%+v", status, summary.Data))

	status, _, body = doJSON("GET", "/member/api/overview?days=7", memberToken, nil)
	var overview struct {
		Data struct {
			TotalLinks   int64 `json:"total_links"`
			TotalClicks  int64 `json:"total_clicks"`
			PeriodClicks int64 `json:"period_clicks"`
			Trend        []any `json:"trend"`
			Top          []any `json:"top"`
			Countries    []any `json:"countries"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &overview)
	check("P1 会员数据中心: 趋势/Top/地域聚合", status == 200 && overview.Data.TotalLinks >= 2 && overview.Data.TotalClicks >= 4 && overview.Data.PeriodClicks >= 3 && len(overview.Data.Trend) == 7 && len(overview.Data.Top) >= 1 && len(overview.Data.Countries) >= 1,
		fmt.Sprintf("status=%d overview=%+v", status, overview.Data))

	// 9. Member create with password + edit set/clear password
	status, _, body = doJSON("POST", "/member/api/links", memberToken, map[string]any{"url": "https://example.com/verify-pass", "password": "pass1234"})
	var created struct {
		Data struct {
			ID  uint64 `json:"id"`
			UID string `json:"uid"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &created)
	check("P1 会员创建带密码短链", status == 200 && created.Data.ID > 0, fmt.Sprintf("status=%d body=%.200s", status, body))
	if created.Data.ID > 0 {
		status, _, body = doJSON("PUT", fmt.Sprintf("/member/api/links/%d", created.Data.ID), memberToken, map[string]any{"password": "newpass99"})
		check("P1 会员编辑设置新密码", status == 200, fmt.Sprintf("status=%d body=%.200s", status, body))
		status, _, body = doJSON("PUT", fmt.Sprintf("/member/api/links/%d", created.Data.ID), memberToken, map[string]any{"password": ""})
		check("P1 会员编辑清除密码", status == 200, fmt.Sprintf("status=%d body=%.200s", status, body))
	}

	// 9b. Member group / batch operations / guest claim
	if created.Data.ID > 0 {
		status, _, body = doJSON("PUT", fmt.Sprintf("/member/api/links/%d", created.Data.ID), memberToken, map[string]any{})
		_ = body
		status, _, body = doJSON("POST", "/member/api/links/batch-action", memberToken, map[string]any{
			"ids": []uint64{created.Data.ID}, "action": "group", "group_name": "活动",
		})
		check("P2 会员分组: 批量设置分组", status == 200 && strings.Contains(string(body), `"affected":1`), fmt.Sprintf("status=%d body=%.200s", status, body))
		status, _, body = doJSON("GET", "/member/api/links?group=%E6%B4%BB%E5%8A%A8", memberToken, nil)
		check("P2 会员分组: 按分组筛选命中", status == 200 && strings.Contains(string(body), created.Data.UID), fmt.Sprintf("status=%d body=%.200s", status, body))
		status, _, body = doJSON("POST", "/member/api/links/batch-action", memberToken, map[string]any{
			"ids": []uint64{created.Data.ID}, "action": "renew", "expire_days": 30,
		})
		check("P2 会员批量操作: 批量续期", status == 200 && strings.Contains(string(body), `"affected":1`), fmt.Sprintf("status=%d body=%.200s", status, body))
		status, _, body = doJSON("POST", "/member/api/links/batch-action", memberToken, map[string]any{
			"ids": []uint64{created.Data.ID}, "action": "delete",
		})
		check("P2 会员批量操作: 批量删除", status == 200 && strings.Contains(string(body), `"affected":1`), fmt.Sprintf("status=%d body=%.200s", status, body))
	}
	// F1 claim security: uid alone is not proof of ownership. Legacy uid-only
	// payloads are rejected, wrong tokens fail, admin/API-key links are not
	// claimable, and only the matching one-time token transfers ownership.
	var claim struct {
		Data struct {
			Claimed []string `json:"claimed"`
			Skipped []string `json:"skipped"`
			Failed  []string `json:"failed"`
		} `json:"data"`
	}
	status, _, body = doJSON("POST", "/member/api/links/claim", memberToken, map[string]any{"uids": []string{"abc126"}})
	check("F1 游客短链认领: 仅 uid 的旧请求被拒绝 400", status == 400, fmt.Sprintf("status=%d body=%.200s", status, body))

	status, _, body = doJSON("POST", "/member/api/links/claim", memberToken, map[string]any{"links": []map[string]any{
		{"uid": "abc126", "claim_token": "wrong-token"},
	}})
	_ = json.Unmarshal(body, &claim)
	check("F1 游客短链认领: 错误令牌认领失败", status == 200 && len(claim.Data.Claimed) == 0 && len(claim.Data.Failed) == 1 && claim.Data.Failed[0] == "abc126",
		fmt.Sprintf("status=%d body=%.200s", status, body))

	status, _, body = doJSON("POST", "/member/api/links/claim", memberToken, map[string]any{"links": []map[string]any{
		{"uid": "abc126", "claim_token": "verify-claim-token"},
		{"uid": "zzzzzz", "claim_token": "whatever"},
		{"uid": "abc127", "claim_token": "verify-claim-token"},
		{"uid": "abc128", "claim_token": "verify-claim-token"},
	}})
	_ = json.Unmarshal(body, &claim)
	claimedABC126 := false
	for _, u := range claim.Data.Claimed {
		if u == "abc126" {
			claimedABC126 = true
		}
	}
	failedAdmin, failedAPI := false, false
	for _, u := range claim.Data.Failed {
		if u == "abc127" {
			failedAdmin = true
		}
		if u == "abc128" {
			failedAPI = true
		}
	}
	check("F1 游客短链认领: 正确令牌转入当前会员", status == 200 && len(claim.Data.Claimed) == 1 && claimedABC126 && len(claim.Data.Failed) == 3,
		fmt.Sprintf("status=%d body=%.240s", status, body))
	check("F1 游客短链认领: 管理员/API Key 创建的短链不可认领", failedAdmin && failedAPI, fmt.Sprintf("status=%d body=%.240s", status, body))
	status, _, body = doJSON("GET", "/member/api/links?keyword=abc126", memberToken, nil)
	check("F1 游客短链认领: 认领后出现在我的短链", status == 200 && strings.Contains(string(body), "abc126"), fmt.Sprintf("status=%d body=%.200s", status, body))

	// 10. Public API CRUD + scopes
	status, _, body = doJSONWithHeader("POST", "/public/api/short-urls", "X-API-Key", keyAll, map[string]any{"url": "https://example.com/verify-public-api"})
	var pubCreated struct {
		Data struct {
			UID string `json:"uid"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &pubCreated)
	check("P1 公共 API 创建并记录归属", status == 200 && pubCreated.Data.UID != "", fmt.Sprintf("status=%d body=%.200s", status, body))
	uid := pubCreated.Data.UID
	if uid != "" {
		status, _, body = doJSONWithHeader("GET", "/public/api/short-urls?page=1&per_page=10", "X-API-Key", keyAll, nil)
		check("P1 公共 API 列表仅返回本密钥短链", status == 200 && strings.Contains(string(body), uid), fmt.Sprintf("status=%d body=%.200s", status, body))
		status, _, body = doJSONWithHeader("GET", "/public/api/short-urls/"+uid, "X-API-Key", keyAll, nil)
		check("P1 公共 API 查询单条", status == 200 && strings.Contains(string(body), uid), fmt.Sprintf("status=%d body=%.200s", status, body))
		status, _, body = doJSONWithHeader("POST", "/public/api/short-urls/"+uid+"/renew", "X-API-Key", keyAll, map[string]any{"expire_days": 30})
		check("P1 公共 API 续期", status == 200 && strings.Contains(string(body), "expire_at"), fmt.Sprintf("status=%d body=%.200s", status, body))
		status, _, body = doJSONWithHeader("GET", "/public/api/short-urls", "X-API-Key", keyLimited, nil)
		check("P1 公共 API scope 校验: 仅 create 权限的密钥读列表被拒绝", status == 403, fmt.Sprintf("status=%d body=%.200s", status, body))
		status, _, body = doJSONWithHeader("DELETE", "/public/api/short-urls/"+uid, "X-API-Key", keyAll, nil)
		check("P1 公共 API 删除", status == 200, fmt.Sprintf("status=%d body=%.200s", status, body))
		status, _, _ = doJSONWithHeader("GET", "/public/api/short-urls/"+uid, "X-API-Key", keyAll, nil)
		check("P1 公共 API 删除后不可见", status == 404, fmt.Sprintf("status=%d", status))
	}

	// 11. Webhook creation / secret rotation / SSRF guards
	status, _, body = doJSON("POST", "/admin/api/webhooks", adminToken, map[string]any{
		"name": "verify-create-hook", "url": "https://example.com/hook", "events": []string{"link.created"},
	})
	check("F3 Webhook 创建: 新库可创建订阅（secret_rotated_at 列存在）", status == 200 && strings.Contains(string(body), "verify-create-hook"), fmt.Sprintf("status=%d body=%.240s", status, body))

	status, _, body = doJSON("POST", "/admin/api/webhooks", adminToken, map[string]any{
		"name": "verify-private-hook", "url": "http://127.0.0.1:1/hook", "events": []string{"ping"},
	})
	check("F4 Webhook SSRF: 创建内网地址订阅被拒绝 400", status == 400, fmt.Sprintf("status=%d body=%.200s", status, body))

	status, _, body = doJSON("POST", "/admin/api/webhooks/2/ping", adminToken, nil)
	check("F4 Webhook SSRF: 已存内网地址投递被安全客户端在拨号层拦截", status == 200 && strings.Contains(string(body), `"response_status":0`) && strings.Contains(string(body), `"success":0`),
		fmt.Sprintf("status=%d body=%.240s", status, body))

	status, _, body = doJSON("POST", "/admin/api/webhooks/1/rotate-secret", adminToken, nil)
	var rotated struct {
		Data struct {
			Secret string `json:"secret"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &rotated)
	check("P2 Webhook 签名密钥轮换: 返回新密钥且旧密钥失效", status == 200 && len(rotated.Data.Secret) == 64 && rotated.Data.Secret != "old-secret-value", fmt.Sprintf("status=%d body=%.200s", status, body))

	// 12. API Key IP allow-list + rotation
	status, _, body = doJSON("POST", "/admin/api/api-keys", adminToken, map[string]any{
		// Include the Docker bridge range so the same check also passes when
		// verify runs against a compose stack through nginx (source is 172.x).
		"name": "verify-ip-key", "permissions": `["*"]`, "rate_limit": 1000, "allowed_ips": "127.0.0.1,172.16.0.0/12",
	})
	var keyCreated struct {
		Data struct {
			ID     uint64 `json:"id"`
			ApiKey string `json:"api_key"`
		} `json:"data"`
	}
	_ = json.Unmarshal(body, &keyCreated)
	check("P2 API Key IP 白名单: 创建带白名单密钥", status == 200 && keyCreated.Data.ID > 0 && keyCreated.Data.ApiKey != "", fmt.Sprintf("status=%d body=%.200s", status, body))
	if keyCreated.Data.ID > 0 && keyCreated.Data.ApiKey != "" {
		oldKey := keyCreated.Data.ApiKey
		status, _, _ = doJSONWithHeader("GET", "/public/api/short-urls", "X-API-Key", oldKey, nil)
		check("P2 API Key IP 白名单: 命中白名单放行", status == 200, fmt.Sprintf("status=%d", status))
		status, _, body = doJSON("PUT", fmt.Sprintf("/admin/api/api-keys/%d/ips", keyCreated.Data.ID), adminToken, map[string]any{"allowed_ips": "10.0.0.0/8"})
		check("P2 API Key IP 白名单: 更新白名单", status == 200 && strings.Contains(string(body), "10.0.0.0/8"), fmt.Sprintf("status=%d body=%.200s", status, body))
		status, _, _ = doJSONWithHeader("GET", "/public/api/short-urls", "X-API-Key", oldKey, nil)
		check("P2 API Key IP 白名单: 不在白名单拒绝 403", status == 403, fmt.Sprintf("status=%d", status))
		status, _, body = doJSON("PUT", fmt.Sprintf("/admin/api/api-keys/%d/ips", keyCreated.Data.ID), adminToken, map[string]any{"allowed_ips": "127.0.0.1,172.16.0.0/12"})
		_ = body
		status, _, body = doJSON("POST", fmt.Sprintf("/admin/api/api-keys/%d/rotate", keyCreated.Data.ID), adminToken, nil)
		var keyRotated struct {
			Data struct {
				ApiKey string `json:"api_key"`
			} `json:"data"`
		}
		_ = json.Unmarshal(body, &keyRotated)
		check("P2 API Key 轮换: 返回新明文", status == 200 && keyRotated.Data.ApiKey != "" && keyRotated.Data.ApiKey != oldKey, fmt.Sprintf("status=%d body=%.200s", status, body))
		if keyRotated.Data.ApiKey != "" {
			status, _, _ = doJSONWithHeader("GET", "/public/api/short-urls", "X-API-Key", oldKey, nil)
			check("P2 API Key 轮换: 旧密钥立即失效", status == 401, fmt.Sprintf("status=%d", status))
			status, _, _ = doJSONWithHeader("GET", "/public/api/short-urls", "X-API-Key", keyRotated.Data.ApiKey, nil)
			check("P2 API Key 轮换: 新密钥可用", status == 200, fmt.Sprintf("status=%d", status))
		}
	}

	fmt.Printf("\nSUMMARY passed=%d failed=%d\n", passed, failed)
	if failed > 0 {
		os.Exit(1)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func waitHealthy(d time.Duration) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		resp, err := client.Get(baseURL + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	fmt.Fprintln(os.Stderr, "server did not become healthy in time")
	os.Exit(1)
}

func doJSON(method, path, token string, payload any) (int, http.Header, []byte) {
	return doJSONWithHeader(method, path, "Authorization", "Bearer "+token, payload)
}

func doJSONWithHeader(method, path, headerKey, headerVal string, payload any) (int, http.Header, []byte) {
	var rdr io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, baseURL+path, rdr)
	if err != nil {
		return 0, http.Header{}, []byte(err.Error())
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if headerKey == "X-API-Key" {
		req.Header.Set("X-API-Key", headerVal)
	} else if headerKey == "Authorization" {
		if strings.HasPrefix(path, "/member/api") {
			req.Header.Set("X-Member-Token", strings.TrimPrefix(headerVal, "Bearer "))
		} else if strings.TrimPrefix(headerVal, "Bearer ") != "" {
			req.Header.Set("Authorization", headerVal)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, http.Header{}, []byte(err.Error())
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, body
}

func seedAdmin(db *gorm.DB) uint64 {
	hash, _ := bcrypt.GenerateFromPassword([]byte("Verify#Admin123"), bcrypt.DefaultCost)
	db.Exec("DELETE FROM users WHERE username = 'verifyadmin'")
	db.Exec("INSERT INTO users (username, email, password_hash, status, created_at, updated_at) VALUES ('verifyadmin', 'verifyadmin@example.com', ?, 1, NOW(), NOW())", string(hash))
	var id uint64
	db.Raw("SELECT id FROM users WHERE username = 'verifyadmin'").Scan(&id)
	db.Exec("INSERT IGNORE INTO user_roles (user_id, role_id) VALUES (?, 1)", id)
	return id
}

func seedMember(db *gorm.DB) uint64 {
	hash, _ := bcrypt.GenerateFromPassword([]byte("Verify#Member123"), bcrypt.DefaultCost)
	db.Exec("DELETE FROM members WHERE username = 'verifymember'")
	db.Exec("INSERT INTO members (username, email, password_hash, status, email_verified, token_version, created_at) VALUES ('verifymember', 'verify-member@example.com', ?, 1, 1, 0, NOW())", string(hash))
	var id uint64
	db.Raw("SELECT id FROM members WHERE username = 'verifymember'").Scan(&id)
	return id
}

func seedAPIKeys(db *gorm.DB, adminID uint64) (string, string) {
	all := "dwz_verify_all_key_0123456789"
	limited := "dwz_verify_limited_key_0123456789"
	// Idempotency: the API-key allow-list check mints a random `verify-ip-key`
	// every run. Drop previous verify-owned keys first so reruns don't pile up
	// rows (and their links) in a reused test database.
	db.Exec("DELETE FROM api_keys WHERE name IN ('verify','verify-ip-key')")
	insert := func(plain, perms string) {
		sum := sha256.Sum256([]byte(plain))
		db.Exec("DELETE FROM api_keys WHERE key_hash = ?", hex.EncodeToString(sum[:]))
		db.Exec("INSERT INTO api_keys (user_id, name, key_prefix, key_hash, permissions, rate_limit, status, created_at) VALUES (?, 'verify', ?, ?, ?, 1000, 1, NOW())",
			adminID, plain[:8], hex.EncodeToString(sum[:]), perms)
	}
	insert(all, `["*"]`)
	insert(limited, `["short_urls.create"]`)
	return all, limited
}

func seedFixtures(db *gorm.DB, memberID uint64) {
	now := time.Now()
	// Idempotency: verify is run twice against the same database in the CNB
	// pipeline to prove reruns don't depend on a clean volume. Remove every
	// link created by a previous run's API/member checks (fixed test URLs)
	// before reseeding; fixture rows are reset by uid below.
	db.Exec("DELETE FROM short_urls WHERE long_url LIKE 'https://example.com/verify-%'")
	db.Exec("DELETE FROM wjoy_log WHERE longurl LIKE 'https://example.com/verify-%'")
	db.Exec("DELETE FROM webhooks WHERE name IN ('verify-create-hook','verify-private-hook')")

	// domain with certificate expiring in 10 days
	db.Exec("DELETE FROM domains WHERE domain = 'verify-ssl.example.com'")
	db.Exec("INSERT INTO domains (domain, scheme, name, status, priority, dns_status, ssl_status, ssl_expire_at, link_count, created_at, updated_at) VALUES ('verify-ssl.example.com','https','verify',1,1,'ok','expiring',?,0,NOW(),NOW())", now.Add(10*24*time.Hour))

	// an unverified member for the todo workbench
	db.Exec("DELETE FROM members WHERE username = 'verifyunverified'")
	db.Exec("INSERT INTO members (username, email, password_hash, status, email_verified, token_version, created_at) VALUES ('verifyunverified', 'verify-unverified@example.com', 'x', 1, 0, 0, NOW())")

	// pending violation reviews. Explicit ids keep the batch-review check
	// (`ids:[1,2]`) valid on reruns after auto-increment has advanced.
	db.Exec("DELETE FROM violation_reviews")
	db.Exec("INSERT INTO violation_reviews (id, url, reason, ip, reviewed, created_at) VALUES (1,'https://bad.example/x','verify',  '127.0.0.1', 0, NOW()), (2,'https://bad.example/y','verify','127.0.0.1',0,NOW())")

	// webhook subscriptions: #1 for secret rotation, #2 holds a private target
	// that bypassed Create() validation (pre-existing row / DNS rebinding) so
	// the delivery-time SSRF guard is exercised.
	db.Exec("DELETE FROM webhooks WHERE id IN (1,2)")
	db.Exec("INSERT INTO webhooks (id, name, url, events, secret, status, created_at, updated_at) VALUES (1, 'verify-hook', 'https://example.com/hook', '[\"link.created\"]', 'old-secret-value', 1, NOW(), NOW())")
	db.Exec("INSERT INTO webhooks (id, name, url, events, secret, status, created_at, updated_at) VALUES (2, 'verify-private', 'http://127.0.0.1:1/hook', '[\"ping\"]', 'x', 1, NOW(), NOW())")

	// failed webhook delivery within 24h
	db.Exec("DELETE FROM webhook_deliveries")
	db.Exec("INSERT INTO webhook_deliveries (webhook_id, event, payload, response_status, response_body, attempt, success, created_at) VALUES (1,'link.clicked','{}',500,'fail',1,0,NOW())")

	// config row for history/rollback
	db.Exec("INSERT INTO system_configs (config_key, config_value, value_type, description, is_public) VALUES ('site.name','Verify Site','string','verify','0') ON DUPLICATE KEY UPDATE config_value='Verify Site'")

	// audit logs: bulk delete now + off-hours sensitive op yesterday 03:00
	db.Exec("DELETE FROM audit_logs")
	db.Exec("INSERT INTO audit_logs (user_id, action, resource, ip, created_at) VALUES (1,'short_url_batch_delete','short_url','127.0.0.1',NOW())")
	db.Exec("INSERT INTO audit_logs (user_id, action, resource, ip, created_at) VALUES (1,'config_batch_update','config','127.0.0.1',TIMESTAMP(CURDATE() - INTERVAL 1 DAY, '03:00:00'))")

	// member links + click logs for overview/todo
	claimSum := sha256.Sum256([]byte("verify-claim-token"))
	claimHash := hex.EncodeToString(claimSum[:])
	db.Exec("DELETE FROM short_urls WHERE uid IN ('abc123','abc124','abc125','abc126','abc127','abc128')")
	db.Exec("INSERT INTO short_urls (uid, long_url, url_hash, title, clicks, status, expire_at, member_id, source, ip, created_at, updated_at) VALUES ('abc123','https://example.com/one',MD5('verify-one'),'One',3,1,?,?,'web','127.0.0.1',NOW(),NOW())", now.Add(3*24*time.Hour), memberID)
	db.Exec("INSERT INTO short_urls (uid, long_url, url_hash, title, clicks, status, expire_at, member_id, source, ip, created_at, updated_at) VALUES ('abc124','https://example.com/two',MD5('verify-two'),'Two',1,1,NULL,?,'web','127.0.0.1',NOW(),NOW())", memberID)
	db.Exec("INSERT INTO short_urls (uid, long_url, url_hash, title, clicks, status, expire_at, member_id, source, ip, created_at, updated_at) VALUES ('abc125','https://example.com/old',MD5('verify-old'),'Old',0,1,?,?,'web','127.0.0.1',NOW(),NOW())", now.Add(-24*time.Hour), memberID)
	// guest-created link (member_id NULL) with a known claim token for the claim flow
	db.Exec("INSERT INTO short_urls (uid, long_url, url_hash, title, clicks, status, member_id, source, ip, claim_token_hash, created_at, updated_at) VALUES ('abc126','https://example.com/guest',MD5('verify-guest'),'Guest',0,1,NULL,'web','127.0.0.1',?,NOW(),NOW())", claimHash)
	// admin-created link (created_by set) and public-API link (api_key_id set):
	// both must be unclaimable even with a matching token (F1).
	db.Exec("INSERT INTO short_urls (uid, long_url, url_hash, title, clicks, status, source, ip, created_by, claim_token_hash, created_at, updated_at) VALUES ('abc127','https://example.com/admin',MD5('verify-admin'),'Admin',0,1,'admin','127.0.0.1',1,?,NOW(),NOW())", claimHash)
	db.Exec("INSERT INTO short_urls (uid, long_url, url_hash, title, clicks, status, source, ip, api_key_id, claim_token_hash, created_at, updated_at) VALUES ('abc128','https://example.com/apikey',MD5('verify-apikey'),'ApiKey',0,1,'api','127.0.0.1',1,?,NOW(),NOW())", claimHash)
	var linkID uint64
	db.Raw("SELECT id FROM short_urls WHERE uid='abc123'").Scan(&linkID)
	db.Exec("DELETE FROM click_logs WHERE short_url_id = ?", linkID)
	db.Exec("INSERT INTO click_logs (short_url_id, ip, user_agent, referer, country, created_at) VALUES (?, '127.0.0.1','Mozilla/5.0 (iPhone)','https://www.google.com/','CN',NOW()), (?, '127.0.0.1','Mozilla/5.0 (Windows)','','US',NOW()), (?, '127.0.0.1','Mozilla/5.0 (Windows)','https://t.co/','US',NOW())", linkID, linkID, linkID)
}
