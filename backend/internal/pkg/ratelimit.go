package pkg

import (
	"context"
	"time"

	"github.com/go-redis/redis/v8"
)

// Counter abstracts the atomic counter operations needed by the rate limiter.
// It is satisfied by the Redis-backed implementation and by an in-memory fake
// in tests, so the limiter logic is unit-testable without a live Redis.
type Counter interface {
	IncrBy(ctx context.Context, key string, n int64) (int64, error)
	Expire(ctx context.Context, key string, ttl time.Duration) (bool, error)
	// TTL returns the remaining lifetime of key. Like Redis TTL it reports a
	// negative duration when the key has no expiry (-1) or does not exist (-2).
	TTL(ctx context.Context, key string) (time.Duration, error)
	Delete(ctx context.Context, key string) error
	Get(ctx context.Context, key string) (int64, error)
}

type redisCounter struct {
	rdb *redis.Client
}

func (c redisCounter) IncrBy(ctx context.Context, key string, n int64) (int64, error) {
	return c.rdb.IncrBy(ctx, key, n).Result()
}

func (c redisCounter) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	return c.rdb.Expire(ctx, key, ttl).Result()
}

func (c redisCounter) TTL(ctx context.Context, key string) (time.Duration, error) {
	return c.rdb.TTL(ctx, key).Result()
}

func (c redisCounter) Delete(ctx context.Context, key string) error {
	return c.rdb.Del(ctx, key).Err()
}

func (c redisCounter) Get(ctx context.Context, key string) (int64, error) {
	n, err := c.rdb.Get(ctx, key).Int64()
	if err == redis.Nil {
		return 0, nil
	}
	return n, err
}

// RateLimiter implements a fixed-window rate limiter over a shared counter
// (normally Redis). Each key is an atomic counter reset when the window elapses.
type RateLimiter struct {
	counter Counter
}

// NewRateLimiter returns a RateLimiter backed by a Redis client.
func NewRateLimiter(rdb *redis.Client) *RateLimiter {
	return &RateLimiter{counter: redisCounter{rdb: rdb}}
}

// NewRateLimiterWithCounter returns a RateLimiter backed by an arbitrary
// Counter implementation (used by tests).
func NewRateLimiterWithCounter(c Counter) *RateLimiter {
	return &RateLimiter{counter: c}
}

// Allow consumes one token for key within the window and reports whether the
// request may proceed. A max <= 0 means unlimited.
func (r *RateLimiter) Allow(ctx context.Context, key string, max int, window time.Duration) (bool, error) {
	return r.AllowN(ctx, key, max, 1, window)
}

// AllowN atomically consumes cost tokens for key within the window. A max <= 0
// means unlimited.
//
// The window is a FIXED window anchored at the first request, matching the PHP
// file-lock limiter (includes/function.php rate_limit) so both stacks give the
// same verdict for the same request sequence:
//   - The TTL is only established when the counter has no expiry yet (first
//     increment). Later requests never extend it, so a client that keeps
//     retrying cannot hold its own window open indefinitely; once `window` has
//     elapsed since the first attempt Redis drops the key and the budget resets.
//   - A counter found without an expiry (lost EXPIRE, legacy key) gets its TTL
//     re-established immediately (B8 hardening), so it can never become a
//     permanent ban.
//   - When the request is over the limit the cost is refunded, so rejected
//     requests do not consume budget needed by later legitimate calls within
//     the same window (PHP likewise does not persist the count on rejection).
func (r *RateLimiter) AllowN(ctx context.Context, key string, max, cost int, window time.Duration) (bool, error) {
	if max <= 0 {
		return true, nil
	}
	if cost <= 0 {
		cost = 1
	}
	ckey := "rl:" + key
	n, err := r.counter.IncrBy(ctx, ckey, int64(cost))
	if err != nil {
		return false, err
	}
	// Anchor/repaired the expiry: TTL < 0 means "no expiry" (-1) or "missing"
	// (-2). A live key with a positive TTL is left untouched so its fixed
	// window is never extended by subsequent requests.
	if ttl, terr := r.counter.TTL(ctx, ckey); terr != nil {
		// TTL introspection failed: fall back to anchoring on the first
		// increment only rather than refreshing on every request.
		if n == int64(cost) {
			_, _ = r.counter.Expire(ctx, ckey, window)
		}
	} else if ttl < 0 {
		_, _ = r.counter.Expire(ctx, ckey, window)
	}
	if n <= int64(max) {
		return true, nil
	}
	// 超额：退还本次消耗，避免被拒请求连带阻塞窗口内后续合法请求。
	// 退款同样受 TTL 保护，不会生成不过期的 key。
	if _, rerr := r.counter.IncrBy(ctx, ckey, -int64(cost)); rerr != nil {
		return false, rerr
	}
	return false, nil
}

// Reset clears the counter for key, discarding whatever budget has been spent
// in the current window. It backs the "clear the failure count on successful
// login" half of account-level lockout: without it a legitimate user who failed
// a few times would keep those failures around for the rest of the window.
func (r *RateLimiter) Reset(ctx context.Context, key string) error {
	return r.counter.Delete(ctx, "rl:"+key)
}

// Count returns the number of tokens spent for key in the current window
// without consuming any. It backs read-only checks such as "is this account
// locked?" where a plain Allow would charge the caller for merely looking.
// A missing key reports 0.
func (r *RateLimiter) Count(ctx context.Context, key string) (int, error) {
	n, err := r.counter.Get(ctx, "rl:"+key)
	if err != nil {
		return 0, err
	}
	return int(n), nil
}
