package model

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
)

// BioSocial is one social/contact icon on a link-in-bio page (v1.32).
// Platform is a whitelisted identifier (github / weibo / email / …) that the
// public renderer maps to an inline SVG icon; URL is either an http(s) link or
// an e-mail address (stored as mailto: for the email platform).
type BioSocial struct {
	Platform string `json:"platform"`
	URL      string `json:"url"`
}

// BioSocialList is stored as a JSON array in bio_pages.socials (v1.32).
type BioSocialList []BioSocial

// Value implements driver.Valuer.
func (l BioSocialList) Value() (driver.Value, error) {
	if len(l) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal(l)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan implements sql.Scanner.
func (l *BioSocialList) Scan(v interface{}) error {
	if v == nil {
		*l = nil
		return nil
	}
	var raw []byte
	switch t := v.(type) {
	case []byte:
		raw = t
	case string:
		raw = []byte(t)
	default:
		return fmt.Errorf("BioSocialList: unsupported scan type %T", v)
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		*l = nil
		return nil
	}
	return json.Unmarshal(raw, l)
}

// BioLead is one contact-form submission from a public link-in-bio page
// (v1.32). Leads are workspace/member scoped through the owning page, never
// listed across tenants.
type BioLead struct {
	ID          uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	BioPageID   uint64    `gorm:"not null;index:idx_bio_leads_page" json:"bio_page_id"`
	WorkspaceID uint64    `gorm:"not null;default:1;index:idx_bio_leads_workspace" json:"workspace_id"`
	MemberID    uint64    `gorm:"not null;default:0" json:"member_id,omitempty"`
	Name        string    `gorm:"size:100;not null;default:''" json:"name"`
	Email       string    `gorm:"size:120;not null;default:''" json:"email"`
	Phone       string    `gorm:"size:40;not null;default:''" json:"phone"`
	Message     string    `gorm:"size:1000;not null;default:''" json:"message"`
	IP          string    `gorm:"size:45;not null;default:''" json:"ip"`
	UserAgent   string    `gorm:"size:255;not null;default:''" json:"user_agent"`
	CreatedAt   time.Time `json:"created_at"`
}

func (BioLead) TableName() string { return "bio_leads" }
