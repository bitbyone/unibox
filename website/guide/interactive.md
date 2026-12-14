# Interactive Lists

Run a unibox command without arguments at a terminal and it opens a list
of what it names. Each list hints its keys under it. A key runs the same command you would type, so nothing differs
between the list and the command line.

```term
$ unibox sandbox
[blue]Sandboxes[/]                                    [dim]context sandbox[/] [b]dev[/] [dim]· env[/] [b]dev[/]

  SANDBOX        ENV  AGENT   STATE    TASKS  SESSIONS
[blue]>[/] [b][ok]dev (default)[/]  dev  claude  running  2      1[/]
  dev-big        dev  claude  stopped  0      0

[key]↑/↓ j/k[/] move · [key]enter[/] tasks · [key]space[/] make default · [key]s[/] shell · [key]p[/] ports · [key]i[/] inspect · [key]r[/] resources · [key]b[/] keep running · [key]x[/] stop · [key]c[/] recreate · [key]d[/] remove · [key]q[/] quit
```

Lists open from `unibox` (the tasks, as `task`), `sandbox`, `task new`, `repo`,
`skill`, `port`, `network`, `secret`, `env`, `var`, `config` and `context`. Most filter with
`/`.

A list takes a part of the terminal below your prompt, not all of it: at
most 20 lines of rows, fewer when the terminal is short, never fewer than
3. Rows beyond scroll with the cursor: `↑ 9 more` stands above the rows
shown when some lie above, `↓ 25 more · rows 10-15 of 40` below them when
some lie below.

Every list says in its top right corner the sandbox and env commands work
in when not told - the context `unibox context use` sets, `UNIBOX_SANDBOX`,
or the only one - also in a list that does not depend on it, such as
`unibox secret --all`. `space` in `unibox sandbox`, and on a row of
`unibox env` - one row for each sandbox of an env - sets it: of two
sandboxes of one env, either may be the default. Keys that do not fit
the terminal's width wrap onto the next line.

## Tabs

A list of what an env or a sandbox has shows one a tab, as `unibox
config` does: it opens on the one `-e` or `-s` says, else the context's,
which its tab marks with `●`, and `←`/`→` (also `h`/`l` and `tab`) turn
to another without changing the context. So you look at or change
another env's or sandbox's without setting the context, and see tab by
tab what lies where. A filter typed after `/` stays as the tab turns.

| List | Tabs |
| --- | --- |
| `unibox` / `unibox task` | All, then each sandbox's tasks |
| `unibox sandbox` | All, then each env's sandboxes |
| `unibox var` | your values for every env, then each env |
| `unibox repo` | each env |
| `unibox skill` | your skills for every env, then each sandbox of each env |
| `unibox secret` | each sandbox of each env |
| `unibox port`, `unibox network` | each sandbox |

Where the tabs do not fit the terminal's width, those around the one
shown stand in the title, and `‹ 3` and `4 ›` say how many more lie
either side. Moving always comes first: `h`/`j`/`k`/`l`, the arrows,
`tab` and `1`/`2` act on no row in any list.

## Two panels

A list to pick from - many rows, a filter, each on or off - shows what is
on above the rest, as `unibox task new` does: `unibox skill` has what is
installed above what may be installed. The filter searches the lower
panel; the upper one stays in sight. `1` and `2` go between them, each
keeping its row, and what is switched moves to the other panel while the
cursor stays where it was.

## Without a terminal

In a pipe, a script or with `--json`, the same command prints what its
`ls` prints:

```term
$ unibox secret | cat
SERVICE    STORED  NEEDED    FOR
anthropic  global  yes       the Claude API key
github     no      yes       the token git pushes with
```
