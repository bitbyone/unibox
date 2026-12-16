package unibox

import (
	"encoding/base64"
	"fmt"
	"path"
	"strings"

	"github.com/tobola/unibox/internal/unibox/api"
)

func writeGuest(file string, data []byte, mode string) string {
	return "mkdir -p " + Quote(path.Dir(file)) + "\nprintf %s " + Quote(base64.StdEncoding.EncodeToString(data)) + " | base64 -d > " + Quote(file) + "\nchmod " + mode + " " + Quote(file) + "\n"
}

func prepareScript(t api.Task) string {
	var b strings.Builder
	b.WriteString("set -eu\nexport GIT_TERMINAL_PROMPT=0\nmkdir -p " + Quote(t.Directory) + "\n")
	for _, r := range t.Repositories {
		dir := path.Join(t.Directory, r.Name)
		if r.Mounted {
			b.WriteString(mountedScript(t, r))
			continue
		}
		name, email, _ := AuthorParts(r.Author)
		fmt.Fprintf(&b, "url=%s\nbranch=%s\nbase=%s\ndir=%s\n", Quote(r.URL), Quote(r.Branch), Quote(r.Base), Quote(dir))
		// A forge that redirects the URL - GitLab's without .git - has git
		// warn on every request; the first one finds where it leads, and
		// the rest go there.
		b.WriteString(`given=$url
errs="$dir.unibox-ls-remote"
refs=$(git ls-remote --symref "$url" HEAD "refs/heads/$branch" ${base:+"refs/heads/$base"} 2>"$errs") || true
grep -v '^warning: redirecting to ' "$errs" >&2 || true
moved=$(sed -n 's/^warning: redirecting to //p' "$errs" | head -n 1)
rm -f "$errs"
[ -z "$moved" ] || url=${moved%/}
tip=$(printf '%s\n' "$refs" | awk -v ref="refs/heads/$branch" '$2 == ref {print $1}')
head=$(printf '%s\n' "$refs" | sed -n 's|^ref: refs/heads/\(.*\)	HEAD$|\1|p')
headtip=$(printf '%s\n' "$refs" | awk '$2 == "HEAD" {print $1}')
# No branch is the forge's default one, and a base of HEAD starts there.
if [ -z "$branch" ]; then
  [ -n "$head" ] || { echo "$given names no default branch; give the task a branch of it" >&2; exit 4; }
  branch=$head tip=$headtip
fi
fromhead=
if [ "$base" = HEAD ]; then
  base=$head fromhead=1
fi
# A branch the forge lacks is the task's alone when it has a base: made in
# the sandbox from it, and pushed by nobody but the agent.
basetip=
if [ -z "$tip" ] && [ -n "$base" ]; then
  basetip=$(printf '%s\n' "$refs" | awk -v ref="refs/heads/$base" '$2 == ref {print $1}')
  [ -z "$fromhead" ] || basetip=$headtip
  [ -n "$basetip" ] || { echo "$given has neither branch $branch nor $base to make it from${head:+ (its default branch is $head)}" >&2; exit 4; }
fi
[ -n "$tip" ] || [ -n "$basetip" ] || { echo "$given has no branch $branch${head:+ (its default branch is $head)}; push it first, or name a branch it has - for a repository of the env's index, its ref" >&2; exit 4; }
if [ ! -d "$dir" ]; then
  tmp="$dir.unibox-clone"
  [ ! -e "$tmp" ] || { echo 'incomplete clone remains; inspect it in unibox sandbox shell and remove it before retrying' >&2; exit 4; }
  if [ -n "$tip" ]; then
    git clone --filter=blob:none --single-branch --branch "$branch" -- "$url" "$tmp"
  else
    git clone --filter=blob:none --single-branch --branch "$base" -- "$url" "$tmp"
    git -C "$tmp" switch --quiet -c "$branch"
  fi
  # The clone knows the forge's default, as a branch switched from it is
  # then told apart from it.
  [ -z "$head" ] || git -C "$tmp" remote set-head origin "$head" >/dev/null 2>&1 || true
  mv "$tmp" "$dir"
elif [ -z "$tip" ]; then
  # The task's own branch, not on the forge: it is what the task has.
  [ -d "$dir/.git" ] || { echo 'task directory is not a clone; inspect it in unibox sandbox shell' >&2; exit 4; }
  [ "$(git -C "$dir" symbolic-ref --short HEAD)" = "$branch" ] || { echo 'task branch changed; restore it in unibox sandbox shell' >&2; exit 4; }
else
  [ -d "$dir/.git" ] || { echo 'task directory is not a clone; inspect it in unibox sandbox shell' >&2; exit 4; }
  origin=$(git -C "$dir" remote get-url origin)
  [ "$origin" = "$url" ] || [ "$origin" = "$given" ] || { echo 'task origin changed; inspect it in unibox sandbox shell' >&2; exit 4; }
  [ "$(git -C "$dir" symbolic-ref --short HEAD)" = "$branch" ] || { echo 'task branch changed; restore it in unibox sandbox shell' >&2; exit 4; }
  [ -z "$(git -C "$dir" status --porcelain --untracked-files=all)" ] || { echo 'task has local edits; finish them in unibox sandbox shell before preparing again' >&2; exit 4; }
  git -C "$dir" fetch origin "+refs/heads/$branch:refs/remotes/origin/$branch"
  git -C "$dir" merge-base --is-ancestor HEAD "refs/remotes/origin/$branch" || { echo 'task has unpushed or divergent commits; preserve them before continuing' >&2; exit 4; }
  git -C "$dir" merge --ff-only "refs/remotes/origin/$branch"
fi
`)
		fmt.Fprintf(&b, "git -C \"$dir\" config user.name %s\ngit -C \"$dir\" config user.email %s\n", Quote(name), Quote(email))
		b.WriteString("git -C \"$dir\" config push.default simple\n")
		hooks := path.Join(dir, ".git", "unibox-hooks")
		b.WriteString(writeGuest(path.Join(hooks, "commit-msg"), []byte(coAuthorHook()), "700"))
		fmt.Fprintf(&b, "git -C \"$dir\" config core.hooksPath %s\n", Quote(hooks))
	}
	return b.String()
}

// coAuthorHook keeps an agent's commits without a co-author of itself
// where the person's co_author says false. A session with co-authors off
// names its agent
// (UNIBOX_AGENT, as unibox's table calls it) and its co-author
// (UNIBOX_CO_AUTHOR); the hook takes out any co-author trailer of either
// name or address - agents add their own, codex and copilot whatever
// their settings say, in their own case. A commit of a session that names
// no agent, such as one made by hand in unibox sandbox shell or with
// co-authors on, is left as it is.
func coAuthorHook() string {
	return `#!/bin/sh
set -eu
[ -n "${UNIBOX_AGENT:-}" ] || exit 0
co="${UNIBOX_CO_AUTHOR:-}"
names="$UNIBOX_AGENT"
[ -z "$co" ] || names="$names|${co%% <*}"
# An agent may name itself otherwise - Claude by its model - at the
# same address, which is its too.
email=""
[ -z "$co" ] || email="<${co##*<}"
awk -v names="$names" -v email="$email" '
BEGIN { n = split(tolower(names), name, "|"); email = tolower(email) }
{
  line = tolower($0)
  for (i = 1; i <= n; i++) if (index(line, "co-authored-by: " name[i] " <") == 1) next
  if (email != "" && index(line, "co-authored-by: ") == 1 && index(line, email)) next
  # Blank lines wait for what follows, so none is left at the end where a
  # taken-out trailer was.
  if ($0 ~ /^[ \t]*$/) { blank = blank $0 "\n"; next }
  printf "%s", blank
  blank = ""
  print
}' "$1" > "$1.unibox"
cat "$1.unibox" > "$1"
rm -f "$1.unibox"
`
}

// A disconnected host process is not proof that its guest process ended.
const guestIdleScript = `set -eu
for f in /var/lib/unibox/runs/*; do
  [ -f "$f" ] || continue
  read -r pid born < "$f"
  now=$(awk '{print $22}' "/proc/$pid/stat" 2>/dev/null || true)
  if [ -n "$now" ] && [ "$now" = "$born" ]; then
    echo 'a guest session is still running; inspect it with unibox sandbox shell' >&2
    exit 4
  fi
done
`

// safeToRemoveScript checks a task's clones for work only the sandbox has.
// It says what it checked, one line a repository, rather than letting git
// narrate: the fetch that learns every branch on the forge would otherwise
// list each of them as a new branch, which reads as if something changed.
func safeToRemoveScript(t api.Task) string {
	var b strings.Builder
	b.WriteString("set -eu\nexport GIT_TERMINAL_PROMPT=0\n")
	fmt.Fprintf(&b, "echo %s\n", Quote("checking task "+t.Name()+" for work not on the forge"))
	for _, r := range t.Repositories {
		b.WriteString(repoCheck(t, r))
	}
	// The work checked is git's. A repository there unibox does not hold -
	// one with no origin to have taken it from - has none of it on a
	// forge; anything else outside the repositories is told, as it goes
	// with the task, but holds back nothing. unibox's own - the socket's
	// mount point, the instructions it writes - is passed over.
	b.WriteString("if [ -d " + Quote(t.Directory) + " ]; then\nfor entry in " + Quote(t.Directory) + "/* " + Quote(t.Directory) + "/.[!.]* " + Quote(t.Directory) + "/..?*; do\n[ -e \"$entry\" ] || [ -L \"$entry\" ] || continue\ncase \"$entry\" in\n")
	for _, r := range t.Repositories {
		b.WriteString(Quote(path.Join(t.Directory, r.Name)) + " ) ;;\n")
	}
	b.WriteString(Quote(path.Join(t.Directory, ".unibox")) + " | " + Quote(path.Join(t.Directory, "CLAUDE.md")) + " ) ;;\n")
	b.WriteString(Quote(path.Join(t.Directory, "AGENTS.md")) + " ) head -n 1 \"$entry\" | grep -qF " + Quote(instructionsMark) + " || echo '  note: AGENTS.md is not the one unibox writes, and goes with the task' ;;\n")
	b.WriteString("*) if [ -e \"$entry/.git\" ]; then echo \"${entry##*/}: a repository unibox does not hold, whose work it cannot check; push it and take it out, or remove it\" >&2; exit 4; fi\n   echo \"  note: ${entry##*/} is outside the task's repositories, and goes with the task\" ;;\nesac\ndone\nfi\n")
	return b.String()
}

// repoCheck checks one repository of a task for work only the sandbox has.
func repoCheck(t api.Task, r api.Repository) string {
	dir := path.Join(t.Directory, r.Name)
	if r.Mounted {
		return fmt.Sprintf("echo %s\n", Quote("  "+r.Name+": mounted from "+r.HostPath+"; its work is on the host"))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "dir=%s\nname=%s\n", Quote(dir), Quote(r.Name))
	b.WriteString(`if [ -d "$dir" ]; then
  [ -d "$dir/.git" ] || { echo "$name: an incomplete clone; inspect it before removing" >&2; exit 4; }
  [ -z "$(git -C "$dir" status --porcelain --untracked-files=all)" ] || { echo "$name: uncommitted files; commit and push before removing" >&2; exit 4; }
  git -C "$dir" fetch -q origin '+refs/heads/*:refs/remotes/origin/*' || { echo "$name: cannot fetch from the forge to compare; check its access and retry" >&2; exit 4; }
  [ -z "$(git -C "$dir" rev-list --branches HEAD --not --remotes=origin)" ] || { echo "$name: unpushed commits; push them before removing" >&2; exit 4; }
  [ -z "$(git -C "$dir" stash list)" ] || { echo "$name: stashes; preserve them before removing" >&2; exit 4; }
  echo "  $name: clean, every commit on the forge, no stashes"
else
  echo "  $name: not cloned, nothing to keep"
fi
`)
	return b.String()
}

// codexSetup trusts every task directory and repository under /work in
// codex's config.toml, so codex does not ask whether to trust what unibox
// prepared. What unibox writes sits between markers, rewritten each time;
// the rest - the kit's and the user's - stays, and a directory it names
// already is left to it.
const codexSetup = `home="${CODEX_HOME:-$HOME/.codex}"
work="${UNIBOX_WORK:-/work}"
mkdir -p "$home"
cfg="$home/config.toml"
touch "$cfg"
awk '
/^# unibox:begin/ { skip = 1; next }
/^# unibox:end/ { skip = 0; next }
skip { next }
{ print }' "$cfg" > "$cfg.unibox"
{
  cat "$cfg.unibox"
  for d in "$work"/* "$work"/*/*; do
    [ -d "$d" ] || continue
    case "$d" in *.unibox-clone) continue ;; esac
    grep -qxF "[projects.\"$d\"]" "$cfg.unibox" && continue
    printf '[projects."%s"]\ntrust_level = "trusted"\n' "$d"
  done > "$cfg.tail"
  if [ -s "$cfg.tail" ]; then
    echo '# unibox:begin'
    cat "$cfg.tail"
    echo '# unibox:end'
  fi
} > "$cfg.new"
cat "$cfg.new" > "$cfg"
rm -f "$cfg.new" "$cfg.unibox" "$cfg.tail"
`

func sessionScript(id string, args []string) string {
	return sessionStart(id) + quoteArgs(args) + "\nexit $?\n"
}

// resumeScript is sessionScript for an agent that continues its last
// conversation in dir, by resumed, when the test had says it had one
// there, and starts afresh by args when it had none.
func resumeScript(id, dir, had, agent string, args, resumed []string) string {
	return sessionStart(id) + "dir=" + Quote(dir) + "\nif " + had + "; then\n" +
		"echo " + Quote("unibox: "+agent+" continues its last conversation here; unibox resume --new starts afresh") + " >&2\n" +
		quoteArgs(resumed) + "\nelse\n" + quoteArgs(args) + "\nfi\nexit $?\n"
}

// sessionStart records the session's process, gone with it.
func sessionStart(id string) string {
	return "set -u\nmkdir -p /var/lib/unibox/runs\nborn=$(awk '{print $22}' /proc/$$/stat)\nprintf '%s %s\\n' \"$$\" \"$born\" > " + Quote("/var/lib/unibox/runs/"+id) + "\ntrap " + Quote("rm -f "+Quote("/var/lib/unibox/runs/"+id)) + " EXIT\n"
}

func quoteArgs(args []string) string {
	s := ""
	for _, arg := range args {
		if before, after, ok := strings.Cut(arg, sessionArg); ok {
			s += Quote(before) + `"$session"` + Quote(after) + " "
			continue
		}
		s += Quote(arg) + " "
	}
	return s
}

// authorScript makes author, Name <email>, who commits in the sandbox are
// by, at every session: git's global user, for a repository the agent
// clones itself, and each of the task's, whose own would win, so a task
// made before the sandbox had an author takes it as well.
func authorScript(t api.Task, author string) string {
	name, email, _ := AuthorParts(author)
	var b strings.Builder
	b.WriteString("set -eu\n")
	fmt.Fprintf(&b, "git config --global user.name %s\ngit config --global user.email %s\n", Quote(name), Quote(email))
	for _, r := range t.Repositories {
		config := "git -C " + Quote(path.Join(t.Directory, r.Name)) + " config"
		if r.Mounted {
			config = "git config --file " + Quote(mountedDir(t, r)+"/gitconfig")
		}
		fmt.Fprintf(&b, "%s user.name %s\n%s user.email %s\n", config, Quote(name), config, Quote(email))
	}
	return b.String()
}

// mountedDir is where unibox keeps, in the guest, what a mounted repository
// of a task needs of git: its configuration and commit hook, outside the
// host's .git, which unibox does not write.
func mountedDir(t api.Task, r api.Repository) string {
	return "/var/lib/unibox/mounted/" + t.ID + "/" + r.Name
}

// mountedScript checks a mounted directory is in its place in the task,
// where the agent works, and gives git in the guest the author and
// co-author hook for it through an includeIf of the guest's global
// configuration - so commits made in the sandbox are the task's, and the
// host's .git/config is left as it is.
func mountedScript(t api.Task, r api.Repository) string {
	var b strings.Builder
	dir := path.Join(t.Directory, r.Name)
	fmt.Fprintf(&b, "dir=%s\n", Quote(dir))
	b.WriteString(`[ -d "$dir" ] || { echo "$dir is not mounted in the sandbox; prepare the task again" >&2; exit 4; }
`)
	own := mountedDir(t, r)
	// The repository's git directory records its worktrees on the host,
	// which the guest does not have; git's gc would take them for gone and
	// prune their records on the host.
	config := "[gc]\n\tworktreePruneExpire = never\n"
	if r.Author != "" {
		name, email, _ := AuthorParts(r.Author)
		config += fmt.Sprintf("[user]\n\tname = %s\n\temail = %s\n[core]\n\thooksPath = %s\n", name, email, own+"/hooks")
		b.WriteString(writeGuest(own+"/hooks/commit-msg", []byte(coAuthorHook()), "700"))
	}
	b.WriteString(writeGuest(own+"/gitconfig", []byte(config), "600"))
	b.WriteString(unsetIncludes(dir))
	fmt.Fprintf(&b, "git config --global --add %s %s\n", Quote(includeKey(dir)), Quote(own+"/gitconfig"))
	return b.String()
}

// includeKey is the guest's global include of a mounted repository's own
// configuration. Its pattern names the git directory itself: one ending
// in a slash takes a ** after it and matches only what is under .git.
func includeKey(dir string) string {
	return "includeIf.gitdir:" + dir + "/.git.path"
}

// unsetIncludes takes out the include of a mounted repository, and the one
// earlier versions wrote with a slash after .git, which matched nothing.
func unsetIncludes(dir string) string {
	var b strings.Builder
	for _, key := range []string{includeKey(dir), "includeIf.gitdir:" + dir + "/.git/.path"} {
		fmt.Fprintf(&b, "git config --global --unset-all %s >/dev/null 2>&1 || true\n", Quote(key))
	}
	return b.String()
}

// unmountedScript takes out of the guest what mountedScript put there for
// a task's mounted repositories, all of them or the ones going - git's include - and, run after the
// runtime unmounted them, refuses to go on while a mount point still holds
// anything: the task's directory is deleted next, and what a mount holds
// is the host's.
func unmountedScript(t api.Task) string {
	var b strings.Builder
	for _, r := range t.Repositories {
		if !r.Mounted {
			continue
		}
		dir := path.Join(t.Directory, r.Name)
		b.WriteString(unsetIncludes(dir))
		fmt.Fprintf(&b, "rm -rf %s\n", Quote(mountedDir(t, r)))
		fmt.Fprintf(&b, "dir=%s\n", Quote(dir))
		b.WriteString(`if [ -d "$dir" ] && [ -n "$(ls -A "$dir" 2>/dev/null)" ]; then echo "$dir is still mounted; the task is kept so nothing of the host is deleted" >&2; exit 4; fi
`)
	}
	if b.Len() > 0 {
		// The task's own directory goes once no repository of it is left.
		b.WriteString("rmdir " + Quote("/var/lib/unibox/mounted/"+t.ID) + " 2>/dev/null || true\n")
	}
	return b.String()
}

// setupScript readies a sandbox for unibox's tasks, as root: the kit's
// image need not have the directories unibox keeps tasks and runs in. Not
// recursive, as what is mounted under /work is the host's.
const setupScript = `set -eu
mkdir -p /work /var/lib/unibox/runs /var/lib/unibox/mounted
chown agent:agent /work /var/lib/unibox /var/lib/unibox/runs /var/lib/unibox/mounted
`
