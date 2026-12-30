package service

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"gorm.io/gorm"
)

type memNotificationRepo struct {
	rows   map[uint64]model.NotificationChannel
	nextID uint64
}

func newMemNotificationRepo() *memNotificationRepo {
	return &memNotificationRepo{rows: map[uint64]model.NotificationChannel{}, nextID: 1}
}

func (m *memNotificationRepo) List() ([]model.NotificationChannel, error) {
	out := make([]model.NotificationChannel, 0, len(m.rows))
	for _, row := range m.rows {
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memNotificationRepo) FindByID(id uint64) (*model.NotificationChannel, error) {
	row, ok := m.rows[id]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	return &row, nil
}

func (m *memNotificationRepo) Create(channel *model.NotificationChannel) error {
	channel.ID = m.nextID
	m.nextID++
	m.rows[channel.ID] = *channel
	return nil
}

func (m *memNotificationRepo) Update(channel *model.NotificationChannel) error {
	m.rows[channel.ID] = *channel
	return nil
}

func (m *memNotificationRepo) Delete(id uint64) error {
	delete(m.rows, id)
	return nil
}

type sentNotification struct {
	typ  string
	cfg  NotificationChannelConfig
	name string
}

type fakeNotificationSender struct {
	calls []sentNotification
	err   error
}

func (f *fakeNotificationSender) SendTest(_ context.Context, typ string, cfg NotificationChannelConfig, name string) error {
	f.calls = append(f.calls, sentNotification{typ: typ, cfg: cfg, name: name})
	return f.err
}

func TestNotificationChannelServiceCreateMasksAndEncrypts(t *testing.T) {
	repo := newMemNotificationRepo()
	sender := &fakeNotificationSender{}
	svc := NewNotificationChannelService(repo, "member-secret-0123456789abcdef", sender)
	url := "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=super-secret-key"
	dto, err := svc.Create(NotificationChannelInput{
		Name: "运维群", Type: NotificationTypeWeCom,
		Config: NotificationChannelConfig{URL: url},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if dto.ID == 0 || dto.Name != "运维群" || !dto.Enabled {
		t.Fatalf("unexpected dto: %+v", dto)
	}
	if dto.Config.URL != NotificationSecretMask {
		t.Fatalf("API response must mask webhook URL, got %q", dto.Config.URL)
	}
	row := repo.rows[dto.ID]
	if strings.Contains(row.ConfigEnc, "super-secret-key") || strings.Contains(row.ConfigEnc, "qyapi") {
		t.Fatalf("stored config must be encrypted, got %q", row.ConfigEnc)
	}
	if !strings.HasPrefix(row.ConfigEnc, "v1:") {
		t.Fatalf("stored config missing ciphertext prefix: %q", row.ConfigEnc)
	}
	plain, err := pkg.NotifyConfigDecrypt(row.ConfigEnc, "member-secret-0123456789abcdef")
	if err != nil || !strings.Contains(plain, url) {
		t.Fatalf("stored config did not round-trip: %q, %v", plain, err)
	}
	if len(sender.calls) != 0 {
		t.Fatal("create must not send a test message")
	}
	list, err := svc.List()
	if err != nil || len(list) != 1 || list[0].Config.URL != NotificationSecretMask {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

func TestNotificationChannelServiceUpdatePreservesMaskedSecrets(t *testing.T) {
	repo := newMemNotificationRepo()
	sender := &fakeNotificationSender{}
	const secret = "member-secret-0123456789abcdef"
	svc := NewNotificationChannelService(repo, secret, sender)
	url := "https://oapi.dingtalk.com/robot/send?access_token=ding-secret"
	enabled := true
	created, err := svc.Create(NotificationChannelInput{
		Name: "值班群", Type: NotificationTypeDingTalk, Enabled: &enabled,
		Config: NotificationChannelConfig{URL: url, AtAll: true, AtMobiles: []string{"13800000000"}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	disabled := false
	updated, err := svc.Update(created.ID, NotificationChannelInput{
		Name: "值班群-改", Type: NotificationTypeDingTalk, Enabled: &disabled,
		Config: NotificationChannelConfig{URL: NotificationSecretMask, AtAll: false, AtMobiles: []string{"13900000000"}},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Enabled || updated.Name != "值班群-改" || updated.Config.URL != NotificationSecretMask {
		t.Fatalf("unexpected updated dto: %+v", updated)
	}
	if updated.Config.AtAll || len(updated.Config.AtMobiles) != 1 || updated.Config.AtMobiles[0] != "13900000000" {
		t.Fatalf("non-secret fields were not updated: %+v", updated.Config)
	}
	plain, _ := pkg.NotifyConfigDecrypt(repo.rows[created.ID].ConfigEnc, secret)
	if !strings.Contains(plain, url) {
		t.Fatalf("masked round-trip overwrote stored URL: %s", plain)
	}
	// Changing the type must be refused; old secrets cannot silently be reused.
	_, err = svc.Update(created.ID, NotificationChannelInput{
		Name: "x", Type: NotificationTypeWeCom, Config: NotificationChannelConfig{URL: NotificationSecretMask},
	})
	if !errors.Is(err, ErrNotificationChannelTypeImmutable) {
		t.Fatalf("type change error = %v", err)
	}
	// A fresh explicit secret replaces the previous one.
	_, err = svc.Update(created.ID, NotificationChannelInput{
		Name: "值班群", Type: NotificationTypeDingTalk,
		Config: NotificationChannelConfig{URL: "https://oapi.dingtalk.com/robot/send?access_token=new-secret"},
	})
	if err != nil {
		t.Fatalf("update new url: %v", err)
	}
	plain, _ = pkg.NotifyConfigDecrypt(repo.rows[created.ID].ConfigEnc, secret)
	if !strings.Contains(plain, "new-secret") || strings.Contains(plain, "ding-secret") {
		t.Fatalf("new secret not stored: %s", plain)
	}
}

func TestNotificationChannelServiceWebhookHeaderMasking(t *testing.T) {
	repo := newMemNotificationRepo()
	svc := NewNotificationChannelService(repo, "member-secret-0123456789abcdef", &fakeNotificationSender{})
	created, err := svc.Create(NotificationChannelInput{
		Name: "自定义", Type: NotificationTypeWebhook,
		Config: NotificationChannelConfig{
			URL:     "https://hooks.example.com/dwz",
			Method:  "post",
			Headers: map[string]string{"Authorization": "Bearer top-secret", "X-Test": "one"},
		},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.Config.Method != "POST" || created.Config.URL != NotificationSecretMask || created.Config.Headers["X-Test"] != "one" {
		t.Fatalf("unexpected create dto: %+v", created.Config)
	}
	if created.Config.Headers["Authorization"] != NotificationSecretMask {
		t.Fatalf("authorization header not masked: %+v", created.Config.Headers)
	}
	_, err = svc.Update(created.ID, NotificationChannelInput{
		Name: "自定义", Type: NotificationTypeWebhook,
		Config: NotificationChannelConfig{
			URL:     NotificationSecretMask,
			Headers: map[string]string{"Authorization": NotificationSecretMask, "X-Test": "two", "X-New": "v"},
		},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	plain, _ := pkg.NotifyConfigDecrypt(repo.rows[created.ID].ConfigEnc, "member-secret-0123456789abcdef")
	for _, want := range []string{"https://hooks.example.com/dwz", "Bearer top-secret", `"X-Test":"two"`, `"X-New":"v"`} {
		if !strings.Contains(plain, want) {
			t.Fatalf("stored config missing %q: %s", want, plain)
		}
	}
}

func TestNotificationChannelServiceTestAndEnabledChannels(t *testing.T) {
	repo := newMemNotificationRepo()
	sender := &fakeNotificationSender{}
	svc := NewNotificationChannelService(repo, "member-secret-0123456789abcdef", sender)
	enabled := true
	disabled := false
	first, err := svc.Create(NotificationChannelInput{
		Name: "Telegram", Type: NotificationTypeTelegram, Enabled: &enabled,
		Config: NotificationChannelConfig{BotToken: "123456:ABCDEFGHIJKLMNOPQRSTUVWXYZ", ChatID: "-10012345", TopicID: 7},
	})
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	if _, err := svc.Create(NotificationChannelInput{
		Name: "Fake", Type: NotificationTypeWxPusher, Enabled: &disabled,
		Config: NotificationChannelConfig{AppToken: "AT_abcdefgh", UIDs: []string{"UID_abc"}},
	}); err != nil {
		t.Fatalf("create second: %v", err)
	}
	if err := svc.Test(context.Background(), first.ID); err != nil {
		t.Fatalf("test: %v", err)
	}
	if len(sender.calls) != 1 || sender.calls[0].typ != NotificationTypeTelegram || sender.calls[0].cfg.BotToken == "" || sender.calls[0].cfg.TopicID != 7 {
		t.Fatalf("sender calls = %+v", sender.calls)
	}
	if err := svc.Test(context.Background(), 999); !errors.Is(err, ErrNotificationChannelNotFound) {
		t.Fatalf("missing test error = %v", err)
	}
	sender.err = errors.New("provider down")
	if err := svc.Test(context.Background(), first.ID); err == nil || !strings.Contains(err.Error(), "provider down") {
		t.Fatalf("sender error not propagated: %v", err)
	}
	bo, err := svc.EnabledChannels()
	if err != nil || len(bo) != 1 || bo[0].Name != "Telegram" || bo[0].Config.BotToken == "" {
		t.Fatalf("enabled channels = %+v, %v", bo, err)
	}
}

func TestNotificationChannelServiceRejectsBadConfigs(t *testing.T) {
	repo := newMemNotificationRepo()
	svc := NewNotificationChannelService(repo, "member-secret-0123456789abcdef", &fakeNotificationSender{})
	cases := []struct {
		name string
		typ  string
		cfg  NotificationChannelConfig
	}{
		{"wecom 必须 https", NotificationTypeWeCom, NotificationChannelConfig{URL: "http://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=x"}},
		{"wecom 域名白名单", NotificationTypeWeCom, NotificationChannelConfig{URL: "https://evil.example.com/cgi-bin/webhook/send?key=x"}},
		{"dingtalk 域名白名单", NotificationTypeDingTalk, NotificationChannelConfig{URL: "https://qyapi.weixin.qq.com/robot/send?access_token=x"}},
		{"feishu 域名白名单", NotificationTypeFeishu, NotificationChannelConfig{URL: "https://example.com/open-apis/bot/v2/hook/x"}},
		{"telegram token", NotificationTypeTelegram, NotificationChannelConfig{BotToken: "bad token", ChatID: "1"}},
		{"telegram chat", NotificationTypeTelegram, NotificationChannelConfig{BotToken: "123456:ABCDEFGHIJKLMNOPQRSTUVWXYZ", ChatID: "has space"}},
		{"telegram topic", NotificationTypeTelegram, NotificationChannelConfig{BotToken: "123456:ABCDEFGHIJKLMNOPQRSTUVWXYZ", ChatID: "1", TopicID: -1}},
		{"wxpusher 缺接收人", NotificationTypeWxPusher, NotificationChannelConfig{AppToken: "AT_abcdefgh"}},
		{"webhook method", NotificationTypeWebhook, NotificationChannelConfig{URL: "https://hooks.example.com/x", Method: "DELETE"}},
		{"webhook header newline", NotificationTypeWebhook, NotificationChannelConfig{URL: "https://hooks.example.com/x", Headers: map[string]string{"X-Test": "a\r\nb"}}},
		{"webhook bad scheme", NotificationTypeWebhook, NotificationChannelConfig{URL: "ftp://example.com/x"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Create(NotificationChannelInput{Name: "bad", Type: tc.typ, Config: tc.cfg})
			var ve *NotificationValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("error = %v, want NotificationValidationError", err)
			}
		})
	}
}
