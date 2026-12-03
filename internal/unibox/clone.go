package unibox

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// scpLike is git's short form of an SSH address, user@host:path.
var driveLetter = regexp.MustCompile(`^[A-Za-z]:$`)

var scpLike = regexp.MustCompile(`^(?:[A-Za-z0-9._-]+@)?([A-Za-z0-9.-]+):([^/\\][^:]*)$`)

// IsGitURL says whether s is the address of a repository to clone, rather
// than a path on this host.
func IsGitURL(s string) bool {
	for _, scheme := range []string{"https://", "http://", "ssh://", "git://", "file://"} {
		if strings.HasPrefix(s, scheme) {
			return true
		}
	}
	return strings.Contains(s, "@") && scpLike.MatchString(s)
}

// ReposDir is where unibox clones the repositories init is given by
// address, one directory per host and path.
// addressParts are the host of a git address and the repository's path on
// it, without .git: one repository whether it is given over https or ssh.
func addressParts(address string) (host, path string, err error) {
	if m := scpLike.FindStringSubmatch(address); m != nil && !strings.Contains(address, "://") {
		host, path = m[1], m[2]
	} else {
		u, err := url.Parse(address)
		if err != nil {
			return "", "", fmt.Errorf("cannot read %s as a git address: %w", address, err)
		}
		host, path = cmp.Or(u.Hostname(), "local"), u.Path
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if path == "" {
		return "", "", fmt.Errorf("%s names no repository", address)
	}
	return host, path, nil
}

// EnvRepoKey names the repository an env's files are in, as config.yaml's
// env_repos are keyed: its host and path, whether unibox cloned it or the
// person's own checkout has it as its origin, else the checkout's path.
// "" for an env of no repository.
func EnvRepoKey(ec EnvConfig) string {
	for _, address := range []string{ec.Source, envRepoOrigin(ec.Repo)} {
		if host, path, err := addressParts(address); address != "" && err == nil && host != "local" {
			return strings.ToLower(host) + "/" + path
		}
	}
	return ec.Repo
}

func envRepoOrigin(repo string) string {
	if repo == "" {
		return ""
	}
	origin, _ := git(context.Background(), repo, "config", "--get", "remote.origin.url")
	return origin
}

func (p Paths) ReposDir() string { return filepath.Join(cmp.Or(p.Data, p.Config), "repos") }

// CloneDir is where the repository at address is cloned:
// <repos>/<host>/<path>, without .git.
func (p Paths) CloneDir(address string) (string, error) {
	host, path, err := addressParts(address)
	if err != nil {
		return "", err
	}
	parts := append([]string{p.ReposDir(), host}, strings.Split(path, "/")...)
	// file:///C:/x names a drive, kept as a directory C.
	if host == "local" && len(parts) > 2 && driveLetter.MatchString(parts[2]) {
		parts[2] = parts[2][:1]
	}
	for _, part := range parts[1:] {
		// Characters Windows forbids in a name are refused everywhere, so
		// a repository is kept under the same name on every system.
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `\:*?"<>|`) {
			return "", fmt.Errorf("%s names no repository unibox can keep", address)
		}
	}
	return filepath.Join(parts...), nil
}

// Clone clones the repository at address where CloneDir says, or finds the
// clone there is; it says whether it cloned. git runs as the user's own,
// with their credentials and on their terminal, asking there when it must
// and ask is set.
func (p Paths) Clone(ctx context.Context, address string, ask bool, in io.Reader, out io.Writer) (dir string, cloned bool, err error) {
	dir, err = p.CloneDir(address)
	if err != nil {
		return "", false, err
	}
	if _, err = os.Stat(dir); err == nil {
		origin, err := gitOutput(ctx, dir, "remote", "get-url", "origin")
		if err != nil {
			return "", false, fmt.Errorf("%s is there but is no clone unibox can use; move it away and run unibox init %s again", dir, address)
		}
		if origin != address {
			return "", false, fmt.Errorf("%s is a clone of %s, not %s; run unibox init %s to use it", dir, origin, address, dir)
		}
		return dir, false, nil
	}
	if err = os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", false, err
	}
	// The files as the repository has them: git on Windows would give
	// them CRLF endings, and the kits built from them would fail in Linux.
	c := userGit(ctx, ask, "clone", "-c", "core.autocrlf=false", "--", address, dir)
	c.Stdin, c.Stdout, c.Stderr = in, out, out
	if err = c.Run(); err != nil {
		_ = os.RemoveAll(dir)
		return "", false, fmt.Errorf("git could not clone %s; check the address and that you can reach it: %w", address, err)
	}
	return dir, true, nil
}

// CloneSource is the address of the repository at dir when unibox cloned
// it, or "" when it is the user's own checkout.
func (p Paths) CloneSource(ctx context.Context, dir string) string {
	if dir == "" {
		return ""
	}
	rel, err := filepath.Rel(p.ReposDir(), dir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		// The repository may be the same directory spelled through a
		// symbolic link, as git spells the path it gives.
		repos, err := filepath.EvalSymlinks(p.ReposDir())
		if err != nil {
			return ""
		}
		if rel, err = filepath.Rel(repos, dir); err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			return ""
		}
	}
	origin, err := gitOutput(context.WithoutCancel(ctx), dir, "remote", "get-url", "origin")
	if err != nil {
		return ""
	}
	return origin
}

// userGit is git as the user runs it: their whole environment, which holds
// what reaches their repositories - an SSH agent, a credential helper. It
// asks for nothing unless ask is set.
func userGit(ctx context.Context, ask bool, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "git", args...)
	c.Env = os.Environ()
	if !ask {
		c.Env = append(c.Env, "GIT_TERMINAL_PROMPT=0")
		if os.Getenv("GIT_SSH_COMMAND") == "" {
			c.Env = append(c.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
		}
	}
	return c
}

func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	b, err := commandOutput(hostCommand(ctx, "git", append(append(gitGuard(ctx, dir), "-C", dir), args...)...))
	return strings.TrimSpace(string(b)), err
}

// Pull brings a clone of unibox's up to its remote by a fast-forward alone,
// so nothing of the user's in it is merged or lost, and says whether it
// moved.
func Pull(ctx context.Context, dir string, ask bool, in io.Reader, out io.Writer) (moved bool, err error) {
	before, err := gitOutput(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return false, err
	}
	c := userGit(ctx, ask, "-C", dir, "pull", "--ff-only", "--quiet")
	c.Stdin, c.Stdout, c.Stderr = in, out, out
	if err = c.Run(); err != nil {
		return false, fmt.Errorf("git could not fast-forward %s; git says why above, and the clone is set right with git in it: %w", dir, err)
	}
	after, err := gitOutput(ctx, dir, "rev-parse", "HEAD")
	return before != after, err
}

// Untouched says why a checkout of the user's is not to be pulled, or ""
// when it may be: changes of theirs not yet committed, or a branch with no
// upstream to fast-forward to. Files git does not track are left to the
// pull, which stops rather than overwrite one.
func Untouched(ctx context.Context, dir string) string {
	status, err := gitOutput(ctx, dir, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return "git cannot read it"
	}
	if status != "" {
		return "it has changes not committed; commit or stash them"
	}
	if _, err := gitOutput(ctx, dir, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"); err != nil {
		return "its branch follows no remote branch"
	}
	return ""
}

// Behind fetches a clone's remote and says how many commits its branch is
// behind it.
func Behind(ctx context.Context, dir string) (int, error) {
	if err := runQuiet(userGit(ctx, false, "-C", dir, "fetch", "--quiet")); err != nil {
		return 0, fmt.Errorf("could not reach its remote: %w", err)
	}
	count, err := gitOutput(ctx, dir, "rev-list", "--count", "HEAD..@{upstream}")
	if err != nil {
		return 0, err
	}
	n := 0
	_, err = fmt.Sscan(count, &n)
	return n, err
}

// EnvBranch is a branch of an env repository's remote, the newest commit's
// time with it.
type EnvBranch struct {
	Name string    `json:"name"`
	When time.Time `json:"when"`
}

// EnvBranches fetches a clone's remote, pruning the branches it no longer
// has, and lists them newest first, with the branch the clone is on and
// the remote's default one.
func EnvBranches(ctx context.Context, dir string, ask bool, in io.Reader, out io.Writer) (branches []EnvBranch, current, main string, err error) {
	c := userGit(ctx, ask, "-C", dir, "fetch", "--prune", "--quiet", "origin")
	c.Stdin, c.Stdout, c.Stderr = in, out, out
	if err := c.Run(); err != nil {
		return nil, "", "", fmt.Errorf("git could not fetch the remote of %s; check you can reach it: %w", dir, err)
	}
	list, err := gitOutput(ctx, dir, "for-each-ref", "--sort=-committerdate", "--format=%(refname:lstrip=3) %(committerdate:unix)", "refs/remotes/origin")
	if err != nil {
		return nil, "", "", err
	}
	for _, line := range strings.Split(list, "\n") {
		name, unix, ok := strings.Cut(line, " ")
		if !ok || name == "HEAD" {
			continue
		}
		var secs int64
		_, _ = fmt.Sscan(unix, &secs)
		branches = append(branches, EnvBranch{name, time.Unix(secs, 0)})
	}
	current, _ = gitOutput(ctx, dir, "branch", "--show-current")
	return branches, current, DefaultBranch(ctx, dir), nil
}

// DefaultBranch is the branch a clone's remote starts on, as the clone
// learned it, or "" when it does not say.
func DefaultBranch(ctx context.Context, dir string) string {
	ref, err := gitOutput(ctx, dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(ref, "origin/")
}

// OnBranch is the branch a clone of unibox's is on when it is not its
// remote's default one, a branch being tried, or "".
func OnBranch(ctx context.Context, dir string) string {
	current, err := gitOutput(ctx, dir, "branch", "--show-current")
	if err != nil || current == "" {
		return ""
	}
	if main := DefaultBranch(ctx, dir); main == "" || current == main {
		return ""
	}
	return current
}

// SwitchBranch puts a clone of unibox's on a branch of its remote, as the
// remote has it; EnvBranches fetched it. Nothing of the person's is lost:
// a change not committed, or a commit the remote lacks on the branch
// left, stops it.
func SwitchBranch(ctx context.Context, dir, branch string) error {
	if _, err := gitOutput(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch); err != nil {
		return fmt.Errorf("the remote of %s has no branch %s; unibox env branch lists those it has", dir, branch)
	}
	if err := clean(ctx, dir); err != nil {
		return err
	}
	if _, err := gitOutput(ctx, dir, "switch", "--quiet", "-C", branch, "--track", "origin/"+branch); err != nil {
		return fmt.Errorf("git could not switch %s to %s: %w", dir, branch, err)
	}
	return nil
}

// TakeRewritten sets a clone of unibox's on a branch being tried to what
// its remote has, when the branch was rewritten there - rebased, as a
// merge request's often is - and a fast-forward cannot follow; clean says
// nothing of the person's goes with it.
func TakeRewritten(ctx context.Context, dir string) error {
	// Pruned, a branch gone from the remote is no longer taken as there.
	if err := runQuiet(userGit(ctx, false, "-C", dir, "fetch", "--prune", "--quiet", "origin")); err != nil {
		return fmt.Errorf("could not reach the remote of %s: %w", dir, err)
	}
	if _, err := gitOutput(ctx, dir, "rev-parse", "--verify", "--quiet", "@{upstream}"); err != nil {
		branch, _ := gitOutput(ctx, dir, "branch", "--show-current")
		return fmt.Errorf("branch %s of %s is gone from its remote, merged perhaps; unibox env branch --default goes back to the default one", branch, dir)
	}
	if err := clean(ctx, dir); err != nil {
		return err
	}
	_, err := gitOutput(ctx, dir, "reset", "--quiet", "--hard", "@{upstream}")
	return err
}

// clean refuses a clone with changes not committed, or commits on its
// branch its remote never had: the commits of a branch rewritten there
// were its remote's before, as the remote branch's reflog keeps.
func clean(ctx context.Context, dir string) error {
	status, err := gitOutput(ctx, dir, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("%s has changes not committed; commit or stash them there first", dir)
	}
	upstream, err := gitOutput(ctx, dir, "rev-parse", "--symbolic-full-name", "@{upstream}")
	if err != nil {
		return nil
	}
	// The reflog lists what each fetch set; the value before its oldest
	// entry, the clone's own, is that entry's @{n}.
	list, _ := gitOutput(ctx, dir, "reflog", "show", "--format=%H", upstream)
	had := strings.Fields(list)
	if first, err := gitOutput(ctx, dir, "rev-parse", "--verify", "--quiet", fmt.Sprintf("%s@{%d}", upstream, len(had))); err == nil {
		had = append(had, first)
	}
	args := append([]string{"rev-list", "--count", "HEAD", "--not", upstream}, had...)
	if ahead, err := gitOutput(ctx, dir, args...); err == nil && ahead != "0" {
		return fmt.Errorf("%s has %s commit(s) its remote never had; push or drop them there first", dir, ahead)
	}
	return nil
}
