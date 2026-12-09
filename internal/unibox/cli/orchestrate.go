package cli

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
	"golang.org/x/term"
)

// doCommand, unibox do, starts an orchestrator: the env's agent in a task of
// no repository, told how to plan the person's work as tasks and put the
// plan to them through a socket unibox answers while the session lasts.
func (o *options) doCommand() *cobra.Command {
	var model, agent, effort string
	var chat bool
	c := &cobra.Command{Use: `do ["what you need"]`, Short: "Have an agent plan your work as tasks, each opened in a terminal of its own once you approve", Long: `Asks the agent of the sandbox you work in, once and headless, to plan
what you need as tasks - each with its env, repositories, branch and a
first message - from what unibox has, a spinner saying what it does. The
plan is shown here: start it, say what to change in a sentence, or leave
it. Started, each task opens in Rex as unibox run would, laid out and
named as you asked. --model, or do_model for the env, plans on a light
model, which takes seconds. --chat plans with the agent in a
conversation instead, in a task named <name>-orchestrate, and puts the
plan to you in a dialog over it. Quote what you need, so no word of it
is taken for a flag.`, RunE: func(cmd *cobra.Command, args []string) error {
		if o.json {
			return fmt.Errorf("do owns the terminal; run it without --json")
		}
		if effort != "" && !slices.Contains(unibox.Efforts, effort) {
			return fmt.Errorf("--effort is one of %s", strings.Join(unibox.Efforts, ", "))
		}
		if !chat && len(args) == 0 && o.canAsk() {
			// Alone, it is the form, which says all a plan is asked with.
			choice, err := o.doForm(cmd.Context())
			if err != nil || choice == nil {
				return err
			}
			return o.doHeadless(cmd, choice.request, choice.agent, choice.how, choice.sandbox)
		}
		if !chat {
			return o.doHeadless(cmd, strings.Join(args, " "), agent, unibox.DoAgent{Model: model, Effort: effort}, "")
		}
		req := unibox.Request{Bare: true, Remove: true, New: true, Prompt: strings.Join(args, " ")}
		o.defaultTarget(&req)
		// The agent and model are the env's, as another env's may lack them.
		if state, err := o.paths.ReadState(); err == nil {
			b, ok := state.Sandboxes[req.Sandbox]
			if !ok && req.Env != "" {
				if e, err := o.manager.Config.LoadEnv(req.Env); err == nil {
					b = state.Sandboxes[e.SandboxName()]
				}
			}
			if env, err := o.manager.Config.LoadEnv(cmp.Or(b.Env, req.Env)); err == nil {
				var how unibox.DoAgent
				req.Agent, how = o.manager.DoAgent(b, env, agent, unibox.DoAgent{Model: model, Effort: effort})
				req.Model, req.Effort = how.Model, how.Effort
			}
		}
		taken := o.taskNames()
		req.Task = unibox.FreshTaskName(func(n string) bool { return taken[n+"-orchestrate"] }) + "-orchestrate"
		// The orchestrator's session is any session's, told more: to plan.
		req.BeforeSession = o.sessionHook(unibox.OrchestratorInstructions)
		if err := o.preflight(cmd, &req); err != nil {
			return err
		}
		return o.runTask(cmd.Context(), req, nil)
	}}
	c.Flags().StringVar(&effort, "effort", "", "The reasoning effort it plans with, such as low for a quick plan (default: the team's for the agent, else the agent's)")
	c.Flags().StringVar(&agent, "agent", "", "The agent that plans, when the sandbox has it (default: the team's do_orchestrator.agent, else the sandbox's)")
	c.Flags().BoolVar(&chat, "chat", false, "Plan with the agent in a conversation in this terminal, rather than at once")
	c.Flags().StringVar(&model, "model", "", "The model the orchestrator runs on, such as a light one for a quick plan (default: do_model of the env, else of every env, else the agent's)")
	// No subcommands: unibox do approve the merge request is a request.
	return c
}

// sessionHook gives an agent's session a socket of its own, through
// which the agent may put a plan of more tasks to the person while the
// session lasts, and the instructions of how; told is what the task's
// AGENTS.md adds, for an orchestrator. Without the socket - its mount
// refused, say - the session runs all the same.
func (o *options) sessionHook(told string) func(ctx context.Context, b api.Sandbox, t api.Task) (unibox.SessionExtra, error) {
	return func(ctx context.Context, b api.Sandbox, t api.Task) (unibox.SessionExtra, error) {
		br := &unibox.Broker{Paths: o.paths, Launcher: unibox.FindLauncher(), Unibox: o.exe(), From: t.Name(), Sandbox: b.Name, Check: o.checkPlanned,
			Catalog: func() (unibox.Catalog, error) { return o.manager.Catalog(b.Env, b.Name, t.Name()) }}
		dir, err := br.Start()
		if err != nil {
			fmt.Fprintf(o.manager.Log, "unibox: the agent cannot start other tasks: %v\n", err)
			return unibox.SessionExtra{}, nil
		}
		// sbx keeps a mount by the path it resolves to.
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			dir = real
		}
		target := unibox.SocketDir(t)
		if err := o.manager.SBX.Mount(ctx, b.Name, dir, target); err != nil {
			br.Close()
			fmt.Fprintf(o.manager.Log, "unibox: the agent cannot start other tasks: %v\n", err)
			return unibox.SessionExtra{}, nil
		}
		return unibox.SessionExtra{
			Instructions: told,
			Home:         unibox.TaskSpawnInstructions,
			Env:          []string{"UNIBOX_SOCKET=" + path.Join(target, unibox.GuestSocket)},
			Done: func() {
				o.manager.UnmountSocket(context.WithoutCancel(ctx), b.Name, dir, target)
				br.Close()
			},
		}, nil
	}
}

// planCommand puts the plans agents proposed to the person: one by its id,
// as the dialog over the asking session does, or those waiting.
func (o *options) planCommand() *cobra.Command {
	var dialog bool
	c := &cobra.Command{Use: "plan [plan]", Args: cobra.MaximumNArgs(1), Short: "Start or reject the plans of tasks agents proposed", Long: `An agent asked for more tasks proposes a plan, which waits for you:
in a dialog over its session in Rex, else here. With a plan's id, it is
put to you; without, those waiting are listed, and at a terminal the one
you pick is put to you. Started, each task opens as unibox do opens them.`, RunE: func(cmd *cobra.Command, args []string) error {
		id := firstArg(args)
		if id == "" {
			pending, err := o.paths.PendingPlans()
			if err != nil {
				return err
			}
			if o.json {
				return o.write(map[string]any{"api_version": api.Version, "plans": pending})
			}
			if len(pending) == 0 {
				return o.success("no plan waits")
			}
			if !o.canAsk() {
				for _, p := range pending {
					fmt.Fprintf(o.output, "%s  from %s  %d task(s)  %s\n", p.ID, p.From, len(p.Tasks), ago(p.Created))
				}
				return nil
			}
			picks := []pick{}
			for _, p := range pending {
				picks = append(picks, pick{p.ID, fmt.Sprintf("%s: %s (%d task(s), %s)", p.From, cmp.Or(p.Summary, p.Title), len(p.Tasks), ago(p.Created))})
			}
			if id, err = o.askPick("Plans waiting", "", picks, picks[0].value); err != nil {
				return err
			}
		}
		err := o.decidePlan(cmd.Context(), id)
		if dialog && o.canAsk() {
			if err != nil {
				fmt.Fprintln(o.output, err)
			}
			fmt.Fprint(o.output, "\nenter closes this")
			_, _ = bufio.NewReader(o.input).ReadString('\n')
			return nil
		}
		return err
	}}
	c.Flags().BoolVar(&dialog, "dialog", false, "Asked in a dialog, which stays until enter")
	_ = c.Flags().MarkHidden("dialog")
	return c
}

// decidePlan shows a waiting plan and has the person start or reject it.
func (o *options) decidePlan(ctx context.Context, id string) error {
	sp, err := o.paths.LoadPlan(id)
	if err != nil {
		return err
	}
	if sp.Status != "pending" {
		return fmt.Errorf("plan %s is %s already", id, sp.Status)
	}
	fmt.Fprintf(o.output, "from task %s\n", sp.From)
	fmt.Fprint(o.output, planText(sp.Plan, false))
	if !o.canAsk() {
		return fmt.Errorf("plan %s is decided at a terminal: unibox plan %s", id, id)
	}
	choice, err := o.askPlan(&sp.Plan, []pick{{"reject", "Reject"}})
	if err != nil {
		return err
	}
	if choice == "reject" {
		if err := o.paths.DecidePlan(id, "rejected", nil); err != nil {
			return err
		}
		fmt.Fprintln(o.output, "rejected; the agent asks what to change")
		return nil
	}
	// Checked again as it starts: much may have changed while it waited.
	if err := o.manager.RecheckPlan(&sp.Plan, o.manager.EnvOfSandbox(sp.Sandbox), sp.Sandbox, sp.From); err != nil {
		_ = o.paths.DecidePlan(id, "rejected", []string{err.Error()})
		return err
	}
	results := []string{}
	if launcher := unibox.FindLauncher(); launcher != nil {
		results = unibox.LaunchPlan(ctx, launcher, o.exe(), unibox.Opening{Dir: o.paths.PlanDir(), Terminal: sp.Terminal}, sp.Plan)
	} else {
		_ = o.printPlanCommands(sp.Plan)
		results = append(results, "the person starts the tasks by hand")
	}
	if err := o.paths.DecidePlan(id, "approved", results); err != nil {
		return err
	}
	for _, r := range results {
		fmt.Fprintln(o.output, r)
	}
	return nil
}

// askPlan asks whether to start a plan, or - one whose tasks are for the
// person to choose from - which of them to start, which the plan then
// holds alone. "start" is either; extra are the other answers.
func (o *options) askPlan(p *unibox.Plan, extra []pick) (string, error) {
	if !p.Choose || len(p.Tasks) < 2 {
		return o.askPick("Start it?", "", append([]pick{{"start", "Start"}}, extra...), "start")
	}
	picks := []pick{}
	for i, t := range p.Tasks {
		label := "Resume " + t.Name
		if t.Agent != "" {
			label += " with " + t.Agent
		}
		picks = append(picks, pick{fmt.Sprintf("task:%d", i), label})
	}
	choice, err := o.askPick("Which task?", "", append(picks, extra...), picks[0].value)
	if err != nil {
		return "", err
	}
	if i, ok := strings.CutPrefix(choice, "task:"); ok {
		n, _ := strconv.Atoi(i)
		p.Tasks, p.Choose = []unibox.PlannedTask{p.Tasks[n]}, false
		return "start", nil
	}
	return choice, nil
}

// planText is a plan as the person reads it before approving: each task,
// where it goes, what it holds and what its agent is told.
// planText is a plan as the person reads it before approving; inPlace
// says its one task takes over the terminal it is read in.
func planText(p unibox.Plan, inPlace bool) string {
	var b strings.Builder
	title := "Plan"
	if p.Summary != "" {
		title += ": " + p.Summary
	}
	fmt.Fprintln(&b, listTitle.Render(title))
	if p.Choose && len(p.Tasks) > 1 {
		fmt.Fprintln(&b, portHelp.Render("one of these, as you pick"))
	}
	for _, t := range p.Tasks {
		fmt.Fprintf(&b, "\n%s  env %s", portOn.Render(t.Name), t.Env)
		if t.Sandbox != "" {
			fmt.Fprintf(&b, ", sandbox %s", t.Sandbox)
		}
		if t.Agent != "" {
			fmt.Fprintf(&b, ", %s", t.Agent)
		}
		fmt.Fprintln(&b)
		if t.Resume {
			fmt.Fprint(&b, "  resumed: the task there is, as it holds")
			if t.Rm {
				fmt.Fprint(&b, "  removed when it ends")
			}
			fmt.Fprintln(&b)
			if strings.TrimSpace(t.Prompt) == "" {
				fmt.Fprintln(&b, portHelp.Render("  no first message: it goes on where it was"))
			}
		}
		if !t.Resume {
			repos := []string{}
			for _, r := range t.Repos {
				repo := r.Repo + branchSuffix(r.Branch)
				if t.Cloned(r) {
					repo += " (cloned)"
				}
				repos = append(repos, repo)
			}
			if len(repos) == 0 {
				repos = append(repos, "no repository")
			}
			fmt.Fprintf(&b, "  repos: %s", strings.Join(repos, ", "))
			if t.Branch != "" {
				fmt.Fprintf(&b, "  branch %s", t.Branch)
			}
			if t.Rm {
				fmt.Fprint(&b, "  removed when it ends")
			}
			fmt.Fprintln(&b)
			if strings.TrimSpace(t.Prompt) == "" {
				fmt.Fprintln(&b, portHelp.Render("  no first message: the agent waits for you"))
			}
		}
		for _, line := range strings.Split(strings.TrimSpace(t.Prompt), "\n") {
			if line != "" {
				fmt.Fprintln(&b, "  │ "+line)
			}
		}
		// What runs, exactly, beside what it means.
		command := []string{"unibox"}
		for _, a := range t.Command() {
			command = append(command, shellWord(a))
		}
		fmt.Fprintln(&b, portHelp.Render("  $ "+strings.Join(command, " ")))
	}
	switch {
	case p.Session != "":
		fmt.Fprintf(&b, "\nin a new session %s", p.Session)
	case !p.Here():
		fmt.Fprint(&b, "\nin a new tab of this session")
	case inPlace:
		fmt.Fprint(&b, "\nhere, in this terminal\n\n")
		return b.String()
	default:
		fmt.Fprint(&b, "\nhere, split from your terminal")
	}
	switch p.Layout {
	case "columns":
		fmt.Fprintf(&b, "\nopened side by side in window %s\n", cmp.Or(p.Title, p.Tasks[0].Name))
	case "rows":
		fmt.Fprintf(&b, "\nopened one above another in window %s\n", cmp.Or(p.Title, p.Tasks[0].Name))
	case "grid":
		cols, rows := unibox.GridSize(len(p.Tasks))
		fmt.Fprintf(&b, "\nopened in a grid of %d by %d in window %s\n", cols, rows, cmp.Or(p.Title, p.Tasks[0].Name))
	default:
		fmt.Fprintln(&b, "\nopened each in a window of its own")
	}
	fmt.Fprintln(&b)
	return b.String()
}

// askedText is what the person asked, verbatim and unindented to copy,
// then each change they asked of the plan since.
func askedText(said []string) string {
	var b strings.Builder
	fmt.Fprintln(&b, listTitle.Render("You asked"))
	fmt.Fprintln(&b, said[0])
	for _, change := range said[1:] {
		fmt.Fprintln(&b, portHelp.Render("then:"), change)
	}
	fmt.Fprintln(&b)
	return b.String()
}

func branchSuffix(branch string) string {
	if branch == "" {
		return ""
	}
	return " @ " + branch
}

// doHeadless is unibox do without the chat: the sandbox's agent is asked
// once for a plan, a spinner saying what it does, and the plan is put to
// the person here, who starts it, has it changed in a word, or leaves it.
func (o *options) doHeadless(cmd *cobra.Command, request, agent string, asked unibox.DoAgent, sandbox string) error {
	ctx := cmd.Context()
	// Said before the agent is asked: a plan nothing can open is wasted.
	if unibox.FindLauncher() == nil {
		return unibox.Fail(4, "terminal_unsupported", "unibox do opens its tasks in a terminal it supports, and finds none here; it supports %s - install it, then run unibox do again", unibox.SupportedTerminals)
	}
	if strings.TrimSpace(request) == "" {
		if !o.canAsk() {
			return fmt.Errorf("say what you need: unibox do \"...\"")
		}
		var err error
		if request, err = o.askText("What do you need?", "the tasks to start, their repositories, branches and how to open them", "", nil); err != nil || strings.TrimSpace(request) == "" {
			return err
		}
	}
	var target unibox.Request
	o.defaultTarget(&target)
	if sandbox == "" {
		sandbox = target.Sandbox
	}
	if sandbox == "" && target.Env != "" {
		if env, err := o.manager.Config.LoadEnv(target.Env); err == nil {
			sandbox = env.SandboxName()
		}
	}
	state, err := o.paths.ReadState()
	if err != nil {
		return err
	}
	box, ok := state.Sandboxes[sandbox]
	if !ok {
		return unibox.Fail(4, "sandbox_not_found", "unibox do plans with a sandbox's agent, and there is none to work in; unibox sandbox create makes one")
	}
	env, err := o.manager.Config.LoadEnv(box.Env)
	if err != nil {
		return err
	}
	req := unibox.PlanRequest{Request: request}
	req.Agent, req.How = o.manager.DoAgent(box, env, agent, asked)
	// Where the person asks from, for "this project", "this branch" and
	// the tasks there are on it.
	here := unibox.Place{}
	if wd, err := os.Getwd(); err == nil {
		here = unibox.PlaceOf(ctx, wd)
	}
	catalog, err := o.manager.CatalogAt(box.Env, sandbox, "", here)
	if err != nil {
		return err
	}
	replans := 0
	// What the person said, kept above every plan as they said it, to
	// copy and ask again.
	said := []string{strings.TrimSpace(request)}
	for {
		var plan unibox.Plan
		err := o.spinning(func(progress func(string)) (err error) {
			label := func() string {
				return "planning (" + strings.Join(slices.DeleteFunc([]string{req.Agent, req.How.Model, req.How.Effort}, func(s string) bool { return s == "" }), ", ") + ")"
			}
			plan, err = o.manager.PlanTasks(ctx, sandbox, catalog, &req, func(what string) { progress(label() + " · " + what) })
			return err
		})
		if req.Asked != "" {
			fmt.Fprintf(o.log, "%s takes no reasoning effort %s; planned with %s. --effort or unibox config set do_effort says another\n",
				cmp.Or(req.How.Model, req.Agent+"'s model"), req.Asked, cmp.Or(req.How.Effort, "its default"))
			req.Asked = ""
		}
		if err != nil {
			return err
		}
		// What would refuse a task once started goes back to the agent,
		// twice at most; then the person reads it beside the plan.
		var refused error
		_ = o.spinning(func(progress func(string)) error {
			progress("checking the tasks")
			refused = o.checkPlanned(ctx, plan)
			return nil
		})
		if refused != nil && replans < 2 {
			replans++
			fmt.Fprintln(o.log, refused)
			before := plan
			req.Before, req.Change = &before, refused.Error()
			continue
		}
		fmt.Fprint(o.output, askedText(said))
		fmt.Fprint(o.output, planText(plan, plan.InPlace()))
		if refused != nil {
			fmt.Fprintf(o.log, "%s\n\n", refused)
		}
		launcher := unibox.FindLauncher()
		choice := "start"
		if !o.yes {
			if !o.canAsk() {
				return o.printPlanCommands(plan)
			}
			extra := []pick{{"change", "Change something"}, {"cancel", "Leave it"}}
			if choice, err = o.askPlan(&plan, extra); err != nil {
				return err
			}
		}
		switch choice {
		case "cancel":
			return nil
		case "change":
			change, err := o.askText("What to change?", "in a word or a sentence; the agent plans again", "", nil)
			if err != nil {
				return err
			}
			before := plan
			req.Before, req.Change = &before, change
			said = append(said, strings.TrimSpace(change))
			continue
		}
		// Checked again as it starts; refused, the agent plans it anew.
		if err := o.manager.RecheckPlan(&plan, box.Env, sandbox, ""); err != nil {
			fmt.Fprintln(o.log, err)
			before := plan
			req.Before, req.Change = &before, err.Error()
			continue
		}
		if plan.InPlace() {
			return o.runHere(ctx, plan.Tasks[0])
		}
		if launcher == nil {
			return o.printPlanCommands(plan)
		}
		for _, r := range unibox.LaunchPlan(ctx, launcher, o.exe(), unibox.Opening{Dir: o.paths.PlanDir()}, plan) {
			fmt.Fprintln(o.output, r)
		}
		return nil
	}
}

// runHere starts a plan's one task in the terminal unibox do was asked
// in, which it takes over until the task's session ends; the interrupt
// the person presses there is the task's.
func (o *options) runHere(ctx context.Context, t unibox.PlannedTask) error {
	c := exec.CommandContext(ctx, o.exe(), t.RunArgs()...)
	c.Dir, c.Stdin, c.Stdout, c.Stderr = o.paths.PlanDir(), os.Stdin, os.Stdout, os.Stderr
	signal.Ignore(os.Interrupt)
	defer signal.Reset(os.Interrupt)
	err := c.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		// The task said what went wrong already.
		return &reportedError{exit.ExitCode()}
	}
	return err
}

// asked are needs a task's start asks the person about, in its terminal,
// rather than a plan's mistakes.
var asked = map[string]bool{"arg_missing": true, "author_missing": true, "network_policy": true, "uncommitted": true, "local_commits": true}

// checkPlanned checks each new task of a plan as unibox task check would, so
// what would refuse it once started - a branch it cannot have, a checkout
// it cannot clone - is said before the person approves it.
func (o *options) checkPlanned(ctx context.Context, p unibox.Plan) error {
	for _, t := range p.Tasks {
		args := t.CheckArgs()
		if args == nil {
			continue
		}
		c := exec.CommandContext(ctx, o.exe(), append(args, "--json")...)
		c.Dir = o.paths.PlanDir()
		out, err := c.Output()
		// Ready and needs, or what failed, as check --json writes either.
		var said struct {
			api.Check
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		switch {
		case json.Unmarshal(out, &said) != nil:
			return fmt.Errorf("task %s: unibox task check said nothing it reads: %v", t.Name, err)
		case said.Message != "":
			if !asked[said.Code] {
				return fmt.Errorf("task %s: %s", t.Name, said.Message)
			}
		default:
			for _, n := range said.Needs {
				if !n.Warning && !asked[n.Code] {
					return fmt.Errorf("task %s: %s: %s", t.Name, cmp.Or(n.Repository, n.Code), n.Message)
				}
			}
		}
	}
	return nil
}

// printPlanCommands says the commands that start a plan, where unibox
// cannot open terminals for them.
func (o *options) printPlanCommands(p unibox.Plan) error {
	fmt.Fprintln(o.output, "unibox opens tasks in Rex; elsewhere, start each in a terminal of its own:")
	for _, t := range p.Tasks {
		line := []string{"unibox"}
		for _, a := range t.RunArgs() {
			line = append(line, shellWord(a))
		}
		fmt.Fprintln(o.output, "  "+strings.Join(line, " "))
	}
	return nil
}

func (o *options) exe() string {
	exe, err := os.Executable()
	if err != nil {
		return "unibox"
	}
	return exe
}

// spinning runs work with a spinner saying what it does, at a terminal;
// elsewhere it is not told.
func (o *options) spinning(work func(progress func(string)) error) error {
	f, ok := o.log.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return work(func(string) {})
	}
	s := &taskSpinner{out: f, quit: make(chan struct{}), done: make(chan struct{})}
	go s.spin()
	defer s.stop()
	return work(s.set)
}

// shellWord is an argument as a shell takes it, quoted only when it must.
func shellWord(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:@,+~") == "" {
		return s
	}
	return unibox.Quote(s)
}
