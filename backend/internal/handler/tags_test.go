package handler

import (
	"encoding/json"
	"net/http"
	"testing"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

type paginatedTags struct {
	List  []model.ShortUrl `json:"list"`
	Total int64            `json:"total"`
}

func TestAdminTagHandlersAndLinkTagging(t *testing.T) {
	_, _, svc, auditSvc := newCollabTestApp(t)
	shortH := NewShortUrlHandler(svc, nil, config.RateLimitConfig{}, auditSvc, nil)
	r := gin.New()
	withCtx := func(c *gin.Context) {
		c.Set("workspace_id", uint64(service.DefaultWorkspaceID))
		c.Set("user_id", uint64(1))
		c.Next()
	}
	r.GET("/admin/api/tags", withCtx, shortH.ListTags)
	r.POST("/admin/api/tags", withCtx, shortH.CreateTag)
	r.PUT("/admin/api/tags/:id", withCtx, shortH.UpdateTag)
	r.DELETE("/admin/api/tags/:id", withCtx, shortH.DeleteTag)
	r.POST("/admin/api/short-urls/batch-tags", withCtx, shortH.BatchTags)
	r.POST("/admin/api/short-urls", withCtx, shortH.Create)
	r.PUT("/admin/api/short-urls/:id", withCtx, shortH.Update)
	r.GET("/admin/api/short-urls", withCtx, shortH.List)

	// Create two tags; duplicates and bad palettes are rejected.
	rec, env := collabRequest(t, r, http.MethodPost, "/admin/api/tags", `{"name":"活动","color":"blue"}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create tag failed: %d %s", rec.Code, rec.Body.String())
	}
	var tag1 model.Tag
	if err := json.Unmarshal(env.Data, &tag1); err != nil || tag1.ID == 0 || tag1.Name != "活动" || tag1.Color != "blue" {
		t.Fatalf("create tag payload = %s err=%v", string(env.Data), err)
	}
	rec, env = collabRequest(t, r, http.MethodPost, "/admin/api/tags", `{"name":"活动","color":""}`)
	if rec.Code != http.StatusBadRequest || env.Code == 0 {
		t.Fatalf("duplicate tag should fail: %d %s", rec.Code, rec.Body.String())
	}
	rec, env = collabRequest(t, r, http.MethodPost, "/admin/api/tags", `{"name":"颜色错","color":"gold"}`)
	if rec.Code != http.StatusBadRequest || env.Code == 0 {
		t.Fatalf("bad color should fail: %d %s", rec.Code, rec.Body.String())
	}
	rec, env = collabRequest(t, r, http.MethodPost, "/admin/api/tags", `{"name":"促销","color":"red"}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create second tag failed: %d %s", rec.Code, rec.Body.String())
	}
	var tag2 model.Tag
	_ = json.Unmarshal(env.Data, &tag2)

	// Create a link with two tags and read them back from the response.
	createBody := `{"url":"https://example.com/tag-admin","custom":"tagadmin1","title":"标签测试","tag_ids":[` +
		jsonTagUint(tag1.ID) + `,` + jsonTagUint(tag2.ID) + `]}`
	rec, env = collabRequest(t, r, http.MethodPost, "/admin/api/short-urls", createBody)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create link with tags failed: %d %s", rec.Code, rec.Body.String())
	}
	var link1 model.ShortUrl
	if err := json.Unmarshal(env.Data, &link1); err != nil {
		t.Fatalf("decode created link: %v", err)
	}
	if link1.ID == 0 || len(link1.Tags) != 2 || link1.Tags[0].Name != "促销" || link1.Tags[1].Name != "活动" {
		t.Fatalf("created link tags = %+v", link1.Tags)
	}

	// Update replaces tags (empty array clears).
	rec, env = collabRequest(t, r, http.MethodPut, "/admin/api/short-urls/"+jsonTagUint(link1.ID), `{"tag_ids":[`+jsonTagUint(tag2.ID)+`]}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("update tags failed: %d %s", rec.Code, rec.Body.String())
	}
	var updated model.ShortUrl
	_ = json.Unmarshal(env.Data, &updated)
	if len(updated.Tags) != 1 || updated.Tags[0].ID != tag2.ID {
		t.Fatalf("updated tags = %+v", updated.Tags)
	}
	// Invalid tag id on update is rejected and leaves tags unchanged.
	rec, env = collabRequest(t, r, http.MethodPut, "/admin/api/short-urls/"+jsonTagUint(link1.ID), `{"tag_ids":[999999]}`)
	if rec.Code != http.StatusBadRequest || env.Code == 0 {
		t.Fatalf("invalid update tag should fail: %d %s", rec.Code, rec.Body.String())
	}
	// Restore both tags so the list filter can assert AND semantics.
	rec, env = collabRequest(t, r, http.MethodPut, "/admin/api/short-urls/"+jsonTagUint(link1.ID), `{"tag_ids":[`+jsonTagUint(tag1.ID)+`,`+jsonTagUint(tag2.ID)+`]}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("restore tags failed: %d %s", rec.Code, rec.Body.String())
	}

	// Second link carries only tag2.
	rec, env = collabRequest(t, r, http.MethodPost, "/admin/api/short-urls", `{"url":"https://example.com/tag-admin-2","custom":"tagadmin2","tag_ids":[`+jsonTagUint(tag2.ID)+`]}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create second link failed: %d %s", rec.Code, rec.Body.String())
	}
	var link2 model.ShortUrl
	_ = json.Unmarshal(env.Data, &link2)
	if link2.ID == 0 {
		t.Fatal("second link has zero id")
	}

	// Admin list filter: tag1 alone → only link1; tag1+tag2 → only link1; tag2 → both.
	for _, tc := range []struct {
		q    string
		want int64
	}{
		{jsonTagUint(tag1.ID), 1},
		{jsonTagUint(tag1.ID) + "," + jsonTagUint(tag2.ID), 1},
		{jsonTagUint(tag2.ID), 2},
	} {
		rec, env = collabRequest(t, r, http.MethodGet, "/admin/api/short-urls?tag_ids="+tc.q, "")
		if rec.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("list filter %s failed: %d %s", tc.q, rec.Code, rec.Body.String())
		}
		var page paginatedTags
		if err := json.Unmarshal(env.Data, &page); err != nil {
			t.Fatalf("decode list: %v", err)
		}
		if page.Total != tc.want {
			t.Fatalf("filter %s total = %d, want %d", tc.q, page.Total, tc.want)
		}
		if tc.want == 1 && (len(page.List) != 1 || len(page.List[0].Tags) != 2) {
			t.Fatalf("filter %s returned tags = %+v", tc.q, page.List)
		}
	}

	// Batch tags: add a new tag to both, then remove tag1 from both.
	rec, env = collabRequest(t, r, http.MethodPost, "/admin/api/tags", `{"name":"重点","color":"purple"}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create third tag failed: %d %s", rec.Code, rec.Body.String())
	}
	var tag3 model.Tag
	_ = json.Unmarshal(env.Data, &tag3)
	ids := `"ids":[` + jsonTagUint(link1.ID) + `,` + jsonTagUint(link2.ID) + `]`
	rec, env = collabRequest(t, r, http.MethodPost, "/admin/api/short-urls/batch-tags", `{`+ids+`,"add_tag_ids":[`+jsonTagUint(tag3.ID)+`]}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("batch add tags failed: %d %s", rec.Code, rec.Body.String())
	}
	var batchRes service.BatchTagResult
	_ = json.Unmarshal(env.Data, &batchRes)
	if batchRes.Updated != 2 || batchRes.Added != 2 || batchRes.Removed != 0 {
		t.Fatalf("batch add result = %+v", batchRes)
	}
	rec, env = collabRequest(t, r, http.MethodPost, "/admin/api/short-urls/batch-tags", `{`+ids+`,"remove_tag_ids":[`+jsonTagUint(tag1.ID)+`]}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("batch remove tags failed: %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(env.Data, &batchRes)
	if batchRes.Updated != 1 || batchRes.Removed != 1 {
		t.Fatalf("batch remove result = %+v", batchRes)
	}

	// Rename tag2 → 大促 and verify link_count reflects the two tagged links.
	rec, env = collabRequest(t, r, http.MethodPut, "/admin/api/tags/"+jsonTagUint(tag2.ID), `{"name":"大促","color":"orange"}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("rename tag failed: %d %s", rec.Code, rec.Body.String())
	}
	var renamed model.Tag
	_ = json.Unmarshal(env.Data, &renamed)
	if renamed.Name != "大促" || renamed.Color != "orange" || renamed.LinkCount != 2 {
		t.Fatalf("renamed tag = %+v", renamed)
	}
	rec, env = collabRequest(t, r, http.MethodGet, "/admin/api/tags", "")
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list tags failed: %d %s", rec.Code, rec.Body.String())
	}
	var tags []model.Tag
	if err := json.Unmarshal(env.Data, &tags); err != nil || len(tags) != 3 {
		t.Fatalf("tags payload = %s err=%v", string(env.Data), err)
	}
	found := false
	for _, tg := range tags {
		if tg.ID == tag2.ID && tg.Name == "大促" && tg.LinkCount == 2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("tag list missing renamed tag with link_count=2: %+v", tags)
	}

	// Delete a tag: associations go away, links stay.
	rec, env = collabRequest(t, r, http.MethodDelete, "/admin/api/tags/"+jsonTagUint(tag2.ID), "")
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("delete tag failed: %d %s", rec.Code, rec.Body.String())
	}
	rec, env = collabRequest(t, r, http.MethodDelete, "/admin/api/tags/"+jsonTagUint(tag2.ID), "")
	if rec.Code != http.StatusNotFound || env.Code == 0 {
		t.Fatalf("delete missing tag should 404: %d %s", rec.Code, rec.Body.String())
	}
	rec, env = collabRequest(t, r, http.MethodGet, "/admin/api/short-urls?keyword=tagadmin1", "")
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("list after delete failed: %d %s", rec.Code, rec.Body.String())
	}
	var page paginatedTags
	_ = json.Unmarshal(env.Data, &page)
	if page.Total != 1 || len(page.List) != 1 {
		t.Fatalf("link disappeared after tag delete: %+v", page)
	}
	if len(page.List[0].Tags) != 1 || page.List[0].Tags[0].ID != tag3.ID {
		t.Fatalf("link tags after tag delete = %+v, want only 重点", page.List[0].Tags)
	}
}

func TestMemberTagHandlersAndOwnership(t *testing.T) {
	_, db, svc, _ := newCollabTestApp(t)
	memberSvc := service.NewMemberApiService(repository.NewShortUrlRepo(db), nil, nil, db, nil, svc)
	mh := NewMemberApiHandler(memberSvc)
	r := gin.New()
	asMember := func(id uint64) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Set("member_id", id)
			c.Next()
		}
	}
	r.GET("/member/api/tags", asMember(7), mh.ListTags)
	r.POST("/member/api/tags", asMember(7), mh.CreateTag)
	r.POST("/member/api/links", asMember(7), mh.CreateLink)
	r.GET("/member/api/links", asMember(7), mh.ListLinks)
	r.POST("/member/api/links/batch-tags", asMember(7), mh.BatchTagLinks)

	rec, env := collabRequest(t, r, http.MethodPost, "/member/api/tags", `{"name":"共享标签","color":"purple"}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("member create tag failed: %d %s", rec.Code, rec.Body.String())
	}
	var tag model.Tag
	_ = json.Unmarshal(env.Data, &tag)
	if tag.ID == 0 {
		t.Fatal("member tag id is zero")
	}
	rec, env = collabRequest(t, r, http.MethodPost, "/member/api/tags", `{"name":"共享标签","color":""}`)
	if rec.Code != http.StatusBadRequest || env.Code == 0 {
		t.Fatalf("member duplicate tag should fail: %d %s", rec.Code, rec.Body.String())
	}

	rec, env = collabRequest(t, r, http.MethodPost, "/member/api/links", `{"url":"https://example.com/member-tag","custom":"memtag01","tag_ids":[`+jsonTagUint(tag.ID)+`]}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("member create link with tags failed: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID uint64 `json:"id"`
	}
	_ = json.Unmarshal(env.Data, &created)
	if created.ID == 0 {
		t.Fatal("member-created link id is zero")
	}

	rec, env = collabRequest(t, r, http.MethodGet, "/member/api/links?tag_ids="+jsonTagUint(tag.ID), "")
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("member list by tag failed: %d %s", rec.Code, rec.Body.String())
	}
	var page paginatedTags
	if err := json.Unmarshal(env.Data, &page); err != nil {
		t.Fatalf("decode member list: %v", err)
	}
	if page.Total != 1 || len(page.List) != 1 || len(page.List[0].Tags) != 1 || page.List[0].Tags[0].Name != "共享标签" {
		t.Fatalf("member tag filter = %+v", page)
	}

	// Member creates a second tag and batch-adds it to the owned link.
	rec, env = collabRequest(t, r, http.MethodPost, "/member/api/tags", `{"name":"会员新增","color":"cyan"}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("member create second tag failed: %d %s", rec.Code, rec.Body.String())
	}
	var tag2 model.Tag
	_ = json.Unmarshal(env.Data, &tag2)
	rec, env = collabRequest(t, r, http.MethodPost, "/member/api/links/batch-tags", `{"ids":[`+jsonTagUint(created.ID)+`],"add_tag_ids":[`+jsonTagUint(tag2.ID)+`]}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("member batch tags failed: %d %s", rec.Code, rec.Body.String())
	}
	var res service.BatchTagResult
	_ = json.Unmarshal(env.Data, &res)
	if res.Updated != 1 || res.Added != 1 {
		t.Fatalf("member batch result = %+v", res)
	}

	// A link owned by member 8 must be hidden from member 7's batch operation.
	foreign, err := memberSvc.CreateLinkWithOptions(8, "https://example.com/foreign-tag", "", "", 0, "127.0.0.1", "", nil, service.LinkOptions{})
	if err != nil {
		t.Fatalf("seed foreign link: %v", err)
	}
	rec, env = collabRequest(t, r, http.MethodPost, "/member/api/links/batch-tags", `{"ids":[`+jsonTagUint(foreign.ID)+`],"add_tag_ids":[`+jsonTagUint(tag.ID)+`]}`)
	if rec.Code != http.StatusNotFound || env.Code == 0 {
		t.Fatalf("foreign member link should be 404: %d %s", rec.Code, rec.Body.String())
	}
}

func jsonTagUint(v uint64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
