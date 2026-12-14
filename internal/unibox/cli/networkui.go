package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
)

// networkUI is unibox network at a terminal, a tab's: sandbox "" is your
// rules for every sandbox; a sandbox's tab its rules - yours, grouped by
// where you said each, and sbx's - and the hosts it was refused lately,
// read again every few seconds, to allow or deny by a key: any host typed,
// the refused one under the cursor offered. s moves a rule of yours to
// another scope.
func (o *options) networkUI(cmd *cobra.Command, sandbox string) error {
	if sandbox == "" {
		return o.everyNetworkUI(cmd)
	}
	ctx := cmd.Context()
	var rules []api.NetworkRule
	blocked := map[string]bool{}
	var build func() (listModel, error)
	build = func() (listModel, error) {
		if err := o.reloadConfig(); err != nil {
			return listModel{}, err
		}
		v, err := o.manager.Network(ctx, sandbox)
		if err != nil {
			return listModel{}, err
		}
		rules = networkRules(v, false)
		m := listModel{title: "network of sandbox " + sandbox + " - " + beyond(v), header: []string{"RULE", "HOST", "PROTOCOL", "FROM"}, actions: []listAction{
			{key: "a", name: "allow", help: "allow", any: true},
			{key: "n", name: "deny", help: "deny", any: true},
			{key: "s", name: "move", help: "move to another scope"},
			{key: "d", name: "rm", help: "remove", confirm: "take the rule for %s away?"},
			{key: "x", name: "export", help: "write for a kit", any: true},
		}, narrowWhat: "this sandbox"}
		// Grouped from the narrowest: what is said for this sandbox, its
		// env's, every sandbox's, sbx's own, then what it was refused.
		groups := []string{"this sandbox", "this env", "every sandbox", "sbx", "refused"}
		rank := func(r api.NetworkRule) int {
			switch {
			case r.From == "yours" && r.Scope == "env":
				return 1
			case r.From == "yours" && r.Scope == "every":
				return 2
			case r.From != "yours":
				return 3
			}
			return 0
		}
		slices.SortStableFunc(rules, func(a, b api.NetworkRule) int { return rank(a) - rank(b) })
		for _, r := range rules {
			decision := portOn.Render(r.Decision)
			if r.Decision == "deny" {
				decision = portErr.Render(r.Decision)
			}
			m.rows = append(m.rows, []string{decision, r.Host, r.Protocol, fromText(r)})
			m.ids = append(m.ids, r.Host)
			m.group = append(m.group, groups[rank(r)])
			m.wide = append(m.wide, rank(r) == 1 || rank(r) == 2 || r.From == "sbx" && r.Sandbox == "")
		}
		clear(blocked)
		for _, b := range v.Blocked {
			if slices.Contains(m.ids, b.Host) {
				continue
			}
			blocked[b.Host] = true
			m.rows = append(m.rows, []string{portOff.Render("refused"), b.Host, "", portOff.Render(fmt.Sprintf("%d×, %s", b.Count, ago(b.LastSeen)))})
			m.ids = append(m.ids, b.Host)
			m.group = append(m.group, groups[4])
			m.wide = append(m.wide, false)
		}
		// Hosts are refused while the agent works, so the list shows them
		// as they come.
		m.reload = build
		return m, nil
	}
	act := func(action, id string) (string, error) {
		switch action {
		case "allow", "deny":
			// A refused host under the cursor is offered; typing replaces it.
			preset := ""
			if blocked[id] {
				preset = id
			}
			hosts, err := o.askText("Hosts to "+action,
				"Names, *.name for subdomains or name:port, separated by spaces", preset, func(s string) error { return unibox.ValidHosts(strings.Fields(s)) })
			if err != nil || strings.TrimSpace(hosts) == "" {
				return "", err
			}
			protocol, err := o.askChoice("Protocol", "", unibox.Protocols, "tcp", nil)
			if err != nil {
				return "", err
			}
			scope := []string{"-s", sandbox}
			picks := []pick{{"sandbox", "sandbox " + sandbox + " alone"}}
			if env := o.sandboxEnv(sandbox); env != "" {
				picks = append(picks, pick{"env", "every sandbox of env " + env})
			}
			where, err := o.askPick("For which sandboxes", "", append(picks, pick{"every", "every sandbox"}), "sandbox")
			if err != nil {
				return "", err
			}
			switch where {
			case "env":
				scope = []string{"-e", o.sandboxEnv(sandbox)}
			case "every":
				scope = []string{"-g"}
			}
			return o.quietStep(cmd, append(append(append([]string{"network", action}, strings.Fields(hosts)...), scope...), "--protocol", protocol)...)
		case "move":
			from, ok := o.manager.ScopeOfRule(sandbox, id)
			if !ok {
				return "", fmt.Errorf("the rule for %s is not yours; only yours move", id)
			}
			to, err := o.askNetMove(id, sandbox, from)
			if err != nil {
				return "", err
			}
			return o.quietStep(cmd, "network", "move", id, to, "-s", sandbox)
		case "rm":
			if blocked[id] {
				return "a refused host has no rule to take away; a allows it", nil
			}
			if from, ok := o.manager.ScopeOfRule(sandbox, id); ok {
				return o.quietStep(cmd, append([]string{"network", "rm", id}, netScopeFlags(from)...)...)
			}
			i := slices.IndexFunc(rules, func(r api.NetworkRule) bool { return r.Host == id })
			if i >= 0 && rules[i].From == "sbx" && rules[i].Sandbox == "" {
				// A rule of every sandbox's, added with sbx: unibox network
				// has no command for it, being about one sandbox.
				if err := o.manager.RemoveHostRules(ctx, "", []string{id}); err != nil {
					return "", err
				}
				return "took the rule for " + id + " away from every sandbox", nil
			}
			return o.quietStep(cmd, "network", "rm", id, "-s", sandbox)
		case "export":
			return errListDone, o.runStep(cmd, "network", "export", "-s", sandbox)
		}
		return "", nil
	}
	return o.actList(cmd, build, act)
}

// everyNetworkUI is the Global tab of unibox network: your rules for
// every sandbox, to allow, deny, take away, or move to an env's
// sandboxes or one sandbox.
func (o *options) everyNetworkUI(cmd *cobra.Command) error {
	build := func() (listModel, error) {
		if err := o.reloadConfig(); err != nil {
			return listModel{}, err
		}
		m := listModel{title: "your network rules for every sandbox", header: []string{"RULE", "HOST", "PROTOCOL"}, actions: []listAction{
			{key: "a", name: "allow", help: "allow", any: true},
			{key: "n", name: "deny", help: "deny", any: true},
			{key: "s", name: "move", help: "move to an env or a sandbox"},
			{key: "d", name: "rm", help: "remove", confirm: "take the rule for %s away from every sandbox?"},
		}}
		for _, r := range o.manager.NetworkRulesOf(unibox.NetScope{}) {
			decision := portOn.Render(r.Decision())
			if r.Decision() == "deny" {
				decision = portErr.Render(r.Decision())
			}
			m.rows = append(m.rows, []string{decision, r.Host(), r.Proto()})
			m.ids = append(m.ids, r.Host())
		}
		return m, nil
	}
	act := func(action, id string) (string, error) {
		switch action {
		case "allow", "deny":
			hosts, err := o.askText("Hosts every sandbox may "+map[string]string{"allow": "reach", "deny": "not reach"}[action],
				"Names, *.name for subdomains or name:port, separated by spaces", "", func(s string) error { return unibox.ValidHosts(strings.Fields(s)) })
			if err != nil || strings.TrimSpace(hosts) == "" {
				return "", err
			}
			protocol, err := o.askChoice("Protocol", "", unibox.Protocols, "tcp", nil)
			if err != nil {
				return "", err
			}
			return o.quietStep(cmd, append(append([]string{"network", action}, strings.Fields(hosts)...), "-g", "--protocol", protocol)...)
		case "rm":
			return o.quietStep(cmd, "network", "rm", id, "-g")
		case "move":
			picks := []pick{}
			for _, env := range sorted(o.manager.Config.Envs) {
				picks = append(picks, pick{"env:" + env, "every sandbox of env " + env})
			}
			if state, err := o.paths.ReadState(); err == nil {
				for _, name := range sorted(state.Sandboxes) {
					picks = append(picks, pick{"sandbox:" + name, "sandbox " + name + " alone"})
				}
			}
			if len(picks) == 0 {
				return "", fmt.Errorf("there is no env or sandbox to move it to")
			}
			to, err := o.askPick("Move the rule for "+id+" to", "now every sandbox's", picks, picks[0].value)
			if err != nil {
				return "", err
			}
			return o.quietStep(cmd, "network", "move", id, to, "-g")
		}
		return "", nil
	}
	return o.actList(cmd, build, act)
}
