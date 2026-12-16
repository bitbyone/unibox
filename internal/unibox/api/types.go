// Package api is the versioned command-line contract shared with unibox clients.
package api

import "time"

const Version = 2

type Repository struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Branch   string `json:"branch"`
	HostPath string `json:"host_path,omitempty"`
	Author   string `json:"author"`
	// Mounted is HostPath mounted into the sandbox at the repository's
	// place in the task instead of cloned.
	Mounted bool `json:"mounted,omitempty"`
	// Context is a repository the task reads, which its agents are told to
	// leave as it is.
	Context bool `json:"context,omitempty"`
	// Base is the branch a clone's Branch is made from in the sandbox when
	// the forge has none: a branch of the task's alone, which unibox never
	// pushes.
	Base string `json:"base,omitempty"`
	// Ports are those the repository's own .unibox.yaml names, by name,
	// as unibox last read it.
	Ports map[string]RepoPort `json:"ports,omitempty"`
	// Asked is the branch the task was made with, where what was done in
	// it since has the repository on another: the task is still the one
	// its first repositories, as they were asked for, name.
	Asked *string `json:"asked,omitempty"`
}

// RepoPort is a port a project names in its .unibox.yaml: Port as a
// person's port says it, what listens there, and whether it is published
// while a task has the project.
type RepoPort struct {
	Port        string `json:"port"`
	Description string `json:"description,omitempty"`
	Default     bool   `json:"default"`
}

type Task struct {
	ID string `json:"id"`
	// Alias is a name the user gave the task, taken wherever its ID is;
	// its directory keeps the ID.
	Alias        string       `json:"alias,omitempty"`
	Sandbox      string       `json:"sandbox"`
	Directory    string       `json:"directory"`
	Repositories []Repository `json:"repositories"`
	Agent        string       `json:"agent,omitempty"`
	State        string       `json:"state"`
	// Created is when the task was made; a task made before unibox kept
	// it has none.
	Created time.Time `json:"created,omitzero"`
	// Used is when a session of the task last started or ended; a task
	// not used since unibox kept it has none.
	Used time.Time `json:"used,omitzero"`
	// Locked keeps the task from being removed - by task rm, forced or
	// not, by --rm, or with its sandbox - until it is unlocked.
	Locked bool `json:"locked,omitempty"`
}

type Run struct {
	ID      string    `json:"id"`
	Sandbox string    `json:"sandbox"`
	Task    string    `json:"task,omitempty"`
	Agent   string    `json:"agent,omitempty"`
	PID     int       `json:"pid"`
	Pane    string    `json:"pane,omitempty"`
	Socket  string    `json:"socket,omitempty"`
	Since   time.Time `json:"since"`
}

type Sandbox struct {
	// Name is the sandbox's name in sbx as well.
	Name string `json:"name"`
	// ID is sbx's for it, so a sandbox replaced outside unibox is told.
	ID string `json:"id,omitempty"`
	// Env is the env the sandbox was created from, Files its sbxenv files
	// and Fingerprint what they, their local kits and the person's args
	// were then, so a change can be told.
	Env         string   `json:"env"`
	Files       []string `json:"files"`
	Fingerprint string   `json:"fingerprint,omitempty"`
	// Agent is the agent the env's workload kit runs, and AgentCommand
	// how the kit starts it: its entrypoint and default arguments.
	Agent        string   `json:"agent,omitempty"`
	AgentCommand []string `json:"agent_command,omitempty"`
	// Agents is every agent a workload kit of the env runs, with how; a
	// task may run any of them, or another its sandbox has.
	Agents map[string][]string `json:"agents,omitempty"`
	// Adopted says unibox took over a sandbox it did not create, which it
	// then removes only when forced.
	Adopted bool   `json:"adopted,omitempty"`
	State   string `json:"state"`
	// KeepRunning says the sandbox was started to run until stopped:
	// unibox does not stop it when its last session ends.
	KeepRunning bool   `json:"keep_running"`
	Tasks       []Task `json:"tasks"`
	Runs        []Run  `json:"runs"`
	// Ports are what unibox published of the sandbox, by name - an env's
	// port, or a spec switched on for the sandbox alone - and PortSwitches
	// what was switched for it until it next starts; PortMaps the mapping
	// a named port was switched on with in place of its own, as long.
	Ports map[string]string `json:"ports,omitempty"`
	// Secrets are the commands unibox had sbx keep as this sandbox's own
	// tokens, by service, as its env's config.yaml said them.
	Secrets map[string]string `json:"secrets,omitempty"`
	// CustomSecrets are the placeholders of the tokens unibox had sbx keep
	// as this sandbox's custom secrets, by service, as its team declares.
	CustomSecrets map[string]string `json:"custom_secrets,omitempty"`
	PortSwitches  map[string]bool   `json:"port_switches,omitempty"`
	PortMaps      map[string]string `json:"port_maps,omitempty"`
	// Skills are the agent skills unibox last gave the sandbox.
	Skills *SandboxSkills `json:"skills,omitempty"`
	// NetworkRules are the person's network rules unibox last gave the
	// sandbox, as "<decision> <host> <protocol>", so one taken away or
	// moved elsewhere is taken from sbx, and nothing else is.
	NetworkRules []string `json:"network_rules,omitempty"`
}

// SandboxSkills are the agent skills unibox gave a sandbox: Fingerprint
// what they and its agents were, and Dirs the directory each agent reads
// them from there.
type SandboxSkills struct {
	Fingerprint string            `json:"fingerprint"`
	Dirs        map[string]string `json:"dirs,omitempty"`
	// Missing are the agents with no skills directory unibox may write.
	Missing []string `json:"missing,omitempty"`
}

// PublishedPort is a sandbox port published on the host, as the runtime
// lists it.
type PublishedPort struct {
	HostIP      string `json:"host_ip"`
	HostPort    int    `json:"host_port"`
	SandboxPort int    `json:"sandbox_port"`
	Protocol    string `json:"protocol"`
}

// Port is one of a sandbox's ports, as unibox port ls lists it.
// Team is whether the env's team named it, and Description the team's
// word for what listens there.
type Port struct {
	Name        string `json:"name"`
	Port        string `json:"port"`
	Description string `json:"description,omitempty"`
	Team        bool   `json:"team,omitempty"`
	// From is where the port is named: repo, env, yours-all, yours-env-repo,
	// yours, or project - the .unibox.yaml of Project, a repository of a
	// task of the sandbox.
	From    string `json:"from,omitempty"`
	Project string `json:"project,omitempty"`
	Default bool   `json:"default"`
	// DefaultYours says your config.yaml decides Default.
	DefaultYours bool            `json:"default_yours,omitempty"`
	Named        bool            `json:"named"`
	On           bool            `json:"on"`
	Published    []PublishedPort `json:"published"`
}

// NetworkRule is a host a sandbox may or may not reach, as unibox network
// ls lists it. From is yours (kept by unibox), sbx (added outside unibox),
// env (the env's kits) or default (sbx's own); Sandbox is empty for a rule
// every sandbox has. Applied says sbx has a rule of yours, which it cannot
// while the sandbox is not created.
type NetworkRule struct {
	Decision string `json:"decision"`
	Host     string `json:"host"`
	Protocol string `json:"protocol"`
	From     string `json:"from"`
	Sandbox  string `json:"sandbox,omitempty"`
	Applied  bool   `json:"applied"`
	// Scope is where a rule of yours is said: sandbox, env or every.
	Scope string `json:"scope,omitempty"`
}

// BlockedHost is a host the policy refused a sandbox lately: what its env
// leaves out, unless it is to stay out.
type BlockedHost struct {
	Host     string    `json:"host"`
	Reason   string    `json:"reason"`
	Count    int       `json:"count"`
	LastSeen time.Time `json:"last_seen"`
}

type Need struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	Repository string `json:"repository,omitempty"`
	Agent      string `json:"agent,omitempty"`
	Warning    bool   `json:"warning,omitempty"`
}

type Check struct {
	APIVersion   int          `json:"api_version"`
	Ready        bool         `json:"ready"`
	Needs        []Need       `json:"needs"`
	Repositories []Repository `json:"repositories"`
}

type Prepared struct {
	APIVersion int    `json:"api_version"`
	Sandbox    string `json:"sandbox"`
	Task       string `json:"task"`
	Directory  string `json:"directory"`
	State      string `json:"state"`
}

// Instructions are the files a task's agent reads its instructions from
// when a session starts in Directory, in the order it reads them. Read is
// false while the sandbox is not running, when Files holds only what
// unibox writes; Known is false for an agent unibox knows no files of.
type Instructions struct {
	APIVersion int               `json:"api_version"`
	Sandbox    string            `json:"sandbox"`
	Task       string            `json:"task"`
	Agent      string            `json:"agent"`
	Directory  string            `json:"directory"`
	Read       bool              `json:"read"`
	Known      bool              `json:"known"`
	Files      []InstructionFile `json:"files"`
}

// InstructionFile is one of them. Link is where a symbolic link points;
// Unibox says unibox writes the file before each session, and Content is
// then what the next session gets.
type InstructionFile struct {
	Path    string `json:"path"`
	Link    string `json:"link,omitempty"`
	Unibox  bool   `json:"unibox,omitempty"`
	Content string `json:"content"`
}

type Error struct {
	APIVersion int    `json:"api_version"`
	Code       string `json:"code"`
	Message    string `json:"message"`
}

// Name is what the person calls the task: the alias they gave it, else
// its ID. Either finds it, so a message names it as the person knows it.
func (t Task) Name() string {
	if t.Alias != "" {
		return t.Alias
	}
	return t.ID
}
