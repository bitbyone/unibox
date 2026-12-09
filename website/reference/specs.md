# Specs: run and plan

A spec says a task, or a plan of tasks, as one JSON object: every field
said, `null` where it has no value, and no other field. What a spec does
is read off it, not off defaults. There are two:

- **`unibox.run/v1`** - one task, as `unibox run --spec` starts it.
- **`unibox.plan/v1`** - tasks laid out in terminals, as `unibox do`
  puts them to you. Each task in it is a `unibox.run/v1` spec, the same
  object `run --spec` takes.

`unibox validate --spec` checks either without starting anything.

```sh
unibox run --spec task.json
unibox run --spec '{"kind":"unibox.run/v1", ...}'
unibox validate --spec plan.json
cat plan.json | unibox validate --spec - --json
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
| `sandbox` | the env's sandbox; `null` is the env's |
| `agent` | `claude`, `codex`, `copilot` or `opencode`, one the sandbox has; `null` is the env's, or a resumed task's last |
| `model` | the model the agent runs on; `null` is its default |
| `effort` | the reasoning effort: `none`, `minimal`, `low`, `medium`, `high`, `xhigh` or `max`; `null` is its default |
| `resume` | `true` goes on with the task of that name, as `unibox resume`; its `repos` are `[]` |
| `rm` | `true` removes the task when its session ends |
| `prompt` | the agent's first message; `""` has it wait for you |
| `repos` | what the task holds; `[]` for a task of no repository |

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

## A plan: `unibox.plan/v1`

```json
{
  "kind": "unibox.plan/v1",
  "summary": "Refunds here, beside it a review over login, docs in a new tab, a spike in its own session",
  "concerns": [],
  "index": [],
  "describe": null,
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
| `index` | repositories to name in your index first, each `{"env", "name", "url", "description"}` - a forge's address the env's index lacks, `default: off`, which the plan's tasks may hold by that name; `[]` for none |
| `describe` | `null`, or `{"env", "repos", "agent"}`: an agent of the env - `null` for the one that plans - reads these repositories, of the index or the plan's `index`, all in one session after it, and writes each one's description |
| `blocks` | where the terminals open, a tree; `[]` for a plan that only indexes and describes |

Started, a plan indexes, then describes, then opens its blocks.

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

## `unibox validate`

Checks a spec as unibox would before starting it: every field said and
none other; what it names there - the env, its sandbox and agents, the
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
