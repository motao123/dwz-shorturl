package main

import "testing"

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
	spec := specFromRouter(src)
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
	} {
		if _, ok := paths[want]; !ok {
			t.Errorf("path %s not generated; got %v", want, paths)
		}
	}
	entry := paths["/admin/api/short-urls/{id}"].(map[string]any)
	if _, ok := entry["get"]; !ok {
		t.Error("GET operation missing")
	}
}
