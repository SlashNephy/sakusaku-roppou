package lawdoc

import (
	"strings"
	"unicode/utf8"
)

// Split は Block の列を、それぞれ limit 文字 (rune 数) 以下の Markdown に分ける。
// 分割は Block の切れ目で行う。1 つの Block が limit を超えるときは、行、文 (。)、文字の順に細かく切る。
// 表の途中から始まる部分には、その表の見出し行を付け直す。
func Split(blocks []*Block, limit int) []string {
	parts := []string{}
	current := make([]*Block, 0, len(blocks))
	size := 0

	flush := func() {
		if len(current) > 0 {
			parts = append(parts, Join(current))
		}
		current = current[:0:0]
		size = 0
	}

	for _, blk := range expand(blocks, limit) {
		added := blockSize(current, blk)
		if len(current) > 0 && size+added > limit {
			flush()
			added = blockSize(current, blk)
		}
		current = append(current, blk)
		size += added
	}
	flush()

	if len(parts) == 0 {
		return []string{""}
	}

	return parts
}

// blockSize は current の後ろに blk を足したときに増える文字数である。
func blockSize(current []*Block, blk *Block) int {
	n := utf8.RuneCountInString(blk.Text)
	var prev *Block
	if len(current) > 0 {
		prev = current[len(current)-1]
	}
	sameTable := prev != nil && blk.isTableRow() && prev.TableHeader == blk.TableHeader
	switch {
	case sameTable:
		n++
	case prev != nil:
		n += 2
	}
	if blk.isTableRow() && !sameTable {
		n += utf8.RuneCountInString(blk.TableHeader) + 1
	}

	return n
}

// expand は limit を超える Block を細かく切る。
func expand(blocks []*Block, limit int) []*Block {
	out := make([]*Block, 0, len(blocks))
	for _, blk := range blocks {
		budget := limit
		if blk.isTableRow() {
			budget -= utf8.RuneCountInString(blk.TableHeader) + 1
		}
		if utf8.RuneCountInString(blk.Text) <= budget || budget <= 0 {
			out = append(out, blk)

			continue
		}
		for _, piece := range splitText(blk.Text, budget) {
			out = append(out, &Block{Text: piece, TableHeader: blk.TableHeader})
		}
	}

	return out
}

// splitText は text を limit 文字以下に切る。行、文、文字の順に切れ目を探す。
func splitText(text string, limit int) []string {
	for _, sep := range []string{"\n", "。"} {
		units := splitKeep(text, sep)
		if len(units) > 1 {
			return pack(units, limit)
		}
	}

	return splitRunes(text, limit)
}

// splitKeep は sep の後ろで切り、sep を前の片に残す。
func splitKeep(text, sep string) []string {
	units := []string{}
	for {
		i := strings.Index(text, sep)
		if i < 0 {
			if text != "" {
				units = append(units, text)
			}

			return units
		}
		units = append(units, text[:i+len(sep)])
		text = text[i+len(sep):]
	}
}

// pack は片を順に詰め、limit 文字を超えないようにつなぐ。片そのものが limit を超えれば、さらに切る。
func pack(units []string, limit int) []string {
	out := []string{}
	var b strings.Builder
	size := 0
	for _, u := range units {
		n := utf8.RuneCountInString(u)
		if n > limit {
			if size > 0 {
				out = append(out, b.String())
				b.Reset()
				size = 0
			}
			out = append(out, splitText(u, limit)...)

			continue
		}
		if size+n > limit {
			out = append(out, b.String())
			b.Reset()
			size = 0
		}
		b.WriteString(u)
		size += n
	}
	if size > 0 {
		out = append(out, b.String())
	}

	return out
}

func splitRunes(text string, limit int) []string {
	r := []rune(text)
	out := []string{}
	for len(r) > limit {
		out = append(out, string(r[:limit]))
		r = r[limit:]
	}
	if len(r) > 0 {
		out = append(out, string(r))
	}

	return out
}
