package cli

import (
	"strings"
	"testing"

	"github.com/tobola/unibox/internal/unibox"
)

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
