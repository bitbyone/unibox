package unibox

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReposAreLayeredFromTheTeamToThePersonsEnv(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	sandboxes := filepath.Dir(m.Config.Envs["dev"].Files[0])
	root := filepath.Dir(sandboxes)
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "unibox.yaml"), `repos:
  adrs: {url: https://gitlab.example.com/arch/adrs.git, ref: main, default: always, description: Decisions}
  spec: https://gitlab.example.com/biz/spec.git
`)
	write(t, filepath.Join(sandboxes, "dev.unibox.yaml"), "repos:\n  spec: {default: on, ref: develop}\n")
	m.Config.Repos = map[string]IndexedRepo{"mine": {URL: "git@github.com:me/notes.git"}, "elsewhere": {Default: RepoOn}}
	ec := m.Config.Envs["dev"]
	ec.Repos = map[string]IndexedRepo{"adrs": {Default: RepoOff}}
	m.Config.Envs["dev"] = ec
	env, err := m.Config.LoadEnv("dev")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]IndexedRepo{
		"adrs": {URL: "https://gitlab.example.com/arch/adrs.git", Ref: "main", Default: RepoOff, Description: "Decisions", TeamDescription: "Decisions", From: FromRepo, DefaultFrom: FromYours},
		"spec": {URL: "https://gitlab.example.com/biz/spec.git", Ref: "develop", Default: RepoOn, From: FromRepo, DefaultFrom: FromEnv},
		"mine": {URL: "git@github.com:me/notes.git", Default: RepoOff, From: FromYoursAll},
	}
	if len(env.Repos) != len(want) {
		t.Fatalf("%+v", env.Repos)
	}
	for name, r := range want {
		if env.Repos[name] != r {
			t.Errorf("%s: %+v", name, env.Repos[name])
		}
	}
	for _, bad := range []string{"repos:\n  x: {default: on}\n", "repos:\n  x: not a forge\n", "repos:\n  x: {url: https://h/x.git, default: sometimes}\n"} {
		write(t, filepath.Join(sandboxes, "dev.unibox.yaml"), bad)
		if _, err := m.Config.LoadEnv("dev"); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestAPersonsReposAreWrittenAndASwitchThatChangesNothingDropped(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	sandboxes := filepath.Dir(m.Config.Envs["dev"].Files[0])
	write(t, filepath.Join(sandboxes, "dev.unibox.yaml"), "repos:\n  adrs: {url: https://gitlab.example.com/arch/adrs.git, default: on}\n")
	if err := m.SetRepo(Scope{}, "notes", IndexedRepo{URL: "https://github.com/me/notes.git", Default: RepoAlways}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetRepo(Scope{Env: "dev"}, "api", IndexedRepo{URL: "https://gitlab.example.com/x/api.git", Ref: "main"}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetRepoDefault(Scope{Env: "dev"}, "adrs", RepoAlways); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(m.Paths.Config, "config.yaml"))
	for _, s := range []string{"notes:\n        url: https://github.com/me/notes.git\n        default: always", "api:\n                url: https://gitlab.example.com/x/api.git\n                ref: main", "adrs:\n                default: always"} {
		if !strings.Contains(string(b), s) {
			t.Fatalf("no %q in\n%s", s, b)
		}
	}
	// Back to what the team says, the switch goes.
	if err := m.SetRepoDefault(Scope{Env: "dev"}, "adrs", RepoOn); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Config.Envs["dev"].Repos["adrs"]; ok {
		t.Fatalf("%+v", m.Config.Envs["dev"].Repos)
	}
	if err := m.RemoveRepo(Scope{Env: "dev"}, "adrs"); err == nil || !strings.Contains(err.Error(), "one of the team's stays") {
		t.Fatalf("%v", err)
	}
	if err := m.RemoveRepo(Scope{Env: "dev"}, "api"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetRepoDefault(Scope{Env: "dev"}, "nope", RepoOn); err == nil {
		t.Fatal("a switch for no repository was written")
	}
	if err := m.SetRepo(Scope{Env: "dev"}, "bad", IndexedRepo{URL: "not a forge"}); err == nil {
		t.Fatal("a repository with no forge address was written")
	}
	// A switch for one env goes with the repository of every env it
	// switched.
	if err := m.SetRepo(Scope{}, "gone", IndexedRepo{URL: "https://github.com/me/gone.git"}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetRepoDefault(Scope{Env: "dev"}, "gone", RepoOn); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveRepo(Scope{}, "gone"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Config.Envs["dev"].Repos["gone"]; ok {
		t.Fatalf("%+v", m.Config.Envs["dev"].Repos)
	}
	env, err := m.Config.LoadEnv("dev")
	if err != nil || env.Repos["notes"].Default != RepoAlways || env.Repos["adrs"].Default != RepoOn || len(env.Repos) != 2 {
		t.Fatalf("%+v %v", env.Repos, err)
	}
}

func TestAPersonsReposAndPortsAreWrittenForEveryEnvOfAnEnvRepo(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	sandboxes := filepath.Dir(m.Config.Envs["dev"].Files[0])
	write(t, filepath.Join(sandboxes, "dev.unibox.yaml"), "ports:\n  vite: {port: 5173}\nrepos:\n  adrs: {url: https://gitlab.example.com/arch/adrs.git}\n")
	scope := Scope{Env: "dev", EnvRepo: true}
	if err := m.SetRepo(scope, "notes", IndexedRepo{URL: "https://github.com/me/notes.git"}); err == nil || !strings.Contains(err.Error(), "in no repository") {
		t.Fatalf("an env of no repository took it: %v", err)
	}
	ec := m.Config.Envs["dev"]
	ec.Source = "https://GitHub.com/team/envs.git"
	m.Config.Envs["dev"] = ec
	if err := m.Paths.SaveConfig(m.Config); err != nil {
		t.Fatal(err)
	}
	if err := m.SetRepo(scope, "notes", IndexedRepo{URL: "https://github.com/me/notes.git"}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetRepoDefault(scope, "adrs", RepoAlways); err != nil {
		t.Fatal(err)
	}
	on := true
	if err := m.SetPortDefault(scope, "vite", &on); err != nil {
		t.Fatal(err)
	}
	c, err := m.Paths.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	mine := c.EnvRepos["github.com/team/envs"]
	if mine.Repos["notes"].URL != "https://github.com/me/notes.git" || mine.Repos["adrs"] != (IndexedRepo{Default: RepoAlways}) || mine.Ports["vite"] != (Port{Default: true}) || len(c.Envs["dev"].Repos) != 0 || len(c.Repos) != 0 {
		t.Fatalf("%+v", c)
	}
	env, err := c.LoadEnv("dev")
	if err != nil || env.Repos["adrs"].DefaultFrom != FromYoursEnvRepo || env.Repos["notes"].From != FromYoursEnvRepo || env.Ports["vite"].DefaultFrom != FromYoursEnvRepo {
		t.Fatalf("%v %+v %+v", err, env.Repos, env.Ports)
	}
	// Back to what the team says, and with nothing left, the env repo goes.
	if err := m.SetPortDefault(scope, "vite", nil); err != nil {
		t.Fatal(err)
	}
	if err := m.SetRepoDefault(scope, "adrs", ""); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveRepo(scope, "notes"); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveRepo(scope, "notes"); err == nil || !strings.Contains(err.Error(), "for the env repo github.com/team/envs") {
		t.Fatalf("%v", err)
	}
	if c, _ := m.Paths.LoadConfig(); c.EnvRepos != nil {
		t.Fatalf("%+v", c.EnvRepos)
	}
}

func TestThePersonsDescriptionOfATeamsRepositoryIsAddedToTheTeamsAndToldThePlanner(t *testing.T) {
	m, _ := managerFixture(t)
	sandboxes := filepath.Dir(m.Config.Envs["dev"].Files[0])
	write(t, filepath.Join(sandboxes, "dev.unibox.yaml"), "repos:\n  fe-my2n: {url: https://gitlab.example.com/ng/fe-my2n.git, description: Web app}\n")
	if err := m.SetRepoDescription(Scope{Env: "dev"}, "fe-my2n", "the ng frontend"); err != nil {
		t.Fatal(err)
	}
	c, err := m.Paths.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	m.Config = c
	cat, err := m.Catalog("dev", "", "")
	if err != nil {
		t.Fatal(err)
	}
	// The person's comes after the team's, which stays.
	if got := cat.Envs[0].Repos["fe-my2n"]; got.Description != "Web app\n\nthe ng frontend" || got.URL == "" {
		t.Fatalf("%+v", got)
	}
	// Taken back, the team's is told again, and nothing of the person's is left.
	if err := m.SetRepoDescription(Scope{Env: "dev"}, "fe-my2n", ""); err != nil {
		t.Fatal(err)
	}
	c, _ = m.Paths.LoadConfig()
	if _, ok := c.Envs["dev"].Repos["fe-my2n"]; ok {
		t.Fatalf("%+v", c.Envs["dev"].Repos)
	}
	m.Config = c
	if env, _ := m.Config.LoadEnv("dev"); env.Repos["fe-my2n"].Description != "Web app" {
		t.Fatalf("%+v", env.Repos["fe-my2n"])
	}
}

func TestARepositoryIsFoundByItsNameACheckoutOrItsAddress(t *testing.T) {
	t.Parallel()
	_, host := remoteFixture(t)
	gitTest(t, host, "remote", "set-url", "origin", "git@gitlab.example.com:ng/fe-my2n.git")
	if err := os.MkdirAll(filepath.Join(host, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := Env{Name: "dev", Repos: map[string]IndexedRepo{
		"fe":   {URL: host},
		"spec": {URL: "https://gitlab.example.com/biz/spec.git"},
	}}
	ctx := context.Background()
	for ref, want := range map[string]string{
		"fe":                       "fe",
		host:                       "fe",
		filepath.Join(host, "src"): "fe",
		"https://gitlab.example.com/ng/fe-my2n.git": "fe",
		"https://gitlab.example.com/ng/fe-my2n":     "fe",
		"git@gitlab.example.com:biz/spec.git":       "spec",
		"https://gitlab.example.com/biz/spec":       "spec",
	} {
		if got, err := env.FindRepo(ctx, ref); err != nil || got != want {
			t.Errorf("%s: %q %v", ref, got, err)
		}
	}
	// The entry of the address itself wins over a checkout of it.
	env.Repos["fe-clone"] = IndexedRepo{URL: "https://gitlab.example.com/ng/fe-my2n.git"}
	if got, err := env.FindRepo(ctx, "git@gitlab.example.com:ng/fe-my2n.git"); err != nil || got != "fe-clone" {
		t.Fatalf("%q %v", got, err)
	}
	env.Repos["fe-again"] = IndexedRepo{URL: "https://gitlab.example.com/ng/fe-my2n"}
	if _, err := env.FindRepo(ctx, "https://gitlab.example.com/ng/fe-my2n.git"); err == nil || !strings.Contains(err.Error(), "fe-again, fe-clone") {
		t.Fatal(err)
	}
	if _, err := env.FindRepo(ctx, "https://gitlab.example.com/ng/other.git"); err == nil || !strings.Contains(err.Error(), "unibox repo add") {
		t.Fatal(err)
	}
	if _, err := env.FindRepo(ctx, "~/no/such/dir"); err == nil || !strings.Contains(err.Error(), "no directory") {
		t.Fatal(err)
	}
}

func TestARepositoryIsLocatedWhereverItIsNamed(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	ops := m.Config.Envs["dev"]
	ops.Repos = map[string]IndexedRepo{"devices": {URL: "https://gitlab.example.com/og/devices.git"}, "fe": {URL: "https://gitlab.example.com/ng/fe.git"}}
	dev := m.Config.Envs["dev"]
	dev.Repos = map[string]IndexedRepo{"devices": {URL: "https://gitlab.example.com/ng/devices.git"}, "fe": {URL: "https://gitlab.example.com/ng/fe.git"}}
	m.Config.Envs = map[string]EnvConfig{"dev": dev, "ops": ops}
	m.Config.Repos = map[string]IndexedRepo{"spec": {URL: "https://gitlab.example.com/biz/spec.git"}}
	ctx := context.Background()
	// One address named in two envs is both.
	got, err := m.LocateRepo(ctx, "git@gitlab.example.com:ng/fe.git", "")
	if err != nil || len(got) != 2 || got[0].Scope != (Scope{Env: "dev"}) || got[1].Scope != (Scope{Env: "ops"}) {
		t.Fatalf("%+v %v", got, err)
	}
	// One named for every env is written there, once.
	if got, err := m.LocateRepo(ctx, "spec", "", "ops"); err != nil || len(got) != 1 || got[0].Scope != (Scope{}) || got[0].Env != "ops" {
		t.Fatalf("%+v %v", got, err)
	}
	// A name two addresses go by is no one repository, but is in one env.
	if _, err := m.LocateRepo(ctx, "devices", ""); err == nil || !strings.Contains(err.Error(), "-e") {
		t.Fatal(err)
	}
	if got, err := m.LocateRepo(ctx, "devices", "ops"); err != nil || len(got) != 1 || got[0].Env != "ops" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := m.LocateRepo(ctx, "nope", ""); err == nil || !strings.Contains(err.Error(), "no env names") {
		t.Fatal(err)
	}
}

// TestACheckoutOfARepositoryNamedByItsAddressIsMountedNotNamedAgain: the
// person's checkout of a repository the index names by its forge's
// address is that one's, mounted from then on; an entry naming the
// checkout a second time is taken into it, and one gone is as if unsaid.
func TestACheckoutOfARepositoryNamedByItsAddressIsMountedNotNamedAgain(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	_, host := remoteFixture(t)
	gitTest(t, host, "remote", "set-url", "origin", "git@gitlab.example.com:ng/fe-my2n.git")
	ctx := context.Background()
	if err := m.SetRepo(Scope{}, "fe-my2n", IndexedRepo{URL: "https://gitlab.example.com/ng/fe-my2n.git"}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetRepo(Scope{Env: "dev"}, "ng-fe-my2n", IndexedRepo{URL: host, Default: RepoOn, Description: "the ng frontend"}); err != nil {
		t.Fatal(err)
	}

	name, ok := m.CheckoutOf(ctx, Scope{}, host)
	if !ok || name != "fe-my2n" {
		t.Fatalf("%q %v", name, ok)
	}
	merged, err := m.RecordCheckout(Scope{}, name, host)
	if err != nil || len(merged) != 1 || merged[0] != "ng-fe-my2n" {
		t.Fatalf("%v %v", merged, err)
	}
	env, err := m.Config.LoadEnv("dev")
	if err != nil {
		t.Fatal(err)
	}
	r, named := env.Repos["fe-my2n"]
	if _, twice := env.Repos["ng-fe-my2n"]; twice || !named || r.LocalPath() == "" || r.Default != RepoOn || r.Description != "the ng frontend" {
		t.Fatalf("%+v", env.Repos)
	}
	if got, err := env.FindRepo(ctx, "https://gitlab.example.com/ng/fe-my2n"); err != nil || got != "fe-my2n" {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := env.FindRepo(ctx, host); err != nil || got != "fe-my2n" {
		t.Fatalf("%q %v", got, err)
	}
	if err := os.RemoveAll(host); err != nil {
		t.Fatal(err)
	}
	if r.LocalPath() != "" {
		t.Fatal("a checkout gone is still mounted")
	}
}

// TestACheckoutIsReadBackFromTheIndex: a checkout recorded for a repository
// named by its address alone - as unagit names them - or with more said of
// it is written into the index and read back from it by the next unibox.
func TestACheckoutIsReadBackFromTheIndex(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	_, host := remoteFixture(t)
	gitTest(t, host, "remote", "set-url", "origin", "git@gitlab.example.com:ng/api.git")
	if err := m.SetRepo(Scope{}, "api", IndexedRepo{URL: "https://gitlab.example.com/ng/api.git"}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetRepo(Scope{}, "web", IndexedRepo{URL: "https://gitlab.example.com/ng/web.git", Description: "the web"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RecordCheckout(Scope{}, "api", host); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RecordCheckout(Scope{}, "web", host); err != nil {
		t.Fatal(err)
	}
	again, err := Open(m.Paths, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	env, err := again.Config.LoadEnv("dev")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"api", "web"} {
		if r := env.Repos[name]; r.LocalPath() == "" {
			t.Fatalf("the checkout of %s was not read back: %+v", name, r)
		}
	}
}
