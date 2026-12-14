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

// rawRow starts the one cell of a table's row that is a line of its own,
// across the columns, as an expanded row's block is.
const rawRow = "\x1f"

func isRawRow(row []string) bool { return len(row) == 1 && strings.HasPrefix(row[0], rawRow) }

// fitAbout cuts each row's ABOUT, the table's last column, to one line of
// the room the other columns leave, so no row wraps. A row expanded is
// followed by a block across the terminal's width, set off by a bar: what
// under says of it - a repository's checkout and address, a skill's
// source - then the whole of its ABOUT, paragraph by paragraph. starts
// are where each row's lines begin among the lines after the header.
func fitAbout(table [][]string, long []string, expanded func(int) bool, width int, under ...func(k int) []string) ([][]string, []int) {
	room := aboutRoom(table, width)
	last := len(table[0]) - 1
	block := aboutWidth
	if width > 0 {
		block = max(width-1-2-len(blockBar), 20)
	}
	starts := make([]int, len(long))
	out := [][]string{table[0]}
	for k, about := range long {
		starts[k] = len(out) - 1
		row := table[k+1]
		row[last] = ansi.Truncate(oneLine(about), room, "…")
		out = append(out, row)
		if !expanded(k) {
			continue
		}
		var lines []string
		for _, u := range under {
			for _, l := range u(k) {
				for _, part := range strings.Split(ansi.Wrap(l, block, " /"), "\n") {
					lines = append(lines, portHelp.Render(part))
				}
			}
		}
		if text := paragraphs(about, block); len(text) > 0 {
			if len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, text...)
		}
		for _, l := range lines {
			out = append(out, []string{rawRow + portHelp.Render(blockBar) + l})
		}
		out = append(out, []string{rawRow})
	}
	return out, starts
}

// blockBar sets off the lines of an expanded row's block.
const blockBar = "   │ "

// paragraphs are a text's paragraphs wrapped to width, a blank line
// between each.
func paragraphs(text string, width int) []string {
	var out []string
	for _, p := range strings.Split(text, "\n") {
		if p = oneLine(p); p == "" {
			continue
		}
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, strings.Split(ansi.Wrap(p, width, " "), "\n")...)
	}
	return out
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
