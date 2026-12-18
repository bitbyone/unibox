# AGENTS.md

Notes for whoever - person or model - works on unibox next. The README says
what it is for; [docs/design.md](docs/design.md) why it is built the way it
is and what was verified about sbx. Read the latter before changing how a
sandbox is created or signed in.

## The one hard rule

**Secrets are never yours to read.** They live in sbx's store on the
host (the keychain) and reach a sandbox only as
placeholders the proxy replaces. Never print a token or a secret's value,
never ask the user to paste one into the conversation, never `cat` an
auth file - read key names (`jq 'keys'`), whether a value is set, or the
shape sbx masks it to. A value the user types or pipes to `unibox secret
set` goes straight to `sbx secret set` on its standard input - never argv,
a log, `--json`, state or config.yaml - and a token never enters a
sandbox.

## Working here

```sh
make build             # the unibox binary
make test              # go test -race ./...
make test-fast         # while iterating; race before commit
make install           # into ~/.local/bin
make uninstall         # out of it again
make dist VERSION=1.2  # release archives for every system, into dist/
gofmt -l . && go vet ./...
```

Everything must be gofmt-clean, vet-clean and race-clean before a commit.

CI (`.github/workflows`): `test` runs on every push and pull request, the
race detector on Linux and the suite without it on macOS, and Windows
builds, vets and runs the tests that need no shell stand-in; `website`
builds `website/` with VitePress and publishes it to GitHub Pages; a
`vX.Y` tag on a commit of main whose tests passed releases it - `release`
builds it, checks `unibox --version` prints the tag's version, publishes
`make dist`'s archives for Linux, macOS and Windows as the tag's GitHub
release, and writes `Formula/unibox.rb` (the Homebrew tap this repository
is) and `bucket/unibox.json` (its Scoop bucket) whole from the archives'
sums, so brew and Scoop install the binary built there and nothing builds
on the person's machine. A `vX.Y-pre.N` tag does the same for the
nightly channel: a GitHub prerelease, never the latest, and
`Formula/unibox-nightly.rb` and `bucket/unibox-nightly.json`, leaving the
stable ones as they are. Release by pushing such a tag; never edit the
formula or the manifest by hand - change the workflow that writes them.
The changelog (`website/reference/changelog.md`) is for the person using
unibox, not a list of commits: each release has a line saying what it is
about, then `### Breaking changes`, `### New`, `### Improvements` and
`### Fixes`, in that order and only those with something in them. An entry
says what the person gets or must do, shortly, and links the guide for
more; how unibox does it stays in the commit. A breaking change says what
to do about it. Changes not yet released go under `## Unreleased`.
A test that fails one run in a few is a bug to find, not to rerun: the
lock tests did, until FileLock.Close unlocked before closing (a forked
child holds a copy of the descriptor, and with it the flock).

Commit and push every finished change without waiting to be asked. Never
force-push. Commit messages are a sentence in the imperative, then a
paragraph about *why*, not a list of touched files.

### Style

Plain English comments that explain the reason, not the mechanics. No
emoji, no exclamation marks. Errors are lower case and say what to do
about it. Keep command output short: pipe through `head`, `tail` or
`grep`, and read large files by range.

### Lists at a terminal

Every list follows these, so one learnt is every one learnt:

- **What an env or a sandbox has is shown in tabs**, one env or sandbox a
  tab, as `unibox config` does (`tabs.go`): opening on the one `-e` or
  `-s` says, else the context's, marked `●`; `←`/`→` (and `h`/`l` where
  the list has no other use for them, and `tab`) turn to another without
  changing the context, keeping the filter. A list spanning more than one
  has an All tab first, on the left. The bar scrolls with the tab shown,
  saying how many more lie either side. An action works on the tab shown,
  never on the context.
- **A list to pick from has two panels**, as `unibox task new` does: one
  with potentially many rows, a filter, and each row on or off -
  installed or not, picked or not. What is on stands above, all of it
  whatever the filter, a few rows scrolled to its row (`[1] installed ·
  2`); the rest below, which the filter searches (`[2] to install from ·
  40`). `1` and `2` go between them, each keeping its row, and `↑`/`↓`
  cross from one to the other. Switching a row moves it to the other
  panel; the cursor stays where it was, on the next row, so several are
  switched one after another. A first column marks each `✓` or `•`, and
  a column says whose say it is where layers decide it. A list whose
  rows are acted on rather than switched, and that may want several at
  once (the network's hosts), picks them by `space` into such a panel
  (`pickable`), `[1] picked`; a key in it acts on every row picked, one in
  `[2]` on its row alone (`acted`). The picks stay until an action on
  them is done. What a list says of itself beyond its rows - the hosts
  the kits allow - is `sub`, dim under the title, never beside the tabs.
- **Moving comes first.** `↑`/`↓` `j`/`k` move, `←`/`→` `h`/`l` and `tab`
  turn tabs, `1`/`2` change panels, `/` filters, `v` narrows to the env's
  own, in every list; no action
  takes one of these keys, so a list a person has not used before moves
  as every other does.
- **The keys under a list are its own.** Moving, `1`/`2` and the like,
  the same in every list, are not repeated there; tabs, `/`, `v`,
  `space` and the list's actions are.
- **A row expands under itself.** A list whose rows say more than a line
  (`long`) cuts each to one; `e` opens a block under the row, across the
  terminal's width behind a bar - what `under` says of it in full, such
  as a source's address, then the whole text - never in a column, which
  is unreadable on a narrow terminal. A column whose values are long
  (a location, a source) is cut, its whole in the block.
- **`space` picks several rows, and nothing else.** Switching the row
  under the cursor - installed or not, on or off, always/on/off - is
  `enter`; a list whose `enter` opens the row says the default by `m`.
- **Layers are grouped.** A list whose rows come from layers shows them
  under a heading each (`group`), from the narrowest to the widest - this
  sandbox, this env, its env repo, every env - and all that reaches the
  tab, as that is what a task there gets. `v` shows the env's own alone:
  its layer, and a wider one's row it has a say of (`wide` false); the
  view stays as the tab turns. A Global tab shows the person's every-env
  layer alone.
- **A list prints nothing when it is left**; `ls` and `--json` are what
  print. Turning a tab reads the other tab while the list stays drawn
  (`tabLoad`, `listSpec`): its rows give way to a loader in the frame the
  list took, never a spinner between two lists.
- **`s` moves a thing of the person's to another scope** - the env, its
  env repo, every env; a network rule to the sandbox, its env's sandboxes,
  every sandbox; a token to the sandbox, env or global - asking where, and
  runs the noun's `move` (`move.go`, `moveEntry`). A team's thing is the
  team's and stays.
- **Space switches for the narrowest scope the tab shows**; a capital
  letter widens it (`E` the env, `G` every env). Every key runs the
  subcommand a person would type, so the list and the command line never
  differ.

## The map

| Package | What it owns |
| --- | --- |
| `cmd/unibox` | the entry point |
| `internal/unibox` | envs and their sbxenv files (`env.go`, `sbxenv.go`), finding them in a repository (`discover.go`) and cloning one (`clone.go`), the person's values (`envvars.go`), secrets, the manager, tasks and their mounts, ports and the team's (`teamports.go`), agent skills by env and copying them into a sandbox (`skills.go`, `skillsync.go`), the network policy (`policy.go`), locks per system (`lock_unix.go`, `lock_windows.go`), agents, herdr, and `sbx.go`, the one client of sbx behind the `Runtime` interface |
| `internal/unibox/api` | the versioned JSON contract other programs read |
| `internal/unibox/cli` | the cobra commands, preflight, the `init` walk and doctor |
| `internal/version` | the release unibox was built from, set from the tag at build time |
| `internal/testenv` | the isolated environment every package's tests run in |

## Decisions worth knowing

- **The team's sbxenv files and kits are the configuration.** unibox has
  no format of its own for a sandbox: an env is a list of sbxenv files
  sbx merges in order, with the sandbox's name and the user's ports, in
  `config.yaml`. What sbx can say - image, kits, mounts, network, the
  agent - unibox does not repeat. docs/sbx-pivot.md has why and how it
  got here.
- **A person's values are theirs.** The args an env declares are given in
  `~/.config/unibox/vars.toml`, for every env or one, and reach sbx only
  through a private `--env-args-file` removed when sbx is done. A run
  stops while a required one is missing; `run`, `sandbox create` and
  `init` ask for it at a terminal. The CPUs and memory a sandbox gets are
  the person's alike (`[resources]`, by hand), over a default the team
  may give in its unibox.yaml files (`resources:`): shares are resolved
  on the host at each create and handed to sbx in a last sbxenv file of
  `sandboxOptions` alone (`resources.go`). Between every env and one env
  sits every env of one env repository (`env_repos`, by `EnvRepoKey`),
  in config.yaml and vars.toml alike.
- **One client of sbx, behind an interface.** `Runtime` in `runtime.go`
  is what the manager asks of sbx; `sbx.go` is the only implementation,
  `fake_test.go` the tests'. It is there for tests, not for another
  runtime: nothing promises one.
- **A sandbox is created by sbx from the env.** `sbx env create` with the
  files and args, at the user's terminal, since sbx asks there to approve
  an env and its host commands. A creation that did not finish is retried
  by the next `create` or `run`. The sandbox keeps a fingerprint of the
  files, kits and args; a change is told by doctor and the next start, and
  applied only by `sandbox recreate`, which keeps the tasks pending: each
  is prepared again - mounted, cloned, its conversations put back - by
  its next resume, so a recreate costs nothing per task.
  `--adopt` takes over a sandbox made with sbx, which unibox then removes
  only when forced.
- **Secrets are sbx's secrets, global unless a scope says otherwise.**
  `unibox secret` reads which services an env needs from its kits (`sbx
  kit inspect`, with `--kit-arg` from the env's values) and bindings,
  compares them with `sbx secret ls`, and has `sbx secret set` store the
  rest. A token of an env's or a sandbox's own (`--scope`, `s` in the
  list) is a command in config.yaml (`envs.<env>.secrets`,
  `sandboxes.<name>.secrets`, the narrowest winning), which `syncSecrets`
  has sbx keep as each sandbox's own at every start, as a recreate takes
  those away. Typed in, it goes to the system's keychain through its own
  program (`keychain.go`: security, secret-tool, PowerShell with DPAPI),
  which asks on the terminal, and the command reads it from there; read
  from gh, the command is `gh auth token`. `init` keeps each env's
  missing tokens as the env's own where the system has a keychain, so a
  token for one env reaches no other's sandboxes, and sbx's global ones
  only where it has none; a subscription's sign-in is sbx's for every
  sandbox whatever the scope asked. `s` in `unibox secret` makes one global.
  A binding the team's unibox.yaml says `optional: true` of is offered
  by init with skipping first; sbx sends a bound service's requests
  unchanged while no token is stored (checked with 0.55), so nothing fails.
- **A task mounts by default.** Directories go to `/work/<task>/<repo>`
  through `sbx mount`; the agent can write the host's `.git`, which is
  told once per directory (`State.Mounted`). `task rm` unmounts, checks
  nothing of the host is left, and removes the root-owned mount points
  with `rmdir` as root - never `rm -rf` over a mount. What was done in a
  task with git is taken as it is, never refused (`adopt.go`): the branch
  a repository was switched to, a mounted checkout's on the host, becomes
  the task's at resume, and at a session's end what its directory holds
  is read in the guest - each repository's branch, and a clone made there
  by hand, with an origin, taken as the task's. `--clone` clones from the forge inside
  instead. `sbx ls --json` lists a sandbox's mounts, running or stopped
  (`SBX.Mounts`), which doctor compares with the tasks and `prune`
  unmounts when no task has them, but for a running session's socket.
  sbx does not start a sandbox with a saved mount whose host directory
  is gone - a socket left by a session that did not end cleanly - so
  `ensure` takes those away first (`dropGoneMounts`).
- **The agent is the kit's.** Its entrypoint names it; unibox runs it
  with `sbx exec` in the task's directory and prepares it before every
  session: claude's trust in `~/.claude.json`, copilot's
  `trusted_folders`, codex's config.toml. What unibox writes into an
  agent's own file sits between markers or is merged, never over the
  user's settings. An agent unibox does not know is still run.
  An agent with `Resume` and `HadSession` (claude, codex, copilot)
  continues its last conversation in the session's directory when it had
  one there, tested in the guest before it starts; `--new` starts it
  afresh. copilot's `--continue` takes the last session of the whole
  sandbox, so its test finds the id of the directory's own, which
  `sessionArg` puts in its `--resume=`. The conversations go with the
  sandbox's home, so a task's own (of its directory and its repositories',
  compared whole) are kept on the host after each session and before a
  recreate (`conversations.go`), and put back when the task is prepared
  in a sandbox made anew; they go with the task.
- **Task names are unique across sandboxes**, so a task alone finds its
  sandbox (`unibox resume <task>`).
- **init starts from the team's repository** (`cli/init.go`): the
  current one, a path, or a git address, which it clones with the user's
  own git into `$XDG_DATA_HOME/unibox/repos/<host>/<path>`. It offers every
  sbxenv file found and walks five steps: sbx (signed in, the network
  policy every sandbox starts from), Envs, Values, Secrets, Sandboxes. A step runs its command (`secret set`, `sandbox create`), so the walk and the commands never differ. Without a
  terminal or with `--no-input` it asks nothing and fails naming the flag
  (`--file`, `--var`) that gives what is missing. `unibox doctor` checks
  what the walk sets up.
- **unibox pulls what it cloned, and a clean checkout.** An env keeps the
  repository its files are in (`repo`) and the address unibox cloned it
  from (`source`); `env update` fast-forwards those, and the user's own
  checkout only while nothing in it is uncommitted and its branch follows
  a remote one (`Untouched`). `env branch` puts a clone of unibox's on a
  branch of its remote to try a merge request (`SwitchBranch`), every env
  of it going along; `env update` follows the branch rewritten
  (`TakeRewritten`), as long as nothing of the person's is in the clone -
  no change uncommitted, no commit the remote's reflog never had. A
  branch being tried is a notice before the updates (`BranchNotices`),
  told whether or not updates are checked. `destroy --all` leaves the clones.
- **What only unibox reads sits beside the sbxenv file.** The team's
  ports are in `<name>.unibox.yaml`, which sbx never reads, so a team
  member without unibox is limited by nothing. The team's ports are
  written by hand; the user's in config.yaml win over the team's, and
  besides by hand are named by `port add` (`a` in the list) and forgotten
  by `port rm` (`r`), which refuse a name an env has and the team's.
  `port default` (`d`) writes only whether one is on at start for the
  user, and `port on|off` only switches a running sandbox's. A project
  names its own in `.unibox.yaml` at its root (`projectports.go`), read
  where the task has it and kept on the task, published as
  `<repo>-<name>` while a task has it; a port the env has is only
  switched on. A taken host port is published on another and told: no
  port stops a start. The team's
  `settings:` there are defaults of the person's settings of the whole
  machine (`TeamSettingKeys`, `teamsettings.go`): taken while unsaid, by
  init and `ensure`, and asked again by init where the person's differ.
  `version_required` is checked before the rest of such a file is read.
- **Network rules have layers, applied a sandbox at a time.** The
  person's rules are a sandbox's (`sandboxes.<name>.network`), an env's
  sandboxes' (`envs.<env>.network`) or every sandbox's (`network:`),
  the narrowest winning for a host (`networkOf`). unibox gives each of its
  sandboxes its rules as its own in sbx, never sbx's global policy, and
  keeps what it gave (`NetworkRules`) so a rule taken away or moved is
  taken from sbx and nothing else is.
- **Nobody using unibox needs sbx's CLI.** The network policy
  (`unibox network`), `env.rememberHostCommands` (`unibox config`) and
  stray mounts (`unibox prune`) have commands, and every hint doctor or
  an error gives names a unibox command.
- **Every platform, without cgo.** unibox builds for Linux, macOS and
  Windows; what differs is behind build tags (locks, detaching a
  process). `GOOS=windows go vet ./...` checks it from any machine.
- **sbx's JSON changes shape between releases** (0.48 made `ls` bare
  lists); read a list through `sbxList`, which takes either. The oldest
  sbx unibox was checked against is `MinSBXVersion`, which `SBX.Available` and init refuse below; raise it when unibox
  starts relying on something newer.
- **The SSH agent is the user's call.** sbx forwards it by default; unibox
  refuses that until `ssh_agent` in config.yaml says yes or no (`init`
  asks, recommending no) and sets sbx to match. With it, sessions get
  `GIT_SSH_COMMAND` with `StrictHostKeyChecking=accept-new`. Editors
  over SSH (`ssh_sandbox`, `ssh <sandbox>.sbx`, for every sandbox) are
  asked alike; turning it on restarts sbx's daemon, which serves SSH only
  from a start with `feature.ssh` on, and a start that finds it lost
  turns it on again while no sandbox runs (`syncSandboxSSH`).
- **`unibox config` alone is the settings in tabs** (`settingsui.go`):
  Global, then each env with what it has of its own over Global - its
  `stop_idle`, author, co-author, CPUs and memory - and its args. sbx's
  settings are its daemon's, so they are Global's alone. A list's `tabs`
  turn by ←/→ as the action `tab:N`, which the command builds anew.
- **A noun alone at a terminal is a list to act in**, and `unibox`
  alone is `unibox task` (help elsewhere, or before init). `unibox port`
  switches a running sandbox's ports, `unibox task` (and `resume` without
  a task) resumes, names or removes a task, `unibox sandbox` opens,
  stops, recreates, removes or makes default a sandbox, and `unibox env`
  has a row for each sandbox of an env (`envRows`), as the context is one
  sandbox; `env`, `var`, `secret`,
  `network`, `repo`, `skill` and `context` are lists of `listModel` (`listui.go`),
  shown a tab at a time by `inTabs` where they are an env's or a
  sandbox's (see Lists at a terminal),
  filtered fuzzily after `/` (`fuzzy.go`), whose
  actions run their subcommand through `runStep`, each by a key (`*ui.go`,
  bubbletea). A list's line is cut to the terminal's width, or it wraps
  and is no longer drawn over; its keys are wrapped between two keys
  instead (`helpLines`), as a cut line would hide the last ones. Every
  list's rows scroll within `listRoom` (`scroll.go`): at most
  `listMaxLines`, fewer on a short terminal, never under `listMinLines`,
  with a line above and below saying how many more lie there
  (`scrolled`). A list with `reload` reads its rows again every
  `reloadEvery` (the network list, for refused hosts), never while it
  asks about a row nor after it ends (`reloads`), as an action changes
  what it reads. Every list's title has the context in its right corner
  (`contextCorner`, `titleLine`), where it matters or not. Nothing may write to the terminal while a list is drawn. An action that asks nothing more is
  `inPlace`: it runs while the list stays drawn, saying "working…", and
  the rows are read again after, as ending and drawing the list anew
  flickers. An action that takes the terminal or asks
  more ends the list and runs as its command would; without a terminal
  or with `--json` the noun lists as `ls` does.
- **Commands are a noun, then a verb** (`unibox sandbox stop`); only
  `run`, `resume`, `do`, `init`, `doctor`, `context`, `config`, `prune`,
  `destroy` and `version` stand alone. The argument is what a command
  acts on; the env it works in is `-e`, the sandbox `-s`, which default
  to `UNIBOX_ENV` and `UNIBOX_SANDBOX`, then the context (`unibox context
  use`), then the only one. The two never name different envs: the
  context keeps a sandbox, its env taken from it, `UNIBOX_ENV` means that
  env's sandbox, and `UNIBOX_SANDBOX` of another env beside it is refused.
  `sandbox rm` and `task ls` never take the
  default, so a forgotten context cannot remove or hide anything.
- **Repositories by name.** An env's index (`repos:` in the team's
  unibox.yaml files and the person's config.yaml, `repoindex.go`) gives
  tasks repositories by name; `default: always` ones go into every new
  task, cloned even beside mounted directories, as mount or clone is per
  repository (`RepoInput.Clone`); `context` ones (unsaid: `always`) keep
  their ref and are never pushed to. `task new` picks on one screen
  (`taskPickModel`): roles, work branch, push per row, task name. Nothing
  picked is a task of no repository (`Request.Bare`), named as typed or
  made up (`FreshTaskName`); a session starts in a task's one repository
  only when it is worked in (`sessionDir`).
  A repository's `description` is the team's, then the person's after it
  (`repo describe`, `e` in the list; `TeamDescription`,
  `YourDescription`), neither replacing the other, and is shown where it is picked and told to
  `unibox do`'s agent in the catalog, which finds a repository by it.
  `repo describe --ai` (`DescribeRepo`, `describe.go`) has the do agent
  write one headless in a task of its own, a context repository cloned
  from the forge where it can be (a mounted `.git` is no place for an
  unwatched agent), removed after, and writes it asking nothing; config
  writes of repositories are locked (`updateRepos`), as tools describe side
  by side. `Env.FindRepo` takes a name, a directory or an address (the
  entry of the address before a checkout found by origin), and
  `LocateRepo` finds it in every env, `describe` writing to each layer
  that names it. `repo add` unnamed asks `NameFor` over every env its
  layer reaches: what the layer has is that one, a name an env knows the
  address by is taken where it fits all, and a name another address has
  anywhere is never taken, the groups over it prefixed instead
  (`repoNamesOf`), as layers merge entries of one name.
  `instructions:` of the env and each repository become the task's
  `/work/<task>/AGENTS.md` (`CLAUDE.md` a link) before each session.
  `task add-repo` mounts or clones as the task's first repositories were,
  unless the request says (`Mount`, as the picker does, each row's
  `Clone` its own); `task rm-repo` takes one out, unmounting a directory
  and checking a clone (`repoCheck`) before deleting it.
  Every repository a task held is kept in `State.Recent` (`recent.go`)
  with its sandbox's env, the newest first, and offered to that env's
  tasks alone, as another env's sandbox may lack the forge's network or
  secrets: the picker searches them with `/`, lists them with `r`, `a`
  names one in the person's index for the env and `d` forgets it, as
  `unibox repo recent rm` does.
- **Skills are the env's, copied by unibox.** sbx's skills store is one
  for every sandbox, so it is left to the person: an env's skills are
  the team's `skills:` and `skill_sources:` in its unibox.yaml files and
  the person's in config.yaml, layered as repositories, `install: yes|no`
  (`skills.go`); a team's `path` without `url` is a directory of the env
  repository, relative to the file (`teamPaths`). Repositories of them are cloned with the person's git
  into `$XDG_DATA_HOME/unibox/skills`, per ref, moved only by `skill
  update`. `ensure` copies the installed ones into the sandbox as a tar
  (`syncSkills`), by fingerprint, and a change made while it runs at once
  (`SyncSkills`). sbx mounts its store read-only over the kit's agent's
  own directory, so each agent lists the directories it reads
  (`Agent.Skills`) and gets the first filled or writable that is no
  mount; claude's fallback is read through `--add-dir` (`SkillArgs`).
  Only a skill holding `.unibox-skill` is unibox's to replace or remove.
  The person names sources of their own in every layer
  (`skill_sources:`), and says for one sandbox alone
  (`sandboxes.<name>.skills`, `SandboxSkills`, `skill install -s`), so two
  sandboxes of one env may differ; `syncSkills` gives each sandbox its
  own. `unibox skill` has a tab of the person's skills for every env, then
  one per sandbox of each env, installed above what may be.
  `init` asks nothing of skills; the person's own written ones, in
  `~/.config/unibox/skills`, survive `destroy --all`.
- **Tasks are prepared side by side.** A sandbox's guard covers
  bringing it to its env and claiming the task, then lets go: the task's
  own work - mounts, its script, its conversations - runs under its own
  lock, and writes back its task alone (`putTask`), as others write
  theirs meanwhile. A sandbox brought to its env under 30 s ago, as it is
  now, is not checked again (`State.Ensured`, `freshlyEnsured`), and a
  task waits for the guard rather than failing (`waitGuard`). Within one
  run, sbx's settings are read with one `settings ls` and `sbx ls` once
  per change (`listed`), each dropped when unibox changes them.
- **Readying a task says what it does.** `Manager.Progress` is told each
  step of a run that takes sbx's seconds - checking the sandbox, its
  ports, network and tokens, the task, the agent - and "" whenever the
  terminal goes to `sbx env create` or the session; `runTask`
  (`cli/spinner.go`) draws it as a spinner, cleared before the manager's
  log writes. Anything new that hands the terminal on says "" first.
- **The JSON other programs read is a contract.** What `--json` prints
  (`internal/unibox/api`, and the skills, catalog and socket answers of
  `internal/unibox`) is in `website/reference/json.md`, what unibox takes
  (`run --spec`, plans, steps) in `website/reference/specs.md`: a field
  added there is added to the page in the same change. A field added is
  no new `api_version`; one renamed, taken away or meaning otherwise is,
  and a breaking change in the changelog.
- **`unibox do` plans; the person approves; unibox starts.** By default
  the sandbox's agent is asked once, headless (`PlanTasks`, `plan.go`):
  the catalog and `PlanFormat` are its prompt, each agent's
  `headlessArgs` start it, `agentAnswer` reads the events claude, codex
  and copilot print as JSON lines for the spinner and the answer, and a
  plan `CheckPlan` refuses is asked again once with why. Which agent plans, on
  which model and effort, is `DoAgent`: what was asked, the person's
  `do_agent`, `do_model` and `do_effort` (`DoSetting`), the team's `do_orchestrator:` of the env (`TeamDo`), the sandbox's agent;
  `howArgs` says model and effort as each agent takes them. `--chat` runs
  the agent in a bare `<name>-orchestrate` task with `--rm` instead.
  Every agent's session (`runTask` sets `sessionHook`) gets a `Broker`
  (`orchestrate.go`) on a unix socket mounted into its task's `.unibox`
  (sbx carries a socket through a mount; the point is rmdir'd as root
  after, `UnmountSocket`), named in `UNIBOX_SOCKET`, and is told of it in
  its own home instructions between marks (`HomeInstructions`,
  `homeInstructionsScript`), which leaves `sessionDir` as it was. The
  socket reads the `Catalog` and proposes a `Plan`, nothing more: a plan
  waits in the host's `plans/` files (`planstore.go`), decided by
  `unibox plan`, which the dialog `Launcher.Dialog` floats over the
  session runs, and every list tells of. A plan is names `CheckPlan`
  holds to the catalog - and to the checkouts tasks mount, which stay on
  their branch (`sharedCheckout`, also in `resolveForTask`) - checked
  again as it starts (`RecheckPlan`); unibox makes each `unibox run`
  itself (`RunArgs`, with a hidden `--hold` that keeps a failed start on
  its terminal) and opens them with `Launcher.Open` in an empty directory
  of unibox's (`PlanDir`), as a name of the index is never a path; the
  launcher focuses the terminal nearest the person, the first it made. Rex is the one
  launcher, by `REX_SERVER`.
- **A terminal that resumes programs brings a task back** (`resume.go`,
  OSC 7577, Rex): `main` takes `OSC7577_TOKEN` out of the environment
  before anything starts, so no child - least of all a sandbox - has it;
  a task's session reports `unibox resume <task>` (`--shell`) as it takes
  the terminal (`session`), and clears it as it ends unless a hang-up or
  termination - the terminal ending - ended it (`runChild`). Headless
  agents and `sandbox shell` report nothing.
- **A locked task is removed by nothing** (`api.Task.Locked`, `task
  lock`): `removeTask` and removing its sandbox refuse it even forced,
  `Destroy` refuses before removing anything, and `putTask` keeps the lock
  (and `Created`) of the state's copy, as a run may have read the task
  before it was locked. Unlocking is the only way past it.
- **A plan resumes a task there is, never makes it again.** The catalog
  carries where `do` is asked from (`Context.Here`, `PlaceOf`: the
  checkout's top, branch and origin) and marks the tasks holding it
  (`CatalogTask.Here`, `Place.Holds`); a planned task with `resume`
  names one of them and becomes `unibox resume`, checked by
  `checkResume`, and `choose` puts several to the person to pick one
  (`askPlan`). `unibox resume` alone does the same matching itself
  (`TasksAt`), with no agent: one task resumes at once, several are
  asked about in a line, none is an error - never the list of every task.
- **A task's agent uses its socket only when asked.** It clones, switches
  branches and works with git in its task itself, as the person says
  (`taskWords`); a repository goes through unibox - indexed, added or
  removed by a plan - only when the person asks for unibox, or for a
  plan of other tasks. A repository unibox gave the task it never
  deletes nor unmounts itself, as a mounted one is the person's own.
- **`--rm` removes a task as `task rm` would**, after its session's lock
  is let go and before an idle sandbox stops; with work the forge lacks it
  stays and says so. Unibox's own AGENTS.md and its CLAUDE.md link are no
  such work.
- **What is newer is told, never waited on.** A command at a terminal
  claims a due check (`ClaimCheck`) and starts `unibox update-check`, a
  hidden command, as a process of its own; it asks GitHub for unibox's and
  sbx's releases daily and fetches the env repositories every four hours
  without prompts, into `~/.cache/unibox/updates.json`. Commands tell what
  the last one found after they finish and lists in the line under their
  title (`noticeLine`); doctor asks there and then. Tests never check:
  testenv sets `UNIBOX_NO_UPDATE_CHECK`.
- **unibox 1 is set aside, not migrated.** Its `state.json` becomes
  `state.v1.json` with the old sandboxes named once; its config.yaml keys
  are read and dropped at the next write.

## Tests

Every package's `TestMain` goes through `internal/testenv`
(`TestEveryPackageRunsInTheTestEnvironment` checks it): a temporary home,
a git configuration of the run's own, and a PATH with git, go and the
shell's utilities only. The manager's tests run over `fakeRuntime`
(`fake_test.go`), which runs a sandbox's commands in a temporary
directory, mounts as symlinks. The commands' tests that need sbx put a
stand-in on their own PATH (`fakeSBX` in `cli/login_test.go`, through
`testenv.WriteExecutable`) and are serial (`t.Setenv`); every other test
calls `t.Parallel()`. A command run through `hostCommand` gets a filtered
environment, so a stand-in is steered by files, not variables. Check the
real sbx on a throwaway sandbox, and remove it afterwards.
