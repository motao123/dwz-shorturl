package repository

import (
	"time"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
)

// ViolationRepo reads/writes the public frontend `violation_reviews` table.
type ViolationRepo interface {
	List(page, perPage int, reviewed *int8, keyword string) ([]model.ViolationReview, int64, error)
	FindByID(id uint64) (*model.ViolationReview, error)
	Create(v *model.ViolationReview) error
	MarkReviewed(id uint64, note string) error
	Delete(id uint64) error
	MarkReviewedBatch(ids []uint64, note string) (int64, error)
	DeleteBatch(ids []uint64) (int64, error)
	// FindByTicket looks a report up by its reporter-facing query code.
	FindByTicket(ticket string) (*model.ViolationReview, error)
	// SetFeedback stores the outward answer to the reporter and, when an email
	// notification was requested, the notification state.
	SetFeedback(id uint64, result, note string, notifyStatus, notifyError string) error
	// MarkNotified records the final outcome of the optional email step.
	MarkNotified(id uint64, status, errMsg string) error
}

type violationRepo struct {
	db *gorm.DB
}

func NewViolationRepo(db *gorm.DB) ViolationRepo {
	return &violationRepo{db: db}
}

func (r *violationRepo) List(page, perPage int, reviewed *int8, keyword string) ([]model.ViolationReview, int64, error) {
	var rows []model.ViolationReview
	var total int64
	if r.db == nil {
		return rows, total, nil
	}

	query := r.db.Model(&model.ViolationReview{})
	if reviewed != nil {
		query = query.Where("reviewed = ?", *reviewed)
	}
	if keyword != "" {
		like := "%" + keyword + "%"
		// Report rows search by reported code / description as well as target URL.
		query = query.Where("url LIKE ? OR reason LIKE ? OR uid LIKE ? OR detail LIKE ?", like, like, like, like)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * perPage
	if err := query.Offset(offset).Limit(perPage).Order("id DESC").Find(&rows).Error; err != nil {
		return nil, 0, err
	}

	return rows, total, nil
}

func (r *violationRepo) FindByID(id uint64) (*model.ViolationReview, error) {
	if r.db == nil {
		return nil, gorm.ErrRecordNotFound
	}
	var v model.ViolationReview
	err := r.db.First(&v, id).Error
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (r *violationRepo) Create(v *model.ViolationReview) error {
	if r.db == nil {
		return nil
	}
	return r.db.Create(v).Error
}

func (r *violationRepo) MarkReviewed(id uint64, note string) error {
	now := time.Now()
	return r.db.Model(&model.ViolationReview{}).Where("id = ?", id).Updates(map[string]interface{}{
		"reviewed":    1,
		"reviewed_at": now,
		"note":        note,
	}).Error
}

func (r *violationRepo) Delete(id uint64) error {
	return r.db.Delete(&model.ViolationReview{}, id).Error
}

func (r *violationRepo) MarkReviewedBatch(ids []uint64, note string) (int64, error) {
	if r.db == nil || len(ids) == 0 {
		return 0, nil
	}
	now := time.Now()
	res := r.db.Model(&model.ViolationReview{}).Where("id IN ? AND reviewed = 0", ids).Updates(map[string]interface{}{
		"reviewed":    1,
		"reviewed_at": now,
		"note":        note,
	})
	return res.RowsAffected, res.Error
}

// FindByTicket resolves a report by its random query ticket. An empty ticket
// never matches: the column is NULL for legacy rows and for non-report rows.
func (r *violationRepo) FindByTicket(ticket string) (*model.ViolationReview, error) {
	if r.db == nil || ticket == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var v model.ViolationReview
	if err := r.db.Where("ticket = ?", ticket).First(&v).Error; err != nil {
		return nil, err
	}
	return &v, nil
}

// SetFeedback writes the reporter-facing feedback. A blank result clears the
// feedback (and its timestamp) so an admin can retract an answer.
func (r *violationRepo) SetFeedback(id uint64, result, note string, notifyStatus, notifyError string) error {
	if r.db == nil {
		return nil
	}
	now := time.Now()
	updates := map[string]interface{}{
		"feedback_result": result,
		"feedback_note":   note,
		"notify_status":   notifyStatus,
		"notify_error":    notifyError,
	}
	if result == "" {
		updates["feedback_at"] = nil
	} else {
		updates["feedback_at"] = now
		// 回填对外结论即代表审核已完成：同步打上已审核标记，避免对外查询
		// 出现「有处理结果但仍显示处理中」的矛盾状态（内部 note 不受影响）。
		updates["reviewed"] = 1
		updates["reviewed_at"] = gorm.Expr("COALESCE(reviewed_at, ?)", now)
	}
	if notifyStatus != "" {
		updates["notify_at"] = now
	}
	return r.db.Model(&model.ViolationReview{}).Where("id = ?", id).Updates(updates).Error
}

// MarkNotified records the outcome of the (asynchronous) email notification so
// the admin list can show sent / failed / skipped.
func (r *violationRepo) MarkNotified(id uint64, status, errMsg string) error {
	if r.db == nil {
		return nil
	}
	return r.db.Model(&model.ViolationReview{}).Where("id = ?", id).Updates(map[string]interface{}{
		"notify_status": status,
		"notify_error":  errMsg,
		"notify_at":     time.Now(),
	}).Error
}

func (r *violationRepo) DeleteBatch(ids []uint64) (int64, error) {
	if r.db == nil || len(ids) == 0 {
		return 0, nil
	}
	res := r.db.Where("id IN ?", ids).Delete(&model.ViolationReview{})
	return res.RowsAffected, res.Error
}
