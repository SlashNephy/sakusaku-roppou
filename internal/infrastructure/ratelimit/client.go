package ratelimit

import (
	"context"
	"time"
)

// ClientLimiter はクライアントごとのツール呼び出しを 1 分あたり limit 回に制限する。
type ClientLimiter struct {
	limiter Limiter
	limit   int
}

// NewClientLimiter は ClientLimiter を作る。
func NewClientLimiter(limiter Limiter, limit int) *ClientLimiter {
	return &ClientLimiter{limiter: limiter, limit: limit}
}

// AllowClient は client のツール呼び出しを許可するかと、拒否したときに再試行までの目安を返す。
func (l *ClientLimiter) AllowClient(ctx context.Context, client string) (bool, time.Duration, error) {
	d, err := l.limiter.Allow(ctx, "client:"+client, l.limit, time.Minute)
	if err != nil {
		return false, 0, err
	}

	return d.Allowed, d.RetryAfter, nil
}

// Limit は 1 分あたりの上限である。
func (l *ClientLimiter) Limit() int {
	return l.limit
}
