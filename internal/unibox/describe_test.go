package unibox

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTheDoAgentDescribesARepositoryInATaskOfItsOwn(t *testing.T) {
	_, host := remoteFixture(t)
	host, _ = filepath.EvalSymlinks(host)
	m, _ := managerFixture(t)
	sandboxes := filepath.Dir(m.Config.Envs["dev"].Files[0])
	write(t, filepath.Join(sandboxes, "dev.unibox.yaml"), "repos:\n  fe-my2n: "+host+"\n")
	bin := t.TempDir()
	asked := filepath.Join(t.TempDir(), "asked")
	// claude answers fenced, with a heading and a paragraph over lines.
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte(`#!/bin/sh
printf '%s\n' "$*" > `+Quote(asked)+`
cat <<'JSON'
{"type":"result","is_error":false,"result":"`+"```"+`\n# fe-my2n\nThe ng frontend of My2N:\nthe web app.\n\nCalled FE.\n`+"```"+`"}
JSON
`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	text, err := m.DescribeRepo(ctx, "dev", "fe-my2n", func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if text != "The ng frontend of My2N: the web app.\n\nCalled FE." {
		t.Fatalf("%q", text)
	}
	if b, _ := os.ReadFile(asked); !strings.Contains(string(b), "README first") {
		t.Fatalf("%s", b)
	}
	// The task is gone, the person's checkout is not.
	state, _ := m.Paths.ReadState()
	if tasks := state.Sandboxes["dev"].Tasks; len(tasks) != 0 {
		t.Fatalf("%+v", tasks)
	}
	if _, err := os.Stat(filepath.Join(host, ".git")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DescribeRepo(ctx, "dev", "nope", func(string) {}); err == nil || !strings.Contains(err.Error(), "no repository nope") {
		t.Fatal(err)
	}
}

func TestADescriptionIsCleanedAndKeptShort(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("A sentence of the description. ", 80)
	got := cleanDescription(long)
	if len(got) > describeMax || !strings.HasSuffix(got, ".") {
		t.Fatalf("%d %q", len(got), got[len(got)-20:])
	}
	if got := cleanDescription("  \n\n"); got != "" {
		t.Fatal(got)
	}
}

func TestTheDescribingAgentIsToldTheTeamsToAddToIt(t *testing.T) {
	t.Parallel()
	with := describePrompt("fe", "/work/x/fe", "The customer portal.")
	if !strings.Contains(with, "The customer portal.") || !strings.Contains(with, "never what it says") {
		t.Fatal(with)
	}
	if without := describePrompt("fe", "/work/x/fe", ""); strings.Contains(without, "The team describes it") || !strings.Contains(without, "Leave out its technologies") {
		t.Fatal(without)
	}
}

// TestTheDoAgentDescribesRepositoriesAllInOneSession: one task holds them
// all, one agent's answer describes each, and the task is gone after; one
// it left out is said so.
func TestTheDoAgentDescribesRepositoriesAllInOneSession(t *testing.T) {
	_, host := remoteFixture(t)
	host, _ = filepath.EvalSymlinks(host)
	_, other := remoteFixture(t)
	other, _ = filepath.EvalSymlinks(other)
	m, _ := managerFixture(t)
	sandboxes := filepath.Dir(m.Config.Envs["dev"].Files[0])
	write(t, filepath.Join(sandboxes, "dev.unibox.yaml"), "repos:\n  fe-my2n: "+host+"\n  audit-log: "+other+"\n")
	bin := t.TempDir()
	asked := filepath.Join(t.TempDir(), "asked")
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte(`#!/bin/sh
printf '%s\n' "$*" >> `+Quote(asked)+`
cat <<'JSON'
{"type":"result","is_error":false,"result":"{\"fe-my2n\": \"The ng frontend.\\n\\nCalled FE.\", \"audit-log\": \"\"}"}
JSON
`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	said, missing, err := m.DescribeRepos(ctx, "dev", []string{"fe-my2n", "audit-log"}, "", func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if said["fe-my2n"] != "The ng frontend.\n\nCalled FE." || len(said) != 1 || !slices.Equal(missing, []string{"audit-log"}) {
		t.Fatalf("%q %q", said, missing)
	}
	b, _ := os.ReadFile(asked)
	if strings.Count(string(b), "--output-format") != 1 || !strings.Contains(string(b), "fe-my2n, at ") || !strings.Contains(string(b), "audit-log, at ") {
		t.Fatalf("asked other than once of both: %s", b)
	}
	state, _ := m.Paths.ReadState()
	if tasks := state.Sandboxes["dev"].Tasks; len(tasks) != 0 {
		t.Fatalf("%+v", tasks)
	}
}
