package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
)

// runCmd feeds a model what its command says, a batch's every message.
func runCmd(m tea.Model, cmd tea.Cmd) tea.Model {
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			m = runCmd(m, c)
		}
	case nil:
	default:
		var next tea.Cmd
		m, next = m.Update(msg)
		m = runCmd(m, next)
	}
	return m
}

func taskKeys(m tea.Model, keys ...string) tea.Model {
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case " ":
			msg = tea.KeyMsg{Type: tea.KeySpace}
		}
		var cmd tea.Cmd
		m, cmd = m.Update(msg)
		m = runCmd(m, cmd)
	}
	return m
}

func TestANewTasksScreenShowsWhatEachRepositoryGetsAndTheTasksName(t *testing.T) {
	t.Parallel()
	// A checkout of the host, which the task mounts.
	checkout := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "trunk"}, {"remote", "add", "origin", "https://forge.example.com/x/web.git"}} {
		if b, err := exec.Command("git", append([]string{"-C", checkout}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
	}
	top, _ := filepath.EvalSymlinks(checkout)
	repos := map[string]unibox.IndexedRepo{
		"adrs": {URL: "https://forge.example.com/arch/adrs.git", Ref: "main", Default: unibox.RepoAlways},
		"api":  {URL: "https://forge.example.com/x/api.git", Ref: "develop", Default: unibox.RepoOn},
		"spec": {URL: "https://forge.example.com/biz/spec.git", Default: unibox.RepoOff},
		"web":  {URL: checkout, Default: unibox.RepoOn},
	}
	m := taskPickModel{env: "dev", rows: taskRows(context.Background(), repos), existing: map[string]bool{}}
	// The picked ones first, each part by name.
	var order []string
	for _, r := range m.rows {
		order = append(order, r.name)
	}
	if strings.Join(order, " ") != "adrs api web spec" {
		t.Fatalf("%v", order)
	}
	var tm tea.Model = m
	// The task is named by what is picked, mounted first, before anything
	// is asked - after the first worked in, not the decisions every task
	// reads.
	want := unibox.TaskID("api", []api.Repository{
		{Name: "web", URL: "https://forge.example.com/x/web.git", Branch: "trunk", HostPath: top},
		{Name: "adrs", URL: "https://forge.example.com/arch/adrs.git", Branch: "main"},
		{Name: "api", URL: "https://forge.example.com/x/api.git", Branch: "develop"},
	})
	if v := tm.View(); !strings.Contains(v, "task "+want+" (generated)") || !strings.HasPrefix(want, "api-") || !strings.Contains(v, "mount  trunk") {
		t.Fatalf("%s", v)
	}
	// B gives the branch typed to the picked ones worked in, pushed unless
	// told not; a context one keeps its ref. b gives it to the one under
	// the cursor, which picks it.
	fresh := m
	fresh.rows = slices.Clone(m.rows)
	tm = taskKeys(tm, "B", "feat/x", "enter", "b", "feat/x", "enter")
	v := tm.View()
	if !strings.Contains(v, "context  clone  main") || !regexp.MustCompile(`spec .*feat/x( …)? +create`).MatchString(v) || !strings.Contains(v, "new branches in 3, created on the remote in 3") {
		t.Fatalf("%s", v)
	}
	if v := taskKeys(fresh, "j", "j", "j", " ").View(); !regexp.MustCompile(`spec  https://forge.example.com/biz/spec.git +work     clone  default`).MatchString(v) {
		t.Fatalf("%s", v)
	}
	// spec, picked by hand, names the task now.
	if got := tm.(taskPickModel); !strings.HasPrefix(got.taskName(), "spec-") {
		t.Fatalf("%s", got.taskName())
	}
	// spec's branch made in the sandbox alone; web's, above it among the
	// picked, left on the host.
	tm = taskKeys(tm, "p", "k", "p")
	got := tm.(taskPickModel)
	ins := map[string]unibox.RepoInput{}
	for _, in := range got.inputs() {
		ins[in.Name] = in
	}
	if in := ins["spec"]; !in.Fork || in.Push || in.Branch != "feat/x" || !in.Clone {
		t.Fatalf("%+v", in)
	}
	if in := ins["web"]; in.Push || in.Clone || in.Source != checkout || in.Branch != "feat/x" {
		t.Fatalf("%+v", in)
	}
	if in := ins["api"]; !in.Push || in.Branch != "feat/x" {
		t.Fatalf("%+v", in)
	}
	if in := ins["adrs"]; !in.Context || in.Push || in.Branch != "main" {
		t.Fatalf("%+v", in)
	}
	// A context one has nothing to push.
	tm = taskKeys(got, "k", "k", "k", "p")
	if !strings.Contains(tm.View(), "makes none on the remote") {
		t.Fatalf("%s", tm.View())
	}
	got = tm.(taskPickModel)
	got.existing[got.taskName()] = true
	if v := got.View(); !strings.Contains(v, "(exists; it is resumed)") {
		t.Fatalf("%s", v)
	}
	tm = taskKeys(got, "t", "pricing", "enter", "enter")
	got = tm.(taskPickModel)
	if !got.done || got.taskName() != "pricing" {
		t.Fatalf("%+v", got)
	}
	// A name a task cannot have is refused where it is typed.
	if bad := taskKeys(m, "t", "Not A Name", "enter").(taskPickModel); bad.editing == "" || !strings.Contains(bad.View(), "letters, digits and dashes") {
		t.Fatalf("%+v", bad)
	}
}

func TestADirectoryNamedToANewTaskIsOfferedFirstAndMounted(t *testing.T) {
	t.Parallel()
	gitInit := func(dir string, args ...[]string) string {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, a := range append([][]string{{"init", "-q", "-b", "trunk"}}, args...) {
			if b, err := exec.Command("git", append([]string{"-C", dir}, a...)...).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, b)
			}
		}
		top, _ := filepath.EvalSymlinks(dir)
		return top
	}
	// A checkout of a repository the index clones takes its place and name.
	api := gitInit(t.TempDir(), []string{"remote", "add", "origin", "git@forge.example.com:x/api.git"})
	// One the index does not know is named after its directory.
	scratch := gitInit(filepath.Join(t.TempDir(), "scratch"))
	read := true
	repos := map[string]unibox.IndexedRepo{
		"adrs": {URL: "https://forge.example.com/arch/adrs.git", Default: unibox.RepoOn, Context: &read},
		"api":  {URL: "https://forge.example.com/x/api.git", Default: unibox.RepoOff, Instructions: "Money is in cents."},
	}
	index := taskRows(context.Background(), repos)
	host, replaced, err := hostRows(context.Background(), []string{api, scratch}, index)
	if err != nil || !slices.Equal(replaced, []string{"api"}) || len(host) != 2 {
		t.Fatalf("%+v %v %v", host, replaced, err)
	}
	if h := host[0]; h.name != "api" || !h.picked || h.context || !h.push || h.current != "trunk" || h.repo.Instructions == "" {
		t.Fatalf("%+v", h)
	}
	if h := host[1]; h.name != "scratch" || h.push {
		t.Fatalf("%+v", h)
	}
	index = slices.DeleteFunc(index, func(r taskRepo) bool { return slices.Contains(replaced, r.name) })
	var tm tea.Model = taskPickModel{env: "dev", rows: append(host, index...), existing: map[string]bool{}}
	v := tm.View()
	if !regexp.MustCompile(`api      …\S+/001 +work     mount  trunk`).MatchString(v) || !strings.Contains(v, "mounted from the host") || strings.Count(v, "api ") != 1 {
		t.Fatalf("%s", v)
	}
	// B's branch goes to the checkout too, pushed to its forge.
	got := taskKeys(tm, "B", "feat/x", "enter").(taskPickModel)
	ins := got.inputs()
	if len(ins) != 3 || ins[0].Source != api || ins[0].Name != "api" || ins[0].Clone || ins[0].Branch != "feat/x" || !ins[0].Push || ins[1].Push {
		t.Fatalf("%+v", ins)
	}
	if _, _, err := hostRows(context.Background(), []string{filepath.Join(scratch, "missing")}, nil); err == nil {
		t.Fatal("a missing directory was taken")
	}
}

func TestRecentRepositoriesAreSearchedShownWhenAskedAndNamedInTheIndex(t *testing.T) {
	t.Parallel()
	checkout := filepath.Join(t.TempDir(), "Billing")
	for _, args := range [][]string{{"init", "-q", "-b", "trunk", checkout}, {"-C", checkout, "remote", "add", "origin", "https://forge.example.com/x/billing.git"}} {
		if b, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
	}
	top, _ := filepath.EvalSymlinks(checkout)
	repos := map[string]unibox.IndexedRepo{"api": {URL: "https://forge.example.com/x/api.git", Default: unibox.RepoOn}}
	index := taskRows(context.Background(), repos)
	// One the index names already is not offered twice; a name the index
	// has is not taken again.
	recent := []unibox.RecentRepo{{Path: top}, {URL: "https://forge.example.com/x/api.git"}, {URL: "https://forge.example.com/y/api.git"}, {Path: filepath.Join(t.TempDir(), "gone")}}
	rows := append(index, recentRows(context.Background(), recent, index, map[string]bool{"api": true})...)
	if len(rows) != 3 || rows[1].name != "billing" || rows[1].top != top || rows[2].name != "api-2" {
		t.Fatalf("%+v", rows)
	}
	var named []string
	m := taskPickModel{env: "dev", rows: rows, existing: map[string]bool{}, name: func(name string, r unibox.IndexedRepo) (string, error) {
		named = append(named, name+"="+r.URL)
		return "for env dev", nil
	}}
	var tm tea.Model = m
	// Shown at once, as a new task most often goes on with them; r hides them.
	if v := tm.View(); !strings.Contains(v, "billing") || !strings.Contains(v, "api-2") || !strings.Contains(v, "r hide recent") {
		t.Fatalf("%s", v)
	}
	tm = taskKeys(tm, "r")
	if v := tm.View(); strings.Contains(v, "billing") || !strings.Contains(v, "r show recent") {
		t.Fatalf("recent shown when hidden:\n%s", v)
	}
	// A search finds it; picked, it stays in sight.
	tm = taskKeys(tm, "/", "b", "i", "l", "enter", " ")
	tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if v := tm.View(); !strings.Contains(v, "billing") || !strings.Contains(v, "mount  trunk") {
		t.Fatalf("%s", v)
	}
	// m clones it from its forge instead, on the forge's default branch.
	tm = taskKeys(tm, "j", "m")
	in := tm.(taskPickModel).inputs()
	if len(in) != 2 || in[1].Source != "https://forge.example.com/x/billing.git" || !in[1].Clone {
		t.Fatalf("%+v", in)
	}
	tm = taskKeys(tm, "a")
	if got := tm.(taskPickModel); len(named) != 1 || named[0] != "billing="+tildePath(top) || got.rows[1].recent || !strings.Contains(got.View(), "named billing for env dev") {
		t.Fatalf("%v %s", named, got.View())
	}
	// r shows the rest.
	tm = taskKeys(tm, "r")
	if v := tm.View(); !strings.Contains(v, "api-2") {
		t.Fatalf("%s", v)
	}
	// d forgets a recent one; one of the index stays.
	var forgot []string
	got := tm.(taskPickModel)
	got.forget = func(source string) error { forgot = append(forgot, source); return nil }
	tm = taskKeys(got, "j", "j", "d", "k", "d")
	if v := tm.View(); len(forgot) != 1 || forgot[0] != "https://forge.example.com/y/api.git" || strings.Contains(v, "api-2") || !strings.Contains(v, "is the index's") {
		t.Fatalf("%v\n%s", forgot, v)
	}
}

func TestANewTaskOffersWhatIsPickedThenWhatTheEnvsTasksHeldNewestFirst(t *testing.T) {
	t.Parallel()
	rows := []taskRepo{
		{name: "adrs", picked: true, repo: unibox.IndexedRepo{URL: "https://forge.example.com/arch/adrs.git"}},
		{name: "api", repo: unibox.IndexedRepo{URL: "https://forge.example.com/x/api.git"}},
		{name: "spec", repo: unibox.IndexedRepo{URL: "https://forge.example.com/biz/spec.git"}},
		{name: "web", repo: unibox.IndexedRepo{URL: "https://forge.example.com/x/web.git"}},
		{name: "billing", recent: true, source: "/src/billing", local: "/src/billing", top: "/src/billing"},
	}
	recent := []unibox.RecentRepo{{URL: "https://forge.example.com/x/web.git"}, {Path: "/src/billing"}, {URL: "https://forge.example.com/arch/adrs.git"}, {URL: "https://forge.example.com/x/api"}}
	var order []string
	for _, r := range orderTaskRows(rows, recent) {
		order = append(order, r.name)
	}
	if strings.Join(order, " ") != "adrs web billing api spec" {
		t.Fatalf("%v", order)
	}
}

func TestANewTaskOfNothingPickedIsADirectoryOfItsOwn(t *testing.T) {
	t.Parallel()
	repos := map[string]unibox.IndexedRepo{"spec": {URL: "https://forge.example.com/biz/spec.git", Default: unibox.RepoOff}}
	var tm tea.Model = taskPickModel{env: "dev", rows: taskRows(context.Background(), repos), existing: map[string]bool{}, bare: "brave-otter"}
	if v := tm.View(); !strings.Contains(v, "task brave-otter (generated)") || !strings.Contains(v, "a directory of its own") {
		t.Fatalf("%s", v)
	}
	tm = taskKeys(tm, "enter")
	if got := tm.(taskPickModel); !got.done || len(got.inputs()) != 0 || got.taskName() != "brave-otter" {
		t.Fatalf("%+v", got)
	}
	// Repositories added to a task are picked first.
	var adding tea.Model = taskPickModel{env: "dev", adding: "pricing", rows: taskRows(context.Background(), repos), existing: map[string]bool{}}
	if got := taskKeys(adding, "enter").(taskPickModel); got.done || !strings.Contains(got.note, "pick a repository") {
		t.Fatalf("%+v", got)
	}
	// An index of nothing says so.
	var empty tea.Model = taskPickModel{env: "dev", existing: map[string]bool{}, bare: "calm-heron"}
	if v := empty.View(); !strings.Contains(v, "the index names no repositories") {
		t.Fatalf("%s", v)
	}
}

// TestARepositorysAboutIsOneLineUntilExpanded: what a repository is, of
// several paragraphs, is one line cut to the terminal's width; e shows it
// whole in the ABOUT column, the row after it moved down, and e again
// folds it.
func TestARepositorysAboutIsOneLineUntilExpanded(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("Access is the access-control service of the platform. ", 6) + "\n\n" +
		strings.Repeat("Its own terms are rules, grantees and credentials. ", 4) + "the end."
	repos := map[string]unibox.IndexedRepo{
		"access": {URL: "https://forge.example.com/x/access.git", Description: long, Default: unibox.RepoOn},
		"web":    {URL: "https://forge.example.com/x/web.git", Description: "The web.", Default: unibox.RepoOn},
	}
	var tm tea.Model = taskPickModel{env: "dev", rows: taskRows(context.Background(), repos), existing: map[string]bool{}}
	tm, _ = tm.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	rowsOf := func(v string) []string {
		var out []string
		for _, l := range strings.Split(v, "\n") {
			if strings.Contains(l, "the access-control") || strings.Contains(l, "grantees") || strings.Contains(l, "end.") || strings.Contains(l, "The web.") {
				out = append(out, l)
			}
		}
		return out
	}
	v := tm.View()
	for _, l := range strings.Split(v, "\n") {
		if w := lipgloss.Width(l); w >= 120 {
			t.Fatalf("a line wraps (%d): %q", w, l)
		}
	}
	if got := rowsOf(v); len(got) != 2 || !strings.HasSuffix(strings.TrimSpace(ansi.Strip(got[0])), "…") {
		t.Fatalf("each repository is one line, cut: %q", got)
	}
	tm = taskKeys(tm, "e")
	v = tm.View()
	got := rowsOf(v)
	if len(got) < 4 || !strings.Contains(got[len(got)-2], "end.") || !strings.Contains(got[len(got)-1], "The web.") {
		t.Fatalf("expanded, the whole of it shows, web after it: %s", v)
	}
	// The row stays one line; the whole of it stands in a block under it,
	// across the width.
	if !strings.HasSuffix(strings.TrimSpace(ansi.Strip(got[0])), "…") {
		t.Fatalf("the row itself is cut: %q", got[0])
	}
	for _, l := range got[1 : len(got)-1] {
		if !strings.HasPrefix(ansi.Strip(l), "     │ ") {
			t.Fatalf("a line of it stands outside the block: %q", l)
		}
	}
	if got := rowsOf(taskKeys(tm, "e").View()); len(got) != 2 {
		t.Fatalf("e again folds it: %q", got)
	}
}

// TestARepositorysLocationIsItsCheckoutAndExpandedItsForgeToo: LOCATION
// shows a checkout of the host rather than its forge, which a row expanded
// shows under it; one cloned shows its forge alone.
func TestARepositorysLocationIsItsCheckoutAndExpandedItsForgeToo(t *testing.T) {
	t.Parallel()
	rows := []taskRepo{
		{name: "web", local: "/src/web", top: "/src/web", origin: "https://forge.example.com/x/web.git", repo: unibox.IndexedRepo{URL: "/src/web"}},
		{name: "api", repo: unibox.IndexedRepo{URL: "https://forge.example.com/x/api.git", Description: "The API."}},
	}
	var tm tea.Model = taskPickModel{env: "dev", rows: rows, existing: map[string]bool{}, width: 160}
	v := tm.View()
	if !regexp.MustCompile(`web +/src/web +work`).MatchString(v) || !regexp.MustCompile(`api +https://forge.example.com/x/api.git +work .*The API\.`).MatchString(v) || strings.Contains(v, "x/web.git") {
		t.Fatalf("%s", v)
	}
	if v := taskKeys(tm, "e").View(); !regexp.MustCompile(`(?m)^ +│ https://forge.example.com/x/web.git *$`).MatchString(ansi.Strip(v)) {
		t.Fatalf("%s", v)
	}
}

// TestWhatIsPickedStandsInAPanelAbove: a repository picked goes to the end
// of the upper panel and the cursor stays, on the next one to pick from;
// 1 and 2 go between the panels, each keeping its row; one unpicked goes
// back to its place below.
func TestWhatIsPickedStandsInAPanelAbove(t *testing.T) {
	t.Parallel()
	repos := map[string]unibox.IndexedRepo{
		"adrs": {URL: "https://forge.example.com/x/adrs.git", Default: unibox.RepoOn},
		"api":  {URL: "https://forge.example.com/x/api.git", Default: unibox.RepoOff},
		"spec": {URL: "https://forge.example.com/x/spec.git", Default: unibox.RepoOff},
		"web":  {URL: "https://forge.example.com/x/web.git", Default: unibox.RepoOff},
	}
	var tm tea.Model = taskPickModel{env: "dev", rows: taskRows(context.Background(), repos), existing: map[string]bool{}}
	names := func(rows []int) []string {
		m := tm.(taskPickModel)
		out := []string{}
		for _, i := range rows {
			out = append(out, m.rows[i].name)
		}
		return out
	}
	check := func(picked, rest, under string) {
		t.Helper()
		m := tm.(taskPickModel)
		m.settle()
		if got := strings.Join(names(m.pickedRows()), " "); got != picked {
			t.Fatalf("picked %q, want %q", got, picked)
		}
		if got := strings.Join(names(m.visible()), " "); got != rest {
			t.Fatalf("rest %q, want %q", got, rest)
		}
		if got := m.rows[m.under()].name; got != under {
			t.Fatalf("under %q, want %q", got, under)
		}
	}
	check("adrs", "api spec web", "api")
	tm = taskKeys(tm, " ", "j", " ")
	check("adrs api web", "spec", "spec")
	if v := ansi.Strip(tm.View()); !regexp.MustCompile(`\[1\] picked · 3\n(.*\n){3}\n  \[2\] to pick from · 1\n> •  spec`).MatchString(v) {
		t.Fatalf("%s", v)
	}
	tm = taskKeys(tm, "1")
	check("adrs api web", "spec", "web")
	tm = taskKeys(tm, "k", " ")
	check("adrs web", "api spec", "web")
	tm = taskKeys(tm, "2")
	check("adrs web", "api spec", "api")
	tm = taskKeys(tm, "1", "k", "k", "2", "1")
	check("adrs web", "api spec", "adrs")
}

// TestEscKeepsASearchThenClearsItThenLeaves: esc after typing a search
// keeps it, as enter does; the next clears it and the third leaves.
func TestEscKeepsASearchThenClearsItThenLeaves(t *testing.T) {
	t.Parallel()
	repos := map[string]unibox.IndexedRepo{"spec": {URL: "https://forge.example.com/x/spec.git", Default: unibox.RepoOff}}
	var tm tea.Model = taskPickModel{env: "dev", rows: taskRows(context.Background(), repos), existing: map[string]bool{}}
	tm = taskKeys(tm, "/", "s")
	esc := func() taskPickModel {
		tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyEsc})
		return tm.(taskPickModel)
	}
	if m := esc(); m.filtering || m.query != "s" || m.gaveUp {
		t.Fatalf("first esc: %+v", m)
	}
	if m := esc(); m.query != "" || m.gaveUp {
		t.Fatalf("second esc: %+v", m)
	}
	if m := esc(); !m.gaveUp {
		t.Fatalf("third esc: %+v", m)
	}
}

func TestEachRepositoryGetsItsOwnBranchChosenAmongThoseItHas(t *testing.T) {
	t.Parallel()
	checkout := func() string {
		dir := t.TempDir()
		for _, a := range [][]string{
			{"init", "-q", "-b", "trunk"},
			{"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "first"},
			{"branch", "feature/a"},
			{"update-ref", "refs/remotes/origin/release/1", "HEAD"},
		} {
			if b, err := exec.Command("git", append([]string{"-C", dir}, a...)...).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, b)
			}
		}
		return dir
	}
	read := true
	repos := map[string]unibox.IndexedRepo{
		"docs": {URL: checkout(), Default: unibox.RepoOff, Context: &read},
		"web":  {URL: checkout(), Default: unibox.RepoOff},
	}
	var tm tea.Model = taskPickModel{env: "dev", rows: taskRows(context.Background(), repos), existing: map[string]bool{}}
	// A context repository reads a branch it has, and is offered no other.
	tm = taskKeys(tm, "b", "nope", "enter")
	if v := tm.View(); !strings.Contains(v, "docs has no nope") {
		t.Fatalf("%s", v)
	}
	tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyEsc})
	tm = taskKeys(tm, "b", "rel")
	if v := tm.View(); strings.Contains(v, "+ new") || !strings.Contains(v, "release/1") {
		t.Fatalf("%s", v)
	}
	// Enter takes the one chosen, and picks the repository.
	tm = taskKeys(tm, "enter")
	// One worked in may have a new one, or one it has, chosen below it.
	tm = taskKeys(tm, "b", "feat")
	if v := tm.View(); !strings.Contains(v, "+ new feat from trunk") || !strings.Contains(v, "feature/a") {
		t.Fatalf("%s", v)
	}
	tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyDown})
	tm = taskKeys(tm, "enter")
	got := tm.(taskPickModel)
	if v := got.View(); !strings.Contains(v, "2 picked · branches there are in 1") || strings.Contains(v, "→") {
		t.Fatalf("%s", v)
	}
	// B goes to the picked ones worked in alone; a new one shows what it
	// is made from.
	tm = taskKeys(got, "B")
	if v := tm.View(); !strings.Contains(v, "feature/a_") {
		t.Fatalf("%s", v)
	}
	tm, _ = tm.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	tm = taskKeys(tm, "x/new", "enter")
	got = tm.(taskPickModel)
	if v := got.View(); !strings.Contains(v, "trunk → x/new") || !strings.Contains(v, "new branches in 1") {
		t.Fatalf("%s", v)
	}
	ins := map[string]unibox.RepoInput{}
	for _, in := range got.inputs() {
		ins[in.Name] = in
	}
	if in := ins["docs"]; !in.Context || in.Branch != "release/1" || in.Push {
		t.Fatalf("%+v", in)
	}
	if in := ins["web"]; in.Branch != "x/new" || in.Clone {
		t.Fatalf("%+v", in)
	}
}
