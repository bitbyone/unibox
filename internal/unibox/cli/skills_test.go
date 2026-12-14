package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if got, want := skillSummary("dev", skills), "3 skills in env dev · 2 installed · 1 yours - unibox skill ls lists them"; got != want {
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
