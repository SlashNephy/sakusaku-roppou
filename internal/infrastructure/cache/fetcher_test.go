package cache_test

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/cache"
	cachemock "github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/cache/mock"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
	egovmock "github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov/mock"
)

const civilLawID = "129AC0000000089"

// storeOnce は、最初の Get では値がなく、Set で保存した値を 2 回目以降の Get で返す Store のモックを作る。
// Set に渡された TTL を ttl に記録する。
func storeOnce(ctrl *gomock.Controller, ttl *time.Duration) *cachemock.MockStore {
	store := cachemock.NewMockStore(ctrl)
	var saved []byte
	store.EXPECT().Get(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, string) ([]byte, bool, error) {
		return saved, saved != nil, nil
	}).Times(2)
	store.EXPECT().Set(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, value []byte, d time.Duration) error {
			saved, *ttl = value, d

			return nil
		}).MaxTimes(1)

	return store
}

func TestFetcher_Fetch(t *testing.T) {
	t.Parallel()

	fetchedAt := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	ok := &egov.Response{Body: []byte(`{"law":"民法"}`), FetchedAt: fetchedAt}
	elmNotFound := &egov.APIError{StatusCode: 400, Code: egov.CodeElementNotFound, Message: "not found"}
	unavailable := &egov.APIError{StatusCode: 503}

	tests := []struct {
		name string
		req  *egov.Request
		resp *egov.Response
		err  error
		// wantCalls は 2 回呼んだときに、e-Gov を呼ぶ回数である。
		wantCalls int
		wantTTL   time.Duration
	}{
		{
			name:      "law_revision_id を指定した本文は長く保存し、2 回目は e-Gov を呼ばない",
			req:       &egov.Request{Endpoint: egov.EndpointLawData, PathParam: civilLawID + "_20260624_508AC0000000045"},
			resp:      ok,
			wantCalls: 1,
			wantTTL:   cache.DefaultTTLs().LawDataRevision,
		},
		{
			name:      "law_id を指定した本文は 24 時間保存する",
			req:       &egov.Request{Endpoint: egov.EndpointLawData, PathParam: civilLawID},
			resp:      ok,
			wantCalls: 1,
			wantTTL:   cache.DefaultTTLs().LawData,
		},
		{
			name:      "検索は 1 時間保存する",
			req:       &egov.Request{Endpoint: egov.EndpointLaws, Query: url.Values{"law_num": {"明治二十九年法律第八十九号"}}},
			resp:      ok,
			wantCalls: 1,
			wantTTL:   cache.DefaultTTLs().Search,
		},
		{
			name:      "4xx は短く保存し、2 回目も同じエラーを返す",
			req:       &egov.Request{Endpoint: egov.EndpointLawData, PathParam: civilLawID},
			err:       elmNotFound,
			wantCalls: 1,
			wantTTL:   cache.DefaultTTLs().ClientError,
		},
		{
			name:      "429 は時間を置けば通りうるので保存しない",
			req:       &egov.Request{Endpoint: egov.EndpointLawData, PathParam: civilLawID},
			err:       &egov.APIError{StatusCode: 429},
			wantCalls: 2,
		},
		{
			name:      "5xx は保存しない",
			req:       &egov.Request{Endpoint: egov.EndpointLawData, PathParam: civilLawID},
			err:       unavailable,
			wantCalls: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			var ttl time.Duration
			next := egovmock.NewMockFetcher(ctrl)
			next.EXPECT().Fetch(gomock.Any(), tt.req).Return(tt.resp, tt.err).Times(tt.wantCalls)

			f, err := cache.NewFetcher(next, storeOnce(ctrl, &ttl), cache.DefaultTTLs(), slog.New(slog.DiscardHandler), nil)
			require.NoError(t, err)

			for range 2 {
				resp, err := f.Fetch(context.Background(), tt.req)
				if tt.err != nil {
					assert.Equal(t, tt.err, err)

					continue
				}
				require.NoError(t, err)
				assert.Equal(t, tt.resp.Body, resp.Body)
				// キャッシュから返しても、e-Gov から取得した日時のままにする。
				assert.True(t, tt.resp.FetchedAt.Equal(resp.FetchedAt))
			}
			assert.Equal(t, tt.wantTTL, ttl)
		})
	}
}

func TestFetcher_Fetch_StoreUnavailable(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	store := cachemock.NewMockStore(ctrl)
	store.EXPECT().Get(gomock.Any(), gomock.Any()).Return(nil, false, errors.New("valkey is down")).Times(2)
	store.EXPECT().Set(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(errors.New("valkey is down")).Times(2)
	req := &egov.Request{Endpoint: egov.EndpointLawData, PathParam: civilLawID}
	next := egovmock.NewMockFetcher(ctrl)
	next.EXPECT().Fetch(gomock.Any(), req).Return(&egov.Response{Body: []byte("{}")}, nil).Times(2)

	f, err := cache.NewFetcher(next, store, cache.DefaultTTLs(), slog.New(slog.DiscardHandler), nil)
	require.NoError(t, err)

	// Store が使えなければ、キャッシュせずに毎回 e-Gov を呼び、エラーにはしない。
	for range 2 {
		_, err := f.Fetch(context.Background(), req)
		require.NoError(t, err)
	}
}

func TestFetcher_Fetch_Deadline(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	store := cachemock.NewMockStore(ctrl)
	store.EXPECT().Get(gomock.Any(), gomock.Any()).Return(nil, false, nil)
	store.EXPECT().Set(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	next := egovmock.NewMockFetcher(ctrl)
	next.EXPECT().Fetch(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, *egov.Request) (*egov.Response, error) {
		// e-Gov が応答しない状態を模す。テストの終わりまで返さない。
		<-release

		return &egov.Response{}, nil
	}).MaxTimes(1)

	f, err := cache.NewFetcher(next, store, cache.DefaultTTLs(), slog.New(slog.DiscardHandler), nil)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = f.Fetch(ctx, &egov.Request{Endpoint: egov.EndpointLawData, PathParam: civilLawID})

	require.ErrorIs(t, err, context.DeadlineExceeded, "e-Gov が応答しなくても、呼び出し元は自分の期限で戻る")
	assert.Less(t, time.Since(start), time.Second)
}

func TestKey(t *testing.T) {
	t.Parallel()

	query := url.Values{"law_title": {"民法"}, "limit": {"20"}}
	reversed := url.Values{"limit": {"20"}, "law_title": {"民法"}}
	a := &egov.Request{Endpoint: egov.EndpointLaws, Query: query}
	b := &egov.Request{Endpoint: egov.EndpointLaws, Query: reversed}
	c := &egov.Request{Endpoint: egov.EndpointKeyword, Query: query}

	assert.Equal(t, cache.Key(a), cache.Key(b), "引数の順番に左右されない")
	assert.NotEqual(t, cache.Key(a), cache.Key(c), "エンドポイントが違えば別のキーになる")
}
