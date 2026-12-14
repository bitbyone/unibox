# Skills

An agent skill is a directory with a `SKILL.md`: instructions, and the
scripts and files they use, which an agent loads when a task calls for
them. sbx keeps one store of skills for every sandbox on the machine
(`sbx skills`). Unibox keeps them by env instead, as it keeps
[repositories](./repos) and [ports](./ports): the team names the skills an
env's sandboxes get, in the env's repository, and each person adds their
own, switches the team's, and takes those their agents on this machine
already have.

```sh
unibox skill                                   # the list, at a terminal
unibox skill add anthropics/skills --path skills/pdf
unibox skill install pdf no
unibox skill new release-notes -g
unibox skill import frontend-design
```

## The team's

The team names skills under `skills:` in `unibox.yaml` at the root of the
env's repository (every env) or in `<env>.unibox.yaml` beside the env's
sbxenv file (that env alone), and offers whole repositories of them under
`skill_sources:`:

```yaml
# sandboxes/dev.unibox.yaml
skill_sources:
  acme:
    url: https://gitlab.example.com/acme/agent-skills.git
    ref: main
    path: skills            # every directory with a SKILL.md under it is offered
skills:
  code-review:
    source: acme            # skills/code-review of the source
  release-notes:
    source: acme
    install: no             # offered, not installed
  pdf:
    url: https://github.com/anthropics/skills.git
    path: skills/pdf
```

| Key | Meaning |
| --- | --- |
| `url` | a git repository, cloned with your own git, so a private one works as your other clones do; or a directory of the machine (`/…`, `~/…`) |
| `path` | the skill's directory in it; unset, the directory of the skill's name is looked for. Without `url`, a directory of the env repository (below) |
| `ref` | a branch, tag or commit; unset, the repository's default branch |
| `source` | a name under `skill_sources:`, whose `url` and `ref` it takes, `path` under the source's |
| `install` | `yes` (the default for a skill named) or `no`: offered, for each person to install |
| `description` | shown in the list, where the skill's `SKILL.md` says nothing |

A skill a source offers and `skills:` does not name is listed with
`install: no`, for each person to take; `release-notes: yes` alone in
`skills:` picks one. sbx does not read these files.

### In the env repository

Skills may live in the env repository itself, beside the sbxenv files and
kits. A `path` without `url` is a directory of it, relative to the file
that names it, as an sbxenv file names its kits; a source with a `path`
alone offers every skill under it:

```yaml
# sandboxes/dev.unibox.yaml
skill_sources:
  ours:
    path: ../skills                 # every skill in skills/ of the env repository
skills:
  code-review:
    path: ../skills/code-review     # this one installed
```

Nothing is cloned for them: they come with the env repository, so `unibox
env update` brings their changes and `unibox env branch` tries a
branch's. A path leading out of the repository is refused.

## Yours

Your own go in `~/.config/unibox/config.yaml`, for every env (`-g`), for
every env of the env's repository (`--env-repo`), for one env, or for one
sandbox (`-s`), and win over the team's:

```sh
unibox skill add https://github.com/anthropics/skills/tree/main/skills/pdf -g
unibox skill add ~/notes/skills/review           # a directory of yours, read as it is
unibox skill install code-review no              # your say over the team's, for the env
unibox skill install code-review -               # the team's again
unibox skill install probe yes -s dev-b          # in sandbox dev-b alone
unibox skill rm pdf -g
```

The address of a skill's page on GitHub or GitLab - `.../tree/main/skills/pdf`,
or its `SKILL.md`'s - says the repository, the branch and the directory
at once; `--ref` and `--path` say them otherwise.

A say for one sandbox lets two sandboxes of one env differ - to see what
a skill changes in an agent's work, say. It goes with the sandbox when the
sandbox is removed.

A repository of skills of your own - or a directory of them - is a source,
as the team's are: every skill in it is offered, to install where you
like.

```sh
unibox skill source add mine https://github.com/jdoe/agent-skills/tree/main/skills -g
unibox skill source add drafts ~/skills -g
unibox skill source rm drafts -g
```

Forgetting a source takes its skills with it: those installed are
uninstalled, and what you said of them - for an env or a sandbox - goes.
`S` in `unibox skill` lists the sources a tab reaches instead of the
skills: whose each is, how many skills it offers and how many of those
the tab installs, to add (`r`), move (`s`), remove (`d`) or update
(`u`); `S` again lists the skills.

`unibox skill new <name>` writes a skill of your own in
`~/.config/unibox/skills/<name>` and opens its `SKILL.md` in `$VISUAL` or
`$EDITOR`. `unibox skill edit <name>` edits one: yours where it is, and a
repository's - the team's - as a copy that becomes yours for the env, as
the team's is the team's to change; `unibox skill rm` takes the copy back.

## The agents on this machine

`unibox skill import` lists the skills your agents here have - in
`~/.agents/skills`, `~/.claude/skills`, `~/.config/opencode/skills`,
`~/.copilot/skills`, `~/.codex/skills`, `~/.cursor/skills` and
`~/.factory/skills`, the first copy of each - and, named, takes them as
yours (`--install no` takes one without installing it). A skill taken
stays where it is: a sandbox gets it as it is then whenever it starts,
and again whenever it changed, so editing it on this machine reaches the
sandboxes.

## The list

`unibox skill` has a tab of your skills for every env, then one for each
sandbox of each env, and one for an env with none made yet; it opens on
the context's (or `-e`'s and `-s`'s), and `←`/`→` turn to another
without changing the context. A tab shows what its sandbox gets
**installed** above what it may **install from**: the skills the team
names and its sources and yours offer, not installed, and the skills of
the agents on this machine not taken yet. The filter (`/`) searches what
may be installed; what is installed stays in sight. `1` and `2` go
between the two, each keeping its row.

`enter` installs or uninstalls the skill under the cursor for the tab -
its sandbox alone, or on the first tab every env - and moves it up or
down; `E` does it for every sandbox of the env, `G` for every env. WHY
says whose say it is: the team's, yours for every env, the env repo or
the env, or this sandbox's.

```term
$ unibox skill
[blue]skills[/]   Global   dev ●  [blue][dev · dev-b][/]  web · not made                    [dim]context sandbox[/] [b]dev[/] [dim]· env[/] [b]dev[/]

     SKILL        WHY               SOURCE                                    ABOUT
  [key][1][/] [b]installed · 2[/]
  [ok]✓[/]  code-review  team              env repo · skills/code-review             Reviews a change
  [ok]✓[/]  probe        this sandbox      ~/skills/probe                            Probes

  [key][2][/] [dim]to install from · 2[/]
[blue]>[/] [dim]•[/]  [b]pdf          offered by acme   https://github.com/anthropics/skills.git  Reads PDFs[/]
  [dim]•[/]  frontend     on host · claude  ~/.claude/skills/frontend                 Builds UIs

[key]/[/] filter · [key]←/→ h/l[/] tab · [key]enter[/] install/uninstall
[key]E[/] for the env · [key]G[/] for every env · [key]a[/] add · [key]n[/] write new · [key]o[/] edit · [key]r[/] add a source · [key]s[/] move · [key]d[/] remove yours · [key]u[/] update · [key]S[/] sources · [key]q[/] quit
```

## In the sandbox

As a sandbox starts, unibox copies the skills its env installs into the
skills directory of each agent the sandbox has, and takes out those no
longer installed. A change you make with `unibox skill` reaches a running
sandbox at once; an agent already running there may need starting again
to read it.

sbx links its own store into an agent's directory, mounted read-only over
it for claude, codex and opencode, so unibox writes where the agent also
reads and sbx does not mount:

| Agent | Where unibox puts the skills |
| --- | --- |
| copilot | `~/.agents/skills`, else `~/.copilot/skills` |
| codex | `~/.agents/skills`, else `~/.codex/skills` |
| opencode | `~/.agents/skills`, else `~/.config/opencode/skills`, else `~/.claude/skills` |
| claude | `~/.claude/skills`, else `~/.unibox/claude/.claude/skills`, which claude is started with as `--add-dir` |

Each skill unibox copies holds a `.unibox-skill` file: what has one is
unibox's to replace and remove, and nothing else is. A skill of the same
name that is sbx's or a kit's is left as it is, and told. sbx's store
stays yours to use with `sbx skills`, for every sandbox alike.

## Updates

A repository of skills is cloned once, into
`~/.local/share/unibox/skills/`, and moved to its `ref` only when asked:
`unibox skill update` fetches the env's, and gives its running sandboxes
the new skills. Unibox's check of what is newer fetches them too, and
tells of new commits under the command's output, as it tells of the env
repositories'. `unibox doctor` says when a skill is not fetched or not
there, and when a sandbox has other skills than its env installs.
