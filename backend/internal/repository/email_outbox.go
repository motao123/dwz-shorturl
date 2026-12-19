package repository

import (
	"errors"
	"time"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// EmailOutboxStats aggregates delivery outcomes for the monitor page / metrics.
type EmailOutboxStats struct {
	Pending    int64      `json:"pending"`
	Sending    int64      `json:"sending"`
	Sent24h    int64      `json:"sent_24h"`
	Failed24h  int64      `json:"failed_24h"`
	LastSentAt *time.Time `json:"last_sent_at,omitempty"`
}

// EmailOutboxRepo persists outbound mail so a process restart no longer drops
// queued reminders and operators can see delivery failures.
type EmailOutboxRepo interface {
	Create(d *model.EmailDelivery) error
	// ClaimDue atomically moves up to limit due pending rows to sending and
	// increments their attempt counter. Rows stuck in sending after a crash are
	// reclaimed once they are older than 5 minutes.
	ClaimDue(now time.Time, limit int) ([]model.EmailDelivery, error)
	MarkSent(id uint64, at time.Time) error
	MarkRetry(id uint64, next time.Time, errMsg string) error
	MarkFailed(id uint64, errMsg string) error
	ListRecent(limit int) ([]model.EmailDelivery, error)
	Stats(now time.Time) (*EmailOutboxStats, error)
	DeleteOlderThan(cutoff time.Time) (int64, error)
}

type emailOutboxRepo struct {
	db *gorm.DB
}

func NewEmailOutboxRepo(db *gorm.DB) EmailOutboxRepo {
	return &emailOutboxRepo{db: db}
}

const mailErrorMaxLen = 480

func truncateMailError(msg string) string {
	r := []rune(msg)
	if len(r) <= mailErrorMaxLen {
		return msg
	}
	return string(r[:mailErrorMaxLen])
}

func (r *emailOutboxRepo) Create(d *model.EmailDelivery) error {
	if r.db == nil {
		return errors.New("database unavailable")
	}
	if d.Status == "" {
		d.Status = "pending"
	}
	if d.MaxAttempts <= 0 {
		d.MaxAttempts = 3
	}
	if d.NextAttemptAt == nil {
		now := time.Now()
		d.NextAttemptAt = &now
	}
	return r.db.Create(d).Error
}

func (r *emailOutboxRepo) ClaimDue(now time.Time, limit int) ([]model.EmailDelivery, error) {
	if r.db == nil {
		return nil, errors.New("database unavailable")
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	claimed := make([]model.EmailDelivery, 0, limit)
	err := r.db.Transaction(func(tx *gorm.DB) error {
		// A crashed worker leaves rows in sending; SMTP has an 8s deadline so
		// anything older than 5 minutes is safe to retry.
		_ = tx.Model(&model.EmailDelivery{}).
			Where("status = ? AND updated_at < ?", "sending", now.Add(-5*time.Minute)).
			Updates(map[string]interface{}{"status": "pending", "next_attempt_at": now}).Error

		var rows []model.EmailDelivery
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("status = ? AND next_attempt_at IS NOT NULL AND next_attempt_at <= ?", "pending", now).
			Order("id ASC").Limit(limit).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		ids := make([]uint64, len(rows))
		for i := range rows {
			ids[i] = rows[i].ID
		}
		if err := tx.Model(&model.EmailDelivery{}).
			Where("id IN ? AND status = ?", ids, "pending").
			Updates(map[string]interface{}{
				"status":     "sending",
				"attempts":   gorm.Expr("attempts + 1"),
				"updated_at": now,
			}).Error; err != nil {
			return err
		}
		for i := range rows {
			rows[i].Status = "sending"
			rows[i].Attempts++
			rows[i].UpdatedAt = now
		}
		claimed = rows
		return nil
	})
	return claimed, err
}

func (r *emailOutboxRepo) MarkSent(id uint64, at time.Time) error {
	if r.db == nil {
		return errors.New("database unavailable")
	}
	return r.db.Model(&model.EmailDelivery{}).Where("id = ?", id).Updates(map[string]interface{}{
		"status":          "sent",
		"sent_at":         at,
		"last_error":      "",
		"body":            "",
		"next_attempt_at": nil,
		"updated_at":      at,
	}).Error
}

func (r *emailOutboxRepo) MarkRetry(id uint64, next time.Time, errMsg string) error {
	if r.db == nil {
		return errors.New("database unavailable")
	}
	return r.db.Model(&model.EmailDelivery{}).Where("id = ?", id).Updates(map[string]interface{}{
		"status":          "pending",
		"next_attempt_at": next,
		"last_error":      truncateMailError(errMsg),
		"updated_at":      time.Now(),
	}).Error
}

func (r *emailOutboxRepo) MarkFailed(id uint64, errMsg string) error {
	if r.db == nil {
		return errors.New("database unavailable")
	}
	return r.db.Model(&model.EmailDelivery{}).Where("id = ?", id).Updates(map[string]interface{}{
		"status":          "failed",
		"last_error":      truncateMailError(errMsg),
		"body":            "",
		"next_attempt_at": nil,
		"updated_at":      time.Now(),
	}).Error
}

func (r *emailOutboxRepo) ListRecent(limit int) ([]model.EmailDelivery, error) {
	if r.db == nil {
		return nil, errors.New("database unavailable")
	}
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	var rows []model.EmailDelivery
	err := r.db.Order("id DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

func (r *emailOutboxRepo) Stats(now time.Time) (*EmailOutboxStats, error) {
	if r.db == nil {
		return nil, errors.New("database unavailable")
	}
	st := &EmailOutboxStats{}
	var counts []struct {
		Status string
		N      int64
	}
	if err := r.db.Model(&model.EmailDelivery{}).
		Select("status, COUNT(*) AS n").Group("status").Scan(&counts).Error; err != nil {
		return nil, err
	}
	for _, c := range counts {
		switch c.Status {
		case "pending":
			st.Pending = c.N
		case "sending":
			st.Sending = c.N
		}
	}
	since := now.Add(-24 * time.Hour)
	if err := r.db.Model(&model.EmailDelivery{}).
		Where("status = ? AND updated_at >= ?", "sent", since).Count(&st.Sent24h).Error; err != nil {
		return nil, err
	}
	if err := r.db.Model(&model.EmailDelivery{}).
		Where("status = ? AND updated_at >= ?", "failed", since).Count(&st.Failed24h).Error; err != nil {
		return nil, err
	}
	var maxSent *time.Time
	row := struct {
		LastSent *time.Time
	}{}
	if err := r.db.Model(&model.EmailDelivery{}).
		Select("MAX(sent_at) AS last_sent").
		Where("status = ? AND sent_at IS NOT NULL", "sent").Scan(&row).Error; err == nil && row.LastSent != nil && !row.LastSent.IsZero() {
		maxSent = row.LastSent
	}
	st.LastSentAt = maxSent
	return st, nil
}

func (r *emailOutboxRepo) DeleteOlderThan(cutoff time.Time) (int64, error) {
	if r.db == nil {
		return 0, errors.New("database unavailable")
	}
	res := r.db.Where("created_at < ? AND status IN ?", cutoff, []string{"sent", "failed"}).
		Delete(&model.EmailDelivery{})
	return res.RowsAffected, res.Error
}
