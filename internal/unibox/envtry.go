package unibox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// TryDir is the worktree of unibox's a branch of the person's own checkout
// repo is tried in: <cache>/env-worktrees/<checkout>-<digest>/<branch>.
func (p Paths) TryDir(repo, branch string) string {
	sum := sha256.Sum256([]byte(repo))
	name := filepath.Base(repo) + "-" + hex.EncodeToString(sum[:4])
	return filepath.Join(p.Cache, "env-worktrees", name, safeBranch.ReplaceAllString(branch, "-"))
}

var safeBranch = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// OwnBranches lists the branches of the person's own checkout to try: its
// remote's, fetched, newest first, then its own the remote lacks; with the
// branch the checkout is on, and the remote's default one. A checkout of
// no remote, or one that cannot be reached, lists its own alone.
func OwnBranches(ctx context.Context, repo string, ask bool, in io.Reader, out io.Writer) (branches []EnvBranch, current, main string, err error) {
	if origin, _ := gitOutput(ctx, repo, "remote", "get-url", "origin"); origin != "" {
		if branches, current, main, err = EnvBranches(ctx, repo, ask, in, out); err != nil {
			fmt.Fprintf(out, "%v; its own branches alone are offered\n", err)
			branches, err = nil, nil
		}
	}
	current, _ = gitOutput(ctx, repo, "branch", "--show-current")
	local, err := gitOutput(ctx, repo, "for-each-ref", "--sort=-committerdate", "--format=%(refname:lstrip=2)", "refs/heads")
	if err != nil {
		return nil, "", "", err
	}
	for _, name := range strings.Split(local, "\n") {
		if name != "" && !slices.ContainsFunc(branches, func(b EnvBranch) bool { return b.Name == name }) {
			branches = append(branches, EnvBranch{Name: name})
		}
	}
	return branches, current, main, nil
}

// tryRef is what a branch tried is taken from: the remote's, else the
// checkout's own.
func tryRef(ctx context.Context, repo, branch string) (string, error) {
	for _, ref := range []string{"refs/remotes/origin/" + branch, "refs/heads/" + branch} {
		if _, err := gitOutput(ctx, repo, "rev-parse", "--verify", "--quiet", ref); err == nil {
			return ref, nil
		}
	}
	return "", fmt.Errorf("%s has no branch %s, nor has its remote; unibox env branch lists those there are", repo, branch)
}

// AddTryWorktree puts a worktree of the person's checkout repo at dir, on
// the branch to try, detached: no branch of theirs is made or moved, and
// their checkout stays as it is.
func AddTryWorktree(ctx context.Context, repo, dir, branch string) error {
	ref, err := tryRef(ctx, repo, branch)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		if err := tryClean(ctx, dir); err != nil {
			return err
		}
		_, err := gitOutput(ctx, dir, "checkout", "--quiet", "--detach", ref)
		return err
	}
	// One left behind by hand is forgotten first.
	_, _ = gitOutput(ctx, repo, "worktree", "prune")
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	if _, err := gitOutput(ctx, repo, "worktree", "add", "--quiet", "--detach", dir, ref); err != nil {
		return fmt.Errorf("git could not make a worktree of %s on %s: %w", repo, branch, err)
	}
	return nil
}

// UpdateTryWorktree brings a worktree of a branch tried up to the branch as
// it is now - its remote's, fetched, else the checkout's own - and says
// whether it moved; one with changes of the person's is left as it is.
func UpdateTryWorktree(ctx context.Context, repo, dir, branch string) (bool, error) {
	if origin, _ := gitOutput(ctx, repo, "remote", "get-url", "origin"); origin != "" {
		if err := runQuiet(userGit(ctx, false, "-C", repo, "fetch", "--prune", "--quiet", "origin")); err != nil {
			return false, fmt.Errorf("could not reach the remote of %s: %w", repo, err)
		}
	}
	ref, err := tryRef(ctx, repo, branch)
	if err != nil {
		return false, err
	}
	before, _ := gitOutput(ctx, dir, "rev-parse", "HEAD")
	after, err := gitOutput(ctx, repo, "rev-parse", ref)
	if err != nil || before == after {
		return false, err
	}
	if err := tryClean(ctx, dir); err != nil {
		return false, err
	}
	if _, err := gitOutput(ctx, dir, "checkout", "--quiet", "--detach", ref); err != nil {
		return false, err
	}
	return true, nil
}

// RemoveTryWorktree takes a worktree of a branch tried away, refusing one
// with changes of the person's, which are theirs to keep.
func RemoveTryWorktree(ctx context.Context, repo, dir string) error {
	if _, err := os.Stat(dir); err != nil {
		_, _ = gitOutput(ctx, repo, "worktree", "prune")
		return nil
	}
	if err := tryClean(ctx, dir); err != nil {
		return err
	}
	if _, err := gitOutput(ctx, repo, "worktree", "remove", dir); err != nil {
		return fmt.Errorf("git could not remove the worktree %s: %w", dir, err)
	}
	return nil
}

// tryClean refuses a worktree with changes, untracked files too: none of
// unibox's makes any, so they are the person's.
func tryClean(ctx context.Context, dir string) error {
	status, err := gitOutput(ctx, dir, "status", "--porcelain")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("the worktree %s has changes of yours; keep or drop them there first", dir)
	}
	return nil
}

// Retarget is the files of an env under from, named under to.
// Paths are compared as they resolve, as git names a repository by its
// real path and a file may be named through a link to it.
func Retarget(files []string, from, to string) []string {
	out := []string{}
	for _, f := range files {
		for _, base := range []string{from, realPath(from)} {
			if rel, err := filepath.Rel(base, realPath(f)); err == nil && !strings.HasPrefix(rel, "..") {
				f = filepath.Join(to, rel)
				break
			}
			if rel, err := filepath.Rel(base, f); err == nil && !strings.HasPrefix(rel, "..") {
				f = filepath.Join(to, rel)
				break
			}
		}
		out = append(out, f)
	}
	return out
}

// TriedBranch is the branch an env's files are tried from: one of its own
// checkout's in a worktree, or one other than its remote's default a clone
// of unibox's is on; "" when it is on what it should be.
func (ec EnvConfig) TriedBranch(ctx context.Context) string {
	if ec.Trying != nil {
		return ec.Trying.Branch
	}
	if ec.Source == "" {
		return ""
	}
	return OnBranch(ctx, ec.Repo)
}
