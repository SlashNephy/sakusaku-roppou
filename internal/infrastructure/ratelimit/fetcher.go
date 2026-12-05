package ratelimit

import (
	"context"
	"fmt"
	"time"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
)

// 待っても順番が来なかったことを示すエラー。再試行しても同じ結果になるので、egov.ErrNotRetryable を包む。
var (
	// ErrBusy は e-Gov への要求が全体の上限に達したことを示す。
	ErrBusy = fmt.Errorf("e-Gov API is busy: too many requests from this server: %w", egov.ErrNotRetryable)
	// ErrClientBusy は 1 つのクライアントからの e-Gov への要求が上限に達したことを示す。
	ErrClientBusy = fmt.Errorf("too many e-Gov API requests from this client. Try again later: %w", egov.ErrNotRetryable)
)

// upstreamKey は e-Gov への要求を数えるカウンターのキーである。
const upstreamKey = "egov"

// Fetcher は e-Gov への要求を制限する egov.Fetcher のデコレーターである。
// 全インスタンスの合計で limit 回/秒に制限する。ctx にクライアントがあれば、クライアントごとにも
// clientLimit 回/秒と clientLimitPerMinute 回/分に制限する。
// 秒あたりの上限は短い間の集中を、分あたりの上限は使い続けるクライアントを抑える。キャッシュに当たらない要求を続ける
// 少数のクライアントが、全体の枠を使い切らないようにするためである。
// キャッシュはこのデコレーターの外側にあるので、キャッシュに当たった要求は数えない。
// 上限に達したときは、次の窓まで待つ。maxWait 待っても順番が来なければエラーを返す。
type Fetcher struct {
	next                 egov.Fetcher
	limiter              Limiter
	limit                int
	clientLimit          int
	clientLimitPerMinute int
	maxWait              time.Duration
	observer             func()
}

var _ egov.Fetcher = new(Fetcher)

// FetcherOptions は Fetcher の設定である。
type FetcherOptions struct {
	// Limit は全インスタンスの合計の上限 (回/秒) である。
	Limit int
	// ClientLimit はクライアントごとの上限 (回/秒) である。
	ClientLimit int
	// ClientLimitPerMinute はクライアントごとの上限 (回/分) である。
	ClientLimitPerMinute int
	MaxWait              time.Duration
	// Observer は拒否したときに呼ばれる。nil でもよい。
	Observer func()
}

// NewFetcher は Fetcher を作る。
func NewFetcher(next egov.Fetcher, limiter Limiter, opts *FetcherOptions) *Fetcher {
	observer := opts.Observer
	if observer == nil {
		observer = func() {}
	}

	return &Fetcher{
		next:                 next,
		limiter:              limiter,
		limit:                opts.Limit,
		clientLimit:          opts.ClientLimit,
		clientLimitPerMinute: opts.ClientLimitPerMinute,
		maxWait:              opts.MaxWait,
		observer:             observer,
	}
}

// Fetch は、クライアントごとと全体の順番が来るまで待ってから next を呼ぶ。
func (f *Fetcher) Fetch(ctx context.Context, req *egov.Request) (*egov.Response, error) {
	deadline := time.Now().Add(f.maxWait)
	if client, ok := domain.ClientFromContext(ctx); ok {
		key := clientKey(client)
		// 分あたりの上限に達したときの待ち時間は maxWait より長いので、待たずにエラーになる。
		if err := f.wait(ctx, "egov-client-minute:"+key, f.clientLimitPerMinute, time.Minute, deadline, ErrClientBusy); err != nil {
			return nil, err
		}
		if err := f.wait(ctx, "egov-client:"+key, f.clientLimit, time.Second, deadline, ErrClientBusy); err != nil {
			return nil, err
		}
	}
	if err := f.wait(ctx, upstreamKey, f.limit, time.Second, deadline, ErrBusy); err != nil {
		return nil, err
	}

	return f.next.Fetch(ctx, req)
}

// wait は key の順番が来るまで待つ。deadline までに順番が来なければ busy を返す。
func (f *Fetcher) wait(ctx context.Context, key string, limit int, window time.Duration, deadline time.Time, busy error) error {
	for {
		d, err := f.limiter.Allow(ctx, key, limit, window)
		if err != nil {
			return err
		}
		if d.Allowed {
			return nil
		}
		if time.Now().Add(d.RetryAfter).After(deadline) {
			f.observer()

			return busy
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d.RetryAfter):
		}
	}
}
