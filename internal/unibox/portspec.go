package unibox

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The port specs: a port named for the person, one of theirs forgotten,
// and a running sandbox's ports switched on or off while it runs.
const (
	PortSpecKind       = "unibox.port/v1"
	PortRemoveSpecKind = "unibox.port-remove/v1"
	ForwardSpecKind    = "unibox.forward/v1"
)

// PortNameSpec names a port in the person's config.yaml, as unibox port
// add does - for one env, every env of its repository (env-repo), or every
// env (global) - on at each start or not; for a port its env names
// already, on that port, it says only whether it is on at each start, as
// unibox port default does. HostPort is the port on the host's loopback,
// the sandbox's own unless the person asks another.
type PortNameSpec struct {
	Kind     string  `json:"kind"`
	Scope    string  `json:"scope"`
	Env      *string `json:"env"`
	Name     string  `json:"name"`
	Port     int     `json:"port"`
	HostPort int     `json:"host_port"`
	Default  string  `json:"default"`
}

// PortRemoveSpec forgets a port of the person's, as unibox port rm does.
type PortRemoveSpec struct {
	Kind  string  `json:"kind"`
	Scope string  `json:"scope"`
	Env   *string `json:"env"`
	Name  string  `json:"name"`
}

// ForwardSpec switches ports a sandbox's env names on or off while it
// runs, as unibox port on and off do: each by its name, or by the port in
// the sandbox it maps. One switched on is published on the host on the
// port its mapping says, else on the sandbox's own number, unless said as
// name=HOST_PORT for another the person asks.
type ForwardSpec struct {
	Kind    string   `json:"kind"`
	Sandbox string   `json:"sandbox"`
	On      []string `json:"on"`
	Off     []string `json:"off"`
}

var (
	portFields       = []field{{"kind", false}, {"scope", false}, {"env", true}, {"name", false}, {"port", false}, {"host_port", false}, {"default", false}}
	portRemoveFields = []field{{"kind", false}, {"scope", false}, {"env", true}, {"name", false}}
	forwardFields    = []field{{"kind", false}, {"sandbox", false}, {"on", false}, {"off", false}}
)

// ScopeOf is the person's config.yaml scope a port spec says.
func scopeOf(scope string, env *string) Scope {
	switch scope {
	case "global":
		return Scope{}
	case "env-repo":
		return Scope{Env: deref(env), EnvRepo: true}
	}
	return Scope{Env: deref(env)}
}

func checkScope(at, scope string, env *string) error {
	switch {
	case scope != "env" && scope != "env-repo" && scope != "global":
		return fmt.Errorf("%s: scope is env, env-repo or global, not %q", at, scope)
	case scope == "global" && env != nil:
		return fmt.Errorf("%s: a global port is every env's; env is null", at)
	case scope != "global" && (env == nil || *env == ""):
		return fmt.Errorf("%s: env names the env", at)
	}
	return nil
}

// ConfigScope is the person's config.yaml scope the port is named in.
func (s PortNameSpec) ConfigScope() Scope { return scopeOf(s.Scope, s.Env) }

// Mapping is the port as unibox port add takes it, on its host port.
func (s PortNameSpec) Mapping() string {
	return strconv.Itoa(s.HostPort) + ":" + strconv.Itoa(s.Port)
}

func (s PortNameSpec) check(at string) error {
	if s.Kind != PortSpecKind {
		return fmt.Errorf("%s: kind is %s", at, PortSpecKind)
	}
	if err := checkScope(at, s.Scope, s.Env); err != nil {
		return err
	}
	switch {
	case !portName.MatchString(s.Name):
		return fmt.Errorf("%s: name %q is lower case letters, digits and dashes, starting with a letter", at, s.Name)
	case s.Port < 1 || s.Port > 65535:
		return fmt.Errorf("%s: port is the sandbox's, from 1 to 65535", at)
	case s.HostPort < 1 || s.HostPort > 65535:
		return fmt.Errorf("%s: host_port is from 1 to 65535: the port's own, %d, unless the person asks another", at, s.Port)
	case s.Default != "on" && s.Default != "off":
		return fmt.Errorf("%s: default is on or off", at)
	}
	return nil
}

// ConfigScope is the person's config.yaml scope the port is forgotten in.
func (s PortRemoveSpec) ConfigScope() Scope { return scopeOf(s.Scope, s.Env) }

func (s PortRemoveSpec) check(at string) error {
	if s.Kind != PortRemoveSpecKind {
		return fmt.Errorf("%s: kind is %s", at, PortRemoveSpecKind)
	}
	if err := checkScope(at, s.Scope, s.Env); err != nil {
		return err
	}
	if !portName.MatchString(s.Name) {
		return fmt.Errorf("%s: name %q is no port's name", at, s.Name)
	}
	return nil
}

func (s ForwardSpec) check(at string) error {
	switch {
	case s.Kind != ForwardSpecKind:
		return fmt.Errorf("%s: kind is %s", at, ForwardSpecKind)
	case s.Sandbox == "":
		return fmt.Errorf("%s: sandbox names the running sandbox", at)
	case len(s.On)+len(s.Off) == 0:
		return fmt.Errorf("%s: on and off say the ports to switch", at)
	}
	seen := map[string]bool{}
	for _, p := range append(slices.Clone(s.On), s.Off...) {
		if seen[p] || strings.TrimSpace(p) == "" {
			return fmt.Errorf("%s: %q is said twice, or is empty", at, p)
		}
		seen[p] = true
	}
	return nil
}

// ForwardSwitch is the switch a reference of a forward spec makes of
// ports: the port by its name or sandbox port, and when it is switched on,
// on the host port said after =, else the one its mapping says, else its
// own number in the sandbox.
func ForwardSwitch(ports map[string]Port, ref string, on bool) (string, bool) {
	ref, host, moved := strings.Cut(ref, "=")
	name, ok := ResolvePort(ports, ref)
	if !ok || !on {
		return name, ok && !moved
	}
	if moved {
		return name + "=" + host, true
	}
	spec, err := ParsePortSpec(ports[name].Spec)
	if err != nil || spec.HostPort != 0 {
		return name, err == nil
	}
	return name + "=" + strconv.Itoa(spec.SandboxPort), true
}

// ResolvePort is the name of the port of ports a reference says: its
// name, or the port in the sandbox it maps.
func ResolvePort(ports map[string]Port, ref string) (string, bool) {
	if _, ok := ports[ref]; ok {
		return ref, true
	}
	n, err := strconv.Atoi(ref)
	if err != nil {
		return "", false
	}
	found := ""
	for _, name := range sortedKeys(ports) {
		if p, err := ParsePortSpec(ports[name].Spec); err == nil && p.SandboxPort == n {
			if found != "" {
				return "", false
			}
			found = name
		}
	}
	return found, found != ""
}

// ReadPortSpec, ReadPortRemoveSpec and ReadForwardSpec read a port spec of
// their kind alone, every field said.
func ReadPortSpec(data []byte) (PortNameSpec, error) {
	var s PortNameSpec
	if err := readShaped(data, portFields, &s); err != nil {
		return s, err
	}
	return s, s.check("spec")
}

func ReadPortRemoveSpec(data []byte) (PortRemoveSpec, error) {
	var s PortRemoveSpec
	if err := readShaped(data, portRemoveFields, &s); err != nil {
		return s, err
	}
	return s, s.check("spec")
}

func ReadForwardSpec(data []byte) (ForwardSpec, error) {
	var s ForwardSpec
	if err := readShaped(data, forwardFields, &s); err != nil {
		return s, err
	}
	return s, s.check("spec")
}

// Unasked says whether a plan is done as soon as it is put: it only
// switches ports its sandboxes' envs name, which the person need not
// approve.
func (p Plan) Unasked() bool {
	if len(p.Blocks) > 0 || len(p.Steps) == 0 {
		return false
	}
	for _, st := range p.Steps {
		if st.Forward == nil {
			return false
		}
	}
	return true
}

// URLs are the addresses a port is published at, for a browser.
func (p PortState) URLs() []string {
	urls := []string{}
	for _, q := range p.Published {
		if strings.HasPrefix(q.Protocol, "tcp") {
			host := q.HostIP
			if strings.Contains(host, ":") {
				host = "[" + host + "]"
			}
			urls = append(urls, fmt.Sprintf("http://%s:%d", host, q.HostPort))
		}
	}
	return urls
}

// forwardRefs are a forward spec's references, each on or off.
func forwardRefs(s ForwardSpec) map[string]bool {
	out := map[string]bool{}
	for _, r := range s.On {
		out[r] = true
	}
	for _, r := range s.Off {
		out[r] = false
	}
	return out
}
