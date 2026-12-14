package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/tobola/unibox/internal/unibox"
)

// Serial: it gives the agents of this machine a home of its own.
func TestSkillsAreWrittenTakenFromAnAgentAndSwitched(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	paths := cliFixture(t)
	if out, log, err := run(t, paths, "", "skill", "new", "notes", "--no-edit"); err != nil || !strings.Contains(out, "wrote skill notes") || strings.Contains(log, "edit ") {
		t.Fatalf("%v %s %s", err, out, log)
	}
	if _, err := os.Stat(filepath.Join(paths.OwnSkillsDir(), "notes", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	review := filepath.Join(home, ".claude", "skills", "review")
	if err := os.MkdirAll(review, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(review, "SKILL.md"), []byte("---\ndescription: Reviews a change.\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _, err := run(t, paths, "", "skill", "import"); err != nil || !strings.Contains(out, "review") || !strings.Contains(out, "claude") {
		t.Fatalf("%v %s", err, out)
	}
	if _, _, err := run(t, paths, "", "skill", "import", "review", "-g"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, paths, "", "skill", "install", "review", "no"); err != nil {
		t.Fatal(err)
	}
	out, _, err := run(t, paths, "", "skill", "ls", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Skills []unibox.EnvSkill `json:"skills"`
	}
	if err := json.Unmarshal([]byte(out), &listed); err != nil || len(listed.Skills) != 2 {
		t.Fatalf("%v %s", err, out)
	}
	for _, s := range listed.Skills {
		switch s.Name {
		case "notes":
			if !s.Install || s.From != unibox.FromYours || s.Dir == "" {
				t.Fatalf("%+v", s)
			}
		case "review":
			if s.Install || s.From != unibox.FromYoursAll || s.InstallFrom != unibox.FromYours || s.Description != "Reviews a change." {
				t.Fatalf("%+v", s)
			}
		}
	}
	// Without a terminal, editing says where the file is.
	if _, log, err := run(t, paths, "", "skill", "edit", "review"); err != nil || !strings.Contains(log, "edit ~/.claude/skills/review/SKILL.md") {
		t.Fatalf("%v %s", err, log)
	}
	if _, _, err := run(t, paths, "", "skill", "rm", "notes"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, paths, "", "skill", "rm", "notes"); err == nil {
		t.Fatal("a skill forgotten was forgotten again")
	}
	if _, _, err := run(t, paths, "", "skill", "install", "nope", "yes"); err == nil || !strings.Contains(err.Error(), "no skill nope") {
		t.Fatalf("%v", err)
	}
}

func TestLeavingTheSkillsSaysHowManyAreInstalled(t *testing.T) {
	t.Parallel()
	skills := map[string]unibox.EnvSkill{"a": {Install: true}, "b": {Install: true, From: unibox.FromYours}, "c": {}}
	if got, want := skillSummary("env dev", skills), "3 skills in env dev · 2 installed · 1 yours - unibox skill ls lists them"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}

func TestTheTeamsPicksComeBeforeYoursAndWhatSourcesOffer(t *testing.T) {
	t.Parallel()
	skills := map[string]unibox.EnvSkill{
		"a-offer": {Offered: true, Source: "z"},
		"b-offer": {Offered: true, Source: "a"},
		"c-mine":  {Install: true, From: unibox.FromYoursAll},
		"d-off":   {From: unibox.FromEnv},
		"e-team":  {Install: true, From: unibox.FromRepo},
	}
	if got := strings.Join(skillOrder(skills), " "); got != "e-team d-off c-mine b-offer a-offer" {
		t.Fatalf("%s", got)
	}
}

func TestASourceOfYoursIsNamedAndOneSandboxInstallsFromIt(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	addSandboxes(t, paths, "dev-a", "dev-b")
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "probe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "probe", "SKILL.md"), []byte("---\ndescription: Probes.\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, paths, "", "skill", "source", "add", "mine", dir, "-g"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, paths, "", "skill", "install", "probe", "yes", "-s", "dev-b"); err != nil {
		t.Fatal(err)
	}
	for sandbox, want := range map[string]bool{"dev-a": false, "dev-b": true} {
		out, _, err := run(t, paths, "", "skill", "ls", "-s", sandbox, "--json")
		if err != nil {
			t.Fatal(err)
		}
		var listed struct {
			Skills []unibox.EnvSkill `json:"skills"`
		}
		if err := json.Unmarshal([]byte(out), &listed); err != nil || len(listed.Skills) != 1 || listed.Skills[0].Install != want {
			t.Fatalf("%s: %v %s", sandbox, err, out)
		}
	}
	if _, _, err := run(t, paths, "", "skill", "install", "probe", "yes", "-s", "dev-b", "-g"); err == nil {
		t.Fatal("-s and -g were taken together")
	}
	if _, _, err := run(t, paths, "", "skill", "source", "rm", "mine", "-g"); err != nil {
		t.Fatal(err)
	}
}

func TestInstalledSkillsStandAboveWhatTheFilterSearches(t *testing.T) {
	t.Parallel()
	m := listModel{header: []string{"", "SKILL"}, rows: [][]string{{"✓", "review"}, {"•", "pdf"}, {"•", "lint"}}, ids: []string{"review", "pdf", "lint"},
		upper: []bool{true, false, false}, upperLabel: "installed", lowerLabel: "to install from", upperEmpty: "nothing yet",
		actions: []listAction{{key: " ", name: "install", help: "install"}}}
	v := ansi.Strip(m.View())
	if !strings.Contains(v, "[1] installed · 1") || !strings.Contains(v, "[2] to install from · 2") {
		t.Fatalf("%s", v)
	}
	if m.id() != "pdf" {
		t.Fatalf("%q", m.id())
	}
	// The filter searches below; what is installed stays above.
	got := listKeys(m, "/", "l", "i", "n", "enter")
	if v := ansi.Strip(got.View()); !strings.Contains(v, "review") || strings.Contains(v, "pdf") || got.id() != "lint" {
		t.Fatalf("%s", v)
	}
	if got = listKeys(m, "1"); got.id() != "review" {
		t.Fatalf("%q", got.id())
	}
	if got = listKeys(m, "k"); got.id() != "review" || !got.above {
		t.Fatalf("up from the first below is not the last above: %q", got.id())
	}
}

func TestTabsThatDoNotFitSayHowManyMoreAndMarkTheContexts(t *testing.T) {
	t.Parallel()
	tabs := []string{"All", "alpha", "beta", "gamma", "delta", "epsilon", "zeta"}
	bar := ansi.Strip(tabBar(tabs, 4, 2, 30))
	if !strings.Contains(bar, "[delta]") || !strings.Contains(bar, "‹ 4") || strings.Contains(bar, "All") {
		t.Fatalf("%q", bar)
	}
	if bar := ansi.Strip(tabBar(tabs, 1, -1, 30)); !strings.Contains(bar, "[alpha]") || !strings.Contains(bar, " ›") {
		t.Fatalf("%q", bar)
	}
	if bar := ansi.Strip(tabBar(tabs, 2, 2, 0)); !strings.Contains(bar, "[beta ●]") || !strings.Contains(bar, "zeta") {
		t.Fatalf("%q", bar)
	}
}

func TestAListOpensOnTheTabAskedForAndNeverOnAnotherInItsPlace(t *testing.T) {
	t.Parallel()
	tabs := newTabSet()
	tabs.add("Global", "", false)
	tabs.add("dev", "dev/dev-a", true)
	tabs.add("web", "web/web-x", false)
	for id, want := range map[string]int{"": 0, "dev/dev-a": 1, "web/": 2, "web/web": 2, "typo": -1, "ops/": -1} {
		if got := tabs.index(id); got != want {
			t.Fatalf("%q: %d, want %d", id, got, want)
		}
	}
	shown := ""
	o := &options{}
	if err := o.inTabs(tabs, "typo", "x", func(id string) error { shown = id; return nil }); err != nil || shown != "typo" {
		t.Fatalf("%v %q", err, shown)
	}
}
