package service

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// ErrViolationTicketNotFound is returned for an unknown or malformed ticket, and
// for any lookup failure. The cases are deliberately indistinguishable so a
// caller cannot tell "bad format" from "no such ticket" — that difference is an
// enumeration oracle.
var ErrViolationTicketNotFound = errors.New("ticket not found")

// Outwardly visible moderation results. These are the only values an admin can
// record and the only ones a reporter ever sees.
const (
	// FeedbackRemoved: 确认违规，已停止跳转.
	FeedbackRemoved = "removed"
	// FeedbackDismissed: 复核未发现违规.
	FeedbackDismissed = "dismissed"
	// FeedbackNeedInfo: 需要举报人补充信息.
	FeedbackNeedInfo = "need_info"
)

// FeedbackResultLabel maps a result code to its reporter-facing label.
func FeedbackResultLabel(result string) string {
	switch result {
	case FeedbackRemoved:
		return "已确认违规并处理"
	case FeedbackDismissed:
		return "未发现违规"
	case FeedbackNeedInfo:
		return "需要补充信息"
	}
	return "处理中"
}

const (
	maxFeedbackNoteLen = 500
	maxTicketLen       = 32
)

// ticketEncoding is base32 without padding: uppercase letters + digits, no
// look-alike characters, easy to read out over the phone.
var ticketEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewReportTicket generates a fresh reporter query code. 10 random bytes encode
// to 16 base32 characters (80 bits), which is unguessable and not derivable
// from the row id.
func NewReportTicket() (string, error) {
	buf := make([]byte, 10)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return ticketEncoding.EncodeToString(buf), nil
}

// NormalizeTicket validates and canonicalises a reporter-supplied query code.
// Only [A-Z2-7] is accepted, so a ticket can never be used to probe arbitrary
// column values through the lookup.
func NormalizeTicket(raw string) (string, error) {
	t := strings.ToUpper(strings.TrimSpace(raw))
	t = strings.NewReplacer("-", "", " ", "").Replace(t)
	if len(t) == 0 || len(t) > maxTicketLen {
		return "", ErrViolationTicketNotFound
	}
	for i := 0; i < len(t); i++ {
		c := t[i]
		if !((c >= 'A' && c <= 'Z') || (c >= '2' && c <= '7')) {
			return "", ErrViolationTicketNotFound
		}
	}
	return t, nil
}

// PublicReportStatus is the reporter-facing view of a report. It deliberately
// omits every piece of reporter metadata (IP, contact, free-text detail) and the
// internal moderation memo: the ticket the reporter already holds plus the
// outcome is all that is ever returned.
type PublicReportStatus struct {
	Ticket       string     `json:"ticket"`
	UID          string     `json:"uid"`
	Reviewed     bool       `json:"reviewed"`
	Result       string     `json:"result"`
	ResultLabel  string     `json:"result_label"`
	Note         string     `json:"note"`
	FeedbackAt   *time.Time `json:"feedback_at"`
	SubmittedAt  time.Time  `json:"submitted_at"`
	NotifyStatus string     `json:"notify_status,omitempty"`
	NotifiedAt   *time.Time `json:"notified_at,omitempty"`
}

// PublicStatus projects a row onto the reporter-facing view.
func PublicStatus(v *model.ViolationReview) *PublicReportStatus {
	if v == nil {
		return nil
	}
	return &PublicReportStatus{
		Ticket:       v.Ticket,
		UID:          v.UID,
		Reviewed:     v.Reviewed == 1,
		Result:       v.FeedbackResult,
		ResultLabel:  FeedbackResultLabel(v.FeedbackResult),
		Note:         v.FeedbackNote,
		FeedbackAt:   v.FeedbackAt,
		SubmittedAt:  v.CreatedAt,
		NotifyStatus: v.NotifyStatus,
		NotifiedAt:   v.NotifyAt,
	}
}

// FeedbackInput is the admin-side payload when answering a report.
type FeedbackInput struct {
	// Result is one of FeedbackRemoved / FeedbackDismissed / FeedbackNeedInfo.
	Result string
	// Note is shown to the reporter (blank means "just the standard label").
	Note string
	// Notify asks for an email to the reporter's contact (best effort).
	Notify bool
}

// NormalizeFeedbackInput validates the admin payload.
func NormalizeFeedbackInput(in FeedbackInput) (FeedbackInput, error) {
	out := in
	out.Result = strings.ToLower(strings.TrimSpace(out.Result))
	switch out.Result {
	case FeedbackRemoved, FeedbackDismissed, FeedbackNeedInfo:
	case "":
		return out, errors.New("请选择处理结果")
	default:
		return out, errors.New("处理结果只能是 removed / dismissed / need_info")
	}
	out.Note = strings.TrimSpace(out.Note)
	if len([]rune(out.Note)) > maxFeedbackNoteLen {
		return out, errors.New("处理说明过长（最多 500 字）")
	}
	return out, nil
}

// LooksLikeEmail reports whether a reporter's free-form contact can be used as
// an email recipient. Strict on purpose: the contact field is user-supplied and
// only an actual address may become a mail recipient.
func LooksLikeEmail(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 128 || strings.ContainsAny(s, "\r\n") {
		return false
	}
	addr, err := mail.ParseAddress(s)
	if err != nil {
		return false
	}
	if !strings.EqualFold(addr.Address, s) {
		return false
	}
	// Require a dotted domain, matching the PHP helper (report_looks_like_email)
	// so both stacks agree on what may become a mail recipient.
	at := strings.LastIndex(s, "@")
	return at > 0 && strings.Contains(s[at+1:], ".")
}

// notifyDedupWindow keeps the "email the reporter" step from being used as a
// mail bomb: one notification per report per window, however many times an admin
// saves the feedback.
const notifyDedupWindow = 24 * time.Hour

// ViolationFeedbackNotifier sends the optional outcome email. It is an interface
// so tests can assert "was it called with the right text" without SMTP.
type ViolationFeedbackNotifier interface {
	Send(to, subject, body string) error
	Enabled() bool
}

// emailFeedbackNotifier adapts *EmailService to ViolationFeedbackNotifier.
type emailFeedbackNotifier struct{ svc *EmailService }

func (e emailFeedbackNotifier) Send(to, subject, body string) error {
	return e.svc.SendKind("violation_feedback", to, subject, body)
}
func (e emailFeedbackNotifier) Enabled() bool { return e.svc != nil && e.svc.Enabled() }

// FeedbackBody builds the plain-text email sent to the reporter.
func FeedbackBody(v *model.ViolationReview, note string) string {
	var b strings.Builder
	b.WriteString("您好：\n\n")
	b.WriteString("您提交的短链举报已处理完成。\n")
	b.WriteString("被举报短码：" + v.UID + "\n")
	b.WriteString("处理结果：" + FeedbackResultLabel(v.FeedbackResult) + "\n")
	if note != "" {
		b.WriteString("处理说明：" + note + "\n")
	}
	if v.Ticket != "" {
		b.WriteString("查询编号：" + v.Ticket + "\n")
	}
	b.WriteString("\n如需复查，可凭查询编号在举报页面查询处理状态。\n")
	b.WriteString("（本邮件由系统自动发送，无需回复）\n")
	return b.String()
}

// WithNotifier wires the email sender and logger used by the optional feedback
// notification. Passing a nil service simply disables the notification path
// (feedback is still recorded).
func (s *violationService) WithNotifier(svc *EmailService, logger *zap.Logger) ViolationService {
	if logger != nil {
		s.logger = logger
	}
	if svc != nil {
		s.notifier = emailFeedbackNotifier{svc: svc}
	}
	return s
}

// WithNotifierInterface is the test seam of WithNotifier.
func (s *violationService) WithNotifierInterface(n ViolationFeedbackNotifier) ViolationService {
	s.notifier = n
	return s
}

// NotificationConfigured reports whether the feedback email path is usable
// (SMTP configured). Handlers surface this so the admin UI can explain why the
// notify checkbox is disabled.
func (s *violationService) NotificationConfigured() bool {
	return s.notifier != nil && s.notifier.Enabled()
}

// applyFeedback is the shared implementation behind the admin handler: persist
// the outward feedback, then optionally kick off the notification. A failure in
// the notification path is recorded on the row and logged — it never fails the
// moderation write itself.
func (s *violationService) applyFeedback(id uint64, in FeedbackInput, adminID uint64, limiter *pkg.RateLimiter) (*model.ViolationReview, error) {
	norm, err := NormalizeFeedbackInput(in)
	if err != nil {
		return nil, err
	}
	rec, err := s.repo.FindByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrViolationNotFound
		}
		return nil, err
	}

	// Notification state is decided before the write so the admin list shows the
	// truth immediately: "" = not requested, pending = queued, skipped = cannot
	// send. Every "cannot send" reason is recorded rather than silently dropped.
	status, errMsg := "", ""
	canMail := false
	if norm.Notify {
		switch {
		case !LooksLikeEmail(rec.Contact):
			status, errMsg = "skipped", "举报人未留下可用的邮箱地址"
		case s.notifier == nil || !s.notifier.Enabled():
			status, errMsg = "skipped", "SMTP 未配置或通知已关闭"
		case rec.NotifyStatus == "sent" && rec.NotifyAt != nil && time.Since(*rec.NotifyAt) < notifyDedupWindow:
			status, errMsg = "skipped", "24 小时内已通知过该举报人"
		case limiter != nil && !allowFeedbackNotify(limiter, adminID):
			status, errMsg = "skipped", "邮件通知触发限流，请稍后再试"
		default:
			status, canMail = "pending", true
		}
	}

	if err := s.repo.SetFeedback(id, norm.Result, norm.Note, status, errMsg); err != nil {
		return nil, err
	}
	rec.FeedbackResult = norm.Result
	rec.FeedbackNote = norm.Note
	rec.NotifyStatus = status
	rec.NotifyError = errMsg
	now := time.Now()
	rec.FeedbackAt = &now
	if norm.Result != "" {
		rec.Reviewed = 1
		if rec.ReviewedAt == nil {
			rec.ReviewedAt = &now
		}
	}

	if canMail {
		s.dispatchNotification(rec, norm.Note)
	}
	return rec, nil
}

// allowFeedbackNotify bounds notification volume per admin (30/hour). A limiter
// error is treated as "allowed" so a Redis hiccup never silently swallows
// notifications, matching how the rest of the platform treats limiter outages.
func allowFeedbackNotify(limiter *pkg.RateLimiter, adminID uint64) bool {
	key := "violation-notify:" + strconv.FormatUint(adminID, 10)
	ok, err := limiter.AllowN(context.Background(), key, 30, 1, time.Hour)
	if err != nil {
		return true
	}
	return ok
}

// dispatchNotification sends the outcome email off the request path: SMTP can
// take seconds to time out and the moderation write is already committed. The
// final state (sent / failed) is written back to the row for the admin list.
func (s *violationService) dispatchNotification(rec *model.ViolationReview, note string) {
	notifier := s.notifier
	if notifier == nil {
		_ = s.repo.MarkNotified(rec.ID, "skipped", "SMTP 未配置")
		return
	}
	to := strings.TrimSpace(rec.Contact)
	id := rec.ID
	body := FeedbackBody(rec, note)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				if s.logger != nil {
					s.logger.Error("举报通知协程 panic", zap.Any("panic", r), zap.Uint64("id", id))
				}
				_ = s.repo.MarkNotified(id, "failed", "通知发送异常")
			}
		}()
		if err := notifier.Send(to, "短链举报处理结果通知", body); err != nil {
			if s.logger != nil {
				s.logger.Warn("举报处理结果邮件发送失败", zap.Uint64("id", id), zap.Error(err))
			}
			msg := err.Error()
			if len(msg) > 200 {
				msg = msg[:200]
			}
			_ = s.repo.MarkNotified(id, "failed", msg)
			return
		}
		_ = s.repo.MarkNotified(id, "sent", "")
	}()
}
