# Secrets

Every token a sandbox uses - the agent's login, the forge, a registry - is
an sbx secret, kept by sbx on your machine and put into requests by its
proxy; a sandbox sees placeholders only. Unibox adds which tokens an env
needs, read from its kits, and where each one is made. It never sees a
token's value: sbx asks for it.

## See what is missing

```sh
unibox secret ls
```

```term
$ unibox secret ls
SERVICE    STORED  NEEDED    FOR
anthropic  global  yes       the Claude API key
github     no      yes       the token git pushes with
npm        no      optional  the registry's token
```

## Store them

```sh
unibox secret set               # sbx asks for each missing token
unibox secret set --all         # the optional ones too, such as one you skipped at init
unibox secret set github        # one, by name
unibox secret set copilot -g    # open the page where a new one is made first
unibox secret                   # the same as a list
```

sbx asks on your terminal; the value goes from your keyboard to sbx and
never through unibox. Add `-e dev` for another env than the default.

Before sbx asks, unibox offers *I have a token* or *Generate a new token*
when it knows where the token is made: GitHub's fine-grained token page
for `github` and `copilot`, filled in with the permissions they need, and
any page the env's team names. A new token opens that page in your
browser; make it there and paste it at sbx's prompt. What the token has to
be - the `hint` - is said under the question and again where sbx asks.

With `gh` signed in to github.com, `github` and `copilot` also offer *Your
gh login*: sbx then runs `gh auth token` whenever a sandbox needs the token,
so it follows your login. It hands over the whole login, every repository
and scope it has, where a token of its own reaches only what it is made
for.

```term
$ unibox secret set github
github: the token git pushes with
[blue]?[/] [b]The github token[/]  Generate a new token
  the browser opens https://github.com/settings/personal-access-tokens/new?name=...; make the token there, then paste it here
[dim](sbx's prompt for the value)[/]
```

The team names its own pages under `secrets:` in `unibox.yaml`:

```yaml
secrets:
  gitlab:
    page: https://gitlab.acme.com/-/user_settings/personal_access_tokens?scopes=read_repository,write_repository
    hint: a GitLab token with read_repository and write_repository, nothing else
```

A token made more ways than one lists them under `ways:`, and unibox asks
which. A way with a `command` names what to run on your machine; unibox
runs nothing itself, and you paste what the command prints at sbx's
prompt:

```yaml
secrets:
  anthropic:
    ways:
      - name: Claude subscription
        command: claude setup-token
        hint: it signs you in and prints a token
      - name: API key
        page: https://platform.claude.com/settings/keys
```

```term
$ unibox secret set anthropic
[blue]?[/] [b]The anthropic token[/]  Claude subscription
  it signs you in and prints a token
  run claude setup-token in another terminal, then paste the token it prints here
[dim](sbx's prompt for the value)[/]
```

To keep a token in another store, give sbx a command it runs on the host
whenever it needs the value:

```sh
unibox secret set github --command 'gh auth token'
unibox secret set npm --command 'security find-generic-password -s npm -w'
```

A rotated token is then picked up without storing it again. sbx runs the
command from a temporary directory with no terminal, so use a program on
your `PATH` or an absolute path, never one inside a mounted repository.

## A token handed over by a program

A program that hands out tokens - a uniflow worker, a script reading a
vault - pipes one in with `--stdin`, which keeps it in your keychain for
the scope asked, asking nothing, and has sbx read it from there:

```sh
printf '%s' "$TOKEN" | unibox secret set github -e dev --stdin
printf '%s' "$TOKEN" | unibox secret set copilot --scope global --stdin
```

The token goes to the keychain's program on its standard input, never
its arguments. Set again, the new value reaches the sandboxes at once:
sbx otherwise holds on to what it read for up to an hour.

## A subscription or an API key

For Claude and Codex unibox asks which you have:

```term
$ unibox secret set anthropic openai
anthropic: Anthropic API access (API key or claude.ai OAuth)
[blue]?[/] [b]The anthropic token[/]  Claude subscription
  Claude Code signs in with your subscription itself: run /login in it the first time it starts; sbx keeps the sign-in
openai: OpenAI API access (API key or ChatGPT OAuth)
[blue]?[/] [b]The openai token[/]  ChatGPT subscription
  sbx signs you in with your ChatGPT account, in the browser
sbx has stored openai
```

An API key is typed at sbx's prompt. A ChatGPT subscription is signed in
by `sbx secret set openai --oauth`, which unibox runs. A Claude
subscription is signed in from Claude Code, with `/login`: Docker's Claude
kit manages api.anthropic.com and keeps the sign-in through sbx's proxy.
`unibox secret rm <service>` has sbx forget a service's token.

## A token of an env's or a sandbox's own

`unibox init` and `unibox secret set` without `--scope` keep a token for
the env alone, its sandboxes' own - set for another env, it offers to
keep the same token as this one's. `--scope global` keeps one every env
takes; `--scope sandbox`, one sandbox's own over its env's: a personal
sandbox with your own GitHub token beside the team's. The narrowest
wins: the sandbox's, then the env's, then the global one. Without a
keychain, or piped in, a token is kept globally. `unibox secret rm`
without `--scope` forgets the env's own where it keeps one, else the
global one.

```sh
unibox secret set github -s personal --scope sandbox     # typed into the keychain
unibox secret set copilot -e my2n-dev --scope env --command 'pass copilot-2n'
unibox secret rm github -s personal --scope sandbox      # the env's or global one again
```

Typed in, the token goes to your system's keychain, asked for by its own
program on your terminal, never through unibox: `security` and the login
keychain on macOS, `secret-tool` and the Secret Service (GNOME Keyring,
KWallet) on Linux - `libsecret-tools` on Debian and Ubuntu - and on
Windows PowerShell, which encrypts it for your account alone (DPAPI). sbx
is given the command that reads it, so `--command` with a command of
your own works the same.

The command goes to `config.yaml`, under `envs.<env>.secrets` or
`sandboxes.<sandbox>.secrets`, where it can be edited by hand. Unibox has
sbx keep it as the token of each sandbox it is for, set again at every
start: a recreate takes a sandbox's own tokens away, and a changed
command is applied. Removed with `rm --scope`, or with the sandbox, what
unibox stored in the keychain goes too, once no other scope reads it.

A global token typed in goes to the keychain the same way, under
`secrets:` in `config.yaml`, and sbx keeps the command that reads it as
its global token. Unibox gives it to sbx again whenever sbx lacks it - a
reinstalled sbx, a `sbx secret rm` - at the next start or `secret set`.
Where the team's `unibox.yaml` declares the service `custom`, the global
token is instead each sandbox's own, as an env's would be. Set globally
while an env or sandbox keeps a token of its own, which its sandboxes
take over the global one, `secret set` offers to drop that one; without a
terminal it says which `unibox secret rm` does it.

One GitHub token can do both Copilot's requests and git's, so `copilot`
is asked for before `github`, and an env or sandbox that keeps a copilot
token of its own offers *The copilot token* for `github` too: the same
command, so the same keychain item, kept apart as below. A fine-grained
token can reach an organization's repositories only where the
organization allows it, which is why the two are asked for apart; a token
for both needs Copilot Requests and what git needs. A token only sbx
keeps globally - one stored with an older unibox, or with `sbx secret
set` - cannot be read, so it is not offered as the same as another.

The team says which way it recommends under `recommended:` in its
`unibox.yaml`, and the question starts on it: a way's name, `token` (one
you have), `generate` (one made on the page), `gh` (your gh login), or
`copilot` for `github`. A way not offered, as gh signed out, leaves the
question where it starts otherwise.

```yaml
secrets:
  github:
    recommended: copilot
```

A second env asks for a token another env or sandbox keeps already: it
offers *The same as env personal's*, which copies that one's command, and
so reads the same keychain item, into the new env's own entry. Each is
then kept apart: taken out of one, the other keeps it, and set anew for
one, that one gets its own.

In `unibox secret` at a terminal, `s` (change scope) moves the token under the cursor:

```term
$ unibox secret -s personal
[dim]...[/]
[blue]?[/] [b]Where sandbox personal takes the github token from[/]  sandbox personal: its own, over its env's
[blue]?[/] [b]How the github token of sandbox personal is kept[/]  typed in; it goes into the macOS keychain
the macOS keychain asks for the github token of sandbox personal; it goes there, not through unibox
[dim](security's prompt for the value)[/]
```

Moved back to global, a token sbx has no global one of is asked for at
once.

## Which sandbox takes which

`unibox secret --all` lists every token kept, in every scope, with the
sandboxes that take it - and those a sandbox needs that are kept nowhere:

```term
$ unibox secret --all
SERVICE    SCOPE             KEPT      USED BY
anthropic  global            sbx       personal, team
github     global            sbx       team
github     sandbox personal  keychain  personal
gitlab     -                 missing   team (needed)
npm        global            sbx       -
```

A sandbox an env would make and has not yet is named with `(not made)`.
At a terminal the overview is a list to act in: `enter` stores the token
under the cursor again - one kept nowhere where you pick, global, the
env's or a sandbox's - `s` (change scope) moves it for one of the sandboxes that take it,
and `d` forgets it, asking first. Without a terminal, or with `--json`,
it is printed.

## One name, two hosts

sbx keeps one token a service name. If two teams' kits both name a
service `gitlab` for different GitLab servers, the token stored is sent to
both. `unibox doctor` says so:

```term
$ unibox doctor
[dim]...[/]
[b]Tokens[/]
  [warn]![/] secret gitlab  env dev sends it to gitlab.acme.com; env web sends it to gitlab.example.org; sbx keeps one token for all of them
                  [dim]→ have one team's kit name its service apart, such as gitlab-<team>[/]
```

## A placeholder in place of a credential

A kit's credential has sbx's proxy set one header of every request to its
host, whatever the client sent, and sbx applies one credential a host.
A server that reads the token differently by path - GitLab's git wants it
as a Basic password, its API and package registries in `PRIVATE-TOKEN` or
as a Bearer token - cannot be served that way, and the client's own
header, such as a project's npm registry token, is dropped too.

The team declares such a token `custom` in `unibox.yaml` instead, and the
kit declares no credential for it:

```yaml
secrets:
  gitlab-acme:
    page: https://gitlab.acme.com/-/user_settings/personal_access_tokens?scopes=api,write_repository
    custom:
      hosts: [gitlab.acme.com]
      placeholder: unibox-gitlab-acme-token
```

The sandboxes need it as a kit's credential, so `init` asks for it. unibox
has sbx keep it as a custom secret of each sandbox, read from the
keychain: the proxy puts the token in place of the placeholder wherever
the client sends it, in the headers sbx's `secret.custom.defaultHeaders`
setting names (Authorization and Private-Token among them) or those
`headers` gives. The kit puts the placeholder where the token goes - git's
credential helper, a `GITLAB_TOKEN` variable - and the sandbox never holds
the token. Kept for every sandbox, without a keychain, it is sbx's global
custom secret of that placeholder.

## Signing an agent in

The agent's login is one of the env's secrets, named by its kit -
`unibox secret ls` shows which. Store it like any other: with a token
from the provider, or a `--command` that prints one. The kit decides which
kinds of login it accepts; the env repository's README should say which
token to create.

`unibox secret set` asks for a token. To sign codex in with your ChatGPT
account instead, run sbx's browser login: `sbx secret set openai --oauth`.

## Good tokens

- Give the forge token the least it needs: the repositories you work on,
  contents write, no workflow scope.
- Protect `main` and release branches on the forge. The agent can push
  wherever the token can.

Tokens are sbx's to manage further: `sbx secret ls` lists them, `sbx
secret rm` removes one.
