package egov_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
)

func TestRetryFetcher_HTTPFetcher(t *testing.T) {
	t.Parallel()

	const okBody = `{"ok":true}`

	tests := []struct {
		name string
		// statuses は呼ばれた順に返すステータスである。最後の値を繰り返す。
		statuses  []int
		body      string
		wantCalls int32
		wantBody  string
		wantErr   *egov.APIError
		// wantOther は APIError ではないエラー (本文が上限を超えた) を期待するときに true にする。
		wantOther bool
	}{
		{
			name:      "成功した応答の本文を返す",
			statuses:  []int{http.StatusOK},
			body:      okBody,
			wantCalls: 1,
			wantBody:  okBody,
		},
		{
			name:      "4xx は再試行せず、エラーコードとメッセージを返す",
			statuses:  []int{http.StatusBadRequest},
			body:      `{"code":"400021","message":"要素（elm）に合致する要素が法令本文に存在しません。"}`,
			wantCalls: 1,
			wantErr:   &egov.APIError{StatusCode: 400, Code: "400021", Message: "要素（elm）に合致する要素が法令本文に存在しません。"},
		},
		{
			name:      "5xx は再試行し、成功すれば本文を返す",
			statuses:  []int{http.StatusBadGateway, http.StatusOK},
			body:      okBody,
			wantCalls: 2,
			wantBody:  okBody,
		},
		{
			name:      "5xx が続けば、最大回数まで再試行してエラーを返す",
			statuses:  []int{http.StatusServiceUnavailable},
			body:      `upstream down`,
			wantCalls: 3,
			wantErr:   &egov.APIError{StatusCode: 503, Message: "upstream down"},
		},
		{
			name:      "本文が上限を超えればエラーにする",
			statuses:  []int{http.StatusOK},
			body:      strings.Repeat("x", 257),
			wantCalls: 1,
			wantOther: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var calls atomic.Int32
			var gotQuery url.Values
			var gotPath, gotUA string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				gotQuery, gotPath, gotUA = r.URL.Query(), r.URL.Path, r.UserAgent()
				status := tt.statuses[min(int(n), len(tt.statuses))-1]
				w.WriteHeader(status)
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(srv.Close)

			f := egov.NewRetryFetcher(egov.NewHTTPFetcher(&egov.HTTPFetcherOptions{
				BaseURL:     srv.URL + "/api/2/",
				UserAgent:   "test-agent",
				Timeout:     time.Second,
				MaxBodySize: 256,
			}), 2, time.Millisecond)
			resp, err := f.Fetch(context.Background(), &egov.Request{
				Endpoint:  egov.EndpointLawData,
				PathParam: "明治二十九年法律第八十九号",
				Query:     url.Values{"elm": {"MainProvision-Article_709"}},
			})

			assert.Equal(t, tt.wantCalls, calls.Load())
			assert.Equal(t, "/api/2/law_data/明治二十九年法律第八十九号", gotPath)
			assert.Equal(t, "MainProvision-Article_709", gotQuery.Get("elm"))
			assert.Equal(t, "json", gotQuery.Get("response_format"))
			assert.Equal(t, "test-agent", gotUA)

			switch {
			case tt.wantErr != nil:
				var apiErr *egov.APIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, tt.wantErr, apiErr)
			case tt.wantOther:
				require.ErrorIs(t, err, egov.ErrBodyTooLarge)
			default:
				require.NoError(t, err)
				assert.Equal(t, tt.wantBody, string(resp.Body))
				assert.False(t, resp.FetchedAt.IsZero())
			}
		})
	}
}
