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
// --repo takes them, and a branch of its own. Clone, said, has this one
// cloned from the forge or mounted whatever the task's clone says.
type PlannedRepo struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch,omitempty"`
	Clone  *bool  `json:"clone,omitempty"`
}

// Cloned says whether a planned task clones one of its repositories from
// the forge rather than mounting the person's checkout.
func (t PlannedTask) Cloned(r PlannedRepo) bool {
	if r.Clone != nil {
		return *r.Clone
	}
	return t.Clone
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
	// Clone clones every repository from the forge that says nothing of
	// its own.
	Clone bool   `json:"clone,omitempty"`
	Agent string `json:"agent,omitempty"`
	// Rm removes the task when its session ends, as unibox run --rm.
	Rm bool `json:"rm,omitempty"`
	// Resume goes on with a task there is, named Name, as unibox resume:
	// it holds what it held, so it takes no repositories, branch or clone.
	Resume bool `json:"resume,omitempty"`
	// Prompt is the agent's first message, the work it is to do; without
	// one, the agent starts and waits for the person.
	Prompt string `json:"prompt,omitempty"`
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
	// Session opens the tasks in a new terminal session of this name,
	// rather than the one in use.
	Session string `json:"session,omitempty"`
	// Where is "tab" to open the tasks in a new window of the session;
	// unsaid or "here", they open where the person is: split from their
	// own terminal, in the window they are in, or one task in that very
	// terminal when it was asked there.
	Where string `json:"where,omitempty"`
	// Choose puts the tasks to the person to pick one of, rather than to
	// start them all: several tasks there are that each fit what was
	// asked.
	Choose bool `json:"choose,omitempty"`
	// Status is pending until the person decides, then approved or
	// rejected; Results say of each task whether it was started.
	Status  string   `json:"status"`
	Results []string `json:"results,omitempty"`
}

// Here says whether a plan's tasks open where the person is, rather than
// in a new tab or session.
func (p Plan) Here() bool { return p.Session == "" && p.Where != "tab" }

// InPlace says whether a plan's one task, asked for here and laid out on
// its own, takes over the terminal it was asked in.
func (p Plan) InPlace() bool {
	return p.Here() && len(p.Tasks) == 1 && (p.Layout == "" || p.Layout == "windows")
}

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
			if r.Path != "" && !slices.Contains(c.Checkouts, r.Path) {
				c.Checkouts = append(c.Checkouts, r.Path)
			}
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
	return c, nil
}

var plannedName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// maxPlannedTasks keeps a plan to what a person reads before approving,
// and maxSplit one window to terminals wide enough to work in.
const (
	maxPlannedTasks = 12
	maxSplit        = 6
	maxGrid         = 9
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
	if len(p.Session) > 40 || strings.ContainsAny(p.Session, "\n\t") {
		return fmt.Errorf("the session %q is a name: a line of at most 40", p.Session)
	}
	switch {
	case p.Where != "" && p.Where != "here" && p.Where != "tab":
		return fmt.Errorf("where is here (or left out), or tab for a new tab; not %q", p.Where)
	case p.Where != "" && p.Session != "":
		return fmt.Errorf("where is a place in the session in use; a new session is neither here nor its tab - leave where out")
	}
	switch p.Layout {
	case "", "windows":
	case "columns", "rows":
		if len(p.Tasks) > maxSplit {
			return fmt.Errorf("%d tasks are too many for one window's %s; at most %d, else grid or windows", len(p.Tasks), p.Layout, maxSplit)
		}
	case "grid":
		if len(p.Tasks) > maxGrid {
			return fmt.Errorf("%d tasks are too many for one window's grid; at most %d, else windows", len(p.Tasks), maxGrid)
		}
	default:
		return fmt.Errorf("layout %q is none unibox knows: windows, columns, rows or grid", p.Layout)
	}
	taken := map[string]bool{}
	there := map[string]CatalogTask{}
	for _, t := range c.Tasks {
		taken[t.Name] = true
		there[t.Name] = t
	}
	resumed := map[string]bool{}
	if p.Choose && slices.ContainsFunc(p.Tasks, func(t PlannedTask) bool { return !t.Resume }) {
		return fmt.Errorf("choose puts tasks there are to the person to pick one; every task of it is resume true")
	}
	// The plan's own tasks share a checkout as tasks there are do.
	c.Tasks = slices.Clone(c.Tasks)
	for i := range p.Tasks {
		t := &p.Tasks[i]
		if t.Resume {
			if err := c.checkResume(t, there, resumed); err != nil {
				return err
			}
			continue
		}
		if !plannedName.MatchString(t.Name) {
			return fmt.Errorf("task %q: a name is lower case letters, digits and dashes, at most 48", t.Name)
		}
		if taken[t.Name] {
			return fmt.Errorf("task %s: the name is taken; choose another", t.Name)
		}
		taken[t.Name] = true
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
			// A checkout of the person's is mounted as it is, in any env;
			// cloned, it is the forge's, which another env may not reach.
			checkout := !t.Cloned(r) && slices.Contains(c.Checkouts, r.Repo)
			if !indexed && !recent && !checkout {
				return fmt.Errorf("task %s: env %s has no repository %q; choose one of its repos by name, a recent one by source, or one of the checkouts, mounted", t.Name, env.Name, r.Repo)
			}
			if err := c.sharedCheckout(*t, r); err != nil {
				return err
			}
		}
		// A task planned before one is there by the time it starts.
		planned := CatalogTask{Name: t.Name, Env: t.Env}
		for _, r := range t.Repos {
			if branch := cmpOr(r.Branch, t.Branch); !t.Cloned(r) && branch != "" {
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

// checkResume refuses a resumed task that is not there, or is said with
// what only a new task takes, and gives it its env and sandbox.
func (c Catalog) checkResume(t *PlannedTask, there map[string]CatalogTask, resumed map[string]bool) error {
	have, ok := there[t.Name]
	switch {
	case !ok:
		return fmt.Errorf("task %s: there is no such task to resume; the catalog's tasks are the ones there are", t.Name)
	case resumed[t.Name]:
		return fmt.Errorf("task %s: resumed twice in one plan", t.Name)
	case len(t.Repos) > 0 || t.Branch != "" || t.Clone:
		return fmt.Errorf("task %s: a task resumed holds what it held; leave out repos, branch and clone, or plan a new task", t.Name)
	}
	resumed[t.Name] = true
	t.Env, t.Sandbox = have.Env, have.Sandbox
	if t.Agent != "" {
		i := slices.IndexFunc(c.Envs, func(e CatalogEnv) bool { return e.Name == have.Env })
		if i >= 0 && len(c.Envs[i].Agents) > 0 && !slices.Contains(c.Envs[i].Agents, t.Agent) {
			return fmt.Errorf("task %s: its sandbox has no agent %s; its agents are %s", t.Name, t.Agent, strings.Join(c.Envs[i].Agents, ", "))
		}
	}
	return nil
}

// sharedCheckout refuses a planned task that would switch the person's
// checkout another task mounts to another branch, changing its files
// under it; on the same branch, two tasks share it well.
func (c Catalog) sharedCheckout(t PlannedTask, r PlannedRepo) error {
	branch := cmpOr(r.Branch, t.Branch)
	if t.Cloned(r) || branch == "" {
		return nil
	}
	for _, other := range c.Tasks {
		for _, o := range other.Repos {
			if o.Mounted && o.Source == r.Repo && o.Branch != branch {
				return fmt.Errorf("task %s: %s is mounted by task %s on branch %s, which branch %s would change under it; plan this repository with clone true, or on branch %s", t.Name, r.Repo, other.Name, o.Branch, branch, o.Branch)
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
	if t.Resume {
		args := []string{"resume", t.Name}
		if t.Agent != "" {
			args = append(args, "--agent", t.Agent)
		}
		if t.Rm {
			args = append(args, "--rm")
		}
		if strings.TrimSpace(t.Prompt) != "" {
			args = append(args, "--prompt", t.Prompt)
		}
		return args
	}
	args := []string{"run", "--task", t.Name, "-e", t.Env}
	args = append(args, t.repoArgs()...)
	if t.Agent != "" {
		args = append(args, "--agent", t.Agent)
	}
	if t.Rm {
		args = append(args, "--rm")
	}
	if strings.TrimSpace(t.Prompt) != "" {
		args = append(args, "--prompt", t.Prompt)
	}
	return args
}

// repoArgs say a new task's repositories as unibox run and check take
// them: each mounted or cloned, its branch made on the forge where the
// forge lacks it, as task new makes it - --clone and --push after a
// --repo are that one's alone.
func (t PlannedTask) repoArgs() []string {
	args := []string{}
	if t.Sandbox != "" {
		args = append(args, "-s", t.Sandbox)
	}
	if len(t.Repos) == 0 {
		return append(args, "--bare")
	}
	mixed := slices.ContainsFunc(t.Repos, t.Cloned) && slices.ContainsFunc(t.Repos, func(r PlannedRepo) bool { return !t.Cloned(r) })
	if mixed {
		args = append(args, "--mount")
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
		if t.Cloned(r) {
			args = append(args, "--clone")
		}
		if cmpOr(r.Branch, t.Branch) != "" {
			args = append(args, "--push")
		}
	}
	return args
}

// CheckArgs are unibox's arguments that check a new planned task before
// the person is asked, as unibox task check; a resumed one has none.
func (t PlannedTask) CheckArgs() []string {
	if t.Resume {
		return nil
	}
	return append([]string{"task", "check", "--task", t.Name, "-e", t.Env}, t.repoArgs()...)
}

// Command is what unibox runs for a planned task, as the person is shown
// it before approving: unibox run with the task's arguments, and --hold,
// which keeps what goes wrong on its terminal until the person reads it.
func (t PlannedTask) Command() []string { return append(t.RunArgs(), "--hold") }

// Launcher opens terminals on the person's screen: the tasks', laid out as
// a plan says, and a dialog over the asking session to approve a plan in.
type Launcher interface {
	Name() string
	// Open starts each command in a terminal named by its title, as
	// opening says, and says of each whether it could.
	Open(ctx context.Context, opening Opening, terminals []Terminal) []error
	// Dialog starts a command over the asking session, to ask there.
	Dialog(ctx context.Context, command []string) error
	// Here is the terminal unibox runs in, as Opening.Terminal names it.
	Here() string
}

// Opening is how a plan's terminals open: laid out as Layout says, in a
// new session of that name unless Session is "", or split from the
// person's own terminal when Here; a window of several named Window. Dir
// is where each starts.
type Opening struct {
	Layout, Session, Window, Dir string
	Here                         bool
	// Terminal is the person's own terminal, as the launcher's Here said
	// it where the plan was asked; "" for the one unibox runs in.
	Terminal string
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
		if br.Check != nil {
			if err := br.Check(r.Context(), p); err != nil {
				refuse(w, http.StatusUnprocessableEntity, err)
				return
			}
		}
		p.ID, p.Status, p.Results = newPlanID(), "pending", nil
		asked := StoredPlan{Plan: p, From: br.From, Sandbox: br.Sandbox, Created: time.Now()}
		if br.Launcher != nil {
			asked.Terminal = br.Launcher.Here()
		}
		if err := br.Paths.SavePlan(asked); err != nil {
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
const PlanFormat = `What the words mean

- A task is unibox's unit of work: a directory in a sandbox, with the
  repositories it holds, and an agent working there in a session of its
  own. Each task of a plan is started for you by unibox as unibox run
  would, in a terminal of its own. A task's name is unique across all
  sandboxes.
- A repository a task holds is mounted - the person's own checkout on
  their machine, which the agent works on as it is, on one branch at a
  time - or cloned from the forge into the sandbox, which leaves the
  person's checkout alone. A local directory is mounted unless clone is
  true; an address is cloned.
- The agent is the coding agent of the task's session - claude, codex,
  copilot or opencode - one of the agents the env's sandbox has. Its
  prompt is its first message: the work it does as soon as it starts,
  with nobody there to explain more.
- An env is the person's sandbox definition; the env's sandbox runs its
  tasks. Tasks go to the person's current env (the catalog's context)
  unless they name another - by its name or a part of it, "my2n" for
  my2n-dev. Never move a task to another env for its repositories: the
  env is the person's choice, and what an env lacks is said in the
  summary instead.
- The person's checkouts (the catalog's checkouts) are directories on
  their machine; mounted as they are, a task of any env holds one.
- Here (the context's here, when there is one) is where the person asks
  from: the checkout of their directory, its branch and origin. "This
  project", "this repository", "this branch" and "here" in what is to be
  worked on mean it; "here" in how a terminal opens means where the
  person is, as below.
- The catalog's tasks are the tasks there are. One can be resumed: its
  agent run again on what it holds, going on with its last conversation.
  A task with here true holds here's checkout on its branch.
- How the tasks' terminals open is said in general terms, whatever
  terminal the person uses, which unibox opens them in: a session holds
  windows, also called tabs; a window holds one terminal, or several
  split beside each other. Where the tasks open:
  - Nothing said, or "here", "in this tab", "as a split", "split here",
    "next to this", "beside me": where left out - where the person is.
    A lone task asked from a terminal of its own starts in that very
    terminal; otherwise the tasks are split from the person's own
    terminal, in the tab they are in, as the layout says (columns unless
    they say otherwise). Never a new tab or session unasked.
  - "a new tab", "in a tab", "in another tab", "in the background":
    where tab - a new tab of the session in use.
  - "a new session", "in its own session": session, named.
  How they are laid out:
  - "tabs", "windows", "each in its own tab": where tab, layout
    windows (or left out) - a window each, named by its task.
  - Nothing said: layout left out.
  - "splits", "side by side", "vsplit", "vertical splits", "columns":
    layout columns - one window of the tasks left to right.
  - "one above another", "hsplit", "horizontal splits", "stacked",
    "rows": layout rows - one window of them top to bottom.
  - "a grid", "2x2", "tiles", "quadrants", "both vertical and
    horizontal splits": layout grid - one window of them in rows of
    equal columns, as square as it goes: 4 as 2x2, 6 as 3 by 2, 9 as
    3x3, the last row shorter when they do not fill it.
  - "temp", "temporary", "temp task", "temp agent", "temporary agent",
    "throwaway", "remove it when done", "--rm": rm true - the task is
    removed when its session ends.
  - "empty", "blank", "idle", "just open", "nothing to do yet": no
    prompt - the agent starts and waits for the person.
  Columns or rows hold at most six tasks, a grid nine; more go to
  windows.

What you can do, and cannot

- You choose only from the catalog: its envs, each env's repositories
  (by name from repos, or a recent one by its source), the checkouts
  (by path, in any env, mounted rather than cloned), its agents. A
  repository's description says what it is and what the person may call
  it, where that differs from its name: "the frontend" may be one named
  fe-my2n. You
  cannot add a repository, an env or an agent, nor run any command:
  unibox runs everything from the plan, once the person approves it.
- You name new tasks freshly: never a name the catalog's tasks have. A
  task resumed is one of them, by its name.
- When the person asks to go on with work there is - "resume", "continue",
  "run the existing task", "my task for this project" - plan the task
  there is with resume true, never a new one:
  - by its name, when they name it;
  - else the tasks with here true for "this project" or "this branch";
    else those whose repositories and branch are what they name.
  One fits: plan it alone. Several fit and nothing tells them apart:
  plan each with resume true, and choose true - the person picks one.
  None fits: plan a new task as usual, and say in the summary that no
  task there was fitted.
- Everything about how the tasks start and open is a field of the plan.
  The prompt is the work alone, written for an agent that sees nothing
  else: never put unibox, its options, the session, the layout or the
  removal into a prompt.

The plan

    {
      "summary": "what the person asked, in a line",
      "session": "refunds",
      "layout": "columns",
      "title": "refunds",
      "tasks": [
        {
          "name": "refunds-api",
          "env": "dev",
          "repos": [{"repo": "payments", "branch": "feat/refunds"}, {"repo": "ledger"}],
          "clone": false,
          "agent": "codex",
          "rm": false,
          "prompt": "Add refunds to the payments API: ... Done when the tests pass and the change is committed on feat/refunds."
        }
      ]
    }

- summary: the person's ask in a line, as they read it before approving.
- choose: true when the tasks, all resumed, are for the person to pick
  one of, rather than to start them all.
- session: a name opens the tasks in a new terminal session of that
  name; left out, they open in the session in use.
- where: left out (or here) opens them where the person is, as above;
  tab, in a new tab of the session in use. Never with session.
- layout: windows (or left out), columns, rows or grid, as above. title:
  the window's name for columns, rows or a grid, a word or two of the
  work.
- tasks, each:
  - name: lower case letters, digits and dashes, at most 48, not taken.
  - env: the catalog's; left out, the context's env.
  - repos: what the task holds, by name or recent source of that env,
    or a checkout's path; none for a task of no repository, a directory
    of its own. A name the person gives is matched to one of these.
  - repos[].branch: a repository's own branch - the one the work goes
    on in each repository the task changes, which is made where it is
    missing, on the forge too (a mounted checkout's from its current
    branch, a clone's from the forge's default); left out for those it
    only reads or leaves as they are, so a mounted checkout stays on its
    branch and a clone takes the forge's default. Give each its branch
    this way.
  - repos[].clone: true clones this repository from the forge, false
    mounts the person's checkout, whatever the task's clone says; left
    out, as the task's clone says. One task may mount some and clone
    others.
  - branch: one branch for every repository without its own - only when
    the person asks for one branch in all of them.
  - clone: true clones every repository that says nothing of its own
    from the forge instead of mounting the person's checkout - for
    another branch of a checkout a task already mounts, or work beside
    the person's own.
  - agent: one of the env's agents, when the person names one or the
    work suits another; left out, the env's.
  - rm: true removes the task when its session ends.
  - resume: true goes on with the task there is of that name; it takes
    no repos, branch or clone - it holds what it held - its env is its
    own, and agent, rm and prompt are as for a new task.
  - prompt: the agent's first message, as above; left out for an empty
    task.
- Name tasks, the title and the session as the person says, else by the
  work, short.
- A checkout a task mounts (mounted in the catalog's tasks) stays on that
  task's branch: plan another branch of it only cloned, and the plan's
  own tasks on one checkout on one branch.
- The summary says what the plan does, no more: a repository is said
  mounted or cloned as its clone makes it.

Examples

- "two empty tasks side by side in a new session, removed when done":
  session "scratch", layout columns, title "scratch", two tasks of no
  repository, rm true, no prompt.
- "a new session idk with 4 agent panes in a grid": session "idk",
  layout grid, title "idk", four tasks of no repository, no prompt.
- "a task tooling with unibox and incomm, open it as a new split": no
  where, one task holding unibox and incomm, no prompt.
- "a task on payments to fix the login": no session, no where - where
  the person is - one task holding payments, prompt the fix.
- "a task on payments in a new tab": where tab, one task holding
  payments.
- "review payments for security with codex, write it up in /sec":
  one task holding payments, agent codex, prompt "Review the payments
  repository for security issues ... Write the findings to /sec/...".
- "run the existing task for this project and branch here": no where,
  the one task with here true, resume true, no prompt; with two such
  tasks, both, resume true, choose true.
- "continue the login task with codex": the task login, resume true,
  agent codex.
- "feature x on payments and ledger, cloned, each in its own tab": two
  tasks, each its repository with branch feature/x, clone true, where
  tab, layout windows, prompts that say what of feature x each does.
- "web on feat/x mounted, api cloned on feat/x": one task, repos
  [{"repo": "web", "branch": "feat/x"}, {"repo": "api", "branch":
  "feat/x", "clone": true}].
- "fix the login in web, reading the api as it is": one task holding web
  with branch fix/login and api with none.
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

// Placement is where one of a plan's terminals opens: a window of its own
// (Anchor -1), or split from the terminal of index Anchor towards Split,
// right or below, taking Ratio percent of it.
type Placement struct {
	Index, Anchor int
	Split         string
	Ratio         int
}

// GridSize is the columns and rows of a grid of n: as square as it goes,
// wider than tall.
func GridSize(n int) (cols, rows int) {
	for cols = 1; cols*cols < n; cols++ {
	}
	return cols, (n + cols - 1) / cols
}

// Placements are where a layout opens n terminals, in the order they are
// made, each after the one it splits from. Each split takes the share
// that leaves those of a row, or the rows, alike: of three, two thirds,
// then a half.
func Placements(layout string, n int) []Placement {
	share := func(left int) int { return 100 * left / (left + 1) }
	out := []Placement{}
	switch layout {
	case "columns", "rows":
		split := map[string]string{"columns": "right", "rows": "below"}[layout]
		for i := range n {
			if i == 0 {
				out = append(out, Placement{0, -1, "", 0})
				continue
			}
			out = append(out, Placement{i, i - 1, split, share(n - i)})
		}
	case "grid":
		cols, rows := GridSize(n)
		// The first of each row below the one before, then each row's
		// others right of the one before them.
		for r := range rows {
			if r == 0 {
				out = append(out, Placement{0, -1, "", 0})
				continue
			}
			out = append(out, Placement{r * cols, (r - 1) * cols, "below", share(rows - r)})
		}
		for r := range rows {
			width := min(cols, n-r*cols)
			for c := 1; c < width; c++ {
				i := r*cols + c
				out = append(out, Placement{i, i - 1, "right", share(width - c)})
			}
		}
	default:
		for i := range n {
			out = append(out, Placement{i, -1, "", 0})
		}
	}
	return out
}
