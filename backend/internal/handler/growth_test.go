package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/model"

	"github.com/gin-gonic/gin"
)

func TestRenderLinkPreviewPageEscapesAndEmitsOGTags(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/r/abc123", nil)
	h := &RedirectHandler{}
	rec := &model.ShortUrl{
		UID: "abc123", LongURL: "https://example.com/landing",
		OGTitle:       `春季"活动" <script>alert(1)</script>`,
		OGDescription: "限时 5 折 & 包邮",
		OGImage:       "https://cdn.example.com/og.png?a=1&b=2",
	}
	h.renderLinkPreviewPage(c, rec, "https://example.com/landing?x=1")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content-type = %q", ct)
	}
	body := w.Body.String()
	for _, want := range []string{
		`<meta property="og:title" content="春季&#34;活动&#34; &lt;script&gt;alert(1)&lt;/script&gt;">`,
		`<meta property="og:description" content="限时 5 折 &amp; 包邮">`,
		`<meta property="og:image" content="https://cdn.example.com/og.png?a=1&amp;b=2">`,
		`<meta property="og:url" content="`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`href="https://example.com/landing?x=1"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview body missing %q\n%s", want, body)
		}
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Error("OG title must be HTML-escaped")
	}

	// Without an image the twitter card falls back to summary and the image
	// meta tags are omitted; empty title falls back to the link title.
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/r/abc123", nil)
	rec2 := &model.ShortUrl{UID: "abc123", Title: "默认标题", OGDescription: "描述"}
	h.renderLinkPreviewPage(c, rec2, "https://example.com/x")
	body = w.Body.String()
	if !strings.Contains(body, `<meta name="twitter:card" content="summary">`) ||
		strings.Contains(body, `property="og:image"`) ||
		!strings.Contains(body, `content="默认标题"`) {
		t.Errorf("unexpected fallback preview body: %s", body)
	}
}
