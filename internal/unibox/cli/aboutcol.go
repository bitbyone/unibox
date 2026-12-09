package cli

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// A table's last column, ABOUT, says what a row is in as many words as
// were written: it gets what the other columns leave of the terminal's
// width, one line cut to it, so no row wraps, and a row expanded shows the
// whole of it in that column alone, the rows after it moved down.

// aboutWidth is the ABOUT column's width where the terminal's is not known.
const aboutWidth = 100

// locationWidth is the most a LOCATION column takes of the terminal's
// width; a longer location is cut from its start, as its end names it.
const locationWidth = 45

// repoLocation is where a repository is, for a LOCATION column: its
// checkout on the host, under ~ where it is there, else its forge address.
// whole is all of it a row expanded shows: the checkout's forge address
// too, as the column shows the checkout alone.
func repoLocation(dir, forge string) (shown string, whole []string) {
	if dir == "" {
		return forge, []string{forge}
	}
	dir = tildePath(dir)
	if forge == "" {
		return dir, []string{dir}
	}
	return dir, []string{dir, forge}
}

// locationCell is a location as its column shows it on one line: dimmed,
// cut from its start to locationWidth.
func locationCell(location string) string {
	if w := ansi.StringWidth(location); w > locationWidth {
		location = "…" + ansi.TruncateLeft(location, w-locationWidth+1, "")
	}
	return portHelp.Render(location)
}

// fitAbout puts long, the ABOUT of each row after the header, into the
// table's last column, expanded the rows it says; starts are where each
// row's lines begin among the lines after the header. under, when set,
// is what a row expanded shows in another column, col: each line wrapped
// to that column's width, dimmed, in place of its one line.
func fitAbout(table [][]string, long []string, expanded func(int) bool, width int, under ...func(k int) (col int, lines []string)) ([][]string, []int) {
	room := aboutRoom(table, width)
	last := len(table[0]) - 1
	starts := make([]int, len(long))
	out := [][]string{table[0]}
	for k, about := range long {
		starts[k] = len(out) - 1
		row := table[k+1]
		if !expanded(k) {
			row[last] = ansi.Truncate(oneLine(about), room, "…")
			out = append(out, row)
			continue
		}
		cols := map[int][]string{last: aboutLines(about, room)}
		height := len(cols[last])
		for _, u := range under {
			col, lines := u(k)
			if len(lines) == 0 {
				continue
			}
			w := columnWidth(table, col)
			var wrapped []string
			for _, l := range lines {
				for _, part := range strings.Split(ansi.Hardwrap(l, w, true), "\n") {
					wrapped = append(wrapped, portHelp.Render(part))
				}
			}
			cols[col] = wrapped
			height = max(height, len(wrapped))
		}
		for n := range height {
			line := row
			if n > 0 {
				line = make([]string, len(row))
			}
			for col, lines := range cols {
				if n < len(lines) {
					line[col] = lines[n]
				} else if n == 0 {
					line[col] = ""
				}
			}
			out = append(out, line)
		}
	}
	return out, starts
}

// columnWidth is how wide a table's column is: its widest cell.
func columnWidth(table [][]string, col int) int {
	w := 1
	for _, row := range table {
		w = max(w, lipgloss.Width(row[col]))
	}
	return w
}

// aboutWindow is which lines after the header show, given room for some:
// the cursor's row all of it where it fits, from its first line where it
// does not.
func aboutWindow(starts []int, cursor, lines, room int) (first, end int) {
	if len(starts) == 0 {
		return rowWindow(lines, cursor, room)
	}
	cursor = min(cursor, len(starts)-1)
	at, last := starts[cursor], lines-1
	if cursor+1 < len(starts) {
		last = starts[cursor+1] - 1
	}
	first, end = rowWindow(lines, last, room)
	if at < first {
		first, end = at, min(at+max(room, 1), lines)
	}
	return first, end
}

// aboutRoom is how wide the ABOUT column of a table may be for a line not
// to wrap: the terminal's width less the other columns, the gaps between
// them and the cursor's mark.
func aboutRoom(table [][]string, width int) int {
	if width <= 0 {
		return aboutWidth
	}
	used := 2
	for col := range len(table[0]) - 1 {
		w := 0
		for _, row := range table {
			w = max(w, lipgloss.Width(row[col]))
		}
		used += w + 2
	}
	return max(width-1-used, 20)
}

// aboutLines are what a row is, its paragraphs kept, wrapped to width.
func aboutLines(about string, width int) []string {
	var out []string
	for _, p := range strings.Split(about, "\n") {
		if p = oneLine(p); p == "" {
			continue
		}
		out = append(out, strings.Split(ansi.Wrap(p, width, " "), "\n")...)
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}
