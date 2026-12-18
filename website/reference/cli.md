# Command Line

## Conventions

Commands are a noun, then a verb (`unibox sandbox stop`). `run`, `resume`,
`init`, `doctor`, `context`, `config`, `prune`, `destroy` and `version`
stand alone.

`-s`/`--sandbox` is the sandbox a command works in; `-e`/`--env` the env a
new sandbox is created from. Left out, `-s` comes from `UNIBOX_SANDBOX`,
the [context](#unibox-context), or the only sandbox; `-e` from
`UNIBOX_ENV`, the context, or the only env.
`unibox sandbox rm` always names its sandbox, and `unibox task ls` lists
every sandbox unless given `-s`.

A noun alone at a terminal (`unibox task`, `sandbox`, `env`, `var`,
`secret`, `network`, `port`, `repo`, `skill`, `context`) opens a list to act on by
keys; elsewhere it is the noun's `ls`. `↑` `↓` or `j` `k` move, `q` or
`esc` leave, `d` removes after `y`; in the `env`, `var`, `secret`,
`network`, `repo`, `skill` and `context` lists `/` filters. A list of an
env's or a sandbox's has a tab for each, opening on `-e`'s or `-s`'s, else
the context's, marked `●`; `←`/`→` turn to another without changing the
context (see [Interactive lists](/guide/interactive#tabs)). In `repo`,
`var`, `secret` and `port` the rows are grouped by where each is said,
and `v` shows the env's own alone.

### Global flags

| Flag | Meaning |
| --- | --- |
| `--json` | versioned JSON output, no prompts; every object has `api_version` |
| `-y`, `--yes` | accept prompts; never discards work |
| `-h`, `--help` | help |
| `-v`, `--version` | the release (top level only) |

### Exit codes

| Code | Means |
| --- | --- |
| `0` | success |
| `1` | error |
| `4` | refused or not found (missing env, sandbox, arg or token; unpushed work; busy sandbox; confirmation required; `doctor` failed) |
| the agent's | `run` and `resume` exit with the agent's status |

With `--json`, a failure is `{"api_version", "code", "message"}`.

## Setting up

### `unibox init`

```
unibox init [directory|file|git-address] [--no-input] [--file <file>...] [--var <name>=<value>...]
```

Sets up a team's env repository: the current one, the path given, or a git
address cloned into `~/.local/share/unibox/repos/<host>/<path>`. Steps:
sbx (installed, signed in, SSH agent), Envs, Values, Secrets, Sandboxes.
Running it again adds only what is new.

| Flag | Meaning |
| --- | --- |
| `--no-input` | ask nothing (also without a terminal); fail naming what is missing |
| `--file <file>` | set up this sbxenv file rather than each found (repeatable) |
| `--var <name>=<value>` | a value for each env asking for it (repeatable) |

### `unibox doctor`

```
unibox doctor [-e <env>] [-i]
```

Checks sbx (installed, `sbx diagnose`, version 0.51.0 or newer, host
commands setting, SSH agent), `vars.toml`, each env (files, args,
`sbx env plan`, secrets, drift, cloned repository behind), and each
sandbox (still in sbx, mounts). Names the fix for each finding. `-e`
checks one env. `-i` then offers, problem by problem, to run the unibox
command that fixes it - `sandbox recreate` for a changed env, `secret
set`, `network init`, `env update`, `config set`, `var rm`, `prune` - at a
terminal; what needs a value of yours stays a hint. Exits `4` on a
failure, without `-i`.

### `unibox env`

```
unibox env
unibox env add [env] [file...] [--name <sandbox>] [--default]
unibox env ls
unibox env show [env]
unibox env update [env]
unibox env branch [branch] [-e <env>] [--default]
unibox env rm <env>
```

An env names one or more sbxenv files, merged by sbx in order. Kept in
`config.yaml`.

- `add` - add an env or change its files. Without a file, the one sbxenv
  file in this directory; without a name, the file's `name:`.
  `--name` sets the sandbox's name; `--default` makes it the context, as
  the first env added is.
- `ls` - list envs.
- `show` - what the files declare (args, kits, agent, ports) and what you set.
- `update` - fast-forward the env repositories and say what changes. A
  checkout of your own only when clean and tracking a remote branch.
- `branch` - put the repository unibox cloned the env from on a branch of
  its remote, such as a merge request's, and offer to recreate the
  sandboxes it changes; every env of the repository goes with it.
  Without a branch, pick one at a terminal (newest first, `/` filters),
  or list them elsewhere. `--default` goes back. `update` follows the
  branch, rebased or not. A checkout of your own is not switched: the
  branch is tried in a worktree of unibox's the envs are taken from
  meanwhile, and `--default` goes back to the checkout.
- `rm` - forget an env; files and sandbox stay.

`ls` and the list have a row for each sandbox of an env, and one for an
env with none made yet (*not made*): the default is one sandbox, so of
two sandboxes of one env either may be it.
List keys: `enter` show, `m` make the row's sandbox the default (the
context, as `unibox context use -s`), `u` update, `b` try a
branch, `c` create a sandbox, `i` init, `d` forget. The sbxenv files of
the envs' repositories no env is set up from are listed as *not set up*;
`i` sets one up.

### `unibox var`

```
unibox var [-e <env> | -g] [--env-repo]
unibox var ls [-e <env> | -g] [--env-repo]
unibox var set <name> <value> [-e <env> | -g] [--env-repo]
unibox var rm <name> [-e <env> | -g] [--env-repo]
unibox var move <name> env|env-repo|every [--from env|env-repo|every] [-e <env>]
```

Your values for an env's args, in `vars.toml`. `-g`/`--global` is for
every env declaring the arg, `--env-repo` for every env of the env's
repository that declares it; an env's own value wins over both, and the
env repo's over the global one. A value starting with
`secret:` is refused. `move` moves a value of yours to the env alone,
every env of its env repo, or every env; it is the one the env reads,
or with `--from` the one said there. A repository, port or skill moved
where you say it already keeps what you say there, the moved one filling
in the rest. List keys: `enter` set, `a`
add, `d` remove, `s` move, `v` the env's own.

### `unibox author`

```text
unibox author [-e <env>] [-s <sandbox>]
unibox author set "Name <email>" [-e <env>] [-s <sandbox>] [--scope global|env|sandbox]
unibox author rm [-e <env>] [-s <sandbox>] [--scope global|env|sandbox]
```

Who your commits in a sandbox are by, in `vars.toml`: for every env
(`--scope global`), for one env (`env`, the default) or for one sandbox
(`sandbox`), each winning over the one before. Every session commits as
it, in each repository of the task and in the sandbox's global git
configuration. Without one, a repository commits as its git
configuration on your computer says. An env whose `unibox.yaml` says
`author: required` asks for one at `init`, `sandbox create` or the first
run, offering your global git user, and keeps it for the env.

### `unibox co-author`

```text
unibox co-author [on|off|default] [-e <env>]
```

Whether an agent's commits name it co-author, for every env or, with
`-e`, for one env over every env's, as `co_author` in `vars.toml`. On,
the default, each agent does as its own settings say; off, a commit hook
takes out the `Co-authored-by` line an agent adds of itself, whatever its
settings say. `default` forgets the env's own, or every env's. Without
an argument it shows what holds. It holds from the next session.

### `unibox secret`

```
unibox secret [-e <env>] [-s <sandbox>] [-a]
unibox secret ls [-e <env>] [-s <sandbox>] [-a]
unibox secret set [service...] [-e <env>] [-s <sandbox>] [--all] [-g] [--command <cmd>] [--scope global|env|sandbox]
unibox secret rm <service...> [-e <env>] [-s <sandbox>] [--scope global|env|sandbox]
```

The tokens a sandbox needs: the one `-s` names, else the one you work in
(`UNIBOX_SANDBOX` or the context's) when it is of the env, else the one
the env makes; the env is `-e`, else that sandbox's. `ls` lists them and whether sbx has
each. `set` has sbx ask for the missing ones (or those named) on this
terminal; without a terminal, one service's token may be piped in. Before
sbx asks, `set` offers to open the page where a new token is made, when it
knows one: GitHub's for `github` and `copilot`, and those the team names
under `secrets:` in its `unibox.yaml` files.

| Flag | Meaning |
| --- | --- |
| `--all` | ask for optional tokens too |
| `-g`, `--generate` | open the page where a new token is made without asking, then ask for it |
| `--command <cmd>` | store a command sbx runs on the host for the token; one service |
| `--scope <scope>` | `global` (default), sbx's for every sandbox; `env`, the env's sandboxes' own; `sandbox`, one sandbox's own (`-s`, default the env's), over its env's. Without `--command` the system's keychain asks for it and keeps it |

`-a`, `--all` lists instead every token kept - global, each env's and
each sandbox's, and those sbx keeps for one sandbox - and every one a
sandbox needs that is kept nowhere, each with the sandboxes that take it.
At a terminal it is a list: `enter` stores the token again where it is
kept, or one kept nowhere where you pick; `s` changes its scope, for one sandbox
that takes it, between global, the env and the sandbox; `d` forgets it.

`rm --scope env|sandbox` gives the scope the token over it again, and
takes out of the keychain what unibox stored there. A sandbox removed
takes its own tokens with it.

List keys: `enter` store, `g` generate a new token, `c` store a command,
`s` change scope: global, the env or the sandbox.

## Tasks

### `unibox run`

```
unibox run [directory|url] [-- agent-args...] [flags]
```

Prepares a task and runs its agent, or a shell, in this terminal. The
argument is the repository - a directory, an HTTPS URL or a name of the
env's index, the current directory as `.`; several are named with
`--repo`, which does not mix with the argument. With none, the task holds
no repository of yours and gets a name made up, as `--bare`'s does. A new task also takes the
index's repositories that say `default: always`, cloned beside what it
mounts, unless `--only`. Arguments after `--` go to the agent.

| Flag | Meaning |
| --- | --- |
| `-e`, `--env <env>` | env to create the sandbox from |
| `-s`, `--sandbox <name>` | sandbox to work in |
| `--shell` | a shell in the task's directory instead of the agent |
| `--new` | start claude or codex afresh rather than on the last conversation it had in the task, which it otherwise continues |
| `--rm` | remove the task once the session ends, unless a clone holds uncommitted files, unpushed commits or stashes |
| `--prompt <text>` | a first message the agent starts on, in its interactive session |
| `--model <name>` | the model the agent runs on, as it names them, rather than its default |
| `--effort <level>` | the reasoning effort it runs with, such as `low`, as its model takes |
| `--agent <name>` | `claude`, `codex`, `copilot` or `opencode`, when the sandbox has it (default: the task's last, else the env's) |
| `--task <name>` | the task's name, unique across sandboxes (default: first repository and a digest) |
| `--mount` | mount the host's directories (default for directories) |
| `--clone` | clone from the forge inside the sandbox; after a `--repo`, that repository only |
| `--repo <[dirname=]source>` | a directory, HTTPS URL or a name of the env's index; repeat for several |
| `--defaults` | take also the index's repositories that say `default: on`, as `task new` picks them (those that say `always` come anyway) |
| `--only` | take only the repositories named, not even those that say `always` |
| `--bare` | a task of no repository, a directory of its own, named by `--task` or with a name made up |
| `--branch <name>` | before all `--repo`: shared branch; after one: that repository's (default: current branch, or the forge's default) |
| `--author "Name <email>"` | commit author |
| `--push` | push the selected local branches first; create a missing one from local HEAD (or a URL's default tip); never forces; after a `--repo`, only that repository's branch, made on the forge when missing |
| `--ignore-local` | use the forge's version despite local changes |
| `--spec <json\|file\|->` | the task as a `unibox.run/v1` spec, which says all of it, so no other flag goes with it. [Specs](/reference/specs) |
| `--acp` | run the agent as an [Agent Client Protocol](https://agentclientprotocol.com) server on the standard input and output, for a program to drive: it sends the prompts and picks the model, so no prompt, model or agent arguments go with it; goes with `--spec`, whose prompt is then empty. Claude Code and Codex need the ACP project's adapters, `claude-agent-acp` and `codex-acp`, in the sandbox; copilot, opencode and Antigravity's `agy` serve ACP themselves |

### `unibox do`

```
unibox do ["what you need"] [--agent <name>] [--model <name>] [--effort <level>] [--chat]
```

Asks the agent of the sandbox you work in, once and headless, to plan
what you need as tasks from what unibox has, and shows the plan: start
it, redefine what you asked, change it in a sentence, or leave it; a plan
with concerns does not start. Started, each task opens in Rex as its
`unibox.plan/v1` spec lays it out, the one in your terminal right there. `--agent` is the agent that plans
(default: the team's `do_orchestrator.agent`, else the sandbox's), `--model` its model
(default: your `do_model` for the env, else for every env, else the
team's), `--effort` its reasoning effort (default: the team's);
`--chat` plans in a conversation instead, approved in a dialog over it.
`-y` starts the plan unasked. Alone at a terminal, it is a form of all
these and what you need. [Planning Work: do](/guide/do#the-form)

### `unibox validate`

```
unibox validate --spec <json|file|-> [--json]
```

Checks a spec of any kind - `unibox.run/v1`, `unibox.index/v1`,
`unibox.describe/v1`, `unibox.add/v1`, `unibox.remove/v1`,
`unibox.port/v1`, `unibox.port-remove/v1`, `unibox.forward/v1` or
`unibox.plan/v1` - as unibox would before doing
it - every field said, what it names there, each branch against the
forge and the checkouts, each address to index answered for, and what
`task check` says of each task - and does nothing. Exits 4 when a task is not ready.
[Specs](/reference/specs#unibox-validate)

### `unibox apply`

```
unibox apply --spec <json|file|->
```

Does what a spec says, checked first as `validate` checks it: a
`unibox.run/v1` task starts here; a `unibox.index/v1` repository is
indexed; `unibox.describe/v1` repositories are described in one agent's
session; `unibox.add/v1` repositories are added to a task, and
`unibox.remove/v1` ones taken out of it; `unibox.port/v1`,
`unibox.port-remove/v1` and `unibox.forward/v1` name, forget and switch
ports; a `unibox.plan/v1` plan is put to you as `unibox do` puts one -
`-y` starts it unasked - then carried out: its steps, then its
terminals. [Specs](/reference/specs)

### `unibox plan`

```
unibox plan [plan]
```

Puts a plan an agent proposed to you: by its id, or without one, the
plans waiting, the one you pick. Started, its tasks open as `unibox do`
opens them; rejected, the agent asks what to change.

### `unibox resume`

```
unibox resume [task] [-- agent-args...] [--agent <name>] [--shell] [--new] [--rm]
```

Runs a prepared task's agent again, or with `--shell` a shell, in its
sandbox. `--agent` picks another agent the sandbox has; the task keeps it.
Without a task at a terminal, lists tasks to pick.

### `unibox task`

```
unibox task [-s <sandbox>]
unibox task new [repo|directory...] [-e <env>] [-s <sandbox>] [--branch <b>] [--no-push] [--task <name>] [--agent <a> | --shell] [--rm]
unibox task ls [-s <sandbox>]
unibox task check [directory|url] [-- agent-args...] [flags]
unibox task prepare [directory|url] [-- agent-args...] [flags]
unibox task add-repo <task> [directory|url] [flags]
unibox task rm-repo <task> <repo> [--force]
unibox task rename <task> [name] [--reset]
unibox task instructions <task> [--agent <a>] [--paths]
unibox task rm <task> [--force]
```

- `new` - a task on repositories of the env's index (`unibox repo`), a
  forge's cloned and a directory mounted, and on checkouts of yours named
  as directories (`unibox task new .`): each is mounted, offered first and
  picked, on its own branch until `b` or `B` types one; one whose forge the index
  names takes that repository's place and name. At a terminal one screen, what is picked in a panel above the rest - `1`
  and `2` go between them - `space` pick, `c` work/context, `m` mount or clone a checkout, `b` the branch of the row under the cursor (picking it), `B` the
  branch of every picked one worked in - each offering the branches the
  repository has, filtered as typed - `t` the task's name, `p` whether a row's branch is created on the remote, `/` search (`esc` keeps the search, a second clears it, a third leaves) -
  the repositories your tasks have held too - `r` hide or show those recent ones, listed first among those to pick from, the newest first,
  `a` add the recent one under the cursor to the index, `enter` start; each row shows
  the branch it gets (`default` for the forge's default, `from → new` for
  one made) and under REMOTE whether it is created on the forge (`create`), made
  locally alone (`local`) or there already (`exists`), and the
  task's name stands at the top; a forge is asked for its branches only as
  one is typed for it. As it starts, a branch typed without them listed
  that exists already in a repository worked in is asked about (`--yes`
  takes it), once. Named, or
  without a terminal, the task takes those named and every one that says
  `always` - with no name of the index given, those that say `on` as
  well; `--branch` (every one worked in; on the screen it stands typed, as
  `B` gives it; default: each its ref, its checkout's branch or the
  forge's default), `--task` and `--no-push` (make the branch in the
  sandbox or the host's checkout alone, never on the forge) say the rest.
  A context repository keeps its ref and is never pushed to. Then it runs
  as `run` does.
- `ls` - prepared tasks, in every sandbox or with `-s` in one.
- `instructions` - the files the task's agent (or `--agent`'s) reads its
  instructions from when a session starts, in the order it reads them,
  each once: its home's, with the kits' guidance sbx writes there, the
  session directory's and its repository's. The task's `AGENTS.md`, which
  unibox writes before each session from its repositories and the
  `instructions:` of the team's files, yours and the index, is shown as
  the next session gets it. Read in the running sandbox; a
  stopped one shows only what unibox writes. `--paths` lists the files.
- `check` - what a task needs before it can start; changes nothing. Takes
  `run`'s flags except `--shell` and `--agent`. Codes:
  `runtime_unavailable`, `network_policy`, `arg_missing`, `arg_invalid`,
  `env_changed`, `branch_not_pushed`, `branch_missing`, `uncommitted`,
  `local_commits`, `remote_check_pending`, `branch_switch`.
- `prepare` - set the task up (mount or clone) and print it; takes the same
  flags as `check`.
- `add-repo` - add repositories, even while the agent runs, mounted or
  cloned like the first. Flags: `--repo`, `--branch`, `--author`, `--push`,
  `--ignore-local`. Picked in the task list, each is mounted or cloned as
  its row says.
- `rm-repo` - take a repository out of a task, even while the agent runs:
  a mounted directory is unmounted, a clone deleted after checking for
  unpushed work; `--force` discards it. A task's only repository stays.
- `rename` - an alias usable wherever the ID is; the ID and `/work/<id>`
  stay. `--reset` removes the alias.
- `rm` - remove a task after checking for running sessions and unpushed
  work; `--force` discards them. Mounted directories are unmounted, never
  deleted.

Tasks stand the most recently used first, those a session runs in now
before all; USED says when a session last started or ended. List keys:
`enter` resume, `t` new task (`task new` in the sandbox of the
one under the cursor), `a` attach another agent (`←` `→` or `h` `l`),
`r` add repositories of the env's index (picked as in `task new`, seen at
once by a running agent), `u` remove a repository, `s` shell, `n` rename,
`d` remove. A removal refused, as the task holds work the forge lacks, says
why in red: `enter` or `esc` goes back to the list, `f` removes it with
its work once you type `force`.

## Sandboxes

### `unibox sandbox`

```
unibox                      # alone at a terminal: the same list
unibox sandbox
unibox sandbox ls
unibox sandbox create [name] [-e <env>] [--cpus <n>] [--memory <size>] [--author "Name <email>"] [--adopt]
unibox sandbox inspect [sandbox]
unibox sandbox shell [sandbox]
unibox sandbox start [sandbox]
unibox sandbox stop [sandbox]
unibox sandbox recreate [sandbox] [--force]
unibox sandbox resources [sandbox] [--cpus <n>] [--memory <size>]
unibox sandbox rm <sandbox> [--force]
```

- `ls` - unibox's sandboxes and their state in sbx.
- `create` - a sandbox from an env, without a task. `--cpus` (count, `0`
  for all, or a share like `50%`) and `--memory` (size like `16g`, or a
  share) set its own resources; `--author` its own commit author. `--adopt`
  takes over a sandbox made with sbx; unibox never recreates it and
  removes it only with `--force`.
- `inspect` - what unibox records about it.
- `shell` - an interactive shell; counts as a session.
- `start` - start it with no session and keep it running until `stop`,
  whatever `stop_idle` says: for a server in it, an editor over SSH or a
  published port. sbx runs it detached (`sbx run -d`). `ls --json` says
  it as `keep_running`.
- `stop` - stop an idle sandbox, one started to run too; the disk stays.
  After it, the sandbox stops with its last session again.
- `recreate` - remove and create again from the env and your values as
  they are now, after checking for sessions and unpushed work; `--force`
  discards the unpushed work. Tasks come back; anything else in the
  sandbox is lost.
- `resources` - show or set its CPUs and memory, over the env's; `-`
  restores the env's. Kept in `vars.toml`, applied at the next recreate.
- `rm` - remove after checking for sessions and unpushed work; `--force`
  discards them, and removes an adopted sandbox.

List keys: `enter` tasks, `m` make default (the context commands work
in when not told), `s` shell, `p` ports, `i` inspect, `r`
resources (then offers a recreate), `b` keep running, `x` stop, `c` recreate, `d` remove.

### `unibox port`

```
unibox port [-s <sandbox>]
unibox port ls [-s <sandbox>]
unibox port on [name[=host_port]...] [--map <mapping>...] [-s <sandbox>]
unibox port off [name[=host_port]...] [--map <mapping>...] [-s <sandbox>]
unibox port default <name> on|off|- [-e <env>] [--env-repo]
unibox port move <name> env|env-repo|every [--from env|env-repo|every] [-e <env>]
```

Publishes a running sandbox's ports on the host's loopback until it stops;
the next start goes back to the named ports in the files (see
[Ports](/guide/ports#named-ports)). `name=HOST_PORT` uses another host
port; `--map` (repeatable) a mapping no file names, as
`[[HOST_IP:]HOST_PORT:]SANDBOX_PORT[/PROTOCOL]`. `ls` lists ports, where
each is named, and URLs. The list has a tab for each sandbox. List keys:
`enter` or `x` switch, `←`/`→` (`h`/`l`) another sandbox's tab, `s` move
a port of yours (`e` the env, `r` its env repo, `g` every env; as
`port move`), `m` on at a host port typed there (as `name=HOST_PORT`), `d` on
or off at each start, for you (as `port default`), `enter` or `q` leave.
`default` writes whether a named port is on at start into your
`config.yaml` under the env, or with `--env-repo` for every env of its
repository; `-` takes it back to the team's.

### `unibox network`

```
unibox network [-s <sandbox>]
unibox network init [balanced|allow-all|deny-all]
unibox network ls [-s <sandbox>] [--all]
unibox network allow <host...> [-s <sandbox> | -e <env> | -g] [--protocol tcp|udp|tcp,udp]
unibox network deny <host...> [-s <sandbox> | -e <env> | -g] [--protocol tcp|udp|tcp,udp]
unibox network rm <host...> [-s <sandbox> | -e <env> | -g]
unibox network move <host>... sandbox|env|every|env:<name>|sandbox:<name> [-s <sandbox> | -e <env> | -g]
unibox network export [-s <sandbox>]
```

`init` chooses, once, the policy every sandbox starts from, which sbx
creates no sandbox without; at a terminal it asks. The rest are your
network rules, kept in `config.yaml` for a sandbox, with `-e` every
sandbox of an env, or with `-g` every sandbox; unibox gives each of its
sandboxes its rules as it starts and at once while it runs, a sandbox's
over its env's over every sandbox's. A sandbox's own go with it. `move`
moves your rule to another of those scopes. `ls` lists your rules, rules added
with sbx, and hosts refused lately; `--all` adds the env's and sbx's
defaults. `deny` wins over the env. `rm` removes your rule or an sbx one
for the sandbox; with `-e` or `-g` only your rule said there, leaving
what sbx was given for a sandbox itself. A host is `name`, `*.name`, `**.name` or `name:port`;
`--protocol` defaults to `tcp`. `export` writes the rules the env's kits
lack, and the hosts refused lately commented out, as a kit's
`network-policy@2` entry; `--json` gives them as `allow`, `deny` and
`refused`. The list has a Global tab of your rules for every sandbox,
then one for each sandbox, its rules grouped by scope. List keys: `a`
allow (a refused host as refused, on any port or with its subdomains;
any other typed), `n` deny, `s` move, `d` remove, `x` export, `v` the
sandbox's own, `space` pick: in `[1] picked` the keys act on every row
picked.

### `unibox repo`

```
unibox repo [-e <env>]
unibox repo ls [-e <env>]
unibox repo add [name] <url|directory> [--ref <branch>] [--default always|on|off] [--context true|false] [--description <text>] [-e <env> | -g, --every-env | --env-repo]
unibox repo default <name> always|on|off|- [-e <env> | -g, --every-env | --env-repo]
unibox repo move <name> env|env-repo|every [--from env|env-repo|every] [-e <env>]
unibox repo describe <name|directory|url> <text>|- [-e <env>]
unibox repo describe <name|directory|url> --ai [-e <env>] [--json]
unibox repo rm <name> [-e <env> | -g, --every-env | --env-repo]
unibox repo recent [-e <env> | --all]
unibox repo recent rm <path|url>... [-e <env> | --all]
```

The repositories an env's tasks are given by name: the team's under
`repos:` in its `unibox.yaml` files, yours in `config.yaml` for every env,
for every env of the env's repository (`--env-repo`) or for one, over the
team's. A forge address is cloned, a directory of this
machine mounted. `--ref` is the branch a task works on (default: the
forge's default branch). `always` has every new task take one, cloned
beside what it mounts; `on` has `task new` pick it to begin with, and
`run`, `prepare` and `check` with `--defaults`; `off` (the default) only
when picked or named. `context` - unsaid, true for `always` - is one a
task reads: it keeps its ref and is never pushed to. A name works
wherever `run`, `prepare`, `check` and `add-repo` take a repository.
`unibox repo add .` names the checkout you are in, `-g` for every env:
without a name it is named after the checkout's directory or the
address, and a directory is kept as its checkout's top under `~`, the
same from wherever a task starts. A repository the env names already -
by that address, or as a checkout of it - added again without a name is
that one, and a name an env it reaches has for another address is never
taken over: one an env knows the address by is taken where it fits every
env, so the two are one repository there, and otherwise the groups over
it tell it apart (`og-devices` of `.../og/devices.git`, then
`my2n-og-devices`), then a number. So a tool may add what it works with
as often as it likes, for one env or with `-g`; `--json` says the name it
has (`repo`), and whether it was `added`.
`default` writes your say for the env, or with `--env-repo` its
repository's envs, into `config.yaml`, over the team's; `-` takes it back;
with `-g` it switches one of your repositories for every env.
`describe` says in short what a repository is and what you call it,
after the team's description, which stays - yours replaces yours alone.
The repository is its name, a checkout of this machine (or a directory
in one) or a forge address in either spelling, found in every env, or in
`-e`'s alone; the description is written where it is named - where you
name it, for every env, an env repository's envs or an env, and for one
the team names alone, for its env repository's envs. A name that is two
repositories in two envs wants `-e` or the address. Both descriptions are
shown in the lists, and `unibox do`'s agent is told them, so "the ng
frontend" finds `fe-my2n`. `--ai` has `unibox do`'s agent (its agent,
model and effort) write it: the repository is read in an env's sandbox -
`-e`'s, the context's, or the first that names it - in a task of its own
removed after - a checkout of yours cloned from its forge, mounted only
where it has none - from its README and agent instructions to its code
where those leave it unclear: the project, its purpose, responsibilities
and names, not its technology, and what the team's description leaves
out. It is written at once, asking nothing, and printed; `--json` gives
`{repo, description, written}`, yours alone and where it went, for a
tool calling it in the background. `rm` forgets one
of yours; the team's stay.
The list has a tab of your repositories for every env, then one for each
env, whose rows are grouped by where each is named - this env, its env
repo, every env - and `v` shows the env's own alone. List keys: `/`
filter, `n` new task with it, `enter` off/on/always, `a` add, `w`
describe, `i` describe by AI, `d` remove yours, `s` move yours, `v`
only this env. `move` moves a repository of yours to the env alone, every
env of its env repo, or every env. `recent` lists the repositories your tasks in the
env's sandboxes have held, the newest first, which `task new` and adding
to a task offer beside the index (`--all`: every env's); `recent rm`
forgets them by path or address.

### `unibox skill`

```
unibox skill [-e <env>] [-s <sandbox>]
unibox skill ls [-e <env> | -s <sandbox>]
unibox skill add [name] <url|owner/repo|directory> [--path <dir>] [--ref <ref>] [--install yes|no] [--description <text>] [-e <env> | -g, --every-env | --env-repo]
unibox skill install <name> yes|no|- [-e <env> | -s <sandbox> | -g, --every-env | --env-repo]
unibox skill new <name> [--no-edit] [-e <env> | -g, --every-env | --env-repo]
unibox skill edit <name> [-e <env>]
unibox skill import [name...] [--install yes|no] [-e <env> | -g, --every-env | --env-repo]
unibox skill rm <name> [-e <env> | -g, --every-env | --env-repo]
unibox skill update [-e <env>]
unibox skill source add <name> <url|owner/repo|directory> [--path <dir>] [--ref <ref>] [-e <env> | -g, --every-env | --env-repo]
unibox skill source rm <name> [-e <env> | -g, --every-env | --env-repo]
unibox skill source move <name> env|env-repo|every [--from env|env-repo|every] [-e <env>]
unibox skill move <name> env|env-repo|every [--from env|env-repo|every] [-e <env>]
```

The agent skills an env's sandboxes get: the team's under `skills:` and
`skill_sources:` in its `unibox.yaml` files, yours in `config.yaml` for
every env, for every env of the env's repository (`--env-repo`) or for
one, over the team's. `add` names a skill of a git repository - GitHub's
`owner/repo` is short for its address, `--path` the skill's directory
there, and a forge's page of the directory (`.../tree/main/skills/pdf`)
says the branch and the path at once - or a directory of this machine with a `SKILL.md`; unnamed, it is
named after the directory. `install` says whether the env's sandboxes get
a skill, or with `-s` one sandbox alone, over its env; `-` takes your say
back. `source add` names a repository of skills of yours, or a directory of
them, whose every skill is offered to install, as a team's source's are. `new` writes a skill of yours in
`~/.config/unibox/skills/` and opens it in `$VISUAL` or `$EDITOR`; `edit`
opens one, a repository's as a copy that becomes yours for the env.
`import` lists the skills of the agents on this machine, and takes those
named. `update` fetches the repositories the env's skills come from. A
change reaches the env's running sandboxes at once, and a stopped one as
it starts. The list has a tab of your skills for every env, then one for
each sandbox of each env; what the tab's sandbox gets installed stands
above what it may install from, which the filter searches. List keys:
`/` filter, `1`/`2` installed or to install from, `enter` install or
uninstall for the tab (a skill of the host is taken and installed), `E`
for every sandbox of the env, `G` for every env, `a` add, `n` write new,
`o` edit, `r` add a source, `s` move yours, `d` remove yours, `u`
update, `e` expand, `S` the sources instead: how many skills each offers
and the tab installs, `d` forgetting one with its skills. `source rm`
uninstalls the skills of the source it forgets. See [Skills](/guide/skills).

### `unibox prune`

```
unibox prune
```

Forgets sandboxes sbx no longer has and unmounts directories no task uses,
from stopped sandboxes too.

### `unibox destroy`

```
unibox destroy [--force] [--all]
```

Removes every sandbox unibox created, and their tasks, after checking for
running sessions and unpushed work; any found stops it unless `--force`.
Mounted directories are never deleted; adopted sandboxes are only
forgotten. `--all` also removes unibox's state,
configuration and values. Tokens in sbx, env repositories and clones,
and the skills you wrote in `~/.config/unibox/skills/`, stay.

## Unibox itself

### `unibox context`

```
unibox context
unibox context use [-s <sandbox>] [-e <env>]
unibox context clear
```

Shows, sets or clears the sandbox commands work in when not told. The env
they work in is that sandbox's; `-e` names an env whose sandbox is not made
yet, which stands until it is. The list has one row a sandbox, with its
env, and one an env with no sandbox. Without `-e`, the env is
`UNIBOX_ENV`, the sandbox's, or the only one. `init` asks to
set what it set up, and sets it without asking only where nothing is set.

### `unibox config`

```
unibox config                        # at a terminal: the settings in tabs
unibox config get [key] [-e env]
unibox config set <key> <value> [-e env]
unibox config unset <key> [-e env]
```

Alone at a terminal, `config` is a list of the settings in tabs: Global,
for every env, then one per env with what it has of its own over Global
(`stop_idle`, `do_agent`, `do_model`, `do_effort`, author, co-author, CPUs, memory) and the args it asks for.
←/→ turns the tabs, enter changes the row's setting, `d` takes the wider
one again, `a` adds a value. sbx's settings are for every sandbox, so
they are Global's alone. `-e` says an env's own `stop_idle`, `do_agent`, `do_model` or `do_effort`.

| Key | Meaning |
| --- | --- |
| `stop_idle` | stop a sandbox when its last session ends (default `true`); `-e` for one env's own |
| `do_agent` | the agent `unibox do` plans with, where the sandbox has it (default: the team's, else the sandbox's); `-e` for one env's own |
| `do_model` | the model `unibox do` plans on, the agent's id of it (default: the team's, else the agent's); `-e` for one env's own |
| `do_effort` | the reasoning effort `unibox do` plans with, such as `low` (default: the team's, else the agent's); `-e` for one env's own |
| `update_check` | tell of a newer unibox or sbx and of new commits in the env repositories, asked in the background (default `true`; `UNIBOX_NO_UPDATE_CHECK=1` stops it for a run) |
| `ssh_agent` | may sandboxes use your SSH agent; sbx is set to match ([Security](./security#your-ssh-agent)) |
| `ssh_sandbox` | may editors and apps reach a sandbox as `ssh <sandbox>.sbx`, every sandbox alike (`editor_ssh` before 0.7); sbx is set to match and its daemon restarted |
| `remember_host_commands` | sbx's `env.rememberHostCommands`: approving an env's host commands covers later runs (default `false`) |
| `claude_remote_control` | sbx's `claude.remoteControl`: Claude Code's `/remote-control` works in sandboxes, so claude.ai and its app drive a session (default `false`) |
| `clipboard_image_paste` | sbx's `clipboard.imagePaste`: agents paste images from your clipboard with Ctrl+V, which lets processes in a sandbox read images you copy; text pastes either way (default `false`) |
| `clipboard_text_copy` | sbx's `clipboard.textCopy`: text an agent copies reaches your clipboard, which lets processes in a sandbox write it (default `false` since sbx 0.51) |

### `unibox version`

```
unibox version [--json]
```

Prints the release, such as `0.2`, or `dev (<commit>)` for a non-release
build. `--json` adds `api_version`.

### `unibox completion`

```
unibox completion bash|zsh|fish|powershell
```

Prints a shell completion script.
