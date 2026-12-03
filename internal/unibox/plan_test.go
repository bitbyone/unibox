package unibox

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
	p, err := readPlan("```json\n{\"title\":\"x\",\"tasks\":[{\"name\":\"a\",\"prompt\":\"p\"}]}\n```")
	if err != nil || p.Title != "x" || len(p.Tasks) != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := readPlan(`{"tasks":[],"run":"rm -rf /"}`); err == nil {
		t.Fatal("a field unibox does not know was read")
	}
	if _, err := readPlan("I need to know more."); err == nil || !strings.Contains(err.Error(), "no plan") {
		t.Fatal(err)
	}
}

func TestEachAgentIsAskedHeadlessAsItTakesIt(t *testing.T) {
	t.Parallel()
	for id, want := range map[string][]string{
		"claude":   {"claude", "--dangerously-skip-permissions", "--model", "haiku", "-p", "P", "--output-format", "stream-json", "--verbose"},
		"codex":    {"codex", "exec", "--dangerously-bypass-approvals-and-sandbox", "--model", "haiku", "--json", "--skip-git-repo-check", "P"},
		"copilot":  {"copilot", "--yolo", "--model", "haiku", "-p", "P", "--output-format", "json"},
		"opencode": {"opencode", "run", "--model", "haiku", "P"},
	} {
		a := FindAgent(id)
		if got := a.headlessArgs(append([]string{a.Command}, a.Args...), "haiku", "P"); !slices.Equal(got, want) {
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
*"refused your last answer"*) plan='{"title":"refunds","tasks":[{"name":"refunds-api","prompt":"do it"}]}' ;;
*) plan='{"tasks":[{"name":"refunds-api","repos":[{"repo":"nope"}],"prompt":"do it"}]}' ;;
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
	p, err := m.PlanTasks(ctx, "dev", c, PlanRequest{Request: "refunds"}, func(s string) { seen = append(seen, s) })
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "refunds" || len(p.Tasks) != 1 || p.Tasks[0].Env != "dev" {
		t.Fatalf("%+v", p)
	}
	if b, _ := os.ReadFile(count); strings.Count(string(b), "x") != 2 {
		t.Fatalf("asked %d times", strings.Count(string(b), "x"))
	}
	if !slices.Contains(seen, "starting") {
		t.Fatalf("%q", seen)
	}
}
