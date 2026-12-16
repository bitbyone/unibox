# JSON output and the socket

What programs read of unibox: the output of `--json`, and what an agent's
socket answers. What unibox *takes* - `unibox run --spec`, plans and their
steps - is in [Specs: run and plan](/reference/specs).

## The contract

- Every object a command prints with `--json` has `api_version`, now `2`.
  A failure is `{"api_version", "code", "message"}`, with the
  [exit codes](/reference/cli#exit-codes) the command has.
- A field may be added in any release; a program reads what it knows
  and passes over the rest. A field renamed, taken away or given another
  meaning raises `api_version`, said under Breaking changes in the
  [changelog](/reference/changelog).
- A field marked *omitted when empty* is left out when it is `false`,
  `0`, `""`, `null` or empty: its absence means that.
- Times are RFC 3339, in UTC unless an offset says otherwise; `-` in a
  list where `--json` has none.
- Fields marked *unibox's own* are its bookkeeping, printed as it keeps
  them: read them to see, never to rely on - they change without a new
  `api_version`.
- A layer - where a port, a skill or a value is said - is `repo` (the
  env repository's unibox.yaml), `env` (the env's sbxenv file's), and the
  person's: `yours-all` (every env), `yours-env-repo` (every env of the
  env's repository), `yours` (the env), `yours-sandbox` (one sandbox);
  `project` is a repository's own `.unibox.yaml`.

## What each command prints

| Command | Top level |
|---|---|
| `task ls` | `tasks`: [Task](#task), the most recently used first; `runs`: [Run](#run) |
| `task prepare` | [Prepared](#prepared) |
| `task check` | [Check](#check) |
| `task add-repo` | `task`: [Task](#task), `added`: [Repository](#repository) |
| `task rm-repo`, `task rename`, `task lock` | `task`: [Task](#task) |
| `task instructions` | [Instructions](#instructions) |
| `sandbox ls` | `sandboxes`: [Sandbox](#sandbox) |
| `sandbox create`, `recreate`, `start` | `sandbox`: [Sandbox](#sandbox) |
| `port ls` | `sandbox`, `running`, `ports`: [Port](#port) |
| `network ls` | `sandbox`, `rules`: [NetworkRule](#networkrule), `blocked`: [BlockedHost](#blockedhost) |
| `network export` | `sandbox`, `allow`, `deny`, `refused`: hosts |
| `skill ls` | `env`, `sandbox`, `skills`: name → [Skill](#skill) |
| `skill import` (listing) | `skills`: the agents' skills on this machine |
| `repo ls` | `env`, `repos`: name → the index's entry, as [files](/reference/files) says it |
| `repo recent` | `env`, `recent`: sources, the newest first |
| `env ls` | `default`, `default_sandbox`, `envs`: name → the env as config.yaml has it |
| `context` | `context`, `env`, `sandbox` |
| `plan` (waiting) | `plans`: [StoredPlan](#storedplan) |
| `validate` | [SpecValidation](#specvalidation) |
| `doctor` | `ok`, `checks`: `{area, name, status, message, hint}`, `status` `pass`, `warn` or `fail` |
| `prune` | `forgotten`: sandboxes, `unmounted`: mounts, `busy`: sandboxes |
| `version` | `version` |
| a change (`… add`, `… rm`, `… set`, `… move`) | `ok`, `message` |

## Objects

### Task

| Field | |
|---|---|
| `id` | its name, unique across every sandbox; `/work/<id>` its directory |
| `alias` | a name given with `task rename`, taken wherever `id` is; omitted when empty |
| `sandbox` | the sandbox it is in |
| `directory` | its directory in the sandbox |
| `repositories` | [Repository](#repository), in the order it holds them |
| `agent` | the agent it last ran; omitted when empty |
| `state` | `pending` (to prepare at its next start), `preparing`, `ready` |
| `created` | when it was made; omitted for a task made before unibox kept it |
| `used` | when a session of it last started or ended; omitted when not since |
| `locked` | kept from removal until unlocked; omitted when not |

### Repository

| Field | |
|---|---|
| `name` | its directory in the task |
| `url` | where it is cloned from, as unibox or its origin has it |
| `branch` | the branch it is on as unibox last saw it; `""` the forge's default |
| `host_path` | the checkout on this machine it is from; omitted for a clone made from the forge |
| `author` | who its commits are by, `Name <email>`; `""` the sandbox's |
| `mounted` | `host_path` mounted as it is, rather than cloned; omitted when not |
| `context` | a repository the task reads, its agents told to leave it be; omitted when not |
| `base` | the branch `branch` is made from in a sandbox made anew where the forge lacks it; omitted when empty |
| `ports` | the ports its `.unibox.yaml` names, by name: `{port, description, default}`; omitted when none |
| `asked` | the branch the task was made with, where it is on another since; the task is still found by it. Omitted when on that one |

### Run

A session running now. `id`, `sandbox`, `task`, `agent`, `pid` (unibox's
process on this machine), `since`; `pane` and `socket` are the terminal's
it runs in, for Rex and herdr, omitted when not known.

### Sandbox

| Field | |
|---|---|
| `name` | its name, in sbx as well |
| `env` | the env it was made from |
| `files` | the sbxenv files it was made from, in order |
| `state` | `running`, `stopped`, `creating`, `missing` (unibox knows it, sbx does not) |
| `agent` | the agent its env's kit runs; omitted when unknown |
| `agents` | every agent it has, by name: the command each is started with |
| `adopted` | taken over with `sandbox create --adopt`; omitted when not |
| `keep_running` | kept running after its last session ends, until stopped |
| `tasks` | [Task](#task) |
| `runs` | [Run](#run) |
| `id`, `fingerprint`, `agent_command`, `ports`, `secrets`, `custom_secrets`, `port_switches`, `port_maps`, `skills`, `network_rules` | unibox's own |

### Port

| Field | |
|---|---|
| `name` | its name: an env's, a person's, or `<repo>-<name>` for a project's |
| `port` | its mapping, `[[HOST_IP:]HOST_PORT:]SANDBOX_PORT[/PROTOCOL]` |
| `description` | what listens there; omitted when unsaid |
| `team` | named by the team's files; omitted when not |
| `from` | the [layer](#the-contract) that names it; omitted when unsaid |
| `project` | the repository whose `.unibox.yaml` names it; omitted when none |
| `default` | published at each start |
| `default_yours` | `default` is the person's say, over the team's; omitted when not |
| `named` | a port some file names, rather than one switched on by hand |
| `on` | published now |
| `published` | where: `{host_ip, host_port, sandbox_port, protocol}` |

### NetworkRule

| Field | |
|---|---|
| `decision` | `allow` or `deny` |
| `host` | `name`, `*.name`, `**.name` or `name:port` |
| `protocol` | `tcp`, `udp`… |
| `from` | `yours`, `env` (the env's kits), `sbx` (added with sbx), `default` (sbx's defaults) |
| `scope` | for `yours`: `sandbox`, `env` (every sandbox of its env) or `every`; omitted otherwise |
| `sandbox` | the sandbox an sbx rule is for; omitted for every sandbox's |
| `applied` | sbx has it for the sandbox now |

### BlockedHost

A host the sandbox was refused lately: `host`, `reason`, `count`,
`last_seen`.

### Skill

| Field | |
|---|---|
| `name` | its name, the agent's `/command` |
| `url`, `path`, `ref` | the repository, the directory in it and the ref - or `url` a directory of this machine |
| `source` | the source of skills that offers it; omitted when none |
| `description` | what its SKILL.md says; omitted when nothing |
| `install` | the tab's sandboxes get it |
| `from` | the [layer](#the-contract) that names it; `install_from` the one that says whether it is installed |
| `offered` | a source offers it, nothing names it; omitted when not |
| `dir` | where it is on this machine, once fetched; omitted before |

### Check, Prepared, Instructions

- **Check** (`task check`): `ready`, `needs`: [Need](#need), and the
  `repositories` the task would hold.
- **Prepared** (`task prepare`): `sandbox`, `task`, `directory`, `state`.
- **Instructions** (`task instructions`): `sandbox`, `task`, `agent`,
  `directory`; `read` (the agent was asked what it reads), `known` (unibox
  knows how that agent reads its files), and `files`: `{path, link,
  unibox, content}` - `unibox` true for what unibox writes there.

### Need

What a task or step needs before it starts: `code`, `message`, and
`repository` or `agent` it is about; `warning` true for what is told but
does not stop it.

## The socket

An agent's session has unibox answer at `$UNIBOX_SOCKET` (an HTTP server
on a unix socket, any host name) while the session lasts; the agent
planning for `unibox do` has one while it plans. A request that is not
well formed is `400`, one that does not hold `422`, both
`{"error": "..."}`.

| Request | Answer |
|---|---|
| `GET /catalog` | [Catalog](#catalog) |
| `POST /resolve` `{"source": "<address>"}` | [Resolution](#resolution); `{"sources": [...]}` a list of them, each failed one with `error` |
| `POST /repos` `{"name", "url", "description"}` | `{name, url, env, added}`: the repository indexed for the session's env, `added` false where the index had it |
| `POST /validate` a plan or a spec | [SpecValidation](#specvalidation) |
| `POST /plans` a plan | `202` the plan as it waits, with `id` and `asked` - `dialog` or `waiting`, `note` saying what to tell the person; `200` with `asked` `none` for a plan of port switches alone, done, its `results` where each port is |
| `GET /plans/ID?wait=SECONDS` | the plan, waiting up to that long for the person: its `status` `pending`, `approved` or `rejected`, and `results` |

The agent planning for `unibox do` has `/catalog`, `/resolve` and
`/validate` alone, and answers with its plan instead.

### Catalog

| Field | |
|---|---|
| `context` | where the person asks from: `env`, `sandbox`, `task`, and `here` `{dir, branch, remote}` - the checkout of their directory |
| `envs` | [CatalogEnv](#catalogenv) |
| `tasks` | the tasks there are: `{name, sandbox, env, repos, here, agent, created, active}`, `repos` each `{name, source, branch, mounted}`, `here` true for those holding the context's checkout |
| `checkouts` | the person's checkouts any task has held |
| `branches` | the branch each checkout is on now, by its path |

### CatalogEnv

| Field | |
|---|---|
| `name` | the env |
| `sandbox` | the sandbox its tasks go to: the context's when it is this env's, else the env's own |
| `sandboxes` | each of its sandboxes: `{name, agent, agents, on}`, `on` the env's ports published there now, by name, at their addresses |
| `agent`, `agents` | `sandbox`'s agent and every agent it has |
| `repos` | its index, by name: `{url, path, description, always}` |
| `recent` | repositories its tasks held lately: `{source}` |
| `ports` | the ports it names: `{name, port, default, from, description, on, urls}`, `on` and `urls` of `sandbox` |

### Resolution

What unibox knows of an address: `source` as asked, `url` as git clones
it, `indexed` the env's name for it or `null`, `recent` (its tasks held it
lately), `reachable` (the forge answers for it), `default_branch` or
`null`.

### SpecValidation

`kind`, `ready`, and for a plan `steps` `{kind, name, ready, needs}` and
`tasks` `{name, ready, needs}`, each `needs` a list of [Need](#need).

### StoredPlan

A plan as it waits for the person: the plan's own fields, then `id`,
`status`, `results`, `from` (the task that put it), `sandbox`, `terminal`
(where it opens, when known) and `created`.
