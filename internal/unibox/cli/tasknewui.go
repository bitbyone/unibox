package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
)

// taskRepo is a repository of the env's index as a new task would take
// it: picked or not, worked in or read, its branch pushed or not. One that
// is a directory of the host is mounted, and local holds it with what a
// mount takes from it: the top of its checkout, its forge and its branch.
// host is a directory named to task new rather than one of the index, and
// recent one a task of the person's held, offered when asked for or
// searched. clone has a checkout cloned from its forge rather than mounted.
type taskRepo struct {
	name                                               string
	repo                                               unibox.IndexedRepo
	picked, context, push, preset, host, recent, clone bool
	local, top, origin, current                        string
	// source is a recent one's path or address, as it was recorded.
	source string
	// expanded shows the whole of what it is, in the ABOUT column.
	expanded bool
	// seq is when it was picked, which orders the picked panel.
	seq int
	// branch is the branch the task gives it, typed after b or B, made
	// where it is missing; "" leaves it on its ref, its checkout's branch
	// or the forge's default.
	branch string
	// own and forge are its branches once listed: a checkout's own, and its
	// forge's as the checkout last fetched them or as the forge says; head
	// is the forge's default. listing says they are being listed, listErr
	// why they could not be.
	own, forge      []string
	head            string
	listed, listing bool
	listErr         error
}

// mounted says whether the task mounts the repository from the host.
func (r taskRepo) mounted() bool { return r.local != "" && !r.clone }

// cloneURL is the forge address the task clones the repository from.
func (r taskRepo) cloneURL() string {
	if r.local != "" {
		return r.origin
	}
	return r.repo.URL
}

// about is what a row says of its repository, on one line.
func (r taskRepo) about() string { return oneLine(r.aboutText()) }

// aboutText is what a row says of its repository, its paragraphs kept;
// where it is, the LOCATION column says.
func (r taskRepo) aboutText() string {
	var marks []string
	if r.repo.Default == unibox.RepoAlways {
		marks = append(marks, "always")
	}
	switch {
	case r.host:
		marks = append(marks, "your checkout, mounted from the host")
	case r.recent:
		marks = append(marks, "recent")
	}
	if d := strings.TrimSpace(r.repo.Description); d != "" {
		marks = append(marks, d)
	}
	return strings.Join(marks, " · ")
}

// location is where a row's repository is: its checkout on the host,
// else the forge it is cloned from; whole adds a checkout's forge.
func (r taskRepo) location() (shown string, whole []string) {
	if r.top != "" {
		return repoLocation(r.top, r.origin)
	}
	return repoLocation("", r.repo.URL)
}

// taskPickModel picks a new task's repositories, each worked in or read,
// the branch the ones worked in get and whether it is pushed, with the
// task's name: all on one screen, so what each repository gets is seen
// before the task starts and nothing is asked after. A context repository
// stays on its ref, or a mounted one on the branch it is on; a work one
// gets the branch typed after b, made where it is missing - on the forge
// when pushed, else in the sandbox or the host's checkout alone.
type taskPickModel struct {
	env string
	// adding is the task picked repositories are added to, which keeps its
	// name; "" for a new task.
	adding    string
	rows      []taskRepo
	query     string
	filtering bool
	// The screen has two panels: what is picked above what is not. above
	// says the cursor is in the upper one; each keeps its row, top the
	// upper's and cursor the lower's. seq counts the picks.
	above            bool
	top, cursor, seq int
	// task is the name typed after t. editing is what is typed: "task",
	// "branch" - editRow's, after b - or "all" - every picked one's
	// worked in, after B - and choice which of the branches offered is
	// chosen, -1 for the one typed.
	task    string
	editing string
	input   string
	editRow string
	choice  int
	// existing are the tasks unibox has, which a name of theirs resumes.
	existing map[string]bool
	// bare is the name a task of no repository gets unless one is typed.
	bare string
	// context stands in the title's corner after the task's name: where
	// commands work.
	context string
	// hideRecent hides the recent repositories offered beside the index; a
	// filter searches them either way. name has one named in the env's
	// index, saying where.
	hideRecent    bool
	name          func(name string, r unibox.IndexedRepo) (string, error)
	forget        func(source string) error
	note          string
	done, gaveUp  bool
	width, height int
}

// Init lists the branches of the rows given one already, so each shows
// whether it is made.
func (m taskPickModel) Init() tea.Cmd {
	var cmds []tea.Cmd
	for _, r := range m.rows {
		if r.branch != "" {
			cmds = append(cmds, listBranches(r))
		}
	}
	return tea.Batch(cmds...)
}

// visible are the rows not picked that the lower panel shows: those the
// filter finds, the recent ones unless hidden. What is picked stands
// above them, whatever the filter.
func (m taskPickModel) visible() []int {
	texts := make([]string, len(m.rows))
	for i, r := range m.rows {
		_, where := r.location()
		texts[i] = r.name + " " + r.repo.Description + " " + strings.Join(where, " ")
	}
	return slices.DeleteFunc(fuzzyFilter(m.query, texts), func(i int) bool {
		r := m.rows[i]
		return r.picked || r.recent && m.hideRecent && m.query == ""
	})
}

// pickedRows are the rows picked, in the order they were.
func (m taskPickModel) pickedRows() []int {
	var out []int
	for i, r := range m.rows {
		if r.picked {
			out = append(out, i)
		}
	}
	slices.SortStableFunc(out, func(a, b int) int { return cmp.Compare(m.rows[a].seq, m.rows[b].seq) })
	return out
}

// under is the row under the cursor, -1 for none.
func (m taskPickModel) under() int {
	list, at := m.visible(), m.cursor
	if m.above {
		list, at = m.pickedRows(), m.top
	}
	if at < len(list) {
		return list[at]
	}
	return -1
}

// settle keeps each panel's row among its rows and the cursor in a panel
// with some, the lower one where both are.
func (m *taskPickModel) settle() {
	picked, rest := len(m.pickedRows()), len(m.visible())
	m.top = min(m.top, max(picked-1, 0))
	m.cursor = min(m.cursor, max(rest-1, 0))
	switch {
	case m.above && picked == 0:
		m.above = false
	case !m.above && rest == 0 && picked > 0:
		m.above = true
	}
}

// recentCount is how many recent repositories are offered.
func (m taskPickModel) recentCount() int {
	n := 0
	for _, r := range m.rows {
		if r.recent {
			n++
		}
	}
	return n
}

// branchOf is the branch a repository gets, and whether it is the task's
// own branch rather than the repository's.
func (m taskPickModel) branchOf(r taskRepo) (string, bool) {
	switch {
	case r.branch != "":
		return r.branch, !r.context
	case r.mounted():
		return r.current, false
	case r.local != "":
		return "", false
	}
	return r.repo.Ref, false
}

// lead is the repository a task is named after: one picked by hand and
// worked in, else any worked in, else the first; neither one only read
// nor one every task takes tells two tasks apart.
func (m taskPickModel) lead() string {
	for _, want := range []func(taskRepo) bool{
		func(r taskRepo) bool { return !r.context && !r.preset },
		func(r taskRepo) bool { return !r.context },
	} {
		for _, r := range m.rows {
			if r.picked && want(r) {
				return r.name
			}
		}
	}
	return ""
}

// taskName is the name the task gets: the one typed, else the one its
// repositories make - mounted ones first, as a task holds them - "" while
// a branch is still asked for.
func (m taskPickModel) taskName() string {
	if m.task != "" {
		return m.task
	}
	mounted, cloned := []api.Repository{}, []api.Repository{}
	for _, r := range m.rows {
		if !r.picked {
			continue
		}
		b, _ := m.branchOf(r)
		if r.mounted() {
			if b == "" || r.top == "" {
				return ""
			}
			mounted = append(mounted, api.Repository{Name: r.name, URL: r.origin, Branch: b, HostPath: r.top})
			continue
		}
		// One cloned on the forge's default branch is named by that, as
		// unibox knows it here: not at all.
		url, err := unibox.CloneURL(r.cloneURL())
		if err != nil {
			return ""
		}
		cloned = append(cloned, api.Repository{Name: r.name, URL: url, Branch: b})
	}
	repos := append(mounted, cloned...)
	if len(repos) == 0 {
		return m.bare
	}
	return unibox.TaskID(m.lead(), repos)
}

func (m taskPickModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case branchesListed:
		m.listed(msg)
		return m, nil
	}
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	if key.Type == tea.KeyCtrlC {
		m.gaveUp = true
		return m, tea.Quit
	}
	if m.editing == "branch" || m.editing == "all" {
		return m.editBranch(key)
	}
	if m.editing != "" {
		switch key.Type {
		case tea.KeyEsc:
			m.editing = ""
		case tea.KeyEnter:
			value := strings.TrimSpace(m.input)
			if m.editing == "task" {
				if value != "" && unibox.ValidName(value) != nil {
					m.note = "a task's name is letters, digits and dashes"
					return m, nil
				}
				m.task = value
			}
			m.editing, m.note = "", ""
			return m, nil
		case tea.KeyBackspace:
			if r := []rune(m.input); len(r) > 0 {
				m.input = string(r[:len(r)-1])
			}
		case tea.KeyRunes:
			m.input += string(key.Runes)
		}
		return m, nil
	}
	if m.filtering {
		switch key.Type {
		case tea.KeyEsc, tea.KeyEnter:
			// Either keeps the filter: esc again clears it, and a third
			// leaves, so an enter too many does not start the task.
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
		// The filter searches the lower panel, so the cursor goes there.
		m.above = false
		m.settle()
		return m, nil
	}
	m.note = ""
	m.settle()
	under := m.under()
	switch key.String() {
	case "esc":
		if m.query != "" {
			m.query, m.cursor = "", 0
			m.settle()
			return m, nil
		}
		m.gaveUp = true
		return m, tea.Quit
	case "q":
		m.gaveUp = true
		return m, tea.Quit
	case "enter":
		// A new task may hold none, a directory of its own; repositories
		// added to a task are picked.
		if m.adding == "" || slices.ContainsFunc(m.rows, func(r taskRepo) bool { return r.picked }) {
			m.done = true
			return m, tea.Quit
		}
		m.note = "pick a repository with space first"
	case "/":
		m.filtering = true
	case "up", "k":
		switch {
		case m.above:
			m.top = max(m.top-1, 0)
		case m.cursor > 0:
			m.cursor--
		case len(m.pickedRows()) > 0:
			m.above, m.top = true, len(m.pickedRows())-1
		}
	case "down", "j":
		switch {
		case !m.above:
			m.cursor = min(m.cursor+1, max(len(m.visible())-1, 0))
		case m.top < len(m.pickedRows())-1:
			m.top++
		case len(m.visible()) > 0:
			m.above, m.cursor = false, 0
		}
	case "1":
		if len(m.pickedRows()) > 0 {
			m.above = true
		}
	case "2":
		if len(m.visible()) > 0 {
			m.above = false
		}
	case " ", "x":
		if under >= 0 {
			r := &m.rows[under]
			if r.local != "" && r.top == "" {
				m.note = r.repo.URL + " is no directory of this machine"
				return m, nil
			}
			// One picked goes to the end of the picked panel, which shows
			// it; the cursor stays where it was, on the next row.
			r.picked = !r.picked
			if r.picked {
				m.seq++
				r.seq = m.seq
				m.top = len(m.pickedRows()) - 1
			}
			m.settle()
			return m, nil
		}
	case "c":
		if under >= 0 {
			m.rows[under].context = !m.rows[under].context
			return m, nil
		}
	case "p":
		if under >= 0 {
			if m.rows[under].context {
				m.note = "a context repository keeps its branch, and makes none on the remote"
				return m, nil
			}
			m.rows[under].push = !m.rows[under].push
		}
	case "r":
		m.hideRecent, m.cursor = !m.hideRecent, 0
		m.settle()
		if !m.hideRecent && m.recentCount() == 0 {
			m.note = "no task of yours has held a repository the index does not name"
		}
	case "m":
		if under >= 0 {
			r := &m.rows[under]
			switch {
			case r.local == "":
				m.note = r.name + " is no checkout of this machine, so it is cloned"
			case r.origin == "":
				m.note = r.name + " has no forge to clone it from, so it is mounted"
			default:
				r.clone = !r.clone
			}
		}
	case "a":
		if under >= 0 {
			r := &m.rows[under]
			if !r.recent || m.name == nil {
				m.note = r.name + " is in the index already"
				return m, nil
			}
			named := unibox.IndexedRepo{URL: r.repo.URL}
			if r.top != "" {
				named.URL = tildePath(r.top)
			}
			where, err := m.name(r.name, named)
			if err != nil {
				m.note = err.Error()
				return m, nil
			}
			r.recent, r.repo.URL, r.repo.From = false, named.URL, unibox.FromYours
			m.note = "named " + r.name + " " + where
		}
	case "d":
		if under >= 0 {
			r := m.rows[under]
			if !r.recent || m.forget == nil {
				m.note = r.name + " is the index's; unibox repo rm forgets one of yours"
				return m, nil
			}
			if err := m.forget(r.source); err != nil {
				m.note = err.Error()
				return m, nil
			}
			m.rows = slices.Delete(m.rows, under, under+1)
			m.settle()
			m.note = "forgot " + r.name
		}
	case "e":
		if under >= 0 {
			m.rows[under].expanded = !m.rows[under].expanded
		}
	case "b", "B":
		return m.openBranch(key.String() == "B", under)
	case "t":
		if m.adding == "" {
			m.editing, m.input = "task", m.task
		}
	}
	return m, nil
}

// pickedRoom is how many lines the picked panel shows at most.
const pickedRoom = 5

func (m taskPickModel) View() string {
	if m.done || m.gaveUp {
		return ""
	}
	m.settle()
	visible, pickedRows := m.visible(), m.pickedRows()
	picked, made, there, pushed := 0, 0, 0, 0
	for _, r := range m.rows {
		if !r.picked {
			continue
		}
		picked++
		b, own := m.branchOf(r)
		if !own {
			continue
		}
		if known, has := r.has(b); known && has {
			there++
		} else {
			made++
		}
		if m.pushes(r) {
			pushed++
		}
	}
	field := func(name, value, empty string) string {
		if m.editing == name {
			return cursorMark() + m.input + "_"
		}
		if value == "" {
			return portHelp.Render(empty)
		}
		return portCursor.Render(value)
	}
	// The task's name stands in the title's corner, as it will be.
	name := m.taskName()
	corner := "task " + portCursor.Render(name)
	switch {
	case name == "":
		corner = ""
	case m.existing[name]:
		corner += " " + portHelp.Render("(exists; it is resumed)")
	case m.task == "":
		corner += " " + portHelp.Render("(generated)")
	}
	title := listTitle.Render("New task in env " + m.env)
	if m.adding != "" {
		title, corner = listTitle.Render("Add repositories to task "+m.adding), ""
	}
	if m.context != "" {
		corner = strings.TrimSpace(corner + "   " + m.context)
	}
	lines := []string{
		titleLine(title, corner, m.width),
		noticeLine(m.width),
	}
	if m.editing == "branch" || m.editing == "all" {
		lines = append(lines, m.branchEditor()...)
	}
	if m.adding == "" {
		lines = append(lines, "  task    "+field("task", m.task, "generated from its repositories and branches"))
	}
	lines = append(lines, "")
	if m.filtering || m.query != "" {
		typing := ""
		if m.filtering {
			typing = "_"
		}
		lines = append(lines, cursorMark()+"/"+m.query+typing+"  "+portHelp.Render(fmt.Sprintf("%d of %d", len(visible), len(m.rows))), "")
	}
	if n := m.recentCount(); n > 0 && !m.hideRecent {
		lines = append(lines, portHelp.Render(fmt.Sprintf("  with %d recent repositories of your tasks; a adds one to the index", n)), "")
	}
	// The keys are known first, as the rows get the room they leave.
	var help []string
	switch {
	case m.editing == "branch" || m.editing == "all":
		help = helpLines(m.width, "↑/↓", "choose", "tab", "complete", "ctrl+u", "clear", "enter", "keep it", "esc", "leave it as it was")
	case m.editing != "":
		help = helpLines(m.width, "enter", "keep it", "esc", "leave it as it was")
	case m.filtering:
		help = helpLines(m.width, "↑/↓", "move", "enter/esc", "keep the filter")
	default:
		keys := []string{"↑/↓ j/k", "move", "1/2", "picked/the rest", "space", "pick", "c", "work/context", "m", "mount/clone", "b", "branch", "B", "branch of picked", "p", "remote"}
		if m.adding == "" {
			keys = append(keys, "t", "task name")
		}
		if m.recentCount() > 0 {
			keys = append(keys, "r", map[bool]string{true: "show recent", false: "hide recent"}[m.hideRecent])
			if u := m.under(); u >= 0 && m.rows[u].recent {
				keys = append(keys, "a", "add to index", "d", "forget")
			}
		}
		keys = append(keys, "e", "expand", "/", "search")
		if m.query != "" {
			keys = append(keys, "esc", "clear search")
		}
		if m.adding != "" {
			keys = append(keys, "enter", "add them", "q", "cancel")
		} else {
			keys = append(keys, "enter", "start", "q", "cancel")
		}
		help = helpLines(m.width, keys...)
	}
	table := [][]string{{"", "REPO", "LOCATION", "ROLE", "FROM", "BRANCH", "REMOTE", "ABOUT"}}
	order := append(slices.Clone(pickedRows), visible...)
	abouts := make([]string, 0, len(order))
	for _, i := range order {
		r := m.rows[i]
		box := portHelp.Render("•")
		if r.picked {
			box = portOn.Render("✓")
		}
		role := "work"
		if r.context {
			role = portOff.Render("context")
		}
		from := "clone"
		if r.mounted() {
			from = "mount"
		}
		b, own := m.branchOf(r)
		branch := m.branchCell(r)
		push := ""
		switch {
		case !own:
		case r.onForge(b):
			// The forge has it: nothing to make there.
			push = portHelp.Render("exists")
		case r.push:
			push = portOn.Render("create")
		default:
			push = portHelp.Render("local")
		}
		about := r.aboutText()
		if r.local != "" && r.top == "" {
			about = portErr.Render("no such directory: " + r.repo.URL)
		}
		abouts = append(abouts, about)
		shown, _ := r.location()
		table = append(table, []string{box, r.name, locationCell(shown), role, from, branch, push, ""})
	}
	// ABOUT gets what the other columns leave of the terminal's width.
	table, starts := fitAbout(table, abouts, func(k int) bool { return m.rows[order[k]].expanded }, m.width, func(k int) (int, []string) {
		_, whole := m.rows[order[k]].location()
		return 2, whole
	})
	if len(m.rows) == 0 {
		lines = append(lines, portHelp.Render("  the index names no repositories; unibox repo add names one"))
	} else {
		at := len(pickedRows) + m.cursor
		if m.above {
			at = m.top
		}
		cursorLine := -1
		if at < len(starts) {
			cursorLine = starts[at]
		}
		rows := strings.Split(strings.TrimSuffix(drawTable(table, cursorLine), "\n"), "\n")
		body := rows[1:]
		split := len(body)
		if len(pickedRows) < len(starts) {
			split = starts[len(pickedRows)]
		}
		upper, lower := body[:split], body[split:]
		lowerStarts := []int{}
		for _, st := range starts[len(pickedRows):] {
			lowerStarts = append(lowerStarts, st-split)
		}
		label := func(key, text string, active bool) string {
			if active {
				return "  " + helpKey.Render("["+key+"]") + " " + portCursor.Render(text)
			}
			return "  " + helpKey.Render("["+key+"]") + " " + portHelp.Render(text)
		}
		if len(upper) == 0 {
			lines = append(lines, rows[0], label("1", "picked · nothing yet; space picks a repository below", m.above))
		} else {
			// The picked panel shows a few rows, the one last picked or
			// the cursor's among them; one expanded counts as one row.
			room := len(upper) - starts[m.top]
			if m.top+1 < len(pickedRows) {
				room = starts[m.top+1] - starts[m.top]
			}
			first, end := aboutWindow(starts[:len(pickedRows)], m.top, len(upper), room+pickedRoom-1)
			lines = append(lines, rows[0], label("1", fmt.Sprintf("picked · %d", len(pickedRows)), m.above))
			lines = append(lines, scrolled(upper[first:end], first, end, len(upper))...)
		}
		// A blank line sets the panels apart, where the terminal has room.
		if m.height <= 0 || listRoom(m.height, len(lines)+len(help)+6) > listMinLines {
			lines = append(lines, "")
		}
		lines = append(lines, label("2", fmt.Sprintf("to pick from · %d", len(visible)), !m.above))
		switch {
		case len(lower) > 0:
			// The lines above, the lines of how many more, the summary, a
			// note and the keys take the rest.
			first, end := aboutWindow(lowerStarts, m.cursor, len(lower), listRoom(m.height, len(lines)+len(help)+5))
			lines = append(lines, scrolled(lower[first:end], first, end, len(lower))...)
		case m.query != "":
			lines = append(lines, portHelp.Render("      nothing matches"))
		case m.recentCount() > 0 && m.hideRecent:
			lines = append(lines, portHelp.Render("      nothing more in the index; r shows the repositories your tasks have held"))
		default:
			lines = append(lines, portHelp.Render("      nothing more; every repository is picked"))
		}
	}
	summary := fmt.Sprintf("%d picked", picked)
	if picked == 0 && m.adding == "" {
		summary += " · the task is a directory of its own"
	}
	if made > 0 {
		summary += fmt.Sprintf(" · new branches in %d, created on the remote in %d", made, pushed)
	}
	if there > 0 {
		summary += fmt.Sprintf(" · branches there are in %d", there)
	}
	lines = append(lines, "", portHelp.Render(summary))
	if m.note != "" {
		lines = append(lines, portErr.Render(m.note))
	}
	lines = append(lines, help...)
	if m.width > 0 {
		for i, l := range lines {
			lines[i] = ansi.Truncate(l, m.width-1, "…")
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// hostRows are directories of the host named to task new, each mounted and
// picked, worked in on its own branch. One whose forge the index names
// takes that repository's place, with its name and what the index says of
// it, so it is not offered twice; those replaced are returned.
func hostRows(ctx context.Context, dirs []string, index []taskRepo) ([]taskRepo, []string, error) {
	rows, replaced := []taskRepo{}, []string{}
	for _, d := range dirs {
		top, origin, current, err := unibox.HostCheckout(ctx, d)
		if err != nil || !isDirectory(top) {
			return nil, nil, fmt.Errorf("%s is not a directory to mount; name a checkout of yours, or a repository of the index", d)
		}
		row := taskRepo{name: filepath.Base(top), picked: true, push: origin != "", host: true, local: top, top: top, origin: origin, current: current}
		for _, r := range index {
			if r.local != "" && r.top == top || r.local == "" && origin != "" && unibox.SourceURL(ctx, r.repo.URL) == unibox.SourceURL(ctx, origin) {
				row.name, row.repo = r.name, r.repo
				replaced = append(replaced, r.name)
				break
			}
		}
		rows = append(rows, row)
	}
	return rows, replaced, nil
}

// taskRows are an env's indexed repositories as a new task takes them by
// default, a mounted one with what its checkout is.
func taskRows(ctx context.Context, repos map[string]unibox.IndexedRepo) []taskRepo {
	rows := []taskRepo{}
	for _, name := range sorted(repos) {
		r := repos[name]
		row := taskRepo{name: name, repo: r, picked: r.Default != unibox.RepoOff, context: r.IsContext(), push: true, local: r.LocalPath()}
		row.preset = row.picked
		if row.local != "" {
			if top, origin, current, err := unibox.HostCheckout(ctx, row.local); err == nil && isDirectory(top) {
				// A checkout with no forge has nowhere to push to.
				row.top, row.origin, row.current, row.push = top, origin, current, origin != ""
			} else {
				row.picked = false
			}
		}
		rows = append(rows, row)
	}
	// The picked ones first, so what a task takes is seen without scrolling.
	slices.SortStableFunc(rows, func(a, b taskRepo) int {
		return cmp.Compare(b2i(!a.picked), b2i(!b.picked))
	})
	return rows
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// orderTaskRows puts first a checkout named to the task, then what is
// picked, then what the env's tasks held, the newest first - of the index
// or not - as a new task most often goes on with what was just worked in,
// then the rest, each part in the order it had.
func orderTaskRows(rows []taskRepo, recent []unibox.RecentRepo) []taskRepo {
	used := func(r taskRepo) int {
		for i, rec := range recent {
			switch {
			case r.source != "" && r.source == rec.Source(),
				rec.Path != "" && (r.top == rec.Path || r.local == rec.Path),
				rec.Path == "" && r.local == "" && rec.URL != "" && strings.TrimSuffix(r.cloneURL(), ".git") == strings.TrimSuffix(rec.URL, ".git"):
				return i
			}
		}
		return len(recent)
	}
	rank := func(r taskRepo) [2]int {
		switch {
		case r.host:
			return [2]int{0, 0}
		case r.picked:
			return [2]int{1, 0}
		}
		if u := used(r); u < len(recent) {
			return [2]int{2, u}
		}
		return [2]int{3, 0}
	}
	slices.SortStableFunc(rows, func(a, b taskRepo) int {
		ra, rb := rank(a), rank(b)
		return cmp.Or(cmp.Compare(ra[0], rb[0]), cmp.Compare(ra[1], rb[1]))
	})
	return rows
}

// recentRows are the repositories the person's tasks have held that no row
// offers already, as a task would take them: a checkout still on the host
// mounted, any other cloned from its forge. Each gets a name no row and no
// repository of the index has.
func recentRows(ctx context.Context, recent []unibox.RecentRepo, have []taskRepo, taken map[string]bool) []taskRepo {
	rows := make([]taskRepo, len(recent))
	var wg sync.WaitGroup
	for i, rec := range recent {
		if rec.Path == "" || !isDirectory(rec.Path) {
			if url, err := unibox.CloneURL(rec.URL); err == nil {
				rows[i] = taskRepo{name: repoNameOf(url), repo: unibox.IndexedRepo{URL: url}, recent: true, push: true, source: rec.Source()}
			}
			continue
		}
		wg.Go(func() {
			top, origin, current, err := unibox.HostCheckout(ctx, rec.Path)
			if err != nil || !isDirectory(top) {
				return
			}
			rows[i] = taskRepo{name: repoNameOf(top), repo: unibox.IndexedRepo{URL: tildePath(top)}, recent: true, push: origin != "", local: top, top: top, origin: origin, current: current, source: rec.Source()}
		})
	}
	wg.Wait()
	names := maps.Clone(taken)
	for _, r := range have {
		names[r.name] = true
	}
	out := []taskRepo{}
	for _, row := range rows {
		if row.name == "" || slices.ContainsFunc(append(have, out...), func(r taskRepo) bool {
			if row.top != "" {
				return r.top == row.top
			}
			return r.local == "" && strings.TrimSuffix(r.cloneURL(), ".git") == strings.TrimSuffix(row.repo.URL, ".git")
		}) {
			continue
		}
		base := row.name
		for n := 2; names[row.name]; n++ {
			row.name = fmt.Sprintf("%s-%d", base, n)
		}
		names[row.name] = true
		out = append(out, row)
	}
	return out
}

// repoNameOf is a name for a repository from its checkout or address, as
// a task's directory and the index take one.
func repoNameOf(source string) string {
	return nameOfPart(strings.TrimSuffix(path.Base(filepath.ToSlash(source)), ".git"))
}

// repoNamesOf are the names a repository may be given, the first not
// taken: its own, then with the groups or directories over it before it,
// nearest first - og-devices of .../og/devices.git - then numbered.
func repoNamesOf(source string) []string {
	p := filepath.ToSlash(source)
	if u, err := url.Parse(source); err == nil && u.Host != "" {
		p = u.Path
	} else if i := strings.Index(p, ":"); i > 0 && !strings.Contains(p[:i], "/") && !strings.HasPrefix(p, "~") {
		p = p[i+1:] // git@host:group/repo.git
	}
	parts := slices.DeleteFunc(strings.Split(strings.TrimSuffix(strings.Trim(p, "/"), ".git"), "/"), func(s string) bool { return s == "" || s == "~" || s == "." || s == ".." })
	base := repoNameOf(source)
	out := []string{base}
	name := base
	for i := len(parts) - 2; i >= 0 && len(out) < 4; i-- {
		group := nameOfPart(parts[i])
		if group == "repo" || unibox.ValidName(group+"-"+name) != nil {
			break
		}
		name = group + "-" + name
		out = append(out, name)
	}
	for n := 2; n < 100; n++ {
		out = append(out, fmt.Sprintf("%s-%d", base, n))
	}
	return out
}

// nameOfPart is a part of a path as a name: lower case, anything else a
// hyphen; "repo" where nothing of it is left.
func nameOfPart(part string) string {
	base := part
	name := strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r - 'A' + 'a'
		}
		return '-'
	}, base), "-")
	if unibox.ValidName(name) != nil {
		return "repo"
	}
	return name
}

// pickTask asks, at a terminal, which repositories of the env's index a new
// task takes, which of them it works in, the branch those get and whether
// it is pushed, and the task's name. In accessible mode the same are
// numbered questions, the roles as the index says them and every branch
// pushed.
func (o *options) pickTask(cmd *cobra.Command, env unibox.Env, adding *api.Task, branch string, noPush bool, rows []taskRepo) (taskPickModel, error) {
	ctx := cmd.Context()
	if rows == nil {
		rows = taskRows(ctx, env.Repos)
	}
	if recent, err := o.paths.RecentRepos(env.Name); err == nil {
		taken := map[string]bool{}
		for name := range env.Repos {
			taken[name] = true
		}
		rows = orderTaskRows(append(rows, recentRows(ctx, recent, rows, taken)...), recent)
	}
	m := taskPickModel{env: env.Name, rows: rows, existing: o.taskNames(), context: o.contextCorner()}
	m.bare = unibox.FreshTaskName(func(n string) bool { return m.existing[n] })
	m.name = func(name string, r unibox.IndexedRepo) (string, error) {
		scope := unibox.Scope{Env: env.Name}
		return o.scopeText(scope), o.manager.SetRepo(scope, name, r)
	}
	m.forget = func(source string) error { return o.paths.ForgetRecent(env.Name, source) }
	if noPush {
		for i := range m.rows {
			m.rows[i].push = false
		}
	}
	m.setBranch(branch)
	if adding != nil {
		// What the task holds already is not offered again, and nothing is
		// picked until the person picks it.
		m.adding = cmp.Or(adding.Alias, adding.ID)
		m.rows = slices.DeleteFunc(m.rows, func(r taskRepo) bool {
			return slices.ContainsFunc(adding.Repositories, func(h api.Repository) bool {
				return h.Name == r.name || h.URL != "" && unibox.SourceURL(ctx, cmp.Or(r.local, r.repo.URL)) == strings.TrimSuffix(h.URL, ".git")
			})
		})
		for i := range m.rows {
			m.rows[i].picked, m.rows[i].preset = false, false
		}
		if len(m.rows) == 0 {
			return m, fmt.Errorf("task %s holds every repository env %s names; unibox repo add names another", m.adding, env.Name)
		}
	}
	if o.accessible() {
		labels, preset := []string{}, []string{}
		nameW := 0
		for _, r := range m.rows {
			nameW = max(nameW, len(r.name))
		}
		for _, r := range m.rows {
			shown, _ := r.location()
			label := strings.TrimSpace(fmt.Sprintf("%-*s  %s  %s", nameW, r.name, shown, r.about()))
			labels = append(labels, label)
			if r.picked {
				preset = append(preset, label)
			}
		}
		if len(labels) > 0 {
			chosen, err := o.askChoices("Repositories for a new task in env "+env.Name, "", labels, preset, nil)
			if err != nil {
				return m, err
			}
			for i := range m.rows {
				m.rows[i].picked = slices.Contains(chosen, labels[i])
			}
		}
		var err error
		for _, i := range m.workRows() {
			r := &m.rows[i]
			if r.branch, err = o.askText("Branch of "+r.name, "Empty keeps its ref, its checkout's branch or the forge's default", r.branch, func(s string) error {
				if bad := badBranch(s); s != "" && bad != "" {
					return errors.New(bad)
				}
				return nil
			}); err != nil {
				return m, err
			}
		}
		if adding != nil {
			return m, nil
		}
		if m.task, err = o.askText("Task name", "Empty names it after its repositories, or "+m.bare+" with none", "", func(s string) error {
			if s == "" {
				return nil
			}
			return unibox.ValidName(s)
		}); err != nil {
			return m, err
		}
		return m, nil
	}
	lipgloss.HasDarkBackground()
	res, err := tea.NewProgram(m, tea.WithInput(o.input), tea.WithOutput(o.log), tea.WithContext(ctx)).Run()
	if err != nil {
		return m, err
	}
	done := res.(taskPickModel)
	if done.gaveUp {
		return done, errCancelled
	}
	return done, nil
}

// taskNames are the names and aliases of every task unibox has.
func (o *options) taskNames() map[string]bool {
	out := map[string]bool{}
	if state, err := o.paths.ReadState(); err == nil {
		for _, b := range state.Sandboxes {
			for _, t := range b.Tasks {
				out[t.ID] = true
				if t.Alias != "" {
					out[t.Alias] = true
				}
			}
		}
	}
	return out
}

// inputs are what a task is asked to hold from what was picked: a mounted
// directory switched to its branch, pushed when asked; a clone on its
// branch, which is made on the forge when pushed and in the sandbox alone
// otherwise.
func (m taskPickModel) inputs() []unibox.RepoInput {
	out := []unibox.RepoInput{}
	for _, r := range m.rows {
		if !r.picked {
			continue
		}
		b, own := m.branchOf(r)
		if r.mounted() {
			in := unibox.RepoInput{Source: r.local, Name: r.name, Context: r.context}
			if own || r.branch != "" {
				in.Branch, in.Push = b, m.pushes(r)
			}
			out = append(out, in)
			continue
		}
		in := unibox.RepoInput{Source: r.cloneURL(), Name: r.name, Branch: b, Clone: true, Context: r.context}
		if own {
			// One the forge has is cloned as it is there.
			if r.push || r.onForge(b) {
				in.Push = true
			} else {
				in.Fork, in.Base = true, r.repo.Ref
			}
		}
		out = append(out, in)
	}
	return out
}

// pushes says whether a picked row's branch is made on its forge: one it
// works in, the forge lacks and the person left pushed.
func (m taskPickModel) pushes(r taskRepo) bool {
	b, own := m.branchOf(r)
	return own && r.push && !r.onForge(b)
}

// tildePath is a path under the home as ~ says it, shorter to read. The
// home is matched also as its links resolve, as a checkout's path is, so
// a home behind a link - macOS's /var is /private/var - is still ~.
func tildePath(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	homes := []string{home}
	if real, err := filepath.EvalSymlinks(home); err == nil && real != home {
		homes = append(homes, real)
	}
	for _, h := range homes {
		if rest, ok := strings.CutPrefix(p, h); ok && (rest == "" || strings.HasPrefix(rest, string(filepath.Separator))) {
			return "~" + filepath.ToSlash(rest)
		}
	}
	return p
}

// hasRecent says whether a task of the person's in a sandbox of env has
// held a repository, which the picker offers beside the index.
func (o *options) hasRecent(env string) bool {
	recent, err := o.paths.RecentRepos(env)
	return err == nil && len(recent) > 0
}

func isDirectory(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// addTaskRepos adds repositories of its env's index to a task, picked on the
// same screen a new task's are; an agent working in it sees them at once.
func (o *options) addTaskRepos(cmd *cobra.Command, t api.Task) error {
	_, env, err := o.manager.Definition(unibox.Request{Task: t.ID})
	if err != nil {
		return err
	}
	if len(env.Repos) == 0 && !o.hasRecent(env.Name) {
		return fmt.Errorf("env %s names no repositories; unibox repo add adds one, or the team's unibox.yaml under repos:", env.Name)
	}
	picked, err := o.pickTask(cmd, env, &t, "", false, nil)
	if err != nil {
		return err
	}
	if err := o.confirmBranch(cmd, picked); err != nil {
		return err
	}
	req := unibox.Request{Task: t.ID, Repositories: picked.inputs()}
	if len(req.Repositories) == 0 {
		return nil
	}
	// Each row says whether it is cloned, so one picked to mount is
	// mounted, whatever the task's first repositories were.
	req.Mount = slices.ContainsFunc(req.Repositories, func(in unibox.RepoInput) bool { return !in.Clone })
	_, added, err := o.manager.AddRepositories(cmd.Context(), req)
	if err != nil {
		return err
	}
	for _, r := range added {
		fmt.Fprintf(o.log, "added %s to task %s at %s/%s\n", r.Name, t.Name(), t.Directory, r.Name)
	}
	return nil
}

// removeTaskRepo takes a repository the person picks out of a task; one
// with work the forge lacks stays, and the error says how to discard it.
func (o *options) removeTaskRepo(ctx context.Context, t api.Task) error {
	if len(t.Repositories) < 2 {
		return fmt.Errorf("task %s holds one repository; d removes the task", cmp.Or(t.Alias, t.ID))
	}
	picks := []pick{}
	for _, r := range t.Repositories {
		how := "clone, deleted"
		if r.Mounted {
			how = "mounted from " + tildePath(r.HostPath) + ", unmounted"
		}
		picks = append(picks, pick{value: r.Name, label: r.Name + " (" + how + ")"})
	}
	repo, err := o.askPick("Remove a repository from task "+cmp.Or(t.Alias, t.ID), "A mounted directory stays on the host; a clone is checked for unpushed work first", picks, "")
	if err != nil {
		return err
	}
	if _, err := o.manager.RemoveRepository(ctx, t.ID, repo, false); err != nil {
		return err
	}
	fmt.Fprintf(o.log, "removed %s from task %s\n", repo, cmp.Or(t.Alias, t.ID))
	return nil
}

// branchClashes are the picked repositories worked in whose branch was
// not seen listed, yet is there already - on the forge, or in a mounted
// checkout - each asked once, as the task starts, said by branch. A branch
// picked from those listed is the one meant.
func (m taskPickModel) branchClashes(ctx context.Context) (map[string][]string, error) {
	type answer struct {
		name, branch string
		has          bool
		err          error
	}
	answers := make(chan answer)
	asked := 0
	for _, r := range m.unlisted() {
		b, _ := m.branchOf(r)
		asked++
		go func() {
			if r.mounted() {
				has := unibox.HostHasBranch(ctx, r.top, b)
				if !has && r.origin != "" {
					var err error
					has, err = unibox.RemoteHasBranch(ctx, r.origin, b)
					answers <- answer{r.name, b, has, err}
					return
				}
				answers <- answer{r.name, b, has, nil}
				return
			}
			has, err := unibox.RemoteHasBranch(ctx, r.cloneURL(), b)
			answers <- answer{r.name, b, has, err}
		}()
	}
	clashes, errs := map[string][]string{}, []error{}
	for range asked {
		a := <-answers
		if a.err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", a.name, a.err))
		}
		if a.has {
			clashes[a.branch] = append(clashes[a.branch], a.name)
		}
	}
	for _, names := range clashes {
		slices.Sort(names)
	}
	return clashes, errors.Join(errs...)
}

// unlisted are the picked rows worked in given a branch whose branches
// were not listed, so whether it is there is not known.
func (m taskPickModel) unlisted() []taskRepo {
	var out []taskRepo
	for _, r := range m.rows {
		if _, own := m.branchOf(r); r.picked && own && r.branch != "" && !r.listed {
			out = append(out, r)
		}
	}
	return out
}

// confirmBranch stops a task whose branch exists already where the person
// meant to make it, unless they say to work on it there.
func (o *options) confirmBranch(cmd *cobra.Command, m taskPickModel) error {
	// A task that exists made its branches itself.
	if len(m.unlisted()) == 0 || m.adding == "" && o.taskExists(m.taskName()) {
		return nil
	}
	var clashes map[string][]string
	err := o.waiting("looking for the branches", func() (err error) {
		clashes, err = m.branchClashes(cmd.Context())
		return err
	})
	if err != nil {
		return fmt.Errorf("cannot tell whether the branches exist already: %w", err)
	}
	if len(clashes) == 0 {
		return nil
	}
	var parts []string
	for _, b := range slices.Sorted(maps.Keys(clashes)) {
		parts = append(parts, fmt.Sprintf("branch %s exists already in %s", b, strings.Join(clashes[b], ", ")))
	}
	said := strings.Join(parts, "; ")
	if !o.canAsk() {
		return unibox.Fail(4, "branch_exists", "%s; give another --branch, or pass --yes to work on it there", said)
	}
	if o.yes {
		return nil
	}
	ok, err := o.askYes(said+"; work on it there?", false)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%s; pick another branch", said)
	}
	return nil
}
