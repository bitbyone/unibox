package cli

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/tobola/unibox/internal/unibox"
)

// portsModel is unibox port at a terminal: a running sandbox's ports, one
// to a line, each switched on or off where it stands. A switch is applied
// at once, as port on and off apply it, so the list always says what is
// published.
type portsModel struct {
	sandbox string
	rows    []unibox.PortState
	cursor  int
	busy    bool
	err     error
	note    string
	done    bool
	// hostPort is being typed while asking: the host port to publish the
	// named port under the cursor at, as port on name=HOST_PORT does.
	asking   bool
	hostPort string
	// adding is 1 while a new port's name is typed, 2 while its mapping
	// is, as port add takes them.
	adding           int
	newName, newSpec string
	// switchPort publishes or unpublishes a port and reads the ports anew,
	// with the last line it would have said.
	switchPort func(sandbox, key string, on bool) ([]unibox.PortState, string, error)
	// setDefault has a named port on or off at each start, for the person,
	// and reads the ports anew.
	setDefault func(sandbox, key string, on bool) ([]unibox.PortState, string, error)
	// addPort names a port of the person's for the env and publishes it;
	// removePort forgets one of theirs. Both read the ports anew.
	addPort    func(sandbox, name, spec string) ([]unibox.PortState, string, error)
	removePort func(sandbox string, row unibox.PortState) ([]unibox.PortState, string, error)
	// movePort moves a port of the person's to another scope - env,
	// env-repo or every - which moving asks for.
	movePort func(sandbox, name, to string) ([]unibox.PortState, string, error)
	moving   bool
	// width and height are the terminal's: the keys are wrapped to the
	// one, the rows scroll within the other.
	width, height int
	// context stands in the title's corner: where commands work.
	context string
	// tabs are each sandbox, tab the one shown, tabMark the context's;
	// turned says the list ended to show turnTo. running says the
	// sandbox runs, so its ports switch.
	tabs         []string
	tab, tabMark int
	stopped      bool
	// tabIDs are the sandbox of each tab, and load reads one's ports while
	// this one's are shown: loading says they are read, in a frame of the
	// lines the list took.
	tabIDs  []string
	load    func(sandbox string) ([]unibox.PortState, bool, error)
	loading bool
	frame   int
	// all are the sandbox's ports, rows those shown: grouped by where each
	// is named, and while narrow, without those of a wider layer that the
	// env says nothing of.
	all    []unibox.PortState
	narrow bool
}

// portGroup is the heading a port stands under, by where it is named,
// from the sandbox's own to every env's, its rank, and whether it is
// another layer's the env says nothing of.
func portGroup(p unibox.PortState) (string, int, bool) {
	switch {
	case !p.Named:
		return "this sandbox", 0, false
	case p.From == unibox.FromProject:
		return "projects", 1, false
	case p.From == unibox.FromRepo || p.From == unibox.FromYoursEnvRepo:
		return "env repo", 3, !p.DefaultYours
	case p.From == unibox.FromYoursAll:
		return "every env", 4, !p.DefaultYours
	}
	return "this env", 2, false
}

// arranged are the rows shown of all: grouped, and narrowed.
func (m portsModel) arranged() []unibox.PortState {
	out := slices.Clone(m.all)
	if m.narrow {
		out = slices.DeleteFunc(out, func(p unibox.PortState) bool { _, _, wide := portGroup(p); return wide })
	}
	slices.SortStableFunc(out, func(a, b unibox.PortState) int {
		_, ra, _ := portGroup(a)
		_, rb, _ := portGroup(b)
		return cmp.Compare(ra, rb)
	})
	return out
}

// portsLoaded are a tab's ports, read while another's were shown.
type portsLoaded struct {
	tab     int
	rows    []unibox.PortState
	running bool
	err     error
}

type portsSwitched struct {
	rows []unibox.PortState
	note string
	err  error
}

func (m portsModel) Init() tea.Cmd { return nil }

func (m portsModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case portsLoaded:
		if msg.tab != m.tab {
			return m, nil
		}
		m.loading, m.err, m.note = false, msg.err, ""
		if msg.err == nil {
			m.all, m.stopped, m.cursor = msg.rows, !msg.running, 0
			m.rows = m.arranged()
		}
	case portsSwitched:
		m.busy, m.err, m.note = false, msg.err, msg.note
		if msg.err == nil {
			// The cursor stays on its port, wherever it is now.
			at := ""
			if m.cursor < len(m.rows) {
				at = m.rows[m.cursor].Name
			}
			m.all = msg.rows
			m.rows = m.arranged()
			if i := slices.IndexFunc(m.rows, func(p unibox.PortState) bool { return p.Name == at }); i >= 0 {
				m.cursor = i
			}
			m.cursor = min(m.cursor, max(len(m.rows)-1, 0))
		}
	case tea.KeyMsg:
		if m.asking {
			return m.ask(msg)
		}
		if m.moving {
			m.moving = false
			to := map[string]string{"e": "env", "r": "env-repo", "g": "every"}[msg.String()]
			if to == "" || m.movePort == nil {
				return m, nil
			}
			row := m.rows[m.cursor]
			m.busy, m.err, m.note = true, nil, ""
			return m, func() tea.Msg {
				rows, note, err := m.movePort(m.sandbox, row.Name, to)
				return portsSwitched{rows, note, err}
			}
		}
		if m.adding > 0 {
			return m.add(msg)
		}
		if to := tabKey(msg.String(), len(m.tabs), m.tab, true); to >= 0 && !m.busy && m.load != nil && to < len(m.tabIDs) {
			// The list stays, its rows a loader, until the tab is read.
			m.frame = strings.Count(m.View(), "\n")
			m.tab, m.sandbox, m.loading, m.err, m.note = to, m.tabIDs[to], true, nil, ""
			load, sandbox := m.load, m.tabIDs[to]
			return m, func() tea.Msg {
				rows, running, err := load(sandbox)
				return portsLoaded{to, rows, running, err}
			}
		}
		if m.loading && msg.String() != "ctrl+c" && msg.String() != "q" {
			return m, nil
		}
		switch msg.String() {
		case "ctrl+c", "q", "esc":
			m.done = true
			return m, tea.Quit
		case "v":
			if m.all == nil {
				m.all = m.rows
			}
			m.narrow, m.cursor = !m.narrow, 0
			m.rows = m.arranged()
		case "up", "k":
			m.cursor = max(m.cursor-1, 0)
		case "down", "j":
			m.cursor = min(m.cursor+1, max(len(m.rows)-1, 0))
		case "enter", "x":
			return m.turn(func(on bool) bool { return !on })
		case "d":
			if m.busy || len(m.rows) == 0 || m.setDefault == nil {
				break
			}
			row := m.rows[m.cursor]
			if !row.Named {
				m.err, m.note = nil, "a port no file names is on only until the sandbox stops; name it under ports: in your config.yaml"
				break
			}
			m.busy, m.err, m.note = true, nil, ""
			return m, func() tea.Msg {
				rows, note, err := m.setDefault(m.sandbox, row.Name, !row.Default)
				return portsSwitched{rows, note, err}
			}
		case "a":
			if m.busy || m.addPort == nil {
				break
			}
			m.adding, m.newName, m.newSpec, m.err, m.note = 1, "", "", nil, ""
		case "r":
			if m.busy || len(m.rows) == 0 || m.removePort == nil {
				break
			}
			row := m.rows[m.cursor]
			if !row.Named || !unibox.IsYours(row.From) {
				m.err, m.note = nil, "only a port of yours is forgotten here; d has one of the team's off at each start"
				break
			}
			m.busy, m.err, m.note = true, nil, ""
			return m, func() tea.Msg {
				rows, note, err := m.removePort(m.sandbox, row)
				return portsSwitched{rows, note, err}
			}
		case "s":
			if m.busy || len(m.rows) == 0 || m.movePort == nil {
				break
			}
			if row := m.rows[m.cursor]; !row.Named || !unibox.IsYours(row.From) {
				m.err, m.note = nil, "only a port of yours moves; the team's and a project's stay where they are said"
				break
			}
			m.moving, m.err, m.note = true, nil, ""
		case "m":
			if m.busy || len(m.rows) == 0 {
				break
			}
			if !m.rows[m.cursor].Named {
				m.err, m.note = nil, "a port no file names moves with unibox port on --map"
				break
			}
			m.asking, m.hostPort, m.err, m.note = true, "", nil, ""
		}
	}
	return m, nil
}

// ask takes the host port typed for the port under the cursor, and on
// enter publishes the port there.
func (m portsModel) ask(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.asking = false
	case tea.KeyBackspace:
		if m.hostPort != "" {
			m.hostPort = m.hostPort[:len(m.hostPort)-1]
		}
	case tea.KeyEnter:
		m.asking = false
		if m.hostPort == "" {
			return m, nil
		}
		key := m.rows[m.cursor].Name + "=" + m.hostPort
		m.busy = true
		return m, func() tea.Msg {
			rows, note, err := m.switchPort(m.sandbox, key, true)
			return portsSwitched{rows, note, err}
		}
	case tea.KeyRunes:
		for _, r := range msg.Runes {
			if r >= '0' && r <= '9' && len(m.hostPort) < 5 {
				m.hostPort += string(r)
			}
		}
	}
	return m, nil
}

// add takes a new port's name and then its mapping, and on the last
// enter names and publishes it.
func (m portsModel) add(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	field := &m.newName
	if m.adding == 2 {
		field = &m.newSpec
	}
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.adding = 0
	case tea.KeyBackspace:
		if *field != "" {
			*field = (*field)[:len(*field)-1]
		}
	case tea.KeyEnter:
		if *field == "" {
			break
		}
		if m.adding == 1 {
			m.adding = 2
			break
		}
		m.adding, m.busy = 0, true
		name, spec := m.newName, m.newSpec
		return m, func() tea.Msg {
			rows, note, err := m.addPort(m.sandbox, name, spec)
			return portsSwitched{rows, note, err}
		}
	case tea.KeyRunes:
		for _, r := range msg.Runes {
			if r > ' ' && r < 127 && len(*field) < 64 {
				*field += string(r)
			}
		}
	}
	return m, nil
}

// turn switches the port under the cursor, unless it is so already or a
// switch is under way.
func (m portsModel) turn(to func(bool) bool) (tea.Model, tea.Cmd) {
	if m.busy || len(m.rows) == 0 {
		return m, nil
	}
	if m.stopped {
		m.err, m.note = nil, "sandbox "+m.sandbox+" is not running; its ports switch once it runs (unibox resume, unibox sandbox shell)"
		return m, nil
	}
	row := m.rows[m.cursor]
	on := to(row.On)
	if on == row.On {
		return m, nil
	}
	m.busy, m.err, m.note = true, nil, ""
	return m, func() tea.Msg {
		rows, note, err := m.switchPort(m.sandbox, row.Name, on)
		return portsSwitched{rows, note, err}
	}
}

// View draws the list cut to the terminal's width: a line that wrapped
// would leave the list no longer drawn over in place, and the terminal
// would redraw it whole at the next switch.
func (m portsModel) View() string {
	v := m.view()
	if m.width <= 0 || v == "" {
		return v
	}
	lines := strings.Split(strings.TrimSuffix(v, "\n"), "\n")
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.width-1, "…")
	}
	return strings.Join(lines, "\n") + "\n"
}

func (m portsModel) view() string {
	if m.done {
		return ""
	}
	var b strings.Builder
	title := listTitle.Render("Ports of sandbox " + m.sandbox + ", until it next starts")
	if len(m.tabs) > 1 {
		title = tabsTitle("Ports", m.tabs, m.tab, m.tabMark-1, m.width, m.context)
	}
	fmt.Fprintf(&b, "%s\n%s\n", titleLine(title, m.context, m.width), noticeLine(m.width))
	if m.loading {
		b.WriteString("\n" + portHelp.Render("  loading…") + "\n")
		for n := 4; n < m.frame-1; n++ {
			b.WriteString("\n")
		}
		b.WriteString(strings.Join(helpLines(m.width, "←/→ h/l", "tab", "q", "quit"), "\n") + "\n")
		return b.String()
	}
	if m.stopped {
		b.WriteString(portHelp.Render("  sandbox "+m.sandbox+" is not running: its ports switch once it runs") + "\n")
	}
	nameW, specW, startW, urlW := 4, 7, 0, 0
	url := func(r unibox.PortState) string { return cmp.Or(strings.Join(portURLs(r), " "), "-") }
	for _, r := range m.rows {
		nameW, specW, startW, urlW = max(nameW, len(r.Name)), max(specW, len(r.Spec)), max(startW, len(atStart(r))), max(urlW, len(url(r)), len(urlRoom(r)))
	}
	tabKeys := []string{}
	if len(m.tabs) > 1 {
		tabKeys = []string{"←/→ h/l", "tab"}
	}
	view := []string{"v", "only this env"}
	if m.narrow {
		view = []string{"v", "show all"}
	}
	keys := helpLines(m.width, append(append(tabKeys, view...), "enter/x", "switch", "m", "on another host port", "d", "on/off at start", "a", "add yours", "r", "forget yours", "s", "move yours", "q", "done")...)
	// The title, the lines of how many more, the blank one, the note, the
	// keys and the line the cursor is left on take the rest.
	groups := map[string]bool{}
	for _, r := range m.rows {
		g, _, _ := portGroup(r)
		groups[g] = true
	}
	first, end := rowWindow(len(m.rows), m.cursor, listRoom(m.height, len(keys)+8+len(groups)))
	if l := moreAbove(first); l != "" {
		b.WriteString(l + "\n")
	}
	for i := first; i < end; i++ {
		r := m.rows[i]
		if g, _, _ := portGroup(r); i == first || func() bool { h, _, _ := portGroup(m.rows[i-1]); return h != g }() {
			n := 0
			for _, o := range m.rows {
				if h, _, _ := portGroup(o); h == g {
					n++
				}
			}
			fmt.Fprintf(&b, "%s\n", portHelp.Render(fmt.Sprintf("  ── %s · %d", g, n)))
		}
		mark, state := "  ", portOff.Render("off")
		if r.On {
			state = portOn.Render("on ")
		}
		name := fmt.Sprintf("%-*s", nameW, r.Name)
		if i == m.cursor {
			mark, name = cursorMark(), portCursor.Render(name)
		}
		about := r.Description
		if r.From == unibox.FromProject {
			about = strings.TrimSuffix("project "+r.Project+" · "+about, " · ")
		}
		line := fmt.Sprintf("%s%s  %s  %-*s  %-*s  %-*s  %s", mark, state, name, startW, atStart(r), specW, r.Spec, urlW, url(r), about)
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	if l := moreBelow(first, end, len(m.rows)); l != "" {
		b.WriteString(l + "\n")
	}
	b.WriteString("\n")
	if m.adding > 0 {
		if m.adding == 1 {
			fmt.Fprintf(&b, "name of the new port: %s_\n", m.newName)
			b.WriteString(portHelp.Render("lower case letters, digits and dashes, e.g. api") + "\n")
		} else {
			fmt.Fprintf(&b, "mapping for %s: %s_\n", m.newName, m.newSpec)
			b.WriteString(portHelp.Render("[[HOST_IP:]HOST_PORT:]SANDBOX_PORT[/PROTOCOL]: 8080 takes any free host port, 18080:8080 host port 18080") + "\n")
		}
		b.WriteString(strings.Join(helpLines(m.width, "enter", map[int]string{1: "next", 2: "add and publish it"}[m.adding], "esc", "cancel"), "\n") + "\n")
		return b.String()
	}
	if m.moving {
		fmt.Fprintf(&b, "move port %s to:\n", m.rows[m.cursor].Name)
		b.WriteString(strings.Join(helpLines(m.width, "e", "the env alone", "r", "every env of its env repo", "g", "every env", "esc", "cancel"), "\n") + "\n")
		return b.String()
	}
	if m.asking {
		fmt.Fprintf(&b, "host port for %s: %s_\n", m.rows[m.cursor].Name, m.hostPort)
		b.WriteString(strings.Join(helpLines(m.width, "enter", "publish it there", "esc", "cancel"), "\n") + "\n")
		return b.String()
	}
	switch {
	case m.busy:
		b.WriteString("switching...\n")
	case m.err != nil:
		b.WriteString(portErr.Render(m.err.Error()) + "\n")
	case m.note != "":
		b.WriteString(portHelp.Render(m.note) + "\n")
	default:
		b.WriteString("\n")
	}
	b.WriteString(strings.Join(keys, "\n") + "\n")
	return b.String()
}

// atStart says whether a port is published at each start, and when that is
// the person's say rather than the files'.
func atStart(r unibox.PortState) string {
	if !r.Named {
		return "-"
	}
	s := "start " + map[bool]string{true: "on", false: "off"}[r.Default]
	if r.DefaultYours {
		s += " (yours)"
	}
	return s
}

// portURLs are the addresses a port is published at, for a browser.
func portURLs(p unibox.PortState) []string { return p.URLs() }

// urlRoom is as long as the address a port off would be published at, so
// switching it on leaves the columns where they are.
func urlRoom(r unibox.PortState) string {
	s, err := unibox.ParsePortSpec(r.Spec)
	if err != nil || !strings.HasPrefix(cmp.Or(s.Protocol, "tcp"), "tcp") {
		return ""
	}
	host, port := cmp.Or(s.HostIP, "127.0.0.1"), "65535"
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if s.HostPort > 0 {
		port = strconv.Itoa(s.HostPort)
	}
	return "http://" + host + ":" + port
}
