// Command openapi emits an OpenAPI 3.0 description of the HTTP surface:
//   - Go routes parsed from backend/internal/router/router.go via go/ast (so
//     collection routes written as `group.GET("", …)` and multi-line
//     middleware chains are captured, and paths cannot drift from Gin)
//   - request schemas derived from the handler structs in
//     backend/internal/handler (json tags + `binding` validation rules)
//   - query parameters derived from each handler's c.Query/DefaultQuery calls
//     and pkg.ParsePagination
//   - auth requirements (admin cookie/Bearer + RBAC permission, member JWT,
//     API key scope) read from the middleware chain
//   - PHP front-end endpoints served by nginx (api.php / batch.php / do.php /
//     report.php)
//
// The output is committed as /openapi.json and served by nginx; CI regenerates
// it and fails if the committed file differs, so docs and code stay in lockstep.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type operation struct {
	Tags        []string              `json:"tags"`
	Summary     string                `json:"summary"`
	Description string                `json:"description,omitempty"`
	Parameters  []parameter           `json:"parameters,omitempty"`
	RequestBody map[string]any        `json:"requestBody,omitempty"`
	Responses   map[string]any        `json:"responses"`
	Security    []map[string][]string `json:"security,omitempty"`
}

type parameter struct {
	Name        string         `json:"name"`
	In          string         `json:"in"`
	Required    bool           `json:"required,omitempty"`
	Description string         `json:"description,omitempty"`
	Schema      map[string]any `json:"schema"`
}

var (
	paramRe = regexp.MustCompile(`:([a-zA-Z_][a-zA-Z0-9_]*)`)
	braceRe = regexp.MustCompile(`\{([a-zA-Z_][a-zA-Z0-9_]*)\}`)
)

// groupPrefix maps router variable names to the group's URL prefix.
var groupPrefix = map[string]string{
	"engine":     "",
	"public":     "/public/api",
	"publicV1":   "/public/api/v1",
	"member":     "/member/api",
	"admin":      "/admin/api",
	"auth":       "/admin/api",
	"scoped":     "/admin/api",
	"workspaces": "/admin/api/workspaces",
	"shortUrls":  "/admin/api/short-urls",
	"domains":    "/admin/api/domains",
	"stats":      "/admin/api/stats",
	"users":      "/admin/api/users",
	"members":    "/admin/api/members",
	"violations": "/admin/api/violations",
	"roles":      "/admin/api/roles",
	"configs":    "/admin/api/configs",
	// v1.38
	"notificationChannels": "/admin/api/notification-channels",
	// v1.40 链接多标签
	"tags":      "/admin/api/tags",
	"auditLogs": "/admin/api/audit-logs",
	"apiKeys":   "/admin/api/api-keys",
	"webhooks":  "/admin/api/webhooks",
	// v1.20
	"reportSchedules": "/admin/api/report-schedules",
	"utmPresets":      "/admin/api/utm-presets",
	// v1.21
	"bioPages":    "/admin/api/bio-pages",
	"conversions": "/admin/api/conversions",
	"scim":        "/scim/v2",
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(dir, "backend", "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("could not find repository root")
}

func readVersion(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "frontend", "package.json"))
	if err != nil {
		return "0.0.0"
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(data, &pkg) != nil || pkg.Version == "" {
		return "0.0.0"
	}
	return pkg.Version
}

// normalizePath converts a Gin route ("/links/:id") to OpenAPI ("/links/{id}").
func normalizePath(path string) string {
	return paramRe.ReplaceAllString(path, "{$1}")
}

func errorResponses(codes ...string) map[string]any {
	res := okResp()
	for _, c := range codes {
		res[c] = map[string]any{"description": "Error response"}
	}
	return res
}

func formBody(props map[string]any, required []string) map[string]any {
	schema := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return map[string]any{
		"required": true,
		"content": map[string]any{
			"application/x-www-form-urlencoded": map[string]any{"schema": schema},
		},
	}
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

// phpOperations describes the PHP front-end endpoints that nginx routes to
// PHP-FPM. Field names match api.php / batch.php / do.php / report.php.
func phpOperations() map[string]map[string]any {
	apiPost := operation{
		Tags:        []string{"public", "php"},
		Summary:     "单条生成短链（匿名或已登录会员）",
		Description: "匿名建链返回一次性 claim_token（仅首次创建返回，用于会员中心认领）。已登录会员请求需带 CSRF token。",
		RequestBody: formBody(map[string]any{
			"url":          strProp("目标长网址（http/https）"),
			"custom":       strProp("自定义短码（1-3 段、每段 3-16 位小写字母、数字、连字符或下划线，如 promo/2026；首字符须为字母或数字，不能使用系统保留路径）"),
			"expire":       strProp("有效期天数：0/1/7/30/365"),
			"password":     strProp("访问密码（可选）"),
			"domain":       strProp("绑定域名 ID（仅登录会员生效）"),
			"start_at":     strProp("生效时间（YYYY-MM-DD HH:mm:ss，可选）"),
			"max_visits":   strProp("最大访问次数 1–1000000（可选，1 即一次性链接）"),
			"forward_path": boolProp("额外路径转发（可选，默认 false）：/<短码>/<额外路径> 追加到目标"),
			"format":       map[string]any{"type": "string", "enum": []string{"json", "txt"}},
			"csrf":         strProp("登录会员会话 CSRF token"),
		}, []string{"url"}),
		Responses: phpAPIResponses(),
	}
	batchPost := operation{
		Tags:        []string{"public", "php"},
		Summary:     "批量生成短链（需登录会员 + 邮箱已验证 + CSRF）",
		Description: "每行一条长网址，返回逐条结果数组；同会员重复 URL 复用同一短码。",
		RequestBody: formBody(map[string]any{
			"urls":     strProp("多行长网址文本（受 batch.max_urls 限制）"),
			"password": strProp("统一访问密码（可选）"),
			"domain":   strProp("绑定域名 ID（可选）"),
			"csrf":     strProp("会话 CSRF token（必填）"),
		}, []string{"urls", "csrf"}),
		Responses: map[string]any{
			"200": map[string]any{
				"description": "逐条结果数组",
				"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
					"type":  "array",
					"items": map[string]any{"$ref": "#/components/schemas/PHPBatchRow"},
				}}},
			},
			"400": map[string]any{"description": "请求非法或超限（result 10010/10011）", "content": errJSON()},
			"401": map[string]any{"description": "未登录 / 邮箱未验证", "content": errJSON()},
			"403": map[string]any{"description": "CSRF 校验失败", "content": errJSON()},
			"429": map[string]any{"description": "超出批量/频率上限", "content": errJSON()},
		},
	}
	doGet := operation{
		Tags:    []string{"public", "php"},
		Summary: "PHP 跳转路径（支持密码保护短链解锁）",
		Parameters: []parameter{
			{Name: "uid", In: "query", Required: true, Description: "1-3 段短码（每段 3-16 位，如 promo/2026）", Schema: map[string]any{"type": "string", "pattern": "^[a-z0-9][a-z0-9_-]{2,15}(/[a-z0-9][a-z0-9_-]{2,15}){0,2}$"}},
		},
		Responses: map[string]any{
			"200": map[string]any{"description": "密码保护短链返回解锁页（text/html）"},
			"302": map[string]any{"description": "跳转到目标地址（Location）", "headers": map[string]any{"Location": map[string]any{"schema": map[string]any{"type": "string"}}}},
			"403": map[string]any{"description": "短链尚未到生效时间"},
			"404": map[string]any{"description": "短链不存在"},
			"410": map[string]any{"description": "已过期 / 被停用 / 目标非法 / 达到访问次数上限"},
		},
	}
	reportPost := operation{
		Tags:        []string{"public", "php"},
		Summary:     "违法信息举报（写入违规审核队列）",
		Description: "按 IP 限流 10 次/小时；同 IP 对同一短码 24 小时内去重；成功进入管理台违规审核列表（source=report）。响应带 16 位查询编号 ticket（举报人凭它自查处理结果）。支持 Accept: application/json 返回 JSON，否则返回品牌化 HTML 结果页。",
		RequestBody: formBody(map[string]any{
			"target":  strProp("被举报短链地址或 3-16 位短码"),
			"reason":  map[string]any{"type": "string", "enum": []string{"赌博博彩", "色情低俗", "暴恐内容", "诈骗钓鱼", "木马病毒", "盗版侵权", "其他违法"}},
			"detail":  strProp("补充说明（≤500 字，可选）"),
			"contact": strProp("举报人联系方式（≤128 字，可选）"),
			"format":  map[string]any{"type": "string", "enum": []string{"json"}},
		}, []string{"target", "reason"}),
		Responses: errorResponses("400", "403", "404", "429"),
	}
	reportGet := operation{
		Tags:    []string{"public", "php"},
		Summary: "查询举报处理结果（凭查询编号）",
		Description: "凭提交举报时拿到的 16 位查询编号查询处理状态与结果（不区分大小写，可带连字符/空格）。" +
			"只返回处理结论与对外说明，绝不返回举报人 IP、联系方式、详细说明与内部审核备注。" +
			"格式非法与查不到统一返回 404，避免成为编号枚举探针。按 IP 限流 30 次/10 分钟；" +
			"交付 HTML 结果页（query 带 format=json 时返回 JSON）。",
		Parameters: []parameter{
			{Name: "ticket", In: "query", Required: true, Description: "16 位查询编号（[A-Z2-7]，不区分大小写）", Schema: map[string]any{"type": "string", "maxLength": 32}},
			{Name: "format", In: "query", Description: "返回 JSON（json 时以 application/json 返回）", Schema: map[string]any{"type": "string", "enum": []string{"json"}}},
		},
		Responses: errorResponses("404", "429"),
	}
	return map[string]map[string]any{
		"/api.php":    {"post": apiPost},
		"/batch.php":  {"post": batchPost},
		"/do.php":     {"get": doGet},
		"/report.php": {"post": reportPost, "get": reportGet},
	}
}

func errJSON() map[string]any {
	return map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}}
}

func okResp() map[string]any {
	return map[string]any{"200": map[string]any{"description": "OK"}}
}

// phpAPIResponses models api.php's JSON envelope (code/msg/result/short_url/state/claim_token).
func phpAPIResponses() map[string]any {
	jsonRef := map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/PHPShortUrlResult"}}}
	content := map[string]any{}
	for k, v := range jsonRef {
		content[k] = v
	}
	content["text/plain"] = map[string]any{"schema": map[string]any{"type": "string"}}
	return map[string]any{
		"200": map[string]any{"description": "生成成功（format=txt 时返回纯文本短链）", "content": content},
		"400": map[string]any{"description": "参数非法（URL / 自定义短码 / 有效期 / 密码）", "content": jsonRef},
		"401": map[string]any{"description": "站点开启「仅注册使用」且访客未登录", "content": jsonRef},
		"403": map[string]any{"description": "CSRF 校验失败 / 同源校验失败", "content": jsonRef},
		"409": map[string]any{"description": "自定义短码已被占用 / 命中违规规则", "content": jsonRef},
		"422": map[string]any{"description": "语义校验失败（如自定义短码格式）", "content": jsonRef},
		"429": map[string]any{"description": "超出频率/配额限制", "content": jsonRef},
	}
}

func ensurePathParams(op map[string]any, path string) {
	names := braceRe.FindAllStringSubmatch(path, -1)
	if len(names) == 0 {
		return
	}
	existing := map[string]bool{}
	var params []parameter
	if raw, ok := op["parameters"].([]parameter); ok {
		params = raw
		for _, p := range params {
			if p.In == "path" {
				existing[p.Name] = true
			}
		}
	} else if raw, ok := op["parameters"].([]any); ok {
		for _, item := range raw {
			if m, ok := item.(map[string]any); ok && m["in"] == "path" {
				if n, ok := m["name"].(string); ok {
					existing[n] = true
				}
			}
		}
	}
	for _, m := range names {
		if existing[m[1]] {
			continue
		}
		params = append(params, parameter{
			Name: m[1], In: "path", Required: true,
			Schema: map[string]any{"type": "string"},
		})
	}
	sort.Slice(params, func(i, j int) bool {
		if params[i].In != params[j].In {
			return params[i].In < params[j].In
		}
		return params[i].Name < params[j].Name
	})
	op["parameters"] = params
}

// specFromRouterFile builds the full document from router.go + the handler and
// model packages.
func specFromRouterFile(routerPath, version string) (map[string]any, error) {
	root := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(routerPath))))
	data, err := os.ReadFile(routerPath)
	if err != nil {
		return nil, err
	}
	return specFromRouterSource(root, string(data), version)
}

// specFromRouterSource is the shared core: parse the router source text and
// enrich it with the handler/model facts found under root.
func specFromRouterSource(root, src, version string) (map[string]any, error) {
	fset, file, err := parseRouterSource(src)
	if err != nil {
		return nil, err
	}
	idx, err := loadHandlerIndex(root)
	if err != nil {
		return nil, err
	}
	fieldTypes := handlerFieldToType(fset, file)
	routes := parseRoutes(fset, file)

	paths := map[string]map[string]any{}
	for _, rd := range routes {
		prefix, ok := groupPrefix[rd.group]
		if !ok {
			continue
		}
		full := normalizePath(prefix + rd.path)
		if _, exists := paths[full]; !exists {
			paths[full] = map[string]any{}
		}
		method := strings.ToLower(rd.method)
		op := buildOperation(rd, full, prefix, fieldTypes, idx)
		// P1-7: the unversioned /public/api/* aliases are deprecated in favour
		// of /public/api/v1/*. Mark them so generated docs/SDKs steer new
		// integrations to the versioned contract.
		if prefix == "/public/api" {
			op["deprecated"] = true
			if desc, _ := op["description"].(string); desc != "" {
				op["description"] = desc + "（旧版未版本化路径，已弃用：请改用 /public/api/v1 同名端点，响应带 Deprecation/Link 头提示迁移。）"
			} else {
				op["description"] = "旧版未版本化路径，已弃用：请改用 /public/api/v1 同名端点。"
			}
		}
		ensurePathParams(op, full)
		paths[full][method] = op
	}

	for path, methods := range phpOperations() {
		if _, exists := paths[path]; !exists {
			paths[path] = map[string]any{}
		}
		for method, op := range methods {
			opMap, ok := op.(operation)
			if !ok {
				continue
			}
			b, _ := json.Marshal(opMap)
			var generic map[string]any
			if json.Unmarshal(b, &generic) != nil {
				continue
			}
			ensurePathParams(generic, path)
			paths[path][method] = generic
		}
	}

	keys := make([]string, 0, len(paths))
	for k := range paths {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	ordered := map[string]any{}
	for _, k := range keys {
		ordered[k] = paths[k]
	}

	return map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":   "DWZ ShortURL API",
			"version": version,
			"description": "Go router paths (with request/query/response schemas derived from the handlers) " +
				"plus the PHP front-end endpoints. Public API-key endpoints are versioned under " +
				"/public/api/v1/* (canonical, X-DWZ-API-Version: v1); the unversioned /public/api/* aliases " +
				"are deprecated (Deprecation: true + Link rel=successor-version). " +
				"Field-level guide: api.html (Chinese) / api.en.html (English); machine-readable spec: openapi.json.",
		},
		"servers": []map[string]any{{"url": "/"}},
		"paths":   ordered,
		"components": map[string]any{
			"schemas": defaultSchemas(),
			"securitySchemes": map[string]any{
				"adminCookie": map[string]any{
					"type": "apiKey", "in": "cookie", "name": "dwz_admin_token",
					"description": "管理台会话（HttpOnly Cookie，登录后由服务端下发）；亦可用 Authorization: Bearer <access_token>",
				},
				"memberCookie": map[string]any{
					"type": "apiKey", "in": "cookie", "name": "dwz_member_token",
					"description": "会员中心会话（HttpOnly + SameSite=Lax Cookie，登录后由 member.php 下发，浏览器自动携带）",
				},
				"memberJWT": map[string]any{
					"type": "http", "scheme": "bearer", "bearerFormat": "JWT",
					"description": "会员 JWT（Authorization: Bearer，供非浏览器 API 客户端使用）",
				},
				"apiKey": map[string]any{
					"type": "apiKey", "in": "header", "name": "X-API-Key",
					"description": "对外 API 密钥（dwz_ 前缀）；也兼容 Authorization: Bearer <key>",
				},
				"scimBearer": map[string]any{
					"type": "http", "scheme": "bearer",
					"description": "SCIM 2.0 供应接口静态 Bearer Token（系统配置 security.scim_token）",
				},
				"gatewayBearer": map[string]any{
					"type": "http", "scheme": "bearer",
					"description": "本地告警网关令牌（由 jwt.member_secret 派生；后台「通知设置 → 告警网关接入」获取，仅用于 GET /admin/api/notification-channels/gateway-config）",
				},
			},
		},
	}, nil
}

// routeTag reproduces the tag scheme the committed openapi.json already uses
// (the URL prefix under /admin/api, or the group path otherwise) so adding
// schemas does not churn existing tags.
func routeTag(prefix string) string {
	if prefix == "/public/api/v1" {
		return "public/api"
	}
	tag := strings.TrimPrefix(strings.TrimPrefix(prefix, "/admin/api"), "/")
	if tag == "" {
		return "public"
	}
	return tag
}

// buildOperation turns one route declaration into an OpenAPI operation with
// tags, auth, request body, query params, response schema and error responses.
func buildOperation(rd routeDecl, full, prefix string, fieldTypes map[string]string, idx *handlerIndex) map[string]any {
	tag := routeTag(prefix)

	op := map[string]any{
		"tags":      []string{tag},
		"summary":   strings.ToUpper(rd.method) + " " + full,
		"responses": okResp(),
	}

	// auth: derived from the router group + the middleware chain
	security := []map[string][]string{}
	switch {
	case rd.group == "admin" || rd.group == "auth" ||
		prefix == "/admin/api/short-urls" || prefix == "/admin/api/domains" ||
		prefix == "/admin/api/stats" || prefix == "/admin/api/users" ||
		prefix == "/admin/api/members" || prefix == "/admin/api/violations" ||
		prefix == "/admin/api/roles" || prefix == "/admin/api/configs" ||
		prefix == "/admin/api/audit-logs" || prefix == "/admin/api/api-keys" ||
		prefix == "/admin/api/webhooks" || prefix == "/admin/api/report-schedules" ||
		prefix == "/admin/api/utm-presets" || prefix == "/admin/api/bio-pages" ||
		prefix == "/admin/api/conversions" || prefix == "/admin/api/notification-channels" ||
		prefix == "/admin/api/tags":
		// /admin/api/auth/* and /admin/api/domains/active are public by design
		// (the router registers them before the auth middleware).
		publicAdmin := strings.HasPrefix(full, "/admin/api/auth/") || full == "/admin/api/domains/active"
		if !publicAdmin && rd.group != "admin" {
			security = append(security, map[string][]string{"adminCookie": {}})
		} else if publicAdmin {
			security = append(security, map[string][]string{})
		}
	case prefix == "/scim/v2":
		security = append(security, map[string][]string{"scimBearer": {}})
	case prefix == "/public/api" || prefix == "/public/api/v1":
		if strings.HasPrefix(full, "/public/api/report-status") {
			security = append(security, map[string][]string{})
		} else {
			security = append(security, map[string][]string{"apiKey": {}})
		}
	case prefix == "/member/api":
		publicMember := strings.HasPrefix(full, "/member/api/auth/")
		if publicMember {
			security = append(security, map[string][]string{})
		} else {
			// OR: browser consoles use the HttpOnly cookie, API clients use Bearer.
			security = append(security,
				map[string][]string{"memberCookie": {}},
				map[string][]string{"memberJWT": {}},
			)
		}
	default:
		security = append(security, map[string][]string{})
	}
	if full == "/admin/api/notification-channels/gateway-config" {
		security = []map[string][]string{{"gatewayBearer": {}}}
	}
	op["security"] = security

	// permission / scope description
	authNote := ""
	if full == "/admin/api/notification-channels/gateway-config" {
		authNote = "需要本地告警网关令牌（Authorization: Bearer <token>，由 jwt.member_secret 派生）；令牌可在后台「通知设置 → 告警网关接入」或通过拥有 configs.update 权限的管理员调用 GET /admin/api/notification-channels/gateway-token 获取。"
	} else if rd.perm != "" {
		authNote = "需要权限点 `" + rd.perm + "`。"
	} else if rd.scope != "" {
		authNote = "需要 API 密钥持有 scope `" + rd.scope + "`。"
	} else if len(security) > 0 && len(security[0]) == 0 {
		authNote = "公开端点，无需鉴权。"
	} else if len(security) > 0 {
		for k := range security[0] {
			switch k {
			case "adminCookie":
				authNote = "需要管理员会话（Cookie dwz_admin_token 或 Bearer access_token）。"
			case "memberCookie", "memberJWT":
				authNote = "需要会员会话（Cookie dwz_member_token，或 Authorization: Bearer JWT）。"
			case "apiKey":
				authNote = "需要 API 密钥（X-API-Key 或 Bearer）。"
			case "scimBearer":
				authNote = "需要 SCIM Bearer Token（Authorization: Bearer <security.scim_token>），且需启用 SCIM 2.0 自动供应。"
			}
		}
	}

	// handler facts: request struct, query params, failure codes
	handlerFacts := lookupFacts(rd, fieldTypes, idx)
	description := authNote
	if handlerFacts != nil && handlerFacts.reqStruct != "" {
		if sc, ok := idx.structs[handlerFacts.reqStruct]; ok {
			body := jsonBody(sc)
			op["requestBody"] = body
			description = strings.TrimSpace(description + " 请求体：" + handlerFacts.reqStruct + "。")
		}
	}
	if handlerFacts != nil && len(handlerFacts.query) > 0 {
		var params []parameter
		names := make([]string, 0, len(handlerFacts.query))
		for n := range handlerFacts.query {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			params = append(params, parameter{
				Name: n, In: "query",
				Description: queryDocs[n],
				Schema:      queryParamSchema(n),
			})
		}
		op["parameters"] = params
	}
	if description != "" {
		op["description"] = description
	}

	// responses: 200 envelope + the failure codes the handler actually emits
	resp := okResp()
	if doc := responseDoc(rd, idx, full); doc != nil {
		resp["200"] = doc
	}
	if handlerFacts != nil {
		codes := map[string]bool{}
		for _, c := range handlerFacts.failures {
			codes[c] = true
		}
		if rd.scope != "" {
			codes["401"] = true
			codes["403"] = true
			codes["429"] = true
		}
		if sec, ok := security[0]["adminCookie"]; ok && sec != nil {
			codes["401"] = true
			codes["403"] = true
		}
		if _, ok := security[0]["memberCookie"]; ok {
			codes["401"] = true
			codes["429"] = true
		}
		if _, ok := security[0]["memberJWT"]; ok {
			codes["401"] = true
			codes["429"] = true
		}
		sorted := make([]string, 0, len(codes))
		for c := range codes {
			sorted = append(sorted, c)
		}
		sort.Strings(sorted)
		for _, c := range sorted {
			if c == "200" {
				continue
			}
			resp[c] = map[string]any{
				"description": errorDescription(c),
				"content":     errJSON(),
			}
		}
	}
	op["responses"] = resp
	return op
}

func errorDescription(code string) string {
	switch code {
	case "400":
		return "请求非法或参数校验失败（code 40000 / 42200）"
	case "401":
		return "未认证：缺少或无效的凭证（code 40100）"
	case "403":
		return "无权限：缺少权限点 / scope、来源校验失败（code 40300）"
	case "404":
		return "资源不存在（code 40400）"
	case "409":
		return "冲突：已存在同名资源 / 自定义短码被占用"
	case "422":
		return "语义校验失败（code 42200）"
	case "429":
		return "超出频率或配额限制（code 42900）"
	case "500":
		return "服务端错误（code 50000）"
	case "503":
		return "依赖不可用（DB / Redis）"
	}
	return "错误响应"
}

// jsonBody wraps a request struct as an application/json requestBody.
func jsonBody(sc *structSchema) map[string]any {
	return map[string]any{
		"required": true,
		"content": map[string]any{
			"application/json": map[string]any{"schema": sc.jsonSchema()},
		},
	}
}

// lookupFacts finds handler facts for a route by matching the handler variable
// (rd.handler's receiver field, e.g. "ShortUrl") to the Handlers struct field type
// ("ShortUrlHandler") and the method name.
func lookupFacts(rd routeDecl, fieldTypes map[string]string, idx *handlerIndex) *handlerFacts {
	if rd.handler == "" {
		return nil
	}
	parts := strings.SplitN(rd.handler, ".", 2)
	if len(parts) != 2 {
		return nil
	}
	field, method := parts[0], parts[1]
	// Handlers struct field (ShortUrl) → concrete type (ShortUrlHandler), which
	// is what the handler methods are indexed under.
	if typ, ok := fieldTypes[field]; ok {
		if f, ok := idx.byHandler[typ+"."+method]; ok {
			return f
		}
	}
	for _, key := range []string{field + "Handler." + method, field + "." + method} {
		if f, ok := idx.byHandler[key]; ok {
			return f
		}
	}
	return nil
}

// responseDoc describes what a successful call returns, using the model struct
// for the resource the handler operates on.
func responseDoc(rd routeDecl, idx *handlerIndex, full string) map[string]any {
	// paginated lists return the Paginated envelope
	if rd.method == "GET" && isListRoute(rd, full) {
		modelName := modelForRoute(full)
		item := map[string]any{"type": "object"}
		if modelName != "" {
			if sc, ok := idx.models[modelName]; ok {
				item = sc.jsonSchema()
			}
		}
		return map[string]any{
			"description": "分页列表",
			"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"code": map[string]any{"type": "integer", "description": "0 = 成功"},
					"msg":  map[string]any{"type": "string"},
					"data": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"list":     map[string]any{"type": "array", "items": item},
							"total":    map[string]any{"type": "integer"},
							"page":     map[string]any{"type": "integer"},
							"per_page": map[string]any{"type": "integer"},
						},
					},
				},
			}}},
		}
	}
	modelName := modelForRoute(full)
	if modelName != "" && rd.method != "DELETE" {
		if sc, ok := idx.models[modelName]; ok {
			data := map[string]any(sc.jsonSchema())
			switch {
			case isArrayResponse(rd, full):
				data = map[string]any{"type": "array", "items": data}
			case strings.Contains(full, "/security/sessions"):
				// member sessions are wrapped as {"sessions": [...]}
				data = map[string]any{"type": "object", "properties": map[string]any{
					"sessions": map[string]any{"type": "array", "items": data},
				}}
			}
			return map[string]any{
				"description": "成功（统一信封 code / msg / data）",
				"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"code": map[string]any{"type": "integer", "description": "0 = 成功"},
						"msg":  map[string]any{"type": "string"},
						"data": data,
					},
				}}},
			}
		}
	}
	if rd.method == "DELETE" {
		return map[string]any{"description": "删除成功（data 为 null）"}
	}
	return nil
}

// isArrayResponse reports whether a route's data payload is an array rather
// than an object (trend points, recent/top lists, sessions, permissions…).
func isArrayResponse(rd routeDecl, full string) bool {
	if rd.method != "GET" {
		return false
	}
	for _, suffix := range []string{"/stats/trend", "/stats/top", "/stats/recent", "/stats/countries",
		"/stats/provinces", "/stats/cities", "/analytics/provinces", "/analytics/cities",
		"/stats/referrer-types", "/roles/{id}/permissions", "/permissions", "/security/sessions", "/tags"} {
		if strings.HasSuffix(full, suffix) {
			return suffix != "/security/sessions"
		}
	}
	return false
}

// isListRoute reports whether a GET route returns a paginated collection.
func isListRoute(rd routeDecl, full string) bool {
	segments := tokenizePath(rd.path)
	return rd.method == "GET" && (len(segments) == 0 || rd.path == "")
}

// modelForRoute maps a URL to the model struct that describes its payload.
func modelForRoute(full string) string {
	switch {
	case strings.Contains(full, "/api/tags"):
		return "Tag"
	case strings.Contains(full, "/short-urls"):
		return "ShortUrl"
	case strings.Contains(full, "/domains"):
		return "Domain"
	case strings.Contains(full, "/users"):
		return "User"
	case strings.Contains(full, "/members"), strings.Contains(full, "/member/api/links"), strings.Contains(full, "/member/api/me"):
		return "Member"
	case strings.Contains(full, "/violations"):
		return "ViolationReview"
	case strings.Contains(full, "/roles"):
		return "Role"
	case strings.Contains(full, "/configs"):
		return "SystemConfig"
	case strings.Contains(full, "/audit-logs"):
		return "AuditLog"
	case strings.Contains(full, "/api-keys"):
		return "ApiKey"
	case strings.Contains(full, "/webhooks"):
		return "WebhookSub"
	case strings.Contains(full, "/monitor/backup"):
		return "BackupStatus"
	case strings.Contains(full, "/monitor/partitions"):
		return "PartitionStatus"
	case strings.Contains(full, "/monitor/update-check"):
		return "UpdateCheckResult"
	case strings.Contains(full, "/monitor/link-health"):
		return "LinkHealthSummary"
	case strings.Contains(full, "/monitor/mail"):
		return "MailDeliverySummary"
	case strings.Contains(full, "/monitor"):
		return "MonitorStatus"
	case strings.Contains(full, "/todo"):
		return "TodoSummary"
	case strings.HasSuffix(full, "/notifications"):
		return "NotificationSummary"
	case strings.HasSuffix(full, "/search"):
		return "SearchResult"
	case strings.Contains(full, "/stats/overview"):
		return "OverviewResult"
	case strings.Contains(full, "/stats/trend"), strings.Contains(full, "/stats/countries"), strings.Contains(full, "/stats/referrer-types"),
		strings.Contains(full, "/stats/provinces"), strings.Contains(full, "/stats/cities"),
		strings.Contains(full, "/analytics/provinces"), strings.Contains(full, "/analytics/cities"):
		return "TrendPoint"
	case strings.Contains(full, "/stats/share/"):
		return "SharedLinkStatsResult"
	case strings.Contains(full, "/stats/top"), strings.Contains(full, "/stats/recent"):
		return "ShortUrl"
	case strings.Contains(full, "/stats/link/"):
		return "LinkStatsResult"
	case strings.Contains(full, "/member/api/summary"):
		return "MemberSummary"
	case strings.Contains(full, "/member/api/overview"):
		return "MemberOverview"
	case strings.Contains(full, "/member/api/security/sessions"):
		return "MemberSession"
	case strings.Contains(full, "/roles/{id}/permissions"), strings.HasSuffix(full, "/permissions"):
		return "Permission"
	}
	return ""
}

// defaultSchemas are the envelopes and PHP payloads every endpoint shares.
func defaultSchemas() map[string]any {
	return map[string]any{
		"Error": map[string]any{
			"type":        "object",
			"description": "统一错误信封（Go 管理/会员/公开 API 与 PHP 入口共用同一形状）",
			"required":    []string{"code", "msg"},
			"properties": map[string]any{
				"code":   map[string]any{"type": "integer", "description": "业务码：0=成功，非 0 见 api.html「HTTP 状态码与业务错误码」"},
				"msg":    map[string]any{"type": "string", "description": "面向用户的错误说明（已脱敏）"},
				"data":   map[string]any{"type": "object", "description": "附加数据（仅少数场景，如 totp_required）"},
				"result": map[string]any{"type": "integer", "description": "PHP 入口的兼容结果码（1 成功 / 其它失败）"},
			},
		},
		"Paginated": map[string]any{
			"type":        "object",
			"description": "分页信封（pkg.Paginated）",
			"required":    []string{"list", "total", "page", "per_page"},
			"properties": map[string]any{
				"list":     map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
				"total":    map[string]any{"type": "integer"},
				"page":     map[string]any{"type": "integer"},
				"per_page": map[string]any{"type": "integer"},
			},
		},
		"PHPShortUrlResult": map[string]any{
			"type":        "object",
			"description": "api.php 的响应体",
			"required":    []string{"code", "msg", "result"},
			"properties": map[string]any{
				"code":        map[string]any{"type": "string", "description": "短码（成功时）或空串"},
				"msg":         map[string]any{"type": "string", "description": "短链地址或错误说明"},
				"result":      map[string]any{"type": "integer", "description": "1=成功，其它为业务错误码"},
				"short_url":   map[string]any{"type": "string", "description": "完整短链地址"},
				"state":       map[string]any{"type": "string", "enum": []string{"created", "existing"}, "description": "created=新建，existing=复用已有"},
				"claim_token": map[string]any{"type": "string", "description": "游客建链的一次性认领令牌（仅首次创建返回）"},
			},
		},
		"PHPBatchRow": map[string]any{
			"type":        "object",
			"description": "batch.php 逐条结果",
			"required":    []string{"url", "msg", "result"},
			"properties": map[string]any{
				"url":       map[string]any{"type": "string"},
				"code":      map[string]any{"type": "string", "nullable": true},
				"short_url": map[string]any{"type": "string"},
				"msg":       map[string]any{"type": "string"},
				"result":    map[string]any{"type": "integer"},
			},
		},
	}
}

// specFromSource keeps the string-based entry point used by the unit tests: it
// parses the router source text and enriches it with the handler / model facts
// from the repository it runs in (empty facts when unavailable, so a snippet
// still yields the paths themselves).
func specFromSource(src, version string) map[string]any {
	root, err := repoRoot()
	if err != nil {
		root = ""
	}
	spec, err := specFromRouterSource(root, src, version)
	if err != nil {
		return map[string]any{"openapi": "3.0.3", "paths": map[string]any{}}
	}
	return spec
}

func main() {
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	spec, err := specFromRouterFile(filepath.Join(root, "backend", "internal", "router", "router.go"), readVersion(root))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(spec); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
