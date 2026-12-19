package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type fakeMailer struct {
	enabled   bool
	defaultTo string
	err       error
	calls     int
	lastKind  string
	lastTo    string
	lastSubj  string
	lastBody  string
}

func (f *fakeMailer) Enabled() bool            { return f.enabled }
func (f *fakeMailer) DefaultRecipient() string { return f.defaultTo }
func (f *fakeMailer) SendKind(kind, to, subject, body string) error {
	f.calls++
	f.lastKind = kind
	f.lastTo, f.lastSubj, f.lastBody = to, subject, body
	return f.err
}

func TestSendTestMailRequiresConfiguredMail(t *testing.T) {
	gin.SetMode(gin.TestMode)

	h := NewConfigHandler(&fakeConfigService{}, nil)
	c, w := configTestContext(http.MethodPost, "/admin/api/configs/mail/test", `{"to":"info@endgo.top"}`, nil)
	h.SendTestMail(c)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "尚未配置") {
		t.Fatalf("nil mailer: status=%d body=%s", w.Code, w.Body.String())
	}

	mailer := &fakeMailer{enabled: false}
	h = NewConfigHandler(&fakeConfigService{}, nil).WithMail(mailer)
	c, w = configTestContext(http.MethodPost, "/admin/api/configs/mail/test", `{}`, nil)
	h.SendTestMail(c)
	if w.Code != http.StatusBadRequest || mailer.calls != 0 {
		t.Fatalf("disabled mailer: status=%d calls=%d body=%s", w.Code, mailer.calls, w.Body.String())
	}
}

func TestSendTestMailDefaultsToSender(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mailer := &fakeMailer{enabled: true, defaultTo: "info@endgo.top"}
	h := NewConfigHandler(&fakeConfigService{}, nil).WithMail(mailer)
	c, w := configTestContext(http.MethodPost, "/admin/api/configs/mail/test", "", nil)
	h.SendTestMail(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Sent bool   `json:"sent"`
			To   string `json:"to"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad JSON: %v body=%s", err, w.Body.String())
	}
	if resp.Code != 0 || !resp.Data.Sent || resp.Data.To != "info@endgo.top" {
		t.Fatalf("unexpected response: %s", w.Body.String())
	}
	if mailer.calls != 1 || mailer.lastTo != "info@endgo.top" {
		t.Fatalf("mailer calls=%d to=%q", mailer.calls, mailer.lastTo)
	}
	if !strings.Contains(mailer.lastSubj, "测试") || !strings.Contains(mailer.lastBody, "测试邮件") {
		t.Fatalf("subject=%q body=%q", mailer.lastSubj, mailer.lastBody)
	}
}

func TestSendTestMailUsesExplicitRecipientAndRejectsInvalid(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mailer := &fakeMailer{enabled: true, defaultTo: "info@endgo.top"}
	h := NewConfigHandler(&fakeConfigService{}, nil).WithMail(mailer)

	c, w := configTestContext(http.MethodPost, "/admin/api/configs/mail/test", `{"to":"member@example.com"}`, nil)
	h.SendTestMail(c)
	if w.Code != http.StatusOK || mailer.calls != 1 || mailer.lastTo != "member@example.com" {
		t.Fatalf("explicit recipient: status=%d calls=%d to=%q body=%s", w.Code, mailer.calls, mailer.lastTo, w.Body.String())
	}

	for _, bad := range []string{"not-an-email", "a@b.com\r\nBcc: x@y.com", "display <a@b.com>"} {
		before := mailer.calls
		body, _ := json.Marshal(map[string]string{"to": bad})
		c, w = configTestContext(http.MethodPost, "/admin/api/configs/mail/test", string(body), nil)
		h.SendTestMail(c)
		if w.Code != http.StatusBadRequest || mailer.calls != before {
			t.Fatalf("invalid recipient %q: status=%d calls=%d body=%s", bad, w.Code, mailer.calls, w.Body.String())
		}
	}
}

func TestSendTestMailReportsTransportFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mailer := &fakeMailer{enabled: true, defaultTo: "info@endgo.top", err: errors.New("smtp auth: 535 Login Fail")}
	h := NewConfigHandler(&fakeConfigService{}, nil).WithMail(mailer)
	c, w := configTestContext(http.MethodPost, "/admin/api/configs/mail/test", `{}`, nil)
	h.SendTestMail(c)
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "测试邮件发送失败") || !strings.Contains(w.Body.String(), "535") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
