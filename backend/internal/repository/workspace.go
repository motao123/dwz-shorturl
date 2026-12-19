package repository

import (
	"errors"
	"time"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
)

// WorkspaceRepo persists workspaces and their administrator memberships.
// Resources scoped to a workspace (short links, domains, API keys, webhooks,
// audit logs) carry workspace_id; this repo only owns the tenant registry.
type WorkspaceRepo interface {
	// ListActive returns every enabled workspace, ordered by id.
	ListActive() ([]model.Workspace, error)
	// ListActiveByUser returns enabled workspaces the user belongs to, with
	// MyRole filled from workspace_members.
	ListActiveByUser(userID uint64) ([]model.Workspace, error)
	FindByID(id uint64) (*model.Workspace, error)
	// Create inserts the workspace and its owner membership in one transaction.
	Create(ws *model.Workspace, ownerID uint64) error
	Update(ws *model.Workspace) error
	SetStatus(id uint64, status int8) error
	FindMember(workspaceID, userID uint64) (*model.WorkspaceMember, error)
	ListMembers(workspaceID uint64) ([]model.WorkspaceMember, error)
	AddMember(m *model.WorkspaceMember) error
	UpdateMemberRole(workspaceID, userID uint64, role string) error
	RemoveMember(workspaceID, userID uint64) (int64, error)
	CountMembers(workspaceID uint64) (int64, error)
	CountOwners(workspaceID uint64) (int64, error)
	// BackfillMembers adds every non-deleted user without a membership in
	// workspaceID (administrators as owner, everyone else as member), mirroring
	// the backfill in migration add_workspaces.sql. It is idempotent
	// (INSERT IGNORE) and returns how many rows were inserted.
	BackfillMembers(workspaceID uint64) (int64, error)
}

type workspaceRepo struct {
	db *gorm.DB
}

func NewWorkspaceRepo(db *gorm.DB) WorkspaceRepo {
	return &workspaceRepo{db: db}
}

func (r *workspaceRepo) ListActive() ([]model.Workspace, error) {
	if r.db == nil {
		return []model.Workspace{}, nil
	}
	var list []model.Workspace
	err := r.db.Where("status = 1").Order("id ASC").Find(&list).Error
	if list == nil {
		list = []model.Workspace{}
	}
	return list, err
}

func (r *workspaceRepo) ListActiveByUser(userID uint64) ([]model.Workspace, error) {
	if r.db == nil {
		return []model.Workspace{}, nil
	}
	type row struct {
		ID          uint64
		Name        string
		Description string
		OwnerID     uint64
		Status      int8
		CreatedAt   time.Time
		UpdatedAt   time.Time
		MyRole      string
	}
	var rows []row
	err := r.db.Table("workspaces w").
		Select("w.id, w.name, w.description, w.owner_id, w.status, w.created_at, w.updated_at, wm.role AS my_role").
		Joins("JOIN workspace_members wm ON wm.workspace_id = w.id").
		Where("wm.user_id = ? AND w.status = 1", userID).
		Order("w.id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]model.Workspace, 0, len(rows))
	for _, rr := range rows {
		out = append(out, model.Workspace{
			ID:          rr.ID,
			Name:        rr.Name,
			Description: rr.Description,
			OwnerID:     rr.OwnerID,
			Status:      rr.Status,
			CreatedAt:   rr.CreatedAt,
			UpdatedAt:   rr.UpdatedAt,
			MyRole:      rr.MyRole,
		})
	}
	return out, nil
}

func (r *workspaceRepo) FindByID(id uint64) (*model.Workspace, error) {
	if r.db == nil {
		return nil, errors.New("database unavailable")
	}
	var ws model.Workspace
	if err := r.db.First(&ws, id).Error; err != nil {
		return nil, err
	}
	return &ws, nil
}

func (r *workspaceRepo) Create(ws *model.Workspace, ownerID uint64) error {
	if r.db == nil {
		return errors.New("database unavailable")
	}
	return r.db.Transaction(func(tx *gorm.DB) error {
		if ws.Status == 0 {
			ws.Status = 1
		}
		if ws.OwnerID == 0 {
			ws.OwnerID = ownerID
		}
		if err := tx.Create(ws).Error; err != nil {
			return err
		}
		now := time.Now()
		member := &model.WorkspaceMember{
			WorkspaceID: ws.ID,
			UserID:      ownerID,
			Role:        "owner",
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		return tx.Create(member).Error
	})
}

func (r *workspaceRepo) Update(ws *model.Workspace) error {
	if r.db == nil {
		return errors.New("database unavailable")
	}
	return r.db.Model(&model.Workspace{}).Where("id = ?", ws.ID).
		Updates(map[string]interface{}{
			"name":        ws.Name,
			"description": ws.Description,
		}).Error
}

func (r *workspaceRepo) SetStatus(id uint64, status int8) error {
	if r.db == nil {
		return errors.New("database unavailable")
	}
	return r.db.Model(&model.Workspace{}).Where("id = ?", id).Update("status", status).Error
}

func (r *workspaceRepo) FindMember(workspaceID, userID uint64) (*model.WorkspaceMember, error) {
	if r.db == nil {
		return nil, errors.New("database unavailable")
	}
	var m model.WorkspaceMember
	if err := r.db.Where("workspace_id = ? AND user_id = ?", workspaceID, userID).First(&m).Error; err != nil {
		return nil, err
	}
	return &m, nil
}

func (r *workspaceRepo) ListMembers(workspaceID uint64) ([]model.WorkspaceMember, error) {
	if r.db == nil {
		return []model.WorkspaceMember{}, nil
	}
	// Scan into a dedicated row struct: model.WorkspaceMember marks the joined
	// display fields as gorm:"-", so scanning straight into it left username /
	// email / display_name empty in the member dialog.
	type memberRow struct {
		ID          uint64
		WorkspaceID uint64
		UserID      uint64
		Role        string
		CreatedAt   time.Time
		UpdatedAt   time.Time
		Username    string
		Email       string
		DisplayName string
	}
	var rows []memberRow
	err := r.db.Table("workspace_members wm").
		Select("wm.id, wm.workspace_id, wm.user_id, wm.role, wm.created_at, wm.updated_at, u.username, u.email, COALESCE(u.display_name, '') AS display_name").
		Joins("JOIN users u ON u.id = wm.user_id").
		Where("wm.workspace_id = ?", workspaceID).
		Order("CASE wm.role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 ELSE 2 END, wm.id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]model.WorkspaceMember, 0, len(rows))
	for _, rr := range rows {
		out = append(out, model.WorkspaceMember{
			ID:          rr.ID,
			WorkspaceID: rr.WorkspaceID,
			UserID:      rr.UserID,
			Role:        rr.Role,
			CreatedAt:   rr.CreatedAt,
			UpdatedAt:   rr.UpdatedAt,
			Username:    rr.Username,
			Email:       rr.Email,
			DisplayName: rr.DisplayName,
		})
	}
	return out, nil
}

func (r *workspaceRepo) AddMember(m *model.WorkspaceMember) error {
	if r.db == nil {
		return errors.New("database unavailable")
	}
	if m.Role == "" {
		m.Role = "member"
	}
	return r.db.Create(m).Error
}

func (r *workspaceRepo) UpdateMemberRole(workspaceID, userID uint64, role string) error {
	if r.db == nil {
		return errors.New("database unavailable")
	}
	return r.db.Model(&model.WorkspaceMember{}).
		Where("workspace_id = ? AND user_id = ?", workspaceID, userID).
		Update("role", role).Error
}

func (r *workspaceRepo) RemoveMember(workspaceID, userID uint64) (int64, error) {
	if r.db == nil {
		return 0, errors.New("database unavailable")
	}
	res := r.db.Where("workspace_id = ? AND user_id = ?", workspaceID, userID).Delete(&model.WorkspaceMember{})
	return res.RowsAffected, res.Error
}

func (r *workspaceRepo) CountMembers(workspaceID uint64) (int64, error) {
	if r.db == nil {
		return 0, nil
	}
	var n int64
	err := r.db.Model(&model.WorkspaceMember{}).Where("workspace_id = ?", workspaceID).Count(&n).Error
	return n, err
}

func (r *workspaceRepo) CountOwners(workspaceID uint64) (int64, error) {
	if r.db == nil {
		return 0, nil
	}
	var n int64
	err := r.db.Model(&model.WorkspaceMember{}).Where("workspace_id = ? AND role = 'owner'", workspaceID).Count(&n).Error
	return n, err
}

func (r *workspaceRepo) BackfillMembers(workspaceID uint64) (int64, error) {
	if r.db == nil {
		return 0, errors.New("database unavailable")
	}
	// Same role rule as migration add_workspaces.sql: super_admin / admin become
	// owners, everybody else a plain member. INSERT IGNORE keeps concurrent
	// starts safe (the unique key on workspace_id+user_id drops duplicates).
	res := r.db.Exec(`
INSERT IGNORE INTO workspace_members (workspace_id, user_id, role, created_at, updated_at)
SELECT ?, u.id,
  IF(EXISTS(
    SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id
    WHERE ur.user_id = u.id AND r.name IN ('super_admin', 'admin')
  ), 'owner', 'member'),
  NOW(), NOW()
FROM users u
WHERE u.deleted_at IS NULL`, workspaceID)
	return res.RowsAffected, res.Error
}
