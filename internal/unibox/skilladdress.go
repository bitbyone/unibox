package unibox

import (
	"context"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
)

// A skill is most often found as a forge's page of its directory - GitHub's
// https://github.com/OWNER/REPO/tree/REF/DIR, or GitLab's
// https://HOST/GROUP/REPO/-/tree/REF/DIR - so such an address says the
// repository, its ref and the directory at once, as --ref and --path would.

// TreeAddress reads a forge's address of a directory, or of a file in one
// (blob, as a SKILL.md's page), into the repository to clone, the ref and
// the directory. A ref holding a slash is told apart from the directory by
// the refs the repository has; one it cannot ask is taken to be the first
// part. ok is false for any other address.
func TreeAddress(ctx context.Context, source string) (repo, ref, dir string, ok bool) {
	repo, parts, blob, ok := treeParts(source)
	if !ok {
		return "", "", "", false
	}
	var refs []string
	if len(parts) > 2 {
		if out, err := git(ctx, os.TempDir(), "ls-remote", "--heads", "--tags", repo); err == nil {
			for _, l := range strings.Split(out, "\n") {
				if _, name, found := strings.Cut(l, "\t"); found {
					refs = append(refs, strings.TrimPrefix(strings.TrimPrefix(name, "refs/heads/"), "refs/tags/"))
				}
			}
		}
	}
	ref, dir = splitTreeRef(parts, refs)
	if blob {
		if dir = path.Dir(dir); dir == "." {
			dir = ""
		}
	}
	return repo, ref, dir, true
}

// IsTreeAddress says whether source is a forge's address of a directory,
// asking nothing of the forge.
func IsTreeAddress(source string) bool {
	_, _, _, ok := treeParts(source)
	return ok
}

// treeParts splits a forge's address of a directory into the repository
// and what follows tree/ or blob/, part by part.
func treeParts(source string) (repo string, parts []string, blob, ok bool) {
	u, err := url.Parse(source)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return "", nil, false, false
	}
	p := strings.Trim(u.Path, "/")
	for _, sep := range []string{"/-/tree/", "/-/blob/", "/tree/", "/blob/"} {
		before, after, found := strings.Cut(p, sep)
		if !found || before == "" || after == "" {
			continue
		}
		u.Path, u.RawQuery, u.Fragment = "/"+before, "", ""
		return u.String(), strings.Split(after, "/"), strings.HasSuffix(sep, "blob/"), true
	}
	return "", nil, false, false
}

// splitTreeRef takes the longest leading parts that name one of refs as
// the ref, else the first part, and the rest as the directory.
func splitTreeRef(parts, refs []string) (ref, dir string) {
	n := 1
	for i := len(parts); i > 1; i-- {
		if candidate := strings.Join(parts[:i], "/"); slices.Contains(refs, candidate) {
			n = i
			break
		}
	}
	return strings.Join(parts[:n], "/"), strings.Join(parts[n:], "/")
}
