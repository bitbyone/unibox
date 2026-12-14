package cli

import (
	"fmt"
	"net"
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
// or the refused one under the cursor as it was refused, on any port or
// with its subdomains. s moves a rule of yours to another scope. Rows
// picked with space are acted on together.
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
		m := listModel{title: "network of sandbox " + sandbox, sub: beyond(v), header: []string{"RULE", "HOST", "PROTOCOL", "FROM"}, actions: []listAction{
			{key: "a", name: "allow", help: "allow host…", any: true},
			{key: "n", name: "deny", help: "deny host…", any: true},
			{key: "s", name: "move", help: "move to another scope"},
			{key: "d", name: "rm", help: "remove", confirm: "take %s away?", confirmName: ruleFor, inPlace: true},
			{key: "x", name: "export", help: "write for a kit", any: true},
		}, narrowWhat: "this sandbox", pickable: true}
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
		ids := o.acted(id)
		switch action {
		case "allow", "deny":
			hosts, err := o.askHosts(action, ids, func(h string) bool { return blocked[h] })
			if err != nil || len(hosts) == 0 {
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
			return o.quietStep(cmd, append(append(append([]string{"network", action}, hosts...), scope...), "--protocol", protocol)...)
		case "move":
			var mine []string
			var froms []unibox.NetScope
			for _, h := range ids {
				if from, ok := o.manager.ScopeOfRule(sandbox, h); ok {
					mine, froms = append(mine, h), append(froms, from)
				}
			}
			if len(mine) == 0 {
				return "", fmt.Errorf("%s is not yours; only yours move", ruleFor(strings.Join(ids, ", ")))
			}
			to, err := o.askNetMove(hostsText(mine), sandbox, froms)
			if err != nil {
				return "", err
			}
			return o.quietStep(cmd, append(append([]string{"network", "move"}, mine...), to, "-s", sandbox)...)
		case "rm":
			// Each rule goes from where it is said.
			by := map[string][]string{}
			var order []string
			note := ""
			for _, h := range ids {
				if blocked[h] {
					continue
				}
				flags := []string{"-s", sandbox}
				if from, ok := o.manager.ScopeOfRule(sandbox, h); ok {
					flags = netScopeFlags(from)
				} else if i := slices.IndexFunc(rules, func(r api.NetworkRule) bool { return r.Host == h }); i >= 0 && rules[i].From == "sbx" && rules[i].Sandbox == "" {
					// A rule of every sandbox's, added with sbx: unibox
					// network has no command for it, being about one sandbox.
					if err := o.manager.RemoveHostRules(ctx, "", []string{h}); err != nil {
						return "", err
					}
					note = "took the rule for " + h + " away from every sandbox"
					continue
				}
				key := strings.Join(flags, " ")
				if by[key] == nil {
					order = append(order, key)
				}
				by[key] = append(by[key], h)
			}
			if len(order) == 0 && note == "" {
				return "a refused host has no rule to take away; a allows it", nil
			}
			for _, key := range order {
				said, err := o.quietStep(cmd, append(append([]string{"network", "rm"}, by[key]...), strings.Fields(key)...)...)
				if err != nil {
					return "", err
				}
				note = said
			}
			return note, nil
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
			{key: "a", name: "allow", help: "allow host…", any: true},
			{key: "n", name: "deny", help: "deny host…", any: true},
			{key: "s", name: "move", help: "move to an env or a sandbox"},
			{key: "d", name: "rm", help: "remove", confirm: "take %s away from every sandbox?", confirmName: ruleFor, inPlace: true},
		}, pickable: true}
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
		ids := o.acted(id)
		switch action {
		case "allow", "deny":
			hosts, err := o.askHosts(action, ids, func(string) bool { return false })
			if err != nil || len(hosts) == 0 {
				return "", err
			}
			protocol, err := o.askChoice("Protocol", "", unibox.Protocols, "tcp", nil)
			if err != nil {
				return "", err
			}
			return o.quietStep(cmd, append(append([]string{"network", action}, hosts...), "-g", "--protocol", protocol)...)
		case "rm":
			return o.quietStep(cmd, append(append([]string{"network", "rm"}, ids...), "-g")...)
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
			to, err := o.askPick("Move "+ruleFor(hostsText(ids))+" to", "now every sandbox's", picks, picks[0].value)
			if err != nil {
				return "", err
			}
			return o.quietStep(cmd, append(append([]string{"network", "move"}, ids...), to, "-g")...)
		}
		return "", nil
	}
	return o.actList(cmd, build, act)
}

func ruleFor(host string) string { return "the rule for " + host }

// hostsText names hosts shortly: one, or the first and how many more.
func hostsText(hosts []string) string {
	if len(hosts) > 1 {
		return fmt.Sprintf("%s and %d more", hosts[0], len(hosts)-1)
	}
	return strings.Join(hosts, "")
}

// askHosts asks which hosts to allow or deny. Rows picked, or a refused
// host under the cursor, are offered - a refused one as it was refused,
// on any port or with its subdomains - and anything else is typed.
func (o *options) askHosts(action string, ids []string, refused func(string) bool) ([]string, error) {
	typed := func(preset string) ([]string, error) {
		hosts, err := o.askText("Hosts to "+action,
			"Names, *.name for subdomains, **.name at any depth or name:port, separated by spaces", preset, func(s string) error { return unibox.ValidHosts(strings.Fields(s)) })
		return strings.Fields(hosts), err
	}
	var plain, wide []string
	for _, h := range ids {
		if refused(h) {
			wide = append(wide, h)
		} else {
			plain = append(plain, h)
		}
	}
	switch {
	case len(o.picked) == 0 && len(wide) == 0:
		return typed("")
	case len(wide) == 0:
		return plain, nil
	}
	picks := []pick{}
	seen := map[string]bool{}
	for _, w := range widenings {
		out := widenHosts(wide, w.value)
		if key := strings.Join(out, " "); !seen[key] {
			seen[key] = true
			picks = append(picks, pick{w.value, hostsText(out) + " - " + w.label})
		}
	}
	picks = append(picks, pick{"type", "type them…"})
	how, err := o.askPick(strings.ToUpper(action[:1])+action[1:]+" "+hostsText(wide), "", picks, picks[0].value)
	if err != nil {
		return nil, err
	}
	if how == "type" {
		hosts, err := typed(strings.Join(wide, " "))
		return append(plain, hosts...), err
	}
	return append(plain, widenHosts(wide, how)...), nil
}

// widenings are the ways a refused host may be allowed or denied.
var widenings = []pick{
	{"exact", "as refused"},
	{"port", "on any port"},
	{"sub", "its sibling subdomains, on any port"},
	{"deep", "its domain's subdomains at any depth, on any port"},
}

// widenHosts says refused hosts as a widening does, each once.
func widenHosts(hosts []string, how string) []string {
	out := []string{}
	for _, h := range hosts {
		if w := widenHost(h, how); !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// widenHost says a refused host as a widening does: as it was, without
// its port, its siblings (*.parent) or its domain at any depth
// (**.domain). An address, or a name with no parent but a top-level
// domain, is not widened past its port.
func widenHost(host, how string) string {
	name := host
	if h, port, err := net.SplitHostPort(host); err == nil && port != "" {
		name = h
	}
	switch how {
	case "exact":
		return host
	case "port":
		return name
	}
	if net.ParseIP(name) != nil {
		return name
	}
	// The domain is the last two labels, or three under a country's own
	// second level (example.co.uk); nothing is widened past it.
	labels := strings.Split(name, ".")
	n := 2
	if len(labels) >= 2 && len(labels[len(labels)-1]) == 2 && slices.Contains([]string{"co", "com", "net", "org", "gov", "ac", "edu"}, labels[len(labels)-2]) {
		n = 3
	}
	if len(labels) <= n {
		return name
	}
	if how == "sub" {
		return "*." + strings.Join(labels[1:], ".")
	}
	return "**." + strings.Join(labels[len(labels)-n:], ".")
}
