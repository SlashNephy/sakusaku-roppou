package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"time"

	"github.com/caarlos0/env/v11"
)

// config は環境変数から読む設定である (設計書 8 章)。
type config struct {
	ListenAddr                   string         `env:"LISTEN_ADDR"        envDefault:":8080"`
	MetricsAddr                  string         `env:"METRICS_ADDR"       envDefault:":9090"`
	ValkeyAddr                   string         `env:"VALKEY_ADDR,required,notEmpty"`
	EGovBaseURL                  string         `env:"EGOV_BASE_URL"      envDefault:"https://laws.e-gov.go.jp/api/2"`
	EGovRateLimit                int            `env:"EGOV_RATE_LIMIT"        envDefault:"5"`
	EGovClientRateLimit          int            `env:"EGOV_CLIENT_RATE_LIMIT" envDefault:"2"`
	EGovClientRateLimitPerMinute int            `env:"EGOV_CLIENT_RATE_LIMIT_PER_MINUTE" envDefault:"20"`
	ExpectedInstances            int            `env:"EXPECTED_INSTANCES" envDefault:"2"`
	ClientRateLimit              int            `env:"CLIENT_RATE_LIMIT"  envDefault:"60"`
	TrustedProxies               []netip.Prefix `env:"TRUSTED_PROXIES"    envSeparator:","`
	MaxOutputChars               int            `env:"MAX_OUTPUT_CHARS"   envDefault:"60000"`
	LogLevel                     slog.Level     `env:"LOG_LEVEL"          envDefault:"info"`
	ToolTimeout                  time.Duration  `env:"TOOL_TIMEOUT"       envDefault:"60s"`
	ShutdownDelay                time.Duration  `env:"SHUTDOWN_DELAY"     envDefault:"5s"`
}

func loadConfig() (*config, error) {
	cfg, err := env.ParseAs[config]()
	if err != nil {
		return nil, fmt.Errorf("failed to load config from environment variables: %w", err)
	}

	errs := []error{}
	for name, v := range map[string]int{
		"EGOV_RATE_LIMIT":                   cfg.EGovRateLimit,
		"EGOV_CLIENT_RATE_LIMIT":            cfg.EGovClientRateLimit,
		"EGOV_CLIENT_RATE_LIMIT_PER_MINUTE": cfg.EGovClientRateLimitPerMinute,
		"EXPECTED_INSTANCES":                cfg.ExpectedInstances,
		"CLIENT_RATE_LIMIT":                 cfg.ClientRateLimit,
		"MAX_OUTPUT_CHARS":                  cfg.MaxOutputChars,
	} {
		if v <= 0 {
			errs = append(errs, fmt.Errorf("%s must be a positive integer: %d", name, v))
		}
	}
	if cfg.ToolTimeout <= 0 {
		errs = append(errs, fmt.Errorf("TOOL_TIMEOUT must be positive: %s", cfg.ToolTimeout))
	}
	if cfg.ShutdownDelay < 0 {
		errs = append(errs, fmt.Errorf("SHUTDOWN_DELAY must not be negative: %s", cfg.ShutdownDelay))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	return &cfg, nil
}
