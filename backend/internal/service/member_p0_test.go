package service

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
)

// #63: the member console writes (delete / edit / expire / renew) live outside
// shortUrlService and used to drop nothing from the redirect cache, so /r/:code
// kept serving the stale snapshot for up to an hour while do.php already showed
// the new state. These tests pin the cache invalidation on every member write.

type cacheRecordingService struct {
	ShortUrlService
	invalidated []string
}

func (r *cacheRecordingService) InvalidateCache(uid string) {
	r.invalidated = append(r.invalidated, uid)
}

func newMemberFixture(t *testing.T, record *model.ShortUrl, rc *RuntimeConfig) (*memberApiService, *cacheRecordingService, *mockShortRepo) {
	t.Helper()
	sr := newMockShortRepo()
	dr := &mockDomainRepo{}
	base := buildService(sr, dr)
	if rc != nil {
		base = base.WithSettings(rc)
	}
	rec := &cacheRecordingService{ShortUrlService: base}
	if record != nil {
		// The mock assigns its own sequential id on create; the tests use it.
		if err := sr.Create(record); err != nil {
			t.Fatal(err)
		}
	}
	mRepo := &memberRepoStub{member: &model.Member{ID: 7, Status: 1, EmailVerified: 1}}
	svc := NewMemberApiService(sr, nil, mRepo, nil, nil, rec).(*memberApiService)
	return svc, rec, sr
}

func memberLink() *model.ShortUrl {
	id := uint64(7)
	return &model.ShortUrl{
		ID:       11,
		UID:      "abc123",
		LongURL:  "https://example.com/a",
		URLHash:  urlHash("https://example.com/a", "m:7"),
		MemberID: &id,
		Status:   1,
	}
}

func TestMemberDeleteLink_InvalidatesRedirectCache(t *testing.T) {
	link := memberLink()
	svc, rec, _ := newMemberFixture(t, link, nil)
	if err := svc.DeleteLink(7, link.ID); err != nil {
		t.Fatalf("DeleteLink failed: %v", err)
	}
	if len(rec.invalidated) != 1 || rec.invalidated[0] != "abc123" {
		t.Fatalf("expected cache invalidation for abc123, got %v", rec.invalidated)
	}
}

func TestMemberUpdateLink_InvalidatesRedirectCache(t *testing.T) {
	link := memberLink()
	svc, rec, _ := newMemberFixture(t, link, nil)
	if _, err := svc.UpdateLink(7, link.ID, "https://example.com/b", nil, nil, nil); err != nil {
		t.Fatalf("UpdateLink failed: %v", err)
	}
	if len(rec.invalidated) == 0 || rec.invalidated[0] != "abc123" {
		t.Fatalf("expected cache invalidation for abc123, got %v", rec.invalidated)
	}
}

func TestMemberUpdateLink_CanSetAndClearPassword(t *testing.T) {
	link := memberLink()
	svc, _, sr := newMemberFixture(t, link, nil)
	pw := "s3cret-pass"
	if _, err := svc.UpdateLink(7, link.ID, "", nil, nil, &pw); err != nil {
		t.Fatalf("set password: %v", err)
	}
	got, ok := sr.lastUpdates["password_hash"].(string)
	if !ok || got == "" || got == pw || !pkg.CheckPassword(got, pw) {
		t.Fatalf("expected bcrypt hash persisted for new password, got %#v", sr.lastUpdates["password_hash"])
	}
	empty := ""
	if _, err := svc.UpdateLink(7, link.ID, "", nil, nil, &empty); err != nil {
		t.Fatalf("clear password: %v", err)
	}
	if got, ok := sr.lastUpdates["password_hash"].(string); !ok || got != "" {
		t.Fatalf("expected password_hash cleared to empty string, got %#v", sr.lastUpdates["password_hash"])
	}
	// nil keeps the current protection: password_hash must not be written.
	sr.lastUpdates = nil
	if _, err := svc.UpdateLink(7, link.ID, "", nil, nil, nil); err != nil {
		t.Fatalf("keep password: %v", err)
	}
	if _, exists := sr.lastUpdates["password_hash"]; exists {
		t.Fatalf("nil password must not touch password_hash, got %#v", sr.lastUpdates["password_hash"])
	}
}

func TestMemberUpdateLinkExpiry_InvalidatesRedirectCache(t *testing.T) {
	link := memberLink()
	svc, rec, _ := newMemberFixture(t, link, nil)
	if _, err := svc.UpdateLinkExpiry(7, link.ID, 30); err != nil {
		t.Fatalf("UpdateLinkExpiry failed: %v", err)
	}
	if len(rec.invalidated) == 0 || rec.invalidated[0] != "abc123" {
		t.Fatalf("expected cache invalidation for abc123, got %v", rec.invalidated)
	}
}

// RenewExpiring aggregates rows through s.db (gorm), which the mock repos do not
// provide, so its cache invalidation is pinned at source level alongside the
// other write paths: a behavioural test would only cover the methods that exist
// today, while the source assertion also fails when a new member write path skips
// the invalidation.
func TestMemberWritePathsAllInvalidateCache(t *testing.T) {
	root := repoRootForService(t)
	src, err := os.ReadFile(filepath.Join(root, "backend", "internal", "service", "member_api.go"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	for _, name := range []string{"DeleteLink", "UpdateLink", "UpdateLinkExpiry", "RenewExpiring", "createLink"} {
		re := regexp.MustCompile(`(?s)func \(s \*memberApiService\) ` + name + `\(.*?\n}`)
		m := re.FindString(body)
		if m == "" {
			t.Fatalf("could not locate %s; update this test if the method was renamed", name)
		}
		if !strings.Contains(m, "invalidateCache(") {
			t.Errorf("%s no longer invalidates the redirect cache: /r/:code will keep "+
				"serving the stale snapshot while do.php shows the new state (#63)", name)
		}
	}
}

// #63: the member create path re-implemented the validation checks and therefore
// honoured none of the admin governance switches (custom-code gate, expiry
// whitelist, violation rules) that the admin and public API paths enforce.
func TestMemberCreateLink_HonoursGovernanceSwitches(t *testing.T) {
	t.Run("custom code disabled", func(t *testing.T) {
		rc := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{row(KeyAllowCustomCode, "false")}}, nil)
		svc, _, _ := newMemberFixture(t, nil, rc)
		_, err := svc.CreateLink(7, "https://example.com/x", "", "abc123", 0, "1.1.1.1", "", nil)
		if !errors.Is(err, ErrCustomCodeDisabled) {
			t.Fatalf("expected ErrCustomCodeDisabled, got %v", err)
		}
	})

	t.Run("expire days outside whitelist", func(t *testing.T) {
		rc := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{row(KeyAllowedExpireDays, "[0,7]")}}, nil)
		svc, _, _ := newMemberFixture(t, nil, rc)
		_, err := svc.CreateLink(7, "https://example.com/y", "", "", 999, "1.1.1.1", "", nil)
		if !errors.Is(err, ErrExpireDaysNotAllowed) {
			t.Fatalf("expected ErrExpireDaysNotAllowed, got %v", err)
		}
	})

	t.Run("blocked destination", func(t *testing.T) {
		svc, _, _ := newMemberFixture(t, nil, nil)
		_, err := svc.CreateLink(7, "https://www.bet365.com/x", "", "", 0, "1.1.1.1", "", nil)
		if err == nil || !strings.Contains(err.Error(), "blocked") {
			t.Fatalf("expected a violation error, got %v", err)
		}
	})
}

// #63: the member path still derived attempt 0 as md5(url + scope), so knowing
// the long URL was enough to compute another member's short code offline.
func TestMemberCreateLink_FirstGeneratedCodeIsSalted(t *testing.T) {
	svc, _, _ := newMemberFixture(t, nil, nil)
	url := "https://example.com/salt-probe"
	rec, err := svc.CreateLink(7, url, "", "", 0, "1.1.1.1", "", nil)
	if err != nil {
		t.Fatalf("CreateLink failed: %v", err)
	}
	if rec.UID == md5Hash(url+urlScopeSeparator+"m:7") {
		t.Fatal("generated code is the predictable md5(url + scope) again")
	}
}

// #63: the member edit paths must reject what the admin edit path rejects —
// repointing a link at a blocked destination, or an expiry outside the whitelist.
func TestMemberUpdateLink_HonoursGovernanceSwitches(t *testing.T) {
	t.Run("blocked destination", func(t *testing.T) {
		link := memberLink()
		svc, _, _ := newMemberFixture(t, link, nil)
		_, err := svc.UpdateLink(7, link.ID, "https://www.bet365.com/x", nil, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "blocked") {
			t.Fatalf("expected a violation error, got %v", err)
		}
	})

	t.Run("expire days outside whitelist", func(t *testing.T) {
		rc := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{row(KeyAllowedExpireDays, "[0,7]")}}, nil)
		link := memberLink()
		svc, _, _ := newMemberFixture(t, link, rc)
		days := 999
		_, err := svc.UpdateLink(7, link.ID, "", nil, &days, nil)
		if !errors.Is(err, ErrExpireDaysNotAllowed) {
			t.Fatalf("expected ErrExpireDaysNotAllowed, got %v", err)
		}
	})

	t.Run("unchanged target and expiry are not re-validated", func(t *testing.T) {
		rc := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{row(KeyAllowedExpireDays, "[0,7]")}}, nil)
		link := memberLink()
		// Pre-existing link with an expiry no longer on the whitelist: a title-only
		// edit must still work, otherwise tightening the whitelist would freeze the
		// whole console.
		old := time.Now().Add(999 * 24 * time.Hour)
		link.ExpireAt = &old
		svc, _, _ := newMemberFixture(t, link, rc)
		title := "新标题"
		if _, err := svc.UpdateLink(7, link.ID, link.LongURL, &title, nil, nil); err != nil {
			t.Fatalf("title-only edit should pass, got %v", err)
		}
	})

	t.Run("link expiry endpoints check the whitelist", func(t *testing.T) {
		rc := NewRuntimeConfig(&cfgRepoStub{rows: []model.SystemConfig{row(KeyAllowedExpireDays, "[0,7]")}}, nil)
		link := memberLink()
		svc, _, _ := newMemberFixture(t, link, rc)
		if _, err := svc.UpdateLinkExpiry(7, link.ID, 999); !errors.Is(err, ErrExpireDaysNotAllowed) {
			t.Fatalf("UpdateLinkExpiry: expected ErrExpireDaysNotAllowed, got %v", err)
		}
		if _, _, err := svc.RenewExpiring(7, 999); !errors.Is(err, ErrExpireDaysNotAllowed) {
			t.Fatalf("RenewExpiring: expected ErrExpireDaysNotAllowed, got %v", err)
		}
	})
}
