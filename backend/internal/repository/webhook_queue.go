package repository

import (
	"errors"
	"time"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// WebhookJobFilters filters the durable webhook delivery queue listing.
type WebhookJobFilters struct {
	WorkspaceID *uint64
	WebhookID   *uint64
	Event       string
	Status      string
}

// WebhookJobStats aggregates queue depth and 24h outcomes for monitoring.
type WebhookJobStats struct {
	Pending       int64      `json:"pending"`
	Processing    int64      `json:"processing"`
	Success24h    int64      `json:"success_24h"`
	Failed24h     int64      `json:"failed_24h"`
	LastSuccessAt *time.Time `json:"last_success_at,omitempty"`
}

// WebhookQueueRepo persists outbound webhook events so delivery survives
// process restarts and can be shared by multiple app instances.
type WebhookQueueRepo interface {
	CreateJob(j *model.WebhookJob) error
	// ClaimDueJobs atomically moves up to limit due pending rows to processing,
	// bumps attempts and sets a lease. Rows whose processing lease expired (the
	// worker crashed mid-delivery) become pending again first.
	ClaimDueJobs(now time.Time, limit int, lease time.Duration) ([]model.WebhookJob, error)
	MarkJobSuccess(id uint64, at time.Time, httpStatus int) error
	MarkJobRetry(id uint64, next time.Time, httpStatus int, errMsg string) error
	MarkJobFailed(id uint64, at time.Time, httpStatus int, errMsg string) error
	// RequeueJob resets a failed job to pending with attempts=0 for a manual
	// retry from the admin console.
	RequeueJob(id uint64, now time.Time) (bool, error)
	FindJobByID(id uint64) (*model.WebhookJob, error)
	ListJobs(page, perPage int, filters WebhookJobFilters) ([]model.WebhookJob, int64, error)
	Stats(now time.Time) (*WebhookJobStats, error)
	DeleteFinishedBefore(cutoff time.Time) (int64, error)
}

type webhookQueueRepo struct {
	db *gorm.DB
}

func NewWebhookQueueRepo(db *gorm.DB) WebhookQueueRepo {
	return &webhookQueueRepo{db: db}
}

var errWebhookQueueDBUnavailable = errors.New("database unavailable")

const webhookJobErrorMaxLen = 480

func truncateWebhookError(msg string) string {
	r := []rune(msg)
	if len(r) <= webhookJobErrorMaxLen {
		return msg
	}
	return string(r[:webhookJobErrorMaxLen])
}

func (r *webhookQueueRepo) CreateJob(j *model.WebhookJob) error {
	if r.db == nil {
		return errWebhookQueueDBUnavailable
	}
	if j.Status == "" {
		j.Status = "pending"
	}
	if j.MaxAttempts <= 0 {
		j.MaxAttempts = 4
	}
	if j.NextAttemptAt == nil {
		now := time.Now()
		j.NextAttemptAt = &now
	}
	return r.db.Create(j).Error
}

func (r *webhookQueueRepo) ClaimDueJobs(now time.Time, limit int, lease time.Duration) ([]model.WebhookJob, error) {
	if r.db == nil {
		return nil, errWebhookQueueDBUnavailable
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	if lease <= 0 {
		lease = 45 * time.Second
	}
	claimed := make([]model.WebhookJob, 0, limit)
	lockedUntil := now.Add(lease)
	err := r.db.Transaction(func(tx *gorm.DB) error {
		// A crashed worker leaves rows in processing; once the lease expires any
		// instance may reclaim them.
		if err := tx.Model(&model.WebhookJob{}).
			Where("status = ? AND locked_until IS NOT NULL AND locked_until < ?", "processing", now).
			Updates(map[string]interface{}{
				"status":          "pending",
				"locked_until":    nil,
				"next_attempt_at": now,
				"updated_at":      now,
			}).Error; err != nil {
			return err
		}
		var rows []model.WebhookJob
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
		if err := tx.Model(&model.WebhookJob{}).
			Where("id IN ? AND status = ?", ids, "pending").
			Updates(map[string]interface{}{
				"status":       "processing",
				"attempts":     gorm.Expr("attempts + 1"),
				"locked_until": lockedUntil,
				"updated_at":   now,
			}).Error; err != nil {
			return err
		}
		for i := range rows {
			rows[i].Status = "processing"
			rows[i].Attempts++
			rows[i].LockedUntil = &lockedUntil
			rows[i].UpdatedAt = now
		}
		claimed = rows
		return nil
	})
	return claimed, err
}

func (r *webhookQueueRepo) MarkJobSuccess(id uint64, at time.Time, httpStatus int) error {
	if r.db == nil {
		return errWebhookQueueDBUnavailable
	}
	return r.db.Model(&model.WebhookJob{}).Where("id = ?", id).Updates(map[string]interface{}{
		"status":           "success",
		"last_http_status": httpStatus,
		"last_error":       "",
		"next_attempt_at":  nil,
		"locked_until":     nil,
		"finished_at":      at,
		"updated_at":       at,
	}).Error
}

func (r *webhookQueueRepo) MarkJobRetry(id uint64, next time.Time, httpStatus int, errMsg string) error {
	if r.db == nil {
		return errWebhookQueueDBUnavailable
	}
	return r.db.Model(&model.WebhookJob{}).Where("id = ?", id).Updates(map[string]interface{}{
		"status":           "pending",
		"next_attempt_at":  next,
		"locked_until":     nil,
		"last_http_status": httpStatus,
		"last_error":       truncateWebhookError(errMsg),
		"updated_at":       time.Now(),
	}).Error
}

func (r *webhookQueueRepo) MarkJobFailed(id uint64, at time.Time, httpStatus int, errMsg string) error {
	if r.db == nil {
		return errWebhookQueueDBUnavailable
	}
	return r.db.Model(&model.WebhookJob{}).Where("id = ?", id).Updates(map[string]interface{}{
		"status":           "failed",
		"last_http_status": httpStatus,
		"last_error":       truncateWebhookError(errMsg),
		"next_attempt_at":  nil,
		"locked_until":     nil,
		"finished_at":      at,
		"updated_at":       at,
	}).Error
}

func (r *webhookQueueRepo) RequeueJob(id uint64, now time.Time) (bool, error) {
	if r.db == nil {
		return false, errWebhookQueueDBUnavailable
	}
	res := r.db.Model(&model.WebhookJob{}).
		Where("id = ? AND status = ?", id, "failed").
		Updates(map[string]interface{}{
			"status":           "pending",
			"attempts":         0,
			"next_attempt_at":  now,
			"locked_until":     nil,
			"finished_at":      nil,
			"last_error":       "",
			"last_http_status": 0,
			"updated_at":       now,
		})
	return res.RowsAffected == 1, res.Error
}

func (r *webhookQueueRepo) FindJobByID(id uint64) (*model.WebhookJob, error) {
	if r.db == nil {
		return nil, errWebhookQueueDBUnavailable
	}
	var job model.WebhookJob
	if err := r.db.First(&job, id).Error; err != nil {
		return nil, err
	}
	return &job, nil
}

func (r *webhookQueueRepo) ListJobs(page, perPage int, filters WebhookJobFilters) ([]model.WebhookJob, int64, error) {
	if r.db == nil {
		return []model.WebhookJob{}, 0, nil
	}
	q := r.db.Model(&model.WebhookJob{})
	if filters.WorkspaceID != nil {
		q = q.Where("workspace_id = ?", *filters.WorkspaceID)
	}
	if filters.WebhookID != nil {
		q = q.Where("webhook_id = ?", *filters.WebhookID)
	}
	if filters.Event != "" {
		q = q.Where("event = ?", filters.Event)
	}
	if filters.Status != "" {
		q = q.Where("status = ?", filters.Status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []model.WebhookJob
	offset := (page - 1) * perPage
	if err := q.Offset(offset).Limit(perPage).Order("id DESC").Find(&list).Error; err != nil {
		return nil, 0, err
	}
	if list == nil {
		list = []model.WebhookJob{}
	}
	return list, total, nil
}

func (r *webhookQueueRepo) Stats(now time.Time) (*WebhookJobStats, error) {
	if r.db == nil {
		return nil, errWebhookQueueDBUnavailable
	}
	st := &WebhookJobStats{}
	var counts []struct {
		Status string
		N      int64
	}
	if err := r.db.Model(&model.WebhookJob{}).
		Select("status, COUNT(*) AS n").Group("status").Scan(&counts).Error; err != nil {
		return nil, err
	}
	for _, c := range counts {
		switch c.Status {
		case "pending":
			st.Pending = c.N
		case "processing":
			st.Processing = c.N
		}
	}
	since := now.Add(-24 * time.Hour)
	if err := r.db.Model(&model.WebhookJob{}).
		Where("status = ? AND finished_at >= ?", "success", since).
		Count(&st.Success24h).Error; err != nil {
		return nil, err
	}
	if err := r.db.Model(&model.WebhookJob{}).
		Where("status = ? AND finished_at >= ?", "failed", since).
		Count(&st.Failed24h).Error; err != nil {
		return nil, err
	}
	var row struct {
		LastSuccess *time.Time
	}
	if err := r.db.Model(&model.WebhookJob{}).
		Select("MAX(finished_at) AS last_success").
		Where("status = ? AND finished_at IS NOT NULL", "success").Scan(&row).Error; err == nil && row.LastSuccess != nil && !row.LastSuccess.IsZero() {
		t := *row.LastSuccess
		st.LastSuccessAt = &t
	}
	return st, nil
}

func (r *webhookQueueRepo) DeleteFinishedBefore(cutoff time.Time) (int64, error) {
	if r.db == nil {
		return 0, errWebhookQueueDBUnavailable
	}
	res := r.db.Where("status IN ? AND finished_at IS NOT NULL AND finished_at < ?", []string{"success", "failed"}, cutoff).
		Delete(&model.WebhookJob{})
	return res.RowsAffected, res.Error
}
