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

// FindLauncher is a terminal unibox can open terminals in, or nil when the
// person has none it supports: Rex, which unibox runs in when REX_SERVER
// says so, or which is installed beside the terminal it runs in.
func FindLauncher() Launcher {
	rex, err := exec.LookPath("rex")
	if err != nil {
		return nil
	}
	if os.Getenv("REX_SERVER") == "" {
		// Not in Rex, there is no session in use: what opens, opens in a
		// session of its own, which the person finds in Rex.
		return rexLauncher{rex: rex, outside: true}
	}
	return rexLauncher{rex: rex, block: os.Getenv("REX_BLOCK")}
}

// SupportedTerminals says which terminals unibox opens tasks in, for a
// person who has none of them.
const SupportedTerminals = "Rex (https://www.superlogical.com/rex/)"

// rexLauncher opens Rex's windows and panes with its own CLI, as the
// person's: rex finds its server by their environment, which a command of
// the host's filtered one would lack. Outside Rex, it opens a session.
type rexLauncher struct {
	rex, block string
	outside    bool
}

func (r rexLauncher) Name() string { return "Rex" }

// Open starts the commands behind the window in use, where the person
// goes when they are ready, or in a new session: a window each, or one new
// window of them as layout lays them out. A terminal is labelled with its
// title; a window of its own is named by it, one of several by window.
func (r rexLauncher) Open(ctx context.Context, layout, session, window string, terminals []Terminal) []error {
	if r.outside && session == "" {
		session = cmpOr(window, "unibox")
	}
	errs := make([]error, len(terminals))
	blocks := make([]string, len(terminals))
	sessionID := ""
	for n, step := range Placements(layout, len(terminals)) {
		t := terminals[step.Index]
		name := t.Title
		if layout != "" && layout != "windows" {
			name = window
		}
		if n == 0 && session != "" {
			// A new session's first window holds the first terminal.
			out, err := r.output(ctx, append([]string{"new", session, "--window", name, "--json", "--shell=none", "--"}, t.Command...))
			var made struct {
				Session string `json:"session_id"`
				Windows []struct {
					Blocks []string `json:"block_ids"`
				} `json:"initial_windows"`
			}
			if errs[step.Index] = err; err != nil {
				continue
			}
			if err := json.Unmarshal([]byte(out), &made); err != nil || len(made.Windows) == 0 || len(made.Windows[0].Blocks) == 0 {
				errs[step.Index] = fmt.Errorf("rex said nothing of the session it made: %s", strings.TrimSpace(out))
				continue
			}
			sessionID, blocks[step.Index] = made.Session, made.Windows[0].Blocks[0]
			label := fmt.Sprintf(`{"block_id":%q,"label":%q}`, blocks[step.Index], t.Title)
			_ = r.run(ctx, []string{"api", "call", "-s", sessionID, "session.set_block_label", label})
			continue
		}
		args := []string{"run", "--focus=false", "--shell=none", "--json", "--label", t.Title}
		if sessionID != "" {
			args = append(args, "-s", sessionID)
		}
		if step.Anchor >= 0 {
			if blocks[step.Anchor] == "" {
				errs[step.Index] = fmt.Errorf("the terminal it splits from did not start")
				continue
			}
			args = append(args, "-b", blocks[step.Anchor], "--split="+step.Split, "--ratio", strconv.Itoa(step.Ratio))
		}
		out, err := r.output(ctx, append(append(args, "--"), t.Command...))
		if errs[step.Index] = err; err != nil {
			continue
		}
		var made struct {
			Window string   `json:"window_id"`
			Blocks []string `json:"block_ids"`
		}
		_ = json.Unmarshal([]byte(out), &made)
		if step.Anchor < 0 && made.Window != "" && name != "" {
			_ = r.run(ctx, []string{"window", "rename", made.Window, name})
		}
		if len(made.Blocks) > 0 {
			blocks[step.Index] = made.Blocks[0]
		}
	}
	return errs
}

// Dialog starts a command floating over the asking session's window, and
// goes to it, as it asks there and then: Rex starts it split from the
// session's terminal, then floats it, so it is in that window. Should the
// float fail, the split still asks.
func (r rexLauncher) Dialog(ctx context.Context, command []string) error {
	if r.outside {
		// No session to float over: the plan waits for unibox plan.
		return fmt.Errorf("unibox runs outside Rex, where it has no session to ask in")
	}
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
