package unibox

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tobola/unibox/internal/unibox/api"
)

func TestAHeadlessAgentsAnswerIsReadFromItsEvents(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ out, answer, err string }{
		"copilot": {`{"type":"session.start","data":{}}
{"type":"model.call_start","data":{}}
{"type":"assistant.message","data":{"content":"{\"tasks\":[]}"}}
{"type":"result","exitCode":0}`, `{"tasks":[]}`, ""},
		"copilot failing": {`{"type":"session.error","data":{"message":"Model \"x\" is not available."}}`, "", `Model "x" is not available.`},
		"claude": {`{"type":"system","subtype":"init"}
{"type":"assistant","message":{"content":[{"type":"text","text":"{\"tasks\":[]}"}]}}
{"type":"result","subtype":"success","is_error":false,"result":"{\"tasks\":[1]}"}`, `{"tasks":[1]}`, ""},
		"codex": {`{"type":"turn.started"}
{"type":"item.completed","item":{"type":"agent_message","text":"{\"tasks\":[]}"}}`, `{"tasks":[]}`, ""},
		"plain": {"here it is:\n{\"tasks\":[]}\n", "here it is:\n{\"tasks\":[]}\n", ""},
	} {
		seen := []string{}
		answer, err := agentAnswer(strings.NewReader(c.out), func(s string) { seen = append(seen, s) })
		if answer != c.answer || (err == nil) != (c.err == "") || (err != nil && err.Error() != c.err) {
			t.Errorf("%s: %q %v", name, answer, err)
		}
	}
	p, err := readPlan("```json\n" + planJSON(planOf(originOf(sp("a")))) + "\n```")
	if err != nil || p.Summary != "the work" || len(p.Specs()) != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := readPlan(strings.Replace(planJSON(planOf(originOf(sp("a")))), `"summary"`, `"run":"rm -rf /","summary"`, 1)); err == nil {
		t.Fatal("a field unibox does not know was read")
	}
	if _, err := readPlan("I need to know more."); err == nil || !strings.Contains(err.Error(), "no plan") {
		t.Fatal(err)
	}
}

func TestEachAgentIsAskedHeadlessAsItTakesIt(t *testing.T) {
	t.Parallel()
	for id, want := range map[string][]string{
		"claude":   {"claude", "--dangerously-skip-permissions", "--model", "m", "--effort", "low", "-p", "P", "--output-format", "stream-json", "--verbose"},
		"codex":    {"codex", "exec", "--dangerously-bypass-approvals-and-sandbox", "--model", "m", "-c", `model_reasoning_effort="low"`, "--json", "--skip-git-repo-check", "P"},
		"copilot":  {"copilot", "--yolo", "--model", "m", "--reasoning-effort", "low", "-p", "P", "--output-format", "json"},
		"opencode": {"opencode", "run", "--model", "m", "P"},
	} {
		a := FindAgent(id)
		if got := a.headlessArgs(append([]string{a.Command}, a.Args...), DoAgent{Model: "m", Effort: "low"}, "P"); !slices.Equal(got, want) {
			t.Errorf("%s: %q", id, got)
		}
	}
}

func TestAPlanIsAskedOfTheSandboxsAgentAndAskedAgainOnceRefused(t *testing.T) {
	m, _ := managerFixture(t)
	bin := t.TempDir()
	count := filepath.Join(t.TempDir(), "asked")
	// claude answers a plan of a repository the env lacks, then a good one.
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte(`#!/bin/sh
echo x >> `+Quote(count)+`
case "$*" in
*"refused your last answer"*) plan='`+planJSON(planOf(originOf(sp("refunds-api"))))+`' ;;
*) plan='`+planJSON(planOf(originOf(sp("refunds-api", taken("nope", SourceClone, "main")))))+`' ;;
esac
printf '{"type":"system"}\n'
printf '%s\n' "$(printf '{"type":"result","is_error":false,"result":%s}' "$(printf '%s' "$plan" | sed 's/"/\\"/g; s/^/"/; s/$/"/')")"
`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	c, err := m.Catalog("dev", "dev", "")
	if err != nil {
		t.Fatal(err)
	}
	seen := []string{}
	p, err := m.PlanTasks(ctx, "dev", c, &PlanRequest{Request: "refunds"}, func(s string) { seen = append(seen, s) })
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Specs()) != 1 || p.Specs()[0].TaskName() != "refunds-api" {
		t.Fatalf("%+v", p)
	}
	if b, _ := os.ReadFile(count); strings.Count(string(b), "x") != 2 {
		t.Fatalf("asked %d times", strings.Count(string(b), "x"))
	}
	if !slices.Contains(seen, "starting") {
		t.Fatalf("%q", seen)
	}
}

func TestTheTeamSaysTheAgentAndModelsUniboxDoPlansWith(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	file := m.Config.Envs["dev"].Files[0]
	write(t, TeamFile(file), "do_orchestrator:\n  agent: claude\n  agents:\n    claude: {model: haiku, effort: low}\n    copilot: {model: gpt-5.1-mini}\n")
	env := mustEnv(t, m)
	if env.Do.Agent != "claude" || env.Do.Agents["copilot"].Model != "gpt-5.1-mini" || env.Do.Agents["claude"].Effort != "low" {
		t.Fatalf("%+v", env.Do)
	}
	withClaude := api.Sandbox{Agent: "copilot", Agents: map[string][]string{"claude": {"claude"}, "copilot": {"copilot"}}}
	copilotOnly := api.Sandbox{Agent: "copilot"}
	for name, c := range map[string]struct {
		b                    api.Sandbox
		agent, model, yours  string
		yourAgent            string
		wantAgent, wantModel string
	}{
		"the team's agent and its model":        {b: withClaude, wantAgent: "claude", wantModel: "haiku"},
		"a sandbox without it plans on its own": {b: copilotOnly, wantAgent: "copilot", wantModel: "gpt-5.1-mini"},
		"asked for, another agent":              {b: withClaude, agent: "copilot", wantAgent: "copilot", wantModel: "gpt-5.1-mini"},
		"the person's model wins the team's":    {b: withClaude, yours: "sonnet", wantAgent: "claude", wantModel: "sonnet"},
		"asked for, a model":                    {b: withClaude, model: "opus", yours: "sonnet", wantAgent: "claude", wantModel: "opus"},
		"the person's agent wins the team's":    {b: withClaude, yourAgent: "copilot", wantAgent: "copilot", wantModel: "gpt-5.1-mini"},
		"the person's agent the sandbox lacks":  {b: copilotOnly, yourAgent: "codex", wantAgent: "copilot", wantModel: "gpt-5.1-mini"},
	} {
		mm := &Manager{Config: m.Config}
		mm.Config.DoModel, mm.Config.DoAgent = c.yours, c.yourAgent
		agent, how := mm.DoAgent(c.b, env, c.agent, DoAgent{Model: c.model})
		if agent != c.wantAgent || how.Model != c.wantModel || (agent == "claude") != (how.Effort == "low") {
			t.Errorf("%s: %s %+v", name, agent, how)
		}
	}
	for text, want := range map[string]string{
		"do_orchestrator:\n  agents:\n    claude: {model: two words}\n": "do_orchestrator.agents.claude.model",
		"do_orchestrator:\n  agents:\n    claude: {effort: fast}\n":     "do_orchestrator.agents.claude.effort",
	} {
		write(t, TeamFile(file), text)
		if _, err := m.Config.LoadEnv("dev"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestATaskPreparedBesideAnotherWaitsForIt(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	held, err := m.guard("dev")
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		l, err := m.waitGuard(context.Background(), "dev")
		if l != nil {
			l.Close()
		}
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatalf("did not wait: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	held.Close()
	select {
	case err := <-got:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting once the guard was let go")
	}
}

func TestTasksStartedTogetherArePreparedBesideEachOther(t *testing.T) {
	m, _ := managerFixture(t)
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	checked := 0
	progress := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(what, "checking sandbox") {
			checked++
		}
	}
	names := []string{"one", "two", "three", "four"}
	errs := make(chan error, len(names))
	for _, n := range names {
		// Each a unibox of its own, as each task's terminal runs one.
		own := &Manager{Paths: m.Paths, Config: m.Config, SBX: m.SBX, Log: io.Discard, Progress: progress}
		go func() {
			_, err := own.Prepare(ctx, Request{Sandbox: "dev", Task: n, Bare: true})
			errs <- err
		}()
	}
	for range names {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	b, err := m.sandbox("dev")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if !slices.ContainsFunc(b.Tasks, func(task api.Task) bool { return task.ID == n && task.State == "ready" }) {
			t.Fatalf("task %s lost: %+v", n, b.Tasks)
		}
	}
	// The sandbox made moments ago is not checked again for each.
	if checked != 0 {
		t.Fatalf("checked the sandbox %d times", checked)
	}
}

func TestAnEffortTheModelRefusesIsSteppedUp(t *testing.T) {
	m, _ := managerFixture(t)
	bin := t.TempDir()
	// claude's model refuses none and minimal, as copilot's opus does.
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte(`#!/bin/sh
case "$*" in
*"--effort none"*|*"--effort minimal"*) echo 'Error: Reasoning effort "minimal" is not supported for model "opus".' >&2; exit 1 ;;
esac
cat <<'JSON'
{"type":"result","is_error":false,"result":`+resultOf(planOf(originOf(sp("refunds-api"))))+`}
JSON
`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	c, err := m.Catalog("dev", "dev", "")
	if err != nil {
		t.Fatal(err)
	}
	req := &PlanRequest{Request: "refunds", How: DoAgent{Model: "opus", Effort: "none"}}
	seen := []string{}
	if _, err := m.PlanTasks(ctx, "dev", c, req, func(s string) { seen = append(seen, s) }); err != nil {
		t.Fatal(err)
	}
	if req.How.Effort != "low" || req.Asked != "none" {
		t.Fatalf("%+v", req)
	}
	if !slices.Contains(seen, "claude refused effort minimal, trying low") {
		t.Fatalf("%q", seen)
	}
	if nextEffort("max") != "" || nextEffort("low") != "medium" {
		t.Fatal(nextEffort("max"))
	}
}

func planJSON(p Plan) string {
	data, _ := json.Marshal(p)
	return string(data)
}

// resultOf is a plan as an agent's result says it, a JSON string.
func resultOf(p Plan) string {
	data, _ := json.Marshal(planJSON(p))
	return string(data)
}
