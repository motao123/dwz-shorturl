package service

import (
	"errors"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
)

type fakeWorkspaceRepo struct {
	workspaces    []model.Workspace
	members       []model.WorkspaceMember
	nextWS        uint64
	nextMem       uint64
	backfillCalls int
	backfillUsers int64
}

func newFakeWorkspaceRepo() *fakeWorkspaceRepo {
	now := time.Now()
	return &fakeWorkspaceRepo{
		workspaces: []model.Workspace{{ID: 1, Name: "默认工作区", Status: 1, OwnerID: 1, CreatedAt: now, UpdatedAt: now}},
		nextWS:     1,
	}
}

func (f *fakeWorkspaceRepo) ListActive() ([]model.Workspace, error) {
	out := []model.Workspace{}
	for _, w := range f.workspaces {
		if w.Status == 1 {
			out = append(out, w)
		}
	}
	return out, nil
}

func (f *fakeWorkspaceRepo) ListActiveByUser(userID uint64) ([]model.Workspace, error) {
	out := []model.Workspace{}
	for _, m := range f.members {
		if m.UserID != userID {
			continue
		}
		for _, w := range f.workspaces {
			if w.ID == m.WorkspaceID && w.Status == 1 {
				cp := w
				cp.MyRole = m.Role
				out = append(out, cp)
			}
		}
	}
	return out, nil
}

func (f *fakeWorkspaceRepo) FindByID(id uint64) (*model.Workspace, error) {
	for i := range f.workspaces {
		if f.workspaces[i].ID == id {
			cp := f.workspaces[i]
			return &cp, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (f *fakeWorkspaceRepo) Create(ws *model.Workspace, ownerID uint64) error {
	f.nextWS++
	ws.ID = f.nextWS
	f.workspaces = append(f.workspaces, *ws)
	f.nextMem++
	f.members = append(f.members, model.WorkspaceMember{
		ID: f.nextMem, WorkspaceID: ws.ID, UserID: ownerID, Role: WorkspaceRoleOwner,
	})
	return nil
}

func (f *fakeWorkspaceRepo) Update(ws *model.Workspace) error {
	for i := range f.workspaces {
		if f.workspaces[i].ID == ws.ID {
			f.workspaces[i].Name = ws.Name
			f.workspaces[i].Description = ws.Description
		}
	}
	return nil
}

func (f *fakeWorkspaceRepo) SetStatus(id uint64, status int8) error {
	for i := range f.workspaces {
		if f.workspaces[i].ID == id {
			f.workspaces[i].Status = status
		}
	}
	return nil
}

func (f *fakeWorkspaceRepo) FindMember(workspaceID, userID uint64) (*model.WorkspaceMember, error) {
	for i := range f.members {
		if f.members[i].WorkspaceID == workspaceID && f.members[i].UserID == userID {
			cp := f.members[i]
			return &cp, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (f *fakeWorkspaceRepo) ListMembers(workspaceID uint64) ([]model.WorkspaceMember, error) {
	out := []model.WorkspaceMember{}
	for _, m := range f.members {
		if m.WorkspaceID == workspaceID {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *fakeWorkspaceRepo) AddMember(m *model.WorkspaceMember) error {
	f.nextMem++
	m.ID = f.nextMem
	f.members = append(f.members, *m)
	return nil
}

func (f *fakeWorkspaceRepo) UpdateMemberRole(workspaceID, userID uint64, role string) error {
	for i := range f.members {
		if f.members[i].WorkspaceID == workspaceID && f.members[i].UserID == userID {
			f.members[i].Role = role
		}
	}
	return nil
}

func (f *fakeWorkspaceRepo) RemoveMember(workspaceID, userID uint64) (int64, error) {
	kept := f.members[:0]
	var n int64
	for _, m := range f.members {
		if m.WorkspaceID == workspaceID && m.UserID == userID {
			n++
			continue
		}
		kept = append(kept, m)
	}
	f.members = kept
	return n, nil
}

func (f *fakeWorkspaceRepo) CountMembers(workspaceID uint64) (int64, error) {
	var n int64
	for _, m := range f.members {
		if m.WorkspaceID == workspaceID {
			n++
		}
	}
	return n, nil
}

func (f *fakeWorkspaceRepo) CountOwners(workspaceID uint64) (int64, error) {
	var n int64
	for _, m := range f.members {
		if m.WorkspaceID == workspaceID && m.Role == WorkspaceRoleOwner {
			n++
		}
	}
	return n, nil
}

func (f *fakeWorkspaceRepo) BackfillMembers(workspaceID uint64) (int64, error) {
	f.backfillCalls++
	var added int64
	for i := int64(0); i < f.backfillUsers; i++ {
		f.nextMem++
		f.members = append(f.members, model.WorkspaceMember{
			ID: f.nextMem, WorkspaceID: workspaceID, UserID: uint64(100 + i), Role: WorkspaceRoleOwner,
		})
		added++
	}
	return added, nil
}

type workspaceUserRepo struct {
	*fakeUserRepo
	user *model.User
}

func newWorkspaceUserRepo(u *model.User) *workspaceUserRepo {
	return &workspaceUserRepo{fakeUserRepo: &fakeUserRepo{user: u}, user: u}
}

func (r *workspaceUserRepo) FindByUsername(name string) (*model.User, error) {
	if r.user != nil && r.user.Username == name {
		return r.user, nil
	}
	return nil, errors.New("not found")
}

func (r *workspaceUserRepo) FindByEmail(email string) (*model.User, error) {
	if r.user != nil && r.user.Email == email {
		return r.user, nil
	}
	return nil, errors.New("not found")
}

// seedOwner makes userID an owner of the default workspace.
func (f *fakeWorkspaceRepo) seedOwner(userID uint64) {
	f.nextMem++
	f.members = append(f.members, model.WorkspaceMember{ID: f.nextMem, WorkspaceID: 1, UserID: userID, Role: WorkspaceRoleOwner})
}

func TestWorkspaceLifecycleAndDefaultLock(t *testing.T) {
	repo := newFakeWorkspaceRepo()
	repo.seedOwner(1)
	svc := NewWorkspaceService(repo, newWorkspaceUserRepo(&model.User{ID: 2, Username: "alice", Email: "alice@example.com", Status: 1}))

	ws, err := svc.Create(2, " 品牌 A ", " 活动专用 ")
	if err != nil {
		t.Fatal(err)
	}
	if ws.Name != "品牌 A" || ws.Description != "活动专用" || ws.MyRole != WorkspaceRoleOwner || ws.ID <= 1 {
		t.Fatalf("unexpected workspace: %+v", ws)
	}
	list, err := svc.List(2, false)
	if err != nil || len(list) != 1 || list[0].ID != ws.ID || list[0].MyRole != WorkspaceRoleOwner || list[0].MemberCount != 1 {
		t.Fatalf("List(owner): %+v err=%v", list, err)
	}
	// super_admin sees every active workspace
	all, err := svc.List(99, true)
	if err != nil || len(all) != 2 {
		t.Fatalf("List(super): %+v err=%v", all, err)
	}

	// default workspace can never be deleted
	if err := svc.Delete(2, false, DefaultWorkspaceID); !errors.Is(err, ErrWorkspaceDefaultLocked) {
		t.Fatalf("delete default: %v", err)
	}
	// non-owner cannot delete
	repo.members = append(repo.members, model.WorkspaceMember{WorkspaceID: ws.ID, UserID: 5, Role: WorkspaceRoleMember})
	if err := svc.Delete(5, false, ws.ID); !errors.Is(err, ErrWorkspaceForbidden) {
		t.Fatalf("member deleting workspace: %v", err)
	}
	if err := svc.Delete(2, false, ws.ID); err != nil {
		t.Fatalf("owner delete: %v", err)
	}
	if got := repo.workspaces[1].Status; got != 0 {
		t.Fatalf("deleted workspace status = %d, want 0", got)
	}
	// deleted workspace disappears from super_admin list and cannot be resolved
	if _, _, allowed, err := svc.ResolveWorkspace(2, false, ws.ID); err != nil || allowed {
		t.Fatalf("deleted workspace must be denied: allowed=%v err=%v", allowed, err)
	}
}

func TestWorkspaceMemberRules(t *testing.T) {
	repo := newFakeWorkspaceRepo()
	repo.seedOwner(1)
	alice := &model.User{ID: 2, Username: "alice", Email: "alice@example.com", Status: 1}
	svc := NewWorkspaceService(repo, newWorkspaceUserRepo(alice))

	ws, _ := svc.Create(1, "品牌 A", "")
	// Add member by username (falls through to email when username misses).
	if _, err := svc.AddMember(1, false, ws.ID, "alice@example.com", WorkspaceRoleMember); err != nil {
		t.Fatalf("add member: %v", err)
	}
	if _, err := svc.AddMember(1, false, ws.ID, "alice@example.com", WorkspaceRoleMember); !errors.Is(err, ErrWorkspaceMemberExists) {
		t.Fatalf("duplicate member: %v", err)
	}
	// A plain member cannot manage members.
	if err := svc.UpdateMemberRole(2, false, ws.ID, 2, WorkspaceRoleAdmin); !errors.Is(err, ErrWorkspaceForbidden) {
		t.Fatalf("member updating role: %v", err)
	}
	// Promote alice to admin; admin cannot grant owner nor touch the owner.
	if err := svc.UpdateMemberRole(1, false, ws.ID, 2, WorkspaceRoleAdmin); err != nil {
		t.Fatal(err)
	}
	if err := svc.UpdateMemberRole(2, false, ws.ID, 2, WorkspaceRoleOwner); !errors.Is(err, ErrWorkspaceForbidden) {
		t.Fatalf("admin self-promote to owner: %v", err)
	}
	if err := svc.RemoveMember(2, false, ws.ID, 1); !errors.Is(err, ErrWorkspaceForbidden) {
		t.Fatalf("admin removing owner: %v", err)
	}
	// Last owner cannot be demoted or removed.
	if err := svc.UpdateMemberRole(1, false, ws.ID, 1, WorkspaceRoleMember); !errors.Is(err, ErrWorkspaceLastOwner) {
		t.Fatalf("demoting last owner: %v", err)
	}
	if err := svc.RemoveMember(1, false, ws.ID, 1); !errors.Is(err, ErrWorkspaceLastOwner) {
		t.Fatalf("removing last owner: %v", err)
	}
	// Invalid role rejected.
	if err := svc.UpdateMemberRole(1, false, ws.ID, 2, "superboss"); !errors.Is(err, ErrWorkspaceRoleInvalid) {
		t.Fatalf("invalid role: %v", err)
	}
	// Admin removes a plain member.
	repo.members = append(repo.members, model.WorkspaceMember{WorkspaceID: ws.ID, UserID: 9, Role: WorkspaceRoleMember})
	if err := svc.RemoveMember(2, false, ws.ID, 9); err != nil {
		t.Fatalf("admin removing member: %v", err)
	}
}

func TestWorkspaceResolve(t *testing.T) {
	repo := newFakeWorkspaceRepo()
	repo.seedOwner(1)
	svc := NewWorkspaceService(repo, newWorkspaceUserRepo(&model.User{ID: 2, Username: "alice", Email: "a@b.c", Status: 1}))
	wsB, _ := svc.Create(1, "品牌 B", "")
	_, _ = svc.AddMember(1, false, wsB.ID, "alice", WorkspaceRoleMember)

	// Non-super default: first membership (workspace 1).
	ws, role, allowed, err := svc.ResolveWorkspace(1, false, 0)
	if err != nil || !allowed || ws.ID != 1 || role != WorkspaceRoleOwner {
		t.Fatalf("owner default resolve: ws=%v role=%s allowed=%v err=%v", ws, role, allowed, err)
	}
	// Explicit workspace where the user is a member.
	ws, role, allowed, err = svc.ResolveWorkspace(2, false, wsB.ID)
	if err != nil || !allowed || ws.ID != wsB.ID || role != WorkspaceRoleMember {
		t.Fatalf("member explicit resolve: ws=%v role=%s allowed=%v err=%v", ws, role, allowed, err)
	}
	// Explicit workspace where the user is NOT a member → denied, no error.
	if _, _, allowed, err = svc.ResolveWorkspace(2, false, DefaultWorkspaceID); err != nil || allowed {
		t.Fatalf("non-member must be denied: allowed=%v err=%v", allowed, err)
	}
	// User with no membership at all cannot resolve any workspace.
	if _, _, allowed, err = svc.ResolveWorkspace(77, false, 0); allowed || !errors.Is(err, ErrWorkspaceNoAccess) {
		t.Fatalf("no-workspace user: allowed=%v err=%v", allowed, err)
	}
	// super_admin can pick any active workspace; unknown id is denied.
	ws, role, allowed, err = svc.ResolveWorkspace(99, true, wsB.ID)
	if err != nil || !allowed || ws.ID != wsB.ID || role != WorkspaceRoleOwner {
		t.Fatalf("super resolve: ws=%v role=%s allowed=%v err=%v", ws, role, allowed, err)
	}
	if _, _, allowed, err = svc.ResolveWorkspace(99, true, 9999); err != nil || allowed {
		t.Fatalf("super unknown workspace: allowed=%v err=%v", allowed, err)
	}
	// Default for super_admin is workspace 1.
	ws, _, allowed, _ = svc.ResolveWorkspace(99, true, 0)
	if !allowed || ws.ID != 1 {
		t.Fatalf("super default workspace: %+v allowed=%v", ws, allowed)
	}
}

func TestWorkspaceAddMemberValidation(t *testing.T) {
	repo := newFakeWorkspaceRepo()
	repo.seedOwner(1)
	svc := NewWorkspaceService(repo, newWorkspaceUserRepo(&model.User{ID: 2, Username: "alice", Email: "a@b.c", Status: 1}))
	ws, _ := svc.Create(1, "品牌 A", "")
	if _, err := svc.AddMember(1, false, ws.ID, "nobody", "member"); !errors.Is(err, ErrWorkspaceUserNotFound) {
		t.Fatalf("unknown login: %v", err)
	}
	if _, err := svc.AddMember(1, false, ws.ID, "alice", "boss"); !errors.Is(err, ErrWorkspaceRoleInvalid) {
		t.Fatalf("invalid role: %v", err)
	}
	if err := svc.EnsureMember(ws.ID, 2, "member"); err != nil {
		t.Fatalf("ensure member: %v", err)
	}
	if err := svc.EnsureMember(ws.ID, 2, "member"); err != nil {
		t.Fatalf("ensure member must be idempotent: %v", err)
	}
	if err := svc.AddUserToDefaultWorkspace(2); err != nil {
		t.Fatalf("default membership: %v", err)
	}
	// Sanity check error strings are user-facing Chinese, not empty.
	if !strings.Contains(ErrWorkspaceNameRequired.Error(), "工作区") {
		t.Fatal("workspace error messages must stay localized")
	}
}

// A fresh deployment creates its first administrator after the migrations ran
// (init.php / createadmin), so the default workspace can end up with zero
// members. The boot-time repair must backfill it once and never touch a
// workspace that already has members.
func TestEnsureDefaultWorkspaceMembersRepairsOnlyEmptyDefault(t *testing.T) {
	repo := newFakeWorkspaceRepo()
	repo.backfillUsers = 1
	svc := NewWorkspaceService(repo, newWorkspaceUserRepo(&model.User{ID: 100, Username: "admin", Status: 1}))

	n, err := svc.EnsureDefaultWorkspaceMembers()
	if err != nil || n != 1 || repo.backfillCalls != 1 {
		t.Fatalf("empty default repair: n=%d calls=%d err=%v", n, repo.backfillCalls, err)
	}
	m, err := repo.FindMember(DefaultWorkspaceID, 100)
	if err != nil || m.Role != WorkspaceRoleOwner {
		t.Fatalf("backfilled membership: %+v err=%v", m, err)
	}
	// Second boot: the workspace is no longer empty, so no second backfill runs.
	n, err = svc.EnsureDefaultWorkspaceMembers()
	if err != nil || n != 0 || repo.backfillCalls != 1 {
		t.Fatalf("repair must not run on a populated workspace: n=%d calls=%d err=%v", n, repo.backfillCalls, err)
	}

	// A default workspace that already has a member is left untouched.
	repo2 := newFakeWorkspaceRepo()
	repo2.seedOwner(7)
	repo2.backfillUsers = 1
	svc2 := NewWorkspaceService(repo2, newWorkspaceUserRepo(&model.User{ID: 7, Username: "admin", Status: 1}))
	n, err = svc2.EnsureDefaultWorkspaceMembers()
	if err != nil || n != 0 || repo2.backfillCalls != 0 {
		t.Fatalf("populated default workspace must not be backfilled: n=%d calls=%d err=%v", n, repo2.backfillCalls, err)
	}
}
