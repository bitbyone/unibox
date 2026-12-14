package unibox

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tobola/unibox/internal/unibox/api"
)

func TestAProjectsPortsArePublishedWhileATaskHasIt(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	f.occupied = map[int]bool{6006: true}
	write(t, teamFileOf(m), "ports:\n  vite: {port: '5173:5173', default: off}\n")
	_, host := remoteFixture(t)
	host, _ = filepath.EvalSymlinks(host)
	write(t, filepath.Join(host, ProjectFile), `ports:
  vite: {port: '5173:5173', default: on}
  storybook: {port: '6006:6006', description: stories, default: on}
  open: {port: '0.0.0.0:7000:7000', default: on}
  docs: {port: '8000:8000'}
skills: a newer unibox's
`)
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Prepare(ctx, Request{Sandbox: "dev", Task: "web", Mount: true, Repositories: []RepoInput{{Source: host}}}); err != nil {
		t.Fatal(err)
	}
	// The env's vite is the project's too, switched on; storybook's host
	// port is taken, so it is on another.
	ports := f.hostPorts("dev")
	if len(ports) != 2 || ports[0] != 5173 || ports[1] < 49152 {
		t.Fatalf("%v", ports)
	}
	log := m.Log.(*bytes.Buffer).String()
	for _, said := range []string{"host port 6006 is taken", "port open of repository host's .unibox.yaml is left out"} {
		if !strings.Contains(log, said) {
			t.Fatalf("%q not told:\n%s", said, log)
		}
	}
	states, _, err := m.SandboxPorts(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, s := range states {
		names = append(names, s.Name)
		if s.Name == "host-storybook" && (!s.On || s.From != FromProject || s.Project != "host" || len(s.Published) != 1) {
			t.Fatalf("%+v", s)
		}
		if s.Name == "host-docs" && s.On {
			t.Fatalf("a port off at start was published: %+v", s)
		}
	}
	if !slices.Equal(names, []string{"host-docs", "host-storybook", "vite"}) {
		t.Fatalf("%v", names)
	}
	// A start again keeps storybook where it is while its own is taken.
	if _, err := m.Prepare(ctx, Request{Task: "web"}); err != nil {
		t.Fatal(err)
	}
	if again := f.hostPorts("dev"); !slices.Equal(again, ports) {
		t.Fatalf("%v, was %v", again, ports)
	}
	if err := m.Remove(ctx, "dev", "web", true); err != nil {
		t.Fatal(err)
	}
	if left := f.hostPorts("dev"); len(left) != 0 {
		t.Fatalf("%v", left)
	}
}

func TestAProjectsPortGivesWayToTheEnvsAndYours(t *testing.T) {
	t.Parallel()
	env := map[string]Port{
		"vite": {Spec: "5173:5173", From: FromEnv, DefaultFrom: FromEnv},
		"api":  {Spec: "8080:8080", From: FromEnv, DefaultFrom: FromYours},
	}
	repo := func(name string, context bool, ports map[string]api.RepoPort) api.Repository {
		return api.Repository{Name: name, Context: context, Ports: ports}
	}
	b := api.Sandbox{Tasks: []api.Task{
		{ID: "a", Repositories: []api.Repository{
			repo("fe", false, map[string]api.RepoPort{"vite": {Port: "5173:5173", Default: true}, "api": {Port: "8080:8080", Default: true}, "sb": {Port: "6006:6006", Default: true}}),
			repo("adrs", true, map[string]api.RepoPort{"site": {Port: "4000:4000", Default: true}}),
		}},
		{ID: "b", Repositories: []api.Repository{
			repo("fe", false, map[string]api.RepoPort{"sb": {Port: "6006:6006", Default: true}}),
			repo("docs", false, map[string]api.RepoPort{"sb": {Port: "6006:6006", Default: true}}),
		}},
	}}
	ports, notes := sandboxPorts(env, b)
	if !ports["vite"].Default || ports["vite"].DefaultFrom != FromProject {
		t.Fatalf("the env's port was not switched on: %+v", ports["vite"])
	}
	if ports["api"].Default {
		t.Fatal("a project switched on a port the person has off")
	}
	if p := ports["fe-sb"]; p.Project != "fe" || !p.Default || len(ports) != 3 {
		t.Fatalf("%v", ports)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "port sb of repository docs is port 6006 in the sandbox, which fe-sb has already") {
		t.Fatalf("%v", notes)
	}
}

func TestATakenHostPortOfTheEnvsStopsNoStart(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	f.occupied = map[int]bool{8080: true}
	write(t, teamFileOf(m), "ports:\n  api: {port: '8080:8080', default: on}\n")
	if _, err := m.Create(context.Background(), Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	if ports := f.hostPorts("dev"); len(ports) != 1 || ports[0] == 8080 {
		t.Fatalf("%v", ports)
	}
	if !strings.Contains(m.Log.(*bytes.Buffer).String(), "port api of sandbox dev: host port 8080 is taken") {
		t.Fatal(m.Log)
	}
}
