package service

import (
	"errors"
	"testing"

	"dwz-admin/internal/model"
)

// v1.24: the member console now exposes the same growth options the admin
// console and public API have (query passthrough, Open Graph previews,
// conversion tracking). These tests pin that creation persists all of them and
// that UpdateLink honours the shared three-state semantics.

func TestMemberCreateLink_PersistsGrowthOptions(t *testing.T) {
	svc, _, sr := newMemberFixture(t, nil, nil)
	rec, err := svc.CreateLinkWithOptions(7, "https://example.com/growth-create", "增长链接", "", 0,
		"1.1.1.1", "", nil, LinkOptions{
			ForwardQuery:  true,
			OGTitle:       "OG 标题",
			OGDescription: "OG 描述",
			OGImage:       "https://example.com/og.png",
			ConvTrack:     true,
		}, "活动")
	if err != nil {
		t.Fatalf("CreateLinkWithOptions failed: %v", err)
	}
	if rec == nil || !rec.ForwardQuery || rec.OGTitle != "OG 标题" || rec.OGDescription != "OG 描述" ||
		rec.OGImage != "https://example.com/og.png" || !rec.ConvTrack || rec.GroupName != "活动" {
		t.Fatalf("growth options not applied on returned record: %+v", rec)
	}
	stored, err := sr.FindByID(rec.ID)
	if err != nil {
		t.Fatalf("reload created link: %v", err)
	}
	if !stored.ForwardQuery || stored.OGTitle != "OG 标题" || stored.OGDescription != "OG 描述" ||
		stored.OGImage != "https://example.com/og.png" || !stored.ConvTrack {
		t.Fatalf("growth options not persisted: %+v", stored)
	}
}

func TestMemberUpdateLink_GrowthOptionsThreeState(t *testing.T) {
	link := memberLink()
	svc, _, sr := newMemberFixture(t, link, nil)

	on := true
	title := "新的预览标题"
	img := "https://example.com/new-cover.png"
	if _, err := svc.UpdateLink(7, link.ID, "", nil, nil, nil, LinkUpdateOptions{
		ForwardQuerySet: true, ForwardQuery: on,
		OGTitleSet: true, OGTitle: title,
		OGImageSet: true, OGImage: img,
		ConvTrackSet: true, ConvTrack: on,
	}); err != nil {
		t.Fatalf("UpdateLink growth set failed: %v", err)
	}
	upd := sr.lastUpdates
	if upd["forward_query"] != true || upd["og_title"] != title || upd["og_image"] != img || upd["conv_track"] != true {
		t.Fatalf("growth fields not written: %+v", upd)
	}
	if _, ok := upd["og_description"]; ok {
		t.Fatalf("unset OG description must stay untouched, got %+v", upd)
	}

	// Empty strings clear the OG overrides; false turns tracking off.
	off := false
	empty := ""
	if _, err := svc.UpdateLink(7, link.ID, "", nil, nil, nil, LinkUpdateOptions{
		OGTitleSet: true, OGTitle: empty,
		OGImageSet: true, OGImage: empty,
		ConvTrackSet: true, ConvTrack: off,
	}); err != nil {
		t.Fatalf("UpdateLink growth clear failed: %v", err)
	}
	upd = sr.lastUpdates
	if upd["og_title"] != "" || upd["og_image"] != "" || upd["conv_track"] != false {
		t.Fatalf("growth clear not written: %+v", upd)
	}
	if _, ok := upd["forward_query"]; ok {
		t.Fatalf("unset forward_query must stay untouched after clear call, got %+v", upd)
	}

	// A plain edit (no options) must not write any growth column.
	if _, err := svc.UpdateLink(7, link.ID, "", nil, nil, nil); err != nil {
		t.Fatalf("UpdateLink without options failed: %v", err)
	}
	for _, key := range []string{"forward_query", "og_title", "og_description", "og_image", "conv_track"} {
		if _, ok := sr.lastUpdates[key]; ok {
			t.Errorf("plain edit must not touch %s: %+v", key, sr.lastUpdates)
		}
	}
}

func TestMemberCreateLink_DefaultGrowthOptionsAreFalse(t *testing.T) {
	svc, _, _ := newMemberFixture(t, nil, nil)
	rec, err := svc.CreateLink(7, "https://example.com/growth-default", "", "", 0, "1.1.1.1", "", nil)
	if err != nil {
		t.Fatalf("CreateLink failed: %v", err)
	}
	if rec.ForwardQuery || rec.ConvTrack || rec.OGTitle != "" || rec.OGDescription != "" || rec.OGImage != "" {
		t.Fatalf("default growth options must be off, got %+v", rec)
	}
}

func TestMemberGetOwnedLink(t *testing.T) {
	link := memberLink()
	svc, _, sr := newMemberFixture(t, link, nil)
	got, err := svc.GetOwnedLink(7, link.ID)
	if err != nil || got.UID != "abc123" || got.MemberID == nil || *got.MemberID != 7 {
		t.Fatalf("owner lookup failed: %+v err=%v", got, err)
	}

	other := uint64(8)
	foreign := &model.ShortUrl{UID: "xyz789", LongURL: "https://example.com/other", URLHash: "hash-other", MemberID: &other}
	if err := sr.Create(foreign); err != nil {
		t.Fatalf("seed foreign link: %v", err)
	}
	if _, err := svc.GetOwnedLink(7, foreign.ID); !errors.Is(err, ErrMemberLinkNotFound) {
		t.Errorf("foreign link must be hidden, got %v", err)
	}
	if _, err := svc.GetOwnedLink(7, 999999); !errors.Is(err, ErrMemberLinkNotFound) {
		t.Errorf("missing link must map to ErrMemberLinkNotFound, got %v", err)
	}
	orphan := &model.ShortUrl{UID: "orp123", LongURL: "https://example.com/orphan", URLHash: "hash-orphan"}
	if err := sr.Create(orphan); err != nil {
		t.Fatalf("seed orphan link: %v", err)
	}
	if _, err := svc.GetOwnedLink(7, orphan.ID); !errors.Is(err, ErrMemberLinkNotFound) {
		t.Errorf("link without owner must not be claimable via rules, got %v", err)
	}
}
