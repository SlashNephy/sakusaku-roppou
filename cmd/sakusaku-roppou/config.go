package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"

	"github.com/caarlos0/env/v11"
)

// config は環境変数から読む設定である (設計書 8 章)。
type config struct {
	ListenAddr        string         `env:"LISTEN_ADDR"        envDefault:":8080"`
	MetricsAddr       string         `env:"METRICS_ADDR"       envDefault:":9090"`
	ValkeyAddr        string         `env:"VALKEY_ADDR,required,notEmpty"`
	EGovBaseURL       string         `env:"EGOV_BASE_URL"      envDefault:"https://laws.e-gov.go.jp/api/2"`
	EGovRateLimit     int            `env:"EGOV_RATE_LIMIT"    envDefault:"5"`
	ExpectedInstances int            `env:"EXPECTED_INSTANCES" envDefault:"2"`
	ClientRateLimit   int            `env:"CLIENT_RATE_LIMIT"  envDefault:"60"`
	TrustedProxies    []netip.Prefix `env:"TRUSTED_PROXIES"    envSeparator:","`
	MaxOutputChars    int            `env:"MAX_OUTPUT_CHARS"   envDefault:"60000"`
	LogLevel          slog.Level     `env:"LOG_LEVEL"          envDefault:"info"`
}

func loadConfig() (*config, error) {
	cfg, err := env.ParseAs[config]()
	if err != nil {
		return nil, fmt.Errorf("failed to load config from environment variables: %w", err)
	}

	errs := []error{}
	for name, v := range map[string]int{
		"EGOV_RATE_LIMIT":    cfg.EGovRateLimit,
		"EXPECTED_INSTANCES": cfg.ExpectedInstances,
		"CLIENT_RATE_LIMIT":  cfg.ClientRateLimit,
		"MAX_OUTPUT_CHARS":   cfg.MaxOutputChars,
	} {
		if v <= 0 {
			errs = append(errs, fmt.Errorf("%s must be a positive integer: %d", name, v))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	return &cfg, nil
}
