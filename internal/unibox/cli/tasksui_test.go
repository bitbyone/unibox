package cli

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/tobola/unibox/internal/unibox/api"
)

func TestATaskIsPickedAndActedOnByAKey(t *testing.T) {
	t.Parallel()
	rows := []taskRow{
		{Task: api.Task{ID: "t1", Sandbox: "dev", Agent: "codex", State: "ready"}, agents: []string{"claude", "codex", "copilot"}},
		{Task: api.Task{ID: "t2", Alias: "fix", Sandbox: "dev", State: "ready"}, sessions: 1, agents: []string{"claude"}},
	}
	keys := func(m tasksModel, ks ...string) tasksModel {
		t.Helper()
		for _, k := range ks {
			var msg tea.KeyMsg
			switch k {
			case "enter":
				msg = tea.KeyMsg{Type: tea.KeyEnter}
			case "esc":
				msg = tea.KeyMsg{Type: tea.KeyEsc}
			default:
				msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
			}
			next, _ := m.Update(msg)
			m = next.(tasksModel)
		}
		return m
	}
	for _, c := range []struct {
		keys       []string
		kind, task string
		agent      string
	}{
		{[]string{"r"}, "repos", "t1", ""},
		{[]string{"t"}, "new", "t1", ""},
		{[]string{"j", "enter"}, "resume", "t2", ""},
		{[]string{"j", "j", "s"}, "shell", "t2", ""},
		// The picker starts at the task's agent.
		{[]string{"a", "l", "enter"}, "resume", "t1", "copilot"},
		{[]string{"a", "h", "h", "h", "enter"}, "resume", "t1", "claude"},
		{[]string{"a", "esc", "n"}, "rename", "t1", ""},
		{[]string{"d", "n", "d", "y"}, "remove", "t1", ""},
	} {
		m := keys(tasksModel{rows: rows}, c.keys...)
		if m.chosen == nil || m.chosen.kind != c.kind || m.chosen.task.ID != c.task || m.chosen.agent != c.agent {
			t.Fatalf("%v: %+v", c.keys, m.chosen)
		}
	}
	if m := keys(tasksModel{rows: rows}, "j", "q"); m.chosen != nil || m.View() != "" {
		t.Fatalf("q chose %+v, or left the list drawn", m.chosen)
	}
	m := keys(tasksModel{rows: rows}, "j")
	if v := m.View(); !strings.Contains(v, "fix (t2)") || !strings.Contains(v, "s shell") {
		t.Fatalf("%q", v)
	}
	if v := keys(m, "a").View(); !strings.Contains(v, "Resume fix with") {
		t.Fatalf("%q", v)
	}
}

func TestTaskAndResumeAloneListOrAskForATaskWithoutATerminal(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	if out, _, err := run(t, paths, "", "task"); err != nil || !strings.Contains(out, "TASK") {
		t.Fatalf("%v %q", err, out)
	}
	if _, _, err := run(t, paths, "", "resume"); err == nil || !strings.Contains(err.Error(), "name the task") {
		t.Fatalf("%v", err)
	}
}

func TestUniboxAloneAtATerminalIsTheTaskList(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	var out, log bytes.Buffer
	o := &options{paths: paths, input: strings.NewReader("q"), output: &out, log: &log, interactive: true}
	root := o.root()
	root.SetArgs([]string{})
	if err := root.Execute(); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if !strings.Contains(log.String(), "no tasks yet") {
		t.Fatalf("%q\n%q", out.String(), log.String())
	}
}

func TestATasksRepositoriesSayWhetherEachIsMountedAndFromWhere(t *testing.T) {
	t.Parallel()
	rows := []taskRow{
		{Task: api.Task{ID: "pricing", Sandbox: "dev", State: "ready", Repositories: []api.Repository{
			{Name: "web", Branch: "feat/pricing", HostPath: "/srv/checkouts/customers/acme/frontends/web", Mounted: true},
			{Name: "api", Branch: "feat/pricing", HostPath: "/srv/checkouts/api"},
			{Name: "adrs", URL: "https://github.com/acme/adrs.git", Context: true},
		}}},
		{Task: api.Task{ID: "fix", Sandbox: "dev", State: "ready", Repositories: []api.Repository{{Name: "spec", Branch: "main", URL: "https://github.com/acme/spec.git"}}}},
	}
	// Wide enough, a repository is a line of its own.
	v := ansi.Strip(tasksModel{rows: rows, width: 200}.View())
	for _, want := range []string{
		"web@feat/pricing  mount: /srv/checkouts/customers/acme/frontends/web",
		"api@feat/pricing  clone: /srv/checkouts/api",
		"adrs@default  clone: https://github.com/acme/adrs.git",
		"spec@main  clone: https://github.com/acme/spec.git",
	} {
		if !strings.Contains(v, want) {
			t.Fatalf("no %q in\n%s", want, v)
		}
	}
	// The tasks follow one another without a blank line.
	if !strings.Contains(v, "github.com/acme/adrs.git\n  fix") {
		t.Fatalf("%s", v)
	}
	// A mount's path is painted on every line it takes when wrapped.
	if got := paintWhere([]string{"mount: /srv/a/", "b/c"}); got[1] != mountPath.Render("b/c") || !strings.HasPrefix(got[0], repoMount.Render("mount:")) {
		t.Fatalf("%q", got)
	}
	// Narrow, a path wraps in its column and no line is cut.
	narrow := tasksModel{rows: rows, width: 80}.View()
	for _, l := range strings.Split(narrow, "\n") {
		if w := lipgloss.Width(l); w > 79 {
			t.Fatalf("%d wide: %q", w, ansi.Strip(l))
		}
	}
	if s := ansi.Strip(narrow); !strings.Contains(s, "frontends/") || !strings.Contains(s, "web") {
		t.Fatalf("%s", s)
	}
}

// The list shows every sandbox's tasks, so it starts on the context's
// sandbox, whose agents a person expects, and comes back to the task
// acted on.
func TestTaskListStartsInTheContextsSandbox(t *testing.T) {
	t.Parallel()
	rows := []taskRow{
		{Task: api.Task{ID: "a1", Sandbox: "work"}},
		{Task: api.Task{ID: "a2", Sandbox: "work"}},
		{Task: api.Task{ID: "b1", Sandbox: "personal"}},
		{Task: api.Task{ID: "b2", Sandbox: "personal"}},
	}
	for _, c := range []struct {
		task, sandbox string
		want          int
	}{
		{"", "personal", 2},
		{"", "work", 0},
		{"", "", 0},
		{"", "gone", 0},
		{"b2", "work", 3},
		{"removed", "personal", 2},
	} {
		if got := startRow(rows, c.task, c.sandbox); got != c.want {
			t.Fatalf("startRow(%q, %q) = %d, want %d", c.task, c.sandbox, got, c.want)
		}
	}
}

func TestAFailedRemovalSaysWhyAndIsForcedByTypingForce(t *testing.T) {
	t.Parallel()
	rows := []taskRow{{Task: api.Task{ID: "t1", Sandbox: "dev", State: "ready"}}}
	failed := func() tasksModel {
		return tasksModel{rows: rows, mode: tasksRemoveFailed, removeErr: "task t1 may contain unpushed work"}
	}
	press := func(m tasksModel, msgs ...tea.KeyMsg) tasksModel {
		t.Helper()
		for _, msg := range msgs {
			next, _ := m.Update(msg)
			m = next.(tasksModel)
		}
		return m
	}
	runes := func(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }
	enter, esc := tea.KeyMsg{Type: tea.KeyEnter}, tea.KeyMsg{Type: tea.KeyEsc}
	if v := failed().View(); !strings.Contains(v, "was not removed: task t1 may contain unpushed work") || !strings.Contains(v, "f force") {
		t.Fatalf("%q", v)
	}
	// Acknowledged, the list is back as it was.
	for _, ack := range []tea.KeyMsg{enter, esc} {
		if m := press(failed(), ack); m.mode != tasksList || m.chosen != nil || m.removeErr != "" {
			t.Fatalf("%+v", m)
		}
	}
	m := press(failed(), runes("f"))
	if !strings.Contains(m.View(), "Write 'force' to delete it") {
		t.Fatalf("%q", m.View())
	}
	// Anything but the word removes nothing.
	if m := press(m, runes("forc"), enter); m.chosen != nil || m.mode != tasksForce || m.typed != "" {
		t.Fatalf("%+v", m)
	}
	if m := press(m, runes("forcx"), tea.KeyMsg{Type: tea.KeyBackspace}, runes("e"), enter); m.chosen == nil || m.chosen.kind != "force-remove" || m.chosen.task.ID != "t1" {
		t.Fatalf("%+v", m.chosen)
	}
	if m := press(m, esc); m.mode != tasksList || m.chosen != nil {
		t.Fatalf("%+v", m)
	}
}

// TestALockedTaskIsRedAndNotRemoved: the list says when each task was
// made; l locks or unlocks the task under the cursor; a locked one is
// drawn red, says so in its state, and d says it is locked rather than
// asking to remove it.
func TestALockedTaskIsRedAndNotRemoved(t *testing.T) {
	t.Parallel()
	rows := []taskRow{
		{Task: api.Task{ID: "t1", Sandbox: "dev", State: "ready", Locked: true, Created: time.Now().Add(-3 * time.Hour)}},
		{Task: api.Task{ID: "t2", Sandbox: "dev", State: "ready"}},
	}
	press := func(m tasksModel, k string) tasksModel {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
		return next.(tasksModel)
	}
	m := tasksModel{rows: rows, width: 160, height: 40}
	view := ansi.Strip(m.View())
	for _, want := range []string{"CREATED", "3h ago", "ready, locked", "p unlock"} {
		if !strings.Contains(view, want) {
			t.Errorf("%q is not in the list:\n%s", want, view)
		}
	}
	if !strings.Contains(m.View(), taskLocked.Render("t1")) {
		t.Errorf("the locked task is not red:\n%s", m.View())
	}
	if m := press(m, "p"); m.chosen == nil || m.chosen.kind != "lock" || m.chosen.task.ID != "t1" {
		t.Fatalf("p chose %+v", m.chosen)
	}
	// l is moving, never an action: it turns to the next tab.
	tabbed := m
	tabbed.tabs = []string{"All", "dev"}
	if got := press(tabbed, "l"); got.chosen != nil || got.tab != 1 {
		t.Fatalf("l in tabs: %+v", got)
	}
	m = press(m, "d")
	if m.mode != tasksLocked || !strings.Contains(ansi.Strip(m.View()), "is locked, kept from removal") {
		t.Fatalf("d on a locked task:\n%s", ansi.Strip(m.View()))
	}
	if m = press(m, "y"); m.chosen != nil || m.mode != tasksList {
		t.Fatalf("a locked task was removed: %+v", m.chosen)
	}
}

// TestResumeAloneStartsNothingWhereNoTaskIs: unibox resume alone, in a
// checkout no task holds, says so and lists nothing to choose from.
func TestResumeAloneStartsNothingWhereNoTaskIs(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	addSandboxes(t, paths, "dev")
	var out, log bytes.Buffer
	o := &options{paths: paths, input: strings.NewReader("q"), output: &out, log: &log, interactive: true}
	root := o.root()
	root.SetArgs([]string{"resume"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "no task holds") {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if strings.Contains(log.String(), "dev-task") || strings.Contains(out.String(), "dev-task") {
		t.Fatalf("the tasks were listed:\n%s%s", out.String(), log.String())
	}
}

func TestTasksStandFromTheMostRecentlyUsed(t *testing.T) {
	t.Parallel()
	now := time.Now()
	rows := []taskRow{
		{Task: api.Task{ID: "old", Created: now.Add(-72 * time.Hour)}},
		{Task: api.Task{ID: "made-lately", Created: now.Add(-2 * time.Hour)}},
		{Task: api.Task{ID: "used-lately", Created: now.Add(-96 * time.Hour), Used: now.Add(-time.Hour)}},
		{Task: api.Task{ID: "running", Created: now.Add(-200 * time.Hour), Used: now.Add(-100 * time.Hour)}, sessions: 1},
	}
	slices.SortStableFunc(rows, func(x, y taskRow) int { return compareUse(y.Task, y.sessions, x.Task, x.sessions) })
	got := []string{}
	for _, r := range rows {
		got = append(got, r.ID)
	}
	if !slices.Equal(got, []string{"running", "used-lately", "made-lately", "old"}) {
		t.Fatalf("%v", got)
	}
	view := ansi.Strip(tasksModel{rows: rows, width: 160, height: 40}.View())
	for _, want := range []string{"USED", "now", "1h ago"} {
		if !strings.Contains(view, want) {
			t.Errorf("%q is not in the list:\n%s", want, view)
		}
	}
}
