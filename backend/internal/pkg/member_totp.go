package pkg

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Member TOTP helpers (shared contract with the PHP frontend):
//   - at-rest encryption: AES-256-GCM, key = SHA-256("dwz-member-totp:" + member_secret),
//     encoded as "v1:" + base64(nonce[12] || ciphertext || tag[16]).
//     includes/member_security.php implements the exact same format.
//   - recovery codes: 8 one-time codes, "XXXXX-XXXXX", stored as SHA-256 hex of
//     the normalized (uppercase, no dashes) code in a JSON array.

const memberTotpPrefix = "v1:"
const recoveryAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

var errMemberTotpDecrypt = errors.New("member totp decrypt failed")

func deriveMemberTotpKey(memberSecret string) []byte {
	sum := sha256.Sum256([]byte("dwz-member-totp:" + memberSecret))
	return sum[:]
}

// MemberTotpEncrypt encrypts a base32 TOTP secret for storage in members.
func MemberTotpEncrypt(secret, memberSecret string) (string, error) {
	if secret == "" {
		return "", errors.New("empty totp secret")
	}
	if memberSecret == "" {
		return "", errors.New("member secret is not configured")
	}
	block, err := aes.NewCipher(deriveMemberTotpKey(memberSecret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, nonce, []byte(secret), nil)
	raw := append(nonce, sealed...)
	return memberTotpPrefix + base64.StdEncoding.EncodeToString(raw), nil
}

// MemberTotpDecrypt reverses MemberTotpEncrypt.
func MemberTotpDecrypt(encoded, memberSecret string) (string, error) {
	if !strings.HasPrefix(encoded, memberTotpPrefix) || memberSecret == "" {
		return "", errMemberTotpDecrypt
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, memberTotpPrefix))
	if err != nil {
		return "", errMemberTotpDecrypt
	}
	block, err := aes.NewCipher(deriveMemberTotpKey(memberSecret))
	if err != nil {
		return "", errMemberTotpDecrypt
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", errMemberTotpDecrypt
	}
	if len(raw) < gcm.NonceSize()+gcm.Overhead() {
		return "", errMemberTotpDecrypt
	}
	nonce := raw[:gcm.NonceSize()]
	sealed := raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		return "", errMemberTotpDecrypt
	}
	return string(plain), nil
}

// GenerateTotpSecretFor creates a fresh base32 TOTP secret bound to account.
func GenerateTotpSecretFor(account string) (string, error) {
	key, err := generateTotpKey(account)
	if err != nil {
		return "", err
	}
	return key.Secret(), nil
}

// GenerateRecoveryCodes returns n formatted one-time recovery codes.
func GenerateRecoveryCodes(n int) ([]string, error) {
	if n <= 0 {
		n = 8
	}
	codes := make([]string, 0, n)
	buf := make([]byte, 10)
	for i := 0; i < n; i++ {
		if _, err := io.ReadFull(rand.Reader, buf); err != nil {
			return nil, err
		}
		var b strings.Builder
		for j, v := range buf {
			if j == 5 {
				b.WriteByte('-')
			}
			b.WriteByte(recoveryAlphabet[int(v)%len(recoveryAlphabet)])
		}
		codes = append(codes, b.String())
	}
	return codes, nil
}

// NormalizeRecoveryCode uppercases and strips separators so users may enter
// codes with or without dashes.
func NormalizeRecoveryCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(code)) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// HashRecoveryCode hashes a normalized recovery code for storage.
func HashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte(NormalizeRecoveryCode(code)))
	return hex.EncodeToString(sum[:])
}

// RecoveryCodesJSON converts plaintext codes into the stored JSON hash array.
func RecoveryCodesJSON(codes []string) (string, error) {
	hashes := make([]string, 0, len(codes))
	for _, c := range codes {
		hashes = append(hashes, HashRecoveryCode(c))
	}
	b, err := json.Marshal(hashes)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// ParseRecoveryHashes decodes the stored JSON array (nil/empty -> empty list).
func ParseRecoveryHashes(stored string) []string {
	if strings.TrimSpace(stored) == "" {
		return nil
	}
	var hashes []string
	if err := json.Unmarshal([]byte(stored), &hashes); err != nil {
		return nil
	}
	return hashes
}

// CountRecoveryCodes returns how many unused recovery codes remain.
func CountRecoveryCodes(stored string) int {
	return len(ParseRecoveryHashes(stored))
}

// ConsumeRecoveryCode removes the matching hash and returns the new JSON plus
// whether a code was consumed. Each code can be used exactly once.
func ConsumeRecoveryCode(stored, code string) (string, bool) {
	want := HashRecoveryCode(code)
	hashes := ParseRecoveryHashes(stored)
	for i, h := range hashes {
		if len(h) == len(want) && subtleEqual(h, want) {
			next := append(append([]string{}, hashes[:i]...), hashes[i+1:]...)
			b, err := json.Marshal(next)
			if err != nil {
				return stored, false
			}
			return string(b), true
		}
	}
	return stored, false
}

func subtleEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

// DeviceNameFromUA derives a short human-readable device label from a UA.
// Keep in sync with member_device_name() in includes/member_security.php.
func DeviceNameFromUA(ua string) string {
	s := strings.ToLower(ua)
	switch {
	case strings.Contains(s, "micromessenger"):
		return "微信"
	case strings.Contains(s, "edg/"):
		if strings.Contains(s, "iphone") || strings.Contains(s, "ipad") {
			return "Edge · iOS"
		}
		return "Edge"
	case strings.Contains(s, "opr/") || strings.Contains(s, "opera"):
		return "Opera"
	case strings.Contains(s, "firefox"):
		return "Firefox"
	case strings.Contains(s, "chrome") || strings.Contains(s, "crios"):
		if strings.Contains(s, "iphone") {
			return "Chrome · iPhone"
		}
		if strings.Contains(s, "ipad") {
			return "Chrome · iPad"
		}
		if strings.Contains(s, "android") {
			return "Chrome · Android"
		}
		return "Chrome"
	case strings.Contains(s, "safari"):
		if strings.Contains(s, "iphone") {
			return "Safari · iPhone"
		}
		if strings.Contains(s, "ipad") {
			return "Safari · iPad"
		}
		return "Safari"
	}
	switch {
	case strings.Contains(s, "iphone"):
		return "iPhone"
	case strings.Contains(s, "ipad"):
		return "iPad"
	case strings.Contains(s, "android"):
		return "Android"
	case strings.Contains(s, "windows"):
		return "Windows"
	case strings.Contains(s, "mac os") || strings.Contains(s, "macintosh"):
		return "macOS"
	case strings.Contains(s, "linux"):
		return "Linux"
	case s == "":
		return "未知设备"
	}
	return "浏览器"
}

// NewMemberSessionID generates an opaque session id (32 hex chars).
func NewMemberSessionID() (string, error) {
	buf := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", fmt.Errorf("generate session id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}
