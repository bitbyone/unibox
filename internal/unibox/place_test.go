package unibox

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tobola/unibox/internal/unibox/api"
)

// TestATaskHoldsTheCheckoutItMountsOrClonesOnItsBranch: a task holds a
// place when one of its repositories is the checkout - mounted, or cloned
// from it - or a clone of its origin over https or ssh, on its branch.
func TestATaskHoldsTheCheckoutItMountsOrClonesOnItsBranch(t *testing.T) {
	t.Parallel()
	dir := filepath.FromSlash("/home/me/audit-log")
	here := Place{Dir: dir, Branch: "feature/skeleton", Remote: "git@forge.example.com:team/audit-log.git"}
	task := func(id string, r api.Repository) api.Task { return api.Task{ID: id, Repositories: []api.Repository{r}} }
	state := State{Sandboxes: map[string]api.Sandbox{"dev": {Name: "dev", Tasks: []api.Task{
		task("mounted", api.Repository{HostPath: dir, Mounted: true, Branch: "feature/skeleton"}),
		task("cloned", api.Repository{URL: "https://forge.example.com/team/audit-log", Branch: "feature/skeleton"}),
		task("other-branch", api.Repository{HostPath: dir, Branch: "main"}),
		task("other-repo", api.Repository{URL: "https://forge.example.com/team/ledger.git", Branch: "feature/skeleton"}),
	}}}}
	var got []string
	for _, t := range TasksAt(state, here) {
		got = append(got, t.ID)
	}
	if !slices.Equal(got, []string{"cloned", "mounted"}) {
		t.Fatalf("the tasks of the checkout on its branch: %v", got)
	}
	if found := TasksAt(state, Place{}); len(found) != 0 {
		t.Fatalf("nowhere holds %v", found)
	}
}

// TestATaskThereIsIsResumedOrChosen: a plan resumes a task there is by its
// name - in its own env, as unibox resume, with nothing a new task takes -
// and offers several to choose one of; a resumed task that is not there,
// or one said with repositories, is refused.
func TestATaskThereIsIsResumedOrChosen(t *testing.T) {
	t.Parallel()
	c := catalogFixture()
	c.Tasks = append(c.Tasks, CatalogTask{Name: "dns", Sandbox: "ops-box", Env: "ops"})
	p := Plan{Where: "here", Choose: true, Tasks: []PlannedTask{{Name: "refunds", Resume: true, Agent: "copilot"}, {Name: "dns", Resume: true}}}
	if err := c.CheckPlan(&p); err != nil {
		t.Fatal(err)
	}
	if p.Tasks[1].Env != "ops" || p.Tasks[1].Sandbox != "ops-box" {
		t.Fatalf("a resumed task's env is its own: %+v", p.Tasks[1])
	}
	if got := p.Tasks[0].RunArgs(); !slices.Equal(got, []string{"resume", "refunds", "--agent", "copilot"}) {
		t.Fatalf("%q", got)
	}
	if got := p.Tasks[0].Command(); got[len(got)-1] != "--hold" {
		t.Fatalf("%q", got)
	}
	for want, plan := range map[string]Plan{
		"no such task":       {Tasks: []PlannedTask{{Name: "audit", Resume: true}}},
		"holds what it held": {Tasks: []PlannedTask{{Name: "refunds", Resume: true, Repos: []PlannedRepo{{Repo: "payments"}}}}},
		"resumed twice":      {Tasks: []PlannedTask{{Name: "refunds", Resume: true}, {Name: "refunds", Resume: true}}},
		"every task of it":   {Choose: true, Tasks: []PlannedTask{{Name: "refunds", Resume: true}, {Name: "new-one", Prompt: "x"}}},
		"has no agent codex": {Tasks: []PlannedTask{{Name: "refunds", Resume: true, Agent: "codex"}}},
		"the name is taken":  {Tasks: []PlannedTask{{Name: "refunds", Prompt: "x"}}},
	} {
		if err := c.CheckPlan(&plan); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", plan, err, want)
		}
	}
	// The agent is told how to resume, and that here marks the tasks.
	prompt := planPrompt(c, PlanRequest{Request: "run the existing task for this project here"}, nil)
	for _, want := range []string{"resume true", "choose true", "here true"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the agent is not told %q", want)
		}
	}
}
