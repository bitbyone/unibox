package unibox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tobola/unibox/internal/unibox/api"
)

// skillRepo is a git repository of skills, each a directory under skills/
// with its SKILL.md, and its address.
func skillRepo(t *testing.T, skills ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, s := range skills {
		write(t, filepath.Join(dir, "skills", s, "SKILL.md"), "---\nname: "+s+"\ndescription: The "+s+" skill.\n---\n\nDo "+s+".\n")
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "skills"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return "file://" + dir
}

func teamFileOf(m *Manager) string {
	return TeamFile(m.Config.Envs["dev"].Files[0])
}

func TestSkillsAreLayeredFromTheTeamsSourcesToThePersonsEnv(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	repo := skillRepo(t, "review", "pdf", "lint", "notes")
	write(t, teamFileOf(m), `skill_sources:
  team:
    url: `+repo+`
    path: skills
skills:
  review:
    source: team
  lint:
    source: team
    install: no
  notes: yes
`)
	env := mustEnv(t, m)
	// Before the source is fetched, its skills are named and not yet here.
	if s := env.Skills["review"]; !s.Install || s.Dir != "" || s.From != FromEnv {
		t.Fatalf("%+v", s)
	}
	if _, offered := env.Skills["pdf"]; offered {
		t.Fatal("a source not fetched offered a skill")
	}
	if errs := m.FetchSkills(context.Background(), env, false); len(errs) > 0 {
		t.Fatal(errs)
	}
	own := t.TempDir()
	write(t, filepath.Join(own, "mine", "SKILL.md"), "---\ndescription: Mine.\n---\n")
	if err := m.SetSkill(Scope{}, "mine", Skill{URL: filepath.Join(own, "mine")}); err != nil {
		t.Fatal(err)
	}
	yes, no := true, false
	if err := m.SetSkillInstall(Scope{Env: "dev"}, "pdf", &yes); err != nil {
		t.Fatal(err)
	}
	if err := m.SetSkillInstall(Scope{Env: "dev"}, "review", &no); err != nil {
		t.Fatal(err)
	}
	env = mustEnv(t, m)
	review, pdf, lint, mine := env.Skills["review"], env.Skills["pdf"], env.Skills["lint"], env.Skills["mine"]
	if review.Install || review.InstallFrom != FromYours || review.Dir == "" || review.Description != "The review skill." {
		t.Fatalf("review %+v", review)
	}
	if !pdf.Offered || !pdf.Install || pdf.Source != "team" || pdf.Path != "skills/pdf" || pdf.Dir == "" {
		t.Fatalf("pdf %+v", pdf)
	}
	if lint.Install || lint.Offered {
		t.Fatalf("lint %+v", lint)
	}
	// A team's switch of a skill its source offers finds the skill there.
	if notes := env.Skills["notes"]; !notes.Install || notes.InstallFrom != FromEnv || notes.Dir == "" || notes.Offered || notes.Source != "team" {
		t.Fatalf("notes %+v", notes)
	}
	if !mine.Install || mine.From != FromYoursAll || mine.Dir != filepath.Join(own, "mine") || mine.Description != "Mine." {
		t.Fatalf("mine %+v", mine)
	}
	// install is written as a person writes it.
	b, err := os.ReadFile(filepath.Join(m.Paths.Config, "config.yaml"))
	if err != nil || !strings.Contains(string(b), "install: no") || !strings.Contains(string(b), "install: yes") {
		t.Fatalf("%v\n%s", err, b)
	}
	// A switch of a skill nothing names stays told, not fatal.
	if err := m.SetSkillInstall(Scope{Env: "dev"}, "gone", &yes); err != nil {
		t.Fatal(err)
	}
	if s := mustEnv(t, m).Skills["gone"]; s.URL != "" || !s.Install {
		t.Fatalf("%+v", s)
	}
}

func TestASkillsRepositoryFollowsItsRefWhenUpdated(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	repo := skillRepo(t, "review")
	write(t, teamFileOf(m), "skills:\n  review:\n    url: "+repo+"\n")
	ctx := context.Background()
	if errs := m.FetchSkills(ctx, mustEnv(t, m), false); len(errs) > 0 {
		t.Fatal(errs)
	}
	dir := strings.TrimPrefix(repo, "file://")
	write(t, filepath.Join(dir, "skills", "review", "SKILL.md"), "---\ndescription: Newer.\n---\n")
	if out, err := exec.Command("git", "-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qam", "newer").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	clones := m.SkillClones()
	if len(clones) != 1 {
		t.Fatalf("%v", clones)
	}
	for clone, ref := range clones {
		if n, err := SkillsBehind(ctx, clone, ref); err != nil || n != 1 {
			t.Fatalf("%d %v", n, err)
		}
	}
	if s := mustEnv(t, m).Skills["review"]; s.Description != "The review skill." {
		t.Fatalf("%+v", s)
	}
	if errs := m.FetchSkills(ctx, mustEnv(t, m), true); len(errs) > 0 {
		t.Fatal(errs)
	}
	if s := mustEnv(t, m).Skills["review"]; s.Description != "Newer." {
		t.Fatalf("%+v", s)
	}
}

func TestASandboxGetsItsEnvsSkillsForEachAgentAndLosesThoseUninstalled(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	own := t.TempDir()
	for _, s := range []string{"review", "notes"} {
		write(t, filepath.Join(own, s, "SKILL.md"), "---\ndescription: "+s+"\n---\n")
	}
	write(t, filepath.Join(own, "review", "scripts", "run.sh"), "#!/bin/sh\n")
	// A skill's directory may be a link, as from a repository of dotfiles.
	linked := filepath.Join(t.TempDir(), "notes")
	if err := os.Symlink(filepath.Join(own, "notes"), linked); err != nil {
		t.Fatal(err)
	}
	for s, dir := range map[string]string{"review": filepath.Join(own, "review"), "notes": linked} {
		if err := m.SetSkill(Scope{Env: "dev"}, s, Skill{URL: dir}); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	home := filepath.Join(f.root, "box", "home")
	// A skill of the name that is not unibox's - sbx's store, a kit's - is
	// left as it is.
	write(t, filepath.Join(home, ".agents", "skills", "notes", "SKILL.md"), "the kit's\n")
	b := api.Sandbox{Name: "box", Env: "dev", Agent: "claude", Agents: map[string][]string{"copilot": {"copilot"}}}
	if err := m.syncSkills(ctx, &b, mustEnv(t, m)); err != nil {
		t.Fatal(err)
	}
	claude, agents := filepath.Join(home, ".claude", "skills"), filepath.Join(home, ".agents", "skills")
	for _, p := range []string{filepath.Join(claude, "review", "SKILL.md"), filepath.Join(claude, "review", "scripts", "run.sh"), filepath.Join(claude, "notes", SkillMarker), filepath.Join(claude, "notes", "SKILL.md"), filepath.Join(agents, "review", SkillMarker)} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(agents, "notes", "SKILL.md")); string(got) != "the kit's\n" {
		t.Fatalf("%q", got)
	}
	if b.Skills == nil || b.Skills.Dirs["claude"] != claude || b.Skills.Dirs["copilot"] != agents {
		t.Fatalf("%+v", b.Skills)
	}
	if len(skillArgs(b, FindAgent("claude"))) != 0 {
		t.Fatal("claude reading its own directory was given more")
	}
	// Given again unchanged, the sandbox is not touched.
	execs := len(f.called("exec box sh -c"))
	if err := m.syncSkills(ctx, &b, mustEnv(t, m)); err != nil {
		t.Fatal(err)
	}
	if len(f.called("exec box sh -c")) != execs {
		t.Fatal("unchanged skills were given again")
	}
	no := false
	if err := m.SetSkillInstall(Scope{Env: "dev"}, "review", &no); err != nil {
		t.Fatal(err)
	}
	if err := m.syncSkills(ctx, &b, mustEnv(t, m)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(claude, "review")); !os.IsNotExist(err) {
		t.Fatalf("an uninstalled skill stayed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(claude, "notes", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if err := m.SetSkillInstall(Scope{Env: "dev"}, "notes", &no); err != nil {
		t.Fatal(err)
	}
	if err := m.syncSkills(ctx, &b, mustEnv(t, m)); err != nil {
		t.Fatal(err)
	}
	if b.Skills != nil {
		t.Fatalf("%+v", b.Skills)
	}
	if left, _ := os.ReadDir(claude); len(left) != 0 {
		t.Fatalf("%v", left)
	}
	if got, _ := os.ReadFile(filepath.Join(agents, "notes", "SKILL.md")); string(got) != "the kit's\n" {
		t.Fatal("the kit's skill was removed")
	}
}

func TestClaudeReadsItsSkillsFromADirectoryItIsGivenWhenItsOwnIsReadOnly(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root writes a read-only directory")
	}
	m, f := managerFixture(t)
	own := t.TempDir()
	write(t, filepath.Join(own, "review", "SKILL.md"), "---\ndescription: r\n---\n")
	if err := m.SetSkill(Scope{Env: "dev"}, "review", Skill{URL: filepath.Join(own, "review")}); err != nil {
		t.Fatal(err)
	}
	// sbx's store, mounted read-only over claude's own directory.
	store := filepath.Join(f.root, "box", "home", ".claude", "skills")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(store, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(store, 0o755) })
	b := api.Sandbox{Name: "box", Env: "dev", Agent: "claude"}
	if err := m.syncSkills(context.Background(), &b, mustEnv(t, m)); err != nil {
		t.Fatal(err)
	}
	dir := b.Skills.Dirs["claude"]
	if !strings.HasSuffix(dir, claudeSkills) {
		t.Fatalf("%+v", b.Skills)
	}
	if _, err := os.Stat(filepath.Join(dir, "review", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if args := skillArgs(b, FindAgent("claude")); !slices.Equal(args, []string{"--add-dir=" + strings.TrimSuffix(dir, "/.claude/skills")}) {
		t.Fatalf("%v", args)
	}
}

func TestATeamsSkillMustSayWhereItIs(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	write(t, teamFileOf(m), "skills:\n  review:\n    source: nowhere\n")
	if _, err := m.Config.LoadEnv("dev"); err == nil || !strings.Contains(err.Error(), "no skill_sources") {
		t.Fatalf("%v", err)
	}
	write(t, teamFileOf(m), "skills:\n  review:\n    url: not an address\n")
	if _, err := m.Config.LoadEnv("dev"); err == nil || !strings.Contains(err.Error(), "no git address") {
		t.Fatalf("%v", err)
	}
	write(t, teamFileOf(m), "skills:\n  review:\n    url: https://example.com/skills.git\n    path: ../out\n")
	if _, err := m.Config.LoadEnv("dev"); err == nil || !strings.Contains(err.Error(), "leaves the repository") {
		t.Fatalf("%v", err)
	}
}

func TestATeamNamesSkillsOfItsEnvRepositoryByPath(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	root := filepath.Dir(filepath.Dir(teamFileOf(m)))
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"code-review", "extra"} {
		write(t, filepath.Join(root, "skills", s, "SKILL.md"), "---\ndescription: "+s+"\n---\n")
	}
	write(t, teamFileOf(m), `skill_sources:
  ours:
    path: ../skills
skills:
  code-review:
    path: ../skills/code-review
`)
	env := mustEnv(t, m)
	review, extra := env.Skills["code-review"], env.Skills["extra"]
	if !review.Install || review.Dir != filepath.Join(root, "skills", "code-review") {
		t.Fatalf("code-review %+v", review)
	}
	if !extra.Offered || extra.Install || extra.Source != "ours" || extra.Dir != filepath.Join(root, "skills", "extra") {
		t.Fatalf("extra %+v", extra)
	}
	// Nothing of the env repository is cloned.
	if errs := m.FetchSkills(context.Background(), env, true); len(errs) > 0 || len(m.SkillClones()) != 0 {
		t.Fatalf("%v %v", errs, m.SkillClones())
	}
	b := api.Sandbox{Name: "box", Env: "dev", Agent: "copilot"}
	if err := m.syncSkills(context.Background(), &b, env); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.root, "box", "home", ".agents", "skills", "code-review", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	// A path out of the env repository names the machine, not the team's.
	write(t, teamFileOf(m), "skills:\n  away:\n    path: ../../elsewhere\n")
	if _, err := m.Config.LoadEnv("dev"); err == nil || !strings.Contains(err.Error(), "out of the env repository") {
		t.Fatalf("%v", err)
	}
	write(t, teamFileOf(m), "skill_sources:\n  away:\n    path: /etc\n")
	if _, err := m.Config.LoadEnv("dev"); err == nil || !strings.Contains(err.Error(), "relative to") {
		t.Fatalf("%v", err)
	}
}

func TestYourSourceOffersItsSkillsAndOneSandboxGetsOneAlone(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	mine := t.TempDir()
	for _, s := range []string{"probe", "notes"} {
		write(t, filepath.Join(mine, s, "SKILL.md"), "---\ndescription: "+s+"\n---\n")
	}
	if err := m.SetSkillSource(Scope{}, "mine", SkillSource{URL: mine}); err != nil {
		t.Fatal(err)
	}
	env := mustEnv(t, m)
	if s := env.Skills["probe"]; !s.Offered || s.Install || s.Source != "mine" || s.Dir != filepath.Join(mine, "probe") {
		t.Fatalf("%+v", s)
	}
	global, err := m.Config.GlobalSkills()
	if err != nil || !global["notes"].Offered {
		t.Fatalf("%v %+v", err, global)
	}
	// Installed in one of the env's two sandboxes alone.
	yes := true
	if err := m.SetSandboxSkillInstall("box-b", "probe", &yes); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, name := range []string{"box-a", "box-b"} {
		b := api.Sandbox{Name: name, Env: "dev", Agent: "copilot"}
		if err := m.syncSkills(ctx, &b, mustEnv(t, m)); err != nil {
			t.Fatal(err)
		}
		_, err := os.Stat(filepath.Join(f.root, name, "home", ".agents", "skills", "probe", "SKILL.md"))
		if got := err == nil; got != (name == "box-b") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	all, err := m.Config.SandboxSkills(mustEnv(t, m), "box-b")
	if err != nil || !all["probe"].Install || all["probe"].InstallFrom != FromYoursSandbox {
		t.Fatalf("%v %+v", err, all["probe"])
	}
	if err := m.SetSandboxSkillInstall("box-b", "probe", nil); err != nil {
		t.Fatal(err)
	}
	if _, kept := m.Config.Sandboxes["box-b"]; kept {
		t.Fatal("an empty say for a sandbox was kept")
	}
}

// TestForgettingASourceUninstallsItsSkills: a source forgotten takes its
// skills with it, and the person's says of them - for the env and for a
// sandbox - that nothing offers any more.
func TestForgettingASourceUninstallsItsSkills(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	mine := t.TempDir()
	for _, s := range []string{"probe", "notes", "lint"} {
		write(t, filepath.Join(mine, s, "SKILL.md"), "---\ndescription: "+s+"\n---\n")
	}
	if err := m.SetSkillSource(Scope{Env: "dev"}, "mine", SkillSource{URL: mine}); err != nil {
		t.Fatal(err)
	}
	if src := mustEnv(t, m).SkillSources["mine"]; src.From != FromYours {
		t.Fatalf("%+v", src)
	}
	yes := true
	if err := m.SetSkillInstall(Scope{Env: "dev"}, "probe", &yes); err != nil {
		t.Fatal(err)
	}
	if err := m.Paths.State(func(s *State) error {
		s.Sandboxes["box-b"] = api.Sandbox{Name: "box-b", Env: "dev"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetSandboxSkillInstall("box-b", "notes", &yes); err != nil {
		t.Fatal(err)
	}
	offered, installed, err := m.RemoveSkillSource(Scope{Env: "dev"}, "mine")
	if err != nil || offered != 3 || installed != 1 {
		t.Fatalf("%v %d %d", err, offered, installed)
	}
	c, _ := m.Paths.LoadConfig()
	if c.Envs["dev"].Skills != nil || c.Envs["dev"].SkillSources != nil || c.Sandboxes["box-b"].Skills != nil {
		t.Fatalf("%+v %+v", c.Envs["dev"], c.Sandboxes)
	}
	if skills := mustEnv(t, m).Skills; len(skills) != 0 {
		t.Fatalf("%+v", skills)
	}
}

// TestASourceForEveryEnvGoesWithTheSkillsAnEnvTookFromIt.
func TestASourceForEveryEnvGoesWithTheSkillsAnEnvTookFromIt(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	mine := t.TempDir()
	write(t, filepath.Join(mine, "probe", "SKILL.md"), "---\ndescription: probe\n---\n")
	if err := m.SetSkillSource(Scope{}, "mine", SkillSource{URL: mine}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetSkill(Scope{Env: "dev"}, "probe", Skill{Source: "mine"}); err != nil {
		t.Fatal(err)
	}
	if s := mustEnv(t, m).Skills["probe"]; !s.Install || s.Source != "mine" {
		t.Fatalf("%+v", s)
	}
	if offered, installed, err := m.RemoveSkillSource(Scope{}, "mine"); err != nil || offered != 1 || installed != 1 {
		t.Fatalf("%v %d %d", err, offered, installed)
	}
	if c, _ := m.Paths.LoadConfig(); c.Envs["dev"].Skills != nil || c.SkillSources != nil {
		t.Fatalf("%+v", c.Envs["dev"])
	}
}
