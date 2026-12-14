package cli

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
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
	// inPlace is an action that asks nothing more: it runs while the list
	// stays drawn, whose rows are then read again, rather than ending the
	// list and drawing it anew, which the terminal shows as a flicker.
	inPlace bool
}

// listModel is a noun's list at a terminal: a table, one row under the
// cursor, each action bound to a key. It ends with the chosen action, which
// the command carries out as its own subcommand would, and draws the list
// again.
type listModel struct {
	title string
	// sub is said dimly under the title: what the list leaves out, such
	// as the hosts the env's kits allow.
	sub    string
	header []string
	rows   [][]string
	ids    []string
	// long, when set, is what each row is in full: the last column shows
	// it cut to one line (aboutcol.go), and e shows the whole of the row
	// under the cursor, as expanded keeps by its ID.
	long     []string
	expanded map[string]bool
	// under, when set, is what each row expanded shows above its ABOUT
	// in full: a repository's checkout and its forge address, a skill's
	// source.
	under   [][]string
	actions []listAction
	note    string
	cursor  int
	pending *listAction
	chosen  *listAction
	done    bool
	// width and height are the terminal's, once it says them.
	width, height int
	// context stands in the title's corner: where commands work.
	context string
	// tabs stand in the title's place, tab the one shown; another is
	// chosen as the action "tab:N", whose list the command builds anew.
	// tabMark is the context's tab, plus one; 0 marks none.
	tabs    []string
	tab     int
	tabMark int
	// upper, when set, says of each row whether it stands in the upper of
	// two panels, as unibox task new sets what is picked above what is
	// not: installed above what may be installed. upperLabel and
	// lowerLabel name the panels, upperEmpty says what an empty upper one
	// means. The upper panel shows all of its rows whatever the filter,
	// which searches the lower one; above says the cursor is in the upper
	// one, where top is its row, cursor the lower one's.
	upper                              []bool
	upperLabel, lowerLabel, upperEmpty string
	above                              bool
	top                                int
	// pickable lists take rows by space into an upper panel of their own,
	// picked, which an action taken in it acts on whole - the hosts to
	// allow at once - while one taken in the lower one acts on its row.
	pickable bool
	picked   map[string]bool
	// group, when set, names the layer each row comes from - this env,
	// its env repo, every env - under a heading of its own, the rows
	// given in the order the groups stand. wide says of a row that it is
	// inherited from a wider layer with no say of this one's, which v
	// hides while narrow, to see what is the env's own; narrowWhat says
	// what is left then, as "this env".
	group      []string
	wide       []bool
	narrow     bool
	narrowWhat string
	// tabLoad, when set, reads another tab's list while this one is shown,
	// so turning a tab keeps the list on the terminal: loading says it is
	// read, in a frame of the lines the list took, frame.
	tabLoad func(tab int) (listModel, error)
	loading bool
	frame   int
	// query narrows the rows to those it matches, fuzzily, typed after /
	// while filtering.
	query     string
	filtering bool
	// reload, when set, reads the rows again every reloadEvery while the
	// list is shown, for what changes on its own, such as the hosts a
	// sandbox was refused.
	reload  func() (listModel, error)
	reloads *reloads
	// reloadGen counts the tabs turned: a reading, or the tick before
	// one, of a tab turned from is dropped, and a tab that reads again
	// starts its own.
	reloadGen int
	// run carries out an inPlace action on the tab shown, for the row id
	// or those picked, and reads the list again; working says it runs.
	run     func(tab int, action, id string, picked []string) actedInPlace
	working bool
}

// actedInPlace is what an inPlace action said, and the list read after it.
type actedInPlace struct {
	note   string
	fresh  listModel
	err    error
	picked bool
	// read says fresh is the list read after, empty or not.
	read bool
}

// tabLoaded is a tab's list, read while another was shown.
type tabLoaded struct {
	tab int
	m   listModel
	err error
}

// withTab takes a tab's list into this one, keeping what is the
// terminal's and the person's: the size, the tabs, the filter and the
// view.
func (m listModel) withTab(t listModel) listModel {
	t.width, t.height, t.context = m.width, m.height, m.context
	t.tabs, t.tab, t.tabMark, t.tabLoad = m.tabs, m.tab, m.tabMark, m.tabLoad
	t.query, t.filtering, t.expanded = m.query, m.filtering, m.expanded
	if len(m.tabs) > 0 {
		t.title = m.title
	}
	t.narrow = m.narrow && t.wide != nil
	t.reloads, t.reloadGen = m.reloads, m.reloadGen
	t.run = m.run
	t.settle()
	return t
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

type reloadTick struct{ gen int }

type reloaded struct {
	m   listModel
	err error
	gen int
}

func (m listModel) nextReload() tea.Cmd {
	if m.reload == nil {
		return nil
	}
	gen := m.reloadGen
	return tea.Tick(reloadEvery, func(time.Time) tea.Msg { return reloadTick{gen} })
}

func (m listModel) readAgain() tea.Cmd {
	reload, r, gen := m.reload, m.reloads, m.reloadGen
	if reload == nil || r == nil {
		return nil
	}
	return func() tea.Msg {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.stopped {
			return nil
		}
		fresh, err := reload()
		return reloaded{fresh, err, gen}
	}
}

// takeRows takes a fresh reading's rows, keeping the cursor on the row it
// was on, and the filter, the question asked and the note as they are.
// A list in tabs keeps the title the tabs gave it.
func (m listModel) takeRows(fresh listModel) listModel {
	at, above := m.id(), m.above
	if len(m.tabs) == 0 {
		m.title = fresh.title
	}
	m.sub, m.header, m.rows, m.ids, m.long, m.under = fresh.sub, fresh.header, fresh.rows, fresh.ids, fresh.long, fresh.under
	m.group, m.wide = fresh.group, fresh.wide
	// An action may show the list otherwise, with keys of its own.
	if fresh.actions != nil {
		m.actions, m.upperLabel, m.lowerLabel, m.upperEmpty = fresh.actions, fresh.upperLabel, fresh.lowerLabel, fresh.upperEmpty
	}
	if m.pickable {
		m.pickUpper()
	} else {
		m.upper = fresh.upper
	}
	switch i := slices.Index(m.ids, at); {
	case i < 0:
	case above && m.upper != nil && m.upper[i]:
		m.top = max(slices.Index(m.upperRows(), i), 0)
	default:
		m.cursor = max(slices.Index(m.visible(), i), 0)
	}
	m.cursor = min(m.cursor, max(len(m.visible())-1, 0))
	m.settle()
	return m
}

// pickUpper puts the rows picked in the upper panel; with none picked
// the list is one panel again.
func (m *listModel) pickUpper() {
	if len(m.pickedIDs()) == 0 {
		m.upper, m.above = nil, false
		return
	}
	m.upper = make([]bool, len(m.ids))
	for i, id := range m.ids {
		m.upper[i] = m.picked[id]
	}
	m.upperLabel, m.lowerLabel = "picked", "the rest"
}

// pickedIDs are the IDs of the rows picked that the list has, in its
// order.
func (m listModel) pickedIDs() []string {
	ids := []string{}
	for _, id := range m.ids {
		if m.picked[id] {
			ids = append(ids, id)
		}
	}
	return ids
}

// pick takes the row under the cursor into the picked panel, or out of
// it.
func (m listModel) pick() listModel {
	id := m.id()
	if id == "" {
		return m
	}
	picked := maps.Clone(m.picked)
	if picked == nil {
		picked = map[string]bool{}
	}
	if picked[id] {
		delete(picked, id)
	} else {
		picked[id] = true
	}
	m.picked = picked
	m.pickUpper()
	m.settle()
	return m
}

// visible are the indexes of the rows the query leaves, the best match
// first; all of them with none typed.
func (m listModel) visible() []int {
	texts := make([]string, len(m.rows))
	for i, r := range m.rows {
		texts[i] = strings.Join(r, " ")
	}
	found := fuzzyFilter(m.query, texts)
	if m.narrow && m.wide != nil {
		found = slices.DeleteFunc(found, func(i int) bool { return i < len(m.wide) && m.wide[i] })
	}
	if m.group != nil {
		// Each group stands where its first row does, the best match first
		// within it.
		at := map[string]int{}
		for i, g := range m.group {
			if _, seen := at[g]; !seen {
				at[g] = i
			}
		}
		slices.SortStableFunc(found, func(a, b int) int { return cmp.Compare(at[m.group[a]], at[m.group[b]]) })
	}
	if m.upper == nil {
		return found
	}
	return slices.DeleteFunc(found, func(i int) bool { return i < len(m.upper) && m.upper[i] })
}

// upperRows are the rows of the upper panel, in their order.
func (m listModel) upperRows() []int {
	out := []int{}
	for i, up := range m.upper {
		if up && i < len(m.rows) {
			out = append(out, i)
		}
	}
	return out
}

// settle keeps each panel's row among its rows and the cursor in a panel
// with some, the lower one where both have.
func (m *listModel) settle() {
	if m.upper == nil {
		m.above = false
		return
	}
	up, low := len(m.upperRows()), len(m.visible())
	m.top = min(max(m.top, 0), max(up-1, 0))
	m.cursor = min(max(m.cursor, 0), max(low-1, 0))
	switch {
	case m.above && up == 0:
		m.above = false
	case !m.above && low == 0 && up > 0 && m.query == "":
		m.above = true
	}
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
			m.query, m.cursor, m.above = string(r[:len(r)-1]), 0, false
		}
	case tea.KeyUp:
		m.cursor = max(m.cursor-1, 0)
	case tea.KeyDown:
		m.cursor = min(m.cursor+1, max(len(m.visible())-1, 0))
	case tea.KeySpace:
		m.query, m.cursor, m.above = m.query+" ", 0, false
	case tea.KeyRunes:
		m.query, m.cursor, m.above = m.query+string(key.Runes), 0, false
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
		if m.chosen != nil || m.done || msg.gen != m.reloadGen {
			return m, nil
		}
		// While a question about a row waits for its answer, the rows stay
		// as they were asked about.
		if m.pending != nil || m.working {
			return m, m.nextReload()
		}
		return m, m.readAgain()
	case tabLoaded:
		if msg.tab != m.tab {
			return m, nil
		}
		m.loading = false
		if msg.err != nil {
			m.rows, m.ids, m.note = nil, nil, portErr.Render(msg.err.Error())
			return m, nil
		}
		m = m.withTab(msg.m)
		return m, m.nextReload()
	case reloaded:
		if msg.gen != m.reloadGen {
			return m, nil
		}
		// A reading that failed leaves the rows as they were; the next may
		// not.
		if msg.err == nil && m.pending == nil && !m.working {
			m = m.takeRows(msg.m)
		}
		return m, m.nextReload()
	case actedInPlace:
		m.working, m.note = false, msg.note
		if msg.err != nil {
			m.note = portErr.Render(msg.err.Error())
		}
		if msg.read {
			// A row the action moved to the other panel is not followed:
			// the next one is under the cursor, as after any action.
			above, top, cursor := m.above, m.top, m.cursor
			if msg.err == nil && msg.picked {
				m.picked = nil
			}
			panelled := m.upper != nil
			m = m.takeRows(msg.fresh)
			if panelled && m.upper != nil {
				m.above, m.top, m.cursor = above, top, cursor
				m.settle()
			}
		}
		return m, nil
	}
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	if m.loading && key.String() != "ctrl+c" && key.String() != "q" && tabKey(key.String(), len(m.tabs), m.tab, true) < 0 {
		return m, nil
	}
	if m.working {
		// The action runs on; the list takes no key until it is done.
		return m, nil
	}
	if m.pending != nil {
		a := m.pending
		m.pending = nil
		if key.String() == "y" {
			return m.start(a)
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
		switch {
		case m.above:
			m.top = max(m.top-1, 0)
		case m.cursor == 0 && len(m.upperRows()) > 0:
			// Up from the lower panel's first row is the upper one's last.
			m.above, m.top = true, len(m.upperRows())-1
		default:
			m.cursor = max(m.cursor-1, 0)
		}
		return m, nil
	case "down", "j":
		switch {
		case m.above && m.top+1 >= len(m.upperRows()) && len(m.visible()) > 0:
			m.above, m.cursor = false, 0
		case m.above:
			m.top = min(m.top+1, max(len(m.upperRows())-1, 0))
		default:
			m.cursor = min(m.cursor+1, max(len(m.visible())-1, 0))
		}
		return m, nil
	case "v":
		if m.wide == nil {
			break
		}
		m.narrow, m.cursor = !m.narrow, 0
		m.settle()
		return m, nil
	case "1", "2":
		if m.upper == nil {
			break
		}
		m.above = key.String() == "1"
		m.settle()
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
		to := tabKey(key.String(), len(m.tabs), m.tab, true)
		if to < 0 {
			break
		}
		if m.tabLoad != nil {
			// The list stays, its rows a loader, until the tab is read.
			m.frame = strings.Count(m.View(), "\n")
			m.tab, m.loading, m.note = to, true, ""
			m.reloadGen++
			load := m.tabLoad
			return m, func() tea.Msg {
				t, err := load(to)
				return tabLoaded{to, t, err}
			}
		}
		m.chosen = &listAction{name: fmt.Sprintf("tab:%d", to), any: true}
		return m, tea.Quit
	}
	if m.pickable && key.String() == " " {
		return m.pick(), nil
	}
	for i, a := range m.actions {
		if a.key != key.String() || (!a.any && m.id() == "") {
			continue
		}
		if a.confirm != "" {
			m.pending = &m.actions[i]
			return m, nil
		}
		return m.start(&m.actions[i])
	}
	return m, nil
}

// start carries out an action: in place while the list stays drawn, or
// by ending the list for the command to carry it out.
func (m listModel) start(a *listAction) (tea.Model, tea.Cmd) {
	if !a.inPlace || m.run == nil {
		m.chosen = a
		return m, tea.Quit
	}
	var picked []string
	if m.above {
		picked = m.pickedIDs()
	}
	m.working, m.note = true, portHelp.Render("working…")
	run, tab, name, id, r := m.run, m.tab, a.name, m.id(), m.reloads
	return m, func() tea.Msg {
		// A reading of the list in the background waits, as the action
		// changes what it reads.
		if r != nil {
			r.mu.Lock()
			defer r.mu.Unlock()
		}
		return run(tab, name, id, picked)
	}
}

// id is the ID of the row under the cursor, "" with none.
func (m listModel) id() string {
	if m.above {
		if u := m.upperRows(); m.top < len(u) && u[m.top] < len(m.ids) {
			return m.ids[u[m.top]]
		}
		return ""
	}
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
		if n := len(m.pickedIDs()); m.above && n > 0 {
			name = fmt.Sprintf("the %d picked", n)
		}
		foot = []string{fmt.Sprintf(m.pending.confirm+" [y/N]", name)}
	case m.filtering:
		foot = helpLines(m.width, "↑/↓", "move", "enter/esc", "keep the filter")
	default:
		if m.note != "" {
			foot = strings.Split(m.note, "\n")
		}
		help := []string{"/", "filter"}
		if m.query != "" {
			help = append(help, "esc", "clear filter")
		}
		if len(m.tabs) > 1 {
			help = append(help, "←/→ h/l", "tab")
		}
		if m.wide != nil {
			if m.narrow {
				help = append(help, "v", "show all")
			} else {
				help = append(help, "v", "only "+cmp.Or(m.narrowWhat, "this one"))
			}
		}
		if m.long != nil {
			help = append(help, "e", "expand")
		}
		if m.pickable {
			if m.above {
				help = append(help, "space", "unpick")
			} else {
				help = append(help, "space", "pick")
			}
		}
		for _, a := range m.actions {
			help = append(help, displayKey(a.key), a.help)
		}
		foot = append(foot, helpLines(m.width, append(help, "q", "quit")...)...)
	}
	title := listTitle.Render(m.title)
	if len(m.tabs) > 0 {
		lead := ""
		if m.title != "" {
			lead = title + "  "
		}
		title = lead + tabBar(m.tabs, m.tab, m.tabMark-1, tabRoom(m.width, m.context)-lipgloss.Width(lead))
	}
	lines := []string{titleLine(title, m.context, m.width), subLine(m.sub, m.width)}
	if m.loading {
		lines = append(lines, "", portHelp.Render("  loading…"))
		for len(lines)+len(foot)+1 < m.frame {
			lines = append(lines, "")
		}
		lines = append(append(lines, ""), foot...)
		if m.width > 0 {
			for i, l := range lines {
				lines[i] = ansi.Truncate(l, m.width-1, "…")
			}
		}
		return strings.Join(lines, "\n") + "\n"
	}
	visible := m.visible()
	if m.filtering || m.query != "" {
		typing := ""
		if m.filtering {
			typing = "_"
		}
		lines = append(lines, cursorMark()+"/"+m.query+typing+"  "+portHelp.Render(fmt.Sprintf("%d of %d", len(visible), len(m.rows))), "")
	}
	switch {
	case m.upper != nil:
		lines = append(lines, m.panels(visible, len(lines)+len(foot))...)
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
			var under []func(int) []string
			if m.under != nil {
				under = append(under, func(k int) []string { return m.under[visible[k]] })
			}
			shown, starts = fitAbout(shown, long, func(k int) bool { return m.expanded[m.ids[visible[k]]] }, m.width, under...)
			at = starts[min(m.cursor, len(starts)-1)]
		}
		table := strings.Split(strings.TrimSuffix(drawTable(shown, at), "\n"), "\n")
		rows := table[1:]
		if m.group != nil {
			rows, starts = m.headed(rows, starts, visible)
		}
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
	m.settle()
	m.context = o.contextCorner()
	// Every list has it, as a tab turned to may read again.
	m.reloads = &reloads{}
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
func (o *options) actList(cmd *cobra.Command, build func() (listModel, error), act func(action, id string) (string, error)) error {
	// Asked for the list of a tab, it is given, not shown.
	if o.capture != nil {
		o.capture.build, o.capture.act = build, act
		return errCaptured
	}
	note, at, query := "", "", ""
	narrow := false
	var picked map[string]bool
	var expanded map[string]bool
	// Shown in tabs, the list is a tab's, and reads another's while it is
	// shown; after an action it goes on in the tab it is in.
	tabs := o.listTabs
	o.listTabs = nil
	tab := 0
	var mu sync.Mutex
	specs := map[int]listSpec{}
	if tabs != nil {
		tab = tabs.tab
		specs[tab] = listSpec{build, act}
	}
	decorate := func(m listModel, t int) listModel {
		if tabs != nil && len(tabs.set.labels) > 1 {
			m.title = tabs.title
			m = m.withTabs(tabs.set, t)
			m.tabLoad = func(t int) (listModel, error) {
				s, err := tabs.spec(tabs.set.ids[t])
				if err != nil {
					return listModel{}, err
				}
				mu.Lock()
				specs[t] = s
				mu.Unlock()
				lm, err := s.build()
				if err != nil {
					return listModel{}, err
				}
				lm.title = tabs.title
				return lm.withTabs(tabs.set, t), nil
			}
		}
		return m
	}
	// A list of two panels comes back where it was in them: a row moved
	// to the other panel by the action is not followed, so the next one
	// is under the cursor.
	above, top, cursor, panelled := false, 0, 0, false
	for {
		var m listModel
		err := o.waiting("reading", func() (err error) {
			m, err = build()
			return err
		})
		if err != nil {
			return err
		}
		m = decorate(m, tab)
		m.note, m.query, m.expanded = note, query, expanded
		m.narrow = narrow && m.wide != nil
		if m.pickable {
			m.picked = picked
			m.pickUpper()
		}
		if i := slices.Index(m.ids, at); i >= 0 && m.upper == nil {
			m.cursor = max(slices.Index(m.visible(), i), 0)
		}
		if m.upper != nil && panelled {
			m.above, m.top, m.cursor = above, top, cursor
		}
		m.run = func(t int, action, id string, picked []string) actedInPlace {
			b, do := build, act
			mu.Lock()
			if s, ok := specs[t]; ok {
				b, do = s.build, s.act
			}
			mu.Unlock()
			// Nothing may write to the terminal while the list is drawn.
			out, log, mlog := o.output, o.log, o.manager.Log
			o.output, o.log, o.manager.Log = io.Discard, io.Discard, io.Discard
			defer func() { o.output, o.log, o.manager.Log = out, log, mlog }()
			o.picked = picked
			note, err := do(action, id)
			o.picked = nil
			if errors.Is(err, errCancelled) {
				note, err = "", nil
			}
			fresh, berr := b()
			if berr != nil {
				return actedInPlace{note: note, err: cmp.Or(err, berr), picked: len(picked) > 0}
			}
			fresh = decorate(fresh, t)
			return actedInPlace{note: note, fresh: fresh, err: err, picked: len(picked) > 0, read: true}
		}
		a, done, err := o.runList(cmd, m)
		if err != nil {
			return err
		}
		// Left, a list leaves nothing behind: ls and --json print.
		if a == nil {
			return nil
		}
		if done.wide != nil {
			narrow = done.narrow
		}
		if tabs != nil && done.tab != tab {
			mu.Lock()
			s, ok := specs[done.tab]
			mu.Unlock()
			if ok {
				tab, build, act = done.tab, s.build, s.act
			}
		}
		at, query, expanded = done.id(), done.query, done.expanded
		above, top, cursor, panelled = done.above, done.top, done.cursor, done.upper != nil
		id := at
		// What is picked stays so until an action on it is done.
		picked = done.picked
		if done.above {
			o.picked = done.pickedIDs()
		}
		note, err = act(a.name, id)
		o.picked = nil
		if errors.Is(err, errCancelled) {
			note, err = "", nil
		} else if err == nil && done.above {
			picked = nil
		}
		if err != nil {
			note = portErr.Render(err.Error())
		}
		if note == errListDone {
			return nil
		}
	}
}

// listSpec is how a list is read and acted on, as actList takes it.
type listSpec struct {
	build func() (listModel, error)
	act   func(action, id string) (string, error)
}

// errCaptured ends a list's command asked for its listSpec alone.
var errCaptured = errors.New("list captured")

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

// panels draws a list of two panels as unibox task new draws its own: the
// upper one's rows, a few of them scrolled to its row, then the lower
// one's in the room left, under one header so the columns line up.
// taken is how many lines the rest of the list takes.
func (m listModel) panels(visible []int, taken int) []string {
	upper := m.upperRows()
	order := append(slices.Clone(upper), visible...)
	shown := [][]string{m.header}
	long := []string{}
	for _, i := range order {
		shown = append(shown, slices.Clone(m.rows[i]))
		if m.long != nil {
			long = append(long, m.long[i])
		}
	}
	starts := make([]int, len(order))
	for k := range starts {
		starts[k] = k
	}
	if m.long != nil {
		var under []func(int) []string
		if m.under != nil {
			under = append(under, func(k int) []string { return m.under[order[k]] })
		}
		shown, starts = fitAbout(shown, long, func(k int) bool { return m.expanded[m.ids[order[k]]] }, m.width, under...)
	}
	at := len(upper) + m.cursor
	if m.above {
		at = m.top
	}
	cursorLine := -1
	if at < len(starts) && m.id() != "" {
		cursorLine = starts[at]
	}
	table := strings.Split(strings.TrimSuffix(drawTable(shown, cursorLine), "\n"), "\n")
	body := table[1:]
	split := len(body)
	if len(upper) < len(starts) {
		split = starts[len(upper)]
	}
	top, low := body[:split], body[split:]
	lowStarts := []int{}
	for _, st := range starts[len(upper):] {
		lowStarts = append(lowStarts, st-split)
	}
	if m.group != nil && len(visible) > 0 {
		low, lowStarts = m.headed(low, lowStarts, visible)
	}
	label := func(key, text string, active bool) string {
		if active {
			return "  " + helpKey.Render("["+key+"]") + " " + portCursor.Render(text)
		}
		return "  " + helpKey.Render("["+key+"]") + " " + portHelp.Render(text)
	}
	lines := []string{table[0]}
	if len(top) == 0 {
		lines = append(lines, label("1", m.upperLabel+" · "+m.upperEmpty, m.above))
	} else {
		// A few rows of it, the cursor's among them; one expanded counts
		// as one row.
		room := len(top) - starts[m.top]
		if m.top+1 < len(upper) {
			room = starts[m.top+1] - starts[m.top]
		}
		first, end := aboutWindow(starts[:len(upper)], m.top, len(top), room+pickedRoom-1)
		text := fmt.Sprintf("%s · %d", m.upperLabel, len(upper))
		if m.pickable {
			text += " · a key here acts on them all"
		}
		lines = append(lines, label("1", text, m.above))
		lines = append(lines, scrolled(top[first:end], first, end, len(top))...)
	}
	if m.height <= 0 || listRoom(m.height, taken+len(lines)+6) > listMinLines {
		lines = append(lines, "")
	}
	lines = append(lines, label("2", fmt.Sprintf("%s · %d", m.lowerLabel, len(visible)), !m.above))
	switch {
	case len(low) > 0:
		first, end := aboutWindow(lowStarts, m.cursor, len(low), listRoom(m.height, taken+len(lines)+5))
		lines = append(lines, scrolled(low[first:end], first, end, len(low))...)
	case m.query != "":
		lines = append(lines, portHelp.Render("      nothing matches"))
	default:
		lines = append(lines, portHelp.Render("      nothing more"))
	}
	return lines
}

// headed puts a heading over each group's rows - its name and how many -
// and says where each row starts then.
func (m listModel) headed(rows []string, starts []int, visible []int) ([]string, []int) {
	if starts == nil {
		starts = make([]int, len(visible))
		for k := range starts {
			starts[k] = k
		}
	}
	count := map[string]int{}
	for _, i := range visible {
		count[m.group[i]]++
	}
	out, at := []string{}, make([]int, len(visible))
	for k, i := range visible {
		if k == 0 || m.group[visible[k-1]] != m.group[i] {
			out = append(out, portHelp.Render(fmt.Sprintf("  ── %s · %d", m.group[i], count[m.group[i]])))
		}
		end := len(rows)
		if k+1 < len(starts) {
			end = starts[k+1]
		}
		at[k] = len(out)
		out = append(out, rows[starts[k]:end]...)
	}
	return out, at
}

// acted are the rows an action of a list acts on: those picked, when it
// was taken in their panel, or the one under the cursor.
func (o *options) acted(id string) []string {
	if len(o.picked) > 0 {
		return o.picked
	}
	if id == "" {
		return nil
	}
	return []string{id}
}
