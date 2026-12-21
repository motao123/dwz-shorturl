package handler

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// 品牌页（错误页 / 密码页 / 举报结果页）共用同一份 CSS：assets/brand.css。
// v1.29 单栈化后只剩 Go 一个运行时，但这份 CSS 仍有两个消费者，必须字节一致：
//   1. Go 通过 go:embed 内联 backend/internal/handler/brand_page.css；
//   2. nginx CSP 的 style-src 用它的 sha256 作为唯一内联白名单
//      （style-src 不再允许 'unsafe-inline'，见 P3-3）。
// ops/build_assets.mjs 负责把 assets/brand.css 同步到内嵌副本。

var brandCSSVars = []string{
	"--pg-page:", "--pg-card:", "--pg-line:", "--pg-text:", "--pg-dim:",
	"--pg-brand:", "--pg-brand-fill:", "--pg-brand-fill-hover:",
	"--pg-accent:", "--pg-input:", "--pg-ok:", "--pg-bad:",
}

// phpSource 读取仓库内相对路径的源码文本（多个契约测试共用）。
func phpSource(t *testing.T, rel string) string {
	t.Helper()
	root := filepath.Join("..", "..", "..")
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

func repoFile(t *testing.T, rel string) string { return phpSource(t, rel) }

// assets/brand.css 与 Go 内联的副本必须字节一致（否则 PHP 与 Go 两侧页面观感漂移，
// nginx 的 CSP hash 也只会对其中一侧生效，另一侧样式被浏览器拦掉）。
func TestBrandPageCSSMatchesAssets(t *testing.T) {
	src := repoFile(t, "assets/brand.css")
	if brandPageCSS != src {
		t.Fatalf("backend/internal/handler/brand_page.css 与 assets/brand.css 不一致；" +
			"运行 node ops/build_assets.mjs 同步")
	}
	if len(src) == 0 {
		t.Fatal("assets/brand.css is empty")
	}
}

// nginx 的 CSP 以这份 CSS 的 sha256 为唯一内联白名单：改 CSS 忘了改 nginx，
// 错误页/密码页在浏览器里就会裸奔（样式全被拦），必须由测试拦住。
func TestBrandPageCSSHashMatchesNginxCSP(t *testing.T) {
	conf := repoFile(t, filepath.Join("deploy", "docker", "web", "nginx.conf"))
	if !strings.Contains(conf, brandPageCSSHash()) {
		t.Fatalf("nginx.conf 的 CSP 缺少品牌页样式 hash %s（assets/brand.css 改动后需同步）", brandPageCSSHash())
	}
	if strings.Contains(conf, "style-src 'self' 'unsafe-inline'") {
		t.Fatal("nginx.conf 的 style-src 不应再包含 'unsafe-inline'")
	}
}

// 品牌页 CSS 必须提供暗色适配与语义色令牌（页面在暗色系统下不再是刺眼白卡）。
func TestBrandPageCSSHasDarkModeAndTokens(t *testing.T) {
	css := brandPageCSS
	for _, want := range append(brandCSSVars, "prefers-color-scheme:dark", "--pg-shadow:") {
		if !strings.Contains(css, want) {
			t.Errorf("brand.css missing %q", want)
		}
	}
}

// 错误页 / 密码页的实际响应体必须内联这份 CSS，并保留品牌化入口与 noindex。
func TestBrandPagesInlineSharedCSS(t *testing.T) {
	errBody := renderErrorPageForTest(t, errorPageExpired)
	pwBody := renderPasswordPage("abc12345", "密码错误，请重试")

	for name, body := range map[string]string{"error": errBody, "password": pwBody} {
		if !strings.Contains(body, brandPageCSS) {
			t.Errorf("%s page does not inline the shared brand CSS", name)
		}
		if !strings.Contains(body, "prefers-color-scheme:dark") {
			t.Errorf("%s page missing dark-mode block", name)
		}
		if !strings.Contains(body, "noindex") {
			t.Errorf("%s page missing noindex", name)
		}
		if strings.Contains(body, "<script") {
			t.Errorf("%s page must not contain inline scripts (CSP script-src 'self')", name)
		}
	}
	if !strings.Contains(errBody, "返回首页") {
		t.Error("error page missing brand back-link")
	}
	if !strings.Contains(pwBody, "返回短网址首页") {
		t.Error("password page missing brand back-link")
	}
}

// 共享 CSS 的 hash 必须是 sha256-<base64>，与 nginx / CSP 规范一致。
func TestBrandPageCSSHashFormat(t *testing.T) {
	got := brandPageCSSHash()
	if !regexp.MustCompile(`^sha256-[A-Za-z0-9+/]{43}=$`).MatchString(got) {
		t.Fatalf("unexpected CSP hash format: %q", got)
	}
	sum := sha256.Sum256([]byte(brandPageCSS))
	if want := "sha256-" + base64.StdEncoding.EncodeToString(sum[:]); got != want {
		t.Fatalf("hash = %q, want %q", got, want)
	}
}

// renderErrorPageForTest 触发一次错误页渲染并返回 HTML 响应体。
func renderErrorPageForTest(t *testing.T, kind errorPageKind) string {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/abc12345", nil)
	renderErrorPage(c, http.StatusGone, kind)
	return w.Body.String()
}

// index.html 与 Go 内嵌的首页模板必须字节一致：后台 SEO 配置由 Go 在运行时
// 渲染模板，版本号由 ops/build_assets.mjs 同步注入两处，漂移会让线上首页与仓库
// 模板不一致。
func TestHomeTemplateMatchesIndexHTML(t *testing.T) {
	src := repoFile(t, "index.html")
	if legacyHomeTemplate != src {
		t.Fatal("backend/internal/handler/web_index.html 与 index.html 不一致；运行 node ops/build_assets.mjs 同步")
	}
}
