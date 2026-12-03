package unibox

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCopilotsModelsAreReadFromItsHelp(t *testing.T) {
	t.Parallel()
	help := "  `stream`: on or off\n    - \"on\"\n\n  `model`: AI model to use; Refer to `copilot help providers`.\n    - \"claude-haiku-5.5\"\n    - \"gpt-6-luna\"\n\n  `contextTier`: tier\n    - When unset, ...\n"
	if got := copilotModels(help); !slices.Equal(got, []string{"claude-haiku-5.5", "gpt-6-luna"}) {
		t.Fatalf("%q", got)
	}
}

func TestAnAgentsModelsAreAskedOnceAndKept(t *testing.T) {
	m, f := managerFixture(t)
	bin := t.TempDir()
	mustWriteExecutable(t, filepath.Join(bin, "copilot"), []byte("#!/bin/sh\nprintf '  `model`: x\\n    - \"claude-haiku-5.5\"\\n\\n'\n"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	_ = f
	if _, ok := m.Paths.CachedModels("dev", "copilot"); ok {
		t.Fatal("kept before asked")
	}
	got, err := m.LoadModels(context.Background(), "dev", "copilot")
	if err != nil || !slices.Equal(got.Models, []string{"claude-haiku-5.5"}) {
		t.Fatalf("%+v %v", got, err)
	}
	kept, ok := m.Paths.CachedModels("dev", "copilot")
	if !ok || !slices.Equal(kept.Models, got.Models) || kept.Stale() {
		t.Fatalf("%+v %v", kept, ok)
	}
	// claude's are its aliases, asked of nothing.
	if got, err := m.LoadModels(context.Background(), "dev", "claude"); err != nil || !slices.Contains(got.Models, "haiku") {
		t.Fatalf("%+v %v", got, err)
	}
}
