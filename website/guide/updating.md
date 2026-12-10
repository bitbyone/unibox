# Keeping the Env Current

The team changes its repository; each person's sandbox follows when they
choose. Unibox pulls the repository and says what the change means for
you.

```sh
unibox env update          # every env repository
unibox env update dev      # the one dev comes from
```

```term
$ unibox env update
/Users/jdoe/.local/share/unibox/repos/github.com/acme/agent-sandboxes: updated
  env dev now asks for npmUser: unibox var set -e dev npmUser <value>
  env dev changed for sandbox dev: unibox sandbox recreate dev
unibox doctor checks the secrets they need
```

`env update` fast-forwards the env repository and says what that changes
for you: a value the env now asks for, a sandbox to recreate, a new sbxenv
file. A repository `unibox init` cloned is always updated; a checkout of
your own only when it has no uncommitted changes and its branch tracks a
remote one.

Then act on what it says:

```sh
unibox var set user jdoe      # a new value the env asks for
unibox secret set             # a new token
unibox sandbox recreate dev   # apply the changed env to the sandbox
unibox init                   # add a new sbxenv file as an env
```

## Try a branch

A change to the envs or the kits comes as a merge request. Try it before
it is merged by putting the env repository on its branch, and recreating
your sandbox from it:

```sh
unibox env branch                  # pick one of the remote's branches
unibox env branch feature/jira     # or name it
unibox env branch --default        # back to the default branch
```

```term
$ unibox env branch feature/jira
~/.local/share/unibox/repos/github.com/acme/agent-sandboxes: on branch feature/jira, for env(s) dev; unibox env branch --default goes back
  env dev changed for sandbox dev: unibox sandbox recreate dev
? Recreate sandbox dev from branch feature/jira now? Its tasks stay
```

`b` in `unibox env` does the same. Every env of that repository goes
with the branch. While it is on one, every list says so under its title,
as it tells of updates, and so does each command after it finishes;
`unibox env ls` and `unibox doctor` show it too. `unibox env update` follows the branch as it changes, rebased or
not; when the branch is merged and gone, it says to go back. Your tasks
stay through the recreate, on the branch and back. A repository you
cloned yourself is never switched: the branch - its remote's, or one of
the checkout's own - is tried in a worktree of unibox's, which every env
of the checkout is taken from meanwhile, and the checkout stays as you
left it. `unibox env` shows it as `your checkout → trying <branch>`,
and the lists, the commands and `unibox doctor` tell of it as above;
`unibox env update` follows the branch there, and `--default` goes back
to your checkout and takes the worktree away - kept, should you have
changed anything in it.

### New envs on a branch

A branch, or a pull, may bring sbxenv files no env is set up from yet.
`unibox env` lists them under the envs as *not set up*, and `i` on one
sets it up, as `unibox init --file` does; `i` on an env runs
`unibox init` for its repository again, which skips what is done.

## Told what is newer

At a terminal unibox tells you, after a command and in the right corner
under every list's title, when the env repositories have new commits, or
a newer unibox or sbx is out, with what brings it:

```term
$ unibox env ls
...
unibox 0.8 available · run brew upgrade unibox
agent-sandboxes has 3 new commit(s) · run unibox env update dev
```

It asks in the background and the command never waits on it: GitHub for
the releases once a day, `git fetch` of the env repositories every four
hours, which never asks for a passphrase or a password - a remote that
would is passed over. A nightly unibox is offered nightlies, a stable one
stable releases. `unibox doctor` asks GitHub there and then, and fetches
every env repository.

```sh
unibox config set update_check false   # never ask
UNIBOX_NO_UPDATE_CHECK=1 unibox ...    # not this time, as in CI
```

## Your values

```sh
unibox var ls                 # what the env asks for, and what you set
unibox var set user jdoe      # for the env of the context
unibox var set -g user jdoe   # for every env that asks for it
unibox var rm user
unibox var                    # the same as a list
```

Values are kept in `~/.config/unibox/vars.toml`. An env's own value wins
over a `-g` one. A changed value reaches the sandbox when you recreate it.
Never put a token in a value; `vars.toml` refuses one that starts with
`secret:`.

## Envs

```sh
unibox env ls                 # the envs and their files
unibox env show dev           # what dev's files declare, and what you set
unibox context use -e dev     # the env commands work in when not told
unibox env rm dev             # forget it; files and sandbox stay
unibox env                    # the same as a list
```
