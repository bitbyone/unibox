package unibox

import (
	"testing"

	"github.com/tobola/unibox/internal/unibox/api"
)

func TestABranchIsTakenUnlessItIsTheDefaultTheTaskFollows(t *testing.T) {
	t.Parallel()
	task := api.Task{ID: "x", Repositories: []api.Repository{{Name: "api", Branch: ""}, {Name: "web", Branch: "main"}, {Name: "old", Branch: ""}}}
	said := adoptGit(&task, []gitDir{
		{name: "api", branch: "main", originHead: "main"},
		{name: "web", branch: "feat/x", originHead: "main"},
		{name: "old", branch: "feat/y"},
		{name: "notes", origin: "git@forge.example.com:team/notes.git", branch: "main"},
		{name: "scratch", branch: "main"},
		{name: "Odd_Name", origin: "https://forge.example.com/team/odd.git", branch: "main"},
	})
	got := map[string]string{}
	for _, r := range task.Repositories {
		got[r.Name] = r.Branch
	}
	if got["api"] != "" || got["web"] != "feat/x" || got["old"] != "" || got["notes"] != "main" || len(task.Repositories) != 4 || len(said) != 3 {
		t.Fatalf("%v %q", got, said)
	}
	// A branch the forge may lack is made from the one it was on, and the
	// task is still the one asked for on main.
	if r := task.Repositories[1]; r.Base != "main" || r.Asked == nil || *r.Asked != "main" {
		t.Fatalf("%+v", r)
	}
	if got := withoutBase(task.Repositories[1:2])[0]; got.Branch != "main" || got.Asked != nil {
		t.Fatalf("%+v", got)
	}
	// A clone taken in keeps its origin as it is, SSH too.
	if r := task.Repositories[3]; r.URL != "git@forge.example.com:team/notes.git" || r.Base != "HEAD" {
		t.Fatalf("%+v", r)
	}
	// Back on the branch asked for, nothing is kept apart.
	adoptGit(&task, []gitDir{{name: "web", branch: "main"}})
	if task.Repositories[1].Asked != nil {
		t.Fatalf("%+v", task.Repositories[1])
	}
}
