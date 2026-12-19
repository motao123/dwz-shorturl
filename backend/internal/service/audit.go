package service

import (
	"encoding/json"
	"strings"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// AuditAnomaly is one suspicious-behaviour signal computed from the audit log.
type AuditAnomaly struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Count       int64  `json:"count"`
	Window      string `json:"window"`
	Severity    string `json:"severity"`
}

type AuditService interface {
	Log(userID *uint64, action, resource, resourceID, detail, ip, ua string) error
	List(page, perPage int, filters repository.AuditFilters) ([]model.AuditLog, int64, error)
	GetByID(id uint64) (*model.AuditLog, error)
	// Anomalies scans recent audit logs for suspicious patterns (bulk deletes,
	// off-hours sensitive operations, repeated imports).
	Anomalies() ([]AuditAnomaly, error)
	// WithLogger attaches a logger so a failed audit write becomes visible instead
	// of being discarded by the caller's `_ =` (#24).
	WithLogger(logger *zap.Logger) AuditService
	// WithDB attaches the admin DB used by Anomalies (nil-safe: returns empty).
	WithDB(db *gorm.DB) AuditService
}

type auditService struct {
	repo   repository.AuditRepo
	logger *zap.Logger
	db     *gorm.DB
}

func NewAuditService(repo repository.AuditRepo) AuditService {
	return &auditService{repo: repo}
}

func (s *auditService) WithLogger(logger *zap.Logger) AuditService {
	s.logger = logger
	return s
}

func (s *auditService) WithDB(db *gorm.DB) AuditService {
	s.db = db
	return s
}

// auditDetail turns the caller's snapshot string into a column-safe value:
// empty becomes NULL (the column is typed json, and "" is not valid JSON — that
// combination is what used to lose whole audit rows), and anything that is not
// valid JSON is stored as a JSON string so the evidence survives instead of
// being dropped.
func auditDetail(detail string) *json.RawMessage {
	trimmed := strings.TrimSpace(detail)
	if trimmed == "" {
		return nil
	}
	if !json.Valid([]byte(trimmed)) {
		encoded, err := json.Marshal(trimmed)
		if err != nil {
			return nil
		}
		trimmed = string(encoded)
	}
	raw := json.RawMessage(trimmed)
	return &raw
}

func (s *auditService) Log(userID *uint64, action, resource, resourceID, detail, ip, ua string) error {
	return s.logWithWorkspace(DefaultWorkspaceID, userID, action, resource, resourceID, detail, ip, ua)
}

// LogWorkspace records an audit row inside a workspace. Handlers call it via
// type assertion so test fakes implementing the smaller AuditService interface
// keep compiling.
func (s *auditService) LogWorkspace(workspaceID uint64, userID *uint64, action, resource, resourceID, detail, ip, ua string) error {
	if workspaceID == 0 {
		workspaceID = DefaultWorkspaceID
	}
	return s.logWithWorkspace(workspaceID, userID, action, resource, resourceID, detail, ip, ua)
}

func (s *auditService) logWithWorkspace(workspaceID uint64, userID *uint64, action, resource, resourceID, detail, ip, ua string) error {
	log := &model.AuditLog{
		WorkspaceID: workspaceID,
		UserID:      userID,
		Action:      action,
		Resource:    resource,
		ResourceID:  resourceID,
		Detail:      auditDetail(detail),
		IP:          ip,
		UserAgent:   ua,
	}
	err := s.repo.Create(log)
	if err != nil && s.logger != nil {
		// Losing the audit trail must not stay invisible: the action itself
		// already succeeded, so this is a log-only path.
		s.logger.Error("audit log write failed",
			zap.String("action", action),
			zap.String("resource", resource),
			zap.String("resource_id", resourceID),
			zap.Error(err))
	}
	return err
}

func (s *auditService) List(page, perPage int, filters repository.AuditFilters) ([]model.AuditLog, int64, error) {
	return s.repo.List(page, perPage, filters)
}

func (s *auditService) GetByID(id uint64) (*model.AuditLog, error) {
	return s.repo.FindByID(id)
}

// Anomalies evaluates three audit-log heuristics over recent activity. They are
// deliberately simple, indexed queries so the audit page can load them inline.
func (s *auditService) Anomalies() ([]AuditAnomaly, error) {
	out := make([]AuditAnomaly, 0, 3)
	if s.db == nil {
		return out, nil
	}
	now := time.Now()

	var bulkDeletes int64
	if err := s.db.Model(&model.AuditLog{}).
		Where("action IN ? AND created_at >= ?",
			[]string{"short_url_batch_delete", "violation_batch_delete"}, now.Add(-24*time.Hour)).
		Count(&bulkDeletes).Error; err != nil {
		return nil, err
	}
	out = append(out, AuditAnomaly{
		Key: "bulk_delete", Label: "批量删除", Window: "近 24 小时",
		Description: "检测到批量删除操作，请确认是否本人执行", Count: bulkDeletes,
		Severity: anomalySeverity(bulkDeletes > 0, "warn"),
	})

	var offHours int64
	sensitive := []string{
		"config_batch_update", "config_rollback", "user_delete", "user_roles",
		"role_update", "role_permissions", "short_url_batch_delete", "violation_batch_delete",
	}
	if err := s.db.Model(&model.AuditLog{}).
		Where("action IN ? AND created_at >= ? AND HOUR(created_at) < 6",
			sensitive, now.AddDate(0, 0, -7)).
		Count(&offHours).Error; err != nil {
		return nil, err
	}
	out = append(out, AuditAnomaly{
		Key: "off_hours", Label: "非工作时间敏感操作", Window: "近 7 天 00:00–06:00",
		Description: "凌晨时段出现配置变更、权限或删除类操作", Count: offHours,
		Severity: anomalySeverity(offHours > 0, "bad"),
	})

	var imports int64
	if err := s.db.Model(&model.AuditLog{}).
		Where("action IN ? AND created_at >= ?",
			[]string{"short_url_import", "short_url_batch_create"}, now.Add(-24*time.Hour)).
		Count(&imports).Error; err != nil {
		return nil, err
	}
	out = append(out, AuditAnomaly{
		Key: "bulk_import", Label: "批量导入", Window: "近 24 小时",
		Description: "批量创建 / 导入频次偏高时建议核对来源", Count: imports,
		Severity: anomalySeverity(imports > 5, "warn"),
	})
	return out, nil
}

func anomalySeverity(trigger bool, level string) string {
	if trigger {
		return level
	}
	return "ok"
}
