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
