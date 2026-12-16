package unibox

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tobola/unibox/internal/unibox/api"
)

// What the agent - or the person - did in a task with git is taken as it
// is, never refused: a repository switched to another branch is on that
// branch for unibox too, so the task starts again and a sandbox made anew
// clones it there, and one cloned into the task's directory by hand is the
// task's from then on, as one unibox cloned is. unibox reads it when a
// session ends and when the task is resumed.

// gitDir is a repository found in a task's directory: its directory's
// name, its origin's address, the branch it is on ("" detached) and its
// origin's default branch, as the clone knows it.
type gitDir struct {
	name, origin, branch, originHead string
}

// taskGitScript prints each repository in a task's directory, a line each:
// its name, its origin, its branch and its origin's default, a tab
// between. A mounted checkout is
// the host's, so git is told to trust whoever owns it.
func taskGitScript(t api.Task) string {
	return "cd " + Quote(t.Directory) + ` 2>/dev/null || exit 0
for d in */; do
	d=${d%/}
	[ -e "$d/.git" ] || continue
	g() { git -c safe.directory='*' -C "$d" "$@" 2>/dev/null; }
	printf '%s\t%s\t%s\t%s\n' "$d" "$(g config --get remote.origin.url)" "$(g symbolic-ref --quiet --short HEAD)" "$(g symbolic-ref --quiet --short refs/remotes/origin/HEAD)"
done
`
}

// taskGit reads the repositories in a task's directory in its sandbox.
func (m *Manager) taskGit(ctx context.Context, sandbox string, t api.Task) ([]gitDir, error) {
	out, err := guestOutput(ctx, m.SBX, sandbox, "sh", "-c", taskGitScript(t))
	if err != nil {
		return nil, err
	}
	var dirs []gitDir
	for _, line := range strings.Split(out, "\n") {
		name, rest, ok := strings.Cut(line, "\t")
		if !ok || name == "" {
			continue
		}
		fields := append(strings.Split(rest, "\t"), "", "", "")
		dirs = append(dirs, gitDir{name, strings.TrimSpace(fields[0]), strings.TrimSpace(fields[1]), strings.TrimPrefix(strings.TrimSpace(fields[2]), "origin/")})
	}
	return dirs, nil
}

// adoptGit takes what git says of a task's directory into the task: the
// branch each of its repositories is on, and a clone there it does not
// hold yet, with an origin to clone it from again. It says what changed.
func adoptGit(t *api.Task, dirs []gitDir) []string {
	var said []string
	author := ""
	for _, r := range t.Repositories {
		author = cmpOr(author, r.Author)
	}
	for _, d := range dirs {
		i := slices.IndexFunc(t.Repositories, func(r api.Repository) bool { return r.Name == d.name })
		if i >= 0 {
			// A repository on the forge's default, as unibox cloned it,
			// stays on whatever that is; a clone that does not know the
			// default cannot tell, and is left so.
			if r := &t.Repositories[i]; d.branch != "" && d.branch != r.Branch && !(r.Branch == "" && (d.originHead == "" || d.branch == d.originHead)) {
				said = append(said, fmt.Sprintf("repository %s of task %s is on branch %s now", r.Name, t.Name(), d.branch))
				// A clone made anew makes a branch the forge lacks from the
				// one it was on, as the task's own branch is made.
				if !r.Mounted && r.Base == "" {
					r.Base = cmpOr(r.Branch, "HEAD")
				}
				switchBranch(r, d.branch)
			}
			continue
		}
		// The origin as the clone has it, which a clone made anew uses, and
		// a branch the forge lacks made from its default.
		if d.origin == "" || !IsGitURL(d.origin) {
			continue
		}
		if ValidName(d.name) != nil {
			said = append(said, fmt.Sprintf("the clone %s in task %s stays out of it, as a task's repositories are named in lower case letters, digits and dashes; rename its directory to take it in", d.name, t.Name()))
			continue
		}
		base := "HEAD"
		if d.branch == d.originHead {
			base = ""
		}
		t.Repositories = append(t.Repositories, api.Repository{Name: d.name, URL: d.origin, Branch: d.branch, Base: base, Author: author})
		said = append(said, fmt.Sprintf("task %s holds %s now, cloned in it", t.Name(), d.name))
	}
	return said
}

// adoptMountedBranches takes the branch each mounted checkout of a task is
// on, on the host, as the task's: the agent, or the person, switched it.
// A detached checkout is told and left as the task has it.
func (m *Manager) adoptMountedBranches(ctx context.Context, t *api.Task) {
	for i, r := range t.Repositories {
		if !r.Mounted || r.HostPath == "" {
			continue
		}
		current, _ := git(ctx, r.HostPath, "symbolic-ref", "--quiet", "--short", "HEAD")
		switch {
		case current == r.Branch:
		case current == "":
			fmt.Fprintf(m.Log, "note: %s is on a detached HEAD; task %s goes on with it as it is\n", r.HostPath, t.Name())
		default:
			fmt.Fprintf(m.Log, "repository %s of task %s is on branch %s now\n", r.Name, t.Name(), current)
			switchBranch(&t.Repositories[i], current)
		}
	}
}

// switchBranch has a repository on branch, keeping the one it was asked
// for as the task's name for it, until it is back there.
func switchBranch(r *api.Repository, branch string) {
	if r.Asked == nil {
		asked := r.Branch
		r.Asked = &asked
	}
	r.Branch = branch
	if *r.Asked == branch {
		r.Asked = nil
	}
}

// adoptAtEnd takes what a session left in its task's directory into the
// task, before the task's lock is let go. The sandbox is asked briefly: a
// sandbox that does not answer leaves the task as it was, and the next
// resume reads it again.
func (m *Manager) adoptAtEnd(b api.Sandbox, task string) {
	if task == "" {
		return
	}
	state, err := m.Paths.ReadState()
	if err != nil {
		return
	}
	tasks := state.Sandboxes[b.Name].Tasks
	i := slices.IndexFunc(tasks, func(t api.Task) bool { return t.ID == task })
	if i < 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dirs, err := m.taskGit(ctx, b.Name, tasks[i])
	if err != nil || len(dirs) == 0 {
		return
	}
	if err := m.Paths.State(func(s *State) error {
		box, ok := s.Sandboxes[b.Name]
		if !ok {
			return nil
		}
		for j := range box.Tasks {
			if box.Tasks[j].ID == task {
				for _, line := range adoptGit(&box.Tasks[j], dirs) {
					fmt.Fprintln(m.Log, line)
				}
			}
		}
		s.Sandboxes[b.Name] = box
		return nil
	}); err != nil {
		fmt.Fprintln(m.Log, "cannot update the task:", err)
	}
}
