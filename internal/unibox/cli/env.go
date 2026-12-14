package cli

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"

	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
)

// envCommand keeps the user's envs: names for a set of the team's sbxenv
// files, which unibox reads and hands to sbx as they are.
func (o *options) envCommand() *cobra.Command {
	c := &cobra.Command{Use: "env", Short: "Name the sbxenv files a sandbox is created from", Long: `An env names one or more sbxenv files - the team's, as sbx reads them -
merged by sbx in the order given; a later file, such as a local overlay,
overrides an earlier one. unibox never changes the files: it reads the args
they declare, which you set once with unibox var set, and their kits, to
know which secrets a sandbox needs. Envs are kept in
~/.config/unibox/config.yaml.`}
	var sandbox string
	var makeDefault bool
	add := &cobra.Command{Use: "add [env] [file...]", Args: cobra.ArbitraryArgs, Short: "Add an env, or change the files of one", Long: `Names sbxenv files as an env. Without a file it takes the one sbxenv file
in this directory, and without a name the name that file gives its sandbox,
else its own. unibox init finds every file of a repository.`, Example: "  unibox env add\n  unibox env add dev ~/team/agent-sandboxes/sandboxes/dev.sbxenv.yaml\n  unibox env add dev dev.sbxenv.yaml local.sbxenv.yaml --name dev-mine", RunE: func(cmd *cobra.Command, args []string) error {
		files := []string{}
		if len(args) > 1 {
			files = args[1:]
		} else {
			here, err := unibox.SBXEnvsIn(".")
			if err != nil {
				return err
			}
			switch len(here) {
			case 0:
				return fmt.Errorf("no sbxenv file in this directory; name one, or run unibox init in your team's repository to find them all")
			case 1:
				files = here
			default:
				return fmt.Errorf("this directory has several sbxenv files (%s); name the one, as in unibox env add <env> <file>", strings.Join(here, ", "))
			}
		}
		paths := []string{}
		for _, f := range files {
			path, err := unibox.ExpandPath(f)
			if err != nil {
				return err
			}
			if _, err = os.Stat(path); err != nil {
				return fmt.Errorf("cannot read %s; give the path of an sbxenv file", f)
			}
			paths = append(paths, path)
		}
		name := firstArg(args)
		if name == "" {
			name = unibox.EnvNameFor(paths[0])
		}
		var rename *string
		if cmd.Flags().Changed("name") {
			rename = &sandbox
		}
		e, err := o.addEnv(cmd.Context(), name, paths, rename, makeDefault)
		if err != nil {
			return err
		}
		values, err := o.paths.LoadEnvValues()
		if err != nil {
			return err
		}
		message := fmt.Sprintf("env %s: sandbox %s from %d file(s)", e.Name, e.SandboxName(), len(e.SBX.Files))
		if missing := e.SBX.Missing(values.ArgsFor(e)); len(missing) > 0 && !o.json {
			message += fmt.Sprintf("\nit needs a value of yours for %v; set each with unibox var set -e %s <name> <value>", missing, e.Name)
		}
		return o.success(message)
	}}
	add.Flags().StringVar(&sandbox, "name", "", "The sandbox's name (default: the file's name:, or the env's)")
	add.Flags().BoolVar(&makeDefault, "default", false, "Make it the context: the env commands work in when not told")
	c.AddCommand(add)

	c.AddCommand(&cobra.Command{Use: "ls", Args: cobra.NoArgs, Short: "List the envs", RunE: func(cmd *cobra.Command, args []string) error {
		cfg := o.manager.Config
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "default": o.defaultEnv(), "default_sandbox": o.defaultSandbox(), "envs": cfg.Envs})
		}
		if len(cfg.Envs) == 0 {
			fmt.Fprintln(o.output, "no envs; add one with unibox env add <name> <file.sbxenv.yaml>")
			return nil
		}
		rows, err := o.envRows()
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(o.output, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ENV\tSANDBOX\tFILES\tREPO")
		for _, r := range rows {
			e, s := r.env, r.sandbox
			if r.current {
				e += " (default)"
			}
			if !r.made {
				s += " (not made)"
			}
			fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", e, s, len(cfg.Envs[r.env].Files), envRepoBranchText(cmd.Context(), cfg.Envs[r.env]))
		}
		return w.Flush()
	}})

	c.AddCommand(&cobra.Command{Use: "rm env", Args: cobra.ExactArgs(1), Short: "Forget an env; its files and sandbox stay", RunE: func(cmd *cobra.Command, args []string) error {
		cfg := o.manager.Config
		if _, ok := cfg.Envs[args[0]]; !ok {
			return fmt.Errorf("there is no env %s; unibox env ls lists them", args[0])
		}
		cfg.Envs = maps.Clone(cfg.Envs)
		delete(cfg.Envs, args[0])
		if cfg.Context.Env == args[0] {
			cfg.Context.Env = ""
		}
		if err := o.paths.SaveConfig(cfg); err != nil {
			return err
		}
		return o.success("removed env " + args[0])
	}})

	c.AddCommand(&cobra.Command{Use: "update [env]", Args: cobra.MaximumNArgs(1), Short: "Update the repositories unibox cloned, and say what that changes", Long: `Brings each repository unibox init cloned from an address up to its
remote, by a fast-forward alone, and says what it changes for the envs of
it: values they now ask for, sandboxes to recreate, new sbxenv files. A
repository of your own is pulled the same way only while it has nothing of
yours uncommitted and its branch follows a remote one; otherwise it is
left as it is, saying why.`, RunE: func(cmd *cobra.Command, args []string) error {
		cfg := o.manager.Config
		repos := map[string][]string{}
		if len(args) == 1 {
			ec, ok := cfg.Envs[args[0]]
			if !ok {
				return fmt.Errorf("there is no env %s; unibox env ls lists them", args[0])
			}
			if ec.Repo == "" {
				return unibox.Fail(4, "not_a_repository", "env %s is in no git repository, so there is nothing to update", args[0])
			}
		}
		own := map[string]bool{}
		tried := map[string]*unibox.EnvTry{}
		for _, name := range sorted(cfg.Envs) {
			if ec := cfg.Envs[name]; ec.Repo != "" && (len(args) == 0 || cfg.Envs[args[0]].Repo == ec.Repo) {
				repos[ec.Repo] = append(repos[ec.Repo], name)
				own[ec.Repo] = own[ec.Repo] || ec.Source == ""
				if ec.Trying != nil {
					tried[ec.Repo] = ec.Trying
				}
			}
		}
		if len(repos) == 0 {
			return o.success("no env is in a git repository; there is nothing to update")
		}
		values, err := o.paths.LoadEnvValues()
		if err != nil {
			return err
		}
		state, err := o.paths.ReadState()
		if err != nil {
			return err
		}
		said, updated, caughtUp := []string{}, false, []string{}
		// What the check found behind is not told again of a repository
		// pulled now, though the pull fails on another.
		defer func() { o.paths.CaughtUp(caughtUp) }()
		for _, repo := range sorted(repos) {
			// A branch of the person's checkout tried in a worktree follows
			// the branch; the checkout itself is theirs.
			if t := tried[repo]; t != nil {
				moved, err := unibox.UpdateTryWorktree(cmd.Context(), t.Repo, repo, t.Branch)
				switch {
				case err != nil:
					said = append(said, fmt.Sprintf("%s: branch %s tried, not updated: %v", tildePath(t.Repo), t.Branch, err))
					continue
				case !moved:
					said = append(said, fmt.Sprintf("%s: branch %s tried, up to date", tildePath(t.Repo), t.Branch))
					continue
				}
				said, updated = append(said, fmt.Sprintf("%s: branch %s tried, updated", tildePath(t.Repo), t.Branch)), true
				more, err := o.envRepoChanges(repo, repos[repo], values, state)
				if err != nil {
					return err
				}
				said = append(said, more...)
				continue
			}
			if own[repo] {
				if why := unibox.Untouched(cmd.Context(), repo); why != "" {
					said = append(said, repo+": not updated, "+why)
					continue
				}
			}
			moved, err := unibox.Pull(cmd.Context(), repo, o.canAsk(), o.input, o.log)
			if branch := unibox.OnBranch(cmd.Context(), repo); err != nil && !own[repo] && branch != "" {
				// A merge request's branch is often rebased; the clone is
				// unibox's, and nothing of the person's is in it.
				if err = unibox.TakeRewritten(cmd.Context(), repo); err == nil {
					moved = true
					said = append(said, fmt.Sprintf("%s: branch %s was rewritten on its remote, and is taken as it is there", repo, branch))
				}
			}
			if err != nil && own[repo] {
				// A checkout of the user's that does not fast-forward is
				// theirs to settle; the others are still updated.
				said = append(said, repo+": not updated, git could not fast-forward it")
				continue
			}
			if err != nil {
				return err
			}
			caughtUp = append(caughtUp, repo)
			if !moved {
				said = append(said, repo+": up to date")
				continue
			}
			said, updated = append(said, repo+": updated"), true
			more, err := o.envRepoChanges(repo, repos[repo], values, state)
			if err != nil {
				return err
			}
			said = append(said, more...)
		}
		if updated {
			said = append(said, "unibox doctor checks the secrets they need")
		}
		return o.success(strings.Join(said, "\n"))
	}})

	var branchEnv string
	var toDefault bool
	branch := &cobra.Command{Use: "branch [branch]", Args: cobra.MaximumNArgs(1), Short: "Try an env's files and kits from a branch, such as a merge request's", Long: `Puts the repository unibox cloned an env from on a branch of its remote,
so the next sandbox recreate builds from the branch's sbxenv files and
kits, and says which sandboxes that changes, offering to recreate them.
Every env of the repository goes with it. unibox env update follows the
branch, rebased or not; --default goes back. Without a branch, it offers
the remote's branches, newest first, at a terminal, and lists them
elsewhere. An env of your own checkout is never switched there: the
branch - its remote's, or one of the checkout's own - is tried in a
worktree of unibox's, which every env of the checkout is taken from
meanwhile; --default, or the checkout's own branch, goes back to it and
takes the worktree away.`, RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		name, err := o.envName(branchEnv)
		if err != nil {
			return err
		}
		cfg := o.manager.Config
		ec, ok := cfg.Envs[name]
		switch {
		case !ok:
			return fmt.Errorf("there is no env %s; unibox env ls lists them", name)
		case ec.Repo == "":
			return unibox.Fail(4, "not_a_repository", "env %s is in no git repository, so it has no branch to try", name)
		case toDefault && len(args) == 1:
			return fmt.Errorf("name a branch or say --default, not both")
		case ec.Source == "":
			return o.tryOwnBranch(cmd, name, ec, firstArg(args), toDefault)
		}
		repo := ec.Repo
		branches, current, main, err := unibox.EnvBranches(ctx, repo, o.canAsk(), o.input, o.log)
		if err != nil {
			return err
		}
		want := firstArg(args)
		switch {
		case toDefault:
			if want = main; want == "" {
				return fmt.Errorf("the remote of %s names no default branch; name the branch", tildePath(repo))
			}
		case want != "":
		case o.json:
			return o.write(map[string]any{"api_version": api.Version, "env": name, "repo": repo, "current": current, "default": main, "branches": branches})
		case !o.canAsk():
			w := tabwriter.NewWriter(o.output, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "BRANCH\tCOMMITTED\t")
			for _, b := range branches {
				fmt.Fprintf(w, "%s\t%s\t%s\n", b.Name, ago(b.When), branchMark(b.Name, current, main))
			}
			return w.Flush()
		default:
			if want, err = o.askBranch(envRepoText(ec), branches, current, main); err != nil {
				return err
			}
		}
		if want == current {
			return o.success(fmt.Sprintf("%s is on branch %s already", tildePath(repo), want))
		}
		if err := unibox.SwitchBranch(ctx, repo, want); err != nil {
			return err
		}
		back := ""
		if want != main && main != "" {
			back = "unibox env branch --default goes back"
		}
		return o.onEnvBranch(cmd, repo, want, back)
	}}
	branch.Flags().StringVarP(&branchEnv, "env", "e", "", "Env whose repository goes on the branch (default: the context's)")
	branch.Flags().BoolVar(&toDefault, "default", false, "Go back to the remote's default branch, or for your own checkout to the checkout")
	c.AddCommand(branch)

	c.AddCommand(&cobra.Command{Use: "show [env]", Args: cobra.MaximumNArgs(1), Short: "Show what an env's files declare and what you set", RunE: func(cmd *cobra.Command, args []string) error {
		name, err := o.envName(firstArg(args))
		if err != nil {
			return err
		}
		e, err := o.manager.Config.LoadEnv(name)
		if err != nil {
			return err
		}
		values, err := o.paths.LoadEnvValues()
		if err != nil {
			return err
		}
		mine := values.ArgsFor(e)
		if o.json {
			type port struct {
				Port        string `json:"port"`
				Description string `json:"description,omitempty"`
				Team        bool   `json:"team,omitempty"`
				Default     bool   `json:"default"`
			}
			ports := map[string]port{}
			for k, v := range e.Ports {
				ports[k] = port{v.Spec, v.Description, v.Team, v.Default}
			}
			return o.write(map[string]any{"api_version": api.Version, "env": name, "sandbox": e.SandboxName(), "sbxenv": e.SBX, "values": mine, "missing": e.SBX.Missing(mine), "resources": values.ResourcesFor(e, e.SandboxName()), "ports": ports})
		}
		fmt.Fprintf(o.output, "env %s, sandbox %s, agent %s\n", name, e.SandboxName(), e.SBX.Agent)
		for _, f := range e.SBX.Files {
			fmt.Fprintf(o.output, "  file %s\n", f)
		}
		if e.Config.Repo != "" {
			fmt.Fprintf(o.output, "  repo %s\n", e.Config.Repo)
		}
		if r := values.ResourcesFor(e, e.SandboxName()); r != (unibox.Resources{}) {
			resolved, err := r.Resolve(unibox.HostResources(), io.Discard)
			for _, n := range unibox.ResourceNames {
				v := r.Get(n)
				if v == "" {
					continue
				}
				if got := resolved.Get(n); err == nil && got != v {
					v += " (" + got + " here)"
				}
				from := "from vars.toml"
				if values.ResourceFrom(e, e.SandboxName(), n) == unibox.ResourceOfTeam {
					from = "the team's"
				}
				fmt.Fprintf(o.output, "  %s %s, %s\n", n, v, from)
			}
		}
		w := tabwriter.NewWriter(o.output, 0, 4, 2, ' ', 0)
		if len(e.SBX.Args) > 0 {
			fmt.Fprintln(w, "ARG\tVALUE\tFROM\tFOR")
			for _, a := range sorted(e.SBX.Args) {
				decl := e.SBX.Args[a]
				value, from := mine[a], "you"
				if _, ok := mine[a]; !ok {
					switch {
					case decl.Default != nil:
						value, from = *decl.Default, "default"
					case decl.Required:
						from = "missing"
					default:
						from = "unset"
					}
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", a, value, from, decl.Description)
			}
		}
		if err = w.Flush(); err != nil {
			return err
		}
		for _, k := range e.SBX.Kits {
			fmt.Fprintf(o.output, "  kit %s\n", k.Source)
		}
		for _, p := range sorted(e.Ports) {
			port := e.Ports[p]
			from := map[string]string{unibox.FromRepo: "the repository's", unibox.FromEnv: "the env's", unibox.FromYoursAll: "yours for every env", unibox.FromYoursEnvRepo: "yours for its env repo"}[port.From]
			if from == "" {
				from = "yours"
			}
			at := map[bool]string{true: "on", false: "off"}[port.Default] + " at start"
			if port.From != port.DefaultFrom && unibox.IsYours(port.DefaultFrom) {
				at += " (yours)"
			}
			about := ""
			if port.Description != "" {
				about = ": " + port.Description
			}
			fmt.Fprintf(o.output, "  port %s %s, %s, %s%s\n", p, port.Spec, from, at, about)
		}
		return nil
	}})
	c.Args = cobra.NoArgs
	c.RunE = func(cmd *cobra.Command, args []string) error {
		ls := func() error { return o.runStep(cmd, "env", "ls") }
		if !o.interactive || o.json {
			return ls()
		}
		return o.envUI(cmd, ls)
	}
	return c
}

// envArgs passes on an env flag a command was given.
func envArgs(env string) []string {
	if env == "" {
		return nil
	}
	return []string{"-e", env}
}

// addEnv keeps an env of files, or gives one new files, with the
// repository they are in; rename, when given, names its sandbox. It is
// made the context when told or when there is none.
func (o *options) addEnv(ctx context.Context, name string, files []string, rename *string, makeDefault bool) (unibox.Env, error) {
	cfg := o.manager.Config
	ec := cfg.Envs[name]
	ec.Files = files
	ec.Repo = unibox.RepoRoot(ctx, filepath.Dir(files[0]))
	ec.Source = o.paths.CloneSource(ctx, ec.Repo)
	if rename != nil {
		ec.Name = *rename
	}
	if err := unibox.ValidEnvConfig(name, ec, cfg); err != nil {
		return unibox.Env{}, err
	}
	cfg.Envs = maps.Clone(cfg.Envs)
	if cfg.Envs == nil {
		cfg.Envs = map[string]unibox.EnvConfig{}
	}
	cfg.Envs[name] = ec
	o.manager.Config = cfg
	if makeDefault || cfg.Context == (unibox.Context{}) {
		// Its sandbox once made, as unibox context use -e keeps it.
		cfg.Context = unibox.Context{Env: name}
		if made := o.madeSandbox(name); made != "" {
			cfg.Context = unibox.Context{Sandbox: made}
		}
	}
	if err := o.paths.SaveConfig(cfg); err != nil {
		return unibox.Env{}, err
	}
	o.manager.Config = cfg
	return cfg.LoadEnv(name)
}

func firstArg(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return ""
}

// defaultEnv is the env a command works with when it is not told: from
// UNIBOX_ENV, the context, or the only one.
func (o *options) defaultEnv() string {
	cfg := o.manager.Config
	// The env of the sandbox commands work in, so the two never differ;
	// then the context's env whose sandbox is to be made.
	if e := os.Getenv("UNIBOX_ENV"); e != "" {
		return e
	}
	if s := o.chosenSandbox(); s != "" {
		if e := o.sandboxEnv(s); e != "" {
			return e
		}
	}
	if cfg.Context.Env != "" {
		return cfg.Context.Env
	}
	if s := o.defaultSandbox(); s != "" {
		if e := o.sandboxEnv(s); e != "" {
			return e
		}
	}
	if len(cfg.Envs) == 1 {
		for name := range cfg.Envs {
			return name
		}
	}
	return ""
}

func (o *options) envName(flag string) (string, error) {
	if flag != "" {
		return flag, nil
	}
	if e := o.defaultEnv(); e != "" {
		return e, nil
	}
	return "", fmt.Errorf("no env chosen; pass one (%s), or add one with unibox env add <name> <file.sbxenv.yaml>", orNoneOf(sorted(o.manager.Config.Envs), "unibox env ls lists them"))
}

// branchMark says what a branch is to the clone: the one it is on, the
// remote's default, both or neither.
func branchMark(name, current, main string) string {
	marks := []string{}
	if name == current {
		marks = append(marks, "current")
	}
	if name == main {
		marks = append(marks, "default")
	}
	return strings.Join(marks, ", ")
}

// askBranch offers a repository's branches, newest first, filtered after
// /, starting on the one the clone is on.
func (o *options) askBranch(repo string, branches []unibox.EnvBranch, current, main string) (string, error) {
	if len(branches) == 0 {
		return "", fmt.Errorf("the remote of %s has no branches", repo)
	}
	opts := []huh.Option[string]{}
	for _, b := range branches {
		label := b.Name + "  " + ago(b.When)
		if mark := branchMark(b.Name, current, main); mark != "" {
			label += "  (" + mark + ")"
		}
		opts = append(opts, huh.NewOption(label, b.Name))
	}
	value := current
	field := huh.NewSelect[string]().Title("Branch of " + repo).Description("/ filters").Options(opts...).Value(&value)
	if len(opts) > 12 {
		// The height is the title's and the description's too.
		field = field.Height(16)
	}
	if err := o.runField(field); err != nil {
		return "", err
	}
	return value, nil
}

// onEnvBranch says what a repository's envs' files on another branch
// change - values, sandboxes, new sbxenv files - and offers to recreate the
// sandboxes that change; back says how to go back, or nothing.
func (o *options) onEnvBranch(cmd *cobra.Command, repo, want, back string) error {
	cfg := o.manager.Config
	names := []string{}
	for _, n := range sorted(cfg.Envs) {
		if cfg.Envs[n].Repo == repo {
			names = append(names, n)
		}
	}
	values, err := o.paths.LoadEnvValues()
	if err != nil {
		return err
	}
	state, err := o.paths.ReadState()
	if err != nil {
		return err
	}
	said := []string{fmt.Sprintf("%s: on branch %s, for env(s) %s", tildePath(repo), want, strings.Join(names, ", "))}
	if back != "" {
		said[0] += "; " + back
	}
	more, err := o.envRepoChanges(repo, names, values, state)
	if err != nil {
		return err
	}
	said = append(said, more...)
	if !o.canAsk() {
		return o.success(strings.Join(said, "\n"))
	}
	fmt.Fprintln(o.output, strings.Join(said, "\n"))
	// Asked here, as trying a branch is mostly for a sandbox made from it.
	for _, n := range names {
		env, err := cfg.LoadEnv(n)
		if err != nil || !changed(state, env, values) {
			continue
		}
		sandbox := env.SandboxName()
		yes, err := o.askYes(fmt.Sprintf("Recreate sandbox %s from branch %s now? Its tasks stay", sandbox, want), true)
		if err != nil {
			return err
		}
		if yes {
			if err := o.runStep(cmd, "sandbox", "recreate", sandbox); err != nil {
				return err
			}
		}
	}

	return nil
}

// envRepoChanges says what a repository's new files change for its envs:
// values they now ask for, sandboxes to recreate, new sbxenv files.
func (o *options) envRepoChanges(repo string, names []string, values unibox.EnvValues, state unibox.State) ([]string, error) {
	said := []string{}
	for _, name := range names {
		env, err := o.manager.Config.LoadEnv(name)
		if err != nil {
			said = append(said, fmt.Sprintf("  env %s: %v", name, err))
			continue
		}
		if missing := env.SBX.Missing(values.ArgsFor(env)); len(missing) > 0 {
			said = append(said, fmt.Sprintf("  env %s now asks for %s: unibox var set -e %s %s <value>", name, strings.Join(missing, ", "), name, missing[0]))
		}
		if changed(state, env, values) {
			said = append(said, fmt.Sprintf("  env %s changed for sandbox %s: unibox sandbox recreate %s", name, env.SandboxName(), env.SandboxName()))
		}
	}
	found, err := unibox.FindSBXEnvs(repo)
	if err != nil {
		return nil, err
	}
	fresh := []string{}
	for _, f := range found {
		if _, ok := o.manager.Config.EnvOf(f); !ok {
			fresh = append(fresh, relative(repo, f))
		}
	}
	if len(fresh) > 0 {
		said = append(said, fmt.Sprintf("  new sbxenv file(s) %s: unibox init %s sets them up", strings.Join(fresh, ", "), repo))
	}
	return said, nil
}

// envRepoBranchText is envRepoText with the branch being tried, if any.
func envRepoBranchText(ctx context.Context, ec unibox.EnvConfig) string {
	if t := ec.Trying; t != nil {
		mine := ec
		mine.Repo = t.Repo
		return envRepoText(mine) + " → trying " + t.Branch
	}
	if ec.Source != "" {
		if b := unibox.OnBranch(ctx, ec.Repo); b != "" {
			return envRepoText(ec) + " @ " + b
		}
	}
	return envRepoText(ec)
}

// envRepoText is the repository an env's files are in, as a person knows
// it: its forge address, else the checkout's path.
func envRepoText(ec unibox.EnvConfig) string {
	key := unibox.EnvRepoKey(ec)
	if key == "" {
		return "-"
	}
	if filepath.IsAbs(key) {
		return tildePath(key)
	}
	return key
}
