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

	"go.uber.org/zap"
)

const (
	// defaultSMTPTimeout bounds every blocking network step of an SMTP send
	// (dial, TLS handshake, conversation). Without it a black-holed SMTP host
	// could hold an HTTP request open until the OS TCP timeout.
	defaultSMTPTimeout = 8 * time.Second
	// defaultMailQueueSize bounds the async reminder queue; when full Enqueue
	// fails fast instead of spawning unbounded goroutines.
	defaultMailQueueSize = 256
	// defaultMailWorkers / defaultMailMaxAttempts / defaultMailRetryDelay define
	// the bounded retry policy for queued (non-request-path) mail.
	defaultMailWorkers     = 2
	defaultMailMaxAttempts = 3
	defaultMailRetryDelay  = 2 * time.Second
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
		cfg:         cfg,
		logger:      logger,
		timeout:     defaultSMTPTimeout,
		maxAttempts: defaultMailMaxAttempts,
		retryDelay:  defaultMailRetryDelay,
		queue:       make(chan mailJob, defaultMailQueueSize),
	}
}

// WithConfigProvider wires a live resolver (RuntimeConfig.SMTP). The returned
// configuration is authoritative for each send; nil keeps the static config.
func (s *EmailService) WithConfigProvider(fn func() config.SMTPConfig) *EmailService {
	s.provider = fn
	return s
}

func (s *EmailService) currentConfig() config.SMTPConfig {
	if s.provider != nil {
		return s.provider()
	}
	return s.cfg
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

// Send delivers a UTF-8 plain-text email synchronously. The whole SMTP exchange
// is bounded by the service timeout so request handlers cannot hang on a slow
// or unreachable mail server. Use Enqueue for bulk/non-request-path mail.
func (s *EmailService) Send(to, subject, body string) error {
	if !s.Enabled() {
		return fmt.Errorf("smtp not configured")
	}
	if err := validateMail(to, subject); err != nil {
		return err
	}
	return s.deliver(to, subject, body)
}

// Enqueue schedules an email for asynchronous delivery with bounded retries.
// It returns immediately; a full queue or unconfigured SMTP returns an error so
// callers can count/notice dropped messages instead of blocking.
func (s *EmailService) Enqueue(to, subject, body string) error {
	if !s.Enabled() {
		return fmt.Errorf("smtp not configured")
	}
	if err := validateMail(to, subject); err != nil {
		return err
	}
	s.startOnce.Do(func() {
		for i := 0; i < defaultMailWorkers; i++ {
			go s.worker()
		}
	})
	select {
	case s.queue <- mailJob{to: to, subject: subject, body: body}:
		return nil
	default:
		return fmt.Errorf("mail queue is full")
	}
}

func (s *EmailService) worker() {
	for job := range s.queue {
		var err error
		for attempt := 1; attempt <= s.maxAttempts; attempt++ {
			if err = s.deliver(job.to, job.subject, job.body); err == nil {
				break
			}
			if attempt < s.maxAttempts {
				time.Sleep(s.retryDelay * time.Duration(1<<uint(attempt-1)))
			}
		}
		if err != nil {
			s.logger.Error("async email failed permanently",
				zap.String("to", maskEmail(job.to)),
				zap.Int("attempts", s.maxAttempts),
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

// maskEmail hides the middle of an address for logs.
func maskEmail(e string) string {
	at := strings.LastIndex(e, "@")
	if at <= 1 {
		return e
	}
	return e[:1] + "***" + e[at:]
}
