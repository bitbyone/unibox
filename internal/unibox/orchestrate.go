package unibox

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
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
	} `json:"context"`
	Envs  []CatalogEnv  `json:"envs"`
	Tasks []CatalogTask `json:"tasks"`
}

// CatalogEnv is an env, the sandbox it makes and the repositories its
// tasks can take: by name from its index, or by source from those its
// tasks held lately.
type CatalogEnv struct {
	Name    string                 `json:"name"`
	Sandbox string                 `json:"sandbox"`
	Repos   map[string]CatalogRepo `json:"repos"`
	Recent  []CatalogRecent        `json:"recent,omitempty"`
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

// CatalogTask is a task there is already, whose name is taken.
type CatalogTask struct {
	Name    string   `json:"name"`
	Sandbox string   `json:"sandbox"`
	Env     string   `json:"env"`
	Repos   []string `json:"repos,omitempty"`
}

// Catalog gathers what the person's envs, sandboxes and tasks are.
func (m *Manager) Catalog(contextEnv, contextSandbox string) (Catalog, error) {
	var c Catalog
	c.Context.Env, c.Context.Sandbox = contextEnv, contextSandbox
	for _, name := range slices.Sorted(maps.Keys(m.Config.Envs)) {
		env, err := m.Config.LoadEnv(name)
		if err != nil {
			continue
		}
		e := CatalogEnv{Name: name, Sandbox: env.SandboxName(), Repos: map[string]CatalogRepo{}}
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
				ct.Repos = append(ct.Repos, r.Name)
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
		}
		if t.Agent != "" && !plannedName.MatchString(t.Agent) {
			return fmt.Errorf("task %s: agent %q is no agent's name", t.Name, t.Agent)
		}
		for _, b := range append([]string{t.Branch}, branchesOf(t.Repos)...) {
			if b != "" && (strings.HasPrefix(b, "-") || strings.ContainsAny(b, " \t\n~^:?*[\\")) {
				return fmt.Errorf("task %s: %q is no branch name", t.Name, b)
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

// Broker answers an orchestrator's socket while its session lasts.
type Broker struct {
	// Catalog is read afresh for each question, as tasks come and go.
	Catalog  func() (Catalog, error)
	Launcher Launcher
	// Unibox is this program, which the terminals it opens run.
	Unibox string

	mu    sync.Mutex
	plans map[string]*brokerPlan
	dirs  []string
	srv   []*http.Server
}

type brokerPlan struct {
	Plan
	decided chan struct{}
}

// GuestSocket is the socket's name in the directory mounted into the
// orchestrator's task.
const GuestSocket = "unibox.sock"

// Start listens on two sockets in directories of their own: the guest's,
// mounted into the sandbox, and the control one, which stays on the host
// and alone decides a plan. It says both directories.
func (br *Broker) Start() (guestDir, controlSocket string, err error) {
	br.plans = map[string]*brokerPlan{}
	// The temporary directory's path is short enough for a socket's.
	for _, side := range []string{"guest", "control"} {
		dir, err := os.MkdirTemp("", "unibox-"+side+"-")
		if err != nil {
			br.Close()
			return "", "", err
		}
		br.dirs = append(br.dirs, dir)
		name := filepath.Join(dir, GuestSocket)
		l, err := net.Listen("unix", name)
		if err != nil {
			br.Close()
			return "", "", fmt.Errorf("cannot listen on %s: %w", name, err)
		}
		mux := br.guestMux()
		if side == "control" {
			mux = br.controlMux()
		}
		srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		br.srv = append(br.srv, srv)
		go func() { _ = srv.Serve(l) }()
	}
	return br.dirs[0], filepath.Join(br.dirs[1], GuestSocket), nil
}

// Close stops answering and removes the sockets.
func (br *Broker) Close() {
	for _, s := range br.srv {
		_ = s.Close()
	}
	for _, d := range br.dirs {
		_ = os.RemoveAll(d)
	}
	br.srv, br.dirs = nil, nil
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

// maxPlanBytes bounds what an orchestrator may send.
const maxPlanBytes = 256 << 10

func (br *Broker) guestMux() *http.ServeMux {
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
		bp := &brokerPlan{Plan: p, decided: make(chan struct{})}
		br.mu.Lock()
		br.plans[p.ID] = bp
		br.mu.Unlock()
		if err := br.Launcher.Dialog(context.WithoutCancel(r.Context()), []string{br.Unibox, "approve-plan", "--control", br.controlSocket(), p.ID}); err != nil {
			br.decide(p.ID, "rejected", []string{"the person could not be asked: " + err.Error()})
		}
		writeJSON(w, http.StatusAccepted, br.plan(p.ID))
	})
	mux.HandleFunc("GET /plans/{id}", func(w http.ResponseWriter, r *http.Request) {
		br.mu.Lock()
		bp, ok := br.plans[r.PathValue("id")]
		br.mu.Unlock()
		if !ok {
			refuse(w, http.StatusNotFound, fmt.Errorf("there is no plan %s", r.PathValue("id")))
			return
		}
		// ?wait=SECONDS waits for the person's decision that long.
		if secs, err := strconv.Atoi(r.URL.Query().Get("wait")); err == nil && secs > 0 {
			select {
			case <-bp.decided:
			case <-time.After(time.Duration(min(secs, 3600)) * time.Second):
			case <-r.Context().Done():
			}
		}
		writeJSON(w, http.StatusOK, br.plan(bp.ID))
	})
	return mux
}

func (br *Broker) controlMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /plans/{id}", func(w http.ResponseWriter, r *http.Request) {
		p := br.plan(r.PathValue("id"))
		if p.ID == "" {
			refuse(w, http.StatusNotFound, fmt.Errorf("there is no plan %s", r.PathValue("id")))
			return
		}
		writeJSON(w, http.StatusOK, p)
	})
	mux.HandleFunc("POST /plans/{id}/{decision}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		p := br.plan(id)
		switch {
		case p.ID == "":
			refuse(w, http.StatusNotFound, fmt.Errorf("there is no plan %s", id))
			return
		case p.Status != "pending":
			refuse(w, http.StatusConflict, fmt.Errorf("plan %s is %s already", id, p.Status))
			return
		}
		if r.PathValue("decision") != "approve" {
			br.decide(id, "rejected", nil)
			writeJSON(w, http.StatusOK, br.plan(id))
			return
		}
		terminals := []Terminal{}
		for _, t := range p.Tasks {
			terminals = append(terminals, Terminal{t.Name, append([]string{br.Unibox}, t.RunArgs()...)})
		}
		errs := br.Launcher.Open(context.WithoutCancel(r.Context()), p.Layout, cmp.Or(p.Title, p.Tasks[0].Name), terminals)
		results := []string{}
		for i, t := range p.Tasks {
			if i < len(errs) && errs[i] != nil {
				results = append(results, fmt.Sprintf("%s: not started: %v", t.Name, errs[i]))
				continue
			}
			results = append(results, fmt.Sprintf("%s: started in %s", t.Name, br.Launcher.Name()))
		}
		br.decide(id, "approved", results)
		writeJSON(w, http.StatusOK, br.plan(id))
	})
	return mux
}

func (br *Broker) controlSocket() string {
	if len(br.dirs) < 2 {
		return ""
	}
	return filepath.Join(br.dirs[1], GuestSocket)
}

func (br *Broker) plan(id string) Plan {
	br.mu.Lock()
	defer br.mu.Unlock()
	if bp, ok := br.plans[id]; ok {
		return bp.Plan
	}
	return Plan{}
}

func (br *Broker) decide(id, status string, results []string) {
	br.mu.Lock()
	defer br.mu.Unlock()
	bp, ok := br.plans[id]
	if !ok || bp.Status != "pending" {
		return
	}
	bp.Status, bp.Results = status, results
	close(bp.decided)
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

// ErrNoLauncher is an orchestrator started where unibox can open no
// terminals.
var ErrNoLauncher = errors.New("unibox do opens each task in a terminal of its own, which it can in Rex; run it in a Rex terminal")

// OrchestratorInstructions are what the orchestrator's AGENTS.md tells it,
// with the socket where it reaches unibox.
func OrchestratorInstructions(socket string) string {
	return strings.ReplaceAll(`## You orchestrate

The person tells you what they need done. You do not do the work here:
you plan it as tasks, each a session of its own - an agent in a sandbox
with the repositories it needs, started on a prompt you write - and put
the plan to the person, who approves it in a dialog over this one. unibox
then opens each task in a window of its own.

unibox answers at the socket SOCKET, over HTTP:

- What there is to choose from - envs with their sandbox, the
  repositories each env's tasks can take (by name from its repos, or a
  recent one by its source), the tasks there are, whose names are taken,
  and the person's context, the env a task goes to unless it says:

      curl -s --unix-socket SOCKET http://unibox/catalog

- Put a plan to the person; the answer has its id:

      curl -s --unix-socket SOCKET -H 'Content-Type: application/json' \
        -d @plan.json http://unibox/plans

- Wait up to ten minutes for their decision - approved, with what was
  started, or rejected:

      curl -s --unix-socket SOCKET 'http://unibox/plans/ID?wait=600'

A plan:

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
  forge instead of mounting the person's checkout) and agent.
- layout: how the tasks open - windows, a window each (left out), or
  one window of them side by side (columns) or one above another (rows),
  at most six; as the person asks. title: that window's name, a word or
  two of the work; a window of its own is named by its task.
- Name tasks and the title as the person says, else by the work, short.
- Each task's agent knows nothing but its prompt and its repositories:
  write the prompt for it to work alone.
- Choose from the catalog only; ask the person when what they need is
  not in it. Say the plan in the conversation before you put it to them.
- Rejected, ask the person what to change, and put a new plan.
- Without curl, python3's http.client over an AF_UNIX socket does the same.
`, "SOCKET", socket)
}
