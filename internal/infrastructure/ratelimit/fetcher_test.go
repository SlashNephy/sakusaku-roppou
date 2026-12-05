package ratelimit_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
	egovmock "github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov/mock"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/ratelimit"
)

func TestFetcher_ClientLimit(t *testing.T) {
	t.Parallel()

	next := egovmock.NewMockFetcher(gomock.NewController(t))
	next.EXPECT().Fetch(gomock.Any(), gomock.Any()).Return(&egov.Response{}, nil).Times(3)
	f := ratelimit.NewFetcher(next, ratelimit.NewMemoryLimiter(ratelimit.DefaultMemoryCapacity), &ratelimit.FetcherOptions{
		Limit:                100,
		ClientLimit:          2,
		ClientLimitPerMinute: 100,
		// 次の窓まで待たずに、すぐ拒否させる。
		MaxWait: 0,
	})
	fetch := func(client string) error {
		_, err := f.Fetch(domain.WithClient(context.Background(), client), &egov.Request{Endpoint: egov.EndpointLaws})

		return err
	}

	// 窓の境目をまたがないよう、窓が始まった直後から数える。
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	require.NoError(t, fetch("198.51.100.1"))
	require.NoError(t, fetch("198.51.100.1"))
	require.ErrorIs(t, fetch("198.51.100.1"), ratelimit.ErrClientBusy, "1 つのクライアントは上限を超えられない")
	assert.NoError(t, fetch("198.51.100.2"), "ほかのクライアントは全体の枠が残っていれば使える")
}

func TestFetcher_ClientLimitPerMinute(t *testing.T) {
	t.Parallel()

	next := egovmock.NewMockFetcher(gomock.NewController(t))
	next.EXPECT().Fetch(gomock.Any(), gomock.Any()).Return(&egov.Response{}, nil).Times(3)
	f := ratelimit.NewFetcher(next, ratelimit.NewMemoryLimiter(ratelimit.DefaultMemoryCapacity), &ratelimit.FetcherOptions{
		Limit:                100,
		ClientLimit:          100,
		ClientLimitPerMinute: 2,
		// 分あたりの上限は、秒あたりより長く待たないと順番が来ない。ここでは 5 秒まで待たせても拒否されることを確かめる。
		MaxWait: 5 * time.Second,
	})
	fetch := func(client string) error {
		_, err := f.Fetch(domain.WithClient(context.Background(), client), &egov.Request{Endpoint: egov.EndpointLaws})

		return err
	}

	// 分の境目をまたぐと数え直しになるので、境目の近くなら次の分まで待つ。
	if time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)) < 10*time.Second {
		time.Sleep(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)))
	}
	start := time.Now()
	require.NoError(t, fetch("198.51.100.1"))
	require.NoError(t, fetch("198.51.100.1"))
	require.ErrorIs(t, fetch("198.51.100.1"), ratelimit.ErrClientBusy, "使い続けるクライアントは、分あたりの上限で止まる")
	assert.Less(t, time.Since(start), time.Second, "分あたりの上限では、次の分まで待たずにすぐエラーにする")
	assert.NoError(t, fetch("198.51.100.2"))
}
