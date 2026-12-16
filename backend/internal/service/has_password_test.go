package service

import (
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
)

// The edit form decides whether to offer "保留现有密码" from has_password. The
// flag is derived from PasswordHash (never serialised), and only the list /
// detail responses used to derive it — create / edit / restore returned the
// raw record with has_password=false even when a password was set.
func TestCreate_ReportsHasPassword(t *testing.T) {
	sr := newMockShortRepo()
	svc := buildService(sr, &mockDomainRepo{})

	withPw, err := svc.Create("https://example.com/with-pw", "", 0, nil, nil, "test", "127.0.0.1", "s3cret-pass")
	if err != nil {
		t.Fatalf("Create(with password) failed: %v", err)
	}
	if !withPw.HasPassword {
		t.Fatal("设置密码后 has_password 仍为 false")
	}

	open, err := svc.Create("https://example.com/open", "", 0, nil, nil, "test", "127.0.0.1", "")
	if err != nil {
		t.Fatalf("Create(no password) failed: %v", err)
	}
	if open.HasPassword {
		t.Fatal("未设密码却报 has_password=true")
	}
}

func TestUpdate_ReportsHasPassword(t *testing.T) {
	sr := newMockShortRepo()
	svc := buildService(sr, &mockDomainRepo{})

	rec, err := svc.Create("https://example.com/target", "", 0, nil, nil, "test", "127.0.0.1", "")
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	set := "s3cret-pass"
	updated, err := svc.Update(rec.ID, "", "", nil, nil, nil, nil, &set)
	if err != nil {
		t.Fatalf("Update(set password) failed: %v", err)
	}
	if !updated.HasPassword {
		t.Fatal("设密码后 Update 返回 has_password=false")
	}

	clear := ""
	cleared, err := svc.Update(rec.ID, "", "", nil, nil, nil, nil, &clear)
	if err != nil {
		t.Fatalf("Update(clear password) failed: %v", err)
	}
	if cleared.HasPassword {
		t.Fatal("清除密码后 Update 仍报 has_password=true")
	}
}

func TestListAndGet_ReportHasPassword(t *testing.T) {
	sr := newMockShortRepo()
	svc := buildService(sr, &mockDomainRepo{})

	rec, err := svc.Create("https://example.com/a", "", 0, nil, nil, "test", "127.0.0.1", "s3cret-pass")
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	got, err := svc.GetByID(rec.ID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if !got.HasPassword {
		t.Fatal("GetByID 未推导 has_password")
	}

	sr.listFn = func(repository.ShortUrlFilters) []model.ShortUrl {
		return []model.ShortUrl{*got}
	}
	rows, _, err := svc.List(1, 10, repository.ShortUrlFilters{})
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(rows) != 1 || !rows[0].HasPassword {
		t.Fatal("List 未推导 has_password")
	}
}

func TestBatchOutcomes_ReportHasPassword(t *testing.T) {
	sr := newMockShortRepo()
	svc := buildService(sr, &mockDomainRepo{})

	outcomes := svc.BatchCreate([]string{"https://example.com/b1"}, nil, nil, "127.0.0.1")
	if len(outcomes) != 1 || outcomes[0].Record == nil {
		t.Fatalf("BatchCreate unexpected outcome: %+v", outcomes)
	}
	if outcomes[0].Record.HasPassword {
		t.Fatal("批量建链未设密码却报 has_password=true")
	}
}
