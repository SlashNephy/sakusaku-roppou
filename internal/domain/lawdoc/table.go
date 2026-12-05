package lawdoc

import (
	"strconv"
	"strings"
)

// tableStruct は表を Markdown の表にする。行ごとに Block にし、分割できるようにする。
// Markdown の表は見出し行を必要とするので、最初の行を見出し行にする。
// Markdown はセルの結合を表せないので、rowspan と colspan で結合されたセルが覆う位置は空のセルにする。
// 結合されたセルの文字列は、結合の起点のセルに 1 回だけ書く。
func (r *renderer) tableStruct(n *Node) {
	if t := n.Child("TableStructTitle"); t != nil {
		r.add(inline(t))
	}

	for _, c := range n.Children {
		if c.IsText() {
			continue
		}
		switch c.Tag {
		case "TableStructTitle":
			continue
		case "Table":
			r.table(c)
		default:
			// 備考 (Remarks) などは、表のあとに段落として置く。
			r.node(c, maxHeadingLevel)
		}
	}
}

func (r *renderer) table(n *Node) {
	rows := layoutTable(n)
	if len(rows) == 0 {
		return
	}

	header := rowLine(rows[0]) + "\n" + rowLine(separator(len(rows[0])))
	if len(rows) == 1 {
		r.add(header)

		return
	}
	for _, row := range rows[1:] {
		r.blocks = append(r.blocks, &Block{Text: rowLine(row), TableHeader: header})
	}
}

// layoutTable は表の行と列を、結合を展開した格子に並べる。HTML の表と同じく、
// 上の行の rowspan で埋まった位置を飛ばして、左から順にセルを置く。
func layoutTable(n *Node) [][]string {
	g := &tableGrid{occupied: map[int]map[int]bool{}}
	for _, row := range n.Children {
		if row.IsText() || (row.Tag != "TableRow" && row.Tag != "TableHeaderRow") {
			continue
		}
		g.addRow(row)
	}

	for i := range g.rows {
		for len(g.rows[i]) < g.width {
			g.rows[i] = append(g.rows[i], "")
		}
	}

	return g.rows
}

// tableGrid は表のセルを格子に置く。
type tableGrid struct {
	rows [][]string
	// occupied[行][列] は、上の行から伸びた rowspan で埋まっている位置である。
	occupied map[int]map[int]bool
	width    int
}

func (g *tableGrid) addRow(row *Node) {
	y := len(g.rows)
	cells := []string{}
	skipOccupied := func() {
		for g.occupied[y][len(cells)] {
			cells = append(cells, "")
		}
	}

	for _, col := range row.Children {
		if col.IsText() {
			continue
		}
		skipOccupied()
		x := len(cells)
		rowspan, colspan := spanAttr(col, "rowspan"), spanAttr(col, "colspan")
		cells = append(cells, cellText(col))
		for range colspan - 1 {
			cells = append(cells, "")
		}
		g.occupy(y, x, rowspan, colspan)
	}
	// 行の末尾にある rowspan の位置も埋める。
	skipOccupied()

	g.width = max(g.width, len(cells))
	g.rows = append(g.rows, cells)
}

// occupy は (y, x) を起点に結合されたセルが、下の行で覆う位置を記録する。
func (g *tableGrid) occupy(y, x, rowspan, colspan int) {
	for dy := 1; dy < rowspan; dy++ {
		if g.occupied[y+dy] == nil {
			g.occupied[y+dy] = map[int]bool{}
		}
		for dx := range colspan {
			g.occupied[y+dy][x+dx] = true
		}
	}
}

func spanAttr(n *Node, name string) int {
	v, err := strconv.Atoi(n.Attr[name])
	if err != nil || v < 1 {
		return 1
	}

	return v
}

func separator(width int) []string {
	s := make([]string, width)
	for i := range s {
		s[i] = "---"
	}

	return s
}

func rowLine(cells []string) string {
	return "| " + strings.Join(cells, " | ") + " |"
}

// cellText はセルの中身を 1 行にする。セルの中の文は <br> で区切る。
func cellText(n *Node) string {
	parts := []string{}
	for _, c := range n.Children {
		if c.IsText() {
			if strings.TrimSpace(c.Text) != "" {
				parts = append(parts, c.Text)
			}

			continue
		}
		var text string
		switch c.Tag {
		case tagSentence, tagColumn:
			text = inline(c)
		default:
			text = nestedBlockText(c)
		}
		if text != "" {
			parts = append(parts, text)
		}
	}
	s := strings.Join(parts, "<br>")
	s = strings.ReplaceAll(s, "\n", "<br>")

	return strings.ReplaceAll(s, "|", `\|`)
}
