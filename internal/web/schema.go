package web

import (
	"fmt"
	"reflect"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain/lawdoc"
)

const tocNodeDef = "toc_node"

// TOCOutputSchema は get_law_toc の outputSchema を返す。
// 目次の項目 (TOCNode) は自分自身を子に持つので、型から推論できない。$defs と $ref で再帰を表す。
func TOCOutputSchema() (*jsonschema.Schema, error) {
	ref := &jsonschema.Schema{Ref: "#/$defs/" + tocNodeDef}
	opts := &jsonschema.ForOptions{
		// ポインターの型も直接 $ref にする。要素の型だけを置き換えると、ポインターの扱いで "null" の型が付き、
		// $ref と合わせて null しか許さないスキーマになるためである。
		TypeSchemas: map[reflect.Type]*jsonschema.Schema{
			reflect.TypeFor[lawdoc.TOCNode]():  ref,
			reflect.TypeFor[*lawdoc.TOCNode](): ref,
		},
	}

	schema, err := jsonschema.For[GetLawTOCOutput](opts)
	if err != nil {
		return nil, fmt.Errorf("failed to infer schema of get_law_toc output: %w", err)
	}

	// TOCNode の子 (Children) だけを $ref にした型として推論し、$defs に置く。
	node, err := jsonschema.For[tocNodeShape](opts)
	if err != nil {
		return nil, fmt.Errorf("failed to infer schema of toc node: %w", err)
	}
	schema.Defs = map[string]*jsonschema.Schema{tocNodeDef: node}

	// For はポインターの要素に "null" の型を付ける。$ref に "null" だけの型が並ぶと、
	// 目次の項目 (object) が通らなくなるので、$ref を持つスキーマからは型を外す。
	clearRefTypes(schema)

	return schema, nil
}

func clearRefTypes(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if s.Ref != "" {
		s.Type = ""
		s.Types = nil
	}
	clearRefTypes(s.Items)
	for _, p := range s.Properties {
		clearRefTypes(p)
	}
	for _, d := range s.Defs {
		clearRefTypes(d)
	}
}

// tocNodeShape は lawdoc.TOCNode と同じ JSON の形を持つ型である。スキーマの推論だけに使う。
type tocNodeShape struct {
	Kind         string               `json:"kind"                    jsonschema:"part、chapter、section、subsection、division、article、suppl_provision、appdx_table などの種別"`
	Title        string               `json:"title"                   jsonschema:"見出し"`
	Elm          string               `json:"elm"                     jsonschema:"get_law_text にそのまま渡せる要素の指定"`
	ArticleRange *lawdoc.ArticleRange `json:"article_range,omitempty" jsonschema:"含まれる最初と最後の条"`
	Children     []*lawdoc.TOCNode    `json:"children,omitempty"`
}
