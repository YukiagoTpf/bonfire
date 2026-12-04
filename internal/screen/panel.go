package screen

import "strings"

// ClipRightPanel removes a side pane whose vertical divider runs through
// most rows above a full-width rule (or the bottom of the screen).
// Only matching rows are clipped. A composer below the pane keeps its width.
func ClipRightPanel(lines []Line) {
	type position struct{ row, span, offset int }
	columns := make(map[int][]position)
	rows := 0
	for i, line := range lines {
		text := line.Text()
		if IsRule(text) {
			break
		}
		if strings.TrimSpace(text) != "" {
			rows = i + 1
		}
		if !strings.ContainsRune(text, '│') {
			continue
		}
		col := 0
		for j, sp := range line.Spans {
			for offset, r := range sp.Text {
				// Ignore a quote or box border in the left margin.
				if r == '│' && col >= 10 {
					columns[col] = append(columns[col], position{i, j, offset})
				}
				col++
				if IsWide(r) {
					col++
				}
			}
		}
	}
	// Prefer the left divider when a panel has another border on the right.
	var best []position
	var divider int
	for col, hits := range columns {
		if len(hits) > len(best) || len(hits) == len(best) && col < divider {
			divider, best = col, hits
		}
	}
	if len(best) < 3 || 3*len(best) < 2*rows {
		return
	}
	for _, p := range best {
		line := &lines[p.row]
		n := p.span
		if p.offset > 0 {
			line.Spans[n].Text = line.Spans[n].Text[:p.offset]
			n++
		}
		line.Spans = line.Spans[:n]
	}
}
