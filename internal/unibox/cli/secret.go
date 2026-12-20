package cli

import (
	"cmp"
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
)

// secretCommand shows and stores the tokens an env's sandboxes use. They
// are sbx's secrets: unibox reads which are stored, never a value, and has
// sbx ask for a missing one on the person's own terminal.
func (o *options) secretCommand() *cobra.Command {
	var envFlag, sandboxFlag string
	c := &cobra.Command{Use: "secret", Short: "The tokens an env's sandboxes use, kept by sbx", Long: `An env's kits declare the services they take a token for, and its
bindings name the hosts each token may reach. The tokens are sbx's secrets,
stored once on this machine and used by every sandbox that needs them; the
proxy puts them into requests, so none enters a sandbox.

ls lists them and whether sbx has each. set has sbx ask for the missing
ones on this terminal - the value goes from the keyboard to sbx, never
through unibox - or with --command stores a command sbx runs on the host
for it, a keychain read say. Before sbx asks, set offers to open the page
where a new token is made, when it knows one: GitHub's for github and
copilot, and what the team names under secrets: in its unibox.yaml files;
--generate opens it without asking.

A token is the env's own unless --scope says otherwise: its sandboxes'
alone; global keeps one for every env, sandbox one sandbox (-s) its own
over its env's. With no keychain, or piped in, it is kept globally. rm
with no --scope forgets the env's own where it keeps one, else the global
one. Typed in, unibox has the system's keychain ask for it and keep it -
security on macOS, secret-tool on Linux, PowerShell on Windows - and sbx
reads it from there at every start; --command gives a command of yours
instead. A global token is kept so too, and unibox gives it to sbx again
whenever sbx lacks it, as a reinstalled sbx does; without a keychain, or
piped in, sbx keeps it itself. --stdin keeps the one token piped in in
the keychain, for whichever scope, asking nothing: what a program that
hands out tokens, such as a uniflow worker, uses. Kept anew, a token is
given to sbx anew, which otherwise holds on to the value it read. Set
where an env or a sandbox keeps one of its own, which its sandboxes take
over it, set offers to drop that one. rm --scope gives the scope the token over it again. Alone at a
terminal, s in the list moves a token between the scopes.`, Example: `  unibox secret ls -e dev
  unibox secret set -e dev
  unibox secret set github -s personal --scope sandbox
  unibox secret rm github -s personal --scope sandbox
  unibox secret set copilot --generate
  unibox secret set copilot --command 'security find-generic-password -s copilot -w'
  security find-generic-password -s artifactory -w | unibox secret set artifactory
  printf '%s' "$TOKEN" | unibox secret set github -e dev --stdin`}
	c.PersistentFlags().StringVarP(&envFlag, "env", "e", "", "Env (default: UNIBOX_ENV, the context's, or the only one)")
	c.PersistentFlags().StringVarP(&sandboxFlag, "sandbox", "s", "", "Sandbox whose tokens to show or keep (default: UNIBOX_SANDBOX or the context's, when of the env, else the env's)")
	needed := func(cmd *cobra.Command) (unibox.Env, []unibox.NeededSecret, error) {
		name, err := o.secretEnv(envFlag, sandboxFlag)
		if err != nil {
			return unibox.Env{}, nil, err
		}
		env, err := o.manager.Config.LoadEnv(name)
		if err != nil {
			return env, nil, err
		}
		if err = o.manager.SBX.Available(cmd.Context()); err != nil {
			return env, nil, err
		}
		var l []unibox.NeededSecret
		err = o.waiting("reading the kits of env "+env.Name, func() (err error) {
			l, err = o.manager.NeededSecrets(cmd.Context(), env, o.secretSandbox(env, sandboxFlag))
			return err
		})
		return env, l, err
	}
	var overview bool
	ls := &cobra.Command{Use: "ls", Args: cobra.NoArgs, Short: "List the tokens an env needs and whether sbx has each, or with --all every token kept", RunE: func(cmd *cobra.Command, args []string) error {
		if overview {
			if envFlag != "" || sandboxFlag != "" {
				return fmt.Errorf("--all lists every env's and sandbox's tokens; leave out -e and -s")
			}
			return o.secretOverview(cmd)
		}
		env, list, err := needed(cmd)
		if err != nil {
			return err
		}
		if o.json {
			return o.write(map[string]any{"api_version": api.Version, "env": env.Name, "sandbox": o.secretSandbox(env, sandboxFlag), "secrets": list})
		}
		if len(list) == 0 {
			fmt.Fprintf(o.output, "env %s needs no token\n", env.Name)
			return nil
		}
		w := tabwriter.NewWriter(o.output, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "SERVICE\tSTORED\tNEEDED\tFOR\tCOMMAND")
		for _, l := range list {
			stored, needed := storedText(l), "yes"
			if l.Optional {
				needed = "optional"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", l.Service, stored, needed, cmp.Or(l.Description, strings.Join(l.Kits, ", "), "the env's bindings"), l.Command)
		}
		return w.Flush()
	}}
	ls.Flags().BoolVarP(&overview, "all", "a", false, "Every token kept, global, an env's or a sandbox's, and the sandboxes that take each")
	c.AddCommand(ls)
	var command, scopeFlag, sameAs string
	var all, generate, envOnly, typed, stdin bool
	set := &cobra.Command{Use: "set [service...]", Short: "Have sbx store the tokens an env lacks, or those named", RunE: func(cmd *cobra.Command, args []string) error {
		env, list, err := needed(cmd)
		if err != nil {
			return err
		}
		services := args
		if len(services) == 0 {
			for _, l := range list {
				if !l.Stored && (!l.Optional || all) {
					services = append(services, l.Service)
				}
			}
			if len(services) == 0 {
				return o.success(fmt.Sprintf("sbx has every token env %s needs", env.Name))
			}
		}
		scope, err := o.secretScope(env, scopeFlag, envOnly, o.secretSandbox(env, sandboxFlag))
		if err != nil {
			return err
		}
		if stdin {
			switch {
			case len(args) != 1:
				return fmt.Errorf("--stdin keeps one service's token; name the service")
			case command != "" || generate || sameAs != "":
				return fmt.Errorf("--stdin keeps the token piped in; leave out --command, --generate and --same-as")
			}
			return o.keepPipedSecret(cmd, env, scope, args[0])
		}
		// The env's own unless said otherwise. With no keychain to keep it
		// in, or no terminal to type it into, sbx keeps it for every env.
		if !cmd.Flags().Changed("scope") && !envOnly && command == "" && sameAs == "" && (!o.canAsk() || o.paths.KeychainWorks(cmd.Context()) != nil) {
			scope = unibox.SecretScope{}
			fmt.Fprintf(o.log, "no keychain here to keep it for env %s alone; sbx keeps it for every env\n", env.Name)
		}
		if sameAs != "" {
			if len(args) != 1 {
				return fmt.Errorf("--same-as keeps one service's token; name the service")
			}
			return o.keepSameAs(cmd, env, scope, args[0], sameAs)
		}
		if scope != (unibox.SecretScope{}) {
			if command != "" && len(services) != 1 {
				return fmt.Errorf("--command keeps one service's token; name the service")
			}
			for _, service := range services {
				if i := slices.IndexFunc(list, func(l unibox.NeededSecret) bool { return l.Service == service }); i >= 0 && command == "" && len(services) > 1 {
					fmt.Fprintf(o.log, "%s: %s\n", service, cmp.Or(list[i].Description, "the token for "+service))
				}
				if err := o.setOwnSecret(cmd, env, scope, service, command, generate, typed); err != nil {
					return err
				}
			}
			return nil
		}
		if command != "" && len(services) != 1 {
			return fmt.Errorf("--command stores one service's token; name the service")
		}
		if command != "" && generate {
			return fmt.Errorf("--generate makes a token to type in, --command has sbx run one; give one of them")
		}
		// Away from a terminal sbx reads the value from stdin, which holds
		// one.
		if command == "" && !o.canAsk() && len(services) != 1 {
			return fmt.Errorf("sbx asks for each token on a terminal; run this in one, or pipe one service's token in")
		}
		if generate && !o.canAsk() {
			return fmt.Errorf("--generate opens the page where the token is made, then sbx asks for it; run this at a terminal, or pipe the token in without --generate")
		}
		// A global token typed in is kept in the keychain, as an env's is,
		// and one read by a command in config.yaml: unibox gives either to
		// sbx again whenever sbx lacks it. Without a keychain, or piped in,
		// sbx keeps it itself.
		if command != "" || o.canAsk() && o.paths.KeychainWorks(cmd.Context()) == nil {
			for _, service := range services {
				if i := slices.IndexFunc(list, func(l unibox.NeededSecret) bool { return l.Service == service }); i < 0 {
					fmt.Fprintf(o.log, "env %s does not ask for %s; it is kept all the same\n", env.Name, service)
				} else if command == "" {
					fmt.Fprintf(o.log, "%s: %s\n", service, cmp.Or(list[i].Description, "the token for "+service))
				}
				if err := o.setOwnSecret(cmd, env, scope, service, command, generate, typed); err != nil {
					return err
				}
			}
			return nil
		}
		guides, err := unibox.TokenGuides(env.Config.Files)
		if err != nil {
			return err
		}
		stored := []string{}
		for _, service := range services {
			if !unibox.ValidSecretName(service) {
				return fmt.Errorf("%q is no service name sbx takes; use letters, digits and dashes", service)
			}
			guide := guides[service]
			i := slices.IndexFunc(list, func(l unibox.NeededSecret) bool { return l.Service == service })
			if i < 0 {
				fmt.Fprintf(o.log, "env %s does not ask for %s; it is stored all the same\n", env.Name, service)
			} else if o.canAsk() && command == "" {
				fmt.Fprintf(o.log, "%s: %s\n", service, cmp.Or(list[i].Description, "the token for "+service))
			}
			var way unibox.TokenWay
			if command == "" && o.canAsk() {
				if way, err = o.offerTokenPage(cmd.Context(), service, guide, generate, typed, nil); err != nil {
					return err
				}
			}
			if way.Agent {
				// Nothing is stored: the agent signs in, and sbx keeps that.
				continue
			}
			run := cmp.Or(way.Run, command)
			set := func() error {
				return o.manager.SBX.SecretSet(cmd.Context(), service, run, o.input, o.output, o.log)
			}
			switch {
			case guide.Custom != nil:
				// Kept for every sandbox, a custom secret the team declares
				// is sbx's own, which it asks for as for a service's.
				set = func() error {
					return o.manager.SBX.SecretSetCustom(cmd.Context(), service, *guide.Custom, run, o.input, o.output, o.log)
				}
			case way.SignIn:
				set = func() error { return o.manager.SBX.SecretSignIn(cmd.Context(), service, o.input, o.output, o.log) }
			}
			if err := set(); err != nil {
				return tokenNotStored{err}
			}
			stored = append(stored, service)
		}
		if len(stored) == 0 {
			return o.success("sbx stored no token; the agents sign in themselves when they first start")
		}
		return o.success(fmt.Sprintf("sbx has stored %s", strings.Join(stored, ", ")))
	}}
	set.Flags().StringVar(&command, "command", "", "A command sbx runs on the host for the token, instead of asking for it")
	set.Flags().BoolVar(&all, "all", false, "Ask for the optional tokens too")
	set.Flags().BoolVarP(&generate, "generate", "g", false, "Open the page where a new token is made, then ask for it")
	set.Flags().BoolVar(&stdin, "stdin", false, "Keep the token piped in in the keychain, for the scope, asking nothing")
	set.Flags().StringVar(&scopeFlag, "scope", "env", "env, the env's sandboxes' own; global, kept for every env; sandbox, one sandbox's own (-s)")
	set.Flags().BoolVar(&envOnly, "env-only", false, "The same as --scope env")
	_ = set.Flags().MarkHidden("env-only")
	// Said by a list that has asked already whether the token is typed in
	// or read from gh: only the ways a token typed in is made are offered.
	set.Flags().BoolVar(&typed, "typed", false, "Offer only the ways of a token typed in")
	_ = set.Flags().MarkHidden("typed")
	// Said by a list that has asked already which scope's token to take
	// the same as, as env:<name> or sandbox:<name>.
	set.Flags().StringVar(&sameAs, "same-as", "", "Keep the same token as another env's or sandbox's, env:<name> or sandbox:<name>, or as another service's, such as copilot")
	_ = set.Flags().MarkHidden("same-as")
	c.AddCommand(set)
	var rmEnvOnly bool
	var rmScope string
	rm := &cobra.Command{Use: "rm service...", Args: cobra.MinimumNArgs(1), Short: "Forget a token: the env's own where it keeps one, else the global one, or a scope's", RunE: func(cmd *cobra.Command, args []string) error {
		env, _, err := needed(cmd)
		if err != nil {
			return err
		}
		// Unsaid, each token goes from where the env takes it: its own
		// where it keeps one, else the global one.
		if !cmd.Flags().Changed("scope") && !rmEnvOnly {
			own := unibox.SecretScope{Env: env.Name}
			rest := []string{}
			for _, service := range args {
				if _, ok := o.manager.Config.OwnSecret(own, service); !ok {
					rest = append(rest, service)
					continue
				}
				if err := o.manager.RemoveOwnSecret(cmd.Context(), own, env.Name, service); err != nil {
					return err
				}
				fmt.Fprintf(o.log, "env %s forgot its %s token; its sandboxes take the global one, if there is one\n", env.Name, service)
			}
			if len(rest) == 0 {
				return nil
			}
			args = rest
		}
		scope, err := o.secretScope(env, rmScope, rmEnvOnly, o.secretSandbox(env, sandboxFlag))
		if err != nil {
			return err
		}
		if scope != (unibox.SecretScope{}) {
			for _, service := range args {
				if err := o.manager.RemoveOwnSecret(cmd.Context(), scope, env.Name, service); err != nil {
					return err
				}
			}
			over := "global"
			if scope.Sandbox != "" && len(env.Config.Secrets) > 0 {
				over = "env's or the global"
			}
			return o.success(fmt.Sprintf("%s takes the %s %s token again", scope, over, strings.Join(args, ", ")))
		}
		// The person's own global token goes from the keychain, and from
		// sbx and every sandbox; then whatever sbx keeps of its own.
		removed := []string{}
		for _, service := range args {
			if _, ok := o.manager.Config.OwnSecret(scope, service); ok {
				if err := o.manager.RemoveOwnSecret(cmd.Context(), scope, env.Name, service); err != nil {
					return err
				}
				removed = append(removed, service)
			}
		}
		secrets, err := o.manager.SBX.Secrets(cmd.Context())
		if err != nil {
			return err
		}
		guides, err := unibox.TokenGuides(env.Config.Files)
		if err != nil {
			return err
		}
		for _, service := range args {
			for _, s := range secrets {
				if c := guides[service].Custom; c != nil {
					if s.Scope != "global" || s.Type != "custom" || s.Placeholder != c.Placeholder {
						continue
					}
					if err := o.manager.SBX.SecretRemove(cmd.Context(), "", c.Placeholder); err != nil {
						return err
					}
					removed = append(removed, service)
					continue
				}
				if s.Scope != "global" || s.Type == "custom" || s.Name != service {
					continue
				}
				if err := o.manager.SBX.SecretRemove(cmd.Context(), service, ""); err != nil {
					return err
				}
				removed = append(removed, service)
			}
		}
		if len(removed) == 0 {
			return o.success("sbx has no global token of " + strings.Join(args, ", "))
		}
		return o.success("sbx forgot the tokens of " + strings.Join(slices.Compact(removed), ", "))
	}}
	rm.Flags().StringVar(&rmScope, "scope", "global", "global, kept for every env; env or sandbox (-s), the token kept for them, which then take the one over them (default: the env's own where it keeps one, else global)")
	rm.Flags().BoolVar(&rmEnvOnly, "env-only", false, "The same as --scope env")
	_ = rm.Flags().MarkHidden("env-only")
	c.AddCommand(rm)
	c.Args = cobra.NoArgs
	c.Flags().BoolVarP(&overview, "all", "a", false, "Every token kept, global, an env's or a sandbox's, and the sandboxes that take each")
	c.RunE = func(cmd *cobra.Command, args []string) error {
		if overview {
			if envFlag != "" || sandboxFlag != "" {
				return fmt.Errorf("--all lists every env's and sandbox's tokens; leave out -e and -s")
			}
			if !o.interactive || o.json {
				return o.runStep(cmd, "secret", "ls", "--all")
			}
			return o.secretAllUI(cmd)
		}
		ls := func() error { return o.runStep(cmd, append([]string{"secret", "ls"}, envArgs(envFlag)...)...) }
		if !o.interactive || o.json {
			return ls()
		}
		name, err := o.secretEnv(envFlag, sandboxFlag)
		if err != nil {
			return err
		}
		env, err := o.manager.Config.LoadEnv(name)
		if err != nil {
			return err
		}
		// A tab for each sandbox of an env, as the tokens of one are its
		// own over its env's and the global ones.
		tabs := o.pairTabs(false)
		start := name + "/" + o.secretSandbox(env, sandboxFlag)
		if !slices.Contains(tabs.ids, start) {
			start = name + "/"
		}
		return o.inTabs(tabs, start, "tokens", func(id string) error {
			name, sandbox, _ := strings.Cut(id, "/")
			if sandbox == "" {
				if env, err := o.manager.Config.LoadEnv(name); err == nil {
					sandbox = env.SandboxName()
				}
			}
			return o.secretUI(cmd, name, sandbox)
		})
	}
	return c
}

// tokenNotStored is a token sbx did not store, which unibox secret asks
// for again with the others still missing; init says how to go on there.
type tokenNotStored struct{ err error }

func (e tokenNotStored) Error() string {
	return e.err.Error() + "; run unibox secret to set the tokens still missing"
}

func (e tokenNotStored) Unwrap() error { return e.err }

// offerTokenPage asks, before sbx asks for a token, how the person gives
// it: each way the team or unibox knows - a subscription's token a command
// prints, a sign-in sbx does in the browser, a key made on a page - or, for
// a token made one way, whether they have one already. It says whether sbx
// is to sign them in rather than ask for the token. A service with no way
// goes straight to sbx.
func (o *options) offerTokenPage(ctx context.Context, service string, guide unibox.TokenGuide, generate, typed bool, others []unibox.TokenWay) (way unibox.TokenWay, err error) {
	ways := guide.AllWays()
	if gh, ok := unibox.GHLoginWay(ctx, service); ok && !generate && !typed {
		ways = append(ways, gh)
	}
	if !generate && !typed {
		ways = append(ways, others...)
	}
	if len(ways) == 0 {
		if generate {
			return way, fmt.Errorf("unibox knows no way the %s token is made; the env's <env>.unibox.yaml can name one under secrets:", service)
		}
		return way, nil
	}
	picks := []pick{}
	if len(guide.Ways) == 0 && !generate {
		picks = append(picks, pick{"have", "I have a token"})
	}
	for i, w := range ways {
		picks = append(picks, pick{strconv.Itoa(i), w.Name})
	}
	// The question starts on the way the team recommends, where it is
	// offered, and on the first otherwise.
	preset := picks[0].value
	if picks[0].value == "have" && guide.Recommended == "token" {
		picks[0].label += " (recommended)"
	}
	for i, w := range ways {
		if guide.Recommends(w) {
			preset = strconv.Itoa(i)
			picks[len(picks)-len(ways)+i].label += " (recommended)"
		}
	}
	way = ways[0]
	if len(picks) > 1 {
		choice, err := o.askPick("The "+service+" token", guide.Hint, picks, preset)
		if err != nil {
			return way, err
		}
		if choice == "have" {
			// What to paste is said again where sbx asks for it, as the
			// question that said it is gone.
			if guide.Hint != "" {
				fmt.Fprintf(o.log, "  %s\n", guide.Hint)
			}
			return unibox.TokenWay{}, nil
		}
		i, _ := strconv.Atoi(choice)
		way = ways[i]
	}
	if hint := cmp.Or(way.Hint, guide.Hint); hint != "" {
		fmt.Fprintf(o.log, "  %s\n", hint)
	}
	switch {
	case way.SignIn, way.Agent, way.Run != "", way.Keep != nil:
		return way, nil
	case way.Command != "":
		// unibox runs nothing for a token: what the command prints is the
		// person's to paste, and goes to sbx alone.
		fmt.Fprintf(o.log, "  run %s in another terminal, then paste the token it prints here\n", way.Command)
	case way.Page != "":
		if err := openPage(way.Page); err != nil {
			fmt.Fprintf(o.log, "  make it at %s, then paste it here\n", way.Page)
		} else {
			fmt.Fprintf(o.log, "  the browser opens %s; make the token there, then paste it here\n", way.Page)
		}
	}
	return way, nil
}

// openPage opens a web address in the person's browser. A browser that
// keeps its opener waiting is left to it after a moment.
func openPage(page string) error {
	name, args := "xdg-open", []string{page}
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		name, args = "rundll32", []string{"url.dll,FileProtocolHandler", page}
	}
	c := exec.Command(name, args...)
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		return nil
	}
}

// secretEnv is the env whose tokens are meant: the one named, else the
// named sandbox's, else the default.
func (o *options) secretEnv(envFlag, sandbox string) (string, error) {
	if envFlag == "" && sandbox != "" {
		if state, err := o.paths.ReadState(); err == nil {
			if b, ok := state.Sandboxes[sandbox]; ok && b.Env != "" {
				return b.Env, nil
			}
		}
	}
	return o.envName(envFlag)
}

// secretSandbox is the sandbox of env whose tokens are meant: the one
// named, else the one chosen to work in - UNIBOX_SANDBOX or the
// context's - when it is of env, else the one env makes.
func (o *options) secretSandbox(env unibox.Env, flag string) string {
	if flag != "" {
		return flag
	}
	if s := o.defaultSandbox(); s != "" && o.sandboxEnv(s) == env.Name {
		return s
	}
	return env.SandboxName()
}

// secretScope reads --scope: where a token is kept.
func (o *options) secretScope(env unibox.Env, flag string, envOnly bool, sandbox string) (unibox.SecretScope, error) {
	if envOnly {
		flag = "env"
	}
	switch flag {
	case "", "global":
		return unibox.SecretScope{}, nil
	case "env":
		return unibox.SecretScope{Env: env.Name}, nil
	case "sandbox":
		return unibox.SecretScope{Sandbox: cmp.Or(sandbox, env.SandboxName())}, nil
	}
	return unibox.SecretScope{}, fmt.Errorf("--scope is global, env or sandbox, not %s", flag)
}

// storedText says where a token an env needs is kept, or that none is.
func storedText(l unibox.NeededSecret) string {
	switch {
	case !l.Stored:
		return "no"
	case l.Own != "":
		return l.Scope + ", " + l.Own
	}
	return l.Scope
}

// setOwnSecret keeps a token of a scope's own: read by the command given,
// or typed into the system's keychain, which its own program asks for on
// this terminal. The page where it is made is offered first, as for a
// global one.
func (o *options) setOwnSecret(cmd *cobra.Command, env unibox.Env, scope unibox.SecretScope, service, command string, generate, typed bool) error {
	ctx := cmd.Context()
	v := unibox.EnvSecret{Command: command}
	if command == "" {
		if !o.canAsk() {
			return fmt.Errorf("the keychain asks for the %s token on a terminal; run this in one, or give --command", service)
		}
		guides, err := unibox.TokenGuides(env.Config.Files)
		if err != nil {
			return err
		}
		others := o.manager.Config.SameServiceWays(scope, service)
		for _, from := range o.manager.Config.SharableSecrets(scope, service) {
			v, _ := o.manager.Config.OwnSecret(from, service)
			others = append(others, unibox.TokenWay{Name: "The same as " + from.String() + "'s", Keep: &v,
				Hint: "read the way " + from.String() + " reads it, kept for this one apart: taken out of either, the other keeps it; set anew for this one, it is its own"})
		}
		way, err := o.offerTokenPage(ctx, service, guides[service], generate, typed, others)
		if err != nil {
			return err
		}
		// A subscription's sign-in sbx keeps for every sandbox alike, so it
		// is done for them all, and said so, rather than refused.
		switch {
		case way.Agent:
			return o.success(fmt.Sprintf("nothing is stored for %s; the agent signs in itself when it first starts, and sbx keeps that for every sandbox", service))
		case way.SignIn:
			fmt.Fprintf(o.log, "sbx keeps the %s sign-in for every sandbox, not for %s alone\n", way.Name, scope)
			if err := o.manager.SBX.SecretSignIn(ctx, service, o.input, o.output, o.log); err != nil {
				return tokenNotStored{err}
			}
			return o.success(fmt.Sprintf("sbx has stored %s for every sandbox", service))
		}
		if way.Run != "" {
			return o.keepOwnSecret(ctx, env, scope, service, unibox.EnvSecret{Command: way.Run})
		}
		if way.Keep != nil {
			return o.keepOwnSecret(ctx, env, scope, service, *way.Keep)
		}
		if err := unibox.KeychainAvailable(); err != nil {
			return err
		}
		item := o.manager.Config.FreeKeychainItem(scope, service)
		whose := "the " + service + " token of " + scope.String()
		if scope == (unibox.SecretScope{}) {
			whose = "the global " + service + " token, for every env"
		}
		fmt.Fprintf(o.log, "%s asks for %s; it goes there, not through unibox\n", unibox.KeychainName(), whose)
		if err := o.paths.KeychainStore(ctx, item, "unibox: the "+service+" token of "+ownerText(scope), o.input, o.output, o.log); err != nil {
			return tokenNotStored{err}
		}
		v = unibox.EnvSecret{Command: o.paths.KeychainCommand(item), Keychain: item}
	}
	return o.keepOwnSecret(ctx, env, scope, service, v)
}

// keepPipedSecret keeps the token piped in in the keychain as the scope's
// own, global included, and has sbx read it from there.
func (o *options) keepPipedSecret(cmd *cobra.Command, env unibox.Env, scope unibox.SecretScope, service string) error {
	if !unibox.ValidSecretName(service) {
		return fmt.Errorf("%q is no service name sbx takes; use letters, digits and dashes", service)
	}
	item := o.manager.Config.FreeKeychainItem(scope, service)
	if err := o.paths.KeychainStoreFrom(cmd.Context(), item, "unibox: the "+service+" token of "+ownerText(scope), o.input); err != nil {
		return tokenNotStored{err}
	}
	return o.keepOwnSecret(cmd.Context(), env, scope, service, unibox.EnvSecret{Command: o.paths.KeychainCommand(item), Keychain: item})
}

// keepSameAs has a scope keep the same token as another env's or
// sandbox's, named as env:<name> or sandbox:<name>, or as another
// service's token it keeps, named by the service.
func (o *options) keepSameAs(cmd *cobra.Command, env unibox.Env, scope unibox.SecretScope, service, from string) error {
	if from == "global" {
		v, ok := o.manager.Config.OwnSecret(unibox.SecretScope{}, service)
		if !ok || scope == (unibox.SecretScope{}) {
			return fmt.Errorf("there is no global %s token of your own to take the same as", service)
		}
		return o.keepOwnSecret(cmd.Context(), env, scope, service, v)
	}
	kind, name, found := strings.Cut(from, ":")
	if !found {
		for _, w := range o.manager.Config.SameServiceWays(scope, service) {
			if w.ID == from {
				return o.keepOwnSecret(cmd.Context(), env, scope, service, *w.Keep)
			}
		}
		return fmt.Errorf("%s keeps no %s token of its own for %s to take the same as", scope, from, service)
	}
	source := map[string]unibox.SecretScope{"env": {Env: name}, "sandbox": {Sandbox: name}}[kind]
	v, ok := o.manager.Config.OwnSecret(source, service)
	if name == "" || !ok {
		return fmt.Errorf("%s keeps no %s token of its own to take the same as", from, service)
	}
	return o.keepOwnSecret(cmd.Context(), env, scope, service, v)
}

// keepOwnSecret has a scope keep its own token as v says, and says so.
func (o *options) keepOwnSecret(ctx context.Context, env unibox.Env, scope unibox.SecretScope, service string, v unibox.EnvSecret) error {
	if err := o.manager.SetOwnSecret(ctx, scope, env.Name, service, v); err != nil {
		return err
	}
	if err := o.dropShadows(ctx, scope, service); err != nil {
		return err
	}
	who := scope.String() + " takes its own"
	if scope == (unibox.SecretScope{}) {
		who = "every env's sandboxes take the"
	}
	if v.Keychain != "" {
		return o.success(fmt.Sprintf("%s %s token, kept in %s", who, service, unibox.KeychainName()))
	}
	return o.success(fmt.Sprintf("%s %s token, which sbx reads with %s", who, service, v.Command))
}

// ownerText is whose a scope's token is, as the keychain and the person
// are told it.
func ownerText(s unibox.SecretScope) string {
	if s == (unibox.SecretScope{}) {
		return "every env"
	}
	return s.String()
}

// dropShadows says which scopes under the one a token was just kept for
// keep one of their own, which their sandboxes take over the new one - an
// env init gave its token, under a global one set anew - and at a terminal
// offers to drop each.
func (o *options) dropShadows(ctx context.Context, scope unibox.SecretScope, service string) error {
	for _, under := range o.manager.ShadowingSecrets(scope, service) {
		over := map[bool]string{true: "global", false: scope.String() + "'s"}[scope == (unibox.SecretScope{})]
		what := fmt.Sprintf("%s has its own %s token, which overrides the %s one you just set", under, service, over)
		rm := "--scope env -e " + under.Env
		envName := under.Env
		if under.Sandbox != "" {
			rm = "--scope sandbox -s " + under.Sandbox
			envName, _ = o.secretEnv("", under.Sandbox)
		}
		if !o.canAsk() {
			fmt.Fprintf(o.log, "%s; unibox secret rm %s %s removes it\n", what, service, rm)
			continue
		}
		drop, err := o.askYes(fmt.Sprintf("%s. Remove %s's own token, so its sandboxes use the %s one?", what, under, over), true)
		if err != nil {
			return err
		}
		if !drop {
			continue
		}
		if err := o.manager.RemoveOwnSecret(ctx, under, envName, service); err != nil {
			return err
		}
		fmt.Fprintf(o.log, "%s's own %s token removed; its sandboxes use the %s one\n", under, service, over)
	}
	return nil
}

// secretOverview lists every token kept, and every one a sandbox needs
// that is kept nowhere, with the sandboxes that take each, so what uses
// what is seen at once.
func (o *options) secretOverview(cmd *cobra.Command) error {
	if err := o.manager.SBX.Available(cmd.Context()); err != nil {
		return err
	}
	var uses []unibox.SecretUse
	var skipped []string
	err := o.waiting("reading every env's kits", func() (err error) {
		uses, skipped, err = o.manager.SecretOverview(cmd.Context())
		return err
	})
	if err != nil {
		return err
	}
	if o.json {
		return o.write(map[string]any{"api_version": api.Version, "secrets": uses, "skipped_envs": skipped})
	}
	for _, e := range skipped {
		fmt.Fprintf(o.log, "env %s is left out: its files cannot be read; unibox doctor says why\n", e)
	}
	if len(uses) == 0 {
		fmt.Fprintln(o.output, "no token is kept, and no sandbox needs one")
		return nil
	}
	w := tabwriter.NewWriter(o.output, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "SERVICE\tSCOPE\tKEPT\tUSED BY\tCOMMAND")
	for _, u := range uses {
		used := strings.Join(u.UsedBy, ", ")
		switch {
		case used == "":
			used = "-"
		case u.Kept == "missing" && u.Needed:
			used += " (needed)"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", u.Service, cmp.Or(u.Scope, "-"), u.Kept, used, u.Command)
	}
	return w.Flush()
}
