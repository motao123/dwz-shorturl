package service

import (
	"errors"
	"strings"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"

	"gorm.io/gorm"
)

var (
	ErrWorkspaceNotFound       = errors.New("工作区不存在或已停用")
	ErrWorkspaceForbidden      = errors.New("无权访问该工作区")
	ErrWorkspaceNameRequired   = errors.New("请填写工作区名称（1-64 个字符）")
	ErrWorkspaceDefaultLocked  = errors.New("默认工作区不可删除")
	ErrWorkspaceLastOwner      = errors.New("工作区至少需要保留一名所有者")
	ErrWorkspaceMemberExists   = errors.New("该用户已在工作区中")
	ErrWorkspaceMemberNotFound = errors.New("成员不存在")
	ErrWorkspaceUserNotFound   = errors.New("未找到对应的管理员账号（请填写用户名或邮箱）")
	ErrWorkspaceRoleInvalid    = errors.New("工作区角色无效（可选：owner / admin / member）")
	ErrWorkspaceNoAccess       = errors.New("尚未加入任何工作区，请联系管理员或新建工作区")
)

const (
	WorkspaceRoleOwner  = "owner"
	WorkspaceRoleAdmin  = "admin"
	WorkspaceRoleMember = "member"
	// DefaultWorkspaceID is the tenant seeded by migration add_workspaces.sql;
	// every pre-upgrade record and un-scoped caller belongs to it.
	DefaultWorkspaceID uint64 = 1
)

// WorkspaceService owns the team / tenant registry: workspaces, memberships
// and the per-request active-workspace resolution used by the auth chain.
type WorkspaceService interface {
	List(userID uint64, super bool) ([]model.Workspace, error)
	Create(actorID uint64, name, description string) (*model.Workspace, error)
	Update(actorID uint64, super bool, id uint64, name, description string) (*model.Workspace, error)
	Delete(actorID uint64, super bool, id uint64) error
	ListMembers(actorID uint64, super bool, workspaceID uint64) ([]model.WorkspaceMember, error)
	AddMember(actorID uint64, super bool, workspaceID uint64, login, role string) (*model.WorkspaceMember, error)
	UpdateMemberRole(actorID uint64, super bool, workspaceID, targetUserID uint64, role string) error
	RemoveMember(actorID uint64, super bool, workspaceID, targetUserID uint64) error
	// ResolveWorkspace is called by the workspace middleware for every scoped
	// admin request. allowed=false means "reject with 403" (missing membership,
	// disabled or unknown workspace); err is reserved for store failures.
	ResolveWorkspace(userID uint64, super bool, requestedID uint64) (ws *model.Workspace, role string, allowed bool, err error)
	// EnsureMember adds a user to a workspace (no-op when already a member).
	EnsureMember(workspaceID, userID uint64, role string) error
	// AddUserToDefaultWorkspace gives newly created administrators access to the
	// default workspace so they can start working immediately.
	AddUserToDefaultWorkspace(userID uint64) error
	// EnsureDefaultWorkspaceMembers repairs fresh installs where the first
	// administrator was provisioned by init.php / createadmin after the
	// migrations ran: the default workspace then has no members at all. It
	// only acts while the default workspace is empty — a state that cannot be
	// reached legitimately (the last owner can never be removed) — so it is
	// safe to call on every boot and never resurrects removed members.
	EnsureDefaultWorkspaceMembers() (int64, error)
}

type workspaceService struct {
	repo     repository.WorkspaceRepo
	userRepo repository.UserRepo
}

func NewWorkspaceService(repo repository.WorkspaceRepo, userRepo repository.UserRepo) WorkspaceService {
	return &workspaceService{repo: repo, userRepo: userRepo}
}

func validWorkspaceRole(role string) bool {
	switch role {
	case WorkspaceRoleOwner, WorkspaceRoleAdmin, WorkspaceRoleMember:
		return true
	}
	return false
}

func normalizeWorkspaceRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case WorkspaceRoleOwner:
		return WorkspaceRoleOwner
	case WorkspaceRoleAdmin:
		return WorkspaceRoleAdmin
	default:
		return WorkspaceRoleMember
	}
}

func workspaceRoleCanManage(role string) bool {
	return role == WorkspaceRoleOwner || role == WorkspaceRoleAdmin
}

func (s *workspaceService) fillMemberCounts(list []model.Workspace) []model.Workspace {
	for i := range list {
		if n, err := s.repo.CountMembers(list[i].ID); err == nil {
			list[i].MemberCount = n
		}
	}
	return list
}

func (s *workspaceService) List(userID uint64, super bool) ([]model.Workspace, error) {
	if super {
		list, err := s.repo.ListActive()
		if err != nil {
			return nil, err
		}
		for i := range list {
			list[i].MyRole = WorkspaceRoleOwner
		}
		return s.fillMemberCounts(list), nil
	}
	list, err := s.repo.ListActiveByUser(userID)
	if err != nil {
		return nil, err
	}
	return s.fillMemberCounts(list), nil
}

func (s *workspaceService) Create(actorID uint64, name, description string) (*model.Workspace, error) {
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	if name == "" || len([]rune(name)) > 64 {
		return nil, ErrWorkspaceNameRequired
	}
	if len([]rune(description)) > 255 {
		description = string([]rune(description)[:255])
	}
	ws := &model.Workspace{
		Name:        name,
		Description: description,
		OwnerID:     actorID,
		Status:      1,
	}
	if err := s.repo.Create(ws, actorID); err != nil {
		return nil, err
	}
	ws.MyRole = WorkspaceRoleOwner
	ws.MemberCount = 1
	return ws, nil
}

// actorRoleOn returns the caller's effective role on a workspace: super_admin
// is treated as owner. ok=false when the workspace is missing or not visible to
// the caller (non-member).
func (s *workspaceService) actorRoleOn(actorID uint64, super bool, workspaceID uint64) (ws *model.Workspace, role string, err error) {
	ws, err = s.repo.FindByID(workspaceID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", ErrWorkspaceNotFound
		}
		return nil, "", err
	}
	if ws.Status != 1 {
		return nil, "", ErrWorkspaceNotFound
	}
	if super {
		return ws, WorkspaceRoleOwner, nil
	}
	m, err := s.repo.FindMember(workspaceID, actorID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", ErrWorkspaceForbidden
		}
		return nil, "", err
	}
	return ws, m.Role, nil
}

func (s *workspaceService) Update(actorID uint64, super bool, id uint64, name, description string) (*model.Workspace, error) {
	ws, role, err := s.actorRoleOn(actorID, super, id)
	if err != nil {
		return nil, err
	}
	if !workspaceRoleCanManage(role) {
		return nil, ErrWorkspaceForbidden
	}
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	if name != "" {
		if len([]rune(name)) > 64 {
			return nil, ErrWorkspaceNameRequired
		}
		ws.Name = name
	}
	if len([]rune(description)) > 255 {
		description = string([]rune(description)[:255])
	}
	ws.Description = description
	if err := s.repo.Update(ws); err != nil {
		return nil, err
	}
	ws.MyRole = role
	if n, err := s.repo.CountMembers(id); err == nil {
		ws.MemberCount = n
	}
	return ws, nil
}

func (s *workspaceService) Delete(actorID uint64, super bool, id uint64) error {
	if id == DefaultWorkspaceID {
		return ErrWorkspaceDefaultLocked
	}
	_, role, err := s.actorRoleOn(actorID, super, id)
	if err != nil {
		return err
	}
	if role != WorkspaceRoleOwner {
		return ErrWorkspaceForbidden
	}
	return s.repo.SetStatus(id, 0)
}

func (s *workspaceService) ListMembers(actorID uint64, super bool, workspaceID uint64) ([]model.WorkspaceMember, error) {
	if _, _, err := s.actorRoleOn(actorID, super, workspaceID); err != nil {
		return nil, err
	}
	return s.repo.ListMembers(workspaceID)
}

func (s *workspaceService) AddMember(actorID uint64, super bool, workspaceID uint64, login, role string) (*model.WorkspaceMember, error) {
	_, actorRole, err := s.actorRoleOn(actorID, super, workspaceID)
	if err != nil {
		return nil, err
	}
	if !workspaceRoleCanManage(actorRole) {
		return nil, ErrWorkspaceForbidden
	}
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		role = WorkspaceRoleMember
	}
	if !validWorkspaceRole(role) {
		return nil, ErrWorkspaceRoleInvalid
	}
	if actorRole == WorkspaceRoleAdmin && role == WorkspaceRoleOwner {
		return nil, ErrWorkspaceForbidden
	}
	login = strings.TrimSpace(login)
	if login == "" {
		return nil, ErrWorkspaceUserNotFound
	}
	user, err := s.userRepo.FindByUsername(login)
	if err != nil || user == nil {
		user, err = s.userRepo.FindByEmail(login)
	}
	if err != nil || user == nil {
		return nil, ErrWorkspaceUserNotFound
	}
	if user.Status != 1 {
		return nil, errors.New("该管理员账号已被禁用，无法加入工作区")
	}
	if _, err := s.repo.FindMember(workspaceID, user.ID); err == nil {
		return nil, ErrWorkspaceMemberExists
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	now := time.Now()
	m := &model.WorkspaceMember{
		WorkspaceID: workspaceID,
		UserID:      user.ID,
		Role:        role,
		CreatedAt:   now,
		UpdatedAt:   now,
		Username:    user.Username,
		Email:       user.Email,
		DisplayName: user.DisplayName,
	}
	if err := s.repo.AddMember(m); err != nil {
		return nil, err
	}
	return m, nil
}

func (s *workspaceService) UpdateMemberRole(actorID uint64, super bool, workspaceID, targetUserID uint64, role string) error {
	_, actorRole, err := s.actorRoleOn(actorID, super, workspaceID)
	if err != nil {
		return err
	}
	if !workspaceRoleCanManage(actorRole) {
		return ErrWorkspaceForbidden
	}
	role = strings.ToLower(strings.TrimSpace(role))
	if !validWorkspaceRole(role) {
		return ErrWorkspaceRoleInvalid
	}
	target, err := s.repo.FindMember(workspaceID, targetUserID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrWorkspaceMemberNotFound
		}
		return err
	}
	if actorRole == WorkspaceRoleAdmin {
		if target.Role == WorkspaceRoleOwner || role == WorkspaceRoleOwner {
			return ErrWorkspaceForbidden
		}
	}
	if target.Role == WorkspaceRoleOwner && role != WorkspaceRoleOwner {
		owners, err := s.repo.CountOwners(workspaceID)
		if err != nil {
			return err
		}
		if owners <= 1 {
			return ErrWorkspaceLastOwner
		}
	}
	return s.repo.UpdateMemberRole(workspaceID, targetUserID, role)
}

func (s *workspaceService) RemoveMember(actorID uint64, super bool, workspaceID, targetUserID uint64) error {
	_, actorRole, err := s.actorRoleOn(actorID, super, workspaceID)
	if err != nil {
		return err
	}
	if !workspaceRoleCanManage(actorRole) {
		return ErrWorkspaceForbidden
	}
	target, err := s.repo.FindMember(workspaceID, targetUserID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrWorkspaceMemberNotFound
		}
		return err
	}
	if actorRole == WorkspaceRoleAdmin && target.Role != WorkspaceRoleMember {
		return ErrWorkspaceForbidden
	}
	if target.Role == WorkspaceRoleOwner {
		owners, err := s.repo.CountOwners(workspaceID)
		if err != nil {
			return err
		}
		if owners <= 1 {
			return ErrWorkspaceLastOwner
		}
	}
	_, err = s.repo.RemoveMember(workspaceID, targetUserID)
	return err
}

func (s *workspaceService) ResolveWorkspace(userID uint64, super bool, requestedID uint64) (*model.Workspace, string, bool, error) {
	if super {
		if requestedID == 0 {
			ws, err := s.repo.FindByID(DefaultWorkspaceID)
			if err == nil && ws.Status == 1 {
				return ws, WorkspaceRoleOwner, true, nil
			}
			list, lerr := s.repo.ListActive()
			if lerr != nil {
				return nil, "", false, lerr
			}
			if len(list) == 0 {
				return nil, "", false, nil
			}
			return &list[0], WorkspaceRoleOwner, true, nil
		}
		ws, err := s.repo.FindByID(requestedID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, "", false, nil
			}
			return nil, "", false, err
		}
		if ws.Status != 1 {
			return nil, "", false, nil
		}
		return ws, WorkspaceRoleOwner, true, nil
	}

	if requestedID == 0 {
		list, err := s.repo.ListActiveByUser(userID)
		if err != nil {
			return nil, "", false, err
		}
		if len(list) == 0 {
			return nil, "", false, ErrWorkspaceNoAccess
		}
		w := list[0]
		return &w, w.MyRole, true, nil
	}
	ws, err := s.repo.FindByID(requestedID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", false, nil
		}
		return nil, "", false, err
	}
	if ws.Status != 1 {
		return nil, "", false, nil
	}
	member, err := s.repo.FindMember(requestedID, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", false, nil
		}
		return nil, "", false, err
	}
	return ws, member.Role, true, nil
}

func (s *workspaceService) EnsureMember(workspaceID, userID uint64, role string) error {
	if workspaceID == 0 || userID == 0 {
		return nil
	}
	role = normalizeWorkspaceRole(role)
	if _, err := s.repo.FindMember(workspaceID, userID); err == nil {
		return nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	now := time.Now()
	return s.repo.AddMember(&model.WorkspaceMember{
		WorkspaceID: workspaceID,
		UserID:      userID,
		Role:        role,
		CreatedAt:   now,
		UpdatedAt:   now,
	})
}

func (s *workspaceService) AddUserToDefaultWorkspace(userID uint64) error {
	err := s.EnsureMember(DefaultWorkspaceID, userID, WorkspaceRoleMember)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "duplicate") {
		return nil
	}
	return err
}

func (s *workspaceService) EnsureDefaultWorkspaceMembers() (int64, error) {
	if s.repo == nil {
		return 0, nil
	}
	n, err := s.repo.CountMembers(DefaultWorkspaceID)
	if err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, nil
	}
	return s.repo.BackfillMembers(DefaultWorkspaceID)
}
