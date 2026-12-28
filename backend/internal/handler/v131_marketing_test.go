package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

func TestNormalizeLinkPixels(t *testing.T) {
	ok, err := normalizeLinkPixels([]model.LinkPixel{
		{Type: " meta ", ID: "1234567890"},
		{Type: "google", ID: "G-ABC123"},
		{Type: "baidu", ID: "abcdef0123456789abcdef0123456789"},
		{Type: "custom", URL: "https://pixel.example.com/p.gif?x=1"},
	})
	if err != nil {
		t.Fatalf("valid pixels rejected: %v", err)
	}
	if len(ok) != 4 || ok[0].Type != "meta" || ok[1].Type != "google" || ok[3].URL == "" {
		t.Fatalf("unexpected normalised pixels: %+v", ok)
	}
	if _, err := normalizeLinkPixels(nil); err != nil {
		t.Fatalf("empty list must be allowed: %v", err)
	}
	bad := [][]model.LinkPixel{
		{{Type: "facebook", ID: "1"}},
		{{Type: "meta", ID: "has space"}},
		{{Type: "meta", ID: ""}},
		{{Type: "custom", URL: "javascript:alert(1)"}},
		{{Type: "custom", URL: "ftp://example.com/p.gif"}},
		{{Type: "custom", URL: "https://user:pass@example.com/p.gif"}},
	}
	for i, list := range bad {
		if _, err := normalizeLinkPixels(list); err == nil {
			t.Errorf("bad pixel set %d should be rejected", i)
		}
	}
	many := make([]model.LinkPixel, maxLinkPixels+1)
	for i := range many {
		many[i] = model.LinkPixel{Type: "meta", ID: "123"}
	}
	if _, err := normalizeLinkPixels(many); err == nil {
		t.Error("more than maxLinkPixels must be rejected")
	}
}

func TestNormalizeInterstitial(t *testing.T) {
	title, msg, delay, err := normalizeInterstitial(" 标题 ", " 提示 ", 0)
	if err != nil || title != "标题" || msg != "提示" || delay != interstitialDefaultDelay {
		t.Fatalf("normalizeInterstitial = %q %q %d %v", title, msg, delay, err)
	}
	if _, _, _, err := normalizeInterstitial(strings.Repeat("长", 121), "", 3); err == nil {
		t.Error("overlong title must be rejected")
	}
	if _, _, _, err := normalizeInterstitial("", strings.Repeat("长", 256), 3); err == nil {
		t.Error("overlong message must be rejected")
	}
	if _, _, _, err := normalizeInterstitial("", "", -1); err == nil {
		t.Error("negative delay must be rejected")
	}
	if _, _, _, err := normalizeInterstitial("", "", interstitialMaxDelay+1); err == nil {
		t.Error("delay above max must be rejected")
	}
}

func TestRenderInterstitialPageAndBeacons(t *testing.T) {
	gin.SetMode(gin.TestMode)
	link := &model.ShortUrl{
		ID: 7, UID: "inter123", LongURL: "https://example.com/landing?x=1", Status: 1,
		InterstitialEnabled: true,
		InterstitialTitle:   "即将前往 <活动现场>",
		InterstitialMessage: "点击继续",
		InterstitialDelay:   5,
		ConvTrack:           true,
		Pixels: model.LinkPixelList{
			{Type: "meta", ID: "123456"},
			{Type: "google", ID: "G-TEST1"},
			{Type: "custom", URL: "https://pixel.example.com/p.gif?a=1&b=2"},
		},
	}
	h := &RedirectHandler{svc: &fakeForwardResolver{links: map[string]*model.ShortUrl{"inter123": link}}}
	router := gin.New()
	router.GET("/r/*code", h.Redirect)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/r/inter123", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) Safari/604.1")
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{
		`http-equiv="refresh" content="5;url=`,
		`https://www.facebook.com/tr?id=123456&amp;ev=PageView&amp;noscript=1`,
		`https://www.google-analytics.com/g/collect?v=2&amp;tid=G-TEST1`,
		`https://pixel.example.com/p.gif?a=1&amp;b=2`,
		"即将前往 &lt;活动现场&gt;",
		"立即继续",
		"dwz_cid=",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("interstitial body missing %q", want)
		}
	}
	if strings.Contains(body, "<script") {
		t.Error("interstitial must not contain scripts")
	}
	if got := w.Header().Get("X-Dwz-Policy"); got != "interstitial" {
		t.Errorf("X-Dwz-Policy = %q, want interstitial", got)
	}
	if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Errorf("missing no-store cache header: %q", w.Header().Get("Cache-Control"))
	}
	// The GA beacon must reuse the same click id appended to the target.
	targetURL := ""
	for _, line := range strings.Split(body, "\n") {
		if strings.Contains(line, `http-equiv="refresh"`) {
			if i := strings.Index(line, "url="); i >= 0 {
				targetURL = strings.TrimSuffix(strings.TrimSpace(line[i+4:]), `">`)
			}
		}
	}
	if targetURL == "" {
		t.Fatal("could not extract refresh target")
	}
	parsed, err := url.Parse(strings.ReplaceAll(targetURL, "&amp;", "&"))
	if err != nil {
		t.Fatalf("parse target: %v", err)
	}
	cid := parsed.Query().Get("dwz_cid")
	if cid == "" || !strings.Contains(body, "cid="+cid) {
		t.Errorf("GA beacon should carry click id %q, body=%s", cid, body)
	}

	// Bots skip the interstitial and receive a direct 302.
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/r/inter123", nil)
	req2.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)")
	router.ServeHTTP(w2, req2)
	if w2.Code != http.StatusFound {
		t.Errorf("bot status = %d, want 302", w2.Code)
	}
	if !strings.HasPrefix(w2.Header().Get("Location"), "https://example.com/landing") {
		t.Errorf("bot location = %q", w2.Header().Get("Location"))
	}
}

func TestApplyUpdateInterstitialThreeState(t *testing.T) {
	no := false
	title := "  新标题  "
	delay := 0
	empty := []model.LinkPixel{}
	opts, err := applyUpdateInterstitial(nil, UpdateShortUrlRequest{
		InterstitialEnabled: &no,
		InterstitialTitle:   &title,
		InterstitialDelay:   &delay,
		Pixels:              &empty,
	})
	if err != nil {
		t.Fatalf("update interstitial: %v", err)
	}
	if len(opts) != 1 {
		t.Fatalf("opts = %d, want 1", len(opts))
	}
	o := opts[0]
	if !o.InterstitialEnabledSet || o.InterstitialEnabled || !o.InterstitialTitleSet || o.InterstitialTitle != "新标题" {
		t.Errorf("unexpected option state: %+v", o)
	}
	if !o.InterstitialDelaySet || o.InterstitialDelay != interstitialDefaultDelay {
		t.Errorf("zero delay should fall back to default: %+v", o)
	}
	if !o.PixelsSet || len(o.Pixels) != 0 {
		t.Errorf("empty pixels should clear: %+v", o)
	}

	// No interstitial fields supplied -> options untouched (nil slice stays nil).
	if out, err := applyUpdateInterstitial(nil, UpdateShortUrlRequest{}); err != nil || out != nil {
		t.Errorf("no-op update must not change opts: %v %v", out, err)
	}

	// Invalid pixel is rejected.
	bad := []model.LinkPixel{{Type: "custom", URL: "javascript:alert(1)"}}
	if _, err := applyUpdateInterstitial(nil, UpdateShortUrlRequest{Pixels: &bad}); err == nil {
		t.Error("invalid pixels must be rejected")
	}
}

func TestApplyCreateInterstitial(t *testing.T) {
	var opt service.LinkOptions
	err := applyCreateInterstitial(CreateShortUrlRequest{
		InterstitialEnabled: true,
		InterstitialTitle:   " 标题 ",
		InterstitialMessage: "提示",
		InterstitialDelay:   0,
		Pixels:              []model.LinkPixel{{Type: "meta", ID: "123"}},
	}, &opt)
	if err != nil {
		t.Fatalf("applyCreateInterstitial: %v", err)
	}
	if !opt.InterstitialEnabled || opt.InterstitialTitle != "标题" || opt.InterstitialMessage != "提示" ||
		opt.InterstitialDelay != interstitialDefaultDelay || len(opt.Pixels) != 1 {
		t.Errorf("unexpected create options: %+v", opt)
	}
	if err := applyCreateInterstitial(CreateShortUrlRequest{InterstitialDelay: 99}, &opt); err == nil {
		t.Error("out of range delay must be rejected")
	}
}
