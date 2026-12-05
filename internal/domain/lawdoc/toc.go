package lawdoc

import (
	"strconv"
	"strings"
)

// TOCNode は目次の 1 項目である。
type TOCNode struct {
	// Kind は part、chapter、section、subsection、division、article、suppl_provision、
	// appdx_table、appdx_note、appdx_style、appdx_format、appdx_fig、appdx のいずれかである。
	Kind string `json:"kind"`
	// Title は見出しである (例: 第五章　不法行為)。
	Title string `json:"title"`
	// Elm は get_law_text にそのまま渡せる要素の指定である。
	Elm string `json:"elm"`
	// ArticleRange は含まれる最初と最後の条である。条を含まなければ nil である。
	ArticleRange *ArticleRange `json:"article_range,omitempty"`
	Children     []*TOCNode    `json:"children,omitempty"`
}

// 目次の項目の種別のうち、ほかのパッケージから使うもの。
const (
	KindArticle        = "article"
	KindSupplProvision = "suppl_provision"
)

// IsAppendixKind は、別表・様式・付録など、本則の外にある要素の種別かを返す。
func IsAppendixKind(kind string) bool {
	return kind == "appdx" || strings.HasPrefix(kind, "appdx_")
}

// ArticleRange は条の範囲である。
type ArticleRange struct {
	First string `json:"first"`
	Last  string `json:"last"`
}

// ExtractTOC は法令全体の本文から目次を作る。
// 本則は編・章・節・款・目の見出しを、それらがなければ条を並べる。附則と別表なども並べる。
func ExtractTOC(law *Node) []*TOCNode {
	body := law
	if law.Tag != "LawBody" {
		body = law.Find("LawBody")
	}
	if body == nil {
		return []*TOCNode{}
	}

	nodes := []*TOCNode{}
	counts := map[string]int{}
	for _, c := range body.Children {
		if c.IsText() {
			continue
		}
		counts[c.Tag]++
		switch {
		case c.Tag == "MainProvision":
			nodes = append(nodes, mainProvisionTOC(c, "MainProvision")...)
		case c.Tag == "SupplProvision":
			nodes = append(nodes, supplProvisionTOC(c, indexElm(c.Tag, counts[c.Tag])))
		case isAppdx(c.Tag):
			nodes = append(nodes, appdxTOC(c, indexElm(c.Tag, counts[c.Tag])))
		}
	}

	return nodes
}

func indexElm(tag string, index int) string {
	return tag + "[" + strconv.Itoa(index) + "]"
}

// childElm は親の elm に子の指定をつなぐ。Num 属性があればそれを、なければ同じ要素の中での順番を使う。
func childElm(parent string, c *Node, index int) string {
	seg := indexElm(c.Tag, index)
	if num := c.Attr["Num"]; num != "" {
		seg = c.Tag + "_" + num
	}

	return parent + "-" + seg
}

func mainProvisionTOC(n *Node, elm string) []*TOCNode {
	nodes := containerChildren(n, elm)
	if len(nodes) > 0 {
		return nodes
	}

	// 編・章などがなければ、条を並べる。
	counts := map[string]int{}
	for _, c := range n.Children {
		if c.IsText() || c.Tag != tagArticle {
			continue
		}
		counts[c.Tag]++
		nodes = append(nodes, articleTOC(c, childElm(elm, c, counts[c.Tag])))
	}

	return nodes
}

func containerChildren(n *Node, elm string) []*TOCNode {
	nodes := []*TOCNode{}
	counts := map[string]int{}
	for _, c := range n.Children {
		if c.IsText() {
			continue
		}
		titleTag, ok := containerTitleTag(c.Tag)
		if !ok {
			continue
		}
		counts[c.Tag]++
		childElmPath := childElm(elm, c, counts[c.Tag])
		title := ""
		if t := c.Child(titleTag); t != nil {
			title = inline(t)
		}
		node := &TOCNode{
			Kind:         containerKind(c.Tag),
			Title:        title,
			Elm:          childElmPath,
			ArticleRange: articleRange(c),
			Children:     containerChildren(c, childElmPath),
		}
		nodes = append(nodes, node)
	}

	return nodes
}

func articleTOC(n *Node, elm string) *TOCNode {
	title := ""
	if t := n.Child("ArticleTitle"); t != nil {
		title = inline(t)
	}
	if c := n.Child("ArticleCaption"); c != nil {
		title += inline(c)
	}

	return &TOCNode{Kind: KindArticle, Title: title, Elm: elm}
}

func articleRange(n *Node) *ArticleRange {
	var first, last string
	var walk func(n *Node)
	walk = func(n *Node) {
		for _, c := range n.Children {
			if c.IsText() {
				continue
			}
			if c.Tag == tagArticle {
				if t := c.Child("ArticleTitle"); t != nil {
					if first == "" {
						first = inline(t)
					}
					last = inline(t)
				}

				continue
			}
			walk(c)
		}
	}
	walk(n)
	if first == "" {
		return nil
	}

	return &ArticleRange{First: first, Last: last}
}

func supplProvisionTOC(n *Node, elm string) *TOCNode {
	title := "附則"
	if l := n.Child("SupplProvisionLabel"); l != nil {
		title = inline(l)
	}
	if num := n.Attr["AmendLawNum"]; num != "" {
		title += "（" + num + "）"
	}

	return &TOCNode{Kind: KindSupplProvision, Title: title, Elm: elm, ArticleRange: articleRange(n)}
}

func appdxTOC(n *Node, elm string) *TOCNode {
	title := ""
	titleTag, _ := appdxTitleTag(n.Tag)
	if t := n.Child(titleTag); t != nil {
		title = inline(t)
	}
	if rel := n.Child("RelatedArticleNum"); rel != nil {
		title += inline(rel)
	}

	return &TOCNode{Kind: appdxKind(n.Tag), Title: title, Elm: elm}
}

func isAppdx(tag string) bool {
	_, ok := appdxTitleTag(tag)

	return ok
}
