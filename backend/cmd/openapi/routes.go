package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

// routeDecl is one Gin route registration as written in router.go.
type routeDecl struct {
	group   string // router variable (public / member / admin / shortUrls …)
	method  string // GET / POST / PUT / DELETE / PATCH
	path    string // raw path as in the source, may contain :params
	handler string // "ShortUrlHandler.Create" (receiver + method) when resolvable
	perm    string // RequirePermission("<resource>", "<action>") → "short_urls.read"
	scope   string // ScopeApiKey(middleware.ScopeShortURLsCreate) → "short_urls.create"
}

var httpMethods = map[string]bool{"GET": true, "POST": true, "PUT": true, "DELETE": true, "PATCH": true}

// scopeToPermission maps API-key scope constant names to permission strings.
// middleware.ScopeShortURLsCreate means "short_urls.create" — this is the same
// mapping the scope middleware enforces (see internal/middleware/apikey_scope.go).
func scopeToPermission(scope string) string {
	switch scope {
	case "ShortURLsCreate":
		return "short_urls.create"
	case "ShortURLsBatch":
		return "short_urls.batch"
	case "ShortURLsRead":
		return "short_urls.read"
	case "ShortURLsUpdate":
		return "short_urls.update"
	case "ShortURLsDelete":
		return "short_urls.delete"
	}
	return ""
}

// parseRoutes walks router.go's AST so multi-line registrations and
// middleware chains are all captured (the old line-based regexp silently
// dropped every collection route written as `group.GET("", …)`, because the
// path literal was empty and did not match `[^"]+`).
func parseRoutes(fset *token.FileSet, file *ast.File) []routeDecl {
	var out []routeDecl
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		groupIdent, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		method := sel.Sel.Name
		if !httpMethods[method] {
			return true
		}
		if _, known := groupPrefix[groupIdent.Name]; !known {
			return true
		}
		if len(call.Args) == 0 {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		path, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		rd := routeDecl{group: groupIdent.Name, method: method, path: path}
		for _, arg := range call.Args[1:] {
			collectRouteMeta(arg, &rd)
		}
		out = append(out, rd)
		return true
	})
	return out
}

// collectRouteMeta pulls the permission/scope/handler out of one middleware or
// handler argument, descending into nested calls (`middleware.RequireApiKey(...)`).
func collectRouteMeta(e ast.Expr, rd *routeDecl) {
	// handler passed directly: h.ShortUrl.CreatePublic
	if sel, ok := e.(*ast.SelectorExpr); ok {
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "h" {
			// h.ShortUrl is itself a SelectorExpr → h.X.Y
		}
		if inner, ok := sel.X.(*ast.SelectorExpr); ok {
			if id, ok := inner.X.(*ast.Ident); ok && id.Name == "h" {
				rd.handler = inner.Sel.Name + "." + sel.Sel.Name
			}
		}
		return
	}
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return
	}
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		name := fn.Sel.Name
		if name == "RequirePermission" && len(call.Args) == 2 {
			res := stringLit(call.Args[0])
			act := stringLit(call.Args[1])
			if res != "" && act != "" {
				rd.perm = res + "." + act
			}
			return
		}
		if name == "ScopeApiKey" && len(call.Args) == 1 {
			// middleware.ScopeShortURLsCreate is a plain selector, not a call
			if sel, ok := call.Args[0].(*ast.SelectorExpr); ok {
				rd.scope = scopeToPermission(strings.TrimPrefix(sel.Sel.Name, "Scope"))
			}
			return
		}
		// h.ShortUrl.Create / h.MemberApi.ListLinks
		if inner, ok := fn.X.(*ast.SelectorExpr); ok {
			if id, ok := inner.X.(*ast.Ident); ok && id.Name == "h" {
				rd.handler = inner.Sel.Name + "." + name
			}
		}
	}
	for _, arg := range call.Args {
		collectRouteMeta(arg, rd)
	}
}

func stringLit(e ast.Expr) string {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return ""
	}
	return s
}

// handlerFieldToType maps the Handlers struct field name to its concrete type,
// parsed from the `Handler <field>` declarations in router.go.
func handlerFieldToType(fset *token.FileSet, file *ast.File) map[string]string {
	out := map[string]string{}
	ast.Inspect(file, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok || ts.Name.Name != "Handlers" {
			return true
		}
		st, ok := ts.Type.(*ast.StructType)
		if !ok {
			return true
		}
		for _, f := range st.Fields.List {
			t := f.Type
			if star, ok := t.(*ast.StarExpr); ok {
				t = star.X
			}
			if sel, ok := t.(*ast.SelectorExpr); ok && len(f.Names) == 1 {
				out[f.Names[0].Name] = sel.Sel.Name
			}
		}
		return true
	})
	return out
}

// tokenizePath splits a route path into segments, trimming leading/trailing /.
func tokenizePath(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

func parseRouterFile(path string) (*token.FileSet, *ast.File, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	return fset, f, err
}

// parseRouterSource parses a router source snippet. Test snippets are bare
// route statements without a package or function body, so they are wrapped in
// one; the same AST walk then sees the same call expressions.
func parseRouterSource(src string) (*token.FileSet, *ast.File, error) {
	if !strings.Contains(src, "package ") {
		src = "package router\nfunc routes() {\n" + src + "\n}\n"
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "router.go", src, parser.ParseComments)
	return fset, f, err
}
