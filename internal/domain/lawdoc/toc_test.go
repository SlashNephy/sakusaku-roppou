package lawdoc_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain/lawdoc"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
)

// flatLawJSON は、章を持たず条が並ぶ法令に、附則 2 つと別表を付けた本文である。
const flatLawJSON = `{"tag":"Law","attr":{},"children":[{"tag":"LawBody","attr":{},"children":[
  {"tag":"LawTitle","attr":{},"children":["テスト法"]},
  {"tag":"MainProvision","attr":{},"children":[
    {"tag":"Article","attr":{"Num":"1"},"children":[
      {"tag":"ArticleCaption","attr":{},"children":["（目的）"]},
      {"tag":"ArticleTitle","attr":{},"children":["第一条"]}]},
    {"tag":"Article","attr":{"Num":"1_2"},"children":[
      {"tag":"ArticleTitle","attr":{},"children":["第一条の二"]}]}]},
  {"tag":"SupplProvision","attr":{},"children":[
    {"tag":"SupplProvisionLabel","attr":{},"children":["附　則"]}]},
  {"tag":"SupplProvision","attr":{"AmendLawNum":"令和元年法律第一号"},"children":[
    {"tag":"SupplProvisionLabel","attr":{},"children":["附　則"]},
    {"tag":"Article","attr":{"Num":"1"},"children":[{"tag":"ArticleTitle","attr":{},"children":["第一条"]}]}]},
  {"tag":"AppdxTable","attr":{},"children":[
    {"tag":"AppdxTableTitle","attr":{},"children":["別表第一"]},
    {"tag":"RelatedArticleNum","attr":{},"children":["（第一条関係）"]}]}
]}]}`

const firstArticle = "第一条"

func TestExtractTOC(t *testing.T) {
	t.Parallel()

	t.Run("章を持つ法令は章を並べ、条の範囲を付ける", func(t *testing.T) {
		t.Parallel()

		toc := lawdoc.ExtractTOC(loadFixture(t, "constitution"))

		require.Len(t, toc, 11)
		assert.Equal(t, &lawdoc.TOCNode{
			Kind:         "chapter",
			Title:        "第一章　天皇",
			Elm:          "MainProvision-Chapter_1",
			ArticleRange: &lawdoc.ArticleRange{First: firstArticle, Last: "第八条"},
			Children:     []*lawdoc.TOCNode{},
		}, toc[0])
		assert.Equal(t, "MainProvision-Chapter_11", toc[10].Elm)
		assert.Equal(t, "第十一章　補則", toc[10].Title)
	})

	t.Run("章を持たない法令は条を並べ、附則と別表を順番で指定する", func(t *testing.T) {
		t.Parallel()

		law := new(egov.FullText)
		require.NoError(t, json.Unmarshal([]byte(flatLawJSON), law))

		toc := lawdoc.ExtractTOC(law.Root)

		assert.Equal(t, []*lawdoc.TOCNode{
			{Kind: "article", Title: "第一条（目的）", Elm: "MainProvision-Article_1"},
			{Kind: "article", Title: "第一条の二", Elm: "MainProvision-Article_1_2"},
			{Kind: "suppl_provision", Title: "附　則", Elm: "SupplProvision[1]"},
			{
				Kind:         "suppl_provision",
				Title:        "附　則（令和元年法律第一号）",
				Elm:          "SupplProvision[2]",
				ArticleRange: &lawdoc.ArticleRange{First: firstArticle, Last: firstArticle},
			},
			{Kind: "appdx_table", Title: "別表第一（第一条関係）", Elm: "AppdxTable[1]"},
		}, toc)
	})
}
