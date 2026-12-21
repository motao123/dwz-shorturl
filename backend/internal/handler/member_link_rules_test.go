package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

func memberRuleRouter(h *LinkRuleHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	withMember := func(c *gin.Context) {
		c.Set("member_id", uint64(7))
		c.Next()
	}
	r.GET("/member/api/links/:id/rules", withMember, h.MemberList)
	r.PUT("/member/api/links/:id/rules", withMember, h.MemberReplace)
	return r
}

func TestMemberLinkRules_CRUD(t *testing.T) {
	db := newV121TestDB(t)
	store := NewLinkRuleStore(db, nil, nil)
	owned := &model.ShortUrl{ID: 5, UID: "mem123", LongURL: "https://example.com/member", URLHash: "hash-5", WorkspaceID: 1}
	svc := &fakeMemberApiSvc{owned: owned}
	h := NewLinkRuleHandler(store, nil, nil).WithMemberService(svc)
	r := memberRuleRouter(h)

	empty := doMemberJSON(r, http.MethodGet, "/member/api/links/5/rules", "")
	if empty.Code != http.StatusOK {
		t.Fatalf("empty list status=%d body=%s", empty.Code, empty.Body.String())
	}
	var env struct {
		Data struct {
			ShortURLID uint64           `json:"short_url_id"`
			UID        string           `json:"uid"`
			Rules      []map[string]any `json:"rules"`
		} `json:"data"`
	}
	if err := json.Unmarshal(empty.Body.Bytes(), &env); err != nil || env.Data.ShortURLID != 5 || env.Data.UID != "mem123" || len(env.Data.Rules) != 0 {
		t.Fatalf("unexpected empty payload: %s", empty.Body.String())
	}

	// Save one conditional redirect rule and one A/B rule.
	w := doMemberJSON(r, http.MethodPut, "/member/api/links/5/rules", `{"rules":[
		{"name":"移动端","priority":10,"enabled":true,"conditions":{"devices":["mobile"]},"action":"redirect","target_url":"https://1.1.1.1/m"},
		{"name":"分流","priority":20,"enabled":true,"conditions":{"languages":["zh"]},"action":"ab","targets":[{"url":"https://1.1.1.1/a","weight":30},{"url":"https://1.1.1.1/b","weight":70}]}
	]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("replace status=%d body=%s", w.Code, w.Body.String())
	}
	var saved struct {
		Data struct {
			Rules []struct {
				Name      string `json:"name"`
				Action    string `json:"action"`
				TargetURL string `json:"target_url"`
			} `json:"rules"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil || len(saved.Data.Rules) != 2 {
		t.Fatalf("unexpected replace payload: %s", w.Body.String())
	}
	if saved.Data.Rules[0].Name != "移动端" || saved.Data.Rules[0].Action != "redirect" || saved.Data.Rules[1].Action != "ab" {
		t.Fatalf("unexpected saved rules: %+v", saved.Data.Rules)
	}

	var rows []model.LinkRule
	if err := db.Where("short_url_id = ?", 5).Order("priority ASC").Find(&rows).Error; err != nil || len(rows) != 2 {
		t.Fatalf("db rows: len=%d err=%v", len(rows), err)
	}
	if rows[0].WorkspaceID != 1 || rows[0].Name != "移动端" || rows[1].Priority != 20 {
		t.Fatalf("stored rule metadata wrong: %+v", rows)
	}

	// GET now returns the persisted rule set.
	w = doMemberJSON(r, http.MethodGet, "/member/api/links/5/rules", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "移动端") ||
		!strings.Contains(w.Body.String(), "https://1.1.1.1/m") || !strings.Contains(w.Body.String(), "https://1.1.1.1/b") {
		t.Fatalf("get after save: %d %s", w.Code, w.Body.String())
	}

	// Empty list clears all rules.
	w = doMemberJSON(r, http.MethodPut, "/member/api/links/5/rules", `{"rules":[]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("clear status=%d body=%s", w.Code, w.Body.String())
	}
	if err := db.Where("short_url_id = ?", 5).Find(&rows).Error; err != nil || len(rows) != 0 {
		t.Fatalf("rules not cleared: len=%d err=%v", len(rows), err)
	}
}

func TestMemberLinkRules_OwnershipAndErrors(t *testing.T) {
	db := newV121TestDB(t)
	store := NewLinkRuleStore(db, nil, nil)

	// Foreign / missing link: 404 for both GET and PUT, even with a malformed body.
	foreign := &fakeMemberApiSvc{ownedErr: service.ErrMemberLinkNotFound}
	hForeign := NewLinkRuleHandler(store, nil, nil).WithMemberService(foreign)
	rForeign := memberRuleRouter(hForeign)
	if w := doMemberJSON(rForeign, http.MethodGet, "/member/api/links/9/rules", ""); w.Code != http.StatusNotFound {
		t.Fatalf("foreign GET status=%d", w.Code)
	}
	if w := doMemberJSON(rForeign, http.MethodPut, "/member/api/links/9/rules", `not-json`); w.Code != http.StatusNotFound {
		t.Fatalf("foreign PUT status=%d", w.Code)
	}

	// Missing member service (misconfiguration) must not leak a 500.
	hNoSvc := NewLinkRuleHandler(store, nil, nil)
	if w := doMemberJSON(memberRuleRouter(hNoSvc), http.MethodGet, "/member/api/links/9/rules", ""); w.Code != http.StatusNotFound {
		t.Fatalf("nil member svc status=%d", w.Code)
	}

	// Invalid id.
	okSvc := &fakeMemberApiSvc{owned: &model.ShortUrl{ID: 5, UID: "mem123", WorkspaceID: 1}}
	r := memberRuleRouter(NewLinkRuleHandler(store, nil, nil).WithMemberService(okSvc))
	if w := doMemberJSON(r, http.MethodGet, "/member/api/links/abc/rules", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid id GET status=%d", w.Code)
	}
	if w := doMemberJSON(r, http.MethodPut, "/member/api/links/abc/rules", `{}`); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid id PUT status=%d", w.Code)
	}

	// Unexpected backend error → 500.
	broken := &fakeMemberApiSvc{ownedErr: errors.New("db down")}
	rBroken := memberRuleRouter(NewLinkRuleHandler(store, nil, nil).WithMemberService(broken))
	if w := doMemberJSON(rBroken, http.MethodGet, "/member/api/links/5/rules", ""); w.Code != http.StatusInternalServerError {
		t.Fatalf("backend error status=%d", w.Code)
	}

	// Validation failures.
	badBodies := []struct {
		name string
		body string
	}{
		{"malformed json", `{"rules":`},
		{"missing redirect target", `{"rules":[{"priority":10,"enabled":true,"action":"redirect","target_url":""}]}`},
		{"ab without targets", `{"rules":[{"priority":10,"enabled":true,"action":"ab","targets":[]}]}`},
		{"ssrf target", `{"rules":[{"priority":10,"enabled":true,"action":"redirect","target_url":"http://127.0.0.1/private"}]}`},
		{"ssrf ab target", `{"rules":[{"priority":10,"enabled":true,"action":"ab","targets":[{"url":"http://169.254.169.254/latest","weight":50}]}]}`},
		{"too many rules", `{"rules":[` + repeatJSONRule(21) + `]}`},
	}
	for _, tc := range badBodies {
		t.Run(tc.name, func(t *testing.T) {
			w := doMemberJSON(r, http.MethodPut, "/member/api/links/5/rules", tc.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
		})
	}
	// None of the rejected payloads may have created rows.
	var count int64
	if err := db.Model(&model.LinkRule{}).Where("short_url_id = ?", 5).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("rejected payloads must not persist rules: count=%d err=%v", count, err)
	}
}

func repeatJSONRule(n int) string {
	out := ""
	for i := 0; i < n; i++ {
		if i > 0 {
			out += ","
		}
		out += `{"priority":10,"enabled":true,"action":"redirect","target_url":"https://1.1.1.1/x"}`
	}
	return out
}
