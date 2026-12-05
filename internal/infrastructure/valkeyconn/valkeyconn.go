// Package valkeyconn は Valkey への接続を保持し、起動時に接続できなくても後から接続し直す。
package valkeyconn

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/valkey-io/valkey-go"
)

// ErrNotConnected は Valkey にまだ接続できていないことを示す。
var ErrNotConnected = errors.New("valkey is not connected")

// Provider は Valkey のクライアントを返す。接続できていなければ ErrNotConnected を返す。
type Provider interface {
	Client() (valkey.Client, error)
}

// Conn は Valkey への接続である。接続できるまで、一定の間隔で接続を試み続ける。
// 接続したあとの切断と再接続は、valkey-go のクライアントが扱う。
type Conn struct {
	client atomic.Pointer[valkey.Client]
}

var _ Provider = new(Conn)

// Connect は Valkey に接続する。接続できなければ、ctx が終わるまで interval ごとに接続を試みる。
// 接続できたかどうかに関わらず、すぐに返る。
func Connect(ctx context.Context, opt valkey.ClientOption, interval time.Duration, logger *slog.Logger) *Conn {
	c := new(Conn)
	if c.tryConnect(ctx, opt, logger) {
		return c
	}

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if c.tryConnect(ctx, opt, logger) {
					return
				}
			}
		}
	}()

	return c
}

// Client は Valkey のクライアントを返す。
func (c *Conn) Client() (valkey.Client, error) {
	client := c.client.Load()
	if client == nil {
		return nil, ErrNotConnected
	}

	return *client, nil
}

// Close は接続を閉じる。
func (c *Conn) Close() {
	if client := c.client.Load(); client != nil {
		(*client).Close()
	}
}

func (c *Conn) tryConnect(ctx context.Context, opt valkey.ClientOption, logger *slog.Logger) bool {
	client, err := valkey.NewClient(opt)
	if err != nil {
		logger.WarnContext(ctx, "valkey is unavailable, running without shared cache and rate limiter until it connects", slog.Any("error", err))

		return false
	}
	c.client.Store(&client)
	logger.InfoContext(ctx, "connected to valkey")

	return true
}
