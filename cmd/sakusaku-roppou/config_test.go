package main

import (
	"log/slog"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLoadConfig は環境変数を書き換えるので、並列には動かさない。
const (
	envValkeyAddr     = "VALKEY_ADDR"
	envTrustedProxies = "TRUSTED_PROXIES"
	envEGovRateLimit  = "EGOV_RATE_LIMIT"
)

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    *config
		wantErr string
	}{
		{
			name: "既定値を使い、CIDR の一覧とログの出力レベルを読む",
			env: map[string]string{
				envValkeyAddr:     "valkey:6379",
				envTrustedProxies: "10.0.0.0/8,fd00::/8",
				"LOG_LEVEL":       "debug",
			},
			want: &config{
				ListenAddr:                   ":8080",
				MetricsAddr:                  ":9090",
				ValkeyAddr:                   "valkey:6379",
				EGovBaseURL:                  "https://laws.e-gov.go.jp/api/2",
				EGovRateLimit:                5,
				EGovClientRateLimit:          2,
				EGovClientRateLimitPerMinute: 20,
				ExpectedInstances:            2,
				ClientRateLimit:              60,
				TrustedProxies:               []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/8")},
				MaxOutputChars:               60000,
				LogLevel:                     slog.LevelDebug,
				ToolTimeout:                  time.Minute,
				ShutdownDelay:                5 * time.Second,
			},
		},
		{name: "VALKEY_ADDR は必須", env: map[string]string{}, wantErr: envValkeyAddr},
		{name: "読めない CIDR はエラー", env: map[string]string{envValkeyAddr: "v:6379", envTrustedProxies: "10.0.0.0"}, wantErr: "10.0.0.0"},
		{name: "上限は正の数に限る", env: map[string]string{envValkeyAddr: "v:6379", envEGovRateLimit: "0"}, wantErr: envEGovRateLimit},
	}

	keys := []string{
		"LISTEN_ADDR", "METRICS_ADDR", envValkeyAddr, "EGOV_BASE_URL", envEGovRateLimit, "EXPECTED_INSTANCES",
		"CLIENT_RATE_LIMIT", envTrustedProxies, "MAX_OUTPUT_CHARS", "LOG_LEVEL", "EGOV_CLIENT_RATE_LIMIT", "EGOV_CLIENT_RATE_LIMIT_PER_MINUTE", "TOOL_TIMEOUT", "SHUTDOWN_DELAY",
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, k := range keys {
				t.Setenv(k, tt.env[k])
			}

			got, err := loadConfig()
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
