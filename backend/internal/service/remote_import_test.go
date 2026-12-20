package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func shlinkPage(items int, prefix string) string {
	rows := make([]map[string]interface{}, 0, items)
	for i := 0; i < items; i++ {
		rows = append(rows, map[string]interface{}{
			"shortCode": fmt.Sprintf("%s%04d", prefix, i),
			"longUrl":   fmt.Sprintf("https://example.com/%s/%d", prefix, i),
			"title":     fmt.Sprintf("Link %s %d", prefix, i),
		})
	}
	body, _ := json.Marshal(map[string]interface{}{
		"shortUrls": map[string]interface{}{"data": rows, "pagination": map[string]interface{}{"currentPage": 1, "pagesCount": 1}},
	})
	return string(body)
}

func TestFetchRemoteImportShlinkPaginatesAndAuthenticates(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("X-Api-Key") != "secret-key" {
			t.Errorf("missing X-Api-Key header: %q", r.Header.Get("X-Api-Key"))
		}
		if !strings.HasPrefix(r.URL.Path, "/rest/v3/short-urls") {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.URL.Query().Get("page") == "1" {
			fmt.Fprint(w, shlinkPage(remoteImportPageSize, "a"))
			return
		}
		fmt.Fprint(w, shlinkPage(2, "b"))
	}))
	defer srv.Close()

	res, err := fetchRemoteImport(context.Background(), srv.Client(), "shlink", srv.URL, "secret-key", 0)
	if err != nil {
		t.Fatalf("fetch failed: %v", err)
	}
	if requests != 2 {
		t.Fatalf("expected 2 page requests, got %d", requests)
	}
	if len(res.Items) != remoteImportPageSize+2 || res.Pages != 2 || res.Truncated {
		t.Fatalf("unexpected result len=%d pages=%d truncated=%v", len(res.Items), res.Pages, res.Truncated)
	}
	if res.Items[0].URL != "https://example.com/a/0" || res.Items[0].Title != "Link a 0" {
		t.Fatalf("unexpected first item: %+v", res.Items[0])
	}
	// A valid DWZ short code is preserved as the custom code; invalid slugs are
	// dropped by the shared row parser (falls back to an auto-generated code).
	custom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"shortUrls":{"data":[{"shortCode":"abcabc","longUrl":"https://example.com/custom","title":"C"}]}}`)
	}))
	defer custom.Close()
	res, err = fetchRemoteImport(context.Background(), custom.Client(), "shlink", custom.URL, "k", 0)
	if err != nil || len(res.Items) != 1 || res.Items[0].Custom != "abcabc" {
		t.Fatalf("custom code not preserved: err=%v items=%+v", err, res)
	}
}

func TestFetchRemoteImportKuttAndBitly(t *testing.T) {
	var gotKuttKey, gotBitlyAuth string
	shlink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKuttKey = r.Header.Get("X-API-Key")
		fmt.Fprint(w, `{"data":[{"target":"https://example.com/kutt-1","customurl":"kutt01","description":"Kutt link"}]}`)
	}))
	defer shlink.Close()
	res, err := fetchRemoteImport(context.Background(), shlink.Client(), "kutt", shlink.URL+"/", "kutt-key", 0)
	if err != nil || len(res.Items) != 1 || res.Items[0].Custom != "kutt01" || gotKuttKey != "kutt-key" {
		t.Fatalf("kutt fetch err=%v res=%+v key=%q", err, res, gotKuttKey)
	}

	bitly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBitlyAuth = r.Header.Get("Authorization")
		if !strings.HasPrefix(r.URL.Path, "/v4/bitlinks") {
			t.Errorf("unexpected bitly path %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"data":[{"id":"bit.ly/3abc","link":"https://bit.ly/3abc","long_url":"https://example.com/bitly-1","title":"Bitly link"}],"pagination":{"next":"x"}}`)
	}))
	defer bitly.Close()
	res, err = fetchRemoteImport(context.Background(), bitly.Client(), "bitly", bitly.URL, "tok", 0)
	if err != nil || len(res.Items) != 1 || res.Items[0].URL != "https://example.com/bitly-1" || gotBitlyAuth != "Bearer tok" {
		t.Fatalf("bitly fetch err=%v res=%+v auth=%q", err, res, gotBitlyAuth)
	}
}

func TestFetchRemoteImportTruncatesAtCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, shlinkPage(remoteImportPageSize, "c"))
	}))
	defer srv.Close()
	res, err := fetchRemoteImport(context.Background(), srv.Client(), "shlink", srv.URL, "k", 120)
	if err != nil {
		t.Fatalf("fetch failed: %v", err)
	}
	if len(res.Items) != 120 || !res.Truncated {
		t.Fatalf("expected 120 items truncated, got %d truncated=%v", len(res.Items), res.Truncated)
	}
}

func TestFetchRemoteImportBoundsErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusUnauthorized)
	}))
	defer srv.Close()
	if _, err := fetchRemoteImport(context.Background(), srv.Client(), "shlink", srv.URL, "bad", 0); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected upstream 401 error, got %v", err)
	}
	if _, err := NormalizeRemoteSource("yourls"); !errors.Is(err, ErrRemoteSourceUnsupported) {
		t.Fatalf("yourls should be unsupported for remote import, got %v", err)
	}
	if _, err := FetchRemoteImport(context.Background(), "shlink", "http://127.0.0.1:1", "k", 0); err == nil {
		t.Fatalf("loopback base_url must be rejected by SSRF validation")
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"unexpected": true}`)
	}))
	defer bad.Close()
	if _, err := fetchRemoteImport(context.Background(), bad.Client(), "shlink", bad.URL, "k", 0); err == nil {
		t.Fatalf("unrecognized payload should error")
	}
}
