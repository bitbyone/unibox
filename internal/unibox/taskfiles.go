package unibox

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tobola/unibox/internal/unibox/api"
)

// copyFiles gives a task's directory the files of a directory of the
// host: what its session is to have beside its repositories, such as
// skills of its own, which an agent reads from where it starts. They go
// with the task. One named as a repository of it is refused, as a clone
// holds the forge's files alone.
func (m *Manager) copyFiles(ctx context.Context, sandbox string, t api.Task, dir string) error {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("the task's files: %w", err)
	}
	for _, r := range t.Repositories {
		if _, err := os.Lstat(filepath.Join(root, r.Name)); err == nil {
			return fmt.Errorf("the task's files have a %s, which is a repository of the task", r.Name)
		}
	}
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	if err := archiveDir(w, root, ""); err != nil {
		return fmt.Errorf("the task's files: %w", err)
	}
	if err := w.Close(); err != nil {
		return err
	}
	if err := runLogged(m.SBX.Exec(ctx, sandbox, Command{Args: []string{"tar", "-xf", "-", "-C", t.Directory}, Input: &buf}), m.Log); err != nil {
		return fmt.Errorf("could not give task %s its files: %w", t.Name(), err)
	}
	return nil
}
