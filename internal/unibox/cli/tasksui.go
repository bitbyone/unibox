package cli

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/tobola/unibox/internal/unibox/api"
)

// taskRow is a task as the list shows it, with what its sandbox offers.
type taskRow struct {
	api.Task
	sessions int
	agents   []string
}

// taskAction is what a person chose to do with a task; the list ends for
// it, as resuming a task takes the terminal.
type taskAction struct {
	kind  string // resume, shell, repos, new, rename, lock, remove, force-remove
	task  api.Task
	agent string
}

const (
	tasksList = iota
	tasksAgent
	tasksRemove
	// tasksRemoveFailed says why a removal failed, and offers to force it;
	// tasksForce asks for the word that forces it.
	tasksRemoveFailed
	tasksForce
	// tasksLocked says a locked task is not removed.
	tasksLocked
)

// forceWord is what the person types to remove a task with its work.
const forceWord = "force"

// tasksModel is unibox task and unibox resume at a terminal: the tasks,
// one to a line, each acted on by a key.
type tasksModel struct {
	rows   []taskRow
	cursor int
	mode   int
	agent  int
	chosen *taskAction
	done   bool
	// width and height are the terminal's: the keys and repositories are
	// wrapped to the one, the tasks scroll within the other.
	width, height int
	// context stands in the title's corner: where commands work.
	context string
	// removeErr is why the last removal of the task under the cursor
	// failed, and typed what is typed to force it.
	removeErr, typed string
	// tabs are All and each sandbox, tab the one shown, tabMark the
	// context's; all are every sandbox's tasks, rows the tab's, tabIDs
	// the sandbox of each tab, "" for All.
	tabs         []string
	tab, tabMark int
	all          []taskRow
	tabIDs       []string
}

func (m tasksModel) Init() tea.Cmd { return nil }

func (m tasksModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if size, ok := msg.(tea.WindowSizeMsg); ok {
		m.width, m.height = size.Width, size.Height
		return m, nil
	}
	key, ok := msg.(tea.KeyMsg)
	if ok && m.mode == tasksList {
		if to := tabKey(key.String(), len(m.tabs), m.tab, true); to >= 0 {
			m.tab, m.cursor = to, 0
			m.rows = m.tabRows()
			return m, nil
		}
	}
	if !ok || len(m.rows) == 0 {
		if ok && (len(m.tabs) < 2 || key.String() == "q" || key.String() == "esc" || key.String() == "ctrl+c") {
			m.done = true
			return m, tea.Quit
		}
		return m, nil
	}
	row := m.rows[m.cursor]
	choose := func(kind, agent string) (tea.Model, tea.Cmd) {
		m.chosen = &taskAction{kind: kind, task: row.Task, agent: agent}
		return m, tea.Quit
	}
	if key.String() == "ctrl+c" {
		m.done = true
		return m, tea.Quit
	}
	switch m.mode {
	case tasksAgent:
		switch key.String() {
		case "left", "h":
			m.agent = max(m.agent-1, 0)
		case "right", "l":
			m.agent = min(m.agent+1, len(row.agents)-1)
		case "enter":
			return choose("resume", row.agents[m.agent])
		case "esc", "q":
			m.mode = tasksList
		}
	case tasksLocked:
		m.mode = tasksList
	case tasksRemove:
		if key.String() == "y" {
			return choose("remove", "")
		}
		m.mode = tasksList
	case tasksRemoveFailed:
		switch key.String() {
		case "f":
			m.mode, m.typed = tasksForce, ""
		case "enter", "esc", "q":
			m.mode, m.removeErr = tasksList, ""
		}
	case tasksForce:
		switch key.Type {
		case tea.KeyEnter:
			if m.typed == forceWord {
				return choose("force-remove", "")
			}
			m.typed = ""
		case tea.KeyEsc:
			m.mode, m.removeErr = tasksList, ""
		case tea.KeyBackspace:
			if m.typed != "" {
				m.typed = m.typed[:len(m.typed)-1]
			}
		case tea.KeyRunes, tea.KeySpace:
			m.typed += string(key.Runes)
		}
	default:
		switch key.String() {
		case "q", "esc":
			m.done = true
			return m, tea.Quit
		case "up", "k":
			m.cursor = max(m.cursor-1, 0)
		case "down", "j":
			m.cursor = min(m.cursor+1, len(m.rows)-1)
		case "enter":
			return choose("resume", "")
		case "r":
			return choose("repos", "")
		case "u":
			return choose("unrepo", "")
		case "t":
			return choose("new", "")
		case "s":
			return choose("shell", "")
		case "n":
			return choose("rename", "")
		case "p":
			return choose("lock", "")
		case "d", "x":
			if row.Locked {
				m.mode, m.removeErr = tasksLocked, ""
				break
			}
			m.mode = tasksRemove
		case "a":
			if len(row.agents) > 0 {
				m.mode, m.agent = tasksAgent, 0
				for i, a := range row.agents {
					if a == row.Agent {
						m.agent = i
					}
				}
			}
		}
	}
	return m, nil
}

var taskPicked = lipgloss.NewStyle().Reverse(true)

func (m tasksModel) View() string {
	if m.chosen != nil || m.done {
		return ""
	}

	var b strings.Builder
	b.WriteString(titleLine(tabsTitle("Tasks", m.tabs, m.tab, m.tabMark-1, m.width, m.context), m.context, m.width) + "\n" + noticeLine(m.width) + "\n")
	if len(m.rows) == 0 {
		b.WriteString("\n" + portHelp.Render("  no tasks in this sandbox") + "\n\n" + strings.Join(helpLines(m.width, "←/→ h/l", "tab", "q", "quit"), "\n") + "\n")
		return b.String()
	}
	cols := [][]string{{"TASK", "SANDBOX", "AGENT", "STATE", "USED", "CREATED", "SESSIONS", "REPOSITORIES"}}
	for _, r := range m.rows {
		name := r.ID
		if r.Alias != "" {
			name = r.Alias + " (" + r.ID + ")"
		}
		style := taskName
		if r.Locked {
			// Red: kept from removal until it is unlocked.
			style = taskLocked
		}
		repos := []string{}
		for _, repo := range r.Repositories {
			kind, where := repoWhere(repo)
			repos = append(repos, repo.Name+"@"+branchName.Render(cmp.Or(repo.Branch, "default"))+"\t"+kind+": "+where)
		}
		cols = append(cols, []string{style.Render(name), r.Sandbox, cmp.Or(r.Agent, "-"), taskState(r.Task), taskUsedText(r.Task, r.sessions), ago(r.Created), fmt.Sprint(r.sessions), strings.Join(repos, "\n")})
	}
	row := m.rows[m.cursor]
	var foot []string
	switch m.mode {
	case tasksAgent:
		agents := []string{}
		for i, a := range row.agents {
			if i == m.agent {
				a = taskPicked.Render(" " + a + " ")
			} else {
				a = " " + a + " "
			}
			agents = append(agents, a)
		}
		foot = append([]string{fmt.Sprintf("Resume %s with %s", cmp.Or(row.Alias, row.ID), strings.Join(agents, ""))}, helpLines(m.width, "←/→ h/l", "agent", "enter", "resume", "esc", "back")...)
	case tasksRemove:
		foot = []string{fmt.Sprintf("Remove task %s from sandbox %s? [y/N]", cmp.Or(row.Alias, row.ID), row.Sandbox)}
	case tasksLocked:
		foot = append(wrapped(portErr.Render("Task "+cmp.Or(row.Alias, row.ID)+" is locked, kept from removal; p unlocks it"), m.width),
			helpLines(m.width, "any key", "back")...)
	case tasksRemoveFailed:
		foot = append(wrapped(portErr.Render("Task "+cmp.Or(row.Alias, row.ID)+" was not removed: "+m.removeErr), m.width),
			helpLines(m.width, "enter/esc", "ok", "f", "force: remove it with its work")...)
	case tasksForce:
		foot = append(wrapped(portErr.Render("Task "+cmp.Or(row.Alias, row.ID)+" was not removed: "+m.removeErr), m.width),
			fmt.Sprintf("Write '%s' to delete it, with its work: %s█", forceWord, m.typed))
		foot = append(foot, helpLines(m.width, "enter", "delete", "esc", "back")...)
	default:
		keys := []string{}
		if len(m.tabs) > 1 {
			keys = append(keys, "←/→ h/l", "tab")
		}
		foot = helpLines(m.width, append(keys, "enter", "resume", "t", "new task", "a", "attach agent", "r", "add repos", "u", "remove a repo", "s", "shell", "n", "rename", "p", lockWord(row.Locked), "d", "remove", "q", "quit")...)
	}
	header, blocks := tallTable(cols, m.cursor, m.width)
	heights := []int{}
	for _, bl := range blocks {
		heights = append(heights, len(bl))
	}
	// The title, the header, the lines of how many more, the blank one,
	// the keys and the line the cursor is left on take the rest.
	first, end := blockWindow(heights, m.cursor, 0, listRoom(m.height, len(foot)+7))
	b.WriteString(header + "\n")
	if l := moreAbove(first); l != "" {
		b.WriteString(l + "\n")
	}
	for i := first; i < end; i++ {
		b.WriteString(strings.Join(blocks[i], "\n") + "\n")
	}
	if l := moreBelow(first, end, len(blocks)); l != "" {
		b.WriteString(l + "\n")
	}
	b.WriteString("\n" + strings.Join(foot, "\n") + "\n")
	return b.String()
}

// repoWhere says how a task holds a repository and from where: mounted
// from a directory of the host, which the agent writes into, or cloned in
// the sandbox, from the host's checkout or from the forge.
func repoWhere(r api.Repository) (kind, where string) {
	switch {
	case r.Mounted:
		return "mount", tildePath(r.HostPath)
	case r.HostPath != "":
		return "clone", tildePath(r.HostPath)
	}
	return "clone", cmp.Or(r.URL, "-")
}

// tallTable draws a table whose last column's cells may hold several
// lines, each wrapped to the room the terminal leaves it - width 0 is one
// that has not said its width: its header, and each row's lines. A line's
// part after a tab, where a repository is from, goes on a line of its own
// beneath it when the two do not fit, so a path is not broken where it
// starts; it is wrapped as plain text and painted after, so its colour
// holds on every line it takes.
func tallTable(cols [][]string, cursor, width int) (header string, rows [][]string) {
	last := len(cols[0]) - 1
	widths := make([]int, last)
	for _, c := range cols {
		for i, v := range c[:last] {
			widths[i] = max(widths[i], lipgloss.Width(v))
		}
	}
	room := 0
	if width > 0 {
		// The cursor's mark and the gaps between the columns take the rest.
		room = width - 1 - 2 - 2*last
		for _, w := range widths {
			room -= w
		}
		// Too narrow to wrap into, the terminal cuts the line instead.
		if room < 20 {
			room = 0
		}
	}
	cells := make([][]string, len(cols))
	for n, c := range cols {
		for _, l := range strings.Split(c[last], "\n") {
			head, tail, split := strings.Cut(l, "\t")
			switch {
			case !split:
				if room > 0 && lipgloss.Width(l) > room {
					l = ansi.Wrap(l, room, "/ ")
				}
				cells[n] = append(cells[n], strings.Split(l, "\n")...)
			case room == 0 || lipgloss.Width(head)+2+lipgloss.Width(tail) <= room:
				cells[n] = append(cells[n], head+"  "+paintWhere([]string{tail})[0])
			default:
				cells[n] = append(cells[n], head)
				for _, t := range paintWhere(strings.Split(ansi.Wrap(tail, room-2, "/ "), "\n")) {
					cells[n] = append(cells[n], "  "+t)
				}
			}
		}
	}
	rows = make([][]string, len(cols)-1)
	for n, c := range cols {
		for k, more := range cells[n] {
			parts := []string{}
			for i, v := range c[:last] {
				if k > 0 {
					v = ""
				}
				parts = append(parts, v+strings.Repeat(" ", widths[i]-lipgloss.Width(v)))
			}
			parts = append(parts, more)
			if n-1 == cursor {
				// Each cell bold on its own, as drawTable has it.
				for i, v := range parts {
					parts[i] = portCursor.Render(v)
				}
			}
			line := strings.TrimRight(strings.Join(parts, "  "), " ")
			switch {
			case n == 0:
				line = "  " + portHelp.Render(line)
			case n-1 == cursor && k == 0:
				line = cursorMark() + line
			default:
				line = "  " + line
			}
			if n == 0 {
				header = line
			} else {
				rows[n-1] = append(rows[n-1], line)
			}
		}
	}
	return header, rows
}

// paintWhere colours where a repository is from, as "kind: path" wrapped
// into pieces: a mount orange and its path a lighter orange, as the agent
// writes into it; a clone and its address in two greys. The path's colour
// is on every piece.
func paintWhere(pieces []string) []string {
	out := make([]string, len(pieces))
	kind, path := repoMount, mountPath
	if !strings.HasPrefix(pieces[0], "mount:") {
		kind, path = portHelp, clonePath
	}
	for i, p := range pieces {
		if i == 0 {
			k, rest, _ := strings.Cut(p, ":")
			out[i] = kind.Render(k+":") + path.Render(rest)
			continue
		}
		out[i] = path.Render(p)
	}
	return out
}

// drawTable draws a list's columns, its first row the header, the row
// under the cursor marked.
func drawTable(cols [][]string, cursor int) string {
	widths := make([]int, len(cols[0]))
	for _, c := range cols {
		if isRawRow(c) {
			continue
		}
		for i, v := range c {
			widths[i] = max(widths[i], lipgloss.Width(v))
		}
	}
	var b strings.Builder
	for n, c := range cols {
		if isRawRow(c) {
			b.WriteString("  " + strings.TrimPrefix(c[0], rawRow) + "\n")
			continue
		}
		cells := []string{}
		for i, v := range c {
			cells = append(cells, v+strings.Repeat(" ", widths[i]-lipgloss.Width(v)))
		}
		if n-1 == cursor {
			// Each cell bold on its own: a cell of its own colour ends
			// its style, and with it a bold the whole line would share.
			for i, v := range cells {
				cells[i] = portCursor.Render(v)
			}
		}
		line := strings.TrimRight(strings.Join(cells, "  "), " ")
		switch {
		case n == 0:
			line = "  " + portHelp.Render(line)
		case n-1 == cursor:
			line = cursorMark() + line
		default:
			line = "  " + line
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// wrapped is text cut into lines the terminal's width, or one line where
// the width is not known.
func wrapped(text string, width int) []string {
	if width <= 0 {
		return []string{text}
	}
	return strings.Split(ansi.Wrap(text, width-1, " "), "\n")
}

// lockWord is what l does to the task under the cursor.
func lockWord(locked bool) string {
	if locked {
		return "unlock"
	}
	return "lock"
}

// tabRows are the tasks of the tab shown: every sandbox's on All.
func (m tasksModel) tabRows() []taskRow {
	if m.all == nil || m.tab >= len(m.tabIDs) || m.tabIDs[m.tab] == "" {
		if m.all == nil {
			return m.rows
		}
		return m.all
	}
	return slices.DeleteFunc(slices.Clone(m.all), func(r taskRow) bool { return r.Sandbox != m.tabIDs[m.tab] })
}
