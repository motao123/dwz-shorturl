package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"dwz-admin/internal/model"
	"dwz-admin/internal/pkg"
	"dwz-admin/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// LinkRuleStore loads, caches and evaluates conditional redirect rules (v1.16)
// for the redirect hot path. Rules are cached in Redis under linkrules:<uid> so
// a redirect costs one Redis GET; admin writes drop the key, making every
// instance converge immediately. An empty rule set is cached too (links
// without rules are the overwhelming majority).
type LinkRuleStore struct {
	db     *gorm.DB
	rdb    *redis.Client
	logger *zap.Logger
}

const (
	linkRuleCachePrefix = "linkrules:"
	linkRuleCacheTTL    = 5 * time.Minute
)

func NewLinkRuleStore(db *gorm.DB, rdb *redis.Client, logger *zap.Logger) *LinkRuleStore {
	return &LinkRuleStore{db: db, rdb: rdb, logger: logger}
}

// ruleRowToSpec converts a stored row into the evaluator representation.
// Malformed JSON rows are reported as ok=false and skipped so a corrupt row can
// never break the redirect hot path.
func ruleRowToSpec(row model.LinkRule) (pkg.LinkRuleSpec, bool) {
	spec := pkg.LinkRuleSpec{
		ID:        row.ID,
		Priority:  row.Priority,
		Enabled:   row.Enabled,
		Name:      row.Name,
		Action:    row.Action,
		TargetURL: row.TargetURL,
	}
	if raw := strings.TrimSpace(row.Conditions); raw != "" {
		if err := json.Unmarshal([]byte(raw), &spec.Conditions); err != nil {
			return spec, false
		}
	}
	if raw := strings.TrimSpace(row.Targets); raw != "" {
		if err := json.Unmarshal([]byte(raw), &spec.Targets); err != nil {
			return spec, false
		}
	}
	return spec, true
}

// linkRuleToDTO exposes stored rule rows with parsed JSON columns so the admin
// console never has to double-parse strings.
func linkRuleToDTO(row model.LinkRule) linkRuleDTO {
	spec, _ := ruleRowToSpec(row)
	return linkRuleDTO{
		ID:         row.ID,
		Name:       row.Name,
		Priority:   row.Priority,
		Enabled:    row.Enabled,
		Conditions: spec.Conditions,
		Action:     row.Action,
		TargetURL:  row.TargetURL,
		Targets:    spec.Targets,
	}
}

// enabledByUID loads enabled rules for a link uid through the Redis cache.
// Any error (Redis down, missing table during a rolling upgrade, corrupt cache
// entry) degrades to "no rules" — the redirect still serves the default URL.
func (s *LinkRuleStore) enabledByUID(uid string) []pkg.LinkRuleSpec {
	if s == nil || s.db == nil || uid == "" {
		return nil
	}
	key := linkRuleCachePrefix + uid
	if s.rdb != nil {
		if raw, err := s.rdb.Get(s.rdb.Context(), key).Result(); err == nil && raw != "" {
			var cached []pkg.LinkRuleSpec
			if json.Unmarshal([]byte(raw), &cached) == nil {
				return cached
			}
		}
	}
	var rows []model.LinkRule
	err := s.db.Table("link_rules").
		Select("link_rules.*").
		Joins("JOIN short_urls ON short_urls.id = link_rules.short_url_id").
		Where("short_urls.uid = ? AND short_urls.deleted_at IS NULL AND link_rules.enabled = ?", uid, true).
		Order("link_rules.priority ASC, link_rules.id ASC").
		Find(&rows).Error
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("load link rules failed; serving default target", zap.String("uid", uid), zap.Error(err))
		}
		return nil
	}
	specs := make([]pkg.LinkRuleSpec, 0, len(rows))
	for _, row := range rows {
		if sp, ok := ruleRowToSpec(row); ok && sp.Enabled {
			specs = append(specs, sp)
		}
	}
	if s.rdb != nil {
		if data, mErr := json.Marshal(specs); mErr == nil {
			if setErr := s.rdb.Set(s.rdb.Context(), key, data, linkRuleCacheTTL).Err(); setErr != nil && s.logger != nil {
				s.logger.Debug("cache link rules failed", zap.String("uid", uid), zap.Error(setErr))
			}
		}
	}
	return specs
}

// Evaluate returns the destination URL override for a visitor, or "" when no
// rule matched (caller falls back to the default long URL).
func (s *LinkRuleStore) Evaluate(uid string, ctx pkg.RedirectContext) (string, uint64) {
	specs := s.enabledByUID(uid)
	if len(specs) == 0 {
		return "", 0
	}
	target, ruleID, ok := pkg.EvaluateLinkRules(specs, ctx)
	if !ok {
		return "", 0
	}
	return target, ruleID
}

// List returns all rules of a link ordered by evaluation order.
func (s *LinkRuleStore) List(shortURLID uint64) ([]model.LinkRule, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("link rule store unavailable")
	}
	var rows []model.LinkRule
	err := s.db.Where("short_url_id = ?", shortURLID).Order("priority ASC, id ASC").Find(&rows).Error
	return rows, err
}

// Replace atomically swaps the full rule set of a link and invalidates the
// redirect cache key.
func (s *LinkRuleStore) Replace(shortURLID, workspaceID uint64, uid string, specs []pkg.LinkRuleSpec) ([]model.LinkRule, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("link rule store unavailable")
	}
	if workspaceID == 0 {
		workspaceID = service.DefaultWorkspaceID
	}
	rows := make([]model.LinkRule, 0, len(specs))
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("short_url_id = ?", shortURLID).Delete(&model.LinkRule{}).Error; err != nil {
			return err
		}
		for _, sp := range specs {
			condJSON, mErr := json.Marshal(sp.Conditions)
			if mErr != nil {
				return mErr
			}
			targetsJSON, mErr := json.Marshal(sp.Targets)
			if mErr != nil {
				return mErr
			}
			if sp.Targets == nil {
				targetsJSON = []byte("[]")
			}
			row := model.LinkRule{
				ShortURLID:  shortURLID,
				WorkspaceID: workspaceID,
				Name:        sp.Name,
				Priority:    sp.Priority,
				Enabled:     sp.Enabled,
				Conditions:  string(condJSON),
				Action:      sp.Action,
				TargetURL:   sp.TargetURL,
				Targets:     string(targetsJSON),
			}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			rows = append(rows, row)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.Invalidate(uid)
	return rows, nil
}

// Invalidate drops the cached rule set for a link uid.
func (s *LinkRuleStore) Invalidate(uid string) {
	if s == nil || s.rdb == nil || uid == "" {
		return
	}
	_ = s.rdb.Del(s.rdb.Context(), linkRuleCachePrefix+uid).Err()
}

// --- Admin API ---

// linkRuleDTO is the admin console / API representation of a rule.
type linkRuleDTO struct {
	ID         uint64                 `json:"id"`
	Name       string                 `json:"name"`
	Priority   int                    `json:"priority"`
	Enabled    bool                   `json:"enabled"`
	Conditions pkg.LinkRuleConditions `json:"conditions"`
	Action     string                 `json:"action"`
	TargetURL  string                 `json:"target_url"`
	Targets    []pkg.LinkRuleTarget   `json:"targets"`
}

// ReplaceLinkRulesRequest replaces the entire rule set of a link. Sending an
// empty list clears all rules.
type ReplaceLinkRulesRequest struct {
	Rules []pkg.LinkRuleSpec `json:"rules"`
}

// LinkRuleHandler exposes the per-link conditional redirect rule endpoints.
type LinkRuleHandler struct {
	store     *LinkRuleStore
	svc       service.ShortUrlService
	memberSvc service.MemberApiService
	auditSvc  service.AuditService
}

func NewLinkRuleHandler(store *LinkRuleStore, svc service.ShortUrlService, auditSvc service.AuditService) *LinkRuleHandler {
	return &LinkRuleHandler{store: store, svc: svc, auditSvc: auditSvc}
}

// WithMemberService enables the member-scoped rule endpoints (v1.24).
func (h *LinkRuleHandler) WithMemberService(svc service.MemberApiService) *LinkRuleHandler {
	h.memberSvc = svc
	return h
}

func linkRuleDTOs(rows []model.LinkRule) []linkRuleDTO {
	out := make([]linkRuleDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, linkRuleToDTO(r))
	}
	return out
}

// List returns the ordered rule set of a link owned by the request workspace.
func (h *LinkRuleHandler) List(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	record, err := h.svc.WithWorkspace(workspaceID(c)).GetByID(id)
	if err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
		return
	}
	rows, err := h.store.List(id)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to load rules")
		return
	}
	pkg.Success(c, gin.H{"short_url_id": id, "uid": record.UID, "rules": linkRuleDTOs(rows)})
}

// Replace validates and atomically replaces the rule set of a link. Every
// destination URL goes through the same SSRF-safe validator as link creation;
// the redirect cache key is dropped so the change is live on the next hit.
func (h *LinkRuleHandler) Replace(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	var req ReplaceLinkRulesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid request body")
		return
	}
	record, err := h.svc.WithWorkspace(workspaceID(c)).GetByID(id)
	if err != nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
		return
	}
	specs, err := pkg.ValidateLinkRules(req.Rules)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	for _, u := range pkg.LinkRuleURLs(specs) {
		if vErr := service.ValidateURL(u); vErr != nil {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "跳转目标地址不可用："+vErr.Error())
			return
		}
	}
	rows, err := h.store.Replace(id, workspaceID(c), record.UID, specs)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to save rules")
		return
	}
	auditLog(c, h.auditSvc, "link_rule", "link_rule_update", id,
		fmt.Sprintf(`{"uid":%s,"count":%d}`, strconv.Quote(record.UID), len(rows)))
	pkg.Success(c, gin.H{"short_url_id": id, "uid": record.UID, "rules": linkRuleDTOs(rows)})
}

// --- Member API (v1.24) ---

// memberOwnedLink resolves a link owned by the signed-in member. Foreign or
// missing links answer the same 404 so ids cannot be enumerated across members.
func (h *LinkRuleHandler) memberOwnedLink(c *gin.Context, id uint64) (*model.ShortUrl, bool) {
	if h.memberSvc == nil {
		pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
		return nil, false
	}
	record, err := h.memberSvc.GetOwnedLink(c.GetUint64("member_id"), id)
	if err != nil {
		if errors.Is(err, service.ErrMemberLinkNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
			pkg.Fail(c, http.StatusNotFound, pkg.CodeNotFound, "short url not found")
			return nil, false
		}
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to load short url")
		return nil, false
	}
	return record, true
}

// MemberList returns the ordered rule set of one of the member's own links.
func (h *LinkRuleHandler) MemberList(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	record, ok := h.memberOwnedLink(c, id)
	if !ok {
		return
	}
	rows, err := h.store.List(id)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to load rules")
		return
	}
	pkg.Success(c, gin.H{"short_url_id": id, "uid": record.UID, "rules": linkRuleDTOs(rows)})
}

// MemberReplace validates and atomically replaces the rule set of one of the
// member's own links. It shares the exact validation (SSRF-safe target checks,
// rule schema, cache invalidation in LinkRuleStore.Replace) with the admin
// endpoint; the redirect evaluator is the same for every link.
func (h *LinkRuleHandler) MemberReplace(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "invalid id")
		return
	}
	record, ok := h.memberOwnedLink(c, id)
	if !ok {
		return
	}
	var req ReplaceLinkRulesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeValidation, "invalid request body")
		return
	}
	specs, err := pkg.ValidateLinkRules(req.Rules)
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, err.Error())
		return
	}
	for _, u := range pkg.LinkRuleURLs(specs) {
		if vErr := service.ValidateURL(u); vErr != nil {
			pkg.Fail(c, http.StatusBadRequest, pkg.CodeBadRequest, "跳转目标地址不可用："+vErr.Error())
			return
		}
	}
	rows, err := h.store.Replace(id, record.WorkspaceID, record.UID, specs)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError, pkg.CodeInternalError, "failed to save rules")
		return
	}
	pkg.Success(c, gin.H{"short_url_id": id, "uid": record.UID, "rules": linkRuleDTOs(rows)})
}
