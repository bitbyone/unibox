package cli

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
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
	var model string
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
		if !chat {
			return o.doHeadless(cmd, strings.Join(args, " "), model)
		}
		launcher := unibox.FindLauncher()
		if launcher == nil {
			return unibox.ErrNoLauncher
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		req := unibox.Request{Bare: true, Remove: true, New: true, Prompt: strings.Join(args, " ")}
		o.defaultTarget(&req)
		// The model is the env's, as another env's agent may lack it.
		env := req.Env
		if state, err := o.paths.ReadState(); err == nil && env == "" {
			env = state.Sandboxes[req.Sandbox].Env
		}
		envModel, _ := o.manager.Config.DoModelFor(env)
		req.Model = cmp.Or(model, envModel)
		taken := o.taskNames()
		req.Task = unibox.FreshTaskName(func(n string) bool { return taken[n+"-orchestrate"] }) + "-orchestrate"
		broker := &unibox.Broker{Launcher: launcher, Unibox: exe, Catalog: func() (unibox.Catalog, error) {
			return o.manager.Catalog(o.defaultEnv(), o.defaultSandbox())
		}}
		req.BeforeSession = func(ctx context.Context, b api.Sandbox, t api.Task) (string, func(), error) {
			guest, _, err := broker.Start()
			if err != nil {
				return "", nil, err
			}
			// sbx keeps a mount by the path it resolves to.
			if real, err := filepath.EvalSymlinks(guest); err == nil {
				guest = real
			}
			target := path.Join(t.Directory, ".unibox")
			if err := o.manager.SBX.Mount(ctx, b.Name, guest, target); err != nil {
				broker.Close()
				return "", nil, fmt.Errorf("the orchestrator cannot reach unibox: %w", err)
			}
			done := func() {
				_ = o.manager.SBX.Unmount(context.WithoutCancel(ctx), b.Name, guest, target)
				broker.Close()
			}
			return unibox.OrchestratorInstructions(path.Join(target, unibox.GuestSocket)), done, nil
		}
		if err := o.preflight(cmd, &req); err != nil {
			return err
		}
		return o.runTask(cmd.Context(), req, nil)
	}}
	c.Flags().BoolVar(&chat, "chat", false, "Plan with the agent in a conversation in this terminal, rather than at once")
	c.Flags().StringVar(&model, "model", "", "The model the orchestrator runs on, such as a light one for a quick plan (default: do_model of the env, else of every env, else the agent's)")
	// No subcommands: unibox do approve the merge request is a request.
	return c
}

// approveCommand puts a plan to the person, in the pane the broker opens
// beside the orchestrator's; hidden, as nobody runs it by hand.
func (o *options) approveCommand() *cobra.Command {
	var control string
	c := &cobra.Command{Use: "approve-plan plan", Hidden: true, Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		client := unibox.UnixClient(control)
		var plan unibox.Plan
		if err := orchestrateCall(client, http.MethodGet, "/plans/"+args[0], &plan); err != nil {
			return err
		}
		fmt.Fprint(o.output, planText(plan))
		decision := "reject"
		if o.canAsk() {
			what := "these " + fmt.Sprint(len(plan.Tasks)) + " tasks"
			if len(plan.Tasks) == 1 {
				what = "this task"
			}
			yes, err := o.askYes("Start "+what+"?", true)
			if err != nil {
				return err
			}
			if yes {
				decision = "approve"
			}
		}
		if err := orchestrateCall(client, http.MethodPost, "/plans/"+args[0]+"/"+decision, &plan); err != nil {
			return err
		}
		fmt.Fprintln(o.output)
		if plan.Status == "rejected" {
			fmt.Fprintln(o.output, "rejected; the orchestrator asks what to change")
		}
		for _, r := range plan.Results {
			fmt.Fprintln(o.output, r)
		}
		if o.canAsk() {
			fmt.Fprint(o.output, "\nenter closes this pane")
			_, _ = bufio.NewReader(o.input).ReadString('\n')
		}
		return nil
	}}
	c.Flags().StringVar(&control, "control", "", "The broker's control socket")
	_ = c.MarkFlagRequired("control")
	return c
}

func orchestrateCall(client *http.Client, method, route string, into any) error {
	req, err := http.NewRequest(method, "http://unibox"+route, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("the orchestrator's unibox is gone, its session over: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var refused struct{ Error string }
		_ = json.NewDecoder(resp.Body).Decode(&refused)
		return fmt.Errorf("%s", refused.Error)
	}
	return json.NewDecoder(resp.Body).Decode(into)
}

// planText is a plan as the person reads it before approving: each task,
// where it goes, what it holds and what its agent is told.
func planText(p unibox.Plan) string {
	var b strings.Builder
	title := "Plan"
	if p.Summary != "" {
		title += ": " + p.Summary
	}
	fmt.Fprintln(&b, listTitle.Render(title))
	for _, t := range p.Tasks {
		fmt.Fprintf(&b, "\n%s  env %s", portOn.Render(t.Name), t.Env)
		if t.Sandbox != "" {
			fmt.Fprintf(&b, ", sandbox %s", t.Sandbox)
		}
		if t.Agent != "" {
			fmt.Fprintf(&b, ", %s", t.Agent)
		}
		fmt.Fprintln(&b)
		repos := []string{}
		for _, r := range t.Repos {
			repos = append(repos, r.Repo+branchSuffix(r.Branch))
		}
		if len(repos) == 0 {
			repos = append(repos, "no repository")
		}
		fmt.Fprintf(&b, "  repos: %s", strings.Join(repos, ", "))
		if t.Branch != "" {
			fmt.Fprintf(&b, "  branch %s", t.Branch)
		}
		if t.Clone {
			fmt.Fprint(&b, "  cloned")
		}
		fmt.Fprintln(&b)
		for _, line := range strings.Split(strings.TrimSpace(t.Prompt), "\n") {
			fmt.Fprintln(&b, "  │ "+line)
		}
	}
	switch p.Layout {
	case "columns":
		fmt.Fprintf(&b, "\nopened side by side in window %s\n", cmp.Or(p.Title, p.Tasks[0].Name))
	case "rows":
		fmt.Fprintf(&b, "\nopened one above another in window %s\n", cmp.Or(p.Title, p.Tasks[0].Name))
	default:
		fmt.Fprintln(&b, "\nopened each in a window of its own")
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
func (o *options) doHeadless(cmd *cobra.Command, request, model string) error {
	ctx := cmd.Context()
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
	sandbox := target.Sandbox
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
	envModel, _ := o.manager.Config.DoModelFor(box.Env)
	req := unibox.PlanRequest{Request: request, Model: cmp.Or(model, envModel)}
	catalog, err := o.manager.Catalog(box.Env, sandbox)
	if err != nil {
		return err
	}
	for {
		var plan unibox.Plan
		err := o.spinning(func(progress func(string)) (err error) {
			label := "planning"
			if req.Model != "" {
				label += " (" + req.Model + ")"
			}
			plan, err = o.manager.PlanTasks(ctx, sandbox, catalog, req, func(what string) { progress(label + " · " + what) })
			return err
		})
		if err != nil {
			return err
		}
		fmt.Fprint(o.output, planText(plan))
		launcher := unibox.FindLauncher()
		choice := "start"
		if !o.yes {
			if !o.canAsk() {
				return o.printPlanCommands(plan)
			}
			if choice, err = o.askPick("Start it?", "", []pick{{"start", "Start"}, {"change", "Change something"}, {"cancel", "Leave it"}}, "start"); err != nil {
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
			continue
		}
		if launcher == nil {
			return o.printPlanCommands(plan)
		}
		for _, r := range unibox.LaunchPlan(ctx, launcher, o.exe(), plan) {
			fmt.Fprintln(o.output, r)
		}
		return nil
	}
}

// printPlanCommands says the commands that start a plan, where unibox
// cannot open terminals for them.
func (o *options) printPlanCommands(p unibox.Plan) error {
	fmt.Fprintln(o.output, "unibox opens tasks in Rex; elsewhere, start each in a terminal of its own:")
	for _, t := range p.Tasks {
		line := []string{"unibox"}
		for _, a := range t.RunArgs() {
			line = append(line, unibox.Quote(a))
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
