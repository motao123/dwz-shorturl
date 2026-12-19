package service

import (
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dwz-admin/internal/config"
)

func testSMTPConfig(host string, port int) config.SMTPConfig {
	return config.SMTPConfig{Host: host, Port: port, User: "user@example.com", Password: "secret", From: "noreply@example.com", FromName: "短网址"}
}

func TestEmailServiceSendRejectsHeaderInjectionAndEmptyRecipient(t *testing.T) {
	svc := NewEmailService(testSMTPConfig("127.0.0.1", 2525), nil)
	var called int32
	svc.sendFn = func(string, string, string) error {
		atomic.AddInt32(&called, 1)
		return nil
	}
	if err := svc.Send("a@b.com\r\nBcc: evil@example.com", "subj", "body"); err == nil {
		t.Fatal("expected CRLF recipient to be rejected")
	}
	if err := svc.Send("a@b.com", "subj\r\nBcc: x@y.com", "body"); err == nil {
		t.Fatal("expected CRLF subject to be rejected")
	}
	if err := svc.Send("   ", "subj", "body"); err == nil {
		t.Fatal("expected empty recipient to be rejected")
	}
	if atomic.LoadInt32(&called) != 0 {
		t.Fatal("rejected mail must never reach transport")
	}
	if err := svc.Enqueue("a@b.com\r\n", "subj", "body"); err == nil {
		t.Fatal("Enqueue must apply the same validation")
	}
}

func TestEmailServiceSendHonorsTimeout(t *testing.T) {
	// Accept the TCP connection but never send an SMTP greeting: without a
	// deadline the client would block until the OS TCP timeout.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			// hold the connection open without responding
			defer conn.Close()
		}
	}()

	port := ln.Addr().(*net.TCPAddr).Port
	svc := NewEmailService(testSMTPConfig("127.0.0.1", port), nil)
	svc.timeout = 150 * time.Millisecond

	start := time.Now()
	err = svc.Send("member@example.com", "主题", "正文")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout error from silent SMTP server")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("Send blocked for %v; deadline not enforced (err=%v)", elapsed, err)
	}
}

func TestEmailServiceEnqueueRetriesUntilSuccess(t *testing.T) {
	svc := NewEmailService(testSMTPConfig("smtp.example.com", 465), nil)
	svc.maxAttempts = 3
	svc.retryDelay = 5 * time.Millisecond
	var attempts int32
	var successes int32
	svc.sendFn = func(to, subject, body string) error {
		if strings.TrimSpace(to) == "" {
			return errors.New("bad recipient")
		}
		n := atomic.AddInt32(&attempts, 1)
		if n < 3 {
			return errors.New("temporary smtp failure")
		}
		atomic.AddInt32(&successes, 1)
		return nil
	}

	if err := svc.Enqueue("member@example.com", "即将过期", "body"); err != nil {
		t.Fatalf("enqueue failed: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if atomic.LoadInt32(&successes) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := atomic.LoadInt32(&successes); got != 1 {
		t.Fatalf("expected message to succeed after retries, successes=%d attempts=%d", got, atomic.LoadInt32(&attempts))
	}
	if got := atomic.LoadInt32(&attempts); got != 3 {
		t.Fatalf("expected 3 attempts, got %d", got)
	}
}

func TestEmailServiceEnqueueFailsFastWhenQueueFull(t *testing.T) {
	svc := NewEmailService(testSMTPConfig("smtp.example.com", 465), nil)
	// Consume startOnce so no worker drains the queue, then shrink it.
	svc.startOnce.Do(func() {})
	svc.queue = make(chan mailJob, 1)
	if err := svc.Enqueue("a@example.com", "s", "b"); err != nil {
		t.Fatalf("first enqueue should fit: %v", err)
	}
	if err := svc.Enqueue("b@example.com", "s", "b"); err == nil || !strings.Contains(err.Error(), "full") {
		t.Fatalf("expected queue-full error, got %v", err)
	}
}

func TestEmailServiceDisabled(t *testing.T) {
	svc := NewEmailService(config.SMTPConfig{}, nil)
	if svc.Enabled() {
		t.Fatal("empty config must be disabled")
	}
	if err := svc.Send("a@example.com", "s", "b"); err == nil {
		t.Fatal("Send must fail when disabled")
	}
	if err := svc.Enqueue("a@example.com", "s", "b"); err == nil {
		t.Fatal("Enqueue must fail when disabled")
	}
}
