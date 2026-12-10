package unibox

import (
	"context"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAGitAddressIsClonedUnderItsHostAndPath(t *testing.T) {
	t.Parallel()
	p := Paths{Config: "/c", Data: "/d"}
	for address, want := range map[string]string{
		"git@github.com:team/agent-sandboxes.git":  "/d/repos/github.com/team/agent-sandboxes",
		"https://gitlab.example.com/a/b/envs.git":  "/d/repos/gitlab.example.com/a/b/envs",
		"ssh://git@gitlab.example.com:2222/a/envs": "/d/repos/gitlab.example.com/a/envs",
		"file:///srv/git/envs.git":                 "/d/repos/local/srv/git/envs",
		"file:///C:/git/envs.git":                  "/d/repos/local/C/git/envs",
	} {
		if !IsGitURL(address) {
			t.Errorf("%s is not taken for an address", address)
		}
		if got, err := p.CloneDir(address); err != nil || got != filepath.FromSlash(want) {
			t.Errorf("%s: %s, %v", address, got, err)
		}
	}
	for _, path := range []string{".", "~/work/envs", "/srv/envs", "envs:dev", `C:\envs`} {
		if IsGitURL(path) {
			t.Errorf("%s is taken for an address", path)
		}
	}
	for _, address := range []string{"https://example.com/", "https://example.com/a/../b", "git@host:", "https://example.com/a/b:c", "https://example.com/a%5Cb"} {
		if _, err := p.CloneDir(address); err == nil {
			t.Errorf("%s was given a directory", address)
		}
	}
}

func TestAnEnvRepositoryTriesABranchAndFollowsItRewritten(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	remote, host := remoteFixture(t)
	dir := filepath.Join(t.TempDir(), "clone")
	gitTest(t, filepath.Dir(dir), "clone", remote, dir)
	branches, current, main, err := EnvBranches(ctx, dir, false, nil, io.Discard)
	names := []string{}
	for _, b := range branches {
		names = append(names, b.Name)
	}
	slices.Sort(names)
	if err != nil || current != "main" || main != "main" || !slices.Equal(names, []string{"feat/refunds", "main"}) {
		t.Fatalf("%v %q %q %v", names, current, main, err)
	}
	if b := OnBranch(ctx, dir); b != "" {
		t.Fatal(b)
	}
	if err := SwitchBranch(ctx, dir, "nope"); err == nil || !strings.Contains(err.Error(), "no branch nope") {
		t.Fatal(err)
	}
	if err := SwitchBranch(ctx, dir, "feat/refunds"); err != nil {
		t.Fatal(err)
	}
	if b := OnBranch(ctx, dir); b != "feat/refunds" {
		t.Fatal(b)
	}
	// The merge request's branch is rebased: a fast-forward cannot follow.
	gitTest(t, host, "switch", "feat/refunds")
	write(t, filepath.Join(host, "feature.txt"), "rewritten\n")
	gitTest(t, host, "commit", "-a", "--amend", "-m", "Feature, rewritten")
	gitTest(t, host, "push", "--force", "origin", "feat/refunds")
	if _, err := Pull(ctx, dir, false, nil, io.Discard); err == nil {
		t.Fatal("a rewritten branch fast-forwarded")
	}
	if err := TakeRewritten(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if got, want := gitTest(t, dir, "rev-parse", "HEAD"), gitTest(t, host, "rev-parse", "HEAD"); got != want {
		t.Fatalf("%s, want %s", got, want)
	}
	// What is the person's stops it: a commit the remote never had...
	write(t, filepath.Join(dir, "mine.txt"), "mine\n")
	gitTest(t, dir, "add", "mine.txt")
	gitTest(t, dir, "commit", "-m", "Mine")
	if err := TakeRewritten(ctx, dir); err == nil || !strings.Contains(err.Error(), "never had") {
		t.Fatal(err)
	}
	gitTest(t, dir, "reset", "--hard", "HEAD~1")
	// ...and a change not committed.
	write(t, filepath.Join(dir, "feature.txt"), "mine\n")
	if err := SwitchBranch(ctx, dir, "main"); err == nil || !strings.Contains(err.Error(), "not committed") {
		t.Fatal(err)
	}
	gitTest(t, dir, "checkout", "--", "feature.txt")
	// Merged and deleted, the branch says how to go back.
	gitTest(t, host, "push", "origin", "--delete", "feat/refunds")
	if err := TakeRewritten(ctx, dir); err == nil || !strings.Contains(err.Error(), "gone from its remote") {
		t.Fatal(err)
	}
	if err := SwitchBranch(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}
	if b := OnBranch(ctx, dir); b != "" {
		t.Fatal(b)
	}
}

func TestABranchBeingTriedIsToldLikeAnUpdate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	remote, _ := remoteFixture(t)
	dir := filepath.Join(t.TempDir(), "clone")
	gitTest(t, filepath.Dir(dir), "clone", remote, dir)
	c := Config{Envs: map[string]EnvConfig{"dev": {Repo: dir, Source: remote}, "ops": {Repo: dir, Source: remote}}}
	if n := c.BranchNotices(ctx); len(n) != 0 {
		t.Fatalf("%+v", n)
	}
	gitTest(t, dir, "switch", "-c", "feat/refunds", "--track", "origin/feat/refunds")
	n := c.BranchNotices(ctx)
	if len(n) != 1 || n[0].What != "envs dev, ops on branch feat/refunds" || n[0].Run != "unibox env branch --default -e dev" {
		t.Fatalf("%+v", n)
	}
	// A checkout of the person's is on the branch they choose.
	c.Envs = map[string]EnvConfig{"dev": {Repo: dir}}
	if n := c.BranchNotices(ctx); len(n) != 0 {
		t.Fatalf("%+v", n)
	}
	// Unless a branch of it is tried in a worktree.
	c.Envs = map[string]EnvConfig{"dev": {Repo: t.TempDir(), Trying: &EnvTry{Branch: "feat/refunds", Repo: dir}}}
	n = c.BranchNotices(ctx)
	if len(n) != 1 || n[0].What != "env dev on branch feat/refunds" || n[0].Run != "unibox env branch --default -e dev" {
		t.Fatalf("%+v", n)
	}
}
