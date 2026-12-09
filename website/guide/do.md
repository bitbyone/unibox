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
   A spinner says what it does.
2. The plan is shown: each task, where it goes, what it holds and what
   its agent is told, the exact `unibox run` it starts it with, and how
   they open. **Start** it, **Change
   something** - say what in a sentence and it plans again - or leave it.
   Before it is shown, each task is checked as `unibox task check` would
   check it; a plan unibox refuses, or a task that would not start,
   naming what is wrong, is asked again on its own, at most twice.
   Each repository a task changes gets a branch of its own, shown beside
   it - `ledger @ feat/refunds` - and those it only reads keep theirs;
   one branch for all of them only when you ask for one. A new branch is
   made on the forge too: a mounted checkout's from the branch it is on,
   a cloned one's from the forge's default. Each repository is mounted or
   cloned on its own - `notification-hub (cloned)` - so one task can
   clone one and mount another.
3. Started, each task opens in Rex as
   `unibox run --task <name> -e <env> --repo ... --branch ... --prompt "..."`
   would, where you are: a lone task runs right in the terminal you typed
   `unibox do` in; several split beside it, or as you ask - "open them
   side by side" - in columns or rows, at most six, sharing it alike;
   "in a new tab" opens them in tabs of this session instead. Each
   terminal is labelled with its task, and a window named by its task,
   or the plan's title for columns or rows - as you name them, or by the
   work. The terminal nearest you is focused when they open: the split
   beside you, the first new tab, or the new session, shown.

Ask in your words: "in a new session", "in a new tab", "side by side" or "vsplits", "one
above another" or "hsplits", "a grid" or "2x2" - rows of equal columns,
as square as they go, at most nine - "each in its own tab", "removed
when done", "empty" for a
task whose agent waits for you rather than starting on work. The plan
says each as a field - session, layout, rm, a task with no first
message - never in what the task's agent is told.

unibox opens tasks in [Rex](https://www.superlogical.com/rex/), the one
terminal it supports so far. Run in another terminal with Rex installed,
it opens them in a session of their own, which you find in Rex; without
Rex, unibox do says so before it plans anything.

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
two things alone: what there is to choose from, and a plan to put to you.
A plan is names, which unibox checks against what you have - an env of
yours, a repository of its index or a recent one, a task name not taken -
and from which it makes each command itself. The agent starts nothing,
runs nothing on your machine and decides nothing: only the pane you
answer in approves.
