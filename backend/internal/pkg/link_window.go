package pkg

import (
	"errors"
	"strings"
	"time"
)

// MaxVisitsLimit bounds the per-link redirect cap accepted from API/UI input.
const MaxVisitsLimit = 1000000

var linkStartAtLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04",
	"2006-01-02",
}

// ParseLinkStartAt parses an optional link activation time. Empty input means
// "activate immediately" (nil). Values without an explicit timezone use the
// server's local zone (Asia/Shanghai in the shipped containers), matching the
// PHP/admin form format YYYY-MM-DD HH:MM:SS; RFC3339 values keep their offset.
func ParseLinkStartAt(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	for _, layout := range linkStartAtLayouts {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			v := t
			return &v, nil
		}
	}
	return nil, errors.New("生效时间格式不正确，请使用 YYYY-MM-DD HH:MM:SS 或 RFC3339")
}

// ValidateLinkWindow ensures a scheduled activation happens before expiry.
func ValidateLinkWindow(startAt, expireAt *time.Time) error {
	if startAt != nil && expireAt != nil && !startAt.Before(*expireAt) {
		return errors.New("生效时间必须早于过期时间")
	}
	return nil
}
