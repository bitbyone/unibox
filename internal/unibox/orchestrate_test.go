package unibox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tobola/unibox/internal/unibox/api"
)

func catalogFixture() Catalog {
	var c Catalog
	c.Context.Env = "dev"
	c.Envs = []CatalogEnv{
		{Name: "dev", Sandbox: "dev", Agent: "claude", Agents: []string{"claude", "copilot"}, Repos: map[string]CatalogRepo{"payments": {URL: "https://forge/payments.git"}, "ledger": {URL: "https://forge/ledger.git"}}, Recent: []CatalogRecent{{Source: "/home/me/tools"}}},
		{Name: "ops", Sandbox: "ops-box", Repos: map[string]CatalogRepo{"infra": {URL: "https://forge/infra.git"}}},
	}
	c.Tasks = []CatalogTask{{Name: "refunds", Sandbox: "dev", Env: "dev"}}
	return c
}

func ptr(s string) *string { return &s }

// sp is a planned task's spec in env dev, holding repos.
func sp(name string, repos ...SpecRepo) *RunSpec {
	return &RunSpec{Kind: RunSpecKind, Name: ptr(name), Env: "dev", Sandbox: ptr("dev"), Agent: ptr("claude"), Prompt: "x", Repos: append([]SpecRepo{}, repos...)}
}

func taken(repo, source, branch string) SpecRepo {
	return SpecRepo{Repo: repo, Source: source, Branch: SpecBranch{Name: branch}}
}

func made(repo, source, branch, from string) SpecRepo {
	return SpecRepo{Repo: repo, Source: source, Branch: SpecBranch{Name: branch, Create: true, From: ptr(from)}}
}

func paneOf(s *RunSpec) Block   { return Block{Type: BlockPane, Spec: s} }
func originOf(s *RunSpec) Block { return Block{Type: BlockOrigin, Spec: s} }
func tabOf(title string, b Block) Block {
	return Block{Type: BlockTab, Title: title, Children: []Block{b}}
}
func splitOf(direction string, sizes []int, children ...Block) Block {
	return Block{Type: BlockSplit, Direction: direction, Sizes: sizes, Children: children}
}
func planOf(blocks ...Block) Plan {
	if blocks == nil {
		blocks = []Block{}
	}
	return Plan{Kind: PlanSpecKind, Summary: "the work", Concerns: []string{}, Steps: []Step{}, Blocks: blocks}
}

func TestAPlanNamesOnlyWhatThePersonHas(t *testing.T) {
	t.Parallel()
	c := catalogFixture()
	ops := sp("infra-dns", taken("infra", SourceClone, "main"))
	ops.Env, ops.Sandbox = "ops", ptr("ops-box")
	good := planOf(originOf(sp("refunds-api", made("payments", SourceClone, "feat/refunds", "main"), taken("/home/me/tools", SourceMount, "main"))), tabOf("dns", paneOf(ops)))
	if err := c.CheckPlan(&good); err != nil {
		t.Fatal(err)
	}
	for want, change := range map[string]func(s *RunSpec){
		"is taken":                 func(s *RunSpec) { s.Name = ptr("refunds") },
		"lower case":               func(s *RunSpec) { s.Name = ptr("Refunds API") },
		"no env":                   func(s *RunSpec) { s.Env = "prod" },
		"no repository":            func(s *RunSpec) { s.Repos = []SpecRepo{taken("infra", SourceClone, "main")} },
		"is no branch name":        func(s *RunSpec) { s.Repos = []SpecRepo{taken("payments", SourceClone, "--force")} },
		"not env dev's":            func(s *RunSpec) { s.Sandbox = ptr("ops-box") },
		"no agent's name":          func(s *RunSpec) { s.Agent = ptr("rm -rf") },
		"has no agent codex":       func(s *RunSpec) { s.Agent = ptr("codex") },
		"says its agent":           func(s *RunSpec) { s.Agent = nil },
		"the branch it starts":     func(s *RunSpec) { s.Repos[0].Branch.From = nil },
		"takes null":               func(s *RunSpec) { s.Repos[0].Branch.Create = false },
		"only the forge's":         func(s *RunSpec) { s.Repos[0].Source = SourceMount },
		"source is clone or mount": func(s *RunSpec) { s.Repos[0].Source = "copy" },
		"held twice":               func(s *RunSpec) { s.Repos = append(s.Repos, s.Repos[0]) },
	} {
		s := sp("a", made("payments", SourceClone, "feat/x", "main"))
		change(s)
		p := planOf(originOf(s))
		if err := c.CheckPlan(&p); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	// The person's checkout a task mounts stays on its branch; cloned, it
	// takes any.
	shared := catalogFixture()
	shared.Tasks[0].Repos = []CatalogTaskRepo{{Name: "tools", Source: "/home/me/tools", Branch: "main", Mounted: true}}
	switched := planOf(originOf(sp("a", made("/home/me/tools", SourceMount, "feat/x", "main"))))
	if err := shared.CheckPlan(&switched); err == nil || !strings.Contains(err.Error(), "mounted by task refunds") {
		t.Errorf("a shared checkout switched: %v", err)
	}
	for _, ok := range []*RunSpec{
		sp("b", taken("/home/me/tools", SourceMount, "main")),
		sp("c", made("/home/me/tools", SourceClone, "feat/x", "main")),
	} {
		p := planOf(originOf(ok))
		if err := shared.CheckPlan(&p); err != nil {
			t.Errorf("%s: %v", ok.TaskName(), err)
		}
	}
	// Two tasks of a plan on one checkout share its branch, or clone.
	both := planOf(splitOf("columns", []int{50, 50}, originOf(sp("one", made("/home/me/tools", SourceMount, "feat/a", "main"))), paneOf(sp("two", made("/home/me/tools", SourceMount, "feat/b", "main")))))
	if err := c.CheckPlan(&both); err == nil || !strings.Contains(err.Error(), "mounted by task one") {
		t.Errorf("two branches of one checkout: %v", err)
	}
	both.Blocks[0].Children[1].Spec.Repos[0].Source = SourceClone
	if err := c.CheckPlan(&both); err != nil {
		t.Errorf("the second cloned: %v", err)
	}
	twice := planOf(splitOf("columns", []int{50, 50}, originOf(sp("a")), paneOf(sp("a"))))
	if err := c.CheckPlan(&twice); err == nil {
		t.Error("a name twice in a plan was taken")
	}
}

// TestAPlanIsATreeOfWhereTerminalsOpen: origin, the terminal asked in, is
// said once and never in what is new; a split splits origin or is in a
// tab; sizes add up; a session holds tabs.
func TestAPlanIsATreeOfWhereTerminalsOpen(t *testing.T) {
	t.Parallel()
	ten := []Block{}
	for i := range 10 {
		ten = append(ten, paneOf(sp(fmt.Sprintf("t%d", i))))
	}
	sizes := []int{10, 10, 10, 10, 10, 10, 10, 10, 10, 10}
	choice := func(children ...Block) Block { return Block{Type: BlockChoice, Children: children} }
	for want, p := range map[string]Plan{
		"nowhere to open":       planOf(paneOf(sp("a"))),
		"splits origin":         planOf(splitOf("columns", []int{50, 50}, paneOf(sp("a")), paneOf(sp("b")))),
		"never in a new tab":    planOf(tabOf("t", originOf(nil))),
		"said once":             planOf(originOf(sp("a")), splitOf("columns", []int{50, 50}, originOf(nil), paneOf(sp("b")))),
		"add up to 100":         planOf(splitOf("columns", []int{60, 30}, originOf(nil), paneOf(sp("a")))),
		"columns or rows":       planOf(splitOf("diagonal", []int{50, 50}, originOf(nil), paneOf(sp("a")))),
		"at most 9":             planOf(tabOf("t", splitOf("columns", sizes, ten...))),
		"two blocks or more":    planOf(choice(originOf(sp("a")))),
		"holds origin, or none": planOf(choice(originOf(sp("a")), tabOf("t", paneOf(sp("b"))))),
		"tabs alone":            planOf(Block{Type: BlockSession, Name: "s", Children: []Block{paneOf(sp("a"))}}),
		"concerns[0]":           {Kind: PlanSpecKind, Summary: "s", Concerns: []string{""}, Blocks: []Block{originOf(sp("a"))}},
		"does nothing":          planOf(),
	} {
		if err := p.CheckTree(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	// Two beside each other here, and two stacked next to them; a tab;
	// a session.
	good := planOf(
		splitOf("columns", []int{34, 33, 33}, originOf(sp("a")), paneOf(sp("b")), splitOf("rows", []int{50, 50}, paneOf(sp("c")), paneOf(sp("d")))),
		tabOf("docs", paneOf(sp("e"))),
		Block{Type: BlockSession, Name: "spike", Children: []Block{tabOf("spike", paneOf(sp("f")))}},
	)
	if err := good.CheckTree(); err != nil {
		t.Fatal(err)
	}
	if len(good.Specs()) != 6 || good.InPlace().TaskName() != "a" || !good.Opens() {
		t.Fatalf("%v", good.Specs())
	}
	// Picked, a choice is the block of it the person picked.
	picked := planOf(choice(originOf(sp("a")), originOf(sp("b"))))
	if err := picked.CheckTree(); err != nil {
		t.Fatal(err)
	}
	picked.Choose(1)
	if picked.Choice() != nil || picked.InPlace().TaskName() != "b" || picked.Opens() {
		t.Fatalf("%+v", picked.Blocks)
	}
}

// TestASpecSaysEveryField: a spec lacking a field, saying one there is
// not, or null where null is no value, is refused; one unibox writes
// reads back as it was.
func TestASpecSaysEveryField(t *testing.T) {
	t.Parallel()
	s := sp("refunds", made("payments", SourceClone, "feat/refunds", "main"))
	if got, err := ReadRunSpec([]byte(s.JSON())); err != nil || got.JSON() != s.JSON() {
		t.Fatalf("%v %s", err, got.JSON())
	}
	var full map[string]any
	_ = json.Unmarshal([]byte(s.JSON()), &full)
	for want, change := range map[string]func(m map[string]any){
		"model is missing": func(m map[string]any) { delete(m, "model") },
		"env is null":      func(m map[string]any) { m["env"] = nil },
		"run is no field":  func(m map[string]any) { m["run"] = "rm -rf /" },
		"from is missing": func(m map[string]any) {
			delete(m["repos"].([]any)[0].(map[string]any)["branch"].(map[string]any), "from")
		},
		"kind is unibox.run": func(m map[string]any) { m["kind"] = "unibox.run/v0" },
	} {
		var m map[string]any
		_ = json.Unmarshal([]byte(s.JSON()), &m)
		change(m)
		data, _ := json.Marshal(m)
		if _, err := ReadRunSpec(data); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	p := planOf(splitOf("columns", []int{50, 50}, originOf(nil), paneOf(s)))
	data, _ := json.Marshal(p)
	if got, err := ReadPlan(data); err != nil || len(got.Specs()) != 1 || got.Origin() == nil || got.InPlace() != nil {
		t.Fatalf("%v %s", err, data)
	}
	if _, err := ReadPlan([]byte(strings.Replace(string(data), `"spec":{`, `"spec":null,"x":{`, 1))); err == nil {
		t.Fatal("a pane of no task")
	}
	if _, err := ReadPlan([]byte(`{"kind":"unibox.plan/v1","summary":"s","concerns":[],"steps":[],"blocks":[{"type":"origin"}]}`)); err == nil || !strings.Contains(err.Error(), "spec is missing") {
		t.Fatalf("%v", err)
	}
}

// TestASpecMaySayTheTasksFilesAndAPlanMayNot: a program hands a task files
// of its own; a plan an agent wrote gets none of the person's.
func TestASpecMaySayTheTasksFilesAndAPlanMayNot(t *testing.T) {
	t.Parallel()
	s := sp("refunds")
	s.Files = ptr(t.TempDir())
	got, err := ReadRunSpec([]byte(s.JSON()))
	if err != nil || got.Request().Files != *s.Files {
		t.Fatalf("%v %+v", err, got.Request())
	}
	data, _ := json.Marshal(planOf(paneOf(s)))
	if _, err := ReadPlan(data); err == nil || !strings.Contains(err.Error(), "files is no field") {
		t.Fatalf("%v", err)
	}
	for _, bad := range []string{"skills", filepath.Join(*s.Files, "gone")} {
		s.Files = &bad
		if _, err := ReadRunSpec([]byte(s.JSON())); err == nil || !strings.Contains(err.Error(), "files is a directory") {
			t.Fatalf("%s: %v", bad, err)
		}
	}
}

// TestASpecIsARequestAsRunsFlagsWouldSay: each repository cloned or
// mounted, its branch its own and made on the forge from where it starts;
// a task resumed is found by its name.
func TestASpecIsARequestAsRunsFlagsWouldSay(t *testing.T) {
	t.Parallel()
	s := sp("mixed", made("api", SourceClone, "feat/x", "develop"), taken("/home/me/web", SourceMount, "main"))
	req := s.Request()
	want := []RepoInput{{Source: "api", Branch: "feat/x", Clone: true, Push: true, Base: "develop"}, {Source: "/home/me/web", Branch: "main"}}
	if req.Task != "mixed" || req.Env != "dev" || req.Sandbox != "dev" || req.Agent != "claude" || !req.Mount || req.Prompt != "x" || !slices.Equal(req.Repositories, want) {
		t.Fatalf("%+v", req)
	}
	if req := sp("notes").Request(); !req.Bare {
		t.Fatalf("no repository is a bare task: %+v", req)
	}
	resumed := sp("refunds")
	resumed.Resume = true
	if req := resumed.Request(); req.Task != "refunds" || req.Env != "" || req.Agent != "claude" || len(req.Repositories) != 0 {
		t.Fatalf("%+v", req)
	}
	if got := s.Command(); !slices.Equal(got, []string{"run", "--spec", s.JSON(), "--hold"}) {
		t.Fatalf("%q", got)
	}
}

type fakeLauncher struct {
	mu             sync.Mutex
	opened, beside [][]string
}

func (f *fakeLauncher) Name() string { return "fake" }
func (f *fakeLauncher) Here() string { return "terminal:asker" }

func (f *fakeLauncher) Open(_ context.Context, o Opening, nodes []Node) []error {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	var walk func(nodes []Node)
	walk = func(nodes []Node) {
		for _, node := range nodes {
			if node.Terminal != nil {
				f.opened = append(f.opened, node.Terminal.Command)
				n++
			}
			walk(node.Children)
		}
	}
	walk(nodes)
	return make([]error, n)
}
func (f *fakeLauncher) Dialog(_ context.Context, command []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.beside = append(f.beside, command)
	return nil
}

func TestAnAgentProposesAndOnlyThePersonDecides(t *testing.T) {
	t.Parallel()
	launcher := &fakeLauncher{}
	paths := Paths{Config: t.TempDir()}
	br := &Broker{Paths: paths, Launcher: launcher, Unibox: "/bin/unibox", From: "refunds", Sandbox: "dev", Catalog: func() (Catalog, error) { return catalogFixture(), nil }}
	validated := 0
	br.Validate = func(_ context.Context, data []byte) (SpecValidation, error) {
		validated++
		return SpecValidation{Kind: PlanSpecKind, Ready: true, Tasks: []TaskValidation{}}, nil
	}
	dir, err := br.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer br.Close()
	guest := UnixClient(filepath.Join(dir, GuestSocket))
	call := func(method, route, body string) (int, Plan) {
		t.Helper()
		req, _ := http.NewRequest(method, "http://unibox"+route, strings.NewReader(body))
		resp, err := guest.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var p Plan
		_ = json.NewDecoder(resp.Body).Decode(&p)
		return resp.StatusCode, p
	}
	resp, err := guest.Get("http://unibox/catalog")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("%v %v", resp, err)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	resp.Body.Close()
	if !strings.Contains(buf.String(), `"payments"`) {
		t.Fatal(buf.String())
	}
	body := func(p Plan) string {
		data, _ := json.Marshal(p)
		return string(data)
	}
	if status, _ := call(http.MethodPost, "/plans", body(planOf(tabOf("a", paneOf(sp("a", taken("infra", SourceClone, "main"))))))); status != http.StatusUnprocessableEntity {
		t.Fatalf("a plan of another env's repository: %d", status)
	}
	if status, _ := call(http.MethodPost, "/plans", strings.Replace(body(planOf(tabOf("a", paneOf(sp("a"))))), `"summary"`, `"run":"rm -rf /","summary"`, 1)); status != http.StatusUnprocessableEntity {
		t.Fatalf("a field unibox does not know: %d", status)
	}
	// Origin is the asking session's terminal, where its agent runs.
	if status, _ := call(http.MethodPost, "/plans", body(planOf(originOf(sp("a"))))); status != http.StatusUnprocessableEntity {
		t.Fatalf("a task in the agent's own terminal: %d", status)
	}
	// A plan is checked without being put to the person.
	if status, _ := call(http.MethodPost, "/validate", body(planOf(tabOf("refunds", paneOf(sp("refunds-api")))))); status != http.StatusOK || validated != 1 || len(launcher.beside) != 0 {
		t.Fatalf("validate: %d, %d checked, %d asked", status, validated, len(launcher.beside))
	}
	if status, _ := call(http.MethodPost, "/validate", body(planOf(originOf(sp("a"))))); status != http.StatusUnprocessableEntity || validated != 1 {
		t.Fatalf("validate a task in the agent's own terminal: %d", status)
	}
	status, p := call(http.MethodPost, "/plans", body(planOf(tabOf("refunds", paneOf(sp("refunds-api", taken("payments", SourceClone, "main")))))))
	if status != http.StatusAccepted || p.Status != "pending" || p.ID == "" {
		t.Fatalf("%d %+v", status, p)
	}
	if len(launcher.beside) != 1 || !slices.Equal(launcher.beside[0], []string{"/bin/unibox", "plan", p.ID, "--dialog"}) {
		t.Fatalf("%q", launcher.beside)
	}
	// It waits in the host's files, where the person decides it.
	pending, err := paths.PendingPlans()
	if err != nil || len(pending) != 1 || pending[0].From != "refunds" || pending[0].Sandbox != "dev" || pending[0].Terminal != "terminal:asker" {
		t.Fatalf("%+v %v", pending, err)
	}
	// The guest's socket decides nothing.
	if status, _ := call(http.MethodPost, "/plans/"+p.ID+"/approve", ""); status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
		t.Fatalf("the guest approved its plan: %d", status)
	}
	if len(launcher.opened) != 0 {
		t.Fatal("started before the person decided")
	}
	waited := make(chan Plan)
	go func() {
		_, p := call(http.MethodGet, "/plans/"+p.ID+"?wait=30", "")
		waited <- p
	}()
	if err := paths.DecidePlan(p.ID, "approved", []string{"refunds-api: started in Rex"}); err != nil {
		t.Fatal(err)
	}
	if got := <-waited; got.Status != "approved" || len(got.Results) != 1 {
		t.Fatalf("%+v", got)
	}
	if err := paths.DecidePlan(p.ID, "rejected", nil); err == nil {
		t.Fatal("decided twice")
	}
	if pending, _ := paths.PendingPlans(); len(pending) != 0 {
		t.Fatalf("%+v", pending)
	}
	// Another session's plan is not this one's to read.
	other := StoredPlan{Plan: Plan{ID: "0badc0de", Status: "pending"}, From: "ledger", Created: time.Now()}
	if err := paths.SavePlan(other); err != nil {
		t.Fatal(err)
	}
	if status, _ := call(http.MethodGet, "/plans/0badc0de", ""); status != http.StatusNotFound {
		t.Fatalf("read another session's plan: %d", status)
	}
}

func TestEveryAgentIsToldOfOtherTasksInItsOwnInstructions(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	file := filepath.Join(home, ".claude", "CLAUDE.md")
	write(t, file, "# Mine\n\nKeep this.\n")
	script := homeInstructionsScript(Quote(file), "## Starting other unibox tasks")
	for range 2 {
		if out, err := exec.Command("sh", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("%s %v", out, err)
		}
	}
	got, _ := os.ReadFile(file)
	if !strings.HasPrefix(string(got), "# Mine\n\nKeep this.\n") || strings.Count(string(got), homeMark) != 1 || !strings.Contains(string(got), "## Starting other unibox tasks\n"+homeEnd) {
		t.Fatalf("%s", got)
	}
}

func TestAnAgentStartsOnAFirstMessageAsItTakesOne(t *testing.T) {
	t.Parallel()
	for id, want := range map[string][]string{"claude": {"hi"}, "codex": {"hi"}, "copilot": {"-i", "hi"}, "opencode": {"--prompt", "hi"}, "unknown": {"hi"}} {
		if got := FindAgent(id).PromptArgs("hi"); !slices.Equal(got, want) {
			t.Errorf("%s: %q", id, got)
		}
	}
}

func TestASessionIsToldMoreAndStartsOnAPrompt(t *testing.T) {
	m, _ := managerFixture(t)
	bin := t.TempDir()
	seen := filepath.Join(t.TempDir(), "agent")
	// claude in the guest says what it was started with and what AGENTS.md
	// told it.
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte("#!/bin/sh\n{ printf '%s\\n' \"$@\"; cat AGENTS.md; echo \"socket $UNIBOX_SOCKET\"; cat \"${CLAUDE_CONFIG_DIR:-$HOME/.claude}/CLAUDE.md\"; } > "+Quote(seen)+"\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	done := false
	req := Request{Sandbox: "dev", Task: "calm-otter-orchestrate", Bare: true, Remove: true, New: true, Prompt: "plan the refunds", Model: "haiku",
		BeforeSession: func(ctx context.Context, b api.Sandbox, task api.Task) (SessionExtra, error) {
			return SessionExtra{Instructions: "## You orchestrate\n\nAsk unibox.", Home: "## Starting other unibox tasks", Env: []string{"UNIBOX_SOCKET=/work/x/.unibox/unibox.sock"}, Done: func() { done = true }}, nil
		}}
	if err := m.Run(ctx, req, strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(seen)
	if !strings.Contains(string(got), "--model\nhaiku\n") || !strings.Contains(string(got), "plan the refunds\n") || !strings.Contains(string(got), "## You orchestrate") || !strings.Contains(string(got), instructionsMark) ||
		!strings.Contains(string(got), "/work/x/.unibox/unibox.sock\n") || !strings.Contains(string(got), "## Starting other unibox tasks\n"+homeEnd) {
		t.Fatalf("%s", got)
	}
	if !done {
		t.Fatal("what the session was given was not taken back")
	}
	if b, err := m.sandbox("dev"); err != nil || len(b.Tasks) != 0 {
		t.Fatalf("the task stayed: %+v %v", b.Tasks, err)
	}
}

func TestRexOpensAPlansTree(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(t.TempDir(), "calls")
	// rex answers each block it makes by a number of its own.
	mustWriteExecutable(t, filepath.Join(dir, "rex"), []byte(`#!/bin/sh
printf '%s\n' "$*" >> `+Quote(log)+`
n=$(grep -c '^run\|^new' `+Quote(log)+`)
case "$1" in
run) echo "{\"window_id\":\"window:$n\",\"block_ids\":[\"block:$n\"]}" ;;
new) echo "{\"session_id\":\"session:s\",\"initial_windows\":[{\"window_id\":\"window:$n\",\"block_ids\":[\"block:$n\"]}]}" ;;
esac
`))
	pane := func(name string) Node {
		return Node{Type: BlockPane, Terminal: &Terminal{name, []string{"u", name}}}
	}
	split := func(direction string, sizes []int, children ...Node) Node {
		return Node{Type: BlockSplit, Direction: direction, Sizes: sizes, Children: children}
	}
	origin := Node{Type: BlockOrigin}
	r := rexLauncher{rex: filepath.Join(dir, "rex"), block: "block:me"}
	open := func(r rexLauncher, o Opening, nodes ...Node) string {
		t.Helper()
		_ = os.Remove(log)
		if errs := r.Open(context.Background(), o, nodes); slices.ContainsFunc(errs, func(e error) bool { return e != nil }) {
			t.Fatal(errs)
		}
		got, _ := os.ReadFile(log)
		return string(got)
	}
	// Beside the person's terminal, and two stacked next to it: Rex goes
	// to the first as it makes it, the others open behind it.
	if got := open(r, Opening{Dir: "/start"}, split("columns", []int{50, 50}, origin, split("rows", []int{50, 50}, pane("b"), pane("c")))); got != ""+
		"run --shell=none --json --label b --cwd /start -b block:me --split=right --ratio 50 -- u b\n"+
		"run --shell=none --json --label c --cwd /start -b block:1 --split=below --ratio 50 --focus=false -- u c\n" {
		t.Fatalf("beside origin: %s", got)
	}
	// Origin in the middle: what is after it splits right of the whole,
	// what is before left of what remains; running a task, origin keeps
	// the person's eyes. Asked from another terminal, origin is that one.
	if got := open(r, Opening{Busy: true, Terminal: "block:asker"}, split("columns", []int{25, 50, 25}, pane("a"), origin, pane("c"))); got != ""+
		"run --shell=none --json --label c -b block:asker --split=right --ratio 25 --focus=false -- u c\n"+
		"run --shell=none --json --label a -b block:asker --split=left --ratio 33 --focus=false -- u a\n" {
		t.Fatalf("origin in the middle: %s", got)
	}
	// A tab named by its title, its three columns alike.
	if got := open(r, Opening{}, Node{Type: BlockTab, Title: "docs", Children: []Node{split("columns", []int{34, 33, 33}, pane("a"), pane("b"), pane("c"))}}); got != ""+
		"run --shell=none --json --label a -- u a\n"+
		"window rename window:1 docs\n"+
		"run --shell=none --json --label b -b block:1 --split=right --ratio 66 --focus=false -- u b\n"+
		"run --shell=none --json --label c -b block:2 --split=right --ratio 50 --focus=false -- u c\n" {
		t.Fatalf("a tab: %s", got)
	}
	// A new session, its first tab holding the first, shown.
	if got := open(r, Opening{}, Node{Type: BlockSession, Name: "work", Children: []Node{
		{Type: BlockTab, Title: "one", Children: []Node{pane("a")}},
		{Type: BlockTab, Title: "two", Children: []Node{pane("b")}},
	}}); got != ""+
		"new work --window one --json --shell=none -- u a\n"+
		"api call -s session:s session.set_block_label {\"block_id\":\"block:1\",\"label\":\"a\"}\n"+
		"run --shell=none --json --label b -s session:s --focus=false -- u b\n"+
		"window rename window:2 two\n"+
		"do session.select session_id=session:s\n"+
		"focus -s session:s block:1\n" {
		t.Fatalf("a new session: %s", got)
	}
	// Outside Rex there is no terminal of the person's to split, and tabs
	// open in a session of their own.
	outside := rexLauncher{rex: r.rex, outside: true}
	_ = os.Remove(log)
	errs := outside.Open(context.Background(), Opening{}, []Node{split("columns", []int{50, 50}, origin, pane("a")), {Type: BlockTab, Title: "docs", Children: []Node{pane("b")}}})
	if errs[0] == nil || errs[1] != nil {
		t.Fatalf("%v", errs)
	}
	if got, _ := os.ReadFile(log); !strings.HasPrefix(string(got), "new docs --window docs ") {
		t.Fatalf("outside: %s", got)
	}
}

func TestRexAsksInADialogOverTheSession(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(t.TempDir(), "calls")
	mustWriteExecutable(t, filepath.Join(dir, "rex"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> "+Quote(log)+"\n[ \"$1\" = run ] && echo block:new\n"))
	r := rexLauncher{rex: filepath.Join(dir, "rex"), block: "block:task"}
	if err := r.Dialog(context.Background(), []string{"u", "approve-plan"}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(log)
	want := "run --split=below --label unibox --shell=none -b block:task -- u approve-plan\n" +
		"api call -s block:task session.float_block {\"block_id\":\"block:new\",\"bounds\":[0.1,0.08,0.8,0.8]}\n"
	if string(got) != want {
		t.Fatalf("%s", got)
	}
}

func TestWhatAnAgentIsToldNamesNoTerminal(t *testing.T) {
	t.Parallel()
	// The plan is a contract of sessions, windows and splits in general;
	// the launcher alone knows the terminal it opens them in.
	c := catalogFixture()
	for name, text := range map[string]string{
		"plan format":   PlanFormat,
		"task format":   TaskPlanFormat,
		"orchestrator":  OrchestratorInstructions,
		"other tasks":   TaskSpawnInstructions,
		"headless plan": planPrompt(c, PlanRequest{Request: "x"}, nil),
	} {
		for _, word := range []string{"Rex", "rex ", "herdr", "tmux"} {
			if strings.Contains(text, word) {
				t.Errorf("%s names %q", name, word)
			}
		}
	}
}

func TestRexIsFoundInItOrBesideIt(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PATH", bin)
	t.Setenv("REX_SERVER", "")
	t.Setenv("REX_BLOCK", "")
	if l := FindLauncher(); l != nil {
		t.Fatalf("found %v without rex", l)
	}
	mustWriteExecutable(t, filepath.Join(bin, "rex"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> "+Quote(log)+"\necho '{\"session_id\":\"session:s\",\"initial_windows\":[{\"block_ids\":[\"block:1\"]}],\"block_ids\":[\"block:2\"]}'\n"))
	// Installed but not in it: a session of its own, and no dialog.
	l := FindLauncher()
	if l == nil {
		t.Fatal("rex installed was not found")
	}
	if err := l.Dialog(context.Background(), []string{"u"}); err == nil {
		t.Fatal("a dialog outside Rex")
	}
	tab := []Node{{Type: BlockTab, Title: "refunds", Children: []Node{{Type: BlockPane, Terminal: &Terminal{"a", []string{"u"}}}}}}
	l.Open(context.Background(), Opening{}, tab)
	if got, _ := os.ReadFile(log); !strings.HasPrefix(string(got), "new refunds ") {
		t.Fatalf("%s", got)
	}
	// In it, the session in use.
	t.Setenv("REX_SERVER", "unix:///x")
	t.Setenv("REX_BLOCK", "block:me")
	_ = os.Remove(log)
	FindLauncher().Open(context.Background(), Opening{}, tab)
	if got, _ := os.ReadFile(log); !strings.HasPrefix(string(got), "run ") {
		t.Fatalf("%s", got)
	}
}

func TestACheckoutIsMountedInAnyEnvButClonedInItsOwn(t *testing.T) {
	t.Parallel()
	c := catalogFixture()
	c.Checkouts = []string{"/home/me/unagit"}
	tooling := sp("tooling", taken("/home/me/unagit", SourceMount, "main"), taken("infra", SourceClone, "main"))
	tooling.Env, tooling.Sandbox = "ops", ptr("ops-box")
	mounted := planOf(originOf(tooling))
	if err := mounted.check(c); err != nil {
		t.Fatal(err)
	}
	// Cloned, it is the forge's, which env ops may not reach.
	tooling.Repos[0].Source = SourceClone
	if err := mounted.check(c); err == nil || !strings.Contains(err.Error(), "no repository") {
		t.Fatalf("%v", err)
	}
}

func TestTheCatalogHoldsThePersonsCheckouts(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	if err := m.Paths.State(func(s *State) error {
		s.Recent = append(s.Recent, RecentRepo{Env: "dev", Path: "/home/me/unagit"}, RecentRepo{Env: "dev", URL: "https://forge/x.git"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	c, err := m.Catalog("dev", "dev", "")
	if err != nil || !slices.Equal(c.Checkouts, []string{"/home/me/unagit"}) {
		t.Fatalf("%v %q", err, c.Checkouts)
	}
}

// TestTheCatalogMarksTheTasksOfHere: asked from a checkout, the catalog
// says where that is and marks the tasks that hold it on its branch, with
// their agent and when they were made.
func TestTheCatalogMarksTheTasksOfHere(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "feature/skeleton"}, {"remote", "add", "origin", "git@forge.example.com:team/audit-log.git"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	// A mounted checkout is kept as git names its top, as here is read.
	here := PlaceOf(context.Background(), dir)
	created := time.Now().UTC()
	if err := m.Paths.State(func(s *State) error {
		s.Sandboxes["dev"] = api.Sandbox{Name: "dev", Env: "dev", Tasks: []api.Task{
			{ID: "audit-log", Agent: "copilot", Created: created, Repositories: []api.Repository{{HostPath: here.Dir, Mounted: true, Branch: "feature/skeleton"}}},
			{ID: "ledger", Repositories: []api.Repository{{URL: "https://forge.example.com/team/ledger.git", Branch: "feature/skeleton"}}},
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if here.Branch != "feature/skeleton" || !strings.Contains(here.Remote, "audit-log") {
		t.Fatalf("the place: %+v", here)
	}
	c, err := m.CatalogAt("dev", "dev", "", here)
	if err != nil {
		t.Fatal(err)
	}
	if c.Context.Here == nil || c.Context.Here.Dir != here.Dir {
		t.Fatalf("the context says no here: %+v", c.Context)
	}
	for _, task := range c.Tasks {
		if want := task.Name == "audit-log"; task.Here != want {
			t.Errorf("%s here %v", task.Name, task.Here)
		}
	}
	if c.Tasks[0].Agent != "copilot" || !c.Tasks[0].Created.Equal(created) {
		t.Fatalf("%+v", c.Tasks[0])
	}
}

func (p *Plan) check(c Catalog) error { return c.CheckPlan(p) }

// TestAPlanningAgentChecksItsPlanButPutsNone: the socket of an agent
// planning for unibox do checks a plan - origin there is the person's
// terminal - and takes none to put to the person.
func TestAPlanningAgentChecksItsPlanButPutsNone(t *testing.T) {
	t.Parallel()
	br := &Broker{Paths: Paths{Config: t.TempDir()}, Planning: true, Catalog: func() (Catalog, error) { return catalogFixture(), nil },
		Validate: func(context.Context, []byte) (SpecValidation, error) { return SpecValidation{Ready: true}, nil }}
	dir, err := br.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer br.Close()
	guest := UnixClient(filepath.Join(dir, GuestSocket))
	data, _ := json.Marshal(planOf(originOf(sp("a"))))
	for route, want := range map[string]int{"/validate": http.StatusOK, "/plans": http.StatusForbidden} {
		resp, err := guest.Post("http://unibox"+route, "application/json", bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s: %d", route, resp.StatusCode)
		}
	}
}

// TestEachAgentIsToldTheContractAsItStands: the agent planning for
// unibox do may run a task in origin, the person's terminal, and is told
// its socket's calls; a task's agent, whose own terminal origin is, never
// is shown a task in it, nor here, which its catalog lacks. A session is
// a terminal's alone.
func TestEachAgentIsToldTheContractAsItStands(t *testing.T) {
	t.Parallel()
	do := planPrompt(catalogFixture(), PlanRequest{Request: "x", Socket: "/tmp/s"}, nil)
	for _, want := range []string{`{"type": "origin", "spec": SPEC}`, "here true", "http://unibox/catalog", "http://unibox/validate", "takes no plan to put"} {
		if !strings.Contains(do, want) {
			t.Errorf("unibox do's agent is not told %q", want)
		}
	}
	for _, never := range []string{`{"type": "origin", "spec": SPEC}`, "here true", "context's here", "redefines"} {
		if strings.Contains(TaskSpawnInstructions, never) {
			t.Errorf("a task's agent is told %q", never)
		}
	}
	for name, text := range map[string]string{"do": do, "task": TaskSpawnInstructions, "orchestrator": OrchestratorInstructions} {
		if strings.Contains(text, "session of its own") {
			t.Errorf("%s calls a task a session", name)
		}
	}
}

// TestASocketResolvesAndIndexesARepository: an agent asks of an address,
// and indexes one, as unibox answers; a body of anything else is refused.
func TestASocketResolvesAndIndexesARepository(t *testing.T) {
	t.Parallel()
	indexed := []IndexRequest{}
	br := &Broker{Paths: Paths{Config: t.TempDir()}, Catalog: func() (Catalog, error) { return catalogFixture(), nil },
		Resolve: func(_ context.Context, source string) (Resolution, error) {
			return Resolution{Source: source, URL: source, Reachable: true}, nil
		},
		Index: func(_ context.Context, r IndexRequest) (Indexed, error) {
			indexed = append(indexed, r)
			return Indexed{Name: "notes", URL: r.URL, Env: "dev", Added: true}, nil
		}}
	dir, err := br.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer br.Close()
	guest := UnixClient(filepath.Join(dir, GuestSocket))
	post := func(route, body string) (int, string) {
		t.Helper()
		resp, err := guest.Post("http://unibox"+route, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		got, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(got)
	}
	if status, got := post("/resolve", `{"source":"https://forge/team/notes.git"}`); status != http.StatusOK || !strings.Contains(got, `"reachable": true`) {
		t.Fatalf("%d %s", status, got)
	}
	if status, got := post("/repos", `{"name":null,"url":"https://forge/team/notes.git","description":"notes"}`); status != http.StatusOK || !strings.Contains(got, `"name": "notes"`) || len(indexed) != 1 {
		t.Fatalf("%d %s", status, got)
	}
	for route, body := range map[string]string{"/resolve": `{"url":"x"}`, "/repos": `{"url":"x","run":"rm"}`} {
		if status, _ := post(route, body); status != http.StatusBadRequest {
			t.Errorf("%s %s: %d", route, body, status)
		}
	}
	// A task's agent indexes for a plan of its own, at once; unibox do's,
	// in the plan it answers.
	do := planPrompt(catalogFixture(), PlanRequest{Request: "x", Socket: "/tmp/s"}, nil)
	for _, want := range []string{"http://unibox/resolve", "http://unibox/repos", "POST /resolve", "no step that\n  indexes", "nothing for work you do here yourself", `"sources"`} {
		if !strings.Contains(TaskSpawnInstructions, want) {
			t.Errorf("a task's agent is not told %q", want)
		}
	}
	for _, want := range []string{"http://unibox/resolve", "plan a step\n  that indexes it", "api/v4/groups", `"sources"`} {
		if !strings.Contains(do, want) {
			t.Errorf("unibox do's agent is not told %q", want)
		}
	}
	if strings.Contains(do, "http://unibox/repos") {
		t.Error("unibox do's agent is told to index at once")
	}
}

// TestAPlanIndexesAndDescribesBeforeItOpens: a plan may be steps alone,
// each a spec of its own kind; what a step indexes is a name the env lacks
// of an address it lacks, which the plan's tasks hold cloned and a later
// step describes.
func TestAPlanIndexesAndDescribesBeforeItOpens(t *testing.T) {
	t.Parallel()
	c := catalogFixture()
	index := func() Step {
		return Step{Index: &IndexSpec{Kind: IndexSpecKind, Env: "dev", Name: "notes", URL: "https://forge/team/notes.git"}}
	}
	describe := func(repos ...string) Step {
		return Step{Describe: &DescribeSpec{Kind: DescribeSpecKind, Env: "dev", Repos: repos}}
	}
	only := planOf()
	only.Steps = []Step{index(), describe("notes", "payments")}
	if err := c.CheckPlan(&only); err != nil {
		t.Fatal(err)
	}
	held := planOf(originOf(sp("notes-work", taken("notes", SourceClone, "main"))))
	held.Steps = []Step{index()}
	if err := c.CheckPlan(&held); err != nil {
		t.Fatal(err)
	}
	if got := held.Indexed(held.Specs()[0]); got.Repos[0].Repo != "https://forge/team/notes.git" {
		t.Fatalf("a repository the plan indexes is checked by its address: %+v", got.Repos)
	}
	for want, change := range map[string]func(p *Plan){
		"a repository payments": func(p *Plan) { p.Steps[0].Index.Name = "payments" },
		"as payments already":   func(p *Plan) { p.Steps[0].Index.URL = "https://forge/payments" },
		"no env":                func(p *Plan) { p.Steps[0].Index.Env = "prod" },
		"indexed twice":         func(p *Plan) { p.Steps = append(p.Steps, index()) },
		"no forge's address":    func(p *Plan) { p.Steps[0].Index.URL = "/home/me/notes" },
		"nor does an earlier":   func(p *Plan) { p.Steps = []Step{describe("notes"), index()} },
		"has no agent codex":    func(p *Plan) { p.Steps[1].Describe.Agent = ptr("codex") },
		"which is cloned":       func(p *Plan) { p.Blocks = []Block{originOf(sp("w", taken("notes", SourceMount, "main")))} },
	} {
		p := planOf()
		p.Steps = []Step{index(), describe("notes")}
		change(&p)
		if err := c.CheckPlan(&p); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	// A step is a spec of its own, read alone as in a plan.
	data, _ := json.Marshal(only)
	if got, err := ReadPlan(data); err != nil || got.Steps[0].Index == nil || got.Steps[1].Describe == nil {
		t.Fatalf("%v %s", err, data)
	}
	if _, err := ReadPlan([]byte(strings.Replace(string(data), `,"description":null`, "", 1))); err == nil || !strings.Contains(err.Error(), "description is missing") {
		t.Fatalf("%v", err)
	}
	step, _ := json.Marshal(only.Steps[0])
	if got, err := ReadIndexSpec(step); err != nil || got.Name != "notes" {
		t.Fatalf("%v %s", err, step)
	}
	step, _ = json.Marshal(only.Steps[1])
	if got, err := ReadDescribeSpec(step); err != nil || len(got.Repos) != 2 {
		t.Fatalf("%v %s", err, step)
	}
	if _, err := ReadIndexSpec([]byte(`{"kind":"unibox.index/v1","env":"dev","name":"x","url":"https://forge/x.git"}`)); err == nil {
		t.Fatal("an index spec of no description")
	}
}

// TestAStepAddsRepositoriesToATaskThereIs: a task there is takes a
// repository it does not hold, of its env or indexed a step before, each
// cloned or mounted on its own branch, as task add-repo would.
func TestAStepAddsRepositoriesToATaskThereIs(t *testing.T) {
	t.Parallel()
	c := catalogFixture()
	c.Tasks[0].Repos = []CatalogTaskRepo{{Name: "ledger", Source: "ledger"}}
	add := func(task string, repos ...SpecRepo) Step {
		return Step{Add: &AddSpec{Kind: AddSpecKind, Task: task, Repos: repos}}
	}
	p := planOf()
	p.Steps = []Step{
		{Index: &IndexSpec{Kind: IndexSpecKind, Env: "dev", Name: "notes", URL: "https://forge/team/notes.git"}},
		add("refunds", taken("payments", SourceClone, "main"), made("notes", SourceClone, "feat/x", "main")),
	}
	if err := c.CheckPlan(&p); err != nil {
		t.Fatal(err)
	}
	for want, step := range map[string]Step{
		"no task audit":              add("audit", taken("payments", SourceClone, "main")),
		"holds ledger already":       add("refunds", taken("ledger", SourceClone, "main")),
		"has no repository \"nope\"": add("refunds", taken("nope", SourceClone, "main")),
		"only the forge's":           add("refunds", taken("payments", SourceMount, "main")),
		"repos says what to add":     add("refunds"),
	} {
		p := planOf()
		p.Steps = []Step{step}
		if err := c.CheckPlan(&p); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	req := p.Steps[1].Add.Request()
	want := []RepoInput{{Source: "payments", Branch: "main", Clone: true}, {Source: "notes", Branch: "feat/x", Clone: true, Push: true, Base: "main"}}
	if req.Task != "refunds" || req.Mount || !req.Clone || !slices.Equal(req.Repositories, want) {
		t.Fatalf("%+v", req)
	}
	data, _ := json.Marshal(p.Steps[1])
	if got, err := ReadAddSpec(data); err != nil || got.Task != "refunds" {
		t.Fatalf("%v %s", err, data)
	}
	if _, err := ReadAddSpec([]byte(strings.Replace(string(data), `"task":"refunds",`, "", 1))); err == nil || !strings.Contains(err.Error(), "task is missing") {
		t.Fatalf("%v", err)
	}
	for _, want := range []string{AddSpecKind + " for\n    $UNIBOX_TASK", RemoveSpecKind + " for\n    $UNIBOX_TASK", "never through\n  unibox", "never use it unasked", "Still\n  pending after"} {
		if !strings.Contains(TaskSpawnInstructions, want) {
			t.Errorf("a task's agent is not told %q", want)
		}
	}
}

// TestAPlanPutSaysHowThePersonIsAsked: in a dialog where one opens, else
// waiting for unibox plan, which the agent is told to say; a plan still
// waiting when its session ends is rejected.
func TestAPlanPutSaysHowThePersonIsAsked(t *testing.T) {
	t.Parallel()
	paths := Paths{Config: t.TempDir()}
	br := &Broker{Paths: paths, From: "refunds", Sandbox: "dev", Catalog: func() (Catalog, error) { return catalogFixture(), nil }}
	dir, err := br.Start()
	if err != nil {
		t.Fatal(err)
	}
	guest := UnixClient(filepath.Join(dir, GuestSocket))
	data, _ := json.Marshal(planOf(tabOf("a", paneOf(sp("a")))))
	resp, err := guest.Post("http://unibox/plans", "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var put PutPlan
	_ = json.NewDecoder(resp.Body).Decode(&put)
	resp.Body.Close()
	if put.Asked != "waiting" || !strings.Contains(put.Note, "unibox plan "+put.ID) || put.Status != "pending" {
		t.Fatalf("%+v", put)
	}
	br.Close()
	if sp, err := paths.LoadPlan(put.ID); err != nil || sp.Status != "rejected" || len(sp.Results) != 1 {
		t.Fatalf("%+v %v", sp, err)
	}
}

// TestAStepRemovesRepositoriesFromATask: by the names the task holds them
// by, one at least left to it; forced only as said.
func TestAStepRemovesRepositoriesFromATask(t *testing.T) {
	t.Parallel()
	c := catalogFixture()
	c.Tasks[0].Repos = []CatalogTaskRepo{{Name: "ledger", Source: "ledger"}, {Name: "payments", Source: "payments"}}
	remove := func(task string, repos ...string) Step {
		return Step{Remove: &RemoveSpec{Kind: RemoveSpecKind, Task: task, Repos: repos}}
	}
	p := planOf()
	p.Steps = []Step{remove("refunds", "ledger")}
	if err := c.CheckPlan(&p); err != nil {
		t.Fatal(err)
	}
	for want, step := range map[string]Step{
		"no task audit":           remove("audit", "ledger"),
		"holds no repository web": remove("refunds", "web"),
		"every repository":        remove("refunds", "ledger", "payments"),
		"said twice":              remove("refunds", "ledger", "ledger"),
		"repos says what":         remove("refunds"),
	} {
		p := planOf()
		p.Steps = []Step{step}
		if err := c.CheckPlan(&p); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	data, _ := json.Marshal(p.Steps[0])
	if got, err := ReadRemoveSpec(data); err != nil || got.Task != "refunds" || got.Force {
		t.Fatalf("%v %s", err, data)
	}
	if _, err := ReadRemoveSpec([]byte(strings.Replace(string(data), `,"force":false`, "", 1))); err == nil || !strings.Contains(err.Error(), "force is missing") {
		t.Fatalf("%v", err)
	}
}

// TestAPortIsSwitchedByItsNameOrNumberOnItsOwnHostPort: a port the env
// names, by name or the sandbox port it maps, is published on the host
// port its mapping says, else on its own number, else where asked; a port
// the env does not name is not switched.
func TestAPortIsSwitchedByItsNameOrNumberOnItsOwnHostPort(t *testing.T) {
	t.Parallel()
	ports := map[string]Port{"vite": {Spec: "5173"}, "api": {Spec: "8001:3000"}}
	for ref, want := range map[string]string{"vite": "vite=5173", "5173": "vite=5173", "vite=15173": "vite=15173", "api": "api", "3000": "api"} {
		if got, ok := ForwardSwitch(ports, ref, true); !ok || got != want {
			t.Errorf("%s on: %q %v", ref, got, ok)
		}
	}
	if got, ok := ForwardSwitch(ports, "5173", false); !ok || got != "vite" {
		t.Errorf("off: %q %v", got, ok)
	}
	for _, ref := range []string{"nope", "4000", "vite=x"} {
		if _, ok := ForwardSwitch(ports, ref, ref != "vite=x"); ok {
			t.Errorf("%s was switched", ref)
		}
	}
}

// TestAPlanOfPortsAsksOnlyWhatIsNew: switching ports the env names asks
// nothing; naming, forgetting or switching one it does not name is a
// step the person approves, or refused.
func TestAPlanOfPortsAsksOnlyWhatIsNew(t *testing.T) {
	t.Parallel()
	c := catalogFixture()
	c.Envs[0].Ports = []CatalogPort{{Name: "vite", Port: "5173", Default: true, From: "team"}, {Name: "mine", Port: "9000", From: "yours"}}
	dev := ptr("dev")
	forward := func(on ...string) Step {
		return Step{Forward: &ForwardSpec{Kind: ForwardSpecKind, Sandbox: "dev", On: on, Off: []string{}}}
	}
	port := func(name string, n int) Step {
		return Step{Port: &PortNameSpec{Kind: PortSpecKind, Scope: "env", Env: dev, Name: name, Port: n, HostPort: n, Default: "on"}}
	}
	switched := planOf()
	switched.Steps = []Step{forward("vite", "9000")}
	if err := c.CheckPlan(&switched); err != nil || !switched.Unasked() {
		t.Fatalf("%v %v", err, switched.Unasked())
	}
	named := planOf()
	named.Steps = []Step{port("api", 8080), forward("api")}
	if err := c.CheckPlan(&named); err != nil || named.Unasked() {
		t.Fatalf("a port named first: %v %v", err, named.Unasked())
	}
	for want, steps := range map[string][]Step{
		"names no port api":       {forward("api")},
		"names no port 4000":      {forward("4000")},
		"names port vite as 5173": {port("vite", 3000)},
		"the team's, not":         {{PortRemove: &PortRemoveSpec{Kind: PortRemoveSpecKind, Scope: "env", Env: dev, Name: "vite"}}},
		"no sandbox ops":          {{Forward: &ForwardSpec{Kind: ForwardSpecKind, Sandbox: "ops", On: []string{"vite"}, Off: []string{}}}},
		"takes a name none has":   {{Port: &PortNameSpec{Kind: PortSpecKind, Scope: "global", Name: "vite", Port: 5173, HostPort: 5173, Default: "on"}}},
		"env is null":             {{Port: &PortNameSpec{Kind: PortSpecKind, Scope: "global", Env: dev, Name: "x", Port: 1, HostPort: 1, Default: "on"}}},
		"host_port is from 1":     {{Port: &PortNameSpec{Kind: PortSpecKind, Scope: "env", Env: dev, Name: "x", Port: 1, Default: "on"}}},
	} {
		p := planOf()
		p.Steps = steps
		if err := c.CheckPlan(&p); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	data, _ := json.Marshal(named.Steps[0])
	if _, err := ReadPortSpec([]byte(strings.Replace(string(data), `"host_port":8080`, `"host_port":null`, 1))); err == nil || !strings.Contains(err.Error(), "host_port is null") {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(TaskSpawnInstructions, "the same number, unless they ask another") || !strings.Contains(TaskSpawnInstructions, `or "none", for a plan that only switches`) {
		t.Error("a task's agent is not told how ports go")
	}
}

// TestASocketSwitchesPortsUnasked: a plan only switching ports is done as
// it is put, approved with what became of it.
func TestASocketSwitchesPortsUnasked(t *testing.T) {
	t.Parallel()
	c := catalogFixture()
	c.Envs[0].Ports = []CatalogPort{{Name: "vite", Port: "5173", From: "team"}}
	launcher := &fakeLauncher{}
	br := &Broker{Paths: Paths{Config: t.TempDir()}, Launcher: launcher, From: "refunds", Catalog: func() (Catalog, error) { return c, nil },
		Unasked: func(_ context.Context, p Plan) ([]string, error) {
			return []string{"vite: on at http://127.0.0.1:5173"}, nil
		}}
	dir, err := br.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer br.Close()
	p := planOf()
	p.Steps = []Step{{Forward: &ForwardSpec{Kind: ForwardSpecKind, Sandbox: "dev", On: []string{"vite"}, Off: []string{}}}}
	data, _ := json.Marshal(p)
	resp, err := UnixClient(filepath.Join(dir, GuestSocket)).Post("http://unibox/plans", "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var put PutPlan
	_ = json.NewDecoder(resp.Body).Decode(&put)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || put.Asked != "none" || put.Status != "approved" || len(put.Results) != 1 || len(launcher.beside) != 0 {
		t.Fatalf("%d %+v %v", resp.StatusCode, put, launcher.beside)
	}
}

// TestEverySandboxOfAnEnvIsInTheCatalog: an env made into two sandboxes
// has both in the catalog, its tasks going to the context's, and a plan
// may forward a port of either or run a task in either.
func TestEverySandboxOfAnEnvIsInTheCatalog(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	if err := m.Paths.State(func(s *State) error {
		s.Sandboxes["dev"] = api.Sandbox{Name: "dev", Env: "dev", Agent: "claude"}
		s.Sandboxes["meetup"] = api.Sandbox{Name: "meetup", Env: "dev", Agent: "copilot"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	c, err := m.Catalog("dev", "meetup", "")
	if err != nil {
		t.Fatal(err)
	}
	e := c.Envs[slices.IndexFunc(c.Envs, func(e CatalogEnv) bool { return e.Name == "dev" })]
	if e.Sandbox != "meetup" || e.Agent != "copilot" || len(e.Sandboxes) != 2 || !e.Has("dev") {
		t.Fatalf("%+v", e)
	}
	fw := []Step{{Forward: &ForwardSpec{Kind: ForwardSpecKind, Sandbox: "meetup", On: []string{}, Off: []string{}}}}
	if err := c.CheckSteps(fw); err != nil {
		t.Fatal(err)
	}
	other, claude := "dev", "claude"
	if err := c.CheckSpec(RunSpec{Kind: RunSpecKind, Env: "dev", Sandbox: &other, Agent: &claude}); err != nil {
		t.Fatal(err)
	}
	if err := c.CheckSpec(RunSpec{Kind: RunSpecKind, Env: "dev", Agent: &claude}); err == nil {
		t.Fatal("the context's sandbox took an agent only the other has")
	}
}

func TestOverACPTheAgentsServerHasTheSessionsInputAndOutput(t *testing.T) {
	m, _ := managerFixture(t)
	bin := t.TempDir()
	seen := filepath.Join(t.TempDir(), "acp")
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 1\n"))
	// The adapter answers what it is sent, and says how it was started.
	mustWriteExecutable(t, filepath.Join(bin, "claude-agent-acp"), []byte("#!/bin/sh\nprintf 'started with [%s]\\n' \"$*\" > "+Quote(seen)+"\nsed 's/request/answer/'\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer

	err := m.Run(ctx, Request{Sandbox: "dev", Task: "calm-otter-acp", Bare: true, ACP: true}, strings.NewReader(`{"jsonrpc":"2.0","method":"request"}`+"\n"), &out, io.Discard, nil)

	if err != nil {
		t.Fatal(err)
	}
	if out.String() != `{"jsonrpc":"2.0","method":"answer"}`+"\n" {
		t.Fatalf("out: %q", out.String())
	}
	if got, _ := os.ReadFile(seen); string(got) != "started with []\n" {
		t.Fatalf("started with %q", got)
	}
	if err := m.Run(ctx, Request{Sandbox: "dev", Task: "calm-otter-acp", Bare: true, ACP: true, Prompt: "hi"}, strings.NewReader(""), io.Discard, io.Discard, nil); err == nil {
		t.Fatal("a prompt went with ACP, which is the client's to send")
	}
}

func TestEachAgentHasAnACPServer(t *testing.T) {
	t.Parallel()
	for id, want := range map[string][]string{
		"claude": {"claude-agent-acp"}, "codex": {"codex-acp"}, "copilot": {"copilot", "--yolo", "--acp", "--stdio"},
		"opencode": {"opencode", "acp"}, "agy": {"agy", "acp"},
	} {
		a := FindAgent(id)
		if got := a.ACP(append([]string{a.Command}, a.Args...)); !slices.Equal(got, want) {
			t.Errorf("%s: %q", id, got)
		}
	}
}
