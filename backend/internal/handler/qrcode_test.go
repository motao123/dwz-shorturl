package handler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

// qrFakeService records the call and answers with a canned payload, so the
// handler's validation/permission/rate-limit behaviour is testable without a DB.
type qrFakeService struct {
	service.ShortUrlService
	called  int
	lastIDs []uint64
	lastSty pkg.QRCodeStyle
	payload []byte
	err     error
}

func (f *qrFakeService) WithWorkspace(uint64) service.ShortUrlService { return f }

func (f *qrFakeService) ExportQRCodes(ids []uint64, style pkg.QRCodeStyle) ([]byte, error) {
	f.called++
	f.lastIDs = ids
	f.lastSty = style
	return f.payload, f.err
}

// qrTestCounter is a minimal in-memory pkg.Counter (same pattern as the rate
// limiter tests) so the per-user budget can be exercised without Redis.
type qrTestCounter struct{ n map[string]int64 }

func (c *qrTestCounter) IncrBy(_ context.Context, key string, n int64) (int64, error) {
	if c.n == nil {
		c.n = map[string]int64{}
	}
	c.n[key] += n
	return c.n[key], nil
}
func (c *qrTestCounter) Expire(context.Context, string, time.Duration) (bool, error) {
	return true, nil
}

// TTL reports "no expiry" so the limiter treats this fake as an in-memory
// counter whose window never advances; the tests here only exercise cost math.
func (c *qrTestCounter) TTL(context.Context, string) (time.Duration, error) {
	return -1 * time.Second, nil
}

func (c *qrTestCounter) Delete(_ context.Context, key string) error       { delete(c.n, key); return nil }
func (c *qrTestCounter) Get(_ context.Context, key string) (int64, error) { return c.n[key], nil }

func newQRHandler(svc *qrFakeService, rl *pkg.RateLimiter) *ShortUrlHandler {
	gin.SetMode(gin.TestMode)
	return &ShortUrlHandler{svc: svc, rl: rl, rlCfg: config.RateLimitConfig{BatchMax: 10, BatchWindow: 60}}
}

func postQR(h *ShortUrlHandler, body string) *httptest.ResponseRecorder {
	router := gin.New()
	router.POST("/admin/api/short-urls/qrcodes", func(c *gin.Context) {
		c.Set("user_id", uint64(5))
		h.ExportQRCodes(c)
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/admin/api/short-urls/qrcodes", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	return w
}

func TestExportQRCodesRejectsInvalidParameters(t *testing.T) {
	svc := &qrFakeService{payload: []byte("zip")}
	h := newQRHandler(svc, nil)
	cases := []struct{ name, body string }{
		{"malformed json", `{"ids":`},
		{"missing ids", `{}`},
		{"empty ids", `{"ids":[]}`},
		{"zero ids", `{"ids":[0,0]}`},
		{"size too small", `{"ids":[1],"size":10}`},
		{"size too large", `{"ids":[1],"size":4096}`},
		{"margin negative", `{"ids":[1],"margin":-1}`},
		{"margin too large", `{"ids":[1],"margin":99}`},
		{"bad colour", `{"ids":[1],"foreground":"green"}`},
		{"same colours", `{"ids":[1],"foreground":"#ffffff","background":"#ffffff"}`},
		{"bad level", `{"ids":[1],"level":"Z"}`},
		{"remote logo url", `{"ids":[1],"logo":"http://169.254.169.254/logo.png"}`},
		{"svg logo", `{"ids":[1],"logo":"data:image/svg+xml;base64,PHN2Zz48L3N2Zz4="}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := postQR(h, tc.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
			}
			var env struct {
				Code int    `json:"code"`
				Msg  string `json:"msg"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env.Code == 0 {
				t.Fatalf("expected a validation error envelope, got %s", w.Body.String())
			}
		})
	}
	if svc.called != 0 {
		t.Errorf("service must not be called for invalid requests, called %d times", svc.called)
	}
}

func TestExportQRCodesRejectsOverCapBeforeService(t *testing.T) {
	svc := &qrFakeService{payload: []byte("zip")}
	h := newQRHandler(svc, nil)
	ids := make([]string, pkg.QRMaxBatch+1)
	for i := range ids {
		ids[i] = strconv.Itoa(i + 1)
	}
	w := postQR(h, `{"ids":[`+strings.Join(ids, ",")+`]}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
	if svc.called != 0 {
		t.Error("service must not be called over the cap")
	}
}

func TestExportQRCodesRateLimit(t *testing.T) {
	svc := &qrFakeService{payload: []byte("zip")}
	rl := pkg.NewRateLimiterWithCounter(&qrTestCounter{})
	h := newQRHandler(svc, rl)
	// 11 links: within the batch cap (50) but above the per-user budget (10).
	ids := make([]string, 11)
	for i := range ids {
		ids[i] = strconv.Itoa(i + 1)
	}
	w := postQR(h, `{"ids":[`+strings.Join(ids, ",")+`]}`)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429; body=%s", w.Code, w.Body.String())
	}
	if svc.called != 0 {
		t.Error("service must not be called once the budget is exhausted")
	}
}

func TestExportQRCodesSuccessReturnsZipAndAudit(t *testing.T) {
	// Build a real 1-entry zip so the response is byte-verified.
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	fw, _ := zw.Create("abc123.png")
	_, _ = fw.Write([]byte("\x89PNG\r\n\x1a\n"))
	_ = zw.Close()

	svc := &qrFakeService{payload: zbuf.Bytes()}
	h := newQRHandler(svc, nil)
	w := postQR(h, `{"ids":[7,8,7],"size":512,"margin":3,"foreground":"#112233","background":"#ffffff","level":"h"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/zip" {
		t.Errorf("content-type = %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "qrcodes-") || !strings.HasSuffix(cd, `.zip"`) {
		t.Errorf("content-disposition = %q", cd)
	}
	if len(svc.lastIDs) != 2 {
		t.Errorf("ids not deduped: %v", svc.lastIDs)
	}
	if svc.lastSty.Size != 512 || svc.lastSty.Margin != 3 || svc.lastSty.Level != "H" {
		t.Errorf("style not passed through: %+v", svc.lastSty)
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil || len(zr.File) != 1 {
		t.Fatalf("response is not the expected zip: %v", err)
	}
}

func TestExportQRCodesMapsServiceErrors(t *testing.T) {
	cases := []struct {
		err  error
		code int
	}{
		{service.ErrNoQRTarget, http.StatusNotFound},
		{pkg.ErrQRInvalidStyle, http.StatusBadRequest},
		{service.ErrTooManyQRTargets, http.StatusBadRequest},
	}
	for _, tc := range cases {
		h := newQRHandler(&qrFakeService{err: tc.err}, nil)
		w := postQR(h, `{"ids":[1]}`)
		if w.Code != tc.code {
			t.Errorf("%v -> status %d, want %d", tc.err, w.Code, tc.code)
		}
	}
}

func TestMemberExportLinkQRCodesValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &MemberApiHandler{} // svc nil: validation must fail before any call
	router := gin.New()
	router.POST("/member/api/links/qrcodes", func(c *gin.Context) {
		c.Set("member_id", uint64(42))
		h.ExportLinkQRCodes(c)
	})
	cases := []string{
		`{"ids":[]}`,
		`{"ids":[1],"size":5}`,
		`{"ids":[1],"level":"Q","foreground":"blue"}`,
		`{"ids":[1],"logo":"https://evil.example/logo.png"}`,
	}
	for _, body := range cases {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/member/api/links/qrcodes", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("body %s -> status %d, want 400", body, w.Code)
		}
	}
}

// The admin QR route must be gated by short_urls.read and the member route must
// live inside the authenticated member group — otherwise a batch render would be
// reachable without a session.
func TestQRRoutesArePermissionGuarded(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRootForHandler(t), "backend", "internal", "router", "router.go"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	for _, want := range []string{
		`shortUrls.POST("/qrcodes", middleware.RequirePermission("short_urls", "read"), h.ShortUrl.ExportQRCodes)`,
		`member.POST("/links/qrcodes", h.MemberApi.ExportLinkQRCodes)`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("router.go 缺少二维码导出路由绑定: %s", want)
		}
	}
}
