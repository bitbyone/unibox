package unibox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tobola/unibox/internal/unibox/api"
)

// An orchestrator is an agent in a sandbox that plans the person's work as
// tasks of their own; unibox starts each once the person approves. It
// reaches unibox through a socket of the host mounted into its task, which
// answers two things alone: what there is to choose from, and a plan to
// put to the person. Nothing it sends is run: unibox makes each task's
// command itself from the plan's names, which it checks against what the
// person has.

// Catalog is what an orchestrator chooses from: what the person sees in
// unibox.
type Catalog struct {
	Context struct {
		Env     string `json:"env,omitempty"`
		Sandbox string `json:"sandbox,omitempty"`
		// Task is the task asked from, whose repositories "these" are.
		Task string `json:"task,omitempty"`
		// Here is where the person asks from: the checkout of their
		// directory, its branch and origin - "this project", "this
		// branch", "here".
		Here *Place `json:"here,omitempty"`
	} `json:"context"`
	Envs  []CatalogEnv  `json:"envs"`
	Tasks []CatalogTask `json:"tasks"`
	// Checkouts are the person's checkouts on their machine any task has
	// held: mounted, as they are, a task of any env may hold one.
	Checkouts []string `json:"checkouts,omitempty"`
	// Branches are the branch each checkout - of Checkouts, Here and the
	// envs' repos' paths - is on now, which a branch made from a mounted
	// checkout starts from.
	Branches map[string]string `json:"branches,omitempty"`
}

// CatalogEnv is an env, the sandbox its tasks go to and the others it
// has, and the repositories its tasks can take: by name from its index,
// or by source from those its tasks held lately.
type CatalogEnv struct {
	Name string `json:"name"`
	// Sandbox is the one a task goes to unless it names another of
	// Sandboxes, every one the env has: the context's, when it is this
	// env's, else the env's own.
	Sandbox   string           `json:"sandbox"`
	Sandboxes []CatalogSandbox `json:"sandboxes,omitempty"`
	// Agent is the agent a task runs unless it names another of Agents,
	// those Sandbox has.
	Agent  string                 `json:"agent,omitempty"`
	Agents []string               `json:"agents,omitempty"`
	Repos  map[string]CatalogRepo `json:"repos"`
	Recent []CatalogRecent        `json:"recent,omitempty"`
	// Ports are the ports the env names, and of Sandbox running, which
	// are published now and where.
	Ports []CatalogPort `json:"ports,omitempty"`
}

// CatalogSandbox is a sandbox of an env: its agents, and the env's ports
// published in it now, by name, at their addresses.
type CatalogSandbox struct {
	Name   string              `json:"name"`
	Agent  string              `json:"agent,omitempty"`
	Agents []string            `json:"agents,omitempty"`
	On     map[string][]string `json:"on,omitempty"`
}

// Has says whether sandbox is one of the env's.
func (e CatalogEnv) Has(sandbox string) bool {
	return sandbox == e.Sandbox || slices.ContainsFunc(e.Sandboxes, func(s CatalogSandbox) bool { return s.Name == sandbox })
}

// AgentsOf are the agents of one of the env's sandboxes, "" its own.
func (e CatalogEnv) AgentsOf(sandbox string) []string {
	if sandbox == "" || sandbox == e.Sandbox {
		return e.Agents
	}
	if i := slices.IndexFunc(e.Sandboxes, func(s CatalogSandbox) bool { return s.Name == sandbox }); i >= 0 {
		return e.Sandboxes[i].Agents
	}
	return nil
}

// CatalogPort is a port an env names: its mapping, whether it is on at
// each start, whose it is - the team's or the person's - and, its sandbox
// running, whether it is published now and at which addresses.
type CatalogPort struct {
	Name        string   `json:"name"`
	Port        string   `json:"port"`
	Default     bool     `json:"default"`
	From        string   `json:"from"`
	Description string   `json:"description,omitempty"`
	On          bool     `json:"on"`
	URLs        []string `json:"urls,omitempty"`
}

type CatalogRepo struct {
	URL string `json:"url"`
	// Path is the person's checkout of it, which a task may mount; with
	// none, a task clones it.
	Path        string `json:"path,omitempty"`
	Description string `json:"description,omitempty"`
	// Always is a repository every task of the env takes anyway.
	Always bool `json:"always,omitempty"`
}

type CatalogRecent struct {
	Source string `json:"source"`
}

// CatalogTask is a task there is already, whose name is taken, with its
// repositories by the source a plan names them by.
type CatalogTask struct {
	Name    string            `json:"name"`
	Sandbox string            `json:"sandbox"`
	Env     string            `json:"env"`
	Repos   []CatalogTaskRepo `json:"repos,omitempty"`
	// Here says the task holds the context's here: its checkout, on its
	// branch - a task to resume for "this project".
	Here bool `json:"here,omitempty"`
	// Agent is the agent it last ran, Created when it was made, Active
	// that a session of it runs now.
	Agent   string    `json:"agent,omitempty"`
	Created time.Time `json:"created,omitzero"`
	Active  bool      `json:"active,omitempty"`
}

type CatalogTaskRepo struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Branch string `json:"branch,omitempty"`
	// Mounted is the person's checkout, which stays on Branch while the
	// task has it.
	Mounted bool `json:"mounted,omitempty"`
}

// Catalog gathers what the person's envs, sandboxes and tasks are, asked
// in an env and sandbox, and from a task or "".
func (m *Manager) Catalog(contextEnv, contextSandbox, task string) (Catalog, error) {
	return m.CatalogAt(contextEnv, contextSandbox, task, Place{})
}

// CatalogAt is Catalog asked from a place of the host, whose tasks are
// marked.
func (m *Manager) CatalogAt(contextEnv, contextSandbox, task string, here Place) (Catalog, error) {
	var c Catalog
	c.Context.Env, c.Context.Sandbox, c.Context.Task = contextEnv, contextSandbox, task
	if here.Dir != "" {
		c.Context.Here = &here
	}
	state, err := m.Paths.ReadState()
	if err != nil {
		return c, err
	}
	agents := func(b api.Sandbox) []string {
		list := slices.Sorted(maps.Keys(b.Agents))
		if b.Agent != "" && !slices.Contains(list, b.Agent) {
			list = append(list, b.Agent)
		}
		return list
	}
	for _, name := range slices.Sorted(maps.Keys(m.Config.Envs)) {
		env, err := m.Config.LoadEnv(name)
		if err != nil {
			continue
		}
		var boxes []string
		for _, box := range sortedKeys(state.Sandboxes) {
			if state.Sandboxes[box].Env == name {
				boxes = append(boxes, box)
			}
		}
		// A task goes where the context is, in its env; else to the
		// sandbox named as the env names it, or made under another name,
		// the env's only one.
		e := CatalogEnv{Name: name, Sandbox: env.SandboxName(), Repos: map[string]CatalogRepo{}}
		_, made := state.Sandboxes[e.Sandbox]
		switch {
		case contextSandbox != "" && slices.Contains(boxes, contextSandbox):
			e.Sandbox = contextSandbox
		case !made && len(boxes) == 1:
			e.Sandbox = boxes[0]
		}
		b := state.Sandboxes[e.Sandbox]
		e.Agent, e.Agents = b.Agent, agents(b)
		e.Ports = m.catalogPorts(env, e.Sandbox)
		for _, box := range boxes {
			cs := CatalogSandbox{Name: box, Agent: state.Sandboxes[box].Agent, Agents: agents(state.Sandboxes[box])}
			ports := e.Ports
			if box != e.Sandbox {
				ports = m.catalogPorts(env, box)
			}
			for _, p := range ports {
				if p.On {
					if cs.On == nil {
						cs.On = map[string][]string{}
					}
					cs.On[p.Name] = p.URLs
				}
			}
			e.Sandboxes = append(e.Sandboxes, cs)
		}
		for repo, r := range env.Repos {
			e.Repos[repo] = CatalogRepo{URL: r.URL, Path: r.LocalPath(), Description: r.Description, Always: r.Default == "always"}
		}
		recent, _ := m.Paths.RecentRepos(name)
		for _, r := range recent {
			e.Recent = append(e.Recent, CatalogRecent{Source: r.Source()})
			if r.Path != "" && !slices.Contains(c.Checkouts, r.Path) {
				c.Checkouts = append(c.Checkouts, r.Path)
			}
		}
		c.Envs = append(c.Envs, e)
	}
	c.Tasks = []CatalogTask{}
	for _, b := range state.Sandboxes {
		for _, t := range b.Tasks {
			ct := CatalogTask{Name: t.Name(), Sandbox: b.Name, Env: b.Env, Agent: t.Agent, Created: t.Created, Here: here.Holds(t)}
			for _, r := range b.Runs {
				if r.Task == t.ID && m.runActive(r) {
					ct.Active = true
				}
			}
			for _, r := range t.Repositories {
				ct.Repos = append(ct.Repos, CatalogTaskRepo{Name: r.Name, Source: cmpOr(r.HostPath, r.URL), Branch: r.Branch, Mounted: r.Mounted})
			}
			c.Tasks = append(c.Tasks, ct)
		}
	}
	slices.SortFunc(c.Tasks, func(a, b CatalogTask) int { return strings.Compare(a.Name, b.Name) })
	c.Branches = map[string]string{}
	paths := slices.Clone(c.Checkouts)
	for _, e := range c.Envs {
		for _, r := range e.Repos {
			if r.Path != "" {
				paths = append(paths, r.Path)
			}
		}
	}
	for _, p := range paths {
		if _, ok := c.Branches[p]; ok {
			continue
		}
		if dir, err := ExpandPath(p); err == nil && isDir(dir) {
			if b, err := git(context.Background(), dir, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil && b != "" {
				c.Branches[p] = b
			}
		}
	}
	return c, nil
}

var plannedName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// CheckPlan refuses a plan whose tree or tasks say what no task is, or
// whose tasks name what the catalog does not have, or a task name that is
// taken.
func (c Catalog) CheckPlan(p *Plan) error {
	if err := p.CheckTree(); err != nil {
		return err
	}
	taken := map[string]bool{}
	there := map[string]CatalogTask{}
	for _, t := range c.Tasks {
		taken[t.Name] = true
		there[t.Name] = t
	}
	resumed := map[string]bool{}
	// The plan's own tasks share a checkout as tasks there are do.
	c.Tasks = slices.Clone(c.Tasks)
	var refused error
	p.eachSpec(func(s *RunSpec) {
		if refused == nil {
			refused = c.checkSpec(*s, taken, there, resumed)
		}
	})
	if refused != nil {
		return refused
	}
	if err := c.CheckSteps(p.Steps); err != nil {
		return err
	}
	return c.CheckPlannedRepos(*p)
}

// catalogPorts are an env's ports as the catalog says them: of its
// sandbox, when it runs, which are published now.
func (m *Manager) catalogPorts(env Env, sandbox string) []CatalogPort {
	out := []CatalogPort{}
	now := map[string]PortState{}
	if s, err := m.Paths.ReadState(); err == nil {
		if _, ok := s.Sandboxes[sandbox]; ok {
			if states, running, err := m.SandboxPorts(context.Background(), sandbox); err == nil && running {
				for _, st := range states {
					now[st.Name] = st
				}
			}
		}
	}
	for _, name := range sortedKeys(env.Ports) {
		p := env.Ports[name]
		from := "team"
		if IsYours(p.From) {
			from = "yours"
		}
		cp := CatalogPort{Name: name, Port: p.Spec, Default: p.Default, From: from, Description: p.Description}
		if st, ok := now[name]; ok && st.On {
			cp.On, cp.URLs = true, st.URLs()
		}
		out = append(out, cp)
	}
	return out
}

// CheckSteps refuses steps, in order, that index a name or an address
// the env has, or for an env there is not, and that describe a repository
// neither the env's index nor an earlier step has, or by an agent its
// sandbox lacks.
func (c Catalog) CheckSteps(steps []Step) error {
	env := func(name string) (CatalogEnv, bool) {
		i := slices.IndexFunc(c.Envs, func(e CatalogEnv) bool { return e.Name == name })
		if i < 0 {
			return CatalogEnv{}, false
		}
		return c.Envs[i], true
	}
	indexed := map[string]bool{}
	// named are the ports an earlier step names, env/name.
	named := map[string]bool{}
	for i, st := range steps {
		at := fmt.Sprintf("steps[%d]", i)
		if step := st.Index; step != nil {
			e, ok := env(step.Env)
			if !ok {
				return fmt.Errorf("%s: there is no env %q", at, step.Env)
			}
			if _, ok := e.Repos[step.Name]; ok {
				return fmt.Errorf("%s: env %s has a repository %s already; resolve the address, and index it only where the env lacks it, by a name it has not", at, e.Name, step.Name)
			}
			for name, r := range e.Repos {
				if sameAddress(r.URL, step.URL) {
					return fmt.Errorf("%s: env %s has %s as %s already; use it by that name", at, e.Name, step.URL, name)
				}
			}
			indexed[step.Env+"/"+step.Name] = true
			continue
		}
		if pt := st.Port; pt != nil {
			if pt.Scope != "global" {
				e, ok := env(deref(pt.Env))
				if !ok {
					return fmt.Errorf("%s: there is no env %q", at, deref(pt.Env))
				}
				if i := slices.IndexFunc(e.Ports, func(p CatalogPort) bool { return p.Name == pt.Name }); i >= 0 {
					if spec, err := ParsePortSpec(e.Ports[i].Port); err != nil || spec.SandboxPort != pt.Port {
						return fmt.Errorf("%s: env %s names port %s as %s already; name yours otherwise", at, e.Name, pt.Name, e.Ports[i].Port)
					}
				}
				named[e.Name+"/"+pt.Name] = true
				continue
			}
			for _, e := range c.Envs {
				if slices.ContainsFunc(e.Ports, func(p CatalogPort) bool { return p.Name == pt.Name }) {
					return fmt.Errorf("%s: env %s names a port %s already; a port of every env takes a name none has", at, e.Name, pt.Name)
				}
				named[e.Name+"/"+pt.Name] = true
			}
			continue
		}
		if pr := st.PortRemove; pr != nil {
			for _, e := range c.Envs {
				if pr.Scope != "global" && e.Name != deref(pr.Env) {
					continue
				}
				i := slices.IndexFunc(e.Ports, func(p CatalogPort) bool { return p.Name == pr.Name })
				switch {
				case i < 0 && pr.Scope != "global":
					return fmt.Errorf("%s: env %s names no port %s", at, e.Name, pr.Name)
				case i >= 0 && e.Ports[i].From != "yours":
					return fmt.Errorf("%s: port %s is the team's, not the person's to forget; a port of yours with default off keeps it unpublished", at, pr.Name)
				}
			}
			continue
		}
		if fw := st.Forward; fw != nil {
			i := slices.IndexFunc(c.Envs, func(e CatalogEnv) bool { return e.Has(fw.Sandbox) })
			if i < 0 {
				return fmt.Errorf("%s: there is no sandbox %s; the catalog's envs' sandboxes are the ones there are", at, fw.Sandbox)
			}
			e := c.Envs[i]
			ports := map[string]Port{}
			for _, p := range e.Ports {
				ports[p.Name] = Port{Spec: p.Port}
			}
			for ref, on := range forwardRefs(*fw) {
				name, _, _ := strings.Cut(ref, "=")
				if named[e.Name+"/"+name] {
					continue
				}
				if _, ok := ForwardSwitch(ports, ref, on); !ok {
					return fmt.Errorf("%s: env %s names no port %s; it is added first, by a step naming it (%s), which the person approves", at, e.Name, ref, PortSpecKind)
				}
			}
			continue
		}
		if rm := st.Remove; rm != nil {
			i := slices.IndexFunc(c.Tasks, func(t CatalogTask) bool { return t.Name == rm.Task })
			if i < 0 {
				return fmt.Errorf("%s: there is no task %s to remove from; the catalog's tasks are the ones there are", at, rm.Task)
			}
			task := c.Tasks[i]
			for _, r := range rm.Repos {
				if !slices.ContainsFunc(task.Repos, func(h CatalogTaskRepo) bool { return h.Name == r }) {
					return fmt.Errorf("%s: task %s holds no repository %s; its repositories are named as the catalog's task has them", at, task.Name, r)
				}
			}
			if len(rm.Repos) >= len(task.Repos) {
				return fmt.Errorf("%s: that is every repository of task %s; a task holds one at least - remove the task instead", at, task.Name)
			}
			continue
		}
		if add := st.Add; add != nil {
			i := slices.IndexFunc(c.Tasks, func(t CatalogTask) bool { return t.Name == add.Task })
			if i < 0 {
				return fmt.Errorf("%s: there is no task %s to add to; the catalog's tasks are the ones there are", at, add.Task)
			}
			task := c.Tasks[i]
			e, ok := env(task.Env)
			if !ok {
				return fmt.Errorf("%s: task %s's env %s is gone", at, task.Name, task.Env)
			}
			for _, r := range add.Repos {
				if slices.ContainsFunc(task.Repos, func(h CatalogTaskRepo) bool { return h.Name == r.Repo || h.Source == r.Repo }) {
					return fmt.Errorf("%s: task %s holds %s already", at, task.Name, r.Repo)
				}
				_, inIndex := e.Repos[r.Repo]
				recent := slices.ContainsFunc(e.Recent, func(rec CatalogRecent) bool { return rec.Source == r.Repo })
				checkout := r.Source == SourceMount && slices.Contains(c.Checkouts, r.Repo)
				if indexed[e.Name+"/"+r.Repo] {
					if r.Source == SourceMount {
						return fmt.Errorf("%s: %s is indexed by its address, which is cloned; its source is clone", at, r.Repo)
					}
					continue
				}
				if !inIndex && !recent && !checkout {
					return fmt.Errorf("%s: env %s has no repository %q; index it first, in an earlier step or at once", at, e.Name, r.Repo)
				}
				if r.Source == SourceMount && inIndex && e.Repos[r.Repo].Path == "" {
					return fmt.Errorf("%s: %s is no checkout on this machine, only the forge's; its source is clone", at, r.Repo)
				}
				if r.Source == SourceMount {
					if err := c.sharedCheckout(task.Name, r); err != nil {
						return err
					}
				}
			}
			continue
		}
		d := st.Describe
		e, ok := env(d.Env)
		if !ok {
			return fmt.Errorf("%s: there is no env %q", at, d.Env)
		}
		for _, r := range d.Repos {
			if _, ok := e.Repos[r]; !ok && !indexed[d.Env+"/"+r] {
				return fmt.Errorf("%s: env %s has no repository %s, nor does an earlier step index it", at, e.Name, r)
			}
		}
		if d.Agent != nil && len(e.Agents) > 0 && !slices.Contains(e.Agents, *d.Agent) {
			return fmt.Errorf("%s: env %s's sandbox has no agent %s; its agents are %s", at, e.Name, *d.Agent, strings.Join(e.Agents, ", "))
		}
	}
	return nil
}

// CheckSpec refuses a task's spec that names what the catalog does not
// have; a plan's says only what the catalog has, a person's any
// repository unibox run takes.
func (c Catalog) CheckSpec(s RunSpec) error {
	taken := map[string]bool{}
	there := map[string]CatalogTask{}
	for _, t := range c.Tasks {
		taken[t.Name] = true
		there[t.Name] = t
	}
	return c.checkSpec(s, taken, there, map[string]bool{})
}

func (c *Catalog) checkSpec(s RunSpec, taken map[string]bool, there map[string]CatalogTask, resumed map[string]bool) error {
	name := s.TaskName()
	label := "task " + cmpOr(name, "(named by unibox)")
	envAt := slices.IndexFunc(c.Envs, func(e CatalogEnv) bool { return e.Name == s.Env })
	if envAt < 0 {
		return fmt.Errorf("%s: there is no env %q; the catalog's envs are the ones to choose from", label, s.Env)
	}
	env := c.Envs[envAt]
	if s.Sandbox != nil && !env.Has(*s.Sandbox) {
		return fmt.Errorf("%s: sandbox %s is not env %s's; its sandboxes are in the catalog's env", label, *s.Sandbox, env.Name)
	}
	if have := env.AgentsOf(deref(s.Sandbox)); s.Agent != nil && len(have) > 0 && !slices.Contains(have, *s.Agent) {
		return fmt.Errorf("%s: sandbox %s has no agent %s; its agents are %s", label, cmpOr(deref(s.Sandbox), env.Sandbox), *s.Agent, strings.Join(have, ", "))
	}
	if s.Resume {
		have, ok := there[name]
		switch {
		case !ok:
			return fmt.Errorf("%s: there is no such task to resume; the catalog's tasks are the ones there are", label)
		case resumed[name]:
			return fmt.Errorf("%s: resumed twice in one plan", label)
		case have.Env != s.Env:
			return fmt.Errorf("%s: the task is env %s's, not %s's", label, have.Env, s.Env)
		}
		resumed[name] = true
		return nil
	}
	if name != "" {
		if taken[name] {
			return fmt.Errorf("%s: the name is taken; choose another", label)
		}
		taken[name] = true
	}
	planned := CatalogTask{Name: name, Env: s.Env}
	for _, r := range s.Repos {
		if r.Source == SourceMount {
			if err := c.sharedCheckout(name, r); err != nil {
				return err
			}
			planned.Repos = append(planned.Repos, CatalogTaskRepo{Name: r.Repo, Source: c.mountedSource(env, r.Repo), Branch: r.Branch.Name, Mounted: true})
		}
	}
	c.Tasks = append(c.Tasks, planned)
	return nil
}

// CheckPlannedRepos refuses a plan's task holding a repository the
// catalog lacks: an env's repository by name or recent source, or a
// checkout of the person's, which is mounted, or cloned from its origin.
func (c Catalog) CheckPlannedRepos(p Plan) error {
	for _, s := range p.Specs() {
		i := slices.IndexFunc(c.Envs, func(e CatalogEnv) bool { return e.Name == s.Env })
		if i < 0 || s.Resume {
			continue
		}
		env := c.Envs[i]
		for _, r := range s.Repos {
			indexed, ok := env.Repos[r.Repo]
			recent := slices.ContainsFunc(env.Recent, func(rec CatalogRecent) bool { return rec.Source == r.Repo })
			// A checkout of the person's is mounted as it is, in any env;
			// cloned, it is the forge's, which another env may not reach.
			checkout := r.Source == SourceMount && slices.Contains(c.Checkouts, r.Repo)
			if p.Indexes(s.Env, r.Repo) {
				if r.Source == SourceMount {
					return fmt.Errorf("task %s: %s is indexed by its address, which is cloned; its source is clone", s.TaskName(), r.Repo)
				}
				continue
			}
			if !ok && !recent && !checkout {
				return fmt.Errorf("task %s: env %s has no repository %q; choose one of its repos by name, a recent one by source, or one of the checkouts", s.TaskName(), env.Name, r.Repo)
			}
			if r.Source == SourceMount && ok && indexed.Path == "" {
				return fmt.Errorf("task %s: %s is no checkout on this machine, only the forge's; its source is clone", s.TaskName(), r.Repo)
			}
			if r.Source == SourceMount && !ok && !checkout && !strings.HasPrefix(r.Repo, "/") && !strings.HasPrefix(r.Repo, "~") {
				return fmt.Errorf("task %s: %s is an address, which is cloned; its source is clone", s.TaskName(), r.Repo)
			}
		}
	}
	return nil
}

// mountedSource is the checkout a repository mounted is, as the catalog's
// tasks name theirs.
func (c Catalog) mountedSource(env CatalogEnv, repo string) string {
	if r, ok := env.Repos[repo]; ok && r.Path != "" {
		return r.Path
	}
	return repo
}

// sharedCheckout refuses a planned task that would switch the person's
// checkout another task mounts to another branch, changing its files
// under it; on the same branch, two tasks share it well.
func (c Catalog) sharedCheckout(task string, r SpecRepo) error {
	sources := []string{r.Repo}
	for _, e := range c.Envs {
		if ir, ok := e.Repos[r.Repo]; ok && ir.Path != "" {
			sources = append(sources, ir.Path)
		}
	}
	for _, other := range c.Tasks {
		for _, o := range other.Repos {
			if o.Mounted && slices.Contains(sources, o.Source) && o.Branch != r.Branch.Name {
				return fmt.Errorf("task %s: %s is mounted by task %s on branch %s, which branch %s would change under it; clone it, or take branch %s", cmpOr(task, "(named by unibox)"), r.Repo, other.Name, o.Branch, r.Branch.Name, o.Branch)
			}
		}
	}
	return nil
}

// Launcher opens terminals on the person's screen, as a plan lays them
// out, and a dialog over the asking session to approve a plan in.
type Launcher interface {
	Name() string
	// Open opens the nodes' terminals, as opening says, and says of each
	// pane, in order, whether it could.
	Open(ctx context.Context, opening Opening, nodes []Node) []error
	// Dialog starts a command over the asking session, to ask there.
	Dialog(ctx context.Context, command []string) error
	// Here is the terminal unibox runs in, as Opening.Terminal names it.
	Here() string
}

// Opening is where a plan's terminals open from. Dir is where each
// starts; Terminal is origin, the terminal the plan was asked in, as the
// launcher's Here said it there - "" for the one unibox runs in; Busy says
// origin runs a task of the plan, which keeps the person's eyes there.
type Opening struct {
	Dir, Terminal string
	Busy          bool
}

// Node is a block of a plan as a launcher opens it: a pane's Terminal is
// the command it runs; origin has none, being there.
type Node struct {
	Type, Name, Title, Direction string
	Sizes                        []int
	Terminal                     *Terminal
	Children                     []Node
}

// Terminal is a command to start in a terminal of its own, and its name.
type Terminal struct {
	Title   string
	Command []string
}

// Broker answers a session's socket while the session lasts: what there
// is to choose from, and a plan to put to the person, which waits in the
// host's plan files until they decide it in a dialog or with unibox plan.
type Broker struct {
	Paths Paths
	// Catalog is read afresh for each question, as tasks come and go.
	Catalog func() (Catalog, error)
	// Launcher asks the person in a dialog over the session, or nil when
	// unibox cannot open one: the plan then waits for unibox plan.
	Launcher Launcher
	// Unibox is this program, which the dialog runs.
	Unibox string
	// From is the task the session works in, and Sandbox its sandbox.
	From, Sandbox string
	// Check, when there is one, refuses a plan whose task would be refused
	// once started, before the person is asked.
	Check func(ctx context.Context, p Plan) error
	// Validate, when there is one, checks a spec as unibox validate does,
	// for an agent to check its plan before putting it.
	Validate func(ctx context.Context, data []byte) (SpecValidation, error)
	// Resolve, when there is one, says what unibox knows of a repository
	// by its address: indexed, recent, reachable. Index names one in the
	// person's index for the env, for a task to hold it by its name.
	Resolve func(ctx context.Context, source string) (Resolution, error)
	Index   func(ctx context.Context, r IndexRequest) (Indexed, error)
	// Unasked does a plan that asks the person nothing - switching ports
	// the env names - as soon as it is put, saying what became of it.
	Unasked func(ctx context.Context, p Plan) ([]string, error)
	// Planning is a socket of an agent planning for unibox do, which
	// answers with its plan rather than putting it, and whose origin is
	// the person's terminal, not its own.
	Planning bool

	dir string
	srv *http.Server
	mu  sync.Mutex
	// put are the plans this session put.
	put []string
}

// PutPlan is the answer to a plan put: the plan, waiting, and how the
// person is asked - in a dialog over the session, or waiting for them to
// run unibox plan, which Note tells the agent to say.
type PutPlan struct {
	Plan
	Asked string `json:"asked"`
	Note  string `json:"note,omitempty"`
}

// GuestSocket is the socket's name in the directory mounted into the
// session's task.
const GuestSocket = "unibox.sock"

// SocketDir is where a task's socket is in the sandbox: its directory's
// .unibox.
func SocketDir(t api.Task) string { return path.Join(t.Directory, ".unibox") }

// Start listens on the socket, in a directory of its own to mount, which
// it says.
func (br *Broker) Start() (string, error) {
	// The temporary directory's path is short enough for a socket's.
	dir, err := os.MkdirTemp("", "unibox-")
	if err != nil {
		return "", err
	}
	br.dir = dir
	name := filepath.Join(dir, GuestSocket)
	l, err := net.Listen("unix", name)
	if err != nil {
		br.Close()
		return "", fmt.Errorf("cannot listen on %s: %w", name, err)
	}
	br.srv = &http.Server{Handler: br.mux(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = br.srv.Serve(l) }()
	return dir, nil
}

// Close stops answering and removes the socket. A plan the session put
// that still waits is rejected: nobody is left to hear the decision.
func (br *Broker) Close() {
	br.mu.Lock()
	put := br.put
	br.put = nil
	br.mu.Unlock()
	for _, id := range put {
		if sp, err := br.Paths.LoadPlan(id); err == nil && sp.Status == "pending" {
			_ = br.Paths.DecidePlan(id, "rejected", []string{"the session that put it ended before it was decided"})
		}
	}
	if br.srv != nil {
		_ = br.srv.Close()
	}
	if br.dir != "" {
		_ = os.RemoveAll(br.dir)
	}
	br.srv, br.dir = nil, ""
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	_ = e.Encode(v)
}

func refuse(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

// maxPlanBytes bounds what an agent may send.
const maxPlanBytes = 256 << 10

func (br *Broker) mux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /catalog", func(w http.ResponseWriter, r *http.Request) {
		c, err := br.Catalog()
		if err != nil {
			refuse(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, c)
	})
	mux.HandleFunc("POST /plans", func(w http.ResponseWriter, r *http.Request) {
		if br.Planning {
			refuse(w, http.StatusForbidden, fmt.Errorf("you answer with the plan, and unibox puts it to the person; check it with POST /validate"))
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPlanBytes))
		if err != nil {
			refuse(w, http.StatusBadRequest, err)
			return
		}
		p, err := ReadPlan(body)
		if err != nil {
			refuse(w, http.StatusUnprocessableEntity, err)
			return
		}
		// Origin is this session's terminal, where its agent runs.
		if p.InPlace() != nil {
			refuse(w, http.StatusUnprocessableEntity, errOriginBusy)
			return
		}
		c, err := br.Catalog()
		if err != nil {
			refuse(w, http.StatusInternalServerError, err)
			return
		}
		if err := c.CheckPlan(&p); err != nil {
			refuse(w, http.StatusUnprocessableEntity, err)
			return
		}
		if br.Check != nil {
			if err := br.Check(r.Context(), p); err != nil {
				refuse(w, http.StatusUnprocessableEntity, err)
				return
			}
		}
		p.ID, p.Status, p.Results = newPlanID(), "pending", nil
		if p.Unasked() && len(p.Concerns) == 0 && br.Unasked != nil {
			results, err := br.Unasked(r.Context(), p)
			if err != nil {
				refuse(w, http.StatusUnprocessableEntity, err)
				return
			}
			p.Status, p.Results = "approved", results
			done := StoredPlan{Plan: p, From: br.From, Sandbox: br.Sandbox, Created: time.Now()}
			if err := br.Paths.SavePlan(done); err != nil {
				refuse(w, http.StatusInternalServerError, err)
				return
			}
			writeJSON(w, http.StatusOK, PutPlan{Plan: p, Asked: "none"})
			return
		}
		asked := StoredPlan{Plan: p, From: br.From, Sandbox: br.Sandbox, Created: time.Now()}
		if br.Launcher != nil {
			asked.Terminal = br.Launcher.Here()
		}
		if err := br.Paths.SavePlan(asked); err != nil {
			refuse(w, http.StatusInternalServerError, err)
			return
		}
		br.mu.Lock()
		br.put = append(br.put, p.ID)
		br.mu.Unlock()
		// Not asked in a dialog, the plan waits for unibox plan, which
		// every list tells of, and the agent tells the person.
		answer := PutPlan{Plan: p, Asked: "dialog"}
		if br.Launcher == nil || br.Launcher.Dialog(context.WithoutCancel(r.Context()), []string{br.Unibox, "plan", p.ID, "--dialog"}) != nil {
			answer.Asked = "waiting"
			answer.Note = fmt.Sprintf("unibox cannot ask the person in a dialog here - it does so in Rex alone. Tell them the plan waits for them to approve it on their machine with: unibox plan %s", p.ID)
		}
		writeJSON(w, http.StatusAccepted, answer)
	})
	mux.HandleFunc("POST /validate", func(w http.ResponseWriter, r *http.Request) {
		if br.Validate == nil {
			refuse(w, http.StatusNotImplemented, fmt.Errorf("unibox checks no spec here"))
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPlanBytes))
		if err != nil {
			refuse(w, http.StatusBadRequest, err)
			return
		}
		if kind, _ := SpecKind(body); kind == PlanSpecKind && !br.Planning {
			if p, err := ReadPlan(body); err == nil && p.InPlace() != nil {
				refuse(w, http.StatusUnprocessableEntity, errOriginBusy)
				return
			}
		}
		v, err := br.Validate(r.Context(), body)
		if err != nil {
			refuse(w, http.StatusUnprocessableEntity, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
	mux.HandleFunc("POST /resolve", func(w http.ResponseWriter, r *http.Request) {
		var asked struct {
			Source  string   `json:"source"`
			Sources []string `json:"sources"`
		}
		if br.Resolve == nil {
			refuse(w, http.StatusNotImplemented, fmt.Errorf("unibox resolves no repository here"))
			return
		}
		if err := decodeBody(w, r, &asked); err != nil || (strings.TrimSpace(asked.Source) == "") == (len(asked.Sources) == 0) {
			refuse(w, http.StatusBadRequest, fmt.Errorf(`the body is {"source": "<address>"}, or {"sources": ["<address>", ...]} for several`))
			return
		}
		if asked.Source != "" {
			res, err := br.Resolve(r.Context(), asked.Source)
			if err != nil {
				refuse(w, http.StatusUnprocessableEntity, err)
				return
			}
			writeJSON(w, http.StatusOK, res)
			return
		}
		all := []Resolution{}
		for _, source := range asked.Sources {
			res, err := br.Resolve(r.Context(), source)
			if err != nil {
				res = Resolution{Source: source, Error: err.Error()}
			}
			all = append(all, res)
		}
		writeJSON(w, http.StatusOK, all)
	})
	mux.HandleFunc("POST /repos", func(w http.ResponseWriter, r *http.Request) {
		var asked IndexRequest
		if br.Index == nil {
			refuse(w, http.StatusNotImplemented, fmt.Errorf("unibox indexes no repository here"))
			return
		}
		if err := decodeBody(w, r, &asked); err != nil || strings.TrimSpace(asked.URL) == "" {
			refuse(w, http.StatusBadRequest, fmt.Errorf(`the body is {"name": "<name>" or null, "url": "<address>", "description": "<text>" or null}`))
			return
		}
		got, err := br.Index(r.Context(), asked)
		if err != nil {
			refuse(w, http.StatusUnprocessableEntity, err)
			return
		}
		writeJSON(w, http.StatusOK, got)
	})
	mux.HandleFunc("GET /plans/{id}", func(w http.ResponseWriter, r *http.Request) {
		sp, err := br.Paths.LoadPlan(r.PathValue("id"))
		// A session reads its own plans alone.
		if err != nil || sp.From != br.From {
			refuse(w, http.StatusNotFound, fmt.Errorf("there is no plan %s", r.PathValue("id")))
			return
		}
		// ?wait=SECONDS waits for the person's decision that long.
		if secs, err := strconv.Atoi(r.URL.Query().Get("wait")); err == nil && secs > 0 {
			deadline := time.After(time.Duration(min(secs, 3600)) * time.Second)
			tick := time.NewTicker(300 * time.Millisecond)
			defer tick.Stop()
		wait:
			for sp.Status == "pending" {
				select {
				case <-deadline:
					break wait
				case <-r.Context().Done():
					return
				case <-tick.C:
					if now, err := br.Paths.LoadPlan(sp.ID); err == nil {
						sp = now
					}
				}
			}
		}
		writeJSON(w, http.StatusOK, sp.Plan)
	})
	return mux
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPlanBytes))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

// Resolution is what unibox knows of a repository by its address, in an
// env: its name there when the env's index has it, whether its tasks held
// it lately, and whether the forge answers for it, with its default
// branch.
type Resolution struct {
	Source        string  `json:"source"`
	URL           string  `json:"url"`
	Indexed       *string `json:"indexed"`
	Recent        bool    `json:"recent"`
	Reachable     bool    `json:"reachable"`
	DefaultBranch *string `json:"default_branch"`
	Error         string  `json:"error,omitempty"`
}

// IndexRequest names a forge's repository in the person's index for an
// env: by Name, or one made of its address; Description says what it is.
type IndexRequest struct {
	Name        *string `json:"name"`
	URL         string  `json:"url"`
	Description *string `json:"description"`
}

// Indexed is the repository as the index names it: Added false when it
// had it already.
type Indexed struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Env   string `json:"env"`
	Added bool   `json:"added"`
}

// errOriginBusy refuses a plan put through a session's socket that runs a
// task in origin, the session's own terminal.
var errOriginBusy = fmt.Errorf("origin is the terminal of the session asking, where you run: its spec is null, and the tasks open beside it")

func newPlanID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// UnixClient is an HTTP client of a unix socket, whose URLs name any host.
func UnixClient(socket string) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socket)
	}}}
}

// OrchestratorInstructions are what the orchestrator's AGENTS.md tells
// it, of the socket its session has in $UNIBOX_SOCKET.
const OrchestratorInstructions = `## You orchestrate

The person tells you what they need done. You do not do the work here:
you plan it as tasks - each an agent in a sandbox with the repositories
it needs, in a terminal of its own, started on a prompt you write - and
put the plan to the person, who approves it in a dialog over this
terminal or with unibox plan. unibox then opens each task as the plan
lays them out.

Plan with the person in the conversation; when they agree, put the plan
to unibox as your own instructions on starting other tasks say.
`

// TaskSpawnInstructions are what every task's agent is told, in its own
// instructions, of starting other tasks through its socket.
const TaskSpawnInstructions = `## Starting other unibox tasks

When the person asks you to start another task - an agent in a sandbox,
with repositories and branches, in a terminal of its own - put a plan to
unibox at the socket in $UNIBOX_SOCKET, if it is set; never start one
unasked. The person approves or rejects it, and unibox opens the tasks;
you go on with your work here meanwhile.

- What there is to choose from - envs, their repositories, the tasks
  there are, and in context.task this one, with its repositories by the
  source a plan names them by:

      curl -s --unix-socket "$UNIBOX_SOCKET" http://unibox/catalog

- What unibox knows of a repository by its address - indexed by which
  name, held lately, and whether the forge answers for it, with its
  default branch; {"sources": [...]} asks of several at once, answered
  in a list:

      curl -s --unix-socket "$UNIBOX_SOCKET" -H 'Content-Type: application/json' -d '{"source": "https://forge.example.com/team/repo.git"}' http://unibox/resolve

- Index a forge's repository in the person's index for the env, taken by
  no new task unless planned; the answer says its name:

      curl -s --unix-socket "$UNIBOX_SOCKET" -H 'Content-Type: application/json' -d '{"name": "repo", "url": "https://forge.example.com/team/repo.git", "description": null}' http://unibox/repos

- Check a plan - or a spec of a task, an index or a describe - as unibox
  would before doing it,
  putting nothing to the person: against the catalog, the forge's
  branches and the person's checkouts. 200 says whether each task is
  ready and what it needs; 422, what does not hold:

      curl -s --unix-socket "$UNIBOX_SOCKET" -H 'Content-Type: application/json' -d @plan.json http://unibox/validate

- Put the plan; the answer has its id, or 422 and what does not hold.
  Its asked says how the person is asked: "dialog", in a dialog over
  your terminal; "waiting", where none can be shown - its note says
  what to tell them: that the plan waits for them to approve it on their
  machine with unibox plan ID; or "none", for a plan that only switches
  ports, done already: its results say where each port is now.

      curl -s --unix-socket "$UNIBOX_SOCKET" -H 'Content-Type: application/json' -d @plan.json http://unibox/plans

- Wait up to two minutes for the decision, approved with what was
  done, or rejected; ask the person what to change when rejected. Still
  pending after: tell the person it waits for them - in the dialog, or
  with unibox plan ID - and wait again. A plan put that still waits
  when your session ends is rejected.

      curl -s --unix-socket "$UNIBOX_SOCKET" 'http://unibox/plans/ID?wait=120'

` + TaskPlanFormat

// PlanSocket is what the agent planning for unibox do is told of the
// socket it has while it plans.
const PlanSocket = `
unibox answers you at the socket in $UNIBOX_SOCKET while you plan:

- The catalog, as above, read afresh:

      curl -s --unix-socket "$UNIBOX_SOCKET" http://unibox/catalog

- What unibox knows of a repository by its address - indexed by which
  name, held lately, and whether the forge answers for it, with its
  default branch; {"sources": [...]} asks of several at once, answered
  in a list:

      curl -s --unix-socket "$UNIBOX_SOCKET" -H 'Content-Type: application/json' -d '{"source": "https://forge.example.com/team/repo.git"}' http://unibox/resolve

- Check your plan before you answer - written to a file, say
  /tmp/plan.json - as unibox will check it: against the catalog, the
  forge's branches and the person's checkouts. 200 says of each task
  whether it is ready and what it needs; 422 says what does not hold.
  Fix what it says, or say it in concerns, then answer with the plan:

      curl -s --unix-socket "$UNIBOX_SOCKET" -H 'Content-Type: application/json' -d @/tmp/plan.json http://unibox/validate

It indexes nothing and takes no plan to put to the person: what to index
is a step of the plan, and you answer with the plan, which unibox puts
to them.
`

// PlanFormat is how the agent planning for unibox do writes a plan, and
// TaskPlanFormat how a task's agent does: one contract, told each as it
// stands - the one for the person's terminal, origin, which a task may
// run in; the other from its own, which none does.
const (
	PlanFormat     = planWords + doWords + doCheck + planContract + doWhere + planWhere + doResume + doExamples
	TaskPlanFormat = planWords + taskWords + taskCheck + planContract + taskWhere + planWhere + taskResume + taskExamples
)

const planWords = `What the words mean

- A task is unibox's unit of work: a directory in a sandbox, with the
  repositories it holds, and its agent working there, in a terminal of
  its own. A task's name is unique across all sandboxes.
- A repository a task holds is cloned from the forge into the sandbox -
  the default - or mounted: the person's own checkout on their machine,
  which the agent works on as it is, on one branch at a time. Mount only
  when the person asks for their checkout - "mounted", "my local copy",
  "as it is here" - or for work they follow on disk.
- The agent is a task's coding agent - claude, codex, copilot or
  opencode - one of the agents the env's sandbox has. Its prompt is its
  first message: the work it does as soon as it starts, with nobody
  there to explain more.
- An env is the person's sandbox definition; the env's sandbox runs its
  tasks. Tasks go to the person's current env (the catalog's context)
  unless they name another - by its name or a part of it, "my2n" for
  my2n-dev. Never move a task to another env for its repositories.
- The catalog's tasks are the tasks there are. One can be resumed: its
  agent run again on what it holds, going on with its last conversation.
- A session is a terminal session, and nothing else here: it holds tabs
  (also called windows); a tab holds one terminal, or several split
  beside each other (panes, splits).
`

const doWords = `- Here (the context's here) is where the person asks from: the checkout
  of their directory, its branch and origin. "This project", "this
  repository", "this branch" in what is to be worked on mean it. A task
  with here true holds here's checkout on its branch.
- Origin is the terminal the person asked in, which a task of the plan
  may run in.
- A repository the person names by its address - a forge's URL - you
  ask unibox of, at the socket: POST /resolve says whether the env's
  index has it and by which name, and whether the forge answers for it.
  Indexed, plan it by that name. Not indexed and reachable, plan a step
  that indexes it, and plan it by that name. Index nothing the person
  did not ask for, and no directory.
- A plan need not open tasks: it may be steps alone.

`

const taskWords = `- This task - $UNIBOX_TASK, the catalog's context.task, one of its
  tasks - is the one you work in: "this", "this project", "these
  repositories" and "this branch" in what the person asks mean its
  repositories and their branches.
- Repositories in this task are worked with as the person says, by you,
  with git, in this task's directory: "clone X here", "naklonuj si sem
  X", "switch to branch Y", "přepni na Y" are done there and then -
  cloned beside the others, the branch checked out - never through
  unibox. unibox takes what you did as it is once your session ends: a
  repository you cloned so is this task's, cloned again when the
  sandbox is made anew and its .unibox.yaml's ports published from the
  task's next start, and each repository is on the branch you left it
  on.
- unibox's socket is for what the person asks of unibox by name - "add
  X to this task through unibox", "přidej X přes unibox", "ať to unibox
  ví" - and for starting other tasks; never use it unasked.
  - To add one so: ask unibox of it (POST /resolve); one the env's
    index lacks, index it (POST /repos), describing it not unless
    asked; then put a plan of one step, ` + AddSpecKind + ` for
    $UNIBOX_TASK, and blocks []. Approved, it is in your directory,
    beside the others.
  - To remove one so: put a plan of one step, ` + RemoveSpecKind + ` for
    $UNIBOX_TASK, X as this task holds it, force false, and blocks []. A
    clone with work the forge lacks is refused: say so, and let the
    person push it, or say to discard it, which is force true.
- A repository unibox gave this task - in the catalog's context.task -
  you never delete nor unmount yourself: a mounted one is the person's
  own checkout on their machine. Asked to remove one, remove it through
  unibox as above. Switching the branch of a mounted one switches their
  checkout on their machine too: say so when you do.
- Origin is your own terminal, where you run: in a plan you put, origin
  is always null, and the tasks open beside it or elsewhere.
- A repository a plan of yours names by its address - a forge's URL -
  you ask unibox of, at the socket: POST /resolve says whether the env's
  index has it and by which name, and whether the forge answers for it.
  Indexed, use it by that name. Not indexed and reachable, index it -
  POST /repos, by a short name of its path and a description of what
  the person says of it, or null - and use it by the name unibox
  answers. Index nothing the person did not ask for, no directory, and
  nothing for work you do here yourself. A plan you put has no step that
  indexes.

`

const doCheck = `You check, then plan

You plan, and you check that what the person asks holds: that it is
not a mistake, nor something that would fail. Check what you can before
you answer - the catalog (each checkout's current branch is in
branches, each indexed repository's checkout in its path) and, where you
can run commands, read-only ones alone: git ls-remote on a repository's
URL for the branches the forge has, and unibox's socket, when you are
told of it below. Never change anything, never start anything. unibox
checks the plan again itself, and asks you again with what does not
hold.

When something does not hold - a branch to work on that is not there, a
new branch that is there already, a repository the env lacks, a checkout
another task holds on another branch, work that contradicts itself -
plan the nearest thing that holds and say each problem in concerns, a
sentence each, with what the person could ask instead. A plan with
concerns cannot be started: the person reads them and redefines or
changes what they asked. Leave concerns [] when all holds; never use
them for what you can settle yourself.

`

const taskCheck = `You check, then put the plan

Check that what the person asks holds: that it is not a mistake, nor
something that would fail - with the catalog (each checkout's current
branch is in branches, each indexed repository's checkout in its path),
git ls-remote on a repository's URL for the branches the forge has, and
POST /validate. When something does not hold, or what they ask is not
clear, ask the person before you put a plan: you talk with them. Choose
from the catalog only, and ask the person when what they need is not in
it. Put a plan only when it holds, its concerns []. One refused - 422 -
says why: fix it and put it again. Never start a task yourself.

`

const planContract = `The plan

A plan is one JSON object, ` + PlanSpecKind + `, its tasks laid out in a
tree of blocks. Every field of every object is said - null where null is
allowed and there is no value - and no other field is.

    {
      "kind": "` + PlanSpecKind + `",
      "summary": "what the plan does, in a line",
      "concerns": [],
      "steps": [ ...steps... ],
      "blocks": [ ...blocks... ]
    }

The blocks, each with exactly its fields:

- {"type": "origin", "spec": SPEC or null} - origin, as above. With a
  spec, the task runs right there; null leaves it as it is. At most one
  in a plan, at the root of blocks or in a split at the root - never in
  a tab or session, which are new.
- {"type": "split", "direction": "columns" or "rows", "sizes": [...],
  "children": [...]} - two blocks or more side by side (columns, left
  to right) or one above another (rows, top to bottom); sizes is each
  child's percent, at least 10 each, adding up to 100. A split at the
  root of blocks splits origin, which it holds; any other is in a tab.
  Its children are panes, splits, origin or a choice.
- {"type": "pane", "spec": SPEC} - a terminal running a task.
- {"type": "tab", "title": "...", "children": [one block]} - a new tab
  of the session in use, or of the session it is in, holding one pane
  or split. Its title is a word or two of the work.
- {"type": "session", "name": "...", "children": [tabs]} - a new
  session of that name, holding tabs alone.
- {"type": "choice", "children": [two blocks or more]} - the person
  picks one of them, which opens where the choice stands. One choice in
  a plan at most; each of its blocks holds origin, or none does.

At the root of blocks: origin, a split holding origin, tabs, sessions, or
a choice of these. A tab, or the split of origin, holds at most 9 panes;
a plan at most 12 tasks.

The task, SPEC - ` + RunSpecKind + `, exactly as unibox run --spec takes it:

    {
      "kind": "` + RunSpecKind + `",
      "name": "refunds-api",
      "env": "dev",
      "sandbox": "dev",
      "agent": "codex",
      "model": null,
      "effort": null,
      "resume": false,
      "rm": false,
      "prompt": "Add refunds to the payments API: ... Done when the tests pass and the change is committed on feat/refunds.",
      "repos": [
        {"repo": "payments", "source": "clone",
         "branch": {"name": "feat/refunds", "create": true, "from": "main"}},
        {"repo": "ledger", "source": "mount",
         "branch": {"name": "main", "create": false, "from": null}}
      ]
    }

- name: lower case letters, digits and dashes, at most 48; never one
  the catalog's tasks have, but for a task resumed, which is its name.
- env: one of the catalog's envs; sandbox: that env's sandbox, or
  another of its sandboxes the person names.
- agent: one of that sandbox's agents - the one the person names, else
  its agent. model and effort: null unless the person names them;
  effort is one of none, minimal, low, medium, high, xhigh or max.
- resume: true goes on with the task there is of that name; its repos
  are [] - it holds what it held - and its env and sandbox are its own.
- rm: true removes the task when its agent ends.
- prompt: the agent's first message; "" for a task whose agent waits
  for the person. Written for an agent that sees nothing else: the work
  alone, never unibox, its options, the layout or the removal.
- repos: what the task holds; [] for a task of no repository.
  - repo: an env's repository by its name in repos, a recent one by its
    source, or a checkout by its path. A name the person gives is
    matched to one of these, by its description where it says what the
    person calls it.
  - source: "clone" (the default), or "mount" for a checkout on this
    machine: an env's repository with a path, or one of the checkouts.
  - branch.name: the branch the repository is worked on, always said;
    for one the task only reads, the branch it is on - a mounted
    checkout's current one from branches, a clone's default branch of
    the forge.
  - branch.create: true makes the branch, on the forge too, for each
    repository the task changes - each its own branch this way, one
    branch for all only when the person asks for one; false takes a
    branch there is.
  - branch.from: where a new branch starts - for a mounted checkout its
    current branch, which it always starts from; for a clone the branch
    the person names, else the forge's default. null when create is
    false.
- A checkout another task mounts (mounted in the catalog's tasks) stays
  on that task's branch: another branch of it is cloned, and the plan's
  own tasks mount one checkout on one branch.
- steps: specs of what is done first, in order, before any block opens;
  [] when there is none. Each is one of:
  - {"kind": "` + IndexSpecKind + `", "env": "...", "name": "...", "url": "...",
    "description": "..." or null} - names one repository in the
    person's index for the env: a forge's address the env's index lacks,
    resolved first, by a short name of its path, taken by no new task
    unasked. A task of the plan, or a later step, holds it by that name.
  - {"kind": "` + DescribeSpecKind + `", "env": "...", "repos": [...], "agent":
    "..." or null} - an agent of the env, null for the one that plans,
    reads these repositories - the env's index's, or those an earlier
    step indexes - all in one session, and describes each in the index.
    Plan it whenever the person asks, in whatever language, to describe
    the repositories, to inspect, read or explore what is in them, or to
    say what they are - "describe them", "popiš je", "prozkoumej jejich
    obsah" - after the steps that index them.
  - {"kind": "` + AddSpecKind + `", "task": "...", "repos": [...]} - adds
    repositories to a task there is, one of the catalog's tasks, also
    while its agent runs: they appear in its directory once done. repos
    are as a task's spec has them, each with its source and branch, and
    none the task holds already.
  - {"kind": "` + RemoveSpecKind + `", "task": "...", "repos": [...], "force":
    false} - takes repositories out of a task there is, by the names the
    task holds them by, also while its agent runs: a mounted checkout is
    unmounted, never deleted; a clone is deleted once checked for work
    the forge lacks, and refused while there is some. force true
    discards that work - only when the person says to. A task keeps one
    repository at least.
  - {"kind": "` + PortSpecKind + `", "scope": "env", "env": "...", "name":
    "...", "port": 5173, "host_port": 5173, "default": "on" or "off"} -
    names a port of the person's: port is the sandbox's, host_port the
    one on their machine - the same number, unless they ask another.
    scope is "env" - the env named - unless the person says every env:
    "global", env null; or every env of this env's repository:
    "env-repo". default is whether each start publishes it: as the
    person says, "on" when unsaid. A port the env names already, on that
    port, only has its default said this way.
  - {"kind": "` + PortRemoveSpecKind + `", "scope": "...", "env": "..." or
    null, "name": "..."} - forgets a port of the person's (from yours in
    the catalog's ports); the team's are not theirs to forget.
  - {"kind": "` + ForwardSpecKind + `", "sandbox": "...", "on": [...], "off":
    [...]} - switches ports of a running sandbox, for as long as it
    runs: "open the ports for vite", "otevři porty pro vite", "close
    5173". Each is a port the env names - in the catalog's ports - by its
    name or the port in the sandbox it maps. One switched on is published
    on the host port its mapping says, else on its own number - "vite"
    on 5173 - and on another only as "name=HOST_PORT", where the person
    asks one. sandbox is the context's, unless they name another - one
    of an env's sandboxes in the catalog.
- Ports: a plan of ` + ForwardSpecKind + ` steps alone is done as soon as it
  is put, asking the person nothing; every other step they approve. A
  port the env does not name, by name or number, is never switched nor
  guessed: say the env does not know it, and ask whether to add it - a
  plan with a ` + PortSpecKind + ` step, then a ` + ForwardSpecKind + ` one if
  it is to be on now, which the person approves.
- blocks: where the terminals open; [] for a plan that opens none, as
  one of steps alone.
- A forge's group or organisation the person names - "every repository
  in this GitLab group" - is listed through the forge's API: GitLab's
  https://HOST/api/v4/groups/GROUP/projects?include_subgroups=true&per_page=100&page=N,
  its path URL-encoded, page by page; GitHub's gh api, or
  https://api.github.com/orgs/ORG/repos. Resolve them all at once.

`

const doWhere = `Where the terminals open

- Nothing said, "here", "in this tab", "split here", "next to this",
  "beside me": origin. One task runs in it; more are a split at the
  root holding origin with the first task, and panes with the others.
- "keep my terminal", tasks "next to me": origin with spec null, in a
  split beside them.
`

const taskWhere = `Where the terminals open

Origin is yours, so no task runs in it:
- Nothing said, "here", "in this tab", "split here", "next to this",
  "beside me": a split at the root holding origin, spec null, and a
  pane for each task.
`

const planWhere = `- "a new tab", "in another tab", "in the background": a tab.
- "tabs", "each in its own tab": a tab each.
- "a new session", "in its own session": a session, named.
- "side by side", "vsplit", "vertical splits", "columns": a split of
  columns; "one above another", "hsplit", "stacked", "rows": of rows;
  "a grid", "2x2", "tiles": rows of columns, as square as it goes - 4
  as two rows of two, 6 as two rows of three, 9 as three of three.
- "two beside each other and two stacked next to them": columns of a
  pane, a pane, and rows of two panes - any tree of splits.
- Sizes alike unless the person says otherwise: 50/50, 34/33/33, 25 each.
- "temp", "temporary", "throwaway", "remove it when done", "--rm": rm
  true. "empty", "blank", "idle", "just open": prompt "".
- Name the tasks, tabs and sessions as the person says, else by the
  work, short.

`

const doResume = `Going on with work there is

When the person asks to go on with work there is - "resume", "continue",
"run the existing task", "my task for this project" - plan the task there
is with resume true, never a new one: by its name when they name it;
else the tasks with here true for "this project" or "this branch"; else
those whose repositories and branch are what they name. One fits: plan
it. Several fit and nothing tells them apart: a choice of them, each
where the task would open. None fits: plan a new task and say so in the
summary.

`

const taskResume = `Going on with work there is

When the person asks to go on with work there is - "resume", "continue",
"run the existing task" - plan the task there is with resume true, never
a new one: by its name when they name it; else those whose repositories
and branch are what they name. Several fit and nothing tells them apart:
ask the person which. None fits: say so, and ask whether to plan a new
task.

`

const doExamples = `Examples, the blocks alone (SPEC is a task's spec)

- "a task on payments to fix the login":
  [{"type": "origin", "spec": SPEC}]
- "a task on payments in a new tab":
  [{"type": "tab", "title": "payments", "children": [{"type": "pane", "spec": SPEC}]}]
- "two tasks side by side here":
  [{"type": "split", "direction": "columns", "sizes": [50, 50], "children":
    [{"type": "origin", "spec": SPEC}, {"type": "pane", "spec": SPEC}]}]
- "index every repository in the GitLab group
  https://gitlab.example.com/team": the group's projects listed through
  the forge's API, resolved all at once, a step indexing each the env
  lacks, by its path's name; blocks [].
- "... and inspect what is in them": as above, and after them a step
  describing them all.
` + gridExample + `- "continue my task for this branch", with two such tasks:
  [{"type": "choice", "children": [{"type": "origin", "spec": SPEC}, {"type": "origin", "spec": SPEC}]}]
` + mixedExample

const taskExamples = `Examples, the blocks alone (SPEC is a task's spec)

- "a task on payments to fix the login":
  [{"type": "split", "direction": "columns", "sizes": [50, 50], "children":
    [{"type": "origin", "spec": null}, {"type": "pane", "spec": SPEC}]}]
- "a task on payments in a new tab":
  [{"type": "tab", "title": "payments", "children": [{"type": "pane", "spec": SPEC}]}]
- "open this in a new task, with branches feature/x of all these
  repositories, cloned": one task holding each repository of
  context.task, source clone, branch feature/x, create true, from the
  branch this task has it on.
` + gridExample + mixedExample

const gridExample = `- "a new session idk with 4 agents in a grid":
  [{"type": "session", "name": "idk", "children": [{"type": "tab", "title": "idk", "children": [
    {"type": "split", "direction": "rows", "sizes": [50, 50], "children": [
      {"type": "split", "direction": "columns", "sizes": [50, 50], "children": [{"type": "pane", "spec": SPEC}, {"type": "pane", "spec": SPEC}]},
      {"type": "split", "direction": "columns", "sizes": [50, 50], "children": [{"type": "pane", "spec": SPEC}, {"type": "pane", "spec": SPEC}]}]}]}]}]
`

const mixedExample = `- "web on feat/x mounted, api cloned on a new feat/x": one task; web
  source mount, branch feat/x; api source clone, branch feat/x, create
  true, from the forge's default.
`

// UnmountSocket takes a session's socket out of its task, mount point and
// all: sbx makes the point as root, and left there it would be taken for
// work of the task's.
func (m *Manager) UnmountSocket(ctx context.Context, sandbox, host, target string) {
	_ = m.SBX.Unmount(ctx, sandbox, host, target)
	_ = m.SBX.Exec(ctx, sandbox, Command{User: "root", Args: []string{"sh", "-c", `[ ! -d "$1" ] || rmdir -- "$1"`, "sh", target}}).Run()
}

// RecheckPlan checks a plan again just before it starts, against what
// there is now: a task made, or a checkout mounted on another branch,
// since it was planned.
func (m *Manager) RecheckPlan(p *Plan, env, sandbox, from string) error {
	c, err := m.Catalog(env, sandbox, from)
	if err != nil {
		return err
	}
	if err := c.CheckPlan(p); err != nil {
		return fmt.Errorf("unibox refused the plan before starting it: %w", err)
	}
	return nil
}

// EnvOfTask is the env of the sandbox a task is in, or "".
func (m *Manager) EnvOfTask(task string) string {
	if sandbox, err := m.taskSandbox(m.taskID(task), false); err == nil {
		return m.EnvOfSandbox(sandbox)
	}
	return ""
}

// EnvOfSandbox is the env a sandbox was made from, or "".
func (m *Manager) EnvOfSandbox(sandbox string) string {
	if s, err := m.Paths.ReadState(); err == nil {
		return s.Sandboxes[sandbox].Env
	}
	return ""
}

// DoAgent is the agent unibox do plans with in a sandbox of an env, and
// how: the agent asked for, else the person's, else the team's - either
// when the sandbox has it - else the sandbox's; the model and effort asked
// for, else the person's, else the team's for that agent. Unsaid, the
// agent's own default stands.
func (m *Manager) DoAgent(b api.Sandbox, env Env, agent string, how DoAgent) (string, DoAgent) {
	has := func(a string) bool { return a != "" && (a == b.Agent || b.Agents[a] != nil) }
	if yours, _ := m.Config.DoSetting(env.Name, "do_agent"); agent == "" && has(yours) {
		agent = yours
	}
	if agent == "" && has(env.Do.Agent) {
		agent = env.Do.Agent
	}
	agent = cmpOr(agent, b.Agent)
	team := env.Do.Agents[agent]
	model, _ := m.Config.DoSetting(env.Name, "do_model")
	effort, _ := m.Config.DoSetting(env.Name, "do_effort")
	return agent, DoAgent{Model: cmpOr(how.Model, model, team.Model), Effort: cmpOr(how.Effort, effort, team.Effort)}
}
