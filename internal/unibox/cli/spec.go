package cli

import (
	"context"
	"fmt"
	"io"
	"os"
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
	c := &cobra.Command{Use: "validate --spec <json|file|->", Args: cobra.NoArgs, Short: "Check a task's or a plan's spec as unibox run and unibox do would, starting nothing", Long: `Checks a spec - ` + unibox.RunSpecKind + `, a task as unibox run --spec
starts it, or ` + unibox.PlanSpecKind + `, a plan of tasks laid out in
terminals - as unibox would before starting it: every field said, what
it names there, each new branch absent and each branch taken present on
the forge or in the checkout, and what unibox task check says of each
task. Nothing is started, nothing made. Exits 4 when a task is not ready.`, RunE: func(cmd *cobra.Command, args []string) error {
		if spec == "" {
			return fmt.Errorf("--spec gives the spec: its JSON, a file, or - for the standard input")
		}
		data, err := o.readSpec(spec)
		if err != nil {
			return err
		}
		result, err := o.validateSpec(cmd.Context(), data, func(env string) (unibox.Catalog, error) {
			target := unibox.Request{Env: env}
			o.defaultTarget(&target)
			return o.manager.Catalog(target.Env, target.Sandbox, "")
		})
		if err != nil {
			return err
		}
		if o.json {
			if err := o.write(result); err != nil {
				return err
			}
		} else {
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

// validateSpec checks a spec as unibox validate does, against the catalog
// asked of catalog - of the env a task's spec names, or "" for a plan's
// context - and says each task's needs; one that does not hold is an
// error of code spec_invalid.
func (o *options) validateSpec(ctx context.Context, data []byte, catalog func(env string) (unibox.Catalog, error)) (unibox.SpecValidation, error) {
	kind, err := unibox.SpecKind(data)
	if err != nil {
		return unibox.SpecValidation{}, unibox.Fail(4, "spec_invalid", "%v", err)
	}
	result := unibox.SpecValidation{APIVersion: api.Version, Kind: kind, Ready: true, Tasks: []unibox.TaskValidation{}}
	var specs []unibox.RunSpec
	if kind == unibox.RunSpecKind {
		s, err := unibox.ReadRunSpec(data)
		if err != nil {
			return result, unibox.Fail(4, "spec_invalid", "%v", err)
		}
		c, err := catalog(s.Env)
		if err != nil {
			return result, err
		}
		if err := c.CheckSpec(s); err != nil {
			return result, unibox.Fail(4, "spec_invalid", "%v", err)
		}
		specs = []unibox.RunSpec{s}
	} else {
		p, err := unibox.ReadPlan(data)
		if err != nil {
			return result, unibox.Fail(4, "spec_invalid", "%v", err)
		}
		c, err := catalog("")
		if err != nil {
			return result, err
		}
		if err := c.CheckPlan(&p); err != nil {
			return result, unibox.Fail(4, "spec_invalid", "%v", err)
		}
		for _, s := range p.Specs() {
			specs = append(specs, p.Indexed(s))
		}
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
func (o *options) runSpec(cmd *cobra.Command, value string) error {
	data, err := o.readSpec(value)
	if err != nil {
		return err
	}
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
func planText(p unibox.Plan) string {
	var b strings.Builder
	fmt.Fprintln(&b, listTitle.Render("Plan: "+p.Summary))
	for _, c := range p.Concerns {
		fmt.Fprintln(&b, portErr.Render("! "+c))
	}
	if len(p.Concerns) > 0 {
		fmt.Fprintln(&b, portHelp.Render("  it cannot start with concerns: redefine what you asked, or change it"))
	}
	if len(p.Index) > 0 {
		fmt.Fprintf(&b, "\nindex for you, taken by no task unasked:\n")
		for _, step := range p.Index {
			fmt.Fprintf(&b, "  %s  %s  %s\n", portOn.Render(step.Name), step.URL, portHelp.Render("env "+step.Env))
			if step.Description != nil && *step.Description != "" {
				fmt.Fprintln(&b, portHelp.Render("    "+*step.Description))
			}
		}
	}
	if d := p.Describe; d != nil {
		agent := "the planning agent"
		if d.Agent != nil {
			agent = *d.Agent
		}
		fmt.Fprintf(&b, "\ndescribe in one session of %s, env %s:\n  %s\n", agent, d.Env, strings.Join(d.Repos, ", "))
	}
	for _, blk := range p.Blocks {
		fmt.Fprintln(&b)
		writeBlock(&b, blk, "", true)
	}
	if len(p.Blocks) == 0 {
		fmt.Fprintln(&b, portHelp.Render("\nopens no terminal"))
	}
	fmt.Fprintln(&b)
	return b.String()
}

func writeBlock(b *strings.Builder, blk unibox.Block, indent string, root bool) {
	in := indent + "  "
	switch blk.Type {
	case unibox.BlockSession:
		fmt.Fprintf(b, "%snew session %s\n", indent, portOn.Render(blk.Name))
		for _, c := range blk.Children {
			writeBlock(b, c, in, false)
		}
	case unibox.BlockTab:
		what := "new tab"
		if !root {
			what = "tab"
		}
		fmt.Fprintf(b, "%s%s %s\n", indent, what, portOn.Render(blk.Title))
		writeBlock(b, blk.Children[0], in, false)
	case unibox.BlockSplit:
		if root {
			fmt.Fprintf(b, "%shere, split from this terminal:\n", indent)
			indent, in = in, in+"  "
		}
		fmt.Fprintf(b, "%s%s %s\n", indent, map[string]string{"columns": "side by side", "rows": "one above another"}[blk.Direction], portHelp.Render(unibox.Percents(blk.Sizes)))
		for _, c := range blk.Children {
			writeBlock(b, c, in, false)
		}
	case unibox.BlockChoice:
		fmt.Fprintf(b, "%sone of these, as you pick:\n", indent)
		for i, c := range blk.Children {
			fmt.Fprintf(b, "%s[%d]\n", in, i+1)
			writeBlock(b, c, in+"  ", root)
		}
	case unibox.BlockOrigin:
		if blk.Spec == nil {
			fmt.Fprintf(b, "%sthis terminal, as it is\n", indent)
			return
		}
		writeTask(b, *blk.Spec, indent, "here, in this terminal")
	case unibox.BlockPane:
		writeTask(b, *blk.Spec, indent, "")
	}
}

func writeTask(b *strings.Builder, s unibox.RunSpec, indent, where string) {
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
		line := r.Repo + " @ " + r.Branch.Name
		if r.Branch.Create {
			from := "the branch it is on"
			if r.Branch.From != nil {
				from = *r.Branch.From
			} else if r.Source == unibox.SourceClone {
				from = "the forge's default"
			}
			line += " · new from " + from
		}
		line += " · " + map[string]string{unibox.SourceClone: "cloned", unibox.SourceMount: "mounted"}[r.Source]
		fmt.Fprintf(b, "%s%s\n", in, line)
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
