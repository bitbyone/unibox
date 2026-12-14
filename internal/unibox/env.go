package unibox

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// EnvConfig is an env as the user keeps it in config.yaml: the sbxenv files
// sbx merges in this order, the name its sandbox gets, and the user's own
// ports, which are the machine's and never the team's.
type EnvConfig struct {
	Files []string        `yaml:"files" json:"files"`
	Name  string          `yaml:"name,omitempty" json:"name,omitempty"`
	Ports map[string]Port `yaml:"ports,omitempty" json:"ports,omitempty"`
	// Repos are the person's repositories for this env, over the team's.
	Repos map[string]IndexedRepo `yaml:"repos,omitempty" json:"repos,omitempty"`
	// Instructions are the person's for this env's tasks' agents.
	Instructions string `yaml:"instructions,omitempty" json:"instructions,omitempty"`
	// Skills are the person's agent skills for this env's sandboxes, or
	// their switches of the team's.
	Skills       map[string]Skill       `yaml:"skills,omitempty" json:"skills,omitempty"`
	SkillSources map[string]SkillSource `yaml:"skill_sources,omitempty" json:"skill_sources,omitempty"`
	// Network are the person's network rules for every sandbox of the
	// env, under each sandbox's own.
	Network []HostRule `yaml:"network,omitempty" json:"network,omitempty"`
	// Secrets are tokens this env's sandboxes take apart from every other
	// sandbox's, by service: a command sbx runs on the host for the value,
	// never the value. unibox has sbx keep each for every sandbox of the
	// env, again after a recreate, which takes a sandbox's own away.
	Secrets map[string]EnvSecret `yaml:"secrets,omitempty" json:"secrets,omitempty"`
	// Repo is the git repository the files are in, as init found them.
	Repo string `yaml:"repo,omitempty" json:"repo,omitempty"`
	// Source is the address unibox cloned Repo from; a repository of the
	// user's own has none, and is pulled only while it is clean.
	Source string `yaml:"source,omitempty" json:"source,omitempty"`
	// StopIdle is the person's stop_idle for this env's sandboxes, over
	// the one for every env.
	StopIdle *bool `yaml:"stop_idle,omitempty" json:"stop_idle,omitempty"`
	// DoAgent, DoModel and DoEffort are how unibox do plans in the env's
	// sandbox, over every env's: another env's agent may differ.
	DoAgent  string `yaml:"do_agent,omitempty" json:"do_agent,omitempty"`
	DoModel  string `yaml:"do_model,omitempty" json:"do_model,omitempty"`
	DoEffort string `yaml:"do_effort,omitempty" json:"do_effort,omitempty"`
	// Trying is a branch of the person's own checkout tried in a worktree of
	// unibox's, which Files and Repo name meanwhile; it keeps the checkout's
	// own, given back when the person goes back to it.
	Trying *EnvTry `yaml:"trying,omitempty" json:"trying,omitempty"`
}

// EnvTry is a branch of an env's own checkout being tried: the branch, and
// the checkout's repository and files the env goes back to.
type EnvTry struct {
	Branch string   `yaml:"branch" json:"branch"`
	Repo   string   `yaml:"repo" json:"repo"`
	Files  []string `yaml:"files" json:"files"`
}

// EnvSecret is how an env's own token is read on the host.
type EnvSecret struct {
	Command string `yaml:"command" json:"command"`
	// Keychain is the item of the system's keychain unibox stored the
	// token in, which Command reads and which goes with the token; ""
	// for a command of the person's own.
	Keychain string `yaml:"keychain,omitempty" json:"keychain,omitempty"`
}

// Env is an env with what its files say.
type Env struct {
	Name   string
	Config EnvConfig
	SBX    SBXEnv
	// Ports are the team's and the person's, as a sandbox gets them.
	Ports map[string]Port
	// Resources are the team's, which the person's in vars.toml win over.
	Resources Resources
	// Repos are the repositories a task of the env may be given by name,
	// the team's and the person's.
	Repos map[string]IndexedRepo
	// Skills are the agent skills the env's sandboxes get or are offered,
	// the team's and the person's, and SkillSources the team's
	// repositories of skills.
	Skills       map[string]EnvSkill
	SkillSources map[string]SkillSource
	// Instructions are what the env's tasks' agents are told, the team's
	// files' first, then the person's from the widest scope to the env.
	Instructions []string
	// AuthorRequired is the team's asking each person for a commit author
	// of their own, without which no task of the env starts.
	AuthorRequired bool
	// Settings are the team's defaults for the person's settings of the
	// whole machine, a later file's over an earlier one's.
	Settings map[string]bool
	// Do is the team's way unibox do plans, a later file's over an
	// earlier one's, model by model.
	Do TeamDo
}

// TeamDo is the agent unibox do plans with in an env's sandbox, and how
// each agent plans: its model, as it names them, and its reasoning effort.
type TeamDo struct {
	Agent  string             `yaml:"agent" json:"agent,omitempty"`
	Agents map[string]DoAgent `yaml:"agents" json:"agents,omitempty"`
}

// DoAgent is how an agent plans for unibox do.
type DoAgent struct {
	Model  string `yaml:"model" json:"model,omitempty"`
	Effort string `yaml:"effort" json:"effort,omitempty"`
}

// Efforts are the reasoning efforts an agent may be asked to plan with;
// which an agent takes depends on it and its model.
var Efforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// SandboxName is the name of the env's sandbox: the user's, else the
// file's, else the env's own.
func (e Env) SandboxName() string {
	if e.Config.Name != "" {
		return e.Config.Name
	}
	return e.SBX.SandboxName(e.Name)
}

// LoadEnv reads an env of the configuration and its files.
func (c Config) LoadEnv(name string) (Env, error) {
	ec, ok := c.Envs[name]
	if !ok {
		known := sortedKeys(c.Envs)
		if len(known) == 0 {
			return Env{}, Fail(4, "env_not_found", "there is no env %s; add one with unibox env add %s <file.sbxenv.yaml>", name, name)
		}
		return Env{}, Fail(4, "env_not_found", "there is no env %s; the envs are %v, unibox env add adds one", name, known)
	}
	for service, s := range ec.Secrets {
		if !ValidSecretName(service) || strings.TrimSpace(s.Command) == "" {
			return Env{}, fmt.Errorf("env %s: secrets: %s needs a service name sbx takes and a command that prints the token; fix it in config.yaml", name, service)
		}
	}
	sbx, err := ReadSBXEnv(ec.Files)
	if err != nil {
		return Env{}, fmt.Errorf("env %s: %w", name, err)
	}
	ports, err := envPorts(ec, c)
	if err != nil {
		return Env{}, fmt.Errorf("env %s: %w", name, err)
	}
	resources, err := ReadTeamResources(ec.Files)
	if err != nil {
		return Env{}, fmt.Errorf("env %s: %w", name, err)
	}
	repos, err := envRepos(ec, c)
	if err != nil {
		return Env{}, fmt.Errorf("env %s: %w", name, err)
	}
	skills, skillSources, err := c.envSkills(ec)
	if err != nil {
		return Env{}, fmt.Errorf("env %s: %w", name, err)
	}
	instructions := []string{}
	authorRequired := false
	settings := map[string]bool{}
	do := TeamDo{Agents: map[string]DoAgent{}}
	if err := readTeamFiles(ec.Files, func(file, _ string, doc teamDoc) error {
		instructions = append(instructions, doc.Instructions)
		if doc.Do.Agent != "" {
			if err := ValidName(doc.Do.Agent); err != nil {
				return fmt.Errorf("%s: do_orchestrator.agent: %w", file, err)
			}
			do.Agent = doc.Do.Agent
		}
		for agent, a := range doc.Do.Agents {
			if err := ValidName(agent); err != nil {
				return fmt.Errorf("%s: do_orchestrator.agents: %w", file, err)
			}
			if strings.ContainsAny(a.Model, " \t\n") {
				return fmt.Errorf("%s: do_orchestrator.agents.%s.model: %q is no agent's model", file, agent, a.Model)
			}
			if a.Effort != "" && !slices.Contains(Efforts, a.Effort) {
				return fmt.Errorf("%s: do_orchestrator.agents.%s.effort is one of %s, not %q", file, agent, strings.Join(Efforts, ", "), a.Effort)
			}
			was := do.Agents[agent]
			do.Agents[agent] = DoAgent{Model: cmp.Or(a.Model, was.Model), Effort: cmp.Or(a.Effort, was.Effort)}
		}
		if err := checkTeamSettings(file, doc.Settings); err != nil {
			return err
		}
		for k, v := range doc.Settings {
			settings[k] = v
		}
		switch doc.Author {
		case "":
		case "required", "optional":
			authorRequired = doc.Author == "required"
		default:
			return fmt.Errorf("%s: author is required or optional, not %q", file, doc.Author)
		}
		return nil
	}); err != nil {
		return Env{}, fmt.Errorf("env %s: %w", name, err)
	}
	for _, layer := range c.yourLayers(ec) {
		instructions = append(instructions, layer.Instructions)
	}
	instructions = slices.DeleteFunc(instructions, func(s string) bool { return strings.TrimSpace(s) == "" })
	return Env{Name: name, Config: ec, SBX: sbx, Ports: ports, Resources: resources, Repos: repos, Skills: skills, SkillSources: skillSources, Instructions: instructions, AuthorRequired: authorRequired, Settings: settings, Do: do}, nil
}

// ValidEnvConfig checks what an env says before it is kept: a name, files
// that read and ports that parse under what the person says for more envs
// than this one in c.
func ValidEnvConfig(name string, ec EnvConfig, c Config) error {
	if err := ValidName(name); err != nil {
		return err
	}
	if ec.Name != "" {
		if err := ValidName(ec.Name); err != nil {
			return fmt.Errorf("sandbox name: %w", err)
		}
	}
	if len(ec.Files) == 0 {
		return fmt.Errorf("env %s needs at least one sbxenv file", name)
	}
	if slices.Contains(ec.Files, "") {
		return fmt.Errorf("env %s names an empty file", name)
	}
	if _, err := ReadSBXEnv(ec.Files); err != nil {
		return err
	}
	_, err := envPorts(ec, c)
	return err
}
