package egov

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"
)

//go:generate go tool mockgen -source=fetcher.go -destination=mock/fetcher.go -package=mock

// Endpoint は e-Gov 法令 API のエンドポイントである。
type Endpoint string

const (
	EndpointLaws         Endpoint = "laws"
	EndpointKeyword      Endpoint = "keyword"
	EndpointLawData      Endpoint = "law_data"
	EndpointLawRevisions Endpoint = "law_revisions"
)

// Request は e-Gov 法令 API への 1 回の要求である。
type Request struct {
	Endpoint Endpoint
	// PathParam は /law_data/{id} のようなパスの引数である。なければ空にする。
	PathParam string
	Query     url.Values
}

// Fetcher は e-Gov 法令 API から応答本文を取得する。
// キャッシュと流量制限は、この interface を包むデコレーターとして実装する。
type Fetcher interface {
	Fetch(ctx context.Context, req *Request) (*Response, error)
}

// Response は e-Gov 法令 API の応答本文と、それを e-Gov から取得した日時である。
// キャッシュから返すときも、FetchedAt は e-Gov から取得した日時のままにする。
type Response struct {
	Body      []byte    `json:"body"`
	FetchedAt time.Time `json:"fetched_at"`
}

// APIError は e-Gov 法令 API が返したエラーである。
type APIError struct {
	StatusCode int    `json:"status_code"`
	Code       string `json:"code"`
	Message    string `json:"message"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("e-Gov API error: status=%d code=%s message=%s", e.StatusCode, e.Code, e.Message)
}

// IsClientError は 4xx のエラーであるかを返す。
func (e *APIError) IsClientError() bool {
	return e.StatusCode >= 400 && e.StatusCode < 500
}

// CodeElementNotFound は elm に合致する要素がないことを示すエラーコードである。
const CodeElementNotFound = "400021"

// CodeNoResults は検索の結果が 0 件であることを示すエラーコードである。/keyword は 0 件のとき 404 でこれを返す。
const CodeNoResults = "404001"

// IsNoResults は err が検索の結果が 0 件であることを示すかを返す。
func IsNoResults(err error) bool {
	var apiErr *APIError

	return errors.As(err, &apiErr) && apiErr.Code == CodeNoResults
}

// ErrBodyTooLarge は e-Gov の応答本文が上限を超えたことを示す。
var ErrBodyTooLarge = errors.New("e-Gov API response is too large")

// HTTPFetcher は HTTP で e-Gov 法令 API を 1 回呼ぶ Fetcher である。再試行は RetryFetcher で行う。
type HTTPFetcher struct {
	baseURL     string
	httpClient  *http.Client
	userAgent   string
	maxBodySize int64
}

var _ Fetcher = new(HTTPFetcher)

// HTTPFetcherOptions は HTTPFetcher の設定である。
type HTTPFetcherOptions struct {
	BaseURL     string
	UserAgent   string
	Timeout     time.Duration
	MaxBodySize int64
}

// NewHTTPFetcher は HTTPFetcher を作る。
func NewHTTPFetcher(opts *HTTPFetcherOptions) *HTTPFetcher {
	return &HTTPFetcher{
		baseURL:     strings.TrimRight(opts.BaseURL, "/"),
		httpClient:  &http.Client{Timeout: opts.Timeout},
		userAgent:   opts.UserAgent,
		maxBodySize: opts.MaxBodySize,
	}
}

// Fetch は応答本文を返す。
func (f *HTTPFetcher) Fetch(ctx context.Context, req *Request) (*Response, error) {
	u := f.baseURL + "/" + string(req.Endpoint)
	if req.PathParam != "" {
		u += "/" + url.PathEscape(req.PathParam)
	}
	query := url.Values{}
	maps.Copy(query, req.Query)
	query.Set("response_format", "json")
	u += "?" + query.Encode()

	body, err := f.fetchOnce(ctx, u)
	if err != nil {
		return nil, err
	}

	return &Response{Body: body, FetchedAt: time.Now()}, nil
}

// RetryFetcher は、5xx とネットワークエラーのときだけ next を指数バックオフで再試行する Fetcher である。
// 再試行も流量制限とメトリクスに数えるよう、それらのデコレーターより外側に置く。
type RetryFetcher struct {
	next       Fetcher
	maxRetries int
	backoff    time.Duration
}

var _ Fetcher = new(RetryFetcher)

// NewRetryFetcher は RetryFetcher を作る。
func NewRetryFetcher(next Fetcher, maxRetries int, backoff time.Duration) *RetryFetcher {
	return &RetryFetcher{next: next, maxRetries: maxRetries, backoff: backoff}
}

// Fetch は next を呼び、再試行して結果が変わりうるエラーなら再試行する。
func (f *RetryFetcher) Fetch(ctx context.Context, req *Request) (*Response, error) {
	var lastErr error
	for attempt := 0; attempt <= f.maxRetries; attempt++ {
		if attempt > 0 {
			wait := f.backoff * time.Duration(1<<(attempt-1))
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
		}

		resp, err := f.next.Fetch(ctx, req)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if !retryable(err) || ctx.Err() != nil {
			return nil, err
		}
	}

	return nil, lastErr
}

// retryable は再試行して結果が変わりうるエラーかを返す。4xx と、本文が上限を超えたときは変わらない。
// 流量制限で待っても順番が来なかったときも、すぐに再試行すると同じ結果になるので再試行しない。
func retryable(err error) bool {
	if apiErr, ok := errors.AsType[*APIError](err); ok {
		return apiErr.StatusCode >= 500
	}

	return !errors.Is(err, ErrBodyTooLarge) && !errors.Is(err, ErrNotRetryable)
}

// ErrNotRetryable は、再試行しても結果が変わらないエラーに包む。
var ErrNotRetryable = errors.New("not retryable")

func (f *HTTPFetcher) fetchOnce(ctx context.Context, u string) ([]byte, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	httpReq.Header.Set("User-Agent", f.userAgent)
	httpReq.Header.Set("Accept", "application/json")

	resp, err := f.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("failed to request e-Gov API: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, f.maxBodySize+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read e-Gov API response: %w", err)
	}
	if int64(len(body)) > f.maxBodySize {
		return nil, fmt.Errorf("%w: limit is %d bytes", ErrBodyTooLarge, f.maxBodySize)
	}

	if resp.StatusCode != http.StatusOK {
		apiErr := &APIError{StatusCode: resp.StatusCode}
		// エラーの本文は {"code": ..., "message": ...} の形である。読めなければ本文の先頭を残す。
		if jsonErr := json.Unmarshal(body, apiErr); jsonErr != nil || apiErr.Code == "" {
			apiErr.Message = truncate(string(body), 200)
		}
		apiErr.StatusCode = resp.StatusCode

		return nil, apiErr
	}

	return body, nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}

	return string(r[:n])
}
