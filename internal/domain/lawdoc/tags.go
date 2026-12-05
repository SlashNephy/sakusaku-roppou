package lawdoc

import (
	"strconv"
	"strings"
)

// 法令標準 XML の要素名のうち、複数の箇所で扱うもの。
const (
	tagArticle   = "Article"
	tagParagraph = "Paragraph"
	tagSentence  = "Sentence"
	tagColumn    = "Column"
)

// containerTitleTag は編・章・節・款・目の要素の、題名の要素名を返す。それらの要素でなければ ok を false にする。
func containerTitleTag(tag string) (string, bool) {
	switch tag {
	case "Part", "Chapter", "Section", "Subsection", "Division":
		return tag + "Title", true
	}

	return "", false
}

// containerKind は編・章・節・款・目の要素の、目次での種別を返す。
func containerKind(tag string) string {
	return strings.ToLower(tag)
}

// itemTags は号と号の細分 (Subitem1 から Subitem10) の要素の、番号と文の要素名を返す。
// それらの要素でなければ 3 つ目の値を false にする。
func itemTags(tag string) (string, string, bool) {
	if tag == "Item" {
		return "ItemTitle", "ItemSentence", true
	}
	if level, found := strings.CutPrefix(tag, "Subitem"); found {
		if n, err := strconv.Atoi(level); err == nil && n >= 1 && n <= 10 {
			return tag + "Title", tag + "Sentence", true
		}
	}

	return "", "", false
}

func isItem(tag string) bool {
	_, _, ok := itemTags(tag)

	return ok
}

// appdxTitleTag は別表などの、本則の外にある要素の題名の要素名を返す。それらの要素でなければ ok を false にする。
func appdxTitleTag(tag string) (string, bool) {
	switch tag {
	case "AppdxTable", "AppdxNote", "AppdxStyle", "AppdxFormat", "AppdxFig":
		return tag + "Title", true
	case "Appdx":
		return "ArithFormulaNum", true
	}

	return "", false
}

// appdxKind は別表などの要素の、目次での種別 (例: AppdxTable は appdx_table) を返す。
func appdxKind(tag string) string {
	rest, _ := strings.CutPrefix(tag, "Appdx")
	if rest == "" {
		return "appdx"
	}

	return "appdx_" + strings.ToLower(rest)
}
