package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestNormalizePath(t *testing.T) {
	for in, want := range map[string]string{
		"/links/:id":        "/links/{id}",
		"/r/:code":          "/r/{code}",
		"/links/:uid/stats": "/links/{uid}/stats",
		"/":                 "/",
	} {
		if got := normalizePath(in); got != want {
			t.Errorf("normalizePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSpecFromRouter(t *testing.T) {
	src := `
engine.GET("/r/:code", h.Redirect.Redirect)
public.POST("/short-urls", middleware.RequireApiKey(), h.ShortUrl.CreatePublic)
member.GET("/links", h.MemberApi.ListLinks)
admin.POST("/auth/login", h.Auth.Login)
shortUrls.GET("/:id", h.ShortUrl.GetByID)
webhooks.DELETE("/:id", h.Webhook.Delete)
`
	spec := specFromSource(src, "9.9.9")
	paths, ok := spec["paths"].(map[string]any)
	if !ok {
		t.Fatal("paths missing")
	}
	for _, want := range []string{
		"/r/{code}",
		"/public/api/short-urls",
		"/member/api/links",
		"/admin/api/auth/login",
		"/admin/api/short-urls/{id}",
		"/admin/api/webhooks/{id}",
		"/api.php",
		"/batch.php",
		"/do.php",
		"/report.php",
	} {
		if _, ok := paths[want]; !ok {
			t.Errorf("path %s not generated; got %v", want, paths)
		}
	}
	entry := paths["/admin/api/short-urls/{id}"].(map[string]any)
	get, ok := entry["get"].(map[string]any)
	if !ok {
		t.Fatal("GET operation missing")
	}
	params, ok := get["parameters"].([]parameter)
	if !ok || len(params) != 1 || params[0].Name != "id" || params[0].In != "path" || !params[0].Required {
		t.Fatalf("path parameter for {id} not declared: %#v", get["parameters"])
	}
	if spec["info"].(map[string]any)["version"] != "9.9.9" {
		t.Fatalf("version not propagated")
	}
}

func TestPHPOperationsHaveBodiesAndResponses(t *testing.T) {
	spec := specFromSource("", "1.0.0")
	paths := spec["paths"].(map[string]any)
	for path, method := range map[string]string{"/api.php": "post", "/batch.php": "post", "/do.php": "get", "/report.php": "post"} {
		entry, ok := paths[path].(map[string]any)
		if !ok {
			t.Fatalf("missing PHP path %s", path)
		}
		op, ok := entry[method].(map[string]any)
		if !ok {
			t.Fatalf("missing %s %s", method, path)
		}
		if _, ok := op["responses"].(map[string]any); !ok {
			t.Errorf("%s %s missing responses", method, path)
		}
		if method == "post" {
			if _, ok := op["requestBody"].(map[string]any); !ok {
				t.Errorf("%s %s missing requestBody schema", method, path)
			}
		}
	}
	// Every templated path must declare its path parameters (OpenAPI validity).
	for p, methods := range paths {
		if !strings.Contains(p, "{") {
			continue
		}
		for method, raw := range methods.(map[string]any) {
			op := raw.(map[string]any)
			b, _ := json.Marshal(op["parameters"])
			for _, name := range braceRe.FindAllStringSubmatch(p, -1) {
				if !strings.Contains(string(b), `"name":"`+name[1]+`"`) {
					t.Errorf("%s %s missing path parameter %q", method, p, name[1])
				}
			}
		}
	}
}

// 集合路由（`group.GET("", …)`）此前被行正则静默丢弃：/admin/api/short-urls、
// /admin/api/configs 等 17 个列表/创建端点从未出现在规范里。AST 解析后必须全部在场。
func TestCollectionRoutesAreNotDropped(t *testing.T) {
	src := `
shortUrls.GET("", middleware.RequirePermission("short_urls", "read"), h.ShortUrl.List)
shortUrls.POST("", middleware.RequirePermission("short_urls", "create"), h.ShortUrl.Create)
configs.GET("", middleware.RequirePermission("configs", "read"), h.Config.GetAll)
configs.PUT("", middleware.RequirePermission("configs", "update"), h.Config.BatchUpdate)
`
	spec := specFromSource(src, "1.0.0")
	paths := spec["paths"].(map[string]any)
	for path, method := range map[string]string{
		"/admin/api/short-urls": "get",
		"/admin/api/configs":    "put",
	} {
		entry, ok := paths[path].(map[string]any)
		if !ok {
			t.Fatalf("collection path %s missing", path)
		}
		if _, ok := entry[method].(map[string]any); !ok {
			t.Fatalf("%s %s missing", method, path)
		}
	}
}

// 路由所属权限点必须写进 description（api.html 的鉴权说明与此同源）。
func TestPermissionAppearsInDescription(t *testing.T) {
	src := `
shortUrls.GET("", middleware.RequirePermission("short_urls", "read"), h.ShortUrl.List)
public.POST("/short-urls", middleware.ScopeApiKey(middleware.ScopeShortURLsCreate), h.ShortUrl.CreatePublic)
`
	spec := specFromSource(src, "1.0.0")
	paths := spec["paths"].(map[string]any)
	adminOp := paths["/admin/api/short-urls"].(map[string]any)["get"].(map[string]any)
	if desc, _ := adminOp["description"].(string); !strings.Contains(desc, "short_urls.read") {
		t.Errorf("admin description missing permission: %q", desc)
	}
	pubOp := paths["/public/api/short-urls"].(map[string]any)["post"].(map[string]any)
	if desc, _ := pubOp["description"].(string); !strings.Contains(desc, "short_urls.create") {
		t.Errorf("public description missing API-key scope: %q", desc)
	}
	sec, _ := json.Marshal(pubOp["security"])
	if !strings.Contains(string(sec), "apiKey") {
		t.Errorf("public endpoint must declare the apiKey security scheme: %s", sec)
	}
	adminSec, _ := json.Marshal(adminOp["security"])
	if !strings.Contains(string(adminSec), "adminCookie") {
		t.Errorf("admin endpoint must declare the adminCookie security scheme: %s", adminSec)
	}
}

// 真实仓库的 router.go + handler 必须产出带 schema 的规范：
// 请求体字段来自 struct tag，query 参数来自 c.Query，错误码来自 pkg.Fail。
func TestRealRouterProducesSchemas(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	spec, err := specFromRouterFile(root+"/backend/internal/router/router.go", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	paths := spec["paths"].(map[string]any)
	// 请求体 schema：CreateShortUrlRequest 的 url 必填、custom 可选
	post := paths["/admin/api/short-urls"].(map[string]any)["post"].(map[string]any)
	body, ok := post["requestBody"].(map[string]any)
	if !ok {
		t.Fatal("POST /admin/api/short-urls has no requestBody")
	}
	raw, _ := json.Marshal(body)
	if !strings.Contains(string(raw), `"url"`) || !strings.Contains(string(raw), `"custom"`) {
		t.Errorf("requestBody missing fields derived from CreateShortUrlRequest: %s", raw)
	}
	// query 参数：List 的筛选条件（parseShortUrlFilters）
	get := paths["/admin/api/short-urls"].(map[string]any)["get"].(map[string]any)
	params, _ := get["parameters"].([]parameter)
	names := map[string]bool{}
	for _, p := range params {
		names[p.Name] = true
	}
	for _, want := range []string{"page", "per_page", "keyword", "status", "date_from"} {
		if !names[want] {
			t.Errorf("GET /admin/api/short-urls missing query param %q (got %v)", want, names)
		}
	}
	// 错误码：post 至少包含 400/401/403
	resp := post["responses"].(map[string]any)
	for _, code := range []string{"200", "400", "401", "403"} {
		if _, ok := resp[code]; !ok {
			t.Errorf("POST /admin/api/short-urls missing %s response", code)
		}
	}
	// 分页响应带 items schema
	listResp, _ := json.Marshal(get["responses"])
	if !strings.Contains(string(listResp), `"list"`) || !strings.Contains(string(listResp), `"uid"`) {
		t.Errorf("list response missing paginated ShortUrl schema: %.200s", listResp)
	}
	// 组件：错误信封 + 安全方案
	comps, ok := spec["components"].(map[string]any)
	if !ok {
		t.Fatal("components missing")
	}
	schemas := comps["schemas"].(map[string]any)
	for _, name := range []string{"Error", "Paginated", "PHPShortUrlResult", "PHPBatchRow"} {
		if _, ok := schemas[name]; !ok {
			t.Errorf("components.schemas missing %q", name)
		}
	}
	secSchemes := comps["securitySchemes"].(map[string]any)
	for _, name := range []string{"adminCookie", "memberCookie", "memberJWT", "apiKey"} {
		if _, ok := secSchemes[name]; !ok {
			t.Errorf("components.securitySchemes missing %q", name)
		}
	}
}

// 规范里绝不能出现敏感字段（密码哈希、TOTP 密钥、认领令牌哈希）。
func TestSpecHasNoSecretFields(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	spec, err := specFromRouterFile(root+"/backend/internal/router/router.go", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(spec)
	for _, forbidden := range []string{"password_hash", "totp_secret", "totp_recovery_codes", "claim_token_hash"} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("openapi spec leaks secret field %q", forbidden)
		}
	}
}

// v1.38 通知设置：所有渠道管理端点都必须进入规范，写操作带 adminCookie 且
// 请求体包含 name/type/config；网关配置端点使用独立 gatewayBearer 方案，
// 不能被误标成公开端点。
func TestNotificationChannelRoutesDocumented(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	spec, err := specFromRouterFile(root+"/backend/internal/router/router.go", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	paths := spec["paths"].(map[string]any)
	collection, ok := paths["/admin/api/notification-channels"].(map[string]any)
	if !ok {
		t.Fatal("missing /admin/api/notification-channels")
	}
	for _, method := range []string{"get", "post"} {
		op, ok := collection[method].(map[string]any)
		if !ok {
			t.Fatalf("missing %s /admin/api/notification-channels", method)
		}
		if raw, _ := json.Marshal(op["security"]); !strings.Contains(string(raw), "adminCookie") {
			t.Errorf("%s collection route must require adminCookie, got %s", method, raw)
		}
	}
	post := collection["post"].(map[string]any)
	body, _ := json.Marshal(post["requestBody"])
	for _, want := range []string{`"name"`, `"type"`, `"enabled"`, `"config"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("POST notification-channels requestBody missing %s: %.300s", want, body)
		}
	}
	// PUT/DELETE/测试发送/网关令牌均需管理员会话。
	for _, p := range []struct {
		path   string
		method string
	}{
		{"/admin/api/notification-channels/{id}", "put"},
		{"/admin/api/notification-channels/{id}", "delete"},
		{"/admin/api/notification-channels/{id}/test", "post"},
		{"/admin/api/notification-channels/gateway-token", "get"},
	} {
		op, ok := paths[p.path].(map[string]any)[p.method].(map[string]any)
		if !ok {
			t.Fatalf("missing %s %s", strings.ToUpper(p.method), p.path)
		}
		if raw, _ := json.Marshal(op["security"]); !strings.Contains(string(raw), "adminCookie") {
			t.Errorf("%s %s must require adminCookie, got %s", strings.ToUpper(p.method), p.path, raw)
		}
	}
	gw, ok := paths["/admin/api/notification-channels/gateway-config"].(map[string]any)["get"].(map[string]any)
	if !ok {
		t.Fatal("missing GET gateway-config")
	}
	if raw, _ := json.Marshal(gw["security"]); !strings.Contains(string(raw), "gatewayBearer") {
		t.Errorf("gateway-config must use gatewayBearer security, got %s", raw)
	}
	if desc, _ := gw["description"].(string); !strings.Contains(desc, "告警网关令牌") {
		t.Errorf("gateway-config description must document bearer token: %q", desc)
	}
	secSchemes := spec["components"].(map[string]any)["securitySchemes"].(map[string]any)
	if _, ok := secSchemes["gatewayBearer"]; !ok {
		t.Error("components.securitySchemes missing gatewayBearer")
	}
}

// v1.40 链接多标签：标签 CRUD、短链批量打标与列表筛选必须进入规范；管理台端点
// 需要管理员会话，会员端点需要会员凭证，创建/编辑请求体包含 tag_ids。
func TestTagRoutesDocumented(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	spec, err := specFromRouterFile(root+"/backend/internal/router/router.go", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	paths := spec["paths"].(map[string]any)
	for _, p := range []struct {
		path   string
		method string
	}{
		{"/admin/api/tags", "get"},
		{"/admin/api/tags", "post"},
		{"/admin/api/tags/{id}", "put"},
		{"/admin/api/tags/{id}", "delete"},
		{"/admin/api/short-urls/batch-tags", "post"},
	} {
		op, ok := paths[p.path].(map[string]any)[p.method].(map[string]any)
		if !ok {
			t.Fatalf("missing %s %s", strings.ToUpper(p.method), p.path)
		}
		if raw, _ := json.Marshal(op["security"]); !strings.Contains(string(raw), "adminCookie") {
			t.Errorf("%s %s must require adminCookie, got %s", strings.ToUpper(p.method), p.path, raw)
		}
	}
	for _, method := range []string{"get", "post"} {
		op, ok := paths["/member/api/tags"].(map[string]any)[method].(map[string]any)
		if !ok {
			t.Fatalf("missing %s /member/api/tags", method)
		}
		if raw, _ := json.Marshal(op["security"]); !strings.Contains(string(raw), "memberCookie") {
			t.Errorf("%s /member/api/tags must require memberCookie, got %s", method, raw)
		}
	}
	collection := paths["/admin/api/tags"].(map[string]any)
	postBody, _ := json.Marshal(collection["post"].(map[string]any)["requestBody"])
	for _, want := range []string{`"name"`, `"color"`} {
		if !strings.Contains(string(postBody), want) {
			t.Errorf("POST tags requestBody missing %s: %.300s", want, postBody)
		}
	}
	getResp, _ := json.Marshal(collection["get"].(map[string]any)["responses"])
	if !strings.Contains(string(getResp), "link_count") || !strings.Contains(string(getResp), "workspace_id") {
		t.Errorf("GET tags response must describe Tag fields (link_count/workspace_id): %.300s", getResp)
	}
	batchBody, _ := json.Marshal(paths["/admin/api/short-urls/batch-tags"].(map[string]any)["post"].(map[string]any)["requestBody"])
	for _, want := range []string{`"ids"`, `"add_tag_ids"`, `"remove_tag_ids"`} {
		if !strings.Contains(string(batchBody), want) {
			t.Errorf("batch-tags requestBody missing %s: %.300s", want, batchBody)
		}
	}
	for _, p := range []struct{ path, method string }{
		{"/admin/api/short-urls", "post"},
		{"/admin/api/short-urls/{id}", "put"},
		{"/member/api/links", "post"},
		{"/member/api/links/{id}", "put"},
	} {
		op, ok := paths[p.path].(map[string]any)[p.method].(map[string]any)
		if !ok {
			t.Fatalf("missing %s %s", strings.ToUpper(p.method), p.path)
		}
		body, _ := json.Marshal(op["requestBody"])
		if !strings.Contains(string(body), `"tag_ids"`) {
			t.Errorf("%s %s requestBody missing tag_ids: %.300s", strings.ToUpper(p.method), p.path, body)
		}
	}
	for _, path := range []string{"/admin/api/short-urls", "/member/api/links"} {
		params, _ := json.Marshal(paths[path].(map[string]any)["get"].(map[string]any)["parameters"])
		if !strings.Contains(string(params), `"tag_ids"`) {
			t.Errorf("GET %s query parameters missing tag_ids: %.300s", path, params)
		}
	}
}

// api.html 是给人读的字段级说明，openapi.json 是机读规范：两者必须讲同一件事。
// 这里做的是「文档里出现的字段都进了规范」这一方向的断言（反向由人工 review 保证），
// 至少能拦住「新增字段只写了文档没进 schema」这类漂移。
func TestAPIDocFieldsAppearInSpec(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	spec, err := specFromRouterFile(root+"/backend/internal/router/router.go", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(spec)
	blob := string(raw)

	doc, err := os.ReadFile(filepath.Join(root, "api.html"))
	if err != nil {
		t.Fatal(err)
	}
	// 从 api.html 的请求参数表里抓 `<code>field</code>`，只检查「接入字段」段落
	// （HTTP 状态码、配置项那几张表里的名字不是 JSON 字段）。
	fieldRe := regexp.MustCompile(`<td><code>([a-z][a-z0-9_]*)</code></td><td>(?:是|否)</td>`)
	docFields := map[string]bool{}
	for _, m := range fieldRe.FindAllStringSubmatch(string(doc), -1) {
		docFields[m[1]] = true
	}
	if len(docFields) < 10 {
		t.Fatalf("failed to extract documented fields from api.html (got %d)", len(docFields))
	}
	for field := range docFields {
		if !strings.Contains(blob, `"`+field+`"`) {
			t.Errorf("api.html documents field %q but openapi.json has no such field", field)
		}
	}
}

// api.html 列出的公共 Query 参数必须与规范里的一致（避免文档写了后端不认的参数）。
func TestAPIDocQueryParamsAppearInSpec(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	spec, err := specFromRouterFile(root+"/backend/internal/router/router.go", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(spec)
	blob := string(raw)
	doc, err := os.ReadFile(filepath.Join(root, "api.html"))
	if err != nil {
		t.Fatal(err)
	}
	// 通用 Query 参数表在「通用 Query 参数」标题之后
	idx := strings.Index(string(doc), "通用 Query 参数")
	if idx < 0 {
		t.Fatal("api.html missing 「通用 Query 参数」 section")
	}
	section := string(doc)[idx:]
	if end := strings.Index(section, "<h2"); end > 0 {
		section = section[:end]
	}
	re := regexp.MustCompile(`<tr><td><code>([a-z][a-z0-9_]*)</code>(?:</code> / <code>([a-z][a-z0-9_]*)</code>)?</td>`)
	for _, m := range re.FindAllStringSubmatch(section, -1) {
		for _, name := range []string{m[1], m[2]} {
			if name == "" {
				continue
			}
			if !strings.Contains(blob, `"name":"`+name+`"`) {
				t.Errorf("api.html documents query param %q but no operation declares it", name)
			}
		}
	}
}
