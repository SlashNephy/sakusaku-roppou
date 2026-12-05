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
		Limit:       100,
		ClientLimit: 2,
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
