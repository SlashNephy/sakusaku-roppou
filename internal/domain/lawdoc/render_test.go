package lawdoc_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain/lawdoc"
	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
)

// loadFixture は testdata に保存した e-Gov の /law_data の応答を読む。
func loadFixture(t *testing.T, name string) *lawdoc.Node {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	require.NoError(t, err)

	resp := new(egov.LawDataResponse)
	require.NoError(t, json.Unmarshal(data, resp))
	require.NotNil(t, resp.LawFullText)

	return resp.LawFullText.Root
}

func assertGolden(t *testing.T, name, got string) {
	t.Helper()

	path := filepath.Join("testdata", name+".golden.md")
	// golden ファイルを書き直すときは UPDATE_GOLDEN=1 を付けてテストを実行し、差分を目で確かめる。
	if os.Getenv("UPDATE_GOLDEN") != "" {
		require.NoError(t, os.WriteFile(path, []byte(got), 0o600))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), got)
}

// TestRender は、e-Gov の実際の応答を整形した結果を、目で確かめた golden ファイルと比べる。
func TestRender(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		fixture string
	}{
		{name: "条と見出し", fixture: "civil_article_709"},
		{name: "ルビ", fixture: "civil_article_30_ruby"},
		{name: "項と号", fixture: "civil_article_13_items"},
		{name: "条の中の表", fixture: "labor_article_39_table"},
		{name: "章と節", fixture: "civil_chapter_tort"},
		{name: "法令全体と前文と目次", fixture: "constitution"},
		{name: "別表", fixture: "labor_appdx_table_1"},
		{name: "rowspan で結合されたセルを持つ表", fixture: "labor_appdx_table_3_rowspan"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := lawdoc.Join(lawdoc.Render(loadFixture(t, tt.fixture)))
			assertGolden(t, tt.fixture, got)
		})
	}
}
