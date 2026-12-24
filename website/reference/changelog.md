# Changelog

What each release brings, newest first. Breaking changes come first in a
release and say what to do. Every release's archives are on
[GitHub](https://github.com/bitbyone/unibox/releases); `brew upgrade
unibox` or `scoop update unibox` takes the latest.

## Unreleased

Lists in tabs, skills by env and by sandbox, and ports a project names.

### Breaking changes

- **`←`/`→` turn tabs in `unibox port`.** They switched a port off and
  on; `enter` or `x` switches it.
- **`p` locks a task in `unibox task`.** `l` was it; `h`/`l` turn tabs
  there now, as in every list.
- **`space` only picks several rows.** `enter` installs a skill in
  `unibox skill`, switches a repository's default in `unibox repo` and a
  port in `unibox port` (where `q` leaves); `m` makes a sandbox the
  default in `unibox sandbox` and `unibox env`.
- **`r` adds a source of skills in `unibox skill`.** `s` was it; `s`
  moves a thing of yours to another scope in every list now.

### New

- **Agents for programs to drive.** `unibox run --acp` runs a task's
  agent as an Agent Client Protocol server on its standard input and
  output, rather than in the terminal, so a program such as uniflow
  holds the conversation, and reads tokens and cost as the agent reports
  them. [Command line](/reference/cli#unibox-run)
- **Files of a task's own.** A `unibox.run/v1` spec may name a directory
  under `files`, copied into the task's directory before its agent starts,
  so a program gives one task skills the env's other tasks do not have.
  [Specs](/reference/specs#a-task-unibox-run-v1)
- **Antigravity.** `agy`, Google's Antigravity CLI, is an agent unibox
  knows, as a kit runs it.
- **Tasks come back with the terminal.** Rex, restarted, brings each
  pane's task back where it was, its agent going on with its
  conversation: unibox tells it, by the program resume protocol (OSC
  7577), how to resume the task while its session runs.
  [Tasks](/guide/tasks#after-the-terminal-restarts)
- **Lists in tabs.** The lists of what an env or a sandbox has - `unibox
  skill`, `var`, `repo`, `secret`, `port`, `network`, and `unibox task`
  and `unibox sandbox` with an All tab first - show one a tab, opening on
  the context's, and `←`/`→` turn to another without changing the context.
  Their rows are grouped by where each is said - this env, its env repo,
  every env - and `v` shows what is the env's own alone.
  [Tabs](/guide/interactive#tabs)
- **Network rules for an env's sandboxes, or every sandbox.**
  `unibox network allow -e <env>` and `-g` say a rule for every sandbox of
  an env or every sandbox, given to each sandbox of unibox's; sbx's own
  policy stays as it is. [Network](/guide/network)
- **Move things between scopes.** `s` in the lists - and `move` of
  `network`, `repo`, `var`, `port` and `skill` - takes what you said for
  one sandbox or env to its env, every env or every sandbox, and back;
  running sandboxes get a moved rule, port or skill at once.
  [Moving](/guide/interactive#moving-things-between-scopes)
- **Your repositories for every env, switched.**
  `unibox repo default <name> on -g`, and `enter` on the Global tab of
  `unibox repo`.
- **Skills by env, and by sandbox.** The team names the agent skills an
  env's sandboxes get under `skills:` in its unibox.yaml files - from a
  repository of skills, or the env repository itself - and offers whole
  repositories of them under `skill_sources:`. In `unibox skill` you
  install what is offered, for one sandbox, an env or every env, add or
  write your own, name sources of your own, and take the skills your
  agents on this machine have. unibox copies them into each sandbox for
  every agent it has - copilot, claude, codex and opencode - as it
  starts, and at once into a running one. [Skills](/guide/skills)
- **A project names its own ports.** A repository's `.unibox.yaml` says
  the ports its dev servers listen on, and they are published while a
  task has the repository; one the env names already is only switched on.
  [A project's ports](/guide/ports#a-project-s-ports)
- **A token handed over by a program.** `unibox secret set <service>
  --stdin` keeps the token piped in in your keychain, for the env, a
  sandbox or every env, asking nothing - how a uniflow worker keeps the
  tokens its control plane hands out. [Secrets](/guide/secrets#a-token-handed-over-by-a-program)
- **Either of an env's sandboxes as the default.** `unibox env` lists a
  row for each sandbox of an env, and `m` there or in `unibox
  sandbox` makes that sandbox the one commands work in when not told.

### Improvements

- **The JSON unibox prints, described.** [JSON output and the
  socket](/reference/json) says what each command prints with `--json`,
  each object's fields, and what an agent's socket answers.
- **What was done with git is taken as it is.** A task whose repository
  was switched to another branch - a mounted checkout on your machine,
  or a clone in the sandbox - starts again on that branch instead of
  being refused, and a repository its agent cloned into it by hand is
  the task's once the session ends: cloned again when the sandbox is
  made anew, its project's ports published. [Tasks](/guide/tasks)
- **Tasks by their last use.** `unibox task` and `task ls` stand the
  most recently used task first, a running one before all, and say when
  each was last used (USED). [Tasks](/guide/tasks)
- **An agent clones as you ask.** "Clone X here" or "switch to Y" is
  done by the agent with git in its task; it goes through unibox, with a
  plan you approve, only when you ask for unibox, and indexes a
  repository only for a plan. [unibox do](/guide/do)
- **An expanded row reads on a narrow terminal.** `e` shows what a row
  says in a block under it, across the width, rather than in its column;
  `unibox skill` shows a skill's source shortly, and whole there.
- **The sources of skills, listed.** `S` in `unibox skill` lists the
  sources a tab reaches - how many skills each offers and how many are
  installed - and `d` there forgets one of yours; forgetting a source
  uninstalls its skills. [Skills](/guide/skills)
- **A skill by its page's address.** `unibox skill add` and `skill
  source add` take the address of a directory on GitHub or GitLab, as
  `https://github.com/OWNER/REPO/tree/main/skills/pdf`, for the
  repository, branch and path at once. [Skills](/guide/skills)
- **Lists do not flicker.** Installing a skill, switching a
  repository's default, making a sandbox the default or removing a
  network rule happens while the list stays drawn, and switching a port
  in `unibox port` moves no column. The keys under a list leave out
  moving and `1`/`2`, the same everywhere.
- **Allow refused hosts wider, and several at once.** `a` on a host
  `unibox network` lists as refused offers it as refused, on any port, or
  with its subdomains; `space` picks rows into `[1] picked`, where `a`,
  `n`, `s` and `d` act on them all. [Network](/guide/network)
- **Lists leave nothing behind.** Leaving `unibox task`, `sandbox`, `repo`
  and the other lists prints nothing; `ls` and `--json` print. Turning a
  tab keeps the list drawn, a loader in its place while the tab is read.

- **A taken host port stops nothing.** A port whose host port is taken is
  published on a free one and told, where it stopped the sandbox from
  starting before.

### Fixes

- A token set again reaches the sandboxes at once. sbx holds on to what a
  command printed, so a new token in the same keychain item was used only
  after sbx refreshed it, up to an hour later; unibox now has sbx forget
  the old one.
- `task rm`, `sandbox recreate` and `sandbox rm` are held back by git's
  work alone - a repository with what the forge lacks, or one unibox does
  not hold - not by a file or directory beside a task's repositories,
  which they name, nor by unibox's own socket directory a session left.
- A sandbox whose session did not end cleanly starts again: the mount of
  that session's socket, whose directory is gone, no longer stops sbx
  from starting it, and `sandbox recreate` and `rm` say when a sandbox did
  not start rather than that a session may still run. `unibox prune`
  leaves a running session's socket be.
- `unibox network` no longer crashes when turned from a sandbox's tab to
  the Global one, and a sandbox's tab turned to shows the hosts refused
  as they come.
- A plan of `unibox do` or an agent's request may switch the ports of, or
  start a task in, any sandbox of an env, not only the one named as the
  env names it; the agent was told a second sandbox of the env did not
  exist.
- With `UNIBOX_ENV` set, commands work in that env's sandbox, never in
  the context's sandbox of another env; `UNIBOX_SANDBOX` naming a sandbox
  of another env beside it is refused.

## 0.13 <Badge type="tip" text="2026-12-10" />

### New

- **Try a branch of your own checkout.** `unibox env branch` and `b` in
  `unibox env` try a branch of a repository you cloned yourself in a
  worktree of unibox's, leaving your checkout as it is; `--default` goes
  back to it. [Try a branch](/guide/updating#try-a-branch)
- **New envs show in `unibox env`.** The sbxenv files a branch or a pull
  brings, which no env is set up from yet, are listed as *not set up*,
  and `i` sets one up - or, on an env, runs `unibox init` again.

### Fixed

- `unibox init` gives a reset or reinstalled sbx the settings you answered
  before - the SSH agent's forwarding among them - rather than stopping
  at sbx's own default.

## 0.12 <Badge type="info" text="2026-12-10" />

Ready for sbx 0.55.

### New

- **A token is the env's own by default.** `unibox init` and `unibox
  secret set` keep a token for the env alone, in the keychain, and offer
  to take another env's same token; `--scope global` keeps one for every
  env, in the keychain too. `unibox secret rm` forgets the env's own
  where it keeps one, else the global one.

- **Specs: a task, or a plan of tasks, as JSON.** `unibox run --spec`
  starts a task a `unibox.run/v1` spec says - every field said, each
  repository cloned or mounted on its own branch, made on the forge from
  where it says - and `unibox validate --spec` checks a task's or a
  plan's spec against the forge, your checkouts and `task check`,
  starting nothing. [Specs](/reference/specs)
- **unibox do plans in a `unibox.plan/v1` spec**: your terminal, panes,
  splits of any shape, tabs and sessions, as a tree. The agent checks
  that what you ask holds and says what does not as concerns, which keep
  the plan from starting; **Redefine what you asked** edits your words,
  shown word for word above the plan. [Planning Work: do](/guide/do)
- **unibox do indexes and describes.** "Index every repository in this
  GitLab group, and say what is in them" is a plan of its own: steps
  that index the repositories your index lacks once you start it, then
  one that has one agent describe them in one session. Each step is a
  spec of its own - `unibox.index/v1`, `unibox.describe/v1` - which
  `unibox apply --spec` does alone, as it starts a task or carries out
  a plan saved. [Indexing and describing repositories](/guide/do#indexing-and-describing-repositories)
- **Ports in plans.** "Open the ports for vite" switches them at once, a
  port the env names by name or number, on the same number on your
  machine; naming a port of yours, saying whether each start publishes
  it, or forgetting one, is a plan you approve - `unibox.port/v1`,
  `unibox.port-remove/v1`, `unibox.forward/v1`. The catalog lists each
  env's ports, and which are on now. [Ports](/guide/do#ports)
- **An agent removes a repository from its own task**, as it adds one:
  a plan of one `unibox.remove/v1` step, approved in a dialog - a mount
  unmounted, a clone deleted once checked for unpushed work. What a task
  holds changes through unibox alone; its agent clones nothing into it
  by hand, and indexes a repository it is asked to clone first.
- **An agent adds a repository to its own task.** "Add this repository
  here" is a plan of one `unibox.add/v1` step, approved in a dialog over
  the agent's terminal, after which the repository is in its directory,
  the session going on. Each session knows its task as `$UNIBOX_TASK`.
  Outside Rex the plan waits for `unibox plan`, and the agent says so; a
  plan still waiting when its session ends is rejected.
- **A repository named by its address is indexed.** Asked to work with
  a forge's URL the index lacks, the planning agent asks unibox of it
  and indexes it for you in the env - `default: off` - so the task holds
  it by name. [What the agent can do](/guide/do#what-the-agent-can-do)

- **unibox do goes on with tasks there are.** Asked to resume or continue
  - "the existing task for this project and branch" - it plans the task
  there is to be resumed rather than a new one, knowing your checkout,
  branch and the tasks that hold them; with several that fit, you pick
  one. [Going on with a task there is](/guide/do#going-on-with-a-task-there-is)
- **unibox resume alone resumes the task of your checkout**, on its
  branch, here; with several it asks which. `resume --prompt` gives
  the agent a message to go on with.
- **Lock a task against removal.** `unibox task lock` keeps a task from
  `task rm` - forced too - from `--rm`, and from removing its sandbox or
  `destroy`, until `unibox task unlock`; `l` in the list of tasks does it,
  and a locked task is red there. [Rename, lock and remove](/guide/tasks#rename-lock-and-remove)
- **When a task was made** is in the list of tasks and `task ls`
  (**CREATED**), and in `--json` as `created`.
- **unibox do alone is a form.** Choose the sandbox, its agent, the model
  - from a dropdown of the models the agent itself offers, filtered
  fuzzily after `/` and kept five days - and the
  reasoning effort, and write what you need in a box that takes lines
  and pastes, written in at once. [The form](/guide/do#the-form)

- **Say what you need, and get it planned as tasks.** `unibox do "..."`
  has your sandbox's agent plan the work at once, headless, as tasks with
  their env, repositories, branch and first message, and shows you the
  plan to start, change in a sentence or leave; started, each opens in
  Rex. `--chat` plans in a conversation instead.
  The team says in its unibox.yaml which agent plans and on which model
  and reasoning effort (`do_orchestrator:`), so everyone plans alike and quickly;
  `--agent`, `--model`, `--effort` and your own `do_agent`, `do_model` and
  `do_effort` in `unibox config` say otherwise. Ask for the tasks side by
  side, one above another or in a grid, in a new session, removed when
  done, or empty, and they open so.
  [Planning Work: do](/guide/do)
- **Start tasks from a task.** Ask any agent for another task - its
  repositories, branches, cloned or mounted - and it proposes it; you
  approve in a dialog over the session in Rex, or with `unibox plan`,
  while it works on. [Planning Work: do](/guide/do#from-any-task)
- `unibox run --prompt "..."` starts the agent on a first message, and
  `--model` on a model of your choosing.
- **Try a merge request's envs and kits.** `unibox env branch` puts the
  env repository on one of its remote's branches, picked from a list or
  named, and offers to recreate your sandbox from it; `--default` goes
  back, and `b` in `unibox env` does the same. `unibox env update` follows
  the branch even when it is rebased. Every list says, under its title,
  while an env is on a branch. [Try a branch](/guide/updating#try-a-branch)
- **Tokens a team can let wait.** A service an env binds, such as the
  issue tracker, can be `optional: true` under `secrets:` in the env's
  unibox.yaml. `unibox init` then offers its token with *Skip (set it
  later if needed)* first, and the sandbox works without it, the service
  refusing its requests until the token is set with `unibox secret set`.
  [For env authors](/guide/env-authors)

### Improvements

- **Describe a repository in a word.** `unibox repo describe fe-my2n "the
  ng frontend"`, or `e` in `unibox repo`, says what a repository is and
  what you call it, after the team's description, which stays; `unibox do`
  finds it by both. `--ai` has `unibox do`'s agent read the repository
  and write what the project is about, asking nothing, so a tool can
  describe in the background (`--json`). A repository is described by its
  name, a checkout or its address, found in every env; `repo add` of an
  address already named adds nothing, and one whose name another address
  has in any env it reaches is told apart by its group, as `og-devices`.
  [Yours](/guide/repos#yours)
- **Force a removal from the task list.** A task the list could not
  remove, as it holds work the forge lacks, says why there, in red; `f`
  removes it anyway once you type `force`.

- **Tasks start quicker, and together.** A task's start takes about half
  the time it did, and tasks started at once - a plan's - are prepared
  side by side, the sandbox checked once for them all.

- Works with sbx 0.55; an older sbx still works as before. If your
  team's kits pass a token in a header of their own, over plain HTTP, or
  as a custom secret shorter than eight characters, sbx 0.55 no longer
  hands it over: see [sbx's release notes](https://docs.docker.com/ai/sandboxes/release-notes/).
- A directory sbx 0.55 refuses to mount, as it holds sbx's own files or
  credentials (your home directory, say), is told as such: work in a
  repository of its own.

### Fixes

- **A checkout of a repository named by its address is mounted, not
  named twice.** `unibox repo add` of a directory whose origin the index
  names by address recorded it as a second repository, its name prefixed
  with its group; it now records the checkout on that repository (the
  `checkout` of your config.yaml), which tasks mount from then on, and
  takes an entry that named the checkout before into it. Run
  `unibox repo add -g <checkout>` once to merge one named twice.
- **An index with a checkout in it is read again.** 0.12-pre.5 wrote a
  repository's `checkout` into the index but refused it when reading,
  every command failing with "a repository says url, … not checkout",
  and lost it for a repository named by its address alone. Both are
  fixed; nothing needs doing.
- **task new and unibox repo keep each repository to one line.** A
  description of several paragraphs broke the tables across lines; ABOUT
  is now one line, cut to what the terminal's width leaves it, and `e`
  shows the whole of it in that column, or folds it again. In unibox repo
  describing by hand moved from `e` to `w`, and leaving it says how many
  repositories the env has rather than printing every one again -
  `unibox repo ls` prints them.
- **unibox do no longer fails on an effort the model does not take.** The
  next effort the model takes plans instead, and unibox says which.
  [A light model, a low effort](/guide/do#a-light-model-a-low-effort)
- **Tasks started together no longer fail but the first.** A task
  prepared while another is prepared in the same sandbox waits for it,
  saying so, rather than stopping with "resource is busy".

- **A checkout another task works in is not switched under it.** A task
  that would switch your checkout another task mounts to another branch
  is refused, saying to clone instead or take the same branch.

- **A key in the team's unibox.yaml that your unibox does not know no
  longer stops it.** It is left be, and `unibox doctor` names it: a newer
  release's, or a typo. A team that needs a newer unibox says so with
  `version_required`. [Files](/reference/files)
- **A token that could not be replaced says so.** On macOS, a token an
  older sbx stored for a sandbox could not be replaced by a newer one,
  and the sandbox went on using the old token while unibox said the new
  one was set. unibox now stops and says to upgrade sbx to 0.54.1 or
  newer, which replaces it, or to remove the keychain item in Keychain
  Access; then start the sandbox again.

## 0.11 <Badge type="info" text="2026-11-16" />

Long-running sandboxes, and ready for sbx 0.54.

### Breaking changes

- Stop in the sandbox list is `x` now, not `t`.

### New

- **Keep a sandbox running.** `b` in `unibox sandbox`, or
  `unibox sandbox start`, starts a sandbox with no task in it and keeps
  it up until you stop it, whatever `stop_idle` says: for an editor over
  SSH or a dev server. The list shows it as `running (kept)`.
  [Sandboxes](/guide/sandboxes)

### Improvements

- Works with sbx 0.54's new `sbx port` commands; an older sbx still
  works as before.
- After you upgrade sbx, unibox refreshes its SSH entry
  (`sbx setup ssh`) for you, as sbx 0.54 asks, when `ssh_sandbox` is on.

### Fixes

- The "commits behind" notice goes away right after `unibox env update`.
- The "newer version available" notice goes away once you have upgraded.

## 0.10 <Badge type="info" text="2026-11-11" />

Tasks without a repository, and team defaults for personal settings.

### Breaking changes

- **`unibox run` alone no longer mounts the current directory**: it
  starts a task of no repository. Use `unibox run .` to mount where you
  are. A mount gives the agent your files and your `.git`, so it is
  asked for, not assumed.
- **`unibox` alone opens the task list**, the one you come back to most;
  the sandbox list is `unibox sandbox`.
- **`default_env` is gone.** The context says which env commands work in;
  `init`, `env add --default` and the env list set it. An existing
  `default_env` is moved into the context once, nothing to do.

### New

- **Team defaults for personal settings.** The team's `unibox.yaml` can
  give defaults under `settings:` (`ssh_agent`, `ssh_sandbox`, clipboard,
  `claude_remote_control` and more). One you have not set is taken
  without a question; one you set otherwise, `init` asks about again.
  [Team and Personal Configuration](/guide/configuration)
- **`version_required`** in the team's files stops an older unibox with
  how to update it.

### Improvements

- `init` asks about pasting clipboard images for every agent, not only
  claude and codex.
- An unknown key in the team's files says unibox may be too old.

## 0.9 <Badge type="info" text="2026-11-07" />

Faster recreates, and one token for Copilot and GitHub.

### New

- **Tasks with no repository.** `task new` with nothing picked starts a
  task in a directory of its own, named by you or made up
  (`brave-otter`). `run`, `task prepare` and `task check` take one with
  `--bare`. [Tasks](/guide/tasks)

### Improvements

- **`sandbox recreate` is as fast as sbx**: tasks are mounted or cloned
  again, with their conversations, when each is next resumed rather than
  all at once.
- The Copilot token is asked for first, and can be used for GitHub too,
  so one token does both. The team can recommend how to give each token
  (`secrets.<service>.recommended`).
- A task of one context repository starts in the task's directory, not
  in the repository it only reads.

## 0.8 <Badge type="info" text="2026-11-06" />

### Fixes

- `init` on a machine whose sbx had never built a kit no longer fails
  with "sandbox sbx-kit-builder already exists".

## 0.7 <Badge type="info" text="2026-11-05" />

Settings in tabs, and update notices.

### Breaking changes

- **unibox needs sbx 0.51 or newer.** Update Docker Sandboxes first.
- **`unibox herdr` is gone**: herdr now shows the agent's state on its
  own. The first command after upgrading unlinks the old plugin.
- **`editor_ssh` is `ssh_sandbox` now**, as it lets anything SSH into a
  sandbox, not editors alone. The old key is read and rewritten for you.
- **A team's `unibox.yaml` no longer places tokens** (variable,
  placeholder, hosts): each token's kit says where it goes. Move any such
  entries into the kit.

### New

- **Settings in tabs.** `unibox config` alone opens the settings: Global,
  then each env with its own on top, changed in place.
  [Team and Personal Configuration](/guide/configuration)
- **Update notices.** After a command and in each list's corner, unibox
  says when an env repository has new commits or a newer unibox or sbx is
  out, with the command to get it. `update_check: false` or
  `UNIBOX_NO_UPDATE_CHECK` turns it off.
  [Keeping the Env Current](/guide/updating)
- **`clipboard_text_copy`** says whether text an agent copies reaches
  your clipboard, which sbx 0.51 no longer does unless told; `init` asks.
- `stop_idle` can be set per env (`unibox config set stop_idle false -e
  dev`).

### Improvements

- `doctor` and `unibox prune` check and tidy stopped sandboxes too,
  without starting them.
- `doctor` checks for new releases there and then, and checks your own
  checkouts of env repositories.
- A sandbox started while none runs turns sbx's SSH back on if sbx lost
  it.

### Fixes

- Cancelling a sandbox's creation at sbx's prompt is reported as
  cancelled (exit 130), not as a failure; the next `run` goes on with it.

## 0.6 <Badge type="info" text="2026-11-02" />

Commit authors, co-authors and your own ports.

### New

- **Commit author** for every env, an env or a sandbox
  (`unibox author`), which the team can require: commits in a mounted
  repository go out as you, not the sandbox's user.
- **Co-author lines** as each agent's settings say, or none
  (`unibox co-author`).
- **Ports of your own**: `unibox port add` and `port rm`, or `a` and `r`
  in the port list, name a port and publish it at once.
  [Ports](/guide/ports)
- `task rm-repo`, or `u` in the task list, takes a repository out of a
  task.

### Improvements

- `sandbox recreate` and `task rm` take `--force` to discard work the
  forge lacks.
- Agents show images in Ghostty, kitty and iTerm.
- The herdr plugin installs from inside a herdr pane without restarting
  herdr.

### Fixes

- A task whose mounted checkout was switched to another branch on the
  host is refused until it is back, instead of resumed on the wrong
  branch.
- A repository added to a task is mounted or cloned as its row says.
- A recreated sandbox takes its own token again, not the global one.

## 0.5 <Badge type="info" text="2026-10-29" />

### Fixes

- A recreated sandbox gets its env's and its own tokens again, instead
  of sbx's global one.
- Restoring a task's conversations no longer prints tar's complaints
  about directories the sandbox already has.

## 0.4 <Badge type="info" text="2026-10-29" />

### New

- **Conversations survive a recreate.** A task's agent conversations are
  kept on the host, so `unibox resume` carries on the last one even in a
  new sandbox.

### Fixes

- Copilot resumes the last session of the task's own directory, not the
  last of the whole sandbox.
- `make uninstall` removes what `make install` put in place.

## 0.3 <Badge type="info" text="2026-10-29" />

Tasks, the repository index and interactive lists.

### New

- **`unibox resume`** continues the agent's last conversation in a task;
  `--new` starts afresh.
- **Repository index.** Tasks get repositories by name from the env's
  index, picked on one screen with their role, mount or clone, branch and
  push; repositories you used before are offered again.
  [Repository Index](/guide/repos)
- **Interactive lists** for every noun, scrolled to fit; `unibox` alone
  opens the sandbox list. [Interactive Lists](/guide/interactive)
- **Tokens per env or sandbox**, kept in the system's keychain, beside
  sbx's global ones.
- Agents can paste images from your clipboard.
- Editors over SSH, sbx's settings kept in `config.yaml`, and `doctor`'s
  fixes offered one by one.

### Improvements

- A spinner says what a run is doing until the session starts.
- Homebrew installs the release's binary instead of building it.

## 0.2 <Badge type="info" text="2026-10-26" />

unibox becomes a companion to Docker Sandboxes.

### Breaking changes

- **A new start, not an upgrade of 0.1**: sandboxes are created by sbx
  from the team's sbxenv files and kits, and 0.1's profiles are not
  migrated. Set up again with `unibox init`.

### New

- `unibox init` sets up from the team's repository, local or cloned, and
  `unibox doctor` checks what it set up.
- Your own values are kept apart in `vars.toml`.
- Ports, the network policy and secrets have commands of their own, so
  nobody needs sbx's CLI.
- A sandbox's CPUs and memory, set by the team or by you.
- Builds for Linux, macOS and Windows, with Homebrew and Scoop.

## 0.1 <Badge type="info" text="2026-10-16" />

The first release: one CLI over sandbox runtimes for coding agents, with
profiles in an environments repository and an adapter per runtime.
