package unibox

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// IndexedRepo is a repository a team or a person names, to pick for a
// task by its name: its forge address, the branch a task works on unless
// told otherwise, and whether a new task takes it - always, every new task
// of the env, mounted or cloned; on, picked to begin with in unibox task
// new; off, only when picked. A context repository - decisions, a
// specification - is one a task reads: it stays on its ref, and no task's
// branch is made or pushed there. Unsaid, one that says always is one.
type IndexedRepo struct {
	URL         string `yaml:"url,omitempty" json:"url"`
	Ref         string `yaml:"ref,omitempty" json:"ref,omitempty"`
	Default     string `yaml:"default,omitempty" json:"default,omitempty"`
	Context     *bool  `yaml:"context,omitempty" json:"context,omitempty"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	// Instructions are what a task's agents are told of the repository,
	// gathered with the others' into the task's AGENTS.md.
	Instructions string `yaml:"instructions,omitempty" json:"instructions,omitempty"`
	// Checkout is the person's checkout of a forge's repository on this
	// machine, which a task mounts rather than cloning - or clones from
	// the forge when told to. Only the person's layers say it, and one no
	// longer there is as if unsaid.
	Checkout string `yaml:"checkout,omitempty" json:"checkout,omitempty"`
	// From is the layer that names it, FromRepo to FromYours, and
	// DefaultFrom the one that says its Default.
	From        string `yaml:"-" json:"from,omitempty"`
	DefaultFrom string `yaml:"-" json:"default_from,omitempty"`
	// TeamDescription and YourDescription are what the team's files and
	// the person say of it, each the last of its layers; Description is
	// both, the person's after the team's, as neither replaces the other.
	TeamDescription string `yaml:"-" json:"team_description,omitempty"`
	YourDescription string `yaml:"-" json:"your_description,omitempty"`
}

// yours says whether a layer is the person's rather than the team's.
func yours(from string) bool {
	return from == FromYours || from == FromYoursAll || from == FromYoursEnvRepo
}

// isPath says whether an address is a directory of the host rather than a
// forge's: absolute, or under the home or the current directory.
func isPath(address string) bool {
	return strings.HasPrefix(address, "/") || strings.HasPrefix(address, "~") || strings.HasPrefix(address, ".")
}

// LocalPath is the host directory a repository is, which a task mounts:
// the directory it names, or the person's checkout of the forge's
// repository it names; "" for one a task clones from its forge.
func (r IndexedRepo) LocalPath() string {
	if !isPath(r.URL) {
		if r.Checkout == "" {
			return ""
		}
		p, err := ExpandPath(r.Checkout)
		if err != nil || !isDir(p) {
			return ""
		}
		return p
	}
	p, err := ExpandPath(r.URL)
	if err != nil {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return p
}

// IsContext says whether a task reads the repository rather than works in
// it.
func (r IndexedRepo) IsContext() bool {
	if r.Context != nil {
		return *r.Context
	}
	return r.Default == RepoAlways
}

// What a repository's default may be.
const (
	RepoOff    = "off"
	RepoOn     = "on"
	RepoAlways = "always"
)

// RepoDefaults are the defaults a repository may have, from the least.
var RepoDefaults = []string{RepoOff, RepoOn, RepoAlways}

// repoDefault reads a default as a person writes it: on, off or always, or
// true and false for on and off.
func repoDefault(s string) (string, bool) {
	if strings.EqualFold(s, RepoAlways) {
		return RepoAlways, true
	}
	if on, ok := onOff(s); ok {
		return map[bool]string{true: RepoOn, false: RepoOff}[on], true
	}
	return "", false
}

// UnmarshalYAML takes a repository as its address alone, or as {url, ref,
// default, description}; a person's entry may say only default, which
// switches a repository of the team's.
func (r *IndexedRepo) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		*r = IndexedRepo{URL: n.Value}
		return nil
	case yaml.MappingNode:
		*r = IndexedRepo{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if v.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: %s is one value", v.Line, k.Value)
			}
			switch k.Value {
			case "url":
				r.URL = v.Value
			case "ref":
				r.Ref = v.Value
			case "description":
				r.Description = v.Value
			case "instructions":
				r.Instructions = v.Value
			case "checkout":
				r.Checkout = v.Value
			case "context":
				on, ok := onOff(v.Value)
				if !ok {
					return fmt.Errorf("line %d: a repository's context is true or false", v.Line)
				}
				r.Context = &on
			case "default":
				d, ok := repoDefault(v.Value)
				if !ok {
					return fmt.Errorf("line %d: a repository's default is always, on or off", v.Line)
				}
				r.Default = d
			default:
				return fmt.Errorf("line %d: a repository says url, ref, default, context, description, instructions and checkout, not %s", k.Line, k.Value)
			}
		}
		return nil
	}
	return fmt.Errorf("line %d: a repository is its address, or {url: ..., ref: main, default: on}", n.Line)
}

// MarshalYAML writes a repository with its address alone as just that, as
// a person would write it.
func (r IndexedRepo) MarshalYAML() (any, error) {
	if r.Ref == "" && r.Default == "" && r.Context == nil && r.Description == "" && r.Instructions == "" && r.Checkout == "" {
		return r.URL, nil
	}
	type plain IndexedRepo
	return plain(r), nil
}

// validRepo checks a repository as a layer names it: its address a forge
// one, and a switch only for a repository named under it.
func validRepo(name string, r IndexedRepo, known bool) error {
	if err := ValidName(name); err != nil {
		return fmt.Errorf("repository %q: %w", name, err)
	}
	if r.URL == "" {
		if !known {
			return fmt.Errorf("repository %s says no url, and nothing under it names one", name)
		}
		return nil
	}
	if isPath(r.URL) {
		return nil
	}
	if _, err := CloneURL(r.URL); err != nil {
		return fmt.Errorf("repository %s: %w; or give a directory of this machine, starting with / or ~", name, err)
	}
	return nil
}

// layerRepos lays a layer's repositories over those beneath: a field it
// says wins, one it leaves out is kept.
func layerRepos(out map[string]IndexedRepo, layer map[string]IndexedRepo, from string) error {
	for name, r := range layer {
		was, known := out[name]
		// A switch said for more envs than this skips an env without the
		// repository, as another env may have it.
		if r.URL == "" && !known && (from == FromYoursAll || from == FromYoursEnvRepo) {
			continue
		}
		if err := validRepo(name, r, known); err != nil {
			return err
		}
		if !known {
			was.From = from
		}
		if r.URL != "" {
			was.URL = r.URL
		}
		if r.Ref != "" {
			was.Ref = r.Ref
		}
		if r.Description != "" {
			if yours(from) {
				was.YourDescription = r.Description
			} else {
				was.TeamDescription = r.Description
			}
			was.Description = strings.Join(slices.DeleteFunc([]string{was.TeamDescription, was.YourDescription}, func(s string) bool { return s == "" }), "\n\n")
		}
		if r.Context != nil {
			was.Context = r.Context
		}
		if r.Instructions != "" {
			was.Instructions = r.Instructions
		}
		if r.Checkout != "" && yours(from) {
			was.Checkout = r.Checkout
		}
		if r.Default != "" {
			was.Default, was.DefaultFrom = r.Default, from
		}
		out[name] = was
	}
	return nil
}

// envRepos are an env's repositories, each layer over the one before: the
// repository's unibox.yaml, the env's file's, then the person's for every
// env, for every env of its repository and for this one.
func envRepos(ec EnvConfig, c Config) (map[string]IndexedRepo, error) {
	out := map[string]IndexedRepo{}
	err := readTeamFiles(ec.Files, func(name, from string, doc teamDoc) error {
		if err := layerRepos(out, doc.Repos, from); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, layer := range c.yourLayers(ec) {
		if err := layerRepos(out, layer.Repos, layer.from); err != nil {
			return nil, fmt.Errorf("config.yaml: %w", err)
		}
	}
	for name, r := range out {
		if r.Default == "" {
			r.Default = RepoOff
		}
		out[name] = r
	}
	return out, nil
}

// SetRepo writes a repository of the person's into config.yaml, in the
// scope s says. A field r leaves out is kept from what the person had.
func (m *Manager) SetRepo(s Scope, name string, r IndexedRepo) error {
	if p := r.LocalPath(); p != "" && !isDir(p) {
		return fmt.Errorf("repository %s: %s is no directory of this machine", name, r.URL)
	}
	return m.updateRepos(s, func(_ Config, _ string, repos map[string]IndexedRepo) error {
		was := repos[name]
		if r.URL == "" {
			r.URL = was.URL
		}
		if r.Ref == "" {
			r.Ref = was.Ref
		}
		if r.Description == "" {
			r.Description = was.Description
		}
		if r.Default == "" {
			r.Default = was.Default
		}
		if r.Context == nil {
			r.Context = was.Context
		}
		if r.Instructions == "" {
			r.Instructions = was.Instructions
		}
		if r.Checkout == "" {
			r.Checkout = was.Checkout
		}
		repos[name] = IndexedRepo{URL: r.URL, Ref: r.Ref, Default: r.Default, Context: r.Context, Description: r.Description, Instructions: r.Instructions, Checkout: r.Checkout}
		return nil
	})
}

// RemoveRepo takes a repository of the person's out of config.yaml, in
// the scope s says. One of the team's is not the person's to remove; off
// keeps it from being picked.
func (m *Manager) RemoveRepo(s Scope, name string) error {
	return m.updateRepos(s, func(c Config, key string, repos map[string]IndexedRepo) error {
		if _, ok := repos[name]; !ok {
			switch {
			case s.Env == "":
				return fmt.Errorf("your config.yaml names no repository %s for every env; unibox repo ls says where each comes from", name)
			case s.EnvRepo:
				return fmt.Errorf("your config.yaml names no repository %s for the env repo %s; unibox repo ls says where each comes from", name, key)
			}
			return fmt.Errorf("your config.yaml names no repository %s for env %s; one of the team's stays, and unibox repo default %s off keeps it unpicked", name, s.Env, name)
		}
		delete(repos, name)
		if s.Env != "" && !s.EnvRepo {
			return nil
		}
		// A switch of the person's for one env goes with the repository it
		// switched, where nothing beneath it names one any longer.
		after := c
		after.EnvRepos = maps.Clone(c.EnvRepos)
		after.setRepos(s, key, repos)
		for e, ec := range c.Envs {
			if mine, ok := ec.Repos[name]; !ok || mine.URL != "" {
				continue
			}
			ec.Repos = maps.Clone(ec.Repos)
			delete(ec.Repos, name)
			beneath, err := envRepos(ec, after)
			if err != nil {
				return err
			}
			if _, named := beneath[name]; !named {
				c.Envs[e] = ec
			}
		}
		return nil
	})
}

// SetRepoDefault has a repository of an env always taken, picked to begin
// with or not, for the person, for the env or every env of its repository;
// "" takes their say back. A switch that says what the layers beneath say
// is dropped.
func (m *Manager) SetRepoDefault(s Scope, name, def string) error {
	if s.Env == "" {
		// For every env: a repository of the person's named so.
		return m.updateRepos(s, func(_ Config, _ string, repos map[string]IndexedRepo) error {
			mine, ok := repos[name]
			if !ok {
				return fmt.Errorf("you name no repository %s for every env; unibox repo add -g names one", name)
			}
			mine.Default = def
			repos[name] = mine
			return nil
		})
	}
	return m.updateRepos(s, func(c Config, key string, repos map[string]IndexedRepo) error {
		// What the layers beneath say is what is left with the name taken
		// out of this scope and those over it.
		ec := c.Envs[s.Env]
		ec.Repos = maps.Clone(ec.Repos)
		delete(ec.Repos, name)
		lower := c
		if s.EnvRepo {
			lower.EnvRepos = maps.Clone(c.EnvRepos)
			lower.setRepos(s, key, without(repos, name))
		}
		under, err := envRepos(ec, lower)
		if err != nil {
			return err
		}
		beneath, known := under[name]
		mine, had := repos[name]
		if !known && !had {
			return fmt.Errorf("env %s has no repository %s; unibox repo ls lists them", s.Env, name)
		}
		switch {
		case def == "" && mine.URL == "":
			delete(repos, name)
		case def == "":
			mine.Default = ""
			repos[name] = mine
		case known && mine.URL == "" && mine.Ref == "" && mine.Context == nil && mine.Description == "" && mine.Instructions == "" && beneath.Default == def:
			delete(repos, name)
		default:
			mine.Default = def
			repos[name] = mine
		}
		return nil
	})
}

// SetRepoDescription says what a repository of the env is, for the person,
// in the scope s says - shown where it is picked, and told to the agent
// that plans - after the team's, which it leaves be; "" takes the
// person's back.
func (m *Manager) SetRepoDescription(s Scope, name, description string) error {
	if s.Env == "" {
		if m.Config.Repos[name].URL == "" {
			return Fail(4, "repo_not_found", "you name no repository %s for every env; unibox repo add -g names one", name)
		}
	} else {
		env, err := m.Config.LoadEnv(s.Env)
		if err != nil {
			return err
		}
		if _, ok := env.Repos[name]; !ok {
			return fmt.Errorf("env %s has no repository %s; unibox repo ls lists them", s.Env, name)
		}
	}
	return m.updateRepos(s, func(_ Config, _ string, repos map[string]IndexedRepo) error {
		mine := repos[name]
		mine.Description = strings.TrimSpace(description)
		if mine == (IndexedRepo{}) {
			delete(repos, name)
		} else {
			repos[name] = mine
		}
		return nil
	})
}

func without[V any](m map[string]V, name string) map[string]V {
	m = maps.Clone(m)
	delete(m, name)
	return m
}

// setRepos makes repos the person's repositories in the scope s says; key
// is the env repo's, for that scope.
func (c *Config) setRepos(s Scope, key string, repos map[string]IndexedRepo) {
	if len(repos) == 0 {
		repos = nil
	}
	switch {
	case s.Env == "":
		c.Repos = repos
	case s.EnvRepo:
		er := c.EnvRepos[key]
		er.Repos = repos
		c.setEnvRepo(key, er)
	default:
		ec := c.Envs[s.Env]
		ec.Repos = repos
		c.Envs[s.Env] = ec
	}
}

// setEnvRepo keeps what the person says for an env repo, and forgets the
// env repo once they say nothing for it. The map is written in place.
func (c *Config) setEnvRepo(key string, er EnvRepoConfig) {
	if er.empty() {
		delete(c.EnvRepos, key)
		if len(c.EnvRepos) == 0 {
			c.EnvRepos = nil
		}
		return
	}
	if c.EnvRepos == nil {
		c.EnvRepos = map[string]EnvRepoConfig{}
	}
	c.EnvRepos[key] = er
}

// updateRepos changes the person's repositories in config.yaml in the
// scope s says, and checks every env's index still reads. change is given
// the env repo's key for that scope.
func (m *Manager) updateRepos(s Scope, change func(c Config, key string, repos map[string]IndexedRepo) error) error {
	// Read and written whole: descriptions written side by side, as tools
	// describe repositories in the background, would undo each other.
	lock, err := LockFile(filepath.Join(m.Paths.Config, "config.lock"), false, true)
	if err != nil {
		return err
	}
	defer lock.Close()
	c, err := m.Paths.LoadConfig()
	if err != nil {
		return err
	}
	c.Envs = maps.Clone(c.Envs)
	c.EnvRepos = maps.Clone(c.EnvRepos)
	repos, key := c.Repos, ""
	if s.Env != "" {
		ec, ok := c.Envs[s.Env]
		if !ok {
			return Fail(4, "env_not_found", "there is no env %s; unibox env ls lists them", s.Env)
		}
		repos = ec.Repos
		if s.EnvRepo {
			if key, err = c.EnvRepoOf(s.Env); err != nil {
				return err
			}
			repos = c.EnvRepos[key].Repos
		}
	}
	repos = maps.Clone(repos)
	if repos == nil {
		repos = map[string]IndexedRepo{}
	}
	if err := change(c, key, repos); err != nil {
		return err
	}
	c.setRepos(s, key, repos)
	for name, e := range c.Envs {
		if _, err := envRepos(e, c); err != nil {
			return fmt.Errorf("env %s: %w", name, err)
		}
	}
	if err := m.Paths.SaveConfig(c); err != nil {
		return err
	}
	m.Config = c
	return nil
}

// RepoDefaultOf reads a repository's default as a person types it.
func RepoDefaultOf(s string) (string, bool) { return repoDefault(s) }

// EveryEnvRepos are the repositories the person names for every env, as
// an env to find one in by its name, checkout or address.
func (c Config) EveryEnvRepos() Env {
	return Env{Name: "every env", Repos: c.Repos}
}

// FindRepo is the name of the env's repository ref stands for: its name;
// a directory of this machine - a checkout, or one within it - by the
// entry that names that checkout, else by its origin; or a forge address,
// by the entry that names it, else by a checkout of it. An entry that
// names the address or directory itself wins over one found through an
// origin, so a tool that added an address finds that one.
func (e Env) FindRepo(ctx context.Context, ref string) (string, error) {
	if _, ok := e.Repos[ref]; ok && ValidName(ref) == nil {
		return ref, nil
	}
	address := ""
	if p, err := ExpandPath(ref); err == nil && isDir(p) {
		top := realPath(p)
		if t, err := git(ctx, p, "rev-parse", "--show-toplevel"); err == nil && strings.TrimSpace(t) != "" {
			top = realPath(strings.TrimSpace(t))
		}
		if names := e.reposWhere(func(r IndexedRepo) bool { l := r.LocalPath(); return l != "" && realPath(l) == top }); len(names) > 0 {
			return e.oneRepo(ref, names)
		}
		address = SourceURL(ctx, top)
	} else if isPath(ref) {
		return "", Fail(4, "repo_not_found", "%s is no directory of this machine; give a repository's name, directory or address", ref)
	} else {
		address = SourceURL(ctx, ref)
	}
	if address == "" {
		return "", e.noRepo(ref)
	}
	same := func(source string) bool { return strings.EqualFold(SourceURL(ctx, source), address) }
	if names := e.reposWhere(func(r IndexedRepo) bool { return !isPath(r.URL) && r.URL != "" && same(r.URL) }); len(names) > 0 {
		return e.oneRepo(ref, names)
	}
	if names := e.reposWhere(func(r IndexedRepo) bool { l := r.LocalPath(); return l != "" && isDir(l) && same(l) }); len(names) > 0 {
		return e.oneRepo(ref, names)
	}
	return "", e.noRepo(ref)
}

func (e Env) reposWhere(match func(IndexedRepo) bool) []string {
	out := []string{}
	for _, name := range slices.Sorted(maps.Keys(e.Repos)) {
		if match(e.Repos[name]) {
			out = append(out, name)
		}
	}
	return out
}

func (e Env) oneRepo(ref string, names []string) (string, error) {
	if len(names) > 1 {
		return "", Fail(4, "repo_ambiguous", "%s is env %s's repositories %s; give one by its name", ref, e.Name, strings.Join(names, ", "))
	}
	return names[0], nil
}

func (e Env) noRepo(ref string) error {
	return Fail(4, "repo_not_found", "env %s has no repository %s; unibox repo add %s -e %s names it", e.Name, ref, ref, e.Name)
}

// realPath is a directory as the system has it, links resolved, so two
// spellings of one checkout compare equal.
func realPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}

// scopeRepos are the person's repositories of the layer s says, as
// config.yaml has them.
func (c Config) scopeRepos(s Scope) map[string]IndexedRepo {
	switch {
	case s.Env == "":
		return c.Repos
	case s.EnvRepo:
		key, err := c.EnvRepoOf(s.Env)
		if err != nil {
			return nil
		}
		return c.EnvRepos[key].Repos
	}
	return c.Envs[s.Env].Repos
}

// scopeEnvs are the envs a layer reaches: every env, every env of one
// env repository, or one.
func (c Config) scopeEnvs(s Scope) []string {
	if s.Env != "" && !s.EnvRepo {
		return []string{s.Env}
	}
	key := ""
	if s.EnvRepo {
		key, _ = c.EnvRepoOf(s.Env)
	}
	out := []string{}
	for _, name := range slices.Sorted(maps.Keys(c.Envs)) {
		if key == "" || EnvRepoKey(c.Envs[name]) == key {
			out = append(out, name)
		}
	}
	return out
}

// NameFor is the name a repository at address gets in the layer s says,
// from names, the ones it may be given in order; known says the layer
// names it already - for one env, any layer of the env. Every env the
// layer reaches is asked, so a name is never one an env has for another
// address, where the layers would merge two repositories into one; and
// one an env knows the address by is taken where it fits every env, so
// the two merge into one rather than standing twice.
func (m *Manager) NameFor(ctx context.Context, s Scope, address string, names []string) (name string, known bool, err error) {
	c := m.Config
	want := SourceURL(ctx, address)
	if p, err := ExpandPath(address); err == nil && isDir(p) {
		want = ""
		address = realPath(p)
	}
	seen := map[string]string{}
	urlOf := func(source string) string {
		if u, ok := seen[source]; ok {
			return u
		}
		seen[source] = SourceURL(ctx, source)
		return seen[source]
	}
	same := func(r IndexedRepo) bool {
		if l := r.LocalPath(); l != "" {
			if want == "" {
				return realPath(l) == address
			}
			return isDir(l) && strings.EqualFold(urlOf(l), want)
		}
		return want != "" && strings.EqualFold(urlOf(r.URL), want)
	}
	own := c.scopeRepos(s)
	for _, n := range slices.Sorted(maps.Keys(own)) {
		if own[n].URL != "" && same(own[n]) {
			return n, true, nil
		}
	}
	envs := []Env{}
	for _, e := range c.scopeEnvs(s) {
		if env, err := c.LoadEnv(e); err == nil {
			envs = append(envs, env)
		}
	}
	if s.Env != "" && !s.EnvRepo && len(envs) == 1 {
		if n, err := envs[0].FindRepo(ctx, address); err == nil {
			return n, true, nil
		}
	}
	fits := func(n string) bool {
		if r, ok := own[n]; ok && r.URL != "" && !same(r) {
			return false
		}
		for _, env := range envs {
			if r, ok := env.Repos[n]; ok && !same(r) {
				return false
			}
		}
		return true
	}
	for _, env := range envs {
		if n, err := env.FindRepo(ctx, address); err == nil && fits(n) {
			return n, false, nil
		}
	}
	for _, n := range names {
		if fits(n) {
			return n, false, nil
		}
	}
	return "", false, fmt.Errorf("every name of %s is taken; name it: unibox repo add <name> %s", address, address)
}

// CheckoutOf is the repository named by a forge's address where s says
// that dir, a checkout of the person's, is a checkout of: in the layer
// itself, else in an env the layer reaches. ok is false where none is, or
// where one names the directory itself.
func (m *Manager) CheckoutOf(ctx context.Context, s Scope, dir string) (name string, ok bool) {
	origin := SourceURL(ctx, dir)
	if origin == "" {
		return "", false
	}
	of := func(r IndexedRepo) bool {
		return r.URL != "" && !isPath(r.URL) && strings.EqualFold(SourceURL(ctx, r.URL), origin)
	}
	own := m.Config.scopeRepos(s)
	for _, n := range slices.Sorted(maps.Keys(own)) {
		if of(own[n]) {
			return n, true
		}
	}
	for _, e := range m.Config.scopeEnvs(s) {
		env, err := m.Config.LoadEnv(e)
		if err != nil {
			continue
		}
		for _, n := range slices.Sorted(maps.Keys(env.Repos)) {
			if of(env.Repos[n]) {
				return n, true
			}
		}
	}
	return "", false
}

// RecordCheckout records dir as the person's checkout of the repository
// name, where s says: a task mounts it from then on. An entry of the
// person's that names dir itself, in that layer or one narrower - the same
// repository named a second time - is taken into it: what it said that
// name's own entry does not is kept there, and it is forgotten. merged are
// the names forgotten.
func (m *Manager) RecordCheckout(s Scope, name, dir string) (merged []string, err error) {
	at, err := ExpandPath(dir)
	if err != nil {
		return nil, err
	}
	at = realPath(at)
	err = m.updateRepos(s, func(c Config, key string, repos map[string]IndexedRepo) error {
		mine := repos[name]
		mine.Checkout = dir
		// take forgets, in place, a layer's entries naming dir.
		take := func(layer map[string]IndexedRepo) {
			for _, n := range slices.Sorted(maps.Keys(layer)) {
				r := layer[n]
				p, err := ExpandPath(r.URL)
				if n == name || !isPath(r.URL) || err != nil || realPath(p) != at {
					continue
				}
				mine.Ref = cmp.Or(mine.Ref, r.Ref)
				mine.Default = cmp.Or(mine.Default, r.Default)
				mine.Description = cmp.Or(mine.Description, r.Description)
				mine.Instructions = cmp.Or(mine.Instructions, r.Instructions)
				if mine.Context == nil {
					mine.Context = r.Context
				}
				delete(layer, n)
				merged = append(merged, n)
			}
		}
		take(repos)
		// The narrower layers the scope reaches.
		if s.Env == "" || s.EnvRepo {
			for _, k := range slices.Sorted(maps.Keys(c.EnvRepos)) {
				if s.EnvRepo && k != key {
					continue
				}
				if er := c.EnvRepos[k]; len(er.Repos) > 0 {
					take(er.Repos)
					c.setEnvRepo(k, er)
				}
			}
			for _, e := range c.scopeEnvs(s) {
				take(c.Envs[e].Repos)
			}
		}
		repos[name] = mine
		return nil
	})
	return merged, err
}

// ScopeRepoURL is the address a repository has where s says - the layer,
// or for one env the env with every layer of it; "" where it has none.
func (c Config) ScopeRepoURL(s Scope, name string) string {
	if u := c.scopeRepos(s)[name].URL; u != "" {
		return u
	}
	if s.Env != "" && !s.EnvRepo {
		if env, err := c.LoadEnv(s.Env); err == nil {
			return env.Repos[name].URL
		}
	}
	return ""
}

// RepoPlace is a repository where it is named: the layer a description
// of it is written in, the env it was found in, and its name there.
type RepoPlace struct {
	Scope Scope
	Env   string
	Name  string
}

// LocateRepo finds the repository ref stands for - a name, a checkout or
// an address - wherever the person or the team names it: every env, or
// env alone where it is given, the envs of first ahead. Each place is a
// layer that names it: the person's of every env, of an env repository or
// of an env, or, named by the team alone, its env repository's envs. A
// name two addresses go by in different envs is no one repository.
func (m *Manager) LocateRepo(ctx context.Context, ref, env string, first ...string) ([]RepoPlace, error) {
	c := m.Config
	envs := []string{env}
	if env == "" {
		envs = slices.Sorted(maps.Keys(c.Envs))
		for i := len(first) - 1; i >= 0; i-- {
			if j := slices.Index(envs, first[i]); j > 0 {
				envs = append([]string{first[i]}, slices.Delete(envs, j, j+1)...)
			}
		}
	}
	places := []RepoPlace{}
	seen := map[string]bool{}
	addresses := map[string]bool{}
	var lastErr error
	for _, e := range envs {
		ev, err := c.LoadEnv(e)
		if err != nil {
			lastErr = err
			continue
		}
		n, err := ev.FindRepo(ctx, ref)
		if err != nil {
			lastErr = err
			continue
		}
		addresses[strings.ToLower(cmpOr(SourceURL(ctx, ev.Repos[n].URL), ev.Repos[n].URL))] = true
		scope, key := Scope{Env: e}, "env:"+e
		envRepo := EnvRepoKey(c.Envs[e])
		switch {
		case c.Envs[e].Repos[n].URL != "":
		case envRepo != "" && c.EnvRepos[envRepo].Repos[n].URL != "":
			scope, key = Scope{Env: e, EnvRepo: true}, "env-repo:"+envRepo
		case c.Repos[n].URL != "":
			scope, key = Scope{}, "every"
		case envRepo != "":
			scope, key = Scope{Env: e, EnvRepo: true}, "env-repo:"+envRepo
		}
		if !seen[key+"/"+n] {
			seen[key+"/"+n] = true
			places = append(places, RepoPlace{Scope: scope, Env: e, Name: n})
		}
	}
	if len(places) == 0 {
		if env != "" || lastErr != nil && !strings.Contains(lastErr.Error(), "has no repository") {
			return nil, lastErr
		}
		return nil, Fail(4, "repo_not_found", "no env names a repository %s; unibox repo add %s -e <env> names it", ref, ref)
	}
	if len(addresses) > 1 {
		envs := []string{}
		for _, p := range places {
			envs = append(envs, p.Env)
		}
		return nil, Fail(4, "repo_ambiguous", "%s is a different repository in envs %s; say which with -e, or give its address", ref, strings.Join(envs, ", "))
	}
	return places, nil
}
