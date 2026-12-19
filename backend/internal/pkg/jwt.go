package pkg

import (
	"errors"
	"time"

	"dwz-admin/internal/config"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type Claims struct {
	UserID    uint64   `json:"user_id"`
	Username  string   `json:"username"`
	Roles     []string `json:"roles"`
	TokenType string   `json:"token_type,omitempty"`
	// SessionID links an access/refresh token pair to one admin_sessions row so
	// an administrator can review and revoke individual login devices. Tokens
	// minted before this claim existed carry no sid and keep working as before.
	SessionID string `json:"sid,omitempty"`
	jwt.RegisteredClaims
}

// Token types prevent an access token from being replayed as a refresh token
// (token confusion). Old tokens minted before this field existed carry no type
// and are treated as access tokens.
const (
	TokenTypeAccess  = "access"
	TokenTypeRefresh = "refresh"
	// TokenTypeStepUp marks the short-lived proof issued after re-verifying the
	// operator's TOTP code. It is accepted only by the step-up middleware and is
	// rejected everywhere else (Auth only admits TokenTypeAccess).
	TokenTypeStepUp = "stepup"
)

var (
	ErrTokenExpired = errors.New("token expired")
	ErrTokenInvalid = errors.New("token invalid")
)

// iat/exp 默认按秒序列化（jwt 库的默认 TimePrecision）。会话吊销水位线要能区分
// 「同一秒内签发」与「同一秒内被吊销」这两件事，必须把精度提到毫秒（F5）：
// 秒级 iat 只能靠把水位线抬高整整一秒来覆盖同秒凭证，代价是新建用户/改密后
// 同一秒内的首次登录被误判为「会话已失效」。
//
// 精度只在**序列化**时生效：升级前签发的秒级 token 仍然能被解析（JSON 数字无小数点
// 也能解），所以这里改的是新签凭证的写入精度，不影响存量会话。
func init() {
	jwt.TimePrecision = time.Millisecond
}

func GenerateTokens(userID uint64, username string, roles []string) (access, refresh string, err error) {
	return GenerateTokensWithSession(userID, username, roles, "")
}

// GenerateTokensWithSession mints an access/refresh pair bound to sessionID
// (empty keeps the legacy stateless behaviour for callers without sessions).
func GenerateTokensWithSession(userID uint64, username string, roles []string, sessionID string) (access, refresh string, err error) {
	cfg := config.Get()
	now := time.Now()

	accessClaims := Claims{
		UserID:    userID,
		Username:  username,
		Roles:     roles,
		TokenType: TokenTypeAccess,
		SessionID: sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   uuid.New().String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(cfg.JWT.AccessExpiry)),
			ID:        uuid.New().String(),
		},
	}

	refreshClaims := Claims{
		UserID:    userID,
		Username:  username,
		Roles:     roles,
		TokenType: TokenTypeRefresh,
		SessionID: sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   uuid.New().String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(cfg.JWT.RefreshExpiry)),
			ID:        uuid.New().String(),
		},
	}

	accessToken := jwt.NewWithClaims(jwt.SigningMethodHS256, accessClaims)
	access, err = accessToken.SignedString([]byte(cfg.JWT.Secret))
	if err != nil {
		return "", "", err
	}

	refreshToken := jwt.NewWithClaims(jwt.SigningMethodHS256, refreshClaims)
	refresh, err = refreshToken.SignedString([]byte(cfg.JWT.Secret))
	if err != nil {
		return "", "", err
	}

	return access, refresh, nil
}

func ParseToken(tokenStr string) (*Claims, error) {
	cfg := config.Get()

	// Build the list of secrets to try: the current signing secret first, then
	// any previous secrets (kept valid during key rotation).
	secrets := []string{cfg.JWT.Secret}
	secrets = append(secrets, cfg.JWT.PreviousSecrets...)

	var lastErr error
	for _, secret := range secrets {
		token, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(token *jwt.Token) (interface{}, error) {
			if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, ErrTokenInvalid
			}
			return []byte(secret), nil
		})
		if err != nil {
			lastErr = err
			continue
		}
		claims, ok := token.Claims.(*Claims)
		if !ok || !token.Valid {
			lastErr = ErrTokenInvalid
			continue
		}
		return claims, nil
	}

	if errors.Is(lastErr, jwt.ErrTokenExpired) {
		return nil, ErrTokenExpired
	}
	return nil, ErrTokenInvalid
}

// GenerateStepUpToken mints a short-lived token proving the operator just
// passed a fresh TOTP check. It is bound to userID and a 10-minute window by
// callers; the token cannot authenticate normal API calls (Auth only accepts
// TokenTypeAccess).
func GenerateStepUpToken(userID uint64, ttl time.Duration) (token string, expiresAt time.Time, err error) {
	cfg := config.Get()
	if cfg == nil || userID == 0 || ttl <= 0 {
		return "", time.Time{}, ErrTokenInvalid
	}
	now := time.Now()
	expiresAt = now.Add(ttl)
	claims := Claims{
		UserID:    userID,
		TokenType: TokenTypeStepUp,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "step-up",
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			ID:        uuid.New().String(),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(cfg.JWT.Secret))
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, expiresAt, nil
}

// ParseStepUpToken validates a step-up token and returns its subject user id.
func ParseStepUpToken(tokenStr string) (userID uint64, expiresAt time.Time, err error) {
	if tokenStr == "" {
		return 0, time.Time{}, ErrTokenInvalid
	}
	claims, err := ParseToken(tokenStr)
	if err != nil {
		return 0, time.Time{}, err
	}
	if claims.TokenType != TokenTypeStepUp || claims.UserID == 0 || claims.ExpiresAt == nil {
		return 0, time.Time{}, ErrTokenInvalid
	}
	return claims.UserID, claims.ExpiresAt.Time, nil
}

// RefreshTokenIdentity parses a refresh token and returns its jti and remaining
// lifetime, for blacklisting on logout. It returns an error for an access token
// (or a malformed one), so logout cannot be tricked into blacklisting the wrong
// credential class.
func RefreshTokenIdentity(tokenStr string) (jti string, ttl time.Duration, err error) {
	claims, err := ParseToken(tokenStr)
	if err != nil {
		return "", 0, err
	}
	if claims.TokenType != TokenTypeRefresh {
		return "", 0, ErrTokenInvalid
	}
	if claims.ExpiresAt == nil {
		return claims.ID, 0, nil
	}
	ttl = time.Until(claims.ExpiresAt.Time)
	if ttl <= 0 {
		return claims.ID, 0, nil
	}
	return claims.ID, ttl, nil
}
