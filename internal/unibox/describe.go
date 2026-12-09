package unibox

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"path"
	"regexp"
	"strings"

	"github.com/tobola/unibox/internal/unibox/api"
)

// A repository is described by the agent that plans for unibox do: it is
// given the repository as a task of its own, read-only, explores it
// headless, and answers the description alone, which unibox writes as the
// person's. Nothing is asked of the person, so a tool may describe in the
// background; the task goes once the agent answers or fails.

// describeMax is the most of a description kept, as it is read by every
// plan's agent: a few paragraphs, not a manual.
const describeMax = 1500

// DescribeRepo has the planning agent of an env describe a repository of
// its index, in the env's sandbox, and says what it wrote; the caller
// writes it where the repository is named (LocateRepo).
func (m *Manager) DescribeRepo(ctx context.Context, envName, name string, progress func(string)) (string, error) {
	env, err := m.Config.LoadEnv(envName)
	if err != nil {
		return "", err
	}
	r, ok := env.Repos[name]
	if !ok {
		return "", fmt.Errorf("env %s has no repository %s; unibox repo ls lists them", envName, name)
	}
	sandbox := env.SandboxName()
	state, err := m.Paths.ReadState()
	if err != nil {
		return "", err
	}
	box, ok := state.Sandboxes[sandbox]
	if !ok {
		return "", Fail(4, "sandbox_not_found", "describing reads the repository in env %s's sandbox, and there is none; unibox sandbox create -e %s makes it", envName, envName)
	}
	agent, how := m.DoAgent(box, env, "", DoAgent{})
	// Read, never worked in: it keeps its ref and no branch is made of it.
	// A checkout of the person's is cloned from its forge where it has
	// one, as nothing runs here to watch what the agent writes into a
	// mounted .git; mounted only where it has none or the clone fails.
	in := RepoInput{Source: r.URL, Name: name, Branch: r.Ref, Context: true, Clone: true}
	local := r.LocalPath()
	if local != "" {
		in.Source = SourceURL(ctx, local)
		in.Clone = in.Source != ""
	}
	var prepared api.Prepared
	ready := func(in RepoInput) error {
		task := fmt.Sprintf("describe-%s-%04x", name, rand.IntN(1<<16))
		if len(task) > 63 {
			task = fmt.Sprintf("describe-%04x", rand.IntN(1<<16))
		}
		progress("readying " + name)
		p, err := m.Prepare(ctx, Request{Sandbox: sandbox, Env: envName, Task: task, Repositories: []RepoInput{in}, Yes: true, Clone: in.Clone, Mount: !in.Clone})
		if err != nil {
			m.dropTask(ctx, sandbox, task)
			return err
		}
		prepared = p
		return nil
	}
	err = errNoSource
	if in.Source != "" {
		err = ready(in)
	}
	if err != nil && local != "" {
		err = ready(RepoInput{Source: local, Name: name, Branch: r.Ref, Context: true})
	}
	if err != nil {
		return "", err
	}
	defer m.dropTask(ctx, sandbox, prepared.Task)
	b, err := m.sandbox(sandbox)
	if err != nil {
		return "", err
	}
	command, err := m.agentCommand(ctx, b, cmpOr(agent, b.Agent))
	if err != nil {
		return "", err
	}
	a := FindAgent(cmpOr(agent, b.Agent))
	dir := path.Join(prepared.Directory, name)
	for {
		progress("asking " + a.ID)
		answer, err := m.askAgent(ctx, sandbox, dir, a, command, how, describePrompt(name, dir, r.TeamDescription), progress)
		if err != nil && how.Effort != "" && effortRefused(err) {
			how.Effort = nextEffort(how.Effort)
			continue
		}
		if err != nil {
			return "", err
		}
		text := cleanDescription(answer)
		if text == "" {
			return "", fmt.Errorf("%s described nothing; run it again, or say it with unibox repo describe %s \"...\"", a.ID, name)
		}
		return text, nil
	}
}

// DescribeRepos has an agent of an env - agent, or "" for the one that
// plans - describe repositories of its index all in one session: one task
// holding them all, read-only, one answer of each one's description. It
// says what it wrote of each, and those it described not.
func (m *Manager) DescribeRepos(ctx context.Context, envName string, names []string, agent string, progress func(string)) (map[string]string, []string, error) {
	env, err := m.Config.LoadEnv(envName)
	if err != nil {
		return nil, nil, err
	}
	sandbox := env.SandboxName()
	state, err := m.Paths.ReadState()
	if err != nil {
		return nil, nil, err
	}
	box, ok := state.Sandboxes[sandbox]
	if !ok {
		return nil, nil, Fail(4, "sandbox_not_found", "describing reads the repositories in env %s's sandbox, and there is none; unibox sandbox create -e %s makes it", envName, envName)
	}
	planner, how := m.DoAgent(box, env, "", DoAgent{})
	agent = cmpOr(agent, planner, box.Agent)
	// Read, never worked in, each cloned from its forge where it has one,
	// as in DescribeRepo.
	req := Request{Sandbox: sandbox, Env: envName, Yes: true, Task: fmt.Sprintf("describe-%04x", rand.IntN(1<<16))}
	team := map[string]string{}
	for _, name := range names {
		r, ok := env.Repos[name]
		if !ok {
			return nil, nil, fmt.Errorf("env %s has no repository %s; unibox repo ls lists them", envName, name)
		}
		team[name] = r.TeamDescription
		in := RepoInput{Source: r.URL, Name: name, Branch: r.Ref, Context: true, Clone: true}
		if local := r.LocalPath(); local != "" {
			if in.Source = SourceURL(ctx, local); in.Source == "" {
				in.Source, in.Clone = local, false
				req.Mount = true
			}
		}
		req.Repositories = append(req.Repositories, in)
	}
	progress(fmt.Sprintf("readying %d repositories", len(names)))
	prepared, err := m.Prepare(ctx, req)
	if err != nil {
		m.dropTask(ctx, sandbox, req.Task)
		return nil, nil, err
	}
	defer m.dropTask(ctx, sandbox, prepared.Task)
	b, err := m.sandbox(sandbox)
	if err != nil {
		return nil, nil, err
	}
	command, err := m.agentCommand(ctx, b, agent)
	if err != nil {
		return nil, nil, err
	}
	a := FindAgent(agent)
	for {
		progress(fmt.Sprintf("%s reads %d repositories", a.ID, len(names)))
		answer, err := m.askAgent(ctx, sandbox, prepared.Directory, a, command, how, describeAllPrompt(names, prepared.Directory, team), progress)
		if err != nil && how.Effort != "" && effortRefused(err) {
			how.Effort = nextEffort(how.Effort)
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		said := map[string]string{}
		start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
		if start < 0 || end < start || json.Unmarshal([]byte(answer[start:end+1]), &said) != nil {
			return nil, nil, fmt.Errorf("%s answered no descriptions unibox reads: %s", a.ID, firstLine(answer))
		}
		out, missing := map[string]string{}, []string{}
		for _, name := range names {
			if text := cleanDescription(said[name]); text != "" {
				out[name] = text
			} else {
				missing = append(missing, name)
			}
		}
		return out, missing, nil
	}
}

// describeAllPrompt is all the agent describing several repositories at
// once is told: each as describePrompt says one, answered together.
func describeAllPrompt(names []string, dir string, team map[string]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `Describe the project in each of these repositories, each in a directory
of its own in %s, for an index that people and tools pick repositories
from by what they are about and what they are called.

`, dir)
	for _, name := range names {
		fmt.Fprintf(&b, "- %s, at %s\n", name, path.Join(dir, name))
	}
	b.WriteString(`
Explore each quickly: its README first, then AGENTS.md, CLAUDE.md or the
like and its docs, and its code only where those leave it unclear. Change
nothing, build nothing, run no tests, fetch nothing.

Answer with one JSON object alone, each repository's name to its
description, and nothing else. Each description is plain text, two or
three short paragraphs, no heading, no list, no markdown, at most about
150 words. Say what matters of the project:
- what it is and what it is for: the product or business area it serves,
  who uses it, the problem it solves;
- what it is responsible for, and what it is not, where that tells it
  from the projects beside it - those here among them;
- the names it goes by and its own terms - product, service, feature and
  domain names, abbreviations, what its team calls it - by which someone
  may ask for it without saying its name.
Leave out its technologies - languages, frameworks, libraries, build
tools, module layout - unless one is what the project is about. Say
nothing of how well it is documented, nor of how you explored it.
`)
	for _, name := range names {
		if team[name] != "" {
			fmt.Fprintf(&b, "\nThe team describes %s already, and your description of it is added after theirs: say what theirs leaves out, never what it says.\n\n%s\n", name, team[name])
		}
	}
	return b.String()
}

// describePrompt is all the describing agent is told: the project, not
// its technology, as it is picked by what it is about; what the team says
// of it already is not said again.
func describePrompt(name, dir, team string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `Describe the project in the repository %s, at %s, for an index that
people and tools pick repositories from by what they are about and what
they are called.

Explore it quickly: its README first, then AGENTS.md, CLAUDE.md or the
like and its docs, and its code only where those leave it unclear. Change
nothing, build nothing, run no tests, fetch nothing.

Answer with the description alone: plain text, two or three short
paragraphs, no heading, no list, no markdown, at most about 150 words.
Say what matters of the project:
- what it is and what it is for: the product or business area it serves,
  who uses it, the problem it solves;
- what it is responsible for, and what it is not, where that tells it
  from the projects beside it;
- the names it goes by and its own terms - product, service, feature and
  domain names, abbreviations, what its team calls it - by which someone
  may ask for it without saying %s.
Leave out its technologies - languages, frameworks, libraries, build
tools, module layout - unless one is what the project is about. Say
nothing of how well it is documented, nor of how you explored it.
`, name, dir, name)
	if team != "" {
		fmt.Fprintf(&b, `
The team describes it already, and your description is added after
theirs: say what theirs leaves out, never what it says.

%s
`, team)
	}
	return b.String()
}

var fence = regexp.MustCompile("(?s)^```[a-z]*\n(.*)\n```$")

var errNoSource = fmt.Errorf("no source")

// dropTask removes a describing task: forced, it never checks for work, as
// nothing of it is the person's, and a mounted checkout is unmounted,
// never removed.
func (m *Manager) dropTask(ctx context.Context, sandbox, task string) {
	if err := m.Remove(context.WithoutCancel(ctx), sandbox, task, true); err != nil && !strings.HasSuffix(err.Error(), " not found") {
		fmt.Fprintf(m.Log, "task %s is left: %v; unibox task rm --force %s removes it\n", task, err, task)
	}
}

// cleanDescription takes the description out of an agent's answer: no
// fence, no heading, blank lines between paragraphs alone, and no more
// than describeMax.
func cleanDescription(answer string) string {
	s := strings.TrimSpace(answer)
	if m := fence.FindStringSubmatch(s); m != nil {
		s = strings.TrimSpace(m[1])
	}
	lines := []string{}
	for _, l := range strings.Split(s, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "#") {
			lines = append(lines, l)
		}
	}
	paragraphs := []string{}
	for _, p := range regexp.MustCompile(`\n\s*\n`).Split(strings.Join(lines, "\n"), -1) {
		p = strings.Join(strings.Fields(p), " ")
		if p == "" {
			continue
		}
		paragraphs = append(paragraphs, p)
	}
	s = strings.Join(paragraphs, "\n\n")
	if len(s) > describeMax {
		cut := strings.LastIndex(s[:describeMax], ". ")
		if cut < describeMax/2 {
			cut = describeMax - 1
		}
		s = strings.TrimSpace(strings.ToValidUTF8(s[:cut+1], ""))
	}
	return s
}
