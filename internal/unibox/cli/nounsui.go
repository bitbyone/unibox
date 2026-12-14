package cli

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/tobola/unibox/internal/unibox"
)

// reloadConfig reads the configuration a list's action may have written,
// so the list is drawn from what is now set.
func (o *options) reloadConfig() error {
	cfg, err := o.paths.LoadConfig()
	if err == nil {
		o.manager.Config = cfg
	}
	return err
}

// secretUI is unibox secret at a terminal: the tokens an env needs, each to
// have sbx store. sbx asks for a token on the terminal itself, so storing
// one leaves the list for it.
func (o *options) secretUI(cmd *cobra.Command, envName, sandbox string) error {
	ctx := cmd.Context()
	env, err := o.manager.Config.LoadEnv(envName)
	if err != nil {
		return err
	}
	if err = o.manager.SBX.Available(ctx); err != nil {
		return err
	}
	// The scopes are those of the sandbox the list is for: the one named,
	// else the env's.
	sandbox = cmp.Or(sandbox, env.SandboxName())
	target := []string{"-e", env.Name, "-s", sandbox}
	build := func() (listModel, error) {
		if err := o.reloadConfig(); err != nil {
			return listModel{}, err
		}
		list, err := o.manager.NeededSecrets(ctx, env, sandbox)
		if err != nil {
			return listModel{}, err
		}
		m := listModel{title: "tokens sandbox " + sandbox + " of env " + env.Name + " needs", header: []string{"SERVICE", "STORED", "NEEDED", "FOR", "COMMAND"}, actions: []listAction{
			{key: "enter", name: "set", help: "store"},
			{key: "g", name: "generate", help: "generate a new token"},
			{key: "c", name: "command", help: "store a command for it"},
			{key: "s", name: "scope", help: "change scope"},
		}}
		// Grouped by where each token is kept: not yet, for this sandbox,
		// for its env, or for every env.
		groups := []string{"not stored", "this sandbox", "this env", "every env"}
		rank := func(l unibox.NeededSecret) int {
			switch {
			case !l.Stored:
				return 0
			case l.Scope == "global":
				return 3
			case strings.HasPrefix(l.Scope, "env "):
				return 2
			}
			return 1
		}
		slices.SortStableFunc(list, func(a, b unibox.NeededSecret) int { return cmp.Compare(rank(a), rank(b)) })
		for _, l := range list {
			stored, needed := storedText(l), "yes"
			if l.Optional {
				needed = "optional"
			}
			m.rows = append(m.rows, []string{l.Service, stored, needed, cmp.Or(l.Description, strings.Join(l.Kits, ", "), "the env's bindings"), l.Command})
			m.ids = append(m.ids, l.Service)
			m.group = append(m.group, groups[rank(l)])
			m.wide = append(m.wide, rank(l) == 3)
		}
		m.narrowWhat = "this sandbox and env"
		return m, nil
	}
	act := func(action, service string) (string, error) {
		if action == "scope" {
			return o.moveSecret(cmd, env, sandbox, service, target)
		}
		if action == "command" {
			command, err := o.askText("The command sbx runs on the host for the "+service+" token", "A keychain read, say; it prints the token", "", func(s string) error {
				if strings.TrimSpace(s) == "" {
					return fmt.Errorf("say the command")
				}
				return nil
			})
			if err != nil {
				return "", err
			}
			return o.quietStep(cmd, "secret", "set", service, "--command", command, "-e", env.Name)
		}
		// sbx asks for the value on this terminal; it goes from the
		// keyboard to sbx.
		args := []string{"secret", "set", service, "-e", env.Name}
		if action == "generate" {
			args = append(args, "--generate")
		}
		if err := o.runStep(cmd, args...); err != nil {
			return "", err
		}
		return "", nil
	}
	return o.actList(cmd, build, act)
}

// envUI is unibox env at a terminal: the envs, one of them the default, to
// show, update, create a sandbox from or forget.
func (o *options) envUI(cmd *cobra.Command) error {
	build := func() (listModel, error) {
		if err := o.reloadConfig(); err != nil {
			return listModel{}, err
		}
		cfg := o.manager.Config
		rows, err := o.envRows()
		if err != nil {
			return listModel{}, err
		}
		m := listModel{title: "envs", header: []string{"ENV", "SANDBOX", "FILES", "REPO"}, actions: []listAction{
			{key: "enter", name: "show", help: "show"},
			{key: "m", name: "default", help: "make default", inPlace: true},
			{key: "u", name: "update", help: "update"},
			{key: "b", name: "branch", help: "try a branch"},
			{key: "c", name: "create", help: "create a sandbox"},
			{key: "i", name: "init", help: "init"},
			{key: "d", name: "rm", help: "forget", confirm: "forget env %s? its files and sandboxes stay", confirmName: func(id string) string { return envOfRow(id) }},
		}}
		for _, r := range rows {
			e, s := r.env, r.sandbox
			if !r.made {
				s = portOff.Render(s + " (not made)")
			}
			if r.current {
				e = portOn.Render(e + " (default)")
				if r.made {
					s = portOn.Render(s)
				}
			}
			m.rows = append(m.rows, []string{e, s, strconv.Itoa(len(cfg.Envs[r.env].Files)), envRepoBranchText(cmd.Context(), cfg.Envs[r.env])})
			id := r.env + "/"
			if r.made {
				id += r.sandbox
			}
			m.ids = append(m.ids, id)
		}
		// The sbxenv files of their repositories no env is set up from yet:
		// a branch switched to, or a pull, may have brought them.
		for _, f := range newEnvFiles(cfg) {
			m.rows = append(m.rows, []string{portOff.Render(unibox.EnvNameFor(f.file) + " (not set up)"), "-", "1", portOff.Render(envRepoBranchText(cmd.Context(), cfg.Envs[f.env]))})
			m.ids = append(m.ids, newEnvID+f.file)
		}
		return m, nil
	}
	act := func(action, name string) (string, error) {
		if file, ok := strings.CutPrefix(name, newEnvID); ok {
			if action != "init" {
				return "env " + unibox.EnvNameFor(file) + " is not set up yet; i sets it up", nil
			}
			return "", o.initEnvFile(cmd, file)
		}
		name, sandbox, _ := strings.Cut(name, "/")
		switch action {
		case "init":
			// This env alone, not every env of its repository.
			ec := o.manager.Config.Envs[name]
			more := []string{}
			for _, f := range ec.Files {
				more = append(more, "--file", f)
			}
			return "", o.initIn(cmd, cmp.Or(ec.Repo, filepath.Dir(ec.Files[0])), more...)
		case "show":
			return errListDone, o.runStep(cmd, "env", "show", name)
		case "default":
			if sandbox != "" {
				return o.quietStep(cmd, "context", "use", "-s", sandbox)
			}
			return o.quietStep(cmd, "context", "use", "-e", name)
		case "update":
			// A pull may ask on the terminal.
			return "", o.runStep(cmd, "env", "update", name)
		case "branch":
			// It offers the branches, then asks to recreate; the list then
			// shows the envs on the branch.
			return o.teeStep(cmd, "env", "branch", "-e", name)
		case "create":
			args, err := o.askCreate(name)
			if err != nil {
				return "", err
			}
			return errListDone, o.runStep(cmd, args...)
		case "rm":
			return o.quietStep(cmd, "env", "rm", name)
		}
		return "", nil
	}
	return o.actList(cmd, build, act)
}

// envRow is a row of unibox env: an env and one of its sandboxes, as
// the default is one sandbox, or the sandbox an env with none yet will
// have; current says commands work there when not told.
type envRow struct {
	env, sandbox  string
	made, current bool
}

func (o *options) envRows() ([]envRow, error) {
	cfg := o.manager.Config
	state, err := o.paths.ReadState()
	if err != nil {
		return nil, err
	}
	sandbox, env := o.defaultSandbox(), o.defaultEnv()
	made := map[string][]string{}
	for _, name := range sorted(state.Sandboxes) {
		if b := state.Sandboxes[name]; b.Env != "" {
			made[b.Env] = append(made[b.Env], name)
		}
	}
	out := []envRow{}
	for _, name := range sorted(cfg.Envs) {
		for _, box := range made[name] {
			out = append(out, envRow{name, box, true, box == sandbox})
		}
		if len(made[name]) > 0 {
			continue
		}
		s := "?"
		if loaded, err := cfg.LoadEnv(name); err == nil {
			s = loaded.SandboxName()
		}
		out = append(out, envRow{name, s, false, sandbox == "" && name == env})
	}
	return out, nil
}

// envOfRow is the env of a row of unibox env: <env>/<sandbox>, or the
// sbxenv file no env is set up from.
func envOfRow(id string) string {
	if file, ok := strings.CutPrefix(id, newEnvID); ok {
		return unibox.EnvNameFor(file)
	}
	env, _, _ := strings.Cut(id, "/")
	return env
}

// newEnvID marks a row of an sbxenv file no env is set up from.
const newEnvID = "new:"

type newEnvFile struct{ file, env string }

// newEnvFiles are the sbxenv files in the repositories of the envs set up
// that no env is set up from, each with an env of its repository.
func newEnvFiles(cfg unibox.Config) []newEnvFile {
	out := []newEnvFile{}
	seen := map[string]bool{}
	for _, name := range sorted(cfg.Envs) {
		repo := cfg.Envs[name].Repo
		if repo == "" || seen[repo] {
			continue
		}
		seen[repo] = true
		found, err := unibox.FindSBXEnvs(repo)
		if err != nil {
			continue
		}
		for _, f := range found {
			if _, ok := cfg.EnvOf(f); !ok {
				out = append(out, newEnvFile{f, name})
			}
		}
	}
	return out
}

// initEnvFile sets up an env from one sbxenv file, as unibox init --file
// does.
func (o *options) initEnvFile(cmd *cobra.Command, file string) error {
	return o.initIn(cmd, unibox.RepoRoot(cmd.Context(), filepath.Dir(file)), "--file", file)
}

// initIn runs unibox init in a repository; envs it sets up in a worktree of
// a branch tried go back with the others of the checkout.
func (o *options) initIn(cmd *cobra.Command, repo string, more ...string) error {
	if err := o.runStep(cmd, append([]string{"init", repo}, more...)...); err != nil {
		return err
	}
	cfg, err := o.paths.LoadConfig()
	if err != nil {
		return err
	}
	var tried *unibox.EnvTry
	for _, ec := range cfg.Envs {
		if ec.Repo == repo && ec.Trying != nil {
			tried = ec.Trying
		}
	}
	if tried == nil {
		return nil
	}
	for name, ec := range cfg.Envs {
		if ec.Repo == repo && ec.Trying == nil {
			ec.Trying = &unibox.EnvTry{Branch: tried.Branch, Repo: tried.Repo, Files: unibox.Retarget(ec.Files, repo, tried.Repo)}
			cfg.Envs[name] = ec
		}
	}
	return o.saveConfig(cfg)
}

// contextUI is unibox context at a terminal: the sandboxes and envs, the
// context's marked, one to pick for it.
func (o *options) contextUI(cmd *cobra.Command) error {
	build := func() (listModel, error) {
		if err := o.reloadConfig(); err != nil {
			return listModel{}, err
		}
		state, err := o.paths.ReadState()
		if err != nil {
			return listModel{}, err
		}
		m := listModel{title: "context: the sandbox commands work in when not told", header: []string{"", "SANDBOX", "ENV"}, actions: []listAction{
			{key: "enter", name: "use", help: "use"},
			{key: "c", name: "clear", help: "clear", any: true},
		}}
		// One row a sandbox, with its env, and one an env whose sandbox is
		// not made yet: picking one picks both.
		current, currentEnv := o.defaultSandbox(), o.manager.Config.Context.Env
		mark := func(on bool, cells ...string) []string {
			if !on {
				return append([]string{" "}, cells...)
			}
			for i := range cells {
				cells[i] = portOn.Render(cells[i])
			}
			return append([]string{portOn.Render("●")}, cells...)
		}
		made := map[string]bool{}
		for _, name := range sorted(state.Sandboxes) {
			env := state.Sandboxes[name].Env
			made[env] = true
			m.rows = append(m.rows, mark(name == current, name, cmp.Or(env, "-")))
			m.ids = append(m.ids, "-s="+name)
		}
		for _, name := range sorted(o.manager.Config.Envs) {
			if made[name] {
				continue
			}
			m.rows = append(m.rows, mark(current == "" && name == currentEnv, portHelp.Render("not made yet"), name))
			m.ids = append(m.ids, "-e="+name)
		}
		return m, nil
	}
	act := func(action, id string) (string, error) {
		if action == "clear" {
			_, err := o.quietStep(cmd, "context", "clear")
			return "context cleared", err
		}
		flag, name, _ := strings.Cut(id, "=")
		if _, err := o.quietStep(cmd, "context", "use", flag, name); err != nil {
			return "", err
		}
		if err := o.reloadConfig(); err != nil {
			return "", err
		}
		return o.contextText(), nil
	}
	return o.actList(cmd, build, act)
}

// varUI is unibox var at a terminal: the args an env asks for, or the
// values for every env with --global or for every env of its repository
// with --env-repo, to set and remove.
func (o *options) varUI(cmd *cobra.Command, envName string, global, envRepo bool) error {
	scope := []string{"-e", envName}
	title := "args env " + envName + " asks for"
	repoKey := ""
	switch {
	case global:
		scope, title = []string{"-g"}, "your values for every env"
	case envRepo:
		var err error
		if repoKey, err = o.manager.Config.EnvRepoOf(envName); err != nil {
			return err
		}
		scope, title = []string{"-e", envName, "--env-repo"}, "your values for every env of "+envRepoText(o.manager.Config.Envs[envName])
	}
	values := map[string]string{}
	build := func() (listModel, error) {
		v, err := o.paths.LoadEnvValues()
		if err != nil {
			return listModel{}, err
		}
		m := listModel{title: title, actions: []listAction{
			{key: "enter", name: "set", help: "set"},
			{key: "a", name: "add", help: "add", any: true},
			{key: "d", name: "rm", help: "remove", confirm: "remove your value of %s?"},
			{key: "s", name: "move", help: "move to another scope"},
		}}
		clear(values)
		if global || envRepo {
			mine := v.Args
			if envRepo {
				mine = v.EnvRepos[repoKey]
			}
			m.header = []string{"NAME", "VALUE"}
			for _, name := range sorted(mine) {
				m.rows = append(m.rows, []string{name, mine[name]})
				m.ids = append(m.ids, name)
				values[name] = mine[name]
			}
			return m, nil
		}
		e, err := o.manager.Config.LoadEnv(envName)
		if err != nil {
			return listModel{}, err
		}
		m.header = []string{"NAME", "VALUE", "FROM", "FOR"}
		mine, ofRepo := v.Envs[e.Name], envRepoValues(v, e)
		// Grouped by where each value is said: for this env, its env
		// repo, every env, or not at all - the env's own default.
		type varRow struct {
			cells       []string
			name, value string
			rank        int
		}
		rows := []varRow{}
		for _, name := range sorted(e.SBX.Args) {
			a := e.SBX.Args[name]
			from, value, rank := portErr.Render("missing"), "", 0
			if s, ok := mine[name]; ok {
				from, value = portOn.Render("yours"), s
			} else if s, ok := ofRepo[name]; ok {
				from, value, rank = "env-repo", s, 1
			} else if s, ok := v.Args[name]; ok {
				from, value, rank = "global", s, 2
			} else if a.Default != nil {
				from, value, rank = "default", *a.Default, 3
			} else if !a.Required {
				from, rank = "optional", 3
			}
			rows = append(rows, varRow{[]string{name, value, from, a.Description}, name, value, rank})
		}
		for _, name := range sorted(mine) {
			if _, ok := e.SBX.Args[name]; !ok {
				rows = append(rows, varRow{[]string{name, mine[name], "undeclared", ""}, name, mine[name], 0})
			}
		}
		slices.SortStableFunc(rows, func(a, b varRow) int { return cmp.Compare(a.rank, b.rank) })
		groups := []string{"this env", "env repo", "every env", "the env's defaults"}
		for _, r := range rows {
			m.rows = append(m.rows, r.cells)
			m.ids = append(m.ids, r.name)
			m.group = append(m.group, groups[r.rank])
			m.wide = append(m.wide, r.rank == 1 || r.rank == 2)
			values[r.name] = r.value
		}
		m.narrowWhat = "this env"
		return m, nil
	}
	act := func(action, name string) (string, error) {
		switch action {
		case "move":
			v, err := o.paths.LoadEnvValues()
			if err != nil {
				return "", err
			}
			if global {
				if _, ok := v.Args[name]; !ok {
					return "", fmt.Errorf("you set no value of %s for every env", name)
				}
				return o.moveStep(cmd, "var", "the value of "+name, name, "", unibox.Scope{})
			}
			from := unibox.Scope{}
			key, _ := o.manager.Config.EnvRepoOf(envName)
			switch _, mine := v.Envs[envName][name]; {
			case mine:
				from = unibox.Scope{Env: envName}
			case key != "" && v.EnvRepos[key][name] != "":
				from = unibox.Scope{Env: envName, EnvRepo: true}
			case v.Args[name] != "":
			default:
				return "", fmt.Errorf("you set no value of %s to move", name)
			}
			return o.moveStep(cmd, "var", "the value of "+name, name, envName, from)
		case "add":
			var err error
			name, err = o.askText("Name", "The arg the value is for", "", func(s string) error { return unibox.ValidArg(s, "") })
			if err != nil {
				return "", err
			}
			fallthrough
		case "set":
			value, err := o.askText("Value of "+name, "Enter keeps what is there", values[name], func(s string) error { return checkArg(name, s) })
			if err != nil {
				return "", err
			}
			return o.quietStep(cmd, append([]string{"var", "set", name, value}, scope...)...)
		case "rm":
			return o.quietStep(cmd, append([]string{"var", "rm", name}, scope...)...)
		}
		return "", nil
	}
	return o.actList(cmd, build, act)
}

// askCreate asks what a new sandbox of an env is called and what of the
// machine it gets beyond what the env's sandboxes get, as the arguments of
// unibox sandbox create.
func (o *options) askCreate(envName string) ([]string, error) {
	e, err := o.manager.Config.LoadEnv(envName)
	if err != nil {
		return nil, err
	}
	values, err := o.manager.Paths.LoadEnvValues()
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	if state, err := o.manager.Paths.ReadState(); err == nil {
		for name := range state.Sandboxes {
			taken[name] = true
		}
	}
	preset := e.SandboxName()
	for i := 2; taken[preset]; i++ {
		preset = fmt.Sprintf("%s-%d", e.SandboxName(), i)
	}
	name, err := o.askText("Sandbox name", "", preset, func(s string) error {
		if taken[s] {
			return fmt.Errorf("sandbox %s exists already", s)
		}
		return unibox.ValidName(s)
	})
	if err != nil {
		return nil, err
	}
	args := []string{"sandbox", "create", name, "-e", envName}
	env := values.ResourcesFor(e, "")
	for _, r := range unibox.ResourceNames {
		v, err := o.askText(r, "empty keeps the env's: "+cmp.Or(env.Get(r), "as the env's files say"), "", func(s string) error {
			if s == "" {
				return nil
			}
			return unibox.ValidResource(r, s)
		})
		if err != nil {
			return nil, err
		}
		if v != "" {
			args = append(args, "--"+r, v)
		}
	}
	return args, nil
}

// moveSecret moves a token between the scopes a sandbox takes it from:
// the global one sbx keeps, its env's own, or its own. One moved to a
// scope of its own is typed into the keychain or read by a command; one
// moved back to the global is asked for when sbx has none.
func (o *options) moveSecret(cmd *cobra.Command, env unibox.Env, sandbox, service string, target []string) (string, error) {
	cfg := o.manager.Config
	current := "global"
	if _, ok := cfg.OwnSecret(unibox.SecretScope{Sandbox: sandbox}, service); ok {
		current = "sandbox"
	} else if _, ok := cfg.OwnSecret(unibox.SecretScope{Env: env.Name}, service); ok {
		current = "env"
	}
	picks := []pick{}
	for _, p := range []pick{
		{"global", "global: the one sbx keeps for every sandbox"},
		{"env", "env " + env.Name + ": its sandboxes' own"},
		{"sandbox", "sandbox " + sandbox + ": its own, over its env's"},
	} {
		if p.value != current {
			picks = append(picks, p)
		}
	}
	to, err := o.askPick("Where sandbox "+sandbox+" takes the "+service+" token from", "Now: "+current, picks, picks[0].value)
	if err != nil {
		return "", err
	}
	scopeArgs := func(scope string) []string { return append([]string{"--scope", scope}, target...) }
	if to == "global" {
		if _, err := o.quietStep(cmd, append([]string{"secret", "rm", service}, scopeArgs(current)...)...); err != nil {
			return "", err
		}
		secrets, err := o.manager.SBX.Secrets(cmd.Context())
		if err != nil {
			return "", err
		}
		if _, own := cfg.OwnSecret(unibox.SecretScope{}, service); own || slices.ContainsFunc(secrets, func(s unibox.Secret) bool { return s.Scope == "global" && s.Name == service }) {
			return "sandbox " + sandbox + " takes the global " + service + " token", nil
		}
		// None to fall back on: sbx asks for it now.
		if err := o.runStep(cmd, append([]string{"secret", "set", service}, target...)...); err != nil {
			return "", err
		}
		return "", nil
	}
	if err := o.setInScope(cmd, env, sandbox, service, to); err != nil {
		return "", err
	}
	if current != "global" {
		// Moved, not copied: the scope it came from takes the one over it.
		if _, err := o.quietStep(cmd, append([]string{"secret", "rm", service}, scopeArgs(current)...)...); err != nil {
			return "", err
		}
	}
	return "", nil
}

// setInScope keeps a token of an env's or a sandbox's own, typed into the
// keychain or read by a command, as the person picks.
func (o *options) setInScope(cmd *cobra.Command, env unibox.Env, sandbox, service, scope string) error {
	picks := []pick{{"keychain", "typed in; it goes into " + unibox.KeychainName()}}
	gh, signedIn := unibox.GHLoginWay(cmd.Context(), service)
	if signedIn {
		picks = append(picks, pick{"gh", "your gh login; sbx runs gh auth token for it"})
	}
	target := unibox.SecretScope{Env: env.Name}
	if scope == "sandbox" {
		target = unibox.SecretScope{Sandbox: sandbox}
	}
	for _, w := range o.manager.Config.SameServiceWays(target, service) {
		picks = append(picks, pick{"same:" + w.ID, "the same as the " + w.ID + " token"})
	}
	for _, from := range o.manager.Config.SharableSecrets(target, service) {
		picks = append(picks, pick{"same:" + strings.Replace(from.String(), " ", ":", 1), "the same as " + from.String() + "'s"})
	}
	picks = append(picks, pick{"command", "another command on this machine that prints it"})
	// The question starts on the way the team recommends, where it is
	// offered.
	preset := "keychain"
	guides, err := unibox.TokenGuides(env.Config.Files)
	if err != nil {
		return err
	}
	if r := guides[service].Recommended; r != "" {
		value := map[string]string{"token": "keychain", "generate": "keychain", "gh": "gh"}[r]
		if value == "" {
			value = "same:" + r
		}
		for i, p := range picks {
			if p.value == value {
				preset = value
				picks[i].label += " (recommended)"
			}
		}
	}
	how, err := o.askPick("How the "+service+" token of "+scope+" "+map[string]string{"env": env.Name, "sandbox": sandbox}[scope]+" is kept", "", picks, preset)
	if err != nil {
		return err
	}
	args := []string{"secret", "set", service, "--scope", scope, "-e", env.Name, "-s", sandbox}
	switch {
	case strings.HasPrefix(how, "same:"):
		args = append(args, "--same-as", strings.TrimPrefix(how, "same:"))
	case how == "keychain":
		args = append(args, "--typed")
	case how == "gh":
		fmt.Fprintf(o.log, "  %s\n", gh.Hint)
		args = append(args, "--command", gh.Run)
	case how == "command":
		command, err := o.askText("The command sbx runs on the host for the "+service+" token", "A keychain read, say; it prints the token", "", func(s string) error {
			if strings.TrimSpace(s) == "" {
				return fmt.Errorf("say the command")
			}
			return nil
		})
		if err != nil {
			return err
		}
		args = append(args, "--command", command)
	}
	// The keychain's program asks on the terminal, so the step has it.
	return o.runStep(cmd, args...)
}
