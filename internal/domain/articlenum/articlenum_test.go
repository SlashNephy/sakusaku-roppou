package articlenum_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain/articlenum"
)

func TestNormalize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "算用数字", input: "709", want: "709"},
		{name: "条を付けた算用数字", input: "709条", want: "709"},
		{name: "第と条を付けた算用数字", input: "第709条", want: "709"},
		{name: "全角数字", input: "第７０９条", want: "709"},
		{name: "漢数字", input: "第七百九条", want: "709"},
		{name: "位取りの十", input: "第二十条", want: "20"},
		{name: "位取りの千", input: "千四十四", want: "1044"},
		{name: "十の省略", input: "十", want: "10"},
		{name: "位取りのない漢数字", input: "一〇四四", want: "1044"},
		{name: "条のあとの枝番号", input: "398条の2", want: "398_2"},
		{name: "条のない枝番号", input: "398の2", want: "398_2"},
		{name: "漢数字の枝番号", input: "第三百九十八条の二十二", want: "398_22"},
		{name: "ハイフンの枝番号", input: "398-2", want: "398_2"},
		{name: "e-Gov の形", input: "398_2", want: "398_2"},
		{name: "二重の枝番号", input: "第十条の二の三", want: "10_2_3"},
		{name: "前後の空白", input: " 709 ", want: "709"},
		{name: "空", input: "", wantErr: true},
		{name: "数字でない", input: "総則", wantErr: true},
		{name: "ゼロ", input: "0", wantErr: true},
		{name: "末尾の区切り", input: "398の", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := articlenum.Normalize(tt.input)
			if tt.wantErr {
				require.ErrorIs(t, err, articlenum.ErrInvalid)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
