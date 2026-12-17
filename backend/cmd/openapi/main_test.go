package main

import (
	"encoding/json"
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
