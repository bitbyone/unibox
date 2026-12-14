package cli

import (
	"cmp"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
)

// networkCommand is a sandbox's network beyond what its env and sbx's
// defaults say: hosts the person adds or keeps out, kept by unibox, beside
// what the policy refused lately, which shows what the env leaves out.
func (o *options) networkCommand() *cobra.Command {
	c := &cobra.Command{Use: "network", Short: "The hosts a sandbox may reach beyond its env's", Long: `A sandbox reaches the hosts sbx's defaults and its env's kits allow, and
those you add for it here. Yours are kept in config.yaml under the
sandbox's name and applied to it, again after each create, and go when it
is removed. unibox network ls lists them, rules added with sbx itself, and
the hosts the sandbox was refused lately - what its env's files may want
to say. A host is a name, *.name for its subdomains, **.name for any
depth, or name:port.`, Example: "  unibox network allow registry.npmjs.org *.npmjs.org -s dev\n  unibox network allow stun.example.com:3478 --protocol udp\n  unibox network deny ads.example.com\n  unibox network ls --all"}
	var sandbox, protocol, netEnv string
	var all, netEvery bool
	// The scope a rule is said in: -g every sandbox, -e an env's
	// sandboxes, else -s's sandbox, the context's.
	scopeOf := func() (unibox.NetScope, error) {
		switch {
		case netEvery:
			if sandbox != "" || netEnv != "" {
				return unibox.NetScope{}, fmt.Errorf("-g is every sandbox; leave out -s and -e")
			}
			return unibox.NetScope{}, nil
		case netEnv != "":
			if sandbox != "" {
				return unibox.NetScope{}, fmt.Errorf("-e is every sandbox of the env; leave out -s")
			}
			if _, ok := o.manager.Config.Envs[netEnv]; !ok {
				return unibox.NetScope{}, fmt.Errorf("there is no env %s; unibox env ls lists them", netEnv)
			}
			return unibox.NetScope{Env: netEnv}, nil
		}
		name, err := o.sandboxName(sandbox)
		return unibox.NetScope{Sandbox: name}, err
	}
	scopeFlags := func(c *cobra.Command) {
		sandboxFlag(c, &sandbox)
		c.Flags().StringVarP(&netEnv, "env", "e", "", "Say it for every sandbox of this env")
		c.Flags().BoolVarP(&netEvery, "every", "g", false, "Say it for every sandbox")
	}
	rule := func(decision string) *cobra.Command {
		short := "Let a sandbox reach hosts"
		if decision == "deny" {
			short = "Keep a sandbox from hosts, even those its env allows"
		}
		cmd := &cobra.Command{Use: decision + " host...", Args: cobra.MinimumNArgs(1), Short: short, RunE: func(cmd *cobra.Command, args []string) error {
			if err := unibox.ValidHosts(args); err != nil {
				return err
			}
			scope, err := scopeOf()
			if err != nil {
				return err
			}
			applied, err := o.manager.SetNetworkRules(cmd.Context(), scope, decision, protocol, args)
			if err != nil {
				return err
			}
			verb := map[string]string{"allow": "may reach", "deny": "may not reach"}[decision]
			said := fmt.Sprintf("%s %s %s", scope, verb, strings.Join(args, ", "))
			if protocol != "" && protocol != "tcp" {
				said += " over " + protocol
			}
			if applied == 0 && scope.Sandbox != "" {
				said += "; it applies once the sandbox is created"
			}
			return o.success(said)
		}}
		scopeFlags(cmd)
		cmd.Flags().StringVar(&protocol, "protocol", "tcp", "tcp, udp or tcp,udp")
		return cmd
	}
	rm := &cobra.Command{Use: "rm host...", Args: cobra.MinimumNArgs(1), Short: "Take away a rule for hosts", Long: "Take away your rule for the hosts, and one added with sbx itself for the\nsandbox. What the env's kits and sbx's defaults say stays.", RunE: func(cmd *cobra.Command, args []string) error {
		scope, err := scopeOf()
		if err != nil {
			return err
		}
		if _, err := o.manager.RemoveNetworkRules(cmd.Context(), scope, args); err != nil {
			return err
		}
		return o.success(fmt.Sprintf("took the rule for %s away from %s", strings.Join(args, ", "), scope))
	}}
	scopeFlags(rm)
	ls := &cobra.Command{Use: "ls", Args: cobra.NoArgs, Short: "List a sandbox's rules and the hosts it was refused", RunE: func(cmd *cobra.Command, args []string) error {
		name, err := o.sandboxName(sandbox)
		if err != nil {
			return err
		}
		var v unibox.NetworkView
		err = o.waiting("reading the network policy", func() (err error) {
			v, err = o.manager.Network(cmd.Context(), name)
			return err
		})
		if err != nil {
			return err
		}
		if o.json {
			blocked := []api.BlockedHost{}
			for _, b := range v.Blocked {
				blocked = append(blocked, api.BlockedHost(b))
			}
			return o.write(map[string]any{"api_version": api.Version, "sandbox": name, "rules": networkRules(v, true), "blocked": blocked})
		}
		return printNetwork(o.output, name, v, all)
	}}
	sandboxFlag(ls, &sandbox)
	ls.Flags().BoolVar(&all, "all", false, "List the hosts of the env's kits and sbx's defaults too")
	choose := &cobra.Command{Use: "init [" + strings.Join(unibox.NetworkPolicies, "|") + "]", Args: cobra.MaximumNArgs(1), Short: "Choose the network policy every sandbox starts from, once", Long: `sbx creates no sandbox until the network policy every sandbox starts from
is chosen, once on this machine: balanced lets a sandbox reach the AI
services and package registries of typical development, allow-all every
host, deny-all only what the env's kits and your rules allow. At a
terminal unibox asks which; unibox network allow and deny add a
sandbox's own rules to it later.`, Example: "  unibox network init\n  unibox network init balanced", RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		chosen, err := o.manager.SBX.NetworkPolicyChosen(ctx)
		if err != nil {
			return err
		}
		if chosen {
			return fmt.Errorf("sbx's network policy is chosen already; unibox network allow and deny change what a sandbox reaches")
		}
		policy := first(args)
		if policy == "" {
			if !o.canAsk() {
				return unibox.Fail(4, "network_policy", "say which network policy every sandbox starts from: unibox network init %s", strings.Join(unibox.NetworkPolicies, ", "))
			}
			policy, err = o.askPick("The network policy every sandbox starts from", "chosen once; unibox network allow and deny add a sandbox's own rules to it", []pick{
				{"balanced", "balanced - the AI services and package registries of typical development (recommended)"},
				{"allow-all", "allow-all - every host"},
				{"deny-all", "deny-all - only what the env's kits and your rules allow"},
			}, "balanced")
			if err != nil {
				return err
			}
		}
		if err := o.manager.SBX.ChooseNetworkPolicy(ctx, policy); err != nil {
			return err
		}
		return o.success("sbx starts every sandbox from the " + policy + " network policy")
	}}
	mv := o.networkMoveCommand(&sandbox, scopeOf)
	scopeFlags(mv)
	c.AddCommand(ls, rule("allow"), rule("deny"), rm, choose, o.networkExportCommand(), mv)
	c.Args = cobra.NoArgs
	c.RunE = func(cmd *cobra.Command, args []string) error {
		ls.SetContext(cmd.Context())
		if !o.interactive || o.json {
			return ls.RunE(ls, nil)
		}
		name, err := o.sandboxName(sandbox)
		if err != nil {
			return err
		}
		// Your rules for every sandbox, then a tab for each sandbox.
		tabs, boxes := newTabSet(), o.sandboxTabs(false)
		tabs.add("Global", "", false)
		for i, label := range boxes.labels {
			tabs.add(label, boxes.ids[i], i == boxes.mark)
		}
		return o.inTabs(tabs, name, "network", func(id string) error { return o.networkUI(cmd, id) })
	}
	sandboxFlag(c, &sandbox)
	return c
}

// ensureNetworkPolicy has the network policy every sandbox starts from
// chosen before one is created, as sbx creates none without it: asked at a
// terminal, else named as what to run. What sbx cannot say is left to the
// create, which says it.
func (o *options) ensureNetworkPolicy(cmd *cobra.Command) error {
	chosen, err := o.manager.SBX.NetworkPolicyChosen(cmd.Context())
	if err != nil || chosen {
		return nil
	}
	if !o.canAsk() {
		return unibox.Fail(4, "network_policy", "%s", unibox.NetworkPolicyUnchosen)
	}
	return o.runStep(cmd, "network", "init")
}

// networkRules are a view's rules one host to a line: the person's, those
// added outside unibox, and with all the env's and sbx's defaults.
func networkRules(v unibox.NetworkView, all bool) []api.NetworkRule {
	out := []api.NetworkRule{}
	for _, r := range v.Yours {
		scope := map[string]string{unibox.FromYoursSandbox: "sandbox", unibox.FromYours: "env", unibox.FromYoursAll: "every"}[r.From]
		out = append(out, api.NetworkRule{Decision: r.Decision(), Host: r.Host(), Protocol: r.Proto(), From: "yours", Sandbox: "", Applied: r.Applied, Scope: scope})
	}
	for _, r := range v.Others {
		for _, h := range r.Hosts {
			out = append(out, api.NetworkRule{Decision: r.Decision, Host: h, Protocol: protocols(r), From: "sbx", Sandbox: r.Sandbox, Applied: true})
		}
	}
	if !all {
		return out
	}
	for _, h := range v.Env {
		out = append(out, api.NetworkRule{Decision: "allow", Host: h, Protocol: "tcp", From: "env", Applied: true})
	}
	for _, r := range v.Defaults {
		for _, h := range r.Hosts {
			out = append(out, api.NetworkRule{Decision: r.Decision, Host: h, Protocol: protocols(r), From: "default", Applied: true})
		}
	}
	return out
}

func protocols(r unibox.NetworkRule) string {
	return cmp.Or(strings.Join(r.Protocols, ","), "tcp")
}

// fromText says where a rule comes from, for a person.
func fromText(r api.NetworkRule) string {
	switch {
	case r.From == "yours" && !r.Applied:
		return "yours, once created"
	case r.From == "yours" && r.Scope == "env":
		return "yours, the env's sandboxes"
	case r.From == "yours" && r.Scope == "every":
		return "yours, every sandbox"
	case r.From == "sbx" && r.Sandbox == "":
		return "sbx, every sandbox"
	case r.From == "env":
		return "env's kits"
	case r.From == "default":
		return "sbx's defaults"
	}
	return r.From
}

// beyond says what a sandbox reaches besides the rules listed.
func beyond(v unibox.NetworkView) string {
	return fmt.Sprintf("the env's kits allow %d hosts, sbx's defaults %d", len(v.Env), v.DefaultHosts())
}

func printNetwork(out io.Writer, sandbox string, v unibox.NetworkView, all bool) error {
	rules := networkRules(v, all)
	if len(rules) == 0 {
		fmt.Fprintf(out, "sandbox %s has no rules of its own; unibox network allow <host> adds one\n", sandbox)
	} else {
		w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "RULE\tHOST\tPROTOCOL\tFROM")
		for _, r := range rules {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", r.Decision, r.Host, r.Protocol, fromText(r))
		}
		if err := w.Flush(); err != nil {
			return err
		}
	}
	if !all {
		fmt.Fprintf(out, "%s; --all lists them\n", beyond(v))
	}
	if len(v.Blocked) == 0 {
		fmt.Fprintln(out, "\nnothing refused lately")
		if len(rules) > 0 {
			fmt.Fprintln(out, "unibox network export writes your rules for a kit of the env")
		}
		return nil
	}
	fmt.Fprintln(out, "\nrefused lately - what the env may want to allow:")
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "HOST\tTIMES\tLAST")
	for _, b := range v.Blocked {
		fmt.Fprintf(w, "%s\t%d\t%s\n", b.Host, b.Count, ago(b.LastSeen))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(out, "unibox network export writes these and your rules for a kit of the env")
	return nil
}

// ago says how long ago a moment was, roughly.
func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case t.IsZero():
		return "-"
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}
