package unibox

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tobola/unibox/internal/unibox/api"
)

// Place is where the person asks from: the checkout of the directory
// they are in, the branch it has out, and the address of its origin. A
// directory that is no checkout is Dir alone, as it is.
type Place struct {
	Dir    string `json:"dir,omitempty"`
	Branch string `json:"branch,omitempty"`
	Remote string `json:"remote,omitempty"`
}

// PlaceOf reads the place of a directory with the person's own git.
func PlaceOf(ctx context.Context, dir string) Place {
	p := Place{Dir: dir}
	if top, err := git(ctx, dir, "rev-parse", "--show-toplevel"); err == nil && top != "" {
		p.Dir = filepath.Clean(top)
	} else {
		return p
	}
	p.Branch, _ = git(ctx, p.Dir, "branch", "--show-current")
	p.Remote, _ = git(ctx, p.Dir, "remote", "get-url", "origin")
	return p
}

// Holds says whether a task holds the place: one of its repositories is
// its checkout - mounted, or cloned from it - or a clone of its origin,
// on its branch where both say one.
func (p Place) Holds(t api.Task) bool {
	if p.Dir == "" {
		return false
	}
	for _, r := range t.Repositories {
		same := r.HostPath != "" && samePath(r.HostPath, p.Dir) || p.Remote != "" && sameAddress(r.URL, p.Remote)
		if same && (p.Branch == "" || r.Branch == "" || r.Branch == p.Branch) {
			return true
		}
	}
	return false
}

// samePath says whether two paths are one directory, a symbolic link on
// the way or not - /tmp and /private/tmp on a Mac.
func samePath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// TasksAt are the tasks of every sandbox that hold a place, by name.
func TasksAt(s State, p Place) []api.Task {
	var out []api.Task
	for _, b := range s.Sandboxes {
		for _, t := range b.Tasks {
			if p.Holds(t) {
				out = append(out, t)
			}
		}
	}
	slices.SortFunc(out, func(a, b api.Task) int { return strings.Compare(a.Name(), b.Name()) })
	return out
}

// sameAddress says whether two git addresses are one repository, over
// https or ssh, with .git or without.
func sameAddress(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ha, pa, errA := addressParts(a)
	hb, pb, errB := addressParts(b)
	return errA == nil && errB == nil && strings.EqualFold(ha, hb) && strings.EqualFold(pa, pb)
}
