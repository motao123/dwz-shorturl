// Command openapi emits an OpenAPI 3.0 description of the HTTP API by reading
// the router source. The hand-maintained api.html used to drift from the actual
// routes; generating the path/method inventory from the same file Gin uses
// keeps the two in lockstep. Request/response schemas stay documented in api.html
// — this spec is the authoritative route inventory, not a full schema model.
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
	Tags      []string       `json:"tags"`
	Summary   string         `json:"summary"`
	Responses map[string]any `json:"responses"`
}

var (
	routeRe = regexp.MustCompile(`(?m)^\s*(\w+)\.(GET|POST|PUT|PATCH|DELETE)\("([^"]+)"`)
	paramRe = regexp.MustCompile(`:([a-zA-Z_][a-zA-Z0-9_]*)`)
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

// normalizePath converts a Gin route ("/links/:id") to OpenAPI ("/links/{id}").
func normalizePath(path string) string {
	return paramRe.ReplaceAllString(path, "{$1}")
}

func specFromRouter(src string) map[string]any {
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
		op := operation{
			Tags:      []string{strings.TrimPrefix(strings.TrimPrefix(prefix, "/admin/api"), "/")},
			Summary:   strings.ToUpper(method) + " " + full,
			Responses: map[string]any{"200": map[string]any{"description": "OK"}},
		}
		if op.Tags[0] == "" {
			op.Tags = []string{"public"}
		}
		paths[full][method] = op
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
			"version":     "1.0.0",
			"description": "Route inventory generated from backend/internal/router/router.go. Field-level docs: api.html.",
		},
		"paths": ordered,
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
	if err := enc.Encode(specFromRouter(string(src))); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
