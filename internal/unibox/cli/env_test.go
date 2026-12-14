package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
)

func runCLI(t *testing.T, paths unibox.Paths, args ...string) (string, error) {
	t.Helper()
	out, _, err := run(t, paths, "", args...)
	return out, err
}

func TestEnvsNameTheTeamsFilesAndShowWhatIsMissing(t *testing.T) {
	t.Parallel()
	paths := unibox.Paths{Config: t.TempDir(), Cache: t.TempDir()}
	dir := t.TempDir()
	file := filepath.Join(dir, "dev.sbxenv.yaml")
	if err := os.WriteFile(file, []byte("name: team-dev\nagent: sbx-kit-copilot\nargs:\n  user: {required: true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runCLI(t, paths, "env", "add", "dev", file)
	if err != nil || !strings.Contains(out, "sandbox team-dev") || !strings.Contains(out, "[user]") {
		t.Fatal(out, err)
	}
	cfg, _ := paths.LoadConfig()
	if cfg.Context.Env != "dev" || cfg.Envs["dev"].Files[0] != file {
		t.Fatal(cfg)
	}
	if out, err = runCLI(t, paths, "env", "show"); err != nil || !strings.Contains(out, "missing") {
		t.Fatal(out, err)
	}
	if _, err = runCLI(t, paths, "env", "add", "bad", filepath.Join(dir, "absent.yaml")); err == nil {
		t.Fatal("an absent file was added")
	}
	if _, err = runCLI(t, paths, "env", "rm", "dev"); err != nil {
		t.Fatal(err)
	}
	if cfg, _ = paths.LoadConfig(); len(cfg.Envs) != 0 || cfg.Context.Env != "" {
		t.Fatal(cfg)
	}
}

func TestEnvsListEachSandboxSoOneOfTwoIsTheDefault(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	if out, _, err := run(t, paths, "", "env", "ls"); err != nil || !strings.Contains(out, "dev (default)  team-dev (not made)") {
		t.Fatalf("%v %q", err, out)
	}
	addSandboxes(t, paths, "dev-a", "dev-b")
	if _, _, err := run(t, paths, "", "context", "use", "-s", "dev-b"); err != nil {
		t.Fatal(err)
	}
	out, _, err := run(t, paths, "", "env", "ls")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[1], "dev ") || !strings.Contains(lines[1], "dev-a") || !strings.HasPrefix(lines[2], "dev (default)") || !strings.Contains(lines[2], "dev-b") {
		t.Fatalf("%q", out)
	}
}

func TestSpaceMakesTheSandboxUnderTheCursorTheDefault(t *testing.T) {
	t.Parallel()
	var m tea.Model = sandboxesModel{rows: []api.Sandbox{{Name: "dev-a", Env: "dev"}, {Name: "dev-b", Env: "dev"}}, current: "dev-a"}
	if v := ansi.Strip(m.View()); !strings.Contains(v, "dev-a (default)") || !strings.Contains(v, "make default") {
		t.Fatalf("%s", v)
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")})
	if c := m.(sandboxesModel).chosen; c == nil || c.kind != "default" || c.sandbox != "dev-b" {
		t.Fatalf("%+v", c)
	}
}

// Serial: it sets UNIBOX_ENV and UNIBOX_SANDBOX.
func TestUniboxEnvNeverPairsWithAnotherEnvsSandbox(t *testing.T) {
	paths := cliFixture(t)
	cfg, err := paths.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Envs["web"] = cfg.Envs["dev"]
	if err := paths.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	addSandboxes(t, paths, "dev-a")
	if err := paths.State(func(s *unibox.State) error {
		s.Sandboxes["web-1"] = api.Sandbox{Name: "web-1", Env: "web"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, paths, "", "context", "use", "-s", "dev-a"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("UNIBOX_ENV", "web")
	if out, _, err := run(t, paths, "", "context", "--json"); err != nil || !strings.Contains(out, `"sandbox": "web-1"`) || !strings.Contains(out, `"env": "web"`) {
		t.Fatalf("%v %s", err, out)
	}
	t.Setenv("UNIBOX_SANDBOX", "dev-a")
	if _, _, err := run(t, paths, "", "context"); err == nil || !strings.Contains(err.Error(), "UNIBOX_SANDBOX dev-a is a sandbox of env dev") {
		t.Fatalf("%v", err)
	}
}
