package unibox

import (
	"fmt"
	"maps"
	"path/filepath"
)

// layerMaps are where one kind of the person's entries - repositories,
// ports, skills - is kept in each scope of config.yaml.
type layerMaps[T any] struct {
	top     func(*Config) *map[string]T
	envRepo func(*EnvRepoConfig) *map[string]T
	env     func(*EnvConfig) *map[string]T
}

// moveEntry moves the person's entry of a name from one scope of
// config.yaml to another, and keeps the change only while every env still
// reads. Where the other says something of the name already - a switch of
// it, its own checkout - that stands, the moved entry filling in what it
// leaves unsaid (under).
func moveEntry[T any](m *Manager, l layerMaps[T], what, name string, from, to Scope, under func(over, moved T) T, check func(Config) error) error {
	if from == to {
		return nil
	}
	lock, err := LockFile(filepath.Join(m.Paths.Config, "config.lock"), false, true)
	if err != nil {
		return err
	}
	defer lock.Close()
	c, err := m.Paths.LoadConfig()
	if err != nil {
		return err
	}
	c.Envs, c.EnvRepos = maps.Clone(c.Envs), maps.Clone(c.EnvRepos)
	read := func(s Scope) (map[string]T, error) {
		switch {
		case s.Env == "":
			return maps.Clone(*l.top(&c)), nil
		case s.EnvRepo:
			key, err := c.EnvRepoOf(s.Env)
			if err != nil {
				return nil, err
			}
			er := c.EnvRepos[key]
			return maps.Clone(*l.envRepo(&er)), nil
		}
		ec, ok := c.Envs[s.Env]
		if !ok {
			return nil, Fail(4, "env_not_found", "there is no env %s; unibox env ls lists them", s.Env)
		}
		return maps.Clone(*l.env(&ec)), nil
	}
	write := func(s Scope, v map[string]T) {
		if len(v) == 0 {
			v = nil
		}
		switch {
		case s.Env == "":
			*l.top(&c) = v
		case s.EnvRepo:
			key, _ := c.EnvRepoOf(s.Env)
			er := c.EnvRepos[key]
			*l.envRepo(&er) = v
			c.setEnvRepo(key, er)
		default:
			ec := c.Envs[s.Env]
			*l.env(&ec) = v
			c.Envs[s.Env] = ec
		}
	}
	src, err := read(from)
	if err != nil {
		return err
	}
	v, ok := src[name]
	if !ok {
		return fmt.Errorf("you name no %s %s %s", what, name, scopeWords(from))
	}
	dst, err := read(to)
	if err != nil {
		return err
	}
	if dst == nil {
		dst = map[string]T{}
	}
	if had, ok := dst[name]; ok {
		v = under(had, v)
	}
	dst[name] = v
	write(to, dst)
	src, _ = read(from)
	delete(src, name)
	write(from, src)
	if check != nil {
		if err := check(c); err != nil {
			return err
		}
	}
	if err := m.Paths.SaveConfig(c); err != nil {
		return err
	}
	m.Config = c
	return nil
}

// everyEnv checks every env still reads with c, by read.
func everyEnv(read func(EnvConfig, Config) error) func(Config) error {
	return func(c Config) error {
		for name, e := range c.Envs {
			if err := read(e, c); err != nil {
				return fmt.Errorf("env %s: %w", name, err)
			}
		}
		return nil
	}
}

// MoveRepo moves a repository of the person's from one scope of
// config.yaml to another.
func (m *Manager) MoveRepo(name string, from, to Scope) error {
	l := layerMaps[IndexedRepo]{
		top:     func(c *Config) *map[string]IndexedRepo { return &c.Repos },
		envRepo: func(e *EnvRepoConfig) *map[string]IndexedRepo { return &e.Repos },
		env:     func(e *EnvConfig) *map[string]IndexedRepo { return &e.Repos },
	}
	return moveEntry(m, l, "repository", name, from, to, func(over, moved IndexedRepo) IndexedRepo {
		over.URL, over.Ref, over.Default = cmpOr(over.URL, moved.URL), cmpOr(over.Ref, moved.Ref), cmpOr(over.Default, moved.Default)
		over.Description, over.Instructions, over.Checkout = cmpOr(over.Description, moved.Description), cmpOr(over.Instructions, moved.Instructions), cmpOr(over.Checkout, moved.Checkout)
		if over.Context == nil {
			over.Context = moved.Context
		}
		return over
	}, everyEnv(func(e EnvConfig, c Config) error { _, err := envRepos(e, c); return err }))
}

// MovePort moves a port of the person's from one scope of config.yaml to
// another.
func (m *Manager) MovePort(name string, from, to Scope) error {
	l := layerMaps[Port]{
		top:     func(c *Config) *map[string]Port { return &c.Ports },
		envRepo: func(e *EnvRepoConfig) *map[string]Port { return &e.Ports },
		env:     func(e *EnvConfig) *map[string]Port { return &e.Ports },
	}
	return moveEntry(m, l, "port", name, from, to, func(over, moved Port) Port {
		over.Spec = cmpOr(over.Spec, moved.Spec)
		return over
	}, everyEnv(func(e EnvConfig, c Config) error { _, err := envPorts(e, c); return err }))
}

// MoveSkill moves a skill of the person's, or their say of one, from one
// scope of config.yaml to another.
func (m *Manager) MoveSkill(name string, from, to Scope) error {
	l := layerMaps[Skill]{
		top:     func(c *Config) *map[string]Skill { return &c.Skills },
		envRepo: func(e *EnvRepoConfig) *map[string]Skill { return &e.Skills },
		env:     func(e *EnvConfig) *map[string]Skill { return &e.Skills },
	}
	return moveEntry(m, l, "skill", name, from, to, underSkill, everyEnv(func(e EnvConfig, c Config) error {
		c.paths = m.Paths
		_, _, err := c.envSkills(e)
		return err
	}))
}

// MoveSkillSource moves a repository of skills of the person's from one
// scope of config.yaml to another.
func (m *Manager) MoveSkillSource(name string, from, to Scope) error {
	l := layerMaps[SkillSource]{
		top:     func(c *Config) *map[string]SkillSource { return &c.SkillSources },
		envRepo: func(e *EnvRepoConfig) *map[string]SkillSource { return &e.SkillSources },
		env:     func(e *EnvConfig) *map[string]SkillSource { return &e.SkillSources },
	}
	return moveEntry(m, l, "skill source", name, from, to, func(over, moved SkillSource) SkillSource {
		if over.URL == "" {
			return moved
		}
		return over
	}, everyEnv(func(e EnvConfig, c Config) error {
		c.paths = m.Paths
		_, _, err := c.envSkills(e)
		return err
	}))
}

// ScopeOfRule is the scope the person keeps their rule for a host a
// sandbox reaches in, and whether they keep one.
func (m *Manager) ScopeOfRule(sandbox, host string) (NetScope, bool) {
	for _, r := range m.networkOf(sandbox) {
		if r.Host() != host {
			continue
		}
		switch r.From {
		case FromYoursSandbox:
			return NetScope{Sandbox: sandbox}, true
		case FromYours:
			if s, err := m.Paths.ReadState(); err == nil {
				return NetScope{Env: s.Sandboxes[sandbox].Env}, true
			}
		case FromYoursAll:
			return NetScope{}, true
		}
	}
	return NetScope{}, false
}

// underSkill fills in what a skill said in a scope leaves unsaid from one
// moved there.
func underSkill(over, moved Skill) Skill {
	if over.URL == "" && over.Source == "" {
		over.URL, over.Path, over.Ref, over.Source = moved.URL, moved.Path, moved.Ref, moved.Source
	}
	if over.Install == nil {
		over.Install = moved.Install
	}
	over.Description = cmpOr(over.Description, moved.Description)
	return over
}
