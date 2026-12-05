package ratelimit

import (
	"context"
	"fmt"
	"time"

	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
)

// ErrBusy は e-Gov への要求の上限に達し、待っても順番が来なかったことを示す。
// 再試行しても同じ結果になるので、egov.ErrNotRetryable を包む。
var ErrBusy = fmt.Errorf("e-Gov API is busy: too many requests from this server: %w", egov.ErrNotRetryable)

// upstreamKey は e-Gov への要求を数えるカウンターのキーである。
const upstreamKey = "egov"

// Fetcher は e-Gov への要求を全インスタンスの合計で limit 回/秒に制限する egov.Fetcher のデコレーターである。
// 上限に達したときは、次の窓まで待つ。maxWait 待っても順番が来なければ ErrBusy を返す。
type Fetcher struct {
	next     egov.Fetcher
	limiter  Limiter
	limit    int
	maxWait  time.Duration
	observer func()
}

var _ egov.Fetcher = new(Fetcher)

// NewFetcher は Fetcher を作る。observer は拒否したときに呼ばれる。nil でもよい。
func NewFetcher(next egov.Fetcher, limiter Limiter, limit int, maxWait time.Duration, observer func()) *Fetcher {
	if observer == nil {
		observer = func() {}
	}

	return &Fetcher{next: next, limiter: limiter, limit: limit, maxWait: maxWait, observer: observer}
}

// Fetch は順番が来るまで待ってから next を呼ぶ。
func (f *Fetcher) Fetch(ctx context.Context, req *egov.Request) (*egov.Response, error) {
	deadline := time.Now().Add(f.maxWait)
	for {
		d, err := f.limiter.Allow(ctx, upstreamKey, f.limit, time.Second)
		if err != nil {
			return nil, err
		}
		if d.Allowed {
			return f.next.Fetch(ctx, req)
		}
		if time.Now().Add(d.RetryAfter).After(deadline) {
			f.observer()

			return nil, ErrBusy
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(d.RetryAfter):
		}
	}
}
