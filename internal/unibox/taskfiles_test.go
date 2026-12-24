package unibox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tobola/unibox/internal/testenv"
)

// TestATaskGetsItsFilesBesideItsRepositories: in the directory its agent
// starts in, scripts still runnable, and none over a repository.
func TestATaskGetsItsFilesBesideItsRepositories(t *testing.T) {
	t.Parallel()
	remote, _ := remoteFixture(t)
	m, f := managerFixture(t)
	url := "https://forge.invalid/team/payments.git"
	f.remotes[url] = "file://" + remote
	ctx := context.Background()
	if _, err := m.Create(ctx, Request{Sandbox: "dev", Env: "dev"}, false); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	skill := filepath.Join(dir, ".claude", "skills", "pdf")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := testenv.WriteExecutable(filepath.Join(skill, "read.sh"), []byte("#!/bin/sh\n")); err != nil {
		t.Fatal(err)
	}
	req := Request{Sandbox: "dev", Task: "own", Author: "Person <person@example.com>", Files: dir,
		Repositories: []RepoInput{{Source: url, Name: "payments", Branch: "main"}}}

	if _, err := m.Prepare(ctx, req); err != nil {
		t.Fatal(err)
	}

	work := filepath.Join(f.root, "dev", "work", "own")
	info, err := os.Stat(filepath.Join(work, ".claude", "skills", "pdf", "read.sh"))
	if err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("%v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(work, "payments", ".git")); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(dir, "payments"), 0o755); err != nil {
		t.Fatal(err)
	}
	req.Task = "over"
	if _, err := m.Prepare(ctx, req); err == nil || !strings.Contains(err.Error(), "a repository of the task") {
		t.Fatalf("%v", err)
	}
}
