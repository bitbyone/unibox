package unibox

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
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

func (r rexLauncher) Here() string { return r.block }

// Open opens a plan's blocks: a split around the person's own terminal,
// origin; a tab of the session in use, named by its title; a session of
// its own, shown. Each pane's terminal is labelled with its task. Outside
// Rex, with no session in use, the tabs open in a session of their own
// and nothing splits origin. The first terminal opened is gone to, unless
// origin runs a task.
func (r rexLauncher) Open(ctx context.Context, o Opening, nodes []Node) []error {
	op := &rexOpening{r: r, ctx: ctx, focused: o.Busy, index: map[*Terminal]int{}}
	if o.Dir != "" {
		op.start = []string{"--cwd", o.Dir}
	}
	var number func(n Node)
	number = func(n Node) {
		if n.Terminal != nil {
			op.index[n.Terminal] = len(op.index)
		}
		for _, c := range n.Children {
			number(c)
		}
	}
	for _, n := range nodes {
		number(n)
	}
	op.errs = make([]error, len(op.index))
	mine := cmpOr(o.Terminal, r.block)
	tabs := []Node{}
	for _, n := range nodes {
		switch n.Type {
		case BlockSplit:
			if r.outside || mine == "" {
				op.fail(n, fmt.Errorf("unibox runs outside Rex, where it has no terminal of yours to split"))
				continue
			}
			op.fill(mine, n, "")
		case BlockTab:
			if r.outside {
				tabs = append(tabs, n)
				continue
			}
			op.tab(n, "")
		case BlockSession:
			op.session(n)
		case BlockOrigin:
		default:
			op.fail(n, fmt.Errorf("a %s opens nowhere at the root of a plan", n.Type))
		}
	}
	if len(tabs) > 0 {
		op.session(Node{Type: BlockSession, Name: cmpOr(tabs[0].Title, "unibox"), Children: tabs})
	}
	return op.errs
}

// rexOpening is a plan being opened: each pane's error by its index, and
// whether a terminal was gone to yet.
type rexOpening struct {
	r       rexLauncher
	ctx     context.Context
	start   []string
	index   map[*Terminal]int
	errs    []error
	focused bool
}

// fail says of every pane of n that it did not start, and why.
func (op *rexOpening) fail(n Node, err error) {
	if n.Terminal != nil {
		op.errs[op.index[n.Terminal]] = err
	}
	for _, c := range n.Children {
		op.fail(c, err)
	}
}

// firstPane is the pane a block's terminal runs as it opens, the first of
// it.
func firstPane(n Node) *Node {
	if n.Terminal != nil {
		return &n
	}
	for _, c := range n.Children {
		if p := firstPane(c); p != nil {
			return p
		}
	}
	return nil
}

func holdsOrigin(n Node) bool {
	if n.Type == BlockOrigin {
		return true
	}
	return slices.ContainsFunc(n.Children, holdsOrigin)
}

// open starts a pane's terminal: split from anchor towards side, taking
// ratio percent of it, or in a new window with no anchor; in session sid,
// or the session in use. It says the terminal's block and window.
func (op *rexOpening) open(pane *Node, anchor, side string, ratio int, sid string) (string, string, error) {
	if pane == nil {
		return "", "", fmt.Errorf("it holds no task")
	}
	t := pane.Terminal
	args := append([]string{"run", "--shell=none", "--json", "--label", t.Title}, op.start...)
	if sid != "" {
		args = append(args, "-s", sid)
	}
	if anchor != "" {
		args = append(args, "-b", anchor, "--split="+side, "--ratio", strconv.Itoa(clampRatio(ratio)))
	}
	if op.focused || sid != "" {
		// Rex goes to the first terminal in the session in use as it
		// makes it; the others open behind it.
		args = append(args, "--focus=false")
	} else {
		op.focused = true
	}
	out, err := op.r.output(op.ctx, append(append(args, "--"), t.Command...))
	if err != nil {
		return "", "", err
	}
	var made struct {
		Window string   `json:"window_id"`
		Blocks []string `json:"block_ids"`
	}
	_ = json.Unmarshal([]byte(out), &made)
	if len(made.Blocks) == 0 {
		return "", made.Window, fmt.Errorf("rex said nothing of the terminal it made: %s", strings.TrimSpace(out))
	}
	return made.Blocks[0], made.Window, nil
}

// fill lays out a block in the terminal anchor, which runs its first pane
// already - or is origin, which a split at the root holds somewhere:
// those before it split from it left or above, those after right or
// below, each its size of the whole.
func (op *rexOpening) fill(anchor string, n Node, sid string) {
	if n.Type != BlockSplit {
		if n.Type == BlockChoice {
			op.fail(n, fmt.Errorf("the plan's choice was not made"))
		}
		return
	}
	k := max(slices.IndexFunc(n.Children, holdsOrigin), 0)
	after, before := "right", "left"
	if n.Direction == "rows" {
		after, before = "below", "above"
	}
	sum := func(sizes []int) int {
		t := 0
		for _, s := range sizes {
			t += s
		}
		return t
	}
	blocks := make([]string, len(n.Children))
	blocks[k] = anchor
	cur := anchor
	for i := k + 1; i < len(n.Children); i++ {
		// The anchor holds the whole at first, the blocks before it too.
		whole := sum(n.Sizes[i-1:])
		if i == k+1 {
			whole = sum(n.Sizes)
		}
		b, _, err := op.open(firstPane(n.Children[i]), cur, after, 100*sum(n.Sizes[i:])/whole, sid)
		if err != nil {
			for _, c := range n.Children[i:] {
				op.fail(c, err)
			}
			break
		}
		blocks[i], cur = b, b
	}
	cur = anchor
	for i := k - 1; i >= 0; i-- {
		b, _, err := op.open(firstPane(n.Children[i]), cur, before, 100*sum(n.Sizes[:i+1])/sum(n.Sizes[:i+2]), sid)
		if err != nil {
			for _, c := range n.Children[:i+1] {
				op.fail(c, err)
			}
			break
		}
		blocks[i], cur = b, b
	}
	for i, c := range n.Children {
		if blocks[i] != "" {
			op.fill(blocks[i], c, sid)
		}
	}
}

// tab opens a tab of its title in session sid, or the session in use.
func (op *rexOpening) tab(n Node, sid string) {
	if len(n.Children) != 1 {
		op.fail(n, fmt.Errorf("a tab holds one block"))
		return
	}
	block, window, err := op.open(firstPane(n.Children[0]), "", "", 0, sid)
	if err != nil {
		op.fail(n, err)
		return
	}
	if window != "" && n.Title != "" {
		_ = op.r.run(op.ctx, []string{"window", "rename", window, n.Title})
	}
	op.fill(block, n.Children[0], sid)
}

// session opens a session of its name, its tabs in it, and shows it when
// nothing was gone to yet.
func (op *rexOpening) session(n Node) {
	if len(n.Children) == 0 || len(n.Children[0].Children) != 1 {
		op.fail(n, fmt.Errorf("a session holds its tabs, each one block"))
		return
	}
	first := n.Children[0]
	pane := firstPane(first.Children[0])
	if pane == nil {
		op.fail(n, fmt.Errorf("it holds no task"))
		return
	}
	args := append(append([]string{"new", n.Name, "--window", first.Title, "--json", "--shell=none"}, op.start...), "--")
	out, err := op.r.output(op.ctx, append(args, pane.Terminal.Command...))
	if err != nil {
		op.fail(n, err)
		return
	}
	var made struct {
		Session string `json:"session_id"`
		Windows []struct {
			Blocks []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	if err := json.Unmarshal([]byte(out), &made); err != nil || len(made.Windows) == 0 || len(made.Windows[0].Blocks) == 0 {
		op.fail(n, fmt.Errorf("rex said nothing of the session it made: %s", strings.TrimSpace(out)))
		return
	}
	sid, block := made.Session, made.Windows[0].Blocks[0]
	label := fmt.Sprintf(`{"block_id":%q,"label":%q}`, block, pane.Terminal.Title)
	_ = op.r.run(op.ctx, []string{"api", "call", "-s", sid, "session.set_block_label", label})
	op.fill(block, first.Children[0], sid)
	for _, t := range n.Children[1:] {
		op.tab(t, sid)
	}
	if !op.focused {
		op.focused = true
		_ = op.r.run(op.ctx, []string{"do", "session.select", "session_id=" + sid})
		_ = op.r.run(op.ctx, []string{"focus", "-s", sid, block})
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
