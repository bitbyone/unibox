package unibox

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/tobola/unibox/internal/unibox/api"
)

// RepoInput is a repository a task is asked to hold. Clone has it cloned
// from the forge even in a task whose directories are mounted. Always is
// one the env has every new task take, not one the person asked for, which
// leaves the task's name be. Context is one the task reads: a shared
// --branch and --push leave it on its own branch. Push makes this one's
// branch on the forge when it has none, from a mounted checkout's;
// Fork, a clone's branch the forge lacks is made in the sandbox alone, from
// Base or else the forge's default branch. A checkout cloned alone is
// cloned from its origin. These are told apart by Name, which an input
// that says any of them is given.
type RepoInput struct {
	Source, Branch, Name, Base         string
	Clone, Always, Context, Push, Fork bool
}

// names are the names of a request's repositories that say so.
func (req Request) names(say func(RepoInput) bool) map[string]bool {
	out := map[string]bool{}
	for _, in := range req.Repositories {
		if say(in) {
			out[in.Name] = true
		}
	}
	return out
}

// contextNames are the repositories a task reads, which no branch of its
// is pushed to.
func (req Request) contextNames() map[string]bool {
	return req.names(func(in RepoInput) bool { return in.Context })
}

// own leaves out of repos those the env has every new task take.
func (req Request) own(repos []api.Repository) []api.Repository {
	always := req.names(func(in RepoInput) bool { return in.Always })
	out := []api.Repository{}
	for _, r := range repos {
		if !always[r.Name] {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return repos
	}
	return out
}

// SourceURL is the forge address a source stands for: an address as it
// is, a checkout of the host by its origin; "" when it has none.
func SourceURL(ctx context.Context, source string) string {
	if p, err := ExpandPath(source); err == nil && isDir(p) {
		raw, err := git(ctx, p, "config", "--get", "remote.origin.url")
		if err != nil {
			return ""
		}
		source = raw
	}
	u, err := CloneURL(source)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(u, ".git")
}

type Request struct {
	// Sandbox names the sandbox to work in, Env the env it is made from.
	Sandbox, Env, Task, Branch, Author string
	Repositories                       []RepoInput
	Push, IgnoreLocal, Yes             bool
	// Shell opens a shell in the task's directory instead of its agent.
	Shell bool
	// Agent is the agent to run, rather than the task's or the env's.
	Agent string
	// Remove takes the task away once its session is over, unless it holds
	// work the forge does not have.
	Remove bool
	// New starts the agent afresh rather than on the last conversation it
	// had in the task.
	New bool
	// Mount mounts the selected directories of the host into the sandbox,
	// Clone clones them in it instead; with neither, a task mounts when
	// every source is a directory of the host, and clones otherwise.
	Mount, Clone bool
	// Bare makes a task of the name asked for with no repository, where
	// none is asked for: a directory of its own to work in.
	Bare bool
	// Prompt is the first message the agent starts on, and Model and
	// Effort the model and reasoning effort it runs on, rather than its
	// own defaults.
	Prompt, Model, Effort string
	// BeforeSession is run once the task is ready and before its agent
	// starts, which it gives more of; Done is run once the session is
	// over, before the task is removed.
	BeforeSession func(ctx context.Context, b api.Sandbox, t api.Task) (SessionExtra, error) `json:"-"`
}

// decide settles whether a request's repositories are mounted or cloned;
// one that is always cloned has no say in it.
func (req *Request) decide() {
	if req.Mount || req.Clone || !slices.ContainsFunc(req.Repositories, func(in RepoInput) bool { return !in.Clone }) {
		return
	}
	for _, in := range req.Repositories {
		if in.Clone {
			continue
		}
		p, err := ExpandPath(in.Source)
		if err != nil {
			return
		}
		if info, err := os.Stat(p); err != nil || !info.IsDir() {
			return
		}
	}
	req.Mount = true
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	c := hostCommand(ctx, "git", append(append(gitGuard(ctx, dir), "-C", dir), args...)...)
	// git on the host acts as the person, with their SSH agent, but never
	// asks on the terminal: a password prompt there would take the keys of
	// whatever unibox draws, and outlive it. The ssh it runs is the
	// person's, never one a repository's core.sshCommand names.
	c.Env = append(c.Env, "GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND="+cmp.Or(os.Getenv("GIT_SSH_COMMAND"), "ssh -o BatchMode=yes"))
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		c.Env = append(c.Env, "SSH_AUTH_SOCK="+sock)
	}
	b, err := commandOutput(c)
	return strings.TrimSpace(string(b)), err
}

var (
	gitGuards   = map[string][]string{}
	gitGuardsMu sync.Mutex
)

// gitGuard are the options every git unibox runs on the host takes over
// what a repository's own configuration says. A mounted checkout's .git is
// the agent's to write, and git runs what its configuration names - hooks,
// an fsmonitor, a filter, a credential helper, a pack program - as the
// person, outside the sandbox, at a command unibox runs without being
// asked. So none of it runs: the repository's keys are read, which runs
// nothing, and each that names a program is set to none, or to git's own.
// sbx 0.50 does the same for the git it runs.
func gitGuard(ctx context.Context, dir string) []string {
	gitGuardsMu.Lock()
	defer gitGuardsMu.Unlock()
	if args, ok := gitGuards[dir]; ok {
		return args
	}
	args := []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "protocol.ext.allow=never",
		"-c", "core.askPass=", "-c", "core.gitProxy=", "-c", "core.alternateRefsCommand="}
	out, err := hostCommand(ctx, "git", "-C", dir, "config", "--local", "--includes", "--name-only", "--list").Output()
	if err != nil {
		// No repository there, or none git reads: nothing of its own to set.
		gitGuards[dir] = args
		return args
	}
	helpers := false
	for _, key := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		k := strings.ToLower(key)
		section, _, _ := strings.Cut(k, ".")
		last := k[strings.LastIndex(k, ".")+1:]
		switch {
		case section == "credential" && last == "helper":
			// An empty helper takes away every one named before it, the
			// person's own with the repository's; theirs come back below.
			args = append(args, "-c", key+"=")
			helpers = true
		case section == "remote" && last == "uploadpack":
			args = append(args, "-c", key+"=git-upload-pack")
		case section == "remote" && last == "receivepack":
			args = append(args, "-c", key+"=git-receive-pack")
		case section == "filter" && (last == "clean" || last == "smudge" || last == "process"):
			args = append(args, "-c", key+"=", "-c", k[:strings.LastIndex(k, ".")]+".required=false")
		case section == "diff" && (last == "external" || last == "command" || last == "textconv"),
			section == "merge" && last == "driver",
			section == "gpg" && last == "program",
			section == "remote" && last == "vcs",
			k == "core.pager", k == "core.editor", k == "sequence.editor", k == "core.sshcommand":
			args = append(args, "-c", key+"=")
		}
	}
	if helpers {
		if out, err := hostCommand(ctx, "git", "config", "--global", "--get-all", "credential.helper").Output(); err == nil {
			for _, h := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				if h != "" {
					args = append(args, "-c", "credential.helper="+h)
				}
			}
		}
	}
	gitGuards[dir] = args
	return args
}

func CloneURL(raw string) (string, error) {
	if !strings.Contains(raw, "://") {
		at := strings.LastIndex(raw, "@")
		colon := strings.Index(raw, ":")
		if colon < 0 {
			return "", fmt.Errorf("origin is not a forge URL; use --repo https://host/group/repository.git")
		}
		host := raw[:colon]
		if at >= 0 && at < colon {
			host = raw[at+1 : colon]
		}
		raw = "https://" + host + "/" + raw[colon+1:]
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("invalid clone URL; use an https forge URL")
	}
	if u.Scheme == "ssh" {
		if u.Port() != "" {
			return "", fmt.Errorf("cannot infer HTTPS from an SSH URL with a port; supply the HTTPS clone URL")
		}
		u.Scheme = "https"
	}
	if u.Scheme != "https" {
		return "", fmt.Errorf("clone URL must use https; supply the forge's HTTPS clone URL")
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	if u.Path == "" || u.Path == "/" || strings.ContainsAny(u.Path, "\n\r") {
		return "", fmt.Errorf("clone URL needs a repository path")
	}
	return u.String(), nil
}

var authorPattern = regexp.MustCompile(`^([^<>\r\n]+) <([^<>\s]+@[^<>\s]+)>$`)

func AuthorParts(author string) (string, string, error) {
	m := authorPattern.FindStringSubmatch(author)
	if m == nil {
		return "", "", fmt.Errorf("missing or invalid commit author; configure git user.name and user.email or pass --author 'Name <email>'")
	}
	return m[1], m[2], nil
}

// ValidAuthor says whether author names who commits are by, as git takes
// it: Name <email>.
func ValidAuthor(author string) error {
	if !authorPattern.MatchString(author) {
		return fmt.Errorf("%q is no commit author; give it as Name <email>", author)
	}
	return nil
}

// HostAuthor is the host's git user, Name <email>, or "" when it has none
// whole: what a sandbox's author is offered as.
func HostAuthor(ctx context.Context) string {
	name, _ := git(ctx, ".", "config", "--global", "user.name")
	email, _ := git(ctx, ".", "config", "--global", "user.email")
	if author := name + " <" + email + ">"; ValidAuthor(author) == nil {
		return author
	}
	return ""
}

// ownInputs settles what a request says of its repositories one by one:
// one cloned alone is cloned from its forge, a checkout from its origin as
// task new clones it, never compared with the host's branches; and one
// that says anything of its own is named, which tells it apart.
func ownInputs(ctx context.Context, req Request) (Request, error) {
	req.Repositories = slices.Clone(req.Repositories)
	for i := range req.Repositories {
		in := &req.Repositories[i]
		if !in.Clone && !in.Push {
			continue
		}
		path, err := ExpandPath(in.Source)
		if err != nil || !isDir(path) {
			continue
		}
		if top, err := git(ctx, path, "rev-parse", "--show-toplevel"); err == nil {
			path = top
		}
		if in.Name == "" {
			in.Name = filepath.Base(path)
		}
		if in.Clone {
			if in.Source = SourceURL(ctx, path); in.Source == "" {
				return req, fmt.Errorf("%s has no origin to clone from; mount it, or give it an origin", path)
			}
		}
	}
	return req, nil
}

func ResolveRepositories(ctx context.Context, req Request) ([]api.Repository, []api.Need, error) {
	req, err := ownInputs(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	if req.Mount {
		// The directories are mounted, and what is always cloned is cloned
		// beside them.
		mounted, cloned := req, req
		mounted.Repositories, cloned.Repositories = nil, nil
		for _, in := range req.Repositories {
			if in.Clone {
				cloned.Repositories = append(cloned.Repositories, in)
			} else {
				mounted.Repositories = append(mounted.Repositories, in)
			}
		}
		repos, needs, err := resolveMounted(ctx, mounted)
		if err != nil || len(cloned.Repositories) == 0 {
			return repos, needs, err
		}
		// A shared --branch reaches what is cloned beside the directories,
		// as it reaches them; Context keeps it from those only read.
		cloned.Mount, cloned.Push = false, false
		more, moreNeeds, err := ResolveRepositories(ctx, cloned)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range more {
			if slices.ContainsFunc(repos, func(o api.Repository) bool { return o.Name == r.Name }) {
				return nil, nil, fmt.Errorf("duplicate repository directory %s; use --repo name=source", r.Name)
			}
		}
		return append(repos, more...), append(needs, moreNeeds...), nil
	}
	repos := []api.Repository{}
	needs := []api.Need{}
	names := map[string]bool{}
	for _, in := range req.Repositories {
		r := api.Repository{Name: in.Name, Branch: in.Branch, Author: req.Author}
		if r.Branch == "" && !in.Context {
			r.Branch = req.Branch
		}
		r.Base, r.Context = in.Base, in.Context
		_, statErr := os.Stat(in.Source)
		local := statErr == nil
		if local {
			path, err := ExpandPath(in.Source)
			if err != nil {
				return nil, nil, err
			}
			path, err = filepath.EvalSymlinks(path)
			if err != nil {
				return nil, nil, err
			}
			r.HostPath, err = git(ctx, path, "rev-parse", "--show-toplevel")
			if err != nil {
				return nil, nil, err
			}
			raw, err := git(ctx, r.HostPath, "config", "--get", "remote.origin.url")
			if err != nil {
				return nil, nil, fmt.Errorf("repository %s has no origin; set it or use --repo with a URL", r.HostPath)
			}
			r.URL, err = CloneURL(raw)
			if err != nil {
				return nil, nil, err
			}
			current, _ := git(ctx, r.HostPath, "symbolic-ref", "--quiet", "--short", "HEAD")
			if r.Branch == "" {
				r.Branch = current
			}
			if r.Branch == "" {
				return nil, nil, fmt.Errorf("repository %s has detached HEAD; pass --branch", r.HostPath)
			}
			if r.Author == "" {
				name, _ := git(ctx, r.HostPath, "config", "user.name")
				email, _ := git(ctx, r.HostPath, "config", "user.email")
				r.Author = name + " <" + email + ">"
			}
			if current == r.Branch {
				dirty, err := git(ctx, r.HostPath, "status", "--porcelain")
				if err != nil {
					return nil, nil, err
				}
				if dirty != "" {
					needs = append(needs, api.Need{Code: "uncommitted", Message: "local edits will not reach the sandbox; commit and push them or use --ignore-local", Repository: r.Name, Warning: req.IgnoreLocal})
				}
			}
		} else {
			var err error
			r.URL, err = CloneURL(in.Source)
			if err != nil {
				return nil, nil, err
			}
			// Without a branch the task works where the forge's work lands,
			// its default branch, which the clone in the sandbox finds; the
			// host asks the forge nothing. A branch made in the sandbox
			// alone starts there too, unless told where.
			if in.Fork && r.Base == "" {
				r.Base = "HEAD"
			}
			if r.Author == "" {
				name, _ := git(ctx, ".", "config", "user.name")
				email, _ := git(ctx, ".", "config", "user.email")
				r.Author = name + " <" + email + ">"
			}
		}
		if r.Name == "" {
			u, _ := url.Parse(r.URL)
			r.Name = strings.TrimSuffix(filepath.Base(u.Path), ".git")
		}
		if err := ValidName(r.Name); err != nil {
			return nil, nil, fmt.Errorf("repository directory: %w; use --repo name=source", err)
		}
		if names[r.Name] {
			return nil, nil, fmt.Errorf("duplicate repository directory %s; use --repo name=source", r.Name)
		}
		names[r.Name] = true
		if r.Branch != "" {
			if _, err := git(ctx, ".", "check-ref-format", "--branch", r.Branch); err != nil {
				return nil, nil, fmt.Errorf("invalid branch %q; use a git branch name", r.Branch)
			}
		}
		if _, _, err := AuthorParts(r.Author); err != nil {
			return nil, nil, err
		}
		if local {
			// The agent may work on any branch, the default one too: the
			// forge's protection of it is what bounds a push.
			_, remoteTip, err := remoteRefs(ctx, r.HostPath, r.URL, r.Branch)
			if err != nil {
				return nil, nil, fmt.Errorf("cannot check remote branch for %s; check forge access: %w", r.Name, err)
			}
			localTip, localErr := git(ctx, r.HostPath, "rev-parse", "--verify", "refs/heads/"+r.Branch)
			if remoteTip == "" {
				if localErr != nil {
					needs = append(needs, api.Need{Code: "branch_missing", Message: "branch exists neither locally nor on the forge; pass --push to create it from the current HEAD", Repository: r.Name})
				} else {
					needs = append(needs, api.Need{Code: "branch_not_pushed", Message: "push the selected branch first (or pass --push)", Repository: r.Name})
				}
			} else if localErr == nil && localTip != remoteTip {
				if _, err = git(ctx, r.HostPath, "merge-base", "--is-ancestor", localTip, remoteTip); err != nil {
					needs = append(needs, api.Need{Code: "local_commits", Message: "selected local branch differs from the forge; push it or use --ignore-local to use the forge's version", Repository: r.Name, Warning: req.IgnoreLocal})
				}
			}
		}
		repos = append(repos, r)
	}
	return repos, needs, nil
}

// ForgeHead asks the forge of url for its default branch, which says it
// answers for it.
func ForgeHead(ctx context.Context, url string) (string, error) {
	head, _, err := remoteRefs(ctx, ".", url, "HEAD")
	return head, err
}

// remoteRefs reads the forge's default branch and the chosen branch's tip in
// one ls-remote, run from dir so a checkout's URL rewrites apply.
func remoteRefs(ctx context.Context, dir, url, branch string) (string, string, error) {
	out, err := git(ctx, dir, "ls-remote", "--symref", url, "HEAD", "refs/heads/"+branch)
	if err != nil {
		return "", "", err
	}
	defaultBranch, tip := "", ""
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == "ref:" && fields[2] == "HEAD" {
			defaultBranch = strings.TrimPrefix(fields[1], "refs/heads/")
		}
		if len(fields) == 2 && fields[1] == "refs/heads/"+branch {
			tip = fields[0]
		}
	}
	return defaultBranch, tip, nil
}

// createRemoteBranch starts the chosen branch on the forge from its Base,
// else its default tip: --push with a URL repository means exactly that, since there is no
// host checkout to publish. A branch already on the forge is left alone.
func createRemoteBranch(ctx context.Context, r api.Repository) error {
	defaultBranch, tip, err := remoteRefs(ctx, ".", r.URL, r.Branch)
	if err != nil {
		return fmt.Errorf("cannot reach %s; check forge access: %w", r.Name, err)
	}
	if tip != "" {
		return nil
	}
	// A base said is where it starts, as a spec's from says.
	if r.Base != "" && r.Base != "HEAD" {
		defaultBranch = r.Base
	}
	if defaultBranch == "" {
		return fmt.Errorf("cannot determine the default branch of %s; create branch %s on the forge yourself", r.Name, r.Branch)
	}
	tmp, err := os.MkdirTemp("", "unibox-branch-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if _, err = git(ctx, tmp, "clone", "--bare", "--depth", "1", "--branch", defaultBranch, "--", r.URL, "fork.git"); err != nil {
		return fmt.Errorf("cannot create branch %s of %s: %w", r.Branch, r.Name, err)
	}
	if _, err = git(ctx, filepath.Join(tmp, "fork.git"), "push", "origin", "HEAD:refs/heads/"+r.Branch); err != nil {
		return fmt.Errorf("cannot create branch %s of %s: %w", r.Branch, r.Name, err)
	}
	return nil
}

func PushRepositories(ctx context.Context, repos []api.Repository) error {
	return pushRepositories(ctx, repos, nil)
}

// pushRepositories pushes repos but those skip names: a repository the env
// has every task take is the team's, and no task's branch goes there.
func pushRepositories(ctx context.Context, repos []api.Repository, skip map[string]bool) error {
	for _, r := range repos {
		if skip[r.Name] {
			continue
		}
		if r.HostPath == "" {
			if err := createRemoteBranch(ctx, r); err != nil {
				return err
			}
			continue
		}
		if _, err := git(ctx, r.HostPath, "rev-parse", "--verify", "refs/heads/"+r.Branch); err != nil {
			// A branch nobody has yet starts on the forge from what the host
			// looks at; the host checkout stays as it is.
			if _, err := git(ctx, r.HostPath, "push", "origin", "HEAD:refs/heads/"+r.Branch); err != nil {
				return err
			}
			continue
		}
		if _, err := git(ctx, r.HostPath, "push", "--set-upstream", "origin", "refs/heads/"+r.Branch+":refs/heads/"+r.Branch); err != nil {
			return err
		}
	}
	return nil
}

// resolveMounted turns a request's directories into repositories mounted
// from the host. The agent works on the host's files and git directory as
// they are, so nothing is pushed, cloned or compared with a forge; the user
// asked for exactly that. A branch asked for is the one the host's checkout
// is switched to when the task is prepared - made there from HEAD when it
// is not, as nothing needs it on the forge - which a need says beforehand.
func resolveMounted(ctx context.Context, req Request) ([]api.Repository, []api.Need, error) {
	if req.Push {
		return nil, nil, fmt.Errorf("a mounted directory is not pushed by unibox; leave out --push")
	}
	repos := []api.Repository{}
	needs := []api.Need{}
	names := map[string]bool{}
	for _, in := range req.Repositories {
		branch := in.Branch
		if branch == "" && !in.Context {
			branch = req.Branch
		}
		path, err := ExpandPath(in.Source)
		if err == nil {
			path, err = filepath.Abs(path)
		}
		if err == nil {
			path, err = filepath.EvalSymlinks(path)
		}
		if info, statErr := os.Stat(path); err != nil || statErr != nil || !info.IsDir() {
			return nil, nil, fmt.Errorf("--mount takes directories of the host, and %s is not one", in.Source)
		}
		// sbx takes the colon of a Windows drive, C:\..., for the path's own.
		if strings.Contains(path[len(filepath.VolumeName(path)):], ":") {
			return nil, nil, fmt.Errorf("%s has a colon in its path, which a mount cannot name; mount a directory without one", path)
		}
		r := api.Repository{Name: in.Name, HostPath: path, Author: req.Author, Mounted: true, Context: in.Context}
		if top, err := git(ctx, path, "rev-parse", "--show-toplevel"); err == nil {
			r.HostPath = top
			// A worktree's .git names its main repository by the host's
			// path, which the sandbox mounts elsewhere or not at all.
			if info, err := os.Lstat(filepath.Join(top, ".git")); err == nil && !info.IsDir() {
				main, _ := git(ctx, top, "rev-parse", "--path-format=absolute", "--git-common-dir")
				return nil, nil, fmt.Errorf("%s is a git worktree, which cannot be mounted; mount the repository's own checkout (%s), or pass --clone to clone it", top, filepath.Dir(main))
			}
			current, _ := git(ctx, top, "symbolic-ref", "--quiet", "--short", "HEAD")
			r.Branch = current
			if branch != "" && branch != current {
				if _, err := git(ctx, ".", "check-ref-format", "--branch", branch); err != nil {
					return nil, nil, fmt.Errorf("invalid branch %q; use a git branch name", branch)
				}
				r.Branch = branch
				made := ""
				if _, err := git(ctx, top, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err != nil {
					made = ", made there from HEAD"
				}
				needs = append(needs, api.Need{Code: "branch_switch", Message: "the host's checkout is switched to " + branch + made, Repository: in.Source, Warning: true})
			}
			if raw, err := git(ctx, top, "config", "--get", "remote.origin.url"); err == nil {
				r.URL, _ = CloneURL(raw)
			}
			if r.Author == "" {
				name, _ := git(ctx, top, "config", "user.name")
				email, _ := git(ctx, top, "config", "user.email")
				if name != "" || email != "" {
					r.Author = name + " <" + email + ">"
				}
			}
		}
		if r.Name == "" {
			r.Name = filepath.Base(r.HostPath)
		}
		if err := ValidName(r.Name); err != nil {
			return nil, nil, fmt.Errorf("repository directory: %w; use --repo name=path", err)
		}
		if names[r.Name] {
			return nil, nil, fmt.Errorf("duplicate repository directory %s; use --repo name=path", r.Name)
		}
		names[r.Name] = true
		if r.Author != "" {
			if _, _, err := AuthorParts(r.Author); err != nil {
				return nil, nil, err
			}
		}
		if branch != "" && r.Branch == "" {
			return nil, nil, fmt.Errorf("%s is not a git repository, so it has no branch to switch to; leave out --branch", r.HostPath)
		}
		repos = append(repos, r)
	}
	return repos, needs, nil
}

// sharedCheckout refuses to switch a host checkout that another task
// mounts to another branch than that task's: its agent would find its
// files changed under it, and its next session refused. Two tasks on one
// branch share a checkout well.
func sharedCheckout(ctx context.Context, s State, self string, repos []api.Repository) error {
	for _, r := range repos {
		if !r.Mounted || r.Branch == "" || r.HostPath == "" {
			continue
		}
		if current, _ := git(ctx, r.HostPath, "symbolic-ref", "--quiet", "--short", "HEAD"); current == r.Branch {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(s.Sandboxes)) {
			for _, t := range s.Sandboxes[name].Tasks {
				if t.ID == self {
					continue
				}
				for _, o := range t.Repositories {
					if o.Mounted && o.HostPath == r.HostPath && o.Branch != r.Branch {
						return Fail(4, "checkout_shared", "%s is mounted by task %s on branch %s, and switching it to %s would change its files under that task; clone this one from the forge instead (--clone), take branch %s, or remove task %s first", r.HostPath, t.Name(), o.Branch, r.Branch, o.Branch, t.Name())
					}
				}
			}
		}
	}
	return nil
}

// switchMounted switches each mounted repository's host checkout to the
// branch the task asked for, making it from HEAD when the host has none of
// that name. git refuses a switch that would overwrite uncommitted changes,
// and so does unibox, naming them.
func switchMounted(ctx context.Context, repos []api.Repository) error {
	for _, r := range repos {
		if !r.Mounted || r.Branch == "" {
			continue
		}
		if current, _ := git(ctx, r.HostPath, "symbolic-ref", "--quiet", "--short", "HEAD"); current == r.Branch {
			continue
		}
		// A branch the checkout has; else one its forge has, as it last
		// fetched it, followed; else one made from HEAD.
		args := []string{"switch", r.Branch}
		if _, err := git(ctx, r.HostPath, "show-ref", "--verify", "--quiet", "refs/heads/"+r.Branch); err != nil {
			args = []string{"switch", "-c", r.Branch}
			if _, err := git(ctx, r.HostPath, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+r.Branch); err == nil {
				args = append(args, "--track", "origin/"+r.Branch)
			}
		}
		if _, err := git(ctx, r.HostPath, args...); err != nil {
			return fmt.Errorf("cannot switch %s to %s; commit or stash what is in the way and retry: %w", r.HostPath, r.Branch, err)
		}
	}
	return nil
}

// checkMountedBranches refuses a task whose mounted checkout the host has
// moved off the task's branch since it was prepared: its agent would go on
// with a conversation about one branch among the files of another, and
// commit there. unibox does not switch it back itself, as what the person
// has in the checkout now is theirs.
func checkMountedBranches(ctx context.Context, t api.Task) error {
	for _, r := range t.Repositories {
		if !r.Mounted || r.Branch == "" || r.HostPath == "" {
			continue
		}
		current, _ := git(ctx, r.HostPath, "symbolic-ref", "--quiet", "--short", "HEAD")
		if current == r.Branch {
			continue
		}
		on, other := "a detached HEAD", "another task"
		if current != "" {
			on, other = "branch "+current, "a task on "+current
		}
		return Fail(4, "branch_moved", "task %s works on branch %s, but %s is on %s now; switch it back with git -C %s switch %s, or start %s with unibox run in it", t.Name(), r.Branch, r.HostPath, on, Quote(r.HostPath), r.Branch, other)
	}
	return nil
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// HostCheckout is what a task mounting a directory of the host takes from
// it: the top of its checkout, its forge address and the branch it is on.
func HostCheckout(ctx context.Context, dir string) (top, url, branch string, err error) {
	path, err := ExpandPath(dir)
	if err == nil {
		path, err = filepath.Abs(path)
	}
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	if err != nil {
		return "", "", "", err
	}
	if top, err = git(ctx, path, "rev-parse", "--show-toplevel"); err != nil {
		return path, "", "", nil
	}
	if raw, err := git(ctx, top, "config", "--get", "remote.origin.url"); err == nil {
		url, _ = CloneURL(raw)
	}
	branch, _ = git(ctx, top, "symbolic-ref", "--quiet", "--short", "HEAD")
	return top, url, branch, nil
}

// HostHasBranch says whether a checkout of the host has branch.
func HostHasBranch(ctx context.Context, top, branch string) bool {
	_, err := git(ctx, top, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

// HostBranches are a checkout's own branches, and its forge's as the
// checkout last fetched them with the forge's default, origin's HEAD;
// nothing is asked of the forge.
func HostBranches(ctx context.Context, top string) (local, forge []string, head string) {
	out, _ := git(ctx, top, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes/origin")
	for _, ref := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(ref, "refs/heads/"):
			local = append(local, strings.TrimPrefix(ref, "refs/heads/"))
		case strings.HasPrefix(ref, "refs/remotes/origin/") && ref != "refs/remotes/origin/HEAD":
			forge = append(forge, strings.TrimPrefix(ref, "refs/remotes/origin/"))
		}
	}
	if h, err := git(ctx, top, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		head = strings.TrimPrefix(strings.TrimSpace(h), "origin/")
	}
	return local, forge, head
}

// RemoteBranches asks a forge, as a task's clone would, for a
// repository's branches and its default one.
func RemoteBranches(ctx context.Context, url string) (head string, branches []string, err error) {
	if url, err = CloneURL(url); err != nil {
		return "", nil, err
	}
	out, err := git(ctx, ".", "ls-remote", "--symref", url, "HEAD", "refs/heads/*")
	if err != nil {
		return "", nil, err
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		switch {
		case len(fields) == 3 && fields[0] == "ref:" && fields[2] == "HEAD":
			head = strings.TrimPrefix(fields[1], "refs/heads/")
		case len(fields) == 2 && strings.HasPrefix(fields[1], "refs/heads/"):
			branches = append(branches, strings.TrimPrefix(fields[1], "refs/heads/"))
		}
	}
	return head, branches, nil
}

// RemoteHasBranch asks a forge, with the host's git and as a task's clone
// would, whether a repository has branch.
func RemoteHasBranch(ctx context.Context, url, branch string) (bool, error) {
	url, err := CloneURL(url)
	if err != nil {
		return false, err
	}
	_, tip, err := remoteRefs(ctx, ".", url, branch)
	return tip != "", err
}
