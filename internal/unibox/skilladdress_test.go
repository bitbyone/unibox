package unibox

import (
	"context"
	"testing"
)

func TestAForgesPageOfADirectorySaysTheRepositoryRefAndPath(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ source, repo, ref, dir string }{
		{"https://github.com/rrezartprebreza/spring-boot-skills/tree/main/skills/spring-boot-4", "https://github.com/rrezartprebreza/spring-boot-skills", "main", "skills/spring-boot-4"},
		{"https://github.com/anthropics/skills/blob/main/skills/pdf/SKILL.md", "https://github.com/anthropics/skills", "main", "skills/pdf"},
		{"https://gitlab.example.com/group/sub/skills/-/tree/v2/review?ref_type=heads", "https://gitlab.example.com/group/sub/skills", "v2", "review"},
		{"https://github.com/anthropics/skills/tree/main", "https://github.com/anthropics/skills", "main", ""},
	} {
		repo, parts, blob, ok := treeParts(c.source)
		if !ok {
			t.Fatalf("%s is no tree", c.source)
		}
		ref, dir := splitTreeRef(parts, nil)
		if blob {
			dir = dir[:len(dir)-len("/SKILL.md")]
		}
		if repo != c.repo || ref != c.ref || dir != c.dir {
			t.Errorf("%s: %s %s %s", c.source, repo, ref, dir)
		}
	}
	for _, s := range []string{"https://github.com/anthropics/skills", "anthropics/skills", "git@github.com:a/b.git", "~/skills"} {
		if IsTreeAddress(s) {
			t.Errorf("%s taken for a tree", s)
		}
	}
	// A ref of a slash is told by the refs the repository has.
	if ref, dir := splitTreeRef([]string{"feature", "x", "skills", "pdf"}, []string{"main", "feature/x"}); ref != "feature/x" || dir != "skills/pdf" {
		t.Fatalf("%s %s", ref, dir)
	}
	// Blob of a file at the root names the root.
	if _, _, dir, ok := TreeAddress(context.Background(), "https://github.com/a/b/blob/main/SKILL.md"); !ok || dir != "" {
		t.Fatalf("%q", dir)
	}
}
