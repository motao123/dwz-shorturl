package pkg

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/config"
)

// testJWTSecret 与 setupJWTTestConfig 写入的配置文件保持一致。
const testJWTSecret = "test-secret-for-iat-precision"

func setupJWTTestConfig(t *testing.T) {
	t.Helper()
	if config.Get() != nil {
		return
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "jwt:\n  secret: " + testJWTSecret + "\n  access_expiry: 2h\n  refresh_expiry: 168h\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.Init(path); err != nil {
		t.Fatal(err)
	}
}

// F5 的根因是 iat 只有秒级精度：吊销水位线只能靠「抬高整整一秒」才能覆盖同秒凭证，
// 于是新建用户/改密后同一秒内的首次登录被判成「会话已失效」。
// 这里钉住：新签凭证的 iat 带毫秒小数位，存量秒级 token 仍能解析。
func TestGenerateTokensUsesMillisecondIat(t *testing.T) {
	setupJWTTestConfig(t)

	access, _, err := GenerateTokens(1, "someone", nil)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := ParseToken(access)
	if err != nil {
		t.Fatal(err)
	}
	if claims.IssuedAt == nil {
		t.Fatal("token 没有 iat")
	}

	// 直接看 JSON 里的 iat 数值：秒级编码不会出现小数点。
	parts := strings.Split(access, ".")
	if len(parts) != 3 {
		t.Fatalf("unexpected jwt shape: %q", access)
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(payload, &raw); err != nil {
		t.Fatal(err)
	}
	if iat := string(raw["iat"]); !strings.Contains(iat, ".") {
		t.Errorf("iat 序列化后是 %s（整数秒）：吊销水位线只能按秒比较，F5 会复现", iat)
	}
}

// 升级前签发的 token（iat 为整数秒）必须仍然可用，否则提精度会把存量会话集体踢下线。
func TestParseTokenAcceptsSecondPrecisionIat(t *testing.T) {
	setupJWTTestConfig(t)

	now := time.Now().Unix()
	claims := map[string]any{
		"user_id":    1,
		"username":   "someone",
		"roles":      []string{"admin"},
		"token_type": TokenTypeAccess,
		"sub":        "legacy",
		"iat":        now,
		"exp":        now + 3600,
		"jti":        "legacy-jti",
	}
	payloadJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString(payloadJSON)
	mac := hmac.New(sha256.New, []byte(config.Get().JWT.Secret))
	mac.Write([]byte(header + "." + payload))
	token := header + "." + payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	parsed, err := ParseToken(token)
	if err != nil {
		t.Fatalf("秒级 iat 的存量 token 解析失败: %v", err)
	}
	if parsed.IssuedAt == nil || parsed.IssuedAt.Time.Nanosecond() != 0 {
		t.Errorf("秒级 iat 应被解析成整秒时间，得到 %v", parsed.IssuedAt)
	}
}
