package handler

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SCIM 2.0 provisioning endpoints (v1.21).
//
// Scope: Users and Groups with bearer-token authentication, basic filtering
// (eq / co), pagination and PATCH for the attributes IdPs commonly manage
// (active, displayName, name, emails, userName, externalId, members).
//
// Mapping model:
//   - SCIM Users  → admin accounts (`users`), optionally added to the default
//     workspace with role "member" and granted security.scim_default_role.
//   - SCIM Groups → roles (`roles`). A group created by the IdP becomes a
//     custom role named `scim_<slug>` with NO permissions until an operator
//     grants them in the admin console; membership is `user_roles`.
//
// SCIM stays disabled until security.scim_enabled=true and a bearer token of
// at least 16 characters is configured (see RuntimeConfig.SCIMSettings).

const (
	scimContentType    = "application/scim+json; charset=utf-8"
	scimUserSchema     = "urn:ietf:params:scim:schemas:core:2.0:User"
	scimGroupSchema    = "urn:ietf:params:scim:schemas:core:2.0:Group"
	scimListSchema     = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	scimErrorSchema    = "urn:ietf:params:scim:api:messages:2.0:Error"
	scimPatchSchema    = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
	scimMaxPageSize    = 200
	scimDefaultPage    = 100
	scimDefaultPassFmt = "Aa1!%s"
)

// SCIMHandler serves the /scim/v2 endpoints.
type SCIMHandler struct {
	db         *gorm.DB
	userSvc    service.UserService
	workspace  service.WorkspaceService
	settingsFn func() service.SCIMSettings
	logger     *zap.Logger
}

func NewSCIMHandler(db *gorm.DB, userSvc service.UserService, workspaceSvc service.WorkspaceService, settingsFn func() service.SCIMSettings) *SCIMHandler {
	return &SCIMHandler{db: db, userSvc: userSvc, workspace: workspaceSvc, settingsFn: settingsFn}
}

func (h *SCIMHandler) WithLogger(l *zap.Logger) *SCIMHandler {
	h.logger = l
	return h
}

func (h *SCIMHandler) settings() service.SCIMSettings {
	if h == nil || h.settingsFn == nil {
		return service.SCIMSettings{}
	}
	return h.settingsFn()
}

// --- SCIM resource shapes ---

type scimName struct {
	Formatted  string `json:"formatted,omitempty"`
	GivenName  string `json:"givenName,omitempty"`
	FamilyName string `json:"familyName,omitempty"`
}

type scimEmail struct {
	Value   string `json:"value"`
	Type    string `json:"type,omitempty"`
	Primary bool   `json:"primary,omitempty"`
}

type scimMeta struct {
	ResourceType string `json:"resourceType,omitempty"`
	Created      string `json:"created,omitempty"`
	LastModified string `json:"lastModified,omitempty"`
	Location     string `json:"location,omitempty"`
}

type scimUserResource struct {
	Schemas     []string    `json:"schemas"`
	ID          string      `json:"id,omitempty"`
	ExternalID  string      `json:"externalId,omitempty"`
	UserName    string      `json:"userName"`
	Name        *scimName   `json:"name,omitempty"`
	DisplayName string      `json:"displayName,omitempty"`
	Emails      []scimEmail `json:"emails,omitempty"`
	Active      bool        `json:"active"`
	Meta        *scimMeta   `json:"meta,omitempty"`
}

type scimUserRequest struct {
	Schemas     []string        `json:"schemas"`
	ExternalID  string          `json:"externalId"`
	UserName    string          `json:"userName"`
	Name        *scimName       `json:"name"`
	DisplayName string          `json:"displayName"`
	Emails      json.RawMessage `json:"emails"`
	Active      *bool           `json:"active"`
}

type scimGroupMember struct {
	Value   string `json:"value"`
	Display string `json:"display,omitempty"`
	Type    string `json:"type,omitempty"`
	Ref     string `json:"$ref,omitempty"`
}

type scimGroupResource struct {
	Schemas     []string          `json:"schemas"`
	ID          string            `json:"id,omitempty"`
	ExternalID  string            `json:"externalId,omitempty"`
	DisplayName string            `json:"displayName"`
	Members     []scimGroupMember `json:"members"`
	Meta        *scimMeta         `json:"meta,omitempty"`
}

type scimGroupRequest struct {
	Schemas     []string          `json:"schemas"`
	ExternalID  string            `json:"externalId"`
	DisplayName string            `json:"displayName"`
	Members     []scimGroupMember `json:"members"`
	// MembersSet distinguishes an omitted members field from an explicit empty
	// list on PUT (a PUT with omitted members keeps existing membership; an
	// explicit [] clears it).
	MembersSet bool `json:"-"`
}

type scimPatchRequest struct {
	Schemas    []string      `json:"schemas"`
	Operations []scimPatchOp `json:"Operations"`
}

type scimPatchOp struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

type scimListResponse struct {
	Schemas      []string    `json:"schemas"`
	TotalResults int64       `json:"totalResults"`
	StartIndex   int         `json:"startIndex"`
	ItemsPerPage int         `json:"itemsPerPage"`
	Resources    interface{} `json:"Resources"`
}

// --- response / error helpers ---

func scimError(c *gin.Context, status int, detail string) {
	c.Header("Content-Type", scimContentType)
	c.JSON(status, gin.H{
		"schemas": []string{scimErrorSchema},
		"status":  strconv.Itoa(status),
		"detail":  detail,
	})
}

func scimRespond(c *gin.Context, status int, payload interface{}) {
	c.Header("Content-Type", scimContentType)
	c.JSON(status, payload)
}

// RequireToken authenticates SCIM calls with the configured static bearer
// token. A disabled feature answers 404 (hide the endpoint); a missing/wrong
// token answers 401 with WWW-Authenticate per RFC 7644.
func (h *SCIMHandler) RequireToken() gin.HandlerFunc {
	return func(c *gin.Context) {
		st := h.settings()
		if !st.Enabled || st.Token == "" {
			scimError(c, http.StatusNotFound, "SCIM provisioning is disabled")
			c.Abort()
			return
		}
		auth := strings.TrimSpace(c.GetHeader("Authorization"))
		const prefix = "Bearer "
		token := ""
		if len(auth) > len(prefix) && strings.EqualFold(auth[:len(prefix)], prefix) {
			token = strings.TrimSpace(auth[len(prefix):])
		}
		if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(st.Token)) != 1 {
			c.Header("WWW-Authenticate", `Bearer realm="scim"`)
			scimError(c, http.StatusUnauthorized, "Invalid SCIM bearer token")
			c.Abort()
			return
		}
		c.Next()
	}
}

// --- metadata endpoints ---

func (h *SCIMHandler) ServiceProviderConfig(c *gin.Context) {
	scimRespond(c, http.StatusOK, gin.H{
		"schemas":        []string{"urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"},
		"patch":          gin.H{"supported": true},
		"bulk":           gin.H{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":         gin.H{"supported": true, "maxResults": scimMaxPageSize},
		"changePassword": gin.H{"supported": false},
		"sort":           gin.H{"supported": false},
		"etag":           gin.H{"supported": false},
		"authenticationSchemes": []gin.H{{
			"type":        "oauthbearer",
			"name":        "Bearer Token",
			"description": "Static SCIM bearer token configured in DWZ system settings",
			"primary":     true,
		}},
		"meta": gin.H{
			"resourceType": "ServiceProviderConfig",
			"location":     "/scim/v2/ServiceProviderConfig",
		},
	})
}

func (h *SCIMHandler) Schemas(c *gin.Context) {
	scimRespond(c, http.StatusOK, scimListResponse{
		Schemas:      []string{scimListSchema},
		TotalResults: 2,
		StartIndex:   1,
		ItemsPerPage: 2,
		Resources: []gin.H{
			{
				"id": scimUserSchema, "name": "User",
				"description": "Admin user account",
				"attributes": []gin.H{
					{"name": "userName", "type": "string", "multiValued": false, "required": true, "uniqueness": "server"},
					{"name": "externalId", "type": "string", "multiValued": false, "required": false, "uniqueness": "none"},
					{"name": "name", "type": "complex", "multiValued": false, "required": false, "subAttributes": []gin.H{
						{"name": "formatted", "type": "string", "multiValued": false, "required": false},
						{"name": "givenName", "type": "string", "multiValued": false, "required": false},
						{"name": "familyName", "type": "string", "multiValued": false, "required": false},
					}},
					{"name": "displayName", "type": "string", "multiValued": false, "required": false},
					{"name": "emails", "type": "complex", "multiValued": true, "required": false, "subAttributes": []gin.H{
						{"name": "value", "type": "string", "multiValued": false, "required": true},
						{"name": "type", "type": "string", "multiValued": false, "required": false},
						{"name": "primary", "type": "boolean", "multiValued": false, "required": false},
					}},
					{"name": "active", "type": "boolean", "multiValued": false, "required": false},
				},
			},
			{
				"id": scimGroupSchema, "name": "Group",
				"description": "Role and its member assignments",
				"attributes": []gin.H{
					{"name": "displayName", "type": "string", "multiValued": false, "required": true, "uniqueness": "server"},
					{"name": "externalId", "type": "string", "multiValued": false, "required": false, "uniqueness": "none"},
					{"name": "members", "type": "complex", "multiValued": true, "required": false, "subAttributes": []gin.H{
						{"name": "value", "type": "string", "multiValued": false, "required": true},
						{"name": "$ref", "type": "reference", "multiValued": false, "required": false},
						{"name": "type", "type": "string", "multiValued": false, "required": false},
					}},
				},
			},
		},
	})
}

func (h *SCIMHandler) ResourceTypes(c *gin.Context) {
	scimRespond(c, http.StatusOK, scimListResponse{
		Schemas:      []string{scimListSchema},
		TotalResults: 2,
		StartIndex:   1,
		ItemsPerPage: 2,
		Resources: []gin.H{
			{
				"id": "User", "name": "User", "endpoint": "/Users",
				"schema": scimUserSchema,
				"meta":   gin.H{"resourceType": "ResourceType", "location": "/scim/v2/ResourceTypes/User"},
			},
			{
				"id": "Group", "name": "Group", "endpoint": "/Groups",
				"schema": scimGroupSchema,
				"meta":   gin.H{"resourceType": "ResourceType", "location": "/scim/v2/ResourceTypes/Group"},
			},
		},
	})
}

// --- filter / paging helpers ---

type scimFilter struct {
	Attr string
	Op   string
	Val  string
}

var scimFilterRe = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9.]*)\s+(eq|co)\s+(.+)$`)

func parseSCIMFilter(raw string) (*scimFilter, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	m := scimFilterRe.FindStringSubmatch(raw)
	if m == nil {
		return nil, errors.New("仅支持简单的 eq / co 过滤表达式")
	}
	val := strings.TrimSpace(m[3])
	if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
		val = val[1 : len(val)-1]
	}
	return &scimFilter{Attr: strings.ToLower(m[1]), Op: strings.ToLower(m[2]), Val: val}, nil
}

func parseSCIMPaging(c *gin.Context) (startIndex, count int) {
	startIndex = 1
	count = scimDefaultPage
	if raw := strings.TrimSpace(c.Query("startIndex")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			startIndex = n
		}
	}
	if raw := strings.TrimSpace(c.Query("count")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			count = n
		}
	}
	if count > scimMaxPageSize {
		count = scimMaxPageSize
	}
	return startIndex, count
}

// userRoleRow models the user_roles join table so GORM knows its schema for
// ON CONFLICT / ON DUPLICATE KEY generation. Passing a raw map with Table()
// leaves Statement.Schema nil and makes the MySQL driver emit an empty
// "ON DUPLICATE KEY UPDATE " clause (found by full-stack E2E).
type userRoleRow struct {
	UserID uint64 `gorm:"column:user_id;primaryKey"`
	RoleID uint64 `gorm:"column:role_id;primaryKey"`
}

func (userRoleRow) TableName() string { return "user_roles" }

// addUserRole inserts a user_roles row idempotently using a portable upsert
// (MySQL ON DUPLICATE KEY / SQLite ON CONFLICT) so it also runs under the
// pure-Go SQLite unit-test database.
func addUserRole(tx *gorm.DB, userID, roleID uint64) error {
	return tx.Clauses(clause.OnConflict{DoNothing: true}).
		Create(&userRoleRow{UserID: userID, RoleID: roleID}).Error
}

func scimBoolValue(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1":
		return true, true
	case "false", "0":
		return false, true
	}
	return false, false
}

func applySCIMUserFilter(q *gorm.DB, f *scimFilter) (*gorm.DB, error) {
	if f == nil {
		return q, nil
	}
	like := "%" + f.Val + "%"
	switch f.Attr {
	case "id":
		if f.Op != "eq" {
			return nil, errors.New("id 仅支持 eq 过滤")
		}
		id, err := strconv.ParseUint(f.Val, 10, 64)
		if err != nil || id == 0 {
			return nil, errors.New("id 过滤值非法")
		}
		return q.Where("id = ?", id), nil
	case "username":
		if f.Op == "co" {
			return q.Where("scim_user_name LIKE ? OR username LIKE ?", like, like), nil
		}
		return q.Where("scim_user_name = ? OR username = ?", f.Val, f.Val), nil
	case "externalid":
		if f.Op == "co" {
			return q.Where("scim_external_id LIKE ?", like), nil
		}
		return q.Where("scim_external_id = ?", f.Val), nil
	case "displayname":
		if f.Op == "co" {
			return q.Where("display_name LIKE ?", like), nil
		}
		return q.Where("display_name = ?", f.Val), nil
	case "emails.value", "emails":
		if f.Op == "co" {
			return q.Where("email LIKE ?", like), nil
		}
		return q.Where("email = ?", f.Val), nil
	case "active":
		if f.Op != "eq" {
			return nil, errors.New("active 仅支持 eq 过滤")
		}
		b, ok := scimBoolValue(f.Val)
		if !ok {
			return nil, errors.New("active 过滤值必须为 true/false")
		}
		if b {
			return q.Where("status = 1"), nil
		}
		return q.Where("status <> 1"), nil
	default:
		return nil, fmt.Errorf("不支持的过滤属性：%s", f.Attr)
	}
}

func applySCIMGroupFilter(q *gorm.DB, f *scimFilter) (*gorm.DB, error) {
	if f == nil {
		return q, nil
	}
	like := "%" + f.Val + "%"
	switch f.Attr {
	case "id":
		if f.Op != "eq" {
			return nil, errors.New("id 仅支持 eq 过滤")
		}
		id, err := strconv.ParseUint(f.Val, 10, 64)
		if err != nil || id == 0 {
			return nil, errors.New("id 过滤值非法")
		}
		return q.Where("id = ?", id), nil
	case "displayname":
		if f.Op == "co" {
			return q.Where("display_name LIKE ?", like), nil
		}
		return q.Where("display_name = ?", f.Val), nil
	case "externalid":
		if f.Op == "co" {
			return q.Where("scim_external_id LIKE ?", like), nil
		}
		return q.Where("scim_external_id = ?", f.Val), nil
	default:
		return nil, fmt.Errorf("不支持的过滤属性：%s", f.Attr)
	}
}

// --- conversion helpers ---

func scimTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

func scimUserNameOf(u *model.User) string {
	if strings.TrimSpace(u.SCIMUserName) != "" {
		return u.SCIMUserName
	}
	return u.Username
}

func (h *SCIMHandler) toSCIMUser(u *model.User) scimUserResource {
	display := u.DisplayName
	if display == "" {
		display = u.Username
	}
	emails := []scimEmail{}
	if u.Email != "" {
		emails = append(emails, scimEmail{Value: u.Email, Type: "work", Primary: true})
	}
	return scimUserResource{
		Schemas:     []string{scimUserSchema},
		ID:          strconv.FormatUint(u.ID, 10),
		ExternalID:  u.SCIMExternalID,
		UserName:    scimUserNameOf(u),
		Name:        &scimName{Formatted: display},
		DisplayName: display,
		Emails:      emails,
		Active:      u.Status == 1,
		Meta: &scimMeta{
			ResourceType: "User",
			Created:      scimTime(u.CreatedAt),
			LastModified: scimTime(u.UpdatedAt),
			Location:     "/scim/v2/Users/" + strconv.FormatUint(u.ID, 10),
		},
	}
}

func (h *SCIMHandler) toSCIMGroup(role *model.Role) scimGroupResource {
	members := make([]scimGroupMember, 0)
	if h.db != nil {
		var rows []struct {
			ID       uint64
			Username string
		}
		_ = h.db.Table("user_roles AS ur").
			Joins("JOIN users AS u ON u.id = ur.user_id AND u.deleted_at IS NULL").
			Where("ur.role_id = ?", role.ID).
			Order("u.id ASC").
			Select("u.id AS id, u.username AS username").
			Scan(&rows).Error
		for _, r := range rows {
			members = append(members, scimGroupMember{
				Value:   strconv.FormatUint(r.ID, 10),
				Display: r.Username,
				Type:    "User",
				Ref:     "/scim/v2/Users/" + strconv.FormatUint(r.ID, 10),
			})
		}
	}
	return scimGroupResource{
		Schemas:     []string{scimGroupSchema},
		ID:          strconv.FormatUint(role.ID, 10),
		ExternalID:  role.SCIMExternalID,
		DisplayName: role.DisplayName,
		Members:     members,
		Meta: &scimMeta{
			ResourceType: "Group",
			Created:      scimTime(role.CreatedAt),
			LastModified: scimTime(role.UpdatedAt),
			Location:     "/scim/v2/Groups/" + strconv.FormatUint(role.ID, 10),
		},
	}
}

// --- user input helpers ---

// scimEmailsFromRaw decodes the flexible `emails` shapes IdPs send: an array of
// {value,type,primary}, a single {value}, or a bare string.
func scimEmailsFromRaw(raw json.RawMessage) ([]scimEmail, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var arr []scimEmail
	if err := json.Unmarshal(raw, &arr); err == nil {
		return arr, nil
	}
	var one scimEmail
	if err := json.Unmarshal(raw, &one); err == nil && one.Value != "" {
		return []scimEmail{one}, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil && strings.TrimSpace(s) != "" {
		return []scimEmail{{Value: s, Primary: true}}, nil
	}
	return nil, errors.New("emails 字段格式无效")
}

func pickSCIMEmail(emails []scimEmail) string {
	for _, e := range emails {
		if e.Primary && strings.TrimSpace(e.Value) != "" {
			return strings.TrimSpace(e.Value)
		}
	}
	for _, e := range emails {
		if strings.TrimSpace(e.Value) != "" {
			return strings.TrimSpace(e.Value)
		}
	}
	return ""
}

func validateSCIMEmail(email string) error {
	email = strings.TrimSpace(email)
	if email == "" {
		return errors.New("缺少邮箱：请提供 emails[0].value")
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || !strings.EqualFold(addr.Address, email) {
		return errors.New("邮箱格式无效")
	}
	at := strings.LastIndex(email, "@")
	if at <= 0 || at == len(email)-1 {
		return errors.New("邮箱格式无效")
	}
	return nil
}

var scimUsernameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{2,32}$`)

// deriveSCIMUsername produces a local username (2-32 chars) from the SCIM
// userName when it already complies, otherwise from the email local part.
func deriveSCIMUsername(userName, email string) string {
	candidate := strings.TrimSpace(userName)
	if scimUsernameRe.MatchString(candidate) {
		return candidate
	}
	local := email
	if at := strings.Index(email, "@"); at > 0 {
		local = email[:at]
	}
	var b strings.Builder
	for _, r := range strings.ToLower(local) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), "._-")
	if len(out) > 24 {
		out = out[:24]
	}
	if len(out) < 2 {
		return "scim-user"
	}
	return out
}

func scimDisplayFromRequest(req scimUserRequest) string {
	if strings.TrimSpace(req.DisplayName) != "" {
		return strings.TrimSpace(req.DisplayName)
	}
	if req.Name != nil {
		if strings.TrimSpace(req.Name.Formatted) != "" {
			return strings.TrimSpace(req.Name.Formatted)
		}
		joined := strings.TrimSpace(strings.TrimSpace(req.Name.GivenName) + " " + strings.TrimSpace(req.Name.FamilyName))
		if joined != "" {
			return joined
		}
	}
	if local := strings.Split(strings.TrimSpace(req.UserName), "@")[0]; local != "" {
		return local
	}
	return "SCIM User"
}

func truncateRunesStr(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func (h *SCIMHandler) scimConflict(c *gin.Context, detail string) bool {
	if strings.Contains(strings.ToLower(detail), "duplicate") ||
		strings.Contains(strings.ToLower(detail), "already exists") {
		scimError(c, http.StatusConflict, "资源已存在："+detail)
		return true
	}
	return false
}

// --- Users endpoints ---

func (h *SCIMHandler) ListUsers(c *gin.Context) {
	f, err := parseSCIMFilter(c.Query("filter"))
	if err != nil {
		scimError(c, http.StatusBadRequest, "invalidFilter: "+err.Error())
		return
	}
	q, err := applySCIMUserFilter(h.db.Model(&model.User{}), f)
	if err != nil {
		scimError(c, http.StatusBadRequest, "invalidFilter: "+err.Error())
		return
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		scimError(c, http.StatusInternalServerError, "failed to count users")
		return
	}
	startIndex, count := parseSCIMPaging(c)
	var users []model.User
	if err := q.Order("id ASC").Offset(startIndex - 1).Limit(count).Find(&users).Error; err != nil {
		scimError(c, http.StatusInternalServerError, "failed to list users")
		return
	}
	resources := make([]scimUserResource, 0, len(users))
	for i := range users {
		resources = append(resources, h.toSCIMUser(&users[i]))
	}
	scimRespond(c, http.StatusOK, scimListResponse{
		Schemas:      []string{scimListSchema},
		TotalResults: total,
		StartIndex:   startIndex,
		ItemsPerPage: len(resources),
		Resources:    resources,
	})
}

func (h *SCIMHandler) GetUser(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		scimError(c, http.StatusNotFound, "User not found")
		return
	}
	var u model.User
	if err := h.db.First(&u, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			scimError(c, http.StatusNotFound, "User not found")
			return
		}
		scimError(c, http.StatusInternalServerError, "failed to load user")
		return
	}
	scimRespond(c, http.StatusOK, h.toSCIMUser(&u))
}

func (h *SCIMHandler) CreateUser(c *gin.Context) {
	var req scimUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		scimError(c, http.StatusBadRequest, "invalidRequest: "+err.Error())
		return
	}
	userName := strings.TrimSpace(req.UserName)
	if userName == "" {
		scimError(c, http.StatusBadRequest, "invalidValue: userName 不能为空")
		return
	}
	emails, err := scimEmailsFromRaw(req.Emails)
	if err != nil {
		scimError(c, http.StatusBadRequest, "invalidValue: "+err.Error())
		return
	}
	email := pickSCIMEmail(emails)
	if email == "" && strings.Contains(userName, "@") {
		email = userName
	}
	if err := validateSCIMEmail(email); err != nil {
		scimError(c, http.StatusBadRequest, "invalidValue: "+err.Error())
		return
	}
	externalID := strings.TrimSpace(req.ExternalID)

	// Idempotency guard: externalId or userName already provisioned → 409 so the
	// IdP can reconcile with a GET rather than creating duplicates.
	var existing model.User
	if externalID != "" {
		if err := h.db.Where("scim_external_id = ?", externalID).First(&existing).Error; err == nil {
			scimError(c, http.StatusConflict, "uniqueness: externalId 已存在")
			return
		}
	}
	if err := h.db.Where("scim_user_name = ?", userName).First(&existing).Error; err == nil {
		scimError(c, http.StatusConflict, "uniqueness: userName 已存在")
		return
	}

	roleName := strings.TrimSpace(h.settings().DefaultRole)
	if roleName == "" {
		roleName = "viewer"
	}
	var role model.Role
	if err := h.db.Where("name = ?", roleName).First(&role).Error; err != nil {
		scimError(c, http.StatusInternalServerError, "默认角色不存在："+roleName)
		return
	}

	display := truncateRunesStr(scimDisplayFromRequest(req), 64)
	base := deriveSCIMUsername(userName, email)
	var created *model.User
	for attempt := 0; attempt < 8; attempt++ {
		name := base
		if attempt > 0 {
			suffix := "-" + strconv.Itoa(attempt+1)
			if len(base)+len(suffix) > 32 {
				name = base[:32-len(suffix)] + suffix
			} else {
				name = base + suffix
			}
		}
		u, createErr := h.userSvc.Create(name, email, fmt.Sprintf(scimDefaultPassFmt, uuid.NewString()), display)
		if createErr == nil {
			created = u
			break
		}
		if errors.Is(createErr, service.ErrUsernameExists) {
			continue
		}
		if errors.Is(createErr, service.ErrEmailExists) || strings.Contains(strings.ToLower(createErr.Error()), "duplicate") {
			scimError(c, http.StatusConflict, "uniqueness: "+createErr.Error())
			return
		}
		scimError(c, http.StatusInternalServerError, "创建用户失败："+createErr.Error())
		return
	}
	if created == nil {
		scimError(c, http.StatusConflict, "uniqueness: 无法生成唯一用户名")
		return
	}
	if err := h.userSvc.AssignRoles(created.ID, []uint64{role.ID}); err != nil {
		_ = h.userSvc.Delete(created.ID)
		scimError(c, http.StatusInternalServerError, "分配默认角色失败："+err.Error())
		return
	}
	if h.workspace != nil {
		_ = h.workspace.AddUserToDefaultWorkspace(created.ID)
	}
	if err := h.db.Model(&model.User{}).Where("id = ?", created.ID).Updates(map[string]interface{}{
		"scim_external_id": externalID,
		"scim_user_name":   userName,
	}).Error; err != nil {
		scimError(c, http.StatusInternalServerError, "保存 SCIM 映射失败")
		return
	}
	created.SCIMExternalID = externalID
	created.SCIMUserName = userName
	if active := req.Active; active != nil && !*active {
		status := int8(0)
		if updated, uerr := h.userSvc.Update(created.ID, "", "", "", &status); uerr == nil && updated != nil {
			created = updated
			created.SCIMExternalID, created.SCIMUserName = externalID, userName
		}
	}
	c.Header("Location", "/scim/v2/Users/"+strconv.FormatUint(created.ID, 10))
	scimRespond(c, http.StatusCreated, h.toSCIMUser(created))
}

type scimUserState struct {
	UserName    string
	ExternalID  string
	DisplayName string
	Formatted   string
	GivenName   string
	FamilyName  string
	Email       string
	Active      bool
}

func scimStateFromUser(u *model.User) scimUserState {
	return scimUserState{
		UserName:    scimUserNameOf(u),
		ExternalID:  u.SCIMExternalID,
		DisplayName: u.DisplayName,
		Formatted:   u.DisplayName,
		Email:       u.Email,
		Active:      u.Status == 1,
	}
}

func (h *SCIMHandler) applyUserState(c *gin.Context, u *model.User, st scimUserState) {
	email := strings.TrimSpace(st.Email)
	if err := validateSCIMEmail(email); err != nil {
		scimError(c, http.StatusBadRequest, "invalidValue: "+err.Error())
		return
	}
	userName := strings.TrimSpace(st.UserName)
	if userName == "" {
		scimError(c, http.StatusBadRequest, "invalidValue: userName 不能为空")
		return
	}
	display := strings.TrimSpace(st.DisplayName)
	if display == "" {
		display = strings.TrimSpace(st.Formatted)
	}
	if display == "" {
		display = strings.TrimSpace(strings.TrimSpace(st.GivenName) + " " + strings.TrimSpace(st.FamilyName))
	}
	if display == "" {
		display = u.DisplayName
	}
	display = truncateRunesStr(display, 64)
	externalID := strings.TrimSpace(st.ExternalID)

	// Uniqueness among SCIM-provisioned users (excluding this row).
	var clash model.User
	if err := h.db.Where("scim_user_name = ? AND id <> ?", userName, u.ID).First(&clash).Error; err == nil {
		scimError(c, http.StatusConflict, "uniqueness: userName 已被其他用户使用")
		return
	}
	if externalID != "" {
		if err := h.db.Where("scim_external_id = ? AND id <> ?", externalID, u.ID).First(&clash).Error; err == nil {
			scimError(c, http.StatusConflict, "uniqueness: externalId 已被其他用户使用")
			return
		}
	}

	emailChange := ""
	if !strings.EqualFold(email, u.Email) {
		emailChange = email
	}
	status := u.Status
	if st.Active {
		status = 1
	} else {
		status = 0
	}
	updated, err := h.userSvc.Update(u.ID, emailChange, display, "", &status)
	if err != nil {
		msg := err.Error()
		if strings.Contains(strings.ToLower(msg), "exists") || strings.Contains(strings.ToLower(msg), "duplicate") {
			scimError(c, http.StatusConflict, "uniqueness: "+msg)
			return
		}
		scimError(c, http.StatusInternalServerError, "更新用户失败："+msg)
		return
	}
	if err := h.db.Model(&model.User{}).Where("id = ?", u.ID).Updates(map[string]interface{}{
		"scim_external_id": externalID,
		"scim_user_name":   userName,
	}).Error; err != nil {
		scimError(c, http.StatusInternalServerError, "保存 SCIM 映射失败")
		return
	}
	if updated != nil {
		updated.SCIMExternalID = externalID
		updated.SCIMUserName = userName
		updated.Email = email
		updated.DisplayName = display
		updated.Status = status
		scimRespond(c, http.StatusOK, h.toSCIMUser(updated))
		return
	}
	u.SCIMExternalID, u.SCIMUserName, u.Email, u.DisplayName, u.Status = externalID, userName, email, display, status
	scimRespond(c, http.StatusOK, h.toSCIMUser(u))
}

func (h *SCIMHandler) ReplaceUser(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		scimError(c, http.StatusNotFound, "User not found")
		return
	}
	var u model.User
	if err := h.db.First(&u, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			scimError(c, http.StatusNotFound, "User not found")
			return
		}
		scimError(c, http.StatusInternalServerError, "failed to load user")
		return
	}
	var req scimUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		scimError(c, http.StatusBadRequest, "invalidRequest: "+err.Error())
		return
	}
	if strings.TrimSpace(req.UserName) == "" {
		scimError(c, http.StatusBadRequest, "invalidValue: userName 不能为空")
		return
	}
	emails, err := scimEmailsFromRaw(req.Emails)
	if err != nil {
		scimError(c, http.StatusBadRequest, "invalidValue: "+err.Error())
		return
	}
	email := pickSCIMEmail(emails)
	if email == "" && strings.Contains(req.UserName, "@") {
		email = strings.TrimSpace(req.UserName)
	}
	st := scimStateFromUser(&u)
	st.UserName = strings.TrimSpace(req.UserName)
	st.Email = email
	st.ExternalID = strings.TrimSpace(req.ExternalID)
	st.DisplayName = scimDisplayFromRequest(req)
	st.Formatted = st.DisplayName
	if req.Name != nil {
		st.Formatted = strings.TrimSpace(req.Name.Formatted)
		st.GivenName = strings.TrimSpace(req.Name.GivenName)
		st.FamilyName = strings.TrimSpace(req.Name.FamilyName)
	}
	if req.Active != nil {
		st.Active = *req.Active
	}
	h.applyUserState(c, &u, st)
}

func (h *SCIMHandler) PatchUser(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		scimError(c, http.StatusNotFound, "User not found")
		return
	}
	var u model.User
	if err := h.db.First(&u, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			scimError(c, http.StatusNotFound, "User not found")
			return
		}
		scimError(c, http.StatusInternalServerError, "failed to load user")
		return
	}
	var req scimPatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		scimError(c, http.StatusBadRequest, "invalidRequest: "+err.Error())
		return
	}
	if len(req.Operations) == 0 {
		scimError(c, http.StatusBadRequest, "invalidRequest: Operations 不能为空")
		return
	}
	st := scimStateFromUser(&u)
	if err := applySCIMUserPatchOps(&st, req.Operations); err != nil {
		scimError(c, http.StatusBadRequest, "invalidRequest: "+err.Error())
		return
	}
	h.applyUserState(c, &u, st)
}

func applySCIMUserPatchOps(st *scimUserState, ops []scimPatchOp) error {
	for _, op := range ops {
		action := strings.ToLower(strings.TrimSpace(op.Op))
		if action != "replace" && action != "add" {
			return fmt.Errorf("不支持的 PATCH 操作：%s", op.Op)
		}
		path := strings.ToLower(strings.TrimSpace(op.Path))
		switch {
		case path == "active":
			b, err := scimRawBool(op.Value)
			if err != nil {
				return errors.New("active 值必须为布尔值")
			}
			st.Active = b
		case path == "displayname":
			s, err := scimRawString(op.Value)
			if err != nil {
				return errors.New("displayName 值必须为字符串")
			}
			st.DisplayName = s
			st.Formatted = s
		case path == "username":
			s, err := scimRawString(op.Value)
			if err != nil || strings.TrimSpace(s) == "" {
				return errors.New("userName 值必须为非空字符串")
			}
			st.UserName = s
		case path == "externalid":
			s, err := scimRawString(op.Value)
			if err != nil {
				return errors.New("externalId 值必须为字符串")
			}
			st.ExternalID = s
		case path == "name" || strings.HasPrefix(path, "name."):
			if path == "name" {
				var nm scimName
				if err := json.Unmarshal(op.Value, &nm); err != nil {
					return errors.New("name 值格式无效")
				}
				applySCIMNamePatch(st, &nm)
				continue
			}
			s, err := scimRawString(op.Value)
			if err != nil {
				return errors.New("name 子属性值必须为字符串")
			}
			switch path {
			case "name.formatted":
				st.Formatted = s
				if s != "" {
					st.DisplayName = s
				}
			case "name.givenname":
				st.GivenName = s
			case "name.familyname":
				st.FamilyName = s
			default:
				return fmt.Errorf("不支持的 name 子属性：%s", op.Path)
			}
			if path != "name.formatted" {
				joined := strings.TrimSpace(strings.TrimSpace(st.GivenName) + " " + strings.TrimSpace(st.FamilyName))
				if joined != "" {
					st.DisplayName = joined
					st.Formatted = joined
				}
			}
		case path == "emails" || strings.HasPrefix(path, "emails"):
			emails, err := scimEmailsFromRaw(op.Value)
			if err != nil {
				return err
			}
			if len(emails) == 0 {
				return errors.New("emails 值不能为空")
			}
			st.Email = pickSCIMEmail(emails)
		case path == "":
			// Value is an object carrying attributes (common for Azure AD PATCH).
			var partial map[string]json.RawMessage
			if err := json.Unmarshal(op.Value, &partial); err != nil {
				return errors.New("PATCH value 格式无效")
			}
			for key, raw := range partial {
				switch strings.ToLower(key) {
				case "active":
					b, err := scimRawBool(raw)
					if err != nil {
						return errors.New("active 值必须为布尔值")
					}
					st.Active = b
				case "displayname":
					if s, err := scimRawString(raw); err == nil {
						st.DisplayName, st.Formatted = s, s
					} else {
						return errors.New("displayName 值必须为字符串")
					}
				case "username":
					s, err := scimRawString(raw)
					if err != nil || strings.TrimSpace(s) == "" {
						return errors.New("userName 值必须为非空字符串")
					}
					st.UserName = s
				case "externalid":
					if s, err := scimRawString(raw); err == nil {
						st.ExternalID = s
					} else {
						return errors.New("externalId 值必须为字符串")
					}
				case "emails":
					emails, err := scimEmailsFromRaw(raw)
					if err != nil || len(emails) == 0 {
						return errors.New("emails 值格式无效")
					}
					st.Email = pickSCIMEmail(emails)
				case "name":
					var nm scimName
					if err := json.Unmarshal(raw, &nm); err != nil {
						return errors.New("name 值格式无效")
					}
					applySCIMNamePatch(st, &nm)
				default:
					// Ignore read-only / unsupported paths rather than failing a
					// whole IdP sync for fields this service does not model.
				}
			}
		default:
			// Paths like emails[type eq "work"].value are handled above; anything
			// else unknown is ignored so vendor-specific PATCHes do not block sync.
		}
	}
	return nil
}

func applySCIMNamePatch(st *scimUserState, nm *scimName) {
	if strings.TrimSpace(nm.Formatted) != "" {
		st.Formatted = strings.TrimSpace(nm.Formatted)
		st.DisplayName = st.Formatted
	}
	if strings.TrimSpace(nm.GivenName) != "" {
		st.GivenName = strings.TrimSpace(nm.GivenName)
	}
	if strings.TrimSpace(nm.FamilyName) != "" {
		st.FamilyName = strings.TrimSpace(nm.FamilyName)
	}
	if strings.TrimSpace(nm.Formatted) == "" && (st.GivenName != "" || st.FamilyName != "") {
		joined := strings.TrimSpace(strings.TrimSpace(st.GivenName) + " " + strings.TrimSpace(st.FamilyName))
		st.DisplayName = joined
		st.Formatted = joined
	}
}

func scimRawString(raw json.RawMessage) (string, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s), nil
	}
	return "", errors.New("not a string")
}

func scimRawBool(raw json.RawMessage) (bool, error) {
	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		return b, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if v, ok := scimBoolValue(s); ok {
			return v, nil
		}
	}
	return false, errors.New("not a boolean")
}

func (h *SCIMHandler) DeleteUser(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		scimError(c, http.StatusNotFound, "User not found")
		return
	}
	var u model.User
	if err := h.db.First(&u, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			scimError(c, http.StatusNotFound, "User not found")
			return
		}
		scimError(c, http.StatusInternalServerError, "failed to load user")
		return
	}
	if err := h.userSvc.Delete(id); err != nil {
		scimError(c, http.StatusInternalServerError, "failed to delete user")
		return
	}
	c.Status(http.StatusNoContent)
}

// --- Groups endpoints ---

var scimGroupSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

func uniqueSCIMRoleName(db *gorm.DB, displayName string) string {
	slug := strings.Trim(scimGroupSlugRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(displayName)), "_"), "_")
	if slug == "" {
		slug = "group"
	}
	base := "scim_" + slug
	if len(base) > 28 {
		base = base[:28]
	}
	for i := 0; i < 30; i++ {
		name := base
		if i > 0 {
			name = fmt.Sprintf("%s_%d", base, i+1)
		}
		if len(name) > 32 {
			name = name[:32]
		}
		var count int64
		if err := db.Model(&model.Role{}).Where("name = ?", name).Count(&count).Error; err == nil && count == 0 {
			return name
		}
	}
	return base + "_" + strings.ToLower(uuid.NewString()[:4])
}

func (h *SCIMHandler) ListGroups(c *gin.Context) {
	f, err := parseSCIMFilter(c.Query("filter"))
	if err != nil {
		scimError(c, http.StatusBadRequest, "invalidFilter: "+err.Error())
		return
	}
	q, err := applySCIMGroupFilter(h.db.Model(&model.Role{}), f)
	if err != nil {
		scimError(c, http.StatusBadRequest, "invalidFilter: "+err.Error())
		return
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		scimError(c, http.StatusInternalServerError, "failed to count groups")
		return
	}
	startIndex, count := parseSCIMPaging(c)
	var roles []model.Role
	if err := q.Order("id ASC").Offset(startIndex - 1).Limit(count).Find(&roles).Error; err != nil {
		scimError(c, http.StatusInternalServerError, "failed to list groups")
		return
	}
	resources := make([]scimGroupResource, 0, len(roles))
	for i := range roles {
		resources = append(resources, h.toSCIMGroup(&roles[i]))
	}
	scimRespond(c, http.StatusOK, scimListResponse{
		Schemas:      []string{scimListSchema},
		TotalResults: total,
		StartIndex:   startIndex,
		ItemsPerPage: len(resources),
		Resources:    resources,
	})
}

func (h *SCIMHandler) GetGroup(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		scimError(c, http.StatusNotFound, "Group not found")
		return
	}
	var role model.Role
	if err := h.db.First(&role, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			scimError(c, http.StatusNotFound, "Group not found")
			return
		}
		scimError(c, http.StatusInternalServerError, "failed to load group")
		return
	}
	scimRespond(c, http.StatusOK, h.toSCIMGroup(&role))
}

func scimMemberIDs(members []scimGroupMember) ([]uint64, error) {
	seen := map[uint64]bool{}
	ids := make([]uint64, 0, len(members))
	for _, m := range members {
		id, err := strconv.ParseUint(strings.TrimSpace(m.Value), 10, 64)
		if err != nil || id == 0 {
			return nil, fmt.Errorf("成员 value 非法：%s", m.Value)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

func (h *SCIMHandler) syncGroupMembers(c *gin.Context, roleID uint64, ids []uint64) bool {
	// Validate every user exists before mutating membership.
	for _, id := range ids {
		var count int64
		if err := h.db.Model(&model.User{}).Where("id = ?", id).Count(&count).Error; err != nil || count == 0 {
			scimError(c, http.StatusBadRequest, fmt.Sprintf("成员用户不存在：%d", id))
			return false
		}
	}
	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("user_roles").Where("role_id = ?", roleID).Delete(nil).Error; err != nil {
			return err
		}
		for _, id := range ids {
			if err := addUserRole(tx, id, roleID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		scimError(c, http.StatusInternalServerError, "failed to update group members")
		return false
	}
	return true
}

func (h *SCIMHandler) CreateGroup(c *gin.Context) {
	var req scimGroupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		scimError(c, http.StatusBadRequest, "invalidRequest: "+err.Error())
		return
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" {
		scimError(c, http.StatusBadRequest, "invalidValue: displayName 不能为空")
		return
	}
	externalID := strings.TrimSpace(req.ExternalID)
	var existing model.Role
	if externalID != "" {
		if err := h.db.Where("scim_external_id = ?", externalID).First(&existing).Error; err == nil {
			scimError(c, http.StatusConflict, "uniqueness: externalId 已存在")
			return
		}
	}
	ids, err := scimMemberIDs(req.Members)
	if err != nil {
		scimError(c, http.StatusBadRequest, "invalidValue: "+err.Error())
		return
	}
	role := &model.Role{
		Name:           uniqueSCIMRoleName(h.db, displayName),
		DisplayName:    truncateRunesStr(displayName, 64),
		Description:    "由 SCIM 自动供应创建（默认无权限，可在角色管理中授权）",
		IsSystem:       0,
		SCIMExternalID: externalID,
	}
	if err := h.db.Create(role).Error; err != nil {
		if h.scimConflict(c, err.Error()) {
			return
		}
		scimError(c, http.StatusInternalServerError, "failed to create group")
		return
	}
	if len(ids) > 0 {
		if !h.syncGroupMembers(c, role.ID, ids) {
			_ = h.db.Delete(&model.Role{}, role.ID).Error
			return
		}
	}
	c.Header("Location", "/scim/v2/Groups/"+strconv.FormatUint(role.ID, 10))
	scimRespond(c, http.StatusCreated, h.toSCIMGroup(role))
}

func (h *SCIMHandler) ReplaceGroup(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		scimError(c, http.StatusNotFound, "Group not found")
		return
	}
	var role model.Role
	if err := h.db.First(&role, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			scimError(c, http.StatusNotFound, "Group not found")
			return
		}
		scimError(c, http.StatusInternalServerError, "failed to load group")
		return
	}
	body, err := c.GetRawData()
	if err != nil {
		scimError(c, http.StatusBadRequest, "invalidRequest: cannot read body")
		return
	}
	var req scimGroupRequest
	if err := json.Unmarshal(body, &req); err != nil {
		scimError(c, http.StatusBadRequest, "invalidRequest: "+err.Error())
		return
	}
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(body, &raw)
	_, membersPresent := raw["members"]
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" {
		displayName = role.DisplayName
	}
	externalID := role.SCIMExternalID
	if _, ok := raw["externalId"]; ok {
		externalID = strings.TrimSpace(req.ExternalID)
	}
	if externalID != "" {
		var clash model.Role
		if err := h.db.Where("scim_external_id = ? AND id <> ?", externalID, role.ID).First(&clash).Error; err == nil {
			scimError(c, http.StatusConflict, "uniqueness: externalId 已存在")
			return
		}
	}
	if err := h.db.Model(&model.Role{}).Where("id = ?", role.ID).Updates(map[string]interface{}{
		"display_name":     truncateRunesStr(displayName, 64),
		"scim_external_id": externalID,
	}).Error; err != nil {
		scimError(c, http.StatusInternalServerError, "failed to update group")
		return
	}
	role.DisplayName = truncateRunesStr(displayName, 64)
	role.SCIMExternalID = externalID
	if membersPresent {
		ids, merr := scimMemberIDs(req.Members)
		if merr != nil {
			scimError(c, http.StatusBadRequest, "invalidValue: "+merr.Error())
			return
		}
		if !h.syncGroupMembers(c, role.ID, ids) {
			return
		}
	}
	scimRespond(c, http.StatusOK, h.toSCIMGroup(&role))
}

func (h *SCIMHandler) PatchGroup(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		scimError(c, http.StatusNotFound, "Group not found")
		return
	}
	var role model.Role
	if err := h.db.First(&role, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			scimError(c, http.StatusNotFound, "Group not found")
			return
		}
		scimError(c, http.StatusInternalServerError, "failed to load group")
		return
	}
	var req scimPatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		scimError(c, http.StatusBadRequest, "invalidRequest: "+err.Error())
		return
	}
	if len(req.Operations) == 0 {
		scimError(c, http.StatusBadRequest, "invalidRequest: Operations 不能为空")
		return
	}
	displayName := role.DisplayName
	externalID := role.SCIMExternalID
	removeRe := regexp.MustCompile(`(?i)^members\[value\s+eq\s+"?(\d+)"?\]$`)
	for _, op := range req.Operations {
		action := strings.ToLower(strings.TrimSpace(op.Op))
		path := strings.TrimSpace(op.Path)
		lowerPath := strings.ToLower(path)
		if action != "add" && action != "replace" && action != "remove" {
			scimError(c, http.StatusBadRequest, "invalidRequest: 不支持的 PATCH 操作 "+op.Op)
			return
		}
		switch {
		case lowerPath == "displayname":
			s, err := scimRawString(op.Value)
			if err != nil || strings.TrimSpace(s) == "" {
				scimError(c, http.StatusBadRequest, "invalidValue: displayName 值非法")
				return
			}
			displayName = s
		case lowerPath == "externalid":
			s, err := scimRawString(op.Value)
			if err != nil {
				scimError(c, http.StatusBadRequest, "invalidValue: externalId 值非法")
				return
			}
			externalID = s
		case lowerPath == "members":
			switch action {
			case "add":
				ids, err := scimMemberIDsFromPatch(op.Value)
				if err != nil {
					scimError(c, http.StatusBadRequest, "invalidValue: "+err.Error())
					return
				}
				for _, uid := range ids {
					var count int64
					if err := h.db.Model(&model.User{}).Where("id = ?", uid).Count(&count).Error; err != nil || count == 0 {
						scimError(c, http.StatusBadRequest, fmt.Sprintf("成员用户不存在：%d", uid))
						return
					}
					if err := addUserRole(h.db, uid, role.ID); err != nil {
						scimError(c, http.StatusInternalServerError, "failed to add group member")
						return
					}
				}
			case "replace":
				ids, err := scimMemberIDsFromPatch(op.Value)
				if err != nil {
					scimError(c, http.StatusBadRequest, "invalidValue: "+err.Error())
					return
				}
				if !h.syncGroupMembers(c, role.ID, ids) {
					return
				}
			case "remove":
				ids, err := scimMemberIDsFromPatch(op.Value)
				if err != nil {
					scimError(c, http.StatusBadRequest, "invalidValue: "+err.Error())
					return
				}
				for _, uid := range ids {
					if err := h.db.Exec("DELETE FROM user_roles WHERE role_id = ? AND user_id = ?", role.ID, uid).Error; err != nil {
						scimError(c, http.StatusInternalServerError, "failed to remove group member")
						return
					}
				}
			}
		case lowerPath == "":
			// Value is an object with attributes (Azure AD style PATCH).
			var partial map[string]json.RawMessage
			if err := json.Unmarshal(op.Value, &partial); err != nil {
				scimError(c, http.StatusBadRequest, "invalidRequest: PATCH value 格式无效")
				return
			}
			for key, rawVal := range partial {
				switch strings.ToLower(key) {
				case "displayname":
					if s, err := scimRawString(rawVal); err == nil && strings.TrimSpace(s) != "" {
						displayName = s
					} else {
						scimError(c, http.StatusBadRequest, "invalidValue: displayName 值非法")
						return
					}
				case "externalid":
					if s, err := scimRawString(rawVal); err == nil {
						externalID = s
					} else {
						scimError(c, http.StatusBadRequest, "invalidValue: externalId 值非法")
						return
					}
				case "members":
					ids, err := scimMemberIDsFromPatch(rawVal)
					if err != nil {
						scimError(c, http.StatusBadRequest, "invalidValue: "+err.Error())
						return
					}
					switch action {
					case "add":
						for _, uid := range ids {
							if err := addUserRole(h.db, uid, role.ID); err != nil {
								scimError(c, http.StatusInternalServerError, "failed to add group member")
								return
							}
						}
					default:
						if !h.syncGroupMembers(c, role.ID, ids) {
							return
						}
					}
				}
			}
		default:
			if m := removeRe.FindStringSubmatch(path); m != nil {
				if action != "remove" {
					scimError(c, http.StatusBadRequest, "invalidRequest: members[value eq ...] 仅支持 remove")
					return
				}
				uid, _ := strconv.ParseUint(m[1], 10, 64)
				if err := h.db.Exec("DELETE FROM user_roles WHERE role_id = ? AND user_id = ?", role.ID, uid).Error; err != nil {
					scimError(c, http.StatusInternalServerError, "failed to remove group member")
					return
				}
				continue
			}
			// Ignore unknown read-only fields (e.g. meta.resourceType).
		}
	}
	if strings.TrimSpace(displayName) == "" {
		displayName = role.DisplayName
	}
	if externalID != "" {
		var clash model.Role
		if err := h.db.Where("scim_external_id = ? AND id <> ?", externalID, role.ID).First(&clash).Error; err == nil {
			scimError(c, http.StatusConflict, "uniqueness: externalId 已存在")
			return
		}
	}
	if err := h.db.Model(&model.Role{}).Where("id = ?", role.ID).Updates(map[string]interface{}{
		"display_name":     truncateRunesStr(displayName, 64),
		"scim_external_id": externalID,
	}).Error; err != nil {
		scimError(c, http.StatusInternalServerError, "failed to update group")
		return
	}
	role.DisplayName = truncateRunesStr(displayName, 64)
	role.SCIMExternalID = externalID
	scimRespond(c, http.StatusOK, h.toSCIMGroup(&role))
}

func scimMemberIDsFromPatch(raw json.RawMessage) ([]uint64, error) {
	// Accept either an array of member objects [{value:"1"}] or a single object.
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var arr []scimGroupMember
	if err := json.Unmarshal(raw, &arr); err == nil {
		return scimMemberIDs(arr)
	}
	var one scimGroupMember
	if err := json.Unmarshal(raw, &one); err == nil && one.Value != "" {
		return scimMemberIDs([]scimGroupMember{one})
	}
	return nil, errors.New("members 值格式无效")
}

func (h *SCIMHandler) DeleteGroup(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		scimError(c, http.StatusNotFound, "Group not found")
		return
	}
	var role model.Role
	if err := h.db.First(&role, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			scimError(c, http.StatusNotFound, "Group not found")
			return
		}
		scimError(c, http.StatusInternalServerError, "failed to load group")
		return
	}
	if role.IsSystem == 1 {
		scimError(c, http.StatusForbidden, "mutability: 系统内置角色不可通过 SCIM 删除")
		return
	}
	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM user_roles WHERE role_id = ?", role.ID).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM role_permissions WHERE role_id = ?", role.ID).Error; err != nil {
			return err
		}
		return tx.Delete(&model.Role{}, role.ID).Error
	})
	if err != nil {
		scimError(c, http.StatusInternalServerError, "failed to delete group")
		return
	}
	c.Status(http.StatusNoContent)
}
