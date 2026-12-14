# Ports

sbx publishes a sandbox's ports with `sbx ports`. Unibox adds names: the
team lists the ports its projects listen on, each person decides which are
on when the sandbox starts, and a running sandbox's ports are switched in
a list. A port reaches your machine only when published, on `127.0.0.1`.

## Open a port

```sh
unibox port ls                       # the ports, whether on, and their URLs
unibox port on vite                  # a named port
unibox port on vite=15173            # on another host port
unibox port on --map 8080:3000       # a port no file names
unibox port off vite
unibox port                          # the same as a list
```

```term
$ unibox port
[blue]Ports of sandbox dev, until it next starts[/]

[blue]>[/] [ok]on [/]  [b]spring  [/]  start on   8080:8080  http://127.0.0.1:8080  the Spring Boot application
  [dim]off[/]  vite      start off  5173:5173  -                      the Vite dev server
  [dim]off[/]  devtools  start off  9222:9222  -                      Chrome DevTools

[key]↑/↓ j/k[/] move · [key]←/h[/] off · [key]→/l[/] on · [key]space[/] switch · [key]m[/] on another host port · [key]d[/] on/off at start · [key]a[/] add yours · [key]r[/] forget yours · [key]enter/q[/] done
```

Add `-s dev` for another sandbox than the default. The sandbox must be
running. These switches last until the sandbox stops; at the next start
the files below decide again.

A mapping is `[[HOST_IP:]HOST_PORT:]SANDBOX_PORT[/PROTOCOL]`. `3000` alone
takes any free host port, a new one at each start; `8080:3000` uses host
port 8080.

## Named ports

The team can name ports in `unibox.yaml` at the root of the env repository
(every env) or beside the sbxenv file (`dev.unibox.yaml` for
`dev.sbxenv.yaml`). `unibox port ls` shows them.

Your own go in `~/.config/unibox/config.yaml`, for every env at the top or
for one env under it. A command names one there and publishes it in the
env's running sandboxes, or `a` in the `unibox port` list asks for its name
and mapping; `r` there forgets one of yours:

```sh
unibox port add api 8080:8080       # for the env, on at every start
unibox port add debug 5005 --off    # published only by unibox port on
unibox port add docs 4000 -g        # for every env
unibox port rm api
```

A name the env has already is refused; `unibox port on vite=15173` moves
the team's. Yours win over the team's:

```yaml
ports:                              # every env
  devtools: {port: '19222:9222', default: off}
envs:
  dev:
    ports:
      api: '8080:8080'              # on at every start
      vite: {port: '15173:5173'}    # the team's vite, on another host port
      storybook: {default: on}      # the team's storybook, on at every start
```

A port with `default: off` is published only by `unibox port on`. A
change is applied at the next `run`, `resume`, `sandbox shell` or
`port on|off`.

Whether a port is on at start is also set for you by a command, or in the
`unibox port` list, which marks such a port `(yours)`:

```sh
unibox port default spring on       # on at each start of the env's sandboxes
unibox port default spring -        # as the team's files say again
```

Order, later wins: `unibox.yaml`, `<env>.unibox.yaml`, your top-level
`ports:`, your `envs.<env>.ports:`.

## A project's ports

A project knows the ports its dev servers listen on. It names them in
`.unibox.yaml` at its root, as the team names its own:

```yaml
# fe-my2n/.unibox.yaml
ports:
  vite: {port: '5173:5173', description: the dev server, default: on}
  storybook: {port: '6006:6006', default: off}
```

Whenever a task with the repository is prepared or resumed, unibox reads
the file where the task has it - your checkout mounted, or the clone in
the sandbox - and publishes the ports while the sandbox has a task with
the project: `fe-my2n-vite`, `fe-my2n-storybook`, from *project
fe-my2n* in `unibox port`. `default: off` is published by `unibox port
on` alone. When the last task with the project goes, so do its ports.
A context repository runs no dev server, and names none.

- A port the env names already - the same port in the sandbox - is the
  env's: the project only switches it on, while it has `default: on` and
  your config.yaml does not say the env's is off.
- Of two projects naming one port in the sandbox, the first task's stands;
  the other is told and left out.
- A project's port is published on this machine's loopback alone: one
  that names another host address is told and left out, as a project's
  file is anyone's who can push to the repository.
- Other keys of the file are left be, for a newer unibox.

## A host port that is taken

When a port's host port is taken - by another sandbox, or by a program of
this machine - the port is published on a free host port instead, and
told:

```term
port fe-my2n-vite of sandbox dev: host port 5173 is taken, so it is published at 127.0.0.1:54012
```

The next start tries its own again, and keeps it where it is while that
is still taken. Nothing about a port stops a sandbox from starting or an
agent from running.
