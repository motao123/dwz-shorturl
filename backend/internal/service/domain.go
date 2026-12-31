package service

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"dwz-admin/internal/config"
	"dwz-admin/internal/model"
	"dwz-admin/internal/repository"
)

// DomainFallbackSettings carries the three optional special-redirect targets
// for one domain (v1.41). Empty strings disable that fallback and keep the
// historical 404/410 error pages.
type DomainFallbackSettings struct {
	InvalidURL   string
	ExpiredURL   string
	ExhaustedURL string
}

// normalize trims the three URLs and validates the syntactic shape. Fallbacks
// are browser redirects (never fetched by the server), so only http/https URLs
// with a host and without embedded credentials are accepted.
func (f DomainFallbackSettings) normalize() (DomainFallbackSettings, error) {
	out := DomainFallbackSettings{
		InvalidURL:   strings.TrimSpace(f.InvalidURL),
		ExpiredURL:   strings.TrimSpace(f.ExpiredURL),
		ExhaustedURL: strings.TrimSpace(f.ExhaustedURL),
	}
	for _, field := range []struct {
		label string
		value *string
	}{
		{"无效短链兜底地址", &out.InvalidURL},
		{"已过期短链兜底地址", &out.ExpiredURL},
		{"访问次数耗尽兜底地址", &out.ExhaustedURL},
	} {
		raw := *field.value
		if raw == "" {
			continue
		}
		if len(raw) > 2048 {
			return DomainFallbackSettings{}, fmt.Errorf("%s不能超过 2048 个字符", field.label)
		}
		if strings.ContainsAny(raw, "\r\n\t") {
			return DomainFallbackSettings{}, fmt.Errorf("%s格式不正确", field.label)
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			return DomainFallbackSettings{}, fmt.Errorf("%s需为 http/https 开头的完整网址", field.label)
		}
	}
	return out, nil
}

var (
	ErrDomainInvalid  = errors.New("domain is invalid")
	ErrDomainExists   = errors.New("domain already exists")
	ErrDomainNotFound = errors.New("domain not found")
)

// DomainService handles domain pool management operations.
type DomainService interface {
	List(status *int8) ([]model.Domain, error)
	GetByID(id uint64) (*model.Domain, error)
	Create(domain, scheme, name, project string, priority int, fallback ...DomainFallbackSettings) (*model.Domain, error)
	Update(id uint64, domain, scheme, name, project string, status *int8, priority *int, fallback ...DomainFallbackSettings) (*model.Domain, error)
	Delete(id uint64) error
	CheckDomain(id uint64) error
	BuildShortURL(uid string, domainID *uint64) string
	IncrementLinkCount(id uint64) error
	DecrementLinkCount(id uint64) error
	// WithWorkspace returns a tenant-scoped view of the service.
	WithWorkspace(workspaceID uint64) DomainService
}

type domainService struct {
	repo        repository.DomainRepo
	workspaceID uint64
}

func (s *domainService) WithWorkspace(workspaceID uint64) DomainService {
	cp := *s
	cp.workspaceID = workspaceID
	return &cp
}

func (s *domainService) effectiveWorkspace() uint64 {
	if s.workspaceID > 0 {
		return s.workspaceID
	}
	return DefaultWorkspaceID
}

func (s *domainService) inWorkspace(d *model.Domain) bool {
	if d == nil {
		return false
	}
	return s.workspaceID == 0 || d.WorkspaceID == s.workspaceID
}

func NewDomainService(repo repository.DomainRepo) DomainService {
	return &domainService{repo: repo}
}

func (s *domainService) List(status *int8) ([]model.Domain, error) {
	list, err := s.repo.List(status)
	if err != nil || s.workspaceID == 0 {
		return list, err
	}
	out := make([]model.Domain, 0, len(list))
	for _, d := range list {
		if d.WorkspaceID == s.workspaceID {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s *domainService) GetByID(id uint64) (*model.Domain, error) {
	d, err := s.repo.FindByID(id)
	if err != nil || !s.inWorkspace(d) {
		return nil, ErrDomainNotFound
	}
	return d, nil
}

func (s *domainService) Create(domain, scheme, name, project string, priority int, fallback ...DomainFallbackSettings) (*model.Domain, error) {
	domain = strings.TrimSpace(domain)
	if !isValidDomainName(domain) {
		return nil, ErrDomainInvalid
	}

	// Default scheme
	if scheme == "" {
		scheme = "https"
	}
	scheme = strings.ToLower(scheme)
	if scheme != "http" && scheme != "https" {
		return nil, ErrDomainInvalid
	}

	// Check for duplicates
	if existing, err := s.repo.FindByDomain(domain); err == nil && existing != nil {
		return nil, ErrDomainExists
	}

	if priority < 0 {
		priority = 100
	}

	// v1.41 special redirects are optional at creation time; invalid URLs are
	// rejected before the row is written so a failed create leaves no residue.
	var fb DomainFallbackSettings
	if len(fallback) > 0 {
		normalized, ferr := fallback[0].normalize()
		if ferr != nil {
			return nil, ferr
		}
		fb = normalized
	}

	d := &model.Domain{
		WorkspaceID:          s.effectiveWorkspace(),
		Domain:               domain,
		Scheme:               scheme,
		Name:                 name,
		Project:              project,
		Status:               1,
		Priority:             priority,
		DNSStatus:            "pending",
		SSLStatus:            "pending",
		LinkCount:            0,
		FallbackInvalidURL:   fb.InvalidURL,
		FallbackExpiredURL:   fb.ExpiredURL,
		FallbackExhaustedURL: fb.ExhaustedURL,
	}

	if err := s.repo.Create(d); err != nil {
		return nil, err
	}

	// Run DNS/SSL check asynchronously
	go func(id uint64) {
		_ = s.CheckDomain(id)
	}(d.ID)

	return d, nil
}

func (s *domainService) Update(id uint64, domain, scheme, name, project string, status *int8, priority *int, fallback ...DomainFallbackSettings) (*model.Domain, error) {
	d, err := s.repo.FindByID(id)
	if err != nil || !s.inWorkspace(d) {
		return nil, ErrDomainNotFound
	}

	domain = strings.TrimSpace(domain)
	if domain != "" {
		if !isValidDomainName(domain) {
			return nil, ErrDomainInvalid
		}
		// Check duplicate against a different record
		if existing, err := s.repo.FindByDomain(domain); err == nil && existing != nil && existing.ID != id {
			return nil, ErrDomainExists
		}
		d.Domain = domain
	}

	if scheme != "" {
		scheme = strings.ToLower(scheme)
		if scheme != "http" && scheme != "https" {
			return nil, ErrDomainInvalid
		}
		d.Scheme = scheme
	}

	d.Name = name
	d.Project = project

	if status != nil {
		d.Status = *status
	}

	if priority != nil {
		if *priority < 0 {
			*priority = 100
		}
		d.Priority = *priority
	}

	if len(fallback) > 0 {
		normalized, ferr := fallback[0].normalize()
		if ferr != nil {
			return nil, ferr
		}
		d.FallbackInvalidURL = normalized.InvalidURL
		d.FallbackExpiredURL = normalized.ExpiredURL
		d.FallbackExhaustedURL = normalized.ExhaustedURL
	}

	if err := s.repo.Update(d); err != nil {
		return nil, err
	}
	return d, nil
}

func (s *domainService) Delete(id uint64) error {
	d, err := s.repo.FindByID(id)
	if err != nil || !s.inWorkspace(d) {
		return ErrDomainNotFound
	}
	return s.repo.SoftDelete(id)
}

// CheckDomain performs a live DNS and SSL handshake check and persists the results.
func (s *domainService) CheckDomain(id uint64) error {
	d, err := s.repo.FindByID(id)
	if err != nil || !s.inWorkspace(d) {
		return ErrDomainNotFound
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// DNS check
	var resolver net.Resolver
	addrs, lookupErr := resolver.LookupHost(ctx, d.Domain)
	if lookupErr != nil || len(addrs) == 0 {
		_ = s.repo.UpdateDNSStatus(id, "fail")
	} else {
		_ = s.repo.UpdateDNSStatus(id, "ok")
	}

	// SSL check (port 443). Capture the leaf certificate's NotAfter so the
	// console can warn before a certificate expires instead of only reporting
	// the handshake as ok/fail.
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	conn, dialErr := tls.DialWithDialer(dialer, "tcp", d.Domain+":443", &tls.Config{
		ServerName: d.Domain,
	})
	if dialErr != nil {
		_ = s.repo.UpdateSSLResult(id, "fail", nil)
	} else {
		var expireAt *time.Time
		status := "ok"
		if state := conn.ConnectionState(); len(state.PeerCertificates) > 0 {
			notAfter := state.PeerCertificates[0].NotAfter
			expireAt = &notAfter
			switch {
			case notAfter.Before(time.Now()):
				status = "expired"
			case notAfter.Before(time.Now().Add(30 * 24 * time.Hour)):
				status = "expiring"
			}
		}
		_ = conn.Close()
		_ = s.repo.UpdateSSLResult(id, status, expireAt)
	}

	return nil
}

// BuildShortURL builds the full public short URL for a uid.
// If domainID is nil it uses the configured public base URL; otherwise it uses
// the scheme + domain from the matching pool entry, falling back to the base URL
// if the entry cannot be found.
func (s *domainService) BuildShortURL(uid string, domainID *uint64) string {
	if domainID != nil {
		if d, err := s.repo.FindByID(*domainID); err == nil && d != nil {
			scheme := strings.ToLower(d.Scheme)
			if scheme == "" {
				scheme = "https"
			}
			return scheme + "://" + strings.TrimRight(d.Domain, "/") + "/" + uid
		}
	}

	cfg := config.Get()
	base := strings.TrimRight(cfg.Public.BaseURL, "/")
	return base + "/" + uid
}

func (s *domainService) IncrementLinkCount(id uint64) error {
	return s.repo.IncrementLinkCount(id)
}

func (s *domainService) DecrementLinkCount(id uint64) error {
	return s.repo.DecrementLinkCount(id)
}

// isValidDomainName performs a lightweight format check on the host portion.
// It accepts a bare hostname (e.g. links.example.com) without scheme/path/port.
func isValidDomainName(domain string) bool {
	domain = strings.TrimSpace(strings.ToLower(domain))
	if domain == "" || len(domain) > 253 {
		return false
	}
	// Reject anything that looks like a URL (scheme) or contains path/port
	if strings.Contains(domain, "://") || strings.Contains(domain, "/") || strings.Contains(domain, ":") {
		return false
	}
	// Reject localhost-style / private suffixes used as identifiers
	if domain == "localhost" {
		return false
	}
	// Each label must be 1-63 chars of alnum / hyphen, not start or end with hyphen.
	for _, label := range strings.Split(domain, ".") {
		if len(label) < 1 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	// Require at least one dot (a public-looking hostname)
	return strings.Contains(domain, ".")
}
