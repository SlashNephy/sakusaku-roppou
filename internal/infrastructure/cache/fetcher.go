package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/klauspost/compress/zstd"
	"golang.org/x/sync/singleflight"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
)

// KeyPrefix はキャッシュのキーの接頭辞である。形式を変えたら版を上げる。
const KeyPrefix = "sakusaku:v1:"

// TTLs は対象ごとの TTL である。
type TTLs struct {
	// LawDataRevision は law_revision_id を指定した /law_data の TTL である。内容が変わらないので長くする。
	LawDataRevision time.Duration
	// LawData はそれ以外の /law_data の TTL である。
	LawData time.Duration
	// Search は /laws、/keyword、/law_revisions の TTL である。
	Search time.Duration
	// ClientError は e-Gov が 4xx を返した結果の TTL である。
	ClientError time.Duration
}

// DefaultTTLs は設計書 7.1 節の TTL を返す。
func DefaultTTLs() TTLs {
	return TTLs{
		LawDataRevision: 7 * 24 * time.Hour,
		LawData:         24 * time.Hour,
		Search:          time.Hour,
		ClientError:     10 * time.Minute,
	}
}

// Observer はキャッシュの当否を受け取る。メトリクスに使う。
type Observer func(endpoint egov.Endpoint, hit bool)

// Fetcher は e-Gov の応答をキャッシュする egov.Fetcher のデコレーターである。
// Valkey に接続できないときは、キャッシュを使わずに next を呼ぶ。
type Fetcher struct {
	next     egov.Fetcher
	store    Store
	ttls     TTLs
	logger   *slog.Logger
	observer Observer
	group    singleflight.Group
	encoder  *zstd.Encoder
	decoder  *zstd.Decoder
}

var _ egov.Fetcher = new(Fetcher)

// NewFetcher は Fetcher を作る。store が nil なら、キャッシュせずに next を呼ぶ。
func NewFetcher(next egov.Fetcher, store Store, ttls TTLs, logger *slog.Logger, observer Observer) (*Fetcher, error) {
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create zstd encoder: %w", err)
	}
	decoder, err := zstd.NewReader(nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create zstd decoder: %w", err)
	}
	if observer == nil {
		observer = func(egov.Endpoint, bool) {}
	}

	return &Fetcher{
		next:     next,
		store:    store,
		ttls:     ttls,
		logger:   logger,
		observer: observer,
		encoder:  encoder,
		decoder:  decoder,
	}, nil
}

// entry はキャッシュに保存する値である。成功した応答か、4xx のエラーのどちらかを持つ。
type entry struct {
	Response *egov.Response `json:"response,omitempty"`
	Err      *egov.APIError `json:"err,omitempty"`
}

// Fetch はキャッシュがあればそれを返し、なければ next を呼んで結果を保存する。
// インスタンス内では、同じキーへの同時の問い合わせを 1 回にまとめる。
func (f *Fetcher) Fetch(ctx context.Context, req *egov.Request) (*egov.Response, error) {
	if f.store == nil {
		return f.next.Fetch(ctx, req)
	}

	key := Key(req)
	if e, ok := f.load(ctx, key); ok {
		f.observer(req.Endpoint, true)

		return e.result()
	}
	f.observer(req.Endpoint, false)

	// 同じキーへの要求は 1 回にまとめる。まとめた要求は、呼び出し元の 1 つが取り消されたり期限を過ぎたりしても
	// 止めずに、ほかの呼び出し元への結果とキャッシュを作る。その代わり、呼び出し元は自分の期限が来たら待つのをやめて戻る。
	ch := f.group.DoChan(key, func() (any, error) {
		resp, err := f.next.Fetch(context.WithoutCancel(ctx), req)
		var apiErr *egov.APIError
		switch {
		case err == nil:
			f.save(ctx, key, &entry{Response: resp}, f.ttl(req))
		case errors.As(err, &apiErr) && cacheableClientError(apiErr):
			f.save(ctx, key, &entry{Err: apiErr}, f.ttls.ClientError)
		}

		return resp, err
	})

	var res singleflight.Result
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res = <-ch:
	}
	if res.Err != nil {
		return nil, res.Err
	}

	resp, ok := res.Val.(*egov.Response)
	if !ok {
		return nil, errors.New("unexpected singleflight result")
	}

	return resp, nil
}

// cacheableClientError は 4xx のうち、時間を置いても結果が変わらないものかを返す。
// 408 (Request Timeout) と 429 (Too Many Requests) は、時間を置けば通りうるのでキャッシュしない。
// e-Gov がこれらを返すかは確かめていないが、返したときに 10 分間固定しないようにする。
func cacheableClientError(e *egov.APIError) bool {
	return e.IsClientError() && e.StatusCode != http.StatusRequestTimeout && e.StatusCode != http.StatusTooManyRequests
}

func (e *entry) result() (*egov.Response, error) {
	if e.Err != nil {
		return nil, e.Err
	}
	if e.Response == nil {
		return nil, errors.New("empty cache entry")
	}

	return e.Response, nil
}

func (f *Fetcher) load(ctx context.Context, key string) (*entry, bool) {
	compressed, ok, err := f.store.Get(ctx, key)
	if err != nil {
		f.logger.WarnContext(ctx, "cache is unavailable, fetching without cache", slog.Any("error", err))

		return nil, false
	}
	if !ok {
		return nil, false
	}

	raw, err := f.decoder.DecodeAll(compressed, nil)
	if err != nil {
		f.logger.WarnContext(ctx, "failed to decompress cache entry", slog.String("key", key), slog.Any("error", err))

		return nil, false
	}
	e := new(entry)
	if err := json.Unmarshal(raw, e); err != nil {
		f.logger.WarnContext(ctx, "failed to decode cache entry", slog.String("key", key), slog.Any("error", err))

		return nil, false
	}

	return e, true
}

func (f *Fetcher) save(ctx context.Context, key string, e *entry, ttl time.Duration) {
	raw, err := json.Marshal(e)
	if err != nil {
		f.logger.WarnContext(ctx, "failed to encode cache entry", slog.Any("error", err))

		return
	}
	compressed := f.encoder.EncodeAll(raw, nil)
	if err := f.store.Set(context.WithoutCancel(ctx), key, compressed, ttl); err != nil {
		f.logger.WarnContext(ctx, "cache is unavailable, skipped saving", slog.Any("error", err))
	}
}

func (f *Fetcher) ttl(req *egov.Request) time.Duration {
	if req.Endpoint != egov.EndpointLawData {
		return f.ttls.Search
	}
	if domain.IsRevisionID(req.PathParam) {
		return f.ttls.LawDataRevision
	}

	return f.ttls.LawData
}

// Key は要求からキャッシュのキーを作る。引数の順番に左右されないよう、クエリは並べ替えて符号化する。
func Key(req *egov.Request) string {
	h := sha256.New()
	h.Write([]byte(req.PathParam))
	h.Write([]byte{0})
	// url.Values.Encode はキーで並べ替える。
	h.Write([]byte(req.Query.Encode()))

	return KeyPrefix + string(req.Endpoint) + ":" + hex.EncodeToString(h.Sum(nil))
}
