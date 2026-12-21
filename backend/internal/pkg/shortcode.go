package pkg

import (
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"math/big"
	"regexp"
	"strings"
)

var base32Alphabet = []byte("abcdefghijklmnopqrstuvwxyz012345")

// ShortURL generates a short code from input using the same algorithm as the
// legacy PHP implementation: MD5 the input, split into 4 groups of 8 hex chars,
// mask with 0x3FFFFFFF, extract 6 base-32 characters, return group[1].
func ShortURL(input string) string {
	hash := md5.Sum([]byte(input))
	hexStr := hex.EncodeToString(hash[:])

	// We have 32 hex chars, split into 4 groups of 8
	// Return group[1] (index 1)
	groups := make([]string, 4)
	for i := 0; i < 4; i++ {
		subHex := hexStr[i*8 : (i+1)*8]
		groups[i] = hexGroupToBase32(subHex)
	}

	return groups[1]
}

func hexGroupToBase32(subHex string) string {
	// Parse the 8 hex chars as a 32-bit integer
	var intVal uint32
	for _, c := range subHex {
		intVal = intVal<<4 | hexCharToUint32(byte(c))
	}

	// Mask with 0x3FFFFFFF (30 bits)
	intVal = intVal & 0x3FFFFFFF

	// Extract 6 base-32 characters
	result := make([]byte, 6)
	for j := 0; j < 6; j++ {
		val := intVal & 0x1F
		result[j] = base32Alphabet[val]
		intVal = intVal >> 5
	}

	return string(result)
}

func hexCharToUint32(c byte) uint32 {
	switch {
	case c >= '0' && c <= '9':
		return uint32(c - '0')
	case c >= 'a' && c <= 'f':
		return uint32(c - 'a' + 10)
	case c >= 'A' && c <= 'F':
		return uint32(c - 'A' + 10)
	default:
		return 0
	}
}

// GenerateRandomCode generates a random short code of the given length
// using the same base-32 alphabet (a-z0-5) with crypto/rand.
func GenerateRandomCode(length int) string {
	if length <= 0 {
		length = 6
	}
	result := make([]byte, length)
	max := big.NewInt(int64(len(base32Alphabet)))
	for i := 0; i < length; i++ {
		idx, err := rand.Int(rand.Reader, max)
		if err != nil {
			// Fallback: should not happen with crypto/rand
			result[i] = base32Alphabet[0]
			continue
		}
		result[i] = base32Alphabet[idx.Int64()]
	}
	return string(result)
}

// CustomCodePattern validates creator-supplied short codes (v1.28): one to
// three slash-separated segments, each 3-16 characters of lowercase letters,
// digits, hyphens or underscores and starting with a letter or digit, e.g.
// "abc123", "spring-sale" or "promo/2026". Generated codes stay 6 characters
// of the legacy base-32 alphabet (a-z0-5), which is a subset of this pattern,
// so every existing link remains reachable and valid.
//
// v1.27 widened the legacy 6-8 char [a-z0-5] rule to a single 3-16 char
// segment; v1.28 adds up to two extra path segments ("/promo/2026") so
// directory-style slugs are possible. The total length is capped at
// MaxCustomCodeLength (50) so it fits comfortably in short_urls.uid
// VARCHAR(64).
var CustomCodePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{2,15}(/[a-z0-9][a-z0-9_-]{2,15}){0,2}$`)

// MaxCustomCodeLength is the longest code CustomCodePattern can match
// (three 16-character segments joined by two slashes).
const MaxCustomCodeLength = 50

// reservedShortCodes lists top-level path segments owned by the application
// or the deployment layout (admin console, member center, APIs, SCIM, bio
// pages and static directories). A short code equal to one of them would be
// shadowed at /<code> by the real route, so custom codes may not use them.
// Redirect handling only checks the character/length format, keeping links
// created before this rule working even if their code is in the list.
var reservedShortCodes = map[string]struct{}{
	"admin": {}, "api": {}, "assets": {}, "backend": {}, "bio": {},
	"deploy": {}, "docs": {}, "frontend": {}, "health": {}, "includes": {},
	"logs": {}, "media": {}, "member": {}, "metrics": {}, "migrations": {},
	"ops": {}, "public": {}, "scim": {}, "site": {},
}

// IsReservedShortCode reports whether code collides with a top-level route or
// directory that the deployment serves itself. For multi-segment codes only
// the first segment is checked: "admin/x" would be shadowed by /admin/ just
// like a bare "admin".
func IsReservedShortCode(code string) bool {
	first := code
	if i := strings.IndexByte(code, '/'); i >= 0 {
		first = code[:i]
	}
	_, ok := reservedShortCodes[first]
	return ok
}

// IsValidCustomCode reports whether code is an allowed creator-supplied short
// code: it must match CustomCodePattern and not be a reserved path segment.
func IsValidCustomCode(code string) bool {
	return CustomCodePattern.MatchString(code) && !IsReservedShortCode(code)
}

// firstSegmentPattern matches one short-code segment.
var firstSegmentPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{2,15}$`)

// IsPlausibleCodePath reports whether a request path could name a short link:
// its first segment must look like a short code. Everything after the first
// slash may be further code segments or (for forward_path links) an arbitrary
// extra path such as "/docs/guide.html", which is why the full path is not
// validated against CustomCodePattern before resolution.
func IsPlausibleCodePath(code string) bool {
	if len(code) > 1024 {
		return false
	}
	first := code
	if i := strings.IndexByte(code, '/'); i >= 0 {
		first = code[:i]
	}
	return firstSegmentPattern.MatchString(first)
}
