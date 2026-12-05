package lawdoc_test

import (
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain/lawdoc"
)

func TestSplit(t *testing.T) {
	t.Parallel()

	header := "| 区分 | 日数 |\n| --- | --- |"

	tests := []struct {
		name   string
		blocks []*lawdoc.Block
		limit  int
		want   []string
	}{
		{
			name:   "上限に収まれば分割しない",
			blocks: []*lawdoc.Block{{Text: "第一条"}, {Text: "第二条"}},
			limit:  100,
			want:   []string{"第一条" + "\n\n" + "第二条"},
		},
		{
			name:   "Block の切れ目で分割する",
			blocks: []*lawdoc.Block{{Text: "あいう"}, {Text: "えおか"}, {Text: "きくけ"}},
			limit:  8,
			want:   []string{"あいう\n\nえおか", "きくけ"},
		},
		{
			name:   "上限を超える Block は文の切れ目で切る",
			blocks: []*lawdoc.Block{{Text: "一文目。二文目。三文目。"}},
			limit:  8,
			want:   []string{"一文目。二文目。", "三文目。"},
		},
		{
			name:   "上限を超える 1 文は文字で切る",
			blocks: []*lawdoc.Block{{Text: "あいうえおかきくけこ"}},
			limit:  4,
			want:   []string{"あいうえ", "おかきく", "けこ"},
		},
		{
			name: "表の途中から始まる部分に見出し行を付け直す",
			blocks: []*lawdoc.Block{
				{Text: "| 一年 | 一日 |", TableHeader: header},
				{Text: "| 二年 | 二日 |", TableHeader: header},
			},
			limit: 40,
			want: []string{
				header + "\n| 一年 | 一日 |",
				header + "\n| 二年 | 二日 |",
			},
		},
		{
			name:   "空の本文は空の 1 部分にする",
			blocks: []*lawdoc.Block{},
			limit:  10,
			want:   []string{""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := lawdoc.Split(tt.blocks, tt.limit)
			assert.Equal(t, tt.want, got)
			for _, part := range got {
				assert.LessOrEqual(t, utf8.RuneCountInString(part), tt.limit)
			}
		})
	}
}
