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

func TestAPlanNamesOnlyWhatThePersonHas(t *testing.T) {
	t.Parallel()
	c := catalogFixture()
	good := Plan{Tasks: []PlannedTask{
		{Name: "refunds-api", Repos: []PlannedRepo{{Repo: "payments"}, {Repo: "/home/me/tools", Branch: "main"}}, Branch: "feat/refunds", Prompt: "do it"},
		{Name: "infra-dns", Sandbox: "ops-box", Repos: []PlannedRepo{{Repo: "infra"}}, Prompt: "do that"},
	}}
	if err := c.CheckPlan(&good); err != nil {
		t.Fatal(err)
	}
	// The env is the context's, or the sandbox's.
	if good.Tasks[0].Env != "dev" || good.Tasks[1].Env != "ops" {
		t.Fatalf("%+v", good.Tasks)
	}
	for want, task := range map[string]PlannedTask{
		"is taken":           {Name: "refunds", Prompt: "x"},
		"lower case":         {Name: "Refunds API", Prompt: "x"},
		"no env":             {Name: "a", Env: "prod", Prompt: "x"},
		"no repository":      {Name: "a", Repos: []PlannedRepo{{Repo: "infra"}}, Prompt: "x"},
		"is no branch name":  {Name: "a", Branch: "--force", Prompt: "x"},
		"not env dev's":      {Name: "a", Env: "dev", Sandbox: "ops-box", Prompt: "x"},
		"no agent's name":    {Name: "a", Agent: "rm -rf", Prompt: "x"},
		"has no agent codex": {Name: "a", Agent: "codex", Prompt: "x"},
	} {
		p := Plan{Tasks: []PlannedTask{task}}
		if err := c.CheckPlan(&p); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", task, err, want)
		}
	}
	for where, want := range map[*Plan]string{
		{Where: "there", Tasks: []PlannedTask{{Name: "a"}}}:                "where is here",
		{Where: "here", Session: "new", Tasks: []PlannedTask{{Name: "a"}}}: "leave where out",
		{Where: "tab", Session: "new", Tasks: []PlannedTask{{Name: "a"}}}:  "leave where out",
	} {
		if err := where.check(c); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v", where, err)
		}
	}
	if err := (&Plan{Layout: "spiral", Tasks: []PlannedTask{{Name: "a", Prompt: "x"}}}).check(c); err == nil || !strings.Contains(err.Error(), "layout") {
		t.Errorf("an unknown layout: %v", err)
	}
	seven := Plan{Layout: "columns"}
	for i := range 7 {
		seven.Tasks = append(seven.Tasks, PlannedTask{Name: fmt.Sprintf("t%d", i), Prompt: "x"})
	}
	if err := seven.check(c); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Errorf("seven columns: %v", err)
	}
	// The person's checkout a task mounts stays on its branch.
	shared := catalogFixture()
	shared.Tasks[0].Repos = []CatalogTaskRepo{{Name: "tools", Source: "/home/me/tools", Branch: "main", Mounted: true}}
	if err := (&Plan{Tasks: []PlannedTask{{Name: "a", Repos: []PlannedRepo{{Repo: "/home/me/tools"}}, Branch: "feat/x", Prompt: "x"}}}).check(shared); err == nil || !strings.Contains(err.Error(), "clone true") {
		t.Errorf("a shared checkout switched: %v", err)
	}
	for _, ok := range []PlannedTask{
		{Name: "b", Repos: []PlannedRepo{{Repo: "/home/me/tools"}}, Branch: "main", Prompt: "x"},
		{Name: "c", Repos: []PlannedRepo{{Repo: "/home/me/tools"}}, Branch: "feat/x", Clone: true, Prompt: "x"},
		{Name: "d", Repos: []PlannedRepo{{Repo: "/home/me/tools"}}, Prompt: "x"},
	} {
		if err := (&Plan{Tasks: []PlannedTask{ok}}).check(shared); err != nil {
			t.Errorf("%s: %v", ok.Name, err)
		}
	}
	// Two tasks of a plan on one checkout share its branch, or clone.
	both := Plan{Tasks: []PlannedTask{
		{Name: "one", Repos: []PlannedRepo{{Repo: "/home/me/tools"}}, Branch: "feat/a", Prompt: "x"},
		{Name: "two", Repos: []PlannedRepo{{Repo: "/home/me/tools"}}, Branch: "feat/b", Prompt: "x"},
	}}
	if err := both.check(c); err == nil || !strings.Contains(err.Error(), "mounted by task one") {
		t.Errorf("two branches of one checkout: %v", err)
	}
	both.Tasks[1].Clone = true
	if err := both.check(c); err != nil {
		t.Errorf("the second cloned: %v", err)
	}
	twice := Plan{Tasks: []PlannedTask{{Name: "a", Prompt: "x"}, {Name: "a", Prompt: "y"}}}
	if err := twice.check(c); err == nil {
		t.Error("a name twice in a plan was taken")
	}
}

func (p *Plan) check(c Catalog) error { return c.CheckPlan(p) }

func TestAPlannedTaskStartsAsUniboxRunWould(t *testing.T) {
	t.Parallel()
	task := PlannedTask{Name: "refunds-api", Env: "dev", Repos: []PlannedRepo{{Repo: "payments"}, {Repo: "ledger", Branch: "main"}}, Branch: "feat/refunds", Agent: "codex", Prompt: "do it"}
	// Each branch is made on the forge where the forge lacks it.
	want := []string{"run", "--task", "refunds-api", "-e", "dev", "--branch", "feat/refunds", "--repo", "payments", "--push", "--repo", "ledger", "--branch", "main", "--push", "--agent", "codex", "--prompt", "do it"}
	if got := task.RunArgs(); !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	// Cloned and mounted in one task, each said after its repository;
	// one only read takes no branch, so none is made.
	clone, mount := true, false
	mixed := PlannedTask{Name: "mixed", Env: "dev", Clone: true, Repos: []PlannedRepo{{Repo: "api", Branch: "feat/x"}, {Repo: "/home/me/web", Clone: &mount}, {Repo: "docs", Clone: &clone}}}
	want = []string{"run", "--task", "mixed", "-e", "dev", "--mount", "--repo", "api", "--branch", "feat/x", "--clone", "--push", "--repo", "/home/me/web", "--repo", "docs", "--clone"}
	if got := mixed.RunArgs(); !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	if got := mixed.CheckArgs(); !slices.Equal(got, append([]string{"task", "check"}, want[1:]...)) {
		t.Fatalf("%q", got)
	}
	// An empty task: removed when it ends, its agent told nothing.
	bare := PlannedTask{Name: "notes", Env: "dev", Sandbox: "dev", Rm: true}
	if got := bare.RunArgs(); !slices.Equal(got, []string{"run", "--task", "notes", "-e", "dev", "-s", "dev", "--bare", "--rm"}) {
		t.Fatalf("%q", got)
	}
}

type fakeLauncher struct {
	mu             sync.Mutex
	opened, beside [][]string
	layouts        []string
}

func (f *fakeLauncher) Name() string { return "fake" }
func (f *fakeLauncher) Here() string { return "terminal:asker" }

func (f *fakeLauncher) Open(_ context.Context, o Opening, terminals []Terminal) []error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.layouts = append(f.layouts, o.Layout)
	for _, t := range terminals {
		f.opened = append(f.opened, t.Command)
	}
	return make([]error, len(terminals))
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
	if status, _ := call(http.MethodPost, "/plans", `{"tasks":[{"name":"a","repos":[{"repo":"infra"}],"prompt":"x"}]}`); status != http.StatusUnprocessableEntity {
		t.Fatalf("a plan of another env's repository: %d", status)
	}
	if status, _ := call(http.MethodPost, "/plans", `{"tasks":[{"name":"a","prompt":"x","run":"rm -rf /"}]}`); status != http.StatusBadRequest {
		t.Fatalf("a field unibox does not know: %d", status)
	}
	status, p := call(http.MethodPost, "/plans", `{"summary":"refunds","layout":"columns","tasks":[{"name":"refunds-api","repos":[{"repo":"payments"}],"prompt":"do it"}]}`)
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

func TestRexSplitsAPlansTerminalsAlike(t *testing.T) {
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
	r := rexLauncher{rex: filepath.Join(dir, "rex")}
	terminals := []Terminal{{"a", []string{"u", "run", "a"}}, {"b", []string{"u", "run", "b"}}, {"c", []string{"u", "run", "c"}}}
	open := func(layout, session string, terms []Terminal) string {
		t.Helper()
		_ = os.Remove(log)
		if errs := r.Open(context.Background(), Opening{Layout: layout, Session: session, Window: "refunds"}, terms); slices.ContainsFunc(errs, func(e error) bool { return e != nil }) {
			t.Fatal(errs)
		}
		got, _ := os.ReadFile(log)
		return string(got)
	}
	// Rex goes to the first as it makes it; the others open behind it.
	if got := open("columns", "", terminals); got != "run --shell=none --json --label a -- u run a\n"+
		"window rename window:1 refunds\n"+
		"run --shell=none --json --label b -b block:1 --split=right --ratio 66 --focus=false -- u run b\n"+
		"run --shell=none --json --label c -b block:2 --split=right --ratio 50 --focus=false -- u run c\n" {
		t.Fatalf("columns: %s", got)
	}
	// A window of its own is named by its task.
	if got := open("", "", terminals[:2]); got != "run --shell=none --json --label a -- u run a\n"+
		"window rename window:1 a\n"+
		"run --shell=none --json --label b --focus=false -- u run b\n"+
		"window rename window:2 b\n" {
		t.Fatalf("windows: %s", got)
	}
	// Here, split from the person's terminal, which shares the window
	// alike; each starts in the directory given.
	_ = os.Remove(log)
	mine := rexLauncher{rex: r.rex, block: "block:me"}
	mine.Open(context.Background(), Opening{Here: true, Window: "refunds", Dir: "/start"}, terminals[:2])
	if got, _ := os.ReadFile(log); string(got) != "run --shell=none --json --label a --cwd /start -b block:me --split=right --ratio 66 -- u run a\n"+
		"run --shell=none --json --label b --cwd /start -b block:1 --split=right --ratio 50 --focus=false -- u run b\n" {
		t.Fatalf("here: %s", got)
	}
	// Asked from another terminal, here is that one.
	_ = os.Remove(log)
	mine.Open(context.Background(), Opening{Here: true, Terminal: "block:asker"}, terminals[:1])
	if got, _ := os.ReadFile(log); !strings.Contains(string(got), "-b block:asker --split=right --ratio 50") {
		t.Fatalf("here of the asker: %s", got)
	}
	// In a new session, its first window holds the first.
	if got := open("columns", "work", terminals[:2]); got != "new work --window refunds --json --shell=none -- u run a\n"+
		"api call -s session:s session.set_block_label {\"block_id\":\"block:1\",\"label\":\"a\"}\n"+
		"run --shell=none --json --label b -s session:s -b block:1 --split=right --ratio 50 --focus=false -- u run b\n"+
		"do session.select session_id=session:s\n"+
		"focus -s session:s block:1\n" {
		t.Fatalf("a new session: %s", got)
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

func TestAGridOpensRowsOfEqualColumns(t *testing.T) {
	t.Parallel()
	for n, want := range map[int][]Placement{
		// 2x2: the second row below the first, then each row split right.
		4: {{0, -1, "", 0}, {2, 0, "below", 50}, {1, 0, "right", 50}, {3, 2, "right", 50}},
		// 3 by 2, the last row shorter.
		5: {{0, -1, "", 0}, {3, 0, "below", 50}, {1, 0, "right", 66}, {2, 1, "right", 50}, {4, 3, "right", 50}},
		1: {{0, -1, "", 0}},
	} {
		if got := Placements("grid", n); !slices.Equal(got, want) {
			t.Errorf("%d: %v", n, got)
		}
	}
	for n, want := range map[int][2]int{1: {1, 1}, 2: {2, 1}, 3: {2, 2}, 4: {2, 2}, 6: {3, 2}, 9: {3, 3}} {
		if cols, rows := GridSize(n); cols != want[0] || rows != want[1] {
			t.Errorf("%d: %d by %d", n, cols, rows)
		}
	}
	if err := (&Plan{Layout: "grid", Tasks: []PlannedTask{{Name: "a"}, {Name: "b"}}}).check(catalogFixture()); err != nil {
		t.Fatal(err)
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
	l.Open(context.Background(), Opening{Window: "refunds"}, []Terminal{{"a", []string{"u"}}})
	if got, _ := os.ReadFile(log); !strings.HasPrefix(string(got), "new refunds ") {
		t.Fatalf("%s", got)
	}
	// In it, the session in use.
	t.Setenv("REX_SERVER", "unix:///x")
	t.Setenv("REX_BLOCK", "block:me")
	_ = os.Remove(log)
	FindLauncher().Open(context.Background(), Opening{Window: "refunds"}, []Terminal{{"a", []string{"u"}}})
	if got, _ := os.ReadFile(log); !strings.HasPrefix(string(got), "run ") {
		t.Fatalf("%s", got)
	}
}

func TestACheckoutIsMountedInAnyEnvButClonedInItsOwn(t *testing.T) {
	t.Parallel()
	c := catalogFixture()
	c.Checkouts = []string{"/home/me/unagit"}
	mounted := Plan{Tasks: []PlannedTask{{Name: "tooling", Env: "ops", Repos: []PlannedRepo{{Repo: "/home/me/unagit"}, {Repo: "infra"}}}}}
	if err := mounted.check(c); err != nil {
		t.Fatal(err)
	}
	// Cloned, it is the forge's, which env ops may not reach.
	cloned := Plan{Tasks: []PlannedTask{{Name: "tooling", Env: "ops", Clone: true, Repos: []PlannedRepo{{Repo: "/home/me/unagit"}}}}}
	if err := cloned.check(c); err == nil || !strings.Contains(err.Error(), "no repository") {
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

// TestAPlanOpensWhereThePersonIsUnlessToldOtherwise: a lone task takes
// over the terminal it was asked in; several split beside it; a tab or a
// session only when said.
func TestAPlanOpensWhereThePersonIsUnlessToldOtherwise(t *testing.T) {
	t.Parallel()
	one, two := []PlannedTask{{Name: "a"}}, []PlannedTask{{Name: "a"}, {Name: "b"}}
	for _, tc := range []struct {
		plan          Plan
		here, inPlace bool
	}{
		{Plan{Tasks: one}, true, true},
		{Plan{Where: "here", Tasks: one}, true, true},
		{Plan{Tasks: two}, true, false},
		{Plan{Layout: "columns", Tasks: one}, true, false},
		{Plan{Where: "tab", Tasks: one}, false, false},
		{Plan{Session: "s", Tasks: one}, false, false},
	} {
		if tc.plan.Here() != tc.here || tc.plan.InPlace() != tc.inPlace {
			t.Errorf("%+v: here %v, in place %v", tc.plan, tc.plan.Here(), tc.plan.InPlace())
		}
	}
}
