package pkg

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"strings"
)

// Notification channel secrets (webhook URLs, bot tokens, app tokens and
// custom webhook headers) are stored AES-256-GCM encrypted in
// notification_channels.config_enc. The key is derived from the deployment's
// jwt.member_secret, mirroring the member TOTP at-rest helper:
//
//	key = SHA-256("dwz-notify-channel:" + member_secret)
//	storage = "v1:" + base64(nonce[12] || ciphertext || tag[16])
//
// The gateway bearer token is a separate HMAC-SHA256 derivation of the same
// secret. Neither value is ever stored in plaintext or included in audit logs.
const notifySecretPrefix = "v1:"

var errNotifyConfigDecrypt = errors.New("notification config decrypt failed")

func deriveNotifyConfigKey(memberSecret string) []byte {
	sum := sha256.Sum256([]byte("dwz-notify-channel:" + memberSecret))
	return sum[:]
}

// NotifyConfigEncrypt encrypts a notification channel JSON config.
func NotifyConfigEncrypt(plain, memberSecret string) (string, error) {
	if plain == "" {
		return "", errors.New("empty notification config")
	}
	if memberSecret == "" {
		return "", errors.New("member secret is not configured")
	}
	block, err := aes.NewCipher(deriveNotifyConfigKey(memberSecret))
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
	sealed := gcm.Seal(nil, nonce, []byte(plain), nil)
	return notifySecretPrefix + base64.StdEncoding.EncodeToString(append(nonce, sealed...)), nil
}

// NotifyConfigDecrypt reverses NotifyConfigEncrypt.
func NotifyConfigDecrypt(encoded, memberSecret string) (string, error) {
	if !strings.HasPrefix(encoded, notifySecretPrefix) || memberSecret == "" {
		return "", errNotifyConfigDecrypt
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, notifySecretPrefix))
	if err != nil {
		return "", errNotifyConfigDecrypt
	}
	block, err := aes.NewCipher(deriveNotifyConfigKey(memberSecret))
	if err != nil {
		return "", errNotifyConfigDecrypt
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", errNotifyConfigDecrypt
	}
	if len(raw) < gcm.NonceSize()+gcm.Overhead() {
		return "", errNotifyConfigDecrypt
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", errNotifyConfigDecrypt
	}
	return string(plain), nil
}

// NotifyGatewayToken derives the bearer token used by the local alert gateway
// to pull enabled notification channel configs from the admin API. Rotating
// jwt.member_secret also rotates this token (and requires updating the gateway
// EnvironmentFile).
func NotifyGatewayToken(memberSecret string) string {
	if memberSecret == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(memberSecret))
	mac.Write([]byte("dwz-shorturl/alertmanager-gateway/v1"))
	return hex.EncodeToString(mac.Sum(nil))
}
