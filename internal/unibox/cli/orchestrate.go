package cli

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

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
		br.Validate = func(ctx context.Context, data []byte) (unibox.SpecValidation, error) {
			return o.validateSpec(ctx, data, func(string) (unibox.Catalog, error) { return br.Catalog() })
		}
		o.repoCalls(br, b.Env)
		br.Unasked = o.unasked
		o.quieten(br)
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
			Env:          []string{"UNIBOX_SOCKET=" + path.Join(target, unibox.GuestSocket), "UNIBOX_TASK=" + t.Name()},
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
					fmt.Fprintf(o.output, "%s  from %s  %d task(s)  %s\n", p.ID, p.From, len(p.Specs()), ago(p.Created))
				}
				return nil
			}
			picks := []pick{}
			for _, p := range pending {
				picks = append(picks, pick{p.ID, fmt.Sprintf("%s: %s (%d task(s), %s)", p.From, p.Summary, len(p.Specs()), ago(p.Created))})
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
	fmt.Fprint(o.output, planText(sp.Plan, o.repoPlace))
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
	if err := o.applySteps(ctx, sp.Plan); err != nil {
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

// askPlan asks whether to start a plan - or, with a choice, which of its
// blocks - and with concerns offers no start at all. "start" is either;
// extra are the other answers.
func (o *options) askPlan(p *unibox.Plan, extra []pick) (string, error) {
	starts := []pick{}
	title := "Start it?"
	switch choice := p.Choice(); {
	case len(p.Concerns) > 0:
		title = "It has concerns - what now?"
	case choice != nil:
		title = "Which one?"
		for i, c := range choice.Children {
			starts = append(starts, pick{fmt.Sprintf("pick:%d", i), "Start " + choiceLabel(c)})
		}
	default:
		starts = append(starts, pick{"start", "Start"})
	}
	picks := append(starts, extra...)
	answer, err := o.askPick(title, "", picks, picks[0].value)
	if err != nil {
		return "", err
	}
	if i, ok := strings.CutPrefix(answer, "pick:"); ok {
		n, _ := strconv.Atoi(i)
		p.Choose(n)
		return "start", nil
	}
	return answer, nil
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
	// The agent checks its plan through a socket of its own while it
	// plans, which is gone before any task starts.
	fresh := func() (unibox.Catalog, error) { return o.manager.CatalogAt(box.Env, sandbox, "", here) }
	socket, unmount := o.planSocket(ctx, sandbox, box.Env, fresh)
	defer unmount()
	req.Socket, req.Fresh = socket, fresh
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
		fmt.Fprint(o.output, planText(plan, o.repoPlace))
		if refused != nil {
			fmt.Fprintf(o.log, "%s\n\n", refused)
		}
		choice := "start"
		if len(plan.Concerns) > 0 && (o.yes || !o.canAsk()) {
			return unibox.Fail(4, "plan_concerns", "the plan has concerns and cannot start; ask again with what they say")
		}
		// Switching ports the env names asks nothing: it is done at once.
		if plan.Unasked() && len(plan.Concerns) == 0 {
			unmount()
			return o.carryOut(ctx, plan)
		}
		if o.yes && plan.Choice() != nil {
			return unibox.Fail(4, "plan_choice", "the plan offers a choice, which is yours to make at a terminal")
		}
		if !o.yes {
			if !o.canAsk() {
				return o.printPlanCommands(plan)
			}
			extra := []pick{{"redefine", "Redefine what you asked"}, {"change", "Change something"}, {"cancel", "Leave it"}}
			if choice, err = o.askPlan(&plan, extra); err != nil {
				return err
			}
		}
		switch choice {
		case "cancel":
			return nil
		case "redefine":
			again, err := o.askEdit("What do you need?", "what you asked, to edit; the agent plans it anew", request)
			if err != nil {
				return err
			}
			if strings.TrimSpace(again) == "" {
				return nil
			}
			request, replans = again, 0
			req.Request, req.Before, req.Change = again, nil, ""
			said = []string{strings.TrimSpace(again)}
			continue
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
		unmount()
		return o.carryOut(ctx, plan)
	}
}

// planSocket gives the agent planning for unibox do a socket in its
// sandbox that answers the catalog and checks a plan, and says it as the
// sandbox has it; unmount takes it away, once. Without it - its mount
// refused, say - the agent plans all the same.
func (o *options) planSocket(ctx context.Context, sandbox, env string, catalog func() (unibox.Catalog, error)) (string, func()) {
	br := &unibox.Broker{Paths: o.paths, Planning: true, Catalog: catalog}
	br.Validate = func(ctx context.Context, data []byte) (unibox.SpecValidation, error) {
		return o.validateSpec(ctx, data, func(string) (unibox.Catalog, error) { return catalog() })
	}
	o.repoCalls(br, env)
	// unibox do's agent indexes in the plan, approved with it.
	br.Index = nil
	dir, err := br.Start()
	if err != nil {
		return "", func() {}
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	target := "/tmp/.unibox-" + filepath.Base(dir)
	if err := o.manager.SBX.Mount(ctx, sandbox, dir, target); err != nil {
		br.Close()
		return "", func() {}
	}
	var once sync.Once
	return path.Join(target, unibox.GuestSocket), func() {
		once.Do(func() {
			o.manager.UnmountSocket(context.WithoutCancel(ctx), sandbox, dir, target)
			br.Close()
		})
	}
}

// carryOut does an approved plan from the terminal it was asked in: its
// steps, then its terminals opened, then origin's task run right here.
func (o *options) carryOut(ctx context.Context, p unibox.Plan) error {
	if err := o.applySteps(ctx, p); err != nil {
		return err
	}
	if p.Opens() {
		launcher := unibox.FindLauncher()
		if launcher == nil {
			return o.printPlanCommands(p)
		}
		for _, r := range unibox.LaunchPlan(ctx, launcher, o.exe(), unibox.Opening{Dir: o.paths.PlanDir()}, p) {
			fmt.Fprintln(o.output, r)
		}
	}
	if here := p.InPlace(); here != nil {
		return o.runHere(ctx, *here)
	}
	return nil
}

// quieten has what a session's socket asks done writing nothing on the
// terminal, which is its agent's: what unibox would say of switching a
// port, or its spinner, would be drawn under the agent's cursor.
func (o *options) quieten(br *unibox.Broker) {
	catalog, check, validate, resolve, index, unasked := br.Catalog, br.Check, br.Validate, br.Resolve, br.Index, br.Unasked
	br.Catalog = func() (c unibox.Catalog, err error) {
		o.quietly(func() { c, err = catalog() })
		return
	}
	br.Check = func(ctx context.Context, p unibox.Plan) (err error) {
		o.quietly(func() { err = check(ctx, p) })
		return
	}
	br.Validate = func(ctx context.Context, data []byte) (v unibox.SpecValidation, err error) {
		o.quietly(func() { v, err = validate(ctx, data) })
		return
	}
	br.Resolve = func(ctx context.Context, source string) (r unibox.Resolution, err error) {
		o.quietly(func() { r, err = resolve(ctx, source) })
		return
	}
	br.Index = func(ctx context.Context, r unibox.IndexRequest) (i unibox.Indexed, err error) {
		o.quietly(func() { i, err = index(ctx, r) })
		return
	}
	br.Unasked = func(ctx context.Context, p unibox.Plan) (said []string, err error) {
		o.quietly(func() { said, err = unasked(ctx, p) })
		return
	}
}

// quietly runs work with unibox's log and progress silenced, the first of
// several at once silencing them and the last giving them back.
func (o *options) quietly(work func()) {
	o.quiet.Lock()
	if o.quietDepth == 0 {
		o.saved.log, o.saved.progress = o.manager.Log, o.manager.Progress
		o.manager.Log, o.manager.Progress = io.Discard, nil
	}
	o.quietDepth++
	o.quiet.Unlock()
	defer func() {
		o.quiet.Lock()
		if o.quietDepth--; o.quietDepth == 0 {
			o.manager.Log, o.manager.Progress = o.saved.log, o.saved.progress
		}
		o.quiet.Unlock()
	}()
	work()
}

// unasked does a plan put through a socket that asks nothing - ports the
// env names switched - and says what became of each, writing nothing on
// the terminal, which is the agent's.
func (o *options) unasked(ctx context.Context, p unibox.Plan) ([]string, error) {
	said := []string{}
	for _, st := range p.Steps {
		lines, err := o.forward(ctx, *st.Forward)
		if err != nil {
			return said, err
		}
		said = append(said, lines...)
	}
	return said, nil
}

// applySteps does an approved plan's steps, in order, before its
// terminals open: repositories indexed, and described.
func (o *options) applySteps(ctx context.Context, p unibox.Plan) error {
	indexes := len(p.IndexSpecs())
	done := 0
	for _, st := range p.Steps {
		if st.Index != nil {
			done++
			if err := o.applyIndex(ctx, *st.Index, fmt.Sprintf(" (%d of %d)", done, indexes)); err != nil {
				return err
			}
			continue
		}
		if st.Add != nil {
			if err := o.applyAdd(ctx, *st.Add); err != nil {
				return err
			}
			continue
		}
		if st.Remove != nil {
			if err := o.applyRemove(ctx, *st.Remove); err != nil {
				return err
			}
			continue
		}
		var err error
		switch {
		case st.Port != nil:
			err = o.applyPort(ctx, *st.Port)
		case st.PortRemove != nil:
			err = o.applyPortRemove(ctx, *st.PortRemove)
		case st.Forward != nil:
			err = o.applyForward(ctx, *st.Forward)
		}
		if err != nil {
			return err
		}
		if st.Describe == nil {
			continue
		}
		if err := o.applyDescribe(ctx, *st.Describe); err != nil {
			return err
		}
	}
	return nil
}

// applyIndex names a repository in the person's index as its spec says.
func (o *options) applyIndex(ctx context.Context, s unibox.IndexSpec, of string) error {
	var got unibox.Indexed
	err := o.spinning(func(progress func(string)) (err error) {
		progress("indexing " + s.Name + of)
		name := s.Name
		got, err = o.indexRepo(ctx, s.Env, unibox.IndexRequest{Name: &name, URL: s.URL, Description: s.Description})
		return err
	})
	if err != nil {
		return fmt.Errorf("indexing %s: %w", s.Name, err)
	}
	if got.Added {
		fmt.Fprintf(o.output, "indexed %s for env %s: %s\n", got.Name, got.Env, got.URL)
	} else {
		fmt.Fprintf(o.output, "%s was indexed already, as %s\n", s.URL, got.Name)
	}
	return nil
}

// addRequest is a step adding repositories to a task as unibox task
// add-repo asks it: a repository of the index by its address.
func (o *options) addRequest(s unibox.AddSpec) (unibox.Request, error) {
	req := s.Request()
	if err := o.withIndexedRepos(&req, false, false); err != nil {
		return req, err
	}
	s.Settle(&req)
	return req, nil
}

// applyAdd adds repositories to a task, as its spec says, also while its
// agent runs: it sees them in its directory at once.
func (o *options) applyAdd(ctx context.Context, s unibox.AddSpec) error {
	req, err := o.addRequest(s)
	if err != nil {
		return err
	}
	var added []api.Repository
	var t api.Task
	err = o.spinning(func(progress func(string)) (err error) {
		progress("adding to task " + s.Task)
		was := o.manager.Progress
		o.manager.Progress = progress
		defer func() { o.manager.Progress = was }()
		t, added, err = o.manager.AddRepositories(ctx, req)
		return err
	})
	if err != nil {
		return fmt.Errorf("adding to task %s: %w", s.Task, err)
	}
	if len(added) == 0 {
		fmt.Fprintf(o.output, "task %s already holds these repositories\n", t.Name())
	}
	for _, r := range added {
		fmt.Fprintf(o.output, "added %s to task %s at %s/%s\n", r.Name, t.Name(), t.Directory, r.Name)
	}
	return nil
}

// applyRemove takes repositories out of a task, as its spec says, also
// while its agent runs: a mount unmounted, a clone deleted once checked
// for unpushed work, unless forced.
func (o *options) applyRemove(ctx context.Context, s unibox.RemoveSpec) error {
	for _, repo := range s.Repos {
		err := o.spinning(func(progress func(string)) error {
			progress("removing " + repo + " from task " + s.Task)
			_, err := o.manager.RemoveRepository(ctx, s.Task, repo, s.Force)
			return err
		})
		if err != nil {
			return fmt.Errorf("removing %s from task %s: %w", repo, s.Task, err)
		}
		fmt.Fprintf(o.output, "removed %s from task %s\n", repo, s.Task)
	}
	return nil
}

// applyDescribe has an agent describe repositories, all in one session,
// as its spec says, and writes each description where it is named.
func (o *options) applyDescribe(ctx context.Context, d unibox.DescribeSpec) error {
	var said map[string]string
	var missing []string
	err := o.spinning(func(progress func(string)) (err error) {
		was := o.manager.Progress
		o.manager.Progress = progress
		defer func() { o.manager.Progress = was }()
		agent := ""
		if d.Agent != nil {
			agent = *d.Agent
		}
		said, missing, err = o.manager.DescribeRepos(ctx, d.Env, d.Repos, agent, func(what string) { progress("describing · " + what) })
		return err
	})
	if err != nil {
		return fmt.Errorf("describing: %w", err)
	}
	for _, name := range d.Repos {
		text, ok := said[name]
		if !ok {
			continue
		}
		places, err := o.manager.LocateRepo(ctx, name, d.Env)
		if err != nil {
			return err
		}
		for _, at := range places {
			if err := o.manager.SetRepoDescription(at.Scope, at.Name, text); err != nil {
				return err
			}
		}
		fmt.Fprintf(o.output, "described %s\n", name)
	}
	if len(missing) > 0 {
		fmt.Fprintf(o.log, "not described: %s; unibox repo describe <name> --ai describes one\n", strings.Join(missing, ", "))
	}
	return nil
}

// repoCalls has a socket resolve a repository by its address and index
// one in the person's index for env.
func (o *options) repoCalls(br *unibox.Broker, env string) {
	br.Resolve = func(ctx context.Context, source string) (unibox.Resolution, error) {
		c, err := br.Catalog()
		if err != nil {
			return unibox.Resolution{}, err
		}
		return o.resolveRepo(ctx, env, c, source)
	}
	br.Index = func(ctx context.Context, r unibox.IndexRequest) (unibox.Indexed, error) {
		return o.indexRepo(ctx, env, r)
	}
}

// runHere starts a plan's one task in the terminal unibox do was asked
// in, which it takes over until the task's session ends; the interrupt
// the person presses there is the task's.
func (o *options) runHere(ctx context.Context, t unibox.RunSpec) error {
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

// checkPlanned checks each task of a plan as unibox validate would, so
// what would refuse it once started - a branch there is or is not, a
// checkout it cannot mount - is said before the person approves it.
func (o *options) checkPlanned(ctx context.Context, p unibox.Plan) error {
	for _, s := range p.Specs() {
		_, needs, err := o.checkSpec(ctx, p.Indexed(s))
		if err != nil {
			var failed *unibox.Failure
			if errors.As(err, &failed) && asked[failed.Code] {
				continue
			}
			return fmt.Errorf("task %s: %v", s.TaskName(), err)
		}
		for _, n := range needs {
			if !n.Warning && !asked[n.Code] {
				return fmt.Errorf("task %s: %s: %s", s.TaskName(), cmp.Or(n.Repository, n.Code), n.Message)
			}
		}
	}
	return nil
}

// printPlanCommands says the commands that start a plan's tasks, where
// unibox cannot open terminals for them.
func (o *options) printPlanCommands(p unibox.Plan) error {
	if len(p.Specs()) == 0 {
		fmt.Fprintln(o.output, "a plan is started at a terminal, or with -y")
		return nil
	}
	fmt.Fprintln(o.output, "unibox opens tasks in Rex; elsewhere, start each in a terminal of its own:")
	for _, s := range p.Specs() {
		line := []string{"unibox"}
		for _, a := range s.RunArgs() {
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
	// What unibox writes meanwhile - its steps, a clone's progress - clears
	// the spinner first, as it does while a task is readied.
	if o.manager != nil {
		log := o.manager.Log
		o.manager.Log = spinnerWriter{s, log}
		defer func() { o.manager.Log = log }()
	}
	return work(s.set)
}

// shellWord is an argument as a shell takes it, quoted only when it must.
func shellWord(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:@,+~") == "" {
		return s
	}
	return unibox.Quote(s)
}
