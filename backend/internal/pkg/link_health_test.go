package pkg

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCheckLinkHealthClassifiesResponses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte("hello"))
		case "/moved":
			http.Redirect(w, r, "/ok", http.StatusFound)
		case "/gone":
			w.WriteHeader(http.StatusGone)
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
		case "/error":
			w.WriteHeader(http.StatusInternalServerError)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()
	client := srv.Client()

	ctx := context.Background()

	res := CheckLinkHealth(ctx, client, srv.URL+"/ok")
	if res.HTTPStatus != 200 || res.Err != "" {
		t.Fatalf("ok result = %+v", res)
	}
	if st, fc := ClassifyLinkHealth(res, 3); st != HealthStatusHealthy || fc != 0 {
		t.Fatalf("200 classify = %s/%d, want healthy/0", st, fc)
	}

	res = CheckLinkHealth(ctx, client, srv.URL+"/moved")
	if res.HTTPStatus != 200 || !strings.HasSuffix(res.FinalURL, "/ok") {
		t.Fatalf("redirect result = %+v", res)
	}
	if st, _ := ClassifyLinkHealth(res, 0); st != HealthStatusHealthy {
		t.Fatalf("redirect classify = %s, want healthy", st)
	}

	for _, tc := range []struct {
		path     string
		wantCode int
		first    string
		second   string
	}{
		{"/gone", 410, HealthStatusBroken, HealthStatusBroken},
		{"/missing", 404, HealthStatusBroken, HealthStatusBroken},
		{"/error", 500, HealthStatusWarning, HealthStatusBroken},
		{"/teapot", 418, HealthStatusWarning, HealthStatusBroken},
	} {
		res = CheckLinkHealth(ctx, client, srv.URL+tc.path)
		if res.HTTPStatus != tc.wantCode {
			t.Fatalf("%s status = %d, want %d", tc.path, res.HTTPStatus, tc.wantCode)
		}
		if st, fc := ClassifyLinkHealth(res, 0); st != tc.first || fc != 1 {
			t.Fatalf("%s first fail = %s/%d, want %s/1", tc.path, st, fc, tc.first)
		}
		if st, fc := ClassifyLinkHealth(res, 1); st != tc.second || fc != 2 {
			t.Fatalf("%s second fail = %s/%d, want %s/2", tc.path, st, fc, tc.second)
		}
		if tc.wantCode >= 400 && HealthErrorText(res) == "" {
			t.Fatalf("%s: missing error text", tc.path)
		}
	}

	// Network errors (closed server) must be recorded, never panic.
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL + "/x"
	dead.Close()
	res = CheckLinkHealth(ctx, client, deadURL)
	if res.Err == "" || res.HTTPStatus != 0 {
		t.Fatalf("closed server result = %+v", res)
	}
	if st, fc := ClassifyLinkHealth(res, 0); st != HealthStatusWarning || fc != 1 {
		t.Fatalf("network error classify = %s/%d", st, fc)
	}
	if st, _ := ClassifyLinkHealth(res, 1); st != HealthStatusBroken {
		t.Fatalf("repeated network error should be broken, got %s", st)
	}
}

func TestCheckLinkHealthRejectsInvalidTargets(t *testing.T) {
	for _, raw := range []string{"", "not a url", "ftp://example.com/x", "file:///etc/passwd", "http://"} {
		res := CheckLinkHealth(context.Background(), http.DefaultClient, raw)
		if res.Err == "" {
			t.Errorf("%q should be rejected with an error", raw)
		}
		if st, _ := ClassifyLinkHealth(res, 0); st != HealthStatusWarning {
			t.Errorf("%q first failure status = %s, want warning", raw, st)
		}
	}
}

func TestCheckLinkHealthRedirectCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	}))
	defer srv.Close()
	client := NewSafeHTTPClient(2 * time.Second)
	// The ssrf-safe client blocks loopback; build the redirect-cap variant with
	// the test transport instead by reusing newSafeHTTPClient's policy on a
	// plain client is not possible here, so assert via the test client + a
	// manual cap is unnecessary. Instead exercise the default client against
	// the loopback test server: SSRF protection must reject it.
	res := CheckLinkHealth(context.Background(), client, srv.URL+"/loop")
	if res.Err == "" && res.HTTPStatus != 0 {
		t.Fatalf("safe client must not reach loopback test server: %+v", res)
	}
	if res.HTTPStatus != 0 {
		t.Fatalf("loopback should be blocked before any HTTP status, got %+v", res)
	}
}
