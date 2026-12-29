package service

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-redis/redis/v8"
	"go.uber.org/zap"
)

// v1.33 SMS verification (0654 SMS channel 3).
//
// The gateway speaks plain HTTP POST (JSON body) with a shared account and an
// MD5-hashed password. Because SIM verification is the only gate between the
// internet and account creation when "强制手机号注册" is on, the verification
// state lives in Redis (not memory) with explicit cooldown / daily caps and a
// per-code attempt budget.
const (
	smsCodeKeyPrefix     = "sms:code:"
	smsCooldownKeyPrefix = "sms:cooldown:"
	smsDailyKeyPrefix    = "sms:daily:"
	smsAttemptKeyPrefix  = "sms:attempt:"
	// smsMaxVerifyAttempts is the wrong-code budget before the code is burned.
	smsMaxVerifyAttempts = 5
)

var (
	// ErrSMSNotConfigured is returned when the gateway is disabled or missing
	// its account / password / endpoint.
	ErrSMSNotConfigured = errors.New("短信服务尚未配置")
	// ErrSMSDailyLimit is returned when the per-phone daily budget is exhausted.
	ErrSMSDailyLimit = errors.New("该手机号今日短信发送次数已达上限，请明天再试")
	// chinaMobilePattern matches mainland China mobile numbers (11 digits).
	chinaMobilePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)
)

// SMSCooldownError reports how many seconds the caller must wait before another
// code can be requested for the same phone number.
type SMSCooldownError struct {
	RetryAfter int
}

func (e *SMSCooldownError) Error() string {
	return fmt.Sprintf("发送过于频繁，请 %d 秒后再试", e.RetryAfter)
}

// NormalizePhone strips whitespace, dashes and a leading +86 / 86 country code
// so "138 0013 8000", "+8613800138000" and "13800138000" all normalise to the
// same 11-digit value before hitting dedupe or the gateway.
func NormalizePhone(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	digits := b.String()
	if len(digits) == 13 && strings.HasPrefix(digits, "86") {
		digits = digits[2:]
	}
	return digits
}

// ValidChinaMobile reports whether phone is a valid mainland China mobile
// number after normalisation.
func ValidChinaMobile(phone string) bool {
	return chinaMobilePattern.MatchString(phone)
}

// SMSCodeStore abstracts the short-lived verification state. Redis is the
// production implementation; a mutex-guarded map keeps unit tests (and a
// deployment without Redis) working.
type SMSCodeStore interface {
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	Get(ctx context.Context, key string) (string, error)
	Del(ctx context.Context, keys ...string) error
	Incr(ctx context.Context, key string, ttl time.Duration) (int64, error)
	TTL(ctx context.Context, key string) (time.Duration, error)
}

type redisSMSCodeStore struct {
	rdb *redis.Client
}

func (s *redisSMSCodeStore) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	return s.rdb.Set(ctx, key, value, ttl).Err()
}

func (s *redisSMSCodeStore) Get(ctx context.Context, key string) (string, error) {
	v, err := s.rdb.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	return v, err
}

func (s *redisSMSCodeStore) Del(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	return s.rdb.Del(ctx, keys...).Err()
}

func (s *redisSMSCodeStore) Incr(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	pipe := s.rdb.TxPipeline()
	incr := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, err
	}
	return incr.Val(), nil
}

func (s *redisSMSCodeStore) TTL(ctx context.Context, key string) (time.Duration, error) {
	return s.rdb.TTL(ctx, key).Result()
}

type smsMemEntry struct {
	value  string
	expiry time.Time
}

type memorySMSCodeStore struct {
	mu sync.Mutex
	m  map[string]*smsMemEntry
}

func newMemorySMSCodeStore() *memorySMSCodeStore {
	return &memorySMSCodeStore{m: map[string]*smsMemEntry{}}
}

func (s *memorySMSCodeStore) live(key string) *smsMemEntry {
	e := s.m[key]
	if e == nil {
		return nil
	}
	if !e.expiry.IsZero() && time.Now().After(e.expiry) {
		delete(s.m, key)
		return nil
	}
	return e
}

func (s *memorySMSCodeStore) Set(_ context.Context, key, value string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[key] = &smsMemEntry{value: value, expiry: time.Now().Add(ttl)}
	return nil
}

func (s *memorySMSCodeStore) Get(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.live(key); e != nil {
		return e.value, nil
	}
	return "", nil
}

func (s *memorySMSCodeStore) Del(_ context.Context, keys ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keys {
		delete(s.m, k)
	}
	return nil
}

func (s *memorySMSCodeStore) Incr(_ context.Context, key string, ttl time.Duration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.live(key)
	if e == nil {
		s.m[key] = &smsMemEntry{value: "1", expiry: time.Now().Add(ttl)}
		return 1, nil
	}
	n, _ := strconv.ParseInt(e.value, 10, 64)
	n++
	e.value = strconv.FormatInt(n, 10)
	return n, nil
}

func (s *memorySMSCodeStore) TTL(_ context.Context, key string) (time.Duration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.live(key)
	if e == nil {
		return -2 * time.Second, nil
	}
	if e.expiry.IsZero() {
		return -1 * time.Second, nil
	}
	return time.Until(e.expiry), nil
}

// SMSVerifier owns the verification-code lifecycle (generate, store, send,
// verify) for the registration flow.
type SMSVerifier struct {
	cfg    *RuntimeConfig
	store  SMSCodeStore
	client *http.Client
	logger *zap.Logger
	now    func() time.Time
}

// NewSMSVerifier builds a verifier. When rdb is nil (unit tests, or a deploy
// without Redis) an in-process store is used so the flow still works on a
// single instance.
func NewSMSVerifier(cfg *RuntimeConfig, rdb *redis.Client, logger *zap.Logger) *SMSVerifier {
	if logger == nil {
		logger = zap.NewNop()
	}
	var store SMSCodeStore = newMemorySMSCodeStore()
	if rdb != nil {
		store = &redisSMSCodeStore{rdb: rdb}
	}
	return &SMSVerifier{
		cfg:    cfg,
		store:  store,
		client: &http.Client{Timeout: 10 * time.Second},
		logger: logger,
		now:    time.Now,
	}
}

func smsCodeKey(phone string) string     { return smsCodeKeyPrefix + phone }
func smsCooldownKey(phone string) string { return smsCooldownKeyPrefix + phone }
func smsAttemptKey(phone string) string  { return smsAttemptKeyPrefix + phone }

func smsDailyKey(phone string, day string) string {
	return smsDailyKeyPrefix + phone + ":" + day
}

// SendRegisterCode generates a 6-digit code, stores it and sends it through the
// configured gateway. It returns the cooldown (seconds) the caller should show.
func (v *SMSVerifier) SendRegisterCode(ctx context.Context, phone string) (int, error) {
	cfg := v.cfg.SMSConfig()
	if !cfg.Configured() {
		return 0, ErrSMSNotConfigured
	}
	if ttl, err := v.store.TTL(ctx, smsCooldownKey(phone)); err == nil && ttl > 0 {
		return 0, &SMSCooldownError{RetryAfter: int(math.Ceil(ttl.Seconds()))}
	}
	dailyKey := smsDailyKey(phone, v.now().Format("20060102"))
	if raw, err := v.store.Get(ctx, dailyKey); err == nil && raw != "" {
		if used, convErr := strconv.Atoi(strings.TrimSpace(raw)); convErr == nil && used >= cfg.DailyLimit {
			return 0, ErrSMSDailyLimit
		}
	}
	code, err := generateSMSCode()
	if err != nil {
		return 0, errors.New("生成验证码失败，请稍后重试")
	}
	codeTTL := time.Duration(cfg.CodeTTL) * time.Second
	if err := v.store.Set(ctx, smsCodeKey(phone), code, codeTTL); err != nil {
		return 0, errors.New("验证码保存失败，请稍后重试")
	}
	// Reserve the cooldown before calling the gateway so two concurrent sends
	// cannot both slip past the interval check.
	interval := time.Duration(cfg.SendInterval) * time.Second
	if err := v.store.Set(ctx, smsCooldownKey(phone), "1", interval); err != nil {
		_ = v.store.Del(ctx, smsCodeKey(phone))
		return 0, errors.New("验证码保存失败，请稍后重试")
	}
	content := buildSMSCodeContent(cfg, code)
	if err := v.send(ctx, cfg, phone, content); err != nil {
		// The message never left: release the cooldown so the user can retry,
		// and drop the code so it cannot be replayed.
		_ = v.store.Del(ctx, smsCodeKey(phone), smsCooldownKey(phone))
		if v.logger != nil {
			v.logger.Warn("短信验证码发送失败", zap.String("phone_tail", smsPhoneTail(phone)), zap.Error(err))
		}
		return 0, err
	}
	_, _ = v.store.Incr(ctx, dailyKey, 24*time.Hour)
	return cfg.SendInterval, nil
}

// VerifyRegisterCode checks a submitted code without consuming it (the caller
// consumes it only after the account row is created, so a username collision
// does not destroy the user's code). Wrong guesses share a per-phone budget;
// exceeding it burns the code.
func (v *SMSVerifier) VerifyRegisterCode(ctx context.Context, phone, code string) (bool, string) {
	cfg := v.cfg.SMSConfig()
	if !cfg.Configured() {
		return false, "短信服务尚未配置，请联系管理员"
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return false, "请输入短信验证码"
	}
	stored, err := v.store.Get(ctx, smsCodeKey(phone))
	if err != nil {
		return false, "系统繁忙，请稍后重试"
	}
	if stored == "" {
		return false, "验证码不正确或已过期，请重新获取"
	}
	if subtle.ConstantTimeCompare([]byte(stored), []byte(code)) == 1 {
		return true, ""
	}
	attempts, _ := v.store.Incr(ctx, smsAttemptKey(phone), time.Duration(cfg.CodeTTL)*time.Second)
	if attempts >= smsMaxVerifyAttempts {
		_ = v.store.Del(ctx, smsCodeKey(phone), smsAttemptKey(phone))
		return false, "验证码错误次数过多，请重新获取"
	}
	return false, "验证码不正确或已过期，请重新获取"
}

// ConsumeRegisterCode invalidates a code after a successful registration.
func (v *SMSVerifier) ConsumeRegisterCode(ctx context.Context, phone string) {
	_ = v.store.Del(ctx, smsCodeKey(phone), smsAttemptKey(phone))
}

type smsGatewayResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

var smsGatewayMessages = map[string]string{
	"01": "短信账号或密码不正确",
	"02": "短信接口参数错误",
	"03": "短信接口权限不足",
	"04": "短信接口资源不存在",
	"05": "短信服务器异常",
	"06": "短信余额不足",
	"07": "短信内容不能为空",
	"08": "手机号不能为空",
	"09": "扩展位超长",
	"10": "提交号码数超过上限",
	"11": "扩展位必须为数字",
	"12": "查询频率超限",
	"13": "手机号异常",
}

// send performs the HTTP POST to the 0654 SMS channel 3 endpoint:
//
//	POST {sms.api_url}  Content-Type: application/json
//	{"account":"...","pwd":"<32位 MD5>","mobiles":"138...","content":"..."}
//
// Response {"code":"00","message":"成功","data":{...}}. The documented password
// is already an MD5 digest; a plaintext value is hashed here so both styles
// work from the admin form.
func (v *SMSVerifier) send(ctx context.Context, cfg SMSConfig, phone, content string) error {
	pwd := strings.TrimSpace(cfg.Password)
	if !isMD5Hex(pwd) {
		sum := md5.Sum([]byte(pwd))
		pwd = hex.EncodeToString(sum[:])
	}
	payload, err := json.Marshal(map[string]string{
		"account": strings.TrimSpace(cfg.Account),
		"pwd":     pwd,
		"mobiles": phone,
		"content": content,
	})
	if err != nil {
		return errors.New("短信内容编码失败")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(cfg.APIURL), bytes.NewReader(payload))
	if err != nil {
		return errors.New("短信接口地址配置不正确")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Accept", "application/json")
	resp, err := v.client.Do(req)
	if err != nil {
		return errors.New("短信网关连接失败，请稍后重试")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("短信网关返回异常（HTTP %d）", resp.StatusCode)
	}
	var out smsGatewayResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return errors.New("短信网关返回格式异常")
	}
	if out.Code == "00" {
		return nil
	}
	msg := smsGatewayMessages[out.Code]
	if msg == "" {
		msg = strings.TrimSpace(out.Message)
	}
	if msg == "" {
		msg = "未知错误"
	}
	return fmt.Errorf("短信发送失败：%s", msg)
}

// buildSMSCodeContent renders the operator template and prepends the signature
// bracket (e.g. 【短网址】) when the template does not already carry one.
func buildSMSCodeContent(cfg SMSConfig, code string) string {
	template := strings.TrimSpace(cfg.Template)
	if template == "" {
		template = defaultSMSTemplate
	}
	minutes := int(math.Ceil(float64(cfg.CodeTTL) / 60.0))
	if minutes < 1 {
		minutes = 1
	}
	content := strings.ReplaceAll(template, "{code}", code)
	content = strings.ReplaceAll(content, "{minutes}", strconv.Itoa(minutes))
	sign := strings.TrimSpace(cfg.Sign)
	sign = strings.Trim(sign, "【】[]")
	if sign != "" && !strings.Contains(content, "【") {
		content = "【" + sign + "】" + content
	}
	return content
}

func generateSMSCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func isMD5Hex(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// smsPhoneTail keeps log lines useful without recording the full phone number.
func smsPhoneTail(phone string) string {
	if len(phone) <= 4 {
		return phone
	}
	return phone[len(phone)-4:]
}
