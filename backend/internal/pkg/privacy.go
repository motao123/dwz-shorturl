package pkg

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"strings"
)

// Visitor IP storage modes for click_logs (config analytics.ip_storage_mode).
const (
	// IPStorageFull keeps the address verbatim (pre-upgrade behaviour, opt-in).
	IPStorageFull = "full"
	// IPStorageTruncate keeps only the network prefix: IPv4 /24 (last octet
	// zeroed) and IPv6 /48. This is the default — enough for debugging rough
	// origin while avoiding a durable record of individual visitors.
	IPStorageTruncate = "truncate"
	// IPStorageHash stores a keyed pseudonym ("h:<32 hex>") that stays stable
	// for the same visitor under the same secret without revealing the address.
	IPStorageHash = "hash"
	// IPStorageNone stores an empty string — no visitor address is persisted.
	IPStorageNone = "none"
)

// NormalizeIPStorageMode maps operator input to one of the four supported
// modes. Unknown or empty values fall back to truncate (the privacy-preserving
// default) so a typo in the config page can never silently disable masking.
func NormalizeIPStorageMode(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case IPStorageFull:
		return IPStorageFull
	case IPStorageHash:
		return IPStorageHash
	case IPStorageNone:
		return IPStorageNone
	case IPStorageTruncate, "":
		return IPStorageTruncate
	default:
		return IPStorageTruncate
	}
}

// MaskIP applies the storage policy to a visitor IP. GeoIP country resolution
// must run on the raw IP before calling this — the masked value is only what
// gets persisted in click_logs. Invalid IP input yields "" for every non-full
// mode (nothing plausible to store).
func MaskIP(ip, mode, hashKey string) string {
	ip = strings.TrimSpace(ip)
	switch NormalizeIPStorageMode(mode) {
	case IPStorageFull:
		return ip
	case IPStorageNone:
		return ""
	case IPStorageHash:
		if ip == "" {
			return ""
		}
		var mac hashWriter
		if hashKey != "" {
			mac = hmac.New(sha256.New, []byte(hashKey))
		} else {
			mac = sha256.New()
		}
		_, _ = mac.Write([]byte(ip))
		sum := mac.Sum(nil)
		return "h:" + hex.EncodeToString(sum)[:32]
	default: // truncate
		parsed := net.ParseIP(ip)
		if parsed == nil {
			return ""
		}
		if v4 := parsed.To4(); v4 != nil {
			masked := net.IPv4(v4[0], v4[1], v4[2], 0)
			return masked.String()
		}
		v6 := parsed.To16()
		if v6 == nil {
			return ""
		}
		masked := make(net.IP, net.IPv6len)
		copy(masked, v6)
		for i := 6; i < net.IPv6len; i++ {
			masked[i] = 0
		}
		return masked.String()
	}
}

// hashWriter is the common subset of hash.Hash used by MaskIP; it keeps the
// branch between HMAC and plain SHA-256 free of interface{} juggling.
type hashWriter interface {
	Write(p []byte) (int, error)
	Sum(b []byte) []byte
}
