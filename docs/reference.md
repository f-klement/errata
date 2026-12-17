# errata reference

This manual documents every key of `errata.yaml`, every check and rule key, every extractor with
its fields, limits and values a file only computes, the check protocol, scopes, the command line,
exit codes and the output formats, each in a section of its own. The
[README](../README.md) introduces errata, the [handbook](handbook.md) teaches it in the order a
new user needs it, with four checks worked through from the files to the fix, and
[GLOSSARY.md](../GLOSSARY.md) fixes the meaning of each word used here.

## Contents

- [The config file](#the-config-file)
  - [`required`](#required)
  - [`defaults`](#defaults)
  - [`flux`](#flux)
- [Checks](#checks)
  - [`generated`](#generated)
  - [`witness`](#witness)
  - [`in_place`](#in_place)
- [Rules](#rules)
  - [`compare`](#compare)
  - [`assert`](#assert)
- [Extractors](#extractors)
  - [A set of files](#a-set-of-files)
  - [A root below the top](#a-root-below-the-top)
  - [Paths](#paths)
  - [Filters](#filters)
  - [Values](#values)
  - [Values a file only computes](#values-a-file-only-computes)
  - [Several YAML documents](#several-yaml-documents)
  - [Documents in strings](#documents-in-strings)
  - [Mappings whole](#mappings-whole)
  - [Records](#records)
- [Extractor kinds](#extractor-kinds)
  - [`yaml`](#yaml)
  - [`json`](#json)
  - [`jsonc` and `json5`](#jsonc-and-json5)
  - [`toml`](#toml)
  - [`regex`](#regex)
  - [`text`](#text)
  - [`comment`](#comment)
  - [`literal`](#literal)
  - [`code`](#code)
  - [`markdown`](#markdown)
  - [`asciidoc`](#asciidoc)
  - [`rst`](#rst)
  - [`html`](#html)
  - [`marker`](#marker)
  - [`xml`](#xml)
  - [`ini`](#ini)
  - [`properties`](#properties)
  - [`tool_version`](#tool_version)
  - [`package_version`](#package_version)
  - [`dependency`](#dependency)
  - [`envfile`](#envfile)
  - [`gitlab-ci`](#gitlab-ci)
  - [`shell`](#shell)
  - [`github-actions`](#github-actions)
  - [`jenkins`](#jenkins)
  - [`etc`](#etc)
  - [`sudoers`](#sudoers)
  - [`table`](#table)
  - [`udev`](#udev)
  - [`audit`](#audit)
  - [`rsyslog`](#rsyslog)
  - [`k8s`](#k8s)
  - [`rendered`](#rendered)
  - [`live`](#live)
  - [`applied`](#applied)
  - [`dockerfile`](#dockerfile)
  - [`compose`](#compose)
  - [`gitops`](#gitops)
  - [`helm`](#helm)
  - [`kustomize`](#kustomize)
  - [`systemd`](#systemd)
  - [`k8s-env`](#k8s-env)
  - [`env`](#env)
  - [`image`](#image)
  - [`exists` and `size`](#exists-and-size)
- [Plugins](#plugins)
  - [Where a plugin comes from](#where-a-plugin-comes-from)
  - [`errata.lock`](#erratalock)
  - [Where errata looks for a plugin](#where-errata-looks-for-a-plugin)
  - [How a plugin runs](#how-a-plugin-runs)
  - [A plugin that reads a render](#a-plugin-that-reads-a-render)
  - [The `autotools` plugin](#the-autotools-plugin)
  - [The `cron` plugin](#the-cron-plugin)
  - [The `csv` plugin](#the-csv-plugin)
  - [The `hcl` plugin](#the-hcl-plugin)
  - [The `gemspec` plugin](#the-gemspec-plugin)
  - [The `cfn` plugin](#the-cfn-plugin)
  - [The `maven` plugin](#the-maven-plugin)
  - [The `dotenv` plugin](#the-dotenv-plugin)
  - [The `baremetal` plugin](#the-baremetal-plugin)
  - [The `kubernetes` plugin](#the-kubernetes-plugin)
  - [The `python-tool` plugin](#the-python-tool-plugin)
  - [The `proto` plugin](#the-proto-plugin)
  - [The `jsonl` plugin](#the-jsonl-plugin)
  - [The `istio` plugin](#the-istio-plugin)
  - [The `encrypted` plugin](#the-encrypted-plugin)
  - [The `editorconfig` plugin](#the-editorconfig-plugin)
  - [The `codeowners` plugin](#the-codeowners-plugin)
  - [The `msbuild` plugin](#the-msbuild-plugin)
  - [The `prometheus` and `alertmanager` plugins](#the-prometheus-and-alertmanager-plugins)
  - [The `taskrunner` plugin](#the-taskrunner-plugin)
- [Limits](#limits)
- [When a rule is unknown](#when-a-rule-is-unknown)
- [The check protocol](#the-check-protocol)
- [Scopes](#scopes)
  - [The reconciler model](#the-reconciler-model)
- [Command line](#command-line)
  - [Running part of a config](#running-part-of-a-config)
  - [The diff base](#the-diff-base)
- [Listing the checks](#listing-the-checks)
- [Output formats](#output-formats)
  - [The text report](#the-text-report)
  - [JUnit XML](#junit-xml)
  - [SARIF](#sarif)

## The config file

errata reads `errata.yaml` at the repository root, or the file `--config` names
([Command line](#command-line)). It has four top-level keys:

| Key | Required | Meaning |
|---|---|---|
| `checks` | yes | the list of checks, each a mapping of the [check keys](#checks) |
| `required` | no | the id of every check the file must hold: see [`required`](#required) |
| `defaults` | no | the `run` a program check takes when it sets none: see [`defaults`](#defaults) |
| `flux` | no | what errata cannot learn of Flux from the repository: see [`flux`](#flux) |

Keys are matched exactly: `Agree` is refused, not read as `agree`. The file is one YAML document;
a second `---` does not load, since the checks after it would never run. errata counts the
documents with a YAML decoder, so a `---` after a CR, NEL, LS or PS line break, or in a UTF-16
file, counts too. An empty document at the end, such as the one a last `---` makes, holds no check
and is ignored.

errata reads the file as YAML 1.1, where an unquoted `y`, `yes`, `on`, `no` or `off` is a bool,
`1e3`, `007`, `0x10` or `.inf` a number, and `~` null, and a key that takes a string gets the bool,
number or null back as a string: `true`, `1000`, `7`, `16`, `+Inf`, the empty string. A key that
takes a string and is written as an unquoted value that comes back as a string other than the text
written does not load: the error names the check, the key and the text, and says to quote it.
`id: y` would otherwise be the id `true`, and `run: [ls, .inf]` would pass `+Inf`. Write
`id: "y"` and `run: [ls, ".inf"]`. A value that comes back as written loads, so
`run: [head, -n, 5]`, `true` and `20.04` need no quotes. Every key that takes a string is held to
this, the extractors' names included.

### `required`

A config of fewer checks than its author meant loads and passes: delete an entry, and a CI job
that runs errata stays green without it. The top-level `required` key lists the id of every check
the config must hold:

```yaml
required:
  - lint-passes
  - version-agrees
checks:
  - id: lint-passes
    ...
  - id: version-agrees
    ...
```

With `required` set, the config loads only when `required` lists exactly the ids of its checks.
An id under `required` that no check has, and a check whose id `required` does not list, each
stop the load: `errata check` exits 2 before it runs anything, and the message names every such
id. An empty or null `required`, and an id listed twice, do not load either. An id under
`required` is held to the quoting rule above, as `id` is. A config without the key loads any
number of checks. `required` says which checks the config holds, not which ones run:
a check whose scope the run cannot reach is still skipped, with its gap in the coverage, and a
check that `--scope` or `--only` leaves out is neither missing nor extra
([Running part of a config](#running-part-of-a-config)).

The list sits in `errata.yaml` itself. Written as above, one id a line, the change that deletes a
check deletes its id's line under `required` in the same file and the same diff, and the change that
deletes `required` deletes a line for every check. The flow form, `required: [a, b]`, loads the
same, but it hides either deletion in one changed line, so write the list one id a line. A list in a
file of its own, named by `errata.yaml`, would be switched off by deleting the one line that names
it, with the list file left as it was. errata cannot stop an author who edits both the check and the
list; a reviewer sees both. A gate that must not rest on review keeps the list where the author's
change cannot reach it without an approval: a code owner on `errata.yaml`, or a CI job that compares
the `required` that `errata list --format json` prints with a list in a file only that job's owners
may change.

### `defaults`

Program checks often run one program each with their own id, such as a script that takes the id
of the check to run. The top level `defaults` key writes that command once:

```yaml
defaults:
  run: [python3, scripts/check-invariants.py, --only, <errata.id_underscored>]
checks:
  - id: no-latest-tags
    reason: An image tagged latest changes under a pinned deploy.
    scope: repo
```

A check with no `run` and no rule key is a program check and runs `defaults.run`, with its
placeholders replaced: `no-latest-tags` runs `python3 scripts/check-invariants.py --only
no_latest_tags`. A check with a `run` of its own keeps it, and a rule takes no default. Without
`defaults.run`, a check with neither `run` nor a rule key does not load.

| Placeholder | Becomes |
|---|---|
| `<errata.id>` | the check's id: `no-latest-tags` |
| `<errata.id_underscored>` | the id with each hyphen turned into an underscore: `no_latest_tags` |

errata replaces a placeholder inside one argument and never through a shell, so `--only=<errata.id>`
and `checks/<errata.id>.sh` work, and an argument stays one argument. An id is lower-case letters,
digits and single hyphens, so the text it puts in holds no space, slash, dot or leading hyphen: it
adds no argument and no option, and leaves no directory. A check's own `run` takes the same
placeholders. Any other text that starts with `<errata.`, in any case, such as a misspelt
placeholder, does not load, and neither does a program check's `run` or a `defaults.run` that lists
no argument. The placeholders need no quotes in YAML. A program that reads the id from
`ERRATA_CHECK_ID` needs no placeholder. `errata list` prints each check's `run` with the
placeholders replaced, as the command errata starts.

A default `run` is a program errata starts with the job's environment, secrets included, as a
check's own `run` is. [Checks](#checks) says what that means on a ref you do not trust.

### `flux`

errata reads a `${name}` in a Kubernetes manifest as not literal where Flux's post-build
substitution replaces it, and it decides that from the Flux Kustomizations the repository holds
([`k8s`](#k8s)). A fleet that keeps its Kustomizations in another repository, which points its
source at this one, holds none here to find. The top level `flux` key says so:

```yaml
flux:
  substitutes: true
checks:
  - ...
```

With `substitutes: true`, every `${name}` the [`k8s`](#k8s), [`kustomize`](#kustomize),
[`rendered`](#rendered) and [`applied`](#applied) kinds read in the repository is not literal:
unknown by default, left out under `skip_not_literal`. errata does not scan the repository for a
Kustomization then. Where an object is marked `kustomize.toolkit.fluxcd.io/substitute: disabled`,
`k8s` and the render path keep its values literal and `kustomize` does not, as without the key.
Other kinds, [`yaml`](#yaml) among them, read a manifest's `${name}` as written; read the manifest
through `k8s` for the mark. With `substitutes: false`, no `substitutes`, `flux: null` or no `flux`
key, the Kustomizations the repository holds decide, as above.

`substitutes` takes a bool as YAML reads one, so `yes` and `on` are `true`, as under
[`in_place`](#in_place). A quoted `"true"`, a number, a list and `null` do not load, nor does a key
of another name or case under `flux`: `null` would otherwise turn the key off with it still in the
file.

## Checks

A check is a program check, a rule or a [generated check](#generated). A program check has
`run`, or takes the file's [default run](#defaults); a rule has `extract`; a generated check
has `generated`. A check with two of them does not load, and neither does a check with none when
the file sets no default run. A file with no checks does not load
either: it would run nothing and pass.

A program check is code. Its `run`, or the [default run](#defaults) it takes, is a program errata
starts, and so is a generated check's generator. Each runs from the repository root, or from a copy
of it ([`in_place`](#in_place)), with the environment of the job that runs errata, secrets
included, plus the variables [the check protocol](#the-check-protocol) names. A rule's extractors
read files and start nothing. On a ref you do not trust, such as a merge request from a fork, the
config's programs, its default `run` and its generators are that ref's, and so are the scripts they
start. Run errata there in a job without secrets, or with a config of rules only that a ref you
trust holds, named with `--config`: the ref's own `errata.yaml` can add a `run`.

Every check has these keys:

| Key | Required | Meaning |
|---|---|---|
| `id` | yes | lower-case words joined by single hyphens, unique in the file |
| `reason` | yes | why the check exists and what breaks without it |
| `scope` | yes | `repo`, `live` or `applied`; a generated check is always `repo`, and a rule is `live` or `applied` only when it holds a [`live`](#live) or [`applied`](#applied) entry |
| `provider` | scope `live` or `applied` | the plugin that reaches the running system, by its name: `kubernetes` for `errata-ext-kubernetes`. Lower case letters, digits, `_` and `-`, starting with a letter. A rule of scope `live` whose entries read several systems lists them, such as `[baremetal, kubernetes]` (see [Two providers in one rule](#two-providers-in-one-rule)). A repo check does not load with it, even as `provider: ""`; leave the key out or write `provider: ~`: see [Scopes](#scopes) |
| `run` | program check, unless the file sets a [default run](#defaults) | the command, as a list of arguments, run from the repository root |
| `timeout` | no | program check and generated check: a positive Go duration such as `10s` or `2m`; default `30s`. Zero or less does not load |
| `generated` | generated check | the committed file and its generator: see [`generated`](#generated) |
| `extract` | rule | the rule's extractors, each under a name of its own that is a CEL identifier (see [assert](#assert)) |
| `agree` | rule: this or `assert` | the extractors whose values must all agree |
| `compare` | no | agree only: how the values must agree, `text` (the default), `semver` or `image` (see [`compare`](#compare)) |
| `syntax` | no | `compare: semver` only: the ecosystem whose rules read the values, `npm`, `cargo`, `pep440`, `go`, `rubygems`, `deb` or `rpm`; unset, errata reads the first five (see [`compare`](#compare)) |
| `assert` | rule: this or `agree` | a [CEL](https://cel.dev) expression over the extracted values that must be true |
| `allow_empty` | no | rule only: the extractors that may find no value, such as `[client]` |
| `skip_not_literal` | no | rule only: the extractors whose not literal values are left out, such as `[php]`; only an extractor that can return a not literal value may be listed (see [Values a file only computes](#values-a-file-only-computes)) |
| `normalize` | no | rule only: `trim`, `lower` or both, in order, applied before `agree` compares or `assert` sees the values |
| `in_place` | no | program check and generated check: `true` runs the check in the repository, alone, rather than in a copy of the tree beside the others; default `false`: see [`in_place`](#in_place). A rule does not load with it |
| `witness` | no | scope `repo` only: one to eight fixtures under `.errata/witness/` on which the check must report false, such as `[toolchain-drifts]`: see [`witness`](#witness) |

### `generated`

A file the repository commits and a program generates, such as a public copy of a document with
private sections stripped, must be what the program prints today. A generated check names the
file and the generator:

```yaml
checks:
  - id: architecture-public-copy-is-current
    reason: architecture.md is handed to people, and is generated from architecture-full.md.
    scope: repo
    generated:
      file: architecture.md
      run: [python3, scripts/build-architecture.py, --stdout]
```

errata reads the file, then runs `generated.run` and compares what it prints on stdout with the
file as it was read, byte for byte.
When they differ, the check is an erratum that names the first line and column where they part,
and quotes each side from a little before that column to the end of the line:

```text
FALSE architecture-public-copy-is-current (repo)
  why:  architecture.md is handed to people, and is generated from architecture-full.md.
  said: architecture.md:15, column 7, differs from what its generator prints: the file has "## 1. The shape of it\n", the generator printed "## 1. Planted The shape of it\n"
```

The text and JUnit reports carry the place in that message, and SARIF puts the result on that
line of the file.

| Key | Required | Meaning |
|---|---|---|
| `generated.file` | yes | the committed file, relative to the repository root and inside it, as an extractor's `file` |
| `generated.run` | yes | the generator, as a list of arguments, run from the repository root; it takes the placeholders of a [default run](#defaults) |
| `generated.max_bytes` | no | the most bytes errata reads of the file and holds of the generator's stdout, and of its stderr apart: from 1 to 67108864 (64 MiB), default 33554432 (32 MiB) |

The generator runs as a program check does, through the same code: argv and never a shell, the
check's `timeout`, the environment the [check protocol](#the-check-protocol) gives, and on Linux
and macOS its own process group, which errata kills as the check protocol says. Its stdin is empty,
so a generator that reads stdin reads nothing and goes on. errata compares the output and never
runs it.

| What happened | Verdict |
|---|---|
| the output equals the file | true |
| the output differs from the file in any byte, a CR before a newline and the last newline included | false, at the first line that differs |
| nothing is at `generated.file` | false: the generator printed a file the repository lacks. On a [witness](#witness) the witness is unknown instead, and the generator does not run |
| the generator exits with any status but 0, exit 1 included, or cannot be started | unknown, with the end of its stderr |
| the generator runs past `timeout`, or writes more than `max_bytes` to stdout or to stderr | unknown; on Linux and macOS errata kills its process group |
| the file is over `max_bytes`, a directory, or a link that leads out of the repository | unknown |

Line ends are compared as they are: a file of CRLF lines differs from a generator that prints LF.
A generator that only writes its file needs a mode that prints it and writes nothing. Do not
wrap it as `make docs && cat docs/api.md`: errata reads the file before the generator starts,
so the check still fails on a stale file, but the generator has rewritten the file in the
working tree, and every check that runs after it reads the new one. A generated check takes
no default run, and a `run` or a rule's key beside `generated` does not load. Its scope is `repo`,
so `--fail-on-skip` never sees it skipped, and `required` lists it by its id as any other check.
[ADR 0011](adr/0011-a-generated-check-runs-its-generator-and-compares-what-it-prints.md)
says why errata runs a generator although rules never run anything
([ADR 0002](adr/0002-errata-reads-configuration-and-never-runs-it.md)), and argues each
verdict above.

### `witness`

A check that cannot fail passes on every repository, and a suite of such checks passes whatever the
repository holds: a regex that never matches under `allow_empty`, an assert that is true of any
list, a program that reads the wrong directory. A witness shows that a check can fail. The check
names a fixture, a small tree the repository commits under `.errata/witness/`, with a break planted
in it, and every `errata check` runs the check on that fixture as well and requires it to report
false:

```yaml
checks:
  - id: go-toolchain-agrees
    reason: The module and the image build with one Go.
    scope: repo
    extract:
      mod: {regex: {file: go.mod, pattern: '(?m)^go (\S+)'}}
      image: {regex: {file: Dockerfile, pattern: 'golang:(\S+)'}}
    agree: [mod, image]
    witness: [toolchain-drifts]
```

```text
.errata/witness/toolchain-drifts/go.mod        go 1.21
.errata/witness/toolchain-drifts/Dockerfile    FROM golang:1.22
```

A fixture holds only the files the check reads, laid out as in the repository. `witness` lists
one to eight fixture names, each lower-case words joined by single hyphens, so a check with three
branches can plant a break in each; checks may share a fixture. It loads on a check of scope
`repo` and on a rule of scope `live`, whose fixture records what its provider replies as well
([A witness of a live rule](#a-witness-of-a-live-rule)). A program check of scope `live` reaches
the system itself and an `applied` check's predict replies to what errata sends it, so no fixture
stands in for either, and neither loads with `witness`.

Each witness runs after its check, whatever the check's verdict, and adds a result of its own,
named `id [witness name]` in the text report and in JUnit:

| The check on its fixture | The witness |
|---|---|
| false | holds; the coverage line counts it, as `1 witness held.` |
| true | an erratum: `go-toolchain-agrees held on its witness toolchain-drifts, so it could not be shown to fail`. SARIF puts it at the check in the config |
| unknown, or the fixture is not a directory, or is reached through a symlink, wherever it leads, or git's index lists no file below it, or lists one below its path spelt in another case | unknown, which fails the run |
| skipped, as a `rendered` entry is when its plugin is not installed | unknown, naming the gap: the check did not run on the fixture |

The exit codes do not change. A clone in CI holds only the files git's index lists, so every kind
of check needs the repository's git index on a witness, a program check's included: a fixture the
index lists no file below makes the witness unknown before its check runs. A rule's reads of the
fixture (a `file:`, a glob, `exists` and a generated check's `generated.file`) then find only the
files the index lists below it, so a file the fixture does not commit reads as not there, as in a
clone. A walk, such as `tool_version`'s without `files:`, and `package_version`'s look at the
root list what the index lists below the fixture and never the disk, so neither finds an
untracked file. A file, a symlink or a directory the index lists that the disk does not hold as
one, such as a committed file deleted from the working tree, is unknown, since a clone holds it,
as ADR 0008 has it for a glob. A read through a committed directory the disk lacks is unknown,
whatever lies below it, even a path the fixture never committed. A symlink on the way is followed
only where the index lists it as a symlink: a clone checks out a file where the index lists one,
so a link put in its place on disk leads nowhere a clone's path does. A file on disk where the
index lists a symlink is unknown, since a clone follows the link there. An index entry below
`.Errata/witness/w` makes the witness `w` unknown on every OS, since macOS and Windows open that
directory as `.errata/witness/w`. Each kind of check runs on the fixture this way:

- A rule reads the fixture as its root. A `files:` glob matches the files git's index lists
  below the fixture, with the fixture's path cut off, so a file the fixture does not commit is
  not read, as in CI. An index entry with a `.` or `..` name or an empty one, which git does not
  write, is refused on every run, a real run's included: `a/../../x` below the fixture is
  outside it once cut, and `.errata/./witness/w/x` names a fixture's file that a real run would
  not pass over. A `file:` names a path inside the fixture, and a symlink that leads out of it
  is refused, as one that leads out of the repository is. errata opens the fixture's directory
  when it checks that no symlink leads to it, and the rule reads every file, walk and listing
  through that open directory, so a symlink put at `.errata`, `.errata/witness` or the fixture
  while the run is under way moves no read.
- A program check starts in the repository root, as on any run, so `[python3, scripts/x.py]`
  finds its script, and `ERRATA_ROOT` is the fixture's absolute path. A program must read the
  tree from `ERRATA_ROOT`. It reads by that path, so the directory errata checked does not bind
  it as it binds a rule: a symlink put in its way during the run moves its reads. It need not be
  bound, since it runs the repository's code with the job's rights. One that finds the tree from
  its working directory or its own path reads the repository, holds there, and its witness is an
  erratum, which is the point: a check that never reads the tree it is handed cannot be shown to
  fail. A program reads its fixture from the disk, not through git's index, so a file the
  fixture does not commit is read on a local run and is missing in CI: commit every file the
  program reads.
- A generated check reads `generated.file` from the fixture and runs its generator from the
  repository root with `ERRATA_ROOT` at the fixture. A fixture that holds nothing at
  `generated.file` makes the witness unknown without running the generator: on the repository
  the missing file is an erratum, which would hold the witness, but the fixture left the file
  out instead of planting a break in it, as a rule's file that is not there is unknown. The
  generator reads the fixture from the disk, as a program does, so commit every file it reads.

A witness runs under the check's own `timeout` and bounds, so each fixture costs one more run of
its check; a check without one costs nothing more. The real run passes over `.errata/witness/`:
a glob leaves its files out and the `tool_version` walk does not enter it, so a `**/*.yaml` does
not read a planted break, while a `file:` that names a path inside still reads it. It passes
over `.Errata/Witness/` and any other case of the two names too, on every OS, since macOS and
Windows open that as `.errata/witness/` and run its fixtures as witnesses. Other tools
do not know the tree: a dependency bot such as Renovate updates a `go.mod` or a `Dockerfile` in a
fixture as in the repository, and can bump both sides of a planted break into agreement, so list
`.errata/witness/` among the paths it ignores.
[ADR 0015](adr/0015-a-check-names-witnesses-on-which-it-must-report-false.md) says why the
witnesses run on every `errata check` and why a fixture is a tree of the repository.

#### A witness of a live rule

A rule of scope `live` takes `witness` as a repo check does. Its fixture holds the files of the
repository the rule reads, as any fixture does, and below `_live/` the replies its provider would
send each [`live`](#live) entry, which the witness reads in place of the provider:

```text
.errata/witness/<name>/_live/<provider>/<entry>/<reply path>
.errata/witness/<name>/_live/<provider>/<entry>.none
.errata/witness/<name>/_live/<provider>/<entry>/<host>/<reply path>
.errata/witness/<name>/_live/<provider>/<entry>/<host>.none
```

`<provider>` is the entry's own provider, so a rule of [two providers](#two-providers-in-one-rule)
records each entry's reply below its own provider's directory. `<entry>` is the entry's name under
`extract`, and each file of the reply sits below its
directory at the path the provider gives it: for `baremetal`, the path read without its leading
`/`, such as `proc/cmdline`; for `kubernetes`, each object as one JSON object at
`<apiVersion>/<kind>/<namespace>/<name>.json`, without the namespace for a cluster scoped object,
such as `apps/v1/Deployment/prod/api.json`. The empty file `<entry>.none` records a reply of no
file, which `read: {exists: {}}` reads as `false`, since git commits no empty directory.

An entry with [`hosts`](#on-each-host-of-a-list) records one reply for each host, in a directory
of the host's own below the entry's, and `<host>.none` there records that host's reply of no file.
The entry's form in the config decides whether that level is there, never what the directory
holds. The host is written with each byte other than an ASCII letter, a digit, `-`, `_`, `.` and
`@` as `%XX`, so `ssh://admin@nas1:2222` is the directory `ssh%3A%2F%2Fadmin@nas1%3A2222` and a
host never names a glob, a separator or another host's directory. On the witness the hosts are
the list's, or the values of the extractor `from` names, read from the fixture's files, and the
plugin is not asked about them. A host whose directory and `.none` are both missing makes the rule
unknown, naming the host, as a host that cannot be read does on the live system. A host that is
empty, `.` or `..`, that ends with a dot or with `.none` in any case, or whose directory name
would pass 255 bytes, and two hosts of one entry that differ in case alone, which macOS and
Windows open as one directory, make the witness unknown and `errata plugin record` refuse, since
their replies would share a directory.

The witness's reads of the repository's files pass over `_live/` at the fixture's top: a glob, a walk
and a listing name nothing there, and a read of a file there is unknown, so a glob such as
`**/*.json` cannot read a reply as a repository file. A repo check's witness reads its fixture
whole. This witness holds the rule `acpi-lax` above to its claim, since the host boots with the
setting removed:

```text
.errata/witness/acpi-dropped/_live/baremetal/cmdline/proc/cmdline    BOOT_IMAGE=/boot/vmlinuz quiet
```

On the witness no `live` entry asks its plugin: each reads its recorded reply through the
reader the entry names, as it reads a provider's, and every other entry reads the fixture's
files. The witness runs whether or not the plugin is installed and whether or not the system
can be reached, so a CI job with no ssh key and no kubeconfig, which skips the live rule, runs
its witness and requires the rule false. A plugin that is installed is still not asked to read. An
entry that renders, `rendered`, still asks its plugin on the witness, since a render reads files
and no system.

| The fixture | The witness |
|---|---|
| holds no reply of an entry: neither its directory nor its `.none` | unknown, naming the entry and the directory its reply goes in |
| holds both an entry's directory and its `.none` | unknown |
| holds a symlink below an entry's directory, or files past the entry's `max_bytes` | unknown |
| holds a kubernetes object at another path than its reply path, a file that is not one JSON object, or an object the entry does not select | unknown |
| holds a `.none` for an entry whose reader is not `exists` | unknown, as an empty reply of the system is |
| holds no reply of one host of an entry with `hosts` | unknown, naming the host, with the other hosts' values shown |

A recorded reply holds no reconciler's state, so the witness judges the objects as they stand
and is never [pending](#scopes): a fixture shows that the rule can be false, which a pending
verdict leaves open. An entry with `pinned` or `orphans` makes several reads of one entry, which
one directory does not record, so its witness is unknown and `errata plugin record` refuses it.

`errata plugin record <check-id> --witness <name>` writes the replies for you: it runs the rule
once against the live system and writes the reply each `live` entry read into the fixture, and
for an entry with `hosts` each host's reply into its own directory, replacing what the fixture
recorded for those entries, the replies of hosts no longer read included. Unedited, the fixture holds the system
as it is, so plant the break in a reply, copy beside it the repository files the rule reads, and
commit. A fixture is committed, so a reply in it is published with the repository: `record`
refuses a Kubernetes `Secret`, whose data the reply holds, and you review every other reply, such
as a file read with `sudo: true`, before you commit it. A rule that is skipped or unknown on the
live system records nothing.

### `in_place`

Rules run at once on a pool as wide as the CPUs errata may use. A program check or a generated
check may write to the tree, so when it runs in the repository it runs alone: every check before
it ends first, and none after it starts until it ends. When a config has two or more of them and
the pool has two workers or more, errata runs each one, and each of their witnesses, in a copy of
the repository of its own, on the pool beside the rules. Nothing a check writes in its copy
reaches the repository or another check, and errata removes the copy when the check ends.
[ADR 0019](adr/0019-a-program-check-runs-in-a-copy-of-the-tree.md) says why.

A program check whose last run took less than a second gains less from running beside another
than its copy costs, so errata copies a check only when it has no record of the check or its last
run took 1 s or more. The record is `durations.json` in the repository's directory of the user's
cache (below), a map from each program and generated check's name in the report to how long its
last run took. errata writes it after each run that used copies, to a file beside it renamed over
it, so two runs at once read one record or the other whole. A record that is missing, cannot be
read or does not decode is no record, so every check copies, as in a CI job that starts with an
empty cache.

The copy holds what the disk holds, not only what is committed. It is a git repository of its
own on the repository's branch, made in the user's cache (`$XDG_CACHE_HOME/errata` or
`~/.cache/errata` on Linux, `~/Library/Caches/errata` on macOS, `%LocalAppData%\errata` on
Windows), in a directory for the repository named by a hash of its path. The copy borrows the
repository's objects through git's alternates and takes a copy of its config, its refs, its
stash and `HEAD`, so a branch, a stash or a key set in the copy is the copy's own. On it errata
lays:

- every file the working tree changed, added or deleted, staged or not, every untracked file git
  does not ignore, and every file git assumes unchanged or skips (`git update-index
  --assume-unchanged` or `--skip-worktree`), copied with its mode, and a symlink as the same
  symlink;
- git's index, when a tracked file differs from `HEAD` or git assumes one unchanged or skips it,
  refreshed in the copy, so `git ls-files`, `git status` and `git diff-files` in the copy print
  what they print in the repository;
- every entry git ignores, such as `node_modules/`, a virtual environment or a `.env`, copied.

So a check finds the dependencies it needs installed, and nothing it writes, into an ignored
entry or anywhere else, reaches the repository. The ignored entries may hold 32 MiB at most: a
repository whose ignored files hold more, such as a workstation's tree with build output or a
nested clone, runs every check in place. When a check in place grows them past 32
MiB, the checks after it run in place too. A copy costs about 0.1 s and the size of the tracked
tree, whatever the size of `.git`.

The pool has one directory for each of its workers, `copy-0`, `copy-1` and so on, and each check
in a copy takes its worker's, emptied before it and removed after it. So a check runs at the same path from
one run to the next, and a cache keyed by the directory, such as Go's build cache, stays warm.
A second errata on the same repository at once takes spare directories, `spare-0`, `spare-1` and
so on, locked the same way. On Windows, which has no such lock, every copy is in a new directory
of its own. A check in a copy sees these differences from one in place: its working directory
and `ERRATA_ROOT` are the copy's paths, one of those directories, so a path it prints in a message
differs from the repository's; a file's modification time is when the copy was made; the copy's
git config is the repository's `.git/config` in another directory, so an `includeIf "gitdir:..."`
section matches the copy's path rather than the repository's, and a relative `include.path`
resolves against the copy's `.git`, where the file it names is missing, so a value such as
`user.email` or a URL rewrite from such a file can differ; and a rule or check after it does not
read what it wrote.

errata runs every check in the repository when copies would not save time or would not hold the
tree as it is: a config with fewer than two program and generated checks to run, including their
witnesses, that took a second or more; a pool of one worker; no `git` on the `PATH`, as in
errata's image; a root in no git repository or in one with no commit; a repository with a
`.gitmodules`, whose submodules a copy would hold empty; a sparse checkout, or one that was
sparse, which a copy would hold whole; a tracked file with a `filter` attribute, such as Git LFS,
which would run for every copy; a config that sets `core.worktree`, `core.splitIndex`,
`extensions.worktreeConfig` or `extensions.refStorage`; ignored files over 32 MiB; `GIT_DIR`,
`GIT_WORK_TREE`, `GIT_INDEX_FILE`, `GIT_COMMON_DIR` or `GIT_OBJECT_DIRECTORY` set, as a git hook
sets them; and a user cache that is inside the repository or cannot be made. A copy that cannot
be made once errata has chosen copies, such as on a full disk, leaves its check unknown, with
why.

Set `in_place: true` on a check that must write a file for a check after it to read, or that
keeps state in the repository for its next run. It runs in the repository, alone: the checks
before it end first, and a rule after it reads what it
wrote. A check in place among checks in copies waits only until the checks in copies before it
have made their copies, which then run on beside it, and errata reads the disk again after it,
so the copies made after it hold what it wrote. A check whose last run took under a second runs
in place the same way, so it does not keep two long checks around it apart.

```yaml
checks:
  - id: regenerated-client-builds
    reason: The client is generated, and the build after it reads it.
    scope: repo
    in_place: true
    run: [make, client]
```

When errata is stopped by an interrupt, `SIGTERM` or `SIGHUP`, it removes its copies and still
prints the report, in which each check that had not finished is unknown with a message that
starts `cancelled:`. When it is killed, its copy stays in the cache: the next run that takes the
same directory empties it, and the next run removes a spare directory no run holds.

## Rules

A rule names extractors and states how their values relate. This one says that the S3 endpoint in
a Service and the one in the client's config are the same host:

```yaml
checks:
  - id: s3-endpoint-agrees
    reason: >
      Clients read the endpoint from their config. If it stops naming the Service's address,
      every upload fails while the Service itself stays healthy.
    scope: repo
    extract:
      service: {yaml: {file: deploy/service.yaml, path: spec.clusterIP}}
      client:  {regex: {file: config/client.yaml, pattern: 'endpoint: "([^:]+):'}}
    agree: [service, client]
```

`agree` holds when every value from every named extractor has the same string form, or with
`compare: semver` the same version (see [`compare`](#compare)). It names
only extractors the rule declares, each once, and every extractor the rule declares, so none is
left out of the comparison by mistake. For an extractor that returns records, it names one field
of them, as `name.field` (see [Records](#records)). When the values differ, the message lists each distinct
value with every `file:line` it was found at:

```text
FALSE s3-endpoint-agrees (repo)
  why:  Clients read the endpoint from their config. If it stops naming the Service's address, every upload fails while the Service itself stays healthy.
  said: agree: the values differ
          "10.43.0.5" at deploy/service.yaml:12 (service)
          "s3.internal" at config/client.yaml:3 (client)
```

`normalize: [trim, lower]` compares the values with surrounding white space removed and in lower
case; the message shows them in that form. A rule has `agree` or `assert`, never both: one check
tests one relation, so two relations are two checks.

A rule fails closed. An extractor that cannot read its source makes the rule unknown, with the
extractor's error in the message. So does an extractor that finds no value, unless `allow_empty`
lists it, and one that returns a not literal value, unless `skip_not_literal` lists it (see [Values
a file only computes](#values-a-file-only-computes)). An agree rule that has fewer than two values
to compare is unknown too, so `agree: [tags]` over a regular expression with one match is unknown
and over two matches compares them. The exception is an agree rule where an extractor that
`allow_empty` lists came back empty: one value left is true. With no value at all an agree rule is
unknown, even when `allow_empty` lists every extractor. An assert rule has no such minimum: an
extractor that `allow_empty` lists and that finds nothing is an empty list, and the expression
decides, even when every extractor came back empty. Two extractors that read the same place, or a
name listed twice in `agree` or `allow_empty`, do not load. The same place is the same file,
however its path is spelt (`f`, `./f` and `d/../f` are one file), read by the same kind with the
same fields; a different `max_bytes` does not make a second place. An INI entry is one place
however the spec spells it, as its tool reads it: `section: remote, subsection: origin` and
`section: remote.origin` are one git entry. The load error names each extractor that reads a place
an extractor before it in name order reads, beside the first one, at most 8 of them, and then
counts the rest. A rule takes no `run` and no `timeout`: one that writes either does not load,
whatever the value, an empty or null `run` included. Its extractors read files inside errata
rather than running a program, and its scope is `repo` for the same reason.

### `compare`

`compare: semver` makes `agree` read every value as a version or a version range, so files that
state one version at different precision agree:

```yaml
checks:
  - id: node-agrees
    reason: CI, the image and local shells must run one Node release line.
    scope: repo
    extract:
      nvmrc:      {regex: {file: .nvmrc, pattern: '(.+)'}}
      dockerfile: {regex: {file: Dockerfile, pattern: 'FROM node:([0-9.]+)'}}
      engines:    {json: {file: package.json, path: engines.node}}
    agree: [nvmrc, dockerfile, engines]
    compare: semver
```

Versions agree at the precision each states. A version of one or two numbers, such as `20` or
`v20.11`, stands for every release that starts with them; a version of three numbers or more, or
with a pre-release, stands for itself. So `20`, `20.11.1` and `v20.11` agree, and `20` and
`18.19.0` do not. A range agrees when every version among the values satisfies it: `20.11.1`
agrees with `>=20` and with `^20.1`. A version of one or two numbers satisfies a range when some
release it stands for does, so `20` satisfies `^20.1`. That reading suits a floating version, such
as `node:20` or `.nvmrc` with `20`, which installs the newest release. It does not suit go.mod's
`go 1.21`, which is Go's language version 1.21 and still satisfies `>=1.21.4` here: set
`syntax: go` (below), or write the third number where the lowest release is meant. When no value
is a version, the ranges
agree when one release satisfies them all, and the text output says under the coverage line that
only ranges were compared:

```text
0 errata, 0 unknown. Coverage: ran 1, skipped 0.
  note on engines-agree (repo): agree: only ranges were compared, since no value is a version, and they overlap
```

When the values do not agree, the message names the first pair that does not, then lists each
value with every place it was found at and what errata read it as. A bound written with `-0`, as
in `<23.0.0-0`, lies below every pre-release of that version, as npm writes it:

```text
FALSE node-agrees (repo)
  why:  CI, the image and local shells must run one Node release line.
  said: agree: the version "18.19.0" does not satisfy the range ">=20 <23"
          "18.19.0" (version 18.19.0) at .nvmrc:1 (nvmrc)
          ">=20 <23" (range >=20.0.0 <23.0.0-0) at package.json:3 (engines)
```

A value that reads as neither a version nor a range, such as `lts/iron` or `latest`, makes the
rule unknown, and the message names the value with the reason. errata never compares it as text.
`normalize` applies before a value is read. A value of more than 1024 bytes is neither a version
nor a range. After the numbers, a version holds a pre-release after `-`, or one of the words `a`,
`alpha`, `b`, `beta`, `c`, `rc`, `pre`, `preview`, `post`, `rev`, `r` and `dev` in any case, so
`10ms`, `1st` and `20H2` are not versions. A value that is only a wildcard, such as `*` or `x`, is the range of
every version, and `vx` is neither.

The ranges of one rule may hold at most 1000000 intervals in all, each alternative of a range, each
piece a `!=` leaves and each release a comparator names a pre-release of counting as one. errata
counts them as it reads the values, with a version among them or not, and the value that passes the
bound makes the rule unknown, naming the bound, before any value after it is read. Real ranges hold
one to a few. On a build machine, in a pod of four cores, with 100000 distinct values of 1024 bytes
each, the most one extractor returns:

| Values | Time | Allocated |
|---|---|---|
| chains of `!=`, the most intervals for their length, refused at the bound after about 5000 | 1.2 s | 2.1 GB, most of it freed at once |
| as many ranges of about 140 alternatives as the bound allows, compared with each other | 2.9 s | 0.7 GB |
| ranges of about 140 comparators that fold into one interval, beside one version | 6.0 s | 3.2 GB, most of it freed at once |
| ranges of about 90 comparators that each name a pre-release of another release, beside one version, refused at the bound after about 11000 | 1.3 s | 1.0 GB |
| ranges of about 90 comparators that name pre-releases of one release, which errata keeps once, beside one version | 6.6 s | 3.4 GB, most of it freed at once |

The bounds hold under every `syntax` (below). Each syntax's own shapes of the same 100000 values
took no longer than the shapes above, on the same machine in the same run:

| `syntax` | Values | Time | Allocated |
|---|---|---|---|
| `npm` | ranges of about 140 alternatives, refused at the bound | 1.2 s | 0.9 GB |
| `npm` | ranges that fold into one interval, beside one version | 6.1 s | 3.3 GB |
| `npm` | comparators that each name a pre-release of another release, refused at the bound | 1.3 s | 1.1 GB |
| `cargo` | requirements that fold into one interval, beside one version | 6.1 s | 3.0 GB |
| `cargo` | comparators that each name a pre-release of another release, refused at the bound | 1.2 s | 1.0 GB |
| `pep440` | chains of `!=`, refused at the bound | 1.0 s | 1.7 GB |
| `pep440` | specifiers that fold into one interval, beside one version | 4.8 s | 2.2 GB |
| `pep440` | chains of `!=` with a local version, refused at the bound | 2.3 s, on another machine (below) | 1.9 GB |
| `go` | ranges of about 120 alternatives, refused at the bound | 0.9 s | 0.8 GB |
| `go` | ranges that fold into one interval, beside one version | 2.6 s | 1.4 GB |
| `rubygems` | chains of `!=`, refused at the bound | 0.8 s | 1.6 GB |
| `rubygems` | requirements that fold into one interval, beside one version | 3.4 s | 0.7 GB |
| `deb` | relations that fold into one interval, beside one version | 5.1 s, on another machine (below) | 0.2 GB |
| `rpm` | comparators that fold into one interval, beside one version | 5.1 s, on another machine (below) | 0.2 GB |

The process peaked at 951 MiB across the seventeen. The row for local versions was measured again
after local versions came to be ordered, on another machine, in a pod of three cores, where the
unset chains of `!=` took 2.2 s and 2.1 GB in the same run and the process peaked at 923 MiB.
The rows for `deb` and `rpm` were measured on a slower machine of two cores, where `npm`'s folded
ranges took 9.6 s and 3.1 GB and `rubygems`' 5.9 s and 0.7 GB in the same run, and the process
peaked at 471 MiB.
`compare: text`, the default, compares the string form, as above.

With no `syntax`, errata reads the version and range syntax of five ecosystems:

| Ecosystem | Versions | Ranges |
|---|---|---|
| npm | `1.2.3`, `v1.2.3`, `1.0.0-rc.1`, `1.0.0+build.5` | `^1.2`, `~1.2.3`, `>=20 <23`, `>= 20`, `1.2.x`, `*`, `^1 \|\| ^3`, and a hyphen range: two versions with a spaced hyphen between them, the second at its precision |
| Cargo | as npm | `^1.2.3`, `~1.2`, `=1.2.3`, `>=1.2, <1.5`, `1.*` |
| PEP 440 | `3.12.0rc1`, `1.0a1`, `1.0.post2`, `1.0.dev0`, `1!2.0`, `1.0+ubuntu.1` | `~=2.2`, `==1.2`, `==1.2.*`, `!=1.5`, `!=1.5.*`, `>=3.8, !=3.9.0, <4` |
| Go modules | `v1.2.3+incompatible`, `v0.0.0-20191109021931-daa7c04131f5`, `go1.22.1`, `go1.22rc1` | none: Go writes versions only |
| RubyGems | `3.3.0.preview1`, `1.0.0.pre`, `7.1.0.beta.2`; a word other than the ones above, such as `2.0.0.racecar1`, is refused | `~> 3.2`, `~> 3.2.1`, `~> 3.2, >= 3.2.1` |

Where the syntaxes differ, a rule that sets no `syntax` reads each form one way, and a value from
Python, Cargo or Go may then read otherwise than its tool reads it. `syntax` (below) reads it as
the tool does. Without it:

- A bare version in a range is that version at its precision, as in npm: `1.2` is every 1.2
  release. Cargo reads a bare `1.2` in a requirement as `^1.2`, so read a Cargo requirement
  through [`dependency`](#dependency), which writes the `^`.
- `>1.2` and `<=1.2` compare at the precision written, as npm and Cargo do: `>1.2` starts at 1.3.0,
  and `<=1.2` admits 1.2.9. PEP 440 and RubyGems would admit 1.2.1 above `>1.2` and refuse it under
  `<=1.2`. `==1.2` and `!=1.2` are PEP 440's, and compare with 1.2.0.
- A pre-release satisfies a range only when one of the range's comparators names a pre-release of
  the same numbers, as npm and Cargo decide: `2.0.0-beta.1` does not satisfy `>=1.0.0`, and does
  satisfy `>=2.0.0-alpha`. Two ranges overlap when they share a release; sharing only pre-releases
  is not enough.
- After `-`, a pre-release is SemVer's and orders by SemVer's rules, so `1.0.0-1` is a pre-release,
  not PEP 440's post release. Written without `-`, as PEP 440 and RubyGems write them, its words
  and numbers order apart, so `rc2` comes before `rc10`.
- A dev release comes before the pre-releases of its version, and a post release after the
  version, as PEP 440 orders them. Build metadata and local versions after `+` are never compared.
- PEP 440 spellings are read as written, not normalised. `1.0-post1` and `1.0-dev1` are SemVer
  pre-releases, where PEP 440 reads a post and a dev release. `alpha`, `beta`, `c`, `pre` and
  `preview` are not `a`, `b` and `rc`, so `1.0beta1` and `1.0b1` differ. A word is read in any case
  but compared as written, so `1.0RC1` is a version that differs from `1.0rc1`. `1.0.0-rc1` (one
  SemVer identifier) and `1.0.0rc1` (`rc` then `1`) differ.
- RubyGems accepts any word after the numbers. errata reads only the words above, so a version
  such as `2.0.0.racecar1` is neither a version nor a range, and its rule is unknown.
- `>1.7.0` admits `1.7.0.post1`, which PEP 440 leaves out of `>V` unless V is itself a post
  release.
- `===` compares text, so a value that holds it is neither a version nor a range.

`syntax` reads every value of the rule as one ecosystem documents its versions and ranges, and a
value written another way is neither, so the rule is unknown and names it. `deb` and `rpm` read a
package's version as dpkg and rpm order them, and a rule reads them only when it names one: with
no `syntax`, `1.0-1` is a SemVer pre-release below 1.0, where dpkg reads the revision 1 of 1.0.
A bare value is a version, so a requirement reaches the rule with its operator: here `dependency` hands back
Cargo.toml's `tokio = "1.35"` as `^1.35`, as Cargo reads it, which Cargo.lock's `1.40.0`
satisfies. A regex would hand back `1.35`, the partial version:

```yaml
checks:
  - id: tokio-locked
    reason: The lock resolves a tokio the manifest accepts.
    scope: repo
    extract:
      tokio: {dependency: {name: tokio, files: [Cargo.toml, Cargo.lock]}}
    agree: [tokio]
    compare: semver
    syntax: cargo
```

| `syntax` | Versions | Ranges | Read otherwise than with no `syntax` |
|---|---|---|---|
| `npm` | node-semver's: up to three numbers with no leading zero, a `v` before them, a pre-release after `-` and build after `+` only after three | node-semver's: comparators separated by spaces, sets of them joined by `\|\|`, `<`, `<=`, `>`, `>=`, `=`, `^`, `~`, x-ranges and hyphen ranges; an empty range, or an empty set beside `\|\|`, is `*`, and a number after a wildcard is one, so `1.*.3` is `1.x` | `~>1.2` is node-semver's `~1.2`, below 1.3.0, where the unset reading takes RubyGems' 2.0; commas, `==`, `!=`, `~=` and the words of PEP 440 and RubyGems are refused |
| `cargo` | up to three numbers with no leading zero, a pre-release and build after three: a bare value is a version, as `rust-version = "1.56"` is one in the Cargo book, and one or two numbers stay partial | the Cargo book's: comparators separated by commas, a bare comparator beside another read as `^`, `~`, `=`, `<`, `<=`, `>`, `>=`, a wildcard with no operator but `=`, and `*` as the only comparator | a comparator with no operator is `^`, so `1.2, <1.5` admits 1.4.0. `^1.2.3`, `~1.2` and `<2` stop below the pre-releases of the version after them, as the semver crate's `matches_caret`, `matches_tilde` and `matches_less` (src/eval.rs) hold the major, and the minor where written, so `2.0.0-alpha.1` satisfies neither `^1.2.3` nor `<2` beside `>=2.0.0-alpha.0`. `\|\|` and `v` are refused |
| `pep440` | PEP 440's, in its normal form: `1.0RC1`, `1.0c1` and `1.0-rc.1` are `1.0rc1`, `1.0-1` is `1.0.post1`, `1.0+Ubuntu-1` is `1.0+ubuntu.1` | PEP 440's specifiers: clauses separated by commas, each with an operator: `~=`, `==`, `!=`, `<=`, `>=`, `<`, `>`, and `.*` after `==` and `!=` | `>1.2` admits 1.2.1 and `<=1.2` refuses it; `>V` admits no post release of V and `<V` no pre-release of V, unless V is one; a pre-release or dev release satisfies a range only when an operator other than `!=` names one, as packaging 25.0 decides and the specification's `<V.rc1` asks; `==1.0` and `<=1.0` admit `1.0+abc`, `==1.0+abc` admits only it, and local versions order as the specification orders them, so `==2.1.0+cpu` and `==2.1.0+cu118` do not overlap. A bound written `+*` after a version lies above all its local versions |
| `go` | a module's, after `v`, where `v1.2` is `v1.2.0`; a toolchain's, with or without `go`, such as `1.21`, `1.21rc1` and `go1.21.0` | Go writes none: errata reads `<`, `<=`, `>`, `>=` and `=` before a version, separated by spaces or commas, sets of them joined by `\|\|` | every version stands for itself. `go 1.21` is the language version 1.21, below 1.21rc1 and 1.21.0, so it fails `>=1.21.4` and does not agree with `1.21.0`; before Go 1.21 the first release was 1.N, so `1.20` is 1.20.0. A pre-release satisfies a range as any version does |
| `rubygems` | Gem::Version's: a number, then any letters and digits after dots, a `-` read as `.pre.`, `1.0` equal to `1.0.0` | Gem::Requirement's: requirements separated by commas, a bare version read as `=` | `~> 3.2` stops below 4.0 and `~> 3.2.6` below 3.3; `>1.2` admits 1.2.1; `= 7.1` is 7.1 alone; a pre-release, a version with a letter, satisfies only beside a requirement that names one; any word is a pre-release, compared by its bytes, so `2.0.0.racecar1` is a version and `1.0.RC1` differs from `1.0.rc1` |
| `deb` | dpkg's: an epoch of digits and a colon, the upstream version, which starts with a digit and holds letters, digits, `.`, `+`, `~`, `-` and `:`, and a revision after the last `-`, of letters, digits, `.`, `+` and `~`, such as `1:2.38.1-5+deb12u3` or `1.0~rc1-1` | the relations of a Depends field: `<<`, `<=`, `=`, `>=` or `>>` before a version, separated by commas, such as `>= 1.0, << 2.0` | versions order as dpkg orders them: the epoch, then the upstream version, then the revision, each in runs of digits compared as numbers and runs of other characters compared one by one, where `~` lies below everything, even the end, and a letter below any other character. So `1.0~rc1` is below `1.0`, `1.0` equals `1.0-0` and `0:1.0`, and `1.0-1+deb12u2` is below `1.0-1+deb12u10`. A version stands for itself, revision and all: `1.0` does not agree with `1.0-1`, and `= 1.0` refuses it. dpkg's old `<` and `>`, which it reads as `<=` and `>=`, a bare version as a range, and `\|\|` are refused. dpkg only warns of an upstream version that does not start with a digit, or that holds another character; errata refuses both, so `latest` is not a version |
| `rpm` | rpm's EVR: an epoch of digits and a colon, the version, which starts with a digit, and a release after the last `-`, each of letters, digits, `.`, `_`, `+`, `~` and `^`, such as `1:3.0.7-27.el9` or `1.0^git1-1` | the comparators of a Requires field: `<`, `<=`, `=`, `>=` or `>` before a version, separated by commas, such as `>= 1.0-1.el9, < 2` | versions order as rpmvercmp orders them: the epoch, then the version, then the release, each in runs of digits compared as numbers and runs of letters compared by their bytes, a number above letters, and any other character only a separator, so `1_0` equals `1.0`. `~` lies below everything, even the end, and `^` above the end and below anything else. A version with no release stands for every release of it, as rpm matches one in Requires: `1.0` agrees with `1.0-3.el9` and satisfies both `< 1.0-1` and `> 1.0-1`, `= 1.0` admits `1.0-2.el9`, and `> 1.0` admits no release of 1.0. A bare version as a range, `==`, `!=` and `\|\|` are refused. rpm reads a version that starts with a letter; errata refuses it, so `latest` is not a version |

Under every syntax but `go`, `deb` and `rpm`, a version of one or two numbers stays partial, as
above: under `pep440`, `3.11` stands for every 3.11 release, so it satisfies `>3.11`, as 3.11.1 does, and
agrees with `3.11.4`. Under `cargo`, `rust-version = "1.70"` does not agree with a toolchain
channel of `1.82`, and `tokio = "1.35.0"` read by a regex is the version 1.35.0; read the
requirement through `dependency`, which hands it back as `^1.35.0`. The message names what each
value was read as, in the syntax: `(version 1.21)`, `(range >=1.21.4)`. Under `pep440` a bound
written `.post*` after a version lies above every post release of it, where `>1.7` starts:
`(range >1.7.post*)`.
`semver_satisfies(v, r, s)` reads in the syntax `s` (see [`assert`](#assert)), and `errata list`
names a rule's syntax, `any` for one that sets none.

`assert` reads versions with the same code, through `semver()` and `semver_satisfies()` (see
below), so the two never read one value two ways. Each call costs 1 and the bytes it reads toward
the expression's cost limit.

`compare: image` makes `agree` read every value as a container image reference, so a Dockerfile's
`FROM` and a manifest's container that name one image in two spellings agree:

```yaml
checks:
  - id: api-image-agrees
    reason: The image CI builds from is the one the cluster runs.
    scope: repo
    extract:
      base:   {dockerfile: {file: Dockerfile, instruction: FROM, stage: runtime}}
      deploy: {k8s: {file: deploy/api.yaml, object: {kind: Deployment, name: api}, container: api, path: image}}
    agree: [base, deploy]
    compare: image
```

errata reads a reference with github.com/distribution/reference, the package docker and
containerd read one with, by the grammar of the OCI distribution specification: a registry, a
repository, a tag after `:` and a digest after `@`, a tag and a digest together included. It fills
in what docker fills in: a reference with no registry is on `docker.io`, a repository of one part
on `docker.io` is in `library/`, `index.docker.io` is `docker.io`, and a reference with neither a
tag nor a digest has the tag `latest`. So `nginx`, `nginx:latest` and
`docker.io/library/nginx:latest` agree. References agree when their registries, repositories and
tags are equal, a registry in any case since a host name is one in any case (`GHCR.IO/org/app`
and `ghcr.io/org/app` agree), and their digests too where both write one: `redis:7` agrees with
`redis:7@sha256:...`, and two references of `redis:7` with different digests do not. A reference
with a digest and no tag has no tag, so `nginx@sha256:...` and `nginx:1.27@sha256:...` do not
agree, though docker would pull the same image for both; write the tag in both places, or compare
with `assert` and `image_ref()`.

When the references do not agree, the message names the first pair that does not and what differs,
the repository, the tag or the digest, then lists each value with every place it was found at and
the reference errata read it as:

```text
FALSE api-image-agrees (repo)
  why:  The image CI builds from is the one the cluster runs.
  said: agree: the image references "nginx:1.27" and "nginx:1.26" name two tags
          "nginx:1.27" (docker.io/library/nginx:1.27) at Dockerfile:8 (base)
          "nginx:1.26" (docker.io/library/nginx:1.26) at deploy/api.yaml:19 (deploy)
```

A value that is no reference makes the rule unknown, and the message names the value with the
reason: one with an upper case letter in its repository, an empty tag, a digest of the wrong
length, more than 1024 bytes, any text the grammar has no place for, such as `${REGISTRY}/app`
or `{{ .Values.image.tag }}`, or a first component with a dot that is no host, such as
`a_b.c/app`, which the grammar keeps off Docker Hub and gives no registry. errata never compares it as text, and never reads the parts of such
a value as though they were written out: a reference that names a variable or a template's tag
is not literal where the extractor reads it (see [Values a file only computes](#values-a-file-only-computes)), so
the rule is unknown unless `skip_not_literal` leaves it out. `normalize` applies before a value is
read. `assert` reads references with the same code, through `image_ref()`.

### `assert`

`assert` states a relation that equality cannot: a derived number, an order, a set. This one says
that a backup alert's staleness threshold lies between one backup interval and two:

```yaml
checks:
  - id: staleness-threshold
    reason: >
      The alert fires when no backup finished within the threshold. Below one interval it fires
      between healthy runs; above two it stays quiet through a missed run.
    scope: repo
    extract:
      schedule:  {yaml: {file: deploy/backup-cronjob.yaml, path: spec.schedule}}
      threshold: {regex: {file: monitoring/backup-rules.yaml, pattern: 'for: (\S+)'}}
    assert: |
      duration(threshold[0]) >= cron_interval(schedule[0]) &&
      duration(threshold[0]) <= cron_interval(schedule[0]) * 2
```

Each extractor is a variable named after it, and every variable is a `list(string)`: `schedule[0]`
is the first value the extractor found. An extractor with `as: map` or `as: record` is a list of
maps instead (see [Mappings whole](#mappings-whole) and [Records](#records)). Every extractor's name is a CEL identifier,
under `agree` as under `assert`: letters, digits and `_`, not starting with a digit, and none of the
words CEL reserves, such as `in`, `null` and `true`. Any other name does not load, the empty one
included. `normalize` applies to the values before the
expression sees them. Numbers, durations and ports go through the functions below, so errata knows
the type of every part of the expression when it loads the file, except a value read from a map,
which CEL types `dyn`; a comparison of such a value with a bool, a number, null, bytes, a duration
or a timestamp does not load (see [Mappings whole](#mappings-whole)).

| Function | Gives |
|---|---|
| `int(s)`, `double(s)`, `uint(s)` | the number in `s`, by CEL's own conversions; an error names `s` |
| `duration(s)` | a duration from a Go duration (`90s`, `1h30m`, `1.5h`) or a Prometheus one (`2d`, `1w`, `1d12h`; a day is 24 hours, a year 365 days) |
| `cron_interval(s)` | the time between the runs of a five field cron schedule, as a duration |
| `calendar_interval(s)` | the time between the runs of a systemd calendar event, such as a timer's `OnCalendar=`, as a duration |
| `port_split(s)` | a Compose port such as `"127.0.0.1:8080:80/udp"` as a map with `ip`, `host`, `container` and `protocol`; the protocol is `tcp` when the string names none |
| `same_set(a, b)` | true when two lists hold the same members, in any order and with any repeats |
| `subset(a, b)` | true when every member of `a` is in `b` |
| `semver(s)` | the version `s`, which `<`, `<=`, `>`, `>=`, `==` and `!=` compare with another `semver()`, a missing number as 0, so `semver('20') == semver('20.0.0')`; `string()` writes it |
| `semver_satisfies(v, r)` | true when the version `v` satisfies the range `r`, as `compare: semver` decides (see [`compare`](#compare)) |
| `semver_satisfies(v, r, s)` | the same, reading `v` and `r` in the syntax `s`, one of `'npm'`, `'cargo'`, `'pep440'`, `'go'`, `'rubygems'`, `'deb'` and `'rpm'`, as `compare: semver` with that `syntax` does; any other `s` is an error |
| `image_ref(s)` | the container image reference `s` as a map with `registry`, `repository`, `name` (the registry and the repository joined by `/`), `tag` and `digest`, read as `compare: image` reads it: `image_ref('nginx')` is `docker.io`, `library/nginx`, `docker.io/library/nginx`, `latest` and `''`; the tag is `''` for a reference that writes a digest alone; a value that is no reference is an error; each call costs 1 and the bytes it reads |
| `by_file(x)` | the values of the extractor `x` grouped by the file each came from, as a map from file to list (see [A set of files](#a-set-of-files)) |
| `by_host(x)` | the values of the `live` entry `x` grouped by the host each was read on, as a map from host to list; only an entry with `hosts` has it (see [On each host of a list](#on-each-host-of-a-list)) |
| `renovate_match(s, p)` | true when Renovate matches the string `s` with the pattern `p`, as it reads one entry of `managerFilePatterns` or `matchPackageNames` (see [Renovate's patterns](#renovates-patterns)) |
| `s.split(sep)`, `s.split(sep, n)` | the parts of `s` between each `sep`, as a list; with `n`, at most `n` parts, the last holding the rest, and none for `n` of 0 |
| `list.join()`, `list.join(sep)` | the members of a list of strings, with `sep` between them |
| `s.replace(old, new)`, `s.replace(old, new, n)` | `s` with each `old` replaced by `new`; with `n`, the first `n` of them, and every one for a negative `n` |
| `s.charAt(i)` | the character of `s` at index `i`, counting from 0, and `''` at the end of `s` |
| `s.substring(i)`, `s.substring(i, j)` | the characters of `s` from index `i`, and with `j`, up to but not including index `j` |
| `s.indexOf(t)`, `s.indexOf(t, i)` | the index of the first `t` in `s`, from index `i` with `i`, and -1 when there is none |
| `s.lastIndexOf(t)`, `s.lastIndexOf(t, i)` | the index of the last `t` in `s`, at or before index `i` with `i`, and -1 when there is none |
| `s.trim()` | `s` without the white space at its start and end |
| `s.lowerAscii()`, `s.upperAscii()` | `s` with the letters A to Z in lower or upper case, and every other character as it is |
| `s.reverse()` | the characters of `s` in reverse order |
| `s.format(list)` | `s` with each clause replaced by the next member of `list`: `%s` a string, bytes, a number, a bool, null, a duration, a timestamp, a type, or a list or map of those, `%d`, `%f` and `%e` a number, with a precision such as `%.2f` of at most 100, `%x` and `%X` hexadecimal, `%o` octal, `%b` binary, and `%%` a `%` |
| `strings.quote(s)` | `s` as a CEL string literal in double quotes, with `\`, `"`, and `\a`, `\b`, `\f`, `\n`, `\r`, `\t` and `\v` escaped |
| `sha256(s)` | the lower-case hex SHA-256 of the bytes of `s`, as Helm's `sha256sum` writes it; it reads a string of any length, and costs 1, and a tenth for each byte |
| `regex.extract(s, re)` | what the first match of the RE2 regex `re` in `s` captures: its group, or the whole match when `re` has no group; no match, a group that took no part and an empty capture are errors |
| `regex.extractAll(s, re)` | what each match of `re` in `s` captures, as a list, each empty capture left out; a list that would be empty is an error |
| `path.join(a, b)` | `a` and `b` joined by `/` and cleaned, as Go's `path.Join`: `path.join('deploy/apps', '../base')` is `deploy/base` |
| `path.clean(p)` | `p` with `.` and `..` resolved and repeated slashes merged, as Go's `path.Clean` |
| `path.dir(p)` | all of `p` but its last element, cleaned, as Go's `path.Dir`: `path.dir('x.yaml')` is `.` |
| `path.base(p)` | the last element of `p`, as Go's `path.Base` |
| `glob_match(p, g)` | true when the glob `g` matches all of the path `p` once `path.clean` cleans it, case and all (see below) |
| `l.distinct()` | the members of the list `l` without repeats, each where it first occurs |
| `l.sort()` | the members of `l` in ascending order |
| `l.flatten()`, `l.flatten(n)` | `l` with each member that is a list replaced by its members, `n` levels down, 1 when `n` is not given |
| `l.slice(i, j)` | the members of `l` from index `i` up to but not including `j`; a negative index, `i` past `j` and `j` past the end are errors |

`same_set` and `subset` compare lists of strings, ints, uints, doubles or bools, so
`same_set(ports.map(p, int(p)), [80, 443])` works. A duration times a whole number is a duration.
The rest of CEL's standard library is there too: `size`, `in`, `contains`, `startsWith`,
`matches`, and the macros `all`, `exists`, `exists_one`, `map` and `filter`. `cel.bind(name,
value, expr)` names `value` in `expr`, so an intermediate value is written once. The timestamp
accessors that take a time zone, such as `getHours('Europe/Berlin')`, read `'UTC'`, fixed offsets
such as `'+01:00'`, and IANA zone names. errata carries its own copy of the IANA time zone
database (release 2026c in this version) and never reads the zone files, `ZONEINFO` or `TZ` of
the machine it runs on, so a check gives the same verdict on a laptop and in the release image,
which has no zone files. Zone rules change only when you upgrade errata. A name the database does not
hold, such as `'Local'`, makes the rule unknown.

A helper other than `sha256` and the capture functions reads a string of at most 1024 bytes; a
longer one makes the rule unknown, naming the limit. The longest real arguments are far shorter:
about 270 bytes for a cron schedule that lists every minute, every hour and every day by name.

`split`, `join`, `replace` and the functions below them are cel-go's strings extension, with its
cost model, so a list written one way in one file and another way in a second compares as one
list: `buckets[0].split(',') == loop[0].split(' ')` holds for `loki,mimir` and `loki mimir`. An
empty `sep` splits `s` into its characters, and an empty `old` inserts `new` before each character
and at the end. A character is a Unicode code point, so `é` written as `e` and a combining accent
is two characters, which `reverse` puts in the other order, and each byte that is not valid UTF-8
is one. An index counts characters, not bytes. `charAt` or `substring` past the end of `s` makes
the rule unknown. They read strings of any length, since CEL charges them by what they read and
build: a tenth for each character read, a tenth for each character of `s` times each of `t` that a
search compares, an empty `t` counting as one, and one for each character of a result. errata
charges `format` and `strings.quote` for their result too, and a search for an empty `t`, which
cel-go itself does not.

Each call that the cost limit would stop by itself once it returned makes the rule unknown before
it runs, naming the bound:

- `split`, `join`, `replace`, `format` and `strings.quote`: a result of more than 4000000 bytes, or
  a split into more than 1000000 parts. `v[0].replace('', v[0])` over a value of 3000 bytes would
  build 9006000 bytes, and is refused. `format` counts the most each clause could write: a number
  counts 512 bytes, and `%x` two for each byte of a string.
- `lowerAscii`, `upperAscii`, `reverse` and `substring`: a result of more than 1000000
  characters.
- `charAt`, `substring` and `trim`: a string of more than 10000000 characters.
- `indexOf` and `lastIndexOf`: a string whose characters, times those of `t`, are more than
  10000000. An empty `t` counts as one character.

A refused call costs what CEL charges for its arguments, so refusals in a comprehension use up the
cost limit as the calls would, and the message then names the first refusal:
`the evaluation exceeded the cost limit of 1000000; before it, charAt: the call would read ...`. A
smaller call can still exceed the cost limit, and the cost limit then stops the evaluation once the
call returns. The rule is unknown either way. Apart from `format`'s count, a call the limit would
let through is never refused.

`sha256`, the capture functions, the path functions, `glob_match` and the list functions
never read a missing value as a pass. The path functions and `glob_match` refuse an empty path,
which Go reads as `.`, the top of the tree, and `glob_match` an empty glob; a capture that finds
nothing is an error rather than `''` or `[]`. Each makes the rule unknown, naming the value.

A capture's `re` is a string literal. errata compiles it once, when it loads the file, and a
pattern read from a value or bound with `cel.bind`, one RE2 does not compile, and one with more
than one capture group do not load. A pattern is held to the bounds of a regex in
`renovate_match`: at most 256 bytes and 4096 instructions. The names are those of cel-go's regex
extension, whose `regex.extract` gives an optional; errata gives the string, or an error.

`glob_match` reads a glob as a `files:` glob is read (see [A set of files](#a-set-of-files)), a
segment between slashes at a time. `**` as a whole segment matches any number of segments, none
included, so `a/**/b` matches `a/b` and `a/x/y/b`, and `deploy/**` matches `deploy` and every
path below it. `*` matches any text within a segment, a leading dot included, and `?` one
character of it. `[abc]`, `[a-z]` and `[^a-z]` match one character that is, or is not, in the
class, and never a `/`. A backslash makes the next character literal. A glob with none of `*`,
`?` and `[` is the path it names, as a `files:` entry is, so a backslash in it is a character:
`a\b` matches the path `a\b`, not `ab`. A glob errata could read two ways is an error, so the rule is unknown rather than a match that differs from the `files:`
key's: `**` beside other text in a segment (`a**` is `a*` in `files:`), `[!a-z]` (the class of
`!` and `a-z` there; write `[^a-z]`), a bare `-` or `]` as a class's character (write `\-` or
`\]`), an escaped slash, and a glob `path.clean` changes, such as `a/` or `./a`. A brace is an
error too: Argo CD reads `{a,b}.yaml` as `a.yaml` or `b.yaml`, and `files:` as the text. Write one
`glob_match` for each alternative, joined with `||`. For a brace in a name, write the class `[{]`
or `[}]`: `[{]a,b[}].yaml` matches the file `{a,b}.yaml`. `\{` names a brace only in a glob that
holds `*`, `?` or `[`, since one without them is a path, and `x\{a,b\}.yaml` matches the file
`x\{a,b\}.yaml`. An unclosed class and a range that ends before it starts are errors. The path is
matched once `path.clean` cleans it, as `exists` reads a path and as `files:` matches only clean
paths: `./a.yaml`, `a.yaml/` and `x/../a.yaml` all match the glob `a.yaml`, so
`!glob_match(v, 'secrets/*')` does not pass `./secrets/x`. A path that cleans to `.` matches as
`.` does. One that cleans to a path leaving the repository, such as `../x`, makes the rule
unknown, since `files:` refuses such an entry and `exists` cannot decide it. A glob written as a literal is compiled once,
when errata loads the file, and one it cannot read does not load. `renovate_match` reads a glob as
Renovate does, with case ignored.

`distinct`, `sort`, `flatten` and `slice` are the functions of cel-go's lists extension of those
names. `distinct` and `sort` take a list whose members are all of one of the types int, uint,
double, bool, string, bytes, duration and timestamp, so `size(nodes.distinct()) == size(nodes)`
says every node is named once. A list of maps or lists, a list of two types, which only a map's
values can be, and a double NaN are errors. cel-go's `distinct` would read `1` and
`1.0` as one member.

Each of these functions costs what it reads, and a call that would cost more than the cost limit
stops the evaluation before it does the work:

- `sha256`: 1, and a tenth for each byte, so it hashes up to about 10000000 bytes.
- `regex.extract`: 1, and the bytes of `s`, and one more, times the instructions of the regex's
  program, over 16. `regex.extractAll` counts what each of its searches reads, since a search can
  read to the end of `s` before it settles on a short match, and costs that the same way, and one
  more for each string it returns.
- The path functions: 1 and the bytes they read. `glob_match`: 1 + (p+1)(g+1)/10 for a path of p
  bytes and a glob of g, and g more when the call compiles the glob: when the rule takes any
  `glob_match` glob from a value rather than writing it as a literal.
- `distinct`: 1, one for each member and a tenth for each byte of a string member. `sort`: 1 and
  one for each member, and for each of the about log2(n) rounds of its comparisons, one for each
  member and a tenth for each byte. `flatten`: 1 and one for each member it visits at every level,
  and it stops after the cost limit's worth. `slice`: 1 and one for each member it copies.

A list can be made large for little cost, such as `v + v` bound with `cel.bind` again and again,
which copies nothing. These functions price such a list by its size before they read it. The path
functions and `glob_match` read arguments of at most 1024 bytes, as the helpers above do.

`cron_interval` reads the minute, hour and day of week fields: numbers, `*`, ranges, lists, steps
such as `*/15` and `5/15`, day names, and Jenkins' `H` and `H/N`. `5/15` reads as Kubernetes reads it,
every 15 minutes from minute 5; busybox crond reads it as `5` alone, and cronie, Vixie cron 4.1
and Debian's cron refuse it, so the [`cron` plugin](#the-cron-plugin) refuses it in a crontab. A step past the field's range
selects only its first value, as cronie and Kubernetes read it, so `*/90 * * * *` runs once an
hour. Day of month and month must be
`*`, because months differ in length. `@hourly`, `@daily`, `@midnight` and `@weekly` are read as
cron writes them. A schedule whose runs are not evenly spaced, such as `30 5 * * 1-5`, has no
interval, and the rule is unknown.

`calendar_interval` reads a calendar event as systemd 257 does (systemd.time(7)): weekdays such
as `Mon..Fri` or `Sat,Sun`, a date, a time of hours, minutes and seconds, each written as a
value, `*`, a range `a..b`, a repeat `a/n` or `a..b/n`, or a list of these, and a time zone at the
end, `UTC` or an IANA name such as `Europe/Berlin`. Seconds take a fraction, as in `*:*:0/0.5`.
`minutely`, `hourly`, `daily` and `weekly` are read as systemd writes them. The year, the month
and the day of the month must be `*`, since months differ in length, so `monthly`, `quarterly`,
`yearly` and `*-*-01` have no interval. The runs are evenly spaced when the finest field that
holds more than one value spaces its values evenly and every coarser field is `*`:
`*:0/15` runs every 15 minutes, `00/6:15` every 6 hours, `Mon 03:00` every week. `Mon..Fri
09:00`, which skips the weekend, has no interval, and neither has `*:0/25`, whose last run of an
hour is 10 minutes before the next hour's first. A field whose components take more than 60000
steps in all, such as a second split finer than a thousandth, is not read; a value two
components both take counts twice. A call costs a unit for each byte of the event and each step,
toward the cost limit. The interval is that of a clock without daylight
saving changes, so the zone does not change it. An event systemd refuses, and `@` with a time in
seconds, which is one moment, make the rule unknown. The names of the machine's own zone, which
systemd also reads, are read only where the IANA database holds them, as it holds `CET`.

When the expression is false, the message shows it with every value each extractor found, by the
index the expression reads it at, unless the expression is an `all` over an extractor (below):

```text
FALSE staleness-threshold (repo)
  why:  The alert fires when no backup finished within the threshold. Below one interval it fires between healthy runs; above two it stays quiet through a missed run.
  said: assert: the expression is false
          expression: duration(threshold[0]) >= cron_interval(schedule[0]) &&
                      duration(threshold[0]) <= cron_interval(schedule[0]) * 2
          schedule[0] = "17 */6 * * *" at deploy/backup-cronjob.yaml:9
          threshold[0] = "13h" at monitoring/backup-rules.yaml:14
```

An expression whose value is an `all` over an extractor, as `x.all(v, ...)`,
`by_file(x).all(f, ...)` or `by_host(x).all(h, ...)`, perhaps inside `cel.bind`, is false because of
the members its predicate is false for. Its message shows only their values: each value of `x` the
predicate is false for, or, over `by_file(x)`, every value of every extractor in each file it is
false for, and over `by_host(x)`, every value read on each host it is false for. A line then
counts the values left out, and `errata check --all-values` prints every value after them. A SARIF
result points at the first value the message shows and links every other value (see [SARIF](#sarif)). A member
whose predicate fails, such as `int()` of a word, makes the rule unknown, whose message shows
every value as before. The verdict is the same with the flag and without it.

```text
FALSE no-address-outside-reserved-space (repo)
  why:  A fixture address outside the reserved names reads as a real mailbox.
  said: assert: the expression is false
          expression: addresses.all(a, a.endsWith('@example.org'))
          the all is false for 1 of the 202 values of addresses:
          addresses[161] = "kim.jones@gmail.com" at backend/tests/test_users.py:40
          201 more values not shown: errata check --all-values prints every value
```

errata type checks the expression when it loads the file. A name that is not one of the rule's
extractors, a type error such as comparing a list with a string, a result that is not a bool and a
syntax error each stop the load with exit code 2, naming the check and pointing at the column.
Here the first line of the assert above reads `treshold`:

```console
$ errata check -c errata.yaml
errata: load errata.yaml: checks[0]: check "staleness-threshold": assert: undeclared reference to 'treshold' (did you mean 'threshold'?), at line 1 column 10 of the expression:
    duration(treshold[0]) >= cron_interval(schedule[0]) &&
             ^
```

The error names the config as `-c` gave it. A plain `errata check` names it by its absolute path.

So does an extractor that the expression never uses, since the rule would then hold or fail
without testing the place it was added for.

`assert` fails closed, as `agree` does. An extractor that cannot read its source, that finds no
value while `allow_empty` does not list it, or that returns a not literal value while
`skip_not_literal` does not list it, makes the rule unknown before the expression runs. An
extractor that `allow_empty` lists and that finds nothing is an empty list.

Any error while the expression runs makes the rule unknown, with the error and the values: an
index past the end of a list, `int("${PORT}")`, a duration that does not parse. That holds even
where CEL alone would let `&&`, `||`, `exists` or `all` decide around the error, so
`ports.exists(p, int(p) == 443)` over `["${HTTPS_PORT}", "443"]` is unknown, not true.

`exists`, `all` and `exists_one` run their predicate on every member, so the verdict does not
depend on the order of the values: the same expression over `["443", "${HTTPS_PORT}"]` is unknown
too. `&&` and `||` run left to right and stop when the left side decides, and a side that does not
run is not an error. Write the case the expression should skip as a guard on the left:
`ports.exists(p, p.matches('^[0-9]+$') && int(p) == 443)`,
`ports.filter(p, p.matches('^[0-9]+$')).exists(p, int(p) == 443)`, or
`size(v) > 0 && int(v[0]) > 0`. All three are true over either order.

An expression may be 4096 characters long and nest 32 levels deep, where each term of a `+`
chain, each `?:` and each `.call` is a level; a longer or deeper one does not load, with the limit
named. One evaluation may spend a CEL cost of 1,000,000, the budget Kubernetes gives one CRD
validation rule, and may run for 5 seconds; an expression that exceeds either is unknown, with the
limit named. The cost is CEL's own, plus 1 for each side of an `&&` or `||` that runs: errata
reads its error log there. `v.all(x, x != '')` over 1000 values costs 4002 in both, and
`v.all(x, x != '' && x != 'a' && x != 'b' && x != 'c')` costs 16002 where plain CEL charges
10002. An `exists` that plain CEL would stop at its first match costs every member here.

The time a comprehension takes grows with the square of its members, because CEL's cost
tracking scans a stack once per member. `v.all(x, x != '')` takes about 5 ms over 1000 values,
1 s over 16000 and 4 s over 32000; over 64000 it reaches the 5 second limit and the rule is
unknown, well before the cost limit. The limit is checked after every step of a comprehension,
so an evaluation stops within one step of it. With these limits neither loading nor checking an
expression in a repository's configuration can stall CI.

#### Renovate's patterns

`renovate_match(s, p)` answers what Renovate's `matchRegexOrGlob` answers, the function behind
`managerFilePatterns`, `matchPackageNames` and the other keys Renovate's documentation calls string
pattern matching. `*` matches every string. An entry that starts with `/` or `!/` and ends with `/`
or `/i` is a regex, searched anywhere in `s`, with the `i` flag after `/i` and the answer inverted
after `!`. Any other entry is a minimatch glob, with dotfiles matched and case ignored. So an
entry that lost its slashes is a glob that matches next to nothing, in errata as in Renovate. This
rule holds every Argo CD Application file to Renovate's argocd manager:

```yaml
extract:
  patterns: {json: {file: renovate.json, path: 'argocd.managerFilePatterns[*]'}}
  apps: {regex: {files: ['infra/argocd/applications/*.yaml'], pattern: '\A([\s\S])'}}
allow_empty: [patterns]
assert: size(patterns) > 0 && by_file(apps).all(f, patterns.exists(p, renovate_match(f, p)))
```

errata reads a regex with Go's RE2, as Renovate reads it with the `re2` module, and a regex RE2
does not compile, such as a lookahead, makes the rule unknown. It reads a glob with a port of the
minimatch Renovate pins, so braces, extglobs such as `+(a|b)`, a leading `!` that negates or `#`
that comments, POSIX classes such as `[[:alpha:]]` and every other glob mean what they mean to
Renovate. A glob on which minimatch throws makes the rule unknown, since Renovate throws on it
too. So does a glob past the port's bounds: braces that expand past 64 globs, a segment whose
negations build a tree past 4096 nodes (about 10 of `!(a)`), more than 32768 characters of regex
source, and a match that takes more than 131072 steps.
[ADR 0014](adr/0014-renovate-match-reads-a-pattern-as-renovate-does.md) has the details and
the cases checked against Renovate's own code.

## Extractors

An extractor reads one file of the repository and returns a list of values, each with the file and
the line where it starts, or the file alone for `exists` and `size`; `yaml`, `json`, `jsonc`,
`json5`, `toml` and `regex` read every file `files:` names instead of one (see [A set of files](#a-set-of-files)),
`tool_version` reads every file that pins one tool, `package_version` each manifest of the package,
`dependency` one package in every manifest and lockfile a rule lists, `env` one variable in every file a rule lists, `image` every container image in every file a rule lists, `etc` a configuration file and the files it includes, or the drop-ins `files:` names, `ini` in the `fail2ban` dialect a jail's files in fail2ban's order (see [fail2ban](#fail2ban)), and `marker` the markers that name its rule in every
file git tracks (see [`marker`](#marker)); `exists` and `size` look at one file, or `exists` at
each path another extractor's values name, and read none of it. A rule names its extractors under `extract:` and sets exactly one key in each, the
extractor's kind:

```yaml
extract:
  replicas:
    yaml: {file: deploy/web.yaml, path: spec.replicas, kind: Deployment, name: web}
  engine:
    json: {file: package.json, path: engines.node}
  ts_target:
    jsonc: {file: tsconfig.json, path: compilerOptions.target}
  cpu_limit:
    toml: {file: runner/config.toml, path: "runners[0].kubernetes.cpu_limit"}
  base_image:
    regex: {file: Dockerfile, pattern: '^FROM (\S+)'}
  ci_node:
    text: {file: README.md, pattern: 'CI runs on node (\w+)'}
  listen_port:
    comment: {file: internal/server/server.go, pattern: 'listens on port (\d+)'}
  default_port:
    code: {file: internal/server/server.go, const: DefaultPort}
  go_needed:
    markdown: {file: README.md, target: section, section: Install > Requirements, pattern: 'Go (\S+)'}
  docs_port:
    html: {file: docs/index.html, target: table, column: Port, key: Host, row: web}
  tagged:
    marker: {}
  guava:
    xml:
      file: pom.xml
      path: //m:dependency[m:artifactId='guava']/m:version
      namespaces: {m: http://maven.apache.org/POM/4.0.0}
  version:
    ini: {file: setup.cfg, section: metadata, key: version}
  lib_url:
    ini: {file: .gitmodules, section: submodule, subsection: vendor/lib, key: url}
  port:
    properties: {file: src/main/resources/application.properties, key: server.port}
  node:
    tool_version: {tool: node}
  release:
    package_version: {}
  zod:
    dependency: {name: zod, files: [package.json, package-lock.json]}
  api_port:
    envfile: {file: .env, name: API_PORT}
  deploy_tag:
    gitlab-ci: {file: .gitlab-ci.yml, job: deploy, variable: TAG}
  start_port:
    shell: {file: deploy.sh, name: API_PORT}
  test_node:
    github-actions: {file: .github/workflows/ci.yml, job: test, step: setup, key: with.node-version}
  image_tag:
    jenkins: {file: Jenkinsfile, variable: IMAGE_TAG, stage: deploy}
  web_image:
    compose: {file: compose.yaml, service: web, key: image}
  every_port:
    env: {name: API_PORT, files: [.env, deploy.sh, .gitlab-ci.yml, .github/workflows/*.yml, Jenkinsfile]}
  old_config:
    exists: {file: legacy/old.conf}
  notes_bytes:
    size: {file: docs/NOTES.md}
```

| Key | Fields | Returns |
|---|---|---|
| [`yaml`](#yaml) | `file` or `files`, `path`, `kind` or `name` for a file of several documents, `embedded` to read a document in a string, and `as: map`, or `as: record` with `fields` | every scalar the path selects, with `as: map` each mapping whole (see [Mappings whole](#mappings-whole)), or with `as: record` a record of the fields for each node (see [Records](#records)) |
| [`json`](#json) | `file` or `files`, `path`, `embedded`, and `as: map`, or `as: record` with `fields` | every scalar the path selects, each mapping whole, or a record for each node |
| [`jsonc`](#jsonc-and-json5) | the fields of `json` | what `json` returns, from a JSONC file: JSON with comments and trailing commas |
| [`json5`](#jsonc-and-json5) | the fields of `json` | what `json` returns, from a JSON5 file |
| [`toml`](#toml) | `file` or `files`, `path`, `embedded`, and `as: map`, or `as: record` with `fields` | every scalar the path selects, each mapping whole, or a record for each node |
| [`regex`](#regex) | `file` or `files`, `pattern`, `as: record`, `values_as` for a pattern that references another extractor's values, `context` to keep a match by the lines around it, and `skip: [comments]` to search the code with its comments blanked | capture group 1 of every match (see [Values of another extractor](#values-of-another-extractor) and [The context of a match](#the-context-of-a-match)), or with `as: record` a record of the named groups of each match |
| [`text`](#text) | `file`, `pattern`, and `code` to read code blocks too | capture group 1 of every match in the prose of a Markdown file |
| [`comment`](#comment) | `file`, `pattern`, and `language` where the file's name chooses none | capture group 1 of every match in the comments of a source file (see [`comment`](#comment)) |
| [`literal`](#literal) | `file`, `path`, and `language` where the file's name chooses none | every scalar the path selects in the literal data of a file written in a programming language, any of them marked not literal (see [`literal`](#literal)) |
| [`code`](#code) | `file`, `name` or `const`, and `language` where the file's name chooses none | the value one name a source file declares has: a Go `const` or `var`, or another language's module level name or class member, marked not literal when the program computes it (see [`code`](#code)) |
| [`markdown`](#markdown) | `file`, `target` (`comment`, `section`, `code` or `table`), `section` for a heading path, `pattern`, `language` for code, and `column`, `key` and `row` for a table | each comment, section, fenced code block or table cell of a Markdown file, whole or capture group 1 of every match in it (see [`markdown`](#markdown)) |
| [`asciidoc`](#asciidoc) | the `markdown` extractor's fields | each comment, section, listing, literal or source block, or table cell of an AsciiDoc file, whole or capture group 1 of every match in it (see [`asciidoc`](#asciidoc)) |
| [`rst`](#rst) | the fields of `markdown` | each comment, section, literal or code block or table cell of a reStructuredText file, whole or capture group 1 of every match in it (see [`rst`](#rst)) |
| [`html`](#html) | `file`, `target` (`comment`, `section`, `code` or `table`), `section` for a heading path, `pattern`, `language` for code, and `column`, `key` and `row` for a table | each comment, section, pre block or table cell of an HTML file, whole or capture group 1 of every match in it (see [`html`](#html)) |
| [`marker`](#marker) | nothing, or `files` to narrow the walk | the value of every marker that names the rule, in the files git tracks (see [`marker`](#marker)) |
| [`xml`](#xml) | `file`, `path`, and `namespaces` for a file with namespaces | every node the path selects: an element's text, an attribute's value or a text node |
| [`ini`](#ini) | `file`, `key`, `section`, and `dialect`, `subsection` (git), `host` (ansible) or `files` (fail2ban) | every value of the key in the section, or the hosts or child groups of an ansible group, or in fail2ban the one value fail2ban resolves |
| [`properties`](#properties) | `file`, `key`, and `encoding` for a key or value that is not ASCII | every value of the key |
| [`tool_version`](#tool_version) | `tool`, and `files` to name the files | every version of the tool in the files that pin it (see [`tool_version`](#tool_version)) |
| [`package_version`](#package_version) | `files` to name the files, `tag` to read the git tags on HEAD too, or nothing | the version the package gives itself in each manifest (see [`package_version`](#package_version)) |
| [`dependency`](#dependency) | `name` or `module: true`, `files`, and `only` to keep ranges or resolved versions | every range a manifest gives the package and every version a lockfile resolved for it, each naming its reader, or each go.mod's module path (see [`dependency`](#dependency)) |
| [`envfile`](#envfile) | `file`, and `name` for one key | every value of the key in a dotenv file, or of every key (see [`envfile`](#envfile)) |
| [`gitlab-ci`](#gitlab-ci) | `file`, `job`, and `variable` or `key` | the value the job sees of a CI/CD variable or a job keyword (see [`gitlab-ci`](#gitlab-ci)) |
| [`shell`](#shell) | `file`, `name`, and `language` to name the dialect | every value the script assigns the variable, and every default an expansion gives it (see [`shell`](#shell)) |
| [`github-actions`](#github-actions) | `file`, `job`, `step` for a step by its id or name, and `variable` or `key` | the value the step, or the job, sees of an environment variable or a key such as `runs-on` or `with.node-version`, one for each job of a matrix (see [`github-actions`](#github-actions)) |
| [`jenkins`](#jenkins) | `file`, `variable`, and `stage` | the value a stage of a declarative Jenkinsfile sees of an environment variable (see [`jenkins`](#jenkins)) |
| [`audit`](#audit) | `file` or `files`, `rules` or `option`, and `as: record` | each watched path, a record of each watch or syscall rule, or the value of one setting, as auditctl loads audit rules files and augenrules merges a rules.d (see [`audit`](#audit)) |
| [`dockerfile`](#dockerfile) | `file`, `instruction`, `key` for one key, and `stage` | the values one instruction of a Dockerfile sets: each stage's image, each port, or each value of a label, an environment variable or a build argument (see [`dockerfile`](#dockerfile)) |
| [`kustomize`](#kustomize) | `file`, `read`, and `name`, `field` or `key` as `read` needs | the value `kustomize build` gives one field, worked out from a kustomization file and the kustomization files of its local resources and components: an image's `newName`, `newTag` or `digest`, the namespace, the name prefix, a ConfigMap generator's key, or a Helm chart's version (see [`kustomize`](#kustomize)) |
| [`gitops`](#gitops) | `file` or `files`, `object` with its `kind`, and `field` | one field of the Argo CD and Flux resources the object selector matches: a source, a revision, a chart or its version, a path, a destination or namespace, sync options, an interval, or an Application's values files as paths from the root (see [`gitops`](#gitops)) |
| [`systemd`](#systemd) | `file`, `section` and `key`, and `variable` for one variable of `Environment=`; `variable` alone for an environment file | every value of the key in a systemd unit or a Podman Quadlet file with its drop-ins applied, or every value the unit's `Environment=` or an environment file gives the variable (see [`systemd`](#systemd)) |
| [`rsyslog`](#rsyslog) | `file` or `files`, one of `action`, `input` and `module`, and `param` or `as: record` | each action, input or module load of one module in an rsyslog config and the files it includes, as rsyslogd loads them: the values of one parameter, or a record of each, an action's with its conditions as written (see [`rsyslog`](#rsyslog)) |
| [`k8s-env`](#k8s-env) | `file`, `variable`, and `container` for the containers of one name | the value each container of the manifest's Kubernetes workloads sees of an environment variable from its `env:` and `envFrom:`, each naming the object and the container (see [`k8s-env`](#k8s-env)) |
| [`compose`](#compose) | `file`, `service`, `key`, `overrides` for the files merged over it, and `profiles` | every value below the key in the service's effective configuration, each at the file and line that set it (see [`compose`](#compose)) |
| [`helm`](#helm) | `file`, the chart's `Chart.yaml`, `path`, and `from` and `values` | every scalar the path selects in the chart's values, its `values.yaml` with the values files merged over it in Helm's order, or in its `Chart.yaml` or `Chart.lock`, each at the file that sets it (see [`helm`](#helm)) |
| [`env`](#env) | `name`, `files`, and `readers` to give a file its reader | every value of one variable in the files, each read by the reader its name chooses, and each naming its reader and its job, step or stage (see [`env`](#env)) |
| [`image`](#image) | `files`, and `readers` to give a file its reader | every container image reference the files name, each read by every reader its name chooses, and each naming its reader and the stage, container or values key it holds for (see [`image`](#image)) |
| [`exists`](#exists-and-size) | `file`, or `paths` with `relative_to` and `type` | `true` when a regular file is there, and `false` when none is, not an unknown; with `paths`, one such value for each path another extractor's values name, at the line that names it (see [`exists` and `size`](#exists-and-size)) |
| [`size`](#exists-and-size) | `file` | the size of the regular file in bytes, in decimal (see [`exists` and `size`](#exists-and-size)) |

Each key but `exists` and `size`, which read no byte, also takes `max_bytes`, the largest file it
reads; for `files:`, `tool_version`, `package_version`, `dependency`, `env` and `image`, the files it reads in all, and
for `gitlab-ci` the file and the files it includes in all
(see [Limits](#limits)).

`file`, and each of `files`, is relative to the repository root. An absolute path, or one whose `..`
leaves the root, does not load. A `..` in `file` is resolved by name, before any symlink:
`link/../f.yaml` reads the repository's `f.yaml`, wherever `link` points. errata then follows the
symlinks on the way to the file as the operating system does, so a `..` in a link's target goes up
from where the link points. A link that ends inside the repository is read, whether it is relative
or absolute, and so is one whose route goes up through the repository's parent directories and back.
A link that ends outside is refused when the file is read, which makes the rule unknown. So is a
link whose route passes through any other directory outside the repository, even when it ends
inside, and an absolute link written through a symlink, such as one to `/tmp/...` on a machine where
`/tmp` is a link. The message says only that a symlink leads outside the repository: not where it
points, nor whether that exists. errata looks at nothing outside the repository to decide. These
rules hold for each file a glob in `files:` matches too. A file
that is not a regular file, such as a FIFO or a device, which git never checks out, is refused
before a byte of it is read, so a FIFO with no writer makes the rule unknown rather than hang the
run. A device is refused before it is even opened, since opening one can act on it: `/dev/watchdog`
arms, and a serial port raises DTR. A location, and every message, names the file as `file` wrote
it.

### A set of files

`yaml`, `json`, `jsonc`, `json5`, `toml` and `regex` take `files:` in place of `file:`, a list of files and globs, and
read each file as `file:` would, so one rule holds every file of a kind to a claim, the file added
tomorrow included. Setting both does not load. This rule says that every Argo CD Application that
ignores a Secret's data syncs with `RespectIgnoreDifferences=true`, without which a sync rewrites
the data the ignore was meant to keep:

```yaml
checks:
  - id: ignored-secret-data-is-respected-on-sync
    reason: A sync applies the whole manifest unless RespectIgnoreDifferences is set.
    scope: repo
    extract:
      apps:
        yaml: {files: [infra/argocd/applications/*.yaml], kind: Application, path: metadata.name}
      ignores:
        yaml:
          files: [infra/argocd/applications/*.yaml]
          kind: Application
          path: "spec.ignoreDifferences[?@.kind == 'Secret' && @.jsonPointers[?@ == '/data']].kind"
      options:
        yaml: {files: [infra/argocd/applications/*.yaml], kind: Application, path: "spec.syncPolicy.syncOptions[*]"}
    allow_empty: [ignores, options]
    assert: |
      size(apps) > 0 &&
      by_file(ignores).all(f, f in by_file(options) && 'RespectIgnoreDifferences=true' in by_file(options)[f])
```

An entry with `*`, `?` or `[` is a glob, and any other entry names one file, which must exist. A
glob is matched a path segment at a time, as Go's `path.Match` matches one: `*` and `?` never cross
a `/`, and `[a-z]` is a class. A segment that is exactly `**` matches zero or more whole segments:
`infra/**/*.yaml` matches `infra/a.yaml` and `infra/a/b/c.yaml`, `**/Chart.yaml` matches a
`Chart.yaml` at any depth, the root's included, and `docs/**` matches every file below `docs`. A
`**` inside a segment, as in `a**`, is a `*`. `env`'s `files:` matches the same way.

A glob matches the files git tracks, read from `.git/index` without running git, so it reads what a
clone holds: never an untracked or ignored file or a submodule. It needs a git repository to hold
the repository root, which may be a directory below its top
([A root below the top](#a-root-below-the-top)); the cases that make such a rule unknown are those of
[`env`](#env). In a sparse checkout, a glob that would
match a file the checkout leaves out (git marks it skip-worktree, and the working tree lacks it),
or may match a path below a directory a sparse index lists as one entry, makes the rule unknown,
and the message names the sparse checkout. A skip-worktree file the working tree holds, as after
`git update-index --skip-worktree` in a full checkout, is read as any other. A file `files:` or
`file:` names outright that the checkout leaves out is unknown too, never missing, whether the
name reaches it directly or through a tracked symlink, and whether the root is the top of the
repository or a directory below it, so `exists` on it is unknown and not `false`. A glob that meets neither reads
as in a full checkout. The values come
in a fixed order: the entries in the order `files:` lists them, a glob's files in the order of
git's index, which sorts paths byte by byte, and each file's values in the order its reader finds
them. A file two entries name is read once, at its first place, and so is a file two names resolve
to, such as a tracked symlink and its target, so a rule that each value occurs once does not count
one file twice.

Each file is read and parsed alone, and the location of each value names its own file, so every
message names the file and line of each value. A file that its reader refuses makes the whole rule
unknown, naming it: one that does not parse, a symlink that leads outside the repository, a file
git tracks that the working tree lacks. A glob over `**/*.yaml` that meets a Helm template, which is
not YAML, is unknown, so narrow the glob or read such files with `regex`. One refusal of `yaml`
does not apply in a set: a `kind` or `name` that selects no document of a file makes that file add
no value, since a glob over every manifest finds the kind in some of them. A file of several
documents still needs `kind` or `name`.

A glob that matches no file adds no value. An extractor that finds no value makes its rule unknown
unless `allow_empty` lists it, so a mistyped glob fails the run, and a rule about every file of a
kind that may have none lists the extractor in `allow_empty`. The rule above lists `ignores` and
`options`, since a repository may have neither, and holds `apps`, which it does not list, to at
least one file.

`max_bytes` is the most bytes the files of the set hold in all, 32 MiB by default and at most 64
MiB, each file read to what the files before it left. The values of every file together hold to
one extractor's limits: 100000 values and `max_bytes` bytes. The files also spend one budget on
what YAML aliases and merge keys add, one on a path's filter work, and one regex time limit, each
file starting at what the files before it spent. A file's node limit is scaled from the bytes the
files before it left, and its refusal names them. `files` lists at most 64 entries, one extractor reads at most 10000 files,
and the globs are matched against at most 256 MiB of path (see [Limits](#limits)).

In `assert`, `by_file(x)` is the values of the extractor `x` grouped by file: a map from each file
that gave `x` a value to its values, in the order `x` found them. A file that gave none is no key,
so `f in by_file(x)` asks whether a file gave `x` a value, and `by_file(x).all(f, ...)` runs over
the files that did, in the order of each file's first value, the same on every run. `by_file`
takes the name of one of the rule's extractors, and an expression that
passes it anything else does not load. `x` itself is still the list of every value, in the order
above.

### A root below the top

`--root` may name a directory below the top of a git repository, such as one subproject of a
monorepo, or errata's own `examples/`:

```sh
errata check --root examples --config examples/errata.example.yaml
```

errata then reads the index of the repository above the root and keeps only its entries below the
root, so a glob, the [marker](#marker) walk and a [witness](#witness) read what a clone holds
there, as at the top
([ADR 0018](adr/0018-a-root-below-the-top-reads-the-index-of-the-repository-above.md)):

- The repository is the one git would find: the nearest `.git` in the root or a directory above it,
  at most 64 up, passing over a `.git` directory git would not take for one and stopping where the
  file system changes, on Linux and macOS. A nested repository or a checked out submodule holds the
  roots inside it. A worktree's `.git` file is followed as at the top. errata reads no `GIT_DIR`,
  and applies neither git's owner test (`safe.directory`) nor `GIT_CEILING_DIRECTORIES`.
- Every path is relative to the root, as `file:` and `files:` write it, in messages and reports
  too, so output for a root at the top is unchanged. A directory a sparse checkout leaves out
  at the root or above it is named from the repository's top, and the message says so.
- Nothing above the root is read or matched. `**` matches only below it, an entry such as
  `../*.yaml` does not load, and a tracked symlink below the root that leads above it is refused
  as one that leads outside the repository (errata calls the tree at `--root` the repository
  throughout, so a link out of the root reads so even when it stays in the git repository). The
  marker walk passes over such a link.
- Witnesses are the fixtures in `.errata/witness/` below the root. A root inside a fixture, or
  inside `.errata/witness`, is refused for every read, a `file:` and `exists` as well as a glob:
  its files are a planted break. A root that is a directory `.errata` is refused the same way.
- A sparse checkout below the root makes a glob unknown as at the top, and a root inside a
  directory a sparse index lists as one entry is refused for every glob.
- A root git tracks no file below is refused for a glob, as a clone holds no such directory, and
  so is one below which git's index lists a path spelt in another case, such as `Examples/x` for
  `examples`, which macOS and Windows open as one directory.
- A root no repository holds makes every glob, marker walk and witness unknown.
- The index is read whole and then cut, so its bounds ([Limits](#limits), git index) count the
  whole repository's index: in a monorepo whose index is over 64 MiB or 1000000 entries, a root of
  ten files is refused too. The bound on the paths a glob is matched against counts only those
  below the root.

### Paths

`yaml`, `json`, `jsonc`, `json5`, `toml` and `literal` share one path grammar: part of
[RFC 9535](https://www.rfc-editor.org/rfc/rfc9535) JSONPath, with two extensions: the leading `$` is
optional, and a key after a dot may hold `-`.

| Form | Selects | Example |
|---|---|---|
| `$` | the whole document; optional at the start | `$.spec.replicas` is `spec.replicas` |
| `.key` | the member `key` of a mapping | `spec.template.spec.nodeName`, `agent.node-label` |
| `['key']` or `["key"]` | a member whose key holds a dot, a space or another character `.key` cannot | `metadata.labels['app.kubernetes.io/name']` |
| `[n]` | element `n` of a sequence, counted from 0; a negative `n` counts from the end | `spec.containers[0].image`, `args[-1]` |
| `[*]` | every element of a sequence, or every member of a mapping, in file order | `spec.containers[*].image` |
| `[?@.key == 'value']` | every element of a sequence, or every member of a mapping, in file order, whose `key` equals the literal (see Filters) | `spec.containers[?@.name == 'api'].image` |
| `[?@.key]`, `[?!@.key]` | every element or member that has `key`, or that lacks it (see Filters) | `packageRules[?@.allowedVersions].allowedVersions` |
| `[?@.list[?@ == 'value']]` | every element or member whose `list` holds the literal: a filter inside a filter (see Filters) | `packageRules[?@.matchDatasources[?@ == 'docker']]` |

A key after a dot starts with a letter, `_` or a non-ASCII character, and goes on with those, digits
and `-`. The `-` is an extension: RFC 9535 does not allow it, and without it a key such as
`node-label` would need brackets. A key that starts with a digit does not load, since
`spec.containers.0.image` reads as an index and would select nothing; the message says to write
`[0]` for an index or `['0']` for a key. A quoted key takes RFC 9535's escapes: `\b`, `\f`, `\n`,
`\r`, `\t`, `\/`, `\\`, `\uXXXX` (with a surrogate pair above U+FFFF) and the quote that opened it,
`\'` in single quotes and `\"` in double quotes. A path holds no control character, not even
between quotes, and is valid UTF-8. Recursive descent (`..`) and slices are not supported.
A path that does not parse does not load, and the message names the column: `path "spec..x":
column 6: recursive descent (..) is not supported`.

A key that is absent, an index past the end, a key on a sequence and an index on a mapping all
select nothing. Selecting nothing gives zero values: the rule is unknown unless `allow_empty` lists
the extractor.

A path that selects a mapping or a sequence is an error and the rule is unknown, since neither has a
value to compare. Add `[*]` to take its members.

### Filters

A filter selects by a child's value, so a rule names a container by its name, wherever it sits in
the list:

```yaml
extract:
  api_image:
    yaml: {file: deploy/api.yaml, path: "spec.template.spec.containers[?@.name == 'api'].image"}
  prod_api:
    yaml: {file: deploy/api.yaml, path: "spec.template.spec.containers[?@.name == 'api' && @.env == 'prod'].image"}
```

It is RFC 9535's filter selector without `||`, parentheses, functions and every comparison but
`==`. Inside `[?...]` stand one or more terms joined by `&&`, and every one must hold. A term is a
comparison or a test that a path exists.

A comparison is a path from `@`, the element or member being tested, then `==`, then a literal;
the literal may come first. The path after `@` takes `.key`, `['key']` and `[n]` steps, or none,
so `ports[?@ == 80]` tests the element itself.
A literal is a string in single or double quotes with the same escapes as a quoted key, a number
as JSON writes it (`8080`, `-1.5`, `1e3`), `true`, `false` or `null`. Spaces are optional around
the parts of a filter, inside the brackets and before each step after `@`
(`[ ?@ .name == 'api' ]`), where RFC 9535 allows blank space. Between the segments of the path
itself there are none.

A comparison compares the value by the type the file gives it, as RFC 9535 does on JSON:

| File says | Equals | Does not equal |
|---|---|---|
| YAML or TOML `8080`, `8_080`, `0x1F90`, `8080.0`, `8.08e3`; JSON `8080`, `8.08e3` | `8080` | `'8080'` |
| YAML `"8080"` or `!!str 8080`, TOML or JSON `"8080"` | `'8080'` | `8080` |
| YAML `true`, `True`, `TRUE`; TOML or JSON `true` | `true` | `'true'` |
| YAML `null`, `Null`, `NULL`, `~` or nothing; JSON `null` | `null` | `'null'` |
| YAML `2026-10-17`, TOML `1979-05-27T07:32:00Z` | the string the file wrote, `'2026-10-17'` | another spelling of the same day |

A number equals a number of the same value, exactly and whatever its exponent:
`12345678901234567890123` does not equal `12345678901234567890124`, though a double holds
neither, and `0e1000000000000000` equals `0`. YAML reads an integer as yaml.v3 does, so `017` is
octal 15. An infinity or a NaN equals no literal. A YAML number too large for a double, such as
`1e400`, is a string to yaml.v3, so it equals `'1e400'` and not `1e400`, while JSON's `1e400` is
a number. YAML 1.1's `yes`, `no`, `on` and `off` are strings to yaml.v3, so
`[?@.privileged == true]` does not select `privileged: yes`, which Kubernetes reads as true. A
YAML timestamp compares as the string the file wrote, and so do TOML's dates and times. TOML has
no null. A `!!binary`, which every loader decodes, and a scalar with a tag errata does not know,
such as `!Ref api`, are not literal ([`yaml`](#yaml)), so a filter that compares one makes the rule
unknown, and so does a filter that tests for a key in a mapping errata cannot vouch for, such as
one under such a tag.

A path after `@` that selects nothing equals no literal, `null` included: `[?@.env == null]`
selects the elements where `env` is null, not those without it. A path that selects a mapping or
a sequence equals no literal either. A filter on a scalar selects nothing. A step that selects
nothing in a value the file only computes refuses instead, as `[*]` over a list a Ruby file appends
to does: the program may give it what the file does not write.

A path from `@` with no `==` is a test that it exists, RFC 9535's existence test: it holds when
the path selects at least one node from the member, whatever that node holds, `null` and an empty
list included. After `!` it holds when the path selects nothing. Its path takes `[*]` and filters
as well as keys and indices, so a filter can stand inside another:

```yaml
extract:
  # the cap of the one rule that names alpine/k8s and sets allowedVersions
  ceiling:
    json: {file: renovate.json, path: "packageRules[?@.matchPackageNames[?@ == 'alpine/k8s'] && @.allowedVersions].allowedVersions"}
  # the rules on the docker datasource that set minimumReleaseAge
  aged:
    json: {file: renovate.json, path: "packageRules[?@.minimumReleaseAge && @.matchDatasources[?@ == 'docker']].minimumReleaseAge"}
  # the destinations of the egress rules that open port 6443
  api:
    yaml: {file: netpol.yaml, path: "spec.egress[?@.ports[?@.port == 6443]].to[*].ipBlock.cidr"}
```

`[?@.list[?@ == 'x']]` is the test that `list` holds `x`: the inner filter keeps the elements of
`list` equal to `x`, and the outer one keeps the members where it keeps one. On a mapping it tests
the values. `[?@.list[0] == 'x' && !@.list[1]]` tests that `list` is exactly `['x']`. A `!` stands
only before a path from `@`, never before a comparison, since RFC 9535 needs parentheses for that.
A comparison takes no `[*]` or filter after `@`, since either can select many nodes.
[ADR 0004](adr/0004-filters-test-membership-with-rfc-9535s-existence-test.md) says why
membership has no `in` operator.

A filter joins at most 64 terms, and a literal or a key after `@` holds at most 2048 bytes (a
string as its escapes decode it, a number as written). Filters nest at most 4 deep, the filter of
the path itself counting as one: `[?@.a[?@.b[?@.c[?@ == 1]]]]` is the deepest. A path past any of
these does not load. The filters of one path may cost at most 4000000000 bytes. For each member
tested, each term counts 256, and each step after `@` in a comparison counts 256 plus the bytes
of its key, as does the literal compared. A test that a path exists counts 256, plus 256 and the
bytes of its key for each step it takes as it runs, and an inner filter counts its own members the
same way. A path that would cost more makes the rule unknown, and the message names the limit.
At the limit a filter of comparisons takes up to about 1.5 s. On the build node, a test that a path
exists whose `[*]` steps fan out through shared nodes reaches the limit in 0.18 s.

Every other filter construct does not load, and the message names it and its column: `||`,
`!=`, `<`, `<=`, `>`, `>=`, parentheses, functions such as `length()`, `$` inside a filter, two
paths or two literals compared, `!` before a comparison, and `[*]` or a filter after `@` in a
comparison:

```text
path "containers[?@.name != 'api']": column 20: operator != is not supported in a filter; only == is
```

### Values

Every value is a string: the text the file wrote, not what a decoder would make of it.

| File says | Value |
|---|---|
| YAML `1.0`, `true`, `0o17` | `1.0`, `true`, `0o17` |
| YAML `null`, `~`, or nothing after `key:` | `null`, `~`, the empty string |
| YAML `"1.0"` or a block scalar | its content, without quotes |
| JSON `1e3`, `1.50`, `true`, `null` | `1e3`, `1.50`, `true`, `null` |
| JSON `"a\"b"` | `a"b` |
| TOML `0x1F`, `1_000`, `inf` | `0x1F`, `1_000`, `inf` |
| TOML `1979-05-27T07:32:00Z` | `1979-05-27T07:32:00Z` |
| TOML `"a\tb"` | `a`, a tab, `b` |

A YAML alias gives the value at its anchor, with the anchor's line. A merge key (`<<: *base`) adds
the keys of `base` that the mapping does not set itself.

### Values a file only computes

Some files hold a value that only running them produces: `$(git describe)` in a shell script, `${{
inputs.tag }}` in a CI file, a reference or a function call in HCL or a Makefile. A reader for such
a file marks the value as not literal. Its text is what the file wrote, not the value the file
means, so a rule never compares it. Each extractor's documentation says whether it can return a not
literal value. Of errata's kinds only `yaml` can, for a scalar under a tag errata does not know,
such as `!Ref api` ([`yaml`](#yaml)), `json`, `jsonc`, `json5` and `toml` for such a scalar in a
YAML document a string holds ([Documents in strings](#documents-in-strings)), `ini` for the files
and sections that [`ini`](#ini) lists, `properties` for a placeholder Spring Boot or Log4j fills in
and for a template file ([`properties`](#properties)), `tool_version` for a version that names none,
such as `lts/*` or `system` ([`tool_version`](#tool_version)), `package_version` for a version the
build computes, such as `dynamic = ["version"]` in pyproject.toml
([`package_version`](#package_version)), `dependency` for a range or a version the file takes from
elsewhere, such as `workspace:*` or Cargo's `{ workspace = true }`, or a Go version such as `v1` the
go command resolves ([`dependency`](#dependency)), `envfile` for a substitution of a key the file
does not set before it, a name alone that compose takes from the environment, and in a template file
([`envfile`](#envfile)), `gitlab-ci` for a value GitLab computes, such as `$CI_COMMIT_SHA` or a
plain `3.10` ([`gitlab-ci`](#gitlab-ci)), `shell` for a value the shell expands, such as `$(git
describe)` ([`shell`](#shell)), `github-actions` for a `${{ }}` expression other than a matrix
variable, or a plain `3.10` ([`github-actions`](#github-actions)), `jenkins` for a value Groovy
computes, such as `credentials('id')` ([`jenkins`](#jenkins)), `k8s-env` for a value from
`valueFrom` or `envFrom`, or one the kubelet expands, such as `$(HOST)` ([`k8s-env`](#k8s-env)),
`dockerfile` for a value only the build knows, such as `$TARGETARCH` or a build argument with no
default ([`dockerfile`](#dockerfile)), `kustomize` for a scalar YAML 1.1 retypes, such as a plain
`yes`, a Helm chart version that is a range, such as `~1.2.0`, or has no `repo`, an env file entry
with no `=` or in quotes, a value a patch, `replacements`, `transformers`, `generators` or a remote
component may change after it, every value the build writes into objects in a tree with a `vars`,
`replacements` or `patchesJson6902` entry or a patch that changes a field, or with an object errata
cannot identify, such as a remote's or a Helm chart's, in a template file, and for a `${name}` Flux
substitutes ([`kustomize`](#kustomize)), `etc` for a value OpenSSH expands, such as `%h/.ssh/keys`, and in a
template file ([`etc`](#etc)), `table` in a template file ([`table`](#table)), `k8s` for a command,
an arg, an env value or a `subPathExpr` the kubelet expands, such as `$(PORT)`, in a template
file, and for a `${name}` Flux substitutes in a repository where a Kustomization's `postBuild` does
([`k8s`](#k8s)), `compose` for a value that names a variable the project's `.env` files do not
set ([`compose`](#compose)), `helm` in a values file that is a template, for a plain scalar Helm's
YAML 1.1 reads as other text, such as `1.10`, under a `global` below the top one, for a value Helm
refuses, and for a version that names no one release ([`helm`](#helm)), `gitops` for an
ApplicationSet's placeholder no list element fills, a value of a template a `templatePatch`
overrides, a chart's version range, a `{{ }}` or a `${cluster}` Flux substitutes
([`gitops`](#gitops)), `literal` for a value a program computes, such as `os.environ["PORT"]` or
`"v" + VERSION` ([`literal`](#literal)), `code` for the same and for a Go value only the running
program knows, such as `os.Getenv("PORT")` ([`code`](#code)), `env` for any of these that the reader
of its file marks, and `image` for a base image a build argument names, a chart's image whose tag
its template fills in, and in a template file ([`image`](#image)); a `${{ }}` read with `yaml:` is
still plain text, and two workflows that use the same expression agree.

PHP reads `error_reporting = E_ALL` as the number the constant stands for, so the text `E_ALL` is
not literal:

```ini
memory_limit = 128M
error_reporting = E_ALL
error_reporting = 32767
```

```yaml
checks:
  - id: reporting-agrees
    reason: The chart sets PHP's error reporting.
    scope: repo
    extract:
      chart: {yaml: {file: values.yaml, path: reporting}}
      php: {ini: {file: php.ini, key: error_reporting}}
    agree: [chart, php]
```

A not literal value makes an agree or an assert rule unknown, and the message names the value,
its file and its line:

```text
UNKNOWN reporting-agrees (repo)
  why:  The chart sets PHP's error reporting.
  said: extractor "php" returned 1 not literal value, which a rule does not compare as text, since the file only computes such a value; list "php" in skip_not_literal to leave such values out
          "E_ALL" at php.ini:2
```

`skip_not_literal: [php]` leaves the not literal values of `php` out of the comparison. The rule
compares the values that are left, and its message counts what each extractor left out. Here the
same rule, named `reporting-drifted`, has `skip_not_literal: [php]` and reads a chart that says
`"1"`:

```text
FALSE reporting-drifted (repo)
  why:  The chart sets PHP's error reporting.
  said: agree: the values differ
          "1" at values.yaml:2 (chart)
          "32767" at php.ini:3 (php)
        skip_not_literal left out 1 not literal value of extractor "php"

1 erratum, 0 unknown. Coverage: ran 1, skipped 0.
  left out of reporting-drifted (repo), not literal: "E_ALL" at php.ini:2 (php)
```

`assert` sees each list without its left out values, so `size()` and an index count only the
values left: with `E_ALL` on line 2 left out, `php[0]` is the value on line 3, and `php[1]` is
out of range.

An extractor whose every value was left out counts as one that found no value: the rule is unknown
unless `allow_empty` lists it. Listed, it is an empty list, as for an extractor that found
nothing, so an agree rule compares the one value left and an assert rule decides on `[]`; the
message then says the rule compared nothing from that extractor. The floor of two values for agree
counts only the values left.

`skip_not_literal` may list only an extractor that can return a not literal value: for any other the
key would load and leave nothing out, so it does not load. These are the kinds that can, each always
or under its condition:

- `code`, `compose`, `dependency`, `dockerfile`, `env`, `envfile`, `github-actions`, `gitlab-ci`,
  `gitops`, `helm`, `image`, `jenkins`, `k8s`, `k8s-env`, `kustomize`, `literal`, `package_version`,
  `rsyslog`, `shell`, `tool_version`, `udev` and `yaml`: always.
- `json`, `jsonc`, `json5` and `toml`: with a step in `embedded` that reads `yaml`.
- `ini`: in the `ansible`, `php`, `systemd` and `tox` dialects, in the `plain` dialect on
  `setup.cfg`, `mypy.ini`, `.mypy.ini` and `.coveragerc`, and on a template file.
- `properties`: on a file Spring Boot or Log4j fills placeholders in (`application`, `bootstrap` and
  `log4j2`, each alone or with `-something` after it, and `log4j`, each then `.properties`), and on a
  template file.
- `systemd`: on a unit file, and on an environment file that is a template.
- `etc`: in the `sshd`, `ssh` and `apt` dialects, and on a template file.
- `table`: on a template file.
- `sudoers`: on a template file, and with a `user` that names a user or a `%group`.

Under any other condition the key does not load. The message names the kind, and for `ini` the
dialect and the file:

```console
$ errata check -c errata.yaml
errata: load errata.yaml: checks[0]: check "pytest-agrees": skip_not_literal names "opts", whose kind of extractor, ini, plain dialect on pytest.ini, returns only literal values, so it has nothing to leave out
```

Nor does a list with no name, a name the rule does not declare, a name given twice, or anything
but a list.

The text output names each value left out under the coverage line, for a rule that holds as for
one that does not, since a rule that holds held only on what was left. JUnit names them in the
case's `<system-out>`. SARIF names them in every case: an erratum links each as a related location
whose message says it is not literal and was left out, and an unknown, or a rule that holds with a
value left out, lists each as a location of its notification.

### Several YAML documents

A file without `kind` or `name` must hold at most one document. Empty documents, such as the one a
trailing `---` makes, do not count. With `kind`, `name` or both, errata keeps each document whose
top-level `kind` and `metadata.name` equal them, and returns the values from all of them. A
selector that matches no document, and a file of several documents without a selector, make the
rule unknown with a message that says which. A `kind` or a `metadata.name` under a tag errata does
not know, such as `kind: !Ref B`, may be any kind or name once the program that loads the file
fills the tag in, so its document is kept whatever text the tag holds: passing over it for a
`kind: A` beside it would read the file's `A` documents as one, though the loader may make it an
`A` too. Every value of such a document is not literal, and a step that selects nothing in it
refuses, as in [`yaml`](#yaml). A field a tagged node would hold counts as under the tag, such as
the name in `metadata: !Ref m` or the kind of `--- !Include more.yaml`.

### Documents in strings

A config is often carried in a string of another file: Gatus's `config.yaml` in a ConfigMap, a
GitLab runner's `config.toml` in a Helm value, a JSON list in an env var's `value`. `embedded` on a
`yaml`, `json`, `jsonc`, `json5` or `toml` extractor reads such a document. It is a list of steps, and each step
names the `format` the string is parsed in, `yaml`, `json` or `toml`, and a `path` read in that
document, in the grammar and with the filters above:

```yaml
extract:
  region:
    yaml:
      file: infra/observability/15-garage.yaml
      kind: ConfigMap
      path: "data['garage.toml']"
      embedded: [{format: toml, path: s3_api.s3_region}]
  tenants:
    yaml:
      file: infra/observability/15-garage.yaml
      kind: Deployment
      path: "spec.template.spec.containers[*].env[?@.name == 'GARAGE_TENANTS'].value"
      embedded: [{format: json, path: "[*].name"}]
```

A step reads every string the path, or the step before it, selected, and the values are what the
last step selects. A document in a string in a document in a string is two steps, and
`embedded` takes at most 4. A step past the fourth, a format left out or one that errata does not
read and no pinned plugin reads, and a path left out or that does not parse do not load.

errata parses the string with the parser a file of its format goes through, with the same
refusals: a repeated key, a depth past the limit, a tag that does not fit. A YAML string holds at
most one document, since a step has no `kind` or `name`; an empty one holds none, so its step
selects nothing, which `allow_empty` decides. A value a step reads that is not a string (a number,
a bool, null, a mapping or a sequence), and a string that does not parse, make the rule unknown.
So does a value a filter compares as a string but the file types as something else: a YAML
timestamp, which yaml.v3 resolves for a plain date such as `2024-01-01`, a date and time joined by
`T` or `t` with a zone (`Z` or an offset such as `+01:00`), or a date and time joined by a space
with no zone; a `!!binary`; and a TOML date or time. `2024-01-01T10:00:00`, with no zone, and
`2001-12-14 21:59:43.10Z`, a space with a zone, are strings to yaml.v3, and a step reads them.
Quote the date, or tag it `!!str`, and it is a string a step reads. The message names the file,
every path and the line where the string starts:

```text
infra/gitlab-runner/values.yaml: path "runners.config" then toml path "runners[*].cache.s3.BucketName": the toml document in the string at line 4: toml: line 3: ...
```

A value is reported at a line of the outer file. When every string on its way is a YAML literal
block scalar (`|`), whose lines are the file's lines, that is the line the value is on, also when
an anchor, a tag or a comment stands on a line between the key and the `|`, and through an alias
of such an anchor. Any other string folds or escapes its lines, as `>`, a quoted string, a JSON
string or a TOML multi-line string can, so every value in it is reported at the line where the
outermost such string starts. A block scalar that holds an LS or a PS counts as such a string,
since YAML breaks the file's lines there and JSON and TOML do not, and so does one in a UTF-16
file. No value is reported past the file's last line: in a file whose lines end in CR, NEL, LS or
PS, which YAML counts as line breaks, a value that would land past it is reported at the last.

The documents in an extractor's strings count against its limits together, as one more file (see
Limits): a string that YAML aliases repeat counts each time it is read. Over a set of files they
count together across every file of the set.
[ADR 0007](adr/0007-embedded-reads-a-document-a-string-holds.md) says why the steps are a
list and how lines are reported.

The last step may name the kind of a plugin errata.lock pins as its format, for a config in a
format only a plugin reads, such as the HCL of OpenBao's and Vault's charts:

```yaml
extract:
  pebbledb:
    yaml:
      file: charts/openbao.values.yaml
      path: server.standalone.config
      embedded: [{format: hcl, path: storage.pebbledb.path}]
```

Every key of such a step but `format` is the plugin's, read as an entry of the plugin's kind
(here [`hcl`](#the-hcl-plugin)'s `path`), and none of `file`, `files`, `max_bytes` and `render`.
errata sends every string the steps before select to the plugin as the files of one extract
request, and the values are the plugin's, of the shape its description gives, so `as` does not go
with such a step. Each string's file is named by the outer file and the string's key, each name a
segment: `server.standalone.config` above is `charts/openbao.values.yaml/server/standalone/config`,
which the plugin's messages name. A `/`, `\`, `%`, `#`, control character or byte that is not
UTF-8 in a key is written `%XX`, the empty key `''`, a key `.` or `..` `%2E` or `%2E%2E`, the same
key in a second document takes `#2` after it, and a key past 256 bytes keeps at most its last 256
after `.../`, in whole segments unless its last segment alone is longer.

Every value is reported at the line of the outer file where its string starts, in a block scalar
too, and is not literal when the plugin marks it or when the file only computes the string, such
as one under a tag errata does not know. The strings count against the outer entry's `max_bytes`
with the documents in strings, and the request's `max_bytes` is the outer entry's. A string
selected twice, as through an alias, is sent once. No string selected starts no plugin, so
`allow_empty` decides, and so does the plugin's `no_value`. A string the file only computes in
which the plugin finds no value, or of which it says `no_value`, makes the rule unknown, as a path
that selects nothing in such a node does. A plugin's error, or a reply errata
refuses, makes the rule unknown, and so does a pinned plugin that is not installed.

A plugin's format in any step but the last does not load: the plugin returns values, not a string
a step could read. A format that is not `yaml`, `json` or `toml` and that no pinned plugin reads
does not load either, and the message names the command that installs the plugin. For a format
one letter from those three, such as `yml` or errata's own `jsonl`, it also names the one it may
be a typo of. A plugin that
reads one file (`where: file`), one that searches the repository for its tool's files, and one
whose entry reads other extractors' values do not load in a step.
[ADR 0040](adr/0040-a-plugin-reads-an-embedded-string-as-a-file-under-the-outer-file-and-its-key.md)
says why the strings go as files and how their paths and lines are made.

### Mappings whole

A path selects scalars, so a list of objects reaches assert as one flat list for each field, and
which value belonged to which object is lost. Renovate's `packageRules` need the objects whole:
Renovate applies them in order, and a later rule's `automerge` overrides an earlier one's. With
`as: map`, a `yaml`, `json`, `jsonc`, `json5` or `toml` extractor hands assert each mapping its path selects, in
file order, and so do [`k8s`](#k8s), [`rendered`](#rendered) and [`live`](#live) with `provider: kubernetes`
([Kubernetes objects whole](#kubernetes-objects-whole)). This rule says that no rule after Renovate's never-automerge rule turns automerge back
on for the charts it names:

```yaml
checks:
  - id: blast-radius-charts-never-automerge
    reason: >
      The charts auto-sync, so the never-automerge rule is the only gate before a bump deploys,
      and a later packageRule that names one of them with automerge on would remove it.
    scope: repo
    extract:
      rules: {json: {file: renovate.json, path: "packageRules[*]", as: map}}
    assert: |
      rules.exists(b, has(b.prPriority) && b.prPriority == '5' && has(b.automerge) && b.automerge == 'false' && !has(b.matchUpdateTypes) && has(b.matchPackageNames) && size(b.matchPackageNames) > 0) &&
      rules.filter(b, has(b.prPriority) && b.prPriority == '5' && has(b.automerge) && b.automerge == 'false' && !has(b.matchUpdateTypes) && has(b.matchPackageNames)).all(b,
        b.matchPackageNames.all(n,
          rules.map(r, has(r.automerge) && has(r.matchPackageNames) && n in r.matchPackageNames, r.automerge)[
            size(rules.filter(r, has(r.automerge) && has(r.matchPackageNames) && n in r.matchPackageNames)) - 1] != 'true'))
```

The `exists` at the start holds the rule to the never-automerge rule itself: without it, a
`renovate.json` that lost that rule would pass, since `all` over no member holds.

In assert the extractor is a `list(map(string, dyn))`. A nested mapping is a map, a sequence a
list, and a scalar a string, the text the file wrote as [Values](#values) gives it: `automerge:
false` is `'false'` and `prPriority: 5` is `'5'`, which `int()` converts. So JSON `false` and
`"false"` are one value, `'false'`, and so are `null` and `"null"`, `'null'`; `{}` and `[]` are an
empty map and an empty list. A key set to null is set: `has(r.automerge)` is true for
`"automerge": null`, so a rule that reads null as unset tests `r.automerge != 'null'` too. A key is
its text as the file wrote it, so YAML's `1` and `0x1` are two keys, and `~` and `true` are the
keys `'~'` and `'true'`. A map's keys come in the order the file wrote them, but for a YAML merge
key: the keys `<<` adds come after the mapping's own, wherever `<<` stands, so `{<<: *b, a: 3}`
with `b: {x: 1}` gives `a`, then `x`. `has(r.automerge)` tests whether a mapping sets a key, and
reading a key it lacks makes the rule unknown. The last write of a fold is the last of the
matching values, `l[size(l)-1]`, as above. `cel.bind` writes the filter once:
`cel.bind(l, rules.filter(r, ...), l[size(l)-1].automerge != 'true')`.

CEL types a value of a map `dyn`, which takes any type, and its equality makes a string and a bool
or a number unequal without an error. So `r.automerge != true` would hold on every input, the rule
that turns automerge on included. errata refuses at load every `==`, `!=` and `in` between a value
CEL types `dyn` and an operand whose type such a value never equals: bool, int, uint, double, null,
bytes, duration or timestamp, or a list or map with members, keys or values of such a type. It
goes by the operand's type, not its spelling, so `r.replicas == size(l)`, `r.z == int('5')`, a
ternary and `r.z in v.map(x, int(x))` are refused as `5` is. Inside a list or map literal it looks
at each element, key and value, so `r == {'automerge': true}` is refused at `true`, and `[]` and
`{}` load. It does the same for the literal a `cel.bind` name binds, for the list literal a
comprehension variable runs over, bound to a name or not, and for the member a field or a literal
index selects from such a literal. So `cel.bind(want, {'name': 'x', 'automerge': true},
rules.exists(r, r == want))` is refused at `true`, though that map's type, `map(string, dyn)`, says
nothing. When `want` binds `{'name': 'x', 'replicas': 3}`, `r.replicas == want.replicas` and
`want['replicas']` are refused at `3`. Any other operand, such as the result of `map()` over the
file's values, is checked by its type alone. Following names to their values has a budget of
4194304 steps at load. That is more than ten times the most that nine shapes errata measured at
the length limit took, but a rule built to defeat the tracing, such as many comprehensions over
names that alias one bound list, can reach it within that limit. An expression past the budget
does not load, and the refusal says it is too intricate to check.
A side that is a whole map, or a list of maps, counts as a map's value too. The refusal is at the
operand, or the member, and says what to write instead:

```text
assert: the bool true is compared with a value CEL types dyn, such as one from a map; a map's scalars are always strings, so the two are never equal; compare with the string 'true'; if the other side does not come from a map, wrap it in dyn(), at line 1 column 46 of the expression:
```

A value the expression wraps in `dyn()` itself is left alone. That is the way out for a `dyn` that
does not come from a map, such as a member of a list literal that mixes types: `[1, 'a'][0] == 1`
is refused in any rule, and `dyn([1, 'a'][0]) == 1` loads.

Every node the path selects, or the last `embedded` step selects, must be a mapping. A scalar or a
sequence makes the rule unknown, naming its line; add `[*]` to take a sequence's members. `as`
takes `map`, or `record` with `fields` (see [Records](#records)), and any other word does not
load. Each map and each value in it keeps the file
and the line where it starts, through a document in a string as [Documents in
strings](#documents-in-strings) gives them, and the message shows each map at its place, close to
JSON and cut at 256 bytes, and a report names it the same way:

```text
          rules[41] = {"matchPackageNames": ["cert-manager"], "automerge": "true"} at renovate.json:607
```

Over `files:`, each map is at its own file, and `by_file(x)` maps each file to its maps. `normalize`
applies to every scalar of a map and to no key. `agree` compares flat values, so a rule that names
an extractor with `as: map` in `agree` does not load. Every node of the maps counts as one of the
extractor's 100000 values, and the bytes of their keys and scalars count against `max_bytes`,
also when YAML aliases select one mapping many times (see [Limits](#limits)). An assert over maps runs under
the cost limit and the timeout of any other. errata builds the maps in time linear in their nodes,
and reads one by index at once. cel-go makes a comprehension take time quadratic in the members it
runs over, so an `all` over 16000 maps takes 1.5 s, as one over 16000 strings does, and one over
50000 maps, or over the keys of one mapping of 99999 keys, reaches the timeout and is unknown.
[ADR 0009](adr/0009-as-map-hands-assert-each-mapping-whole.md) says why a scalar stays a
string and how a record of several paths uses the same maps.

#### Kubernetes objects whole

`k8s`, `rendered` and `live` with `provider: kubernetes` take `as: map`, and `as: record` with
`fields`, with the meaning and the refusals they have on `yaml`, and `object_fields` beside them;
a refusal names the kind in place of `yaml`. The node is what `object`, `container`, `port`, `volume` and `path` select. With either
`as`, a `path` left out is `$`, so the entry hands over the object whole, or with `container` the
container whole:

```yaml
extract:
  jobs:
    k8s:
      files: [deploy/*.yaml]
      object: {kind: CronJob}
      as: record
      fields: {name: metadata.name, ttl: spec.jobTemplate.spec.ttlSecondsAfterFinished}
allow_empty: [jobs]
assert: jobs.all(j, has(j.ttl) && int(j.ttl) >= 600)
```

A false assert then names the CronJob that has no ttl, at its line:

```text
          jobs[1] = {"name": "prune"} at deploy/jobs.yaml:8
```

A field's path starts at the node, `$` included, as on `yaml`. Under `as: record`, these three kinds
also take `object_fields`, a name for each path read from the object that holds the node, so a
record of a container pairs the container's fields with its object's and its pod's:

```yaml
extract:
  api:
    k8s:
      files: [deploy/*.yaml]
      object: {kind: Deployment}
      container: api
      as: record
      fields: {drop: securityContext.capabilities.drop}
      object_fields: {name: metadata.name, volumes: 'spec.template.spec.volumes[*].name'}
```

gives one record for each container `api`, naming the Deployment that holds it. Without
`container`, `port`, `volume` or a deeper `path`, the node is the object, and `object_fields` reads
the same node as `fields`. `object_fields` is checked as `fields` is, under its own name: the same
path grammar, the same refusals of a name or of two fields over one path, and at read time a field
that selects more than one node makes the rule unknown. A field of `fields` and one of
`object_fields` over one path when the node is the object make the rule unknown too, since agree
over them would compare the node with itself. Two different paths that reach one node, such as
`name` beside `spec.containers[0].name` in a container's record, are read and compared, as on
`yaml`. A field of
`object_fields` does not count toward what the node holds: a scalar or a sequence that holds none
of `fields` is unknown, as on `yaml`. A name in both `fields` and `object_fields` does not load,
nor does `object_fields` without `as: record`; a record of `object_fields` alone needs no
`fields`. Every other kind refuses the key as unknown. A field of
`object_fields` reads the object as the file writes it, so the pod spec is at the path the kind
gives it (`spec.jobTemplate.spec.template.spec` for a CronJob).

A map or a record is not literal when any value in it would be not literal read flat: a `$(NAME)`
the kubelet expands, a template's marks or a node inside one of its blocks, a tag errata does not
know, a `${name}` Flux substitutes in a key or a scalar, an object the plugin cannot vouch for, or an object chosen by
a field the file only computes, which marks every value the entry reads. A key or a scalar past
the 256 bytes the message shows counts too. A `k8s` map or record is at its file and line, and
each node of it at its own line. A node that a later object shares through an alias, such as a
pod spec, stands at the earlier object's lines, so the later object's record of it is at the
later object's line, and its nodes stay at their own. A `rendered` one, and every node of it, is at the file its object
came from, line 0, and a `live` one at its object's reply path, line 0, which is no file of the
repository. A render that fails or a read that fails makes the rule unknown, and a cluster errata
cannot reach skips it, as for flat values.

### Records

Two fields of one element are often a pair: a Gatus endpoint's `name` and `group` make the key an
app pushes to, and a regex match's name and source groups belong together. Two flat lists lose
the pairing. A record keeps it: one mapping for each element, whose keys are the
fields the rule names. A `yaml`, `json`, `jsonc`, `json5` or `toml` extractor with `as: record` reads each path in
`fields` from every node its path selects, after any `embedded` step. [`k8s`](#k8s),
[`rendered`](#rendered) and [`live`](#live) with `provider: kubernetes` read records of the objects,
containers, ports and volumes they select the same way, and their `object_fields` read from the
object that holds each ([Kubernetes objects whole](#kubernetes-objects-whole)):

```yaml
checks:
  - id: landingpage-push-keys-match-gatus
    reason: A push to a key Gatus does not define 404s and is swallowed, so the alert never fires.
    scope: repo
    extract:
      pushed: {regex: {file: app/monitoring.py, pattern: '^[A-Z_]+ = "([a-z0-9_-]+)"$'}}
      gatus:
        yaml:
          file: infra/gatus/gatus.yaml
          kind: ConfigMap
          path: "data['config.yaml']"
          embedded: [{format: yaml, path: "external-endpoints[*]"}]
          as: record
          fields: {name: name, group: group}
    assert: pushed.all(k, gatus.exists(e, e.group + '_' + e.name == k))
```

A field's path starts at the element, and `$` is the element itself. A field takes the node its path
selects whole, so a mapping is a map and a sequence a list, as under `as: map`. A field whose path
selects nothing is left out of that record, so `has(e.desc)` tests it; one that selects more than
one node makes the rule unknown, naming the element's line, so write `[0]` to take the first. A
scalar or a sequence that holds none of the fields makes the rule unknown at its line; a mapping
that holds none is an empty record. A field that no record holds makes the rule unknown, since
`!has(e.url) || ...` would then hold on every record over a mistyped path or a key the file renamed;
`allow_empty` on the extractor says that no record need hold it. The same typo in the expression
does not load: `e.ulr`, `has(e.ulr)`, `'ulr' in e` and `e['ulr']` are refused when the fields are
`name` and `url`, and the message names both. errata finds a record by following the expression:
a comprehension variable over the extractor, a `cel.bind` name bound to the extractor or to one of
its records, an index such as `gatus[0]`, and the list `filter` or `map(x, x)` keeps of them. A
record reached through `by_file`, or a variable that may also be another value, is not checked.
Two fields over one path do not load, since `agree` over them would compare each node with
itself. A record's keys are sorted by name. A field name is a letter or `_` and then letters,
digits and `_`, and none of the words CEL reserves (`true`, `false`, `null`, `in`, and `as`,
`break`, `const`, `continue`, `else`, `for`, `function`, `if`, `import`, `let`, `loop`,
`namespace`, `package`, `return`, `var`, `void`, `while`), so assert reads it as `e.name`.

A `regex` extractor with `as: record` returns a record for each match, whose fields are the
pattern's named groups, `(?P<name>...)` or `(?<name>...)`, in the order the pattern opens them. A
group without a name is no field, and a named group that took no part in a match is left out of
that record. A pattern with no named group, one name given to two groups, or a name that is no
field name, does not load. With a [`context`](#the-context-of-a-match), only a match that has it
gives a record. A pattern that references another extractor's values does not load with `as:
record`, since its searches return group 1 of each value's matches.

```yaml
extract:
  images: {regex: {file: deploy.yaml, pattern: 'image: (?P<repo>[^:\s]+):(?P<tag>\S+)', as: record}}
  chart:  {yaml: {file: Chart.yaml, path: appVersion}}
agree: [images.tag, chart]
```

In assert, a record is a map like any other under `as: map`: the same `list(map(string, dyn))`, the
same strings, the same refusal of a comparison with a type such a value never equals, and `by_file`
groups records by file. `agree` names one field of each record as `name.field`, and compares that
field of every record as a flat value at its own line; a record without the field adds nothing. Two
fields of the same records can agree with each other, and the extractor runs once. A field that
holds a mapping or a sequence makes the rule unknown, and so do records none of which has the field,
unless `allow_empty` lists the extractor. A field the records do not have, a field of an extractor
that returns no record, and a record extractor named whole in `agree` do not load. No extractor's
name holds a dot, so `a.b` always names the field `b` of the extractor `a`.

Each record keeps the line where its element or match starts, and each field the line where its
value starts, so a message about a whole record names the record, and `agree` names each field:

```text
          "1.2.2" at deploy.yaml:5 (images.tag)
```

`normalize` applies to every field. Each record and each node of its fields counts as one of the
extractor's 100000 values, and the bytes of field names, keys and scalars count against
`max_bytes`, in one file and over a set together. [ADR 0013](adr/0013-a-record-is-a-map-of-the-fields-a-rule-names.md)
says how records meet the rules for flat values.

## Extractor kinds

Each kind below is the key an extractor sets under its name in `extract:`. The [table of
kinds](#extractors) gives the fields each takes and what it returns; its section here gives the
rules it reads its file by. The fields and values that `yaml`,
`json`, `jsonc`, `json5` and `toml` share are in [Extractors](#extractors) above, as are `file`, `files` and
`max_bytes`, which most kinds take; [Limits](#limits) bounds every kind.

### `yaml`

`yaml` reads a YAML file, or a [set of files](#a-set-of-files), and returns every scalar its path
selects, each as a string ([Values](#values)). Its fields are in the [table of
kinds](#extractors). [Paths](#paths) and [Filters](#filters) give the path's grammar, and
[Several YAML documents](#several-yaml-documents), [Documents in strings](#documents-in-strings),
[Mappings whole](#mappings-whole) and [Records](#records) say what its other fields do.

A scalar under a tag errata does not know is not literal, at its line, with the text the file wrote
after the tag: `!Ref AmiId` returns `AmiId`. Such a tag is a local one, such as CloudFormation's
`!Ref` and `!Sub`, mkdocs' `!ENV` or Home Assistant's `!secret` and `!include`, a tag of another
domain, or one of YAML's own outside those below. The program that loads the file gives such a
scalar its value, and errata does not know what it computes. List the extractor in
`skip_not_literal` ([Values a file only computes](#values-a-file-only-computes)) to leave these
values out. errata knows the tags of YAML's core schema, `!!str`, `!!int`, `!!float`, `!!bool`,
`!!null`, `!!map` and `!!seq`, and `!!timestamp` and the non-specific `!`, and reads a node under
one of them as it reads one with no tag. Under `!`, `12` is a number, as yaml.v3 reads it, where
YAML 1.2 makes it a string, as PyYAML does; the text is `12` either way, and only a filter that
compares it differs. A `!!binary` is not literal: every loader decodes it, so its text is not its
value. Every scalar below a mapping, a sequence or a key under a tag errata does not know is not
literal too: in `ImageId: !If [prod, ami-1, ami-2]`, CloudFormation picks one of the members, so
`ami-1` is not the value it uses. An alias below such a node marks the scalars of its anchor, so
every other use of the anchor is not literal either. A mapping or a sequence under such a tag, or
below one, is not the file's either, nor is a mapping that holds a key under such a tag, or merges a
mapping errata cannot vouch for: `{m: !Foo {}}` handed over whole is not literal, though no scalar
in it is marked. A value beside a tagged key stays literal: in `{name: a, !Ref other: 1}`, `name`
is `a`, since a loader that made `!Ref other` into `name` would repeat the key, and no loader errata
knows of resolves a key that way. A path step that selects nothing in such a node, such as `[*]`
over `!Foo []` or a key it lacks, refuses rather than return no values, and so does a filter that
tests for a key in one: the loader may give it what the file does not write. A mapping handed over
whole, or a record, that holds such a node is not literal, and so is every value of a document in a
string under such a tag, such as a template `!Sub` fills in. A reader built on `yaml`, such as
`k8s` or `compose`, reads these tags in the same way, unless its section says it gives a tag a
meaning. A [plugin](#plugins) that gives a tag a meaning, such as one for CloudFormation, reads the
tag in the file errata sends it: errata sends a plugin only literal values.

### `json`

`json` reads a JSON file as [`yaml`](#yaml) reads a YAML file, by the same sections, but for
[Several YAML documents](#several-yaml-documents): a JSON file holds one document. Its fields are
in the [table of kinds](#extractors).

`json` reads strict JSON, as RFC 8259 writes it. A file with a comment or a comma after the last
member, as `tsconfig.json` and VS Code's settings often hold, does not parse, so a rule that reads
it with `json` is unknown, never true. Read such a file with [`jsonc` or `json5`](#jsonc-and-json5).

A file that is not UTF-8, as RFC 8259 requires, does not parse, and the message names the line of
the first byte that is not. Neither does a string holding a `\u` escape of half a surrogate pair
with no other half, such as `"\ud800"`, or `"\ude00"` with no high half before it: Python and Node
read U+D800 there, Go reads U+FFFD, and jq refuses a lone high half and reads a lone low half as
U+FFFD, so errata cannot say which value the file holds. A pair, `"\ud83d\ude00"`, is its one
character.

A .NET repository's `global.json` and `.config/dotnet-tools.json` are read with `json`: the SDK
version is `json: {file: global.json, path: sdk.version}` and a local tool's version
`json: {file: .config/dotnet-tools.json, path: 'tools["dotnet-ef"].version'}`. Either file with a
comment is then unknown rather than read in a dialect errata has not checked against the .NET
host's parser. A project's properties and packages are the [`msbuild` plugin](#the-msbuild-plugin)'s.

### `jsonc` and `json5`

`jsonc` and `json5` read a JSON file written in a dialect that strict JSON refuses, as
[`json`](#json) reads a JSON file: one document, the same [path](#paths), `embedded`, `as` and
`fields`, and each value at the line it starts on. The kind names the dialect, and every file the
extractor reads is read in it, whatever its name:

- `jsonc` reads JSONC: JSON with `//` and `/* */` comments and a comma after the last member of an
  object or the last item of an array. A string, a number, every other value and the white space
  between them are JSON's, and a byte order mark may open the file.
- `json5` reads JSON5, the dialect of the [JSON5 specification](https://spec.json5.org/) 1.0.0:
  JSONC, and a key written as an ECMAScript identifier, a string in single quotes with
  ECMAScript's escapes and a backslash that continues it on the next line, and a number with a
  sign, a point that leads or ends it, in hexadecimal, `Infinity` and `NaN`. White space includes
  Unicode's space characters.

Both refuse a byte that is not UTF-8 in a string, and a `\u` escape of half a surrogate pair with no
other half, as [`json`](#json) does, at the line that holds it. In JSON5 one or more line
continuations may stand between the two halves of a pair, `'\ud83d\` and a line end, then `\ude00'`:
the json5 package reads the pair there, and so does errata.

JSON5 reads every JSONC file into the same values, so a `files:` set that holds files of both
dialects is read with `json5`. `jsonc` refuses what only JSON5 allows, such as an unquoted key in
`renovate.json5`, so a rule that asks for JSONC is unknown on such a file, never true.

```yaml
extract:
  target:
    jsonc: {file: tsconfig.json, path: compilerOptions.target}
  presets:
    json5: {file: renovate.json5, path: "extends[*]"}
```

Which kind reads a tool's file is what the tool says it reads, in its documentation or, where that
is silent, in the code that parses the file:

| File | Kind | Source |
|---|---|---|
| any `*.jsonc` | `jsonc` | the name |
| any `*.json5` | `json5` | the [JSON5 specification](https://spec.json5.org/) |
| `tsconfig.json`, `tsconfig.*.json`, `jsconfig.json` | `jsonc` | TypeScript's parser, [`parseConfigFileTextToJson`](https://github.com/microsoft/TypeScript/blob/v5.9.3/src/compiler/commandLineParser.ts#L2243), which reads both files with comments and trailing commas; its documentation does not say |
| `.vscode/settings.json`, `launch.json`, `tasks.json` and the other `.json` files of `.vscode`, `*.code-workspace` | `jsonc` | [VS Code](https://code.visualstudio.com/docs/languages/json#_json-with-comments), and for a workspace file [VS Code's multi-root workspaces](https://code.visualstudio.com/docs/editing/workspaces/multi-root-workspaces) |
| `devcontainer.json`, `.devcontainer.json` | `jsonc` | [Dev Containers](https://containers.dev/implementors/spec/) |
| `renovate.json`, `.github/renovate.json`, `.gitlab/renovate.json`, `.renovaterc`, `.renovaterc.json` | `jsonc` | [Renovate](https://docs.renovatebot.com/configuration-options/) |
| `renovate.json5`, `.renovaterc.json5` | `json5` | [Renovate](https://docs.renovatebot.com/configuration-options/) |
| `.babelrc`, `.babelrc.json`, `babel.config.json` | `json5` | [Babel](https://babeljs.io/docs/config-files) |
| `deno.jsonc` | `jsonc` | [Deno](https://docs.deno.com/runtime/fundamentals/configuration/); `deno.json` is strict JSON, read with `json` |
| `.eslintrc.json` | not covered whole | [ESLint](https://eslint.org/docs/latest/use/configure/configuration-files-deprecated) takes comments but no trailing comma. `json` reads one with no comment; `jsonc` reads one with comments, and also a trailing comma ESLint refuses, so a rule can hold on a config ESLint does not load |

A number keeps the text the file wrote, as in `json`: `0x1F` stays `0x1F` and `+1` stays `+1`. A
key the file repeats, however JSON5 quotes or escapes it, does not parse, since readers disagree
on which of the two counts. JSONC takes JSON's white space only, so a no-break space or a form
feed between values does not parse in `jsonc`, though VS Code reads it. A file that does not parse
in its dialect makes the rule unknown, and the message names the line, such as
`tsconfig.json: line 3: a key cannot start with 't'`, or for a string the file ends inside, the
line the string opens on.

### `toml`

`toml` reads a TOML file as [`json`](#json) reads a JSON file. Its fields are in the [table of
kinds](#extractors).

### `regex`

`regex` searches a file, or a [set of files](#a-set-of-files), and returns capture group 1 of
every match, or a [record](#records) of each match's named groups. Its fields are in the [table of
kinds](#extractors). [Values of another extractor](#values-of-another-extractor) and [The context
of a match](#the-context-of-a-match), below, say what `values_as` and `context` do, and [Code
without its comments](#code-without-its-comments) what `skip` does.

`pattern` is Go's [RE2 syntax](https://github.com/google/re2/wiki/Syntax) and needs a capture
group; a pattern without one, or with more than 32, does not load. Write `(?:...)` for a group
that need not capture. The `m` flag is on, so `^` and `$` match at each line;
`(?-m)` at the start turns it off. `.` does not match a newline unless the pattern sets `(?s)`. A
CRLF line ending and a lone `\r` read as LF, so `$` matches before either and no value ends in a
`\r`. Each value is at the line where its match starts, counted in the file as it is. A match in
which group 1 took no part gives no value. A final newline ends the last line and starts no empty
one, as it does for the context, so `^(.*)$` over `a` and a newline gives `a` alone, not a second,
empty value at line 2. The same holds for `as: record` and for the `text` extractor's prose.

#### Values of another extractor

Some claims say that every name one file lists appears in another file of free text. A `regex`
pattern may reference another extractor of its rule as `(?{name})`: the rule runs that extractor
first, and searches the file once for each of its values, with the value in the reference's place,
quoted as text. This rule says that every release a bootstrap script pins with `--version` is
named by a Renovate `matchString`:

```yaml
extract:
  releases:
    regex: {files: ['infra/**/bootstrap.sh'], pattern: '^\s*helm upgrade --install ([\w.-]+) \S+ .*--version'}
  tracked:
    regex: {file: renovate.json, pattern: '--install ((?{releases})) '}
allow_empty: [tracked]
assert: releases.all(r, r in tracked)
```

- The value goes in inside a group of its own, `(?:value)`, so `.` in `a.b` matches only a dot,
  and a repeat after the reference repeats the whole value. The values come in the order their
  matches start in the file, and two that start at one place in the order of the values. A value
  found twice is searched for once.
- A pattern holds at most one reference. A reference to an extractor the rule does not declare,
  and extractors that reference each other, a pattern its own included, do not load, and
  `errata check` exits 2. So does a reference inside a character class or `\Q...\E`, where RE2
  reads it as text, and a pattern that does not load with an empty value in the reference's place.
  RE2 refuses `(?{` as syntax, so no pattern that loaded before means anything else now.
- A rule runs each extractor after the ones it references, and otherwise in the order it would
  have. A referenced extractor that cannot be read makes the rule unknown. One that finds no value
  leaves nothing to search for, so the referencing extractor finds none either, and `allow_empty`
  decides: `extractor "tracked" found no value: extractor "releases" gave no value to search for`.
  Only the literal values are searched for, after `skip_not_literal`, and each as its file holds
  it, before `normalize`, since a lowered value would miss the text it came from; a pattern that
  should ignore case starts with `(?i)`.
- An empty value, and one longer than 4096 bytes, make the rule unknown, naming where the value
  was found. An empty value would leave the pattern to match its context alone, so
  `--install ((?{releases})) ` would return the empty text for `--install  x`, and
  `releases.all(r, r in tracked)` would hold for an empty release no file names. A long value's
  pattern is compiled once for each file it searches, and a literal of 4 MiB took 5.6 s and 3.8 GB
  to compile.
- With `files:`, each file is searched for every value, and each value keeps its file, so
  `by_file` groups by the files searched.
- `values_as: pattern` puts each value in as RE2 syntax instead, for a rule that runs a regex
  another file holds, such as a Renovate `matchString`. The value goes in as `(?-m:value)`, so its
  `^` and `$` match at the start and end of the text, as in a JavaScript regex without the `m` flag,
  which is how Renovate compiles one; the pattern around it keeps the `m` flag. What matches is
  RE2's reading of the value, which differs from JavaScript's: `\s` matches only ASCII spaces, `.`
  matches `\r`, U+2028 and U+2029, and RE2 accepts syntax JavaScript rejects or reads otherwise,
  such as `(?m)` inside a value, `\p{..}`, `\Q...\E`, `\A`, `\z`, `\x{..}` and `[[:alpha:]]` ([ADR
  0010](adr/0010-a-regex-pattern-references-another-extractors-values.md)). The reference must
  then stand inside capture group 1 or after it, or the pattern does not load, since a value's own
  groups would come first. A value that is no RE2 pattern by itself, such as a JavaScript lookahead,
  one that ends inside `\Q`, and one whose groups take the pattern past 32 make the rule unknown,
  naming the value and where it was found. `literal` is the default.

The cost is the number of values times the size of the file, since each value is one linear search
of it. The regex time limit (see [Limits](#limits)) starts before the first value is checked and is shared by
checking the values, compiling their patterns and every search, so many values over a large file
make the rule unknown rather than run long. On the
build node, one value searched over 32 MiB of short lines with `^\s*((?{v}))$` took 0.69 s and four
values 2.64 s, and 50 values were refused at 10 s; a value costs what the same pattern with the
value written in costs. 100000 values over a 1 KB file took 0.97 s, at a peak of 222 MiB. Values
of 4096 bytes, the most a value may hold, were refused at 10.2 s, 100000 of them over a 2 byte file
and over 32 MiB alike, and so were 100000 values of `(?:\pL{1000}|\pN{1000}|\pS{1000}|\pP{1000})`
padded to 4 KiB under `values_as: pattern`, each of which costs two parses to check. The
matches of every value together are held to 100000 values and `max_bytes` bytes.
[ADR 0010](adr/0010-a-regex-pattern-references-another-extractors-values.md) says why the
reference is spelled this way and why each value is its own search.

#### The context of a match

RE2 has no lookahead or lookbehind, so a regex cannot say "a `kubectl apply`, except on a line that
applies the upgrade Plans". A `regex` may take a `context`, which keeps a match only where the
lines around it hold what `with` asks for and nothing `without` names. This rule says that a
provisioning script changes the cluster only to ask Argo CD to refresh, to apply the k3s upgrade
Plans, or in a comment:

```yaml
extract:
  changes:
    regex:
      file: scripts/node-provisioning.sh
      pattern: '\b(kubectl[^\S\n]+(?:-n[^\S\n]+\S+[^\S\n]+)?(?:apply|annotate|delete)|helm[^\S\n]+(?:upgrade|install))\b'
      context: {without: '^\s*#|^(?:[^;&|`$<>]|[$<>][^(;&|`$<>])*(?:infra/k3s-upgrade/|argocd\.argoproj\.io/refresh)(?:[^;&|`$<>]|[$<>][^(;&|`$<>])*$'}
allow_empty: [changes]
assert: size(changes) == 0
```

`[^\S\n]` is a space that is no newline: with `\s` a command could start on one line and end on
the next, and both lines would be its context. A context is whole lines, the text before the match
as well as after it, so an exemption anywhere on a line exempts every command on it. The `without`
above exempts only a line with no `;`, `&`, `|`, backtick, `$(`, `<(` or `>(`, so `kubectl apply
-f infra/k3s-upgrade/p.yaml && kubectl apply -f staging.yaml` is still an erratum, and so is a
command in `$( )` or `<( )` on that line. A redirect such as `2>&1` or `>>` on an exempt line is
refused too, which fails closed.

- A match's context is its own lines, `before` lines before the first and `after` lines after the
  last, cut to the file; a final newline ends the last line and starts no empty one. Both default
  to 0 and cannot be below 0. `context: {before: 2, with:
  '^# managed'}` keeps a match only when one of the two lines above it, or its own, holds the
  comment.
- A match is kept when `with` matches in a line of its context and `without` in none. A context
  needs one of them or both, and neither may reference values. A pattern that matches the empty
  text at the start or the end of every line, such as `x*`, `^`, `$` or `^\s*#?`, does not load,
  since it holds in every line; `^$`, which matches only an empty line, loads.
- Each of the two is searched in each line alone, as though the line were the whole text. Nothing
  in it matches a line break, so `a\sb` never matches `a` at the end of one line and `b` at the
  start of the next, and `\A` and `\z` match at the start and end of each line. Its groups capture
  nothing.
- A kept match returns group 1, or with `as: record` its record, as it would without a context.
  The limits of 100000 values and `max_bytes` bytes count the matches before the context drops
  any.
- For a pattern that references values, the context applies to the matches of every value. With
  `files:`, each file's lines are its own.

Each context pattern is one search of the file, which reads each line about once, and errata keeps
the lines it matched in as one bit each, so whether a match has its context is two lookups however
wide the context is. The cost is linear in the file and does not depend on `before` or `after`. The
context's searches share the regex time limit of the pattern's search. On the slowest node, over
32 MiB of short lines with 99274 matches, a context as wide as the file took 4.1 s against 2.2 s
for the pattern alone, and 32 MiB of empty lines each matched by `with: '^$'`, the most calls a
file can cost, was refused at 10 s.
[ADR 0012](adr/0012-a-regex-keeps-a-match-by-the-lines-around-it.md) says why each line is
searched alone.

#### Code without its comments

A rule about code is often broken by a comment that names what the rule forbids, or satisfied by
one that names what it requires. `regex` searches the whole file, comments included, and
[`comment`](#comment) searches only the comments. `skip: [comments]` makes `regex` search the
code: each comment the lexer finds in the file, its delimiters included, becomes one space for
each of its characters, and its line feeds stay. Every value keeps the line it has in the file,
and the code after a block comment on its line keeps its column, counted in characters. This
rule says that only the modules a list names read a file's bytes, and a `Blob` named in a
comment makes no module a reader:

```yaml
extract:
  readers:
    regex:
      files: ['frontend/src/lib/**/*.ts', 'frontend/src/lib/**/*.tsx']
      pattern: '\b(Uint8Array|ArrayBuffer|ReadableStream|DOMParser|File|Blob)\b'
      skip: [comments]
assert: by_file(readers).all(f, f.endsWith('.d.ts') || f in ['frontend/src/lib/epub.ts', 'frontend/src/lib/zip.ts'])
```

- The lexer is the one [`comment`](#comment) reads with, and the row of its table is the one the
  file's name chooses. `skip` blanks what that lexer reads as a comment, and nothing else. It
  skips each string literal it knows whole, so `"https://example.org"` and `'image/*'` open no
  comment and the code after them is searched.
- Where the lexer misreads a construct, it blanks code too, and a rule with `skip` can then
  hold on a file that holds what it forbids. The constructs are in the list of what the lexer
  does not understand, under [`comment`](#comment). The two most common: JSX or TSX text that
  holds a URL, as in `<p>see http://x</p>; const b = new Blob();`, where the `//` blanks the
  rest of the line, code included; and a shell heredoc, whose body the shell row reads as code,
  so a line of it that starts with `#` is blanked, and an apostrophe in it opens a string that
  swaps strings and comments up to the next quote, so a real comment after it is searched and
  code after a ` #` inside a real string is blanked. Ruby and PHP heredocs read right.
- A comment inside an interpolation's code, as in `` `a ${ /* c */ x }` `` or Kotlin's
  `"${ /* c */ x }"`, is not blanked: the lexer reads the whole string as one span.
- A blanked comment reads as spaces, which `\s`, `.` and `(.*)` match. `(a\s+b)` matches
  across `a /* x */ b`, and `x = (.*)` over `x = 1 // one` returns `1` followed by seven
  spaces, so end a value's group before the comment, as `x = (\S+)` does. A shebang such as
  `#!/bin/bash` is a comment in the shell and Python rows, so it is blanked too.
- A file whose name chooses no row, such as `README.md`, is refused: with `file:` the rule does
  not load, and in a set the rule is unknown when the set reads that file, naming it. Narrow
  `files:` to the files of languages errata lexes. A file in which a comment, a string or a
  quoted name runs to the end of the file makes the rule unknown, as it makes a `comment` rule
  (below).
- `skip` lists `comments` once. An empty list, a value twice, and any other value do not load.
- The pattern, the [context](#the-context-of-a-match) and the [values of another
  extractor](#values-of-another-extractor) all search the blanked file, so a `without:` that
  names a comment, such as `^\s*#`, matches nothing there.
- The lexer reads the file in one pass, linear in its size, before the search, outside the regex
  time limit. Line ends read as LF first, as for any `regex`.

### `text`

A sentence in a README breaks across lines and carries backticks and emphasis, so a `regex` over
the raw file misses `CI runs on node` followed by `` `builder` `` on the next line. The `text`
extractor parses the file as CommonMark and matches `pattern` against its prose: the text of its
paragraphs, headings and list items, spaced as a browser shows it.

| Field | Required | Meaning |
|---|---|---|
| `file` | yes | the Markdown file |
| `pattern` | yes | an RE2 pattern with a capture group, as for `regex`; group 1 is the value |
| `code` | no | `true` reads code blocks, HTML blocks and front matter as well; default `false` |
| `max_bytes` | no | the largest file read (see [Limits](#limits)) |

```yaml
checks:
  - id: ci-runner-agrees
    reason: >
      The README tells contributors which runner builds the project. If it names a runner the
      pipeline no longer uses, people debug the wrong machine.
    scope: repo
    extract:
      readme: {text: {file: README.md, pattern: 'CI runs on node (\w+)'}}
      ci:     {yaml: {file: .gitlab-ci.yml, path: 'build.tags[0]'}}
    agree: [readme, ci]
```

errata builds the prose from the file this way:

- Each paragraph and each heading is one line of the prose, in a list item too, so an item of two
  paragraphs is two lines. The pattern has the `m` flag set, as for `regex`, so `^` and `$` match
  at the start and end of each.
- A line wrap is a space. A tag of inline HTML is a space when a browser starts a line, a cell or
  a rule at it: `address`, `article`, `aside`, `blockquote`, `br`, `caption`, `center`, `dd`,
  `details`, `dialog`, `dir`, `div`, `dl`, `dt`, `fieldset`, `figcaption`, `figure`, `footer`,
  `form`, `h1` to `h6`, `header`, `hgroup`, `hr`, `legend`, `li`, `main`, `menu`, `nav`,
  `noscript`, `ol`, `optgroup`, `option`, `p`, `pre`, `search`, `section`, `summary`, `table`,
  `tbody`, `td`, `tfoot`, `th`, `thead`, `tr` and `ul`, opening or closing, in any case. The
  name must match whole, so a custom element such as `<h1-x>` is inline. Any other tag and a
  comment join the text on either side, so `b<i>uild</i>er` reads `builder` and
  `H<sub>2</sub>O` reads `H2O`.
- A run of spaces, tabs, line feeds, form feeds and carriage returns is one space, and a line of
  prose neither starts nor ends with one.
- Code span backticks, emphasis and strong markers, and link destinations are dropped. A link
  keeps its text, an image its alt text and an autolink its address.
- An HTML block is read as HTML. A line starts one when it starts with a comment, with a block
  tag such as `<div>` or `<p>`, or holds one tag and nothing else. The block runs to the next
  blank line for a tag, and to its end for a comment, a `<script>`, `<pre>`, `<style>` or
  `<textarea>` element, a processing instruction, a declaration or CDATA.
  - A block that a blank line ends, and a `<pre>` or `<textarea>` block, is prose as the `html`
    extractor reads a page ([`html`](#html)): each tag of the elements above
    that a browser starts a line at ends a line of prose, any other tag joins the text around
    it, and a `<pre>` or `<textarea>` keeps its lines. A comment, a `<script>`, a `<style>` and
    a `<template>` inside the block show nothing. An entity stays as written, as in the rest of
    the prose. `<div>\nCI runs on node builder\n</div>` reads `CI runs on node builder`. Each
    block is read alone, so a `<pre>` ends at an end tag of an element the block opened around
    it, such as `<details><pre>log</details>`. An end tag in a `<pre>` of an element the block
    did not open, such as a `</div>` whose `<div>` is in another block, may or may not end the
    pre in a browser, and the file is refused at its line.
  - Of a comment, a `<script>` or `<style>` block, a processing instruction, a declaration and
    CDATA, only the text after the end on its line is prose, as a browser shows it:
    `<!-- marker --> CI runs on node builder` reads `CI runs on node builder`. `<!-->` and
    `<!--->` are whole comments. Tags and comments in that text follow the rule above.

  Until v0.2.5 the first kind was left out of the prose too; a pattern that matched only the
  prose around such a block may now match inside it.
- Fenced and indented code blocks are left out, and so is front matter: a block that starts the
  file (after a UTF-8 byte order mark, if any) with a line of `---` and ends at a line of `---` or
  `...`, or starts and ends with `+++`. Without its closing line it is no front matter.
- With `code: true`, code blocks, HTML blocks and front matter are in, each line as the block
  holds it, without its fences or the markers and indent of the blocks around it.
- A backslash escape and an entity such as `&amp;` stay as written.
- CRLF and lone CR line endings read as LF.
- errata runs no Markdown extensions, so a GitHub table is a paragraph whose rows are joined with
  spaces, pipes and delimiter row included: `runs on \| (\w+)` reads a cell. The `markdown`
  extractor reads a table by its cells ([`markdown`](#markdown)).

The value is the prose's text of group 1: `node *builder*` wrapped over two lines gives
`node builder`. Its line is the line of the file where the match starts.

goldmark, the parser, is quadratic in the file on some shapes of input, such as an unclosed HTML
comment on every line, and nothing outside it can stop it. errata looks at the clock, and counts
what the parse has built, on every call goldmark makes into its parsers, and refuses a file past
any of the bounds under [Limits](#limits). Each refusal makes the rule unknown and names the bound.

### `comment`

Agents put the same facts in code comments as in Markdown: a port in a comment above a constant,
a "keep in step with" note naming another file. The `comment` extractor matches `pattern` against
the comments of one source file. A lexer finds them, driven by a table with one row per language:
it knows each language's comment delimiters and its string literal forms, so `// port 80` inside a
string is no comment. It parses nothing else.

| Field | Required | Meaning |
|---|---|---|
| `file` | yes | the source file |
| `pattern` | yes | an RE2 pattern with a capture group, as for `regex`; group 1 is the value |
| `language` | no | the row of the table to read the file with; default the one the file's name chooses |
| `max_bytes` | no | the largest file read (see [Limits](#limits)) |

```yaml
checks:
  - id: server-port-agrees
    reason: >
      The comment above the listener tells readers which port the server takes. If the chart
      moves the port and the comment stays, the next person configures the old one.
    scope: repo
    extract:
      code:  {comment: {file: internal/server/server.go, pattern: 'listens on port (\d+)'}}
      chart: {yaml: {file: deploy/values.yaml, path: service.port}}
    agree: [code, chart]
```

The file's base name chooses its language, then its longest extension that a row lists, in any
case. A name no row lists, such as `README.md` or `Dockerfile.prod`, is a load error that names
the file; set `language:` to read it as one of the rows. The rows:

| Family | Language | Files | Comments | Strings the lexer skips |
|---|---|---|---|---|
| C-like | `go` | `.go` | `//`, `/* */` | `"..."`, `'.'`, `` `...` `` |
| | `c` | `.c`, `.h` | `//`, `/* */` | `"..."`, `'.'` |
| | `cpp` | `.cc`, `.cpp`, `.cxx`, `.c++`, `.hh`, `.hpp`, `.hxx`, `.h++` | `//`, `/* */` | `"..."`, `'.'`, `R"d(...)d"` |
| | `java` | `.java` | `//`, `/* */` | `"..."`, `"""..."""`, `'.'` |
| | `kotlin` | `.kt`, `.kts` | `//`, `/* */` nested | `"..."`, `"""..."""` (closed by the last three of a run of quotes), `'.'` |
| | `javascript` | `.js`, `.mjs`, `.cjs`, `.jsx` | `//`, `/* */` | `"..."`, `'...'`, `` `...` ``, `/.../` |
| | `typescript` | `.ts`, `.mts`, `.cts`, `.tsx` | `//`, `/* */` | `"..."`, `'...'`, `` `...` ``, `/.../` |
| | `php` | `.php` | `//` and `#` to the line's end or `?>`, `/* */` | `"..."`, `'...'`, `` `...` ``, heredocs `<<<TAG` and `<<<'TAG'`; the text outside `<?php ... ?>` |
| | `groovy` | `.groovy`, `.gradle`, `.gvy` | `//`, `/* */` | `"..."`, `'...'`, `"""..."""`, `'''...'''`, `$/.../$`, `/.../` |
| | `scala` | `.scala`, `.sc`, `.sbt` | `//`, `/* */` nested | `"..."`, `"""..."""` (closed by the last three of a run of quotes), `'.'` |
| | `rust` | `.rs` | `//`, `/* */` nested | `"..."`, `r#"..."#`, `'.'` |
| | `swift` | `.swift` | `//`, `/* */` nested | `"..."`, `"""..."""`, `#"..."#`, `#"""..."""#` |
| | `csharp` | `.cs` | `//`, `/* */` | `"..."`, `@"..."`, `"""..."""`, `'.'` |
| | `css` | `.css` | `/* */` | `"..."`, `'...'` |
| Hash | `python` | `.py`, `.pyi` | `#` | `"..."`, `'...'`, `"""..."""`, `'''...'''`, each with `f`, `rf` or `fr` before it |
| | `shell` | `.sh`, `.bash`, `.zsh`, `.ksh` | `#` at the start of a word | `"..."`, `'...'`, `$'...'`, and `\#` |
| | `ruby` | `.rb`, `.rake`, `.gemspec`, `Rakefile`, `Gemfile` | `#`, `=begin` to `=end` | `"..."`, `'...'`, `` `...` ``, `/.../` over lines, percent literals such as `%q(...)`, `%w[...]` and `%r{...}`, heredocs `<<~TAG`, `<<-TAG` and `<<TAG`; the data after `__END__` |
| | `elixir` | `.ex`, `.exs` | `#` | `"..."`, `'...'`, `"""..."""`, `'''...'''`, sigils such as `~s(...)` and `~S"""..."""` |
| | `perl` | `.pl`, `.pm` | `#` after a blank, `;`, a brace or a parenthesis, POD to `=cut` | `"..."`, `'...'` |
| | `yaml` | `.yaml`, `.yml` | `#` after a blank | `"..."`, `'...'` after a blank, `[`, `{` or `,`; a `\|` or `>` block scalar |
| | `toml` | `.toml` | `#` | `"..."`, `'...'`, `"""..."""`, `'''...'''` |
| | `dockerfile` | `Dockerfile`, `Containerfile`, `.dockerfile` | `#` at the start of a line | none |
| | `makefile` | `Makefile`, `makefile`, `GNUmakefile`, `.mk`, `.mak` | `#` | `"..."`, `'...'`, and `\#` |
| | `hcl` | `.tf`, `.tfvars`, `.hcl` | `#`, `//`, `/* */` | `"..."` |
| | `powershell` | `.ps1`, `.psm1`, `.psd1` | `#` and `<# #>` at a line's start or after a blank or `;`, outside `[...]` | `'...'`, `"..."`, here strings `@'...'@` and `@"..."@`, the braced name `${...}`, and `` `# `` |
| SQL and Lua | `sql` | `.sql` | `--`, `/* */` | `'...'`, PostgreSQL's `E'...'` and `$tag$...$tag$`, and the names `"..."`, `` `...` `` and `[...]` |
| | `lua` | `.lua`, `.rockspec` | `--`, `--[[ ]]` | `"..."`, `'...'`, `[[...]]` |
| HTML and XML | `html` | `.html`, `.htm`, `.xhtml` | `<!-- -->` | attribute values after `=` |
| | `xml` | `.xml`, `.xsd`, `.xsl`, `.xslt`, `.svg`, `.plist`, `.csproj`, `.props`, `.targets`, `.xaml` | `<!-- -->` | attribute values after `=`, `<![CDATA[...]]>` |

A `'.'` is a character literal: one character or one escape, so a Rust lifetime such as `'a`
opens no string. A run of `#`, `=` or quotes in a raw or long string, as in `r##"..."##`,
`[==[...]==]` or C#'s `""""...""""`, must close with the same run. A run longer than 16, in any of them or in a C++ raw string's
delimiter, or a PostgreSQL dollar quote's tag longer than 63 bytes, makes the rule unknown, as a
string that runs to the end of the file does (below). A YAML block scalar's body is
the lines after its `|` or `>` that are blank or indented as far as its first line, or as far as
an indentation indicator such as `|2` says, which must be further than the key or list entry it
belongs to; a `---` or `...` line ends it. A comment on the
line of the `|` itself is part of the scalar and is not read.
A heredoc's body is the lines after the line it opens on, up to a line that holds its tag alone,
after blanks for Ruby's `<<~` and `<<-` and for PHP, whose closer may have code after it, as in
`EOT;`. The rest of the opener's line is code, so a comment there is read, and a second heredoc
opened on the line has its body after the first one's closer. Ruby's `<<` starts a heredoc only
before an upper case letter, `_` or a quote, so `a << b` is a shift. A tag past 63 bytes opens
none, and `arr <<FOO` with no closer line makes the rule unknown, as Ruby reads it after a method
name. A heredoc with no closer, or a comment or string opened after it on its line that runs past
the line's end, makes the rule unknown. An Elixir sigil is `~` and a letter, or several upper case
letters, then a body between parentheses, brackets, braces, angle brackets, quotes, bars or
slashes, or three quotes over lines.
The code inside an interpolation, JavaScript's `` `${...}` ``, Ruby's and Elixir's `#{...}`,
Python's f-string `{...}` (where `{{` is a brace, and a `:` or `!` with no other bracket open and
no `=` after it starts a format spec, which holds no code but its own `{...}` fields, as in
`f"{n:#x}"` and `f"{x:{w}}"`), Kotlin's and Groovy's `${...}`, Scala's in an `s`, `f` or `raw`
string, where a backslash before `$` escapes nothing, so `raw"\${x}"` is a backslash and code, Swift's
`\(...)` and in a raw string a backslash, the string's own run of `#` and a parenthesis, as
`\##(...)` in `##"..."##`, where `\#(` is text, and PHP's `{$...}` and `${...}`, is read as the language's code, up to the
bracket that closes it, at any depth up to 256: a string or a comment inside it is one, and its
quote does not close the string around it. Code that never closes makes the rule unknown, as a
string that runs to the end of the file does, and so does a heredoc whose code closes past its
closer's line. No other language writes a format spec inside its interpolation. A Scala string
with another prefix, a custom interpolator such as `sql"..."`, is read as a plain string whose
`${...}` is code the reader does not read (see `literal`). In an `s`, `f` or `raw` string `$$` is a
dollar and opens no code, so the string `s"$${"` ends at its second quote. Python's raw f-string, `rf"..."`, and
Scala's `raw"..."` decode no escape: `rf"a\\d"` is `a\\d`. A regular expression `/.../` opens only where a value starts, after `=`, `(`, `,`, `:`,
`[`, `!`, `&`, `|`, `?`, `{`, `;` or `~`, or a word such as `return`, `case` or `typeof`, past the
blanks and line ends before it, or at the start of the file. In Ruby and Groovy it opens after an
operator too, after `if`, `unless`, `when`, `and`, `or` and the other words a value follows, and at
the start of a line that no backslash joins to the line before, since a line end ends the statement
there, but not straight after the `:` of a symbol or the `?` of a character, as in `:/` and `?/`.
After a word that may name a method or a variable, `p`, `puts`, `print` or `assert`, it opens only
with a blank before it and none after it, as Ruby decides it: `p /x/` is a regex and `p / 2` a
division; Ruby's percent literals follow the same rule. A `/`
in its `[...]` closes nothing; anywhere else `/` divides, so a division
continued on the next line, as in `(1\n  / 2)`, stays one. Ruby's and Groovy's may run over lines,
as one written with Ruby's `x` flag does; JavaScript's ends at its line. In a Python f-string a
backslash takes no brace: `rf'\{{'` is a backslash and a brace. Ruby's percent literals, `%` or
`%` and one of `q`, `Q`, `r`, `w`, `W`, `i`, `I`, `s`, then a body between brackets, which nest, or
between `|`, `!` or `/`, open where a value starts; a `%` after a value is the operator. A PHP file's text before its first
`<?php`, `<?=` or `<?` and a blank, and from each `?>` to the next of them, is not code: a URL or
an apostrophe in its HTML opens no comment and no string, and `<?xml` stays text, as it does in PHP
with `short_open_tag` off. Ruby's `__END__` alone on a line makes the rest of the file data,
which neither the comment nor the literal extractor reads.
PowerShell decides where a token starts by how it is parsing the line, which errata does not
follow. So a `#` or `<#` starts a comment only at a line's start, or after a space, a tab, a
lone CR or a `;`, none of them escaped by a backtick, and only where the innermost bracket open
in code is not a `[`. A line comment ends at a LF or at a lone CR. Its block comment ends at the
first `#>` and does not nest. A `#` or `<#` anywhere else, as in `a#b`, `$x#c`, `a$(1)#c`,
`if (1) {}.<#`, `$o.<#c#>M` or `` a` #c ``, may be part of a word or a comment depending on how
PowerShell parses the line, so it makes the rule unknown, even where PowerShell would read a
comment. Inside `[...]` PowerShell reads a type literal's assembly name byte for byte, so in
`[string, <#c]` the `<#` is part of the name; a comment whose innermost open bracket is a `[`
makes the rule unknown, in an index such as `$a[0 #c` too. One inside `(...)`, `{...}`,
`@(...)` or `$(...)` is read, even within a `[...]`, as in `[Parameter(Mandatory, #c`. Past a
`,` inside `[...]`, up to its `]`, any quote, `${` or comment's opener makes the rule unknown,
since `a'b` in `[string, a'b]` is an assembly name to PowerShell; `$a[0, 'b']` makes it unknown
too. A bracket inside a string or a comment counts for none of this.
A single quoted string writes a quote as `''`, and a double quoted one writes it as `""` or
`` `" ``; its `$(...)` is code. Inside it, and inside a double quoted here string, `${` opens a
braced name, as PowerShell reads `"${a"b}"` as the variable `a"b`: the name ends at the first `}`
no backtick takes, and a quote or a comment's opener inside it opens nothing. A line end inside
that name makes the rule unknown. PowerShell reads `$$` before a `{` as a variable, so `$${` in a
double quoted string or here string makes the rule unknown; `` `$${ `` is a `$` and a braced name.
A here string's opener `@'` or `@"` ends its line,
after blanks at most, and its closer `'@` or `"@` starts a line with no blank before it; text
after the opener, or a here string with no closer, makes the rule unknown. The opener opens a
here string only at a line's start, or after a blank, a lone CR, `;`, `(`, `{`, `,` or `&`, none
of them escaped by a backtick. Anywhere else, as in `a@'`, `a=@'` or `a$(1)@'`, PowerShell may
read a word and a single quoted string, so it makes the rule unknown, even where PowerShell
would read a here string, as in `$y=@'`. PowerShell reads the
typographic quotes `‘ ’ ‚ ‛` as `'` and `“ ” „` as `"`. The lexer opens a string at one and closes
it at the ASCII quote, and a typographic quote of the string's own kind inside its body, where
PowerShell may end it, makes the rule unknown. After a word whose value is `--%`, PowerShell
passes the rest of the line on untouched. It builds that value without the word's backticks and
empty strings, so `` --`% ``, `` `--% `` and `--''%` stop parsing too. A dash, any of
PowerShell's dashes, followed by `%` past backticks and empty strings makes the rule unknown, as
in `-%` and `` a-`% ``, which do not stop parsing. A quoted `'--%'` or `"--%"` is a string.
PowerShell adds a quoted part's text to the word as well, so `--'%'` and `-"-"%` stop parsing,
and a string of any kind straight after a dash makes the rule unknown, as in `--'a'%`.
Markdown's HTML comments are read by Markdown's own extractor, not this one.

errata builds the text the pattern searches this way:

- Each comment is its body, without its delimiters: `// port 80` reads ` port 80`, and a block
  comment keeps its lines as written, a leading `*` on each included.
- The comments follow one another in the file's order with a line feed between two, so `\n` or
  `(?s)` in a pattern can match from one comment into the next, as a comment wrapped over
  several `//` lines needs. The `m` flag is set, as for `regex`.
- CRLF and lone CR line endings read as LF.

The value is group 1's text; its line is the file's line where the match starts.

A comment or string that never meets its closer and runs to the end of the file makes the rule
unknown. No file its compiler accepts ends that way, so it means the lexer lost its place, and from
there it could read code as comment. The message names the line where the comment or string
opened: `a.js: line 2: a comment opens here and runs to the end of the file, so the lexer lost its
place ...`. Set the rule aside for that file, or move the construct below.

The lexer reads one language at a time and does not understand these. Where one holds a quote or
a comment's opener, a match can be wrong, or the rule unknown as above:

- A shell heredoc, a Ruby `?"` or percent literal with a delimiter other than a bracket, `|`, `!`
  or `/` (`%q^...^`), a Perl `q(...)`, `qw(...)` or regex, Perl's
  variables `$"` and `$'`, a regular expression after a value's end, such as `if (x) /re/`, which
  reads as a division, an HCL heredoc: their
  text is read as code. A `#` or `//` inside one reads as a comment. A quote inside one opens a
  string, and shell, Ruby and Perl strings run over lines, so strings and comments change places
  up to the next quote: a real comment there is missed and a `#` inside a string is matched. An
  apostrophe in a heredoc's usage text is enough. When no later quote closes the string, the rule
  is unknown.
- Code inside a string of C#'s `$"{...}"`, HCL's `${...}` or a shell `"$(...)"`: the string is
  skipped up to the first quote of its own kind. A quote of that kind inside the code ends the
  string there, and what follows reads as code: in `$"{d["// k"]}"` the text ` k"]}"` is a
  comment. The rows above that interpolate read their code, as said before this list.
- JSX and TSX text between tags is read as code: a `//` in it, as in a URL, starts a comment, and
  an apostrophe, as in `Don't`, opens a string to the end of its line, which hides a comment there.
  The literal extractor refuses such a file, since that string ends unclosed. A JSX comment written
  `{/* ... */}` reads right.
- A line comment continued with a backslash at the end of the line, as C allows: the next line
  is code.
- Groovy's slashy string `/.../`, which reads as code, so a `//` in it is a comment; Elixir's
  character `?"`, which opens a string; and PHP's attribute `#[...]`, which reads as a comment to
  the end of its line.
- SQL dialects: MySQL's backslash escape in `'...'` and its `#` comments are not read, so
  `'it\'s -- no'` ends at `\'` and `-- no` reads as a comment. A block comment never nests, though
  PostgreSQL nests them. A block comment nests in Kotlin, Rust and Swift.
- A YAML plain scalar with a quote after a blank, such as `a: x 'y # z`, reads the quote as a
  string's start. In a Makefile, make ends a variable's value at `#` even inside quotes, and the
  lexer reads the quotes as a string.
- The content of a `<script>` or `<style>` element is read as HTML: a `//` comment there is not
  read, and a `<!--` in a JavaScript string there is.
- Another language embedded in a string of the file, such as SQL in a Go string: the string is
  skipped, so its comments are not read. A YAML block scalar is a string, so a shell comment in a
  CI step's `run: |` is not read either.

The lexer is one pass over the file: every fence is at most 16 bytes, or 63 for a dollar quote's
tag, whose bytes start no other fence, so each byte is looked at a bounded number of times. The search has the time limit of `regex`.

### `literal`

Configuration is often a program: a Django `settings.py`, a Laravel `config/app.php`, a
`vite.config.ts`, a Gradle build, a `Package.swift`, an Elixir `config.exs`. The `literal`
extractor reads the values such a file writes as literal data, without running it, without an
interpreter and without importing anything ([ADR
0002](adr/0002-errata-reads-configuration-and-never-runs-it.md)). It reads the file into a tree
and selects from it with the [path](#paths) `yaml`, `json` and `toml` use.

| Field | Required | Meaning |
|---|---|---|
| `file` | yes | the source file |
| `path` | yes | the path of the value in the file's literal data (see [Paths](#paths)) |
| `language` | no | the language to read the file as; default the one the file's name chooses |
| `max_bytes` | no | the largest file read (see [Limits](#limits)) |

```yaml
checks:
  - id: db-port-agrees
    reason: >
      Django connects to the port its settings name, and the chart opens the port the database
      listens on. When they differ, the app starts and every request fails to connect.
    scope: repo
    extract:
      settings: {literal: {file: app/settings.py, path: DATABASES.default.PORT}}
      chart:    {yaml: {file: deploy/values.yaml, path: postgresql.port}}
    agree: [settings, chart]
```

It reads Python, Ruby, JavaScript, TypeScript, PHP, Groovy, Kotlin, Scala, Swift, Elixir, Lua and PowerShell,
each through its row of the [comment](#comment) extractor's lexer table, which knows its comments
and string forms and how the language spells literal data. One grammar serves them all, so a
language is one row of the table.

**The tree.** The statements at the top of the file make a mapping:

- `name = value` sets the key `name`; a declaration word before it is left out (`const`, `let`,
  `var`, `export`, `val`, `local`, `def` and the like), and so is a type after a `:` (`X: int = 1`,
  `val v: String = "a"`). Scala's `:=` assigns as `=` does, for an sbt build, and PHP's `$` is
  not part of the name. `a.b.c = value` sets `c` in the mapping `a.b`, as a gemspec's
  `s.version = "1.0"` does. A name assigned twice at the top takes its last value.
- A call `name(...)`, or a call without parentheses in Ruby, Groovy, Elixir and Lua
  (`gem "rails"`, `implementation 'g:a:1'`, `config :app, port: 4000`), adds the call to the list
  under `name`, so `gem[*]` is every gem. A call is a mapping from each keyword argument's name, and
  from each positional argument's place counted from 0, to the argument:
  `setup(name="a", version="1.0")` is read with `setup[0].version`, and `gem "rails", "~> 7.1"`
  with `gem[0]['1']`. A place is a key, so it takes quotes: `['0']`, never `.0`.
- `return value` in PHP and Lua sets the key `return`, so a Laravel config file's
  `return ['name' => 'x']` is read with `return.name`. JavaScript's `export default value` sets
  `default`, and `module.exports = value` sets `module.exports`.

A value is a string, a number as the file wrote it (`0x1F`, `1_000`, `-2.5`), a boolean, a null
(`None`, `nil`, `null`, `undefined`, as the file wrote it), a list, a mapping, a call, or in Ruby
and Elixir a symbol, read as its name (`:app` is `app`), and in Elixir an alias such as
`MyApp.Repo`. Lists and mappings are each language's: `[...]`, `{...}`, a Python tuple, PHP's
`array(...)`, Elixir's `%{...}` and keyword lists, Lua's tables, Groovy's and Swift's `[a: 1]` and
`[:]`. A string is its text with its escapes decoded, Python's adjacent strings and Ruby's joined.
Each language decodes its own escapes: `\n`, `\t`, the quotes and the others it lists, `\x`, and
`\u` in the forms it writes (four digits, or braces in JavaScript, Ruby, PHP, Swift, Elixir and Lua).
An escape the language does not decode makes the string not literal, below.
A heredoc, a Swift or Elixir `"""` string, or PHP's heredoc takes off the indentation the language
takes off; Ruby's `<<~` takes off the indentation its lines share.

**Values a program computes.** Anything else is a value marked not literal, with the text the file
wrote (see [Values a file only computes](#values-a-file-only-computes)): a reference to a name, an
operator (`"v" + VERSION`, `1 if DEBUG else 2`), a method called on a value (`"""a""".trimIndent()`;
Ruby's `.freeze` straight after a string literal is the one exception: `"1.2.3".freeze` is the
string `1.2.3`, since it returns the string it is called on, while `"1.2".dup` and
`"1.2".freeze.upcase` are not literal),
a string with code inside it (`f"{x}"`, `"#{x}"`, `` `${x}` ``, `"$x"`, `"\(x)"`; in Scala `${x}` in
any string, since the lexer does not see its `s` prefix, but not after `$$`, which is a dollar in
an `s`, `f` or `raw` string, so `s"$${x}"` is `${x}`), a Scala `f` string, whose `%` formats, a string with an escape the language does
not decode as errata does (an octal escape, `\x` past ASCII, which is a character in Python and a
byte in Ruby, one the language keeps as written, such as Python's `\d` and `\e`, one it reads as
the letter alone, such as JavaScript's `\a`, and `\u` in a Python bytes literal), a command in
backquotes, a regular expression or another sigil that is no string, Ruby's `%w`, `%i`, `%s` and
`%r` literals, a call with an argument that
is not literal, a mapping that names a key twice, a key that is a variable, and a list that mixes
items and entries. A call with literal arguments is the call's data, never what it returns:
`env('APP_NAME', 'Laravel')` is a mapping whose `['1']` is `Laravel`. A path that selects a call or
a list is an error, as it is for `yaml`. A filter that would compare a value marked not literal
makes the rule unknown, and a filter that only tests that a key exists reads it. A path that steps
past a value marked not literal refuses, as `LIST[*]` does where a later line appends to `LIST`:
the program may give the value a key or an item the file does not write.

A name the file changes after it assigns it is marked not literal too, since the text it wrote is
not the value it ends with: assigned again inside a block, a function or a condition; assigned
through an element or a member (`D['k'] = 1`, `A.b = 1`); in a list of names one assignment sets,
bare as `A, B = 1, 2`, `A, *B = 1, 2` and Ruby's `A, = 1`, or in brackets as Python's `[A, B] =`
and `(A, B) =`, JavaScript's `[A, B] =` and `({A, B} = o)`, PHP's `[$a, $b] =` and
`list($a, $b) =`, Groovy's and Swift's `(A, B) =`, and Elixir's `{a, b} =` and `[a, b] =`; with
`++` or `--` before it, after it or before a bracket around it (`++(A)`), or with an operator
such as `+=` or Ruby's `<<`; a method called on it (`APPS.append('x')`), and in Ruby, Groovy,
Elixir and Lua, which call without parentheses, any member of it (`LIST.push 'b'`); handed first
to a function that changes it, which only Lua names (`table.insert(deps, 'b')`, `table.remove`,
`table.sort`, `rawset`); bound again by a word such as `def`, `for`, `import` or Python's `case`;
and in Python, every name a `from m import *` after it could replace. Reading the name elsewhere
changes nothing.
The reader reads the code inside a string too: PowerShell's `"$(...)"`, Ruby's and Elixir's
`"#{...}"`, Python's `f"{...}"` with the code in its format spec, JavaScript's and TypeScript's
`` `${...}` ``, and the `${...}` of Kotlin, Groovy, Scala and PHP and Swift's `\(...)`. A piece
that assigns (`=`, `+=`, `:=` and the other assignments), that holds `++` or `--`, or in
PowerShell that holds `&`, a dot source or any command the next paragraphs name, marks every name
assigned before its statement not literal, since the reader does not follow which name it
changes: `"Step $($step++)"` and `f"{(B := 2)}"` do so. So does a Scala string that a word other
than `s`, `f` or `raw` processes and that holds `${`, as `sql"... ${n += 1}"`, and a Ruby or Elixir
piece that ends in a character literal of its closer, as `"#{?}; x += 1}"`, whose code goes on past
the `}`. A piece marks what the same code outside a string marks: `"#{L.push 'b'}"`,
`f"{L.append('b')}"` and `` `${L.push('b')}` `` mark `L`, as the call does on a line of its own. A
piece that only reads, as `"v $($v.Major)"` or `f"{B:>4}"`, changes nothing. Strings whose code
nests so deep that reading it would take more than twice the file's bytes make the rule unknown.
A statement at the top that may end the run marks every name assigned after it not literal, since
the run may never get there, and a name assigned before it keeps its value. Such a statement holds,
anywhere in it, `exit` in Python, Ruby, PHP and PowerShell; `throw` in JavaScript, TypeScript, PHP,
Groovy, Ruby and PowerShell; `raise` in Python and Ruby; or Python's `quit`, `assert`, `sys.exit`
and `os._exit`, Ruby's `exit!`, `abort`, `fail`, `Kernel.exit` and `Process.exit`, JavaScript's
`process.exit`, PHP's `die`, Groovy's `System.exit`, Lua's `error` and `os.exit`, or PowerShell's
`break`, `continue` and `[Environment]::Exit`. Outside PowerShell such a word counts only at its
statement's own level, outside any bracket or block, or in a statement a condition, a loop or a
handler rules, and none in a statement that starts with `def`, `function`, `fun`, `sub` or `fn`:
so `x or sys.exit()`, `$c or die();` and `if x: sys.exit(0)` count, while a helper that raises,
`def need(n): raise E`, a Rakefile's `task :t do raise 'no' end` and a callback's
`() => { process.exit(1) }` leave the names after them literal. This assumes that whatever loads
the file does not catch what the word raises, as the reader assumes for any call that raises: a
run the word ends then hands the loader no name. A loader that catches gets the names set before
the word and reads them where the file goes on to change them: Ruby's
`begin; load f; rescue SystemExit; end`, Python's `exec` under `except SystemExit`, JavaScript's
`vm.runInContext` inside a `try` and Lua's `pcall(dofile, f)` do. In PowerShell a file that dot sources the file keeps
what it set before the word, so the word counts anywhere in a statement at the top:
`Write-Output $(exit)`, `"$(exit)"` and `1 | ForEach-Object { break }` count, and since the reader does not
follow a call, a word in a function's body counts where the function is written, whether or not
the file calls it. A method's body in a class ends nothing, so a method that exits and is called
later leaves the names after the call literal, a case the reader does not see. `return` counts where it starts a statement at the
top, in Ruby, JavaScript, TypeScript, PHP, Groovy, Lua and PowerShell, or inside a statement at the
top that a condition, a loop or a handler rules, such as `if`, `while`, `try` or `catch`, as
`if ($c) { return }` and `$y = if ($c) { return }` do; in PowerShell `& { ... }` and `. { ... }`
are ruled too. A `return` in a function's body ends only the function, so it keeps the names after
it literal. In PowerShell a bare `break` or `continue` inside a statement that starts with
`foreach`, `for`, `while`, `do` or `switch`, past a label such as `:outer`, leaves only that
statement and counts nowhere, when every block around it is one a control opens, as
`foreach ($i in $l) { if ($c) { break } }`; one with a label after it, `break outer`, or one in a
block that runs later, `foreach ($i in $l) { $sb = { break } }`, counts. A control's word rules a
block only where a statement or an expression starts: first on its line, after a label, `=`, an
opening bracket, `;` or a `}` that closes a block. Elsewhere it is an argument, as the `while` of
`Write-Output while { break }` or of `Write-Output {} while { break }`, and the block after it is a
value whose `break` counts.
The reader cannot tell a mutating method from one that only reads, so `NAME.upper()` marks `NAME`
too. It does not watch a name handed to any other function: `register(APPS)` leaves `APPS` as the
file wrote it, though the function may change it.

**What it does not read.** It reads the top of the file only: a statement inside a function, a
class, a module or any block is not a value, though an assignment there makes the name it assigns
not literal. A Ruby gemspec's `Gem::Specification.new do |s| ... end`, an Elixir `defmodule`, a
Gradle `android { ... }` block and a Python class body hold no values the reader reads. A
statement it does not know, such as `if`, `def` or `import`, is skipped. In Python a statement that
starts its line further in than the first column is part of a block; one after a `;` is read with
the statement before it. Ruby's `__END__` alone on a line ends the code: the data after it is not
read. A PHP file's text outside `<?php` (or `<?=`, or `<?` and a blank) and `?>` is not code; a file that holds
more than blanks there makes the rule unknown, since its code is not all it says. A `//` or `#`
comment ends at `?>`, as PHP ends it.

It reads the string forms the [comment](#comment) extractor's lexer knows, the code inside an
interpolation and regular expressions where a value starts included. The constructs the lexer does
not understand there can hide a value, make the rule unknown, or make the reader take a string's
text for code: Ruby's `?"` and a percent literal with any other delimiter, Elixir's `?"`, a
regular expression after a value's end, such as `)`, or after JavaScript's `of` in a `for (x of
/re/...)`, each of which reads as a division, and JSX text with an apostrophe. In Ruby and Groovy, whose regular expressions run over lines, such a construct can
also hide the lines up to the next `/`, which a `/` the lexer takes for an opener reads as a
regular expression. A block that never ends, a bracket that never
closes or closes another, a string that runs to the end of the file, one that ends unclosed at its
line's end (as one does whose line Lua's `\z` runs on), and code in an interpolation that never
closes make the rule unknown, and the message names the line: `settings.py: line 4: a bracket
opens here and never closes, so the literal reader lost its place ...`. Ruby's `if`, `unless`,
`while` and `until` after a value are modifiers and open no block.

**PowerShell.** `$name = value` sets the key `name`, and `${name} = value` does too; a braced name
with a backtick in it makes the rule unknown. Names and words fold the case of ASCII's letters, as
PowerShell's do: `$Port` and `$port` are one key, spelt as the file first writes it. A name written
with a letter past ASCII is not literal, nor is one whose key the file first spelt so, since
PowerShell folds those letters as Go does not (`$ſ` and `$s` are two names). A name with a scope
or a drive, `$script:a`, `${env:Path}`, sets no key, and makes the name after its colon not
literal. The names PowerShell sets itself, such as `$Matches`, `$LASTEXITCODE`, `$_` and `$args`,
are never literal. A single quoted string is its text
with `''` read as one quote. A double quoted or `@"` string decodes `""` and the backtick escapes
Windows PowerShell 5.1 and PowerShell 7 share: `` `0 `a `b `f `n `r `t `v ``, and a backtick before
a quote, `$`, `#`, `/`, `\` or another backtick. `` `e `` and `` `u{...} ``, which 5.1 does not read,
and any other escape make the string not literal. So does a `$` before anything but a blank or the
string's end, since PowerShell reads `$x`, `$?`, `$(...)` and `${...}` there. A here string keeps its
line ends as written, CRLF included. A number is literal when it is decimal and within a double's range: `010`, `0x10`, `1kb`
and `1e400` are not literal, nor are `$true`, `$false`, `$null`, a hashtable `@{...}`, an array or a
`[type]` cast. `f('a', 'b')` passes one array to the command `f`, so the reader reads no call. A
statement that starts with a word without a `$` is a command, so `Port = 8080` sets nothing, nor
does a `=` that starts a line. A line that starts with `|`, `||` or `&&` goes on with the
pipeline before it, as PowerShell 7 reads it, so `$x = 'a'` then `| ForEach-Object {...}` is not
literal. A name in a list an assignment sets, `$a, $b = 1, 2`, is not literal, and neither is any
name assigned before a dot source, `. ./more.ps1` at the top or in any block, which runs in the
file's own scope. A dot glued to a variable, a string or a block sources it too: `.$f`,
`."./more.ps1"`, `.{ ... }`; a dot glued to a path, `./more.ps1`, runs the file in a scope of its
own and changes nothing. Nor is any name assigned before a statement that holds one of the variable
cmdlets, `Set-Variable`, `New-Variable`, `Clear-Variable`, `Remove-Variable` or their aliases
`sv`, `nv`, `clv`, `rv`, or one of the common parameters that set a variable, `-OutVariable`,
`-ErrorVariable`, `-WarningVariable`, `-InformationVariable`, `-PipelineVariable` and their
aliases and prefixes, or a word or a string that starts with the variable drive, `variable:`, as
`Set-Item variable:a 1` and `New-Item -Path 'Variable:b'` write: any of them may set any name. So
may `Get-Variable` and `gv`, as `(Get-Variable a).Value = 1` does, a session state's
`PSVariable`, as `$ExecutionContext.SessionState.PSVariable.Set('a', 1)`, `Tee-Object -Variable`,
and `Invoke-Command -NoNewScope`. The drive must stand in the statement that sets, so an item
cmdlet, such as `Set-Item`, `New-Item`, `Get-Item`, `Get-ChildItem`, `Remove-Item` or
`Set-Content`, may set any name when its statement holds anything but plain words, strings,
numbers and the marks of a path or a parameter (`Set-Item $p 1`, a string with a `$`, a backtick
or a wildcard), and when `Set-Location`, `Push-Location` or an alias of either stands anywhere
before it in the file. So may a reference, `[ref]$a` or a `PSReference`, wherever it travels, and
the call operator `&` before a string that names a command or a script file, as
`& 'Set-Variable' a 1` or `& "$d/build.ps1"`: `& git status`, `& { ... }`, `2>&1` and a job's
trailing `&` set none. A name the file computes may be any command, an alias cmdlet among them, so
it makes every name of the file not literal: `&` or a dot source before anything but a bare word
(no `$`, quote, backtick or wildcard in it), a block or such a string, as `& $exe`, `. $f`,
`& ('Set-Ali'+'as')`, `& "Set-Al$('ias')"`, `& Set$v` or `& Set-'Variable'`. A string names a
script file when its text ends in `.ps1` or `.psm1` and nothing is glued after it: pwsh 7.7
resolves no such name to a cmdlet, an alias or a function the file does not define, while it
resolves `"$m\Set-Alias"` and a module's path before `\Set-Alias` to the cmdlet. So does
`Get-Command` or `gcm` with anything but a plain argument after it in its command, as
`Get-Command $n`; `ForEach-Object`, or `%` or `foreach` after a `|`, and the `.ForEach(` and
`.Where(` members, with anything but a plain argument or a block in their own arguments, as
`$l | % ('Invoke'+'Script')`, `ForEach-Object -MemberName $n` or `.ForEach($n)`, since they call
the member a name gives; and an item cmdlet that writes, `Set-Item`, `New-Item`, `Copy-Item`,
`Rename-Item`, `Set-Content` or an alias of one, where the paragraph above has an item cmdlet set
any name: `Set-Item ('ali'+'as:s') Set-Variable` defines an alias, and so does `New-Item s` after
`Set-Location ('ali'+'as:')`. Without `&`, a word with a string
glued after it or a backtick inside it, as `Set-Var'iable' a 1` or ``Set-Var`iable a 1``, names a
command the reader cannot read as written, which may be any of the commands below, and makes every
name of the file not literal; a backtick that ends its line only continues it. Any of these inside a block or a function's body, which may run after any
statement, as `$sb = { Set-Variable a 1 }` run later by `1 | ForEach-Object $sb`, makes every name
of the file not literal. So does any of these anywhere in the file: an alias the file defines,
with `Set-Alias`, `New-Alias`, `Import-Alias`, `sal`, `nal`, `ipal` or on the `alias:` drive,
`$alias:s` and `${alias:s}` among them; a drive the file makes, with `New-PSDrive`, `ndr`,
`mount` or a session state's `Drive` member, which may serve the alias, the function or the
variable provider under any name, as `ndr v Variable ''` then `Set-Item v:x b` does; a function the `function:` drive defines, as
`$function:s = '...'` or `Set-Item function:s '...'`; a script block made from a string, by
`[scriptblock]::Create`, `NewScriptBlock`, a parser's `GetScriptBlock()` or a static `Create`
reached through any value, as `$sb::Create(...)` or `{}::'Create'(...)` (so
`[IO.File]::Create` counts too); `Invoke-Expression` and `iex`; `$PSDefaultParameterValues`, the
variable in any scope or its name, since a default it gives, as `'*:OutVariable' = 'x'`, makes
every later command set a variable; and code that reaches the engine
by reflection, by a member it names at run time or by code it compiles. Reflection counts by
what the reader lets through rather than by a list of the ways to the engine. A method called
counts unless its name is one of a short list of pure members: `ToString`, `Equals`, the string
members (`Trim`, `TrimStart`, `TrimEnd`, `Split`, `Replace`, `Contains`, `StartsWith`,
`EndsWith`, `Substring`, `ToLower`, `ToUpper` and their invariant forms, `IndexOf`,
`LastIndexOf`, `PadLeft`, `PadRight`, `Join`, `Format`, `IsNullOrEmpty`, `IsNullOrWhiteSpace`),
the collection members `Add`, `Insert`, `Clear`, `ContainsKey`, `Clone`, `ToArray` and
`GetEnumerator`, and `ForEach` and `Where`. So `.GetType()`, `$m.CreateDelegate(...)`,
`.Set('x', 'b')` and `.Remove('x')` count, and so does a block in place of the paren, as
`$l.ConvertAll{ $_ }`. The reader takes the member's name past blanks and a backtick that ends
its line, as pwsh does, so `{}. GetType()` counts too; a comment there makes the rule unknown. A
static member counts unless a type literal of a pure type stands before it and the member is
one of that type's pure members: the ones that parse, convert, compute or name a constant, and
`new`, on `string`, `char`, `byte`, the integer and floating point types, `decimal`, `bool`,
`math`, `convert`, `datetime`, `timespan`, `regex`, `guid`, `version`, `IO.Path`,
`Text.Encoding` and `StringComparison`, with or without `System.`. So `[Math]::Round(1.5)` and
`[IO.Path]::Combine(...)` keep their reads, while `[string]::Create`, `[regex]::Replace`,
`[array]::ConvertAll`, `[Environment]::FailFast`, `[delegate]::CreateDelegate`,
`[AppDomain]::CurrentDomain`, `[Collections.Generic.List[string]]::new()` and `$t::Join(...)`
count, and so does a type literal's member on a type off the list, as `[AppDomain].Assembly`.
The `PSObject` member counts, since it reaches members by strings. The member a name gives to
`ForEach-Object`, to `%` or `foreach` after a `|`, or to `.ForEach(` is held to the same list,
so `% Set x b`, `.ForEach('GetType')` and `$l | % Name` count: the reader cannot tell a
property from a method there. `Select-Object` and `Group-Object` with anything but plain names,
blocks and calculated properties whose parts are plain or blocks count, as
`Group-Object ('PSVar'+'iable')`, `Select-Object @{n='p';e=$n}`, `Select-Object *` or a
splat, `Select-Object @p`; so does `-ExpandProperty` (any prefix from `-exp`) with anything but
a plain name, a wildcard among them, as `-ExpandProperty PSVar*`. A pure member or a pure
type's static member hands back no engine object and looks up no type by name, and a static
one takes no delegate. A pure member's name may name another type's member that takes a
delegate, which a file can give as a method group, `$o.M`, with no call written. Two do: a
regex's `Replace` takes a `MatchEvaluator`, and no engine method takes a `Match`; a `List<T>`'s
`ForEach` takes an `Action<T>`, which a session state's `PSVariable.Remove` fits, so `.ForEach(`
is held to the lookup rule above, with its name in quotes too: `.'ForEach'([Action[string]]$v.Remove)`
and `."ForEach"($n)` count. `Add-Member` and `Update-TypeData` with anything but plain arguments
or blocks count too, since an `AliasProperty` whose `-Value` the file computes, as
`('PSVar'+'iable')`, reads any property under a name the reader cannot follow.
Beside that, a member or a string that holds `invoke` in any
case, or a word that does given to `ForEach-Object` or `%`, counts, as `.Invoke(`, `.DynamicInvoke(`,
`.InvokeScript(`, `$ExecutionContext.InvokeProvider` or `$m | % Invoke`, since the file runs a
method found by reflection, a delegate or a nested pipeline with one of them; so do a `.` or a `::` before a
variable, a bracket or a string that is not plain, as `$o.$n()`, `$h.$k`, `{}::$m(...)` or
`$o.('Invoke'+'Script')()`, a member the file names at run time; and `Add-Type` with anything but
`-AssemblyName` and plain names after it, as `Add-Type -TypeDefinition $c` or `Add-Type -Path
./c.dll`, whose code runs as the file's. A command word is no member, so `Invoke-WebRequest $u`
and `Get-Command Invoke-Build` count for none of it. A runspace made with
`[powershell]::Create('CurrentRunspace')`, whose `AddCommand` runs in the file's runspace, counts
through its static `Create`. A string
that names one counts, as `& 'Set-Alias' s sv` or `([type]'ScriptBlock')::Create(...)` do. A type
constraint does not: `[scriptblock]$a` and `param([scriptblock[]] $a)` make no block from a string,
while `$t = [scriptblock]` still counts, since `$t::Create` may follow. Each may run code the
reader cannot see after any statement. A dot with a blank after it sources whatever
stands before it, as `$y =. ./more.ps1` or `1 |. ./more.ps1`; a dot glued to a variable, a string
or a bracket after it sources unless a name, a string, a number or a closing bracket stands glued
before it, so `{. ./more.ps1}`, `$(. ./more.ps1)`, `.(Join-Path $d more.ps1)` and `$y =.$f`
source and `$x.y`, `$h.$k` and `@{}.$k` are members. A `}` that closes a control's or a
function's block ends no value, so `if ($c) {}.$f` and `function g {}.$f` source, while
`$sb = {}.$f` is a member. The reader assumes that no code outside the file defines an alias or
a function the file then calls, as it assumes `register(APPS)` leaves `APPS` as the file wrote it.
A file that breaks the assumption reads wrong: one whose alias a dot sourced file, a script file it
calls or a module defines, as `. ./defs.ps1`, `& "$PSScriptRoot\defs.ps1"` or
`Import-Module ./m.psm1`, a script the file itself writes as it runs and then sources among them,
as `Set-Content m.ps1 'Set-Alias s sv'` then `. ./m.ps1`; or the profile or the caller, before it
ran the file. There `s x 'b'` reads as a command that sets nothing, and `$x` keeps the value the file
wrote though the run ends with another.

The read is one pass over the file, under the node limit and the depth limit of `toml` (see
[Limits](#limits)): a dotted name of more than 1000 parts is refused as a bracket nested that deep
is. Setting a name again costs as setting it the first time, so a file that reassigns one name
many times reads in time linear in its size.

### `code`

A version constant in `version.go`, `__version__` in `__init__.py`, a default port in `main.go` or
`constants.ts` state the same fact the docs, the manifests and the CI files repeat. The `code`
extractor reads the value one name of a source file has, without compiling or running the program
([ADR 0002](adr/0002-errata-reads-configuration-and-never-runs-it.md)), and returns it as one value
at the line the value is written on.

| Field | Required | Meaning |
|---|---|---|
| `file` | yes | the source file |
| `name` | one of `name` and `const` | the name whose value to read: a top level name such as `__version__`, or a class's member as `Config.PORT` |
| `const` | one of `name` and `const` | a name as `name` takes it, which the file must declare a constant |
| `language` | no | the language to read the file as; default the one the file's name chooses |
| `max_bytes` | no | the largest file read (see [Limits](#limits)) |

```yaml
checks:
  - id: port-agrees
    reason: >
      The server listens on its default port unless told otherwise, and the chart routes traffic
      to the port it names. When they differ, every request reaches a port nothing listens on.
    scope: repo
    extract:
      server: {code: {file: internal/server/server.go, const: DefaultPort}}
      chart:  {yaml: {file: deploy/values.yaml, path: service.port}}
    agree: [server, chart]
  - id: version-agrees
    reason: The package reports the version its manifest publishes it under.
    scope: repo
    extract:
      module:   {code: {file: src/app/__init__.py, name: __version__}}
      manifest: {toml: {file: pyproject.toml, path: project.version}}
    agree: [module, manifest]
```

It reads Go, and every language the [`literal`](#literal) extractor reads, Java besides. A file
that declares no such name gives no value, which makes the rule unknown unless `allow_empty` lists
the extractor. A name that holds a list, a mapping or a class is an error: name one of its members,
or read it with `literal` and a path.

**Go.** A Go file is read with the standard library's `go/parser`, and a constant is evaluated with
`go/constant` by the rules the compiler follows. The name is a `const` or a `var` at the top of the
file:

- A constant written as one literal number is its text as the file wrote it (`0x1F`, `1e6`,
  `1_000`, and a float's `0.10`, whatever its type rounds it to); a rune written as one literal is
  its character, a string (`','` is `,`, `'\n'` a line feed), while it is untyped or of type
  `rune` or `int32`, or a type the file declares over one of those (`type Delim rune`); given
  another number type it is that number in decimal (`const I int = '0'`
  is `48`, `const F float64 = 'a'` is `97`); a string is its text with its escapes decoded; a bool
  is `true` or `false`.
- A constant the compiler works out is its value: an `iota` block counts each spec from 0, a spec
  with no value repeats the one before it with its own `iota`, an expression of constants
  (`1 << 10`, `Version + "-rc1"`, `7 / 2`) is evaluated, and a typed constant
  (`const Admin Port = 9000 + iota*10`, `type Port int`) is held to its type's range and rounded
  to a float type's precision. An integer is written in decimal, and so is a float that holds an
  integer under `1e21`; any other float is written in Go's shortest form, `3.5` or `1.5e-07`. A
  rune the compiler works out, such as `'a' + 1`, is its number, `98`. `int`, `uint` and `uintptr`
  have 64 bits. An alias (`type T = int`) is the type
  it names, and so are `byte` and `rune`, `uint8` and `int32`.
- A `var` with a constant value is that value with its default type (`int`, `float64`,
  `string`): `var Name = "errata"` is `errata`.

Not literal, with the text the file wrote: a `var` the file assigns anywhere, increments, or takes
the address of (`Name = "x"`, `Count++`, `&Name`), even inside a function where a local of that
name stands; a `var` with no value, or one whose value is a call (`os.Getenv("ENV")`), a slice, a
map or a struct; a constant that refers to a name the file does not declare, such as one in
another file of the package or another package (`5 * time.Second`); a call, a builtin such as
`len`, a conversion to a type of another package, and `string(65)`; and a constant the compiler
refuses: one past its type's range, a division by zero, two types mixed, a cycle, a name declared
twice, an imaginary number. The reader reads the one file a rule names, so a program can still set
a `var` that another file of the package assigns, in an `init`, a flag's set up or a setter, or
that holds a string set at link time (`go build -ldflags "-X main.version=1.2"`), which no file
shows: read a value that must not change with `const:`. A Go name has no dot.

A file `go/parser` refuses makes the rule unknown, and the message names the line of its first
error. So does an evaluation that goes more than 1000 levels deep, counting each operator,
parenthesis and constant it passes through, and a string constant that would be longer than the
file, which a few lines that each join a string to itself would build. The evaluation's work is
bounded too (see [Limits](#limits)): each expression it evaluates costs a unit, and each
comparison of two strings the bytes of both, and a file past its budget makes the rule unknown.
The specs that repeat an expression that reads no `iota` evaluate it once.

**Other languages.** Any other file is read with the literal reader's grammar and table (see
[`literal`](#literal)), with the classes added. The name is a module level name, such as an
assignment, `export const X = ...` or a `val`, or a member of a class, an object or a module,
written after the class's name with a dot:

| Language | A class whose members it reads | A member |
|---|---|---|
| Python | `class` | `PORT = 8080`, `PORT: int = 8080` |
| Ruby | `class`, `module` | `VERSION = "1.0"` |
| JavaScript, TypeScript | `class` | `static PORT = 8080`, `private static readonly PORT: number = 8080` |
| PHP | `class`, `interface`, `trait`, `enum` | `public const VERSION = '2.1'`, `public static $port = 80` (named `Config.port`, without its `$`), `private ?int $x = null` |
| Java | `class`, `interface`, `enum`, `record` | `public static final String VERSION = "3.4.1";`, `int retries = 3;` |
| Groovy | `class`, `interface`, `enum`, `trait` | `static final String VERSION = '1.0'`, `def name = 'b'` |
| Kotlin | `object`, `class`, `interface` | `const val PORT = 8080`, `var mode = "dev"` |
| Scala | `object`, `class`, `trait` | `val Version = "0.9"` |
| Swift | `class`, `struct`, `enum` | `static let port = 8080` |

A class inside a class is read under both names, `Version.Inner.N`. A Kotlin `companion object`'s
members are its class's, `App.NAME`. An annotation such as `@Deprecated` or `@dataclass(...)`
before a member or a class is skipped. A method, and anything else in a class's body that assigns
nothing, holds no value. A member a statement in the class's body changes is not literal, and is
no constant, as a name the file changes is for `literal`: assigned again in a method, a
constructor or a static block, `X += 1`, `X << 'b'`, and through the name a method reaches its
class by: `this.port = p` (JavaScript, TypeScript, Java, Groovy, Kotlin, Scala), `self.port = p`
(Swift, Ruby), `self.PORT = p` and `cls.PORT += 1` (Python), `$this->port = p`, `self::$port = 2`
and `static::$port++` (PHP). A method called through one of these names changes the member only
when it is a method that changes what it is called on: `self.ITEMS.append(x)`,
`this.list.push(x)`, `this.names.add(x)`, `self.D.update(...)` and the like for each language,
while `self.HOST.rstrip('/')` and `this.name.equals(x)` read the member and leave it literal, and
`self.f()` calls a method of the class. A method called on any other name makes the name not
literal, as for `literal`. So a TypeScript `readonly` field a constructor assigns is not literal,
and `const:` refuses it. The reader cannot tell a local from a member: a local of the member's name
assigned in a method (`String V = "x";`, `val x = 2`) makes the member not literal too. A change
through any other name (`other.port = 2`, or a reference handed to a function) is not watched. A class the file changes as a whole
(`Config.X = 2` outside it, or `A.X = 2` in one of its methods) is not literal, and so is every
member read through it. A Ruby string literal followed by `.freeze` is the string
(`VERSION = "1.2.3".freeze`), as for `literal`.

These hold no value the reader reads: a member declared with no value, such as Java's
`static final int X;` that a static block sets, or Python's `X: int`, which gives no value rather
than one not literal; a Java text block, which is not literal, since errata does not take off its
indentation as Java does; a Python class written on one line (`class A: X = 1`); Scala 3's
indented `object A:`, which reads neither `A.X` nor `X`; a Ruby `class << self`; the declarators
after the first of one statement, as Java's `int A = 1, B = 2;` (which makes `A` not literal and
reads no `B`) and PHP's `const X = 1, Y = 2;`; and a Kotlin property with a getter
(`val Y get() = 2`); and a PowerShell class's members, since the reader knows no PowerShell class,
so for a `.ps1` file `name:` reads a top level `$name`. Everything else `literal` says about a value a program computes, and about the
forms its lexer does not understand, holds here.

**const.** `const:` reads the name as `name:` does, and refuses a name the file does not declare a
constant, so a rule fails as unknown when someone turns the constant into something the program
may change. A constant is a Go `const`; a JavaScript or TypeScript `const`, or TypeScript
`readonly`; a PHP `const`; a Java or Groovy `final`, and every field of a Java `interface`, which
Java makes `static final`; a Kotlin `const` or `val`; a Scala `val`; and a Swift `let`. A constant
the class's body or one of its methods changes is none. Python, Ruby, Elixir, Lua and PowerShell
declare no constant the reader reads, so `const:` does not load for their files.

The read is one pass over the file, under the node limit and the depth limit of `toml` (see
[Limits](#limits)): classes nested more than 1000 deep are refused as brackets are. A Go file is
held to a token limit as well, before `go/parser` builds its syntax.

### `markdown`

Docs keep facts in a Markdown file's structure as well as in its sentences: a marker in an HTML
comment, a requirement under one heading, a command in a fenced block, a port in a table. A test that
greps the file for them finds the same text in the wrong place. The `markdown` extractor parses the
file as the `text` extractor does, and reads one `target` by its structure:

| Field | Required | Meaning |
|---|---|---|
| `file` | yes | the Markdown file |
| `target` | yes | `comment`, `section`, `code` or `table` |
| `section` | for `section` | a heading path such as `Install > Requirements`; with any other target, it keeps only what lies in those sections |
| `pattern` | no | an RE2 pattern with a capture group, as for `regex`; without it a value is the whole comment, section, block or cell |
| `language` | no, `code` only | the language a fenced block must have, the first word of its info string, such as `bash` |
| `column` | for `table` | the header of the column whose cells are the values |
| `key`, `row` | no, `table` only, both or neither | keep only the rows whose cell under the header `key` is `row` |
| `max_bytes` | no | the largest file read (see [Limits](#limits)) |

```yaml
extract:
  marker:   {markdown: {file: README.md, target: comment, pattern: 'errata:version (\S+)'}}
  go:       {markdown: {file: README.md, target: section, section: Install > Requirements, pattern: 'Go (\d+\.\d+)'}}
  install:  {markdown: {file: README.md, target: code, language: bash, section: Install}}
  web_port: {markdown: {file: docs/hosts.md, target: table, column: Port, key: Host, row: web}}
```

- **comment.** Each HTML comment, `<!--` to `-->`, in an HTML block or inline in text. One in a
  code span or a code block is no comment, and neither is one in a `<script>`, `<style>` or
  `<textarea>` block; one in a `<pre>` block is. `<!-->` and `<!--->` are empty comments, and a
  `<!--` with no `-->` after it is none. The value is the comment's text with the blanks at either
  end left out, or the pattern's captures in that text, and its line is where the comment starts.
  A `<!--` inside a tag, such as in an attribute's value, is no comment, as in a browser: a tag
  runs from `<` and a letter or `/` to the first `>` outside quotes. A comment in a block quote
  reads without the quote's `>` markers. In an HTML block a blank line ends, and in a `<pre>` or
  `<textarea>` block, the comments are the ones the `html` extractor reads in the same HTML
  ([`html`](#html)): one in a `<script>`, `<style>`, `<template>` or
  `<textarea>` inside a `<div>` is none, as in a browser.
- **section.** The prose under each heading the path names, to the next heading of the same or a
  higher level, so it holds its subsections, their headings included. The prose is the `text`
  extractor's ([`text`](#text)), code blocks left out and the text of HTML blocks
  in, a `<pre>` block's included. A heading names the path
  when the headings it sits under end with the path's, from the nearest up: `Install >
  Requirements` is a `Requirements` heading whose nearest heading of a higher level is `Install`,
  at any level of the file. A heading's text is its prose, compared whole and in its case, so a
  heading whose text holds `>` cannot be named. Only a
  heading of the document counts, not one in a block quote or a list item, and a `#` line in a
  code block is no heading. A path that names no heading gives no value, which `allow_empty`
  decides on; a path that names two headings gives the values of both. Without a pattern the value
  is the section's prose at its heading's line; with one, each capture is at the line where its
  match starts.
- **code.** Each fenced code block, or each whose language, the first word of its info string, is
  `language`, its lines as the block holds them without the fences. Indented code blocks are not
  read. The value's line is the first line inside the fences, or the opening fence for an empty
  block, and a capture's the line where its match starts.
- **table.** Each GitHub table, as GitHub reads it: a delimiter row such as `|---|:-:|` under a
  header row. The value is the cell under the header `column`, in each row, or in each row whose
  `key` cell is `row`; a cell is read as prose, so `*db*` is `db`, and its line is its row's. A
  `\|` in a cell is a pipe, in a code span too. A table with no such header gives no value, and of
  two headers alike the first counts. A row with fewer cells than the header has an empty cell for
  each one missing.

A match never runs from one comment, section, block or cell into the next. All the matches share
one time limit and one cap on values, the `regex` extractor's for the file. A pattern runs inside
each piece, so `^` and `$` match at its lines. The parse is the `text` extractor's, under the same
bounds; for a table target the parse counts each table's cells against the node limit before it
makes them, and refuses a table that would pad its short rows with more empty cells than it has
bytes (Limits, Markdown table padding). The text the extractor reads may be at most 12 times the size of the
file: sections of one path may nest, and a table's key cells are read twice.

### `asciidoc`

The `asciidoc` extractor reads an AsciiDoc file as the `markdown` extractor reads a Markdown file:
the same fields, the same four targets and the same values, so a rule reads a claim the same way
whichever markup a page uses. No maintained AsciiDoc parser in Go was found, so the reader is
errata's own, written for the common forms of the language below, and it reads each file in one
pass over its lines.

```yaml
extract:
  marker: {asciidoc: {file: README.adoc, target: comment, pattern: 'errata:version (\S+)'}}
  go:     {asciidoc: {file: README.adoc, target: section, section: Install > Requirements, pattern: 'Go (\d+\.\d+)'}}
  web:    {asciidoc: {file: docs/hosts.adoc, target: table, column: Port, key: Host, row: web}}
```

- **comment.** Each line comment, `//` and not `///`, and each comment block between two lines of
  four or more `/`. The value is the text after `//`, or the block's lines, with the blanks at either
  end left out, at the comment's first line. A `//` line in a listing, literal or passthrough block
  is no comment; one in a paragraph, an example, sidebar, quote or open block, or a table is.
- **section.** The prose under each title the path names, to the next title of the same or a higher
  level, its subsections and their titles included. A title is one to six `=` or `#`, a blank and
  its text, with the same marks after it left out (`== Install ==`), on a line that does not go on
  a paragraph and is in no delimited block. A title under `[discrete]` or `[float]`, or in an
  example or sidebar block, is prose and starts no section. The prose is the section's lines less
  comments, attribute lines, attribute entries, block delimiters and the content of listing,
  literal, passthrough and indented literal blocks; list markers and the formatting marks of
  `*bold*`, `_italic_`, `` `mono` ``, `#mark#` and their doubled forms are left out where they pair,
  as Asciidoctor pairs them: over the lines of one paragraph or list item, a comment line in it
  left out, and never from one into the next. A block title's and a title's marks pair on their
  own line. A table's lines are prose as written, `|` included.
- **code.** Each listing block (`----`), literal block (`....`) and fenced block (```` ``` ````). Its
  language is the second positional attribute of the attribute line above it when the style is
  `source` or empty, `[source,sh]` or `[,sh]`, or the word after ```` ``` ````. Attribute lines one
  after another merge, as in Asciidoctor: `[source,sh]` over `[#id]` is still `sh`, and a later
  style replaces an earlier one. The value is the block's lines as written, at the first of them, or
  at the opening delimiter for an empty block.
- **table.** Each table between two `|===` lines, or `!===` with `!` separating cells. A cell
  starts at each `|`, may run over lines, and loses the cell specifier before its `|`, such as `a`
  in `a|`. A row has as many cells as `cols` gives, or as the table's first line holds. `cols` is
  read as Asciidoctor reads it: a number alone (`cols=3`), or entries split at commas, or at
  semicolons when there is none, quoted with `"` or `'` or not, each one column or `n*` for n, with
  its alignment, width and style (`"2*,<.^1a,<.,20%,~"`); any other form is refused. The header row is
  that first line when a blank line follows it, or the first row under `%header` or
  `options="header"`, and never under `%noheader`; a table with no header row gives no value. A cell is read as prose and its
  value is at the line of its row's first cell. A row the table ends before is left out, as
  Asciidoctor leaves it out.

What the reader does not understand, it reads as the text it is, or refuses:

- Preprocessor directives, `include::`, `ifdef::`, `ifndef::`, `ifeval::` and the rest, are lines of
  prose. No include is followed, local or remote, and every branch of a conditional is read: read an
  included file with an extractor of its own.
- Attribute references such as `{version}` are not replaced, and inline macros, links and
  passthroughs are read as written.
- Two line titles are not read, and a file that holds one is refused, at its underline: the first
  line of a paragraph outside every delimited block, holding a letter or a digit and starting with
  no dot, over a line of two or more of one of `=`, `-`, `~`, `^` or `+`, as many as the line has
  characters or one more or less, as Asciidoctor reads such a title. Inside a block, `Run:` over
  `----` is a paragraph and a listing block, as in Asciidoctor. Without the
  refusal, `Install` over `-------` would open a listing block and read the prose after it as
  code. Write the title on one line, `== Install`.
- A `[source]` paragraph with no delimiters is prose, and an indented literal paragraph is not
  read.
- The table target refuses a table whose cells span columns or rows or repeat (`2+|`, `.2+|`,
  `3*|`), one of comma or colon separated values (`,===`, `:===`, `format=csv`), and one with a
  `separator` of its own.

A delimited block with no closing line is refused, at the line that opened it: Asciidoctor warns
and reads it to the end of the file, so an unclosed `----` would make the rest of the file code.
Blocks nest at most 1000 deep, and a read holds at most one piece, a value, a run of lines or a
table cell, for every 4 bytes of `max_bytes`; past either bound the file is refused (Limits,
AsciiDoc pieces and AsciiDoc nesting). The text the extractor reads is at
most the file's size, and the search shares the `regex` extractor's time limit and cap on values.

### `rst`

The `rst` extractor reads a reStructuredText file by the same targets and fields as the `markdown`
extractor ([`markdown`](#markdown)), so one rule reads a claim the same way
whichever of the two a page is written in:

```yaml
extract:
  marker:   {rst: {file: README.rst, target: comment, pattern: 'errata:version (\S+)'}}
  go:       {rst: {file: README.rst, target: section, section: Install > Requirements, pattern: 'Go (\d+\.\d+)'}}
  install:  {rst: {file: README.rst, target: code, language: bash, section: Install}}
  web_port: {rst: {file: docs/hosts.rst, target: table, column: Port, key: Host, row: web}}
```

No maintained parser of reStructuredText in Go was found, so errata parses the file itself, in one
pass over its lines, and reads the common forms of what docutils reads. A form it cannot read as
docutils does is refused, and the message names its line, rather than read wrong; the rule is then
unknown.

- **comment.** Explicit markup, `..` and a blank, that is no directive (`name::`, or `name ::`
  with one space), hyperlink target (`.. _name:`, `_` and no blank), substitution definition
  (`.. |name| ...`), footnote (`.. [1]`, `[#]`, `[#name]`, `[*]`) or citation (`.. [name]`).
  Its text is what follows the `..` and the lines indented under it, those lines dedented; the
  value is that text with the blanks at either end left out, at the line of its `..`. A `..` alone
  with a blank line after it is an empty comment, whose value is empty, and the indented block
  after it is no part of it. A comment counts wherever rST is read: in a list item, a block quote,
  or the content of an admonition (`attention`, `caution`, `danger`, `error`, `hint`,
  `important`, `note`, `tip`, `warning` and `seealso`) or of `admonition`, `compound`,
  `container`, `only`, `sidebar`, `table` and `topic`. A directive's options, the lines starting
  with `:` right under it and the lines indented more than each that go on it, are none of its
  content.
- **section.** A title is one line at the first column, or anywhere between an overline and an
  underline, under an adornment of one ASCII punctuation character repeated, as wide as the title
  (an East Asian wide character counts two columns) or at least four characters, with an overline
  the same as its underline or none. A line that starts a bullet list item, such as `- foo`, is a
  list item and no title. Its level is the order in which its style, the character and whether it
  has an overline, first appears in the file, as docutils counts it. A title more than one level
  below the section it is in, or of a new style below a section that is not the deepest, is an
  error in docutils, and errata refuses the file. A title that is indented is none; an overline
  shorter than four characters is text, and an overline of four or more that differs from its
  underline is neither title nor prose. The path names titles as it names Markdown headings, and
  the prose under a title runs to the next title of the same or a higher level. The prose is each
  paragraph's lines joined by a space, a block to a line, with the markup below left out; a list
  item's bullet or number is no part of it. Titles of subsections are prose, and so is the content
  of the directives listed under comment; an admonition's text after its `::` and the lines under
  it are the first paragraph of its content. Comments, literal and code blocks, tables, targets
  and other directives are not prose. A paragraph's closing `::` reads as `:`, or as nothing after
  a blank or on its own.
- **code.** Each literal block, the indented block after a paragraph that ends in `::`, and each
  `code-block`, `code` or `sourcecode` directive, whose language is its argument, compared in its
  case: `.. code-block:: bash`. A literal block has no language, so `language` keeps none. The
  value is the block's lines dedented, without its options (`:linenos:`) or the blank lines at its
  end, at the line of its first; an empty directive's is at the directive's line.
- **table.** Each grid table and each simple table that has a header of one row: the row above a
  grid table's border of `=`, or above a simple table's middle border. A table without a header gives no value, since no column is
  named. A cell's lines are joined by a space and read as prose, at its row's first line. A simple
  table's columns start at the runs of `=` of its top border, the last running to the end of the
  line, and a line whose first column is blank goes on the row above it. A grid table's cells are
  cut at the columns of its top border's `+`. Where the table target reads a table, errata refuses
  a grid table with a line those columns do not cut, as where a cell spans columns or rows, and a
  header of more than one row, or with a rule under a header cell that spans columns; any other
  target passes over such a table. A simple table with no bottom border, a border of `=` followed
  by a blank line, a line indented less than the table, as where the next list item follows, or
  the end of the file, is refused whatever the target, since docutils reads no table there and its
  rows would run on into the rest of the file. A column counts one for each
  character and a tab moves to the next multiple of 8, so a table aligned by the width of East
  Asian characters is cut wrong.

Inline markup reads as its text, in titles, prose and cells: ``` ``literal`` ```, `**strong**`,
`*emphasis*`, `` `interpreted text` `` with a role before or after it (`` :ref:`x` ``), and a
reference or a role written with a target, `` `text <target>`_ ``, keep only their text. A
backslash escapes the character after it. Markup starts and ends where docutils lets it, with
ASCII punctuation only: after a blank or an opening punctuation mark, and before a blank or
punctuation. docutils also takes Unicode punctuation there, so `«*x*»` keeps its stars here.

errata does not understand, and reads as written or not at all: any other directive, whose content
it passes over, `include` among them, so an included file is not read; `highlight`, so a literal
block has no language even where Sphinx gives it one; roles and substitutions beyond the inline
markup above, so `name_`, `[1]_` and `|name|` stay as written; quoted literal blocks, doctest
blocks, `csv-table` and `list-table`; and a field or definition list, read as prose.

A match never runs from one piece into the next, and all of them share one time limit and one cap
on values, as for `markdown`. The text read is no longer than the file, give or take a line end.
Sections of one path that nest, `A` under `A`, share it. There are 64 title styles, 32 characters
with an overline or without, so sections nest at most 64 deep, and the pieces the target reads
may be at most 12 times the size of the file in all, checked before a value is copied.

### `html`

A project's docs site or a generated page makes the same claims as its Markdown. The `html`
extractor reads an HTML file with the fields and targets of the `markdown` extractor, so one rule
reads a claim whichever of the two a page is written in:

```yaml
extract:
  marker:   {html: {file: docs/index.html, target: comment, pattern: 'errata:version (\S+)'}}
  go:       {html: {file: docs/install.html, target: section, section: Install > Requirements, pattern: 'Go (\d+\.\d+)'}}
  install:  {html: {file: docs/install.html, target: code, language: bash, section: Install}}
  web_port: {html: {file: docs/hosts.html, target: table, column: Port, key: Host, row: web}}
```

errata reads the file with the tokenizer of
[golang.org/x/net/html](https://pkg.go.dev/golang.org/x/net/html), in one pass, and takes each
line from the offset of a token's bytes in the file. It builds no document tree: it follows the
headings, `pre` elements and tables as they open and close, and the end tags a browser implies,
such as a `<td>` with no `</td>`, end where the next one starts. Text is what a browser shows: a
character reference such as `&amp;` or `&lt;` reads as the character, and a run of blanks is one
space. A CRLF and a lone CR read as LF before anything else, as the HTML standard reads a file, so
a lone CR in a `pre` ends a line. A line feed right after `<pre>` is the tag's, as in a browser,
and CDATA in an `<svg>` or a `<math>` reads as its text. Inside either, errata reads each tag by
the HTML standard's tree construction, in a template's content too. An element there is the svg's
or the math's, and the tags in it are tags, so a `<b>` in an svg's `<style>` ends the svg and the
text after it shows. HTML resumes in an svg's `<foreignObject>`, `<title>` and `<desc>`, in a math
`<mi>`, `<mo>`, `<mn>`, `<ms>` and `<mtext>`, and in an `<annotation-xml>` whose encoding is HTML,
where a `<style>` or a `<textarea>` is HTML's again and its text raw. errata's tests hold it to
golang.org/x/net/html's tree builder, which follows the standard but in five places, where errata
follows the standard: x/net drops a `<template>` opened below an integration point and everything
after it, it leaves open each formatting element past the third that the adoption agency takes off
its list below a block, it matches an end tag in svg or math to its element by Unicode case folding,
so `</test>` closes `<teſt>`, its caption mode leaves `<th>` out of the tags that end a
`<caption>`, and it lets a `<frameset>` replace a body it implies after a `<template>` in the
head. The tests leave pages with a caption out of the comparison. errata compares tag names
byte for byte, with ASCII letters in either case: the standard's match for names in UTF-8, and a
windows-1252 browser's for bytes that are not UTF-8.

errata reads only what a browser draws. In svg and math it leaves out the text of an element a
browser draws nothing of, and of everything inside it: SVG 2's never rendered elements
(`<clipPath>`, `<defs>`, `<desc>`, `<linearGradient>`, `<marker>`, `<mask>`, `<metadata>`,
`<pattern>`, `<radialGradient>`, `<script>`, `<style>`, `<symbol>` and `<title>`), a `<filter>`,
each child of a `<switch>` but the one it renders, a math `<annotation>` or `<annotation-xml>`,
which a `<semantics>` hides after its first child, and an `<mphantom>`. A switch renders its first
child with no `requiredExtensions` or `systemLanguage`, as errata evaluates neither, so a child
with `systemLanguage="en"` that an English browser draws is left out. Text in an
svg shows only inside a `<text>`, `<tspan>`, `<textPath>` or `<foreignObject>`. A heading with a
KaTeX formula reads without the TeX source; KaTeX's default output writes the formula twice, as
MathML and as drawn glyphs, and errata reads both. An element of svg or math is no cell, heading,
`pre` or link, whatever its name. A rebuild of misnested formatting elements can move an svg
`<foreignObject>` out of every `<svg>` in the tree, as `<b><svg><foreignObject><p></b>` does;
a browser draws no svg element outside an svg, and errata reads its HTML.

errata follows the elements as a browser's parser does, from the start of the file, so a
`<pre>` or a heading ends where a browser ends it: at its own end tag, at the end tag of an
element open around or inside it, such as `<div><pre>a</div>b`'s `</div>`, at the start of the
next cell for one in a cell, or, for a heading, at the next heading. It follows the page's
mode as a browser does, and the page's first doctype sets it by the HTML standard's rules, when
nothing but blanks and comments comes before it. `<!DOCTYPE html>`, in any case and spacing, puts
the page in standards mode, where a `<table>` ends a `<p>` open, and so does a doctype the
standard does not mark quirky, such as XHTML 1.0 Strict's or `about:legacy-compat`. A doctype it
marks quirky, such as HTML 4.01 Transitional's without its system identifier, puts the page in
quirks mode, where the table opens inside the p, and so does a page with no doctype or with text
or a tag before it. A doctype after the first changes nothing. A Markdown file's HTML blocks
always read in standards mode, and a doctype in one changes nothing. An end tag of an element
that is not open closes nothing, as in a browser, and a `<table>` in a table but outside a cell
ends that table. A test holds errata to the HTML standard's tree builder (golang.org/x/net/html's
`Parse`) on generated HTML: each pre's, heading's and cell's text is the text the tree builder
puts in that element. errata reopens a formatting element a block's end closed before the next
text, as a browser does, so `<h1>a<div><b></div>c<h2>` opens the `<h2>` inside the `<h1>`. Where
the builder would reorder formatting elements around a pre or a heading (its adoption agency, for
`<b><pre>a</b>`), and for a heading opened inside a heading, errata refuses the file at that
tag's line rather than read it otherwise, unless a frameset then replaces the body (below); close
the elements in order. Elsewhere it follows the adoption agency's passes, so what the rebuild
leaves open, an svg among it, is what the builder
leaves open. Text a page puts in a table outside a cell, which
a browser moves before the table, errata reads where it is written.

A `<frameset>` replaces the page's body only while the HTML standard's frameset-ok flag holds:
before the body starts, after nothing but head elements such as `<title>` or `<meta>`, or in a body
that so far holds only blanks and elements that leave the flag set, such as a `<div>` or a heading.
Text other than blanks and NULs clears the flag, a character reference such as `&#32;` read as the
character it stands for. So do the start tags of a `pre`, a `listing`, a list item, a `dd` or `dt`,
a `button`, a `table`, an `hr`, a `textarea`, an `xmp`, an `iframe`, a `select`, an `applet`, a
`marquee`, an `object`, a `body`, a `template`, an `img` or `image`, a `br`, an `embed`, an `area`,
a `wbr`, a `keygen`, and an `input` whose type is not `hidden`, and a `</br>`, which a browser
reads as a `<br>`. Once a frameset replaces the body, errata reads nothing after it but comments,
since a browser draws the frames' pages and nothing of this one: a `code`, `section` or `table`
target finds no value there, and `<frameset><pre>a</pre>` holds no code block. errata refuses
neither a heading opened inside a heading nor a reordering of formatting elements when a frameset
then replaces the body, since a browser draws nothing of that body: `<h1><t><h2><frameset>` and
`<b><h1></b><frameset>` hold no values. An svg or a math opened between them still makes errata
refuse, since a browser may then read the frameset as the svg's and keep the body. Anywhere else a
browser ignores a `<frameset>`, as it always ignores a `<frame>` outside a frameset, and errata
does too: neither opens an element, so in `x<frameset><pre>a</frameset>b` the `</frameset>`
closes nothing and the code block is `ab`, and in `<pre><frameset>` and a line feed the line feed
is still the `<pre>` tag's. A comment in the body a frameset replaces still reads, as the comment
is in the file. A Markdown file's HTML block is part of a page's body, so a frameset in one never
replaces it.

- **comment.** Each comment, `<!--` to `-->` or `--!>`. One in a `<script>`, `<style>`,
  `<textarea>`, `<title>` or a tag's attribute is no comment, as in a browser; neither is a
  doctype, a processing instruction such as `<?php ?>`, or a `<!--` with no end after it. `<!-->` and
  `<!--->` are empty. The value is the text with the blanks at either end left out, entities as
  written, at the line where the comment starts.
- **section.** What a browser shows under each heading, `<h1>` to `<h6>`, that the path names, to
  the next heading of the same or a higher level, its subsections and their headings included.
  A heading names the path as in a Markdown file; its text is what a browser shows of it,
  compared whole and in its case, a `<br>` in it a space. A link inside the heading to a place in
  the page, its `href` starting with `#`, whose text is blank or only `¶`, `§`, `#`, `🔗` or a
  zero width space, is the heading's link to itself, which
  Sphinx, MkDocs, Docusaurus, rustdoc, pkg.go.dev and GitHub write, and no part of its text or of
  the section's prose: `<h2>Install<a class="headerlink" href="#install">¶</a></h2>` is
  `Install`. Every heading counts, inside a `<section>`, a `<div>` or a table
  too; a heading's start ends a heading still open. Each element a browser starts a line at, the
  list under [`text`](#text), ends a line, so a paragraph or a list item is a
  line; a `<pre>` or a `<textarea>` keeps its lines. The value is at the heading's line, and a
  capture at the line where its match starts.
- **code.** Each `<pre>` element (and `<listing>`), its text as written, tags left out and
  references decoded, less a newline at its end. Its language is the one a class names,
  `language-x` or `lang-x`, the first such class of the `<pre>` or else of a `<code>` inside it:
  `<pre><code class="hljs language-go">` is `go`. A `<code>` outside a `<pre>` is inline code,
  not a block. The value is at the line of its first character, or of the `<pre>` when it is
  empty.
- **table.** Each `<table>`. Its first row with a cell holds the headers, `<th>` or `<td>`; each
  row after it gives the cell under the header `column`, or only the rows whose `key` cell is
  `row`, at the row's line (its `<tr>`, or its first cell when the row has no `<tr>`). A cell is
  what a browser shows of it, on one line. `colspan` and `rowspan` are not followed: each cell is
  one column of its row. A table inside a cell is a table of its own, and the cell's text ends
  where it starts.

errata does not read what a browser runs or does not show: `<script>`, `<style>`, `<template>`,
`<noscript>`, `<iframe>`, `<title>`, `<noembed>` and `<noframes>`, nor attributes other than a
`<pre>` or `<code>` class, nor anything JavaScript builds when the page loads. It leaves out the
text of the obsolete `<xmp>` and `<plaintext>` too, although a browser shows it. A page whose content a script renders has nothing for errata to read; point the rule at the
source the page is built from.

Matches, values and the heading path work as for the `markdown` extractor: a match never runs from
one piece into the next, and all of them share the `regex` extractor's time limit and cap on
values. The pass is bounded by the tokens a file may hold and by 1000 elements open at once
(Limits); the text read may be at most 12 times the size of the file, since sections of one path
nest at most six deep.

### `marker`

A rule names the files it reads. A marker turns that around: the claim names the rule. A document
tags a claim inline with the id of the rule that checks it, errata finds the markers in the files
git tracks, and the `marker` extractor gives the rule the value of each marker that names it.

```markdown
The API listens on port <!-- errata: api-port -->8080<!-- /errata -->.
```

```yaml
checks:
  - id: api-port
    reason: >
      The docs tell an operator which port to open. If the chart moves the port and the docs
      stay, the firewall is opened on the old one.
    scope: repo
    extract:
      doc:  {marker: {}}
      conf: {yaml: {file: deploy/api.yaml, path: 'spec.ports[0].port'}}
    agree: [doc, conf]
```

| Field | Required | Meaning |
|---|---|---|
| `files` | no | the files to walk, each a file or a glob over the files git tracks (see [A set of files](#a-set-of-files)); default every file git tracks, `**` |
| `max_bytes` | no | the largest file the walk parses, and what the values hold in all (see [Limits](#limits)) |

A marker opens with the HTML comment `<!-- errata: ID -->`, where `ID` is a rule's id, and closes
with `<!-- /errata -->`. Its value is the text between the two, with the blanks at either end left
out and each run of blanks inside, a line break among them, read as one space, so a value that a
line wrap splits reads as one line. Markers do not nest. Each value is at its file and the line
where it starts, so one rule gathers markers from many files and an `agree` that fails lists each
place:

```text
  said: agree: the values differ
          "8080" at README.md:3 (doc), cmd/main.go:3 (doc), deploy/api.yaml:3 (conf)
          "8081" at docs/ops.md:3 (doc)
```

Where a marker may stand depends on the file:

- In Markdown (`.md`, `.markdown`), a marker is an HTML comment the CommonMark parse reads as
  HTML: inline in a paragraph, a heading, a list item or a table cell, or a comment block on a
  line of its own. The value is the prose between the markers, as the `text` extractor reads it,
  so `**8080**` reads `8080`, and it stays in one block and one table cell: a marker opened in one
  paragraph or cell and closed in the next is unknown. A marker inside a fenced or indented code
  block or a code span is no marker. One inside other HTML, such as a `<div>` block, makes the
  rule unknown: errata reads markers only in comments the Markdown parse gives it, and does not
  pair one with its closer across the HTML's own text.
- In a file the comment lexer reads (see [`comment`](#comment)), a marker is written
  inside a comment of the language, as the same HTML comment text: `// Listens on <!-- errata:
  api-port -->8080<!-- /errata -->.` A marker inside a string literal is no marker, and that
  includes a Python docstring. A value may run on through a run of comments with only blanks
  between them, such as consecutive `//` lines, and a `*` that starts a line of a block comment
  is left out of it; a value that runs out of its comments into code makes the rule unknown.
- In HTML and XML, a marker is a comment of the file, and its value the text between, tags and
  all.
- Any other file is passed over, unless it holds a marker, which makes the rule unknown: errata
  cannot tell whether the file reads it as one. reStructuredText and AsciiDoc are such files: an
  HTML comment there renders as visible text, so a marker written in one is refused rather than
  read.

A marker that cannot be read whole makes every rule whose walk reads its file unknown, never a
value: one no `<!-- /errata -->` closes, a closer with no marker open, a marker opened inside
another, an id that is no check's id form, a closer with more after `/errata`, and a `<!--` that
reads like a marker but stands inside another comment or has no `-->`. A near miss is no marker
and is passed over without a word: `ERRATA:` in capitals, a blank before the colon, and a comment
in a link reference definition, which the Markdown parse does not read as HTML. Only one whose
closer is right is refused, as a closer with no marker open.

A marker that no rule reads tags a claim that nothing checks, and nothing would report it. So
whenever a rule reads markers, errata adds a check of its own, `errata-unbound-markers`, after the
config's checks. It walks the files the `marker` extractors of every rule walk, together, and is
false for each marker there whose file no `marker` extractor of the rule it names reads. That is a
marker naming no check, one naming a check that reads no markers, and one in a file its rule's
`files` leave out while another rule's take it in. A marker outside every rule's `files` is not
its to report: a repository whose test fixtures hold marker text, as errata's own does, narrows
`files` to its documents and code and leaves the fixtures out of every walk (owner decision
2026-11-03). It is a rule, with one extractor `unbound` and the assert `size(unbound) == 0`, so it
reports like one, and errata list prints it with the rules' files; `required` does not list it,
and a check of the config may not take its id while a rule reads markers. A rule that reads
markers and finds none is unknown unless `allow_empty` lists the extractor.

The walk reads git's index, as a glob does: only the files a clone holds, never an untracked or
ignored file, the fixtures of witnesses only on a witness's run, and in a sparse checkout it is
unknown wherever the checkout leaves a file out (see [A set of files](#a-set-of-files)). A file
git tracks as a symlink that a glob matched is passed over: what it leads to is read under its
own name when git tracks it, so a repository that tracks `AGENTS.md` as a link to `CLAUDE.md`
reads its markers once. A link that `files` names outright makes the walk unknown, and the message
names the target to list instead: read under the link's name, a marker would be bound to a file
the built-in check reads under the target's. It parses only a file that holds the bytes
`errata`, and a file over `max_bytes` it reads in pieces for those bytes alone: without them it is
passed over, and with them the rule is unknown. A run reads and parses each file once, however
many rules' walks and the built-in check's take it in, and each walk filters the one result.
[ADR 0017](adr/0017-a-marker-names-its-rule-and-errata-finds-every-marker.md) says why the
syntax and the walk are what they are.

### `xml`

`xml` reads an XML file and returns every node its path selects. Its fields are in the [table of
kinds](#extractors), and the three sections below give the path's grammar, its namespaces and the
values it returns.

#### XML paths

`xml` reads a path in the part of [XPath 1.0](https://www.w3.org/TR/1999/REC-xpath-19991116/)
below, in its abbreviated syntax. A path starts at the root, with `/` or `//`.

| Form | Selects | Example |
|---|---|---|
| `/name` | the child elements called `name` | `/project/version` |
| `//name` | the elements called `name` anywhere below | `//dependency` |
| `*` | every element, in any namespace | `/project/*` |
| `@name`, `@*` | an attribute, or every attribute, of the element before it | `/manifest/@package` |
| `text()` | each text node of the element before it, as the file has it | `/a/text()` |
| `[n]` | the `n`th of the nodes the step selects among one parent's children, counted from 1 | `//dependency[2]` |
| `[child='v']`, `[@attr='v']` | the elements whose child or attribute has the value `v`, joined with `and` | `//plugin[artifactId='surefire' and @inherited='true']` |

A position counts among the children of each parent, as in XPath: `//item[1]` is the first `item`
of every element that holds one, not the first `item` in the file. A position after a comparison
counts among the elements the comparison kept: `//item[@kind='tool'][2]` is the second tool of
each parent. Positions count from 1, so `[0]` does not load. A comparison compares strings, so a
number is written in quotes, `[port='8080']`; an unquoted number does not load. A child compares
its value as the table under XML values gives it, and only a child element counts, not one
further down. A
literal has no escapes: it ends at the next quote of the kind that opened it, so a value that holds
`'` is written in double quotes. Spaces, tabs, CRs and LFs may stand between the parts of a path,
as in `/ r / item [ 1 ]`. A path holds no other control character and is valid UTF-8.

Anything else XPath has does not load, and the message names it and its column: `..` and `.`, an
axis such as `child::`, a function such as `last()` or `contains()`, `node()`, a prefixed wildcard
such as `m:*`, `|`, `or`, `!=`, `<` and the other operators, arithmetic, a variable, a test that a
child exists (`[b]`), a path inside a predicate (`[a/b='x']`), two nodes compared, a negative
position, and a comparison on an attribute or on `text()`. `@` and `text()` end a path, since
neither has children. A path holds at most 32 steps and predicates in all, a predicate at most 64
comparisons, and a literal at most 2048 bytes; a path past one of these does not load.

A path that selects nothing gives zero values, which the rule decides about.

#### XML namespaces

A prefix in a path names the namespace `namespaces:` binds it to, whatever prefix the file writes
for it. A prefix the path uses and `namespaces:` does not bind does not load; `xml:` names the XML
namespace without a binding, as in every file. A binding does not load when its prefix is not a
name without a colon, when it binds `xmlns`, when it binds `xml` to another namespace, or when its
namespace is empty. A name without a prefix selects only elements in no namespace, as XPath has
it. So under a default namespace, which most POMs, .csproj files and Android manifests declare, a
path without prefixes selects nothing:

```xml
<project xmlns="http://maven.apache.org/POM/4.0.0">
  <version>1.4.0</version>
</project>
```

```yaml
extract:
  wrong:  {xml: {file: pom.xml, path: /project/version}}   # no value: the rule is unknown
  right:
    xml:
      file: pom.xml
      path: /m:project/m:version                             # 1.4.0
      namespaces: {m: http://maven.apache.org/POM/4.0.0}
```

An attribute without a prefix is in no namespace even under a default namespace, so `@id` needs
no prefix. A namespace declaration (`xmlns`, `xmlns:p`) is not an attribute and `@*` does not
select it.

#### XML values

| File says | Value |
|---|---|
| `<version> 1.4.0 </version>` | `1.4.0`: an element's text, without the white space at its ends |
| `<a>x <b>y</b> z</a>` | `x y z`: the text of every element inside it too |
| `<a>&lt;&#x41;&amp;</a>` | `<A&` |
| `<a><![CDATA[<b>]]></a>` | `<b>` |
| `<a b=" 1 "/>`, path `/a/@b` | ` 1 `: an attribute's value as written, its entities read |
| `<a b="x<tab>y<newline>z"/>` | `x y z`: in an attribute a tab, a CR, an LF or a CRLF written in the file reads as a space (XML 1.0 section 3.3.3); `&#9;` and `&#10;` keep the character they name |
| `<a>x<!-- c -->y</a>`, path `/a/text()` | `x` and `y`: a comment or a processing instruction ends a text node, and CDATA beside text joins it |

White space is the four characters XML names: space, tab, CR and LF. A no-break space is text.
Each value is at the line where its element's start tag, its attribute's name or its text node
starts. Lines end as XML 1.0 section 2.11 ends them, at a CRLF, an LF or a lone CR, so a file with
the CR line ends of classic Mac OS reports the lines an editor shows. Every kind numbers lines this
way; `yaml`, `gitlab-ci` and `github-actions` also end a line at NEL, LS and PS, as their parser
does ([ADR 0007](adr/0007-embedded-reads-a-document-a-string-holds.md)).

errata reads no DTD. A `<!DOCTYPE>` is skipped, its external parts are never fetched, and an
entity it declares is never expanded: a reference to one, internal or external, makes the rule
unknown. That keeps out both an external entity that would read a file or a URL (XXE) and entities
that expand to gigabytes (billion laughs). The five predefined entities and character references
are read.

A file in UTF-8 is read, with or without a byte order mark. A file that declares US-ASCII,
ISO-8859-1, ISO-8859-15 or windows-1252 (or the labels `ascii` and `latin1`) is read when every
byte is ASCII, since it then reads the same as UTF-8. With any other byte, and in any other
encoding, UTF-16 too, the rule is unknown.

### `ini`

`ini` reads a file as the tool that reads it does. `dialect` names the tool; left out, the
file's name chooses:

| Dialect | Chosen for | Reads as |
|---|---|---|
| `git` | `.gitconfig`, `.gitmodules`, `gitconfig`, a name ending in `.gitconfig`, `config` in a directory named `.git` or `git` | git's own parser (git 2.47) |
| `ansible` | `hosts`, `hosts.ini`, `inventory`, `inventory.ini`, any file under a directory named `inventory` or `inventories` | ansible-core's ini inventory plugin (2.21) |
| `tox` | `tox.ini` | tox 4 |
| `php` | `php.ini` and a name that starts with `php.ini`, such as `php.ini-production`, `php.ini-development` and `php.ini.dist`; and a name ending in `.ini` under a directory named `php` | PHP 8.4, in the mode PHP reads php.ini in |
| `fail2ban` | `jail.conf`, `jail.local`, `fail2ban.conf`, `fail2ban.local`, and any file in a directory named `jail.d` or `fail2ban.d` | fail2ban 1.1's own reader, with its files' order, `[DEFAULT]`, `%(name)s` and `[INCLUDES]` ([fail2ban](#fail2ban)); before this release these files were read in `plain`, which `dialect: plain` still reads them in |
| `systemd` | a unit of a type systemd reads (`.service`, `.socket`, `.timer`, `.mount` and the rest), a Podman Quadlet file (`.container`, `.volume`, `.network`, `.kube`, `.image`, `.pod`, `.build`), and a `.conf` file in a drop-in directory such as `api.service.d` or `service.d` | systemd 257's unit file parser, and for a Quadlet file and its drop-ins Podman 5.4.0's ([`systemd`](#systemd)); before this release these files were read in `plain`, which `dialect: plain` still reads them in |
| `plain` | every other file: `setup.cfg`, `pytest.ini`, `mypy.ini`, `.flake8` | Python's configparser |

A template file, named with one of the template suffixes listed below, is read as the file it
renders: its name without the suffix chooses the dialect and the values the tool computes, so
`php.ini.j2` is read as php.ini, `hosts.j2` as an inventory and `setup.cfg.j2` as setup.cfg, and
the template's own marks hold on top. `tox.ini.j2` is read as tox reads tox.ini, which refuses a
key set twice in a section, so a template that sets `deps` once in each branch of an `if`, with
its tags in comment lines, is refused.

```yaml
extract:
  deps:
    ini: {file: tox.ini, section: testenv, key: deps}
  memory:
    ini: {file: php.ini, section: PHP, key: memory_limit}
  web1:
    ini: {file: inventory/hosts, section: web, host: web1, key: ansible_host}
```

A `dialect` that is not one of these seven does not load. Neither does `subsection` outside git,
`host` outside ansible, `files` outside fail2ban, or a spec without `key`, except in ansible, where the table below says
when `key` is left out. git, ansible and systemd also need `section`. The systemd dialect
reads the one file named; the [`systemd`](#systemd) kind reads a unit with its drop-ins, as
systemd does, and splits `Environment=` into variables. In plain and php, leaving
`section` out selects the keys before the first header; tox refuses such keys.

`section` and `key` are matched as text, never read as a path: an INI file is two levels deep,
section names hold the characters the path grammar gives a meaning to (`testenv:py311`,
`url "https://x/"`), and one key can have several values. A key set more than once in a
section returns every value, each at its line, so `agree` sees a file that disagrees with
itself; tox, which refuses a repeated key, is the exception. Each value is at the line where
its key starts. A line the dialect's tool refuses makes the rule unknown, with the line named.

A value that the file's tool changes is returned as written and marked not literal (see
[Values a file only computes](#values-a-file-only-computes)). errata decides it from its model of
that tool's transform: the value is not literal exactly when the transform's output differs from
the text errata returns. These are the values errata marks:

- In php.ini: a boolean word such as `On` or `none`, a constant PHP defines before it reads php.ini,
  such as `E_ALL`, a `${}` reference and an expression.
- In tox.ini: a value with a factor condition (`py311: mock`) or a substitution (`{posargs}`,
  `{env:X}`, `[]`). In setup.cfg's `[tox:tox]`, `[testenv]` and `[testenv:name]`, which errata
  reads as plain configparser does, also a value with a comment or a joined line, which tox drops
  or joins.
- In setup.cfg: a value with a `%`, and one that starts with an `attr:` or `file:` directive.
- In mypy.ini, .mypy.ini and the `[mypy]` and `[mypy-*]` sections of setup.cfg: a path option,
  such as `mypy_path`, `files` or `cache_dir`, with an entry that starts with `~` or a `$`
  variable anywhere, and a `files` entry with a glob (`*`, `?` or `[`). mypy's expandvars keeps a
  variable the environment does not set, so `python_executable = $PY` is `$PY` to a mypy run
  without `PY`; errata marks it all the same, since it cannot know the environment mypy runs in.
- In .coveragerc and the `[coverage:*]` sections of setup.cfg and tox.ini: a `$$`, a `$name`, and a
  `${name}`, `${name?}` or `${name-default}`, the forms coverage.py substitutes; `${ name }` and a `${`
  with no `}` are text, as coverage leaves them. Also a file option (`data_file` and `debug_file`
  of `[run]`, `[html]` `directory`, and `output` of `[xml]`, `[json]` and `[lcov]`) and an entry of a
  `[paths]` list that starts with `~`, which coverage.py expands to the home directory.
- In an ansible inventory: a host with a range (`web[01:20]`) or with a port ansible takes off
  (`db1:2222`, or a port of any decimal digits Python's `\d` reads, such as `٢٢`), which it does only when what is left is an address or a host name, so `fe80::1`
  and `we$b:22` are hosts ansible keeps whole and errata returns literal; a number
  Python writes otherwise (such as `0x10` or `1+2j`), a list or a dict Python writes otherwise (`[80,443]`), a tuple, a set, and a
  Jinja2 template (`{{`, `{%` or `{#`).
- In a template file of any dialect, and a properties template, named with `.j2`, `.jinja`,
  `.jinja2`, `.tmpl`, `.tpl`, `.tftpl` or `.erb` at the end: a value holding `{{`, `{%` or `{#`,
  `<%` in ERB, and `${` or `%{` in Terraform's `.tpl` and `.tftpl`; and every value on a line
  inside one of the engine's blocks, since the rendered file may hold it once, many times or not at
  all. After `{% if x %}`, `a=1` and `{% endif %}`, `a` is not literal.

errata finds a template's blocks by their tags, without reading the expressions in them: Jinja's
`{% %}` in `.j2`, `.jinja`, `.jinja2`, `.tmpl` and `.tpl`, Go's `{{ if }}`, `{{ range }}`,
`{{ with }}`, `{{ define }}` and `{{ block }}` to `{{ end }}` in `.tmpl` and `.tpl`, as Helm and
chezmoi write them, ERB's `<% %>` in `.erb`, and Terraform's `%{ if }` and `%{ for }` in `.tpl`
and `.tftpl`. A block runs from the line of the tag that opens it to the line of the tag that
closes it. A Jinja tag opens a block unless it is an `end` tag, `else`, `elif`, or one that holds
no body, such as `include`, `import` or `set x = 1`, so an extension's own tag opens one too; an
ERB tag opens one when its Ruby starts with `if`, `unless`, `while`, `until`, `case`, `for` or
`begin`, or ends in `do` or `{`, and `end` or `}` closes it. Where errata cannot tell, it marks:
a block or a tag left open, a closing tag that no block opened, and `{% extends %}` mark every
line, since the engine refuses such a template or renders only the blocks it overrides. In a
`.tmpl` or `.tpl`, which errata reads as both Jinja and Go, a tag whose text holds the other's
tag, such as a Jinja comment `{# ... #}` around `{{ if .x }}`, marks its own lines. A tag in a
comment line of the file still renders, so it counts. errata finds the blocks in two passes over
the file and keeps only the block open at the line it reads, so a template costs no more memory
than another file.
Most INI dialects refuse a line that holds only a Jinja, Go or Terraform tag, so such a rule is
unknown with the line named; a properties file, php.ini's ERB and a tag in a comment line read on.

These values depend on the key's type or on which tool reads the file, which errata does not
know, so errata returns them as written and literal; a rule over one compares the text the file
holds:

- In php.ini: a size such as `128M`. PHP's parser returns the text, and `ini_get` gives it back;
  only the directive that reads it, such as `memory_limit`, converts it to a number.
- In a plain file: a key that only `[DEFAULT]` sets. configparser gives every section the keys of
  `[DEFAULT]`, but errata reads `[DEFAULT]` as a section like any other, so such a key is found
  with `section: DEFAULT` and not under another section.
- In mypy's files: `$MYPY_CONFIG_FILE_DIR` in an option that is not a path option, which mypy reads
  as written.
- In git: a typed value, such as `10k`, `yes` or `~/x`, which `git config --get` prints as written
  and only `--type` or the command that reads it converts; an `include`, which errata does not
  follow; and a URL that a `url.<base>.insteadOf` rewrites, since the rule may sit in another
  config file.
- In an ansible inventory, listing a group's hosts: a host with a range or a port is one value, its
  text as written, marked. ansible reads a range as the hosts it expands to, which errata never
  builds (see the ansible paragraph below), and a port as the host without it; the listing keeps
  the line's one value rather than turn one line into many.

git and other plain files, such as pytest.ini and .flake8, return only literal values,
so `skip_not_literal` cannot list them. Neither can any other file errata models no transform for,
unless it is a template.

**plain.** A line ends at `\n`, `\r\n` or a lone `\r`, as Python's text mode reads it, and a
file that is not UTF-8 is refused, as Python refuses to decode it. A line whose first character
other than white space is `#` or `;` is a comment; a `;` or `#` later in a line is part of the
value, so `url = https://x;y` keeps the `;`. `[name]` is a header, the name everything between
the first `[` and the last `]`. `key = value` and `key: value` split at the first `=` or `:`,
and a line that is none of these is refused. A line indented deeper than its key continues the
value, joined to it with a newline, as `install_requires =` and the lines below it are; an empty
line between them stays in the value, and a comment line is left out. errata reads what
configparser refuses in its default strict mode: a repeated key gives every value, and a
repeated section adds to the first. Names are compared as written (configparser lowercases
keys; setuptools does not). `[DEFAULT]` is a section like any other, and `%(name)s` is returned
as written; in setup.cfg, where setuptools interpolates it, it is marked not literal.

**tox.** configparser as tox runs it, and then tox's own pass over each value: a `#` that no
`\` comes before starts a comment, `\#` is `#`, and a `\` at the end of a line joins it to the
next, so `deps = pytest # pin` is `pytest`. Keys are compared in lower case, as tox's
configparser lowers them, the spec's key too; sections are compared as written. A key set twice
in a section, a section written twice and a key before the first header are refused, as tox
refuses them; errata keeps the names of the sections and the keys of one section to check it. A
byte order mark is dropped. Factor conditions (`py311: pytest`) and substitutions (`{posargs}`,
`{env:X}`) are returned as written and marked not literal, since tox computes them for an
environment.

**php.** `;` outside quotes starts a comment, so `memory_limit = 128M ; note` is `128M`. A value is
assembled as PHP's parser assembles it: `"double quoted"` strings with `\"`, `\\` and `\$` escapes,
`'single quoted'` strings, and words and the blanks between them; blanks next to a quoted string go,
so `a "b c" d` is `ab cd`. A line PHP refuses, such as one with `=` in its value or a boolean word
as its key, makes the rule unknown. What PHP then computes is returned as written and marked not
literal: `On`, `Off` and the other boolean words, a constant such as `E_ALL`, `${VAR}`, and an
expression of `|`, `&`, `^`, `~`, `!` and parentheses. PHP reads php.ini at startup, before any
extension defines its constants, so it replaces only the constants of the engine and of PHP itself:
the names that start with `E_`, `PHP_`, `PEAR_`, `ZEND_`, `DEBUG_BACKTRACE_` or `UPLOAD_ERR_`, and
`DEFAULT_INCLUDE_PATH`. An extension's constant, such as `M_PI`, `CODESET`, `SIGTERM` or
`SOMAXCONN`, is text, as is any other word, such as `UTC`. That holds for php.ini and the `.ini`
files PHP scans at startup, and errata reads every `.ini` file so, wherever the repository keeps
it, such as `docker/opcache.ini`. PHP reads a `.user.ini` for each request, and an FPM pool file
after the extensions start, when their constants are defined; so for a `.user.ini`, and for a file
whose name does not end in `.ini` that a spec reads with `dialect: php`, such as a pool file
`www.conf`, errata marks every name written as a constant is. `key[] = v` is the key `key`. A key with no
`=` is ignored, as PHP ignores it, and a file with a NUL byte is refused.

**git.** `[section]` and `[section "subsection"]`; the deprecated `[section.subsection]` is the
subsection in lower case. Section and key are compared without regard to case, a subsection as
written. `section: remote, subsection: origin, key: url` and `section: remote.origin, key: url`
name the same entry, as `remote.origin.url` does to git. A section or a key that git would not
accept on its command line does not load. A value is git's value: quotes and escapes read, `#`
and `;` comments dropped, white space at both ends gone, and a tab or carriage return inside
kept, as git 2.45 and later keep it (older git made one outside quotes a space). A key with no
`=` is `true`, as git reads it as a boolean (`git config --get-all` prints an empty line for
it). `include` is not followed, as `git config --file` does not follow it. A line git refuses
makes the rule unknown, and so does a NUL byte, which git reads as the end of a name or a value.

**ansible.** `section` is a group's name for its hosts (`[web]`, also written `[web:hosts]`),
`web:vars` for its variables, or `web:children` for its child groups; the hosts above the first
header are in `ungrouped`.

| Selects | `section` | `host` | `key` |
|---|---|---|---|
| the hosts of a group | `web` | | |
| one host, to check it is listed | `web` | `web1` | |
| a variable of every host line | `web` | | `ansible_host` |
| a variable of one host | `web` | `web1` | `ansible_host` |
| a group variable | `web:vars` | | `ntp_server` |
| the child groups | `prod:children` | | |

Any other combination does not load: a vars section needs `key`, and takes no `host`; a
children section takes neither.

Lines end where Python's `splitlines` ends them: at `\n`, `\r\n` and `\r`, and at `\v`, `\f`,
`\x1c`, `\x1d`, `\x1e`, NEL, LS and PS too. A host line splits as a shell splits words, `#` outside
quotes starting a comment. `host` selects a host line when it is the line's first word as written,
or one of the hosts ansible reads from it: `host: db1` selects `db1:2222`, and `host: web05` selects
`web[01:20]`, at that line, with zeros, steps (`[0:20:5]`), letters (`[a:f]`) and several ranges in
one name as ansible expands them. errata never builds a range's hosts: it walks the pattern against
the name and decides each range by arithmetic, so a range of a million hosts costs its bytes.
Listing a group's hosts (no `host`, no `key`) gives each line's first word, `web[01:20]` as written
and marked not literal. A host ansible refuses is refused: one that ends in `:`, `---`, a range
ansible cannot expand, and a range bound of more than 4300 digits, which Python's `int()` refuses. A
range that holds no host, such as `h[3:1]`, reads no host and none of its line's variables, as
ansible reads none, but its variables must still be `key=value`.

ansible evaluates each value as a Python literal. errata keeps the text of a literal that is not
a string: `8080`, `True` and `[1, 2]` are the text written. A literal whose value Python writes
otherwise is marked not literal, since ansible uses the value and not the text: a number such as
`0x10`, a list or a dict written otherwise than Python's `repr` writes it, such as `[1,2]`,
`["a"]` or `{'a': 1, 'a': 2}`, a tuple, in parentheses or as literals joined by commas
(`x = 1, 2`), which ansible holds as a list, and a set, whose order is
Python's. `[1, 2]` and `{'a': [True, None]}` are literal. errata is sure of a container only when
each string in it is printable ASCII and each key a string, and marks any other. A `#` comment after a literal goes, as
Python drops it, so `x = 8080 # http` is `8080` and `x = [1, 2] # c` is `[1, 2]`. A string
literal is the text Python makes of it: `'x\ty'` has a tab, `'a' 'b'` is `ab`, `b'\x41'` is `A`,
and `r'a\tb'` keeps its backslash. A string errata cannot decode exactly, one with `\N{...}` or a
surrogate escape, makes the rule unknown. A value that is no literal is the text written, a `#`
in it too, as in `pool.org # c` and `f'x'`. A byte that is not UTF-8 is kept, and so is the value
that holds it. errata does not check that a group a vars or children section names is declared.

#### fail2ban

`fail2ban` reads a jail's configuration as fail2ban 1.1's `ConfigReader` reads it, and returns the
one value fail2ban uses for the key in the section, or none. `section` is required:
`section: DEFAULT` reads the defaults. Keys are compared in lower case, as fail2ban lowers them;
sections as written.

```yaml
extract:
  port:      {ini: {files: [etc/fail2ban/jail.d/*.local], section: sshd, key: port}}
  banaction: {ini: {files: [etc/fail2ban/jail.d/*.local], section: sshd, key: banaction}}
```

- Each file is read as configparser reads it in strict mode, with a `;` that a blank comes before
  starting a comment, so `port = 2222 ; ssh` is `2222` and `[a ;b]` is no header. A key or a
  section written twice in one file, a key before the first header and a line with no `=` or `:`
  make the rule unknown, as fail2ban refuses to start on them. A file that is not UTF-8 makes the
  rule unknown too: fail2ban logs it and starts without it, so its values would be ones fail2ban
  never reads.
- With `files:`, errata reads every file fail2ban reads beside the ones named, in fail2ban's order,
  the last write winning: `jail.conf`, then each `.conf` of `jail.d` by name, then `jail.local`,
  then each `.local` of `jail.d` by name, and the same for `fail2ban.conf`. A file of `jail.d`
  whose name starts with a dot, or ends in neither `.conf` nor `.local`, is passed over. So
  `files: [etc/fail2ban/jail.d/*.local]` also reads the `jail.local` beside it, which an earlier
  file cannot override. A file of neither family, files of both families, files in two
  directories, and two files that stand for one name, such as `jail.local` and `jail.local.j2`,
  make the rule unknown. `file:` reads the one file and what it includes.
- The host always holds `jail.conf` (or `fail2ban.conf`), which fail2ban's package ships and reads
  first. When the files errata reads do not hold it, as a repository that keeps only `jail.local`
  and `jail.d` does not, a value written last in a `.local` file is literal, since every `.local`
  overrides every `.conf`. One written last in a `.conf` of `jail.d` is not, since a drop-in only
  the host holds may sort after it, as Debian's `defaults-debian.conf` overrides a `custom.conf`.
  A value the section takes from `[DEFAULT]` is not literal either, and the rule's message says
  why: the host's `jail.conf` may set the key in the section, as Debian's sets
  `[sshd] port = ssh`, which wins over a `[DEFAULT] port = 2222` in `jail.local`. So is a value
  that reads a name `[DEFAULT]` gives the section, or a `%(sec/key)s` name, which `jail.conf`
  could hold under that name. Under `section: DEFAULT`, `[DEFAULT]`'s own keys a `.local` file
  writes are literal, as `jail.local` overrides `jail.conf`. errata reads only the repository: a
  section or a key that only the host's files write has no value.
- A section has every key of `[DEFAULT]` it does not set itself, so a jail that sets no `port`
  has the default's. A section no file writes has no keys.
- `%(name)s` is resolved after every file is read, against the section, then `[DEFAULT]`, through
  any number of levels up to configparser's ten: a default `action` of
  `%(banaction)s[port="%(port)s"]` reads the jail's own `port`. `%(sec/key)s` reads another
  section's key, `%(default/key)s` the default's, `%(__name__)s` is the section's name, and `%%`
  is `%`. configparser looks a name up in lower case, so `%(Sshd/port)s` resolves only where
  `%(sshd/port)s` is written in the same value, as fail2ban resolves it.
- A value whose name errata cannot resolve is returned as written and marked not literal: a name
  no file sets, a name under `known/`, which fail2ban fills from the jail's filter at run time,
  `fail2ban_version` and `fail2ban_confpath`, which fail2ban-client sets, and `%(__name__)s` under
  `section: DEFAULT`, since each jail reads it as its own name. A key under `known/` or of those two
  names does not load, nor does a section `KNOWN/<section>`, which fail2ban fills as it reads. A
  value that refers past ten levels, as a name that refers to itself does, and a `%` that is
  neither `%%` nor `%(name)s` make the rule unknown, as fail2ban refuses them.
- Where the filter does not set the key of `%(known/key)s`, fail2ban reads a key of that name, else
  the section's key as it was before the last file that set it, else `[DEFAULT]`'s. errata resolves
  that value as fail2ban would, and when fail2ban would refuse it, as `[DEFAULT] k = %(known/k)s`
  loops, the rule is unknown, not merely not literal. errata leaves the value not literal without
  refusing it when a file writes the key in the section `[KNOWN/<section>]`, which fail2ban mixes
  in, and when the files read do not hold `jail.conf`, which may give the section the key.
- `[INCLUDES]` `before` and `after` read the files they name, one a line, before and after the
  file, each followed by the `.local` beside it when there is one. A relative path is read from the
  file's directory, and a path under `/etc/fail2ban` below the directory that stands for it: the
  directory of `jail.conf`, or the one above `jail.d`. A missing `.local` is passed over, as
  fail2ban's own files name `paths-overrides.local` without shipping it. Any other missing file, a
  path outside the repository and a path with a `%` make the rule unknown: fail2ban passes over a
  missing file, but the host may hold it, as Debian's `paths-debian.conf`, so add it to the
  repository. Includes that nest more than 32 deep, as a file that includes itself by another path
  such as `./jail.conf` does, and files read more than 10000 times in all, the includes counted at
  each read, make the rule unknown. fail2ban has neither bound: it nests such a file until Python's
  recursion limit ends the read.
- An action with parameters, such as `nftables[type=allports]`, is returned as written, so a rule
  can compare it or `split` it. In a template, a value inside one of the engine's blocks is not
  literal, and so is a default under a section that only such a block writes, and every key of a
  file that an include inside such a block names.

errata does not read the conditional sections of action and filter files (`[Init?family=inet6]`),
which make the rule unknown, nor the filter and actions a jail names. Each refusal names the file
and the line.

### `properties`

`properties` reads a file as `java.util.Properties.load` does: `=`, `:` or white space between
key and value, `\` at the end of a line to continue it, `\uXXXX`, `\t`, `\n`, `\r` and `\f`
escapes, and `#` and `!` comments. A `\` before any other character is dropped. The value is at
the line where its key starts. `key` is the key after its escapes are read, matched as text, so
`server.port` is the key `server.port`. Java keeps the last value of a key set twice; errata
returns every one. A `\u` without four hex digits makes the rule unknown, as Java throws. A
surrogate pair written as two escapes is its one character. A surrogate escape that no escape
pairs, such as `\uD83D` with no low surrogate escape after it or `\uDE00` alone, makes the rule
unknown, naming the escape: Java keeps it as a character of its own, which UTF-8 cannot hold.

Java's loaders read a file's bytes in different encodings, so a key or a value that holds a byte
above 0x7F means different text to each. `encoding` names the loader's:

| `encoding` | reads as | for |
|---|---|---|
| `iso-8859-1` | each byte is the character of its value, so `é` written as UTF-8 reads as `Ã©` | `java.util.Properties.load(InputStream)`, and Spring Boot's `application.properties` |
| `utf-8` | UTF-8; a file with a byte that is not UTF-8 makes the rule unknown, in a comment too, since `ResourceBundle` then reads the file as ISO 8859-1 from about that byte on | `ResourceBundle` on Java 9 and later, and `Properties.load(Reader)` with a UTF-8 reader, as Spring's `@PropertySource(encoding = "UTF-8")` and `PropertiesLoaderUtils` with an `EncodedResource` read |
| left out | a byte above 0x7F in the value of the key, or in any key when `key` is not ASCII, makes the rule unknown, with the line named | a file whose loader the check does not name |

A `\u00e9` escape is `é` under all three, and is how `Properties.store(OutputStream)` writes it.
Any other `encoding` does not load. With it left out, a byte above 0x7F in a comment, in the value of another key or in a key when `key` is ASCII
lets the file read on: under ISO 8859-1 and UTF-8, the encodings Java's loaders read, it changes
nothing the check selects. Lines are numbered at `\n`, `\r\n` and a lone `\r`, as the
[XML values](#xml-values) says every kind numbers them. Spring's `application-<profile>.properties`
files are plain files: name the one to read, errata does not merge profiles. errata reads the
value Java reads, which is literal, with two exceptions. Spring Boot and Log4j fill in `${name}`
from their own properties and the environment, so in `application.properties`,
`bootstrap.properties`, their `-profile` files such as `application-prod.properties`,
`log4j2.properties`, `log4j2-test.properties` and `log4j.properties`, a value with `${` is marked not
literal: `server.port=${PORT:8080}` is not the text to Spring. And in a template file, as
[`ini`](#ini) says, read as the file it renders, so `application.properties.j2` is marked as
both. A placeholder that Maven's resource filtering fills in, `${project.version}` or
`@project.version@` in any file, is returned as written: the pom, not the file, turns filtering
on, and errata reads only the file.

### `tool_version`

`tool_version` returns every version of one tool that the repository pins, each with its file
and line, so one rule says that the Node version of the image and of every pin agree:

```yaml
checks:
  - id: node-agrees
    reason: The image and a developer's shell run one Node.
    scope: repo
    extract:
      pins: {tool_version: {tool: node}}
      image: {regex: {file: Dockerfile, pattern: '^FROM node:([\d.]+)'}}
    agree: [pins, image]
```

Without `files`, it walks the repository and reads every file of the table below that pins the
tool, wherever it is: a directory's files in the table's order, then its subdirectories, each by
name. The walk enters no directory of the list below, wherever it is, since each holds files the
repository installs, downloads, builds or keeps for its tools, and a pin there is another
project's; `.errata/witness` is a directory `witness` in a directory `.errata`, each name in any
case, and holds the fixtures of [witnesses](#witness). Every other name of the list matches
byte for byte, the same on every OS. Nor does it enter a directory below the root that holds an entry named `.git`, a file
or a directory: a submodule, a worktree or a repository of its own, whose pins are another
project's too. It does not read `.gitignore`. It does not enter a symlink to a directory, so a pin
below one is not found; a symlink at a pin's name is read as `file` reads one, followed when it
ends inside the repository and refused when it leads out, and passed over when it dangles inside.
Several links to one file read it once, and give its versions at each link's path. In a sparse
checkout the walk makes the rule unknown, naming the sparse checkout, at a directory where the
checkout leaves out a file of the table or a directory the walk would enter, since a clone holds a
pin there; what it leaves out inside a directory of the list below changes nothing. A walk in a
repository whose git index errata cannot read is unknown too, since the index says what the
checkout leaves out, and so is a walk where `GIT_DIR` or `GIT_WORK_TREE` is set and no `.git`
holds the root or a directory above it, since git may then take a repository errata does not
read. A walk that
passes a limit, meets a path over 4096 bytes or a directory it cannot open or read makes the rule
unknown (see [Limits](#limits)). `files` names the files instead, and each one it names must exist, inside a
skipped directory or a submodule too. errata reads a file by its name, so a file the table does
not name, or one that pins another tool, does not load. The files one extractor reads hold at most
its `max_bytes` in all, as one file does: a repository's pins are small files, and a walk that
finds many, or copies of one large file, costs no more than reading one file of that size.

| Directory | Why |
|---|---|
| `.git` | git's own store: objects, refs and hooks, no file of the working tree |
| `node_modules` | the packages npm, Yarn and pnpm install, each with pins of its own |
| `bower_components` | the packages Bower installs |
| `.yarn` | Yarn's cache and its own releases |
| `.pnpm-store` | pnpm's store of packages |
| `vendor` | dependencies Go, Composer and Bundler copy into the repository, each with its own go.mod or version files |
| `.venv` | a Python virtual environment, with the packages installed in it |
| `venv` | a Python virtual environment, by the other name python -m venv is given |
| `.tox` | the virtual environments tox builds |
| `.nox` | the virtual environments nox builds |
| `.direnv` | the environments direnv builds |
| `__pycache__` | Python's compiled files |
| `.terraform` | the providers and modules terraform init downloads |
| `.gradle` | Gradle's caches |
| `.cache` | the caches tools keep in the repository |
| `testdata` | test fixtures, which the go command passes over too: a fixture is no claim of the repository |
| `.errata/witness` | the fixtures of witnesses, each a break planted for a check to report false on, which globs pass over too |

| File | Tool | Read as |
|---|---|---|
| `.tool-versions` | the tool each line names | asdf and mise: a tool, then its versions, the first wanted and each after it a fallback; every version is a value |
| `.sdkmanrc` | the candidate each line names | SDKMAN!: `candidate=version` on each line |
| `.nvmrc`, `.node-version` | `node` | the first version |
| `.python-version` | `python` | pyenv: the first word of every line, each a version pyenv activates |
| `runtime.txt` | `python` | Heroku: `python-3.12.1` on the first line; the value is `3.12.1` |
| `.ruby-version` | `ruby` | the first version, `ruby-3.3.0` as written |
| `.go-version` | `go` | the first version |
| `go.mod` | `go` | as the go command picks its Go: the `toolchain` directive's version when there is one (`toolchain go1.22.3` gives `1.22.3`, `default` stays `default`), and the `go` directive's when there is none |
| `.terraform-version` | `terraform` | the first version |
| `.java-version` | `java` | the first version |
| `rust-toolchain` | `rust` | rustup: a file that parses as TOML is read as `rust-toolchain.toml` is; a file of one line that does not is the legacy form, that line the channel |
| `rust-toolchain.toml` | `rust` | `toolchain.channel`; a toolchain given by `path` has none |
| `.bazelversion` | `bazel` | the first version |
| `.bun-version` | `bun` | the first version |
| `VERSION` | the tool the spec names | the first version; only when `files` names it, since the file names no tool |
| `package.json` | the tool `engines` names, and the package manager | `engines.<tool>`, and `packageManager`'s version when its name is the tool (`pnpm@9.1.0+sha512...` gives `9.1.0`); only when `files` names it |
| `pyproject.toml` | `python` | `project.requires-python` and Poetry's `tool.poetry.dependencies.python`; only when `files` names it |
| `Cargo.toml` | `rust` | `package.rust-version` and `workspace.package.rust-version`; `rust-version.workspace = true` gives nothing, since the workspace's line holds the version; only when `files` names it |

The search leaves the three manifests out because they state a range a tool must satisfy, such as
`>=20`, not the version a repository pins. A file of one version gives the first field of its first
line that holds one, and a later line is no value, since nvm, rbenv, goenv, tfenv, jenv, bazelisk
and bun read nothing after it. In every file of lines a `#` starts a comment, a blank line is passed
over, and fields are split at white space, so a CRLF file reads as an LF one. A version comes back
as the file wrote it: `v20.11.1`, `20` and `>=20` are three texts, and the reader does not compare
them as versions.

`tool` is spelled as the tool's command is: `node` and `go`. asdf's plugins are named `nodejs` and
`golang`, and a `.tool-versions` line under either name pins the tool; `tool: nodejs` and
`tool: golang` do not load, and the message names the spelling to write. A tool the table does not
name, such as `maven`, is read from `.tool-versions` and `.sdkmanrc`. `tool` holds letters, digits
and the characters `._-:/@+`, so a mise backend such as `npm:@biomejs/biome` loads, and at most 64
bytes.

A version that names no version until a tool resolves it is not literal (see
[Values a file only computes](#values-a-file-only-computes)):

| Version | Read by |
|---|---|
| `system` | asdf, mise, pyenv, rbenv, nvm, goenv, jenv: the version installed outside the version manager |
| `latest`, `latest:18`, `latest-1` | asdf and mise, tfenv, bazelisk |
| `lts`, `lts/*`, `lts/iron`, `node`, `stable`, `unstable`, `iojs` | nvm and mise: an alias that moves with each release |
| `ref:v1.2`, `path:~/src/node`, `prefix:1.2`, `sub-1:latest` | asdf and mise: a build from a git ref or a directory, or the newest of a prefix |
| `min-required`, `latest-allowed` | tfenv: read from the Terraform code |
| `rolling`, `last_green`, `last_rc`, `last_downstream_green` | bazelisk |
| `stable`, `beta`, `nightly`, and each with a host such as `stable-x86_64-unknown-linux-gnu` | rustup: a channel that moves; `nightly-2024-01-01` names one build and is literal |
| `default` | go.mod's `toolchain default` |

A file its tool refuses makes the rule unknown: a `go.mod` the go command refuses, as
golang.org/x/mod/modfile parses it (an unknown directive, a second `go` line), an `.sdkmanrc` line
without `=` or with no version, a `runtime.txt` that does not start with `python-`, a TOML or JSON
file that does not parse, a file of one version (each file the table reads as the first version,
`.python-version`, `runtime.txt`, a legacy `rust-toolchain`) that holds none, only blank lines and
comments, a TOML date or time where the version goes, such as `channel = 2024-01-01`, which rustup,
Cargo and the Python tools refuse as no string, and a version that is empty or holds a control
character, a direction control such as U+202E, a line or paragraph separator or a byte that is not
UTF-8. A byte order mark at the start of a file of lines is dropped, as errata's other readers drop
it, and so is one at the start of `package.json`, `Cargo.toml`, `rust-toolchain` and
`rust-toolchain.toml`, as npm, Cargo and rustup skip it. `pyproject.toml` keeps it and does not
parse, as Python's tomllib refuses it.

Each file is read up to `max_bytes`, and the versions of all the files hold at most `max_bytes`
bytes and 100000 values in all. A file of lines is read in one pass that keeps only the versions,
so it needs no node limit: at 32 MiB on the build node the densest shapes take 0.2 s to 1.1 s and
at most 110 MB, a line of 16 million versions refused at the value limit among them. The JSON and
TOML files have the node limit of their format, and a `go.mod` a limit of its own, under [Limits](#limits).

### `package_version`

`package_version` returns the version the package gives itself in each of its manifests, each with
its file and line, so one rule says that a release names one version everywhere:

```yaml
checks:
  - id: version-agrees
    reason: The npm package, the wheel and the VERSION file the image reads name one release.
    scope: repo
    extract:
      release: {package_version: {}}
    agree: [release]
```

Without `files`, it reads each manifest of the table below that the repository root holds, in the
table's order, and passes over one the root does not hold. It reads a name only as the table spells
it, as the root's listing gives it, so on a file system that folds case, as macOS and Windows ship
theirs, a `version` directory or a `Package.json` is not read as `VERSION` or `package.json`. A
directory at a manifest's name, or a symlink inside the repository to one, is passed over too, and
so is a symlink that dangles inside the repository; any other symlink is read as `file` reads one.
It does not walk the repository: a manifest below the root, such as a workspace member's, is another
package's, with a version of its own. `files` names the manifests instead, below the root too, at
most 64 of them, and each one it names must exist and be a file. errata reads a file by its name, so
a file the table does not name does not load. The files one extractor reads hold at most its
`max_bytes` in all, as one file does.

| File | Read as |
|---|---|
| `package.json` | `version`, the version npm publishes; a package.json without one, such as an application's, gives nothing. A byte order mark at its start is skipped, as npm skips it |
| `pyproject.toml` | `project.version` (PEP 621). When `project.dynamic` lists `version`, the build backend computes it, and the value is not literal, at that entry's line; under Poetry's backend, `build-backend = "poetry.core.masonry.api"`, poetry-core fills it from `tool.poetry.version`, which is then the value. A file with neither is Poetry's form before PEP 621 and gives `tool.poetry.version`. With `enable = true` under `[tool.poetry-dynamic-versioning]`, that plugin replaces `tool.poetry.version` from a git tag at build time, so the version the file writes, often `0.0.0`, is a placeholder and not literal. A byte order mark is refused, as Python's tomllib refuses it |
| `Cargo.toml` | `package.version`, and `workspace.package.version`, the version a workspace's members inherit. `version.workspace = true`, or `version = { workspace = true }`, inherits it: from the same file's `workspace.package.version` when it holds one, which is then the one value, and otherwise from a Cargo.toml further up, which errata does not look for, so the value is not literal, at the line of `workspace = true`. A file with a `[workspace]` table is its own workspace's root, so one that inherits a version it does not set is refused, as Cargo refuses it. A byte order mark at its start is skipped, as Cargo skips it |
| `VERSION` | the first field of the first line that holds one, as `tool_version` reads the file: a `#` starts a comment, and a blank line is passed over |

A version must be a string: a TOML `version = 1.0`, a JSON `"version": 1` or a table is refused,
since npm, the Python build tools and Cargo refuse it. So is a TOML date or time, such as
`version = 1979-05-27`, which Python's tomllib reads as a date and Cargo refuses, and a
`pyproject.toml` that sets `project.version` and lists it in `dynamic` too, which PEP 621 forbids.
Cargo refuses a `package.version` table other than `{ workspace = true }`, and so does errata. A
version that is empty or holds a control character, a direction control, a line or paragraph
separator or a byte that is not UTF-8 makes the rule unknown, as does a JSON or TOML file that does
not parse, past the node limit of its format (see [Limits](#limits)), and a `VERSION` file of only
blank lines and comments.

The text of a not literal version the build computes is the line that says so, as the file wrote
it, with the spaces and tabs around it taken off: `dynamic = ["version", "readme"]`, or
`version = { workspace = true }`, a comment after it on the line included. In a `dynamic` list
written over several lines, it is the line of the `"version"` entry, such as `"version",`. That
line is no version, so the check above does not apply to it: TOML allows a tab between a key and
its value as well as a space. The reports escape what a terminal or a viewer would act on in
it. A placeholder that `poetry-dynamic-versioning` replaces is the version the file writes, and
the check applies.

The version a lockfile records for the package itself, and every version of a package it depends
on, are [`dependency`](#dependency)'s to read.

A rule that compares a member of a Cargo workspace or a package with a dynamic version lists the
extractor in `skip_not_literal`, and names the file that holds the version: the workspace's
`Cargo.toml`, or the file the build backend reads, through a regex or toml extractor.

#### The tag on HEAD

`tag` reads the git tags of the commit HEAD names as well, after the files. Its value is a prefix:
each tag on that commit whose name starts with it gives the rest of its name as a version, at the
tag's ref, such as `refs/tags/v1.4.0`. `tag: v` reads the tag `v1.4.0` as `1.4.0`, `tag: api/v`
reads a monorepo's `api/v2.0.0` as `2.0.0`, and `tag: ""` reads every tag on HEAD as it is named.
A tag that is the prefix alone names no version and is passed over. The ref names the tag, not a
file of the tree: in the text report it reads `refs/tags/v1.4.0`, and in SARIF it is the artifact
of the result with no region, a path that holds no file in the checkout, so a viewer that opens the
file to show or fingerprint the result finds none. An annotated tag is on the
commit it points at, as `git tag --points-at HEAD` lists it. Without `tag`, no tag is read.

```yaml
checks:
  - id: release-is-tagged
    reason: The release job publishes the tag's version; a manifest left behind ships another.
    scope: repo
    extract:
      release: {package_version: {files: [package.json, pyproject.toml], tag: v}}
    agree: [release]
```

errata reads the tags from git's files and runs no git, as
[ADR 0002](adr/0002-errata-reads-configuration-and-never-runs-it.md) has it: HEAD, the tags under
`.git/refs/tags`, `.git/packed-refs`, and, for an annotated tag that `packed-refs` does not peel,
its tag object, loose or in a pack. In a worktree it reads the worktree's HEAD and the tags of the
repository it belongs to. A root below the top of its repository reads that repository's tags, and
so does a witness, since a fixture holds no `.git`.

The tag on HEAD is the one compared, not the newest: a manifest is bumped before the tag is cut, so
the newest tag lags behind every manifest between releases. A commit no tag names gives no version
from the tags, so the rule above compares the manifests alone between releases and the tag with
them on the release commit. `agree` with one value has nothing to compare and is unknown, so such a
rule reads two manifests or more, or another extractor beside them.

A shallow checkout that holds no tag makes the rule unknown: CI often clones with a depth and
without tags, as `actions/checkout` does by default, and errata cannot tell a commit no tag names
from a tag the clone left out. Fetch the tags, with `fetch-tags: true` for `actions/checkout` or
`git fetch --tags`, or clone the whole history. A full clone with no tag gives none. A repository
that keeps its refs in a reftable, a ref or a packed-refs line git would not write, a tag that leads
through more than 16 tag objects, and an object that is in no loose object and no pack of the
repository, as in a clone that borrows objects through alternates, make the rule unknown too. A ref
name is held to what git's `check-ref-format` takes, in packed-refs, below `.git/refs/tags` and as
the target of a symbolic ref or of HEAD, so no ref leads out of the repository; and `.git/refs`,
`.git/refs/tags` and `.git/objects/pack` are refused when they are symlinks, which git follows,
since the names listed there would be read as refs of a directory anywhere on the machine. The
bounds are under [Limits](#limits).

### `dependency`

`dependency` returns one package's version in every manifest and lockfile `files` lists, the way
`env` asks every reader for one variable, so one rule says that a dependency pinned in several
places agrees:

```yaml
checks:
  - id: zod-in-range
    reason: The lockfile installs a zod that the app and the SDK both accept.
    scope: repo
    extract:
      zod: {dependency: {name: zod, files: [package.json, package-lock.json, clients/js/package.json]}}
    agree: [zod]
    compare: semver
```

A manifest states a range, the versions it accepts, such as `^3.22.0`; a lockfile states the
version the package manager resolved, such as `3.22.4`. Each value says which it is, and names its
reader and the part of the file it stands in, so an `agree` failure lists which file pins which
version:

```console
FALSE zod-in-range (repo)
  why:  The lockfile installs a zod that the app and the SDK both accept.
  said: agree: the version "4.0.1" does not satisfy the range "^3.22.0"
          "^3.22.0" (range >=3.22.0 <4.0.0-0) at package.json:5 from package.json dependencies (range) (zod)
          "4.0.1" (version 4.0.1) at package-lock.json:14 from package-lock.json packages (resolved) (zod)
```

Under `compare: semver` every version among the values must satisfy every range (see
[`compare`](#compare)). `only: range` keeps the ranges alone and `only: resolved` the resolved
versions alone, so `assert` can test one against the other with `semver_satisfies`. The same rule
holds for a Rust workspace, since the Cargo.toml reader hands back the range Cargo reads (below):

```yaml
extract:
  asked: {dependency: {name: tokio, files: [Cargo.toml], only: range}}
  locked: {dependency: {name: tokio, files: [Cargo.lock], only: resolved}}
assert: locked.all(v, asked.all(r, semver_satisfies(v, r)))
```

errata's semver reads a range by npm's rules where the ecosystems differ (see
[`compare`](#compare)), so a reader whose tool reads a range otherwise hands back the range the
tool reads, written so that semver reads it the same way:

| Ecosystem | The file writes | The value | Why |
|---|---|---|---|
| Cargo | `tokio = "1.38"`, `"1.2, <1.5"` | `^1.38`, `^1.2, <1.5` | Cargo reads a comparator with no operator as `^`, so 1.40.0 satisfies `1.38`; a wildcard such as `1.*` is left as it is |
| Composer | `~1.2` | `~>1.2` | Composer's tilde of two numbers runs to the next major, >=1.2 <2.0, where npm stops at 1.3; a tilde of three numbers reads alike in both |
| Composer | `7.1`, `=7.1` | `==7.1` | a bare version is that version alone, where npm reads `7.1` as every 7.1 release |
| Composer | `^3.0@dev`, `1.0 \| 2.0` | `^3.0`, `==1.0 \|\| ==2.0` | a stability flag says which releases Composer may pick, not which versions, and is cut; a single `\|` is `\|\|` |
| Composer | `@dev` | `*` | a stability flag alone is any version at that stability |
| RubyGems | `"7.1"`, `"= 7.1"` | `==7.1` | a bare version is that version alone |
| Poetry | `foo = "1.2"`, `{ version = "1.2" }` | `==1.2` | a bare version is that version alone; `^`, `~` and `~=` read alike in Poetry and in semver |
| NuGet | `1.2.3`, `[1.2.3]`, `[1.0,2.0)`, `(,2.0]` | `>=1.2.3`, `==1.2.3`, `>=1.0 <2.0`, `<=2.0` | NuGet reads a bare version as that version or any above it, and writes an interval with brackets; a floating version such as `1.*`, whichever match a feed holds at restore, is not literal |

npm's, pnpm's and Yarn's ranges, PEP 508 requirements, which always write an operator, and every
resolved version but a requirements file's pin, which loses its `==` (below), are the text the
file wrote.

`files` is required. It reads as `env`'s does: each entry a file, which must exist, or a glob
matched against the files git tracks (see [A set of files](#a-set-of-files)), and each file is read
by the reader its name chooses, from the table below. A file no reader reads does not load
when an entry names it, and makes the rule unknown when a glob matches it. The files hold at most
`max_bytes` in all, and so do the values.

`name` is the package as its ecosystem names it: `golang.org/x/mod`, `@types/node`, `requests`,
`serde`, `rails`, `monolog/monolog` or `Serilog`. Python's readers compare names as PEP 503
normalizes them, so `Requests_OAuthlib` and `requests-oauthlib` are one package, and Composer's and
NuGet's in any case; the others compare them as written. The value is the text the file wrote,
`v0.42.0` in a go.mod, `>=2.31,<3` in a requirements file, `~> 7.1` in a Gemfile, but for the ranges
the table above rewrites. errata reads no registry, so a range the file takes from elsewhere is not
literal (see [Values a file only computes](#values-a-file-only-computes)).

`module: true`, in place of `name`, returns the module path each go.mod's `module` directive
declares, so a rule can check that the import path the docs give is the module's. It reads go.mod
files only, and takes no `only`.

| File | Reader | Read as |
|---|---|---|
| `go.mod` | go.mod | each `require` of the package (resolved), and each `replace` of it, with the version it is replaced by; a replace by a directory, or by another module such as a fork, whose version is not the package's, is not literal, and a replace of one version, `replace x v1.1.0 => ...`, gives nothing when the file requires no such version, since it then does nothing. A version written in a form that is not canonical, such as `v1`, `v1.2` or `v1.2.3+meta`, is a query the go command resolves through the module proxy and writes back, `v1` to the latest v1 release: errata gives it as written and not literal, and a replace whose own or required version is such a query may apply, so it is not literal either. Go keeps no lockfile: since Go 1.17 a module's go.mod requires every module its build needs at the version the build selects, so both are resolved. Parsed with golang.org/x/mod/modfile, as the go command parses it |
| `go.work` | go.work | each `replace` of the package, which overrides it in every module of the workspace; a go.work requires nothing, so a replace of one version counts whichever version the modules require. A version written in a form that is not canonical, such as `v1`, which the go command reads as `v1.0.0`, is given as written and not literal |
| `package.json` | package.json | the range `dependencies`, `devDependencies`, `peerDependencies` and `optionalDependencies` give it. A protocol, such as `workspace:*`, `file:`, `npm:` or `git+https:`, a GitHub shorthand such as `user/repo`, and a dist-tag such as `latest` are not literal, and so is an empty range, which npm reads as any version and errata writes as `""`. An alias, `"zod-old": "npm:zod@^3.20.0"`, installs zod under another key and gives `^3.20.0` for zod. The package's own `version` is `package_version`'s |
| `package-lock.json`, `npm-shrinkwrap.json` | package-lock.json | from lockfile version 2 on, the version of each copy `packages` installs, such as `node_modules/zod` or `node_modules/a/node_modules/zod`, and of the package's own entry, `""`, or a workspace's, which name it by `name`; in version 1, each entry of the nested `dependencies`. The `name` and `version` at the top are the package's own too. An alias's entry names the package it installs, by its `name` from version 2 on and by a version `npm:zod@3.20.2` in version 1. A version that is a URL, as a package from git records, is not literal |
| `pnpm-lock.yaml` | pnpm-lock.yaml | each key of `packages` that names the package: `/zod/3.22.4` in lockfile version 5, `/zod@3.22.4` in 6 and `zod@3.22.4` from 9 on, without the peers a key ends in. A key from a path, git or a tarball, such as `foo@file:../foo`, names no version and is not literal |
| `yarn.lock` | yarn.lock | the `version` of each entry whose descriptors name the package, in Yarn 1's own format and in the YAML of Yarn 2 and later. A workspace's, a link's or a portal's entry, `name@workspace:.`, `name@link:../foo` or `name@portal:../foo`, records `0.0.0-use.local`, no version, and is passed over. An alias, `zod-old@npm:zod@^3`, names zod |
| `pyproject.toml` | pyproject.toml | the specifiers of each PEP 508 requirement of `project.dependencies`, `project.optional-dependencies`, `dependency-groups`, `build-system.requires`, `tool.uv.dev-dependencies` and each group of `tool.pdm.dev-dependencies`, such as `>=2.31,<3`, without the extras and the marker; a requirement from a URL, `name @ https://...`, is not literal. Poetry's `tool.poetry.dependencies`, `tool.poetry.dev-dependencies` and each group's `dependencies`: a string, or the `version` of a table, read as Poetry reads it (above). A requirement without a specifier, or a table without a version, from git or a path, gives nothing |
| `requirements*.txt`, `requirements*.in`, `constraints.txt`, and each `.txt` and `.in` file in a directory named `requirements`, such as `requirements/base.txt` | requirements | the specifiers of each line's PEP 508 requirement, at the line they start on. In a `.txt` file, a requirement that pins one version, `requests==2.31.0`, is that version, `2.31.0`, resolved: pip installs exactly it, and pip-compile writes its output as such pins. In a `.in` file, pip-tools' input, a pin is what a person asks for, which pip-compile then resolves, so it stays a range. A pin with a wildcard, `==2.31.*`, stays a range. A `\` at the end of a line that is not a comment joins the next line to it with nothing between, as pip joins them, and so does one on the last line; a `#` at the start or after a blank then starts a comment, which takes in any line a `\` joined after it; a line that starts with `-`, such as `-r` or `-e`, names no version, and the options after a requirement, such as `--hash=` after a space or a tab, are not part of its range. A `${VAR}`, which pip takes from the environment, is not literal |
| `poetry.lock`, `uv.lock` | poetry.lock, uv.lock | the `version` of each `[[package]]` named for the package; uv lists the project itself too |
| `Cargo.toml` | Cargo.toml | the range each of `[dependencies]`, `[dev-dependencies]` and `[build-dependencies]` gives it, each under `[target.<cfg>]` too, and `[workspace.dependencies]`: a string or a table's `version`, read as Cargo reads it (above), the key or a renamed dependency's `package =` naming it. `[patch]` is not read: it replaces a package's source, most often with git or a path, which names no version. `{ workspace = true }` inherits the workspace's and is not literal, with the line of its `workspace = true` as the file wrote it as the text, such as `serde = { workspace = true }`, unless the same file's `[workspace.dependencies]` gives the package, which is then the value |
| `Cargo.lock` | Cargo.lock | the `version` of each `[[package]]` named for it, the workspace's own packages included |
| `Gemfile` | Gemfile | each requirement of a `gem` statement for the package: `gem "rails", "~> 7.1", ">= 7.1.2"` gives two values, each read as RubyGems reads it (above). A Gemfile is Ruby, so errata reads it with its lexer (see [`comment`](#comment)) and runs nothing: a string with `#{}` and a requirement that is no string, such as a constant, are not literal, the options after the requirements, such as `require: false`, give nothing, and a gem a method or a loop declares, or one whose name or requirements are written as `%q(...)`, is not read |
| `Gemfile.lock` | Gemfile.lock | the version of each gem in the `specs:` of a `GEM`, `PATH`, `GIT` or `PLUGIN SOURCE` section, without the platform after a `-`, as in `nokogiri (1.16.2-x86_64-linux)`. The ranges of a gem's own dependencies, indented below it, and the `DEPENDENCIES` section, which copies the Gemfile, are not read |
| `composer.json` | composer.json | the range `require` and `require-dev` give it, read as Composer reads it (above); `self.version`, the root package's version, and a branch, such as `dev-main` or `2.x-dev`, are not literal |
| `composer.lock` | composer.lock | the `version` of each package of `packages` and `packages-dev`; a branch installed, such as `dev-main`, is not literal |
| a project whose extension ends in `proj`, such as `App.csproj`, `App.fsproj` or `App.vbproj`, and `Directory.Packages.props`, `Directory.Build.props` and `Directory.Build.targets` | MSBuild | the `Version` and `VersionOverride` of each `PackageReference`, `PackageVersion` and `GlobalPackageReference` of an `ItemGroup` that names the package, as an attribute or an element, read as NuGet reads it (above), with the item type as the part of the file. The file is read alone and not evaluated: a range under a `Condition`, a `Choose` or a `Target`, one an `Update` sets, and one that reads a property such as `$(Version)`, an item or an escape are not literal. A package item inside `ProjectExtensions`, a `UsingTask`'s `Task`, or the value of a property or of metadata gives none, since MSBuild does not parse it as one. The [`msbuild` plugin](#the-msbuild-plugin) evaluates a project with its imports |
| `packages.lock.json` | packages.lock.json | the `resolved` version of the package under each target framework of `dependencies`, with the framework, such as `net8.0`, as the value's condition |
| `packages.config` | packages.config | the `version` of each `<package>` whose `id` names it (resolved) |
| `Chart.yaml` | Chart.yaml | the `version` of each of `dependencies` whose `name` is the package, never its `alias`, as the file writes it. Helm reads it with Masterminds semver as a constraint, whose syntax is not errata's (`~> 1.2` is below 1.3 there), so it is not literal unless it names one release: three numbers, with a `v` or not, and a SemVer pre-release or not, such as `17.3.14` or `v1.2.3-rc.1`. `1.2`, `~17.3.0`, `>= 1, < 2`, `1.2.3+build` and `1.2.3-01` are not literal. Neither is any version of a chart whose `apiVersion` is not `v2`, since Helm takes a `v1` chart's dependencies from its `requirements.yaml` when it has one. A dependency with no version, as a chart in a directory may have, gives nothing, and so does a file whose first document, the one Helm reads, is empty. |
| `Chart.lock` | Chart.lock | the `version` of each of `dependencies` whose `name` is the package, not literal unless it names one release, as in `Chart.yaml`. In both files a plain version Helm's YAML 1.1 reads as other text, such as `1.10`, is not literal |
| `pom.xml` | pom.xml | the `version` of each `dependency` of `dependencies` and `dependencyManagement` named `groupId:artifactId`, each under a profile too; a version in brackets or parentheses, `[1.0,2.0)`, is a range, and any other is resolved. `${...}` expands from the file alone: its properties and the project's groupId, artifactId and version, or its parent element's. A version that reads anything else, such as a parent's property, `${env.X}` or the CI friendly `${revision}`, or a property a profile sets, is not literal and as written, and so is every version under a profile and one whose dependency a profile declares again in the same list, compared once both are expanded, an empty `<classifier/>` dropped in `dependencies`; when the coordinates of either do not expand, any dependency a profile declares in the list counts. In `dependencies` a version is not literal either when another dependency of the file names its artifact, compared the same way, or when a parent declares it under a key Maven does not merge, such as `<classifier/>` beside none: Maven keeps both and builds with the higher version. For that the reader follows a literal version's parents as Maven finds them in the repository: at `relativePath`, `../pom.xml` when it is left out, the `pom.xml` of a directory, with the parent element's groupId, artifactId and version as written and packaging `pom`, up to 32 deep, the parents' bytes counted in `max_bytes`. A parent at an empty `relativePath`, named by a version range, not in the repository or another POM, and a cycle or a deeper chain, are refused: Maven then reads the parent from a repository, which errata does not, or refuses the build. A dependency without a version gives none, and one whose groupId or artifactId errata cannot expand is refused. The [`maven` plugin](#the-maven-plugin) reads the effective version across parents and BOMs |
| any other `*.yaml` or `*.yml` file that holds an Argo CD or Flux object | gitops | the chart versions of the Argo CD and Flux resources it holds, each a range, since both tools take a semver range there: the `targetRevision` of each source Argo CD syncs from of an `Application` or `ApplicationSet` whose `chart` is the package, filled from the list generators as [`gitops`](#gitops) reads it, and the `version` of a Flux `HelmRelease` (`chart.spec`) or `HelmChart` of it. A placeholder no element fills, a `{{ }}`, a `${name}` and a range other than one exact version of three numbers, which Masterminds semver reads otherwise, are not literal. So is a version under a tag errata does not know, and each version of a chart whose name is under one, which is read whatever its text; a document under such a tag that is no mapping, such as `--- !Include apps.yaml`, makes the rule unknown. A file only a glob matches that holds Kubernetes objects (each document has an `apiVersion` and a `kind`, and a null one, `~`, is passed over), none of them an Argo CD or Flux object, holds no dependency. Any other YAML file with no such object makes the rule unknown, as a file of no other row does: one an entry names outright, a values file, a file of no document. A row after gitops that matches the file's name reads a file the gitops row declines. A Flux chart's `version` from a `GitRepository` or a `Bucket` is not literal, since Flux builds the chart at the version its `Chart.yaml` writes |

The JSON, TOML and YAML files hold to the node limits of their formats, and go.mod and go.work to
theirs (see [Limits](#limits)). A file that does not parse, or that writes a range or a version as
anything but a string, which its tool refuses too, makes the rule unknown, and so does a value that
is empty or holds a control character. The text of a Cargo dependency that inherits the
workspace's range is its line, and that line takes no such check, since TOML puts a tab between a
key and its value as readily as a space; the reports escape what a terminal or a viewer would act
on in it. A TOML date or time, such as `x = 1979-05-27` in a Cargo.toml
or `version = 1979-05-27` in a lockfile, is no string. A byte order mark is skipped where the file's
tool skips one: in npm's and Cargo's files, the line files and the Gemfile. Python's TOML files and
Composer's JSON refuse one, as their tools do.

### `envfile`

`envfile` reads a dotenv file as docker compose reads its `.env` file and a service's
`env_file:`, with the rules of compose-go v2.16.2, the parser compose uses. `name` selects one
key; without it the extractor returns the values of every key, in file order. Each value is at
the line of its key.

```yaml
extract:
  port: {envfile: {file: .env, name: API_PORT}}
  every: {envfile: {file: deploy/app.env}}
```

- An assignment is `KEY=value`, `export KEY=value` or `KEY: value`, and white space around the
  separator is dropped. A key holds letters, digits, `_`, `.`, `-`, `[` and `]`.
- A line that starts with `#` is a comment. In an unquoted value a space and `#` start a comment;
  a `#` after no space, or after a tab, is part of the value. White space at the end of an
  unquoted value is dropped.
- A value in `'` is as written, with `\'` read as `'`, and nothing in it is substituted.
- A value in `"` reads the escapes `\n`, `\t`, `\r`, `\a`, `\b`, `\f`, `\v`, `\"`, `\\`, `\$`
  and `\0` with three octal digits (`\0101` is `A`), then substitutes. compose keeps any other
  `\` as written, and writes `\012` as `\12`.
- A quoted value can span lines. compose reads what follows its closing quote on the line as the
  next assignment.
- `$NAME`, `${NAME}`, and `${NAME}` with `:-`, `-`, `:+`, `+`, `:?` or `?` and a word substitute,
  in an unquoted or a `"` value; `$$` is `$`. A `${` that starts none of these makes the rule
  unknown.
- A line of a name alone, `KEY`, takes the value from the environment.
- A file whose last line holds no `=`, `:` or line break sets the empty key to that line, as
  compose does, and so does a line `=x`, which has no name. Without `name:` such a value comes
  back with the others.

A substitution reads the keys the file sets before it. compose reads any other name from the
shell's environment, which errata does not read, so a value that needs one is returned as the
file wrote it between its quotes and marked not literal (see
[Values a file only computes](#values-a-file-only-computes)). compose also lets the environment
override a key the file sets, in the substitutions after it; errata reads the file's own value.
A line of a name alone, `A`, is an empty value marked not literal, and so is every substitution
of `A` after it. That is cautious: compose keeps an earlier `A=1` when the environment does not
set `A`, but errata cannot tell whether it does. In a template file, named with a suffix such as
`.j2` or `.tpl` ([`ini`](#ini) lists them), a value whose text as written the engine
renders is not literal, and so is every substitution of its key, since the engine may render it
to anything: `A={{ port }}` in `.env.j2`, and `B=${A}` after it. So is a key set on a line inside
one of the engine's blocks, which the rendered file may not hold, as [`ini`](#ini) says, and every
substitution of it: after `# {% if prod %}`, `A=1` and `# {% endif %}`, both `A` and a `B=${A}`
below are not literal. compose refuses a line that is only a tag, so in an env file only a tag in
a comment line reads on.

Each value carries the key it is set under, and the text and SARIF reports print it beside the
location: `"8080" at .env:2 key "API_PORT" (env)`.

| File says | Value |
|---|---|
| `A=x`, then `B=${A}/y` | `x/y` |
| `A=`, then `B=${A:-d}` | `d` |
| `B=${A}/y`, with no `A` set before | `${A}/y`, not literal |
| `B=${A:-d}`, with no `A` set before | `${A:-d}`, not literal |
| `A`, then `B=${A}` | `${A}`, not literal; the line `A` is an empty value, not literal |
| `B='${A}'` | `${A}` |

compose keeps the last value of a key set twice; errata returns every one, so an agree rule sees
the file disagree with itself. A file compose refuses makes the rule unknown: a key with another
character or a space inside it, a quote never closed, `export` with no name after it, a `${`
that starts no substitution, and `${A:?}` where the file sets `A` empty. A `name` that no line
of an env file can set, such as `API PORT`, does not load.

systemd's `EnvironmentFile=` reads another dialect (systemd.exec(5), and systemd 257 run with
`systemd-run -p EnvironmentFile=`), which the [`systemd`](#systemd) kind reads. `envfile` reads only compose's; a plain `KEY=value` line
of letters, digits and `_` reads the same in both. Where the two differ:

- systemd substitutes nothing: `${OTHER}` is the value's text.
- A line that starts with `;` is a comment to systemd; compose refuses `;` in a key.
- systemd ignores a line with no `=`: a name alone, which compose takes from the environment,
  and `KEY: value`, which compose reads as an assignment.
- systemd ignores `export KEY=value` as an invalid assignment; compose sets `KEY`.
- systemd ignores a key with `.` or `-` in it, such as `x.y=3`; compose sets it.
- A `#` inside an unquoted value is part of it to systemd; compose cuts the value at a space and
  `#`.
- An unquoted value reads `\` as POSIX shell does: `\` keeps the character after it, and a `\`
  at the end of a line joins the next. compose keeps an unquoted `\` as written, and joins no
  lines.
- In `'` systemd reads no escape at all; compose reads `\'` as `'`.
- In `"` systemd keeps the character after `\` only for `"`, `\`, `` ` `` and `$`, joins a line a
  `\` ends, and keeps any other `\` with the character after it; compose reads `\n` as a line
  break, and the other escapes above.
- systemd joins what follows a closing quote to the value: `E="x" y=2` sets `E` to `xy=2`.
  compose sets `E` to `x` and reads `y=2` as the next assignment.

#### How the loaders differ from compose

The [`dotenv`](#the-dotenv-plugin) plugin reads a dotenv file as Node's, Python's, Ruby's or
Vite's loader does. A plain `KEY=value` line of letters, digits and `_` reads the same in all of
them and in compose. Where they differ:

| | compose (`envfile`) | `node` | `vite` | `python` | `ruby` |
|---|---|---|---|---|---|
| `` ` `` | part of the value | a quote, as `'` | as `node` | part of the value | part of the value |
| `#` in an unquoted value | a comment after a space | a comment wherever it is: `a#b` is `a` | as `node` | a comment after a space or tab | as `node` |
| a quoted value across lines | in `'` and `"` | in `'`, `"` and `` ` `` | as `node` | in `'` and `"` | in `'` and `"` |
| escapes in `'` | `\'` is `'` | none | as `node` | `\'` and `\\` | none: `\'` stays as written |
| escapes in `"` | `\n`, `\t`, `\r`, `\a`, `\b`, `\f`, `\v`, `\"`, `\\`, `\$`, octal | `\n` and `\r` are line breaks; any other `\` stays, `\"` included | as `node` | `\n`, `\r`, `\t`, `\a`, `\b`, `\f`, `\v`, `\"`, `\'`, `\\` | `\n` and `\r` as `DOTENV_LINEBREAK_MODE` says; then each `\` before a character but `$` is dropped, as in an unquoted value |
| `export KEY=value` | sets `KEY` | sets `KEY` | as `node` | sets `KEY` | sets `KEY`; `export KEY` alone is refused unless the file set `KEY` before |
| `KEY: value` | sets `KEY` | sets `KEY` | as `node` | skipped, so refused | sets `KEY` |
| `KEY` alone | from the environment | skipped, so refused | as `node` | unset, not literal | `""` |
| expansion | `$A`, `${A}`, with `:-`, `-`, `:+`, `+`, `:?`, `?`, in unquoted and `"` | none; with `expand`, `$A`, `${A}`, `${A:-d}` and `${A-d}` in every value, `'` included, and `\$` is `$` | `$A`, `${A}`, with `:-`, `-`, `:+`, `+`, in every value, again until no reference is left | `${A}` and `${A:-d}` in every value, `'` included; `$A` stays | `$A` and `${A}` in unquoted and `"`, no default; `$(command)` runs, not literal |

#### `etc/default` and `etc/environment`

Two names choose a dialect of their own, a template suffix such as `.j2` taken off first: a file
directly in a `default` directory beneath `etc`, such as `etc/default/grub` or
`rootfs/etc/default/ssh`, and a file named `environment` directly beneath `etc`. The
[`env`](#env) kind reads both with `envfile`. Any other name, `environment` alone among them, is
read as compose reads it.

A shell script sources a file in `etc/default`, and a unit's `EnvironmentFile=` may read the same
file. errata reads it as compose does and returns a value as literal only when compose, a POSIX
shell and systemd all read its line alike, and no line in the file is one of those named below,
at which a shell may read on, stop, or set an earlier key again. A line is read alike when it
is `NAME=value` with nothing but space and tab before it, `NAME` is a shell variable's name
(`[A-Za-z_][A-Za-z0-9_]*`), and the value is one of these:

- an unquoted word of ASCII letters, digits, `_`, `-`, `.`, `/`, `:`, `,`, `+`, `@`, `%` and
  `=`, space and tab after it dropped;
- a value in `"` or `'` that holds no `\`, `$`, `` ` ``, line break or quote of its own kind,
  with nothing after the closing quote.

Any other value is returned as the file wrote it, between its quotes, and marked not literal,
and so is every substitution of its key. That covers `export A=1`, which systemd ignores; `A=x y`,
which a shell runs as the command `y`; `A=x # c`, whose comment is part of the value to systemd;
`$` and `\`, which the three read differently; `~`, which a shell expands; a key with `.` or `-`;
a line after a lone CR or with a CR at its end, as in a CRLF file, which a shell keeps in the
value; and a byte order mark.

compose ends a statement at the end of its line where a shell may read on, or stop sourcing
the file, or set a key the file set before. So a statement that is not read alike makes every
value in the file not literal, those before it too, when its line holds `'`, `"`, `\`, `` ` ``,
`(`, `)`, `<`, `>`, `$`, `|`, `&` or `;`, or when a shell runs a command there:

- `A=it's` opens a quote, `A=x\` joins the next line, `A=x <<B` starts a heredoc, and `A=x )`
  or a `<` at the end of a line is a syntax error, where the source stops.
- A key alone, such as `return`, `exit` or `fi`, is a command to a shell, and so is a key with
  white space before its `=` or `:`, as in `exit =1` or `exit : 1`.
- A word after white space past the `=`, as in `A=x y`, `A=x exit`, `A= y` or `A = 1`, is a
  command a shell runs, which may return, exit or stop the rest; and `A=x C=5` or `A=1;C=5`
  sets `C` again, so an earlier `C=3` is not what the shell ends with.

One span in the value is taken out before that test when it closes on the line it opens: a
value in `'`; a value in `"` with no `\`, `` ` ``, `$(`, `${` or `$[` in it, since a quote inside
the braces opens one of its own and bash's `$[` is arithmetic; a command in backticks with no
`\`, quote or `#` in it and its `(` and `)` balanced, since dash parses it with the file and a
`#` may hide a `)`; or a command in `$(` and `)` with no `\`, quote, backtick, `#` or `<` in it,
since a `#` may start a comment that hides the `)` and a here-document reads its body from the
lines after. `$((` is arithmetic, not a command, and is never taken out: it runs in the
sourcing shell and may assign, as `A=$((C=5))` does. A shell reads such a span to its close,
and a command in it runs in a subshell, which cannot set the sourcing shell's variables. The
value itself stays not literal. So Debian 13's stock line
``GRUB_DISTRIBUTOR=`( . /etc/os-release && echo ${NAME} )` ``, the lsb_release form of Debian
12 and Ubuntu, and `GRUB_CMDLINE_LINUX="$GRUB_CMDLINE_LINUX quiet"` leave the other values
literal. A second span on the line, a span that does not close there, or a byte from the list or
a word after the span marks every value as before: `` A=`x`;exit `` and `` A=`x` y `` do.

errata reads such a file as one whose commands parse and succeed. In two cases a shell does not
set the values below a span, and errata still returns them literal: a shell under `set -e`, as
`grub-mkconfig` runs, exits when the command in a span of an assignment fails; and a span whose
command does not parse, such as `$(fi)`, stops the source there.

With `A=it's` or `A=x y` in the file, a `B=2` above or below it is `2` marked not literal.
`export A=1`, whose space comes before the key, `A=x # c`, whose `#` starts a comment, and
`A: x`, whose command `A:` changes nothing, leave the other lines as they are. In a template,
such as `etc/default/grub.j2`, a value the engine renders marks every value in the file,
`A={{ a }}`, `A={{a}}` and `A="{{ a }}"` alike: the engine renders the file before a shell reads
it, and what the value renders to, which errata does not see, may carry a shell's state.

A file that compose refuses, such as one with `if`, a function or
`. other-file` in it, makes the rule unknown: read it with the [`shell`](#shell) kind, or give it
`readers: {etc/default/app: shell}` under `env`.

`etc/environment` is read as pam_env reads it, in Linux-PAM 1.7 built without libeconf, and
not as compose reads it:

- A line ends at a line feed only. Space and tab before a statement are skipped, and `#`
  anywhere in a line starts a comment.
- `export` and one space before a key are dropped. A key is ASCII letters, digits and `_` up to
  the first `=`; pam_env skips a line whose key holds any other byte, `A = 1` and `x.y=1` among
  them, and a line that starts with `=`.
- The value runs to the comment or the end of the line, and the space and tab at its end are
  part of it. Nothing in it is substituted or escaped: `$HOME` and `\t` are its text.
- A value that starts with `"` or `'` loses that quote, and its last byte when that is `"` or
  `'`. Any other quote stays: `A="a"b"` is `a"b`, and `A="x" ` (a space at the end) is `x" `.
- A line of a key alone asks pam_env to unset the variable; errata returns an empty value marked
  not literal.
- A line that `\` ends, before space and tab, and that holds no `#`, joins the next. errata
  does not model the join, which Linux-PAM releases have changed, and returns the value as the
  first line wrote it, marked not literal. So it does on the last line, where Linux-PAM turns
  the `\` into a NUL that ends the value. A value with a NUL byte, where pam_env's C strings
  end, is marked not literal too.

A build of Linux-PAM with libeconf, as openSUSE ships, reads the file through libeconf, and
`user_readenv` reads `~/.pam_environment`; errata models neither. pam_env also sets variables
from `/etc/security/pam_env.conf`, which errata does not read.

### `gitlab-ci`

`gitlab-ci` returns the value one job of a GitLab CI file sees: of a CI/CD variable with
`variable`, or of a job keyword with `key`, such as `image` or `script`, or a key below one, such
as `image.name`. Each value is at the file and line that set it, which may be an included file.

```yaml
checks:
  - id: tag-agrees
    reason: The pipeline deploys the tag the chart names.
    scope: repo
    extract:
      ci: {gitlab-ci: {file: .gitlab-ci.yml, job: deploy, variable: TAG}}
      chart: {yaml: {file: chart.yaml, path: image.tag}}
    agree: [ci, chart]
```

errata builds the configuration as GitLab does, from the repository's files only, in GitLab's
documented order:

1. Each `include:` of a local file is read and merged, a nested include first, then each file in
   its order, and the including file's own keys last. Hashes merge at any depth and any other
   value replaces the one before it, so a list is never merged item by item. A leading `/` is the
   repository root. A local include with `*` or `**` includes every file git tracks that it
   matches, in git's order, as GitLab's code matches it (`search_files_by_wildcard_path` in its
   `app/models/repository.rb`): `*` within one directory, `**/` zero or more directories, and any
   other `**` across directories too. So `configs/*.yml` reads the `.yml` files in `configs`, and
   `configs/**.yml` and `configs/**/*.yml` both read those in `configs` and every directory below
   it. GitLab's documentation says the last reads only the directories below `configs`; its code
   reads `configs` too, and errata follows the code. `?` and `[` are literal. The file that
   includes the wildcard is left out of what it matches, as GitLab leaves it out, and a name with a
   `.` or `..` name or an empty one, such as `./ci/*.yml`, matches no file, since GitLab does not
   clean it. The files come from the listing a `files:` glob reads
   ([A set of files](#a-set-of-files)), so its bounds and its sparse checkout rule hold, and no
   witness's fixture is ever among them; each counts against the 150 files. A wildcard that
   matches no file includes none.
2. A job's `extends` is merged deeply, each parent in its order with the job's own keys last, over
   at most 11 levels. A keyword set to `null` is unset; a variable set to `null` is not literal. A
   parent that is a `!reference` is refused, since GitLab merges extends before it follows one.
3. A `!reference [job, keyword, ...]`, or `[job]` for the whole job, selects from that
   configuration, after extends, so it sees what the job it names inherits. A list inside a list,
   which a `!reference` in a script makes, is flattened. Tags and lists nest at most 10 levels
   deep, counted along every chain, through a job or a tag reached twice too.
4. A keyword the job does not set comes from `default:`, or from the top level for the deprecated
   `image`, `services`, `cache`, `before_script` and `after_script`, unless `inherit:default`
   leaves it out.
5. A variable comes from the highest of the job's `rules:variables`, the job's `variables` with a
   `parallel:matrix` instance's over them, `workflow:rules:variables` and the top level's
   `variables`. `inherit:variables` can leave out the last two.

YAML anchors and merge keys work within one file, as in GitLab; an alias of an anchor in another
file does not parse. A variable's long form gives its `value:`, and an empty string without one,
at the line of the variable's name. A `!!bool` scalar holds any word Psych reads as a boolean,
such as `!!bool yes` or `!!bool On`, as GitLab loads it.

Which rule of a `rules:` list matches is the pipeline's to decide, so every rule that can match
gives a value: its own variable, or the value below it when it sets none. A rule with
`when: never` gives none, since the job does not run when it matches, and so do the rules after
one with no `if`, `changes` or `exists`, which always matches. Each `parallel:matrix` instance is
a job of its own, so each gives the value it sees. An agree rule therefore holds only when every
value the job can see agrees. A value that holds only in some cases carries its condition, which
a message names after its place: the rule's test, such as `if $CI_COMMIT_TAG` or
`changes [src/a.go]`, prefixed `workflow` for a workflow rule, or the instance's name as GitLab
gives it, such as `build: [linux, 3.12]`, with `010` written as `8` as GitLab's loader reads it. A
message quotes 64 bytes of a condition, so a longer name writes as `...` the value of a key every
entry sets to one value, such as `build: [..., ..., monitoring-and-alerting-two]`. Two instances
whose different names still begin with the same 64 bytes have their names cut and numbered by
their place in the matrix, so no two print the same condition, such as
`build: [aws, europe-west-1-a-long-zone-name, monitoring-and-a #1`; instances GitLab names
alike keep one name:

```text
FALSE tag-agrees (repo)
  why:  The pipeline deploys the tag the chart names.
  said: agree: the values differ
          "1.4.0" at .gitlab-ci.yml:12 when "if $CI_COMMIT_TAG" (ci)
          "1.3.9" at .gitlab-ci.yml:9 (ci), chart.yaml:1 (chart)
```

A variable that some rules or instances set and nothing else sets is refused: in the other
cases the job sees no value from the files.

Some values are out of reach offline, and errata never guesses them:

| What | Result |
|---|---|
| a `remote`, `project`, `template` or `component` include, a local include whose name holds a variable (`$`), wildcard or not, or an include with `rules:`, local or not | the rule is unknown, naming the include, since such a file could set any key |
| a `trigger:` job's variable | refused: the job passes it to a downstream pipeline |
| a variable of a job that gets a dotenv report: from a job its `needs:` names with artifacts, or with no `needs:` one `dependencies:` lists, or by default any job of an earlier stage, that declares `artifacts:reports:dotenv`, under `default:` too | unknown, naming the job that writes the report: the pipeline writes it as it runs, and it outranks the file |
| a variable set in a project's, group's or instance's settings, by a pipeline, or a predefined one such as `CI_COMMIT_SHA` | not in the files: a variable no file sets is no value, and the message says it may come from those settings; `allow_empty` still lets the rule hold |
| a value that names a variable, as `$NAME`, `${NAME}`, `%NAME%`, `$$` or an input's `$[[ ]]` | not literal; `expand: false` keeps it literal, and so does a `script` line, whose `$` is the shell's |
| a plain scalar that GitLab's YAML loader, Psych, types as something other than a string: `3.10` (the float 3.1), `010` (8), `1:30` (90), `yes`, `null` or a date, and a scalar with a tag other than `!!str`, which Psych types the same way: `!!int 010`, and every `!!float` and `!!binary`, and a scalar below a mapping or a sequence under a YAML tag errata does not know, such as `!!omap` (as in [`yaml`](#yaml)) | not literal; quote it, or tag it `!!str`, to give the job the text. A decimal integer such as `20` is literal |

Variables in GitLab's settings or a pipeline rank above every value in the file, so a value errata
returns is what the file gives the job; a setting in GitLab can still override it.

errata refuses what GitLab refuses where the check is cheap: a keyword set both at the top level
and under `default:`, a long form in a rule's `variables:`, a job variable with a `description:`,
a variable named as YAML reads a boolean, such as `ON`, an include that is not a `.yml` or
`.yaml` file or that is empty, an `expand:` that is not `true` or `false`, a tag other than
`!reference` and YAML's own, a `parallel:matrix` value that Psych reads as a boolean or a null,
such as `true`, `off`, `~` or an empty one, and a `parallel:matrix` of more than 200 jobs.

The file, and every file it includes, hold at most `max_bytes` bytes in all, the nodes that size
allows, and 1000000 nodes that YAML aliases and merge keys add, as one file does; a configuration
includes at most 150 files, GitLab's default limit, nested includes counted, and an include's name
is at most 4096 bytes. Merging, extends and `!reference` take one step for each key they merge or
item they follow, at most 1000000 for one extractor, the bound YAML aliases have: a few hundred
bytes of nested `!reference` lists could otherwise stand for millions of script lines. A merge
replaces a key it sets twice in constant time, and the values are kept in a set and refused at
the value limit as they are gathered, so each pass is linear in the files. A job that is hidden
(its name starts with `.`) or a global keyword such as `workflow` does not load as `job`, and a
job the files do not define makes the rule unknown.

### `shell`

`shell` returns every value a shell script gives one variable, each with its line, in file order:
`X=v`, `export X=v`, `readonly X=v`, `declare X=v`, `typeset X=v`, `local X=v`, the `X=v` before a
command, and the default in `${X:-v}`, `${X-v}`, `${X:=v}` and `${X=v}`. errata parses the script
with mvdan.cc/sh, the parser behind shfmt, and runs none of it. Text that only looks like an
assignment is none: `X=1` in a string, a comment, a here-document whose delimiter is quoted, or an
argument such as `echo X=1`. A default in a here-document whose delimiter is not quoted is an
expansion, so it counts.

```yaml
checks:
  - id: port-agrees
    reason: The chart and the start script use one port.
    scope: repo
    extract:
      chart: {yaml: {file: values.yaml, path: port}}
      script: {shell: {file: deploy.sh, name: API_PORT}}
    agree: [chart, script]
```

The dialect is `language:` when the extractor names one: `bash`, `posix` or `mksh`. Otherwise the
shebang names it, through `env` too: `bash`; `sh`, `dash`, `ash` and `posh` as posix; `mksh`,
`ksh`, `lksh` and `pdksh` as mksh. A shebang that names another program, such as `python3` or
`zsh`, makes the rule unknown, and `language:` reads the file anyway. A script without a shebang
is read by its name, `.bash` as bash and `.mksh` or `.ksh` as mksh, and any other as bash, which
parses the most. A script that does not parse in its dialect makes the rule unknown, and the
message names the line, the dialect and what chose it. In posix the parser reads `export`,
`readonly` and `local` as commands, and errata reads their `X=v` arguments as dash does.

A value is the text the variable holds once the shell has removed the quotes: `X='a b'`,
`X="a b"` and `X=a\ b` each give `a b`, and bash's `$'a\tb'` gives a tab between them. A default
in double quotes keeps single quotes as text, so `"${X:-'q'}"` gives `'q'`. What errata makes of
quotes and backslashes is compared with bash 5.2 and dash 0.5.12 over 800 generated scripts each.

A reference `$Y` or `${Y}` in a value reads the value the script last gave `Y` before it, while
nothing the script ran could have changed `Y` another way, so `BASE=/opt` and then `X=$BASE/bin`
give `X` the value `/opt/bin`. A shell has more ways to change a variable than errata could list
(`declare -i`, `unset "Y"`, `read` with no name, a nameref, arithmetic in `[[ ]]`, a function), so
errata lists the statements it knows change none, and stops resolving at the first statement that
is not one of them. A reference resolves when every statement before it in the file keeps the
variables, its own statement is quiet, the last assignment of `Y` before it gave a literal value,
and the shell does not own `Y`. Otherwise its value is not literal.

A statement is quiet when expanding its words changes no variable:

- it runs in the foreground, not negated with `!`, and is a simple command or a declaration, not
  a pipeline, a list, a loop, a condition, a group, a subshell or a function;
- its words hold only text, quotes, and parameters (`$Y`, `${Y}`, `$1`, `"$@"`) with no operator
  but a default, `${Y:-v}`, `${Y-v}`, `${Y:+v}` or `${Y+v}`, whose word is quiet too; no `$( )`,
  no arithmetic, no `${Y:=v}`, no index or slice, no pattern such as `@(a|b)`;
- an assignment in it has no index and is no array;
- its redirects hold no here-document, and name no descriptor by a variable (`{fd}>f`); a
  statement with a redirect assigns nothing, and is not posix's `export`, `readonly` or `local`.

A quiet statement keeps the variables when it is one of these:

- assignments alone: `Y=v Z=w`;
- `export` or `readonly` with no option, each argument a name alone or `NAME=v`, in posix too,
  where the name is plain text at the start of the argument;
- a command with no assignment before it, named by plain text with no quote or backslash, from
  this list: `echo`, `true`, `false`, `:`, `cd`, `mkdir`; `printf` when its format is plain text
  that does not start with `-` and holds no `%`, since bash's `%n` assigns; and `set` when each
  argument is plain text, options of `e` and `u` after `-` or `+`, and `-o` or `+o` with
  `errexit`, `nounset` or `pipefail`.

`set -x` is not on the list: xtrace expands `PS4` before each command, and `PS4` may assign. For
the same reason a shebang ends resolution from the first line, whatever `language:` says, unless
each argument it passes the shell is an option `set` may take here: `#!/bin/sh -eu` keeps it,
and `#!/bin/bash -x` ends it. The first argument after `env` or `busybox`, which names the shell,
is passed over.

A variable made read only keeps its value when a later statement assigns it, which bash reports
and then goes on from, so after that its references are not literal. The shell owns `RANDOM`,
`SRANDOM`, `SECONDS`, `LINENO`, `EPOCHSECONDS`, `EPOCHREALTIME`, `_`, `PPID`, `UID`, `EUID`,
`SHELLOPTS`, `GROUPS`, `FUNCNAME`, `HISTCMD`, `DIRSTACK`, `PIPESTATUS`, `PWD`, `OLDPWD`,
`COLUMNS`, `LINES`, `OPTIND`, `OPTARG`, `REPLY`, `MAPFILE`, `USER_ID`, `PATHSEP`, `ERRNO`, and
every name that starts with `BASH`, `KSH` or `COMP_`: it sets them itself, or keeps them from an
assignment. A value that would make the text longer than `max_bytes` is not resolved, and the walk
keeps at most `max_bytes` of variables' values for references to resolve. errata reads the
script, not the environment it runs in: a function that the environment or `BASH_ENV` defines
under the name of a command on the list is not seen.

A declaration expands all its arguments before it assigns any, so `declare Y=2 X=$Y` reads the
`Y` before it. A variable the script never assigns, such as `$HOME`, comes from the environment,
which errata does not read, so its reference is not literal.

A value the shell computes otherwise comes back as the script wrote it, marked not literal
([Values a file only computes](#values-a-file-only-computes)): a rule that would compare it is
unknown, and a rule that lists the extractor in `skip_not_literal` leaves it out. These are not
literal:

- a value that expands a command, arithmetic or a parameter errata does not resolve:
  `$(cat VERSION)`, `` `date` ``, `"$HOME/bin"`, `${Y:-v}`, `$((1+2))`;
- a tilde at the start of a value or after a colon, which the shell turns into a home directory:
  `~/bin`, `a:~/b`;
- an array (`X=(a b)`), an element (`X[0]=v`) and an append (`X+=v`);
- a `{` in an argument of a declaration in bash or mksh, since bash may expand braces there:
  `declare X={a,b}` sets `b`;
- every value of a variable that a declaration anywhere in the script gives an option that
  changes what the shell stores, such as `-i` (`declare -i X; X=1+2` holds 3), `-l`, `-u`, `-a`
  or `-n`, and every value of a `nameref`. The options that keep a value as written are `-g`,
  `-r`, `-t`, `-x` and `-I` for `declare`, `typeset` and `local`, and `-n` for `export`. A value
  after an argument errata cannot read as an option or a name, such as `"$opts"`, is not literal
  either;
- the forms errata does not decode: `$"..."`, an escape in `$'...'` other than `\a \b \e \E \f
  \n \r \t \v \\ \' \" \?`, an octal byte or a `\x` byte, `$'...'` of any kind in posix and
  mksh, a pattern such as `@(a|b)`, a quote or backslash in a default in a here-document, in
  arithmetic, or in the pattern or replacement of `${Y#p}`, `${Y%p}` or `${Y/p/r}`, and in mksh a
  single quote in a double-quoted default;
- in a template file, named with `.j2`, `.jinja`, `.jinja2`, `.tmpl`, `.tpl`, `.tftpl` or `.erb`,
  a value that holds what the engine renders, as [`ini`](#ini) says, and an assignment on a line
  inside one of the engine's blocks, which the rendered script may not hold; the variable is then
  unknown, so `X=$Y` is not literal after `Y=1` in a block.

A quoted argument of a declaration assigns too, since the shell splits it at its `=` once the
quotes are removed: `export "X=1"` gives `1`, and `export "X=$PATH:/x"` comes back as written,
not literal. errata reads no other way a script sets a variable: `read X`, `for X in`,
`let X=1`, `(( X=1 ))`, `printf -v X`, `eval`, `env X=v cmd`, `command export X=v`,
`builtin export X=v`, or a file the script sources.

mvdan.cc/sh parses by recursion and sets no limit on nesting, so a script of nothing but `"$("`
grows its stack until Go ends the process: 1 MiB of them passed Go's limit of 1 GB. errata stops
the parse once its stack is 20000 calls deep, which about 340 levels of parentheses in `(( ))`
reach, the costliest nesting, or 1800 levels of `$( )`. A pipeline, a list of `&&` and `||`, and a
sum such as `1+1+1` are parsed in a loop but walked by recursion, one level for each command or
term, so errata refuses a script whose syntax is more than 20000 levels deep. Defaults nested in
defaults return each one whole, so their values can hold more than the file; they hold at most
`max_bytes` in all, as every extractor's values do.

errata parses one statement at a time and holds the syntax of one statement whole while it reads
it, so it refuses a statement longer than an eighth of `max_bytes`, 4 MiB at the default, counted
to the 1 KiB the parser reads at a time. A function or a group that holds the whole script is one
statement: of eight real scripts measured, the largest statement is nvm.sh's, 149802 bytes.
The densest statement measured, a pipeline of `a|a|a`, is refused at the limit with 0.88 GB at
the default; a group of `a;a;a` at the limit reads with 0.60 GB, and a word of `$a$a$a` with
0.46 GB. The parser hands out words from batches that keep earlier statements reachable, so errata
clears each statement's syntax once it has read it: eight groups at the limit, 31 MiB, take 16.5 s
and 1.43 GB, and eight words 8.9 s and 0.77 GB, where before they took eight times one statement.
At 64 MiB a statement may be twice as large. 32 MiB of 16 million one-word commands takes 10.3 s and
157 MB, 8.4 million assignments 9.2 s and 148 MB, refused at the value limit, and statements of
3 MiB each 5.1 s and 583 MB. Values with references and nested defaults are charged to the work
meter like the rest of a read.

### `github-actions`

`github-actions` returns the value one job of a GitHub Actions workflow sees, or one step of it
with `step`: of an environment variable with `variable`, or of a key with `key`, such as
`runs-on`, `uses`, `container.image` or a `with:` input such as `with.node-version`, which is
where workflows pin versions. Without `step`, `key` reads the job's keys and `variable` the value
the job's `env:` gives its steps. A step is named by its `id`, or else by its `name`, which must
then be one step's; a step inside a `parallel:` group counts as the job's. `key` reads the key at
the level it names: `key: shell` of a step is the step's own `shell:`, not a `defaults.run.shell`
the step runs with.

```yaml
checks:
  - id: node-agrees
    reason: CI tests on the node version .nvmrc pins.
    scope: repo
    extract:
      ci: {github-actions: {file: .github/workflows/ci.yml, job: test, step: setup, key: with.node-version}}
      nvm: {regex: {file: .nvmrc, pattern: '^(\S+)'}}
    agree: [ci, nvm]
```

A variable comes from the step's `env:`, else the job's, else the workflow's: "GitHub uses the
most specific variable". When none sets it, the job's `container.env` gives it. GitHub documents
no order between `container.env` and the others, so a variable both set is unknown.

Each combination of a job's `strategy.matrix` is a job of its own, so a value whose expressions
are all matrix variables, such as `${{ matrix.node }}`, `node-${{ matrix.os }}` or
`${{ matrix.node.version }}`, gives one value for each job. errata builds the combinations as
GitHub documents: every combination of the variables, the last varying fastest, less those an
`exclude:` entry partly matches, and then each `include:` entry added to every combination whose
variables it agrees with, or made a job of its own when it agrees with none. A variable a job
does not have is the empty string. Each value carries the job's name as GitHub gives it, which a
message names after its place: the job's `name:`, or its id when it has none, followed by the
combination's values, such as `test (ubuntu-latest, 18)`. A `name:` that references the matrix,
such as `Unit ${{ matrix.node }}`, has its references replaced and no values after it. A value
that names no matrix variable, such as `runs-on: ubuntu-latest`, is one value with no name, even
when the matrix is out of reach. A value that is one matrix variable alone is at the line of the
matrix that sets it. A message quotes 64 bytes of a name, so a longer one cuts the `name:` to leave
room for the values, to no fewer than 16 bytes, and writes the values every job shares as `...`:

```text
FALSE node-agrees (repo)
  why:  CI tests on the node version .nvmrc pins.
  said: agree: the values differ
          "20.11.1" at .github/workflows/ci.yml:9 when "test (20.11.1)" (ci), .nvmrc:1 (nvm)
          "18.20.4" at .github/workflows/ci.yml:9 when "test (18.20.4)" (ci)
```

An agree rule therefore holds only when every job of the matrix agrees.

Some values are out of reach offline, and errata never guesses them:

| What | Result |
|---|---|
| any other `${{ }}` expression: a secret, a repository variable (`vars.`), an input, the `env` context, a step's output, or a matrix variable in the workflow's own `env:` | not literal, as written |
| a matrix, a matrix variable or an `include:` or `exclude:` list that an expression writes | unknown for a value that names the matrix, naming the expression |
| an expression in an `include:` or `exclude:` entry or in a matrix variable's value, where errata would compare it to decide whether a job runs or what it holds | unknown for a value that names the matrix, naming the job and the expression: GitHub evaluates it before it compares |
| an `env:` that is an expression | unknown, naming it |
| a step or a variable of a job that calls a reusable workflow with `uses:` | unknown: for a local one (`./` or `$/`) the message names the file to read instead, since the caller's `env:` does not reach it, and for one from another repository it names that workflow |
| a variable read after a `run:` step whose script, `shell:` or `env:`, or the `defaults.run.shell` it runs with, names `GITHUB_ENV` in any case (PowerShell's `$env:github_env`) or as `${{ github.env }}` or `${{ github['env'] }}` | unknown, naming that step: what the script writes there reaches every later step |
| a variable read after a `run:` step when the job's `env:`, its `container.env:` or the workflow's `env:` names `GITHUB_ENV` in one of those ways | unknown, naming that `env:` and the step: the script sees all three |
| an `include:` or `exclude:` entry whose nested mapping matches a value's keys only in another case, such as `{x: 1}` against `{X: 1}`, where the values agree | unknown for a value that names the matrix, naming the job: GitHub reads such keys in any case and does not document how it compares them |
| a matrix that passes 256 jobs only through jobs an expression may remove or add, as with an `exclude:` entry an expression writes | unknown for a value that names the matrix, naming the expression; a matrix of more than 256 jobs no expression decides is refused |
| a variable read after a step that runs an action not on the list below, a local (`./path`) or a Docker action among them | unknown, naming the action and its step: an action writes `GITHUB_ENV` with `core.exportVariable` |
| a variable no `env:` sets: one the runner sets, or the repository's variables | no value, and the message names where errata looked; `allow_empty` still lets the rule hold |
| a plain scalar that YAML's core schema types as something other than a string: `3.10` (the number 3.1), `010` (10), `1e3`, `0x1f`, `True`, `null`, or an integer of more than 15 digits, which a double cannot hold, a scalar with a tag other than `!!str`, one that holds a matrix reference too, and a scalar below a mapping or a sequence under such a tag (as in [`yaml`](#yaml)) | not literal, as written; quote it to give the step the text. A decimal integer such as `20`, and `true` and `false`, are literal |

errata reads no action's code. It knows a short list of actions that set no variable for the
steps after them: `actions/checkout`, `actions/cache` (with `actions/cache/restore` and
`actions/cache/save`), `actions/upload-artifact` and `actions/download-artifact`. Each one's
`action.yml` declares only outputs, and its source calls no `core.exportVariable`. A variable read
after any other action is unknown. The list matches the action by its owner and name, the part
before the `@`, and not by its version, so a later version of a listed action that starts to
export a variable would go unseen. Nor is a ref checked: GitHub can resolve a commit of a fork
of the repository through the listed name, as `actions/checkout@<sha>`, and errata does not
detect that the code is the fork's. errata looks only at the steps before the one read, but an
action's `pre:` runs at the start of the job, before the first step, so an action not on the list
that comes after the step read can still set the variable through its `pre:`, and errata does not
see it.

errata refuses a `GITHUB_` or `RUNNER_` variable, which GitHub does not let a workflow set, a
variable named in another case beside the one asked for (a Windows runner reads them as one), two
keys of one mapping that differ only in case, anywhere in the workflow, such as the matrix
variables `OS` and `os` (GitHub refuses the workflow; errata compares other letters as the runner
compares a context's keys, so `é` and `É` are one and the Kelvin sign is not `k`), an empty
matrix variable, an exclusion
that leaves no job, and a matrix of more than 256 jobs that no expression decides, GitHub's limit.
The product of the variables holds at most 65536 combinations before `exclude:`, and matching the
`include:` and `exclude:` entries takes one step for each key compared and for each 64 bytes of a
value compared, at most 1000000 for one extractor. The values hold at most 100000 in count and
`max_bytes` bytes in all, since a matrix repeats a value for each job.

### `jenkins`

`jenkins` returns the value of one environment variable in a declarative Jenkinsfile: as the stage
that `stage:` names sees it, or as the whole pipeline sees it without `stage:`. errata reads the
file with a lexer of Groovy's comments and string forms and runs none of it.

```yaml
checks:
  - id: tag-agrees
    reason: The chart deploys the tag the pipeline builds.
    scope: repo
    extract:
      ci: {jenkins: {file: Jenkinsfile, variable: IMAGE_TAG, stage: deploy}}
      chart: {yaml: {file: values.yaml, path: image.tag}}
    agree: [ci, chart]
```

errata looks in this order and stops at the first place that gives a value:

1. The `environment` block of the stage, then of each stage around it, innermost first. A stage
   in the `stages`, `parallel` or `matrix` of another stage is inside it.
2. The `environment` block at the top of the `pipeline`.
3. Every `env.X = v` that starts a statement, in file order: in a `script` block, a function, or
   outside the pipeline. errata does not follow the order the stages run in, so each is a value the stage may
   see, and an agree rule holds only when they all agree.
4. Every `def X = v`, only when no environment block and no `env.X =` sets X anywhere in the file,
   since a step's shell does not see a Groovy variable. A type may stand for `def`: a name that
   starts with a capital, as in `String X = 'v'` or `Integer X = 5`, or one of Groovy's primitive
   types, as in `int X = 1`. So may `final`, `static` and `var`. A generic type such as
   `List<String> X`, an array type, and a qualified type such as `java.lang.String X` are not
   read. An `X = v`, `X += v`, `X++` or `++X`, or the same with `--` or with `(X)` for `X`,
   before the `def` or after it, makes the value unknown wherever it stands, as in
   `if (c) X = v`, `def Y = X = v` or the multiple assignment `(a, X) = v`, and so does one
   inside a GString's `${ }`, as in `sh "echo ${X++}"`. A parameter's default, as in
   `def f(X = 2)`, a multiple declaration, as in `def (y, X) = [1, 2]`, and a declaration with a
   generic or array type, as in `List<String> X = []` or `String[] X = []`, count as one too,
   though they declare another variable.

Of two assignments in one environment block the last counts. An environment block counts only
inside the `pipeline` block, at its top or directly in a stage.

A value is literal when it is one string or one decimal integer: `'v'`, `"v"`, `'''v'''`,
`"""v"""`, `/v/`, `$/v/$` or `42`. errata decodes the escapes `\b`, `\t`, `\n`, `\f`, `\r`, `\\`,
`\'` and `\"`; Groovy 2.4 has no `\s`, so `'a\sb'` is not literal. Any other value comes back as the file wrote it, from its first token to its
last, marked not literal ([Values a file only computes](#values-a-file-only-computes)):

- a call, such as `credentials('id')` or `sh(script: 'git describe', returnStdout: true).trim()`,
  a sum such as `'a' + 'b'`, a name such as `params.TAG`, and `true`;
- a string with a `$` in any form, `${BUILD_NUMBER}` and `$NAME` in a GString, and a `$` in
  single quotes too, since errata cannot tell where Jenkins or a step expands it;
- a number Groovy writes back otherwise: `010` is octal, `1_000` is 1000, `1.50` is a BigDecimal;
- a string with an octal or `\u` escape, a backslash in a slashy string, or a carriage return.

Some values are out of reach, and errata never guesses them:

| What | Result |
|---|---|
| a `withEnv(['X=v'])` anywhere in the file, or a `withEnv` whose list holds anything but literal strings, such as a variable, a call, a sum or a string whose name has a `$` | unknown, naming its line: it sets the variable for the steps inside it, over every environment block. `PATH+X=v` counts as setting `PATH` |
| a stage inside a `matrix` that has an axis of the variable's name | unknown, over every environment block: the matrix sets the axis in each cell |
| `@Library`, the `libraries` directive, or a `library`, `load` or `evaluate` step, `this.load` included | unknown when no environment block sets the variable, since a shared library or a loaded file may set it |
| a parameter of the variable's name in `parameters`, or a matrix axis outside the stage's matrix | unknown when no environment block sets it: whoever starts the build chooses a parameter, and errata does not read a matrix's cells |
| `env['X'] = v`, `env."X" = v`, `env?.'X' = v`, `env.setProperty('X', v)`, `env.putAt('X', v)`, or one of these with a name that is not literal; `env.X += v` or another compound assignment, `env.X++`, `++env.X` and the same with `--` or with `(env.X)` for `env.X`; and an `env.X = v` that does not start a statement, such as `env?.X = v`, `this.env.X = v`, `this?.env.X = v`, `(env).X = v` or `if (c) env.X = v`; and each of these inside a GString's `${ }`, as in `"${env.X = 'b'}"` | unknown when no environment block sets the variable: errata reads none of them |
| the variable's name in another case, such as `image_tag` for `IMAGE_TAG`, in an environment block, an `env.` assignment, a `withEnv` or a parameter | unknown: Jenkins does not tell names apart by case, and errata does not guess which spelling a stage sees |
| a variable no file sets, such as `BUILD_NUMBER`, or one from the controller's, a folder's or a node's settings or a plugin | no value, and the message says where errata looked; `allow_empty` still lets the rule hold. Without `stage:`, the message names the stages whose environment sets it |

errata refuses what Jenkins refuses where the check is cheap: a second `pipeline` block, and two
stages of the name `stage:` gives. A `stage:` that names no stage is refused, and so is one the
file may name with a name that is not literal, such as `stage("${name}")`. A file that does not
lex makes the rule unknown: a string or a comment that is not closed, a `'...'` or `"..."` string
over a line end, a `}` that closes no block, a `)` or `]` that closes no bracket, a `{`, `(` or
`[` still open at the end of the file,
and a `}` that closes a block in which a `(` or `[` is still open. In a template file, such as `Jenkinsfile.j2`, a
value with `{{ }}` is not literal, and so is a value on a line inside one of the engine's blocks, as
[`ini`](#ini) says.

The lexer does not understand Groovy beyond what a declarative pipeline states literally. Of a
scripted pipeline it reads only the literal `env.X =` and `def X =` assignments. It does not read:

- `X = v` without `def` or `env.`, which only makes a `def X` unknown;
- which branch of an `if`, a `when` or a loop runs, or what a function or closure returns: an
  assignment inside one is a value like any other;
- a stage's `when`, `options`, `tools` or `agent`, and a matrix's cells;
- which order the stages run in;
- one variable set from another, such as `X = "${Y}-1"`, which is not literal.

Where Groovy's grammar needs more than a lexer, errata takes the reading of the lexer of Groovy
2.4, which Jenkins compiles a pipeline with. A `/` divides after a name, after every keyword but
`final`, `abstract`, `strictfp`, `do`, `goto` and `const`, and after a number, a string, `)`, `]`,
`}`, `++` or `--`, so `return /re/` is a division. It starts a slashy string anywhere else, the
start of a line included, but Groovy skips a line end inside `( )` or `[ ]`, so a `/` after one
divides. In a dollar slashy string only `$$` and `$/` are escapes, and a backslash is itself, so
`$/a\/$` ends at its `/$`. A line end ends a statement, unless it is inside brackets, follows an
operator, or the next line starts with `.`, `?.`, `*.`, `?`, `:`, `?:`, `&&` or `||`. A `++` or
`--` at a line's end goes on to the next line's operand unless a value stands before it, and a
keyword an expression follows (`else`, `return`, `assert`, `throw`, `case`, `in`) or the `)` of
the condition of an `if`, a `while` or a `for` is no value there, so `if (c) ++` then `X` changes
`X`.

The lexer reads the file once, twice with `stage:`, and holds no statement: it keeps the stack of
blocks and strings it is inside, at most 1000 levels deep, and at most 100001 assignments of the
variable, so its memory does not grow with the shape of the file. Of 19 dense shapes at 32 MiB
on the build node (4 cores, 4 GiB), each in a process of its own, every one peaked between 149
and 155 MB, the file's own copies included. A backslash again and again in code took 8.6 s, and a
comma again and again 8.4 s, since a byte that starts no operator of more than one byte is tried
against each. The slowest shape measured since, `[` again and again and never closed, took 9.8 s
on the same node and 33 MiB above the process's base, refused at the end of the file. Blocks nested 999 deep again and again took 7.3 s, a statement
of 16 million names 5.5 s, and 3.4 million `env.X = 1` lines 3.1 s, refused at the value limit.

### `etc`

`etc` reads a Unix configuration file of the keyword and value family as the tool that reads it
does, and returns every value of one keyword, `key`, in the order the tool reads them, each at the
file and the line of its keyword. `dialect` names the tool; left out, the file's name chooses, once
a template suffix is taken off:

| Dialect | Chosen for | Reads as |
|---|---|---|
| `sshd` | `sshd_config`, any file in `sshd_config.d` | OpenSSH's sshd |
| `ssh` | `ssh_config`, any file in `ssh_config.d`, `config` in `.ssh` | OpenSSH's ssh |
| `sysctl` | `sysctl.conf`, any file in `sysctl.d` | procps's `sysctl --system` |
| `resolv` | `resolv.conf` | glibc's resolver |
| `limits` | `limits.conf`, any file in `limits.d` | pam_limits |
| `logrotate` | `logrotate.conf`, any file in `logrotate.d` | logrotate |
| `nsswitch` | `nsswitch.conf` | glibc |
| `modprobe` | `modprobe.conf`, any file in `modprobe.d` | kmod |
| `chrony` | `chrony.conf`, a file in `conf.d` or `sources.d` under `chrony` | chronyd |
| `ntp` | `ntp.conf` | ntpd |
| `apt` | `apt.conf`, any file in `apt.conf.d` | apt-pkg, as apt and unattended-upgrades read it ([`apt`](#apt)) |

A file whose name chooses no dialect is refused at load; write `dialect:`. The field tables
(`fstab`, `passwd`, `hosts` and the like) are read by the [`table`](#table) kind, sudoers files by
the [`sudoers`](#sudoers) kind, udev rules by the [`udev`](#udev) kind and audit rules by the
[`audit`](#audit) kind, and the refusal names them.

```yaml
extract:
  port:     {etc: {file: roles/ssh/files/sshd_config, key: Port}}
  forward:  {etc: {files: [etc/sysctl.conf, etc/sysctl.d/*.conf], key: net.ipv4.ip_forward}}
  git_pw:   {etc: {file: roles/ssh/files/sshd_config, key: PasswordAuthentication, match: {user: git, address: 10.0.0.5}}}
  rotate:   {etc: {file: etc/logrotate.d/nginx, key: rotate, block: /var/log/nginx/*.log}}
  nofile:   {etc: {file: etc/security/limits.conf, key: hard nofile}}
  reboot:   {etc: {files: [etc/apt/apt.conf.d/*], key: Unattended-Upgrade::Automatic-Reboot}}
  origins:  {etc: {files: [etc/apt/apt.conf.d/*], key: 'Unattended-Upgrade::Origins-Pattern::'}}
```

Each dialect reads a line as its tool does:

- `sshd` and `ssh`: a line is split as OpenSSH 10.0p2 splits it. The keyword runs to white space
  or `=`, and an `=` may stand between keyword and arguments. A lone CR around the keyword is white
  space, and a double quote in the keyword is dropped and ends it at the next one, so
  `"Match"User git` and `Ma"tch" User git` open a Match block, as they do for sshd. sshd takes
  spaces, tabs and CRs off the start of a line and ssh does not, so ` ""Match User x` opens a block
  only for sshd. The arguments split at spaces and tabs; double or single quotes keep white space
  in a word and are dropped, and a `#` that starts a word outside quotes ends the line. A `\`
  escapes a quote, a `\` and, outside quotes, a space after it, and is kept before anything else.
  Keywords match in any case. `Match`, and for `ssh` `Host`, opens a block that runs to the next one
  or to the end of its file. A word that starts with `#`, quoted or not, ends a `Match` line's
  criteria, as it does for OpenSSH: `Match User git "#x" User y` is `Match User git`.
- `sshd` and `ssh` values: a value is its words without their quotes and escapes, joined by one
  space, as `sshd -T` writes them, so `Banner "/a b"` is `/a b`. A few keywords take the rest of
  the line as written instead, quotes and any comment included, as `sshd -T` and `ssh -G` print
  them: for `sshd` `ForceCommand`, `VersionAddendum`, `AuthorizedKeysCommand` and
  `AuthorizedPrincipalsCommand`; for `ssh` `ProxyCommand`, `LocalCommand`, `RemoteCommand` and
  `KnownHostsCommand` (without the spaces and `=` at its start), and `VersionAddendum`. So
  `ForceCommand echo "a  b" # c` is `echo "a  b" # c`. A value of `none` reads as `none`, as ssh
  reads it before it applies the file, though `ssh -G` prints no line for it (and an empty
  `VersionAddendum`). sshd's `Subsystem` is its name, then its
  command and arguments with each `\`, `'` and `"` escaped and a word holding white space in
  double quotes, as sshd keeps it: `Subsystem sftp "/usr/lib/sftp server" -l INFO` is
  `sftp "/usr/lib/sftp server" -l INFO`. ssh's `ProxyJump` runs to its first `#` or white space,
  as ssh reads it: `ProxyJump a b` is `a`.
- `sshd` and `ssh` refusals: a line the tool refuses for its form makes the rule unknown rather
  than give a value. These are a keyword with nothing after it, a quote that is not closed, a
  `Match` with no criterion, an empty word on a `Match` or `Host` line, and, for a keyword read as
  words, only a comment or an empty word as its arguments (`PasswordAuthentication #x`,
  `PasswordAuthentication ""`). A `Match` criterion with no argument, or only a comment or an
  empty word, refuses the file wherever it stands on the line, as the tools read every criterion
  when they load it: `Match User nomatch User` and `Match User "#git" User nomatch`. So does `all`
  beside another criterion. A `Subsystem` with no name or command, a `ProxyJump` with no host
  before its comment, and an `AuthorizedKeysCommand` or `AuthorizedPrincipalsCommand` that is
  neither an absolute path nor `none` are refused too. errata does not check a value against what
  its keyword takes, so `PasswordAuthentication maybe`, which sshd refuses, reads as `maybe`. A
  `Match` criterion errata cannot evaluate gives unknown, with `match:` or without, whatever the
  line's other criteria say. A name the tool does not know (`Match Usr git User nomatch`) is a
  refusal the tool always makes, so it refuses the file, as above. A value errata cannot read
  need not mean the tool refuses the file, so it makes unknown only a rule that reads a value
  under its block: an `Address` or `LocalAddress` list errata does not read as sshd does (an
  empty entry, a `/` that is no network sshd takes, such as `1.2.3.4/99`, or an entry sshd may
  read as an address and errata does not, such as the legacy IPv4 forms `010.0.0.1` and
  `16909060` or an address with a zone, `fe80::1%lo`), an ssh `localnetwork` list that is not
  addresses and networks errata reads (`10/8`), and a `LocalPort` that is no port number, which
  sshd looks up as a service name of the host. A line with a template engine's marks reads in
  each case, since the engine may write the missing text. sshd's `PubkeyAuthOptions #x` and ssh's
  `GlobalKnownHostsFile #x`, `UserKnownHostsFile #x`, `LogVerbose #x` and `Include #x` load, as
  the default, and errata still refuses them. A CR inside a word or inside a whole line value,
  which OpenSSH reads as a byte of it, makes the rule unknown, and so does a NUL byte, at which
  OpenSSH stops reading the line.
- `sysctl`: a line that starts with `#` or `;` is a comment, the key runs to the `=`, a `-` before
  it is dropped, and white space around key and value is taken off. A key written with `/`, such
  as `net/ipv4/ip_forward`, is the key with `.`, in the file and in `key` alike. A key with a glob,
  such as `net.ipv4.conf.*.rp_filter`, is matched as written, never against the keys it covers.
  `files:` reads `sysctl.conf` only when it lists it, as `files: [etc/sysctl.conf,
  etc/sysctl.d/*.conf]` does: procps's `sysctl --system` reads it after every drop-in, so its
  values override theirs, while systemd-sysctl reads only the `sysctl.d` directories and sees
  `sysctl.conf` only through a drop-in that links to it.
- `resolv`: a line that starts with `;` or `#` is a comment, and a keyword counts only at the start
  of a line with white space after it. `key` is one of `nameserver`, `domain`, `search`,
  `options` and `sortlist`. A nameserver is its first word, cut at `;` or `#` too; a domain is its
  first word; the others are the rest of the line.
- `limits`: a `#` ends the line, and a line of four words or more is a domain, a type, an item and
  a value, the rest of the line. The type, the item and the value are read in lower case, as
  pam_limits lowers them, and so is `key`. `key` is an item, such as `nofile`, or a type and an
  item, such as `hard nofile`, which takes a line of type `-` too, since it sets both. Each value's
  condition is its domain and type.
- `logrotate`: a line that ends with `{` opens a block for the paths before it, `}` closes it, and
  the lines of a script, from `prerotate`, `postrotate`, `firstaction`, `lastaction` or
  `preremove` to `endscript`, are passed over. A directive with no argument, such as `compress`,
  has the empty value. A block whose `{` is not on the line of its paths is not read.
- `nsswitch`: a `#` ends the line, and a database's name runs to the `:`.
- `modprobe`: a `\` at the end of a line joins the next to it, with the value at the line where
  the directive starts. `key` is one of `alias`, `blacklist`, `mask`, `options`, `install`,
  `remove`, `softdep` and `weakdep`; the value of `blacklist` and `mask` is the module. `options`, `install`, `remove`, `softdep` and `weakdep` put their value
  under a block, the module they name, with each `-` read as `_` as kmod reads it.
- `chrony`: a line that starts with `#`, `%`, `!` or `;` is a comment, a run of white space in a
  value is one space, and keywords match in any case.
- `ntp`: a `#` ends the line.
- `apt`: a grammar of scopes and statements rather than lines, read as [`apt`](#apt) says.

Lines end at `\n`, `\r\n` and a lone `\r` in every dialect but `sshd` and `ssh`, as the
[XML values](#xml-values) says every kind numbers them, though the C tools end a line at `\n`
alone. `sshd` and `ssh` end a line at `\n` alone, as OpenSSH does, so a lone `\r` does not end a
comment; a value's line is still counted as every kind counts it. `apt` refuses a file with a lone
`\r`, which apt reads inside a line, where a comment that runs to the line's end would end at it.

#### Drop-in directories

`sysctl`, `limits`, `modprobe` and `apt` take `files:` for a directory of drop-ins, a list or a glob
matched against the files git tracks, as [A set of files](#a-set-of-files) says, and read the files
in the tool's order. Of a directory whose name ends in `.d`, only the `.conf` files whose name does
not start with a `.` are read, as the tools read them. The drop-ins are read by base name, and of two files of one name only the one
in the directory the tool ranks first: the directory above the drop-in directory (above `security`
for pam_limits) ending in `etc`, then `run`, `usr/local/lib`, `usr/lib`, `lib` and `usr/etc`, so
`etc/sysctl.d/50-x.conf` masks `usr/lib/sysctl.d/50-x.conf` whatever the order `files:` lists
them. Of two files of one name in directories the tools do not rank, such as `a/sysctl.d` and
`b/sysctl.d`, the first listed masks the other. A template is the file it renders, so
`etc/sysctl.d/60-x.conf.j2` masks `usr/lib/sysctl.d/60-x.conf` too. sysctl reads `sysctl.conf` after the drop-ins, and
pam_limits `limits.conf` before them. A later value overrides an earlier one for sysctl and pam_limits, so the last value is
the one the host applies; errata returns every one, so an `agree` rule sees the files disagree,
and an `assert` can name the last. `apt` reads its drop-ins by its own rules, which [`apt`](#apt) gives, and reads the `apt.conf` beside an `apt.conf.d` after them without `files:` listing it. The other dialects read one
`file:`, and refuse `files:`.

#### Includes

A file's includes are read in place, before the lines after them: `Include` in `sshd` and `ssh`,
each word a file or a glob; `include` in `logrotate`, a file or every file of a directory but the
editor and package manager leftovers logrotate passes over, such as `.dpkg-old` and `~`;
`include` in `chrony`, a glob, and `confdir` and `sourcedir`, the `.conf` and `.sources` files of
their directories by name across them, the first directory listed masking the others; and
`includefile` in `ntp`. A glob is matched against the files git tracks as glob(3) matches it and
read in name order, as glob(3) sorts: a `*` or a `?` matches no `.` at the start of a name, and
`**` is `*`. logrotate reads an included directory with readdir, not a glob, so its files whose
name starts with a `.` are read too, and none of them is a leftover logrotate passes over. A file
named outright that is not there is passed over, as the tools pass over it,
but for chrony, which refuses to start on it. chronyd reads a `sourcedir`'s files after the whole
configuration, where errata reads them in place, so the order of `server` and `pool` values can
differ from chronyd's; no value is left out. Values an included file sets in an `sshd` or
`ssh` block are under that block too, and a block an included file opens ends with that file.

The file `file:` names stands for the tool's main file, and its directory for the tool's home:
`/etc/ssh` for `sshd` and for `ssh`, but `~/.ssh` for a user's `ssh` config (a file named `config`
in a directory named `.ssh`), and `/etc` for `logrotate` and `ntp`. A relative path, and one under
the home, is read below that directory, so Debian's `Include /etc/ssh/sshd_config.d/*.conf` in
`roles/ssh/files/sshd_config` reads `roles/ssh/files/sshd_config.d/*.conf`, and
`Include ~/.ssh/config.d/*` in `home/.ssh/config` reads `home/.ssh/config.d/*`. chrony keeps its
file in two places: a `chrony.conf` in a directory named `chrony` stands for Debian's
`/etc/chrony/chrony.conf`, and the directory above it for `/etc`; any other `chrony.conf` stands
for Fedora's `/etc/chrony.conf`, and the `chrony` directory beside it for `/etc/chrony`. A role
may keep Debian's chrony.conf in `files/` with its `conf.d` beside it, so when a path under
`/etc/chrony` (or, for a file in `chrony`, under `/etc`) matches nothing where errata reads it but
matches files below the directory of chrony.conf itself, the rule is unknown and the message names
both. A directory named `etc` is the host's `/etc`, so this check is left out when chrony.conf's
directory is named `etc`, or, for a file in `chrony`, the directory above it. Drop-ins kept in
another directory of a role are not looked for: a `templates/chrony.conf.j2` reads its `conf.d`
below `templates/`, never in the role's `files/`. An include of any other path, one from `~` but a
user's `~/.ssh`, one that climbs out of the repository and one a template computes makes the rule
unknown, since what it sets is not in the repository: `Include /usr/local/etc/ssh/extra.conf`, or `sourcedir
/run/chrony-dhcp` in Debian's chrony.conf. A `sourcedir` holds only sources, so it does so only
for `key: server`, `pool` or `peer`. Includes nest at most 16 deep, OpenSSH's limit, so a file
that includes itself is refused.

#### Blocks and conditions

A value under a block carries the block as its condition, which a report names after its place:
an `sshd` or `ssh` `Match` or `Host` line, with its words as OpenSSH splits them joined by one
space, a word that is empty, starts with `#`, or holds white space, a quote or `\\` written in double
quotes with a `\` before each `"` and `\` in it, and the keyword written `Match` or `Host`, and for an included block the outer and inner lines joined by `; `;
a logrotate block's paths; a limits domain and type; a modprobe module. `block:` keeps only the
values of one block, compared in that form: `block: Match User git`, `block: /var/log/nginx/*.log`,
`block: '@admin'` or `block: snd-hda-intel`. The words after `Match` and `Host` are compared as
written, so `Match user git` is another block than `Match User git`. `block: ""` keeps the values
outside any block.

#### Match: the values OpenSSH applies

Without `match:`, `sshd` and `ssh` return every value of the keyword, each with its block, and the
file decides between them for each connection. `match:` names one connection, as Match criteria
and their values, and keeps the values OpenSSH applies to it: for a keyword that takes one value
the first it obtains, and for one that takes several every one. ssh reads its file in order, and a
value outside any block always applies. sshd applies the values of the Match blocks the connection
matches over those outside any block, so it takes those first, and the others only when no Match
block it matches sets the keyword.

| Dialect | Criteria `match:` gives | Keywords of several values |
|---|---|---|
| `sshd` | `user`, `group` (the user's groups, split at commas), `host`, `address`, `localaddress`, `localport`, `rdomain` | `Port`, `ListenAddress`, `HostKey`, `HostCertificate`, `AcceptEnv`, `Subsystem`, `AllowUsers`, `DenyUsers`, `AllowGroups`, `DenyGroups` |
| `ssh` | `host`, `originalhost`, `user`, `localuser`, `tagged` | `IdentityFile`, `CertificateFile`, `LocalForward`, `RemoteForward`, `DynamicForward`, `SendEnv` |

Patterns match as OpenSSH matches them: `*` and `?`, lists split at commas with `!` to negate an
entry, a host in any case, and for an address a network such as `10.0.0.0/8` too. An address entry
is compared as an address, so `2001:DB8::1` and `2001:db8:0::1` match `2001:db8::1`. A pattern is
matched against `match: {address: ...}` as sshd writes the connection's address, in any spelling the
rule gives: lower case, compressed, and IPv4 for `::ffff:1.2.3.4`, so `2001:db8::*` matches
`2001:DB8::1`. A zone sshd may write otherwise (an index on a link local address, a name on another)
makes a pattern's block unknown. A `Host` line holds when the host matches one of its patterns and
no negated one; `ssh` also takes `!` before a Match criterion. A criterion may be written `User=git`
as well as `User git`. `match: {host: ...}` is the name the `Host` lines and `Match host` see;
errata does not apply canonicalization. ssh matches `Match user`, `Match host` and `Match tagged`
against the `User`, `Hostname` and `Tag` a line before the Match line sets, rather than the
connection's own: when such a line may apply to the connection, that criterion is one errata cannot
decide.

What a block holds may depend on the connecting client or the host in ways the file does not show.
When a block errata cannot decide sets the keyword before the value errata would return, or anywhere
for a keyword of several values, the rule is unknown, and the message names the block and why: a
criterion `match:` does not give; ssh's `Match exec`, which runs a command errata never runs; `Match
canonical` and `Match final`, which hold on a pass of ssh's reading errata does not model; sshd's
`Match invalid-user`, which holds for a user the host does not know; `localnetwork`, `version`,
`sessiontype`, `command` and the other criteria the tool knows and errata does not read; a `user`,
`host` or `tagged` a line before shadows, as above; and a block whose line holds a criterion errata
cannot evaluate (refusals, above). A `User`, `Hostname` or `Tag` line in such a block may apply, so
it shadows its criterion as above.
sshd keeps the first `Subsystem` of each name and lets a Match block's replace the global one of
its name; errata returns every `Subsystem` line that applies, so an `assert` names the one it
means. A value is the file's, not the host's, wherever
it depends on what the host adds: the user's groups, the networks it is on, the drop-ins a
package installs outside the repository.

#### Values etc marks

`sshd` and `ssh` expand some values before they use them: a `%` token other than `%%`, such as
`%h` or `%u`, a `${VAR}` variable, and a `~` for the home directory at the start. errata marks
such a value not literal, as [Values a file only computes](#values-a-file-only-computes) says. A
template file is read as the file it renders, as [`ini`](#ini) says, so `sshd_config.j2` is read in
the `sshd` dialect, and a value with the engine's marks, or inside one of its blocks, is not
literal. So is every value a file read through an include inside one of its blocks sets, since the
engine may leave the include out. Every other value is the text the tool reads, which errata does not check: a `Port` of
`x` is returned as written.

#### apt

`apt` reads `apt.conf` and the drop-ins of `apt.conf.d` as apt-pkg's `ReadConfigFile` reads them,
apt.conf(5) first and apt 3.0's `configuration.cc` where the page is silent. A statement ends at a
`;`, `{` or `}` outside double quotes and may run over lines; its value is at the line the value
starts on.

- `Scope::Key "value";` and `Scope { Key "value"; };` set one full name, which `key` names with
  `::`, such as `key: Unattended-Upgrade::Automatic-Reboot`. Names match in any case. A scope's
  name is not inherited: `key: Unattended-Upgrade` does not return the values under it, and
  makes the rule unknown, as the next point says.
- apt keeps a name's own value apart from the names below it, and its readers pick one. `key`
  alone returns the name's own value, the one apt's `Find` and `FindB` read, as
  unattended-upgrades reads `Automatic-Reboot`. A name set again keeps the last value, in
  whichever file sets it, so this is one value at most; the names below it never count, so
  `K:: "false"; K "true";` returns `true`, as apt reads it. A key that sets no value of its own
  returns none, which makes the rule unknown unless `allow_empty` lists the extractor. A key on a
  name that holds a list and no value of its own, or an empty one such as `K ""; K:: "m";`, makes
  the rule unknown whatever `allow_empty` says, since `Find` reads the empty value there and a
  rule over it would pass whatever the list holds: the message says to read the list with the
  key and `::`.
- A `key` that ends in `::`, such as `key: 'Unattended-Upgrade::Origins-Pattern::'`, returns the
  list below the name, as python-apt's `value_list` reads it for unattended-upgrades'
  `Origins-Pattern`, `Allowed-Origins` and `Package-Blacklist`: the value of every name directly
  below it, in the order apt made them. A value with no name inside a scope, or one written
  `Name:: "value";`, adds a member at the end, a later file after an earlier one. A named one,
  such as `Origins-Pattern::extra "o=x";`, is in the list too; set again, it keeps its place and
  takes the new value. A name made only by a deeper one, such as `Origins-Pattern::x::y`, is in
  the list with the empty value. A list's key that also holds a value of its own makes the rule
  unknown: apt's `FindVector` reads that value split at commas in place of the list, and
  errata cannot tell which of the two reads the key.
- `#clear Name;` erases the name's value and every name below it, so errata returns only what is
  set after it; `#clear` of a scope above the key does the same. `#clear` of a name directly
  below the key leaves that name in the list with the empty value, as apt leaves it. A `#clear`
  inside a scope, a directive apt does not know and `#clear` with no name are refused, as apt
  refuses them.
- `#include /etc/apt/path;` reads a file, and with a path ending in `/` the drop-ins of a
  directory, in place, where `/etc/apt` is the directory of the file `file:` names, or for a drop-in
  the directory above `apt.conf.d`. An included file that is not there, a directory of which git
  tracks no file, a relative path (apt opens it from the directory it runs in), any other path and
  includes nested more than 11 deep, apt's limit, make the rule unknown: what the include would set
  is not in the repository, so no rule passes on it.
- `//` to the end of the line, `#` to the end of the line unless `clear`, `include` or
  `x-apt-configure-index` follows it, and `/* */`, over lines, are comments outside double quotes,
  wherever on the line they start. `#x-apt-configure-index` sets nothing.
- A value in quotes is as written; several quoted strings after a name are joined with one space,
  as apt joins them. An unquoted value is one word, with `%XX` read as its byte. A tab is eight
  spaces, as apt expands it before it reads a line.
- A value that holds a `$` is not literal. unattended-upgrades reads its origin lists through
  Python's `string.Template`, which substitutes `$distro_codename` and `${distro_codename}`, reads
  `$$` as one `$` and stops on any other `$`, so the text is not what it reads.
- In a template, a `#clear` inside one of the engine's blocks erases nothing, since the engine may
  leave it out, and marks every value it would erase not literal, as a value set inside a block
  is. A block whose tags sit in `//` comment lines counts too, and so does a `#clear` in a file
  an `#include` inside the block reads.

With `files:` over the drop-ins of an `apt.conf.d`, errata reads the drop-ins apt reads, in apt's
order, then the `apt.conf` beside that directory when git tracks one, a template of it
included, as apt reads `apt.conf` last, so its values override the drop-ins'. A repository with
no `apt.conf` reads the drop-ins alone, so `files: [etc/apt/apt.conf.d/*]` covers both layouts.
The drop-ins apt reads have a name with no extension or `.conf`, of letters, digits, `_`, `-`,
`:` and `.`, that neither starts nor ends with `.`, read by name. `50unattended-upgrades.dpkg-old`, `80a+b` and `.hidden` are passed over, and
`60a:b` is read: apt.conf(5) leaves out the `:` its code takes. A file `file:` names is read
whatever its name.

apt passes over three faults at the end of a file that errata refuses, since a value read from
such a file may not be the one apt holds: a scope never closed, a `}` that closes none, and a `/*`
never closed. errata also refuses a NUL byte, past which apt reads no more of a statement, and a
name that starts with `#` after a `{`, which apt reads as a name. Like apt it refuses a statement
with no `;`, more than one word after a name, and a `{` with no name before it; each refusal names
the line.

errata reads the files, not the configuration apt builds at run time: the file `APT_CONFIG` names,
the `-o` options of a command line, apt's built in defaults and a `Dir::Etc::Parts` that points
apt at another directory are not read, and a `binary::apt-get::` scope is a name like any other,
not moved to the root for that program. A list's key sees the values `value_list` returns, not
the names below them: a named member's name is not a value. A Jinja template that writes `{% %}`,
`{{ }}` or `{# #}` outside quotes, such as an Ansible role's `{{ ansible_managed }}` line, does not
parse as apt's grammar; errata refuses it, and the message names the Jinja tag on the line.

### `sudoers`

`sudoers` reads a sudoers file as sudo reads it, with the files it includes, and returns the
values of one Defaults setting, the commands the file grants one user, or every command it grants
anyone. `file:` names the file,
which stands for `/etc/sudoers`. `files:` names the drop-ins of a `sudoers.d`, a list or a glob as
[A set of files](#a-set-of-files) says, read as `#includedir` reads a directory: by path, leaving
out a file whose name, once a template suffix is taken off, holds a `.` or ends in `~`. All the
files one spec reads share their aliases, as they do in sudo. A spec sets exactly one of
`defaults:`, `user:` and `grants: true`.

```yaml
extract:
  path:   {sudoers: {file: roles/base/files/sudoers, defaults: secure_path}}
  deploy: {sudoers: {file: roles/base/files/sudoers, user: deploy}}
  ops:    {sudoers: {files: [etc/sudoers.d/*], user: '%ops'}}
  every:  {sudoers: {file: roles/base/files/sudoers, grants: true}}
```

A line is read as sudo's lexer reads it: a `\` at the end of a line joins the next to it, a `#`
starts a comment outside double quotes unless a digit follows it at the start of a word (`#1000`,
`%#50`, a user or group ID), a `\` keeps the character after it, and a part in double quotes is
taken whole without its quotes. A line errata cannot read makes the rule unknown, and the message
names it: visudo refuses such a line, and sudo since 1.9.3 drops it and reads on, so what the file
grants without it is not what it says. Lines end at `\n`, `\r\n` and a lone `\r`, as every kind
numbers them; sudo drops a line with a lone `\r` in it, where errata reads two.

#### Defaults settings

`defaults:` names a setting, such as `secure_path` or `timestamp_timeout`, and returns each value a
Defaults line gives it, in the order sudo reads the files, at the line of the value. The value is
text, in one of four forms:

| The line writes | The value |
|---|---|
| `requiretty` | `true` |
| `!requiretty` | `false` |
| `secure_path="/usr/sbin:/usr/bin"` | `/usr/sbin:/usr/bin`, the value unquoted |
| `env_keep += "HOME PATH"`, `env_keep -= LANG` | `+=HOME PATH`, `-=LANG`: the operator, then the value unquoted |

So a value that adds to a list never equals one that sets it. The scope of a scoped line is the
value's condition: `Defaults:%ops`, `Defaults@web1`,
`Defaults>root` or `Defaults!/usr/bin/su`, with its list's entries as written and joined by commas
without the white space sudo allows around them, so `Defaults: bob, alice` is `Defaults:bob,alice`.
A value of a line with no scope has none. errata does not resolve an alias in a scope, nor decide
which user, host or command a scope covers.

sudo applies the Defaults lines with no scope first, then the host, user, Runas and command ones,
each in file order, and a later value replaces an earlier one; errata returns every value in file
order, so an `assert` can name the one it means, and `agree` sees the lines disagree. errata does
not check the name of a setting against the ones sudo knows, so a misspelt setting gives no
value, where visudo refuses the line and sudo logs it.

#### Grants to a user

`user:` names an entry of a user list as sudo writes it: a user, `#uid`, `%group`, `%#gid`,
`%:group` for a non-Unix group, `+netgroup` or `ALL`. It returns a record, as
[Records](#records) describes, for each command of each user specification whose user list
grants the entry, in file order, at the line of the command. Each record has these fields:

| Field | Holds |
|---|---|
| `user` | the specification's user list, a list |
| `host` | its host list, a list |
| `runas` | the users the command runs as, a list: `(invoking user)` for `()` and `(:group)`, which run it as the user who runs sudo, and empty when the line names no Runas list, so sudo uses `runas_default`, `root` unless a Defaults line sets it |
| `runas_group` | the groups the command runs as, a list |
| `tags` | the tags that hold for the command, such as `NOPASSWD` or `NOEXEC`, a list |
| `options` | the options that hold for it, such as `TIMEOUT=10` or `CWD=/srv`, a list |
| `command` | the command and its arguments, its words joined by one space, a `!` before a command the line denies |

Each entry of a list is at the line it is written on. A command takes the Runas lists, the tags
and the options of the command before it in its list, as sudo carries them over, until it sets its
own; a tag replaces its opposite (`PASSWD` and `NOPASSWD`), and `ROLE` and `TYPE`, like `PRIVS`
and `LIMITPRIVS`, carry over as a pair, so a command that sets one takes the other only from its
own line. A command's words are joined by one space. A double quote is part of its word, a `\`
stays before `*`, `?`, `[`, `]`, `!` and `^`, which it keeps from matching as a pattern, a `\`
before `:`, `\`, `,`, `=`, `#` or white space is dropped and the byte kept, and `""`, which allows
no arguments, stays in the command. errata does not read every command sudo does, and these make
the rule unknown: a command or a first argument that starts with `^`, a regular expression sudo
1.9.10 and later match; a `\` before any other byte, where sudo drops the line; and a `#` inside
double quotes, where sudo ends the command. A digest stays before its command, as
`sha256:... /usr/bin/x`; a `!` after it, `sha256:... !/bin/su`, denies the command, which is then
written `!sha256:... /bin/su`. errata reads one digest before a command, so a list of them, which
sudo allows (`sha224:...,sha256:... /usr/bin/x`), makes the rule unknown. A specification with
several host lists, `alice web = /a : db = /b`, gives each command its own hosts.

The four kinds of alias, `User_Alias`, `Runas_Alias`, `Host_Alias` and `Cmnd_Alias` (or
`Cmd_Alias`), are resolved wherever a list names one, in any of the files a spec reads, an alias
inside another too. A command alias gives a record for each of its commands. A negated alias of
one entry is that entry negated, so two negations cancel; of several, one entry `!(a, b)`, since
sudo negates what the alias matches as a whole. An alias the files do not define, one that holds
itself, and one defined twice make the rule unknown: visudo refuses a second definition, and sudo
since 1.9.3 drops it and keeps the first.

A user list grants the entry as sudo decides it: the last entry that matches wins, so in
`ALL, !bob` bob is denied, and an alias's outcome is negated with a `!` before it. `ALL` matches
every entry, and an entry matches itself. What else matches is the host's to decide:

- For a `user:` that names a user, by name or by ID: a group, a netgroup and the other form of
  the user's name, since the host's `/etc/group`, passwd, LDAP or nsswitch say whom they hold.
- For a `user:` that names a group: the same group named by ID where it is named by name, or the
  other way round, and the group written as a Unix and as a non-Unix group (`%ops` and `%:ops`).
- A name in another case, `Bob` for `bob` or `%Ops` for `%ops`: sudo matches user and group names
  in any case unless `case_insensitive_user` or `case_insensitive_group` is turned off. errata
  takes such a name as one that does not match only when a Defaults line with no scope in the
  files turns the flag off and no scoped line sets it, since a file outside the repository may
  set it too.

A grant that depends on such an entry, `%sudo ALL = ALL` or `ALL, !%wheel ALL = /c`, is returned not
literal, as [Values a file only computes](#values-a-file-only-computes) says: the rule is unknown,
or with `skip_not_literal` the grant is left out and the rule judges what the file grants the
entry by name. A `user:` that names a netgroup takes only that netgroup and `ALL`.

errata returns every grant and decides none of the rest: which host the host list covers, whom
the Runas lists allow, which command a pattern or a directory matches, or the grant sudo takes
when two match (the last). It does not add the `SETENV` sudo implies for a command of `ALL`.

#### Every grant

`grants: true` returns the same records as `user:`, one for each command a user specification
grants, but for every specification in the files, whatever its user list: the `user` field says whom
each grant names, with its aliases resolved and a `!` before an entry it denies. A user named in
double quotes with a `!` of its own, `"!bob"`, is written `!bob` as well, the same as a denied bob.
It is the selector for a claim about the whole file, such as "no grant skips the password but the
deploy user's":

```yaml
extract:
  every: {sudoers: {file: roles/base/files/sudoers, grants: true}}
assert: every.all(g, !('NOPASSWD' in g.tags) || g.user == ['deploy'])
```

The `NOPASSWD` tag is one way a grant skips the password; a Defaults line that turns
`authenticate` off is the other, for every grant in its scope, so a claim that nothing skips the
password reads `defaults: authenticate` too and holds its values to `true`, as the example
`only-the-api-runs-without-a-password` does.

errata decides nothing about the user list here, so a record is not literal only where a template
marks it. The key is `grants` because it returns the grants themselves, where `user:` returns the
grants that reach one entry; `true` is its only value, and `false` is the key left out.

#### sudo's includes

`#include` and `@include` read a file, and `#includedir` and `@includedir` the files of a directory
that git tracks, by name, leaving out those whose name holds a `.` or ends in `~` and those in a
directory below it, as sudo does. They are read in place, before the lines after them. `#include`
and `#includedir` count only at the start of a line, as sudo's lexer reads them, so an indented
one is a comment; `@include` and `@includedir` may be indented. A path in double quotes may hold
white space, `%%` is a `%`, and a comment may follow the path. A relative path is read below the
directory of the file that includes it, as sudo 1.9.1 and later read it. The file `file:` names
stands for `/etc/sudoers`, so its directory stands for `/etc`, or the directory above it for a file
in a `sudoers.d`, and a path under `/etc` is read below that directory:
`@includedir /etc/sudoers.d` in `roles/base/files/sudoers` reads `roles/base/files/sudoers.d`. A
directory the repository does not hold has no files, so drop-ins only the host holds, such as
cloud-init's `90-cloud-init-users`, are not seen.

An include errata cannot read makes the rule unknown, since what it sets is not in the
repository: a path outside `/etc`, one that climbs out of the directory that stands for `/etc`
(`../outside`, `/etc/../outside`), one that holds `%h`, which sudo replaces with the host's name,
one a template computes, and a file named outright that the repository does not hold, which the
host may hold, and which sudo since 1.9.3 logs as missing and reads on without. Includes nest at
most 128 deep, sudo's limit, so a file that includes itself is refused.

#### Values sudoers marks

A template file is read as the file it renders, as [`ini`](#ini) says, so `sudoers.j2` is read as
sudoers. A line that holds only one of its engine's tags, such as `{% for u in users %}`, is
passed over, and a value with the engine's marks, or inside one of its blocks, is not literal, as
is a record with any such part. A user list entry the engine renders, such as `{{ user }}`, may be
any user, so `user:` returns a grant that depends on it, not literal. A host's name, its groups, and
a file outside the repository are the host's, never the file's; the sections above say how each
reaches a rule.

### `table`

`table` reads a Unix field table, one row to a line, and returns the values of one column,
`column`, in file order, each at the file and the line of its field. `dialect` names the table;
left out, the file's name chooses, once a template suffix is taken off. The columns have the
names the table's man page gives them:

| Dialect | Chosen for | Columns | Reads as |
|---|---|---|---|
| `fstab` | `fstab` | `spec`, `file`, `vfstype`, `mntops`, `freq`, `passno` | util-linux's libmount |
| `passwd` | `passwd` | `name`, `password`, `uid`, `gid`, `gecos`, `directory`, `shell` | glibc's nss_files |
| `group` | `group` | `group_name`, `password`, `gid`, `user_list` | glibc's nss_files |
| `hosts` | `hosts` | `ip_address`, `canonical_hostname`, `aliases`, `names` | glibc's nss_files |
| `exports` | `exports`, a `.exports` file in `exports.d` | `path`, `client`, `options` | nfs-utils' exportfs |
| `crypttab` | `crypttab` | `target`, `source`, `key_file`, `options` | systemd-cryptsetup-generator |

hosts(5) has no `names`: it is errata's, the canonical name and the aliases together, since the
resolver finds a row by any of them. A file whose name chooses no dialect is refused at load;
write `dialect:`. `shadow`, `gshadow` and the other tables are not read. `files:` reads a
[set of files](#a-set-of-files), each file one table in the dialect `dialect:` or the first
entry's name chooses, so `files: [etc/exports, etc/exports.d/*.exports]` reads the exports in
exportfs's order, and `files: [hosts/*/fstab]` the fstab of every host.

```yaml
extract:
  srv_opts: {table: {file: etc/fstab, column: mntops, row: {file: /srv}}}
  web1:     {table: {file: etc/hosts, column: ip_address, row: {names: web1}}}
  admins:   {table: {file: etc/group, column: user_list, row: {group_name: wheel}}}
  nfs_ro:   {table: {file: etc/exports, column: options, row: {path: /srv/nfs, client: '@trusted'}}}
```

`row` keeps the rows whose columns hold the values it names, every column it names: a field
equal to the value, or a list one of whose items is. Left out, every row is kept. A value is
compared as written, byte for byte, but for the host names of `hosts`, which glibc compares in any
case of the ASCII letters: `row: {names: WEB1}` selects the row that names `web1`. A value is the
text the tool reads, so an escape fstab or exports decodes is decoded, in the value and before
`row` compares it: `/mnt/my\040disk` is `/mnt/my disk`. A path is not cleaned, so `/srv/` selects
no row that writes `/srv`. When several rows match, errata returns the column of each, in file order; glibc's
lookups take the first row that names a user, a group or a host.

A list column returns its items, each one value at its line: `mntops`, `user_list`, `aliases`,
`names`, and the `options` of `exports` and `crypttab`. A rule asks whether the list holds an item,
which `'noatime' in srv_opts` or `admins.exists(u, u == 'alice')` answers. A list with no item
gives no value, so a rule over a group without members lists the extractor in `allow_empty`. The
items keep the file's order, and for `exports` the defaults come first. Order matters to the
tools: libmount and exportfs apply options left to right, so a later option overrides its
opposite. `/srv -ro trusted(rw)` exports read-write to `trusted`, whose options are `[ro, rw]`, so
`'ro' in opts` holds for a client that may write. Test for the absence of the opposite instead:

```yaml
assert: "!('rw' in export) && !('async' in export)"
```

`mntops` items are split at commas outside double quotes, as libmount reads `context="a,b"`; an
`exports` option list, whose quotes are gone by then, and a `group` member list at every comma,
glibc skipping the white space before each member. An empty item is left out; `aliases` are the
words after the canonical name.

Each dialect splits a line as its tool does:

- `fstab`: fields are runs of anything but spaces and tabs, and a line whose first field starts with
  `#` is a comment. A row has three fields at least, as libmount reads it: a row that leaves out
  `mntops` has no option, and `freq` and `passno` are `0` when it leaves them out, at the row's
  line, as fstab(5) says. libmount decodes each `\ooo` in `spec`, `file`, `vfstype` and `mntops` to
  the byte it writes, `\040` a space and `\054` a comma, before it splits the options, and so does
  errata. `freq` and `passno` are the numbers libmount reads: `010` is `10`, and a number past 64
  bits is the low 32 bits of the long strtol clamps it to, so `99999999999999999999` is `-1`. A row
  is passed over, as libmount refuses it, when its `freq` or `passno` has no digit or anything after
  its digits, such as `3y` or `0x1`, or a number past 64 bits has more of the line after it. Words
  past the sixth field are not read.
- `passwd` and `group`: fields are split at `:`, the last column taking the rest of the line, so a
  `:` in a shell stays in it, and a line that starts with `#` after white space is a comment; a `#`
  anywhere else is text. glibc reads a `passwd` row of four fields, `gecos`, `directory` and `shell`
  then empty, so `toor:x:0:0` is a user with uid 0, and a `group` row of three, with no member. A
  `uid` or `gid` is the number glibc reads: white space, a `+` or a `-` and leading zeros before
  the digits are read, so `00`, `+0`, ` 0` and `-0` are all `0`, and `row: {uid: '0'}` finds
  each. A row whose id has no digit, anything after its digits, or a value past 32 bits, `-1`
  included, is passed over, as glibc passes it over. A row whose name starts with `+` or `-` is
  one of nss compat's, and glibc reads an empty id there as `0`: in `passwd` when a `:` follows it,
  so `+@admins::::::` is a user with uid 0, and in `group` always. glibc also reads a compat row of
  fewer fields than four, such as `+` or `+nis` alone, as a user with uid 0; errata passes it over,
  as it passes over every row too short for its table, so a rule that must see every uid 0 user
  checks for such a line with a `regex` extractor too.
- `hosts`: a `#` anywhere starts a comment. A row has an address and a canonical name, and every
  word after the canonical name is an alias. A row whose address is no IPv4 or IPv6 address, such
  as `010.0.0.1` or `fe80::1%eth0`, is passed over, as glibc passes it over.
- `exports`: a `#` that starts a word starts a comment, and one inside a word is text. A `\` right
  before the line end joins the next line to it; one with a space after it is a word. A word runs to
  white space outside double quotes, its quotes are dropped wherever they are, and each `\ooo` below
  `\400` is the byte it writes, as nfs-utils reads a word: `"/srv/my share"`, `/srv/"my share"` and
  `/srv/my\040share` are one path. A quote left open at a join goes on across it, the join one
  space. A line is a path and clients, each a host, a network, a wildcard or an `@netgroup` with its
  options in parentheses. Each client is one row of `path`, `client` and `options`: the default
  options, then the client's own, each at its line. A word that starts with `-` where a client
  would start adds its options to the defaults, and the word after it is the client whatever it
  starts with, so in `/srv -ro -sync a` the client `-sync` and the client `a` both have `[ro]`.
  A client written as `(rw)` alone, with a space before it, a path with no client, and a `-` word
  that ends the line, are the client `*`, every host, as exportfs exports them, at the line of the
  `(rw)`, of the path or of the `-` word, so `row: {client: '*'}` finds every export to the world,
  `/srv a(rw) -ro` included. exportfs stops reading a file at its first error, and errata refuses
  the file there, naming the line: an empty path, an option list without its `)` at the end of the
  word, an option exportfs does not know or an empty one (`rw,,sync`; a comma that ends the list
  is read), and a quote left open at a line end that joins nothing. errata knows the options
  nfs-utils' parseopts reads, `mapping=` and the debug build's `fsloc=` not among them, and checks
  the values of `anonuid=` and `anongid=` (a decimal number), `fsid=` (`root`, a number in C's
  decimal, octal or hex, or a UUID of 32 hex digits), `sec=` (flavors among `krb5`, `krb5i`,
  `krb5p`, `unix`, `sys`, `null` and `none`, split at `:`), `xprtsec=` (`none`, `tls` and `mtls`,
  split at `:`) and `reexport=` (`auto-fsidnum`, `predefined-fsidnum` or `none`). It does not check
  the values of `mountpoint=`, `mp=`, `refer=`, `replicas=`, `squash_uids=` and `squash_gids=`; a
  squash list goes on over a comma that a digit follows, as parsesquash reads it. A word the
  engine of a template writes is not refused.
- `crypttab`: as `fstab`, without escapes; a row has two fields at least, `key_file` is `none` when a
  row leaves it out or writes `-`, as systemd reads both, and `options` has no item when the row
  leaves it out or writes `-` or `none`.

A row with fewer fields than its table needs is passed over, as the tool passes over it. Lines end
at `\n`, `\r\n` and a lone `\r` in every dialect, as the [XML values](#xml-values) says every kind
numbers them, though the C tools end a line at `\n` alone: a `passwd` line that ends in `\r\n` has a
shell that ends in `\r` on the host, and exportfs joins a line only at a `\` before a `\n`.

#### The file's values and the host's

Every value is literal, the text the tool reads from the file, and several name what only the host
resolves: fstab's and crypttab's `UUID=`, `LABEL=`, `PARTUUID=` and `PARTLABEL=`, which name a
device by what is written on it; an exports client by `@netgroup`, which NIS or LDAP fills, and by a wildcard or a network,
which DNS and the connecting address decide; the `+` and `-` lines of `passwd` and `group`, which
nss compat fills from NIS; and a host name, which the resolver may also find in DNS when `hosts`
has no row for it. A rule compares the text, so two files agree when they write the same UUID, not
when two UUIDs name one disk. Nor does errata add what the tool adds by default: mount's
`defaults`, exportfs's `ro`, `sync` and `root_squash`, or a group a user is in by the `gid` of
`passwd` alone. The client `*`, the key file `none` and the defaults of `freq` and `passno` are
the values the tool reads where the file writes none or writes `-`.

#### Values table marks

A template file is read as the file it renders, as [`ini`](#ini) says, so `fstab.j2` is read in the
`fstab` dialect. Every cell of a line that holds the engine's marks or lies inside one of its blocks
is not literal, and a field runs on through an expression, so `{{ dev }} /srv ext4 defaults` has the
four fields it renders. A row whose `row` column the engine writes may be the row the spec names on
the host, so errata selects it and marks its values not literal: the rule is unknown, unless
`skip_not_literal` lists the extractor. Every other value is literal.

### `udev`

`udev` reads udev rules files as systemd-udevd 257 reads them, and returns every value the rules
assign to one key, `key`, in the order udev applies them, each at the file and the line of that
key and value. `key` is an assignment key as a rule writes it: `MODE`, `OWNER`, `GROUP`, `NAME`,
`SYMLINK`, `TAG`, `RUN`, `RUN{builtin}`, `OPTIONS`, or one with an attribute, such as
`ENV{ID_FS_TYPE}`, `ATTR{power/control}`, `SYSCTL{vm.dirty_ratio}` or `SECLABEL{selinux}`. udev
reads `RUN` as `RUN{program}`, and so does `key`. `op` keeps only the values assigned with one
operator: `=`, `+=`, `-=` or `:=`, those udev reads the key with. `tests` keeps only the rules that
test a set of match keys, compared as written, as
[Selecting rules by match keys](#selecting-rules-by-match-keys) says.

```yaml
extract:
  mode:   {udev: {file: deploy/udev/99-printer.rules, key: MODE, tests: {SUBSYSTEM: usb, "ATTR{idVendor}": "0a5f"}}}
  links:  {udev: {files: [etc/udev/rules.d/*.rules, usr/lib/udev/rules.d/*.rules], key: SYMLINK, op: "+="}}
  fstype: {udev: {file: rules.d/60-disk.rules, key: "ENV{ID_FS_TYPE}"}}
```

Each value is the text between the quotes, with `%%` and `$$` read as udev applies them, as
[Values udev substitutes in](#values-udev-substitutes-in) says. A report names its key and
operator beside it, such as `key "SYMLINK+="`, and its rule's match keys as its condition, such
as `when "SUBSYSTEM==\"usb\", ATTR{idVendor}==\"0a5f\""`. A value assigned with `-=` takes the
value away, so an `assert` that means what the device ends with names `op`.

#### Reading a rules file

- A rule is one line. White space before a line is passed over, and a line that then starts
  with `#` is a comment, between the lines of a rule too. A `\` at the very end of a line joins
  the next line to it; with a space after it, it joins nothing.
- A rule is keys and values, each `KEY=="value"` or `KEY{attribute}=="value"`, with commas or
  white space between them. The operator is `==` or `!=` for a match key, and `=`, `+=`, `-=` or
  `:=` for an assignment. The value is in double quotes, a `\"` inside it a quote. Written
  `e"..."`, it reads C escapes such as `\n`, `\x41` and `\u00e9`, as cunescape does, so `\u`
  writes any code point, a surrogate too, and `\U` only a character. Written `i"..."`, a match
  key matches in any case, ASCII letters only, as udev folds them; `ei"..."` and `ie"..."` do
  both.
- udev reads some operators as others, with a warning, and so does errata: `+=` as `=` for
  `MODE`, `OWNER`, `GROUP`, `NAME`, `OPTIONS`, `ATTR` and `SYSCTL`; `:=` as `=` for `ENV`, `TAG`,
  `ATTR`, `SYSCTL` and `SECLABEL`; and any assignment to `PROGRAM` and `IMPORT` as `==`.
- udev drops a rule it cannot read whole, so none of its values applies, and errata drops it
  too: an unknown key, or one written with an operator or an attribute udev does not take it
  with; a value outside double quotes or with no closing quote; a `#` after the keys, which is no
  comment in udev; a prefix other than `e` and `i`, or one written twice; `i"..."` on an
  assignment, or on `TEST`, `PROGRAM` or `IMPORT`; an `e"..."` escape cunescape refuses;
  `NAME="%k"` or `NAME=""`; an `ENV` udev keeps for itself, such as `ENV{DEVNAME}`; an `OPTIONS`
  of `link_priority` or `log_level` it cannot read; a `TEST` mode that is no octal mode
  (`TEST{}` is a `TEST` with no mode); and a rule joined over lines to 16384 bytes or more. An
  `OPTIONS` value udev does not know is passed over alone, and the rule's other keys apply.
  `udevadm verify` names each of these.
- A line of 16384 bytes or more stops udev's read of the file, and a NUL byte ends a line in
  udev and not in errata, so errata refuses either file and the rule is unknown. Lines end at
  `\n`, `\r\n` and a lone `\r`, as every kind numbers them.

#### The files of rules.d

`file:` reads one file, whatever its name. `files:` reads the files of rules.d directories, a
list or a glob matched against the files git tracks, as [A set of files](#a-set-of-files) says,
in udev's order: of a directory named `rules.d`, only the `.rules` files whose name does not
start with a `.`, once a template suffix is taken off, by name across the directories. Of two
files of one name, udev reads only the one in the directory it ranks first: the directory above
`rules.d` ending in `etc/udev`, then `run/udev`, `usr/local/lib/udev` and `usr/lib/udev`, the
four systemd 257 searches. errata ranks `lib/udev` with `usr/lib/udev`, its path on a system
whose `/lib` leads to `/usr/lib`, so `etc/udev/rules.d/50-x.rules` masks `usr/lib/udev/rules.d/50-x.rules` whatever the
order `files:` lists them. A file git tracks as a symlink to `/dev/null` masks its name and sets
nothing, as udev reads it. Of two files of one name in directories udev does not rank, the first
listed masks the other. A template is the file it renders, so `etc/udev/rules.d/60-x.rules.j2`
masks `usr/lib/udev/rules.d/60-x.rules`. udev applies a later assignment over an earlier one, and the first `:=`
ends the assignments of its key; errata returns every value, so an `agree` rule sees the files
disagree, and an `assert` names the one it means.

#### GOTO and LABEL

`GOTO="name"` jumps, when its rule's match keys hold, to the first rule after it in the same file
whose `LABEL` is that name, past the rules between; a `GOTO` with no such `LABEL` is passed over,
and so is a rule's second `GOTO`. A rule past a `GOTO` holds only where the `GOTO` does not jump,
so its condition starts with what the `GOTO` tests, outermost first: one key with its operator
turned, so `SUBSYSTEM!="usb", GOTO="end"` gives the rules up to `LABEL="end"` the condition
`SUBSYSTEM=="usb"`, or `not (...)` around several keys. A rule a `GOTO` jumps to holds where
that `GOTO`'s keys do, each one in the condition as written. A `GOTO` with no match key always
jumps, so udev reaches the rules past it only by the jump of a `GOTO` before it to a `LABEL`
among them, the else of an if, and a rule no jump reaches gives no value. Where a rule may be
reached by two ways that do not meet again, such as past one `GOTO` or by the jump of an earlier
one whose `LABEL` lies inside its skip, no condition errata writes states when udev applies it,
so a value there makes the rule unknown, and the message names the `GOTO`s.

#### Selecting rules by match keys

`tests:` names match keys and values, such as `SUBSYSTEM: usb` and `ATTR{idVendor}: 0a5f`, and
keeps the rules that test each of them: a rule that tests the key with `==` and the value as
written, or that a `GOTO` before it gives that test as above. errata compares the value as
written, as text, and never as udev's pattern, so it does not tell which rules apply to a
device: `tests: {KERNEL: sda}` does not keep a rule of `KERNEL=="sd*"`, nor of
`KERNEL=="sda|sdb"`, and it does not keep a rule with no `KERNEL` key, which udev applies to
every device. A value written `i"..."` in the rule compares in any case, ASCII letters only. A
key udev does not match with, such as `MODE`, is refused at load.

#### Values udev substitutes in

udev substitutes in a value before it applies it: a `%` before one of the letters `N`, `s`, `E`,
`k`, `n`, `b`, `d`, `p`, `M`, `m`, `c`, `P`, `D`, `L`, `r` and `S`, such as `%k`, and a `$`
before a name such as `$kernel` or `$env{ID_SERIAL}`. errata marks such a value not literal, as
[Values a file only computes](#values-a-file-only-computes) says. udev applies `%%` as a `%` and
`$$` as a `$`, so a value with no other substitution is returned as udev applies it:
`RUN+="/bin/sh -c 'date +%%s'"` returns `/bin/sh -c 'date +%s'`. udev never formats an
`OPTIONS` value: it reads the option when it loads the rules, so `OPTIONS="static_node=a%%b"`
is returned as written, and literal. A template file is read as the file it renders, as [`ini`](#ini) says, so `99-x.rules.j2` is a rules file, and a value with the engine's
marks, or inside one of its blocks, is not literal.

#### What the host decides

A rules file is the file's, and what applies to a device is the host's in ways errata does not
read:

- errata selects rules by their keys as written and does not match devices: which rule holds for
  a device depends on its properties, its parents (`ATTRS`, `KERNELS`, `SUBSYSTEMS`, `DRIVERS`),
  and what `PROGRAM`, `IMPORT` and `TEST` find when udev runs them.
- udev resolves `OWNER` and `GROUP` names when it loads the rules, and drops a rule that names a
  user or group the host does not know.
- udev splits a `SYMLINK` value at white space into several links, and writes `_` for each
  character a device name may not hold, unless `OPTIONS="string_escape=none"`; errata returns the
  value as written, so `SYMLINK+="a b"` is one value for two links, and a check on one link
  splits the value or asks whether it holds the link.
- udev drops a rule whose `RUN{builtin}` or `IMPORT{builtin}` names a builtin its build does not
  have, such as `blkid` without libblkid.
- The rules a package installs under `/usr/lib/udev/rules.d` are not in the repository unless it
  holds them, and a file of theirs may mask or be masked by one errata reads.

### `audit`

`audit` reads Linux audit rules as auditctl 4.2 loads them into the kernel, and returns the
watches, the syscall rules or one setting that the files leave loaded, each at the file and the
line that wrote it. `rules: watch` returns the path of each watch a `-w` line adds;
`rules: watch` with `as: record` returns a record of each watch, and `rules: syscall` with
`as: record` a record of each `-a` or `-A` rule. `option` names a setting without its dashes, one
of `e`, `f`, `b`, `r`, `backlog_wait_time` and `loginuid-immutable`, and returns the value the
last line that sets it gives, or no value when no line does. Write exactly one of `rules` and
`option`.

```yaml
extract:
  ufw:     {audit: {files: [etc/audit/rules.d/*], rules: watch}}
  watches: {audit: {files: [etc/audit/rules.d/*], rules: watch, as: record}}
  calls:   {audit: {file: etc/audit/audit.rules, rules: syscall, as: record}}
  locked:  {audit: {files: [etc/audit/rules.d/*], option: e}}
```

A watch's record has the fields `path`, the path without its trailing slashes; `perms`, the
letters of `-p` in the order `rwxa`, and `rwxa` when the line gives none; and `key`, the list of
its keys in order. A syscall rule's record has `list` and `action`, such as `exit` and `always`;
`fields`, the `-F` and `-C` fields as written, in order; `syscalls`, the names and numbers `-S`
gives, in order, `all` when the rule names none, and none on the `task` list; and `key`, as for a
watch, a `-F key=` among them. These are the rules and fields auditctl(8) describes under `-w`,
`-p`, `-k`, `-a`, `-S`, `-F` and `-C`. A setting is the value auditctl sends: `-e` and `-f` as
written; `-b`, `-r` and `--backlog_wait_time` read as C's strtoul reads them, so `0x2000` is
8192, `010` is 8 and `100k` is 100, kept to 32 bits; and `--loginuid-immutable` as `true`.

```yaml
assert: >-
  ufw.exists(p, p == '/etc/ufw') &&
  watches.exists(w, w.path == '/etc/ufw' && w.perms.contains('w')) &&
  locked[0] == '2'
```

#### Reading a line

errata reads each line as auditctl(8) `-R` reads a rules file: as the words of a command line,
which auditctl's options are.

- A line whose first word starts with `#` is a comment, and so is an empty line. A `#` after a
  word is no comment: auditctl refuses the words after it.
- Words are split at spaces, and a tab is part of a word. `\ ` writes a space inside a word and
  `\\` a backslash, except in the first word.
- Options are read as GNU getopt_long reads them: a short option's argument is the rest of its
  word or the next word, whatever it starts with; options with no argument may share a word; a
  long option may be written as any prefix that names one
  alone, as `--backlog=8192`, its argument after `=` or in the next word. `--` ends the options.
- `-D` deletes every rule loaded so far, and `-D -k key` every rule one of whose keys holds
  `key`. `-W` deletes the watch of its path, permissions and keys, and `-d` the syscall rule of
  its list, action, fields and syscalls.
- `-A` adds its rule before the rules of its list, so the last `-A` comes first.

#### What a line may not hold

auditctl stops loading at a line it refuses, so neither that line nor any after it loads, and
errata never reads such a line as a rule: it makes the rule unknown, naming the file and the line.
auditctl(8) and auditctl's messages name each of these.

- An option auditctl does not have, a word that is no option and no option's argument, an
  option with no argument after it, and an argument auditctl does not take: `-e` and `-f` other
  than `0`, `1` or `2`; `-b`, `-r` and `--backlog_wait_time` that do not start with a digit or
  pass 64 bits; a watch path that does not start with `/`, of 4096 bytes or more, or whose last
  name passes 255 bytes; `-p`
  letters other than `r`, `w`, `x` and `a`, or more than 4.
- A list and action other than those auditctl takes, written in either order around one comma,
  such as `exit,always`; the action `possible`, which auditctl drops or refuses; a field name,
  operator or value auditctl does not take for its field, such as `exit=EBOGUS` or `a0=x`, or a
  field on a list that does not take it, such as `path` off the `exit` list; a `-C` that does
  not compare two different user IDs or two different group IDs; a syscall the rule's arch does
  not name, a syscall before the arch, or on the `task`, `user`, `filesystem` or `exclude` list.
- A value of a user ID field (`uid`, `euid`, `suid`, `fsuid`, `auid`, `loginuid`, `obj_uid`) or
  a group ID field (`gid`, `egid`, `sgid`, `fsgid`, `obj_gid`) that is no number and no name a
  host resolves or a tool creates. auditctl reads a value that starts with a digit as a number,
  and any other as a name it looks up, and stops the load at a name the host does not resolve.
  glibc's files lookup returns no name that starts with `-`, `+`, `#` or white space, so such a
  value stops the load on every host. useradd and groupadd create no name that holds a `:` or a
  control byte, or starts with `=`, `!`, `<`, `>` or `&`; such a value, as the `=1000` of
  `auid==1000`, is far more often a slip than a user's name. A user ID field also takes `unset`
  and a `-` before a number, such as `-1`; a group ID field reads `-1` as a group name, which
  no host resolves.
- A key before a watch, or before a syscall or a `perm`, `path`, `dir`, `exe` or `fstype` field;
  a key holding the byte 0x01, which joins keys, or any of `!=`, `>=`, `<=` and `&=`, at which
  auditctl splits the field it adds the keys as; keys of more than 256 bytes together; more than
  63 fields.
- `-D` with any word but `-k` and a key, and a line that gives a rule after `-e 2`, or `-e` after
  `-e 2` on its line: the kernel refuses every change once the rules are locked.
- A rule written the same as one the kernel holds already, which it refuses as it adds the
  rule, and a delete of one it does not hold. errata compares rules as written, so two rules the
  kernel holds as one are read as two, as What the host decides below says.

errata refuses some lines auditctl would read, rather than read them otherwise: a line that gives
a setting and a rule; `-i`, `-c` or `--loginuid-immutable` beside another option, after which
auditctl reads no more of the line and loads no rule it gives; an empty key; `-p` on a syscall
rule; a watch with options other than `-w`, `-W`, `-p` and `-k`; the options that list, send,
or read rules, such as `-l`, `-s`, `-m` and `-R`. `-i` and `-c` alone are read, and set nothing.

A line is read up to its LF. A NUL byte, the bytes 0x07 and 0x04, which auditctl uses to mark its
escapes, a line of 6143 bytes or more, which auditctl reads as two, and a CR anywhere but right
before the LF, make the rule unknown. Right before the LF, a CR stays in the line's last word in a
file auditctl reads alone, as auditctl reads it. In a rules.d file it makes the rule unknown
unless the line is a comment: augenrules 3.1.1 and later take the CR off, and earlier ones, such
as the 3.0.9 of Debian 12 and the 3.0.7 of Ubuntu 22.04, leave it in the line's last word.
auditctl then reads `-e 2` and a CR as no `-e 2`, so the rules are never locked, and stops the
load at `-p wa` and a CR.

#### Merging a rules.d

`file:` reads one file. A file in a directory named `rules.d` is read as augenrules(8) merges a
rules.d holding that file alone; any other, such as `audit.rules`, as auditctl `-R` reads it.
`files:` reads the files of one `rules.d` directory, a list or a glob matched against the files
git tracks, as [A set of files](#a-set-of-files) says, as augenrules 4.2 merges them into
`audit.rules`:

- the files whose names end in `.rules` and do not start with `.`, in the order of `sort -V`,
  so `9.rules` comes before `10.rules`, whatever order `files:` lists them in;
- joined, so a file that does not end in a line end joins its last line to the next file's
  first, which errata refuses;
- with a CR before a comment's LF taken off (a CR on any other line makes the rule unknown, as
  [What a line may not hold](#what-a-line-may-not-hold) says), and empty lines and lines that
  start with `#`, after white space, dropped;
- with the last bare `-D` line moved first, then the last `-b` line, then the last `-f` line, and
  the last `-e` line moved to the end; every other line keeps its place.

So a bare `-D` in a later file does not drop the rules of an earlier one: augenrules moves it to
the top, before them. `-D -k key` and `-W` stay in place, and drop the rules before them. In a
lone `audit.rules`, which auditctl reads in its own order, a bare `-D` drops every rule before it.

augenrules finds those lines with awk, and mawk reads `\s` as the letter s where gawk and busybox
read white space, so the classes of some lines differ by the awk a host has: a comment or a `-e`,
`-f` or `-b` line after white space, and `-D` with white space after it. errata refuses such a
line. errata refuses a name with white space, which augenrules up to 4.1 splits, files in two
directories, and a template as `file:`; `files:` passes over a template, as augenrules passes
over any name that does not end in `.rules`.

#### What the host decides

errata reads the files; the host loads them, in ways errata does not read:

- Whether a host merges its rules.d with augenrules or loads `audit.rules` alone is its init
  system's choice, and so is the awk augenrules runs with.
- auditctl turns a watch of a directory into a rule of its `dir` field, by what the host holds
  at the path; errata returns either as a watch.
- auditctl reads a syscall without an arch in the host's own table; errata takes a name any
  table auditctl knows has, and refuses one none of them has, or one the rule's arch does not.
- The host's auditctl version decides which syscall names it knows. errata reads the names of
  auditctl 4.2.2's tables, and an older auditctl stops the load at a name added since its
  release, such as `fchmodat2`, `mseal`, `statmount`, `listmount` or `map_shadow_stack`; errata
  does not refuse those names. Debian 12 ships auditd 3.0.9 and Debian 13 ships 4.0.2.
- auditctl resolves a user or group name on the host, and stops the load at one the host does
  not know, such as `-F uid=chrony` on a host without a `chrony` user. errata takes any value
  that can be a name.
- The kernel compares rules by value, not as written: `-F auid!=unset` and `-F auid!=-1` are one
  rule to it, and so are `-S open` and `-S 2` on x86_64. It refuses the second of two such rules
  with the same key, and auditctl stops the load there, where errata reads both.
- An earlier `-i` or `-c` makes auditctl read on past a line it refuses; errata refuses the line
  regardless.
- The kernel holds the rules loaded before the files, and refuses a rule over its own limits.

### `rsyslog`

`rsyslog` reads an rsyslog config as rsyslogd 8.2504 loads it, and returns the actions, inputs or
module loads of one module, each at the file and the line that wrote it. `action` names an output
module, one of `omfile`, `omfwd`, `ompipe` and `omusrmsg`, and returns each action of it, written
as `action()` or in a legacy form such as `*.* @@collector:6514`; `input` names `imudp` or `imtcp`
and returns each `input()` of it; `module` names a module errata reads and returns each
`module()` or `$ModLoad` that loads it. `param` returns the values of one parameter of each,
named as `action()`, `input()` or `module()` writes it, in any case: each element of an array is
a value of its own. `as: record` returns a record of each instead. Write exactly one of
`action`, `input` and `module`, and one of `param` and `as: record`.

```yaml
extract:
  ports:   {rsyslog: {file: etc/rsyslog.conf, action: omfwd, param: port}}
  forward: {rsyslog: {file: etc/rsyslog.conf, action: omfwd, as: record}}
  logs:    {rsyslog: {files: [etc/rsyslog.conf, etc/rsyslog.d/*.conf], action: omfile, param: file}}
  udp:     {rsyslog: {file: etc/rsyslog.conf, input: imudp, param: port}}
```

An action's record has the fields `condition`, as the next paragraph says, and `params`, a map of
its parameters by name in lower case, an array's a list: `target` and `port` of `omfwd` and
`port` of an input are always lists. An input's and a module's record has `params` alone. A legacy
action gives the parameters `action()` would write for it: `file` or `dynafile` and `template`
for omfile, `pipe` for ompipe, `users` for omusrmsg, and `target`, `port`, `protocol`, and from
its option block `ziplevel` and `tcp_framing` for omfwd, then the parameters the `$` directives
before it set, as [Directives](#directives) says. omfwd's `port` and `protocol`, when an action
leaves them out, are `514` and `udp`, as omfwd sets them, at the line of the action. A tcp forward
that names no `streamdriver` takes the driver that `$DefaultNetstreamDriver` or
`global(defaultNetstreamDriver=...)` names last in the config, at that line, since omfwd reads it
when it connects. A parameter a module sets by another default is not added.

A word rsyslogd compares in any case is returned in lower case, as rsyslogd reads it: omfwd's
`protocol`, `tcp_framing`, `compression.mode`, `streamdriverauthmode` and
`streamdriver.permitexpiredcerts`, imtcp's `streamdriver.authmode` and
`streamdriver.permitexpiredcerts`, omfile's `compression.driver`, imudp's `schedulingpolicy` and
every action's `queue.type`. So `protocol="UDP"` gives `udp`. A report names each value's
condition, such as `when "if $programname startswith 'sshd'"`.

```yaml
assert: >-
  forward.all(f, f.params.protocol == 'tcp' && f.params.port == ['6514']) &&
  logs.exists(l, l == '/var/log/auth.log')
```

#### Reading the config

errata reads each file as readConfFile hands it to rsyslogd's lexer, and each line as the lexer
and the grammar of
[the basic structure](https://docs.rsyslog.com/doc/configuration/basic_structure.html) read it.

- White space at a line's end is dropped, so a CRLF reads as a LF. A `\` at a line's end joins the
  next line, its leading white space dropped, and a line of white space alone ends a join. A value
  of a joined line sits at its first line.
- A [legacy selector line](https://docs.rsyslog.com/doc/configuration/sysklogd_format.html) is a
  selector, such as `mail.info;auth.none`, and an action. A
  [property filter](https://docs.rsyslog.com/doc/configuration/filters.html), such as
  `:programname, startswith, "fail2ban"`, takes the operators `contains`, `isequal`, `isempty`,
  `startswith`, `regex` and `ereregex`, each with an optional `!`. A line starting with `&` runs
  its action under the filter before it.
- The [legacy actions](https://docs.rsyslog.com/doc/configuration/actions.html) errata reads are a
  file (`/var/log/x`, `-/var/log/x`, `?dynafile` and `:omfile:`), a pipe (`|/path`), a forward
  (`@host`, `@@host:port`, `@[ipv6]:port` and an option block `(o,z9)`), users
  (`:omusrmsg:root,admin` and `:omusrmsg:*`), and `~`, each then an optional `;template`.
- [RainerScript](https://docs.rsyslog.com/doc/rainerscript/index.html) objects:
  [`module()`, `input()`, `action()`, `template()` and `ruleset()`](https://docs.rsyslog.com/doc/rainerscript/configuration_objects.html),
  their parameters as `name="value"` or `name=["a", "b"]`, their names in any case;
  [`if ... then ... else`, `foreach`, `stop`, `call`, `set` and `unset`](https://docs.rsyslog.com/doc/rainerscript/control_structures.html);
  [expressions](https://docs.rsyslog.com/doc/rainerscript/expressions.html) with their
  precedence, [functions](https://docs.rsyslog.com/doc/rainerscript/functions/index.html) by
  their names as written and the counts of arguments each takes, and
  [properties and variables](https://docs.rsyslog.com/doc/rainerscript/variable_property_types.html).
- [Strings](https://docs.rsyslog.com/doc/rainerscript/constant_strings.html) in single and
  double quotes read the escapes rsyslogd reads: `\n`, `\t`, `\\`, `\'`, `\"`, `\$`, `\xHH`, three
  octal digits and the like. A `$` in a double-quoted string of an expression is written `\$`,
  and rsyslogd reports one that is not.
- `$` directives, as [Directives](#directives) says.

#### Directives

A `$` directive's name must be one that rsyslogd's core or a module loaded before it registers.
`$ModLoad` loads a module, a trailing `.so` dropped as rsyslogd's loader drops it; `$template`
defines a template; `$RuleSet` starts a ruleset. `$ResetConfigVariables` is refused: it drops
every template defined before it, the built-in ones too, and rsyslogd's global settings, so that
all three versions refuse each action after it that names no template defined after it. Any other directive's argument is read as the
handler its module registers it with reads it (cfsysline.c): `on` or `off` in lower case, a number
of at most 2^31 with an optional size suffix, a mode of `0` and three octal digits, a user or
group name right after one space, a word, or a character. errata refuses an argument that handler
refuses, text after the argument other than a comment, a queue type rsyslogd does not know, a
`$DynaFileCacheSize` below 1, and an empty argument of a directive whose value it keeps. A
directive with a handler of its own, such as `$outchannel` or `$AllowedSender`, is read for its
name alone. A user or group name is the host's to resolve.

These directives set a parameter of the legacy actions after them, which errata adds to each, at
the directive's line, unless the action's line writes it; no `action()` takes them:

- for every legacy action: `$ActionName` (`name`), `$ActionWriteAllMarkMessages`,
  `$ActionExecOnlyEveryNthTime` and `$ActionExecOnlyEveryNthTimeTimeout`, which hold for the next
  legacy action alone; `$ActionResumeRetryCount` and the `$ActionQueue...` settings (`queue.size`,
  `queue.type` and the rest), which hold for the next action, legacy or `action()`, other than
  `~`; `$ActionExecOnlyOnceEveryInterval`, `$ActionExecOnlyWhenPreviousIsSuspended`,
  `$RepeatedMsgContainsOriginalMsg` and `$ActionResumeInterval`, which hold to the end;
- for each legacy file action: `$FileCreateMode`,
  `$DirCreateMode`, `$FileOwner`, `$FileOwnerNum`, `$FileGroup`, `$FileGroupNum`, `$DirOwner`,
  `$DirOwnerNum`, `$DirGroup`, `$DirGroupNum` (a name and its number set one value, the later
  wins), `$CreateDirs`, `$FailOnChownFailure`, `$DynaFileCacheSize`, `$OMFileZipLevel`,
  `$OMFileFlushInterval`, `$OMFileASyncWriting`, `$OMFileFlushOnTXEnd`, `$OMFileIOBufferSize`, and
  `$ActionFileEnableSync` (`sync`) for a file not written with `-`;
- for each legacy forward: `$ActionSendStreamDriver`,
  `$ActionSendStreamDriverAuthMode`, the `$ActionSendTCPKeepalive...` settings, and
  `$ActionSendUDPRebindInterval` for udp; for tcp alone `$ActionSendStreamDriverMode`,
  `$ActionSendResendLastMsgOnReconnect` and `$ActionSendTCPRebindInterval`; and the
  `$ActionSendStreamDriverPermittedPeer` lines before it, joined by commas, for the next tcp
  forward alone.

A number is given in decimal, as rsyslogd reads it: `$ActionQueueSize 1,000k` gives `1024000`.
`$ActionFileDefaultTemplate` and `$ActionForwardDefaultTemplate` name the template of the file and
forward actions after them that name none, legacy or `action()`, and errata refuses one the config
has not defined before the action, as rsyslogd disables the action. `$DefaultNetstreamDriver` sets the default stream driver
above. No other directive sets a value errata returns.

#### Conditions

Each action's value carries its condition as written, never evaluated: the selector, the
property filter, or `if` and its expression; `else of if ...` for an `else` branch; `foreach`
and its iterator; `ruleset "name"` for an action outside the default ruleset; the run settings
below; `unless ...` and
the filters of a `stop` or `~` before it that it is not inside; and `after call name` after a
call of a ruleset that may stop the message. They are joined by `; `. An action that a `stop`
before it, under no filter of its own, always comes after is not returned: rsyslogd never runs
it. A `stop` in the other branch of an `if` the action is in adds nothing.

An action's run settings, written as `action()` parameters or set by the `$` directives above for
a legacy action, are conditions too, so an action that runs only some of the time never reads as
running always: `when the previous action is suspended` for
`action.execOnlyWhenPreviousIsSuspended="on"`, such as each later action of a
[failover chain](https://docs.rsyslog.com/doc/configuration/actions.html#failover);
`once in every 10 times` for `action.execOnlyEveryNthTime="10"`, with `, the count started anew
after 60 seconds` for `action.execOnlyEveryNthTimeTimeout="60"`; and `at most once every 30
seconds` for `action.execOnlyOnceEveryInterval="30"`. A run setting from a backtick is refused,
since the host decides when the action runs.

#### Includes

`file:` names the config rsyslogd reads, such as `etc/rsyslog.conf`, and errata follows its
includes inside the repository. `files:` names a set of files, as
[A set of files](#a-set-of-files) says: the file of the set named `rsyslog.conf` is read as
`file:` is, the others only where its includes reach them; a set without one is read in the
order one include of a glob reads it.

[`$IncludeConfig`](https://docs.rsyslog.com/doc/configuration/global/options/rsconf1_includeconfig.html)
and [`include(file=...)`](https://docs.rsyslog.com/doc/rainerscript/include.html) read the files
in place, as cnfDoInclude does: a directory's files, a glob's matches sorted by their bytes, the
files of a matched directory in turn. A path under `/etc` is read below the directory that
stands for `/etc`: the one above an `rsyslog.d` the config is in, or the config's own directory.
A `*` or `?` matches no name starting with `.`, as glob(3) does. These are refused:

- a relative path, which rsyslogd reads from its working directory, a path outside `/etc`, one
  that climbs through `..`, and a glob with a bracket or a backslash;
- a literal path the repository does not hold, which the host may hold, `mode="optional"` too,
  since what the host's file loads is unknown; a glob that matches nothing reads nothing, as
  rsyslogd reads it;
- a file that includes itself, a template file, and `include(text=...)`.

#### What rsyslogd refuses

errata refuses each of these, naming the file and the line. Each is an error rsyslogd's `-N1`
reports, or a form rsyslogd reads in ways the text does not say. What rsyslogd checks against the
host, such as a user name, a `$WorkDirectory` that must exist or a directive of a handler of its
own, is the host's to decide:

- a syntax error, after which rsyslogd reads no more; a BSD-style `!prog` or `+host` block;
  `reload_lookup_table`; an object other than an action inside a script;
- a facility or priority name a selector does not know; a property filter of an unknown property
  or operator; an unknown property or variable; a function rsyslogd does not know by the name as
  written or with the wrong count of arguments; a comparison of `$syslogfacility-text` or
  `$syslogseverity-text` with a name, or of `$syslogfacility` or `$syslogseverity` with a
  number, that names no facility or severity, which rsyslogd reports as always false;
- `re_match`, `re_extract` and their `_i` forms, `exec_template`, `lookup`, `dyn_inc` and
  `percentile_observe`, whose arguments rsyslogd checks against what errata does not read: for
  `re_match` and `re_extract` the syntax of the regular expression, which rsyslogd compiles with
  the host's regcomp when it loads the config and errata does not compile, so a refusal names the
  function and its line rather than read a config rsyslogd may refuse; `prifilt` reads, its
  selector checked as a legacy line's, and an argument other than one constant string is refused;
- a `$` directive's argument its handler refuses, as [Directives](#directives) says;
- a parameter its module does not take, given twice, missing when required, or of a value its
  type does not take (`on` or `off`, a number in decimal or in octal after a `0`, never `0x`, a
  size such as `10k`, a mode such as `0640`, a queue type), and the module's own checks: omfwd's
  `protocol`, `tcp_framing`, `ziplevel` and the rest, omfile's `file` or `dynafile`, imudp's
  `threads`, imtcp's `maxframesize`;
- an action whose `queue.discardmark` is above its `queue.size`, both kept as a C int: a mark not
  set is 980, as 8.2312 has it, so a `queue.size` below 980 alone is refused; a legacy action's
  `$ActionQueueSize 2147483648` wraps below zero, and an `action()`'s size past 2147483647 is cut
  to it;
- a module rsyslog does not ship, a module loaded twice, an input or an action whose module no
  `module()` or `$ModLoad` before it loads, a directive no loaded module registers;
- a template an action names that the config does not define before it, and a `template()` of a
  type rsyslogd does not read, without the parameter its type needs, or with a property rsyslogd
  does not know; errata judges no more of a template than its type, its parameters and its
  property names;
- a call of a ruleset or an input's `ruleset` that the config never defines, and a ruleset
  defined twice;
- a config that loads no action, which rsyslogd refuses to start on;
- users written without `:omusrmsg:`, which rsyslogd loads with a warning that fails its check;
- `\v`, an octal escape of fewer than three digits and `\000`, which rsyslogd reads as no escape
  says; a NUL byte, a CR before no LF, and a line longer than 10239 bytes, which rsyslogd reads
  in pieces.

`config.enabled` other than exactly `on` loads no object; an action's parameters are still
checked, as rsyslogd checks them.

#### What the host decides

- A value in backticks is what rsyslogd runs when it loads the config: `` `echo $VAR` `` reads
  the environment and `` `cat file` `` a host file, and no other command runs. errata returns its
  text, such as `echo $COLLECTOR`, marked not literal, as
  [Values a file only computes](#values-a-file-only-computes) says. A `config.enabled`, a module
  or input name, an include path or a template name in backticks is refused.
- errata reads the modules above and passes over the actions and inputs of any other; a legacy
  form of a module the config loads, such as omshell's `^`, an outchannel's `$` and another
  `:module:` form, is refused.
- `UID` and `GID` parameters name users and groups the host resolves.
- The packages under `/usr/lib/rsyslog` and a host's own includes are not in the repository
  unless it holds them.
- errata reads a config as rsyslogd 8.2504 loads it, and refuses what any of 8.2312.0 (Ubuntu
  24.04), 8.2504.0 (Debian trixie) and 8.2604.0 (Rocky Linux 9) refuses, so no config one of them
  refuses reads as values. 8.2312 takes omfwd's `target` and `port` as words, and refuses an
  array of either, either holding white space, and a `` `cat file` `` in either for the newline
  that ends the file; errata refuses those too, though 8.2504 reads an array of targets. 8.2312
  loads an omfwd action with no `target`, which errata refuses as the later versions do.
- Of 1500 generated configs, every one rsyslogd 8.2504.0's `-N1` refuses errata refuses too
  (`internal/extract/rsyslog/testdata/rsyslogd-verdicts.txt`), and 198 configs of includes,
  directives and conditions were run through all three versions.

### `k8s`

`k8s` reads a path in the Kubernetes objects of manifest files, each object selected by the fields
it writes, and in a workload object one container, one of its ports or one volume by name. It
reads the files as they are written; the objects Helm and Kustomize render are read with
[`rendered`](#rendered). It never runs kubectl or reaches a cluster.

```yaml
extract:
  image:    {k8s: {files: [deploy/**/*.yaml], object: {kind: Deployment, namespace: api, name: api}, container: api, path: image}}
  port:     {k8s: {file: deploy/api.yaml, object: {kind: Deployment, name: api}, container: api, port: http, path: containerPort}}
  mount:    {k8s: {file: deploy/api.yaml, object: {kind: Deployment, name: api}, container: api, volume: data, path: mountPath}}
  claim:    {k8s: {file: deploy/api.yaml, object: {kind: StatefulSet, name: db}, volume: data, path: persistentVolumeClaim.claimName}}
  replicas: {k8s: {files: [deploy/*.json], object: {apiVersion: apps/v1, kind: Deployment}, path: spec.replicas}}
  hosts:    {k8s: {file: deploy/cert.yaml, object: {kind: Certificate, name: web}, path: "spec.dnsNames[*]"}}
```

`object` selects objects by `kind`, which it must name, and by `apiVersion`, `namespace` and `name`
(`metadata.name`), each when it is set, each compared with the text the object writes. `apiVersion`
is compared whole, so `apps/v1` does not select `extensions/v1beta1`. `namespace` matches the
object's `metadata.namespace`, or `default` for an object that writes none or a null one, which is
where `kubectl apply` puts it with no `-n` and no namespace in the context. Left out, `namespace`
matches every namespace. Every object a selector matches returns values: two Deployments named
`api` in two namespaces both do when `namespace` is left out, so an `agree` rule compares both, and
a rule meant for one names its namespace. A cluster scoped object, such as a `ClusterRole` or a
`Namespace`, writes no namespace, so `namespace: default` selects it too: which kinds have no
namespace is the API server's to say, and errata reads no cluster.

The objects are the documents of a YAML file, the one object of a `.json` file, and the items of
a `List`, a kind whose name ends in `List` and that holds `items`, such as `v1` `List` or
`DeploymentList`. A template file is read as the file it renders, so `deploy.json.j2` is JSON.
`files:` reads every file a list or a glob names, as [A set of files](#a-set-of-files) says, and a
file with no object the selector matches adds no value. With `file:`, such a file makes the rule
unknown, as does a file that does not parse.

Without `container` or `volume`, `path` is read from the object, in the path grammar of
[Paths](#paths), so a custom resource is read as any other object. `as: map`, and `as: record` with
`fields` and `object_fields`, hand over each node the selectors and `path` choose whole, and `path`
may then be left out for the node itself ([Kubernetes objects whole](#kubernetes-objects-whole)). `container` names a container
of the object's pod spec, among its `containers`, `initContainers` and `ephemeralContainers`, and
`path` is read from it. The pod spec is `spec` of a `Pod`, `template.spec` of a `PodTemplate`,
`spec.jobTemplate.spec.template.spec` of a `CronJob`, and `spec.template.spec` of every other
kind: `Deployment`, `StatefulSet`, `DaemonSet`, `ReplicaSet`, `Job`, `ReplicationController` and
any custom resource built the same way, such as an Argo `Rollout`. A `Pod`, `PodTemplate` or
`CronJob` of another API group is a custom resource. `port` names one of the container's
`ports`, and `volume` one of the pod's `volumes`, or with `container` one of the container's
`volumeMounts`. A container, port or volume the object does not hold makes the rule unknown, and
the message names those it holds.

A value is the text the file writes: `image` is kept as written, tag and digest included. The
kubelet expands `$(NAME)` and reads `$$` as `$` in a container's `command`, `args`, an `env`
entry's `value` and a volume mount's `subPathExpr`, so such a value is not literal, also when
`path` reaches it from a `List`, as [Values a file only computes](#values-a-file-only-computes)
says. An alias of such a value outside a container stays literal, except where the alias shares
the whole pod spec, or a mapping above it such as `template`: there it is marked too. `$(` with no
`)` after it, and `$()`, the kubelet keeps as written. In a template file, a value with the
engine's marks, or inside one of its blocks, is not literal. A `{{ }}` in a file that is no template, such as an alert rule in a
ConfigMap, is plain text.

A `${name}` is not literal in a repository where Flux substitutes it: where a YAML file git tracks
holds a Flux `Kustomization` (`kustomize.toolkit.fluxcd.io`) whose `spec.postBuild` sets a variable
in `substitute` or `substituteFrom`, or has `substituteStrategy: Always`. Flux replaces `${name}`,
`${name:=default}` and the other forms in what its build writes, and writes `$${name}` as `${name}`,
so each is marked, in any file of the repository, since a build reaches files outside its
`spec.path`. An object marked `kustomize.toolkit.fluxcd.io/substitute: disabled`, as a label or an
annotation, keeps its values literal, as Flux leaves it alone. A Kustomization file that does not
parse, or whose `kind`, `apiVersion` or `postBuild` is under a tag errata does not know, counts as
one that substitutes. So does a YAML file git tracks that errata cannot read, such as one over the
size a read allows or one deleted from the working tree, and a rule that reads another file still
reads it; and so does a root that is no git repository, or whose index lists more than 100 000 YAML
files, since no file there can be ruled out. A git repository with no such Kustomization keeps every
`${name}` literal, and so does one whose Kustomizations live in another repository that points its
source at this one, unless the config sets [`flux.substitutes`](#flux)
([ADR 0035](adr/0035-flux-reports-the-facts-of-the-reconciler-model-through-its-kustomization.md)).
[`kustomize`](#kustomize) and [`rendered`](#rendered) mark the same values.

A value under a tag errata does not know is not literal, as in [`yaml`](#yaml). An object whose
`kind`, or the `apiVersion`, `name` or `namespace` the selector names, is under such a tag, or is
missing from a mapping under one, may be the object the selector names once the tool that fills
the tag in has run, whatever text the tag holds: `kind: !Ref Job` is chosen by `kind: Pod`, rather
than passed over. Since errata may then be reading another object than that tool, every value the
rule reads is not literal, and so is every value read from a container, a port or a volume chosen
by a name under such a tag. A document, a `List`'s `items` or one of its items under such a tag
that is no mapping, such as `--- !Include pods.yaml`, may load as an object the selector chooses,
so it makes the rule unknown, in a file of a set too, rather than be passed over; so do a `List`'s
tagged `items` that hold no item.

Such a `kind` or `apiVersion` also leaves the object's shape in doubt, since they decide whether it
is a `List` and where its pod spec is. An object that holds `items` under a `kind: !Ref K` may load
as a `List` whose items apply after the objects beside it, so it makes the rule unknown, whatever
text the tag holds. So does an object whose kind or apiVersion is computed when the rule names a
container or a volume and the object holds containers or volumes at the place of any kind's pod
spec: at `spec`, as a Pod does, or at `spec.template.spec`, as a Deployment does. errata cannot
tell which of them the object's pod reads. A `path` read through such an object finds `$(NAME)`
and `$$` not literal at each of those places, even when the selector does not choose by the
computed field.

A workload's pod spec, or a step to it, under such a tag that is no mapping may load with containers
and volumes errata cannot read. For a Pod or PodTemplate of the core group, a Deployment,
StatefulSet, DaemonSet or ReplicaSet of `apps`, or a Job or CronJob of `batch`, the API server
requires each step to the pod spec, so that is any step, such as `spec: !Ref s` or
`template: !Include t.yaml`, and also a mapping under such a tag that lacks the next step, such as
`spec: !Foo {replicas: 1}`, whose program must write it. Any other kind, such as a Service, a
ReplicationController or a custom resource, may have no pod spec, so its own `spec` under such a tag
is read as it is written, and errata finds no pod spec there, and only `spec.template` on counts, as
in a Rollout's `template: !Ref t`. A list of containers or volumes under such a tag that is no
sequence or holds no item counts too, and so does an item of one that is no mapping, such as
`- !Include sidecar.yaml`. Each makes the rule unknown when the list it hides is one the rule reads:
the containers when it names a container, the volumes when it names a volume alone. It does the same
for the [`image`](#image) kind and for `pinned`, which read the containers, rather than read the
workload as one with no container.

The [`image`](#image) kind reads a manifest too: the `image` of every container of every workload,
each naming the object and the container.

### `rendered`

`rendered` hands a Helm chart or a kustomization to a provider plugin's render operation and reads
a path in the objects it returns, by the selectors of [`k8s`](#k8s): `object`, `container`, `port`,
`volume` and `path` mean what they mean there. The plugin renders from the bytes errata reads and
sends it, with no cluster and no network; the [`kubernetes` plugin](#the-kubernetes-plugin) is
the one errata ships. A plugin that reads Kubernetes objects, such as `istio`, can read a render
whole, every object together ([A plugin that reads a render](#a-plugin-that-reads-a-render)).

```yaml
extract:
  replicas:
    rendered:
      provider: kubernetes
      dir: deploy/chart
      files: [deploy/chart/**, deploy/values-prod.yaml]
      settings: {release: api, namespace: prod, values: [deploy/chart/values.yaml, deploy/values-prod.yaml]}
      object: {kind: Deployment, name: api}
      path: spec.replicas
```

| Key | Type | What it does |
|---|---|---|
| `provider` | string, required | the plugin that renders, pinned in `errata.lock` |
| `dir` | string, required | the chart's or the kustomization's directory, a path with none of `*`, `?`, `[` or `\` in it |
| `files`, `max_bytes` | list, required; number | every file the render may read, as globs or names, every file git tracks under `dir` among them (`file` is refused, since a render reads many files), and the most bytes they hold together |
| `settings` | mapping | the plugin's settings, each a string or a list of strings, sent in the order of their keys |
| `object`, `container`, `port`, `volume`, `path` | | as for [`k8s`](#k8s) |
| `as`, `fields`, `object_fields` | string; mapping; mapping | `as: map`, or `as: record` with `fields` and `object_fields`, as for [`k8s`](#k8s) ([Kubernetes objects whole](#kubernetes-objects-whole)) |

A render reads only the files `files` names, and `files` must name every file git tracks under
`dir`: Helm renders a chart from its whole directory, so a file left out, such as the
`.helmignore`, `values.yaml` or a file a template globs, would change what it renders. Files that
leave one out are refused before the render, and the error names the first, so the rule is
unknown; `[<dir>/**]` names them all. A submodule in `dir`, at it or holding it, is refused
the same way, even when `files` matches nothing: git tracks none of its files, so `files` cannot
name them, while a clone with its submodules renders them. A file that `files` names and git does
not track is refused, under `dir` or out of it, such as a values file or a kustomization's base
beside `dir`, since a clone may not hold it; commit it. So is a committed symlink that leads to a
file or a link git does not track, and a file on the disk below a directory a sparse index lists as
one entry, where git's index cannot say whether git tracks it. A symlink to a directory, such as
`templates -> ../tpl`, is refused even when git tracks both: the read takes it as a directory
(`is a directory`), while a render on a clone follows it. A file it would need and was not sent,
such as a chart dependency that is not vendored or a kustomization's remote base, is not fetched:
the render fails and the rule is unknown. A file a chart's templates read through `.Files` is the
exception: Helm renders it as empty, and the plugin marks the template's objects not literal. Each
value is at the file its object came from, line 0, since a rendered line is no line of that file.
That file is where the object came from, not always the file that set the value: a value a values
file sets sits at the template that writes it, and an image tag an overlay sets sits at the base's
resource file. A value is not literal for the reasons a `k8s` value is not, and also when the plugin
marks its object as one it cannot vouch for, as the [`kubernetes` plugin](#the-kubernetes-plugin)
does for an object a random value, the clock or a cluster's version wrote into. Where the plugin
marks only the paths a varying source writes, a value there is not literal and the rest of the
object's values are literal, so `skip_not_literal` leaves out only the values at those paths. A
path, `fields` or `object_fields` that holds a filter (`[?...]`) selects by a value, so under one
every value of an object with marked paths is not literal. Globs that match no
file render nothing and return no value, so `allow_empty` decides. A render that fails, a plugin
that does not provide render, and a plugin that is not installed make the rule unknown, and the last
names the `errata plugin install` command that installs it.

### `live`

`live` asks a provider plugin's read operation for the state of the running system. It has two
forms, chosen by `provider`. For `kubernetes`, `object` selects objects of the cluster, and `live`
reads a path in them by the selectors of [`k8s`](#k8s). For any other provider, `object` is the
provider's own mapping of what to read, and `read` names the reader of the files the provider
replies with ([A provider's own object](#a-providers-own-object)). Only a rule of
[scope](#scopes) `live` whose `provider` names the entry's provider holds a `live` entry, and a rule
of scope `live` holds at least one. A rule may read [two providers](#two-providers-in-one-rule). Its other entries read the repository as usual, so a rule can compare the
cluster with the chart that should describe it
([ADR 0025](adr/0025-the-kubernetes-plugin-reads-a-cluster-through-a-package-render-cannot-link.md)). A
[witness](#a-witness-of-a-live-rule) shows that such a rule can fail, on replies its fixture
records.

```yaml
- id: replicas-match
  reason: production runs as many replicas as the chart sets
  scope: live
  provider: kubernetes
  extract:
    running: {live: {provider: kubernetes, object: {apiVersion: apps/v1, kind: Deployment, namespace: prod, name: api}, path: spec.replicas}}
    chart: {rendered: {provider: kubernetes, dir: deploy/web, files: ["deploy/web/**"], object: {kind: Deployment, name: api}, path: spec.replicas}}
  agree: [running, chart]
```

| Key | Type | What it does |
|---|---|---|
| `provider` | string, required | the plugin that reads the running system, pinned in `errata.lock`; one the rule's `provider` names |
| `object` | mapping, required | for `kubernetes`, `kind`, required, and `apiVersion`, `namespace` and `name`, each optional, as for [`k8s`](#k8s); the plugin reads only the objects they select. For another provider, its own keys |
| `container`, `port`, `volume`, `path` | | for `kubernetes` alone, as for [`k8s`](#k8s) |
| `as`, `fields`, `object_fields` | string; mapping; mapping | for `kubernetes` alone: `as: map`, or `as: record` with `fields` and `object_fields`, as for [`k8s`](#k8s) ([Kubernetes objects whole](#kubernetes-objects-whole)); not with `pinned` or `orphans` |
| `read` | mapping | for a provider other than `kubernetes` alone, and required there: one reader and its keys, such as `{ini: {key: options}}` |
| `max_bytes` | number | the most bytes the read returns, 32 MiB when left out |
| `pinned` | mapping | for `kubernetes` alone: `file` or `files`, and `max_bytes`, as for [`k8s`](#k8s): the manifests that pin the images of the pods `object` selects, in place of `path`; with `render`, the chart or kustomization whose render pins them (see [A pod whose spec names another digest than git pins](#a-pod-whose-spec-names-another-digest-than-git-pins)) |
| `hosts` | list or mapping | for a provider other than `kubernetes` alone: the hosts the entry reads `object` on, once each, as a list such as `[nas1, nas2]`, or `{from: <extractor>}`, an extractor of the rule whose values are the hosts (see [On each host of a list](#on-each-host-of-a-list)) |
| `orphans` | mapping | for `kubernetes` alone: `application`, an Argo CD Application as `<namespace>/<name>`: the entry returns each object the Application tracks that the checked commit no longer holds, in place of `object` and `path` (see [Orphans: live objects git no longer holds](#orphans-live-objects-git-no-longer-holds)) |

Each value is at the path of the object in the plugin's reply, such as
`apps/v1/Deployment/prod/api.json`, line 0, and no report places it in a file of the repository:
SARIF puts the result at the check. A value is literal when the server holds the text itself, as
`spec.replicas` is. A `$(NAME)` the kubelet expands in a container's command, args and env values
is not literal, as in a `k8s` value, since the server holds the reference. No template marks
apply, since no template made the object.

When the plugin cannot reach the system at all, the rule is skipped with the plugin's gap, as a
check whose provider is not installed is: no kubeconfig and no service account, a refused connection
or a name that does not resolve, and a server that refuses the credentials or the read. A selector
that matches no object makes the rule unknown, whatever `allow_empty` says: the check names an
object the system should hold, and the claim was not tested. Any other failure of the read, such as
a kind the cluster does not serve or a read past `max_bytes`, makes the rule unknown with the
plugin's message. While some group's discovery fails, as an aggregated API's does when its server is
down (metrics-server during a node restart, say), an `object` with a `kind` and no `apiVersion` is
refused, naming the failed groups, since one of them could serve that kind: the rule is unknown
until the group answers, and an `apiVersion` keeps it readable meanwhile.

#### A provider's own object

A provider other than `kubernetes` reads something that is not a Kubernetes object, such as a
file on a host. Its entry writes `object` in the provider's own keys, which errata sends to the
plugin's read unchanged, in the order written, as the read's `spec`
([ADR 0023](adr/0023-a-provider-is-a-plugin-that-speaks-protocol-2.md)). The plugin replies with
files, and the reader `read` names reads each of them with its own keys, as
`embedded` reads a document a string holds ([Documents in strings](#documents-in-strings)).
Each value of `object` reaches the plugin as YAML reads it, so `22` is a number and `true` a bool,
and a key or an unquoted value that YAML 1.1 reads as other than its text does not load, as a
string's does not ([The config file](#the-config-file)): `no` would reach the plugin as `false`,
`0644` as `420` and `1_000` as `1000`, so write them quoted.

```yaml
- id: arc-size-matches
  reason: the ARC limit on the NAS is the one the role sets
  scope: live
  provider: baremetal
  extract:
    running: {live: {provider: baremetal, object: {host: nas1, file: /etc/modprobe.d/zfs.conf}, read: {regex: {pattern: 'options zfs zfs_arc_max=(\d+)'}}}}
    role: {yaml: {file: roles/nas/defaults/main.yml, path: zfs_arc_max}}
  agree: [running, role]
```

`read` takes one reader that reads one file from its bytes, such as `ini`, `text`, `regex`, `yaml`,
`json` or `toml`, or `exists` with no key (below). A reader that follows other files, such as `etc`
with its includes, or reads no bytes, such as `size`, does not load, and neither does a reader that
writes `file`, `files` or `max_bytes`: each file of the reply is read under the path the plugin gave
it, within the entry's `max_bytes`. A reader that chooses by the file's name, as `ini` chooses its
dialect, chooses by the reply's path, as it would by a repository file's; write `dialect` to choose
it yourself. Each value is at the reply's path, such as `etc/modprobe.d/zfs.conf`, and at the line
the reader gives, and no report places it in a file of the repository. Literal marks and the values'
shape are the reader's.

A gap skips the rule, as for `kubernetes`. A reply of no file says that nothing is at what `object`
names. `read: {exists: {}}` reads that as `false`, and a reply of files as `true` at each file's
path, so a rule can say that a file stays off a host
([ADR 0006](adr/0006-a-missing-file-is-a-value-for-exists.md)). It says so as `exists` says it of a
file of the repository only when the plugin asks after the file without reading it, as the
[`baremetal`](#the-baremetal-plugin) plugin's `stat` does: a plugin that reads the file replies a
gap for a file its user may not read, and a file past `max_bytes` is unknown. The `false` is at the
provider's name and the object, such as `baremetal {"host":"nas1","stat":"/etc/x.conf"}`, since no
reply path names a file that is not there. Any other reader makes the rule unknown on a reply of no
file, whatever `allow_empty` says: it was asked for a value inside a file that is not there. `container`, `port`,
`volume`, `path` and `pinned` select in a Kubernetes object, so they do not load for another
provider, and `read` does not load for `kubernetes`; both refusals name the form to write.

When the config loads, errata asks a provider plugin of protocol 4 whether it reads each entry's
`object` under the reader `read` names ([the spec
request](plugin-protocol.md#the-spec-request)). An object the plugin refuses does not load, and the
message names the plugin, the object, the reader and the plugin's reason. A plugin that does not
answer as the protocol asks leaves the rule unknown, and errata reads nothing through it for that
entry. An entry whose provider speaks protocol 2 or 3 does not load, since such a plugin cannot be
asked; install a release of it that speaks 4.

#### A pod whose spec names another digest than git pins

With `pinned`, a `live` entry reads the pods `object` selects and the manifests `pinned` names,
and returns each container whose spec names another digest than the one its manifest pins, as
the cluster and git write the two references
([ADR 0028](adr/0028-a-running-image-is-compared-by-the-digest-the-pod-was-started-from.md)).
`object` names `kind: Pod`, and `path`, `container`, `port` and `volume` are refused.

```yaml
- id: runs-the-pin
  reason: every pod in prod runs the digest git pins for it
  scope: live
  provider: kubernetes
  extract:
    running: {live: {provider: kubernetes, object: {kind: Pod, namespace: prod}, pinned: {files: ["deploy/**/*.yaml"]}}}
  allow_empty: [running]
  assert: size(running) == 0
```

```text
FALSE runs-the-pin (live)
  why:  every pod in prod runs the digest git pins for it
  said: assert: the expression is false
          expression: size(running) == 0
          running[0] = "nginx:1.27@sha256:aa…" at deploy/api.yaml:9 from pod "prod/api-7d-x" container "api", whose spec names sha256:bb… where git pins sha256:aa…, as the runtime confirms; sha256:bb… may be another image, or one platform's manifest of the index sha256:aa…
```

Each value is the pin as its manifest writes it, at its file and line, and names the pod, the
container and both digests. A pod's pin is in the nearest object above it the manifests hold: the
pod, its controller, or the controller of its ReplicaSet or Job, so a Deployment pins the pods of
its ReplicaSets and a CronJob those of its Jobs. errata reads the ReplicaSets and Jobs in the pods'
namespace when it needs them. An object matches by API group, kind, namespace and name.

A manifest object that writes no namespace, or a null one such as `namespace: ~`, pins no pod. Its
namespace is decided outside the file, by kubectl's context, a kustomization's `namespace:` or an
Argo destination, so errata cannot tell which pods it is above. A pod whose owner chain reaches an
object of that group, kind and name makes the rule unknown, in every namespace and in `default`
too, naming the manifest and the pod. To make such a pin count, write the namespace in the
manifest. A template file that computes the namespace or the name of an object with a pin, such as
`namespace: "{{ ns }}"` or a `name:` inside an `{% if %}` block, is refused, naming the file and
the line: the rendered names are not the file's, so errata cannot tell which pods the object is
above. In any file, a plain `.yaml` of a Helm chart included, an object with a pin is refused when
its namespace is no DNS-1123 label or its name no DNS-1123 subdomain, as
`"{{ .Release.Namespace }}"` and `"~"` are not, since no pod's owner carries such a name, and when
it writes no name, as an object written with `generateName` does, since the API server picks the
name. It is refused too when its namespace or its name is a number or a boolean, such as
`name: 123`, which the API server refuses (`!!str 123` is a string), when either sits under a tag
errata does not know, such as `name: !Ref api`, when a document is such a tag, such as
`--- !Include pods.yaml`, and when a workload's pod spec is, as [`k8s`](#k8s) reads one.

`pinned` reads the manifests as the files write them, not as kustomize or Helm render them. A
kustomize base reads with its own images, so a digest the kustomization's `images:` sets is not
seen, and a `namePrefix` or `namespace:` changes names the pods' owners carry. Point `pinned` at
files that hold the objects as they are applied, or name a render. Init containers match the
manifest's init containers. A container no manifest pins, such as an injected sidecar, is passed
over, as are an ephemeral container, a container that has not started, and a pod that succeeded or
failed.

A chart pins its images in its values files, which no manifest holds. `render` takes the
`provider`, `dir` and `settings` of a [`rendered`](#rendered) entry, and `pinned`'s `files` and
`max_bytes` are then the render's: errata renders the chart or the kustomization through the
provider and reads the pins from the objects the render returns, as it reads them from manifests.

```yaml
running: {live: {provider: kubernetes, object: {kind: Pod, namespace: prod}, pinned: {files: ["deploy/chart/**", deploy/values-prod.yaml], render: {provider: kubernetes, dir: deploy/chart, settings: {release: api, namespace: prod, values: [deploy/chart/values.yaml, deploy/values-prod.yaml]}}}}}
```

The files are checked as a `rendered` entry's are, and a render that fails, a provider that does not
render and one that is not installed make the rule unknown. Each pin is at the template or the
resource file its object came from, with no line, as a `rendered` value is, and is not literal
where the provider marks its object as one it cannot vouch for. A rendered object that writes no
namespace is in the namespace the `kubernetes` plugin's `namespace` setting names, where Helm
installs it; with no such setting, or through another provider, it pins no pod, as a manifest's
object with no namespace does. A kustomization takes no setting, so it gives its objects a
namespace with its own `namespace:` field. Settings must render what the reconciler applies: a
release name or a values file left out renders other names or other pins, and a pod no rendered
object is above is passed over. When the render pins none of the pods read, the message names the
release and namespace settings, since Helm names a release `release` when `release` is not set.

A pin with a tag and no digest, such as `nginx:1.27`, is a value too, unpinned, and is not
compared. A pin a template file computes, and one that is no image reference errata reads, such as
`${REGISTRY}/api`, is a value not literal, which `skip_not_literal` leaves out. So is a pin under a
tag errata does not know, and one whose object's kind or apiVersion, or whose container's name,
sits under such a tag, since the pin may then be another container's.

The digest a pod runs is the one it was started from. A container's image ID may name another
digest of the same image, such as one platform's manifest of the index git pins, so errata
compares as follows, with G the pinned digest:

- the image ID names G: the pod runs the pin;
- the pod's spec names a digest for the container and the image ID or the status's image names it
  too: that digest is compared with G, and another is a value. errata compares the references as
  the cluster and git write them, so a spec that names one platform's manifest P where git pins
  the index G is reported too, and the value says that P may be a platform manifest of G;
- otherwise the rule is unknown, naming the pod, the container, both digests and the pin: the spec
  names a tag, or a digest the runtime does not confirm, and errata cannot tell without the
  registry whether the image it runs is G's. Where the spec names a tag or another digest, naming
  the pinned digest in the pod's image resolves it; where it names G already, the message says the
  runtime does not confirm G.

These make the rule unknown too: a selector of pods none of which any manifest pins, so a glob
over the wrong files is no pass, and a container two manifests pin, naming both.

#### On each host of a list

A fact that holds on every host of a fleet, such as an enabled unit or a sysctl, is one entry with
`hosts`, not one entry for each host. `hosts` lists the hosts, or names with `from` another
extractor of the rule whose values are the hosts, such as an inventory's list, so a host added
there is read without any change to the rule. errata writes each host as the object's `host` key
and reads the object once on each, so `object` writes no `host` of its own. Each value carries the
host it was read on, and a report names it beside the reply's path, such as
`"failed" at systemctl/bouncer.service/show:1 on host "node2"`. In `assert`, `by_host(x)` groups the
entry's values by host, as `by_file(x)` groups them by file:

```yaml
- id: bouncer-runs-on-every-node
  reason: every node drops banned addresses, so each runs the firewall bouncer
  scope: live
  provider: baremetal
  extract:
    nodes: {yaml: {file: inventory.yaml, path: 'nodes[*]'}}
    bouncer: {live: {provider: baremetal, hosts: {from: nodes}, object: {unit: firewall-bouncer.service, properties: [ActiveState]}, read: {ini: {key: ActiveState}}}}
  assert: by_host(bouncer).all(h, by_host(bouncer)[h] == ['active'])
```

The rule is false when a host breaks the fact, and its message shows that host's values and no
other's. No host is left out in silence so that the rule holds on the rest, and one that gave no
value is left out only when `allow_empty` lists the entry:

| What happens on one host | The rule |
|---|---|
| it gaps, as `ssh` that cannot reach it does, while another host answers | unknown, naming the host and the gap, with the other hosts' values shown |
| its read fails, or it replies no file and `read` is not `exists` | unknown, naming the host and why, with the other hosts' values shown |
| it replies a file in which `read` finds no value, such as an `ini` key the file lacks | unknown, naming the host, unless `allow_empty` lists the entry, as for an entry on that host alone; with it, the rule holds or fails on the hosts that gave a value |
| every host of the list gaps | skipped, naming each host and its gap, as one host's gap skips the rule |

A name that does not resolve is a gap to `baremetal`, so a list whose every host is gone skips
the rule rather than making it unknown.

errata asks the plugin about the object on each listed host when the config loads, so a listed host
the plugin refuses does not load, and the message names the host. Hosts from an extractor are known
only when the rule runs: errata asks the plugin about each of them then, before any read starts,
and a host it refuses makes the rule unknown, naming the host, with no host read. `errata plugin
sudo` records the paths that the objects a config writes read as root, so it records none for a
host from an extractor, and a read that would read as root there fails; to read as root on a host,
list it in the entry's `hosts`. A list of no
host does not load, nor does one that names a host twice. An extractor that finds no host makes
the rule unknown, whatever `allow_empty` says of it, and one that finds a host twice reads it once.
`skip_not_literal` may not list the extractor the hosts come from, since a host it left out would
not be read; a host it finds not literal makes the rule unknown, as any not literal value does. A
value of that extractor is one host, so a shell variable that holds `a b c` is one host `a b c`,
which the plugin refuses.

An entry reads on at most 64 hosts, 8 at a time, each read a request of its own within the
plugin's time limit and within `max_bytes`. The values of all of them together are held to
`max_bytes` too, as any extractor's are: once they pass it, the reads still running stop and the
rule is unknown.

#### Two providers in one rule

Some facts span two systems, and the drift between them is the point of the rule: a host daemon
configured with a cluster Service's address, or a host's kernel package and the `kernelVersion`
its Node reports. A rule of scope `live` lists each provider its `live` entries read under
`provider`, and each entry still names its own
([ADR 0038](adr/0038-a-live-rule-lists-each-provider-its-entries-read.md)):

```yaml
- id: bouncer-reaches-the-lapi
  reason: the bouncer's install script dies when the LAPI Service moved and the host still names the old address
  scope: live
  provider: [baremetal, kubernetes]
  extract:
    configured: {live: {provider: baremetal, object: {host: nas1, file: /etc/crowdsec/bouncer.yaml}, read: {yaml: {path: api_url}}}}
    service: {live: {provider: kubernetes, object: {apiVersion: v1, kind: Service, namespace: crowdsec, name: lapi}, path: spec.clusterIP}}
  assert: configured.all(u, service.exists(ip, u == 'http://' + ip + ':8080/'))
```

The config does not load when an entry's provider is not in the list, when a provider in the list
is read by no entry, or when the list names one plugin twice. Only a rule of scope `live` takes
more than one; an applied rule and a program check name one. A list of one is the same as the name.

The rule needs every provider it lists, since half a comparison is no claim. When one of them is
not installed, or its read reaches no system, the rule is skipped, and the line names the plugin
that is missing or that gave the gap; a provider that is installed is not named:

```text
  skipped bouncer-reaches-the-lapi (live): no installed plugin provides read: errata-ext-kubernetes is not installed; install it with errata plugin install kubernetes
```

When both are missing the gap names each, in the order of the list, and so does the gap of a rule
whose reads of both reach no system. When errata cannot run one of them, as with a build that
differs from its pin, the rule is unknown, whatever the other lacks. errata settles these before
the rule reads anything: a provider that is not installed skips the rule, and no entry reads, so a
problem on the other provider's side shows only once the missing one is installed.

A read that reaches no system while the rule runs stops the later reads of its own provider, of
the repository, and of each entry that needs their values. The other provider's entries still
read. When one of them fails, replies nothing (as a kubernetes entry that selects no object does),
finds no value that `allow_empty` does not list, or returns a not literal value that
`skip_not_literal` does not list, the rule is unknown, and the message names that problem and the
gap. A failed read of the repository, or of the provider that gave the gap, leaves the rule
skipped, as it does in a rule of one provider. A rule is skipped when no read of another provider
had a problem.

The kubernetes side can be pending while a host has no reconciler. The rule is then pending when
its values are false and the unsettled side, set aside, leaves it not false, as for any live rule
([ADR 0032](adr/0032-pending-is-a-verdict-for-drift-the-reconciler-has-not-settled.md)): a host's
file that differs from a Service Argo CD has not yet synced is pending, not false.
`--wait-for-reconciler` reads the rule again until that reconciler settles; the host side has
nothing to wait on. A [witness](#a-witness-of-a-live-rule) records each entry's reply below its own
provider's directory, and `errata plugin record` writes both.

#### Orphans: live objects git no longer holds

An orphan is an object an Argo CD Application tracks in the cluster that the checked commit no
longer holds. A reconciler that prunes deletes it at its next sync; one that does not leaves it
running, and nothing in git says it is there. With `orphans`, a `live` entry returns one value for
each orphan of the Application it names, its kind, namespace and name and why it stays, such as
`Deployment prod/old-api: the Application does not prune`. The rule below is false on such a
Deployment:

```yaml
- id: no-orphans
  reason: the cluster runs nothing of shop's that git no longer holds
  scope: live
  provider: kubernetes
  extract:
    orphans: {live: {provider: kubernetes, orphans: {application: argocd/shop}}}
  allow_empty: [orphans]
  assert: size(orphans) == 0
```

`object`, `path`, `container`, `port`, `volume` and `pinned` are refused beside `orphans`. The
plugin reads the Application, takes the entries of its `status.resources` that Argo CD marks
`requiresPruning`, and gets each of those objects by name; it lists no kind, so it reads only what
the Application tracks. It leaves out an entry marked `hook`: Argo CD marks a live hook
`requiresPruning` too, but a sync never prunes a hook, which Argo CD deletes by its own delete
policy. An object the cluster no longer holds was pruned since Argo CD listed it, and is no value.
Each value is at the object's reply path, as any `live` value is.

Argo CD lists orphans against the revision it last compared, so errata reads the list as the
checked commit's only when that revision is the checked commit. A list errata cannot read as the
checked commit's never passes the rule as no orphans, whatever `allow_empty` says:

| The Application | The rule |
|---|---|
| last compared an ancestor of the checked commit, so it has not compared the checked commit yet | unknown, and `--wait-for-reconciler` reads it again until the Application compares the checked commit |
| reports no revision it compared, a sync status of neither `Synced` nor `OutOfSync` (its comparison failed), or no repository for a source | unknown |
| holds a `spec.source`, `spec.sources` or `spec.destination` other than the one it last compared, `status.sync.comparedTo`, so its list is of a spec it no longer holds | unknown |
| holds a `spec.sourceHydrator`, whose `syncSource` errata does not read | unknown |
| writes `status.resources`, or an entry of it, in another shape | unknown |
| the plugin may not read one of the orphans, or a read of protocol 2 or 3, which names no facts | unknown |
| is not in the cluster, or the cluster serves no Application | unknown |
| the cluster forbids the plugin to read it, as for any `live` read | skipped |
| last compared a commit that is neither the checked commit nor an ancestor of it, or one the checkout lacks | skipped |
| syncs from no repository that is this one | skipped |

When the Application compared the checked commit, its orphans make the rule false or pending:

| The orphan | The rule |
|---|---|
| its Application prunes on its own, reports `OutOfSync`, and applied an ancestor of the checked commit | pending: its next sync prunes it, unless the Application may count its last operation as the checked commit's (below) |
| its Application prunes, left it when it applied the checked commit, reports `OutOfSync` and self heals | pending: Argo CD's self heal syncs the checked commit again, with prune |
| its Application prunes, and left it when it applied the checked commit without self heal | false |
| its Application does not prune, or does not sync on its own | false |
| its Application reports `Synced`, as it does when the orphan's `argocd.argoproj.io/compare-options` holds `IgnoreExtraneous`: Argo CD syncs on its own only an Application that is `OutOfSync` | false |
| every entry of its Application's `status.resources` requires pruning, and `spec.syncPolicy.automated.allowEmpty` is not true: Argo CD's auto-sync refuses a sync that would delete all it tracks | false |
| its annotation `argocd.argoproj.io/sync-options` holds `Prune=false`, or `Prune=confirm`, which waits for someone to confirm the prune | false, named as kept by its annotation |
| its annotation names no `Prune=` option, and the Application's `spec.syncPolicy.syncOptions` hold `Prune=false` or `Prune=confirm` | false, named as kept by the Application's sync option |

As in Argo CD, the first `Prune=` option of the object's annotation decides, so its `Prune=true`
overrides the Application's `Prune=false`.

The other rows of [the reconciler model](#the-reconciler-model) hold for a pruning Application too:
a last operation for the checked commit that failed is false, no applied revision is unknown, and so
is an orphan of an Application that may count its last operation as the checked commit's after it
failed, or succeeded without self heal. As in a read of several objects, one orphan that is false
makes the rule false beside others that wait on a prune.

Flux keeps no list errata can read: with prune on it deletes an orphan at its next apply, and with
prune off it drops the object from its inventory without deleting it, so only a render of the
source, or a read of every kind in the cluster, would find it, and errata does neither.
`orphans: {kustomization: <namespace>/<name>}` and `orphans: {helmrelease: <namespace>/<name>}`
skip the rule with a gap that says so.

### `applied`

`applied` asks a provider plugin's predict operation what the running system would store if the
objects were applied, and reads a path in what it returns, by the selectors of [`k8s`](#k8s).
The predict is a dry run: errata never applies anything. The
[`kubernetes` plugin](#the-kubernetes-plugin) sends a server-side apply with `dryRun=All`, and
only for a kind the API server serves itself, which Kubernetes holds to the dry run.

```yaml
extract:
  replicas:
    applied:
      provider: kubernetes
      files: [deploy/manifests/**]
      predict: {field_manager: argocd-controller}
      object: {kind: Deployment, name: api}
      path: spec.replicas
```

| Key | Type | What it does |
|---|---|---|
| `provider` | string, required | the plugin that predicts, pinned in `errata.lock` |
| `files`, `max_bytes` | list, required; number | the manifests an apply sends, or with `dir` every file the render reads, every file git tracks under `dir` among them, as globs or names (`file` is refused), and the most bytes they hold together |
| `dir` | string | a chart's or a kustomization's directory, rendered first, as [`rendered`](#rendered) renders it, a path with none of `*`, `?`, `[` or `\` in it |
| `settings` | mapping | the render's settings, as for `rendered`; refused without `dir` |
| `predict` | mapping of strings | the predict's own settings, sent in the order of their keys; the [`kubernetes` plugin](#the-kubernetes-plugin) requires `field_manager`, the manager the reconciler applies as |
| `object`, `container`, `port`, `volume`, `path` | | as for [`k8s`](#k8s) |
| `kept` | boolean | `true` returns a record of each field git cannot remove from the objects `object` selects, its path and its managers, in place of `path` (see [Fields git cannot remove](#fields-git-cannot-remove)) |

Without `dir`, the predict gets the files as the repository holds them. With `dir`, errata first
sends the sources to the plugin's render, which runs offline, and then sends the rendered objects
to the predict, each under the template or resource it came from. A predict never renders. Each
value is at the file its object came from, line 0. With `dir`, `files` is held to what a clone
holds, as for [`rendered`](#rendered): files that leave out a file git tracks under `dir`, a file
`files` names that git does not track or that sits below a directory a sparse checkout leaves out,
and a submodule in `dir`, at it or holding it, are refused before the render, so the rule is
unknown; `[<dir>/**]` names every file under `dir`.

With `dir`, errata tells the render the predict's settings and the predict the render's, since both
are the plugin's own and only the plugin knows which of them say where the objects go. The
`kubernetes` plugin renders a chart for the namespace it is applied in
([its predict](#the-kubernetes-plugin)), so a namespace can be named under `settings` or under
`predict`. errata does not guess `default`: an object that no setting places makes the rule
unknown, naming the setting.

Only a rule of [scope](#scopes) `applied` that names the same `provider` holds an `applied` entry,
and a rule of scope `applied` holds at least one. When the plugin cannot reach the running system
at all, as with no cluster configured or no permission to apply even as a dry run, the rule is
skipped with the plugin's gap, and so is a rule whose plugin is not installed or does not provide
predict, as for [`live`](#live). When the running system says it would refuse the apply of an
object the entry's `object` selects, as the Kubernetes API server refuses a change to an immutable
field, the rule is false, an erratum before the push, whose
message names each refused object it selects, one a line, with the system's message as it wrote it
([its predict](#the-kubernetes-plugin) says which refusals those are). A refusal of objects the
entry does not select makes the rule unknown: Flux applies none of a set it cannot apply whole,
Argo CD applies the rest of a sync wave, and errata does not know which applies the entry. A predict
that fails for another reason, such as a timeout, makes the rule unknown.

#### Fields git cannot remove

A server-side apply removes only the fields its own field manager owns. A field that another
manager also owns, such as one a `kubectl patch` set, stays on the object after the repository
drops it, and the reconciler reports no error. With `kept: true`, an `applied` entry returns each
such field: one the predicted object's `metadata.managedFields` gives an owner and the object the
predict was sent does not write. The predict's `field_manager` must be the reconciler's, or every
field the reconciler owns and the repository dropped is reported as kept by it.

Some of these fields are no chart's to write. The controller manager writes a bound
PersistentVolumeClaim's binding by design on every cluster: its `pv.kubernetes.io/*` and
`volume.kubernetes.io/*` annotations and, when the chart names no volume, its `spec.volumeName`,
in one update. It is named
`kube-controller-manager`, or `k3s` on k3s, which runs the controllers in its own binary. Two other
fields of the kind are not reported: the deployment controller writes a Deployment's
`deployment.kubernetes.io/revision` annotation through the `status` subresource, which errata
leaves out. Admission adds a claim's `kubernetes.io/pvc-protection` finalizer after the API server
has recorded the managers, so the finalizer has no owner. Each value is a record of the field's
`path` and its `managers`, so a rule leaves the controllers out by name. This rule fails on every
field a manager other than the controller manager keeps:

```yaml
- id: removable
  reason: git can remove every field of the chart's objects that no controller writes
  scope: applied
  provider: kubernetes
  extract:
    kept: {applied: {provider: kubernetes, dir: deploy/web, files: ["deploy/web/**"], settings: {release: api, namespace: prod}, predict: {field_manager: argocd-controller}, kept: true}}
  allow_empty: [kept]
  assert: kept.all(k, k.managers.all(m, m.name in ['k3s', 'kube-controller-manager']))
```

```text
  the all is false for 1 of the 5 values of kept:
  kept[0] = {"managers": [{"name": "kubectl-patch", "operation": "Update", "subresource": ""}], "path": "spec.paused"} at deploy/web/templates/deploy.yaml from Deployment prod/api, kept by kubectl-patch, which wrote it by an update: the field stays until kubectl-patch no longer writes it and it is deleted from the live object, such as with kubectl edit
```

Add the name of each controller of the cluster that writes into the chart's objects, such as an
admission webhook's or an operator's. `m.operation == 'Update'` keeps only the managers that
updated, and `m.subresource` names the subresource a manager wrote through, `''` for the object
itself.

Each value is a record, as for [Records](#records): `managers`, a list with a map for each manager
that owns the field or a field below it, of its `name`, its `operation` (`Apply` or `Update`) and
its `subresource`; and `path`, the field's path in the grammar of [Paths](#paths), so an `applied`
entry's `path` can read it. Each is at the file its object came from, line 0. Its origin names the
object and when each manager's claim ends. A manager that applied keeps the field until it applies
again without it. A manager that wrote by an update, such as `kubectl patch`, `kubectl edit` or a
controller, keeps it until it no longer writes it and the field is deleted from the live object;
a controller that writes the field by design never stops, which is why a rule leaves it out.
`object` is optional with `kept`; each of its fields that is set selects the predicted objects
whose field is the same. `path`, `container`, `port` and `volume` are refused. The values are
literal.

A field is reported once, at the first step the sent object does not write, so a list item another
manager added is one value and not one for each of its fields. errata reads `fieldsV1` as
structured-merge-diff v6.4.2, the version errata's `go.mod` pins, writes it: `f:` a field, `k:` a
list item by its key fields, `v:` an item of a set, and `.` for the node itself. A field name that
cannot follow a dot is written in brackets, and an item by its key as a filter,
`spec.template.spec.containers[?@.name == 'api'].env`. An entry written through the `status`
subresource is left out, since an apply writes the object and never its status. Such an entry can
own metadata too, as the revision annotation shows, and errata leaves all of it out, so a metadata
field that only a status writer keeps is not reported. errata reads the files
sent as the plugin and the API server read them, in YAML 1.1, so a plain key `on`, `yes` or `y` is
the field `true`, and `off`, `no` or `n` the field `false`.

A list item that leaves a key field to the server's default, such as a container port with no
`protocol`, is the server's item when exactly one item of the server's list agrees with it on the
fields it writes; the key fields are then git's too. errata does not guess where it cannot place a
field, and the rule is unknown, naming the path, for:

- an item the server tracks by its index (`i:`), whose place in the server's list says nothing of
  its place in the manifest's;
- two items of the manifest that may be the server's item, or a manifest item that may be two of
  the server's;
- a manifest that writes a scalar, a mapping or a list where the server holds another;
- a key or a set item that is a mapping or a list, and a field name with a control character, which
  a path cannot write;
- a `fieldsType` other than `FieldsV1`, or a key structured-merge-diff does not write, which it
  would drop;
- an entry of another `apiVersion` than the object's, or of none: the API server keeps a manager's
  fields in the version it wrote them in, which may name fields the object's version does not have;
- a predicted object that no object sent from its file names, or that two may be.

### `dockerfile`

`dockerfile` returns the values one instruction of a Dockerfile sets, each at the file and the line
its word is written on. `instruction` is one of `FROM`, `EXPOSE`, `LABEL`, `ENV` and `ARG`, in any
case. `FROM` returns each stage's image and `EXPOSE` each port. `LABEL`, `ENV` and `ARG` return
the value of each key, or of `key` alone when it is set. `stage` keeps the values of one stage: the
name its `FROM` gives after `AS`, in any case, or its index from 0, as `COPY --from` counts the
stages. An `ARG` before the first `FROM` is in no stage, so `stage` leaves it out.

```yaml
extract:
  go:      {dockerfile: {file: Dockerfile, instruction: FROM, stage: build}}
  version: {dockerfile: {file: Dockerfile, instruction: LABEL, key: org.opencontainers.image.version}}
  port:    {dockerfile: {file: deploy/Containerfile, instruction: ENV, key: PORT, stage: "1"}}
```

errata parses the file with BuildKit's own parser, so the escape directive, continued lines, the
comment and blank lines inside an instruction, heredocs and a byte order mark read as `docker
build` reads them. A value on a continued line is at its own line: in a `LABEL` whose keys each
take a line, each value is at the line of its key. A heredoc's lines are the command's input, not
instructions.

Each word is expanded as BuildKit expands it, with its quotes and escapes, `$VAR`, `${VAR}` and
the `${VAR:-word}` forms, against the variables the file sets before it. The image of a `FROM` is
expanded against the `ARG`s before the first `FROM`, so `ARG GO=1.23` then `FROM
golang:${GO}-alpine` returns `golang:1.23-alpine`. A name that no `ARG` before the first `FROM`
declares, and that is none of the platform arguments BuildKit gives, such as `TARGETARCH`, is
unset there, as BuildKit expands it: `FROM alpine:${TAG:-3.20}` returns `alpine:3.20`, and
`FROM alpine:$TAG` returns `alpine:`, both literal. In a template file no name is unset there,
since the engine may write the `ARG` that declares it, so both are returned as written and marked
not literal. Inside a stage, an `ENV` expands against the
`ENV`s and `ARG`s before it in the stage, all its words against the variables before the
instruction; an `ARG` with no default takes the value of the `ARG` of its name before the first
`FROM`. A stage `FROM` an earlier stage, by its name, starts with the variables that stage ended
with. The image is otherwise returned as written: errata adds no registry, tag or digest.

A value that names a variable only the build knows is returned as written and marked not literal:
an `ARG` with no default, which only `--build-arg` sets (its value is empty), a variable BuildKit
gives, such as `$TARGETARCH`, and a variable the base image sets. In a template file, such as
`Dockerfile.j2`, a value on a line the engine writes or inside one of its blocks is not literal,
a line of the engine's, such as `{% if %}`, is no instruction, and an image the engine writes,
such as `FROM {{ base }}`, is returned as written. `skip_not_literal` leaves such values out.

errata refuses these files, which `docker build` refuses too, and the rule is unknown: one the
parser refuses, an instruction `docker build` does not know, an instruction but `ARG` before the
first `FROM`, a `FROM` of neither one word nor `image AS name`, a stage name an earlier stage has,
an `ARG`, `ENV` or `LABEL` key with no name, and a line of more than 65536 bytes, which BuildKit's
scanner cannot hold. errata does not check the rest of what `docker build` checks: a stage name
`docker build` refuses, such as `1bad`, an unknown flag, such as `ENV --nope`, and `--unset`
without the labs syntax all read. In a template, two stages of one name are taken, since the
engine may write one in each branch of an `if`: `stage` selects both, and a stage `FROM` the
name starts with the first one's variables. A file over max_bytes divided by 32, 1 MiB at the
default, is refused before the parser reads it (see [Limits](#limits)). A `stage` the file does
not have is no value, and the message names it.

`ENV --unset NAME` drops the variable for the instructions after it, so a word that names it is not
literal; `LABEL --unset` drops labels and leaves the variables. errata reads no JSON form: it reads
`EXPOSE ["80"]`, which `docker build` refuses, as BuildKit's lexer reads the word, quotes dropped,
and returns `[80]`. It reads no `# syntax=` directive either, so a file written for another
frontend is read as BuildKit's.

The [`env`](#env) kind reads a Dockerfile too: the value of each `ENV` and `ARG` that sets the
variable, each naming its stage as `stage "build"`, `stage 1` for one with no name, or `global` for
an `ARG` before the first `FROM`. The [`image`](#image) kind reads one for the image each stage
pulls, passing over `scratch` and a stage `FROM` an earlier stage.

### `compose`

`compose` reads one service of a Docker Compose project and returns the values of one key, `key`, in
the service's effective configuration: what `docker compose config` prints for it, built by
compose-go, the loader docker compose uses. `file` is the project's main file and `overrides` the
files merged over it, in their order, as `docker compose -f compose.yaml -f compose.prod.yaml` takes
them; errata merges no override file a rule does not list. A rule with no `overrides` key is refused
where `docker compose` run without `-f` in the file's directory would load more than the file: when
an override file of a name docker compose finds lies beside it (`compose.override.yml`,
`compose.override.yaml`, `docker-compose.override.yml` or `docker-compose.override.yaml`), or the
`.env` file beside it sets `COMPOSE_FILE`, even from the shell. The two runs give different values,
and the rule does not say which it means. To read the file with the override merged, list the
override in `overrides`. To read the file alone, as `docker compose -f compose.yaml` does, write
`overrides: []`: an empty list loads no override beside the file and ignores `COMPOSE_FILE`, as `-f`
does, and `errata list` prints it as an empty list, apart from no key. `extends:` and `include:`
apply, and `${VAR}` takes its value from the project's `.env` file. `profiles` are the profiles
active, as `--profile` names them; when a rule lists none, `COMPOSE_PROFILES` in the `.env` file
names them. A service no active profile enables makes the rule unknown, naming its profiles.

```yaml
extract:
  image: {compose: {file: compose.yaml, service: web, key: image}}
  port:  {compose: {file: compose.yaml, overrides: [compose.prod.yaml], service: web, key: environment.API_PORT}}
  ports: {compose: {file: deploy/compose.yaml, service: api, key: ports, profiles: [debug]}}
```

`key` is a path of keys and list indexes in the shape `docker compose config --format json`
writes, with a `.` between them: `image`, `build.context`, `ports.0.published`,
`labels.com.example.team`. A key that holds a mapping or a list returns every value below it, each
naming its key, such as `ports.0.target`. A key may hold dots, as a label's does; the longest key
the mapping holds is read first. compose-go writes the long form of a short one: the port
`"8080:80"` gives `ports.0.published` 8080, `ports.0.target` 80, `ports.0.protocol` tcp and
`ports.0.mode` ingress, all at the line of `"8080:80"`. An image is the text as the file writes
it, with its variables filled in. An `x-` key, such as `x-team`, or one below the top of the
service, such as `build.x-cache` or `ports.0.x-note`, reads as any other key, though `docker
compose config --format json` leaves it out. A number reads as that JSON writes it, so `1.50`
reads `1.5`. A build ssh key reads as a mapping of its id to its path, so `ssh: [default,
key=/k]` gives `build.ssh.key` `/k`, and `build.ssh.default`, which has no path, not literal. A
key the service does not hold returns no value. compose-go drops an `x-` key inside a ulimit,
such as `ulimits.nofile.x-note`, so that key returns no value either.

Each value stands at the file and line that set it: an override's line over the main file's, the
main file's over the service it extends, and a service of an included project at its own file. Where
compose-go appends one file's list to another's, as for `ports`, each item stands at the file that
wrote it. An item of `extra_hosts`, which compose-go sorts, stands at the line of the item that
wrote it. A port range such as `"8000-8001:80-81"` gives a port for each number in it, each at the
line of the range. A value compose-go derives that no file writes stands at the service's line in
the last file that sets the service.

Under `environment`, a variable the service's `environment:` does not set takes its value from
its `env_file:` files, the last one that sets it winning, at that file's line, as docker compose
gives it to the container. A variable `environment:` lists without a value, such as `- API_KEY`,
takes its value from the project's `.env` when that sets it. Otherwise it is the shell's when
docker compose runs, so it is not literal and its text is its name. A build arg written without a
value, such as `args: [TAG]`, follows the same rule.

errata does not read a `label_file:`, so a read of `labels`, or of a key that holds it, is
refused on a service that names one, naming the file. A `pre_start` hook inherits its service's
keys, as compose-go has it, so a read of a hook's `labels` is refused the same way, and a read of
a hook's `environment` is refused when the hook or its service names an `env_file:`.

#### What compose reads

errata reads every file the project uses itself before compose-go loads it, and refuses the
rule, naming the path, when an `include:`, an `extends:` file, an `env_file:` or an include's
`env_file:` lies outside the repository, through `..` or a link, or is absolute, under `~` or
remote, such as `oci://` or `git@github.com:org/repo.git`. An include's `project_directory` is
refused too. errata copies each file it read into a new temporary directory in `TMPDIR`, which it
removes when the rule is read, and hands compose-go that directory in place of the repository
([ADR 0022](adr/0022-the-compose-reader-hands-compose-go-a-copy-of-the-files-errata-read.md)). It
holds at most `max_bytes` and 150 files, so a run holds at most its parallel width times
`max_bytes` there at once. compose-go
opens every file from there: an include, an extends file, an included project's `.env` and an
include's `env_file:`. So compose-go reads only the bytes errata read, and never a file of the
repository or of the directory errata runs in. The loader errata hands it refuses an include or
extends path errata has not read. compose-go opens an include's `env_file:` without asking that
loader, so a path there that holds a `$` is refused, and errata reads the path as written.

A file that includes itself, or one that includes it, is refused, naming the files of the cycle.
errata resolves each path as docker compose does. An include, an include's `env_file:` and a
service's extends file are relative to the directory of the project that loads the file naming
them; an extends file that an extends file names is relative to the directory of the file that
names it. Only the services an extends chain reaches are followed, so a service of an extends file
that no chain reaches names nothing errata reads or refuses. compose-go asks errata for such a
path by the path and the file whose load reached it, and nothing more. So when one path leads to
two files within what one file loads, as when two projects of different directories load the same
file, the rule is refused, naming the path and both files; writing one of them differently, as
`./y.yaml` for `y.yaml`, reads. A file of an included project, or one a
service extends from another file, may not write a path under `~` or a `develop.watch` path that
is absolute or holds `..`, since compose-go expands `~` from the environment errata runs in for
those files and follows the links of a watch path. A watch path through a link inside the
repository is returned as written, below the root, where docker compose would follow the link.
`max_bytes` bounds every file read in all, and one extractor reads and includes at most 150
files, an include visited again counted again.

A value under a tag errata does not know, such as `image: !Ref web`, is not literal, as in
[`yaml`](#yaml), though compose-go reads it as the text after the tag: a tool that writes such a
tag fills the value in before docker compose reads the file. `!reset` and `!override`, the tags
docker compose gives a meaning, keep it: a value under `!override`, or below a mapping or a
sequence under it, reads literal.

`${VAR}` reads only the `.env` file of the project, and of each included project its own `.env` or
the `env_file:` of its `include:` entry, never the environment errata runs in. In an included
project a variable the including project sets wins over its own, as docker compose has it. A value
that names a variable those files do not set is not literal, even with a default such as
`${TAG:-latest}`, since docker compose would read the variable from the shell first; its text is
what the file wrote. A variable the `.env` file or an include's `env_file:` sets from one no file
sets, such as `TAG=${HOME}`, counts as not set, for the same reason. A path that names such a
variable, in an `include:` or an `extends:` file, is refused, naming the path and the variable,
since docker compose would read another file when the shell sets it, as it does for
`${ENV:-dev}/compose.yaml`. So is an extends service name that names one. errata follows the extends
chain of every service before it loads the project, so such a path or name refuses every rule over
the project, a rule on a service the chain does not reach too. A service's `env_file:` path that
names one is refused when the rule reads `environment` or [`env`](#env) reads the service; a read of
another key, such as `image`, still reads. An item of a list compose-go turns into a mapping, by the
item's name, whose name names one, such as `- ${X:-A}=1` or `- ${X:-NPM_TOKEN}`, is refused when the
rule reads that list or a key that holds it, such as `build`, and `env` refuses a service whose
`environment:` writes one: docker compose would set the key the shell names. The lists are those
compose-go 2.16.2 has, a test reading them from compose-go itself: `environment`, `labels`,
`annotations`, `sysctls`, `networks`, `models`, `depends_on`, `gpus.N.options`,
`volumes.N.volume.labels`, `build.args`, `build.labels`, `build.additional_contexts`, `build.ssh`,
`deploy.labels`, the `options` of a device under `deploy.resources`, the `environment` of a
`develop.watch` exec and of a `post_start` or `pre_stop` hook, and each of these lists that a
`pre_start` hook writes or inherits from its service. An item of `extra_hosts` or
`build.extra_hosts` is refused when its host names such a variable: compose-go sorts the hosts, so
the shell would move every item's index. An address that names one reads, not literal. A key of the
mapping form, such as `"${X}": 1`, is the key as written, since compose-go does not fill in a
mapping's keys. A build arg item without a value whose name the files' variables give, such as `-
${A}` with `A=FOO` in `.env`, is the arg `FOO`, not literal, with the item as its text.

A project built from more than one file or service is read coarsely: one with an override, an
`include:`, or an `extends:` of a service in the same file or another. When any file it reads
looks up a variable no file sets, anywhere, every value read from it is not literal, though
errata still reads it, and a key that holds nothing is refused. [`env`](#env) gives nothing
for a service that sets no such variable; it relies on its refusals of a variable name, an
`env_file:` or a profile the shell could choose instead. compose-go merges such a
project's files by rules that differ by key, by list and by kind of merge, and six review rounds
each found another one where a value from the shell changed a value errata read as literal. So
with `image: "${X:-d}"` on the service `db` in an override, the service `web`'s `image: w` reads
not literal. The same project with `X` set in `.env` reads literal, and so does a single file
that looks up `X` in another service. In a project built this way a refusal also checks every
service of the name in every file the project reads, with the services each extends, not only
those errata finds compose-go merges: an `env` read of a variable is refused when an included
project's service of the same name writes `- ${K:-FOO}=1`.

A single file with no `include:` and no `extends:` keeps its marks value by value. A value is
literal only where errata can show that no source that could have given it, or been folded into it,
names a variable the files do not set. Within one file compose-go still folds the items of a list:
it keeps one item per key of `cap_add`, `dns`, `tmpfs`, `expose`, `volumes`, `ports` and the like,
such as a volume's target, and merges a `pre_start` hook with its service as it merges an override.
So an item from the shell may take another item's place or move its index, and every value of such a
list is not literal when an item of it names such a variable. The same holds for `logging`, whose
options a hook keeps only when it names the service's driver. A list an override replaces whole,
`command`, `entrypoint` or `healthcheck.test`, takes the hook's items alone. compose-go also builds
`develop` from `x-develop`, merging the two where a service writes both, and adds to `depends_on` a
service that `links`, `volumes_from` or a namespace such as `network_mode: service:db` names. A
value below `develop` or `depends_on` is not literal when `x-develop`, or one of those keys, names
such a variable. A key below such a list, `logging`, `develop` or `depends_on` that holds nothing,
such as `cap_add.1`, is refused there, since the shell's value may stand at it. A `pre_start` hook
takes its service's keys but `volumes`; a value it takes stands at the service's line and is literal
only where the service's value is. A service whose `profiles:` names such a variable is refused,
under the profile its default names too, since the shell decides whether the service is active.
`${VAR:?message}` for an unset variable makes the rule unknown, with the message. A file that does
not parse, that compose-go's schema refuses, or that holds more than one YAML document makes the
rule unknown.

`compose` is an env reader: [`env`](#env) reads a file named `compose.yaml`, `compose.yml`,
`docker-compose.yaml` or `docker-compose.yml` with it, and returns the variable's value in each
service, active under a profile or not, by the services' names, each naming the service as `service
"web"`. It reads the file as `docker compose` run without `-f` in its directory loads it: with the
first override file beside it merged over it, in the order `compose.override.yml`,
`compose.override.yaml`, `docker-compose.override.yml`, `docker-compose.override.yaml`, so that a
project with an override is read as one built from more than one file. An override file is no
project on its own, so `env` does not choose it. `env` refuses a file when the `.env` file beside it
sets `COMPOSE_FILE`, even from the shell, since docker compose then loads the files that variable
names, and errata does not follow it: its separator differs by platform, and its files may leave the
chosen one out. `COMPOSE_PATH_SEPARATOR` only splits `COMPOSE_FILE`, and `COMPOSE_PROFILES` chooses
services, not files. `env` also refuses a file of one of these names that docker compose passes over
for another beside it, in the order `compose.yaml`, `compose.yml`, `docker-compose.yml`,
`docker-compose.yaml`.

`compose` is an image reader too: [`image`](#image) reads a file of these names with it the same
way, refusing what `env` refuses, and returns the `image:` of each service, each naming the service.

### `gitops`

`gitops` returns one field of the Argo CD and Flux resources in manifest files, each object
selected by its kind, namespace and name. It reads the files as they are written. It runs neither
`argocd` nor `flux`, renders nothing, and fetches nothing from a repository or registry a source
names.

```yaml
extract:
  chart:    {gitops: {file: apps/web.yaml, object: {kind: Application, name: web}, field: version}}
  release:  {gitops: {files: ["clusters/**/*.yaml"], object: {kind: HelmRelease, name: podinfo}, field: version}}
  branch:   {gitops: {file: flux-system/gotk-sync.yaml, object: {kind: GitRepository}, field: revision}}
  options:  {gitops: {files: ["apps/*.yaml"], object: {kind: Application}, field: sync_options}}
  values:   {gitops: {files: ["apps/*.yaml"], object: {kind: Application}, field: value_files}}
```

`object` selects objects as [`k8s`](#k8s) does, by `namespace` and `name` when each is set, but
`kind` must be one of the kinds below, and the object's `apiVersion` must name that kind's API
group at any version. So kustomize's own `Kustomization`, of `kustomize.config.k8s.io`, is not
Flux's. The objects are the documents of a YAML file, the object of a `.json` file and the items of a
`List`. `files:` reads every file a list or a glob names, and a file with no matching object adds
no value. With `file:`, such a file makes the rule unknown, as does a file that does not parse.

A value under a tag errata does not know is not literal, as in [`yaml`](#yaml). An object whose
`kind` or `apiVersion`, or the `name` or `namespace` the selector names, is under such a tag is
chosen, rather than passed over, as in [`k8s`](#k8s): it is read as the kind the selector names,
and every value read from it is not literal. A document under such a tag that is no mapping, such
as `--- !Include apps.yaml`, makes the rule unknown, as in `k8s`. So does a list under such a tag
that holds no item, such as `sources: !Ref []`, wherever errata reads a list: an Application's
sources, an ApplicationSet's generators and a list generator's elements, an AppProject's
destinations and a list of scalars such as `syncOptions`.

`field` is one of these, and a kind that does not write a field refuses it when errata loads:

| Kind (group) | `source` | `revision` | `chart`, `version` | `path` | `destination`, `namespace` | `sync_options`, `interval` |
|---|---|---|---|---|---|---|
| `Application` (`argoproj.io`) | each source's `repoURL` | each source's `targetRevision` | each source's `chart`, and the `targetRevision` of a source that names a chart | each source's `path` | `destination.server` and `destination.name`; `destination.namespace` | each item of `syncPolicy.syncOptions` |
| `ApplicationSet` (`argoproj.io`) | as `Application`, in `spec.template`, and each git generator's `repoURL` | as `Application`, and each git generator's `revision` | as `Application` | as `Application` | as `Application` | as `Application` |
| `AppProject` (`argoproj.io`) | each of `sourceRepos` | | | | each destination's `server` and `name`; its `namespace` | |
| `GitRepository` (`source.toolkit.fluxcd.io`) | `url` | the one `ref` the controller checks out: the first of `commit`, `name`, `tag`, `semver` and `branch` that it writes, and not empty | | | | `interval` |
| `OCIRepository` (`source.toolkit.fluxcd.io`) | `url` | the one `ref` the controller pulls: the first of `digest`, `semver` and `tag` that it writes, and not empty | | | | `interval` |
| `HelmRepository` (`source.toolkit.fluxcd.io`) | `url` | | | | | `interval` |
| `HelmChart` (`source.toolkit.fluxcd.io`) | `sourceRef.name` | | `chart`, `version` | | | `interval` |
| `HelmRelease` (`helm.toolkit.fluxcd.io`) | `chart.spec.sourceRef.name` and `chartRef.name` | | `chart.spec.chart`, `chart.spec.version` | | `targetNamespace` | `interval` |
| `Kustomization` (`kustomize.toolkit.fluxcd.io`) | `sourceRef.name` | | | `path` | `targetNamespace` | `interval` |

An Application's sources are the ones Argo CD syncs from: each item of `spec.sources` when it
holds one, and `spec.source` otherwise, which Argo CD passes over beside a non-empty
`spec.sources`. With `spec.sourceHydrator` set, Argo CD syncs from the hydrator's `syncSource`
instead, which errata does not read: `source`, `revision`, `path` and `chart` make the rule
unknown, and `version` gives no value. A GitRepository's or an OCIRepository's `revision` is the
one ref the controller takes, in the order of precedence of its code, where a tag comes before a
semver range in a GitRepository whatever the API's comments say. An empty ref is the ref left
out, as the controller tests each with `!= ""`. A field left out or written as null gives no
value. A mapping or a list where the kind writes a scalar, a scalar where it writes a
list, and a number or a boolean where it writes a string, such as `targetRevision: 1.20`, make the
rule unknown, since the API server refuses the object too. So does an Application's destination
that writes both a `server` and a `name`, neither empty, which Argo CD refuses; a value with text
around its placeholder, such as `https://{{cluster}}`, is never empty, and without `goTemplate`
neither is one with a blank around it, which fasttemplate keeps, unless a tag writes a trim mark
such as `{{-`. So does an ApplicationSet with a list element whose Application gets both. Argo CD
leaves a side not empty when the element fills it, `{{values.k}}` from the element's `values`
among them, and an element's string holding `{{` too, which Argo CD does not render again; when
the template writes it, with text around a placeholder or a goTemplate comment; when it writes a
placeholder back for a key the element lacks, one of several placeholders too; when it prints
`<no value>`, a number or a boolean under goTemplate; and when a null or empty element leaves the
template unrendered. A destination whose server or name may come out empty, such as one a matrix
fills, one under a tag errata does not know, or one that several placeholders make from empty
strings, is read. A Helm chart's template that escapes the placeholders of both sides,
`server: '{{ "{{" }}server{{ "}}" }}'` and the same for `name`, is refused: errata reads the file
as written, where the text outside Helm's tags is never empty, though Helm renders it to
placeholders an element may leave empty. kubectl, Argo CD and Flux read YAML 1.1, where a plain
`on`, `yes` or `0b1` is a boolean or a number, not the string errata reads: such a value in a YAML
file is not literal, quoted or not, since errata cannot tell which the file wrote.

An `Application` writes one more field, `value_files`: each entry of each source's
`helm.valueFiles`, as a path from the root, at the line of the entry, so
[`exists: {paths}`](#exists-of-the-paths-another-extractor-reads) reports a missing values file
where the Application names it. The name is the key's, `valueFiles`, written as the other fields
are. errata places an entry as Argo CD's repo server resolves it (`resolveRawPath` and
`ResolveValueFilePathOrUrl`): relative to its source's `path`, from the top of the source's
repository when it starts with `/`, and for `$name/rest`, where `name` is the `ref` of an item of
`spec.sources`, `rest` from the top of that source's repository, whatever its `path`. A quoted
entry and an item of a flow list read as a plain one. The path is the repository's only when the
source's `repoURL` names one of the repository's git remotes, compared as Argo CD compares
repositories (in lower case, without scheme, user, port and `.git`): errata reads the remotes
from git's config, and an include, a `url.insteadOf` or the old
`[remote.name]` form is not read. A root below the top of the repository gets the path from
itself, with `../` when the file is above it, which `exists` reads as leaving the repository.
An entry is not literal, so a rule is unknown rather than false, when it is a URL; when it holds a
`$` that is no ref of `spec.sources`, which Argo CD's environment substitution may replace; when
it is empty, or `/`, which Argo CD refuses; when its source names a `chart`, whose files are the
chart's; when the source's `repoURL`, or the `path` a relative entry is read from, is computed;
and when the `repoURL` names no remote, since errata cannot tell such a source is this
repository. A repository with no remote makes every entry not literal, and a root no git
repository holds makes the rule unknown. The message of such an entry says that its `repoURL`
names none of the repository's remotes, or that the repository has none; for a URL, and for an
entry of a source that names a `chart`, it says that errata looks at nothing outside the
repository. Argo CD refuses sources
that share a `ref`, and so does errata. Argo CD reads each file at its source's `targetRevision`;
errata reads the tree it checks. An entry of a source with `helm.ignoreMissingValueFiles: true`
is still read: Argo CD skips the file when it is missing, but the rule's claim is that the file
is there, so a missing one is still `false`. An `ApplicationSet` has no `value_files`: a list
element may fill an entry, its path and its `repoURL` apart, which errata does not place yet, so
the field does not load for it.

A chart's `version`, the `targetRevision` of a source that names a chart, and a `semver` ref are
constraints, which Argo CD and Flux read as the Masterminds semver library reads one. Its syntax
is not errata's (`~> 1.2` is below 1.3 there), so each is not literal unless it is one exact
version of three numbers, such as `6.5.0` or `v1.2.3-rc.1`, whose pre-release Masterminds reads:
`1.2.3-01` and `1.2.3-rc..1` are not literal. Flux ignores the `version` of a chart whose
`sourceRef.kind` is `GitRepository` or `Bucket`: it builds the chart at the version its
`Chart.yaml` writes. Any `sourceRef.kind` but `HelmRepository` makes that `version` not
literal.

Argo CD reads the `targetRevision` of a source that names no chart, and an ApplicationSet git
generator's `revision`, through Masterminds as well: a text the library reads as a version, such
as `1.2` or `v1.0.0`, is taken as written, and one it reads as a constraint, such as `1.x`,
`~> 1.2` or `>=1.0`, is the highest tag that satisfies it, so it is not literal. A branch, a
commit or `HEAD` is taken as written. An empty `targetRevision` is `HEAD`, and a source with a
`tagPrefix` has the prefix put before the version Argo CD resolves, so both are not literal.

Each value's origin names the kind, the object's name and where the value stands in it, such
as `Application "web" spec.sources[1].targetRevision`, so a report says which source pins which
version.

An ApplicationSet's template is read with its list generators' elements put in. A value that is
one placeholder whole, `{{version}}`, or `{{ .version }}` under `goTemplate: true`, gives the value
each element writes under that key, at the element's line. The placeholder itself stays a value,
not literal, when an element lacks the key, when any other generator is there to fill it (a git
generator, `elementsYaml`, a `selector`, a matrix or any other), or when no element is there. A
value with anything more between its braces, such as `{{cluster}}-ns`, is not literal. errata
computes no template and reads no repository, so a git generator's parameters stay unknown, and a
git generator's own `repoURL` and `revision` are read as written, never filled from a list beside
it.

Without `goTemplate`, Argo CD's list generator fails on an element that is not a mapping, a
parameter that is not a string, such as `version: 1.20`, and a `values` that is not a mapping of
strings, so such an element makes the rule unknown. Under `goTemplate` the element goes to Go's
template whole, which prints `1.20` as `1.2`, so a placeholder a parameter other than a string
fills stays not literal. An ApplicationSet with a `templatePatch`, or a generator that writes its
own `template`, overrides what its template writes, so every value of its template is not
literal.

A value that holds `{{` is not literal in any kind, since a Helm chart's template computes it,
and neither is a `${name}`, which Flux's post-build substitution replaces. In a template file, a
value with the engine's marks, or inside one of its blocks, is not literal, as in [`k8s`](#k8s).

[`dependency`](#dependency) reads the same chart versions, so a rule can say that the version an
Application or a HelmRelease asks for agrees with the docs or a lockfile. A file a glob matches
that holds only other Kubernetes objects, such as a Namespace, holds no dependency, so a glob over
a whole Flux tree loads:

```yaml
extract:
  podinfo: {dependency: {name: podinfo, files: ["argocd/apps/*.yaml", "clusters/**/*.yaml"]}}
agree: [podinfo]
compare: semver
```

### `helm`

`helm` reads a path in what a Helm chart's files state: its values, its `Chart.yaml` or its
`Chart.lock`. It reads the files as they are written and renders nothing: what a template computes
belongs to the [`rendered`](#rendered) kind and the Kubernetes provider's render operation. It never
runs helm, fetches a dependency or reaches a registry, and links no Helm library.

```yaml
extract:
  tag:      {helm: {file: charts/api/Chart.yaml, path: image.tag}}
  prod:     {helm: {file: charts/api/Chart.yaml, values: [charts/api/values-prod.yaml, env/prod/api.yaml], path: image.tag}}
  version:  {helm: {file: charts/api/Chart.yaml, from: chart, path: appVersion}}
  redis:    {helm: {file: charts/api/Chart.yaml, from: lock, path: "dependencies[?@.name == 'redis'].version"}}
```

`file` is the chart's `Chart.yaml`, and the chart's directory is the one that holds it. A file of
another name does not load. A chart in a `charts/` directory beside a `Chart.yaml` is that chart's
subchart, whose values the parent overrides, so a `values` rule on it is unknown and names the
parent: read the parent's values with the subchart's key before the path, its `alias` in the
parent's `dependencies` or else its `name`, as in `redis.image.tag`. The parent changes neither the
subchart's `Chart.yaml` nor its `Chart.lock`, which `chart` and `lock` read. `from` chooses what
`path` reads, in the grammar of [Paths](#paths):

- `values`, the default: the chart's `values.yaml` with each file of `values` merged over it in
  turn, as `helm template -f a.yaml -f b.yaml` merges them. Each entry of `values` is a path from
  the repository's root, as every `file` is, and as the `values` setting of a chart the
  [`rendered`](#rendered) kind renders writes it. A chart with no `values.yaml` has no defaults; a
  file `values` lists must exist.
- `chart`: the `Chart.yaml`, such as `version`, `appVersion` or a dependency's `version`.
- `lock`: the `Chart.lock` beside it, which must exist.

The merge is Helm 4's, checked against `helm template` 4.3. A mapping over a mapping merges key by
key, and any other value of a later file takes the place of an earlier one's, so a list is replaced
whole and a mapping over a string replaces it. The documents of one values file merge in turn, as
separate files do. A `null` removes the key: one a values file writes removes what `values.yaml`
sets there, and one `values.yaml` writes removes its own key, at any depth. A `null` a values file
writes where `values.yaml` sets nothing stays, and so does one below the top where `values.yaml`
writes a `null` too, since Helm removes the chart's nulls before it merges. A null that stays reads
as the file spells it: `~`, `null` or `Null`, and the empty string for a key with no value. Under a
subchart's key Helm also merges the subchart's own `values.yaml`, which errata does not read: a
`null` a values file writes over a value of the parent's `values.yaml` stays null in Helm when the
subchart sets no such key, and errata gives no value there. Only the first document of a
`Chart.yaml` or a `Chart.lock` is read, as Helm reads it, even when it is empty or a `null` such as
`~`. A line of a values file that starts with `---` and holds more than a comment, as in `--- {a:
1}`, makes the rule unknown, as Helm refuses it.

Each value is at the file and the line that set it, so an `agree` failure names the values file
that overrode the chart. A value is the text the file writes, an image kept as written. Some values
are not literal (see [Values a file only computes](#values-a-file-only-computes)):

- In a values file whose name ends in a template's suffix, such as `values.yaml.tmpl`, a value with
  the engine's marks, or inside one of its blocks.
- A value that holds `{{`, in any values file. The release's values hold the text as written, but
  a chart that passes it through `tpl`, as many do with an image's tag, renders it, so the
  manifest may hold other text. The mark is the safe side for a value no template renders.
- A plain scalar Helm holds as other text. Helm reads its files as YAML 1.1, through
  sigs.k8s.io/yaml, and then as JSON: `yes`, `on`, `y` and `Off` are booleans, `0777` is 511,
  `0x1F` is 31, `1e3` is 1000, `1.10` is 1.1, and `1000000` prints as `1e+06`. In a `Chart.yaml`
  or a `Chart.lock`, a number its string field writes back otherwise too, such as
  `appVersion: 1.10`, which `helm list` shows as 1.1. A scalar with a tag other than `!!str` is not
  literal either. Quote the value to keep its text: `tag: "1.10"`.
- A value under any key `global` but the top one, such as `redis.global.x`: Helm copies the
  chart's own `global` over the `global` of each subchart it loads, whether the `Chart.yaml` lists
  it, a `requirements.yaml` does, or it stands in `charts/` alone, and over those of their
  subcharts.
- A value under the key of one of the `Chart.yaml`'s dependencies, by its alias or its name, that
  is no mapping, such as `redis: off` or a values file's `redis: null`: Helm refuses the chart.
  Under the key of a subchart the `Chart.yaml` does not list, such as a dependency's own
  dependency in `redis: {inner: off}`, a value Helm refuses reads as the file writes it.
- With `chart`, the chart's own `version` unless it names one release, as a dependency's literal
  version does, with a build after a `+` or not, such as `1.2.3+b`, which Helm keeps as written.
  Helm refuses `abc` and `1.2.3-01`; it takes `1.2`, and the mark errs to the safe side there.
- With `chart` or `lock`, a dependency's `version` that names no one release, as
  [`dependency`](#dependency) reads it, and with `chart` every dependency's `version` of a chart
  whose `apiVersion` is not `v2`.

Every other value is literal. A plain key YAML 1.1 renames, such as `yes:`, which Helm reads as the
key `true`, makes the rule unknown, naming its line, wherever it stands in a values file and in the
`Chart.yaml` or `Chart.lock` a `chart` or `lock` rule reads, and so does a plain key written over
lines; a quoted key is the key it writes.

The files hold at most `max_bytes` in all, and so do the values. A file that does not parse, a
document that is no mapping and a `Chart.yaml` that holds nothing make the rule unknown, as Helm
refuses each. errata does not read: a subchart's own values, which Helm reads from `charts/`, and
the values a parent passes it under its name; `--set`; and a value `values.schema.json` would
refuse.

The versions a `Chart.yaml` asks of its dependencies and those its `Chart.lock` records are
[`dependency`](#dependency)'s too.

### `kustomize`

`kustomize` returns the value `kustomize build` gives one field, as kustomize api v0.21 builds the
tree, each value at the line of the file that sets it. It supports kustomize v5.8.1 (api v0.21.1,
embedded in kubectl v1.37) to v5.8.3 (api v0.21.3); a value is literal only where every release of
that range builds the tree and writes the same value. A `labels` entry that states
`includeVolumeClaimTemplates` fails in v5.8.1, so it leaves no value literal, and an image whose
digest is not `sha256`, which only v5.8.3 matches an `images` entry by, leaves no value literal
where a file of the tree runs `images` or `imageTags`. It reads the kustomization file, the
kustomization files of its local resources and components, and their env files, and from what they
state works out what the build applies. It never runs kustomize or helm and fetches no remote
resource. Of the manifests the tree names it reads only each object's apiVersion, kind, name and
namespace, to match the entries that must match an object (below); the values the build renders into
the objects belong to the Kubernetes provider's render operation.

```yaml
extract:
  tag:       {kustomize: {file: deploy/overlays/prod/kustomization.yaml, read: images, name: nginx, field: newTag}}
  namespace: {kustomize: {file: deploy/overlays/prod, read: namespace}}
  prefix:    {kustomize: {file: deploy/overlays/prod, read: namePrefix}}
  level:     {kustomize: {file: deploy/overlays/prod, read: configMapGenerator, name: app, key: LOG_LEVEL}}
  chart:     {kustomize: {file: deploy/ingress, read: helmCharts, name: ingress-nginx}}
```

`file` is a kustomization file, or a directory, which is read through its kustomization file:
`kustomization.yaml`, `kustomization.yml` or `Kustomization`. `read` names the field by its key in
the file:

| `read` | takes | returns |
|---|---|---|
| `images` | `name`, `field` | the `newName`, `newTag` or `digest`, as `field` names it, the build gives the image `name` |
| `namespace` | | the namespace the build gives the objects |
| `namePrefix` | | the name prefix the build gives the objects: the prefixes of the files it passes through, the outer first |
| `configMapGenerator` | `name`, `key` | the value of `key` in each ConfigMap a generator of the name makes, from its `literals` and its `envs` files (and the older `env`), once the generators after it have merged into it |
| `helmCharts` | `name` | the `version` of each `helmCharts` entry of the name, as the file states it |

errata follows the tree in kustomize's order (`accumulateTarget`). Each base under `resources` (and
the older `bases`) is built on its own first, through its own transformers. Then come the file's
generators, then its `components` in order, each acting on everything gathered so far, and last
the file's own transformers: patches, `namespace`, `namePrefix`, `nameSuffix`, `patchesJson6902`,
`images`, then `replacements` and `transformers`. So an overlay's `newTag` and `namespace` replace
its base's, a component's replace what came before it but not what its parent sets after it, and
the read returns the one that wins, at its line. Objects enter the build where a file names a
manifest, a remote, a generator or a Helm chart, or where a `Kustomization` names no resource at
all; a value that reaches no such object, such as an overlay's `images` entry for a name the
base's `newName` has already changed, does not come back. Objects from different places can end
with different values, and then each comes back once. A field the build gives no object makes the
rule unknown.

An `images` entry's `name` is a regular expression to kustomize. errata matches it as one; a name
with any syntax but dots, or one that may match a tag after the image's name, gives a value that is
not literal. A `newName` changes the name the entries after it must match. A `newTag` or `digest`
replaces both the tag and the digest, and a `tagSuffix` appends to a tag a file set. The older
`imageTags` entries count after `images`. Once a file sets the tag or the digest, errata matches
each later entry against the whole reference, as kustomize does: a tag with a byte other than
letters, digits and `_.{}-`, such as `1+b`, matches no later entry, and so does a `tagSuffix` of
such bytes after the manifest's tag. A `newName` with a colon or `@` past its first slash, or a
`newTag` with an `@`, is not literal, since kustomize splits the reference there. errata takes
the manifest's image to be `name` with a valid tag and digest; an image whose tag holds other
bytes, such as a `${TAG}` placeholder a later step fills in, takes no entry, and errata cannot see
that.

In a repository where a Flux Kustomization's `postBuild` substitutes, a value that holds a `${name}`
is not literal, as in [`k8s`](#k8s): Flux replaces it in what the build writes. The read marks it
whatever the object's `kustomize.toolkit.fluxcd.io/substitute` mark says.

A ConfigMap generator makes a ConfigMap of its `name` and `namespace`. A later generator of the
same name and namespace, under any name and namespace the ConfigMap has had since, changes it:
with `behavior: merge` its keys replace the ConfigMap's, with `behavior: replace` its keys are
the only ones left, and with no behavior kustomize refuses the tree, and so does errata. A merge
or replace that matches no object of the build is refused, as kustomize refuses it; a Secret
generator follows the same rules for Secrets.

Some entries must match objects of the build, and kustomize refuses the tree when one does not:
a patch with no target, inline, by `path` or under `patchesStrategicMerge`, must name exactly one
object; a generator that merges or replaces must find one object of its name, and one that creates
must find none; a `replicas` entry must name a Deployment, ReplicationController, ReplicaSet or
StatefulSet. errata matches them as kustomize does (ADR
[0031](adr/0031-kustomize-reads-the-ids-of-the-objects-an-entry-must-match.md)). It reads the
apiVersion, kind, name and namespace of each object the tree's manifests hold, and of each
ConfigMap and Secret a generator makes, and follows them through the build: a `namespace` goes on
every object but a cluster scoped one, and renames a `Namespace`, and a `namePrefix` or
`nameSuffix` goes on every name but a CustomResourceDefinition's, a Namespace's and an APIService's.
An entry matches an object by its group, version, kind, name and namespace, as the object has them
now or had them before any of these steps, with no namespace and `default` the same. So a patch of
the base's `web` matches it after the base's `namePrefix: b-` as `web` or `b-web`, and a patch of
`web` in the namespace `other` matches nothing. A JSON patch with no target is refused, and so
is a patch with a target that holds two strategic merge patches. An empty patch file, and a patch
of an empty list, `[]`, patch nothing, with a target or none: kustomize reads `[]` as no object,
not as a JSON patch. A `patchesStrategicMerge` entry that holds a list is refused, since
kustomize reads it as objects. Where
errata cannot know every id the build holds, it cannot tell whether an entry matches, and no value
is literal: beside a remote, a URL, a manifest over the limits below or one whose apiVersion, kind
or name it cannot read, a generator plugin, a Helm chart, a patch with `options` or a `$patch`,
or a JSON patch with an operation on the object's `kind`, `apiVersion`, `metadata`, or its
`name`, `namespace` or `annotations`, which may rename what it patches, a patch or manifest that
writes one of kustomize's `internal.config.kubernetes.io/` annotations (a key and a `$patch` count
as YAML decodes them, escapes such as `\x2F` included), and a tree with `crds`,
`configurations` or `openapi`. A JSON patch whose operations touch none of those keeps the ids. A
patch that starts with `[` is a JSON patch to kustomize only when it is JSON, so one written in
YAML's flow style, such as `[{op: add, path: /spec/replicas, value: 3}]`, which kustomize cannot
parse, leaves no value literal. A Helm chart's objects join the build after the file's ConfigMaps
and Secrets, so they never match that file's generators.

kustomize refuses a build that holds two objects of one id, and errata refuses it where it knows
both ids. Where the build holds an object errata cannot identify, a second object of its id may
hide beside it, so no value the build writes is literal: a remote
resource or component, a Helm chart, a `generators` or `transformers` entry, which may add
objects, a manifest errata cannot read, and, in a build of two objects or more, an object a step
errata does not read may have renamed. So every overlay of a remote base, and every tree with a
Helm chart, reads no literal image, namespace, prefix or generator key. A `namespace`, `namePrefix` or `nameSuffix` errata reads
leaves the ids it knows known, and counts only over objects it cannot identify already. With
`openapi`, whose schema may make a custom kind cluster scoped, two objects that differ in their
namespace alone make no value literal. The owner chose this on 2026-11-30 over reading literal
beside objects errata cannot see (ADR
[0031](adr/0031-kustomize-reads-the-ids-of-the-objects-an-entry-must-match.md)).

A Helm chart's `version` is the kustomization file's own text: kustomize hands it to helm as the
file states it, and no step of the build changes it. So no mark of the build reaches it: not an
object errata cannot identify, not an entry it cannot match, and not a `vars` or `replacements`
entry, not a patch that may not apply (the owner, 2026-12-01). It is not literal only for what
it means: no `repo`, a range, a template file. A file the kustomization names and kustomize
cannot decode, such as a `replacements`, `configurations` or `valuesFile` file, leaves it literal;
a kustomization file kustomize cannot decode is refused.

errata assumes the manifests are well formed Kubernetes objects, as `kubectl apply` refuses the
rest. It checks one way a manifest is not: kustomize's builtin transformers walk fixed field paths
(the field specs of kustomize's `builtinpluginconsts`), and kustomize refuses the build where such a
path meets a scalar where it goes on, such as `volumes: 5` in a Deployment. For each object it
reads, errata walks the paths of the name reference transformer, which every build runs, and of each
transformer the file runs that walks fields: `namespace`, `images` and `imageTags`, `replicas`,
`commonLabels`, `commonAnnotations`, and a `labels` entry with `includeSelectors` or
`includeTemplates`. Where a path meets a scalar, no value the build writes is literal. The check
reads the shape of the fields on the way, and the field at the end of a path only for `images` and
`imageTags`, which refuse an image that is a mapping or a list. It follows the field specs of
kustomize v5.8.1 to v5.8.3, the paths of both. It checks two walks of kustomize's own code too:
`images` and `imageTags` read every list under a `containers` or `initContainers` key, at any depth,
of every object but a CustomResourceDefinition, as a list of mappings whose `image` is a scalar,
and the name reference and `namespace` transformers read the `subjects` of a RoleBinding or
ClusterRoleBinding as one. The name reference transformer refuses too a subject of a RoleBinding
that states a `namespace` and a `kind` that is not a string, or a ServiceAccount whose `namespace`
is not a string, such as `namespace: null`. A manifest malformed in another way may still read
literal from a build kubectl refuses.

Some steps errata does not read: `patches`, `patchesStrategicMerge`, `patchesJson6902`, a `labels`
entry with `fields` of its own, `replacements`, `transformers`, `generators`, and a remote
component. Where one runs after a value is set on an object, it may change it, and the value is
not literal. A strategic merge patch with no `options` keeps the kind, name and namespace of the object
it patches, so a value it may change is not literal, and the ids stay known.

kustomize also refuses a patch that does not apply to its object: a JSON patch operation on a path
the object does not hold, such as a `remove` of a missing key or an `add` under a missing parent,
a `test` that fails, an operation it cannot read, such as `{}` or `null`, and a strategic merge
patch that holds a field in another kind than the object does (a scalar where the object holds a
list) or than a later step reads it as. errata reads the ids of the objects, not their fields, so
it cannot show that a patch applies. A JSON patch with an operation, and a strategic merge patch
that states more than its object's `apiVersion`, `kind` and `metadata` `name` and `namespace`,
make no value the build writes literal, with a target or none. A patch whose target matches no
object applies nothing and builds, but errata does not resolve targets, so it counts the same.
Every `patchesJson6902` entry counts, since kustomize refuses even an empty one. The owner chose
this to close the gap of a value from a build kubectl refuses on a patch. `vars`,
`configurations` and `crds` may change any object of the build, so a file of the tree that holds
one makes every value not literal. So does a `vars` or `replacements` entry anywhere in the tree
for every value the build writes: kustomize refuses the build when a var's object or a replacement's
source is not there, and errata does not match them. A `labels` entry with `fields` counts the
same: kustomize refuses a field spec whose path meets a scalar, and errata does not read the fields
it walks. The other fields of kustomize's Kustomization change no field
errata reads. A field kustomize does not know is refused, as kustomize refuses it, and so is one
written in another case, which kustomize's decoder reads as the field. The same holds for the keys
inside the entries of `images`, `imageTags`, `configMapGenerator` (with its `options`),
`secretGenerator`, `generatorOptions`, `helmCharts`, `labels` (with its `fields`), `vars` (with
its `objref` and `fieldref`) and `replacements` (with its `source`, `targets` and their
`options`): a key such as
`NewTag` or `newTags` is refused. It holds too inside the fields errata does not read, since
kustomize refuses the whole file on an unknown key there: `metadata`, `replicas`, `sortOptions`,
`helmGlobals`, `helmChartInflationGenerator`, and `patches` and `patchesJson6902` with their
`target` and `options`. A map of free keys, such as a chart's `valuesInline`, takes any
key but a null one, such as `~` or `Null`, which kustomize cannot write as JSON; errata keeps no
key's quotes, so it refuses a quoted `"~"` as well, which kustomize takes. It refuses an infinity or a NaN, such as a plain `.inf` or `.nan`, at any depth, which
kustomize cannot write as JSON. A map of strings, such as a label's `pairs`, refuses a key YAML 1.1
types as no string, such as `1` or `true`, quoted or not: kustomize writes the key back without its
quotes and refuses the build. kustomize refuses the whole file on a value of another shape than
its field's, at any depth, and so does errata: a list where kustomize reads a mapping, such as
`commonLabels: [a]`, a mapping or a scalar where it reads a list, such as `images: {name: nginx}`,
a scalar item where it reads a mapping, such as `replicas: [web]`, and a list or a mapping where it
reads a string, such as a value of `commonLabels`. A scalar is refused where its type is not its field's. Where kustomize
reads a boolean, errata takes only a plain YAML 1.1 boolean word, such as `true` or `yes`, or a
`!!bool` tag, and refuses `includeCRDs: "true"`, `includeSelectors: maybe` or `1`. Where it reads an
integer, errata takes only a plain integer, such as `2` or `0x2`, or an `!!int` tag, such as
`!!int "2"`, and refuses `count: "2"`, `abc`, `true` or `2.5`; it refuses `2.0` too, which kustomize
builds. Where it reads a string, a tag `!!int`, `!!float` or `!!bool` is refused, such as
`newTag: !!int 2`. A `replicas` entry with no `name`, which matches no object, is refused. A null fits any field, as kustomize reads
it as the field left out. errata does not check `vars` or `replacements` inside. A remote resource or component, such as
`https://github.com/org/repo//base?ref=v1`, `github.com/org/repo/base` or `git@github.com:org/repo`,
is never fetched. A field only it may set makes the rule unknown, and the message names it. A path
is a remote when kustomize parses it as a git repository, even where the repository holds a
directory of that path. A resource the repository holds as a file at such a path, such as
`github.com/org/repo.yaml`, is refused, naming both readings: kustomize builds the remote whenever
the file fails to accumulate, and errata cannot tell whether the file accumulates, so it cannot
tell which the build holds. A path under
`vendor/`, a `gh:` path and a host with no scheme or user, such as `example.com/org/repo`, are local
paths, refused when the repository does not hold them.

A literal `KEY=VALUE` gives the text after its first `=`, with one pair of quotes around it taken
off, as kustomize takes them off. An env file is read as v0.21 reads it: the blanks at a line's
start dropped, a line that is then empty or starts with `#` passed over, and the rest split at its
first `=`. v0.21 gives a line with no `=` the empty value and keeps the quotes around a value;
earlier releases took the value from the environment kustomize runs in and took the quotes off.
errata cannot tell which release builds, so both values are not literal. A key a `files` item sets
takes the whole text of that file, so reading it makes the rule unknown; read the file with
another extractor.

helm reads a chart's `version` as a range: a version of three numbers, with a `v` before it or not,
is one release, and any other, such as `1.2`, `~1.2.0` or `>=4.0`, is a range helm resolves when it
pulls the chart, so it is not literal. An entry with no `repo` renders the chart directory the
repository holds and never reads its `version`, so that version is not literal either, and an entry
with neither states nothing. An entry with a `repo` and no `version`, of which helm pulls the latest
release, makes the rule unknown. kustomize reads its file with a YAML 1.1 loader, so a plain scalar
it types as a number or a boolean, such as `yes`, `off`, `010` or `1.5e3`, is refused where it
reads a string, as kustomize refuses it, and a plain timestamp, such as `2024-01-02`, or a scalar
with a tag other than `!!str` is not literal; write it in quotes. A value is otherwise the text the file writes: an image name is kept as written. In
a template file, such as `kustomization.yaml.j2`, a value with the engine's marks, or inside one of
its blocks, is not literal, and a resource or env file whose path the engine computes makes the
rule unknown.

errata resolves the links on a directory's path before it joins a path onto it, as kustomize's
loader does, so `../base` from a linked overlay is the base beside the overlay's real directory.

errata refuses these trees, as kustomize refuses them, and the rule is unknown: a resource or
component that is, or holds, a directory on the way to it, which kustomize reads as a cycle; a
path that leaves the repository, or that the repository does not hold and that is no remote,
whether a resource, a patch's `path`, a `patchesStrategicMerge` entry, a generator's `files`,
`envs` or `env`, or a `generators`, `transformers` or `validators` entry that is no inline object;
an entry that matches no object, or two, as above; two objects of one id, whether two manifests,
two documents of one file, a base and its overlay, or a `namespace` that gives them one; a
`patchesStrategicMerge` list whose entries hold no patch between them; a ConfigMap or Secret
generator entry with no `name`, or an empty one; a
directory path with a name that holds `..` and is no `..`; a directory with no kustomization file,
or with two; a `Component` under `resources`, or any other kind or a file under `components`; a
manifest, env file or kustomization file whose links lead out of its kustomization file's
directory, which kustomize's default load restrictor refuses; a generator that sets the key twice,
that makes a ConfigMap again with no `merge` or `replace`, or that matches two; two bases that
make one ConfigMap, or two routes that bring the objects of one file into the build with the
same names and namespace, which kustomize refuses as an id it holds already (on routes that give
them other namespaces a cluster scoped object still clashes: errata refuses it where it reads the
object, and else no value is literal);
a namespace a file sets over objects of one file that reached the build on routes with other
namespaces, which gives them one id, as kustomize's NamespaceTransformer refuses it (when a step
errata does not read may have renamed them, the values are not literal instead); a kustomization
file that states nothing but its `apiVersion` and `kind`, which kustomize refuses as empty; a
`kind` other than `Kustomization` or `Component`; an `apiVersion` other than
`kustomize.config.k8s.io/v1beta1` for a `Kustomization` or `kustomize.config.k8s.io/v1alpha1` for
a `Component`;
a `helmChartInflationGenerator` under a `helmCharts` read, which errata does not read;
a ConfigMap generator whose `name`, `namespace` or `behavior` a template
computes or YAML retypes; an env file line that is not UTF-8, holds a carriage return before its
end, or whose key is no environment variable name; a literal that is not `KEY=VALUE`; and a field
written in a shape kustomize refuses, as above. An env file line of 65536 bytes or
more is refused too: kustomize drops it and every line after it, and errata refuses rather than
read less. A file that does not parse, or holds more than one document, is refused. The files of
one read hold at most `max_bytes` in all, and the manifests and patches it reads hold at most
`max_bytes` and 10000 files of their own; one past that is not read, and its objects are ones errata
cannot know, lead to one another at most 64 deep, and are followed
along at most 1048576 steps, where each file on each route, each object a file's transformers run
over, and each `images` entry run over each object is a step.

### `systemd`

`systemd` returns the values of a key in a section of a systemd unit, read as systemd 257
reads it, with the drop-ins the repository holds for the unit applied in systemd's order. With
`variable`, `key` is `Environment`, and the values are those the unit's assignments give the
variable. A Podman Quadlet file (`.container`, `.volume`, `.network`, `.kube`, `.image`,
`.pod`, `.build`) is read with Podman 5.4.0's grammar, which differs in the ways
[Quadlet files](#quadlet-files) lists below.

```yaml
extract:
  port:    {systemd: {file: deploy/api.service, section: Service, key: Environment, variable: PORT}}
  command: {systemd: {file: deploy/api.service, section: Service, key: ExecStart}}
  image:   {systemd: {file: deploy/web.container, section: Container, key: Image}}
  every:   {systemd: {file: deploy/backup.timer, section: Timer, key: OnCalendar}}
  vars:    {systemd: {file: deploy/api.vars, variable: PORT}}
```

The file's name says what it is: a unit of a type systemd reads (`.service`, `.socket`,
`.device`, `.mount`, `.automount`, `.swap`, `.target`, `.path`, `.timer`, `.slice`, `.scope`),
a Quadlet file, or a drop-in, a `.conf` file in a directory such as `api.service.d` or
`service.d`. A `.network` file is Quadlet's, but one directly in a directory named `network`, as
in `/etc/systemd/network`, and not below `containers/systemd`, is systemd-networkd's, read with
systemd's grammar: networkd reads no subdirectory, and Quadlet reads every directory below its
own. A unit and a Quadlet file need `section` and `key`. Any other file is an
environment file, as `EnvironmentFile=` names one, and takes `variable` alone. A template file
is read as the file it renders, as [`ini`](#ini) says.

The unit file is read as systemd's own parser reads it:

- A line ends at `\n`, `\r` or NUL, and so does a run of them in which none repeats, so `\r\n`
  and `\n\r` each end one line. errata numbers lines as it numbers every file's, so a value
  after `\n\r` is one line further down than systemd counts it.
- A line whose first character other than a space or a tab is `#` or `;` is a comment, also
  between the lines of a value a `\` continues. A `#` later in a line is part of the value.
- A `\` at the end of a line continues the value on the next, and stands as a space. An empty
  line ends it. The value is at the line its key is on.
- `key=value` splits at the first `=`, and spaces and tabs around both go. A line with no `=`,
  one with nothing before it, and a key before the first section header are ignored, as systemd
  ignores them with a warning.
- A key set more than once gives every value, in order. A key set to nothing drops the values it
  had before in its section, in the unit or a drop-in before, as systemd empties a list such as
  `ExecStart=` or `Environment=`. For a key that holds one value, systemd uses the last.
- Section and key names are compared as written, so case matters. errata returns the keys of
  any section, where systemd ignores a section the unit's type does not read.
- A section header that does not end in `]`, or whose name holds a quote, a `\` or a control
  character, a line that is not UTF-8, and a line of 1 MiB or more, joined lines too, make the
  rule unknown, as systemd refuses to load the unit. systemd's UTF-8 is stricter than most: it
  refuses the noncharacters U+FDD0 to U+FDEF and U+FFFE and U+FFFF of every plane, and errata
  refuses them with it, in a unit, in an environment file and in a `\U` escape.

The drop-ins are the `.conf` files of the unit's drop-in directories beside it, found in git's
index as a glob's files are ([A set of files](#a-set-of-files)), so the repository root must be
in a git repository. For `foo-bar@x.service` the directories are, in order, `foo-bar@x.service.d`,
`foo-bar@.service.d`, `foo-.service.d`, `foo-@x.service.d`, `foo-@.service.d` and
`service.d`: the unit's own, its template's, those of each prefix of the name up to a dash, from
the longest, each with the template's after it, and the type's. Their files
are applied in the order of their names, byte by byte, and a name in two directories is read
from the first. A name that starts with `.` and a file that does not end in `.conf` are not read.
A template is read as the drop-in it renders: `10-env.conf.j2` beside the unit is found as
`10-env.conf`, and masks a `10-env.conf` in a directory after it.
A drop-in named as `file` is read alone. `max_bytes` is what the unit and its drop-ins hold in
all. errata finds drop-ins only beside the unit: systemd also reads `/etc`, `/run` and
`/usr/lib`, which a repository does not hold. A unit name of 256 bytes or more makes the rule
unknown, as systemd refuses it. A drop-in masked as systemd masks one, a symlink to
`/dev/null`, is a link that leads out of the repository, and makes the rule unknown as any such
link does; an empty drop-in reads as one that sets nothing.

A value systemd changes before it uses it is returned as written and marked not literal (see
[Values a file only computes](#values-a-file-only-computes)): a value with a specifier, such as
`%i`, `%h` or `%%`, and a value of a key that starts with `Exec` that holds a `$`, since systemd
expands `$PORT` and `${PORT}` from the environment.

`variable` splits each `Environment=` of the section into assignments as systemd does: words
are separated by spaces, a `"` or `'` quotes up to the next of the same, and `\` reads one C
escape such as `\n`, `\x41` or `\u00e9`. A word that is not `NAME=value` with a name of letters,
digits and `_` is ignored. A word systemd cannot read, such as one with an open quote or `\q`,
ends the line: the words before it count, those after it do not. A word with a specifier is not
literal. In a unit systemd runs, each `EnvironmentFile=` of the section that no reset dropped
makes every value of the variable not literal: systemd reads that file after `Environment=`, and
errata does not read a file outside the repository, even one a `-` marks as optional, since it
overrides the unit when it is there. A Quadlet `[Container]` is the other way round, as
[Quadlet files](#quadlet-files) says. `UnsetEnvironment=` of the section, which systemd applies
once every other environment is merged and the last assignment of a name has won, drops every
value of the variable when a word is its name, or its name, `=` and the value it ends with. When
an `EnvironmentFile=` is left, which may set another value, that second word makes the values
not literal instead. A reset of `UnsetEnvironment=` drops the words before it. A `%` in a word's
name, or in the value of a word that names the variable, may expand to a word that unsets it, so
it makes the values not literal; a specifier in the value of a word that names another variable
leaves them literal.

| Unit says | `variable: PORT` gives |
|---|---|
| `Environment=PORT=8080 HOST=a` | `8080` |
| `Environment="PORT=80 81"` | `80 81` |
| `Environment=PORT=8080`, then `Environment=` in a drop-in, then `Environment=PORT=9090` | `9090` |
| `Environment=PORT=%i` | `%i`, not literal |
| `Environment=PORT=8080` and `EnvironmentFile=-/etc/api.env` | `8080`, not literal |
| `Environment=PORT=8080` and `UnsetEnvironment=PORT` | no value |
| `Environment=PORT=1 PORT=2` and `UnsetEnvironment=PORT=2` | no value |
| `Environment=PORT=1 PORT=2` and `UnsetEnvironment=PORT=1` | `1` and `2`: PORT ends as 2 |
| `Environment=PORT=1`, `EnvironmentFile=/etc/a.env` and `UnsetEnvironment=PORT=1` | `1`, not literal |
| `Environment=PORT=1` and `UnsetEnvironment=OTHER=%i` | `1` |

An environment file is read as `EnvironmentFile=` reads one: `#` or `;` starts a comment line,
the value is unquoted, `'...'` or `"..."`, systemd substitutes nothing, and a name with `.` or `-`,
or `export A=1`, is ignored. [`envfile`](#envfile) lists where this differs from compose. A key or
a value that is not UTF-8 makes the rule unknown, as systemd refuses the file.

`Image=` of a Quadlet file gives the image Quadlet uses, one value: the last `Image=`, as
Podman's `Lookup` takes it, with the white space at its end and `"` at either end trimmed. One
that names a `.image` file beside the unit, such as `Image=web.image`, gives that file's
`ImageTag=` when it sets one that is not empty, and its `Image=` otherwise, each the last and
trimmed the same way; one that names a `.build` file gives that file's first `ImageTag=`, as
written. Each file is read with its drop-ins, once. A file that is not there, a `.image` with no
`Image=`, a `.build` with no `ImageTag=`, and a name with a `/`, which Quadlet does not find,
make the rule unknown. Any other `Image=` is the reference, which a rule compares with the image
a chart or a compose file names. A timer's `OnCalendar=` is returned as
written; `calendar_interval` in an [`assert`](#assert) gives its interval.

#### Quadlet files

Podman 5.4.0 reads a Quadlet file and its drop-ins with its own parser (`UnitFile.Parse` in
pkg/systemd/parser/unitfile.go), and errata reads them as it does:

- A line ends at `\n` alone. A `\r` or a NUL is a byte of the line, and white space at both ends
  of a line goes, `\r` with it, as Go's `strings.TrimSpace` takes it.
- An empty line is a comment, so inside a value a `\` continues it does not end the value: the
  line after it is joined.
- A `\` at the end of a line continues the value with no space for it, even after another `\`.
  On the last line it only goes.
- A group (`[Container]`) may hold a quote or a `\`; an empty name, or one with `[` or a control
  character, makes the rule unknown, and so does text other than spaces and tabs after the `]`.
- A line that is no comment, group or `key=value`, and a key before the first group, make the
  rule unknown, as Quadlet refuses to generate a unit from the file.
- No line is too long, and no byte is refused for its UTF-8.

`Environment=` of `[Container]` and of a `.build`'s `[Build]` is split as Podman's
`LookupAllKeyVal` splits it, which differs from systemd: a quote never closed and a `\` at the
end are read; an escape writes a character, so `\xff` is `ÿ`; an empty word, such as `""`, ends
the value and the words after it are dropped; a name is not checked; and an escape Podman does not
read, such as `\q`, drops the whole line. A word with `%` or `$` is not literal, since the value
reaches the command line systemd expands. `[Service]` of a Quadlet file goes to the unit Quadlet
writes, so its `Environment=` is split as systemd splits it. Quadlet passes `[Container]`'s
`EnvironmentFile=` to `podman run` as `--env-file` and its `Environment=` as `--env`, and Podman
sets the file's variables first and `--env` over them, so a value `Environment=` sets stays
literal beside an `EnvironmentFile=`. `[Container]` has no `UnsetEnvironment=`, which Quadlet
refuses, so errata does not read one there. errata applies the drop-ins of a
Quadlet file in systemd's order, which differs from Quadlet's in two ways: Quadlet lists the
directory `foo-@.container.d` before `foo-.container.d` and has no `foo-@x.container.d`, and it
reads a drop-in whose name starts with `.`.

`systemd` is an env reader: [`env`](#env) reads `Environment=` of a `.service`, `.socket`,
`.mount`, `.swap` or Quadlet `.container` with it, and an environment file `readers:` gives it.
errata does not read: a unit in `/etc` or `/usr/lib` that the unit file overrides or is
overridden by, an alias's drop-ins, `PassEnvironment=` and the manager's own environment, which
values systemd's specifiers expand to, and which keys a section of a unit type takes.

### `k8s-env`

`k8s-env` returns the value one environment variable has in each container of the Kubernetes
workloads a manifest holds, from the container's `env:` and `envFrom:`. Each value names the
object and the container it holds for. errata reads the file only: it reads no ConfigMap, Secret
or cluster, and runs neither kubectl nor the kubelet.

```yaml
checks:
  - id: api-port-agrees
    reason: The container listens on the port the Service sends to.
    scope: repo
    extract:
      env:     {k8s-env: {file: deploy/api.yaml, variable: PORT, container: api}}
      service: {yaml: {file: deploy/api.yaml, kind: Service, path: "spec.ports[0].targetPort"}}
    agree: [env, service]
```

The file is a manifest as `kubectl apply -f` reads it: every document of a YAML file, or the one
object of a file whose name ends in `.json`, and each item of a `List`, which is any object whose
`kind` ends in `List` and whose `items` is a sequence, a `List` inside a `List` too. A template
file is read as the file it renders, so `deploy.json.j2` is JSON. errata finds
the pod spec of each object where its kind puts it: `spec` for a Pod, `template.spec` for a
PodTemplate, `spec.jobTemplate.spec.template.spec` for a CronJob, and `spec.template.spec` for
every other kind, a custom resource such as an Argo Rollout among them. It reads the
`containers`, `initContainers` and `ephemeralContainers` there, each by its `name`; `container:`
keeps the containers of that name, in any group, and a file in which no workload holds a container
of that name is unknown, since the rule names a container the file does not have. A container's
origin names its group, as in `Deployment "prod/api" init container "migrate"`: the kind, then the
namespace and the name the object's `metadata` gives, when it gives them. A kind that is not
letters and digits, or is longer than 63 bytes, is written in quotes, as the name is.

Each container gives at most one value, as the kubelet builds its environment: what `envFrom` gives
first, then each `env:` entry in order over it. So:

- the last `env:` entry whose `name` is the variable gives the value, and `envFrom` does not count;
- with no such entry, each `envFrom` source whose `prefix` starts the name, with at least one
  character after it, may give it, and each is a value, not literal, whose text names the source,
  such as `configMapRef api-config`; errata cannot tell which of them holds the key;
- a container with neither gives no value, and a file whose containers give none is no value,
  which `allow_empty` decides.

A value is literal when the entry writes it with `value:`. It is not literal
([Values a file only computes](#values-a-file-only-computes)) when it comes from `valueFrom`,
whose text names the source, such as `secretKeyRef db/password` or `fieldRef metadata.name`, or
when the kubelet would change its text: a `$(NAME)` it expands, or a `$$` it writes as `$`. It is
not literal under a tag errata does not know, as in [`yaml`](#yaml), and neither is a value of an
entry, or of the container `container` names, chosen by a name under such a tag. A node under such
a tag that errata cannot read as objects makes the rule unknown, as in [`k8s`](#k8s): a document
or a `List` item that is no mapping, a `List`'s `items` that are no sequence or hold no item, and an
object with `items` whose kind is under such a tag. So does a workload whose `kind` or `apiVersion`
is under such a tag and that holds containers or volumes at the place of any kind's pod spec, such
as `spec` or `spec.template.spec`: errata cannot tell which kind it is, so it cannot tell whether
they are its pod's. So does a workload whose pod spec, a step to it or a list of containers in it
is under such a tag, such as `spec: !Ref s` in a Deployment, as in [`k8s`](#k8s). An entry with no
`value:`, or a null one, sets the empty string.

kubectl reads YAML as YAML 1.1 does, and the API server takes only a string for an `env:` name or
value. errata refuses what the server would in each `env:` entry of the variable's name, not the
last alone, so the rule is unknown, naming the line: a number such as `value: 8080`, a boolean such
as `true`, a plain `yes`, `no`, `on`, `off`, `y` or `n` in any of YAML 1.1's spellings, which
errata's YAML 1.2 reads as a string, and a mapping or a sequence. Quote it: `value: "8080"`. An
entry that writes a `value` other than the empty string beside a `valueFrom` is refused too, as the
server refuses it. errata does not check the entries of other names. A file that does not parse is
unknown too.

`variable` is a name Kubernetes accepts, any printable ASCII but `=` since Kubernetes 1.34, and
both it and `container` are 1024 bytes at most. Without `container:`, errata reads every
container.

`k8s-env` is an env reader: [`env`](#env) reads a manifest with it when `readers:` gives the file
`k8s-env`, since a manifest has no name of its own. errata does not read: a template that renders a
manifest, such as a Helm chart, until the provider renders it; the variables the kubelet adds for
each Service; the image's own `ENV`; and which keys a ConfigMap or Secret holds.

### `env`

`env` reads one variable in every file a rule lists, so one rule says that every place that sets
it agrees. The rule below holds when the env file, the deploy script, every job of the GitLab CI
file, every job and step of each workflow and every stage of the Jenkinsfile that set `API_PORT`
give one port:

```yaml
checks:
  - id: api-port-agrees
    reason: Every place that sets API_PORT names the port the server listens on.
    scope: repo
    extract:
      port:
        env:
          name: API_PORT
          files: [.env, deploy.sh, .gitlab-ci.yml, .github/workflows/*.yml, Jenkinsfile]
    agree: [port]
```

When the deploy job sets 8081 and a smoke test step 9090, the erratum names each place with the
reader that read it and the job, step or stage the value holds for:

```text
FALSE api-port-agrees (repo)
  why:  Every place that sets API_PORT names the port the server listens on.
  said: agree: the values differ
          "8080" at .env:1 from envfile (port), deploy.sh:2 from shell (port), .gitlab-ci.yml:2 from gitlab-ci job "test" (port), .github/workflows/ci.yml:3 from github-actions job "test" (port), Jenkinsfile:3 from jenkins pipeline (port)
          "8081" at .gitlab-ci.yml:6 from gitlab-ci job "deploy" (port)
          "9090" at .github/workflows/ci.yml:10 from github-actions job "test" step "smoke" (port)
```

A file's name chooses its reader:

| Name | Reader | What it returns |
|---|---|---|
| `.env`, any name that starts with `.env` but `.envrc`, and any name that ends in `.env`, such as `prod.env`; not a code file the [`literal`](#literal) reader reads, such as `.env.d.ts` or `.env.py`; a file directly in `etc/default` and `etc/environment`, but a name that ends in `.sh`, which is `shell`'s, or a template of one there, such as `etc/default/x.sh.j2`, which no reader takes | `envfile` | every value of the key ([`envfile`](#envfile)), in the dialect of [`etc/default` and `etc/environment`](#etcdefault-and-etcenvironment) for those two |
| a name that ends in `.sh`, and `.envrc`, direnv's script | `shell` | every value the script gives the variable ([`shell`](#shell)) |
| `.gitlab-ci.yml`, with its local includes | `gitlab-ci` | the value each job sees, as `job:` would name it ([`gitlab-ci`](#gitlab-ci)) |
| a `.yml` or `.yaml` file directly in `.github/workflows` | `github-actions` | the value each job's steps see from the workflow's and the job's `env:`, and the value of each step whose own `env:` sets the variable ([`github-actions`](#github-actions)) |
| `Jenkinsfile` | `jenkins` | the value the pipeline's top sees, and the value of each stage whose `environment` sets the variable ([`jenkins`](#jenkins)) |
| `Dockerfile`, `Containerfile`, `dockerfile`, either name with a suffix such as `Dockerfile.prod`, or after one such as `api.Dockerfile`; not `Dockerfile.dockerignore`, nor a name ending `.md`, `.orig`, `.rej` or `.bak` | `dockerfile` | the value of each `ENV` and `ARG` that sets the variable, each naming its stage ([`dockerfile`](#dockerfile)) |
| `compose.yaml`, `compose.yml`, `docker-compose.yaml` and `docker-compose.yml` | `compose` | the value each service's container gets, from its `environment:` or else its `env_file:` ([`compose`](#compose)) |
| a unit ending in `.service`, `.socket`, `.mount` or `.swap`, and a Quadlet `.container` | `systemd` | each value `Environment=` gives the variable in the unit's `[Service]`, `[Socket]`, `[Mount]` or `[Swap]`, or the Quadlet's `[Container]`, with the unit's drop-ins applied ([`systemd`](#systemd)) |

A file whose name chooses none is read as a shell script when its first line is a `#!` that names a
shell errata reads, such as `bin/deploy` with `#!/usr/bin/env bash`. Any other file makes the rule
unknown, naming it, until `readers:` gives it a reader by its entry in `files`. `systemd` reads
such a file as `EnvironmentFile=` reads one, and `k8s-env` reads a Kubernetes manifest, which no
name chooses ([`k8s-env`](#k8s-env)):

```yaml
env:
  name: API_PORT
  files: [ci/build.yml, config/app.env, deploy/api.vars, "deploy/k8s/*.yaml"]
  readers: {ci/build.yml: gitlab-ci, config/app.env: envfile, deploy/api.vars: systemd, "deploy/k8s/*.yaml": k8s-env}
```

An entry with `*`, `?` or `[` is a glob. errata matches it against the files git tracks, read from
`.git/index` without running git, a path segment at a time as Go's `path.Match` does: `*` never
crosses a `/`, and a segment `**` matches any number of segments, as in
[A set of files](#a-set-of-files). A file git does not track is not read, nor is a submodule. A glob
that would match a file a sparse checkout leaves out, or a path below a directory it leaves out, makes
the rule unknown, naming the sparse checkout, and so does a file named outright that it leaves out. A glob that matches no file adds no value, so a rule whose `env` finds none is unknown
unless `allow_empty` lists it. A glob needs a git repository to hold the repository root, at its
top or below it ([A root below the top](#a-root-below-the-top)). A
worktree's or a submodule's `.git` file is followed to the git directory it names, and one that
names a directory that is not there, as when a worktree is mounted alone into a container, or one
that is there but is no git directory as git tests it (a `HEAD` file or a symlink into `refs/`, and
`objects` and `refs` directories, in the `commondir` of a worktree), such as an empty mount point,
makes the rule unknown rather than match nothing. So does a `.git` file with more than its `gitdir:`
line. So do a split index (`git update-index --split-index`) and an index that is not a regular
file, a device among them, which is refused before it is opened. On Windows so does an index
with an entry Windows would open as another file than the one git tracks: a path that holds a
backslash, which git writes as part of a name and Windows reads as a separator, so that
`.errata\witness\w\x.yaml` would name a witness's file; a name such as `ERRATA~1`, which
Windows may open as `.errata` by its short name; a colon; or a name Windows keeps for a device,
such as `aux`. git for Windows writes none of them, but an index written on another OS
can hold them. An entry without a glob names one
file, which must exist. A file that two entries name is read once, by the reader one of them gives
it under `readers:`, whichever entry comes first; two readers for one file make the rule unknown,
naming both entries.

Each reader reads its file as its own extractor does and refuses what it refuses, so a value that is
unknown for one job makes the whole rule unknown, and a value a file computes is not literal
([Values a file only computes](#values-a-file-only-computes)): the rule above is unknown when the
Jenkinsfile writes `API_PORT = "${PORT_BASE}1"`, unless `skip_not_literal` lists `port`. A job,
step or stage that sees no value from the files adds none. Some places are no job: a GitLab CI
hidden job (`.base`) counts only through the jobs that extend it, a trigger job gives the values it
passes downstream unless its `trigger:forward:yaml_variables` is `false`, and a GitHub Actions job
that calls a reusable workflow gives none, since neither its `env:` nor the workflow's reaches the
called workflow's steps. A step's own `env:` wins over a `GITHUB_ENV` write before it, as the runner
merges it over the job's environment, so its value is read. A step without one, after a step that
may write `GITHUB_ENV` (the steps `github-actions` with `step:` refuses for), sees what the write
left, so the rule is unknown, whether or not the job sets the variable itself. A Jenkins stage whose
name is not literal and whose environment sets the variable is unknown, since errata cannot name
it.

The name must be a letter or `_` and then letters, digits and `_`, which every reader reads, and
each reader a listed file's name chooses checks it as the rule loads: `GITHUB_TOKEN` does not load
for a workflow. `max_bytes` is the most bytes the listed files hold in all, a GitLab CI file's
includes too, each read to what the files before it left. `files` lists at most 64 entries, and
one extractor reads at most 10000 files, empty ones too, since each costs an open whatever it
holds (see [Limits](#limits)). Dockerfile
`ENV` and `ARG` and Kubernetes `env:` entries join the readers in later releases.

### `image`

`image` returns every container image reference the files a rule lists name, so one rule says
that the Dockerfile, the manifests and the chart's values name one image. With
[`compare: image`](#compare) the rule below holds when they name one repository and one tag, in
any spelling docker reads as one:

```yaml
checks:
  - id: api-image-agrees
    reason: The cluster runs the image the build serves from.
    scope: repo
    extract:
      images:
        image:
          files: [Dockerfile, "deploy/*.yaml", charts/api/values.yaml]
    agree: [images]
    compare: image
```

Each value is the reference as the file writes it, or as the chart's template joins it, and names
the reader that read it and the part of the file it holds for:

```text
FALSE api-image-agrees (repo)
  why:  The cluster runs the image the build serves from.
  said: agree: the image references "nginx:1.27" and "nginx:1.26" name two tags
          "nginx:1.27" (docker.io/library/nginx:1.27) at Dockerfile:2 from dockerfile stage 1 (images)
          "docker.io/library/nginx:1.27" (docker.io/library/nginx:1.27) at deploy/web.yaml:8 from k8s Deployment "web" container "web" (images)
          "nginx:1.26" (docker.io/library/nginx:1.26) at charts/api/values.yaml:2 from helm-values image (images)
```

A file's name chooses its readers, and every reader it chooses reads it, in this order:

| Name | Reader | What it returns |
|---|---|---|
| `Dockerfile`, `Containerfile`, `dockerfile`, either name with a suffix such as `Dockerfile.prod`, or after one such as `api.Dockerfile`; not `Dockerfile.dockerignore`, nor a name ending `.md`, `.orig`, `.rej` or `.bak` | `dockerfile` | the image each stage's `FROM` pulls, with an `ARG`'s default filled in, each naming its stage; none for `FROM scratch` or for a stage `FROM` an earlier stage by its name, in any case ([`dockerfile`](#dockerfile)) |
| `values.yaml` and `values.yml`, and a name that starts with `values-` or `values.` and ends so, such as `values-prod.yaml` | `helm-values` | each image the values name, as the chart's template would write it, each naming the path of keys to it |
| `compose.yaml`, `compose.yml`, `docker-compose.yml` and `docker-compose.yaml`, the names docker compose finds a project's file by | `compose` | the image of every service, active or not, in the project's effective configuration, with the override beside the file merged over it as [`compose`](#compose) reads it, each naming its service; none for a service with no `image:` |
| `.gitlab-ci.yml`, with its local includes | `gitlab-ci` | the `image` and each of the `services` every job runs in, its own after `extends` or the `default:` it inherits, a string or a mapping's `name`, each naming the job and the keyword, such as `job "build" services[0]`; none for a hidden job, a trigger job, a job with no image, or an image written as the empty string, for which the runner takes its own default image ([`gitlab-ci`](#gitlab-ci)) |
| a `.yml` or `.yaml` file in `.github/workflows` | `github-actions` | the `container` and each of the `services` every job runs in, a string or a mapping's `image`, one for each job of the matrix it names, each naming the job and the key, such as `job "test" service "db"`; none for a job that calls a reusable workflow, or for an image written as the empty string, with which GitHub starts no container ([`github-actions`](#github-actions)) |
| a name that ends in `.yaml`, `.yml` or `.json`, once a template suffix comes off | `k8s` | the `image` of every container, init container and ephemeral container of every workload of the manifest, a List's items included, each naming the object and the container ([`k8s`](#k8s)) |

So `charts/api/values.yaml` is read by `helm-values` and by `k8s`, `compose.yaml` by `compose`
and by `k8s`, and a CI file by its reader and by `k8s`; `k8s` finds no workload in any of them and
adds nothing, and nor does a `.yaml` file that
is no manifest. A file whose name chooses none makes the rule unknown, naming it, until `readers:` gives it
a reader by its entry in `files`, and then only that reader reads it:

```yaml
image:
  files: [build/Containerfile.in, "deploy/*.yaml"]
  readers: {build/Containerfile.in: dockerfile, "deploy/*.yaml": k8s}
```

`helm-values` reads the shapes `helm create` writes and charts such as Bitnami's use: a string
under a key named `image`, or one whose name ends in `Image` such as `initImage`, and a mapping
under such a key that holds a `repository` string, which it joins with the `registry` before it, a
`/` between them, and the `tag` after a `:` and the `digest` after an `@`, each when the mapping
writes it. The join is literal only where the charts render that text, so it is not literal in
these cases:

- a mapping with no tag, since `helm create`'s template fills in the chart's `appVersion`;
- a mapping with a digest, since `helm create`'s template drops the digest and Bitnami's drops the
  tag, so the charts render it two ways;
- a mapping with a key the shapes do not know, such as `name`, which a template may join too (the
  shapes know `registry`, `repository`, `tag`, `digest`, `pullPolicy`, `pullSecrets` and
  `debug`);
- a part Helm reads as other text, since Helm reads values as YAML 1.1 and the template prints a
  value in Go's form: a tag or registry that is a number, so `1.10` prints as `1.1` and `1e3` as
  `1000`, and a plain `yes`, `on` or `off`, which Helm reads as a boolean. Quote such a part;
- a value holding a template's `{{`;
- every image of a values file that sets a global registry, an `imageRegistry` under a key named
  `global` at any depth, since Bitnami's charts pull each image from it in place of the image's
  own `registry`.

A chart whose template builds the reference another way is read by these shapes all the same: name
the files whose shapes it reads.

`gitlab-ci` gives an image that names a variable GitLab expands, such as
`$CI_REGISTRY_IMAGE/app:$CI_COMMIT_SHA`, as written, not literal, and `github-actions` one with a
`${{ }}` expression other than the job's matrix, such as `${{ github.repository }}`; each reads
the file as its own extractor does, so what makes that one unknown, a remote include among them,
makes the rule unknown. Steps that run a `docker://` action are not read.

`dockerfile` gives a base image that names a build argument no `ARG` before the first `FROM`
gives a default as written, not literal, since only `--build-arg` sets it. `compose` fills in a
variable the project's `.env` file sets, and gives an image that looks up one it does not set as
written, not literal, since docker compose takes it from its shell; in a project merged from
several files, one such lookup anywhere makes every image not literal, as [`compose`](#compose)
says of every value. A Kubernetes container
whose `image` is null, empty or left out adds nothing, and one whose `image` is a number, a boolean, a
mapping or a sequence makes the rule unknown, since the API server refuses the object. Each reader
reads a template file as its own extractor does, so a value its engine writes is not literal
([Values a file only computes](#values-a-file-only-computes)).

`files` takes globs as [`env`](#env) does, matched against the files git tracks, with the same
limits: at most 64 entries and 10000 files. A file that two entries name is read once, by the
reader one of them gives it, and two readers for it make the rule unknown. `max_bytes` is the most
bytes the listed files hold in all, a file read by two readers counted once, and the references
too; the references are at most 100000. errata reads no image, pulls nothing and runs no Helm or
Kustomize: an image a chart's template or a kustomization's `images:` writes in the rendered
manifest is not read.

### `exists` and `size`

`exists` gives one value, `true` or `false`, so a rule can say that a file stays removed, or that
one is there:

```yaml
checks:
  - id: secret-generators-stay-removed
    reason: >
      The key files are gitignored, so with the generators Argo cannot render the app. A re-vendor
      of upstream restores them.
    scope: repo
    extract:
      app: {exists: {file: infra/argocd/applications/wazuh.yaml}}
      generator: {regex: {file: infra/wazuh/upstream/kustomization.yml, pattern: '^(secretGenerator):'}}
    allow_empty: [generator]
    assert: (app[0] == 'true') == (size(generator) == 0)
```

A missing file is the value `false`, not an unknown. Every other extractor is unknown for a file
that is not there, because it was asked for a value inside the file; `exists` was asked whether
the file is there, and "no" is that answer
([ADR 0006](adr/0006-a-missing-file-is-a-value-for-exists.md)). What `exists` cannot decide
still makes the rule unknown.

| At the name | `exists` | `size` |
|---|---|---|
| a regular file, readable or not | `true` | its size |
| nothing, or a name below a regular file, such as `f/x` | `false` | unknown |
| a directory | unknown | unknown |
| a symlink that ends at a file inside the repository | `true` | the size of the file it ends at |
| a symlink that ends at a directory | unknown | unknown |
| a symlink that dangles inside the repository | `false` | unknown |
| a symlink that leads outside the repository, whether or not its target exists | unknown | unknown |
| a loop of symlinks, a FIFO, a socket or a device | unknown | unknown |
| a name below a directory errata cannot open, to read it and search it | unknown | unknown |
| a root that is not there, or is no directory | unknown | unknown |
| nothing, where a sparse checkout leaves the file out, or a directory above it | unknown | unknown |
| nothing, where git's index, which says whether a sparse checkout leaves the file out, cannot be read | unknown | unknown |
| nothing, where `GIT_DIR` or `GIT_WORK_TREE` is set and no `.git` holds the root or a directory above it | unknown | unknown |

`file` is read as for any extractor: relative to the root, its `..` resolved by name before any
symlink, and its symlinks followed as the operating system follows them, with the same refusal of
a link that leads out. errata looks at nothing outside the repository, so a link out is unknown
even when its target is missing. Both kinds look at the file with `lstat` once its links are
followed, and open no file, so a FIFO does not hang the run and a device is not acted on. The
`lstat` goes through Go's `os.Root`, which opens each directory on the way, so a file below a
directory errata may search but not read (mode 0111) is unknown. A directory at the name is
unknown: a rule that a file is there is about a file, and a directory is no file, while a rule
that a file stays removed is about what reads that name, and kustomize, for one, reads a
directory in a file's place. A file is what the working tree holds, tracked by git or not, as for
every extractor. On a file system that ignores case, as macOS and Windows set theirs up by
default, `exists: {file: Values.yaml}` is `true` when `values.yaml` is there, where a Linux CI
job finds nothing; every reader reads such a name the same way.

`size` is the byte count `lstat` gives once the links are followed, as `wc -c` counts it. It has
no limit, since nothing is read, and so takes no `max_bytes`. `size(bytes(...))` over a regex
capture of the whole file counts differently: the regex reads a CRLF line end as LF, so a file
of CRLF lines counts one byte fewer for each line, and a file over `max_bytes` is unknown.
Compare the value as a number with `int()`:

```yaml
    extract:
      notes: {size: {file: CLAUDE.md}}
    assert: int(notes[0]) <= 7000
```

Each value is at the file as `file` wrote it, at no line, so a message names the file alone, and
a SARIF result has no region. A SARIF result that blames an `exists` value of `false` is at the
check in the config, since code scanning cannot show a file that is not there; its message names
the path, and so does a related location that holds such a value, which places nothing.

A `file` with `*`, `?` or `[` does not load. A `files:` entry with one is a glob, and `exists`
would look for a file of that very name, find none, and say `false`, so a rule that files stay
removed would hold whatever the glob matched. `exists` and `size` take no `files:`. A file whose
name holds one of these characters, such as `app/[slug]/page.tsx`, cannot be named yet.

#### `exists` of the paths another extractor reads

`exists: {paths: <name>}` takes, in place of `file`, the name of another extractor of the rule,
and looks at each path that extractor's values name. It gives one value for each, `true` or
`false`, at the file and line of the value that names the path, so a missing path is reported
where the file names it. The key is `paths` because the named extractor's values are read as
paths, as `file` is read as one. The rule runs that extractor first, as it runs the one a regex
pattern references with `(?{name})` (see [`regex`](#regex)), and a name that extract does not
declare, or two extractors that read each other, does not load.

Every Argo CD Application's `valueFiles` entries must be files of the repository. The
[`gitops`](#gitops) field `value_files` gives each entry as a path from the root, placed as Argo
CD resolves it, so `exists` reads it from the root:

```yaml
    extract:
      refs: {gitops: {files: ['infra/argocd/applications/*.yaml'], object: {kind: Application}, field: value_files}}
      present: {exists: {paths: refs}}
    assert: present.all(p, p == 'true')
```

A values file renamed without its Application is then an erratum at the line of its entry:

```
FALSE value-files-exist (repo)
          the all is false for 1 of the 5 values of present:
          present[4] = "false" at infra/argocd/applications/web.yaml:13
```

An entry in a chart, in another repository, or behind a URL is not literal there, so the rule is
unknown, never false, unless `skip_not_literal` lists `refs`. The paths are from the root, so read
them with the default `relative_to: root`: an exists of paths with `relative_to: file` over
`value_files` does not load.

| Key | Default | Meaning |
|---|---|---|
| `paths` | required | the extractor whose values are the paths |
| `relative_to` | `root` | `root` reads each path from the repository root; `file` reads it from the directory of the file that names it, as kustomize reads `../base` in a kustomization |
| `type` | `file` | `file` counts a regular file as there and leaves a directory unknown, as `exists` on a `file` does; `any` counts a directory as there too, for a kustomization's `resources` entry that names one |

A path is `true` only when the working tree holds it and git tracks it, since a clone holds only
what git tracks. This is how a glob in `files:` reads the repository. A file that `file:` or a
`files:` entry names outright is read from the working tree whether git tracks it or not, but the
paths here come from the repository's own files, as a glob's matches do, and the claim is about
what a clone holds. A file the working tree holds that git does not track, whether untracked or
ignored, is unknown, never `true`. So is a symlink on the way that git does not track, and with
`type: any` a directory below which git tracks no file. A path where nothing is stays `false`.
Telling whether git tracks a file needs a git repository at or above the root, so outside one
every path that is there is unknown. errata reads a path cleaned, as kustomize and Argo CD join
and clean it, so `a.yaml/`, `a.yaml/.` and `a.yaml/x/..` all name the file `a.yaml`.

What `exists` cannot decide for a path gives that path no value and makes the rule unknown. The
message names each such path at its location, up to five and then a count. The paths it decided
keep their values. Unknown, never `false`, are:

- an empty path;
- an absolute path, since errata looks at nothing outside the repository;
- a URL, a scheme and `://` such as `https://`, for the same reason. kustomize's remote form
  without a scheme, `github.com/org/repo/dir`, is read as a path, as kustomize first reads it,
  and is `false` where the repository holds no such path;
- a path that holds `*`, `?` or `[`, which errata reads as a glob and not as a name;
- a path that leaves the repository, from the root or, with `relative_to: file`, from the naming
  file's directory, such as `../../../shared` in `infra/overlay/kustomization.yaml`;
- with `relative_to: file`, a value at no file of the repository, such as a live object's;
- a value handed over whole (`as: record` or `as: map`), which is no path;
- everything the table above makes unknown for a `file`.

The named extractor decides its own values as any extractor does. A not literal path, such as a
`{{ }}` value of a template, makes the rule unknown, unless `skip_not_literal` lists that
extractor, which leaves the value out, so no path is looked up for it. An extractor that fails
makes the rule unknown. One that finds no value makes the rule unknown unless `allow_empty` lists
it; when it does, `exists` has no path to look up and finds no value either, and the rule is
unknown unless `allow_empty` lists the `exists` extractor too. An empty list never reads as a
pass by default.

`errata list` writes `relative_to` and `type` out when the rule leaves them out. `size` takes no
`paths`.

## Plugins

A plugin is an executable, `errata-ext-<name>`, that provides the extractor kind whose key is
`<name>`. Once `errata.lock` pins it, an entry such as `csv:` under `extract:` is the plugin's,
written as any other kind's, with `file` or `files`, `max_bytes` and the fields the plugin
declares. errata decodes it as strictly as a built in kind's entry: a key the plugin does not
declare, a key in another case, a field of the wrong type and a string YAML 1.1 reads as another
type do not load. A map field reaches the plugin in the order the config writes its keys.
[The plugin protocol](plugin-protocol.md) is how errata speaks to one.

A plugin that speaks protocol 3 may name, for each entry, the files its tool searches for its
configuration, such as ruff's `.ruff.toml`, `ruff.toml` and `pyproject.toml` in a directory and
each one above it ([Protocol 3](plugin-protocol.md#protocol-3)). errata then reads each of those
files that exists, with the checks an entry's file gets, and sends it beside the files the entry
names, so the plugin reads the file the tool reads whatever `file` or `files` say. Such an entry
may leave out `file` and `files`. The walk upward stops at the root, and errata never reads a file
above it; a plugin whose tool stops sooner, at a `.git` or a `.hg`, says so and errata stops there
too. A search whose start directory is not there, or is reached through a symlink, does not run.
Nor does any search when the absolute path of the repository's root, as given or with its links
resolved, holds `{`, `}`, `[`, `]`, `,` or `\`, as a checkout in `~/src/{a,b}/repo` or
`~/src/[x]/repo` does, and as `~/work/repo` does when it is a link to one of them. A relative root
is joined to the working directory as `$PWD` names it, the name a shell and Emacs build paths
from, and is judged with its links resolved too. EditorConfig's core-py and core-js build a
section's glob from the absolute path of its file, so there they match other sections than the
plugin, which sees only paths inside the repository: core-py gives `space` where the plugin would
give `tab`. errata cannot tell which tools read the path this way, so the rule of every entry that
searches is unknown there, and the message names the byte and the path that holds it. errata
cannot know every name a directory has: a root given by its clean real path is searched even when
a link or a mount named `{a,b}` gives it another name, and an editor that opens a file by that
name may read other settings than the plugin.
A search may also match names made from the entry's `file`, such as MSBuild's `App.csproj.user`
and `obj/App.csproj.*.props` for `file: src/App/App.csproj`, in any case
([Patterns](plugin-protocol.md#patterns)); errata lists the directories they need and sends every
file that matches, or makes the rule unknown where it cannot list one whole, such as in a sparse
checkout that leaves out a matching name.
An entry that declares no search reads as anywhere else. The `csv` and `hcl` plugins read only the files their entry names and declare no search.

A run starts a plugin it finds installed and never fetches one. `errata plugin install` fetches
it, writes the lock and the cache, and with `--vendor` the vendored directory. [Where a plugin
comes from](#where-a-plugin-comes-from) says what it fetches and what it checks, and [the
command's reference](cli.md#errata-plugin-install) gives its flags.

### Where a plugin comes from

errata installs a plugin by name from errata's own GitHub releases, and from nowhere else.
`errata plugin install csv` downloads `errata-ext-csv` for your system, checks it against the
checksums file published with its release, and writes its version and the sha256 of every
platform's build into [`errata.lock`](#erratalock). Commit the lock. Every run checks the
plugin's file against the lock before it starts it. In CI, run `errata
plugin install` first, or commit the plugins with `errata plugin install --vendor`.

The checksums file comes from the same release page as errata itself, so it proves what that page
published, as `sha256sum -c checksums.txt` does for errata's download. errata's releases carry no
signature. Once a version is in the lock, a release or a mirror that later serves other bytes is
refused.

A plugin's releases are on errata's releases page, tagged `errata-ext-<name>/v<version>`, such as
`errata-ext-csv/v0.1.0`, and never marked as the latest release. Each holds the plugin's
executable for every platform errata ships for, `errata-ext-<name>_<os>_<arch>` (`.exe` on
Windows), and the checksums file `errata-ext-<name>_checksums.txt`. A plugin that links code under
another licence, such as `hcl`, also carries that code's notices, `errata-ext-<name>_NOTICES.txt`.
A mirror holds the same files in a directory named by the tag, such as `errata-ext-csv/v0.1.0/`.

Set `ERRATA_PLUGIN_SOURCE` to install from a mirror of the releases. A mirror installs any version
the lock already pins, and the pin checks what it serves. errata refuses a version the lock does
not pin yet through a mirror, since the mirror would also serve the checksums file and so choose
what is pinned. Pin each version once from GitHub and commit the lock, or, on a network that
cannot reach GitHub, pass `--trust-source` to trust the mirror as errata trusts GitHub.

A plugin from elsewhere is installed from a file, `errata plugin install --file
./errata-ext-name`, or from a URL with the sha256 you give, `errata plugin install --url <url>
--sha256 <sum>`, which errata checks before it keeps the file. Its lock entry says where it came
from; errata vouches only that the bytes match your sum.

### `errata.lock`

`errata.lock`, at the top of the repository beside `.errata/`, pins every plugin the repository
uses. A line pins one build. The file's place and its one line for each build are the owner's
choices, made with ADR 0021's layout of the vendored directory:

```text
# name  version  platform     checksum of the executable
csv     0.1.0    linux/amd64  sha256:3b4c...e1f0
csv     0.1.0    darwin/arm64 sha256:91aa...07c2
toml2   1.2.0    linux/amd64  sha256:5d6e...a9b8 source=file
ini2    0.3.0    linux/amd64  sha256:0c1d...44f5 source=url:https://x.example/ini2_linux_amd64
ini2    0.3.0    darwin/arm64 sha256:7e2a...19c0 source=url:https://x.example/ini2_darwin_arm64
kubernetes 0.1.0 linux/amd64 sha256:a41f...6d2e env=KUBECONFIG,HOME
baremetal 0.1.0 linux/amd64 sha256:6b0e...d31a env=HOME,SSH_AUTH_SOCK
baremetal sudo /etc/shadow
```

Fields are separated by spaces or tabs. The name is 1 to 64 lower case letters, digits, `_` and
`-`, starting with a letter, and is not the key of a built in kind. The version is the release's,
in [semantic versioning](https://semver.org) with no `v`, such as `0.1.0` or `1.2.0-rc.1`. The
platform is one of the six errata ships for, as Go names them: `linux`, `darwin` or `windows`,
then `/amd64` or `/arm64`. The checksum is the sha256 of the bare executable, in 64 lower case hex
digits. The fifth field records where the build came from: none for a release of errata's
repository (tagged `errata-ext-<name>/v<version>`), `source=file` for a file the user installed,
on one platform only, and `source=url:<url>` for a download the user gave the sum of, one https
URL with no user name or password for each platform. A mirror is not recorded. The last field,
`env=` and names joined by commas, records the variables of errata's environment a
[provider](#scopes)'s read and predict requests get, as the describe reply of that platform's
build named them; a build that names none has no such field. Every line of one name gives the
same version and the same kind of source, and no platform twice; each line has its own env, since
a plugin may name `USERPROFILE` on Windows where it names `HOME` elsewhere. errata 0.5 and earlier
read a line with an env field as malformed and fail to load the config, so a team whose lock pins
a provider runs this release or later everywhere it reads the lock. A line that starts
with `#` and a blank line are skipped. Any other line errata cannot read makes the config fail to
load, naming the line, and so does a file over 1 MiB. A repository with no `errata.lock` uses no
plugin.

`errata plugin install` records a provider's env field from the build it describes, the one for
the platform it runs on, and prints the names, with those its last pin did not record, so a
release that asks for another variable changes the lock and its review shows it. Another
platform's line keeps its env while it pins the same build, so an install on each OS records that
OS's names; a build the lock did not pin before gets this platform's names. A run refuses a
provider whose build names a variable its platform's field does not hold, naming the variable and
the install that records it.

A line of three fields, the plugin's name, `sudo` and an absolute path written clean, records a
path the plugin's read requests may read as root, which the plugin declares in its reply to the
[spec request](plugin-protocol.md#the-spec-request), as [`baremetal`](#the-baremetal-plugin) does
for an entry with `sudo: true` beside `file`. A line whose third field is a program's name, with no
`/`, records a command instead, the program and its arguments, which the read runs through
`sudo -n -u root`, as `baremetal` does for `nftables`, `sshd` and `audit`: `baremetal sudo nft -j list table inet
crowdsec`. It has at least one argument, each of letters, digits and `._/+@-`, and its program is
neither `sudo` nor `sudoedit`, since a sudoers line grants a program named without arguments with
any. `sudo: true` beside those keys needs errata 0.8: errata 0.7 refuses the spec reply that declares
the command, saying that its path is not absolute, and refuses the whole lock over such a line,
saying that a sudo line holds one path. Such a line follows the lines that pin the
plugin, and names each path once. The paths belong to the config, not to a build, so they hold
for every platform and version, and `errata plugin install` keeps them as they were.
`errata plugin sudo` writes them from the config: it loads the config as a run does, asks each
provider plugin which paths its entries read as root (the [spec
request](plugin-protocol.md#the-spec-request)), adds each path a plugin declares, drops each path
none declares any longer, and prints both. The plugins must be installed for it, and a plugin
errata cannot ask, such as one of protocol 2 or 3, makes it fail. Given
`--config` more than once, it records the paths of all those configs together. A run
refuses an entry whose plugin declared a root path the lock does not record for it, before
the read starts, naming the path and `errata plugin sudo`, and the rule is unknown. So a config
change that widens what a host reads as root changes the lock too, and the lock's review shows it
(owner, 2026-12-05). `errata plugin install` never records them, so a CI job that installs the
plugins before a run cannot widen them in its own checkout. `baremetal` takes `sudo` as a bool, and refuses one beside no `file` when the config loads, so a
run and `errata plugin sudo` both fail on it. A path holds
none of the characters sudoers reads as syntax in a command's arguments, `,` `:` `#` `\` `*` `?`
`[` `]`, so no lock line stands for a sudoers line that grants more than the path.

CI runs `errata plugin install`, then `errata plugin sudo --check` beside `errata check`, with
the same `--config` flags, since the check asks the installed plugins. It
changes nothing, and exits 1 naming each path an entry reads as root that the lock does not
record, and each the lock records that no entry reads. So a lock that has drifted from the config
in either direction fails the pipeline: a path dropped from the config cannot stay in the lock and
come back later with no change to it (owner, 2026-12-07).

The lock records paths, not hosts. A change that adds a host reading a path the lock records
already reads that path as root on the new host with no change to the lock; the new host's
sudoers rule is then the only gate, and the review of the config change must catch it.

`errata plugin install` rewrites the file in the form above, one line for each build in the
order of the platforms, then the plugin's `sudo` lines. It keeps the comment and blank lines at the top of the file, before the
first build, as they were, and drops a comment between builds (owner, 2026-11-20).

### Where errata looks for a plugin

errata looks in one directory, never on `PATH`:

- the repository's vendored directory, `.errata/plugins`, when the repository has one;
- else errata's cache: `errata/plugins` in the user's cache directory, which is
  `$XDG_CACHE_HOME` or `~/.cache` on Linux, `~/Library/Caches` on macOS and `%LocalAppData%` on
  Windows.

Since a run looks in `.errata/plugins` alone once it is there, `errata plugin install` vendors
what it installs into it, as `--vendor` does, whenever the repository has it, and says so (owner,
2026-11-20). A build missing from it is reported with `errata plugin install --vendor` to run.

Below it a build is at `<name>/<version>/<os>_<arch>/<sha256>/errata-ext-<name>`, with `.exe` on
Windows, so the vendored directory is a copy of the part of a cache the repository needs. This
layout is the owner's choice (ADR 0021). The
path holds the checksum, so two repositories that pin different builds of one version never share
a file, and a build's file is written once and never changed.

### How a plugin runs

Before a plugin's first request in a run, errata checks its build once. A build that is not there
makes every rule with an entry of its kind unknown, naming the plugin and the path errata looked
at. So does a build that is not a regular file (a symbolic link is refused, wherever it points),
a build below a symbolic link anywhere from the repository's root, or the user's cache directory,
down, a lock that pins no build for the platform errata runs on, and a build whose sha256 is not
the lock's, with both sums named. errata does not start any of these. Such a rule still loads,
and since errata cannot ask the plugin which extractors it reads, no extractor of the rule is
refused as unused.

Each request starts the plugin once, in an empty directory of its own, with an environment that
holds only `GOMAXPROCS`, `GOMEMLIMIT` and `GOGC` when errata has them, and `SYSTEMROOT` on
Windows. A CI job's tokens, `HOME` and `PATH` do not reach it. A provider's read and predict
requests also get the variables its line's `env=` field records ([`errata.lock`](#erratalock)).
The plugin protocol's
[bounds](plugin-protocol.md#bounds) stop it: 10 s for describe and build, 30 s for an extract, a
bound on stdout for each request, and 1 MiB of stderr, whose last 256 bytes a message quotes.

A plugin that fails to describe itself, or that speaks no protocol version errata speaks, makes
every rule with an entry of its kind unknown. A reply errata refuses is quoted with the end of the
plugin's stderr, whatever its exit status. An interrupt while the config loads stops the plugins
describing and building, and their rules are unknown with a message that starts `cancelled:`. errata sends a plugin's entries in one build request
when the config loads; an entry the plugin refuses makes the config fail to load, with the
plugin's message quoted. A rule is unknown when its plugin fails an extract or replies with values
the protocol does not allow. errata counts each value's text toward `max_bytes`, as it does for a
built in kind, and for a plugin the key and the condition too.

### A plugin that reads a render

A plugin that speaks protocol 5 and reads Kubernetes objects says so
([Protocol 5](plugin-protocol.md#protocol-5)), as the [`istio`](#the-istio-plugin) and
[`prometheus`](#the-prometheus-and-alertmanager-plugins) plugins do. An entry of its kind may then
hold `render`, and the plugin reads what a provider renders from a Helm chart or a kustomization
in place of the files as committed, so its answers across objects hold on what the reconciler
applies ([ADR
0036](adr/0036-a-plugin-reads-a-providers-render-as-files-under-the-paths-the-objects-came-from.md)):

```yaml
extract:
  named:
    istio:
      files: ["mesh/**", deploy/prod.yaml]
      render: {provider: kubernetes, dir: mesh, settings: {release: shop, namespace: shop, values: deploy/prod.yaml}}
      names: route_subsets
```

| Key | Type | What it does |
|---|---|---|
| `render` | mapping | `provider`, `dir` and `settings`, as for [`rendered`](#rendered): the plugin that renders, the chart's or the kustomization's directory, and the provider's settings |
| `files`, `max_bytes` | list, required; number | every file the render may read, with the checks of a `rendered` entry's `files` (`file` is refused), and the most bytes they hold together; the objects the render returns are held to `max_bytes` too |

errata reads `files`, sends them to the provider's render, and sends the plugin the objects it
returns, each under the path of the template or the resource it came from. A value is at that
file's line 0, as a [`rendered`](#rendered) value is, so a message names the file and no line:
`"shop/reviews.shop.svc.cluster.local subset v3" at mesh/templates/vs.yaml`. The entry's label
is the plugin's with `, rendered` after it, such as `istio, rendered`. A value a values file sets is literal, since the reconciler applies what the
chart computes from it. It is not literal where the plugin marks it, where the provider marks its
object as one it cannot vouch for, or marks any path of it (a plugin's value names no path of the
object), and where Flux substitutes a variable it holds, as for
`rendered`. A render that fails, one that needs the network, such as a remote base or a chart
dependency that is not vendored, a provider that does not render and one that is not installed make
the rule unknown, never true or false. Globs that match no file render nothing, and a render that
returns no object, such as a chart whose values turn every template off, returns no value; in both
the plugin is not started, so `allow_empty` decides. errata renders once for each extract of each
entry and keeps no render between them. `render` is errata's key only for a plugin that reads
rendered objects; under any other kind it is the plugin's field, or a key the kind does not take. A
release of `istio` or `prometheus` that speaks protocol 1 alone refuses it the same way,
`istio.render: the kind takes no such key`; install a release that speaks 5. An entry whose plugin
searches for its tool's files may not name a render.

### The `autotools` plugin

`errata-ext-autotools` provides the kind `autotools`, which reads an argument of each call of an
autoconf, automake or pkg-config macro in a `configure.ac`: the version `AC_INIT` names, the files
`AC_CONFIG_FILES` lists, the modules `PKG_CHECK_MODULES` asks pkg-config for. It reads the file
with a scanner of m4's syntax as autoconf sets it up, with `[` and `]` as quotes and `#` starting a
comment, and runs no m4. It was checked against autoconf 2.69 and 2.72, automake 1.17 and
pkgconf's `pkg.m4`. A value m4 could change is not literal, and a file m4 would read otherwise
than the scanner does is refused.

```yaml
extract:
  version:
    autotools: {file: configure.ac, macro: AC_INIT, argument: version}
  glib:
    autotools: {file: configure.ac, macro: PKG_CHECK_MODULES, argument: modules, module: glib-2.0}
```

Only text with no letter in it is literal, so a version made of digits and dots, such as
`AC_INIT`'s `[1.2.3]` or `PKG_PROG_PKG_CONFIG`'s `[0.29]`, is the value most configure.ac files
give literally. An entry with `module` gives a literal value only when the module's name has no
letter in it, so in practice never: a real list such as `[glib-2.0 >= 2.56]` gives the list as
written, not literal, and a rule cannot compare it. The glib entry above shows the module as the
file writes it (see the list of names below).

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind |
| `macro` | string, required | the macro whose calls the entry reads, one of the table below |
| `argument` | string | the argument of each call, by the name the table gives it; required for a macro with more than one |
| `module` | string | for a module list only: the module whose version each comparison names is the value |

| Macro | Arguments | Values |
|---|---|---|
| `AC_INIT` | `package`, `version`, `bug-report`, `tarname`, `url` | the argument |
| `AC_PREREQ`, `PKG_PREREQ`, `PKG_PROG_PKG_CONFIG` | `version` | the argument |
| `AC_CONFIG_SRCDIR` | `file` | the argument |
| `AC_CONFIG_AUX_DIR`, `AC_CONFIG_MACRO_DIR`, `AC_CONFIG_LIBOBJ_DIR`, `AC_CONFIG_TESTDIR` | `dir` | the argument |
| `AM_INIT_AUTOMAKE` | `options` | each option |
| `AC_CONFIG_FILES`, `AC_CONFIG_HEADERS`, `AC_CONFIG_LINKS` | `files`, `headers`, `links` | each word |
| `AC_CONFIG_MACRO_DIRS`, `AC_CONFIG_SUBDIRS` | `dirs` | each word |
| `PKG_CHECK_EXISTS` | `modules` | each module |
| `PKG_CHECK_MODULES`, `PKG_CHECK_MODULES_STATIC` | `prefix`, `modules` | the argument; each module |

Each value is at the line its text starts on, keyed by the argument's name. m4 takes one level of
quotes off an argument, so `[1.2.3]` and `1.2.3` are both the version `1.2.3`. A list gives a value
for each word, split at blanks and line ends as automake and `m4_foreach_w` split it, each at its
own line. A module list gives each module's name, with its comparison and version as the
condition, such as `>= 2.56`; with `module`, the value is the version each comparison of that
module names, keyed by the module, with the comparison as its condition. A module is written as
pkg-config reads it: its name, then a comparison and a version with blanks around the comparison,
modules apart by blanks or commas. A call that leaves the argument out gives no value; when no call
gives one, the extractor says so, so `allow_empty` decides.

These values are not literal, given as the file writes them, quotes and all; a rule never compares
them:

- a call inside quotes or inside another macro's argument, such as `AS_IF`'s or `m4_ifdef`'s, which
  m4 may expand once, more than once or never, with `inside quotes` or `inside AS_IF` as its
  condition;
- an argument that holds any byte but a digit or one of `.`, `-`, `+`, `/`, `:`, `=` and `,`, with
  blanks between the words of a list, and `<`, `>` and `~` in a module list too: `[1.2.3]` and
  `[3.0 >= 2]` are literal, and `[hello]`, `[1.0rc1]`, `[1_0]`, `[Makefile]`, `[1(0]`, `[1 2]` as a
  version and `[~/1]` as a file are not. A letter or `_` starts a name, quoted or not: a macro defined
  in `aclocal.m4`, `acinclude.m4` or a file of `m4/`, which errata does not read, may have any
  name, and autoconf and the configure script read the arguments again, so
  `AC_CONFIG_FILES([hello])` makes the file a definition of `hello` names. `@` can make a
  quadrigraph such as `@<:@`, which autom4te turns into `[`. `AC_INIT` hands its arguments unquoted
  to a later macro, where `(` opens an argument list nothing closes. The configure script writes
  each word of a list between double quotes and `config.status` reads the list through an unquoted
  `for`, so the shell expands `$`, `` ` ``, quotes and `~`, globs `*`, joins lines at `\`, stops on
  `)`, and redirects at `<` and `>`: `config.status` makes `AC_CONFIG_FILES([>2])` the file `2`.
  Some macros write a scalar into the configure script with no quotes, where a blank splits it as
  well: `PKG_PROG_PKG_CONFIG([1 2])` sets the version `1` and runs `2`. pkg.m4 hands a module list
  to pkg-config between double quotes, where `<`, `>` and `~` stay as written. A `#` may start a
  comment and a `[` or `]` is a quote m4 may take off;
- a version of `AC_PREREQ` or `PKG_PREREQ` that is not digits between single dots, since m4 reads
  it: `m4_version_compare` reads `-` and `,` as a dot, computes `1+2`, and stops on `:`, `=` and
  `[.2]`. Its `eval` wraps a field past 2147483647, so `2.4294967365` compares as `2.69` and a
  field is literal only up to 9 digits; and `PKG_CHECK_MODULES`' prefix, which starts the names
  of shell variables;
- every argument of a call one of whose arguments holds a name outside quotes, such as
  `AC_INIT([hello], m4_esyscmd([build-aux/git-version-gen .tarball-version]))`, since what it
  expands to can move the arguments after it;
- every call of the read macro, before it as well as after it, when one call hands m4 text errata
  cannot see, through `esyscmd`, `include` and the like inside its arguments: that text can define
  any macro, and autoconf expands at `AC_OUTPUT` what earlier calls stored, such as the case labels
  of `AC_CONFIG_FILES` that `config.status <file>` reads;
- an `AC_INIT` after the first: autoconf keeps the package and version the first one defines.

So every field that names a package, a file or a directory with a letter in it is not literal:
`AC_INIT`'s `package`, `bug-report`, `tarname` and `url`, a version with letters such as `1.0rc1`,
`AM_INIT_AUTOMAKE`'s options, the files, headers, links, directories and source file, and module
names. A later protocol 3, which reads a committed `aclocal.m4` and `m4/` directory along with
`configure.ac`, could tell which names are macros and make most of them literal again.

Each of these makes the rule unknown, naming the file and the line:

- `changequote`, `changecom`, `changeword` or `changesyntax`, with or without `m4_`, anywhere in
  the file, since m4 then reads the rest of it otherwise;
- `include`, `sinclude`, `esyscmd` or `syscmd`, with or without `m4_`, and `m4_esyscmd_s`, outside
  the read call's arguments, since they hand m4 text errata cannot see;
- a macro that can define, copy, rename or call a macro by a name m4 computes, which would hide a
  definition from errata: any m4sugar macro (`m4_`) but those that define a name as written
  (`m4_define`, `m4_pushdef`, `m4_defun` and their kin) or hand back an argument (`m4_if`,
  `m4_ifdef`, `m4_default` and their kin) and the text inputs above; `AU_ALIAS`, `AS_VAR_PUSHDEF`,
  `AS_VAR_POPDEF`, `AS_FOR`, `AS_TR_SH`, `AS_TR_CPP` and `AC_FOREACH`; a call of an m4 builtin
  autoconf keeps, such as `define`, `defn` or `len`; any macro whose name starts with `_m4_`,
  `_AC_`, `_AS_`, `_AM_`, `_AT_`, `_AU_` or `_PKG_`; and an allowed one or a definer standing
  without `(` after it, as text another macro could call;
- a name m4 can join from quoted pieces, such as `[m4_def][ine]`, when a piece or the joined name
  is one the file defines, an m4 builtin or one in the namespaces below; a name with quotes between
  it and a `(`; a name of more than 16 pieces; a parameter of a macro's body such as `$1` with a
  name, a digit, a `(` or another parameter against it; and text right after a call's `)` that m4
  reads with what the call expands to, such as a name, a digit or `(`;
- a definition whose name m4 computes, a definition of the read macro itself, of an m4 builtin or
  `dnl`, and of a name starting with `m4_`, `AC_`, `AS_`, `AM_`, `AT_`, `AU_` or `PKG_` or one of
  the internal prefixes above: `AC_INIT` keeps an `AC_PACKAGE_VERSION` the file defines first;
- `dnl(`, an unclosed quote or call, and quotes and calls nested deeper than 100;
- `AM_INIT_AUTOMAKE` with a second argument that is not empty: automake reads that old form as the
  package's name and version, and no options;
- a module list errata cannot split as pkg-config does, such as `glib-2.0>=2.56` written without
  blanks, or a comparison with no module before it or no version after it;
- a CR anywhere, which m4 reads as a blank and errata ends a line at, a NUL byte, and a file that
  is not UTF-8.

Each kind of value was checked against both autoconf versions with `autoconf --trace` and by
running the configure script with `--no-create` and asking it and `config.status` what they read.
For the files, headers and links, `config.status` also ran and created them, and the files it
created were checked against the words.

errata reads `configure.ac` alone. A macro defined in `acinclude.m4`, in a file of `m4/` or in a
macro directory on the system is out of its sight. A name it could define is never literal, as
above, but such a file can also redefine a macro the kind reads, such as `AC_INIT` itself, which
errata cannot tell. `Makefile.am` is not read: it is a Makefile, which a reader of Makefiles would
read.

### The `cron` plugin

`errata-ext-cron` provides the kind `cron`, which reads the schedule of each job in a crontab
file. It reads the file as the three crons in use on Linux read it: Vixie cron 4.1 (`github.com/vixie/cron`; Debian's
cron is its 3.0 with Debian's patches, and cronie forked from it), cronie 1.7 (Fedora, RHEL and
Arch) and busybox crond (Alpine). It parses nothing it cannot read as all of them do, or for a
system crontab, which busybox does not read, as Vixie cron and cronie do. What they read
differently is refused, never guessed.

```yaml
extract:
  backup_schedule:
    cron: {file: deploy/backup.cron, format: user, command: 'backup\.sh'}
  hourly:
    cron: {file: etc/cron.d/maintenance, format: system, command: run-parts}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind |
| `format` | `user` or `system`, required | `user` is a crontab `crontab -e` edits: five time fields, then the command. `system` is `/etc/crontab` and a file of `/etc/cron.d`: the user to run as stands between the fields and the command. Nothing in a line tells the two apart |
| `command` | string | a regular expression (Go's RE2) that the command of a job must match somewhere, as `grep` matches; without it, every job gives a value |

Each value is the schedule as the line writes it: the five fields joined by one space, such as
`*/15 * * * *`, or the macro, such as `@daily` or `@reboot`. It is at the job's line, with the
command the shell runs as its key and, in a system crontab, the user as its condition
(`user=root`). The schedule is text: the assert helper
[`cron_interval`](#assert) turns one into a duration, and refuses `@reboot`, `@monthly` and the
other schedules with no fixed interval. Comments, blank lines and settings such as `MAILTO=ops`
give no value. When `command` matches no job, the extractor finds no value and says so, so
`allow_empty` decides.

A job after a setting of `CRON_TZ` or `RANDOM_DELAY` is not literal, with the setting in its
condition: cronie runs it in that time zone or after that delay, and Vixie cron and busybox ignore
the setting, so the schedule does not say when the job runs. A rule never compares it.

The time fields take numbers, `*`, ranges such as `1-5`, steps after `*` or a range such as `*/15`
or `0-30/10`, lists of these, and in the month and day of week fields three letter names in any
case, such as `jan` or `MON`. Each of these makes the rule unknown, naming the file and the line:

- a value outside its field (minute 0 to 59, hour 0 to 23, day of month 1 to 31, month 1 to 12, day
  of week 0 to 7), a step of 0 or over 99, and a number of more than two digits;
- a step after a single value, `5/15`: busybox reads it as `5`, and cronie, Vixie cron 4.1 and
  Debian's cron refuse it;
- a range that ends before it starts, `22-2`: busybox wraps it round midnight, Vixie cron refuses it;
- cronie's random `~`, a macro other than the eight cron knows or in capitals, fewer than five
  fields, a job with no command or, in a system crontab, no command after the user;
- a `*` after the fields, which cron refuses as a sixth field, and a `-` before them, which cronie
  reads as "do not log" and Vixie cron refuses;
- a command that starts with `-`, which cronie reads as its option `-n` and Vixie cron as `-q`,
  and one that ends with `\`, which busybox joins to the next line and the others do not;
- a CR anywhere, which cron keeps in the line and errata ends the line at, a NUL byte, a file that
  is not UTF-8, a line of more than 998 bytes, which Vixie cron cuts short, and a last line with no
  line end, which Vixie cron and cronie ignore;
- a job the spec selects whose shell command holds `\\`, which Debian's cron hands the shell as `\`
  and cronie, Vixie cron and busybox as written; a job whose command matches only as Debian's cron
  reads it counts as selected.

In a system crontab, a `%` in the command ends it: the shell gets the text before it, with each
`\%` read as `%`, and the rest goes to the command's input, as Vixie cron and cronie do. A `#` in
the command goes to the shell. busybox reads a user crontab otherwise, so in a user crontab these
also make the rule unknown:

- a job the spec selects whose command holds a `%`, which busybox hands the shell as it is, or a
  `#`, where busybox ends the line, or ends with spaces or tabs, which busybox cuts; a job whose
  command matches only as one of the crons reads it counts as selected;
- a job the spec selects whose command after a macro such as `@daily` starts with a vertical tab
  or a form feed, which busybox skips and the others hand the shell;
- a job the spec selects with day of week 7, which busybox does not read as Sunday (write `0` or
  `sun`), or whose days the two read differently. Vixie cron runs a job on the days either day
  field selects, unless one of them starts with `*`, when both must; busybox counts a day field
  that selects every value as unset, and its `*` in the day of month starts at 0, so `*/2` there
  is the odd days for Vixie and the even ones for busybox. `0 0 */2 * *`, `0 0 */2 * mon` and
  `0 0 1 * 0-6` are refused for that;
- any line ending with `\`, a comment too, since busybox joins the next line to it;
- a setting that busybox reads as a job, such as `FOO = 1 2 3 4 5`: busybox reads only `MAILTO=`,
  `SHELL=` and `PATH=` as settings;
- more than 255 lines that are not comments or blank, since busybox drops the lines past 255,
  and more than 30000 bytes of comments and blank lines in a row, past 32768 of which cronie
  drops the whole crontab.

errata reads the file's text and not where it is installed. Debian's cron skips a file of
`/etc/cron.d` whose name holds a dot, such as `backup.cron`, and each cron checks the file's owner
and mode. cronie also takes `RANDOM_DELAY` from crond's own environment, so an install that sets it
there delays every job, though the file sets nothing. Check those where the file is installed.

### The `csv` plugin

`errata-ext-csv` provides the kind `csv`, which reads a cell of a CSV or TSV file. It parses with
Go's `encoding/csv` (RFC 4180): a cell that holds the delimiter, a quote or a line end is quoted,
and a quote inside it is written twice.

```yaml
extract:
  builder_ip:
    csv: {file: data/hosts.csv, column: ip, where: {name: builder}}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind: one file, or a list or glob of files, each read with its own header |
| `column` | string, required | the column whose cell is the value |
| `where` | map | the cells the row must hold, each key a column and each value its text; each row that holds all of them gives a value, so two such rows give two. Without it, every row does |
| `header` | bool, default `true` | the first row names the columns. With `false` the first row is data, and `column` and the keys of `where` name a column by its number from 1, quoted so YAML reads a string: `column: "2"` |
| `dialect` | `csv` or `tsv`, default `csv` | `csv` separates cells with a comma, `tsv` with a tab. Quoting is the same in both, so a `tsv` cell may be quoted, which the IANA TSV format does not allow |
| `delimiter` | one character | a delimiter other than a comma or a tab, such as `";"`. A tab is the `tsv` dialect, so a `dialect` that disagrees with `delimiter` is refused |

Each value is the cell's text, at the line its cell starts on, as errata counts lines; its key is
the column and its condition the `where`. A file whose rows do not parse, such as a row with more
cells than the first, a stray quote or a quote never closed, makes the rule unknown, naming the
file and the line. So do a header that does not name the column or a `where` key, a header that
names one twice, a file with no header row, a value's cell that is not UTF-8, and more than
100000 values across the files. When `where` matches no row, the extractor finds no value and
says which row it looked for, so `allow_empty` decides. A UTF-8 byte order mark at the start of
the file is not part of the first cell, quoted or not.

A row ends at a LF or a CRLF. A lone CR is part of a cell, so a file whose rows end in a lone CR,
as Excel for Mac's "CSV (Macintosh)" writes them, is one row; save it with CRLF or LF line ends.
Lines are counted as errata counts them everywhere, so a lone CR inside a quoted cell moves the
rows after it a line down.

### The `hcl` plugin

`errata-ext-hcl` provides the kind `hcl`, which reads an attribute of a file in HashiCorp's
configuration language: Terraform's `.tf` and `.tfvars`, Packer's `.pkr.hcl` and Nomad's job
files. It parses with HashiCorp's `hcl/v2` (`hclsyntax`, the native syntax; a `.tf.json` file is
JSON, which the `json` kind reads) and evaluates nothing.

```yaml
extract:
  default_region:
    hcl: {file: infra/variables.tf, path: variable.region.default}
  prod_region:
    hcl: {file: infra/prod.tfvars, path: region}
  instance_types:
    hcl: {files: [infra/*.tf], path: "resource.aws_instance[*].instance_type"}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind: one file, or a list or glob of files, such as a module's `*.tf` |
| `path` | string, required | the steps to the value, below |

A path is steps after one another, the first without a dot:

| Step | Selects | Example |
|---|---|---|
| `.name` | in a body, the attribute `name` and every block of type `name`; in an object, the item whose key is `name` | `variable.region.default`, `locals.tags.Name` |
| `["name"]` or `['name']` | the same, for a name with a dot, a space or another character `.name` cannot hold; `\\` is a backslash and a backslash before the quote is the quote | `resource.aws_s3_bucket["logs.example"].bucket` |
| `[n]` | element `n` of a list, from 0 | `availability_zones[0]` |
| `[*]` | in a body, every attribute; in a block's label, every label; in an object, every item; in a list, every element | `resource.aws_instance[*].instance_type` |

After a block type, the path names each of the block's labels in turn, or `[*]` for any, and goes
on in the block's body: `resource.aws_instance.web.ami` is the `ami` of `resource "aws_instance"
"web"`. A block with no labels, such as `ingress` or `lifecycle`, is named by its type alone, so
two `ingress` blocks of one resource each give a value. The top of a `.tfvars` file is a body like
a block's, so its key `region` reads as `variable.region.default` does. A name after a dot starts
with a letter or `_` and goes on with letters, digits, `_` and `-`, as HCL writes an identifier.
Every path is written one way when the config loads, so `resource["aws_instance"].web.ami` and
`resource.aws_instance.web.ami` read one place.

Each value is at the line its expression starts on, as errata counts lines, with the attribute or
key it is set under as its key. A heredoc's line is the line of its `<<`. When the path holds
`[*]`, each value's condition is the path it matched, such as
`resource.aws_instance.web.instance_type`. Values come in the file's order, file by file.

A literal is the value as the file writes it: a number as written (`1.50` stays `1.50`, and `- 1`
is `-1`, a minus sign and the number with nothing between), `true`,
`false` and `null`, and a string with no `${` or `%{`, its escapes read and its text in Unicode NFC
as HCL hands it to Terraform; a heredoc's text keeps its last line end, and `<<-` cuts the indent.
Anything else is returned as the file wrote it and marked not literal: a reference such as
`var.region`, an interpolation, a directive, a function call, an operator, a conditional, a `for`
expression and a value in parentheses (see [Values a file only computes](#values-a-file-only-computes)).
So is a value whose object key the file computes, and a value the path goes on past, such as
`tags.Name` where `tags = merge(local.tags, {...})`: only evaluating it would give the part the
path names. Nothing is ever evaluated, so no variable, provider or module is read or fetched.
Past a literal, a path selects nothing.

A path that selects nothing in any file finds no value and says so, so `allow_empty` decides. A file
that does not parse makes the rule unknown, naming the file, the line and HCL's message, and so do
a path that ends at a block, an object or a list, which hold no value to compare (add an attribute,
a key, an index or `[*]`), and more than 100000 values across the files. So does a file nested
more than 1000 levels deep, refused before it is parsed, since HCL's parser has no limit of its own
and 100000 brackets, 200 KB, overflow its stack and kill the plugin. Each bracket, brace,
parenthesis, quote, heredoc and `${` counts a level, and so do `%{if}` and `%{for}` until their end,
and each minus sign, `!`, `?` and full splat `[*]` until its expression ends: at a comma, or at a
line end at the top of the file or in braces, but not in a `for` expression, which reads across
line ends as parentheses and brackets do. A splat counts with comments or line ends inside its
brackets too, as HCL reads it, and whatever token closes its bracket, since after an error in the
file HCL takes `[*)` and `[*}` as splats as well. A number longer than 1000 bytes makes the rule
unknown too, refused before it is parsed and naming its line, since HCL reads a number in time that
grows with the square of its length: 3.2 MB of digits took 13.9 s. Real numbers are far shorter.
A template that costs more than 128 times `max_bytes` to join, 4294967296 at the default, makes
the rule unknown as well, refused before it is parsed and naming the line of its quote or heredoc.
HCL joins each literal part of a template into the literal before it when no `${` or `%{` comes
between, and for each join it copies the text joined so far and every part of the template after
it, interpolations and directives included. So the cost counts two terms: the template's joins
times its parts, and over each run of adjacent literals, the run's parts times its bytes, divided
by 16. Each heredoc line is a literal part, and so is the text up to a `$${` or `%%{`; each `${`
and `%{` is a part too. A `%{` does not end a run in the count, since HCL drops a directive it cannot
read, such as `%{z}`, and still joins the literals either side of it. On a 6 core machine, joins times parts cost 1.28 ns each when the parts
moved are interpolations, so a string of 20000 `$${` and 187258 `${a}`, near the limit, parsed in
5.3 s. A run's parts times bytes cost 0.041 ns each: a 32 MiB heredoc parsed in 2.4 s in 32 lines,
3.9 s in 1024 and 8.0 s in 4096, and the limit falls at 2048 lines, about 5.2 s by that rate. A 2
core laptop processor (i7-6500U) takes about twice as long: the string at the limit, with 191008
`${a}`, parses in 7.4 s, and a heredoc of 2040 lines of 16 KiB, 33.4 MB, the slowest template
measured that the default limit lets through, in 11.4 s. A heredoc of 8000 lines with two interpolations on each, 424 KB, costs 3.2e8 and parsed in 0.11 s.

The plugin's memory grows with the tokens a file holds, not its bytes, so a file may make at most
one token for every 16 bytes of the entry's `max_bytes`, 2097152 at the default, and is refused past
that before it is lexed, naming the count and the limit (owner, 2026-11-20). The plugin counts in
one pass an upper bound on HCL's tokens: a run of letters, digits and `_` counts one, and one more
where a letter follows a digit; a run of spaces and tabs counts one; every other byte counts one,
so a comment or a string counts one for each word. 30 real Terraform and HCL files of 0.6 to 26 KB
count one for every 2.2 to 5 bytes, so an ordinary file of about 4.5 MB or more needs a larger `max_bytes`,
set on its entry. 16 comes from memory: a list of one-digit numbers counts one for each byte, the
densest shape, and parses at 400 to 530 bytes of memory for each counted token at 256 KiB, while 2
MiB of it, at the limit of the default, peaks near 810 MiB. 2 MiB of ordinary Terraform peaks near
230 MiB. The limit then holds the plugin near 25 times `max_bytes`, as the built in readers hold
theirs.

The plugin also gives the files of one request 20 s, below errata's 30 s for an extract, and refuses
them past that with an error naming the file and the 20 s, so the rule is unknown with the plugin's
message and not with a timeout. The bounds above refuse a file the same way on every machine,
since they count its bytes and tokens; this one depends on the machine, so a file that parses in
close to 20 s can be read on a fast machine and refused on a slower or busier one. At the default
`max_bytes` the slowest file the bounds let through took about 6 s on the 6 core machine and 14.9 s
on the 2 core one, its whole read. The template limit grows with `max_bytes` and the deadline does
not, so at the top of `max_bytes`, 64 MiB, the slowest templates the bounds allow meet the deadline
on the 2 core machine: a heredoc of 2040 lines of 32 KiB, 66.8 MB, parses in 20.5 s there and is
refused with the plugin's message, and a string of 8150 `$${` and 1040000 `${a}` parses in 16.6 s.

### The `gemspec` plugin

`errata-ext-gemspec` provides the kind `gemspec`, which reads a Ruby gem's specification, a
`*.gemspec` file: an attribute the block of `Gem::Specification.new` assigns, or the requirements
of one dependency the block adds. A gemspec is Ruby, and RubyGems runs it to read it. The plugin
runs nothing: it reads only the literals the block assigns, and stores each as RubyGems 3.6.7
would. Any other value is returned as the file wrote it and marked not literal, or the file is
refused.

```yaml
extract:
  gem_version:
    gemspec: {file: widget.gemspec, attribute: version}
  ruby:
    gemspec: {file: widget.gemspec, attribute: required_ruby_version}
  rails:
    gemspec: {files: ["*.gemspec"], dependency: rails}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind |
| `attribute` | string | the attribute whose value is read: `name`, `version`, `summary`, `description`, `homepage`, `email`, `authors`, `licenses`, `bindir`, `post_install_message`, `required_ruby_version`, `required_rubygems_version`, `executables`, `extensions`, `extra_rdoc_files`, `rdoc_options`, `require_paths`, `test_files` or `requirements` |
| `dependency` | string | the gem whose requirements are read, from each `add_dependency`, `add_runtime_dependency` and `add_development_dependency` that names it |

An entry sets one of `attribute` and `dependency`. `author`, `license`, `executable`,
`require_path` and `test_file` set a list, so the entry names the list: `s.author = "Ann"` gives
`authors` the value `Ann`. `files` is refused, since RubyGems' reader of it adds the test files,
executables, extra rdoc files and extensions to what the gemspec assigns.

**What it reads.** The block's parameter, such as `s` or `spec`, is the gem. A statement of the
block that assigns an attribute, `s.version = "1.2.3"`, gives the attribute its value when it
starts its line or follows a `;` and no `if`, `unless`, `while` or `until` holds it. The last such
assignment wins. A `rescue` after a literal changes nothing, since a literal does not raise, but a
modifier after the `rescue` holds the assignment, brackets in the value after the `rescue` or
not: Ruby reads `x rescue y if c` and `x rescue (y) if c` as `(x rescue y) if c`. The plugin reads a string literal, with `.freeze` or without: `"..."`, `'...'`, `%q()`, `%Q()` and
`%()`; a list of them in brackets, or `%w()` and `%W()` words; `Gem::Version.new("...")` for
`version`; and `Gem::Requirement.new(...)` of strings and lists of strings for the two
requirements. A name and a version passed to
`Gem::Specification.new("widget", "1.2.3")` are assigned before the block runs. Each value is
then stored as RubyGems' writer of the attribute stores it:

- `version` is stripped and each `-` written `.pre.`, so `" 1.0-rc1 "` reads `1.0.pre.rc1`. A
  version `Gem::Version` refuses, or a blank one, makes the rule unknown.
- `required_ruby_version` and `required_rubygems_version` give one value for each requirement, in
  the order written, after a string written twice is dropped: the operator, a space and the
  version, so `">=3"` reads `>= 3` and a bare `"3.3"` reads `= 3.3`. No requirement reads `>= 0`.
  A requirement `Gem::Requirement` refuses, such as `">= 2.7, < 4"`, makes the rule unknown, and
  so does a `required_ruby_version` of a four part version such as `~> 2.7.0.0`, which RubyGems
  rewrites.
- `summary` is stripped, and its line ends joined as `summary=` joins them.
- A list attribute gives one value for each string; a list assigned to `licenses` through
  `s.license =` is not literal, since RubyGems stores a list inside the list.

Each string's escapes are read as Ruby reads them. A value is at the line its string starts on, as
errata counts lines, and its key is the attribute.

A dependency gives one value for each requirement of each call that adds it, read as the
requirements above; a call with no requirement gives `>= 0`. Its condition is `runtime` or
`development`, and its key the gem's name. The call may write its arguments in parentheses or
without them, across lines. A call inside an `if` or a block, or held by a modifier, gives one
value marked not literal, the call's source, and so does a call with a requirement the file
computes.

**What it marks not literal.** The value is the source of the assignment or of the change, and
not literal, when:

- the value is anything but the literals above: a constant such as `Widget::VERSION`, a string
  with `#{}`, `#@` or `#$`, a string with an octal, hex, control or meta escape, two strings
  side by side, a heredoc, a call, an operator or a conditional;
- the block changes the attribute another way: `+=`, `||=` or another operator assignment, `<<`,
  an index, an assignment of several attributes at once, an assignment inside an `if`, a block or
  an expression, or one a modifier holds;
- the block calls a method of a value that could change in place: a list, a requirement, the
  summary, or a string that neither `.freeze` nor the magic comment `# frozen_string_literal:
  true` freezes. The comment counts as Ruby reads it before the first line of code; a
  `=begin` there, or a line that names it another way, such as Emacs' `-*-` form, counts as no
  comment;
- the block never assigns the attribute but calls a method on it, as `s.licenses.push("MIT")`
  does to RubyGems' default.

A call of `s.files` counts as a call on `test_files`, `extra_rdoc_files` and `extensions`, since
RubyGems' reader of `files` returns their strings. A `#{}` that holds the attribute and nothing
else, as `"#{s.name}"` does, counts as no call: it copies the string and changes nothing.

**What it refuses.** Each of these makes the rule unknown, naming the file and the line:

- a file that is not UTF-8, a string, a heredoc, a `#{}` or a `=begin` never closed, and
  brackets or blocks that do not pair;
- a file that does not call `Gem::Specification.new` with a block of one parameter at the start
  of a statement once, that names `Specification` anywhere else, or that runs code after the
  block, since RubyGems takes the file's last value as the gem;
- `instance_eval`, `instance_exec`, `class_eval` and the other evals, `send`, `public_send`,
  `define_method`, `alias_method`, `remove_method`, `const_set`, `const_get`,
  `instance_variable_set`, `extend`, `include`, `prepend`, `refine`, `attr_accessor`, and
  `method`, `instance_method` and the others that take a method by name, wherever they are
  called; `def`, `class`, `module`, `alias` and `undef`; `ObjectSpace`, `TracePoint`,
  `set_trace_func`, `BEGIN` and `END`;
- `return` anywhere in the file, even in a block, since it returns from RubyGems' loader, which
  then stores no specification;
- `next`, `break`, `redo` or `retry` outside any block inside the block of
  `Gem::Specification.new`, since Ruby skips what follows it; a `while`, `until` or `for` loop
  counts as no block here. A `rescue` or `else` clause of the block's body, which runs only on
  whether the body raised;
- an assignment to a constant, alone or as any target of an assignment of several
  (`A, b = ...`, `(a, A), b = ...`, `*A, b = ...`), a `for` loop that assigns a constant
  (`for A in ...`), and a class variable. RubyGems evaluates a gemspec inside a method of
  `Gem::Specification`, so a constant the file assigns would stand in for one such as `String`
  that the attributes' writers read;
- a `rescue` clause other than a plain one: a list of constants by name (`A`, `A::B`, `::A`)
  with commas between them and line ends after a comma, then `=>` and a local or instance
  variable, each part optional. A clause can assign the exception to a constant
  (`rescue => String`) or to an attribute (`rescue => s.authors`), and its list can hold any
  expression, so the plugin refuses the rest: `rescue foo(1) => e`, `rescue (A) => e` and
  `rescue => $e` among them. A `rescue` after a value is a modifier and assigns nothing;
- the block's parameter used other than to call a method on it, such as `t = s`, `"#{s}"` or a
  block that names its own parameter `s`, a `for` loop that assigns through it, such as
  `for s.version in ...`, and a method on it the plugin does not know to leave the attributes
  alone, such as `s.normalize`, or one that hands it on, such as `s.tap`;
- when the entry reads a dependency: a call that adds one inside an expression, a gem name the file
  computes, a gem added twice with the same type, which RubyGems' check refuses too, and any
  mention of `s.dependencies`, `s.runtime_dependencies` or `s.development_dependencies`;
- `/`, `%`, `<<` or `?` after a bare name with a space before it and none after, such as
  `x /2/`, which Ruby reads one way when the name is a local variable and the other when it is a
  method.

A file that names no attribute or dependency the entry reads finds no value and says so, so
`allow_empty` decides. The plugin reads the code before `__END__`, and stops where Ruby stops,
at a NUL, `^D` or `^Z`.

The plugin follows a gemspec written in good faith, and does not hold against one written to
mislead it. Its refusals are a list of the Ruby it knows to change a value, and no such list of
Ruby is complete. `require`, `require_relative` and `load` run files the plugin does not read,
and a required file that redefines a writer of `Gem::Specification` changes what RubyGems stores
without the plugin seeing it; so can a hook or a method of Ruby's that the list misses. A
gemspec in a pull request from someone the project does not trust needs a reader who reads it.

The plugin assumes a committed gemspec loads in Ruby, as `gem build` and `bundle install` need it
to. A file Ruby refuses, or that raises while it loads, may still give the values its literals
hold.

The read takes time in proportion to the file: it lexes the file once and finds each statement's
end once. On one of errata's CI nodes, 8192 lines of `s.name = "x"`, 107 KB, read in 17 to
21 ms, about 0.2 µs a byte, and a chain of 4096 assignments, `s.name = s.name = ... "x"`, in 7 ms.
At that rate 32 MiB, the default `max_bytes`, reads in about 6 s, inside errata's 30 s for an
extract; a slower machine may not, and the deadline then makes the rule unknown.

### The `cfn` plugin

`errata-ext-cfn` provides the kind `cfn`, which reads an AWS CloudFormation or SAM template, in
YAML or JSON, by section and logical id, and a CodeBuild `buildspec.yml` by its parts. It parses
with `yaml.v3`, Go's `encoding/json` and, for `samconfig.toml`, go-toml's parser. It deploys
nothing and calls no AWS service. CDK's `cdk.out` holds the templates CDK synthesizes, as JSON
files such as `cdk.out/MyStack.template.json`; the kind reads them like any other template, and
they change whenever the CDK app is synthesized again.

```yaml
extract:
  runtime:
    cfn: {file: template.yaml, resource: Api, key: Properties.Runtime}
  stage:
    cfn: {file: template.yaml, parameter: Stage, key: Default}
  url:
    cfn: {file: template.yaml, output: ApiUrl, key: Value}
  node:
    cfn: {file: buildspec.yml, buildspec: runtime-versions, key: nodejs}
  deployed_stage:
    cfn: {files: [template.yaml, samconfig.toml], output: Stage, key: Value, parameters: [samconfig.toml]}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind: one file, or a list or glob of files |
| `resource`, `parameter`, `output`, `mapping`, `condition` | string | the logical id whose entry of `Resources`, `Parameters`, `Outputs`, `Mappings` or `Conditions` the key starts from; `"*"` for every one. An entry sets at most one of these and `buildspec` |
| `buildspec` | string | the part of a buildspec the key starts from: `variables`, `parameter-store`, `secrets-manager` and `exported-variables` under `env`, `runtime-versions` under `phases.install`, or the phase `install`, `pre_build`, `build` or `post_build` |
| `key` | string | the steps from there to the value, written as the `hcl` plugin's path: `.name`, `["name"]`, `[n]` and `[*]`. A name is letters, digits, `_` and `-`. Without a selector it starts at the top of the file, as `key: Transform` does, and is required |
| `names` | string | in place of a selector and a key: the names the template's functions use or declares, for the ready-made rules below. One of `refs`, `targets`, `conditions` and `defined_conditions` |
| `parameters` | list of strings | the files among the entry's files that set the template's parameters for a deploy: the CLI's `[{"ParameterKey": ..., "ParameterValue": ...}]`, ending `.json`, or a `samconfig.toml` |
| `config_env` | string, default `default` | with `parameters`, the environment of `samconfig.toml` to read |

A parameter file is one of the entry's `files`, since errata sends a plugin only those, and the
kind reads no value from it but through the template. Each value is at the line it starts on, as
errata counts lines, with the key it is set under as its key: `Runtime` for
`Properties.Runtime`. With `"*"` or `[*]`, each value's condition is the path it matched, such
as `Resources.Api.Properties.Runtime`. Values come in the file's order, file by file. A file is
JSON when the whole of it is JSON, as CloudFormation reads it, and YAML otherwise.

CloudFormation computes a function's value when it deploys the stack, so a value a function
gives is not literal (see [Values a file only computes](#values-a-file-only-computes)). The
kind returns it in its long form as JSON writes it, whichever form the file uses, so `!GetAtt
Api.Arn` and `{"Fn::GetAtt": ["Api", "Arn"]}` both give `{"Fn::GetAtt": ["Api", "Arn"]}`. That
covers `Fn::Sub`, `Fn::GetAtt`, `Fn::ImportValue`, `Fn::If`, `Fn::Join`, `Fn::Select`,
`Fn::GetAZs`, `Fn::Base64`, `Fn::Cidr`, `Fn::Split`, the condition functions, any `Fn::` the
kind does not know, and a value the key goes on past, such as `Properties.Tags` under `!If`.
Two resolve from the template alone:

- A `Ref` of a parameter gives the value a named parameter file sets, or else its scalar
  `Default`, at that value's line. A `Ref` of a parameter with neither, of a resource, of a
  pseudo parameter such as `AWS::Region`, of a parameter whose type is
  `AWS::SSM::Parameter::Value<...>`, `List<...>` or `CommaDelimitedList`, and one a parameter
  file keeps with `UsePreviousValue`, is not literal.
- A `Fn::FindInMap` of three keys, each a string or a `Ref` that resolves, gives the entry of
  `Mappings`. One with a fourth argument, a default, is not literal.

A string that holds a dynamic reference, `{{resolve:...}}`, names a value from Systems Manager or
Secrets Manager and is not literal, and so are a buildspec's `parameter-store` and
`secrets-manager` values and a `runtime-versions` value with a `$`. A buildspec calls no
function, so `!Ref` there is a tag the kind does not know.

CloudFormation reads YAML 1.1 and hands a resource the value it typed, written its own way: `3.10`
is the number 3.1, `010` is 8 and `yes` is true. A plain scalar is literal only when every loader
writes it back as the file does: a string YAML 1.1 types as no number, time, boolean or null; a
decimal integer of at most 15 digits; `true` and `false`; and a decimal fraction with no trailing
zero, at most 15 significant digits and a value from 0.001 to below 10000000. Any other plain scalar
is not literal, such as `3.10`, `1.2.3`, `0x1F`, `1e3`, `yes` and `~`; quote it to make it a string.
CodeBuild's `18.x` is a string, since an `x` makes a number only in `0x`. A quoted or block scalar
is its text, and so is one tagged `!!str`. A scalar tagged `!!int`, `!!float` or `!!bool` is literal
only when the value of that type writes back as the file does: `!!int 10` and `!!bool true` are, and
`!!float 10`, which is 10.0, and `!!bool on` are not. One tagged `!!null` or `!!timestamp` never is.
A scalar, list or mapping under a tag the kind does not know is not literal (owner, 2026-11-28), as
is a JSON string that holds U+FFFD, which Go's decoder also writes for a lone surrogate.

A template with the SAM transform, `AWS::Serverless-2016-10-31`, has its `Globals` applied as SAM
applies them: `Globals.Function` to each `AWS::Serverless::Function`, and so on for each section,
whether a `resource` selector or a key from the top of the file reaches the resource. The `names`
scans read the file as written. A primitive the resource sets replaces the global one, a map merges
key by key with the resource's keys winning, a list is the global items and then the resource's, and
a function counts as a primitive. A value that comes from `Globals` is at its line there, so a
function that sets no `Runtime` gives the global one. `AWS::LanguageExtensions` is known too. A
template with any other transform, such as a macro, may have any value rewritten, so none of its
values is literal. A mapping with `Fn::Transform` beside other keys has an `AWS::Include` snippet
spliced into it, and a loop, `Fn::ForEach::Name`, makes its items once for each value, so nothing
below either is literal. That holds for the entry a `Fn::FindInMap` reads and the `Default` a `Ref`
reads, which then stays unresolved and not literal, and for a merge of `Globals`: a snippet in a
function's `Properties` or in its global makes the merge not literal. `Globals` with a snippet, or a
function in place of `Globals` or of its section, may set any global, so no property of an
`AWS::Serverless` resource is literal.

A key that selects nothing finds no value and says so, so `allow_empty` decides. The rule is
unknown, naming the file and the line, for a file that does not parse and for one CloudFormation
would not read as the kind does: a YAML alias or merge key `<<`, which CloudFormation does not read,
and a plain `<<` as a value, which YAML 1.1 types as a merge; a mapping or a list under the tag of a
scalar type, such as `!!str`; a scalar under `!!int`, `!!float`, `!!bool` or `!!timestamp` whose
type does not read it, such as `!!int 1.5` or `!!bool 1`, and the rarer forms of those types the
loaders read each their own way, which the kind refuses rather than vouch for: an `!!int` in base 60
or of more than 4300 characters, a `!!float` in base 60 or hexadecimal, and a `!!timestamp` that is more
than a date written `YYYY-MM-DD`; a key written twice in one mapping or object; a key that is no plain string; a second
document; a top that is no mapping; a file that is not UTF-8; and one with NEL, LS or PS, which YAML
1.1 counts as a line end and errata does not. So is a key that ends at a mapping or a list, which
holds no value to compare, a parameter file named in `parameters` that is none of the entry's files,
and one the kind cannot read as the deploy does. In a `samconfig.toml` it reads
`parameter_overrides` from `[<env>.deploy.parameters]`, or else `[<env>.global.parameters]`, as a
string or a list of strings of `Key=Value` and `Key="Value"` tokens, and refuses any other form,
such as `ParameterKey=...,ParameterValue=...`, a backslash, a single quote or a comma, a string of
many lines, and an inline table that may hold it. A parameter two files set is refused.

The plugin holds its work to the entry's `max_bytes` as the built in readers do: a file may hold
one node for every 7 bytes of YAML, 8 of JSON and 3 of TOML, counted before it is parsed, as the
`yaml`, `json` and `toml` kinds count theirs; nesting past 1000 levels is refused; the values may
spend `max_bytes` on their text, keys and conditions in all, and the walk visits at most one node
for each byte of it, which bounds SAM's merge of one global into every function. More than 100000
values, and files not read within 20 s, below errata's 30 s for an extract, make the rule unknown
with the plugin's message.

Two ready-made rules check a template's names. The first holds when every `Ref` and `Fn::GetAtt`
names a parameter, a resource or a pseudo parameter the template has. The second holds when
every condition a resource, an output, an `Fn::If` or a `Condition` names is defined:

```yaml
checks:
  - id: refs
    reason: every Ref and GetAtt names something the template has
    scope: repo
    extract:
      refs: {cfn: {file: template.yaml, names: refs}}
      targets: {cfn: {file: template.yaml, names: targets}}
    allow_empty: [refs]
    assert: subset(refs, targets)
  - id: conditions
    reason: every condition a resource or a function names is defined
    scope: repo
    extract:
      named: {cfn: {file: template.yaml, names: conditions}}
      defined: {cfn: {file: template.yaml, names: defined_conditions}}
    allow_empty: [named, defined]
    assert: subset(named, defined)
```

`refs` gives each name with the key `Ref` or `Fn::GetAtt`, the resource of `Resource.Attribute`
for a GetAtt, and leaves out `Description` and `Metadata`, which CloudFormation does not
evaluate. `targets` gives each key of `Parameters` and `Resources` and then the pseudo
parameters, at line 0, the file as a whole. A name a template with a transform does not declare,
such as the role SAM makes for a function, is not literal, so a SAM template needs
`skip_not_literal: [refs]`; so is a name inside a loop, which may be the loop's identifier.
`Fn::Sub`'s `${Name}` is not read.

### The `maven` plugin

`errata-ext-maven` provides the kind `maven`, which reads the value a Maven 3.9 build takes from
a `pom.xml`: the effective value, after its parents, its properties, dependencyManagement and the
BOMs it imports, rather than the text one file holds. It never runs Maven, reads no
`settings.xml` and opens no connection; it works the value out from the files the entry sends, as
Maven's model builder would, and where it cannot know what Maven would do the value is not
literal or the rule is unknown
([ADR 0029](adr/0029-the-maven-plugin-reads-the-effective-pom-without-maven.md)). It parses with
the `xml` kind's parser and its node limit.

```yaml
extract:
  java_release:
    maven: {file: pom.xml, path: properties.maven.compiler.release}
  guava:
    maven: {files: [app/pom.xml, pom.xml], context: [pom.xml], path: "dependencies.dependency[artifactId=guava].version"}
  surefire:
    maven: {file: pom.xml, path: "build.plugins.plugin[artifactId=maven-surefire-plugin].version"}
  version:
    maven: {files: [app/pom.xml, pom.xml, .mvn/maven.config], context: [pom.xml, .mvn/maven.config], path: version}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind: the POMs, and the parents, BOMs and `.mvn/maven.config` files they need |
| `path` | string, required | the value to read: a project field (`groupId`, `artifactId`, `version`, `packaging`, `name`, `description`, `modelVersion`, `parent.groupId`, `parent.artifactId`, `parent.version`, `parent.relativePath`), `properties.<name>`, `modules.module`, `[dependencyManagement.]dependencies.dependency.<field>` with a field of `groupId`, `artifactId`, `version`, `type`, `classifier`, `scope` or `optional`, or `build.[pluginManagement.]plugins.plugin.<field>` with `groupId`, `artifactId` or `version` |
| `context` | list of strings | the files among the entry's files that only help: a parent, a BOM or a `maven.config`. They give no values of their own |

A bracket after `dependency` or `plugin` keeps the entries whose field has that value, after
`${...}` is expanded: `[artifactId=guava]`, `[groupId=org.example][scope=test]`. A dependency's
bracket compares `groupId`, `artifactId`, `type`, `classifier` or `scope`; a plugin's `groupId` or
`artifactId`. Each value is at the line of the element that sets it, as errata counts lines, which
may be a parent's, a property's or a managed entry's: a version that is `${guava.version}` is at
the line of `<guava.version>`. A dependency's or a plugin's value has its coordinates as its key,
such as `com.google.guava:guava`. A field a POM leaves out takes Maven's default: `packaging` is
`jar`, a plugin's `groupId` `org.apache.maven.plugins`, and a parent's `relativePath`
`../pom.xml`.

`${...}` reads the project's fields (`project.version`, the older `pom.version`), then the `-D`
properties of a `.mvn/maven.config` the entry sends, which outrank the POMs', then the properties of
the POM and its parents, the nearest first. A `maven.config` applies to the POMs below its `.mvn`
directory; two that apply to one POM make the rule unknown, since which one Maven reads depends on
where it runs. It reads lines of `-Dname=value`, and `-Dname` as `true`, and refuses `-D name`,
`--define` and a quote, which the shell would read before Maven. A `maven.config` the entry does not
send is not read. Not literal:

- a value that reads `env.*`, `settings.*` or `session.*`, or a name nothing sets;
- a `maven.config` value that holds `${`, which Maven expands against the JVM's system
  properties before it reads the POM;
- `${revision}`, `${sha1}` and `${changelist}`, the CI friendly versions, which a build sets on
  its command line over the POM's default, and `properties.revision` itself;
- a value a profile can change, a profile of an imported BOM included. Whether a profile is
  active depends on the machine, so the value comes as written and not literal. A property's or
  a module's is followed by the profile's own value with the condition
  `profile "ci" of pom.xml is active`; a dependency's or a plugin's is not. A profile's
  dependency or plugin is the POM's when their coordinates agree once both are expanded. Maven
  merges a profile on the coordinates as written and keeps both entries when only their
  expansions agree; Maven 3.9.11 then builds with the higher version of the two, so the POM's is
  not literal either way. In `dependencies` an empty `<classifier/>` and none are one artifact;
  under `dependencyManagement` they are two keys;
- a dependency whose artifact another dependency of the effective list names under a key Maven
  does not merge, such as one with `<classifier/>` beside one without, in one POM or across a
  parent: Maven keeps both and builds with the higher version, so neither is literal;
- a build plugin whose artifact another build plugin of the effective list names under a key
  Maven merges only once expanded, such as `${cp}` beside `maven-compiler-plugin`: Maven keeps
  both and builds with the later one, a child's over its parent's, so neither is literal. A
  build plugin whose artifactId errata cannot expand, such as an undefined `${nope}`, makes every
  build plugin of the list not literal, since `-Dnope=` on the command line may name any of them;
- a plugin version that two `pluginManagement` entries manage under keys that agree only once
  expanded: Maven manages the plugin with the later entry, where under `dependencyManagement`
  the first wins;
- a plugin version that no POM sets, which Maven's own release chooses: its text is empty and it is at
  the plugin's line.

A command line `-D` and a `settings.xml` profile can change a value errata reads as literal.
errata sees neither, so a rule about a build that passes `-Dguava.version=...` asks about a value
its files do not hold.

A parent is the POM at its `relativePath` when that file names the groupId, artifactId and version
the parent element does and has packaging `pom`, as Maven reads a parent locally. A child inherits
its parent's groupId, version, properties, dependencies, plugins and managed entries; its own
dependency replaces the parent's of the same groupId, artifactId, type and classifier as written,
and its own plugin merges into the parent's field by field. A version a dependency or a plugin
leaves out comes from `dependencyManagement` or `pluginManagement`, the nearest POM's first, and
then from the BOMs a `<scope>import</scope>` names, in order, the first that manages it winning. A
BOM is a POM of the entry's files whose effective coordinates are the import's.

The rule is unknown, with the plugin's message naming the file, the line and the coordinates, for a
parent outside the repository, one at an empty `relativePath`, one the entry did not send and one
named by a version range; a BOM the entry did not send, or two files that both are it; a cycle of
parents, of BOM imports or of `${...}`, and one more than 100 expressions deep; a dependency with no
version anywhere, which Maven refuses; a groupId or artifactId the plugin cannot expand where a
bracket needs it, or of a profile's dependency or plugin; a parent's plugin that sets `inherited`; a
profile that imports a BOM, for the managed dependencies; and a POM Maven would read otherwise than
errata's XML parse: an element with a namespace prefix, an element written twice, a property or a
dependency declared twice, and text where Maven reads elements. The refusal of a parent is only for
a value the parent could set: the child's own `artifactId` is still read.

Expanding `${...}` may write at most `max_bytes` in all. More than 100000 values, and files not
read within 20 s, below errata's 30 s for an extract, make the rule unknown with the plugin's
message.

### The `dotenv` plugin

`errata-ext-dotenv` provides the kind `dotenv`, which reads a key of a dotenv file as a program's
own loader reads it. compose's reading is the built in [`envfile`](#envfile); this plugin reads
the loaders of Node, Python, Ruby and Vite, which disagree with compose and with each other on
quotes, escapes, comments and references ([How the loaders differ from
compose](#how-the-loaders-differ-from-compose)). No file name says which loader reads a `.env`,
so the entry names it.

```yaml
extract:
  api_url:
    dotenv: {file: .env, name: API_URL, dialect: node}
  base_url:
    dotenv: {file: app/.env, name: BASE_URL, dialect: python}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind. Each file is read alone: which files a loader layers, such as Vite's `.env.production` over `.env`, is not this kind's |
| `dialect` | `node`, `python`, `ruby` or `vite`, required | the loader whose reading is the value, below |
| `name` | string | the key to read. Without it, every key the file sets gives a value. A name no line of the dialect can set, such as `API URL` in `node`, does not load |
| `expand` | bool | whether references such as `${HOST}` are expanded: in `node` only with `true`, as when the app runs `dotenv-expand`; in `python` unless `false`, as `interpolate=False` turns it off; `ruby` and `vite` always expand, and refuse `false` |

| Dialect | Loader, at the release errata reads |
|---|---|
| `node` | `dotenv` 16.6.1, `dotenv.config()`; with `expand: true`, `dotenv-expand` 11.0.7 run on its result |
| `python` | `python-dotenv` 1.0.1, `load_dotenv` and `dotenv_values` |
| `ruby` | the `dotenv` gem 3.2.0, `Dotenv.load` |
| `vite` | Vite 7.3.8's `loadEnv`, with the `dotenv` 17.2.3 and the patched `dotenv-expand` 12.0.3 it bundles |

Each rule comes from the loader's source at that release, and the plugin's tests hold it to each
loader's own test suite and to a corpus of files each loader read. Each value is the text the
loader hands the program, after its quotes and escapes, at the line of its key as errata counts
lines, with the key as its key. A key set twice gives the value the loader keeps, the last, at
the line of that last assignment.

A value is not literal, and comes back as the file writes it between its quotes, when the
loader would read it from the process environment, which errata does not read (see [Values a
file only computes](#values-a-file-only-computes)): a reference to a key the file does not set
before it (in `node` with `expand`, anywhere in the file, since `dotenv.config()` puts every key
in `process.env` before `dotenv-expand` runs); Ruby's `$(command)`, which the gem runs and the
plugin never does; a key alone on its line in `python`, which `load_dotenv` leaves unset; in
`ruby`, a `\n` or `\r` in `"`, unless the file sets `DOTENV_LINEBREAK_MODE` before it, since the
environment's mode decides whether it is a line break; in `vite`, `VITE_USER_NODE_ENV`, which
Vite takes from the environment, and `BROWSER` or `BROWSER_ARGS` when expansion changes it. The
environment is taken to hold none of the keys the file sets. In `node` with `expand`, it is also
taken to hold no value with a `$` reference, which `dotenv-expand` expands again and can expand
without end.

A file the loader refuses, or a line it skips, makes the rule unknown, naming the file and the
line: the loaders drop such a line without a word, so a key on it, or a typo that hides one, is
gone, and errata does not vouch for the rest. So do:

- a file that is not UTF-8, and a file that holds a NUL byte, at which `process.env` cuts a
  value and which `os.environ` and Ruby's `ENV` refuse;
- in `node` and `vite`, U+2028 or U+2029, which end a line for JavaScript and not for errata,
  and the key `__proto__`, which `dotenv` drops;
- in `vite`, a key that `Object.prototype` names, such as `toString`, on which Vite fails, and in
  `node` with `expand` and in `vite`, a reference to such a name the file does not set;
- in `ruby`, `export KEY` with no value before the file sets `KEY`, which the gem refuses;
- in `node` with `expand`, a key whose value references the key itself, through the values of
  the file, and also reads the environment, when a key after it reaches it: `dotenv-expand` can
  then interpolate the cycle without end and run out of stack, as it does for `A=$X${A}` and
  `B=$A` once `X` is set, while `A=$X${A}` alone loads;
- references nested more than 200 levels deep, where `dotenv-expand` runs out of stack in a few
  thousand;
- more lines than one for every 16 bytes of `max_bytes`, a read that costs more than 16 times
  `max_bytes` of work, such as references that double at each key or a quote that never closes,
  and more than 100000 values across the files.

A UTF-8 byte order mark at the start is dropped in `ruby`. `node` and `vite` read it as white
space, which JavaScript's `\s` takes it for, so they read the key after it. `python` keeps it as
the first character of the first key, so `name: A` finds no key in a file that opens with a byte
order mark and `A=1`.

### The `baremetal` plugin

`errata-ext-baremetal` speaks protocol 4 and provides read, which the [`live`](#live) kind asks. It
reads a host over ssh and has no render and no predict. It reports no reconciler, since nothing
applies a host's files, so a live rule over a host is true or false as the host stands. Its `object`
takes `host`, one of sixteen keys, `sudo` beside `file`, `nftables`, `sshd`, `audit`, `zfs`, `zpool`,
`journal` and `needrestart`, `type` beside `stat`, `contents` beside `glob` and `user` beside `unit`:

| Key | What it reads |
|---|---|
| `host` | required: the ssh destination, as `ssh` takes it, such as `nas1`, `admin@10.0.0.5` or `ssh://admin@nas1:2222` |
| `file` | the bytes of the file at this absolute path |
| `stat` | the type, mode and owner of what is at this absolute path, as a JSON document that `json` reads, and no file when nothing is there, which `exists` reads as `false` ([A path's type, mode and owner](#a-paths-type-mode-and-owner)). It needs no read permission on the file, and goes with `json` and `exists` alone |
| `type` | beside `stat`: what `stat` asks to find there, one of `file` (a regular file, when `type` is left out), `directory`, `link`, `char`, `block`, `fifo` and `socket` |
| `glob` | the paths this absolute pattern matches, as a JSON document that `json` reads, or no file when it matches nothing ([A glob](#a-glob)) |
| `contents` | `true` beside `glob`: the bytes of each file the pattern matches, each as a file of the reply under its path |
| `sysctl` | the effective value of this key, as `sysctl` writes it, from `/proc/sys`: `vm.swappiness` reads `/proc/sys/vm/swappiness`, and `net.ipv4.conf.eth0/100.forwarding` reads `/proc/sys/net/ipv4/conf/eth0.100/forwarding` |
| `kernel` | `cmdline`, the line the kernel booted with, from `/proc/cmdline`; `modules`, the modules loaded, from `/proc/modules`; `mounts`, the mount table of init's mount namespace, from `/proc/1/mountinfo`; or `listening`, the sockets that listen in the ssh session's network namespace, from `/proc/net/tcp`, `tcp6`, `udp` and `udp6`. The last two reply JSON records ([Mounts and listening sockets](#mounts-and-listening-sockets)) |
| `unit` | the properties of this systemd unit that `properties` names, as `systemctl show` writes them, after the unit's drop-ins ([A systemd unit](#a-systemd-unit)) |
| `user` | `true` beside `unit`: the unit of the ssh user's own systemd, `systemctl --user` ([A systemd unit](#a-systemd-unit)) |
| `package` | the installed version of the package of this name, as `dpkg-query` or `rpm` gives it ([A package](#a-package)) |
| `nftables` | `{family: ..., table: ...}`: the table netfilter holds, as `nft -j list table <family> <table>` writes it in JSON ([State a tool reports](#state-a-tool-reports)) |
| `sshd` | `effective`: sshd's effective settings, as `sshd -T` writes them ([State a tool reports](#state-a-tool-reports)) |
| `audit` | `rules`: the audit rules the kernel holds, as `auditctl -l` writes them ([State a tool reports](#state-a-tool-reports)) |
| `zfs` | `{dataset: ..., property: ...}`: the property's value and where it comes from, as `zfs get -H -p <property> <dataset>` writes them, as a JSON document ([Pools and datasets](#pools-and-datasets)) |
| `zpool` | `status`: whether any pool is imported, and the pools `zpool status -x` reports, as a JSON document ([Pools and datasets](#pools-and-datasets)) |
| `ethtool` | `{iface: ..., features: [...]}`: the state of each feature named of this network interface, as `ethtool -k <iface>` writes it ([State a tool reports](#state-a-tool-reports)) |
| `journal` | `boots`: the boots the journal holds, as `journalctl --list-boots -o json` writes them in JSON ([State a tool reports](#state-a-tool-reports)) |
| `needrestart` | `services`: the services, containers and sessions that run an outdated binary or library, and whether the running kernel is the one installed, as `needrestart -b` writes them ([State a tool reports](#state-a-tool-reports)) |
| `systemd` | `manager`: the properties of systemd itself, as `systemctl show` writes them with no unit ([State a tool reports](#state-a-tool-reports)) |
| `sudo` | `true` reads `file` as root, through `sudo -n -u root cat -- <file>`, or runs the command of `nftables`, `sshd`, `audit`, `zfs`, `zpool`, `journal` or `needrestart` through `sudo -n -u root` ([Reading as root](#reading-as-root)); it goes with those alone |

The reply is one file under the path read, without its leading `/`, such as `proc/cmdline`, and
`read` reads it. This rule holds while the host boots with `acpi_enforce_resources=lax`, which an
update of the host's vendor may revert:

```yaml
- id: acpi-lax
  reason: the fan driver loads only while the NAS boots with acpi_enforce_resources=lax
  scope: live
  provider: baremetal
  extract:
    cmdline: {live: {provider: baremetal, object: {host: nas1, kernel: cmdline}, read: {regex: {pattern: '(?:^| )acpi_enforce_resources=(\S+)'}}}}
  allow_empty: [cmdline]
  assert: cmdline == ['lax']
```

The plugin runs the system's `ssh`, `/usr/bin/ssh` (on Windows, OpenSSH's under `System32`), so
`~/.ssh/config`, `ProxyJump`, the agent and `known_hosts` work as you set them up. Its read gets
`HOME` and `SSH_AUTH_SOCK` from errata's environment, which `errata.lock` records
([Protocol 2](plugin-protocol.md#the-environment-of-read-and-predict)). It runs `ssh` with
`-o StrictHostKeyChecking=yes` and `-o BatchMode=yes`, which hold over your config: a host whose key
`known_hosts` does not hold is refused, and `ssh` never prompts for a password. It forwards no agent,
no X11 and no port, and asks for no terminal.

The read runs as the ssh user and never runs a command the config writes. On the host it runs one
fixed `sh` script, handed the mode and the path as its arguments, which writes the file's bytes, or
for `stat` what `stat -c` says of the path; for `nftables`, `sshd`, `audit`, `zfs`, `zpool`, `ethtool`,
`journal`, `needrestart` and `systemd` it runs that key's one fixed command ([State a tool reports](#state-a-tool-reports)). Each word
of the command is quoted, and the plugin refuses, before `ssh` starts, a `file` that is not an
absolute path written clean, or that holds `..`, a line break or any character but letters, digits,
`.`, `_`, `-`, `+`, `,`, `:` and `@` (and `stat` alike; a `*`, `?` or `[` is refused with a pointer to
`glob`); a `sysctl` key of other characters than
letters, digits, `_` and `-` between its `.` and `/`; and a `host` that starts with `-`, which
`ssh` would read as an option. It refuses as well a `host` whose user, before the last `@`, or
whose host, after it or after `ssh://` and past a `[`, is empty or starts with `-`, and an
`ssh://` user that holds `%`, which `ssh` decodes: `ssh` hands the user and the host on to a
`ProxyCommand` as `%r` and `%h`, where a command such as `nc %h %p` would read them as options,
and OpenSSH refuses such names itself only from 9.6. errata asks the plugin about each entry when
the config loads, so each refusal is a config error that names the entry's object and the reason,
and `ssh` never starts; the read refuses the same objects again before `ssh` starts.

The script writes a mark before its answer, and the plugin takes no answer without it: a forced
command in `authorized_keys`, or a login shell that writes a banner, answers in the script's place,
and the rule is unknown with the start of what it wrote. `ssh` gives up on a host that does not
answer within 10 s (`ConnectTimeout`), a fifth of the read's 50 s.

One rule covers a fleet with `hosts` ([On each host of a list](#on-each-host-of-a-list)). This one
holds while every node of a cluster keeps its kernel from swapping, with the nodes listed in the
rule, each reached through `~/.ssh/config`:

```yaml
- id: no-swap-on-nodes
  reason: the kubelet expects no swap, so every node keeps vm.swappiness at 0
  scope: live
  provider: baremetal
  extract:
    swappiness: {live: {provider: baremetal, hosts: [node1, node2, node3, node4, nas1], object: {sysctl: vm.swappiness}, read: {regex: {pattern: '(\d+)'}}}}
  assert: by_host(swappiness).all(h, by_host(swappiness)[h] == ['0'])
```

A node that is down makes the rule unknown and names it, while the others are still shown; a node
added to the list is read on the next run.

To say that a file stays off a host, or is there, ask with `stat` and `read: {exists: {}}`:

```yaml
- id: no-sudoers-drop-in
  reason: sudo rights on the NAS come from the directory, never from a file left in sudoers.d
  scope: live
  provider: baremetal
  extract:
    dropin: {live: {provider: baremetal, object: {host: nas1, stat: /etc/sudoers.d/admin}, read: {exists: {}}}}
  assert: dropin == ['false']
```

`exists` goes with `stat`, `unit`, `package`, `nftables` and `glob` without `contents` alone, and the
config does not load with `exists` over `file`, `sysctl`, `kernel`, `sshd`, `audit`, `ethtool`,
`journal`, `needrestart`, `systemd` or `glob` with `contents` (a kernel table and what a tool's
command writes are always there, so the refusal names the reader to write): those read the file's bytes, so a file the ssh user may not read
would skip the rule, and one past `max_bytes` would make it unknown, where `stat` gives `true` for
both. The refusal names the `stat` to write, such as `stat: /proc/sys/vm/swappiness` for a `sysctl`
key. A `unit` asks `systemctl`, which needs no permission on the unit's file, and a `package` asks
`dpkg` or `rpm`, which read the package database. `exists` reads whether the unit is there
([A systemd unit](#a-systemd-unit)) or the package installed ([A package](#a-package)), and a package
database the ssh user may not read makes the rule unknown.

| What happens | The rule |
|---|---|
| the file is read | the reader's values, at the reply's path |
| `stat` finds what `type` names at the path, whatever its mode and size | its document, and `true` for `exists` |
| nothing is at the path: no such name, a name on the way that is a file, or a link that dangles | `false` for `exists`, unknown for any other reader (see [A provider's own object](#a-providers-own-object)) |
| the path leads through a loop of links, or through more than 40 links | unknown |
| a link on the way cannot be followed, since the host has no readlink | unknown |
| the name does not resolve, the host refuses the connection, or it refuses the key | skipped, with `ssh`'s message |
| `file` names a file the ssh user may not read | skipped: `sudo: true` reads it as root, and `stat` asks only whether it is there |
| `kernel: mounts`, where the ssh user may not read `/proc/1/mountinfo` | skipped, with the reason |
| the ssh user may not search the directory that would hold the file | skipped |
| what answered wrote no mark of the script's | unknown, with the start of what it wrote |
| `file` finds a directory or another file that is no regular file at the path, or `stat` finds another type than `type` names | unknown, naming the type found |
| the file and its path come to more than `max_bytes` | unknown |
| `ssh` does not finish within 50 s | unknown, with what `ssh` wrote |
| any other failure, a host key `known_hosts` does not hold among them | unknown, with `ssh`'s message |

A host key that `known_hosts` does not hold is unknown, not skipped: a key that changed may be
another host, and a check over it must not pass in silence.

#### Mounts and listening sockets

`kernel: mounts` and `kernel: listening` read two tables of the kernel that a regex cannot read
well: `mountinfo` writes a space in a path as `\040`, and `/proc/net/tcp` writes an address and
port in hex. The plugin parses each table and replies one JSON document, `kernel/mounts.json` or
`kernel/listening.json`, which `json` reads with `as: record`:

```yaml
- id: root-shared
  reason: the CSI node plugin needs / mounted rshared on the node
  scope: live
  provider: baremetal
  extract:
    mounts: {live: {provider: baremetal, object: {host: nas1, kernel: mounts}, read: {json: {path: 'mounts[*]', as: record, fields: {mount_point: mount_point, propagation: propagation}}}}}
  assert: mounts.exists(m, m.mount_point == '/' && 'shared' in m.propagation)
- id: sshd-listens
  reason: the firewall opens 2222 for sshd, and socket activation can make sshd listen elsewhere
  scope: live
  provider: baremetal
  extract:
    sockets: {live: {provider: baremetal, object: {host: nas1, kernel: listening}, read: {json: {path: 'sockets[*]', as: record, fields: {protocol: protocol, port: port}}}}}
  assert: sockets.exists(s, s.protocol == 'tcp' && s.port == '2222')
```

`mounts` holds a record for each line of the mount table, in the kernel's order. Every field is a
string except `propagation`:

| Field | What it holds |
|---|---|
| `id`, `parent` | the mount's id and its parent's. A mount point that another mount covers has a later record at the same `mount_point` whose `parent` is its `id` |
| `root` | the directory of the file system mounted there, such as `/` or `/data` |
| `mount_point` | the mount point, an absolute path |
| `options` | the mount's options, such as `rw,relatime`, as the kernel writes them |
| `propagation` | a list: `shared`, `slave`, both, or `unbindable`; `private` when the mount carries none of them |
| `peer_group` | the peer group of a `shared` mount, empty for any other |
| `master` | the peer group a `slave` mount receives from, empty for any other |
| `fs_type` | the file system type, such as `ext4` or `fuse.sshfs` |
| `source` | the source, such as `/dev/sda1` or a dataset's name, empty when it was mounted with none |
| `super_options` | the file system's own options, as the kernel writes them |

The plugin reads init's table from `/proc/1/mountinfo`, the mount namespace a host's services and
its kubelet see. The kernel lets any user read it unless `/proc` is mounted with `hidepid` or a
security module refuses it; where the ssh user may not, the rule is skipped with the reason, as for
a `file` the ssh user may not read. In the paths, the type and the source,
the plugin reads each of the kernel's escapes, `\` and three octal digits, as the byte it stands
for; it leaves `options` and `super_options` as written, since an escaped comma read there would
split an option in two.

`listening` holds a record for each socket that listens in the ssh session's network namespace,
which for an ordinary login is the host's. A login that
lands in a container or another network namespace reads that namespace's sockets. Its fields
are `protocol`, `tcp` or `udp`; `family`, `ipv4` or `ipv6`; `address`, such as `0.0.0.0`,
`198.51.100.10`, `::` or `::ffff:198.51.100.10`; and `port` in decimal, such as `22`. A TCP socket
listens in state `0A` (`LISTEN`). A UDP socket has no listen state, so the plugin counts one in
state `07` whose remote address and port are all zero, a socket bound and not connected. A socket
on `::` that does not set `IPV6_V6ONLY` also takes IPv4, and has only its IPv6 record. The kernel
writes an address as the host's 32-bit words lie in memory, and the plugin reads them as a
little-endian host, x86, Arm or RISC-V, writes them. The script asks the host its byte order with
`od` first, so a big-endian host, such as s390x, is unknown, and so is a host with no `od`.

Every line of either table must parse, or the rule is unknown with the line and the reason: an
empty mount table, a line cut short, an escape or an optional field the kernel does not write, a
path that is not UTF-8, a socket table with no header, or an address that is not hex. A host with
IPv6 off has no `tcp6` and no `udp6`, and the reply holds its IPv4 sockets; a host with no
`/proc/net/tcp` or `udp`, or no `/proc/self/mountinfo`, is unknown. The kernel's tables and the
document with its path each come to at most `max_bytes`.

#### A path's type, mode and owner

`stat` replies a JSON document under the path without its leading `/`, which `json` reads by
its fields, each a string:

| Field | What it holds |
|---|---|
| `type` | `file`, `directory`, `link`, `char`, `block`, `fifo` or `socket`, always the one `type` asks for |
| `mode` | the permissions in four octal digits, with the setuid, setgid and sticky bits, such as `0644` or `4755` |
| `uid`, `gid` | the owner's and the group's numbers, in decimal |
| `user`, `group` | the names the host gives those numbers, empty where it has none |
| `target` | for a link, where it points, as `readlink` prints it; empty for anything else |

This rule holds while the bouncer's config, which holds its API key, is mode `0600` and owned by
root, and while the CSI node plugin's `/etc/iscsi` is a directory:

```yaml
- id: bouncer-key-private
  reason: the bouncer's config holds its API key, so root alone may read it
  scope: live
  provider: baremetal
  extract:
    mode:  {live: {provider: baremetal, object: {host: nas1, stat: /etc/crowdsec/bouncer.yaml}, read: {json: {path: mode}}}}
    owner: {live: {provider: baremetal, object: {host: nas1, stat: /etc/crowdsec/bouncer.yaml}, read: {json: {path: user}}}}
    iscsi: {live: {provider: baremetal, object: {host: nas1, stat: /etc/iscsi, type: directory}, read: {exists: {}}}}
  assert: mode == ['0600'] && owner == ['root'] && iscsi == ['true']
```

`stat` follows a link at the path, as `test -e` does, and reports what it leads to: a link to a
regular file is a `file` with the file's mode and owner, and a link that dangles is nothing there.
With `type: link` it reports the link itself and its `target`, whether that dangles or not. What
is at the path must be of the type asked for: a directory where `stat` asks for a file is unknown,
naming the type it found, never a document a rule over the mode alone could pass on.

The plugin runs `stat -c %f:%u:%g:%U:%G` on the host: the mode in hex, which holds the type and the
permissions in one number, then the two numbers and the two names. GNU coreutils and busybox both
take this form, and both print `UNKNOWN` for a number with no name, which the plugin replies as an
empty name; a user actually named `UNKNOWN` reads as no name. Every field must
parse, or the rule is unknown: a mode that is not hex or names no type, a number that is not
decimal, an empty name, or a link with no target. A `stat` or `readlink` that fails after the
script's mark is unknown with its message.

On a host whose `stat` takes no `-c`, such as FreeBSD's or macOS's, the script
asks `test` alone, as errata-ext-baremetal v0.2.0 did. With no `type`, or `type: file`, `exists`
reads as it did then: `true` where a regular file is there, or a link to one, `false` where
nothing is, and unknown where something else is. The document of such a file holds `type` and
`target` alone, and names the fields it cannot give under `unknown`:
`{"type":"file","target":"","unknown":["mode","uid","user","gid","group"]}`. A rule over one of
them finds no value, so it is unknown unless `allow_empty` lists its extractor. Any other `type`
is unknown where something is at the path, naming the host's `stat`. Where nothing is there, the
path reads as no file whatever its `type`, as it does on a host whose `stat` takes `-c`.

#### A glob

`glob` takes an absolute pattern written clean whose first name is written in full, such as
`/sys/class/hwmon/hwmon*/name`. Its later names may hold `*`, `?` and bracket expressions such as
`[0-9]` of the characters a path takes; `!`, `^` and a nested `[` are refused, and so is a pattern
with no wildcard, which `file` or `stat` reads. The script walks the pattern one name at a time
from `/`, and the host's `sh` expands each name with a wildcard as a word of data, never as code,
in the directory it reads: `*` matches no name that starts with `.`. A link on the way to a
directory is followed. A link that dangles on the way leads nowhere and matches nothing, but a
link the last name matches is a match whatever it leads to, as the directory lists it: `exists`
over a glob is `true` for a link that dangles, where `stat`, which follows it, finds nothing there.

Without `contents`, the reply is one JSON document, `glob/paths.json`, holding `paths`, the
matched paths in byte order, which `json` reads; `exists` reads whether anything matches. With
`contents: true`, each match is read and replied as its own file under its path, which any reader
but `exists` reads, and `by_file` groups by path. This rule holds while the fan controller's chip
has registered a hwmon device, which only its driver does:

```yaml
- id: fan-chip
  reason: the fans are driven only while the it87 driver has registered its chip
  scope: live
  provider: baremetal
  extract:
    chips: {live: {provider: baremetal, object: {host: nas1, glob: /sys/class/hwmon/hwmon*/name, contents: true}, read: {regex: {pattern: '^(\S+)$'}}}}
  assert: chips.exists(c, c == 'it8613')
```

The script writes each path and file through `od` as hex, so a name or a file that holds a line
break cannot pass for another match.

| What happens | The rule |
|---|---|
| the pattern matches nothing | `false` for `exists`, unknown for any other reader |
| it matches more than 256 paths | unknown, never read over the first 256 |
| with `contents`, a match is no regular file | unknown, naming it |
| with `contents`, the ssh user may not read a match | skipped, naming it |
| the ssh user may not search a directory on the way, or list one whose name has a wildcard | skipped, naming the directory |
| a link on the way loops, or leads through a directory the ssh user may not search | unknown for the loop, skipped for the directory, naming the link |
| a match or a directory is gone by the time the script reads it, or `ls` cannot list a directory | unknown, naming it |
| the paths and files come to more than `max_bytes` | unknown |
| the host answers a path the pattern does not match, the same path twice, or a path with a control character | unknown |

A glob over a directory whose entries come and go while the script reads it, such as the
processes under `/proc`, can therefore come back unknown on one run and read on the next.

#### A systemd unit

`unit` names a unit and `properties` the properties to read of it, as systemd's D-Bus API names
them. The plugin runs `systemctl show --property=... -- <unit>` on the host as the ssh user, which
needs no root, and replies its `Property=value` lines as one file under `systemctl/<unit>/show`.
`ini` reads them, a value at the line of its property; the file's name, `show`, chooses the
`plain` dialect:

```yaml
- id: k3s-runs
  reason: the NAS runs k3s, enabled, with the token file its role writes
  scope: live
  provider: baremetal
  extract:
    state: {live: {provider: baremetal, object: {host: nas1, unit: k3s.service, properties: [ActiveState]}, read: {ini: {key: ActiveState}}}}
    enabled: {live: {provider: baremetal, object: {host: nas1, unit: k3s.service, properties: [UnitFileState]}, read: {ini: {key: UnitFileState}}}}
    exec: {live: {provider: baremetal, object: {host: nas1, unit: k3s.service, properties: [ExecStart]}, read: {regex: {pattern: 'argv\[\]=(.*?) ;'}}}}
  assert: state == ['active'] && enabled == ['enabled'] && exec.all(e, e.contains('--token-file /etc/k3s/token'))
```

With `user: true` beside `unit`, the plugin reads the unit from the ssh user's own systemd: it runs
`systemctl show --user --machine=<user>@ ...`, with the user the `host` names before its `@`, which
it must name, such as `admin@nas1`. That user connects to its own manager, and as any other user
`systemctl` asks `systemd-machined`, which refuses a user who is not root, or is not there, so the
read never shows another user's unit (measured, systemd 257). The user is a letter or `_`, then letters, digits, `.`,
`_` and `-`, at most 31 bytes, such as `first.last`: systemd's own rule for the names it creates,
with the `.` that `systemctl --machine` takes besides. `systemctl` takes some names this refuses. The manager must run, as it does while
the user is logged in, which the read's own ssh session is, or while the user lingers; an ssh session
without `XDG_RUNTIME_DIR`, as one without `pam_systemd` has, makes the rule unknown. The reply's path
and what follows are as for a unit of the system.

The values are what `systemctl` writes, from systemd 252 to 257 alike. `ExecStart` and the other
`Exec` properties are a line for each command, such as
`ExecStart={ path=/usr/sbin/sshd ; argv[]=/usr/sbin/sshd -D $SSHD_OPTS ; ignore_errors=no ; ... }`,
and `Environment` is one line of the unit's variables, each quoted as a shell would need it:
`Environment="A=b c" D=e`. The reply holds the lines of the properties `properties` names and no
other, in the order `systemctl` writes them, which is systemd's and not the order named. The
plugin asks for `LoadState` and `ActiveState` besides, and for a `.slice` for `FragmentPath`
too, to tell whether the unit is there; they are in the reply
only when `properties` names them. `max_bytes` holds all the lines `systemctl` writes, these among
them, and the reply's path.

The plugin refuses, before `ssh` starts, a unit name systemd would not accept, which `systemctl`
would turn into another unit's rather than refuse (`nas1` into `nas1.service`): a name of more
than 255 bytes, one that starts with `@`, one with a character other than letters, digits, `:`,
`_`, `.`, `@` and `-`, and one that does not end in a unit type such as `.service`, `.timer` or
`.mount`. A `\` is taken only as the `\xHH` that `systemd-escape` writes, as in
`mnt-my\x2ddisk.mount`, and is written `%5C` in the reply's path, which holds no `\`. It refuses
a template such as `getty@.service` too, which `systemctl show` refuses; name an instance, such as
`getty@tty1.service`. It refuses as well `properties` that are not 1 to 64 names of letters, digits
and `_`, and `properties` without `unit`. It refuses `user` without `unit`, and `user` beside a
`host` that names no user or a user outside that rule.

| What happens | The rule |
|---|---|
| the unit is there, and `systemctl` writes every property named | the reader's values, at the reply's path |
| `systemctl` reports the unit `LoadState=not-found` and `ActiveState=inactive`, as `systemctl status` reports a unit it cannot find | `false` for `exists`, unknown for any other reader |
| the unit's file is gone while it runs (`not-found` and `active`) | there: the reader's values |
| a `.device` or a `.slice` with nothing behind it: systemd loads one for any name and reports it `loaded` and `inactive`, with a `DropInPaths` whenever a drop-in applies to the name, such as Debian's `user-.slice.d/10-defaults.conf` for every `user-<uid>.slice` or the fstab generator's for a disk that is not plugged in | `false` for `exists`, unknown for any other reader. A device is there only while it is not `inactive`, as a plugged device is `active`; a unit file or a drop-in of its own does not make it there. A slice is there while it is not `inactive`, as `-.slice`, `system.slice` and a logged-in user's `user-<uid>.slice` are, or when it has a unit file (`FragmentPath`), as `machine.slice` does whatever its state. A slice with no unit file and nothing running in it is not there, such as one that only a drop-in configures, or `system-sshd.slice` while no `sshd@` instance runs. This holds whatever the `LoadState`: a masked device that is not plugged is not there, and so is a slice systemd refuses as `error`, such as `nope--x.slice` |
| a unit other than an inactive `.device` or `.slice` is masked (`LoadState=masked`) | there: `true` for `exists`, and `UnitFileState` reads `masked`. Its `Exec` properties print no line, so naming one makes the rule unknown |
| the settings of a unit other than an inactive `.device` or `.slice` do not load (`LoadState=bad-setting`, such as a service whose drop-in empties `ExecStart`) | there: `true` for `exists`. A service with no `ExecStart` prints no `ExecStart` line, so naming it makes the rule unknown |
| `systemctl` writes no line for a property named: a name the unit does not have, such as `ExecStart` of a `.mount`, or an `Exec` property with no command | unknown, since a reader would find no value there and `allow_empty` could pass it |
| the host has no `systemctl` | unknown |
| `systemctl` fails, such as on a host that does not run systemd | unknown, with its message |
| what `systemctl` wrote is not one unit's `Property=value` lines of the properties asked: a line of a property not asked, or an `Exec` command that is not one line from `{ path=` to ` }`, as when an argument of the command holds a line break, which `systemctl` writes as it is | unknown |

A host that cannot be reached, a refused key and the other failures of `ssh` are as for a file.

#### State a tool reports

A file shows what a host is configured to do; some facts are about what it has loaded. The rules
netfilter holds are not the saved ruleset, the audit rules the kernel holds are not the rules
file, and sshd's settings once its `Include` drop-ins apply, the first value of each keyword
winning, are in no one file. Each key below runs one fixed command of the host's own tool and replies
what it writes:

| Key | The command | The reply | Read it with | What it holds |
|---|---|---|---|---|
| `nftables: {family: inet, table: crowdsec}` | `nft -j list table inet crowdsec` | `nftables/inet/crowdsec.json` | `json` (or `exists`) | one JSON object, `nftables`, a list of the table, its chains (`chain` with `name`, `type`, `hook`, `prio`, `policy`), its sets and its rules, as nft's JSON schema writes them |
| `sshd: effective` | `sshd -T` | `sshd/effective` | `regex`, a pattern that starts with the keyword in lower case | a line for each setting, the keyword in lower case, a space and its value, such as `permitrootlogin no`; a keyword of several values, such as `hostkey`, has a line for each |
| `audit: rules` | `auditctl -l` | `audit/rules` | `regex`, a value for each line | a line for each rule the kernel holds, as `auditctl` writes it, such as `-w /etc/sudoers -p wa -k scope`; no lines where it holds none |
| `ethtool: {iface: enp1s0, features: [large-receive-offload]}` | `ethtool -k enp1s0` | `ethtool/enp1s0/features` | `regex`, a pattern that starts with the feature's name | a line for each feature named, in the order `features` names them: the name, a colon, a space and the state, `on` or `off`, then ` [fixed]` where the driver cannot change it, or ` [requested on]` or ` [requested off]` where the state asked for is not the state it has, such as `large-receive-offload: off [fixed]` |
| `journal: boots` | `journalctl --list-boots -o json` | `journal/boots.json` | `json` | a list of the boots the journal holds, oldest first, each with its `index` (0 for the last, -1 for the one before), its `boot_id`, 32 hex digits, and its `first_entry` and `last_entry`, in microseconds since 1970 |
| `needrestart: services` | `needrestart -b` | `needrestart/services` | `regex`, a pattern that starts with the line's name | a `NEEDRESTART-VER` line first, then a line for each finding, such as `NEEDRESTART-SVC: ssh.service` for a service to restart, `NEEDRESTART-CONT` for a container and `NEEDRESTART-SESS` for a session, and `NEEDRESTART-KSTA` with the kernel's state |
| `systemd: manager` | `systemctl show` | `systemd/manager` | `regex`, a pattern that starts with the property | a line for each property of systemd itself, such as `RuntimeWatchdogUSec=1min` or `Version=257.13-1~deb13u1` |

The plugin builds each command itself and takes nothing else from the config: `family` is one of
`ip`, `ip6`, `inet`, `arp`, `bridge` and `netdev`, and `table` a name of letters, digits, `_` and
`-` that starts with a letter or `_`, at most 255 bytes, since `nft` parses its words as one line
of its language, where a `;` would start a second command. `sshd` takes `effective` alone and
`audit` takes `rules` alone. Any other value is refused before `ssh` starts, and the script gets
each word quoted.

`journal` takes `boots` alone, `needrestart` `services` alone and `systemd` `manager` alone.
`ethtool` takes `iface`, a name the kernel takes for an interface: 1 to 15 bytes, not `.` or `..`,
with no white space, `/` or `:`. The plugin refuses as well a `\`, a byte that is no printable
ASCII and a leading `-`. `features` names 1 to 64 features as `ethtool -k` writes them, each of
lower case letters, digits, `_` and `-`, at most 31 bytes, none twice; a name such as
`generic-receive-offload` that `ethtool` writes for a group of features is one too, and a feature
indented under its group, such as `tx-checksum-ipv4`, is replied without its tab.

`needrestart -b` writes its batch format and restarts nothing (needrestart 3.6 and 3.11, read in
its source). `NEEDRESTART-KSTA` is the kernel's state: 1 when the running kernel is the one
installed, 2 when an upgrade of the same ABI is pending, 3 when a new version is, and 0 when
needrestart cannot tell which kernel is installed, as in a container it does not detect as one
(measured, 3.11, in a pod). On a host it detects as a container it skips the kernel check and
writes no `NEEDRESTART-KSTA` line at all. A rule that asks for `1` is false on 0 and unknown where
the line is missing. Run as any user but root, needrestart scans that
user's processes alone, writes `NEEDRESTART-VER` and nothing else where none is outdated, and exits
0 (measured): a rule would read that as no service to restart. So it runs only as root, as the next
paragraphs say, and a `NEEDRESTART-PID` line, which needrestart writes only for a user who is not
root, makes the rule unknown. A rule over `NEEDRESTART-SVC` lines takes `allow_empty`, since none is
the answer it wants; the `NEEDRESTART-VER` line the reply must open with tells that answer from an
empty one.

`journalctl --list-boots -o json` lists the boots of the journal files it may read, so it runs only
as root too. A journal that rotates or is kept in memory alone (`Storage=volatile`) lists fewer
boots, never more, so a rule that every boot listed is one the maintenance log holds stays true on
it; a boot the log does not hold makes it false. journalctl 252 writes nothing and exits 0 where it
finds no journal file (measured, 252.39), and 257 exits 1 (measured, 257.13); either makes the rule
unknown, as does a list with no boot.

`systemctl show` with no unit writes systemd's own properties and needs no root. `RuntimeWatchdogUSec`
is the runtime watchdog's configured timeout: `0` while it is off, `infinity` for
`RuntimeWatchdogSec=default`, which keeps the driver's own timeout, and a time such as `1min`
otherwise (measured, 257.13). It is what is configured, not that anything pets a watchdog: systemd
logs a device it cannot open or set and goes on, so a host with no watchdog device reads `1min` too
(systemd 257's source). `WatchdogDevice` is the device systemd opened, or the one
`WatchdogDevice=` names though no open of it succeeded, and empty while neither is so (systemd 257's
source). `WatchdogLastPingTimestampMonotonic` is when systemd last pinged a device it opened,
`18446744073709551615` while it never has (measured, 257.13: a host that pings, and a user manager,
which never does), so the ping, not the device's name, shows that systemd opened one. A rule that the watchdog runs
asks for all three, as `runtime-watchdog` below does.

`ethtool -k` needs no root either (measured, ethtool 6.1 and 6.14). A feature's state is the first
word after its colon, what the interface does now: `on [requested off]` is on, though `off` was
asked for, and a pattern such as `'^large-receive-offload: (\S+)'` reads it. A pattern that takes
the rest of the line reads `off [fixed]`, which is not `off`.

The plugin gives `sshd -T` no connection (`-C`), so of the `Match` blocks it applies `Match all`
alone. Every other `Match` block is left out, even one that matches every connection, such as
`Match User *` or `Match Address *` (measured on OpenSSH 10.0p2): a drop-in that sets
`PasswordAuthentication yes` under `Match User *` turns passwords on for every user while
`sshd -T` still writes `passwordauthentication no`. A `Match LocalPort` block makes `sshd -T`
exit 255 without `-C` ("'Match LocalPort' in configuration but 'lport' not in connection test
specification"), so a rule over it is unknown. A rule over `sshd: effective` therefore says
what sshd does outside its `Match` blocks, and needs a second extractor that finds no `Match`
line, as `sshd-keys-only` below has. To read what a `Match` block of a file in the repository sets,
read that file with [`etc`](#etc) and `match:`.

These rules hold while no service holds a library an upgrade replaced and the running kernel is the
one installed, while the journal holds no boot the maintenance log does not, while systemd has
opened and pinged the hardware watchdog it is configured to pet, and while an offload a driver bug needs off stays off:

```yaml
- id: no-stale-libraries
  reason: no service still holds a library an upgrade replaced, and the running kernel is the one installed
  scope: live
  provider: baremetal
  extract:
    services: {live: {provider: baremetal, object: {host: admin@nas1, needrestart: services, sudo: true}, read: {regex: {pattern: '^NEEDRESTART-SVC: (.+)$'}}}}
    kernel: {live: {provider: baremetal, object: {host: admin@nas1, needrestart: services, sudo: true}, read: {regex: {pattern: '^NEEDRESTART-KSTA: (\d+)$'}}}}
  allow_empty: [services]
  assert: services == [] && kernel == ['1']
- id: no-unseen-reboot
  reason: the host has booted only the times the maintenance log records
  scope: live
  provider: baremetal
  extract:
    boots: {live: {provider: baremetal, object: {host: admin@nas1, journal: boots, sudo: true}, read: {json: {path: '[*].boot_id'}}}}
  assert: boots.all(b, b in ['3c0a6c56f4b14a6c9f6b5e1d2a7f0c11', '9e2d4b7a1c3f4e5d8a6b0c9f1e2d3a44'])
- id: runtime-watchdog
  reason: systemd is configured to pet the hardware watchdog, has opened it and has pinged it, so a hung kernel reboots
  scope: live
  provider: baremetal
  extract:
    watchdog: {live: {provider: baremetal, object: {host: admin@nas1, systemd: manager}, read: {regex: {pattern: '^RuntimeWatchdogUSec=(.+)$'}}}}
    device: {live: {provider: baremetal, object: {host: admin@nas1, systemd: manager}, read: {regex: {pattern: '^WatchdogDevice=(.+)$'}}}}
    ping: {live: {provider: baremetal, object: {host: admin@nas1, systemd: manager}, read: {regex: {pattern: '^WatchdogLastPingTimestampMonotonic=(\d+)$'}}}}
  allow_empty: [device]
  assert: watchdog.size() == 1 && watchdog[0] != '0' && device.size() == 1 && ping.size() == 1 && ping[0] != '18446744073709551615'
- id: lro-off
  reason: the driver corrupts frames under large receive offload, so it stays off
  scope: live
  provider: baremetal
  extract:
    lro: {live: {provider: baremetal, object: {host: admin@nas1, ethtool: {iface: enp1s0, features: [large-receive-offload]}}, read: {regex: {pattern: '^large-receive-offload: (\S+)'}}}}
  assert: lro == ['off']
```

These rules hold while the bouncer's table hooks `forward`, so a ban reaches routed traffic too,
while sshd refuses root and passwords and no `Match` block can turn either back on, and while the
kernel holds the audit rules the role installs:

```yaml
- id: bouncer-forward
  reason: the bouncer's table hooks forward, so a ban reaches routed traffic too
  scope: live
  provider: baremetal
  extract:
    hooks: {live: {provider: baremetal, object: {host: admin@nas1, nftables: {family: inet, table: crowdsec}, sudo: true}, read: {json: {path: 'nftables[*].chain.hook'}}}}
  assert: "'forward' in hooks"
- id: sshd-keys-only
  reason: sshd takes no root login and no password, and no Match block can turn either back on
  scope: live
  provider: baremetal
  extract:
    root: {live: {provider: baremetal, object: {host: admin@nas1, sshd: effective, sudo: true}, read: {regex: {pattern: '^permitrootlogin (.+)$'}}}}
    password: {live: {provider: baremetal, object: {host: admin@nas1, sshd: effective, sudo: true}, read: {regex: {pattern: '^passwordauthentication (.+)$'}}}}
    main_match: {live: {provider: baremetal, object: {host: admin@nas1, file: /etc/ssh/sshd_config}, read: {regex: {pattern: '(?i)(^[ \t"=]*m"*a"*t"*c"*h(?:[ \t="]|$)|\x00)'}}}}
    dropin_match: {live: {provider: baremetal, object: {host: admin@nas1, glob: /etc/ssh/sshd_config.d/*.conf, contents: true}, read: {regex: {pattern: '(?i)(^[ \t"=]*m"*a"*t"*c"*h(?:[ \t="]|$)|\x00)'}}}}
  allow_empty: [main_match, dropin_match]
  assert: root == ['no'] && password == ['no'] && main_match == [] && dropin_match == []
- id: audit-rules-loaded
  reason: the kernel holds the audit rules the role installs, no more and no fewer
  scope: live
  provider: baremetal
  extract:
    loaded: {live: {provider: baremetal, object: {host: admin@nas1, audit: rules, sudo: true}, read: {regex: {pattern: '^(-[aw] .+)$'}}}}
    file: {regex: {file: roles/audit/files/hardening.rules, pattern: '^(-[aw] .+)$'}}
  assert: loaded.all(r, r in file) && file.all(r, r in loaded)
```

`sshd-keys-only` reads `sshd_config` and its drop-ins as the ssh user, who may read them on Debian,
and is false where either holds a `Match` line, commented lines aside. sshd skips the blanks that
open each line of a file, keeps the line only up to its first NUL byte, and joins the next line,
its own opening blanks skipped too, to what it kept. It takes the first word of what it built as the
keyword, or its second when it opens with `=` or `""`. A word ends at a blank (a carriage return is
one), at `=`, or at the closing quote of the one pair of double quotes it may hold anywhere. So
`"Match" User *`, `Ma"tch" User *`, `"Match"User *`, `= Match User *`, and `Match`, a carriage
return, `User *` each open a Match block (measured on OpenSSH 10.0p2). The pattern finds each of the
1,257 lines sshd read as `Match` in a grid of 30,420 spellings measured there, the last above since
errata ends a line at a carriage return too. It also finds lines sshd ignores, such as `==Match`, or
refuses, such as `Match"x"`, and the rule is then false, which on such a line is the safe side.
`Ma`, a NUL, a line break and `tch User *` open a Match block too, where errata, which reads a NUL
as any other byte, sees two lines and neither a `Match` line. So the pattern also finds any NUL, and
a file that holds one never passes the rule. It is false, or unknown where the join also makes sshd
refuse the file, as `PermitRootLogin`, a NUL, a line break and ` yes` do: sshd reads
`PermitRootLoginyes`, and `sshd -T` exits 255. Past a NUL, errata's lines are no longer sshd's, and
the rule cannot tell whether a `Match` line hides there. A host with no drop-in makes the rule
unknown, since the glob matches nothing. sshd reads every file an `Include` names, in `sshd_config`
or in a drop-in, and a `Match` line in any of them turns a setting back on, so each such file needs
an extractor of its own. `auditctl -l` lists the rules the kernel holds whether auditing is on or
off, so `audit-rules-loaded` also passes on a host where `auditctl -e 0` turned auditing off.

Each command but `ethtool -k` and `systemctl show` needs root. The script runs it as the ssh user
only where that user is root, and through `sudo -n -u root` with `sudo: true`
([Reading as root](#reading-as-root)). `ethtool -k` and `systemctl show` run as the ssh user,
whoever it is, and the plugin refuses `sudo` beside `ethtool` and `systemd`. It finds the program
with `command -v` in the system's directories first, `/usr/local/sbin`, `/usr/local/bin`,
`/usr/sbin`, `/usr/bin`, `/sbin` and `/bin`, then on the ssh user's `PATH`, so a program in a
directory the user may write never takes the place of the system's.

A program the script runs through `sudo`, or names in a sudoers line, must be root's alone. The
script resolves its path with `readlink -f`, and the program and every directory above it up to
`/` must be owned by root and writable by neither group nor others. Anyone who may change one of
them could put another program in its place, which a sudoers line naming the path would run as
root. A program only the ssh user's `PATH` holds, such as one in `~/.nix-profile/bin`, fails, and
so does a NixOS store path, since `/nix/store` is writable by the group `nixbld`. The rule is then
unknown, naming the path that failed, and no sudoers line is given. The resolved path must also
end in the program's own name: a link `~/bin/auditctl` to `/usr/bin/bash` passes the walk, since
every directory on the way to `bash` is root's, and would otherwise name `bash -l` in the sudoers
line. Such a program is refused the same way. A program that a root ssh user runs itself is held to
neither check. A relative entry on the ssh user's `PATH`, such as `.`, finds a program in the
directory the script runs in, the ssh user's home; the script reads it by its absolute path and
holds it to the same checks.

The plugin checks the script's answer only for its form and the program's name. The script runs as
the ssh user, whose login shell reads that user's own startup files before it, so an ssh user who
wants root can make the answer name a program of that name anywhere. A sudoers line in a gap is the
host's word: read it before adding it, and grant only a program you know.

| What happens | The rule |
|---|---|
| the command runs and writes what its tool writes | the reader's values, at the reply's path |
| `nft` says the table is not there | `false` for `exists`, unknown for any other reader |
| `auditctl` writes `No rules` | the reply is empty, so a reader finds no value: unknown unless `allow_empty` lists the extractor |
| `auditctl` writes nothing, as it does where the audit system is disabled | unknown, with what it wrote on stderr |
| `needrestart` writes its `NEEDRESTART-VER` line alone, as it does as root in a container where nothing needs a restart | the reply is that line, so a rule over `NEEDRESTART-SVC` with `allow_empty` holds |
| `needrestart` writes a `NEEDRESTART-PID` line, which it writes only for a user who is not root | unknown |
| `journalctl` writes no boot, or nothing, as journalctl 252 does with status 0 where it finds no journal file | unknown |
| `ethtool` says the interface is not there (`no device matches name`) | unknown, with its message; ask whether an interface is there with `stat: /sys/class/net/<iface>`, `type: link` |
| `ethtool -k` lists no feature of a name `features` names | unknown, naming the feature |
| the host has no such program | unknown |
| under `sudo: true`, or for a sudoers line, the program or a directory above it is not root's alone | unknown, naming the path |
| under `sudo: true`, or for a sudoers line, the program resolves to one of another name | unknown, naming the path |
| the ssh user is not root, and the object has no `sudo: true` | skipped, with the sudoers line that grants the command, by the program's path on the host |
| `sudo: true`, and the host has no `sudo`, or `sudo -n -l -u root` says it would not run the command without a password | skipped, with the sudoers line that grants it |
| `sudo -n -l -u root` fails otherwise, in words `sudo` does not write for a refusal, or with a status other than 1 | unknown, with its message |
| the command fails, with any status, 255 included, since `sshd -T` exits 255 on an error in its config | unknown, with its message, never skipped, whatever the message says |
| what it wrote is not its tool's answer: for `nft` anything but one JSON object of `nftables` holding the table asked for and no other, for `sshd` an empty answer or a line that is not a keyword and its value, for `auditctl` an empty answer or a line that does not start with `-` | unknown, naming the line |
| what it wrote is not its tool's answer: for `needrestart` a first line other than `NEEDRESTART-VER` or a line that is no `NEEDRESTART-` line; for `journalctl` anything but one JSON list of boots, each with its four members, numbered from 0 back, no boot ID twice, so the table an older journalctl writes for `-o json` too; for `systemctl show` an empty answer, a line that is no `Property=value`, a property twice, or no `Version`; for `ethtool` a first line other than `Features for <iface>:`, a line that is no feature and its state, or a feature twice | unknown, naming the line |
| what it wrote and the reply's path come to more than `max_bytes` | unknown |

A table with many set elements, such as a bouncer's ban list, writes a large document; raise
`max_bytes` for it.

#### Pools and datasets

`zpool` and `zfs` read OpenZFS: whether the pools are healthy, and a dataset's property with where
its value comes from. Each runs one fixed command and replies a JSON document the plugin makes of
what the command writes, which `json` reads:

| Key | The command | The reply | Read it with | What it holds |
|---|---|---|---|---|
| `zfs: {dataset: rpool/ROOT/debian, property: readonly}` | `zfs get -H -p readonly rpool/ROOT/debian` | `zfs/rpool/ROOT/debian/readonly.json` | `json` (or `exists`) | the fields below |
| `zpool: status` | `zpool status -x` | `zpool/status.json` | `json` | `imported`, `false` where `zpool` says no pools are available and `true` otherwise; `unhealthy`, a record of each pool `zpool status -x` reports, with its `name` and `state` |

`zfs` holds these fields, each a string:

| Field | What it holds |
|---|---|
| `name`, `property` | the dataset and the property, as asked |
| `value` | the value as `zfs get -p` writes it: numbers in bytes and seconds, `on` and `off`, a path or `none`. Empty where the property has no value on the dataset, such as `origin` on a file system that is no clone, which `zfs get` writes as `-` in both the value and the source |
| `source` | `local`, `default`, `inherited`, `temporary` (set by a mount option), `received` (set by `zfs receive`), or `none` for a property no one sets, such as `used` |
| `inherited_from` | for `inherited`, the dataset the value comes from; empty for any other source |

These rules hold while every pool is imported and none is unhealthy, and while the boot dataset is
read only by a setting of its own, which no change to a parent can take back:

```yaml
- id: pools-healthy
  reason: every pool is imported and zpool reports none unhealthy
  scope: live
  provider: baremetal
  extract:
    imported: {live: {provider: baremetal, object: {host: admin@nas1, zpool: status}, read: {json: {path: imported}}}}
    unhealthy: {live: {provider: baremetal, object: {host: admin@nas1, zpool: status}, read: {json: {path: 'unhealthy[*].name'}}}}
  allow_empty: [unhealthy]
  assert: imported == ['true'] && unhealthy == []
- id: boot-readonly
  reason: the boot dataset is read only by its own setting, which no parent can take back
  scope: live
  provider: baremetal
  extract:
    readonly: {live: {provider: baremetal, object: {host: admin@nas1, zfs: {dataset: rpool/ROOT/debian, property: readonly}}, read: {json: {path: value}}}}
    source: {live: {provider: baremetal, object: {host: admin@nas1, zfs: {dataset: rpool/ROOT/debian, property: readonly}}, read: {json: {path: source}}}}
  assert: readonly == ['on'] && source == ['local']
```

`zpool status -x` reports every pool that is not healthy and none that is, and writes `all pools are
healthy` when it reports none. A pool it reports may still be `ONLINE`: a pool with data errors, or
with a device that needs attention while the pool runs on, is reported in that state, so a rule
reads `unhealthy` as a list of names to be empty, never its states as `ONLINE`. Feature upgrades
the pool has not taken are not reported. Where no pool is imported, as on a host whose pool failed
to import at boot, `zpool` writes `no pools available` on stderr and nothing on stdout, and the
reply's `imported` is `false`, never all pools healthy: a rule that wants the pools there asks for
`imported` too. `zpool status -x` does not say how many pools there are, so a host with two pools,
one of which failed to import, has `imported` `true`; read the dataset of each pool with `zfs` and
`exists` to ask after each.

The plugin checks each name before `ssh` starts. A `dataset` is a file system or a volume as ZFS
names one: the pool, which starts with a letter and is not `mirror`, `raidz` or `draid`, then names
after each `/` of letters, digits, `_`, `.` and `-`, none empty, `.` or `..`, at most 255 bytes, and
239 for the pool. ZFS also takes a colon and a space in a name, which the plugin refuses, since
sudoers reads them as syntax in a command's arguments, and so does `errata.lock`. A snapshot and a
bookmark are refused too. A `property` is a native property's name, lower case letters, digits and
`_` that start with a letter, and not `all`; a user property, which holds a colon, is refused. Write
the property as `zfs` names it: `zfs get compress` writes `compression`, and the rule is unknown,
naming the full name.

`/dev/zfs` lets any user ask both commands (OpenZFS's udev rule makes it `0666`), so each runs as the
ssh user, whoever that is, and needs no `sudo`. A host that keeps `/dev/zfs` to root needs `sudo:
true`, which runs the command through `sudo -n -u root` as for the keys above ([Reading as
root](#reading-as-root)). The readers follow the lines `zpool_main.c`, `zfs_main.c` and
`libzfs_util.c` print in OpenZFS 2.2.7 and 2.3.4, which agree on each of them.

| What happens | The rule |
|---|---|
| `zfs get` writes the property | the reader's values, at the reply's path |
| `zfs get` says the dataset does not exist (`cannot open '<dataset>': dataset does not exist`), for a pool that is not there too | `false` for `exists`, unknown for any other reader |
| `zfs get` writes nothing, as for a property it does not have, when it writes `No such property` on stderr and exits 0 | unknown, with its message |
| `zfs get` writes another dataset or property than the one asked for, an empty value, more or fewer than four fields or one line, or a source it does not write | unknown, naming what it wrote |
| `zfs get` writes `inherited from` and a dataset that is not above the one asked for, or a source of 127 bytes, where `zfs get` cuts it, so the name may be another dataset's | unknown |
| `zpool status -x` writes `all pools are healthy` | `imported` is `true` and `unhealthy` is empty |
| `zpool status -x` writes nothing, and `no pools available` on stderr, as a line of its own after any Banner sshd sends | `imported` is `false` and `unhealthy` is empty |
| `zpool status -x` writes nothing, with no such line on stderr | unknown |
| a report that does not open on a pool's name and its state, a state `zpool` does not write, or a pool with no blank line before it | unknown, naming the line |
| either command fails, as where the ZFS module is not loaded | unknown, with its message |

A login that lands in a container sees the pools and datasets the container is given, and may see
none: `zpool` then says no pools are available, and `zfs get` that the dataset does not exist, which
`exists` reads as `false`, though the dataset may be there outside the container.

#### Reading as root

Some files need root to read, such as `/etc/shadow` or a file under `/root`. With `sudo: true`
beside `file`, the plugin reads the file through `sudo` and runs exactly this on the host, with the
path as the config writes it:

```sh
sudo -n -u root cat -- /etc/shadow
```

Nothing else runs through `sudo` but the fixed command of `nftables`, `sshd`, `audit`, `zfs`, `zpool`,
`journal` and `needrestart`, below. `stat`, `glob`, `sysctl`, `kernel`, `unit`, `package`, `ethtool`
and `systemd` refuse `sudo`; name a root
only sysctl by its file, such as `file: /proc/sys/kernel/kptr_restrict`. The script first looks at
the path as the ssh user: a directory or another file that is no regular file is unknown, and
nothing at the path is no file, as without `sudo`. It runs `sudo` when the user finds a regular file
there, whatever its mode, and when the user may not search a directory on the way, since root can.

`-n` never prompts. A `sudo` that would ask for a password, that the sudoers rules do not let run
the command, or that the host lacks skips the rule, and the gap gives the sudoers line that is
missing. Grant each path on its own line, for the ssh user:

```text
admin ALL=(root) NOPASSWD: /usr/bin/cat -- /etc/shadow
admin ALL=(root) NOPASSWD: /usr/bin/cat -- /root/.ssh/authorized_keys
```

Write `cat` by the path the host has it at, which `command -v cat` prints there: `/usr/bin/cat`
on most systems, `/bin/cat` on Alpine, whose `cat` is busybox's. The gap's line writes
`/usr/bin/cat`, and says so. A path read with `sudo` holds no `,` and no `:`, which sudoers reads
as syntax in a command's arguments: the line for `/root/x,/bin/sh` would grant `/bin/sh` beside
the file, and the plugin refuses such a path before `ssh` starts.

`cat` follows links, and sudoers matches the path as text. A rule for
`/home/admin/app.conf` lets `admin` replace that file with a link to `/root/.ssh/id_ed25519` and
read the key through it, and so does any directory on the way that a user other than root may
write. Grant only paths whose file and every directory on the way belong to root and no other
user may write, such as `/etc/shadow`. The sudoers rule is the boundary, and a rule can watch it:
a [`stat`](#a-paths-type-mode-and-owner) of the file and of each directory on the way, asking that
`uid` is `0` and that no `mode` lets the group or others write, says when that stops holding.

The script writes a mark of its own, `errata-baremetal:sudo`, before `sudo` runs, and the plugin
takes the file only when `sudo` then exits 0, so a refusal is never read as an empty file. When
`cat` runs as root and fails, as for a file that is not there under a directory only root may
search, the rule is unknown with `cat`'s message.

The trust is wider than the ssh user's. A config change that adds `sudo: true` reads that path as
root with whatever the sudoers rule grants. A rule that names `cat` alone, with no path, lets any
change to the config read any file of the host, `/etc/shadow` and every private key among them;
name the paths. errata adds a second check: each path read through `sudo` must be in
[`errata.lock`](#erratalock), which `errata plugin sudo` writes from the config, so the review of
a change that widens root reads shows the lock's new line beside the config's.

| What happens through `sudo` | The rule |
|---|---|
| `sudo` runs `cat`, which reads the file | the reader's values, at the reply's path |
| nothing is at the path, and the ssh user can tell | `false` for `exists`, unknown for any other reader |
| `sudo` asks for a password, refuses the command, or is not on the host | skipped, with the sudoers line that grants it and where to look for `cat` |
| `cat` fails as root, such as for a file that is not there under `/root` | unknown, with `cat`'s message |
| `errata.lock` does not record the path for `baremetal` | unknown, naming the path and `errata plugin sudo` |

With `sudo: true` beside `nftables`, `sshd`, `audit`, `zfs`, `zpool`, `journal` or `needrestart`, the
plugin runs that key's command through `sudo` with its exact argument vector, the program by the path
the host has it at:

```sh
sudo -n -u root /usr/sbin/nft -j list table inet crowdsec
sudo -n -u root /usr/sbin/sshd -T
sudo -n -u root /usr/sbin/auditctl -l
sudo -n -u root /usr/sbin/zfs get -H -p readonly rpool/ROOT/debian
sudo -n -u root /usr/sbin/zpool status -x
sudo -n -u root /usr/bin/journalctl --list-boots -o json
sudo -n -u root /usr/sbin/needrestart -b
```

A sudoers line with the arguments grants that command and no other use of the program, since sudo
then matches the arguments as written:

```text
admin ALL=(root) NOPASSWD: /usr/sbin/nft -j list table inet crowdsec
admin ALL=(root) NOPASSWD: /usr/sbin/sshd -T
admin ALL=(root) NOPASSWD: /usr/sbin/auditctl -l
admin ALL=(root) NOPASSWD: /usr/sbin/zfs get -H -p readonly rpool/ROOT/debian
admin ALL=(root) NOPASSWD: /usr/sbin/zpool status -x
admin ALL=(root) NOPASSWD: /usr/bin/journalctl --list-boots -o json
admin ALL=(root) NOPASSWD: /usr/sbin/needrestart -b
```

Never grant the program alone: `nft` with any arguments flushes the firewall, `auditctl` turns
auditing off, `journalctl --vacuum-time` deletes the journal, and `needrestart -r a` restarts
services. `errata.lock` records each command as its words, the program by its name, such as
`baremetal sudo nft -j list table inet crowdsec`, and `errata plugin sudo` writes those lines as it
writes paths, so the review of a change that runs another command as root shows the lock's new line
(ADR 0039).

`-u root` names root for every read through `sudo`, the file's `cat` and each command alike, and
for the `sudo -n -l -u root` check before it. Without it `sudo` runs the command as the user
sudoers' `runas_default` names, which a host may set to someone other than root. With `Defaults
runas_default=nobody` and a line that grants the command to `nobody` as well,
`sudo -n /usr/sbin/needrestart -b` runs as `nobody`, writes its version line alone and exits 0,
which is root's answer on a host with nothing to restart; `sudo -n cat -- /etc/shadow` is refused
(measured, sudo 1.9.16p2 and 1.9.13p3). The `(root)` in the sudoers lines above matches `-u root`.

Before it runs the command, the plugin asks `sudo -n -l -u root` with the same program and
arguments whether `sudo` would run it. Only that answer can skip the rule. It is a skip when the check
exits 1 and writes nothing on stderr, as it does where the sudoers lines grant another argument
vector alone, or writes one of `sudo`'s refusals (a password is required, a terminal is required,
interactive authentication is required, the user may not run the command, or is not in the
sudoers file). Any other failure of it is unknown with its message. Where the command wants a
password, sudo-rs before 0.2.9 writes `interactive authentication is required` only when PAM's
auth stack fails with an authentication error. Debian 13's stock `common-auth`, which ends in
`pam_deny`, fails that way (measured, sudo-rs 0.2.5), so there the rule is skipped with the line
that grants it. Another stack may write a `PAM error` instead, which any fault of PAM writes too,
and the rule is unknown. sudo-rs 0.2.8, which Ubuntu 25.10 ships, handles the failure the same
way in its source; it was read there, not run. With `Defaults noninteractive_auth`, sudo-rs 0.2.16 lets PAM ask and
writes `Interaction is required`, or `maximum 1 incorrect authentication attempts` where
`passwd_tries=1` is set too (measured), so the rule is unknown, the safe side. Once `sudo -n -l -u root`
has said yes, a failure of the command is the command's own and unknown, whatever its stderr says:
`sshd -T` writes the config's paths there, and a `HostKey` path holding `a password is required`
must not skip the rule.

These sudoers set-ups make `sudo -n -l` and the run disagree (measured with sudo 1.9.16p2,
sudo-rs 0.2.5 and sudo-rs 0.2.16):

- `listpw=always`, or `listpw=all` where any line wants a password, makes `sudo -n -l` ask for
  one, so every read through `sudo` is skipped, though the run would work. This is sudo 1.9's
  alone: sudo-rs has no `listpw`.
- Where `sudo -l` lists the command without a password and a later line wants one for it, such
  as a `NOPASSWD` line in `/etc/sudoers` above `%sudo ALL=(ALL:ALL) ALL`, the run asks for a
  password and the rule is unknown, since sudoers takes the last line that matches. Put the
  `NOPASSWD` line in `/etc/sudoers.d`, which Debian includes last.
- A line that wants a password for the command beside a `NOPASSWD` line for another command, or
  `listpw=never` beside a line that wants a password, also makes `sudo -l` list the command and
  the run ask for a password, so the rule is unknown.

#### A package

`package` asks the host's package managers for the version installed: `dpkg-query -W` where the host
has `dpkg-query`, and `rpm -q` where it has `rpm`, each found by `command -v`. A host with both is
asked through both: Fedora and EPEL package `dpkg` as an ordinary tool, and Debian packages `rpm`;
the manager that does not manage the host knows none of its packages. dpkg's version is `Version`,
with its epoch and Debian revision, such as `1:9.2p1-2+deb12u3`; rpm's is `EPOCH:VERSION-RELEASE`,
with the epoch only where the package has one, such as `8.7p1-38.el9` and `1:3.5.9-1.el9_9`; an
epoch of 0, which Rocky's perl packages set, is left out, as dpkg leaves it out. The reply is one
file under `package/` and the name, such as `package/nginx`, holding the version alone. The name
must be a package name by dpkg's rule (lower case letters, digits, `+`, `-` and `.`, two characters
at the least, with an architecture after `:`, such as `libc6:amd64`) or by rpm's (letters, digits,
`.`, `_`, `+` and `-`, starting with a letter, a digit or `_`, with an architecture after `.`, such
as `bash.x86_64`). The plugin refuses any other before `ssh` starts, and `:any` and `:native` too,
which `dpkg-query` reads as no package: leave the architecture off to read every architecture's. On
a host with one manager it refuses a name of the other's form once the host answers.

To compare the version with one a file pins, read the whole reply and agree under
`compare: semver` with `syntax: deb` on a dpkg host or `syntax: rpm` on an rpm host, which
order versions as dpkg and rpm do (see [`compare`](#compare)):

```yaml
- id: nginx-matches-image
  reason: the NAS runs the nginx release the image pins
  scope: live
  provider: baremetal
  extract:
    host:  {live: {provider: baremetal, object: {host: nas1, package: nginx}, read: {regex: {pattern: '^(.+)$'}}}}
    image: {regex: {file: Dockerfile, pattern: 'nginx=(\S+)'}}
  agree: [host, image]
  compare: semver
  syntax: deb
```

Under `syntax: deb` a version stands for itself, revision and all, so the pin holds the
Debian revision, as `apt-get install nginx=1.22.1-9+deb12u2` does; a pin of `1.22.1` agrees
with no installed `1.22.1-9`. A security floor, such as `Depends: nginx (>= 1.22.1-9+deb12u2)`
in a `debian/control`, is a range the host's version satisfies, and `1.22.1-9+deb12u10` does.
Under `syntax: rpm` a pin without its release, such as the `1.22.1` of `dnf install
nginx-1.22.1`, agrees with every release of it, `1.22.1-3.el9_2` among them. A reply that is
no version of the syntax, such as `git20230101-1`, makes the rule unknown with the reason.

A package that is not installed is a reply of no file, as nothing at a path is: `false` for
`exists`, so a rule can say that a package stays off a host, and unknown for any other reader,
whatever `allow_empty` says. Leave `allow_empty` off the version: with a pattern narrower than
`^(.+)$` it passes a version the pattern does not match, which leaves the rule one value to agree
with itself.

| What the package managers say | The rule |
|---|---|
| one manager: dpkg `installed`, `triggers-pending` or `triggers-awaited`, or rpm a package of this name | the reader's values over that version |
| every manager asked: dpkg knows no such package, or has it `not-installed` or removed with its configuration kept (`config-files`); rpm says it is not installed and writes no error, or the host has no rpm database: the directory that would hold it (`rpm --eval %_dbpath`) is not there, or is empty | `false` for `exists`, unknown for any other reader |
| both dpkg and rpm have it installed | unknown, since no one version is the host's |
| dpkg has it half way, such as `unpacked` or `half-configured` | unknown, since its files may or may not be there |
| one manager has it installed in more than one version, such as for two architectures or two kernels side by side | unknown; where the versions differ by architecture, name one, as `libc6:amd64` or `bash.x86_64` |
| the host has neither `dpkg-query` nor `rpm` | skipped |
| the ssh user may not read the package database: `dpkg-query` cannot open its status file, or `rpm` cannot open its database | unknown, with what the query wrote |
| a query fails otherwise, exits 0 and writes nothing, or writes more than 4096 bytes | unknown, with what it wrote |

rpm that cannot open its database still says the package is not installed, and says why only on
stderr, so the plugin reads rpm's stderr with its answer: without that, an installed package would
read `false`. rpm makes a database where it finds none: Debian 12's `rpm` keeps it in the user's
home, `~/.rpmdb`, and makes one of 217 KB on the first query, and Debian 13 installs `rpm` with an
empty `/var/lib/rpm`, which root's first `rpm` fills. So the plugin first asks rpm where its
database is, `rpm --eval %_dbpath`, which writes nothing, and runs no query where that directory is
not there or is an empty directory the ssh user may list: the host has no rpm database, and a
package is not installed through rpm. It reads the directory as not there only when its parent is a
directory the user may search, and only for an absolute path of letters, digits and `/._+@-`, the
`@` for a home such as `/home/u@corp.example`, which realmd and SSSD make. For any other path it
runs the query, as for a directory that holds a database, so on Debian 12 a home whose path holds a
space gets a `~/.rpmdb`. An ssh user whose home is not there, such as `/nonexistent`, makes every
package read on Debian 12 unknown: rpm cannot open the database it would keep there. A query of a
database that is there writes nothing for a user other than root; for root, rpm updates its SQLite
index, `rpmdb.sqlite-shm`. The script checks the path's letters with `tr`, and on a host without
`tr` it takes the path as rpm gives it.

On RHEL and its rebuilds `dnf` keeps up to `installonly_limit` kernels, 3 by default, so
`package: kernel` is unknown on any host that has taken a kernel update.

### The `kubernetes` plugin

`errata-ext-kubernetes` speaks protocol 2 and provides render, which the
[`rendered`](#rendered) kind asks, and read, which the [`live`](#live) kind asks. It renders with
Helm's and Kustomize's Go libraries in its own process: no `helm` or `kustomize` program, no
cluster and no network.

A `dir` that holds `Chart.yaml` is a Helm chart, rendered as `helm template` would with the chart's
vendored dependencies under `charts/`. It reads three settings: `release`, the release name
(`release` when left out); `namespace`, the release's namespace (`default`, but not for
[`applied`](#applied)); and `values`, the
values files in order, a later one overriding an earlier one. A chart that calls `lookup` is
refused, since `lookup` reads a cluster. So is a chart whose `Chart.yaml` names a dependency its
`charts/` directory does not hold. errata reads only files git tracks, so commit the archive
`helm dependency build` writes under `charts/` (with `git add -f` where `.gitignore` leaves `charts/`
out) and list it in `files`.
A `values.schema.json` holds the values to it as Helm does, but a `$ref` to anything outside the
schema itself, a URL or another file, is refused. Each object is at the template it came from.
errata loads the files sent as `helm install` loads a chart's directory: it leaves out each file the
chart's `.helmignore` matches, each file under a directory it matches, and each hidden file under
`templates/`; it trims a byte order mark from the start of every file. The `.helmignore` is
under `dir`, so `files` names it (see [`rendered`](#rendered)), and a file it leaves out is
still sent.

Some of a chart's output is not a function of the files errata sent, so errata cannot vouch for
it. That output is what a template writes from a random function (`randAlphaNum`, `uuidv4`,
`genCA` and the other key and certificate functions), from `keys` and `values`, which return a
map's entries in Go's random order, from the clock (`now`, `date`, `ago` and the
rest), from a host lookup or an `os` path function, from `.Capabilities`, the Kubernetes version and
API versions Helm assumes with no cluster, or from `.Release.IsUpgrade`, `.Release.IsInstall` and
`.Release.Revision`, which a cluster's release history decides. Comparing renders can show that a
value varies but never that it does not: a template that branches on `randInt` takes the same
branch in two renders half the time. So the plugin renders once and reads each template's parse
tree. Every object of a template is not literal when the tree can reach any of these, on any
branch, through the templates it includes with `include` or `template`, and through `tpl`. Three
more things count as reaching them, since errata cannot see where they lead: an `include` whose
name is not written out, a `tpl` over a string that is not written out, such as
`tpl .Values.x .`, and the root of the values, `.Release` or `.Subcharts` handed whole to a
function, written out or branched on, since each holds the Capabilities and the release.

errata follows the root into a named template by what the template reads of it. A helper handed
the root, as in `include "x.host-users" $`, or a dict that holds it, as in
`include "x.volume" (dict "root" $ "claim" "data")`, reaches what it reads: `.root.Values.mode`
reaches the values alone, and `.claim` writes out a string, so neither marks the template. A
helper that writes out `.root` or `.root.Release`, ranges or branches over it, hands it to a
function such as `toYaml`, `get` or `merge`, or reads `.root.Capabilities` marks it as the
template itself would. A dict whose key is not written out, such as `(dict .Values.k $)`, may
hold the root under any key, and so may a value a variable takes from both the root and a dict;
each counts as the root whole. The checksum idiom
`{{ include (print $.Template.BasePath "/configmap.yaml") . | sha256sum }}` names one template
of the chart, which errata reads in its place: the annotation reaches only what that template
reaches. The name must be `print` of the root's `.Template.BasePath` and a path written out; any
other computed name, `printf` among them, may name any template and marks it. A template that
changes its `.Template`, by `set`, `merge` or a helper it hands the root to, marks it too, since
the base path then names another template.

Helm hands every template of a render the same `.Values`, `.Chart` and `.Release`, and renders the
templates one after another, so a template that changes them changes what a later template reads.
When a template that is not literal, or a helper it includes, calls `set`, `unset`, `merge`,
`mergeOverwrite`, `mustMerge` or `mustMergeOverwrite` on a value that may be part of the root,
every template of the render is not literal, the subcharts' included. Such a value is a field of
the root, such as `.Values` or a map inside it, or a variable, a dot or a dict holding one. It is
also the element of a `range` over a dict that holds one, as `$v` in `range $k, $v := dict "a"
.Values.a`, and a value read out of a dict whose key is not written out, as in `dict $name
.Values.a`. `set .Values "password" (randAlphaNum 16)` in one template marks a second template that
writes out `.Values.password`. So does such a call that puts a part of the root into a dict, since
a later call can change the root through it. So do a `tpl` over a string that is not written out or
that defines a template, and an `include` whose name is not written out, when the data they are
handed holds a part of the root. A template that calls them only on a dict it built, as in `set $d
"a" (randAlphaNum 6)` with `$d := dict`, marks nothing else. Neither does a literal template that
writes into the values, as in `set .Values "x" "fixed"`: it writes only what the files decide. A
partial, a file whose name starts with `_`, is not rendered, so what its text outside a `define`
calls marks nothing.

A template that reads the chart's own files through `.Files` counts as reaching them too, unless
errata can hold the read to the files it was sent. Helm renders `""` for a file the chart does
not hold, while the chart on the cluster's side may hold it. So `.Files.Get`, `.Files.GetBytes`
and `.Files.Lines` of a path errata was not sent mark the template, and so does a path that is
not written out and `.Files` read any other way, such as `.Files.AsConfig`. Every `.Files.Glob`
marks the template, so the ConfigMap idiom `(.Files.Glob "conf/*").AsConfig` from Helm's own
docs is not literal: the chart on the cluster's side may hold a file the pattern matches that git
does not track, such as a dependency's archive, and errata cannot tell from the files it was sent
whether a pattern matched them all. A named template that reads a file is held to the files of the
chart whose root it is handed.

Where a template's only varying output is a value that cannot change the YAML around it, the plugin
marks the path that value is written to, not the whole object, for an errata that speaks protocol
6 ([plugin protocol](plugin-protocol.md#protocol-6)). With `rollme: {{ randAlphaNum 5 | quote }}`
in a Deployment, a value read at `metadata.annotations.rollme` is not literal and the container's
`securityContext` is literal. That holds when the varying output is an action whose last function,
before any `quote` or `squote`, is one of `sha1sum`, `sha256sum`, `sha512sum`, `adler32sum`,
`uuidv4` and `randInt`, or `randAlpha`, `randAlphaNum` and `randNumeric` with a count written out
above 0; `b64enc`, `b32enc` and a count that is not written out need a `quote` or `squote`, since
an empty text can change the YAML. The action may not declare a variable, call `set`, `unset`, a
merge or `tpl`, or include a template with data other than the root. Nothing else in the template,
or in a template it includes, may reach a value errata cannot vouch for, and no template of the
render that does may change the values. The checksum idiom over a template that writes a random
value is such an action. The plugin then renders the chart a second time with a marker in place of
each such action, and marks the paths where the markers land. It marks the whole object instead
when the two renders differ anywhere else, when a marker lands in a key, in `apiVersion`, `kind`,
a `name` or a `namespace`, or lands in no value at all, such as in a YAML comment. A branch on a
random value, `{{ if eq (randInt 0 2) 0 }}`, is no such action, so it marks the whole object. An
errata that speaks only protocol 5 or older gets the whole object marked, as before.

errata does not read for a value that prints as a memory address, which differs on every render:
`printf "%p"`, or `.Chart` written out whole when the chart names maintainers or dependencies.
`toYaml .Chart` writes the values, not the addresses.

The mark's grain is the template file: it falls on every object of the template, not only on the
one that holds the value, so the `rollme: {{ randAlphaNum 5 | quote }}` annotation that rolls a
Deployment on each upgrade makes that Deployment's image tag not literal too, and so does a
checksum of a template that reaches one of these. A chart that writes its values through `tpl`
over a string it does not write out, as many library charts do, is not literal wherever it does.
Split a value you want literal into a template of its own that reaches none of these.

errata adds the annotation `errata/not-literal: "true"` to each such object in the plugin's reply
and removes it as it reads the reply. A chart that writes an `errata/not-literal` annotation of its
own loses it the same way, so a rule that reads annotations does not see it, and with the value
`"true"` the annotation makes its object not literal.

A `dir` that holds `kustomization.yaml`, `kustomization.yml` or `Kustomization` is a kustomization,
rendered as `kustomize build` would. It reads no settings. Every location a kustomization names
must be a file or directory errata sent, the locations in the configs of `generators`,
`transformers` and `validators` included. A URL is refused before Kustomize runs. So is a
location Kustomize reads as a git address, such as `github.com/org/repo`, even when a directory of
that name was sent, since Kustomize would try to clone it first; name a vendored base by a path
that starts with `./`. `helmCharts` and a `HelmChartInflationGenerator` config are refused, since
Kustomize would fetch the chart. Each object is at the resource file it came from.

Its predict, which the [`applied`](#applied) kind asks, sends each object to the cluster the
kubeconfig names as a server-side apply with `dryRun=All`, and returns the object the API server
would store. It reads three settings: `field_manager`, the field manager the apply runs under;
`namespace`, the namespace of a namespaced object that names none, as a reconciler's destination
namespace is; and `force`, `true` or `false`, which says whether the reconciler deletes and
recreates an object it cannot apply (below). `field_manager` is required and has no default: name
the manager your reconciler applies as, `argocd-controller` for Argo CD, `kustomize-controller` for
a Flux Kustomization or `helm-controller` for a Flux HelmRelease. An apply under another
reconciler's manager keeps the fields your reconciler's apply would remove and reports each as kept
([Fields git cannot remove](#fields-git-cannot-remove)), so every value the rule reads could be
wrong. A predict that names none makes the rule unknown, naming those three, and asks the cluster
nothing (an entry whose files match nothing sends no predict).
A chart is applied in the namespace it is rendered for: an `applied` entry's chart
renders for its `namespace` setting, or the predict's when it names none, and a predict that names
none applies in the render's. Two that disagree, and a chart with neither, make the rule unknown,
since a template that writes `.Release.Namespace` would otherwise name a namespace the predict does
not apply in. That holds for every chart, even one whose objects are all cluster scoped, since
the namespace is chosen before the chart renders. A kustomization reads no setting and renders as it
is, and its objects that name no namespace go to the predict's, as `kubectl apply -n` puts them. A
namespaced object with no namespace from either is an error. The apply forces conflicts, as a
reconciler's does, so the result is what the reconciler's apply would store.

The prediction is a server-side apply's, exact for a reconciler that applies server side: Flux, or
Argo CD with `ServerSideApply=true`. Argo CD's default client-side apply deletes a field the
repository dropped, which a server-side apply keeps, so an object whose live copy shows a
client-side apply, by the `kubectl.kubernetes.io/last-applied-configuration` annotation or an
`Update` entry of the field manager in `managedFields`, is an error. Both signs stay on an object
after its reconciler switches to server-side apply, so the error stays until they are removed,
which its message names. An object the cluster does not hold yet shows neither, and there the
prediction differs from a client-side create only in that annotation, which a rule reading
`metadata.annotations` would miss.

The plugin never applies anything. Before each group and version's first patch it reads the
`APIService` `<version>.<group>` and refuses a kind whose `APIService` names a service: an
aggregated API server is proxied to, and Kubernetes does not hold it to `dryRun`. A read of the
`APIService` that fails or is refused is an error too. A predict sends only a `GET` or a `PATCH`
whose query asks `dryRun=All`, and refuses any other request before it leaves the process. As a
read does, it also refuses one that upgrades the connection, watches, follows a log or reaches past
the objects of a resource.

No cluster, a server that does not answer, a refusal of the credentials, and the authorizer's
refusal to patch or create the resource are a gap.

The dry run passes the object through the validation and admission an apply meets, so some of its
refusals are the reconciler's sync failing on every retry. The plugin replies with a refusal, which
makes false a rule that selects a refused object, only for kube-apiserver's own refusal of a change
to an immutable field of a kind it serves as one of its own, which rests on the object and its live
copy alone ([ADR 0027](adr/0027-an-apply-the-server-refuses-is-an-erratum.md)). It takes a refusal
when all of these hold:

- the kind's `APIService` carries the label `kube-aggregator.kubernetes.io/automanaged: onstart`,
  which kube-apiserver sets on its own groups, and not `"true"`, which it sets on a
  CustomResourceDefinition's;
- the Status has reason `Invalid`, details naming the object, and causes that are each an
  immutable field's: a `FieldValueInvalid` whose message ends `: field is immutable`, or a
  `FieldValueForbidden` whose message starts `Forbidden: field is immutable`;
- the message starts `<kind>.<group> "<name>" is invalid: `, as validation writes it, so no
  admission webhook's denial, which starts `admission webhook "<name>" denied the request`, is
  one;
- the live copy, which the plugin reads with a `GET`, shows no client-side apply (the
  `kubectl.kubernetes.io/last-applied-configuration` annotation, or an `Update` entry of the field
  manager), has no `metadata.deletionTimestamp`, and sets no `spec.ttlSecondsAfterFinished`, so
  the reconciler's retry meets it as the dry run did.

Examples are a `Job`'s `spec.template`, a `Deployment`'s selector changed ("field is immutable"),
an immutable `ConfigMap`'s data, and on kube-apiserver v1.37 and later a `StatefulSet`'s
`serviceName`, `podManagementPolicy`, `volumeClaimTemplates` or `selector`.

The refusal names each object the server refused, at its file and place there, with the server's
message; an object it refuses does not stop the others. Every other failure is an error, which
makes the rule unknown, never false:

- every admission webhook's denial, Kyverno's and Gatekeeper's among them, since a webhook may
  decide on a policy or an object that another entry of the push changes;
- any other validation refusal of a built-in kind, such as a value out of range or one field
  checked against another, since a mutation before it, such as `LimitRanger`'s default limits, may
  have written what it checks; kube-apiserver v1.36 and older refuse a change to a
  `StatefulSet`'s spec in such other words ("updates to statefulset spec for fields other than"),
  so it is among them there;
- Pod Security's refusal, since the namespace's label sets it;
- every ValidatingAdmissionPolicy denial;
- a custom resource's validation, since its CRD may change in the same push;
- a refusal that rests on state the apply changes or that changes with time: an exceeded quota, a
  Service's port or IP that another Service holds ("provided port is already allocated"), a quota
  whose usage is not known yet, a namespace being terminated or not found, an admission plugin not
  ready;
- a webhook that does not support dry run or could not be called, a LimitRange's refusal, a
  timeout, too many requests, a conflict and an internal error;
- a 403 or a 422 whose body is no Status.

A mutating webhook runs before validation and can change the object. A change the repository
makes to an immutable field is refused whatever a mutation writes elsewhere, so errata takes that
refusal all the same.

A refusal of an object the reconciler deletes and recreates is an error too, since a create is a
request the server may let through: an object with Flux's annotation
`kustomize.toolkit.fluxcd.io/force: enabled`, or with Argo CD's `argocd.argoproj.io/sync-options`
holding `Replace=true` or `Force=true`; and a hook, an object annotated `helm.sh/hook` or
`argocd.argoproj.io/hook` with any value, which Helm and Argo CD delete and create again on each
run. The reconciler's own setting is not in the objects, so when
the reconciler recreates objects, write `force: true` under the entry's `predict`: when the Flux
Kustomization sets `spec.force: true`, the Argo CD Application's sync options hold `Replace=true`,
or Helm runs with `--force`. Without it errata reports a change to an immutable field as false,
which is wrong for such a reconciler.

A cluster scoped object that names a namespace, and a kind the cluster does not serve, are errors
too.

The plugin links packages of Helm and Kustomize that can open files, start programs and reach the
network, so it does not follow the rule that holds errata's other plugins to the packages that do
none of these. It stays offline by what it refuses, above. Before a render it also puts an HTTP
transport that refuses every request in place of Go's own, empties its `PATH`, and points its HTTP
proxy at a closed port ([ADR 0024](adr/0024-the-kubernetes-plugin-stays-offline-by-guards.md)).

errata gives a render 60 s and reads at most a reply the files' `max_bytes` bounds, then kills the
plugin. The plugin refuses output past `max_bytes` itself, as soon as Helm or Kustomize returns
it, and stops a render whose heap grows past 64 MiB and 8 times `max_bytes` over what it held
before. Each refusal is the render's error, so the rule is unknown with the plugin's message.

The heap bound is the tighter one for a chart of many small objects, since parsing and writing
them back takes about 24 bytes of heap for each byte of output. At the default `max_bytes` of
32 MiB, one template of small ConfigMaps rendered 14 MiB of output in 26 s with the heap 319 MiB
up, and was refused at 24 MiB, where the render alone would have taken 45 s and 463 MiB (one run
of each). So such a chart renders up to a little under half of `max_bytes`, and the
60 s ends it before `max_bytes` in any case. Raise `max_bytes` to render a larger one, if it
renders within the 60 s.

A read reaches the cluster with client-go, through the kubeconfig its default loading rules find:
`KUBECONFIG`, else `.kube/config` in the home directory, else a pod's service account. The plugin's
describe reply names the variables those rules read, `KUBECONFIG`, `HOME`, `USERPROFILE`,
`HOMEDRIVE`, `HOMEPATH`, `KUBERNETES_SERVICE_HOST` and `KUBERNETES_SERVICE_PORT`, and errata passes
them to read alone, so the lock records them at install. An exec credential plugin the kubeconfig
names runs with only those variables and no `PATH`, so one that needs more fails and the rule is
unknown. The plugin maps a kind to its resource from the cluster's own discovery, so a custom
resource reads as a built in kind does. Every request it sends is a GET: the plugin refuses any
other method before it leaves the process. A request times out after 20 s and the whole read after
50 s. The read's code is in a package the render does not link, so a render still reaches no
network ([ADR 0025](adr/0025-the-kubernetes-plugin-reads-a-cluster-through-a-package-render-cannot-link.md)).

A read also reports the Argo CD Application that applies each object it returns, for the
[reconciler model](#the-reconciler-model). It finds the Application by the object's tracking
annotation, `argocd.argoproj.io/tracking-id`, which Argo CD v3 writes, when the annotation names
the object itself, and else by its label `app.kubernetes.io/instance`, which Argo CD v2 wrote. An
app written `<namespace>_<name>` is read in that namespace; a name alone is looked for in every
namespace, and of two Applications of that name the one that lists the object among its
`status.resources` applies it. It reads each Application once a read, with a GET as every request.
The revision an Application applied is the one its newest completed sync applied, the last entry
of `status.history`, not `status.sync.revision`, which moves at a refresh before any sync. When
that entry gives a source no revision, the plugin takes the revision of
`status.operationState.syncResult` if the last operation's phase is `Succeeded` and it synced every
resource with no dry run, since that operation completed a sync; a dry run or a sync of some
resources leaves no history entry, and gives no revision. The history is empty in an Application
with `revisionHistoryLimit: 0` and in one that has never synced, and its newest entry gives no
revision to a source added, or moved between `source` and `sources`, since that sync. With neither
revision, the Application reports no revision it applied, and the rule is unknown. The history
entry, the `syncResult` and `status.sync` each record their own sources beside their revisions,
written at their own time, so the plugin pairs a revision with a source by its repository (and by
its `path`, `chart` or `ref` where two sources share one), never by place in the list. It compares
repositories as Argo CD does, in any case and without the scheme, user, port and `.git`, so a source
respelled between two records is still the same. A record that names no sources, or whose revisions
do not match its sources in number, gives no revision. The kubeconfig's user needs to get and list
`applications.argoproj.io` for the rule to be judged; without it, a rule over a tracked object that
the live value makes false is unknown. In a cluster that serves Applications, a list it may not make
leaves every drifted object with the label `app.kubernetes.io/instance` unknown, Helm releases
included. Helm writes that label with the release's name,
so an Application the label alone names counts only when it lists the object: one the cluster
does not hold, one that does not list the object, or a cluster with no Argo CD, leaves the object
with no reconciler. The plugin reads Applications only for an errata that speaks protocol 4, and
leaves the reconcile interval out, since Argo CD sets it for its controller and not for an
Application.

A read reports the Flux Kustomization or HelmRelease that applies an object in the same way
([ADR 0035](adr/0035-flux-reports-the-facts-of-the-reconciler-model-through-its-kustomization.md)). It reads
the one the object's labels name, `kustomize.toolkit.fluxcd.io/name` and `/namespace`, which
kustomize-controller writes, or `helm.toolkit.fluxcd.io/name` and `/namespace`, which
helm-controller writes, in the stable versions `kustomize.toolkit.fluxcd.io/v1` and
`helm.toolkit.fluxcd.io/v2`; an object with Flux's labels is not looked for in Argo CD. A
Kustomization's repository is the `spec.url` of the `GitRepository` its `spec.sourceRef` names; a
source of another kind, such as an `OCIRepository`, may hold an artifact built from this repository,
so it names none and the rule is unknown. The revision it applied is
the commit of its `status.lastAppliedRevision`, written `main@sha1:<commit>`, and its last operation
is `status.lastAttemptedRevision` with the `Ready` condition, `False` being a failure. It self-heals
unless `spec.suspend` is set or the object is marked `kustomize.toolkit.fluxcd.io/ssa: IfNotPresent`
or `Ignore` or `kustomize.toolkit.fluxcd.io/reconcile: disabled`, since Flux applies every object
again at each `spec.interval`. Flux reports no sync status for an object, so the plugin reports it
OutOfSync. A HelmRelease's status names chart versions, never a commit, so the plugin reads the
Kustomization that applied the HelmRelease and takes its repository and revision, once
helm-controller has released the HelmRelease's current generation and it is Ready; before that, or
after a failed release, the release reports no revision and the rule is unknown. So is a release
whose chart is built from a `GitRepository` or a `Bucket`, or a `chartRef` to a `HelmChart`, since
source-controller rebuilds such a chart only when its version changes. A HelmRelease
self-heals only with `spec.driftDetection.mode: enabled` and no `ignore` rule. A label that names a
Flux object the cluster does not hold, or one the kubeconfig may not get, is unknown, and so is a
HelmRelease no Kustomization applies. An owner whose `status.inventory` does not list the object
does not apply it, and its drift is false; the inventory writes each `:` of an RBAC object's name as
`__`, and the plugin reads it so. The kubeconfig's user needs to get `kustomizations`,
`helmreleases` and `gitrepositories`.

### The `python-tool` plugin

`errata-ext-python-tool` provides the kind `python-tool`, which reads the setting a Python tool
would use. Most tools look for their configuration among `pyproject.toml`, `setup.cfg`, `tox.ini`
and files of their own, each in an order of its own, and read one of those files. The plugin finds
that file as the tool does and reads the setting from it. A setting in a file the tool passes over
is not the tool's setting, and the tool ignores it, so the plugin ignores it too. When
`pyproject.toml` and `ruff.toml` both set `line-length`, ruff reads `ruff.toml` and ignores
`[tool.ruff]`, and so the value is the one in `ruff.toml`. The plugin never runs the tool.

```yaml
extract:
  ruff_width:
    python-tool: {files: ["*"], tool: ruff, key: line-length}
  black_width:
    python-tool: {files: ["*"], tool: black, key: line-length}
  api_strict:
    python-tool: {files: ["services/api/*", "services/*", "*"], tool: mypy, key: strict, dir: services/api}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind: the files the plugin may read. List every directory the tool looks in, below |
| `tool` | string, required | `ruff`, `black`, `mypy`, `pyright`, `pytest`, `flake8`, `isort`, `coverage` or `pylint` |
| `key` | string, required | the setting, as the tool's configuration writes it: `line-length`, `lint.select` or `lint.isort.known-first-party` for ruff, `run.branch` (a section, then an option) for coverage, and the option's name alone for every other tool |
| `dir` | string, default `.` | the directory the tool runs in, relative to the root: for ruff and black, the directory of the files it checks. A path that is absolute or holds `..` is refused |

Each tool's files, in the order the tool tries them in a directory. The first file that counts is
the configuration, and the tool reads no other:

| Tool | Files, in order | A file counts when | Looks in |
|---|---|---|---|
| ruff | `.ruff.toml`, `ruff.toml`, `pyproject.toml` | `pyproject.toml` has `[tool.ruff]`; the others always | `dir`, then each directory above it |
| black | `pyproject.toml` | it has `[tool.black]` | `dir`, then each directory above it |
| mypy | `mypy.ini`, `.mypy.ini`, `pyproject.toml`, `setup.cfg` | `pyproject.toml` has `[tool.mypy]`, `setup.cfg` has `[mypy]`; the others always | `dir`, then each directory above it |
| pyright | `pyrightconfig.json`, `pyproject.toml` | `pyproject.toml` has `[tool.pyright]`; `pyrightconfig.json` always | `dir`, then each directory above it |
| pytest | `pytest.toml`, `.pytest.toml`, `pytest.ini`, `.pytest.ini`, `pyproject.toml`, `tox.ini`, `setup.cfg` | `pyproject.toml` has `[tool.pytest.ini_options]`, or `[tool.pytest]` with a setting; `tox.ini` has `[pytest]`; `setup.cfg` has `[tool:pytest]`; the others always | `dir`, then each directory above it |
| flake8 | `setup.cfg`, `tox.ini`, `.flake8` | it has `[flake8]` or `[flake8:local-plugins]` | `dir`, then each directory above it |
| isort | `.isort.cfg`, `pyproject.toml`, `setup.cfg`, `tox.ini`, `.editorconfig` | one of its sections holds a setting: `[settings]` or `[isort]` in `.isort.cfg`, `[tool.isort]`, `[isort]` or `[tool:isort]` | `dir`, then each directory above it |
| coverage | `.coveragerc`, `.coveragerc.toml`, `setup.cfg`, `tox.ini`, `pyproject.toml` | `.coveragerc` and `.coveragerc.toml` always; the others when a `[coverage:*]` or `[tool.coverage.*]` section sets an option | `dir` alone |
| pylint | `pylintrc`, `pylintrc.toml`, `.pylintrc`, `.pylintrc.toml`, `pyproject.toml`, `setup.cfg`, `tox.ini` | a `.toml` file has `[tool.pylint]`; `setup.cfg` and `tox.ini` have `[pylint]` or `[pylint.*]`; an rc file always | `dir` alone |

The table comes from each tool's documentation and its source: ruff 0.17.6, black
26.10.1, mypy 2.4.1, pyright 1.1.414, pytest 9.2.0 with iniconfig 2.3.1, flake8 7.5.0,
isort 9.0.2, coverage 7.17.5 and pylint 4.1.4. The plugin's source cites the lines each row was
read from. The plugin reads each file as its tool does. TOML is read as `tomllib` reads it. An INI
file is read as the tool's `configparser` reads it, with the tool's arguments: option names
lowered, a value continued on indented lines, `DEFAULT`'s options inherited (a section that holds
none of its own but exists counts as setting what `DEFAULT` sets, for isort and coverage too), and
inline comments and duplicate sections as the tool allows them. coverage reads, in `.coveragerc`
and `.coveragerc.toml`, the first of `[coverage:run]` and `[run]` that exists
(`[tool.coverage.run]` and `[run]` in TOML), and passes over the other even when the first lacks
the option. pytest's INI files are read as `iniconfig` reads them, and `pyrightconfig.json` as
JSON with comments and trailing commas.

The search stops at the root. When none of the entry's files is a file the tool takes, the
extractor finds no value and says where the tool would look next: a file above the root, the
user's configuration, or the tool's defaults. So does a file the tool takes that does not set the
key, and the message names the file. When something other than the tool's default supplies the
key, the message says so: isort's `profile`, and for a pyright diagnostic rule the rules of
`typeCheckingMode`.

The plugin sees only the entry's files, so a file the entry does not list counts as absent. If the
tool would read that file first, the plugin reads the next one and gives a wrong value: with
`files: [pyproject.toml]`, a `ruff.toml` beside it is unseen, and the value comes from
`[tool.ruff]`, which ruff ignores. List every candidate, each file name of the tool's row in each
directory it looks in, as `["services/api/*", "services/*", "*"]` does for `dir: services/api`. A
glob matches only files git tracks.

The plugin assumes the tool runs with no option that names its configuration and with no
environment variable that does: no `--config`, `--config-file`, `--rcfile` or `--isolated`, no
`COVERAGE_RCFILE` or `PYLINTRC`. errata does not see the command line or the environment a tool
runs with. When the plugin cannot tell which file the tool reads, or which value it takes, the
rule is unknown, with a message that names the file:

- a file the tool reads that does not parse, a file the tool itself refuses (pytest's
  `setup.cfg` with a `[pytest]` section, a `pytest.toml` with a setting outside `[pytest]`, a
  `pyproject.toml` with both `[tool.pytest]` and `[tool.pytest.ini_options]`), and for pytest a
  later file of the same directory that does either, since pytest reads those too;
- a key set twice in the file the tool reads, in two of its sections or spelled with `-` and with
  `_` when the tool reads both as one; a key spelled the other way, when the tool does not;
- a key that names a table, or a list that holds one;
- for ruff, a key it gathers along files that extend one another (`select`, `ignore`,
  `fixable`, `unfixable`, `per-file-ignores`, `exclude`, `include` and every `extend-` key), a
  setting written under `[lint]` and also at the top of a file of the chain, where ruff takes the
  `[lint]` one within a file and the nearer file's along the chain, and `target-version` when a
  `pyproject.toml` of the chain, before the file that sets it, has `requires-python` in
  `[project]`, which ruff turns into that file's `target-version`;
- for mypy, a key the section also sets in another spelling of the same option, since mypy reads
  `allow_redefinition_new` as `allow_redefinition`, `no_X` as the inverse of `X`, `allow_X` as
  that of `disallow_X` and `show_X` as that of `hide_X`, and takes the later key; a key the section
  sets only in another spelling; a key the section leaves out while it sets `strict`, which
  turns on flags of mypy's own list; and every key but `strict` while a per-module section, a
  `[mypy-*]` section or a table of `[[tool.mypy.overrides]]`, sets `strict`, since mypy applies
  that one to its global flags after `[mypy]`, over what `[mypy]` sets; and a `pyproject.toml`
  whose `tool.mypy.overrides` is not an array of tables, such as a single
  `[tool.mypy.overrides]`, or holds a table with no `module`, since mypy then drops the file and
  reads the next one; a `pyproject.toml` with a value mypy fails on, a date, a table, a list at
  an option that takes none, a list item that is not a string, a value other than a string at
  a path option such as `cache_dir`, anything but a list of strings at `deprecated_calls_exclude`,
  and any value at `cache_map`, `report_dirs` or `per_module_options`; a `pyproject.toml` that
  sets `_glob_options`, `_unused_configs`, `enabled_error_codes`, `disabled_error_codes` or a key
  that spells the inverse of an option that is no boolean, such as `no_files` or `no_platform`,
  each of which mypy skips with a message: the plugin refuses the whole file, though mypy reads
  its other keys; and the key's value when
  mypy's conversion of that option rejects it, since mypy then prints an error and runs with the
  option's default: at a boolean option a value other than a boolean or one of `1`, `yes`, `true`,
  `on` and their opposites, at `python_version` anything but a string
  of `3.10` or later (mypy checks a lower one as 3.10, and a TOML float `3.10` is `3.1` to it), a `follow_imports` or `junit_format` it does not have, at an integer option a value
  other than an integer or one written with a leading zero or as `-0`, which `int()` drops, a
  value other than a string or a list at a list option such as `plugins`,
  a `*`, `/` or `\` in `untyped_calls_exclude`, and a boolean at `custom_typing_module` or
  `platform`, which `str()` writes `True`;
- for pyright, a `pyrightconfig.json` above `dir`, which its command line reads and its language
  server does not, a `pyproject.toml` read while a `pyrightconfig.json` lies above it, and a
  diagnostic rule (a `report*` key, or a boolean rule such as `strictListInference`) that only a
  file beyond one setting `typeCheckingMode` sets, since the mode replaces every rule of the files
  it extends; and the key's value when pyright does not take it there, since pyright then logs an
  error and keeps its default or a base's value: a value other than a boolean at a boolean setting,
  a rule's level other than a boolean, `error`, `warning`, `information` or `none`, a
  `typeCheckingMode` other than `off`, `basic`, `standard` or `strict`, a `pythonVersion` that is
  not a string of the form `3.12`, a value other than a string at a path setting such as
  `venvPath`, other than a number at `typeEvaluationTimeThreshold`, and other than a list of
  strings at `include`, `exclude`, `ignore`, `strict` or `extraPaths`, or an absolute path in
  `include`, `exclude` or `strict`;
- for isort, an `.editorconfig` the search reaches with a section for Python files, `[*]`,
  `[*.py]`, `[**.py]` or `[*.{...}]` naming `py`, whose settings isort translates; a file with a
  value isort does not convert, since isort then drops the whole file and reads the next one: at a
  boolean setting a value other than a boolean or one of `y`, `yes`, `t`, `on`, `1`, `true` and
  their opposites, at an integer setting a value other than an integer, at `multi_line_output`
  one that names no wrap mode, `GRID` included, a list item that is not a string, a `%` that is
  not `%%` in an INI file; and a file isort fails on: a setting it does not know, a `profile`,
  `py_version` or `sort_order` it does not have, any `formatter`, and a `wrap_length` above the
  `line_length` it takes; and the keys `source`, `sources` and `runtime_src_paths`, since isort
  sets `source` to the file's path and drops the other two;
- for pylint, an INI file with a `%` that is not `%%` in a section pylint reads, since pylint then
  drops the file and uses none of its settings;
- for coverage, a `setup.cfg`, `tox.ini` or `pyproject.toml` that counts but lacks the key while a
  later file sets it, since coverage takes the first only when it sets an option coverage knows;
- a file that is not UTF-8, that starts with a byte order mark, or that holds a character Python
  takes for white space or a line end and Go does not, such as a form feed or U+2028; for mypy,
  which reads its file in the machine's encoding, any file that is not ASCII.

Ruff's `extend` and pyright's `extends` are followed inside the repository, each path relative to
the file that names it. The extending file's setting wins, and a setting it leaves out is read from
the file it extends, with two exceptions, both refused (above): ruff's `target-version` after a
`pyproject.toml` with `requires-python`, and pyright's diagnostic rules after a file that sets
`typeCheckingMode`. A path outside the repository, one with `~` or `$`, which the tool expands, a
file the entry does not list, and a cycle make the rule unknown.

Each value is the setting's text at the line it starts on, as errata counts lines: a string's
text without its quotes, a number or a boolean as the file writes it, and an INI value with its
lines joined by a line end. A list gives one value for each item, at the item's line. A value the
tool reads as other text is not literal:

- one that holds `%` in an INI file of isort or pylint, whose `configparser` interpolates;
- one that holds `$` for coverage, which substitutes environment variables in every value, or
  `~` in a coverage file option (`run.data_file`, `run.debug_file`, `html.directory`,
  `xml.output`, `json.output`, `lcov.output`) or a `[paths]` list;
- one that holds `$` or `~` in a path setting that mypy (`cache_dir`, `mypy_path` and the like),
  pylint (the import graph files) or ruff (`cache-dir`, `src`) expands, and `$`, `~`, `*`, `?`
  or `[` in mypy's `files` and pylint's `source-roots`, which they also glob;
- for pylint, a value of an option it takes the quotes off (`indent-string`, `msg-template`,
  `evaluation`, `notes-rgx`, `generated-members`, `spelling-ignore-words`,
  `spelling-ignore-comment-directives`, `init-hook`) that starts or ends with a quote, or is an
  item of a TOML list, and any TOML list item that holds a comma, since pylint joins a list with
  commas and splits it again;
- for isort, a `known_*` entry ending in `/` that does not start with one, which isort joins to
  the file's directory, a `comment_prefix` or `indent` with a quote at an end, an `indent` of
  digits, ASCII or not (Python's `isdigit()` takes U+0664, the Arabic-Indic four), or `tab`, and a
  list item with white space at an end;
- a TOML float, and a TOML integer not written in plain decimal, since Python's `str()` writes
  them otherwise: `py-version = 3.10` is `3.1` to pylint, `minversion = 6.10` is `6.1` to pytest,
  and `1_00`, `0x64` and `+100` are each `100`;
- a TOML boolean, date or time that the tool reads through `str()`, as `True` or
  `1979-05-27 07:32:00+00:00`: every one for pylint, a value of `[tool.pytest.ini_options]` (not
  `[tool.pytest]` or `pytest.toml`, which keep the types) for pytest, and for isort every one but
  a boolean of a setting that is a boolean, such as `force_single_line`.

errata refuses a value wherever the tool runs with a value other than the answer: a file the tool
drops, a key it ignores, a conversion that changes the text. Where the tool exits with an error on
the file, it runs with no value at all and says so on every run, so errata answers what the file
sets. It refuses some such files anyway, isort's and mypy's, since a refusal is never a wrong
value.

errata answers a key the tool does not know as written, as `bogus = 1` gives `1`, although the tool
ignores it or warns. That answer matters only to a rule that asks for the same unknown key, such as
pylint's `max_line_length` for its `max-line-length`; a rule that asks for the right key gets the
right answer. Refusing an unknown key would need each tool's set of keys, and pylint and pytest
plugins add keys the plugin cannot see.

The files one entry reads may make at most one token for every 16 bytes of its `max_bytes`, 2097152
at the default, counted before each file is parsed; a token is a line end, a comma, an opening
bracket or brace, an `=` or a `:`. On a 2 core build node, 1 MiB of each of eleven dense shapes
(blank INI lines, INI options and sections, pytest's INI, TOML keys, tables, inline tables and
arrays, JSON keys, arrays and nesting) parsed in at most 0.36 s. The densest, a TOML array of one
digit items, allocated 363 bytes a token and held 307, so a request at the limit allocates about 23
times `max_bytes`.

### The `proto` plugin

`errata-ext-proto` provides the kind `proto`, which reads what a Protocol Buffers file declares: its
package, its syntax or edition, its options, each message's fields and what it reserves, each enum's
values, and each service's methods. It reads proto2, proto3 and editions. It parses with
[emicklei/proto](https://github.com/emicklei/proto) and resolves no import, so it reads no file but
the one named, and nothing about a type another file declares.

```yaml
extract:
  order_id:
    proto: {file: api/v1/shop.proto, path: message.Order.field.id}
  generated_id:
    regex: {file: gen/shop.pb.go, pattern: 'protobuf:"bytes,(\d+),opt,name=id'}
  go_packages:
    proto: {files: [api/*/*.proto], path: option.go_package}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind |
| `path` | string, required | the steps to the value, below |

A path is steps after one another with a dot between each. Each step but the last names one by
name, as `message.Order`, or every one with `[*]`, as `message[*]`:

| Path | Selects | Value |
|---|---|---|
| `package` | the file's package | `shop.v1` |
| `syntax` | the syntax the file states | `proto2` or `proto3` |
| `edition` | the edition the file states | `2023` |
| `option.<name>` | an option of the file | `option.go_package`, `option.(my.ext).size` |
| `message.<M>.field.<f>` | the number of field `f` of message `M` | `1` |
| `message.<M>.message.<N>...` | a message declared in `M`, and so on down | |
| `message.<M>.enum.<E>...`, `enum.<E>...` | an enum declared in `M`, or at the file's top | |
| `enum.<E>.value.<V>` | the number of value `V` of enum `E` | `-16` |
| `service.<S>.rpc.<r>` | the name of method `r` of service `S` | `Watch` |
| `....reserved.number` | each number or range a message or an enum reserves | `2`, `9 to 11`, `40 to max` |
| `....reserved.name` | each name a message or an enum reserves | `legacy` |
| `....option.<name>` | after a message, an enum, a service, a field, an enum value or a method, its option | `message.Order.field.id.option.json_name` |

An option's name takes the rest of the path, as the file writes it: names with a dot between each,
any of them a full name in parentheses, as `features.field_presence` or `(my.ext).size`. A field's
`default` is an option too, `message.Search.field.page.option.default`. A field of a oneof is a field
of its message, and a group is a field named in lower case, as protoc names it, and a message of the
group's name. A field an `extend` declares belongs to no message, so no path selects it; nor does an
`extensions` statement's option. A group in an `extend` makes the file unknown: protoc declares the
group's message beside the `extend`, and errata does not keep it. A path that does not parse is refused when the config loads, naming its column.

Each value is at the line its token is on, as errata counts lines, with what it names as its key:
the field's, the value's or the method's name, the option's name, `package`, `syntax`, `edition` or
`reserved`. When the path holds `[*]`, each value's condition is the path it matched, such as
`message.Order.field.id`. Values come in the file's order, file by file.

A value is what protoc reads. An integer is in decimal, so `0x4`, `05` and `017` give `4`, `5` and
`15`, protoc reading a leading 0 as octal, and `-0` gives `0`. A float, `inf` and `nan` are as the
file writes them, sign and all. A string has its escapes read and adjacent strings joined, so
`"com.example." "shop"` gives `com.example.shop`, and a head surrogate with a trail surrogate after it,
`"\ud83d\ude00"`, is one character, 😀, as protoc joins them; a string whose bytes are not UTF-8, such as a
bytes default `"\xff"`, is returned as the file writes it and marked not literal. An enum constant,
`true` and `false` are names as written. A value is returned as the file wrote it and marked not
literal when an imported file decides it: an option in parentheses, whose extension another file
declares, and the default of a field whose type is an enum or a message. So is an option's
aggregate, a value in braces.

Under editions, a feature is an option like any other: `option.features.field_presence` gives
`IMPLICIT` as the file writes it, and errata resolves no feature, neither from the edition's
defaults nor from an enclosing scope. So a claim about a default reads what the file writes: a field
that writes no `default` has no value at `option.default`, under editions as under proto2, and a
proto3 file that writes one is refused, as protoc refuses it. A claim that a field has a default
under the edition's features is not one errata can check.

A rule's canonical claims fit this kind. A field number a doc or a generated file states can be
compared with `message.<M>.field.<f>`. A number or a name a message or an enum reserves can be
compared too, and a file that reuses one makes the rule unknown, naming both lines, since protoc
refuses the file and no value of it describes a program. So does a field number outside 1 to
536870911 or in 19000 to 19999, which protoc keeps for itself, a number or a name two fields of a
message take, a number an extension range takes, an enum number two values take without
`allow_alias`, a builtin option set twice in one place, unless its name is one of the four some
options message of descriptor.proto declares repeated (`targets`, `edition_defaults`, `declaration`,
`uninterpreted_option`), a default that does not suit its field's type, and a statement
emicklei/proto reads differently from protoc.

These are not all the checks protoc makes. errata makes no check that needs an imported file, such
as whether a type resolves, and does not make every check of one file either: protoc refuses
overlapping reserved ranges, two messages of one name, an enum value name used twice in one scope,
an unknown edition, a builtin option of the wrong type, a JSON name clash, a proto3 enum whose first
value is not 0, and a builtin option the element's options message does not declare, such as
`targets` at a file's top or `uninterpreted_option` set by name anywhere, and errata reads such a
file. Each value it returns is still what the file writes.

A path that selects nothing in any file finds no value and says so, so `allow_empty` decides. A file
that emicklei/proto does not parse makes the rule unknown, naming the file, the line and
emicklei/proto's message, which starts `emicklei/proto does not parse it`, and
so do a path that ends at a message, an enum or a service, which hold no one value, and more than
100000 values across the files.

The plugin reads a file twice. Its own lexer reads the tokens as protoc's tokenizer does, and
refuses the tokens protoc's tokenizer refuses, naming the line: a string never closed or run past
its line end, a `/*` never closed, a number such as `08`, `1_000` or `1e`, a byte outside ASCII that
stands outside a string or a comment, a NUL byte in a string or a comment, and a `\u` escape naming
a surrogate with no partner. It also refuses a string in single quotes that holds a `"`, a backquote or a
backslash, which emicklei/proto reads differently; written in double quotes, it reads. emicklei/proto then parses the tokens into declarations, and
errata reads every value from its own tokens at the place emicklei/proto names, refusing the
file when the two disagree. So emicklei/proto's own reading never reaches a value: it reads
`010` as 10 where protoc reads 8, and joins `'a b'` to `ab`.

emicklei/proto does not parse some files protoc takes, and those make the rule unknown with its
message. Most are comments between the tokens of one statement: between a keyword and its name
(`message /* c */ M`), between an option's name and its `=`, between adjacent strings, inside
`map<...>`, inside a reserved or extensions range, and between a field's label and its type. A
blank or a comment after a minus sign, as in `- 1`, is refused too. It also refuses a syntax written as adjacent strings, edition 2024's
`export` and `local`, and an aggregate key in brackets, such as `[type.googleapis.com/x.Y]`. A
comment on a line of its own, or after a statement's `;`, reads.

Before the parse, the plugin bounds what a small file can make emicklei/proto do, and refuses a
file past a bound, naming its line, so the rule is unknown. A file may make at most one token for
every 16 bytes of the entry's `max_bytes`, 2097152 at the default, counting each comment as a
token, as the `hcl` plugin counts. It may nest braces, brackets and parentheses at most 1000 deep,
since emicklei/proto calls itself once for each. It may not write two minus signs or three labels in
a row, which protoc refuses and emicklei/proto reads by calling itself once for each. And joining
its text may cost at most 16 times `max_bytes`: emicklei/proto builds a dotted name, a run of
adjacent strings and an option's aggregate by adding each part to the text so far, so a run costs
its parts times its bytes, a string in single quotes its bytes squared, since emicklei/proto reads
it again, and each key of an aggregate its depth times the bytes of its own name, of the keys above it and 16 more,
since emicklei/proto sorts each level's keys once for each level above them.

The bounds were measured at the default `max_bytes`, 32 MiB, on a 2 core node limited to 1.5 cores,
with files of each dense shape made up to the token limit: 2097152 enum values, fields, custom
options, builtin options, field options, empty messages, semicolons or comments, and fields after
as many reserved names, reserved numbers or extension ranges. Each read in 0.8 to 1.9 s with a
peak heap of 320 to 530 MB, about 16 times `max_bytes`, and the run's pod peaked at 921 MiB. The
slowest were the 419430 builtin options, at 1.9 s: errata keeps the options each element sets, and
what each message and enum reserves, in sets and sorted indexes, so each check costs one lookup and
not a comparison with every one before it. A file nested 999 messages deep read in under 0.01 s. Files built to cost more than the join limit, 66 KB
of adjacent strings and an aggregate 300 levels deep with 100 keys at each, were refused in under
0.01 s, before emicklei/proto read them.

The plugin also gives the files of one request 20 s, below errata's 30 s for an extract, and refuses
them past that with an error naming the file and the 20 s, so the rule is unknown with the plugin's
message and not with a timeout.

emicklei/proto was chosen over bufbuild/protocompile, which compiles as protoc does, on four counts
measured in November 2026. emicklei/proto is MIT and imports only the standard library;
protocompile is Apache-2.0 and links google.golang.org/protobuf, whose `internal/detrand` opens the
running executable when it loads, which the plugin's offline rule refuses. A program that parses
one file is 1.7 MB with emicklei/proto and 5.3 MB with protocompile, both built with `-trimpath -s
-w`. emicklei/proto released v1.14.3 in February 2026 and has commits to August; protocompile's last
tag is v0.14.1, of August 2024. Both report a line and a column for each declaration.

### The `jsonl` plugin

`errata-ext-jsonl` provides the kind `jsonl`, which reads a JSON Lines or NDJSON file (`.jsonl`,
`.ndjson`): one JSON document a line, as event logs, seed data and test fixtures are written. It
reads each line's document with the [`json`](#json) kind's own parser and path, so a line gives
the values a JSON file of that one document gives `json`, with the same refusals.

```yaml
extract:
  audit_levels:
    jsonl: {file: testdata/events.jsonl, path: level, where: {type: audit}}
  tenants:
    jsonl: {files: [seed/*.ndjson], path: tenant}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind: one file, or a list or glob of files |
| `path` | string, required | the path read in each line's document, in the [path grammar](#paths) `json` reads; `$` is the whole document |
| `where` | map | the top level members a document must hold, each key a member and each value its text. A member matches when it is a string of that text. A member that is a number, `true`, `false` or `null` makes the rule unknown at its line, since errata reads `where: {active: true}` as the text `true` and the member's type would decide the match unseen: compare that member in a filter of the path instead, such as `[?@.active == true]` |
| `as` | `map` or `record` | as `json` takes it: `map` hands each mapping the path selects over whole, `record` reads `fields` from each node into one record |
| `fields` | map | for `as: record`, as `json` takes it |

Each value is at the line of its document. Its condition is the `where`, such as `type=audit`,
and a record's key is its line. Every value is literal, as in `json`: a number is the text the
line wrote, so `12345678901234567890` stays that text, which a JavaScript reader would round to
a double. When `where` matches no document, the extractor finds no value and says which document
it looked for, so `allow_empty` decides; a path that selects nothing in a document that matched
gives no value from that line.

A line ends at a LF, and the CR of a CRLF is not part of it. The last line's LF is optional, as
[JSON Lines](https://jsonlines.org/) says; [NDJSON 1.0](https://github.com/ndjson/ndjson-spec)
writes one, and leaving it out changes no document. errata returns a value only where every
reader of either format reads the same document from the line, a number taken as the text the
line writes. The rule is unknown, naming the file and the line, for:

| The file holds | Why errata refuses it |
|---|---|
| a line that is not one JSON document (RFC 8259), or holds two | each line is one JSON value in both formats; a file of one document across lines, such as a pretty printed array, is named as the `json` kind's |
| a repeated key in a document, or a document nested past 1000 levels | the `json` kind's refusals: readers differ on which of two values a key keeps |
| a blank line, or one of spaces and tabs alone | JSON Lines allows none, and an NDJSON reader may skip it or refuse it (NDJSON 3.2) |
| a CR that no LF follows, but as the file's last byte | errata ends a line there and a reader that splits at LF does not; NDJSON's texts hold no CR (3.1). A CR that ends the file is a line end, as Python, Node, jq and Go read it |
| U+0085, U+2028 or U+2029 written as the character | JSON allows each in a string; Node's `readline` ends a line at U+2028 and U+2029, and Python's `str.splitlines` at all three. Write it as a `\u` escape |
| a UTF-8 byte order mark | JSON Lines forbids one, and RFC 8259 (8.1) lets a reader skip it or refuse it |
| bytes that are not UTF-8 | both formats require UTF-8; Go reads each such byte as U+FFFD, Python refuses the file |
| a `\u` escape of half a surrogate pair with no other half | it is no character: Go reads U+FFFD, Python and JavaScript keep the half |
| a line that starts with U+001E | the file is a JSON text sequence (RFC 7464), another format |

The plugin bounds its work as `json` does: a file that could hold more nodes than one for every
8 bytes of `max_bytes` is refused before a line is parsed, and so are values past `max_bytes`
in all, their keys and conditions counted, and more than 100000 values across the files.

### The `istio` plugin

`errata-ext-istio` provides the kind `istio`, which reads the routing objects of
[Istio](https://istio.io/): `VirtualService`, `DestinationRule`, `Gateway` and `ServiceEntry` of
`networking.istio.io`, at `v1`, `v1beta1` and `v1alpha3`, and the Kubernetes `Service` objects
beside them. It reads manifests as the [`k8s`](#k8s) kind does: YAML documents, a `.json` file's
object and the items of a `List`, with the same refusals and the same marks of what a tag or a
template computes. The `k8s` kind already reads any field of these objects; what it cannot say is
whether the objects agree. A `VirtualService` that routes to a subset no `DestinationRule` defines,
or to a host no `Service` has, is applied without an error and fails its requests at run time.
This kind lists each name a route uses beside what answers it, for a rule to compare.

```yaml
extract:
  subsets:
    istio: {files: [mesh/**/*.yaml], virtualservice: {namespace: shop, name: reviews}, route: "*", key: destination.subset}
  defined:
    istio: {files: [mesh/**/*.yaml], destinationrule: {namespace: shop, host: reviews}, key: "subsets[*].name"}
  hosts:
    istio: {files: [mesh/**/*.yaml], names: route_hosts}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind: the manifests, every object of every file read together |
| `render` | map | errata's: the chart or kustomization whose render the entry reads in place of `files` ([A plugin that reads a render](#a-plugin-that-reads-a-render)) |
| `virtualservice`, `destinationrule`, `gateway`, `serviceentry` | map | the objects of that kind to read `key` in, by `namespace` and `name`, and for a `DestinationRule` by `host` too; a key left out matches every object, and `{}` selects them all. An object that writes no namespace is in `default`, as the `k8s` kind reads it. An entry sets one of these, or `names` |
| `route` | string | with `virtualservice`: read `key` in each destination of the routes, each item of a route's `route` list, rather than in `spec`. `"*"` reads every `http`, `tcp` and `tls` route; another value the `http` routes of that `name` |
| `key` | string | with a selector, the path to read, in the [path grammar](#paths), from `spec` or from each destination: `hosts[*]`, `destination.subset`, `subsets[*].name` |
| `names` | string | in place of a selector and a key: one of the lists below |
| `cluster_domain` | string, default `cluster.local` | the domain of the cluster's Services, which a short host is read under |
| `root_namespace` | string, default `istio-system` | the mesh's root namespace, whose exported `DestinationRule`s apply to every namespace |

A `DestinationRule` selected by `host` is matched by its host read as Istio reads a short one, so
`host: reviews` and `host: reviews.shop.svc.cluster.local` select the same rule in `shop`. An entry
that selects no object, or whose key selects nothing in the objects it selects, finds no value and
says so, so `allow_empty` decides.

The lists come in pairs: each reference the routes of every `VirtualService` make, at the line it
is written on, and each of those references that something answers, at the line of what answers
it. A reference's text names the namespace of the `VirtualService` it is read from, since what
answers a host depends on that namespace: `shop/reviews.shop.svc.cluster.local`. Its condition
names the `VirtualService`, and an answer's names the object that answers it.

| `names` | Each value |
|---|---|
| `route_hosts` | the host of each destination, `<namespace>/<host>` |
| `resolved_hosts` | each of those that a `Service` or a `ServiceEntry` answers, at the `Service`'s name or the `ServiceEntry`'s host |
| `route_subsets` | the subset of each destination that names one, `<namespace>/<host> subset <name>` |
| `resolved_subsets` | each of those the `DestinationRule` Istio applies to the host defines, at the subset's name |
| `route_ports` | the `port.number` of each destination that names one, `<namespace>/<host> port <number>` |
| `resolved_ports` | each of those that a `Service` answering the host exposes as a `port`, or a `ServiceEntry` as a `number`, at that port |
| `bound_gateways` | each gateway a `VirtualService` binds, under `spec.gateways` and each route's `match`, as `<namespace>/<name>`; `mesh`, the sidecars, is left out |
| `gateways` | each `Gateway` object, as `<namespace>/<name>`, at its name |

The references are read as Istio's pilot reads them:

- A host with no dot is short: `reviews` in a `VirtualService` of `shop` is
  `reviews.shop.svc.cluster.local`, under `cluster_domain`. A host with a dot is read as written,
  and so is `*` and an IP address. errata cannot see the cluster's domain, so a host under another
  one, such as `reviews.shop.svc.corp`, is not a `Service`'s, and its condition says so; set
  `cluster_domain` to read Services under it. A `Service` answers the host
  `<name>.<namespace>.svc.<cluster_domain>`.
- A wildcard host is returned as written and matched as Istio matches it: what follows the `*` ends
  the other host, so a `ServiceEntry` for `*.example.com` answers `api.example.com` and
  `a.b.example.com`, and `*` answers every host. Hosts compare as written, letter case included.
- `exportTo` decides who sees an object: a `ServiceEntry` or a `DestinationRule` by its
  `spec.exportTo`, a `Service` by its annotation `networking.istio.io/exportTo`, a list separated
  by commas. With none, or `*`, every namespace sees it; `.` its own namespace alone; `~` none; a
  name that namespace. errata reads the mesh's defaults as Istio's own, every namespace, since it
  cannot see a mesh configuration that changes them. The namespace of the `VirtualService` stands
  for the client's.
- The `DestinationRule` of a host is the one Istio's push context picks: the most specific host
  among the rules of the client's namespace that it sees itself; else among the rules the
  host's namespace exports to the client; else among those `root_namespace` exports. An exact host
  is more specific than a wildcard, and a longer wildcard than a shorter one. The rules of one host
  in one namespace are merged, so a subset any of them defines is defined. Istio merges them only
  when their `exportTo` sets are equal or the newer rule's holds the older one's, and otherwise
  applies one of them by the order they were created in, which the files do not carry; so a subset
  found among rules whose `exportTo` sets differ is not literal. A nearer rule that lacks the
  subset hides a farther one that has it, as in Istio.
- A `DestinationRule` with a `workloadSelector` applies only to the workloads it selects, in place
  of the rule above. errata cannot tell which workloads send a route's requests, so it leaves such
  a rule out of that choice, and when one for the host sits in the client's, the host's or the root
  namespace, the subset's answer is not literal: at the subset a rule without a selector defines,
  else at the rule with the selector. The ready-made rule then goes unknown.
- A gateway with no `/` and no dot is in the `VirtualService`'s namespace, `./name` too, and the
  old `name.namespace.svc.cluster.local` is `namespace/name`.

The kind reads `route` lists alone: a route's `mirror`, `mirrors` and `delegate`, a `Sidecar`'s
egress hosts and the Kubernetes Gateway API's routes are not read, and of a `workloadSelector` only
whether a `DestinationRule` has one. Without `render` it reads the files as they are committed, as
the `k8s` kind does: a chart's `templates` read as written, and a value in them that holds `{{` is
not literal; a kustomization's patches are not applied, and nothing in the files says which objects
they change. With `render` it reads what the chart or the kustomization renders, every object of
the render together, so the ready-made rules below hold on what the reconciler applies
([A plugin that reads a render](#a-plugin-that-reads-a-render)):

```yaml
named: {istio: {files: ["mesh/**", deploy/prod.yaml], render: {provider: kubernetes, dir: mesh, settings: {release: shop, namespace: shop, values: deploy/prod.yaml}}, names: route_subsets}}
```

A value whose field the file only computes is not literal (see [Values a file only
computes](#values-a-file-only-computes)): under a tag errata does not know, one that holds `{{` in a
file of any name, since a Helm chart's template computes it, or in a template file one that holds
the engine's tags or lies inside one of its blocks. A reference is not literal when its host,
subset, port or its `VirtualService`'s namespace is, and so is its answer; a `port` the file
computes whole, such as `port: !Ref p`, is a reference of that text. With `route` naming a route,
the destinations of an `http` route whose `name` the file only computes may be the route named, so
their values are read and are not literal. An object whose
kind, namespace, name, hosts, `exportTo`, subsets or ports the file only computes may answer
anything: a reference nothing literal answers gets a not literal answer at that object, and with a
computed `DestinationRule` every subset's answer is not literal, since that rule may be the one
Istio applies. The ready-made rules then go unknown rather than false.

The rule is unknown, naming the file and the line, for a file that does not parse or that the
`k8s` kind refuses; an object of `networking.istio.io` at another version than the three; a
`VirtualService` whose `spec`, routes, a route, a route's `route` list, an item of it or its
destination, or a `match` list, an item of it or a `gateways` list, the file only computes, such as
`spec: !Include s.yaml` or `http: !Include routes.yaml`, in a list and with `route` alike; an
object a selector chooses whose whole `spec` the file only computes, since the key may select
anything in it; and an object whose kind or apiVersion the file only computes that holds routes or
gateways under `spec`, or whose whole `spec` the file computes, since it may be a
`VirtualService`.

The plugin bounds its work as the `k8s` kind does: a file that could hold more nodes than one for
every 7 bytes of YAML or 8 of JSON in `max_bytes` is refused before it is parsed, and so are values
past `max_bytes` in all, their conditions counted, and more than 100000 values. Matching a wildcard
host compares it with every host, and the comparisons in all may number one for each byte of
`max_bytes`.

Four ready-made rules check that what the routes name exists:

```yaml
checks:
  - id: subsets-exist
    reason: a route to a subset no DestinationRule defines fails at run time and not at apply
    scope: repo
    extract:
      named: {istio: {files: [mesh/**/*.yaml], names: route_subsets}}
      defined: {istio: {files: [mesh/**/*.yaml], names: resolved_subsets}}
    allow_empty: [named, defined]
    assert: named.all(s, s in defined)
  - id: hosts-exist
    reason: a route to a host no Service or ServiceEntry has fails at run time and not at apply
    scope: repo
    extract:
      named: {istio: {files: [mesh/**/*.yaml], names: route_hosts}}
      found: {istio: {files: [mesh/**/*.yaml], names: resolved_hosts}}
    allow_empty: [named, found]
    assert: named.all(h, h in found)
  - id: gateways-exist
    reason: a VirtualService bound to a gateway that does not exist routes nothing through it
    scope: repo
    extract:
      bound: {istio: {files: [mesh/**/*.yaml], names: bound_gateways}}
      defined: {istio: {files: [mesh/**/*.yaml], names: gateways}}
    allow_empty: [bound, defined]
    assert: bound.all(g, g in defined)
  - id: ports-exposed
    reason: a route to a port the Service does not expose sends traffic nowhere
    scope: repo
    extract:
      named: {istio: {files: [mesh/**/*.yaml], names: route_ports}}
      exposed: {istio: {files: [mesh/**/*.yaml], names: resolved_ports}}
    allow_empty: [named, exposed]
    assert: named.all(p, p in exposed)
```

A rule that fails names each reference nothing answers, at its line:

```text
FALSE subsets-exist (repo)
  why:  a route to a subset no DestinationRule defines fails at run time and not at apply
  said: assert: the expression is false
          expression: named.all(s, s in defined)
          the all is false for 1 of the 2 values of named:
          named[1] = "shop/reviews.shop.svc.cluster.local subset v3" at mesh/routes.yaml:11 when "VirtualService \"shop/reviews\""
          2 more values not shown: errata check --all-values prints every value
```

### The `encrypted` plugin

`errata-ext-encrypted` provides the kind `encrypted`, which reads what a repository states about
its encrypted secrets: the keys, master keys and `lastmodified` of a [SOPS](https://getsops.io)
file, the keys, scope and template of a Bitnami
[SealedSecret](https://github.com/bitnami-labs/sealed-secrets), and which Secret keys a workload
reads. It decrypts nothing: it reads no key, runs neither `sops` nor `kubeseal`, and reaches no key
service. A value the file holds encrypted is not literal (see [Values a file only
computes](#values-a-file-only-computes)), and its text is `ENC[AES256_GCM]` for a SOPS value and
`<sealed>` for a SealedSecret's, never the ciphertext, so no ciphertext reaches a message, SARIF or
a CI log.

```yaml
extract:
  keys:       {encrypted: {file: deploy/db.enc.yaml, read: keys}}
  password:   {encrypted: {file: deploy/db.enc.yaml, read: values, path: stringData.password}}
  recipients: {encrypted: {files: ["deploy/**/*.enc.yaml"], read: recipients, type: age}}
  modified:   {encrypted: {file: config/app.env, read: lastmodified}}
  scope:      {encrypted: {file: deploy/sealed.yaml, read: scope, name: db}}
  labels:     {encrypted: {file: deploy/sealed.yaml, read: values, path: "spec.template.metadata.labels[*]"}}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind: one file, or a list or glob of files |
| `read` | string, required | what to read: `keys`, `values`, `recipients`, `lastmodified`, `scope`, `secret_keys` or `secret_refs`, each below |
| `path` | string | for `read: values`, which it requires: the value to read, in the [path grammar](#paths) |
| `name` | string | keeps the SealedSecrets of `keys`, `values` and `scope`, the Secrets of `secret_keys` and the references of `secret_refs` to a Secret of this name. A SOPS file gives no `keys` or `values` to an entry that sets it |
| `type` | string | for `read: recipients`: keeps one type of master key, `kms`, `gcp_kms`, `hckms`, `azure_kv`, `hc_vault`, `age` or `pgp` |

The plugin reads a file by the end of its name, as sops 3.13.3 chooses its format: `.yaml` and
`.yml` are YAML, `.json` is JSON, `.env` is dotenv and `.ini` is INI. sops reads any other name as a
binary file, which holds no keys, and the rule is unknown; so is a template that renders a manifest,
such as `deploy.yaml.j2`. A YAML or JSON file whose first document has a `sops` key is a SOPS file;
so is a dotenv file with a key that starts with `sops_`, and an INI file with a `[sops]` section.
Any other YAML or JSON file is read as a Kubernetes manifest, its objects found as
[`k8s`](#k8s) finds them.

Of a SOPS file:

- `keys` gives the path of each value its data holds, in the file's order, at the value's line, in
  the path grammar, so `read: values` with that path reads it back: `stringData.password`,
  `data['ca.crt']`, `db.ports[0]`. The `sops` metadata is no part of the data. An INI file's paths
  start with the section, such as `database.password`; a key before any section is in `DEFAULT`.
- `values` gives the values `path` selects. A value written as sops writes an encrypted one,
  `ENC[AES256_GCM,...]`, is not literal and reads as `ENC[AES256_GCM]`; a value the file's rule
  leaves plain, such as one under a key ending in `_unencrypted`, is the text the file writes.
- `recipients` gives each master key the file is encrypted for, its type as the value's key, as sops
  names it: a KMS key's `arn`, an age key's `recipient`, a PGP key's `fp`, a GCP KMS key's
  `resource_id`, an HuaweiCloud KMS key's `key_id`, an Azure Key Vault key as
  `<vault_url>/keys/<name>/<version>` and a Vault key as `<vault_address>/v1/<engine_path>/keys/<key_name>`.
  sops uses the keys at the top of the metadata when there are any, and else each group of
  `key_groups`, whose keys carry their group as a condition, such as `key_groups[1]`.
- `lastmodified` gives `sops.lastmodified`, as the file writes it.

sops refuses to load or decrypt some files, and the rule is then unknown, naming the line: a
`lastmodified` or a key's `created_at` that is no RFC 3339 time, more than one of
`unencrypted_suffix`, `encrypted_suffix`, `unencrypted_regex`, `encrypted_regex`,
`unencrypted_comment_regex` and `encrypted_comment_regex`, no master key and no key group, and a
value the file's rule has sops encrypt that is written plain, under a tag or not, but for null and
the empty string. With no rule, sops
encrypts every value but under a key ending in `_unencrypted`. A rule by comment, the last two, needs
the comments above a value, which the plugin does not read, so with one every plain value is not
literal.

A dotenv file is read as sops reads it: a line at each LF, a line that starts with `#` a comment, an
empty line skipped, and every other line split at its first `=`, with `\n` in the value a line
break; a CR before the LF stays in the value. An INI file is read as `gopkg.in/ini.v1` 1.67.3 reads
it for sops: `#` and `;` start a comment line, `[name]` a section, and a key ends at the first `=`
or `:`, its value trimmed, cut at a `#` or `;`, and with the quotes around it whole taken off. The
metadata of either is flattened, each value under a key that writes its path, such as
`sops_kms__list_0__map_arn`, and is read back as sops reads it. The rule is unknown, naming the line,
for what these readers would read otherwise than the plugin: a dotenv line with no `=`, a key written
twice in a dotenv file or an INI section, an INI value in `"""` or backquotes or one that ends in a
backslash, an INI key in quotes or the key `-`, a section named again after it held a key, a
metadata path written twice or a list of it with a gap, a byte order mark, bytes that are not UTF-8,
and a CR that no LF follows.

Any other YAML or JSON file is read as a manifest that a chart may render: a value that holds `{{`
is not literal, wherever it stands, as the [`gitops`](#gitops) kind reads one. A Secret's or a
reference's name, a namespace and a scope annotation written that way are then not literal.

Of a SealedSecret, an object of `apiVersion: bitnami.com/v1alpha1` and `kind: SealedSecret`:

- `keys` gives each key of `spec.encryptedData`, with the object as its condition, such as
  `SealedSecret "prod/db"`.
- `values` gives what `path` selects in the object, such as
  `spec.template.metadata.labels['app.kubernetes.io/name']` or `spec.template.type`. Each value of
  `encryptedData` is ciphertext, not literal and read as `<sealed>`. A value of
  `spec.template.data` that holds `{{`, which the controller renders as a Go template, is not
  literal.
- `scope` gives `cluster-wide` when the object's own `metadata.annotations` has
  `sealedsecrets.bitnami.com/cluster-wide: "true"`, else `namespace-wide` for
  `sealedsecrets.bitnami.com/namespace-wide: "true"`, else `strict`. The controller decrypts with
  the scope the SealedSecret's own annotations give; `kubeseal` writes the same annotations in the
  template. An annotation that is not a string, such as `true` unquoted, is refused, since
  Kubernetes takes none.

A SealedSecret that seals the whole Secret in `spec.data`, the form before `encryptedData`, holds
its keys in the ciphertext, and `keys` and `secret_keys` make its rule unknown; a null `spec.data`
is none.

`secret_keys` and `secret_refs` read Kubernetes manifests, the documents of a SOPS file among them,
and give each key as `<name>/<key>`, or as `<namespace>/<name>/<key>` when the object writes a
namespace: the Secret's, or the workload's that reads it.

- `secret_keys` gives each key of each Secret (`apiVersion: v1`, `kind: Secret`), from `data` and
  `stringData`, and of each SealedSecret, from `spec.encryptedData` and `spec.template.data`, but a
  key the template's data sets to null, which the controller removes from the Secret. A Secret's
  name sops encrypted is not literal.
- `secret_refs` gives each key a workload reads through an `env` entry's
  `valueFrom.secretKeyRef`, in any container, init container or ephemeral container, and through an
  item of a `secret` volume or of a `projected` volume's `secret` source, with the container or the
  volume as its condition. A reference with `optional: true` is left out, since the pod starts
  without the key. `envFrom` and a volume without `items` name no key. A workload is found as
  [`k8s`](#k8s) finds it, through the same walk of its pod spec. A node the file only computes
  where a reference may stand, such as `env: !Ref envs`, a `valueFrom`, `volumes` or `items` under
  a tag errata does not know, a mapping under one included (`valueFrom: !Ref {}`), or a document
  such as `--- !Include pods.yaml`, makes the rule unknown, naming the line, since the program
  that loads the file may make references of it or add the key that makes one.

With `name`, an object or a reference whose Secret name the file only computes is kept, its values
not literal, since its name may be the one `name` gives.

A reference matches a Secret's key by its namespace too when both write one, and by name and key
alone when either leaves the namespace out, as a kustomization or `kubectl apply -n` fills it in.
The ready-made rule below reads the texts that way: a reference `prod/db/password` matches
`prod/db/password` and `db/password`, a reference `db/password` matches `db/password` and
`<any namespace>/db/password`, and `prod/db/password` does not match `staging/db/password`.

A ready-made rule checks that every key a workload reads from a Secret exists in its sealed or SOPS
source:

```yaml
checks:
  - id: secret-keys-exist
    reason: every key a workload reads from a Secret exists in its sealed or SOPS source
    scope: repo
    extract:
      refs: {encrypted: {files: ["deploy/**/*.yaml"], read: secret_refs}}
      keys: {encrypted: {files: ["deploy/**/*.yaml"], read: secret_keys}}
    allow_empty: [refs]
    assert: |
      cel.bind(tails, keys.map(k, k.substring(k.indexOf('/') + 1)),
        refs.all(r, r in keys || r in tails || r.substring(r.indexOf('/') + 1) in keys))
```

`tails` is each key without its first part, so `prod/db/password` gives `db/password`: a reference
with no namespace finds a Secret that writes one there. The last test takes the namespace off a
reference that writes one, to find a Secret that writes none.

It fails naming the reference's file and line. A Secret that no file of the set holds, such as one
an External Secrets operator or a Helm chart makes, fails it too: leave its files out of `refs`, or
add them to `keys`. A Secret whose name sops encrypted makes the rule unknown, since errata cannot
read the name; `skip_not_literal: [keys]` leaves its keys out.

The plugin holds its work to the entry's `max_bytes` as the built in readers do: a YAML or JSON
file may hold one node for every 7 bytes of YAML and 8 of JSON, as the `yaml` and `json` kinds
count theirs, a dotenv or INI file one line for every 8 bytes, and the values may spend `max_bytes`
on their text, keys and conditions in all. More than 100000 values make the rule unknown with the
plugin's message.

### The `editorconfig` plugin

`errata-ext-editorconfig` provides the kind `editorconfig`, which reads the value EditorConfig
gives a key for a path. It reads the `.editorconfig` of the path's directory and of each directory
above it, up to the first whose preamble says `root = true`, and matches their sections against
the path as the [EditorConfig specification](https://spec.editorconfig.org/) 0.17 says. It reads
the files as the three reference cores read them: editorconfig-core-c 0.12, editorconfig-core-py
0.17 and editorconfig-core-js 4.0. What they read differently is refused, never guessed.

```yaml
extract:
  go_indent:
    editorconfig: {path: src/main.go, key: indent_style}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind. Leave out `file` and `files`: the plugin has errata search for the `.editorconfig` files. `max_bytes` bounds the files the search finds, together |
| `path` | string, required | the file whose setting to read, relative to the repository's root, as names joined by `/` |
| `key` | string, required | the setting, such as `indent_style` or `tab_width`, in any case; errata keeps it lower case |

The value is the last pair of the key in a section that matches the path: the files are read from
the farthest to the nearest and each from the top, so a later section and a nearer file win. It is
at that pair's line, with the key as its key. The values of `charset`, `end_of_line`,
`indent_size`, `indent_style`, `insert_final_newline` and `trim_trailing_whitespace` are lower
case, as every core gives them; any other key's value keeps its case, `tab_width`'s too. A key no
matching section sets, and one whose nearest setting is `unset`, give no value and say why, so
`allow_empty` decides.

The cores derive the keys of indentation from each other, and so does the plugin: `indent_style =
tab` sets an unset `indent_size` to `tab`, an `indent_size` other than `tab` sets an unset
`tab_width` to it, and an `indent_size` of `tab` takes `tab_width`'s value when that is set. Such a
value is at the line of the pair it comes from.

The plugin speaks plugin protocol 3, so it runs under an errata that speaks protocol 3. Its
entry's description searches for `.editorconfig` in the path's directory and in each directory
above it up to the repository's root ([Protocol 3](plugin-protocol.md#protocol-3)), and errata
sends every one of them that exists. A directory with no `.editorconfig` is passed over, as the
cores pass over it. The search covers the repository and nothing above it: when no `.editorconfig`
from the path's directory up to the root says `root = true`, a key no file sets gives no value with
a note that a file above the root may set it, and a value derived from a key no file sets makes the
rule unknown.

The search makes the rule unknown, with errata's message, where it cannot show what the cores would
read: when the path's directory is not a directory of the repository, or is reached through a
symlink; when a `.editorconfig` on the way is a link out of the repository; when a sparse checkout
leaves out a `.editorconfig` on the way, or a directory that holds one; and when the absolute path
of the repository's root, as given or with its links resolved, holds `{`, `}`, `[`, `]`, `,` or `\`,
such as `~/src/{a,b}/repo`, where editorconfig-core-py and editorconfig-core-js read the absolute
path as part of a section's glob ([Plugins](#plugins)). The cores open the name `.editorconfig` and
no other, and so does the search, so a tracked `.EditorConfig` is not read. A file the entry lists
that is no `.editorconfig` on the way, such as that `.EditorConfig`, is passed over too. On a file
system that ignores case, the cores and errata's search both find a `.EditorConfig` under the name
`.editorconfig` and read it.

Globs take `*`, `**`, `?`, classes such as `[abc]`, `[a-z]` and `[!abc]`, choices such as
`{a,b}` and `{,.min}`, nested too, and numbers such as `{1..12}`. A glob with no `/` matches in
the file's directory and below it; one with a `/` matches from the file's directory, and a leading
`/` only anchors it. Each of these makes the rule unknown, naming the file and the line, when the
section sets the key the entry reads or one it is derived from:

- a `\` in a glob, a `[` no `]` closes, a `{` no `}` closes or a `}` that closes none, a `]` or a
  `/` inside a class, `***`, a `.` or `..` name, and `//`;
- a `**` inside a glob with no `/`, which editorconfig-core-py also matches against the
  directories above the file's; two names `**` in a row; a `**` beside a `{`, `,` or `}`;
- a class `[!...]` the path matches only at a `/`, and a `?` or class against a path that is not
  ASCII, which editorconfig-core-c matches a byte at a time;
- a range of letters such as `{a..c}`, a range that runs backwards such as `{3..1}`, a range beside
  a wildcard or another range, and a number with a sign, a leading zero or more than nine digits,
  or the number 0, against a range;
- a directory on the chain whose name holds one of `*?[]{},\`, which editorconfig-core-js reads as
  a glob.

These make the rule unknown whatever the key:

- a file that is not UTF-8, a CR that ends no line, a control character other than a tab, a blank
  outside ASCII, and a line of more than 4950 bytes, which editorconfig-core-c fails;
- a comment after blanks, which editorconfig-core-py refuses; a line that is no section, pair or
  comment; a `:` before the first `=`; a pair with no key, or a key that is not ASCII; a line that
  starts with `[` and does not end with `]`; a section with no name, or whose name holds a `;` or
  `#` with no `\` before it; `root` set twice in a preamble;
- a section whose name holds a `[` no `]` closes, or a class the list above refuses: an empty one,
  one with a range that runs backwards or from one kind to another, such as `[z-a]` or `[a-Z]`,
  and one holding anything but ASCII letters, digits, `.`, `_`, a space, a `-` at an end and ranges.
  editorconfig-core-py compiles every section of a file and gives no setting at all when one fails,
  which most of these do;
- a section whose braces editorconfig-core-py turns into a group that no `}` closes, such as
  `[}{]`, `[a}b{c]` or `[\{]`, which fails its compile in the same way: it opens a group for a
  `{` that no `}` follows before a `,` when the name holds as many `{` as `}` with no `\` before
  them.

And these when the pair is the key's or one it is derived from:

- a `;` or `#` after a blank in a value, where editorconfig-core-c ends the value;
- a value editorconfig-core-js reads as JSON and writes otherwise, such as `"a"`, `4.50` or
  `1e3`, a value of more than 4096 bytes, and `unset` in another case, such as `Unset`;
- a value of one of the six keys above that is not ASCII, and a `tab_width` in capitals that an
  `indent_size` of `tab` takes, which editorconfig-core-c alone lowers.

The matching work is bounded: a read past 8 times `max_bytes` of it makes the rule unknown.

### The `codeowners` plugin

`errata-ext-codeowners` provides the kind `codeowners`, which reads the owners GitHub or GitLab
assigns a path in its CODEOWNERS file. Each forge reads its own file and its own rules, so an entry
names the forge whose reading it asks for.

```yaml
extract:
  infra_owners:
    codeowners: {path: infra/main.tf, forge: gitlab}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind. Leave out `file` and `files`: the plugin has errata search for the CODEOWNERS files. `max_bytes` bounds the files the search finds, together |
| `path` | string, required | the file whose owners to read, relative to the repository's root, as names joined by `/`. On GitLab a directory may end with `/`, such as `infra/` |
| `forge` | string, required | `github` or `gitlab` |
| `required` | bool, default false | GitLab only: count only the sections GitLab requires an approval from, leaving out optional sections |

Each value is one owner, as the file writes it, such as `@ops`, `@org/team`, `@@maintainer` or
`jane@example.com`, at the line of the rule that gives it. errata does not check that an owner
exists or may approve: each forge drops such an owner, and errata cannot see its users. A path no
rule matches, a rule that names no owner, and a repository with no CODEOWNERS give no value and say
why, so `allow_empty` decides.

The plugin speaks plugin protocol 3, so it runs under an errata that speaks protocol 3. Its entry's
description searches the three places the forge looks, and errata sends each file that is there.
GitHub reads the first of `.github/CODEOWNERS`, `CODEOWNERS` and `docs/CODEOWNERS`; GitLab the first
of `CODEOWNERS`, `docs/CODEOWNERS` and `.gitlab/CODEOWNERS`.

On GitLab the plugin reads the file as GitLab's parser reads it (gitlab-org/gitlab,
`ee/lib/gitlab/code_owners`), and matches patterns as Ruby's `File.fnmatch?` does with the flags
GitLab passes:

- Each section gives the path the owners of its last matching entry, and the values are each
  section's owners in the order of the file's sections, the rules before the first header first.
  An owner from a named section has the section's name as its key.
- A header is `[name]`, `^[name]` for an optional section and `[name][2]` for an approval count, and
  may name default owners after it, which an entry with nothing after its pattern takes; such an
  owner is at the header's line. Section names compare in any case, and sections of one name are
  one section. Any line that starts with `[` or `^[` and holds a `]` is a header, whatever follows
  it, so a pattern that starts with `[` is written `\[`.
- A pattern without a leading `/` matches at any depth, `docs/api/` too; one that ends with `/`
  matches every file below the directory; a trailing `/**` matches one level, as `*` does; `/docs`
  with no `/` at its end names a file called `docs` alone. `*`, `?` and classes such as `[a-c]` and
  `[!a]` work, braces do not, and case counts. `\#` and `\ ` escape a `#` and a space.
- A pattern after `!` is an exclusion: when it matches, its section gives the path no owner, wherever
  it stands in the section. A later entry of the same pattern replaces it, and the other way round.
- The owners are what GitLab finds after the pattern, a comment's included: `@name`, `@group/sub`,
  `@@developer`, `@@maintainer` and `@@owner`, in the plural too, and email addresses. A word GitLab
  takes no owner from, such as `bob`, is none, and an entry that names no owner gives the path none
  in its section.
- A directory's path, such as `infra/`, takes the owners GitLab shows for the directory: its path
  with its `/` matched against each pattern, which `/infra/` and `/infra/*` match and `*.tf` does
  not.

On GitHub the plugin follows GitHub's documentation, as GitHub's parser is not public: the last
rule that matches gives the path its owners, a rule with no owners gives it none, and a pattern
follows gitignore's rules, `apps/`, `**/logs` and `/apps/github` matching every file below the
directory. A word that starts with `#` after the pattern starts a comment. A blank after a `\`
stays in the pattern, as gitignore reads `\ `, so `foo\ bar @alice` is the pattern `foo\ bar`; a
blank a `\` escapes at the end of the line stays too. A path may not be a directory, as GitHub
assigns owners to files.

The documentation says a line of invalid syntax is skipped, and not which lines are invalid. So
each of these makes the rule unknown, naming the file and the line, when no later rule matches the
path and one of the readings named matches it; elsewhere the line counts for nothing:

- a pattern that starts with `!`, read with the `!` as a character and as gitignore's negation of
  the rest, which the documentation says does not work;
- a pattern that holds `[` or `]`, read as gitignore's range and as the characters, which the
  documentation says does not make a range;
- a pattern that holds a `\`, read as gitignore's escape of the character after it, a blank too,
  which the documentation says does not work before a `#` and does not mention elsewhere;
- a pattern that holds a `#` after its start, read whole and as the part before the `#`;
- an owner that is no `@username`, `@org/team-name` or email address, read with its pattern as
  written;
- a pattern whose last name holds a wildcard and matches only a directory above the file, such as
  `*.d` for `conf.d/x` or `docs/*/` for `docs/x/y`, where gitignore matches every file below the
  directory and the documentation's `docs/*` matches only the files in `docs`.

A pattern that holds a brace, which gitignore reads as a character and Ruby's `File.fnmatch` as
choices, and a pattern of `/` alone, which names no path gitignore matches, make the rule unknown
for every path no later rule matches.

These make the rule unknown whatever the path, naming the file: a file that is not UTF-8, starts
with a byte order mark, or holds a NUL, another control character but a tab, a CR that ends no line
or a blank outside ASCII; a GitHub file of 3,000,000 bytes or more, which GitHub does not load,
without saying whether it then reads the next place; a GitLab file over 10 MiB, of which GitLab
reads the first 10 MiB; and two GitLab section names that differ and hold a character such as `ß`,
which GitLab compares by Unicode's full case folding. The matching work is bounded: a read past 8
steps for each byte of `max_bytes` makes the rule unknown.

### The `msbuild` plugin

`errata-ext-msbuild` provides the kind `msbuild`, which reads a property or the versions of a
package from a .NET project: a `.csproj`, `.fsproj`, `.vbproj` or any file whose extension ends in
`proj`. It evaluates the project as MSBuild's first pass reads it: it parses with Go's
`encoding/xml` and runs no MSBuild, SDK or NuGet.

```yaml
extract:
  framework:
    msbuild: {file: src/App/App.csproj, property: TargetFramework}
  serilog:
    msbuild: {file: src/App/App.csproj, package: Serilog}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `max_bytes` | | errata's, as for any kind: the project's file. An entry names one project, with `file` |
| `property` | string | the property whose final value the project has. An entry sets one of `property` and `package` |
| `package` | string | the package whose version the project's references ask for, its id compared in any case as NuGet compares it |
| `imports` | list of strings | more files for errata to send: the files the project imports by its own `Import`, such as `[eng/Versions.props, build/*.props]` (below) |

The plugin speaks protocol 3, and its searches
([Protocol 3](plugin-protocol.md#protocol-3)) have errata send each file MSBuild reads beside the
project without the project naming it: `Directory.Build.props`, `Directory.Packages.props`,
`Directory.Build.targets` and `Directory.Build.rsp` in the project's directory and each directory
above it, and in the project's directory alone `MSBuild.rsp`, `<project>.user` and the extension
files `obj/<project>.*.props` and `obj/<project>.*.targets`. errata matches each name in any case
and normalisation, as a file system that ignores case does. So a file of these names that the
request lacks is not in the repository, and the entry names only the project. The searches need
the entry's `file`; an entry with `files` does not load.

A file the project imports by its own `Import`, such as `eng/Versions.props` from a
`Directory.Build.props`, is sent only when `imports` names it. Each entry is a path from the top of
the repository, whichever file imports it, with `/` between names. A `*` in its last name matches
any run of bytes but `/`, as in a search's pattern ([Patterns](plugin-protocol.md#patterns)), so
`eng/*.props` sends every `.props` file in `eng`. An entry matches by its own bytes, not in another
case, since MSBuild on Linux opens an import by its own bytes. The plugin turns the list into one
more search from the top. An `Import` of a file the list leaves out is one the kind cannot read
(below), and its message names the file to add, so a stale list makes a value not literal and
never wrong. A file whose path holds a character the list refuses (below) cannot be listed, and
the message says so. An `Import` whose path ends in `/` or `\` names a directory, which MSBuild
refuses (MSB4019), and the kind reads no value through it. The plugin refuses an entry that is
not names joined by `/` (one empty, `.` or `..`, a leading `/`, a `\` or a control character), one
that starts with a drive such as `C:`, one with a `?`, `[`, `]`, `{`, `}` or `,`, which errata
does not take in a path it searches, one with a `*` before its last name, an entry named twice,
and more than 64 entries; the config then does not load. A project the list matches, other than the
entry's own, is a file to import and gives no value of its own. `GetPathOfFileAbove` takes the
nearest file at or above a directory, and errata searches each directory above the project for the
four names above alone, so the kind reads it only for one of them; for another name, `imports` may
send one such file but never says there is no nearer one.

The kind reads:

- `Directory.Build.props` before the project and `Directory.Build.targets` after it, for a
  project that names an SDK or imports `Microsoft.Common.props` and the common targets, as
  MSBuild finds them: the nearest at or above the project's directory, and no other. A file
  that imports its parent's, as `$([MSBuild]::GetPathOfFileAbove('Directory.Build.props',
  '$(MSBuildThisFileDirectory)../'))` does, reads it in order.
  The project's extension props, `obj/<project>.*.props`, follow `Directory.Build.props`, and
  `Directory.Packages.props` comes next, as `NuGet.props` imports it. After the project come its
  `<project>.user`, its extension targets `obj/<project>.*.targets`, then
  `Directory.Build.targets`. An extension file's name matches in any case, and the files are
  read in the order MSBuild sorts them, ignoring case. `ImportDirectoryBuildProps`,
  `ImportDirectoryBuildTargets`, `ImportDirectoryPackagesProps`, `ImportProjectExtensionProps`
  and `ImportProjectExtensionTargets` set to `false` turn one off.
- Each `PropertyGroup`, `Import`, `ImportGroup` and `Choose` in order, so a later definition
  wins and `$(Prop)` reads the value set before it, in any case. A `Choose` applies its first
  true `When`, or its `Otherwise`.
- Then each `ItemGroup` with the properties' final values, as MSBuild's items pass does: a
  `PackageReference`'s `Include` adds it, an `Update` sets the `Version` of the references before
  it, and a `Remove` drops them.

A package's version is its reference's `Version`, as an attribute or an element. Where
`ManagePackageVersionsCentrally` and `CentralPackageVersionsFileImported` are both `true`, it is the
reference's `VersionOverride`, or else the `Version` of the `PackageVersion` that names it; a
`GlobalPackageReference` is then a reference with its own version, unless
`RestoreEnableGlobalPackageReference` is `false`. `NuGet.props` sets
`CentralPackageVersionsFileImported` to `true` where it imports a `Directory.Packages.props`, and a
file may set it too. A version is returned as written: a range such as `[1.0,2.0)` stays a range,
where the [`dependency`](#dependency) kind rewrites it. Each reference gives a value,
at the line its version is written on, which may be in another file, with the property or
package name as its key and `project <path>` as its condition. A property no file sets has no
value, and a package no project references has none.

errata cannot vouch for a value MSBuild computes when it builds, so such a value is not literal
(see [Values a file only computes](#values-a-file-only-computes)) and its message names the
cause:

- a condition the kind cannot decide from literal values: one that calls a function such as
  `Exists`, compares with `<` or `>`, compares numbers written differently, or reads a property
  that is not literal. `==` and `!=` of two literal strings, `and`, `or`, `!` and the boolean
  words MSBuild reads are decided;
- a property function, `$([System.IO.Path]::Combine(...))` or `$([MSBuild]::Add(...))`, an item
  list `@(...)`, item metadata `%(...)`, and an escape such as `%3B`;
- a `$(Prop)` no file of the entry sets, which the environment or a global property may set, or
  an SDK when the project names one;
- every value set before an import the kind cannot read: a path outside the repository, a
  wildcard, a file errata does not send because `imports` does not name it, `GetPathOfFileAbove`
  of a name other than `Directory.Build.props`, `Directory.Packages.props`,
  `Directory.Build.targets` and `Directory.Build.rsp`, or from a directory that is neither the
  project's nor one above it, or a property such as `DirectoryBuildPropsPath` that
  moves an implicit import. `BaseIntermediateOutputPath`, `MSBuildProjectExtensionsPath`,
  `UseArtifactsOutput`, `ArtifactsPath` and `ProjectToOverrideProjectExtensionsPath` move the
  extension files from `obj/`. `CustomAfterDirectoryBuildProps`, set in `Directory.Build.props`,
  and `CustomAfterDirectoryBuildTargets`, set in `Directory.Build.targets`, name a file MSBuild
  imports right after that one;
- every value, when a file sets a property that selects the path of one of the toolset's
  imports, such as `LanguageTargets`, `CustomAfterMicrosoftCommonTargets` or `PublishProfile`
  (which imports `Properties/PublishProfiles/<name>.pubxml`), since MSBuild then imports the file
  it names;
- a value written as more than one run of text, or with an element or a comment inside it;
- a property the SDK's props and targets may set over what the files set, in a project that
  imports them: one they assign with no condition, or under a condition other than its own
  emptiness. The .NET SDK 10.0.404 assigns 295 properties so in its props and targets and in its
  workload manifests' targets, among them `OutputPath`,
  `IntermediateOutputPath`, `OutDir` and `PublishDir`, which gain a `\`, a target framework or a
  runtime identifier; `DefineConstants` and `WarningsAsErrors`, which gain entries; `LangVersion`,
  which becomes `Preview` under `EnablePreviewFeatures`; `OutputType` under `TargetType`;
  `RuntimeIdentifier`, `RuntimeIdentifiers`, `DocumentationFile` and `TargetPlatformVersion`;
  and `TargetsCurrent` and `TargetsNet9`, which a workload manifest sets from the target framework.
  It also sets the toolset's own names, which start with `_`, and extends the lists of targets
  whose names end in `DependsOn`, so these are not literal either. The plugin's package doc says
  how they were found;
- a property a file sets to the empty string that the SDK fills where it is empty, in a project
  that imports the SDK's targets: `<AssemblyName></AssemblyName>` gives the project's name. The
  .NET SDK 10.0.404 fills 494 properties so, some only before the project, which leave the empty
  value as it is; the kind does not tell these apart;
- every value of a project MSBuild reads a response file for: `MSBuild.rsp` in the project's
  directory, or `Directory.Build.rsp` there or in the nearest directory above it. Their `-p:`
  switches set global properties, which override every file's value, and `MSBuild.rsp`'s win
  over `Directory.Build.rsp`'s. The kind does not read the file, so a property no file sets is
  unknown, naming it, and so is a package no reference names, since a switch may turn a
  condition, a `Remove` or central management and bring a reference in. MSBuild on Linux finds
  neither name in another case, such as `msbuild.rsp`; on a file system that ignores case, as
  Windows' and macOS's do by default, it finds both, so the kind counts such a file too;
- every value, when errata sends a file the kind cannot place by its name: errata matched it in
  another spelling that the kind does not fold, such as `App.csproj.user` in NFD for an `App.csproj`
  in NFC, or `STRASSE.csproj.user` for `Straße.csproj`. MSBuild may read it as that file where the
  file system ignores case or normalisation, so a property no file sets and a package no reference
  names are unknown too. This holds when a project also imports the file by its own `Import`, since
  MSBuild there reads it a second time as the implicit file. A search's directories are exact, so
  only a file's own name and the name of its `obj` directory can be another spelling. Where those
  are ASCII alone, the file can stand only for a name made from a project's file name, so it counts
  only beside a project whose file name is not ASCII alone, and only when it ends in `.user` or lies
  in a directory named `obj`: an `i.props` that `src/Café/Café.csproj` imports is placed, and so is
  the `src/Café/common.props` that `src/Café/sub/s.csproj` imports, while a file in a directory
  whose ASCII letters spell `obj` beside a code point outside ASCII counts. A file `imports` names
  counts as placed only outside the project's directory, the directories above it, and its `obj`
  directory in any spelling errata's search matches; in those places such a file may be another
  spelling of an implicit file, so the rule above holds for it too;
- a floating version, such as `1.*`, which NuGet resolves when it restores;
- a version under central management written on the `PackageReference` (NuGet's NU1008), a
  package no `PackageVersion` names (NU1010), a `VersionOverride` with
  `CentralPackageVersionOverrideEnabled` set to `false` (NU1013), and references or
  `PackageVersion`s of one package that disagree;
- a reference with an `Exclude`, one an `ItemDefinitionGroup` gives metadata, every reference
  when a `Target` holds a package item, which changes the items when it runs, and an `Update`
  or `Remove` that names the package only in another case.

The kind sees the repository, not how MSBuild is run. A `-p:` on the command line, an
environment variable, and a response file that reaches a project through another one override
what it reads. A `Directory.Build.rsp` or `MSBuild.rsp` beside a project that references this one,
or above it, gives its properties to each project that project builds, and so does one beside a
solution file. The searches look for response files from the entry's project alone, so the kind
does not see these.

A property an SDK may set and no file of the entry sets makes the rule unknown, naming the SDK. So
does an `Include` the kind cannot expand, for a package no reference names, since it may name it.
MSBuild's reserved names of the project and the current file, such as `$(MSBuildProjectName)`
and `$(MSBuildThisFile)`, are literal; the directories, such as `$(MSBuildProjectDirectory)`,
are not, except in an import's path.

A file that does not parse, a `DOCTYPE`, a root other than `Project`, an element in a namespace
other than MSBuild's, an element MSBuild does not take inside its parent, such as `<Foo/>` in a
`Project` or a `Choose`, an element after a `Target`'s `OnError` other than another
`OnError`, a second `ProjectExtensions` in a `Project`, an attribute MSBuild does not take on
its element, such as `include` on an item, `Foo` on a `PropertyGroup` or `label` on a property,
text, a CDATA section or a processing instruction where MSBuild takes only elements, such as
`x` in a `PropertyGroup` (MSB4067; white space is taken), and an encoding other than UTF-8 make
the rule unknown, naming the file and the line. A file may
hold one element or attribute for every 3 bytes of `max_bytes`, nested
at most 1000 deep; the evaluations of an entry's projects may visit one element and expand one
byte of values for every byte of `max_bytes`; and files not read within 20 s make the rule
unknown with the plugin's message.

The other files of a .NET repository are read by built in kinds. `global.json`'s SDK version is
`json: {file: global.json, path: sdk.version}`, and a local tool's version in
`.config/dotnet-tools.json` is `json: {file: .config/dotnet-tools.json, path:
'tools["dotnet-ef"].version'}`. The [`dependency`](#dependency) kind reads the packages of
projects, `packages.lock.json` and `packages.config`.

### The `prometheus` and `alertmanager` plugins

`errata-ext-prometheus` provides the kind `prometheus`, which reads a Prometheus configuration,
`prometheus.yml`, by scrape job or from its top, and a rule file by group and rule. It reads the
`spec` of a `PrometheusRule` object in a manifest with the same reader, since the Prometheus
Operator writes that spec out as a rule file. An entry with `render` reads the `PrometheusRule`
objects a chart or a kustomization renders, such as an overlay that patches a rule's `for`
([A plugin that reads a render](#a-plugin-that-reads-a-render)):

```yaml
extract:
  wait: {prometheus: {files: ["base/**", "overlay/**"], render: {provider: kubernetes, dir: overlay}, alert: Down, key: for}}
```

`errata-ext-alertmanager` provides the kind
`alertmanager`, which reads an Alertmanager configuration, `alertmanager.yml`, by receiver, by the
routes a label set reaches, or from its top. Both parse with `yaml.v3` and run neither tool.

```yaml
extract:
  interval:
    prometheus: {file: prometheus.yml, job: node, key: scrape_interval}
  targets:
    prometheus: {file: prometheus.yml, job: node, key: "static_configs[*].targets[*]"}
  wait:
    prometheus: {files: [rules/*.yml], alert: HighErrorRate, key: for}
  channel:
    alertmanager: {file: alertmanager.yml, receiver: oncall, key: "slack_configs[0].channel"}
  critical:
    alertmanager: {file: alertmanager.yml, route: {severity: critical}, key: receiver}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind: one file, or a list or glob of files |
| `render` | map | `prometheus`: errata's, the chart or kustomization whose render the entry reads in place of `files` |
| `job` | string | `prometheus`: the `job_name` of the scrape config the key starts from; `"*"` for every one |
| `group` | string | `prometheus`: the name of the rule group the key starts from, or that `alert` and `record` look in; `"*"` for every one |
| `alert`, `record` | string | `prometheus`: the alerting or recording rule the key starts from; `"*"` for every one. An entry sets at most one of them, and neither with `job` |
| `receiver` | string | `alertmanager`: the name of the receiver the key starts from; `"*"` for every one |
| `route` | map | `alertmanager`: a label set; the key starts from each route Alertmanager sends an alert of those labels to. `{}` is an alert with no label |
| `key` | string | the steps from there to the value, written as the `hcl` plugin's path: `.name`, `["name"]`, `[n]` and `[*]`. A name is letters, digits, `_` and `-`, so a label such as `app.kubernetes.io/name` is written `labels["app.kubernetes.io/name"]`. Without a selector it starts at the top of the file. Required but with `names` |
| `names` | string | in place of a selector and a key: the names the files declare, for the ready-made rules below. `prometheus`: `jobs`, `alerts`, `records` or `unmatched_rule_files`; `alertmanager`: `receivers` or `route_receivers` |
| `annotation` | string | `prometheus`, with `names: alerts`: only the alerts that set this annotation |

Each value is at the line it starts on, as errata counts lines, with the key it is set under as its
key. With `"*"`, `[*]` or several routes, each value's condition names its place, such as
`job "node", static_configs[0].targets[1]` or `route route.routes[0], receiver`. Values come in the
file's order, file by file.

A job's `scrape_interval` and `scrape_timeout` are the ones Prometheus scrapes it at: the job's own,
else `global`'s, at the line `global` sets it, and a timeout longer than the job's interval is cut
to the interval, as Prometheus cuts it. A value of 0 counts as left out, as it does for Prometheus.
A key that neither the job nor `global` sets has no value, and the reply names Prometheus's default:
1m for the interval and 10s for the timeout. A timeout longer than its interval, and a duration
Prometheus does not read, such as `1.5m`, make the rule unknown. Every other key of a job is the
job's own. A rule group's `interval` comes from the configuration's `evaluation_interval` when the
group sets none, which is another file, so the key then has no value and the reply says so. A job
that finds its targets with `kubernetes_sd_configs` or any other `*_sd_configs` has targets only
when Prometheus runs, so `static_configs[*].targets[*]` finds none there, and the reply names the
discovery. A configuration with `scrape_config_files` reads more jobs from files this entry does
not read, and the reply says that too.

A route's `receiver`, `group_by`, `group_wait`, `group_interval` and `repeat_interval` come from
the nearest route above it that sets them, at that route's line, as Alertmanager applies them. When
no route on the way sets one of the timings, it is Alertmanager's default (30s, 5m and 4h), which
has no value. Any other key is the route's own. `route:` finds the routes as Alertmanager's
dispatcher does: a route matches when all its matchers hold; its children are tried in order, and
the first that matches ends the search unless it sets `continue` to true; a route none of whose
children matches is itself the answer. `continue` is read as Alertmanager's yaml.v2 reads a bool:
a plain `true`, `yes`, `True` or `on` is true, a plain `false`, `no` or `off` is false, and a
quoted `"true"` or any other text makes the rule unknown, as Alertmanager refuses it. A route whose
`receiver` is `""` names none and takes its parent's, as Alertmanager's does. A label the set lacks has the empty value, so `env!="prod"`
holds of a set without `env`. Matchers come from `matchers` and from the older `match` and
`match_re`, whose expressions are anchored at both ends as Alertmanager anchors them.

A plain or quoted scalar is literal, and `expr` is its text: errata parses no PromQL, so compare
an expression whole or with `regex`. A scalar that holds `{{` is not literal, wherever it stands.
In a label or an annotation of a rule, and in a setting of a receiver, it is a Go template the tool
fills per alert. Anywhere else it is a Helm template, whose value only the chart's render gives,
since no PromQL expression, duration or address of a rendered file holds `{{`. An external label that holds `$` may be expanded from the environment by
`--enable-feature=expand-external-labels`, so it is not literal either. A `*_file` key, such as
`password_file`, is the path it writes; the plugin never reads the secret. A plain scalar YAML 1.1
reads as a boolean or a number written another way than its text, such as `yes`, `on`, `010`,
`0x1F` or `1e3`, is not literal; quote it to make it a string. A scalar under a tag other than
`!!str` is not literal. A null, such as `~` or a key with nothing after it, adds no value, as the
tools read it as left out. Prometheus reads a rule file as YAML 1.2, where a plain `on` or `010` is
a string, but the plugin types rule files as YAML 1.1 like the configurations, so such a value there
is not literal where it could be; quote it.

The rule is unknown, naming the file and the line, for a file the tool would refuse or read apart
from its text: a key written twice in one mapping, a YAML alias or merge key `<<`, a key that is no
plain string, a configuration or rule file of more than one document, a top that is no mapping, a
file that is not UTF-8, and one with NEL, LS or PS, which YAML reads as a line end and errata does
not. So is a key that ends at a mapping or a list, which holds no value to compare. A key the tools
load as a list or a mapping that the file writes in another shape is refused, not read as left out:
`matchers`, `routes`, `receivers`, `rule_files`, `groups`, `rules` and `scrape_configs` as anything
but a list, `route`, `match`, `match_re`, `global`, `annotations` and a `PrometheusRule`'s `spec` as
anything but a mapping, and the annotation `annotation` names as anything but a scalar. A step of
`key` that the value's shape cannot take, such as `.targets` of a list or `[*]` of a scalar, makes
the rule unknown too. The plugin does not know the type of every field the tools read, so a `key`
that ends at a scalar the tool reads as a list is read: `group_by: alertname` gives `alertname` for
the key `group_by`, though Alertmanager refuses the file. Two jobs, two groups of one file or two
receivers of one name, a job or group with no name, and a route tree Alertmanager refuses (a root
with no receiver, a root with matchers or `continue`, a matcher whose expression does not compile)
are unknown too. A matcher in `matchers` is read only where Alertmanager's classic parser and its
UTF-8 parser of 0.27 read it alike: a label name of letters, digits and `_`, an operator, and a
value in double quotes or written plain without white space, quotes, braces, `,`, `=`, `!`, `~` or
`\`; a quoted value takes the escapes `\\`, `\"` and `\n`. Any other matcher is unknown rather than
read one way.

In a manifest of several documents, each object of `kind: PrometheusRule` gives its `spec.groups`,
named in each value's condition as `PrometheusRule "name"`, and every other object gives nothing.
A document with no `kind` in such a file is unknown, and so is an object whose `kind` is not
literal. A Helm template that parses as YAML gives its values, each scalar with `{{` not literal;
one that does not parse, such as one where `{{` starts a value, makes the rule unknown. Read such
files rendered to compare their values.

The plugins hold their work to the entry's `max_bytes` as the built in readers do: a file may hold
one node for every 7 bytes, counted before it is parsed, as the `yaml` kind counts its own; nesting
past 1000 levels is refused; the values may spend `max_bytes` on their text, keys and conditions in
all, and the walks visit at most one node for each byte of it. More than 100000 values, and files
not read within 20 s, below errata's 30 s for an extract, make the rule unknown with the plugin's
message.

Three ready-made rules check that the files point at what exists. The first holds when every
pattern of `rule_files` matches a file. Prometheus reads a relative pattern from the
configuration's directory and matches it as Go's `filepath.Glob` does, a `*` never crossing a `/`,
and `unmatched_rule_files` lists each pattern that matches none of the entry's rule files. A
configuration is a file whose top sets `rule_files`, and the rule files are the entry's other
files, so the order of the files does not change the values, and one glob may take in both. Every
file of the entry must parse. The rule files must take in every file a pattern may name, or a
pattern reads as unmatched. Prometheus refuses a pattern with a `*` before its last `/`, such as
`rules/*/x.yml` or `rules/**/x.yml`, as an invalid rule file path, so such a pattern makes the
rule unknown. A pattern of an absolute path names a path where
Prometheus runs, so it is not literal and the rule is unknown, unless `skip_not_literal` lists the
extractor. The second holds when every alert sets the annotations it lists, one extractor for
each. The third holds when every receiver a route names is defined, which Alertmanager also
refuses to load without:

```yaml
checks:
  - id: rule-files-exist
    reason: a rule_files pattern that matches no file loads no rule, and Prometheus says nothing
    scope: repo
    extract:
      unmatched: {prometheus: {files: [prometheus.yml, "rules/**"], names: unmatched_rule_files}}
    allow_empty: [unmatched]
    assert: size(unmatched) == 0
  - id: alerts-have-runbooks
    reason: the person paged at night opens the runbook first
    scope: repo
    extract:
      alerts: {prometheus: {files: ["rules/**/*.yml"], names: alerts}}
      with_runbook: {prometheus: {files: ["rules/**/*.yml"], names: alerts, annotation: runbook_url}}
    allow_empty: [alerts, with_runbook]
    assert: subset(alerts, with_runbook)
  - id: route-receivers-exist
    reason: Alertmanager refuses a configuration whose route names a receiver it does not define
    scope: repo
    extract:
      named: {alertmanager: {file: alertmanager.yml, names: route_receivers}}
      defined: {alertmanager: {file: alertmanager.yml, names: receivers}}
    assert: subset(named, defined)
```

`jobs` gives each `job_name`, `alerts` and `records` the name of each rule, and `receivers` each
receiver's `name`. `route_receivers` gives the `receiver` each route sets itself, the root's
first, depth first, with the route's place as its condition. A check that a runbook exists, or
that a scrape interval is shorter than the `for` of the alerts on its job, compares these values
with others: `alert: "*", key: annotations.runbook_url` against the runbooks' paths, or
`duration(wait[0]) >= duration(interval[0]) * 2`.

### The `taskrunner` plugin

`errata-ext-taskrunner` provides the kind `taskrunner`, which reads the variables of a task
runner's file as the tool resolves them: a `justfile` as just 1.43 reads it, a `Taskfile.yml` as
go-task 3.45 reads it, and a `build.ninja` as ninja 1.13 reads it. It runs none of them. It parses
a Taskfile with the `yaml` kind's reader and its limits, and a justfile and a ninja file with ports
of just's and ninja's own lexers and parsers.

```yaml
extract:
  just_version: {taskrunner: {file: justfile, format: just, var: version}}
  target: {taskrunner: {file: justfile, format: just, var: target, in: build}}
  dotenv: {taskrunner: {file: justfile, format: just, setting: dotenv-load}}
  go_version: {taskrunner: {files: [Taskfile.yml, tasks/go.yml], context: [tasks/go.yml], format: task, var: GO_VERSION, in: "go:build"}}
  cgo: {taskrunner: {file: Taskfile.yml, format: task, env: CGO_ENABLED}}
  cflags: {taskrunner: {files: [build.ninja, rules.ninja], context: [rules.ninja], format: ninja, var: cflags, in: out/app.o}}
```

| Key | Type | What it does |
|---|---|---|
| `file`, `files`, `max_bytes` | | errata's, as for any kind: the root files, and every file they import or include |
| `format` | string, required | `just`, `task` or `ninja` |
| `var` | string | the variable to read: a justfile's assignment, a Taskfile's var, a ninja binding |
| `env` | string | a Taskfile's `env:` entry, for `format: task` only |
| `setting` | string | a justfile's `set` statement, such as `dotenv-load` or `shell`, for `format: just` only |
| `in` | string | read the variable as one recipe, task or build edge sees it: a justfile recipe's parameter default, a task's own vars or env, or the bindings of the ninja edge with that output |
| `context` | list of strings | the files among the entry's files that only help: an import or an include. They give no values of their own |

An entry gives exactly one of `var`, `env` and `setting`. Each value is at the line of the
definition the tool keeps, in the file that holds it, which may be an imported one.

**justfile.** A variable is the last `name := value` just keeps, for a run with no `NAME=value` or `--set` on
the command line, which override it: under `set
allow-duplicate-variables` the one fewest imports deep, else the only one. A string in `'...'`,
`"..."` or an indented `'''...'''` is literal, with its escapes read and its indentation taken off
as just does. Any other expression, such as `` `cmd` ``, `x'~/path'`, `env('X')`, a variable, a
call or a concatenation, comes as the text the file wrote and is not literal. With `in`, `var`
names a parameter of the recipe, and the value is its default; a recipe with `[linux]`, `[macos]`,
`[windows]`, `[openbsd]` or `[unix]` gives one value per definition, with the systems as its
condition. A setting set alone, as `set dotenv-load`, is `true`, and an interpreter setting gives
each word. A `.env` file that `dotenv-load` reads is the `dotenv` plugin's to read.

**Taskfile.** A var is the one go-task resolves for a task run with no vars on the command line:
the task's own `vars:` first. For a task of a Taskfile the root includes as a mapping, with no
includes of its own, that Taskfile's globals come next. Past those, for a task of any included
Taskfile, go-task's order depends on how it merges the Taskfiles, and for sibling includes it
varies between runs: the value is read only when one binding sets the name among every
Taskfile's globals and the `vars:` of the includes on the way from the root, and two are
refused. Without `in` the value is
the global one. An `env:` entry is the task's own, then the global one, with
the condition `unless the environment go-task runs in sets NAME`, since the environment wins;
for a task that reads `dotenv:` files the global one is refused, since go-task puts those files
over it. A string is literal unless it holds `{{`; an integer in its shortest form, `true` and `false` are
literal; `sh:`, `ref:`, `map:`, a list, a float, a null and a timestamp are not. A task of an
included Taskfile is named as go-task names it, `inc:task`. An include names a file, or a
directory whose `Taskfile.yml` the entry sends.

**ninja.** A top level variable is the last binding ninja reads, after every `include`. With `in`,
the build edge with that output sees its own binding, then its rule's, then the binding in force
once ninja has read every file. An edge with no bindings of its own has its scope as its
environment, as ninja's parser gives it: a binding of that scope's own, such as a `description` at
the top, comes before the rule's, and only the scopes above it after. A `subninja` gives its edges a scope of their own. A value with
no `$` reference is literal, with its escapes read and the blanks at its end kept; one that
names a variable comes as written and is not literal.

The rule is unknown, with the plugin's message naming the file and line, for a file the tool would
refuse, such as a justfile with an undefined variable, a Taskfile with no `version: '3'`, or a ninja
file with an unknown rule; an import or include outside the repository, or one the entry does not
send; a just `mod`, an import or include whose path is computed, such as a Taskfile include with
`{{` or a URL; a Taskfile var two Taskfiles set globally, or that two bindings set for a task of
an included Taskfile, whose winner depends on include order; a
just variable two imports as deep define; and a Taskfile `env:` name no `env:` sets in a Taskfile
that reads `dotenv:` files. An unstable just feature, such as `&&` in an expression, is refused
unless the file sets `unstable`.

## Limits

A file in a pull request can be large or hostile, and an extractor must not stall or kill the run
over it. errata enforces the limits below on what it reads: the file size, the nodes a file can
hold, the nodes YAML aliases add, the values, the depth, a pattern's capture groups, the regex time,
the work of a path's filters and an XML path's terms, what a Markdown parse may build and how long
it may run, the tokens of HTML and how deep its tables nest, the work of an INI, properties or env file read, how deep a shell script or a
Jenkinsfile nests, the
lines and tokens of a go.mod, the tokens of a Go source and the work of evaluating its constants, and the entries and depth of a walk of the repository. It does not
bound the memory a read takes. Peak memory depends on the file's shape within those limits, and the
figures below are the densest shapes measured so far, as examples, not as a ceiling; a file that
needs more memory than the runner has kills the run, which fails it rather than passing it. Every
pass errata makes over a file takes time in proportion to its size, but for the regex search, the
Markdown parse and a path's filters, so the size cap bounds the cost of a read, and the other limits
bound what a small file can make of itself. A regex search costs the size of the file times the
threads its pattern keeps alive, which a counted repeat such as `{0,1000}` makes many, so the regex
time limit bounds it. Each limit fails closed: a file over it makes the rule unknown, with a message
that names the limit, the file and what to do. Times and memory below were measured on a loaded 4
core machine.

| Limit | Value | Why |
|---|---|---|
| the config file | 1 MiB (1048576 bytes) | checked while reading, so a pipe given with `--config` is held to it too. YAML aliases may expand it to at most 4 MiB, counted as the bytes of every scalar and one for each node before anything is expanded: one scalar of 64 KiB aliased by 8000 checks, 528 KB of config, ran the loader out of memory, since the YAML library's own guard counts aliased nodes, not their bytes. Unlike the limits below, a config over it does not load, and errata exits 2. The largest real config known, a GitOps repository's, is 37 KB for 72 checks, 28 times under the limit. Loading costs memory in proportion to the config: the densest shape measured, one rule of thousands of regex extractors, allocates about 630 bytes for each byte of config |
| file size | 32 MiB, or `max_bytes` | checked before reading. An ordinary file costs about 27 times its size in memory: an 8.2 MB OpenAPI document takes 0.95 s and 223 MB |
| nodes | `max_bytes` divided by 7 (YAML), 3 (TOML, `literal` and `code`), 8 (JSON) or 3 (XML) | checked before parsing, since the YAML and TOML parsers build a whole document or expression before errata sees it. errata counts in one pass an upper bound on the nodes the parser can build: two for each byte after which a key, a value or an item can start, with YAML's NEL, LS and PS line breaks among them, and a UTF-16 YAML file counted as the UTF-8 the parser reads. A file of one-character items counts one for each byte, an ordinary file one for every 3 to 16: a 6.3 MB Helm index has 6 times room at the default, a 7.9 MB uv.lock 4.8 times, a 7.4 MB Google API document 8 times. The limit bounds nodes, not memory, since a node costs more or less by its shape. The densest files measured so far at the default peak at 2.0 GB in YAML (mappings of 62 anchored, tagged keys), 2.55 GB in TOML (inline tables of dotted keys of 500 parts) and 0.42 GB in JSON (objects nested 900 deep), and grow in proportion to `max_bytes`; 32 MiB of one-character items ran out of 4.7 GB in YAML without the limit. Raise `max_bytes` to read a denser file. For XML errata counts each element, attribute, namespace declaration and text node as it builds them from encoding/xml's tokens, since it builds the tree itself. The densest of 39 real XML files, MARC library records, holds a node for every 11.5 bytes, almost 4 times the room at the default. The densest file XML can write, text between empty elements (`x<a/>`), reaches the limit at 28 MB, which takes 2.3 to 2.4 s and 0.9 to 1.1 GB; 32 MiB of empty elements takes 2.7 to 2.8 s and 1.3 to 1.6 GB. An attribute costs more memory than an element, since encoding/xml builds a whole start tag before errata counts it: the densest XML measured so far, one start tag of 8.4 million attributes in 32 MiB, takes 2.8 to 2.9 s and peaks at 1.9 to 2.1 GB before it is refused. Each XML figure is the range of five runs of `errata check` on the build node (4 cores, 4 GiB), timed whole and with the process's peak resident memory |
| values per extractor | 100000 | each node of a mapping that `as: map` hands over counts as one, the mapping itself included, and so does each record and each node of its fields. Every value is kept in memory and printed; a regex `(\d*)` matches at every byte. A path that selects more nodes at any step stops there. The values of one extractor also hold at most `max_bytes` bytes in all, since YAML aliases can repeat a value, decoding can lengthen one, and an XML element's value holds the text of every element inside it: `//a` over 1000 nested elements around 30 MB would return 30 GB, and is refused. Each reader counts as it reads, and the rule counts every extractor's values again, with their bytes, before it compares them, and refuses a value whose location names no path inside the repository; it reads the name as written, without following links, which the readers check when they open a file. It reads the name the same on every OS: a path that starts with `/` or `\`, whose first name once `.` and `..` are resolved is a drive such as `C:` (`C:x`, `./C:x`), or whose `..` leaves the root with `\` read as a separator or as part of a name, is outside, and a name Windows keeps for a device, such as `aux.yaml`, is inside. A `file:` or a `files:` entry that is outside this way is refused when the config loads. A path that holds a control character, such as a newline, which the text output would print as a line of its own, a direction control (U+061C, U+200E, U+200F, U+202A to U+202E, U+2066 to U+2069) or a line or paragraph separator (U+2028, U+2029), which a SARIF viewer would act on, is refused in a `file:` when the config loads, in a tracked file a glob matches before it is read, and in a value's location. 100000 regex matches in 4.3 MB take 0.8 s and 45 MB |
| documents in strings | `max_bytes` in all, and the nodes `max_bytes` allows | the documents an extractor's `embedded` steps parse out of strings count together, as one more file: their bytes against `max_bytes`, and the nodes each can hold, counted as for a file of its format at its bytes per node, against `max_bytes` too. A string YAML aliases repeat counts each time. The nodes YAML aliases add, the filter work and the values count over the file and its documents together, so a run reads at most twice `max_bytes` for one extractor. Over a set of files, the documents in the strings of every file count together against the set's `max_bytes`, as one more file of the set |
| depth | 1000 | each key, each part of a dotted TOML key or table header, and each element is one level, and an array table's element one more. The deepest of 56 real files measured nests 25 |
| YAML aliases and merge keys | 1000000 nodes, for every file of `files` together | each alias adds the nodes of its anchor, and so does each mapping a merge key names, counted for the whole file before anything is built from them. A key counts by its length too: each 64 bytes of a key that a merge key copies count as one node more, and an alias used as a key counts one node and one more for each 64 bytes of its anchor's text, so a file that merges or repeats long keys many times reaches the limit instead of taking minutes. errata keeps one copy of an anchor, so 5000 mappings that merge one of 99 keys, at the limit, take 0.15 s and 51 MB |
| GitLab CI resolution | 150 included files, 11 levels of `extends`, 10 of `!reference`, 200 `parallel:matrix` jobs, 1000000 steps | GitLab's own limits on includes (its default), extends, `!reference` and matrices, and a step for each key a merge, an extends or a `!reference` touches, the bound YAML aliases have, since nested `!reference` lists repeat what they select without the file growing. Each is checked as the configuration is built (see [`gitlab-ci`](#gitlab-ci)) |
| GitHub Actions matrix | 256 jobs, 65536 combinations before `exclude:`, 1000000 steps | GitHub's own limit on a matrix's jobs, and a step for each key an `include:` or `exclude:` entry compares and for each 64 bytes of a value it compares, the bound YAML aliases have, since each entry is matched against every combination (see [`github-actions`](#github-actions)) |
| `etc` includes and Match decisions | 16 nested includes, 10000 files, 100000 `User`, `Hostname` and `Tag` lines, and 128 units of work a byte | OpenSSH's own limit on nested includes, and core's on files and values. With `match:`, errata decides each block's line once, and each `User`, `Hostname` or `Tag` line once, in the order read, so a file of 8000 of those lines under Host blocks and 8000 Match lines of distinct users takes about eight times as long as one of 1000 (TestMatchShadowIsLinear); each block decided, and each pattern matched, is charged to the read's work budget, the one an INI file's read has (see [`etc`](#etc)) |
| regex time | 10 s for each 32 MiB of `max_bytes`, and never less than 10 s; for `files`, one limit the searches of every file share; for a pattern that references values, one limit that checking every value and its search share; a `context`'s searches share the limit of the pattern's | the search looks at the clock every 256 characters it reads, so one long search is stopped too. A pattern whose optional tail scans the rest of the line, such as `(\d)(?:.*x)?`, searches the line again after every match: 40 KB of one line took 27 s. One search that finds nothing, or only a match at the end, costs the file times the pattern's width: `([0-9a-f]{40})` over 32 MiB of hex words took 28 s, and `([ab]{0,1000}c)` over one line of 1 MiB of `b` that ends in a `c`, which the search reads whole to reach it, 19.6 s on the build node; each is refused at 10 s. The slowest ordinary pattern measured over 32 MiB, `([A-Za-z0-9+/]{64,}={0,2})`, takes 4.7 s. A pattern that starts with a literal skips to each place the literal occurs and tries the pattern there. Where the next place is less than 64 bytes past the text the last try read, or a try reads more than 4 KiB, it searches every place from there on, as it does a pattern without a literal, so it reads at most 4 KiB more than a search of every place does. Over 32 MiB of errata's README, repeated, on the build node, `commit ([0-9a-f]{40})` takes 0.01 s, where a search of every place takes 0.82 s. A pattern that starts with no literal but whose every match holds one of a few, as `([\x{2013}\x{2014}])` holds one of two dashes and `(\w*[Gg]etFeatureFlags\w*)` one of two spellings, scans for those literals and searches only the line of each place one occurs, and up to three lines either side of it when a match can hold that many newlines. A pattern with `\A` or `\z`, one whose match can hold more newlines, and one that needs no literal, such as `([a-z]+)`, is searched at every place. Over a 29 MB tree on one core, the class of two dashes takes 0.24 s, where a search of every place takes 1.6 s |
| a value a regex pattern references | 4096 bytes, and not empty | its pattern is compiled once for each file it searches, and up to twice more, and Go's size check does not stop a long literal: one value of 1 MiB took 1.4 s and 824 MiB of allocation, and one of 4 MiB 5.6 s and 3.8 GB. An empty value would let the pattern match its context alone. See [Values of another extractor](#values-of-another-extractor) |
| regex capture groups | 32 | a search tracks every group for every thread it keeps alive; 100000 matches of a pattern of 32 groups take 0.5 s and 29 MB |
| filter work | 4000000000 bytes for the filters of one path, over every file of `files` together | for each member tested, each comparison and each step after `@` counts 256, plus the bytes of each key it looks up and of the literal it compares, counted before the members are tested. A test that a path exists counts each step as it takes it, and a filter inside it counts its members as the outer one does, against the same total. At the limit, with 64 comparisons on each member, the worst shapes measured take 0.36 s to 1.42 s; on the build node, a test whose `[*]` steps fan out through shared nodes reaches the limit and is refused in 0.18 s |
| filter depth | 4 | parsing a filter and testing a member each recurse once for each filter nested inside another; membership takes 2 |
| XML path terms | 32 steps and predicates | each step reads at most every node of the file once, and each predicate the nodes its step keeps, so a path costs the file's nodes times its terms. 32 `//` steps over 8.4 million elements take 2.4 s after the parse. A comparison is counted against the filter work: 256 for each child or attribute it looks at, and the literal's length for each value of the same length it compares |
| Markdown parse time | 30 s for each 32 MiB of `max_bytes`, and never less than 30 s | goldmark is quadratic on some shapes and cannot be stopped from outside, so errata looks at the clock on every call goldmark makes into its parsers. 32 MiB of express's changelog, repeated, parsed in 15 s on a loaded 4 core machine and in 1.9 s on the build node. Of 42 hostile shapes at 32 MiB, each was read or refused at most 0.08 s after the limit on the build node. Three of them, lines of `*` and `_` runs, ran to the limit until the scan for closing runs below had a limit of its own. A fourth ran to the limit until that scan counted goldmark's walk of the paragraph's runs: a paragraph of runs followed by lines of emphasis inside words |
| Markdown nodes | `max_bytes` divided by 4 | counted as the parse builds them: three for each inline node, two for each line, one for each block and each emphasis. For the `markdown` extractor's table target, each paragraph that may hold a table counts, before the table is read, three for each cell its rows may make, a cell for each column of the delimiter row, and one for each row and three for the table. The aws-sdk-go-v2 changelog of 2.9 MB makes the most of 5962 real Markdown files, 321763, 4% of the limit at the default |
| Markdown table padding | as many empty cells as the table has bytes | a GitHub table gives each row a cell for each column of its delimiter row, so n columns over n rows of one byte made n squared cells: 9.6 KB made 2.56 million and allocated 512 MiB. errata counts the cells each row lacks, at least the columns less the row's pipes and one, and refuses the table past its bytes, as cmark-gfm bounds the cells it completes, so a table's cells are linear in its bytes |
| Markdown open blocks from line to line | `max_bytes` divided by 4 | goldmark records each block other than a paragraph that goes on to the next line and makes no node for it: 32 MiB of lines of 100 block quotes made 33 million and took 3.3 GB without the limit. The most in a real file is 56921 |
| pieces of the prose | `max_bytes` divided by 4 | a run of the file's bytes, or a space or newline errata writes. A run of blanks rewritten as one space starts two, so 32 MiB of a letter and a tab took 3.3 GB without the limit. The most in a real file is 92147 |
| Markdown nesting | 1000 levels | the text of a paragraph in 998 block quotes is at the limit |
| AsciiDoc pieces | `max_bytes` divided by 4 | a piece is a value, a run of lines of the text read, or a table cell, each 24 to 32 bytes, so a read holds about six times its limit at most, as the Markdown pieces do. The densest shape, lines of `//` read by a comment pattern, reaches the limit at 8388608 comments in 2.5 s with 1480 MiB allocated on a worker node (3 cores) at 32 MiB, and a paragraph of 32 MiB of `a` and `//` lines, which the limit lets through, takes 2.4 s and allocates 1645 MiB. Without a pattern each piece is a value, and the read stops at 100000 |
| AsciiDoc nesting | 1000 levels | delimited blocks inside one another, such as `====` and `****` in turn, each one level. 998 nested blocks around 32 MiB of text take 1.4 s and allocate 32 MiB on a worker node |
| HTML tokens | `max_bytes` divided by 4, and one more | a tag, a comment, a doctype or a run of text is one token, for the `html` extractor and for the HTML blocks of a Markdown file together. One tokenizer reads all of a Markdown file's HTML blocks; a block that ends inside a tag, a comment or a script's text needs a fresh one, with a buffer of 4096 bytes, which counts as 1024 tokens, and the tokenizer has read that comment or text past the block's end, to the end of the HTML at worst, so those bytes count too, one token for every 4. Without that count 500 blocks of `<div><!--` before 16 MiB of HTML took 56 s. The tokenizer reads each byte once; the bound is on what errata builds for each token. The densest of 347 real HTML files over 10 KB measured, 14 MB in all, has a token for every 6.4 bytes (RE2's syntax page). On builder, 32 MiB of `<b>xyzwv`, at the limit, read as one code block in 0.84 s with at most 745 MB of heap, and the Go spec repeated to 32 MiB in 0.25 s and 306 MB |
| HTML text pieces | `max_bytes` divided by 4 | as for the pieces of Markdown prose: 32 MiB of a letter and a tab under a heading is refused at the limit after 0.78 s and 1.04 GB of heap, the densest shape measured; cells of `<td>ab` reach the token limit at 0.94 GB |
| HTML nesting | 1000 elements open | errata follows the elements open in an HTML file, or in each HTML block of a Markdown file, with one entry for each (HTML structure). Every element open counts: a table nested in a cell opens four, `table`, `tbody`, `tr` and `td`, the `tbody` and `tr` implied when a page leaves them out, as a browser implies them, so tables nest 250 deep. A formatting element a block's end closed is reopened before each text that follows, as a browser reopens it, at most 3 of a name and 39 in all: 8 MiB of short paragraphs after a `<div>` that closed 36 of them scan in 0.59 s on builder, against 0.25 s with none to reopen, about 2.4 times as long, and the time still grows with the file's size alone. An end tag that a browser's adoption agency rebuilds around blocks counts each element and entry the rebuild moves as a token, so a page that rebuilds a deep stack end tag after end tag meets the token limit: 1 MiB of such end tags under 950 elements took 14.66 s on builder before the charge, against 34 ms for the same end tags with nothing open, and is now refused |
| runs of `*` and `_` in one paragraph | 5000 | goldmark matches each closing run against the runs open before it, so a paragraph costs up to the square of its runs: with goldmark 2.1.8 the slowest of ten shapes of 5000 measured, such as `****_a*a` 1663 times on one line, takes 0.062 s on the build node. From 256 bytes or more before the end of a line goldmark matches no emphasis at once, so there each emphasis is two runs. A CommonMark table, which errata reads as one paragraph, of 300-byte rows with `**x**` and `_y_` in the cells is refused at 1251 rows; a table of narrow rows, whose emphasis matches at once, is not. The most in a real paragraph is 286 |
| Markdown scan for closing runs | `max_bytes` times 2 | from each run of `*` or `_` that opens with fewer than 256 bytes left on its line, goldmark looks to the end of the line for a run to close it, so runs that close nothing cost up to 255 bytes each: without the limit, 32 MiB of lines of 85 of them scanned 330 MB, ten bytes for each of the file's, in 2.2 s on the build node. errata counts the rest of the line for each such run left open, and the bytes up to the closing run for each emphasis goldmark matches at once, which goldmark reads at most twice. From such a run that may also close, goldmark walks the runs of the paragraph before it, and errata counts a byte for each run so far, before every unmatched run that may close and every emphasis matched at once whose opening run follows a character goldmark does not read as a space (goldmark's spaces are tab, line feed, carriage return, space and the spaces above ASCII, not the vertical tab or the form feed): 4990 runs followed by lines of `a*b*c` took 3.99 s at 1 MiB and 16.6 s at 4 MiB on the build node, and ran to the time limit at 32 MiB, where the build node now refuses it in at most 0.39 s. Of 5341 real Markdown files (a Go module cache and npm packages, 42 MB, measured on 2026-10-25 and not kept), the most is 140541 bytes, 0.2% of the limit at the default, and the densest counts 0.99 for each of its bytes. goldmark up to 2.1.6 scanned from every run to the end of its line, so a line of runs cost the square of its length |
| link reference definitions | 10000000, the definitions at the start of a paragraph times its lines | goldmark copies the paragraph's lines once for each definition it takes out: 3162 definitions, at the limit, take 0.08 s. The most in a row in a real file is 343. Put blank lines between the definitions |
| a line of an HTML block | 1 MiB | goldmark scans such a line in calls errata cannot stop: a tag of 32 MiB took 0.59 s, and 0.02 s at the limit. The limit dates from goldmark v1, whose regular expressions took 11 s over the same line. The longest in a real file is 1801 bytes |
| prose | twice the size of the file | the regex time limit, which scales with the file, then holds for the prose too |
| ini and properties work | 128 units for each byte of the file and of the spec's names, and 1048576 more | each read makes one pass over the file and keeps only the values it selects, so it needs no node limit. A template's read makes two more, for its blocks, which keep a few words whatever the file holds: 32 MiB of the densest ERB blocks, `<%{%><%}%>` on each line, allocates 1072 bytes against 600 for the same bytes in a plain properties file, and reads in 3.4 s against 0.55 s on a worker of 2 cores, anon at most 110 MiB: the slowest shape that reads at 32 MiB. Every loop that reads a line, compares a name or matches an ansible host against a range charges the budget; a unit is 0.3 to 3.5 ns on the dense shapes measured, the ERB scan dearest, so a read that spends the whole budget at 32 MiB (about 4.3 billion units) takes 1.5 s to 15 s. Real files spend 2 to 8 units a byte. On the same worker tox, a key of each letter in each of a million sections, reads in 3.1 s. The worst shape found, lines of ten 17 digit ranges against a spec host of 1024 bytes, is refused at the budget in 5.9 s, where it would have run for about 350 s; a range bound of 4 million digits is refused in 0.1 s, and php fallbacks nested 131000 deep in under 0.01 s |
| envfile work | the budget of an ini or properties read | each statement costs a line's work, each pass of a substitution its bytes, and each byte it copies from a key 32 units, so a read copies at most a 32nd of its budget, 134 MB at 32 MiB, and a chain of keys that each repeat the one before is refused before its values fill memory. That bounds the bytes copied; the memory is about three times that, since a value grows by appends and the reader keeps a copy of each key's value: 32 MiB of `${A}` for a value of 4 KiB is refused in 0.45 s after 733 MB allocated, anon 395 MiB above its base on a 2 core worker. A word inside a word is read again at each level, so nesting costs the square of its depth and is refused for work long before 1000 levels, the depth limit. Real files spend 1.9 to 5.6 units a byte (20 files: compose-go's fixtures and five projects' `.env.example`). At 32 MiB on a worker node the slowest shape that reads takes 1.6 s on a 4 core worker and 3.1 s on a 2 core one (a key on each line). The most memory measured is 6.7 million distinct keys of four letters: the reader keeps every key's value for the substitutions after it, so it reads in 3.1 s after 801 MB allocated, anon 517 MiB above its base, on the 2 core worker, and the same as a template file such as `.env.j2`. Words nested 2.8 million deep are refused in 2.3 s |
| shell nesting | 20000 calls of the parser's stack, and syntax 20000 levels deep | mvdan.cc/sh recurses on nesting, and a stack overflow ends the process: 1 MiB of `"$("` passed Go's 1 GB limit. The parser reads through a check that counts its stack every 16 KiB, so it stops within 16 KiB of the limit; about 340 levels of parentheses in `(( ))` or 1800 of `$( )` reach it. A pipeline, a list or a sum is one level deeper for each command or term, and errata walks it by recursion: 32 MiB of `+1` passed Go's limit there. See [`shell`](#shell) for the times and memory |
| a shell statement | an eighth of `max_bytes`, 4 MiB at the default | the parser holds one statement's syntax whole while it reads it, up to 200 bytes of memory for each byte: 4 MiB of `a\|a\|a` took 0.87 GB and 8 MiB 1.7 GB, so 32 MiB would take about 6.6 GB; the limit refuses it with 0.88 GB, and eight groups of `a;a;a` at the limit read with 1.43 GB. Counted to the 1 KiB the parser reads at a time. The largest statement of eight real scripts measured is 149802 bytes |
| Dockerfile size | `max_bytes` divided by 32, 1 MiB at the default | BuildKit's parser builds the syntax of the whole file before errata reads an instruction, and holds up to 164 bytes of it for each byte of the file: on builder, 1 MiB of lines of one unknown word held 164 MiB once parsed and 2 MiB 329 MiB, of `ENV a=` pairs 159 and 319 MiB, of `EXPOSE 1` words 79 and 158 MiB, and of `FROM a` lines 49 and 99 MiB, so 32 MiB would hold about 5.2 GB. errata refuses a larger file before the parser sees it, naming the limit. At the default the densest file read holds 164 MiB, and at the 64 MiB ceiling 329 MiB; a read of the densest shape allocates up to 469 MiB for each MiB of the file. Set `max_bytes` higher to read a larger Dockerfile |
| Dockerfile line | 65536 bytes with its line end, as BuildKit's scanner holds a line | a longer line is refused, naming it, as `docker build` refuses it; a stage `FROM` another copies its variables, and each copied variable is charged to the read's work, so a file of many stages, each `FROM` one with many variables, is refused for work (see [`dockerfile`](#dockerfile)) |
| Jenkinsfile nesting | 1000 levels of blocks, and of strings and the `${ }` inside them | the lexer reads a string's `${ }` and the strings inside it on a stack of its own, and the scan keeps one entry for each block it is inside, so a file of nothing but `{` or `"${` is refused at the limit instead of growing either stack. Memory stays at about 150 MB for every shape measured at 32 MiB (see [`jenkins`](#jenkins)) |
| go.mod and go.work lines and tokens | `max_bytes` divided by 64 | `tool_version` and `dependency` check it before golang.org/x/mod/modfile parses the file, since it builds the syntax of the whole file first, at 150 to 440 bytes a line or token: without the limit, 32 MiB of lines of one short token took 2.1 GB and 4.1 s, and of commas on one line 1.9 GB. errata counts an upper bound in one pass: each line end, each `(`, `)`, `[`, `]`, `{`, `}` and comma, each quote and backquote that can start a string, and each start of a word. A go.mod of requirements holds one for every 7 bytes, so at the default the limit reads one of about 3.5 MB. The densest files measured at the limit take about 0.5 to 0.75 s and up to about 320 MB: 32 MiB of unknown directives of 129 bytes, or of lines ending in a comment, since modfile keeps an error for each line |
| Go source tokens | `max_bytes` divided by 8, 4194304 at the default | `code` counts a Go file's tokens with `go/scanner`, which builds nothing, before `go/parser` builds the syntax of the whole file and the reader its constants, up to about 175 bytes of memory for each token. Without the limit, 8 MiB of `const A = 1+1+...` lines took 447 MiB, so 32 MiB would take about 1.8 GB, past a 2 GiB runner. The densest shape measured at the limit, 400000 `const Ai float32 = P` lines and a constant that sums them, 15 MB, read in 2.2 s with 691 MiB anon on the build node, and 743 MiB on a slower worker node; 15 MB of `const A1 = 1` lines took 314 MiB. A real Go file has a token for every 4 to 6 bytes, so one of up to about 16 MiB reads at the default |
| Go constant work | 8 units for each token of the file, and 65536 more | each expression `code` evaluates costs a unit, and a number literal a unit for each 8 bytes. An operation on numbers costs a unit for each 64 bits of its operands, a rational's numerator and denominator together, and a multiplication, a division, and an addition, a subtraction or a comparison of rationals, which `go/constant` cross-multiplies, a unit more for each pair of the operands' 64 bit words. A comparison of two strings costs the bytes of both, which `go/constant` joins to compare. So a read costs time in proportion to the file's tokens, and a comment, which is no token, buys no work. Without the budget, an `iota` block whose every spec repeats an expression of m literals cost m squared (98 KB took 2.7 s), a string compared with itself again and again its length each time, and a rational of 8169 bits summed a million times, 4 MB, 12.8 s. Each figure is an example, not a ceiling. At the token limit that `iota` block, 10 MB, is refused after 7.0 s on the slowest worker node and 3.4 s on another. The slowest shape measured is the same block of typed `float32` leaves, each addition rounded to `float32`, which costs 4.4 times the time per unit: 1.5 million tokens of it are refused after 5.8 s on the slowest worker node, so at the token limit about 16 s; the sum of a million rationals of 8169 bits is refused after 0.96 s, and of 3300 bits after 0.41 s, on worker nodes, and the `iota` block behind a comment of 22 MiB after 1.1 s. The specs that repeat an expression that reads no `iota` share its one value |
| walk entries | 1000000 files and directories | a `tool_version` extractor without `files` walks the repository; the entries of the directories it passes over are counted, what is inside them is not. The largest tree measured, a Go module cache, holds 136007. One directory of 999999 files takes 3.0 s and 3 MB on the build node: a file costs the walk a few microseconds |
| walk directories | 200000 | a directory costs the walk an open and a listing, and a pin in it a read, so this is the walk's bound on time: 199000 directories with a 144-byte `.tool-versions` of another tool in each take 26.3 to 30.0 s and 69 MB on the build node (66.4 s on a busier node), and 199999 empty ones, which git cannot check out, 7.0 to 9.2 s. A million empty directories took 82 s before the limit. The largest tree measured holds 27149 |
| walk names | 16 MiB | the walk opens each directory from the one above it and holds the names of the directories it has still to walk, not their paths, so a long path costs its length once: 60000 directories of 250-byte names below a path of 3765 bytes take 8.2 s and 36 MB, where whole paths took 1.67 GB for 200000. Past the limit, as for 200000 such names in one directory, the walk is refused in 0.9 s |
| walk depth | 64 directories | the deepest tree measured nests 17. A chain 64 deep with 15000 files in each directory takes 3.9 s and 3 MB |
| git tags on HEAD | 64 MiB of `packed-refs` and 1000000 refs in it; 1000000 entries below `.git/refs/tags`; a ref name of 4096 bytes; 5 symbolic refs; 16 tag objects a tag leads through; 1000 packs; of a packed object, 4095 deltas and 64 KiB of each object of the chain; 32 MiB of rebuilt objects kept; 256 MiB of work in all | `package_version`'s `tag` reads the refs whole, as git's index is read, and an annotated tag's object only where `packed-refs` does not peel it. A loose object is inflated to its first 256 bytes, from at most 64 KiB of the file, enough for its header and a tag's object line. A pack is searched through its index where it lies, some 20 reads for millions of objects; an object it stores as a delta is rebuilt from its chain of bases, each object at most 64 KiB inflated, since git deltas a tag only against other tags, which are a few hundred bytes or a few thousand signed. Each object rebuilt is kept, so the chains of the tags a fetch packs, which share their bases, are read once. git's `gc --auto` repacks at 50 packs. One budget of work holds the whole read, shared by every tag: each byte a zlib stream takes or gives, each byte a delta writes, 1 KiB for each object or delta read, and 4 KiB for each search of an index, some 20 reads; an object peeled once is remembered, so tags that name it again cost nothing. Each `package_version` extractor with `tag` has its own budget, so the config, never the repository, sets how many reads there are. 20001 annotated tags off HEAD, each a loose ref with its object a delta in a pack, as a fetch writes them, do 66 MB of it in 0.91 s on the builder node; packed-refs with ^ lines do none. The shapes a sender may choose are refused at the budget: a 64 KiB tag under a chain of 4095 deltas that each copy it whole, named by 1000 tags, in 47 ms, and 64 such chains of a 200 byte tag, 262144 objects to read, in 0.78 s, the slowest shape measured; each figure on builder (4 cores, 4 GiB), anon at most 115 MiB |
| git index | 64 MiB, whatever `max_bytes` is, and 1000000 entries; a path of 4096 bytes, and 64 MiB of paths in all | a glob in `files` reads `.git/index` whole and keeps the path of each entry: an entry is about 70 bytes and its path, so 64 MiB holds some 600000 files, and the entries limit is the walk's. A version 4 index writes each path as what it keeps of the one before and a suffix, so 65 bytes of the index can make a path of 4096 and 64 MiB of them gigabytes of paths: a path is held to 4096 bytes, the longest a file may be named, and the paths together to 64 MiB, which an index of plain paths cannot pass. An index read with the wrong object format is refused, since each entry's path must be the length its flags give |
| `files` of `env`, `yaml`, `json`, `jsonc`, `json5`, `toml` and `regex` | 64 entries in `files`; 256 MiB of paths matched, each glob's weight times the bytes of the tracked paths it is matched against; 10000 files read | each glob is matched against the tracked files below its literal directory, `deploy/` for `deploy/*.env`, which a binary search finds in git's index, sorted by path; a glob whose first segment holds a wildcard, such as `*/*.env` or `**/*.yaml`, is matched against every tracked file, and so is every glob over an index out of git's order, which git itself refuses to read, and the refusal says so. A match costs time in proportion to the path, about 33 ns a byte on a 3 core worker node. A glob without `**` weighs 1, and one with `**` weighs its other segments, since the match retries what follows the last `**` at each later segment of a path: `infra/**/*.yaml` weighs 2. The weight is then multiplied by one for each 8 bytes of the glob's longest segment that holds a `*`, since a match tries what follows a `*` at each byte where it could end: `**/*` and 251 more bytes, over segments of 255 bytes, took 655 ns a byte of path at a weight of 1, and takes 28 ns a weighed byte on a 2 core worker node at its weight of 32. Each byte of a character class, its brackets included, counts as 3 bytes of the segment, since a match reads a class again at each byte it tests: twenty classes of 13 bytes after a `*` took 72 ns a weighed byte with each byte counted once, and take 21 ns with 3 cores at their weight of 98. An index may hold 64 MiB of paths, over which 64 globs took 167 s. The bytes to match are each glob's weight times the bytes of the paths it is matched against, known once the index is read, so a spec over the bound is refused before any glob is matched. The bound fits about 22 MB of paths for a dozen globs with a wildcard first, some 450000 files of 50 bytes or 320000 of 70, and 4 such globs over a million files of 60 bytes. A very large monorepo with many such globs is refused, which makes the rule unknown: list fewer globs, or start each with its directory. A file costs an open, a stat and a read of its first bytes before its reader runs, however small it is, so a glob over a million empty files would run for minutes; 10000 empty files take 0.9 s on the build node, with the 4 cores its runner pod gets, and allocate 12 KB each |
| the values of `env`, of `dependency`, or of `files` | 100000 and `max_bytes` in all | a CI file repeats a value for each job that inherits it, so the values of every file, job and step together hold to the limits of one extractor's. A Jenkinsfile is read again for each stage that sets the variable, all within the extractor's one work budget, so a file of hundreds of such stages is refused at it: 400 of them are refused in 1 s |
| `package_version` files | 64 in `files` | a manifest gives at most two values, so 64 files stay under the limit on values by construction; a package has a manifest or two of each kind, and a rule over more packages names several extractors |
| files one extractor reads | `max_bytes` in all | a walk may find many files, and symlinks or copies may repeat one, so the files of one extractor are read up to its `max_bytes` together, as one file is; in `tool_version` and the `files:` of yaml, json, jsonc, json5, toml and regex, links that end at one file read it once, and `env` and `package_version` read each name they list. 100 links to a 32 MiB file take 0.4 to 0.7 s, where reading each link took 31 to 64 s in all before |
| a walk for markers | 100000 files, 2 GiB read, 100000 markers | the `marker` extractor opens every file its `files` name, and `errata-unbound-markers` every file any of them names. Measured on the builder node, each figure in proportion to the walk: 20000 small files, a tenth of them Markdown and a tenth Go holding a marker each, took 0.66 s and 144 MiB allocated, so 100000 take about 3.3 s; 256 MiB of files without the bytes `errata` took 0.34 s, so 2 GiB about 2.7 s; 128 MiB of Markdown that holds them, each file parsed, took 3.0 s, so 2 GiB about 48 s. A run reads and parses each file once, whichever walks take it in, so the cost of n rules that read markers over one tree is one walk and n listings of git's index, not n + 1 walks. Every file counts its size against the bytes read, a file over `max_bytes` too, which the walk reads in pieces of 1 MiB for the bytes `errata`. A Markdown file it parses holds to the Markdown limits above, and the markers of one walk to the cap on values |
| file name | 4096 bytes | the longest path Linux opens. A longer `file:` in an extractor is a load error, since every message about a file names it whole |
| quoted text | 64 bytes | errata's message that quotes a key, an anchor or a number from a file, or a path, a pattern, a file or a selector from `errata.yaml`, cuts it there and writes `...`, since a message goes into the CI log and the JUnit report. A parser's message, such as yaml.v3's for an unknown anchor, which quotes the anchor's name, is cut at 256 bytes. A rule's message quotes a value of at most 256 bytes whole. Of a longer one it quotes 256 bytes, from 32 bytes before the first byte where it differs from the other values of the message, marked as in `(from byte 266 of 299)`, so two long values that differ only at the end still print differently |

The regex search finds exactly the matches Go's `FindAllSubmatchIndex` finds over the whole file.
The clock only ends a search early, and a search it ends makes the rule unknown, never a short list
of values. Apart from the regex search, errata holds memory in
proportion to the nodes a file holds, not its lines: 32 MiB of newlines after one JSON value peaks
at 182 MB, and a regex over them at 85 MB.

A `text` extractor's match time, values and capture groups are bounded as a `regex` extractor's
are. The real files measured are 5962 Markdown files, 88 MB of changelogs and READMEs from Go
modules and npm packages, and none is refused. Peak memory depends on the file's shape within
these bounds, so errata states no ceiling. The densest shapes measured at the default, as
examples: 2.0 GB for one paragraph of nine-byte lines lazily under 499 list items, 2.0 GB for the
same lines under a setext underline, and 1.7 GB for GitHub table rows read as one paragraph. A
refusal for nodes, open blocks or pieces says to raise `max_bytes`; one for the time, the nesting,
the runs, an HTML line or the prose says that a `regex` extractor can still read the file.

A `comment` extractor's match time, values and capture groups are bounded as a `regex` extractor's
are. Its lexer reads the file once, each byte a bounded number of times, since every fence of a raw or
long string is bounded, and holds the comments' text, which is never longer than the
file.

The `ini` and `properties` values hold at most `max_bytes` bytes in all, as every extractor's
do; a git key with no `=` reads as `true` and a properties byte above 0x7F read as `iso-8859-1`
takes two, so the values can outgrow the file. At 32 MiB the most memory a shape measured takes is
403 MB, an ansible host of many variables. A properties value of bytes that are not UTF-8 took
194 MB when errata read each as U+FFFD, three bytes; read as `iso-8859-1` it takes two, so that
figure bounds it. A 64 MiB file read with `max_bytes: 67108864` took at most 714 MB, for such a
value joined over 1000 lines (383 MB on one line), measured the same way.

`max_bytes` sets one extractor's file size limit, in bytes, higher or lower, and every limit
above that scales with it: the nodes, the regex and Markdown time, and the Markdown counts. The
INI work scales with the file itself. Leaving it out, or writing 0, keeps 32 MiB. A negative
number, or one over 67108864 (64 MiB), does not load: the densest file measured at 32 MiB peaks at
2.55 GB, so one at 64 MiB may take about 5 GB, under the 7 GB of a hosted CI runner. GitHub warns
about a pushed file over 50 MiB.

```yaml
extract:
  chart_version:
    yaml: {file: charts/index.yaml, path: "entries.web[0].version", max_bytes: 67108864}
```

## When a rule is unknown

A file that is missing, does not parse or is over a limit makes the rule unknown, except a missing
file for `exists`, which is the value `false` (see [`exists` and `size`](#exists-and-size)). So does
a YAML or JSON file that repeats a key in one mapping, and a TOML file that defines a key or a table
twice or holds a number or a date out of range. errata finds a repeated key itself, with one hash
map per mapping, since the checks of the YAML and TOML libraries compare every key with every other.
A YAML file also makes the rule unknown for a key that is a mapping or a sequence, two alias keys of
one name in a mapping, a tag its value does not fit (`!!int x`), a merge key that names something
other than mappings, and an alias inside the anchor it names. errata refuses these inside a value a
merge key would add but the mapping sets itself, at any depth of merges, which yaml.v3 skips; that
includes an alias merged into the anchor it names, which yaml.v3 reads when the key that would
repeat the anchor is one the mapping sets. errata's messages quote at most 64 bytes of the file's
text, since a key or a number can be as long as the file; a parser's message is cut at 256 bytes. A
file that parses but holds no match gives zero values, and the rule is unknown unless `allow_empty`
lists the extractor; an agree rule with no value at all is unknown whatever `allow_empty` lists.
A value the file only computes makes the rule unknown too, unless `skip_not_literal` lists its
extractor (see [Values a file only computes](#values-a-file-only-computes)).

An XML file also makes the rule unknown when it is not well formed, as encoding/xml reads it in
strict mode, or not namespace well formed: no root element or a second one, an element left open,
an end tag that closes another element or none, text outside the root, a repeated attribute (two
prefixes bound to one namespace repeat one too), a prefix no `xmlns:` declares, `xmlns:p=""`, a
declaration of the prefix `xmlns` or of `xml` to another namespace, a reference to an entity a DTD
declares, a `<!DOCTYPE>` without a name, after the root element starts or a second one, any other
`<!...>` directive, an XML declaration anywhere but at the very start of the file (a byte order
mark may come before it) or a second one, and a processing instruction named `xml` in another
case, such as `<?XML ...?>`.

An INI, properties or env file makes the rule unknown for what its tool refuses, as the sections
on them say, and so does a file a `tool_version` extractor reads ([`tool_version`](#tool_version))
or a `package_version` extractor reads ([`package_version`](#package_version)), a manifest or a
lockfile a `dependency` extractor reads ([`dependency`](#dependency)),
a script that does not parse in its dialect ([`shell`](#shell)), and a Jenkinsfile
that does not lex ([`jenkins`](#jenkins)). A Markdown file parses whatever it holds, so only a bound under [Limits](#limits) refuses one.

## The check protocol

| Exit code | Meaning |
|---|---|
| 0 | the claim is true |
| 1 | the claim is false |
| anything else, a timeout, or a program that cannot be started | unknown: the check could not evaluate. Not an erratum, but it fails the run |
| none: an interrupt, `SIGTERM` or `SIGHUP` stopped errata before the program finished | unknown, with a message that starts `cancelled:` and names no timeout |

Stdout is the message. If stdout is a JSON object with a `message` string, errata uses that string.
errata holds at most 33554432 bytes (32 MiB) of stdout, and of stderr apart. It reads what the
program writes past that and drops it, and the program runs on to its exit or its timeout: the
verdict is still the exit code, and the message ends with a line naming each stream errata cut and
the bound. A cut stdout is no longer a whole JSON object, so the message is the text errata held. A
program check takes no `max_bytes`. The program runs with the repository root, or a copy of it
([`in_place`](#in_place)), as its working directory and receives `ERRATA_ROOT`, `ERRATA_CHECK_ID`
and `ERRATA_SCOPE` in its environment. Its stdin is empty. Read the tree from `ERRATA_ROOT`, not
the working directory: on a [witness](#witness) it is the fixture, while the working directory
stays the repository root.

On Linux and macOS the program runs in a process group of its own, which errata kills on a timeout
and again once the program exits, so a child it starts in the background does not outlive the
check, unless the child leaves the group, as `setsid` does. A child that keeps the program's stdout
or stderr open holds the check one second past the program's exit; a program that exited 0 is then
unknown, and any other exit keeps its verdict. On Windows errata starts no process group, and a
child left running there runs on. A generated check's generator runs the same way, and its exit
status is not a verdict ([`generated`](#generated)).

## Scopes

| Scope | Question | Needs |
|---|---|---|
| `repo` | Is this claim true of the files? | nothing |
| `live` | Is this claim true of the running system? | each provider the check names, installed, providing read |
| `applied` | Will this claim be true after an apply? | the provider the check names, installed, providing predict, a dry run |

A provider is a plugin that speaks [protocol 2](plugin-protocol.md#protocol-2) and provides render,
read or predict ([ADR 0023](adr/0023-a-provider-is-a-plugin-that-speaks-protocol-2.md)). A `live`
or `applied` check names its provider with `provider:`, and the key is required on both scopes:

```yaml
checks:
  - id: deployed-image-matches-chart
    reason: A hand edit can pin an older image than the chart names.
    scope: live
    provider: kubernetes
    run: [sh, checks/live/deployed-image.sh]
```

errata reaches the check's scope when `errata.lock` pins `errata-ext-kubernetes`, its build is
installed (`errata plugin install kubernetes`) and its describe reply names the operation the
scope needs. Until this release a live or applied check loaded without `provider:`, and was
always skipped; such a config no longer loads, and the message names the key to add. A program
check then runs as any program check does: it reaches the running system itself, and errata does
not call the plugin for it. When the plugin is not pinned or not
installed, or provides other operations, errata skips the check by name and the coverage line
gives its gap, which names the operation and the plugin, and for one that is pinned and not
installed, the install that puts it where errata looks (`--vendor` in a repository with
`.errata/plugins`, `--file` for a pin from a file):

```text
  skipped deployed-image-matches-chart (live): no installed plugin provides read: errata-ext-kubernetes is not installed; install it with errata plugin install kubernetes
```

When the lock pins the plugin and errata cannot run it, the check is unknown and fails the run:
that is a fault, not a missing system. The faults are a lock that pins no build for the platform
errata runs on, a build that differs from its pin, a describe reply that breaks the protocol, and
one that names a variable for read and predict that the lock does not record for the plugin.

A rule of scope `live` reads the running system with a [`live`](#live) entry through the provider
it names, and errata calls the plugin for it. When the read cannot reach the system at all, the
plugin's reply holds a gap and the rule is skipped with it:

```text
  skipped replicas-match (live): no cluster: no kubeconfig names one, from KUBECONFIG or the home directory's .kube/config, and no service account is mounted
```

A rule of scope `live` may read two systems, such as a host and a cluster, and lists both
providers: `provider: [baremetal, kubernetes]`. It runs only when errata reaches each of them, and
its skip line names each plugin it lacks and no other
([Two providers in one rule](#two-providers-in-one-rule)).

A rule of scope `applied` asks what an apply would store with an [`applied`](#applied) entry, by
the plugin's predict, a dry run, and a gap in the predict skips it in the same way.

errata never applies anything, and a provider only reads and predicts: the Kubernetes plugin's
predict is a dry run, sent only to a kind the API server serves itself. A skip does not fail the
run unless `errata check` is given `--fail-on-skip`.

A live rule of `kubernetes` that values the reconciler has not settled make false, such as those of
an object Argo CD has not yet synced to the checked commit, is pending rather than false. The state
the provider reports for the object's reconciler says when it has not settled them. A rule that is
still false with those values set aside stays false: an agree compares the other extractors' values,
and an assert is false only where its other operands decide it. A pending rule is no erratum and
passes the run unless `errata check` is given `--fail-on-pending`; a deploy job that must not pass
until the live system matches the files sets both flags. A rule its values make true holds whatever
the reconciler does next
([ADR 0032](adr/0032-pending-is-a-verdict-for-drift-the-reconciler-has-not-settled.md)).

A CI job that runs live rules right after a push races the reconciler. `errata check
--wait-for-reconciler <duration>`, such as `5m`, reads each pending rule's objects again every 10
seconds until no rule is pending or the duration runs out; it is off by default, so a local run
reads once. On stderr it prints the interval and the bound once, and each reconciler it waits on
with the checked commit once. It reads again a pending rule, and a rule that is unknown only until
a reconciler compares the checked commit: the orphans of an Application that compared an ancestor
of it, and drift its reconciler may count as settled by an older operation before it compares the
checked commit ([the reconciler model](#the-reconciler-model)). Such a rule stays unknown when the
duration runs out, and never becomes pending. Any other rule that turns true, false or unknown
during the wait keeps that verdict: a read the API server fails in the middle of the wait leaves
the rule unknown, which fails the run. A read again that gives a skip, because the cluster is
not reached or the reconciler now runs a later commit, leaves the rule pending, to be read again,
rather than a skip that would pass a run `--fail-on-pending` fails; the rule's message then ends with
what the newest read found. So a rule whose reconciler moved past the checked commit, as when
someone pushed again, stays pending until the duration runs out. A rule still pending when the
duration runs out stays pending, and `--fail-on-pending` decides the exit code. A round of reads in
progress then ends first, so the wait can run one round past the duration, and a duration under 10
seconds reads nothing again ([cli.md](cli.md#errata-check)).

### The reconciler model

A provider's read reports the reconciler that applies each object it returns, such as the Argo CD
Application that tracks it or the Flux Kustomization or HelmRelease that applies it, with its facts: the repositories it applies and the revision it last
applied from each, whether it syncs on its own and self-heals, the object's own sync status, and the
phase of its last operation. No key of the config names a reconciler. errata judges a live rule that
the live value makes false by one table, the same for every provider ([ADR
0034](adr/0034-the-read-reply-names-each-objects-reconciler-and-one-table-judges-the-drift.md)):

| The object's reconciler | The rule |
|---|---|
| none | false |
| its last operation ran for the checked commit and ended Failed or Error | false |
| applied an ancestor of the checked commit | pending |
| applied an ancestor of the checked commit, and may count its last operation, of another commit, as the checked commit's: that operation failed, or it succeeded and the reconciler does not self-heal | unknown, and while the reconciler has not compared the checked commit, `--wait-for-reconciler` reads it again |
| applied the checked commit, and reports the object Synced | false: a field git does not write, or one the reconciler ignores |
| applied the checked commit, object OutOfSync, and does not sync and self-heal on its own | false |
| applied the checked commit, object OutOfSync, and self-heals | pending |
| applied the checked commit, object OutOfSync, self-heals, and may count its last operation, of another commit, which failed, as the checked commit's | unknown |
| applied a commit that is neither the checked commit nor an ancestor of it, one the checkout does not have, or one a shallow clone cannot place | skipped, with the commit the cluster runs |
| syncs from no repository that is this one | skipped, with the reconciler and its repositories |
| reports no repository for a source, or no revision it applied from this repository | unknown |
| one the provider cannot read: no permission, or an Application or a Kustomization that is gone | unknown |

A reconciler may count its last operation as the checked commit's when the plugin says so
(`any_revision` in [the protocol](plugin-protocol.md#the-reconciler-of-a-read-object)).
`errata-ext-kubernetes` says so of an Argo CD Application in two cases. The first is an
Application with the annotation `argocd.argoproj.io/manifest-generate-paths`: when the commits
from the revision Argo CD last compared to the new one leave the annotation's paths alone, its
auto-sync compares the last operation's source and not its revision, so it takes that operation
for the new commit's. The second is a last operation that completed with no result, which Argo CD
counts as attempted whatever its revision. Either way, after that operation failed, or succeeded
without self heal, Argo CD does not sync again on its own, and errata cannot tell from the
Application whether that is so, so the drift is unknown where it would be pending. Before the
Application compares the checked commit it has not decided yet, so the wait reads the rule again.

The checked commit is the diff base when `errata check` has one, from `--base` or a merge request
or pull request pipeline, and HEAD otherwise, since a merge request's HEAD is a merge commit no
reconciler applies. Each message and gap names it and says which of the two it is. A reconciler
syncs from this repository when one of its repositories and one of the repository's git remotes
name the same repository, compared as Argo CD compares them, in any case, with or without `.git`
and a user, and as an https or an ssh address; an Application of several sources is judged by
that source alone. A gap names this repository's remotes without the user and password a URL may
hold, such as a CI job's token.

A read of several objects, as a selector of a kind and a namespace makes, judges each object by its
own row. An object that agrees with the files, or has no value at the path, decides nothing. Of
those that differ, one whose row is false makes the rule false, so an erratum in one object does not
wait on another's sync; else one whose row is unknown makes it unknown, else one skipped makes it a
skip, and else it is pending. So an object Argo CD has not synced yet, beside an untracked one that
agrees or has no value at the path, is pending. The same order decides across the extractors of a
rule. An `assert` keeps whole a read that holds an object whose row is false, since it cannot set
aside part of a list. A rule the live value makes true holds whatever its reconciler's state, and a
false the settled values give with the others set aside stays false.

The table judges the kubernetes form of [`live`](#live), whose `object` selects objects of a
cluster, through a plugin that speaks protocol 4, as `errata-ext-kubernetes` does from the release
that reads Argo CD, and Flux from the one after. Through a plugin of protocol 2 or 3, drift is
false, as before. The `orphans` form has rows of its own ([Orphans: live objects git no longer
holds](#orphans-live-objects-git-no-longer-holds)). The `pinned` form is not judged yet, and neither
is the form that reads a provider's own object; `errata-ext-baremetal` reports no reconciler anyway,
so drift on a host is false.

## Command line

[cli.md](cli.md) is the command line reference: every command and flag, the exit codes, and what
`--fail-on-skip`, `--fail-on-pending`, `--output` and the escaping of control characters do. It is
the help of the last release, written from it by `make cli-doc` in the commit a release tags, and a
release whose file differs from its help is refused. Between releases it describes the image and
binaries you download. `errata --help` and `errata <command> --help` print the help of the binary in
hand. [`errata check`](cli.md#errata-check), [`errata list`](cli.md#errata-list) and
[`errata version`](cli.md#errata-version) each have a section there.

Three decisions behind it have their reasons in an ADR. A skip under `--fail-on-skip` fails the run
as an unknown does, exit code 1 and no erratum
([ADR 0001](adr/0001-an-unknown-fails-the-run-without-being-an-erratum.md)). A pending rule passes
the run, and fails it under `--fail-on-pending`
([ADR 0032](adr/0032-pending-is-a-verdict-for-drift-the-reconciler-has-not-settled.md)).
`--output` writes a format to a file beside the text report on stdout
([ADR 0005](adr/0005-output-writes-a-format-to-a-file-beside-the-text-report.md), which has the
reasons and the rest of the rules).

### Running part of a config

`errata check --scope SCOPE` runs only the checks of that scope, and `--only ID` only the check of
that id, with its witnesses. Both repeat, and a check runs when it is of a scope `--scope` names and
has an id `--only` names, each when the flag is given. So one config holds the checks of every
scope, under one `required` list, and each CI job runs the part it can reach:

```sh
errata check --scope repo --fail-on-skip   # a job with no credentials
errata check --scope live --fail-on-skip   # a job that reaches the cluster
errata check --only version-agrees         # work on one rule
```

A check the flags leave out is not run and not skipped. `--fail-on-skip` does not count it, and
[`required`](#required) is not held against it: the loader compares `required` with every check of
the file before the flags choose, so a `required` list that names a live check loads and passes
under `--scope repo`. The text coverage line counts such checks after the skips and names the
flags, and a line under it names them for each scope:

```text
0 errata, 0 unknown. Coverage: ran 2, skipped 0, not selected 2 by --scope repo.
  not selected (live): pinned-image, synced
```

The line says `not selected 0` when the flags choose every check, so a run of part of a config
never reads as a run of all of it. SARIF names the flags and the checks they left out in a note,
and JUnit holds only the checks that ran and names the selection in its properties. `errata list`
takes both flags and lists what `errata check` would run with them
([Listing the checks](#listing-the-checks)).

These exit 2 before any check runs, and the message names what the config holds: a `--scope` that
is no scope, a `--scope` that no check of the config is of, an `--only` id no check has (the message
lists every id), and an `--only` id whose check is of a scope `--scope` does not name. So a
selection always chooses a check. It may still run none: a `live` check skips where its provider
is not installed, and a skip passes unless `--fail-on-skip` is given.

### The diff base

The diff base is the commit the change under check starts from. The range is `base...HEAD`, what
HEAD changed since its merge base with the base. That range is the change alone when the base is
the commit HEAD was built on: the branch's merge base when HEAD is the branch's own commit, or
the first parent when HEAD merges the change onto its target. A target branch's tip gives the same
range in the first case only. When the target moved on and HEAD is a merge, the merge base would
add every commit the target gained since to the change.

`errata check --base <rev>` names the base, as a revision `git rev-parse` reads as one commit: a
sha, a tag, `origin/main`, `:/text`. A revision git reads as a range, such as `HEAD~1..HEAD`, or
as an object that is no commit, such as `HEAD^{tree}`, is refused as that. No check reads the
base yet; the [`applied` scope](#scopes) will.

Without `--base`, errata takes the base from the CI system it runs in. It reads these variables and
no other, in this order, and the first source that names a base decides:

| CI system | Variables | The base |
|---|---|---|
| GitLab | `CI_MERGE_REQUEST_EVENT_TYPE`, `CI_MERGE_REQUEST_PIPELINE_BASE_SHA`, `CI_MERGE_REQUEST_TARGET_BRANCH_SHA`, `CI_MERGE_REQUEST_DIFF_BASE_SHA` | the first of the three shas that is set; the merge base `CI_MERGE_REQUEST_DIFF_BASE_SHA` only when the event type is neither `merged_result` nor `merge_train` |
| GitHub Actions | `GITHUB_EVENT_NAME`, `GITHUB_EVENT_PATH` | the payload's `pull_request.base.sha` for `pull_request`, `pull_request_review` and `pull_request_review_comment`; its `merge_group.base_sha` for `merge_group`. Any other event, `push` and `pull_request_target` included, names none |
| Jenkins | `CHANGE_TARGET` | the branch a change targets, read as origin's copy of it, `refs/remotes/origin/<branch>`, never a local branch of that name |

GitLab runs three kinds of merge request pipeline, which `CI_MERGE_REQUEST_EVENT_TYPE` names:

- `detached`: HEAD is the source branch's commit, and the base is the merge base,
  `CI_MERGE_REQUEST_DIFF_BASE_SHA`.
- `merged_result`: HEAD merges the source branch onto the target branch's tip, and the base is
  that tip, `CI_MERGE_REQUEST_TARGET_BRANCH_SHA`.
- `merge_train`: HEAD merges the change onto the merge requests ahead of it in the train, and
  the base is the commit it merges onto. GitLab's page of predefined variables does not say what
  `CI_MERGE_REQUEST_TARGET_BRANCH_SHA` holds in a train; GitLab sets it to the pipeline's
  target sha, the train ref's first parent, so the range holds this merge request's changes and
  not those of the cars ahead.

`CI_MERGE_REQUEST_PIPELINE_BASE_SHA`, which GitLab documents as the commit "a diff from this
commit to `CI_COMMIT_SHA` contains only the changes of the merge request" in every kind, comes
first when it is set. It is an experiment behind a feature flag that is off by default. In a
merged results pipeline or a merge train where none of these is set, errata takes no base rather
than the merge base, and says why.

`pull_request_target` names none because its run checks out the default branch's tip, not the
pull request: the range from the pull request's base to that HEAD holds none of the change. For
`pull_request`, HEAD is the merge ref, and `pull_request.base.sha` is the base when it is that
merge's first parent. GitHub's docs do not say that the payload and the merge ref always agree, for
example on a review event after the base branch moved on.

errata reads at most 25 MiB of the GitHub payload, more than the 25 MB GitHub caps one at. A sha
from GitLab or GitHub must be a full sha, and must resolve to itself: in a SHA-256 repository git
would read a 40 hex sha as a prefix, and errata refuses the longer commit. `CHANGE_TARGET` must be
a name `git check-ref-format --branch` takes, which keeps a revision expression such as
`main^{tree}` from reaching git. `errata check` prints the base and its source on stderr:

```text
errata: diff base 1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b from CHANGE_TARGET (refs/remotes/origin/main)
```

Shallow clones are the CI default, and a shallow clone often lacks the base. errata never takes
another commit in its place: it names the fetch that brings it, such as `git fetch origin <sha>`,
or `git fetch origin +refs/heads/main:refs/remotes/origin/main` for a branch. A branch that holds
a character a shell reads as syntax, such as `;` or `$`, is single quoted in that line, so it is
safe to paste. A `--base` that names no commit the checkout has exits 2 and runs nothing. A
detected one it does not have, or a source errata cannot read, such as a payload that is not JSON,
leaves the run without a base: errata prints `errata: no diff base:` and the reason on stderr, and
runs the checks, since none reads the base yet. A deeper clone avoids the fetch: `fetch-depth: 0`
on `actions/checkout`, or `GIT_DEPTH: 0` in GitLab.

## Listing the checks

`errata list` prints the checks a config holds, as `errata check` loads them, and runs none.
With `--scope` or `--only` it prints the checks `errata check` would run with the same flags
([Running part of a config](#running-part-of-a-config)), and counts and names the rest. It
reads the config with the loader `check` uses, so a config that `check` refuses, `list` refuses
with the same message and exit code 2. It reads none of the files the checks name. A program
that needs to know what errata will run reads `errata list --format json` instead of parsing
`errata.yaml` itself, and compares values rather than spellings.

Every value is the one the loader resolved, with these defaults written out:

- `run` of a program check: the [default run](#defaults) when the check sets none, and the
  placeholders replaced by the check's id in either;
- `run` of a generated check's generator: the placeholders replaced by the check's id;
- `timeout` of a program check and a generated check: `30s` when the check sets none;
- `in_place` of a program check and a generated check: false when the check sets none;
- `max_bytes` of every extractor and of a generated check: 33554432 (32 MiB) when it sets none;
- `dialect` of an `ini` extractor: the one the file's name chooses when the extractor names none
  (see [`ini`](#ini));
- `language` of a `comment` extractor: the one the file's name chooses when the extractor names
  none (see [`comment`](#comment));
- `compare` of an `agree` rule: `text` when the rule sets none;
- `normalize`, `allow_empty` and `skip_not_literal` of a rule: an empty list when the rule sets
  none.

For this `errata.yaml`:

```yaml
checks:
  - id: lint-passes
    reason: The linter guards the style.
    scope: repo
    run: [make, lint]
  - id: version-agrees
    reason: Every manifest names one version.
    scope: repo
    extract:
      app: {json: {file: package.json, path: version}}
      deps: {ini: {file: tox.ini, section: testenv, key: deps}}
    agree: [app, deps]
    normalize: [trim]
    skip_not_literal: [deps]
    witness: [version-differs]
  - id: replicas-fit
    reason: The cluster has a node for every replica.
    scope: repo
    extract:
      replicas: {yaml: {file: deploy.yaml, path: spec.replicas, max_bytes: 65536}}
      nodes: {regex: {file: README.md, pattern: '(\d+) nodes'}}
    assert: int(replicas[0]) <= int(nodes[0])
  - id: api-docs-current
    reason: docs/api.md is generated from the schema.
    scope: repo
    generated:
      file: docs/api.md
      run: [python3, scripts/api-docs.py]
required:
  - lint-passes
  - version-agrees
  - replicas-fit
  - api-docs-current
```

`errata list --format json` prints one object:

```json
{
  "version": 2,
  "checks": [
    {
      "id": "lint-passes",
      "reason": "The linter guards the style.",
      "scope": "repo",
      "at": {"file": "errata.yaml", "line": 2, "outside": false},
      "type": "program",
      "run": ["make", "lint"],
      "timeout": "30s",
      "in_place": false,
      "witness": []
    },
    {
      "id": "version-agrees",
      "reason": "Every manifest names one version.",
      "scope": "repo",
      "at": {"file": "errata.yaml", "line": 6, "outside": false},
      "type": "rule",
      "extract": {
        "app": {"json": {"file": "package.json", "max_bytes": 33554432, "path": "version"}},
        "deps": {"ini": {"file": "tox.ini", "max_bytes": 33554432, "dialect": "tox", "section": "testenv",
                         "key": "deps"}}
      },
      "relation": {"agree": ["app", "deps"], "compare": "text"},
      "normalize": ["trim"],
      "allow_empty": [],
      "skip_not_literal": ["deps"],
      "witness": ["version-differs"]
    },
    {
      "id": "replicas-fit",
      "reason": "The cluster has a node for every replica.",
      "scope": "repo",
      "at": {"file": "errata.yaml", "line": 16, "outside": false},
      "type": "rule",
      "extract": {
        "nodes": {"regex": {"file": "README.md", "max_bytes": 33554432, "pattern": "(\\d+) nodes"}},
        "replicas": {"yaml": {"file": "deploy.yaml", "max_bytes": 65536, "path": "spec.replicas"}}
      },
      "relation": {"assert": "int(replicas[0]) <= int(nodes[0])"},
      "normalize": [],
      "allow_empty": [],
      "skip_not_literal": [],
      "witness": []
    },
    {
      "id": "api-docs-current",
      "reason": "docs/api.md is generated from the schema.",
      "scope": "repo",
      "at": {"file": "errata.yaml", "line": 23, "outside": false},
      "type": "generated",
      "generated": {"file": "docs/api.md", "run": ["python3", "scripts/api-docs.py"], "max_bytes": 33554432},
      "timeout": "30s",
      "in_place": false,
      "witness": []
    }
  ],
  "required": ["lint-passes", "version-agrees", "replicas-fit", "api-docs-current"],
  "not_selected": []
}
```

| Key | Meaning |
|---|---|
| `version` | the version of this shape, now `2` |
| `checks` | every check, in the order the config holds them; under `--scope` or `--only`, the checks they choose |
| `id`, `reason`, `scope` | as the config writes them; a reason in a block keeps its last line break |
| `provider` | live or applied check: a list of the plugins it names, in the config's order, so `["kubernetes"]` for a check that writes `provider: kubernetes` and two names for a live rule of two (see [Two providers in one rule](#two-providers-in-one-rule)); left out for a repo check, which names none |
| `at` | where the check is written |
| `at.file` | the config's path relative to the root, or as given for a config outside the root |
| `at.line` | the line the check starts on, counted from 1 |
| `at.outside` | true for a config outside the root |
| `type` | `program`, `rule` or `generated` |
| `run` | program check: the command, as a list of arguments, placeholders replaced |
| `timeout` | program check and generated check: a Go duration as Go prints it, so `2m` reads `2m0s` |
| `in_place` | program check and generated check: true when the check runs in the repository rather than in a copy of it (see [`in_place`](#in_place)) |
| `generated` | generated check: the committed file and the generator errata will run |
| `generated.file` | the committed file, as the config writes it |
| `generated.run` | the generator, as a list of arguments, placeholders replaced |
| `generated.max_bytes` | the bound on the file and on the generator's output |
| `extract` | rule: each extractor under its name, as `errata.yaml` spells the entry, with the defaults above written out; a key at its zero value (false, 0, empty) that the defaults above do not name is left out |
| `relation` | rule: what its values must satisfy, with exactly one of `agree` and `assert` |
| `relation.agree` | the names, in the order `agree` lists them |
| `relation.compare` | beside `agree`: how its values are compared, `text` (the string form of each value after `normalize`) or `semver` (as versions and ranges) |
| `relation.syntax` | beside `compare: semver`: the syntax its values are read in, as `syntax` names it, or `any` for a rule that sets none (see [`compare`](#compare)) |
| `relation.assert` | the expression as written |
| `normalize`, `allow_empty`, `skip_not_literal` | rule: as the config lists them |
| `witness` | every check: the fixtures it names, in order; an empty list when it names none (see [`witness`](#witness)) |
| `required` | the ids `required` lists, in its order; an empty list when the config has no `required` (see [`required`](#required)); under `--scope` or `--only`, only the ids of the checks they choose |
| `not_selected` | the ids of the checks `--scope` or `--only` leave out, in the order the config holds them; an empty list without either flag (see [Running part of a config](#running-part-of-a-config)) |

Values print as the config writes them, but for the defaults above. A file path, an ini section
and a key are not cleaned or folded, so `./f` and `f`, or git's `Remote.Origin` and
`remote.origin`, print differently although `check` reads them as one place: compare them by the
rules of their kind (see [`ini`](#ini) for each dialect's).

`version` changes when a key is removed or renamed or a value changes its meaning or its JSON
type. Version 2 writes `provider` as a list, which version 1 wrote as a string; a program that read
version 1 reads the plugin's name as the list's first item now, and a live rule may list two. A new
key does not change it, and neither does a new value of `type` or `compare`, or a new kind of
extractor under `extract`. errata plans more of each, such as a way to compare images, and more
extractors. A program that meets a value or a kind it does not know should read
that check as one that changed. Both formats write control characters as
[`errata list`](cli.md#errata-list) says.

The text format prints the same checks for a person to read, each with its scope, its type and the
labels of the text output, then a count. A name, an argument and a string of an extractor print as
written when they hold only letters A to Z, digits and `_./@%+=:$*?^()\[]|-`; between backquotes,
still as written, when they hold anything else that prints, such as a space, a comma or `é`; and
quoted with Go's escapes when they are empty or hold a backquote or a character that does not
print, such as a tab, a control character, a direction control or a line separator, so none reads
as two. Its layout may change from one release to the next; a program reads the JSON.

## Output formats

`errata check` writes its report in one of three formats, chosen with `--format` for stdout and
with `--output` for a file ([`errata check`](cli.md#errata-check)). `errata list` writes text or
JSON ([Listing the checks](#listing-the-checks)). Every format escapes the control characters a
file or a program's output holds, as [`errata check`](cli.md#errata-check) says.

### The text report

`--format text`, the default, is for a person to read. The README's
[Quick Start](../README.md#quick-start) shows one erratum in it.

| Part | What it holds |
|---|---|
| a block for each erratum, each unknown and each pending rule | `FALSE`, `UNKNOWN` or `PENDING`, the check's id (`id [witness name]` for a witness) and its scope, then `why:` with the reason and `said:` with the message, which is a program's output or a rule's account of its values; a pending rule's starts with the reconciler's state |
| the coverage line, on every run | the errata and unknowns counted, and the pending rules when one is (`0 errata, 0 unknown, 1 pending.`), then `Coverage: ran N, skipped M.`, which under `--scope` or `--only` reads `Coverage: ran N, skipped M, not selected K by --scope repo.`; then `N witnesses held.` when a check names witnesses, `A skip fails this run.` under `--fail-on-skip` with a check skipped, and `A pending rule fails this run.` under `--fail-on-pending` with a rule pending |
| under the coverage line | `skipped id (scope): gap` for each skipped check, `not selected (scope): id, id` for each scope of the checks `--scope` or `--only` left out, `left out of id (scope), not literal:` for each value `skip_not_literal` left out, whatever the verdict, and `note on id (scope):` for a rule that held with a note, such as an agree over ranges alone |

A check whose claim holds prints nothing above the coverage line. The layout may change from one
release to the next; a program reads JUnit, SARIF or the JSON of `errata list`.

### JUnit XML

`--format junit` writes one `<testsuite name="errata">` with a `<testcase>` for each check and
each witness, which GitLab, GitHub Actions and Jenkins render per check without a plugin.

| errata | JUnit |
|---|---|
| a check | a `<testcase>` whose `name` is the id, or `id [witness name]` for a witness, whose `classname` is `errata.` and the scope, such as `errata.repo`, and whose `time` is the time the check took, in seconds |
| an erratum | a `<failure>` whose `message` is the message, with the reason as its text |
| an unknown | an `<error>`, as a failure is written |
| a skipped check | a `<skipped>` whose `message` is the gap; under `--fail-on-skip` an `<error>` whose `message` is `skipped: ` and the gap, with the reason as its text |
| a pending rule | a `<skipped>` whose `message` is `pending: ` and the message, with the reason as its text; under `--fail-on-pending` an `<error>` with that `message` |
| a value `skip_not_literal` left out | a line in the testcase's `<system-out>`, whatever the verdict |
| a check whose claim holds | a `<testcase>` with no `<failure>`, `<error>` or `<skipped>` |

The suite's `tests`, `failures`, `errors` and `skipped` count the testcases of each kind. A check
that `--scope` or `--only` left out has no testcase; the suite's `<properties>` names the flags as
`errata.selection` and the checks left out as `errata.not_selected`. GitLab's test report does not
show properties, so in GitLab a selection shows in the job's log, which holds the text coverage line
when the job writes JUnit with `--output junit=FILE`, as the [handbook's job](handbook.md#ci) does.

### SARIF

`--format sarif` writes [SARIF 2.1.0](https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/sarif-v2.1.0-errata01-os-complete.html),
the format GitHub code scanning reads. The [handbook](handbook.md#sarif-for-github-code-scanning)
shows the workflow that uploads it.

What goes where in the file:

| errata | SARIF |
|---|---|
| a check | a rule in `tool.driver.rules`, with the check's id, and its reason as the full description and the help text |
| an erratum | a result, at the location of the first value that disagrees, with links `[value 1](1)`, `[value 2](2)` and so on to every other value, then to each value `skip_not_literal` left out |
| an unknown | an `error` notification in `invocations[0].toolExecutionNotifications`, with the message and the reason, and each value `skip_not_literal` left out as a location; `executionSuccessful` is then false |
| a skipped check | a `note` notification with its gap, so the coverage is in the file; under `--fail-on-skip` an `error` notification, and `executionSuccessful` is then false |
| a pending rule | a result at level `note`, placed as an erratum's is, whose `properties` hold `"verdict": "pending"`; under `--fail-on-pending` the result is at level `error` |
| a check whose claim holds | its rule, and no result |
| a check whose claim holds with values left out | its rule, no result, and a `note` notification that counts the values `skip_not_literal` left out and lists each as a location |
| checks `--scope` or `--only` left out | a `note` notification with no rule that names the flags, counts the checks and names them by scope; they have no rule in the file |
| errata itself | `tool.driver`, with errata's version as `version` |

Code scanning does not display notifications. An unknown or a skip shows on GitHub only as the
failed job; the file holds them, and `errata check` in the text format prints them. A clean code
scanning tab is therefore not a clean run: read the job's result.

The result points at the value the rule blames and links every other value as a related location.
An agree rule compared as text groups the values by their normalised text and takes the largest
group as the majority, and blames the first value outside it. Values come in the order `agree:`
names their extractors, so on a tie the first name in `agree:` counts as right. With two values
that differ, the alert is on the second one. List the source of truth first. With
`compare: semver` there are no groups of text: of the two values the message names, the rule
blames the later, the one that does not agree with a value before it, so over `20`, `20.11.1` and
`18` the alert is on `18`. The semver blame goes by position alone, however many places hold each
value: with `18` in one file and `20.1.0` in two after it, semver blames `20.1.0`, where the text
rule would blame `18`, the minority. Ranges alone that no release satisfies blame the first range
at which the ranges before it stop overlapping, in the same order: over `>=20`, `<22` and `>=23`
the alert is on `>=23`. An assert whose value is an `all` over an extractor blames the first value
its message shows: the first value the all was false for, or over `by_file(x)` the first value, in
the order of the extractors and their values, in a file the all was false for. The alert is then on
an offending line. Any other assert rule has no
majority, so it blames the first value it extracted. A program check reports no values, so its result points at the line where the
check starts in the config file, and so does a rule whose extractors found nothing; the message is
what the program printed. A rule that blames an `exists` value of `false` points at its check
too, since no file is at the value's path, and its message names that path.

Every path is relative to the repository root, with `uriBaseId` `%SRCROOT%`, so code scanning
places it in the checkout. A value whose path is absolute, names a host or climbs out with `..` gets
no place in a file; its message names the path. So does a check in a config outside the root, given
with `-c`: its result names the config as given and points at no file. A backslash in a file name is part of the name, and
the URI encodes it as `%5C`. upload-sarif decodes the URI to open the file, and on Windows a
backslash separates, so a name is placed only when it stays inside under that reading too: no `..`
between backslashes, no drive such as `C:` and no `\\host` prefix. A name that starts with one
letter and a colon, such as `a:b.yaml`, reads as a drive there and gets no place either. errata
writes no `partialFingerprints`; `upload-sarif` computes them from the files when it uploads.

Text from the repository and from a program's output reads as itself, with two changes. Each
brace is written twice, as SARIF requires, since one brace starts a placeholder. Between a `]` and a
`(` errata puts U+2060, a character of no width, so that no text from the repository forms a link
in a SARIF viewer; the links in a result are errata's own `[value N](N)`.

GitHub rejects a whole upload over 10 MB gzipped, with more than 25,000 results in a run, or with
more than 1,000 locations in a result, and it shows only the top 5,000 results by severity and 100
locations of each. To stay inside the limits, a message quotes at most 200 characters of a value
and 4,096 of a program's output, saying so where it cuts. A result links at most 999 other values.
The compared values come first, since they show the disagreement, but 100 of the slots stay for
values `skip_not_literal` left out, so neither kind pushes the other out; a kind that needs fewer
slots leaves them to the other. The message counts the values it could not link, how many
compared and how many left out. The count of values left out stays whole at the end of a message
cut at 4,096 characters. A run keeps at most 25,000 results.

The size that counts is what upload-sarif sends: it adds a fingerprint to each result and gzips the
file as compact JSON. errata measures that, with 40 bytes for each fingerprint, against 9,800,000
bytes, 2% under 10 MB read as 10,000,000 bytes. Past it, errata leaves out results from the end;
if the file does not fit with none, it cuts each rule's help to 1,024 characters and each
notification's message and reason to 200, then leaves out notifications. A warning notification
counts what was left out or cut; read the file or the job to see it.
