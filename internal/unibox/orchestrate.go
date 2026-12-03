package unibox

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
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

// PlannedRepo is a repository a planned task holds: an env's indexed
// repository by name, or a recent one by its source, as unibox run's
// --repo takes them, and a branch of its own.
type PlannedRepo struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch,omitempty"`
}

// PlannedTask is a task an orchestrator plans, started as unibox run
// would be with these.
type PlannedTask struct {
	Name    string        `json:"name"`
	Env     string        `json:"env,omitempty"`
	Sandbox string        `json:"sandbox,omitempty"`
	Repos   []PlannedRepo `json:"repos,omitempty"`
	// Branch is the work branch of every repository without its own.
	Branch string `json:"branch,omitempty"`
	Clone  bool   `json:"clone,omitempty"`
	Agent  string `json:"agent,omitempty"`
	Prompt string `json:"prompt"`
}

// Plan is what an orchestrator puts to the person, and what became of it.
type Plan struct {
	ID      string        `json:"id"`
	Summary string        `json:"summary,omitempty"`
	Tasks   []PlannedTask `json:"tasks"`
	// Layout is how the tasks' terminals are laid out: a window each
	// (windows, unsaid), or one new window of them side by side (columns)
	// or one above another (rows).
	Layout string `json:"layout,omitempty"`
	// Title names the window of columns or rows; a window of its own is
	// named by its task.
	Title string `json:"title,omitempty"`
	// Status is pending until the person decides, then approved or
	// rejected; Results say of each task whether it was started.
	Status  string   `json:"status"`
	Results []string `json:"results,omitempty"`
}

// Catalog is what an orchestrator chooses from: what the person sees in
// unibox.
type Catalog struct {
	Context struct {
		Env     string `json:"env,omitempty"`
		Sandbox string `json:"sandbox,omitempty"`
		// Task is the task asked from, whose repositories "these" are.
		Task string `json:"task,omitempty"`
	} `json:"context"`
	Envs  []CatalogEnv  `json:"envs"`
	Tasks []CatalogTask `json:"tasks"`
}

// CatalogEnv is an env, the sandbox it makes and the repositories its
// tasks can take: by name from its index, or by source from those its
// tasks held lately.
type CatalogEnv struct {
	Name    string `json:"name"`
	Sandbox string `json:"sandbox"`
	// Agent is the agent a task runs unless it names another of Agents,
	// those its sandbox has.
	Agent  string                 `json:"agent,omitempty"`
	Agents []string               `json:"agents,omitempty"`
	Repos  map[string]CatalogRepo `json:"repos"`
	Recent []CatalogRecent        `json:"recent,omitempty"`
}

type CatalogRepo struct {
	URL         string `json:"url"`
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
	var c Catalog
	c.Context.Env, c.Context.Sandbox, c.Context.Task = contextEnv, contextSandbox, task
	for _, name := range slices.Sorted(maps.Keys(m.Config.Envs)) {
		env, err := m.Config.LoadEnv(name)
		if err != nil {
			continue
		}
		e := CatalogEnv{Name: name, Sandbox: env.SandboxName(), Repos: map[string]CatalogRepo{}}
		if s, err := m.Paths.ReadState(); err == nil {
			b := s.Sandboxes[e.Sandbox]
			e.Agent = b.Agent
			e.Agents = slices.Sorted(maps.Keys(b.Agents))
			if b.Agent != "" && !slices.Contains(e.Agents, b.Agent) {
				e.Agents = append(e.Agents, b.Agent)
			}
		}
		for repo, r := range env.Repos {
			e.Repos[repo] = CatalogRepo{URL: r.URL, Description: r.Description, Always: r.Default == "always"}
		}
		recent, _ := m.Paths.RecentRepos(name)
		for _, r := range recent {
			e.Recent = append(e.Recent, CatalogRecent{Source: r.Source()})
		}
		c.Envs = append(c.Envs, e)
	}
	state, err := m.Paths.ReadState()
	if err != nil {
		return c, err
	}
	c.Tasks = []CatalogTask{}
	for _, b := range state.Sandboxes {
		for _, t := range b.Tasks {
			ct := CatalogTask{Name: t.Name(), Sandbox: b.Name, Env: b.Env}
			for _, r := range t.Repositories {
				ct.Repos = append(ct.Repos, CatalogTaskRepo{Name: r.Name, Source: cmpOr(r.HostPath, r.URL), Branch: r.Branch, Mounted: r.Mounted})
			}
			c.Tasks = append(c.Tasks, ct)
		}
	}
	slices.SortFunc(c.Tasks, func(a, b CatalogTask) int { return strings.Compare(a.Name, b.Name) })
	return c, nil
}

var plannedName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// maxPlannedTasks keeps a plan to what a person reads before approving,
// and maxSplit one window to terminals wide enough to work in.
const (
	maxPlannedTasks = 12
	maxSplit        = 6
)

// CheckPlan refuses a plan that names what the catalog does not have, or
// a task name that is taken, and fills in each task's env from its
// sandbox or the context.
func (c Catalog) CheckPlan(p *Plan) error {
	if len(p.Tasks) == 0 {
		return fmt.Errorf("the plan has no tasks")
	}
	if len(p.Tasks) > maxPlannedTasks {
		return fmt.Errorf("the plan has %d tasks; at most %d are put to the person at once", len(p.Tasks), maxPlannedTasks)
	}
	if len(p.Title) > 40 || strings.ContainsAny(p.Title, "\n\t") {
		return fmt.Errorf("the title %q names a window: a line of at most 40", p.Title)
	}
	switch p.Layout {
	case "", "windows":
	case "columns", "rows":
		if len(p.Tasks) > maxSplit {
			return fmt.Errorf("%d tasks are too many for one window's %s; at most %d, or windows", len(p.Tasks), p.Layout, maxSplit)
		}
	default:
		return fmt.Errorf("layout %q is none unibox knows: windows, columns or rows", p.Layout)
	}
	taken := map[string]bool{}
	for _, t := range c.Tasks {
		taken[t.Name] = true
	}
	// The plan's own tasks share a checkout as tasks there are do.
	c.Tasks = slices.Clone(c.Tasks)
	for i := range p.Tasks {
		t := &p.Tasks[i]
		if !plannedName.MatchString(t.Name) {
			return fmt.Errorf("task %q: a name is lower case letters, digits and dashes, at most 48", t.Name)
		}
		if taken[t.Name] {
			return fmt.Errorf("task %s: the name is taken; choose another", t.Name)
		}
		taken[t.Name] = true
		if strings.TrimSpace(t.Prompt) == "" {
			return fmt.Errorf("task %s: write the prompt its agent starts on", t.Name)
		}
		if t.Sandbox != "" && t.Env == "" {
			for _, e := range c.Envs {
				if e.Sandbox == t.Sandbox {
					t.Env = e.Name
				}
			}
		}
		t.Env = cmp.Or(t.Env, c.Context.Env)
		i := slices.IndexFunc(c.Envs, func(e CatalogEnv) bool { return e.Name == t.Env })
		if i < 0 {
			return fmt.Errorf("task %s: there is no env %q; the catalog's envs are the ones to choose from", t.Name, t.Env)
		}
		env := c.Envs[i]
		if t.Sandbox != "" && t.Sandbox != env.Sandbox {
			return fmt.Errorf("task %s: sandbox %s is not env %s's, which is %s", t.Name, t.Sandbox, env.Name, env.Sandbox)
		}
		for _, r := range t.Repos {
			_, indexed := env.Repos[r.Repo]
			recent := slices.ContainsFunc(env.Recent, func(rec CatalogRecent) bool { return rec.Source == r.Repo })
			if !indexed && !recent {
				return fmt.Errorf("task %s: env %s has no repository %q; choose one of its repos by name, or a recent one by source", t.Name, env.Name, r.Repo)
			}
			if err := c.sharedCheckout(*t, r); err != nil {
				return err
			}
		}
		// A task planned before one is there by the time it starts.
		planned := CatalogTask{Name: t.Name, Env: t.Env}
		for _, r := range t.Repos {
			if branch := cmpOr(r.Branch, t.Branch); !t.Clone && branch != "" {
				planned.Repos = append(planned.Repos, CatalogTaskRepo{Name: r.Repo, Source: r.Repo, Branch: branch, Mounted: true})
			}
		}
		c.Tasks = append(c.Tasks, planned)
		if t.Agent != "" && !plannedName.MatchString(t.Agent) {
			return fmt.Errorf("task %s: agent %q is no agent's name", t.Name, t.Agent)
		}
		if t.Agent != "" && len(env.Agents) > 0 && !slices.Contains(env.Agents, t.Agent) {
			return fmt.Errorf("task %s: env %s's sandbox has no agent %s; its agents are %s", t.Name, env.Name, t.Agent, strings.Join(env.Agents, ", "))
		}
		for _, b := range append([]string{t.Branch}, branchesOf(t.Repos)...) {
			if b != "" && (strings.HasPrefix(b, "-") || strings.ContainsAny(b, " \t\n~^:?*[\\")) {
				return fmt.Errorf("task %s: %q is no branch name", t.Name, b)
			}
		}
	}
	return nil
}

// sharedCheckout refuses a planned task that would switch the person's
// checkout another task mounts to another branch, changing its files
// under it; on the same branch, two tasks share it well.
func (c Catalog) sharedCheckout(t PlannedTask, r PlannedRepo) error {
	branch := cmpOr(r.Branch, t.Branch)
	if t.Clone || branch == "" {
		return nil
	}
	for _, other := range c.Tasks {
		for _, o := range other.Repos {
			if o.Mounted && o.Source == r.Repo && o.Branch != branch {
				return fmt.Errorf("task %s: %s is mounted by task %s on branch %s, which branch %s would change under it; plan this task with clone true, or on branch %s", t.Name, r.Repo, other.Name, o.Branch, branch, o.Branch)
			}
		}
	}
	return nil
}

func branchesOf(repos []PlannedRepo) []string {
	out := []string{}
	for _, r := range repos {
		out = append(out, r.Branch)
	}
	return out
}

// RunArgs are unibox's arguments that start a planned task in a terminal
// of its own, as unibox run.
func (t PlannedTask) RunArgs() []string {
	args := []string{"run", "--task", t.Name, "-e", t.Env}
	if t.Sandbox != "" {
		args = append(args, "-s", t.Sandbox)
	}
	if len(t.Repos) == 0 {
		args = append(args, "--bare")
	}
	if t.Branch != "" {
		// Before the repositories, the branch is every one's.
		args = append(args, "--branch", t.Branch)
	}
	for _, r := range t.Repos {
		args = append(args, "--repo", r.Repo)
		if r.Branch != "" {
			args = append(args, "--branch", r.Branch)
		}
	}
	if t.Clone {
		args = append(args, "--clone")
	}
	if t.Agent != "" {
		args = append(args, "--agent", t.Agent)
	}
	return append(args, "--prompt", t.Prompt)
}

// Launcher opens terminals on the person's screen: the tasks', laid out as
// a plan says, and a dialog over the asking session to approve a plan in.
type Launcher interface {
	Name() string
	// Open starts each command in a terminal named by its title, in
	// windows laid out as layout says, one of several named window, and
	// says of each whether it could.
	Open(ctx context.Context, layout, window string, terminals []Terminal) []error
	// Dialog starts a command over the asking session, to ask there.
	Dialog(ctx context.Context, command []string) error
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

	dir string
	srv *http.Server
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

// Close stops answering and removes the socket.
func (br *Broker) Close() {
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
		var p Plan
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPlanBytes))
		d.DisallowUnknownFields()
		if err := d.Decode(&p); err != nil {
			refuse(w, http.StatusBadRequest, fmt.Errorf("the plan is no JSON unibox reads: %w", err))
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
		p.ID, p.Status, p.Results = newPlanID(), "pending", nil
		if err := br.Paths.SavePlan(StoredPlan{Plan: p, From: br.From, Sandbox: br.Sandbox, Created: time.Now()}); err != nil {
			refuse(w, http.StatusInternalServerError, err)
			return
		}
		// Not asked in a dialog, the plan waits for unibox plan, which
		// every list tells of.
		if br.Launcher != nil {
			_ = br.Launcher.Dialog(context.WithoutCancel(r.Context()), []string{br.Unibox, "plan", p.ID, "--dialog"})
		}
		writeJSON(w, http.StatusAccepted, p)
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
you plan it as tasks, each a session of its own - an agent in a sandbox
with the repositories it needs, started on a prompt you write - and put
the plan to the person, who approves it in a dialog over this session or
with unibox plan. unibox then opens each task as the plan lays them out.

Plan with the person in the conversation; when they agree, put the plan
to unibox as your own instructions on starting other tasks say.
`

// TaskSpawnInstructions are what every session's agent is told, in its
// own instructions, of starting other tasks through its socket.
const TaskSpawnInstructions = `## Starting other unibox tasks

When the person asks you to start another task - a session of its own,
in a sandbox, with repositories and branches - put a plan to unibox at
the socket in $UNIBOX_SOCKET, if it is set; never start one unasked. The
person approves or rejects it, and unibox opens the tasks; you go on
with your work here meanwhile.

- What there is to choose from - envs, their repositories, the tasks
  there are, and in context.task this one, with its repositories by the
  source a plan names them by:

      curl -s --unix-socket "$UNIBOX_SOCKET" http://unibox/catalog

- Put the plan; the answer has its id:

      curl -s --unix-socket "$UNIBOX_SOCKET" -H 'Content-Type: application/json' -d @plan.json http://unibox/plans

- Wait up to two minutes for the decision, approved with what was
  started, or rejected; ask the person what to change when rejected:

      curl -s --unix-socket "$UNIBOX_SOCKET" 'http://unibox/plans/ID?wait=120'

` + PlanFormat + `- Choose from the catalog only; ask the person when what they need is
  not in it.
`

// PlanFormat is how a plan is written, as an orchestrator is told it,
// with the chat or without.
const PlanFormat = `A plan:

    {
      "summary": "what the person asked, in a line",
      "layout": "columns",
      "title": "refunds",
      "tasks": [
        {
          "name": "refunds-api",
          "env": "dev",
          "repos": [{"repo": "payments"}, {"repo": "ledger", "branch": "main"}],
          "branch": "feat/refunds",
          "prompt": "What this task's agent is to do, alone: the goal, what to do in which repository, and when it is done."
        }
      ]
    }

- name: lower case, digits and dashes, not taken. env: the catalog's;
  left out, the context's. repos: names or recent sources of that env;
  none for a task of no repository. branch: the work branch of every
  repository without one of its own. Also clone (true clones from the
  forge instead of mounting the person's checkout) and agent: one of the
  env's agents, for work another agent does better or the person names.
- layout: how the tasks open - windows, a window each (left out), or
  one window of them side by side (columns) or one above another (rows),
  at most six; as the person asks. title: that window's name, a word or
  two of the work; a window of its own is named by its task.
- Name tasks and the title as the person says, else by the work, short.
- A repository the person's checkout of is mounted by a task (mounted in
  the catalog's tasks) stays on that task's branch: plan another branch
  of it only with clone true, and two tasks of a plan on one checkout on
  one branch.
- Each task's agent knows nothing but its prompt and its repositories:
  write the prompt for it to work alone.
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
