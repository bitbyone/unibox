package unibox

import (
	"bytes"
	"context"
	"encoding/base64"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestAResumeReportIsTheProtocolsOwn(t *testing.T) {
	t.Parallel()
	const token = "dummy-token-replace-me"
	at := time.Unix(1795543200, 0)
	for _, c := range []struct {
		body, mac string
	}{
		{resumeBody(74877, at, nil, ""), "c30603369f98fef581a4098be889175b0c74f0641e49f8b25f4326cb38f97c93"},
		{resumeBody(90412, at, []string{"resume-wrap", "ssh", "devbox"}, ""), "e76149d0ba54a83570ffab0583867dacdfa23928ba9d18604f0badea88b62b65"},
		{resumeBody(74877, at, []string{"nvim", "-S", "/home/user/.local/state/nvim/sessions/8f2c1d.vim"}, ""), "9dbb99bfb856749a87563839d7ce9062818d78cf25909db93f309e0cd3b1909b"},
	} {
		if got := resumeReport(c.body, token); got != "\x1b]7577;"+c.body+":mac="+c.mac+"\x1b\\" {
			t.Errorf("%q", got)
		}
	}
}

// withResumeToken sets the pane's token for a test, which is therefore not
// run beside others.
func withResumeToken(t *testing.T) {
	t.Helper()
	old := resumeToken
	resumeToken = "a-token-of-twenty-two-chars"
	t.Cleanup(func() { resumeToken = old })
}

// Serial: it sets the pane's token.
func TestASessionIsReportedWhileItRunsAndForgottenWhenEnded(t *testing.T) {
	withResumeToken(t)
	var out bytes.Buffer
	if err := session(exec.Command("sh", "-c", "true"), &out, resumeArgs("api-3f2a", false)); err != nil {
		t.Fatal(err)
	}
	reports := strings.Split(strings.TrimSuffix(out.String(), "\x1b\\"), "\x1b\\")
	argv := []string{}
	for _, a := range []string{"unibox", "resume", "api-3f2a"} {
		argv = append(argv, base64.StdEncoding.EncodeToString([]byte(a)))
	}
	if len(reports) != 2 || !strings.Contains(reports[0], ":argv="+strings.Join(argv, ",")+":cwd=") || !strings.Contains(reports[1], ":clear=1:mac=") {
		t.Fatalf("%q", out.String())
	}
	// With no token, nothing is said.
	resumeToken = ""
	out.Reset()
	if err := session(exec.Command("sh", "-c", "true"), &out, resumeArgs("api-3f2a", false)); err != nil || out.Len() != 0 {
		t.Fatalf("%v %q", err, out.String())
	}
}

// Serial: it sets the pane's token, and the process's environment.
func TestTheTokenIsTakenOutOfTheEnvironment(t *testing.T) {
	old := resumeToken
	t.Cleanup(func() { resumeToken = old })
	t.Setenv("OSC7577_TOKEN", "a-token-of-twenty-two-chars")
	TakeResumeToken()
	if resumeToken != "a-token-of-twenty-two-chars" {
		t.Fatalf("%q", resumeToken)
	}
	if out, _ := exec.Command("sh", "-c", `printf %s "$OSC7577_TOKEN"`).Output(); len(out) != 0 {
		t.Fatalf("a child has the token: %q", out)
	}
	t.Setenv("OSC7577_TOKEN", "short")
	resumeToken = ""
	TakeResumeToken()
	if resumeToken != "" {
		t.Fatal("a token not of the protocol's form was taken")
	}
}

// Serial: it sets the pane's token.
func TestATasksSessionIsReportedByItsName(t *testing.T) {
	withResumeToken(t)
	m, _ := managerFixture(t)
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := m.Run(ctx, Request{Sandbox: "dev", Task: "notes", Bare: true, Shell: true}, strings.NewReader(""), &out, &out, nil); err != nil {
		t.Fatal(err)
	}
	shell := base64.StdEncoding.EncodeToString([]byte("--shell"))
	name := base64.StdEncoding.EncodeToString([]byte("notes"))
	if !strings.Contains(out.String(), ","+name+","+shell+":cwd=") || !strings.Contains(out.String(), ":clear=1:mac=") {
		t.Fatalf("%q", out.String())
	}
}
