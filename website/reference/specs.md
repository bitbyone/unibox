# Specs: run and plan

A spec says what unibox is to do as one JSON object: every field said,
`null` where it has no value, and no other field. What a spec does is
read off it, not off defaults. There are nine, told apart by `kind`:

- **`unibox.run/v1`** - one task, as `unibox run --spec` starts it.
- **`unibox.index/v1`** - one repository to name in your index.
- **`unibox.describe/v1`** - repositories an agent describes, all in one
  session.
- **`unibox.add/v1`** - repositories added to a task there is, also while
  its agent runs.
- **`unibox.remove/v1`** - repositories taken out of a task there is.
- **`unibox.port/v1`** - a port named for you, on at each start or not.
- **`unibox.port-remove/v1`** - a port of yours forgotten.
- **`unibox.forward/v1`** - a running sandbox's ports switched on or off.
- **`unibox.plan/v1`** - what `unibox do` puts to you: steps, each an
  index, describe, add, remove or port spec, then tasks laid out in terminals, each a
  `unibox.run/v1` spec - the same objects as alone.

`unibox validate --spec` checks any of them, doing nothing; `unibox apply
--spec` does it: starts the task, indexes, describes, or puts the plan to
you and carries it out once you start it.

```sh
unibox apply --spec task.json
unibox run --spec '{"kind":"unibox.run/v1", ...}'
unibox validate --spec plan.json
cat plan.json | unibox validate --spec - --json
unibox apply --spec plan.json        # a plan saved, started again with no agent asked
```

## A task: `unibox.run/v1`

```json
{
  "kind": "unibox.run/v1",
  "name": "refunds",
  "env": "my2n-dev",
  "sandbox": "my2n-dev",
  "agent": "claude",
  "model": null,
  "effort": null,
  "resume": false,
  "rm": false,
  "prompt": "Implement refunds in ledger, log them in audit-log.",
  "repos": [
    { "repo": "ledger", "source": "clone",
      "branch": { "name": "feat/refunds", "create": true, "from": "develop" } },
    { "repo": "audit-log", "source": "mount",
      "branch": { "name": "feat/refunds", "create": true, "from": "main" } },
    { "repo": "standards", "source": "clone",
      "branch": { "name": "main", "create": false, "from": null } }
  ]
}
```

| Field | Value |
| --- | --- |
| `kind` | `unibox.run/v1` |
| `name` | the task's name: lower case letters, digits and dashes, at most 48; `null` has one made up |
| `env` | the env |
| `sandbox` | one of the env's sandboxes; `null` is the one its tasks go to - the context's when it is this env's, else the env's own |
| `agent` | `claude`, `codex`, `copilot` or `opencode`, one that sandbox has; `null` is its agent, or a resumed task's last |
| `model` | the model the agent runs on; `null` is its default |
| `effort` | the reasoning effort: `none`, `minimal`, `low`, `medium`, `high`, `xhigh` or `max`; `null` is its default |
| `resume` | `true` goes on with the task of that name, as `unibox resume`; its `repos` are `[]` |
| `rm` | `true` removes the task when its session ends |
| `prompt` | the agent's first message; `""` has it wait for you |
| `repos` | what the task holds; `[]` for a task of no repository |
| `files` | a directory of this machine, by its whole path, whose files are copied into the task's own directory, beside its repositories, before the agent starts: skills or notes for this task alone. The one field that may be left out; a plan's tasks cannot say it |

Each repository:

| Field | Value |
| --- | --- |
| `repo` | a name of the env's index, a checkout's path, or an HTTPS URL |
| `source` | `clone` from the forge into the sandbox, or `mount` your checkout as it is |
| `branch.name` | the branch it is worked on |
| `branch.create` | `true` makes the branch, on the forge too; `false` takes a branch there is |
| `branch.from` | where a new branch starts: for a clone, a branch of the forge, `null` its default; for a mounted checkout, the branch it is on, said or `null`. With `create` false, `null` |

Only what the spec names is held: the index's `default: always`
repositories are said in it like any other. A branch to create must not
be there yet - on the forge, nor in a mounted checkout - and one taken
must be there; a mounted checkout's new branch starts from the branch it
is on. `validate` and `run` ask the forge.

## A repository to index: `unibox.index/v1`

```json
{ "kind": "unibox.index/v1", "env": "my2n-dev", "name": "notes",
  "url": "https://gitlab.example.com/team/notes.git", "description": null }
```

Names a forge's repository in your index for the env, `default: off` -
taken by no new task unasked - as `unibox repo add` does. The env must
lack both the name and the address, and the forge must answer for it.
`description` says what it is, or `null`.

## Repositories to describe: `unibox.describe/v1`

```json
{ "kind": "unibox.describe/v1", "env": "my2n-dev", "repos": ["notes", "wiki"], "agent": null }
```

An agent of the env - `agent`, or `null` for the one that plans for
`unibox do` - reads the repositories of the env's index, all in one
session in a task of its own removed after, and writes each one's
description, as `unibox repo describe --ai` does one.

## Repositories to add to a task: `unibox.add/v1`

```json
{ "kind": "unibox.add/v1", "task": "ai-meetup",
  "repos": [ { "repo": "ai-meetup-ng-app", "source": "clone",
               "branch": { "name": "main", "create": false, "from": null } } ] }
```

Adds repositories to a task there is, as `unibox task add-repo` does -
also while its agent runs, which finds them in its directory at once.
Each repository is as in [`unibox.run/v1`](#a-task-unibox-run-v1), with
its source and branch; one the task holds already is refused.

An agent asked "add this repository here" puts a plan of this one step
for its own task, `$UNIBOX_TASK`, which you approve in a dialog over its
terminal in Rex. Elsewhere the plan waits, and the agent tells you to
approve it with `unibox plan ID`; a plan still waiting when its session
ends is rejected.

## Repositories to remove from a task: `unibox.remove/v1`

```json
{ "kind": "unibox.remove/v1", "task": "ai-meetup", "repos": ["ai-meetup-ng-app"], "force": false }
```

Takes repositories out of a task there is, by the names the task holds
them by, as `unibox task rm-repo` does - also while its agent runs. A
mounted checkout is unmounted, never deleted; a clone is deleted once
checked for work the forge lacks, and refused while there is some, unless
`force` discards it. A task keeps one repository at least.

An agent asked to remove a repository from its task puts a plan of this
one step for `$UNIBOX_TASK`, approved as an addition is. What a task
holds changes through unibox alone: its agent never clones a repository
into it, nor deletes or unmounts one, by hand.

## Ports: `unibox.port/v1`, `unibox.port-remove/v1`, `unibox.forward/v1`

```json
{ "kind": "unibox.port/v1", "scope": "env", "env": "my2n-dev",
  "name": "api", "port": 8080, "host_port": 8080, "default": "off" }
{ "kind": "unibox.port-remove/v1", "scope": "env", "env": "my2n-dev", "name": "api" }
{ "kind": "unibox.forward/v1", "sandbox": "my2n-dev", "on": ["vite"], "off": ["5005"] }
```

`unibox.port/v1` names a port of yours, as `unibox port add` does: `port`
is the sandbox's, `host_port` the one on your machine - the same number
unless you ask another. `scope` is `env`, `env-repo` - every env of the
env's repository - or `global` - every env, `env` `null`. `default` says
whether each start publishes it. For a port the env names already, on
that port, it says only that, as `unibox port default` does.
`unibox.port-remove/v1` forgets a port of yours, as `unibox port rm`
does; the team's stay.

`unibox.forward/v1` switches ports of a running sandbox - any of an
env's - while it runs,
as `unibox port on` and `off` do: each a port its env names, by its name
or the port in the sandbox it maps - `5173` is `vite`. One switched on
is published on the host port its mapping says, else on its own number,
and on another only as `name=HOST_PORT`. A plan of these steps alone is
done as it is put, asking nothing: "open the ports for vite" opens them
at once. Naming or forgetting a port, you approve; a port the env does
not name is refused, with the offer to name it first.

## A plan: `unibox.plan/v1`

```json
{
  "kind": "unibox.plan/v1",
  "summary": "Refunds here, beside it a review over login, docs in a new tab, a spike in its own session",
  "concerns": [],
  "steps": [],
  "blocks": [
    { "type": "split", "direction": "columns", "sizes": [50, 50], "children": [
      { "type": "origin", "spec": { "kind": "unibox.run/v1", "name": "refunds", "...": "..." } },
      { "type": "split", "direction": "rows", "sizes": [50, 50], "children": [
        { "type": "pane", "spec": { "kind": "unibox.run/v1", "name": "audit-review", "...": "..." } },
        { "type": "pane", "spec": { "kind": "unibox.run/v1", "name": "login", "...": "..." } }
      ] }
    ] },
    { "type": "tab", "title": "docs", "children": [
      { "type": "pane", "spec": { "kind": "unibox.run/v1", "name": "refunds-docs", "...": "..." } }
    ] },
    { "type": "session", "name": "spike", "children": [
      { "type": "tab", "title": "spike", "children": [
        { "type": "pane", "spec": { "kind": "unibox.run/v1", "name": "spike", "...": "..." } }
      ] }
    ] }
  ]
}
```

| Field | Value |
| --- | --- |
| `kind` | `unibox.plan/v1` |
| `summary` | what the plan does, in a line |
| `concerns` | what does not hold in what was asked, a sentence each; a plan with any cannot be started |
| `steps` | `unibox.index/v1`, `unibox.describe/v1`, `unibox.add/v1`, `unibox.remove/v1`, `unibox.port/v1`, `unibox.port-remove/v1` and `unibox.forward/v1` specs, done in order before any block opens; `[]` for none. A step, or a task of the plan, holds a repository an earlier step indexes by its name |
| `blocks` | where the terminals open, a tree; `[]` for a plan of steps alone |

Started, a plan does its steps, in order, then opens its blocks.

The blocks, each with exactly these fields:

| Block | Fields | What it is |
| --- | --- | --- |
| `origin` | `spec`, or `null` | the terminal the plan was asked in: its task runs right there; `null` leaves it as it is |
| `pane` | `spec` | a terminal running a task |
| `split` | `direction` (`columns` or `rows`), `sizes`, `children` | two blocks or more side by side or one above another; `sizes` are each one's percent, at least 10, adding up to 100 |
| `tab` | `title`, `children` | a new tab, holding one pane or split |
| `session` | `name`, `children` | a new session, holding tabs |
| `choice` | `children` | two blocks or more, of which you pick one; it opens where the choice stands |

Where each opens is where it stands in the tree. At the root of
`blocks`: `origin`, a `split` that holds origin - it splits your
terminal, origin where it stands in it - `tab`s of the session in use,
`session`s, or a `choice` of these. Origin is said once at most, and
never in a tab or session, which are new. A tab, or the split of origin,
holds at most 9 panes, a plan at most 12 tasks, and one choice.

A plan an agent puts to you from its session, through its socket, has
`origin` with `spec` `null`: its terminal is the agent's.

Each task's spec in a plan says its `name`, `sandbox` and `agent`, and
each new branch's `from`: a plan says what it does.

What unibox answers a plan's agent, and what `--json` prints after,
is in [JSON output and the socket](/reference/json).

## `unibox validate`

Checks a spec as unibox would before starting it: every field said and
none other; what it names there - the env, its sandboxes and their agents, the
repositories, the tasks to resume, names not taken, a checkout another
task mounts on another branch; each branch against the forge and the
checkouts; and what `unibox task check` says of each task. With
`--json`:

```json
{
  "api_version": 2,
  "kind": "unibox.plan/v1",
  "ready": false,
  "tasks": [
    { "name": "refunds", "ready": false, "needs": [
      { "code": "branch_exists", "repository": "ledger", "message": "branch feat/refunds is on the forge already; create false takes it" }
    ] }
  ]
}
```

It exits 4 when a task is not ready, or the spec does not hold - which,
with `--json`, is an error of code `spec_invalid`.

An agent's session - and the agent planning for `unibox do`, while it
plans - checks a spec the same way through its socket, before it puts a
plan to you: `POST /validate` answers this JSON, or 422
with what does not hold.
