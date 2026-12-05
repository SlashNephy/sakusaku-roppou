// Package lawdoc は e-Gov の本文 JSON (json_format=full) を Markdown に整形し、目次を抽出する。
// e-Gov の本文の形式に依存する処理は、このパッケージだけに置く。
package lawdoc

import (
	"slices"
	"strings"
)

// Block は分割の最小単位である。分割は Block の切れ目で行う。
type Block struct {
	Text string
	// TableHeader は表の行のとき、その表の見出し行と区切り行である。
	// 分割した続きが表の途中から始まるときに、先頭に付け直す。
	TableHeader string
}

func (b *Block) isTableRow() bool {
	return b.TableHeader != ""
}

const (
	minHeadingLevel = 2
	maxHeadingLevel = 6
)

type renderer struct {
	blocks []*Block
}

// Render は本文の要素を Block の列に整形する。e-Gov の elm で切り出した任意の要素を渡せる。
func Render(n *Node) []*Block {
	r := new(renderer)
	r.node(n, minHeadingLevel)

	return r.blocks
}

// Join は Block の列を 1 つの Markdown にする。
func Join(blocks []*Block) string {
	var b strings.Builder
	for i, blk := range blocks {
		if i > 0 {
			if blk.isTableRow() && blocks[i-1].isTableRow() && blk.TableHeader == blocks[i-1].TableHeader {
				b.WriteString("\n")
			} else {
				b.WriteString("\n\n")
			}
		}
		if blk.isTableRow() && (i == 0 || blocks[i-1].TableHeader != blk.TableHeader) {
			b.WriteString(blk.TableHeader)
			b.WriteString("\n")
		}
		b.WriteString(blk.Text)
	}

	return b.String()
}

func (r *renderer) add(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	r.blocks = append(r.blocks, &Block{Text: text})
}

func heading(level int, text string) string {
	level = min(max(level, minHeadingLevel), maxHeadingLevel)

	return strings.Repeat("#", level) + " " + text
}

func (r *renderer) node(n *Node, level int) {
	if n.IsText() {
		r.add(n.Text)

		return
	}

	if titleTag, ok := containerTitleTag(n.Tag); ok {
		if t := n.Child(titleTag); t != nil {
			r.add(heading(level, inline(t)))
		}
		r.children(n, level+1, titleTag)

		return
	}
	if titleTag, ok := appdxTitleTag(n.Tag); ok {
		r.appdx(n, level, titleTag)

		return
	}
	if isItem(n.Tag) {
		r.add(itemLines(n, 0))

		return
	}

	switch n.Tag {
	case "Law":
		if body := n.Child("LawBody"); body != nil {
			r.lawBody(body, n.Child("LawNum"), level)
		}
	case "LawBody":
		r.lawBody(n, nil, level)
	case "MainProvision":
		r.children(n, level)
	case "Preamble":
		r.preamble(n, level)
	case "EnactStatement":
		r.add(inline(n))
	case "TOC":
		r.toc(n)
	case "SupplProvision":
		r.supplProvision(n, level)
	case tagArticle:
		r.article(n)
	case tagParagraph:
		r.add(paragraphText(n, true))
	case "TableStruct":
		r.tableStruct(n)
	case "FigStruct", "Fig":
		r.add("［図］")
	default:
		r.generic(n, level)
	}
}

func (r *renderer) children(n *Node, level int, skipTags ...string) {
	for _, c := range n.Children {
		if c.IsText() && strings.TrimSpace(c.Text) == "" {
			continue
		}
		if !c.IsText() && slices.Contains(skipTags, c.Tag) {
			continue
		}
		r.node(c, level)
	}
}

// preamble は前文を整形する。前文の段落は項ではないので、番号を補わない。
func (r *renderer) preamble(n *Node, level int) {
	for _, c := range n.Children {
		if c.Tag == tagParagraph {
			r.add(paragraphText(c, false))
		} else if !c.IsText() {
			r.node(c, level)
		}
	}
}

func (r *renderer) lawBody(n, lawNum *Node, level int) {
	if t := n.Child("LawTitle"); t != nil {
		// 法令の題名だけは、本文の見出しより 1 段上の # にする。
		title := "# " + inline(t)
		if lawNum != nil {
			title += "\n\n" + inline(lawNum)
		}
		r.add(title)
	}
	r.children(n, level, "LawTitle")
}

// generic は個別に扱わない要素を整形する。子に要素があれば順に整形し、なければ文字列を 1 つの段落にする。
func (r *renderer) generic(n *Node, level int) {
	if hasBlockChildren(n) {
		r.children(n, level)

		return
	}
	r.add(inline(n))
}

func hasBlockChildren(n *Node) bool {
	for _, c := range n.Children {
		if c.IsText() {
			continue
		}
		switch c.Tag {
		case "Ruby", "Rt", "Sup", "Sub", "Line", "QuoteStruct", "ArithFormula", tagSentence, tagColumn:
			continue
		}

		return true
	}

	return false
}

func (r *renderer) toc(n *Node) {
	lines := []string{}
	var walk func(n *Node, depth int)
	walk = func(n *Node, depth int) {
		for _, c := range n.Children {
			if c.IsText() {
				continue
			}
			switch c.Tag {
			case "TOCLabel":
				lines = append(lines, inline(c))
			case "TOCPreambleLabel":
				lines = append(lines, strings.Repeat("  ", depth)+"- "+inline(c))
			default:
				label := tocEntryLabel(c)
				if label != "" {
					lines = append(lines, strings.Repeat("  ", depth)+"- "+label)
				}
				walk(c, depth+1)
			}
		}
	}
	walk(n, 0)
	r.add(strings.Join(lines, "\n"))
}

// tocEntryLabel は目次の 1 項目 (TOCChapter など) の見出しと条の範囲を返す。
func tocEntryLabel(n *Node) string {
	parts := []string{}
	for _, c := range n.Children {
		if c.IsText() {
			continue
		}
		if strings.HasSuffix(c.Tag, "Title") || strings.HasSuffix(c.Tag, "Label") || c.Tag == "ArticleRange" {
			parts = append(parts, inline(c))
		}
	}

	return strings.Join(parts, "")
}

func (r *renderer) supplProvision(n *Node, level int) {
	label := "附則"
	if l := n.Child("SupplProvisionLabel"); l != nil {
		label = inline(l)
	}
	if num := n.Attr["AmendLawNum"]; num != "" {
		label += "（" + num + "）"
	}
	if n.Attr["Extract"] == "true" {
		label += "　抄"
	}
	r.add(heading(level, label))
	r.children(n, level+1, "SupplProvisionLabel")
}

func (r *renderer) appdx(n *Node, level int, titleTag string) {
	title := ""
	if t := n.Child(titleTag); t != nil {
		title = inline(t)
	}
	if rel := n.Child("RelatedArticleNum"); rel != nil {
		title += inline(rel)
	}
	if title != "" {
		r.add(heading(level, title))
	}
	r.children(n, level+1, titleTag, "RelatedArticleNum")
}

// article は条の見出しを最初の項に付けて、項ごとに Block にする。
func (r *renderer) article(n *Node) {
	head := ""
	if t := n.Child("ArticleTitle"); t != nil {
		head = "**" + inline(t) + "**"
	}
	if c := n.Child("ArticleCaption"); c != nil {
		head += inline(c)
	}

	first := true
	for _, c := range n.Children {
		if c.IsText() {
			continue
		}
		switch c.Tag {
		case "ArticleTitle", "ArticleCaption":
			continue
		case tagParagraph:
			text := paragraphText(c, true)
			if first {
				text = joinHead(head, text)
				first = false
			}
			r.add(text)
		default:
			// 条の中の表 (TableStruct) などは、項と同じ扱いで順に整形する。
			if first {
				r.add(head)
				first = false
			}
			r.node(c, maxHeadingLevel)
		}
	}
	if first {
		r.add(head)
	}
}

func joinHead(head, text string) string {
	if head == "" {
		return text
	}
	if text == "" {
		return head
	}

	return head + "\n" + text
}

// paragraphText は項を「項番号　本文」と、その下の号の箇条書きにする。
// 第 1 項は項番号を表示しない慣行に合わせて、ParagraphNum が空なら番号を付けない。
// supplyNum が true なら、原文に項番号がない古い法令の第 2 項以降に、番号を補う。
func paragraphText(n *Node, supplyNum bool) string {
	lines := []string{}
	if c := n.Child("ParagraphCaption"); c != nil {
		lines = append(lines, inline(c))
	}

	sentence := ""
	if s := n.Child("ParagraphSentence"); s != nil {
		sentence = sentenceText(s)
	}
	num := ""
	if p := n.Child("ParagraphNum"); p != nil {
		num = inline(p)
	}
	// 古い法令は原文に項番号がなく、ParagraphNum が空になる。どの項かを示すため、
	// 第 2 項以降には Num 属性から「〔２〕」の形で番号を補う。括弧は原文にない番号であることを示す。
	if supplyNum && num == "" && n.Attr["Num"] != "" && n.Attr["Num"] != "1" {
		num = "〔" + toFullWidthDigits(n.Attr["Num"]) + "〕"
	}
	switch {
	case num != "" && sentence != "":
		lines = append(lines, num+"　"+sentence)
	case num != "":
		lines = append(lines, num)
	case sentence != "":
		lines = append(lines, sentence)
	}

	for _, c := range n.Children {
		if c.IsText() {
			continue
		}
		switch c.Tag {
		case "ParagraphCaption", "ParagraphNum", "ParagraphSentence":
			continue
		}
		if isItem(c.Tag) {
			lines = append(lines, itemLines(c, 0))

			continue
		}
		// 表などは、前の文と空行で区切る。Markdown の表は段落の直後に置くと表として読まれないことがある。
		lines = append(lines, "\n"+nestedBlockText(c))
	}

	return strings.Join(lines, "\n")
}

func toFullWidthDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r - '0' + '０'
		}

		return r
	}, s)
}

// itemLines は号と号の細分を、字下げした箇条書きにする。
func itemLines(n *Node, depth int) string {
	titleTag, sentenceTag, _ := itemTags(n.Tag)
	indent := strings.Repeat("  ", depth)

	title := ""
	if t := n.Child(titleTag); t != nil {
		title = inline(t)
	}
	sentence := ""
	if s := n.Child(sentenceTag); s != nil {
		sentence = sentenceText(s)
	}
	line := indent + "- " + strings.TrimSpace(title+"　"+sentence)
	if title == "" {
		line = indent + "- " + sentence
	}

	lines := []string{line}
	for _, c := range n.Children {
		if c.IsText() || c.Tag == titleTag || c.Tag == sentenceTag {
			continue
		}
		if isItem(c.Tag) {
			lines = append(lines, itemLines(c, depth+1))

			continue
		}
		text := nestedBlockText(c)
		for l := range strings.SplitSeq(text, "\n") {
			lines = append(lines, indent+"  "+l)
		}
	}

	return strings.Join(lines, "\n")
}

// nestedBlockText は項や号の中にある表や図などを、1 つの文字列にする。
func nestedBlockText(n *Node) string {
	r := new(renderer)
	r.node(n, maxHeadingLevel)

	return Join(r.blocks)
}

// sentenceText は Sentence と Column (定義の号などの区切り) を全角空白でつなぐ。
func sentenceText(n *Node) string {
	parts := []string{}
	for _, c := range n.Children {
		if c.IsText() {
			if strings.TrimSpace(c.Text) != "" {
				parts = append(parts, c.Text)
			}

			continue
		}
		switch c.Tag {
		case tagColumn:
			parts = append(parts, sentenceText(c))
		case tagSentence:
			parts = append(parts, inline(c))
		default:
			parts = append(parts, nestedBlockText(c))
		}
	}

	return joinSentences(n, parts)
}

func joinSentences(n *Node, parts []string) string {
	// Column は全角空白で区切り、Sentence は続けて書く。
	hasColumn := false
	for _, c := range n.Children {
		if c.Tag == tagColumn {
			hasColumn = true

			break
		}
	}
	if hasColumn {
		return strings.Join(parts, "　")
	}

	return strings.Join(parts, "")
}

// inline は文中の要素を文字列にする。ルビは「漢字（よみ）」の形にする。
func inline(n *Node) string {
	if n.IsText() {
		return n.Text
	}
	var b strings.Builder
	for _, c := range n.Children {
		if c.IsText() {
			b.WriteString(c.Text)

			continue
		}
		switch c.Tag {
		case "Ruby":
			var base, reading strings.Builder
			for _, rc := range c.Children {
				if rc.Tag == "Rt" {
					reading.WriteString(inline(rc))
				} else {
					base.WriteString(inline(rc))
				}
			}
			b.WriteString(base.String())
			if reading.Len() > 0 {
				b.WriteString("（")
				b.WriteString(reading.String())
				b.WriteString("）")
			}
		case "Fig", "FigStruct":
			b.WriteString("［図］")
		case "TableStruct":
			b.WriteString(nestedBlockText(c))
		default:
			b.WriteString(inline(c))
		}
	}

	return b.String()
}
