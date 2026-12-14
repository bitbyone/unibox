package unibox

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Skill is an agent skill - a directory with a SKILL.md - as a team or a
// person names it: from a git repository (URL, the directory Path in it,
// at Ref), from a directory of this machine (URL a path), or from one of
// the team's skill_sources by its name. Install says whether a sandbox of
// the env gets it; unsaid, a skill named is installed, and one a source
// merely offers is not. A person's entry may say only install, which
// switches a skill of the team's.
type Skill struct {
	URL         string `yaml:"url,omitempty" json:"url,omitempty"`
	Path        string `yaml:"path,omitempty" json:"path,omitempty"`
	Ref         string `yaml:"ref,omitempty" json:"ref,omitempty"`
	Source      string `yaml:"source,omitempty" json:"source,omitempty"`
	Install     *bool  `yaml:"install,omitempty" json:"install,omitempty"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
}

// SkillSource is a git repository of skills a team offers, every skill
// under Path in it one a person may install - a registry.
type SkillSource struct {
	URL         string `yaml:"url" json:"url"`
	Ref         string `yaml:"ref,omitempty" json:"ref,omitempty"`
	Path        string `yaml:"path,omitempty" json:"path,omitempty"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	// From is the layer that names it, as an env reads it.
	From string `yaml:"-" json:"from,omitempty"`
}

// EnvSkill is a skill as an env's sandboxes get it, every layer laid over
// the one beneath. Dir is the host directory with its SKILL.md, "" while
// its repository is not fetched yet or does not have it.
type EnvSkill struct {
	Name        string `json:"name"`
	URL         string `json:"url,omitempty"`
	Path        string `json:"path,omitempty"`
	Ref         string `json:"ref,omitempty"`
	Source      string `json:"source,omitempty"`
	Description string `json:"description,omitempty"`
	Install     bool   `json:"install"`
	// From is the layer that names it, FromRepo to FromYours, and
	// InstallFrom the one that says whether it is installed; Offered says
	// a source of the team's offers it, unnamed.
	From        string `json:"from,omitempty"`
	InstallFrom string `json:"install_from,omitempty"`
	Offered     bool   `json:"offered,omitempty"`
	Dir         string `json:"dir,omitempty"`
}

// Local says whether the skill is a directory of this machine rather than
// a repository's.
func (s EnvSkill) Local() bool { return localAddress(s.URL) }

// Local says whether the skill is a directory of this machine.
func (s Skill) Local() bool { return localAddress(s.URL) }

// localAddress says whether a skill's address is a directory of this
// machine: a path as a person writes it, or one unibox resolved.
func localAddress(u string) bool { return isPath(u) || filepath.IsAbs(u) }

// inEnvRepo resolves a path a team's file gives, relative to the file, as
// an sbxenv file names its kits: a directory of the env repository. One
// leading out of the repository is refused, so a team's file names
// nothing else of the machine; files in no repository are the person's
// own, and name what they like.
func inEnvRepo(file, p string) (string, error) {
	if path.IsAbs(p) || filepath.IsAbs(p) {
		return "", fmt.Errorf("path %s is no directory of the env repository; give it relative to %s", p, filepath.Base(file))
	}
	file, err := filepath.Abs(file)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(filepath.Dir(file), filepath.FromSlash(p))
	if top := RepoFile(file); top != "" {
		real := func(p string) string {
			if r, err := filepath.EvalSymlinks(p); err == nil {
				return r
			}
			return p
		}
		rel, err := filepath.Rel(real(filepath.Dir(top)), real(dir))
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("path %s leads out of the env repository; give a directory within it", p)
		}
	}
	return dir, nil
}

// teamPaths resolves what a team's file names by path alone - a skill, or
// a source of skills - to the directories of the env repository they are.
func teamPaths(file string, doc *teamDoc) (map[string]bool, error) {
	local := map[string]bool{}
	skills := map[string]Skill{}
	for name, s := range doc.Skills {
		if s.URL == "" && s.Source == "" && s.Path != "" {
			dir, err := inEnvRepo(file, s.Path)
			if err != nil {
				return nil, fmt.Errorf("skill %s: %w", name, err)
			}
			s.URL, s.Path = dir, ""
		}
		skills[name] = s
	}
	doc.Skills = skills
	sources := map[string]SkillSource{}
	for name, src := range doc.SkillSources {
		if src.URL == "" && src.Path != "" {
			dir, err := inEnvRepo(file, src.Path)
			if err != nil {
				return nil, fmt.Errorf("skill source %s: %w", name, err)
			}
			src.URL, src.Path, src.Ref = dir, "", ""
			local[name] = true
		}
		sources[name] = src
	}
	doc.SkillSources = sources
	return local, nil
}

// Where says where the skill comes from, as a person reads it.
func (s EnvSkill) Where() string {
	if s.URL == "" {
		return ""
	}
	where := s.URL
	if s.Path != "" {
		where += "//" + s.Path
	}
	if s.Ref != "" {
		where += "@" + s.Ref
	}
	return where
}

func yesNo(on bool) string { return map[bool]string{true: "yes", false: "no"}[on] }

func (s *Skill) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		// install alone, as a switch: pdf: yes.
		if on, ok := onOff(n.Value); ok {
			*s = Skill{Install: &on}
			return nil
		}
		*s = Skill{URL: n.Value}
		return nil
	case yaml.MappingNode:
	default:
		return fmt.Errorf("line %d: a skill is {url: ..., path: ..., install: yes}, or {source: ..., install: no}", n.Line)
	}
	*s = Skill{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if v.Kind != yaml.ScalarNode {
			return fmt.Errorf("line %d: %s is one value", v.Line, k.Value)
		}
		switch k.Value {
		case "url":
			s.URL = v.Value
		case "path":
			s.Path = v.Value
		case "ref":
			s.Ref = v.Value
		case "source":
			s.Source = v.Value
		case "description":
			s.Description = v.Value
		case "install":
			on, ok := onOff(v.Value)
			if !ok {
				return fmt.Errorf("line %d: a skill's install is yes or no", v.Line)
			}
			s.Install = &on
		default:
			return fmt.Errorf("line %d: a skill says url, path, ref, source, install and description, not %s", k.Line, k.Value)
		}
	}
	return nil
}

// MarshalYAML writes install as yes or no, as a person writes it.
func (s Skill) MarshalYAML() (any, error) {
	n := &yaml.Node{Kind: yaml.MappingNode}
	add := func(k, v string) {
		if v != "" {
			n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k}, &yaml.Node{Kind: yaml.ScalarNode, Value: v})
		}
	}
	add("url", s.URL)
	add("path", s.Path)
	add("ref", s.Ref)
	add("source", s.Source)
	if s.Install != nil {
		// Untagged, yes is written plain rather than quoted as a string.
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "install"}, &yaml.Node{Kind: yaml.ScalarNode, Value: yesNo(*s.Install)})
	}
	add("description", s.Description)
	return n, nil
}

// skillLocation checks where a layer says a skill is: a forge's address
// or a directory of this machine, and a path within it that stays there.
func skillLocation(url, p string) error {
	if p != "" && (path.IsAbs(p) || strings.HasPrefix(path.Clean(p), "..")) {
		return fmt.Errorf("path %s leaves the repository; give a directory within it", p)
	}
	if url == "" || isPath(url) || IsGitURL(url) {
		return nil
	}
	return fmt.Errorf("%s is no git address, such as https://host/group/skills.git or git@host:group/skills.git; or give a directory of this machine, starting with / or ~", url)
}

// layerSkills lays a layer's skills over those beneath: a field it says
// wins, one it leaves out is kept. sources are the team's skill_sources
// read so far, which an entry names by its source.
func layerSkills(out map[string]EnvSkill, layer map[string]Skill, sources map[string]SkillSource, from string) error {
	for _, name := range sortedKeys(layer) {
		s := layer[name]
		if err := ValidName(name); err != nil {
			return fmt.Errorf("skill %q: %w", name, err)
		}
		was, known := out[name]
		url, p, ref := s.URL, s.Path, s.Ref
		if s.Source != "" {
			src, ok := sources[s.Source]
			if !ok {
				return fmt.Errorf("skill %s names source %s, which no skill_sources: names", name, s.Source)
			}
			url, ref = src.URL, cmp.Or(ref, src.Ref)
			p = path.Join(src.Path, cmp.Or(p, name))
		}
		if err := skillLocation(url, p); err != nil {
			return fmt.Errorf("skill %s: %w", name, err)
		}
		if url == "" && !known {
			// A switch said for more envs than this skips an env without
			// the skill, as another env may have it; one said for this env
			// is kept, a source not yet fetched may offer it.
			if from == FromYoursAll || from == FromYoursEnvRepo {
				continue
			}
			if s.Install == nil {
				return fmt.Errorf("skill %s says neither where it is nor whether it is installed", name)
			}
		}
		if !known {
			was = EnvSkill{Name: name, From: from, Install: true, InstallFrom: from}
		}
		if url != "" {
			// Named anew, it is where this layer says, a person's copy of a
			// team's skill among them; one a source only offered is
			// installed once named, unless the layer says otherwise.
			if was.Offered && s.Install == nil {
				was.Install, was.InstallFrom = true, from
			}
			was.URL, was.Path, was.Ref, was.Source, was.Offered = url, p, ref, s.Source, false
			if !known || !IsYours(was.From) && IsYours(from) {
				was.From = from
			}
		}
		if s.Description != "" {
			was.Description = s.Description
		}
		if s.Install != nil {
			was.Install, was.InstallFrom = *s.Install, from
		}
		out[name] = was
	}
	return nil
}

// envSkills are an env's skills, each layer over the one before: the
// repository's unibox.yaml, the env's file's, the skills the team's
// sources offer that neither names, then the person's for every env, for
// every env of its repository and for this one. A source is read from its
// clone, so what it offers is known once it is fetched.
func (c Config) envSkills(ec EnvConfig) (map[string]EnvSkill, map[string]SkillSource, error) {
	p := c.paths
	out := map[string]EnvSkill{}
	sources := map[string]SkillSource{}
	sourceFrom := map[string]string{}
	localSource := map[string]bool{}
	err := readTeamFiles(ec.Files, func(name, from string, doc teamDoc) error {
		for _, k := range sortedKeys(doc.SkillSources) {
			src := doc.SkillSources[k]
			if src.URL == "" && src.Path == "" || isPath(src.URL) {
				return fmt.Errorf("%s: skill source %s needs the url of a git repository, or a path in the env repository", name, k)
			}
		}
		local, err := teamPaths(name, &doc)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		for _, k := range sortedKeys(doc.SkillSources) {
			src := doc.SkillSources[k]
			if err := ValidName(k); err != nil {
				return fmt.Errorf("%s: skill source %q: %w", name, k, err)
			}
			if err := skillLocation(src.URL, src.Path); err != nil {
				return fmt.Errorf("%s: skill source %s: %w", name, k, err)
			}
			src.From = from
			sources[k], sourceFrom[k], localSource[k] = src, from, local[k]
		}
		if err := layerSkills(out, doc.Skills, sources, from); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	// The person's sources, offered as the team's are: a repository of
	// theirs, or a directory of this machine.
	for _, layer := range c.yourLayers(ec) {
		for _, k := range sortedKeys(layer.SkillSources) {
			src := layer.SkillSources[k]
			if err := ValidName(k); err != nil {
				return nil, nil, fmt.Errorf("config.yaml: skill source %q: %w", k, err)
			}
			if src.URL == "" {
				return nil, nil, fmt.Errorf("config.yaml: skill source %s needs the url of a git repository, or a directory of this machine", k)
			}
			if err := skillLocation(src.URL, src.Path); err != nil {
				return nil, nil, fmt.Errorf("config.yaml: skill source %s: %w", k, err)
			}
			local := localAddress(src.URL)
			if local {
				dir, err := ExpandPath(src.URL)
				if err != nil {
					return nil, nil, err
				}
				src.URL, src.Ref = filepath.Join(dir, filepath.FromSlash(src.Path)), ""
				src.Path = ""
			}
			src.From = layer.from
			sources[k], sourceFrom[k], localSource[k] = src, layer.from, local
		}
	}
	for _, k := range sortedKeys(sources) {
		src := sources[k]
		root := src.URL
		if !localSource[k] {
			dir, err := p.SkillCloneDir(src.URL, src.Ref)
			if err != nil || !p.known() {
				continue
			}
			root = dir
		}
		if !isDir(root) {
			continue
		}
		for _, name := range findSkills(filepath.Join(root, filepath.FromSlash(src.Path))) {
			was, named := out[name]
			if named && was.URL != "" || ValidName(name) != nil {
				continue
			}
			s := EnvSkill{Name: name, URL: src.URL, Ref: src.Ref, Path: path.Join(src.Path, name), Source: k, From: sourceFrom[k], InstallFrom: sourceFrom[k], Offered: true}
			// A team's switch of it, said before it was found here, stands,
			// and names it: it is the team's pick, no longer an offer.
			if named {
				s.Install, s.InstallFrom, s.Description, s.Offered = was.Install, was.InstallFrom, was.Description, false
			}
			out[name] = s
		}
	}
	for _, layer := range c.yourLayers(ec) {
		if err := layerSkills(out, layer.Skills, sources, layer.from); err != nil {
			return nil, nil, fmt.Errorf("config.yaml: %w", err)
		}
	}
	for name, s := range out {
		s.Dir = p.skillDir(s)
		if s.Description == "" && s.Dir != "" {
			s.Description = SkillDescription(s.Dir)
		}
		out[name] = s
	}
	return out, sources, nil
}

// GlobalSkills are the person's skills for every env and what their
// sources for every env offer, as an env with nothing of its own has them.
func (c Config) GlobalSkills() (map[string]EnvSkill, error) {
	skills, _, err := c.envSkills(EnvConfig{})
	return skills, err
}

// GlobalSkillSources are the person's sources of skills for every env.
func (c Config) GlobalSkillSources() (map[string]SkillSource, error) {
	_, sources, err := c.envSkills(EnvConfig{})
	return sources, err
}

// SandboxSkills are the skills a sandbox gets or is offered: its env's,
// with what the person says for the sandbox alone over them.
func (c Config) SandboxSkills(env Env, sandbox string) (map[string]EnvSkill, error) {
	out := maps.Clone(env.Skills)
	own := c.Sandboxes[sandbox].Skills
	if len(own) == 0 {
		return out, nil
	}
	if out == nil {
		out = map[string]EnvSkill{}
	}
	if err := layerSkills(out, own, env.SkillSources, FromYoursSandbox); err != nil {
		return nil, fmt.Errorf("config.yaml: sandbox %s: %w", sandbox, err)
	}
	for name, s := range out {
		if s.Dir == "" && s.URL != "" {
			s.Dir = c.paths.skillDir(s)
			if s.Description == "" && s.Dir != "" {
				s.Description = SkillDescription(s.Dir)
			}
			out[name] = s
		}
	}
	return out, nil
}

// known says whether the paths are unibox's, rather than a configuration
// read with none, whose clones are nowhere.
func (p Paths) known() bool { return p.Data != "" || p.Config != "" }

// SkillsDir is where unibox clones the repositories skills come from,
// apart from the person's own skills where there is no data directory.
func (p Paths) SkillsDir() string {
	if p.Data == "" {
		return filepath.Join(p.Config, "skill-repos")
	}
	return filepath.Join(p.Data, "skills")
}

// OwnSkillsDir is where the skills a person writes with unibox are kept.
func (p Paths) OwnSkillsDir() string { return filepath.Join(p.Config, "skills") }

// SkillCloneDir is where the repository at address is cloned for skills at
// ref: <skills>/<host>/<path>/@<ref>, a ref of its own apart, as envs may
// pin one repository at different refs.
func (p Paths) SkillCloneDir(address, ref string) (string, error) {
	host, repo, err := addressParts(address)
	if err != nil {
		return "", err
	}
	parts := append([]string{p.SkillsDir(), host}, strings.Split(repo, "/")...)
	for _, part := range parts[1:] {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `\:*?"<>|`) {
			return "", fmt.Errorf("%s names no repository unibox can keep", address)
		}
	}
	at := "@" + cmp.Or(ref, "default")
	return filepath.Join(append(parts, strings.ReplaceAll(url.PathEscape(at), "%", "_"))...), nil
}

// skillDir is the host directory of a skill, with its SKILL.md; "" while
// there is none.
func (p Paths) skillDir(s EnvSkill) string {
	if s.URL == "" {
		return ""
	}
	root := ""
	if s.Local() {
		dir, err := ExpandPath(s.URL)
		if err != nil {
			return ""
		}
		root = dir
	} else {
		dir, err := p.SkillCloneDir(s.URL, s.Ref)
		if err != nil || !p.known() {
			return ""
		}
		root = dir
	}
	if s.Path != "" {
		dir := filepath.Join(root, filepath.FromSlash(s.Path))
		if hasSkill(dir) {
			return dir
		}
		return ""
	}
	return findSkill(root, s.Name)
}

func hasSkill(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "SKILL.md"))
	return err == nil && info.Mode().IsRegular()
}

// findSkill finds a skill of a repository by its name, where no path says
// where it is: a directory of its name at the top, under skills/, or
// anywhere deeper; else the repository itself, when it is one skill.
func findSkill(root, name string) string {
	for _, dir := range []string{filepath.Join(root, name), filepath.Join(root, "skills", name)} {
		if hasSkill(dir) {
			return dir
		}
	}
	found := ""
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if d.Name() == ".git" || d.Name() == "node_modules" {
			return filepath.SkipDir
		}
		if d.Name() == name && hasSkill(p) {
			found = p
			return filepath.SkipAll
		}
		return nil
	})
	if found != "" {
		return found
	}
	if hasSkill(root) {
		return root
	}
	return ""
}

// findSkills names the skills under a directory: each directory with a
// SKILL.md, by its name, not looked into further.
func findSkills(root string) []string {
	out := []string{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if d.Name() == ".git" || d.Name() == "node_modules" {
			return filepath.SkipDir
		}
		if p != root && hasSkill(p) {
			out = append(out, d.Name())
			return filepath.SkipDir
		}
		return nil
	})
	slices.Sort(out)
	return slices.Compact(out)
}

// SkillDescription is the description a skill's SKILL.md gives itself in
// its front matter, on one line; "" when it gives none.
func SkillDescription(dir string) string {
	f, err := os.Open(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, 64<<10))
	if !sc.Scan() || strings.TrimSpace(sc.Text()) != "---" {
		return ""
	}
	front := []string{}
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "---" {
			break
		}
		front = append(front, sc.Text())
	}
	var meta struct {
		Description string `yaml:"description"`
	}
	if yaml.Unmarshal([]byte(strings.Join(front, "\n")), &meta) != nil {
		return ""
	}
	return strings.Join(strings.Fields(meta.Description), " ")
}

// FetchSkills clones the repositories an env's skills and the team's
// sources come from where unibox has no clone yet, and with pull fetches
// those it has and moves them to their ref. git runs as the person's own,
// asking nothing. It says which repositories it could not reach, and goes
// on with the others.
func (m *Manager) FetchSkills(ctx context.Context, env Env, pull bool) []error {
	type repo struct{ url, ref string }
	repos := map[repo]bool{}
	for _, s := range env.Skills {
		if s.URL != "" && !s.Local() && (s.Install || pull) {
			repos[repo{s.URL, s.Ref}] = true
		}
	}
	for _, src := range env.SkillSources {
		if !localAddress(src.URL) {
			repos[repo{src.URL, src.Ref}] = true
		}
	}
	errs := []error{}
	for _, r := range slices.SortedFunc(maps.Keys(repos), func(a, b repo) int { return cmp.Or(strings.Compare(a.url, b.url), strings.Compare(a.ref, b.ref)) }) {
		if _, err := m.Paths.fetchSkillRepo(ctx, r.url, r.ref, pull); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// fetchSkillRepo clones a repository of skills, or with pull fetches the
// clone there is, and puts it on its ref: a branch of the remote's as it
// is there, else a tag or a commit, else the remote's default branch. The
// clone is unibox's alone, so it is moved, never merged.
func (p Paths) fetchSkillRepo(ctx context.Context, address, ref string, pull bool) (string, error) {
	dir, err := p.SkillCloneDir(address, ref)
	if err != nil {
		return "", err
	}
	if isDir(filepath.Join(dir, ".git")) {
		if !pull {
			return dir, nil
		}
		if err := runQuiet(userGit(ctx, false, "-C", dir, "fetch", "--quiet", "--tags", "--force", "origin")); err != nil {
			return dir, fmt.Errorf("skills of %s: git could not fetch it: %w", address, err)
		}
	} else {
		_ = os.RemoveAll(dir)
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return "", err
		}
		if err := runQuiet(userGit(ctx, false, "clone", "--quiet", "--no-checkout", "-c", "core.autocrlf=false", "--", address, dir)); err != nil {
			_ = os.RemoveAll(dir)
			return "", fmt.Errorf("skills of %s: git could not clone it; check the address and that you can reach it: %w", address, err)
		}
	}
	target, err := skillTarget(ctx, dir, ref)
	if err != nil {
		return dir, fmt.Errorf("skills of %s: %w", address, err)
	}
	if _, err := gitOutput(ctx, dir, "checkout", "--quiet", "--force", "--detach", target); err != nil {
		return dir, fmt.Errorf("skills of %s: git could not check out %s: %w", address, cmp.Or(ref, "its default branch"), err)
	}
	return dir, nil
}

// skillTarget is the commit a clone of skills is to be on: its ref as the
// remote has it.
func skillTarget(ctx context.Context, dir, ref string) (string, error) {
	if ref == "" {
		if _, err := gitOutput(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
			return "refs/remotes/origin/HEAD", nil
		}
		ref = DefaultBranch(ctx, dir)
		if ref == "" {
			return "", fmt.Errorf("its remote names no default branch; give the skill a ref")
		}
	}
	for _, r := range []string{"refs/remotes/origin/" + ref, "refs/tags/" + ref, ref} {
		if _, err := gitOutput(ctx, dir, "rev-parse", "--verify", "--quiet", r+"^{commit}"); err == nil {
			return r, nil
		}
	}
	return "", fmt.Errorf("its remote has no %s", ref)
}

// SkillsBehind fetches a clone of skills and says how many commits its
// ref has that the clone is not on yet.
func SkillsBehind(ctx context.Context, dir, ref string) (int, error) {
	if err := runQuiet(userGit(ctx, false, "-C", dir, "fetch", "--quiet", "--tags", "--force", "origin")); err != nil {
		return 0, fmt.Errorf("could not reach its remote: %w", err)
	}
	target, err := skillTarget(ctx, dir, ref)
	if err != nil {
		return 0, err
	}
	count, err := gitOutput(ctx, dir, "rev-list", "--count", "HEAD.."+target)
	if err != nil {
		return 0, err
	}
	n := 0
	_, err = fmt.Sscan(count, &n)
	return n, err
}

// SkillClones are the clones of skills the person's envs use, each with
// its ref, for the check of what is newer.
func (m *Manager) SkillClones() map[string]string {
	out := map[string]string{}
	for name := range m.Config.Envs {
		env, err := m.Config.LoadEnv(name)
		if err != nil {
			continue
		}
		add := func(address, ref string) {
			if dir, err := m.Paths.SkillCloneDir(address, ref); err == nil && isDir(filepath.Join(dir, ".git")) {
				out[dir] = ref
			}
		}
		for _, s := range env.Skills {
			if s.URL != "" && !s.Local() {
				add(s.URL, s.Ref)
			}
		}
		for _, src := range env.SkillSources {
			if !localAddress(src.URL) {
				add(src.URL, src.Ref)
			}
		}
	}
	return out
}

// HostSkill is a skill an agent on this machine has, which a person may
// take into unibox.
type HostSkill struct {
	Name        string `json:"name"`
	Dir         string `json:"dir"`
	Agent       string `json:"agent"`
	Description string `json:"description,omitempty"`
}

// hostSkillDirs are where agents on this machine keep the person's skills,
// as sbx skills import reads them, and codex's own; the first copy of a
// skill is the one taken.
func hostSkillDirs() [][2]string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	config := cmp.Or(os.Getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config"))
	return [][2]string{
		{"agents", filepath.Join(home, ".agents", "skills")},
		{"claude", filepath.Join(home, ".claude", "skills")},
		{"opencode", filepath.Join(config, "opencode", "skills")},
		{"copilot", filepath.Join(cmp.Or(os.Getenv("COPILOT_HOME"), filepath.Join(home, ".copilot")), "skills")},
		{"codex", filepath.Join(cmp.Or(os.Getenv("CODEX_HOME"), filepath.Join(home, ".codex")), "skills")},
		{"cursor", filepath.Join(home, ".cursor", "skills")},
		{"factory", filepath.Join(home, ".factory", "skills")},
	}
}

// HostSkills are the skills the agents on this machine have, by name.
func HostSkills() []HostSkill {
	out := []HostSkill{}
	seen := map[string]bool{}
	for _, d := range hostSkillDirs() {
		entries, err := os.ReadDir(d[1])
		if err != nil {
			continue
		}
		for _, e := range entries {
			dir := filepath.Join(d[1], e.Name())
			if seen[e.Name()] || strings.HasPrefix(e.Name(), ".") || !hasSkill(dir) {
				continue
			}
			seen[e.Name()] = true
			out = append(out, HostSkill{Name: e.Name(), Dir: dir, Agent: d[0], Description: SkillDescription(dir)})
		}
	}
	slices.SortFunc(out, func(a, b HostSkill) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// skillTemplate is the SKILL.md unibox skill new starts a skill with.
const skillTemplate = `---
name: %s
description: What the skill does and when an agent should use it, in a sentence or two.
---

# %s

Instructions the agent follows when it uses the skill.
`

// NewSkill writes a skill of the person's own to begin with, in
// OwnSkillsDir, and gives its directory.
func (p Paths) NewSkill(name string) (string, error) {
	if err := ValidName(name); err != nil {
		return "", err
	}
	dir := filepath.Join(p.OwnSkillsDir(), name)
	if _, err := os.Stat(dir); err == nil {
		return "", fmt.Errorf("%s exists already; unibox skill edit %s edits it", dir, name)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, os.WriteFile(filepath.Join(dir, "SKILL.md"), fmt.Appendf(nil, skillTemplate, name, name), 0o644)
}

// CopySkill copies a skill's directory to the person's own skills, to
// change it there, and gives the copy's directory.
func (p Paths) CopySkill(name, from string) (string, error) {
	dir := filepath.Join(p.OwnSkillsDir(), name)
	if _, err := os.Stat(dir); err == nil {
		return "", fmt.Errorf("%s exists already; take it out, or edit it with unibox skill edit %s", dir, name)
	}
	// A skill's directory is often a link, from a repository of dotfiles.
	from, err := filepath.EvalSymlinks(from)
	if err != nil {
		return "", err
	}
	err = filepath.WalkDir(from, func(src string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, src)
		if d.Name() == ".git" || d.Name() == SkillMarker {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		dst := filepath.Join(dir, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(dst, 0o755)
		case d.Type().IsRegular():
			b, err := os.ReadFile(src)
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			return os.WriteFile(dst, b, info.Mode().Perm())
		}
		return nil
	})
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// updateSkills changes the person's skills in config.yaml in the scope s
// says, and checks every env's skills still read.
func (m *Manager) updateSkills(s Scope, change func(skills map[string]Skill, sources map[string]SkillSource) error) error {
	lock, err := LockFile(filepath.Join(m.Paths.Config, "config.lock"), false, true)
	if err != nil {
		return err
	}
	defer lock.Close()
	c, err := m.Paths.LoadConfig()
	if err != nil {
		return err
	}
	c.Envs = maps.Clone(c.Envs)
	c.EnvRepos = maps.Clone(c.EnvRepos)
	skills, sources, key := c.Skills, c.SkillSources, ""
	if s.Env != "" {
		ec, ok := c.Envs[s.Env]
		if !ok {
			return Fail(4, "env_not_found", "there is no env %s; unibox env ls lists them", s.Env)
		}
		skills, sources = ec.Skills, ec.SkillSources
		if s.EnvRepo {
			if key, err = c.EnvRepoOf(s.Env); err != nil {
				return err
			}
			skills, sources = c.EnvRepos[key].Skills, c.EnvRepos[key].SkillSources
		}
	}
	skills, sources = maps.Clone(skills), maps.Clone(sources)
	if skills == nil {
		skills = map[string]Skill{}
	}
	if sources == nil {
		sources = map[string]SkillSource{}
	}
	if err := change(skills, sources); err != nil {
		return err
	}
	if len(skills) == 0 {
		skills = nil
	}
	if len(sources) == 0 {
		sources = nil
	}
	switch {
	case s.Env == "":
		c.Skills, c.SkillSources = skills, sources
	case s.EnvRepo:
		er := c.EnvRepos[key]
		er.Skills, er.SkillSources = skills, sources
		c.setEnvRepo(key, er)
	default:
		ec := c.Envs[s.Env]
		ec.Skills, ec.SkillSources = skills, sources
		c.Envs[s.Env] = ec
	}
	c.paths = m.Paths
	for name, e := range c.Envs {
		if _, _, err := c.envSkills(e); err != nil {
			return fmt.Errorf("env %s: %w", name, err)
		}
	}
	if err := m.Paths.SaveConfig(c); err != nil {
		return err
	}
	m.Config = c
	return nil
}

// SetSkill names a skill of the person's in the scope s says: where it is,
// whether it is installed, what it is. A field s leaves out is kept.
func (m *Manager) SetSkill(s Scope, name string, skill Skill) error {
	if err := ValidName(name); err != nil {
		return err
	}
	if skill.URL != "" && isPath(skill.URL) {
		dir, err := ExpandPath(skill.URL)
		if err != nil {
			return err
		}
		if !hasSkill(filepath.Join(dir, filepath.FromSlash(skill.Path))) && findSkill(dir, name) == "" {
			return fmt.Errorf("%s has no SKILL.md; a skill is a directory with one", skill.URL)
		}
	}
	return m.updateSkills(s, func(skills map[string]Skill, _ map[string]SkillSource) error {
		was := skills[name]
		if skill.URL != "" {
			was.URL, was.Path, was.Ref, was.Source = skill.URL, skill.Path, skill.Ref, ""
		}
		if skill.Source != "" {
			was.URL, was.Path, was.Ref, was.Source = "", skill.Path, skill.Ref, skill.Source
		}
		if skill.Install != nil {
			was.Install = skill.Install
		}
		if skill.Description != "" {
			was.Description = skill.Description
		}
		skills[name] = was
		return nil
	})
}

// RemoveSkill forgets a skill of the person's in the scope s says, or
// their switch of a team's.
func (m *Manager) RemoveSkill(s Scope, name string) error {
	return m.updateSkills(s, func(skills map[string]Skill, _ map[string]SkillSource) error {
		if _, ok := skills[name]; !ok {
			return fmt.Errorf("your config.yaml names no skill %s %s; unibox skill ls says where each comes from", name, scopeWords(s))
		}
		delete(skills, name)
		return nil
	})
}

// SetSkillInstall says whether the env's sandboxes get a skill, for the
// person, in the scope s says; nil takes their say back.
func (m *Manager) SetSkillInstall(s Scope, name string, install *bool) error {
	return m.updateSkills(s, func(skills map[string]Skill, _ map[string]SkillSource) error {
		mine, had := skills[name]
		if !had && install == nil {
			return nil
		}
		mine.Install = install
		if mine == (Skill{}) {
			delete(skills, name)
		} else {
			skills[name] = mine
		}
		return nil
	})
}

func scopeWords(s Scope) string {
	switch {
	case s.Env == "":
		return "for every env"
	case s.EnvRepo:
		return "for the env repo of env " + s.Env
	}
	return "for env " + s.Env
}

// SetSkillSource names a repository of skills of the person's - a git
// repository, or a directory of this machine - in the scope s says, its
// skills offered to the envs it reaches.
func (m *Manager) SetSkillSource(s Scope, name string, src SkillSource) error {
	if err := ValidName(name); err != nil {
		return err
	}
	if localAddress(src.URL) {
		dir, err := ExpandPath(src.URL)
		if err != nil {
			return err
		}
		if !isDir(filepath.Join(dir, filepath.FromSlash(src.Path))) {
			return fmt.Errorf("%s is no directory of this machine", src.URL)
		}
	}
	return m.updateSkills(s, func(_ map[string]Skill, sources map[string]SkillSource) error {
		sources[name] = src
		return nil
	})
}

// RemoveSkillSource forgets a repository of skills of the person's in the
// scope s says, and with it what of theirs would name its skills after:
// a skill taken from it, and a say of whether one of its skills is
// installed - for an env, its env repo or a sandbox - that nothing else
// offers once it is gone. Its skills are uninstalled so, at the
// sandboxes' next sync. It says how many skills it offered the envs the
// scope reaches, and how many of those were installed.
func (m *Manager) RemoveSkillSource(s Scope, name string) (offered, installed int, err error) {
	lock, err := LockFile(filepath.Join(m.Paths.Config, "config.lock"), false, true)
	if err != nil {
		return 0, 0, err
	}
	defer lock.Close()
	c, err := m.Paths.LoadConfig()
	if err != nil {
		return 0, 0, err
	}
	c.paths = m.Paths
	key := ""
	if s.EnvRepo {
		if key, err = c.EnvRepoOf(s.Env); err != nil {
			return 0, 0, err
		}
	}
	var reached []string
	for _, env := range sortedKeys(c.Envs) {
		switch {
		case s.Env == "":
		case s.EnvRepo:
			if EnvRepoKey(c.Envs[env]) != key {
				continue
			}
		case env != s.Env:
			continue
		}
		reached = append(reached, env)
	}
	// What the source gave each env, before.
	had := map[string]map[string]bool{}
	offers, on := map[string]bool{}, map[string]bool{}
	for _, env := range reached {
		skills, _, err := c.envSkills(c.Envs[env])
		if err != nil {
			continue
		}
		had[env] = map[string]bool{}
		for n, sk := range skills {
			if sk.Source == name {
				had[env][n], offers[n] = true, true
				if sk.Install {
					on[n] = true
				}
			}
		}
	}
	c.Envs, c.EnvRepos, c.Sandboxes = maps.Clone(c.Envs), maps.Clone(c.EnvRepos), maps.Clone(c.Sandboxes)
	dropFrom := func(skills map[string]Skill, drop func(string, Skill) bool) map[string]Skill {
		skills = maps.Clone(skills)
		maps.DeleteFunc(skills, drop)
		if len(skills) == 0 {
			return nil
		}
		return skills
	}
	taken := func(_ string, sk Skill) bool { return sk.Source == name }
	switch {
	case s.Env == "":
		if _, ok := c.SkillSources[name]; !ok {
			return 0, 0, fmt.Errorf("your config.yaml names no skill source %s %s", name, scopeWords(s))
		}
		c.SkillSources = maps.Clone(c.SkillSources)
		delete(c.SkillSources, name)
		c.Skills = dropFrom(c.Skills, taken)
	case s.EnvRepo:
		er := c.EnvRepos[key]
		if _, ok := er.SkillSources[name]; !ok {
			return 0, 0, fmt.Errorf("your config.yaml names no skill source %s %s", name, scopeWords(s))
		}
		er.SkillSources = maps.Clone(er.SkillSources)
		delete(er.SkillSources, name)
		er.Skills = dropFrom(er.Skills, taken)
		c.setEnvRepo(key, er)
	default:
		ec := c.Envs[s.Env]
		if _, ok := ec.SkillSources[name]; !ok {
			return 0, 0, fmt.Errorf("your config.yaml names no skill source %s %s", name, scopeWords(s))
		}
		ec.SkillSources = maps.Clone(ec.SkillSources)
		delete(ec.SkillSources, name)
		ec.Skills = dropFrom(ec.Skills, taken)
		c.Envs[s.Env] = ec
	}
	if len(c.SkillSources) == 0 {
		c.SkillSources = nil
	}
	// A skill taken from the source by a narrower layer goes too, where
	// no source of its name is left to the env.
	for _, env := range reached {
		bare := c
		bare.Skills, bare.EnvRepos = nil, maps.Clone(c.EnvRepos)
		for k, er := range bare.EnvRepos {
			er.Skills = nil
			bare.EnvRepos[k] = er
		}
		ec := c.Envs[env]
		ec.Skills = nil
		if _, sources, err := bare.envSkills(ec); err != nil || sources[name].URL != "" {
			continue
		}
		ec = c.Envs[env]
		ec.Skills = dropFrom(ec.Skills, taken)
		c.Envs[env] = ec
		if k := EnvRepoKey(ec); k != "" && c.EnvRepos[k].Skills != nil {
			er := c.EnvRepos[k]
			er.Skills = dropFrom(er.Skills, taken)
			c.setEnvRepo(k, er)
		}
	}
	// A say of whether a skill only the source offered is installed names
	// nothing now, for the env or a sandbox of it. One for its env repo or
	// every env passes over an env without the skill, and may name one
	// another env has, so it stays.
	state, _ := m.Paths.ReadState()
	for _, env := range reached {
		skills, _, err := c.envSkills(c.Envs[env])
		if err != nil {
			continue
		}
		gone := func(n string, sk Skill) bool {
			return had[env][n] && sk.URL == "" && sk.Source == "" && skills[n].URL == ""
		}
		ec := c.Envs[env]
		ec.Skills = dropFrom(ec.Skills, gone)
		c.Envs[env] = ec
		for box, b := range state.Sandboxes {
			if sc, ok := c.Sandboxes[box]; ok && b.Env == env && sc.Skills != nil {
				sc.Skills = dropFrom(sc.Skills, gone)
				c.Sandboxes[box] = sc
			}
		}
	}
	for env, e := range c.Envs {
		if _, _, err := c.envSkills(e); err != nil {
			return 0, 0, fmt.Errorf("env %s: %w", env, err)
		}
	}
	if err := m.Paths.SaveConfig(c); err != nil {
		return 0, 0, err
	}
	m.Config = c
	return len(offers), len(on), nil
}

// SetSandboxSkillInstall says whether one sandbox gets a skill, apart from
// its env's other sandboxes; nil takes the person's say for it back.
func (m *Manager) SetSandboxSkillInstall(sandbox, name string, install *bool) error {
	lock, err := LockFile(filepath.Join(m.Paths.Config, "config.lock"), false, true)
	if err != nil {
		return err
	}
	defer lock.Close()
	c, err := m.Paths.LoadConfig()
	if err != nil {
		return err
	}
	c.Sandboxes = maps.Clone(c.Sandboxes)
	if c.Sandboxes == nil {
		c.Sandboxes = map[string]SandboxConfig{}
	}
	sc := c.Sandboxes[sandbox]
	sc.Skills = maps.Clone(sc.Skills)
	if sc.Skills == nil {
		sc.Skills = map[string]Skill{}
	}
	mine := sc.Skills[name]
	mine.Install = install
	if mine == (Skill{}) {
		delete(sc.Skills, name)
	} else {
		sc.Skills[name] = mine
	}
	if len(sc.Skills) == 0 {
		sc.Skills = nil
	}
	if sc.empty() {
		delete(c.Sandboxes, sandbox)
	} else {
		c.Sandboxes[sandbox] = sc
	}
	if err := m.Paths.SaveConfig(c); err != nil {
		return err
	}
	m.Config = c
	return nil
}
