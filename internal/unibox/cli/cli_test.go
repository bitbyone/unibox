package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"
	"github.com/tobola/unibox/internal/testenv"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
	"github.com/tobola/unibox/internal/version"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestBranchOrderSupportsDefaultsAndIndividualOverrides(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		args     []string
		global   string
		branches []string
	}{
		{"shared", []string{"--branch", "feat/shared", "--repo", "./api", "--repo", "./web"}, "feat/shared", []string{"", ""}},
		{"override", []string{"--branch=feat/shared", "--repo=./api", "--repo", "./web", "--branch", "feat/web", "--repo", "./worker"}, "feat/shared", []string{"", "feat/web", ""}},
		{"per-repo", []string{"--repo", "https://forge.invalid/api.git", "--branch", "feat/api", "--repo", "https://forge.invalid/web.git", "--branch=feat/web"}, "", []string{"feat/api", "feat/web"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var req unibox.Request
			c := &cobra.Command{Use: "test", Run: func(*cobra.Command, []string) {}}
			taskFlags(c, &req)
			c.SetArgs(tc.args)
			if err := c.Execute(); err != nil {
				t.Fatal(err)
			}
			if req.Branch != tc.global {
				t.Fatal(req.Branch)
			}
			got := []string{}
			for _, r := range req.Repositories {
				got = append(got, r.Branch)
			}
			if !reflect.DeepEqual(got, tc.branches) {
				t.Fatalf("%v != %v", got, tc.branches)
			}
		})
	}
}

// TestCloneAndPushAfterARepositoryAreItsAlone: before the repositories,
// --clone and --push are the task's; after one, that one's.
func TestCloneAndPushAfterARepositoryAreItsAlone(t *testing.T) {
	t.Parallel()
	var req unibox.Request
	c := &cobra.Command{Use: "test", Run: func(*cobra.Command, []string) {}}
	taskFlags(c, &req)
	c.SetArgs([]string{"--mount", "--repo", "./web", "--repo", "./api", "--clone", "--push", "--repo", "./docs", "--clone=false"})
	if err := c.Execute(); err != nil {
		t.Fatal(err)
	}
	got := [][2]bool{}
	for _, r := range req.Repositories {
		got = append(got, [2]bool{r.Clone, r.Push})
	}
	if req.Clone || req.Push || !req.Mount || !reflect.DeepEqual(got, [][2]bool{{false, false}, {true, true}, {false, false}}) {
		t.Fatalf("task clone %v push %v mount %v, repos %v", req.Clone, req.Push, req.Mount, got)
	}
	var whole unibox.Request
	c = &cobra.Command{Use: "test", Run: func(*cobra.Command, []string) {}}
	taskFlags(c, &whole)
	c.SetArgs([]string{"--clone", "--push", "--repo", "./web"})
	if err := c.Execute(); err != nil {
		t.Fatal(err)
	}
	if !whole.Clone || !whole.Push || whole.Repositories[0].Clone {
		t.Fatalf("%+v", whole)
	}
	if err := mountOrClone(unibox.Request{Mount: true, Clone: true}); err == nil {
		t.Fatal("a task both mounted and cloned as a whole")
	}
}

// cliFixture is unibox configured with an env dev from a team's file,
// and no sbx: what needs it says so.
func cliFixture(t *testing.T) unibox.Paths {
	t.Helper()
	paths := unibox.Paths{Config: t.TempDir(), Cache: t.TempDir()}
	file := filepath.Join(t.TempDir(), "dev.sbxenv.yaml")
	if err := os.WriteFile(file, []byte("name: team-dev\nargs:\n  user: {required: true, description: Your user name}\n  region: {default: eu}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := paths.SaveConfig(unibox.Config{Context: unibox.Context{Env: "dev"}, Envs: map[string]unibox.EnvConfig{"dev": {Files: []string{file}}}}); err != nil {
		t.Fatal(err)
	}
	return paths
}

// run runs unibox with input, and returns what it printed and logged.
func run(t *testing.T, paths unibox.Paths, input string, args ...string) (string, string, error) {
	t.Helper()
	var out, log bytes.Buffer
	c := New(paths, strings.NewReader(input), &out, &log)
	c.SetArgs(args)
	err := c.Execute()
	return out.String(), log.String(), err
}

func addSandboxes(t *testing.T, paths unibox.Paths, names ...string) {
	t.Helper()
	err := paths.State(func(s *unibox.State) error {
		for _, name := range names {
			s.Sandboxes[name] = api.Sandbox{Name: name, Env: "dev", Runs: []api.Run{}, Tasks: []api.Task{
				{ID: name + "-task", Sandbox: name, Directory: "/work/" + name + "-task", Agent: "claude", State: "ready", Repositories: []api.Repository{{Name: "api", Branch: "feat/" + name}}},
			}}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestJSONListsAreSingleVersionedObjects(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	for _, args := range [][]string{{"env", "ls", "--json"}, {"config", "get", "--json"}, {"sandbox", "ls", "--json"}, {"task", "ls", "--json"}, {"context", "--json"}, {"var", "ls", "-e", "dev", "--json"}, {"version", "--json"}} {
		out, _, err := run(t, paths, "", args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		d := json.NewDecoder(strings.NewReader(out))
		var value map[string]any
		if err := d.Decode(&value); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if value["api_version"] != float64(api.Version) {
			t.Fatalf("%v: %v", args, value)
		}
		var extra any
		if err := d.Decode(&extra); err != io.EOF {
			t.Fatalf("%v: extra stdout: %v", args, err)
		}
	}
}

func TestConfigTakesItsKeysAlone(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	if _, _, err := run(t, paths, "", "config", "set", "stop_idle", "false"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := paths.LoadConfig()
	if cfg.StopIdle() {
		t.Fatal("stop_idle stayed on")
	}
	for _, args := range [][]string{{"config", "set", "stop_idel", "false"}, {"config", "set", "default_env", "absent"}, {"config", "set", "stop_idle", "maybe"}} {
		if _, _, err := run(t, paths, "", args...); err == nil {
			t.Fatalf("%v was taken", args)
		}
	}
}

func TestHelpListsHowATaskIsMade(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	out, _, err := run(t, paths, "", "run", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--repo", "repeat for several", "--branch", "shared branch", "--mount", "--clone", "--task", "--push", "--env"} {
		if !strings.Contains(out, want) {
			t.Fatalf("help lacks %s", want)
		}
	}
	if _, _, err := run(t, paths, "", "run", "--mount", "--clone", "."); err == nil {
		t.Fatal("--mount and --clone were taken together")
	}
}

func TestTasksListsEverySandboxAndResumeNeedsOnlyTheTask(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	addSandboxes(t, paths, "work", "personal")
	out, _, err := run(t, paths, "", "task", "ls")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"SANDBOX", "REPOSITORIES", "personal-task  personal", "work-task      work", "api@feat/work"} {
		if !strings.Contains(out, want) {
			t.Fatalf("tasks lacks %q:\n%s", want, out)
		}
	}
	if out, _, err = run(t, paths, "", "task", "ls", "-s", "personal"); err != nil || strings.Contains(out, "work-task") || !strings.Contains(out, "personal-task") {
		t.Fatalf("%v:\n%s", err, out)
	}
	// The sandbox is found from the task; what stops it then is the env's
	// arg not set.
	if _, _, err = run(t, paths, "", "resume", "personal-task"); err == nil || strings.Contains(err.Error(), "no sandbox chosen") {
		t.Fatalf("%v", err)
	}
	if _, _, err = run(t, paths, "", "resume", "nothing"); err == nil || !strings.Contains(err.Error(), "unibox task ls lists them") {
		t.Fatalf("%v", err)
	}
	// An alias is listed beside the ID.
	if out, _, err = run(t, paths, "", "task", "rename", "personal-task", "blog"); err != nil || !strings.Contains(out, "personal-task is also blog") {
		t.Fatalf("%v:\n%s", err, out)
	}
	if out, _, err = run(t, paths, "", "task", "ls"); err != nil || !strings.Contains(out, "ALIAS") || !strings.Contains(out, "personal-task  blog   personal") || !strings.Contains(out, "work-task      -      work") {
		t.Fatalf("%v:\n%s", err, out)
	}
}

func TestVersionIsTheReleaseAlone(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	for _, args := range [][]string{{"--version"}, {"version"}} {
		if out, _, err := run(t, paths, "", args...); err != nil || strings.TrimSpace(out) != version.String() {
			t.Fatalf("%v: %v %q", args, err, out)
		}
	}
	if out, _, err := run(t, paths, "", "version", "--json"); err != nil || !strings.Contains(out, `"version": "`+version.String()+`"`) {
		t.Fatalf("%v %s", err, out)
	}
}

func TestTheContextSaysTheSandboxAndEnvWhenNotTold(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	addSandboxes(t, paths, "work")
	out, _, err := run(t, paths, "", "context")
	// The context's env has one sandbox, which is it.
	if err != nil || !strings.Contains(out, "sandbox work, of env dev") {
		t.Fatalf("%v\n%s", err, out)
	}
	addSandboxes(t, paths, "personal")
	if _, _, err = run(t, paths, "", "sandbox", "stop"); err == nil || !strings.Contains(err.Error(), "personal, work") {
		t.Fatalf("%v", err)
	}
	if _, _, err = run(t, paths, "", "context", "use", "-s", "missing"); err == nil {
		t.Fatal("a missing sandbox became the context")
	}
	if _, _, err = run(t, paths, "", "context", "use", "-e", "missing"); err == nil {
		t.Fatal("a missing env became the context")
	}
	if out, _, err = run(t, paths, "", "context", "use", "-s", "personal"); err != nil || !strings.Contains(out, "personal") {
		t.Fatalf("%v\n%s", err, out)
	}
	// The sandbox is found; what stops it then is sbx, missing here.
	if _, _, err = run(t, paths, "", "sandbox", "stop"); err == nil || strings.Contains(err.Error(), "no sandbox chosen") {
		t.Fatalf("%v", err)
	}
	if out, _, err = run(t, paths, "", "context", "clear"); err != nil || strings.Contains(out, "personal") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestArgsAreKeptByEnvAndCheckedAgainstIt(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	out, _, err := run(t, paths, "", "var", "ls", "-e", "dev")
	if err != nil || !strings.Contains(out, "user") || !strings.Contains(out, "missing") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, _, err = run(t, paths, "", "var", "set", "-e", "dev", "user", "person"); err != nil {
		t.Fatal(err)
	}
	values, _ := paths.LoadEnvValues()
	if values.Envs["dev"]["user"] != "person" {
		t.Fatalf("%+v", values)
	}
	if _, _, err = run(t, paths, "", "var", "set", "-e", "absent", "user", "x"); err == nil {
		t.Fatal("an arg was set for an env that is not there")
	}
	if _, _, err = run(t, paths, "", "var", "rm", "-e", "dev", "user"); err != nil {
		t.Fatal(err)
	}
	if values, _ = paths.LoadEnvValues(); len(values.Envs["dev"]) != 0 {
		t.Fatalf("%+v", values)
	}

	// A value for every env is the env's while it has none of its own.
	if _, _, err = run(t, paths, "", "var", "set", "-g", "user", "everyone"); err != nil {
		t.Fatal(err)
	}
	if out, _, err = run(t, paths, "", "var", "ls", "-e", "dev"); err != nil || !strings.Contains(out, "everyone") || !strings.Contains(out, "global") {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, _, err = run(t, paths, "", "var", "ls", "-g"); err != nil || !strings.Contains(out, "everyone") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, _, err = run(t, paths, "", "var", "set", "-g", "-e", "dev", "user", "x"); err == nil {
		t.Fatal("--global and -e were taken together")
	}
	if _, _, err = run(t, paths, "", "var", "rm", "-g", "user"); err != nil {
		t.Fatal(err)
	}
	if values, _ = paths.LoadEnvValues(); len(values.Args) != 0 {
		t.Fatalf("%+v", values)
	}
}

func TestPortsAreSwitchedOnlyInARunningSandbox(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	cfg, _ := paths.LoadConfig()
	ec := cfg.Envs["dev"]
	ec.Ports = map[string]unibox.Port{"fe": {Spec: "3000:3000"}}
	cfg.Envs["dev"] = ec
	if err := paths.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, paths, "", "port", "on", "-s", "dev"); err == nil || !strings.Contains(err.Error(), "name a port") {
		t.Fatalf("%v", err)
	}
	// The ports are written by hand; no command writes them.
	if _, _, err := run(t, paths, "", "port", "set", "be", "--map", "1"); err == nil {
		t.Fatal("port set is still there")
	}
	if _, _, err := run(t, paths, "", "port", "on", "fe=13000", "-s", "dev"); err == nil {
		t.Fatal("a port was switched in a sandbox that is not running")
	}
	if cfg, _ = paths.LoadConfig(); cfg.Envs["dev"].Ports["fe"] != (unibox.Port{Spec: "3000:3000"}) {
		t.Fatalf("%+v", cfg.Envs["dev"].Ports)
	}
}

func TestDoctorSaysWhatIsMissing(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	out, _, err := run(t, paths, "", "doctor")
	if err == nil {
		t.Fatal("doctor passed without sbx")
	}
	for _, want := range []string{"sbx is not on PATH", "arg user", "unibox var set -e dev user"} {
		if !strings.Contains(out, want) {
			t.Fatalf("doctor lacks %q:\n%s", want, out)
		}
	}
}

func TestDestroyAsksAndAllRemovesUniboxsOwnFiles(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	cfg, _ := paths.LoadConfig()
	if _, _, err := run(t, paths, "", "destroy"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("%v", err)
	}
	// A token Windows keeps encrypted in unibox's directory is the
	// person's, and stays, as a keychain's item does elsewhere.
	token := filepath.Join(paths.Config, "secrets", "env_dev_github.dpapi")
	if err := os.MkdirAll(filepath.Dir(token), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(token, []byte("encrypted"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, said, err := run(t, paths, "", "destroy", "--all", "--yes")
	if err != nil || !strings.Contains(out, "unibox is as if never used here") || !strings.Contains(said, "but for your tokens and skills in") {
		t.Fatalf("%v %s\n%s", err, out, said)
	}
	if _, err := os.Stat(filepath.Join(paths.Config, "config.yaml")); !os.IsNotExist(err) {
		t.Fatalf("config stayed: %v", err)
	}
	if b, err := os.ReadFile(token); err != nil || string(b) != "encrypted" {
		t.Fatalf("the token went: %v", err)
	}
	if _, err := os.Stat(cfg.Envs["dev"].Files[0]); err != nil {
		t.Fatal("the env's file went")
	}
}

func TestRunTakesEitherAShellOrAnAgent(t *testing.T) {
	t.Parallel()
	paths := unibox.Paths{Config: t.TempDir(), Cache: t.TempDir()}
	for _, command := range []string{"run", "resume"} {
		_, _, err := run(t, paths, "", command, "refunds", "--shell", "--agent", "codex")
		if err == nil || !strings.Contains(err.Error(), "[agent shell] were all set") {
			t.Fatalf("%s: %v", command, err)
		}
	}
}

func TestSeveralRepositoriesAreNamedWithRepo(t *testing.T) {
	t.Parallel()
	paths := unibox.Paths{Config: t.TempDir(), Cache: t.TempDir()}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"run", "../web", "../api"}, "name several with --repo"},
		{[]string{"task", "prepare", "../web", "--repo", "../api"}, "do not mix"},
		{[]string{"task", "add-repo", "login", "../web", "../api"}, "accepts between 1 and 2 arg(s)"},
		{[]string{"task", "add-repo", "login", "../web", "--repo", "../api"}, "do not mix"},
	} {
		_, _, err := run(t, paths, "", c.args...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%v: %v", c.args, err)
		}
	}
}

func TestRepoRecentListsAnEnvsAloneAndForgetsThem(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	checkout := t.TempDir()
	err := paths.State(func(s *unibox.State) error {
		s.Recent = []unibox.RecentRepo{
			{Env: "dev", Path: checkout, URL: "https://forge.example.com/x/web.git"},
			{Env: "dev", URL: "https://forge.example.com/x/api.git"},
			{Env: "ops", URL: "https://forge.example.com/ops/infra.git"},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := run(t, paths, "", "repo", "recent")
	if err != nil || !strings.Contains(out, "x/web.git") || !strings.Contains(out, "x/api.git") || strings.Contains(out, "infra") {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, _, err = run(t, paths, "", "repo", "recent", "--all"); err != nil || !strings.Contains(out, "infra") {
		t.Fatalf("%v\n%s", err, out)
	}
	// A checkout is forgotten by its path, as typed; one never recorded is
	// said to be no recent one.
	if _, _, err = run(t, paths, "", "repo", "recent", "rm", checkout, "https://forge.example.com/x/api.git"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = run(t, paths, "", "repo", "recent", "rm", "https://forge.example.com/ops/infra.git"); err == nil || !strings.Contains(err.Error(), "no recent repository") {
		t.Fatalf("%v", err)
	}
	if out, _, err = run(t, paths, "", "repo", "recent", "--all"); err != nil || strings.Contains(out, "x/") || !strings.Contains(out, "infra") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestEveryListsCornerSaysTheContext(t *testing.T) {
	paths := cliFixture(t)
	var out, log bytes.Buffer
	o := &options{paths: paths, input: strings.NewReader(""), output: &out, log: &log}
	root := o.root()
	root.SetArgs([]string{"version"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	// The env the configuration defaults to, its sandbox not made.
	if got := ansi.Strip(o.contextCorner()); got != "context env dev" {
		t.Fatalf("%q", got)
	}
	err := paths.State(func(s *unibox.State) error {
		s.Sandboxes["personal"] = api.Sandbox{Name: "personal", Env: "dev"}
		s.Sandboxes["other"] = api.Sandbox{Name: "other", Env: "dev"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	o.manager.Config.Context = unibox.Context{Sandbox: "personal"}
	if got := ansi.Strip(o.contextCorner()); got != "context sandbox personal · env dev" {
		t.Fatalf("%q", got)
	}
	t.Setenv("UNIBOX_SANDBOX", "other")
	if got := ansi.Strip(o.contextCorner()); got != "context sandbox other (UNIBOX_SANDBOX) · env dev" {
		t.Fatalf("%q", got)
	}
	t.Setenv("UNIBOX_SANDBOX", "")
	o.manager.Config.Context = unibox.Context{}
	o.manager.Config.Envs["web"] = o.manager.Config.Envs["dev"]
	if got := ansi.Strip(o.contextCorner()); got != "no context" {
		t.Fatalf("%q", got)
	}
}

func TestRepoAddTakesTheCheckoutItIsIn(t *testing.T) {
	paths := cliFixture(t)
	home, _ := os.UserHomeDir()
	checkout := filepath.Join(home, "code", "Billing")
	if err := os.MkdirAll(filepath.Join(checkout, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("git", "init", "-q", checkout).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	// . deep in the checkout is its top, kept under ~ and named after it.
	t.Chdir(filepath.Join(checkout, "src"))
	if out, _, err := run(t, paths, "", "repo", "add", "."); err != nil || !strings.Contains(out, "billing (~/code/Billing)") {
		t.Fatalf("%v %s", err, out)
	}
	if _, _, err := run(t, paths, "", "repo", "add", "-g", "notes", checkout); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, paths, "", "repo", "add", "-g", "https://github.com/acme/spec.git"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := paths.LoadConfig()
	if got := cfg.Envs["dev"].Repos["billing"].URL; got != "~/code/Billing" {
		t.Fatalf("%q", got)
	}
	if cfg.Repos["notes"].URL != "~/code/Billing" || cfg.Repos["spec"].URL != "https://github.com/acme/spec.git" {
		t.Fatalf("%+v", cfg.Repos)
	}
	if _, _, err := run(t, paths, "", "repo", "add", "./gone"); err == nil || !strings.Contains(err.Error(), "no directory of this machine") {
		t.Fatalf("%v", err)
	}
	if _, _, err := run(t, paths, "", "repo", "rm", "-g", "notes"); err != nil {
		t.Fatal(err)
	}
}

func TestAPathUnderAHomeBehindALinkIsUnderTilde(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the home is USERPROFILE there")
	}
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	t.Setenv("HOME", link)
	resolved, _ := filepath.EvalSymlinks(real)
	if got := tildePath(filepath.Join(resolved, "code", "web")); got != "~/code/web" {
		t.Fatalf("%q", got)
	}
	if got := tildePath(filepath.Join(link, "code")); got != "~/code" {
		t.Fatalf("%q", got)
	}
}

// TestAPlanShowsWhereEachTaskOpens: the person reads where each terminal
// opens, each repository's branch and whether it is made, and the
// concerns that keep the plan from starting.
func TestAPlanShowsWhereEachTaskOpens(t *testing.T) {
	t.Parallel()
	str := func(s string) *string { return &s }
	spec := func(name string, repos ...unibox.SpecRepo) *unibox.RunSpec {
		return &unibox.RunSpec{Kind: unibox.RunSpecKind, Name: str(name), Env: "my2n-dev", Sandbox: str("my2n-dev"), Agent: str("claude"), Prompt: "Look at it's tests", Repos: repos}
	}
	p := unibox.Plan{Kind: unibox.PlanSpecKind, Summary: "refunds", Concerns: []string{"feat/old is no branch to start from"}, Blocks: []unibox.Block{
		{Type: unibox.BlockSplit, Direction: "columns", Sizes: []int{50, 50}, Children: []unibox.Block{
			{Type: unibox.BlockOrigin, Spec: spec("ledger", unibox.SpecRepo{Repo: "ledger", Source: unibox.SourceClone, Branch: unibox.SpecBranch{Name: "feat/refunds", Create: true, From: str("main")}})},
			{Type: unibox.BlockPane, Spec: spec("audit", unibox.SpecRepo{Repo: "audit-log", Source: unibox.SourceMount, Branch: unibox.SpecBranch{Name: "main"}})},
		}},
		{Type: unibox.BlockTab, Title: "docs", Children: []unibox.Block{{Type: unibox.BlockPane, Spec: spec("docs")}}},
	}}
	notes := "the team's notes"
	p.Steps = []unibox.Step{
		{Index: &unibox.IndexSpec{Kind: unibox.IndexSpecKind, Env: "my2n-dev", Name: "notes", URL: "https://forge/team/notes.git", Description: &notes}},
		{Describe: &unibox.DescribeSpec{Kind: unibox.DescribeSpecKind, Env: "my2n-dev", Repos: []string{"notes", "ledger"}}},
	}
	place := func(_, _, repo string) (string, string, string) {
		if repo == "audit-log" {
			return repo, "https://forge/team/audit-log.git", "~/code/audit-log"
		}
		return repo, "https://forge/team/" + repo + ".git", ""
	}
	got := planText(p, place)
	for _, want := range []string{"first, in order:", "1. index notes  https://forge/team/notes.git  env my2n-dev, taken by no task unasked", "       the team's notes",
		"2. describe in one session of the planning agent, env my2n-dev: notes, ledger", "! feat/old is no branch to start from", "cannot start with concerns", "here, split from this terminal:", "side by side 50 · 50",
		"ledger  env my2n-dev", "here, in this terminal", "ledger@feat/refunds · new from main  clone: https://forge/team/ledger.git", "audit-log@main  mount: ~/code/audit-log · https://forge/team/audit-log.git", "new tab docs", "no repository", "│ Look at it's tests"} {
		if !strings.Contains(got, want) {
			t.Errorf("%s\nwant %q", got, want)
		}
	}
}

func TestRepoDescribeSaysWhatARepositoryIsForThePerson(t *testing.T) {
	paths := cliFixture(t)
	if _, _, err := run(t, paths, "", "repo", "add", "fe-my2n", "https://gitlab.example.com/ng/fe-my2n.git"); err != nil {
		t.Fatal(err)
	}
	if out, _, err := run(t, paths, "", "repo", "describe", "fe-my2n", "the ng frontend"); err != nil || !strings.Contains(out, "described for env dev") {
		t.Fatalf("%v %s", err, out)
	}
	cfg, _ := paths.LoadConfig()
	if r := cfg.Envs["dev"].Repos["fe-my2n"]; r.Description != "the ng frontend" || r.URL == "" {
		t.Fatalf("%+v", r)
	}
	if _, _, err := run(t, paths, "", "repo", "describe", "fe-my2n", "-"); err != nil {
		t.Fatal(err)
	}
	cfg, _ = paths.LoadConfig()
	if r := cfg.Envs["dev"].Repos["fe-my2n"]; r.Description != "" || r.URL == "" {
		t.Fatalf("%+v", r)
	}
	if _, _, err := run(t, paths, "", "repo", "describe", "nope", "x"); err == nil || !strings.Contains(err.Error(), "a repository nope") {
		t.Fatalf("%v", err)
	}
}

func TestAToolAddsARepositoryByItsAddressAndDescribesItSo(t *testing.T) {
	paths := cliFixture(t)
	address := "https://gitlab.example.com/ng/fe-my2n.git"
	added := func() map[string]any {
		t.Helper()
		out, _, err := run(t, paths, "", "repo", "add", address, "--json")
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return got
	}
	if got := added(); got["repo"] != "fe-my2n" || got["added"] != true || got["url"] != address {
		t.Fatalf("%+v", got)
	}
	// Again, it is the one there: nothing is added twice.
	if got := added(); got["repo"] != "fe-my2n" || got["added"] != false {
		t.Fatalf("%+v", got)
	}
	// Described by its address, in the other spelling.
	if _, _, err := run(t, paths, "", "repo", "describe", "git@gitlab.example.com:ng/fe-my2n.git", "the ng frontend"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := paths.LoadConfig()
	if r := cfg.Envs["dev"].Repos["fe-my2n"]; r.Description != "the ng frontend" || r.URL != address {
		t.Fatalf("%+v", cfg.Envs["dev"].Repos)
	}
	// A name another address has is not taken over: its group tells it
	// apart, then the groups over that, then a number.
	for _, c := range []struct{ address, name string }{
		{"https://gitlab.example.com/og/fe-my2n.git", "og-fe-my2n"},
		{"git@gitlab.example.com:my2n/og/fe-my2n.git", "my2n-og-fe-my2n"},
		{"https://gitlab.example.com/fe-my2n.git", "fe-my2n-2"},
		// The same address spelled otherwise is the one there.
		{"https://gitlab.example.com/my2n/og/fe-my2n", "my2n-og-fe-my2n"},
	} {
		out, _, err := run(t, paths, "", "repo", "add", c.address, "--json")
		if err != nil || !strings.Contains(out, `"repo": "`+c.name+`"`) {
			t.Fatalf("%s: %v %s", c.address, err, out)
		}
	}
	cfg, _ = paths.LoadConfig()
	if r := cfg.Envs["dev"].Repos["fe-my2n"]; r.URL != address {
		t.Fatalf("%+v", r)
	}
}

func TestAddingForEveryEnvNeverMergesTwoRepositoriesNorNamesOneTwice(t *testing.T) {
	paths := cliFixture(t)
	add := func(args ...string) map[string]any {
		t.Helper()
		out, _, err := run(t, paths, "", append([]string{"repo", "add", "--json"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return got
	}
	add("devices", "https://gitlab.example.com/ng/devices.git", "-e", "dev")
	add("fe", "https://gitlab.example.com/ng/fe-my2n.git", "-e", "dev")
	// Another address of a name dev has is told apart, for every env.
	if got := add("-g", "https://gitlab.example.com/og/devices.git"); got["repo"] != "og-devices" || got["added"] != true {
		t.Fatalf("%+v", got)
	}
	// The address dev has as fe is fe for every env too: one repository.
	if got := add("-g", "git@gitlab.example.com:ng/fe-my2n.git"); got["repo"] != "fe" || got["added"] != true {
		t.Fatalf("%+v", got)
	}
	if got := add("-g", "https://gitlab.example.com/ng/fe-my2n"); got["repo"] != "fe" || got["added"] != false {
		t.Fatalf("%+v", got)
	}
	// Described by its address alone, where it is named: og-devices for
	// every env, fe in dev, whose own entry wins there.
	if _, _, err := run(t, paths, "", "repo", "describe", "https://gitlab.example.com/og/devices.git", "the old devices"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, paths, "", "repo", "describe", "git@gitlab.example.com:ng/fe-my2n.git", "the ng frontend"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := paths.LoadConfig()
	if cfg.Repos["og-devices"].Description != "the old devices" || cfg.Envs["dev"].Repos["fe"].Description != "the ng frontend" {
		t.Fatalf("%+v %+v", cfg.Repos, cfg.Envs["dev"].Repos)
	}
	if _, _, err := run(t, paths, "", "repo", "describe", "fe", "-"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, paths, "", "repo", "describe", "https://gitlab.example.com/nope.git", "x"); err == nil || !strings.Contains(err.Error(), "unibox repo add") {
		t.Fatalf("%v", err)
	}
}

// TestAnAgentIndexesARepositoryNamedByItsAddress: asked of an address,
// unibox says whether the env's index has it and whether the forge
// answers; indexed, it is the person's, for the env, taken by no task
// unasked - once, and never one the forge does not answer for.
func TestAnAgentIndexesARepositoryNamedByItsAddress(t *testing.T) {
	root := t.TempDir()
	bare, work := filepath.Join(root, "notes.git"), filepath.Join(root, "work")
	url := "https://forge.invalid/team/notes.git"
	global := filepath.Join(root, "gitconfig")
	if err := os.WriteFile(global, []byte("[user]\n\tname = T\n\temail = t@example.com\n[url \"file://"+bare+"\"]\n\tinsteadOf = "+url+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	for _, args := range [][]string{{"init", "-q", "--bare", "-b", "main", bare}, {"clone", "-q", bare, work}, {"-C", work, "commit", "-q", "--allow-empty", "-m", "x"}, {"-C", work, "push", "-q", "origin", "HEAD:main"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	paths := cliFixture(t)
	var out, log bytes.Buffer
	o := &options{paths: paths, input: strings.NewReader(""), output: &out, log: &log}
	c := o.root()
	c.SetArgs([]string{"version"})
	if err := c.Execute(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	resolve := func(source string) unibox.Resolution {
		t.Helper()
		catalog, err := o.manager.Catalog("dev", "", "")
		if err != nil {
			t.Fatal(err)
		}
		res, err := o.resolveRepo(ctx, "dev", catalog, source)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := resolve(url); res.Indexed != nil || !res.Reachable || res.DefaultBranch == nil || *res.DefaultBranch != "main" {
		t.Fatalf("%+v", res)
	}
	described := "the team's notes"
	got, err := o.indexRepo(ctx, "dev", unibox.IndexRequest{URL: url, Description: &described})
	if err != nil || !got.Added || got.Name != "notes" || got.Env != "dev" {
		t.Fatalf("%+v %v", got, err)
	}
	if again, err := o.indexRepo(ctx, "dev", unibox.IndexRequest{URL: url}); err != nil || again.Added || again.Name != "notes" {
		t.Fatalf("indexed twice: %+v %v", again, err)
	}
	if res := resolve(url); res.Indexed == nil || *res.Indexed != "notes" {
		t.Fatalf("%+v", res)
	}
	cfg, _ := paths.LoadConfig()
	if r := cfg.Envs["dev"].Repos["notes"]; r.URL != url || r.Description != described || r.Default != unibox.RepoOff {
		t.Fatalf("%+v", r)
	}
	// A spec of its own indexes, checked first: not what the forge lacks.
	other := "https://forge.invalid/team/notes-two.git"
	if err := os.WriteFile(global, []byte("[user]\n\tname = T\n\temail = t@example.com\n[url \"file://"+bare+"\"]\n\tinsteadOf = "+url+"\n\tinsteadOf = "+other+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := `{"kind":"unibox.index/v1","env":"dev","name":"notes-two","url":"` + other + `","description":null}`
	if out, _, err := run(t, paths, "", "apply", "--spec", spec); err != nil || !strings.Contains(out, "indexed notes-two for env dev") {
		t.Fatalf("%v %s", err, out)
	}
	if _, log, err := run(t, paths, "", "apply", "--spec", strings.ReplaceAll(spec, "notes-two", "gone")); err == nil || !strings.Contains(log, "forge_unreachable") {
		t.Fatalf("applied an index of what the forge lacks: %v %s", err, log)
	}
	// A plan of steps alone, started unasked with -y; again, its name is
	// the env's, and it is refused before anything is done.
	plan := `{"kind":"unibox.plan/v1","summary":"index notes","concerns":[],"steps":[` + strings.ReplaceAll(spec, "notes-two", "notes-three") + `],"blocks":[]}`
	if err := os.WriteFile(global, []byte("[user]\n\tname = T\n\temail = t@example.com\n[url \"file://"+bare+"\"]\n\tinsteadOf = "+url+"\n\tinsteadOf = "+other+"\n\tinsteadOf = https://forge.invalid/team/notes-three.git\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, _, err := run(t, paths, "", "-y", "apply", "--spec", plan); err != nil || !strings.Contains(out, "1. index notes-three") || !strings.Contains(out, "indexed notes-three for env dev") {
		t.Fatalf("%v %s", err, out)
	}
	if _, _, err := run(t, paths, "", "-y", "apply", "--spec", plan); err == nil || !strings.Contains(err.Error(), "has a repository notes-three already") {
		t.Fatalf("a plan indexed a name twice: %v", err)
	}
	gone := "https://forge.invalid/team/gone.git"
	if _, err := o.indexRepo(ctx, "dev", unibox.IndexRequest{URL: gone}); err == nil || !strings.Contains(err.Error(), "does not answer") {
		t.Fatalf("indexed what the forge has not: %v", err)
	}
	if res := resolve(gone); res.Reachable || res.Error == "" {
		t.Fatalf("%+v", res)
	}
	if _, err := o.indexRepo(ctx, "dev", unibox.IndexRequest{URL: root}); err == nil {
		t.Fatal("indexed a directory")
	}
}

// TestASocketsWorkWritesNothingOnTheAgentsTerminal: what unibox would say
// while a session's socket works - a port switched - goes nowhere, the
// terminal being the agent's; after, it writes as before.
func TestASocketsWorkWritesNothingOnTheAgentsTerminal(t *testing.T) {
	var said bytes.Buffer
	o := &options{manager: &unibox.Manager{Log: &said, Progress: func(string) { said.WriteString("spinner") }}}
	br := &unibox.Broker{Unasked: func(context.Context, unibox.Plan) ([]string, error) {
		fmt.Fprintln(o.manager.Log, "ports of sandbox dev: + vite")
		if o.manager.Progress != nil {
			o.manager.Progress("publishing")
		}
		return []string{"vite: on"}, nil
	}, Catalog: func() (unibox.Catalog, error) { return unibox.Catalog{}, nil }}
	o.quieten(br)
	if got, err := br.Unasked(context.Background(), unibox.Plan{}); err != nil || len(got) != 1 || said.Len() != 0 {
		t.Fatalf("%v %v %q", got, err, said.String())
	}
	fmt.Fprint(o.manager.Log, "after")
	if said.String() != "after" || o.manager.Progress == nil {
		t.Fatalf("%q", said.String())
	}
}
