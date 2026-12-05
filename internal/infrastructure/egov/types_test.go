package egov_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/sakusaku-roppou/internal/infrastructure/egov"
)

func TestFullText_UnmarshalJSON(t *testing.T) {
	t.Parallel()

	// e-Gov の本文 JSON は、children に要素と文字列が混ざる。
	const data = `{"tag":"Sentence","attr":{"Num":"1"},"children":[
		"失",{"tag":"Ruby","attr":{},"children":["踪",{"tag":"Rt","attr":{},"children":["そう"]}]},"の宣告"]}`

	text := new(egov.FullText)
	require.NoError(t, json.Unmarshal([]byte(data), text))
	n := text.Root

	assert.Equal(t, "Sentence", n.Tag)
	assert.Equal(t, map[string]string{"Num": "1"}, n.Attr)
	require.Len(t, n.Children, 3)
	assert.True(t, n.Children[0].IsText())
	assert.Equal(t, "失", n.Children[0].Text)
	assert.Equal(t, "Ruby", n.Children[1].Tag)
	assert.Equal(t, "そう", n.Find("Rt").Children[0].Text)
	// PlainText はルビの読みを含めない。
	assert.Equal(t, "失踪の宣告", n.PlainText())
}
