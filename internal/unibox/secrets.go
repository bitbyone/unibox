package unibox

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/tobola/unibox/internal/unibox/api"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var secretName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// ValidSecretName says whether a name is one sbx stores a service's token
// under, as a kit's credentials and an env's bindings name them.
func ValidSecretName(name string) bool { return secretName.MatchString(name) }

// NeededSecret is a service an env's sandbox takes a token for, and
// whether sbx has one stored: sbx's secrets are set once and used by every
// sandbox that needs them.
type NeededSecret struct {
	Service     string `json:"service"`
	Description string `json:"description,omitempty"`
	// Optional is a credential a kit can do without, or the team says its
	// sandboxes can.
	Optional bool `json:"optional,omitempty"`
	// Offered is an optional token init asks for all the same, skipping
	// first, as the team said it optional of a service it names.
	Offered bool `json:"offered,omitempty"`
	// Kits are the kits asking for it; empty for one only the env's
	// bindings name.
	Kits   []string `json:"kits,omitempty"`
	Stored bool     `json:"stored"`
	// Domains are the hosts the kits have the token sent to.
	Domains []string `json:"domains,omitempty"`
	// Placeholder is the custom secret's the team declares the token as,
	// which sbx's proxy replaces; "" for a kit's credential.
	Placeholder string `json:"placeholder,omitempty"`
	// Scope is where the token is stored: global, a sandbox's name, or
	// the env or the sandbox config.yaml keeps it for, as "env dev" or
	// "sandbox dev"; Own says how those keep it, by a command or in the
	// keychain.
	Scope string `json:"scope,omitempty"`
	Own   string `json:"own,omitempty"`
	// Command is the person's own command sbx reads the token with, ""
	// for one kept otherwise.
	Command string `json:"command,omitempty"`
	// Page is where the token is made, and Hint what to make there.
	Page string `json:"page,omitempty"`
	Hint string `json:"hint,omitempty"`
}

// TokenGuide says where a service's token is made - a page a browser
// opens, filled in as far as the service allows - and what to make there;
// or, for a service whose token is made more ways than one, each way.
type TokenGuide struct {
	Page string `yaml:"page"`
	Hint string `yaml:"hint"`
	// Command is what the person runs on the host for the token, such as
	// claude setup-token, which prints it; unibox only names it.
	Command string     `yaml:"command"`
	Ways    []TokenWay `yaml:"ways"`
	// Optional is a token the team's sandboxes work without, though the
	// env binds it, such as one for the issue tracker: init offers it with
	// skipping first, and nothing else asks for it.
	Optional bool `yaml:"optional"`
	// Recommended is the way the team recommends, which the question
	// starts on: a way's name, or token (one the person has), generate
	// (one made on the page), gh (the person's gh login) or another
	// service's token the same, such as copilot for github.
	Recommended string `yaml:"recommended"`
	// Custom has the token reach the sandboxes as sbx's custom secret
	// rather than a kit's credential.
	Custom *CustomSecret `yaml:"custom"`
}

// CustomSecret is a token the team has sbx's proxy put in place of a
// placeholder, in the requests to its hosts, rather than a kit inject it.
// A kit's credential sets one header of each request to a host, whatever
// the client sent, and sbx applies one per host alone; a placeholder lands
// where the client puts it, as a password in git's Basic auth and as a
// token in an API's header alike. The sandboxes need it as their kits
// need a credential, though none declares it; it is kept for an env or a
// sandbox, which sbx reads by a command, as sbx keeps no sandbox's custom
// secret but one it runs a command for. A sandbox sees no variable of it
// once made, so the team's kit names the placeholder itself.
type CustomSecret struct {
	Hosts       []string `yaml:"hosts" json:"hosts"`
	Placeholder string   `yaml:"placeholder" json:"placeholder"`
	// Headers are those the placeholder is replaced in; none, those of
	// sbx's secret.custom.defaultHeaders setting.
	Headers []string `yaml:"headers" json:"headers,omitempty"`
}

// placeholderPattern is a placeholder sbx takes and the proxy can tell
// from ordinary text: eight characters or more.
var placeholderPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{7,}$`)

// TokenWay is one way a token is made: a subscription's token a command
// prints, or an API key made on a page.
type TokenWay struct {
	Name    string `yaml:"name"`
	Page    string `yaml:"page"`
	Command string `yaml:"command"`
	Hint    string `yaml:"hint"`
	// Run is what sbx runs on the host for the token whenever it needs it,
	// such as gh auth token, stored in place of a token typed in.
	Run string `yaml:"-"`
	// Keep is another scope's token, or another service's, kept the same
	// for this one.
	Keep *EnvSecret `yaml:"-"`
	// ID is what the team's recommended names a way unibox offers by,
	// where it is not the way's name.
	ID string `yaml:"-"`
	// SignIn has sbx sign the person in with their subscription, in the
	// browser, rather than ask for a token.
	SignIn bool `yaml:"sign_in"`
	// Agent says the agent signs in itself, in the sandbox, as Claude
	// does with a subscription (/login); sbx keeps the sign-in, and
	// nothing is stored now.
	Agent bool `yaml:"agent"`
}

// AllWays are the ways a guide offers, a guide of one page or command as
// one way; none when it names neither.
func (g TokenGuide) AllWays() []TokenWay {
	if len(g.Ways) > 0 {
		return g.Ways
	}
	if g.Page == "" && g.Command == "" {
		return nil
	}
	return []TokenWay{{Name: "Generate a new token", ID: "generate", Page: g.Page, Command: g.Command, Hint: g.Hint}}
}

// Recommends says whether the team recommends w.
func (g TokenGuide) Recommends(w TokenWay) bool {
	return g.Recommended != "" && g.Recommended == cmp.Or(w.ID, w.Name)
}

// sameTokens are the services a token of another may be the same for:
// one GitHub token can do Copilot's requests and git's alike, made with
// both, so github offers to keep the copilot token, which is asked first.
var sameTokens = map[string][]string{"github": {"copilot"}}

// SameServiceWays are the ways a scope keeps a service's token the same as
// another service's it keeps: github's the copilot token. The values are
// unibox's never to read, so only a token of a scope's own - a command, or
// a keychain item - can be kept the same; sbx's global one cannot.
func (c Config) SameServiceWays(s SecretScope, service string) []TokenWay {
	out := []TokenWay{}
	for _, other := range sameTokens[service] {
		v, ok := c.OwnSecret(s, other)
		if !ok {
			continue
		}
		out = append(out, TokenWay{Name: "The " + other + " token", ID: other, Keep: &v,
			Hint: "the same token as " + other + "'s of " + s.String() + ", which must then have what " + service + " needs as well; set anew, either is its own"})
	}
	return out
}

// tokenWayIDs are the ways the team's recommended names that are not
// a way of its own.
var tokenWayIDs = []string{"token", "generate", "gh"}

// githubTokenPage is GitHub's page for a fine-grained token, filled in by
// its parameters: a name, and permissions such as contents=write.
func githubTokenPage(name, description string, permissions ...string) string {
	q := url.Values{"name": {name}, "description": {description}}
	for _, p := range permissions {
		k, v, _ := strings.Cut(p, "=")
		q.Set(k, v)
	}
	return "https://github.com/settings/personal-access-tokens/new?" + q.Encode()
}

// knownTokenGuides are the services unibox knows the page of without the
// team saying it: GitHub's, which sbx's own kits ask for.
var knownTokenGuides = map[string]TokenGuide{
	"anthropic": {Ways: []TokenWay{
		// Docker's Claude kit manages api.anthropic.com and drops any other
		// credential there, so a subscription signs in inside Claude.
		{Name: "Claude subscription", Agent: true, Hint: "Claude Code signs in with your subscription itself: run /login in it the first time it starts; sbx keeps the sign-in"},
		{Name: "API key", Hint: "an Anthropic API key"},
	}},
	"openai": {Ways: []TokenWay{
		{Name: "ChatGPT subscription", SignIn: true, Hint: "sbx signs you in with your ChatGPT account, in the browser"},
		{Name: "API key", Hint: "an OpenAI API key"},
	}},
	"copilot": {
		Page: githubTokenPage("unibox copilot", "Copilot requests from unibox's sandboxes", "user_copilot_requests=read"),
		Hint: "a fine-grained token with Copilot Requests read-only and access to no repository",
	},
	"github": {
		Page: githubTokenPage("unibox github", "git and gh in unibox's sandboxes", "contents=write", "pull_requests=write"),
		Hint: "a fine-grained token for the repositories the agent works on; leave Workflows out, so it cannot change GitHub Actions",
	},
}

// GHLoginWay is the way a GitHub token comes from the person's gh login:
// sbx runs gh auth token on the host whenever it needs the token, so it
// follows the login. It is offered for github and copilot only where gh
// is signed in to github.com; unibox asks gh whether it is, never for the
// token.
func GHLoginWay(ctx context.Context, service string) (TokenWay, bool) {
	what := map[string]string{
		"github":  "git and gh in the sandbox get your whole gh login, every repository and scope it has",
		"copilot": "Copilot gets your whole gh login, where a token of its own reaches Copilot alone",
	}[service]
	if what == "" {
		return TokenWay{}, false
	}
	gh, err := exec.LookPath("gh")
	if err != nil || hostCommand(ctx, gh, "auth", "status", "--hostname", "github.com").Run() != nil {
		return TokenWay{}, false
	}
	// sbx runs it without the person's PATH, so gh is named by its path.
	return TokenWay{Name: "Your gh login", ID: "gh", Run: hostQuote(gh) + " auth token", Hint: "sbx runs gh auth token on this machine whenever a sandbox needs the token: " + what}, true
}

// TokenGuides are where an env's tokens are made: unibox's own for the
// services it knows, under what the team's files say, a later file's over
// an earlier one's.
func TokenGuides(sbxenvFiles []string) (map[string]TokenGuide, error) {
	out := maps.Clone(knownTokenGuides)
	err := readTeamFiles(sbxenvFiles, func(name, _ string, doc teamDoc) error {
		for service, g := range doc.Secrets {
			if !ValidSecretName(service) {
				return fmt.Errorf("%s: secret %q is no service name sbx takes; use letters, digits and dashes", name, service)
			}
			for _, w := range append([]TokenWay{{Page: g.Page}}, g.Ways...) {
				if w.Page == "" {
					continue
				}
				if u, err := url.Parse(w.Page); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
					return fmt.Errorf("%s: secret %s: page %q is no web address; give one starting with https://", name, service, w.Page)
				}
			}
			for _, w := range g.Ways {
				if w.Name == "" {
					return fmt.Errorf("%s: secret %s: each of its ways needs a name", name, service)
				}
			}
			if c := g.Custom; c != nil {
				if len(c.Hosts) == 0 || slices.Contains(c.Hosts, "") {
					return fmt.Errorf("%s: secret %s: custom needs the hosts its token is sent to", name, service)
				}
				if !placeholderPattern.MatchString(c.Placeholder) {
					return fmt.Errorf("%s: secret %s: custom placeholder %q is no placeholder sbx takes; give 8 or more letters, digits, dots, dashes or underscores", name, service, c.Placeholder)
				}
			}
			was := out[service]
			if len(g.Ways) > 0 {
				// Ways the team names replace what was said before, and
				// which of the old ways it recommended.
				out[service] = TokenGuide{Hint: cmp.Or(g.Hint, was.Hint), Ways: g.Ways, Recommended: g.Recommended, Optional: g.Optional || was.Optional, Custom: cmp.Or(g.Custom, was.Custom)}
				continue
			}
			out[service] = TokenGuide{Page: cmp.Or(g.Page, was.Page), Hint: cmp.Or(g.Hint, was.Hint), Command: cmp.Or(g.Command, was.Command), Recommended: cmp.Or(g.Recommended, was.Recommended), Optional: g.Optional || was.Optional, Custom: cmp.Or(g.Custom, was.Custom)}
		}
		for service, g := range doc.Secrets {
			if g.Recommended == "" {
				continue
			}
			known := append(slices.Clone(tokenWayIDs), sameTokens[service]...)
			for _, w := range out[service].Ways {
				known = append(known, w.Name)
			}
			if !slices.Contains(known, g.Recommended) {
				return fmt.Errorf("%s: secret %s: recommended %q is no way it is given; say one of %s", name, service, g.Recommended, strings.Join(known, ", "))
			}
		}
		return nil
	})
	return out, err
}

// NeededSecrets are the services an env needs tokens for: those its kits
// declare and those its bindings name, each with whether sbx has one,
// globally or for the sandbox alone. sandbox "" is the one the env
// creates, which a secret may already be stored for.
func (m *Manager) NeededSecrets(ctx context.Context, env Env, sandbox string) ([]NeededSecret, error) {
	byService := map[string]*NeededSecret{}
	order := []string{}
	add := func(service string) *NeededSecret {
		if l, ok := byService[service]; ok {
			return l
		}
		l := &NeededSecret{Service: service, Optional: true}
		byService[service] = l
		order = append(order, service)
		return l
	}
	if sandbox == "" {
		sandbox = env.SandboxName()
	}
	// sbx's secrets are listed while the kits are read.
	var secrets []Secret
	var secretsErr error
	listed := make(chan struct{})
	go func() {
		defer close(listed)
		secrets, secretsErr = m.SBX.Secrets(ctx)
	}()
	kits, err := m.readKits(ctx, env)
	<-listed
	if err != nil {
		return nil, err
	}
	for i, k := range env.SBX.Kits {
		for _, c := range kits[i].Credentials {
			l := add(c.Service)
			if l.Description == "" {
				l.Description = c.Description
			}
			l.Optional = l.Optional && c.Optional
			l.Kits = append(l.Kits, kitName(k.Source))
			for _, d := range c.Domains() {
				if !slices.Contains(l.Domains, d) {
					l.Domains = append(l.Domains, d)
				}
			}
		}
	}
	for _, service := range env.SBX.Bindings {
		add(service).Optional = false
	}
	if secretsErr != nil {
		return nil, fmt.Errorf("cannot list sbx's secrets: %w", secretsErr)
	}
	guides, err := TokenGuides(env.Config.Files)
	if err != nil {
		return nil, err
	}
	// A custom secret the team declares no kit does, and the sandboxes
	// need it all the same.
	for _, service := range sortedKeys(guides) {
		c := guides[service].Custom
		if c == nil {
			continue
		}
		l := add(service)
		l.Optional, l.Placeholder = false, c.Placeholder
		if l.Description == "" {
			l.Description = "the token sbx's proxy sends to " + strings.Join(c.Hosts, ", ")
		}
		for _, d := range c.Hosts {
			if !slices.Contains(l.Domains, d) {
				l.Domains = append(l.Domains, d)
			}
		}
	}
	// A token that can be kept the same as another service's is asked
	// for after it, so that one is there to take: github after copilot.
	for service, others := range sameTokens {
		for _, other := range others {
			i, j := slices.Index(order, service), slices.Index(order, other)
			if i >= 0 && j > i {
				order = slices.Insert(slices.Delete(order, i, i+1), j, service)
			}
		}
	}
	out := []NeededSecret{}
	for _, service := range order {
		l := *byService[service]
		l.Page, l.Hint = guides[service].Page, guides[service].Hint
		if guides[service].Optional {
			l.Optional, l.Offered = true, true
		}
		for _, s := range secrets {
			if s.Scope != "global" && (sandbox == "" || s.Scope != sandbox) {
				continue
			}
			// A custom secret's is sbx's of its placeholder alone.
			if l.Placeholder != "" {
				if s.Type == "custom" && s.Placeholder == l.Placeholder {
					l.Stored, l.Scope = true, s.Scope
				}
				continue
			}
			if s.Type != "custom" && s.Name == service {
				l.Stored, l.Scope = true, s.Scope
			}
		}
		// The person's global one stands before sbx's, the env's own,
		// which unibox has sbx keep for each of its sandboxes, before a
		// global one, and the sandbox's own before the env's.
		if c, ok := m.Config.Secrets[service]; ok && c.Command != "" {
			l.Stored, l.Scope, l.Own, l.Command = true, "global", ownText(c), ownCommand(c)
		}
		if c, ok := env.Config.Secrets[service]; ok && c.Command != "" {
			l.Stored, l.Scope, l.Own, l.Command = true, "env "+env.Name, ownText(c), ownCommand(c)
		}
		if c, ok := m.Config.Sandboxes[sandbox].Secrets[service]; ok && c.Command != "" {
			l.Stored, l.Scope, l.Own, l.Command = true, "sandbox "+sandbox, ownText(c), ownCommand(c)
		}
		out = append(out, l)
	}
	slices.SortStableFunc(out, func(a, b NeededSecret) int {
		switch {
		case !a.Optional && b.Optional:
			return -1
		case a.Optional && !b.Optional:
			return 1
		}
		return 0
	})
	return out, nil
}

// readKits reads an env's kits as sbx sees them, each with the args the
// env gives it, which may be the person's. sbx reads them one at a time,
// a kit of a registry for seconds, so what it said is kept: in memory for
// a list drawn again, and on disk for the next command - for a kit of
// files until one of them changes, for a registry's until a day passes or,
// pinned by digest, for good.
//
// A registry's kits are read side by side, a kit of files one after
// another: sbx builds one in its builder sandbox, which the first build
// creates, and builds started together each try to create it, all but
// one refused as a conflict.
func (m *Manager) readKits(ctx context.Context, env Env) ([]Kit, error) {
	values, _ := m.Paths.LoadEnvValues()
	kits := make([]Kit, len(env.SBX.Kits))
	errs := make([]error, len(env.SBX.Kits))
	var wg sync.WaitGroup
	var building sync.Mutex
	for i, k := range env.SBX.Kits {
		ref := k.Source
		if k.Dir != "" {
			ref = k.Dir
		}
		args := env.SBX.KitArgs(k, values.ArgsFor(env))
		key := ref
		for _, name := range sortedKeys(args) {
			key += "\x00" + name + "=" + args[name]
		}
		if kit, ok := m.kits.Load(key); ok {
			kits[i] = kit.(Kit)
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			file, fresh := m.kitCacheFile(key, k.Dir)
			if file != "" {
				if b, err := os.ReadFile(file); err == nil && fresh(file) && json.Unmarshal(b, &kits[i]) == nil {
					m.kits.Store(key, kits[i])
					return
				}
			}
			if k.Dir != "" {
				building.Lock()
				defer building.Unlock()
			}
			if kits[i], errs[i] = m.SBX.KitInspect(ctx, ref, args); errs[i] != nil {
				return
			}
			m.kits.Store(key, kits[i])
			if b, err := json.Marshal(kits[i]); err == nil && file != "" && os.MkdirAll(filepath.Dir(file), 0o700) == nil {
				_ = os.WriteFile(file, b, 0o600)
			}
		}()
	}
	wg.Wait()
	return kits, errors.Join(errs...)
}

// kitCacheFile is where what sbx said of a kit is kept, and whether what
// is kept there still holds. A kit of files is named by the files' names,
// sizes and times, so a change to one is a file not yet written.
func (m *Manager) kitCacheFile(key, dir string) (string, func(string) bool) {
	always := func(string) bool { return true }
	h := sha256.New()
	h.Write([]byte(key))
	fresh := always
	switch {
	case dir != "":
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "\x00%s %d %d", path, info.Size(), info.ModTime().UnixNano())
			return nil
		})
		if err != nil {
			return "", always
		}
	case !strings.Contains(key, "@sha256:"):
		fresh = func(file string) bool {
			info, err := os.Stat(file)
			return err == nil && time.Since(info.ModTime()) < 24*time.Hour
		}
	}
	return filepath.Join(m.Paths.Cache, "kits", hex.EncodeToString(h.Sum(nil))+".json"), fresh
}

// SecretClash is a service envs need a token for at different hosts. sbx
// keeps one token a service, so whichever is stored is sent to the hosts of
// every env that names the service: one team's token to another's forge.
type SecretClash struct {
	Service string
	// Hosts are each env's hosts for the service.
	Hosts map[string][]string
}

// SecretClashes are the services the envs' kits send to different hosts,
// by name; an env whose kits name no host for a service says nothing.
func SecretClashes(needed map[string][]NeededSecret) []SecretClash {
	hosts := map[string]map[string][]string{}
	for env, secrets := range needed {
		for _, s := range secrets {
			if len(s.Domains) == 0 {
				continue
			}
			if hosts[s.Service] == nil {
				hosts[s.Service] = map[string][]string{}
			}
			hosts[s.Service][env] = slices.Sorted(slices.Values(s.Domains))
		}
	}
	out := []SecretClash{}
	for _, service := range slices.Sorted(maps.Keys(hosts)) {
		seen := map[string]bool{}
		for _, h := range hosts[service] {
			seen[strings.Join(h, ",")] = true
		}
		if len(seen) > 1 {
			out = append(out, SecretClash{Service: service, Hosts: hosts[service]})
		}
	}
	return out
}

// ownText says how a token of an env's or a sandbox's own is kept.
func ownText(s EnvSecret) string {
	if s.Keychain != "" {
		return "keychain"
	}
	return "command"
}

// ownCommand is the command of a token kept by the person's own command,
// shown so they see what sbx runs; a keychain's read is unibox's affair.
func ownCommand(s EnvSecret) string {
	if s.Keychain != "" {
		return ""
	}
	return s.Command
}

// SecretScope is where a token of a service is kept: the global one sbx
// keeps for every sandbox, with neither said; an env's own, for each of
// its sandboxes; or one sandbox's own, over its env's.
type SecretScope struct{ Env, Sandbox string }

func (s SecretScope) String() string {
	switch {
	case s.Sandbox != "":
		return "sandbox " + s.Sandbox
	case s.Env != "":
		return "env " + s.Env
	}
	return "global"
}

// ownSecrets are the tokens a sandbox of env takes as its own: its env's,
// and its own over them.
func (c Config) ownSecrets(env Env, sandbox string) map[string]EnvSecret {
	out := maps.Clone(env.Config.Secrets)
	if out == nil {
		out = map[string]EnvSecret{}
	}
	maps.Copy(out, c.Sandboxes[sandbox].Secrets)
	return out
}

// OwnSecret is the token of a service a scope keeps, if it keeps one: the
// global scope's is the person's own of config.yaml, not one sbx keeps.
func (c Config) OwnSecret(s SecretScope, service string) (EnvSecret, bool) {
	own := c.Secrets
	switch {
	case s.Sandbox != "":
		own = c.Sandboxes[s.Sandbox].Secrets
	case s.Env != "":
		own = c.Envs[s.Env].Secrets
	}
	v, ok := own[service]
	return v, ok
}

// ShadowingSecrets are the scopes under s that keep a token of a service
// of their own, which the sandboxes they are for take over s's: every env
// and sandbox under the global scope, an env's sandboxes under the env.
func (m *Manager) ShadowingSecrets(s SecretScope, service string) []SecretScope {
	out := []SecretScope{}
	if s.Sandbox != "" {
		return out
	}
	if s.Env == "" {
		for _, name := range sortedKeys(m.Config.Envs) {
			if _, ok := m.Config.Envs[name].Secrets[service]; ok {
				out = append(out, SecretScope{Env: name})
			}
		}
	}
	state, _ := m.Paths.ReadState()
	for _, name := range sortedKeys(m.Config.Sandboxes) {
		if _, ok := m.Config.Sandboxes[name].Secrets[service]; !ok {
			continue
		}
		if s.Env == "" || state.Sandboxes[name].Env == s.Env {
			out = append(out, SecretScope{Sandbox: name})
		}
	}
	return out
}

// SetOwnSecret keeps in config.yaml the command a scope's token is read
// by, over one it had - taking out of the keychain an item unibox stored
// for it that the new one does not read - and has sbx keep it for the
// sandboxes it is for. env is the env whose sandboxes those are; for the
// global scope, the env whose team says whether the token is a custom
// secret, and every env's sandboxes take it.
func (m *Manager) SetOwnSecret(ctx context.Context, s SecretScope, env, service string, v EnvSecret) error {
	if !ValidSecretName(service) {
		return fmt.Errorf("%q is no service name sbx takes; use letters, digits and dashes", service)
	}
	if strings.TrimSpace(v.Command) == "" {
		return fmt.Errorf("say the command that prints the %s token", service)
	}
	was, _ := m.Config.OwnSecret(s, service)
	if err := m.updateOwnSecrets(s, func(own map[string]EnvSecret) error { own[service] = v; return nil }); err != nil {
		return err
	}
	if was.Keychain != v.Keychain {
		if err := m.dropKeychainItem(ctx, was.Keychain); err != nil {
			return err
		}
	}
	// Kept again under the command it had, the token is most likely a new
	// value in the same keychain item. sbx keeps what a command printed
	// until it refreshes, and drops it only when the secret is removed
	// (checked with sbx 0.53), so it is given to sbx anew.
	renew := ""
	if was.Command == v.Command {
		renew = service
	}
	if s == (SecretScope{}) {
		if renew != "" {
			have, err := m.SBX.Secrets(ctx)
			if err != nil {
				return err
			}
			if err := m.forgetGlobalSecret(ctx, service, have); err != nil {
				return err
			}
		}
		return m.syncGlobalSecret(ctx, env, service)
	}
	return m.syncOwnSecrets(ctx, env, s.Sandbox, renew)
}

// syncGlobalSecret has sbx keep a global token of the person's own, or
// forget it once it is gone: one the team of env declares custom each
// sandbox of every env gets as its own custom secret, and sbx's global one
// of its placeholder goes, as the token replaces it; any other sbx keeps
// as its global secret, read by the command.
func (m *Manager) syncGlobalSecret(ctx context.Context, envName, service string) error {
	v, ok := m.Config.Secrets[service]
	var custom *CustomSecret
	if envName != "" {
		e, err := m.Config.LoadEnv(envName)
		if err != nil {
			return err
		}
		guides, err := TokenGuides(e.Config.Files)
		if err != nil {
			return err
		}
		custom = guides[service].Custom
	}
	have, err := m.SBX.Secrets(ctx)
	if err != nil {
		return err
	}
	switch {
	case !ok:
		if err := m.forgetGlobalSecret(ctx, service, have); err != nil {
			return err
		}
	case custom != nil:
		if slices.ContainsFunc(have, func(s Secret) bool {
			return s.Type == "custom" && s.Scope == "global" && s.Placeholder == custom.Placeholder
		}) {
			if err := m.SBX.SecretRemove(ctx, "", custom.Placeholder); err != nil {
				return err
			}
		}
	default:
		if err := m.keepGlobalSecret(ctx, service, v, have); err != nil {
			return err
		}
	}
	for _, name := range sortedKeys(m.Config.Envs) {
		if _, err := m.Config.LoadEnv(name); err != nil {
			fmt.Fprintf(m.Log, "env %s is left out: %v\n", name, err)
			continue
		}
		if err := m.SyncOwnSecrets(ctx, name, ""); err != nil {
			return err
		}
	}
	return nil
}

// keepGlobalSecret has sbx keep a global token of the person's own as its
// global secret, read by the command, where sbx lacks it or was given it
// otherwise: a reinstalled sbx has forgotten it, while the keychain keeps
// it still. What unibox gave sbx is in its state, as sbx lists no command.
func (m *Manager) keepGlobalSecret(ctx context.Context, service string, v EnvSecret, have []Secret) error {
	state, err := m.Paths.ReadState()
	if err != nil {
		return err
	}
	if state.GlobalSecrets[service] == v.Command && slices.ContainsFunc(have, func(s Secret) bool {
		return s.Type != "custom" && s.Scope == "global" && s.Name == service
	}) {
		return nil
	}
	if err := m.SBX.SecretSet(ctx, service, v.Command, nil, io.Discard, io.Discard); err != nil {
		return err
	}
	return m.Paths.State(func(s *State) error {
		if s.GlobalSecrets == nil {
			s.GlobalSecrets = map[string]string{}
		}
		s.GlobalSecrets[service] = v.Command
		return nil
	})
}

// forgetGlobalSecret has sbx forget the global secret unibox gave it for
// a token of the person's own that is gone.
func (m *Manager) forgetGlobalSecret(ctx context.Context, service string, have []Secret) error {
	state, err := m.Paths.ReadState()
	if err != nil {
		return err
	}
	if _, ok := state.GlobalSecrets[service]; !ok {
		return nil
	}
	if slices.ContainsFunc(have, func(s Secret) bool { return s.Type != "custom" && s.Scope == "global" && s.Name == service }) {
		if err := m.SBX.SecretRemove(ctx, service, ""); err != nil {
			return err
		}
	}
	return m.Paths.State(func(s *State) error {
		delete(s.GlobalSecrets, service)
		if len(s.GlobalSecrets) == 0 {
			s.GlobalSecrets = nil
		}
		return nil
	})
}

// SharableSecrets are the scopes other than s that keep a token of a
// service of their own, which s can take the same as: the same command, so
// the same keychain item, kept for s apart.
func (c Config) SharableSecrets(s SecretScope, service string) []SecretScope {
	out := []SecretScope{}
	if _, ok := c.Secrets[service]; ok && s != (SecretScope{}) {
		out = append(out, SecretScope{})
	}
	for _, name := range slices.Sorted(maps.Keys(c.Envs)) {
		if _, ok := c.Envs[name].Secrets[service]; ok && (SecretScope{Env: name}) != s {
			out = append(out, SecretScope{Env: name})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.Sandboxes)) {
		if _, ok := c.Sandboxes[name].Secrets[service]; ok && (SecretScope{Sandbox: name}) != s {
			out = append(out, SecretScope{Sandbox: name})
		}
	}
	return out
}

// FreeKeychainItem is the item a scope's token typed in anew is kept in:
// its own name, unless another scope reads the item of that name, kept the
// same as this one's was; then one of its own beside it, so the other keeps
// the token it has.
func (c Config) FreeKeychainItem(s SecretScope, service string) string {
	// Another service's token may read it too, kept the same as this one.
	used := map[string]bool{}
	for other, v := range c.Secrets {
		if s != (SecretScope{}) || other != service {
			used[v.Keychain] = true
		}
	}
	for name, e := range c.Envs {
		for other, v := range e.Secrets {
			if (SecretScope{Env: name}) != s || other != service {
				used[v.Keychain] = true
			}
		}
	}
	for name, b := range c.Sandboxes {
		for other, v := range b.Secrets {
			if (SecretScope{Sandbox: name}) != s || other != service {
				used[v.Keychain] = true
			}
		}
	}
	item := KeychainItem(s, service)
	for i := 2; used[item]; i++ {
		item = KeychainItem(s, service) + "-" + strconv.Itoa(i)
	}
	return item
}

// dropKeychainItem takes an item unibox stored out of the keychain once no
// scope's token reads it any longer: one env can keep the same as another.
func (m *Manager) dropKeychainItem(ctx context.Context, item string) error {
	if item == "" {
		return nil
	}
	for _, v := range m.Config.Secrets {
		if v.Keychain == item {
			return nil
		}
	}
	for _, e := range m.Config.Envs {
		for _, v := range e.Secrets {
			if v.Keychain == item {
				return nil
			}
		}
	}
	for _, b := range m.Config.Sandboxes {
		for _, v := range b.Secrets {
			if v.Keychain == item {
				return nil
			}
		}
	}
	return m.Paths.KeychainRemove(ctx, item)
}

// RemoveOwnSecret has a scope take its token of a service from the scope
// over it again: a sandbox its env's or the global one, an env the global
// one; the global scope's goes from sbx and every sandbox. What unibox
// stored in the keychain for it goes too.
func (m *Manager) RemoveOwnSecret(ctx context.Context, s SecretScope, env, service string) error {
	was, ok := m.Config.OwnSecret(s, service)
	if !ok {
		return fmt.Errorf("%s keeps no %s token of its own; unibox secret ls says where each comes from", s, service)
	}
	if err := m.updateOwnSecrets(s, func(own map[string]EnvSecret) error { delete(own, service); return nil }); err != nil {
		return err
	}
	if err := m.dropKeychainItem(ctx, was.Keychain); err != nil {
		return err
	}
	if s == (SecretScope{}) {
		return m.syncGlobalSecret(ctx, "", service)
	}
	return m.SyncOwnSecrets(ctx, env, s.Sandbox)
}

// forgetSecrets drops the tokens kept for a sandbox that is removed, and
// what unibox stored in the keychain for them.
func (m *Manager) forgetSecrets(ctx context.Context, sandbox string) error {
	own := m.Config.Sandboxes[sandbox].Secrets
	if len(own) == 0 {
		return nil
	}
	if err := m.updateOwnSecrets(SecretScope{Sandbox: sandbox}, func(o map[string]EnvSecret) error { clear(o); return nil }); err != nil {
		return err
	}
	for _, service := range slices.Sorted(maps.Keys(own)) {
		if own[service].Keychain != "" {
			if err := m.dropKeychainItem(ctx, own[service].Keychain); err != nil {
				return err
			}
		}
	}
	return nil
}

// updateOwnSecrets changes a scope's tokens in config.yaml.
func (m *Manager) updateOwnSecrets(s SecretScope, change func(map[string]EnvSecret) error) error {
	c, err := m.Paths.LoadConfig()
	if err != nil {
		return err
	}
	own := c.Secrets
	switch {
	case s.Sandbox != "":
		own = c.Sandboxes[s.Sandbox].Secrets
	case s.Env != "":
		ec, ok := c.Envs[s.Env]
		if !ok {
			return Fail(4, "env_not_found", "there is no env %s; unibox env ls lists them", s.Env)
		}
		own = ec.Secrets
	}
	own = maps.Clone(own)
	if own == nil {
		own = map[string]EnvSecret{}
	}
	if err := change(own); err != nil {
		return err
	}
	if len(own) == 0 {
		own = nil
	}
	switch {
	case s == (SecretScope{}):
		c.Secrets = own
	case s.Sandbox != "":
		c.Sandboxes = maps.Clone(c.Sandboxes)
		if c.Sandboxes == nil {
			c.Sandboxes = map[string]SandboxConfig{}
		}
		box := c.Sandboxes[s.Sandbox]
		box.Secrets = own
		if box.empty() {
			delete(c.Sandboxes, s.Sandbox)
		} else {
			c.Sandboxes[s.Sandbox] = box
		}
	default:
		c.Envs = maps.Clone(c.Envs)
		ec := c.Envs[s.Env]
		ec.Secrets = own
		c.Envs[s.Env] = ec
	}
	if err := m.Paths.SaveConfig(c); err != nil {
		return err
	}
	m.Config = c
	return nil
}

// syncSecrets has sbx keep, as the sandbox's own, each token its env's
// config.yaml or its own names a command for, and forget those it no
// longer names. A
// recreate takes a sandbox's own tokens away, and a person may change a
// command by hand, so each is set again when sbx lacks it for the sandbox,
// the command is not the one set last, or the sandbox is new (ready
// forgets what was set).
//
// The person's global tokens are checked too: one the team declares custom
// the sandbox gets as its own, under its env's and its own; any other sbx
// keeps as its global secret, given again when sbx lacks it.
func (m *Manager) syncSecrets(ctx context.Context, b *api.Sandbox, env Env) error {
	want := m.Config.ownSecrets(env, b.Name)
	if len(want) == 0 && len(m.Config.Secrets) == 0 && len(b.Secrets) == 0 && len(b.CustomSecrets) == 0 {
		return nil
	}
	guides, err := TokenGuides(env.Config.Files)
	if err != nil {
		return err
	}
	have, err := m.SBX.Secrets(ctx)
	if err != nil {
		return err
	}
	for _, service := range sortedKeys(m.Config.Secrets) {
		if guides[service].Custom == nil {
			if err := m.keepGlobalSecret(ctx, service, m.Config.Secrets[service], have); err != nil {
				return err
			}
			continue
		}
		if _, own := want[service]; !own {
			want[service] = m.Config.Secrets[service]
		}
	}
	kept := func(service string) bool {
		return slices.ContainsFunc(have, func(s Secret) bool { return s.Type != "custom" && s.Name == service && s.Scope == b.Name })
	}
	// One the team declares custom is kept as it says now: its hosts and
	// headers, and read by the command config.yaml says.
	keptCustom := func(c CustomSecret, command string) bool {
		return slices.ContainsFunc(have, func(s Secret) bool {
			return s.Type == "custom" && s.Scope == b.Name && s.Placeholder == c.Placeholder && s.Source == command &&
				sameSet(s.Targets, c.Hosts) && (len(c.Headers) == 0 || sameSet(lower(s.Headers), lower(c.Headers)))
		})
	}
	for _, service := range slices.Sorted(maps.Keys(want)) {
		command := want[service].Command
		if c := guides[service].Custom; c != nil {
			// A service's token sbx kept for the sandbox before is no
			// longer what it takes.
			if kept(service) {
				if err := m.SBX.SecretRemoveSandbox(ctx, service, b.Name); err != nil {
					return err
				}
				delete(b.Secrets, service)
			}
			if b.CustomSecrets[service] == c.Placeholder && keptCustom(*c, command) {
				continue
			}
			if was := b.CustomSecrets[service]; was != "" && was != c.Placeholder {
				if err := m.SBX.SecretRemoveCustomSandbox(ctx, b.Name, was); err != nil {
					return err
				}
			}
			if err := m.SBX.SecretSetCustomSandbox(ctx, service, b.Name, *c, command); err != nil {
				return err
			}
			if b.CustomSecrets == nil {
				b.CustomSecrets = map[string]string{}
			}
			b.CustomSecrets[service] = c.Placeholder
			continue
		}
		if kept(service) && b.Secrets[service] == command {
			continue
		}
		if err := m.SBX.SecretSetSandbox(ctx, service, b.Name, command); err != nil {
			return err
		}
		if b.Secrets == nil {
			b.Secrets = map[string]string{}
		}
		b.Secrets[service] = command
	}
	// A service's token the team now declares custom goes as well: a kit
	// that still injected it would overwrite what the client sends.
	for _, service := range slices.Sorted(maps.Keys(b.Secrets)) {
		if _, still := want[service]; still && guides[service].Custom == nil {
			continue
		}
		if kept(service) {
			if err := m.SBX.SecretRemoveSandbox(ctx, service, b.Name); err != nil {
				return err
			}
		}
		delete(b.Secrets, service)
	}
	for _, service := range slices.Sorted(maps.Keys(b.CustomSecrets)) {
		_, still := want[service]
		if c := guides[service].Custom; still && c != nil && c.Placeholder == b.CustomSecrets[service] {
			continue
		}
		if err := m.SBX.SecretRemoveCustomSandbox(ctx, b.Name, b.CustomSecrets[service]); err != nil {
			return err
		}
		delete(b.CustomSecrets, service)
	}
	if len(b.CustomSecrets) == 0 {
		b.CustomSecrets = nil
	}
	return nil
}

// sameSet says whether two lists hold the same strings, in any order.
func sameSet(a, b []string) bool {
	return slices.Equal(slices.Compact(slices.Sorted(slices.Values(a))), slices.Compact(slices.Sorted(slices.Values(b))))
}

// lower is a list of header names as HTTP compares them.
func lower(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = strings.ToLower(n)
	}
	return out
}

// SyncOwnSecrets applies an env's own tokens and its sandboxes' to every
// sandbox unibox made from it that sbx still has, or to the one named, as
// config.yaml says them now.
func (m *Manager) SyncOwnSecrets(ctx context.Context, envName, sandbox string) error {
	return m.syncOwnSecrets(ctx, envName, sandbox, "")
}

// syncOwnSecrets is SyncOwnSecrets, giving sbx the renew service's token
// anew even where it was kept as said: its value changed.
func (m *Manager) syncOwnSecrets(ctx context.Context, envName, sandbox, renew string) error {
	env, err := m.Config.LoadEnv(envName)
	if err != nil {
		return err
	}
	state, err := m.Paths.ReadState()
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(state.Sandboxes)) {
		b := state.Sandboxes[name]
		if b.Env != envName || sandbox != "" && name != sandbox || b.State == "missing" || b.State == "creating" {
			continue
		}
		guard, err := m.guard(name)
		if err != nil {
			return err
		}
		if renew != "" {
			delete(b.Secrets, renew)
		}
		err = m.syncSecrets(ctx, &b, env)
		if err == nil {
			err = m.saveBox(b)
		}
		guard.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// SecretUse is a token kept somewhere, or one a sandbox needs that is kept
// nowhere, with the sandboxes that take it.
type SecretUse struct {
	Service string `json:"service"`
	// Scope is where it is kept: global, "env <name>" or "sandbox <name>"
	// for one config.yaml keeps, "sbx sandbox <name>" for one sbx keeps
	// for a sandbox that unibox did not give it, "" for one kept nowhere.
	Scope string `json:"scope"`
	// Kept says how: stored by sbx, a variable of sbx's a subscription's
	// token is in, in the keychain or read by a command.
	Kept string `json:"kept"`
	// UsedBy are the sandboxes that take this one, those an env would make
	// marked "(not made)"; Needed whether any of them must have it.
	UsedBy []string `json:"used_by"`
	Needed bool     `json:"needed,omitempty"`
	// Placeholder is a variable's, by which sbx forgets it.
	Placeholder string `json:"placeholder,omitempty"`
	// Command is the person's own command sbx reads the token with, ""
	// for one kept otherwise.
	Command string `json:"command,omitempty"`
}

// SecretOverview is every token kept, global, an env's or a sandbox's,
// and every one needed and kept nowhere, with the sandboxes that take
// each: those unibox has, and the one each env without one would make.
// An env whose files cannot be read is named in skipped.
func (m *Manager) SecretOverview(ctx context.Context) (out []SecretUse, skipped []string, err error) {
	have, err := m.SBX.Secrets(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot list sbx's secrets: %w", err)
	}
	state, err := m.Paths.ReadState()
	if err != nil {
		return nil, nil, err
	}
	rows := map[string]*SecretUse{}
	order := []string{}
	row := func(scope, service, kept string) *SecretUse {
		key := scope + "\x00" + service + "\x00" + kept
		if r, ok := rows[key]; ok {
			return r
		}
		r := &SecretUse{Service: service, Scope: scope, Kept: kept, UsedBy: []string{}}
		rows[key] = r
		order = append(order, key)
		return r
	}
	ours := map[string]bool{}
	for _, b := range state.Sandboxes {
		for service := range b.Secrets {
			ours[b.Name+"\x00"+service] = true
		}
		for _, placeholder := range b.CustomSecrets {
			ours[b.Name+"\x00custom\x00"+placeholder] = true
		}
	}
	// A custom secret a team declares is shown by its service.
	teamCustom := map[string]string{}
	for _, envName := range sortedKeys(m.Config.Envs) {
		if env, err := m.Config.LoadEnv(envName); err == nil {
			if guides, err := TokenGuides(env.Config.Files); err == nil {
				for service, g := range guides {
					if g.Custom != nil {
						teamCustom[g.Custom.Placeholder] = service
					}
				}
			}
		}
	}
	for _, s := range have {
		switch {
		case s.Type == "custom" && ours[s.Scope+"\x00custom\x00"+s.Placeholder]:
			// The env's or sandbox's own, below.
		case s.Type == "custom" && s.Scope == "global":
			row("global", cmp.Or(teamCustom[s.Placeholder], s.Env), "variable").Placeholder = s.Placeholder
		case s.Type == "custom":
			row("sbx sandbox "+s.Scope, cmp.Or(teamCustom[s.Placeholder], s.Env), "variable").Placeholder = s.Placeholder
		case s.Scope == "global" && m.Config.Secrets[s.Name].Command != "":
			// The person's own, below, which unibox has sbx keep.
		case s.Scope == "global":
			row("global", s.Name, "sbx")
		case !ours[s.Scope+"\x00"+s.Name]:
			// One unibox has sbx keep is the env's or sandbox's below.
			row("sbx sandbox "+s.Scope, s.Name, "sbx")
		}
	}
	for _, service := range sortedKeys(m.Config.Secrets) {
		c := m.Config.Secrets[service]
		row("global", service, ownText(c)).Command = ownCommand(c)
	}
	for _, name := range sortedKeys(m.Config.Envs) {
		for _, service := range sortedKeys(m.Config.Envs[name].Secrets) {
			c := m.Config.Envs[name].Secrets[service]
			row("env "+name, service, ownText(c)).Command = ownCommand(c)
		}
	}
	for _, name := range sortedKeys(m.Config.Sandboxes) {
		for _, service := range sortedKeys(m.Config.Sandboxes[name].Secrets) {
			c := m.Config.Sandboxes[name].Secrets[service]
			row("sandbox "+name, service, ownText(c)).Command = ownCommand(c)
		}
	}
	// Which each sandbox takes is what it would be told it has.
	boxes := map[string][]string{}
	for _, name := range sortedKeys(state.Sandboxes) {
		b := state.Sandboxes[name]
		if b.Env != "" {
			boxes[b.Env] = append(boxes[b.Env], name)
		}
	}
	for _, envName := range sortedKeys(m.Config.Envs) {
		env, err := m.Config.LoadEnv(envName)
		if err != nil {
			skipped = append(skipped, envName)
			continue
		}
		names, made := boxes[envName], true
		if len(names) == 0 {
			names, made = []string{env.SandboxName()}, false
		}
		for _, sandbox := range names {
			needed, err := m.NeededSecrets(ctx, env, sandbox)
			if err != nil {
				skipped = append(skipped, envName)
				break
			}
			who := sandbox
			if !made {
				who += " (not made)"
			}
			for _, l := range needed {
				var r *SecretUse
				switch {
				case !l.Stored:
					r = row("", l.Service, "missing")
				case l.Own != "":
					r = row(l.Scope, l.Service, l.Own)
					r.Command = cmp.Or(r.Command, l.Command)
				case l.Placeholder != "" && l.Scope == "global":
					r = row("global", l.Service, "variable")
					r.Placeholder = l.Placeholder
				case l.Placeholder != "":
					r = row("sbx sandbox "+l.Scope, l.Service, "variable")
					r.Placeholder = l.Placeholder
				case l.Scope == "global":
					r = row("global", l.Service, "sbx")
				default:
					r = row("sbx sandbox "+l.Scope, l.Service, "sbx")
				}
				if !slices.Contains(r.UsedBy, who) {
					r.UsedBy = append(r.UsedBy, who)
				}
				r.Needed = r.Needed || !l.Optional
			}
		}
	}
	for _, key := range order {
		out = append(out, *rows[key])
	}
	// By service, then from the widest scope to the narrowest.
	rank := func(scope string) int {
		switch {
		case scope == "global":
			return 0
		case strings.HasPrefix(scope, "env "):
			return 1
		case scope == "":
			return 4
		case strings.HasPrefix(scope, "sbx "):
			return 3
		}
		return 2
	}
	slices.SortStableFunc(out, func(a, b SecretUse) int {
		return cmp.Or(cmp.Compare(a.Service, b.Service), cmp.Compare(rank(a.Scope), rank(b.Scope)), cmp.Compare(a.Scope, b.Scope))
	})
	return out, slices.Compact(skipped), nil
}
