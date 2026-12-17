// Command openapi emits an OpenAPI 3.0 description of the HTTP surface:
//   - Go routes parsed from backend/internal/router/router.go (the same source
//     Gin uses, so admin/member/public API paths cannot drift)
//   - PHP front-end endpoints served by nginx (api.php / batch.php / do.php /
//     report.php), which live outside the Gin router and used to be documented
//     only in the hand-written api.html.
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
	Tags        []string       `json:"tags"`
	Summary     string         `json:"summary"`
	Description string         `json:"description,omitempty"`
	Parameters  []parameter    `json:"parameters,omitempty"`
	RequestBody map[string]any `json:"requestBody,omitempty"`
	Responses   map[string]any `json:"responses"`
}

type parameter struct {
	Name        string         `json:"name"`
	In          string         `json:"in"`
	Required    bool           `json:"required,omitempty"`
	Description string         `json:"description,omitempty"`
	Schema      map[string]any `json:"schema"`
}

var (
	routeRe = regexp.MustCompile(`(?m)^\s*(\w+)\.(GET|POST|PUT|PATCH|DELETE)\("([^"]+)"`)
	paramRe = regexp.MustCompile(`:([a-zA-Z_][a-zA-Z0-9_]*)`)
	braceRe = regexp.MustCompile(`\{([a-zA-Z_][a-zA-Z0-9_]*)\}`)
)

// groupPrefix maps router variable names to the group's URL prefix.
var groupPrefix = map[string]string{
	"engine":     "",
	"public":     "/public/api",
	"member":     "/member/api",
	"admin":      "/admin/api",
	"auth":       "/admin/api",
	"shortUrls":  "/admin/api/short-urls",
	"domains":    "/admin/api/domains",
	"stats":      "/admin/api/stats",
	"users":      "/admin/api/users",
	"members":    "/admin/api/members",
	"violations": "/admin/api/violations",
	"roles":      "/admin/api/roles",
	"configs":    "/admin/api/configs",
	"auditLogs":  "/admin/api/audit-logs",
	"apiKeys":    "/admin/api/api-keys",
	"webhooks":   "/admin/api/webhooks",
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

func okResp() map[string]any {
	return map[string]any{"200": map[string]any{"description": "OK"}}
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

// phpOperations describes the PHP front-end endpoints that nginx routes to
// PHP-FPM. Field names match api.php / batch.php / do.php / report.php.
func phpOperations() map[string]map[string]any {
	apiPost := operation{
		Tags:        []string{"public", "php"},
		Summary:     "单条生成短链（匿名或已登录会员）",
		Description: "匿名建链返回一次性 claim_token（仅首次创建返回，用于会员中心认领）。已登录会员请求需带 CSRF token。",
		RequestBody: formBody(map[string]any{
			"url":      strProp("目标长网址（http/https）"),
			"custom":   strProp("自定义短码（6-8 位 a-z 与 0-5）"),
			"expire":   strProp("有效期天数：0/1/7/30/365"),
			"password": strProp("访问密码（可选）"),
			"domain":   strProp("绑定域名 ID（仅登录会员生效）"),
			"format":   map[string]any{"type": "string", "enum": []string{"json", "txt"}},
			"csrf":     strProp("登录会员会话 CSRF token"),
		}, []string{"url"}),
		Responses: errorResponses("400", "403", "409", "422", "429"),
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
		Responses: okResp(),
	}
	doGet := operation{
		Tags:    []string{"public", "php"},
		Summary: "PHP 跳转路径（支持密码保护短链解锁）",
		Parameters: []parameter{
			{Name: "uid", In: "query", Required: true, Description: "6-8 位短码", Schema: map[string]any{"type": "string", "pattern": "^[a-z0-5]{6,8}$"}},
		},
		Responses: map[string]any{
			"200": map[string]any{"description": "密码保护短链返回解锁页"},
			"302": map[string]any{"description": "跳转到目标地址"},
			"404": map[string]any{"description": "短链不存在"},
			"410": map[string]any{"description": "短链已过期或被停用"},
		},
	}
	reportPost := operation{
		Tags:        []string{"public", "php"},
		Summary:     "违法信息举报（写入违规审核队列）",
		Description: "按 IP 限流 10 次/小时；同 IP 对同一短码 24 小时内去重；成功进入管理台违规审核列表（source=report）。响应带 16 位查询编号 ticket（举报人凭它自查处理结果）。支持 Accept: application/json 返回 JSON，否则返回品牌化 HTML 结果页。",
		RequestBody: formBody(map[string]any{
			"target":  strProp("被举报短链地址或 6-8 位短码"),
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

// ensurePathParams declares every {placeholder} in the path as a required
// string parameter, so the generated document passes basic OpenAPI validators.
func ensurePathParams(op map[string]any, path string) {
	names := braceRe.FindAllStringSubmatch(path, -1)
	if len(names) == 0 {
		return
	}
	existing := map[string]bool{}
	if params, ok := op["parameters"].([]parameter); ok {
		for _, p := range params {
			if p.In == "path" {
				existing[p.Name] = true
			}
		}
	} else if raw, ok := op["parameters"].([]any); ok {
		for _, item := range raw {
			if m, ok := item.(map[string]any); ok {
				if m["in"] == "path" {
					if n, ok := m["name"].(string); ok {
						existing[n] = true
					}
				}
			}
		}
	}
	var params []parameter
	if raw, ok := op["parameters"].([]parameter); ok {
		params = raw
	}
	for _, m := range names {
		name := m[1]
		if existing[name] {
			continue
		}
		params = append(params, parameter{
			Name: name, In: "path", Required: true,
			Schema: map[string]any{"type": "string"},
		})
	}
	op["parameters"] = params
}

func specFromSource(src, version string) map[string]any {
	paths := map[string]map[string]any{}
	for _, m := range routeRe.FindAllStringSubmatch(src, -1) {
		group, method, rawPath := m[1], strings.ToLower(m[2]), m[3]
		prefix, ok := groupPrefix[group]
		if !ok {
			continue
		}
		full := normalizePath(prefix + rawPath)
		if full == "" {
			continue
		}
		if _, exists := paths[full]; !exists {
			paths[full] = map[string]any{}
		}
		tag := strings.TrimPrefix(strings.TrimPrefix(prefix, "/admin/api"), "/")
		if tag == "" {
			tag = "public"
		}
		op := map[string]any{
			"tags":      []string{tag},
			"summary":   strings.ToUpper(method) + " " + full,
			"responses": okResp(),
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
			"title":       "DWZ ShortURL API",
			"version":     version,
			"description": "Go router paths + PHP front endpoints. Field-level guide: api.html; machine-readable spec: openapi.json.",
		},
		"servers": []map[string]any{{"url": "/"}},
		"paths":   ordered,
	}
}

func main() {
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	src, err := os.ReadFile(filepath.Join(root, "backend", "internal", "router", "router.go"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(specFromSource(string(src), readVersion(root))); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
