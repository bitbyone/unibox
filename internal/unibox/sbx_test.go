package unibox

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tobola/unibox/internal/testenv"
	"github.com/tobola/unibox/internal/unibox/api"
)

func mustWriteExecutable(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := testenv.WriteExecutable(path, content); err != nil {
		t.Fatal(err)
	}
}

func TestSBXCreatesFromTheEnvAndPassesNoHostSecret(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "argv")
	env := filepath.Join(t.TempDir(), "env")
	mustWriteExecutable(t, filepath.Join(bin, "sbx"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >> "+Quote(log)+"\nenv > "+Quote(env)+"\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GITHUB_TOKEN", "fake-secret-for-test")
	t.Setenv("SSH_AUTH_SOCK", "fake-ssh-socket")
	r := &SBX{}
	ctx := context.Background()
	if err := r.EnvCreate(ctx, "dev", "/tmp/args", []string{"a.sbxenv.yaml", "b.sbxenv.yaml"}, true, nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := r.EnvRemove(ctx, "dev", "", []string{"a.sbxenv.yaml"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := r.Mount(ctx, "dev", "/host/x", "/work/t/x"); err != nil {
		t.Fatal(err)
	}
	argv, _ := os.ReadFile(log)
	environment, _ := os.ReadFile(env)
	for _, bad := range []string{"fake-secret-for-test", "fake-ssh-socket", "GITHUB_TOKEN", "SSH_AUTH_SOCK"} {
		if strings.Contains(string(argv)+string(environment), bad) {
			t.Errorf("leaked %s", bad)
		}
	}
	want := "env\ncreate\n--name\ndev\n--env-args-file\n/tmp/args\na.sbxenv.yaml\nb.sbxenv.yaml\n--force\n" +
		"env\nrm\n--name\ndev\na.sbxenv.yaml\n--force\n" +
		"mount\ndev\n/host/x:/work/t/x\n"
	if string(argv) != want {
		t.Fatalf("%s", argv)
	}
}

func TestSBXChecksSSHForwardingAndReadsWhatItLists(t *testing.T) {
	bin := t.TempDir()
	settings := filepath.Join(t.TempDir(), "settings")
	write(t, settings, `{"value":true}`)
	version := filepath.Join(t.TempDir(), "version")
	write(t, version, "0.48.0")
	mustWriteExecutable(t, filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
case "$1 $2" in
settings*) cat `+Quote(settings)+` ;;
"version ") echo "sbx version v$(cat `+Quote(version)+`) abc" ;;
"--version ") case "$(cat `+Quote(version)+`)" in 0.48.*) ;; *) echo "sbx version v$(cat `+Quote(version)+`) abc" ;; esac ;;
ls*) echo '[{"name":"dev","id":"vm-id","status":"stopped","agent":"copilot"}]' ;;
"kit inspect") echo "Cached kit ./kits/agent"; echo '{"kind":"sandbox","name":"agent","sandbox":{"entrypoint":["copilot"],"command":{"default":["--yolo"]}},"credentials":[{"service":"copilot","optional":false}]}' ;;
"secret ls") echo '[{"scope":"global","type":"service","name":"github"}]' ;;
esac
`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := &SBX{}
	ctx := context.Background()
	if err := r.Available(ctx); err == nil || !strings.Contains(err.Error(), "0.48.0 is older than") {
		t.Fatalf("an old sbx was accepted: %v", err)
	}
	write(t, version, MinSBXVersion)
	if err := r.Available(ctx); err == nil {
		t.Fatal("forwarding was accepted")
	}
	r.AllowSSHAgent(true)
	if err := r.Available(ctx); err != nil {
		t.Fatal(err)
	}
	r.AllowSSHAgent(false)
	write(t, settings, `{"value":false}`)
	if err := r.Available(ctx); err != nil {
		t.Fatal(err)
	}
	boxes, err := r.List(ctx)
	if err != nil || len(boxes) != 1 || boxes[0].ID != "vm-id" || boxes[0].State != "stopped" {
		t.Fatalf("%+v %v", boxes, err)
	}
	kit, err := r.KitInspect(ctx, "./kits/agent", nil)
	if err != nil || kit.Kind != "sandbox" || !slices.Equal(kit.Sandbox.Entrypoint, []string{"copilot"}) || kit.Sandbox.Command.Default[0] != "--yolo" || kit.Credentials[0].Service != "copilot" {
		t.Fatalf("%+v %v", kit, err)
	}
	secrets, err := r.Secrets(ctx)
	if err != nil || len(secrets) != 1 || secrets[0].Name != "github" || secrets[0].Scope != "global" {
		t.Fatalf("%+v %v", secrets, err)
	}
}

func TestSignedInStartsTheDaemonSbxNeedsToSay(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	started := filepath.Join(dir, "started")
	// sbx diagnose exits 1 whenever a check fails, the daemon's or the
	// network policy's on a fresh install, and prints its report all the same.
	mustWriteExecutable(t, filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
case "$1 $2" in
"daemon start") touch `+Quote(started)+` ;;
diagnose*)
	if [ -e `+Quote(started)+` ]; then
		echo '{"checks":[{"name":"Daemon","status":"pass"},{"name":"Authentication","status":"pass"},{"name":"Global network policy","status":"fail"}]}'
	else
		echo '{"checks":[{"name":"Daemon","status":"fail"},{"name":"Authentication","status":"skip"}]}'
	fi
	exit 1 ;;
esac
`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	signedIn, err := (&SBX{}).SignedIn(context.Background())
	if err != nil || !signedIn {
		t.Fatalf("%v %v", signedIn, err)
	}
	if _, err := os.Stat(started); err != nil {
		t.Fatal("the daemon was not started")
	}
}

func TestAMountIntoAStoppedSandboxStartsItFirst(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	running, log := filepath.Join(dir, "running"), filepath.Join(dir, "calls")
	mustWriteExecutable(t, filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
echo "$*" >> `+Quote(log)+`
case "$1" in
exec) touch `+Quote(running)+` ;;
mount)
	if [ ! -e `+Quote(running)+` ]; then
		echo 'error: mount: add allowed path: request failed: 409 Conflict: sandbox "dev" is not running' >&2
		exit 1
	fi ;;
esac
`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := (&SBX{}).Mount(context.Background(), "dev", "/host/repo", "/work/t/repo"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	if string(b) != "mount dev /host/repo:/work/t/repo\nexec dev true\nmount dev /host/repo:/work/t/repo\n" {
		t.Fatalf("%s", b)
	}
}

func TestAMountSbxKeepsFromItsOwnFilesSaysToWorkElsewhere(t *testing.T) {
	bin := t.TempDir()
	// What sbx 0.55 says of a directory holding its own state.
	mustWriteExecutable(t, filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
echo 'Error: mount: mount policy denied: mount "/home/me" overlaps Sandboxes configuration, data, state or credentials; choose a narrower host source or explicitly enable mounts.allowSensitiveState' >&2
exit 1
`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	err := (&SBX{}).Mount(context.Background(), "dev", "/home/me", "/work/t/me")
	if err == nil || !strings.Contains(err.Error(), "work in a repository of its own") {
		t.Fatal(err)
	}
}

func TestEditorSSHIsReadAsAFlagOrABool(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for answer, want := range map[string]bool{
		`{"key":"feature.ssh","default":{"enabled":false},"value":{"enabled":true,"variant":""}}`: true,
		`{"key":"feature.ssh","value":{"enabled":false}}`:                                         false,
		`{"key":"feature.ssh","value":true}`:                                                      true,
	} {
		mustWriteExecutable(t, filepath.Join(bin, "sbx"), []byte("#!/bin/sh\nprintf '%s' "+Quote(answer)+"\n"))
		if on, err := (&SBX{}).EditorSSH(context.Background()); err != nil || on != want {
			t.Errorf("%s: %v %v", answer, on, err)
		}
	}
}

func TestASessionUsingTheSSHAgentTrustsAServerItMeetsFirst(t *testing.T) {
	t.Parallel()
	m, _ := managerFixture(t)
	if env := m.sshEnv(); len(env) != 0 {
		t.Fatalf("%v", env)
	}
	on := true
	m.Config.SSHAgentOn = &on
	if env := m.sshEnv(); !slices.Contains(env, "GIT_SSH_COMMAND=ssh -o StrictHostKeyChecking=accept-new") {
		t.Fatalf("%v", env)
	}
}

func TestSbxForwardingReadsPastWhatSbxSaysFirst(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for answer, want := range map[string]string{
		"A new version of sbx is available\n{\"key\": \"ssh.agentForwardingEnabled\", \"value\": false}\n": "",
		"{\"value\": true}\n":  "forwards",
		"daemon is starting\n": "which answered \"daemon is starting\"",
	} {
		mustWriteExecutable(t, filepath.Join(bin, "sbx"), []byte("#!/bin/sh\nprintf '%s' "+Quote(answer)+"\n"))
		forwarding, err := sbxForwarding(context.Background())
		switch want {
		case "":
			if err != nil || forwarding {
				t.Errorf("%q: %v %v", answer, forwarding, err)
			}
		case "forwards":
			if err != nil || !forwarding {
				t.Errorf("%q: %v %v", answer, forwarding, err)
			}
		default:
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%q: %v", answer, err)
			}
		}
	}
}

func TestSbxListsReadInTheFormOfEitherVersion(t *testing.T) {
	t.Parallel()
	type box struct{ Name, Status string }
	for _, in := range []string{
		`{"sandboxes":[{"name":"unibox-dev","status":"running"}]}`,
		`[{"name":"unibox-dev","status":"running","last_used_at":"2026-09-08T14:49:59Z"}]`,
		"note from sbx\n[{\"name\":\"unibox-dev\",\"status\":\"running\"}]",
	} {
		got, err := sbxList[box]([]byte(in), "sandboxes")
		if err != nil || len(got) != 1 || got[0].Name != "unibox-dev" {
			t.Fatalf("%s: %v %+v", in, err, got)
		}
	}
	if got, err := sbxList[box]([]byte(`[]`), "sandboxes"); err != nil || len(got) != 0 {
		t.Fatalf("%v %+v", err, got)
	}
}

func TestVersionsAreComparedByNumberNotText(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		version, min string
		ok           bool
	}{
		{"0.49.2", "0.49.2", true},
		{"0.49.10", "0.49.2", true},
		{"v1.0.0", "0.49.2", true},
		{"0.48.9", "0.49.2", false},
		{"0.49.1", "0.49.2", false},
		{"nightly", "0.49.2", false},
	} {
		if got := VersionAtLeast(c.version, c.min); got != c.ok {
			t.Errorf("%s >= %s: %v", c.version, c.min, got)
		}
	}
}

func TestSBXTellsAnInteractiveSessionItsTerminal(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "ghostty")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("KITTY_WINDOW_ID", "")
	r := &SBX{}
	ctx := context.Background()
	session := r.Exec(ctx, "dev", Command{Args: []string{"claude"}, Interactive: true}).Args
	if !slices.Contains(session, "TERM_PROGRAM=ghostty") || !slices.Contains(session, "COLORTERM=truecolor") {
		t.Fatalf("session not told its terminal: %q", session)
	}
	if slices.ContainsFunc(session, func(a string) bool { return strings.HasPrefix(a, "KITTY_WINDOW_ID") }) {
		t.Fatalf("empty variable passed: %q", session)
	}
	hinted := r.Exec(ctx, "dev", Command{Args: []string{"claude"}, Interactive: true, HostEnv: []string{"HERDR_AGENT=claude"}})
	if !slices.Contains(hinted.Env, "HERDR_AGENT=claude") || slices.Contains(hinted.Args, "HERDR_AGENT=claude") {
		t.Fatalf("the host's variable went into the guest or nowhere: %q %q", hinted.Args, hinted.Env)
	}
	script := r.Exec(ctx, "dev", Command{Args: []string{"true"}}).Args
	if slices.Contains(script, "TERM_PROGRAM=ghostty") {
		t.Fatalf("a script is told the terminal: %q", script)
	}
}

func TestSBXTellsCopilotItDrawsInHerdr(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("HERDR_CONFIG_PATH", config)
	t.Setenv("TERM_PROGRAM", "herdr")
	t.Setenv("TERM_PROGRAM_VERSION", "0.9.5")
	r := &SBX{}
	session := func() []string {
		return r.Exec(context.Background(), "dev", Command{Args: []string{"copilot"}, Interactive: true}).Args
	}
	if args := session(); slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "COPILOT_") }) {
		t.Fatalf("told herdr outside a herdr pane: %q", args)
	}
	t.Setenv("HERDR_PANE_ID", "w1:p1")
	if args := session(); !slices.Contains(args, "COPILOT_MULTIPLEXER=herdr") || !slices.Contains(args, "COPILOT_INLINE_IMAGES_HERDR=1") {
		t.Fatalf("herdr 0.9 draws images by default, yet Copilot was not told: %q", args)
	}
	t.Setenv("TERM_PROGRAM_VERSION", "0.8.0")
	if args := session(); slices.Contains(args, "COPILOT_INLINE_IMAGES_HERDR=1") {
		t.Fatalf("herdr before 0.9 draws no images by default: %q", args)
	}
	if err := os.WriteFile(config, []byte("[experimental]\nkitty_graphics = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if args := session(); !slices.Contains(args, "COPILOT_INLINE_IMAGES_HERDR=1") {
		t.Fatalf("experimental.kitty_graphics ignored: %q", args)
	}
	if err := os.WriteFile(config, []byte("[terminal]\nkitty_graphics = false\n[experimental]\nkitty_graphics = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if args := session(); slices.Contains(args, "COPILOT_INLINE_IMAGES_HERDR=1") {
		t.Fatalf("terminal.kitty_graphics = false ignored: %q", args)
	}
	t.Setenv("COPILOT_INLINE_IMAGES_HERDR", "1")
	if args := session(); !slices.Contains(args, "COPILOT_INLINE_IMAGES_HERDR=1") {
		t.Fatalf("the host's own value lost: %q", args)
	}
}

func TestMountsAreReadFromWhatSbxListsWithTheirTargets(t *testing.T) {
	t.Parallel()
	got := parseMounts([]string{
		"/Users/me/.gradle/caches:/opt/gradle-host-cache:ro",
		"/Users/me/My Work/app:/work/t/app",
		`C:\Users\me\app:/work/t/app`,
		"no target",
	})
	want := [][2]string{
		{"/Users/me/.gradle/caches", "/opt/gradle-host-cache"},
		{"/Users/me/My Work/app", "/work/t/app"},
		{`C:\Users\me\app`, "/work/t/app"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

func TestACanceledCreationIsSaidSoAndExitsAsSbxDid(t *testing.T) {
	bin := t.TempDir()
	mustWriteExecutable(t, filepath.Join(bin, "sbx"), []byte("#!/bin/sh\nexit 130\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	err := (&SBX{}).EnvCreate(context.Background(), "dev", "", []string{"a.sbxenv.yaml"}, false, nil, io.Discard, io.Discard)
	f, ok := errors.AsType[*Failure](err)
	if !ok || f.Status != 130 || !strings.Contains(f.Message, "was canceled") {
		t.Fatalf("%v", err)
	}
}

func TestSBXSwitchesPortsInTheFormItsVersionTakes(t *testing.T) {
	for version, want := range map[string]string{
		"0.53.0": "ports dev --json|ports dev --publish 3000:3000|ports dev --unpublish 127.0.0.1:3000:3000/tcp4|",
		"0.54.0": "port ls dev --json|port publish dev 3000:3000|port unpublish dev 127.0.0.1:3000:3000/tcp4|",
		"":       "ports dev --json|ports dev --publish 3000:3000|ports dev --unpublish 127.0.0.1:3000:3000/tcp4|",
	} {
		bin := t.TempDir()
		log := filepath.Join(t.TempDir(), "argv")
		mustWriteExecutable(t, filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
case "$1" in
--version|version) printf '%s\n' `+Quote("sbx version "+version)+`; exit 0 ;;
esac
printf '%s|' "$*" >> `+Quote(log)+`
case "$*" in *--json*) echo '[]' ;; esac
`))
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		r := &SBX{}
		ctx := context.Background()
		if _, err := r.PublishedPorts(ctx, "dev"); err != nil {
			t.Fatal(err)
		}
		if err := r.PublishPort(ctx, "dev", "3000:3000", io.Discard); err != nil {
			t.Fatal(err)
		}
		p := api.PublishedPort{HostIP: "127.0.0.1", HostPort: 3000, SandboxPort: 3000, Protocol: "tcp4"}
		if err := r.UnpublishPort(ctx, "dev", p, io.Discard); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(log); string(got) != want {
			t.Errorf("sbx %q: %s, want %s", version, got, want)
		}
	}
}

func TestAPortSbxKeepsForTheNextStartIsNotPublished(t *testing.T) {
	bin := t.TempDir()
	// sbx 0.55 lists a stopped sandbox's mappings as inactive, with no host
	// port, which unibox would otherwise take as published and leave be.
	mustWriteExecutable(t, filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
case "$1" in
--version|version) echo 'sbx version v0.55.0 abc'; exit 0 ;;
esac
echo '[{"host_ip":"127.0.0.1","host_port":49152,"sandbox_port":3000,"protocol":"tcp4"},{"host_ip":"127.0.0.1","sandbox_port":5173,"protocol":"tcp4","inactive":true}]'
`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ports, err := (&SBX{}).PublishedPorts(context.Background(), "dev")
	want := []api.PublishedPort{{HostIP: "127.0.0.1", HostPort: 49152, SandboxPort: 3000, Protocol: "tcp4"}}
	if err != nil || !slices.Equal(ports, want) {
		t.Fatalf("%+v %v", ports, err)
	}
}

func TestDiagnoseChecksAreKnownByIdThoughSbxRewordsThem(t *testing.T) {
	bin := t.TempDir()
	mustWriteExecutable(t, filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
echo '{"checks":[{"id":"daemon","name":"Sandboxes daemon","status":"pass"},{"id":"authentication","name":"Docker sign-in","status":"fail"},{"id":"global-network-policy","name":"Network policy","status":"fail","message":"not initialized"}]}'
exit 1
`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := &SBX{}
	if signedIn, err := r.SignedIn(context.Background()); err != nil || signedIn {
		t.Errorf("signed in: %v %v", signedIn, err)
	}
	if chosen, err := r.NetworkPolicyChosen(context.Background()); err != nil || chosen {
		t.Errorf("policy chosen: %v %v", chosen, err)
	}
}

func TestSecretSetSandboxTellsAKeychainThatRefusesTheRemove(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	set := filepath.Join(dir, "set")
	// sbx 0.54 on macOS, over a token an older sbx stored: the remove
	// fails with the keychain's -25244, and a set alone would say it took.
	mustWriteExecutable(t, filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
case "$1 $2" in
"secret rm") echo "error: delete credential: An invalid attempt to change the owner of an item. (-25244)" >&2; exit 1 ;;
"secret set") touch `+Quote(set)+` ;;
esac
`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := &SBX{}
	err := r.SecretSetSandbox(context.Background(), "copilot", "dev", "true")
	if err == nil || !strings.Contains(err.Error(), "keeps the one it had") || !strings.Contains(err.Error(), `"docker/sandbox/credentials/dev/copilot" in Keychain Access`) {
		t.Fatalf("the refused remove was not told: %v", err)
	}
	if _, err := os.Stat(set); err == nil {
		t.Fatal("the set went on past the refused remove")
	}
	if err := r.SecretRemove(context.Background(), "github", ""); err == nil || !strings.Contains(err.Error(), "docker/sandbox/credentials/_/github") {
		t.Fatalf("the global token's item was not named: %v", err)
	}
}

func TestSbxsSettingsAreReadOnceUntilOneChanges(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "calls")
	mustWriteExecutable(t, filepath.Join(bin, "sbx"), []byte(`#!/bin/sh
echo "$1 $2" >> `+Quote(log)+`
case "$1 $2" in
"settings ls") echo '[{"key":"clipboard.textCopy","value":true},{"key":"ssh.agentForwardingEnabled","value":false}]' ;;
"settings get") echo '{"key":"'"$3"'","value":{"enabled":true}}' ;;
esac
`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r, ctx := &SBX{}, context.Background()
	for range 3 {
		if v, err := r.Setting(ctx, "clipboard.textCopy"); err != nil || v != "true" {
			t.Fatalf("%q %v", v, err)
		}
	}
	if on, err := r.SSHForwarding(ctx); err != nil || on {
		t.Fatalf("%v %v", on, err)
	}
	// One it does not list is asked alone.
	if v, err := r.Setting(ctx, "feature.ssh"); err != nil || v != `{"enabled":true}` {
		t.Fatalf("%q %v", v, err)
	}
	if err := r.SetSetting(ctx, "clipboard.textCopy", "false"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Setting(ctx, "clipboard.textCopy"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(log)
	if string(got) != "settings ls\nsettings get\nsettings set\nsettings ls\n" {
		t.Fatalf("%s", got)
	}
}
