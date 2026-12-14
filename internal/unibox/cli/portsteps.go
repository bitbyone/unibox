package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/tobola/unibox/internal/unibox"
)

// forward switches a running sandbox's ports as a forward spec says, each
// switched on published on the host port its mapping says, else on its
// own number, and says of each where it is now.
func (o *options) forward(ctx context.Context, s unibox.ForwardSpec) ([]string, error) {
	env, err := o.manager.Config.LoadEnv(o.manager.EnvOfSandbox(s.Sandbox))
	if err != nil {
		return nil, err
	}
	// The env's ports, and those its tasks' projects name.
	ports, err := o.manager.PortsOf(s.Sandbox)
	if err != nil {
		return nil, err
	}
	switches := map[string]bool{}
	for _, list := range []struct {
		refs []string
		on   bool
	}{{s.On, true}, {s.Off, false}} {
		for _, ref := range list.refs {
			key, ok := unibox.ForwardSwitch(ports, ref, list.on)
			if !ok {
				return nil, fmt.Errorf("env %s names no port %s; add it first, as a port of yours", env.Name, ref)
			}
			switches[key] = list.on
		}
	}
	if err := o.manager.SwitchPorts(ctx, s.Sandbox, switches); err != nil {
		return nil, err
	}
	states, _, err := o.manager.SandboxPorts(ctx, s.Sandbox)
	if err != nil {
		return nil, err
	}
	said := []string{}
	for key := range switches {
		name, _, _ := strings.Cut(key, "=")
		for _, st := range states {
			if st.Name != name {
				continue
			}
			if st.On {
				said = append(said, fmt.Sprintf("%s: on at %s", name, cmpOr(strings.Join(st.URLs(), " "), st.Spec)))
			} else {
				said = append(said, name+": off")
			}
		}
	}
	return said, nil
}

// applyForward switches ports as a step says, and says where they are.
func (o *options) applyForward(ctx context.Context, s unibox.ForwardSpec) error {
	said, err := o.forward(ctx, s)
	if err != nil {
		return fmt.Errorf("switching the ports of sandbox %s: %w", s.Sandbox, err)
	}
	for _, line := range said {
		fmt.Fprintln(o.output, line)
	}
	return nil
}

// applyPort names a port of the person's as its spec says - or, one the
// env names already, says only whether it is on at each start - and
// publishes or stops it in the running sandboxes it reaches.
func (o *options) applyPort(ctx context.Context, s unibox.PortNameSpec) error {
	scope, on := s.ConfigScope(), s.Default == "on"
	named := false
	if s.Scope != "global" {
		if env, err := o.manager.Config.LoadEnv(*s.Env); err == nil {
			_, named = env.Ports[s.Name]
		}
	}
	var err error
	if named {
		err = o.manager.SetPortDefault(scope, s.Name, &on)
	} else {
		err = o.manager.AddPort(scope, s.Name, s.Mapping(), on)
	}
	if err == nil {
		err = o.manager.SyncScopePorts(ctx, scope)
	}
	if err != nil {
		return fmt.Errorf("port %s: %w", s.Name, err)
	}
	if named {
		fmt.Fprintf(o.output, "port %s is %s at each start %s\n", s.Name, s.Default, o.scopeText(scope))
	} else {
		fmt.Fprintf(o.output, "named port %s, %s, %s at each start %s\n", s.Name, s.Mapping(), s.Default, o.scopeText(scope))
	}
	return nil
}

// applyPortRemove forgets a port of the person's, and stops publishing it.
func (o *options) applyPortRemove(ctx context.Context, s unibox.PortRemoveSpec) error {
	scope := s.ConfigScope()
	err := o.manager.RemovePort(scope, s.Name)
	if err == nil {
		err = o.manager.SyncScopePorts(ctx, scope)
	}
	if err != nil {
		return fmt.Errorf("port %s: %w", s.Name, err)
	}
	fmt.Fprintf(o.output, "forgot port %s %s\n", s.Name, o.scopeText(scope))
	return nil
}

// portStepText is a port step as the person reads it in a plan.
func portStepText(st unibox.Step) string {
	switch {
	case st.Port != nil:
		s := st.Port
		where := "every env"
		if s.Scope == "env" {
			where = "env " + *s.Env
		} else if s.Scope == "env-repo" {
			where = "every env of env " + *s.Env + "'s repository"
		}
		return fmt.Sprintf("port %s  %s  %s\n", portOn.Render(s.Name), clonePath.Render(fmt.Sprintf("localhost:%d → sandbox %d", s.HostPort, s.Port)), portHelp.Render(where+", "+s.Default+" at each start, yours"))
	case st.PortRemove != nil:
		s := st.PortRemove
		return fmt.Sprintf("forget your port %s  %s\n", portOn.Render(s.Name), portHelp.Render(s.Scope+" "+deref(s.Env)))
	}
	s := st.Forward
	parts := []string{}
	if len(s.On) > 0 {
		parts = append(parts, "on: "+strings.Join(s.On, ", "))
	}
	if len(s.Off) > 0 {
		parts = append(parts, "off: "+strings.Join(s.Off, ", "))
	}
	return fmt.Sprintf("switch ports of sandbox %s now  %s\n", portOn.Render(s.Sandbox), strings.Join(parts, "; "))
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
