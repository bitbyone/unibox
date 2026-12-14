package cli

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// A list of what an env or a sandbox has - its ports, args, repositories,
// skills, tokens, network rules, tasks - shows one env or sandbox a tab,
// as unibox config shows its settings: it opens on the one -e or -s says,
// else the context's, which its tab marks, and ←/→ turn to another
// without changing the context. So nobody has to set a context to look or
// change something elsewhere, and what lies where is seen tab by tab.

// tabSet is the tabs of a list: what each is labelled and stands for, and
// which is the context's.
type tabSet struct {
	labels, ids []string
	mark        int
}

// add adds a tab, marked when it is the context's.
func (t *tabSet) add(label, id string, current bool) {
	if current {
		t.mark = len(t.labels)
	}
	t.labels, t.ids = append(t.labels, label), append(t.ids, id)
}

// index is the tab of an id - "" for All or Global - or of an env's
// first sandbox for <env>/ where the env has one made; -1 for none.
func (t tabSet) index(id string) int {
	if i := slices.Index(t.ids, id); i >= 0 {
		return i
	}
	if env, _, ok := strings.Cut(id, "/"); ok && env != "" {
		return slices.IndexFunc(t.ids, func(v string) bool { return strings.HasPrefix(v, env+"/") })
	}
	return -1
}

func newTabSet() tabSet { return tabSet{mark: -1} }

// envTabs are a tab for each env, Global first where global is set.
func (o *options) envTabs(global bool) tabSet {
	t := newTabSet()
	if global {
		t.add("Global", "", false)
	}
	current := o.defaultEnv()
	for _, name := range sorted(o.manager.Config.Envs) {
		t.add(name, name, name == current)
	}
	return t
}

// sandboxTabs are a tab for each sandbox unibox made, All first where all
// is set.
func (o *options) sandboxTabs(all bool) tabSet {
	t := newTabSet()
	if all {
		t.add("All", "", false)
	}
	current := o.defaultSandbox()
	if state, err := o.paths.ReadState(); err == nil {
		for _, name := range sorted(state.Sandboxes) {
			t.add(name, name, name == current)
		}
	}
	return t
}

// pairTabs are a tab for each sandbox of an env, and one for an env with
// none made yet, as unibox env lists them: <env>/<sandbox>, the sandbox
// "" for one not made. Global first where global is set.
func (o *options) pairTabs(global bool) tabSet {
	t := newTabSet()
	if global {
		t.add("Global", "", false)
	}
	rows, err := o.envRows()
	if err != nil {
		return t
	}
	for _, r := range rows {
		label, id := r.env+" · "+r.sandbox, r.env+"/"+r.sandbox
		if !r.made {
			label, id = r.env+" · not made", r.env+"/"
		}
		if r.env == r.sandbox {
			label = r.env
		}
		t.add(label, id, r.current)
	}
	return t
}

// tabKey is the tab a key turns to from tab, or -1 for a key that turns
// none: ←/→ and tab, and h/l where a list has no other use for them.
func tabKey(key string, tabs, tab int, letters bool) int {
	if tabs < 2 {
		return -1
	}
	switch {
	case key == "right" || key == "tab" || letters && key == "l":
		return (tab + 1) % tabs
	case key == "left" || key == "shift+tab" || letters && key == "h":
		return (tab + tabs - 1) % tabs
	}
	return -1
}

// tabsTitle is a list's title with its tabs beside it, where it has more
// than one.
func tabsTitle(title string, tabs []string, tab, mark, width int, corner string) string {
	title = listTitle.Render(title)
	if len(tabs) < 2 {
		return title
	}
	return title + "  " + tabBar(tabs, tab, mark, tabRoom(width, corner)-lipgloss.Width(title)-2)
}

// tabBar draws tabs in a row, the one shown as a list's title is, the
// context's marked. Where they do not fit in room - 0 for any - those
// around the one shown are drawn, and how many more lie either side.
func tabBar(tabs []string, shown, mark, room int) string {
	cell := func(i int) string {
		label := tabs[i]
		if i == mark {
			label += " ●"
		}
		if i == shown {
			return listTitle.Render("[" + label + "]")
		}
		return portHelp.Render(" " + label + " ")
	}
	first, end := 0, len(tabs)
	if room > 0 {
		width := func(a, b int) int {
			w := 0
			for i := a; i < b; i++ {
				w += lipgloss.Width(cell(i)) + 1
			}
			// The marks of how many more, either side.
			if a > 0 {
				w += 5
			}
			if b < len(tabs) {
				w += 5
			}
			return w
		}
		if width(0, len(tabs)) > room {
			first, end = shown, shown+1
			for grew := true; grew; {
				grew = false
				if end < len(tabs) && width(first, end+1) <= room {
					end, grew = end+1, true
				}
				if first > 0 && width(first-1, end) <= room {
					first, grew = first-1, true
				}
			}
		}
	}
	out := []string{}
	if first > 0 {
		out = append(out, portHelp.Render("‹ "+strconv.Itoa(first)))
	}
	for i := first; i < end; i++ {
		out = append(out, cell(i))
	}
	if end < len(tabs) {
		out = append(out, portHelp.Render(strconv.Itoa(len(tabs)-end)+" ›"))
	}
	return strings.Join(out, " ")
}

// tabRoom is the width the tabs have beside the context in the title's
// corner; 0, any, when the terminal's width is not known yet.
func tabRoom(width int, corner string) int {
	if width <= 0 {
		return 0
	}
	return max(width-1-lipgloss.Width(corner)-3, 20)
}

// tabAction turns a list to the tab an action says, "tab:N", and says
// whether it was such an action.
func tabAction(action string, tab *int) bool {
	n, ok := strings.CutPrefix(action, "tab:")
	if !ok {
		return false
	}
	if i, err := strconv.Atoi(n); err == nil {
		*tab = i
	}
	return true
}

// withTabs gives a list the tabs, the one shown and the context's.
func (m listModel) withTabs(t tabSet, tab int) listModel {
	if len(t.labels) > 1 {
		m.tabs, m.tab, m.tabMark = t.labels, tab, t.mark+1
	}
	return m
}

// listTabs are the tabs a list of one of them is shown in: which, a title
// shorter than the list's own, as the tabs say the rest, and the filter
// the tab before had.
type listTabs struct {
	set    tabSet
	tab    int
	title  string
	query  string
	narrow bool
}

// tabSwitch ends a list shown in tabs, to show another tab.
type tabSwitch struct {
	to     int
	query  string
	narrow bool
}

func (t tabSwitch) Error() string { return fmt.Sprintf("tab %d", t.to) }

// inTabs shows a list one tab at a time, starting on the tab of the id
// start - -e's or -s's, else the context's - and showing another as it is
// turned to, with the filter it had. show runs the list of a tab's id. A
// start no tab has - a sandbox unibox did not make - is shown alone, never
// another in its place.
func (o *options) inTabs(t tabSet, start, title string, show func(id string) error) error {
	tab, query, narrow := t.index(start), "", false
	if tab < 0 {
		return show(start)
	}
	for {
		o.listTabs = &listTabs{set: t, tab: tab, title: title, query: query, narrow: narrow}
		err := show(t.ids[tab])
		o.listTabs = nil
		var turn tabSwitch
		if !errors.As(err, &turn) {
			return err
		}
		tab, query, narrow = turn.to, turn.query, turn.narrow
	}
}
