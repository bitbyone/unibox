package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"
)

// listAction is a key of a list and what it does.
type listAction struct {
	key  string
	name string
	help string
	// confirm, when set, is asked before the action, %s the row's ID, or
	// what confirmName says of it.
	confirm     string
	confirmName func(id string) string
	// any is an action that needs no row, such as adding one.
	any bool
}

// listModel is a noun's list at a terminal: a table, one row under the
// cursor, each action bound to a key. It ends with the chosen action, which
// the command carries out as its own subcommand would, and draws the list
// again.
type listModel struct {
	title  string
	header []string
	rows   [][]string
	ids    []string
	// long, when set, is what each row is in full: the last column shows
	// it cut to one line (aboutcol.go), and e shows the whole of the row
	// under the cursor, as expanded keeps by its ID.
	long     []string
	expanded map[string]bool
	// under, when set, is what each row expanded shows in column underCol
	// beside its ABOUT: a repository's checkout and its forge address.
	under    [][]string
	underCol int
	actions  []listAction
	note     string
	cursor   int
	pending  *listAction
	chosen   *listAction
	done     bool
	// ownLeave has leave print what stays, rather than the rows.
	ownLeave bool
	// width and height are the terminal's, once it says them.
	width, height int
	// context stands in the title's corner: where commands work.
	context string
	// tabs stand in the title's place, tab the one shown; another is
	// chosen as the action "tab:N", whose list the command builds anew.
	tabs []string
	tab  int
	// query narrows the rows to those it matches, fuzzily, typed after /
	// while filtering.
	query     string
	filtering bool
	// reload, when set, reads the rows again every reloadEvery while the
	// list is shown, for what changes on its own, such as the hosts a
	// sandbox was refused.
	reload  func() (listModel, error)
	reloads *reloads
}

// reloadEvery is how often a list with reload reads its rows again.
const reloadEvery = 3 * time.Second

// reloads keeps a list's reading in the background from overlapping
// what follows it: an action changes what reload reads, so once the list
// ends, a reading under way is waited for and no other starts.
type reloads struct {
	mu      sync.Mutex
	stopped bool
}

func (r *reloads) stop() {
	r.mu.Lock()
	r.stopped = true
	r.mu.Unlock()
}

type reloadTick struct{}

type reloaded struct {
	m   listModel
	err error
}

func (m listModel) nextReload() tea.Cmd {
	if m.reload == nil {
		return nil
	}
	return tea.Tick(reloadEvery, func(time.Time) tea.Msg { return reloadTick{} })
}

func (m listModel) readAgain() tea.Cmd {
	reload, r := m.reload, m.reloads
	return func() tea.Msg {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.stopped {
			return nil
		}
		fresh, err := reload()
		return reloaded{fresh, err}
	}
}

// takeRows takes a fresh reading's rows, keeping the cursor on the row it
// was on, and the filter, the question asked and the note as they are.
func (m listModel) takeRows(fresh listModel) listModel {
	at := m.id()
	m.title, m.header, m.rows, m.ids, m.long = fresh.title, fresh.header, fresh.rows, fresh.ids, fresh.long
	if i := slices.Index(m.ids, at); i >= 0 {
		m.cursor = max(slices.Index(m.visible(), i), 0)
	}
	m.cursor = min(m.cursor, max(len(m.visible())-1, 0))
	return m
}

// visible are the indexes of the rows the query leaves, the best match
// first; all of them with none typed.
func (m listModel) visible() []int {
	texts := make([]string, len(m.rows))
	for i, r := range m.rows {
		texts[i] = strings.Join(r, " ")
	}
	return fuzzyFilter(m.query, texts)
}

// filter takes a key while the query is typed.
func (m listModel) filter(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.Type {
	case tea.KeyCtrlC:
		m.done = true
		return m, tea.Quit
	case tea.KeyEsc, tea.KeyEnter:
		// Either keeps the filter: esc again clears it, and a third leaves.
		m.filtering = false
	case tea.KeyBackspace:
		if r := []rune(m.query); len(r) > 0 {
			m.query, m.cursor = string(r[:len(r)-1]), 0
		}
	case tea.KeyUp:
		m.cursor = max(m.cursor-1, 0)
	case tea.KeyDown:
		m.cursor = min(m.cursor+1, max(len(m.visible())-1, 0))
	case tea.KeySpace:
		m.query, m.cursor = m.query+" ", 0
	case tea.KeyRunes:
		m.query, m.cursor = m.query+string(key.Runes), 0
	}
	return m, nil
}

func (m listModel) Init() tea.Cmd { return m.nextReload() }

func (m listModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case reloadTick:
		if m.chosen != nil || m.done {
			return m, nil
		}
		// While a question about a row waits for its answer, the rows stay
		// as they were asked about.
		if m.pending != nil {
			return m, m.nextReload()
		}
		return m, m.readAgain()
	case reloaded:
		// A reading that failed leaves the rows as they were; the next may
		// not.
		if msg.err == nil && m.pending == nil {
			m = m.takeRows(msg.m)
		}
		return m, m.nextReload()
	}
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	if m.pending != nil {
		a := m.pending
		m.pending = nil
		if key.String() == "y" {
			m.chosen = a
			return m, tea.Quit
		}
		return m, nil
	}
	if m.filtering {
		return m.filter(key)
	}
	switch key.String() {
	case "esc":
		if m.query != "" {
			m.query, m.cursor = "", 0
			return m, nil
		}
		m.done = true
		return m, tea.Quit
	case "ctrl+c", "q":
		m.done = true
		return m, tea.Quit
	case "/":
		m.filtering = true
		return m, nil
	case "up", "k":
		m.cursor = max(m.cursor-1, 0)
		return m, nil
	case "down", "j":
		m.cursor = min(m.cursor+1, max(len(m.visible())-1, 0))
		return m, nil
	case "e":
		if m.long == nil {
			break
		}
		if id := m.id(); id != "" {
			m.expanded = maps.Clone(m.expanded)
			if m.expanded == nil {
				m.expanded = map[string]bool{}
			}
			m.expanded[id] = !m.expanded[id]
		}
		return m, nil
	case "left", "h", "shift+tab", "right", "l", "tab":
		if len(m.tabs) < 2 {
			break
		}
		step := 1
		if k := key.String(); k == "left" || k == "h" || k == "shift+tab" {
			step = len(m.tabs) - 1
		}
		m.chosen = &listAction{name: fmt.Sprintf("tab:%d", (m.tab+step)%len(m.tabs)), any: true}
		return m, tea.Quit
	}
	for i, a := range m.actions {
		if a.key != key.String() || (!a.any && len(m.visible()) == 0) {
			continue
		}
		if a.confirm != "" {
			m.pending = &m.actions[i]
			return m, nil
		}
		m.chosen = &m.actions[i]
		return m, tea.Quit
	}
	return m, nil
}

// id is the ID of the row under the cursor, "" with none.
func (m listModel) id() string {
	if v := m.visible(); m.cursor < len(v) && v[m.cursor] < len(m.ids) {
		return m.ids[v[m.cursor]]
	}
	return ""
}

// View draws the list to fit the terminal: a line longer than it would
// wrap, and the list would no longer be drawn over in place, so a line is
// cut; rows beyond the room listRoom gives scroll with the cursor.
func (m listModel) View() string {
	if m.chosen != nil || m.done {
		return ""
	}
	var foot []string
	switch {
	case m.pending != nil:
		name := m.id()
		if m.pending.confirmName != nil {
			name = m.pending.confirmName(name)
		}
		foot = []string{fmt.Sprintf(m.pending.confirm+" [y/N]", name)}
	case m.filtering:
		foot = helpLines(m.width, "↑/↓", "move", "enter/esc", "keep the filter")
	default:
		if m.note != "" {
			foot = strings.Split(m.note, "\n")
		}
		help := []string{"↑/↓ j/k", "move", "/", "filter"}
		if m.query != "" {
			help = append(help, "esc", "clear filter")
		}
		if len(m.tabs) > 1 {
			help = append(help, "←/→ h/l", "tab")
		}
		if m.long != nil {
			help = append(help, "e", "expand")
		}
		for _, a := range m.actions {
			help = append(help, displayKey(a.key), a.help)
		}
		foot = append(foot, helpLines(m.width, append(help, "q", "quit")...)...)
	}
	title := listTitle.Render(m.title)
	if len(m.tabs) > 0 {
		title = tabBar(m.tabs, m.tab)
	}
	lines := []string{titleLine(title, m.context, m.width), noticeLine(m.width)}
	visible := m.visible()
	if m.filtering || m.query != "" {
		typing := ""
		if m.filtering {
			typing = "_"
		}
		lines = append(lines, cursorMark()+"/"+m.query+typing+"  "+portHelp.Render(fmt.Sprintf("%d of %d", len(visible), len(m.rows))), "")
	}
	switch {
	case len(m.rows) == 0:
		lines = append(lines, portHelp.Render("  nothing yet"))
	case len(visible) == 0:
		lines = append(lines, portHelp.Render("  nothing matches"))
	default:
		shown := [][]string{m.header}
		for _, i := range visible {
			shown = append(shown, slices.Clone(m.rows[i]))
		}
		var starts []int
		at := m.cursor
		if m.long != nil {
			long := make([]string, len(visible))
			for k, i := range visible {
				long[k] = m.long[i]
			}
			var under []func(int) (int, []string)
			if m.under != nil {
				under = append(under, func(k int) (int, []string) { return m.underCol, m.under[visible[k]] })
			}
			shown, starts = fitAbout(shown, long, func(k int) bool { return m.expanded[m.ids[visible[k]]] }, m.width, under...)
			at = starts[min(m.cursor, len(starts)-1)]
		}
		table := strings.Split(strings.TrimSuffix(drawTable(shown, at), "\n"), "\n")
		rows := table[1:]
		// The title, the filter, the header, the lines of how many more,
		// the blank one, the keys and the line the cursor is left on take
		// the rest.
		first, end := aboutWindow(starts, m.cursor, len(rows), listRoom(m.height, len(lines)+len(foot)+5))
		lines = append(append(lines, table[0]), scrolled(rows[first:end], first, end, len(rows))...)
	}
	lines = append(append(lines, ""), foot...)
	if m.width > 0 {
		for i, l := range lines {
			lines[i] = ansi.Truncate(l, m.width-1, "…")
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

func displayKey(k string) string {
	if k == " " {
		return "space"
	}
	return k
}

// runList shows a list until an action is chosen or it is left; nil is
// left. The model it ends with says where its cursor and filter were.
func (o *options) runList(cmd *cobra.Command, m listModel) (*listAction, listModel, error) {
	m.cursor = min(m.cursor, max(len(m.visible())-1, 0))
	m.context = o.contextCorner()
	if m.reload != nil {
		m.reloads = &reloads{}
	}
	lipgloss.HasDarkBackground()
	out, err := tea.NewProgram(m, tea.WithInput(o.input), tea.WithOutput(o.log), tea.WithContext(cmd.Context())).Run()
	if m.reloads != nil {
		m.reloads.stop()
	}
	if err != nil {
		return nil, m, err
	}
	done := out.(listModel)
	return done.chosen, done, nil
}

// actList draws a list again after each action, at the row it was on and
// with the filter it had, with what the action said, until it is left;
// then the list stays as the noun's ls prints it - the rows just read, not
// read again - or, with none or a leave of its own, leave says where
// things stand.
func (o *options) actList(cmd *cobra.Command, build func() (listModel, error), act func(action, id string) (string, error), leave func() error) error {
	note, at, query := "", "", ""
	var expanded map[string]bool
	for {
		var m listModel
		err := o.waiting("reading", func() (err error) {
			m, err = build()
			return err
		})
		if err != nil {
			return err
		}
		m.note, m.query, m.expanded = note, query, expanded
		if i := slices.Index(m.ids, at); i >= 0 {
			m.cursor = max(slices.Index(m.visible(), i), 0)
		}
		a, done, err := o.runList(cmd, m)
		if err != nil {
			return err
		}
		if a == nil {
			if len(m.rows) == 0 || m.ownLeave {
				return leave()
			}
			return o.printRows(m)
		}
		at, query, expanded = done.id(), done.query, done.expanded
		id := at
		note, err = act(a.name, id)
		if errors.Is(err, errCancelled) {
			note, err = "", nil
		}
		if err != nil {
			note = portErr.Render(err.Error())
		}
		if note == errListDone {
			return nil
		}
	}
}

// errListDone, said by an action, ends the list: the action took the
// terminal or printed what is to stay.
const errListDone = "\x00done"

// teeStep runs a command of unibox as a list's action on the terminal, as
// runStep does - it may ask there - and gives what it said on its output,
// a line, for the list to show under it once it is drawn again.
func (o *options) teeStep(cmd *cobra.Command, args ...string) (string, error) {
	var said bytes.Buffer
	out := o.output
	o.output = io.MultiWriter(out, &said)
	defer func() { o.output = out }()
	err := o.runStep(cmd, args...)
	lines := []string{}
	for _, l := range strings.Split(said.String(), "\n") {
		if l = strings.TrimSpace(ansi.Strip(l)); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, " · "), err
}

// quietStep runs a command of unibox as a list's action, keeping what it
// says, which would land among the list's lines, and gives its last line.
func (o *options) quietStep(cmd *cobra.Command, args ...string) (string, error) {
	var said bytes.Buffer
	err := o.waiting("working", func() error {
		out, log, mlog := o.output, o.log, o.manager.Log
		o.output, o.log, o.manager.Log = &said, &said, &said
		yes := o.yes
		// What a list asks is asked before the step.
		o.yes = true
		defer func() { o.output, o.log, o.manager.Log, o.yes = out, log, mlog, yes }()
		return o.runStep(cmd, args...)
	})
	return lastLine(said.String()), err
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// printRows prints a list's rows as its ls does.
func (o *options) printRows(m listModel) error {
	w := tabwriter.NewWriter(o.output, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, strings.Join(m.header, "\t"))
	for _, r := range m.rows {
		cells := make([]string, len(r))
		for i, c := range r {
			cells[i] = ansi.Strip(c)
		}
		fmt.Fprintln(w, strings.Join(cells, "\t"))
	}
	return w.Flush()
}

// tabBar draws tabs in a row, the one shown as a list's title is.
func tabBar(tabs []string, shown int) string {
	out := make([]string, len(tabs))
	for i, t := range tabs {
		if i == shown {
			out[i] = listTitle.Render("[" + t + "]")
		} else {
			out[i] = portHelp.Render(" " + t + " ")
		}
	}
	return strings.Join(out, " ")
}
