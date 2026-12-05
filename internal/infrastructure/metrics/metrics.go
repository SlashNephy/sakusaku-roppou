// Package metrics は Prometheus のメトリクスを定義する。
package metrics

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"

	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
)

const (
	labelEndpoint = "endpoint"
	labelResult   = "result"
)

// Metrics はサーバーのメトリクスである。
type Metrics struct {
	Registry *prometheus.Registry

	ToolCalls        *prometheus.CounterVec
	ToolDuration     *prometheus.HistogramVec
	CacheResults     *prometheus.CounterVec
	EGovRequests     *prometheus.CounterVec
	EGovDuration     *prometheus.HistogramVec
	RateLimitRejects *prometheus.CounterVec
}

// New はメトリクスを作り、Registry に登録する。
func New() *Metrics {
	m := &Metrics{
		Registry: prometheus.NewRegistry(),
		ToolCalls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "sakusaku_tool_calls_total",
			Help: "Number of MCP tool calls.",
		}, []string{"tool", labelResult}),
		ToolDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "sakusaku_tool_duration_seconds",
			Help:    "Duration of MCP tool calls.",
			Buckets: prometheus.DefBuckets,
		}, []string{"tool"}),
		CacheResults: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "sakusaku_cache_results_total",
			Help: "Number of cache lookups by result.",
		}, []string{labelEndpoint, labelResult}),
		EGovRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "sakusaku_egov_requests_total",
			Help: "Number of requests to e-Gov API.",
		}, []string{labelEndpoint, "status"}),
		EGovDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "sakusaku_egov_request_duration_seconds",
			Help:    "Duration of requests to e-Gov API.",
			Buckets: prometheus.DefBuckets,
		}, []string{labelEndpoint}),
		RateLimitRejects: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "sakusaku_rate_limit_rejects_total",
			Help: "Number of requests rejected by rate limiters.",
		}, []string{"kind"}),
	}
	m.Registry.MustRegister(
		m.ToolCalls, m.ToolDuration, m.CacheResults, m.EGovRequests, m.EGovDuration, m.RateLimitRejects,
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	return m
}

// ObserveToolCall はツール呼び出しの数と所要時間を記録する。
func (m *Metrics) ObserveToolCall(tool string, failed bool, elapsed time.Duration) {
	result := "ok"
	if failed {
		result = "error"
	}
	m.ToolCalls.WithLabelValues(tool, result).Inc()
	m.ToolDuration.WithLabelValues(tool).Observe(elapsed.Seconds())
}

// ObserveClientRateLimited はクライアントごとの流量制限で拒否した数を数える。
func (m *Metrics) ObserveClientRateLimited() {
	m.RateLimitRejects.WithLabelValues("client").Inc()
}

// ObserveEGovRateLimited は e-Gov 全体の流量制限で拒否した数を数える。
func (m *Metrics) ObserveEGovRateLimited() {
	m.RateLimitRejects.WithLabelValues("egov").Inc()
}

// ObserveCache はキャッシュの当否を数える。
func (m *Metrics) ObserveCache(endpoint egov.Endpoint, hit bool) {
	result := "miss"
	if hit {
		result = "hit"
	}
	m.CacheResults.WithLabelValues(string(endpoint), result).Inc()
}

// EGovFetcher は e-Gov への要求を数える egov.Fetcher のデコレーターである。
type EGovFetcher struct {
	next    egov.Fetcher
	metrics *Metrics
}

var _ egov.Fetcher = new(EGovFetcher)

// NewEGovFetcher は EGovFetcher を作る。
func NewEGovFetcher(next egov.Fetcher, m *Metrics) *EGovFetcher {
	return &EGovFetcher{next: next, metrics: m}
}

// Fetch は next を呼び、要求の数と所要時間を記録する。
func (f *EGovFetcher) Fetch(ctx context.Context, req *egov.Request) (*egov.Response, error) {
	start := time.Now()
	resp, err := f.next.Fetch(ctx, req)
	f.metrics.EGovDuration.WithLabelValues(string(req.Endpoint)).Observe(time.Since(start).Seconds())

	status := "ok"
	var apiErr *egov.APIError
	switch {
	case errors.As(err, &apiErr):
		status = strconv.Itoa(apiErr.StatusCode)
	case err != nil:
		status = "error"
	}
	f.metrics.EGovRequests.WithLabelValues(string(req.Endpoint), status).Inc()

	return resp, err
}
