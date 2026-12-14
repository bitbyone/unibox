# Repository Index

sbx knows the workspace a sandbox is created with. Unibox keeps, for each
env, an index of the repositories its tasks take by name: the team's, in
the env's repository, and each person's own. A name from the index works
wherever a repository does.

```sh
unibox task new payments --branch feat/pricing
unibox run --repo . --repo adrs
unibox task add-repo login web
```

## The team's

The team writes the index under `repos:` in `unibox.yaml` at the root of
the env's repository (every env) or in `<env>.unibox.yaml` beside the
env's sbxenv file (that env alone):

```yaml
# sandboxes/dev.unibox.yaml
repos:
  adrs:
    url: https://github.com/acme/adrs.git
    ref: main
    default: always
    description: Architecture decisions
  spec:
    url: https://github.com/acme/spec.git
    default: on
    context: true
    description: Product specification
  payments: https://github.com/acme/payments.git
  web: {url: https://github.com/acme/web.git, description: The web front end}
```

| Key | Meaning |
| --- | --- |
| `url` | a forge address, cloned in the sandbox; or a directory of the machine (`/…`, `~/…`), mounted |
| `ref` | the branch a task works on; unset, the forge's default branch |
| `default` | `always`: every new task takes it, also `unibox run`; `on`: picked to begin with in `task new`, and by `run --defaults`; `off` (the default): only when named or picked |
| `context` | `true`: the task reads it - it stays on its `ref`, gets no task branch and is never pushed to. Unset, true for `always` and false otherwise |
| `description` | shown in the lists, and told to `unibox do`'s agent, which finds a repository by it: say what you call it, as "the ng frontend". A person's own description (`unibox repo describe`) comes after it, never in place of it |
| `instructions` | what the agent is told of it; see [Agent instructions](./instructions) |

sbx does not read these files, so a teammate without unibox is not
affected by them.

## Yours

Your own entries go in `~/.config/unibox/config.yaml`, for every env or for
one, and win over the team's. The commands write them:

```sh
unibox repo add notes https://github.com/jdoe/notes.git --default on --every-env
unibox repo add api ~/code/api                 # a directory of yours: mounted
unibox repo default spec off                   # your default over the team's
unibox repo default spec -                     # the team's again
unibox repo default notes always -g            # one of yours for every env
unibox repo describe fe-my2n "the ng frontend" # what you call it, for unibox do
unibox repo describe fe-my2n --ai              # unibox do's agent reads it and writes it
unibox repo rm notes
```

A tool that works with a repository can add it by its address alone -
cloned by tasks, no checkout needed - for an env or with `-g` for every
env, and describe it in the background by the same address, which is
found wherever it is named; adding it again adds nothing, a checkout of
yours of the same address is found rather than replaced, and a name
another address has is never taken over:

```sh
unibox repo add https://gitlab.example.com/ng/fe-my2n.git -e work --json   # {"repo": "fe-my2n", "added": true, ...}
unibox repo describe https://gitlab.example.com/ng/fe-my2n.git --ai --json
```

A checkout of yours of a repository named by its address, added unnamed,
is recorded as that repository's checkout rather than named a second
time: tasks mount it from then on, and `m` in `unibox task new` clones
it from the forge instead. An entry that named the checkout before is
taken into it - what it said kept - and forgotten; a checkout no longer
there is as if never said, the repository cloned again.

```sh
unibox repo add -g ~/code/fe-my2n    # repository fe-my2n is mounted from ~/code/fe-my2n, your checkout of it, for every env
```

```term
$ unibox repo
[blue]repositories of env dev[/]

  REPO      LOCATION                              ROLE     REF   DEFAULT      FROM              ABOUT
[blue]>[/] [b]adrs      https://github.com/acme/adrs.git      context  main  always       the env's         Architecture decisions[/]
  api       [dim]~/code/api[/]                            work     -     [dim]off[/]          yours
  notes     [dim]https://github.com/jdoe/notes.git[/]     work     -     on           yours, every env
  payments  [dim]https://github.com/acme/payments.git[/]  work     -     [dim]off[/]          the env's         Payments service
  spec      [dim]https://github.com/acme/spec.git[/]      [dim]context[/]  -     [dim]off (yours)[/]  the env's         Product specification
  web       [dim]https://github.com/acme/web.git[/]       work     -     [dim]off[/]          the env's         The web front end

[key]↑/↓ j/k[/] move · [key]/[/] filter · [key]n[/] new task with it · [key]enter[/] off/on/always · [key]a[/] add · [key]d[/] remove yours · [key]q[/] quit
```

## task new

`unibox task new` offers the index on one screen. Each row shows where the
repository comes from (`clone` or `mount`), its role, the branch it will
get - `default` for the forge's default branch - and, under REMOTE, what
becomes of that branch on the forge: `create`, made there as the task
starts; `local`, in the sandbox's clone or your checkout alone; `exists`,
there already. `p` switches between `create` and `local`. It says nothing
to the agent: whether it pushes later is up to its instructions and its
token. What is picked stands in a panel of its own above the rest,
in the order picked - a few rows of it, scrolled to the one last picked -
so it is seen whatever the list below; `1` and `2` go between the two
panels, each keeping its row. LOCATION says where a repository is: your checkout on this
machine, under `~`, else the forge it is cloned from; `e` expands a row,
showing its whole path and, for a checkout, its forge address too. The
task's name stands at the top as it will be.

```term
$ unibox task new
[blue]New task in env dev[/]                                          task [b]payments-40d7f34f[/] [dim](generated)[/]

  task    [dim]generated from its repositories and branches[/]

     REPO      LOCATION                              ROLE     FROM   BRANCH                REMOTE  ABOUT
  [key][1][/] [dim]picked · 3[/]
  [ok]✓[/]  adrs      [dim]https://github.com/acme/adrs.git[/]      [dim]context[/]  clone  main                          always · Architecture decisions
  [ok]✓[/]  payments  [dim]https://github.com/acme/payments.git[/]  work     clone  [dim]main → [/]feat/pricing   [ok]create[/]  Payments service
  [ok]✓[/]  spec      [dim]https://github.com/acme/spec.git[/]      [dim]context[/]  clone  [dim]default[/]                       Product specification

  [key][2][/] [b]to pick from · 2[/]
[blue]>[/] [dim]•[/]  [b]api       ~/code/api                            work       mount  main[/]
  [dim]•[/]  web       [dim]https://github.com/acme/web.git[/]       work     clone  [dim]default[/]                       The web front end

[dim]3 picked · new branches in 1, created on the remote in 1[/]
[key]↑/↓ j/k[/] move · [key]1/2[/] picked/the rest · [key]space[/] pick · [key]c[/] work/context · [key]m[/] mount/clone · [key]b[/] branch · [key]B[/] branch of picked · [key]p[/] remote · [key]t[/] task name · [key]r[/] hide recent · [key]e[/] expand · [key]/[/] search · [key]enter[/] start · [key]q[/] cancel
```

- Each repository gets its own branch: `b` types the one under the
  cursor's, picking it, and `B` one for every picked repository worked
  in. As you type, the branches the repository has are offered below,
  filtered by what is typed - a checkout's own and its forge's as it last
  fetched them, a clone's asked of its forge - and
  `+ new <branch> from <branch>` when none has the name; `↑/↓` choose,
  `tab` completes, `ctrl+u` clears and enter with nothing typed leaves
  the repository its own.
- BRANCH shows a branch to be made as `from → new`: a checkout's from the
  branch it is on, as `git switch -c` makes it; a `create` clone's from the
  forge's default, where it is made; a `local` one from its `ref`, in
  the sandbox's clone alone. A branch the forge has already is shown as it
  is, REMOTE `exists`: there is nothing to make there.
- A context repository keeps its `ref`, or takes a branch it has with `b`;
  `B` leaves it be.
- A generated task name follows the first repository you picked by hand
  and work in, so two tasks on the same decisions stay apart.
- A task may hold no repository: with nothing picked, enter starts one
  that is a directory of its own, `/work/<task>`, named as typed after `t`
  or with a name made up, such as `brave-otter`; `unibox task add-repo`
  adds repositories to it later. An env whose index names none opens the
  screen all the same.
- A task's session starts in its one repository, but one only read - a
  context repository alone - is no place to work, so it starts in the
  task's directory above it.
- A forge is asked for its branches only as a branch is typed for one of
  its repositories. As the task starts, unibox looks once, with git,
  whether a branch typed without them listed exists already in a
  repository worked in, and asks whether to work on it there.

## Recent repositories

Every repository a task of yours has held - a checkout mounted or cloned,
or a forge's address - is remembered with the env of the task's sandbox,
the newest first, also after the task is gone. Only the env's own are
offered: a sandbox of another env may reach neither the forge nor the
secrets they need. The screen lists them beside the index, first among
those to pick from and the newest first, ahead of the index's ones not used lately,
as a new task most often goes on with what was just worked in; `r` hides
them and shows them again, and `/` searches them either way, by name or
path. A recent one is
mounted when its checkout is still on this machine, else cloned; `m`
switches a checkout between the two, cloning from its `origin`. `a` adds
the one under the cursor to the env's index in your config.yaml, as
`unibox repo add` would, where it is listed from then on, and `d`
forgets it.

```sh
unibox repo recent                 # this env's, the newest first
unibox repo recent --all           # every env's
unibox repo recent rm ~/code/old   # forget one, by its path or address
```

One a task holds now stays recent while the task does. The task list's
`r`, which adds repositories to a task, offers them alike.

`unibox task new .` adds the current checkout as the first row, mounted
and picked, on its own branch until `b` or `B` types one. A checkout of a
repository the index clones takes that row's place and name.

Named, without the screen, `task new` takes those named and the `always`
ones, with `--branch` - the branch of every one worked in, as `B` gives
it on the screen, where it stands typed - `--task` and `--no-push`; with none of them,
`unibox task new --task scratch` is a task of no repository.

## In run

`unibox run` takes the `always` repositories beside what it mounts or
clones. `--defaults` adds the `on` ones; `--only` takes nothing of the
index but what is named.

| | `always` | `on` | `off` |
| --- | --- | --- | --- |
| `unibox run` | yes | | |
| `unibox run --defaults` | yes | yes | |
| `unibox run --only` | | | |
| `unibox task new` (screen) | picked | picked | offered |
