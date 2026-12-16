package unibox

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tobola/unibox/internal/unibox/api"
)

func gitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s (%v)", args, out, err)
	}
	return strings.TrimSpace(string(out))
}
func remoteFixture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	host := filepath.Join(root, "host")
	gitTest(t, root, "init", "--bare", "--initial-branch=main", remote)
	gitTest(t, root, "clone", remote, host)
	write(t, filepath.Join(host, "code.txt"), "initial\n")
	gitTest(t, host, "add", ".")
	gitTest(t, host, "commit", "-m", "Initial")
	gitTest(t, host, "push", "origin", "main")
	gitTest(t, host, "switch", "-c", "feat/refunds")
	write(t, filepath.Join(host, "feature.txt"), "feature\n")
	gitTest(t, host, "add", ".")
	gitTest(t, host, "commit", "-m", "Feature")
	gitTest(t, host, "push", "-u", "origin", "HEAD")
	gitTest(t, host, "switch", "main")
	return remote, host
}

func TestLocalPathWithBranchDoesNotSelectOrChangeMain(t *testing.T) {
	t.Parallel()
	remote, host := remoteFixture(t)
	url := "https://forge.invalid/team/payments.git"
	gitTest(t, host, "remote", "set-url", "origin", url)
	gitTest(t, host, "config", "url.file://"+remote+".insteadOf", url)
	write(t, filepath.Join(host, "dirty.txt"), "local main edit\n")
	repos, needs, err := ResolveRepositories(context.Background(), Request{Repositories: []RepoInput{{Source: host}}, Branch: "feat/refunds"})
	if err != nil {
		t.Fatal(err)
	}
	if len(needs) != 0 {
		t.Fatalf("main edits affected selected feature: %+v", needs)
	}
	if len(repos) != 1 || repos[0].Branch != "feat/refunds" {
		t.Fatal(repos)
	}
	if got := gitTest(t, host, "branch", "--show-current"); got != "main" {
		t.Fatalf("host branch changed to %s", got)
	}
	// The default branch is a branch like any other to work on.
	repos, needs, err = ResolveRepositories(context.Background(), Request{Repositories: []RepoInput{{Source: host}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(needs) != 1 || needs[0].Code != "uncommitted" || len(repos) != 1 || repos[0].Branch != "main" {
		t.Fatalf("%+v %+v", repos, needs)
	}
}

func TestTaskClonesFromForgeAndKeepsOwnEdits(t *testing.T) {
	t.Parallel()
	remote, host := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	ctx := context.Background()
	_, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false)
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Sandbox: "dev", Task: "refunds", Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Branch: "feat/refunds"}}}
	prepared, err := m.Prepare(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Directory != "/work/refunds" {
		t.Fatal(prepared)
	}
	clone := filepath.Join(f.root, "dev", "work", "refunds", "payments")
	if got := gitTest(t, clone, "branch", "--show-current"); got != "feat/refunds" {
		t.Fatal(got)
	}
	if got := gitTest(t, host, "branch", "--show-current"); got != "main" {
		t.Fatal("host changed")
	}
	write(t, filepath.Join(clone, "agent.txt"), "uncommitted agent work\n")
	if err = m.Recreate(ctx, "dev", false); err == nil {
		t.Fatal("recreated sandbox with uncommitted files")
	}
	if f.removes != 0 {
		t.Fatal("discarded guest work")
	}
	if _, err = m.Prepare(ctx, req); err == nil {
		t.Fatal("prepare overwrote guest edits")
	}
	// The failed explicit preparation marks the task incomplete; restore readiness
	// as a successfully started task would have before the agent made its edits.
	b, _ := m.sandbox("dev")
	b.Tasks[0].State = "ready"
	if err = m.saveBox(b); err != nil {
		t.Fatal(err)
	}
	_, _, usage, taskLock, err := m.prepare(ctx, Request{Sandbox: "dev", Task: "refunds"}, true)
	if err != nil {
		t.Fatalf("cannot resume own edits: %v", err)
	}
	usage.Close()
	taskLock.Close()
	if content, _ := os.ReadFile(filepath.Join(clone, "agent.txt")); string(content) != "uncommitted agent work\n" {
		t.Fatal("own edits changed")
	}
	gitTest(t, clone, "add", "agent.txt")
	// The agent commits in its session, which names it to the hook.
	// It names itself by its model, at its own address, and the hook takes
	// it out; a person it credits stays.
	commit := exec.Command("git", "-C", clone, "commit", "-m", "Agent work\n\nCo-authored-by: Jane <jane@example.com>\nCo-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>")
	commit.Env = append(os.Environ(), "UNIBOX_AGENT=Claude", "UNIBOX_CO_AUTHOR=Claude <noreply@anthropic.com>")
	if out, err := commit.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	message := gitTest(t, clone, "log", "-1", "--format=%B")
	if strings.Contains(message, "Claude") || !strings.Contains(message, "Co-authored-by: Jane <jane@example.com>") {
		t.Fatal(message)
	}
	if err = m.Remove(ctx, "dev", "", false); err == nil {
		t.Fatal("removed sandbox with unpushed commit")
	}
	gitTest(t, clone, "push", "origin", "HEAD")
	if err = m.Remove(ctx, "dev", "", false); err != nil {
		t.Fatal(err)
	}
	// The check says what it checked, not every branch the fetch learned.
	if log, ok := m.Log.(*bytes.Buffer); !ok {
		t.Fatal("the fixture's log is not a buffer")
	} else {
		if !strings.Contains(log.String(), "payments: clean, every commit on the forge, no stashes") || strings.Contains(log.String(), "[new branch]") {
			t.Fatalf("the removal check narrates the wrong things:\n%s", log)
		}
	}
	if f.removes != 1 {
		t.Fatal("safe sandbox was not removed")
	}
}

func TestTheDefaultBranchIsPreparedAndAMissingOneRefusedInsideGuest(t *testing.T) {
	t.Parallel()
	for branch, accepted := range map[string]bool{"main": true, "missing": false} {
		t.Run(branch, func(t *testing.T) {
			t.Parallel()
			remote, _ := remoteFixture(t)
			m, f := managerFixture(t)
			url := "https://forge.invalid/team/payments.git"
			f.remotes[url] = "file://" + remote
			ctx := context.Background()
			if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
				t.Fatal(err)
			}
			_, err := m.Prepare(ctx, Request{Sandbox: "dev", Task: "t-" + branch, Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Branch: branch}}})
			if (err == nil) != accepted {
				t.Fatalf("%s: %v", branch, err)
			}
		})
	}
}

func TestPushCreatesABranchNobodyHasFromTheHostHead(t *testing.T) {
	t.Parallel()
	remote, host := remoteFixture(t)
	url := "https://forge.invalid/team/payments.git"
	gitTest(t, host, "remote", "set-url", "origin", url)
	gitTest(t, host, "config", "url.file://"+remote+".insteadOf", url)
	ctx := context.Background()
	req := Request{Repositories: []RepoInput{{Source: host}}, Branch: "feat/new", Push: true}
	repos, needs, err := ResolveRepositories(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	missing := false
	for _, n := range needs {
		if n.Code == "branch_missing" {
			missing = true
		}
	}
	if !missing {
		t.Fatalf("a branch nobody has was not reported: %+v", needs)
	}
	if err = PushRepositories(ctx, repos); err != nil {
		t.Fatal(err)
	}
	head := gitTest(t, host, "rev-parse", "HEAD")
	if tip := gitTest(t, host, "ls-remote", "origin", "refs/heads/feat/new"); !strings.HasPrefix(tip, head) {
		t.Fatalf("forge branch is not the host HEAD: %s", tip)
	}
	if got := gitTest(t, host, "branch", "--show-current"); got != "main" {
		t.Fatalf("host branch changed to %s", got)
	}
	if locals := gitTest(t, host, "branch", "--list", "feat/new"); locals != "" {
		t.Fatalf("a local branch was made: %s", locals)
	}
	_, needs, err = ResolveRepositories(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(needs) != 0 {
		t.Fatalf("created branch still blocked: %+v", needs)
	}
}

func TestPushCreatesABranchOnTheForgeFromAURL(t *testing.T) {
	t.Parallel()
	remote, _ := remoteFixture(t)
	url := "https://forge-url-push.invalid/team/payments.git"
	gitTest(t, ".", "config", "--global", "url.file://"+remote+".insteadOf", url)
	// The rule is the run's, and the first one for a URL wins: a repeated
	// test must not find this one.
	t.Cleanup(func() { gitTest(t, ".", "config", "--global", "--remove-section", "url.file://"+remote) })
	ctx := context.Background()
	req := Request{Repositories: []RepoInput{{Source: url, Branch: "feat/from-url"}}, Push: true, Author: "Person <person@example.com>"}
	repos, needs, err := ResolveRepositories(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(needs) != 0 {
		t.Fatalf("url repository raised host needs: %+v", needs)
	}
	if err = PushRepositories(ctx, repos); err != nil {
		t.Fatal(err)
	}
	main := gitTest(t, remote, "rev-parse", "refs/heads/main")
	if got := gitTest(t, remote, "rev-parse", "refs/heads/feat/from-url"); got != main {
		t.Fatalf("forge branch is not the default tip: %s != %s", got, main)
	}
	// A second push finds the branch and leaves it alone.
	if err = PushRepositories(ctx, repos); err != nil {
		t.Fatal(err)
	}
}

func TestIdleStoppingCountsEverySessionAndOwnsOnlyItsSandbox(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	b, err := m.Create(context.Background(), Request{Sandbox: "dev", Env: "dev"}, false)
	if err != nil {
		t.Fatal(err)
	}
	u1, err := m.usage("dev", true)
	if err != nil {
		t.Fatal(err)
	}
	u2, err := m.usage("dev", true)
	if err != nil {
		t.Fatal(err)
	}
	r1, l1, err := m.recordRun(b, api.Task{ID: "first"}, "claude")
	if err != nil {
		t.Fatal(err)
	}
	r2, l2, err := m.recordRun(b, api.Task{ID: "second"}, "codex")
	if err != nil {
		t.Fatal(err)
	}
	m.finishRun(b, r1, l1, u1, nil, nil)
	if f.stops != 0 {
		t.Fatal("stopped while another session was alive")
	}
	m.finishRun(b, r2, l2, u2, nil, nil)
	if f.stops != 1 {
		t.Fatal("did not stop last session's sandbox")
	}
}

// A sandbox started to run until stopped outlives its last session, and
// is stopped again with it once stopped by hand; one made anew is not
// kept running, as sbx makes it attached.
func TestASandboxStartedRunsUntilStopped(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	b, err := m.Start(ctx, "dev")
	if err != nil || !b.KeepRunning || len(f.called("start dev")) != 1 {
		t.Fatalf("%+v %v %v", b, err, f.calls)
	}
	session := func() {
		t.Helper()
		u, err := m.usage("dev", true)
		if err != nil {
			t.Fatal(err)
		}
		r, l, err := m.recordRun(b, api.Task{ID: "first"}, "claude")
		if err != nil {
			t.Fatal(err)
		}
		m.finishRun(b, r, l, u, nil, nil)
	}
	session()
	if f.stops != 0 {
		t.Fatal("stopped a sandbox started to run until stopped")
	}
	if err := m.Stop(ctx, "dev"); err != nil || f.stops != 1 {
		t.Fatalf("%v %d", err, f.stops)
	}
	if now, _ := m.sandbox("dev"); now.KeepRunning {
		t.Fatal("still kept running after a stop")
	}
	f.setState("dev", "running")
	session()
	if f.stops != 2 {
		t.Fatal("not stopped with its last session after a stop by hand")
	}
	if _, err := m.Start(ctx, "dev"); err != nil {
		t.Fatal(err)
	}
	if err := m.Recreate(ctx, "dev", false); err != nil {
		t.Fatal(err)
	}
	if now, _ := m.sandbox("dev"); now.KeepRunning {
		t.Fatal("kept running after it was made anew")
	}
	if _, err := m.Start(ctx, "nope"); err == nil {
		t.Fatal("started a sandbox unibox does not have")
	}
}

func TestATaskNamedAloneFindsItsSandbox(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	// Two sandboxes holding one name is state from before names were unique.
	ctx := context.Background()
	for _, name := range []string{"dev", "ci"} {
		if _, err := m.Create(ctx, Request{Sandbox: name, Env: "dev"}, false); err != nil {
			t.Fatal(err)
		}
	}
	for name, ids := range map[string][]string{"dev": {"refunds", "shared"}, "ci": {"shared"}} {
		b, _ := m.sandbox(name)
		for _, id := range ids {
			b.Tasks = append(b.Tasks, api.Task{ID: id, Sandbox: name, Directory: "/work/" + id, State: "ready"})
		}
		if err := m.saveBox(b); err != nil {
			t.Fatal(err)
		}
	}
	if b, _, err := m.Definition(Request{Task: "refunds"}); err != nil || b.Name != "dev" {
		t.Fatalf("%s %v", b.Name, err)
	}
	if _, _, err := m.Definition(Request{Task: "shared"}); err == nil || !strings.Contains(err.Error(), "ci, dev; remove the one not wanted") {
		t.Fatalf("%v", err)
	}
	if _, _, err := m.Definition(Request{Task: "missing"}); err == nil || !strings.Contains(err.Error(), "unibox task ls lists them") {
		t.Fatalf("%v", err)
	}
	// A new task named by the user still needs to be told where to go.
	if _, _, err := m.Definition(Request{Task: "missing", Repositories: []RepoInput{{Source: "."}}}); err == nil || !strings.Contains(err.Error(), "no sandbox chosen") {
		t.Fatalf("%v", err)
	}
}

func TestTaskNamesAreUniqueAcrossSandboxes(t *testing.T) {
	t.Parallel()
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	ctx := context.Background()
	for _, name := range []string{"dev", "ci"} {
		if _, err := m.Create(ctx, Request{Sandbox: name, Env: "dev"}, false); err != nil {
			t.Fatal(err)
		}
	}
	req := func(sandbox, task string) Request {
		return Request{Sandbox: sandbox, Task: task, Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Branch: "feat/refunds"}}}
	}
	if _, err := m.Prepare(ctx, req("dev", "refunds")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Prepare(ctx, req("ci", "refunds")); err == nil || !strings.Contains(err.Error(), "already exists in sandbox dev") {
		t.Fatalf("%v", err)
	}
	ids := map[string]string{}
	for _, name := range []string{"dev", "ci", "ci"} {
		p, err := m.Prepare(ctx, req(name, ""))
		if err != nil {
			t.Fatal(err)
		}
		if old, ok := ids[name]; ok && old != p.Task {
			t.Fatalf("the same repositories in %s became %s and %s", name, old, p.Task)
		}
		ids[name] = p.Task
	}
	if ids["dev"] == ids["ci"] || !strings.HasPrefix(ids["ci"], "payments-") {
		t.Fatal(ids)
	}
}

func TestClaudeTrustsTheTaskItRunsIn(t *testing.T) {
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	bin := t.TempDir()
	seen := filepath.Join(t.TempDir(), "co-author")
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte("#!/bin/sh\nprintf '%s' \"$UNIBOX_CO_AUTHOR\" > "+Quote(seen)+"\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(f.root, "dev", "home")
	write(t, filepath.Join(home, ".claude.json"), `{"theme":"dark","projects":{"/elsewhere":{"hasTrustDialogAccepted":false}}}`)
	req := Request{Sandbox: "dev", Task: "refunds", Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Branch: "feat/refunds"}}}
	if err := m.Run(ctx, req, strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	// By default the session names no agent to the commit hook: each
	// credits itself as its settings say.
	if got, _ := os.ReadFile(seen); len(got) != 0 {
		t.Fatalf("the session named %q", got)
	}
	// With co-authors off for every env, it names its agent, to be taken
	// out; an env's own on wins over that.
	off, on := false, true
	for _, c := range []struct {
		env  map[string]bool
		want string
	}{{nil, "Claude <noreply@anthropic.com>"}, {map[string]bool{"dev": on}, ""}} {
		v, err := m.Paths.LoadEnvValues()
		if err != nil {
			t.Fatal(err)
		}
		v.CoAuthor, v.EnvCoAuthors = &off, c.env
		if err = m.Paths.SaveEnvValues(v); err != nil {
			t.Fatal(err)
		}
		if err = m.Run(ctx, req, strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(seen); string(got) != c.want {
			t.Fatalf("with env %v the session named %q", c.env, got)
		}
	}
	data, _ := os.ReadFile(filepath.Join(home, ".claude.json"))
	var cfg struct {
		Theme                         string
		BypassPermissionsModeAccepted bool
		Projects                      map[string]struct{ HasTrustDialogAccepted bool }
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != "dark" || !cfg.BypassPermissionsModeAccepted || cfg.Projects["/elsewhere"].HasTrustDialogAccepted {
		t.Fatalf("%s", data)
	}
	for _, d := range []string{"/work", "/work/refunds", "/work/refunds/payments"} {
		if !cfg.Projects[d].HasTrustDialogAccepted {
			t.Fatalf("%s not trusted: %s", d, data)
		}
	}
}

func TestRunOpensAShellInTheTaskInsteadOfTheAgent(t *testing.T) {
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	bin := t.TempDir()
	seen := filepath.Join(t.TempDir(), "shell")
	realBash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	// Preparing a task runs bash too; only the login shell is the session.
	mustWriteExecutable(t, filepath.Join(bin, "bash"), []byte("#!/bin/sh\n[ \"$1\" = -l ] || exec "+Quote(realBash)+" \"$@\"\nprintf '%s|%s|%s' \"$*\" \"${PWD##*/}\" \"${UNIBOX_AGENT:-none}\" > "+Quote(seen)+"\n"))
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte("#!/bin/sh\necho claude ran >&2\nexit 9\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	req := Request{Sandbox: "dev", Task: "refunds", Shell: true, Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Branch: "feat/refunds"}}}
	if err := m.Run(ctx, req, strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	// A login shell in the repository, crediting no agent.
	if got, _ := os.ReadFile(seen); string(got) != "-l|payments|none" {
		t.Fatalf("the shell saw %q", got)
	}
	// The task still names the agent a later resume runs.
	b, err := m.sandbox("dev")
	if err != nil || len(b.Tasks) != 1 || b.Tasks[0].Agent != "claude" {
		t.Fatalf("%+v %v", b.Tasks, err)
	}
	if err := m.Run(ctx, Request{Task: "refunds", Shell: true}, strings.NewReader(""), io.Discard, io.Discard, []string{"--x"}); err == nil {
		t.Fatal("a shell took agent arguments")
	}
	// While a session works in the task, a shell joins it; another agent
	// does not.
	busy, err := LockFile(filepath.Join(m.Paths.Config, "locks", "dev-task-refunds.lock"), false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	os.Remove(seen)
	if err := m.Run(ctx, Request{Task: "refunds", Shell: true}, strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(seen); string(got) != "-l|payments|none" {
		t.Fatalf("the joining shell saw %q", got)
	}
	if err := m.Run(ctx, Request{Task: "refunds"}, strings.NewReader(""), io.Discard, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "join it with unibox resume refunds --shell") {
		t.Fatalf("%v", err)
	}
}

func TestARepositoryJoinsATaskWhileItsAgentRuns(t *testing.T) {
	t.Parallel()
	payments, _ := remoteFixture(t)
	ledger, _ := remoteFixture(t)
	m, f := managerFixture(t)
	paymentsURL := "https://forge.invalid/team/payments.git"
	ledgerURL := "https://forge.invalid/team/ledger.git"
	f.remotes[paymentsURL] = "file://" + payments
	f.remotes[ledgerURL] = "file://" + ledger
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	author := "Person <person@example.com>"
	first := Request{Sandbox: "dev", Task: "refunds", Author: author, Repositories: []RepoInput{{Source: paymentsURL, Branch: "feat/refunds"}}}
	if _, err := m.Prepare(ctx, first); err != nil {
		t.Fatal(err)
	}
	// A running session holds the task; adding must not wait for it.
	_, _, usage, taskLock, err := m.prepare(ctx, Request{Sandbox: "dev", Task: "refunds"}, true)
	if err != nil {
		t.Fatal(err)
	}
	add := Request{Task: "refunds", Author: author, Repositories: []RepoInput{{Source: ledgerURL, Branch: "feat/refunds"}}}
	task, added, err := m.AddRepositories(ctx, add)
	usage.Close()
	taskLock.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 1 || added[0].Name != "ledger" || len(task.Repositories) != 2 {
		t.Fatalf("%+v %+v", added, task)
	}
	clone := filepath.Join(f.root, "dev", "work", "refunds", "ledger")
	if got := gitTest(t, clone, "branch", "--show-current"); got != "feat/refunds" {
		t.Fatal(got)
	}
	b, _ := m.sandbox("dev")
	if len(b.Tasks) != 1 || len(b.Tasks[0].Repositories) != 2 {
		t.Fatalf("the task record did not grow: %+v", b.Tasks)
	}
	// Adding the same again is nothing to do; another source under a held
	// name is refused rather than mixed into the clone.
	if _, added, err = m.AddRepositories(ctx, add); err != nil || len(added) != 0 {
		t.Fatalf("%+v %v", added, err)
	}
	clash := Request{Task: "refunds", Author: author, Repositories: []RepoInput{{Name: "ledger", Source: paymentsURL, Branch: "feat/refunds"}}}
	if _, _, err = m.AddRepositories(ctx, clash); err == nil || !strings.Contains(err.Error(), "already has a repository named ledger") {
		t.Fatalf("%v", err)
	}
	// The task its first repository names is still found by them.
	if _, err = m.Prepare(ctx, first); err != nil {
		t.Fatalf("the grown task is no longer found by its first repository: %v", err)
	}
	// An added clone is checked for unpushed work like the first.
	write(t, filepath.Join(clone, "agent.txt"), "work\n")
	gitTest(t, clone, "add", "agent.txt")
	gitTest(t, clone, "commit", "-m", "Agent work")
	if err = m.Remove(ctx, "dev", "", false); err == nil {
		t.Fatal("removed a sandbox with an unpushed commit in an added repository")
	}
	if _, _, err = m.AddRepositories(ctx, Request{Task: "missing", Repositories: add.Repositories}); err == nil {
		t.Fatal("added to a task that does not exist")
	}
}

func TestARepositoryIsMountedAsPickedAndTakenOutAgain(t *testing.T) {
	t.Parallel()
	payments, _ := remoteFixture(t)
	ledger, _ := remoteFixture(t)
	_, host := remoteFixture(t)
	m, f := managerFixture(t)
	paymentsURL := "https://forge.invalid/team/payments.git"
	ledgerURL := "https://forge.invalid/team/ledger.git"
	f.remotes[paymentsURL] = "file://" + payments
	f.remotes[ledgerURL] = "file://" + ledger
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	author := "Person <person@example.com>"
	if _, err := m.Prepare(ctx, Request{Sandbox: "dev", Task: "refunds", Author: author, Repositories: []RepoInput{{Source: paymentsURL, Branch: "main"}}}); err != nil {
		t.Fatal(err)
	}
	// A task of clones mounts a directory the picker says to mount.
	add := Request{Task: "refunds", Author: author, Mount: true, Repositories: []RepoInput{{Source: host, Name: "notes", Branch: "main"}, {Source: ledgerURL, Branch: "main", Clone: true}}}
	task, _, err := m.AddRepositories(ctx, add)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range task.Repositories {
		if r.Mounted != (r.Name == "notes") {
			t.Fatalf("%+v", task.Repositories)
		}
	}
	work := filepath.Join(f.root, "dev", "work", "refunds")
	if task, err = m.RemoveRepository(ctx, "refunds", "notes", false); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(filepath.Join(work, "notes")); err == nil {
		t.Fatal("the mount stayed in the task")
	}
	if _, err = os.Stat(filepath.Join(host, ".git")); err != nil {
		t.Fatal("the host's checkout went with its mount")
	}
	// A clone with work the forge lacks stays, unless forced.
	clone := filepath.Join(work, "ledger")
	write(t, filepath.Join(clone, "agent.txt"), "work\n")
	if _, err = m.RemoveRepository(ctx, "refunds", "ledger", false); err == nil || !strings.Contains(err.Error(), "rm-repo --force refunds ledger") {
		t.Fatalf("%v", err)
	}
	if task, err = m.RemoveRepository(ctx, "refunds", "ledger", true); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(clone); err == nil {
		t.Fatal("the forced clone stayed")
	}
	if len(task.Repositories) != 1 || task.Repositories[0].Name != "payments" {
		t.Fatalf("%+v", task.Repositories)
	}
	if _, err = m.RemoveRepository(ctx, "refunds", "payments", false); err == nil || !strings.Contains(err.Error(), "only repository") {
		t.Fatalf("%v", err)
	}
}

func TestATaskAliasIsTakenWhereverItsIDIs(t *testing.T) {
	t.Parallel()
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	ctx := context.Background()
	for _, name := range []string{"dev", "ci"} {
		if _, err := m.Create(ctx, Request{Sandbox: name, Env: "dev"}, false); err != nil {
			t.Fatal(err)
		}
	}
	req := func(sandbox, task string) Request {
		return Request{Sandbox: sandbox, Task: task, Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Branch: "feat/refunds"}}}
	}
	for sandbox, task := range map[string]string{"dev": "refunds", "ci": "audit"} {
		if _, err := m.Prepare(ctx, req(sandbox, task)); err != nil {
			t.Fatal(err)
		}
	}
	task, err := m.AliasTask("refunds", "billing")
	if err != nil || task.ID != "refunds" || task.Alias != "billing" {
		t.Fatalf("%+v %v", task, err)
	}
	if b, _, err := m.Definition(Request{Task: "billing"}); err != nil || b.Name != "dev" {
		t.Fatalf("%s %v", b.Name, err)
	}
	if p, err := m.Prepare(ctx, Request{Task: "billing"}); err != nil || p.Task != "refunds" {
		t.Fatalf("%+v %v", p, err)
	}
	for _, name := range []string{"audit", "billing"} {
		if _, err := m.AliasTask("audit", name); name == "billing" && (err == nil || !strings.Contains(err.Error(), "names task refunds already")) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := m.AliasTask("refunds", "audit"); err == nil || !strings.Contains(err.Error(), "names task audit already") {
		t.Fatalf("%v", err)
	}
	if _, err := m.AliasTask("billing", "Not A Name"); err == nil {
		t.Fatal("an invalid name was taken")
	}
	// Its own ID takes the alias away.
	if task, err := m.AliasTask("billing", "refunds"); err != nil || task.Alias != "" {
		t.Fatalf("%+v %v", task, err)
	}
	if _, err := m.AliasTask("refunds", "billing"); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(ctx, "dev", "billing", false); err != nil {
		t.Fatal(err)
	}
	if b, _ := m.sandbox("dev"); len(b.Tasks) != 0 {
		t.Fatalf("%+v", b.Tasks)
	}
}

func TestATaskWorksOnTheForgesDefaultBranchAndRunsTheAgentChosen(t *testing.T) {
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	// The host reaches the forge as well, to read its default branch.
	global := filepath.Join(t.TempDir(), "gitconfig")
	write(t, global, "[include]\n\tpath = "+os.Getenv("GIT_CONFIG_GLOBAL")+"\n[url \"file://"+remote+"\"]\n\tinsteadOf = "+url+"\n")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	bin := t.TempDir()
	seen := filepath.Join(t.TempDir(), "agent")
	for _, a := range []string{"claude", "codex"} {
		mustWriteExecutable(t, filepath.Join(bin, a), []byte("#!/bin/sh\nprintf '%s' \"$(basename \"$0\") $*|$UNIBOX_AGENT\" > "+Quote(seen)+"\n"))
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// With co-authors off the session names its agent, as the hook takes it.
	off := false
	if err := m.Paths.SaveEnvValues(EnvValues{CoAuthor: &off}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	ran := func(req Request) string {
		t.Helper()
		os.Remove(seen)
		if err := m.Run(ctx, req, strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(seen)
		return string(got)
	}
	// No branch: the forge's default one. The env's agent runs.
	if got := ran(Request{Sandbox: "dev", Task: "refunds", Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url}}}); got != "claude --dangerously-skip-permissions|Claude" {
		t.Fatalf("ran %q", got)
	}
	// The host asked the forge nothing; the clone found main.
	b, err := m.sandbox("dev")
	if err != nil || b.Tasks[0].Repositories[0].Branch != "" || gitTest(t, filepath.Join(f.root, "dev", "work", "refunds", "payments"), "branch", "--show-current") != "main" {
		t.Fatalf("%+v %v", b.Tasks, err)
	}
	// Another agent the sandbox has, as sbx's kit for it starts it; the
	// task remembers it for the next resume.
	if got := ran(Request{Task: "refunds", Agent: "codex"}); got != "codex --dangerously-bypass-approvals-and-sandbox|Codex" {
		t.Fatalf("ran %q", got)
	}
	// herdr, which sees sbx and not the agent, is told which it is.
	if !slices.Equal(f.hostEnv, []string{"HERDR_AGENT=codex"}) {
		t.Fatalf("sbx was given %q", f.hostEnv)
	}
	if got := ran(Request{Task: "refunds"}); !strings.HasPrefix(got, "codex ") {
		t.Fatalf("resumed %q", got)
	}
	// One it does not have is named, with the env's.
	err = m.Run(ctx, Request{Task: "refunds", Agent: "opencode"}, strings.NewReader(""), io.Discard, io.Discard, nil)
	if err == nil || !strings.Contains(err.Error(), "sandbox dev has no opencode; its env runs claude") {
		t.Fatalf("%v", err)
	}
}

func TestACloneFollowsTheForgesRedirectOnceAndQuietly(t *testing.T) {
	remote, _ := remoteFixture(t)
	moved := remote + "-moved.git"
	if err := os.Symlink(remote, moved); err != nil {
		t.Fatal(err)
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	// git warns of a redirect on each request to the URL as given, as it
	// does for GitLab's without .git.
	bin := t.TempDir()
	mustWriteExecutable(t, filepath.Join(bin, "git"), []byte("#!/bin/sh\ncase \" $* \" in *' file://"+remote+" '*) echo 'warning: redirecting to file://"+moved+"/' >&2 ;; esac\nexec "+Quote(real)+" \"$@\"\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	work := t.TempDir()
	task := api.Task{ID: "t", Directory: work, Repositories: []api.Repository{{Name: "payments", URL: "file://" + remote, Branch: "main"}}}
	for range 2 {
		var errout bytes.Buffer
		c := exec.Command("sh", "-c", prepareScript(task))
		c.Stderr = &errout
		if err := c.Run(); err != nil {
			t.Fatalf("%v: %s", err, errout.String())
		}
		if strings.Contains(errout.String(), "redirecting") {
			t.Fatalf("warned: %s", errout.String())
		}
	}
	if got := gitTest(t, filepath.Join(work, "payments"), "remote", "get-url", "origin"); got != "file://"+moved {
		t.Fatalf("origin %q", got)
	}
}

func TestABranchTheForgeLacksIsMadeInTheSandboxFromItsBaseAndNotPushed(t *testing.T) {
	t.Parallel()
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	req := Request{Sandbox: "dev", Task: "local", Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Name: "payments", Branch: "feat/mine", Base: "main", Clone: true, Fork: true}}}
	if _, err := m.Prepare(ctx, req); err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(f.root, "dev", "work", "local", "payments")
	if got := gitTest(t, clone, "branch", "--show-current"); got != "feat/mine" {
		t.Fatal(got)
	}
	if out := gitTest(t, remote, "branch", "--list", "feat/mine"); out != "" {
		t.Fatalf("the branch reached the forge: %s", out)
	}
	// Prepared again, the task keeps its own branch - asked for with no
	// base too, as where a branch started is no part of a task.
	if _, err := m.Prepare(ctx, req); err != nil {
		t.Fatal(err)
	}
	again := req
	again.Repositories = []RepoInput{{Source: url, Name: "payments", Branch: "feat/mine", Clone: true}}
	if _, err := m.Prepare(ctx, again); err != nil {
		t.Fatal(err)
	}
	// No branch is the forge's default, found by the clone in the sandbox,
	// and a branch made there with no base starts from it.
	plain := Request{Sandbox: "dev", Task: "plain", Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Name: "payments", Clone: true}}}
	if _, err := m.Prepare(ctx, plain); err != nil {
		t.Fatal(err)
	}
	if got := gitTest(t, filepath.Join(f.root, "dev", "work", "plain", "payments"), "branch", "--show-current"); got != "main" {
		t.Fatal(got)
	}
	headed := Request{Sandbox: "dev", Task: "headed", Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Name: "payments", Branch: "feat/other", Clone: true, Fork: true}}}
	if _, err := m.Prepare(ctx, headed); err != nil {
		t.Fatal(err)
	}
	if got := gitTest(t, filepath.Join(f.root, "dev", "work", "headed", "payments"), "branch", "--show-current"); got != "feat/other" {
		t.Fatal(got)
	}
	// Without a base, a branch the forge lacks is refused, naming it.
	req.Task, req.Repositories[0].Base, req.Repositories[0].Fork = "none", "", false
	if _, err := m.Prepare(ctx, req); err == nil {
		t.Fatal("a branch the forge lacks was taken without a base")
	}
}

func TestATaskIsRemovedWhileAnotherTaskOfItsSandboxHasASession(t *testing.T) {
	t.Parallel()
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	for _, task := range []string{"done", "busy"} {
		if _, err := m.Prepare(ctx, Request{Sandbox: "dev", Task: task, Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Name: "payments", Branch: "main"}}}); err != nil {
			t.Fatal(err)
		}
	}
	// A session works in busy: it holds the sandbox shared and its task.
	usage, err := m.usage("dev", true)
	if err != nil {
		t.Fatal(err)
	}
	defer usage.Close()
	session, err := LockFile(filepath.Join(m.Paths.Config, "locks", "dev-task-busy.lock"), false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if err := m.Remove(ctx, "dev", "done", false); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(ctx, "dev", "busy", false); err == nil || !strings.Contains(err.Error(), "has an active session") {
		t.Fatalf("%v", err)
	}
	b, _ := m.sandbox("dev")
	if len(b.Tasks) != 1 || b.Tasks[0].ID != "busy" {
		t.Fatalf("%+v", b.Tasks)
	}
	if _, err := os.Stat(filepath.Join(f.root, "dev", "work", "done")); err == nil {
		t.Fatal("the removed task's directory stayed")
	}
}

func TestARecreatedSandboxsTasksArePreparedWhenResumed(t *testing.T) {
	t.Parallel()
	remote, host := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	for _, req := range []Request{
		{Sandbox: "dev", Task: "cloned", Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Name: "payments", Branch: "main"}}},
		{Sandbox: "dev", Task: "kept", Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Name: "payments", Branch: "main"}}},
		{Sandbox: "dev", Task: "local", Repositories: []RepoInput{{Source: host, Name: "checkout"}}},
	} {
		if _, err := m.Prepare(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	mounted := len(f.called("mount "))
	if err := m.Recreate(ctx, "dev", false); err != nil {
		t.Fatal(err)
	}
	// Nothing of a task is made again by the recreate itself.
	if got := len(f.called("mount ")); got != mounted {
		t.Fatalf("mounted %d times, %d before", got, mounted)
	}
	for _, task := range []string{"cloned", "kept", "local"} {
		if _, err := os.Stat(filepath.Join(f.root, "dev", "work", task)); err == nil {
			t.Fatalf("%s was prepared by the recreate", task)
		}
	}
	if missing, stray, err := m.MountDrift(ctx, mustSandbox(t, m, "dev")); err != nil || len(missing) != 0 || len(stray) != 0 {
		t.Fatalf("%v %v %v", missing, stray, err)
	}
	// A task never resumed since is removed as it is, with nothing to check.
	if err := m.Remove(ctx, "dev", "cloned", false); err != nil {
		t.Fatal(err)
	}
	// Resumed, a task is mounted or cloned again.
	for _, task := range []string{"kept", "local"} {
		_, _, usage, taskLock, err := m.prepare(ctx, Request{Sandbox: "dev", Task: task}, true)
		if err != nil {
			t.Fatal(err)
		}
		usage.Close()
		taskLock.Close()
	}
	if _, err := os.Stat(filepath.Join(f.root, "dev", "work", "kept", "payments", ".git")); err != nil {
		t.Fatal(err)
	}
	if got := len(f.called("mount ")); got != mounted+1 {
		t.Fatalf("mounted %d times, %d before", got, mounted)
	}
	b := mustSandbox(t, m, "dev")
	if len(b.Tasks) != 2 || b.Tasks[0].State != "ready" || b.Tasks[1].State != "ready" {
		t.Fatalf("%+v", b.Tasks)
	}
}

func mustSandbox(t *testing.T, m *Manager, name string) api.Sandbox {
	t.Helper()
	b, err := m.sandbox(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestForceDiscardsWorkOnlyTheSandboxHas(t *testing.T) {
	t.Parallel()
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Prepare(ctx, Request{Sandbox: "dev", Task: "notes", Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Name: "payments", Branch: "main"}}}); err != nil {
		t.Fatal(err)
	}
	// A file beside the clones goes with the task; work in a clone the
	// forge lacks holds it back.
	write(t, filepath.Join(f.root, "dev", "work", "notes", ".scratch"), "kept by nobody\n")
	notes := filepath.Join(f.root, "dev", "work", "notes", "payments", "draft.md")
	write(t, notes, "not committed\n")
	if err := m.Recreate(ctx, "dev", false); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("%v", err)
	}
	if err := m.Recreate(ctx, "dev", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(notes); err == nil {
		t.Fatal("the forced recreate kept what the sandbox held")
	}
	write(t, notes, "kept by nobody\n")
	if err := m.Remove(ctx, "dev", "notes", false); err == nil || !strings.Contains(err.Error(), "task rm --force notes") {
		t.Fatalf("%v", err)
	}
	if err := m.Remove(ctx, "dev", "notes", true); err != nil {
		t.Fatal(err)
	}
	if b, _ := m.sandbox("dev"); len(b.Tasks) != 0 {
		t.Fatalf("%+v", b.Tasks)
	}
}

func TestATasksAgentsAreToldItsRepositoriesAndTheirInstructions(t *testing.T) {
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	adrs := "https://forge.invalid/arch/adrs.git"
	f.remotes[url], f.remotes[adrs] = "file://"+remote, "file://"+remote
	sandboxes := filepath.Dir(m.Config.Envs["dev"].Files[0])
	write(t, filepath.Join(sandboxes, "dev.unibox.yaml"), `instructions: |
  Answer in Czech.
repos:
  adrs:
    url: https://forge.invalid/arch/adrs.git
    default: always
    instructions: |
      A new decision is a new record.
  payments:
    url: https://forge.invalid/team/payments.git
    instructions: Money is in cents.
`)
	bin, seen := t.TempDir(), filepath.Join(t.TempDir(), "agent")
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte("#!/bin/sh\npwd > "+Quote(seen)+"\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	req := Request{Sandbox: "dev", Task: "pricing", Author: "Person <person@example.com>", Branch: "main", Repositories: []RepoInput{{Source: url, Name: "payments"}, {Source: adrs, Name: "adrs", Branch: "main", Context: true}}}
	if err := m.Run(ctx, req, strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	task := filepath.Join(f.root, "dev", "work", "pricing")
	b, err := os.ReadFile(filepath.Join(task, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Task pricing", "- `payments/` - work in it, on main.", "- `adrs/` - read it, on main; change and commit nothing there.", "## Env dev\n\nAnswer in Czech.", "## adrs\n\nA new decision is a new record.", "## payments\n\nMoney is in cents."} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("no %q in\n%s", want, b)
		}
	}
	if link, err := os.Readlink(filepath.Join(task, "CLAUDE.md")); err != nil || link != "AGENTS.md" {
		t.Fatalf("%q %v", link, err)
	}
	// The agent starts above the repositories, where it is told of them.
	if got, _ := os.ReadFile(seen); !strings.HasSuffix(strings.TrimSpace(string(got)), "/work/pricing") {
		t.Fatalf("started in %s", got)
	}
	// What it reads is told in its order, unibox's file as the next
	// session gets it, though the link to it is the name claude reads.
	write(t, filepath.Join(f.root, "dev", "home", ".claude", "CLAUDE.md"), "Be brief.\n")
	f.setState("dev", "running")
	told, err := m.AgentInstructions(ctx, "pricing", "")
	if err != nil {
		t.Fatal(err)
	}
	if !told.Read || len(told.Files) != 2 || told.Files[0].Content != "Be brief.\n" || !strings.HasSuffix(told.Files[1].Path, "/work/pricing/CLAUDE.md") || told.Files[1].Link != "AGENTS.md" || !told.Files[1].Unibox || !strings.Contains(told.Files[1].Content, "## payments") {
		t.Fatalf("%+v", told)
	}
	f.setState("dev", "stopped")
	if told, err = m.AgentInstructions(ctx, "pricing", ""); err != nil || told.Read || len(told.Files) != 1 || !told.Files[0].Unibox {
		t.Fatalf("%+v %v", told, err)
	}
	// Without instructions the agent is still told the task's repositories.
	write(t, filepath.Join(sandboxes, "dev.unibox.yaml"), "ports: {}\n")
	if err := m.Run(ctx, Request{Task: "pricing"}, strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(task, "AGENTS.md")); err != nil || !strings.Contains(string(b), "- `adrs/` - read it") || strings.Contains(string(b), "## Env") {
		t.Fatalf("%s %v", b, err)
	}
}

func TestASessionSbxCouldNotStartIsSaidSo(t *testing.T) {
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	bin := t.TempDir()
	// sbx exec exits 125 when it cannot run the command at all.
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 125\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	err := m.Run(ctx, Request{Sandbox: "dev", Task: "pay", Branch: "main", Repositories: []RepoInput{{Source: url, Name: "payments"}}}, strings.NewReader(""), io.Discard, io.Discard, nil)
	if err == nil || !strings.Contains(err.Error(), "sbx could not start claude in sandbox dev") {
		t.Fatalf("%v", err)
	}
}

func TestASandboxListsTheAgentsItsMixinsInstall(t *testing.T) {
	m, _ := managerFixture(t)
	bin := t.TempDir()
	// Mixins such as Docker's for Codex and Copilot install the CLI alone.
	for _, c := range []string{"codex", "copilot"} {
		mustWriteExecutable(t, filepath.Join(bin, c), []byte("#!/bin/sh\n"))
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	b, err := m.Create(context.Background(), Request{Sandbox: "dev", Env: "dev"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(b.Agents)); !slices.Contains(got, "codex") || !slices.Contains(got, "copilot") || b.Agents["codex"][0] != "codex" {
		t.Fatalf("%v", b.Agents)
	}
}

func TestRunWithRemoveTakesTheTaskAwayOnlyWhenItsWorkIsOnTheForge(t *testing.T) {
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	adrs := "https://forge.invalid/arch/adrs.git"
	f.remotes[url], f.remotes[adrs] = "file://"+remote, "file://"+remote
	bin := t.TempDir()
	// The agent leaves a file behind when told to, in the repository it
	// works in; the task's AGENTS.md is unibox's and keeps nothing.
	leave := filepath.Join(t.TempDir(), "leave")
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte("#!/bin/sh\n[ ! -e "+Quote(leave)+" ] || echo draft > payments/draft.txt\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	req := func(task string) Request {
		return Request{Sandbox: "dev", Task: task, Remove: true, Author: "Person <person@example.com>", Branch: "main", Repositories: []RepoInput{{Source: url, Name: "payments"}, {Source: adrs, Name: "adrs", Branch: "main", Context: true}}}
	}
	if err := m.Run(ctx, req("quick"), strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.root, "dev", "work", "quick")); err == nil {
		t.Fatal("a clean task stayed")
	}
	write(t, leave, "")
	if err := m.Run(ctx, req("drafty"), strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	b, _ := m.sandbox("dev")
	if len(b.Tasks) != 1 || b.Tasks[0].ID != "drafty" {
		t.Fatalf("%+v", b.Tasks)
	}
	if _, err := os.Stat(filepath.Join(f.root, "dev", "work", "drafty", "payments", "draft.txt")); err != nil {
		t.Fatal("the draft of a task kept is gone")
	}
}

func TestTheRepositoriesTasksHeldAreRecentTheNewestFirst(t *testing.T) {
	t.Parallel()
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	adrs := "https://forge.invalid/arch/adrs.git"
	f.remotes[url], f.remotes[adrs] = "file://"+remote, "file://"+remote
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Prepare(ctx, Request{Sandbox: "dev", Task: "one", Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Name: "payments", Branch: "main"}}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.AddRepositories(ctx, Request{Task: "one", Repositories: []RepoInput{{Source: adrs, Name: "adrs", Branch: "main"}}}); err != nil {
		t.Fatal(err)
	}
	// A task gone leaves its repositories recent.
	if err := m.Remove(ctx, "dev", "one", true); err != nil {
		t.Fatal(err)
	}
	recent, err := m.Paths.RecentRepos("dev")
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 2 || recent[0].URL != adrs || recent[1].URL != url || recent[0].Env != "dev" {
		t.Fatalf("%+v", recent)
	}
	// Those of another env's sandboxes are not this env's.
	if other, err := m.Paths.RecentRepos("ops"); err != nil || len(other) != 0 {
		t.Fatalf("%v %+v", err, other)
	}
	if err := m.Paths.ForgetRecent("dev", adrs); err != nil {
		t.Fatal(err)
	}
	if recent, _ = m.Paths.RecentRepos(""); len(recent) != 1 || recent[0].URL != url {
		t.Fatalf("%+v", recent)
	}
}

func TestResumeContinuesTheAgentsLastConversationInTheTask(t *testing.T) {
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	bin, seen := t.TempDir(), filepath.Join(t.TempDir(), "agent")
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte("#!/bin/sh\nprintf '%s|%s\\n' \"$*\" \"$HOME\" > "+Quote(seen)+"\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	run := func(req Request) (args, home string) {
		t.Helper()
		if err := m.Run(ctx, req, strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(seen)
		args, home, _ = strings.Cut(strings.TrimSpace(string(b)), "|")
		return args, home
	}
	// The first session has nothing to continue.
	args, home := run(Request{Sandbox: "dev", Task: "pricing", Author: "Person <person@example.com>", Branch: "main", Repositories: []RepoInput{{Source: url, Name: "payments"}}})
	if strings.Contains(args, "--continue") {
		t.Fatalf("%q", args)
	}
	// Once claude has a conversation of the session's directory, the next
	// continues it, unless asked to start afresh.
	// The fake runs the guest's /work in a directory of its own.
	dir := filepath.Join(f.root, "dev", "work", "pricing", "payments")
	conversations := filepath.Join(home, ".claude", "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(dir, "-"))
	write(t, filepath.Join(conversations, "s.jsonl"), "{}\n")
	if args, _ = run(Request{Task: "pricing"}); args != "--dangerously-skip-permissions --continue" {
		t.Fatalf("%q", args)
	}
	if args, _ = run(Request{Task: "pricing", New: true}); args != "--dangerously-skip-permissions" {
		t.Fatalf("%q", args)
	}
}

func TestATasksConversationsOutliveARecreateOfItsSandbox(t *testing.T) {
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	bin, seen := t.TempDir(), filepath.Join(t.TempDir(), "agent")
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" > "+Quote(seen)+"\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	run := func(req Request) string {
		t.Helper()
		if err := m.Run(ctx, req, strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(seen)
		return strings.TrimSpace(string(b))
	}
	for _, task := range []string{"pricing", "pricing-2"} {
		run(Request{Sandbox: "dev", Task: task, Author: "Person <person@example.com>", Branch: "main", Repositories: []RepoInput{{Source: url, Name: "payments"}}})
	}
	// The fake runs the guest's /work and home in directories of its own.
	home := filepath.Join(f.root, "dev", "home")
	conversation := func(task string) string {
		dir := filepath.Join(f.root, "dev", "work", task, "payments")
		return filepath.Join(home, ".claude", "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(dir, "-"), "s.jsonl")
	}
	write(t, conversation("pricing"), "pricing's\n")
	write(t, conversation("pricing-2"), "pricing-2's\n")
	// A session's end keeps its task's conversations, and only its own,
	// though another task's directory begins with its name.
	run(Request{Task: "pricing"})
	listed, err := exec.Command("tar", "-tzf", m.Paths.conversationsFile("pricing")).Output()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(listed), filepath.Base(filepath.Dir(conversation("pricing")))) || strings.Contains(string(listed), "pricing-2") {
		t.Fatalf("%s", listed)
	}
	// A recreate keeps every task's before the sandbox goes. The tasks wait,
	// neither cloned nor given them, until each is resumed, which gets its
	// own back.
	if err := m.Recreate(ctx, "dev", false); err != nil {
		t.Fatal(err)
	}
	b, err := m.sandbox("dev")
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range b.Tasks {
		if task.State != "pending" {
			t.Fatalf("%s is %s", task.ID, task.State)
		}
		if _, err := os.Stat(filepath.Join(f.root, "dev", "work", task.ID)); err == nil {
			t.Fatalf("%s was prepared by the recreate", task.ID)
		}
	}
	if args := run(Request{Task: "pricing"}); args != "--dangerously-skip-permissions --continue" {
		t.Fatalf("%q", args)
	}
	run(Request{Task: "pricing-2"})
	for _, task := range []string{"pricing", "pricing-2"} {
		if b, err := os.ReadFile(conversation(task)); err != nil || string(b) != task+"'s\n" {
			t.Fatalf("%s: %q %v", task, b, err)
		}
	}
	// sbx keeps claude's conversations on a disk a recreate leaves, so
	// they may be there already: what is there stays, and nothing fails.
	if out, err := exec.Command("tar", "--version").Output(); err == nil && strings.Contains(string(out), "GNU tar") {
		b, err := m.sandbox("dev")
		if err != nil {
			t.Fatal(err)
		}
		write(t, conversation("pricing"), "pricing's, and more\n")
		var said strings.Builder
		m.Log = &said
		m.restoreConversations(ctx, b, b.Tasks[0])
		if strings.Contains(said.String(), "not put back") || strings.Contains(said.String(), "tar:") {
			t.Fatal(said.String())
		}
		if got, _ := os.ReadFile(conversation("pricing")); string(got) != "pricing's, and more\n" {
			t.Fatalf("%q", got)
		}
		m.Log = io.Discard
	}
	// What the host kept goes with the task.
	if _, err := os.Stat(m.Paths.conversationsFile("pricing")); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(ctx, "dev", "pricing", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.Paths.conversationsFile("pricing")); !os.IsNotExist(err) {
		t.Fatalf("the kept conversations stayed: %v", err)
	}
	// And so does the sandbox's, so a task of the same name starts afresh.
	if _, err := os.Stat(conversation("pricing")); !os.IsNotExist(err) {
		t.Fatalf("the sandbox's conversations stayed: %v", err)
	}
	if b, err := os.ReadFile(conversation("pricing-2")); err != nil || string(b) != "pricing-2's\n" {
		t.Fatalf("another task's conversations went: %q %v", b, err)
	}
}

func TestCodexContinuesASessionRecordedInItsDirectory(t *testing.T) {
	t.Parallel()
	a := FindAgent("codex")
	if got := a.Resume([]string{"codex", "--dangerously-bypass-approvals-and-sandbox"}); !slices.Equal(got, []string{"codex", "resume", "--last", "--dangerously-bypass-approvals-and-sandbox"}) {
		t.Fatalf("%q", got)
	}
	home := t.TempDir()
	write(t, filepath.Join(home, "sessions", "2026", "10", "29", "rollout-1.jsonl"), `{"type":"session_meta","payload":{"id":"x","cwd":"/work/pricing/api"}}`+"\n")
	had := func(dir string) bool {
		c := exec.Command("sh", "-c", "dir="+Quote(dir)+"; "+a.HadSession)
		c.Env = append(os.Environ(), "CODEX_HOME="+home)
		return c.Run() == nil
	}
	if !had("/work/pricing/api") || had("/work/pricing") || had("/work/other") {
		t.Fatal("codex's sessions were not told apart by directory")
	}
}

func TestCopilotResumesTheLastSessionOfItsDirectoryNotTheLastOfAll(t *testing.T) {
	t.Parallel()
	a := FindAgent("copilot")
	home := t.TempDir()
	session := func(id, cwd string, age time.Duration) {
		dir := filepath.Join(home, "session-state", id)
		write(t, filepath.Join(dir, "workspace.yaml"), "id: "+id+"\ncwd: "+cwd+"\n")
		write(t, filepath.Join(dir, "events.jsonl"), "{}\n")
		when := time.Now().Add(-age)
		if err := os.Chtimes(filepath.Join(dir, "events.jsonl"), when, when); err != nil {
			t.Fatal(err)
		}
	}
	session("older", "/work/pricing", 2*time.Hour)
	session("newer", "/work/pricing", time.Hour)
	// The last of all is another task's, which copilot --continue would take.
	session("other", "/work/billing", time.Minute)
	session("nested", "/work/pricing/api", 0)
	resumed := func(dir string) string {
		c := exec.Command("sh", "-c", "set -u; dir="+Quote(dir)+"\nif "+a.HadSession+"; then printf '%s ' "+quoteArgs(a.Resume([]string{"copilot", "--yolo"}))+"; fi")
		c.Env = append(os.Environ(), "COPILOT_HOME="+home)
		out, err := c.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	if got := resumed("/work/pricing"); got != "copilot --yolo --resume=newer" {
		t.Fatalf("%q", got)
	}
	if got := resumed("/work/fresh"); got != "" {
		t.Fatalf("%q", got)
	}
	// A session copilot started and left before any conversation has no
	// events, and copilot will not resume it.
	write(t, filepath.Join(home, "session-state", "empty", "workspace.yaml"), "id: empty\ncwd: /work/empty\n")
	if got := resumed("/work/empty"); got != "" {
		t.Fatalf("%q", got)
	}
}

func TestRunSaysWhatItDoesUntilTheAgentTakesTheTerminal(t *testing.T) {
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	bin := t.TempDir()
	mustWriteExecutable(t, filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 0\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	said := []string{}
	m.Progress = func(what string) { said = append(said, what) }
	if err := m.Run(ctx, Request{Sandbox: "dev", Task: "pricing", Author: "Person <person@example.com>", Branch: "main", Repositories: []RepoInput{{Source: url, Name: "payments"}}}, strings.NewReader(""), io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	agent := slices.Index(said, "preparing claude")
	if !slices.Contains(said, "preparing task pricing") || agent < 0 || agent+1 >= len(said) || said[agent+1] != "" || said[len(said)-1] != "" {
		t.Fatalf("%q", said)
	}
}

func TestATaskOfNoRepositoryIsADirectoryOfItsOwn(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Prepare(ctx, Request{Sandbox: "dev", Bare: true}); err == nil || !strings.Contains(err.Error(), "needs a name") {
		t.Fatalf("%v", err)
	}
	prepared, err := m.Prepare(ctx, Request{Sandbox: "dev", Task: "scratch", Bare: true})
	if err != nil || prepared.Directory != "/work/scratch" || prepared.Task != "scratch" {
		t.Fatalf("%v %+v", err, prepared)
	}
	if info, err := os.Stat(filepath.Join(f.root, "dev", "work", "scratch")); err != nil || !info.IsDir() {
		t.Fatalf("%v", err)
	}
	// Asked again, it is the task there is.
	if again, err := m.Prepare(ctx, Request{Sandbox: "dev", Task: "scratch", Bare: true}); err != nil || again.Task != "scratch" {
		t.Fatalf("%v %+v", err, again)
	}
}

func TestATaskOfOneContextRepositoryStartsAboveIt(t *testing.T) {
	t.Parallel()
	work := api.Task{Directory: "/work/t", Repositories: []api.Repository{{Name: "api"}}}
	read := api.Task{Directory: "/work/t", Repositories: []api.Repository{{Name: "spec", Context: true}}}
	if got := sessionDir(work, ""); got != "/work/t/api" {
		t.Fatal(got)
	}
	if got := sessionDir(read, ""); got != "/work/t" {
		t.Fatal(got)
	}
	if got := sessionDir(api.Task{Directory: "/work/t"}, ""); got != "/work/t" {
		t.Fatal(got)
	}
}

func TestAFreshTaskNameIsTwoWordsNoTaskHas(t *testing.T) {
	t.Parallel()
	taken := map[string]bool{}
	for range 200 {
		name := FreshTaskName(func(n string) bool { return taken[n] })
		if taken[name] || ValidName(name) != nil || strings.Count(name, "-") < 1 {
			t.Fatal(name)
		}
		taken[name] = true
	}
}

// TestALockedTaskIsKeptFromEveryRemoval: a task keeps when it was made; a
// locked one is removed neither by task rm, forced or not, nor with its
// sandbox, nor by destroy, and a run that read it before keeps the lock;
// unlocked, it goes.
func TestALockedTaskIsKeptFromEveryRemoval(t *testing.T) {
	t.Parallel()
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(-time.Second)
	req := Request{Sandbox: "dev", Task: "refunds", Author: "Person <person@example.com>", Repositories: []RepoInput{{Source: url, Branch: "feat/refunds"}}}
	if _, err := m.Prepare(ctx, req); err != nil {
		t.Fatal(err)
	}
	b, _ := m.sandbox("dev")
	if len(b.Tasks) != 1 || b.Tasks[0].Created.Before(before) || b.Tasks[0].Locked {
		t.Fatalf("a new task: %+v", b.Tasks)
	}
	created := b.Tasks[0].Created
	task, err := m.LockTask("refunds", true)
	if err != nil || !task.Locked {
		t.Fatalf("%+v %v", task, err)
	}
	for _, force := range []bool{false, true} {
		if err := m.Remove(ctx, "dev", "refunds", force); err == nil || !strings.Contains(err.Error(), "is locked") {
			t.Fatalf("forced %v: %v", force, err)
		}
	}
	if err := m.Remove(ctx, "dev", "", true); err == nil || !strings.Contains(err.Error(), "holds locked task refunds") {
		t.Fatalf("the sandbox: %v", err)
	}
	if err := m.Destroy(ctx, DestroyOptions{Force: true}); err == nil || !strings.Contains(err.Error(), "locked task refunds") {
		t.Fatalf("destroy: %v", err)
	}
	// Prepared again, the task keeps its lock and when it was made.
	if _, err := m.Prepare(ctx, Request{Task: "refunds"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := m.sandbox("dev"); len(b.Tasks) != 1 || !b.Tasks[0].Locked || !b.Tasks[0].Created.Equal(created) {
		t.Fatalf("prepared again: %+v", b.Tasks)
	}
	if _, err := m.LockTask("refunds", false); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(ctx, "dev", "refunds", false); err != nil {
		t.Fatal(err)
	}
}

// TestASpecsBranchesAreCheckedAsTheForgeAndCheckoutHaveThem: a new branch
// is one there is not; one taken is there; a mounted checkout's new
// branch starts from the branch it is on.
func TestASpecsBranchesAreCheckedAsTheForgeAndCheckoutHaveThem(t *testing.T) {
	t.Parallel()
	remote, host := remoteFixture(t)
	url := "https://forge.invalid/team/payments.git"
	gitTest(t, host, "remote", "set-url", "origin", url)
	gitTest(t, host, "config", "url.file://"+remote+".insteadOf", url)
	from := func(b string) *string { return &b }
	repo := func(source, branch string, create bool, base *string) SpecRepo {
		return SpecRepo{Repo: host, Source: source, Branch: SpecBranch{Name: branch, Create: create, From: base}}
	}
	for want, r := range map[string]SpecRepo{
		"":                  repo(SourceMount, "feat/new", true, from("main")),
		"branch_exists":     repo(SourceMount, "feat/refunds", true, from("main")),
		"base_mismatch":     repo(SourceMount, "feat/new", true, from("develop")),
		"branch_missing":    repo(SourceMount, "feat/gone", false, nil),
		"branch_exists ":    repo(SourceClone, "feat/refunds", true, from("main")),
		"base_missing":      repo(SourceClone, "feat/new", true, from("develop")),
		"branch_missing ":   repo(SourceClone, "feat/gone", false, nil),
		"  ":                repo(SourceClone, "feat/refunds", false, nil),
		"   ":               repo(SourceClone, "feat/new", true, from("main")),
		"mount_unavailable": {Repo: url, Source: SourceMount, Branch: SpecBranch{Name: "main"}},
	} {
		s := RunSpec{Kind: RunSpecKind, Env: "dev", Repos: []SpecRepo{r}}
		needs, err := SpecNeeds(context.Background(), s.Request(), s)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if len(needs) > 0 {
			got = needs[0].Code
		}
		if got != strings.TrimSpace(want) {
			t.Errorf("%+v: %+v, want %q", r, needs, want)
		}
	}
}

// TestASessionMarksItsTaskUsed: a task is used when a session of it starts
// and when it ends, and a task written from an older reading keeps it.
func TestASessionMarksItsTaskUsed(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	b, err := m.Create(context.Background(), Request{Sandbox: "dev", Env: "dev"}, false)
	if err != nil {
		t.Fatal(err)
	}
	stale := api.Task{ID: "first", Sandbox: "dev", State: "ready"}
	if err := m.Paths.State(func(s *State) error { putTask(s, b, stale); return nil }); err != nil {
		t.Fatal(err)
	}
	used := func() time.Time {
		s, _ := m.Paths.ReadState()
		return s.Sandboxes["dev"].Tasks[0].Used
	}
	u, err := m.usage("dev", true)
	if err != nil {
		t.Fatal(err)
	}
	r, l, err := m.recordRun(b, stale, "claude")
	if err != nil {
		t.Fatal(err)
	}
	started := used()
	if started.IsZero() {
		t.Fatal("a session started marks nothing")
	}
	if err := m.Paths.State(func(s *State) error { putTask(s, b, stale); return nil }); err != nil {
		t.Fatal(err)
	}
	if !used().Equal(started) {
		t.Fatal("a task written from an older reading took its use back")
	}
	m.finishRun(b, r, l, u, nil, nil)
	if !used().After(started) {
		t.Fatal("a session ended marks nothing")
	}
}
