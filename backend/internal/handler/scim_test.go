package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
)

const scimTestToken = "scim_test_token_0123456789"

func scimTestRouter(h *SCIMHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/scim/v2")
	g.Use(h.RequireToken())
	g.GET("/ServiceProviderConfig", h.ServiceProviderConfig)
	g.GET("/Schemas", h.Schemas)
	g.GET("/ResourceTypes", h.ResourceTypes)
	g.GET("/Users", h.ListUsers)
	g.POST("/Users", h.CreateUser)
	g.GET("/Users/:id", h.GetUser)
	g.PUT("/Users/:id", h.ReplaceUser)
	g.PATCH("/Users/:id", h.PatchUser)
	g.DELETE("/Users/:id", h.DeleteUser)
	g.GET("/Groups", h.ListGroups)
	g.POST("/Groups", h.CreateGroup)
	g.GET("/Groups/:id", h.GetGroup)
	g.PUT("/Groups/:id", h.ReplaceGroup)
	g.PATCH("/Groups/:id", h.PatchGroup)
	g.DELETE("/Groups/:id", h.DeleteGroup)
	return r
}

func scimDo(r *gin.Engine, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/scim+json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decodeSCIM(t *testing.T, w *httptest.ResponseRecorder, dst interface{}) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
		t.Fatalf("decode scim response (%d): %v body=%s", w.Code, err, w.Body.String())
	}
}

func TestSCIMHelpers(t *testing.T) {
	// Filters.
	f, err := parseSCIMFilter(` userName eq "Alice@Example.com" `)
	if err != nil || f == nil || f.Attr != "username" || f.Op != "eq" || f.Val != "Alice@Example.com" {
		t.Fatalf("filter parse: %+v err=%v", f, err)
	}
	if f, err := parseSCIMFilter(""); err != nil || f != nil {
		t.Errorf("empty filter should be nil, got %+v err=%v", f, err)
	}
	if f, err := parseSCIMFilter("displayName co 'eng'"); err != nil || f.Val != "eng" {
		t.Errorf("co filter parse: %+v err=%v", f, err)
	}
	for _, bad := range []string{"userName pr", "userName eq", "a and b", "userName sw \"x\""} {
		if _, err := parseSCIMFilter(bad); err == nil {
			t.Errorf("filter %q should be rejected", bad)
		}
	}
	// Pagination.
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/Users?startIndex=3&count=999", nil)
	if s, n := parseSCIMPaging(c); s != 3 || n != scimMaxPageSize {
		t.Errorf("paging = %d/%d", s, n)
	}
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodGet, "/Users?startIndex=-1&count=-5", nil)
	if s, n := parseSCIMPaging(c2); s != 1 || n != scimDefaultPage {
		t.Errorf("paging defaults = %d/%d", s, n)
	}

	// Email parsing shapes.
	if arr, err := scimEmailsFromRaw(json.RawMessage(`[{"value":"a@b.com","primary":false},{"value":"c@d.com","primary":true}]`)); err != nil || pickSCIMEmail(arr) != "c@d.com" {
		t.Errorf("email array parse: %+v err=%v", arr, err)
	}
	if arr, err := scimEmailsFromRaw(json.RawMessage(`{"value":"one@x.com"}`)); err != nil || pickSCIMEmail(arr) != "one@x.com" {
		t.Errorf("email object parse: %+v err=%v", arr, err)
	}
	if arr, err := scimEmailsFromRaw(json.RawMessage(`"bare@x.com"`)); err != nil || pickSCIMEmail(arr) != "bare@x.com" {
		t.Errorf("email string parse: %+v err=%v", arr, err)
	}
	if arr, err := scimEmailsFromRaw(json.RawMessage(``)); err != nil || arr != nil {
		t.Errorf("empty emails: %+v err=%v", arr, err)
	}
	if _, err := scimEmailsFromRaw(json.RawMessage(`123`)); err == nil {
		t.Error("numeric emails must be rejected")
	}
	for _, good := range []string{"a@b.com", "first.last+tag@sub.example.co"} {
		if err := validateSCIMEmail(good); err != nil {
			t.Errorf("email %q should be valid: %v", good, err)
		}
	}
	for _, bad := range []string{"", "no-at", "Name <a@b.com>", "@b.com", "a@"} {
		if err := validateSCIMEmail(bad); err == nil {
			t.Errorf("email %q should be invalid", bad)
		}
	}
	if got := deriveSCIMUsername("Alice_01", "x@y.com"); got != "Alice_01" {
		t.Errorf("username from valid userName = %q", got)
	}
	if got := deriveSCIMUsername("alice@example.com", "alice@example.com"); got != "alice" {
		t.Errorf("username from email = %q", got)
	}
	if got := deriveSCIMUsername("中文", "x@y.com"); got != "scim-user" {
		t.Errorf("fallback username = %q", got)
	}
	if got := deriveSCIMUsername("超长用户名超长用户名超长用户名超长用户名", "a-b-c-d-e-f-g-h-i-j-k-l-m-n-o-p@x.com"); len(got) > 24 {
		t.Errorf("derived username too long: %q", got)
	}
	// Patch operations over the object-value and path forms.
	st := scimUserState{UserName: "a@x.com", DisplayName: "Old", Active: true, Email: "a@x.com"}
	ops := []scimPatchOp{
		{Op: "replace", Path: "active", Value: json.RawMessage(`false`)},
		{Op: "replace", Path: "name.givenName", Value: json.RawMessage(`"Alice"`)},
		{Op: "replace", Path: "name.familyName", Value: json.RawMessage(`"Smith"`)},
		{Op: `add`, Path: `emails[type eq "work"].value`, Value: json.RawMessage(`"alice@corp.com"`)},
	}
	if err := applySCIMUserPatchOps(&st, ops); err != nil {
		t.Fatalf("patch ops: %v", err)
	}
	if st.Active || st.DisplayName != "Alice Smith" || st.Email != "alice@corp.com" {
		t.Errorf("state after patch: %+v", st)
	}
	if err := applySCIMUserPatchOps(&st, []scimPatchOp{{Op: "replace", Path: "", Value: json.RawMessage(`{"displayName":"Object Name","active":true,"emails":[{"value":"obj@x.com"}],"userName":"obj@x.com","externalId":"ext-9","ignored":"x"}`)}}); err != nil {
		t.Fatalf("object patch: %v", err)
	}
	if !st.Active || st.DisplayName != "Object Name" || st.Email != "obj@x.com" || st.ExternalID != "ext-9" {
		t.Errorf("state after object patch: %+v", st)
	}
	if err := applySCIMUserPatchOps(&st, []scimPatchOp{{Op: "replace", Path: "displayName", Value: json.RawMessage(`"Renamed"`)}}); err != nil || st.DisplayName != "Renamed" {
		t.Errorf("displayName patch: %+v err=%v", st, err)
	}
	if err := applySCIMUserPatchOps(&st, []scimPatchOp{{Op: "replace", Path: "externalId", Value: json.RawMessage(`"ext-10"`)}}); err != nil || st.ExternalID != "ext-10" {
		t.Errorf("externalId patch: %+v err=%v", st, err)
	}
	if err := applySCIMUserPatchOps(&st, []scimPatchOp{{Op: "replace", Path: "userName", Value: json.RawMessage(`"new@x.com"`)}}); err != nil || st.UserName != "new@x.com" {
		t.Errorf("userName patch: %+v err=%v", st, err)
	}
	for _, badOps := range [][]scimPatchOp{
		{{Op: "remove", Path: "active"}},
		{{Op: "replace", Path: "active", Value: json.RawMessage(`"maybe"`)}},
		{{Op: "replace", Path: "displayName", Value: json.RawMessage(`123`)}},
		{{Op: "replace", Path: "userName", Value: json.RawMessage(`"   "`)}},
		{{Op: "replace", Path: "externalId", Value: json.RawMessage(`[]`)}},
		{{Op: "replace", Path: "name", Value: json.RawMessage(`"not-object"`)}},
		{{Op: "replace", Path: "name.nickname", Value: json.RawMessage(`"x"`)}},
		{{Op: "replace", Path: "emails", Value: json.RawMessage(`[]`)}},
		{{Op: "replace", Path: "", Value: json.RawMessage(`{bad`)}},
		{{Op: "replace", Path: "", Value: json.RawMessage(`{"active":"nope","displayName":1,"userName":"","externalId":2,"emails":[],"name":"bad"}`)}},
	} {
		cp := st
		if err := applySCIMUserPatchOps(&cp, badOps); err == nil {
			t.Errorf("bad patch %+v should fail", badOps)
		}
	}
	// Group member parsing helpers.
	if ids, err := scimMemberIDs([]scimGroupMember{{Value: "1"}, {Value: "1"}, {Value: "2"}}); err != nil || len(ids) != 2 {
		t.Errorf("member ids = %v err=%v", ids, err)
	}
	if _, err := scimMemberIDs([]scimGroupMember{{Value: "x"}}); err == nil {
		t.Error("bad member id must fail")
	}
	if ids, err := scimMemberIDsFromPatch(json.RawMessage(`[{"value":"3"}]`)); err != nil || len(ids) != 1 || ids[0] != 3 {
		t.Errorf("patch members array = %v err=%v", ids, err)
	}
	if ids, err := scimMemberIDsFromPatch(json.RawMessage(`{"value":"4"}`)); err != nil || len(ids) != 1 || ids[0] != 4 {
		t.Errorf("patch members object = %v err=%v", ids, err)
	}
	if ids, err := scimMemberIDsFromPatch(json.RawMessage(``)); err != nil || len(ids) != 0 {
		t.Errorf("patch members empty = %v err=%v", ids, err)
	}
	if _, err := scimMemberIDsFromPatch(json.RawMessage(`"oops"`)); err == nil {
		t.Error("patch members string must fail")
	}
	if b, ok := scimBoolValue("TRUE"); !ok || !b {
		t.Error("bool TRUE")
	}
	if _, ok := scimBoolValue("yes"); ok {
		t.Error("yes is not a bool here")
	}
	if _, err := scimRawString(json.RawMessage(`{}`)); err == nil {
		t.Error("object is not a string")
	}
	if _, err := scimRawBool(json.RawMessage(`[]`)); err == nil {
		t.Error("array is not a bool")
	}
	if got := truncateRunesStr("短网址测试", 3); got != "短网址" {
		t.Errorf("truncateRunesStr = %q", got)
	}
}

func TestSCIMAuthAndMetadata(t *testing.T) {
	db := newV121TestDB(t)
	enabled := true
	settings := func() service.SCIMSettings {
		if !enabled {
			return service.SCIMSettings{Enabled: false, Token: scimTestToken, DefaultRole: "viewer"}
		}
		return service.SCIMSettings{Enabled: true, Token: scimTestToken, DefaultRole: "viewer"}
	}
	h := NewSCIMHandler(db, nil, nil, settings)
	r := scimTestRouter(h)

	// Disabled -> 404.
	enabled = false
	if w := scimDo(r, http.MethodGet, "/scim/v2/ServiceProviderConfig", scimTestToken, ""); w.Code != http.StatusNotFound {
		t.Errorf("disabled = %d, want 404", w.Code)
	}
	enabled = true
	if w := scimDo(r, http.MethodGet, "/scim/v2/ServiceProviderConfig", "", ""); w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") == "" {
		t.Errorf("missing token = %d www=%q", w.Code, w.Header().Get("WWW-Authenticate"))
	}
	if w := scimDo(r, http.MethodGet, "/scim/v2/Users", "wrong", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("wrong token = %d", w.Code)
	}
	// Non-Bearer / malformed header also rejected.
	req := httptest.NewRequest(http.MethodGet, "/scim/v2/Users", nil)
	req.Header.Set("Authorization", "Basic abc")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("basic auth = %d", w.Code)
	}

	w = scimDo(r, http.MethodGet, "/scim/v2/ServiceProviderConfig", scimTestToken, "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != scimContentType {
		t.Fatalf("config = %d ct=%q", w.Code, w.Header().Get("Content-Type"))
	}
	var cfg map[string]interface{}
	decodeSCIM(t, w, &cfg)
	if cfg["patch"].(map[string]interface{})["supported"] != true {
		t.Errorf("config patch flag: %+v", cfg["patch"])
	}
	w = scimDo(r, http.MethodGet, "/scim/v2/Schemas", scimTestToken, "")
	var schemas struct {
		TotalResults int                      `json:"totalResults"`
		Resources    []map[string]interface{} `json:"Resources"`
	}
	decodeSCIM(t, w, &schemas)
	if w.Code != http.StatusOK || schemas.TotalResults != 2 || len(schemas.Resources) != 2 {
		t.Errorf("schemas = %d total=%d", w.Code, schemas.TotalResults)
	}
	w = scimDo(r, http.MethodGet, "/scim/v2/ResourceTypes", scimTestToken, "")
	var rts struct {
		TotalResults int `json:"totalResults"`
	}
	decodeSCIM(t, w, &rts)
	if w.Code != http.StatusOK || rts.TotalResults != 2 {
		t.Errorf("resource types = %d total=%d", w.Code, rts.TotalResults)
	}
}

func TestSCIMUsersLifecycle(t *testing.T) {
	db := newV121TestDB(t)
	viewer := seedRole(t, db, "viewer", false)
	_ = viewer
	userSvc := service.NewUserService(repository.NewUserRepo(db))
	h := NewSCIMHandler(db, userSvc, nil, func() service.SCIMSettings {
		return service.SCIMSettings{Enabled: true, Token: scimTestToken, DefaultRole: "viewer"}
	})
	r := scimTestRouter(h)

	// Missing userName / email validation.
	if w := scimDo(r, http.MethodPost, "/scim/v2/Users", scimTestToken, `{}`); w.Code != http.StatusBadRequest {
		t.Errorf("empty user = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPost, "/scim/v2/Users", scimTestToken, `{"userName":"bob","emails":[{"value":"bad"}]}`); w.Code != http.StatusBadRequest {
		t.Errorf("bad email = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPost, "/scim/v2/Users", scimTestToken, `{bad`); w.Code != http.StatusBadRequest {
		t.Errorf("bad json = %d", w.Code)
	}

	// Create: userName is an email (UPN) and should be preserved separately from
	// the local username constraint.
	createBody := `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"externalId":"ext-alice","userName":"alice@example.com","displayName":"Alice A","emails":[{"value":"alice@example.com","type":"work","primary":true}],"active":true}`
	w := scimDo(r, http.MethodPost, "/scim/v2/Users", scimTestToken, createBody)
	if w.Code != http.StatusCreated {
		t.Fatalf("create user = %d body=%s", w.Code, w.Body.String())
	}
	var created scimUserResource
	decodeSCIM(t, w, &created)
	if created.ID == "" || created.UserName != "alice@example.com" || created.ExternalID != "ext-alice" || !created.Active ||
		created.DisplayName != "Alice A" || len(created.Emails) != 1 || created.Emails[0].Value != "alice@example.com" {
		t.Fatalf("created user mismatch: %+v", created)
	}
	if loc := w.Header().Get("Location"); loc != "/scim/v2/Users/"+created.ID {
		t.Errorf("Location = %q", loc)
	}
	var stored model.User
	if err := db.First(&stored, created.ID).Error; err != nil {
		t.Fatalf("load stored user: %v", err)
	}
	if stored.Username == "alice@example.com" || stored.SCIMUserName != "alice@example.com" || stored.SCIMExternalID != "ext-alice" {
		t.Errorf("stored user mapping wrong: %+v", stored)
	}
	var roleCount int64
	db.Table("user_roles").Where("user_id = ? AND role_id = ?", stored.ID, viewer.ID).Count(&roleCount)
	if roleCount != 1 {
		t.Errorf("default role not assigned: %d", roleCount)
	}

	// Idempotency conflicts.
	if w := scimDo(r, http.MethodPost, "/scim/v2/Users", scimTestToken, createBody); w.Code != http.StatusConflict {
		t.Errorf("duplicate externalId/userName = %d, want 409", w.Code)
	}
	dupMail := `{"userName":"alice2","externalId":"ext-alice","emails":[{"value":"alice2@example.com"}]}`
	if w := scimDo(r, http.MethodPost, "/scim/v2/Users", scimTestToken, dupMail); w.Code != http.StatusConflict {
		t.Errorf("duplicate externalId = %d, want 409", w.Code)
	}
	dupEmail := `{"userName":"alice3","emails":[{"value":"alice@example.com"}]}`
	if w := scimDo(r, http.MethodPost, "/scim/v2/Users", scimTestToken, dupEmail); w.Code != http.StatusConflict {
		t.Errorf("duplicate email = %d, want 409", w.Code)
	}

	// Create a second user with an inactive flag and default role missing check.
	w = scimDo(r, http.MethodPost, "/scim/v2/Users", scimTestToken, `{"userName":"bob","emails":[{"value":"bob@example.com"}],"active":false}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create bob = %d body=%s", w.Code, w.Body.String())
	}
	var bob scimUserResource
	decodeSCIM(t, w, &bob)
	if bob.Active {
		t.Error("bob should be inactive")
	}

	// List with filters and pagination.
	w = scimDo(r, http.MethodGet, `/scim/v2/Users?filter=userName%20eq%20%22alice@example.com%22`, scimTestToken, "")
	var list struct {
		TotalResults int                `json:"totalResults"`
		ItemsPerPage int                `json:"itemsPerPage"`
		Resources    []scimUserResource `json:"Resources"`
	}
	decodeSCIM(t, w, &list)
	if w.Code != http.StatusOK || list.TotalResults != 1 || len(list.Resources) != 1 || list.Resources[0].ID != created.ID {
		t.Errorf("filter userName list = %d total=%d", w.Code, list.TotalResults)
	}
	w = scimDo(r, http.MethodGet, `/scim/v2/Users?filter=externalId%20eq%20%22ext-alice%22`, scimTestToken, "")
	decodeSCIM(t, w, &list)
	if list.TotalResults != 1 {
		t.Errorf("filter externalId total=%d", list.TotalResults)
	}
	w = scimDo(r, http.MethodGet, `/scim/v2/Users?filter=active%20eq%20true`, scimTestToken, "")
	decodeSCIM(t, w, &list)
	if list.TotalResults != 1 || list.Resources[0].ID != created.ID {
		t.Errorf("filter active total=%d", list.TotalResults)
	}
	w = scimDo(r, http.MethodGet, `/scim/v2/Users?filter=displayName%20co%20%22Alice%22`, scimTestToken, "")
	decodeSCIM(t, w, &list)
	if list.TotalResults != 1 {
		t.Errorf("filter displayName co total=%d", list.TotalResults)
	}
	w = scimDo(r, http.MethodGet, `/scim/v2/Users?filter=emails.value%20eq%20%22bob@example.com%22`, scimTestToken, "")
	decodeSCIM(t, w, &list)
	if list.TotalResults != 1 || list.Resources[0].UserName != "bob" {
		t.Errorf("filter email total=%d", list.TotalResults)
	}
	w = scimDo(r, http.MethodGet, `/scim/v2/Users?filter=id%20eq%20`+created.ID, scimTestToken, "")
	decodeSCIM(t, w, &list)
	if list.TotalResults != 1 {
		t.Errorf("filter id total=%d", list.TotalResults)
	}
	w = scimDo(r, http.MethodGet, `/scim/v2/Users?startIndex=2&count=1`, scimTestToken, "")
	decodeSCIM(t, w, &list)
	if list.TotalResults != 2 || len(list.Resources) != 1 || list.Resources[0].ID != bob.ID {
		t.Errorf("paged list total=%d len=%d", list.TotalResults, len(list.Resources))
	}
	for _, q := range []string{
		`/scim/v2/Users?filter=unknown%20eq%20x`,
		`/scim/v2/Users?filter=active%20eq%20maybe`,
		`/scim/v2/Users?filter=id%20eq%20abc`,
		`/scim/v2/Users?filter=id%20co%201`,
		`/scim/v2/Users?filter=complex%20and%20more`,
	} {
		if w := scimDo(r, http.MethodGet, q, scimTestToken, ""); w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", q, w.Code)
		}
	}

	// Get single + not found cases.
	w = scimDo(r, http.MethodGet, "/scim/v2/Users/"+created.ID, scimTestToken, "")
	if w.Code != http.StatusOK {
		t.Fatalf("get user = %d", w.Code)
	}
	for _, path := range []string{"/scim/v2/Users/99999", "/scim/v2/Users/abc"} {
		if w := scimDo(r, http.MethodGet, path, scimTestToken, ""); w.Code != http.StatusNotFound {
			t.Errorf("get %s = %d", path, w.Code)
		}
	}

	// PATCH: deactivate + rename via object value.
	w = scimDo(r, http.MethodPatch, "/scim/v2/Users/"+created.ID, scimTestToken,
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","value":{"active":false,"displayName":"Alice Inactive"}}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("patch user = %d body=%s", w.Code, w.Body.String())
	}
	var patched scimUserResource
	decodeSCIM(t, w, &patched)
	if patched.Active || patched.DisplayName != "Alice Inactive" {
		t.Errorf("patched user mismatch: %+v", patched)
	}
	db.First(&stored, created.ID)
	if stored.Status != 0 {
		t.Errorf("patched status = %d, want 0", stored.Status)
	}
	if w := scimDo(r, http.MethodPatch, "/scim/v2/Users/"+created.ID, scimTestToken, `{bad`); w.Code != http.StatusBadRequest {
		t.Errorf("patch bad json = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPatch, "/scim/v2/Users/"+created.ID, scimTestToken, `{"Operations":[]}`); w.Code != http.StatusBadRequest {
		t.Errorf("patch empty ops = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPatch, "/scim/v2/Users/"+created.ID, scimTestToken, `{"Operations":[{"op":"remove","path":"active"}]}`); w.Code != http.StatusBadRequest {
		t.Errorf("patch unsupported op = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPatch, "/scim/v2/Users/99999", scimTestToken, `{"Operations":[{"op":"replace","path":"active","value":true}]}`); w.Code != http.StatusNotFound {
		t.Errorf("patch missing user = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPatch, "/scim/v2/Users/abc", scimTestToken, `{}`); w.Code != http.StatusNotFound {
		t.Errorf("patch bad id = %d", w.Code)
	}
	// Conflict: rename bob to alice's SCIM userName.
	if w := scimDo(r, http.MethodPatch, "/scim/v2/Users/"+bob.ID, scimTestToken, `{"Operations":[{"op":"replace","path":"userName","value":"alice@example.com"}]}`); w.Code != http.StatusConflict {
		t.Errorf("patch userName conflict = %d, want 409", w.Code)
	}

	// PUT: reactivate / change email+display / conflict checks.
	w = scimDo(r, http.MethodPut, "/scim/v2/Users/"+created.ID, scimTestToken,
		`{"userName":"alice@example.com","externalId":"ext-alice","displayName":"Alice Active","emails":[{"value":"alice.active@example.com","primary":true}],"active":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("put user = %d body=%s", w.Code, w.Body.String())
	}
	var replaced scimUserResource
	decodeSCIM(t, w, &replaced)
	if !replaced.Active || replaced.DisplayName != "Alice Active" || replaced.Emails[0].Value != "alice.active@example.com" {
		t.Errorf("replaced user mismatch: %+v", replaced)
	}
	if w := scimDo(r, http.MethodPut, "/scim/v2/Users/"+created.ID, scimTestToken, `{"userName":""}`); w.Code != http.StatusBadRequest {
		t.Errorf("put missing userName = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPut, "/scim/v2/Users/"+created.ID, scimTestToken, `{bad`); w.Code != http.StatusBadRequest {
		t.Errorf("put bad json = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPut, "/scim/v2/Users/"+created.ID, scimTestToken, `{"userName":"alice@example.com","emails":[{"value":"bad"}]}`); w.Code != http.StatusBadRequest {
		t.Errorf("put bad email = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPut, "/scim/v2/Users/"+created.ID, scimTestToken, `{"userName":"alice@example.com","externalId":"ext-alice","emails":[{"value":"alice.active@example.com"}]}`); w.Code != http.StatusOK {
		t.Errorf("put without active/emails optional = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPut, "/scim/v2/Users/99999", scimTestToken, `{"userName":"x","emails":[{"value":"x@y.com"}]}`); w.Code != http.StatusNotFound {
		t.Errorf("put missing = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPut, "/scim/v2/Users/"+created.ID, scimTestToken, `{"userName":"alice@example.com","emails":[{"value":"bob@example.com"}]}`); w.Code != http.StatusConflict {
		t.Errorf("put duplicate email = %d, want 409", w.Code)
	}
	// ExternalId conflict via PUT on bob.
	if w := scimDo(r, http.MethodPut, "/scim/v2/Users/"+bob.ID, scimTestToken, `{"userName":"bob","externalId":"ext-alice","emails":[{"value":"bob@example.com"}]}`); w.Code != http.StatusConflict {
		t.Errorf("put externalId conflict = %d, want 409", w.Code)
	}

	// Create with role not found -> 500.
	orig := h.settingsFn
	h.settingsFn = func() service.SCIMSettings {
		return service.SCIMSettings{Enabled: true, Token: scimTestToken, DefaultRole: "ghost-role"}
	}
	if w := scimDo(r, http.MethodPost, "/scim/v2/Users", scimTestToken, `{"userName":"carol","emails":[{"value":"carol@example.com"}]}`); w.Code != http.StatusInternalServerError {
		t.Errorf("missing default role = %d, want 500", w.Code)
	}
	h.settingsFn = orig

	// Delete + not found paths.
	if w := scimDo(r, http.MethodDelete, "/scim/v2/Users/"+bob.ID, scimTestToken, ""); w.Code != http.StatusNoContent {
		t.Errorf("delete bob = %d", w.Code)
	}
	for _, path := range []string{"/scim/v2/Users/" + bob.ID, "/scim/v2/Users/abc"} {
		if w := scimDo(r, http.MethodDelete, path, scimTestToken, ""); w.Code != http.StatusNotFound {
			t.Errorf("delete %s = %d, want 404", path, w.Code)
		}
	}
	_ = fmt.Sprint(1)
}

func TestSCIMGroupsLifecycle(t *testing.T) {
	db := newV121TestDB(t)
	seedRole(t, db, "viewer", false)
	sysRole := seedRole(t, db, "admin", true, 1, 2)
	userSvc := service.NewUserService(repository.NewUserRepo(db))
	h := NewSCIMHandler(db, userSvc, nil, func() service.SCIMSettings {
		return service.SCIMSettings{Enabled: true, Token: scimTestToken, DefaultRole: "viewer"}
	})
	r := scimTestRouter(h)

	// Two users to place in groups.
	u1 := model.User{Username: "u1", Email: "u1@example.com", PasswordHash: "x", Status: 1}
	u2 := model.User{Username: "u2", Email: "u2@example.com", PasswordHash: "x", Status: 1}
	if err := db.Create(&u1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&u2).Error; err != nil {
		t.Fatal(err)
	}

	if w := scimDo(r, http.MethodPost, "/scim/v2/Groups", scimTestToken, `{"displayName":""}`); w.Code != http.StatusBadRequest {
		t.Errorf("empty group = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPost, "/scim/v2/Groups", scimTestToken, `{bad`); w.Code != http.StatusBadRequest {
		t.Errorf("bad group json = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPost, "/scim/v2/Groups", scimTestToken, `{"displayName":"Eng","members":[{"value":"99999"}]}`); w.Code != http.StatusBadRequest {
		t.Errorf("group missing member = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPost, "/scim/v2/Groups", scimTestToken, `{"displayName":"Eng","members":[{"value":"bad"}]}`); w.Code != http.StatusBadRequest {
		t.Errorf("group bad member id = %d", w.Code)
	}

	w := scimDo(r, http.MethodPost, "/scim/v2/Groups", scimTestToken, fmt.Sprintf(`{"displayName":"Engineering Team","externalId":"grp-eng","members":[{"value":"%d"},{"value":"%d"}]}`, u1.ID, u2.ID))
	if w.Code != http.StatusCreated {
		t.Fatalf("create group = %d body=%s", w.Code, w.Body.String())
	}
	var group scimGroupResource
	decodeSCIM(t, w, &group)
	if group.ID == "" || group.DisplayName != "Engineering Team" || group.ExternalID != "grp-eng" || len(group.Members) != 2 {
		t.Fatalf("created group mismatch: %+v", group)
	}
	if loc := w.Header().Get("Location"); loc != "/scim/v2/Groups/"+group.ID {
		t.Errorf("group Location = %q", loc)
	}
	var role model.Role
	if err := db.First(&role, group.ID).Error; err != nil {
		t.Fatalf("load group role: %v", err)
	}
	if !strings.HasPrefix(role.Name, "scim_eng") || role.IsSystem != 0 {
		t.Errorf("group role mapping wrong: %+v", role)
	}
	// Duplicate externalId -> 409.
	if w := scimDo(r, http.MethodPost, "/scim/v2/Groups", scimTestToken, `{"displayName":"Other","externalId":"grp-eng"}`); w.Code != http.StatusConflict {
		t.Errorf("duplicate group externalId = %d, want 409", w.Code)
	}
	// Second group to test slug collision + externalId conflict update.
	w = scimDo(r, http.MethodPost, "/scim/v2/Groups", scimTestToken, `{"displayName":"Engineering Team","externalId":"grp-other"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("second group = %d body=%s", w.Code, w.Body.String())
	}
	var group2 scimGroupResource
	decodeSCIM(t, w, &group2)
	if group2.ID == group.ID {
		t.Error("second group must get its own role id")
	}

	// List/filter groups.
	w = scimDo(r, http.MethodGet, `/scim/v2/Groups`, scimTestToken, "")
	var list struct {
		TotalResults int                 `json:"totalResults"`
		Resources    []scimGroupResource `json:"Resources"`
	}
	decodeSCIM(t, w, &list)
	if w.Code != http.StatusOK || list.TotalResults != 4 || len(list.Resources) != 4 {
		t.Errorf("group list = %d total=%d", w.Code, list.TotalResults)
	}
	if w := scimDo(r, http.MethodGet, `/scim/v2/Groups?filter=displayName%20eq%20%22Engineering%20Team%22&count=1&startIndex=1`, scimTestToken, ""); w.Code != http.StatusOK {
		t.Errorf("group filter = %d", w.Code)
	}
	for _, q := range []string{`?filter=unknown%20eq%20x`, `?filter=id%20eq%20abc`, `?filter=complex%20and%20x`} {
		if w := scimDo(r, http.MethodGet, "/scim/v2/Groups"+q, scimTestToken, ""); w.Code != http.StatusBadRequest {
			t.Errorf("group filter %s = %d", q, w.Code)
		}
	}

	// Get group / missing.
	w = scimDo(r, http.MethodGet, "/scim/v2/Groups/"+group.ID, scimTestToken, "")
	if w.Code != http.StatusOK {
		t.Fatalf("get group = %d", w.Code)
	}
	for _, path := range []string{"/scim/v2/Groups/99999", "/scim/v2/Groups/abc"} {
		if w := scimDo(r, http.MethodGet, path, scimTestToken, ""); w.Code != http.StatusNotFound {
			t.Errorf("get %s = %d", path, w.Code)
		}
	}

	// PATCH: add member, rename, remove via filter path, object value, error paths.
	w = scimDo(r, http.MethodPatch, "/scim/v2/Groups/"+group.ID, scimTestToken,
		fmt.Sprintf(`{"Operations":[{"op":"add","path":"members","value":[{"value":"%d"}]},{"op":"replace","path":"displayName","value":"Eng Renamed"}]}`, u1.ID))
	if w.Code != http.StatusOK {
		t.Fatalf("patch group add = %d body=%s", w.Code, w.Body.String())
	}
	var patched scimGroupResource
	decodeSCIM(t, w, &patched)
	if patched.DisplayName != "Eng Renamed" {
		t.Errorf("patched group name = %q", patched.DisplayName)
	}
	// Removing u1 leaves u2 only (u1 had one row, idempotent add did not duplicate).
	w = scimDo(r, http.MethodPatch, "/scim/v2/Groups/"+group.ID, scimTestToken,
		fmt.Sprintf(`{"Operations":[{"op":"remove","path":"members[value eq \"%d\"]"}]}`, u1.ID))
	if w.Code != http.StatusOK {
		t.Fatalf("patch group remove path = %d body=%s", w.Code, w.Body.String())
	}
	w = scimDo(r, http.MethodGet, "/scim/v2/Groups/"+group.ID, scimTestToken, "")
	decodeSCIM(t, w, &patched)
	if len(patched.Members) != 1 || patched.Members[0].Value != fmt.Sprint(u2.ID) {
		t.Errorf("members after filter remove: %+v", patched.Members)
	}
	// PATCH replace members from a value object, then remove via path=members.
	w = scimDo(r, http.MethodPatch, "/scim/v2/Groups/"+group.ID, scimTestToken,
		fmt.Sprintf(`{"Operations":[{"op":"replace","value":{"externalId":"grp-eng-2","members":[{"value":"%d"}]}}]}`, u2.ID))
	if w.Code != http.StatusOK {
		t.Fatalf("patch group object = %d body=%s", w.Code, w.Body.String())
	}
	w = scimDo(r, http.MethodPatch, "/scim/v2/Groups/"+group.ID, scimTestToken,
		fmt.Sprintf(`{"Operations":[{"op":"add","value":{"members":[{"value":"%d"}]}}]}`, u1.ID))
	if w.Code != http.StatusOK {
		t.Fatalf("patch group object add = %d body=%s", w.Code, w.Body.String())
	}
	w = scimDo(r, http.MethodPatch, "/scim/v2/Groups/"+group.ID, scimTestToken,
		fmt.Sprintf(`{"Operations":[{"op":"remove","path":"members","value":[{"value":"%d"}]}]}`, u2.ID))
	if w.Code != http.StatusOK {
		t.Fatalf("patch group remove members = %d body=%s", w.Code, w.Body.String())
	}
	w = scimDo(r, http.MethodGet, "/scim/v2/Groups/"+group.ID, scimTestToken, "")
	decodeSCIM(t, w, &patched)
	if len(patched.Members) != 1 || patched.Members[0].Value != fmt.Sprint(u1.ID) {
		t.Errorf("members after object ops: %+v", patched.Members)
	}
	// PATCH error cases.
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{bad`, http.StatusBadRequest},
		{`{"Operations":[]}`, http.StatusBadRequest},
		{`{"Operations":[{"op":"remove","path":"members[value eq \"1\"]"}]}`, http.StatusOK}, // valid removal of non-member
		{`{"Operations":[{"op":"replace","path":"members[value eq \"1\"]"}]}`, http.StatusBadRequest},
		{`{"Operations":[{"op":"replace","path":"displayName","value":""}]}`, http.StatusBadRequest},
		{`{"Operations":[{"op":"replace","path":"externalId","value":5}]}`, http.StatusBadRequest},
		{`{"Operations":[{"op":"add","path":"members","value":[{"value":"99999"}]}]}`, http.StatusBadRequest},
		{`{"Operations":[{"op":"replace","value":"bad"}]}`, http.StatusBadRequest},
		{`{"Operations":[{"op":"replace","value":{"displayName":""}}]}`, http.StatusBadRequest},
		{`{"Operations":[{"op":"replace","value":{"externalId":5}}]}`, http.StatusBadRequest},
		{`{"Operations":[{"op":"replace","value":{"members":[{"value":"bad"}]}}]}`, http.StatusBadRequest},
		{`{"Operations":[{"op":"bogus","path":"displayName","value":"x"}]}`, http.StatusBadRequest},
		{`{"Operations":[{"op":"add","path":"members","value":[{"value":"99999"}]}]}`, http.StatusBadRequest},
	} {
		if w := scimDo(r, http.MethodPatch, "/scim/v2/Groups/"+group.ID, scimTestToken, tc.body); w.Code != tc.want {
			t.Errorf("patch group %s = %d, want %d body=%s", tc.body, w.Code, tc.want, w.Body.String())
		}
	}
	// ExternalId conflict via object patch.
	if w := scimDo(r, http.MethodPatch, "/scim/v2/Groups/"+group.ID, scimTestToken, `{"Operations":[{"op":"replace","path":"externalId","value":"grp-other"}]}`); w.Code != http.StatusConflict {
		t.Errorf("patch group externalId conflict = %d, want 409", w.Code)
	}
	if w := scimDo(r, http.MethodPatch, "/scim/v2/Groups/abc", scimTestToken, `{}`); w.Code != http.StatusNotFound {
		t.Errorf("patch bad id = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPatch, "/scim/v2/Groups/99999", scimTestToken, `{}`); w.Code != http.StatusNotFound {
		t.Errorf("patch missing group = %d", w.Code)
	}

	// PUT group: replace members (explicit), keep members when omitted, conflicts.
	w = scimDo(r, http.MethodPut, "/scim/v2/Groups/"+group.ID, scimTestToken,
		fmt.Sprintf(`{"displayName":"Eng Final","externalId":"grp-eng","members":[{"value":"%d"}]}`, u2.ID))
	if w.Code != http.StatusOK {
		t.Fatalf("put group = %d body=%s", w.Code, w.Body.String())
	}
	var replaced scimGroupResource
	decodeSCIM(t, w, &replaced)
	if replaced.DisplayName != "Eng Final" || len(replaced.Members) != 1 || replaced.Members[0].Value != fmt.Sprint(u2.ID) {
		t.Errorf("replaced group mismatch: %+v", replaced)
	}
	w = scimDo(r, http.MethodPut, "/scim/v2/Groups/"+group.ID, scimTestToken, `{"externalId":"grp-eng"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("put group no members = %d body=%s", w.Code, w.Body.String())
	}
	w = scimDo(r, http.MethodGet, "/scim/v2/Groups/"+group.ID, scimTestToken, "")
	decodeSCIM(t, w, &patched)
	if len(patched.Members) != 1 {
		t.Errorf("put without members should keep existing: %+v", patched.Members)
	}
	if w := scimDo(r, http.MethodPut, "/scim/v2/Groups/"+group.ID, scimTestToken, `{bad`); w.Code != http.StatusBadRequest {
		t.Errorf("put bad json = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPut, "/scim/v2/Groups/"+group.ID, scimTestToken, `{"displayName":"Final","externalId":"grp-eng","members":[{"value":"99999"}]}`); w.Code != http.StatusBadRequest {
		t.Errorf("put missing member = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPut, "/scim/v2/Groups/"+group.ID, scimTestToken, `{"displayName":"Final","externalId":"grp-eng","members":[{"value":"bad"}]}`); w.Code != http.StatusBadRequest {
		t.Errorf("put bad member = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPut, "/scim/v2/Groups/"+group.ID, scimTestToken, `{"displayName":"Final","externalId":"x-conflict","members":[]}`); w.Code != http.StatusOK {
		t.Errorf("put change externalId = %d", w.Code)
	}
	// Conflict with group2 externalId (empty) -> set group2 external id, then conflict.
	if w := scimDo(r, http.MethodPut, "/scim/v2/Groups/"+group2.ID, scimTestToken, `{"displayName":"Team2","externalId":"grp-eng-2"}`); w.Code != http.StatusOK {
		t.Errorf("put group2 = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPut, "/scim/v2/Groups/"+group.ID, scimTestToken, `{"displayName":"Eng","externalId":"x-conflict","members":[]}`); w.Code != http.StatusOK {
		t.Errorf("put group refresh = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPut, "/scim/v2/Groups/99999", scimTestToken, `{"displayName":"X"}`); w.Code != http.StatusNotFound {
		t.Errorf("put missing = %d", w.Code)
	}
	if w := scimDo(r, http.MethodPut, "/scim/v2/Groups/abc", scimTestToken, `{}`); w.Code != http.StatusNotFound {
		t.Errorf("put bad id = %d", w.Code)
	}

	// Delete group: custom groups succeed; system role refused; missing 404.
	if w := scimDo(r, http.MethodDelete, "/scim/v2/Groups/"+group2.ID, scimTestToken, ""); w.Code != http.StatusNoContent {
		t.Errorf("delete group2 = %d", w.Code)
	}
	if w := scimDo(r, http.MethodDelete, "/scim/v2/Groups/"+group.ID, scimTestToken, ""); w.Code != http.StatusNoContent {
		t.Errorf("delete group = %d", w.Code)
	}
	if w := scimDo(r, http.MethodDelete, "/scim/v2/Groups/"+group.ID, scimTestToken, ""); w.Code != http.StatusNotFound {
		t.Errorf("delete again = %d", w.Code)
	}
	if w := scimDo(r, http.MethodDelete, fmt.Sprintf("/scim/v2/Groups/%d", sysRole.ID), scimTestToken, ""); w.Code != http.StatusForbidden {
		t.Errorf("delete system role = %d, want 403", w.Code)
	}
	if w := scimDo(r, http.MethodDelete, "/scim/v2/Groups/abc", scimTestToken, ""); w.Code != http.StatusNotFound {
		t.Errorf("delete bad id = %d", w.Code)
	}
	if w := scimDo(r, http.MethodDelete, "/scim/v2/Groups/99999", scimTestToken, ""); w.Code != http.StatusNotFound {
		t.Errorf("delete missing = %d", w.Code)
	}
}
