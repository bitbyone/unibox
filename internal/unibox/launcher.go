package unibox

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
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

// Open starts the commands behind the window in use, where the person
// goes when they are ready: a window each, or one new window of them in
// columns or rows, each split from the one before so they share it alike.
// A terminal is labelled with its title, by which the next is split off.
func (r rexLauncher) Open(ctx context.Context, layout, window string, terminals []Terminal) []error {
	errs := make([]error, len(terminals))
	split := map[string]string{"columns": "right", "rows": "below"}[layout]
	anchor := ""
	for i, t := range terminals {
		args := []string{"run", "--focus=false", "--shell=none", "--json", "--label", t.Title}
		if split != "" && anchor != "" {
			// The rest's share of what the one before holds: two thirds,
			// then a half, of three.
			left := len(terminals) - i
			args = append(args, "-b", anchor, "--split="+split, "--ratio", strconv.Itoa(100*left/(left+1)))
		}
		out, err := r.output(ctx, append(append(args, "--"), t.Command...))
		if errs[i] = err; err != nil {
			continue
		}
		if anchor == "" || split == "" {
			// A new window, named by its task, or the plan's of them all.
			var made struct {
				Window string `json:"window_id"`
			}
			name := t.Title
			if split != "" {
				name = window
			}
			if json.Unmarshal([]byte(out), &made) == nil && made.Window != "" && name != "" {
				_ = r.run(ctx, []string{"window", "rename", made.Window, name})
			}
		}
		anchor = t.Title
	}
	return errs
}

// Dialog starts a command floating over the asking session's window, and
// goes to it, as it asks there and then: Rex starts it split from the
// session's terminal, then floats it, so it is in that window. Should the
// float fail, the split still asks.
func (r rexLauncher) Dialog(ctx context.Context, command []string) error {
	args := []string{"run", "--split=below", "--label", "unibox", "--shell=none"}
	if r.block != "" {
		args = append(args, "-b", r.block)
	}
	out, err := r.output(ctx, append(append(args, "--"), command...))
	if err != nil || r.block == "" {
		return err
	}
	lines := strings.Fields(out)
	if len(lines) == 0 {
		return nil
	}
	float := fmt.Sprintf(`{"block_id":%q,"bounds":[0.1,0.08,0.8,0.8]}`, lines[len(lines)-1])
	_, _ = r.output(ctx, []string{"api", "call", "-s", r.block, "session.float_block", float})
	return nil
}

func (r rexLauncher) run(ctx context.Context, args []string) error {
	_, err := r.output(ctx, args)
	return err
}

func (r rexLauncher) output(ctx context.Context, args []string) (string, error) {
	c := exec.CommandContext(ctx, r.rex, args...)
	c.Env = os.Environ()
	out, err := c.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("rex %s: %s: %w", args[0], strings.TrimSpace(string(out)), err)
	}
	return string(out), nil
}
