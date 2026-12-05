package web

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain"
)

//go:generate go tool mockgen -source=server.go -destination=mock/server.go -package=mock

// clientIPHeader は、HTTP のミドルウェアが決めたクライアント IP を MCP のミドルウェアへ渡すヘッダーである。
// クライアントが送った同名のヘッダーは、ミドルウェアで消してから設定する。
const clientIPHeader = "X-Sakusaku-Client-Ip"

const instructions = `さくさく六法は、e-Gov 法令 API を使って日本の法令を探し、条文を返すサーバーである。
条文を読むときは、法令名と条番号が分かっていれば get_article を使う。
大きな法令は、get_law_toc で目次を見てから、get_law_text に elm を渡して範囲を絞って取得する。
本文が長いときは分割して返すので、page.next_cursor を get_law_text の cursor に渡して続きを取得する。
出力の attribution は出典である。利用者に条文を示すときは、出典を添える。
法令の解釈や助言は行わない。`

// ClientLimiter はクライアントごとのツール呼び出しの回数を制限する。
type ClientLimiter interface {
	// AllowClient は client のツール呼び出しを許可するかと、拒否したときに再試行までの目安を返す。
	AllowClient(ctx context.Context, client string) (allowed bool, retryAfter time.Duration, err error)
	// Limit は 1 分あたりの上限である。
	Limit() int
}

// Observer はツール呼び出しを記録する。
type Observer interface {
	ObserveToolCall(tool string, failed bool, elapsed time.Duration)
	ObserveClientRateLimited()
}

// Options はサーバーの設定である。
type Options struct {
	Name          string
	Version       string
	Service       LawService
	ClientLimiter ClientLimiter
	// TrustedProxies は X-Forwarded-For を信頼するプロキシの CIDR である。
	TrustedProxies []netip.Prefix
	Observer       Observer
	Logger         *slog.Logger
	MaxRequestBody int64
	// ToolTimeout は 1 回のツール呼び出し全体の期限である。e-Gov への要求の待ちと再試行も含む。
	ToolTimeout time.Duration
	// Ready は要求を受け付けられるかを返す。停止を始めたら false を返し、/readyz を 503 にする。
	Ready func() bool
}

// NewMCPServer は MCP サーバーを作り、ツールを登録する。
func NewMCPServer(opts *Options) (*mcp.Server, error) {
	tocSchema, err := TOCOutputSchema()
	if err != nil {
		return nil, err
	}

	srv := mcp.NewServer(
		&mcp.Implementation{Name: opts.Name, Version: opts.Version},
		&mcp.ServerOptions{Instructions: instructions, Logger: opts.Logger},
	)
	srv.AddReceivingMiddleware(rateLimitMiddleware(opts))

	h := &handlers{service: opts.Service}
	addTool(srv, opts, &mcp.Tool{
		Name:        "search_laws",
		Description: "法令を題名・法令番号・種別で探す。既定では廃止された法令を除く。",
	}, h.searchLaws)
	addTool(srv, opts, &mcp.Tool{
		Name:        "search_law_text",
		Description: "法令の本文を全文検索し、一致した箇所の抜粋を返す。",
	}, h.searchLawText)
	addTool(srv, opts, &mcp.Tool{
		Name:         "get_law_toc",
		Description:  "法令の目次 (編・章・節・款・目) を返す。附則と別表などは、オプションを指定したときだけ並べる。各項目の elm は get_law_text にそのまま渡せる。",
		OutputSchema: tocSchema,
	}, h.getLawTOC)
	addTool(srv, opts, &mcp.Tool{
		Name:        "get_law_text",
		Description: "法令本文の全体、または elm で指定した一部を Markdown で返す。長い本文は分割し、page.next_cursor で続きを取得できる。",
	}, h.getLawText)
	addTool(srv, opts, &mcp.Tool{
		Name:        "get_article",
		Description: "法令名 (または law_id) と条番号で条文を返す。法令が一意に定まらなければ status=ambiguous と候補を返す。本則の条だけを対象にする。",
	}, h.getArticle)
	addTool(srv, opts, &mcp.Tool{
		Name:        "list_revisions",
		Description: "法令の改正履歴を新しい順に返す。law_revision_id は get_law_text の law に渡して、その版の本文を取得できる。",
	}, h.listRevisions)

	return srv, nil
}

// addTool はツールを登録し、呼び出しごとにログとメトリクスを記録する。
// 出力は Out の型から outputSchema を作って structuredContent に載せる。content は SDK が出力の JSON で埋める。
func addTool[In, Out any](srv *mcp.Server, opts *Options, tool *mcp.Tool, fn func(context.Context, *In) (*Out, error)) {
	tool.Annotations = &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(true)}

	mcp.AddTool(srv, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, *Out, error) {
		start := time.Now()
		if opts.ToolTimeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, opts.ToolTimeout)
			defer cancel()
		}
		out, err := fn(ctx, &in)
		elapsed := time.Since(start)

		attrs := []any{slog.String("tool", tool.Name), slog.Duration("duration", elapsed)}
		if err != nil {
			attrs = append(attrs, slog.Any("error", err))
		}
		opts.Observer.ObserveToolCall(tool.Name, err != nil, elapsed)
		opts.Logger.InfoContext(ctx, "tool called", attrs...)

		return nil, out, err
	})
}

// rateLimitMiddleware はクライアント IP ごとにツール呼び出しの回数を制限する。
func rateLimitMiddleware(opts *Options) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != "tools/call" {
				return next(ctx, method, req)
			}
			ip := ""
			if extra := req.GetExtra(); extra != nil && extra.Header != nil {
				ip = extra.Header.Get(clientIPHeader)
			}
			if ip == "" {
				return next(ctx, method, req)
			}

			// e-Gov への要求をクライアントごとに数えられるよう、クライアントを ctx に入れて渡す。
			ctx = domain.WithClient(ctx, ip)
			allowed, retryAfter, err := opts.ClientLimiter.AllowClient(ctx, ip)
			if err != nil {
				// 制限を判定できなければ、呼び出しは通す。
				opts.Logger.WarnContext(ctx, "failed to check client rate limit", slog.Any("error", err))

				return next(ctx, method, req)
			}
			if allowed {
				return next(ctx, method, req)
			}

			opts.Observer.ObserveClientRateLimited()
			seconds := int(math.Ceil(retryAfter.Seconds()))
			res := new(mcp.CallToolResult)
			res.SetError(fmt.Errorf("rate limit exceeded: at most %d tool calls per minute. Retry after %d seconds", opts.ClientLimiter.Limit(), seconds))

			return res, nil
		}
	}
}

// NewHandler は /mcp、/healthz、/readyz の HTTP ハンドラーを作る。
func NewHandler(srv *mcp.Server, opts *Options) *echo.Echo {
	mcpHandler := echo.WrapHandler(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{
		Stateless:           true,
		JSONResponse:        true,
		Logger:              opts.Logger,
		MaxRequestBodyBytes: opts.MaxRequestBody,
		// ロードバランサーなどを経由して公開するので、Host ヘッダーによる localhost の保護は使わない。
		DisableLocalhostProtection: true,
	}))

	e := echo.New()
	e.Logger = opts.Logger
	e.IPExtractor = ipExtractor(opts.TrustedProxies)

	e.Any("/mcp", func(c *echo.Context) error {
		// クライアントが送った同名のヘッダーは消してから、決めたクライアント IP を設定する。
		r := c.Request()
		r.Header.Del(clientIPHeader)
		r.Header.Set(clientIPHeader, c.RealIP())

		return mcpHandler(c)
	})
	e.GET("/healthz", func(c *echo.Context) error {
		return c.NoContent(http.StatusOK)
	})
	// Valkey に接続できなくても縮退して動くので、準備確認は Valkey を見ない。
	// 停止を始めたら 503 を返し、ロードバランサーに新しい要求を送らないよう知らせる。
	e.GET("/readyz", func(c *echo.Context) error {
		if opts.Ready != nil && !opts.Ready() {
			return c.NoContent(http.StatusServiceUnavailable)
		}

		return c.NoContent(http.StatusOK)
	})

	return e
}

// ipExtractor は、直接の接続元が信頼するプロキシなら、X-Forwarded-For を右からたどり、
// 信頼するプロキシでない最初のアドレスをクライアント IP とする。
// echo は既定でループバック、リンクローカル、プライベートのアドレスも信頼するので、それらを外し、設定した CIDR だけを信頼する。
func ipExtractor(trusted []netip.Prefix) echo.IPExtractor {
	options := make([]echo.TrustOption, 0, 3+len(trusted))
	options = append(options, echo.TrustLoopback(false), echo.TrustLinkLocal(false), echo.TrustPrivateNet(false))
	for _, p := range trusted {
		options = append(options, echo.TrustIPRange(&net.IPNet{
			IP:   net.IP(p.Masked().Addr().AsSlice()),
			Mask: net.CIDRMask(p.Bits(), p.Addr().BitLen()),
		}))
	}

	return echo.ExtractIPFromXFFHeader(options...)
}
