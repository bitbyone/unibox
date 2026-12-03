# Planning Work: do

Say what you need, and an agent plans it as tasks - each with its env,
repositories, branch and a first message - and opens each in a window of
its own once you approve. It runs in [Rex](https://www.superlogical.com/rex/).

```sh
unibox do "add refunds to payments and ledger, and a dashboard for them in admin"
unibox do --model haiku "..."     # a light model plans quickly
```

## What happens

1. The agent of the sandbox you work in starts in this terminal, in a task
   of no repository named `<name>-orchestrate`, on what you wrote. It is
   an ordinary session: talk to it, and refine the plan with it.
2. It reads what you see in unibox - your envs, their sandboxes, the
   repositories of each env's index and those its tasks held lately, the
   tasks there are - and proposes a plan.
3. The plan opens in a dialog over it: each task, where it goes, what it
   holds and what its agent is told. Approve or reject it there. Rejected,
   the agent asks what to change.
4. Approved, each task opens in Rex as
   `unibox run --task <name> -e <env> --repo ... --branch ... --prompt "..."`
   would, behind the window you are in: a window each, or as you ask -
   "open them side by side" - one window of them in columns or rows, at
   most six, sharing it alike. Each terminal is labelled with its task,
   and a window named by its task, or the plan's title for columns or
   rows - as you name them, or by the work.

The orchestrator's task goes when its session ends; the tasks it planned
stay, as any task does.

## A light model

The plan is quick work; a light model makes it quicker:

```sh
unibox config set do_model haiku                # every env
unibox config set do_model gpt-5-mini -e work   # env work, whose agent is another
unibox do --model sonnet "..."                  # this once
```

The name is the agent's own: `haiku` or `sonnet` for claude, a model of
the provider for codex, copilot or opencode. As each env's agent may be
another, an env's own stands over every env's; `unibox config` shows and
changes both, in the Global tab and each env's.

## What the agent can do

It reaches unibox through a socket mounted into its task, which answers
two things alone: what there is to choose from, and a plan to put to you.
A plan is names, which unibox checks against what you have - an env of
yours, a repository of its index or a recent one, a task name not taken -
and from which it makes each command itself. The agent starts nothing,
runs nothing on your machine and decides nothing: only the pane you
answer in approves.
