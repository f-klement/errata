# Architecture

How the code is split, and why. The vocabulary is [GLOSSARY.md](../GLOSSARY.md). The first two
sections cover a whole run; each section after them takes one part of it in more detail.

## Contents

1. [A run, from the config file to a verdict](#a-run-from-the-config-file-to-a-verdict)
2. [The components](#the-components)
3. [Package dependencies](#package-dependencies)
4. [The seams](#the-seams)
5. [The extractor registry and core](#the-extractor-registry-and-core)
6. [The rule layer and CEL](#the-rule-layer-and-cel)
7. [The check protocol](#the-check-protocol)
8. [Bounds, and failing closed](#bounds-and-failing-closed)
9. [Decisions taken in the code](#decisions-taken-in-the-code)
10. [Testing and CI](#testing-and-ci)

## A run, from the config file to a verdict

`errata check` loads `errata.yaml`, runs each check the providers can reach, and prints one
report. The diagram follows one run. A box names the function that does the step.

```mermaid
flowchart TD
    main["cmd/errata: main, signal handling"] --> cli["cli: parse flags, pick a reporter"]
    cli --> load["config.Load: strict decode of errata.yaml"]
    cli -.->|"bad flags"| usage
    load --> build["config builds each check by its kind"]
    build -->|"a rule"| ext["extract.Build: one check.Extractor per extract: entry"]
    build -->|"a rule with assert"| compile["rule.Compile: type check the CEL"]
    ext --> checks["the checks, each a check.Check"]
    compile --> checks
    build -->|"a program or a generated check"| checks
    load -.->|"a load error"| usage["exit 2"]
    checks --> exec["engine.Execute: rules at once on a pool, the report in config order"]
    exec --> reach{"provider.Reach: the plugin the check names reaches its scope?"}
    reach -->|"no"| skip["skipped, with its gap"]
    reach -.->|"errata cannot run it"| unknown["unknown, naming the fault"]
    reach -->|"yes"| copies{"engine.inCopies: two or more programs or generators to run, and two workers?"}
    copies -->|"yes, for each program and generator"| copy["treecopy.Tree.Make: a copy of the tree of its own, on the pool"]
    copies -->|"no, or a rule"| dispatch["engine.Dispatch by the check's kind"]
    copy --> dispatch
    dispatch -->|"program"| prun["protocol.Run"]
    dispatch -->|"generated"| pgen["protocol.RunGenerated"]
    dispatch -->|"rule"| rrun["rule.Run"]
    prun --> proc["program.Run: argv, timeout, output bound, process group"]
    pgen --> proc
    rrun --> read["each extractor reads its files through core, shared within the run up to 64 MiB"]
    proc --> result["check.Result: true, false, unknown or pending"]
    read --> result
    result --> witness["each witness the check names runs it again on its fixture"]
    witness --> rep["check.Report"]
    result --> rep
    skip --> rep
    rep --> write["report.Formats: text, junit or sarif, and each --output file"]
    write -.->|"a file errata cannot write"| usage
    rep --> code{"Report.Failed?"}
    code -->|"no"| ok["exit 0"]
    code -->|"yes"| errata["exit 1"]
```

The exit code is the contract CI reads: 0 when every check that ran found its claim true, 1 on an
erratum, an unknown, a skip under `--fail-on-skip`, or a pending rule under `--fail-on-pending`,
and 2 for bad flags, a config that does not load, or an `--output` file errata cannot write.
`errata list` takes the same load and prints each check as loaded, defaults filled in, through
`report.ListFormats`; it runs nothing. A write that fails gives exit 2 even when a check failed,
since a report errata was asked for is missing.

Each check names its scope, and a live or applied check names its provider, the plugin that reaches
the running system. A check whose provider is not installed or does not provide the operation its
scope needs is skipped with its gap, what the run lacks to reach that scope;
[GLOSSARY.md](../GLOSSARY.md) defines provider, gap and coverage. The text report prints the
coverage line, which counts the checks that ran and those skipped, and lists each skipped check with
its gap under it.

A witness (ADR [0015](adr/0015-a-check-names-witnesses-on-which-it-must-report-false.md)) is a
fixture under `.errata/witness/` on which its check must report false. The engine runs the check
again with the fixture as its root (`engine.witness`, `core.OnFixture`): false holds the witness,
true is an erratum, and unknown stays unknown. It plans a check's witnesses whether the check ran or
was skipped: on a witness a `live` entry reads the reply the fixture records for it below
`_live/<provider>/<entry>/` (`check.ReplyDir`), found by the name `rule` puts in its context
(`check.WithEntry`), and never asks its provider (ADR
[0037](adr/0037-a-witness-of-a-live-rule-reads-the-replies-its-fixture-records.md)).
`errata plugin record` runs a live rule with a `check.Recorder` in its context, which each `live`
entry hands its reply, and writes them into a fixture.

## The components

**cli** (`internal/cli`) holds the flags, the wiring and the exit code contract. It loads the
config, hands the checks to the engine, and writes the report in each format asked for. It takes
the diff base from `--base` or the CI system's variables (`base.go`, one table of sources) and
resolves it with `git rev-parse` through `program`. It does not know how a check runs or how
output looks.

**config** (`internal/config`) owns the `errata.yaml` format. It decodes strictly, so an unknown
or misspelt key is a load error, and it builds each check: a program check, a generated check, or
a rule. For a rule it builds every extractor through `extract.Build` and compiles the assert
through `rule.Compile`, so a type error in CEL is a load error too.

**engine** (`internal/engine`) decides which checks run, in what order, and which are skipped. It
runs each check through a function, `engine.Runner`. Production passes `engine.Dispatch`, which
sends each check by its kind to `protocol.Run`, `protocol.RunGenerated` or `rule.Run` (The
seams, 1).
Rules and their witnesses run at once on a pool of `GOMAXPROCS` workers, fewer under a smaller CPU
quota. A program or generated check runs on the pool too, in a copy of the tree that `treecopy`
makes, when two or more can run at once; otherwise, or under `in_place`, it runs alone in the
repository. The report keeps the order of the config (Decisions taken in the code).

**rule** (`internal/rule`) evaluates a rule. It runs the rule's extractors, holds what they
return to the bounds, and either compares their values (`agree:`) or evaluates the compiled CEL
expression over them (`assert:`). It fails closed: a rule that could not compare anything is
unknown, never true.

**extract and its readers** (`internal/extract` and the packages below it). `extract` is the
facade: the list of extractor kinds, and the `Spec` an `extract:` entry decodes into. Each kind is
a reader in a package of its own, and every reader reads its file through `core`, which holds what
they share: the source inside the repository, the walk, the bounds, the tree and the path
grammar, and git's index.

**protocol and program** (`internal/protocol`, `internal/program`). `protocol` is the check
protocol: run a program and map its exit code to a verdict, or run a generator and compare what it
prints with the committed file. `program` starts every program errata runs, under one timeout,
one output bound and one process group, and builds the one way errata runs git. Its wait is
`internal/program/pipewait`'s: it gives the program pipes of its own and, once the program has
exited, asks the kernel whether a process still holds an output before it stops reading it, so
how late errata reads the output's end decides nothing.

**plugin** (`internal/plugin`) is the plugin host. It reads `errata.lock`, finds each pinned
plugin's build in the repository's `.errata/plugins` or the user's cache, refuses one whose
sha256 is not the lock's, and speaks the [plugin protocol](plugin-protocol.md) to it, one process
a request through `program.Run`. To `config` a plugin is one more extractor kind, which it learns
when the plugin describes itself; `internal/plugin/wire` holds the protocol's messages, their
strict decoding, the check of a describe reply and the checks of a label and a search's paths,
which a plugin built from this repository imports too; of errata `wire` imports only
`internal/check/acted`, the one set of runes errata refuses where a terminal would act on them,
which `check` holds too. An extractor plugin answers through `internal/plugin/serve`, the server
half of the protocol, which imports only `wire`: it reads the request, chooses the version,
refuses a request in another, builds each entry, refusing alone one whose label or searches errata
would refuse with errata's own checks, and keeps the count of values across the files, and the plugin's
own package holds only its fields, its spec, an entry's description and its read. A plugin moves
to a new version by one change to `serve` and the version added to the plugin's own list. A
plugin that looks up a file another file names, or that its tool finds by walking upward, does it
in `internal/plugin/sent`, the index of the files errata sent: each by its clean name, one rule for
a path relative to a file, refused when it leaves the repository, and a path the request lacks
named not sent, which makes the value unknown or not literal
([ADR 0030](adr/0030-a-plugin-names-the-files-its-tool-searches-and-errata-sends-them.md)). It
imports only `wire`.
The host speaks protocol 2 too, whose render, read and predict requests make a plugin a provider:
`plugin.Set.Providers` gives `config` a `provider.Provider` for each plugin a check names
([ADR 0023](adr/0023-a-provider-is-a-plugin-that-speaks-protocol-2.md)).
An entry of a plugin of protocol 5 that reads rendered objects may name a render
(`provider.RenderSource`): the host checks and reads its files with the `rendered` kind's own code,
`rendered.CheckSource`, which `config` hands the set (`plugin.Set.RenderThrough`), since `rendered`
imports every reader and a reader's tests import `plugin`. It renders them through the set's
provider and sends the plugin the objects as files
([ADR 0036](adr/0036-a-plugin-reads-a-providers-render-as-files-under-the-paths-the-objects-came-from.md)).
The last `embedded` step of a `yaml`, `json`, `jsonc`, `json5` or `toml` entry may name a plugin's
kind as its format: `config` decodes the step as an entry of the plugin's kind and sends it in the
build request, `plugin.StringReader` turns the built entry into a `core.StringReader`, and
`config` sets it on the step (`extract.Spec.WithStep`), since a reader imports no plugin. `core`
sends the strings the step reads as files of one extract request, each under a path made of the
outer file and the string's key, and places every value at the line where its string starts
([ADR 0040](adr/0040-a-plugin-reads-an-embedded-string-as-a-file-under-the-outer-file-and-its-key.md)).
In protocol 3 an entry's description may name the paths its tool searches; the host turns them
into paths at load and reads those that exist beside the entry's own files, with the same
`core.Reader`, whose `Matching` lists a directory whole for a search's patterns
([ADR 0030](adr/0030-a-plugin-names-the-files-its-tool-searches-and-errata-sends-them.md)).
In protocol 4 a read reply names the reconciler of each object it returns, and the host refuses
that member in a reply of an earlier version
([ADR 0034](adr/0034-the-read-reply-names-each-objects-reconciler-and-one-table-judges-the-drift.md)).
Protocol 4 also has the spec request: at load, `plugin.Set.CheckSpecs` sends each provider of
protocol 4 the live entries that read its own object, each with its reader, and keeps the
plugin's refusal or the root paths it declares for each; `Set.RootPaths` gives the declared paths
by plugin, and a read of protocol 4 runs only for an object a spec reply took.

**install** (`internal/plugin/install`) is `errata plugin install`
([ADR 0021](adr/0021-errata-runs-a-plugin-only-at-the-checksum-its-release-published.md)). It
fetches a plugin's build from a release, a mirror of the releases or a URL, or copies a file;
checks it against the release's checksums file, the lock's pin or the sum the user gave; has
`plugin.Describe` run it once under a run's rules; keeps it in the cache, and with `--vendor` in
`.errata/plugins`, by rename under its sha256; and writes `errata.lock` last through
`plugin.WriteLock`. It is the one package of errata that imports a package that opens a
connection, `net/http`, and the depguard rule `only-install-fetches` in `.golangci.yml` holds every
other package off `net`, `net/http`, `crypto/tls`, `net/rpc`, `net/smtp`, `log/syslog` and
`golang.org/x/net` but for `golang.org/x/net/html`; the rule `only-cli-installs` holds every file
but `internal/cli/plugin.go` off `internal/plugin/install` itself. `plugin`, which a run uses,
imports none of them, so a run never fetches.

**The plugins** (`cmd/errata-ext-<name>`, `internal/ext/<name>`) are executables built and released
from this repository, which errata runs only through the host. Each is a `main` that hands stdin,
stdout and stderr to its package under `internal/ext`, which answers one request, and a
`goreleaser.yaml` beside it, from which a tag `errata-ext-<name>/vX.Y.Z` releases it under the names
`internal/plugin/install` fetches. They are `csv`, which reads a cell of a CSV or TSV file with
`encoding/csv`; `hcl`, which reads an attribute of a Terraform, Packer or Nomad file with
HashiCorp's `hcl/v2` and evaluates nothing; `bazel`, which reads an argument of a call in a
BUILD, WORKSPACE, MODULE.bazel or .bzl file with buildtools' `build` package, runs no Starlark,
marks every argument the file computes not literal, and refuses what Bazel refuses where buildtools
reads more; `cfn`, which reads a CloudFormation or SAM template and
a CodeBuild buildspec with `yaml.v3` and `encoding/json`, and a `samconfig.toml` with go-toml's
parser, and resolves only a `Ref` of a parameter and a `Fn::FindInMap`; `cron`, which reads the
schedule of each job of a crontab with a scanner of its own, ported from the parsers of Vixie cron,
cronie and busybox crond, and refuses what they read differently; `firewall`, which reads the
rules of an iptables-restore file, such as ufw's `user.rules`, and of an nftables config with its
defines and includes, with scanners of its own ported from iptables 1.8.11 and nftables 1.1.3,
refuses a ruleset for each refusal of the tools the reference lists, and marks what the host
decides not literal; `autotools`, which reads the arguments of the autoconf, automake and
pkg-config macros of a `configure.ac` with an m4 scanner of its own, and marks an argument m4 could change not literal; `dotenv`, which reads a key of a dotenv
file as the loaders of Node, Python, Ruby and Vite read it, at the releases it pins; `kubernetes`, a
provider that speaks protocol 2 and renders a Helm chart or a kustomization with Helm's and
Kustomize's libraries; `baremetal`, a provider that speaks protocol 4 and reads a host's files and
kernel state over the system's `ssh`; `truenas`, a provider that speaks protocol 4 and calls one
read method of a TrueNAS host's middleware over its JSON-RPC API; `python-tool` (its package is named `pythontool`, since a Go package name
holds no hyphen), which finds the file a Python tool would read among pyproject.toml, setup.cfg,
tox.ini and the tool's own, with go-toml's parser and readers of its own for INI and JSON with
comments, and reads a setting from it; `tool-config` (package `toolconfig`), which finds the files
golangci-lint, rustfmt, Clippy, Cargo, RuboCop, PHPStan or PHPUnit would read for a directory,
layers them as the tool does, and reads a setting, with yaml.v3, go-toml's parser, `encoding/xml`
and a NEON reader of its own; `proto`, which reads what a `.proto` file declares, parsed
with `emicklei/proto`, every value read from errata's own tokens of the file and no import resolved;
`jsonl`, which reads a path in each line's document of a JSON Lines or NDJSON file; `edn`, which
reads a path in an EDN file such as deps.edn with a reader of its own, held to clojure.edn's and
babashka's answers for generated files; `istio`, which
reads Istio's VirtualServices, DestinationRules, Gateways and ServiceEntries and the Services beside
them as the k8s kind reads a manifest, and lists what each route names next to what answers it,
by Istio's rules for short hosts, wildcards and `exportTo`; `cluster-config`, which reads the
config files of kind, k3d, minikube, k3s (with its `config.yaml.d` drop ins and `registries.yaml`),
kubeadm and Talos as each tool loads them, never running one, and gives the common facts each
states, such as the pod CIDR or the node labels; `maven`, which
works out a POM's effective value across its parents and BOMs, with the XML parse the xml reader
uses, `core/xmlparse`, and never runs Maven ([ADR
0029](adr/0029-the-maven-plugin-reads-the-effective-pom-without-maven.md)); `gemspec`, which lexes a
Ruby gemspec with its own lexer, since a plugin may import no Ruby lexer of errata's, and reads the
literals the block of `Gem::Specification.new` assigns as RubyGems would store them; `msbuild`,
which reads a .NET project and the files it imports with `encoding/xml`, evaluates its properties
and package references in MSBuild's order from literal values alone, and runs no MSBuild;
`editorconfig`, which reads the setting the `.editorconfig` files from a path's directory up give
it, with a glob matcher of its own checked against EditorConfig's three reference cores, and refuses
what they read differently; `codeowners`, which reads the owners GitHub or GitLab assigns a path from
the CODEOWNERS each forge finds first, GitLab's rules, sections and patterns as its parser and Ruby's
`File.fnmatch` read them, ported, and GitHub's as its documentation states them, a line it leaves
open refused where it could decide the owners; `make`, which reads a Makefile and the files it
includes as GNU make 4.4's `read.c` reads them, or as BSD make does, with an expander of its own held
to GNU make's and bmake's answers for generated Makefiles in two environments, and gives a value as literal
only when make holds it in every environment, with no variable on its command line and no `-e`,
which are out of its scope, and no shell or `eval` can change it; `encrypted`, which reads what a SOPS file or a Bitnami SealedSecret
states of its secrets, and which Secret keys a workload reads, without decrypting a value;
`openapi`, which reads an OpenAPI or Swagger document with `yaml.v3` and `encoding/json` past each
local `$ref`, with a JSON Pointer and a relative path resolution of its own checked against RFC
6901's examples and Go's `net/url`, and refuses a `$ref` OpenAPI's tools read apart;
`grafana`, which reads Grafana's provisioning files with `yaml.v3`, the same files in a Helm
values file, and dashboards with `encoding/json`, keeps each string as Grafana's expansion of
`$NAME`, `${NAME}`, `$__env{}` and `$$` leaves it or marks it not literal, checked against an
instance of Grafana, and resolves a panel's datasource through a dashboard variable the file decides;
`aspnetcore`, which reads appsettings.json and the environment's file with a JSON reader of
System.Text.Json's rules, lays them with a launch profile's variables in ASP.NET Core's order, and
splits a connection string as `DbConnectionStringBuilder` does, each checked against ASP.NET Core
10.0.15 and dotnet run;
`prometheus` and `alertmanager`, which read Prometheus's and Alertmanager's configurations, rule
files and `PrometheusRule` objects with `yaml.v3`, apply what a job takes from `global` and a route
from the route above it, and find the routes a label set reaches as Alertmanager's dispatcher does;
`taskrunner`, which reads the variables of a justfile, a Taskfile and a build.ninja as just,
go-task and ninja resolve them, with ports of just's and ninja's lexers and parsers and the yaml
kind's parser for a Taskfile; `python-deps` (package `pythondeps`), which reads one package's
range or resolved version in a Pipfile, a Pipfile.lock, a conda environment file, a pixi.toml, a
pixi.lock, a pdm.lock and a setup.cfg as Pipenv, conda, pixi, PDM and setuptools read them, a conda
match spec as a PEP 440 range only in the forms that mean the same; `helmfile`, which reads a
Helmfile state's releases, repositories and environments as Helmfile 1.9 merges its parts,
documents, bases and release templates, holds each document to Helmfile's own types, generated from
its source, and reads a `.gotmpl` state for its literal YAML through `text/template/parse`, the
parser Helmfile renders with. What Helmfile refuses in one state file alone, the dependency kind's
helmfile rows refuse too, through `core/helmfilestate`; `js-deps`, which reads one package's
ranges and versions in the files of pnpm's catalogs, Bun and Deno, a `package.json` range `catalog:`
as the catalog gives it; and `rust-framework`, which reads the setting Rocket, Tauri or Trunk
would use from the file it takes, merged as figment, a JSON merge patch or Trunk's own moves at load
merge it. The `prometheus` and `alertmanager` kinds live in
`internal/ext/prometheus`, which shares one reader between them;
`internal/ext/alertmanager` holds only the second plugin's release and main, since a plugin's
release sets the version of a package of the plugin's name, and it imports
`internal/ext/prometheus`, which plugin-is-offline allows for that reason. `ansible` reads a static
INI or YAML inventory with its `group_vars` and `host_vars` in ansible-core 2.21's default variable
precedence, a group's hosts, and a requirements file as ansible-galaxy reads it, and refuses what
Ansible decides when it runs. `cmake` and `meson`
read the literal arguments of `project()`, `option()`, `find_package()`, `dependency()` and their
like in a `CMakeLists.txt` or a `meson.build`, each with a lexer of its own, and run neither tool; a
value the tool could compute otherwise is not literal, as measured against CMake 3.31.6 and 4.5.1
and Meson 1.7.0 and 1.12.1. `qmake` walks a Qt project file and the `.pri` files it includes
with a lexer of its own and runs no qmake. `webserver` reads nginx, Caddyfile and HAProxy
configurations into one tree of directives with a lexer of each server's own, follows nginx's
includes and Caddy's imports
through the files its searches send, and applies HAProxy's defaults to the proxies that inherit
them. `po` reads a Gettext PO or POT catalog with a lexer and a grammar of its own that follow
GNU gettext 0.23.1's msgfmt, held to it over a corpus of generated catalogs, and refuses a file
msgfmt refuses or whose text errata cannot vouch for. `turtle` reads an RDF Turtle or N-Triples
file with a parser of its own, held to the W3C Turtle test suite, and returns the position a
triple pattern leaves open, or the namespaces a file binds a prefix to. `jvm` reads a Spring Boot
property under a set of profiles, and a Logback or Log4j 2 logger's level and appenders and an
appender's file, as measured against Spring Boot 4.2.1, Logback 1.6.10 and Log4j 2.25.3. `terraform` reads a root
module as Terraform and OpenTofu load it, its override files merged and its variables' values
taken through the tfvars layers in Terraform's order, from the files its searches send; it parses
the native syntax through `hcl`'s `Parse`, so the two plugins hold a file to one set of bounds,
and plugin-is-offline allows `internal/ext/hcl` for that reason. `psd1` reads PowerShell data
files, such as a module manifest, with a reader of the data subset of PowerShell's restricted
language and runs no PowerShell; what PowerShell would look up or compute is not literal, as
measured against PowerShell 7.4.6 and 7.6.11. `xcconfig` reads an Xcode build settings file and
the files it includes, from the files its searches send, with a parser of its own ported from Swift
Build's `MacroConfigFileParser`, and evaluates a setting's conditions, `$(inherited)` and references
as Swift Build's evaluation scope does, held to Swift Build's own answers over a corpus; what the
files do not show, such as a setting the project sets or an SDK's fallback names, is not literal.
`azure-pipelines` reads an Azure Pipelines YAML pipeline with `yaml.v3`, inserts the local
templates its searches send, extends from them, and finds the value a job sees through the
variables of the pipeline, its stage, the job and its matrix, the innermost first; an expression or
a variable group that decides a value makes it not literal or unknown, as Azure's documentation
says when each is evaluated. `nix` reads a Nix file's
attribute sets and top `let` bindings with a lexer and parser of its own after Nix 2.36's grammar,
and runs no Nix: anything Nix would evaluate is not literal, as measured against Nix 2.36.1.
`devloop` reads
Skaffold's and DevSpace's YAML with the profiles an entry names applied as each tool applies them, and a Tiltfile's literal arguments with the bazel plugin's Starlark parse,
and runs no tool and no Starlark. A plugin package imports
`wire` and `serve`, `sent` when it looks up a file another names, and `core/lineend` when it
numbers lines, so that it numbers them by errata's rule, and no other package of errata's, but for `cfn`, `prometheus`, `hcl`, `azure-pipelines` and `aspnetcore`, which read their key
or path with `core/pathstep`, `psd1`, which reads its path with it too, `webserver`, which takes the rule for a path's characters from it, `maven`, which imports `core/xmlparse`, itself importing only
`core/clip` and `core/lineend`, `gradle`, which reads a path with `core/pathstep`, a script with
`core/gradlescan`, a script above the project with `core/groovylex` or `core/kotlinlex`, and a
`gradle.properties` with `core/propparse`, each importing only the standard
library and errata's lexers or `core/lineend`, and `jsonl`, which reads each line with errata's own JSON reader:
the json kind's parser in `extract/json` and the path, map and record reading of `extract/core`,
with `check` for the values they return. Its depguard rule, `jsonl-is-offline`, allows those three.
`edn` reads EDN into `core`'s tree with a reader of its own and reads the path, map and record
there, with `check` for the values; its rule, `edn-is-offline`, allows those two.
`istio` reads a manifest as the k8s kind does, with `core/workload`'s parse and the yaml and json
readers' parsers, and `core`'s path reading and template marks; its rule, `istio-is-offline`, allows
those and `check`. `cluster-config` reads with the same readers, and `core/yaml11` for the files a
tool reads as YAML 1.1; its rule, `cluster-config-is-offline`, allows those and `check`. `encrypted`
reads YAML and JSON with the yaml and json kinds' parsers, a manifest's objects and pod specs with
`core/workload`, the object model the k8s kind reads with, and a path with `core`'s reading, under
its own rule, `encrypted-is-offline`.
`taskrunner` reads a Taskfile with the yaml kind's parser and `core`'s nodes, under its own rule,
`taskrunner-is-offline`, and `helmfile` reads a state the same way, under `helmfile-is-offline`.
`python-deps` reads its files with the toml, json, yaml and ini kinds' readers, `core`'s nodes and
`core/pep508`, which the dependency kind reads a requirement with too, under its own rule,
`python-deps-is-offline`. `js-deps` reads a `package.json` and a `deno.lock` with the json kind's
parser, a `pnpm-workspace.yaml` with the yaml kind's, and its keys' tags from yaml.v3's nodes, which that parser does not note, and a `bun.lock`, a `deno.json` and a
`deno.jsonc` with the jsonc kind's, all into `core`'s nodes, and a range as the dependency reader
does, with `core/npmrange`, under its own rule, `js-deps-is-offline`. `rust-framework` reads Rocket's, Tauri's and Trunk's files with the toml,
json, jsonc and yaml kinds' parsers and `core`'s nodes, and finds a YAML merge key with `yaml.v3`,
under its own rule,
`rust-framework-is-offline`. `dockerbuild` reads a bake file with the hcl plugin's parse and the json
kind's parser, a Dockerfile with the dockerfile kind's reader and BuildKit's parser, and a
`.dockerignore` with moby/patternmatcher, under its own rule, `dockerbuild-is-offline`. `jvm` reads Spring Boot's, Logback's and Log4j's files with the
properties, yaml and json kinds' readers, `core/xmlparse` and `core`'s nodes, under its own rule,
`jvm-is-offline`. `ansible` reads an inventory with the ini kind's
Ansible dialect and the yaml kind's parser, under `ansible-is-offline`. `python-framework` reads Python settings modules with `core/litparse`, the
literal reader the literal and code kinds share, `core`'s paths and `check`'s values, and a pydantic
env file with the dotenv plugin's package, under its own rule, `python-framework-is-offline`. `devloop` reads a skaffold.yaml or devspace.yaml with the yaml kind's
parser and `core`'s nodes, and a Tiltfile with `ext/bazel`'s Starlark parse, under its own rule,
`devloop-is-offline`. The depguard rule `plugin-is-offline` in `.golangci.yml` holds the other
plugins' packages, `wire`, `serve`, `sent`, `check/acted` and `core/lineend` to imports that open no file, start no program and use
no network.

depguard reads only this repository's files, so one guard holds every plugin's executable offline:
`Plugin.HoldOffline` of `internal/plugin/plugintest`, which each `cmd/errata-ext-*` calls in its
`TestNoLinkedPackageReachesBeyondTheList`. It holds what the plugin links to the rows of its
`testdata/beyond-offline.txt`, both ways, a plugin without the file having no rows. By import, on
every platform errata ships for, every package the plugin links from outside the standard library,
the modules from elsewhere included, imports only standard packages of an offline set that open no
file by name, start no program and use no network, and has no assembly or cgo file, but for what a
row names. By function, the plugin built for linux/amd64 with inlining off in errata's packages
links nothing of `os`, `syscall`, `golang.org/x/sys`, `io/fs`, `path/filepath`, `net` and the
packages below them beyond what a baseline program in `plugintest`'s `testdata` links, built by
the same toolchain, but for what a `links` row names. `core` holds the reads of files a built in
reader makes and imports `os` for them; no plugin calls them, the linker leaves them out, and a
call through `core` that reaches out fails the function check. A raw system call through
`syscall.Syscall` or `unix.Syscall` links nothing new, so forbidigo refuses that call in every
package, under any import name. A test of `plugintest` fails a `cmd/errata-ext-*` that does not
call the guard. The same package builds each plugin for its end to end tests as its release
builds it, makes repositories that vendor and pin it, and runs `errata check` in them. A plugin's
unit tests and fuzz oracles send their requests through `internal/plugin/accepttest` instead, which
reads each reply through the host's own acceptance (`plugin.AcceptBuilt`, `plugin.AcceptExtract`),
so a reply errata refuses fails them and not only the end to end test; only test files import it,
so no plugin links `internal/plugin`. A test of `internal/plugin/install` holds the modules each plugin links
to the reviewed licence rows of its `licences.txt`, from which the release writes its notices; a
plugin without the file has no rows, so it may link no module besides errata's.

`internal/ext/kubernetes` is the exception to `plugin-is-offline`
([ADR 0024](adr/0024-the-kubernetes-plugin-stays-offline-by-guards.md)). Helm and Kustomize link
packages that open files, start programs and use the network, so its own depguard rule,
`kubernetes-renders`, names every package it imports, and its rows in
`testdata/beyond-offline.txt` name each import outside the offline set of every package the plugin
links, and each package of those that reach out whose functions it links. The package stays offline by refusing what would reach out: a
kustomization location errata did not send, `lookup`, a chart dependency that is not vendored,
and a schema `$ref` outside the schema. Before a render it puts a transport that refuses every
request in place of `http.DefaultTransport`, empties `PATH` and closes the HTTP proxy. An object
whose output errata cannot vouch for crosses protocol 2 with the annotation `errata/not-literal`,
which `plugin` strips into `provider.Object.NotLiteral`.

`internal/ext/jsonnet` is the second exception
([ADR 0042](adr/0042-an-evaluator-plugin-stays-offline-by-guards.md)): go-jsonnet's own package
imports `os` for its file importer, so the package's rule, `jsonnet-evaluates`, names every import,
and the plugin's rows in `testdata/beyond-offline.txt` name what it links beyond the offline set.
Every VM reads through an importer of the files errata sent, every file is refused before it
evaluates where `std` stands as a value, names `std.thisFile` or takes `std.native` other than as a
call, and each evaluation is bounded in time, memory and stack. `internal/ext/evaltree` holds the
path grammar and selection the evaluator plugins share, under `plugin-is-offline`.

`internal/ext/cue` is the third
([ADR 0044](adr/0044-the-cue-plugin-loads-through-the-files-errata-sent.md)): cuelang.org/go's
loader imports `os` and a registry client, so the package's rule, `cue-evaluates`, names every
import, and the plugin's rows in `testdata/beyond-offline.txt` name what it links beyond the offline
set. Every load reads through an `fs.FS` of the files errata sent with a registry that refuses every
module and an empty environment; a file that holds `@extern` or `@embed` is refused before it
evaluates, and one that reads a tag is unknown unless the spec gives the tags. Each evaluation is
bounded as a Jsonnet one is.

`internal/ext/rego` is the fourth: OPA's `ast` package holds the compiler beside the parser, imports
`os` to load capabilities from a file, and links OPA's JSON schema loader, which fetches over HTTP.
Its rule, `rego-parses`, names every import, and the plugin's rows in `testdata/beyond-offline.txt`
name what it links beyond the offline set. A test of the package's source holds it to the names
of `ast` that parse a module, compile modules and read the tree, and keeps it from the compiler's
options that resolve a schema or load a module or capabilities, so it compiles offline, never
evaluates a policy, and no built in function, `time.now_ns` and `http.send` among them, is ever
called.

`internal/ext/kubernetes/cluster` is the plugin's one path to a cluster, for its read
([ADR 0025](adr/0025-the-kubernetes-plugin-reads-a-cluster-through-a-package-render-cannot-link.md))
and its predict ([ADR 0026](adr/0026-a-predict-is-sent-the-objects-an-apply-sends-and-never-renders.md)):
the kubeconfig loaded as kubectl loads it, from the variables the plugin names, a dynamic client,
and a RESTMapper from the cluster's discovery, every request held to a guard: for a read one that
lets a GET through alone, for a predict one that lets through a GET and a PATCH with `dryRun=All`
alone, since a predict is a server-side apply dry run, sent only to a kind kube-apiserver serves
itself, and never applies. Both refuse a request that upgrades the connection, holds a `watch` or
`follow` query key, or has a `proxy`, `exec`, `attach`, `portforward`, `log` or `watch` path
segment. A dry run that kube-apiserver refuses for a change to an immutable field of a built-in
kind, against a live copy the reconciler's retry meets again, is the reply's refusal
([ADR 0027](adr/0027-an-apply-the-server-refuses-is-an-erratum.md)). The render package does
not import it: the command hands its operations to
`kubernetes.Main` as an `Online`, and a test of `cmd/errata-ext-kubernetes` fails when the render
package links it or the client-go packages only it imports. Its depguard rule is
`kubernetes-reads`. `clustertest` is a fake API server on the loopback for the tests.

`internal/ext/baremetal` is another exception: its read starts the system's `ssh`, by its
absolute path, since errata passes a plugin no `PATH`. Its depguard rule, `baremetal-reads`, admits
`os/exec` for that, and its own `testdata/beyond-offline.txt` names each import outside the
offline set of what the plugin links, and each package of those that reach out whose functions it
links. It waits for `ssh` through
`internal/program/pipewait`, as errata waits for its own programs, so an `ssh` that exited 0 is
never failed for the plugin being late to read its output. `pipewait`'s own rule holds it to a
few packages of the standard library and `golang.org/x/sys/unix`, with no `net` and nothing of
errata's; `syscall` and `unix` offer sockets too, and a test of `pipewait` holds its code to the
names of the two it uses. It never runs text the config writes: it refuses a path or a sysctl key
that a shell could read as syntax and a destination ssh could read as an option, and the remote
command is one fixed script, handed the path as its quoted argument.

`internal/ext/truenas` is the third: its read dials the one host the entry names and speaks the
middleware's JSON-RPC API over a TLS websocket, through `golang.org/x/net/websocket`. Its
depguard rule, `truenas-reads`, admits `net`, `crypto/tls`, `net/http` and `net/url` for that,
and `only-install-fetches` leaves it and its fake, `truenastest`, out. Its
`testdata/beyond-offline.txt` names each import and each package that reaches out that it links,
`net/http`'s whole client among them, which the websocket's handshake links and the read never
calls. It calls only the methods of its read list, and checks the host's certificate against the
entry's pin alone.

**rendered** (`internal/rendered`) holds the extractor kinds that read the objects a provider
returns. `rendered` hands the files an entry names to the provider's `Render`; `applied` hands
them, or with a `dir` the objects a render returned, to its `Predict` (a `provider.Predictor`).
Each reads a path in the objects returned with the `k8s` reader, each value at the file its object
came from. An applied entry with `kept` reads instead the fields git cannot remove: it walks the
predicted object's `metadata.managedFields` beside the object the predict was sent, and needs no
setting of the provider's to tell git's manager from the others. It decodes the files sent with
apimachinery's YAML or JSON decoder, the Kubernetes plugin's own, so a key YAML 1.1 reads as a
boolean is the key the server holds. A predict that cannot reach its system is
`check.Unreached`, as a live read is; one whose system would refuse the apply is the provider's
`provider.Refused`, naming each refused object, which `applied` makes a `check.Refused` when its
selector selects one of them, so that `rule` makes the rule false with the refusal as its message,
and an error otherwise; and an applied entry's description's scope holds it to an applied rule of
the same provider. The package
imports `extract` for the readers' parsers, so `extract` cannot list it; `config` sets its kinds
beside an entry's built in kinds as it sets a plugin's, with the provider the entry names.

**live** (`internal/live`) is the extractor kind that reads live objects. It asks the provider's
read for the objects an entry selects (`provider.Reader`) and reads a path in them with the `k8s`
reader, each value at its object's reply path and marked as no file of the repository. For a
provider other than `kubernetes` it sends the entry's own object to the read
(`provider.FilesReader`) and reads each file of the reply with the core reader the entry names,
which `extract` builds for that file's path; `exists` there reads no bytes, and is false for a reply
of no file and true at each file of one (ADR 0006). `config` gathers each such entry with its reader
(`live.OwnReader`) and sends them to the providers' spec requests, and `Build` asks a provider that
was asked (`provider.SpecChecker`) what it said: its refusal does not load, and a failed request
leaves the entry unknown. A plugin of protocol 2 or 3 is never asked, so it refuses every such
entry. A provider that cannot reach its system is `check.Unreached`, which `rule` makes the rule's
gap. `config` sets it beside an entry's built in kinds as it sets `rendered`, and its description's
scope holds it to a live rule of the same provider. With `pinned`, it reads pods and the manifests
that pin their images (`k8s.Pins`), or the objects a render of a chart returns, rendered with the
`rendered` kind's own code (`rendered.CheckSource`) and read with `k8s.PinsOf`, follows each pod
to the object above it that a manifest holds, and compares the digest the pod's spec names, as the
runtime confirms it, with the pin's, read with `internal/imageref` (ADR 0028).

**report** (`internal/report`) writes a `check.Report` as text, JUnit or SARIF, and a listing as
text or JSON.

**check** (`internal/check`) holds the domain types that cross every seam above: `Check`, its
`Kind`, `Rule`, `Extractor`, `Value`, `Location`, `Assertion`, `Result` and `Report`. It imports
nothing from errata but `check/acted`, which imports only `unicode`, so any package can read them.

**provider** (`internal/provider`) is the interface a live system plugs into. It declares
capabilities, which `provider.Reach` reads to skip a `live` or `applied` check whose provider
cannot reach its scope, and `Render`, which turns the files errata read into the objects they
describe, with no cluster and no network. A `Predictor` also predicts what an apply of objects
would store, by a dry run. The concrete providers are plugins, which
`internal/plugin` wraps; such a provider is also a `provider.Explained`, which says itself why it
is missing, lacks an operation or cannot run, so the plugin host alone names a plugin and the
command that installs it.

## Package dependencies

Dependencies point one way: `cli` imports the packages below it, and `check` imports nothing from
errata. `config` imports `extract` and `rule`, because loading a rule builds its extractors and
compiles its assert. `extract` imports one reader package for each kind of extractor, each reader
imports `extract/core`, and no reader imports another, so a reader can become a program of its
own. `rule` owns CEL and imports `check`, `semver`, `minimatch` and `imageref`, nothing else of errata's: it
evaluates over the values its extractors return and never learns how a file is read. `check`
holds the types that cross those seams, `Value`, `Location`, `Extractor` and `Assertion`, so
`rule` and `report` read a value's place without importing `extract`. `report` takes errata's
version as an argument and does not import `cli`.

The two graphs below draw every package under `cmd/` and `internal/` and every import between
them, from the non-test files. An arrow points from the importer to the package it imports. The
first graph is the program's layers; the second opens `extract`, where a box drawn around
packages stands for each of them, so an arrow from the readers' box is an import in every reader.
`TestArchitectureDrawsEveryImport` in `internal/cli` reads both graphs and fails when they and
the code disagree: a package or an import the code has and the graphs leave out, or one they draw
that the code lacks. No non-test file may import a package drawn in a box whose id is `testonly`
(titled "imported only by test files"); the test refuses that title on any other id, and that id
with any other title.

```mermaid
flowchart TB
    %% packages: TestArchitectureDrawsEveryImport compares this graph with the imports
    cmd_errata["cmd/errata"]
    cmd_errata_ext_autotools["cmd/errata-ext-autotools"]
    extautotools["internal/ext/autotools"]
    cmd_errata_ext_cron["cmd/errata-ext-cron"]
    extcron["internal/ext/cron"]
    cmd_errata_ext_firewall["cmd/errata-ext-firewall"]
    extfirewall["internal/ext/firewall"]
    cmd_errata_ext_csv["cmd/errata-ext-csv"]
    extcsv["internal/ext/csv"]
    cmd_errata_ext_hcl["cmd/errata-ext-hcl"]
    exthcl["internal/ext/hcl"]
    cmd_errata_ext_bazel["cmd/errata-ext-bazel"]
    extbazel["internal/ext/bazel"]
    cmd_errata_ext_msbuild["cmd/errata-ext-msbuild"]
    cmd_errata_ext_aspnetcore["cmd/errata-ext-aspnetcore"]
    extaspnetcore["internal/ext/aspnetcore"]
    extmsbuild["internal/ext/msbuild"]
    cmd_errata_ext_editorconfig["cmd/errata-ext-editorconfig"]
    exteditorconfig["internal/ext/editorconfig"]
    cmd_errata_ext_codeowners["cmd/errata-ext-codeowners"]
    extcodeowners["internal/ext/codeowners"]
    cmd_errata_ext_make["cmd/errata-ext-make"]
    extmakefile["internal/ext/makefile"]
    cmd_errata_ext_xcconfig["cmd/errata-ext-xcconfig"]
    extxcconfig["internal/ext/xcconfig"]
    cmd_errata_ext_gemspec["cmd/errata-ext-gemspec"]
    extgemspec["internal/ext/gemspec"]
    cmd_errata_ext_cfn["cmd/errata-ext-cfn"]
    extcfn["internal/ext/cfn"]
    cmd_errata_ext_maven["cmd/errata-ext-maven"]
    extmaven["internal/ext/maven"]
    cmd_errata_ext_gradle["cmd/errata-ext-gradle"]
    extgradle["internal/ext/gradle"]
    cmd_errata_ext_dotenv["cmd/errata-ext-dotenv"]
    extdotenv["internal/ext/dotenv"]
    cmd_errata_ext_baremetal["cmd/errata-ext-baremetal"]
    extbaremetal["internal/ext/baremetal"]
    cmd_errata_ext_truenas["cmd/errata-ext-truenas"]
    exttruenas["internal/ext/truenas"]
    cmd_errata_ext_kubernetes["cmd/errata-ext-kubernetes"]
    extkubernetes["internal/ext/kubernetes"]
    extcluster["internal/ext/kubernetes/cluster"]
    cmd_errata_ext_python_deps["cmd/errata-ext-python-deps"]
    extpythondeps["internal/ext/python-deps"]
    cmd_errata_ext_python_tool["cmd/errata-ext-python-tool"]
    extpythontool["internal/ext/python-tool"]
    cmd_errata_ext_tool_config["cmd/errata-ext-tool-config"]
    exttoolconfig["internal/ext/tool-config"]
    cmd_errata_ext_proto["cmd/errata-ext-proto"]
    extproto["internal/ext/proto"]
    cmd_errata_ext_jsonl["cmd/errata-ext-jsonl"]
    extjsonl["internal/ext/jsonl"]
    cmd_errata_ext_istio["cmd/errata-ext-istio"]
    extistio["internal/ext/istio"]
    cmd_errata_ext_cluster_config["cmd/errata-ext-cluster-config"]
    extclusterconfig["internal/ext/cluster-config"]
    cmd_errata_ext_prometheus["cmd/errata-ext-prometheus"]
    extprometheus["internal/ext/prometheus"]
    cmd_errata_ext_alertmanager["cmd/errata-ext-alertmanager"]
    extalertmanager["internal/ext/alertmanager"]
    cmd_errata_ext_taskrunner["cmd/errata-ext-taskrunner"]
    exttaskrunner["internal/ext/taskrunner"]
    cmd_errata_ext_helmfile["cmd/errata-ext-helmfile"]
    exthelmfile["internal/ext/helmfile"]
    cmd_errata_ext_ansible["cmd/errata-ext-ansible"]
    extansible["internal/ext/ansible"]
    cmd_errata_ext_python_framework["cmd/errata-ext-python-framework"]
    extpythonframework["internal/ext/python-framework"]
    cmd_errata_ext_cmake["cmd/errata-ext-cmake"]
    extcmake["internal/ext/cmake"]
    cmd_errata_ext_meson["cmd/errata-ext-meson"]
    extmeson["internal/ext/meson"]
    cmd_errata_ext_qmake["cmd/errata-ext-qmake"]
    extqmake["internal/ext/qmake"]
    cmd_errata_ext_webserver["cmd/errata-ext-webserver"]
    extwebserver["internal/ext/webserver"]
    cmd_errata_ext_po["cmd/errata-ext-po"]
    extpo["internal/ext/po"]
    cmd_errata_ext_terraform["cmd/errata-ext-terraform"]
    extterraform["internal/ext/terraform"]
    cmd_errata_ext_jsonnet["cmd/errata-ext-jsonnet"]
    extjsonnet["internal/ext/jsonnet"]
    cmd_errata_ext_cue["cmd/errata-ext-cue"]
    extcue["internal/ext/cue"]
    cmd_errata_ext_turtle["cmd/errata-ext-turtle"]
    extturtle["internal/ext/turtle"]
    cmd_errata_ext_psd1["cmd/errata-ext-psd1"]
    extpsd1["internal/ext/psd1"]
    cmd_errata_ext_azure_pipelines["cmd/errata-ext-azure-pipelines"]
    extazurepipelines["internal/ext/azure-pipelines"]
    cmd_errata_ext_edn["cmd/errata-ext-edn"]
    extedn["internal/ext/edn"]
    cmd_errata_ext_nix["cmd/errata-ext-nix"]
    extnix["internal/ext/nix"]
    cmd_errata_ext_jvm["cmd/errata-ext-jvm"]
    extjvm["internal/ext/jvm"]
    cmd_errata_ext_devloop["cmd/errata-ext-devloop"]
    extdevloop["internal/ext/devloop"]
    extevaltree["internal/ext/evaltree"]
    cmd_errata_ext_rego["cmd/errata-ext-rego"]
    extrego["internal/ext/rego"]
    cmd_errata_ext_dockerbuild["cmd/errata-ext-dockerbuild"]
    extdockerbuild["internal/ext/dockerbuild"]
    dockerfile["internal/extract/dockerfile"]
    cmd_errata_ext_encrypted["cmd/errata-ext-encrypted"]
    extencrypted["internal/ext/encrypted"]
    cmd_errata_ext_openapi["cmd/errata-ext-openapi"]
    extopenapi["internal/ext/openapi"]
    cmd_errata_ext_js_deps["cmd/errata-ext-js-deps"]
    extjsdeps["internal/ext/js-deps"]
    cmd_errata_ext_rust_framework["cmd/errata-ext-rust-framework"]
    extrustframework["internal/ext/rust-framework"]
    cmd_errata_ext_grafana["cmd/errata-ext-grafana"]
    extgrafana["internal/ext/grafana"]
    json["internal/extract/json"]
    jsonc["internal/extract/jsonc"]
    yaml["internal/extract/yaml"]
    npmrange["internal/extract/core/npmrange"]
    properties["internal/extract/properties"]
    workload["internal/extract/core/workload"]
    helmfilestate["internal/extract/core/helmfilestate"]
    yaml11["internal/extract/core/yaml11"]
    lineend["internal/extract/core/lineend"]
    xmlparse["internal/extract/core/xmlparse"]
    pathstep["internal/extract/core/pathstep"]
    pep508["internal/extract/core/pep508"]
    toml["internal/extract/toml"]
    ini["internal/extract/ini"]
    gradlescan["internal/extract/core/gradlescan"]
    groovylex["internal/extract/core/groovylex"]
    kotlinlex["internal/extract/core/kotlinlex"]
    propparse["internal/extract/core/propparse"]
    cli["internal/cli"]
    config["internal/config"]
    engine["internal/engine"]
    rule["internal/rule"]
    semver["internal/semver"]
    minimatch["internal/minimatch"]
    imageref["internal/imageref"]
    repourl["internal/repourl"]
    protocol["internal/protocol"]
    program["internal/program"]
    pipewait["internal/program/pipewait"]
    plugin["internal/plugin"]
    wire["internal/plugin/wire"]
    serve["internal/plugin/serve"]
    sent["internal/plugin/sent"]
    install["internal/plugin/install"]
    treecopy["internal/treecopy"]
    provider["internal/provider"]
    rendered["internal/rendered"]
    live["internal/live"]
    report["internal/report"]
    extract["internal/extract"]
    core["internal/extract/core"]
    litparse["internal/extract/core/litparse"]
    check["internal/check"]
    acted["internal/check/acted"]
    subgraph testonly ["imported only by test files"]
        heapcap["internal/heapcap"]
        clustertest["internal/ext/kubernetes/cluster/clustertest"]
        truenastest["internal/ext/truenas/truenastest"]
        plugintest["internal/plugin/plugintest"]
        accepttest["internal/plugin/accepttest"]
    end
    cmd_errata --> cli
    cli --> config
    cli --> engine
    cli --> report
    cli --> check
    cli --> plugin
    cli --> install
    cli --> program
    cli --> provider
    install --> plugin
    install --> semver
    plugintest --> cli
    plugintest --> plugin
    accepttest --> plugin
    accepttest --> check
    accepttest --> wire
    config --> extract
    config --> rule
    config --> core
    config --> check
    config --> plugin
    config --> provider
    config --> rendered
    rendered --> extract
    rendered --> core
    rendered --> check
    rendered --> provider
    config --> live
    live --> extract
    live --> core
    live --> check
    live --> provider
    live --> imageref
    live --> program
    live --> repourl
    live --> rendered
    plugin --> program
    plugin --> wire
    plugin --> core
    plugin --> check
    plugin --> provider
    serve --> wire
    sent --> wire
    wire --> acted
    check --> acted
    cmd_errata_ext_autotools --> extautotools
    extautotools --> wire
    extautotools --> serve
    extautotools --> lineend
    cmd_errata_ext_cron --> extcron
    extcron --> wire
    extcron --> serve
    extcron --> lineend
    cmd_errata_ext_firewall --> extfirewall
    extfirewall --> wire
    extfirewall --> serve
    cmd_errata_ext_csv --> extcsv
    extcsv --> wire
    extcsv --> serve
    extcsv --> lineend
    cmd_errata_ext_hcl --> exthcl
    exthcl --> wire
    exthcl --> serve
    exthcl --> lineend
    exthcl --> pathstep
    cmd_errata_ext_bazel --> extbazel
    extbazel --> wire
    extbazel --> serve
    extbazel --> lineend
    extbazel --> sent
    cmd_errata_ext_msbuild --> extmsbuild
    extmsbuild --> wire
    extmsbuild --> serve
    extmsbuild --> sent
    extmsbuild --> lineend
    cmd_errata_ext_aspnetcore --> extaspnetcore
    extaspnetcore --> wire
    extaspnetcore --> serve
    extaspnetcore --> sent
    extaspnetcore --> lineend
    extaspnetcore --> pathstep
    cmd_errata_ext_editorconfig --> exteditorconfig
    exteditorconfig --> wire
    exteditorconfig --> serve
    exteditorconfig --> sent
    cmd_errata_ext_codeowners --> extcodeowners
    extcodeowners --> wire
    extcodeowners --> serve
    cmd_errata_ext_make --> extmakefile
    extmakefile --> wire
    extmakefile --> serve
    extmakefile --> sent
    cmd_errata_ext_xcconfig --> extxcconfig
    extxcconfig --> wire
    extxcconfig --> serve
    extxcconfig --> sent
    extxcconfig --> lineend
    cmd_errata_ext_gemspec --> extgemspec
    extgemspec --> wire
    extgemspec --> serve
    extgemspec --> lineend
    cmd_errata_ext_cfn --> extcfn
    extcfn --> wire
    extcfn --> serve
    extcfn --> sent
    extcfn --> lineend
    extcfn --> pathstep
    cmd_errata_ext_maven --> extmaven
    extmaven --> wire
    extmaven --> serve
    extmaven --> sent
    extmaven --> lineend
    extmaven --> xmlparse
    cmd_errata_ext_gradle --> extgradle
    extgradle --> wire
    extgradle --> serve
    extgradle --> sent
    extgradle --> lineend
    extgradle --> pathstep
    extgradle --> gradlescan
    extgradle --> groovylex
    extgradle --> kotlinlex
    extgradle --> propparse
    cmd_errata_ext_dotenv --> extdotenv
    extdotenv --> wire
    extdotenv --> serve
    extdotenv --> lineend
    cmd_errata_ext_baremetal --> extbaremetal
    extbaremetal --> wire
    extbaremetal --> pipewait
    cmd_errata_ext_truenas --> exttruenas
    exttruenas --> wire
    cmd_errata_ext_kubernetes --> extkubernetes
    cmd_errata_ext_kubernetes --> extcluster
    extkubernetes --> wire
    extcluster --> wire
    extcluster --> repourl
    cmd_errata_ext_python_tool --> extpythontool
    extpythontool --> wire
    extpythontool --> serve
    extpythontool --> sent
    extpythontool --> lineend
    cmd_errata_ext_tool_config --> exttoolconfig
    exttoolconfig --> wire
    exttoolconfig --> serve
    exttoolconfig --> sent
    exttoolconfig --> lineend
    cmd_errata_ext_proto --> extproto
    extproto --> wire
    extproto --> serve
    extproto --> lineend
    cmd_errata_ext_jsonl --> extjsonl
    extjsonl --> wire
    extjsonl --> serve
    extjsonl --> json
    extjsonl --> core
    extjsonl --> check
    cmd_errata_ext_istio --> extistio
    extistio --> wire
    extistio --> serve
    extistio --> sent
    extistio --> json
    extistio --> yaml
    extistio --> core
    extistio --> workload
    extistio --> check
    cmd_errata_ext_cluster_config --> extclusterconfig
    extclusterconfig --> wire
    extclusterconfig --> serve
    extclusterconfig --> json
    extclusterconfig --> yaml
    extclusterconfig --> core
    extclusterconfig --> workload
    extclusterconfig --> yaml11
    extclusterconfig --> check
    cmd_errata_ext_prometheus --> extprometheus
    extprometheus --> wire
    extprometheus --> serve
    extprometheus --> lineend
    extprometheus --> pathstep
    cmd_errata_ext_alertmanager --> extalertmanager
    extalertmanager --> extprometheus
    cmd_errata_ext_python_deps --> extpythondeps
    extpythondeps --> wire
    extpythondeps --> serve
    extpythondeps --> core
    extpythondeps --> lineend
    extpythondeps --> pep508
    extpythondeps --> toml
    extpythondeps --> yaml
    extpythondeps --> json
    extpythondeps --> ini
    cmd_errata_ext_taskrunner --> exttaskrunner
    exttaskrunner --> wire
    exttaskrunner --> serve
    exttaskrunner --> sent
    exttaskrunner --> yaml
    exttaskrunner --> lineend
    exttaskrunner --> core
    cmd_errata_ext_helmfile --> exthelmfile
    exthelmfile --> wire
    exthelmfile --> serve
    exthelmfile --> sent
    exthelmfile --> yaml
    exthelmfile --> lineend
    exthelmfile --> core
    exthelmfile --> helmfilestate
    helmfilestate --> core
    cmd_errata_ext_ansible --> extansible
    extansible --> wire
    extansible --> serve
    extansible --> sent
    extansible --> ini
    extansible --> yaml
    extansible --> core
    cmd_errata_ext_python_framework --> extpythonframework
    extpythonframework --> wire
    extpythonframework --> serve
    extpythonframework --> check
    extpythonframework --> core
    extpythonframework --> litparse
    extpythonframework --> extdotenv
    cmd_errata_ext_cmake --> extcmake
    extcmake --> wire
    extcmake --> serve
    extcmake --> lineend
    cmd_errata_ext_meson --> extmeson
    extmeson --> wire
    extmeson --> serve
    extmeson --> sent
    extmeson --> lineend
    cmd_errata_ext_qmake --> extqmake
    extqmake --> wire
    extqmake --> serve
    extqmake --> sent
    extqmake --> lineend
    cmd_errata_ext_webserver --> extwebserver
    extwebserver --> wire
    extwebserver --> serve
    extwebserver --> sent
    extwebserver --> lineend
    extwebserver --> pathstep
    cmd_errata_ext_po --> extpo
    extpo --> wire
    extpo --> serve
    cmd_errata_ext_terraform --> extterraform
    extterraform --> wire
    extterraform --> serve
    extterraform --> sent
    extterraform --> lineend
    extterraform --> exthcl
    cmd_errata_ext_psd1 --> extpsd1
    extpsd1 --> wire
    extpsd1 --> serve
    extpsd1 --> lineend
    extpsd1 --> pathstep
    cmd_errata_ext_azure_pipelines --> extazurepipelines
    extazurepipelines --> wire
    extazurepipelines --> serve
    cmd_errata_ext_edn --> extedn
    extedn --> wire
    extedn --> serve
    extedn --> core
    extedn --> check
    extazurepipelines --> sent
    extazurepipelines --> lineend
    extazurepipelines --> pathstep
    cmd_errata_ext_jsonnet --> extjsonnet
    extjsonnet --> wire
    extjsonnet --> serve
    extjsonnet --> sent
    extjsonnet --> lineend
    extjsonnet --> extevaltree
    cmd_errata_ext_cue --> extcue
    extcue --> wire
    extcue --> serve
    extcue --> sent
    extcue --> lineend
    extcue --> extevaltree
    cmd_errata_ext_turtle --> extturtle
    extturtle --> wire
    extturtle --> serve
    extturtle --> lineend
    cmd_errata_ext_jvm --> extjvm
    extjvm --> wire
    extjvm --> serve
    extjvm --> sent
    extjvm --> core
    extjvm --> xmlparse
    extjvm --> json
    extjvm --> properties
    extjvm --> yaml
    cmd_errata_ext_rust_framework --> extrustframework
    extrustframework --> wire
    extrustframework --> serve
    extrustframework --> sent
    extrustframework --> core
    extrustframework --> json
    extrustframework --> jsonc
    extrustframework --> toml
    extrustframework --> yaml
    cmd_errata_ext_nix --> extnix
    extnix --> wire
    extnix --> serve
    extnix --> lineend
    extevaltree --> wire
    extevaltree --> sent
    extevaltree --> pathstep
    cmd_errata_ext_rego --> extrego
    extrego --> wire
    extrego --> serve
    extrego --> lineend
    cmd_errata_ext_dockerbuild --> extdockerbuild
    extdockerbuild --> wire
    extdockerbuild --> serve
    extdockerbuild --> sent
    extdockerbuild --> extevaltree
    extdockerbuild --> exthcl
    extdockerbuild --> core
    extdockerbuild --> lineend
    extdockerbuild --> pathstep
    extdockerbuild --> dockerfile
    extdockerbuild --> json
    cmd_errata_ext_devloop --> extdevloop
    extdevloop --> wire
    extdevloop --> serve
    extdevloop --> check
    extdevloop --> core
    extdevloop --> yaml
    extdevloop --> extbazel
    cmd_errata_ext_encrypted --> extencrypted
    extencrypted --> wire
    extencrypted --> serve
    extencrypted --> yaml
    extencrypted --> json
    extencrypted --> workload
    extencrypted --> lineend
    extencrypted --> core
    extencrypted --> check
    cmd_errata_ext_openapi --> extopenapi
    extopenapi --> wire
    extopenapi --> serve
    extopenapi --> sent
    extopenapi --> lineend
    cmd_errata_ext_js_deps --> extjsdeps
    extjsdeps --> wire
    extjsdeps --> serve
    extjsdeps --> sent
    extjsdeps --> acted
    extjsdeps --> core
    extjsdeps --> json
    extjsdeps --> jsonc
    extjsdeps --> yaml
    extjsdeps --> lineend
    extjsdeps --> npmrange
    cmd_errata_ext_grafana --> extgrafana
    extgrafana --> wire
    extgrafana --> serve
    extgrafana --> lineend
    extgrafana --> pathstep
    engine --> protocol
    engine --> rule
    engine --> provider
    engine --> core
    engine --> check
    engine --> treecopy
    treecopy --> program
    rule --> semver
    rule --> minimatch
    rule --> imageref
    rule --> check
    protocol --> program
    program --> pipewait
    protocol --> core
    protocol --> check
    provider --> check
    provider --> pathstep
    report --> check
    extract --> core
    extract --> check
    core --> check
```

No package imports `heapcap`; only test files built with the `mutation` tag do (Testing and CI).
`protocol` imports `core` to read a generated check's committed file and quote it. `engine`
imports it to read a witness's fixture (`core.OnFixture`). Neither imports a reader.

```mermaid
flowchart TB
    %% packages: TestArchitectureDrawsEveryImport compares this graph with the imports
    extract["internal/extract"]
    subgraph readers ["the readers, one package per kind or pair of kinds"]
        yaml["internal/extract/yaml"]
        json["internal/extract/json"]
        jsonc["internal/extract/jsonc"]
        toml["internal/extract/toml"]
        regex["internal/extract/regex"]
        text["internal/extract/text"]
        comment["internal/extract/comment"]
        literal["internal/extract/literal"]
        code["internal/extract/code"]
        markdown["internal/extract/markdown"]
        asciidoc["internal/extract/asciidoc"]
        rst["internal/extract/rst"]
        html["internal/extract/html"]
        marker["internal/extract/marker"]
        xml["internal/extract/xml"]
        ini["internal/extract/ini"]
        properties["internal/extract/properties"]
        toolversion["internal/extract/toolversion"]
        packageversion["internal/extract/packageversion"]
        dependency["internal/extract/dependency"]
        envfile["internal/extract/envfile"]
        gitlabci["internal/extract/gitlabci"]
        shell["internal/extract/shell"]
        githubactions["internal/extract/githubactions"]
        jenkins["internal/extract/jenkins"]
        k8senv["internal/extract/k8senv"]
        etc["internal/extract/etc"]
        sudoers["internal/extract/sudoers"]
        table["internal/extract/table"]
        udev["internal/extract/udev"]
        audit["internal/extract/audit"]
        rsyslog["internal/extract/rsyslog"]
        k8s["internal/extract/k8s"]
        dockerfile["internal/extract/dockerfile"]
        kustomize["internal/extract/kustomize"]
        compose["internal/extract/compose"]
        launchsettings["internal/extract/launchsettings"]
        helm["internal/extract/helm"]
        gitops["internal/extract/gitops"]
        env["internal/extract/env"]
        image["internal/extract/image"]
        filestat["internal/extract/filestat"]
    end
    subgraph below ["below core: core's own, kept apart"]
        clip["internal/extract/core/clip"]
        lineend["internal/extract/core/lineend"]
        pathstep["internal/extract/core/pathstep"]
        gitindex["internal/extract/core/gitindex"]
        lexer["internal/extract/core/lexer"]
    end
    subgraph shared ["below core in the tree: what several readers share"]
        markup["internal/extract/core/markup"]
        mdparse["internal/extract/core/mdparse"]
        htmlparse["internal/extract/core/htmlparse"]
        xmlparse["internal/extract/core/xmlparse"]
        groovylex["internal/extract/core/groovylex"]
        kotlinlex["internal/extract/core/kotlinlex"]
        gradlescan["internal/extract/core/gradlescan"]
        propparse["internal/extract/core/propparse"]
        gomod["internal/extract/core/gomod"]
        npmrange["internal/extract/core/npmrange"]
        litparse["internal/extract/core/litparse"]
        workload["internal/extract/core/workload"]
        helmvalues["internal/extract/core/helmvalues"]
        helmfilestate["internal/extract/core/helmfilestate"]
        yaml11["internal/extract/core/yaml11"]
        gitopsres["internal/extract/core/gitopsres"]
        pep508["internal/extract/core/pep508"]
    end
    subgraph testonly ["imported only by test files"]
        coretest["internal/extract/coretest"]
        extracttest["internal/extract/extracttest"]
    end
    core["internal/extract/core"]
    check["internal/check"]
    config["internal/config"]
    rendered["internal/rendered"]
    live["internal/live"]
    repourl["internal/repourl"]
    config --> marker
    rendered --> k8s
    live --> k8s
    extract --> readers
    readers --> core
    readers --> check
    text --> mdparse
    markdown --> markup
    markdown --> mdparse
    asciidoc --> markup
    rst --> markup
    html --> markup
    html --> htmlparse
    marker --> markup
    marker --> mdparse
    core --> clip
    core --> lineend
    core --> pathstep
    core --> gitindex
    core --> lexer
    core --> check
    gitindex --> clip
    gitindex --> check
    markup --> core
    markup --> check
    mdparse --> core
    mdparse --> htmlparse
    htmlparse --> core
    xml --> xmlparse
    dependency --> xmlparse
    xmlparse --> clip
    xmlparse --> lineend
    jenkins --> groovylex
    groovylex --> lineend
    kotlinlex --> lineend
    gradlescan --> groovylex
    gradlescan --> kotlinlex
    gradlescan --> lineend
    properties --> propparse
    propparse --> lineend
    gomod --> core
    toolversion --> gomod
    dependency --> gomod
    dependency --> npmrange
    litparse --> core
    literal --> litparse
    code --> litparse
    dependency --> litparse
    workload --> core
    workload --> check
    k8s --> workload
    k8senv --> workload
    helmvalues --> core
    helmvalues --> check
    helmvalues --> yaml11
    extract --> helmvalues
    helm --> yaml11
    dependency --> yaml11
    gitopsres --> core
    gitopsres --> yaml11
    gitops --> gitopsres
    gitops --> workload
    gitops --> repourl
    dependency --> gitopsres
    dependency --> pep508
    dependency --> workload
    dependency --> helmfilestate
    helmfilestate --> core
    gitopsres --> check
    gitopsres --> workload
    k8s --> gitopsres
    kustomize --> gitopsres
    rendered --> gitopsres
    coretest --> core
    extracttest --> check
    extracttest --> lineend
```

The lexer table sits in `core/lexer`, and `core` imports it, so a reader reaches it through `core`.
The comment, marker, literal and code readers read the same rows: `core/litparse`, the parse the
literal and code readers read through, takes a row's string forms and its `Syntax`, and keeps no
table of its own. The code reader reads Go itself, with the standard library's `go/parser` and
`go/constant`, and every other language through `core/litparse`, which reads the members of classes
for it alone. The parses and the selectors that several markup readers share sit in a box of their
own, since they import `core`, while `core` imports the packages of the other box. `core/xmlparse`,
the XML parse the xml reader, the dependency reader's `pom.xml` and the maven plugin share, sits
there too, though it imports only `clip` and `lineend`, so a plugin can link it ([ADR
0029](adr/0029-the-maven-plugin-reads-the-effective-pom-without-maven.md)). `config` imports
`marker`, the one reader it names, for the built-in check `errata-unbound-markers`: it walks the
files the rules' marker extractors walk, together, and reports each marker no rule reads.

`TestReadersImportNoOtherReader` in `internal/extract` holds the readers' rule on its own: a
reader imports `core` and no other reader, and `core` imports no reader.

| Package | Owns | Knows nothing about |
|---|---|---|
| `cmd/errata` | `main`: signal handling and the exit code | anything else; it calls `cli.Execute` |
| `cmd/errata-ext-autotools` | the Autotools plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/autotools` and exits with its status | anything else |
| `cmd/errata-ext-cron` | the crontab plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/cron` and exits with its status | anything else |
| `cmd/errata-ext-firewall` | the firewall plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/firewall` and exits with its status | anything else |
| `cmd/errata-ext-csv` | the CSV plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/csv` and exits with its status | anything else |
| `cmd/errata-ext-baremetal` | the bare metal plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/baremetal` and exits with its status; its `testdata/beyond-offline.txt` holds the rows of what it links beyond the offline set, and its tests read a host through errata from a pin, with a fake `ssh` built into the plugin in place of the system's | anything else |
| `cmd/errata-ext-truenas` | the TrueNAS plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/truenas` and exits with its status; its `testdata/beyond-offline.txt` holds the rows of what it links beyond the offline set, `licences.txt` the reviewed licence of `golang.org/x/net`, and its tests read a fake middleware through errata from a pin | anything else |
| `cmd/errata-ext-kubernetes` | the Kubernetes plugin's `main`, as `cmd/errata-ext-hcl`'s, which hands `internal/ext/kubernetes/cluster`'s read and predict to the render package as a `kubernetes.Online`; its tests hold the render package off the read path, hold what it links to the rows of `testdata/beyond-offline.txt`, render through errata from a pin, and render in a network namespace with no network | anything else |
| `cmd/errata-ext-hcl` | the HCL plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/hcl` and exits with its status; `licences.txt` holds the reviewed licence of each module it links, from which `ci/plugin-notices.sh` writes its release's notices, and a test of `internal/plugin/install` holds the rows to the modules it links | anything else |
| `cmd/errata-ext-bazel` | the Bazel plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/bazel` and exits with its status; `licences.txt` holds the reviewed licence of each module it links | anything else |
| `cmd/errata-ext-gemspec` | the gemspec plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/gemspec` and exits with its status | anything else |
| `cmd/errata-ext-cfn` | the CloudFormation plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/cfn` and exits with its status; `licences.txt` holds the reviewed licence of each module it links, from which `ci/plugin-notices.sh` writes its release's notices, and a test of `internal/plugin/install` holds the rows to the modules it links | anything else |
| `cmd/errata-ext-maven` | the Maven plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/maven` and exits with its status | anything else |
| `cmd/errata-ext-gradle` | the Gradle plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/gradle` and exits with its status; `licences.txt` holds the reviewed licence of each module it links | anything else |
| `cmd/errata-ext-dotenv` | the dotenv plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/dotenv` and exits with its status | anything else |
| `cmd/errata-ext-python-deps` | the Python package manifest plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/python-deps` and exits with its status; `licences.txt` holds the reviewed licence of each module it links, from which `ci/plugin-notices.sh` writes its release's notices, and its tests build it and hold its executable's links to `testdata/beyond-offline.txt` | anything else |
| `cmd/errata-ext-python-tool` | the Python tool configuration plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/python-tool` and exits with its status; `licences.txt` holds the reviewed licence of each module it links, from which `ci/plugin-notices.sh` writes its release's notices, and a test of `internal/plugin/install` holds the rows to the modules it links | anything else |
| `cmd/errata-ext-tool-config` | the language toolchain configuration plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/tool-config` and exits with its status; `licences.txt` holds the reviewed licence of each module it links, from which `ci/plugin-notices.sh` writes its release's notices, and a test of `internal/plugin/install` holds the rows to the modules it links | anything else |
| `cmd/errata-ext-proto` | the Protocol Buffers plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/proto` and exits with its status; `licences.txt` holds the reviewed licence of emicklei/proto, the one module it links, and a test of `internal/plugin/install` holds the row to the modules it links | anything else |
| `cmd/errata-ext-jsonl` | the JSON Lines plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/jsonl` and exits with its status; its tests build it and hold its executable to no function that reaches out of its request | anything else |
| `cmd/errata-ext-istio` | the Istio routing plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/istio` and exits with its status; its tests build it and hold its executable to no function that reaches out of its request, and `licences.txt` holds the reviewed licence of yaml.v3, the one module it links | anything else |
| `cmd/errata-ext-cluster-config` | the cluster config plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/cluster-config` and exits with its status; its tests build it and hold its executable to no function that reaches out of its request, and `licences.txt` holds the reviewed licences of yaml.v3, yaml.v2 and sigs.k8s.io/yaml, the modules it links | anything else |
| `cmd/errata-ext-encrypted` | the encrypted secrets plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/encrypted` and exits with its status; its tests build it and hold its executable to no function that reaches out of its request, and run the ready-made rule through errata; `licences.txt` holds the reviewed licence of each module it links | anything else |
| `cmd/errata-ext-openapi` | the OpenAPI plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/openapi` and exits with its status; `licences.txt` holds the reviewed licence of yaml.v3, the one module it links | anything else |
| `cmd/errata-ext-js-deps` | the JavaScript package managers plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/js-deps` and exits with its status; its tests build it and hold its executable to no function that reaches out of its request, and `licences.txt` holds the reviewed licence of yaml.v3, the one module it links | anything else |
| `cmd/errata-ext-grafana` | the Grafana plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/grafana` and exits with its status; its tests build it, hold its executable to no function that reaches out of its request, and run the ready-made rules through errata; `licences.txt` holds the reviewed licence of yaml.v3, the one module it links | anything else |
| `cmd/errata-ext-editorconfig` | the EditorConfig plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/editorconfig` and exits with its status | anything else |
| `cmd/errata-ext-codeowners` | the CODEOWNERS plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/codeowners` and exits with its status | anything else |
| `cmd/errata-ext-make` | the Makefile plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/makefile` and exits with its status | anything else |
| `cmd/errata-ext-xcconfig` | the Xcode build settings file plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/xcconfig` and exits with its status; its tests build it, hold what it links to the offline set and read an xcconfig and its includes through errata from a pin | anything else |
| `cmd/errata-ext-msbuild` | the MSBuild plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/msbuild` and exits with its status | anything else |
| `cmd/errata-ext-aspnetcore` | the ASP.NET Core plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/aspnetcore` and exits with its status | anything else |
| `cmd/errata-ext-prometheus` | the Prometheus plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/prometheus` and exits with its status; `licences.txt` holds the reviewed licence of each module it links, as `cmd/errata-ext-cfn`'s does | anything else |
| `cmd/errata-ext-cmake` | the CMake plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/cmake` and exits with its status | anything else |
| `cmd/errata-ext-meson` | the Meson plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/meson` and exits with its status | anything else |
| `cmd/errata-ext-qmake` | the qmake plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/qmake` and exits with its status | anything else |
| `cmd/errata-ext-webserver` | the web server plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/webserver` and exits with its status | anything else |
| `cmd/errata-ext-po` | the Gettext PO plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/po` and exits with its status | anything else |
| `cmd/errata-ext-turtle` | the Turtle plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/turtle` and exits with its status | anything else |
| `cmd/errata-ext-terraform` | the Terraform and OpenTofu plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/terraform` and exits with its status; `licences.txt` holds the reviewed licence of each module it links, its `testdata/beyond-offline.txt` the rows of what it links beyond the offline set, and its tests run the ready-made rule through errata from a pin | anything else |
| `cmd/errata-ext-psd1` | the PowerShell data file plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/psd1` and exits with its status | anything else |
| `cmd/errata-ext-azure-pipelines` | the Azure Pipelines plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/azure-pipelines` and exits with its status; `licences.txt` as `cmd/errata-ext-prometheus`'s | anything else |
| `cmd/errata-ext-nix` | the Nix plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/nix` and exits with its status | anything else |
| `cmd/errata-ext-jsonnet` | the Jsonnet plugin's `main`, as `cmd/errata-ext-webserver`'s; its tests hold what it links to the rows of `testdata/beyond-offline.txt` and evaluate through errata from a pin | anything else |
| `cmd/errata-ext-cue` | the CUE plugin's `main`, as `cmd/errata-ext-jsonnet`'s; `licences.txt` as `cmd/errata-ext-prometheus`'s | anything else |
| `cmd/errata-ext-edn` | the EDN plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/edn` and exits with its status; its tests build it, hold what it links to the rows of `testdata/beyond-offline.txt` and read a deps.edn through errata from a pin | anything else |
| `internal/ext/edn` | the edn kind of plugin protocol 1: its fields and specs, the keyword steps of a path, the reader of EDN and what makes errata refuse a file (a form EDN does not have, a key or a member written twice, a second form), the equality of keys and members, the tree it hands `core`, and the tags of each value not literal | reading a path, a map and a record, which are `core`'s; files, programs and the network |
| `cmd/errata-ext-jvm` | the JVM application configuration plugin's `main`, as `cmd/errata-ext-webserver`'s; its tests hold what it links to the rows of `testdata/beyond-offline.txt` and read through errata from a pin; `licences.txt` holds yaml.v3's licence, which errata's YAML reader links | anything else |
| `cmd/errata-ext-rego` | the Rego plugin's `main`, as `cmd/errata-ext-webserver`'s; its tests hold what it links to the rows of `testdata/beyond-offline.txt` and run the ready-made rule through errata from a pin | anything else |
| `cmd/errata-ext-devloop` | the dev loop plugin's `main`, as `cmd/errata-ext-istio`'s; its tests hold what it links to the rows of `testdata/beyond-offline.txt` and run it through errata from a pin, and `licences.txt` holds the reviewed licences of buildtools and yaml.v3 | anything else |
| `cmd/errata-ext-alertmanager` | the Alertmanager plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/alertmanager` and exits with its status; `licences.txt` as `cmd/errata-ext-prometheus`'s | anything else |
| `cmd/errata-ext-dockerbuild` | the Docker build configs plugin's `main`, as `cmd/errata-ext-webserver`'s; its tests hold what it links to the rows of `testdata/beyond-offline.txt` and run its rules through errata; `licences.txt` holds the reviewed licence of each module it links | anything else |
| `cmd/errata-ext-taskrunner` | the task runner plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/taskrunner` and exits with its status; its tests build it and hold its executable to no function that reaches out of its request, as `cmd/errata-ext-encrypted`'s do, and run a rule through errata; `licences.txt` holds the reviewed licence of each module it links | anything else |
| `cmd/errata-ext-helmfile` | the Helmfile plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/helmfile` and exits with its status; its tests build it and hold its executable to no function that reaches out of its request, as `cmd/errata-ext-encrypted`'s do, and run a rule through errata; `licences.txt` holds the reviewed licence of each module it links | anything else |
| `cmd/errata-ext-rust-framework` | the Rust framework plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/rust-framework` and exits with its status; its tests build it and hold its executable to no function that reaches out of its request, as `cmd/errata-ext-taskrunner`'s do, and run a rule through errata; `licences.txt` holds the reviewed licence of each module it links | anything else |
| `cmd/errata-ext-ansible` | the Ansible plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/ansible` and exits with its status; its tests build it and hold its executable to no function that reaches out of its request, as `cmd/errata-ext-encrypted`'s do, and run a rule through errata; `licences.txt` holds the reviewed licence of each module it links | anything else |
| `cmd/errata-ext-python-framework` | the Python framework settings plugin's `main`: it hands stdin, stdout and stderr to `internal/ext/python-framework` and exits with its status; its tests build it and hold its executable to no function that reaches out of its request | anything else |
| `internal/cli` | flags, wiring, the exit code contract (0 clean, 1 errata, 2 usage) | how a check runs or how output looks |
| `internal/config` | the `errata.yaml` format, strict decoding, load errors, the line each check starts on; builds each rule's extractors and compiles its assert through `rule.Compile`, so a type error is a load error; the providers its checks name | running anything |
| `internal/engine` | which checks run, in what order, and which are skipped; the run of each witness on its fixture | the check protocol's details, output formats |
| `internal/protocol` | the check protocol: run a program, map its exit code to a verdict; run a generated check's generator and compare its stdout with the committed file | config, providers, output |
| `internal/treecopy` | a throwaway copy of the repository's working tree for a check to run in, at a stable path for each slot of the pool in the user's cache: a git repository of its own that borrows the objects through alternates, on the same branch, with the working tree's changes, untracked files and ignored files copied on top and git's index when a tracked file differs; whether a tree can be copied truly (ADR [0019](adr/0019-a-program-check-runs-in-a-copy-of-the-tree.md)) | checks, the pool, what a check writes, which checks pay for a copy |
| `internal/plugin` | the plugin host: `errata.lock` and its writing, where a build sits and the check of its sha256, the describe, build and extract requests, render, read and predict, and the spec request with the root paths it declares, the check of each reply against the protocol and the rule's bounds, a plugin's extractor kind, an entry that reads a render, a plugin as a `provider.Provider`, the variables read and predict get | the plugin's format; fetching a build or the network; which rules need it |
| `internal/plugin/install` | `errata plugin install`: the plugin source and its mirrors, the releases API, the checksums file, every download and its 256 MiB bound, the trust of a first pin, a file or a URL with its sum, the cache's and the vendored directory's files and the order they are written in | how a run finds and runs a build; the protocol beyond describe; which rules need a plugin |
| `internal/plugin/plugintest` | a plugin's end to end test setup: its build as its release builds it, a repository that vendors and pins it, `errata check` run in it; and the one guard that holds each plugin's executable offline, by import and by function, to the rows of its `testdata/beyond-offline.txt`, against a baseline program | what a plugin reads or replies |
| `internal/plugin/accepttest` | a plugin's unit test harness: its requests sent to its `Respond` in the test's process, and each reply read through the host's own acceptance (`plugin.AcceptBuilt`, `plugin.AcceptExtract`), so a reply errata would refuse fails the plugin's unit tests and fuzz oracles, which then restate none of errata's checks; a package apart from `plugintest`, which links the whole command line | what a plugin reads or replies; building or running its executable |
| `internal/ext/autotools` | the autotools kind of plugin protocol 1: its fields and specs, the macros and arguments it reads, an m4 scanner of `configure.ac` with autoconf's quotes and comments, which text m4 could change and so is not literal, what makes m4 read the file otherwise and so is refused, and each argument's line | errata's other packages but `wire`, `serve` and `core/lineend`; m4, autoconf and the files `configure.ac` includes; files, programs and the network |
| `internal/ext/cron` | the cron kind of plugin protocol 1: its fields and specs, the user and system formats, the lines, settings and time fields of a crontab as Vixie cron, cronie and busybox crond read them, which of them they read differently and so refuse, and each job's line | errata's other packages but `wire`, `serve` and `core/lineend`; what a schedule's interval is (`rule`'s `cron_interval`); files, programs and the network |
| `internal/ext/firewall` | the firewall kind of plugin protocol 1: its fields and specs, the record of a rule and of a chain, an iptables-restore file read as iptables-restore and iptables-save read it, an nftables config with its defines, sets, includes and file order read as nft -f reads it, the rulesets the tools refuse that it knows of, which it refuses, what the host decides and so is not literal, and each record's line | errata's other packages but `wire` and `serve`; the kernel's ruleset, iptables and nft themselves; files, programs and the network |
| `internal/ext/csv` | the csv kind of plugin protocol 1: its fields, its specs and their defaults, the read of a file with `encoding/csv` and each cell's line as errata counts it | errata's other packages but `wire`, `serve` and `core/lineend`; files, programs and the network |
| `internal/ext/baremetal` | the read operation of plugin protocol 4 for a host and its spec request: its spec, which reader each key goes with, the refusal of a destination, path or sysctl key it would not send, the system's `ssh` and the options that hold over the user's config, the one remote script and the quoting of its argument, the bound and the timeout, and which failures are a gap | errata's other packages but `wire` and `program/pipewait`; render and predict; running anything the config writes |
| `internal/ext/truenas` | the read operation of plugin protocol 4 for a TrueNAS host and its spec request: its spec, the read list of methods, the forms of a query's filters and options, which it sends as the method's params, the key's variable and its redaction from every message, the TLS connection checked against the entry's pin alone, the websocket and the JSON-RPC calls of the login and the method, the bounds, and which failures are a gap | errata's other packages but `wire`; any method off the list; render and predict |
| `internal/ext/truenas/truenastest` | a fake TrueNAS middleware on the loopback for the tests: a TLS websocket at `/api/current` that answers the login with one user's key and the methods it is given, records each call's params, can fail a method with a given message, and can echo a refused login's params | the plugin; every binary |
| `internal/ext/kubernetes` | the render operation of plugin protocol 2: a Helm chart or a kustomization rendered in memory with Helm's and Kustomize's libraries, its settings, the objects grouped by the file they came from, and the guards that keep it offline | errata's other packages but `wire`; a cluster and the network; extract |
| `internal/ext/kubernetes/cluster` | the Kubernetes plugin's path to a cluster and its read operation: the kubeconfig loaded through the variables the plugin names, the dynamic client and the RESTMapper built from discovery, the guard every request passes, the request timeout and the operation's deadline, which failures are a gap, which of the server's refusals of a dry run are the apply's, the read's spec, its gets and paged lists, and one file for each object under the reply's bound; the reconciler of each object a read returns, the Argo CD Application or the Flux Kustomization or HelmRelease that applies it, with the facts of the reconciler model (ADR [0034](adr/0034-the-read-reply-names-each-objects-reconciler-and-one-table-judges-the-drift.md), [0035](adr/0035-flux-reports-the-facts-of-the-reconciler-model-through-its-kustomization.md)); the predict's settings, its server-side apply dry run under the field manager, the one place that builds patch options, and the objects the server would store under the file each came from | rendering, which a predict is sent the output of; an apply that is no dry run; errata's other packages but `wire` and `repourl` |
| `internal/ext/kubernetes/cluster/clustertest` | a fake Kubernetes API server on the loopback for the tests: discovery, gets and paged lists of the resources it is given, and a status every request can be made to get | the plugin; every binary |
| `internal/ext/jsonl` | the jsonl kind of plugin protocol 1: its fields and specs, the split of a file into lines and what makes errata refuse one (a blank line, a lone CR, a line separator, a byte order mark, bytes that are not UTF-8, a lone surrogate, a JSON text sequence), `where` over a document's top level strings, and each value's place at its line | parsing JSON and reading a path, which are `extract/json`'s and `core`'s; files, programs and the network |
| `internal/ext/istio` | the istio kind of plugin protocols 1 and 5, in which it reads a render: its selectors, key and names, which kinds and versions of `networking.istio.io` it reads, the references a VirtualService's routes make, Istio's rules for a short host, a wildcard, a gateway's name and `exportTo`, the DestinationRule Istio applies to a host, what answers each reference, and which are not literal | parsing a manifest and reading a path, which are `core/workload`'s, the yaml and json readers' and `core`'s; a cluster or Istio's control plane; files, programs and the network |
| `internal/ext/cluster-config` | the cluster-config kind of plugin protocol 3: its tools, facts and keys, how each of kind, k3d, minikube, k3s, kubeadm and Talos loads its config (k3s's drop ins and its flag table, k3d's embedded registries.yaml, the documents Talos and kubeadm read), where each fact is stated, what may change it (a kubeadm patch, an extra arg) and which values are not literal | parsing YAML and JSON, which is the yaml and json readers', `core`'s and `core/yaml11`'s; running a tool, a cluster; files, programs and the network |
| `internal/ext/encrypted` | the encrypted kind of plugin protocol 1: its fields and specs, each file's format by its name as sops chooses it, sops 3.13.3's dotenv and INI readers and its unflattening of their metadata, what sops refuses in a file's metadata, which values sops holds encrypted, the master keys as sops names them, a SealedSecret's keys, scope and template as sealed-secrets unseals them, and the Secret keys a Secret source makes and a workload reads | parsing YAML and JSON, walking a manifest's objects to their pod specs and reading a path, which are `extract/yaml`'s, `extract/json`'s, `core/workload`'s and `core`'s; decrypting, keys, sops and kubeseal; files, programs and the network |
| `internal/ext/openapi` | the openapi kind of plugin protocol 1: its path and selectors, the parse of a document or a file a `$ref` names in YAML or JSON, each version's rules, the resolution of a local `$ref` as a URI reference and a JSON Pointer, where the tools read a `$ref` apart and so refuse, the paths, operationIds and server URLs the selectors read, and each value's line in the file that writes it | errata's other packages but `wire`, `serve` and `core/lineend`; a remote `$ref`; files, programs and the network |
| `internal/ext/js-deps` | the js-deps kind of plugin protocol 1: its name, the catalogs of a `pnpm-workspace.yaml` and the checks pnpm makes of them, a `package.json` range `catalog:` resolved as pnpm resolves it against the nearest workspace file sent, the entries of a `bun.lock` and the shapes Bun reads, the imports of a `deno.json` or `deno.jsonc` and the specifiers of a `deno.lock` of versions 3 to 5, which values are literal, and each value's line | parsing JSON, JSONC and YAML and npm's reading of a range, which are the json, jsonc and yaml readers' and `core/npmrange`'s, but for a second walk of a workspace file's yaml.v3 nodes for the tags on its keys; running pnpm, Bun or Deno; files, programs and the network |
| `internal/ext/grafana` | the grafana kind of plugin protocol 1: its selectors, key and names, the parse of a provisioning file or a Helm values file with `yaml.v3` and of a dashboard with `encoding/json`, which strings of a provisioning file Grafana expands and what it keeps of each, the panels of a dashboard, its rows' and its legacy rows' among them, the datasource each panel and query names and its resolution through a variable the file decides, which values are literal, and each value's line | errata's other packages but `wire`, `serve`, `core/lineend` and `core/pathstep`; running Grafana; files, programs and the network |
| `internal/ext/hcl` | the hcl kind of plugin protocol 1: its path and the one way it is written, the parse of a file with `hclsyntax`, the walk of a path through blocks, attributes, objects and lists, which values are literal, and each value's line as errata counts it | errata's other packages but `wire`, `serve`, `core/lineend` and `core/pathstep`; evaluating an expression; files, programs and the network |
| `internal/ext/bazel` | the bazel kind of plugin protocol 1: its spec of a call, an arg and where, the parse of a file with buildtools' `build`, which `Parse` gives the devloop plugin for a Tiltfile, the checks of what Bazel refuses that buildtools reads, the calls that match and run once, which arguments are literal as Bazel reads them, a MODULE.bazel's includes, and each value's line as errata counts it | errata's other packages but `wire`, `serve`, `sent` and `core/lineend`; evaluating Starlark; files, programs and the network |
| `internal/ext/msbuild` | the msbuild kind of plugin protocol 3: its property and package fields, the searches for the files MSBuild reads beside a project without its naming them, the parse of a project, props or targets file with `encoding/xml`, the evaluation of each project's properties through its imports, `Directory.Build.props`, `Directory.Build.targets` and `Directory.Packages.props` in MSBuild's order, which conditions it decides, the items pass of package references and central versions, which values are literal, and each value's line as errata counts it | errata's other packages but `wire`, `serve` and `core/lineend`; running MSBuild, an SDK or NuGet; files, programs and the network |
| `internal/ext/aspnetcore` | the aspnetcore kind of plugin protocol 3: its spec, the searches for the environment's appsettings file and Properties/launchSettings.json, a JSON reader of System.Text.Json's rules with comments and trailing commas as the configuration and dotnet run take them, the flattening of a file into keys, the launch profile dotnet run applies and the variables it sets, the layers in ASP.NET Core's order, keys in OrdinalIgnoreCase, a connection string's parts, which values are literal, and each value's condition and line | errata's other packages but `wire`, `serve`, `sent`, `core/lineend` and `core/pathstep`; running .NET or dotnet run; user secrets, the environment and the command line; files, programs and the network |
| `internal/ext/editorconfig` | the editorconfig kind of plugin protocol 3: its spec, the search for `.editorconfig` from a path's directory up, the files up to `root = true` as editorconfig-core-c, -py and -js read them, their globs, the keys the cores derive, what the cores read differently and so refuse, and the value's line | errata's other packages but `wire` and `serve`; files, programs and the network |
| `internal/ext/makefile` | the make kind of plugin protocol 3: its spec and dialects, the searches for the default makefile names and the listed includes, logical lines, comments and continuations as GNU make 4.4's `read.c` reads them and as BSD make does, assignments, `define`, conditionals, includes and rules, the expansion of references and the functions it computes, `$(if ...)`, `$(or ...)` and `$(and ...)` expanded as far as make expands them, which values the shell, `eval` or the environment can change and so are not literal, the command line and `-e` being out of scope, and each value's line | errata's other packages but `wire` and `serve`; running make or a shell; files, programs and the network |
| `internal/ext/xcconfig` | the xcconfig kind of plugin protocol 3: its spec, the search for the files its includes names, the lines of an xcconfig as Swift Build's `MacroConfigFileParser` reads them and what it reports an error at, where Xcode looks for an include and which includes errata cannot show there or not there, the conditions of an assignment matched against the entry's SDK, configuration and architecture, `$(inherited)` and references evaluated as Swift Build's evaluation scope does, which values are not literal, the bounds of a load and an evaluation, and each value's line | errata's other packages but `wire`, `serve`, `sent` and `core/lineend`; Xcode and Swift Build; files, programs and the network |
| `internal/ext/codeowners` | the codeowners kind of plugin protocol 3: its spec, the search for CODEOWNERS where each forge looks, GitLab's sections, entries, exclusions and owner references as its parser reads them, Ruby's `File.fnmatch` ported, GitHub's rules as its documentation states them, the lines it leaves open and so refuses, and each owner's line | errata's other packages but `wire` and `serve`; files, programs and the network |
| `internal/ext/gemspec` | the gemspec kind of plugin protocol 1: its two fields, a lexer of Ruby's tokens, the block of `Gem::Specification.new` and the calls on its parameter, which assignments are literal, RubyGems 3.6.7's writers, version and requirement grammar, and each value's line as errata counts it | errata's other packages but `wire`, `serve` and `core/lineend`; running or evaluating Ruby; files, programs and the network |
| `internal/ext/cfn` | the cfn kind of plugin protocol 1: its selectors, key and names, the parse of a template or buildspec in YAML or JSON and of a parameter file, which values are literal, SAM's `Globals` merge, the `Ref` and `Fn::FindInMap` it resolves from the template and its parameter files, the names its functions use and declare, and each value's line as errata counts it | errata's other packages but `wire`, `serve`, `core/lineend` and `core/pathstep`; deploying or calling AWS; files, programs and the network |
| `internal/ext/maven` | the maven kind of plugin protocol 1: its path and context, the POM as Maven 3.9's reader reads it, the parent chain by relativePath, inheritance, `${...}` interpolation with maven.config's properties, dependencyManagement with its BOM imports, pluginManagement, which values a profile or the machine can change, and each value's line as errata counts it | errata's other packages but `wire`, `serve`, `core/lineend` and `core/xmlparse`; running Maven or reading a repository; files, programs and the network |
| `internal/ext/gradle` | the gradle kind of plugin protocol 8: its path and where, the searches for the settings scripts, `gradle.properties`, the catalog and the build scripts up to the root and for a `buildSrc` directory, the allowlist of statement shapes, lexed with `core/groovylex` and `core/kotlinlex`, the tables of Gradle 9.9.4's core plugins and of the names its own objects hold, generated by `testdata/oracle/core.sh`, the selection of assignments, dependencies, plugins, ext and properties over `core/gradlescan`'s declarations, the resolution of catalog, property and ext references as Gradle 9 reads them in each scope, the parse of a version catalog with go-toml's parser, which values are literal, and each value's line as errata counts it | errata's other packages but `wire`, `serve`, `sent`, `core/lineend`, `core/pathstep`, `core/gradlescan`, `core/groovylex`, `core/kotlinlex` and `core/propparse`; running Gradle; files, programs and the network |
| `internal/ext/dotenv` | the dotenv kind of plugin protocol 1: its spec and dialects, the read of a file as node's dotenv, dotenv-expand, Vite, python-dotenv and ruby's dotenv read it at the releases it pins, which values are literal, the bound on expansion, and each value's line as errata counts it | errata's other packages but `wire`, `serve` and `core/lineend`; reading the environment; running a command; files, programs and the network |
| `internal/ext/python-deps` | the python-deps kind of plugin protocol 1: its one field, the table of files it reads by base name, Pipenv's reading of a Pipfile and its lock, conda's and rattler's of a match spec, a conda environment file and pixi's manifest and lock, PDM's of its lock and setuptools' of setup.cfg, which values are literal, and the checks each tool makes before it reads an entry; it parses with the toml, json, yaml and ini kinds' readers and `core`'s nodes and reads a requirement with `core/pep508` | errata's other packages; running a tool; files, programs and the network |
| `internal/ext/python-tool` | the python-tool kind of plugin protocol 1: its fields and the one way a spec is written, the table of tools with the files each looks for, in its order, and how it reads them, the search from a directory up to the root, ruff's extend and pyright's extends, the parse of TOML with go-toml's parser, of INI as configparser and iniconfig read it and of JSON with comments, which values are literal, and each value's line as errata counts it | errata's other packages but `wire`, `serve` and `core/lineend`; running a tool; files, programs and the network |
| `internal/ext/tool-config` | the tool-config kind of plugin protocol 3: its spec, the table of golangci-lint, rustfmt, Clippy, Cargo, RuboCop, PHPStan and PHPUnit with the names each searches for, in its order, and how each layers its files (golangci-lint's two layouts, Cargo's merge up the tree, RuboCop's inherit_from, PHPStan's includes), the parse of YAML with yaml.v3, of TOML with go-toml's parser, of NEON with a reader of its own and of PHPUnit's XML with `encoding/xml`, which values are literal, and each value's line as errata counts it | errata's other packages but `wire`, `serve`, `sent` and `core/lineend`; running a tool; files, programs and the network |
| `internal/ext/proto` | the proto kind of plugin protocol 1: its path and the one way it is written, a lexer that reads a file as protoc's tokenizer does, the parse with emicklei/proto, the model read from both and checked against each other, the numbers and names protoc refuses, which values are literal, and each value's line as errata counts it | errata's other packages but `wire`, `serve` and `core/lineend`; an imported file; files, programs and the network |
| `internal/ext/cmake` | the cmake kind of plugin protocol 1: its command, argument and name, or preset and field, a lexer of CMake's command invocations with quoted, unquoted and bracket arguments and comments, the model of the commands and forms whose calls the walk follows, with the reason for each, which ends the reading at any other call and makes every value of a file not literal at a call either CMake may refuse, a walk of the file that resolves `${NAME}` from a literal `set()` before it and tracks blocks, `return()`, the policy version and definitions, which values are literal, and each value's line as errata counts it; and a configure preset of the presets files a request carries, read with encoding/json's tokens and resolved through `inherits` as `cmake --preset` resolves it | errata's other packages but `wire`, `serve` and `core/lineend`; running CMake; included files and subdirectories; files, programs and the network |
| `internal/ext/meson` | the meson kind of plugin protocol 1: its call, argument and name, a lexer and a recursive descent parser of Meson's grammar after its `mparser.py`, which calls stand under `if`, `foreach`, `?:`, `and`, `or` or after `subdir_done()`, the model of options files and the `meson.build` a request carries beside one, outside which no option value is literal, the setups both Mesons refuse, which values are literal, and each value's line as errata counts it | errata's other packages but `wire`, `serve` and `core/lineend`; running Meson; subdirectories; files, programs and the network |
| `internal/ext/qmake` | the qmake kind of plugin protocol 1: its variable, a lexer of a project file's logical lines, comments and continued lines, and a walk of its statements in qmake's order, the `.pri` files `include()` names read in place from the request, with each operator, references to a known list, scopes, whose elements are only maybe, and the statements it does not follow, which make every element before them not literal, and each element's line as errata counts it | errata's other packages but `wire`, `serve`, `sent` and `core/lineend`; running qmake; mkspecs, features and `.qmake.conf`; files, programs and the network |
| `internal/ext/terraform` | the terraform kind of plugin protocol 3: its spec and searches, which files of a directory make up the root module for Terraform and for OpenTofu, the primary files appended and the override files merged as Terraform's `configs.Module` does, the lock file's providers, required_providers and the addresses that match, a variable's value through its default and the tfvars layers in Terraform's order with its type's conversion, the bounds of a JSON file, which values are literal, and each value's line as errata counts it | errata's other packages but `wire`, `serve`, `sent`, `core/lineend` and `ext/hcl`, whose `Parse` it parses the native syntax with; running Terraform or OpenTofu, reading the environment's `TF_VAR_` variables, following a module's source; files, programs and the network |
| `internal/ext/azure-pipelines` | the azure-pipelines kind of plugin protocol 3: its spec, key grammar and searches, the parse of a pipeline and its templates with `yaml.v3`, the three shapes of a pipeline, template insertion and extends, variable levels, groups and the matrix, the three expression syntaxes, which values are literal, and each value's line as errata counts it | errata's other packages but `wire`, `serve`, `sent`, `core/lineend` and `core/pathstep`; running a pipeline or reading Azure DevOps; files, programs and the network |
| `internal/ext/webserver` | the webserver kind of plugin protocol 3: its spec, path grammar and searches, one tree of directives and the selection over it, ports of nginx's `ngx_conf_read_token` and include handling and of lua-nginx-module's lexer of a `*_by_lua_block`, Caddy's caddyfile lexer and parser with snippets, imports and placeholders, and HAProxy's `parse_line`, sections, `.if` blocks and defaults inheritance, which values are literal, and each value's line as errata counts it | errata's other packages but `wire`, `serve`, `sent`, `core/lineend` and `core/pathstep`; running nginx, Caddy or HAProxy; files, programs and the network |
| `internal/ext/po` | the po kind of plugin protocol 1: its spec, a lexer and a grammar that follow GNU gettext 0.23.1's msgfmt, the header's charset and fields, and the values of a message, a header field or a record of every entry | errata's other packages but `wire` and `serve`; files, programs and the network |
| `internal/ext/psd1` | the psd1 kind of plugin protocol 1: its path and the one way it is written, a reader of the data subset of PowerShell's restricted language (hashtables, arrays, strings of each quoting, numbers, `$true`, `$false` and `$null`), what PowerShell refuses or computes there, the module specifications of `as: module`, and each value's line as errata counts it | errata's other packages but `wire`, `serve`, `core/lineend` and `core/pathstep`; running PowerShell; files, programs and the network |
| `internal/ext/jsonnet` | the jsonnet kind of plugin protocol 7: its spec and searches, the importer of the files errata sent in the jsonnet command's order, the guard every file passes before it evaluates, the lazy selection through go-jsonnet, the walk of the syntax that places each value, and the bounds of an evaluation | errata's other packages but `wire`, `serve`, `sent`, `core/lineend` and `ext/evaltree`; go-jsonnet's file importer, native functions and the network |
| `internal/ext/cue` | the cue kind of plugin protocol 7: its spec and searches, the file system of the files errata sent that answers only what errata looked at, the registry that refuses every module, the guard of `@extern`, `@embed`, `@if` and `@tag`, the lazy selection through cuelang.org/go, the placing of each value at its literal or its field, and the bounds of an evaluation | errata's other packages but `wire`, `serve`, `sent`, `core/lineend` and `ext/evaltree`; a registry, the embed injection, tool tasks, the machine's files and the network |
| `internal/ext/turtle` | the turtle kind of plugin protocol 1: its spec, a parser of RDF 1.1 Turtle and N-Triples written here, RFC 3986's resolution of relative IRIs, the expansion of the rule's names with each file's prefixes, the triples a spec selects, the namespaces a file binds a prefix to, which relative IRIs make a read unknown, and each value's line as errata counts it | errata's other packages but `wire`, `serve` and `core/lineend`; files, programs and the network |
| `internal/ext/jvm` | the jvm kind of plugin protocol 3: its spec and searches, Spring Boot's file order, documents, profile activation and expressions, includes and groups, relaxed names and placeholders, SnakeYAML's YAML 1.1 typing and Java's number text, Logback's and Log4j's configurations in each format with their variables, which values are literal, and the Java oracle under `testdata/oracle` its corpora come from | errata's other packages but `wire`, `serve`, `sent`, `core`, `core/xmlparse` and the `json`, `properties` and `yaml` readers; running Java; files, programs and the network |
| `internal/ext/rego` | the rego kind of plugin protocol 1: its spec, the modules of `.rego` files and of the Gatekeeper ConstraintTemplates of YAML files, each parsed by OPA's parser in Rego v1 or v0 and compiled together by OPA's compiler, the rule a spec names across files by package, the constant value of each definition and whether the rule's definitions together are literal, the bounds on nesting and on METADATA aliases, and each value's line as errata counts it | errata's other packages but `wire`, `serve` and `core/lineend`; OPA's evaluator, built in functions, files, programs and the network |
| `internal/ext/nix` | the nix kind of plugin protocol 1: its path and let fields, a lexer and a parser of Nix's grammar after Nix 2.36's `lexer.l` and `parser.y`, the attribute path merges, duplicates and unbound variables its parser refuses, the indentation it cuts from an indented string, the flake shape `nix flake` refuses, which values are literal, and each value's line as errata counts it | errata's other packages but `wire`, `serve` and `core/lineend`; running or evaluating Nix; imports, fetches and `flake.lock`, which the json kind reads; files, programs and the network |
| `internal/ext/devloop` | the devloop kind of plugin protocol 1: its spec of a tool, profiles and a key, a call or a list; the profile rules of Skaffold and DevSpace, Skaffold's patches, the effective configuration they leave and which of its values are not literal; a Tiltfile's literal arguments by Tilt's signatures, its loads and includes, and the checks of what Starlark refuses that buildtools reads | the YAML parse and path reading, which are the yaml reader's and `core`'s; the Starlark parse, which is `ext/bazel`'s; running a tool or Starlark; files, programs and the network |
| `internal/ext/evaltree` | what the evaluator plugins share: the path grammar of steps and the filter `[?@.f == literal]`, which compares by type, the selection over a tree an evaluator gives node by node, and the imports field's check, searches and look up | errata's other packages but `wire`, `sent` and `core/pathstep`; evaluating anything |
| `internal/ext/prometheus` | the prometheus and alertmanager kinds of plugin protocol 1, prometheus of 5 too, in which it reads a render: their selectors, key and names, the parse of a configuration, a rule file or a manifest with `yaml.v3`, which values are literal and which are templates, a job's scrape interval and timeout from `global`, the rule groups of a rule file and of a `PrometheusRule`, Alertmanager's route tree, its matchers and what a route inherits, and each value's line as errata counts it | errata's other packages but `wire`, `serve`, `core/lineend` and `core/pathstep`; running Prometheus, Alertmanager or PromQL; files, programs and the network |
| `internal/ext/alertmanager` | the alertmanager plugin's release, which its release sets, and its `Main`, which answers through `internal/ext/prometheus` at that release | the kind itself, which is `internal/ext/prometheus`'s |
| `internal/ext/dockerbuild` | the dockerbuild kind of plugin protocol 3: its spec and the searches of a Dockerfile's ignore file; a buildx bake file's HCL and JSON read into one definition, its variables' defaults converted and interpolated, and its targets resolved through inherits and merged as bake merges them; a Dockerfile's parser directives as BuildKit reads them; a .dockerignore's patterns, and the paths a COPY reads that BuildKit's walk of the context leaves out | parsing HCL, JSON or a Dockerfile's instructions, which `ext/hcl`, `extract/json` and `extract/dockerfile` do; running docker or buildx; files, programs and the network |
| `internal/ext/taskrunner` | the taskrunner kind of plugin protocol 1: its spec, the lexers and parsers of just 1.43.1 and ninja 1.13.2, ported, the checks just's analyzer and resolvers and ninja's parser make before they run, which value each tool keeps for a variable, a recipe's parameter, a setting, a task or a build edge, go-task 3.45.5's order of vars and env across included Taskfiles, which values are literal, and each value's line as errata counts it | parsing YAML, which is `extract/yaml`'s; running just, go-task or ninja; files, programs and the network |
| `internal/ext/helmfile` | the helmfile kind of plugin protocol 1: its spec, its parts, documents and bases merged as Helmfile 1.9 merges them, release templates inherited as Helmfile inherits them, the kube context each release takes, a `.gotmpl` state's skeleton read through `text/template/parse`, which values are literal, and each value's line | parsing YAML, which is `extract/yaml`'s; Helmfile's checks of one state file, which are `core/helmfilestate`'s; rendering a template or running Helmfile; files, programs and the network |
| `internal/ext/rust-framework` | the rust-framework kind of plugin protocol 3: its spec and searches, the file Rocket 0.5.4, Tauri 2 and Trunk 0.22.3 each take, figment's merge of Rocket's profiles, Tauri's JSON merge patch of a platform's file, Trunk's moves of its deprecated settings, the aliases its model declares and the type it reads each setting as, which values are literal, and each value's file and line | parsing TOML, JSON, JSON5 and YAML, which are `extract/toml`'s, `extract/json`'s, `extract/jsonc`'s and `extract/yaml`'s; running a framework; files, programs and the network |
| `internal/ext/ansible` | the ansible kind of plugin protocol 3: its spec and searches, an inventory's groups and hosts as ansible-core 2.21's ini and yaml plugins build them, the levels of its variable precedence errata reads and their order, the vars files Ansible picks by name, which values are literal as PyYAML and `literal_eval` read them, the `ansible.cfg` settings that make an entry unknown, and a requirements file as ansible-galaxy reads it | parsing INI or YAML, which is `extract/ini`'s and `extract/yaml`'s |
| `internal/ext/python-framework` | the python-framework kind of plugin protocol 7: its spec, a module's star imports resolved in import order among the request's files, the class order Python looks a member up in, the environment reads whose default it gives under a condition, the writes a Flask or Celery app makes into its config, the setting names and properties of Celery 5.7.0, the fields, config and env files of pydantic-settings 2.16.4, the settings Django 6.1.4 refuses, which values are literal, and each value's line as errata counts it | parsing Python's literals, which is `core/litparse`'s; reading a dotenv file, which is `ext/dotenv`'s; running Python or any framework; files, programs and the network |
| `internal/plugin/wire` | the messages of plugin protocols 1 and 2 and their strict decoding, and the checks of an entry's label and a search's paths, which errata and `serve` both apply | errata's other packages: it imports only the standard library and `check/acted`, so a plugin can import it |
| `internal/check/acted` | the one set of runes errata refuses where a terminal or a viewer would act on them: C0 and C1 controls, direction controls, the line and paragraph separators; `check` hands it on as `ActedOn`, and it is kept apart so `wire`, and so every plugin, refuses a label by it without linking `check` | everything else: it imports only `unicode` |
| `internal/plugin/sent` | the index of the files errata sent in one request: each file by its clean name, the refusal of a path that starts at / or of two that clean to one name, the clean name of a path relative to a file and its refusal when it leaves the repository, a lookup in any case, the directories of an upward walk, and the errors of a path outside the repository and of one not sent | what a plugin makes of a file not sent; which files errata sends; providers; errata's other packages but `wire` |
| `internal/plugin/serve` | the server half of every extractor plugin: the request loop, the dispatch of describe, build and extract, the choice of a protocol version and the refusal of a request in another, the versions it answers (1, 3 and 5), each entry of a build in order, the count of values across an extract's files and the plugin's own deadline | each kind's spec, description and read, which the plugin hands it; providers; errata's other packages but `wire` |
| `internal/program` | starting a program and waiting for it: argv, working directory, environment, stdin, timeout, a bound on each output stream, the kill of the process group | what its exit or its output means; checks, config, output |
| `internal/program/pipewait` | starting an `exec.Cmd` with pipes of its own and waiting for it and for its output's end; whether a process still holds an output open once the program has exited, which it asks the kernel; the error a run ends with | timeouts, bounds and process groups, which are its callers'; errata's other packages: it imports only the standard library and `golang.org/x/sys`, so the bare metal plugin can import it |
| `internal/rule` | evaluating a rule: run its extractors, compare their values or evaluate its assert, fail closed; the CEL environment, the assert helpers, the embedded time zone database and the limits | how an extractor reads a file, config, output |
| `internal/semver` | versions and ranges as npm, Cargo, PEP 440, Go modules, RubyGems, dpkg and rpm write them: their order, precision, satisfaction and overlap, for agree's `compare: semver` and the assert helpers alike | files, rules, CEL |
| `internal/imageref` | a container image reference's parts as docker and containerd read them, parsed with github.com/distribution/reference: registry, repository, tag and digest, with Docker Hub's docker.io, library/ and latest filled in; and when references name one image, for agree's `compare: image` and the assert helper `image_ref()` alike | files, rules, CEL |
| `internal/minimatch` | a port of minimatch, the glob matcher Renovate reads a file pattern with, its quirks included, under bounds on brace expansion, nodes, regex source and steps; `rule`'s Renovate helpers match with it | files, rules, CEL |
| `internal/repourl` | a git repository's URL as Argo CD compares repositories, in lower case and without scheme, user, port, a trailing / and `.git`, so `live`, against the checked commit's remotes, the `gitops` reader, against the remotes for a values file's source, and the Kubernetes plugin's read, between an Application's records, compare a repository the same way | errata's other packages; files, programs and the network |
| `internal/extract` | the kinds of extractor a rule names: the list of kinds, each a reader's `core.Kind` with its `Build`, and the `Spec` a rule's entry decodes into, which finds its kind by key and dispatches `Build`, `Place`, `Resolved` and `Describe` to it | how any kind reads a file; rules, config, output |
| `internal/extract/core` | what every reader shares: the source held inside the repository and to its size cap, the walk of the repository and the directories it passes over, the limits on nodes, values, depth and bytes, the tree and the path grammar with its filters, the line index, quoting, the clocked regex search, the entry extractor and work meter of the INI, properties and env file readers, the files git's index tracks, read without git, and the parse of a manifest under its node limit, which package_version and dependency share | any one format |
| `internal/extract/core/gitindex` | git's index, the list of files a clone holds (ADR [0008](adr/0008-an-extractor-reads-a-file-set-from-git-and-cel-groups-by-file.md)), reachable only through `Index`'s methods, whose every list leaves out the fixtures of witnesses; and the tags on HEAD, read from the refs and objects git writes, which `package_version`'s `tag` reads through core; and the url of each remote, read from git's config, which the `gitops` reader's `value_files` reads through core | any reader |
| `internal/extract/core/clip` | cutting file text or a path for a message, kept apart so `gitindex`, which `core` imports, quotes as `core` does | everything else |
| `internal/extract/core/lineend` | the one rule of where a line ends, at a LF, a CRLF or a lone CR, by which every reader numbers its lines and folds its text; `core` hands it on as `LineCursor`, `LineIndex`, `LineOf`, `LastLine`, `LineStart`, `NextLine` and `LineFeeds`, and it is kept apart so `extracttest`, which `core`'s own tests import, counts lines by it too | everything else |
| `internal/extract/core/pep508` | the parts of a PEP 508 requirement that say which versions it takes, its name, URL and version specifier, the name as PEP 503 folds it, and where pip's comments and options start on a requirements line; the dependency kind and the python-deps plugin read with it, and it imports only the standard library, so that a plugin can link it | the marker after a `;`; a version's meaning, which `semver` holds |
| `internal/extract/core/pathstep` | the step grammar by which the cfn, prometheus and hcl plugins read a key or a path, each with its own names and words, the one way to write one, and which characters a path holds, the rule `core`'s own paths refuse by too; kept apart so that a plugin can link it | everything else; `core`'s own grammar of `$`, filters and RFC 9535 escapes |
| `internal/extract/core/npmrange` | how npm reads a range in a `package.json`: the sections that name one, an alias `npm:<name>@<range>`, and a range npm reads from elsewhere, which is not literal; the dependency reader's, kept apart so that the js-deps plugin can link it | reading a file; any one reader's files |
| `internal/extract/yaml`, `internal/extract/json`, `internal/extract/toml` | one reader each that parses its format into core's tree, for core's path to select from; the yaml reader marks a scalar under a tag it does not know, such as `!Ref`, or below a node under one, not literal, but for the tags the calling reader names as its own (compose's `!override`, gitlab-ci's `!reference`), and hands a reader the tag the file wrote on each node | each other |
| `internal/extract/jsonc` | the jsonc and json5 kinds: a parse of its own of JSONC and of JSON5 into core's tree, each kind reading every file in its own dialect | the other readers; which tool reads which file |
| `internal/extract/regex` | the regex extractor, which is core's search over the file | the other readers |
| `internal/extract/text` | Markdown prose, searched with core's search | the other readers |
| `internal/extract/comment` | the comments of a source file, found with the lexer table and searched with core's search | the other readers |
| `internal/extract/literal` | the literal data of a file written in a programming language, read through core/litparse's parse and selected with core's path | the other readers; every language's evaluation |
| `internal/extract/code` | the value of one name a source file declares: a Go file's package level const or var, read with go/parser and evaluated with go/constant as the compiler evaluates a constant, and any other language's module level names and class members through core/litparse, with what the program computes marked not literal and a const: that names no constant refused | the other readers; compiling or running the program, and every file of a package but the one it reads |
| `internal/extract/core/litparse` | the parse of literal data the literal, code and dependency readers share: the statements at a file's top parsed into core's tree with one grammar, spelt by the lexer table's row, and whatever the file computes marked not literal (ADR [0002](adr/0002-errata-reads-configuration-and-never-runs-it.md)), and for the code reader the members of each class and which names a constant word declares | any one reader; every language's evaluation |
| `internal/extract/core/lexer` | the lexer table, one row per language with its comment delimiters, its string literal forms and heredocs and how each decodes, and for the literal and code readers its syntax of literal data and of classes; and the walk that finds a file's comments and strings in one pass | any one reader |
| `internal/extract/markdown` | a Markdown file's comments, sections under a heading path, fenced code blocks and table cells | the other readers |
| `internal/extract/rst` | a reStructuredText file's comments, sections under a heading path, literal and code blocks and table cells, from a parse of its own | the other readers |
| `internal/extract/core/markup` | what every reader of a document markup shares: the fields a rule writes to pick a comment, section, code block or table cell, their checks, the heading path and the headings it names, and the values a target's pieces give | any one markup |
| `internal/extract/html` | an HTML file's comments, sections under a heading path, pre blocks and table cells | the other readers |
| `internal/extract/asciidoc` | an AsciiDoc file's comments, sections under a heading path, listing, literal and source blocks and table cells, from a parse of its own | the other readers |
| `internal/extract/marker` | the values the markers in the files git tracks tag for one rule, and the markers no rule reads | the other readers |
| `internal/extract/core/htmlparse` | the HTML parse the html, text and markdown readers share: golang.org/x/net/html's tokenizer with each token's offsets from its raw bytes, under a token limit, leaving out what a browser does not show | any one reader |
| `internal/extract/core/gomod` | the go.mod and go.work parse the tool_version and dependency readers share: golang.org/x/mod/modfile, the go command's parser, under a limit on the lines and tokens a file can hold, with each module version kept as the file writes it and a panic in modfile turned into a refusal | any one reader |
| `internal/extract/core/workload` | the objects of a manifest file, its documents and the items of its `List`s, which file name parses as JSON, the parse of its bytes with the parsers a reader hands it (`Parse`), and which values a template file computes (`MarkTemplated`); the walk from a Kubernetes object in core's tree to its pod spec, where each built in workload kind puts it and under `spec.template` for any other, and to its containers, init containers and ephemeral containers by name, each with its line; which text the kubelet changes when it expands `$(NAME)` and `$$`; and the origin a container's value names, its object and its name (`Origin`), which the k8s-env and k8s readers write alike | any one reader; files, and the cluster the objects describe |
| `internal/extract/core/xmlparse` | the XML parse the xml reader, the dependency reader and the maven plugin share: encoding/xml's raw tokens built into a flat tree of elements, attributes and text nodes, each at its line, namespace well formed, with no entity a DTD declares, under a node limit and a depth limit | any one reader; core, so that a plugin can link it |
| `internal/extract/core/groovylex` | the Groovy lexer the jenkins reader and the Gradle readers share: names, numbers, operators, line ends and every string form with the code of its `${ }`, comments left out, in Groovy 2.4's dialect for Jenkins and Groovy 4's for Gradle 9, under a depth limit and a budget | any statement; core, so that a plugin can link it |
| `internal/extract/core/kotlinlex` | the Kotlin lexer of the Gradle readers, of groovylex's shape for Kotlin 2.2: names, numbers, characters, operators, line ends and both string forms with their templates and a multi-dollar prefix, comments left out, under a depth limit and a budget | any statement; core, so that a plugin can link it |
| `internal/extract/core/gradlescan` | one scan of a Gradle build script in either DSL, read with `core/groovylex` in Groovy 4's dialect or `core/kotlinlex`: assignments and Groovy command calls, `plugins {}`, the coordinates of `dependencies {}`, ext and extra, and the references a value makes to the catalog, a project property or a name, each declaration on its path of blocks and marked when it may run other than once | anything the script computes; core, so that a plugin can link it |
| `internal/extract/core/helmfilestate` | what Helmfile 1.9 refuses in one state file alone, for the helmfile plugin and the dependency kind's helmfile rows: its checks of the order of the top keys, its strict decode of each document into its own types (`schema.go`, generated from Helmfile's source), the order in which it gives a release a kube context, and its refusal of two releases of one name, namespace and kube context | how a reader finds a release's fields, through templates, bases and `.gotmpl` parts; files, Helmfile and the network |
| `internal/extract/core/propparse` | the parse of a Java .properties file as `Properties.load` reads it, each key and value with its line and whether it holds a byte above 0x7F, under a budget, which the properties reader and the gradle plugin share | which encoding a loader reads and what to vouch for, which are its callers'; core, so that a plugin can link it |
| `internal/extract/core/helmvalues` | the container images a Helm chart's values name, as `helm create` and the Bitnami charts write them: a string under a key named `image` or ending in `Image`, and a mapping holding a `repository` joined with its `registry`, `tag` and `digest`, each at its line with its path of keys; what the chart's template computes or the charts render two ways, a missing tag, a digest, a key the shapes do not know, a part Helm's YAML 1.1 reads as other text, a `{{` and every image of a tree that sets `global.imageRegistry`, marked not literal; and the `helm-values` reader of a values file the image kind asks | any one reader; the chart's templates, Helm and the registries |
| `internal/extract/core/yaml11` | what a loader that reads YAML with sigs.k8s.io/yaml, as Helm, kubectl and kustomize do, makes of a plain scalar, asked of that library itself: whether it keeps the text as a value printed or as a string field, whether a file's first document is empty, and the first plain key it renames | any one reader; errata's own YAML tree, and the files |
| `internal/extract/core/gitopsres` | where each GitOps kind of Argo CD (`Application`, `ApplicationSet`, `AppProject`) and Flux (`GitRepository`, `OCIRepository`, `HelmRepository`, `HelmChart`, `HelmRelease`, `Kustomization`) writes its source, revision, chart and version, path, destination, namespace, sync options and interval, each kind told by its API group; an `Application`'s values files, each placed in its source's repository as Argo CD's repo server resolves it; an `ApplicationSet`'s placeholders filled from its list generators' elements, and marked not literal where another generator fills them; the charts each resource names with their versions, which the dependency extractor reads; which text a template or Flux's substitution computes; and whether Flux substitutes in a repository at all, a scan once a run of the YAML files git tracks for a Flux `Kustomization` whose `postBuild` substitutes (`Substitutes`), with the objects that turn it off | any one reader; files, the tools, and the repositories a source names |
| `internal/extract/core/mdparse` | the Markdown parse the text and markdown readers share: goldmark's CommonMark, with GitHub's tables on request, under a guard on its time, nodes and continuations, and the prose that maps text built from the file back to its lines | any one reader |
| `internal/extract/xml` | XML, with an XPath 1.0 subset of its own | the other readers |
| `internal/extract/ini`, `internal/extract/properties` | one reader each of entries for core's entry extractor: INI in the plain, git, ansible, tox, php and systemd dialects (the last with Podman's grammar for a Quadlet file), and Java properties; `ini` also reads fail2ban's configuration, its files in fail2ban's order with `[DEFAULT]`, `%(name)s` and `[INCLUDES]` resolved into one value, and declares the `systemd` kind, a unit read in the systemd dialect with its drop-ins and its `Environment=` split into variables, and its environment files | each other |
| `internal/extract/envfile` | dotenv files as docker compose reads them, a reader of entries for core's entry extractor, with compose's substitutions resolved from the keys set before | the other readers |
| `internal/extract/shell` | the assignments and defaults of a variable in a shell script, parsed with mvdan.cc/sh/v3 under a guard on the depth of its stack, and the values the shell computes marked not literal | the other readers |
| `internal/extract/jenkins` | the value of an environment variable that a stage of a declarative Jenkinsfile sees, read with `core/groovylex` in Groovy 2.4's dialect, and the values Groovy computes marked not literal | the other readers; Groovy's evaluation |
| `internal/extract/k8senv` | the value one environment variable has in each container, init container and ephemeral container of the Kubernetes workloads a manifest holds: the last `env:` entry of the name, else each `envFrom` source whose prefix starts it, through `core/workload`'s walk, across YAML documents, a JSON object and `List` items; what the API server refuses as a string, YAML 1.1's `yes` and `off` among it, refused; and a value from `valueFrom`, `envFrom` or the kubelet's `$(NAME)` expansion marked not literal | the other readers, whose parsers it gets from the facade; the ConfigMaps, Secrets and cluster the values come from |
| `internal/extract/toolversion` | the files that pin a tool's version, read by their names: its own line reader, core/gomod's go.mod parse (golang.org/x/mod/modfile), and the JSON and TOML parsers the facade hands it for the manifests and rust-toolchain.toml | the other readers, whose parsers it gets from the facade |
| `internal/extract/packageversion` | the version a package gives itself in each of its manifests (package.json, pyproject.toml, Cargo.toml, a VERSION file), read by the file's name, with the versions the build computes marked not literal | the other readers, whose parsers it gets from the facade |
| `internal/extract/gitlabci` | the value one job of a GitLab CI file sees: local includes, extends, `!reference`, defaults and the variable precedence, read with the YAML parser the facade hands it; and every job's image and services, for the image kind | the other readers, whose parser it gets from the facade; the network |
| `internal/extract/githubactions` | the value one step or job of a GitHub Actions workflow sees: env: precedence, the matrix's jobs, and the values only GitHub evaluates marked or unknown, read with the YAML parser the facade hands it; and every job's container and services, for the image kind | the other readers, whose parser it gets from the facade; the network |
| `internal/extract/dependency` | one package's version in every manifest and lockfile a rule lists (Go, npm, pnpm, Yarn, Python, Cargo, Bundler, Composer, Maven, Helm, vcpkg, Conan), each file read by the reader its base name chooses, a pom.xml's parents read from the repository for their dependencies, each value marked a range or a resolved version in its origin, and a range rewritten as its tool reads it; a go.mod's module path, go.mod and go.work read through core/gomod's parse; the Gemfile read through core's lexer table; a Helmfile state's release versions, the file held to Helmfile's checks of one state through core/helmfilestate; a conanfile.py's class attributes through core/litparse's parse; and any other YAML file for the chart versions of its Argo CD and Flux resources, through core/gitopsres | the other readers, whose parsers it gets from the facade, and any registry or package manager |
| `internal/extract/etc` | the keyword and value family of Unix configuration files (sshd, ssh, sysctl, resolv, limits, logrotate, nsswitch, modprobe, chrony, ntp) and apt's scoped apt.conf, each read in its tool's dialect, with the files a file includes inside the repository and the drop-ins of a directory read in the tool's order, each value's block as its condition, and OpenSSH's Match and Host blocks decided for one connection | the other readers; the host the files configure |
| `internal/extract/sudoers` | sudoers and the drop-ins of sudoers.d, read as sudo reads them: Defaults settings with their scopes as conditions, and the commands user specifications grant one user list entry as records, with the four kinds of alias resolved and `#include`, `@include`, `#includedir` and `@includedir` followed inside the repository in sudo's order | the other readers; the host's users, groups and host name |
| `internal/extract/table` | one column of the rows of a Unix field table (fstab, passwd, group, hosts, exports, crypttab), split into the columns its man page names as the table's tool splits a line, a row selected by the values its columns hold, a list column's items each one value, and a template's computed cells marked | the other readers; the host the tables configure, and what it resolves: a UUID or LABEL, a netgroup, an nss compat line |
| `internal/extract/udev` | udev rules files read as systemd-udevd reads them: rules joined over lines, match and assignment keys with the operators udev takes, the rules it drops, GOTO and LABEL, the files of rules.d directories in udev's order, and each value with its rule's match keys and the GOTOs before it as its condition | the other readers; the devices the rules apply to and the host's users and groups |
| `internal/extract/audit` | Linux audit rules read as auditctl -R reads a file, with the files of a rules.d merged first as augenrules merges them: getopt_long's reading of each line, the fields, syscalls and keys auditctl takes, -D, -W and -d applied, the kernel's refusals of a rule twice and of any change after -e 2, each watch, syscall rule and setting at its file and line | the other readers; the kernel the rules load into |
| `internal/extract/rsyslog` | rsyslog configs read as rsyslogd reads them: readConfFile's lines, legacy selector lines and actions, property filters, `$` directives, RainerScript's objects, statements and expressions with the parameters, functions and properties rsyslogd takes, `$IncludeConfig` and `include()` read in place in rsyslogd's order inside the repository, and each action, input and module load at its file and line with the filters, stops and calls before it as its condition, as written | the other readers; the host's environment and files a backtick reads, its users and groups, and the modules it installs |
| `internal/extract/k8s` | the objects of Kubernetes manifest files, YAML, JSON and `List` items, selected by apiVersion, kind, namespace and name, and through core/workload's walk a container, its ports and mounts, or a pod's volume by name, with what the kubelet expands, a template computes and Flux substitutes, through core/gitopsres's scan of the repository, marked not literal | the other readers, whose parsers it gets from the facade; Helm and Kustomize renders, which `internal/rendered` hands it, and the cluster |
| `internal/extract/gitops` | one field of the Argo CD and Flux resources of manifest files, YAML, JSON and `List` items, each object selected by its kind in its API group, namespace and name, through `core/gitopsres`, with each value's object and place as its origin, and a template's computed values marked not literal; an Application's values files as paths from the root when their source's `repoURL` names a remote of the repository, and not literal otherwise | the other readers, whose parsers it gets from the facade; the argocd and flux tools, the repositories and registries a source names, and the cluster |
| `internal/extract/dockerfile` | the values of one instruction of a Dockerfile, FROM, EXPOSE, LABEL, ENV or ARG, in every stage or in one, parsed with BuildKit's own parser and each word expanded with BuildKit's shell lexer against the ARG and ENV values before it, each value at the line its word is on, and the values only the build knows marked not literal | the other readers; the build, the base image and the build arguments |
| `internal/extract/kustomize` | the value `kustomize build` gives one field, worked out from a kustomization file and the kustomization files of its local `resources` and `components` in kustomize's accumulation order, inside the repository with a cycle refused, and from the ids of the objects their manifests hold, which a patch, a generator's merge and a `replicas` entry must match (ADR [0031](adr/0031-kustomize-reads-the-ids-of-the-objects-an-entry-must-match.md)): an image's `newName`, `newTag` or `digest`, the namespace, the name prefix, a ConfigMap generator's key from its literals and env files, or a `helmCharts` version, with a Helm range, a scalar YAML 1.1 retypes, a value a patch may change, a template's values and a `${name}` Flux substitutes marked not literal | the other readers, whose parser it gets from the facade; `kustomize build`, helm, remote resources and the cluster |
| `internal/extract/compose` | one service's value in a Docker Compose project's effective configuration, which compose-go builds from the main file, its overrides, extends, include, profiles and the `.env` files' variables, at the file and line that set it, which it reconstructs by loading each contributing file alone and walking that file's YAML; the files compose-go may open, each read and bounded first and handed to compose-go as a copy in a temporary directory, the only tree it opens files in (ADR [0022](adr/0022-the-compose-reader-hands-compose-go-a-copy-of-the-files-errata-read.md)) | the other readers, whose YAML parser it gets from the facade; the process's environment and any file outside the repository, which compose-go never sees |
| `internal/extract/launchsettings` | the value one environment variable has in each launch profile of a .NET project's `launchSettings.json`, as `dotnet run` of the .NET SDK 10 starts the application with it: the profile's `environmentVariables` by the name in its case, and `ASPNETCORE_URLS` from `applicationUrl`; a value of a profile `dotnet run` does not apply or with a `%NAME%` it expands marked not literal | the other readers, whose JSON parser it gets from the facade; `dotnet run` and the environment it starts from |
| `internal/extract/helm` | a path in what a Helm chart's files state, never rendered: its values, `values.yaml` with the values files a rule lists merged over it in Helm 4's order (the files of `-f` merged in turn, then coalesced over the chart's, with Helm's nulls), each value at the file and line that set it; its `Chart.yaml`; or its `Chart.lock`; with what Helm's YAML 1.1 reads otherwise, a template file computes, a parent's `global` overrides and a dependency's version range marked not literal, and a key YAML 1.1 renames and a subchart's own values refused | the other readers, whose YAML parser it gets from the facade; Helm, the chart's templates and its repositories |
| `internal/extract/env` | one variable across the files a rule lists: the reader each file's name or shebang chooses, a glob over git's tracked files, and each value's origin, its reader and its job, step or stage | the readers, which the facade hands it as functions |
| `internal/extract/image` | every container image reference across the files a rule lists: a glob over git's tracked files, every image reader a file's name chooses or the one `readers:` gives it, each value's origin starting with its reader's name, and the bounds on files, bytes and values | the readers, which the facade hands it as functions; the registries, and what a reference means, which `internal/imageref` reads |
| `internal/extract/filestat` | the `exists` and `size` kinds: whether a file is at a name, or at each path another extractor's values name, and how many bytes it holds, from core's `Stat`, without opening the file | the other readers |
| `internal/extract/extracttest`, `internal/extract/coretest` | what the extractors' tests share; only test files import them, and Gremlins and the `make cover` total leave them alone | any reader: `coretest` imports `core` alone, and `extracttest` nothing of errata's but `check` and `core/lineend`, since `core`'s own tests import it |
| `internal/provider` | the provider interface, capabilities, the reconciler facts a read reports of each object, scope gating and the gap it names, what a render reads and returns, where a reader's path stands to a pointer a provider marks (core/pathstep), the render a plugin entry names (`RenderSource`) and the interfaces of reading it | any concrete live system and how a plugin is run |
| `internal/rendered` | the rendered and applied kinds: the files an entry names read under errata's bounds, handed to a provider's `Render`, or to its `Predict`, after a render for an applied entry with a dir, and a path read in the objects with the `k8s` reader, each value at its object's file, and not literal where Flux substitutes it (core/gitopsres); a plugin entry's render (`CheckSource`), its objects as the files the plugin is sent and what is literal in them | rendering and predicting themselves, which the provider does; the plugin protocol |
| `internal/live` | the live kind: an entry's selector handed to a provider's read, a path read in the objects with the `k8s` reader, each value at its object's reply path, a provider not reached as `check.Unreached`, no object as an error, the reconciler model's verdict table over the facts the read reports, against the checked commit and the remotes git gives, with `pinned` each running container's digest against its manifest's pin, and with `orphans` each object an Argo CD Application tracks that the checked commit no longer holds, read only when the Application compared the checked commit; on a witness the reply its fixture records in place of the provider's, and on a record each reply handed to the run's recorder | reaching the system, which the provider does; the plugin protocol |
| `internal/report` | output formats: `text`, `junit` and `sarif` for a run, `text` and `json` for `errata list` | where the results came from |
| `internal/heapcap` | the heap watchdog that every package's tests link under the `mutation` tag only | errata's own code: only test files built with the tag import it |
| `internal/check` | the domain types: `Check`, `Rule`, `Extractor`, `Assertion`, `Value`, `Location`, `Extracted`, `Scope`, `Verdict`, `Result`, `Report`, and `ExtractorKind` with the `Description` and `Shape` it gives of what an extractor returns | every other package but `check/acted` |

`scripts/casecover`, `scripts/slowtests`, `scripts/clidoc`, `scripts/loccensus`, `scripts/crap`
and `scripts/weakened` are tools of the build, run by `make mutation`, `make slow`,
`make cli-doc`, `make loc`, `make cover` and `ci/gate.sh`; errata's binary does not import them,
and the graphs leave them out.

## The seams

Four seams carry the design:

1. **`engine.Runner`.** The engine calls a function to run a check. Production passes
   `engine.Dispatch`, which sends a program check to `protocol.Run`, a generated check to
   `protocol.RunGenerated` and a rule to `rule.Run`, so one run holds all three and prints one
   coverage line; tests pass a fake. The two in `protocol` start their program through one
   function, `program.Run`, so a generator gets a program check's timeout, environment and
   process group, and a plugin's host can start its process the same way without the check
   protocol. A further runner, such as an in-process Kubernetes ownership check, plugs in here
   without the engine changing.
2. **`provider.Provider`.** It declares capabilities, so the engine can skip a `live` or `applied`
   check by name when the provider it names cannot reach it. A plugin speaking protocol 2 is one
   (`plugin.Provider`, [ADR 0023](adr/0023-a-provider-is-a-plugin-that-speaks-protocol-2.md)).
   `Render` takes a `Source`, the directory to render with the bytes of every file it may read
   and the provider's settings, and returns `Object`s, each naming the file it came from;
   `Source.Check` holds them to the files given, as the plugin host holds a plugin's values to
   its request. Read and predict live on `plugin.Provider` alone until a caller in core needs
   them. A provider that is also a `provider.Explained` gives `Reach` its own fault and its own
   reason for a gap, which `plugin.Provider` asserts it does; a provider that is not one is judged
   by its capabilities alone.
3. **`report.Reporter`.** Text, JUnit and SARIF are three implementations over the same
   `check.Report`; an interactive view would be a fourth. `report.Formats` makes each with
   errata's version, which SARIF writes as the driver's version.
4. **`check.Extractor`.** `extract.Build` turns a spec into one, and `rule` calls it with the
   repository root. A new file format is a new reader, a package under `internal/extract` with a
   `Spec`, a `Build` and a `core.Kind` beside the `Spec` that import `core` and no other reader,
   and one line in the facade's list of kinds; `rule` does not change. Beside its values, an
   extractor can return two errors that decide the rule alone: `check.Unreached`, which skips it
   with a gap, and `check.Refused`, a live system's refusal of what the repository would have it
   do, which makes it false
   ([ADR 0027](adr/0027-an-apply-the-server-refuses-is-an-erratum.md)). A plugin's kind is one
   more implementation, which `internal/plugin` makes from the plugin's describe reply and
   `config` adds to an entry with `extract.Spec.With`, since the registry is fixed when errata
   is built (ADR [0020](adr/0020-a-plugin-is-an-executable-errata-speaks-to-over-stdin-and-stdout.md)).
   On the plugin's side of the process, a plugin built from this repository hands
   `serve.Kind` its spec parser, an entry's description and its read, and `serve` answers the
   protocol for it.

The types on either side of them, and who implements each:

```mermaid
classDiagram
    class Runner {
        <<function>>
        run(ctx, root, Check) Result
    }
    class Check {
        ID
        Scope
        Kind
        Witness
    }
    class Kind {
        <<interface>>
        Name()
        Nouns()
        ScopeRefusal(Scope)
        Validate(Check)
        ListFields(Check)
        ListLines(Check, Quoter)
    }
    class Program
    class Generated
    class Rule {
        Extractors
        Agree
        Assert
        Compiled
    }
    class Extractor {
        <<interface>>
        Extract(ctx, root) Values
        ExtractWith(ctx, root, values) Values
    }
    class Assertion {
        <<interface>>
        Eval(ctx, extracted) bool
    }
    class Provider {
        <<interface>>
        Name()
        Capabilities() Capabilities
        Render(ctx, Source) Objects
    }
    class Explained {
        <<interface>>
        Fault() error
        Lacks(op) string
    }
    class Reporter {
        <<interface>>
        Write(w, Report)
    }
    Check --> Kind
    Kind <|.. Program
    Kind <|.. Generated
    Kind <|.. Rule
    Rule --> Extractor : each named extractor
    Rule --> Assertion : the compiled assert
    Runner ..> Check : runs
    Provider ..> Check : reaches its scope
    Explained ..> Provider : says why one cannot
    Reporter ..> Check : writes each result of
```

A class shows the fields a seam passes and every method of an interface; a struct's other fields are
left out. `Check`, `Kind`, `Program`, `Generated`, `Rule`, `Extractor` and `Assertion` are in
`check`; `Runner` is `engine`'s, `Provider` and `Explained` are `provider`'s and `Reporter` is `report`'s. Each
reader implements `Extractor`, and so does `internal/plugin` for each plugin; `rule` implements
`Assertion`.

## The extractor registry and core

A rule's `extract:` entry names one kind by its key, such as `yaml:` or `tool_version:`. Each kind
is declared once, by its reader, as a `core.Kind`: its `Key`, its `Place`, `Resolve` and
`Describe`, and for a reader that the `env` kind asks, its `Env` and `EnvRead`. The facade,
`internal/extract/extract.go`, lists every kind in `kinds`, one line each with the kind's `Build`
and the parsers it is handed. `register` turns each into a `check.ExtractorKind`, and `registry`
builds the table: the kinds in order, each by its key, and the struct an `extract:` entry is
written as, which `config` reads a rule's YAML against.

```mermaid
flowchart LR
    %% kinds: TestArchitectureListsEveryKind compares these keys, in order, with extract.Keys
    subgraph kinds ["kinds in internal/extract/extract.go, one line each"]
        k_yaml["yaml"]
        k_json["json"]
        k_jsonc["jsonc"]
        k_json5["json5"]
        k_toml["toml"]
        k_regex["regex"]
        k_text["text"]
        k_comment["comment"]
        k_literal["literal"]
        k_code["code"]
        k_markdown["markdown"]
        k_asciidoc["asciidoc"]
        k_rst["rst"]
        k_html["html"]
        k_marker["marker"]
        k_xml["xml"]
        k_ini["ini"]
        k_properties["properties"]
        k_tool["tool_version"]
        k_package["package_version"]
        k_dependency["dependency"]
        k_envfile["envfile"]
        k_gitlab["gitlab-ci"]
        k_shell["shell"]
        k_github["github-actions"]
        k_jenkins["jenkins"]
        k_systemd["systemd"]
        k_k8senv["k8s-env"]
        k_etc["etc"]
        k_sudoers["sudoers"]
        k_table["table"]
        k_udev["udev"]
        k_audit["audit"]
        k_rsyslog["rsyslog"]
        k_k8s["k8s"]
        k_dockerfile["dockerfile"]
        k_compose["compose"]
        k_launchsettings["launch-settings"]
        k_gitops["gitops"]
        k_helm["helm"]
        k_kustomize["kustomize"]
        k_env["env"]
        k_image["image"]
        k_exists["exists"]
        k_size["size"]
    end
    reader["a reader package declares Kind, a core.Kind of its Spec"] --> kinds
    parsers["the yaml, json and toml readers' parsers"] -.->|"handed to the kinds that read another format"| kinds
    kinds -->|"register"| ek["check.ExtractorKind: Decode, Build, Place, Resolve, Describe"]
    ek -->|"registry"| table["the table: order, byKey, schema"]
    table -->|"the kinds that declare Env"| envreaders["envReaders, which the env kind asks"]
    table -->|"the kinds that declare Image, and helm-values"| imagereaders["imageReaders, which the image kind asks"]
    entry["an extract: entry in errata.yaml"] -->|"Spec.UnmarshalJSON finds the kind by key"| table
    table -->|"extract.Build"| x["check.Extractor"]
```

Two kinds, `exists` and `size`, come from one package, `filestat`, and two, `ini` and `systemd`,
from `ini`, since the systemd kind reads through the ini reader's systemd dialect. The `env` kind
reads one variable across several files, each with the reader its name or shebang chooses:
`envfile`, `shell`, `gitlab-ci`, `github-actions`, `jenkins`, `systemd`, `k8s-env`, `dockerfile`, `compose` and `launch-settings` declare themselves env
readers, each at an
`Order` of its own (`k8s-env` chooses no file by its name, so only `readers:` gives it one), and the facade hands them to `env` as functions, so `env` imports none of them.
The `image` kind reads every container image reference in several files the same way, with one
difference: every reader a file's name chooses reads it, not the first. `dockerfile`, `compose`,
`gitlab-ci`, `github-actions` and `k8s` declare themselves image readers, and the facade adds `helm-values`, which is no kind: it is
`core/helmvalues`'s reader of a chart's values file, kept below core so that every reader that
meets Helm values inline joins an image's parts as it does.
A reader that needs another format's parser, such as `tool_version` reading a `package.json`, gets
it from the facade in `core.Parsers` for the same reason. Wherever two kinds must share more than a
parser, the shared code goes below `core`, as `core/gitindex`, `core/clip`, `core/markup`,
`core/mdparse`, `core/htmlparse`, `core/xmlparse`, `core/gomod`, `core/workload`, `core/helmvalues`,
`core/helmfilestate`, `core/yaml11` and `core/gitopsres` do, never in a reader.

`core` holds these, in the order a read meets them:

- the `Source`, a file held inside the repository and to its size cap, whose read a run shares
  between the extractors that name it, up to 64 MiB (`Reader.Read`);
- the walk of the repository, and the files git's index tracks (`core/gitindex`), for an
  extractor that reads a set of files;
- the tree a structured reader parses into, and the path grammar with its filters that selects
  from it;
- the clocked regex search that the `regex` and `text` kinds run;
- the entry extractor and its work meter, which `ini`, `properties` and `envfile` read through;
- the line index, which gives each value its line;
- the parse of a JSON or TOML manifest under its node limit (`Source.ParseManifest`), which
  `package_version` and `dependency` read through;
- the limits on nodes, values, depth and bytes that every reader counts against.

## The rule layer and CEL

`config` compiles an assert when the file loads, and `rule` evaluates it when the check runs. The
sequence below is one rule with `assert:`; a rule with `agree:` runs the extractors the same way
and then groups their values instead of calling CEL.

```mermaid
sequenceDiagram
    participant config
    participant extract
    participant rule
    participant reader as a reader's Extractor
    participant cel as CEL
    Note over config,cel: at load
    config->>extract: Build(spec) for each extractor, in name order
    extract-->>config: check.Extractor and its Description
    config->>rule: Compile(assert, the named extractors)
    rule->>cel: parse, bounded in depth and length, then type check
    cel-->>rule: a checked program, or a load error
    rule-->>config: check.Assertion, stored as Rule.Compiled
    Note over config,cel: at run, engine calls rule.Run
    loop each extractor, in name order, after the extractors it reads
        rule->>reader: ExtractWith(ctx, root, the values it reads)
        reader-->>rule: values with their locations, or an error
        rule->>rule: bounded: values, bytes, locations inside the repository
    end
    alt an extractor failed, found no value or a field no record holds that allow_empty does not list, or returned a value not literal that skip_not_literal does not list
        rule-->>rule: unknown, before CEL runs
    else every extractor gave values
        rule->>cel: Eval over the normalised values, under the cost limit and the timeout
        cel-->>rule: true, false, or an error
        rule-->>rule: true, false, or unknown on any error
    end
```

A rule's `allow_empty:` names the extractors that may find no value, or a field no record holds.
`skip_not_literal:` names the extractors whose not literal values, such as `$(cmd)` in a shell
script, are left out rather than make the rule unknown; their literal values are kept. The run also
stops as unknown when its context ends before an extractor runs, or when an assert was not compiled.
Each extractor is a CEL variable whose type the checker knows at load (see the decision linked
below). An extractor may read another's values (ADR
[0010](adr/0010-a-regex-pattern-references-another-extractors-values.md)), so `check.Rule.Order`
runs each after the ones it reads. `agree:` compares the normalised values as text, or as versions
and ranges with `compare: semver` (`internal/semver`); when they differ it blames the values outside
the majority. The types, the bounds on CEL and the reasons for them are in [An assert is CEL,
checked at load and bounded twice](#decisions-taken-in-the-code).

## The check protocol

A program check runs a command and reads its exit code; a generated check (ADR
[0011](adr/0011-a-generated-check-runs-its-generator-and-compares-what-it-prints.md)) runs a
generator and compares what it prints with a committed file. Both start their program through
`program.Run`, with the repository, or a copy of it (Decisions taken in the code), as the working
directory, `ERRATA_ROOT`, `ERRATA_CHECK_ID` and
`ERRATA_SCOPE` in the environment, no stdin, the check's timeout, and a process group of its own
that a timeout kills whole.

```mermaid
flowchart TD
    start["protocol.Run starts the check's argv through program.Run"] --> ended{"how did it end?"}
    ended -->|"exit 0"| t["true"]
    ended -->|"exit 1"| f["false: an erratum"]
    ended -->|"timeout"| u1["unknown: did not finish"]
    ended -->|"any other exit, or no binary"| u2["unknown, with the error and the tail of stderr"]
    t --> msg["the message is stdout, or its message field when stdout is a JSON object"]
    f --> msg
    gstart["protocol.RunGenerated reads the committed file before the generator starts"] --> wit{"on a witness, and the fixture holds no file?"}
    wit -->|"yes"| gw["unknown, and the generator never starts"]
    wit -->|"no"| gended{"did the generator exit 0 within its bounds?"}
    gended -->|"no, timed out, or past generated.max_bytes"| gu["unknown"]
    gended -->|"yes"| file{"what did the read of the file give?"}
    file -->|"no file"| gm["false: commit what the generator prints"]
    file -->|"an error: past max_bytes, a link out of the repository, a directory"| gr["unknown"]
    file -->|"the bytes"| cmp{"stdout equal to the file, byte for byte?"}
    cmp -->|"yes"| gt["true"]
    cmp -->|"no"| gf["false, quoting the first difference"]
```

A program check's output past the bound is cut and the program runs on, since its exit is its
verdict; a generator's output past the bound stops it.

## Bounds, and failing closed

The diagram shows where a read meets each bound, and that every bound it passes ends in an
unknown. [An extractor bounds time and size, and lets memory fail closed](#decisions-taken-in-the-code)
lists the bounds and why each reader and `rule` both check them, and
[A check that cannot evaluate is unknown](#decisions-taken-in-the-code) says why an unknown fails
the run.

```mermaid
flowchart LR
    file["a file in the repository"] --> src["core.Source: inside the repository, at most max_bytes"]
    src --> parse["the reader's parse: node, alias, depth, regex time and work bounds"]
    parse --> vals["the values it returns"]
    vals --> bounded["rule's bounded: values per extractor, max_bytes in all, each location inside the repository, no control character in a path"]
    bounded --> eval["agree, or CEL under its cost and timeout"]
    src -.->|"past a bound"| unk["the rule is unknown"]
    parse -.->|"past a bound"| unk
    bounded -.->|"past a bound"| unk
    eval -.->|"an error"| unk
    unk --> fail["an unknown fails the run, exit 1"]
```

## Decisions taken in the code

**A plugin runs only at the checksum its lock pins.** `errata.lock` pins each plugin's version and
the sha256 of its executable for each platform. A run hashes each build once, before its first
request, and refuses one that is not a regular file, whose path leads out of the vendored directory
or the cache through a linked directory, or whose sum differs, so a rule that needs it
is unknown with both sums named. A build sits at a path that holds its sum, written once, so two
repositories that pin different builds of one version never share a file and a later request in
the run starts the bytes the first one hashed. The plugin starts in an empty directory with only
the Go runtime's variables of errata's environment, under the protocol's timeouts and bounds, so
it reads nothing errata did not send it.

**Only the install reaches the network.** `errata plugin install` fetches, and a run never does
([ADR 0021](adr/0021-errata-runs-a-plugin-only-at-the-checksum-its-release-published.md)), so one
package, `internal/plugin/install`, imports `net/http`, and the depguard rule `only-install-fetches`
refuses `net`, `net/http`, `crypto/tls`, `net/rpc`, `net/smtp`, `log/syslog` and `golang.org/x/net`
in every other package of `internal` and `cmd`; `golang.org/x/net/html`, `net/url` and `net/netip`,
which open no connection, stay allowed, and `only-cli-installs` lets no file but
`internal/cli/plugin.go` import `internal/plugin/install`. A run's verdict then cannot depend on a
network, and a reviewer finds every request errata makes in one place. The install checks a build
against the release's checksums file, or the lock's pin once there is one, before it describes or
keeps it; writes each file by rename under its sum, never over a good file in the cache or over any
file in the vendored directory; and writes the lock last.

**cobra for the CLI, not Bubble Tea.** Bubble Tea is a framework for interactive terminal
programs. errata runs in CI first, where there is no terminal, and its contract is an exit code and
a file. cobra is the standard Go command and flag library (kubectl, helm and gh use it). An
interactive view of a report can come later as a `report.Reporter` built on Bubble Tea, without
touching the engine.

**Strict YAML decoding.** `sigs.k8s.io/yaml` with `UnmarshalStrict` rejects an unknown key. A
misspelt `reson:` that the decoder ignored would load a check without its reason, and a misspelt
`scope:` would change what the check needs, and neither would report anything. That library is also
the one `client-go` uses, so the Kubernetes provider adds no second YAML stack. It decodes through
`encoding/json`, which matches `Agree:` to `agree` regardless of case and keeps one of the two when
both are present, so `config` captures the JSON before that decode and refuses a key that differs
from a known one only in case. The library also reads only the first YAML document, so `config`
counts the documents with `go.yaml.in/yaml/v3`'s decoder and refuses a file with a second one rather
than drop the checks after it. It counts with a decoder, not a scan of the lines, because only a
decoder knows every line break YAML has and an encoding such as UTF-16; FuzzParse holds the count to
what `go.yaml.in/yaml/v2`, the library's own decoder, reads. The same decoder gives the line each
check starts on, which a SARIF result of a program check points at. yaml/v2 reads YAML 1.1, and the
library turns a bool, a number or null back into a string where the field takes one, so `id: y`
loaded as `true`. `config` walks the yaml/v3 nodes against the types the file decodes into and
decodes each plain scalar in a string field on its own; one that loads as a string other than its
text, such as `y` as `true` or `007` as `7`, is refused.

**A check that cannot evaluate is unknown, and an unknown fails the run.** A crashing program, a
timeout or a missing binary gives `VerdictUnknown`. It is kept apart from the errata, which hold
only claims shown false, and it fails the run all the same (ADR
[0001](adr/0001-an-unknown-fails-the-run-without-being-an-erratum.md)). A skip is only for a scope
that the provider a check names cannot reach, and the coverage line names each one with its gap. A
skip passes the run unless `--fail-on-skip` sets `check.Report.SkipsFail`; `Report.Failed` then
counts it, and each reporter writes it as a failure, so the output agrees with the exit code.

**Drift the reconciler has not settled is pending.** A live extractor whose reconciler has not
settled what it read returns its values in a `check.Unsettled` with the reconciler's state, and
`rule.Run` makes a live rule those values make false `VerdictPending` (ADR
[0032](adr/0032-pending-is-a-verdict-for-drift-the-reconciler-has-not-settled.md)), after it
judges the rule again with those values set aside: a rule still false then stays false. A pending
rule is no erratum and passes the run unless `--fail-on-pending` sets `check.Report.PendingFails`,
which `Report.Failed` reads as it reads `SkipsFail`.

**One table judges the drift.** A provider's read reply of protocol 4 names the reconciler of each
object it returns, with its facts (`provider.Reconciler`), and the live extractor applies the reconciler
model's table to them, the same for every provider (ADR
[0034](adr/0034-the-read-reply-names-each-objects-reconciler-and-one-table-judges-the-drift.md)),
whether the reconciler is Argo CD or Flux ([0035](adr/0035-flux-reports-the-facts-of-the-reconciler-model-through-its-kustomization.md)).
It asks git, through `internal/program`, for the checked commit, the remotes and whether a revision
is an ancestor, each once a run (`check.Shared`), and gives `check.Unsettled` each unsettled
object's drift, pending, skipped or unknown, by the file of its values (`Objects`). `rule.Run` sets
aside only those values, judges the rule again at each drift in turn, and gives a false the drift
nearest false that it rests on. The engine hands the diff base to every check (`check.WithBase`),
since a merge request's HEAD is a merge commit no reconciler applies.

**An empty list of orphans is no pass unless it is the checked commit's.** A `live` entry with
`orphans` asks the provider for an Application and the objects it would prune
(`provider.Query.Orphans`), and the reply names the Application's own facts, among them the
revision it last compared (`provider.ReconcilerSource.Compared`). Argo CD lists orphans against
that revision, so the extractor returns values only when it is the checked commit; otherwise it
fails with an error or a `check.Unreached` whatever the list holds, since `Unsettled` changes only
a false and a list of no orphans would pass the rule. The plugin replies with an error, never with
fewer files, when it cannot read every orphan.

**A rule's extractors are `check.Extractor` values.** `config` decodes `extract:` into
`extract.Spec` and calls `extract.Build`, so `check` keeps importing nothing from errata and
`rule` evaluates a rule without knowing what file format an extractor reads. Load errors list a
rule's extractors in name order and its verdict messages in the order `agree:` names them, so the
same file gives the same output on every run.

**An assert is CEL, checked at load and bounded twice.** Every extractor is a CEL variable of a
known type, a `list(string)` or, for one whose values come whole, a `list(map(string, dyn))`, so
the checker knows each type when the file loads, and helpers turn strings into numbers, durations
and ports. The parser refuses an expression deeper than 32 or longer than 4096 code points,
because type checking runs before any limit on evaluation. Evaluation runs under a CEL cost of
1,000,000 and a 5 second timeout, which CEL checks after every step of a comprehension. Any error
during evaluation makes the rule unknown, even one that `&&` or `||` would decide around: each of
their operands is rewritten into a hidden note that records an error for that evaluation, and
`exists` and `all` run every member, so the verdict does not depend on the order of the values. A
helper reads at most 1024 bytes. Named time zones come from an IANA database embedded from the Go
toolchain errata is built with, never from the machine, so a verdict is the same on every runner.
depguard holds `internal/rule` and `internal/semver`, which it reads versions with, to an allow
list of imports. Two packages on it can read a file, `time` with `LoadLocation` and `archive/zip`
with `OpenReader`, and forbidigo, not depguard, refuses those two calls.

**An extractor bounds time and size, and lets memory fail closed.** A file in a pull request is
input errata does not control. Every pass over a file is linear in its size or has a bound of its
own, and errata enforces named bounds: the file size (`max_bytes`), a node count scaled from it,
the nodes YAML aliases add, the values per extractor, the depth, the capture groups, the regex
time, the work of a path's filters, the Markdown parse's time and counts, the work of an INI,
properties or env file read, the lines and tokens of a go.mod, and the entries and depth of a walk
of the repository. A file or a walk past a bound makes the rule unknown. Each reader checks its
bounds as it reads and stops early; the rule checks every extractor's values again where they
reach it, against the values per extractor, `max_bytes` bytes in all, and locations that name a
path inside the repository, so a reader that misses a bound, or a plugin, cannot pass one. Peak
memory is not promised, since it depends on a file's shape; a file that exhausts it ends the
process, which fails the job. ADR
[0003](adr/0003-extractors-bound-time-and-size-and-let-memory-fail-closed.md) has the reasons.

**A run shares the reads of its files.** Two rules over `**` each read every file, so a config
with several such rules paid for each read again. The checks of a run share what they read under
one root (`core.sharedFiles`, kept through `check.Shared`): a file's bytes, or the refusal of its
read, by the name the spec gave it, and where each name resolves. Each read still holds the file to
its own limit, so a rule with a smaller `max_bytes` gets the refusal its own read would give; a
refusal on size is not kept, since a later read may allow more. Each extractor gets a copy of the
bytes, so no reader can change what another reads. Only reads and lookups are shared: a stat, an
open read in pieces and a head go to the disk each time. A run keeps at most `core.MaxShared`
bytes, 64 MiB, the most one extractor may read, and holds them for the whole run on top of what
each rule reads (about 60 MiB more peak anon on a tree of 28 MiB); a file past that is read
again by each extractor, as before. What the run kept holds until a check that may write to the
repository runs there, a program check or a generated check in place (ADR
[0011](adr/0011-a-generated-check-runs-its-generator-and-compares-what-it-prints.md)): the engine
then moves the run's generation on (`check.Wrote`) and drops every result the run kept through
`check.Shared`, such as a marker walk's read of git's index and of each marked file, so the next
read goes to the disk and every verdict is the one a run that keeps nothing gives. A check in a
copy writes nothing the run reads, and runs in a run of its own (`check.WithRun`), so what it
reads under the copy's root is dropped with the copy. A witness's run shares nothing, since each
check opens its fixture again. A read that finds another read of the same file under way waits for
it, so checks that run at once read a file once.

**Rules run at once; the report keeps the config's order.** A config of seventeen rules ran one
after another on one core while the others sat idle. `engine.Execute` lists a job for each check and
each of its witnesses, in the order of the config, and runs the rules' jobs on a pool of
`GOMAXPROCS` workers, each taking the next job and writing its result at the job's own index. So the
report's order does not depend on which job ends first, and on one core the one worker runs the jobs
in the config's order, as before. A check of any other kind than a rule (a program, a generated
check, or a kind with no runner) that runs in the repository runs alone: every job before it that
reads the repository ends first (a job in a copy only makes its copy), and none after it starts
until it ends, since a generator may write a file a rule reads. A rule only reads, so what rules
share has to be safe for concurrent use: the run's store (`check.Shared`), the shared read, and the
marker walks' one read of git's index (`core.Tracked`) each take a lock or a `sync.Once`. A result's
time is still its own check's wall time, so the JUnit times of a run on several cores add up to more
than the run took; for the same reason a CEL evaluation's wall clock limit now also counts the time
it waits beside other rules. Up to `GOMAXPROCS` rules hold what they read at once, so a run's peak
memory grows with its cores; ADR
[0003](adr/0003-extractors-bound-time-and-size-and-let-memory-fail-closed.md) lets it fail closed. A
check that panics on the pool panics again on the goroutine that called `engine.Execute`, once the
pool's workers are done, so the caller's deferred cleanup runs as it did one at a time.

**A program runs in a copy of the tree when it pays.** A config whose time goes to test suites
spent it one suite after another: the GitOps repository's 22 program and generated checks took
65 s of its 67 s on two CPUs. When two or more jobs would run alone, each with no record of its
last run or one of a second or more (`engine.durations`, a file in the repository's directory of
the user's cache), and the pool has two workers or more, `engine.inCopies` marks each of them,
and each runs on the pool in a copy that `treecopy.Tree.Make` makes in its worker's slot and
removes when it ends: a git repository of its own that borrows the objects, on the same branch,
with the working tree's changes, untracked and ignored files copied on, and git's index when a
tracked file differs. Nothing a check writes there reaches the repository or another check, and
its verdict and message are the ones it gives in place. A check with `in_place`, or every check
when copies cannot pay or `treecopy.Open` finds a tree it cannot copy truly (no git, no commit,
submodules, a sparse checkout, a filter such as LFS, more than 32 MiB ignored, `GIT_DIR` set),
runs alone in the repository as above, once every rule before it has ended and every copy
before it is made, and the run reads the tree again after it. A copy that cannot be made leaves its
check unknown. ADR
[0019](adr/0019-a-program-check-runs-in-a-copy-of-the-tree.md) has the measurements and the
choices.

**The pool is as wide as the CPU quota, rounded down.** Go sets `GOMAXPROCS` from a cgroup's CPU
limit rounded up, and to at least 2, so in a pod limited to one CPU two workers shared it and the
kernel throttled them: Endpaper's `errata check`, 17 checks and 32 witnesses, took 0.83 to 0.88 s
there against 0.75 to 0.78 s with one worker. Once for each run, `engine` reads the cgroup v2
`cpu.max` of its cgroup and each one above it from `/proc/self/cgroup` and `/sys/fs/cgroup`, and
runs the lowest quota in whole CPUs, at least 1 and at most `GOMAXPROCS`. A cgroup path with `..`,
which a process outside its namespace's root sees, counts as no cgroup. With no quota, no cgroup
v2 (cgroup v1 included), cgroup2 mounted elsewhere, or another OS, the width is `GOMAXPROCS`; a
`GOMAXPROCS` set in the environment that Go takes is the width as the user set it, and no flag
sets it.

**The check protocol is exit codes first.** Exit 0 is true, exit 1 is false, anything else is an
error. Stdout is the message, or the `message` field when stdout is a JSON object. A shell script
can implement this, and so can an existing test suite.

## Testing and CI

`make check` is the gate. Each layer catches a different class of defect.

| Layer | Tool | Where | What it catches |
|---|---|---|---|
| Unit | `go test` | `*_test.go` beside the code | a function that returns the wrong value |
| Property | [rapid](https://pkg.go.dev/pgregory.net/rapid) | `TestProperty*` | an invariant that fails on an input nobody wrote down; rapid shrinks it to the smallest case |
| API | [testscript](https://pkg.go.dev/github.com/rogpeppe/go-internal/testscript) | `internal/cli/testdata/script/*.txtar` | a change to output or exit codes, which are what CI depends on |
| Fuzz | `go test -fuzz` | `Fuzz*` | a panic or a broken invariant on arbitrary bytes from a config, a check's stdout, an extractor's file or path, an assert, or a message embedded in XML or SARIF |
| Mutation | [Gremlins](https://gremlins.dev) | `.gremlins.yaml` | a test that runs code but asserts nothing about it |
| Lint | golangci-lint v2 | `.golangci.yml` | defect classes listed in that file, one comment per linter |
| Vulnerability | govulncheck | `make vuln` | a known CVE in a function errata actually calls |

The gate is a chain of make targets. `make gate` is everything but mutation, `make check` adds
mutation, and `make precheck` runs the few checks that most often sink a gate, in seconds, before
the gate is started:

```mermaid
flowchart LR
    check["make check"] --> gate["make gate"]
    check --> mutation["mutation: Gremlins, one pass per package"]
    gate --> lint["lint: golangci-lint on linux, windows and darwin, and with the mutation tag"]
    gate --> test["test: go test -race, with the coverage profile"]
    gate --> cover["cover: at least 90% of the product code, and each function below CRAP 10 or in the baseline"]
    gate --> slow["slow: the tests too slow for -race, once each"]
    gate --> fuzz["fuzz: every Fuzz target"]
    gate --> vuln["vuln: govulncheck"]
    gate --> dogfood["dogfood: errata check on its own errata.yaml"]
    gate --> image["image-dry: the release image, pushed nowhere"]
    precheck["make precheck"] --> watchdog["every tested package links the watchdog"]
    precheck --> readers["no reader imports another"]
    precheck --> archdoc["docs/architecture.md draws every package, import and kind"]
    precheck --> plint["lint"]
```

Each target also runs alone:

| Command | What it runs |
|---|---|
| `make test` | unit, property and API tests, with the race detector and shuffled order |
| `make cover` | the same, failing below 90% statement coverage of `internal/`, or on a function of `internal/` or `scripts/` whose CRAP score is 10 or more and not in `scripts/crap-baseline.txt` (`CODING_STANDARDS.md`) |
| `make slow` | the tests too slow to run under the race detector or once per mutant, run once; it fails when one of them does not run and pass |
| `make fuzz` | the fuzz targets for the config parser, the check protocol, the JUnit and SARIF writers, assert, the path grammar and each extractor |
| `make mutation` | Gremlins: changes one operator at a time and fails if the tests still pass, each package judged alone against its floors in `scripts/mutation-floors.txt`. `MUTATION_SCOPE="internal/config internal/cli"` mutates those packages only, and limits `make fuzz` to their targets |
| `make lint` | golangci-lint with the linters listed, and justified, in `.golangci.yml`, once for each of linux, windows and darwin |
| `make vuln` | govulncheck over the code paths errata actually calls |
| `make dogfood` | errata checks this repository |
| `make release-dry` | every release binary, built locally, uploaded nowhere |

Tests live beside the code as `_test.go` files, which is the Go convention and gives a test access
to unexported helpers such as `protocol.message`. The API tests in `testscript` run the real
binary.

A property test states a rule about all inputs, for example "the JUnit output is valid XML and its
counts agree with the report, whatever strings a check prints". When rapid finds a counterexample,
copy the shrunk input into an ordinary unit test so it stays fixed.

Gremlins builds the tests with the `mutation` tag and reruns a package's tests once for every
mutant, so a test that takes seconds costs seconds per mutant. That is why each reader is a package
of its own: a mutant of one reader reruns that reader's tests, not every reader's. A test belongs to
the package of the code it checks, so a mutant there is killed where it is: the tests that read
files through every kind to check a bound of `core`, such as the source checks or the path's
filters, are `core`'s external tests (`package core_test`), which import the readers and reach what
only they need through `export_test.go`. Such a test skips under the tag: `make test` runs it, or
`make slow` when it skips under `-race` too. The replay of measured inputs keeps its cases that stop
on the regex clock under the tag, since the clock's counter is a mutant only they kill.

A mutant that breaks a bound can make a test allocate without limit faster than Gremlins' timeout
fires, and the kernel then kills the whole run. So under the tag each package's tests link
`internal/heapcap`, whose watchdog exits a test binary whose Go heap and stacks pass its cap, and
which bounds each goroutine's stack; Gremlins counts that failure as the mutant killed.
`TestEveryTestedPackageLinksTheWatchdog` holds every package with tests to the link, and
`.gremlins.yaml` leaves the watchdog unmutated.

`make mutation` judges each package alone, the facade, `core` and every reader each in a pass of
its own, so a mutant of a reader counts as killed only when that reader's own tests fail. The
thresholds are 85% efficacy and 85% mutant coverage. Go's coverage profile has no block for a case
expression, only for its clause's body, so `scripts/mutation.sh` runs `scripts/casecover` on
Gremlins' coverage profile: a case expression whose clause body a test ran gets a covered block,
and Gremlins mutates it like any other line. It adds one too for the values of the package level
consts and vars of each package the tests ran, which the profile has no block for. The coverage
figure is still not 100%, because the profile also leaves code after a statement's first func
literal outside every block. Where such mutants cap a package, its floor is the figure it reaches;
`scripts/mutation-floors.txt` has each package's floors and the count behind a lowered one.

CI's test job runs `make gate` with fuzzing scoped to the packages a push changed, and its
mutation job mutates the lines those packages changed; a weekly pass runs every package whole.

Three tests in `internal/cli`, in `make test` and `make precheck`, fail when this document and
the code disagree. `TestArchitectureDrawsEveryImport` holds the package graphs to the imports,
`TestArchitectureTablesEveryPackage` the package table to the packages, and
`TestArchitectureListsEveryKind` the registry diagram to the kinds in
`internal/extract/extract.go`.
