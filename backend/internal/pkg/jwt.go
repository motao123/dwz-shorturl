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
	jwt.RegisteredClaims
}

// Token types prevent an access token from being replayed as a refresh token
// (token confusion). Old tokens minted before this field existed carry no type
// and are treated as access tokens.
const (
	TokenTypeAccess  = "access"
	TokenTypeRefresh = "refresh"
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
	cfg := config.Get()
	now := time.Now()

	accessClaims := Claims{
		UserID:    userID,
		Username:  username,
		Roles:     roles,
		TokenType: TokenTypeAccess,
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
