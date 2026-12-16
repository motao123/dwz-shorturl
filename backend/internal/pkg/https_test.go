package pkg

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"dwz-admin/internal/config"

	"github.com/gin-gonic/gin"
)

// F6：反向代理终止 TLS 时，Go 侧看到的请求是明文 HTTP，X-Forwarded-Proto 是
// 唯一线索。此前只有管理员会话 cookie 看了这个头，密码解锁 cookie 只看
// Request.TLS，于是同一套部署下两枚 cookie 的 Secure 属性不一致。
// 判定现在收敛到 RequestIsHTTPS 一处：只有直连对端是可信代理时才采信这个头，
// 否则任何客户端都能自称 https 骗到一枚 Secure cookie（随后在明文上不回传）。
func TestRequestIsHTTPS(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupHTTPSConfig(t)

	cases := []struct {
		name      string
		remote    string
		proto     string
		tls       bool
		wantHTTPS bool
	}{
		{"直连 TLS", "203.0.113.9:5000", "", true, true},
		{"直连明文无头", "203.0.113.9:5000", "", false, false},
		{"可信代理转发 https", "127.0.0.1:5000", "https", false, true},
		{"可信代理同网段转发 https", "172.20.0.5:5000", "HTTPS", false, true},
		{"可信代理转发明文", "127.0.0.1:5000", "http", false, false},
		{"不可信来源自称 https（伪造，不得采信）", "203.0.113.9:5000", "https", false, false},
		{"多级代理时只认最左一段", "127.0.0.1:5000", "https, http", false, true},
		{"无法解析的对端地址", "bogus", "https", false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tc.remote
			if tc.proto != "" {
				req.Header.Set("X-Forwarded-Proto", tc.proto)
			}
			if tc.tls {
				req.TLS = &tls.ConnectionState{}
			}
			c.Request = req

			if got := RequestIsHTTPS(c); got != tc.wantHTTPS {
				t.Errorf("RequestIsHTTPS = %v, 期望 %v", got, tc.wantHTTPS)
			}
		})
	}
}

func setupHTTPSConfig(t *testing.T) {
	t.Helper()
	if config.Get() == nil {
		path := t.TempDir() + "/config.yaml"
		if err := os.WriteFile(path, []byte("jwt:\n  secret: test-secret\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := config.Init(path); err != nil {
			t.Fatal(err)
		}
	}
	// config.Init 是 sync.Once 的单例，这里改的是共享状态：用完恢复，避免影响同包其它测试。
	prev := config.Get().Public.TrustedProxies
	config.Get().Public.TrustedProxies = []string{"127.0.0.1", "172.16.0.0/12"}
	t.Cleanup(func() { config.Get().Public.TrustedProxies = prev })
}
