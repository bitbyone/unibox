package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
)

// inspectCommand shows what unibox keeps about a sandbox.
func (o *options) inspectCommand() *cobra.Command {
	return &cobra.Command{Use: "inspect [sandbox]", Args: cobra.MaximumNArgs(1), Short: "Show what unibox keeps about a sandbox", RunE: func(cmd *cobra.Command, args []string) error {
		name, err := o.sandboxName(first(args))
		if err != nil {
			return err
		}
		boxes, err := o.manager.List(cmd.Context())
		if err != nil {
			return err
		}
		for _, b := range boxes {
			if b.Name != name {
				continue
			}
			if o.json {
				return o.write(map[string]any{"api_version": api.Version, "sandbox": b})
			}
			record, _ := json.MarshalIndent(b, "", "  ")
			fmt.Fprintln(o.output, string(record))
			return nil
		}
		return fmt.Errorf("sandbox %s not found; unibox sandbox ls lists them", name)
	}}
}

// initCommand sets unibox up for a team's repository: sbx, the envs of its
// sbxenv files, the person's args, secrets and sandboxes. At a terminal it
// walks through each step, running the command the step stands for, so the
// walk and the commands never differ; what is in place already is only
// said. With --no-input, or away from a terminal, it asks nothing.
func (o *options) initCommand() *cobra.Command {
	var noInput bool
	var files, vars []string
	c := &cobra.Command{Use: "init [directory|file|git-address]", Args: cobra.MaximumNArgs(1), Short: "Set unibox up for a team's repository: sbx, its envs, your args, secrets and sandboxes", Long: `Run in your team's repository, init finds every sbxenv file in it - the
whole repository when you are in a part of it - and makes an env of each you
pick, named as the file names its sandbox, else by the file. It then asks
for the args an env leaves to you, has sbx store the tokens it lacks, and
offers to create the sandboxes. Running it again adds what is new and only
says what is in place.

Given a git address instead, init clones the repository with your own git
into ~/.local/share/unibox/repos/<host>/<path> and sets it up from there;
unibox env update keeps such a clone current, and a repository of your own
too, while it has nothing uncommitted and follows a remote branch.

With --no-input, or without a terminal, it asks nothing: it sets up every
file found, or those of --file, takes values from --var, and fails naming
what is still missing. Tokens are never given on the command line;
unibox secret set stores them.`, Example: "  unibox init\n  unibox init ~/work/agent-sandboxes\n  unibox init git@github.com:team/agent-sandboxes.git\n  unibox init --no-input --file sandboxes/dev.sbxenv.yaml --var user=jan", RunE: func(cmd *cobra.Command, args []string) error {
		target := cmp.Or(firstArg(args), ".")
		if unibox.IsGitURL(target) {
			dir, cloned, err := o.paths.Clone(cmd.Context(), target, !noInput && o.canAsk(), o.input, o.log)
			if err != nil {
				return err
			}
			if cloned {
				fmt.Fprintf(o.log, "cloned %s into %s\n", target, dir)
			} else {
				fmt.Fprintf(o.log, "%s is cloned in %s already; unibox env update updates it\n", target, dir)
			}
			target = dir
		}
		root, named, err := o.initRoot(cmd.Context(), target)
		if err != nil {
			return err
		}
		chosen, err := o.resolveFiles(root, files)
		if err != nil {
			return err
		}
		chosen = append(named, chosen...)
		if noInput || !o.canAsk() {
			return o.initQuietly(cmd, root, chosen, vars)
		}
		return o.walk(cmd, root, chosen, vars)
	}}
	c.Flags().BoolVar(&noInput, "no-input", false, "Ask nothing; fail naming what is missing")
	c.Flags().StringArrayVar(&files, "file", nil, "Set up this sbxenv file, rather than each found (repeatable)")
	c.Flags().StringArrayVar(&vars, "var", nil, "A value of yours, as name=value, for each env asking for it (repeatable)")
	return c
}

// initRoot is the repository init looks through: the one dir is in, else
// dir itself. A file given in its place is the one to set up.
func (o *options) initRoot(ctx context.Context, dir string) (root string, files []string, err error) {
	path, err := unibox.ExpandPath(dir)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", nil, fmt.Errorf("cannot read %s; give your team's repository or an sbxenv file in it", dir)
	}
	if !info.IsDir() {
		if !strings.HasSuffix(path, unibox.SBXEnvSuffix) {
			return "", nil, fmt.Errorf("%s is no sbxenv file; give your team's repository or a file ending in %s", dir, unibox.SBXEnvSuffix)
		}
		files, path = []string{path}, filepath.Dir(path)
	}
	return cmp.Or(unibox.RepoRoot(ctx, path), path), files, nil
}

// resolveFiles finds the files --file names: in the repository, else
// where the user is.
func (o *options) resolveFiles(root string, files []string) ([]string, error) {
	out := []string{}
	for _, f := range files {
		path := f
		if !filepath.IsAbs(f) {
			if _, err := os.Stat(filepath.Join(root, f)); err == nil {
				path = filepath.Join(root, f)
			}
		}
		path, err := unibox.ExpandPath(path)
		if err != nil {
			return nil, err
		}
		if _, err = os.Stat(path); err != nil {
			return nil, fmt.Errorf("cannot read %s; give an sbxenv file of %s", f, root)
		}
		out = append(out, path)
	}
	return out, nil
}

// envFiles are the files init sets up: those named, else every one found.
func envFiles(root string, named []string) ([]string, error) {
	if len(named) > 0 {
		return named, nil
	}
	return unibox.FindSBXEnvs(root)
}

// relative names a file of the repository as the repository does.
func relative(root, file string) string {
	if rel, err := filepath.Rel(root, file); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return file
}

// envFor is the env made of file: the one there is, else one added under
// the name the file suggests, or under name when it is given.
func (o *options) envFor(ctx context.Context, root, file, name, sandbox string) (env string, added bool, err error) {
	if env, ok := o.manager.Config.EnvOf(file); ok {
		return env, false, nil
	}
	name = cmp.Or(name, unibox.EnvNameFor(file))
	if _, taken := o.manager.Config.Envs[name]; taken {
		return "", false, unibox.Fail(4, "env_name", "env %s names other files; add %s under another name with unibox env add <env> %s", name, relative(root, file), file)
	}
	if err := unibox.ValidName(name); err != nil {
		return "", false, unibox.Fail(4, "env_name", "%s cannot name the env of %s: %v; add it with unibox env add <env> %s", name, relative(root, file), err, file)
	}
	var rename *string
	if sandbox != "" {
		rename = &sandbox
	} else if sbx, err := unibox.ReadSBXEnv([]string{file}); err == nil {
		// Two teams may name their sandboxes alike; the second gets a
		// name of the person's, which the env keeps.
		if other := o.sandboxOwner(sbx.SandboxName(name), name); other != "" {
			return "", false, unibox.Fail(4, "sandbox_name", "sandbox %s is env %s's; add %s under another sandbox name with unibox env add %s %s --name <sandbox>", sbx.SandboxName(name), other, relative(root, file), name, file)
		}
	}
	if _, err = o.addEnv(ctx, name, []string{file}, rename, false); err != nil {
		return "", false, err
	}
	return name, true, nil
}

// sandboxOwner is the env other than env whose sandbox is named sandbox,
// by its files or as unibox made it; "" when none.
func (o *options) sandboxOwner(sandbox, env string) string {
	cfg := o.manager.Config
	for _, other := range sorted(cfg.Envs) {
		if e, err := cfg.LoadEnv(other); err == nil && other != env && e.SandboxName() == sandbox {
			return other
		}
	}
	if state, err := o.paths.ReadState(); err == nil {
		if b, ok := state.Sandboxes[sandbox]; ok && b.Env != "" && b.Env != env {
			return b.Env
		}
	}
	return ""
}

// setVars keeps the values of --var for every env of names that asks for
// them.
func (o *options) setVars(names, vars []string) error {
	if len(vars) == 0 {
		return nil
	}
	values, err := o.paths.LoadEnvValues()
	if err != nil {
		return err
	}
	for _, v := range vars {
		key, value, ok := strings.Cut(v, "=")
		if !ok || key == "" {
			return fmt.Errorf("--var %s is not name=value", v)
		}
		if err = checkArg(key, value); err != nil {
			return err
		}
		used := false
		for _, name := range names {
			e, err := o.manager.Config.LoadEnv(name)
			if err != nil {
				return err
			}
			if _, declared := e.SBX.Args[key]; !declared {
				continue
			}
			if _, err = e.SBX.CheckArgs(map[string]string{key: value}); err != nil {
				return fmt.Errorf("env %s: %w", name, err)
			}
			if values.Envs[name] == nil {
				values.Envs[name] = map[string]string{}
			}
			values.Envs[name][key] = value
			used = true
		}
		if !used {
			return fmt.Errorf("no env of %s asks for %s; unibox env show lists what each asks for", strings.Join(names, ", "), key)
		}
	}
	return o.paths.SaveEnvValues(values)
}

// initQuietly is init without a question: every file is set up, values
// come from --var, and what is missing fails it by name.
func (o *options) initQuietly(cmd *cobra.Command, root string, named, vars []string) error {
	ctx := cmd.Context()
	found, err := envFiles(root, named)
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return unibox.Fail(4, "no_sbxenv", "no sbxenv file in %s; run unibox init in your team's repository, or name one with --file", root)
	}
	names := []string{}
	for _, f := range found {
		name, _, err := o.envFor(ctx, root, f, "", "")
		if err != nil {
			return err
		}
		names = append(names, name)
	}
	if err = o.setVars(names, vars); err != nil {
		return err
	}
	values, err := o.paths.LoadEnvValues()
	if err != nil {
		return err
	}
	lacking := []string{}
	for _, name := range names {
		e, err := o.manager.Config.LoadEnv(name)
		if err != nil {
			return err
		}
		for _, arg := range e.SBX.Missing(values.ArgsFor(e)) {
			lacking = append(lacking, fmt.Sprintf("--var %s=<value> (env %s)", arg, name))
		}
	}
	if len(lacking) > 0 {
		return unibox.Fail(1, "missing_values", "set up env(s) %s, which still need values of yours: pass %s, or set them with unibox var set", strings.Join(names, ", "), strings.Join(lacking, ", "))
	}
	return o.success(fmt.Sprintf("set up env(s) %s from %s, default %s; unibox doctor says what is left, such as tokens (unibox secret set)", strings.Join(names, ", "), root, o.defaultEnv()))
}

// walkStep heads a step of the walk.
func (o *options) walkStep(n int, title string) {
	fmt.Fprintf(o.log, "\n%d/5 %s\n", n, title)
}

func (o *options) walk(cmd *cobra.Command, root string, named, vars []string) error {
	ctx := cmd.Context()
	o.walkStep(1, "sbx")
	sbx := o.manager.SBX
	if !sbx.Present() {
		return fmt.Errorf("sbx is not installed; install Docker Sandboxes, then run unibox init again")
	}
	// Before anything is asked: an older sbx would take the answers and
	// fail at the walk's last step.
	if err := unibox.RequireVersion(ctx, sbx); err != nil {
		return err
	}
	var signedIn bool
	if err := o.working("asking sbx whether it is signed in", func() (err error) {
		signedIn, err = sbx.SignedIn(ctx)
		return err
	}); err != nil {
		return err
	}
	if !signedIn {
		if login, err := o.askYes("sbx is not signed in to Docker. Sign in now? sbx asks on this terminal", true); err != nil {
			return err
		} else if !login {
			return fmt.Errorf("init goes on once sbx is signed in; run unibox init again")
		}
		if err := sbx.Login(ctx, o.input, o.log, o.log); err != nil {
			return err
		}
	}
	// Decided before sbx is used: unibox refuses an SSH agent sbx forwards
	// without the user's word. The team's files say what it recommends,
	// read from those of the repository, as the envs are picked later.
	team, err := o.repositorySettings(root, named)
	if err != nil {
		return err
	}
	for _, q := range machineQuestions {
		if err := o.askSetting(cmd, team, q); err != nil {
			return err
		}
	}
	if err := sbx.Available(ctx); err != nil {
		return err
	}
	fmt.Fprintln(o.log, "  installed and signed in")
	// Asked here rather than when the first sandbox is created: sbx
	// would refuse it, at the walk's last step.
	if err := o.ensureNetworkPolicy(cmd); err != nil {
		return err
	}

	o.walkStep(2, "Envs")
	names, err := o.walkEnvs(cmd, root, named)
	if err != nil {
		return err
	}
	if err = o.setVars(names, vars); err != nil {
		return err
	}
	envs := []unibox.Env{}
	for _, name := range names {
		env, err := o.manager.Config.LoadEnv(name)
		if err != nil {
			return err
		}
		envs = append(envs, env)
	}
	// Reading a kit of files has sbx build it, which the first time takes
	// minutes and may fail; the spinner says so, and a kit that does not
	// build stops the walk here rather than at the sandbox.
	claude := false
	for _, env := range envs {
		if err = unibox.CheckLineEndings(env); err != nil {
			return err
		}
		var agents []string
		if err = o.working("building and reading the kits of env "+env.Name+" (the first time takes minutes)", func() (err error) {
			agents, err = o.manager.EnvAgents(ctx, env)
			return err
		}); err != nil {
			return err
		}
		claude = claude || slices.Contains(agents, "claude")
	}
	// A team may say it for envs that do not run claude yet.
	if _, said := team["claude_remote_control"]; claude || said {
		if err := o.askSetting(cmd, team, remoteControlQuestion); err != nil {
			return err
		}
	}

	o.walkStep(3, "Values")
	for _, env := range envs {
		asked, err := o.askArgs(env)
		if err != nil {
			return err
		}
		author, err := o.askAuthor(cmd.Context(), env, env.SandboxName())
		if err != nil {
			return err
		}
		if !asked && !author {
			fmt.Fprintf(o.log, "  env %s has every value it needs\n", env.Name)
		}
	}

	o.walkStep(4, "Secrets")
	lacking := []string{}
	missingOf := map[string][]unibox.NeededSecret{}
	for _, env := range envs {
		var secrets []unibox.NeededSecret
		if err = o.working("reading the kits of env "+env.Name, func() (err error) {
			secrets, err = o.manager.NeededSecrets(ctx, env, "")
			return err
		}); err != nil {
			return err
		}
		missing := []string{}
		for _, l := range secrets {
			// An optional token is offered only where the team said so,
			// with skipping first.
			if l.Stored || (l.Optional && !l.Offered) {
				continue
			}
			label := l.Service
			if l.Offered {
				label += " (optional)"
			}
			missing = append(missing, label)
			missingOf[env.Name] = append(missingOf[env.Name], l)
		}
		if len(missing) == 0 {
			fmt.Fprintf(o.log, "  sbx has every token env %s needs\n", env.Name)
			continue
		}
		fmt.Fprintf(o.log, "  sbx has no token for %s of env %s\n", strings.Join(missing, ", "), env.Name)
		lacking = append(lacking, env.Name)
	}
	if len(lacking) > 0 {
		// Each env's tokens are its own, so a token for one env reaches no
		// other's sandboxes; unibox secret moves one to every env later.
		// Typed in, they go to the system's keychain; without one, sbx keeps
		// them for every sandbox, as it would anyway.
		keychain := o.paths.KeychainWorks(ctx)
		own := keychain == nil
		if own {
			fmt.Fprintf(o.log, "  each is kept for its env alone, typed into %s or read from gh; s in unibox secret makes one every env's\n", unibox.KeychainName())
		} else {
			fmt.Fprintf(o.log, "  %v\n", keychain)
			fmt.Fprintln(o.log, "  so sbx asks for each on this terminal, and keeps it for every sandbox")
		}
		// Optional tokens alone are asked about one by one, which says
		// already that they can wait.
		required := false
		for _, name := range lacking {
			required = required || slices.ContainsFunc(missingOf[name], func(l unibox.NeededSecret) bool { return !l.Offered })
		}
		store := true
		if required {
			if store, err = o.askYes("Store them now?", true); err != nil {
				return err
			}
		}
		for _, name := range lacking {
			later := func(service string) {
				fmt.Fprintf(o.log, "  later: unibox secret set -e %s %s\n", name, service)
			}
			kept := []unibox.NeededSecret{}
			for _, l := range missingOf[name] {
				switch {
				case !store && l.Offered:
					later(l.Service)
				case !store:
				case l.Offered:
					choice, err := o.askPick(fmt.Sprintf("The %s token of env %s", l.Service, name), cmp.Or(l.Description, "optional: the env's sandboxes work without it"), []pick{{"skip", "Skip (set it later if needed)"}, {"now", "Set it now"}}, "skip")
					if err != nil {
						return err
					}
					if choice == "skip" {
						later(l.Service)
						continue
					}
					kept = append(kept, l)
				default:
					kept = append(kept, l)
				}
			}
			if !store && slices.ContainsFunc(missingOf[name], func(l unibox.NeededSecret) bool { return !l.Offered }) {
				fmt.Fprintf(o.log, "  later: unibox secret set -e %s\n", name)
			}
			if len(kept) == 0 {
				continue
			}
			// Named, as secret set alone leaves the optional ones out.
			step := []string{"secret", "set", "-e", name}
			steps := [][]string{step}
			for _, l := range kept {
				steps[0] = append(steps[0], l.Service)
			}
			if own {
				steps = nil
				for _, l := range kept {
					steps = append(steps, []string{"secret", "set", l.Service, "--scope", "env", "-e", name})
				}
			}
			for i, step := range steps {
				if own {
					l := kept[i]
					fmt.Fprintf(o.log, "%s of env %s: %s\n", l.Service, name, cmp.Or(l.Description, "the token for "+l.Service))
				}
				if err = o.runStep(cmd, step...); err != nil {
					if missing, ok := errors.AsType[tokenNotStored](err); ok {
						return fmt.Errorf("%w; run unibox init again to go on where you left off, or unibox secret to set the tokens still missing", missing.err)
					}
					return err
				}
			}
		}
	}

	o.walkStep(5, "Sandboxes")
	state, err := o.paths.ReadState()
	if err != nil {
		return err
	}
	for _, env := range envs {
		sandbox := env.SandboxName()
		if b, ok := state.Sandboxes[sandbox]; ok && b.State != "creating" {
			fmt.Fprintf(o.log, "  sandbox %s is there\n", sandbox)
		} else if create, err := o.askYes(fmt.Sprintf("Create sandbox %s of env %s now? sbx shows what it makes and asks to approve it", sandbox, env.Name), true); err != nil {
			return err
		} else if create {
			if err = o.runStep(cmd, "sandbox", "create", "-e", env.Name); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(o.log, "  unibox run creates %s when it first needs it\n", sandbox)
		}
	}
	// What was set up may be what the next commands work in: the env, the
	// default one of several, and its sandbox once it is made. Asked, as
	// a context of another team's would be left; without a terminal only a
	// context not yet set is.
	if len(envs) > 0 {
		use := envs[0].Name
		for _, env := range envs {
			if env.Name == o.defaultEnv() {
				use = env.Name
			}
		}
		set := o.manager.Config.Context == (unibox.Context{})
		target := "env " + use
		if made := o.madeSandbox(use); made != "" {
			target = "sandbox " + made + " (env " + use + ")"
		}
		same := o.defaultEnv() == use && (o.madeSandbox(use) == "" || o.defaultSandbox() == o.madeSandbox(use))
		if o.canAsk() && !same {
			current := "none"
			if s, e := o.defaultSandbox(), o.defaultEnv(); s != "" {
				current = "sandbox " + s + " (env " + e + ")"
			} else if e != "" {
				current = "env " + e
			}
			fmt.Fprintf(o.log, "  the current context is %s\n", current)
			var err error
			if set, err = o.askYes("Use "+target+" as the current context for unibox commands?", true); err != nil {
				return err
			}
		}
		// What commands would take already is only written down, unasked.
		set = set || same
		if set {
			if err := o.useContext("", use); err != nil {
				return err
			}
		}
	}
	fmt.Fprintf(o.log, "\nset up; start a task with unibox run <directory>, unibox run alone for one of no repository, or unibox run --shell for a shell\n")
	return nil
}

// walkEnvs picks the envs the walk sets up: of the files the repository
// holds, those the user picks; with none there, one by hand.
func (o *options) walkEnvs(cmd *cobra.Command, root string, named []string) ([]string, error) {
	ctx := cmd.Context()
	found, err := envFiles(root, named)
	if err != nil {
		fmt.Fprintf(o.log, "  %v\n", err)
	} else if len(found) == 0 {
		fmt.Fprintf(o.log, "  no sbxenv file in %s\n", root)
	}
	if len(found) == 0 {
		name, err := o.walkEnv(cmd)
		return []string{name}, err
	}
	cfg := o.manager.Config
	picked := found
	if len(named) == 0 && len(found) > 1 {
		rels, preset := []string{}, []string{}
		for _, f := range found {
			rels = append(rels, relative(root, f))
			if _, ok := cfg.EnvOf(f); ok {
				preset = append(preset, relative(root, f))
			}
		}
		if len(preset) == 0 {
			preset = rels
		}
		choice, err := o.askChoices("Envs to set up", "The sbxenv files of "+root+"; each becomes an env, named as the file names its sandbox.", rels, preset, func(v []string) error {
			if len(v) == 0 {
				return fmt.Errorf("pick at least one")
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		picked = []string{}
		for _, f := range found {
			if slices.Contains(choice, relative(root, f)) {
				picked = append(picked, f)
			}
		}
	}
	contextBefore := cfg.Context != (unibox.Context{})
	names := []string{}
	for _, f := range picked {
		name, added, err := o.envFor(ctx, root, f, "", "")
		var failure *unibox.Failure
		// Another team's env may take this one's name, and then its
		// sandbox's: each is asked in turn, and the env keeps the answers.
		envName := unibox.EnvNameFor(f)
		if errors.As(err, &failure) && failure.Code == "env_name" {
			why := "Its file's name makes no env name"
			if _, taken := o.manager.Config.Envs[envName]; taken {
				why = "Env " + envName + " names other files"
			}
			envName, err = o.askText("Env name for "+relative(root, f), why+"; what commands call it, as in unibox run -e <name>.", "", func(s string) error {
				if _, taken := o.manager.Config.Envs[s]; taken {
					return fmt.Errorf("env %s exists already", s)
				}
				return unibox.ValidName(s)
			})
			if err == nil {
				name, added, err = o.envFor(ctx, root, f, envName, "")
			}
		}
		if errors.As(err, &failure) && failure.Code == "sandbox_name" && o.canAsk() {
			var sandbox string
			sandbox, err = o.askText("Sandbox name for env "+envName, failure.Message+". The env keeps the name you give.", "", func(s string) error {
				if err := unibox.ValidName(s); err != nil {
					return err
				}
				if other := o.sandboxOwner(s, envName); other != "" {
					return fmt.Errorf("sandbox %s is env %s's", s, other)
				}
				return nil
			})
			if err == nil {
				name, added, err = o.envFor(ctx, root, f, envName, sandbox)
			}
		}
		if err != nil {
			return nil, err
		}
		state := "set up already"
		if added {
			state = "added"
		}
		fmt.Fprintf(o.log, "  env %s, %s: %s\n", name, relative(root, f), state)
		names = append(names, name)
	}
	if len(names) > 1 && !contextBefore {
		options := []pick{}
		for _, name := range names {
			options = append(options, pick{name, name})
		}
		choice, err := o.askPick("Default env", "The env unibox run and the other commands use when not told; unibox context use -e changes it.", options, names[0])
		if err != nil {
			return nil, err
		}
		if err = o.runStep(cmd, "context", "use", "-e", choice); err != nil {
			return nil, err
		}
	}
	return names, nil
}

// walkEnv picks the env the walk sets up away from a repository: one there
// is, or one added from a file named by hand.
func (o *options) walkEnv(cmd *cobra.Command) (string, error) {
	cfg := o.manager.Config
	const another = "\x00add"
	if len(cfg.Envs) > 0 {
		options := []pick{}
		for _, name := range slices.Sorted(maps.Keys(cfg.Envs)) {
			options = append(options, pick{name, name + " (" + strings.Join(cfg.Envs[name].Files, ", ") + ")"})
		}
		options = append(options, pick{another, "another, from an sbxenv file"})
		choice, err := o.askPick("Env to set up", "An env names your team's sbxenv files.", options, cmp.Or(o.defaultEnv(), options[0].value))
		if err != nil || choice != another {
			return choice, err
		}
	}
	file, err := o.askText("sbxenv file", "Your team's file, such as agent-sandboxes/sandboxes/dev.sbxenv.yaml; unibox init in the repository finds them all.", "", func(s string) error {
		path, err := unibox.ExpandPath(s)
		if err != nil {
			return err
		}
		_, err = unibox.ReadSBXEnv([]string{path})
		return err
	})
	if err != nil {
		return "", err
	}
	path, _ := unibox.ExpandPath(file)
	name, err := o.askText("Env name", "What commands call it, as in unibox run -e <name>.", unibox.EnvNameFor(path), func(s string) error {
		if _, taken := o.manager.Config.Envs[s]; taken {
			return fmt.Errorf("env %s exists already", s)
		}
		return unibox.ValidName(s)
	})
	if err != nil {
		return "", err
	}
	return name, o.runStep(cmd, "env", "add", name, path)
}

// runStep runs a command of unibox as the walk's step.
func (o *options) runStep(cmd *cobra.Command, args ...string) error {
	c, rest, err := cmd.Root().Find(args)
	if err != nil {
		return err
	}
	// A command run before as a step keeps the flags it was given then;
	// only unibox's own, such as --yes, are to stay as the user gave them.
	reset := func(f *pflag.Flag) {
		if !f.Changed || cmd.Root().PersistentFlags().Lookup(f.Name) != nil {
			return
		}
		if v, ok := f.Value.(pflag.SliceValue); ok {
			_ = v.Replace(nil)
		} else {
			_ = f.Value.Set(f.DefValue)
		}
		f.Changed = false
	}
	c.LocalFlags().VisitAll(reset)
	c.InheritedFlags().VisitAll(reset)
	if err = c.ParseFlags(rest); err != nil {
		return err
	}
	c.SetContext(cmd.Context())
	return c.RunE(c, c.Flags().Args())
}

// machineQuestions are the person's settings of the whole machine init
// asks before the envs: sbx is set to match each.
var machineQuestions = []settingQuestion{
	{"ssh_agent", "SSH agent in sandboxes", "With it, git over SSH works in a sandbox with no token - a mounted checkout pushes as you do. " + sshAgentRisk, []pick{
		{"no", "No - agents reach git through the services' tokens alone (recommended)"},
		{"yes", "Yes - agents use my SSH agent"},
	}, "no"},
	{"ssh_sandbox", "Editors over SSH", "VS Code, Cursor, Orca and other apps reach a sandbox as ssh <sandbox>.sbx. sbx serves it to your user alone, signed in to Docker, and adds the host entry to your SSH client's configuration. An editor's session is not unibox's: unibox config set stop_idle false keeps a sandbox running for it.", []pick{
		{"yes", "Yes - editors connect over SSH"},
		{"no", "No"},
	}, "yes"},
	{"remember_host_commands", "Host commands", "An env may run commands on this computer, which sbx shows you to approve when a sandbox is created. It can remember an approval and run the same commands again without asking.", []pick{
		{"no", "No - ask each time (recommended)"},
		{"yes", "Yes - remember what I approved"},
	}, "no"},
	// Since sbx 0.51 text an agent copies stays in the sandbox until told
	// otherwise, whatever the agent.
	{"clipboard_text_copy", "Copying text", "Agents copy text, such as a command or a reply, to your clipboard. sbx lets it out of a sandbox only when let to, and then any process in a sandbox can put what you next paste here.", []pick{
		{"yes", "Yes - copy text to my clipboard"},
		{"no", "No - keep it in the sandbox"},
	}, "yes"},
	// sbx serves images from this computer's clipboard to a sandbox only
	// once told to, to any process in it, so whatever the agent.
	{"clipboard_image_paste", "Pasting images", "Agents paste a screenshot with Ctrl+V. sbx hands them images from this computer's clipboard only when let to, and then any process in a sandbox can read an image you copy. Text pastes either way.", []pick{
		{"yes", "Yes - paste images from my clipboard"},
		{"no", "No - text only"},
	}, "yes"},
}

// remoteControlQuestion is asked once an env runs claude.
var remoteControlQuestion = settingQuestion{"claude_remote_control", "Claude remote control", "Claude Code's /remote-control lets claude.ai and the Claude app drive a session in a sandbox. Claude signs that channel in with a session token of its own, not your credentials.", []pick{
	{"yes", "Yes - allow /remote-control"},
	{"no", "No"},
}, "yes"}

// repositorySettings are the settings the team's files of every env init
// may set up from the repository agree on; one they give different
// values is the person's to choose, and said so.
func (o *options) repositorySettings(root string, named []string) (map[string]bool, error) {
	found, err := envFiles(root, named)
	if err != nil {
		// The envs' step says why.
		return nil, nil
	}
	envs := [][]string{}
	for _, f := range found {
		files := []string{f}
		if env, ok := o.manager.Config.EnvOf(f); ok {
			files = o.manager.Config.Envs[env].Files
		}
		envs = append(envs, files)
	}
	team, differ, err := unibox.TeamSettings(envs)
	if err != nil {
		return nil, err
	}
	if len(differ) > 0 {
		fmt.Fprintf(o.log, "  the envs here recommend %s differently; you choose\n", strings.Join(differ, ", "))
	}
	return team, nil
}
