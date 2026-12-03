package unibox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// FindLauncher is the terminal multiplexer unibox runs in that it can open
// terminals of, or nil: Rex, told by REX_SERVER.
func FindLauncher() Launcher {
	if os.Getenv("REX_SERVER") == "" {
		return nil
	}
	rex, err := exec.LookPath("rex")
	if err != nil {
		return nil
	}
	return rexLauncher{rex: rex, block: os.Getenv("REX_BLOCK")}
}

// rexLauncher opens Rex's windows and panes with its own CLI, as the
// person's: rex finds its server by their environment, which a command of
// the host's filtered one would lack.
type rexLauncher struct{ rex, block string }

func (r rexLauncher) Name() string { return "Rex" }

// Open starts a command in a window of its own, behind the one in use: the
// person goes to it when they are ready.
func (r rexLauncher) Open(ctx context.Context, title string, command []string) error {
	return r.run(ctx, append([]string{"run", "--focus=false", "--shell=none", "--"}, command...))
}

// Beside starts a command in a pane under the orchestrator's, and goes to
// it, as it asks there and then.
func (r rexLauncher) Beside(ctx context.Context, command []string) error {
	args := []string{"run", "--split=below", "--ratio", "45", "--shell=none"}
	if r.block != "" {
		args = append(args, "-b", r.block)
	}
	return r.run(ctx, append(append(args, "--"), command...))
}

func (r rexLauncher) run(ctx context.Context, args []string) error {
	c := exec.CommandContext(ctx, r.rex, args...)
	c.Env = os.Environ()
	out, err := c.CombinedOutput()
	if err != nil {
		return fmt.Errorf("rex %s: %s: %w", args[0], strings.TrimSpace(string(out)), err)
	}
	return nil
}
