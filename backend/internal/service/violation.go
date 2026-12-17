package service

import (
	"errors"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

var ErrViolationNotFound = errors.New("violation review not found")

type ViolationService interface {
	List(page, perPage int, reviewed *int8, keyword string) ([]model.ViolationReview, int64, error)
	MarkReviewed(id uint64, note string) error
	Delete(id uint64) error
	BatchMarkReviewed(ids []uint64, note string) (int64, error)
	BatchDelete(ids []uint64) (int64, error)
	// SetFeedback records the reporter-facing outcome of a report and, when
	// requested and possible, fires the optional notification email.
	SetFeedback(id uint64, in FeedbackInput, adminID uint64, limiter *pkg.RateLimiter) (*model.ViolationReview, error)
	// PublicStatusByTicket answers a reporter's own lookup. It only ever returns
	// the sanarised PublicReportStatus (no IP, no contact, no internal memo).
	PublicStatusByTicket(rawTicket string) (*PublicReportStatus, error)
	// NotificationConfigured reports whether the optional email path is usable.
	NotificationConfigured() bool
	// WithNotifier wires the email sender used by the optional feedback notice.
	WithNotifier(svc *EmailService, logger *zap.Logger) ViolationService
	// WithNotifierInterface is the test seam of WithNotifier.
	WithNotifierInterface(n ViolationFeedbackNotifier) ViolationService
}

type violationService struct {
	repo     repository.ViolationRepo
	notifier ViolationFeedbackNotifier
	logger   *zap.Logger
}

func NewViolationService(repo repository.ViolationRepo) ViolationService {
	return &violationService{repo: repo}
}

// SetFeedback records the admin's answer and triggers the optional notification.
func (s *violationService) SetFeedback(id uint64, in FeedbackInput, adminID uint64, limiter *pkg.RateLimiter) (*model.ViolationReview, error) {
	return s.applyFeedback(id, in, adminID, limiter)
}

// PublicStatusByTicket looks a report up by the reporter's query ticket. Every
// failure mode collapses into ErrViolationTicketNotFound so the response cannot
// be used to tell "malformed" from "not mine".
func (s *violationService) PublicStatusByTicket(rawTicket string) (*PublicReportStatus, error) {
	ticket, err := NormalizeTicket(rawTicket)
	if err != nil {
		return nil, err
	}
	rec, err := s.repo.FindByTicket(ticket)
	if err != nil {
		return nil, ErrViolationTicketNotFound
	}
	if rec.Ticket != ticket {
		return nil, ErrViolationTicketNotFound
	}
	return PublicStatus(rec), nil
}

func (s *violationService) List(page, perPage int, reviewed *int8, keyword string) ([]model.ViolationReview, int64, error) {
	return s.repo.List(page, perPage, reviewed, keyword)
}

func (s *violationService) MarkReviewed(id uint64, note string) error {
	if _, err := s.repo.FindByID(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrViolationNotFound
		}
		return err
	}
	return s.repo.MarkReviewed(id, note)
}

func (s *violationService) Delete(id uint64) error {
	if _, err := s.repo.FindByID(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrViolationNotFound
		}
		return err
	}
	return s.repo.Delete(id)
}

const maxViolationBatch = 200

func validateViolationBatch(ids []uint64) error {
	if len(ids) == 0 {
		return errors.New("ids is required")
	}
	if len(ids) > maxViolationBatch {
		return errors.New("too many ids (max 200)")
	}
	return nil
}

func (s *violationService) BatchMarkReviewed(ids []uint64, note string) (int64, error) {
	if err := validateViolationBatch(ids); err != nil {
		return 0, err
	}
	return s.repo.MarkReviewedBatch(ids, note)
}

func (s *violationService) BatchDelete(ids []uint64) (int64, error) {
	if err := validateViolationBatch(ids); err != nil {
		return 0, err
	}
	return s.repo.DeleteBatch(ids)
}
