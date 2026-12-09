package unibox

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Plans are made headless: the sandbox's agent is asked once, with no
// conversation and nothing to look up, as everything it chooses from is in
// its prompt; it answers the plan alone, which unibox reads from what the
// agent prints. A light model makes it a matter of seconds.

// headlessArgs start an agent, from the command it is started with, to
// answer one prompt and exit, printing its events as JSON lines where it
// can: what it does meanwhile, then its answer.
func (a Agent) headlessArgs(command []string, how DoAgent, prompt string) []string {
	opts := a.howArgs(how)
	switch a.ID {
	case "claude":
		return append(append(slices.Clone(command), opts...), "-p", prompt, "--output-format", "stream-json", "--verbose")
	case "codex":
		// exec takes the options codex itself does, after it.
		return append(append(append([]string{command[0], "exec"}, command[1:]...), opts...), "--json", "--skip-git-repo-check", prompt)
	case "copilot":
		return append(append(slices.Clone(command), opts...), "-p", prompt, "--output-format", "json")
	case "opencode":
		return append(append([]string{command[0], "run"}, opts...), prompt)
	}
	return append(append(slices.Clone(command), opts...), prompt)
}

// agentAnswer reads what a headless agent prints: JSON events of claude,
// codex or copilot, telling progress what it does, or plain text. It is
// the agent's last message, or all it printed when it printed no events.
func agentAnswer(r io.Reader, progress func(string)) (answer string, err error) {
	plain := &strings.Builder{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		line := sc.Bytes()
		var e map[string]any
		// An event says its type; a plan printed bare is text.
		if json.Unmarshal(line, &e) != nil || e["type"] == nil {
			plain.Write(line)
			plain.WriteByte('\n')
			continue
		}
		text, what, failed := agentEvent(e)
		if text != "" {
			answer = text
		}
		if what != "" {
			progress(what)
		}
		if failed != "" {
			err = fmt.Errorf("%s", failed)
		}
	}
	if answer == "" && err == nil {
		answer = plain.String()
	}
	return answer, err
}

// agentEvent reads one event: a message of the agent's, what it is doing,
// or why it failed.
func agentEvent(e map[string]any) (text, what, failed string) {
	str := func(m any, keys ...string) string {
		for _, k := range keys {
			mm, ok := m.(map[string]any)
			if !ok {
				return ""
			}
			m = mm[k]
		}
		s, _ := m.(string)
		return s
	}
	switch str(e, "type") {
	// copilot
	case "assistant.message":
		return str(e, "data", "content"), "writing the plan", ""
	case "model.call_start":
		return "", "thinking", ""
	case "tool.execution_start":
		return "", "using " + str(e, "data", "toolName"), ""
	case "session.error":
		return "", "", str(e, "data", "message")
	// claude
	case "system":
		return "", "starting", ""
	case "assistant":
		message, _ := e["message"].(map[string]any)
		content, _ := message["content"].([]any)
		for _, c := range content {
			switch str(c, "type") {
			case "text":
				text, what = str(c, "text"), "writing the plan"
			case "tool_use":
				what = "using " + str(c, "name")
			}
		}
		return text, what, ""
	case "result":
		if e["is_error"] == true {
			return "", "", str(e, "result")
		}
		return str(e, "result"), "", ""
	// codex
	case "turn.started":
		return "", "thinking", ""
	case "item.started", "item.completed":
		switch str(e, "item", "type") {
		case "agent_message":
			return str(e, "item", "text"), "writing the plan", ""
		case "command_execution":
			return "", "running " + str(e, "item", "command"), ""
		}
	case "error", "turn.failed":
		return "", "", cmpOr(str(e, "message"), str(e, "error", "message"))
	}
	return "", "", ""
}

func cmpOr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// readPlan takes the plan out of an agent's answer: the JSON object in it,
// fenced or not.
func readPlan(answer string) (Plan, error) {
	start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
	if start < 0 || end < start {
		return Plan{}, fmt.Errorf("the agent answered no plan: %s", firstLine(answer))
	}
	p, err := ReadPlan([]byte(answer[start : end+1]))
	if err != nil {
		return Plan{}, fmt.Errorf("the agent's plan does not hold: %w", err)
	}
	p.ID, p.Status, p.Results = "", "", nil
	return p, nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return cmpOr(s, "nothing")
}

// PlanRequest is what the person asks a plan of: their words, and when
// they asked for a change, the plan before and what to change of it.
type PlanRequest struct {
	Request, Change string
	Before          *Plan
	// Agent plans, rather than the sandbox's own, as How says.
	Agent string
	How   DoAgent
	// Task is the task it is asked from, whose repositories "these" are.
	Task string
	// Asked is the effort asked for first, where the model refused it.
	Asked string
	// Socket is unibox's socket in the sandbox while the agent plans,
	// which answers the catalog and checks a plan; "" when there is none.
	Socket string
	// Fresh reads the catalog again, as the agent may index a repository
	// while it plans; nil keeps the catalog it was asked with.
	Fresh func() (Catalog, error)
}

// planPrompt is the whole of what the agent is told.
func planPrompt(c Catalog, req PlanRequest, refused error) string {
	catalog, _ := json.MarshalIndent(c, "", "  ")
	var b strings.Builder
	b.WriteString(`You plan the person's work as tasks for unibox, which starts each: an
agent in a sandbox with the repositories it needs, in a terminal of its
own, started on a prompt you write. You also check that what they ask holds,
as below. Answer with the plan alone, as JSON, and nothing else: no
question, no commentary - what you would ask goes into concerns. Choose
from the catalog only.

`)
	b.WriteString(PlanFormat)
	fmt.Fprintf(&b, "\nThe catalog:\n\n%s\n", catalog)
	if req.Socket != "" {
		b.WriteString(PlanSocket)
	}
	if req.Task != "" {
		fmt.Fprintf(&b, "\nThe person asks from task %s: \"this\" and \"these repositories\" are its own.\n", req.Task)
	}
	fmt.Fprintf(&b, "\nWhat the person needs:\n\n%s\n", strings.TrimSpace(req.Request))
	if req.Before != nil {
		before, _ := json.MarshalIndent(req.Before, "", "  ")
		fmt.Fprintf(&b, "\nYour plan before:\n\n%s\n\nWhat the person wants changed of it:\n\n%s\n", before, strings.TrimSpace(req.Change))
	}
	if refused != nil {
		fmt.Fprintf(&b, "\nunibox refused your last answer: %v. Answer a plan that holds.\n", refused)
	}
	return b.String()
}

// PlanTasks asks the agent of a running sandbox for a plan, headless, telling
// progress what it does; a plan unibox refuses is asked again once, with
// why. An effort the agent's model refuses is stepped up to the next one
// it takes, or left to the model at last, and req says the effort planned
// with after.
func (m *Manager) PlanTasks(ctx context.Context, sandbox string, c Catalog, req *PlanRequest, progress func(string)) (Plan, error) {
	b, err := m.sandbox(sandbox)
	if err != nil {
		return Plan{}, err
	}
	agent := cmpOr(req.Agent, b.Agent)
	command, err := m.agentCommand(ctx, b, agent)
	if err != nil {
		return Plan{}, err
	}
	a := FindAgent(agent)
	if req.Socket != "" {
		a.Env = append(slices.Clone(a.Env), "UNIBOX_SOCKET="+req.Socket)
	}
	var refused error
	for tries := 0; tries < 2; {
		progress("asking " + a.ID)
		answer, err := m.askAgent(ctx, b.Name, "/tmp", a, command, req.How, planPrompt(c, *req, refused), progress)
		if err != nil && req.How.Effort != "" && effortRefused(err) {
			was := req.How.Effort
			req.Effort(nextEffort(was))
			progress(fmt.Sprintf("%s refused effort %s, trying %s", a.ID, was, cmpOr(req.How.Effort, "its default")))
			continue
		}
		if err != nil {
			return Plan{}, fmt.Errorf("could not plan: %w", err)
		}
		tries++
		if req.Fresh != nil {
			if fresh, err := req.Fresh(); err == nil {
				c = fresh
			}
		}
		p, err := readPlan(answer)
		if err == nil {
			err = c.CheckPlan(&p)
		}
		if err == nil {
			return p, nil
		}
		refused = err
	}
	return Plan{}, fmt.Errorf("%s planned nothing unibox can start: %w", a.ID, refused)
}

// Effort changes the effort planned with, keeping the effort asked for
// the first time in Asked, as the person is told what became of it.
func (r *PlanRequest) Effort(effort string) {
	if r.Asked == "" {
		r.Asked = r.How.Effort
	}
	r.How.Effort = effort
}

// askAgent runs the agent headless once in dir, and says its answer.
func (m *Manager) askAgent(ctx context.Context, sandbox, dir string, a Agent, command []string, how DoAgent, prompt string, progress func(string)) (string, error) {
	args := withEnv(a.Env, a.headlessArgs(command, how, prompt))
	out, w := io.Pipe()
	var errout bytes.Buffer
	cmd := m.SBX.Exec(ctx, sandbox, Command{Args: args, Directory: dir, Output: w, Error: &errout})
	var answer string
	var readErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		answer, readErr = agentAnswer(out, progress)
		_, _ = io.Copy(io.Discard, out)
	}()
	runErr := cmd.Run()
	_ = w.Close()
	wg.Wait()
	switch {
	case readErr != nil:
		return "", fmt.Errorf("%s failed: %w", a.ID, readErr)
	case runErr != nil && answer == "":
		return "", fmt.Errorf("%s failed: %s: %w", a.ID, firstLine(cmpOr(errout.String(), answer)), runErr)
	}
	return answer, nil
}

// effortRefused says whether an agent failed for the reasoning effort it
// was asked, which a model may not take, as copilot's claude-opus-5.5
// takes no minimal.
func effortRefused(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "effort") && (strings.Contains(s, "not supported") || strings.Contains(s, "unsupported") ||
		strings.Contains(s, "invalid") || strings.Contains(s, "not available") || strings.Contains(s, "not allowed"))
}

// nextEffort is the effort after one refused, or none - the model's own -
// after the last.
func nextEffort(effort string) string {
	i := slices.Index(Efforts, effort)
	if i < 0 || i+1 >= len(Efforts) {
		return ""
	}
	return Efforts[i+1]
}

// LaunchPlan opens an approved plan's terminals as its blocks lay them
// out, from where at says, and says of each task it opens whether it
// started; origin's task is the caller's to run, in the terminal it is.
func LaunchPlan(ctx context.Context, l Launcher, unibox string, at Opening, p Plan) []string {
	specs := []RunSpec{}
	var node func(b Block) Node
	node = func(b Block) Node {
		n := Node{Type: b.Type, Name: b.Name, Title: b.Title, Direction: b.Direction, Sizes: b.Sizes}
		if b.Type == BlockPane && b.Spec != nil {
			specs = append(specs, *b.Spec)
			n.Terminal = &Terminal{b.Spec.TaskName(), append([]string{unibox}, b.Spec.Command()...)}
		}
		for _, c := range b.Children {
			n.Children = append(n.Children, node(c))
		}
		return n
	}
	nodes := []Node{}
	for _, b := range p.Blocks {
		nodes = append(nodes, node(b))
	}
	at.Busy = p.InPlace() != nil
	errs := l.Open(ctx, at, nodes)
	results := []string{}
	for i, s := range specs {
		if i < len(errs) && errs[i] != nil {
			results = append(results, fmt.Sprintf("%s: not started: %v", s.TaskName(), errs[i]))
			continue
		}
		results = append(results, fmt.Sprintf("%s: started in %s", s.TaskName(), l.Name()))
	}
	return results
}

// howArgs ask an agent for a model and a reasoning effort, each as the
// agent takes it; an agent unibox does not know is asked for the model
// alone, as every agent it knows takes it, and opencode for no effort.
func (a Agent) howArgs(how DoAgent) []string {
	var out []string
	if how.Model != "" {
		out = append(out, "--model", how.Model)
	}
	if how.Effort != "" {
		switch a.ID {
		case "claude":
			out = append(out, "--effort", how.Effort)
		case "copilot":
			out = append(out, "--reasoning-effort", how.Effort)
		case "codex":
			out = append(out, "-c", "model_reasoning_effort="+strconv.Quote(how.Effort))
		}
	}
	return out
}

// PlanDir is the empty directory a plan's tasks start in: a name of the
// plan's is a repository of the index, never something of wherever unibox
// do happened to run.
func (p Paths) PlanDir() string {
	dir := filepath.Join(cmpOr(p.Cache, p.Config), "plan-start")
	_ = os.MkdirAll(dir, 0o700)
	return dir
}
