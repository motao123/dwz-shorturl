package service

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newTagTestDB(t *testing.T) (*gorm.DB, ShortUrlService) {
	t.Helper()
	dsn := fmt.Sprintf("file:tags_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.ShortUrl{}, &model.Tag{}, &model.ShortUrlTag{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	svc := NewShortUrlService(repository.NewShortUrlRepo(db), nil, db, nil, nil, nil)
	return db, svc
}

func TestTagsCRUDValidationAndRename(t *testing.T) {
	_, svc := newTagTestDB(t)
	svc = svc.WithWorkspace(1)

	active, err := svc.CreateTag(" 活动 ", " BLUE ")
	if err != nil {
		t.Fatalf("CreateTag: %v", err)
	}
	if active.Name != "活动" || active.Color != "blue" || active.WorkspaceID != 1 || active.LinkCount != 0 {
		t.Fatalf("created tag = %+v", active)
	}
	// Duplicate names are case-insensitive inside one workspace.
	if _, err := svc.CreateTag("Activity", "green"); err != nil {
		t.Fatalf("create second tag: %v", err)
	}
	if _, err := svc.CreateTag("activity", ""); !errors.Is(err, ErrTagDuplicate) {
		t.Fatalf("duplicate err = %v, want ErrTagDuplicate", err)
	}
	if _, err := svc.CreateTag("  ", ""); !errors.Is(err, ErrInvalidTagName) {
		t.Fatalf("empty name err = %v", err)
	}
	if _, err := svc.CreateTag(strings.Repeat("长", 33), ""); !errors.Is(err, ErrInvalidTagName) {
		t.Fatalf("long name err = %v", err)
	}
	if _, err := svc.CreateTag("颜色非法", "gold"); !errors.Is(err, ErrInvalidTagColor) {
		t.Fatalf("bad color err = %v", err)
	}

	renamed, err := svc.UpdateTag(active.ID, "双11", "orange")
	if err != nil {
		t.Fatalf("UpdateTag: %v", err)
	}
	if renamed.Name != "双11" || renamed.Color != "orange" {
		t.Fatalf("renamed tag = %+v", renamed)
	}
	// Rename to own name is allowed; rename to another tag's name is not.
	if _, err := svc.UpdateTag(active.ID, "双11", "orange"); err != nil {
		t.Fatalf("rename to same name: %v", err)
	}
	if _, err := svc.UpdateTag(active.ID, "ACTIVITY", ""); !errors.Is(err, ErrTagDuplicate) {
		t.Fatalf("rename conflict err = %v", err)
	}
	if _, err := svc.UpdateTag(99999, "不存在", ""); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("missing rename err = %v", err)
	}

	// Workspace 2 sees a separate tag pool and cannot touch workspace 1 tags.
	ws2 := svc.WithWorkspace(2)
	if _, err := ws2.UpdateTag(active.ID, "越权", ""); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("cross-workspace rename err = %v", err)
	}
	if _, err := ws2.CreateTag("活动", ""); err != nil {
		t.Fatalf("same name in another workspace should be allowed: %v", err)
	}
	ws2Tags, err := ws2.ListTags()
	if err != nil || len(ws2Tags) != 1 || ws2Tags[0].Name != "活动" {
		t.Fatalf("workspace 2 tags = %+v, err=%v", ws2Tags, err)
	}
}

func TestTagAssignUpdateAndListFilter(t *testing.T) {
	db, svc := newTagTestDB(t)
	svc = svc.WithWorkspace(1)
	active, _ := svc.CreateTag("活动", "blue")
	promo, _ := svc.CreateTag("促销", "red")
	otherWS := svc.WithWorkspace(2)
	foreign, _ := otherWS.CreateTag("别的工作区", "")

	rec, err := svc.Create("https://example.com/tag-create", "tagcreate1", 0, nil, nil, "test", "127.0.0.1", "",
		LinkOptions{TagIDs: []uint64{active.ID, promo.ID}})
	if err != nil {
		t.Fatalf("create with tags: %v", err)
	}
	if len(rec.Tags) != 2 || rec.Tags[0].Name != "促销" || rec.Tags[1].Name != "活动" {
		t.Fatalf("created tags = %+v (expected name-sorted 促销,活动)", rec.Tags)
	}

	// Invalid / cross-workspace tag on create must fail before the link is saved.
	if _, err := svc.Create("https://example.com/bad-tag", "badtag001", 0, nil, nil, "test", "127.0.0.1", "",
		LinkOptions{TagIDs: []uint64{foreign.ID}}); !errors.Is(err, ErrInvalidTagIDs) {
		t.Fatalf("cross-workspace create err = %v", err)
	}
	var n int64
	db.Model(&model.ShortUrl{}).Where("uid = ?", "badtag001").Count(&n)
	if n != 0 {
		t.Fatalf("invalid tag list must not create a link, count=%d", n)
	}

	second, err := svc.Create("https://example.com/tag-second", "tagsecond", 0, nil, nil, "test", "127.0.0.1", "",
		LinkOptions{TagIDs: []uint64{active.ID}})
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	third, err := svc.Create("https://example.com/tag-third", "tagthird1", 0, nil, nil, "test", "127.0.0.1", "",
		LinkOptions{TagIDs: []uint64{promo.ID}})
	if err != nil {
		t.Fatalf("create third: %v", err)
	}

	// Filter by one tag, and by two tags (AND semantics).
	one, total, err := svc.List(1, 20, repository.ShortUrlFilters{TagIDs: []uint64{active.ID}})
	if err != nil || total != 2 || len(one) != 2 {
		t.Fatalf("filter by 活动: total=%d rows=%d err=%v", total, len(one), err)
	}
	two, total, err := svc.List(1, 20, repository.ShortUrlFilters{TagIDs: []uint64{active.ID, promo.ID}})
	if err != nil || total != 1 || len(two) != 1 || two[0].UID != rec.UID {
		t.Fatalf("AND filter: total=%d rows=%+v err=%v", total, two, err)
	}
	if len(two[0].Tags) != 2 {
		t.Fatalf("list row tags = %+v", two[0].Tags)
	}
	// Workspace isolation.
	ws2List, total, err := svc.WithWorkspace(2).List(1, 20, repository.ShortUrlFilters{TagIDs: []uint64{active.ID}})
	if err != nil || total != 0 || len(ws2List) != 0 {
		t.Fatalf("workspace 2 filter leaked links: total=%d err=%v", total, err)
	}

	// Update replaces tags (empty clears).
	updated, err := svc.Update(rec.ID, "", "", nil, nil, nil, nil, nil, LinkUpdateOptions{TagIDsSet: true, TagIDs: []uint64{promo.ID}})
	if err != nil {
		t.Fatalf("update tags: %v", err)
	}
	if len(updated.Tags) != 1 || updated.Tags[0].ID != promo.ID {
		t.Fatalf("updated tags = %+v", updated.Tags)
	}
	if _, err := svc.Update(second.ID, "", "", nil, nil, nil, nil, nil, LinkUpdateOptions{TagIDsSet: true, TagIDs: []uint64{foreign.ID}}); !errors.Is(err, ErrInvalidTagIDs) {
		t.Fatalf("cross-workspace update err = %v", err)
	}
	cleared, err := svc.Update(third.ID, "", "", nil, nil, nil, nil, nil, LinkUpdateOptions{TagIDsSet: true})
	if err != nil || len(cleared.Tags) != 0 {
		t.Fatalf("clear tags: %+v err=%v", cleared, err)
	}

	got, err := svc.GetByID(rec.ID)
	if err != nil || len(got.Tags) != 1 || got.Tags[0].Name != "促销" {
		t.Fatalf("GetByID tags = %+v err=%v", got, err)
	}

	// Tag list counts non-deleted links in the same workspace only.
	tags, err := svc.ListTags()
	if err != nil {
		t.Fatalf("ListTags: %v", err)
	}
	counts := map[string]int64{}
	for _, tg := range tags {
		counts[tg.Name] = tg.LinkCount
	}
	if counts["活动"] != 1 || counts["促销"] != 1 {
		t.Fatalf("tag counts = %+v, want 活动=1 促销=1", counts)
	}

	// Deleting a tag removes only the associations, not the links.
	if err := svc.DeleteTag(promo.ID); err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}
	if got, err := svc.GetByID(rec.ID); err != nil || len(got.Tags) != 0 {
		t.Fatalf("link after tag delete = %+v err=%v", got, err)
	}
	if _, err := svc.GetByID(rec.ID); err != nil {
		t.Fatalf("link must survive tag deletion: %v", err)
	}
	if err := svc.DeleteTag(promo.ID); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("delete twice err = %v", err)
	}
}

func TestBatchSetLinkTagsAddRemoveLimits(t *testing.T) {
	db, svc := newTagTestDB(t)
	svc = svc.WithWorkspace(1)
	a, _ := svc.CreateTag("A", "blue")
	b, _ := svc.CreateTag("B", "green")
	c, _ := svc.CreateTag("C", "red")

	l1, _ := svc.Create("https://example.com/b1", "batchtag1", 0, nil, nil, "test", "127.0.0.1", "", LinkOptions{TagIDs: []uint64{a.ID}})
	l2, _ := svc.Create("https://example.com/b2", "batchtag2", 0, nil, nil, "test", "127.0.0.1", "", LinkOptions{})
	l3, _ := svc.Create("https://example.com/b3", "batchtag3", 0, nil, nil, "test", "127.0.0.1", "", LinkOptions{})
	l4, _ := svc.Create("https://example.com/b4", "batchtag4", 0, nil, nil, "test", "127.0.0.1", "", LinkOptions{})
	foreignLink := model.ShortUrl{WorkspaceID: 2, UID: "otherws1", LongURL: "https://example.com/other", URLHash: "other-ws-hash", Status: 1}
	if err := db.Create(&foreignLink).Error; err != nil {
		t.Fatalf("seed foreign link: %v", err)
	}

	res, err := svc.BatchSetLinkTags([]uint64{l1.ID, l2.ID, l3.ID}, []uint64{a.ID, b.ID}, nil)
	if err != nil {
		t.Fatalf("batch add: %v", err)
	}
	// l1 already had A → gained B; l2/l3 gained A+B.
	if res.Updated != 3 || res.Added != 5 || res.Removed != 0 {
		t.Fatalf("batch add result = %+v, want updated=3 added=5 removed=0", res)
	}
	// Idempotent repeat changes nothing.
	res, err = svc.BatchSetLinkTags([]uint64{l1.ID, l2.ID}, []uint64{a.ID}, nil)
	if err != nil || res.Updated != 0 || res.Added != 0 {
		t.Fatalf("idempotent add = %+v err=%v", res, err)
	}
	// Remove A from l1 while adding C to l2 and l3.
	res, err = svc.BatchSetLinkTags([]uint64{l1.ID, l2.ID, l3.ID}, []uint64{c.ID}, []uint64{a.ID})
	if err != nil {
		t.Fatalf("batch add/remove: %v", err)
	}
	if res.Updated != 3 || res.Removed != 3 || res.Added != 3 {
		t.Fatalf("batch add/remove = %+v, want updated=3 removed=3 added=3", res)
	}
	got, _ := svc.GetByID(l1.ID)
	if len(got.Tags) != 2 || got.Tags[0].Name != "B" || got.Tags[1].Name != "C" {
		t.Fatalf("l1 tags = %+v, want B,C", got.Tags)
	}

	// Validation: same tag both add and remove, empty action, foreign link.
	if _, err := svc.BatchSetLinkTags([]uint64{l1.ID}, []uint64{a.ID}, []uint64{a.ID}); !errors.Is(err, ErrTagBatchConflict) {
		t.Fatalf("conflict err = %v", err)
	}
	if _, err := svc.BatchSetLinkTags([]uint64{l1.ID}, nil, nil); !errors.Is(err, ErrTagBatchEmpty) {
		t.Fatalf("empty err = %v", err)
	}
	if _, err := svc.BatchSetLinkTags([]uint64{l1.ID, foreignLink.ID}, []uint64{a.ID}, nil); !errors.Is(err, ErrShortURLNotFound) {
		t.Fatalf("foreign link err = %v", err)
	}
	if _, err := svc.BatchSetLinkTags([]uint64{l1.ID}, []uint64{987654}, nil); !errors.Is(err, ErrInvalidTagIDs) {
		t.Fatalf("unknown tag err = %v", err)
	}

	// Per-link cap: 20 tags max, adding the 21st fails atomically.
	var ids []uint64
	for i := 0; i < 20; i++ {
		tg, err := svc.CreateTag(fmt.Sprintf("cap%02d", i), "")
		if err != nil {
			t.Fatalf("create cap tag %d: %v", i, err)
		}
		ids = append(ids, tg.ID)
	}
	if _, err := svc.BatchSetLinkTags([]uint64{l4.ID}, ids, nil); err != nil {
		t.Fatalf("set 20 tags: %v", err)
	}
	extra, _ := svc.CreateTag("cap21", "")
	if _, err := svc.BatchSetLinkTags([]uint64{l4.ID}, []uint64{extra.ID}, nil); !errors.Is(err, ErrTooManyTagsOnLink) {
		t.Fatalf("21st tag err = %v", err)
	}
	got, _ = svc.GetByID(l4.ID)
	if len(got.Tags) != 20 {
		t.Fatalf("l2 tags = %d, want 20 (failed batch must not partially apply)", len(got.Tags))
	}
}

func TestMemberTagsAndOwnership(t *testing.T) {
	db, svc := newTagTestDB(t)
	memberSvc := NewMemberApiService(repository.NewShortUrlRepo(db), nil, nil, db, nil, svc)
	shared, err := svc.WithWorkspace(1).CreateTag("共享标签", "purple")
	if err != nil {
		t.Fatalf("create shared tag: %v", err)
	}

	mine, err := memberSvc.CreateLinkWithOptions(7, "https://example.com/mine", "", "", 0, "127.0.0.1", "", nil,
		LinkOptions{TagIDs: []uint64{shared.ID}})
	if err != nil {
		t.Fatalf("member create with tags: %v", err)
	}
	other, err := memberSvc.CreateLinkWithOptions(8, "https://example.com/other", "", "", 0, "127.0.0.1", "", nil, LinkOptions{})
	if err != nil {
		t.Fatalf("other member create: %v", err)
	}
	if len(mine.Tags) != 1 || mine.Tags[0].Name != "共享标签" {
		t.Fatalf("member-created tags = %+v", mine.Tags)
	}

	tags, err := memberSvc.ListTags()
	if err != nil || len(tags) != 1 || tags[0].ID != shared.ID || tags[0].LinkCount != 1 {
		t.Fatalf("member ListTags = %+v err=%v", tags, err)
	}
	newTag, err := memberSvc.CreateTag("会员新标签", "cyan")
	if err != nil {
		t.Fatalf("member CreateTag: %v", err)
	}
	if _, err := memberSvc.CreateTag("会员新标签", ""); !errors.Is(err, ErrTagDuplicate) {
		t.Fatalf("member duplicate err = %v", err)
	}

	// Owner can batch-tag own link; foreign link is hidden behind ErrMemberLinkNotFound.
	res, err := memberSvc.BatchTagLinks(7, []uint64{mine.ID}, []uint64{newTag.ID}, nil)
	if err != nil || res.Updated != 1 || res.Added != 1 {
		t.Fatalf("member batch add = %+v err=%v", res, err)
	}
	if _, err := memberSvc.BatchTagLinks(7, []uint64{mine.ID, other.ID}, []uint64{newTag.ID}, nil); !errors.Is(err, ErrMemberLinkNotFound) {
		t.Fatalf("foreign link batch err = %v", err)
	}
	if _, err := memberSvc.BatchTagLinks(8, []uint64{mine.ID}, nil, []uint64{shared.ID}); !errors.Is(err, ErrMemberLinkNotFound) {
		t.Fatalf("foreign remove err = %v", err)
	}

	list, total, err := memberSvc.ListLinks(7, 1, 20, "", "", "", []uint64{shared.ID, newTag.ID})
	if err != nil || total != 1 || len(list) != 1 || list[0].ID != mine.ID {
		t.Fatalf("member AND tag filter: total=%d rows=%+v err=%v", total, list, err)
	}
	if len(list[0].Tags) != 2 {
		t.Fatalf("member list tags = %+v", list[0].Tags)
	}
	if _, err := memberSvc.UpdateLink(7, mine.ID, "", nil, nil, nil, LinkUpdateOptions{TagIDsSet: true, TagIDs: []uint64{newTag.ID}}); err != nil {
		t.Fatalf("member update tags: %v", err)
	}
	got, _ := svc.GetByID(mine.ID)
	if len(got.Tags) != 1 || got.Tags[0].ID != newTag.ID {
		t.Fatalf("member updated tags = %+v", got.Tags)
	}
}

func TestLinkCSVExportsIncludeTags(t *testing.T) {
	db, svc := newTagTestDB(t)
	svc = svc.WithWorkspace(1)
	a, _ := svc.CreateTag("活动", "blue")
	b, _ := svc.CreateTag("促销", "red")
	rec, err := svc.Create("https://example.com/csv-tags", "csvtags01", 0, nil, nil, "test", "127.0.0.1", "",
		LinkOptions{TagIDs: []uint64{a.ID, b.ID}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// Mark it as a member link so the member export picks it up too.
	memberID := uint64(7)
	if err := db.Model(&model.ShortUrl{}).Where("id = ?", rec.ID).Update("member_id", memberID).Error; err != nil {
		t.Fatalf("assign member: %v", err)
	}
	memberSvc := NewMemberApiService(repository.NewShortUrlRepo(db), nil, nil, db, nil, svc)

	adminCSV, err := svc.Export(repository.ShortUrlFilters{})
	if err != nil {
		t.Fatalf("admin export: %v", err)
	}
	if !strings.Contains(string(adminCSV), "created_at,tags") {
		t.Fatalf("admin export header missing tags: %q", strings.SplitN(string(adminCSV), "\n", 2)[0])
	}
	if !strings.Contains(string(adminCSV), `"促销;活动"`) {
		t.Fatalf("admin export row missing tag summary: %s", string(adminCSV))
	}
	memberCSV, err := memberSvc.ExportLinks(memberID)
	if err != nil {
		t.Fatalf("member export: %v", err)
	}
	if !strings.Contains(string(memberCSV), "created_at,tags") || !strings.Contains(string(memberCSV), `"促销;活动"`) {
		t.Fatalf("member export missing tags: %s", string(memberCSV))
	}
}
