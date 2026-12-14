package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
)

// pressPort gives the ports list a key and what the switch it starts says.
func pressPort(m *portsModel, key string) {
	var k tea.KeyMsg
	switch key {
	case "down", "up", "enter", "esc", "backspace":
		k = tea.KeyMsg{Type: map[string]tea.KeyType{"down": tea.KeyDown, "up": tea.KeyUp, "enter": tea.KeyEnter, "esc": tea.KeyEsc, "backspace": tea.KeyBackspace}[key]}
	default:
		k = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
	}
	next, cmd := m.Update(k)
	*m = next.(portsModel)
	for cmd != nil {
		msg := cmd()
		if _, quit := msg.(tea.QuitMsg); quit {
			return
		}
		next, cmd = m.Update(msg)
		*m = next.(portsModel)
	}
}

func TestANamedPortIsSwitchedOnAtAnotherHostPortWithM(t *testing.T) {
	t.Parallel()
	calls := []string{}
	m := portsModel{sandbox: "dev", rows: []unibox.PortState{{Name: "spring", Spec: "8080:8080", Named: true}, {Name: "9090", Spec: "9090:9090"}}, switchPort: func(_, key string, on bool) ([]unibox.PortState, string, error) {
		calls = append(calls, key)
		return []unibox.PortState{{Name: "spring", Spec: "8888:8080", Named: true, On: true}}, "", nil
	}}
	// Only digits are typed; esc leaves it without a switch.
	for _, k := range []string{"m", "8", "x", "8", "esc"} {
		pressPort(&m, k)
	}
	if m.asking || len(calls) != 0 {
		t.Fatalf("%v %v", m.asking, calls)
	}
	for _, k := range []string{"m", "8", "8", "8", "7", "backspace"} {
		pressPort(&m, k)
	}
	if v := m.View(); !strings.Contains(v, "host port for spring: 888_") {
		t.Fatalf("%q", v)
	}
	for _, k := range []string{"8", "enter"} {
		pressPort(&m, k)
	}
	if len(calls) != 1 || calls[0] != "spring=8888" || m.done || !m.rows[0].On {
		t.Fatalf("%v %+v", calls, m)
	}
	// A port no file names has no name to map.
	m.rows = append(m.rows, unibox.PortState{Name: "9090", Spec: "9090:9090"})
	pressPort(&m, "j")
	pressPort(&m, "m")
	if m.asking || !strings.Contains(m.View(), "--map") {
		t.Fatalf("%q", m.View())
	}
}

func TestDSaysWhetherANamedPortIsOnAtStartForThePerson(t *testing.T) {
	t.Parallel()
	calls := []string{}
	m := portsModel{sandbox: "dev", rows: []unibox.PortState{{Name: "spring", Spec: "8080:8080", Named: true}, {Name: "9090", Spec: "9090:9090"}}, setDefault: func(_, key string, on bool) ([]unibox.PortState, string, error) {
		calls = append(calls, fmt.Sprintf("%s %v", key, on))
		return []unibox.PortState{{Name: "spring", Spec: "8080:8080", Named: true, Default: on, DefaultYours: true}, {Name: "9090", Spec: "9090:9090"}}, "port spring is on", nil
	}}
	pressPort(&m, "d")
	if len(calls) != 1 || calls[0] != "spring true" || !strings.Contains(m.View(), "start on (yours)") || !strings.Contains(m.View(), "port spring is on") {
		t.Fatalf("%v\n%s", calls, m.View())
	}
	// Grouped, the port switched for this sandbox alone stands first.
	pressPort(&m, "k")
	pressPort(&m, "d")
	if len(calls) != 1 || !strings.Contains(m.View(), "name it under ports:") {
		t.Fatalf("%v\n%s", calls, m.View())
	}
}

func TestPortsAreSwitchedWithEnterAndTheArrowsTurnTabs(t *testing.T) {
	t.Parallel()
	rows := []unibox.PortState{{Name: "api", Spec: "8080:8080", Named: true, On: true}, {Name: "vite", Spec: "5173:5173", Named: true}}
	calls := []string{}
	m := portsModel{sandbox: "dev", rows: append([]unibox.PortState(nil), rows...), switchPort: func(_, key string, on bool) ([]unibox.PortState, string, error) {
		calls = append(calls, key+map[bool]string{true: " on", false: " off"}[on])
		if key == "api" && on {
			return nil, "", errors.New("host port 8080 is taken")
		}
		for i := range rows {
			if rows[i].Name == key {
				rows[i].On = on
			}
		}
		return append([]unibox.PortState(nil), rows...), "ports of sandbox dev: " + key, nil
	}}
	press := func(key string) { t.Helper(); pressPort(&m, key) }
	// Enter switches the port under the cursor; space does nothing.
	press(" ")
	press("enter")
	press("j")
	press("enter")
	press("j") // past the last stays on it
	if len(calls) != 2 || calls[0] != "api off" || calls[1] != "vite on" || m.cursor != 1 || m.rows[0].On || !m.rows[1].On {
		t.Fatalf("%v %d %+v", calls, m.cursor, m.rows)
	}
	if v := m.View(); !strings.Contains(v, "ports of sandbox dev: vite") || !strings.Contains(v, "> on   vite") || !strings.Contains(v, "  off  api") {
		t.Fatalf("%q", v)
	}
	// A switch that fails is said, and the list stays as it was.
	press("k")
	press("x")
	if m.err == nil || m.rows[0].On || !strings.Contains(m.View(), "host port 8080 is taken") {
		t.Fatalf("%v %+v", m.err, m.rows)
	}
	press("q")
	if !m.done || m.View() != "" {
		t.Fatal("q did not end it")
	}
	// With a tab for each sandbox, the arrows turn to another, read while
	// the list stays.
	tabbed := portsModel{sandbox: "dev", tabs: []string{"dev", "web"}, tabIDs: []string{"dev", "web"}, rows: rows, load: func(sandbox string) ([]unibox.PortState, bool, error) {
		return []unibox.PortState{{Name: "web-api", Spec: "9000:9000", Named: true}}, true, nil
	}}
	next, cmd := tabbed.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("l")})
	loading := next.(portsModel)
	if !loading.loading || loading.sandbox != "web" || !strings.Contains(loading.View(), "loading…") || cmd == nil {
		t.Fatalf("%+v", loading)
	}
	next, _ = loading.Update(cmd())
	if got := next.(portsModel); got.loading || len(got.rows) != 1 || got.rows[0].Name != "web-api" || len(calls) != 3 {
		t.Fatalf("%+v %v", got, calls)
	}
}

func TestAPortOfThePersonsIsAddedWithAAndForgottenWithR(t *testing.T) {
	t.Parallel()
	added, removed := []string{}, []string{}
	team := unibox.PortState{Name: "spring", Spec: "8080:8080", Named: true, Team: true, From: unibox.FromEnv}
	mine := unibox.PortState{Name: "api", Spec: "9000", Named: true, From: unibox.FromYours, On: true}
	m := portsModel{sandbox: "dev", addPort: func(_, name, spec string) ([]unibox.PortState, string, error) {
		added = append(added, name+" "+spec)
		return []unibox.PortState{mine, team}, "port api is named", nil
	}, removePort: func(_ string, row unibox.PortState) ([]unibox.PortState, string, error) {
		removed = append(removed, row.Name)
		return []unibox.PortState{team}, "forgot port api", nil
	}}
	// With no ports yet, one is added; esc leaves it without one.
	for _, k := range []string{"a", "x", "esc"} {
		pressPort(&m, k)
	}
	if m.adding != 0 || len(added) != 0 {
		t.Fatalf("%v %v", m.adding, added)
	}
	for _, k := range []string{"a", "a", "p", "i", "enter"} {
		pressPort(&m, k)
	}
	if v := m.View(); !strings.Contains(v, "mapping for api: _") {
		t.Fatalf("%q", v)
	}
	for _, k := range []string{"9", "0", "0", "1", "backspace", "0", "enter"} {
		pressPort(&m, k)
	}
	if len(added) != 1 || added[0] != "api 9000" || len(m.rows) != 2 || !strings.Contains(m.View(), "port api is named") {
		t.Fatalf("%v\n%s", added, m.View())
	}
	// One of the team's is not the person's to forget.
	pressPort(&m, "j")
	pressPort(&m, "r")
	if len(removed) != 0 || !strings.Contains(m.View(), "only a port of yours") {
		t.Fatalf("%v\n%s", removed, m.View())
	}
	pressPort(&m, "k")
	pressPort(&m, "r")
	if len(removed) != 1 || removed[0] != "api" || len(m.rows) != 1 {
		t.Fatalf("%v %+v", removed, m.rows)
	}
}

func TestSwitchingAPortMovesNoColumnAndNoLineWraps(t *testing.T) {
	t.Parallel()
	off := []unibox.PortState{{Name: "vite", Spec: "5173:5173", Named: true, Description: strings.Repeat("the dev server of the front end ", 4)}, {Name: "api", Spec: "8080", Named: true}}
	on := slices.Clone(off)
	on[0].On, on[0].Published = true, []api.PublishedPort{{HostIP: "127.0.0.1", HostPort: 5173, SandboxPort: 5173, Protocol: "tcp"}}
	on[1].On, on[1].Published = true, []api.PublishedPort{{HostIP: "127.0.0.1", HostPort: 54321, SandboxPort: 8080, Protocol: "tcp"}}
	view := func(rows []unibox.PortState) []string {
		m := portsModel{sandbox: "dev", all: rows, width: 90, height: 30}
		m.rows = m.arranged()
		return strings.Split(ansi.Strip(m.View()), "\n")
	}
	before, after := view(off), view(on)
	for _, l := range append(slices.Clone(before), after...) {
		if lipgloss.Width(l) >= 90 {
			t.Fatalf("a line wraps: %q", l)
		}
	}
	col := func(lines []string) int {
		for _, l := range lines {
			if strings.Contains(l, "vite") {
				return strings.Index(l, "the dev server")
			}
		}
		return -1
	}
	if col(before) < 0 || col(before) != col(after) {
		t.Fatalf("the description stood at %d and moved to %d:\n%s\n%s", col(before), col(after), strings.Join(before, "\n"), strings.Join(after, "\n"))
	}
}
