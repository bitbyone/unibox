package cli

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
)

// The repositories an env's tasks may be given by name: the team's, under
// repos: in its unibox.yaml files, and the person's in config.yaml, for
// every env or one. A task takes those that say always, cloned beside what
// it mounts; unibox task new offers the rest, those that say on picked.

// repoFrom says where an indexed repository, a port, or a default comes
// from, as a person reads it.
func repoFrom(from string) string {
	return map[string]string{unibox.FromRepo: "the repository's", unibox.FromEnv: "the env's", unibox.FromYoursAll: "yours, every env", unibox.FromYoursEnvRepo: "yours, this env repo", unibox.FromYours: "yours"}[from]
}

// repoCheckoutText says, after a forge's address, where the person's checkout of
// it is, which a task mounts.
func repoCheckoutText(r unibox.IndexedRepo) string {
	if r.Checkout == "" || r.LocalPath() == "" {
		return ""
	}
	return " · mounted from " + r.Checkout
}

// repoCheckoutOf is a repository's checkout on the host, where it has one,
// and the forge address it is cloned from: the index's, or for one the
// index names by its path, the checkout's origin.
func repoCheckoutOf(ctx context.Context, r unibox.IndexedRepo) (dir, forge string) {
	dir = r.LocalPath()
	if dir == "" || !isDirectory(dir) {
		return "", r.URL
	}
	if r.Checkout != "" {
		return dir, r.URL
	}
	if _, origin, _, err := unibox.HostCheckout(ctx, dir); err == nil {
		forge = origin
	}
	return dir, forge
}

// repoRole says whether a task works in a repository or reads it.
func repoRole(r unibox.IndexedRepo) string {
	if r.IsContext() {
		return "context"
	}
	return "work"
}

// repoDefaultText is a repository's default, marked when it is the
// person's say over the team's.
func repoDefaultText(r unibox.IndexedRepo) string {
	if unibox.IsYours(r.DefaultFrom) && r.From != r.DefaultFrom {
		return r.Default + " (yours)"
	}
	return r.Default
}

func (o *options) repoCommand() *cobra.Command {
	var envFlag string
	c := &cobra.Command{Use: "repo", Args: cobra.NoArgs, Short: "The repositories an env's tasks are given by name", Long: `The repositories an env's tasks may be given by name, each a forge
address with the branch a task works on and a default: always, every new
task of the env takes it, cloned beside what it mounts - architecture
decisions, a business specification; on, picked to begin with in unibox
task new; off, there to be picked. The team names them under repos: in its
unibox.yaml files, you in config.yaml, for every env, for every env of
one env repository (--env-repo) or for one, over the team's.

unibox task new picks from them, and run, prepare and --repo take a name
for its address. Alone at a terminal, unibox repo lists them to filter
with /, add one, switch its default with space, remove yours, or start a
task with one.`, Example: "  unibox repo ls\n  unibox repo add adrs https://gitlab.example.com/arch/adrs.git --ref main --default always\n  unibox repo default spec on\n  unibox task new adrs payments"}
	c.PersistentFlags().StringVarP(&envFlag, "env", "e", "", "Env (default: UNIBOX_ENV, the context's, or the only one)")
	load := func() (unibox.Env, error) {
		name, err := o.envName(envFlag)
		if err != nil {
			return unibox.Env{}, err
		}
		return o.manager.Config.LoadEnv(name)
	}
	ls := &cobra.Command{Use: "ls", Args: cobra.NoArgs, Short: "List an env's repositories, their branch, default and where each comes from", RunE: func(cmd *cobra.Command, args []string) error {
		env, err := load()
		if err != nil {
			return err
		}
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "env": env.Name, "repos": env.Repos})
		}
		if len(env.Repos) == 0 {
			fmt.Fprintf(o.output, "env %s names no repositories; unibox repo add adds one, or the team's unibox.yaml under repos:\n", env.Name)
			return nil
		}
		w := tabwriter.NewWriter(o.output, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "REPO\tROLE\tREF\tDEFAULT\tFROM\tURL\tDESCRIPTION")
		for _, name := range sorted(env.Repos) {
			r := env.Repos[name]
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", name, repoRole(r), cmp.Or(r.Ref, "-"), repoDefaultText(r), repoFrom(r.From), r.URL+repoCheckoutText(r), oneLine(r.Description))
		}
		return w.Flush()
	}}
	var add unibox.IndexedRepo
	var everyEnv, addEnvRepo bool
	var contextFlag string
	addCmd := &cobra.Command{Use: "add [name] url|directory", Args: cobra.RangeArgs(1, 2), Short: "Name a repository of yours, a forge's to clone or a directory to mount, for the env or every env", Long: `Name a repository of yours for the env, or with -g for every env: a
forge's address a task clones, or a directory of this machine a task
mounts - unibox repo add . names the checkout you are in. Without a name
it is named after the checkout's directory or the address; a directory is
kept as its checkout's top, under ~ where it is, so it is the same from
wherever a task is started.`, Example: "  unibox repo add .\n  unibox repo add -g ~/code/notes\n  unibox repo add adrs https://gitlab.example.com/arch/adrs.git --ref main --default always", RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := o.repoScope(envFlag, everyEnv, addEnvRepo)
		if err != nil {
			return err
		}
		if add.Default != "" {
			d, ok := unibox.RepoDefaultOf(add.Default)
			if !ok {
				return fmt.Errorf("--default is always, on or off")
			}
			add.Default = d
		}
		if contextFlag != "" {
			on, err := strconv.ParseBool(contextFlag)
			if err != nil {
				return fmt.Errorf("--context is true or false")
			}
			add.Context = &on
		}
		name, source := "", args[0]
		if len(args) == 2 {
			name, source = args[0], args[1]
		}
		if add.URL, err = o.repoSource(cmd, source); err != nil {
			return err
		}
		// A checkout of a repository named by its forge's address is that
		// one's, which a task mounts from now on rather than cloning:
		// added unnamed with nothing more said of it, it is recorded as
		// the checkout rather than named a second time.
		if name == "" && add == (unibox.IndexedRepo{URL: add.URL}) {
			if p := add.LocalPath(); p != "" {
				if n, ok := o.manager.CheckoutOf(cmd.Context(), scope, p); ok {
					merged, err := o.manager.RecordCheckout(scope, n, add.URL)
					if err != nil {
						return err
					}
					return o.repoCheckout(scope, n, add.URL, merged)
				}
			}
		}
		// A repository the layer names already - by this address, or for
		// one env as a checkout of it - added again unnamed is that one, so
		// a tool adding what it works with adds nothing twice; a name an env
		// the layer reaches has for another address is never taken over,
		// the groups over it telling it apart (NameFor).
		if name == "" {
			n, known, err := o.manager.NameFor(cmd.Context(), scope, add.URL, repoNamesOf(add.URL))
			if err != nil {
				return err
			}
			if known {
				at := o.manager.Config.ScopeRepoURL(scope, n)
				if add.Ref == "" && add.Default == "" && add.Context == nil && add.Description == "" {
					return o.repoAdded(scope, n, cmp.Or(at, add.URL), true)
				}
				// Said more of, it is that one changed, at its own address.
				add.URL = cmp.Or(at, add.URL)
			}
			name = n
		}
		name = cmp.Or(name, repoNameOf(add.URL))
		if err := o.manager.SetRepo(scope, name, add); err != nil {
			return err
		}
		return o.repoAdded(scope, name, add.URL, false)
	}}
	addCmd.Flags().StringVar(&add.Ref, "ref", "", "Branch a task works on (default: the forge's default branch)")
	addCmd.Flags().StringVar(&add.Default, "default", "", "always, on or off (default off)")
	addCmd.Flags().StringVar(&add.Description, "description", "", "What it is, shown where it is picked")
	addCmd.Flags().StringVar(&contextFlag, "context", "", "true for one a task reads and keeps on its ref (default: true when always)")
	addCmd.Flags().BoolVarP(&everyEnv, "every-env", "g", false, "Name it for every env rather than this one")
	addCmd.Flags().BoolVar(&addEnvRepo, "env-repo", false, "Name it for every env of this env's repository")
	addCmd.MarkFlagsMutuallyExclusive("every-env", "env-repo")
	var rmEvery, rmEnvRepo bool
	rm := &cobra.Command{Use: "rm name", Args: cobra.ExactArgs(1), Short: "Forget a repository of yours", RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := o.repoScope(envFlag, rmEvery, rmEnvRepo)
		if err != nil {
			return err
		}
		if err := o.manager.RemoveRepo(scope, args[0]); err != nil {
			return err
		}
		return o.success(fmt.Sprintf("forgot repository %s %s", args[0], o.scopeText(scope)))
	}}
	rm.Flags().BoolVarP(&rmEvery, "every-env", "g", false, "Forget the one named for every env")
	rm.Flags().BoolVar(&rmEnvRepo, "env-repo", false, "Forget the one named for every env of this env's repository")
	rm.MarkFlagsMutuallyExclusive("every-env", "env-repo")
	var defEnvRepo, defEvery bool
	def := &cobra.Command{Use: "default name always|on|off|-", Args: cobra.ExactArgs(2), Short: "Say whether a new task takes a repository, has it picked, or neither, for you", RunE: func(cmd *cobra.Command, args []string) error {
		d := ""
		if args[1] != "-" {
			var ok bool
			if d, ok = unibox.RepoDefaultOf(args[1]); !ok {
				return fmt.Errorf("say always, on, off, or - to take your say back, not %s", args[1])
			}
		}
		if defEvery {
			if envFlag != "" {
				return fmt.Errorf("-e and --every-env do not mix; give one")
			}
			if err := o.manager.SetRepoDefault(unibox.Scope{}, args[0], d); err != nil {
				return err
			}
			return o.success(fmt.Sprintf("repository %s is %s for every env", args[0], cmp.Or(d, "off")))
		}
		name, err := o.envName(envFlag)
		if err != nil {
			return err
		}
		if err := o.manager.SetRepoDefault(unibox.Scope{Env: name, EnvRepo: defEnvRepo}, args[0], d); err != nil {
			return err
		}
		env, err := o.manager.Config.LoadEnv(name)
		if err != nil {
			return err
		}
		r := env.Repos[args[0]]
		return o.success(fmt.Sprintf("repository %s of env %s is %s, %s", args[0], name, r.Default, cmp.Or(repoFrom(r.DefaultFrom), "as nothing says otherwise")))
	}}
	def.Flags().BoolVar(&defEnvRepo, "env-repo", false, "Say it for every env of the env's repository")
	def.Flags().BoolVarP(&defEvery, "every-env", "g", false, "Say it of a repository of yours for every env")
	def.MarkFlagsMutuallyExclusive("every-env", "env-repo")
	var describeAI bool
	describe := &cobra.Command{Use: "describe name|directory|url text|-|--ai", Args: func(cmd *cobra.Command, args []string) error {
		if describeAI {
			return cobra.ExactArgs(1)(cmd, args)
		}
		return cobra.ExactArgs(2)(cmd, args)
	}, Short: "Say in short what a repository is, after the team's, for you", Long: `Say in short what a repository is, and what you call it where that
differs from its name - "the ng frontend" of fe-my2n. It is shown where
the repository is picked, and unibox do's agent is told it, so it finds
the repository by what you call it.

The repository is its name, a checkout of this machine or a forge
address, found in every env - in the env -e says alone, where given - and
the description is written where it is named: where you name it, for
every env, an env repository's envs or one env, and for one the team
names alone, for its env repository's envs. Yours comes after the team's
description, which stays as it is, and replaces yours alone; - takes
yours back.

--ai has unibox do's agent write it: the repository is read in an env's
sandbox - -e's, the context's, or the first that has it - in a task of
its own removed after, from its README and agent instructions to its
code where those leave it unclear: the project, not its technology,
adding to the team's description rather than repeating it. It is written
at once, asking nothing, and printed (--json for tools).`, RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		var first []string
		if envFlag == "" {
			if current, err := o.envName(""); err == nil {
				first = []string{current}
			}
		}
		places, err := o.manager.LocateRepo(ctx, args[0], envFlag, first...)
		if err != nil {
			return err
		}
		text := ""
		if describeAI {
			at := places[0]
			err := o.spinning(func(progress func(string)) (err error) {
				was := o.manager.Progress
				o.manager.Progress = progress
				defer func() { o.manager.Progress = was }()
				text, err = o.manager.DescribeRepo(ctx, at.Env, at.Name, func(what string) { progress("describing " + at.Name + " · " + what) })
				return err
			})
			if err != nil {
				return err
			}
		} else if args[1] != "-" {
			text = args[1]
		}
		written := []string{}
		for _, p := range places {
			if err := o.manager.SetRepoDescription(p.Scope, p.Name, text); err != nil {
				return err
			}
			written = append(written, o.scopeText(p.Scope))
		}
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "ok": true, "repo": places[0].Name, "description": text, "written": written})
		}
		if describeAI {
			fmt.Fprintln(o.output, text)
			return nil
		}
		if text == "" {
			return o.success(fmt.Sprintf("repository %s has no description of yours %s", places[0].Name, strings.Join(written, ", ")))
		}
		return o.success(fmt.Sprintf("repository %s is described %s", places[0].Name, strings.Join(written, ", ")))
	}}
	describe.Flags().BoolVar(&describeAI, "ai", false, "Have unibox do's agent read the repository and write it, asking nothing")
	c.AddCommand(ls, addCmd, rm, def, describe, o.repoRecentCommand(&envFlag))
	c.RunE = func(cmd *cobra.Command, args []string) error {
		if o.json || !o.interactive {
			return o.runStep(cmd, append([]string{"repo", "ls"}, envArgs(envFlag)...)...)
		}
		name, err := o.envName(envFlag)
		if err != nil {
			return err
		}
		return o.inTabs(o.envTabs(true), name, "repositories", func(id string) error { return o.repoUI(cmd, id) })
	}
	return c
}

// repoRecentCommand lists the repositories tasks have held beyond the
// index, which task new and adding to a task offer, and forgets them.
func (o *options) repoRecentCommand(envFlag *string) *cobra.Command {
	var all bool
	// The env is the one asked for, or every env with --all.
	envOf := func() (string, error) {
		if all {
			if *envFlag != "" {
				return "", fmt.Errorf("-e and --all do not mix; give one")
			}
			return "", nil
		}
		return o.envName(*envFlag)
	}
	c := &cobra.Command{Use: "recent", Args: cobra.NoArgs, Short: "List the repositories your tasks in an env's sandboxes have held, newest first", Long: `List the repositories your tasks in sandboxes of an env have held - a
checkout mounted or cloned, or a forge's address - the newest first, also
after the task is gone. unibox task new and adding to a task offer them
beside the env's index: / searches them, r lists them, a adds one to the
index and d forgets it. Those of another env are not offered, as its
sandboxes may reach neither the forge nor the secrets they need.`, Example: "  unibox repo recent\n  unibox repo recent --all\n  unibox repo recent rm ~/code/old-prototype", RunE: func(cmd *cobra.Command, args []string) error {
		env, err := envOf()
		if err != nil {
			return err
		}
		recent, err := o.paths.RecentRepos(env)
		if err != nil {
			return err
		}
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "env": env, "recent": recent})
		}
		if len(recent) == 0 {
			fmt.Fprintln(o.output, "no task has held a repository yet")
			return nil
		}
		w := tabwriter.NewWriter(o.output, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ENV\tUSED\tSOURCE\tURL")
		for _, r := range recent {
			used := "-"
			if !r.Used.IsZero() {
				used = r.Used.Local().Format("2006-01-02 15:04")
			}
			source, url := "-", cmp.Or(r.URL, "-")
			if r.Path != "" {
				source = tildePath(r.Path)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", r.Env, used, source, url)
		}
		return w.Flush()
	}}
	c.Flags().BoolVar(&all, "all", false, "List those of every env")
	rm := &cobra.Command{Use: "rm path|url...", Args: cobra.MinimumNArgs(1), Short: "Forget recent repositories, by their path or address", RunE: func(cmd *cobra.Command, args []string) error {
		env, err := envOf()
		if err != nil {
			return err
		}
		for _, a := range args {
			source := a
			if p, err := unibox.ExpandPath(a); err == nil && isDirectory(p) {
				if abs, err := filepath.Abs(p); err == nil {
					source = abs
				}
			}
			if err := o.paths.ForgetRecent(env, source); err != nil {
				return err
			}
		}
		return o.success(fmt.Sprintf("forgot %s", strings.Join(args, ", ")))
	}}
	rm.Flags().BoolVar(&all, "all", false, "Forget them for every env")
	c.AddCommand(rm)
	return c
}

// repoSource is how a repository named to repo add is kept: a directory of
// this machine as its checkout's top, under ~ where it is, as . or a path
// relative to where unibox runs means nothing to a task started elsewhere;
// anything else as a forge's address.
func (o *options) repoSource(cmd *cobra.Command, source string) (string, error) {
	if p, err := unibox.ExpandPath(source); err == nil && isDirectory(p) {
		top, _, _, err := unibox.HostCheckout(cmd.Context(), p)
		if err != nil {
			return "", err
		}
		return tildePath(top), nil
	}
	if strings.HasPrefix(source, ".") || strings.HasPrefix(source, "/") || strings.HasPrefix(source, "~") {
		return "", fmt.Errorf("%s is no directory of this machine; name a checkout of yours, or a forge's address", source)
	}
	if _, err := unibox.CloneURL(source); err != nil {
		return "", fmt.Errorf("%s is neither a directory of this machine nor a forge's address: %w", source, err)
	}
	return source, nil
}

// repoScope is where a repository of the person's is named: for every
// env, for every env of the env's repository, or for the env.
func (o *options) repoScope(envFlag string, every, envRepo bool) (unibox.Scope, error) {
	if every {
		if envFlag != "" {
			return unibox.Scope{}, fmt.Errorf("-e and --every-env do not mix; give one")
		}
		return unibox.Scope{}, nil
	}
	env, err := o.envName(envFlag)
	return unibox.Scope{Env: env, EnvRepo: envRepo}, err
}

func (o *options) scopeText(s unibox.Scope) string {
	switch {
	case s.Env == "":
		return "for every env"
	case s.EnvRepo:
		return "for every env of " + envRepoText(o.manager.Config.Envs[s.Env])
	}
	return "for env " + s.Env
}

// repoUI is unibox repo at a terminal: an env's repositories, to filter,
// add, switch, remove or start a task with.
func (o *options) repoUI(cmd *cobra.Command, envName string) error {
	// "" is your repositories for every env, as the Global tab shows them.
	load := func() (unibox.Env, error) {
		if envName != "" {
			return o.manager.Config.LoadEnv(envName)
		}
		env := o.manager.Config.EveryEnvRepos()
		repos := map[string]unibox.IndexedRepo{}
		for name, r := range env.Repos {
			r.From, r.DefaultFrom = unibox.FromYoursAll, unibox.FromYoursAll
			r.Default = cmp.Or(r.Default, unibox.RepoOff)
			r.YourDescription = r.Description
			repos[name] = r
		}
		env.Repos = repos
		return env, nil
	}
	scope := []string{"-e", envName}
	title := "repositories of env " + envName
	if envName == "" {
		scope, title = []string{"--every-env"}, "your repositories for every env"
	}
	build := func() (listModel, error) {
		if err := o.reloadConfig(); err != nil {
			return listModel{}, err
		}
		env, err := load()
		if err != nil {
			return listModel{}, err
		}
		m := listModel{title: title, header: []string{"REPO", "LOCATION", "ROLE", "REF", "DEFAULT", "FROM", "ABOUT"}, actions: []listAction{
			{key: "n", name: "new", help: "new task with it"},
			{key: " ", name: "default", help: "off/on/always"},
			{key: "a", name: "add", help: "add", any: true},
			{key: "d", name: "rm", help: "remove yours", confirm: "forget repository %s?"},
			{key: "w", name: "describe", help: "describe"},
			{key: "i", name: "describe-ai", help: "describe by AI"},
		}, ownLeave: true, underCol: 1}
		if envName == "" {
			m.actions = slices.DeleteFunc(m.actions, func(a listAction) bool { return a.name == "new" })
		}
		for _, name := range repoOrder(env.Repos, envName != "") {
			r := env.Repos[name]
			def := repoDefaultText(r)
			switch r.Default {
			case unibox.RepoAlways:
				def = portOn.Render(def)
			case unibox.RepoOff:
				def = portOff.Render(def)
			}
			role := repoRole(r)
			if r.IsContext() {
				role = portOff.Render(role)
			}
			about := strings.TrimSpace(r.Description)
			shown, whole := repoLocation(repoCheckoutOf(cmd.Context(), r))
			m.rows = append(m.rows, []string{name, locationCell(shown), role, cmp.Or(r.Ref, "-"), def, repoFrom(r.From), oneLine(about)})
			m.long = append(m.long, about)
			m.under = append(m.under, whole)
			m.ids = append(m.ids, name)
			if envName != "" {
				group, rank := layerGroup(r.From)
				m.group = append(m.group, group)
				m.wide = append(m.wide, rank > 0 && r.DefaultFrom != unibox.FromYours)
				m.narrowWhat = "this env"
			}
		}
		return m, nil
	}
	act := func(action, name string) (string, error) {
		switch action {
		case "new":
			if envName == "" {
				return "", fmt.Errorf("a task is an env's; start it on an env's tab")
			}
			return errListDone, o.runStep(cmd, "task", "new", name, "-e", envName)
		case "default":
			env, err := load()
			if err != nil {
				return "", err
			}
			now := slices.Index(unibox.RepoDefaults, env.Repos[name].Default)
			next := unibox.RepoDefaults[(now+1)%len(unibox.RepoDefaults)]
			return o.quietStep(cmd, append([]string{"repo", "default", name, next}, scope...)...)
		case "rm":
			env, err := load()
			if err != nil {
				return "", err
			}
			args := append([]string{"repo", "rm", name}, scope...)
			switch env.Repos[name].From {
			case unibox.FromYoursAll:
				args = []string{"repo", "rm", name, "--every-env"}
			case unibox.FromYoursEnvRepo:
				args = append(args, "--env-repo")
			case unibox.FromRepo, unibox.FromEnv:
				return "", fmt.Errorf("repository %s is the team's; space has it off for you", name)
			}
			return o.quietStep(cmd, args...)
		case "describe-ai":
			if envName == "" {
				return errListDone, o.runStep(cmd, "repo", "describe", name, "--ai")
			}
			return errListDone, o.runStep(cmd, "repo", "describe", name, "--ai", "-e", envName)
		case "describe":
			env, err := load()
			if err != nil {
				return "", err
			}
			text, err := o.askText("What is "+name, "In short, with what you call it, after the team's - unibox do's agent finds it by this; - takes yours back", env.Repos[name].YourDescription, nil)
			if err != nil {
				return "", err
			}
			if text = strings.TrimSpace(text); text == "" {
				return "", nil
			}
			if envName == "" {
				return o.quietStep(cmd, "repo", "describe", name, text)
			}
			return o.quietStep(cmd, "repo", "describe", name, text, "-e", envName)
		case "add":
			name, err := o.askText("Repository name", "How a task names it, and its directory there", "", unibox.ValidName)
			if err != nil {
				return "", err
			}
			url, err := o.askText("Address of "+name, "https://host/group/repo.git or git@host:group/repo.git, cloned; or a directory of this machine, mounted", "", func(s string) error {
				if p := (unibox.IndexedRepo{URL: s}).LocalPath(); p != "" {
					if !isDirectory(p) {
						return fmt.Errorf("%s is no directory of this machine", s)
					}
					return nil
				}
				_, err := unibox.CloneURL(s)
				return err
			})
			if err != nil {
				return "", err
			}
			ref, err := o.askText("Branch a task works on", "Empty for the forge's default branch", "", nil)
			if err != nil {
				return "", err
			}
			scope := "every"
			if envName != "" {
				scopes := []pick{{"env", "env " + envName}}
				if ec := o.manager.Config.Envs[envName]; unibox.EnvRepoKey(ec) != "" {
					scopes = append(scopes, pick{"env-repo", "every env of " + envRepoText(ec)})
				}
				if scope, err = o.askPick("For which envs", "", append(scopes, pick{"every", "every env"}), "env"); err != nil {
					return "", err
				}
			}
			args := []string{"repo", "add", name, url}
			if ref != "" {
				args = append(args, "--ref", ref)
			}
			switch scope {
			case "every":
				args = append(args, "--every-env")
			case "env-repo":
				args = append(args, "--env-repo", "-e", envName)
			default:
				args = append(args, "-e", envName)
			}
			return o.quietStep(cmd, args...)
		}
		return "", nil
	}
	// Left, the list says how many there are rather than all of them
	// again - unibox repo ls prints them.
	return o.actList(cmd, build, act, func() error {
		env, err := load()
		if err != nil {
			return err
		}
		if envName == "" {
			fmt.Fprintf(o.output, "%d of your repositories for every env\n", len(env.Repos))
			return nil
		}
		fmt.Fprintln(o.output, repoSummary(envName, env.Repos))
		return nil
	})
}

// layerGroup is the heading a row of an env's list stands under, by the
// layer that names it, from the env's own to every env's, and its rank.
func layerGroup(from string) (string, int) {
	switch from {
	case unibox.FromRepo, unibox.FromYoursEnvRepo:
		return "env repo", 1
	case unibox.FromYoursAll:
		return "every env", 2
	}
	return "this env", 0
}

// repoOrder is an env's repositories by name, grouped by the layer that
// names each, the env's own first, where grouped.
func repoOrder(repos map[string]unibox.IndexedRepo, grouped bool) []string {
	names := sorted(repos)
	if grouped {
		slices.SortStableFunc(names, func(a, b string) int {
			_, ra := layerGroup(repos[a].From)
			_, rb := layerGroup(repos[b].From)
			return cmp.Compare(ra, rb)
		})
	}
	return names
}

// repoSummary says how many repositories an env names, how many of them
// each task takes, is offered picked or picks by hand, and how many are
// yours.
func repoSummary(env string, repos map[string]unibox.IndexedRepo) string {
	if len(repos) == 0 {
		return "env " + env + " names no repositories; unibox repo add names one"
	}
	counts := map[string]int{}
	yours, context := 0, 0
	for _, r := range repos {
		counts[r.Default]++
		if unibox.IsYours(r.From) {
			yours++
		}
		if r.IsContext() {
			context++
		}
	}
	noun := "repositories"
	if len(repos) == 1 {
		noun = "repository"
	}
	parts := []string{fmt.Sprintf("%d %s in env %s", len(repos), noun, env)}
	for _, d := range []string{unibox.RepoAlways, unibox.RepoOn, unibox.RepoOff} {
		if counts[d] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[d], d))
		}
	}
	if context > 0 {
		parts = append(parts, fmt.Sprintf("%d context", context))
	}
	if yours > 0 {
		parts = append(parts, fmt.Sprintf("%d yours", yours))
	}
	return strings.Join(parts, " · ") + " - unibox repo ls lists them"
}

// withIndexedRepos gives a request the addresses of the repositories it
// names from its env's index, and a new task the ones every task of the
// env takes, cloned beside what it mounts, and with on those task new
// picks to begin with. A name that is a directory here stays the
// directory; a task that exists keeps what it holds.
func (o *options) withIndexedRepos(req *unibox.Request, always, on bool) error {
	_, env, err := o.manager.Definition(*req)
	if err != nil || len(env.Repos) == 0 {
		// Without an env to read, the task's own preparation says why.
		return nil
	}
	mounts := false
	for i, in := range req.Repositories {
		r, named := env.Repos[in.Source]
		if !named || in.Name != "" {
			continue
		}
		// A file of that name is no checkout, and the index's it is.
		if info, err := os.Stat(in.Source); err == nil && info.IsDir() {
			continue
		}
		// A branch the person gives wins over the index's; the task's own
		// is not one a repository to read is moved to.
		branch := cmp.Or(in.Branch, req.Branch, r.Ref)
		if r.IsContext() {
			branch = cmp.Or(in.Branch, r.Ref)
		}
		req.Repositories[i] = indexedInput(in.Source, r, branch)
		req.Repositories[i].Context = r.IsContext()
		// What was said after it stays its own: --clone takes a checkout's
		// from the forge, --push makes its branch there.
		req.Repositories[i].Clone = req.Repositories[i].Clone || in.Clone
		req.Repositories[i].Push = in.Push
		mounts = mounts || (r.LocalPath() != "" && !in.Clone)
	}
	defer func() {
		// A directory of the index is mounted, so an address beside it is
		// cloned rather than turning the task to clones.
		if mounts {
			for i, in := range req.Repositories {
				if p, err := unibox.ExpandPath(in.Source); err != nil || !isDirectory(p) {
					req.Repositories[i].Clone = true
				}
			}
		}
	}()
	if !always || req.Task != "" && o.taskExists(req.Task) {
		return nil
	}
	// What the person asked for, by its forge address, so a checkout of a
	// repository every task takes is not given it twice.
	asked := map[string]bool{}
	for _, in := range req.Repositories {
		asked[unibox.SourceURL(context.Background(), in.Source)] = true
	}
	for _, name := range sorted(env.Repos) {
		r := env.Repos[name]
		if (r.Default != unibox.RepoAlways && (!on || r.Default != unibox.RepoOn)) || asked[unibox.SourceURL(context.Background(), cmp.Or(r.LocalPath(), r.URL))] || slices.ContainsFunc(req.Repositories, func(in unibox.RepoInput) bool { return in.Name == name }) {
			continue
		}
		branch := r.Ref
		if r.Default == unibox.RepoOn && !r.IsContext() {
			branch = cmp.Or(req.Branch, r.Ref)
		}
		in := indexedInput(name, r, branch)
		in.Always, in.Context = r.Default == unibox.RepoAlways, r.IsContext()
		req.Repositories = append(req.Repositories, in)
		mounts = mounts || r.LocalPath() != ""
	}
	return nil
}

// indexedInput is a repository of the index as a task takes it: a host
// directory mounted, a forge's cloned.
func indexedInput(name string, r unibox.IndexedRepo, branch string) unibox.RepoInput {
	if p := r.LocalPath(); p != "" {
		return unibox.RepoInput{Source: p, Name: name, Branch: branch}
	}
	return unibox.RepoInput{Source: r.URL, Name: name, Branch: branch, Clone: true}
}

// taskExists says whether a task of that name or alias is unibox's.
func (o *options) taskExists(name string) bool {
	state, err := o.paths.ReadState()
	if err != nil {
		return false
	}
	for _, b := range state.Sandboxes {
		if slices.ContainsFunc(b.Tasks, func(t api.Task) bool { return t.ID == name || t.Alias == name }) {
			return true
		}
	}
	return false
}

// taskNewCommand starts a task on repositories of the env's index, picked
// at a terminal or named, each cloned from its forge.
func (o *options) taskNewCommand() *cobra.Command {
	var sandbox, envFlag, task, agent, author, branch string
	var shell, noPush, remove bool
	c := &cobra.Command{Use: "new [repo|directory...]", Short: "Start a task on repositories of the env's index and your checkouts, picked or named", Long: `Start a task on repositories the env's index names (unibox repo ls) -
each cloned from its forge, or mounted when the index names a directory -
and on checkouts of yours named as directories (unibox task new .), each
mounted. A repository is worked in, or read - a context one, such as
decisions or a specification, which stays on its ref and is never pushed
to. Those worked in get the task's branch, made on the forge from its
default branch when it has none, else their ref; a mounted one keeps its
own branch until one is typed.

At a terminal without names, or with a directory, one screen offers them,
the directories first and picked: space picks, c switches work and
context, m mounts a checkout or clones it from its forge, b types the
branch, p whether a row's is pushed, t the task's name, / searches; each
row shows where it comes from, the branch it gets and whether it is
pushed; enter starts. The repositories your tasks have held, beyond the
index, are searched with / and listed with r, and a adds the one under the
cursor to the index in your config.yaml. Named, or without a terminal, the
task takes those named and every one that says always - with no index
names, those that say on as well - with --branch and --task. The task then
runs as unibox run does.

A task may hold no repository: nothing picked, it is a directory of its
own, /work/<task>, named by --task or t, else with a name made up, such
as brave-otter. Repositories can be added to it later (unibox task
add-repo). A task of one context repository alone starts in its own
directory too, as a repository only read is no place to work.`, Example: "  unibox task new\n  unibox task new .\n  unibox task new payments adrs --branch feat/pricing\n  unibox task new spec --task pricing --shell\n  unibox task new --task scratch"}
	c.RunE = func(cmd *cobra.Command, args []string) error {
		req := unibox.Request{Sandbox: sandbox, Env: envFlag, Task: task, Agent: agent, Author: author, Shell: shell, Remove: remove}
		o.defaultTarget(&req)
		// A new task's name finds no sandbox, as no task has it yet.
		probe := req
		probe.Task = ""
		_, env, err := o.manager.Definition(probe)
		if err != nil {
			return err
		}
		// A directory here is mounted, as run mounts it; any other name is
		// one of the index's.
		names, dirs := []string{}, []string{}
		for _, a := range args {
			p, _ := unibox.ExpandPath(a)
			switch _, indexed := env.Repos[a]; {
			case isDirectory(p):
				dirs = append(dirs, p)
			case indexed:
				names = append(names, a)
			default:
				return fmt.Errorf("%s is neither a directory nor a repository env %s names; unibox repo ls lists them", a, env.Name)
			}
		}
		rows := taskRows(cmd.Context(), env.Repos)
		host, replaced, err := hostRows(cmd.Context(), dirs, rows)
		if err != nil {
			return err
		}
		rows = slices.DeleteFunc(rows, func(r taskRepo) bool { return slices.Contains(replaced, r.name) })
		// What the task takes: picked at a terminal, else named, else the
		// index's defaults; each worked in or read as the index says. The
		// directories named are picked and offered first.
		picked := taskPickModel{task: task, rows: append(host, rows...)}
		for i, r := range picked.rows {
			if len(names) > 0 && !r.host {
				named := slices.Contains(names, r.name)
				picked.rows[i].picked = named || r.repo.Default == unibox.RepoAlways
				picked.rows[i].preset = !named
			}
			picked.rows[i].push = picked.rows[i].push && !noPush
		}
		picked.setBranch(branch)
		if (len(args) == 0 || len(dirs) > 0) && o.canAsk() {
			if picked, err = o.pickTask(cmd, env, nil, branch, noPush, picked.rows); err != nil {
				return err
			}
		}
		// The name the screen showed is the one the task gets; --task is
		// one typed before.
		picked.task = cmp.Or(picked.task, task)
		req.Task = cmp.Or(picked.taskName(), req.Task)
		if err := o.confirmBranch(cmd, picked); err != nil {
			return err
		}
		// A work branch is pushed, or made on the forge, where asked; a
		// context repository is never pushed to.
		req.Repositories = picked.inputs()
		if len(req.Repositories) == 0 {
			// A task of none is a directory of its own, named as the
			// screen showed, or anew without one.
			req.Bare = true
			req.Task = cmp.Or(req.Task, picked.bare, unibox.FreshTaskName(func(n string) bool { return o.taskNames()[n] }))
		}
		if o.json {
			return fmt.Errorf("task new owns the terminal, as run does; use task check or prepare with --json")
		}
		if err := o.preflight(cmd, &req); err != nil {
			return err
		}
		return o.runTask(cmd.Context(), req, nil)
	}
	f := c.Flags()
	f.StringVarP(&sandbox, "sandbox", "s", "", "Sandbox to work in (default: UNIBOX_SANDBOX, the context's, or the only one)")
	f.StringVarP(&envFlag, "env", "e", "", "Env whose index and sandbox to use (default with no sandbox: UNIBOX_ENV, the context's, or the only one)")
	f.StringVar(&task, "task", "", "Name for the task, unique across sandboxes")
	f.StringVar(&branch, "branch", "", "Branch of the repositories worked in, made where it is missing (default: each its ref, its checkout's branch or the forge's default)")
	f.BoolVar(&noPush, "no-push", false, "Make the branch in the sandbox, or the host's checkout, alone; never on the forge")
	f.StringVar(&author, "author", "", "Commit author, as Name <email>")
	f.BoolVar(&shell, "shell", false, "Open a shell in the task's directory instead of running an agent")
	f.StringVar(&agent, "agent", "", "Agent to run, when the sandbox has it")
	rmFlag(c, &remove)
	c.MarkFlagsMutuallyExclusive("shell", "agent")
	return c
}

// pickItem is one of the repositories offered: its name, the line it
// shows, and whether it is picked to begin with.
type pickItem struct {
	value, label string
	picked       bool
}

// repoItems are an index's repositories to pick from, aligned in columns,
// those a task takes or has picked to begin with picked.
func repoItems(repos map[string]unibox.IndexedRepo) []pickItem {
	names := sorted(repos)
	nameW, refW := 0, 0
	for _, n := range names {
		nameW, refW = max(nameW, len(n)), max(refW, len(cmp.Or(repos[n].Ref, "-")))
	}
	items := []pickItem{}
	for _, n := range names {
		r := repos[n]
		about := cmp.Or(oneLine(r.Description), r.URL)
		if r.Default == unibox.RepoAlways {
			about = "always · " + about
		}
		label := strings.TrimRight(fmt.Sprintf("%-*s  %-*s  %s", nameW, n, refW, cmp.Or(r.Ref, "-"), about), " ")
		items = append(items, pickItem{value: n, label: label, picked: r.Default != unibox.RepoOff})
	}
	return items
}

// oneLine is a description of paragraphs as one line, for a row of a
// list, which cuts it to the terminal.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// repoCheckout says a checkout of a repository is recorded as its own.
// One that named the checkout a second time is said to be gone into it.
func (o *options) repoCheckout(scope unibox.Scope, name, dir string, merged []string) error {
	message := fmt.Sprintf("repository %s is mounted from %s, your checkout of it, %s", name, dir, o.scopeText(scope))
	if len(merged) > 0 {
		message += fmt.Sprintf("; %s, which named it again, is forgotten", strings.Join(merged, ", "))
	}
	if o.json {
		return o.write(map[string]any{"api_version": api.Version, "ok": true, "message": message, "env": scope.Env, "repo": name, "checkout": dir, "merged": merged, "added": false})
	}
	fmt.Fprintln(o.output, message)
	return nil
}

// repoAdded says which name a repository added has, as a tool reads it
// with --json to name it after.
func (o *options) repoAdded(scope unibox.Scope, name, address string, known bool) error {
	message := fmt.Sprintf("repository %s (%s) is named %s", name, address, o.scopeText(scope))
	if known {
		message = fmt.Sprintf("repository %s (%s) is named already %s", name, address, o.scopeText(scope))
	}
	if o.json {
		return o.write(map[string]any{"api_version": api.Version, "ok": true, "message": message, "env": scope.Env, "repo": name, "url": address, "added": !known})
	}
	fmt.Fprintln(o.output, message)
	return nil
}
