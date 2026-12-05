package egov_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
	egovmock "github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov/mock"
)

const civilLawID = "129AC0000000089"

func fetchedAt() time.Time {
	return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
}

func newRepository(t *testing.T) (*egov.Repository, *egovmock.MockFetcher) {
	t.Helper()

	f := egovmock.NewMockFetcher(gomock.NewController(t))

	return egov.NewRepository(egov.NewClient(f)), f
}

func respond(body string) *egov.Response {
	return &egov.Response{Body: []byte(body), FetchedAt: fetchedAt()}
}

// fixture は domain/lawdoc/testdata に保存した e-Gov の /law_data の応答を読む。
func fixture(t *testing.T, name string) *egov.Response {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "..", "domain", "lawdoc", "testdata", name+".json"))
	require.NoError(t, err)

	return &egov.Response{Body: data, FetchedAt: fetchedAt()}
}

func TestRepository_SearchLaws(t *testing.T) {
	t.Parallel()

	t.Run("e-Gov の応答をモデルに変換し、既定では廃止された法令を除くよう求める", func(t *testing.T) {
		t.Parallel()

		repo, f := newRepository(t)
		f.EXPECT().Fetch(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req *egov.Request) (*egov.Response, error) {
			assert.Equal(t, egov.EndpointLaws, req.Endpoint)
			assert.Equal(t, "民法", req.Query.Get("law_title"))
			assert.Equal(t, "None", req.Query.Get("repeal_status"))

			return respond(`{"total_count":11,"count":1,"next_offset":1,"laws":[{
				"law_info":{"law_type":"Act","law_id":"129AC0000000089","law_num":"明治二十九年法律第八十九号","promulgation_date":"1896-04-27"},
				"revision_info":{"law_revision_id":"129AC0000000089_20260624_508AC0000000045","law_title":"民法","law_title_kana":"みんぽう","repeal_status":"None","abbrev":null}}]}`), nil
		})

		res, err := repo.SearchLaws(context.Background(), &domain.SearchLawsQuery{Title: "民法", Limit: 1})
		require.NoError(t, err)

		assert.Equal(t, &domain.SearchLawsResult{
			FetchedAt:  fetchedAt(),
			TotalCount: 11,
			NextOffset: 1,
			Laws: []*domain.LawSummary{{
				ID: civilLawID, Num: "明治二十九年法律第八十九号", Title: "民法", Type: "Act",
				RevisionID:       "129AC0000000089_20260624_508AC0000000045",
				TitleKana:        "みんぽう",
				PromulgationDate: "1896-04-27",
				RepealStatus:     "None",
			}},
		}, res)
	})

	t.Run("0 件のエラー (404001) は空の結果にする", func(t *testing.T) {
		t.Parallel()

		repo, f := newRepository(t)
		f.EXPECT().Fetch(gomock.Any(), gomock.Any()).Return(nil, &egov.APIError{StatusCode: 404, Code: egov.CodeNoResults})

		res, err := repo.SearchLaws(context.Background(), &domain.SearchLawsQuery{Title: "存在しない"})
		require.NoError(t, err)
		assert.Empty(t, res.Laws)
	})
}

func TestRepository_SearchText(t *testing.T) {
	t.Parallel()

	repo, f := newRepository(t)
	f.EXPECT().Fetch(gomock.Any(), gomock.Any()).Return(respond(`{"total_count":38,"next_offset":2,"items":[{
		"law_info":{"law_id":"129AC0000000089"},"revision_info":{"law_title":"民法"},
		"sentences":[{"position":"caption","text":"（<span>不法行為</span>による<span>損害賠償</span>）"}]}]}`), nil)

	res, err := repo.SearchText(context.Background(), &domain.SearchTextQuery{Keyword: "不法行為 損害賠償"})
	require.NoError(t, err)

	require.Len(t, res.Hits, 1)
	assert.Equal(t, "（**不法行為**による**損害賠償**）", res.Hits[0].Excerpt, "一致した語を Markdown の太字にする")
	assert.Equal(t, "caption", res.Hits[0].Position)
	assert.Equal(t, 2, res.NextOffset)
}

func TestRepository_GetDocument(t *testing.T) {
	t.Parallel()

	t.Run("本文の木と法令の情報を返す", func(t *testing.T) {
		t.Parallel()

		repo, f := newRepository(t)
		f.EXPECT().Fetch(gomock.Any(), gomock.Any()).Return(fixture(t, "civil_article_709"), nil)

		doc, err := repo.GetDocument(context.Background(), &domain.DocumentQuery{Law: civilLawID, Elm: "MainProvision-Article_709"})
		require.NoError(t, err)

		assert.Equal(t, "民法", doc.Law.Title)
		assert.Equal(t, "Article", doc.Root.Tag)
		assert.Equal(t, "第七百九条", doc.Root.Child("ArticleTitle").PlainText())
	})

	tests := []struct {
		name string
		err  error
		want error
	}{
		{name: "要素がなければ ErrElementNotFound", err: &egov.APIError{StatusCode: 400, Code: egov.CodeElementNotFound}, want: domain.ErrElementNotFound},
		{name: "法令がなければ ErrLawNotFound", err: &egov.APIError{StatusCode: 404, Code: "404004"}, want: domain.ErrLawNotFound},
		{name: "5xx は ErrUnavailable", err: &egov.APIError{StatusCode: 503}, want: domain.ErrUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo, f := newRepository(t)
			f.EXPECT().Fetch(gomock.Any(), gomock.Any()).Return(nil, tt.err)

			_, err := repo.GetDocument(context.Background(), &domain.DocumentQuery{Law: civilLawID})
			require.ErrorIs(t, err, tt.want)
		})
	}
}

func TestRepository_ListRevisions(t *testing.T) {
	t.Parallel()

	repo, f := newRepository(t)
	f.EXPECT().Fetch(gomock.Any(), gomock.Any()).Return(respond(`{"law_info":{"law_id":"129AC0000000089"},"revisions":[
		{"law_revision_id":"r3","law_title":"民法","current_revision_status":"UnEnforced"},
		{"law_revision_id":"r2","law_title":"民法","current_revision_status":"CurrentEnforced"},
		{"law_revision_id":"r1","law_title":"民法","current_revision_status":"PreviousEnforced"}]}`), nil)

	res, err := repo.ListRevisions(context.Background(), civilLawID)
	require.NoError(t, err)

	assert.Equal(t, "r2", res.Law.RevisionID, "Law には現在施行されている版を入れる")
	require.Len(t, res.Revisions, 3)
	assert.True(t, res.Revisions[1].IsCurrent())
	assert.False(t, res.Revisions[0].IsCurrent())
}
