package unibox

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

// A terminal that resumes programs after it restarts - Rex - gives the
// first process of each pane a token in OSC7577_TOKEN; a program proves it
// knows it in an OSC 7577 report of how to bring it back, which the
// terminal runs after its next restart. unibox reports `unibox resume
// <task>` as a session of a task takes the terminal, and clears it as the
// session ends but for the terminal ending it, so a terminal restarted
// brings each pane's task back, its agent going on with its conversation.
// https://www.superlogical.com/rex/docs/build/program-resume

// resumeToken is the pane's token, taken from the environment when unibox
// starts (TakeResumeToken), "" with none.
var resumeToken string

var resumeTokenForm = regexp.MustCompile(`^[A-Za-z0-9_-]{22,64}$`)

// TakeResumeToken takes the terminal's resume token out of the environment,
// where nothing unibox starts finds it - least of all a sandbox, whose
// agent could otherwise have the terminal run a command on the host - and
// keeps it to report with.
func TakeResumeToken() {
	token, ok := os.LookupEnv("OSC7577_TOKEN")
	if !ok {
		return
	}
	_ = os.Unsetenv("OSC7577_TOKEN")
	if resumeTokenForm.MatchString(token) {
		resumeToken = token
	}
}

// resumeBody is a report's body without its mac: argv, each element base64,
// or clear with none.
func resumeBody(pid int, at time.Time, argv []string, cwd string) string {
	body := fmt.Sprintf("pid=%d:time=%d", pid, at.Unix())
	if len(argv) == 0 {
		return body + ":clear=1"
	}
	enc := make([]string, len(argv))
	for i, a := range argv {
		enc[i] = base64.StdEncoding.EncodeToString([]byte(a))
	}
	body += ":argv=" + strings.Join(enc, ",")
	if cwd != "" {
		body += ":cwd=" + base64.StdEncoding.EncodeToString([]byte(cwd))
	}
	return body
}

// resumeReport is the whole sequence of a body, its mac the SHA-256 of the
// body, a colon and the token.
func resumeReport(body, token string) string {
	sum := sha256.Sum256([]byte(body + ":" + token))
	return "\x1b]7577;" + body + ":mac=" + hex.EncodeToString(sum[:]) + "\x1b\\"
}

// reportResume tells the terminal to bring this process back with argv,
// where it has a token; a command with a control character in it cannot be
// said, and is not.
func reportResume(w io.Writer, argv []string) {
	if resumeToken == "" || w == nil {
		return
	}
	for _, a := range argv {
		if strings.ContainsFunc(a, func(r rune) bool { return r < 0x20 || r >= 0x7f && r <= 0x9f }) {
			clearResume(w)
			return
		}
	}
	cwd, _ := os.Getwd()
	_, _ = io.WriteString(w, resumeReport(resumeBody(os.Getpid(), time.Now(), argv, cwd), resumeToken))
}

// clearResume tells the terminal there is nothing of this process to bring
// back: its session was ended, not the terminal.
func clearResume(w io.Writer) {
	if resumeToken == "" || w == nil {
		return
	}
	_, _ = io.WriteString(w, resumeReport(resumeBody(os.Getpid(), time.Now(), nil, ""), resumeToken))
}

// resumeArgs is how a task's session is brought back: the task by its
// name, its agent going on with its last conversation, or its shell.
func resumeArgs(task string, shell bool) []string {
	args := []string{"unibox", "resume", task}
	if shell {
		args = append(args, "--shell")
	}
	return args
}
