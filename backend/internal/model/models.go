package model

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// User represents an admin user account.
type User struct {
	ID           uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	Username     string `gorm:"size:32;uniqueIndex:uk_username;not null" json:"username"`
	Email        string `gorm:"size:128;uniqueIndex:uk_email;not null" json:"email"`
	PasswordHash string `gorm:"size:255;not null" json:"-"`
	DisplayName  string `gorm:"size:64" json:"display_name"`
	// OIDCSubject / OIDCIssuer bind an external OIDC identity (issuer + subject)
	// to this admin account for SSO login (v1.17). Empty = password-only account.
	OIDCSubject string `gorm:"column:oidc_subject;size:255;not null;default:''" json:"-"`
	OIDCIssuer  string `gorm:"column:oidc_issuer;size:255;not null;default:''" json:"-"`
	// SAMLSubject / SAMLIssuer bind a SAML 2.0 identity (IdP entityID + NameID)
	// to this admin account for SSO login (v1.21). Empty = not bound.
	SAMLSubject string `gorm:"column:saml_subject;size:255;not null;default:''" json:"-"`
	SAMLIssuer  string `gorm:"column:saml_issuer;size:255;not null;default:''" json:"-"`
	// SCIMExternalID is the IdP-side externalId used by SCIM 2.0 provisioning
	// to keep user records idempotent across rename attempts (v1.21).
	SCIMExternalID string `gorm:"column:scim_external_id;size:128;not null;default:''" json:"-"`
	// SCIMUserName stores the IdP-supplied SCIM userName (often an email/UPN),
	// which can differ from the local username constraints (v1.21).
	SCIMUserName string `gorm:"column:scim_user_name;size:255;not null;default:''" json:"-"`
	AvatarURL    string `gorm:"size:512" json:"avatar_url"`
	Status       int8   `gorm:"default:1;not null" json:"status"`
	// TotpSecret is the base32 TOTP shared secret; non-empty = 2FA enabled.
	// Never serialised. TotpEnabled is computed for the UI.
	TotpSecret  string `gorm:"size:64" json:"-"`
	TotpEnabled bool   `gorm:"-" json:"totp_enabled"`
	// RoleIDs is the set of roles bound to this user. It is not a column on
	// `users`; the repository loads it from user_roles. It exists so the API can
	// return the current assignment: without it the admin UI received no roles at
	// all, rendered an empty multi-select and then re-submitted that empty set,
	// silently stripping every role from the edited account (P0 #1).
	RoleIDs []uint64 `gorm:"-" json:"role_ids,omitempty"`
	// RoleNames is the display counterpart of RoleIDs.
	RoleNames   []string       `gorm:"-" json:"roles,omitempty"`
	LastLoginAt *time.Time     `json:"last_login_at"`
	LastLoginIP string         `gorm:"size:45" json:"last_login_ip"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `gorm:"index:idx_deleted_at" json:"-"`
}

func (User) TableName() string { return "users" }

// Role represents a permission role.
type Role struct {
	ID          uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	Name        string `gorm:"size:32;uniqueIndex:uk_name;not null" json:"name"`
	DisplayName string `gorm:"size:64;not null" json:"display_name"`
	Description string `gorm:"size:255" json:"description"`
	IsSystem    int8   `gorm:"default:0;not null" json:"is_system"`
	// SCIMExternalID lets a SCIM Group created by an IdP be looked up by the
	// IdP's own externalId (v1.21). Empty for locally managed roles.
	SCIMExternalID string    `gorm:"column:scim_external_id;size:128;not null;default:''" json:"-"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	// Permissions is the role's permission codes as `resource.action` strings.
	// Not a column: loaded on demand. The admin UI keys its permission tree by
	// these strings, so returning them is what lets the edit dialog show the
	// current grants (and, before #21, what it silently never received).
	Permissions []string `gorm:"-" json:"permissions,omitempty"`
}

func (Role) TableName() string { return "roles" }

// Permission represents an action on a resource.
type Permission struct {
	ID          uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	Resource    string `gorm:"size:64;not null;uniqueIndex:uk_resource_action" json:"resource"`
	Action      string `gorm:"size:32;not null;uniqueIndex:uk_resource_action" json:"action"`
	Description string `gorm:"size:255" json:"description"`
}

func (Permission) TableName() string { return "permissions" }

// RolePermission is the join table between roles and permissions.
type RolePermission struct {
	RoleID       uint64 `gorm:"primaryKey" json:"role_id"`
	PermissionID uint64 `gorm:"primaryKey" json:"permission_id"`
}

func (RolePermission) TableName() string { return "role_permissions" }

// UserRole is the join table between users and roles.
type UserRole struct {
	UserID uint64 `gorm:"primaryKey" json:"user_id"`
	RoleID uint64 `gorm:"primaryKey" json:"role_id"`
}

func (UserRole) TableName() string { return "user_roles" }

// Member is a public-facing registered user (lives in the public frontend DB,
// separate from the admin `users` table).
type Member struct {
	ID           uint64     `gorm:"primaryKey;autoIncrement" json:"id"`
	Username     string     `gorm:"size:32;uniqueIndex:uk_username;not null" json:"username"`
	Email        string     `gorm:"size:128;uniqueIndex:uk_email;not null" json:"email"`
	PasswordHash string     `gorm:"size:255;not null" json:"-"`
	Status       int8       `gorm:"default:1;not null" json:"status"`
	LastLoginAt  *time.Time `json:"last_login_at"`
	LastLoginIP  string     `gorm:"size:45" json:"last_login_ip"`
	TokenVersion int        `gorm:"default:0;not null" json:"token_version"`
	// TotpSecret stores the encrypted base32 TOTP secret (never serialized).
	TotpSecret        string     `gorm:"size:255" json:"-"`
	TotpEnabled       int8       `gorm:"default:0;not null" json:"totp_enabled"`
	TotpRecoveryCodes string     `gorm:"type:text" json:"-"`
	TotpEnabledAt     *time.Time `json:"totp_enabled_at,omitempty"`
	EmailVerified     int8       `gorm:"default:0;not null" json:"email_verified"`
	// Phone / PhoneVerified back SMS registration (v1.33). Phone is stored in
	// normalised 11-digit mainland form; a member registered by phone has
	// PhoneVerified=1 and a placeholder Email (`sms_<phone>@phone.invalid`).
	Phone           string     `gorm:"size:20;index:idx_members_phone;not null;default:''" json:"phone"`
	PhoneVerified   int8       `gorm:"default:0;not null" json:"phone_verified"`
	VerifyToken     string     `gorm:"size:64" json:"-"`
	VerifyExpiresAt *time.Time `json:"-"`
	ResetToken      string     `gorm:"size:64" json:"-"`
	ResetExpiresAt  *time.Time `json:"-"`
	CreatedAt       time.Time  `json:"created_at"`
}

func (Member) TableName() string { return "members" }

// MemberSession is one login session/device of a public member. SessionID is
// the JWT jti; revoking the row (revoked_at set) invalidates that device's
// token immediately in both Go middleware and the PHP member frontend.
type MemberSession struct {
	ID           uint64     `gorm:"primaryKey;autoIncrement" json:"id"`
	MemberID     uint64     `gorm:"index;not null" json:"member_id"`
	SessionID    string     `gorm:"size:64;uniqueIndex;not null" json:"-"`
	IP           string     `gorm:"size:45" json:"ip"`
	UserAgent    string     `gorm:"size:255" json:"user_agent"`
	Device       string     `gorm:"size:64" json:"device"`
	CreatedAt    time.Time  `json:"created_at"`
	LastActiveAt time.Time  `json:"last_active_at"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
}

func (MemberSession) TableName() string { return "member_sessions" }

// AdminSession records one administrator login for device/session management.
// SessionID is embedded in the access & refresh JWTs as the "sid" claim;
// revoking the row makes the auth middleware reject that login immediately and
// stops the refresh token from minting new tokens.
type AdminSession struct {
	ID           uint64     `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID       uint64     `gorm:"index;not null" json:"user_id"`
	SessionID    string     `gorm:"size:64;uniqueIndex;not null" json:"-"`
	AccessJTI    string     `gorm:"size:64" json:"-"`
	RefreshJTI   string     `gorm:"size:64" json:"-"`
	IP           string     `gorm:"size:45" json:"ip"`
	UserAgent    string     `gorm:"size:255" json:"user_agent"`
	Device       string     `gorm:"size:64" json:"device"`
	CreatedAt    time.Time  `json:"created_at"`
	LastActiveAt time.Time  `json:"last_active_at"`
	ExpiresAt    time.Time  `json:"expires_at"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
	RevokedBy    *uint64    `json:"revoked_by,omitempty"`
	RevokeReason string     `gorm:"size:32" json:"revoke_reason,omitempty"`
}

func (AdminSession) TableName() string { return "admin_sessions" }

// ViolationReview records a blocked URL submission for manual review. Lives in
// the public frontend DB alongside members.
type ViolationReview struct {
	ID  uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	URL string `gorm:"type:text;not null" json:"url"`
	// UID is the reported short code when the row comes from the public abuse
	// report form (source=report); empty for automatic rule hits.
	UID string `gorm:"size:64;index" json:"uid"`
	// Detail and Contact carry the reporter's description and optional contact;
	// only filled by report.php, never echoed back to the reporter.
	Detail     string     `gorm:"size:500" json:"detail"`
	Contact    string     `gorm:"size:128" json:"contact"`
	Reason     string     `gorm:"size:64;default:''" json:"reason"`
	IP         string     `gorm:"size:45" json:"ip"`
	Source     string     `gorm:"size:16;default:api" json:"source"`
	Reviewed   int8       `gorm:"default:0;not null" json:"reviewed"`
	ReviewedAt *time.Time `json:"reviewed_at"`
	Note       string     `gorm:"size:255" json:"note"`
	// Ticket is the reporter-facing query code (random, unguessable). It is
	// issued by report.php at submission time and is the only credential a
	// reporter needs to look up the outcome; it is never derived from the row id.
	Ticket string `gorm:"size:32;index:uniq_ticket" json:"ticket"`
	// FeedbackResult / FeedbackNote / FeedbackAt are the outward answer to the
	// reporter (removed | dismissed | need_info). They are kept separate from
	// Note, which stays an internal moderation memo and is never shown publicly.
	FeedbackResult string     `gorm:"size:32;default:''" json:"feedback_result"`
	FeedbackNote   string     `gorm:"size:500;default:''" json:"feedback_note"`
	FeedbackAt     *time.Time `json:"feedback_at"`
	// NotifyStatus tracks the optional "tell the reporter by email" step:
	// "" (not requested) / pending / sent / failed / skipped.
	NotifyStatus string     `gorm:"size:16;default:''" json:"notify_status"`
	NotifyAt     *time.Time `json:"notify_at"`
	// NotifyError explains a failed/skipped notification for admins only; the
	// public lookup never returns it.
	NotifyError string    `gorm:"size:255;default:''" json:"notify_error"`
	CreatedAt   time.Time `json:"created_at"`
}

func (ViolationReview) TableName() string { return "violation_reviews" }

// ShortUrl represents a shortened URL record.
type ShortUrl struct {
	ID          uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	WorkspaceID uint64 `gorm:"not null;default:1;index:idx_short_urls_workspace" json:"workspace_id"`
	UID         string `gorm:"size:64;uniqueIndex:uk_uid;not null" json:"uid"`
	LongURL     string `gorm:"type:text;not null" json:"long_url"`
	// URLHash is MD5(long_url + 0x1F + owner scope). It is unique per owner
	// instead of globally unique, so the same URL can back one link per member
	// (each with its own expiry/password) while dedup no longer depends on a
	// bare MD5 of the URL.
	URLHash string `gorm:"size:32;uniqueIndex:uk_url_hash;not null" json:"url_hash"`
	Title   string `gorm:"size:255" json:"title"`
	// GroupName is the optional member-side group/tag used to organise links.
	GroupName  string     `gorm:"size:64" json:"group_name"`
	CategoryID *uint64    `json:"category_id"`
	DomainID   *uint64    `gorm:"index" json:"domain_id"`
	Clicks     uint32     `gorm:"default:0;not null" json:"clicks"`
	Status     int8       `gorm:"default:1;not null" json:"status"`
	ExpireAt   *time.Time `json:"expire_at"`
	// StartAt delays activation: NULL means the link is live immediately; a
	// future value answers 403 "尚未生效" on both redirect paths until reached.
	StartAt *time.Time `gorm:"index" json:"start_at"`
	// MaxVisits caps total redirects (NULL = unlimited; 1 = one-time link).
	// VisitCount is incremented atomically on each successful redirect.
	MaxVisits  *uint32 `json:"max_visits"`
	VisitCount uint32  `gorm:"default:0;not null" json:"visit_count"`
	// ForwardQuery appends the visitor's query string to the redirect target
	// (parameters already on the target win). v1.19.
	ForwardQuery bool `gorm:"column:forward_query;not null;default:false" json:"forward_query"`
	// ForwardPath appends any extra path segments after the short code to the
	// redirect target (v1.28), e.g. /abc123/docs/guide -> <target>/docs/guide.
	ForwardPath bool `gorm:"column:forward_path;not null;default:false" json:"forward_path"`
	// Per-link Open Graph overrides served to link-preview crawlers (v1.19).
	OGTitle       string `gorm:"column:og_title;size:120;not null;default:''" json:"og_title"`
	OGDescription string `gorm:"column:og_description;size:255;not null;default:''" json:"og_description"`
	OGImage       string `gorm:"column:og_image;size:2048;not null;default:''" json:"og_image"`
	// IsDemo marks links created by the one-click demo data generator (v1.20).
	// The cleanup endpoint only removes rows with is_demo=1 in the caller's
	// workspace, so seeded examples can always be removed without touching real
	// links.
	IsDemo bool `gorm:"column:is_demo;not null;default:false" json:"is_demo"`
	// ConvTrack appends a per-click attribution id (dwz_cid) to the redirect
	// target so the destination page can report conversion events back to
	// /public/api/v1/conversions (v1.21).
	ConvTrack bool `gorm:"column:conv_track;not null;default:false" json:"conv_track"`
	// v1.31 marketing loop: interstitial page (countdown + pixels) and
	// optional public read-only statistics share token.
	InterstitialEnabled bool          `gorm:"column:interstitial_enabled;not null;default:false" json:"interstitial_enabled"`
	InterstitialTitle   string        `gorm:"column:interstitial_title;size:120;not null;default:''" json:"interstitial_title"`
	InterstitialMessage string        `gorm:"column:interstitial_message;size:255;not null;default:''" json:"interstitial_message"`
	InterstitialDelay   int           `gorm:"column:interstitial_delay;not null;default:3" json:"interstitial_delay"`
	Pixels              LinkPixelList `gorm:"column:pixels;size:4096;not null;default:''" json:"pixels,omitempty"`
	PublicStatsToken    string        `gorm:"column:public_stats_token;size:64;not null;default:''" json:"public_stats_token,omitempty"`
	// Notes is the free-form internal memo shown only in the console (v1.32).
	Notes string `gorm:"column:notes;size:500;not null;default:''" json:"notes"`
	// PasswordHash is the bcrypt hash of the optional access password; never
	// serialised. HasPassword is computed for the UI (lock indicator).
	PasswordHash string `gorm:"size:255" json:"-"`
	HasPassword  bool   `gorm:"-" json:"has_password"`
	// ShortURL is the absolute, copy-ready address of this link. A link may live
	// on its own bound domain, which the client cannot know from uid alone, so
	// the service fills it in (see ShortUrlService.FillShortURLs). It is never
	// guessed on the client: the admin UI used to fall back to a hard-coded
	// third-party host, which made every copied link point at someone else's
	// domain (#30).
	ShortURL string `gorm:"-" json:"short_url"`
	// Tags are the workspace-scoped labels attached to this link (v1.40). The
	// service hydrates them after list/detail queries; GORM never auto-preloads
	// the many-to-many join, so the field stays out of the schema.
	Tags      []TagBrief `gorm:"-" json:"tags"`
	CreatedBy *uint64    `json:"created_by"`
	MemberID  *uint64    `gorm:"index" json:"member_id"`
	Source    string     `gorm:"size:16;default:web;not null" json:"source"`
	// APIKeyID records which API key created the link, so the public API can
	// scope list/read/delete/renew to the key that owns the record.
	APIKeyID *uint64 `gorm:"index" json:"api_key_id"`
	// ClaimTokenHash is the SHA-256 of the one-time token issued when an
	// anonymous visitor creates a guest link through the PHP frontend. It is the
	// only proof accepted by the member claim endpoint (never the public uid),
	// and is cleared once the link is claimed. Never serialised.
	ClaimTokenHash string     `gorm:"size:64" json:"-"`
	IP             string     `gorm:"size:45" json:"ip"`
	ReminderSentAt *time.Time `json:"reminder_sent_at"`
	// Health check state (P1-5). Only observes the destination URL; a broken
	// link is flagged for manual review and never disabled automatically.
	HealthStatus     string         `gorm:"size:16;default:unknown;not null" json:"health_status"`
	HealthHTTPStatus int            `gorm:"default:0;not null" json:"health_http_status"`
	HealthError      string         `gorm:"size:255;default:'';not null" json:"health_error"`
	HealthFinalURL   string         `gorm:"size:1024;default:'';not null" json:"health_final_url"`
	HealthFailCount  int            `gorm:"default:0;not null" json:"health_fail_count"`
	HealthCheckedAt  *time.Time     `json:"health_checked_at"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
	DeletedAt        gorm.DeletedAt `gorm:"index" json:"-"`
}

func (ShortUrl) TableName() string { return "short_urls" }

// UrlCategory represents a grouping for short URLs.
type UrlCategory struct {
	ID        uint64         `gorm:"primaryKey;autoIncrement" json:"id"`
	Name      string         `gorm:"size:64;not null" json:"name"`
	Color     string         `gorm:"size:7" json:"color"`
	SortOrder int            `gorm:"default:0;not null" json:"sort_order"`
	CreatedBy uint64         `gorm:"not null" json:"created_by"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

func (UrlCategory) TableName() string { return "url_categories" }

// TagBrief is the compact label shape embedded in link payloads (v1.40).
type TagBrief struct {
	ID    uint64 `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Tag is a workspace-scoped label that can be attached to many short links
// (v1.40). LinkCount is computed for tag-management listings, never stored.
type Tag struct {
	ID          uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	WorkspaceID uint64    `gorm:"not null;default:1;index:idx_tags_workspace" json:"workspace_id"`
	Name        string    `gorm:"size:32;not null" json:"name"`
	Color       string    `gorm:"size:16;not null;default:''" json:"color"`
	LinkCount   int64     `gorm:"-" json:"link_count"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (Tag) TableName() string { return "tags" }

// ShortUrlTag is one association row between a short link and a tag (v1.40).
// The table has no foreign keys (short_urls is RANGE-partitioned); cleanup is
// handled by the tag/link services and the member hard-purge cleanup.
type ShortUrlTag struct {
	ShortURLID uint64    `gorm:"primaryKey;column:short_url_id" json:"short_url_id"`
	TagID      uint64    `gorm:"primaryKey;column:tag_id" json:"tag_id"`
	CreatedAt  time.Time `json:"created_at"`
}

func (ShortUrlTag) TableName() string { return "short_url_tags" }

// ClickLog represents a single click event on a short URL.
type ClickLog struct {
	ID         uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	ShortUrlID uint64 `gorm:"not null" json:"short_url_id"`
	IP         string `gorm:"size:45;not null" json:"ip"`
	UserAgent  string `gorm:"size:512" json:"user_agent"`
	Referer    string `gorm:"size:512" json:"referer"`
	Country    string `gorm:"size:2" json:"country"`
	// Province / City are the GeoIP region names resolved from the raw IP at
	// click time (v1.31). They stay empty when the ip2region db has no value.
	Province string `gorm:"column:province;size:64;not null;default:''" json:"province,omitempty"`
	City     string `gorm:"column:city;size:64;not null;default:''" json:"city,omitempty"`
	// ClickID is the attribution token appended to conversion-tracked redirects
	// (dwz_cid). Empty for ordinary links and legacy rows (v1.21).
	ClickID string `gorm:"column:click_id;size:32;not null;default:''" json:"click_id,omitempty"`
	// UTM snapshot of the final redirect target at click time (v1.39). Only
	// new clicks carry values; historical rows stay empty (shown as 未标记).
	UTMSource   string `gorm:"column:utm_source;size:128;not null;default:''" json:"utm_source,omitempty"`
	UTMMedium   string `gorm:"column:utm_medium;size:128;not null;default:''" json:"utm_medium,omitempty"`
	UTMCampaign string `gorm:"column:utm_campaign;size:128;not null;default:''" json:"utm_campaign,omitempty"`
	UTMTerm     string `gorm:"column:utm_term;size:128;not null;default:''" json:"utm_term,omitempty"`
	UTMContent  string `gorm:"column:utm_content;size:128;not null;default:''" json:"utm_content,omitempty"`
	// IsBot marks automated traffic (crawlers, link previews, monitors, scripted
	// clients). Rows stay for transparency/audit but every stats query filters
	// is_bot = 0 and bot clicks never bump short_urls.clicks or visit caps.
	IsBot     bool      `gorm:"column:is_bot;not null;default:false" json:"is_bot"`
	CreatedAt time.Time `json:"created_at"`
}

func (ClickLog) TableName() string { return "click_logs" }

// AuditLog represents an audit trail entry.
type AuditLog struct {
	ID          uint64  `gorm:"primaryKey;autoIncrement" json:"id"`
	WorkspaceID uint64  `gorm:"not null;default:1;index:idx_audit_logs_workspace" json:"workspace_id"`
	UserID      *uint64 `json:"user_id"`
	Action      string  `gorm:"size:64;not null" json:"action"`
	Resource    string  `gorm:"size:64" json:"resource"`
	ResourceID  string  `gorm:"size:64" json:"resource_id"`
	// Detail is a JSON snapshot of what the action changed. It is a pointer so an
	// action without a snapshot stores SQL NULL: the column is typed json, and
	// writing "" into it fails at the DB level, which used to silently swallow
	// the whole audit row (#24).
	Detail    *json.RawMessage `gorm:"type:json" json:"detail"`
	IP        string           `gorm:"size:45;not null" json:"ip"`
	UserAgent string           `gorm:"size:255" json:"user_agent"`
	CreatedAt time.Time        `json:"created_at"`
}

func (AuditLog) TableName() string { return "audit_logs" }

// SystemConfig represents a key-value system configuration entry.
type SystemConfig struct {
	ID          uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	ConfigKey   string    `gorm:"size:64;uniqueIndex:uk_key;not null" json:"config_key"`
	ConfigValue string    `gorm:"type:text;not null" json:"config_value"`
	ValueType   string    `gorm:"size:16;default:string;not null" json:"value_type"`
	Description string    `gorm:"size:255" json:"description"`
	IsPublic    int8      `gorm:"default:0;not null" json:"is_public"`
	UpdatedBy   *uint64   `json:"updated_by"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (SystemConfig) TableName() string { return "system_configs" }

// SystemConfigHistory is one changed key of a config save, used to show a
// change log and to roll a single key back to its previous value.
type SystemConfigHistory struct {
	ID        uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	ConfigKey string    `gorm:"size:64;not null" json:"config_key"`
	OldValue  string    `gorm:"type:text;not null" json:"old_value"`
	NewValue  string    `gorm:"type:text;not null" json:"new_value"`
	UpdatedBy *uint64   `json:"updated_by"`
	CreatedAt time.Time `json:"created_at"`
}

func (SystemConfigHistory) TableName() string { return "system_config_histories" }

// ApiKey represents an API key for external access.
type ApiKey struct {
	ID          uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	WorkspaceID uint64 `gorm:"not null;default:1;index:idx_api_keys_workspace" json:"workspace_id"`
	UserID      uint64 `gorm:"not null" json:"user_id"`
	Name        string `gorm:"size:64;not null" json:"name"`
	KeyPrefix   string `gorm:"size:8;not null" json:"key_prefix"`
	KeyHash     string `gorm:"size:64;uniqueIndex:uk_key_hash;not null" json:"-"`
	Permissions string `gorm:"type:json" json:"permissions"`
	// AllowedIPs is an optional comma-separated IP / CIDR allow-list. Empty
	// means the key may be used from any address.
	AllowedIPs string         `gorm:"type:text" json:"allowed_ips"`
	RateLimit  int            `gorm:"default:100;not null" json:"rate_limit"`
	LastUsedAt *time.Time     `json:"last_used_at"`
	ExpiresAt  *time.Time     `json:"expires_at"`
	Status     int8           `gorm:"default:1;not null" json:"status"`
	CreatedAt  time.Time      `json:"created_at"`
	DeletedAt  gorm.DeletedAt `gorm:"index" json:"-"`
}

func (ApiKey) TableName() string { return "api_keys" }

// WebhookSub is a webhook subscription for outbound event notifications.
type WebhookSub struct {
	ID              uint64         `gorm:"primaryKey;autoIncrement" json:"id"`
	WorkspaceID     uint64         `gorm:"not null;default:1;index:idx_webhooks_workspace" json:"workspace_id"`
	Name            string         `gorm:"size:64;not null" json:"name"`
	URL             string         `gorm:"size:512;not null" json:"url"`
	Events          string         `gorm:"type:json;not null" json:"events"` // JSON array of event names
	Secret          string         `gorm:"size:64" json:"-"`
	SecretRotatedAt *time.Time     `json:"secret_rotated_at"`
	Status          int8           `gorm:"default:1;not null" json:"status"`
	CreatedBy       *uint64        `json:"created_by"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `gorm:"index" json:"-"`
}

func (WebhookSub) TableName() string { return "webhooks" }

// WebhookDelivery records an outbound webhook delivery attempt.
type WebhookDelivery struct {
	ID             uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	WebhookID      uint64    `gorm:"not null" json:"webhook_id"`
	Event          string    `gorm:"size:32;not null" json:"event"`
	Payload        string    `gorm:"type:json;not null" json:"payload"`
	ResponseStatus int       `json:"response_status"`
	ResponseBody   string    `gorm:"type:text" json:"response_body"`
	Attempt        int       `gorm:"default:1;not null" json:"attempt"`
	Success        int8      `gorm:"default:0;not null" json:"success"`
	CreatedAt      time.Time `json:"created_at"`
}

func (WebhookDelivery) TableName() string { return "webhook_deliveries" }

// WebhookJob is one event queued for durable delivery to a single subscription.
// Lifecycle: pending → processing → (success | pending with next_attempt_at |
// failed). A crash leaves the row in processing until locked_until passes, at
// which point any instance may reclaim it.
type WebhookJob struct {
	ID             uint64     `gorm:"primaryKey;autoIncrement" json:"id"`
	WorkspaceID    uint64     `gorm:"not null;default:1" json:"workspace_id"`
	WebhookID      uint64     `gorm:"not null" json:"webhook_id"`
	Event          string     `gorm:"size:64;not null" json:"event"`
	Payload        string     `gorm:"type:longtext;not null" json:"payload"`
	Status         string     `gorm:"size:16;not null;default:pending" json:"status"`
	Attempts       int        `gorm:"not null;default:0" json:"attempts"`
	MaxAttempts    int        `gorm:"not null;default:4" json:"max_attempts"`
	NextAttemptAt  *time.Time `json:"next_attempt_at,omitempty"`
	LockedUntil    *time.Time `json:"-"`
	LastHTTPStatus int        `gorm:"not null;default:0" json:"last_http_status"`
	LastError      string     `gorm:"size:480;not null;default:''" json:"last_error"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
}

func (WebhookJob) TableName() string { return "webhook_jobs" }

// Workspace is a team / tenant boundary. Short links, domains, API keys,
// webhooks and audit logs belong to exactly one workspace; system-level
// modules (users, roles, config, monitor, public members, violations) stay
// shared across the deployment.
type Workspace struct {
	ID          uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	Name        string    `gorm:"size:64;not null" json:"name"`
	Description string    `gorm:"size:255;not null;default:''" json:"description"`
	OwnerID     uint64    `gorm:"not null;default:0" json:"owner_id"`
	Status      int8      `gorm:"not null;default:1" json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	// MyRole is the caller's workspace role (owner/admin/member) filled by the
	// service when listing; never persisted.
	MyRole string `gorm:"-" json:"my_role,omitempty"`
	// MemberCount / ResourceCount are read-only summaries for the UI.
	MemberCount int64 `gorm:"-" json:"member_count,omitempty"`
}

func (Workspace) TableName() string { return "workspaces" }

// WorkspaceMember binds an admin user to a workspace with a workspace-level
// role: owner (manage everything incl. delete), admin (manage members and
// resources), member (use the workspace's resources subject to RBAC).
type WorkspaceMember struct {
	ID          uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	WorkspaceID uint64    `gorm:"not null;index:idx_workspace_members_ws" json:"workspace_id"`
	UserID      uint64    `gorm:"not null;index:idx_workspace_members_user" json:"user_id"`
	Role        string    `gorm:"size:16;not null;default:member" json:"role"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	// Display fields filled by member listing joins.
	Username    string `gorm:"-" json:"username,omitempty"`
	Email       string `gorm:"-" json:"email,omitempty"`
	DisplayName string `gorm:"-" json:"display_name,omitempty"`
}

func (WorkspaceMember) TableName() string { return "workspace_members" }

// LinkRule is one conditional redirect rule attached to a short URL (v1.16).
// Rules are evaluated in (priority ASC, id ASC) order; the first enabled rule
// whose conditions all match overrides the destination. Conditions/Targets are
// JSON documents stored as text so the schema stays portable; the evaluator
// lives in pkg (pkg.EvaluateLinkRules) and is mirrored by PHP do.php.
type LinkRule struct {
	ID          uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	ShortURLID  uint64    `gorm:"not null;index:idx_link_rules_short" json:"short_url_id"`
	WorkspaceID uint64    `gorm:"not null;default:1;index:idx_link_rules_workspace" json:"workspace_id"`
	Name        string    `gorm:"size:100;not null;default:''" json:"name"`
	Priority    int       `gorm:"not null;default:100" json:"priority"`
	Enabled     bool      `gorm:"not null;default:true" json:"enabled"`
	Conditions  string    `gorm:"type:text;not null" json:"conditions"`
	Action      string    `gorm:"size:16;not null;default:'redirect'" json:"action"`
	TargetURL   string    `gorm:"size:2048;not null;default:''" json:"target_url"`
	Targets     string    `gorm:"type:text;not null" json:"targets"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (LinkRule) TableName() string { return "link_rules" }

// ReportSchedule configures a recurring analytics email report (v1.20). The
// cron task "send_report_schedules" picks due enabled rows, builds a summary
// (overview + trend + top links) for the owning workspace and sends it through
// the EmailService outbox, then advances next_run_at.
type ReportSchedule struct {
	ID          uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	WorkspaceID uint64 `gorm:"not null;default:1;index:idx_report_schedules_workspace" json:"workspace_id"`
	Name        string `gorm:"size:64;not null" json:"name"`
	Frequency   string `gorm:"size:16;not null;default:'weekly'" json:"frequency"`
	// Recipients is a comma-separated list of email addresses (max 10).
	Recipients string     `gorm:"size:1024;not null" json:"recipients"`
	Enabled    bool       `gorm:"not null;default:true" json:"enabled"`
	LastRunAt  *time.Time `json:"last_run_at"`
	LastStatus string     `gorm:"size:255;not null;default:''" json:"last_status"`
	NextRunAt  time.Time  `gorm:"not null;index:idx_report_schedules_due" json:"next_run_at"`
	CreatedBy  *uint64    `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func (ReportSchedule) TableName() string { return "report_schedules" }

// UTMPreset is a workspace-scoped reusable UTM template (v1.20) that the admin
// short-link form can apply to the UTM builder in one click.
type UTMPreset struct {
	ID          uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	WorkspaceID uint64 `gorm:"not null;default:1" json:"workspace_id"`
	// MemberID scopes member-center presets to their owner (v1.26). Admin
	// workspace presets keep member_id = 0 so the two pools never mix.
	MemberID  uint64    `gorm:"not null;default:0;index:idx_utm_presets_member" json:"member_id,omitempty"`
	Name      string    `gorm:"size:64;not null" json:"name"`
	Source    string    `gorm:"size:128;not null;default:''" json:"source"`
	Medium    string    `gorm:"size:128;not null;default:''" json:"medium"`
	Campaign  string    `gorm:"size:128;not null;default:''" json:"campaign"`
	Term      string    `gorm:"size:128;not null;default:''" json:"term"`
	Content   string    `gorm:"size:128;not null;default:''" json:"content"`
	CreatedBy *uint64   `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (UTMPreset) TableName() string { return "utm_presets" }

// OGImage stores an uploaded Open Graph preview image (v1.20). Small images
// (<= 512 KiB) are kept in the database so the feature works across multi-
// instance deployments without a shared uploads volume; Token is the public,
// unguessable lookup key served by GET /public/og-images/:token.
type OGImage struct {
	ID          uint64  `gorm:"primaryKey;autoIncrement" json:"id"`
	WorkspaceID uint64  `gorm:"not null;default:1;index:idx_og_images_workspace" json:"workspace_id"`
	Token       string  `gorm:"size:48;not null;uniqueIndex:uk_og_images_token" json:"token"`
	Mime        string  `gorm:"size:32;not null" json:"mime"`
	SizeBytes   uint32  `gorm:"not null;default:0" json:"size_bytes"`
	Data        []byte  `gorm:"type:mediumblob;not null" json:"-"`
	CreatedBy   *uint64 `json:"created_by"`
	// MemberID marks images uploaded from the member console (v1.24) so they
	// are counted against the member's own quota instead of the admin
	// workspace quota. Admin uploads leave it NULL.
	MemberID  *uint64   `gorm:"index:idx_og_images_member" json:"member_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func (OGImage) TableName() string { return "og_images" }

// SamlSPKey stores the auto-generated SAML Service Provider signing keypair
// (v1.21). A single row keeps SP metadata identical across replicas and
// restarts, so an IdP configured against one pod's metadata keeps working.
type SamlSPKey struct {
	ID        uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	KeyPEM    string    `gorm:"column:key_pem;type:text;not null" json:"-"`
	CertPEM   string    `gorm:"column:cert_pem;type:text;not null" json:"-"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (SamlSPKey) TableName() string { return "saml_sp_keys" }

// Conversion is one conversion / goal event attributed to a short-link click
// (v1.21). click_id joins to click_logs.click_id; workspace_id is denormalised
// so admin summaries never depend on a multi-table join.
type Conversion struct {
	ID          uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	WorkspaceID uint64    `gorm:"not null;default:1;index:idx_conversions_workspace_time" json:"workspace_id"`
	ShortURLID  uint64    `gorm:"column:short_url_id;not null;default:0" json:"short_url_id"`
	UID         string    `gorm:"column:uid;size:64;not null;default:''" json:"uid"`
	ClickID     string    `gorm:"column:click_id;size:32;not null;default:''" json:"click_id"`
	EventName   string    `gorm:"column:event_name;size:64;not null" json:"event_name"`
	Value       float64   `gorm:"column:value;type:decimal(14,2);not null;default:0" json:"value"`
	Currency    string    `gorm:"column:currency;size:8;not null;default:''" json:"currency"`
	URL         string    `gorm:"column:url;size:1024;not null;default:''" json:"url"`
	Referrer    string    `gorm:"column:referrer;size:512;not null;default:''" json:"referrer"`
	Metadata    string    `gorm:"column:metadata;size:1024;not null;default:''" json:"metadata"`
	IP          string    `gorm:"column:ip;size:45;not null;default:''" json:"ip,omitempty"`
	UserAgent   string    `gorm:"column:user_agent;size:512;not null;default:''" json:"user_agent,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

func (Conversion) TableName() string { return "conversions" }

// BioPage is a public link-in-bio profile page (v1.21) served at /bio/:slug.
// Each page belongs to a workspace and owns an ordered list of BioLinks.
type BioPage struct {
	ID          uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	WorkspaceID uint64 `gorm:"not null;default:1;index:idx_bio_pages_workspace" json:"workspace_id"`
	// MemberID marks a page created from the member center (v1.26). Admin
	// workspace pages keep member_id = 0; public /bio/:slug ignores ownership.
	MemberID  uint64 `gorm:"not null;default:0;index:idx_bio_pages_member" json:"member_id,omitempty"`
	Slug      string `gorm:"size:48;not null;uniqueIndex:uk_bio_pages_slug" json:"slug"`
	Title     string `gorm:"size:100;not null" json:"title"`
	Bio       string `gorm:"size:500;not null;default:''" json:"bio"`
	AvatarURL string `gorm:"column:avatar_url;size:2048;not null;default:''" json:"avatar_url"`
	Theme     string `gorm:"size:16;not null;default:'light'" json:"theme"`
	Published bool   `gorm:"not null;default:true" json:"published"`
	Views     uint64 `gorm:"not null;default:0" json:"views"`
	// v1.32 Bio 2.0: accent palette, button shape, contact card, social icons
	// and the optional lead-capture form.
	AccentColor     string        `gorm:"column:accent_color;size:16;not null;default:''" json:"accent_color"`
	ButtonStyle     string        `gorm:"column:button_style;size:16;not null;default:'rounded'" json:"button_style"`
	Company         string        `gorm:"size:100;not null;default:''" json:"company"`
	Role            string        `gorm:"size:100;not null;default:''" json:"role"`
	Location        string        `gorm:"size:100;not null;default:''" json:"location"`
	ContactEmail    string        `gorm:"column:contact_email;size:120;not null;default:''" json:"contact_email"`
	ContactPhone    string        `gorm:"column:contact_phone;size:40;not null;default:''" json:"contact_phone"`
	Socials         BioSocialList `gorm:"column:socials;size:2048;not null;default:''" json:"socials,omitempty"`
	LeadFormEnabled bool          `gorm:"column:lead_form_enabled;not null;default:false" json:"lead_form_enabled"`
	LeadFormTitle   string        `gorm:"column:lead_form_title;size:100;not null;default:''" json:"lead_form_title"`
	LeadFormNote    string        `gorm:"column:lead_form_note;size:255;not null;default:''" json:"lead_form_note"`
	CreatedBy       *uint64       `json:"created_by"`
	CreatedAt       time.Time     `json:"created_at"`
	UpdatedAt       time.Time     `json:"updated_at"`
	// Links / LinkCount / ClickTotal / LeadCount are read-only projections for the UI.
	Links      []BioLink `gorm:"-" json:"links,omitempty"`
	LinkCount  int64     `gorm:"-" json:"link_count,omitempty"`
	ClickTotal uint64    `gorm:"-" json:"click_total,omitempty"`
	LeadCount  int64     `gorm:"-" json:"lead_count,omitempty"`
}

func (BioPage) TableName() string { return "bio_pages" }

// BioLink is one button on a link-in-bio page. Clicks are counted when the
// visitor follows /bio/:slug/go/:id (302) rather than on page render.
type BioLink struct {
	ID          uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	BioPageID   uint64    `gorm:"not null;index:idx_bio_links_page" json:"bio_page_id"`
	Title       string    `gorm:"size:100;not null" json:"title"`
	URL         string    `gorm:"column:url;size:2048;not null" json:"url"`
	Description string    `gorm:"size:255;not null;default:''" json:"description"`
	SortOrder   int       `gorm:"not null;default:0" json:"sort_order"`
	Clicks      uint64    `gorm:"not null;default:0" json:"clicks"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (BioLink) TableName() string { return "bio_links" }
