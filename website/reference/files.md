# Files on Disk

## On the host

Paths follow `XDG_CONFIG_HOME`, `XDG_CACHE_HOME` and `XDG_DATA_HOME`, and
default to these, on Windows too:

| Path | Holds |
| --- | --- |
| `~/.config/unibox/config.yaml` | envs, named ports, network rules, context, settings |
| `~/.config/unibox/vars.toml` | your values for env args, and resources (mode `0600`) |
| `~/.config/unibox/state.json` | sandboxes and what each was created from, their tasks, the directories whose mount was told |
| `~/.config/unibox/state.v1.json` | Unibox 1's state, set aside |
| `~/.config/unibox/state.lock`, `locks/` | locks between concurrent unibox commands |
| `~/.cache/unibox/args/` | the args and resources files for one `sbx env create`, removed after |
| `~/.cache/unibox/kits/` | what `sbx kit inspect` said of the env's kits |
| `~/.cache/unibox/updates.json` | what the last check found newer, and when it asked |
| `~/.local/share/unibox/repos/<host>/<path>` | env repositories `unibox init` cloned; `destroy --all` keeps them |
| `~/.config/unibox/skills/<name>/` | skills you wrote with `unibox skill new` or copied with `edit`; `destroy --all` keeps them |
| `~/.local/share/unibox/skills/<host>/<path>/@<ref>/` | repositories of skills, cloned once for each ref and moved by `unibox skill update` |
| `~/.local/share/unibox/conversations/<task>.tar.gz` | the task's agents' conversations, kept after each session and before a recreate (mode `0600`); removed with the task |

### `config.yaml`

```yaml
envs:
  dev:
    files:
      - /home/me/.local/share/unibox/repos/github.com/acme/agent-envs/dev.sbxenv.yaml
    name: dev                     # the sandbox's name
    repo: /home/me/.local/share/unibox/repos/github.com/acme/agent-envs
    source: git@github.com:acme/agent-envs.git   # set when init cloned it
    ports:
      api: '8080:8080'
      vite: {default: on}         # a team port, switched on for you
    repos:                        # yours for this env, over the team's
      adrs: {default: off}        # only switches a team's repository
    secrets:                      # tokens of this env's sandboxes alone, read by a command
      copilot: {command: security find-generic-password -s copilot-2n -w}
      github:                     # typed into the keychain by unibox secret set --scope env
        command: security find-generic-password -s 'unibox' -a 'env/dev/github' -w
        keychain: env/dev/github
    instructions: |               # yours for this env's tasks' agents
      Use the staging database.
    skills:                       # yours for this env, over the team's
      code-review: {install: no}  # only switches a team's skill
    network:                      # your rules for every sandbox of this env (-e)
      - allow: "*.my2n.com"
secrets:                          # your global tokens, typed into the keychain by unibox secret set
  gitlab-2n:
    command: security find-generic-password -s 'unibox' -a 'global/gitlab-2n' -w
    keychain: global/gitlab-2n
ports:                            # yours, for every env
  devtools: {port: '19222:9222', default: off}
repos:                            # yours, for every env
  notes: {url: https://github.com/me/notes.git, default: always}
instructions: |                   # yours for every task's agents
  Answer in Czech.
skills:                           # yours, for every env
  notes: {url: ~/.config/unibox/skills/notes}
network:                          # your rules for every sandbox (unibox network allow -g)
  - allow: registry.npmjs.org
skill_sources:                    # repositories of skills of yours, offered to every env
  mine: {url: https://github.com/jdoe/agent-skills.git, path: skills}
  pdf: {url: https://github.com/anthropics/skills.git, path: skills/pdf, install: yes}
env_repos:                        # yours for every env of one env repository:
  github.com/acme/agent-envs:     # its host and path, or a checkout's path
    repos:                        # ports, repos, skills, skill_sources and instructions, as above
      spec: https://github.com/acme/spec.git
    instructions: |
      Tickets are in Jira project ACME.
sandboxes:                        # one sandbox's own, dropped with it
  personal:
    secrets:                      # its tokens, over its env's and the global ones
      github: {command: pass github-personal}
    skills:                       # what it gets apart from its env's other sandboxes
      probe: {install: yes}
  dev:
    network:                      # unibox network rules
      - allow: jitpack.io
      - allow: stun.example.com:3478
        protocol: udp
      - deny: gist.github.com
context:                          # what commands work in when not told; unibox context use
  sandbox: dev
stop_idle: true
update_check: true                # tell of newer releases and env commits
ssh_agent: false
ssh_sandbox: true                 # ssh <sandbox>.sbx, for every sandbox
remember_host_commands: true      # sbx's settings, set to match at each start
claude_remote_control: true
clipboard_image_paste: true       # agents paste images from your clipboard
clipboard_text_copy: true         # text agents copy reaches your clipboard
```

Edit it through `unibox env`, `config`, `context`, `network`, `port
default`, `repo` and `skill` (`--env-repo` for `env_repos:`). `instructions:` is
written by hand, and `ports:` may
be ([Ports](/guide/ports#named-ports)): a port is its mapping alone, on
at each start, or `{port, default}`. A repository takes the keys of the
team's (below); one of yours that says only `default` switches the
team's of its name. `remember_host_commands`, `claude_remote_control`, `clipboard_image_paste`
and `clipboard_text_copy` are sbx's settings: unibox sets sbx to match before it creates or starts
a sandbox, so editing them here is enough; left out, sbx's own stand.

### `vars.toml`

```toml
[args]                          # every env that declares them (var set -g)
user = 'jdoe'

[env_repos."github.com/acme/agent-envs".args]   # every env of one env repository (var set --env-repo)
user = 'jdoe-acme'

[envs.dev.args]                 # one env, wins over both
user = 'john'

[resources]                     # every env, by hand
cpus = '100%'
memory = '75%'

[env_repos."github.com/acme/agent-envs".resources]   # every env of one env repository, by hand
cpus = '50%'

[envs.dev.resources]            # one env, by hand
memory = '16g'

[sandboxes.dev-big.resources]   # one sandbox: sandbox create / sandbox resources
cpus = '8'

author = 'John Doe <john@example.com>'   # commit author, every env (author set --scope global)
co_author = false               # no agent names itself co-author, every env (co-author off; default true)

[envs.dev]                      # one env, over every env's (author set)
author = 'John Doe <john@acme.com>'
co_author = true                # (co-author on -e dev)

[sandboxes.dev-big]             # one sandbox, over both (author set --scope sandbox)
author = 'John Doe <john@example.com>'
```

`cpus` is a count, `0` for all, or `1%`-`100%` of this machine; `memory` a
size (`k`, `m`, `g`) or a share. sbx takes no shares, so unibox converts
them at each create and caps memory at sbx's 75% of the host. Values are
one line each; one starting with `secret:` is refused. All of these win
over the team's `resources:` in the env repository's `unibox.yaml` files.

## In the env repository

Besides the sbxenv files and kits, unibox reads two files of the team's
that sbx never does: `unibox.yaml` at the root of the repository, for
every env, and `<env>.unibox.yaml` beside `<env>.sbxenv.yaml`, for that
env alone and over the first. Each may hold:

```yaml
version_required: "0.10"        # the oldest unibox that reads these files as meant
ports:                          # named ports (see Ports)
  vite: {port: 5173, description: the dev server, default: on}
  devtools: {port: '19222:9222', default: off}
secrets:                        # where a service's token is made, for unibox secret set
  gitlab:
    page: https://gitlab.example.com/-/user_settings/personal_access_tokens?name=unibox&scopes=read_repository
    hint: a personal access token with read_repository
  anthropic:
    ways:                         # several ways; unibox asks which
      - {name: Claude subscription, command: claude setup-token, hint: prints a token to paste}
      - {name: API key, page: https://platform.claude.com/settings/keys}
  github:
    recommended: copilot          # the way the question starts on: a way's name, token, generate, gh or copilot
  jira:
    optional: true                # bound, but the sandboxes work without it: init offers it with Skip first
    page: https://id.atlassian.com/manage-profile/security/api-tokens
  gitlab-acme:
    custom:                       # sbx's custom secret, not a kit's credential (see Secrets)
      hosts: [gitlab.acme.com]
      placeholder: unibox-gitlab-acme-token   # what the kit puts where the token goes
      headers: [Authorization, Private-Token] # those it is replaced in (default: sbx's)
resources:                      # what the env's sandboxes start from
  cpus: 50%
  memory: 16g
repos:                          # repositories a task is given by name
  payments: https://gitlab.example.com/shop/payments.git
  adrs:
    url: https://gitlab.example.com/arch/adrs.git
    ref: main                   # the branch a task works on (default: the forge's default)
    default: always             # always, on or off (default off)
    context: true               # read, kept on its ref, never pushed to (default: true for always)
    description: architecture decisions
    instructions: |             # told to a task's agents when it has this repository
      Read the ADR index before proposing a design.
skill_sources:                  # repositories of skills offered whole (see Skills)
  acme: {url: https://gitlab.example.com/acme/agent-skills.git, ref: main, path: skills}
  ours: {path: ../skills}       # skills/ of the env repository, relative to this file
skills:                         # agent skills the env's sandboxes get
  code-review: {source: acme}   # a source's skill, installed
  release-notes: {source: acme, install: no}   # offered, not installed
  pdf:
    url: https://github.com/anthropics/skills.git
    path: skills/pdf            # its directory there (default: the one of its name)
    ref: main                   # a branch, tag or commit (default: the default branch)
  lint: {path: ../skills/lint}  # a directory of the env repository, relative to this file
instructions: |                 # told to every task's agents of the env
  Run make test before you commit.
author: required                # each person gives a commit author (default: optional)
do_orchestrator:                # how unibox do plans in the env's sandbox
  agent: claude                 # the agent that plans, when the sandbox has it (default: the sandbox's)
  agents:                       # each agent's model and reasoning effort, as the agent names them
    claude: {model: haiku, effort: low}
    copilot: {model: gpt-5.1-mini, effort: low}
settings:                       # the team's defaults for each person's machine
  ssh_agent: false
  ssh_sandbox: true
  remember_host_commands: true
  clipboard_text_copy: true
  clipboard_image_paste: true
  claude_remote_control: true
```

`settings:` gives the team's value of the settings in `config.yaml` that
are each person's for the whole machine. One the person has not said is
taken without a question, by `init` and when a sandbox is created or
started, and told; one they said otherwise `init` asks again, the team's
answer first, and leaves as they answer. Envs whose files give one
different values decide nothing of it. A key unibox does not know
stops nothing: an older unibox leaves it be, and `unibox doctor` names
it, as a newer release's or a typo. When the files mean nothing without
a newer key, say so with `version_required`, which is read before the
rest: an older unibox then refuses the files and says how to update.

A port is `{port, description, default}`, `default` on or off. A
repository is its address alone, or the keys above; an address that starts
with `/`, `~` or `.` is a directory of the host, mounted rather than
cloned. A task's `AGENTS.md` gathers the `instructions:` of the
repository's `unibox.yaml`, then the env's file, then yours in
`config.yaml` for every env, for its env repository and for the env, then
each of its repositories'. Tokens themselves are in none of these files;
they are in sbx's store. See [Repository index](/guide/repos),
[Skills](/guide/skills) and [Ports](/guide/ports#named-ports).

## In a project

`.unibox.yaml` at the root of a repository a task holds names the ports
its dev servers listen on, published while the sandbox has a task with it
(see [Ports](/guide/ports#a-project-s-ports)):

```yaml
ports:
  vite: {port: '5173:5173', description: the dev server, default: on}
```

## In the sandbox

| Path | Is |
| --- | --- |
| `/work/<task>/` | a task; the agent starts here when it has several repositories or instructions, else in its one repository |
| `/work/<task>/AGENTS.md`, `CLAUDE.md` | the task's instructions, written by unibox before each session; `CLAUDE.md` links to `AGENTS.md`; edits are lost |
| `/work/<task>/<repo>/` | a mounted directory or a clone |
| `/var/lib/unibox/runs/` | a mark per running session |
| `/var/lib/unibox/mounted/` | per mounted repository, the git config for author and co-author hook |
| `<clone>/.git/unibox-hooks/` | a clone's co-author hook (`core.hooksPath`) |
| `~/.agents/skills/<name>/`, `~/.claude/skills/<name>/`, ... | the env's skills, copied by unibox for each agent; each holds a `.unibox-skill`, and only such are unibox's (see [Skills](/guide/skills#in-the-sandbox)) |
| `~/.unibox/claude/.claude/skills/` | claude's skills where sbx's store is mounted over its own, read with `--add-dir ~/.unibox/claude` |

Before each session unibox merges trust of the task's directories into
`~/.claude.json`, `~/.codex/config.toml` and `~/.copilot/config.json`,
leaving the rest of each file alone.
