package service

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// v1.40 link multi-tags: workspace-scoped labels shared by links in the same
// workspace. The admin console manages the taxonomy (create / rename / delete);
// the member console can create tags and attach them to their own links, but
// never rename or delete workspace tags. Deleting a tag only removes its
// associations; the links themselves are untouched.
const (
	MaxTagsPerWorkspace = 200
	MaxTagsPerLink      = 20
	maxTagNameRunes     = 32
	maxBatchTagLinks    = 200
)

var (
	ErrTagNotFound       = errors.New("标签不存在")
	ErrTagDuplicate      = errors.New("同名标签已存在")
	ErrTagLimit          = errors.New("标签数量已达上限（最多 200 个）")
	ErrTooManyTagsOnLink = errors.New("每条短链最多添加 20 个标签")
	ErrInvalidTagName    = errors.New("标签名称不能为空且不能超过 32 个字符")
	ErrInvalidTagColor   = errors.New("标签颜色不在允许范围内")
	ErrInvalidTagIDs     = errors.New("标签参数不合法")
	ErrTagBatchEmpty     = errors.New("请选择要添加或移除的标签")
	ErrTagBatchConflict  = errors.New("同一标签不能同时添加和移除")
	ErrTagDBUnavailable  = errors.New("标签服务不可用")
)

// AllowedTagColors is the CSP-safe palette persisted in tags.color. The UI maps
// each key to a CSS class instead of emitting inline styles.
var AllowedTagColors = map[string]bool{
	"": true, "blue": true, "green": true, "orange": true, "red": true,
	"purple": true, "cyan": true, "pink": true, "gray": true,
}

// BatchTagResult reports the outcome of an admin/member batch tag operation.
type BatchTagResult struct {
	Updated int64 `json:"updated"`
	Added   int64 `json:"added"`
	Removed int64 `json:"removed"`
}

func normalizeTagNameColor(name, color string) (string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxTagNameRunes {
		return "", "", ErrInvalidTagName
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", "", ErrInvalidTagName
		}
	}
	color = strings.ToLower(strings.TrimSpace(color))
	if !AllowedTagColors[color] {
		return "", "", ErrInvalidTagColor
	}
	return name, color, nil
}

func normalizeTagIDs(ids []uint64) []uint64 {
	seen := make(map[uint64]bool, len(ids))
	out := make([]uint64, 0, len(ids))
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func isMissingTableErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such table") || strings.Contains(msg, "doesn't exist") || strings.Contains(msg, "unknown table")
}

func tagLinkCount(db *gorm.DB, workspaceID, tagID uint64) int64 {
	var n int64
	if db == nil {
		return 0
	}
	_ = db.Table("short_url_tags AS st").
		Joins("JOIN short_urls AS su ON su.id = st.short_url_id").
		Where("st.tag_id = ? AND su.workspace_id = ? AND su.deleted_at IS NULL", tagID, workspaceID).
		Count(&n).Error
	return n
}

func listTags(db *gorm.DB, workspaceID uint64) ([]model.Tag, error) {
	if db == nil {
		return nil, ErrTagDBUnavailable
	}
	// Scan into a local struct: GORM ignores fields tagged `gorm:"-"` when
	// scanning, so model.Tag.LinkCount would stay 0 if scanned directly.
	type tagRow struct {
		ID          uint64
		WorkspaceID uint64
		Name        string
		Color       string
		LinkCount   int64
		CreatedAt   time.Time
		UpdatedAt   time.Time
	}
	rows := make([]tagRow, 0)
	err := db.Table("tags AS t").
		Select("t.id, t.workspace_id, t.name, t.color, t.created_at, t.updated_at, "+
			"(SELECT COUNT(*) FROM short_url_tags st JOIN short_urls su ON su.id = st.short_url_id "+
			"WHERE st.tag_id = t.id AND su.workspace_id = t.workspace_id AND su.deleted_at IS NULL) AS link_count").
		Where("t.workspace_id = ?", workspaceID).
		Order("link_count DESC, t.name ASC, t.id ASC").
		Scan(&rows).Error
	if err != nil {
		if isMissingTableErr(err) {
			return []model.Tag{}, nil
		}
		return nil, err
	}
	out := make([]model.Tag, 0, len(rows))
	for _, r := range rows {
		out = append(out, model.Tag{
			ID: r.ID, WorkspaceID: r.WorkspaceID, Name: r.Name, Color: r.Color,
			LinkCount: r.LinkCount, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		})
	}
	return out, nil
}

func createTag(db *gorm.DB, workspaceID uint64, name, color string) (*model.Tag, error) {
	if db == nil {
		return nil, ErrTagDBUnavailable
	}
	name, color, err := normalizeTagNameColor(name, color)
	if err != nil {
		return nil, err
	}
	var total int64
	if err := db.Model(&model.Tag{}).Where("workspace_id = ?", workspaceID).Count(&total).Error; err != nil {
		if isMissingTableErr(err) {
			return nil, ErrTagDBUnavailable
		}
		return nil, err
	}
	if total >= MaxTagsPerWorkspace {
		return nil, ErrTagLimit
	}
	var dup int64
	if err := db.Model(&model.Tag{}).
		Where("workspace_id = ? AND LOWER(name) = ?", workspaceID, strings.ToLower(name)).
		Count(&dup).Error; err != nil {
		return nil, err
	}
	if dup > 0 {
		return nil, ErrTagDuplicate
	}
	row := model.Tag{WorkspaceID: workspaceID, Name: name, Color: color}
	if err := db.Create(&row).Error; err != nil {
		if isDuplicateError(err) || strings.Contains(strings.ToLower(err.Error()), "duplicate") || strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrTagDuplicate
		}
		return nil, err
	}
	return &row, nil
}

func updateTag(db *gorm.DB, workspaceID, id uint64, name, color string) (*model.Tag, error) {
	if db == nil {
		return nil, ErrTagDBUnavailable
	}
	name, color, err := normalizeTagNameColor(name, color)
	if err != nil {
		return nil, err
	}
	var row model.Tag
	if err := db.Where("id = ? AND workspace_id = ?", id, workspaceID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTagNotFound
		}
		if isMissingTableErr(err) {
			return nil, ErrTagDBUnavailable
		}
		return nil, err
	}
	var dup int64
	if err := db.Model(&model.Tag{}).
		Where("workspace_id = ? AND LOWER(name) = ? AND id <> ?", workspaceID, strings.ToLower(name), id).
		Count(&dup).Error; err != nil {
		return nil, err
	}
	if dup > 0 {
		return nil, ErrTagDuplicate
	}
	if err := db.Model(&model.Tag{}).Where("id = ? AND workspace_id = ?", id, workspaceID).
		Updates(map[string]interface{}{"name": name, "color": color}).Error; err != nil {
		if isDuplicateError(err) || strings.Contains(strings.ToLower(err.Error()), "duplicate") || strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrTagDuplicate
		}
		return nil, err
	}
	row.Name, row.Color = name, color
	row.LinkCount = tagLinkCount(db, workspaceID, row.ID)
	return &row, nil
}

func deleteTag(db *gorm.DB, workspaceID, id uint64) error {
	if db == nil {
		return ErrTagDBUnavailable
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var row model.Tag
		if err := tx.Where("id = ? AND workspace_id = ?", id, workspaceID).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTagNotFound
			}
			if isMissingTableErr(err) {
				return ErrTagDBUnavailable
			}
			return err
		}
		if err := tx.Where("tag_id = ?", id).Delete(&model.ShortUrlTag{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ? AND workspace_id = ?", id, workspaceID).Delete(&model.Tag{}).Error
	})
}

// validateTagIDs checks every requested tag exists in the workspace and returns
// the de-duplicated, order-preserving list.
func validateTagIDs(db *gorm.DB, workspaceID uint64, ids []uint64) ([]uint64, error) {
	if db == nil {
		return nil, ErrTagDBUnavailable
	}
	clean := normalizeTagIDs(ids)
	if len(clean) == 0 {
		return clean, nil
	}
	if len(clean) > MaxTagsPerLink {
		return nil, ErrTooManyTagsOnLink
	}
	var found []uint64
	if err := db.Model(&model.Tag{}).Where("workspace_id = ? AND id IN ?", workspaceID, clean).
		Pluck("id", &found).Error; err != nil {
		return nil, err
	}
	if len(found) != len(clean) {
		return nil, ErrInvalidTagIDs
	}
	return clean, nil
}

// replaceLinkTags replaces all tags of one link with tagIDs (empty clears).
func replaceLinkTags(db *gorm.DB, workspaceID, linkID uint64, tagIDs []uint64) error {
	if db == nil {
		return ErrTagDBUnavailable
	}
	clean, err := validateTagIDs(db, workspaceID, tagIDs)
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("short_url_id = ?", linkID).Delete(&model.ShortUrlTag{}).Error; err != nil {
			return err
		}
		if len(clean) == 0 {
			return nil
		}
		rows := make([]model.ShortUrlTag, 0, len(clean))
		for _, tid := range clean {
			rows = append(rows, model.ShortUrlTag{ShortURLID: linkID, TagID: tid})
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
	})
}

// batchSetLinkTags adds and/or removes tags across links in one workspace.
// Links must all belong to workspaceID and not be soft-deleted. Additions and
// removals are disjoint; the per-link 20-tag cap is enforced on the final state.
func batchSetLinkTags(db *gorm.DB, workspaceID uint64, linkIDs, addTagIDs, removeTagIDs []uint64) (*BatchTagResult, error) {
	if db == nil {
		return nil, ErrTagDBUnavailable
	}
	links := normalizeTagIDs(linkIDs)
	adds, err := validateTagIDs(db, workspaceID, addTagIDs)
	if err != nil {
		return nil, err
	}
	removes, err := validateTagIDs(db, workspaceID, removeTagIDs)
	if err != nil {
		return nil, err
	}
	if len(links) == 0 {
		return nil, errors.New("ids 不能为空")
	}
	if len(links) > maxBatchTagLinks {
		return nil, fmt.Errorf("too many ids; maximum is %d", maxBatchTagLinks)
	}
	if len(adds) == 0 && len(removes) == 0 {
		return nil, ErrTagBatchEmpty
	}
	addSet := make(map[uint64]bool, len(adds))
	for _, id := range adds {
		addSet[id] = true
	}
	removeSet := make(map[uint64]bool, len(removes))
	for _, id := range removes {
		if addSet[id] {
			return nil, ErrTagBatchConflict
		}
		removeSet[id] = true
	}

	var owned int64
	if err := db.Model(&model.ShortUrl{}).
		Where("workspace_id = ? AND deleted_at IS NULL AND id IN ?", workspaceID, links).
		Count(&owned).Error; err != nil {
		return nil, err
	}
	if owned != int64(len(links)) {
		return nil, ErrShortURLNotFound
	}

	res := &BatchTagResult{}
	err = db.Transaction(func(tx *gorm.DB) error {
		type pair struct {
			ShortURLID uint64
			TagID      uint64
		}
		existing := make([]pair, 0)
		if err := tx.Table("short_url_tags").
			Select("short_url_id, tag_id").
			Where("short_url_id IN ?", links).Scan(&existing).Error; err != nil {
			return err
		}
		byLink := make(map[uint64]map[uint64]bool, len(links))
		for _, p := range existing {
			if byLink[p.ShortURLID] == nil {
				byLink[p.ShortURLID] = make(map[uint64]bool)
			}
			byLink[p.ShortURLID][p.TagID] = true
		}
		changed := make(map[uint64]bool)
		rowsToInsert := make([]model.ShortUrlTag, 0)
		for _, linkID := range links {
			have := byLink[linkID]
			removedHere := 0
			for tid := range removeSet {
				if have[tid] {
					removedHere++
					changed[linkID] = true
				}
			}
			addedHere := 0
			for _, tid := range adds {
				if !have[tid] {
					rowsToInsert = append(rowsToInsert, model.ShortUrlTag{ShortURLID: linkID, TagID: tid})
					addedHere++
					changed[linkID] = true
				}
			}
			finalCount := len(have) - removedHere + addedHere
			if finalCount > MaxTagsPerLink {
				return ErrTooManyTagsOnLink
			}
		}
		if len(removes) > 0 {
			q := tx.Where("short_url_id IN ? AND tag_id IN ?", links, removes).Delete(&model.ShortUrlTag{})
			if q.Error != nil {
				return q.Error
			}
			res.Removed = q.RowsAffected
		}
		for start := 0; start < len(rowsToInsert); start += 100 {
			end := start + 100
			if end > len(rowsToInsert) {
				end = len(rowsToInsert)
			}
			chunk := rowsToInsert[start:end]
			q := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&chunk)
			if q.Error != nil {
				return q.Error
			}
			res.Added += q.RowsAffected
		}
		res.Updated = int64(len(changed))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// fillLinkTags hydrates Tags on the given links in one query. Missing tag
// tables (legacy test databases that have not migrated) degrade to empty
// slices rather than breaking existing link listing; callers may ignore the
// returned error to keep list availability independent of the tag join.
func fillLinkTags(db *gorm.DB, links []model.ShortUrl) error {
	for i := range links {
		links[i].Tags = make([]model.TagBrief, 0)
	}
	if db == nil || len(links) == 0 {
		return nil
	}
	ids := make([]uint64, 0, len(links))
	index := make(map[uint64][]int, len(links))
	for i := range links {
		if links[i].ID == 0 {
			continue
		}
		ids = append(ids, links[i].ID)
		index[links[i].ID] = append(index[links[i].ID], i)
	}
	if len(ids) == 0 {
		return nil
	}
	type row struct {
		ShortURLID uint64
		TagID      uint64
		Name       string
		Color      string
	}
	rows := make([]row, 0)
	if err := db.Table("short_url_tags AS st").
		Select("st.short_url_id, t.id AS tag_id, t.name, t.color").
		Joins("JOIN tags AS t ON t.id = st.tag_id").
		Where("st.short_url_id IN ?", ids).
		Order("t.name ASC, t.id ASC").
		Scan(&rows).Error; err != nil {
		if isMissingTableErr(err) {
			return nil
		}
		return err
	}
	for _, r := range rows {
		for _, i := range index[r.ShortURLID] {
			links[i].Tags = append(links[i].Tags, model.TagBrief{ID: r.TagID, Name: r.Name, Color: r.Color})
		}
	}
	return nil
}

func fillLinkTagsOne(db *gorm.DB, rec *model.ShortUrl) {
	if rec == nil {
		return
	}
	links := []model.ShortUrl{*rec}
	_ = fillLinkTags(db, links)
	rec.Tags = links[0].Tags
}

// ---- ShortUrlService tag methods ----

func (s *shortUrlService) ListTags() ([]model.Tag, error) {
	return listTags(s.db, s.effectiveWorkspace())
}

func (s *shortUrlService) CreateTag(name, color string) (*model.Tag, error) {
	return createTag(s.db, s.effectiveWorkspace(), name, color)
}

func (s *shortUrlService) UpdateTag(id uint64, name, color string) (*model.Tag, error) {
	return updateTag(s.db, s.effectiveWorkspace(), id, name, color)
}

func (s *shortUrlService) DeleteTag(id uint64) error {
	return deleteTag(s.db, s.effectiveWorkspace(), id)
}

func (s *shortUrlService) SetLinkTags(linkID uint64, tagIDs []uint64) error {
	record, err := s.repo.FindByID(linkID)
	if err != nil {
		return err
	}
	if !s.inWorkspace(record) {
		return ErrShortURLNotFound
	}
	ws := record.WorkspaceID
	if ws == 0 {
		ws = s.effectiveWorkspace()
	}
	return replaceLinkTags(s.db, ws, linkID, tagIDs)
}

func (s *shortUrlService) BatchSetLinkTags(ids, addTagIDs, removeTagIDs []uint64) (*BatchTagResult, error) {
	return batchSetLinkTags(s.db, s.effectiveWorkspace(), ids, addTagIDs, removeTagIDs)
}

// LinkTagSummary joins a link's tag names for CSV exports ("a;b;c").
func LinkTagSummary(tags []model.TagBrief) string {
	if len(tags) == 0 {
		return ""
	}
	names := make([]string, 0, len(tags))
	for _, t := range tags {
		names = append(names, t.Name)
	}
	return strings.Join(names, ";")
}
