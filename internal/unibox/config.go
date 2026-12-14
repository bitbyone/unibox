// Package unibox owns sandbox environments independently of unagit.
package unibox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/tobola/unibox/internal/unibox/api"
	"gopkg.in/yaml.v3"
)

var identifier = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func ValidName(s string) error {
	if !identifier.MatchString(s) {
		return fmt.Errorf("invalid name %q; use lowercase letters, digits and hyphens (up to 63 characters)", s)
	}
	return nil
}

// legacyRuntime is how unibox 1 kept a runtime's settings; only sbx's
// carry over.
type legacyRuntime struct {
	On       *bool `yaml:"on,omitempty"`
	StopIdle *bool `yaml:"stop_idle,omitempty"`
	SSHAgent *bool `yaml:"ssh_agent,omitempty"`
}

type Config struct {
	Envs map[string]EnvConfig `yaml:"envs,omitempty" json:"envs,omitempty"`
	// LegacyDefaultEnv is the default_env of unibox before 0.10, which
	// said what the context says; read into the context and dropped.
	LegacyDefaultEnv string `yaml:"default_env,omitempty" json:"-"`
	// Context is the sandbox and env a command works on when it is not
	// told, set by unibox context use.
	Context Context `yaml:"context,omitempty" json:"context,omitempty"`
	// StopIdleSandbox stops a sandbox when its last session ends; unset
	// means yes.
	StopIdleSandbox *bool `yaml:"stop_idle,omitempty" json:"stop_idle,omitempty"`
	// SSHAgentOn says the user lets sandboxes use their SSH agent: git
	// over SSH needs no token then, but the agent signs with every key the
	// user has. Unset, sbx's forwarding is refused.
	SSHAgentOn *bool `yaml:"ssh_agent,omitempty" json:"ssh_agent,omitempty"`
	// EditorSSHOn says editors and desktop apps may reach sandboxes over
	// sbx's SSH endpoint, as ssh <sandbox>.sbx; sbx is set to match.
	EditorSSHOn *bool `yaml:"ssh_sandbox,omitempty" json:"ssh_sandbox,omitempty"`
	// LegacyEditorSSH is ssh_sandbox's name before 0.7, read and dropped
	// at the next write.
	LegacyEditorSSH *bool `yaml:"editor_ssh,omitempty" json:"-"`
	// RememberHostCommands, ClaudeRemoteControl, ClipboardImagePaste and
	// ClipboardTextCopy are sbx's settings as the person said them here; unibox sets sbx to
	// match before it makes or starts a sandbox. Unsaid, sbx's own stands.
	RememberHostCommands *bool `yaml:"remember_host_commands,omitempty" json:"remember_host_commands,omitempty"`
	ClaudeRemoteControl  *bool `yaml:"claude_remote_control,omitempty" json:"claude_remote_control,omitempty"`
	ClipboardImagePaste  *bool `yaml:"clipboard_image_paste,omitempty" json:"clipboard_image_paste,omitempty"`
	ClipboardTextCopy    *bool `yaml:"clipboard_text_copy,omitempty" json:"clipboard_text_copy,omitempty"`
	// UpdateCheck says whether unibox asks, at most daily, whether a newer
	// unibox or sbx is out and the env repositories have new commits;
	// unsaid, it does.
	UpdateCheck *bool `yaml:"update_check,omitempty" json:"update_check,omitempty"`
	// DoAgent, DoModel and DoEffort are the agent unibox do plans with
	// where the sandbox has it, its model and its reasoning effort, unless
	// told: a light model and a low effort plan quickly. Unsaid, the
	// team's, else the sandbox's agent and its own defaults.
	DoAgent  string `yaml:"do_agent,omitempty" json:"do_agent,omitempty"`
	DoModel  string `yaml:"do_model,omitempty" json:"do_model,omitempty"`
	DoEffort string `yaml:"do_effort,omitempty" json:"do_effort,omitempty"`
	// Ports are the person's for every env: their own, or another mapping
	// or switch of a port the teams name, under each env's own.
	Ports map[string]Port `yaml:"ports,omitempty" json:"ports,omitempty"`
	// Repos are the person's repositories for every env, under each env's
	// own and over the teams'.
	Repos map[string]IndexedRepo `yaml:"repos,omitempty" json:"repos,omitempty"`
	// Instructions are the person's for every task's agents, after the
	// team's and before each env's own.
	Instructions string `yaml:"instructions,omitempty" json:"instructions,omitempty"`
	// Skills are the person's agent skills for every env's sandboxes, or
	// their switches of the teams', under each env's own.
	Skills map[string]Skill `yaml:"skills,omitempty" json:"skills,omitempty"`
	// Network are the person's network rules for every sandbox, under
	// each env's and each sandbox's own.
	Network []HostRule `yaml:"network,omitempty" json:"network,omitempty"`
	// SkillSources are the person's repositories of skills, offered to
	// every env as a team's are to its env.
	SkillSources map[string]SkillSource `yaml:"skill_sources,omitempty" json:"skill_sources,omitempty"`
	// EnvRepos are the person's for every env of one env repository, by
	// its EnvRepoKey: a person working with several teams says there what
	// makes sense only for one team's envs.
	EnvRepos map[string]EnvRepoConfig `yaml:"env_repos,omitempty" json:"env_repos,omitempty"`
	// Sandboxes are what the person keeps for one sandbox, by its name.
	Sandboxes map[string]SandboxConfig `yaml:"sandboxes,omitempty" json:"sandboxes,omitempty"`
	// Secrets are the person's global tokens, for every env's sandboxes
	// under each env's and sandbox's own: kept in the keychain, or read by
	// a command of theirs, so unibox can give them to sbx again whenever
	// it lacks them, as a reinstalled sbx does.
	Secrets map[string]EnvSecret `yaml:"secrets,omitempty" json:"secrets,omitempty"`

	// What unibox 1 kept here is read so an old file still loads, and
	// dropped when the file is next written.
	Environments   string                   `yaml:"environments,omitempty" json:"-"`
	DefaultRuntime string                   `yaml:"default_runtime,omitempty" json:"-"`
	Runtimes       map[string]legacyRuntime `yaml:"runtimes,omitempty" json:"-"`

	// paths are where the configuration was read from, where the clones
	// of the skills it names are.
	paths Paths
}

// EnvRepoConfig is what the person says for every env of one env
// repository, over what they say for every env and under each env's own.
type EnvRepoConfig struct {
	Ports        map[string]Port        `yaml:"ports,omitempty" json:"ports,omitempty"`
	Repos        map[string]IndexedRepo `yaml:"repos,omitempty" json:"repos,omitempty"`
	Instructions string                 `yaml:"instructions,omitempty" json:"instructions,omitempty"`
	Skills       map[string]Skill       `yaml:"skills,omitempty" json:"skills,omitempty"`
	SkillSources map[string]SkillSource `yaml:"skill_sources,omitempty" json:"skill_sources,omitempty"`
}

func (e EnvRepoConfig) empty() bool {
	return len(e.Ports) == 0 && len(e.Repos) == 0 && e.Instructions == "" && len(e.Skills) == 0 && len(e.SkillSources) == 0
}

// Scope is where in config.yaml a person's say is written: with Env ""
// for every env, else for that env, or with EnvRepo for every env of the
// repository the env's files are in.
type Scope struct {
	Env     string
	EnvRepo bool
}

// EnvRepoOf is the key of env_repos for an env's repository; an env whose
// files are in no repository has none.
func (c Config) EnvRepoOf(env string) (string, error) {
	ec, ok := c.Envs[env]
	if !ok {
		return "", Fail(4, "env_not_found", "there is no env %s; unibox env ls lists them", env)
	}
	key := EnvRepoKey(ec)
	if key == "" {
		return "", fmt.Errorf("env %s has its files in no repository, so there is no env repo to say it for; say it for env %s alone, or for every env", env, env)
	}
	return key, nil
}

// validateEnvRepos checks env_repos as the keys for every env are checked:
// a repository to key them by, ports that parse and repositories' names.
func validateEnvRepos(repos map[string]EnvRepoConfig) error {
	for _, key := range sortedKeys(repos) {
		if strings.TrimSpace(key) == "" {
			return fmt.Errorf("env_repos: an entry names no repository; key it by the repository's host and path, such as github.com/team/envs")
		}
		if err := validatePorts(repos[key].Ports); err != nil {
			return fmt.Errorf("env_repos.%s.ports: %w", key, err)
		}
		for name := range repos[key].Repos {
			if err := ValidName(name); err != nil {
				return fmt.Errorf("env_repos.%s.repos: repository %q: %w", key, name, err)
			}
		}
	}
	return nil
}

type Context struct {
	Sandbox string `yaml:"sandbox,omitempty" json:"sandbox,omitempty"`
	Env     string `yaml:"env,omitempty" json:"env,omitempty"`
	// Profile is unibox 1's, read and dropped.
	Profile string `yaml:"profile,omitempty" json:"-"`
}

// Paths are where unibox keeps its files: configuration and state, a
// cache, and data - the repositories it clones.
type Paths struct{ Config, Cache, Data string }

func DefaultPaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(home, ".config")
	}
	cache := os.Getenv("XDG_CACHE_HOME")
	if cache == "" {
		cache = filepath.Join(home, ".cache")
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	return Paths{filepath.Join(config, "unibox"), filepath.Join(cache, "unibox"), filepath.Join(data, "unibox")}, nil
}

func ExpandPath(path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, strings.TrimPrefix(path, "~/"))
		if strings.HasSuffix(path, "/~") {
			path = home
		}
	}
	return filepath.Abs(path)
}

func DecodeYAML(data []byte, v any) error {
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(v); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		if err != nil {
			return err
		}
		return fmt.Errorf("multiple yaml documents are not supported; use one document")
	}
	return nil
}

func (p Paths) LoadConfig() (Config, error) {
	c, err := p.loadConfig()
	c.paths = p
	return c, err
}

func (p Paths) loadConfig() (Config, error) {
	c := Config{}
	b, err := os.ReadFile(filepath.Join(p.Config, "config.yaml"))
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err = DecodeYAML(b, &c); err != nil {
		return c, fmt.Errorf("invalid unibox configuration: %w", err)
	}
	if err = validatePorts(c.Ports); err != nil {
		return c, fmt.Errorf("invalid unibox configuration: ports: %w", err)
	}
	if err = validateEnvRepos(c.EnvRepos); err != nil {
		return c, fmt.Errorf("invalid unibox configuration: %w", err)
	}
	for name, s := range c.Sandboxes {
		for _, r := range s.Network {
			if err = r.Validate(); err != nil {
				return c, fmt.Errorf("invalid unibox configuration: sandboxes.%s.network: %w", name, err)
			}
		}
	}
	for _, r := range c.Network {
		if err = r.Validate(); err != nil {
			return c, fmt.Errorf("invalid unibox configuration: network: %w", err)
		}
	}
	for name, e := range c.Envs {
		for _, r := range e.Network {
			if err = r.Validate(); err != nil {
				return c, fmt.Errorf("invalid unibox configuration: envs.%s.network: %w", name, err)
			}
		}
	}
	if c.EditorSSHOn == nil {
		c.EditorSSHOn = c.LegacyEditorSSH
	}
	c.LegacyEditorSSH = nil
	if c.Context.Sandbox == "" && c.Context.Env == "" {
		c.Context.Env = c.LegacyDefaultEnv
	}
	c.LegacyDefaultEnv = ""
	if r, ok := c.Runtimes["sbx"]; ok {
		if c.StopIdleSandbox == nil {
			c.StopIdleSandbox = r.StopIdle
		}
		if c.SSHAgentOn == nil {
			c.SSHAgentOn = r.SSHAgent
		}
	}
	c.Environments, c.DefaultRuntime, c.Runtimes, c.Context.Profile = "", "", nil, ""
	return c, nil
}

func AtomicWrite(path string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".unibox-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, path)
}

func (p Paths) SaveConfig(c Config) error {
	if err := validateEnvRepos(c.EnvRepos); err != nil {
		return fmt.Errorf("cannot write config.yaml: %w", err)
	}
	b, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return AtomicWrite(filepath.Join(p.Config, "config.yaml"), b, 0o600)
}

// StateVersion is the format of state.json; unibox 1 wrote version 1,
// whose sandboxes were made from profiles and are no longer unibox's.
const StateVersion = 2

type State struct {
	Version   int                    `json:"version"`
	Sandboxes map[string]api.Sandbox `json:"sandboxes"`
	// Mounted are the host directories unibox has mounted into a sandbox,
	// each told once what that lets the agent do.
	Mounted []string `json:"mounted,omitempty"`
	// Recent are the repositories tasks have held, the newest first.
	Recent []RecentRepo `json:"recent,omitempty"`
	// SSHClientFor is the sbx, as its Binary says, that last wrote the
	// host entry of ssh <sandbox>.sbx.
	SSHClientFor string `json:"ssh_client_for,omitempty"`
	// Ensured is when each sandbox was last brought to its env, and to
	// what: tasks prepared moments after need not check it again.
	Ensured map[string]Ensured `json:"ensured,omitempty"`
	// GlobalSecrets are the global tokens of the person's own unibox had
	// sbx keep as its global secrets, each by the command sbx was given.
	GlobalSecrets map[string]string `json:"global_secrets,omitempty"`
}

// Ensured is a sandbox brought to its env at At, by the env's fingerprint.
type Ensured struct {
	Fingerprint string    `json:"fingerprint"`
	At          time.Time `json:"at"`
}

func freshState() State {
	return State{Version: StateVersion, Sandboxes: map[string]api.Sandbox{}}
}

func (p Paths) statePath() string { return filepath.Join(p.Config, "state.json") }

// retireState puts aside a state of unibox 1, whose sandboxes the new
// format cannot describe, and says which sandboxes it leaves to the user.
func (p Paths) retireState(log io.Writer) error {
	b, err := os.ReadFile(p.statePath())
	if err != nil {
		return nil
	}
	var old struct {
		Version   int `json:"version"`
		Sandboxes map[string]struct {
			RuntimeName string `json:"runtime_name"`
		} `json:"sandboxes"`
	}
	if json.Unmarshal(b, &old) != nil || old.Version != 1 {
		return nil
	}
	l, err := LockFile(filepath.Join(p.Config, "state.lock"), false, true)
	if err != nil {
		return err
	}
	defer l.Close()
	kept := filepath.Join(p.Config, "state.v1.json")
	if err := os.Rename(p.statePath(), kept); err != nil {
		return err
	}
	names := []string{}
	for _, b := range old.Sandboxes {
		names = append(names, b.RuntimeName)
	}
	sort.Strings(names)
	if len(names) > 0 {
		fmt.Fprintf(log, "unibox 2 no longer manages the sandboxes of unibox 1 (%s); remove them with sbx rm when their work is safe. The old state is kept in %s\n", strings.Join(names, ", "), kept)
	}
	return nil
}

func (p Paths) State(fn func(*State) error) error {
	l, err := LockFile(filepath.Join(p.Config, "state.lock"), false, true)
	if err != nil {
		return err
	}
	defer l.Close()
	s := freshState()
	path := p.statePath()
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("cannot read unibox state; preserve %s and repair it: %w", path, err)
	}
	if s.Sandboxes == nil {
		s.Sandboxes = map[string]api.Sandbox{}
	}
	if s.Version != StateVersion {
		return fmt.Errorf("unsupported unibox state version %d; upgrade unibox", s.Version)
	}
	if err = fn(&s); err != nil {
		return err
	}
	b, err = json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWrite(path, append(b, '\n'), 0o600)
}

func (p Paths) ReadState() (State, error) {
	var out State
	err := p.State(func(s *State) error { out = *s; return nil })
	return out, err
}

// SSHAgent says whether the user lets sandboxes use their SSH agent, and
// whether they said so at all.
func (c Config) SSHAgent() (on, said bool) {
	if c.SSHAgentOn == nil {
		return false, false
	}
	return *c.SSHAgentOn, true
}

// EditorSSH says whether editors may reach sandboxes over SSH, and whether
// the user said so at all.
func (c Config) EditorSSH() (on, said bool) {
	if c.EditorSSHOn == nil {
		return false, false
	}
	return *c.EditorSSHOn, true
}

func (c Config) StopIdle() bool { return c.StopIdleSandbox == nil || *c.StopIdleSandbox }

// StopIdleFor says whether a sandbox of env is stopped when its last
// session ends, and where that is said: the env's own, every env's
// (global), or unibox's default.
func (c Config) StopIdleFor(env string) (on bool, from string) {
	if own := c.Envs[env].StopIdle; own != nil {
		return *own, "env"
	}
	if c.StopIdleSandbox != nil {
		return *c.StopIdleSandbox, "global"
	}
	return true, "default"
}

type Failure struct {
	Status        int
	Code, Message string
}

func (e *Failure) Error() string { return e.Message }

// DoKeys are the person's settings of how unibox do plans.
var DoKeys = []string{"do_agent", "do_model", "do_effort"}

// DoSetting is the person's say of one of DoKeys for an env, and where it
// is said: the env's own (env), every env's (global), or "" unsaid.
func (c Config) DoSetting(env, key string) (value, from string) {
	pick := func(agent, model, effort string) string {
		return map[string]string{"do_agent": agent, "do_model": model, "do_effort": effort}[key]
	}
	e := c.Envs[env]
	if own := pick(e.DoAgent, e.DoModel, e.DoEffort); own != "" {
		return own, "env"
	}
	if all := pick(c.DoAgent, c.DoModel, c.DoEffort); all != "" {
		return all, "global"
	}
	return "", ""
}

// SetDo keeps one of DoKeys for an env, or every env's for "", checking
// it: "" forgets it, so the wider one stands.
func (c *Config) SetDo(env, key, value string) error {
	switch {
	case value == "":
	case key == "do_agent":
		if err := ValidName(value); err != nil {
			return fmt.Errorf("do_agent: %w", err)
		}
	case key == "do_model":
		if strings.ContainsAny(value, " \t\n") {
			return fmt.Errorf("do_model is the agent's id of a model, which has no spaces, such as claude-haiku-4.5, not %q", value)
		}
	case key == "do_effort":
		if !slices.Contains(Efforts, value) {
			return fmt.Errorf("do_effort is one of %s", strings.Join(Efforts, ", "))
		}
	default:
		return fmt.Errorf("%s is none of %s", key, strings.Join(DoKeys, ", "))
	}
	set := func(agent, model, effort *string) {
		*map[string]*string{"do_agent": agent, "do_model": model, "do_effort": effort}[key] = value
	}
	if env == "" {
		set(&c.DoAgent, &c.DoModel, &c.DoEffort)
		return nil
	}
	e, ok := c.Envs[env]
	if !ok {
		return fmt.Errorf("no env %s; unibox env ls lists them", env)
	}
	set(&e.DoAgent, &e.DoModel, &e.DoEffort)
	c.Envs[env] = e
	return nil
}

// DoModelFor is the person's model for unibox do in an env, as DoSetting.
func (c Config) DoModelFor(env string) (model, from string) { return c.DoSetting(env, "do_model") }
func Fail(status int, code, format string, args ...any) error {
	return &Failure{status, code, fmt.Sprintf(format, args...)}
}

// SBXSettings are the keys of config.yaml that are sbx's settings, with
// sbx's names for them.
var SBXSettings = map[string]string{
	"remember_host_commands": "env.rememberHostCommands",
	"claude_remote_control":  "claude.remoteControl",
	"clipboard_image_paste":  "clipboard.imagePaste",
	"clipboard_text_copy":    "clipboard.textCopy",
}

// SBXSetting is a setting of sbx's as the person said it in config.yaml,
// by unibox's key: nil when unsaid.
func (c *Config) SBXSetting(key string) **bool {
	switch key {
	case "remember_host_commands":
		return &c.RememberHostCommands
	case "claude_remote_control":
		return &c.ClaudeRemoteControl
	case "clipboard_image_paste":
		return &c.ClipboardImagePaste
	case "clipboard_text_copy":
		return &c.ClipboardTextCopy
	}
	return nil
}
