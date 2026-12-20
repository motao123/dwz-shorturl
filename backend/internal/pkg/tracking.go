package pkg

import (
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"strings"
)

// NewClickID returns a 24-character lowercase hex attribution id used for
// conversion tracking (v1.21). PHP's do.php mirror uses bin2hex(random_bytes(12))
// so both stacks produce the same shape.
func NewClickID() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// AppendTrackingParam sets (or replaces) one query parameter on a redirect
// target while preserving every other parameter and the fragment. Malformed or
// non-HTTP targets are returned unchanged so redirects never break.
func AppendTrackingParam(target, key, value string) string {
	target = strings.TrimSpace(target)
	if target == "" || key == "" {
		return target
	}
	parsed, err := url.Parse(target)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return target
	}
	q := parsed.Query()
	q.Set(key, value)
	parsed.RawQuery = q.Encode()
	return parsed.String()
}
