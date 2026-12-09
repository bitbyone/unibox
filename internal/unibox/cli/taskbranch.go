package cli

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/tobola/unibox/internal/unibox"
)

// branchesListed is what a repository's branches were found to be: a
// checkout's own and its forge's as it last fetched them, or a clone's
// forge's, asked of it.
type branchesListed struct {
	name         string
	local, forge []string
	head         string
	err          error
}

// listBranches lists a row's branches: a checkout's at once, from what it
// has; a clone's from its forge, which may take a while.
func listBranches(r taskRepo) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if r.top != "" {
			local, forge, head := unibox.HostBranches(ctx, r.top)
			return branchesListed{name: r.name, local: local, forge: forge, head: head}
		}
		head, forge, err := unibox.RemoteBranches(ctx, r.cloneURL())
		return branchesListed{name: r.name, forge: forge, head: head, err: err}
	}
}

// listed takes in what a row's branches were found to be.
func (m *taskPickModel) listed(l branchesListed) {
	for i := range m.rows {
		r := &m.rows[i]
		if r.name != l.name {
			continue
		}
		r.listing = false
		if l.err != nil {
			r.listErr = l.err
			return
		}
		r.listed, r.own, r.forge, r.head = true, l.local, l.forge, l.head
	}
}

// list asks for the branches of the rows at is, those not listed or being
// listed already.
func (m *taskPickModel) list(at ...int) tea.Cmd {
	var cmds []tea.Cmd
	for _, i := range at {
		if r := &m.rows[i]; !r.listed && !r.listing {
			r.listing, r.listErr = true, nil
			cmds = append(cmds, listBranches(*r))
		}
	}
	return tea.Batch(cmds...)
}

// candidates are the branches a row may take that it has: a mounted
// checkout's own and its forge's, a clone's forge's.
func (r taskRepo) candidates() []string {
	have := slices.Clone(r.forge)
	if r.mounted() {
		have = append(have, r.own...)
	}
	slices.Sort(have)
	return slices.Compact(have)
}

// has says whether a row has branch b, once its branches are listed.
func (r taskRepo) has(b string) (known, has bool) {
	if !r.listed {
		return false, false
	}
	return true, slices.Contains(r.candidates(), b)
}

// onForge says the forge has branch b, as far as is known: nothing is
// made there for it, and nothing pushed.
func (r taskRepo) onForge(b string) bool {
	return r.listed && slices.Contains(r.forge, b)
}

// from is what a branch a row lacks is made from: a mounted checkout's
// branch, as switch -c makes it from HEAD; for a clone the forge's
// default when made there, else its ref or the forge's default.
func (r taskRepo) from() string {
	switch {
	case r.mounted():
		return cmp.Or(r.current, "HEAD")
	case r.push:
		return cmp.Or(r.head, "default")
	}
	return cmp.Or(r.repo.Ref, r.head, "default")
}

// branchCell is a row's BRANCH: the one it gets, where it is made from
// when it is made.
func (m taskPickModel) branchCell(r taskRepo) string {
	b, _ := m.branchOf(r)
	if b == "" {
		return portHelp.Render("default")
	}
	if r.branch == "" {
		return b
	}
	known, has := r.has(b)
	switch {
	case known && !has:
		return portHelp.Render(r.from()+" → ") + b
	case r.listing:
		return b + portHelp.Render(" …")
	}
	return b
}

// workRows are the picked rows worked in, which B gives a branch.
func (m taskPickModel) workRows() []int {
	var out []int
	for i, r := range m.rows {
		if r.picked && !r.context {
			out = append(out, i)
		}
	}
	return out
}

// setBranch gives b to every picked repository worked in; "" leaves each
// on its own ref, checkout's branch or forge's default.
func (m *taskPickModel) setBranch(b string) {
	for _, i := range m.workRows() {
		m.rows[i].branch = b
	}
}

// branchChoice is one a branch being typed may be: one there is, or the
// one typed, made.
type branchChoice struct {
	name string
	made bool
}

// editRows are the rows a branch being typed goes to: the one b was
// pressed on, or every picked one worked in for B.
func (m taskPickModel) editRows() []int {
	if m.editing == "all" {
		return m.workRows()
	}
	for i, r := range m.rows {
		if r.name == m.editRow {
			return []int{i}
		}
	}
	return nil
}

// choices are what the branch typed may be: the one typed made, when no
// branch there is has its name and one may be made, then the branches
// there are that match it.
func (m taskPickModel) choices() []branchChoice {
	var have []string
	readOnly := false
	for _, i := range m.editRows() {
		r := m.rows[i]
		have = append(have, r.candidates()...)
		readOnly = readOnly || r.context
	}
	slices.Sort(have)
	have = slices.Compact(have)
	out := []branchChoice{}
	typed := strings.TrimSpace(m.input)
	if typed != "" && !slices.Contains(have, typed) && !readOnly {
		out = append(out, branchChoice{name: typed, made: true})
	}
	for _, i := range fuzzyFilter(typed, have) {
		out = append(out, branchChoice{name: have[i]})
	}
	return out
}

// badBranch says why a name is no branch's, "" for one that may be.
func badBranch(b string) string {
	if strings.HasPrefix(b, "-") || strings.ContainsAny(b, " \t\n~^:?*[\\") || strings.Contains(b, "..") {
		return b + " is no branch name"
	}
	return ""
}

// editBranch takes a key while a branch is typed after b or B: what is
// typed filters the branches there are, ↑/↓ choose one or the one typed,
// tab completes it, ctrl+u clears it, enter keeps it, esc leaves the branch as it was.
func (m taskPickModel) editBranch(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	choices := m.choices()
	switch key.Type {
	case tea.KeyEsc:
		m.editing, m.note = "", ""
	case tea.KeyUp:
		m.choice = max(m.choice-1, -1)
	case tea.KeyDown:
		m.choice = min(m.choice+1, len(choices)-1)
	case tea.KeyTab:
		if m.choice >= 0 && m.choice < len(choices) {
			m.input, m.choice = choices[m.choice].name, 0
		}
	case tea.KeyBackspace:
		if r := []rune(m.input); len(r) > 0 {
			m.input = string(r[:len(r)-1])
		}
		m.choice = map[bool]int{true: -1, false: 0}[m.input == ""]
	case tea.KeyCtrlU:
		m.input, m.choice = "", -1
	case tea.KeyRunes:
		m.input, m.choice = m.input+string(key.Runes), 0
	case tea.KeyEnter:
		value := strings.TrimSpace(m.input)
		if m.choice >= 0 && m.choice < len(choices) {
			value = choices[m.choice].name
		}
		if bad := badBranch(value); value != "" && bad != "" {
			m.note = bad
			return m, nil
		}
		rows := m.editRows()
		for _, i := range rows {
			r := &m.rows[i]
			if known, has := r.has(value); r.context && value != "" && known && !has {
				m.note = "a context repository reads a branch it has; " + r.name + " has no " + value
				return m, nil
			}
		}
		for _, i := range rows {
			r := &m.rows[i]
			r.branch = value
			// A branch given to one not picked picks it.
			if value != "" && !r.picked {
				r.picked = true
				m.seq++
				r.seq = m.seq
				m.top = len(m.pickedRows()) - 1
			}
		}
		m.editing, m.note = "", ""
		m.settle()
	}
	return m, nil
}

// openBranch starts typing the branch of the row under the cursor, b, or
// of every picked one worked in, B; their branches are listed meanwhile.
func (m taskPickModel) openBranch(all bool, under int) (tea.Model, tea.Cmd) {
	if all {
		rows := m.workRows()
		if len(rows) == 0 {
			m.note = "pick a repository to work in first; b gives the one under the cursor a branch"
			return m, nil
		}
		// The branch they share stands typed, if they share one.
		m.input = m.rows[rows[0]].branch
		for _, i := range rows {
			if m.rows[i].branch != m.input {
				m.input = ""
			}
		}
		m.editing, m.choice = "all", -1
		return m, m.list(rows...)
	}
	if under < 0 {
		return m, nil
	}
	r := m.rows[under]
	if r.local != "" && r.top == "" {
		m.note = r.repo.URL + " is no directory of this machine"
		return m, nil
	}
	m.editing, m.editRow, m.input, m.choice = "branch", r.name, r.branch, -1
	return m, m.list(under)
}

// branchEditor is what is drawn while a branch is typed: the branch so
// far, and the choices, a few about the one chosen.
func (m taskPickModel) branchEditor() []string {
	rows := m.editRows()
	what := "branch of " + m.editRow
	if m.editing == "all" {
		what = fmt.Sprintf("branch of the %d picked worked in", len(rows))
	}
	lines := []string{"  " + what + "  " + cursorMark() + m.input + "_"}
	choices := m.choices()
	first, end := rowWindow(len(choices), max(m.choice, 0), branchRoom)
	for k := first; k < end; k++ {
		c := choices[k]
		text := c.name
		if c.made {
			from := ""
			if len(rows) == 1 {
				from = " from " + m.rows[rows[0]].from()
			}
			text = portOn.Render("+ new ") + c.name + portHelp.Render(from)
		}
		mark := "      "
		if k == m.choice {
			mark = "    " + listCursor.Render(">") + " "
			if !c.made {
				text = portCursor.Render(text)
			}
		}
		lines = append(lines, mark+text)
	}
	if end < len(choices) {
		lines = append(lines, portHelp.Render(fmt.Sprintf("      … %d more; type to filter", len(choices)-end)))
	}
	for _, i := range rows {
		r := m.rows[i]
		switch {
		case r.listing:
			lines = append(lines, portHelp.Render("      listing "+r.name+"'s branches…"))
		case r.listErr != nil:
			lines = append(lines, portErr.Render("      cannot list "+r.name+"'s branches: "+oneLine(r.listErr.Error())))
		}
	}
	if len(choices) == 0 && m.input == "" {
		lines = append(lines, portHelp.Render("      type a branch; enter with none leaves each its own"))
	}
	return lines
}

// branchRoom is how many choices the branch typed shows at most.
const branchRoom = 6
