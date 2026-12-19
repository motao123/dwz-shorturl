package service

import (
	"net/url"
	"strings"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
)

// Global admin search (P1-6). Searches the resources an operator looks up most
// often by identifier (short code / username / domain / report ticket) and
// returns small, permission-filtered groups. Each item carries the admin path
// (with keyword query) the console navigates to, so the list page opens
// pre-filtered.
const (
	searchGroupLimit = 5
	searchMinRunes   = 2
)

// SearchItem is one clickable result row.
type SearchItem struct {
	ID       uint64 `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Path     string `json:"path"`
	Badge    string `json:"badge,omitempty"`
}

// SearchGroup is a titled set of results (one resource type).
type SearchGroup struct {
	Key   string       `json:"key"`
	Label string       `json:"label"`
	Items []SearchItem `json:"items"`
}

// SearchResult is the global search response.
type SearchResult struct {
	Query  string        `json:"query"`
	Total  int           `json:"total"`
	Groups []SearchGroup `json:"groups"`
}

// SearchService executes permission-aware admin search.
type SearchService interface {
	Search(query string, perms []string, super bool, workspaceID uint64) (*SearchResult, error)
}

type searchService struct {
	db *gorm.DB
}

func NewSearchService(db *gorm.DB) SearchService {
	return &searchService{db: db}
}

// escapeLike neutralises LIKE wildcards in user input so "%" / "_" match
// literally. MySQL's default LIKE escape character is backslash.
func escapeLike(v string) string {
	v = strings.ReplaceAll(v, "\\", "\\\\")
	v = strings.ReplaceAll(v, "%", "\\%")
	v = strings.ReplaceAll(v, "_", "\\_")
	return v
}

func searchAllowed(perms []string, super bool, required string) bool {
	if super {
		return true
	}
	for _, p := range perms {
		if p == required || p == "*" {
			return true
		}
	}
	return false
}

func truncateRunes(v string, max int) string {
	v = strings.TrimSpace(v)
	r := []rune(v)
	if len(r) <= max {
		return v
	}
	return string(r[:max]) + "…"
}

func (s *searchService) Search(query string, perms []string, super bool, workspaceID uint64) (*SearchResult, error) {
	out := &SearchResult{Query: query, Groups: []SearchGroup{}}
	if s.db == nil || len([]rune(query)) < searchMinRunes {
		return out, nil
	}
	like := "%" + escapeLike(query) + "%"

	if searchAllowed(perms, super, "short_urls.read") {
		var rows []model.ShortUrl
		q := s.db.Model(&model.ShortUrl{}).
			Select("id, uid, long_url, title, health_status").
			Where("uid LIKE ? OR title LIKE ? OR long_url LIKE ?", like, like, like)
		if workspaceID > 0 {
			q = q.Where("workspace_id = ?", workspaceID)
		}
		if err := q.Order("id DESC").Limit(searchGroupLimit).Find(&rows).Error; err != nil {
			return nil, err
		}
		group := SearchGroup{Key: "short_urls", Label: "短链", Items: []SearchItem{}}
		for _, r := range rows {
			title := r.UID
			if r.Title != "" {
				title += " · " + truncateRunes(r.Title, 30)
			}
			badge := ""
			switch r.HealthStatus {
			case "broken":
				badge = "目标失效"
			case "warning":
				badge = "目标待观察"
			}
			group.Items = append(group.Items, SearchItem{
				ID:       r.ID,
				Title:    title,
				Subtitle: truncateRunes(r.LongURL, 90),
				Path:     "/short-urls?keyword=" + url.QueryEscape(r.UID),
				Badge:    badge,
			})
		}
		out.Groups = append(out.Groups, group)
	}

	if searchAllowed(perms, super, "members.read") {
		var rows []model.Member
		if err := s.db.Model(&model.Member{}).
			Select("id, username, email, email_verified").
			Where("username LIKE ? OR email LIKE ?", like, like).
			Order("id DESC").Limit(searchGroupLimit).Find(&rows).Error; err != nil {
			return nil, err
		}
		group := SearchGroup{Key: "members", Label: "注册用户", Items: []SearchItem{}}
		for _, r := range rows {
			badge := ""
			if r.EmailVerified == 0 {
				badge = "邮箱未验证"
			}
			group.Items = append(group.Items, SearchItem{
				ID:       r.ID,
				Title:    r.Username,
				Subtitle: r.Email,
				Path:     "/members?keyword=" + url.QueryEscape(r.Username),
				Badge:    badge,
			})
		}
		out.Groups = append(out.Groups, group)
	}

	if searchAllowed(perms, super, "domains.read") {
		var rows []model.Domain
		q := s.db.Model(&model.Domain{}).
			Select("id, domain, name, status").
			Where("domain LIKE ? OR name LIKE ?", like, like)
		if workspaceID > 0 {
			q = q.Where("workspace_id = ?", workspaceID)
		}
		if err := q.Order("id DESC").Limit(searchGroupLimit).Find(&rows).Error; err != nil {
			return nil, err
		}
		group := SearchGroup{Key: "domains", Label: "域名", Items: []SearchItem{}}
		for _, r := range rows {
			badge := "已停用"
			if r.Status == 1 {
				badge = "启用"
			}
			group.Items = append(group.Items, SearchItem{
				ID:       r.ID,
				Title:    r.Domain,
				Subtitle: r.Name,
				Path:     "/domains?keyword=" + url.QueryEscape(r.Domain),
				Badge:    badge,
			})
		}
		out.Groups = append(out.Groups, group)
	}

	if searchAllowed(perms, super, "violations.read") {
		var rows []model.ViolationReview
		if err := s.db.Model(&model.ViolationReview{}).
			Select("id, url, uid, reason, ticket, reviewed").
			Where("url LIKE ? OR reason LIKE ? OR ticket LIKE ? OR uid LIKE ?", like, like, like, like).
			Order("id DESC").Limit(searchGroupLimit).Find(&rows).Error; err != nil {
			return nil, err
		}
		group := SearchGroup{Key: "violations", Label: "违规审核", Items: []SearchItem{}}
		for _, r := range rows {
			title := r.Reason
			if title == "" {
				title = "违规记录 #" + uintToString(r.ID)
			}
			keyword := r.Ticket
			if keyword == "" {
				keyword = r.UID
			}
			if keyword == "" {
				keyword = r.URL
			}
			badge := "已审核"
			if r.Reviewed == 0 {
				badge = "待审核"
			}
			group.Items = append(group.Items, SearchItem{
				ID:       r.ID,
				Title:    truncateRunes(title, 40),
				Subtitle: truncateRunes(r.URL, 90),
				Path:     "/violations?keyword=" + url.QueryEscape(keyword),
				Badge:    badge,
			})
		}
		out.Groups = append(out.Groups, group)
	}

	// Keep only non-empty groups in the response, preserving a stable order.
	filtered := make([]SearchGroup, 0, len(out.Groups))
	for _, g := range out.Groups {
		if len(g.Items) > 0 {
			filtered = append(filtered, g)
			out.Total += len(g.Items)
		}
	}
	out.Groups = filtered
	return out, nil
}

func uintToString(v uint64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
