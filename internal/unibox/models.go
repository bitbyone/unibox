package unibox

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The models an agent offers are asked of the agent in its sandbox, as a
// kit fixes its version and the person's account what it may use, and are
// kept on the host for modelsKeep: a list asked again only when older, or
// when the person asks.

// modelsKeep is how long the models an agent said stand before they are
// asked again.
const modelsKeep = 5 * 24 * time.Hour

// AgentModels are the models an agent of a sandbox offers, by the ids its
// --model takes; empty where unibox knows no way to ask, as of codex, and
// any id the person types is taken there.
type AgentModels struct {
	Models []string  `json:"models"`
	At     time.Time `json:"at"`
}

// Stale says whether the list is old enough to be asked again.
func (a AgentModels) Stale() bool { return time.Since(a.At) > modelsKeep }

// claudeModels are the aliases claude takes for its current models.
var claudeModels = []string{"haiku", "sonnet", "opus"}

// modelsFile keeps what each sandbox's agents said, by sandbox/agent.
func (p Paths) modelsFile() string {
	return filepath.Join(cmpOr(p.Cache, p.Config), "models.json")
}

func (p Paths) readModels() map[string]AgentModels {
	out := map[string]AgentModels{}
	if b, err := os.ReadFile(p.modelsFile()); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

// CachedModels are the models kept of a sandbox's agent, and whether any
// are.
func (p Paths) CachedModels(sandbox, agent string) (AgentModels, bool) {
	m, ok := p.readModels()[sandbox+"/"+agent]
	return m, ok
}

// LoadModels asks a sandbox's agent which models it offers, and keeps them.
func (m *Manager) LoadModels(ctx context.Context, sandbox, agent string) (AgentModels, error) {
	got := AgentModels{At: time.Now()}
	switch agent {
	case "claude":
		got.Models = slices.Clone(claudeModels)
	case "copilot", "opencode":
		args := map[string][]string{"copilot": {"copilot", "help", "config"}, "opencode": {"opencode", "models"}}[agent]
		var out bytes.Buffer
		if err := m.SBX.Exec(ctx, sandbox, Command{Args: args, Directory: "/tmp", Output: &out}).Run(); err != nil {
			return got, err
		}
		if agent == "copilot" {
			got.Models = copilotModels(out.String())
		} else {
			got.Models = strings.Fields(out.String())
		}
	}
	lock, err := LockFile(m.Paths.modelsFile()+".lock", false, true)
	if err == nil {
		defer lock.Close()
	}
	all := m.Paths.readModels()
	all[sandbox+"/"+agent] = got
	if b, err := json.MarshalIndent(all, "", "  "); err == nil {
		_ = os.MkdirAll(filepath.Dir(m.Paths.modelsFile()), 0o700)
		_ = os.WriteFile(m.Paths.modelsFile(), b, 0o600)
	}
	return got, nil
}

// copilotModels reads the ids copilot help config lists under its model
// setting, one quoted to a line.
func copilotModels(help string) []string {
	out := []string{}
	in := false
	for _, line := range strings.Split(help, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "`model`:"):
			in = true
		case in && strings.HasPrefix(trimmed, `- "`):
			out = append(out, strings.Trim(strings.TrimPrefix(trimmed, "- "), `"`))
		case in && trimmed != "":
			return out
		}
	}
	return out
}
