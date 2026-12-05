package domain

import "context"

type clientContextKey struct{}

// WithClient は、要求を送ったクライアントを ctx に入れる。
// データ源への要求をクライアントごとに数えるために、web から infrastructure へ渡す。
func WithClient(ctx context.Context, client string) context.Context {
	return context.WithValue(ctx, clientContextKey{}, client)
}

// ClientFromContext は、ctx に入れたクライアントを返す。入っていなければ ok を false にする。
func ClientFromContext(ctx context.Context) (string, bool) {
	client, ok := ctx.Value(clientContextKey{}).(string)

	return client, ok && client != ""
}
