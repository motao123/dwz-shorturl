package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// handlerIndex is what the generator mines out of backend/internal/handler:
// request structs (json tags + binding rules), the query parameters each
// handler reads, the HTTP failures it can emit, and the response model structs.
type handlerIndex struct {
	structs map[string]*structSchema // struct name → fields
	// byHandler maps "ShortUrlHandler.Create" (receiver + method) to the request
	// struct name, the query params it reads and the failure codes it can return.
	byHandler map[string]*handlerFacts
	models    map[string]*structSchema // model structs used in responses
	// helperQuery holds the query params read by package-level helpers
	// (e.g. parseShortUrlFilters) so delegating handlers inherit them.
	helperQuery map[string]map[string]bool
}

type structSchema struct {
	name   string
	fields []schemaField
}

type schemaField struct {
	name     string // json field name
	typ      string // go type as written
	required bool
	rules    []string
	comment  string
}

type handlerFacts struct {
	reqStruct string
	query     map[string]bool
	failures  []string
}

var (
	bindingRe = regexp.MustCompile(`binding:"([^"]*)"`)
	httpState = map[string]string{
		"StatusBadRequest":          "400",
		"StatusUnauthorized":        "401",
		"StatusForbidden":           "403",
		"StatusNotFound":            "404",
		"StatusConflict":            "409",
		"StatusUnprocessableEntity": "422",
		"StatusTooManyRequests":     "429",
		"StatusInternalServerError": "500",
		"StatusServiceUnavailable":  "503",
	}
)

func loadHandlerIndex(root string) (*handlerIndex, error) {
	idx := &handlerIndex{
		structs:     map[string]*structSchema{},
		models:      map[string]*structSchema{},
		byHandler:   map[string]*handlerFacts{},
		helperQuery: map[string]map[string]bool{},
	}
	handlerDir := filepath.Join(root, "backend", "internal", "handler")
	entries, err := os.ReadDir(handlerDir)
	if err != nil {
		return idx, err
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(handlerDir, e.Name()), nil, parser.ParseComments)
		if err != nil {
			return idx, err
		}
		idx.indexFile(file)
	}
	// response structs live in model/ and service/ (monitor, backup, stats…)
	for _, dir := range []string{"model", "service", "pkg"} {
		idx.indexStructDir(filepath.Join(root, "backend", "internal", dir), fset)
	}
	return idx, nil
}

// indexStructDir collects every json-tagged struct of a package as a possible
// response schema. Models and service DTOs share the map; the route → model
// mapping picks the right one.
func (idx *handlerIndex) indexStructDir(dir string, fset *token.FileSet) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.ParseComments)
		if err != nil {
			continue
		}
		for _, d := range file.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				if st, ok := ts.Type.(*ast.StructType); ok {
					if sc := buildStruct(ts.Name.Name, st, ts.Doc); sc != nil {
						if _, exists := idx.models[ts.Name.Name]; !exists {
							idx.models[ts.Name.Name] = sc
						}
					}
				}
			}
		}
	}
}

func (idx *handlerIndex) indexFile(file *ast.File) {
	// struct declarations
	for _, d := range file.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				continue
			}
			doc := ts.Doc
			if doc == nil {
				doc = gd.Doc
			}
			if sc := buildStruct(ts.Name.Name, st, doc); sc != nil && len(sc.fields) > 0 {
				idx.structs[ts.Name.Name] = sc
			}
		}
	}
	// package-level helpers that read query params (e.g. parseShortUrlFilters)
	// are indexed by function name so handlers delegating to them inherit them.
	for _, d := range file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv != nil || fd.Body == nil {
			continue
		}
		q := map[string]bool{}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Name != "c" {
				return true
			}
			if sel.Sel.Name == "Query" || sel.Sel.Name == "DefaultQuery" || sel.Sel.Name == "QueryArray" {
				if len(call.Args) > 0 {
					if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if name, err := strconv.Unquote(lit.Value); err == nil {
							q[name] = true
						}
					}
				}
			}
			return true
		})
		if len(q) > 0 {
			idx.helperQuery[fd.Name.Name] = q
		}
	}
	// handler methods
	for _, d := range file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 || fd.Body == nil {
			continue
		}
		recv := receiverName(fd.Recv.List[0].Type)
		if recv == "" {
			continue
		}
		facts := &handlerFacts{query: map[string]bool{}}
		// `var req SomeStruct` / `c.ShouldBindQuery(&req)` style request binding
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.ValueSpec:
				if v.Type != nil {
					if id, ok := v.Type.(*ast.Ident); ok && len(v.Names) == 1 && v.Names[0].Name == "req" {
						facts.reqStruct = id.Name
					}
				}
			case *ast.CallExpr:
				if sel, ok := v.Fun.(*ast.SelectorExpr); ok {
					switch x := sel.X.(type) {
					case *ast.Ident:
						if x.Name == "c" {
							switch sel.Sel.Name {
							case "Query", "DefaultQuery", "QueryArray":
								if len(v.Args) > 0 {
									if lit, ok := v.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
										if name, err := strconv.Unquote(lit.Value); err == nil {
											facts.query[name] = true
										}
									}
								}
							}
						} else if x.Name == "pkg" {
							switch sel.Sel.Name {
							case "Fail", "FailWithData", "FailWithError":
								if len(v.Args) >= 2 {
									if s, ok := httpStatusArg(v.Args[1]); ok {
										facts.failures = append(facts.failures, s)
									}
								}
							case "ParsePagination":
								facts.query["page"] = true
								facts.query["per_page"] = true
							}
						}
					}
				}
			}
			return true
		})
		// inherit query params of any package-level helper the handler calls
		// (e.g. parseShortUrlFilters used by both List and Export)
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if id, ok := call.Fun.(*ast.Ident); ok {
					if q, ok := idx.helperQuery[id.Name]; ok {
						for k := range q {
							facts.query[k] = true
						}
					}
				}
			}
			return true
		})
		idx.byHandler[recv+"."+fd.Name.Name] = facts
	}
}

func httpStatusArg(expr ast.Expr) (string, bool) {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	if id, ok := sel.X.(*ast.Ident); ok && id.Name == "http" {
		if code, ok := httpState[sel.Sel.Name]; ok {
			return code, true
		}
	}
	return "", false
}

func receiverName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return receiverName(t.X)
	case *ast.Ident:
		return t.Name
	}
	return ""
}

func buildStruct(name string, st *ast.StructType, doc *ast.CommentGroup) *structSchema {
	if st.Fields == nil {
		return nil
	}
	sc := &structSchema{name: name}
	for _, f := range st.Fields.List {
		if len(f.Names) == 0 || f.Tag == nil {
			continue
		}
		tag, err := strconv.Unquote(f.Tag.Value)
		if err != nil {
			continue
		}
		jsonTag := reflect.StructTag(tag).Get("json")
		if jsonTag == "" {
			continue
		}
		parts := strings.Split(jsonTag, ",")
		fieldName := parts[0]
		if fieldName == "" || fieldName == "-" {
			continue
		}
		sf := schemaField{
			name:    fieldName,
			typ:     typeName(f.Type),
			comment: commentText(f.Doc),
		}
		if doc, ok := fieldDocs[fieldName]; ok {
			sf.comment = doc
		}
		if m := bindingRe.FindStringSubmatch(tag); len(m) == 2 {
			for _, rule := range strings.Split(m[1], ",") {
				rule = strings.TrimSpace(rule)
				if rule == "" {
					continue
				}
				if rule == "required" {
					sf.required = true
					continue
				}
				sf.rules = append(sf.rules, rule)
			}
		}
		// pointer fields are optional by definition
		sc.fields = append(sc.fields, sf)
	}
	if len(sc.fields) == 0 {
		return nil
	}
	return sc
}

func typeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return "*" + typeName(t.X)
	case *ast.ArrayType:
		if t.Len == nil {
			return "[]" + typeName(t.Elt)
		}
		return "[" + exprString(t.Len) + "]" + typeName(t.Elt)
	case *ast.SelectorExpr:
		return typeName(t.X) + "." + t.Sel.Name
	case *ast.BasicLit:
		return t.Value
	case *ast.MapType:
		return "map[" + typeName(t.Key) + "]" + typeName(t.Value)
	}
	return ""
}

func exprString(e ast.Expr) string {
	if lit, ok := e.(*ast.BasicLit); ok {
		return lit.Value
	}
	return typeName(e)
}

func commentText(cg *ast.CommentGroup) string {
	if cg == nil {
		return ""
	}
	var parts []string
	for _, c := range cg.List {
		line := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
		line = strings.TrimSpace(strings.TrimPrefix(line, "/*"))
		line = strings.TrimSpace(strings.TrimSuffix(line, "*/"))
		if line == "" {
			continue
		}
		parts = append(parts, line)
	}
	return strings.Join(parts, " ")
}

// jsonSchema converts a structSchema into an OpenAPI object schema.
func (sc *structSchema) jsonSchema() map[string]any {
	props := map[string]any{}
	var required []string
	// 稳定输出：properties 是 map，SortKeys 只在编码时生效，这里按名排序补 required
	fields := append([]schemaField(nil), sc.fields...)
	sort.Slice(fields, func(i, j int) bool { return fields[i].name < fields[j].name })
	for _, f := range fields {
		prop := fieldProp(f)
		props[f.name] = prop
		if f.required {
			required = append(required, f.name)
		}
	}
	schema := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		sort.Strings(required)
		schema["required"] = required
	}
	return schema
}

func fieldProp(f schemaField) map[string]any {
	prop := map[string]any{}
	typ := strings.TrimPrefix(f.typ, "*")
	switch {
	case typ == "string":
		prop["type"] = "string"
	case typ == "bool":
		prop["type"] = "boolean"
	case typ == "int" || typ == "int8" || typ == "int16" || typ == "int32" || typ == "int64" ||
		typ == "uint" || typ == "uint8" || typ == "uint16" || typ == "uint32" || typ == "uint64":
		prop["type"] = "integer"
	case typ == "float32" || typ == "float64":
		prop["type"] = "number"
	case strings.HasPrefix(typ, "[]"):
		prop["type"] = "array"
		prop["items"] = scalarSchema(strings.TrimPrefix(typ, "[]"))
	case strings.HasPrefix(typ, "map["):
		prop["type"] = "object"
	case typ == "time.Time":
		prop["type"] = "string"
		prop["format"] = "date-time"
	case strings.HasPrefix(typ, "gorm."):
		// gorm.DeletedAt / gorm.Model carry nullable timestamps
		prop["type"] = "string"
		prop["format"] = "date-time"
	default:
		prop["type"] = "object"
	}
	if strings.HasPrefix(f.typ, "*") {
		prop["nullable"] = true
	}
	desc := f.comment
	for _, rule := range f.rules {
		switch {
		case strings.HasPrefix(rule, "min="):
			if prop["type"] == "integer" {
				prop["minimum"] = atoiOr(rule[4:], nil)
			} else {
				prop["minLength"] = atoiOr(rule[4:], nil)
			}
		case strings.HasPrefix(rule, "max="):
			if prop["type"] == "integer" {
				prop["maximum"] = atoiOr(rule[4:], nil)
			} else {
				prop["maxLength"] = atoiOr(rule[4:], nil)
			}
		case rule == "email":
			prop["format"] = "email"
		case rule == "url":
			prop["format"] = "uri"
		case strings.HasPrefix(rule, "oneof="):
			vals := strings.Fields(rule[6:])
			prop["enum"] = vals
		}
	}
	if desc != "" {
		prop["description"] = desc
	}
	return prop
}

func scalarSchema(typ string) map[string]any {
	switch typ {
	case "string":
		return map[string]any{"type": "string"}
	case "bool":
		return map[string]any{"type": "boolean"}
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64":
		return map[string]any{"type": "integer"}
	case "float32", "float64":
		return map[string]any{"type": "number"}
	}
	return map[string]any{"type": "object"}
}

func atoiOr(s string, fallback any) any {
	if v, err := strconv.Atoi(s); err == nil {
		return v
	}
	return fallback
}

// queryParamSchemas declares the query parameters each endpoint accepts, from
// the handler's c.Query/DefaultQuery calls. Names are typed by convention
// (page/per_page/ids → integer, *_from/*_to → date, flag-ish → boolean).
func queryParamSchema(name string) map[string]any {
	switch name {
	case "page", "per_page", "limit", "months", "status", "reviewed", "category_id",
		"domain_id", "created_by", "member_id", "user_id", "webhook_id", "days":
		return map[string]any{"type": "integer"}
	case "include_deleted", "dry_run":
		return map[string]any{"type": "boolean"}
	case "date_from", "date_to":
		return map[string]any{"type": "string", "format": "date"}
	case "tag_ids":
		return map[string]any{"type": "string", "description": "标签 ID 列表（逗号分隔，需同时包含全部标签）"}
	case "granularity":
		return map[string]any{"type": "string", "enum": []string{"hour", "day", "month"}}
	case "format":
		return map[string]any{"type": "string", "enum": []string{"json", "csv"}}
	}
	return map[string]any{"type": "string"}
}

// fieldDocs supplies Chinese descriptions for fields whose Go comment is absent
// or English-only, so the schema stays readable in api.html's language.
var fieldDocs = map[string]string{
	"url":            "目标长网址（http/https）",
	"long_url":       "目标长网址",
	"custom":         "自定义短码（1-3 段、每段 3-16 位小写字母、数字、连字符或下划线，如 promo/2026；首字符须为字母或数字，不能使用系统保留路径）",
	"forward_path":   "额外路径转发（v1.28）：开启后 /<短码>/<额外路径> 会把额外路径追加到跳转目标",
	"expire_days":    "有效期天数（0 = 永久有效）",
	"domain_id":      "绑定域名 ID（可选）",
	"password":       "访问密码（可选）",
	"start_at":       "生效时间（YYYY-MM-DD HH:MM:SS；空 = 立即生效）",
	"max_visits":     "最大访问次数（1 = 一次性链接；不传 = 不限）",
	"title":          "标题 / 备注",
	"group_name":     "会员端分组名",
	"ids":            "目标记录 ID 数组",
	"username":       "用户名",
	"email":          "邮箱地址",
	"status":         "状态：1=启用 / 正常，0=禁用",
	"keyword":        "搜索关键字",
	"role_ids":       "角色 ID 数组",
	"note":           "内部备注（永不对外展示）",
	"result":         "处理结果：removed / dismissed / need_info",
	"notify":         "是否向举报人发送结果通知邮件",
	"name":           "名称",
	"permissions":    "权限点数组（JSON 字符串）",
	"allowed_ips":    "IP 白名单（逗号分隔，支持 CIDR）",
	"rate_limit":     "每小时请求上限",
	"expires_at":     "到期时间（RFC3339，空 = 永不过期）",
	"configs":        "待更新的配置项数组",
	"size":           "二维码边长（128–1024，默认 320）",
	"margin":         "二维码静区宽度（0–10，默认 2）",
	"foreground":     "前景色 #RRGGBB",
	"background":     "背景色 #RRGGBB（不得与前景色相同）",
	"level":          "纠错级别 L/M/Q/H",
	"logo":           "中心 Logo（PNG/JPEG/GIF，data URL 或裸 base64，≤256KB）",
	"code":           "6 位动态验证码 / 恢复码",
	"secret":         "TOTP 密钥（provision 返回）",
	"tag_ids":        "标签 ID 数组（v1.40）：创建时附加、编辑时替换；编辑时省略=不修改，空数组=清空",
	"add_tag_ids":    "批量添加的标签 ID 数组（v1.40；与 remove_tag_ids 不能有交集）",
	"remove_tag_ids": "批量移除的标签 ID 数组（v1.40）",
	"color":          "标签颜色键（v1.40，CSP 安全调色板）：空 / blue / green / orange / red / purple / cyan / pink / gray",
}

var queryDocs = map[string]string{
	"page":            "页码，从 1 开始（默认 1）",
	"per_page":        "每页条数（默认 20，上限 100）",
	"keyword":         "关键字模糊搜索",
	"status":          "状态过滤（语义随资源而定）",
	"date_from":       "起始日期 YYYY-MM-DD",
	"date_to":         "结束日期 YYYY-MM-DD",
	"sort":            "排序字段",
	"order":           "排序方向 asc/desc",
	"granularity":     "聚合粒度：hour / day / month",
	"days":            "统计窗口天数",
	"limit":           "返回条数上限",
	"token":           "查询编号（举报处理结果查询）",
	"months":          "补齐分区的月数（0 = 使用后端默认 2 个月）",
	"dry_run":         "true 时只返回将创建的月份，不执行 DDL",
	"include_deleted": "1 时包含回收站（软删除）中的记录",
	"keyword_links":   "会员短链关键字",
	"group":           "会员短链分组名",
	"tag_ids":         "按标签筛选的标签 ID（逗号分隔；多个标签为 AND 关系）",
}
