# Planning Work: do

Say what you need, and an agent plans it as tasks - each with its env,
repositories, branch and a first message - and opens each in a window of
its own once you approve. It runs in [Rex](https://www.superlogical.com/rex/).

```sh
unibox do "add refunds to payments and ledger, and a dashboard for them in admin"
unibox do --model haiku "..."     # a light model plans quickly
```

## The form

`unibox do` alone, at a terminal, is a form: the sandbox, its agent, the
model and the reasoning effort - yours or the team's to begin with - and
a box for what you need, which takes lines and pastes.

It opens writing in the box, so you type what you need at once. It is
modal: `esc` is normal mode, where `j` and `k` move between the fields, `h`,
`l` and `enter` change one; `i` or `enter` on the box writes in it, and
`esc` is normal mode again. `ctrl+s`, or `enter` on *Plan it*, plans; `q`
leaves.

The model is a dropdown: `enter` on it opens the models, `j` and `k`
move, `enter` takes one, and `/` filters them fuzzily - `/` on the model
opens it filtering. A filter that matches nothing takes what you typed as
the id. The models offered are the agent's own: copilot's as `copilot
help config` lists them, opencode's by `opencode models`, claude's
aliases. unibox keeps the list five days, asks the agent again after,
and `r` asks it now; `e` takes an id typed in, for an agent unibox
cannot ask, as codex.

## What happens

```term
$ unibox do "refunds in payments and ledger, the dashboard in admin, side by side"
⠋ planning (haiku) · writing the plan
```

1. unibox asks the agent of the sandbox you work in, once and headless,
   for a plan: everything it chooses from - your envs, their sandboxes,
   the repositories of each env's index and those its tasks held lately,
   the tasks there are - is in what it is asked, so it looks nothing up.
   While it plans, a socket of unibox's in its sandbox checks its plan as
   `unibox validate` does, so it answers one that holds; it is gone
   before any task starts. A spinner says what it does.
2. The plan is shown, under what you asked, word for word, to copy and
   ask again: where each terminal opens, each task's repositories - each
   cloned or mounted, on its branch, and whether that branch is made and
   from where: `ledger @ feat/refunds · new from main · cloned` - and
   what its agent is told. **Start** it, **Redefine what you asked** -
   edit your words and it plans anew - **Change something** - say what
   in a sentence - or leave it.
   The agent checks that what you ask holds: a branch that is not there,
   a new one that is, a checkout another task holds on another branch.
   What does not hold it says as concerns, above the plan, which then
   cannot be started: redefine or change what you asked.
   Before it is shown, each task is checked as `unibox validate` checks
   it - against the forge and your checkouts, and as `unibox task check`;
   a plan that does not hold is asked again on its own, at most twice.
   Each repository is cloned, unless you ask for your checkout, mounted;
   each one a task changes gets a branch of its own, made on the forge
   too - a mounted checkout's from the branch it is on - and those it
   only reads stay on theirs; one branch for all only when you ask.
3. Started, each task opens in Rex as its plan lays it out, by
   `unibox run --spec`: a lone task runs right in the terminal you
   typed `unibox do` in; several split it - the first there, the rest
   beside it - or as you ask, in new tabs or a new session, in columns,
   rows or any tree of them. Each terminal is labelled with its task, a
   tab named by its title. Rex goes to the first terminal it opens,
   unless one runs where you are.

The plan is a [`unibox.plan/v1` spec](/reference/specs#a-plan-unibox-plan-v1):
a tree of blocks - your terminal (origin), panes, splits, tabs and
sessions - each task in it a `unibox.run/v1` spec, as `unibox run --spec`
takes it.

Ask in your words: "in a new session", "in a new tab", "side by side" or
"vsplits", "one above another" or "hsplits", "a grid" or "2x2", "two
beside each other and two stacked next to them", "keep my terminal",
"each in its own tab", "removed when done", "empty" for a task whose
agent waits for you rather than starting on work. The plan says each in
its blocks and its tasks' fields, never in what the task's agent is
told.

unibox opens tasks in [Rex](https://www.superlogical.com/rex/), the one
terminal it supports so far. Run in another terminal with Rex installed,
it opens them in a session of their own, which you find in Rex; without
Rex, unibox do says so before it plans anything.

## Indexing and describing repositories

A plan need not start tasks. Asked to index - "index every repository
in the GitLab group https://gitlab.example.com/team" - the agent lists
the group through the forge's API, asks unibox which of them your index
has, and plans the rest to be indexed for the env, `default: off`. Asked
also to say what is in them, it plans them described: one agent reads
them all in one session once they are indexed, and writes each one's
description, a spinner saying what it does. You see both in the plan,
and nothing is indexed before you start it.

An agent in a task, planning other tasks with a repository you give by
its address, indexes it as it plans them.

In its own task an agent clones a repository, or switches a branch, as
you ask - "clone X here", "switch to feature/y" - with git, itself:
unibox is not asked. unibox takes what it did as it is when the session
ends, and when the task is resumed: a repository cloned so is the
task's - cloned again when the sandbox is made anew, its project's
ports published from the next start - and each repository is on the
branch it was left on, a mounted checkout too.

Asked to add one through unibox - "add ai-meetup-ng-app to this task
through unibox" - the agent puts a plan of one step that adds it, which
you approve in a dialog over its terminal; approved, the repository is
in its directory at once, the session going on, known to unibox as the
task's first repositories are. Outside Rex the plan waits, and the agent
tells you to approve it with `unibox plan ID`. A plan still waiting when
the agent's session ends is rejected.

So with taking out one unibox gave the task - "remove ai-meetup-ng-app
from this task": a plan of one step that removes it, a mount unmounted,
a clone deleted once checked for work the forge lacks. The agent never
deletes nor unmounts such a repository itself, as a mounted one is your
own checkout.

## Ports

The catalog says each env's ports - the team's and yours, which each
start publishes, and of each of its running sandboxes, which are
published now and where. Ports are switched in the sandbox you ask from,
or another you name, of any env. "Open the ports for vite" is done at once, asking nothing: a port
the env names, by its name or its number, published on the same number
on your machine unless you ask another. Naming a port of yours - for the
env, or for every env when you say so - saying whether each start
publishes it, or forgetting one, is a plan you approve; a port the env
does not name is never guessed: the agent says so and offers to name it.

## Planning in a conversation

For work you would rather talk through, `unibox do --chat "..."` starts
the agent in this terminal instead, in a task of no repository named
`<name>-orchestrate` and removed when it ends. Refine the plan with it;
the plan opens in a dialog floating over it, to approve or reject.

## From any task

Every agent's session can start more tasks when you ask it, while it
goes on with its own work:

```
> open this in a new task, with branches feature/x of all these repositories, cloned
```

The agent puts a plan to unibox, which asks you in a dialog floating over
the session in Rex. Elsewhere - or when you close the dialog - the plan
waits, every list says so under its title, and `unibox plan` puts it to
you from any terminal. The agent never starts a task itself, and starts
none you did not ask for.

## Going on with a task there is

The agent knows the tasks there are, and where you ask from: the checkout
of your directory, its branch and its origin, and which tasks hold it.
Asked to go on with work - "resume", "continue", "run the existing task
for this project and branch here" - it plans that task to be resumed
(`unibox resume`) rather than a new one: the one you name, or the one that
holds your checkout on its branch. With several that fit, you pick one of
them before it starts; with none, it plans a new task and says so.

```sh
unibox do "run the existing task for this project and branch here"
unibox do "continue the login task with codex"
```

For the first, `unibox resume` alone does the same without asking an
agent: see [Come back to a task](/guide/tasks#come-back-to-a-task).

## Your checkouts stay where their tasks are

A task that mounts your checkout keeps it on its branch. A plan, or
`unibox run`, that would switch a checkout another task mounts to another
branch is refused - it would change the files under that task - with what
to do instead: clone the new task's repositories from the forge, or take
the same branch, which two tasks share well. The plan is checked as the
agent proposes it, and again just before it starts, against what there
is then.

## A light model, a low effort

A plan is quick work: a light model and a low reasoning effort make it a
matter of seconds. The team says both in its `unibox.yaml`, for every env
of the repository or one, so everyone plans alike - and with which agent,
where the sandbox has several:

```yaml
do_orchestrator:
  agent: claude
  agents:
    claude: {model: haiku, effort: low}
    copilot: {model: gpt-5.1-mini, effort: low}
```

A model is the agent's own id of it, such as `claude-haiku-4.5` for
copilot or `haiku` for claude, never its display name; the effort is
`low`, `medium`, `high` and the like, as the agent's model takes them
(opencode takes none). An effort the model refuses - copilot's
`claude-opus-5.5` takes no `minimal` - is stepped up to the next it
takes, and unibox says which it planned with. Your own agent, model and
effort, for every env or one, stand over the team's:

```sh
unibox config set do_agent claude -e work         # where work's sandbox has claude
unibox config set do_model haiku -e work
unibox config set do_effort low                   # every env
unibox do --agent codex --model gpt-5.1-codex-mini --effort minimal "..."   # this once
```

`unibox config` shows all three in the Global tab and each env's: what
stands, and whose it is - yours, the team's, or the sandbox's agent.

## What the agent can do

It reaches unibox through a socket mounted into its task, which answers
these alone: what there is to choose from; what unibox knows of a
repository you name by its address - indexed by which name, reachable -
and, where the index lacks it, indexing it for you in the env, taken by
no task unasked (`default: off`), so a task holds it by that name; whether
a plan holds - checked as `unibox validate` checks it, putting nothing to
you; and a plan to put to you.
A plan is names, which unibox checks against what you have - an env of
yours, a repository of its index or a recent one, a task name not taken -
and from which it makes each command itself. The agent starts nothing,
runs nothing on your machine and decides nothing: only the pane you
answer in approves.
