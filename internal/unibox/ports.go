package unibox

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tobola/unibox/internal/unibox/api"
	"gopkg.in/yaml.v3"
)

// Port is one of an env's ports, published on the host's loopback by
// name: Spec is [[HOST_IP:]HOST_PORT:]SANDBOX_PORT[/PROTOCOL], as Docker
// says it; Default is whether a sandbox starts with it published.
//
// In config.yaml Spec may be empty: the entry then only switches the
// team's port of its name on or off. Description and Team are the team's,
// never kept with the person's.
type Port struct {
	Spec        string `yaml:"port" json:"port,omitempty"`
	Default     bool   `yaml:"default" json:"default"`
	Description string `yaml:"-" json:"-"`
	Team        bool   `yaml:"-" json:"-"`
	// From is the layer that names it, FromRepo to FromYours, and
	// DefaultFrom the one that says whether it is on at start.
	From        string `yaml:"-" json:"-"`
	DefaultFrom string `yaml:"-" json:"-"`
	// Project is the repository whose .unibox.yaml names the port.
	Project string `yaml:"-" json:"-"`
}

// UnmarshalYAML takes a port as its spec alone, on by default, or as
// {port, default}; default is on or off as well as true or false.
func (p *Port) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		*p = Port{Spec: n.Value, Default: true}
		return nil
	case yaml.MappingNode:
		*p = Port{Default: true}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			switch k.Value {
			case "port":
				p.Spec = v.Value
			case "default":
				on, ok := onOff(v.Value)
				if !ok {
					return fmt.Errorf("line %d: a port's default is on or off", v.Line)
				}
				p.Default = on
			default:
				return fmt.Errorf("line %d: a port says port and default, not %s", k.Line, k.Value)
			}
		}
		return nil
	}
	return fmt.Errorf("line %d: a port is its spec, such as '3000:3000', or {port: ..., default: off}", n.Line)
}

// MarshalYAML writes a port on by default as its spec alone, as a person
// would write it.
func (p Port) MarshalYAML() (any, error) {
	if p.Spec == "" {
		return map[string]string{"default": map[bool]string{true: "on", false: "off"}[p.Default]}, nil
	}
	if p.Default {
		return p.Spec, nil
	}
	return map[string]string{"port": p.Spec, "default": "off"}, nil
}

func onOff(s string) (bool, bool) {
	switch strings.ToLower(s) {
	case "on", "true", "yes":
		return true, true
	case "off", "false", "no":
		return false, true
	}
	return false, false
}

// PortSpec is a spec read into its parts; HostPort 0 lets the runtime pick
// one, and an empty HostIP is the loopback.
type PortSpec struct {
	HostIP      string
	HostPort    int
	SandboxPort int
	Protocol    string
}

var (
	portName  = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	protocols = []string{"tcp", "tcp4", "tcp6", "udp", "udp4", "udp6"}
)

func ParsePortSpec(s string) (PortSpec, error) {
	bad := fmt.Errorf("port %q is not [[HOST_IP:]HOST_PORT:]SANDBOX_PORT[/PROTOCOL], e.g. 3000 or 8080:3000", s)
	var p PortSpec
	rest, proto, hasProto := strings.Cut(s, "/")
	if hasProto {
		if !slices.Contains(protocols, proto) {
			return p, bad
		}
		p.Protocol = proto
	}
	number := func(v string) (int, bool) {
		n, err := strconv.Atoi(v)
		return n, err == nil && n >= 1 && n <= 65535 && v == strconv.Itoa(n)
	}
	i := strings.LastIndex(rest, ":")
	var ok bool
	if p.SandboxPort, ok = number(rest[i+1:]); !ok {
		return p, bad
	}
	if i < 0 {
		return p, nil
	}
	rest = rest[:i]
	i = strings.LastIndex(rest, ":")
	if p.HostPort, ok = number(rest[i+1:]); !ok {
		return p, bad
	}
	if i >= 0 {
		p.HostIP = strings.Trim(rest[:i], "[]")
		if p.HostIP == "" {
			return p, bad
		}
	}
	return p, nil
}

// matches says whether a published port is this spec's, as the runtime
// lists it: tcp4 when the spec names no protocol, tcp either family.
func (p PortSpec) matches(q api.PublishedPort) bool {
	if q.SandboxPort != p.SandboxPort || (p.HostPort != 0 && q.HostPort != p.HostPort) || (p.HostIP != "" && q.HostIP != p.HostIP) {
		return false
	}
	switch p.Protocol {
	case "":
		return q.Protocol == "tcp4"
	case "tcp", "udp":
		return strings.TrimRight(q.Protocol, "46") == p.Protocol
	}
	return q.Protocol == p.Protocol
}

// validatePorts checks an env's ports: names a command can say, specs
// that parse, and no host port asked for twice. A port with no spec is a
// person's switch of the team's port, checked with the team's.
func validatePorts(ports map[string]Port) error {
	hosts := map[string]string{}
	for _, name := range sortedKeys(ports) {
		if !portName.MatchString(name) {
			return fmt.Errorf("port name %q must be lower case letters, digits and dashes, starting with a letter", name)
		}
		if ports[name].Spec == "" {
			continue
		}
		spec, err := ParsePortSpec(ports[name].Spec)
		if err != nil {
			return fmt.Errorf("port %s: %w", name, err)
		}
		if spec.HostPort != 0 {
			key := spec.HostIP + ":" + strconv.Itoa(spec.HostPort) + "/" + strings.TrimRight(spec.Protocol, "46")
			if other, ok := hosts[key]; ok {
				return fmt.Errorf("ports %s and %s ask for the same host port %d", other, name, spec.HostPort)
			}
			hosts[key] = name
		}
	}
	return nil
}

// wantedPorts is what a sandbox should have published: each of the env's
// ports by its default unless the sandbox's own switch says otherwise, and
// the ports switched on for it alone, by their spec.
func wantedPorts(ports map[string]Port, b api.Sandbox) map[string]string {
	want := map[string]string{}
	for name, port := range ports {
		on := port.Default
		if v, ok := b.PortSwitches[name]; ok {
			on = v
		}
		if on {
			want[name] = cmp.Or(b.PortMaps[name], port.Spec)
		}
	}
	for key, on := range b.PortSwitches {
		if _, named := ports[key]; !named && on {
			want[key] = key
		}
	}
	return want
}

// syncPorts brings a running sandbox's published ports to what it should
// have - its env's, and its projects' - touching only ports unibox
// published or should; a port published by hand with sbx port publish
// stays. A port whose host port is taken is published on another the
// runtime picks, and told; one that cannot be published at all is told
// and left: no port stops a sandbox from starting.
func (m *Manager) syncPorts(ctx context.Context, b *api.Sandbox, env Env) error {
	ports, notes := sandboxPorts(env.Ports, *b)
	for _, n := range notes {
		fmt.Fprintf(m.Log, "sandbox %s: %s\n", b.Name, n)
	}
	want := wantedPorts(ports, *b)
	if len(want) == 0 && len(b.Ports) == 0 {
		return nil
	}
	actual, err := m.SBX.PublishedPorts(ctx, b.Name)
	if err != nil {
		return err
	}
	changes, removed := []string{}, false
	for _, name := range sortedKeys(b.Ports) {
		spec := b.Ports[name]
		if want[name] == spec || stoodIn(spec, want[name]) {
			continue
		}
		if parsed, err := ParsePortSpec(spec); err == nil {
			for _, q := range actual {
				if parsed.matches(q) {
					if err := m.SBX.UnpublishPort(ctx, b.Name, q, m.Log); err != nil {
						return err
					}
					removed = true
				}
			}
		}
		if _, still := want[name]; !still {
			changes = append(changes, "- "+name)
		}
	}
	if removed {
		if actual, err = m.SBX.PublishedPorts(ctx, b.Name); err != nil {
			return err
		}
	}
	// The env's first, so a project's port gives way where both want one
	// host port.
	names := sortedKeys(want)
	slices.SortStableFunc(names, func(a, c string) int {
		return cmp.Compare(boolInt(ports[a].From == FromProject), boolInt(ports[c].From == FromProject))
	})
	published := map[string]string{}
	for _, name := range names {
		spec := want[name]
		parsed, err := ParsePortSpec(spec)
		if err != nil {
			fmt.Fprintf(m.Log, "port %s (%s) of sandbox %s is left out: %v\n", name, spec, b.Name, err)
			continue
		}
		switch was := b.Ports[name]; {
		case slices.ContainsFunc(actual, parsed.matches):
		case stoodIn(was, spec):
			// Published by an earlier start on another host port, as its own
			// was taken: its own is tried again, and while taken, it stays.
			if err := m.SBX.PublishPort(ctx, b.Name, spec, m.Log); err != nil {
				published[name] = was
				continue
			}
			other, _ := ParsePortSpec(was)
			for _, q := range actual {
				if other.matches(q) && q.HostPort != parsed.HostPort {
					if err := m.SBX.UnpublishPort(ctx, b.Name, q, m.Log); err != nil {
						return err
					}
				}
			}
		default:
			if spec, err = m.publishPort(ctx, b.Name, name, spec, parsed); err != nil {
				fmt.Fprintf(m.Log, "port %s (%s) of sandbox %s is not published: %v\n", name, want[name], b.Name, err)
				continue
			}
		}
		if _, had := b.Ports[name]; !had {
			changes = append(changes, "+ "+name)
		}
		published[name] = spec
	}
	if len(changes) > 0 {
		fmt.Fprintf(m.Log, "ports of sandbox %s: %s\n", b.Name, strings.Join(changes, ", "))
	}
	if len(published) == 0 {
		published = nil
	}
	if maps.Equal(b.Ports, published) {
		return nil
	}
	b.Ports = published
	// Only the ports, and how they are switched, are written: tasks
	// prepared meanwhile have written theirs.
	return m.Paths.State(func(s *State) error {
		box, ok := s.Sandboxes[b.Name]
		if !ok {
			box = *b
		}
		box.Ports, box.PortSwitches, box.PortMaps = b.Ports, b.PortSwitches, b.PortMaps
		s.Sandboxes[b.Name] = box
		return nil
	})
}

// publishPort publishes a port, and where its host port is taken, on one
// the runtime picks, which it says; it gives the spec it published.
func (m *Manager) publishPort(ctx context.Context, sandbox, name, spec string, p PortSpec) (string, error) {
	err := m.SBX.PublishPort(ctx, sandbox, spec, m.Log)
	if err == nil || p.HostPort == 0 {
		return spec, err
	}
	// The runtime picks a host port only on its own loopback.
	other := PortSpec{SandboxPort: p.SandboxPort, Protocol: p.Protocol}
	if err := m.SBX.PublishPort(ctx, sandbox, other.String(), m.Log); err != nil {
		return "", err
	}
	at := "another host port"
	if now, err := m.SBX.PublishedPorts(ctx, sandbox); err == nil {
		for _, q := range now {
			if other.matches(q) && q.HostPort != p.HostPort {
				at = fmt.Sprintf("%s:%d", cmp.Or(q.HostIP, "127.0.0.1"), q.HostPort)
			}
		}
	}
	fmt.Fprintf(m.Log, "port %s of sandbox %s: host port %d is taken, so it is published at %s\n", name, sandbox, p.HostPort, at)
	return other.String(), nil
}

// stoodIn says whether a port published as was stands in for spec: on a
// host port the runtime picked, as spec's own was taken.
func stoodIn(was, spec string) bool {
	if was == "" || spec == "" || was == spec {
		return false
	}
	w, err1 := ParsePortSpec(was)
	s, err2 := ParsePortSpec(spec)
	return err1 == nil && err2 == nil && w.HostPort == 0 && s.HostPort != 0 && sandboxPortKey(w) == sandboxPortKey(s)
}

// String is the spec as a person writes it.
func (p PortSpec) String() string {
	if p.HostPort != 0 {
		return p.withHost(p.HostPort)
	}
	s := strconv.Itoa(p.SandboxPort)
	if p.Protocol != "" {
		s += "/" + p.Protocol
	}
	return s
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// PortState is one port of a sandbox as unibox port ls shows it.
type PortState struct {
	Name, Spec, Description string
	// Team is whether the team named it, in its unibox file.
	Team bool
	From string
	// Project is the repository whose .unibox.yaml names it.
	Project string
	Default bool
	// DefaultYours says the person's config.yaml decides Default.
	DefaultYours bool
	// Named is false for a port switched on for the sandbox alone.
	Named     bool
	On        bool
	Published []api.PublishedPort
}

// SandboxPorts lists a sandbox's ports: its env's and those switched on
// for it alone, each with where it is published now.
func (m *Manager) SandboxPorts(ctx context.Context, name string) ([]PortState, bool, error) {
	b, env, err := m.Definition(Request{Sandbox: name})
	if err != nil {
		return nil, false, err
	}
	if b.State == "missing" {
		return nil, false, Fail(4, "sandbox_not_found", "sandbox %s is not unibox's; unibox sandbox ls lists them", name)
	}
	ports, _ := sandboxPorts(env.Ports, b)
	box, exists, err := m.findBox(ctx, b)
	if err != nil {
		return nil, false, err
	}
	running := exists && box.State == "running"
	var actual []api.PublishedPort
	if running {
		if actual, err = m.SBX.PublishedPorts(ctx, b.Name); err != nil {
			return nil, false, err
		}
	}
	want := map[string]string{}
	if running {
		want = wantedPorts(ports, b)
	}
	out := []PortState{}
	add := func(name string, p Port, named bool) {
		s := PortState{Name: name, Spec: p.Spec, Description: p.Description, Team: p.Team, From: p.From, Project: p.Project, Default: p.Default, DefaultYours: IsYours(p.DefaultFrom), Named: named}
		spec := p.Spec
		if w, on := want[name]; on {
			if stoodIn(b.Ports[name], w) {
				w = b.Ports[name]
			}
			spec, s.Spec, s.On = w, w, true
			parsed, _ := ParsePortSpec(spec)
			for _, q := range actual {
				if parsed.matches(q) {
					s.Published = append(s.Published, q)
				}
			}
		}
		out = append(out, s)
	}
	for _, n := range sortedKeys(ports) {
		add(n, ports[n], true)
	}
	for _, key := range sortedKeys(b.PortSwitches) {
		if _, named := ports[key]; !named && b.PortSwitches[key] {
			add(key, Port{Spec: key}, false)
		}
	}
	return out, running, nil
}

// withHost is the spec with another host port, its host address and
// protocol kept.
func (p PortSpec) withHost(port int) string {
	s := strconv.Itoa(port) + ":" + strconv.Itoa(p.SandboxPort)
	if p.HostIP != "" {
		ip := p.HostIP
		if strings.Contains(ip, ":") {
			ip = "[" + ip + "]"
		}
		s = ip + ":" + s
	}
	if p.Protocol != "" {
		s += "/" + p.Protocol
	}
	return s
}

// SetPortDefault has a port of an env on or off at each start of its
// sandboxes, in the person's config.yaml under the env, or with EnvRepo
// under every env of its repository; with neither, the person's say there
// is taken back, leaving what the layers under it say. A port the person
// names only to switch is dropped once the layers under it say the same,
// so config.yaml keeps no switch that does nothing.
func (m *Manager) SetPortDefault(s Scope, port string, on *bool) error {
	c, err := m.Paths.LoadConfig()
	if err != nil {
		return err
	}
	ec, ok := c.Envs[s.Env]
	if !ok {
		return Fail(4, "env_not_found", "there is no env %s; unibox env ls lists them", s.Env)
	}
	key := ""
	if s.EnvRepo {
		if key, err = c.EnvRepoOf(s.Env); err != nil {
			return err
		}
	}
	ports, err := envPorts(ec, c)
	if err != nil {
		return err
	}
	if _, named := ports[port]; !named {
		return fmt.Errorf("env %s has no port %s; unibox port ls lists them", s.Env, port)
	}
	c.Envs, c.EnvRepos = maps.Clone(c.Envs), maps.Clone(c.EnvRepos)
	er := c.EnvRepos[key]
	scoped := ec.Ports
	if s.EnvRepo {
		scoped = er.Ports
	}
	mine := scoped[port]
	scoped = without(scoped, port)
	if scoped == nil {
		scoped = map[string]Port{}
	}
	// What the layers beneath say is what is left with the port taken out
	// of this scope and those over it.
	lowerEnv, lower := ec, c
	lowerEnv.Ports = without(ec.Ports, port)
	if s.EnvRepo {
		lowerRepo := er
		lowerRepo.Ports = scoped
		lower.EnvRepos = maps.Clone(c.EnvRepos)
		lower.setEnvRepo(key, lowerRepo)
	}
	under, err := envPorts(lowerEnv, lower)
	if err != nil {
		return err
	}
	beneath, below := under[port]
	switch {
	case on == nil && mine.Spec == "":
	case on == nil:
		// A port of the person's own mapping keeps it; with no default
		// written, the format reads it as on, so the one beneath is written.
		mine.Default = !below || beneath.Default
		scoped[port] = mine
	case below && mine.Spec == "" && beneath.Default == *on:
	default:
		mine.Default = *on
		scoped[port] = mine
	}
	if len(scoped) == 0 {
		scoped = nil
	}
	if s.EnvRepo {
		er.Ports = scoped
		c.setEnvRepo(key, er)
	} else {
		ec.Ports = scoped
		c.Envs[s.Env] = ec
	}
	if err = m.Paths.SaveConfig(c); err != nil {
		return err
	}
	m.Config.Envs, m.Config.EnvRepos = c.Envs, c.EnvRepos
	return nil
}

// SwitchPorts turns a running sandbox's ports on or off for as long as it
// runs: by the env's name, by name=HOST_PORT for one of them on another
// host port, or, for a port the env does not name, by its spec. The next
// start of the sandbox goes back to the env's defaults.
func (m *Manager) SwitchPorts(ctx context.Context, name string, switches map[string]bool) error {
	guard, err := m.guard(name)
	if err != nil {
		return err
	}
	defer guard.Close()
	b, env, err := m.Definition(Request{Sandbox: name})
	if err != nil {
		return err
	}
	box, exists, err := m.findBox(ctx, b)
	if err != nil {
		return err
	}
	if b.State == "missing" || !exists || box.State != "running" {
		return fmt.Errorf("sandbox %s is not running; a port switched now lasts while it runs - start it with unibox resume or unibox sandbox shell, or say default: on for the port in your config.yaml", name)
	}
	if b.PortSwitches == nil {
		b.PortSwitches = map[string]bool{}
	}
	if b.PortMaps == nil {
		b.PortMaps = map[string]string{}
	}
	ports, _ := sandboxPorts(env.Ports, b)
	for key, on := range switches {
		key, host, moved := strings.Cut(key, "=")
		port, named := ports[key]
		if !named {
			if _, err := ParsePortSpec(key); moved || err != nil {
				return fmt.Errorf("env %s has no port %s, and it is not a mapping either; unibox port ls -s %s lists them", env.Name, key, name)
			}
		}
		delete(b.PortMaps, key)
		if moved {
			n, err := strconv.Atoi(host)
			if !on || err != nil || n < 1 || n > 65535 || host != strconv.Itoa(n) {
				return fmt.Errorf("%s=%s: give a host port from 1 to 65535 to switch the port on at, e.g. %s=15173", key, host, key)
			}
			spec, _ := ParsePortSpec(port.Spec)
			b.PortMaps[key] = spec.withHost(n)
		}
		b.PortSwitches[key] = on
	}
	if len(b.PortMaps) == 0 {
		b.PortMaps = nil
	}
	return m.syncPorts(ctx, &b, env)
}

// AddPort names a port of the person's in config.yaml, in the scope s
// says: for one env, every env of its repository, or every env. A name
// some env already has is refused rather than taken over; port on
// name=HOST_PORT moves one of those, and the person's files are there for
// anything more.
func (m *Manager) AddPort(s Scope, name, spec string, on bool) error {
	if !portName.MatchString(name) {
		return fmt.Errorf("port name %q must be lower case letters, digits and dashes, starting with a letter", name)
	}
	if _, err := ParsePortSpec(spec); err != nil {
		return err
	}
	return m.updatePorts(s, func(c Config, _ string, ports map[string]Port) error {
		if _, had := ports[name]; had {
			return fmt.Errorf("your config.yaml names port %s there already; unibox port rm %s takes it out", name, name)
		}
		for env, ec := range c.Envs {
			if s.Env != "" && env != s.Env {
				continue
			}
			named, err := envPorts(ec, c)
			if err != nil {
				return fmt.Errorf("env %s: %w", env, err)
			}
			if _, ok := named[name]; ok {
				return fmt.Errorf("env %s has a port %s already; name yours otherwise, or publish that one elsewhere with unibox port on %s=HOST_PORT", env, name, name)
			}
		}
		ports[name] = Port{Spec: spec, Default: on}
		return nil
	})
}

// RemovePort takes a port of the person's out of config.yaml, in the scope
// s says. One of the team's is not the person's to remove; port default
// name off keeps it from being published.
func (m *Manager) RemovePort(s Scope, name string) error {
	return m.updatePorts(s, func(_ Config, _ string, ports map[string]Port) error {
		if p, ok := ports[name]; !ok || p.Spec == "" {
			return fmt.Errorf("your config.yaml names no port %s there; one of the team's stays, and unibox port default %s off keeps it unpublished", name, name)
		}
		delete(ports, name)
		return nil
	})
}

// PortScope is the scope of config.yaml a port of the person's was named
// in, by the layer it came from.
func PortScope(env, from string) (Scope, bool) {
	switch from {
	case FromYours:
		return Scope{Env: env}, true
	case FromYoursEnvRepo:
		return Scope{Env: env, EnvRepo: true}, true
	case FromYoursAll:
		return Scope{}, true
	}
	return Scope{}, false
}

// updatePorts changes the person's ports in config.yaml in the scope s
// says, and keeps the change only if every env still reads.
func (m *Manager) updatePorts(s Scope, change func(c Config, key string, ports map[string]Port) error) error {
	c, err := m.Paths.LoadConfig()
	if err != nil {
		return err
	}
	c.Envs = maps.Clone(c.Envs)
	c.EnvRepos = maps.Clone(c.EnvRepos)
	ports, key := c.Ports, ""
	if s.Env != "" {
		ec, ok := c.Envs[s.Env]
		if !ok {
			return Fail(4, "env_not_found", "there is no env %s; unibox env ls lists them", s.Env)
		}
		ports = ec.Ports
		if s.EnvRepo {
			if key, err = c.EnvRepoOf(s.Env); err != nil {
				return err
			}
			ports = c.EnvRepos[key].Ports
		}
	}
	ports = maps.Clone(ports)
	if ports == nil {
		ports = map[string]Port{}
	}
	if err := change(c, key, ports); err != nil {
		return err
	}
	if len(ports) == 0 {
		ports = nil
	}
	switch {
	case s.Env == "":
		c.Ports = ports
	case s.EnvRepo:
		er := c.EnvRepos[key]
		er.Ports = ports
		c.setEnvRepo(key, er)
	default:
		ec := c.Envs[s.Env]
		ec.Ports = ports
		c.Envs[s.Env] = ec
	}
	for name, e := range c.Envs {
		if _, err := envPorts(e, c); err != nil {
			return fmt.Errorf("env %s: %w", name, err)
		}
	}
	if err := m.Paths.SaveConfig(c); err != nil {
		return err
	}
	m.Config = c
	return nil
}

// SyncPorts brings a running sandbox's ports to what its env names now,
// as after a port was added or removed; a switch of a port the env no
// longer names goes with it. A stopped sandbox gets them at its start.
func (m *Manager) SyncPorts(ctx context.Context, name string) error {
	guard, err := m.guard(name)
	if err != nil {
		return err
	}
	defer guard.Close()
	b, env, err := m.Definition(Request{Sandbox: name})
	if err != nil {
		return err
	}
	ports, _ := sandboxPorts(env.Ports, b)
	for key := range b.PortSwitches {
		if _, named := ports[key]; !named {
			if _, err := ParsePortSpec(key); err != nil {
				delete(b.PortSwitches, key)
				delete(b.PortMaps, key)
			}
		}
	}
	if b.State == "missing" {
		return nil
	}
	box, exists, err := m.findBox(ctx, b)
	if err != nil {
		return err
	}
	if !exists || box.State != "running" {
		return m.saveBox(b)
	}
	return m.syncPorts(ctx, &b, env)
}

// SyncScopePorts brings the ports of every sandbox of the envs a scope of
// config.yaml reaches to what they name now. One that cannot be reached is
// said and left; its next start publishes them.
func (m *Manager) SyncScopePorts(ctx context.Context, s Scope) error {
	state, err := m.Paths.ReadState()
	if err != nil {
		return err
	}
	key := ""
	if s.EnvRepo {
		if key, err = m.Config.EnvRepoOf(s.Env); err != nil {
			return err
		}
	}
	for _, name := range sortedKeys(state.Sandboxes) {
		env := state.Sandboxes[name].Env
		switch {
		case s.Env == "":
		case s.EnvRepo:
			if ec, ok := m.Config.Envs[env]; !ok || EnvRepoKey(ec) != key {
				continue
			}
		case env != s.Env:
			continue
		}
		if err := m.SyncPorts(ctx, name); err != nil {
			fmt.Fprintf(m.Log, "ports of sandbox %s stay as they were until it next starts: %v\n", name, err)
		}
	}
	return nil
}
