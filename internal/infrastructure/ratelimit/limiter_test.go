package ratelimit_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valkey-io/valkey-go"
	"go.uber.org/mock/gomock"

	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/ratelimit"
	ratelimitmock "github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/ratelimit/mock"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/valkeyconn"
)

// allowN は limiter を n 回呼び、許可された回数を返す。
func allowN(t *testing.T, l ratelimit.Limiter, key string, limit, n int) int {
	t.Helper()

	allowed := 0
	for range n {
		d, err := l.Allow(context.Background(), key, limit, time.Hour)
		require.NoError(t, err)
		if d.Allowed {
			allowed++
		} else {
			assert.Positive(t, d.RetryAfter)
			assert.LessOrEqual(t, d.RetryAfter, time.Hour)
		}
	}

	return allowed
}

func TestMemoryLimiter(t *testing.T) {
	t.Parallel()

	l := ratelimit.NewMemoryLimiter(ratelimit.DefaultMemoryCapacity)
	assert.Equal(t, 3, allowN(t, l, "a", 3, 5), "上限までは許可し、超えたら拒否する")
	assert.Equal(t, 3, allowN(t, l, "b", 3, 5), "キーごとに数える")
}

func TestMemoryLimiter_Capacity(t *testing.T) {
	t.Parallel()

	const window = 100 * time.Millisecond
	l := ratelimit.NewMemoryLimiter(2)
	allow := func(key string) bool {
		d, err := l.Allow(context.Background(), key, 10, window)
		require.NoError(t, err)

		return d.Allowed
	}

	// 窓の境目をまたがないよう、窓が始まった直後から数える。
	time.Sleep(time.Until(time.Now().Truncate(window).Add(window)))
	assert.True(t, allow("a"))
	assert.True(t, allow("b"))
	assert.True(t, allow("c"), "カウンターの数が上限に達しても、新しいキーを締め出さない")
	assert.Equal(t, 2, l.Len(), "既存のカウンターを捨てて、上限を守る")

	time.Sleep(window)
	assert.True(t, allow("d"))
	assert.Equal(t, 1, l.Len(), "窓が変わると、古い窓のカウンターをまとめて捨てる")
}

func TestMemoryLimiter_Windows(t *testing.T) {
	t.Parallel()

	l := ratelimit.NewMemoryLimiter(ratelimit.DefaultMemoryCapacity)
	allow := func(key string, window time.Duration) bool {
		d, err := l.Allow(context.Background(), key, 1, window)
		require.NoError(t, err)

		return d.Allowed
	}

	// 分の境目をまたぐと数え直しになるので、境目の近くなら次の分まで待つ。
	if until := time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)); until < time.Second {
		time.Sleep(until)
	}
	// 秒の窓と分の窓を交互に数えても、互いのカウンターを捨てない。
	assert.True(t, allow("minute", time.Minute))
	assert.True(t, allow("second", time.Second))
	assert.False(t, allow("minute", time.Minute), "秒の窓を数えても、分の窓のカウンターは残る")
}

func TestClientLimiter_AllowClient(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		client  string
		wantKey string
	}{
		{name: "IPv4 はアドレスごとに数える", client: "198.51.100.1", wantKey: "client:198.51.100.1"},
		{name: "IPv6 は /64 ごとに数える", client: "2001:db8:1:2:3:4:5:6", wantKey: "client:2001:db8:1:2::/64"},
		{name: "IPv4 射影の IPv6 は IPv4 として数える", client: "::ffff:198.51.100.1", wantKey: "client:198.51.100.1"},
		{name: "読めない値はそのまま数える", client: "unknown", wantKey: "client:unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			limiter := ratelimitmock.NewMockLimiter(gomock.NewController(t))
			limiter.EXPECT().Allow(gomock.Any(), tt.wantKey, 60, time.Minute).Return(&ratelimit.Decision{Allowed: true}, nil)

			allowed, _, err := ratelimit.NewClientLimiter(limiter, 60).AllowClient(context.Background(), tt.client)
			require.NoError(t, err)
			assert.True(t, allowed)
		})
	}
}

// failingLimiter は常に失敗する Limiter のモックを作る。
func failingLimiter(t *testing.T) ratelimit.Limiter {
	t.Helper()

	l := ratelimitmock.NewMockLimiter(gomock.NewController(t))
	l.EXPECT().Allow(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("valkey is down")).AnyTimes()

	return l
}

func TestFallbackLimiter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		primary func(t *testing.T) ratelimit.Limiter
		divisor int
		limit   int
		want    int
	}{
		{name: "primary が使えれば primary で数える", primary: func(*testing.T) ratelimit.Limiter { return ratelimit.NewMemoryLimiter(ratelimit.DefaultMemoryCapacity) }, divisor: 4, limit: 8, want: 8},
		{name: "primary が失敗すれば、上限を divisor で割って fallback で数える", primary: failingLimiter, divisor: 4, limit: 8, want: 2},
		{name: "primary がなければ fallback で数える", primary: func(*testing.T) ratelimit.Limiter { return nil }, divisor: 1, limit: 8, want: 8},
		{name: "割った上限は 1 を下回らない", primary: failingLimiter, divisor: 10, limit: 3, want: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			l := ratelimit.NewFallbackLimiter(tt.primary(t), ratelimit.NewMemoryLimiter(ratelimit.DefaultMemoryCapacity), tt.divisor, slog.New(slog.DiscardHandler))
			assert.Equal(t, tt.want, allowN(t, l, "k", tt.limit, 20))
		})
	}
}

// TestValkeyLimiter は Valkey で全インスタンスの回数を数えることを確かめる。
// SAKUSAKU_TEST_VALKEY_ADDR に Valkey の接続先を渡したときだけ動かす (mise run test:valkey)。
func TestValkeyLimiter(t *testing.T) {
	t.Parallel()

	addr := os.Getenv("SAKUSAKU_TEST_VALKEY_ADDR")
	if addr == "" {
		t.Skip("SAKUSAKU_TEST_VALKEY_ADDR is not set")
	}
	conn := valkeyconn.Connect(t.Context(), valkey.ClientOption{InitAddress: []string{addr}, DisableCache: true}, time.Second, slog.New(slog.DiscardHandler))
	t.Cleanup(conn.Close)
	_, err := conn.Client()
	require.NoError(t, err)

	// 2 つのインスタンスを模して、同じ Valkey を共有する Limiter を 2 つ作る。
	instance1 := ratelimit.NewValkeyLimiter(conn, time.Second)
	instance2 := ratelimit.NewValkeyLimiter(conn, time.Second)
	key := "test:" + t.Name() + ":" + time.Now().Format(time.RFC3339Nano)

	allowed := allowN(t, instance1, key, 5, 3) + allowN(t, instance2, key, 5, 3)
	assert.Equal(t, 5, allowed, "全インスタンスの合計で上限を守る")
}
