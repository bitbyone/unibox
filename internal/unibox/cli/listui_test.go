package cli

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func listKeys(m listModel, ks ...string) listModel {
	var tm tea.Model = m
	for _, k := range ks {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case " ":
			msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}
		}
		tm, _ = tm.Update(msg)
	}
	return tm.(listModel)
}

func TestAListActsOnTheRowUnderTheCursor(t *testing.T) {
	t.Parallel()
	m := listModel{title: "things", header: []string{"NAME"}, rows: [][]string{{"a"}, {"b"}}, ids: []string{"a", "b"}, actions: []listAction{
		{key: "enter", name: "open", help: "open"},
		{key: " ", name: "pick", help: "pick"},
		{key: "n", name: "new", help: "new", any: true},
		{key: "d", name: "rm", help: "remove", confirm: "remove %s?"},
	}}
	for _, c := range []struct {
		keys     []string
		name, id string
	}{
		{[]string{"enter"}, "open", "a"},
		{[]string{"j", " "}, "pick", "b"},
		{[]string{"j", "j", "k", "n"}, "new", "a"},
		{[]string{"d", "n", "j", "d", "y"}, "rm", "b"},
	} {
		got := listKeys(m, c.keys...)
		if got.chosen == nil || got.chosen.name != c.name || got.id() != c.id {
			t.Fatalf("%q: %+v %s", c.keys, got.chosen, got.id())
		}
		if got.View() != "" {
			t.Fatalf("%q left the list drawn", c.keys)
		}
	}
	if got := listKeys(m, "j", "d"); got.chosen != nil || !strings.Contains(got.View(), "remove b? [y/N]") {
		t.Fatalf("%q", got.View())
	}
	if got := listKeys(m, "q"); got.chosen != nil || !got.done || got.View() != "" {
		t.Fatal("q chose something or left the list drawn")
	}
	empty := m
	empty.rows, empty.ids = nil, nil
	if got := listKeys(empty, "enter"); got.chosen != nil {
		t.Fatal("an action needing a row was chosen without one")
	}
	if got := listKeys(empty, "n"); got.chosen == nil {
		t.Fatal("an action needing no row was not chosen")
	}
	long := m
	long.rows, long.ids = nil, nil
	for i := range 40 {
		long.rows = append(long.rows, []string{fmt.Sprintf("row%02d %s", i, strings.Repeat("x", 200))})
		long.ids = append(long.ids, fmt.Sprint(i))
	}
	var tm tea.Model = long
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: 60, Height: 15})
	long = listKeys(tm.(listModel), slices.Repeat([]string{"j"}, 30)...)
	v := long.View()
	if n := strings.Count(v, "\n"); n > 15 || !strings.Contains(v, "row30") || strings.Contains(v, "row00") {
		t.Fatalf("%d lines: %q", n, v)
	}
	for _, l := range strings.Split(v, "\n") {
		if lipgloss.Width(l) >= 60 {
			t.Fatalf("a line of %d: %q", lipgloss.Width(l), l)
		}
	}
	m.note = "first\nsecond"
	if v := m.View(); !strings.Contains(v, "second") || !strings.Contains(v, "space pick") {
		t.Fatalf("%q", v)
	}
}

// A list's action runs a command as given now, not with the flags an
// earlier one had, and keeps what it says out of the list.
func TestAListsStepsKeepTheirFlagsApart(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	var out, log bytes.Buffer
	o := &options{paths: paths, input: strings.NewReader(""), output: &out, log: &log}
	root := o.root()
	root.SetArgs([]string{"var", "ls"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if said, err := o.quietStep(root, "var", "set", "region", "us", "-g"); err != nil || !strings.Contains(said, "region") {
		t.Fatalf("%v %q", err, said)
	}
	if _, err := o.quietStep(root, "var", "set", "user", "toby", "-e", "dev"); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 || log.Len() != 0 {
		t.Fatalf("a step said %q %q", out.String(), log.String())
	}
	v, err := paths.LoadEnvValues()
	if err != nil || v.Args["region"] != "us" || v.Args["user"] != "" || v.Envs["dev"]["user"] != "toby" {
		t.Fatalf("%v %+v", err, v)
	}
}

func TestNounsAloneListWithoutATerminal(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"env"}, "dev (default)"},
		{[]string{"var"}, "Your user name"},
		{[]string{"var", "-g"}, "NAME"},
		{[]string{"context"}, "commands work in env dev"},
	} {
		if out, _, err := run(t, paths, "", c.args...); err != nil || !strings.Contains(out, c.want) {
			t.Fatalf("%v: %v %q", c.args, err, out)
		}
	}
}

func TestFuzzyMatchesLettersInOrderTheCloserTheBetter(t *testing.T) {
	t.Parallel()
	texts := []string{"payments-api main", "architecture-decisions", "ad-hoc", "spec business"}
	if got := fuzzyFilter("arch dec", texts); !slices.Equal(got, []int{1}) {
		t.Fatalf("%v", got)
	}
	if got := fuzzyFilter("ad", texts); !slices.Equal(got, []int{2, 1}) {
		t.Fatalf("ad-hoc, its letters side by side at a word's start, is not first: %v", got)
	}
	if got := fuzzyFilter("spcbus", texts); !slices.Equal(got, []int{3}) {
		t.Fatalf("%v", got)
	}
	if got := fuzzyFilter("", texts); len(got) != len(texts) {
		t.Fatalf("%v", got)
	}
}

func TestAListIsFilteredAfterASlashAndActsOnWhatItLeaves(t *testing.T) {
	t.Parallel()
	m := listModel{title: "repos", header: []string{"NAME"}, rows: [][]string{{"payments"}, {"adrs"}, {"spec"}}, ids: []string{"payments", "adrs", "spec"}, actions: []listAction{
		{key: "enter", name: "open", help: "open"},
	}}
	// Typed after /, a q or a j is the filter's, not the list's.
	got := listKeys(m, "/", "s", "p", "q")
	if got.done || !got.filtering || got.query != "spq" || !strings.Contains(got.View(), "nothing matches") {
		t.Fatalf("%+v\n%s", got, got.View())
	}
	got = listKeys(m, "/", "s", "p")
	got = listKeys(got, "enter")
	if got.filtering || got.query != "sp" || got.id() != "spec" || got.chosen != nil {
		t.Fatalf("%+v", got)
	}
	if got = listKeys(got, "enter"); got.chosen == nil || got.id() != "spec" {
		t.Fatalf("%+v", got)
	}
	// Esc clears a filter before it leaves.
	var tm tea.Model = listKeys(m, "/", "a", "enter")
	tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if got := tm.(listModel); got.done || got.query != "" {
		t.Fatalf("%+v", got)
	}
}

func TestKeysWiderThanTheTerminalWrapBetweenKeysAndNoneIsLost(t *testing.T) {
	t.Parallel()
	pairs := []string{"↑/↓ j/k", "move", "enter", "tasks", "s", "shell", "p", "ports", "i", "inspect", "r", "resources", "t", "stop", "c", "recreate", "d", "remove", "q", "quit"}
	lines := helpLines(40, pairs...)
	if len(lines) < 3 {
		t.Fatalf("%q", lines)
	}
	all := ""
	for _, l := range lines {
		if w := lipgloss.Width(l); w > 39 {
			t.Fatalf("%d wide: %q", w, l)
		}
		all += ansi.Strip(l) + " · "
	}
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(all, pairs[i]+" "+pairs[i+1]+" · ") {
			t.Fatalf("%s lost from %q", pairs[i], all)
		}
	}
	// A list leaves its rows the room the keys do not take.
	m := listModel{title: "t", header: []string{"A"}, rows: [][]string{{"x"}}, ids: []string{"x"}, actions: []listAction{{key: "enter", name: "a", help: "a long action of the list"}, {key: "g", name: "b", help: "another long action"}}, width: 30, height: 20}
	if v := ansi.Strip(m.View()); !strings.Contains(v, "q quit") || !strings.Contains(v, "g another long action") {
		t.Fatalf("%s", v)
	}
}

func TestAListReadAgainKeepsTheCursorOnItsRow(t *testing.T) {
	t.Parallel()
	fresh := listModel{title: "hosts", header: []string{"HOST"}, rows: [][]string{{"new"}, {"a"}, {"b"}}, ids: []string{"new", "a", "b"}}
	reads := 0
	m := listModel{title: "hosts", header: []string{"HOST"}, rows: [][]string{{"a"}, {"b"}}, ids: []string{"a", "b"},
		actions: []listAction{{key: "d", name: "rm", help: "remove", confirm: "remove %s?"}},
		reload:  func() (listModel, error) { reads++; return fresh, nil }, reloads: &reloads{}}
	m = listKeys(m, "j")
	if m.Init() == nil {
		t.Fatal("a list with reload schedules no reading")
	}
	var tm tea.Model
	tm, cmd := m.Update(reloadTick{})
	tm, _ = tm.Update(cmd())
	got := tm.(listModel)
	if len(got.rows) != 3 || got.id() != "b" {
		t.Fatalf("after a reading the rows are %v and the cursor on %q, not on b", got.ids, got.id())
	}
	// A question about a row keeps the rows it asks about.
	asking := listKeys(got, "d")
	if _, cmd := asking.Update(reloadTick{}); cmd == nil || reads != 1 {
		t.Fatalf("a reading started while a question was asked, or no next one was scheduled")
	}
	if after, _ := asking.Update(reloaded{m: listModel{rows: [][]string{}, ids: []string{}}}); len(after.(listModel).rows) != 3 {
		t.Fatal("a reading replaced the rows a question was about")
	}
	// Once the list has ended, nothing is read again.
	got.reloads.stop()
	if _, cmd := got.Update(reloadTick{}); cmd == nil || cmd() != nil || reads != 1 {
		t.Fatal("a reading ran after the list ended")
	}
}

// TestAListsAboutIsOneLineUntilExpanded: a list with what each row is in
// full shows it cut to the room the other columns leave; e shows the row
// under the cursor whole in that column, and e again folds it.
func TestAListsAboutIsOneLineUntilExpanded(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("A service of the platform that does many things. ", 5) + "\n\nIt is called the thing."
	m := listModel{title: "repositories", header: []string{"REPO", "ABOUT"},
		rows: [][]string{{"api", oneLine(long)}, {"web", "The web."}}, ids: []string{"api", "web"},
		long: []string{long, "The web."}, actions: []listAction{{key: "w", name: "describe", help: "describe"}}}
	var tm tea.Model = m
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m = tm.(listModel)
	count := func(v string) int {
		n := 0
		for _, l := range strings.Split(v, "\n") {
			if strings.Contains(l, "platform") || strings.Contains(l, "called") || strings.Contains(l, "The web.") || strings.Contains(l, "A service") {
				n++
			}
		}
		return n
	}
	v := m.View()
	for _, l := range strings.Split(v, "\n") {
		if lipgloss.Width(l) >= 80 {
			t.Fatalf("a line wraps: %q", l)
		}
	}
	if count(v) != 2 || !strings.Contains(v, "…") || !strings.Contains(v, "e expand") {
		t.Fatalf("one line a row: %s", v)
	}
	open := listKeys(m, "e")
	if v := open.View(); count(v) < 4 || !strings.Contains(v, "It is called the thing.") {
		t.Fatalf("expanded: %s", v)
	}
	if v := listKeys(open, "e").View(); count(v) != 2 {
		t.Fatalf("folded again: %s", v)
	}
	if got := listKeys(m, "w"); got.chosen == nil || got.chosen.name != "describe" {
		t.Fatal("the list's own keys still act")
	}
}

func TestALayeredListGroupsItsRowsAndVShowsTheEnvsOwnAlone(t *testing.T) {
	t.Parallel()
	m := listModel{header: []string{"REPO"}, rows: [][]string{{"api"}, {"adrs"}, {"notes"}, {"spec"}}, ids: []string{"api", "adrs", "notes", "spec"},
		group: []string{"this env", "env repo", "every env", "every env"}, wide: []bool{false, true, true, false}, narrowWhat: "this env"}
	v := ansi.Strip(m.View())
	for _, want := range []string{"── this env · 1", "── env repo · 1", "── every env · 2", "v only this env"} {
		if !strings.Contains(v, want) {
			t.Fatalf("%q not in\n%s", want, v)
		}
	}
	// What a wider layer names and the env says nothing of goes; a row of
	// a wider layer the env has a say of stays.
	got := listKeys(m, "v")
	v = ansi.Strip(got.View())
	if strings.Contains(v, "adrs") || strings.Contains(v, "notes") || !strings.Contains(v, "spec") || !strings.Contains(v, "v show all") {
		t.Fatalf("%s", v)
	}
	// The filter keeps the groups in their order.
	if got := listKeys(m, "/", "s", "enter"); got.visible()[0] != 1 {
		t.Fatalf("%v", got.visible())
	}
}

func TestTurningATabKeepsTheListAndItsHeightWhileTheTabIsRead(t *testing.T) {
	t.Parallel()
	read := func(tab int) (listModel, error) {
		return listModel{header: []string{"NAME"}, rows: [][]string{{"web-a"}, {"web-b"}}, ids: []string{"web-a", "web-b"}}, nil
	}
	m := listModel{header: []string{"NAME"}, rows: [][]string{{"dev-a"}, {"dev-b"}, {"dev-c"}}, ids: []string{"dev-a", "dev-b", "dev-c"},
		tabs: []string{"dev", "web"}, tabLoad: read, query: "b"}
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	before := strings.Count(mm.View(), "\n")
	next, cmd := mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("l")})
	loading := next.(listModel)
	if !loading.loading || loading.chosen != nil || cmd == nil || !strings.Contains(loading.View(), "loading…") || strings.Count(loading.View(), "\n") != before {
		t.Fatalf("%d lines, were %d:\n%s", strings.Count(loading.View(), "\n"), before, loading.View())
	}
	next, _ = loading.Update(cmd())
	got := next.(listModel)
	if got.loading || got.tab != 1 || got.query != "b" || len(got.rows) != 2 || got.rows[0][0] != "web-a" {
		t.Fatalf("%+v", got)
	}
}

func TestRowsPickedStandInAPanelOfTheirOwnThatAKeyActsOnWhole(t *testing.T) {
	t.Parallel()
	rows := func(ids ...string) ([][]string, []string) {
		r := [][]string{}
		for _, id := range ids {
			r = append(r, []string{id})
		}
		return r, ids
	}
	r, ids := rows("a.com", "b.com", "c.com")
	m := listModel{title: "network", sub: "the env's kits allow 4 hosts", header: []string{"HOST"}, rows: r, ids: ids,
		group: []string{"this sandbox", "refused", "refused"}, pickable: true, tabs: []string{"Global", "dev"}, tab: 1,
		actions: []listAction{{key: "d", name: "rm", help: "remove", confirm: "take %s away?"}}}
	// Picking takes a row up and leaves the cursor on the next.
	m = listKeys(m, "j", " ")
	if got := m.pickedIDs(); !slices.Equal(got, []string{"b.com"}) || m.id() != "c.com" || m.above {
		t.Fatalf("picked %v, cursor on %s", got, m.id())
	}
	v := ansi.Strip(m.View())
	for _, want := range []string{"[1] picked", "[2] the rest", "── refused · 1", "space pick", "the env's kits allow 4 hosts"} {
		if !strings.Contains(v, want) {
			t.Fatalf("%q not in\n%s", want, v)
		}
	}
	m = listKeys(m, " ")
	asking := listKeys(m, "1", "d")
	if asking.pending == nil || !strings.Contains(ansi.Strip(asking.View()), "take the 2 picked away?") {
		t.Fatalf("%s", ansi.Strip(asking.View()))
	}
	// A reading keeps what is picked, and the title the tabs gave.
	r, ids = rows("a.com", "b.com", "c.com", "d.com")
	m = listKeys(m, "1").takeRows(listModel{title: "network of sandbox dev", header: []string{"HOST"}, rows: r, ids: ids,
		group: []string{"this sandbox", "refused", "refused", "refused"}})
	if !slices.Equal(m.pickedIDs(), []string{"b.com", "c.com"}) || m.title != "network" || !m.above || len(m.visible()) != 2 {
		t.Fatalf("%v %q %v", m.pickedIDs(), m.title, m.visible())
	}
	// Space in the panel puts a row back; with none picked, it is gone.
	m = listKeys(m, " ", " ")
	if len(m.pickedIDs()) != 0 || m.upper != nil || m.above {
		t.Fatalf("%v", m.pickedIDs())
	}
}

func TestAnActionInPlaceKeepsTheListDrawnAndReadsItAgain(t *testing.T) {
	t.Parallel()
	installed := map[string]bool{}
	read := func() listModel {
		m := listModel{header: []string{"SKILL"}, upperLabel: "installed", lowerLabel: "to install from"}
		for _, id := range []string{"a", "b", "c"} {
			m.rows, m.ids, m.upper = append(m.rows, []string{id}), append(m.ids, id), append(m.upper, installed[id])
		}
		return m
	}
	m := read()
	m.actions = []listAction{
		{key: "enter", name: "install", help: "install", inPlace: true},
		{key: "d", name: "rm", help: "remove", confirm: "forget %s?", inPlace: true},
	}
	m.run = func(_ int, action, id string, _ []string) actedInPlace {
		installed[id] = !installed[id]
		return actedInPlace{note: action + " " + id, fresh: read(), read: true}
	}
	var tm tea.Model = listKeys(m, "j")
	tm, cmd := tm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	got := tm.(listModel)
	if got.chosen != nil || !got.working || cmd == nil || got.View() == "" {
		t.Fatalf("the list ended or was not drawn while the action ran: %+v", got.chosen)
	}
	if again := listKeys(got, "j"); again.cursor != got.cursor {
		t.Fatal("a key moved the cursor while the action ran")
	}
	tm, _ = tm.Update(cmd())
	got = tm.(listModel)
	// b went up; the cursor stays where it was, on the next row.
	if got.working || !slices.Equal(got.upperRows(), []int{1}) || got.id() != "c" || !strings.Contains(got.note, "install b") {
		t.Fatalf("%v %q %q", got.upperRows(), got.id(), got.note)
	}
	// Confirmed, it runs in place too.
	asking := listKeys(got, "d")
	tm, cmd = asking.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if tm.(listModel).chosen != nil || cmd == nil {
		t.Fatal("a confirmed action in place ended the list")
	}
}

// TestATabTurnedFromReadsNoMore: a reading of a tab that reads again,
// scheduled before turning to one that does not, is dropped, and turning
// back starts its own.
func TestATabTurnedFromReadsNoMore(t *testing.T) {
	t.Parallel()
	var sandbox func() listModel
	sandbox = func() listModel {
		m := listModel{header: []string{"HOST"}, rows: [][]string{{"a.com"}}, ids: []string{"a.com"}}
		m.reload = func() (listModel, error) { return sandbox(), nil }
		return m
	}
	global := listModel{header: []string{"HOST"}, rows: [][]string{}, ids: []string{}}
	load := func(tab int) (listModel, error) {
		if tab == 0 {
			return global, nil
		}
		return sandbox(), nil
	}
	m := sandbox()
	m.tabs, m.tab, m.tabLoad, m.reloads = []string{"Global", "dev"}, 1, load, &reloads{}
	tick := m.Init()().(reloadTick)
	var tm tea.Model = m
	tm, cmd := tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("h")})
	tm, _ = tm.Update(cmd())
	if tm.(listModel).tab != 0 || tm.(listModel).reload != nil {
		t.Fatalf("%+v", tm.(listModel).tab)
	}
	if _, cmd := tm.Update(tick); cmd != nil {
		t.Fatal("the tab turned from read again")
	}
	tm, cmd = tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("l")})
	if _, cmd = tm.Update(cmd()); cmd == nil {
		t.Fatal("a tab that reads again started no reading")
	}
}

func TestAnActionInPlaceMayShowTheListOtherwise(t *testing.T) {
	t.Parallel()
	skills := listModel{header: []string{"SKILL"}, rows: [][]string{{"pdf"}}, ids: []string{"pdf"},
		actions: []listAction{{key: "S", name: "view", help: "sources", any: true, inPlace: true}}}
	sources := listModel{header: []string{"SOURCE", "SKILLS"},
		actions: []listAction{{key: "d", name: "rm-source", help: "remove yours"}, {key: "S", name: "view", help: "skills", any: true, inPlace: true}}}
	skills.run = func(int, string, string, []string) actedInPlace { return actedInPlace{fresh: sources, read: true} }
	var tm tea.Model = skills
	tm, cmd := tm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("S")})
	tm, _ = tm.Update(cmd())
	// None there is a list too.
	got := tm.(listModel)
	if got.id() != "" || !strings.Contains(ansi.Strip(got.View()), "d remove yours") || !strings.Contains(ansi.Strip(got.View()), "nothing yet") {
		t.Fatalf("%s", ansi.Strip(got.View()))
	}
}
