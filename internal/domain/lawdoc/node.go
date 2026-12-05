package lawdoc

import "strings"

// Node は法令本文の要素である。要素名と属性は法令標準 XML スキーマに従う。
// 文字列の子は Tag が空で Text を持つノードとして表す。
type Node struct {
	Tag      string
	Attr     map[string]string
	Children []*Node
	Text     string
}

// IsText は文字列のノードであるかを返す。
func (n *Node) IsText() bool {
	return n.Tag == ""
}

// Find は子孫から最初に見つかった tag の要素を返す。
func (n *Node) Find(tag string) *Node {
	for _, c := range n.Children {
		if c.Tag == tag {
			return c
		}
		if found := c.Find(tag); found != nil {
			return found
		}
	}

	return nil
}

// Child は直下の子から最初に見つかった tag の要素を返す。
func (n *Node) Child(tag string) *Node {
	for _, c := range n.Children {
		if c.Tag == tag {
			return c
		}
	}

	return nil
}

// PlainText は子孫の文字列を連結して返す。Rt (ルビ) は除く。
func (n *Node) PlainText() string {
	if n.IsText() {
		return n.Text
	}
	if n.Tag == "Rt" {
		return ""
	}
	var b strings.Builder
	for _, c := range n.Children {
		b.WriteString(c.PlainText())
	}

	return b.String()
}
