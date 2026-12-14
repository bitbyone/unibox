package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tobola/unibox/internal/unibox"
)

func TestThingsOfYoursMoveBetweenScopes(t *testing.T) {
	t.Parallel()
	paths := cliFixture(t)
	for _, args := range [][]string{
		{"repo", "add", "notes", "https://github.com/jdoe/notes.git"},
		{"port", "add", "api", "8080:8080"},
		{"var", "set", "region", "us"},
	} {
		if _, _, err := run(t, paths, "", args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	for _, args := range [][]string{
		{"repo", "move", "notes", "every"},
		{"port", "move", "api", "every"},
		{"var", "move", "region", "every"},
	} {
		if out, _, err := run(t, paths, "", args...); err != nil || !strings.Contains(out, "for every env now") {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	cfg, _ := paths.LoadConfig()
	if cfg.Repos["notes"].URL == "" || cfg.Envs["dev"].Repos != nil || cfg.Ports["api"].Spec != "8080:8080" || cfg.Envs["dev"].Ports != nil {
		t.Fatalf("%+v %+v", cfg.Repos, cfg.Envs["dev"])
	}
	if v, _ := paths.LoadEnvValues(); v.Args["region"] != "us" || v.Envs["dev"]["region"] != "" {
		t.Fatalf("%+v", v)
	}
	// Back to the env, and a team's is not yours to move.
	if _, _, err := run(t, paths, "", "repo", "move", "notes", "env"); err != nil {
		t.Fatal(err)
	}
	if cfg, _ = paths.LoadConfig(); cfg.Envs["dev"].Repos["notes"].URL == "" || cfg.Repos != nil {
		t.Fatalf("%+v", cfg.Repos)
	}
	if _, _, err := run(t, paths, "", "repo", "move", "nope", "every"); err == nil {
		t.Fatal("a repository no one names moved")
	}
	// What the env says of a port of every env stays when the port moves
	// there; --from says which of the two moves.
	if _, _, err := run(t, paths, "", "port", "default", "api", "off"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, paths, "", "port", "move", "api", "env", "--from", "every"); err != nil {
		t.Fatal(err)
	}
	cfg, _ = paths.LoadConfig()
	if p := cfg.Envs["dev"].Ports["api"]; p.Spec != "8080:8080" || p.Default || cfg.Ports != nil {
		t.Fatalf("%+v %+v", cfg.Envs["dev"].Ports, cfg.Ports)
	}
}

// Serial: it puts a stand-in sbx on PATH.
func TestANetworkRuleOfEverySandboxIsEachSandboxsAndMoves(t *testing.T) {
	log := fakeSBX(t)
	paths := unibox.Paths{Config: t.TempDir(), Cache: t.TempDir()}
	t.Setenv("UNIBOX_SANDBOX", "dev")
	// Every sandbox is every sandbox of unibox's.
	addSandboxes(t, paths, "dev")
	if err := os.WriteFile(filepath.Join(filepath.Dir(log), "boxes"), []byte(`[{"name":"dev","status":"running"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _, err := run(t, paths, "", "network", "allow", "registry.npmjs.org", "-g"); err != nil || !strings.Contains(out, "every sandbox may reach registry.npmjs.org") {
		t.Fatalf("%v %s", err, out)
	}
	cfg, _ := paths.LoadConfig()
	if len(cfg.Network) != 1 || cfg.Sandboxes != nil {
		t.Fatalf("%+v %+v", cfg.Network, cfg.Sandboxes)
	}
	if !strings.Contains(calls(t, log), "policy allow network --sandbox dev registry.npmjs.org") {
		t.Fatalf("%s", calls(t, log))
	}
	if out, _, err := run(t, paths, "", "network", "move", "registry.npmjs.org", "sandbox"); err != nil || !strings.Contains(out, "sandbox dev's now") {
		t.Fatalf("%v %s", err, out)
	}
	cfg, _ = paths.LoadConfig()
	if len(cfg.Network) != 0 || len(cfg.Sandboxes["dev"].Network) != 1 {
		t.Fatalf("%+v %+v", cfg.Network, cfg.Sandboxes)
	}
	if out, _, err := run(t, paths, "", "network", "ls", "--json"); err != nil || !strings.Contains(out, `"scope": "sandbox"`) {
		t.Fatalf("%v %s", err, out)
	}
	// Several move at once, each from where it is said.
	if _, _, err := run(t, paths, "", "network", "allow", "a.example.com", "b.example.com"); err != nil {
		t.Fatal(err)
	}
	if out, _, err := run(t, paths, "", "network", "move", "a.example.com", "b.example.com", "registry.npmjs.org", "every"); err != nil || !strings.Contains(out, "are every sandbox's now") {
		t.Fatalf("%v %s", err, out)
	}
	if cfg, _ = paths.LoadConfig(); len(cfg.Network) != 3 || len(cfg.Sandboxes["dev"].Network) != 0 {
		t.Fatalf("%+v %+v", cfg.Network, cfg.Sandboxes)
	}
	if _, _, err := run(t, paths, "", "network", "allow", "x.example.com", "-g", "-s", "dev"); err == nil {
		t.Fatal("-g and -s were taken together")
	} // A rule sbx was given for the sandbox itself is no rule of every
	// sandbox's to take away.
	if _, _, err := run(t, paths, "", "network", "rm", "ads.example.com", "-g"); err == nil {
		t.Fatal("a rule never said for every sandbox was removed from it")
	}
	if strings.Contains(calls(t, log), "--resource ads.example.com") {
		t.Fatalf("%s", calls(t, log))
	}
}

func TestARefusedHostIsWidenedToAnyPortOrItsSubdomains(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ host, how, want string }{
		{"apt.postgresql.org:80", "exact", "apt.postgresql.org:80"},
		{"apt.postgresql.org:80", "port", "apt.postgresql.org"},
		{"apt.postgresql.org:80", "sub", "*.postgresql.org"},
		{"_http._tcp.apt.postgresql.org", "deep", "**.postgresql.org"},
		{"cdn.example.co.uk:443", "deep", "**.example.co.uk"},
		{"example.com:443", "sub", "example.com"},
		{"example.co.uk", "sub", "example.co.uk"},
		{"10.0.0.1:5432", "deep", "10.0.0.1"},
	} {
		if got := widenHost(c.host, c.how); got != c.want {
			t.Errorf("%s %s: %s, not %s", c.host, c.how, got, c.want)
		}
	}
	if got := widenHosts([]string{"a.npmjs.org:443", "b.npmjs.org"}, "sub"); !slices.Equal(got, []string{"*.npmjs.org"}) {
		t.Fatalf("%v", got)
	}
}
