package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tobola/unibox/internal/unibox"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
	return strings.TrimSpace(string(out))
}

// TestABranchOfYourOwnCheckoutIsTriedInAWorktree: the checkout stays on
// its branch, its envs are taken from a worktree of unibox's on the branch
// tried - where a new sbxenv file shows as not set up - and going back
// takes the worktree away.
func TestABranchOfYourOwnCheckoutIsTriedInAWorktree(t *testing.T) {
	root := t.TempDir()
	global := filepath.Join(root, "gitconfig")
	if err := os.WriteFile(global, []byte("[user]\n\tname = T\n\temail = t@example.com\n[init]\n\tdefaultBranch = main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	bare, checkout := filepath.Join(root, "envs.git"), filepath.Join(root, "envs")
	gitIn(t, root, "init", "-q", "--bare", bare)
	gitIn(t, root, "clone", "-q", bare, checkout)
	env := []byte("name: team\nkits: []\n")
	write := func(rel string) {
		t.Helper()
		f := filepath.Join(checkout, rel)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, env, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("sandboxes/team.sbxenv.yaml")
	gitIn(t, checkout, "add", ".")
	gitIn(t, checkout, "commit", "-q", "-m", "team")
	gitIn(t, checkout, "push", "-q", "origin", "main")
	gitIn(t, checkout, "switch", "-q", "-c", "feature/mirror")
	write("sandboxes/mirror.sbxenv.yaml")
	gitIn(t, checkout, "add", ".")
	gitIn(t, checkout, "commit", "-q", "-m", "mirror")
	gitIn(t, checkout, "push", "-q", "origin", "feature/mirror")
	gitIn(t, checkout, "switch", "-q", "main")
	gitIn(t, checkout, "branch", "-q", "-D", "feature/mirror")

	paths := unibox.Paths{Config: t.TempDir(), Cache: t.TempDir()}
	file := filepath.Join(checkout, "sandboxes", "team.sbxenv.yaml")
	if _, _, err := run(t, paths, "", "env", "add", "team", file); err != nil {
		t.Fatal(err)
	}
	if out, _, err := run(t, paths, "", "env", "branch", "-e", "team", "feature/mirror"); err != nil || !strings.Contains(out, "stays as it is") {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := gitIn(t, checkout, "branch", "--show-current"); got != "main" {
		t.Fatalf("the checkout moved to %s", got)
	}
	cfg, _ := paths.LoadConfig()
	ec := cfg.Envs["team"]
	dir := paths.TryDir(ec.Trying.Repo, "feature/mirror")
	if ec.Trying == nil || ec.Trying.Repo == dir || ec.Repo != dir || ec.Files[0] != filepath.Join(dir, "sandboxes", "team.sbxenv.yaml") {
		t.Fatalf("%+v", ec)
	}
	if _, err := os.Stat(filepath.Join(dir, "sandboxes", "mirror.sbxenv.yaml")); err != nil {
		t.Fatal(err)
	}
	if fresh := newEnvFiles(cfg); len(fresh) != 1 || filepath.Base(fresh[0].file) != "mirror.sbxenv.yaml" {
		t.Fatalf("%+v", fresh)
	}
	if got := envRepoBranchText(t.Context(), ec); !strings.HasSuffix(got, "→ trying feature/mirror") {
		t.Fatalf("%q", got)
	}
	// The branch moves on its remote; update follows it in the worktree.
	other := filepath.Join(root, "other")
	gitIn(t, root, "clone", "-q", "-b", "feature/mirror", bare, other)
	if err := os.WriteFile(filepath.Join(other, "sandboxes", "later.sbxenv.yaml"), env, 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, other, "add", ".")
	gitIn(t, other, "commit", "-q", "-m", "later")
	gitIn(t, other, "push", "-q", "origin", "feature/mirror")
	if out, _, err := run(t, paths, "", "env", "update", "team"); err != nil || !strings.Contains(out, "branch feature/mirror tried, updated") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "sandboxes", "later.sbxenv.yaml")); err != nil {
		t.Fatal(err)
	}
	if out, _, err := run(t, paths, "", "env", "branch", "-e", "team", "--default"); err != nil || !strings.Contains(out, "back to your checkout") {
		t.Fatalf("%v\n%s", err, out)
	}
	cfg, _ = paths.LoadConfig()
	if ec := cfg.Envs["team"]; ec.Trying != nil || ec.Files[0] != file {
		t.Fatalf("%+v", ec)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the worktree stayed: %v", err)
	}
}
