package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
)

// readSpec reads a spec as --spec gives it: the JSON itself, - for the
// standard input, or a file's path.
func (o *options) readSpec(value string) ([]byte, error) {
	switch v := strings.TrimSpace(value); {
	case v == "-":
		return io.ReadAll(o.input)
	case strings.HasPrefix(v, "{"):
		return []byte(v), nil
	default:
		return os.ReadFile(v)
	}
}

// specRequest is the task a spec says, as unibox run's flags would ask
// it: an env's repository by name is its index's, said as the spec says.
func (o *options) specRequest(s unibox.RunSpec) (unibox.Request, error) {
	req := s.Request()
	if s.Resume {
		return req, nil
	}
	if err := o.withIndexedRepos(&req, false, false); err != nil {
		return req, err
	}
	s.Settle(&req)
	if req.Bare && req.Task == "" {
		req.Task = unibox.FreshTaskName(func(n string) bool { return o.taskNames()[n] })
	}
	return req, nil
}

// checkSpec says what a task's spec would be refused for once started:
// its branches as the forge and checkouts have them, and what unibox task
// check says; with all, everything a task's start asks of the person too.
func (o *options) checkSpec(ctx context.Context, s unibox.RunSpec) (unibox.Request, []api.Need, error) {
	req, err := o.specRequest(s)
	if err != nil {
		return req, nil, err
	}
	needs, err := unibox.SpecNeeds(ctx, req, s)
	if err != nil {
		return req, nil, err
	}
	check, err := o.manager.Check(ctx, req)
	if err != nil {
		return req, nil, err
	}
	return req, append(needs, check.Needs...), nil
}

func (o *options) validateCommand() *cobra.Command {
	var spec string
	c := &cobra.Command{Use: "validate --spec <json|file|->", Args: cobra.NoArgs, Short: "Check a spec - a task, a repository to index or describe, a plan - doing nothing", Long: `Checks a spec - ` + unibox.RunSpecKind + `, a task as unibox run --spec
starts it; ` + unibox.IndexSpecKind + `, a repository to index;
` + unibox.DescribeSpecKind + `, repositories to describe; or
` + unibox.PlanSpecKind + `, a plan of these - as unibox would before doing
it: every field said, what it names there, each new branch absent and
each branch taken present on the forge or in the checkout, each address
to index answered for, and what unibox task check says of each task.
Nothing is started, nothing made. Exits 4 when what it says is not ready.`, RunE: func(cmd *cobra.Command, args []string) error {
		if spec == "" {
			return fmt.Errorf("--spec gives the spec: its JSON, a file, or - for the standard input")
		}
		data, err := o.readSpec(spec)
		if err != nil {
			return err
		}
		result, err := o.validateSpec(cmd.Context(), data, o.envCatalog)
		if err != nil {
			return err
		}
		if o.json {
			if err := o.write(result); err != nil {
				return err
			}
		} else {
			for _, st := range result.Steps {
				state := "ready"
				if !st.Ready {
					state = "not ready"
				}
				fmt.Fprintf(o.output, "%s %s: %s\n", strings.TrimSuffix(strings.TrimPrefix(st.Kind, "unibox."), "/v1"), st.Name, state)
				for _, n := range st.Needs {
					fmt.Fprintf(o.output, "  %s: %s\n", n.Code, n.Message)
				}
			}
			for _, t := range result.Tasks {
				state := "ready"
				if !t.Ready {
					state = "not ready"
				}
				fmt.Fprintf(o.output, "%s: %s\n", t.Name, state)
				for _, n := range t.Needs {
					fmt.Fprintf(o.output, "  %s: %s %s\n", n.Code, n.Repository, n.Message)
				}
			}
		}
		if !result.Ready {
			return &reportedError{4}
		}
		return nil
	}}
	c.Flags().StringVar(&spec, "spec", "", "The spec: its JSON, a file holding it, or - to read it from the standard input")
	return c
}

// validateSpec checks a spec of any kind as unibox validate does, against
// the catalog asked of catalog - of the env the spec names, or "" for a
// plan's context - and says each step's and task's needs; one that does
// not hold is an error of code spec_invalid.
func (o *options) validateSpec(ctx context.Context, data []byte, catalog func(env string) (unibox.Catalog, error)) (unibox.SpecValidation, error) {
	kind, err := unibox.SpecKind(data)
	if err != nil {
		return unibox.SpecValidation{}, unibox.Fail(4, "spec_invalid", "%v", err)
	}
	result := unibox.SpecValidation{APIVersion: api.Version, Kind: kind, Ready: true, Steps: []unibox.StepValidation{}, Tasks: []unibox.TaskValidation{}}
	invalid := func(err error) (unibox.SpecValidation, error) {
		return result, unibox.Fail(4, "spec_invalid", "%v", err)
	}
	var specs []unibox.RunSpec
	var steps []unibox.Step
	switch kind {
	case unibox.RunSpecKind:
		s, err := unibox.ReadRunSpec(data)
		if err != nil {
			return invalid(err)
		}
		c, err := catalog(s.Env)
		if err != nil {
			return result, err
		}
		if err := c.CheckSpec(s); err != nil {
			return invalid(err)
		}
		specs = []unibox.RunSpec{s}
	case unibox.IndexSpecKind, unibox.DescribeSpecKind, unibox.AddSpecKind, unibox.RemoveSpecKind, unibox.PortSpecKind, unibox.PortRemoveSpecKind, unibox.ForwardSpecKind:
		var st unibox.Step
		env := ""
		switch kind {
		case unibox.IndexSpecKind:
			s, err := unibox.ReadIndexSpec(data)
			if err != nil {
				return invalid(err)
			}
			st.Index, env = &s, s.Env
		case unibox.AddSpecKind:
			s, err := unibox.ReadAddSpec(data)
			if err != nil {
				return invalid(err)
			}
			st.Add, env = &s, o.manager.EnvOfTask(s.Task)
		case unibox.RemoveSpecKind:
			s, err := unibox.ReadRemoveSpec(data)
			if err != nil {
				return invalid(err)
			}
			st.Remove, env = &s, o.manager.EnvOfTask(s.Task)
		case unibox.PortSpecKind:
			s, err := unibox.ReadPortSpec(data)
			if err != nil {
				return invalid(err)
			}
			st.Port, env = &s, deref(s.Env)
		case unibox.PortRemoveSpecKind:
			s, err := unibox.ReadPortRemoveSpec(data)
			if err != nil {
				return invalid(err)
			}
			st.PortRemove, env = &s, deref(s.Env)
		case unibox.ForwardSpecKind:
			s, err := unibox.ReadForwardSpec(data)
			if err != nil {
				return invalid(err)
			}
			st.Forward, env = &s, o.manager.EnvOfSandbox(s.Sandbox)
		default:
			s, err := unibox.ReadDescribeSpec(data)
			if err != nil {
				return invalid(err)
			}
			st.Describe, env = &s, s.Env
		}
		c, err := catalog(env)
		if err != nil {
			return result, err
		}
		if err := c.CheckSteps([]unibox.Step{st}); err != nil {
			return invalid(err)
		}
		steps = []unibox.Step{st}
	default:
		p, err := unibox.ReadPlan(data)
		if err != nil {
			return invalid(err)
		}
		c, err := catalog("")
		if err != nil {
			return result, err
		}
		if err := c.CheckPlan(&p); err != nil {
			return invalid(err)
		}
		steps = p.Steps
		for _, s := range p.Specs() {
			specs = append(specs, p.Indexed(s))
		}
	}
	for _, st := range steps {
		v := o.checkStep(ctx, st)
		result.Ready = result.Ready && v.Ready
		result.Steps = append(result.Steps, v)
	}
	for _, s := range specs {
		req, needs, err := o.checkSpec(ctx, s)
		if err != nil {
			return result, err
		}
		t := unibox.TaskValidation{Name: cmpOr(req.Task, s.TaskName(), "(named by unibox)"), Ready: needsStatus(needs) == 0, Needs: needs}
		result.Ready = result.Ready && t.Ready
		result.Tasks = append(result.Tasks, t)
	}
	return result, nil
}

// checkStep says what would stop a step: a repository to index the forge
// does not answer for, or repositories to describe in an env with no
// sandbox to read them in.
func (o *options) checkStep(ctx context.Context, st unibox.Step) unibox.StepValidation {
	v := unibox.StepValidation{Ready: true, Needs: []api.Need{}}
	if s := st.Index; s != nil {
		v.Kind, v.Name = s.Kind, s.Name
		if _, err := unibox.ForgeHead(ctx, s.URL); err != nil {
			v.Ready = false
			v.Needs = append(v.Needs, api.Need{Code: "forge_unreachable", Repository: s.Name, Message: fmt.Sprintf("the forge does not answer for %s: %v", s.URL, err)})
		}
		return v
	}
	if rm := st.Remove; rm != nil {
		v.Kind, v.Name = rm.Kind, rm.Task
		return v
	}
	switch {
	case st.Port != nil:
		v.Kind, v.Name = st.Port.Kind, st.Port.Name
		return v
	case st.PortRemove != nil:
		v.Kind, v.Name = st.PortRemove.Kind, st.PortRemove.Name
		return v
	case st.Forward != nil:
		v.Kind, v.Name = st.Forward.Kind, st.Forward.Sandbox
		if _, running, err := o.manager.SandboxPorts(ctx, st.Forward.Sandbox); err != nil || !running {
			v.Ready = false
			v.Needs = append(v.Needs, api.Need{Code: "sandbox_stopped", Message: fmt.Sprintf("sandbox %s is not running; a port is switched while it runs - resume a task of it first", st.Forward.Sandbox)})
		}
		return v
	}
	if add := st.Add; add != nil {
		v.Kind, v.Name = add.Kind, add.Task
		req, err := o.addRequest(*add)
		if err == nil {
			var needs []api.Need
			needs, err = unibox.SpecNeeds(ctx, req, unibox.RunSpec{Repos: add.Repos})
			for _, n := range needs {
				v.Ready = v.Ready && n.Warning
			}
			v.Needs = append(v.Needs, needs...)
		}
		if err != nil {
			v.Ready = false
			v.Needs = append(v.Needs, api.Need{Code: "add_refused", Message: err.Error()})
		}
		return v
	}
	d := st.Describe
	v.Kind, v.Name = d.Kind, strings.Join(d.Repos, ", ")
	if env, err := o.manager.Config.LoadEnv(d.Env); err == nil {
		if state, err := o.paths.ReadState(); err == nil {
			if _, ok := state.Sandboxes[env.SandboxName()]; !ok {
				v.Ready = false
				v.Needs = append(v.Needs, api.Need{Code: "sandbox_not_found", Message: fmt.Sprintf("describing reads the repositories in env %s's sandbox, and there is none; unibox sandbox create -e %s makes it", d.Env, d.Env)})
			}
		}
	}
	return v
}

func (o *options) applyCommand() *cobra.Command {
	var spec string
	c := &cobra.Command{Use: "apply --spec <json|file|->", Args: cobra.NoArgs, Short: "Do what a spec says: start a task, index or describe repositories, or carry out a plan once you approve it", Long: `Does what a spec says, checked first as unibox validate checks it:
` + unibox.RunSpecKind + ` starts the task here, as unibox run --spec;
` + unibox.IndexSpecKind + ` names a repository in your index;
` + unibox.DescribeSpecKind + ` has an agent describe repositories, all in
one session; ` + unibox.PlanSpecKind + ` is put to you as unibox do puts
one, and carried out once you start it - its steps, then its terminals,
from this one. A plan saved is started again, no agent asked.`, RunE: func(cmd *cobra.Command, args []string) error {
		if spec == "" {
			return fmt.Errorf("--spec gives the spec: its JSON, a file, or - for the standard input")
		}
		data, err := o.readSpec(spec)
		if err != nil {
			return err
		}
		kind, err := unibox.SpecKind(data)
		if err != nil {
			return unibox.Fail(4, "spec_invalid", "%v", err)
		}
		switch kind {
		case unibox.RunSpecKind:
			if o.json {
				return fmt.Errorf("a task owns the terminal; apply it without --json")
			}
			return o.runSpecData(cmd, data, false)
		case unibox.PlanSpecKind:
			if o.json {
				return fmt.Errorf("a plan is put to you at the terminal; apply it without --json")
			}
			return o.applyPlan(cmd.Context(), data)
		}
		ctx := cmd.Context()
		v, err := o.validateSpec(ctx, data, o.envCatalog)
		if err != nil {
			return err
		}
		if !v.Ready {
			for _, st := range v.Steps {
				for _, n := range st.Needs {
					fmt.Fprintf(o.log, "%s: %s\n", n.Code, n.Message)
				}
			}
			return &reportedError{4}
		}
		switch kind {
		case unibox.IndexSpecKind:
			s, _ := unibox.ReadIndexSpec(data)
			err = o.applyIndex(ctx, s, "")
		case unibox.AddSpecKind:
			s, _ := unibox.ReadAddSpec(data)
			err = o.applyAdd(ctx, s)
		case unibox.RemoveSpecKind:
			s, _ := unibox.ReadRemoveSpec(data)
			err = o.applyRemove(ctx, s)
		case unibox.PortSpecKind:
			s, _ := unibox.ReadPortSpec(data)
			err = o.applyPort(ctx, s)
		case unibox.PortRemoveSpecKind:
			s, _ := unibox.ReadPortRemoveSpec(data)
			err = o.applyPortRemove(ctx, s)
		case unibox.ForwardSpecKind:
			s, _ := unibox.ReadForwardSpec(data)
			err = o.applyForward(ctx, s)
		default:
			s, _ := unibox.ReadDescribeSpec(data)
			err = o.applyDescribe(ctx, s)
		}
		if err != nil || !o.json {
			return err
		}
		return o.write(map[string]any{"api_version": api.Version, "ok": true, "kind": kind})
	}}
	c.Flags().StringVar(&spec, "spec", "", "The spec: its JSON, a file holding it, or - to read it from the standard input")
	return c
}

// envCatalog is the catalog asked in env, or the context's for "".
func (o *options) envCatalog(env string) (unibox.Catalog, error) {
	target := unibox.Request{Env: env}
	o.defaultTarget(&target)
	return o.manager.Catalog(target.Env, target.Sandbox, "")
}

// applyPlan puts a plan's spec to the person, checked as unibox do checks
// one, and carries it out once they start it.
func (o *options) applyPlan(ctx context.Context, data []byte) error {
	p, err := unibox.ReadPlan(data)
	if err != nil {
		return unibox.Fail(4, "spec_invalid", "%v", err)
	}
	var target unibox.Request
	o.defaultTarget(&target)
	c, err := o.manager.Catalog(target.Env, target.Sandbox, "")
	if err != nil {
		return err
	}
	if err := c.CheckPlan(&p); err != nil {
		return unibox.Fail(4, "spec_invalid", "%v", err)
	}
	if err := o.checkPlanned(ctx, p); err != nil {
		return unibox.Fail(4, "plan_refused", "%v", err)
	}
	fmt.Fprint(o.output, planText(p, o.repoPlace))
	switch {
	case len(p.Concerns) > 0:
		return unibox.Fail(4, "plan_concerns", "the plan has concerns and cannot start")
	case p.Unasked():
		return o.carryOut(ctx, p)
	case o.yes && p.Choice() != nil:
		return unibox.Fail(4, "plan_choice", "the plan offers a choice, which is yours to make at a terminal")
	case !o.yes && !o.canAsk():
		return unibox.Fail(4, "plan_unapproved", "a plan starts once approved at a terminal, or with -y")
	}
	if !o.yes {
		choice, err := o.askPlan(&p, []pick{{"cancel", "Leave it"}})
		if err != nil || choice == "cancel" {
			return err
		}
	}
	if err := o.manager.RecheckPlan(&p, target.Env, target.Sandbox, ""); err != nil {
		return err
	}
	return o.carryOut(ctx, p)
}

func cmpOr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// runSpec is unibox run --spec: the task the spec says, checked as
// validate checks it, then started as unibox run starts one.
func (o *options) runSpec(cmd *cobra.Command, value string, acp bool) error {
	data, err := o.readSpec(value)
	if err != nil {
		return err
	}
	return o.runSpecData(cmd, data, acp)
}

func (o *options) runSpecData(cmd *cobra.Command, data []byte, acp bool) error {
	s, err := unibox.ReadRunSpec(data)
	if err != nil {
		return unibox.Fail(4, "spec_invalid", "%v", err)
	}
	c, err := o.manager.Catalog(s.Env, "", "")
	if err != nil {
		return err
	}
	if err := c.CheckSpec(s); err != nil {
		return unibox.Fail(4, "spec_invalid", "%v", err)
	}
	req, err := o.specRequest(s)
	if err != nil {
		return err
	}
	if acp && s.Prompt != "" {
		return unibox.Fail(4, "spec_invalid", "over ACP the client sends the prompt; give the spec an empty one")
	}
	req.ACP = acp
	needs, err := unibox.SpecNeeds(cmd.Context(), req, s)
	if err != nil {
		return err
	}
	for _, n := range needs {
		if !n.Warning {
			return unibox.Fail(4, n.Code, "%s: %s", n.Repository, n.Message)
		}
	}
	if err := o.preflight(cmd, &req); err != nil {
		return err
	}
	return o.runTask(cmd.Context(), req, nil)
}

// askEdit has the person edit a text, which it starts as.
func (o *options) askEdit(title, description, value string) (string, error) {
	err := o.runField(huh.NewText().Title(title).Description(description).Value(&value))
	return value, err
}

// planText is a plan as the person reads it before approving: its
// concerns, then where each terminal opens and the task it runs.
func planText(p unibox.Plan, where repoPlacer) string {
	if where == nil {
		where = plainPlace
	}
	var b strings.Builder
	fmt.Fprintln(&b, listTitle.Render("Plan: "+p.Summary))
	for _, c := range p.Concerns {
		fmt.Fprintln(&b, portErr.Render("! "+c))
	}
	if len(p.Concerns) > 0 {
		fmt.Fprintln(&b, portHelp.Render("  it cannot start with concerns: redefine what you asked, or change it"))
	}
	if len(p.Steps) > 0 {
		fmt.Fprintf(&b, "\nfirst, in order:\n")
		for i, st := range p.Steps {
			fmt.Fprintf(&b, "  %d. %s", i+1, stepText(st, where))
		}
	}
	for _, blk := range p.Blocks {
		fmt.Fprintln(&b)
		writeBlock(&b, blk, "", true, where)
	}
	if len(p.Blocks) == 0 {
		fmt.Fprintln(&b, portHelp.Render("\nopens no terminal"))
	}
	fmt.Fprintln(&b)
	return b.String()
}

func writeBlock(b *strings.Builder, blk unibox.Block, indent string, root bool, where repoPlacer) {
	in := indent + "  "
	switch blk.Type {
	case unibox.BlockSession:
		fmt.Fprintf(b, "%snew session %s\n", indent, portOn.Render(blk.Name))
		for _, c := range blk.Children {
			writeBlock(b, c, in, false, where)
		}
	case unibox.BlockTab:
		what := "new tab"
		if !root {
			what = "tab"
		}
		fmt.Fprintf(b, "%s%s %s\n", indent, what, portOn.Render(blk.Title))
		writeBlock(b, blk.Children[0], in, false, where)
	case unibox.BlockSplit:
		if root {
			fmt.Fprintf(b, "%shere, split from this terminal:\n", indent)
			indent, in = in, in+"  "
		}
		fmt.Fprintf(b, "%s%s %s\n", indent, map[string]string{"columns": "side by side", "rows": "one above another"}[blk.Direction], portHelp.Render(unibox.Percents(blk.Sizes)))
		for _, c := range blk.Children {
			writeBlock(b, c, in, false, where)
		}
	case unibox.BlockChoice:
		fmt.Fprintf(b, "%sone of these, as you pick:\n", indent)
		for i, c := range blk.Children {
			fmt.Fprintf(b, "%s[%d]\n", in, i+1)
			writeBlock(b, c, in+"  ", root, where)
		}
	case unibox.BlockOrigin:
		if blk.Spec == nil {
			fmt.Fprintf(b, "%sthis terminal, as it is\n", indent)
			return
		}
		writeTask(b, *blk.Spec, indent, "here, in this terminal", where)
	case unibox.BlockPane:
		writeTask(b, *blk.Spec, indent, "", where)
	}
}

func writeTask(b *strings.Builder, s unibox.RunSpec, indent, where string, place repoPlacer) {
	head := portOn.Render(s.TaskName()) + "  env " + s.Env
	if s.Sandbox != nil && *s.Sandbox != "" {
		head += ", sandbox " + *s.Sandbox
	}
	for _, v := range []*string{s.Agent, s.Model, s.Effort} {
		if v != nil && *v != "" {
			head += ", " + *v
		}
	}
	if s.Rm {
		head += ", removed when it ends"
	}
	if where != "" {
		head += "  " + portHelp.Render(where)
	}
	fmt.Fprintf(b, "%s▸ %s\n", indent, head)
	in := indent + "    "
	if s.Resume {
		fmt.Fprintf(b, "%sresumed: the task there is, as it holds\n", in)
	} else if len(s.Repos) == 0 {
		fmt.Fprintf(b, "%sno repository\n", in)
	}
	for _, r := range s.Repos {
		fmt.Fprintf(b, "%s%s\n", in, repoText(r, s.Env, "", place))
	}
	if strings.TrimSpace(s.Prompt) == "" {
		if s.Resume {
			fmt.Fprintln(b, portHelp.Render(in+"no first message: it goes on where it was"))
		} else {
			fmt.Fprintln(b, portHelp.Render(in+"no first message: the agent waits for you"))
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(s.Prompt), "\n") {
		if line != "" {
			fmt.Fprintln(b, in+"│ "+line)
		}
	}
}

// stepText is a plan's step as the person reads it: a repository to index
// for them, or repositories to describe.
func stepText(st unibox.Step, where repoPlacer) string {
	if st.Port != nil || st.PortRemove != nil || st.Forward != nil {
		return portStepText(st)
	}
	if s := st.Index; s != nil {
		line := fmt.Sprintf("index %s  %s  %s\n", portOn.Render(s.Name), clonePath.Render(s.URL), portHelp.Render("env "+s.Env+", taken by no task unasked"))
		if s.Description != nil && *s.Description != "" {
			line += portHelp.Render("       "+*s.Description) + "\n"
		}
		return line
	}
	if rm := st.Remove; rm != nil {
		line := fmt.Sprintf("remove from task %s:\n", portOn.Render(rm.Task))
		for _, r := range rm.Repos {
			line += "       " + r + portHelp.Render(" · a mount unmounted, never deleted; a clone deleted once checked for unpushed work") + "\n"
		}
		if rm.Force {
			line += portErr.Render("       forced: a clone's unpushed work is discarded") + "\n"
		}
		return line
	}
	if add := st.Add; add != nil {
		line := fmt.Sprintf("add to task %s:\n", portOn.Render(add.Task))
		for _, r := range add.Repos {
			line += "       " + repoText(r, "", add.Task, where) + "\n"
		}
		return line
	}
	d := st.Describe
	agent := "the planning agent"
	if d.Agent != nil {
		agent = *d.Agent
	}
	return fmt.Sprintf("describe in one session of %s, env %s: %s\n", agent, d.Env, strings.Join(d.Repos, ", "))
}

// repoPlacer says where a repository a spec names is - of env, or of a
// task's env - as the person reads it: its name, its forge's address and
// its checkout on this machine, each where there is one.
type repoPlacer func(env, task, repo string) (name, url, path string)

// repoPlace places a repository by the index of its env, else as the
// checkout or address it is.
func (o *options) repoPlace(env, task, repo string) (string, string, string) {
	ctx := context.Background()
	if env == "" && task != "" {
		env = o.manager.EnvOfTask(task)
	}
	if e, err := o.manager.Config.LoadEnv(env); err == nil {
		if r, ok := e.Repos[repo]; ok {
			if local := r.LocalPath(); local != "" {
				p, _ := unibox.ExpandPath(local)
				return repo, unibox.SourceURL(ctx, p), tildePath(p)
			}
			return repo, r.URL, ""
		}
	}
	if p, err := unibox.ExpandPath(repo); err == nil && isDirectory(p) {
		return filepath.Base(p), unibox.SourceURL(ctx, p), tildePath(p)
	}
	return plainPlace(env, task, repo)
}

// plainPlace places a repository by what it says alone.
func plainPlace(_, _, repo string) (string, string, string) {
	if strings.HasPrefix(repo, "/") || strings.HasPrefix(repo, "~") {
		return filepath.Base(repo), "", repo
	}
	if strings.Contains(repo, "://") || strings.Contains(repo, "@") {
		return repoNameOf(repo), repo, ""
	}
	return repo, "", ""
}

// repoText is a task's repository as the person reads it, in the lists'
// colours: its name and branch, whether that is made and from where, and
// where it is - mounted, its checkout orange; cloned, its address grey -
// with its address and checkout both, where there are.
func repoText(r unibox.SpecRepo, env, task string, where repoPlacer) string {
	name, url, path := where(env, task, r.Repo)
	line := name + "@" + branchName.Render(r.Branch.Name)
	if r.Branch.Create {
		from := "the branch it is on"
		if r.Branch.From != nil {
			from = *r.Branch.From
		} else if r.Source == unibox.SourceClone {
			from = "the forge's default"
		}
		line += portHelp.Render(" · new from " + from)
	}
	if r.Source == unibox.SourceMount {
		line += "  " + repoMount.Render("mount:") + mountPath.Render(" "+cmpOr(path, r.Repo))
		if url != "" {
			line += clonePath.Render(" · " + url)
		}
		return line
	}
	line += "  " + portHelp.Render("clone:") + clonePath.Render(" "+cmpOr(url, r.Repo))
	if path != "" {
		line += clonePath.Render(" · " + path)
	}
	return line
}

// choiceLabel names a block of a choice by its first task.
func choiceLabel(blk unibox.Block) string {
	p := unibox.Plan{Blocks: []unibox.Block{blk}}
	specs := p.Specs()
	if len(specs) == 0 {
		return "this terminal as it is"
	}
	s := specs[0]
	label := s.TaskName()
	if s.Resume {
		label = "resume " + label
	}
	if s.Agent != nil && *s.Agent != "" {
		label += " with " + *s.Agent
	}
	if len(specs) > 1 {
		label += fmt.Sprintf(" and %d more", len(specs)-1)
	}
	return label
}

// resolveRepo says what unibox knows of a repository by its address, for
// an agent's socket: whether env's index has it, by which name, whether
// its tasks held it lately, and whether the forge answers for it.
func (o *options) resolveRepo(ctx context.Context, env string, c unibox.Catalog, source string) (unibox.Resolution, error) {
	url, err := unibox.CloneURL(source)
	if err != nil {
		return unibox.Resolution{}, fmt.Errorf("%s is no forge's address: %w", source, err)
	}
	res := unibox.Resolution{Source: source, URL: url}
	want := unibox.SourceURL(ctx, url)
	for _, e := range c.Envs {
		if e.Name != env {
			continue
		}
		for _, name := range sortedKeys(e.Repos) {
			if strings.EqualFold(unibox.SourceURL(ctx, e.Repos[name].URL), want) {
				res.Indexed = &name
				break
			}
		}
		for _, r := range e.Recent {
			res.Recent = res.Recent || strings.EqualFold(unibox.SourceURL(ctx, r.Source), want)
		}
	}
	head, err := unibox.ForgeHead(ctx, url)
	if err != nil {
		res.Error = err.Error()
		return res, nil
	}
	res.Reachable = true
	if head != "" {
		res.DefaultBranch = &head
	}
	return res, nil
}

// indexRepo names a forge's repository in the person's index for env, as
// unibox repo add does, taken by no new task unasked; one the index has
// already is answered as it is named.
func (o *options) indexRepo(ctx context.Context, env string, r unibox.IndexRequest) (unibox.Indexed, error) {
	url, err := unibox.CloneURL(r.URL)
	if err != nil || strings.HasPrefix(r.URL, "/") || strings.HasPrefix(r.URL, "~") || strings.HasPrefix(r.URL, ".") {
		return unibox.Indexed{}, fmt.Errorf("%s is no forge's address; only an address is indexed here", r.URL)
	}
	if _, err := unibox.ForgeHead(ctx, url); err != nil {
		return unibox.Indexed{}, fmt.Errorf("the forge does not answer for %s, so it is not indexed: %w", url, err)
	}
	names := repoNamesOf(url)
	if r.Name != nil {
		if err := unibox.ValidName(*r.Name); err != nil {
			return unibox.Indexed{}, fmt.Errorf("name %q: %w", *r.Name, err)
		}
		names = append([]string{*r.Name}, names...)
	}
	scope := unibox.Scope{Env: env}
	name, known, err := o.manager.NameFor(ctx, scope, url, names)
	if err != nil {
		return unibox.Indexed{}, err
	}
	if known {
		return unibox.Indexed{Name: name, URL: cmpOr(o.manager.Config.ScopeRepoURL(scope, name), url), Env: env}, nil
	}
	repo := unibox.IndexedRepo{URL: url, Default: unibox.RepoOff}
	if r.Description != nil {
		repo.Description = strings.TrimSpace(*r.Description)
	}
	if err := o.manager.SetRepo(scope, name, repo); err != nil {
		return unibox.Indexed{}, err
	}
	return unibox.Indexed{Name: name, URL: url, Env: env, Added: true}, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
