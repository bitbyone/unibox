package cli

import (
	"strings"
	"testing"

	"github.com/tobola/unibox/internal/unibox"
)

func TestLeavingTheRepositoriesSaysHowManyNotWhichEach(t *testing.T) {
	t.Parallel()
	repos := map[string]unibox.IndexedRepo{
		"adrs": {Default: unibox.RepoAlways},
		"api":  {Default: unibox.RepoOn, From: unibox.FromYoursAll},
		"web":  {Default: unibox.RepoOff},
		"spec": {Default: unibox.RepoOff},
	}
	if got, want := repoSummary("dev", repos), "4 repositories in env dev · 1 always · 1 on · 2 off · 1 context · 1 yours - unibox repo ls lists them"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}

func TestARepositoryOfYoursIsSwitchedForEveryEnv(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	if _, _, err := run(t, paths, "", "repo", "add", "notes", "https://github.com/jdoe/notes.git", "-g"); err != nil {
		t.Fatal(err)
	}
	if out, _, err := run(t, paths, "", "repo", "default", "notes", "always", "-g"); err != nil || !strings.Contains(out, "always for every env") {
		t.Fatalf("%v %s", err, out)
	}
	cfg, _ := paths.LoadConfig()
	if cfg.Repos["notes"].Default != unibox.RepoAlways {
		t.Fatalf("%+v", cfg.Repos["notes"])
	}
	if _, _, err := run(t, paths, "", "repo", "default", "nope", "on", "-g"); err == nil || !strings.Contains(err.Error(), "no repository nope for every env") {
		t.Fatalf("%v", err)
	}
}
