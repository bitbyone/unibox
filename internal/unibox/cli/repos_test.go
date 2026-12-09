package cli

import (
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
