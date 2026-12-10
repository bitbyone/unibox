package cli

import (
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/tobola/unibox/internal/unibox"
	"github.com/tobola/unibox/internal/unibox/api"
)

// tryOwnBranch tries a branch of an env's own checkout without touching
// it: a worktree of unibox's on the branch, which every env of the
// checkout is taken from meanwhile; the checkout's own branch, or
// --default, goes back to the checkout and takes the worktree away.
func (o *options) tryOwnBranch(cmd *cobra.Command, name string, ec unibox.EnvConfig, want string, toDefault bool) error {
	ctx := cmd.Context()
	checkout, trying := ec.Repo, ""
	if ec.Trying != nil {
		checkout, trying = ec.Trying.Repo, ec.Trying.Branch
	}
	branches, own, main, err := unibox.OwnBranches(ctx, checkout, o.canAsk(), o.input, o.log)
	if err != nil {
		return err
	}
	current := cmpOr(trying, own)
	switch {
	case toDefault:
		want = own
	case want != "":
	case o.json:
		return o.write(map[string]any{"api_version": api.Version, "env": name, "repo": checkout, "current": current, "checkout": own, "trying": trying, "default": main, "branches": branches})
	case !o.canAsk():
		w := tabwriter.NewWriter(o.output, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "BRANCH\tCOMMITTED\t")
		for _, b := range branches {
			when := "-"
			if !b.When.IsZero() {
				when = ago(b.When)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", b.Name, when, ownBranchMark(b.Name, own, trying, main))
		}
		return w.Flush()
	default:
		if want, err = o.askBranch(tildePath(checkout)+", your own checkout", branches, current, main); err != nil {
			return err
		}
	}
	if want == current {
		return o.success(fmt.Sprintf("env %s is on branch %s already", name, want))
	}
	cfg, err := o.paths.LoadConfig()
	if err != nil {
		return err
	}
	// Every env of the checkout goes with it, as with a clone of unibox's.
	envs := []string{}
	for _, n := range sorted(cfg.Envs) {
		e := cfg.Envs[n]
		if e.Repo == checkout || e.Trying != nil && e.Trying.Repo == checkout {
			envs = append(envs, n)
		}
	}
	was := ""
	if trying != "" {
		was = o.paths.TryDir(checkout, trying)
	}
	if want == own {
		if was != "" {
			if err := unibox.RemoveTryWorktree(ctx, checkout, was); err != nil {
				return err
			}
		}
		for _, n := range envs {
			e := cfg.Envs[n]
			if e.Trying != nil {
				e.Repo, e.Files, e.Trying = e.Trying.Repo, e.Trying.Files, nil
				cfg.Envs[n] = e
			}
		}
		if err := o.saveConfig(cfg); err != nil {
			return err
		}
		fmt.Fprintf(o.output, "env(s) %s: back to your checkout %s\n", strings.Join(envs, ", "), tildePath(checkout))
		for _, n := range envs {
			for _, f := range cfg.Envs[n].Files {
				if _, err := os.Stat(f); err != nil {
					fmt.Fprintf(o.log, "env %s has no %s on your checkout's branch; unibox env rm %s forgets it\n", n, tildePath(f), n)
					break
				}
			}
		}
		return o.onEnvBranch(cmd, checkout, want, "")
	}
	dir := o.paths.TryDir(checkout, want)
	if err := unibox.AddTryWorktree(ctx, checkout, dir, want); err != nil {
		return err
	}
	if was != "" && was != dir {
		if err := unibox.RemoveTryWorktree(ctx, checkout, was); err != nil {
			return err
		}
	}
	for _, n := range envs {
		e := cfg.Envs[n]
		files := e.Files
		if e.Trying != nil {
			files = e.Trying.Files
		}
		e.Trying = &unibox.EnvTry{Branch: want, Repo: checkout, Files: files}
		e.Repo, e.Files = dir, unibox.Retarget(files, checkout, dir)
		cfg.Envs[n] = e
	}
	if err := o.saveConfig(cfg); err != nil {
		return err
	}
	fmt.Fprintf(o.output, "your checkout %s stays as it is; branch %s is tried in a worktree of unibox's, %s\n", tildePath(checkout), want, tildePath(dir))
	return o.onEnvBranch(cmd, dir, want, "unibox env branch --default goes back to your checkout")
}

// saveConfig writes config.yaml and takes it as the manager's.
func (o *options) saveConfig(cfg unibox.Config) error {
	if err := o.paths.SaveConfig(cfg); err != nil {
		return err
	}
	o.manager.Config = cfg
	return nil
}

func ownBranchMark(name, own, trying, main string) string {
	marks := []string{}
	if name == trying {
		marks = append(marks, "tried")
	}
	if name == own {
		marks = append(marks, "your checkout's")
	}
	if name == main {
		marks = append(marks, "default")
	}
	return strings.Join(marks, ", ")
}
