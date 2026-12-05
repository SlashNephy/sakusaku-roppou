// Package cache は Valkey に e-Gov の応答をキャッシュする。
package cache

import (
	"context"
	"fmt"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/valkeyconn"
)

//go:generate go tool mockgen -source=store.go -destination=mock/store.go -package=mock

// Store はキーと値を TTL 付きで保存する。
type Store interface {
	// Get は値を返す。値がなければ ok を false にする。
	Get(ctx context.Context, key string) (value []byte, ok bool, err error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
}

// ValkeyStore は Valkey を使う Store である。
// Valkey が応答しないときに呼び出し元を待たせないよう、操作ごとに timeout を設ける。
type ValkeyStore struct {
	conn    valkeyconn.Provider
	timeout time.Duration
}

var _ Store = new(ValkeyStore)

// NewValkeyStore は ValkeyStore を作る。
func NewValkeyStore(conn valkeyconn.Provider, timeout time.Duration) *ValkeyStore {
	return &ValkeyStore{conn: conn, timeout: timeout}
}

// Get は値を返す。
func (s *ValkeyStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	client, err := s.conn.Client()
	if err != nil {
		return nil, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	v, err := client.Do(ctx, client.B().Get().Key(key).Build()).AsBytes()
	if valkey.IsValkeyNil(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("failed to get cache from valkey: %w", err)
	}

	return v, true, nil
}

// Set は値を保存する。
func (s *ValkeyStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	client, err := s.conn.Client()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	cmd := client.B().Set().Key(key).Value(valkey.BinaryString(value)).Px(ttl).Build()
	if err := client.Do(ctx, cmd).Error(); err != nil {
		return fmt.Errorf("failed to set cache to valkey: %w", err)
	}

	return nil
}
