package service

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
)

// v1.32 collaboration helpers: batch find-and-replace over link targets and a
// per-link audit history view.

const (
	// MaxBatchReplaceIDs caps one find-and-replace request.
	MaxBatchReplaceIDs = 200
	batchReplaceMaxLen = 1024
	historyDefaultMax  = 50
	historyHardMax     = 100
)

// BatchReplaceItem is one matched link in a find-and-replace preview/result.
type BatchReplaceItem struct {
	ID     uint64 `json:"id"`
	UID    string `json:"uid"`
	Title  string `json:"title"`
	Before string `json:"before"`
	After  string `json:"after"`
	Valid  bool   `json:"valid"`
	Reason string `json:"reason,omitempty"`
}

// BatchReplaceResult summarises a dry-run preview or an applied replacement.
type BatchReplaceResult struct {
	DryRun    bool               `json:"dry_run"`
	Matched   int                `json:"matched"`
	Unchanged int                `json:"unchanged"`
	Updated   int                `json:"updated"`
	Skipped   int                `json:"skipped"`
	Items     []BatchReplaceItem `json:"items"`
}

// BatchReplace rewrites every occurrence of oldStr in the target URL of the
// selected workspace links. A dry run returns the before/after preview without
// writing anything; the real run is all-or-nothing inside one transaction so a
// single invalid or colliding target can never leave half the batch rewritten.
func (s *shortUrlService) BatchReplace(ids []uint64, oldStr, newStr string, dryRun bool) (*BatchReplaceResult, error) {
	if s.db == nil {
		return nil, errors.New("数据库不可用")
	}
	oldStr = strings.TrimSpace(oldStr)
	newStr = strings.TrimSpace(newStr)
	if oldStr == "" {
		return nil, errors.New("请填写要查找的文本")
	}
	if len(oldStr) > batchReplaceMaxLen || len(newStr) > batchReplaceMaxLen {
		return nil, fmt.Errorf("查找 / 替换文本不能超过 %d 个字符", batchReplaceMaxLen)
	}
	if oldStr == newStr {
		return nil, errors.New("查找文本与替换文本不能相同")
	}
	uniq := make([]uint64, 0, len(ids))
	seen := make(map[uint64]bool, len(ids))
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		uniq = append(uniq, id)
	}
	if len(uniq) == 0 {
		return nil, errors.New("请选择要替换的短链")
	}
	if len(uniq) > MaxBatchReplaceIDs {
		return nil, fmt.Errorf("单次最多替换 %d 条短链", MaxBatchReplaceIDs)
	}

	var records []model.ShortUrl
	q := s.db.Where("id IN ?", uniq)
	if s.scoped() {
		q = q.Where("workspace_id = ?", s.effectiveWorkspace())
	}
	if err := q.Order("id ASC").Find(&records).Error; err != nil {
		return nil, err
	}

	res := &BatchReplaceResult{DryRun: dryRun, Items: make([]BatchReplaceItem, 0)}
	found := make(map[uint64]bool, len(records))
	for _, r := range records {
		found[r.ID] = true
		if !strings.Contains(r.LongURL, oldStr) {
			res.Unchanged++
			continue
		}
		after := strings.ReplaceAll(r.LongURL, oldStr, newStr)
		item := BatchReplaceItem{ID: r.ID, UID: r.UID, Title: r.Title, Before: r.LongURL, After: after, Valid: true}
		if len(after) > 2048 {
			item.Valid = false
			item.Reason = "替换后的地址超过 2048 个字符"
		} else if err := validateURL(after); err != nil {
			item.Valid = false
			item.Reason = err.Error()
		}
		res.Matched++
		if !item.Valid {
			res.Skipped++
		}
		res.Items = append(res.Items, item)
	}
	// Selected ids that do not exist in this workspace count as skipped; they
	// are never leaked back as items so cross-workspace ids stay opaque.
	for _, id := range uniq {
		if !found[id] {
			res.Skipped++
		}
	}
	if dryRun || len(res.Items) == 0 {
		return res, nil
	}
	for _, it := range res.Items {
		if !it.Valid {
			return nil, fmt.Errorf("短链 %s 替换后的地址不合法：%s（未做任何修改）", it.UID, it.Reason)
		}
	}

	err := s.db.Transaction(func(tx *gorm.DB) error {
		updated := make([]string, 0, len(res.Items))
		for _, it := range res.Items {
			var rec model.ShortUrl
			if err := tx.Where("id = ?", it.ID).First(&rec).Error; err != nil {
				return err
			}
			newHash := urlHash(it.After, s.urlScope(rec.MemberID, rec.CreatedBy))
			var collide int64
			if err := tx.Model(&model.ShortUrl{}).Where("url_hash = ? AND id <> ?", newHash, rec.ID).Count(&collide).Error; err != nil {
				return err
			}
			if collide > 0 {
				return fmt.Errorf("短链 %s 替换后与已有短链目标地址重复，请调整替换内容", rec.UID)
			}
			if err := tx.Model(&model.ShortUrl{}).Where("id = ?", rec.ID).Updates(map[string]interface{}{
				"long_url": it.After,
				"url_hash": newHash,
			}).Error; err != nil {
				return err
			}
			updated = append(updated, rec.UID)
		}
		res.Updated = len(updated)
		return nil
	})
	if err != nil {
		res.Updated = 0
		return nil, err
	}
	for _, it := range res.Items {
		if s.rdb != nil {
			s.invalidateCache(it.UID)
		}
	}
	return res, nil
}

// LinkHistory returns the audit trail of one link (newest first), scoped to
// the service workspace so tenants never see each other's logs.
func (s *shortUrlService) LinkHistory(id uint64, limit int) ([]model.AuditLog, error) {
	if s.db == nil {
		return nil, errors.New("数据库不可用")
	}
	record, err := s.repo.FindByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrShortURLNotFound
		}
		return nil, err
	}
	if !s.inWorkspace(record) {
		return nil, ErrShortURLNotFound
	}
	if limit <= 0 {
		limit = historyDefaultMax
	}
	if limit > historyHardMax {
		limit = historyHardMax
	}
	logs := make([]model.AuditLog, 0)
	q := s.db.Where("resource = ? AND resource_id = ?", "short_url", strconv.FormatUint(id, 10))
	if s.scoped() {
		q = q.Where("workspace_id = ?", s.effectiveWorkspace())
	}
	if err := q.Order("id DESC").Limit(limit).Find(&logs).Error; err != nil {
		return nil, err
	}
	return logs, nil
}
