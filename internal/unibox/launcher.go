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
// goes when they are ready; split from the person's own terminal, in the
// window they are in, when it is to open here; or in a new session. A
// terminal is labelled with its title; a window of its own is named by it,
// one of several by the opening's Window.
func (r rexLauncher) Here() string { return r.block }

func (r rexLauncher) Open(ctx context.Context, o Opening, terminals []Terminal) []error {
	mine := cmpOr(o.Terminal, r.block)
	here := o.Here && !r.outside && mine != ""
	session := o.Session
	if r.outside && session == "" {
		session = cmpOr(o.Window, "unibox")
	}
	layout := o.Layout
	if here && (layout == "" || layout == "windows") {
		layout = "columns"
	}
	steps := Placements(layout, len(terminals))
	if here {
		// The person's terminal is the first of the layout, made already.
		steps = nil
		for _, s := range Placements(layout, len(terminals)+1) {
			if s.Index > 0 {
				s.Index, s.Anchor = s.Index-1, s.Anchor-1
				steps = append(steps, s)
			}
		}
	}
	errs := make([]error, len(terminals))
	blocks := make([]string, len(terminals))
	start := []string{}
	if o.Dir != "" {
		start = []string{"--cwd", o.Dir}
	}
	sessionID := ""
	for n, step := range steps {
		t := terminals[step.Index]
		name := t.Title
		if layout != "" && layout != "windows" {
			name = o.Window
		}
		if n == 0 && session != "" {
			// A new session's first window holds the first terminal.
			args := append(append([]string{"new", session, "--window", name, "--json", "--shell=none"}, start...), "--")
			out, err := r.output(ctx, append(args, t.Command...))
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
		args := append([]string{"run", "--focus=false", "--shell=none", "--json", "--label", t.Title}, start...)
		if sessionID != "" {
			args = append(args, "-s", sessionID)
		}
		anchor := ""
		switch {
		case step.Anchor >= 0:
			if anchor = blocks[step.Anchor]; anchor == "" {
				errs[step.Index] = fmt.Errorf("the terminal it splits from did not start")
				continue
			}
		case here:
			anchor = mine
		}
		if anchor != "" {
			args = append(args, "-b", anchor, "--split="+step.Split, "--ratio", strconv.Itoa(step.Ratio))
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
		if anchor == "" && made.Window != "" && name != "" {
			_ = r.run(ctx, []string{"window", "rename", made.Window, name})
		}
		if len(made.Blocks) > 0 {
			blocks[step.Index] = made.Blocks[0]
		}
	}
	r.focus(ctx, sessionID, blocks, steps)
	return errs
}

// focus goes to the terminal of a plan nearest the person: the first one
// made, which a split here is beside them, a tab is in their session, and
// a session's first is its first window; a new session is shown first.
func (r rexLauncher) focus(ctx context.Context, sessionID string, blocks []string, steps []Placement) {
	for _, step := range steps {
		block := blocks[step.Index]
		if block == "" {
			continue
		}
		if sessionID != "" {
			_ = r.run(ctx, []string{"do", "session.select", "session_id=" + sessionID})
			_ = r.run(ctx, []string{"focus", "-s", sessionID, block})
			return
		}
		_ = r.run(ctx, []string{"focus", block})
		return
	}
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
