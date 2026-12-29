package service

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type titleRoundTripFunc func(*http.Request) (*http.Response, error)

func (f titleRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func titleTestResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func TestFetchTitleWithClientExtractsTitle(t *testing.T) {
	client := &http.Client{Transport: titleRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("User-Agent") == "" {
			t.Error("title fetch must send a User-Agent")
		}
		return titleTestResponse(req, http.StatusOK, `<html><head><title> 冷行日记 </title></head></html>`), nil
	})}
	got, err := fetchTitleWithClient(client, "https://lenghang.com")
	if err != nil {
		t.Fatalf("fetch failed: %v", err)
	}
	if got != "冷行日记" {
		t.Fatalf("title = %q, want 冷行日记", got)
	}
}

func TestFetchTitleWithClientRetriesGateway5xx(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: titleRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return titleTestResponse(req, 522, `<html><title>522 Connection timed out</title></html>`), nil
		}
		return titleTestResponse(req, http.StatusOK, `<title>冷行日记</title>`), nil
	})}
	got, err := fetchTitleWithClient(client, "https://lenghang.com")
	if err != nil {
		t.Fatalf("second attempt should succeed, got %v", err)
	}
	if got != "冷行日记" || calls != 2 {
		t.Fatalf("title=%q calls=%d, want title and 2 attempts", got, calls)
	}
}

func TestFetchTitleWithClientReturnsFriendlyTimeout(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: titleRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return nil, &urlError{msg: `Get "https://lenghang.com": context deadline exceeded (Client.Timeout exceeded while awaiting headers)`}
	})}
	_, err := fetchTitleWithClient(client, "https://lenghang.com")
	if err == nil {
		t.Fatal("expected timeout error")
	}
	var te *TitleFetchError
	if !errors.As(err, &te) {
		t.Fatalf("error type = %T, want *TitleFetchError", err)
	}
	if te.HTTPStatus != http.StatusGatewayTimeout || !strings.Contains(te.Message, "响应超时") {
		t.Fatalf("timeout error = %+v", te)
	}
	if strings.Contains(te.Message, "Client.Timeout") || strings.Contains(te.Message, "context deadline") {
		t.Fatalf("raw technical error leaked: %q", te.Message)
	}
	// Timeouts are surfaced after one bounded attempt; do not silently double the wait.
	if calls != 1 {
		t.Fatalf("timeout attempts = %d, want 1", calls)
	}
}

// urlError mimics the net/url.Error wrapper http.Client returns for a request
// that hits its context deadline, without needing a real socket.
type urlError struct{ msg string }

func (e *urlError) Error() string   { return e.msg }
func (e *urlError) Timeout() bool   { return true }
func (e *urlError) Temporary() bool { return true }

func TestFetchTitleWithClientGatewayErrorAfterRetryIsFriendly(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: titleRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return titleTestResponse(req, 522, `<html><title>522 Connection timed out</title></html>`), nil
	})}
	_, err := fetchTitleWithClient(client, "https://lenghang.com")
	var te *TitleFetchError
	if !errors.As(err, &te) {
		t.Fatalf("error type = %T, want *TitleFetchError", err)
	}
	if te.HTTPStatus != http.StatusBadGateway || !strings.Contains(te.Message, "HTTP 522") {
		t.Fatalf("gateway error = %+v", te)
	}
	if strings.Contains(te.Message, "522 Connection timed out") {
		t.Fatalf("gateway error page title leaked: %q", te.Message)
	}
	if calls != 2 {
		t.Fatalf("attempts = %d, want 2", calls)
	}
}

func TestFetchTitleWithClientHTTP404IsNotRetried(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: titleRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return titleTestResponse(req, http.StatusNotFound, `<title>Not Found</title>`), nil
	})}
	_, err := fetchTitleWithClient(client, "https://example.com/missing")
	var te *TitleFetchError
	if !errors.As(err, &te) || te.HTTPStatus != http.StatusUnprocessableEntity {
		t.Fatalf("404 mapping = %#v, want 422 TitleFetchError", err)
	}
	if !strings.Contains(te.Message, "HTTP 404") || calls != 1 {
		t.Fatalf("message=%q attempts=%d", te.Message, calls)
	}
}

func TestParseHTMLTitle(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
		ok   bool
	}{
		{"plain", `<html><head><title>冷行日记</title></head></html>`, "冷行日记", true},
		{"whitespace and nested tags", "<title>\n  <span>春季</span>  活动 \n</title>", "春季 活动", true},
		{"missing", `<html><body>no title</body></html>`, "", false},
		{"empty", `<title>   </title>`, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseHTMLTitle([]byte(tc.body))
			if got != tc.want || ok != tc.ok {
				t.Fatalf("parseHTMLTitle = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestFetchTitleValidatesBeforeNetwork(t *testing.T) {
	s := &memberApiService{}
	_, err := s.FetchTitle("http://127.0.0.1/admin")
	if err == nil || !errors.Is(err, ErrSSRFBlocked) {
		t.Fatalf("private host error = %v, want ErrSSRFBlocked", err)
	}
}
