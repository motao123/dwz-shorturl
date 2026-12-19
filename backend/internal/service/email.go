package service

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"sync"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"

	"go.uber.org/zap"
)

const (
	// defaultSMTPTimeout bounds every blocking network step of an SMTP send
	// (dial, TLS handshake, conversation). Without it a black-holed SMTP host
	// could hold an HTTP request open until the OS TCP timeout.
	defaultSMTPTimeout = 8 * time.Second
	// defaultMailQueueSize bounds the legacy in-memory async queue; when full
	// Enqueue fails fast instead of spawning unbounded goroutines.
	defaultMailQueueSize = 256
	// defaultMailWorkers / defaultMailMaxAttempts / defaultMailRetryDelay define
	// the bounded retry policy for queued (non-request-path) mail.
	defaultMailWorkers     = 2
	defaultMailMaxAttempts = 3
	defaultMailRetryDelay  = 2 * time.Second

	// Durable outbox tuning: poll every few seconds, back off 30s/60s/… capped
	// at 30m, and purge terminal rows after 30 days.
	defaultOutboxPollInterval = 3 * time.Second
	defaultOutboxRetryBase    = 30 * time.Second
	maxOutboxBackoff          = 30 * time.Minute
	defaultMailRetention      = 30 * 24 * time.Hour
)

type mailJob struct {
	to      string
	subject string
	body    string
}

// EmailService sends outbound mail (verification, password reset, expiry
// reminders, violation feedback) over SMTP. Both implicit TLS (port 465) and
// STARTTLS (587) are supported.
type EmailService struct {
	cfg    config.SMTPConfig
	logger *zap.Logger

	// provider resolves the effective SMTP configuration on every send so admin
	// UI changes take effect without a restart. nil keeps the static cfg.
	provider func() config.SMTPConfig

	// timeout / maxAttempts / retryDelay are fields (not consts) so tests can
	// exercise the deadline and retry paths without sleeping for seconds.
	timeout     time.Duration
	maxAttempts int
	retryDelay  time.Duration

	// Durable outbox (nil = legacy in-memory queue). When wired, Enqueue writes
	// a pending row first and the worker retries from the database, so pending
	// reminders survive a restart and every attempt is visible on the monitor.
	outbox          repository.EmailOutboxRepo
	pollInterval    time.Duration
	outboxRetryBase time.Duration
	nowFn           func() time.Time
	wake            chan struct{}

	// sendFn overrides network delivery in tests; nil selects sendSMTP.
	sendFn func(to, subject, body string) error

	queue     chan mailJob
	startOnce sync.Once
}

func NewEmailService(cfg config.SMTPConfig, logger *zap.Logger) *EmailService {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &EmailService{
		cfg:             cfg,
		logger:          logger,
		timeout:         defaultSMTPTimeout,
		maxAttempts:     defaultMailMaxAttempts,
		retryDelay:      defaultMailRetryDelay,
		outboxRetryBase: defaultOutboxRetryBase,
		wake:            make(chan struct{}, 1),
		queue:           make(chan mailJob, defaultMailQueueSize),
	}
}

// WithConfigProvider wires a live resolver (RuntimeConfig.SMTP). The returned
// configuration is authoritative for each send; nil keeps the static config.
func (s *EmailService) WithConfigProvider(fn func() config.SMTPConfig) *EmailService {
	s.provider = fn
	return s
}

// WithOutbox attaches the durable delivery store. Must be called before Start.
func (s *EmailService) WithOutbox(repo repository.EmailOutboxRepo) *EmailService {
	s.outbox = repo
	return s
}

func (s *EmailService) currentConfig() config.SMTPConfig {
	if s.provider != nil {
		return s.provider()
	}
	return s.cfg
}

func (s *EmailService) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *EmailService) attemptsLimit() int {
	if s.maxAttempts > 0 {
		return s.maxAttempts
	}
	return defaultMailMaxAttempts
}

// Enabled reports whether SMTP is configured.
func (s *EmailService) Enabled() bool {
	c := s.currentConfig()
	return c.Host != "" && c.User != "" && c.Password != ""
}

// DefaultRecipient returns the address a "send test mail" action targets when
// the operator leaves the recipient blank: the configured From, else the login
// account. Empty when SMTP is not configured.
func (s *EmailService) DefaultRecipient() string {
	c := s.currentConfig()
	if c.From != "" {
		return c.From
	}
	return c.User
}

// validateMail rejects header-injection attempts before anything is queued or
// dialed. CR/LF in recipient or subject would let an attacker forge headers.
func validateMail(to, subject string) error {
	if strings.ContainsAny(to, "\r\n") || strings.ContainsAny(subject, "\r\n") {
		return fmt.Errorf("invalid email header value")
	}
	if strings.TrimSpace(to) == "" {
		return fmt.Errorf("empty recipient")
	}
	return nil
}

func normalizeMailKind(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "" {
		return "generic"
	}
	if len(k) > 32 {
		k = k[:32]
	}
	return k
}

func trimMailError(msg string) string {
	r := []rune(msg)
	if len(r) <= 480 {
		return msg
	}
	return string(r[:480])
}

// Start launches the background workers. With an outbox the worker polls the
// database (recovering pending rows after a restart); without one it starts the
// legacy in-memory queue consumers.
func (s *EmailService) Start() {
	s.startOnce.Do(func() {
		if s.outbox != nil {
			go s.outboxLoop()
			return
		}
		for i := 0; i < defaultMailWorkers; i++ {
			go s.worker()
		}
	})
}

// Send delivers a UTF-8 plain-text email synchronously. The whole SMTP exchange
// is bounded by the service timeout so request handlers cannot hang on a slow
// or unreachable mail server. Use Enqueue for bulk/non-request-path mail.
func (s *EmailService) Send(to, subject, body string) error {
	return s.SendKind("generic", to, subject, body)
}

// SendKind is Send with a business kind recorded in the delivery log
// (test_mail / verification / password_reset / violation_feedback / generic).
func (s *EmailService) SendKind(kind, to, subject, body string) error {
	if !s.Enabled() {
		return fmt.Errorf("smtp not configured")
	}
	if err := validateMail(to, subject); err != nil {
		return err
	}
	err := s.deliver(to, subject, body)
	s.recordSync(kind, to, subject, err)
	return err
}

// recordSync persists one terminal row for a synchronous send. Store failures
// are logged, never propagated: a logging outage must not fail login mail.
func (s *EmailService) recordSync(kind, to, subject string, sendErr error) {
	if s.outbox == nil {
		return
	}
	now := s.now()
	d := &model.EmailDelivery{
		Kind:        normalizeMailKind(kind),
		Recipient:   to,
		Subject:     subject,
		Status:      "sent",
		Attempts:    1,
		MaxAttempts: 1,
		SentAt:      &now,
	}
	if sendErr != nil {
		d.Status = "failed"
		d.SentAt = nil
		d.LastError = trimMailError(sendErr.Error())
	}
	if err := s.outbox.Create(d); err != nil {
		s.logger.Warn("record mail delivery failed", zap.String("kind", d.Kind), zap.Error(err))
	}
}

// Enqueue schedules an email for asynchronous delivery with bounded retries.
// With an outbox the row is persisted first (survives restarts). Without one it
// uses the legacy bounded in-memory queue.
func (s *EmailService) Enqueue(to, subject, body string) error {
	return s.EnqueueKind("generic", to, subject, body)
}

// EnqueueKind is Enqueue with a business kind recorded on the delivery row.
func (s *EmailService) EnqueueKind(kind, to, subject, body string) error {
	if !s.Enabled() {
		return fmt.Errorf("smtp not configured")
	}
	if err := validateMail(to, subject); err != nil {
		return err
	}
	s.Start()
	if s.outbox != nil {
		now := s.now()
		d := &model.EmailDelivery{
			Kind:          normalizeMailKind(kind),
			Recipient:     to,
			Subject:       subject,
			Body:          body,
			Status:        "pending",
			MaxAttempts:   s.attemptsLimit(),
			NextAttemptAt: &now,
		}
		if err := s.outbox.Create(d); err != nil {
			return fmt.Errorf("enqueue mail: %w", err)
		}
		select {
		case s.wake <- struct{}{}:
		default:
		}
		return nil
	}
	select {
	case s.queue <- mailJob{to: to, subject: subject, body: body}:
		return nil
	default:
		return fmt.Errorf("mail queue is full")
	}
}

// outboxLoop processes due rows, wakes immediately on new work and purges old
// terminal rows once an hour.
func (s *EmailService) outboxLoop() {
	interval := s.pollInterval
	if interval <= 0 {
		interval = defaultOutboxPollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var lastPurge time.Time
	for {
		s.processOutboxBatch()
		now := s.now()
		if now.Sub(lastPurge) >= time.Hour {
			if _, err := s.outbox.DeleteOlderThan(now.Add(-defaultMailRetention)); err != nil {
				s.logger.Warn("mail outbox purge failed", zap.Error(err))
			}
			lastPurge = now
		}
		select {
		case <-s.wake:
		case <-ticker.C:
		}
	}
}

func (s *EmailService) processOutboxBatch() {
	rows, err := s.outbox.ClaimDue(s.now(), 10)
	if err != nil {
		s.logger.Error("claim mail outbox failed", zap.Error(err))
		return
	}
	for _, row := range rows {
		max := row.MaxAttempts
		if max <= 0 {
			max = s.attemptsLimit()
		}
		if row.Attempts > max {
			_ = s.outbox.MarkFailed(row.ID, "超过最大重试次数")
			continue
		}
		sendErr := s.deliver(row.Recipient, row.Subject, row.Body)
		if sendErr == nil {
			if merr := s.outbox.MarkSent(row.ID, s.now()); merr != nil {
				s.logger.Warn("mark mail sent failed", zap.Uint64("id", row.ID), zap.Error(merr))
			}
			s.logger.Debug("outbox email delivered",
				zap.String("kind", row.Kind),
				zap.String("to", maskEmail(row.Recipient)),
				zap.Int("attempts", row.Attempts))
			continue
		}
		if row.Attempts >= max {
			if merr := s.outbox.MarkFailed(row.ID, sendErr.Error()); merr != nil {
				s.logger.Warn("mark mail failed error", zap.Uint64("id", row.ID), zap.Error(merr))
			}
			s.logger.Error("outbox email failed permanently",
				zap.String("kind", row.Kind),
				zap.String("to", maskEmail(row.Recipient)),
				zap.Int("attempts", row.Attempts),
				zap.Error(sendErr))
			continue
		}
		base := s.outboxRetryBase
		if base <= 0 {
			base = defaultOutboxRetryBase
		}
		delay := base * time.Duration(1<<uint(row.Attempts-1))
		if delay > maxOutboxBackoff {
			delay = maxOutboxBackoff
		}
		if merr := s.outbox.MarkRetry(row.ID, s.now().Add(delay), sendErr.Error()); merr != nil {
			s.logger.Warn("mark mail retry failed", zap.Uint64("id", row.ID), zap.Error(merr))
		}
		s.logger.Warn("outbox email retry scheduled",
			zap.String("kind", row.Kind),
			zap.String("to", maskEmail(row.Recipient)),
			zap.Int("attempts", row.Attempts),
			zap.Duration("delay", delay),
			zap.Error(sendErr))
	}
	if len(rows) >= 10 {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

func (s *EmailService) worker() {
	for job := range s.queue {
		var err error
		for attempt := 1; attempt <= s.attemptsLimit(); attempt++ {
			if err = s.deliver(job.to, job.subject, job.body); err == nil {
				break
			}
			if attempt < s.attemptsLimit() {
				time.Sleep(s.retryDelay * time.Duration(1<<uint(attempt-1)))
			}
		}
		if err != nil {
			s.logger.Error("async email failed permanently",
				zap.String("to", maskEmail(job.to)),
				zap.Int("attempts", s.attemptsLimit()),
				zap.Error(err))
		} else {
			s.logger.Debug("async email delivered", zap.String("to", maskEmail(job.to)))
		}
	}
}

func (s *EmailService) deliver(to, subject, body string) error {
	if s.sendFn != nil {
		return s.sendFn(to, subject, body)
	}
	return s.sendSMTP(to, subject, body)
}

func (s *EmailService) message(c config.SMTPConfig, to, subject, body string) string {
	fromName := strings.NewReplacer("\r", "", "\n", "").Replace(c.FromName)
	if fromName == "" {
		fromName = c.From
	}
	from := fmt.Sprintf("%s <%s>", fromName, c.From)
	header := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n",
		from, to, subject)
	return header + body
}

// sendSMTP dials with a deadline, negotiates TLS (implicit or STARTTLS) and
// completes the SMTP transaction. Every blocking step shares the same deadline.
func (s *EmailService) sendSMTP(to, subject, body string) error {
	c := s.currentConfig()
	host := c.Host
	port := c.Port
	if port == 0 {
		port = 465
	}
	timeout := s.timeout
	if timeout <= 0 {
		timeout = defaultSMTPTimeout
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := &net.Dialer{Timeout: timeout}
	raw, err := dialer.Dial("tcp", addr)
	if err != nil {
		return fmt.Errorf("smtp dial: %w", err)
	}
	defer raw.Close()
	if err := raw.SetDeadline(time.Now().Add(timeout)); err != nil {
		return fmt.Errorf("smtp deadline: %w", err)
	}

	tlsCfg := &tls.Config{ServerName: host}
	useImplicitTLS := c.SSL || port == 465
	var conn net.Conn = raw
	if useImplicitTLS {
		tlsConn := tls.Client(raw, tlsCfg)
		if err := tlsConn.Handshake(); err != nil {
			return fmt.Errorf("smtp tls handshake: %w", err)
		}
		conn = tlsConn
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("smtp hello: %w", err)
	}
	defer client.Close()

	if !useImplicitTLS {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsCfg); err != nil {
				return fmt.Errorf("smtp starttls: %w", err)
			}
		}
	}
	if err := client.Auth(smtp.PlainAuth("", c.User, c.Password, host)); err != nil {
		return fmt.Errorf("smtp auth: %w", err)
	}
	if err := client.Mail(c.From); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("smtp rcpt to: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := w.Write([]byte(s.message(c, to, subject, body))); err != nil {
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp finish: %w", err)
	}
	_ = client.Quit()
	return nil
}

// MailDeliveryView is the admin-facing delivery row: recipient is masked and
// the body is never exposed (it may hold password-reset or verification links).
type MailDeliveryView struct {
	ID        uint64     `json:"id"`
	Kind      string     `json:"kind"`
	Recipient string     `json:"recipient"`
	Subject   string     `json:"subject"`
	Status    string     `json:"status"`
	Attempts  int        `json:"attempts"`
	LastError string     `json:"last_error,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	SentAt    *time.Time `json:"sent_at,omitempty"`
}

// MailDeliverySummary powers the monitor card: counts plus the latest rows.
type MailDeliverySummary struct {
	Enabled         bool               `json:"enabled"`
	OutboxAvailable bool               `json:"outbox_available"`
	Pending         int64              `json:"pending"`
	Sending         int64              `json:"sending"`
	Sent24h         int64              `json:"sent_24h"`
	Failed24h       int64              `json:"failed_24h"`
	LastSentAt      *time.Time         `json:"last_sent_at,omitempty"`
	Recent          []MailDeliveryView `json:"recent"`
}

// OutboxSummary returns aggregate delivery counts and recent rows. When no
// store is wired (unit tests / minimal setups) it reports the SMTP state only.
func (s *EmailService) OutboxSummary(limit int) (*MailDeliverySummary, error) {
	sum := &MailDeliverySummary{Enabled: s.Enabled(), OutboxAvailable: s.outbox != nil, Recent: []MailDeliveryView{}}
	if s.outbox == nil {
		return sum, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	st, err := s.outbox.Stats(s.now())
	if err != nil {
		return nil, err
	}
	sum.Pending, sum.Sending = st.Pending, st.Sending
	sum.Sent24h, sum.Failed24h, sum.LastSentAt = st.Sent24h, st.Failed24h, st.LastSentAt
	rows, err := s.outbox.ListRecent(limit)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		sum.Recent = append(sum.Recent, MailDeliveryView{
			ID:        row.ID,
			Kind:      row.Kind,
			Recipient: maskEmail(row.Recipient),
			Subject:   row.Subject,
			Status:    row.Status,
			Attempts:  row.Attempts,
			LastError: row.LastError,
			CreatedAt: row.CreatedAt,
			UpdatedAt: row.UpdatedAt,
			SentAt:    row.SentAt,
		})
	}
	return sum, nil
}

// OutboxMetrics exports the counters consumed by /metrics. ok=false when the
// outbox is unavailable (no DB), so callers omit the gauges entirely.
func (s *EmailService) OutboxMetrics(now time.Time) (pending, failed24h, sent24h int64, lastSent *time.Time, ok bool) {
	if s.outbox == nil {
		return 0, 0, 0, nil, false
	}
	st, err := s.outbox.Stats(now)
	if err != nil {
		return 0, 0, 0, nil, false
	}
	return st.Pending + st.Sending, st.Failed24h, st.Sent24h, st.LastSentAt, true
}

// maskEmail hides the middle of an address for logs and monitor rows.
func maskEmail(e string) string {
	at := strings.LastIndex(e, "@")
	if at <= 1 {
		return e
	}
	return e[:1] + "***" + e[at:]
}
