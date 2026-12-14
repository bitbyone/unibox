package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/tobola/unibox/internal/unibox"
)

// A thing of the person's - a repository, a port, a value, a skill, a
// network rule - is said for one env, every env of its env repo, or every
// env (a rule for one sandbox, its env's sandboxes or every sandbox).
// move takes it from where it is said to another, as the lists' s does,
// so what was allowed in one sandbox becomes every sandbox's in one step.

// moveTargets are the scopes a thing of an env's may move to, as move
// takes them.
var moveTargets = []string{"env", "env-repo", "every"}

// toScope reads where a thing of env moves to.
func (o *options) toScope(env, to string) (unibox.Scope, error) {
	switch to {
	case "env":
		return unibox.Scope{Env: env}, nil
	case "env-repo":
		if _, err := o.manager.Config.EnvRepoOf(env); err != nil {
			return unibox.Scope{}, err
		}
		return unibox.Scope{Env: env, EnvRepo: true}, nil
	case "every":
		return unibox.Scope{}, nil
	}
	return unibox.Scope{}, fmt.Errorf("say where to: env, env-repo or every, not %s", to)
}

// scopeTarget is the move target a scope is.
func scopeTarget(s unibox.Scope) string {
	switch {
	case s.Env == "":
		return "every"
	case s.EnvRepo:
		return "env-repo"
	}
	return "env"
}

// askMove asks where a thing of env said in scope from moves to, and
// gives it as move takes it.
func (o *options) askMove(what, env string, from unibox.Scope) (string, error) {
	picks := []pick{}
	for _, p := range []pick{
		{"env", "env " + env + " alone"},
		{"env-repo", "every env of " + envRepoText(o.manager.Config.Envs[env])},
		{"every", "every env"},
	} {
		if p.value == scopeTarget(from) || p.value == "env-repo" && unibox.EnvRepoKey(o.manager.Config.Envs[env]) == "" {
			continue
		}
		picks = append(picks, p)
	}
	return o.askPick("Move "+what+" to", "now "+o.scopeText(from), picks, picks[len(picks)-1].value)
}

// moveCommand is a noun's move: find names the thing in env and the scope
// it is said in, move moves it, and after brings the running sandboxes the
// wider of the two scopes reaches to it, when the noun is theirs at once.
// --from says the scope instead of find, as a thing said both for the env
// and every env is found where the env reads it, not where it is said too.
func (o *options) moveCommand(envFlag *string, noun string, find func(env unibox.Env, name string) (unibox.Scope, error), move func(name string, from, to unibox.Scope) error, after func(cmd *cobra.Command, wider unibox.Scope)) *cobra.Command {
	var fromFlag string
	c := &cobra.Command{Use: "move name " + strings.Join(moveTargets, "|"), Args: cobra.ExactArgs(2), Short: "Move a " + noun + " of yours to another scope: the env alone, every env of its env repo, or every env", RunE: func(cmd *cobra.Command, args []string) error {
		name, err := o.envName(*envFlag)
		if err != nil {
			return err
		}
		env, err := o.manager.Config.LoadEnv(name)
		if err != nil {
			return err
		}
		var from unibox.Scope
		if fromFlag != "" {
			from, err = o.toScope(name, fromFlag)
		} else {
			from, err = find(env, args[0])
		}
		if err != nil {
			return err
		}
		to, err := o.toScope(name, args[1])
		if err != nil {
			return err
		}
		if from == to {
			return o.success(fmt.Sprintf("%s %s is said %s already", noun, args[0], o.scopeText(to)))
		}
		if err := move(args[0], from, to); err != nil {
			return err
		}
		if after != nil {
			after(cmd, widerScope(from, to))
		}
		return o.success(fmt.Sprintf("%s %s is said %s now", noun, args[0], o.scopeText(to)))
	}}
	c.Flags().StringVar(&fromFlag, "from", "", "Where it is said now: env, env-repo or every (default: where the env reads it)")
	return c
}

// widerScope is the one of two scopes of an env that reaches more envs.
func widerScope(a, b unibox.Scope) unibox.Scope {
	rank := func(s unibox.Scope) int {
		switch {
		case s.Env == "":
			return 2
		case s.EnvRepo:
			return 1
		}
		return 0
	}
	if rank(b) > rank(a) {
		return b
	}
	return a
}

// yoursIn is the scope a thing of the person's is said in, by the layer
// its From names; a team's is not theirs to move.
func yoursIn(noun, name, env, from string) (unibox.Scope, error) {
	if s, ok := unibox.PortScope(env, from); ok {
		return s, nil
	}
	if from == unibox.FromYoursSandbox {
		return unibox.Scope{}, fmt.Errorf("%s %s is said for one sandbox alone; say it for the env with unibox %s install -e", noun, name, noun)
	}
	return unibox.Scope{}, fmt.Errorf("%s %s is the team's, not yours to move", noun, name)
}

func (o *options) repoMoveCommand(envFlag *string) *cobra.Command {
	return o.moveCommand(envFlag, "repository", func(env unibox.Env, name string) (unibox.Scope, error) {
		r, ok := env.Repos[name]
		if !ok {
			return unibox.Scope{}, fmt.Errorf("env %s has no repository %s; unibox repo ls lists them", env.Name, name)
		}
		return yoursIn("repository", name, env.Name, r.From)
	}, func(name string, from, to unibox.Scope) error { return o.manager.MoveRepo(name, from, to) }, nil)
}

func (o *options) portMoveCommand(envFlag *string) *cobra.Command {
	return o.moveCommand(envFlag, "port", func(env unibox.Env, name string) (unibox.Scope, error) {
		p, ok := env.Ports[name]
		if !ok {
			return unibox.Scope{}, fmt.Errorf("env %s has no port %s; unibox port ls lists them", env.Name, name)
		}
		return yoursIn("port", name, env.Name, p.From)
	}, func(name string, from, to unibox.Scope) error { return o.manager.MovePort(name, from, to) }, func(cmd *cobra.Command, wider unibox.Scope) {
		if err := o.manager.SyncScopePorts(cmd.Context(), wider); err != nil {
			fmt.Fprintf(o.log, "warning: %v\n", err)
		}
	})
}

func (o *options) skillMoveCommand(envFlag *string) *cobra.Command {
	return o.moveCommand(envFlag, "skill", func(env unibox.Env, name string) (unibox.Scope, error) {
		s, ok := env.Skills[name]
		if !ok {
			return unibox.Scope{}, fmt.Errorf("env %s has no skill %s; unibox skill ls lists them", env.Name, name)
		}
		// The layer that installs it, where it says only that.
		from := s.From
		if !unibox.IsYours(from) {
			from = s.InstallFrom
		}
		return yoursIn("skill", name, env.Name, from)
	}, func(name string, from, to unibox.Scope) error { return o.manager.MoveSkill(name, from, to) }, o.syncSkillsNow)
}

func (o *options) skillSourceMoveCommand(envFlag *string) *cobra.Command {
	return o.moveCommand(envFlag, "skill source", func(env unibox.Env, name string) (unibox.Scope, error) {
		c := o.manager.Config
		if _, ok := c.Envs[env.Name].SkillSources[name]; ok {
			return unibox.Scope{Env: env.Name}, nil
		}
		if key, err := c.EnvRepoOf(env.Name); err == nil {
			if _, ok := c.EnvRepos[key].SkillSources[name]; ok {
				return unibox.Scope{Env: env.Name, EnvRepo: true}, nil
			}
		}
		if _, ok := c.SkillSources[name]; ok {
			return unibox.Scope{}, nil
		}
		return unibox.Scope{}, fmt.Errorf("you name no skill source %s that env %s reaches", name, env.Name)
	}, func(name string, from, to unibox.Scope) error { return o.manager.MoveSkillSource(name, from, to) }, o.syncSkillsNow)
}

// varMoveCommand moves a value of the person's in vars.toml, where values
// are kept apart from config.yaml.
func (o *options) varMoveCommand(envFlag *string) *cobra.Command {
	return o.moveCommand(envFlag, "value", func(env unibox.Env, name string) (unibox.Scope, error) {
		v, err := o.paths.LoadEnvValues()
		if err != nil {
			return unibox.Scope{}, err
		}
		if _, ok := v.Envs[env.Name][name]; ok {
			return unibox.Scope{Env: env.Name}, nil
		}
		if key, err := o.manager.Config.EnvRepoOf(env.Name); err == nil {
			if _, ok := v.EnvRepos[key][name]; ok {
				return unibox.Scope{Env: env.Name, EnvRepo: true}, nil
			}
		}
		if _, ok := v.Args[name]; ok {
			return unibox.Scope{}, nil
		}
		return unibox.Scope{}, fmt.Errorf("you set no value of %s that env %s takes; unibox var ls lists them", name, env.Name)
	}, func(name string, from, to unibox.Scope) error {
		v, err := o.paths.LoadEnvValues()
		if err != nil {
			return err
		}
		at := func(s unibox.Scope) (map[string]string, func(map[string]string), error) {
			switch {
			case s.Env == "":
				return v.Args, func(m map[string]string) { v.Args = m }, nil
			case s.EnvRepo:
				key, err := o.manager.Config.EnvRepoOf(s.Env)
				if err != nil {
					return nil, nil, err
				}
				return v.EnvRepos[key], func(m map[string]string) { v.EnvRepos[key] = m }, nil
			}
			return v.Envs[s.Env], func(m map[string]string) { v.Envs[s.Env] = m }, nil
		}
		src, setSrc, err := at(from)
		if err != nil {
			return err
		}
		if _, ok := src[name]; !ok {
			return fmt.Errorf("you set no value of %s %s; unibox var ls lists them", name, o.scopeText(from))
		}
		dst, setDst, err := at(to)
		if err != nil {
			return err
		}
		if dst == nil {
			dst = map[string]string{}
		}
		dst[name] = src[name]
		setDst(dst)
		src, setSrc, _ = at(from)
		delete(src, name)
		setSrc(src)
		return o.paths.SaveEnvValues(v)
	}, nil)
}

// netScope reads where a rule moves: the sandbox, its env's sandboxes,
// every sandbox, or an env's or a sandbox named, env:<name> or
// sandbox:<name>.
func (o *options) netScope(sandbox, to string) (unibox.NetScope, error) {
	if kind, name, ok := strings.Cut(to, ":"); ok {
		switch kind {
		case "env":
			if _, known := o.manager.Config.Envs[name]; !known {
				return unibox.NetScope{}, fmt.Errorf("there is no env %s; unibox env ls lists them", name)
			}
			return unibox.NetScope{Env: name}, nil
		case "sandbox":
			return unibox.NetScope{Sandbox: name}, nil
		}
	}
	switch to {
	case "sandbox":
		if sandbox == "" {
			return unibox.NetScope{}, fmt.Errorf("say which sandbox: sandbox:<name>")
		}
		return unibox.NetScope{Sandbox: sandbox}, nil
	case "env":
		if sandbox == "" {
			return unibox.NetScope{}, fmt.Errorf("say which env: env:<name>")
		}
		env := o.sandboxEnv(sandbox)
		if env == "" {
			return unibox.NetScope{}, fmt.Errorf("sandbox %s is of no env of yours, so its rules are its own or every sandbox's", sandbox)
		}
		return unibox.NetScope{Env: env}, nil
	case "every":
		return unibox.NetScope{}, nil
	}
	return unibox.NetScope{}, fmt.Errorf("say where to: sandbox, env or every, not %s", to)
}

func netTarget(s unibox.NetScope) string {
	switch {
	case s.Sandbox != "":
		return "sandbox"
	case s.Env != "":
		return "env"
	}
	return "every"
}

func (o *options) networkMoveCommand(sandboxFlagValue *string, scopeOf func() (unibox.NetScope, error)) *cobra.Command {
	return &cobra.Command{Use: "move host... sandbox|env|every|env:<name>|sandbox:<name>", Args: cobra.MinimumNArgs(2), Short: "Move rules of yours to the sandbox alone, every sandbox of its env, or every sandbox", Long: `Move your rule for each host to another scope. It is the rule a sandbox has
- -s's, the context's - wherever you said it, or with -e or -g the one
you said for an env's sandboxes or every sandbox. It moves to the
sandbox alone, every sandbox of its env, every sandbox, or an env or a
sandbox named, env:<name> or sandbox:<name>.`, Example: "  unibox network move registry.npmjs.org every -s dev\n  unibox network move *.my2n.com env:dev -g", RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := scopeOf()
		if err != nil {
			return err
		}
		hosts, target := args[:len(args)-1], args[len(args)-1]
		name := scope.Sandbox
		to, err := o.netScope(name, target)
		if err != nil {
			return err
		}
		froms := make([]unibox.NetScope, len(hosts))
		for i, host := range hosts {
			froms[i] = scope
			if name != "" {
				var ok bool
				if froms[i], ok = o.manager.ScopeOfRule(name, host); !ok {
					return fmt.Errorf("sandbox %s has no rule of yours for %s; unibox network ls lists them", name, host)
				}
			}
		}
		moved := []string{}
		for i, host := range hosts {
			if froms[i] == to {
				continue
			}
			if _, err := o.manager.MoveNetworkRule(cmd.Context(), froms[i], to, host); err != nil {
				return err
			}
			moved = append(moved, host)
		}
		if len(moved) == 0 {
			return o.success(fmt.Sprintf("%s %s's already", rulesFor(hosts), to))
		}
		return o.success(fmt.Sprintf("%s %s's now", rulesFor(moved), to))
	}}
}

// askNetMove asks where rules of a sandbox's move to, said where froms
// are; where all are said is not offered.
func (o *options) askNetMove(hosts, sandbox string, froms []unibox.NetScope) (string, error) {
	picks := []pick{}
	env := o.sandboxEnv(sandbox)
	same := !slices.ContainsFunc(froms, func(f unibox.NetScope) bool { return f != froms[0] })
	for _, p := range []pick{
		{"sandbox", "sandbox " + sandbox + " alone"},
		{"env", "every sandbox of env " + env},
		{"every", "every sandbox"},
	} {
		if same && p.value == netTarget(froms[0]) || p.value == "env" && env == "" {
			continue
		}
		picks = append(picks, p)
	}
	now := "now said in several places"
	if same {
		now = "now " + froms[0].String() + "'s"
	}
	return o.askPick("Move "+ruleFor(hosts)+" to", now, picks, picks[len(picks)-1].value)
}

// netScopeFlags are the flags of a rule's scope, as allow, deny and rm
// take them.
func netScopeFlags(s unibox.NetScope) []string {
	switch {
	case s.Sandbox != "":
		return []string{"-s", s.Sandbox}
	case s.Env != "":
		return []string{"-e", s.Env}
	}
	return []string{"-g"}
}

// moveStep moves a thing of the person's as a list's s does: on an env's
// tab, to another of the env's scopes; on the Global tab (env ""), to an
// env picked.
func (o *options) moveStep(cmd *cobra.Command, noun, what, name, env string, from unibox.Scope) (string, error) {
	if env == "" {
		picks := []pick{}
		for _, e := range sorted(o.manager.Config.Envs) {
			picks = append(picks, pick{e, "env " + e + " alone"})
		}
		if len(picks) == 0 {
			return "", fmt.Errorf("there is no env to move it to")
		}
		to, err := o.askPick("Move "+what+" to", "now every env's", picks, picks[0].value)
		if err != nil {
			return "", err
		}
		return o.quietStep(cmd, append(strings.Fields(noun), "move", name, "env", "-e", to, "--from", "every")...)
	}
	to, err := o.askMove(what, env, from)
	if err != nil {
		return "", err
	}
	return o.quietStep(cmd, append(strings.Fields(noun), "move", name, to, "-e", env, "--from", scopeTarget(from))...)
}

// rulesFor says the rules for hosts, and is or are after them.
func rulesFor(hosts []string) string {
	if len(hosts) == 1 {
		return "the rule for " + hosts[0] + " is"
	}
	return "the rules for " + strings.Join(hosts, ", ") + " are"
}
