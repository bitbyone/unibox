package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/tobola/unibox/internal/unibox"
)

func TestUniboxDoAloneIsAFormOfWhatAPlanIsAskedWith(t *testing.T) {
	paths := cliFixture(t)
	var out, log bytes.Buffer
	o := &options{paths: paths, input: strings.NewReader(""), output: &out, log: &log}
	root := o.root()
	root.SetArgs([]string{"version"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	m := o.newDoForm(context.Background(), []doBox{{name: "dev", env: "dev", agents: []string{"claude", "copilot"}}}, 0)
	press := func(keys ...any) {
		t.Helper()
		for _, k := range keys {
			var msg tea.KeyMsg
			switch k := k.(type) {
			case tea.KeyType:
				msg = tea.KeyMsg{Type: k}
			case string:
				msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
			}
			next, _ := m.Update(msg)
			m = next.(doFormModel)
		}
	}
	// It starts writing what the person needs.
	if m.field != doRequest || !m.writing {
		t.Fatalf("%+v", m.field)
	}
	// Nothing written, nothing is planned.
	press(tea.KeyEsc, tea.KeyCtrlS)
	if m.chosen != nil || !strings.Contains(m.View(), "say what you need first") {
		t.Fatalf("%+v", m.chosen)
	}
	// i writes; esc is normal mode again, where j and k are fields.
	press("i", "two tasks side by side", tea.KeyEnter, "removed when done", tea.KeyEsc)
	if m.writing || !strings.Contains(m.View(), "normal") {
		t.Fatal("still writing after esc")
	}
	// Up to the agent, changed by l, which takes its defaults; then down
	// to the effort, changed twice.
	press("k", "k", "k", "l", "j", "j", "l", "l")
	press(tea.KeyCtrlS)
	c := m.chosen
	if c == nil || c.sandbox != "dev" || c.request != "two tasks side by side\nremoved when done" || c.how.Effort != "minimal" || c.agent == "" {
		t.Fatalf("%+v", c)
	}
	// q in normal mode leaves it, planning nothing.
	m = o.newDoForm(context.Background(), []doBox{{name: "dev", env: "dev", agents: []string{"claude"}}}, 0)
	press(tea.KeyEsc, "q")
	if !m.done || m.chosen != nil {
		t.Fatalf("%+v", m)
	}
}

func TestEffortsAreTheAgentsDefaultFirst(t *testing.T) {
	t.Parallel()
	if got := cycle(append([]string{""}, unibox.Efforts...), "", 1); got != "none" {
		t.Fatal(got)
	}
}

func TestTheModelIsADropdownFilteredFuzzily(t *testing.T) {
	paths := cliFixture(t)
	var out, log bytes.Buffer
	o := &options{paths: paths, input: strings.NewReader(""), output: &out, log: &log}
	root := o.root()
	root.SetArgs([]string{"version"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	m := o.newDoForm(context.Background(), []doBox{{name: "dev", env: "dev", agents: []string{"copilot"}}}, 0)
	m.agent, m.model = "copilot", ""
	m.models[m.key()] = unibox.AgentModels{Models: []string{"claude-sonnet-5.5", "claude-haiku-5.5", "gpt-5.2-codex"}}
	press := func(keys ...any) {
		t.Helper()
		for _, k := range keys {
			var msg tea.KeyMsg
			switch k := k.(type) {
			case tea.KeyType:
				msg = tea.KeyMsg{Type: k}
			case string:
				msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
			}
			next, _ := m.Update(msg)
			m = next.(doFormModel)
		}
	}
	// enter on the model opens the dropdown, every model in it.
	press(tea.KeyEsc, "k", "k", tea.KeyEnter)
	if !m.picking || !strings.Contains(m.View(), "gpt-5.2-codex") {
		t.Fatalf("no dropdown:\n%s", m.View())
	}
	// / filters fuzzily, and enter takes the best match.
	press("/", "hku", tea.KeyEnter)
	if m.picking || m.model != "claude-haiku-5.5" {
		t.Fatalf("%q picking=%v", m.model, m.picking)
	}
	// j and k move within it; esc closes it, keeping the model.
	press(tea.KeyEnter, "j", tea.KeyEsc)
	if m.picking || m.model != "claude-haiku-5.5" {
		t.Fatalf("%q", m.model)
	}
	// A filter that matches nothing takes what was typed as the id.
	press("/", "o9-mini", tea.KeyEnter)
	if m.model != "o9-mini" {
		t.Fatalf("%q", m.model)
	}
}
