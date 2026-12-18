# Tasks

sbx gives a sandbox one workspace. Unibox puts any number of tasks into
one sandbox instead: a task is a set of repositories at
`/work/<task>/<repo>`, the branch they are worked on, and the agent
working there. A task is kept until it is removed, and resumed by name.

## Start a task

```sh
cd ~/code/api
unibox run .                        # this checkout, the default sandbox
unibox run ~/code/api               # the same, by path
unibox run                          # nothing mounted: a task of no repository
unibox run . --task login           # a name of yours (default: its first repository and a digest)
unibox run . --branch feat/login    # switch the checkout to feat/login first, made from HEAD if missing
unibox run . --agent codex          # another agent the sandbox has
unibox run . --shell                # a shell in the task instead of an agent
unibox run . -- --model opus        # what follows -- goes to the agent
```

The sandbox is created on first use. A value the env asks for and you have
not given is asked for at the terminal.

Several repositories in one task:

```sh
unibox run --repo ~/code/api --repo ~/code/web
unibox run --branch feat/login --repo ~/code/api --repo ~/code/web --branch main
unibox run --repo . --repo adrs     # a name of the env's repository index
```

A `--branch` before every `--repo` is the task's branch; one after a
`--repo` is that repository's alone. With several repositories the agent
starts in `/work/<task>`, above them, where
[`AGENTS.md`](./instructions) tells it what each one is.

The repositories the [index](./repos) says every task takes come along;
`--defaults` adds those it says `on`, `--only` takes nothing but what is
named.

A task of no repository is a directory of its own, `/work/<task>`, where
the agent starts; `unibox task add-repo` adds repositories to it later:

```sh
unibox run --bare --task scratch    # named by you
unibox run --bare                   # with a name made up, such as brave-otter
```

## Mount or clone

A directory is mounted; an address, or any repository with `--clone`, is
cloned from the forge inside the sandbox.

| | Mount (default for directories) | Clone (`--clone`, or an address) |
| --- | --- | --- |
| The agent works on | your checkout as it is | its own clone of the forge's branch |
| You see its changes | at once, on disk | after it pushes and you fetch |
| Uncommitted local work | visible to the agent | not there |
| It can change your `.git` (hooks, config) | yes | no |

```sh
unibox run . --clone --branch feat/login
unibox run . --clone --push --branch feat/login  # push your local branch first, never forced
unibox run . --clone --ignore-local              # take the forge's version despite local changes
unibox run https://github.com/acme/api           # an address is always cloned
unibox run --repo api=https://github.com/acme/api --repo docs=https://github.com/acme/docs
unibox run --mount --repo ../api --branch feat/x --clone --push --repo ../docs
```

Written after a `--repo`, `--clone` and `--push` are that repository's
alone: above, `api` is cloned with a new branch `feat/x` made on the
forge, and `docs` is mounted as it is. A per-repository `--push` only
makes a branch the forge does not have yet - a mounted checkout's from
the branch it is on, a cloned one's from the forge's default.

What is done in a task with git is taken as it is. A repository
switched to another branch - a mounted checkout on your machine, or a
clone by its agent - is on that branch for the task from then on: the
task starts again there, and says so, and a sandbox made anew clones it
there. A repository the agent clones into the task by hand is the task's
once the session ends, as one unibox cloned is. Nothing is switched back,
so its agent may go on with one branch's conversation among another's
files: start a task of its own for work on another branch.

A clone needs its branch on the forge, or made there: `--push` pushes
yours first. `run` names uncommitted or unpushed work the clone would not
see and asks whether to go on.

::: warning A mount gives the agent your .git
A hook or setting the agent writes into a mounted `.git` runs on your
machine the next time you or your editor run git there. Unibox says so the
first time it mounts a directory. Use `--clone` for a repository you would
not let the agent configure.
:::

## Check before starting

`task check` takes the same arguments as `run`, changes nothing, and lists
what is in the way: a missing value or token, a branch not on the forge,
local work a clone would miss, an env changed since the sandbox was made.

```term ~/code/api
$ unibox task check . --clone --branch feat/login
uncommitted: api local edits will not reach the sandbox; commit and push them or use --ignore-local
branch_not_pushed: api push the selected branch first (or pass --push)
```

`unibox task prepare` sets a task up without starting an agent; with
`--json` both are for scripts.

## Come back to a task

```sh
unibox task                      # the same as a list, as is unibox alone
unibox task ls                   # every task in every sandbox
unibox resume login              # its agent again
unibox resume login --shell      # a shell beside it, also while the agent runs
unibox resume login --new        # its agent afresh, not on its last conversation
unibox resume                    # the task of the checkout you are in, on its branch
```

`unibox resume` alone resumes, here, the task that holds the checkout you
are in on its branch - mounted, or cloned from it or from its origin. With
several such tasks it asks which, in a line; with none it says so and
starts nothing.
`--prompt` gives the agent a message to go on with.

A task keeps its repositories, branches and agent; `run` with the same
repositories on the same branches resumes the task it made before.

claude, codex and copilot continue the last conversation they had in the
task - claude with `--continue`, codex with `codex resume --last`, copilot
with `--resume` and the id of its last session there, as its own
`--continue` takes the last session of any task in the sandbox - when they
had one there, and start afresh when they had none; `--new` starts them
afresh. opencode starts afresh each time.

### After the terminal restarts

A terminal that brings programs back after it restarts - Rex does, by the
[program resume protocol](https://www.superlogical.com/rex/docs/build/program-resume)
(OSC 7577) - brings each pane's task back with it. While a session runs,
unibox tells the terminal it is `unibox resume <task>` (with `--shell`
for a shell); restarted, the terminal runs that in the pane, and the
agent goes on with its conversation, a task to be removed with `--rm`
too. A session you end is forgotten, so nothing finished comes back; one
the terminal ends is kept. The terminal's token for it never reaches a
sandbox: unibox takes it out of its own environment as it starts, so no
agent can have the terminal run a command on your machine. A terminal
without the protocol is told nothing, and nothing needs setting up.

### Conversations

A conversation lives in the agent's home in the sandbox, which a recreate
or sbx losing the sandbox would take with it. So after each session, and
before a recreate, unibox keeps the task's conversations on your computer
(`~/.local/share/unibox/conversations/<task>.tar.gz`), and puts them back
when it prepares the task in a sandbox made anew. Only the task's own go
there and back: those of its directory and its repositories', never
another task's. They are removed with the task.

## Another agent on the same task

`--agent` resumes a task with another agent the sandbox has; the task
keeps it from then on. The task list offers the same:

```term
$ unibox task
[blue]Tasks[/]

  TASK   SANDBOX  AGENT   STATE  SESSIONS  REPOSITORIES
[blue]>[/] [b][blue]login[/]  dev      claude  ready  1         api@feat/login  [warn]mount: ~/code/api[/][/]
                                         [b]adrs@main  [dim]clone:[/] https://github.com/acme/adrs.git[/]

Resume login with  [b]claude[/]  [blue]codex[/]
[key]←/→ h/l[/] agent · [key]enter[/] resume · [key]esc[/] back
```

Each repository is a line of its own: `mount:` and the directory of
yours it is mounted from, in orange, as the agent writes into it, or
`clone:` and your checkout or the forge it is cloned from. A path too long
for the terminal goes on a line beneath.

Both may work in the task at once: each session is its own process in the
same directories.

## Add a repository while the agent works

```sh
unibox task add-repo login ~/code/web     # a directory, an address or an index name
```

The task list offers the index's repositories the task does not hold,
on the screen [`task new`](./repos#task-new) uses:

```term
$ unibox task
[dim]... r on login ...[/]
[blue]Add repositories to task login[/]

     REPO      LOCATION                              ROLE     FROM   BRANCH   REMOTE  ABOUT
  [key][1][/] [dim]picked · 1[/]
  [ok]✓[/]  web       [dim]https://github.com/acme/web.git[/]       work     clone  default          The web front end

  [key][2][/] [b]to pick from · 2[/]
[blue]>[/] [dim]•[/]  [b]payments  https://github.com/acme/payments.git  work     clone  default          Payments service[/]
  [dim]•[/]  spec      [dim]https://github.com/acme/spec.git[/]      [dim]context[/]  clone  [dim]default[/]          Product specification

[dim]1 picked[/]
[key]space[/] pick · [key]c[/] work/context · [key]m[/] mount/clone · [key]b[/] branch · [key]B[/] branch of picked · [key]p[/] remote · [key]r[/] hide recent · [key]e[/] expand · [key]/[/] search · [key]enter[/] add them · [key]q[/] cancel
adding 1 repositories to task login
added web to task login at /work/login/web
```

A running agent sees the new directory at once; the next session's
`AGENTS.md` lists it. Repositories your tasks have held before, beyond
the index, are listed first among those to pick from, the newest first; `r` hides
them ([recent repositories](./repos#recent-repositories)).

Each row is mounted or cloned as `m` sets it, whatever the task's first
repositories were. One comes out again with `u` in the task list, or:

```sh
unibox task rm-repo login web             # unmounts a directory, deletes a clone
```

A mounted directory stays on the host. A clone with work the forge lacks
stays until it is pushed, or `--force` discards it.

## Rename, lock and remove

```sh
unibox task rename api-3f2a9c1e login     # a name taken wherever its ID is
unibox task rename login --reset          # back to its ID
unibox task rm login
```

```term
$ unibox task rm pricing
  payments: clean, every commit on the forge, no stashes
  spec: clean, every commit on the forge, no stashes
  note: notes.txt is outside the task's repositories, and goes with the task
removed task pricing-3f2a9c1e
```

What keeps a task, or its sandbox at `sandbox recreate` and `rm`, is git's
work alone: a repository with uncommitted files, commits or stashes the
forge lacks, or one in the task unibox does not hold. Other files beside
the repositories are named, and go with it.

A task meant to last one session alone is started with `--rm` (`run`,
`task new`, `resume`): once the session ends it is removed as `task rm`
removes it, and kept, saying why, while it holds anything the forge lacks.

```sh
unibox run --rm https://forge.example.com/team/payments.git
```

Removal refuses while the task's own session runs, or while a clone holds
uncommitted files, unpushed commits or stashes; `--force` discards them.
Sessions of other tasks in the sandbox do not stand in the way. A mounted
directory is unmounted and checked to be gone from the sandbox, never
deleted.

A task worth keeping whatever happens is locked:

```sh
unibox task lock login       # kept from removal
unibox task unlock login     # removable again
```

A locked task is removed by nothing - not `task rm`, not even with
`--force`, not `--rm` when its session ends, not removing its sandbox, not
`unibox destroy` - until it is unlocked. In the list of tasks it is red and
its state says **locked**; `p` locks or unlocks the one under the cursor.
The list and `task ls` stand the most recently used task first - those
a session runs in now before all - and say when a session of each last
started or ended (**USED**, `now` while one runs) and when it was made
(**CREATED**); a task not used, or made, since unibox kept that says
`-`, and stands by when it was made.

## Commits

Commits use your `user.name` and `user.email` from the repository's git
configuration, unless you keep a commit author with `unibox author set`:
for every env, for one env, or for one sandbox, so a work sandbox and a
personal one commit as different people. Every session then commits as
it, in the task's repositories and in repositories the agent clones
itself. An env whose `unibox.yaml` says `author: required` asks you for
one before its first task, offering your git user.
`--author "Name <email>"` on a run wins for that run. Whether an agent's commit names it
co-author is up to each agent's own settings; `unibox co-author off`,
for every env or with `-e` for one, has a commit hook take out the
`Co-authored-by` line an agent adds of itself, whatever its settings say.
