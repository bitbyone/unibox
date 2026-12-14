package cli

import (
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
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
	ls := &cobra.Command{Use: "ls", Args: cobra.NoArgs, Short: "List an env's skills, whether each is installed and where it comes from", RunE: func(cmd *cobra.Command, args []string) error {
		env, err := load(cmd)
		if err != nil {
			return err
		}
		skills := []unibox.EnvSkill{}
		for _, name := range skillOrder(env.Skills) {
			skills = append(skills, env.Skills[name])
		}
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "env": env.Name, "skills": skills})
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
	var add unibox.Skill
	var addInstall string
	var addEvery, addEnvRepo bool
	addCmd := &cobra.Command{Use: "add [name] url|directory", Args: cobra.RangeArgs(1, 2), Short: "Add a skill of yours, from a forge's repository or a directory of this machine", Long: `Add a skill of yours for the env, or with -g for every env: from a git
repository - --path names its directory there, else the one of its name is
looked for - or a directory of this machine with a SKILL.md, read as it is
whenever a sandbox starts. Without a name it is named after the directory.
A skill of the team's named again is yours from then on, where you say.`, Example: "  unibox skill add https://github.com/anthropics/skills --path skills/pdf\n  unibox skill add ~/notes/skills/review -g\n  unibox skill add frontend-design anthropics/skills --ref main", RunE: func(cmd *cobra.Command, args []string) error {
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
	install := &cobra.Command{Use: "install name yes|no|-", Args: cobra.ExactArgs(2), Short: "Say whether the env's sandboxes get a skill, for you", RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := o.repoScope(envFlag, instEvery, instEnvRepo)
		if err != nil {
			return err
		}
		var on *bool
		if args[1] != "-" {
			v, ok := yesOrNo(args[1])
			if !ok {
				return fmt.Errorf("say yes, no, or - to take your say back, not %s", args[1])
			}
			on = &v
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
		said := "as the layers beneath say"
		if on != nil {
			said = map[bool]string{true: "installed", false: "not installed"}[*on]
		}
		if err := o.success(fmt.Sprintf("skill %s is %s %s", args[0], said, o.scopeText(scope))); err != nil {
			return err
		}
		o.syncSkillsNow(cmd, scope)
		return nil
	}}
	install.Flags().BoolVarP(&instEvery, "every-env", "g", false, "Say it for every env")
	install.Flags().BoolVar(&instEnvRepo, "env-repo", false, "Say it for every env of this env's repository")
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
			if err := o.manager.SetSkill(scope, name, unibox.Skill{URL: tildePath(host[i].Dir)}); err != nil {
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
	c.AddCommand(ls, addCmd, rm, install, newCmd, edit, imp, update)
	c.RunE = func(cmd *cobra.Command, args []string) error {
		if o.json || !o.interactive {
			return o.runStep(cmd, append([]string{"skill", "ls"}, envArgs(envFlag)...)...)
		}
		name, err := o.envName(envFlag)
		if err != nil {
			return err
		}
		return o.skillUI(cmd, name)
	}
	return c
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

// skillUI is unibox skill at a terminal: an env's skills and those of the
// agents of this machine not taken yet, to switch, add, write, edit,
// take, remove or update.
func (o *options) skillUI(cmd *cobra.Command, envName string) error {
	const hostPrefix = "host:"
	fetched := false
	build := func() (listModel, error) {
		if err := o.reloadConfig(); err != nil {
			return listModel{}, err
		}
		env, err := o.manager.Config.LoadEnv(envName)
		if err != nil {
			return listModel{}, err
		}
		// The team's sources are fetched once, as the list is first drawn.
		if !fetched {
			fetched = true
			if errs := o.manager.FetchSkills(cmd.Context(), env, false); len(errs) == 0 {
				if env, err = o.manager.Config.LoadEnv(envName); err != nil {
					return listModel{}, err
				}
			}
		}
		m := listModel{title: "skills of env " + envName, header: []string{"SKILL", "INSTALL", "FROM", "SOURCE", "ABOUT"}, actions: []listAction{
			{key: " ", name: "install", help: "install yes/no"},
			{key: "a", name: "add", help: "add", any: true},
			{key: "n", name: "new", help: "write new", any: true},
			{key: "o", name: "edit", help: "edit"},
			{key: "i", name: "import", help: "take from host"},
			{key: "d", name: "rm", help: "remove yours", confirm: "forget skill %s?"},
			{key: "u", name: "update", help: "update", any: true},
		}, ownLeave: true}
		for _, name := range skillOrder(env.Skills) {
			s := env.Skills[name]
			inst := skillInstallText(s)
			if s.Install {
				inst = portOn.Render(inst)
			} else {
				inst = portOff.Render(inst)
			}
			about := strings.TrimSpace(s.Description)
			if state := skillState(s); state != "" {
				about = portErr.Render(state) + " " + about
			}
			m.rows = append(m.rows, []string{name, inst, skillFrom(s), skillSource(env, s), oneLine(about)})
			m.long = append(m.long, about)
			m.ids = append(m.ids, name)
		}
		for _, h := range unibox.HostSkills() {
			if _, ok := env.Skills[h.Name]; ok {
				continue
			}
			m.rows = append(m.rows, []string{h.Name, portOff.Render("-"), "on host · " + h.Agent, tildePath(h.Dir), oneLine(h.Description)})
			m.long = append(m.long, h.Description)
			m.ids = append(m.ids, hostPrefix+h.Name)
		}
		return m, nil
	}
	act := func(action, id string) (string, error) {
		host, name := strings.HasPrefix(id, hostPrefix), strings.TrimPrefix(id, hostPrefix)
		switch action {
		case "install", "import":
			if host {
				return o.quietStep(cmd, "skill", "import", name, "-e", envName)
			}
			if action == "import" {
				return "skill " + name + " is the env's already", nil
			}
			env, err := o.manager.Config.LoadEnv(envName)
			if err != nil {
				return "", err
			}
			return o.quietStep(cmd, "skill", "install", name, yesNoText(!env.Skills[name].Install), "-e", envName)
		case "edit":
			if host {
				return "", fmt.Errorf("take skill %s with i first, then edit it", name)
			}
			return "", o.runStep(cmd, "skill", "edit", name, "-e", envName)
		case "rm":
			if host {
				return "", fmt.Errorf("skill %s is an agent's of this machine, not unibox's", name)
			}
			env, err := o.manager.Config.LoadEnv(envName)
			if err != nil {
				return "", err
			}
			args := []string{"skill", "rm", name, "-e", envName}
			switch env.Skills[name].From {
			case unibox.FromYoursAll:
				args = []string{"skill", "rm", name, "--every-env"}
			case unibox.FromYoursEnvRepo:
				args = append(args, "--env-repo")
			}
			return o.quietStep(cmd, args...)
		case "update":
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
		case "add":
			source, err := o.askText("Where the skill is", "A git address or GitHub's owner/repository, or a directory of this machine with a SKILL.md", "", func(s string) error {
				if p, err := unibox.ExpandPath(s); err == nil && isDirectory(p) {
					return nil
				}
				_, err := skillAddress(s)
				return err
			})
			if err != nil {
				return "", err
			}
			args := []string{"skill", "add", source}
			if p, err := unibox.ExpandPath(source); err != nil || !isDirectory(p) {
				dir, err := o.askText("Its directory in the repository", "Empty to find the one of its name", "", nil)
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
	return o.actList(cmd, build, act, func() error {
		env, err := o.manager.Config.LoadEnv(envName)
		if err != nil {
			return err
		}
		fmt.Fprintln(o.output, skillSummary(envName, env.Skills))
		return nil
	})
}

func yesNoText(on bool) string { return map[bool]string{true: "yes", false: "no"}[on] }

// askSkillScope asks for which envs a skill of the person's is, as the
// flags of a skill command say it.
func (o *options) askSkillScope(envName string) ([]string, error) {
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

// skillSummary says how many skills an env has, how many installed, and
// how many are yours.
func skillSummary(env string, skills map[string]unibox.EnvSkill) string {
	if len(skills) == 0 {
		return "env " + env + " has no skills; unibox skill add adds one"
	}
	installed, yours := 0, 0
	for _, s := range skills {
		if s.Install {
			installed++
		}
		if unibox.IsYours(s.From) {
			yours++
		}
	}
	noun := "skills"
	if len(skills) == 1 {
		noun = "skill"
	}
	parts := []string{fmt.Sprintf("%d %s in env %s", len(skills), noun, env), fmt.Sprintf("%d installed", installed)}
	if yours > 0 {
		parts = append(parts, fmt.Sprintf("%d yours", yours))
	}
	return strings.Join(parts, " · ") + " - unibox skill ls lists them"
}
