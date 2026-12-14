package cli

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/tobola/unibox/internal/unibox/api"
)

// sandboxAction is what a person chose to do with a sandbox.
type sandboxAction struct {
	kind    string // tasks, shell, ports, inspect, resources, start, stop, recreate, remove
	sandbox string
	box     api.Sandbox
}

// sandboxesModel is unibox sandbox at a terminal: the sandboxes, one to a
// line, each acted on by a key. What discards something is asked again.
type sandboxesModel struct {
	rows    []api.Sandbox
	cursor  int
	confirm string
	chosen  *sandboxAction
	done    bool
	// width and height are the terminal's: the keys are wrapped to the
	// one, the rows scroll within the other.
	width, height int
	// context stands in the title's corner: where commands work, and
	// current is the sandbox they work in when not told.
	context string
	current string
	// tabs are All and each env, tab the one shown, tabMark the context's;
	// all are every env's sandboxes, rows the tab's, tabIDs the env of
	// each tab, "" for All.
	tabs         []string
	tab, tabMark int
	all          []api.Sandbox
	tabIDs       []string
}

func (m sandboxesModel) Init() tea.Cmd { return nil }

func (m sandboxesModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if size, ok := msg.(tea.WindowSizeMsg); ok {
		m.width, m.height = size.Width, size.Height
		return m, nil
	}
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	if m.confirm == "" {
		if to := tabKey(key.String(), len(m.tabs), m.tab, true); to >= 0 {
			m.tab, m.cursor = to, 0
			if m.all != nil && to < len(m.tabIDs) {
				env := m.tabIDs[to]
				m.rows = slices.DeleteFunc(slices.Clone(m.all), func(b api.Sandbox) bool { return env != "" && b.Env != env })
			}
			return m, nil
		}
	}
	if k := key.String(); k == "ctrl+c" || len(m.rows) == 0 && (len(m.tabs) < 2 || k == "q" || k == "esc") {
		m.done = true
		return m, tea.Quit
	}
	if len(m.rows) == 0 {
		return m, nil
	}
	choose := func(kind string) (tea.Model, tea.Cmd) {
		m.chosen = &sandboxAction{kind: kind, sandbox: m.rows[m.cursor].Name, box: m.rows[m.cursor]}
		return m, tea.Quit
	}
	if m.confirm != "" {
		kind := m.confirm
		m.confirm = ""
		if key.String() == "y" {
			return choose(kind)
		}
		return m, nil
	}
	switch key.String() {
	case "q", "esc":
		m.done = true
		return m, tea.Quit
	case "up", "k":
		m.cursor = max(m.cursor-1, 0)
	case "down", "j":
		m.cursor = min(m.cursor+1, len(m.rows)-1)
	case "enter":
		return choose("tasks")
	case " ":
		return choose("default")
	case "s":
		return choose("shell")
	case "p":
		return choose("ports")
	case "i":
		return choose("inspect")
	case "r":
		return choose("resources")
	case "b":
		return choose("start")
	case "x":
		return choose("stop")
	case "c":
		m.confirm = "recreate"
	case "d":
		m.confirm = "remove"
	}
	return m, nil
}

func (m sandboxesModel) View() string {
	if m.chosen != nil || m.done {
		return ""
	}
	var b strings.Builder
	b.WriteString(titleLine(tabsTitle("Sandboxes", m.tabs, m.tab, m.tabMark-1, m.width, m.context), m.context, m.width) + "\n" + noticeLine(m.width) + "\n")
	if len(m.rows) == 0 {
		b.WriteString("\n" + portHelp.Render("  no sandbox of this env yet; unibox env, c, creates one") + "\n\n" + strings.Join(helpLines(m.width, "←/→ h/l", "tab", "q", "quit"), "\n") + "\n")
		return b.String()
	}
	cols := [][]string{{"SANDBOX", "ENV", "AGENT", "STATE", "TASKS", "SESSIONS"}}
	for _, r := range m.rows {
		state := r.State
		if state == "running" {
			// Started to run until stopped, it runs with no session.
			if r.KeepRunning {
				state += " (kept)"
			}
			state = portOn.Render(state)
		}
		name := r.Name
		if name == m.current {
			name = portOn.Render(name + " (default)")
		}
		cols = append(cols, []string{name, r.Env, cmp.Or(r.Agent, "-"), state, fmt.Sprint(len(r.Tasks)), fmt.Sprint(len(r.Runs))})
	}
	name := m.rows[m.cursor].Name
	var foot []string
	switch m.confirm {
	case "recreate":
		foot = []string{fmt.Sprintf("Recreate sandbox %s and discard what it holds outside its tasks? [y/N]", name)}
	case "remove":
		foot = []string{fmt.Sprintf("Remove sandbox %s? [y/N]", name)}
	default:
		keys := []string{"↑/↓ j/k", "move"}
		if len(m.tabs) > 1 {
			keys = append(keys, "←/→ h/l", "tab")
		}
		foot = helpLines(m.width, append(keys, "enter", "tasks", "space", "make default", "s", "shell", "p", "ports", "i", "inspect", "r", "resources", "b", "keep running", "x", "stop", "c", "recreate", "d", "remove", "q", "quit")...)
	}
	table := strings.Split(strings.TrimSuffix(drawTable(cols, m.cursor), "\n"), "\n")
	// The title, the header, the lines of how many more, the blank one,
	// the keys and the line the cursor is left on take the rest.
	first, end := rowWindow(len(table)-1, m.cursor, listRoom(m.height, len(foot)+7))
	b.WriteString(table[0] + "\n" + strings.Join(scrolled(table[1+first:1+end], first, end, len(table)-1), "\n") + "\n")
	b.WriteString("\n" + strings.Join(foot, "\n") + "\n")
	return b.String()
}
