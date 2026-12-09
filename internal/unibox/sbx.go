package unibox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tobola/unibox/internal/unibox/api"
)

// SBX runs the sbx command line, the one runtime unibox works with.
type SBX struct {
	// SSHAgent is the user's leave for sandboxes to use their SSH agent,
	// which sbx forwards when its setting says so.
	SSHAgent bool

	// portVerbs is whether this sbx has sbx port VERB (0.54), read from its
	// version the first time a port is listed or switched.
	portVerbs     bool
	portVerbsOnce sync.Once

	// settings are sbx's settings by key, as one sbx settings ls read them
	// - a fifth of a second, where each sbx settings get takes half of one
	// - until unibox changes one; nil until read.
	settingsMu sync.Mutex
	settings   map[string]json.RawMessage

	listMu sync.Mutex
	list   []byte
	listAt time.Time
}

// listedSetting is a setting's value as sbx settings ls listed it, read
// once; ok is false for one it does not list, which settings get reads.
func (r *SBX) listedSetting(ctx context.Context, key string) (json.RawMessage, bool) {
	r.settingsMu.Lock()
	defer r.settingsMu.Unlock()
	if r.settings == nil {
		b, err := commandOutput(hostCommand(ctx, "sbx", "settings", "ls", "--json"))
		if err != nil {
			return nil, false
		}
		list, err := sbxList[struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		}](b, "settings")
		if err != nil {
			return nil, false
		}
		r.settings = map[string]json.RawMessage{}
		for _, s := range list {
			r.settings[s.Key] = s.Value
		}
	}
	v, ok := r.settings[key]
	return v, ok && len(v) > 0
}

// listed is what sbx ls --json says, read once while nothing unibox does
// changes it, and at most listFresh ago: a task's start asks it thrice.
func (r *SBX) listed(ctx context.Context) ([]byte, error) {
	r.listMu.Lock()
	defer r.listMu.Unlock()
	if r.list != nil && time.Since(r.listAt) < listFresh {
		return r.list, nil
	}
	b, err := commandOutput(hostCommand(ctx, "sbx", "ls", "--json"))
	if err != nil {
		return b, err
	}
	r.list, r.listAt = b, time.Now()
	return b, nil
}

// listFresh is how long what sbx ls said stands, besides what unibox
// itself changes, which forgets it.
const listFresh = 3 * time.Second

// dropList forgets what sbx ls said, as unibox has changed a sandbox.
func (r *SBX) dropList() {
	r.listMu.Lock()
	r.list = nil
	r.listMu.Unlock()
}

// dropSettings forgets the settings read, as unibox has changed one.
func (r *SBX) dropSettings() {
	r.settingsMu.Lock()
	r.settings = nil
	r.settingsMu.Unlock()
}

// SSHForwarding says whether sbx forwards the host's SSH agent now.
func (r *SBX) SSHForwarding(ctx context.Context) (bool, error) {
	if v, ok := r.listedSetting(ctx, "ssh.agentForwardingEnabled"); ok {
		var on bool
		if json.Unmarshal(v, &on) == nil {
			return on, nil
		}
	}
	return sbxForwarding(ctx)
}

// SetSetting overrides one of sbx's settings, or with value "" takes the
// override away, back to sbx's default.
func (r *SBX) SetSetting(ctx context.Context, key, value string) error {
	defer r.dropSettings()
	args := []string{"settings", "set", key, value}
	if value == "" {
		args = []string{"settings", "unset", key}
	}
	if err := runQuiet(hostCommand(ctx, "sbx", args...)); err != nil {
		return fmt.Errorf("sbx did not change %s: %w", key, err)
	}
	return nil
}

// SetSSHForwarding turns sbx's forwarding of the host's SSH agent on or
// off, and restarts its daemon, which a change takes effect with; running
// sandboxes keep the connections they have until they restart.
func (r *SBX) SetSSHForwarding(ctx context.Context, on bool) error {
	defer r.dropSettings()
	if err := runQuiet(hostCommand(ctx, "sbx", "settings", "set", "ssh.agentForwardingEnabled", strconv.FormatBool(on))); err != nil {
		return fmt.Errorf("sbx did not change ssh.agentForwardingEnabled: %w", err)
	}
	if err := runQuiet(hostCommand(ctx, "sbx", "daemon", "restart")); err != nil {
		return fmt.Errorf("sbx changed ssh.agentForwardingEnabled, but its daemon did not restart; run sbx daemon restart: %w", err)
	}
	return nil
}

// EditorSSH reads sbx's feature.ssh, a flag whose value is {enabled}, or
// a bare true or false where it is set as one.
func (r *SBX) EditorSSH(ctx context.Context) (bool, error) {
	b, err := commandOutput(hostCommand(ctx, "sbx", "settings", "get", "feature.ssh", "--json"))
	if err != nil {
		return false, err
	}
	var setting struct {
		Value json.RawMessage `json:"value"`
	}
	if i := bytes.IndexByte(b, '{'); i >= 0 {
		b = b[i:]
	}
	if err := json.Unmarshal(b, &setting); err != nil {
		return false, fmt.Errorf("cannot read sbx settings get feature.ssh --json; update sbx or retry: %w", err)
	}
	var on bool
	if json.Unmarshal(setting.Value, &on) == nil {
		return on, nil
	}
	var flag struct{ Enabled bool }
	if err := json.Unmarshal(setting.Value, &flag); err != nil {
		return false, fmt.Errorf("cannot read sbx's feature.ssh, which is %s; update sbx or retry", setting.Value)
	}
	return flag.Enabled, nil
}

// SetEditorSSH turns sbx's SSH endpoint on or off. sbx serves it only from
// a daemon started with the flag on, so the daemon restarts either way;
// sbx setup ssh then adds its host entry to the SSH client's
// configuration, which sbx setup ssh remove takes out first when it goes
// off.
func (r *SBX) SetEditorSSH(ctx context.Context, on bool) error {
	defer r.dropSettings()
	if !on {
		if err := runQuiet(hostCommand(ctx, "sbx", "setup", "ssh", "remove")); err != nil {
			return fmt.Errorf("sbx did not take its host entry out of your SSH client's configuration: %w", err)
		}
	}
	if err := runQuiet(hostCommand(ctx, "sbx", "settings", "set", "feature.ssh", strconv.FormatBool(on))); err != nil {
		return fmt.Errorf("sbx did not change feature.ssh: %w", err)
	}
	if err := runQuiet(hostCommand(ctx, "sbx", "daemon", "restart")); err != nil {
		return fmt.Errorf("sbx changed feature.ssh, but its daemon did not restart; unibox config set ssh_sandbox %t tries again: %w", on, err)
	}
	if on {
		return r.SetupSSHClient(ctx)
	}
	return nil
}

// SetupSSHClient has sbx write its host entry into the SSH client's
// configuration, as ssh <sandbox>.sbx needs; sbx setup ssh is idempotent.
func (r *SBX) SetupSSHClient(ctx context.Context) error {
	if err := runQuiet(hostCommand(ctx, "sbx", "setup", "ssh")); err != nil {
		return fmt.Errorf("sbx did not add its host entry to your SSH client's configuration; unibox config set ssh_sandbox true tries again: %w", err)
	}
	return nil
}

// sbxForwarding reads whether sbx forwards the host's SSH agent. It takes
// the JSON from its first brace, past any line sbx says before it, and asks
// once more if the answer does not read - a daemon starting can answer
// oddly once - naming what sbx answered if it still does not.
func sbxForwarding(ctx context.Context) (bool, error) {
	var answer []byte
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Second)
		}
		b, err := commandOutput(hostCommand(ctx, "sbx", "settings", "get", "ssh.agentForwardingEnabled", "--json"))
		if err != nil {
			return false, err
		}
		answer = b
		var setting struct {
			Value *bool `json:"value"`
		}
		if i := bytes.IndexByte(b, '{'); i >= 0 && json.Unmarshal(b[i:], &setting) == nil && setting.Value != nil {
			return *setting.Value, nil
		}
	}
	said := strings.TrimSpace(string(answer))
	if len(said) > 300 {
		said = said[:300] + "..."
	}
	return false, fmt.Errorf("cannot determine sbx SSH forwarding from sbx settings get ssh.agentForwardingEnabled --json, which answered %q; update sbx or retry", said)
}

func (r *SBX) AllowSSHAgent(on bool) { r.SSHAgent = on }

func (r *SBX) Binary() string {
	path, _ := exec.LookPath("sbx")
	return BinaryStamp(path)
}

func (r *SBX) Present() bool {
	_, err := exec.LookPath("sbx")
	return err == nil
}

func (r *SBX) Available(ctx context.Context) error {
	if _, err := exec.LookPath("sbx"); err != nil {
		return fmt.Errorf("sbx is not installed; install Docker Sandboxes, then unibox init signs you in")
	}
	if err := RequireVersion(ctx, r); err != nil {
		return err
	}
	forwarding, err := r.SSHForwarding(ctx)
	if err != nil {
		return err
	}
	if forwarding && !r.SSHAgent {
		return Fail(4, "host_access", "sbx forwards your SSH agent, which lets agents sign with every SSH key you have; unibox config set ssh_agent false turns it off, or true allows it")
	}
	_, err = r.List(ctx)
	return err
}
func (r *SBX) List(ctx context.Context) ([]Box, error) {
	b, err := r.listed(ctx)
	if err != nil {
		return nil, err
	}
	sandboxes, err := sbxList[struct{ Name, Status, Memory, ID string }](b, "sandboxes")
	if err != nil {
		return nil, fmt.Errorf("cannot parse sbx sandbox list; update sbx: %w", err)
	}
	boxes := []Box{}
	for _, v := range sandboxes {
		boxes = append(boxes, Box{v.Name, v.Status, v.Memory, v.ID})
	}
	return boxes, nil
}
func (r *SBX) Exec(ctx context.Context, name string, c Command) *exec.Cmd {
	args := []string{"exec"}
	if c.Interactive {
		args = append(args, "-it")
		for _, v := range terminalEnv() {
			args = append(args, "-e", v)
		}
	} else if c.Input != nil {
		args = append(args, "-i")
	}
	if c.Directory != "" {
		args = append(args, "-w", c.Directory)
	}
	if c.User != "" {
		args = append(args, "--user", c.User)
	}
	args = append(args, name)
	args = append(args, c.Args...)
	cmd := hostCommand(ctx, "sbx", args...)
	cmd.Env = append(cmd.Env, c.HostEnv...)
	cmd.Stdin = c.Input
	cmd.Stdout = c.Output
	cmd.Stderr = c.Error
	return cmd
}
func (r *SBX) Stop(ctx context.Context, name string) error {
	defer r.dropList()
	_, err := commandOutput(hostCommand(ctx, "sbx", "stop", name))
	return err
}

// Start runs a sandbox detached (sbx run -d), which sbx keeps running
// after every session ends and until it is stopped; sbx keeps a sandbox
// detached from then on, through stops and starts, until it is made anew.
func (r *SBX) Start(ctx context.Context, name string) error {
	defer r.dropList()
	_, err := commandOutput(hostCommand(ctx, "sbx", "run", "--detach", "--name", name))
	return err
}

// EnvCreate creates a sandbox from sbxenv files with sbx env create, on the
// user's terminal: sbx asks there what it needs to, and runs the files'
// host commands. args is the file of the person's args, or empty.
func (r *SBX) EnvCreate(ctx context.Context, name, args string, files []string, approve bool, in io.Reader, out, errout io.Writer) error {
	defer r.dropList()
	argv := envArgs("create", name, args, files)
	if approve {
		// The person said yes before sbx asked: its plan is applied.
		argv = append(argv, "--force")
	}
	cmd := hostCommand(ctx, "sbx", argv...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, errout
	if err := cmd.Run(); err != nil {
		// sbx exits 130 when the person cancels (0.51), which is no
		// failure to look into: the next create or run goes on with it.
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 130 {
			return Fail(130, "canceled", "creating sandbox %s was canceled; unibox run or unibox sandbox create makes it when you are ready", name)
		}
		return fmt.Errorf("sbx env create did not create sandbox %s; see what it said above, then retry: %w", name, err)
	}
	return nil
}

// EnvRemove removes a sandbox made from sbxenv files, with what sbx made
// for it alone: its sandbox-scoped secrets and the files' host-side work.
func (r *SBX) EnvRemove(ctx context.Context, name, args string, files []string, log io.Writer) error {
	defer r.dropList()
	return runLogged(hostCommand(ctx, "sbx", append(envArgs("rm", name, args, files), "--force")...), log)
}

func envArgs(verb, name, args string, files []string) []string {
	out := []string{"env", verb, "--name", name}
	if args != "" {
		out = append(out, "--env-args-file", args)
	}
	return append(out, files...)
}

// MinSBXVersion is the oldest sbx unibox was checked against: sbxenv
// files, args files, kit args and mounts as unibox uses them.
const MinSBXVersion = "0.51.0"

// RequireVersion refuses an sbx older than MinSBXVersion: an older one
// takes the env's files in a form it does not know, or reads them
// otherwise, and fails late, after the user has answered and waited.
func RequireVersion(ctx context.Context, r Runtime) error {
	version, err := r.Version(ctx)
	if err != nil {
		return fmt.Errorf("cannot tell which sbx is installed: %w", err)
	}
	if !VersionAtLeast(version, MinSBXVersion) {
		return Fail(4, "sbx_outdated", "sbx %s is older than the %s unibox needs; update Docker Sandboxes, then run unibox again", version, MinSBXVersion)
	}
	return nil
}

var semver = regexp.MustCompile(`v?(\d+)\.(\d+)\.(\d+)`)

// Version is the release of sbx, as sbx --version prints it: since 0.51
// without starting the daemon, which sbx version may. An older sbx, which
// unibox refuses, says its release by sbx version.
func (r *SBX) Version(ctx context.Context) (string, error) {
	b, err := commandOutput(hostCommand(ctx, "sbx", "--version"))
	if err != nil || !semver.Match(b) {
		if b, err = commandOutput(hostCommand(ctx, "sbx", "version")); err != nil {
			return "", err
		}
	}
	m := semver.FindStringSubmatch(string(b))
	if m == nil {
		return "", fmt.Errorf("sbx version printed no version unibox can read; update unibox")
	}
	return strings.Join(m[1:], "."), nil
}

// VersionAtLeast compares two releases given as major.minor.patch.
func VersionAtLeast(version, min string) bool {
	a, b := semver.FindStringSubmatch(version), semver.FindStringSubmatch(min)
	if a == nil || b == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x > y
		}
	}
	return true
}

// EnvPlan is sbx env plan: it checks an env's files and args and prints
// what creating or updating the sandbox would do, changing nothing.
func (r *SBX) EnvPlan(ctx context.Context, name, args string, files []string) (string, error) {
	b, err := hostCommand(ctx, "sbx", envArgs("plan", name, args, files)...).CombinedOutput()
	if err != nil {
		return string(b), fmt.Errorf("sbx env plan failed: %w", err)
	}
	return string(b), nil
}

// Setting is the value of one of sbx's settings, as JSON.
func (r *SBX) Setting(ctx context.Context, key string) (string, error) {
	if v, ok := r.listedSetting(ctx, key); ok {
		return string(v), nil
	}
	b, err := commandOutput(hostCommand(ctx, "sbx", "settings", "get", key, "--json"))
	if err != nil {
		return "", err
	}
	var setting struct {
		Value json.RawMessage `json:"value"`
	}
	if i := bytes.IndexByte(b, '{'); i < 0 || json.Unmarshal(b[i:], &setting) != nil {
		return "", fmt.Errorf("sbx settings get %s answered in a form unibox does not know; update unibox", key)
	}
	return string(setting.Value), nil
}

// Kit is what sbx kit inspect says of a kit that unibox reads.
type Kit struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Sandbox struct {
		Entrypoint []string `json:"entrypoint"`
		Command    struct {
			Default []string `json:"default"`
		} `json:"command"`
	} `json:"sandbox"`
	Credentials []KitCredential `json:"credentials"`
}

// KitCredential is a service a kit takes a token for, which the person
// stores with sbx secret set.
type KitCredential struct {
	Service     string `json:"service"`
	Description string `json:"description"`
	Optional    bool   `json:"optional"`
	// APIKey says the hosts the proxy puts the token into requests for.
	APIKey struct {
		Inject []struct {
			Domain string `json:"domain"`
		} `json:"inject"`
	} `json:"apiKey"`
}

// Domains are the hosts the kit has the token sent to.
func (c KitCredential) Domains() []string {
	out := []string{}
	for _, in := range c.APIKey.Inject {
		if in.Domain != "" && !slices.Contains(out, in.Domain) {
			out = append(out, in.Domain)
		}
	}
	return out
}

// KitInspect reads a kit as sbx resolves it: a registry reference or a
// local directory, with the parent it extends merged in (--resolved, sbx
// 0.51), so a token the parent asks for is needed too. sbx says what it
// cached before the JSON.
func (r *SBX) KitInspect(ctx context.Context, ref string, args map[string]string) (Kit, error) {
	var k Kit
	argv := []string{"kit", "inspect", "--json", "--resolved"}
	for _, name := range sortedKeys(args) {
		argv = append(argv, "--kit-arg", name+"="+args[name])
	}
	b, err := commandOutput(hostCommand(ctx, "sbx", append(argv, ref)...))
	if err != nil {
		return k, fmt.Errorf("cannot read kit %s: %w", ref, err)
	}
	if i := bytes.IndexByte(b, '{'); i > 0 {
		b = b[i:]
	}
	if err := json.Unmarshal(b, &k); err != nil {
		return k, fmt.Errorf("sbx kit inspect answered for %s in a form unibox does not know; update unibox: %w", ref, err)
	}
	return k, nil
}

// Secret is one of sbx's stored secrets, as sbx secret ls lists it: its
// name and scope, never its value.
type Secret struct {
	Scope string `json:"scope"`
	Type  string `json:"type"`
	Name  string `json:"name"`
	// Env and Placeholder are a custom secret's: the variable a sandbox
	// sees and the placeholder in it, which the proxy replaces.
	Env         string `json:"env,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	// Targets are the hosts a custom secret is put in the requests to,
	// Headers those it is put in, and Source the command sbx reads it with.
	Targets []string `json:"targets,omitempty"`
	Headers []string `json:"headers,omitempty"`
	Source  string   `json:"source,omitempty"`
}

func (r *SBX) Secrets(ctx context.Context) ([]Secret, error) {
	b, err := commandOutput(hostCommand(ctx, "sbx", "secret", "ls", "--json"))
	if err != nil {
		return nil, err
	}
	list, err := sbxList[Secret](b, "secrets")
	if err != nil {
		return nil, fmt.Errorf("cannot parse sbx secret list; update sbx: %w", err)
	}
	// Custom secrets are listed apart, by the variable and placeholder.
	var custom struct {
		Custom []Secret `json:"custom_secrets"`
	}
	if json.Unmarshal(b, &custom) == nil {
		for _, c := range custom.Custom {
			c.Type = "custom"
			list = append(list, c)
		}
	}
	return list, nil
}

func (r *SBX) SecretSetSandbox(ctx context.Context, service, sandbox, command string) error {
	// A sandbox sbx env rm removed and env create made again under its
	// name keeps getting the global token after a set alone, though sbx
	// says it applied the sandbox's own (sbx 0.50.1); a remove before it
	// makes the set take. sbx exits 0 when there is nothing to remove, so
	// a failure is one to tell: past it the set leaves the old token in
	// place while saying it kept the new one.
	if err := r.SecretRemoveSandbox(ctx, service, sandbox); err != nil {
		return fmt.Errorf("sbx could not replace the %s token of sandbox %s, which keeps the one it had: %w", service, sandbox, err)
	}
	if err := runQuiet(hostCommand(ctx, "sbx", "secret", "set", service, "--sandbox", sandbox, "--command", command)); err != nil {
		return keychainOwner(fmt.Errorf("sbx did not keep the %s token of sandbox %s; check the command in config.yaml prints it: %w", service, sandbox, err), sandbox, service)
	}
	return nil
}

func (r *SBX) SecretRemoveSandbox(ctx context.Context, service, sandbox string) error {
	return keychainOwner(runQuiet(hostCommand(ctx, "sbx", "secret", "rm", service, "--sandbox", sandbox, "--force")), sandbox, service)
}

// customArgs are sbx's arguments for a custom secret the team declares.
func customArgs(c CustomSecret) []string {
	args := []string{"secret", "set-custom", "--placeholder", c.Placeholder}
	for _, h := range c.Hosts {
		args = append(args, "--host", h)
	}
	for _, h := range c.Headers {
		args = append(args, "--header", h)
	}
	return args
}

// SecretSetCustomSandbox has sbx keep a custom secret as one sandbox's
// own, read by a command on the host: the proxy puts the token in place of
// the placeholder in the requests to its hosts. A sandbox made after it
// sees no variable of it, so the team's kit names the placeholder itself.
func (r *SBX) SecretSetCustomSandbox(ctx context.Context, service, sandbox string, c CustomSecret, command string) error {
	// Removed first, as a service's token is, for a sandbox made again
	// under its name.
	if err := r.SecretRemoveCustomSandbox(ctx, sandbox, c.Placeholder); err != nil {
		return fmt.Errorf("sbx could not replace the %s token of sandbox %s, which keeps the one it had: %w", service, sandbox, err)
	}
	args := append(customArgs(c), "--sandbox", sandbox, "--command", command)
	if err := runQuiet(hostCommand(ctx, "sbx", args...)); err != nil {
		return fmt.Errorf("sbx did not keep the %s token of sandbox %s; check the command in config.yaml prints it: %w", service, sandbox, err)
	}
	return nil
}

// SecretRemoveCustomSandbox has sbx forget a sandbox's custom secret by its
// placeholder; one it has not is no failure.
func (r *SBX) SecretRemoveCustomSandbox(ctx context.Context, sandbox, placeholder string) error {
	return runQuiet(hostCommand(ctx, "sbx", "secret", "rm", "--placeholder", placeholder, "--sandbox", sandbox, "--force"))
}

// SecretSetCustom has sbx keep a custom secret for every sandbox, asking
// for the token on the person's terminal as SecretSet does, or with a
// command, running that.
func (r *SBX) SecretSetCustom(ctx context.Context, service string, c CustomSecret, command string, in io.Reader, out, errout io.Writer) error {
	args := customArgs(c)
	if command != "" {
		args = append(args, "--command", command)
	}
	cmd := hostCommand(ctx, "sbx", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, errout
	if err := cmd.Run(); err != nil {
		if _, exited := errors.AsType[*exec.ExitError](err); exited {
			return fmt.Errorf("sbx did not store the %s token", service)
		}
		return fmt.Errorf("sbx did not store the %s token: %w", service, err)
	}
	return nil
}

// keychainOwner says what to do when macOS's keychain refuses sbx a change
// of a token it stored (-25244, errSecInvalidOwnerEdit). Seen with sbx
// 0.54.0: tokens an older sbx stored could be read but neither replaced
// nor removed; sbx 0.54.1 removes them itself, and before it only the
// person can, in Keychain Access. scope is the sandbox, or "" for a
// global token.
func keychainOwner(err error, scope, service string) error {
	if err == nil || !strings.Contains(err.Error(), "-25244") {
		return err
	}
	if scope == "" {
		scope = "_"
	}
	return fmt.Errorf("%w\nthe keychain lets only the sbx that stored this token change it: upgrade sbx to 0.54.1 or newer, or remove %q in Keychain Access, then try again", err, "docker/sandbox/credentials/"+scope+"/"+service)
}

// SecretRemove has sbx forget a service's global token, or with a
// placeholder the custom secret of it.
func (r *SBX) SecretRemove(ctx context.Context, service, placeholder string) error {
	args := []string{"secret", "rm", service, "--force"}
	if placeholder != "" {
		args = []string{"secret", "rm", "--placeholder", placeholder, "--force"}
	}
	err := runQuiet(hostCommand(ctx, "sbx", args...))
	if placeholder != "" {
		return err
	}
	return keychainOwner(err, "", service)
}

// SecretSet has sbx ask the person for a service's token on their own
// terminal, which unibox only hands over: the value goes from the
// keyboard, or a pipe, to sbx's store and never through unibox. With a
// command, sbx stores the command instead and runs it on the host when it
// needs the token - a keychain read, say. Either is global: sbx env rm
// deletes a sandbox's own.
func (r *SBX) SecretSet(ctx context.Context, service, command string, in io.Reader, out, errout io.Writer) error {
	args := []string{"secret", "set", service}
	if command != "" {
		args = append(args, "--command", command)
	}
	cmd := hostCommand(ctx, "sbx", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, errout
	if err := cmd.Run(); err != nil {
		// sbx has said on the terminal why, a cancelled entry say; its exit
		// status adds nothing to that.
		if _, exited := errors.AsType[*exec.ExitError](err); exited {
			return fmt.Errorf("sbx did not store the %s token", service)
		}
		return fmt.Errorf("sbx did not store the %s token: %w", service, err)
	}
	return nil
}

// SecretSignIn has sbx sign the person in to a service with their
// subscription, in the browser, and keep the sign-in as the service's
// token; nothing of it passes through unibox.
func (r *SBX) SecretSignIn(ctx context.Context, service string, in io.Reader, out, errout io.Writer) error {
	cmd := hostCommand(ctx, "sbx", "secret", "set", service, "--oauth")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, errout
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("sbx did not sign you in to %s", service)
	}
	return nil
}

func (r *SBX) Remove(ctx context.Context, name string) error {
	defer r.dropList()
	// Confirmation is unibox's: unpushed work and active sessions are
	// checked before any removal, so sbx must not prompt a stdin it lacks.
	_, err := commandOutput(hostCommand(ctx, "sbx", "rm", "--force", name))
	return err
}

// portArgs lists, publishes or unpublishes a sandbox's port in the form
// the installed sbx takes: sbx port VERB SANDBOX [SPEC] since 0.54, which
// keeps sbx ports SANDBOX --VERB SPEC only as deprecated; an sbx whose
// version does not read is given the old form, which every one takes.
func (r *SBX) portArgs(ctx context.Context, verb, sandbox, spec string) []string {
	r.portVerbsOnce.Do(func() {
		version, err := r.Version(ctx)
		r.portVerbs = err == nil && VersionAtLeast(version, "0.54.0")
	})
	switch {
	case verb == "ls" && r.portVerbs:
		return []string{"port", "ls", sandbox, "--json"}
	case verb == "ls":
		return []string{"ports", sandbox, "--json"}
	case r.portVerbs:
		return []string{"port", verb, sandbox, spec}
	}
	return []string{"ports", sandbox, "--" + verb, spec}
}

func (r *SBX) PublishedPorts(ctx context.Context, sandbox string) ([]api.PublishedPort, error) {
	b, err := commandOutput(hostCommand(ctx, "sbx", r.portArgs(ctx, "ls", sandbox, "")...))
	if err != nil {
		return nil, err
	}
	var listed []struct {
		api.PublishedPort
		// Inactive is a mapping sbx keeps for a sandbox's next start,
		// published on no host port now (sbx 0.55).
		Inactive bool `json:"inactive"`
	}
	if err = json.Unmarshal(b, &listed); err != nil {
		return nil, fmt.Errorf("sbx listed the ports in a form unibox does not know; upgrade unibox: %w", err)
	}
	var ports []api.PublishedPort
	for _, p := range listed {
		if !p.Inactive {
			ports = append(ports, p.PublishedPort)
		}
	}
	return ports, nil
}

func (r *SBX) PublishPort(ctx context.Context, sandbox, spec string, log io.Writer) error {
	if err := runQuiet(hostCommand(ctx, "sbx", r.portArgs(ctx, "publish", sandbox, spec)...)); err != nil {
		return fmt.Errorf("sbx did not publish it: %w", err)
	}
	return nil
}

// UnpublishPort names the port as sbx published it: sbx takes it back
// only by its host port, which it picks anew for an ephemeral port at
// each start, and quietly does nothing for another.
func (r *SBX) UnpublishPort(ctx context.Context, sandbox string, p api.PublishedPort, log io.Writer) error {
	ip := p.HostIP
	if strings.Contains(ip, ":") {
		ip = "[" + ip + "]"
	}
	spec := fmt.Sprintf("%s:%d:%d/%s", ip, p.HostPort, p.SandboxPort, p.Protocol)
	if err := runQuiet(hostCommand(ctx, "sbx", r.portArgs(ctx, "unpublish", sandbox, spec)...)); err != nil {
		return fmt.Errorf("sbx did not unpublish %s: %w", spec, err)
	}
	return nil
}

// Mount bind-mounts a host directory at a path of the running sandbox
// (sbx mount HOST:TARGET, checked: live, writable, kept across a stop). It
// is idempotent in sbx, so a task prepared again mounts again harmlessly.
func (r *SBX) Mount(ctx context.Context, sandbox, host, target string) error {
	defer r.dropList()
	mount := func() error { return runQuiet(hostCommand(ctx, "sbx", "mount", sandbox, host+":"+target)) }
	err := mount()
	// sbx mounts only into a running sandbox, and exec starts a stopped one.
	if err != nil && strings.Contains(err.Error(), "is not running") {
		if err := runQuiet(hostCommand(ctx, "sbx", "exec", sandbox, "true")); err != nil {
			return fmt.Errorf("sbx did not start sandbox %s to mount %s into it: %w", sandbox, host, err)
		}
		err = mount()
	}
	if err != nil && strings.Contains(err.Error(), "allowSensitiveState") {
		// sbx 0.55 mounts nothing that holds its own settings, state or
		// credentials, the home directory among them.
		return fmt.Errorf("sbx will not mount %s, which holds sbx's own files or credentials; work in a repository of its own instead: %w", host, err)
	}
	if err != nil {
		return fmt.Errorf("sbx did not mount %s at %s: %w", host, target, err)
	}
	return nil
}

// Mounts are what sbx ls says a sandbox has mounted from the host, as
// HOST:TARGET with :ro after a read-only one (sbx 0.51). Only the drive's
// colon of a Windows path comes before the target's, which has none.
func (r *SBX) Mounts(ctx context.Context, sandbox string) ([][2]string, error) {
	b, err := r.listed(ctx)
	if err != nil {
		return nil, err
	}
	sandboxes, err := sbxList[struct {
		Name   string
		Mounts []string
	}](b, "sandboxes")
	if err != nil {
		return nil, fmt.Errorf("cannot parse sbx sandbox list; update sbx: %w", err)
	}
	for _, v := range sandboxes {
		if v.Name == sandbox {
			return parseMounts(v.Mounts), nil
		}
	}
	return nil, fmt.Errorf("sbx has no sandbox %s; unibox sandbox recreate %s makes it again", sandbox, sandbox)
}

func parseMounts(specs []string) [][2]string {
	out := [][2]string{}
	for _, s := range specs {
		s = strings.TrimSuffix(strings.TrimSuffix(s, ":ro"), ":rw")
		at := strings.LastIndex(s, ":")
		if at <= 0 || !strings.HasPrefix(s[at+1:], "/") {
			continue
		}
		out = append(out, [2]string{s[:at], s[at+1:]})
	}
	return out
}

// Unmount names the mount as it was made: sbx takes one with a target back
// only by both. A mount that is not there is taken out already: a removal
// that stopped after it goes on.
func (r *SBX) Unmount(ctx context.Context, sandbox, host, target string) error {
	defer r.dropList()
	if err := runQuiet(hostCommand(ctx, "sbx", "umount", sandbox, host+":"+target)); err != nil && !strings.Contains(err.Error(), "nothing to unmount") {
		return fmt.Errorf("sbx did not unmount %s from %s: %w", host, target, err)
	}
	return nil
}

// RuntimeCheck is one of a runtime's own checks of itself: whether it is
// signed in, whether its daemon answers.
type RuntimeCheck struct {
	// ID names the check for a program, Name for a person: sbx may reword
	// a name (sbx 0.54), never an id.
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"` // pass, warn, fail or skip
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
	// Link is a check's detail when it is a web address - where an update
	// is - and nothing else of it, as a detail may name the user's account.
	Link string `json:"link,omitempty"`
}

// SignedIn says whether sbx is signed in to Docker, as sbx diagnose sees
// it. A release without the check is taken as signed in; listing its
// sandboxes says otherwise.
func (r *SBX) SignedIn(ctx context.Context) (bool, error) {
	checks, err := r.Diagnose(ctx)
	if err != nil {
		return false, err
	}
	// sbx knows who is signed in only through its daemon, which a fresh
	// install or a restarted machine has not started yet.
	if slices.ContainsFunc(checks, func(c RuntimeCheck) bool { return c.ID == "daemon" && c.Status == "fail" }) {
		if err := runQuiet(hostCommand(ctx, "sbx", "daemon", "start", "--detach")); err != nil {
			return false, fmt.Errorf("sbx's daemon did not start, so whether sbx is signed in is unknown; unibox doctor says what sbx lacks: %w", err)
		}
		if checks, err = r.Diagnose(ctx); err != nil {
			return false, err
		}
	}
	for _, c := range checks {
		if c.ID == "authentication" {
			return c.Status == "pass", nil
		}
	}
	return true, nil
}

// NetworkPolicies are the global network policies sbx starts from, the
// one it recommends first.
var NetworkPolicies = []string{"balanced", "allow-all", "deny-all"}

// NetworkPolicyChosen says whether sbx's global network policy has been
// chosen, which sbx creates no sandbox without. What diagnose cannot say,
// with its daemon down or in a release without the check, is taken as
// chosen; creating a sandbox says otherwise.
func (r *SBX) NetworkPolicyChosen(ctx context.Context) (bool, error) {
	checks, err := r.Diagnose(ctx)
	if err != nil {
		return false, err
	}
	for _, c := range checks {
		if c.ID == "global-network-policy" {
			return c.Status != "fail" || !strings.Contains(c.Message, "not initialized"), nil
		}
	}
	return true, nil
}

// ChooseNetworkPolicy has sbx start every sandbox from one of
// NetworkPolicies, once; rules added later change it.
func (r *SBX) ChooseNetworkPolicy(ctx context.Context, policy string) error {
	if !slices.Contains(NetworkPolicies, policy) {
		return fmt.Errorf("%q is no network policy sbx has; choose %s", policy, strings.Join(NetworkPolicies, ", "))
	}
	if err := runQuiet(hostCommand(ctx, "sbx", "policy", "init", policy)); err != nil {
		return fmt.Errorf("sbx did not take the %s network policy: %w", policy, err)
	}
	return nil
}

// Login runs sbx login on the user's terminal, where sbx asks for what it
// needs; nothing of it passes through unibox.
func (r *SBX) Login(ctx context.Context, in io.Reader, out, errout io.Writer) error {
	c := hostCommand(ctx, "sbx", "login")
	c.Stdin, c.Stdout, c.Stderr = in, out, errout
	if err := c.Run(); err != nil {
		return fmt.Errorf("sbx login did not finish; run unibox init again to sign in: %w", err)
	}
	return nil
}

// Diagnose is sbx diagnose: its installation, the daemon, the sign-in.
// Its details, which may name the user's account, are left out.
func (r *SBX) Diagnose(ctx context.Context) ([]RuntimeCheck, error) {
	b, err := commandOutput(hostCommand(ctx, "sbx", "diagnose", "--format", "json"))
	if i := bytes.IndexByte(b, '{'); i >= 0 {
		b = b[i:]
	} else if err != nil {
		return nil, fmt.Errorf("sbx diagnose did not finish: %w", err)
	}
	var report struct {
		Checks []struct {
			RuntimeCheck
			Detail string `json:"detail"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(b, &report); err != nil {
		return nil, fmt.Errorf("could not read sbx diagnose --format json: %w", err)
	}
	checks := []RuntimeCheck{}
	for _, c := range report.Checks {
		if c.ID == "" {
			// sbx before 0.54 gave names alone, of which its ids are made.
			c.ID = strings.ReplaceAll(strings.ToLower(c.Name), " ", "-")
		}
		if d := strings.TrimSpace(c.Detail); strings.HasPrefix(d, "https://") && !strings.ContainsAny(d, " \n") {
			c.Link = d
		}
		checks = append(checks, c.RuntimeCheck)
	}
	return checks, nil
}

// sbxList reads a list sbx prints as JSON: a list itself since sbx 0.48,
// an object holding it under key before.
func sbxList[T any](b []byte, key string) ([]T, error) {
	b = bytes.TrimSpace(b)
	if i := bytes.IndexAny(b, "[{"); i > 0 {
		b = b[i:]
	}
	var list []T
	if bytes.HasPrefix(b, []byte("[")) {
		err := json.Unmarshal(b, &list)
		return list, err
	}
	var wrapped map[string]json.RawMessage
	if err := json.Unmarshal(b, &wrapped); err != nil {
		return nil, err
	}
	if raw, ok := wrapped[key]; ok && string(raw) != "null" {
		err := json.Unmarshal(raw, &list)
		return list, err
	}
	return list, nil
}

// terminalEnv is what tells a program in the sandbox which terminal it
// draws on. sbx sets TERM alone, to xterm-256color, the guest having no
// terminfo for most others, so an agent would not know it can show images
// over the kitty or iTerm protocol, nor use the colors it has.
func terminalEnv() []string {
	env := []string{}
	for _, key := range []string{"TERM_PROGRAM", "TERM_PROGRAM_VERSION", "LC_TERMINAL", "LC_TERMINAL_VERSION", "COLORTERM", "KITTY_WINDOW_ID"} {
		if v, ok := os.LookupEnv(key); ok && v != "" {
			env = append(env, key+"="+v)
		}
	}
	return append(env, herdrTerminalEnv()...)
}
