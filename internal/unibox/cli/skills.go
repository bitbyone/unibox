package cli

import (
	"cmp"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
)

// The agent skills an env's sandboxes get: the team's, under skills: and
// skill_sources: in its unibox.yaml files, and the person's in
// config.yaml, for every env, every env of one env repository, or one.
// unibox copies those installed into each sandbox's agents' skills
// directories, as sbx's own store is one for every sandbox.

// skillInstallText is whether a skill is installed, marked when it is the
// person's say over the team's.
func skillInstallText(s unibox.EnvSkill) string {
	text := map[bool]string{true: "yes", false: "no"}[s.Install]
	if unibox.IsYours(s.InstallFrom) && s.From != s.InstallFrom {
		text += " (yours)"
	}
	return text
}

// skillFrom says where a skill comes from: the layer that names it, or
// the team's source that offers it.
func skillFrom(s unibox.EnvSkill) string {
	if s.Offered {
		return "offered by " + s.Source
	}
	return cmp.Or(repoFrom(s.From), "yours")
}

// skillSource is where a skill is, cut to what tells it apart: a
// directory of the env repository by its path there.
func skillSource(env unibox.Env, s unibox.EnvSkill) string {
	if !s.Local() {
		return s.Where()
	}
	dir := filepath.Join(s.URL, filepath.FromSlash(s.Path))
	if repo := env.Config.Repo; repo != "" {
		if rel, err := filepath.Rel(repo, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "env repo · " + filepath.ToSlash(rel)
		}
	}
	return tildePath(dir)
}

// skillGroup orders skills as a person looks for them: those the team
// names first, the installed before the rest, then yours, then those
// the team's sources merely offer, by source.
func skillGroup(s unibox.EnvSkill) (int, string) {
	switch {
	case unibox.IsYours(s.From):
		return 2, ""
	case s.Offered:
		return 3, s.Source
	case s.Install:
		return 0, ""
	}
	return 1, ""
}

// skillOrder is the env's skills by name, in the order skillGroup says.
func skillOrder(skills map[string]unibox.EnvSkill) []string {
	names := sorted(skills)
	slices.SortStableFunc(names, func(a, b string) int {
		ga, sa := skillGroup(skills[a])
		gb, sb := skillGroup(skills[b])
		return cmp.Or(cmp.Compare(ga, gb), strings.Compare(sa, sb))
	})
	return names
}

// skillState says what is wrong with a skill a sandbox is to get.
func skillState(s unibox.EnvSkill) string {
	switch {
	case s.URL == "":
		return "no such skill"
	case s.Dir == "" && s.Local():
		return "no SKILL.md there"
	case s.Dir == "":
		return "not fetched"
	}
	return ""
}

func (o *options) skillCommand() *cobra.Command {
	var envFlag string
	c := &cobra.Command{Use: "skill", Args: cobra.NoArgs, Short: "The agent skills an env's sandboxes get", Long: `The agent skills - directories with a SKILL.md - an env's sandboxes get.
The team names them under skills: in its unibox.yaml files, installed
unless it says install: no, and offers whole repositories of them under
skill_sources:; you add your own, from a forge's repository or a directory
of this machine, and say install: yes or no of any, for every env (-g),
for every env of one env repository (--env-repo) or for one.

unibox copies the installed skills into each sandbox as it starts, for
every agent the sandbox has, and at once into a running sandbox when you
change them here; an agent already running may need starting again to
read them. sbx's own skills store stays as it is: it is one for every
sandbox, whereas these follow the env.

Alone at a terminal, unibox skill lists them to filter with /, switch with
space, add, write or edit your own, take one an agent of this machine has,
remove yours, or update them.`, Example: "  unibox skill ls\n  unibox skill add https://github.com/anthropics/skills --path skills/pdf\n  unibox skill install pdf no\n  unibox skill new release-notes -g\n  unibox skill import frontend-design"}
	c.PersistentFlags().StringVarP(&envFlag, "env", "e", "", "Env (default: UNIBOX_ENV, the context's, or the only one)")
	load := func(cmd *cobra.Command) (unibox.Env, error) {
		name, err := o.envName(envFlag)
		if err != nil {
			return unibox.Env{}, err
		}
		env, err := o.manager.Config.LoadEnv(name)
		if err != nil {
			return env, err
		}
		// What the team's sources offer is known once they are fetched.
		if errs := o.manager.FetchSkills(cmd.Context(), env, false); len(errs) > 0 {
			for _, err := range errs {
				fmt.Fprintf(o.log, "warning: %v\n", err)
			}
		}
		return o.manager.Config.LoadEnv(name)
	}
	var lsSandbox string
	ls := &cobra.Command{Use: "ls", Args: cobra.NoArgs, Short: "List an env's skills, or a sandbox's, whether each is installed and where it comes from", RunE: func(cmd *cobra.Command, args []string) error {
		if lsSandbox != "" && envFlag == "" {
			envFlag = o.sandboxEnv(lsSandbox)
		}
		env, err := load(cmd)
		if err != nil {
			return err
		}
		all := env.Skills
		if lsSandbox != "" {
			if all, err = o.manager.Config.SandboxSkills(env, lsSandbox); err != nil {
				return err
			}
		}
		skills := []unibox.EnvSkill{}
		for _, name := range skillOrder(all) {
			skills = append(skills, all[name])
		}
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "env": env.Name, "sandbox": lsSandbox, "skills": skills})
		}
		if len(skills) == 0 {
			fmt.Fprintf(o.output, "env %s has no skills; unibox skill add adds one, unibox skill import takes one an agent of this machine has\n", env.Name)
			return nil
		}
		w := tabwriter.NewWriter(o.output, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "SKILL\tINSTALL\tFROM\tSOURCE\tSTATE\tDESCRIPTION")
		for _, s := range skills {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", s.Name, skillInstallText(s), skillFrom(s), cmp.Or(skillSource(env, s), "-"), cmp.Or(skillState(s), "-"), oneLine(s.Description))
		}
		return w.Flush()
	}}
	ls.Flags().StringVarP(&lsSandbox, "sandbox", "s", "", "List what this sandbox gets, with what you say for it alone")
	var add unibox.Skill
	var addInstall string
	var addEvery, addEnvRepo bool
	addCmd := &cobra.Command{Use: "add [name] url|directory", Args: cobra.RangeArgs(1, 2), Short: "Add a skill of yours, from a forge's repository or a directory of this machine", Long: `Add a skill of yours for the env, or with -g for every env: from a git
repository - --path names its directory there, else the one of its name is
looked for; a forge's page of the directory, as GitHub's .../tree/main/
skills/pdf, says the branch and the path at once - or a directory of this
machine with a SKILL.md, read as it is whenever a sandbox starts. Without
a name it is named after the directory.
A skill of the team's named again is yours from then on, where you say.`, Example: "  unibox skill add https://github.com/anthropics/skills/tree/main/skills/pdf\n  unibox skill add https://github.com/anthropics/skills --path skills/pdf\n  unibox skill add ~/notes/skills/review -g\n  unibox skill add frontend-design anthropics/skills --ref main", RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := o.repoScope(envFlag, addEvery, addEnvRepo)
		if err != nil {
			return err
		}
		name, source := "", args[0]
		if len(args) == 2 {
			name, source = args[0], args[1]
		}
		skill := add
		if p, err := unibox.ExpandPath(source); err == nil && isDirectory(p) {
			skill.URL = tildePath(p)
			name = cmp.Or(name, filepath.Base(filepath.Join(p, filepath.FromSlash(skill.Path))))
		} else if strings.HasPrefix(source, ".") || strings.HasPrefix(source, "/") || strings.HasPrefix(source, "~") {
			return fmt.Errorf("%s is no directory of this machine; give a skill's directory, or a forge's address", source)
		} else {
			if repo, ref, dir, ok := unibox.TreeAddress(cmd.Context(), source); ok {
				source, skill.Ref, skill.Path = repo, cmp.Or(skill.Ref, ref), cmp.Or(skill.Path, dir)
			}
			if skill.URL, err = skillAddress(source); err != nil {
				return err
			}
			if name == "" && skill.Path != "" {
				name = path.Base(skill.Path)
			}
			name = cmp.Or(name, repoNameOf(skill.URL))
		}
		if addInstall != "" {
			on, ok := yesOrNo(addInstall)
			if !ok {
				return fmt.Errorf("--install is yes or no")
			}
			skill.Install = &on
		}
		if err := o.manager.SetSkill(scope, name, skill); err != nil {
			return err
		}
		if err := o.reloadConfig(); err != nil {
			return err
		}
		if !skill.Local() {
			if err := o.fetchFor(cmd, scope); err != nil {
				return err
			}
		}
		if err := o.success(fmt.Sprintf("added skill %s %s", name, o.scopeText(scope))); err != nil {
			return err
		}
		o.syncSkillsNow(cmd, scope)
		return nil
	}}
	addCmd.Flags().StringVar(&add.Path, "path", "", "The skill's directory in the repository")
	addCmd.Flags().StringVar(&add.Ref, "ref", "", "Branch, tag or commit (default: the repository's default branch)")
	addCmd.Flags().StringVar(&addInstall, "install", "", "yes or no (default yes)")
	addCmd.Flags().StringVar(&add.Description, "description", "", "What it is, where its SKILL.md says nothing")
	addCmd.Flags().BoolVarP(&addEvery, "every-env", "g", false, "Add it for every env rather than this one")
	addCmd.Flags().BoolVar(&addEnvRepo, "env-repo", false, "Add it for every env of this env's repository")
	addCmd.MarkFlagsMutuallyExclusive("every-env", "env-repo")
	var rmEvery, rmEnvRepo bool
	rm := &cobra.Command{Use: "rm name", Args: cobra.ExactArgs(1), Short: "Forget a skill of yours, or your say of a team's", RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := o.repoScope(envFlag, rmEvery, rmEnvRepo)
		if err != nil {
			return err
		}
		if err := o.manager.RemoveSkill(scope, args[0]); err != nil {
			return err
		}
		if err := o.success(fmt.Sprintf("forgot skill %s %s", args[0], o.scopeText(scope))); err != nil {
			return err
		}
		o.syncSkillsNow(cmd, scope)
		return nil
	}}
	rm.Flags().BoolVarP(&rmEvery, "every-env", "g", false, "Forget the one named for every env")
	rm.Flags().BoolVar(&rmEnvRepo, "env-repo", false, "Forget the one named for every env of this env's repository")
	rm.MarkFlagsMutuallyExclusive("every-env", "env-repo")
	var instEvery, instEnvRepo bool
	var instSandbox string
	install := &cobra.Command{Use: "install name yes|no|-", Args: cobra.ExactArgs(2), Short: "Say whether the env's sandboxes, or one of them, get a skill, for you", Long: `Say whether a skill is installed: for the env's sandboxes, with -s for
one sandbox alone - over what its env says, to try a skill in one of two -
with -g for every env, or with --env-repo for every env of the env's
repository. - takes your say there back.`, RunE: func(cmd *cobra.Command, args []string) error {
		var on *bool
		if args[1] != "-" {
			v, ok := yesOrNo(args[1])
			if !ok {
				return fmt.Errorf("say yes, no, or - to take your say back, not %s", args[1])
			}
			on = &v
		}
		said := "as the layers beneath say"
		if on != nil {
			said = map[bool]string{true: "installed", false: "not installed"}[*on]
		}
		if instSandbox != "" {
			if instEvery || instEnvRepo || envFlag != "" {
				return fmt.Errorf("-s is one sandbox; leave out -e, -g and --env-repo")
			}
			envName := o.sandboxEnv(instSandbox)
			if envName == "" {
				return fmt.Errorf("sandbox %s not found; unibox sandbox ls lists them", instSandbox)
			}
			env, err := o.manager.Config.LoadEnv(envName)
			if err != nil {
				return err
			}
			if all, err := o.manager.Config.SandboxSkills(env, instSandbox); err == nil {
				if _, ok := all[args[0]]; !ok {
					return fmt.Errorf("sandbox %s has no skill %s; unibox skill ls -s %s lists them", instSandbox, args[0], instSandbox)
				}
			}
			if err := o.manager.SetSandboxSkillInstall(instSandbox, args[0], on); err != nil {
				return err
			}
			if err := o.success(fmt.Sprintf("skill %s is %s for sandbox %s", args[0], said, instSandbox)); err != nil {
				return err
			}
			o.syncSandboxSkillsNow(cmd, instSandbox)
			return nil
		}
		scope, err := o.repoScope(envFlag, instEvery, instEnvRepo)
		if err != nil {
			return err
		}
		if scope.Env != "" {
			env, err := o.manager.Config.LoadEnv(scope.Env)
			if err != nil {
				return err
			}
			if _, ok := env.Skills[args[0]]; !ok {
				return fmt.Errorf("env %s has no skill %s; unibox skill ls lists them", scope.Env, args[0])
			}
		}
		if err := o.manager.SetSkillInstall(scope, args[0], on); err != nil {
			return err
		}
		if err := o.reloadConfig(); err != nil {
			return err
		}
		if err := o.success(fmt.Sprintf("skill %s is %s %s", args[0], said, o.scopeText(scope))); err != nil {
			return err
		}
		o.syncSkillsNow(cmd, scope)
		return nil
	}}
	install.Flags().BoolVarP(&instEvery, "every-env", "g", false, "Say it for every env")
	install.Flags().BoolVar(&instEnvRepo, "env-repo", false, "Say it for every env of this env's repository")
	install.Flags().StringVarP(&instSandbox, "sandbox", "s", "", "Say it for this sandbox alone")
	install.MarkFlagsMutuallyExclusive("every-env", "env-repo")
	var newEvery, newEnvRepo, newNoEdit bool
	newCmd := &cobra.Command{Use: "new name", Args: cobra.ExactArgs(1), Short: "Write a skill of your own, and edit it", Long: `Write a skill of your own in unibox's configuration directory (skills/
there), named for the env or with -g for every env, and open its SKILL.md
in $VISUAL or $EDITOR.`, RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := o.repoScope(envFlag, newEvery, newEnvRepo)
		if err != nil {
			return err
		}
		dir, err := o.paths.NewSkill(args[0])
		if err != nil {
			return err
		}
		if err := o.manager.SetSkill(scope, args[0], unibox.Skill{URL: tildePath(dir)}); err != nil {
			_ = os.RemoveAll(dir)
			return err
		}
		if !newNoEdit {
			if err := o.editSkill(filepath.Join(dir, "SKILL.md")); err != nil {
				return err
			}
		}
		if err := o.success(fmt.Sprintf("wrote skill %s in %s %s", args[0], tildePath(dir), o.scopeText(scope))); err != nil {
			return err
		}
		o.syncSkillsNow(cmd, scope)
		return nil
	}}
	newCmd.Flags().BoolVarP(&newEvery, "every-env", "g", false, "Name it for every env")
	newCmd.Flags().BoolVar(&newEnvRepo, "env-repo", false, "Name it for every env of this env's repository")
	newCmd.Flags().BoolVar(&newNoEdit, "no-edit", false, "Write it without opening an editor")
	newCmd.MarkFlagsMutuallyExclusive("every-env", "env-repo")
	edit := &cobra.Command{Use: "edit name", Args: cobra.ExactArgs(1), Short: "Edit a skill: yours where it is, a repository's as a copy of yours", Long: `Open a skill's SKILL.md in $VISUAL or $EDITOR. A skill of a directory
of this machine is edited where it is; one from a repository is copied to
your own skills first and named yours for the env, as a team's skill is
the team's to change - unibox skill rm takes your copy back.`, RunE: func(cmd *cobra.Command, args []string) error {
		env, err := load(cmd)
		if err != nil {
			return err
		}
		s, ok := env.Skills[args[0]]
		if !ok {
			return fmt.Errorf("env %s has no skill %s; unibox skill ls lists them", env.Name, args[0])
		}
		if s.Dir == "" {
			return fmt.Errorf("skill %s is not on this machine: %s", s.Name, skillState(s))
		}
		scope := unibox.Scope{Env: env.Name}
		dir := s.Dir
		if !s.Local() {
			if dir, err = o.paths.CopySkill(s.Name, s.Dir); err != nil {
				return err
			}
			if err := o.manager.SetSkill(scope, s.Name, unibox.Skill{URL: tildePath(dir)}); err != nil {
				_ = os.RemoveAll(dir)
				return err
			}
			fmt.Fprintf(o.log, "copied skill %s to %s, yours for env %s from now on\n", s.Name, tildePath(dir), env.Name)
		}
		if err := o.editSkill(filepath.Join(dir, "SKILL.md")); err != nil {
			return err
		}
		o.syncSkillsNow(cmd, scope)
		return nil
	}}
	var impEvery, impEnvRepo bool
	var impInstall string
	imp := &cobra.Command{Use: "import [name...]", Short: "Take skills the agents of this machine have, or list them", Long: `List the skills the agents of this machine have - in ~/.agents/skills,
~/.claude/skills, ~/.config/opencode/skills, ~/.copilot/skills,
~/.codex/skills, ~/.cursor/skills and ~/.factory/skills, the first copy of
each - or, named, add them as yours for the env or with -g every env. A
skill taken stays where it is: a sandbox gets it as it is then whenever it
starts, so editing it on this machine reaches the sandboxes too.`, RunE: func(cmd *cobra.Command, args []string) error {
		host := unibox.HostSkills()
		if len(args) == 0 {
			if o.json {
				return o.write(map[string]any{"api_version": api.Version, "skills": host})
			}
			if len(host) == 0 {
				fmt.Fprintln(o.output, "no agent of this machine has a skill")
				return nil
			}
			w := tabwriter.NewWriter(o.output, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "SKILL\tAGENT\tDIRECTORY\tDESCRIPTION")
			for _, h := range host {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", h.Name, h.Agent, tildePath(h.Dir), oneLine(h.Description))
			}
			return w.Flush()
		}
		scope, err := o.repoScope(envFlag, impEvery, impEnvRepo)
		if err != nil {
			return err
		}
		for _, name := range args {
			i := indexOfHostSkill(host, name)
			if i < 0 {
				return fmt.Errorf("no agent of this machine has a skill %s; unibox skill import lists them", name)
			}
			skill := unibox.Skill{URL: tildePath(host[i].Dir)}
			if impInstall != "" {
				on, ok := yesOrNo(impInstall)
				if !ok {
					return fmt.Errorf("--install is yes or no")
				}
				skill.Install = &on
			}
			if err := o.manager.SetSkill(scope, name, skill); err != nil {
				return err
			}
		}
		if err := o.success(fmt.Sprintf("took skill %s %s", strings.Join(args, ", "), o.scopeText(scope))); err != nil {
			return err
		}
		o.syncSkillsNow(cmd, scope)
		return nil
	}}
	imp.Flags().BoolVarP(&impEvery, "every-env", "g", false, "Take them for every env")
	imp.Flags().BoolVar(&impEnvRepo, "env-repo", false, "Take them for every env of this env's repository")
	imp.Flags().StringVar(&impInstall, "install", "", "yes or no (default yes)")
	imp.MarkFlagsMutuallyExclusive("every-env", "env-repo")
	update := &cobra.Command{Use: "update", Args: cobra.NoArgs, Short: "Fetch the repositories the env's skills come from, and give its running sandboxes the new skills", RunE: func(cmd *cobra.Command, args []string) error {
		name, err := o.envName(envFlag)
		if err != nil {
			return err
		}
		env, err := o.manager.Config.LoadEnv(name)
		if err != nil {
			return err
		}
		var errs []error
		err = o.working("fetching the skills of env "+name, func() error {
			errs = o.manager.FetchSkills(cmd.Context(), env, true)
			return nil
		})
		if err != nil {
			return err
		}
		for _, err := range errs {
			fmt.Fprintf(o.log, "warning: %v\n", err)
		}
		if len(errs) == 0 {
			o.paths.CaughtUpSkills()
		}
		if err := o.success(fmt.Sprintf("skills of env %s are up to date", name)); err != nil {
			return err
		}
		o.syncSkillsNow(cmd, unibox.Scope{Env: name})
		return nil
	}}
	c.AddCommand(ls, addCmd, rm, install, newCmd, edit, imp, update, o.skillSourceCommand(&envFlag), o.skillMoveCommand(&envFlag))
	var sandboxFlagValue string
	c.Flags().StringVarP(&sandboxFlagValue, "sandbox", "s", "", "Sandbox whose tab the list opens on (default: UNIBOX_SANDBOX or the context's, when of the env)")
	c.RunE = func(cmd *cobra.Command, args []string) error {
		if o.json || !o.interactive {
			return o.runStep(cmd, append([]string{"skill", "ls"}, envArgs(envFlag)...)...)
		}
		name, err := o.secretEnv(envFlag, sandboxFlagValue)
		if err != nil {
			return err
		}
		env, err := o.manager.Config.LoadEnv(name)
		if err != nil {
			return err
		}
		// Your skills for every env, then a tab for each sandbox of an env.
		tabs := o.pairTabs(true)
		start := name + "/" + o.secretSandbox(env, sandboxFlagValue)
		if !slices.Contains(tabs.ids, start) {
			start = name + "/"
		}
		return o.inTabs(tabs, start, "skills", func(id string) error { return o.skillUI(cmd, id) })
	}
	return c
}

// skillSourceCommand names and forgets the person's repositories of
// skills, whose skills every env it reaches offers.
func (o *options) skillSourceCommand(envFlag *string) *cobra.Command {
	c := &cobra.Command{Use: "source", Short: "Name or forget a repository of skills of yours, offered to the envs as the team's are"}
	var src unibox.SkillSource
	var every, envRepo bool
	add := &cobra.Command{Use: "add name url|owner/repo|directory", Args: cobra.ExactArgs(2), Short: "Name a repository of skills, or a directory of them, whose skills the envs offer", Long: `Name a repository of skills of yours, whose every skill the envs offer
to install: a git address, GitHub's owner/repo, a forge's page of the
directory holding them - which says the branch and --path too - or a
directory of this machine.`, Example: "  unibox skill source add spring https://github.com/rrezartprebreza/spring-boot-skills/tree/main/skills\n  unibox skill source add mine ~/skills -g", RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := o.repoScope(*envFlag, every, envRepo)
		if err != nil {
			return err
		}
		s := src
		if p, err := unibox.ExpandPath(args[1]); err == nil && isDirectory(p) {
			s.URL = tildePath(p)
		} else {
			source := args[1]
			if repo, ref, dir, ok := unibox.TreeAddress(cmd.Context(), source); ok {
				source, s.Ref, s.Path = repo, cmp.Or(s.Ref, ref), cmp.Or(s.Path, dir)
			}
			if s.URL, err = skillAddress(source); err != nil {
				return err
			}
		}
		if err := o.manager.SetSkillSource(scope, args[0], s); err != nil {
			return err
		}
		if err := o.reloadConfig(); err != nil {
			return err
		}
		if !localSkillAddress(s.URL) {
			if err := o.fetchFor(cmd, scope); err != nil {
				return err
			}
		}
		return o.success(fmt.Sprintf("skill source %s offers its skills %s; unibox skill installs them", args[0], o.scopeText(scope)))
	}}
	add.Flags().StringVar(&src.Path, "path", "", "The directory of its skills in the repository")
	add.Flags().StringVar(&src.Ref, "ref", "", "Branch, tag or commit (default: the repository's default branch)")
	add.Flags().StringVar(&src.Description, "description", "", "What it is")
	add.Flags().BoolVarP(&every, "every-env", "g", false, "Name it for every env")
	add.Flags().BoolVar(&envRepo, "env-repo", false, "Name it for every env of this env's repository")
	add.MarkFlagsMutuallyExclusive("every-env", "env-repo")
	var rmEvery, rmEnvRepo bool
	rm := &cobra.Command{Use: "rm name", Args: cobra.ExactArgs(1), Short: "Forget a repository of skills of yours, and uninstall its skills", Long: `Forget a repository of skills of yours, and with it what you said of
its skills: those installed are uninstalled from the sandboxes, for the
env, its env repo or a sandbox alike.`, RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := o.repoScope(*envFlag, rmEvery, rmEnvRepo)
		if err != nil {
			return err
		}
		offered, installed, err := o.manager.RemoveSkillSource(scope, args[0])
		if err != nil {
			return err
		}
		if err := o.success(fmt.Sprintf("forgot skill source %s %s, with the %d skills it offered (%d installed)", args[0], o.scopeText(scope), offered, installed)); err != nil {
			return err
		}
		o.syncSkillsNow(cmd, scope)
		return nil
	}}
	rm.Flags().BoolVarP(&rmEvery, "every-env", "g", false, "Forget the one named for every env")
	rm.Flags().BoolVar(&rmEnvRepo, "env-repo", false, "Forget the one named for every env of this env's repository")
	rm.MarkFlagsMutuallyExclusive("every-env", "env-repo")
	c.AddCommand(add, rm, o.skillSourceMoveCommand(envFlag))
	return c
}

func localSkillAddress(u string) bool {
	return strings.HasPrefix(u, "/") || strings.HasPrefix(u, "~") || strings.HasPrefix(u, ".") || filepath.IsAbs(u)
}

// syncSandboxSkillsNow gives a running sandbox its skills at once.
func (o *options) syncSandboxSkillsNow(cmd *cobra.Command, sandbox string) {
	if o.manager.SBX == nil || !o.manager.SBX.Present() {
		return
	}
	if err := o.reloadConfig(); err != nil {
		return
	}
	var synced []unibox.SyncedSkills
	_ = o.working("giving sandbox "+sandbox+" its skills", func() error {
		synced = o.manager.SyncSandboxSkills(cmd.Context(), sandbox)
		return nil
	})
	for _, s := range synced {
		if s.Err != nil {
			fmt.Fprintf(o.log, "warning: %v\n", s.Err)
			continue
		}
		fmt.Fprintf(o.log, "sandbox %s has its skills now; an agent running there may need starting again to read them\n", s.Sandbox)
	}
}

func indexOfHostSkill(host []unibox.HostSkill, name string) int {
	for i, h := range host {
		if h.Name == name {
			return i
		}
	}
	return -1
}

func yesOrNo(s string) (bool, bool) {
	switch strings.ToLower(s) {
	case "yes", "on", "true":
		return true, true
	case "no", "off", "false":
		return false, true
	}
	return false, false
}

// skillAddress is a forge's address of skills as git clones it: GitHub's
// owner/repository shorthand, as sbx skills add takes it, or a git
// address.
func skillAddress(source string) (string, error) {
	if parts := strings.Split(source, "/"); len(parts) == 2 && !strings.ContainsAny(source, ":@") && parts[0] != "" && parts[1] != "" {
		source = "https://github.com/" + source
	}
	if !unibox.IsGitURL(source) {
		return "", fmt.Errorf("%s is neither a directory of this machine nor a git address; give https://host/group/skills.git, git@host:group/skills.git or GitHub's owner/repository", source)
	}
	return source, nil
}

// fetchFor fetches the skills of the envs a scope reaches, so a skill
// added is checked to be there.
func (o *options) fetchFor(cmd *cobra.Command, scope unibox.Scope) error {
	for _, name := range o.scopeEnvs(scope) {
		env, err := o.manager.Config.LoadEnv(name)
		if err != nil {
			continue
		}
		var errs []error
		if err := o.working("fetching the skills of env "+name, func() error {
			errs = o.manager.FetchSkills(cmd.Context(), env, false)
			return nil
		}); err != nil {
			return err
		}
		for _, err := range errs {
			fmt.Fprintf(o.log, "warning: %v\n", err)
		}
	}
	return nil
}

// scopeEnvs are the envs a say of the person's reaches.
func (o *options) scopeEnvs(scope unibox.Scope) []string {
	if scope.Env == "" {
		return sorted(o.manager.Config.Envs)
	}
	if !scope.EnvRepo {
		return []string{scope.Env}
	}
	key := unibox.EnvRepoKey(o.manager.Config.Envs[scope.Env])
	out := []string{}
	for _, name := range sorted(o.manager.Config.Envs) {
		if unibox.EnvRepoKey(o.manager.Config.Envs[name]) == key {
			out = append(out, name)
		}
	}
	return out
}

// syncSkillsNow gives the running sandboxes of the envs a change reaches
// their skills at once. A sandbox that could not get them gets them when
// it next starts, so nothing here fails the change.
func (o *options) syncSkillsNow(cmd *cobra.Command, scope unibox.Scope) {
	if o.manager.SBX == nil || !o.manager.SBX.Present() {
		return
	}
	if err := o.reloadConfig(); err != nil {
		return
	}
	var synced []unibox.SyncedSkills
	_ = o.working("giving the running sandboxes their skills", func() error {
		synced = o.manager.SyncSkills(cmd.Context(), o.scopeEnvs(scope))
		return nil
	})
	given := []string{}
	for _, s := range synced {
		if s.Err != nil {
			fmt.Fprintf(o.log, "warning: %v\n", s.Err)
			continue
		}
		given = append(given, s.Sandbox)
	}
	if len(given) > 0 {
		fmt.Fprintf(o.log, "sandbox %s has its skills now; an agent running there may need starting again to read them\n", strings.Join(given, ", "))
	}
}

// editSkill opens a skill's SKILL.md in the person's editor; without a
// terminal it says where the file is.
func (o *options) editSkill(file string) error {
	if !o.interactive || o.json {
		fmt.Fprintf(o.log, "edit %s\n", tildePath(file))
		return nil
	}
	editor := cmp.Or(os.Getenv("VISUAL"), os.Getenv("EDITOR"))
	var c *exec.Cmd
	switch {
	case editor == "" && runtime.GOOS == "windows":
		c = exec.Command("notepad", file)
	case editor == "":
		c = exec.Command("vi", file)
	case runtime.GOOS == "windows":
		c = exec.Command(editor, file)
	default:
		// An editor is often given with its arguments, code --wait.
		c = exec.Command("sh", "-c", editor+` "$1"`, "sh", file)
	}
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("the editor did not finish; edit %s yourself: %w", tildePath(file), err)
	}
	return nil
}

// skillWhy says who has a skill installed, or not.
func skillWhy(s unibox.EnvSkill) string {
	switch s.InstallFrom {
	case unibox.FromYoursSandbox:
		return "this sandbox"
	case unibox.FromYours:
		return "yours · env"
	case unibox.FromYoursEnvRepo:
		return "yours · env repo"
	case unibox.FromYoursAll:
		return "yours · every env"
	case unibox.FromRepo, unibox.FromEnv:
		if s.Offered {
			return "offered by " + s.Source
		}
		return "team"
	}
	if s.Offered {
		return "offered by " + s.Source
	}
	return "-"
}

// skillUI is unibox skill at a terminal, a tab's: id is "" for your
// skills of every env, else <env>/<sandbox> - the sandbox "" for an env
// with none made yet. What is installed stands above what may be: the
// skills named and offered not installed, and those of the agents of this
// machine not taken yet. Space installs or uninstalls for the tab - the
// sandbox, or every env - E for every sandbox of the env, G for every
// env.
func (o *options) skillUI(cmd *cobra.Command, id string) error {
	const hostPrefix = "host:"
	envName, sandbox, _ := strings.Cut(id, "/")
	fetched := false
	read := func() (map[string]unibox.EnvSkill, unibox.Env, error) {
		if envName == "" {
			skills, err := o.manager.Config.GlobalSkills()
			return skills, unibox.Env{}, err
		}
		env, err := o.manager.Config.LoadEnv(envName)
		if err != nil {
			return nil, env, err
		}
		// The sources are fetched once, as the list is first drawn.
		if !fetched {
			fetched = true
			if errs := o.manager.FetchSkills(cmd.Context(), env, false); len(errs) == 0 {
				if env, err = o.manager.Config.LoadEnv(envName); err != nil {
					return nil, env, err
				}
			}
		}
		if sandbox == "" {
			return env.Skills, env, nil
		}
		skills, err := o.manager.Config.SandboxSkills(env, sandbox)
		return skills, env, err
	}
	title := "your skills for every env"
	switch {
	case sandbox != "":
		title = "skills of sandbox " + sandbox
	case envName != "":
		title = "skills of env " + envName
	}
	build := func() (listModel, error) {
		if err := o.reloadConfig(); err != nil {
			return listModel{}, err
		}
		skills, env, err := read()
		if err != nil {
			return listModel{}, err
		}
		if o.skillSources {
			return o.skillSourcesList(title, envName, env, skills)
		}
		m := listModel{title: title, header: []string{"", "SKILL", "WHY", "SOURCE", "ABOUT"}, actions: []listAction{
			{key: "enter", name: "install", help: "install/uninstall", inPlace: true},
			{key: "E", name: "install-env", help: "for the env", inPlace: true},
			{key: "G", name: "install-every", help: "for every env", inPlace: true},
			{key: "a", name: "add", help: "add", any: true},
			{key: "n", name: "new", help: "write new", any: true},
			{key: "o", name: "edit", help: "edit"},
			{key: "r", name: "source", help: "add a source", any: true},
			{key: "s", name: "move", help: "move to another scope"},
			{key: "d", name: "rm", help: "remove yours", confirm: "forget skill %s?", inPlace: true},
			{key: "u", name: "update", help: "update", any: true, inPlace: true},
			{key: "S", name: "view", help: "sources", any: true, inPlace: true},
		}, upperLabel: "installed", lowerLabel: "to install from", upperEmpty: "nothing yet; enter installs a skill below"}
		if envName == "" {
			m.actions = slices.DeleteFunc(m.actions, func(a listAction) bool { return a.name == "install-env" || a.name == "install-every" })
		}
		for _, name := range skillOrder(skills) {
			s := skills[name]
			mark := portHelp.Render("•")
			if s.Install {
				mark = portOn.Render("✓")
			}
			about := strings.TrimSpace(s.Description)
			if state := skillState(s); state != "" && s.Install {
				about = portErr.Render(state) + " " + about
			}
			short, whole := skillSourceCell(env, s)
			m.rows = append(m.rows, []string{mark, name, skillWhy(s), short, oneLine(about)})
			m.long = append(m.long, about)
			m.under = append(m.under, whole)
			m.ids = append(m.ids, name)
			m.upper = append(m.upper, s.Install)
		}
		for _, h := range unibox.HostSkills() {
			if _, ok := skills[h.Name]; ok {
				continue
			}
			m.rows = append(m.rows, []string{portHelp.Render("•"), h.Name, "on host · " + h.Agent, locationCell(tildePath(h.Dir)), oneLine(h.Description)})
			m.long = append(m.long, h.Description)
			m.under = append(m.under, []string{tildePath(h.Dir)})
			m.ids = append(m.ids, hostPrefix+h.Name)
			m.upper = append(m.upper, false)
		}
		return m, nil
	}
	// The flags that say a tab's scope, and one's wider.
	scopeOf := func(wide string) []string {
		switch {
		case wide == "every" || envName == "":
			return []string{"-g"}
		case wide == "env" || sandbox == "":
			return []string{"-e", envName}
		}
		return []string{"-s", sandbox}
	}
	act := func(action, id string) (string, error) {
		host, name := strings.HasPrefix(id, hostPrefix), strings.TrimPrefix(id, hostPrefix)
		wide := map[string]string{"install-env": "env", "install-every": "every"}[action]
		switch action {
		case "view":
			o.skillSources = !o.skillSources
			return "", nil
		case "rm-source", "move-source":
			_, env, err := read()
			if err != nil {
				return "", err
			}
			sources := env.SkillSources
			if envName == "" {
				if sources, err = o.manager.Config.GlobalSkillSources(); err != nil {
					return "", err
				}
			}
			src, ok := sources[name]
			scope, yours := unibox.PortScope(envName, src.From)
			if !ok || !yours {
				return "", fmt.Errorf("skill source %s is the team's, not yours; enter on a skill of it says whether it is installed", name)
			}
			if action == "move-source" {
				return o.moveStep(cmd, "skill source", "skill source "+name, name, envName, scope)
			}
			args := []string{"skill", "source", "rm", name}
			switch {
			case scope.Env == "":
				args = append(args, "-g")
			case scope.EnvRepo:
				args = append(args, "--env-repo", "-e", envName)
			default:
				args = append(args, "-e", envName)
			}
			return o.quietStep(cmd, args...)
		case "install", "install-env", "install-every":
			if host {
				// Taken for the tab's env or every env; a sandbox alone
				// gets it installed over its env not having it.
				scope := scopeOf(wide)
				if scope[0] == "-s" {
					if _, err := o.quietStep(cmd, "skill", "import", name, "-e", envName, "--install", "no"); err != nil {
						return "", err
					}
					return o.quietStep(cmd, "skill", "install", name, "yes", "-s", sandbox)
				}
				return o.quietStep(cmd, append([]string{"skill", "import", name}, scope...)...)
			}
			skills, _, err := read()
			if err != nil {
				return "", err
			}
			return o.quietStep(cmd, append([]string{"skill", "install", name, yesNoText(!skills[name].Install)}, scopeOf(wide)...)...)
		case "edit":
			if host {
				return "", fmt.Errorf("install skill %s first, then edit it", name)
			}
			if envName == "" {
				return "", fmt.Errorf("edit it on an env's tab, where it is read")
			}
			return "", o.runStep(cmd, "skill", "edit", name, "-e", envName)
		case "rm":
			if host {
				return "", fmt.Errorf("skill %s is an agent's of this machine, not unibox's", name)
			}
			skills, _, err := read()
			if err != nil {
				return "", err
			}
			args := []string{"skill", "rm", name}
			switch skills[name].From {
			case unibox.FromYoursAll:
				args = append(args, "--every-env")
			case unibox.FromYoursEnvRepo:
				args = append(args, "--env-repo", "-e", envName)
			case unibox.FromYours:
				args = append(args, "-e", envName)
			case unibox.FromYoursSandbox:
				return o.quietStep(cmd, "skill", "install", name, "-", "-s", sandbox)
			default:
				return "", fmt.Errorf("skill %s is the team's; enter uninstalls it for you", name)
			}
			return o.quietStep(cmd, args...)
		case "update":
			if envName == "" {
				return "", fmt.Errorf("update on an env's tab, whose repositories of skills are fetched")
			}
			return o.quietStep(cmd, "skill", "update", "-e", envName)
		case "new":
			name, err := o.askText("Skill name", "Lower case letters, digits and dashes; the agent's /command", "", unibox.ValidName)
			if err != nil {
				return "", err
			}
			scope, err := o.askSkillScope(envName)
			if err != nil {
				return "", err
			}
			return "", o.runStep(cmd, append([]string{"skill", "new", name}, scope...)...)
		case "move":
			if host {
				return "", fmt.Errorf("install skill %s first, then move it", name)
			}
			skills, _, err := read()
			if err != nil {
				return "", err
			}
			s := skills[name]
			from := s.From
			if !unibox.IsYours(from) {
				from = s.InstallFrom
			}
			scope, ok := unibox.PortScope(envName, from)
			if !ok || envName == "" && from != unibox.FromYoursAll {
				return "", fmt.Errorf("skill %s is the team's, or a sandbox's say alone; only yours move", name)
			}
			return o.moveStep(cmd, "skill", "skill "+name, name, envName, scope)
		case "add", "source":
			what := "Where the skill is"
			if action == "source" {
				what = "Where the skills are"
			}
			source, err := o.askText(what, "A git address, a forge's page of the directory, GitHub's owner/repository, or a directory of this machine", "", func(s string) error {
				if p, err := unibox.ExpandPath(s); err == nil && isDirectory(p) {
					return nil
				}
				if unibox.IsTreeAddress(s) {
					return nil
				}
				_, err := skillAddress(s)
				return err
			})
			if err != nil {
				return "", err
			}
			args := []string{"skill", "add", source}
			if action == "source" {
				name, err := o.askText("Name of the source", "How the skills it offers say where they come from", repoNameOf(source), unibox.ValidName)
				if err != nil {
					return "", err
				}
				args = []string{"skill", "source", "add", name, source}
			}
			// A forge's page of the directory says the branch and the path.
			if p, err := unibox.ExpandPath(source); !unibox.IsTreeAddress(source) && (err != nil || !isDirectory(p)) {
				dir, err := o.askText("Its directory in the repository", "Empty for the whole repository, or the one of its name", "", nil)
				if err != nil {
					return "", err
				}
				if dir != "" {
					args = append(args, "--path", dir)
				}
				ref, err := o.askText("Branch, tag or commit", "Empty for the repository's default branch", "", nil)
				if err != nil {
					return "", err
				}
				if ref != "" {
					args = append(args, "--ref", ref)
				}
			}
			scope, err := o.askSkillScope(envName)
			if err != nil {
				return "", err
			}
			return o.quietStep(cmd, append(args, scope...)...)
		}
		return "", nil
	}
	return o.actList(cmd, build, act)
}

func yesNoText(on bool) string { return map[bool]string{true: "yes", false: "no"}[on] }

// askSkillScope asks for which envs a skill of the person's is, as the
// flags of a skill command say it.
func (o *options) askSkillScope(envName string) ([]string, error) {
	if envName == "" {
		return []string{"--every-env"}, nil
	}
	scopes := []pick{{"env", "env " + envName}}
	if ec := o.manager.Config.Envs[envName]; unibox.EnvRepoKey(ec) != "" {
		scopes = append(scopes, pick{"env-repo", "every env of " + envRepoText(ec)})
	}
	scope, err := o.askPick("For which envs", "", append(scopes, pick{"every", "every env"}), "env")
	if err != nil {
		return nil, err
	}
	switch scope {
	case "every":
		return []string{"--every-env"}, nil
	case "env-repo":
		return []string{"--env-repo", "-e", envName}, nil
	}
	return []string{"-e", envName}, nil
}

// skillSourcesList is unibox skill's list of the sources of skills a tab
// reaches: whose each is, how many skills it offers and how many of those
// the tab installs.
func (o *options) skillSourcesList(title, envName string, env unibox.Env, skills map[string]unibox.EnvSkill) (listModel, error) {
	sources := env.SkillSources
	if envName == "" {
		var err error
		if sources, err = o.manager.Config.GlobalSkillSources(); err != nil {
			return listModel{}, err
		}
	}
	m := listModel{title: strings.Replace(title, "skills", "sources of skills", 1), header: []string{"SOURCE", "WHOSE", "SKILLS", "INSTALLED", "WHERE"}, actions: []listAction{
		{key: "r", name: "source", help: "add", any: true},
		{key: "s", name: "move-source", help: "move to another scope"},
		{key: "d", name: "rm-source", help: "remove yours", confirm: "forget %s and uninstall its skills?", confirmName: func(id string) string { return "skill source " + id }, inPlace: true},
		{key: "u", name: "update", help: "update", any: true, inPlace: true},
		{key: "S", name: "view", help: "skills", any: true, inPlace: true},
	}}
	for _, name := range sortedKeys(sources) {
		src := sources[name]
		total, on := 0, 0
		for _, s := range skills {
			if s.Source == name {
				total++
				if s.Install {
					on++
				}
			}
		}
		where := src.URL
		if src.Path != "" {
			where += " · " + src.Path
		}
		if src.Ref != "" {
			where += " @" + src.Ref
		}
		m.rows = append(m.rows, []string{name, skillWhy(unibox.EnvSkill{InstallFrom: src.From}), strconv.Itoa(total), strconv.Itoa(on), tildePath(where)})
		m.ids = append(m.ids, name)
	}
	return m, nil
}

// skillSourceCell is where a skill comes from as unibox skill's SOURCE
// column shows it - a forge's repository by its path there, a directory
// cut to the column - and whole, all of it, as the row expanded shows it:
// the repository's address, then the skill's directory in it and its ref.
func skillSourceCell(env unibox.Env, s unibox.EnvSkill) (short string, whole []string) {
	if s.URL == "" {
		return "-", nil
	}
	if s.Local() {
		where := skillSource(env, s)
		return locationCell(where), []string{where}
	}
	short = s.URL
	if u, err := url.Parse(s.URL); err == nil && u.Host != "" {
		short = strings.Trim(u.Path, "/")
	} else if _, after, ok := strings.Cut(s.URL, ":"); ok {
		short = after
	}
	short = strings.TrimSuffix(short, ".git")
	whole = []string{s.URL}
	if in := strings.TrimSpace(strings.Trim(s.Path, "/") + map[bool]string{true: " @ " + s.Ref, false: ""}[s.Ref != ""]); in != "" {
		whole = append(whole, in)
	}
	return locationCell(short), whole
}
