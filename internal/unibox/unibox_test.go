package unibox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tobola/unibox/internal/testenv"
	"github.com/tobola/unibox/internal/unibox/api"
)

func TestMain(m *testing.M) {
	testenv.Tools = append(testenv.Tools, "base64", "awk", "bash")
	testenv.Main(m)
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
func TestCloneURLsLoseCredentialsAndAmbiguousSSHIsRefused(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{"https://user:fake-secret@example.com/team/repo.git?token=fake": "https://example.com/team/repo.git", "git@example.com:team/repo.git": "https://example.com/team/repo.git", "ssh://git@example.com/team/repo.git": "https://example.com/team/repo.git"} {
		got, err := CloneURL(raw)
		if err != nil || got != want {
			t.Fatalf("%s: %s %v", raw, got, err)
		}
	}
	for _, raw := range []string{"ssh://git@example.com:2222/team/repo.git", "file:///tmp/repo", "/tmp/repo", "http://example.com/repo.git"} {
		if _, err := CloneURL(raw); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}

func TestStateWritesDoNotLoseConcurrentTasks(t *testing.T) {
	t.Parallel()
	paths := Paths{Config: t.TempDir(), Cache: t.TempDir(), Data: t.TempDir()}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- paths.State(func(s *State) error {
				name := fmt.Sprintf("box-%d", i)
				s.Sandboxes[name] = api.Sandbox{Name: name}
				return nil
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	state, err := paths.ReadState()
	if err != nil || len(state.Sandboxes) != 20 {
		t.Fatalf("state count %d: %v", len(state.Sandboxes), err)
	}
	info, _ := os.Stat(filepath.Join(paths.Config, "state.json"))
	if info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}
}

func TestNoSandboxIsCreatedBeforeTheNetworkPolicyIsChosen(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	ctx := context.Background()
	if err := m.Paths.SaveEnvValues(EnvValues{Envs: map[string]map[string]string{"dev": {"user": "person"}}}); err != nil {
		t.Fatal(err)
	}
	f.policyUnchosen = true
	check, err := m.Check(ctx, Request{Sandbox: "box", Env: "dev", Repositories: []RepoInput{{Source: t.TempDir()}}})
	if err != nil || check.Ready || !slices.ContainsFunc(check.Needs, func(n api.Need) bool { return n.Code == "network_policy" }) {
		t.Fatalf("%+v %v", check, err)
	}
	if _, err := m.Create(ctx, Request{Sandbox: "box", Env: "dev"}, false); err == nil || !strings.Contains(err.Error(), "unibox network init") || len(f.called("env create")) != 0 {
		t.Fatalf("%v %v", err, f.calls)
	}
	if b, _, _ := m.Definition(Request{Sandbox: "box", Env: "dev"}); b.State != "missing" {
		t.Fatalf("the refused sandbox was recorded as %s", b.State)
	}
}

func TestASandboxIsCreatedFromItsEnvWithTheArgsAndKnowsItsAgent(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	ctx := context.Background()
	if err := m.Paths.SaveEnvValues(EnvValues{Envs: map[string]map[string]string{"dev": {"user": "person"}}}); err != nil {
		t.Fatal(err)
	}
	b, err := m.Create(ctx, Request{Sandbox: "box", Env: "dev"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != "id-1" || b.Env != "dev" || b.Agent != "claude" || strings.Join(b.AgentCommand, " ") != "claude --dangerously-skip-permissions" || b.Fingerprint == "" {
		t.Fatalf("%+v", b)
	}
	if calls := f.called("env create box "); len(calls) != 1 || !strings.HasSuffix(calls[0], "dev.sbxenv.yaml") {
		t.Fatalf("%v", f.calls)
	}
	// The args reach sbx in a file of their own, gone once it is read.
	if f.args != "user=person\n" {
		t.Fatalf("%q", f.args)
	}
	if left, _ := os.ReadDir(filepath.Join(m.Paths.Cache, "args")); len(left) != 0 {
		t.Fatalf("the args file stayed: %v", left)
	}
	if _, err := os.Stat(filepath.Join(f.root, "box", "state", "runs")); err != nil {
		t.Fatal("the sandbox was not readied for tasks")
	}
	if _, err := m.Create(ctx, Request{Sandbox: "box", Env: "dev"}, false); err == nil || !strings.Contains(err.Error(), "exists already") {
		t.Fatalf("%v", err)
	}
	// Named by its env alone, the sandbox is the env's.
	if b, _, err := m.Definition(Request{Env: "dev"}); err != nil || b.Name != "dev" || b.State != "missing" {
		t.Fatalf("%v %+v", err, b)
	}
	if _, _, err := m.Definition(Request{Sandbox: "fresh"}); err == nil || !strings.Contains(err.Error(), "pass -e") {
		t.Fatalf("%v", err)
	}
	if _, _, err := m.Definition(Request{Sandbox: "box", Env: "other"}); err == nil {
		t.Fatal("another env was taken for an existing sandbox")
	}
}

func TestACreationThatDidNotFinishIsTriedAgain(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	ctx := context.Background()
	f.failCreate = true
	if _, err := m.Create(ctx, Request{Sandbox: "box", Env: "dev"}, false); err == nil {
		t.Fatal("a failed creation passed")
	}
	f.failCreate = false
	if b, err := m.Create(ctx, Request{Sandbox: "box", Env: "dev"}, false); err != nil || b.State != "running" || b.ID != "id-1" {
		t.Fatalf("%v %+v", err, b)
	}
	// sbx made it, and unibox stopped before readying it: it is readied
	// without being created again.
	if err := m.Paths.State(func(s *State) error {
		b := s.Sandboxes["box"]
		b.State = "creating"
		s.Sandboxes["box"] = b
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if b, err := m.Create(ctx, Request{Sandbox: "box", Env: "dev"}, false); err != nil || b.State != "running" || b.ID != "id-1" || f.creates != 1 {
		t.Fatalf("%v %+v %d", err, b, f.creates)
	}
}

func TestAMissingArgStopsBeforeSbx(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	file := m.Config.Envs["dev"].Files[0]
	write(t, file, "schemaVersion: \"1\"\nargs:\n  user:\n    required: true\n    description: Your user name\nkits: [../kits/agent]\n")
	ctx := context.Background()
	check, err := m.Check(ctx, Request{Env: "dev"})
	if err != nil || check.Ready || len(check.Needs) != 1 || check.Needs[0].Code != "arg_missing" || !strings.Contains(check.Needs[0].Message, "unibox var set -e dev user") {
		t.Fatalf("%v %+v", err, check)
	}
	if _, err := m.Create(ctx, Request{Env: "dev"}, false); err == nil {
		t.Fatal("created without a required arg")
	}
	if f.creates != 0 {
		t.Fatal("sbx was asked")
	}
}

func TestASandboxUniboxDidNotMakeIsAdoptedOnlyWhenAskedAndKeptUnlessForced(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	ctx := context.Background()
	f.boxes = []Box{{Name: "dev", State: "running", ID: "theirs"}}
	if _, err := m.Create(ctx, Request{Env: "dev"}, false); err == nil || !strings.Contains(err.Error(), "--adopt") {
		t.Fatalf("%v", err)
	}
	if _, err := m.Create(ctx, Request{Sandbox: "absent", Env: "dev"}, true); err == nil {
		t.Fatal("adopted what sbx does not have")
	}
	b, err := m.Create(ctx, Request{Env: "dev"}, true)
	if err != nil || !b.Adopted || b.ID != "theirs" || b.Agent != "claude" {
		t.Fatalf("%v %+v", err, b)
	}
	if err := m.Recreate(ctx, "dev", false); err == nil || !strings.Contains(err.Error(), "adopted") {
		t.Fatalf("%v", err)
	}
	if err := m.Remove(ctx, "dev", "", false); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("%v", err)
	}
	if err := m.Destroy(ctx, DestroyOptions{}); err != nil {
		t.Fatal(err)
	}
	if f.removes != 0 || len(f.boxes) != 1 {
		t.Fatal("destroy removed an adopted sandbox")
	}
	if s, _ := m.Paths.ReadState(); len(s.Sandboxes) != 0 {
		t.Fatal("destroy kept the adopted sandbox's record")
	}
}

func TestASandboxReplacedOutsideUniboxIsNotRemoved(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	f.boxes[0].ID = "someone-else"
	if err := m.Remove(ctx, "dev", "", false); err == nil || !strings.Contains(err.Error(), "replaced outside unibox") {
		t.Fatalf("%v", err)
	}
	if f.removes != 0 {
		t.Fatal("a foreign sandbox was removed")
	}
}

func TestAChangedEnvIsToldAndAppliedOnlyByRecreate(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	ctx := context.Background()
	b, err := m.Create(ctx, Request{Env: "dev"}, false)
	if err != nil {
		t.Fatal(err)
	}
	file := m.Config.Envs["dev"].Files[0]
	data, _ := os.ReadFile(file)
	write(t, file, string(data)+"bindings:\n  github: {apiKey: {domains: [api.github.com]}}\n")
	check, err := m.Check(ctx, Request{Env: "dev"})
	if err != nil || !check.Ready || len(check.Needs) != 1 || check.Needs[0].Code != "env_changed" || !check.Needs[0].Warning {
		t.Fatalf("%v %+v", err, check)
	}
	log := m.Log.(*bytes.Buffer)
	log.Reset()
	if err = m.ensure(ctx, &b, mustEnv(t, m), false, false); err != nil {
		t.Fatal(err)
	}
	if f.creates != 1 || !strings.Contains(log.String(), "unibox sandbox recreate dev applies it") {
		t.Fatalf("%d creates; %s", f.creates, log)
	}
	// A session blocks recreating it.
	usage, err := m.usage("dev", true)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Recreate(ctx, "dev", false); err == nil {
		t.Fatal("recreated a sandbox in use")
	}
	if err = m.Stop(ctx, "dev"); err == nil {
		t.Fatal("stopped a sandbox in use")
	}
	usage.Close()
	if err = m.Recreate(ctx, "dev", false); err != nil {
		t.Fatal(err)
	}
	b, _ = m.sandbox("dev")
	if f.creates != 2 || f.envRemoves != 1 || b.ID != "id-2" {
		t.Fatalf("%d creates, %d env removals, %+v", f.creates, f.envRemoves, b)
	}
	if check, _ = m.Check(ctx, Request{Env: "dev"}); len(check.Needs) != 0 {
		t.Fatalf("%+v", check.Needs)
	}
}

func mustEnv(t *testing.T, m *Manager) Env {
	t.Helper()
	env, err := m.Config.LoadEnv("dev")
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func TestPruneForgetsWhatSbxNoLongerHas(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	ctx := context.Background()
	for _, name := range []string{"one", "two"} {
		if _, err := m.Create(ctx, Request{Sandbox: name, Env: "dev"}, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Remove(ctx, "one"); err != nil {
		t.Fatal(err)
	}
	gone, err := m.Prune(ctx)
	if err != nil || len(gone) != 1 || gone[0] != "one" {
		t.Fatalf("%v %v", err, gone)
	}
	boxes, _ := m.List(ctx)
	if len(boxes) != 1 || boxes[0].Name != "two" || boxes[0].State != "running" {
		t.Fatalf("%+v", boxes)
	}
}

func TestNeededSecretsAreTheKitsCredentialsAndTheEnvsBindings(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	file := m.Config.Envs["dev"].Files[0]
	data, _ := os.ReadFile(file)
	write(t, file, string(data)+"bindings:\n  github: {apiKey: {domains: [api.github.com]}}\n")
	f.secrets = []Secret{{Scope: "global", Name: "github"}, {Scope: "other", Name: "anthropic"}}
	logins, err := m.NeededSecrets(context.Background(), mustEnv(t, m), "dev")
	if err != nil || len(logins) != 2 {
		t.Fatalf("%v %+v", err, logins)
	}
	if logins[0].Service != "anthropic" || logins[0].Stored || logins[0].Optional || len(logins[0].Kits) != 1 {
		t.Fatalf("%+v", logins[0])
	}
	if logins[1].Service != "github" || !logins[1].Stored || logins[1].Scope != "global" {
		t.Fatalf("%+v", logins[1])
	}
	// Without a sandbox, a token stored for the one the env creates is
	// stored all the same; the kits are not read again.
	env := mustEnv(t, m)
	f.mu.Lock()
	f.secrets = []Secret{{Scope: env.SandboxName(), Name: "anthropic"}}
	f.kits = nil
	f.mu.Unlock()
	logins, err = m.NeededSecrets(context.Background(), env, "")
	if err != nil || !logins[0].Stored || logins[0].Scope != env.SandboxName() || len(logins[0].Kits) != 1 {
		t.Fatalf("%v %+v", err, logins)
	}
}

func TestABindingTheTeamSaysOptionalIsOfferedNotNeeded(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	file := m.Config.Envs["dev"].Files[0]
	data, _ := os.ReadFile(file)
	write(t, file, string(data)+"bindings:\n  jira: {apiKey: {domains: [example.atlassian.net]}}\n")
	write(t, TeamFile(file), "secrets:\n  jira:\n    optional: true\n    page: https://id.atlassian.com/manage-profile/security/api-tokens\n")
	logins, err := m.NeededSecrets(context.Background(), mustEnv(t, m), "dev")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(logins, func(l NeededSecret) bool { return l.Service == "jira" })
	if i < 0 || !logins[i].Optional || !logins[i].Offered || logins[i].Stored {
		t.Fatalf("%+v", logins)
	}
	// A kit's own optional credential stays one init does not offer.
	for _, l := range logins {
		if l.Service != "jira" && l.Offered {
			t.Fatalf("%+v", l)
		}
	}
}

func TestTheCopilotTokenIsAskedForBeforeGitHubs(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	// The kit asks for github first.
	for ref, k := range f.kits {
		k.Credentials = []KitCredential{{Service: "github"}, {Service: "copilot"}}
		f.kits[ref] = k
	}
	logins, err := m.NeededSecrets(context.Background(), mustEnv(t, m), "dev")
	if err != nil {
		t.Fatal(err)
	}
	order := []string{}
	for _, l := range logins {
		order = append(order, l.Service)
	}
	if !slices.Equal(order, []string{"copilot", "github"}) {
		t.Fatalf("%v", order)
	}
}

func TestATokenTypedAnewLeavesTheItemAnotherServiceReads(t *testing.T) {
	t.Parallel()
	shared := EnvSecret{Command: "read", Keychain: "env/team/copilot"}
	c := Config{Envs: map[string]EnvConfig{"team": {Secrets: map[string]EnvSecret{"copilot": shared, "github": shared}}}}
	if got := c.FreeKeychainItem(SecretScope{Env: "team"}, "copilot"); got != "env/team/copilot-2" {
		t.Fatal(got)
	}
	if ways := c.SameServiceWays(SecretScope{Env: "team"}, "github"); len(ways) != 1 || ways[0].ID != "copilot" || *ways[0].Keep != shared {
		t.Fatalf("%+v", ways)
	}
}

func TestATokenTwoEnvsSendToDifferentHostsIsTold(t *testing.T) {
	t.Parallel()
	var kit Kit
	// The shape sbx kit inspect --json gives a kit's credentials in.
	if err := json.Unmarshal([]byte(`{"credentials":[{"service":"gitlab","apiKey":{"inject":[{"domain":"gitlab.acme.com"},{"domain":"gitlab.acme.com"}]}}]}`), &kit); err != nil {
		t.Fatal(err)
	}
	acme := kit.Credentials[0].Domains()
	if !slices.Equal(acme, []string{"gitlab.acme.com"}) {
		t.Fatalf("%v", acme)
	}
	needed := map[string][]NeededSecret{
		"dev": {{Service: "gitlab", Domains: acme}, {Service: "github", Domains: []string{"github.com"}}},
		"web": {{Service: "gitlab", Domains: []string{"gitlab.other.org"}}, {Service: "github", Domains: []string{"github.com"}}},
		"ops": {{Service: "gitlab"}},
	}
	clashes := SecretClashes(needed)
	if len(clashes) != 1 || clashes[0].Service != "gitlab" || len(clashes[0].Hosts) != 2 || clashes[0].Hosts["web"][0] != "gitlab.other.org" {
		t.Fatalf("%+v", clashes)
	}
}

func TestAnEnvsOwnTokenIsKeptForEachOfItsSandboxes(t *testing.T) {
	m, f := managerFixture(t)
	called := func(want string) bool { return len(f.called(want)) > 0 }
	ctx := context.Background()
	setSecrets := func(s map[string]EnvSecret) {
		ec := m.Config.Envs["dev"]
		ec.Secrets = s
		m.Config.Envs["dev"] = ec
	}
	setSecrets(map[string]EnvSecret{"copilot": {Command: "security find-generic-password -s copilot-2n -w"}})
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	if !called("secret set copilot --sandbox dev --command security find-generic-password -s copilot-2n -w") {
		t.Fatalf("%v", f.calls)
	}
	// A recreate takes a sandbox's own tokens away; the next start sets it
	// again, as a changed command does.
	f.mu.Lock()
	f.secrets = nil
	f.calls = nil
	f.mu.Unlock()
	setSecrets(map[string]EnvSecret{"copilot": {Command: "pass copilot-2n"}})
	if err := m.SyncOwnSecrets(ctx, "dev", ""); err != nil {
		t.Fatal(err)
	}
	if !called("secret set copilot --sandbox dev --command pass copilot-2n") {
		t.Fatalf("%v", f.calls)
	}
	// Taken out of config.yaml, sbx forgets it for the sandbox.
	setSecrets(nil)
	if err := m.SyncOwnSecrets(ctx, "dev", ""); err != nil {
		t.Fatal(err)
	}
	if !called("secret rm copilot --sandbox dev") {
		t.Fatalf("%v", f.calls)
	}
	if b, _ := m.sandbox("dev"); len(b.Secrets) != 0 {
		t.Fatalf("%v", b.Secrets)
	}
}

// TestATokenKeptAnewIsGivenToSBXAnew: sbx holds on to what a command
// printed, so a new value under the same command - a keychain item written
// again - reaches it only when its secret is removed and set again.
func TestATokenKeptAnewIsGivenToSBXAnew(t *testing.T) {
	m, f := managerFixture(t)
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	keep := func(s SecretScope, service string) {
		t.Helper()
		if err := m.SetOwnSecret(ctx, s, "dev", service, EnvSecret{Command: "read " + service, Keychain: "item/" + service}); err != nil {
			t.Fatal(err)
		}
	}
	keep(SecretScope{Env: "dev"}, "github")
	keep(SecretScope{}, "copilot")
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	keep(SecretScope{Env: "dev"}, "github")
	keep(SecretScope{}, "copilot")
	for _, want := range []string{"secret set github --sandbox dev --command read github", "secret rm copilot", "secret set copilot --command read copilot"} {
		if len(f.called(want)) == 0 {
			t.Fatalf("%s: %v", want, f.calls)
		}
	}
}

func TestATokenTheTeamDeclaresCustomIsNeededWithoutAKitAndKeptByItsPlaceholder(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	file := m.Config.Envs["dev"].Files[0]
	write(t, TeamFile(file), "secrets:\n  gitlab:\n    custom: {hosts: [gitlab.acme.com], placeholder: unibox-gitlab-token}\n")
	// A service's token of the same name is not it.
	f.secrets = []Secret{{Scope: "global", Name: "gitlab"}}
	logins, err := m.NeededSecrets(context.Background(), mustEnv(t, m), "dev")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(logins, func(l NeededSecret) bool { return l.Service == "gitlab" })
	if i < 0 || logins[i].Optional || logins[i].Stored || logins[i].Placeholder != "unibox-gitlab-token" || !slices.Equal(logins[i].Domains, []string{"gitlab.acme.com"}) {
		t.Fatalf("%+v", logins)
	}
	f.mu.Lock()
	f.secrets = []Secret{{Scope: "global", Type: "custom", Placeholder: "unibox-gitlab-token"}}
	f.mu.Unlock()
	logins, _ = m.NeededSecrets(context.Background(), mustEnv(t, m), "dev")
	if i = slices.IndexFunc(logins, func(l NeededSecret) bool { return l.Service == "gitlab" }); !logins[i].Stored || logins[i].Scope != "global" {
		t.Fatalf("%+v", logins[i])
	}
	write(t, TeamFile(file), "secrets:\n  gitlab:\n    custom: {hosts: [gitlab.acme.com], placeholder: short}\n")
	if _, err := m.NeededSecrets(context.Background(), mustEnv(t, m), "dev"); err == nil || !strings.Contains(err.Error(), "placeholder") {
		t.Fatalf("%v", err)
	}
}

func TestAnEnvsOwnCustomTokenIsKeptForItsSandboxesAsSBXsCustomSecret(t *testing.T) {
	m, f := managerFixture(t)
	called := func(want string) bool { return len(f.called(want)) > 0 }
	ctx := context.Background()
	file := m.Config.Envs["dev"].Files[0]
	write(t, TeamFile(file), "secrets:\n  gitlab:\n    custom: {hosts: [gitlab.acme.com], placeholder: unibox-gitlab-token}\n")
	ec := m.Config.Envs["dev"]
	ec.Secrets = map[string]EnvSecret{"gitlab": {Command: "pass gitlab"}}
	m.Config.Envs["dev"] = ec
	// One unibox kept as a service's token before goes.
	f.secrets = []Secret{{Scope: "dev", Type: "service", Name: "gitlab"}}
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	if !called("secret set-custom unibox-gitlab-token --host gitlab.acme.com --sandbox dev --command pass gitlab") || called("secret set gitlab --sandbox dev --command pass gitlab") || !called("secret rm gitlab --sandbox dev") {
		t.Fatalf("%v", f.calls)
	}
	b, _ := m.sandbox("dev")
	if b.CustomSecrets["gitlab"] != "unibox-gitlab-token" || len(b.Secrets) != 0 {
		t.Fatalf("%+v", b)
	}
	// Kept as said, it is not set again.
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	if err := m.SyncOwnSecrets(ctx, "dev", ""); err != nil {
		t.Fatal(err)
	}
	if called("secret set-custom unibox-gitlab-token --host gitlab.acme.com --sandbox dev --command pass gitlab") {
		t.Fatalf("%v", f.calls)
	}
	// Taken out of config.yaml, sbx forgets it by its placeholder.
	ec.Secrets = nil
	m.Config.Envs["dev"] = ec
	if err := m.SyncOwnSecrets(ctx, "dev", ""); err != nil {
		t.Fatal(err)
	}
	if !called("secret rm --placeholder unibox-gitlab-token --sandbox dev") {
		t.Fatalf("%v", f.calls)
	}
	if b, _ := m.sandbox("dev"); len(b.CustomSecrets) != 0 {
		t.Fatalf("%+v", b.CustomSecrets)
	}
}

func TestAGlobalTokenOfYourOwnIsGivenToSBXAgainWhenItLacksIt(t *testing.T) {
	m, f := managerFixture(t)
	called := func(want string) bool { return len(f.called(want)) > 0 }
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	if err := m.SetOwnSecret(ctx, SecretScope{}, "dev", "copilot", EnvSecret{Command: "pass copilot"}); err != nil {
		t.Fatal(err)
	}
	// sbx keeps it for every sandbox, not each its own.
	if !called("secret set copilot --command pass copilot") || called("secret set copilot --sandbox dev --command pass copilot") {
		t.Fatalf("%v", f.calls)
	}
	// Kept as given, it is not set again; forgotten, as by a reinstalled
	// sbx, it is at the next start.
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
	if err := m.SyncOwnSecrets(ctx, "dev", ""); err != nil {
		t.Fatal(err)
	}
	if called("secret set copilot --command pass copilot") {
		t.Fatalf("%v", f.calls)
	}
	f.mu.Lock()
	f.secrets = nil
	f.mu.Unlock()
	if err := m.SyncOwnSecrets(ctx, "dev", ""); err != nil {
		t.Fatal(err)
	}
	if !called("secret set copilot --command pass copilot") {
		t.Fatalf("%v", f.calls)
	}
	if err := m.RemoveOwnSecret(ctx, SecretScope{}, "", "copilot"); err != nil {
		t.Fatal(err)
	}
	state, _ := m.Paths.ReadState()
	if !called("secret rm copilot") || len(state.GlobalSecrets) != 0 || len(m.Config.Secrets) != 0 {
		t.Fatalf("%v %v %v", f.calls, state.GlobalSecrets, m.Config.Secrets)
	}
}

func TestAGlobalTokenTheTeamDeclaresCustomIsEachSandboxsUnderItsEnvsOwn(t *testing.T) {
	m, f := managerFixture(t)
	called := func(want string) bool { return len(f.called(want)) > 0 }
	ctx := context.Background()
	write(t, TeamFile(m.Config.Envs["dev"].Files[0]), "secrets:\n  gitlab:\n    custom: {hosts: [gitlab.acme.com], placeholder: unibox-gitlab-token}\n")
	// sbx's own global one, which the person's replaces.
	f.secrets = []Secret{{Scope: "global", Type: "custom", Placeholder: "unibox-gitlab-token"}}
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	if err := m.SetOwnSecret(ctx, SecretScope{}, "dev", "gitlab", EnvSecret{Command: "pass gitlab"}); err != nil {
		t.Fatal(err)
	}
	if !called("secret rm unibox-gitlab-token") || !called("secret set-custom unibox-gitlab-token --host gitlab.acme.com --sandbox dev --command pass gitlab") || called("secret set gitlab --command pass gitlab") {
		t.Fatalf("%v", f.calls)
	}
	needed, err := m.NeededSecrets(ctx, mustEnv(t, m), "dev")
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(needed, func(l NeededSecret) bool { return l.Service == "gitlab" }); i < 0 || !needed[i].Stored || needed[i].Scope != "global" || needed[i].Own != "command" {
		t.Fatalf("%+v", needed)
	}
	// The env's own stands before it, and is said to.
	if err := m.SetOwnSecret(ctx, SecretScope{Env: "dev"}, "dev", "gitlab", EnvSecret{Command: "pass gitlab-dev"}); err != nil {
		t.Fatal(err)
	}
	if !called("secret set-custom unibox-gitlab-token --host gitlab.acme.com --sandbox dev --command pass gitlab-dev") {
		t.Fatalf("%v", f.calls)
	}
	if got := m.ShadowingSecrets(SecretScope{}, "gitlab"); !slices.Equal(got, []SecretScope{{Env: "dev"}}) {
		t.Fatalf("%v", got)
	}
}

func TestSBXSettingsInConfigAreSetBeforeASandboxStarts(t *testing.T) {
	m, f := managerFixture(t)
	on := true
	m.Config.ClaudeRemoteControl = &on
	if _, err := m.Create(context.Background(), Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.Setting(context.Background(), "claude.remoteControl"); v != "true" {
		t.Fatalf("%v", f.calls)
	}
	// An unsaid setting is left to sbx.
	if len(f.called("settings set")) != 1 {
		t.Fatalf("%v", f.calls)
	}
}

func TestARecreatedSandboxIsGivenItsOwnTokensAgain(t *testing.T) {
	m, f := managerFixture(t)
	ctx := context.Background()
	ec := m.Config.Envs["dev"]
	ec.Secrets = map[string]EnvSecret{"github": {Command: "pass github-mine"}}
	m.Config.Envs["dev"] = ec
	if err := m.Paths.SaveConfig(m.Config); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	// sbx may still list the old sandbox's token under its name, which the
	// sandbox made anew does not get: without it the global one stands.
	if err := m.Recreate(ctx, "dev", false); err != nil {
		t.Fatal(err)
	}
	if got := len(f.called("secret set github --sandbox dev --command pass github-mine")); got != 2 {
		t.Fatalf("set %d times: %v", got, f.calls)
	}
}

func TestASandboxsOwnTokenStandsOverItsEnvsAndGoesWithIt(t *testing.T) {
	m, f := managerFixture(t)
	called := func(want string) bool { return len(f.called(want)) > 0 }
	ctx := context.Background()
	ec := m.Config.Envs["dev"]
	ec.Secrets = map[string]EnvSecret{"github": {Command: "pass github-work"}}
	m.Config.Envs["dev"] = ec
	if err := m.Paths.SaveConfig(m.Config); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dev", "personal"} {
		if _, err := m.Create(ctx, Request{Sandbox: name, Env: "dev"}, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SetOwnSecret(ctx, SecretScope{Sandbox: "personal"}, "dev", "github", EnvSecret{Command: "pass github-mine"}); err != nil {
		t.Fatal(err)
	}
	if !called("secret set github --sandbox personal --command pass github-mine") || !called("secret set github --sandbox dev --command pass github-work") {
		t.Fatalf("%v", f.calls)
	}
	if b, _ := m.sandbox("personal"); b.Secrets["github"] != "pass github-mine" {
		t.Fatalf("%v", b.Secrets)
	}
	// Taken back, the sandbox takes its env's again.
	if err := m.RemoveOwnSecret(ctx, SecretScope{Sandbox: "personal"}, "dev", "github"); err != nil {
		t.Fatal(err)
	}
	if b, _ := m.sandbox("personal"); b.Secrets["github"] != "pass github-work" {
		t.Fatalf("%v", b.Secrets)
	}
	// One kept for a sandbox that is removed goes with it.
	if err := m.SetOwnSecret(ctx, SecretScope{Sandbox: "personal"}, "dev", "github", EnvSecret{Command: "pass github-mine"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(ctx, "personal", "", true); err != nil {
		t.Fatal(err)
	}
	if c, _ := m.Paths.LoadConfig(); len(c.Sandboxes["personal"].Secrets) != 0 {
		t.Fatalf("%+v", c.Sandboxes)
	}
}

func TestATokenTypedAnewLeavesTheKeychainItemAnotherScopeReads(t *testing.T) {
	t.Parallel()
	shared := EnvSecret{Command: "read", Keychain: "env/team/gitlab"}
	c := Config{
		Envs:      map[string]EnvConfig{"team": {Secrets: map[string]EnvSecret{"gitlab": shared}}, "other": {}},
		Sandboxes: map[string]SandboxConfig{"personal": {Secrets: map[string]EnvSecret{"gitlab": shared}}},
	}
	// env team's own item is read by sandbox personal too, so a token
	// typed anew for env team goes beside it; another env's name is free.
	if got := c.FreeKeychainItem(SecretScope{Env: "team"}, "gitlab"); got != "env/team/gitlab-2" {
		t.Fatal(got)
	}
	if got := c.FreeKeychainItem(SecretScope{Env: "other"}, "gitlab"); got != "env/other/gitlab" {
		t.Fatal(got)
	}
	if got := c.SharableSecrets(SecretScope{Env: "other"}, "gitlab"); len(got) != 2 || got[0] != (SecretScope{Env: "team"}) || got[1] != (SecretScope{Sandbox: "personal"}) {
		t.Fatalf("%+v", got)
	}
}

// buildingRuntime tells whether sbx was asked to build two kits of files at
// once, which a builder sandbox not yet made refuses.
type buildingRuntime struct {
	*fakeRuntime
	mu               sync.Mutex
	building, most   int
	registry, others int
}

func (b *buildingRuntime) KitInspect(ctx context.Context, ref string, args map[string]string) (Kit, error) {
	local := filepath.IsAbs(ref)
	b.mu.Lock()
	if local {
		b.building++
		b.most = max(b.most, b.building)
	} else {
		b.registry++
		b.others = max(b.others, b.registry)
	}
	b.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	b.mu.Lock()
	if local {
		b.building--
	} else {
		b.registry--
	}
	b.mu.Unlock()
	return b.fakeRuntime.KitInspect(ctx, ref, args)
}

func TestKitsOfFilesAreBuiltOneAtATime(t *testing.T) {
	t.Parallel()
	m, f := managerFixture(t)
	b := &buildingRuntime{fakeRuntime: f}
	m.SBX = b
	env := mustEnv(t, m)
	env.SBX.Kits = nil
	for i := range 4 {
		env.SBX.Kits = append(env.SBX.Kits,
			EnvKit{Source: "../kits/k" + fmt.Sprint(i), Dir: t.TempDir()},
			EnvKit{Source: "docker.io/acme/k" + fmt.Sprint(i) + ":1"})
	}
	kits, err := m.readKits(context.Background(), env)
	if err != nil || len(kits) != 8 {
		t.Fatalf("%v %d", err, len(kits))
	}
	if b.most != 1 {
		t.Fatalf("%d kits of files built at once", b.most)
	}
	if b.others < 2 {
		t.Fatalf("a registry's kits were read one at a time")
	}
}
