# Network

A sandbox reaches the hosts sbx's policy allows, the hosts the env's kits
add, and the rules added for that sandbox. sbx enforces all of it. Unibox
adds the list of what the sandbox was refused lately, rules per sandbox
kept across a recreate, and a way to hand rules back to the team's kits.

## The policy every sandbox starts from

sbx creates no sandbox until you choose, once on this machine, what every
sandbox may reach to begin with. `unibox init` asks, and so does the first
`unibox sandbox create` or `unibox run` at a terminal:

```sh
unibox network init             # asks
unibox network init balanced    # or allow-all, deny-all
```

`balanced`, recommended, lets a sandbox reach the AI services and package
registries of typical development; `allow-all` every host; `deny-all` only
what the env's kits and your rules allow. The rules below are added to it.

## Something is blocked

```sh
unibox network ls                    # your rules, and hosts refused lately
unibox network allow jitpack.io
unibox network allow '*.npmjs.org' registry.npmjs.org
unibox network allow stun.example.com:3478 --protocol udp
```

```term
$ unibox network ls
sandbox dev has no rules of its own; unibox network allow <host> adds one
the env's kits allow 29 hosts, sbx's defaults 195; --all lists them

refused lately - what the env may want to allow:
HOST              TIMES  LAST
jitpack.io        4      12m ago
repo.gradle.org   1      12m ago
unibox network export writes these and your rules for a kit of the env

$ unibox network allow jitpack.io
```

`network ls` lists the hosts the sandbox was refused recently, which is
usually the quickest way to see what to allow. `--all` adds the env's and
sbx's default hosts. `unibox network` alone at a terminal is the same as a
list to act in, read again every few seconds, so a host the agent is
refused while you watch shows up there: `a` allows the one under the
cursor - as it was refused, on any port (`apt.postgresql.org` for
`apt.postgresql.org:80`), its sibling subdomains (`*.postgresql.org`) or
its domain's at any depth (`**.postgresql.org`), picked from a short
list - and on any other row asks for a host to type.

## Block or remove

```sh
unibox network deny gist.github.com  # even if the env allows it
unibox network rm jitpack.io         # remove your rule
unibox network                       # the same as a list
```

## For one sandbox, an env's, or every sandbox

A rule is a sandbox's own unless you say otherwise: `-e` says it for every
sandbox of an env, `-g` for every sandbox. unibox gives each of its
sandboxes its rules as it starts, and at once to those running; a rule for
one sandbox wins over its env's, and an env's over every sandbox's, for
the same host. sbx's own policy for every sandbox is left as it is.

```sh
unibox network allow registry.npmjs.org -g     # every sandbox
unibox network allow '*.my2n.com' -e dev       # every sandbox of env dev
unibox network move jitpack.io every           # a rule of this sandbox's, now every sandbox's
unibox network move '*.my2n.com' sandbox:dev-b -g
unibox network rm registry.npmjs.org -g
```

`move` takes your rule a sandbox has - wherever you said it - or with `-e`
or `-g` the one you said there, to the sandbox alone (`sandbox`), every
sandbox of its env (`env`), every sandbox (`every`), or an env or a
sandbox named (`env:<name>`, `sandbox:<name>`).

`unibox network` has a Global tab of your rules for every sandbox, then
a tab for each sandbox, whose rules stand grouped - this sandbox, this
env, every sandbox, sbx's, then what was refused - and `v` shows the
sandbox's own alone. `s` moves the rule under the cursor, `a` and `n`
ask for which sandboxes a new one is. `space` picks rows into a panel of
their own, `[1] picked`; `1` goes there, where `a`, `n`, `s` and `d` act
on every row picked - refused hosts allowed at once, rules moved to
every sandbox together. `unibox network move` takes several hosts too.

## Hand rules over to the env

What one sandbox needed is often what everyone does. `unibox network
export` writes your rules and those added with sbx, less the hosts the
env's kits allow already, as a kit's network-policy entry; the hosts
refused lately follow as lines to uncomment:

```sh
unibox network export -s dev
```

```yaml
- type: com.docker.sandbox/network-policy@2
  config:
    runtime:
      allow:
        - jitpack.io
        # - pypi.org  # refused 3 times, last 2h ago
      deny:
        - gist.github.com
```

Merge it into the network-policy entry of one of the env's kits (a kit
has one), then `unibox sandbox recreate dev` applies the kit and `unibox
network rm` takes your own rules away. A kit's host is any protocol, so a
udp rule is marked. The `unibox network` list does the same.

## Hosts

A host is a name, `*.name` for its subdomains, `**.name` for any depth, or
`name:port`. The protocol is tcp unless `--protocol` says `udp` or
`tcp,udp`. Add `-s dev` for another sandbox than the default.

Your rules are kept in `config.yaml` under the sandbox's name, applied
again after each recreate, and removed with the sandbox. A host the whole
team needs belongs in a kit: ask the env's maintainers.
