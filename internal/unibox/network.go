package unibox

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// A sandbox reaches what sbx's defaults and its env's kits allow, and the
// hosts the person adds for it. Theirs are kept in config.yaml under the
// sandbox's name, since sbx keeps a sandbox's rules only while the sandbox
// is there: unibox applies them when they change and again after each
// create. Seen beside the hosts the policy refused, they show what the
// env's files leave out.

// NetworkView is what decides which hosts a sandbox reaches.
type NetworkView struct {
	// Yours are the person's rules for the sandbox; Applied says sbx has
	// them, which it cannot while the sandbox is not created.
	Yours []AppliedRule
	// Others are rules sbx has for the sandbox, or for every one, that
	// are not unibox's: added with sbx itself, or approved there.
	Others []NetworkRule
	// Env are the hosts the env's kits allow, Defaults sbx's own rules.
	Env      []string
	Defaults []NetworkRule
	Blocked  []BlockedHost
}

type AppliedRule struct {
	HostRule
	Applied bool
	// From is where the person says it: FromYoursSandbox, FromYours for
	// the sandbox's env, or FromYoursAll.
	From string
}

// NetScope is where a network rule of the person's is kept: a sandbox's,
// an env's, or every sandbox's with both "".
type NetScope struct{ Sandbox, Env string }

// String says the scope as a person reads it.
func (s NetScope) String() string {
	switch {
	case s.Sandbox != "":
		return "sandbox " + s.Sandbox
	case s.Env != "":
		return "every sandbox of env " + s.Env
	}
	return "every sandbox"
}

// From is the layer a scope is, as a rule's From says it.
func (s NetScope) From() string {
	switch {
	case s.Sandbox != "":
		return FromYoursSandbox
	case s.Env != "":
		return FromYours
	}
	return FromYoursAll
}

// networkOf is what the person says a sandbox reaches: their rules for
// every sandbox, then for its env, then for it, a narrower one's for a
// host over a wider one's.
func (m *Manager) networkOf(sandbox string) []AppliedRule {
	env := ""
	if s, err := m.Paths.ReadState(); err == nil {
		env = s.Sandboxes[sandbox].Env
	}
	out, at := []AppliedRule{}, map[string]int{}
	add := func(rules []HostRule, from string) {
		for _, r := range rules {
			if i, ok := at[r.Host()]; ok {
				out[i] = AppliedRule{HostRule: r, From: from}
				continue
			}
			at[r.Host()] = len(out)
			out = append(out, AppliedRule{HostRule: r, From: from})
		}
	}
	add(m.Config.Network, FromYoursAll)
	if env != "" {
		add(m.Config.Envs[env].Network, FromYours)
	}
	add(m.Config.Sandboxes[sandbox].Network, FromYoursSandbox)
	return out
}

func ruleKey(r HostRule) string { return r.Decision() + " " + r.Host() + " " + r.Proto() }

// NetworkRulesOf are the person's rules a scope keeps.
func (m *Manager) NetworkRulesOf(s NetScope) []HostRule {
	switch {
	case s.Sandbox != "":
		return m.Config.Sandboxes[s.Sandbox].Network
	case s.Env != "":
		return m.Config.Envs[s.Env].Network
	}
	return m.Config.Network
}

// DefaultHosts counts the hosts sbx's defaults allow.
func (v NetworkView) DefaultHosts() int {
	n := 0
	for _, r := range v.Defaults {
		n += len(r.Hosts)
	}
	return n
}

// Network reads what decides the hosts a sandbox reaches.
func (m *Manager) Network(ctx context.Context, sandbox string) (NetworkView, error) {
	v := NetworkView{Others: []NetworkRule{}, Env: []string{}, Defaults: []NetworkRule{}, Blocked: []BlockedHost{}}
	var blocked []BlockedHost
	var blockedErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		blocked, blockedErr = m.SBX.NetworkBlocked(ctx, sandbox)
	}()
	rules, err := m.SBX.NetworkRules(ctx, sandbox)
	<-done
	if err != nil {
		return v, err
	}
	// A sandbox sbx has no log for yet has nothing blocked.
	if blockedErr == nil {
		blocked = slices.DeleteFunc(blocked, func(b BlockedHost) bool { return m.allows(sandbox, b.Host) })
		v.Blocked = append(v.Blocked, blocked...)
	}
	mine := []HostRule{}
	for _, r := range m.networkOf(sandbox) {
		r.Applied = hasRule(rules, sandbox, r.HostRule)
		v.Yours = append(v.Yours, r)
		mine = append(mine, r.HostRule)
	}
	for _, r := range rules {
		switch {
		case r.From == "default":
			v.Defaults = append(v.Defaults, r)
		case r.From == "kit" || !r.Editable:
			v.Env = append(v.Env, r.Hosts...)
		default:
			// A rule of sbx's may hold several hosts; those of the person's
			// are not told twice.
			hosts := slices.DeleteFunc(slices.Clone(r.Hosts), func(h string) bool {
				return r.Sandbox == sandbox && slices.ContainsFunc(mine, func(x HostRule) bool { return x.Host() == h && x.Decision() == r.Decision })
			})
			if len(hosts) > 0 {
				r.Hosts = hosts
				v.Others = append(v.Others, r)
			}
		}
	}
	return v, nil
}

// allows says whether the person allows a host the log names, which may
// carry a port their rule leaves out.
func (m *Manager) allows(sandbox, host string) bool {
	for _, r := range m.networkOf(sandbox) {
		if r.Allow != "" && (r.Allow == host || strings.TrimSuffix(host, ":443") == r.Allow || strings.TrimSuffix(host, ":80") == r.Allow) {
			return true
		}
	}
	return false
}

func hasRule(rules []NetworkRule, sandbox string, r HostRule) bool {
	for _, v := range rules {
		if v.Sandbox == sandbox && v.Decision == r.Decision() && slices.Contains(v.Hosts, r.Host()) {
			return true
		}
	}
	return false
}

// SetHostRules makes the hosts the person's rule for a sandbox, as
// SetNetworkRules does for any scope; it says whether sbx has the sandbox
// to apply it to.
func (m *Manager) SetHostRules(ctx context.Context, sandbox, decision, protocol string, hosts []string) (bool, error) {
	n, err := m.SetNetworkRules(ctx, NetScope{Sandbox: sandbox}, decision, protocol, hosts)
	return n > 0, err
}

// SetNetworkRules makes the hosts the person's rule in a scope, in place of
// one it had for them, and applies it to the sandboxes the scope reaches
// that sbx has; it says how many.
func (m *Manager) SetNetworkRules(ctx context.Context, s NetScope, decision, protocol string, hosts []string) (int, error) {
	rules := []HostRule{}
	for _, h := range hosts {
		r := HostRule{Protocol: protocol}
		if decision == "deny" {
			r.Deny = h
		} else {
			r.Allow = h
		}
		if protocol == "tcp" {
			r.Protocol = ""
		}
		if err := r.Validate(); err != nil {
			return 0, err
		}
		rules = append(rules, r)
	}
	if err := m.updateNetworkScope(s, func(list []HostRule) []HostRule {
		list = slices.DeleteFunc(list, func(r HostRule) bool { return slices.Contains(hosts, r.Host()) })
		return append(list, rules...)
	}); err != nil {
		return 0, err
	}
	return m.syncNetworkScope(ctx, s, hosts)
}

// RemoveHostRules takes the person's rules for the hosts away from a
// sandbox, and sbx's rules for them there; with sandbox "" sbx's rules for
// them for every sandbox, which are sbx's, not the person's in unibox.
func (m *Manager) RemoveHostRules(ctx context.Context, sandbox string, hosts []string) error {
	if err := ValidHosts(hosts); err != nil {
		return err
	}
	if sandbox == "" {
		return m.SBX.RemoveNetworkRule(ctx, "", hosts)
	}
	_, err := m.RemoveNetworkRules(ctx, NetScope{Sandbox: sandbox}, hosts)
	return err
}

// RemoveNetworkRules takes the person's rules for the hosts out of a
// scope, and from the sandboxes it reaches, where no narrower or wider
// rule of theirs says otherwise; it says how many sandboxes it changed.
func (m *Manager) RemoveNetworkRules(ctx context.Context, s NetScope, hosts []string) (int, error) {
	if err := ValidHosts(hosts); err != nil {
		return 0, err
	}
	if s.Sandbox == "" {
		for _, h := range hosts {
			if !slices.ContainsFunc(m.NetworkRulesOf(s), func(r HostRule) bool { return r.Host() == h }) {
				return 0, fmt.Errorf("you keep no rule for %s for %s; unibox network ls says where each is", h, s)
			}
		}
	}
	if err := m.updateNetworkScope(s, func(list []HostRule) []HostRule {
		return slices.DeleteFunc(list, func(r HostRule) bool { return slices.Contains(hosts, r.Host()) })
	}); err != nil {
		return 0, err
	}
	return m.syncNetworkScope(ctx, s, hosts)
}

// MoveNetworkRule moves the person's rule for a host from one scope to
// another, where it replaces one the other had, and gives the sandboxes
// either reaches what they reach now.
func (m *Manager) MoveNetworkRule(ctx context.Context, from, to NetScope, host string) (int, error) {
	i := slices.IndexFunc(m.NetworkRulesOf(from), func(r HostRule) bool { return r.Host() == host })
	if i < 0 {
		return 0, fmt.Errorf("you keep no rule for %s for %s; unibox network ls says where each is", host, from)
	}
	rule := m.NetworkRulesOf(from)[i]
	if from == to {
		return 0, nil
	}
	if err := m.updateNetworkScope(to, func(list []HostRule) []HostRule {
		list = slices.DeleteFunc(list, func(r HostRule) bool { return r.Host() == host })
		return append(list, rule)
	}); err != nil {
		return 0, err
	}
	if err := m.updateNetworkScope(from, func(list []HostRule) []HostRule {
		return slices.DeleteFunc(list, func(r HostRule) bool { return r.Host() == host })
	}); err != nil {
		return 0, err
	}
	n, err := m.syncNetworkScope(ctx, from, []string{host})
	if err != nil {
		return n, err
	}
	k, err := m.syncNetworkScope(ctx, to, []string{host})
	return max(n, k), err
}

// syncNetworkScope gives the sandboxes a scope reaches that sbx has what
// they reach now, the hosts touched taken from sbx first; it says how
// many. A sandbox that cannot be given them is told, and gets them at its
// next start.
func (m *Manager) syncNetworkScope(ctx context.Context, s NetScope, touched []string) (int, error) {
	boxes, err := m.SBX.List(ctx)
	if err != nil {
		return 0, err
	}
	state, err := m.Paths.ReadState()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, name := range sortedKeys(state.Sandboxes) {
		b := state.Sandboxes[name]
		switch {
		case s.Sandbox != "" && name != s.Sandbox, s.Sandbox == "" && s.Env != "" && b.Env != s.Env:
			continue
		}
		if !slices.ContainsFunc(boxes, func(v Box) bool { return v.Name == name }) {
			continue
		}
		// For more sandboxes than one, sbx's rules are taken away only where
		// unibox gave them: one added with sbx itself for a sandbox stays.
		hosts := touched
		if s.Sandbox == "" {
			hosts = nil
		}
		if err := m.syncNetworkTouched(ctx, name, hosts); err != nil {
			if s.Sandbox != "" {
				return n, err
			}
			fmt.Fprintf(m.Log, "sandbox %s gets its network rules when it next starts: %v\n", name, err)
			continue
		}
		n++
	}
	if s.Sandbox != "" && n == 0 && slices.ContainsFunc(boxes, func(v Box) bool { return v.Name == s.Sandbox }) {
		// A sandbox sbx has that unibox did not make gets them all the same.
		if err := m.syncNetworkTouched(ctx, s.Sandbox, touched); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// forgetNetwork drops what the person kept for a sandbox that is removed.
func (m *Manager) forgetNetwork(sandbox string) error {
	if _, ok := m.Config.Sandboxes[sandbox]; !ok {
		return nil
	}
	return m.updateNetwork(sandbox, func([]HostRule) []HostRule { return nil })
}

func (m *Manager) updateNetwork(sandbox string, change func([]HostRule) []HostRule) error {
	return m.updateNetworkScope(NetScope{Sandbox: sandbox}, change)
}

// updateNetworkScope changes the person's rules in a scope of config.yaml.
func (m *Manager) updateNetworkScope(s NetScope, change func([]HostRule) []HostRule) error {
	lock, err := LockFile(filepath.Join(m.Paths.Config, "config.lock"), false, true)
	if err != nil {
		return err
	}
	defer lock.Close()
	c, err := m.Paths.LoadConfig()
	if err != nil {
		return err
	}
	switch {
	case s.Sandbox != "":
		c.Sandboxes = maps.Clone(c.Sandboxes)
		if c.Sandboxes == nil {
			c.Sandboxes = map[string]SandboxConfig{}
		}
		sc := c.Sandboxes[s.Sandbox]
		sc.Network = change(slices.Clone(sc.Network))
		if len(sc.Network) == 0 {
			sc.Network = nil
		}
		if sc.empty() {
			delete(c.Sandboxes, s.Sandbox)
		} else {
			c.Sandboxes[s.Sandbox] = sc
		}
	case s.Env != "":
		ec, ok := c.Envs[s.Env]
		if !ok {
			return Fail(4, "env_not_found", "there is no env %s; unibox env ls lists them", s.Env)
		}
		c.Envs = maps.Clone(c.Envs)
		ec.Network = change(slices.Clone(ec.Network))
		if len(ec.Network) == 0 {
			ec.Network = nil
		}
		c.Envs[s.Env] = ec
	default:
		c.Network = change(slices.Clone(c.Network))
		if len(c.Network) == 0 {
			c.Network = nil
		}
	}
	if err = m.Paths.SaveConfig(c); err != nil {
		return err
	}
	m.Config = c
	return nil
}

func (m *Manager) sbxHas(ctx context.Context, sandbox string) (bool, error) {
	boxes, err := m.SBX.List(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(boxes, func(b Box) bool { return b.Name == sandbox }), nil
}

// syncNetwork gives sbx the person's rules for a sandbox it lacks, as
// after a create - sbx's rules for a sandbox go with it - and takes away
// those unibox gave it that the person no longer says.
func (m *Manager) syncNetwork(ctx context.Context, sandbox string) error {
	return m.syncNetworkTouched(ctx, sandbox, nil)
}

// syncNetworkTouched is syncNetwork with sbx's rules for the hosts
// touched taken away first, as one of another decision or protocol must
// not stay beside the new one.
func (m *Manager) syncNetworkTouched(ctx context.Context, sandbox string, touched []string) error {
	want := m.networkOf(sandbox)
	state, _ := m.Paths.ReadState()
	applied := state.Sandboxes[sandbox].NetworkRules
	if len(want) == 0 && len(applied) == 0 && len(touched) == 0 {
		return nil
	}
	keys := []string{}
	for _, r := range want {
		keys = append(keys, ruleKey(r.HostRule))
	}
	gone := slices.Clone(touched)
	for _, k := range applied {
		if !slices.Contains(keys, k) {
			if f := strings.Fields(k); len(f) == 3 && !slices.Contains(gone, f[1]) {
				gone = append(gone, f[1])
			}
		}
	}
	rules, err := m.SBX.NetworkRules(ctx, sandbox)
	if err != nil {
		return err
	}
	gone = slices.DeleteFunc(gone, func(h string) bool {
		return !slices.ContainsFunc(rules, func(r NetworkRule) bool { return r.Sandbox == sandbox && slices.Contains(r.Hosts, h) })
	})
	if len(gone) > 0 {
		if err := m.SBX.RemoveNetworkRule(ctx, sandbox, gone); err != nil {
			return err
		}
		if rules, err = m.SBX.NetworkRules(ctx, sandbox); err != nil {
			return err
		}
	}
	for _, r := range want {
		// A host whose rules were just taken away gets its rule again.
		if hasRule(rules, sandbox, r.HostRule) && !slices.Contains(gone, r.Host()) {
			continue
		}
		if err = m.SBX.SetNetworkRule(ctx, r.Decision(), sandbox, r.Proto(), []string{r.Host()}); err != nil {
			return fmt.Errorf("network rule for %s: %w", r.Host(), err)
		}
	}
	if len(keys) == 0 {
		keys = nil
	}
	if slices.Equal(applied, keys) {
		return nil
	}
	return m.Paths.State(func(s *State) error {
		if b, ok := s.Sandboxes[sandbox]; ok {
			b.NetworkRules = keys
			s.Sandboxes[sandbox] = b
		}
		return nil
	})
}
