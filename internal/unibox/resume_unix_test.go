//go:build !windows

package unibox

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Serial: it sets the pane's token, and signals the test process.
func TestATerminalEndingASessionKeepsItsResume(t *testing.T) {
	withResumeToken(t)
	var out bytes.Buffer
	cmd := exec.Command("sleep", "5")
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = syscall.Kill(os.Getpid(), syscall.SIGHUP)
	}()
	_ = session(cmd, &out, resumeArgs("api-3f2a", false))
	if strings.Contains(out.String(), ":clear=1:") || !strings.Contains(out.String(), ":argv=") {
		t.Fatalf("%q", out.String())
	}
}
