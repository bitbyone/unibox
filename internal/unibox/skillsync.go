package unibox

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tobola/unibox/internal/unibox/api"
)

// SkillMarker is the file unibox puts in each skill it copies into a
// sandbox: what has it is unibox's to replace and remove, and nothing
// else is - not sbx's links to its store, nor a kit's own skills.
const SkillMarker = ".unibox-skill"

// installedSkills are the skills a sandbox gets: installed, and found on
// the host.
func installedSkills(skills map[string]EnvSkill) []EnvSkill {
	out := []EnvSkill{}
	for _, name := range sortedKeys(skills) {
		if s := skills[name]; s.Install && s.Dir != "" {
			out = append(out, s)
		}
	}
	return out
}

// skillsArchive packs skills as a tar of <name>/..., each with its marker:
// regular files and directories alone, without a repository's .git, and
// with no time or owner, so the same skills pack the same.
func skillsArchive(skills []EnvSkill) ([]byte, error) {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, s := range skills {
		// A skill's directory is often a link, from a repository of
		// dotfiles; the links within it are left.
		root, err := filepath.EvalSymlinks(s.Dir)
		if err != nil {
			return nil, fmt.Errorf("skill %s: %w", s.Name, err)
		}
		err = archiveDir(w, root, s.Name)
		if err != nil {
			return nil, fmt.Errorf("skill %s: %w", s.Name, err)
		}
		marker := []byte(s.Where() + "\n")
		if err := w.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: s.Name + "/" + SkillMarker, Mode: 0o644, Size: int64(len(marker)), ModTime: time.Unix(0, 0)}); err != nil {
			return nil, err
		}
		if _, err := w.Write(marker); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// archiveDir packs a directory's files under name, or as they are for "".
func archiveDir(w *tar.Writer, root, name string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" || d.Name() == SkillMarker {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		name := path.Join(name, filepath.ToSlash(rel))
		if name == "." {
			return nil
		}
		switch {
		case d.IsDir():
			return w.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: 0o755, ModTime: time.Unix(0, 0)})
		case d.Type().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			mode := int64(0o644)
			if info.Mode().Perm()&0o111 != 0 {
				mode = 0o755
			}
			if err := w.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, Size: int64(len(b)), ModTime: time.Unix(0, 0)}); err != nil {
				return err
			}
			_, err = w.Write(b)
			return err
		}
		// A link may lead out of the directory, so it is left, as sbx does.
		return nil
	})
}

// sandboxAgents are the agents a sandbox runs, by unibox's names.
func sandboxAgents(b api.Sandbox) []string {
	out := slices.Collect(maps.Keys(b.Agents))
	if b.Agent != "" {
		out = append(out, b.Agent)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// skillsScript copies the skills on its input, a tar, into the skills
// directory of each agent of the sandbox: the first of its directories
// one already holding them, else the first unibox may write - one that is
// not a mount, as sbx mounts its store over an agent's own directory,
// read-only or, shared, over every sandbox. A skill of a name the
// directory has, not unibox's, is left and told. Every directory an agent
// unibox knows reads loses the skills of unibox's no longer installed.
// An agent reading a skill of the name elsewhere too is told. It says,
// line by line, "dir <agent> <directory>", "none <agent>", "taken
// <directory> <skill>" and "twice <agent> <directory>/<skill>".
func skillsScript(names []string, agents []string) string {
	var s strings.Builder
	s.WriteString(`set -e
names=` + Quote(" "+strings.Join(names, " ")+" ") + `
incoming="$HOME/.unibox/skills-incoming.$$"
rm -rf "$incoming"; mkdir -p "$incoming"
trap 'rm -rf "$incoming"' EXIT
tar -xf - -C "$incoming"
mounted() {
	[ -r /proc/self/mountinfo ] || return 1
	while read -r _ _ _ _ point _; do [ "$point" = "$1" ] && return 0; done < /proc/self/mountinfo
	return 1
}
writable() { [ -d "$1" ] && [ -w "$1" ] && ! mounted "$1"; }
filled=' '
fill() {
	for old in "$1"/*; do
		[ -f "$old/` + SkillMarker + `" ] || continue
		case "$names" in *" ${old##*/} "*) ;; *) rm -rf "$old" ;; esac
	done
	for n in $names; do
		if [ -e "$1/$n" ] || [ -L "$1/$n" ]; then
			if [ -L "$1/$n" ] || [ ! -f "$1/$n/` + SkillMarker + `" ]; then echo "taken $1 $n"; continue; fi
			rm -rf "$1/$n"
		fi
		cp -R "$incoming/$n" "$1/$n"
	done
}
twice() {
	for other in "$@"; do
		[ "$other" = "$chosen" ] && continue
		for n in $names; do
			if [ -e "$other/$n" ] && [ ! -f "$other/$n/` + SkillMarker + `" ]; then echo "twice $agent $other/$n"; fi
		done
	done
	return 0
}
deliver() {
	agent=$1; shift
	chosen=
	for d in "$@"; do
		case "$filled" in *" $d "*) chosen=$d; break ;; esac
	done
	if [ -z "$chosen" ]; then
		for d in "$@"; do
			mounted "$d" && continue
			mkdir -p "$d" 2>/dev/null || continue
			writable "$d" || continue
			fill "$d"; filled="$filled$d "; chosen=$d
			break
		done
	fi
	if [ -z "$chosen" ]; then echo "none $agent"; return 0; fi
	echo "dir $agent $chosen"
	twice "$@"
}
purge() {
	case "$filled" in *" $1 "*) return 0 ;; esac
	writable "$1" || return 0
	for old in "$1"/*; do [ -f "$old/` + SkillMarker + `" ] && rm -rf "$old"; done
	return 0
}
`)
	if len(names) > 0 {
		for _, id := range agents {
			a := FindAgent(id)
			if len(a.Skills) == 0 {
				fmt.Fprintf(&s, "echo %s\n", Quote("none "+id))
				continue
			}
			fmt.Fprintf(&s, "deliver %s", Quote(id))
			for _, d := range a.Skills {
				fmt.Fprintf(&s, " \"%s\"", d)
			}
			s.WriteString("\n")
		}
	}
	every := []string{}
	for _, a := range Agents {
		for _, d := range a.Skills {
			if !slices.Contains(every, d) {
				every = append(every, d)
			}
		}
	}
	for _, d := range every {
		fmt.Fprintf(&s, "purge \"%s\"\n", d)
	}
	return s.String()
}

// SkillsReport is what giving a sandbox its skills did: the directory
// each agent reads them from, the agents with none unibox may write, and
// the skills a directory has of another's.
type SkillsReport struct {
	Dirs  map[string]string
	None  []string
	Taken []string
	// Twice are the skills an agent reads also of another's, as
	// "<agent> <directory>/<skill>".
	Twice []string
}

// syncSkills gives a sandbox the skills its env installs, when they or
// its agents changed since it was last given them. A repository of skills
// unibox has no clone of is cloned first; one it cannot reach leaves the
// sandbox's skills as they are, told.
func (m *Manager) syncSkills(ctx context.Context, b *api.Sandbox, env Env) error {
	if len(env.Skills) == 0 && len(m.Config.Sandboxes[b.Name].Skills) == 0 && b.Skills == nil {
		return nil
	}
	if errs := m.FetchSkills(ctx, env, false); len(errs) > 0 {
		for _, err := range errs {
			fmt.Fprintf(m.Log, "%v; sandbox %s keeps the skills it has, and unibox skill update tries again\n", err, b.Name)
		}
		return nil
	}
	again, err := m.Config.LoadEnv(env.Name)
	if err == nil {
		env = again
	}
	all, err := m.Config.SandboxSkills(env, b.Name)
	if err != nil {
		return err
	}
	skills := installedSkills(all)
	if len(skills) == 0 && b.Skills == nil {
		return nil
	}
	archive, fingerprint, err := skillsFingerprint(*b, skills)
	if err != nil {
		return err
	}
	agents := sandboxAgents(*b)
	if b.Skills != nil && b.Skills.Fingerprint == fingerprint {
		return nil
	}
	m.progress("giving sandbox " + b.Name + " its skills")
	report, err := m.copySkills(ctx, b.Name, skills, agents, archive)
	if err != nil {
		return err
	}
	for _, t := range report.Taken {
		fmt.Fprintf(m.Log, "sandbox %s has a skill %s that is not unibox's, at %s - sbx's store or a kit names one so; unibox's is left out there\n", b.Name, filepath.Base(t), filepath.Dir(t))
	}
	for _, t := range report.Twice {
		agent, at, _ := strings.Cut(t, " ")
		fmt.Fprintf(m.Log, "%s in sandbox %s reads a skill %s of unibox's and another at %s - sbx's store or a kit names one so\n", agent, b.Name, filepath.Base(at), filepath.Dir(at))
	}
	if len(skills) > 0 {
		for _, a := range report.None {
			fmt.Fprintf(m.Log, "%s in sandbox %s gets no skills: unibox knows no directory of its skills it may write\n", a, b.Name)
		}
	}
	b.Skills = &api.SandboxSkills{Fingerprint: fingerprint, Dirs: report.Dirs, Missing: report.None}
	if len(skills) == 0 {
		b.Skills = nil
	}
	return nil
}

// skillsFingerprint is what a sandbox's skills are to be: the skills its
// env installs, packed, and its agents.
func skillsFingerprint(b api.Sandbox, skills []EnvSkill) ([]byte, string, error) {
	archive, err := skillsArchive(skills)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.New()
	sum.Write(archive)
	fmt.Fprintf(sum, "\x00%s", strings.Join(sandboxAgents(b), ","))
	return archive, hex.EncodeToString(sum.Sum(nil)), nil
}

// SkillsDrift says whether a sandbox's skills are not those its env
// installs now, as far as the host has them.
func (c Config) SkillsDrift(b api.Sandbox, env Env) bool {
	all, err := c.SandboxSkills(env, b.Name)
	if err != nil {
		return false
	}
	skills := installedSkills(all)
	if len(skills) == 0 {
		return b.Skills != nil
	}
	_, fingerprint, err := skillsFingerprint(b, skills)
	return err == nil && (b.Skills == nil || b.Skills.Fingerprint != fingerprint)
}

// copySkills runs skillsScript in a sandbox and reads what it says.
func (m *Manager) copySkills(ctx context.Context, sandbox string, skills []EnvSkill, agents []string, archive []byte) (SkillsReport, error) {
	names := []string{}
	for _, s := range skills {
		names = append(names, s.Name)
	}
	out, err := commandOutput(m.SBX.Exec(ctx, sandbox, Command{Args: []string{"sh", "-c", skillsScript(names, agents)}, Input: bytes.NewReader(archive)}))
	if err != nil {
		return SkillsReport{}, fmt.Errorf("could not give sandbox %s its skills: %w", sandbox, err)
	}
	r := SkillsReport{Dirs: map[string]string{}}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.SplitN(strings.TrimSpace(line), " ", 3)
		switch {
		case len(f) == 3 && f[0] == "dir":
			r.Dirs[f[1]] = f[2]
		case len(f) == 2 && f[0] == "none":
			r.None = append(r.None, f[1])
		case len(f) == 3 && f[0] == "taken":
			r.Taken = append(r.Taken, f[1]+"/"+f[2])
		case len(f) == 3 && f[0] == "twice":
			r.Twice = append(r.Twice, f[1]+" "+f[2])
		}
	}
	return r, nil
}

// SyncedSkills is a sandbox given its env's skills by SyncSkills, or why
// not.
type SyncedSkills struct {
	Sandbox string
	Err     error
}

// SyncSkills gives the running sandboxes of the envs their skills now, as
// a change of them is wanted at once; a stopped sandbox gets them when it
// next starts, and one busy being prepared is left to its next start. An
// agent running there may need starting again to read them.
func (m *Manager) SyncSkills(ctx context.Context, envs []string) []SyncedSkills {
	return m.syncSkillsOf(ctx, func(b api.Sandbox) bool { return slices.Contains(envs, b.Env) })
}

// SyncSandboxSkills gives one sandbox its skills now, as SyncSkills does
// the sandboxes of envs.
func (m *Manager) SyncSandboxSkills(ctx context.Context, sandbox string) []SyncedSkills {
	return m.syncSkillsOf(ctx, func(b api.Sandbox) bool { return b.Name == sandbox })
}

func (m *Manager) syncSkillsOf(ctx context.Context, which func(api.Sandbox) bool) []SyncedSkills {
	s, err := m.Paths.ReadState()
	if err != nil {
		return []SyncedSkills{{Err: err}}
	}
	boxes, err := m.SBX.List(ctx)
	if err != nil {
		return []SyncedSkills{{Err: err}}
	}
	out := []SyncedSkills{}
	for _, name := range sortedKeys(s.Sandboxes) {
		b := s.Sandboxes[name]
		if !which(b) || !slices.ContainsFunc(boxes, func(v Box) bool { return v.Name == name && v.State == "running" }) {
			continue
		}
		guard, err := m.guard(name)
		if err != nil {
			out = append(out, SyncedSkills{name, fmt.Errorf("sandbox %s is busy; it gets its skills when it next starts", name)})
			continue
		}
		err = m.syncSandboxSkills(ctx, name)
		guard.Close()
		out = append(out, SyncedSkills{name, err})
	}
	return out
}

func (m *Manager) syncSandboxSkills(ctx context.Context, name string) error {
	b, err := m.sandbox(name)
	if err != nil {
		return err
	}
	env, err := m.Config.LoadEnv(b.Env)
	if err != nil {
		return err
	}
	was := b.Skills
	if err := m.syncSkills(ctx, &b, env); err != nil {
		return err
	}
	if was == b.Skills {
		return nil
	}
	return m.Paths.State(func(s *State) error {
		box, ok := s.Sandboxes[name]
		if !ok {
			return nil
		}
		box.Skills = b.Skills
		s.Sandboxes[name] = box
		return nil
	})
}

// skillArgs are what an agent is started with to read the skills unibox
// gave it from where it put them.
func skillArgs(b api.Sandbox, a Agent) []string {
	if b.Skills == nil || a.SkillArgs == nil {
		return nil
	}
	if dir := b.Skills.Dirs[a.ID]; dir != "" {
		return a.SkillArgs(dir)
	}
	return nil
}
