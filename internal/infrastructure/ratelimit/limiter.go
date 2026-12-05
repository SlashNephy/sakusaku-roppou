// Package ratelimit はクライアントごとと e-Gov 全体の流量制限を提供する。
// 全インスタンスで共有するカウンターは Valkey に置き、Valkey に接続できないときはインスタンス内のメモリで数える。
package ratelimit

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/valkeyconn"
)

//go:generate go tool mockgen -source=limiter.go -destination=mock/limiter.go -package=mock

// KeyPrefix はカウンターのキーの接頭辞である。
const KeyPrefix = "sakusaku:v1:ratelimit:"

// Decision は流量制限の判定結果である。
type Decision struct {
	Allowed bool
	// RetryAfter は拒否したとき、次の窓が始まるまでの時間である。
	RetryAfter time.Duration
}

// Limiter は固定の時間窓ごとに回数を数え、上限を超えたら拒否する。
type Limiter interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (*Decision, error)
}

// windowStart は now を含む窓の開始時刻と、その窓の番号を返す。
func windowStart(now time.Time, window time.Duration) (time.Time, int64) {
	index := now.UnixNano() / int64(window)

	return time.Unix(0, index*int64(window)), index
}

// ValkeyLimiter は Valkey で全インスタンスの回数を数える Limiter である。
// Valkey が応答しないときに呼び出し元を待たせないよう、操作ごとに timeout を設ける。
type ValkeyLimiter struct {
	conn    valkeyconn.Provider
	timeout time.Duration
	now     func() time.Time
}

var _ Limiter = new(ValkeyLimiter)

// NewValkeyLimiter は ValkeyLimiter を作る。
func NewValkeyLimiter(conn valkeyconn.Provider, timeout time.Duration) *ValkeyLimiter {
	return &ValkeyLimiter{conn: conn, timeout: timeout, now: time.Now}
}

// Allow は窓ごとのカウンターを INCR し、上限以下なら許可する。
func (l *ValkeyLimiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (*Decision, error) {
	now := l.now()
	start, index := windowStart(now, window)
	counterKey := KeyPrefix + key + ":" + strconv.FormatInt(index, 10)

	client, err := l.conn.Client()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, l.timeout)
	defer cancel()

	results := client.DoMulti(ctx,
		client.B().Incr().Key(counterKey).Build(),
		// 窓が終わったカウンターは使わないので、窓の 2 倍で消す。
		client.B().Pexpire().Key(counterKey).Milliseconds((2 * window).Milliseconds()).Build(),
	)
	count, err := results[0].AsInt64()
	if err != nil {
		return nil, fmt.Errorf("failed to increment rate limit counter: %w", err)
	}
	if err := results[1].Error(); err != nil {
		return nil, fmt.Errorf("failed to set expiry of rate limit counter: %w", err)
	}

	if count <= int64(limit) {
		return &Decision{Allowed: true}, nil
	}

	return &Decision{Allowed: false, RetryAfter: start.Add(window).Sub(now)}, nil
}

// MemoryLimiter はインスタンス内のメモリで回数を数える Limiter である。
type MemoryLimiter struct {
	mu       sync.Mutex
	counters map[string]*memoryCounter
	now      func() time.Time
}

type memoryCounter struct {
	index int64
	count int
}

var _ Limiter = new(MemoryLimiter)

// NewMemoryLimiter は MemoryLimiter を作る。
func NewMemoryLimiter() *MemoryLimiter {
	return &MemoryLimiter{counters: map[string]*memoryCounter{}, now: time.Now}
}

// Allow は窓ごとに回数を数え、上限以下なら許可する。
func (l *MemoryLimiter) Allow(_ context.Context, key string, limit int, window time.Duration) (*Decision, error) {
	now := l.now()
	start, index := windowStart(now, window)

	l.mu.Lock()
	defer l.mu.Unlock()

	c, ok := l.counters[key]
	if !ok || c.index != index {
		// 窓が変わったら数え直す。古い窓のカウンターは、ここで上書きして捨てる。
		c = &memoryCounter{index: index}
		l.counters[key] = c
	}
	c.count++
	if len(l.counters) > maxMemoryCounters {
		l.evict(index)
	}

	if c.count <= limit {
		return &Decision{Allowed: true}, nil
	}

	return &Decision{Allowed: false, RetryAfter: start.Add(window).Sub(now)}, nil
}

// maxMemoryCounters は、クライアントの数だけカウンターが増え続けないようにする上限である。
const maxMemoryCounters = 100_000

func (l *MemoryLimiter) evict(current int64) {
	for k, c := range l.counters {
		if c.index != current {
			delete(l.counters, k)
		}
	}
}

// FallbackLimiter は primary で数え、primary が失敗したら fallback で数える Limiter である。
// fallback で数えるときは、上限を divisor で割る。全インスタンスの合計の上限をインスタンスごとに割り振るためである。
type FallbackLimiter struct {
	primary  Limiter
	fallback Limiter
	divisor  int
	logger   *slog.Logger
}

var _ Limiter = new(FallbackLimiter)

// NewFallbackLimiter は FallbackLimiter を作る。primary が nil なら、常に fallback で数える。
func NewFallbackLimiter(primary, fallback Limiter, divisor int, logger *slog.Logger) *FallbackLimiter {
	return &FallbackLimiter{primary: primary, fallback: fallback, divisor: max(divisor, 1), logger: logger}
}

// Allow は primary で判定し、失敗したら fallback で判定する。
func (l *FallbackLimiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (*Decision, error) {
	if l.primary != nil {
		d, err := l.primary.Allow(ctx, key, limit, window)
		if err == nil {
			return d, nil
		}
		l.logger.WarnContext(ctx, "shared rate limiter is unavailable, falling back to in-memory limiter", slog.Any("error", err))
	}

	return l.fallback.Allow(ctx, key, max(limit/l.divisor, 1), window)
}
