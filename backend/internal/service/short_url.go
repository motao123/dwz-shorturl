package service

import (
	"bytes"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/repository"

	"github.com/go-redis/redis/v8"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// User-facing service errors.
//
// These strings are returned verbatim to the browser (handlers pass err.Error()
// into the JSON envelope), so they are written in Chinese to match the rest of
// the product. They previously mixed English and Chinese depending on which
// layer rejected the input, e.g. a user typed a bad URL and got
// "url host not allowed" while the surrounding UI was entirely Chinese.
var (
	ErrURLInvalid         = errors.New("链接格式不正确，请输入完整的 http(s) 地址")
	ErrURLTooLong         = errors.New("链接过长，请缩短后重试")
	ErrSSRFBlocked        = errors.New("该地址不允许被缩短（内网/本机/云元数据地址）")
	ErrDNSResolve         = errors.New("该域名暂时无法解析，请稍后重试")
	ErrCustomCodeFormat   = errors.New("自定义短码格式不正确：需为 1-3 段、每段 3-16 位小写字母、数字、连字符或下划线，且每段以字母或数字开头")
	ErrCustomCodeReserved = errors.New("该短码为系统保留路径，请更换")
	ErrCustomCodeDisabled = errors.New("管理员已关闭自定义短码功能")
	// ErrExpireDaysNotAllowed carries the permitted values so the message stays
	// accurate when an operator edits the whitelist.
	ErrExpireDaysNotAllowed = errors.New("有效期不在管理员允许的范围内")
	ErrCustomCodeTaken      = errors.New("自定义短码已被占用")
	ErrCodeCollision        = errors.New("短码生成冲突，请重试")
	// ErrShortURLNotFound hides cross-workspace records behind a 404-style miss.
	ErrShortURLNotFound = errors.New("short url not found")
	// ErrMemberQuotaExceeded is the per-member live-link cap (#41). It counts
	// against a limit an operator can raise in the config catalog, so the message
	// points there instead of sounding like a hard error.
	ErrMemberQuotaExceeded = errors.New("短链数量已达本站上限，请清理后再创建或联系管理员调整配额")
)

// PublicSyncError reports that an administrative change was applied to the
// admin database but could not be mirrored to the public wjoy_log table (the
// row read by the PHP redirect path). The caller should surface this to the
// operator and leave the periodic reconcile job to retry, instead of silently
// pretending the two stores agree.
type PublicSyncError struct {
	Op   string // delete / batch_delete / update
	UIDs []string
	Err  error
}

func (e *PublicSyncError) Error() string {
	return "本地已保存，但公共库(wjoy_log)同步失败: " + e.Err.Error()
}

func (e *PublicSyncError) Unwrap() error { return e.Err }

// LinkOptions carries optional scheduling/visit-cap settings for creation.
type LinkOptions struct {
	StartAt   *time.Time
	MaxVisits *uint32
	// v1.19 growth options
	ForwardQuery  bool
	OGTitle       string
	OGDescription string
	OGImage       string
	// ConvTrack appends dwz_cid to the redirect target (v1.21).
	ConvTrack bool
	// ForwardPath appends extra path segments after the code to the target (v1.28).
	ForwardPath bool
	// v1.31 marketing loop: interstitial page + pixels.
	InterstitialEnabled bool
	InterstitialTitle   string
	InterstitialMessage string
	InterstitialDelay   int
	Pixels              model.LinkPixelList
	// v1.32 internal memo shown only in the console.
	Notes string
	// TagIDs attaches existing workspace tags to a newly created link (v1.40).
	TagIDs []uint64
}

// LinkUpdateOptions uses explicit Set flags so an edit can distinguish
// "leave unchanged" from "clear" (StartAt nil / MaxVisits nil).
type LinkUpdateOptions struct {
	StartAtSet   bool
	StartAt      *time.Time
	MaxVisitsSet bool
	MaxVisits    *uint32
	// v1.19 growth options (Set flags implement three-state updates)
	ForwardQuerySet  bool
	ForwardQuery     bool
	OGTitleSet       bool
	OGTitle          string
	OGDescriptionSet bool
	OGDescription    string
	OGImageSet       bool
	OGImage          string
	// v1.21 conversion tracking option
	ConvTrackSet bool
	ConvTrack    bool
	// v1.28 extra path forwarding option
	ForwardPathSet bool
	ForwardPath    bool
	// v1.31 interstitial page + pixel options
	InterstitialEnabledSet bool
	InterstitialEnabled    bool
	InterstitialTitleSet   bool
	InterstitialTitle      string
	InterstitialMessageSet bool
	InterstitialMessage    string
	InterstitialDelaySet   bool
	InterstitialDelay      int
	PixelsSet              bool
	Pixels                 model.LinkPixelList
	// v1.32 internal memo (three-state: NotesSet=false leaves it unchanged)
	NotesSet bool
	Notes    string
	// v1.40 link tags (three-state: TagIDsSet=false leaves tags unchanged;
	// TagIDsSet=true with an empty slice clears all tags).
	TagIDsSet bool
	TagIDs    []uint64
}

type ShortUrlService interface {
	Create(longURL, custom string, expireDays int, domainID *uint64, createdBy *uint64, source, ip, password string, opts ...LinkOptions) (*model.ShortUrl, error)
	CreatePublicAPI(longURL, custom string, expireDays int, domainID *uint64, ip, password string, opts ...LinkOptions) (*model.ShortUrl, error)
	// CreatePublicAPIForKey / BatchCreatePublicAPIForKey tag the created rows with
	// the owning API key so list/read/renew/delete stay scoped to that key.
	CreatePublicAPIForKey(apiKeyID uint64, longURL, custom string, expireDays int, domainID *uint64, ip, password string, opts ...LinkOptions) (*model.ShortUrl, error)
	BatchCreatePublicAPIForKey(apiKeyID uint64, urls []string, domainID *uint64, ip string) []BatchOutcome
	BatchCreatePublicAPI(urls []string, domainID *uint64, ip string) []BatchOutcome
	// Public API management scoped to the calling key's own links.
	ListPublicAPI(apiKeyID uint64, page, perPage int) ([]model.ShortUrl, int64, error)
	GetPublicAPI(apiKeyID uint64, uid string) (*model.ShortUrl, error)
	RenewPublicAPI(apiKeyID uint64, uid string, expireDays int) (*model.ShortUrl, error)
	DeletePublicAPI(apiKeyID uint64, uid string) error
	BatchCreate(urls []string, domainID *uint64, createdBy *uint64, ip string) []BatchOutcome
	BatchImport(items []ImportItem, domainID *uint64, createdBy *uint64, ip string) []BatchOutcome
	// PreviewImport validates import rows without writing anything (v1.23).
	PreviewImport(items []ImportItem, domainID *uint64, createdBy *uint64, ip string) *ImportPreviewResult
	GetByID(id uint64) (*model.ShortUrl, error)
	// Restore undeletes a soft-deleted link (回收站恢复).
	Restore(id uint64) (*model.ShortUrl, error)
	Update(id uint64, longURL, title string, expireDays *int, status *int8, categoryID *uint64, domainID *uint64, password *string, opts ...LinkUpdateOptions) (*model.ShortUrl, error)
	// SetPublicStatsShare enables (generating a token when absent) or disables
	// the link's public read-only statistics share page (v1.31).
	SetPublicStatsShare(id uint64, enabled bool) (*model.ShortUrl, error)
	// BatchReplace rewrites every occurrence of oldStr in the target URL of the
	// given links (workspace-scoped). dryRun previews without writing (v1.32).
	BatchReplace(ids []uint64, oldStr, newStr string, dryRun bool) (*BatchReplaceResult, error)
	// LinkHistory returns the audit trail for one link, newest first (v1.32).
	LinkHistory(id uint64, limit int) ([]model.AuditLog, error)
	Delete(id uint64) error
	BatchDelete(ids []uint64) error
	BatchUpdate(ids []uint64, status *int8, expireDays *int) (int64, error)
	List(page, perPage int, filters repository.ShortUrlFilters) ([]model.ShortUrl, int64, error)
	Export(filters repository.ShortUrlFilters) ([]byte, error)
	// ExportQRCodes renders the given links as a zip of PNG QR codes.
	ExportQRCodes(ids []uint64, style pkg.QRCodeStyle) ([]byte, error)
	ResolveByUID(uid string) (*model.ShortUrl, error)
	// RenewIfExpired reactivates a soft-expired link in place, shared by the
	// public API and member console paths so semantics stay identical.
	RenewIfExpired(existing *model.ShortUrl, expireDays int)
	// ValidateDomain checks a domain reference is present and active. Exported so
	// the member path enforces it too (#41): it used to accept any int64, which
	// both probed the domains table for existence and attached links to disabled
	// domains for link_count bookkeeping.
	ValidateDomain(domainID *uint64) error
	// CheckMemberQuota enforces the per-member live-link cap (#41).
	CheckMemberQuota(memberID uint64) error
	// ValidateCreatePolicy runs the governance gates every write path must
	// honour: violation rules on longURL (skipped when empty), the expiry
	// whitelist on expireDays (skipped when nil, i.e. "expiry unchanged") and the
	// custom-code switch plus format check (#63). Exported so the member console
	// path enforces the same switches instead of growing its own half-copy.
	ValidateCreatePolicy(longURL, custom string, expireDays *int, source, ip string) error
	// InvalidateCache drops the redirect cache entry for uid. Exported so write
	// paths living outside this service (member console) can drop stale entries
	// too, instead of serving a deleted/edited link from cache for up to 1h (#63).
	InvalidateCache(uid string)
	// WithSettings attaches the runtime governance switches (#4/#62).
	WithSettings(rc *RuntimeConfig) ShortUrlService
	// WithWorkspace returns a view of the service whose reads/writes are scoped
	// to one workspace (tenant). The zero value / workspace 1 keeps the legacy
	// single-tenant behaviour used by member/public paths.
	WithWorkspace(workspaceID uint64) ShortUrlService
	// FillShortURLs / FillShortURL / FillShortURLOutcomes populate each record's
	// absolute short_url from its own bound domain (#30). Handlers that return
	// links to a client call these; the redirect path must not, since it never
	// shows the address.
	FillShortURLs(urls []model.ShortUrl)
	FillShortURL(record *model.ShortUrl)
	FillShortURLOutcomes(outcomes []BatchOutcome)
	// Settings exposes the resolver so handlers can echo derived limits (e.g. the
	// effective batch cap) back to clients instead of hard-coding them.
	Settings() *RuntimeConfig
	// v1.40 link tags: workspace-scoped CRUD, per-link replacement and batch
	// add/remove. The member console uses the same service through its own
	// ownership checks.
	ListTags() ([]model.Tag, error)
	CreateTag(name, color string) (*model.Tag, error)
	UpdateTag(id uint64, name, color string) (*model.Tag, error)
	DeleteTag(id uint64) error
	SetLinkTags(linkID uint64, tagIDs []uint64) error
	BatchSetLinkTags(ids, addTagIDs, removeTagIDs []uint64) (*BatchTagResult, error)
}

type shortUrlService struct {
	repo       repository.ShortUrlRepo
	rdb        *redis.Client
	db         *gorm.DB // raw DB for legacy table fallback queries
	wjoyLog    repository.WjoyLogRepo
	domainRepo repository.DomainRepo
	violation  repository.ViolationRepo
	sf         *singleflightGroup
	// settings resolves the admin governance switches (custom codes, expiry
	// whitelist, batch cap) from system_configs (#4/#62). Nil-safe.
	settings *RuntimeConfig
	// workspaceID scopes every read/write to one workspace when non-zero.
	// Zero is the unscoped base service (member API / internal callers); new
	// rows created through it land in the default workspace.
	workspaceID uint64
	// legacyTable caches whether the admin DB exposes a wjoy_log table, so cache
	// misses on unknown short codes don't hammer information_schema every time.
	legacyTable *legacyTableCheck
}

type legacyTableCheck struct {
	once   sync.Once
	exists bool
}

func (c *legacyTableCheck) tableExists(db *gorm.DB) bool {
	c.once.Do(func() {
		var n int64
		db.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = 'wjoy_log'").Scan(&n)
		c.exists = n > 0
	})
	return c.exists
}

func NewShortUrlService(repo repository.ShortUrlRepo, rdb *redis.Client, db *gorm.DB, wjoyLog repository.WjoyLogRepo, domainRepo repository.DomainRepo, violationRepo repository.ViolationRepo) ShortUrlService {
	return &shortUrlService{
		repo: repo, rdb: rdb, db: db, wjoyLog: wjoyLog, domainRepo: domainRepo, violation: violationRepo,
		sf: &singleflightGroup{}, legacyTable: &legacyTableCheck{},
	}
}

// WithSettings attaches the runtime config resolver. Without it the service
// keeps its historical permissive behaviour, so existing tests and embedded
// uses are unaffected; main() always attaches one.
func (s *shortUrlService) WithSettings(rc *RuntimeConfig) ShortUrlService {
	s.settings = rc
	return s
}

// Settings returns the runtime config resolver (may be nil when unattached).
func (s *shortUrlService) Settings() *RuntimeConfig { return s.settings }

// WithWorkspace returns a shallow copy scoped to workspaceID.
func (s *shortUrlService) WithWorkspace(workspaceID uint64) ShortUrlService {
	cp := *s
	cp.workspaceID = workspaceID
	return &cp
}

func (s *shortUrlService) effectiveWorkspace() uint64 {
	if s.workspaceID > 0 {
		return s.workspaceID
	}
	return DefaultWorkspaceID
}

func (s *shortUrlService) scoped() bool { return s.workspaceID > 0 }

// urlScope keeps the historical hash scope ("w:0" for admin/API links, "m:<id>"
// for member links) inside the default workspace so existing url_hash rows keep
// deduplicating. Workspaces above 1 append "|ws:<id>" so the same long URL can
// be shortened independently in different workspaces.
func (s *shortUrlService) urlScope(memberID, createdBy *uint64) string {
	key := urlScopeKey(memberID, createdBy)
	if s.workspaceID > 1 {
		return key + fmt.Sprintf("|ws:%d", s.workspaceID)
	}
	return key
}

func (s *shortUrlService) inWorkspace(rec *model.ShortUrl) bool {
	if rec == nil {
		return false
	}
	return !s.scoped() || rec.WorkspaceID == s.workspaceID
}

// allowCustomCode reports whether caller-supplied codes are accepted. Absent a
// resolver the answer is "yes", matching pre-#4 behaviour.
func (s *shortUrlService) allowCustomCode() bool {
	if s.settings == nil {
		return true
	}
	return s.settings.AllowCustomCode()
}

// expireDaysAllowed enforces the whitelist that previously existed only on the
// PHP side (#62), so both create paths agree.
func (s *shortUrlService) expireDaysAllowed(days int) error {
	if s.settings == nil {
		return nil
	}
	if s.settings.IsExpireDaysAllowed(days) {
		return nil
	}
	return ErrExpireDaysNotAllowed
}

// checkViolation runs the synchronous violation rules on a destination URL and
// returns an error for clearly-blocked links. Suspicious URLs are queued for
// human review in violation_reviews (best-effort).
func (s *shortUrlService) checkViolation(longURL, source, ip string) error {
	vr := pkg.CheckURLViolation(longURL)
	switch vr.Status {
	case pkg.ViolationBlocked:
		return errors.New("url blocked: " + vr.Reason)
	case pkg.ViolationReview:
		if s.violation != nil {
			_ = s.violation.Create(&model.ViolationReview{
				URL:    longURL,
				Reason: vr.Reason,
				IP:     ip,
				Source: source,
			})
		}
	}
	return nil
}

// ValidateDomain checks that a domain reference is present and active. It is a
// no-op when domainID is nil. A nil domainRepo treats the reference as valid.
func (s *shortUrlService) ValidateDomain(domainID *uint64) error {
	if domainID == nil || s.domainRepo == nil {
		return nil
	}
	d, err := s.domainRepo.FindByID(*domainID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrDomainNotFound
		}
		return err
	}
	if d.Status != 1 {
		return ErrDomainInvalid
	}
	if s.scoped() && d.WorkspaceID != s.workspaceID {
		return ErrDomainNotFound
	}
	return nil
}

// CheckMemberQuota enforces the per-member live-link cap (#41). 0 in the config
// means unlimited. Soft-deleted rows are excluded by GORM's default scope, so a
// member frees quota by deleting; expired/disabled links still occupy a slot
// because they can be renewed back into service.
func (s *shortUrlService) CheckMemberQuota(memberID uint64) error {
	max := defaultMemberMaxLinks
	if s.settings != nil {
		max = s.settings.MemberMaxLinks()
	}
	if max <= 0 {
		return nil
	}
	count, err := s.repo.CountByMember(memberID)
	if err != nil {
		// Failing closed would lock members out of creating anything whenever the
		// count query errors; the cap is an abuse control, not an auth gate.
		return nil
	}
	if count >= int64(max) {
		return ErrMemberQuotaExceeded
	}
	return nil
}

func (s *shortUrlService) Create(longURL, custom string, expireDays int, domainID *uint64, createdBy *uint64, source, ip, password string, opts ...LinkOptions) (*model.ShortUrl, error) {
	record, err := s.create(longURL, custom, expireDays, domainID, createdBy, source, ip, password, opts...)
	if record != nil {
		s.FillShortURL(record)
	}
	return record, err
}

// create holds the creation logic. Use the exported Create, which additionally
// fills short_url so no caller ever receives a record without an address (#30).
func (s *shortUrlService) create(longURL, custom string, expireDays int, domainID *uint64, createdBy *uint64, source, ip, password string, opts ...LinkOptions) (*model.ShortUrl, error) {
	var opt LinkOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	longURL = strings.TrimSpace(longURL)
	if err := validateURL(longURL); err != nil {
		return nil, err
	}

	custom = strings.TrimSpace(custom)
	if err := s.ValidateCreatePolicy(longURL, custom, &expireDays, source, ip); err != nil {
		return nil, err
	}

	if err := s.ValidateDomain(domainID); err != nil {
		return nil, err
	}

	// v1.40: validate requested tags before creating the link so an invalid tag
	// list never leaves a half-created row behind.
	createWS := s.effectiveWorkspace()
	if len(opt.TagIDs) > 0 {
		if _, err := validateTagIDs(s.db, createWS, opt.TagIDs); err != nil {
			return nil, err
		}
	}

	scopeKey := s.urlScope(nil, createdBy)
	hash := urlHash(longURL, scopeKey)

	// Check if this URL already has a link inside the same owner scope.
	existing, err := s.repo.FindByHash(hash)
	if err == nil && existing != nil {
		if custom != "" && custom != existing.UID {
			return nil, errors.New("url already has a short link, cannot use different custom code")
		}
		// Renew if expired (shared semantics with the member console path).
		s.RenewIfExpired(existing, expireDays)
		fillLinkTagsOne(s.db, existing)
		return existing, nil
	}

	// P0-7: a soft-deleted row still occupies the unique url_hash index, so a
	// re-created link would collide forever. Resurrect it instead of failing.
	if resurrected, rErr := s.resurrectDeleted(hash, expireDays, domainID, createdBy, source, ip); rErr == nil && resurrected != nil {
		fillLinkTagsOne(s.db, resurrected)
		return resurrected, nil
	}

	passwordHash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}

	var expireAt *time.Time
	if expireDays > 0 {
		exp := time.Now().Add(time.Duration(expireDays) * 24 * time.Hour)
		expireAt = &exp
	}
	if err := pkg.ValidateLinkWindow(opt.StartAt, expireAt); err != nil {
		return nil, err
	}

	attempts := 12
	if custom != "" {
		attempts = 1
	}

	for attempt := 0; attempt < attempts; attempt++ {
		var uid string
		if custom != "" {
			uid = custom
		} else {
			// #6: every generated code carries a random salt, including the first
			// attempt. Deriving the first code as md5(longURL + scope) made it
			// predictable: anyone who knows the long URL can compute the short code
			// offline (and brute-force a password-protected link's secret). Idempotency
			// does not depend on the code — it comes from url_hash — so salting the
			// first attempt costs nothing.
			salt := fmt.Sprintf("|%d|%s", attempt, pkg.GenerateRandomCode(8))
			uid = pkg.ShortURL(longURL + urlScopeSeparator + scopeKey + salt)
		}

		record := model.ShortUrl{
			WorkspaceID:         s.effectiveWorkspace(),
			UID:                 uid,
			LongURL:             longURL,
			URLHash:             hash,
			DomainID:            domainID,
			Clicks:              0,
			Status:              1,
			ExpireAt:            expireAt,
			StartAt:             opt.StartAt,
			MaxVisits:           opt.MaxVisits,
			ForwardQuery:        opt.ForwardQuery,
			ForwardPath:         opt.ForwardPath,
			OGTitle:             opt.OGTitle,
			OGDescription:       opt.OGDescription,
			OGImage:             opt.OGImage,
			ConvTrack:           opt.ConvTrack,
			InterstitialEnabled: opt.InterstitialEnabled,
			InterstitialTitle:   opt.InterstitialTitle,
			InterstitialMessage: opt.InterstitialMessage,
			InterstitialDelay:   opt.InterstitialDelay,
			Pixels:              opt.Pixels,
			Notes:               opt.Notes,
			PasswordHash:        passwordHash,
			CreatedBy:           createdBy,
			Source:              source,
			IP:                  ip,
		}

		err := s.repo.CreateWithDomainCount(&record)
		if err == nil {
			// Attach tags on the freshly created row (v1.40). Validation above
			// already checked that every tag exists in this workspace.
			if len(opt.TagIDs) > 0 {
				if tagErr := replaceLinkTags(s.db, record.WorkspaceID, record.ID, opt.TagIDs); tagErr != nil {
					return nil, tagErr
				}
			}
			// Dual-write to the public wjoy_log table so the link is redirectable
			// via the primary PHP do.php path (/{uid}) as well as the Go /r/{uid}.
			if s.wjoyLog != nil {
				_ = s.wjoyLog.Create(record.UID, record.LongURL, record.URLHash, record.ExpireAt, record.PasswordHash)
			}
			fillLinkTagsOne(s.db, &record)
			return &record, nil
		}

		// Check if it's a duplicate key error
		if isDuplicateError(err) {
			// Check if the hash already exists (race condition)
			existing, findErr := s.repo.FindByHash(hash)
			if findErr == nil && existing != nil {
				fillLinkTagsOne(s.db, existing)
				return existing, nil
			}
			if custom != "" {
				return nil, ErrCustomCodeTaken
			}
			continue
		}
		return nil, err
	}

	return nil, ErrCodeCollision
}

// CreatePublicAPI creates a short URL through the API-key-authenticated public
// endpoint. The base Create dual-writes to wjoy_log, so the link is redirectable
// via both the primary PHP do.php path and the Go /r/{uid} path.
func (s *shortUrlService) CreatePublicAPI(longURL, custom string, expireDays int, domainID *uint64, ip, password string, opts ...LinkOptions) (*model.ShortUrl, error) {
	return s.Create(longURL, custom, expireDays, domainID, nil, "api", ip, password, opts...)
}

var ErrPublicAPINotFound = errors.New("short url not found")

// CreatePublicAPIForKey creates a link via the public API and records the
// owning API key on the row.
func (s *shortUrlService) CreatePublicAPIForKey(apiKeyID uint64, longURL, custom string, expireDays int, domainID *uint64, ip, password string, opts ...LinkOptions) (*model.ShortUrl, error) {
	record, err := s.Create(longURL, custom, expireDays, domainID, nil, "api", ip, password, opts...)
	if err != nil || record == nil {
		return record, err
	}
	if record.APIKeyID == nil {
		if uerr := s.repo.UpdatesByID(record.ID, map[string]interface{}{"api_key_id": apiKeyID}); uerr == nil {
			id := apiKeyID
			record.APIKeyID = &id
		}
	}
	return record, nil
}

func (s *shortUrlService) BatchCreatePublicAPIForKey(apiKeyID uint64, urls []string, domainID *uint64, ip string) []BatchOutcome {
	outcomes := make([]BatchOutcome, len(urls))
	seen := make(map[string]*model.ShortUrl, len(urls))
	seenErr := make(map[string]error, len(urls))
	for i, u := range urls {
		outcomes[i].Index = i
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		if rec, ok := seen[u]; ok {
			outcomes[i].Record = rec
			continue
		}
		if e, ok := seenErr[u]; ok {
			outcomes[i].Err = e
			continue
		}
		record, err := s.CreatePublicAPIForKey(apiKeyID, u, "", 0, domainID, ip, "")
		if err != nil {
			outcomes[i].Err = err
			seenErr[u] = err
		} else {
			outcomes[i].Record = record
			seen[u] = record
		}
	}
	s.FillShortURLOutcomes(outcomes)
	return outcomes
}

// findOwnedByKey resolves a uid and enforces that the link belongs to apiKeyID.
func (s *shortUrlService) findOwnedByKey(apiKeyID uint64, uid string) (*model.ShortUrl, error) {
	record, err := s.repo.FindByUID(uid)
	if err != nil || record == nil {
		return nil, ErrPublicAPINotFound
	}
	if record.APIKeyID == nil || *record.APIKeyID != apiKeyID {
		return nil, ErrPublicAPINotFound
	}
	if !s.inWorkspace(record) {
		return nil, ErrPublicAPINotFound
	}
	return record, nil
}

func (s *shortUrlService) ListPublicAPI(apiKeyID uint64, page, perPage int) ([]model.ShortUrl, int64, error) {
	filters := repository.ShortUrlFilters{APIKeyID: &apiKeyID}
	if s.scoped() {
		ws := s.workspaceID
		filters.WorkspaceID = &ws
	}
	list, total, err := s.repo.List(page, perPage, filters)
	if err != nil {
		return nil, 0, err
	}
	s.FillShortURLs(list)
	return list, total, nil
}

func (s *shortUrlService) GetPublicAPI(apiKeyID uint64, uid string) (*model.ShortUrl, error) {
	record, err := s.findOwnedByKey(apiKeyID, uid)
	if err != nil {
		return nil, err
	}
	s.FillShortURL(record)
	return record, nil
}

func (s *shortUrlService) RenewPublicAPI(apiKeyID uint64, uid string, expireDays int) (*model.ShortUrl, error) {
	if expireDays <= 0 {
		return nil, errors.New("expire_days must be positive")
	}
	record, err := s.findOwnedByKey(apiKeyID, uid)
	if err != nil {
		return nil, err
	}
	active := int8(1)
	updated, err := s.Update(record.ID, "", "", &expireDays, &active, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	s.FillShortURL(updated)
	return updated, nil
}

func (s *shortUrlService) DeletePublicAPI(apiKeyID uint64, uid string) error {
	record, err := s.findOwnedByKey(apiKeyID, uid)
	if err != nil {
		return err
	}
	return s.Delete(record.ID)
}

// resurrectDeleted revives a soft-deleted row with the same scoped url_hash so
// the URL can be shortened again. Since the unique index is scoped to
// (url_hash), a soft-deleted row still occupies it, so without resurrection a
// re-creation would fail with a duplicate-key error forever. Returns nil when
// there is nothing to resurrect.
func (s *shortUrlService) resurrectDeleted(hash string, expireDays int, domainID *uint64, createdBy *uint64, source, ip string) (*model.ShortUrl, error) {
	deleted, err := s.repo.FindByHashIncludingDeleted(hash)
	if err != nil || !deleted.DeletedAt.Valid {
		return nil, nil
	}
	if s.scoped() && deleted.WorkspaceID != s.workspaceID {
		return nil, nil
	}

	var expireAt *time.Time
	if expireDays > 0 {
		exp := time.Now().Add(time.Duration(expireDays) * 24 * time.Hour)
		expireAt = &exp
	}

	deleted.DeletedAt = gorm.DeletedAt{}
	deleted.ExpireAt = expireAt
	deleted.Status = 1
	deleted.DomainID = domainID
	deleted.CreatedBy = createdBy
	deleted.Source = source
	deleted.IP = ip
	deleted.WorkspaceID = s.effectiveWorkspace()
	// Restore the derived domain counter that was decremented on delete.
	if err := s.repo.UpdateWithDomainCount(deleted, nil); err != nil {
		return nil, err
	}
	s.invalidateCache(deleted.UID)
	return deleted, nil
}

// BatchOutcome is the result of one row inside a batch operation.
//
// Index is the row's position in the *input* slice, so callers can render
// per-row outcomes without relying on the compacted result slice lining up
// with the input (which it does not once some rows fail or are blank).
type BatchOutcome struct {
	Index  int
	Record *model.ShortUrl
	Err    error
}

// BatchCreatePublicAPI batch-creates short URLs through the API-key-authenticated
// public endpoint, dual-writing each to wjoy_log so the links are redirectable.
// It returns exactly one BatchOutcome per input row, in input order.
func (s *shortUrlService) BatchCreatePublicAPI(urls []string, domainID *uint64, ip string) []BatchOutcome {
	outcomes := make([]BatchOutcome, len(urls))
	// 批量内按 URL 去重：同一批中重复 URL 直接复用首个结果，避免重复 DNS 校验
	// 与重复 INSERT（全局 url_hash 去重本就会返回同一条短链）。
	seen := make(map[string]*model.ShortUrl, len(urls))
	seenErr := make(map[string]error, len(urls))

	for i, u := range urls {
		outcomes[i].Index = i
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		if rec, ok := seen[u]; ok {
			outcomes[i].Record = rec
			continue
		}
		if e, ok := seenErr[u]; ok {
			outcomes[i].Err = e
			continue
		}
		record, err := s.CreatePublicAPI(u, "", 0, domainID, ip, "")
		if err != nil {
			outcomes[i].Err = err
			seenErr[u] = err
		} else {
			outcomes[i].Record = record
			seen[u] = record
		}
	}
	s.FillShortURLOutcomes(outcomes)
	return outcomes
}

// BatchCreate mirrors BatchCreatePublicAPI for admin-authenticated callers and
// returns one BatchOutcome per input row, in input order.
func (s *shortUrlService) BatchCreate(urls []string, domainID *uint64, createdBy *uint64, ip string) []BatchOutcome {
	outcomes := make([]BatchOutcome, len(urls))
	// 批量内去重：重复 URL 复用首个结果
	seen := make(map[string]*model.ShortUrl, len(urls))
	seenErr := make(map[string]error, len(urls))

	for i, u := range urls {
		outcomes[i].Index = i
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		if rec, ok := seen[u]; ok {
			outcomes[i].Record = rec
			continue
		}
		if e, ok := seenErr[u]; ok {
			outcomes[i].Err = e
			continue
		}
		record, err := s.Create(u, "", 0, domainID, createdBy, "batch", ip, "")
		if err != nil {
			outcomes[i].Err = err
			seenErr[u] = err
		} else {
			outcomes[i].Record = record
			seen[u] = record
		}
	}

	s.FillShortURLOutcomes(outcomes)
	return outcomes
}

// ImportItem is a single row from a CSV/JSON import.
type ImportItem struct {
	URL        string `json:"url"`
	Title      string `json:"title"`
	Custom     string `json:"custom"`
	ExpireDays int    `json:"expire_days"`
}

// BatchImport creates short URLs from CSV/JSON import rows, preserving each
// row's title. It returns one BatchOutcome per input row, in input order.
func (s *shortUrlService) BatchImport(items []ImportItem, domainID *uint64, createdBy *uint64, ip string) []BatchOutcome {
	outcomes := make([]BatchOutcome, len(items))
	// 批量内去重：重复 URL 复用首个结果（与全局 url_hash 去重语义一致）
	seen := make(map[string]*model.ShortUrl, len(items))
	seenErr := make(map[string]error, len(items))

	for i, it := range items {
		outcomes[i].Index = i
		it.URL = strings.TrimSpace(it.URL)
		if it.URL == "" {
			outcomes[i].Err = errors.New("url is empty")
			continue
		}
		if rec, ok := seen[it.URL]; ok {
			outcomes[i].Record = rec
			continue
		}
		if e, ok := seenErr[it.URL]; ok {
			outcomes[i].Err = e
			continue
		}
		record, err := s.createWithTitle(it.URL, it.Title, it.Custom, it.ExpireDays, domainID, createdBy, "import", ip, "")
		if err != nil {
			outcomes[i].Err = err
			seenErr[it.URL] = err
		} else {
			outcomes[i].Record = record
			seen[it.URL] = record
		}
	}

	s.FillShortURLOutcomes(outcomes)
	return outcomes
}

// createWithTitle mirrors Create but also sets the record title.
func (s *shortUrlService) createWithTitle(longURL, title, custom string, expireDays int, domainID *uint64, createdBy *uint64, source, ip, password string) (*model.ShortUrl, error) {
	longURL = strings.TrimSpace(longURL)
	if err := validateURL(longURL); err != nil {
		return nil, err
	}
	custom = strings.TrimSpace(custom)
	if err := s.ValidateCreatePolicy(longURL, custom, &expireDays, source, ip); err != nil {
		return nil, err
	}
	scopeKey := s.urlScope(nil, createdBy)
	hash := urlHash(longURL, scopeKey)

	if existing, err := s.repo.FindByHash(hash); err == nil && existing != nil {
		if custom != "" && custom != existing.UID {
			return nil, errors.New("url already has a short link, cannot use different custom code")
		}
		return existing, nil
	}

	// P0-7: resurrect a soft-deleted row instead of colliding with its unique
	// url_hash index forever.
	if resurrected, rErr := s.resurrectDeleted(hash, expireDays, domainID, createdBy, source, ip); rErr == nil && resurrected != nil {
		return resurrected, nil
	}

	passwordHash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}

	var expireAt *time.Time
	if expireDays > 0 {
		exp := time.Now().Add(time.Duration(expireDays) * 24 * time.Hour)
		expireAt = &exp
	}

	attempts := 12
	if custom != "" {
		attempts = 1
	}
	for attempt := 0; attempt < attempts; attempt++ {
		var uid string
		if custom != "" {
			uid = custom
		} else {
			// #6: every generated code carries a random salt, including the first
			// attempt. Deriving attempt 0 as md5(longURL + scope) made it predictable:
			// knowing the long URL was enough to compute the short code offline (and
			// to brute-force a password-protected link's secret). Idempotency comes
			// from url_hash, not from a deterministic code, so this costs nothing.
			salt := fmt.Sprintf("|%d|%s", attempt, pkg.GenerateRandomCode(8))
			uid = pkg.ShortURL(longURL + urlScopeSeparator + scopeKey + salt)
		}
		record := model.ShortUrl{
			WorkspaceID:  s.effectiveWorkspace(),
			UID:          uid,
			LongURL:      longURL,
			URLHash:      hash,
			Title:        title,
			DomainID:     domainID,
			Status:       1,
			ExpireAt:     expireAt,
			PasswordHash: passwordHash,
			CreatedBy:    createdBy,
			Source:       source,
			IP:           ip,
		}
		if err := s.repo.CreateWithDomainCount(&record); err == nil {
			// Dual-write to the public wjoy_log table so the link is redirectable
			// via the primary PHP do.php path (/{uid}) as well as the Go /r/{uid}.
			if s.wjoyLog != nil {
				_ = s.wjoyLog.Create(record.UID, record.LongURL, record.URLHash, record.ExpireAt, record.PasswordHash)
			}
			return &record, nil
		} else if !isDuplicateError(err) {
			return nil, err
		}
		if existing, findErr := s.repo.FindByHash(hash); findErr == nil && existing != nil {
			return existing, nil
		}
		if custom != "" {
			return nil, ErrCustomCodeTaken
		}
	}
	return nil, ErrCodeCollision
}

func (s *shortUrlService) GetByID(id uint64) (*model.ShortUrl, error) {
	rec, err := s.repo.FindByID(id)
	if err != nil {
		return nil, err
	}
	if !s.inWorkspace(rec) {
		return nil, ErrShortURLNotFound
	}
	s.FillShortURL(rec)
	fillLinkTagsOne(s.db, rec)
	return rec, nil
}

// SetPublicStatsShare toggles the public read-only statistics share token of a
// link. Enabling generates a fresh 32-char hex token when none exists; the
// token stays stable across repeated enable calls until disabled.
func (s *shortUrlService) SetPublicStatsShare(id uint64, enabled bool) (*model.ShortUrl, error) {
	record, err := s.GetByID(id)
	if err != nil {
		return nil, err
	}
	if enabled {
		if record.PublicStatsToken == "" {
			buf := make([]byte, 16)
			if _, err := rand.Read(buf); err != nil {
				return nil, err
			}
			record.PublicStatsToken = hex.EncodeToString(buf)
		}
	} else {
		record.PublicStatsToken = ""
	}
	if err := s.repo.Update(record); err != nil {
		return nil, err
	}
	return record, nil
}

// Restore undeletes a soft-deleted link and re-enables its public row so the
// PHP redirect path serves it again.
func (s *shortUrlService) Restore(id uint64) (*model.ShortUrl, error) {
	record, err := s.repo.FindByIDIncludingDeleted(id)
	if err != nil {
		return nil, err
	}
	if !s.inWorkspace(record) {
		return nil, ErrShortURLNotFound
	}
	if !record.DeletedAt.Valid {
		return nil, errors.New("short url is not deleted")
	}
	if err := s.repo.RestoreWithDomainCount(record); err != nil {
		return nil, err
	}
	// Re-enable the public wjoy_log row (was disabled on delete).
	if s.wjoyLog != nil {
		_ = s.wjoyLog.SetStatus(record.UID, 1)
	}
	s.invalidateCache(record.UID)
	s.FillShortURL(record)
	fillLinkTagsOne(s.db, record)
	return record, nil
}

func (s *shortUrlService) Update(id uint64, longURL, title string, expireDays *int, status *int8, categoryID *uint64, domainID *uint64, password *string, opts ...LinkUpdateOptions) (*model.ShortUrl, error) {
	record, err := s.repo.FindByID(id)
	if err != nil {
		return nil, err
	}
	if !s.inWorkspace(record) {
		return nil, ErrShortURLNotFound
	}

	if err := s.ValidateDomain(domainID); err != nil {
		return nil, err
	}

	// v1.40: parse the update options early so requested tags can be validated
	// before any other column is written.
	var uopt LinkUpdateOptions
	if len(opts) > 0 {
		uopt = opts[0]
	}
	updateWS := record.WorkspaceID
	if updateWS == 0 {
		updateWS = s.effectiveWorkspace()
	}
	if uopt.TagIDsSet {
		if _, err := validateTagIDs(s.db, updateWS, uopt.TagIDs); err != nil {
			return nil, err
		}
	}

	// password: nil = keep current, "" = clear protection, value = set new hash.
	if password != nil {
		ph, err := hashPassword(*password)
		if err != nil {
			return nil, err
		}
		record.PasswordHash = ph
	}

	if longURL != "" {
		if err := validateURL(longURL); err != nil {
			return nil, err
		}
		// #31: Create ran checkViolation but Update did not, so a link could be
		// created with a harmless destination and then repointed at a phishing page
		// with no interception and no review entry — the moderation loop had a hole
		// exactly where an attacker would use it.
		if longURL != record.LongURL {
			if err := s.checkViolation(longURL, "update", record.IP); err != nil {
				return nil, err
			}
		}
		record.LongURL = longURL
		record.URLHash = urlHash(longURL, s.urlScope(record.MemberID, record.CreatedBy))
	}

	if title != "" {
		record.Title = title
	}

	if expireDays != nil {
		if *expireDays > 0 {
			exp := time.Now().Add(time.Duration(*expireDays) * 24 * time.Hour)
			record.ExpireAt = &exp
			// Re-enable a link that was marked expired/disabled by the cron.
			if status == nil && record.Status == 2 {
				record.Status = 1
			}
		} else {
			// expireDays <= 0 means "permanent": clear the expiry. Only a link that
			// lapsed on its own (status 2 = expired) is brought back; a link an
			// administrator disabled (status 0) must stay disabled, otherwise a
			// routine "续期/永久有效" action silently re-enables whatever risk control
			// had taken down (#32).
			record.ExpireAt = nil
			if status == nil && record.Status == 2 {
				record.Status = 1
			}
		}
		// 续期/改有效期后允许再次触发到期提醒
		record.ReminderSentAt = nil
	}

	if status != nil {
		record.Status = *status
	}

	if uopt.StartAtSet {
		record.StartAt = uopt.StartAt
	}
	if uopt.MaxVisitsSet {
		if uopt.MaxVisits != nil && *uopt.MaxVisits < record.VisitCount {
			return nil, fmt.Errorf("最大访问次数不能小于已访问次数（当前已访问 %d 次）", record.VisitCount)
		}
		record.MaxVisits = uopt.MaxVisits
	}
	if uopt.ForwardQuerySet {
		record.ForwardQuery = uopt.ForwardQuery
	}
	if uopt.ForwardPathSet {
		record.ForwardPath = uopt.ForwardPath
	}
	if uopt.OGTitleSet {
		record.OGTitle = uopt.OGTitle
	}
	if uopt.OGDescriptionSet {
		record.OGDescription = uopt.OGDescription
	}
	if uopt.OGImageSet {
		record.OGImage = uopt.OGImage
	}
	if uopt.ConvTrackSet {
		record.ConvTrack = uopt.ConvTrack
	}
	if uopt.InterstitialEnabledSet {
		record.InterstitialEnabled = uopt.InterstitialEnabled
	}
	if uopt.InterstitialTitleSet {
		record.InterstitialTitle = uopt.InterstitialTitle
	}
	if uopt.InterstitialMessageSet {
		record.InterstitialMessage = uopt.InterstitialMessage
	}
	if uopt.InterstitialDelaySet {
		record.InterstitialDelay = uopt.InterstitialDelay
	}
	if uopt.PixelsSet {
		record.Pixels = uopt.Pixels
	}
	if uopt.NotesSet {
		record.Notes = uopt.Notes
	}
	if err := pkg.ValidateLinkWindow(record.StartAt, record.ExpireAt); err != nil {
		return nil, err
	}

	if categoryID != nil {
		record.CategoryID = categoryID
	}

	// Track domain change for link_count adjustment.
	var oldDomainID *uint64
	if record.DomainID != nil {
		v := *record.DomainID
		oldDomainID = &v
	}
	if domainID != nil && !sameUint64Ptr(oldDomainID, domainID) {
		record.DomainID = domainID
	}

	if err := s.repo.UpdateWithDomainCount(record, oldDomainID); err != nil {
		return nil, err
	}
	if uopt.TagIDsSet {
		if err := replaceLinkTags(s.db, updateWS, record.ID, uopt.TagIDs); err != nil {
			return nil, err
		}
	}
	fillLinkTagsOne(s.db, record)

	if s.wjoyLog != nil {
		// Keep the public wjoy_log row in sync so the primary PHP path serves the
		// updated target/expiry. Only relevant when the URL, expiry or password
		// changed.
		if longURL != "" || expireDays != nil || password != nil {
			if err := s.wjoyLog.Update(record.UID, record.LongURL, record.URLHash, record.ExpireAt, password); err != nil {
				log.Printf("sync wjoy_log on update failed: uid=%s err=%v", record.UID, err)
			}
		}
		// Status is synced on every edit that can change it — including a plain
		// disable (status=0) with no other field touched. Previously that branch
		// only ran for expiry edits, so an admin-disabled link kept 302-ing on
		// do.php until the 30-minute reconcile pass.
		if status != nil || (expireDays != nil && record.Status == 1) {
			if err := s.wjoyLog.SetStatus(record.UID, record.Status); err != nil {
				log.Printf("sync wjoy_log status on update failed: uid=%s err=%v", record.UID, err)
				return record, &PublicSyncError{Op: "update", UIDs: []string{record.UID}, Err: err}
			}
		}
	}

	// Invalidate cache
	s.invalidateCache(record.UID)

	s.FillShortURL(record)
	return record, nil
}

func (s *shortUrlService) Delete(id uint64) error {
	record, err := s.repo.FindByID(id)
	if err != nil {
		return err
	}
	if !s.inWorkspace(record) {
		return ErrShortURLNotFound
	}
	s.invalidateCache(record.UID)
	if err := s.repo.SoftDeleteWithDomainCount(record); err != nil {
		return err
	}
	// Disable the public wjoy_log row so the primary PHP path also stops serving
	// it. A failure here is NOT ignorable: the row was already soft-deleted in
	// the admin DB, so returning nil would leave the admin UI saying "deleted"
	// while the PHP path keeps 302-ing to the link. Surface it so the operator
	// knows, and let reconcile_dual_write retry.
	if s.wjoyLog != nil {
		if err := s.wjoyLog.SetStatus(record.UID, 0); err != nil {
			log.Printf("sync wjoy_log status on delete failed: uid=%s err=%v", record.UID, err)
			return &PublicSyncError{Op: "delete", UIDs: []string{record.UID}, Err: err}
		}
	}
	return nil
}

// BatchUpdate applies status and/or expiry to a set of short URLs. Returns the
// number successfully updated; keeps wjoy_log in sync per row.
func (s *shortUrlService) BatchUpdate(ids []uint64, status *int8, expireDays *int) (int64, error) {
	if len(ids) == 0 {
		return 0, errors.New("ids is empty")
	}
	if len(ids) > 200 {
		return 0, errors.New("too many ids; maximum is 200")
	}
	var updated int64
	for _, id := range ids {
		if _, err := s.Update(id, "", "", expireDays, status, nil, nil, nil); err == nil {
			updated++
		}
	}
	return updated, nil
}

func (s *shortUrlService) BatchDelete(ids []uint64) error {
	// Read records first to collect the exact set that will be deleted and to
	// invalidate their redirect caches.
	records := make([]model.ShortUrl, 0, len(ids))
	for _, id := range ids {
		record, err := s.repo.FindByID(id)
		if err != nil {
			return err
		}
		if !s.inWorkspace(record) {
			return ErrShortURLNotFound
		}
		s.invalidateCache(record.UID)
		records = append(records, *record)
	}
	if err := s.repo.BatchDeleteWithDomainCount(records); err != nil {
		return err
	}
	// Disable the public wjoy_log rows so the primary PHP path stops serving
	// them. Rows already soft-deleted locally cannot be rolled back, so collect
	// the per-row failures (rather than aborting on the first) and report the
	// failed subset instead of returning a misleading success.
	if s.wjoyLog != nil {
		var failed []string
		var lastErr error
		for _, r := range records {
			if err := s.wjoyLog.SetStatus(r.UID, 0); err != nil {
				log.Printf("sync wjoy_log status on batch delete failed: uid=%s err=%v", r.UID, err)
				failed = append(failed, r.UID)
				lastErr = err
			}
		}
		if len(failed) > 0 {
			return &PublicSyncError{Op: "batch_delete", UIDs: failed, Err: lastErr}
		}
	}
	return nil
}

func (s *shortUrlService) List(page, perPage int, filters repository.ShortUrlFilters) ([]model.ShortUrl, int64, error) {
	if s.scoped() {
		ws := s.workspaceID
		filters.WorkspaceID = &ws
	}
	urls, total, err := s.repo.List(page, perPage, filters)
	if err != nil {
		return nil, 0, err
	}
	s.FillShortURLs(urls)
	_ = fillLinkTags(s.db, urls)
	return urls, total, nil
}

// ExportQRCodes renders one PNG per requested link into a zip archive. Ids that
// do not resolve (deleted or unknown) are skipped rather than failing the whole
// archive; when nothing is left the caller gets ErrNoQRTarget.
func (s *shortUrlService) ExportQRCodes(ids []uint64, style pkg.QRCodeStyle) ([]byte, error) {
	targets, err := NormalizeQRTargets(ids)
	if err != nil {
		return nil, err
	}
	items := make([]QRExportItem, 0, len(targets))
	for _, id := range targets {
		rec, err := s.repo.FindByID(id)
		if err != nil || !s.inWorkspace(rec) {
			continue
		}
		if rec.ShortURL == "" {
			s.FillShortURL(rec)
		}
		url := rec.ShortURL
		if url == "" {
			continue
		}
		items = append(items, QRExportItem{UID: rec.UID, URL: url})
	}
	if len(items) == 0 {
		return nil, ErrNoQRTarget
	}
	return BuildQRCodeZip(items, style)
}

func (s *shortUrlService) Export(filters repository.ShortUrlFilters) ([]byte, error) {
	if s.scoped() {
		ws := s.workspaceID
		filters.WorkspaceID = &ws
	}
	// Fetch all matching records (up to 10000)
	urls, _, err := s.repo.List(1, 10000, filters)
	if err != nil {
		return nil, err
	}
	_ = fillLinkTags(s.db, urls)

	var buf bytes.Buffer
	// UTF-8 BOM: Excel on Windows reads a BOM-less CSV as GBK and mojibakes the
	// Chinese title column. The admin stats export already wrote it; this one
	// and the member export did not (#63 audit).
	buf.WriteString("\xEF\xBB\xBF")
	buf.WriteString("uid,long_url,title,clicks,status,created_at,tags\n")
	for _, u := range urls {
		line := fmt.Sprintf("%s,\"%s\",\"%s\",%d,%d,%s,\"%s\"\n",
			u.UID, csvSafeCell(u.LongURL), csvSafeCell(u.Title), u.Clicks, u.Status, u.CreatedAt.Format(time.RFC3339), csvSafeCell(LinkTagSummary(u.Tags)))
		buf.WriteString(line)
	}

	return buf.Bytes(), nil
}

// csvSafeCell neutralises CSV formula injection; the rule lives in pkg so every
// export (admin stats / audit / short links / member links) shares one copy.
func csvSafeCell(v string) string {
	return pkg.CSVSafeCell(v)
}

func (s *shortUrlService) ResolveByUID(uid string) (*model.ShortUrl, error) {
	// Try Redis cache first (status-aware).
	cacheKey := "shorturl:" + uid
	if cached, err := s.rdb.Get(s.rdb.Context(), cacheKey).Result(); err == nil && cached != "" {
		var rec cachedShortURL
		if json.Unmarshal([]byte(cached), &rec) == nil && rec.UID != "" && rec.Status == 1 && !rec.isExpired() {
			if rec.isNotStarted() {
				return nil, errors.New("short url not started")
			}
			return rec.toShortUrl(), nil
		}
		// Cache is stale (expired/disabled) — fall through to a fresh lookup.
	}

	// Cache miss: singleflight dedupes concurrent lookups for the same uid so a
	// cache stampede on a hot link does not hammer the database.
	record, err := s.sf.Do(uid, func() (*model.ShortUrl, error) {
		return s.resolveAndCache(uid)
	})
	return record, err
}

// resolveAndCache loads a short URL from the database (with legacy fallback),
// validates it, and writes a status-aware cache entry.
func (s *shortUrlService) resolveAndCache(uid string) (*model.ShortUrl, error) {
	record, err := s.repo.FindByUID(uid)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Fallback: try legacy wjoy_log table (PHP-era data not yet migrated)
			record = s.resolveFromLegacy(uid)
			if record == nil {
				return nil, errors.New("short url not found")
			}
		} else {
			return nil, err
		}
	}

	if err := s.validateRecord(record); err != nil {
		return nil, err
	}

	// P0-6: a blocked destination must never be served, even for links created
	// before detection was wired in. CheckURLViolation is a pure CPU rule scan
	// (no DNS, no HTTP), so running it on cache misses is cheap.
	if vr := pkg.CheckURLViolation(record.LongURL); vr.Status == pkg.ViolationBlocked {
		return nil, errors.New("short url blocked: " + vr.Reason)
	}

	// Cache the status-aware record. TTL is capped at 1h but shortened when the
	// link expires sooner so expired links are not served from cache.
	ttl := time.Hour
	if record.ExpireAt != nil {
		until := time.Until(*record.ExpireAt)
		if until > 0 && until < ttl {
			ttl = until
		}
	}
	rec := cachedShortURL{
		UID: record.UID, WorkspaceID: record.WorkspaceID, DomainID: record.DomainID, LongURL: record.LongURL, Status: record.Status,
		ExpireAt: record.ExpireAt, StartAt: record.StartAt, MaxVisits: record.MaxVisits, PasswordHash: record.PasswordHash,
		ForwardQuery: record.ForwardQuery, ForwardPath: record.ForwardPath,
		OGTitle: record.OGTitle, OGDescription: record.OGDescription, OGImage: record.OGImage,
		ConvTrack: record.ConvTrack,
	}
	if data, err := json.Marshal(&rec); err == nil {
		s.rdb.Set(s.rdb.Context(), "shorturl:"+uid, data, ttl)
	}
	return record, nil
}

// validateRecord checks expiry/status and returns nil if the record is
// servable, or a typed error (expired/disabled) if not.
func (s *shortUrlService) validateRecord(record *model.ShortUrl) error {
	if record.StartAt != nil && record.StartAt.After(time.Now()) {
		return errors.New("short url not started")
	}
	if record.ExpireAt != nil && record.ExpireAt.Before(time.Now()) {
		return errors.New("short url expired")
	}
	if record.Status != 1 {
		return errors.New("short url disabled")
	}
	return nil
}

// cachedShortURL is the status-aware, JSON-serialisable cache payload.
type cachedShortURL struct {
	UID           string     `json:"uid"`
	WorkspaceID   uint64     `json:"workspace_id,omitempty"`
	DomainID      *uint64    `json:"domain_id,omitempty"`
	LongURL       string     `json:"long_url"`
	Status        int8       `json:"status"`
	ExpireAt      *time.Time `json:"expire_at"`
	StartAt       *time.Time `json:"start_at,omitempty"`
	MaxVisits     *uint32    `json:"max_visits,omitempty"`
	PasswordHash  string     `json:"password_hash,omitempty"`
	ForwardQuery  bool       `json:"forward_query,omitempty"`
	ForwardPath   bool       `json:"forward_path,omitempty"`
	OGTitle       string     `json:"og_title,omitempty"`
	OGDescription string     `json:"og_description,omitempty"`
	OGImage       string     `json:"og_image,omitempty"`
	ConvTrack     bool       `json:"conv_track,omitempty"`
}

func (c cachedShortURL) isExpired() bool {
	return c.ExpireAt != nil && c.ExpireAt.Before(time.Now())
}

// isNotStarted reports a delayed link whose activation time is still ahead.
func (c cachedShortURL) isNotStarted() bool {
	return c.StartAt != nil && c.StartAt.After(time.Now())
}

func (c cachedShortURL) toShortUrl() *model.ShortUrl {
	return &model.ShortUrl{
		UID:           c.UID,
		WorkspaceID:   c.WorkspaceID,
		DomainID:      c.DomainID,
		LongURL:       c.LongURL,
		Status:        c.Status,
		ExpireAt:      c.ExpireAt,
		StartAt:       c.StartAt,
		MaxVisits:     c.MaxVisits,
		PasswordHash:  c.PasswordHash,
		HasPassword:   c.PasswordHash != "",
		ForwardQuery:  c.ForwardQuery,
		ForwardPath:   c.ForwardPath,
		OGTitle:       c.OGTitle,
		OGDescription: c.OGDescription,
		OGImage:       c.OGImage,
		ConvTrack:     c.ConvTrack,
	}
}

// singleflightGroup coalesces concurrent lookups for the same key.
type singleflightGroup struct {
	mu sync.Mutex
	m  map[string]*singleflightCall
}

type singleflightCall struct {
	wg  sync.WaitGroup
	val *model.ShortUrl
	err error
}

func (g *singleflightGroup) Do(key string, fn func() (*model.ShortUrl, error)) (*model.ShortUrl, error) {
	g.mu.Lock()
	if g.m == nil {
		g.m = make(map[string]*singleflightCall)
	}
	if c, ok := g.m[key]; ok {
		g.mu.Unlock()
		c.wg.Wait()
		return c.val, c.err
	}
	c := &singleflightCall{}
	c.wg.Add(1)
	g.m[key] = c
	g.mu.Unlock()

	c.val, c.err = fn()
	c.wg.Done()

	g.mu.Lock()
	delete(g.m, key)
	g.mu.Unlock()
	return c.val, c.err
}

// resolveFromLegacy queries the PHP-era wjoy_log table as a fallback.
// Columns: uid, longurl (no underscore), expire_at, clicks.
func (s *shortUrlService) resolveFromLegacy(uid string) *model.ShortUrl {
	if s.db == nil {
		return nil
	}

	type legacyRow struct {
		LongURL      string `gorm:"column:longurl"`
		ExpireAt     *time.Time
		PasswordHash string
		Status       int8
	}
	var row legacyRow
	// Check if wjoy_log table exists before querying (avoids noise on fresh
	// installs). The result is cached for the process lifetime.
	if !s.legacyTable.tableExists(s.db) {
		return nil
	}

	err := s.db.Table("wjoy_log").
		Select("longurl, expire_at, password_hash, status").
		Where("uid = ?", uid).
		Limit(1).
		Scan(&row).Error
	if err != nil || row.LongURL == "" {
		return nil
	}

	// Handle base64-encoded legacy URLs
	if dec, decErr := base64decodeSafe(row.LongURL); decErr == nil && dec != "" {
		row.LongURL = dec
	}

	// status is honoured rather than assumed: admin/member deletes and disables
	// only flip wjoy_log.status, so a hard-coded 1 here resurrected every
	// deleted link on the Go path (/r/:code 302 while do.php 404) for a full
	// cache TTL, and then re-cached it.
	return &model.ShortUrl{
		UID:          uid,
		LongURL:      row.LongURL,
		Status:       row.Status,
		ExpireAt:     row.ExpireAt,
		PasswordHash: row.PasswordHash,
		Source:       "legacy",
	}
}

// ValidateCreatePolicy runs the governance gates shared by every write path:
// violation rules (blocking / review queue), the admin expiry whitelist and the
// custom-code switch plus format check (#4/#62/#63). Keeping them in one place
// is what stops the member console from silently accepting what the admin and
// public API paths reject.
//
// Empty longURL skips the violation scan (an edit that keeps the target) and a
// nil expireDays skips the whitelist (an edit that keeps the expiry), so callers
// pass only the fields they are actually changing.
func (s *shortUrlService) ValidateCreatePolicy(longURL, custom string, expireDays *int, source, ip string) error {
	if longURL != "" {
		// P0-6: reject clearly-blocked URLs and queue suspicious ones for review.
		if err := s.checkViolation(longURL, source, ip); err != nil {
			return err
		}
	}
	if expireDays != nil {
		if err := s.expireDaysAllowed(*expireDays); err != nil {
			return err
		}
	}
	if strings.TrimSpace(custom) == "" {
		return nil
	}
	// #4: the "允许自定义短码" switch is a governance gate; honouring it only in
	// PHP meant the admin UI showed it closed while Go paths ignored it.
	if !s.allowCustomCode() {
		return ErrCustomCodeDisabled
	}
	if err := validateCustomCode(custom); err != nil {
		return err
	}
	return nil
}

// validateCustomCode enforces the v1.27 custom code contract: 3-16 characters
// of [a-z0-9_-] starting alphanumeric (ErrCustomCodeFormat) and not a
// reserved top-level path (ErrCustomCodeReserved).
func validateCustomCode(custom string) error {
	if !pkg.CustomCodePattern.MatchString(custom) {
		return ErrCustomCodeFormat
	}
	if pkg.IsReservedShortCode(custom) {
		return ErrCustomCodeReserved
	}
	return nil
}

func (s *shortUrlService) invalidateCache(uid string) {
	if s.rdb == nil || uid == "" {
		return
	}
	ctx := s.rdb.Context()
	s.rdb.Del(ctx, "shorturl:"+uid)
}

// InvalidateCache is the exported form of invalidateCache for write paths that
// live outside this service (member console deletes/edits, #63).
func (s *shortUrlService) InvalidateCache(uid string) { s.invalidateCache(uid) }

// ValidateURL is the exported form of validateURL for handler-side outbound
// requests (link health checks, title scraping) that need SSRF-safe validation.
// RenewIfExpired reactivates a soft-expired record in place. When expireDays is
// 0 the link becomes permanent; otherwise the window restarts from now.
// Shared by the public API path and the member console path so the same URL
// behaves identically regardless of entry point.
func (s *shortUrlService) RenewIfExpired(existing *model.ShortUrl, expireDays int) {
	if existing == nil || existing.ExpireAt == nil || !existing.ExpireAt.Before(time.Now()) {
		return
	}
	if expireDays > 0 {
		exp := time.Now().Add(time.Duration(expireDays) * 24 * time.Hour)
		existing.ExpireAt = &exp
	} else {
		existing.ExpireAt = nil
	}
	existing.Status = 1
	_ = s.repo.Update(existing)
	// Mirror the renewal into the PHP-facing wjoy_log row as well: without it
	// the public API / admin console reports the link as renewed while do.php
	// still reads the expired row and answers 410 — the two redirect paths
	// disagree, which is the exact class of bug this service exists to avoid.
	if s.wjoyLog != nil {
		_ = s.wjoyLog.Update(existing.UID, existing.LongURL, existing.URLHash, existing.ExpireAt, nil)
		_ = s.wjoyLog.SetStatus(existing.UID, 1)
	}
	// The cache still holds the expired snapshot (status/expire_at), so without
	// this drop the renewed link keeps 410-ing on /r/:code until the TTL lapses.
	s.invalidateCache(existing.UID)
}

func ValidateURL(rawURL string) error { return validateURL(rawURL) }

// validateURL performs SSRF-safe validation of a URL.
func validateURL(rawURL string) error {
	if rawURL == "" {
		return ErrURLInvalid
	}
	if len(rawURL) > 2048 {
		return ErrURLTooLong
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ErrURLInvalid
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return ErrURLInvalid
	}

	if parsed.Hostname() == "" {
		return ErrURLInvalid
	}

	if parsed.User != nil {
		return ErrURLInvalid
	}

	if parsed.Port() != "" {
		// Port is present, it's fine as long as it's valid (url.Parse handles this)
	}

	// Distinguish a genuine private/reserved host (SSRF, permanent) from a
	// transient DNS resolution failure, so callers can show a "retry later"
	// hint instead of a misleading "host not allowed".
	priv, dnsErr := classifyHost(parsed.Hostname())
	if dnsErr != nil {
		return ErrDNSResolve
	}
	if priv {
		return ErrSSRFBlocked
	}

	return nil
}

// privateHostCache caches DNS resolution results per hostname (5-minute TTL) so
// a 100-URL batch sharing a few domains does not perform hundreds of blocking
// DNS lookups. Bounded: cleared when it grows past 2048 entries.
var privateHostCache = struct {
	mu    sync.Mutex
	items map[string]privateHostEntry
}{items: make(map[string]privateHostEntry)}

type privateHostEntry struct {
	private bool
	err     error
	expiry  time.Time
}

const privateHostCacheTTL = 5 * time.Minute

// classifyHost returns (isPrivate, dnsErr). dnsErr is non-nil only when the
// hostname could not be resolved at all — a transient condition, distinct from
// a host that resolves to a private/reserved address.
func classifyHost(host string) (bool, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".local") {
		return true, nil
	}

	// Literal IP: cheap, no DNS, no caching needed.
	if ip := net.ParseIP(host); ip != nil {
		return isPrivateIP(ip), nil
	}

	// Cached result.
	privateHostCache.mu.Lock()
	if e, ok := privateHostCache.items[host]; ok && time.Now().Before(e.expiry) {
		privateHostCache.mu.Unlock()
		return e.private, e.err
	}
	privateHostCache.mu.Unlock()

	private, err := isPrivateHostResolve(host)

	privateHostCache.mu.Lock()
	if len(privateHostCache.items) > 2048 {
		privateHostCache.items = make(map[string]privateHostEntry)
	}
	// Never cache transient DNS failures — only cache definitive verdicts.
	if err == nil {
		privateHostCache.items[host] = privateHostEntry{private: private, err: err, expiry: time.Now().Add(privateHostCacheTTL)}
	}
	privateHostCache.mu.Unlock()
	return private, err
}

// isPrivateHostResolve performs the actual DNS lookup; kept separate from the
// cache wrapper so the resolution logic stays straightforward.
//   - (true, nil)  → resolves to a private/reserved address (SSRF, permanent)
//   - (false, nil) → resolves to public addresses only
//   - (_, err)     → hostname did not resolve at all (transient)
func isPrivateHostResolve(host string) (bool, error) {
	addrs, err := net.LookupHost(host)
	if err != nil || len(addrs) == 0 {
		if err == nil {
			err = errors.New("no address returned for host")
		}
		return false, err
	}
	for _, addr := range addrs {
		resolved := net.ParseIP(addr)
		if resolved == nil || isPrivateIP(resolved) {
			return true, nil
		}
	}
	return false, nil
}

// reservedRanges are the CIDRs PHP's FILTER_FLAG_NO_RES_RANGE rejects but Go's
// standard helpers do not. Without them the two create paths disagreed on the
// same URL: Go accepted a host resolving to e.g. 0.0.0.0/8 or 100.64.0.0/10
// while PHP refused it (#63). The list mirrors
//   - PHP: FILTER_FLAG_NO_PRIV_RANGE | FILTER_FLAG_NO_RES_RANGE
//   - the named ranges in RFC 5735 / RFC 6598 / RFC 2544.
var reservedRanges = func() []*net.IPNet {
	cidrs := []string{
		"0.0.0.0/8",       // "this network"
		"100.64.0.0/10",   // carrier-grade NAT
		"192.0.0.0/24",    // IETF protocol assignments
		"192.0.2.0/24",    // TEST-NET-1
		"198.18.0.0/15",   // benchmarking
		"198.51.100.0/24", // TEST-NET-2
		"203.0.113.0/24",  // TEST-NET-3
		"240.0.0.0/4",     // reserved (includes 255.255.255.255)
		"2001:db8::/32",   // documentation
	}
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, c := range cidrs {
		if _, n, err := net.ParseCIDR(c); err == nil {
			out = append(out, n)
		}
	}
	return out
}()

// isPrivateIP reports whether an address must not be reachable by the shortener:
// loopback, RFC1918 private, link-local, multicast, unspecified, or one of the
// reserved/documentation ranges. This is the Go counterpart of PHP's isPrivateHost
// address test and the two are asserted to agree by TestSSRFParityWithPHP.
func isPrivateIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	for _, n := range reservedRanges {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func md5Hash(input string) string {
	h := md5.Sum([]byte(input))
	return hex.EncodeToString(h[:])
}

// urlScopeKey builds the per-owner dedup scope used by urlHash. It mirrors the
// PHP-side url_scope_key()/url_scope_hash() so the Go and PHP paths land on the
// same url_hash value for the same (URL, owner) pair.
//
// Scope semantics:
//   - member scope "m:<id>" -> one short link per URL per member. Two different
//     members shortening the same URL get separate links (each can set its own
//     expiry/password), and the same member re-submitting gets the existing one.
//   - everything else -> "w:0", the legacy global semantics (one link per URL).
//     This covers anonymous submissions, API-key calls AND admin-console
//     creations.
//
// Note: admin-console creations deliberately fall into "w:0" rather than a
// per-admin "w:<id>" bucket. The PHP front end (api.php / batch.php /
// do.php) only knows a member id and can therefore never compute "w:<id>"; if
// the admin console used a per-admin scope, a link created there would get a
// different url_hash than the same URL submitted through the PHP front, and the
// two redirect paths would disagree about whether the link already exists.
// Keeping admins in the global bucket preserves the pre-upgrade behaviour and
// guarantees the Go and PHP implementations stay interchangeable.
const urlScopeSeparator = "\x1f"

func urlScopeKey(memberID, createdBy *uint64) string {
	_ = createdBy // kept for signature parity with the PHP/legacy call sites
	if memberID != nil && *memberID > 0 {
		return fmt.Sprintf("m:%d", *memberID)
	}
	return "w:0"
}

// urlHash returns the scoped MD5 of a URL. It replaces the plain MD5(url) that
// was globally unique, so the same URL can back several links (one per member)
// while collisions in the dedup key can no longer happen between distinct URLs.
func urlHash(longURL, scopeKey string) string {
	return md5Hash(longURL + urlScopeSeparator + scopeKey)
}

// hashPassword returns the bcrypt hash of an access password, or "" when the
// password is empty (link stays open). Longer inputs are rejected up-front to
// keep bcrypt from choking on absurd payloads.
func hashPassword(password string) (string, error) {
	password = strings.TrimSpace(password)
	if password == "" {
		return "", nil
	}
	if len(password) > 72 {
		return "", errors.New("password too long (max 72 bytes)")
	}
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func isDuplicateError(err error) bool {
	return strings.Contains(err.Error(), "Duplicate entry") || strings.Contains(err.Error(), "1062")
}

// base64decodeSafe decodes a base64 string and returns the decoded value
// only if it looks like a valid http(s) URL. Used for legacy wjoy_log rows.
func base64decodeSafe(s string) (string, error) {
	dec, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", err
	}
	result := string(dec)
	if !strings.HasPrefix(result, "http://") && !strings.HasPrefix(result, "https://") {
		return "", fmt.Errorf("not a valid URL")
	}
	return result, nil
}

// PublicShortURL builds the full public short URL from a uid.
func PublicShortURL(uid string) string {
	cfg := config.Get()
	base := strings.TrimRight(cfg.Public.BaseURL, "/")
	return base + "/" + uid
}

// absoluteShortURL resolves the copy-ready address of a single row: the row's own
// bound domain when it has one, otherwise the deployment's public base URL.
// A domain id that is not present in domains (deleted, or never bound) falls back
// to the base URL rather than guessing a host.
func absoluteShortURL(uid string, domainID *uint64, domains map[uint64]model.Domain, base string) string {
	if domainID != nil {
		if d, ok := domains[*domainID]; ok && d.Domain != "" {
			scheme := d.Scheme
			if scheme == "" {
				scheme = "https"
			}
			return scheme + "://" + d.Domain + "/" + uid
		}
	}
	return strings.TrimRight(base, "/") + "/" + uid
}

// domainsByID reads the bound domains once for a fill pass. Domain tables stay
// small (a deployment binds a handful of hosts), so one query per list page is
// cheaper than resolving each row and avoids the N+1 a per-record lookup would
// introduce on 100-row batch responses. On a read error it returns what it has,
// which degrades to the base URL rather than failing an otherwise valid listing.
func (s *shortUrlService) domainsByID() map[uint64]model.Domain {
	if s.domainRepo == nil {
		return map[uint64]model.Domain{}
	}
	list, err := s.domainRepo.List(nil)
	if err != nil {
		return map[uint64]model.Domain{}
	}
	return domainsFromList(list)
}

// domainsFromList snapshots the domain table into the lookup the address builder
// needs. Every fill path goes through here so the two services cannot diverge.
func domainsFromList(list []model.Domain) map[uint64]model.Domain {
	out := make(map[uint64]model.Domain, len(list))
	for _, d := range list {
		out[d.ID] = d
	}
	return out
}

// applyShortURLs fills the absolute address of every row in place.
func applyShortURLs(urls []model.ShortUrl, domains map[uint64]model.Domain, base string) {
	for i := range urls {
		markHasPassword(&urls[i])
		urls[i].ShortURL = absoluteShortURL(urls[i].UID, urls[i].DomainID, domains, base)
	}
}

// markHasPassword derives the serialised has_password flag from the (never
// serialised) hash. Every response that carries a ShortUrl goes through the
// Fill* helpers, so deriving it there keeps the flag from coming back false on
// whichever path forgot to set it — the create/edit responses used to report
// has_password=false for a link that did have a password, which the edit form
// reads to decide whether "保留现有密码" is offered.
func markHasPassword(record *model.ShortUrl) {
	if record == nil {
		return
	}
	record.HasPassword = record.PasswordHash != ""
}

// FillShortURLs populates the absolute short_url of each row in place. Callers
// are handler boundaries that return records to a client; the redirect path
// (ResolveByUID / resolveAndCache) deliberately never calls this, because it does
// not need the address and must not pay for a domain read.
func (s *shortUrlService) FillShortURLs(urls []model.ShortUrl) {
	if len(urls) == 0 {
		return
	}
	applyShortURLs(urls, s.domainsByID(), config.Get().Public.BaseURL)
}

// FillShortURL is the single-record form of FillShortURLs. It assigns through
// the pointer on purpose: wrapping the record in a value slice would fill a copy.
func (s *shortUrlService) FillShortURL(record *model.ShortUrl) {
	if record == nil {
		return
	}
	markHasPassword(record)
	record.ShortURL = absoluteShortURL(record.UID, record.DomainID, s.domainsByID(), config.Get().Public.BaseURL)
}

// FillShortURLOutcomes fills every record of a batch result with one domain read.
func (s *shortUrlService) FillShortURLOutcomes(outcomes []BatchOutcome) {
	domains := s.domainsByID()
	base := config.Get().Public.BaseURL
	for _, o := range outcomes {
		if o.Record == nil {
			continue
		}
		markHasPassword(o.Record)
		o.Record.ShortURL = absoluteShortURL(o.Record.UID, o.Record.DomainID, domains, base)
	}
}

// sameUint64Ptr reports whether two *uint64 point to equal values. nil is
// treated as a distinct value so that changing nil<->id is detected.
func sameUint64Ptr(a, b *uint64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
