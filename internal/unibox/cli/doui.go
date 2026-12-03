package cli

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/tobola/unibox/internal/unibox"
)

// unibox do alone, at a terminal, is a form: the sandbox, the agent, its
// model and effort - each the person's or the team's default to begin with
// - and what the person needs, written in a box that takes lines and
// pastes. It is modal: in normal mode the keys move between the fields
// and change them; i or enter on the box writes in it, esc leaves it.

const (
	doSandbox = iota
	doAgent
	doModel
	doEffort
	doRequest
	doPlan
	doFields
)

// doChoice is what the form ends with: what to plan, and how.
type doChoice struct {
	sandbox, agent, request string
	how                     unibox.DoAgent
}

// doBox is a sandbox the form offers, with its agents.
type doBox struct {
	name, env string
	agents    []string
}

type modelsLoaded struct {
	key    string
	models unibox.AgentModels
	err    error
}

type doFormModel struct {
	o       *options
	ctx     context.Context
	boxes   []doBox
	box     int
	agent   string
	model   string
	effort  string
	field   int
	writing bool
	typing  bool // the model's own id, typed
	request textarea.Model
	typed   textinput.Model
	// models are what each sandbox/agent said, loading those asked now.
	models  map[string]unibox.AgentModels
	loading map[string]bool
	errs    map[string]string
	chosen  *doChoice
	done    bool
	width   int
	note    string
}

func (o *options) newDoForm(ctx context.Context, boxes []doBox, start int) doFormModel {
	ta := textarea.New()
	ta.Placeholder = "what you need: tasks, their repositories, branches, how they open"
	ta.ShowLineNumbers = false
	ta.SetHeight(6)
	ta.CharLimit = 0
	ti := textinput.New()
	ti.Placeholder = "the agent's id of a model"
	m := doFormModel{o: o, ctx: ctx, boxes: boxes, box: start, field: doRequest, request: ta, typed: ti,
		models: map[string]unibox.AgentModels{}, loading: map[string]bool{}, errs: map[string]string{}}
	m.defaults()
	return m
}

// defaults takes the agent, model and effort the person or the team says
// for the sandbox chosen.
func (m *doFormModel) defaults() {
	b := m.boxes[m.box]
	state, _ := m.o.paths.ReadState()
	env, err := m.o.manager.Config.LoadEnv(b.env)
	if err != nil {
		m.agent, m.model, m.effort = cmp.Or(state.Sandboxes[b.name].Agent, ""), "", ""
		return
	}
	agent, how := m.o.manager.DoAgent(state.Sandboxes[b.name], env, "", unibox.DoAgent{})
	m.agent, m.model, m.effort = agent, how.Model, how.Effort
}

// agentDefaults takes the model and effort said for the agent chosen.
func (m *doFormModel) agentDefaults() {
	b := m.boxes[m.box]
	state, _ := m.o.paths.ReadState()
	if env, err := m.o.manager.Config.LoadEnv(b.env); err == nil {
		_, how := m.o.manager.DoAgent(state.Sandboxes[b.name], env, m.agent, unibox.DoAgent{})
		m.model, m.effort = how.Model, how.Effort
	}
}

func (m doFormModel) key() string { return m.boxes[m.box].name + "/" + m.agent }

// loadModels shows the models kept of the agent at once, and asks the
// agent again when there are none, they are stale, or the person asks.
func (m *doFormModel) loadModels(force bool) tea.Cmd {
	key, sandbox, agent := m.key(), m.boxes[m.box].name, m.agent
	if agent == "" || m.loading[key] {
		return nil
	}
	if kept, ok := m.o.paths.CachedModels(sandbox, agent); ok {
		m.models[key] = kept
		if !force && !kept.Stale() {
			return nil
		}
	}
	m.loading[key] = true
	delete(m.errs, key)
	ctx, o := m.ctx, m.o
	return func() tea.Msg {
		got, err := o.manager.LoadModels(ctx, sandbox, agent)
		return modelsLoaded{key, got, err}
	}
}

// modelChoices are the models offered: the default, then the agent's.
func (m doFormModel) modelChoices() []string {
	out := []string{""}
	out = append(out, m.models[m.key()].Models...)
	if m.model != "" && !slices.Contains(out, m.model) {
		out = append(out, m.model)
	}
	return out
}

func (m doFormModel) Init() tea.Cmd {
	mm := &m
	return tea.Batch(textarea.Blink, mm.loadModels(false))
}

func cycle[T comparable](list []T, now T, by int) T {
	if len(list) == 0 {
		return now
	}
	i := slices.Index(list, now)
	if i < 0 {
		i = 0
	}
	return list[(i+by+len(list))%len(list)]
}

func (m doFormModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.request.SetWidth(max(msg.Width-4, 20))
		return m, nil
	case modelsLoaded:
		m.loading[msg.key] = false
		if msg.err != nil {
			m.errs[msg.key] = msg.err.Error()
		} else {
			m.models[msg.key] = msg.models
		}
		return m, nil
	}
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		if m.writing {
			var cmd tea.Cmd
			m.request, cmd = m.request.Update(msg)
			return m, cmd
		}
		return m, nil
	}
	if key.String() == "ctrl+c" {
		m.done = true
		return m, tea.Quit
	}
	if key.String() == "ctrl+s" {
		return m.submit()
	}
	if m.writing {
		if key.Type == tea.KeyEsc {
			m.writing = false
			m.request.Blur()
			return m, nil
		}
		var cmd tea.Cmd
		m.request, cmd = m.request.Update(msg)
		return m, cmd
	}
	if m.typing {
		switch key.Type {
		case tea.KeyEnter:
			m.model, m.typing = strings.TrimSpace(m.typed.Value()), false
		case tea.KeyEsc:
			m.typing = false
		default:
			var cmd tea.Cmd
			m.typed, cmd = m.typed.Update(msg)
			return m, cmd
		}
		return m, nil
	}
	by := 0
	switch key.String() {
	case "q", "esc":
		m.done = true
		return m, tea.Quit
	case "up", "k", "shift+tab":
		m.field = (m.field + doFields - 1) % doFields
	case "down", "j", "tab":
		m.field = (m.field + 1) % doFields
	case "left", "h":
		by = -1
	case "right", "l", " ":
		by = 1
	case "i":
		if m.field == doRequest {
			m.writing = true
			return m, m.request.Focus()
		}
	case "enter":
		switch m.field {
		case doRequest:
			m.writing = true
			return m, m.request.Focus()
		case doPlan:
			return m.submit()
		}
		by = 1
	case "r":
		if m.field == doModel {
			return m, (&m).loadModels(true)
		}
	case "e":
		if m.field == doModel {
			m.typing = true
			m.typed.SetValue(m.model)
			return m, m.typed.Focus()
		}
	}
	if by == 0 {
		return m, nil
	}
	switch m.field {
	case doSandbox:
		m.box = (m.box + by + len(m.boxes)) % len(m.boxes)
		m.defaults()
		return m, (&m).loadModels(false)
	case doAgent:
		m.agent = cycle(m.boxes[m.box].agents, m.agent, by)
		m.agentDefaults()
		return m, (&m).loadModels(false)
	case doModel:
		m.model = cycle(m.modelChoices(), m.model, by)
	case doEffort:
		m.effort = cycle(append([]string{""}, unibox.Efforts...), m.effort, by)
	}
	return m, nil
}

func (m doFormModel) submit() (tea.Model, tea.Cmd) {
	request := strings.TrimSpace(m.request.Value())
	if request == "" {
		m.note = "say what you need first: i writes it"
		m.field = doRequest
		return m, nil
	}
	m.chosen = &doChoice{sandbox: m.boxes[m.box].name, agent: m.agent, request: request, how: unibox.DoAgent{Model: m.model, Effort: m.effort}}
	return m, tea.Quit
}

func (m doFormModel) View() string {
	if m.chosen != nil || m.done {
		return ""
	}
	var b strings.Builder
	b.WriteString(titleLine(listTitle.Render("unibox do"), m.o.contextCorner(), m.width) + "\n" + noticeLine(m.width) + "\n")
	or := func(v, unsaid string) string {
		if v == "" {
			return portHelp.Render(unsaid)
		}
		return v
	}
	key := m.key()
	models := ""
	switch {
	case m.loading[key]:
		models = portHelp.Render("  asking " + m.agent + " for its models…")
	case m.errs[key] != "":
		models = portErr.Render("  " + m.agent + " said no models: " + firstLineOf(m.errs[key]))
	case len(m.models[key].Models) > 0:
		models = portHelp.Render(fmt.Sprintf("  %d models, as %s said %s", len(m.models[key].Models), m.agent, ago(m.models[key].At)))
	}
	model := or(m.model, "the agent's default")
	if m.typing {
		model = m.typed.View()
	}
	rows := []struct{ label, value, extra string }{
		{"Sandbox", m.boxes[m.box].name, portHelp.Render("  env " + m.boxes[m.box].env)},
		{"Agent", or(m.agent, "none"), ""},
		{"Model", model, models},
		{"Effort", or(m.effort, "the agent's default"), ""},
	}
	for i, r := range rows {
		cursor := "  "
		if m.field == i {
			cursor = "> "
			r.value = taskPicked.Render(" " + r.value + " ")
		}
		fmt.Fprintf(&b, "%s%-8s %s%s\n", cursor, r.label, r.value, r.extra)
	}
	cursor := "  "
	if m.field == doRequest {
		cursor = "> "
	}
	mode := "normal"
	if m.writing {
		mode = "writing"
	}
	fmt.Fprintf(&b, "\n%sWhat you need %s\n%s\n", cursor, portHelp.Render("("+mode+")"), m.request.View())
	plan := "  Plan it"
	if m.field == doPlan {
		plan = "> " + taskPicked.Render(" Plan it ")
	}
	b.WriteString("\n" + plan + "\n")
	if m.note != "" {
		b.WriteString(portErr.Render(m.note) + "\n")
	}
	b.WriteString("\n")
	switch {
	case m.writing:
		b.WriteString(strings.Join(helpLines(m.width, "esc", "normal mode", "ctrl+s", "plan it"), "\n"))
	case m.typing:
		b.WriteString(strings.Join(helpLines(m.width, "enter", "take it", "esc", "back"), "\n"))
	default:
		keys := []string{"j/k", "field", "h/l enter", "change", "i/enter", "write", "ctrl+s", "plan it", "q", "quit"}
		if m.field == doModel {
			keys = append(keys, "r", "reload models", "e", "type an id")
		}
		b.WriteString(strings.Join(helpLines(m.width, keys...), "\n"))
	}
	return b.String() + "\n"
}

func firstLineOf(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// doForm puts the form to the person, and says what they chose, or nil.
func (o *options) doForm(ctx context.Context) (*doChoice, error) {
	state, err := o.paths.ReadState()
	if err != nil {
		return nil, err
	}
	boxes := []doBox{}
	for _, name := range sorted(state.Sandboxes) {
		sb := state.Sandboxes[name]
		agents := sorted(sb.Agents)
		if sb.Agent != "" && !slices.Contains(agents, sb.Agent) {
			agents = append([]string{sb.Agent}, agents...)
		}
		boxes = append(boxes, doBox{name: name, env: sb.Env, agents: agents})
	}
	if len(boxes) == 0 {
		return nil, unibox.Fail(4, "sandbox_not_found", "unibox do plans with a sandbox's agent, and there is none; unibox sandbox create makes one")
	}
	var target unibox.Request
	o.defaultTarget(&target)
	start := max(slices.IndexFunc(boxes, func(b doBox) bool { return b.name == target.Sandbox }), 0)
	out, err := tea.NewProgram(o.newDoForm(ctx, boxes, start), tea.WithInput(o.input), tea.WithOutput(o.log), tea.WithContext(ctx)).Run()
	if err != nil {
		return nil, err
	}
	return out.(doFormModel).chosen, nil
}
