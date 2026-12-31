package model

import (
	"time"

	"gorm.io/gorm"
)

// Domain represents an entry in the domain pool used to build short URLs.
type Domain struct {
	ID          uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	WorkspaceID uint64 `gorm:"not null;default:1;index:idx_domains_workspace" json:"workspace_id"`
	Domain      string `gorm:"size:128;uniqueIndex:uk_domain;not null" json:"domain"`
	Scheme      string `gorm:"size:8;default:https" json:"scheme"`
	Name        string `gorm:"size:64" json:"name"`
	Project     string `gorm:"size:64" json:"project"`
	Status      int8   `gorm:"default:1;not null" json:"status"`
	Priority    int    `gorm:"default:100;not null" json:"priority"`
	DNSStatus   string `gorm:"size:16;default:pending" json:"dns_status"`
	SSLStatus   string `gorm:"size:16;default:pending" json:"ssl_status"`
	// SSLExpireAt is the TLS certificate NotAfter captured by the latest check;
	// the dashboard flags domains expiring within 30 days.
	SSLExpireAt   *time.Time `json:"ssl_expire_at"`
	LastCheckedAt *time.Time `json:"last_checked_at"`
	LinkCount     uint32     `gorm:"default:0;not null" json:"link_count"`
	// v1.41 special redirects (Shlink-style): optional fallback targets used by
	// the redirect pipeline for unknown/invalid codes, expired links and
	// exhausted visit caps. Empty string keeps the historical 404/410 pages.
	FallbackInvalidURL   string         `gorm:"column:fallback_invalid_url;size:2048;not null;default:''" json:"fallback_invalid_url"`
	FallbackExpiredURL   string         `gorm:"column:fallback_expired_url;size:2048;not null;default:''" json:"fallback_expired_url"`
	FallbackExhaustedURL string         `gorm:"column:fallback_exhausted_url;size:2048;not null;default:''" json:"fallback_exhausted_url"`
	CreatedAt            time.Time      `json:"created_at"`
	UpdatedAt            time.Time      `json:"updated_at"`
	DeletedAt            gorm.DeletedAt `gorm:"index" json:"-"`
}

func (Domain) TableName() string { return "domains" }
