package unibox

import (
	"context"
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
// its index, writes it as the person's description in the scope s says,
// and says it.
func (m *Manager) DescribeRepo(ctx context.Context, s Scope, name string, progress func(string)) (string, error) {
	env, err := m.Config.LoadEnv(s.Env)
	if err != nil {
		return "", err
	}
	r, ok := env.Repos[name]
	if !ok {
		return "", fmt.Errorf("env %s has no repository %s; unibox repo ls lists them", s.Env, name)
	}
	sandbox := env.SandboxName()
	state, err := m.Paths.ReadState()
	if err != nil {
		return "", err
	}
	box, ok := state.Sandboxes[sandbox]
	if !ok {
		return "", Fail(4, "sandbox_not_found", "describing reads the repository in env %s's sandbox, and there is none; unibox sandbox create -e %s makes it", s.Env, s.Env)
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
		p, err := m.Prepare(ctx, Request{Sandbox: sandbox, Env: s.Env, Task: task, Repositories: []RepoInput{in}, Yes: true, Clone: in.Clone, Mount: !in.Clone})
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
		if err := m.SetRepoDescription(s, name, text); err != nil {
			return "", err
		}
		return text, nil
	}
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
