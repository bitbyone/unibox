package unibox

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/tobola/unibox/internal/unibox/api"
	"gopkg.in/yaml.v3"
)

// ProjectFile is the file of unibox's own a project keeps at its root,
// naming the ports its dev servers listen on; a dot apart from an env
// repository's unibox.yaml, which says what every env of it is.
const ProjectFile = ".unibox.yaml"

// projectMark starts each project's file in what projectPortsScript says.
const projectMark = "\x1e"

// projectPortsScript prints the ProjectFile of each repository of a task a
// task works in, each after a mark and the repository's name: a mounted
// checkout's as well, read where the task has it. A context repository
// runs no dev server, so it names none.
func projectPortsScript(t api.Task) string {
	names := []string{}
	for _, r := range t.Repositories {
		if !r.Context {
			names = append(names, Quote(r.Name))
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "cd " + Quote(t.Directory) + " || exit 0\nfor r in " + strings.Join(names, " ") + `; do
	f="$r/` + ProjectFile + `"
	[ -f "$f" ] || continue
	printf '` + projectMark + `%s\n' "$r"
	head -c 65536 "$f"
	printf '\n'
done
`
}

// readProjectPorts reads the ports each repository of a task names in its
// ProjectFile into the task, and says whether they changed. A file that
// does not read, or a port it names wrongly, is told and left out: a
// project's file never stops a task.
func (m *Manager) readProjectPorts(ctx context.Context, b api.Sandbox, t *api.Task) bool {
	script := projectPortsScript(*t)
	found := map[string]map[string]api.RepoPort{}
	if script != "" {
		out, err := guestOutput(ctx, m.SBX, b.Name, "sh", "-c", script)
		if err != nil {
			fmt.Fprintf(m.Log, "the projects' ports of task %s were not read: %v\n", t.Name(), err)
			return false
		}
		for _, part := range strings.Split(out, projectMark)[1:] {
			repo, text, _ := strings.Cut(part, "\n")
			found[repo] = m.parseProjectPorts(repo, text)
		}
	}
	changed := false
	for i, r := range t.Repositories {
		ports := found[r.Name]
		if len(ports) == 0 {
			ports = nil
		}
		if !maps.Equal(r.Ports, ports) {
			t.Repositories[i].Ports, changed = ports, true
		}
	}
	return changed
}

// parseProjectPorts reads the ports of a project's file. Other keys are
// left be, as a newer unibox may read them.
func (m *Manager) parseProjectPorts(repo, text string) map[string]api.RepoPort {
	var doc struct {
		Ports map[string]yaml.Node `yaml:"ports"`
	}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		fmt.Fprintf(m.Log, "%s of repository %s does not read, so its ports are left out: %v\n", ProjectFile, repo, err)
		return nil
	}
	out := map[string]api.RepoPort{}
	for _, name := range sortedKeys(doc.Ports) {
		node := doc.Ports[name]
		var p TeamPort
		err := node.Decode(&p)
		if err == nil && !portName.MatchString(name) {
			err = fmt.Errorf("a port's name is lower case letters, digits and dashes, starting with a letter")
		}
		if err == nil {
			err = projectSpec(p.Spec)
		}
		if err != nil {
			fmt.Fprintf(m.Log, "port %s of repository %s's %s is left out: %v\n", name, repo, ProjectFile, err)
			continue
		}
		out[name] = api.RepoPort{Port: p.Spec, Description: p.Description, Default: p.Default}
	}
	return out
}

// projectSpec checks a port a project names: a spec, published on this
// machine's loopback alone - a project's file is anyone's who can push to
// it, and opens nothing of the sandbox to the network.
func projectSpec(spec string) error {
	p, err := ParsePortSpec(spec)
	if err != nil {
		return err
	}
	switch p.HostIP {
	case "", "127.0.0.1", "localhost", "::1":
		return nil
	}
	return fmt.Errorf("%s publishes on %s; a project's port is published on this machine's loopback alone", spec, p.HostIP)
}

// sandboxPortKey is what tells one port in a sandbox from another: its
// number and protocol.
func sandboxPortKey(p PortSpec) string {
	return fmt.Sprintf("%d/%s", p.SandboxPort, cmp.Or(p.Protocol, "tcp"))
}

// sandboxPorts are a sandbox's ports: its env's, and those the projects of
// its tasks name, each as <repository>-<name>. A project's port the env
// has already - the same port in the sandbox - is the env's: a project
// that has it on at start switches it on, unless the person's config.yaml
// says it is off; another project's of the same port in the sandbox is
// told and left out, the first task's standing.
func sandboxPorts(env map[string]Port, b api.Sandbox) (map[string]Port, []string) {
	out := maps.Clone(env)
	if out == nil {
		out = map[string]Port{}
	}
	notes := []string{}
	taken := map[string]string{}
	for _, name := range sortedKeys(env) {
		if p, err := ParsePortSpec(env[name].Spec); err == nil {
			taken[sandboxPortKey(p)] = name
		}
	}
	for _, t := range b.Tasks {
		for _, r := range t.Repositories {
			if r.Context {
				continue
			}
			for _, pname := range sortedKeys(r.Ports) {
				rp := r.Ports[pname]
				spec, err := ParsePortSpec(rp.Port)
				if err != nil {
					continue
				}
				name := r.Name + "-" + pname
				if had, ok := taken[sandboxPortKey(spec)]; ok {
					p := out[had]
					switch {
					case p.From != FromProject:
						if rp.Default && !p.Default && !IsYours(p.DefaultFrom) {
							p.Default, p.DefaultFrom = true, FromProject
							out[had] = p
						}
					case had != name:
						notes = append(notes, fmt.Sprintf("port %s of repository %s is port %d in the sandbox, which %s has already; it is left out", pname, r.Name, spec.SandboxPort, had))
					}
					continue
				}
				if _, clash := out[name]; clash {
					notes = append(notes, fmt.Sprintf("port %s of repository %s would be %s, which the env names already; it is left out", pname, r.Name, name))
					continue
				}
				out[name] = Port{Spec: rp.Port, Default: rp.Default, Description: rp.Description, From: FromProject, DefaultFrom: FromProject, Project: r.Name}
				taken[sandboxPortKey(spec)] = name
			}
		}
	}
	return out, notes
}

// PortsOf are a sandbox's ports by name: its env's and its projects'.
func (m *Manager) PortsOf(sandbox string) (map[string]Port, error) {
	b, env, err := m.Definition(Request{Sandbox: sandbox})
	if err != nil {
		return nil, err
	}
	ports, _ := sandboxPorts(env.Ports, b)
	return ports, nil
}

// resyncPorts brings a running sandbox's ports to its tasks as they are
// now, after a task or a repository of one came or went; the caller holds
// its guard. What fails is told: the sandbox's next start tries again.
func (m *Manager) resyncPorts(ctx context.Context, name string) {
	b, env, err := m.Definition(Request{Sandbox: name})
	if err != nil || b.State == "missing" {
		return
	}
	box, exists, err := m.findBox(ctx, b)
	if err != nil || !exists || box.State != "running" {
		return
	}
	if err := m.syncPorts(ctx, &b, env); err != nil {
		fmt.Fprintf(m.Log, "ports of sandbox %s stay as they were until it next starts: %v\n", name, err)
	}
}
