// Command sakusaku-roppou は、e-Gov 法令 API を使って法令の情報を返す MCP サーバーである。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/valkey-io/valkey-go"
	"golang.org/x/sync/errgroup"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain/usecase"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/cache"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/metrics"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/ratelimit"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/valkeyconn"
	"github.com/SlashNephy/sakusaku-roppou/internal/web"
)

const (
	serverName        = "sakusaku-roppou"
	repositoryURL     = "https://github.com/SlashNephy/sakusaku-roppou"
	egovTimeout       = 30 * time.Second
	egovMaxBody       = 32 << 20
	egovMaxRetries    = 2
	egovBackoff       = 500 * time.Millisecond
	egovMaxWait       = 5 * time.Second
	maxRequestBody    = 1 << 20
	shutdownGrace     = 10 * time.Second
	readHeaderTimeout = 10 * time.Second
	// valkeyTimeout は Valkey の 1 回の操作を待つ上限である。超えたら Valkey なしで処理を続ける。
	valkeyTimeout = 500 * time.Millisecond
	// valkeyReconnectInterval は、起動時に Valkey へ接続できなかったときに接続を試み直す間隔である。
	valkeyReconnectInterval = 10 * time.Second
)

func main() {
	if err := run(); err != nil {
		slog.ErrorContext(context.Background(), "server exited with error", slog.Any("error", err))
		os.Exit(1)
	}
}

// version はビルド時に -ldflags "-X main.version=..." で埋め込むバージョンである。
// コンテナのビルドでは .git がなく、Go がバージョンを読めないので、ビルドの引数で渡す。
var version = ""

func appVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}

	return "(devel)"
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	m := metrics.New()
	ready := new(atomic.Bool)
	ready.Store(true)
	ver := appVersion()

	// Valkey に接続できなければ、キャッシュなしで、流量制限はインスタンス内で数えて動く (設計書 7 章)。
	// 起動時に接続できなくても、接続できるまで試み続ける。
	vk := valkeyconn.Connect(ctx, valkey.ClientOption{
		InitAddress:      []string{cfg.ValkeyAddr},
		DisableCache:     true,
		ConnWriteTimeout: 2 * time.Second,
	}, valkeyReconnectInterval, logger)
	defer vk.Close()
	store := cache.NewValkeyStore(vk, valkeyTimeout)
	sharedLimiter := ratelimit.NewValkeyLimiter(vk, valkeyTimeout)

	var fetcher egov.Fetcher = egov.NewHTTPFetcher(&egov.HTTPFetcherOptions{
		BaseURL:     cfg.EGovBaseURL,
		UserAgent:   fmt.Sprintf("%s/%s (+%s)", serverName, ver, repositoryURL),
		Timeout:     egovTimeout,
		MaxBodySize: egovMaxBody,
	})
	// 内側から、メトリクス、e-Gov 全体の流量制限、再試行、キャッシュの順に包む。
	// 再試行の 1 回ごとに流量制限とメトリクスを通し、キャッシュに当たれば e-Gov を呼ばない。
	fetcher = metrics.NewEGovFetcher(fetcher, m)
	upstreamLimiter := ratelimit.NewFallbackLimiter(sharedLimiter, ratelimit.NewMemoryLimiter(ratelimit.DefaultMemoryCapacity), cfg.ExpectedInstances, logger)
	fetcher = ratelimit.NewFetcher(fetcher, upstreamLimiter, &ratelimit.FetcherOptions{
		Limit:                cfg.EGovRateLimit,
		ClientLimit:          cfg.EGovClientRateLimit,
		ClientLimitPerMinute: cfg.EGovClientRateLimitPerMinute,
		MaxWait:              egovMaxWait,
		Observer:             m.ObserveEGovRateLimited,
	})
	fetcher = egov.NewRetryFetcher(fetcher, egovMaxRetries, egovBackoff)
	fetcher, err = cache.NewFetcher(fetcher, store, cache.DefaultTTLs(), logger, m.ObserveCache)
	if err != nil {
		return err
	}

	repo := egov.NewRepository(egov.NewClient(fetcher))
	clientLimiter := ratelimit.NewFallbackLimiter(sharedLimiter, ratelimit.NewMemoryLimiter(ratelimit.DefaultMemoryCapacity), 1, logger)
	opts := &web.Options{
		Name:           serverName,
		Version:        ver,
		Service:        usecase.NewService(repo, cfg.MaxOutputChars),
		ClientLimiter:  ratelimit.NewClientLimiter(clientLimiter, cfg.ClientRateLimit),
		TrustedProxies: cfg.TrustedProxies,
		Observer:       m,
		Logger:         logger,
		MaxRequestBody: maxRequestBody,
		ToolTimeout:    cfg.ToolTimeout,
		Ready:          ready.Load,
	}
	mcpServer, err := web.NewMCPServer(opts)
	if err != nil {
		return err
	}
	metricsHandler := echo.New()
	metricsHandler.Logger = logger
	metricsHandler.GET("/metrics", echo.WrapHandler(promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{})))

	// SIGTERM を受けたら、まず /readyz を 503 にしてロードバランサーから外れるのを待ち、それから停止を始める。
	serveCtx, stopServing := context.WithCancel(context.WithoutCancel(ctx))
	defer stopServing()
	go func() {
		<-ctx.Done()
		ready.Store(false)
		logger.InfoContext(serveCtx, "shutting down: stopped accepting new requests", slog.Duration("delay", cfg.ShutdownDelay))
		time.Sleep(cfg.ShutdownDelay)
		stopServing()
	}()

	g, gctx := errgroup.WithContext(serveCtx)
	for addr, handler := range map[string]http.Handler{
		cfg.ListenAddr:  web.NewHandler(mcpServer, opts),
		cfg.MetricsAddr: metricsHandler,
	} {
		g.Go(func() error {
			sc := echo.StartConfig{
				Address:         addr,
				HideBanner:      true,
				HidePort:        true,
				GracefulTimeout: shutdownGrace,
				BeforeServeFunc: func(s *http.Server) error {
					s.ReadHeaderTimeout = readHeaderTimeout
					logger.InfoContext(gctx, "listening", slog.String("addr", addr))

					return nil
				},
			}
			if err := sc.Start(gctx, handler); err != nil && !errors.Is(err, http.ErrServerClosed) {
				return fmt.Errorf("failed to serve on %s: %w", addr, err)
			}

			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return fmt.Errorf("server stopped: %w", err)
	}

	return nil
}
