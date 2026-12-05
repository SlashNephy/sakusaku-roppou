package usecase_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain"
	"github.com/SlashNephy/sakusaku-roppou/internal/domain/lawdoc"
	"github.com/SlashNephy/sakusaku-roppou/internal/domain/mock"
	"github.com/SlashNephy/sakusaku-roppou/internal/domain/usecase"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
)

const civilLawID = "129AC0000000089"

func civilLaw() *domain.Law {
	return &domain.Law{ID: civilLawID, Title: "民法", RevisionID: civilLawID + "_20260624_508AC0000000045"}
}

// document は lawdoc/testdata に保存した e-Gov の応答から、本文を読む。
func document(t *testing.T, name string, law *domain.Law) *domain.Document {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "lawdoc", "testdata", name+".json"))
	require.NoError(t, err)
	resp := new(egov.LawDataResponse)
	require.NoError(t, json.Unmarshal(data, resp))

	return &domain.Document{Law: law, Root: resp.LawFullText.Root}
}

func summary(id, title string) *domain.LawSummary {
	return &domain.LawSummary{ID: id, Title: title}
}

func newService(t *testing.T, maxChars int) (*usecase.Service, *mock.MockLawRepository) {
	t.Helper()

	repo := mock.NewMockLawRepository(gomock.NewController(t))

	return usecase.NewService(repo, maxChars), repo
}

func TestService_GetArticle_ResolveTitle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		laws       []*domain.LawSummary
		wantStatus usecase.ArticleStatus
		// wantLawID は本文を取得する法令である。空なら本文を取得しない。
		wantLawID      string
		wantCandidates int
	}{
		{
			name:       "題名が完全に一致する法令が 1 件なら、それを採る",
			laws:       []*domain.LawSummary{summary(civilLawID, "民法"), summary("131AC0000000011", "民法施行法")},
			wantStatus: usecase.ArticleFound,
			wantLawID:  civilLawID,
		},
		{
			name:       "完全一致がなく、部分一致が 1 件なら、それを採る",
			laws:       []*domain.LawSummary{summary(civilLawID, "民法")},
			wantStatus: usecase.ArticleFound,
			wantLawID:  civilLawID,
		},
		{
			name:           "完全一致がなく、部分一致が複数なら、黙って選ばずに候補を返す",
			laws:           []*domain.LawSummary{summary("354AC0000000004", "民事執行法"), summary("408AC0000000109", "民事訴訟法")},
			wantStatus:     usecase.ArticleAmbiguous,
			wantCandidates: 2,
		},
		{
			name:       "1 件もなければ law_not_found",
			laws:       []*domain.LawSummary{},
			wantStatus: usecase.ArticleLawNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, repo := newService(t, 60000)
			title := "民法"
			if tt.wantStatus == usecase.ArticleAmbiguous {
				title = "民事"
			}
			repo.EXPECT().SearchLaws(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, q *domain.SearchLawsQuery) (*domain.SearchLawsResult, error) {
					assert.Equal(t, title, q.Title)
					assert.False(t, q.IncludeRepealed, "廃止された法令は候補にしない")

					return &domain.SearchLawsResult{Laws: tt.laws}, nil
				})
			if tt.wantLawID != "" {
				repo.EXPECT().GetDocument(gomock.Any(), &domain.DocumentQuery{Law: tt.wantLawID, Elm: "MainProvision-Article_709"}).
					Return(document(t, "civil_article_709", civilLaw()), nil)
			}

			res, err := s.GetArticle(context.Background(), &usecase.ArticleParams{Law: title, Article: "第七百九条"})
			require.NoError(t, err)

			assert.Equal(t, tt.wantStatus, res.Status)
			assert.Len(t, res.Candidates, tt.wantCandidates)
			if tt.wantStatus == usecase.ArticleFound {
				assert.Equal(t, &usecase.ArticleHeading{Title: "第七百九条", Caption: "（不法行為による損害賠償）"}, res.Heading)
				assert.Contains(t, res.Text.Text, "故意又は過失によって")
			}
		})
	}
}

func TestService_GetArticle(t *testing.T) {
	t.Parallel()

	t.Run("law_id なら題名で探さず、項と号を elm に組み立てる", func(t *testing.T) {
		t.Parallel()

		s, repo := newService(t, 60000)
		repo.EXPECT().GetDocument(gomock.Any(), &domain.DocumentQuery{Law: civilLawID, Elm: "MainProvision-Article_398_2-Paragraph_2-Item_1"}).
			Return(document(t, "civil_article_13_items", civilLaw()), nil)

		res, err := s.GetArticle(context.Background(), &usecase.ArticleParams{Law: civilLawID, Article: "398条の2", Paragraph: 2, Item: 1})
		require.NoError(t, err)
		assert.Equal(t, usecase.ArticleFound, res.Status)
	})

	t.Run("条がなければ not_found とし、法令を示す", func(t *testing.T) {
		t.Parallel()

		s, repo := newService(t, 60000)
		repo.EXPECT().GetDocument(gomock.Any(), gomock.Any()).Return(nil, domain.ErrElementNotFound)
		repo.EXPECT().ListRevisions(gomock.Any(), civilLawID).Return(&domain.RevisionsResult{Law: civilLaw()}, nil)

		res, err := s.GetArticle(context.Background(), &usecase.ArticleParams{Law: civilLawID, Article: "9999"})
		require.NoError(t, err)
		assert.Equal(t, usecase.ArticleNotFound, res.Status)
		assert.Equal(t, civilLaw(), res.Law)
	})
}

func TestService_ValidateInput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		params *usecase.ArticleParams
	}{
		{name: "asof が 2017-04-01 より前", params: &usecase.ArticleParams{Law: civilLawID, Article: "709", Asof: "2017-03-31"}},
		{name: "asof の形式が違う", params: &usecase.ArticleParams{Law: civilLawID, Article: "709", Asof: "2017/04/01"}},
		{name: "条番号として読めない", params: &usecase.ArticleParams{Law: civilLawID, Article: "総則"}},
		{name: "号だけを指定した", params: &usecase.ArticleParams{Law: civilLawID, Article: "709", Item: 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// データ源を呼ぶ前に検査するので、リポジトリのモックには何も期待しない。
			s, _ := newService(t, 60000)
			_, err := s.GetArticle(context.Background(), tt.params)
			require.ErrorIs(t, err, usecase.ErrInvalidInput)
		})
	}
}

func TestService_GetLawTOC(t *testing.T) {
	t.Parallel()

	law := new(egov.FullText)
	require.NoError(t, json.Unmarshal([]byte(`{"tag":"Law","attr":{},"children":[{"tag":"LawBody","attr":{},"children":[
		{"tag":"MainProvision","attr":{},"children":[{"tag":"Article","attr":{"Num":"1"},"children":[{"tag":"ArticleTitle","attr":{},"children":["第一条"]}]}]},
		{"tag":"SupplProvision","attr":{},"children":[{"tag":"SupplProvisionLabel","attr":{},"children":["附　則"]}]},
		{"tag":"AppdxTable","attr":{},"children":[{"tag":"AppdxTableTitle","attr":{},"children":["別表第一"]}]}]}]}`), law))

	tests := []struct {
		name                   string
		includeSupplProvisions bool
		includeAppendices      bool
		wantKinds              []string
	}{
		{name: "既定では附則と別表を並べない", wantKinds: []string{lawdoc.KindArticle}},
		{name: "附則だけを含める", includeSupplProvisions: true, wantKinds: []string{lawdoc.KindArticle, lawdoc.KindSupplProvision}},
		{name: "別表だけを含める", includeAppendices: true, wantKinds: []string{lawdoc.KindArticle, "appdx_table"}},
		{name: "両方を含める", includeSupplProvisions: true, includeAppendices: true, wantKinds: []string{lawdoc.KindArticle, lawdoc.KindSupplProvision, "appdx_table"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, repo := newService(t, 60000)
			// 附則の elm の順番が get_law_text と一致するよう、改正附則を省かずに取得する。
			repo.EXPECT().GetDocument(gomock.Any(), &domain.DocumentQuery{Law: civilLawID}).
				Return(&domain.Document{Law: civilLaw(), Root: law.Root}, nil)

			res, err := s.GetLawTOC(context.Background(), &usecase.TOCParams{
				Law:                    civilLawID,
				IncludeSupplProvisions: tt.includeSupplProvisions,
				IncludeAppendices:      tt.includeAppendices,
			})
			require.NoError(t, err)

			kinds := make([]string, 0, len(res.TOC))
			for _, n := range res.TOC {
				kinds = append(kinds, n.Kind)
			}
			assert.Equal(t, tt.wantKinds, kinds)
		})
	}
}

func TestService_GetLawText(t *testing.T) {
	t.Parallel()

	t.Run("全文は既定で改正附則を省き、elm を指定したときは省かない", func(t *testing.T) {
		t.Parallel()

		s, repo := newService(t, 60000)
		constitution := document(t, "constitution", civilLaw())
		repo.EXPECT().GetDocument(gomock.Any(), &domain.DocumentQuery{Law: civilLawID, OmitAmendmentSupplProvision: true}).Return(constitution, nil)
		repo.EXPECT().GetDocument(gomock.Any(), &domain.DocumentQuery{Law: civilLawID, Elm: "SupplProvision[1]"}).Return(constitution, nil)

		_, err := s.GetLawText(context.Background(), &usecase.TextParams{Law: civilLawID})
		require.NoError(t, err)
		_, err = s.GetLawText(context.Background(), &usecase.TextParams{Law: civilLawID, Elm: "SupplProvision[1]"})
		require.NoError(t, err)
	})

	t.Run("分割した部分を順に返し、範囲外の部分はエラーにする", func(t *testing.T) {
		t.Parallel()

		s, repo := newService(t, 5000)
		repo.EXPECT().GetDocument(gomock.Any(), gomock.Any()).Return(document(t, "constitution", civilLaw()), nil).AnyTimes()

		first, err := s.GetLawText(context.Background(), &usecase.TextParams{Law: civilLawID})
		require.NoError(t, err)
		require.Greater(t, first.TotalParts, 1)
		assert.True(t, first.HasNext())

		last, err := s.GetLawText(context.Background(), &usecase.TextParams{Law: civilLawID, Part: first.TotalParts - 1})
		require.NoError(t, err)
		assert.False(t, last.HasNext())
		assert.Contains(t, last.Text, "第百三条")

		_, err = s.GetLawText(context.Background(), &usecase.TextParams{Law: civilLawID, Part: first.TotalParts})
		require.ErrorIs(t, err, usecase.ErrPartOutOfRange)
	})

	t.Run("要素がなければ、get_law_toc を案内する入力の誤りにする", func(t *testing.T) {
		t.Parallel()

		s, repo := newService(t, 60000)
		repo.EXPECT().GetDocument(gomock.Any(), gomock.Any()).Return(nil, domain.ErrElementNotFound)

		_, err := s.GetLawText(context.Background(), &usecase.TextParams{Law: civilLawID, Elm: "MainProvision-Article_99999"})
		require.ErrorIs(t, err, usecase.ErrInvalidInput)
		assert.Contains(t, err.Error(), "get_law_toc")
	})
}

func TestService_ListRevisions(t *testing.T) {
	t.Parallel()

	s, repo := newService(t, 60000)
	repo.EXPECT().ListRevisions(gomock.Any(), civilLawID).Return(&domain.RevisionsResult{
		Law:       civilLaw(),
		Revisions: []*domain.Revision{{RevisionID: "r3"}, {RevisionID: "r2"}, {RevisionID: "r1"}},
	}, nil)

	res, total, err := s.ListRevisions(context.Background(), civilLawID, 2)
	require.NoError(t, err)
	assert.Equal(t, 3, total)
	assert.Len(t, res.Revisions, 2)
}
