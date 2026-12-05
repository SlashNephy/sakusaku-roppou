package web_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain"
	"github.com/SlashNephy/sakusaku-roppou/internal/domain/lawdoc"
	"github.com/SlashNephy/sakusaku-roppou/internal/domain/usecase"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
	"github.com/SlashNephy/sakusaku-roppou/internal/web"
	"github.com/SlashNephy/sakusaku-roppou/internal/web/mock"
)

// テストで繰り返し使う値。
const (
	elm709    = "MainProvision-Article_709"
	fetchDate = "2026-12-01"
	argCursor = "cursor"
)

const (
	serverName      = "sakusaku-roppou-test"
	civilLawID      = "129AC0000000089"
	civilRevisionID = civilLawID + "_20260624_508AC0000000045"
	maxChars        = 60000
	asof            = "2026-01-01"
	argArticle      = "article"
	argLaw          = "law"
)

func civilLaw() *domain.Law {
	return &domain.Law{ID: civilLawID, Num: "明治二十九年法律第八十九号", Title: "民法", Type: "Act", RevisionID: civilRevisionID}
}

type testServer struct {
	session *mcp.ClientSession
	service *mock.MockLawService
	limiter *mock.MockClientLimiter
}

// newTestServer は、usecase、流量制限、メトリクスをモックにした MCP サーバーを立て、SDK のクライアントで接続する。
func newTestServer(t *testing.T) *testServer {
	t.Helper()

	ctrl := gomock.NewController(t)
	service := mock.NewMockLawService(ctrl)
	service.EXPECT().MaxChars().Return(maxChars).AnyTimes()
	limiter := mock.NewMockClientLimiter(ctrl)
	limiter.EXPECT().Limit().Return(60).AnyTimes()
	observer := mock.NewMockObserver(ctrl)
	observer.EXPECT().ObserveToolCall(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	observer.EXPECT().ObserveClientRateLimited().AnyTimes()

	opts := &web.Options{
		Name:           serverName,
		Version:        "test",
		Service:        service,
		ClientLimiter:  limiter,
		Observer:       observer,
		Logger:         slog.New(slog.DiscardHandler),
		MaxRequestBody: 1 << 20,
	}
	mcpServer, err := web.NewMCPServer(opts)
	require.NoError(t, err)

	httpServer := httptest.NewServer(web.NewHandler(mcpServer, opts))
	t.Cleanup(httpServer.Close)

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:             httpServer.URL + "/mcp",
		DisableStandaloneSSE: true,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	return &testServer{session: session, service: service, limiter: limiter}
}

// allowAll はクライアントごとの流量制限で、すべての呼び出しを許可する。
func (s *testServer) allowAll() {
	s.limiter.EXPECT().AllowClient(gomock.Any(), gomock.Any()).Return(true, time.Duration(0), nil).AnyTimes()
}

// call はツールを呼び、structuredContent を out に読み込む。エラーの結果なら、その文を返す。
func (s *testServer) call(t *testing.T, name string, args, out any) string {
	t.Helper()

	res, err := s.session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	if res.IsError {
		require.NotEmpty(t, res.Content)
		text, ok := res.Content[0].(*mcp.TextContent)
		require.True(t, ok)

		return text.Text
	}

	data, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, out))

	// content には structuredContent と同じ JSON が入る。
	require.Len(t, res.Content, 1)
	text, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	assert.JSONEq(t, string(data), text.Text)

	return ""
}

// constitutionTOC は testdata の日本国憲法から目次を作る。
func constitutionTOC(t *testing.T) []*lawdoc.TOCNode {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "domain", "lawdoc", "testdata", "constitution.json"))
	require.NoError(t, err)
	resp := new(egov.LawDataResponse)
	require.NoError(t, json.Unmarshal(data, resp))

	return lawdoc.ExtractTOC(resp.LawFullText.Root)
}

func TestTools(t *testing.T) {
	t.Parallel()

	t.Run("すべてのツールが outputSchema を持つ", func(t *testing.T) {
		t.Parallel()

		s := newTestServer(t)
		res, err := s.session.ListTools(t.Context(), nil)
		require.NoError(t, err)

		names := make([]string, 0, len(res.Tools))
		for _, tool := range res.Tools {
			names = append(names, tool.Name)
			assert.NotNil(t, tool.OutputSchema, tool.Name)
			assert.True(t, tool.Annotations.ReadOnlyHint, tool.Name)
		}
		assert.ElementsMatch(t, []string{
			"search_laws", "search_law_text", "get_law_toc", "get_law_text", "get_article", "list_revisions",
		}, names)
	})

	t.Run("get_article は結果を出力に変換し、出典を付ける", func(t *testing.T) {
		t.Parallel()

		s := newTestServer(t)
		s.allowAll()
		s.service.EXPECT().GetArticle(gomock.Any(), &usecase.ArticleParams{Law: "民法", Article: "709条", Asof: asof}).
			Return(&usecase.ArticleResult{
				FetchedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
				Status:    usecase.ArticleFound,
				Law:       civilLaw(),
				Asof:      asof,
				Elm:       elm709,
				Heading:   &usecase.ArticleHeading{Title: "第七百九条", Caption: "（不法行為による損害賠償）"},
				Text:      &usecase.TextResult{Law: civilLaw(), Text: "**第七百九条**", TotalParts: 1},
			}, nil)

		out := new(web.GetArticleOutput)
		require.Empty(t, s.call(t, "get_article", map[string]any{argLaw: "民法", argArticle: "709条", "asof": asof}, out))

		assert.Equal(t, &web.GetArticleOutput{
			Status: "found",
			Law: &web.Law{
				LawID: civilLawID, LawNum: "明治二十九年法律第八十九号", Title: "民法", LawType: "Act", LawRevisionID: civilRevisionID, Asof: asof,
			},
			Elm:     elm709,
			Article: &web.ArticleHeading{Title: "第七百九条", Caption: "（不法行為による損害賠償）"},
			Text:    "**第七百九条**",
			Page:    &web.Page{Part: 1, TotalParts: 1},
			Attribution: &web.Attribution{
				Source:      "e-Gov 法令検索",
				URL:         "https://laws.e-gov.go.jp/law/" + civilLawID,
				RetrievedAt: "2026-12-01T00:00:00Z",
				Notice:      "e-Gov 法令検索のデータをもとに、さくさく六法が整形",
			},
		}, out)
	})

	t.Run("get_article は候補を返すときに、選び方を案内する", func(t *testing.T) {
		t.Parallel()

		s := newTestServer(t)
		s.allowAll()
		s.service.EXPECT().GetArticle(gomock.Any(), gomock.Any()).Return(&usecase.ArticleResult{
			Status:     usecase.ArticleAmbiguous,
			Candidates: []*domain.Law{{ID: "354AC0000000004"}, {ID: "408AC0000000109"}},
		}, nil)

		out := new(web.GetArticleOutput)
		require.Empty(t, s.call(t, "get_article", map[string]any{argLaw: "民事", argArticle: "1"}, out))

		assert.Equal(t, "ambiguous", out.Status)
		assert.Len(t, out.Candidates, 2)
		assert.NotEmpty(t, out.Hint)
		assert.Empty(t, out.Text)
	})

	t.Run("get_law_toc は再帰する目次を outputSchema に沿って返し、オプションを渡す", func(t *testing.T) {
		t.Parallel()

		s := newTestServer(t)
		s.allowAll()
		s.service.EXPECT().GetLawTOC(gomock.Any(), &usecase.TOCParams{Law: "321CONSTITUTION", IncludeSupplProvisions: true}).
			Return(&usecase.TOCResult{Law: civilLaw(), TOC: constitutionTOC(t)}, nil)

		out := new(web.GetLawTOCOutput)
		require.Empty(t, s.call(t, "get_law_toc", map[string]any{argLaw: "321CONSTITUTION", "include_suppl_provisions": true}, out))

		require.Len(t, out.TOC, 11)
		assert.Equal(t, "MainProvision-Chapter_1", out.TOC[0].Elm)
	})

	t.Run("get_law_text は続きの cursor を返し、cursor で次の部分を求める", func(t *testing.T) {
		t.Parallel()

		s := newTestServer(t)
		s.allowAll()
		first := s.service.EXPECT().GetLawText(gomock.Any(), &usecase.TextParams{Law: civilLawID}).
			Return(&usecase.TextResult{Law: civilLaw(), FetchAsof: fetchDate, Text: "前半", Part: 0, TotalParts: 2}, nil)
		// 続きは最初と同じ法令の指定と時点で取得し、法令履歴 ID で版を固定して、2 番目の部分を求める。
		s.service.EXPECT().GetLawText(gomock.Any(), &usecase.TextParams{
			Law: civilLawID, FetchAsof: fetchDate, PinRevisionID: civilRevisionID, Part: 1,
		}).
			Return(&usecase.TextResult{Law: civilLaw(), Text: "後半", Part: 1, TotalParts: 2}, nil).After(first)

		out := new(web.GetLawTextOutput)
		require.Empty(t, s.call(t, "get_law_text", map[string]any{argLaw: civilLawID}, out))
		assert.Equal(t, 1, out.Page.Part)
		require.NotEmpty(t, out.Page.NextCursor)
		assert.NotEmpty(t, out.Hint)

		next := new(web.GetLawTextOutput)
		require.Empty(t, s.call(t, "get_law_text", map[string]any{argCursor: out.Page.NextCursor}, next))
		assert.Equal(t, "後半", next.Text)
		assert.Equal(t, 2, next.Page.Part)
		assert.Empty(t, next.Page.NextCursor)
		assert.Empty(t, next.Hint)
	})

	t.Run("get_article の続きは、本文の取得に使った法令の指定で求める", func(t *testing.T) {
		t.Parallel()

		const lawNum = "明治二十九年法律第八十九号"
		s := newTestServer(t)
		s.allowAll()
		s.service.EXPECT().GetArticle(gomock.Any(), gomock.Any()).Return(&usecase.ArticleResult{
			Status: usecase.ArticleFound,
			Law:    civilLaw(),
			LawRef: lawNum,
			Elm:    elm709,
			Text:   &usecase.TextResult{Law: civilLaw(), Elm: elm709, FetchAsof: fetchDate, Text: "前半", TotalParts: 2},
		}, nil)
		// 最初の取得と同じ法令の指定 (法令番号) と時点で求め、キャッシュに当てる。
		s.service.EXPECT().GetLawText(gomock.Any(), &usecase.TextParams{
			Law: lawNum, Elm: elm709, FetchAsof: fetchDate, PinRevisionID: civilRevisionID, Part: 1,
		}).Return(&usecase.TextResult{Law: civilLaw(), Text: "後半", Part: 1, TotalParts: 2}, nil)

		out := new(web.GetArticleOutput)
		require.Empty(t, s.call(t, "get_article", map[string]any{argLaw: lawNum, argArticle: "709"}, out))
		next := new(web.GetLawTextOutput)
		require.Empty(t, s.call(t, "get_law_text", map[string]any{argCursor: out.Page.NextCursor}, next))
		assert.Equal(t, "後半", next.Text)
	})

	t.Run("get_law_text は読めない cursor をエラーにする", func(t *testing.T) {
		t.Parallel()

		s := newTestServer(t)
		s.allowAll()
		assert.Equal(t, "invalid cursor", s.call(t, "get_law_text", map[string]any{argCursor: "broken"}, nil))
	})

	t.Run("usecase のエラーはツールエラーとして文を返す", func(t *testing.T) {
		t.Parallel()

		s := newTestServer(t)
		s.allowAll()
		s.service.EXPECT().SearchLawText(gomock.Any(), gomock.Any()).Return(nil, usecase.ErrInvalidInput)

		assert.Equal(t, "invalid input", s.call(t, "search_law_text", map[string]any{"keyword": "不法行為"}, nil))
	})

	t.Run("クライアントごとの上限を超えたツール呼び出しはエラーにし、usecase を呼ばない", func(t *testing.T) {
		t.Parallel()

		s := newTestServer(t)
		s.limiter.EXPECT().AllowClient(gomock.Any(), "127.0.0.1").Return(false, 34*time.Second, nil)

		msg := s.call(t, "get_article", map[string]any{argLaw: civilLawID, argArticle: "709"}, nil)
		assert.Equal(t, "rate limit exceeded: at most 60 tool calls per minute. Retry after 34 seconds", msg)
	})
}

// TestHandler_ClientIP は、信頼するプロキシからの要求だけ X-Forwarded-For でクライアント IP を決めることを確かめる。
func TestHandler_ClientIP(t *testing.T) {
	t.Parallel()

	const (
		client = "198.51.100.1"
		proxy  = "10.0.0.2:1234"
	)

	tests := []struct {
		name       string
		remoteAddr string
		xff        []string
		want       string
	}{
		{name: "信頼しない接続元は、X-Forwarded-For を無視する", remoteAddr: "203.0.113.5:1234", xff: []string{client}, want: "203.0.113.5"},
		{name: "信頼するプロキシからなら、X-Forwarded-For の右端を使う", remoteAddr: proxy, xff: []string{client}, want: client},
		{name: "右から信頼するプロキシを飛ばす", remoteAddr: proxy, xff: []string{client + ", 10.0.0.3"}, want: client},
		{name: "クライアントが偽った左側の値は使わない", remoteAddr: proxy, xff: []string{"1.2.3.4, " + client}, want: client},
		{name: "X-Forwarded-For がなければ接続元を使う", remoteAddr: proxy, want: "10.0.0.2"},
		{name: "設定していないプライベートアドレスは信頼しない", remoteAddr: "192.168.0.2:1234", xff: []string{client}, want: "192.168.0.2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			limiter := mock.NewMockClientLimiter(ctrl)
			limiter.EXPECT().Limit().Return(60).AnyTimes()
			// クライアント IP を確かめるため、制限で拒否してツールの処理を呼ばせない。
			limiter.EXPECT().AllowClient(gomock.Any(), tt.want).Return(false, time.Second, nil)
			observer := mock.NewMockObserver(ctrl)
			observer.EXPECT().ObserveClientRateLimited()

			opts := &web.Options{
				Name:           serverName,
				Version:        "v0.0.0",
				Service:        mock.NewMockLawService(ctrl),
				ClientLimiter:  limiter,
				TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
				Observer:       observer,
				Logger:         slog.New(slog.DiscardHandler),
				MaxRequestBody: 1 << 20,
			}
			mcpServer, err := web.NewMCPServer(opts)
			require.NoError(t, err)

			body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_article","arguments":{"law":"民法","article":"1"}}}`
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(body))
			req.RemoteAddr = tt.remoteAddr
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			// クライアントが送った内部用のヘッダーは使わない。
			req.Header.Set("X-Sakusaku-Client-Ip", "9.9.9.9")
			for _, v := range tt.xff {
				req.Header.Add("X-Forwarded-For", v)
			}
			rec := httptest.NewRecorder()
			web.NewHandler(mcpServer, opts).ServeHTTP(rec, req)

			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Contains(t, rec.Body.String(), "rate limit exceeded")
		})
	}
}

func TestHandler_Readyz(t *testing.T) {
	t.Parallel()

	for _, ready := range []bool{true, false} {
		ctrl := gomock.NewController(t)
		opts := &web.Options{
			Name:           serverName,
			Version:        "v0.0.0",
			Service:        mock.NewMockLawService(ctrl),
			ClientLimiter:  mock.NewMockClientLimiter(ctrl),
			Observer:       mock.NewMockObserver(ctrl),
			Logger:         slog.New(slog.DiscardHandler),
			MaxRequestBody: 1 << 20,
			Ready:          func() bool { return ready },
		}
		mcpServer, err := web.NewMCPServer(opts)
		require.NoError(t, err)

		rec := httptest.NewRecorder()
		web.NewHandler(mcpServer, opts).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil))

		want := http.StatusOK
		if !ready {
			// 停止を始めたら 503 を返し、ロードバランサーに新しい要求を送らないよう知らせる。
			want = http.StatusServiceUnavailable
		}
		assert.Equal(t, want, rec.Code)
	}
}
