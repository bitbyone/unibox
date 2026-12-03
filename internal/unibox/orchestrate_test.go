package unibox

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tobola/unibox/internal/unibox/api"
)

func catalogFixture() Catalog {
	var c Catalog
	c.Context.Env = "dev"
	c.Envs = []CatalogEnv{
		{Name: "dev", Sandbox: "dev", Repos: map[string]CatalogRepo{"payments": {URL: "https://forge/payments.git"}, "ledger": {URL: "https://forge/ledger.git"}}, Recent: []CatalogRecent{{Source: "/home/me/tools"}}},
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
		"is taken":          {Name: "refunds", Prompt: "x"},
		"lower case":        {Name: "Refunds API", Prompt: "x"},
		"write the prompt":  {Name: "a", Prompt: " "},
		"no env":            {Name: "a", Env: "prod", Prompt: "x"},
		"no repository":     {Name: "a", Repos: []PlannedRepo{{Repo: "infra"}}, Prompt: "x"},
		"is no branch name": {Name: "a", Branch: "--force", Prompt: "x"},
		"not env dev's":     {Name: "a", Env: "dev", Sandbox: "ops-box", Prompt: "x"},
		"no agent's name":   {Name: "a", Agent: "rm -rf", Prompt: "x"},
	} {
		p := Plan{Tasks: []PlannedTask{task}}
		if err := c.CheckPlan(&p); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", task, err, want)
		}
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
	want := []string{"run", "--task", "refunds-api", "-e", "dev", "--branch", "feat/refunds", "--repo", "payments", "--repo", "ledger", "--branch", "main", "--agent", "codex", "--prompt", "do it"}
	if got := task.RunArgs(); !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	bare := PlannedTask{Name: "notes", Env: "dev", Sandbox: "dev", Prompt: "x"}
	if got := bare.RunArgs(); !slices.Equal(got, []string{"run", "--task", "notes", "-e", "dev", "-s", "dev", "--bare", "--prompt", "x"}) {
		t.Fatalf("%q", got)
	}
}

type fakeLauncher struct {
	mu             sync.Mutex
	opened, beside [][]string
}

func (f *fakeLauncher) Name() string { return "fake" }
func (f *fakeLauncher) Open(_ context.Context, _ string, command []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, command)
	return nil
}
func (f *fakeLauncher) Beside(_ context.Context, command []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.beside = append(f.beside, command)
	return nil
}

func TestTheOrchestratorProposesAndOnlyThePersonApproves(t *testing.T) {
	t.Parallel()
	launcher := &fakeLauncher{}
	br := &Broker{Launcher: launcher, Unibox: "/bin/unibox", Catalog: func() (Catalog, error) { return catalogFixture(), nil }}
	guestDir, control, err := br.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer br.Close()
	guest := UnixClient(filepath.Join(guestDir, GuestSocket))
	call := func(c *http.Client, method, route, body string) (int, Plan) {
		t.Helper()
		req, _ := http.NewRequest(method, "http://unibox"+route, strings.NewReader(body))
		resp, err := c.Do(req)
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
	if status, _ := call(guest, http.MethodPost, "/plans", `{"tasks":[{"name":"a","repos":[{"repo":"infra"}],"prompt":"x"}]}`); status != http.StatusUnprocessableEntity {
		t.Fatalf("a plan of another env's repository: %d", status)
	}
	if status, _ := call(guest, http.MethodPost, "/plans", `{"tasks":[{"name":"a","prompt":"x","run":"rm -rf /"}]}`); status != http.StatusBadRequest {
		t.Fatalf("a field unibox does not know: %d", status)
	}
	status, p := call(guest, http.MethodPost, "/plans", `{"summary":"refunds","tasks":[{"name":"refunds-api","repos":[{"repo":"payments"}],"prompt":"do it"}]}`)
	if status != http.StatusAccepted || p.Status != "pending" || p.ID == "" {
		t.Fatalf("%d %+v", status, p)
	}
	if len(launcher.beside) != 1 || !slices.Equal(launcher.beside[0], []string{"/bin/unibox", "approve-plan", "--control", control, p.ID}) {
		t.Fatalf("%q", launcher.beside)
	}
	// The guest's socket decides nothing.
	if status, _ := call(guest, http.MethodPost, "/plans/"+p.ID+"/approve", ""); status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
		t.Fatalf("the guest approved its plan: %d", status)
	}
	if len(launcher.opened) != 0 {
		t.Fatal("started before the person approved")
	}
	waited := make(chan Plan)
	go func() {
		_, p := call(guest, http.MethodGet, "/plans/"+p.ID+"?wait=30", "")
		waited <- p
	}()
	host := UnixClient(control)
	if status, decided := call(host, http.MethodPost, "/plans/"+p.ID+"/approve", ""); status != http.StatusOK || decided.Status != "approved" {
		t.Fatalf("%d %+v", status, decided)
	}
	if got := <-waited; got.Status != "approved" || len(got.Results) != 1 || !strings.Contains(got.Results[0], "started") {
		t.Fatalf("%+v", got)
	}
	want := append([]string{"/bin/unibox"}, PlannedTask{Name: "refunds-api", Env: "dev", Repos: []PlannedRepo{{Repo: "payments"}}, Prompt: "do it"}.RunArgs()...)
	if len(launcher.opened) != 1 || !slices.Equal(launcher.opened[0], want) {
		t.Fatalf("%q", launcher.opened)
	}
	if status, _ := call(host, http.MethodPost, "/plans/"+p.ID+"/approve", ""); status != http.StatusConflict {
		t.Fatalf("approved twice: %d", status)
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
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte("#!/bin/sh\n{ printf '%s\\n' \"$@\"; cat AGENTS.md; } > "+Quote(seen)+"\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	done := false
	req := Request{Sandbox: "dev", Task: "calm-otter-orchestrate", Bare: true, Remove: true, New: true, Prompt: "plan the refunds", Model: "haiku",
		BeforeSession: func(ctx context.Context, b api.Sandbox, task api.Task) (string, func(), error) {
			return "## You orchestrate\n\nAsk unibox.", func() { done = true }, nil
		}}
	if err := m.Run(ctx, req, strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(seen)
	if !strings.Contains(string(got), "--model\nhaiku\n") || !strings.Contains(string(got), "plan the refunds\n") || !strings.Contains(string(got), "## You orchestrate") || !strings.Contains(string(got), instructionsMark) {
		t.Fatalf("%s", got)
	}
	if !done {
		t.Fatal("what the session was given was not taken back")
	}
	if b, err := m.sandbox("dev"); err != nil || len(b.Tasks) != 0 {
		t.Fatalf("the task stayed: %+v %v", b.Tasks, err)
	}
}
