package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dwz-admin/internal/pkg"

	"github.com/go-redis/redis/v8"
)

// deadRedis 指向一个必然连不上的端口。用它是为了把"吊销存储不可用"这条分支跑成真代码，
// 而不是只在注释里声称处理过——#38 的原始形态正是"读不到就当没吊销"。
func deadRedis() *redis.Client {
	return redis.NewClient(&redis.Options{
		Addr:        "127.0.0.1:1",
		DialTimeout: 80 * time.Millisecond,
		MaxRetries:  -1,
	})
}

// TestRevocation_NotConfiguredStaysOpen 盯的是另一个方向：Redis 没配置的部署里，
// fail-closed 不能变成"后台整个锁死"。
func TestRevocation_NotConfiguredStaysOpen(t *testing.T) {
	s := NewSessionRevocation(deadRedis(), false)

	if got := s.Check(context.Background(), 7, "some-jti", time.Now()); got != pkg.SessionActive {
		t.Errorf("未启用吊销能力时 Check = %v，应为 SessionActive（否则无 Redis 的部署会全部 503）", got)
	}
	if err := s.RevokeUser(context.Background(), 7); err != nil {
		t.Errorf("未启用时 RevokeUser 应为无操作，得到 %v", err)
	}
	if err := s.BlacklistToken(context.Background(), "jti", time.Now().Add(time.Hour)); err != nil {
		t.Errorf("未启用时 BlacklistToken 应为无操作，得到 %v", err)
	}
}

func TestRevocation_StoreUnavailableIsDenied(t *testing.T) {
	s := NewSessionRevocation(deadRedis(), true)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	if got := s.Check(ctx, 7, "some-jti", time.Now()); got != pkg.SessionUnavailable {
		t.Errorf("Redis 不可用时 Check = %v，应为 SessionUnavailable；按 Active 处理即登出/禁用绕过（#38）", got)
	}
	// jti 为空也不能退化成"查不到=没吊销"：此时靠的是用户水位线。
	if got := s.Check(ctx, 7, "", time.Now()); got != pkg.SessionUnavailable {
		t.Errorf("无 jti 且 Redis 不可用时 Check = %v，应为 SessionUnavailable", got)
	}
}

func TestRevocation_ExpiredCredentialNeedsNoBlacklistKey(t *testing.T) {
	s := NewSessionRevocation(deadRedis(), true)
	if err := s.BlacklistToken(context.Background(), "jti", time.Now().Add(-time.Minute)); err != nil {
		t.Errorf("已过期凭证应直接跳过写黑名单（不占键位，也不该去碰连不上的 Redis），得到 %v", err)
	}
}

// TestRevocation_WatermarkOutlivesRefreshToken：水位线只活 2 小时的话，早于吊销时刻
// 签发的 refresh token（默认 7 天）会在键过期后重新可用。
func TestRevocation_WatermarkOutlivesRefreshToken(t *testing.T) {
	if ttl := NewSessionRevocation(nil, true).revokeTTL(); ttl < 168*time.Hour {
		t.Errorf("revokeTTL = %v，必须不短于 refresh_expiry，否则吊销会自己失效", ttl)
	}
}

// TestWiring_RevocationIsInstalled 是源码级断言：吊销能力靠构造点接线才生效，
// 漏接一处不会有任何报错——禁用账号就静默不吊销会话。新增构造点时这条会红。
func TestWiring_RevocationIsInstalled(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "cmd", "server", "main.go"))
	if err != nil {
		t.Fatalf("读取 cmd/server/main.go 失败: %v", err)
	}
	text := string(src)
	for _, want := range []string{
		"NewUserService(userRepo).WithSessionRevocation(",
		"middleware.SetSessionRevocationCheck(",
		".WithSessionCheck(",
		// 「配了 Redis 却连不上」才拒绝；「压根没配」必须继续放行。
		// 写成字面量断言是因为这个参数一旦被改掉，故障方向就悄悄反了。
		"NewSessionRevocation(rdb, cfg.Redis.Addr != \"\")",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("cmd/server/main.go 里找不到 %q：会话吊销的接线被拆开或漏接", want)
		}
	}
}

// F5 回归：吊销水位线此前按「秒」比较，必须把水位线抬高整整一秒才能覆盖
// 「吊销与签发落在同一秒」的旧凭证，代价是新建用户 / 改密后同一秒内的首次登录
// 被判成「会话已失效」（实测 401，等约 1 秒后重试才好）。
// 改用毫秒精度后：同一毫秒内签发的旧凭证仍被作废，紧接其后签发的凭证可用。
func TestRevocation_WatermarkIsMillisecondPrecise(t *testing.T) {
	revokedAt := time.Unix(1700000000, 300*int64(time.Millisecond))

	cases := []struct {
		name     string
		issuedAt time.Time
		stored   int64
		want     pkg.SessionState
	}{
		{
			name:     "吊销前同秒签发的旧凭证仍被作废（F5 不能靠放宽比较来修）",
			issuedAt: time.Unix(1700000000, 200*int64(time.Millisecond)),
			stored:   revokedAt.Add(revokeClockMargin).UnixMilli(),
			want:     pkg.SessionRevoked,
		},
		{
			name:     "同一毫秒内签发的旧凭证也被作废（水位线仍有 +1ms 余量）",
			issuedAt: revokedAt,
			stored:   revokedAt.Add(revokeClockMargin).UnixMilli(),
			want:     pkg.SessionRevoked,
		},
		{
			name:     "吊销之后同一秒内签发的凭证必须可用（F5 本体）",
			issuedAt: time.Unix(1700000000, 800*int64(time.Millisecond)),
			stored:   revokedAt.Add(revokeClockMargin).UnixMilli(),
			want:     pkg.SessionActive,
		},
		{
			name:     "升级前按秒写入的水位线仍能作废旧凭证",
			issuedAt: time.Unix(1700000000, 0),
			stored:   revokedAt.Add(time.Second).Unix(), // 旧代码的写法：秒级整数
			want:     pkg.SessionRevoked,
		},
		{
			name:     "旧秒级水位线不会把升级后的新凭证误杀",
			issuedAt: time.Unix(1700000000, 800*int64(time.Millisecond)),
			stored:   revokedAt.Unix(),
			want:     pkg.SessionActive,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			revoked := revokedByWatermark(tc.issuedAt, tc.stored)
			got := pkg.SessionActive
			if revoked {
				got = pkg.SessionRevoked
			}
			if got != tc.want {
				t.Errorf("issuedAt=%v stored=%d -> %v, 期望 %v", tc.issuedAt, tc.stored, got, tc.want)
			}
		})
	}
}

// 写入侧必须真的按毫秒落库：只改比较、不改写入会让两组精度对不上，
// 而这正是本 bug 的形状（比较与写入分处两行，谁都不会报错）。
func TestRevocation_WritesMillisecondWatermark(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(".", "revocation.go"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if !strings.Contains(text, "at.Add(revokeClockMargin).UnixMilli()") {
		t.Error("revokeUserAt 必须用水位线的毫秒值（UnixMilli），否则与 Check 的毫秒比较对不上")
	}
	if strings.Contains(text, "revokeClockMargin = time.Second") {
		t.Error("revokeClockMargin 仍是整整一秒：说明还停留在秒级比较，F5 会复发")
	}
}
