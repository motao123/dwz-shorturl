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
	"sync/atomic"
	"time"

	"github.com/go-redis/redis/v8"
	"go.uber.org/zap"
)

// v1.33 SMS verification (0654 SMS channel 3).
//
// The gateway speaks HTTPS POST (JSON body) with a shared account and an
// MD5-hashed password; plain HTTP is accepted only for loopback test servers
// and redirects are never followed (v1.34). Because SIM verification is the
// only gate between the internet and account creation when "强制手机号注册" is
// on, the verification state lives in Redis (not memory) with explicit
// cooldown / per-phone daily caps / a site-wide daily budget and a per-code
// attempt budget.
const (
	smsCodeKeyPrefix         = "sms:code:"
	smsResetCodeKeyPrefix    = "sms:reset:code:"
	smsCooldownKeyPrefix     = "sms:cooldown:"
	smsDailyKeyPrefix        = "sms:daily:"
	smsGlobalKeyPrefix       = "sms:global:"
	smsAttemptKeyPrefix      = "sms:attempt:"
	smsResetAttemptKeyPrefix = "sms:reset:attempt:"
	// smsMaxVerifyAttempts is the wrong-code budget before the code is burned.
	smsMaxVerifyAttempts = 5
)

// smsCompareAndDeleteScript atomically deletes a verification code only when
// the stored value still equals the submitted one. A plain GET+DEL pair is a
// check-then-act race: two concurrent registrations with the same code could
// both pass and create two accounts from one SMS. Redis executes this Lua
// script atomically; the in-memory store gets the same guarantee from its mutex.
var smsCompareAndDeleteScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0
`)

// smsDecrScript decrements a budget counter and removes it when it reaches zero
// (or below). Doing the clamp inside one Lua call avoids a check-then-DEL race
// where a concurrent INCR could be deleted along with the stale zero counter.
var smsDecrScript = redis.NewScript(`
local n = redis.call('DECR', KEYS[1])
if n <= 0 then
  redis.call('DEL', KEYS[1])
  return 0
end
return n
`)

var (
	// ErrSMSNotConfigured is returned when the gateway is disabled or missing
	// its account / password / endpoint.
	ErrSMSNotConfigured = errors.New("短信服务尚未配置")
	// ErrSMSDailyLimit is returned when the per-phone daily budget is exhausted.
	ErrSMSDailyLimit = errors.New("该手机号今日短信发送次数已达上限，请明天再试")
	// ErrSMSGlobalBudget is returned when the site-wide daily SMS budget
	// (sms.global_daily_limit) is exhausted. Registration and password-reset
	// codes share this budget so neither flow can drain the other's allowance.
	ErrSMSGlobalBudget = errors.New("今日短信发送总量已达上限，请明天再试")
	// chinaMobilePattern matches mainland China mobile numbers (11 digits).
	chinaMobilePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)
)

// Process-wide SMS delivery counters exported on /metrics. They live at package
// level because the verifier is created per handler while /metrics only holds
// the metrics handler; the task explicitly wants the service layer to count so
// registration and password-reset sends share one view.
var (
	smsSentTotal           atomic.Int64
	smsSendFailedTotal     atomic.Int64
	smsBudgetRejectedTotal atomic.Int64
)

// SMSMetricsSnapshot returns the SMS counters as (sent, sendFailed,
// budgetRejected). They are monotonic totals since process start.
func SMSMetricsSnapshot() (sent, sendFailed, budgetRejected int64) {
	return smsSentTotal.Load(), smsSendFailedTotal.Load(), smsBudgetRejectedTotal.Load()
}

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
	// SetNX atomically sets key=value with ttl only when key does not already
	// exist (Redis SET NX / SETNX), returning true to the one caller that
	// acquired it. It is used to reserve the per-phone send cooldown before any
	// other work, so concurrent requests for the same phone cannot all pass a
	// read-then-write TTL check.
	SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error)
	Get(ctx context.Context, key string) (string, error)
	Del(ctx context.Context, keys ...string) error
	Incr(ctx context.Context, key string, ttl time.Duration) (int64, error)
	// Decr releases a previously reserved increment (for example when the SMS
	// gateway rejects the message). Implementations clamp at zero and drop a
	// key that would otherwise linger at or below zero.
	Decr(ctx context.Context, key string) (int64, error)
	TTL(ctx context.Context, key string) (time.Duration, error)
	// CompareAndDelete removes key only when its current value equals expected.
	// It must be atomic: concurrent callers racing on the same verification
	// code must observe exactly one success.
	CompareAndDelete(ctx context.Context, key, expected string) (bool, error)
}

type redisSMSCodeStore struct {
	rdb *redis.Client
}

func (s *redisSMSCodeStore) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	return s.rdb.Set(ctx, key, value, ttl).Err()
}

func (s *redisSMSCodeStore) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	return s.rdb.SetNX(ctx, key, value, ttl).Result()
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

func (s *redisSMSCodeStore) Decr(ctx context.Context, key string) (int64, error) {
	n, err := smsDecrScript.Run(ctx, s.rdb, []string{key}).Int64()
	if err != nil {
		return 0, err
	}
	return n, nil
}

func (s *redisSMSCodeStore) CompareAndDelete(ctx context.Context, key, expected string) (bool, error) {
	n, err := smsCompareAndDeleteScript.Run(ctx, s.rdb, []string{key}, expected).Int64()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return false, nil
		}
		return false, err
	}
	return n == 1, nil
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

func (s *memorySMSCodeStore) SetNX(_ context.Context, key, value string, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.live(key) != nil {
		return false, nil
	}
	s.m[key] = &smsMemEntry{value: value, expiry: time.Now().Add(ttl)}
	return true, nil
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

func (s *memorySMSCodeStore) Decr(_ context.Context, key string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.live(key)
	if e == nil {
		return 0, nil
	}
	n, _ := strconv.ParseInt(e.value, 10, 64)
	n--
	if n <= 0 {
		delete(s.m, key)
		return 0, nil
	}
	e.value = strconv.FormatInt(n, 10)
	return n, nil
}

func (s *memorySMSCodeStore) CompareAndDelete(_ context.Context, key, expected string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.live(key)
	if e == nil {
		return false, nil
	}
	if subtle.ConstantTimeCompare([]byte(e.value), []byte(expected)) != 1 {
		return false, nil
	}
	delete(s.m, key)
	return true, nil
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
// verify, consume) for the registration and password-reset flows.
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
		cfg:   cfg,
		store: store,
		client: &http.Client{
			Timeout: 10 * time.Second,
			// Never follow redirects: a 3xx from the gateway could downgrade
			// HTTPS to plain HTTP or forward credentials to another host. A
			// redirect is surfaced as a non-200 response (send failure).
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		logger: logger,
		now:    time.Now,
	}
}

func smsCodeKey(phone string) string         { return smsCodeKeyPrefix + phone }
func smsResetCodeKey(phone string) string    { return smsResetCodeKeyPrefix + phone }
func smsCooldownKey(phone string) string     { return smsCooldownKeyPrefix + phone }
func smsAttemptKey(phone string) string      { return smsAttemptKeyPrefix + phone }
func smsResetAttemptKey(phone string) string { return smsResetAttemptKeyPrefix + phone }

func smsDailyKey(phone string, day string) string {
	return smsDailyKeyPrefix + phone + ":" + day
}

func smsGlobalKey(day string) string { return smsGlobalKeyPrefix + day }

// smsCodeKeys returns the code and wrong-attempt keys for one flow.
// Registration and password-reset codes live under separate keys so requesting
// a reset code cannot invalidate a registration code (or vice versa); the
// cooldown, per-phone daily limit and site-wide budget are shared by design.
func smsCodeKeys(phone string, reset bool) (codeKey, attemptKey string) {
	if reset {
		return smsResetCodeKey(phone), smsResetAttemptKey(phone)
	}
	return smsCodeKey(phone), smsAttemptKey(phone)
}

// SendRegisterCode generates a 6-digit code, stores it and sends it through the
// configured gateway. It returns the cooldown (seconds) the caller should show.
func (v *SMSVerifier) SendRegisterCode(ctx context.Context, phone string) (int, error) {
	return v.sendCode(ctx, phone, false)
}

// SendResetCode sends a password-reset verification code. It shares the
// cooldown, per-phone daily limit and site-wide daily budget with registration
// sends, but keeps its code and wrong-attempt counters under independent keys.
func (v *SMSVerifier) SendResetCode(ctx context.Context, phone string) (int, error) {
	return v.sendCode(ctx, phone, true)
}

// sendCode acquires the per-phone cooldown atomically before doing anything
// else, then reserves the per-phone daily slot and the site-wide daily budget.
// Every failure after the cooldown reservation releases it (and any quota
// slot), so a rejected or failed send never leaves a cooldown behind.
func (v *SMSVerifier) sendCode(ctx context.Context, phone string, reset bool) (int, error) {
	cfg := v.cfg.SMSConfig()
	if !cfg.Configured() {
		return 0, ErrSMSNotConfigured
	}
	// Reserve the cooldown with an atomic set-if-absent. The old TTL-read
	// followed by a later Set was a check-then-act race: concurrent requests
	// for the same phone could all read "no cooldown" and all reach the
	// gateway. SetNX makes exactly one concurrent caller the winner.
	cooldownKey := smsCooldownKey(phone)
	interval := time.Duration(cfg.SendInterval) * time.Second
	acquired, err := v.store.SetNX(ctx, cooldownKey, "1", interval)
	if err != nil {
		// Fail closed: without a cooldown reservation we cannot bound sends.
		return 0, errors.New("短信服务暂时不可用，请稍后重试")
	}
	if !acquired {
		retryAfter := cfg.SendInterval
		if ttl, ttlErr := v.store.TTL(ctx, cooldownKey); ttlErr == nil && ttl > 0 {
			retryAfter = int(math.Ceil(ttl.Seconds()))
		}
		if retryAfter < 1 {
			retryAfter = 1
		}
		return 0, &SMSCooldownError{RetryAfter: retryAfter}
	}
	// This request owns the cooldown slot from here on. Every failure path
	// below must release it — including daily-limit and budget rejections —
	// otherwise the user would be locked out for a message that was never
	// sent. A defer keeps that guarantee even for future early returns.
	sent := false
	defer func() {
		if !sent {
			_ = v.store.Del(ctx, cooldownKey)
		}
	}()
	day := v.now().Format("20060102")
	dailyKey := smsDailyKey(phone, day)
	// Per-phone daily cap: reserve one slot with an atomic INCR before doing
	// anything observable. The slot is released below if the send cannot be
	// completed, so only messages that actually reached the gateway count.
	usedPhone, err := v.store.Incr(ctx, dailyKey, 24*time.Hour)
	if err != nil {
		return 0, errors.New("短信服务暂时不可用，请稍后重试")
	}
	if usedPhone > int64(cfg.DailyLimit) {
		_, _ = v.store.Decr(ctx, dailyKey)
		return 0, ErrSMSDailyLimit
	}

	// Site-wide daily budget: INCR is atomic and anything above the limit is
	// released again immediately. The reservation is held until the gateway
	// accepts the message (or released on any failure below), so concurrent
	// sends can never collectively exceed the configured budget.
	budgetKey := ""
	releaseQuota := func() {
		if _, err := v.store.Decr(ctx, dailyKey); err != nil && v.logger != nil {
			v.logger.Warn("释放短信单号日限失败", zap.Error(err))
		}
		if budgetKey == "" {
			return
		}
		if _, err := v.store.Decr(ctx, budgetKey); err != nil && v.logger != nil {
			v.logger.Warn("释放短信全站预算失败", zap.Error(err))
		}
	}
	if cfg.GlobalDailyLimit > 0 {
		budgetKey = smsGlobalKey(day)
		used, err := v.store.Incr(ctx, budgetKey, 24*time.Hour)
		if err != nil {
			releaseQuota()
			return 0, errors.New("短信服务暂时不可用，请稍后重试")
		}
		if used > int64(cfg.GlobalDailyLimit) {
			_, _ = v.store.Decr(ctx, budgetKey)
			budgetKey = ""
			releaseQuota()
			smsBudgetRejectedTotal.Add(1)
			return 0, ErrSMSGlobalBudget
		}
	}

	code, err := generateSMSCode()
	if err != nil {
		releaseQuota()
		return 0, errors.New("生成验证码失败，请稍后重试")
	}
	codeKey, attemptKey := smsCodeKeys(phone, reset)
	codeTTL := time.Duration(cfg.CodeTTL) * time.Second
	if err := v.store.Set(ctx, codeKey, code, codeTTL); err != nil {
		releaseQuota()
		return 0, errors.New("验证码保存失败，请稍后重试")
	}
	// A fresh code restarts the wrong-guess budget so a previous half-used
	// attempt counter cannot shorten the new code's life.
	_ = v.store.Del(ctx, attemptKey)
	content := buildSMSCodeContent(cfg, code)
	if err := v.send(ctx, cfg, phone, content); err != nil {
		// The message never left: drop the code so it cannot be replayed, and
		// release the daily/budget slots. The deferred cleanup releases the
		// cooldown.
		_ = v.store.Del(ctx, codeKey)
		releaseQuota()
		smsSendFailedTotal.Add(1)
		if v.logger != nil {
			v.logger.Warn("短信验证码发送失败",
				zap.String("phone_tail", smsPhoneTail(phone)),
				zap.String("flow", smsFlowName(reset)),
				zap.Error(err))
		}
		return 0, err
	}
	smsSentTotal.Add(1)
	sent = true
	return cfg.SendInterval, nil
}

func smsFlowName(reset bool) string {
	if reset {
		return "reset"
	}
	return "register"
}

// VerifyRegisterCode checks a submitted code without consuming it (the caller
// consumes it atomically right before creating the account). Wrong guesses
// share a per-phone budget; exceeding it burns the code.
func (v *SMSVerifier) VerifyRegisterCode(ctx context.Context, phone, code string) (bool, string) {
	return v.verifyCode(ctx, phone, code, false)
}

// VerifyResetCode checks a password-reset code without consuming it. It uses
// the reset code/attempt keys and the same messages and attempt limit as
// VerifyRegisterCode.
func (v *SMSVerifier) VerifyResetCode(ctx context.Context, phone, code string) (bool, string) {
	return v.verifyCode(ctx, phone, code, true)
}

func (v *SMSVerifier) verifyCode(ctx context.Context, phone, code string, reset bool) (bool, string) {
	cfg := v.cfg.SMSConfig()
	if !cfg.Configured() {
		return false, "短信服务尚未配置，请联系管理员"
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return false, "请输入短信验证码"
	}
	codeKey, attemptKey := smsCodeKeys(phone, reset)
	stored, err := v.store.Get(ctx, codeKey)
	if err != nil {
		return false, "系统繁忙，请稍后重试"
	}
	if stored == "" {
		return false, "验证码不正确或已过期，请重新获取"
	}
	if subtle.ConstantTimeCompare([]byte(stored), []byte(code)) == 1 {
		return true, ""
	}
	attempts, _ := v.store.Incr(ctx, attemptKey, time.Duration(cfg.CodeTTL)*time.Second)
	if attempts >= smsMaxVerifyAttempts {
		_ = v.store.Del(ctx, codeKey, attemptKey)
		return false, "验证码错误次数过多，请重新获取"
	}
	return false, "验证码不正确或已过期，请重新获取"
}

// ConsumeRegisterCode invalidates a registration code unconditionally. Kept for
// callers that have already proven ownership; new code should prefer
// ConsumeRegisterCodeIfMatches so the check and the delete are one atomic step.
func (v *SMSVerifier) ConsumeRegisterCode(ctx context.Context, phone string) {
	codeKey, attemptKey := smsCodeKeys(phone, false)
	_ = v.store.Del(ctx, codeKey, attemptKey)
}

// ConsumeRegisterCodeIfMatches atomically consumes the registration code only
// if it still equals code. When several requests race with the same code,
// exactly one gets true; the rest must not create an account.
func (v *SMSVerifier) ConsumeRegisterCodeIfMatches(ctx context.Context, phone, code string) bool {
	return v.consumeCodeIfMatches(ctx, phone, code, false)
}

// ConsumeResetCodeIfMatches is the password-reset counterpart of
// ConsumeRegisterCodeIfMatches.
func (v *SMSVerifier) ConsumeResetCodeIfMatches(ctx context.Context, phone, code string) bool {
	return v.consumeCodeIfMatches(ctx, phone, code, true)
}

func (v *SMSVerifier) consumeCodeIfMatches(ctx context.Context, phone, code string, reset bool) bool {
	code = strings.TrimSpace(code)
	if code == "" {
		return false
	}
	codeKey, attemptKey := smsCodeKeys(phone, reset)
	ok, err := v.store.CompareAndDelete(ctx, codeKey, code)
	if err != nil || !ok {
		return false
	}
	_ = v.store.Del(ctx, attemptKey)
	return true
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
	apiURL := strings.TrimSpace(cfg.APIURL)
	if err := ValidateSMSAPIURL(apiURL); err != nil {
		// Runtime guard in addition to the save-time validation: a legacy row
		// saved with the old public HTTP IP must never receive credentials.
		return errors.New("短信接口地址配置不正确：必须使用 HTTPS（仅本地回环地址测试时允许 HTTP）")
	}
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
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(payload))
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
