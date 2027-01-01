# errata

[![license](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
[![release](https://img.shields.io/github/v/release/f-klement/errata?label=release)](https://github.com/f-klement/errata/releases)
[![docker hub](https://img.shields.io/docker/v/fklement/errata?sort=semver&label=docker%20hub&logo=docker&cacheSeconds=3600)](https://hub.docker.com/r/fklement/errata/tags)
[![docker pulls](https://img.shields.io/docker/pulls/fklement/errata?cacheSeconds=21600)](https://hub.docker.com/r/fklement/errata)
[![go](https://img.shields.io/github/go-mod/go-version/f-klement/errata?logo=go)](go.mod)
[![Ko-fi](https://img.shields.io/badge/Ko--fi-buy%20me%20a%20coffee-FF5E5B?logo=kofi&logoColor=white)](https://ko-fi.com/fklement)

A checker for the claims a repository makes about itself.

A repository says the same thing in several places: a sentence in a README, a value in a Helm
chart, a cron string, a command in a runbook, a field on a live object. Nothing keeps those places
in agreement. errata tests each claim against its source, prints the ones that are false with the
reason the check exists, and says how much of the suite it could run.

It is built first for GitOps repositories, where Argo CD can report Synced and Healthy while the
documentation describes a system that changed weeks ago. The same kind of claim lives in every
application repository too: a documented command that no longer exists, a version pinned in two
files that disagree, a pipeline job that no longer runs the step its README promises.

Like errata or find it useful? Offer me a coffee. All features are free either way.

## Motivation

**Every tool in a GitOps repository checks one form of a fact. None checks that the forms agree.**
Argo CD makes the cluster match the manifests and never reads a sentence. Renovate raises versions
and never asks whether the runbook still describes them. A schema validator reads one file at a
time. So a repository can pass every one of them and still contain false claims.

Three real ones, from one morning on one repository, all while Argo CD reported Synced and Healthy:

1. A document said CI runs on the node `atlas`. It had moved to `builder` seven weeks before. An
   agent reading that document would have gone to the wrong machine.
2. A runbook said to copy a file onto the control plane and restart. The file carried a kubelet
   flag whose prerequisite did not exist on the host, so following the documented steps would
   have stopped the only control plane.
3. A staleness threshold of 26 hours watched a backup that ran every 12 hours. A backup could fail
   twice before anybody heard about it.

A person found all three by reading carefully. errata exists so that the next one is found by a
check that runs on every push, and that explains, when it fails, why it was written.

## Quick Start

[Install errata](docs/handbook.md#install), as a binary or as the image. Put an `errata.yaml` at
the root of the repository:

```yaml
checks:
  - id: docs-name-the-ci-node
    reason: >
      CI moved to the node `builder`. A document that names another node sends whoever reads it,
      person or agent, to the wrong machine.
    scope: repo
    run: [sh, checks/ci-node.sh]
```

Write the check. It exits 0 if the claim is true, 1 if it is false, and 2 if it cannot tell. What
it prints is the message:

```sh
#!/bin/sh
said=$(grep -rn 'runs on node' docs/) || {
    echo "no document says which node CI runs on"
    exit 2
}
if printf '%s\n' "$said" | grep -v builder; then
    exit 1
fi
```

The first `grep` fails when it finds nothing, and the check then exits 2, which errata reports as
unknown. Without it, a check whose pattern stopped matching would pass on every repository.

Run `errata check`:

```text
FALSE docs-name-the-ci-node (repo)
  why:  CI moved to the node `builder`. A document that names another node sends whoever reads it, person or agent, to the wrong machine.
  said: docs/ci.md:4:CI runs on node atlas.

1 erratum, 0 unknown. Coverage: ran 1, skipped 0.
```

## Plugins

A reader errata does not build in is a plugin: `csv` reads CSV and TSV cells, `hcl` Terraform and
other HCL files, `cfn` AWS CloudFormation and SAM templates and CodeBuild buildspecs, `autotools`
the literal arguments of a `configure.ac`'s macros, such as `AC_INIT`'s version, `cron` a crontab's
schedules as Vixie cron, cronie and busybox crond read them, `firewall` the rules of an
iptables-restore file, such as ufw's `user.rules`, or of an nftables config as the tools load them,
`dotenv` a dotenv file as Node, Python, Ruby or Vite reads it, `python-tool` the setting a Python
tool such as ruff, mypy or pytest would use, from the file among `pyproject.toml`, `setup.cfg`,
`tox.ini` and its own that the tool reads, `python-deps` a package's range or locked version in a
Pipfile, a conda environment file, a pixi.toml, a setup.cfg and their locks, `tool-config` the setting
golangci-lint, rustfmt, Clippy, Cargo, RuboCop, PHPStan or PHPUnit would use, from the files the tool
reads and layers, `maven` the effective value of a pom.xml across its
parents and BOMs, `gradle` the dependencies, plugins, properties and
assignments a Gradle script or version catalog declares, `bazel` the literal arguments of the calls in Bazel's BUILD, MODULE.bazel and .bzl
files, such as a `bazel_dep`'s version, `gemspec` the literals a Ruby gemspec assigns, `proto` what
a Protocol Buffers file declares, `jsonl` a path in each document of a JSON Lines file, `istio` what
the routes of Istio's VirtualServices name and what answers each, `encrypted` the keys and master
keys of SOPS files and SealedSecrets, never decrypted, `editorconfig` the value EditorConfig gives a
key for a path, `codeowners` the owners GitHub or GitLab assigns a path in its CODEOWNERS, `make`
the variables, prerequisites and recipe lines of a Makefile as GNU make or BSD make reads it,
`xcconfig` the value an Xcode build settings file and the files it includes give a build setting,
its conditions, `$(inherited)` and references evaluated as Xcode's build system evaluates them,
`openapi` the paths, operationIds and server URLs of an OpenAPI or Swagger document past its local
`$ref`s, `msbuild` the properties and package versions of .NET projects, `aspnetcore` the
configuration ASP.NET Core builds from its appsettings files and a launch profile, `grafana` the
datasources, dashboard providers and alerting of Grafana's provisioning files and the uids, panels
and datasources of its dashboards, `prometheus` and
`alertmanager` the scrape jobs, rules, receivers and routes of Prometheus and Alertmanager,
`taskrunner` the variables of a justfile, a Taskfile and a build.ninja as just, go-task and ninja
resolve them, `helmfile` the releases, chart versions, repositories and environments of a
Helmfile state as Helmfile resolves them, `cmake` and `meson` the literal versions, options and dependencies a
`CMakeLists.txt` or a `meson.build` names, `qmake` the list a variable of a Qt `.pro` file and
the `.pri` files it includes holds, `webserver` the hosts, ports, upstreams and paths of
an nginx configuration, a Caddyfile or an HAProxy configuration, `jvm` a Spring Boot property under a
set of profiles and a Logback or Log4j 2 logger's level, appenders and files, `jsonnet` the values a
Jsonnet file evaluates to, `po` the translations, header fields and entries of a Gettext PO catalog,
`cue` the values a CUE package evaluates to, `turtle` the triples an RDF Turtle file states and the
namespaces it binds its prefixes to, `terraform` a Terraform or OpenTofu root module's
provider pins, module versions and the value a variable takes from its default and tfvars files,
`psd1` the values of a PowerShell data file, such as a module manifest's version and required
modules, `azure-pipelines` the variables, job keys and task inputs one job of an Azure
Pipelines pipeline sees, `js-deps` a package's ranges and versions in pnpm's catalogs, Bun's
`bun.lock` and Deno's `deno.json` and `deno.lock`, `rego` the constant rules, defaults and
packages of Open Policy Agent policies and Gatekeeper ConstraintTemplates, `rust-framework` the
setting Rocket, Tauri or Trunk would use, from the files it reads, merged as it merges them,
`dockerbuild` a buildx bake file's targets and variables as bake resolves them, a Dockerfile's
parser directives, and what a `.dockerignore` leaves out of a build, `cluster-config` the pod
CIDR, version, node labels and the other common facts of a kind, k3d, minikube, k3s, kubeadm or
Talos config as the tool loads it, `edn` a path in an EDN file such as deps.edn, `nix` the
literal attributes and let bindings of a `flake.nix`, a `default.nix` or a `shell.nix`,
`ansible` a host's variables from a static inventory and its group_vars and host_vars, a group's
hosts, and the collections and roles of a requirements file, `python-framework` the settings
Django, Flask, pydantic-settings and Celery read from Python modules, read as literal data and
never run, and `devloop` the images, contexts and Dockerfiles of Skaffold, DevSpace and Tilt dev
loops, with their profiles applied
([Plugins](docs/reference.md#plugins)). Install one before the first check that reads with it:

```bash
errata plugin install csv
```

Commit the `errata.lock` the install writes. A run checks each plugin against it and never
downloads one, so in CI run `errata plugin install` first or vendor the plugins with `--vendor`.
[Where a plugin comes from](docs/reference.md#where-a-plugin-comes-from) says what errata fetches
and what it checks.

## Features

**Status: early.** What works today:

- **Checks as programs.** A check is any program in any language, run through [the check
  protocol](docs/reference.md#the-check-protocol). An existing suite of shell or Python checks
  becomes an errata suite without a rewrite.
- **A reason on every check.** A check without one does not load, and the reason is printed beside
  every failure.
- **Fail closed.** A check that crashes, times out or cannot find its program is unknown. An
  unknown is not an erratum, because its claim was not shown false, but it fails the run.
  An unknown key in `errata.yaml` is an error, so a misspelt `reason` cannot switch a check off.
- **Coverage on every run.** Ran N, skipped M, and the gap behind each skip: the provider operation
  the run lacked and the plugin that would provide it. A run in CI with no
  cluster says out loud which checks it could not reach.
- **Checks against the running system.** A check of scope `live` asks the running system, and one
  of scope `applied` asks what an apply would produce, by a dry run only. Each names its
  provider, the plugin that reaches the system (`provider: kubernetes` for
  `errata-ext-kubernetes`). errata runs the check when that plugin is installed and provides
  read, for `live`, or predict, for `applied`, and otherwise skips it with the gap. A live rule
  reads an object's field from the cluster with a [`live`](docs/reference.md#live) entry and can
  compare it with the chart in the repository; no cluster, or no permission to read it, skips the
  rule with the gap. `errata-ext-baremetal` reads a host over the system's `ssh`: a file by its
  absolute path, a sysctl, `/proc/cmdline` or `/proc/modules`, through one fixed script and never
  a command the config writes. `errata-ext-truenas` calls a read method of a TrueNAS host's
  middleware, such as `system.version`, over its JSON-RPC API, with a read-only user's API key and
  the host's certificate pinned. errata never applies anything: an applied check's predict is a server-side
  apply with `dryRun=All` under the reconciler's field manager, which the entry names
  (`argocd-controller` for Argo CD, `kustomize-controller` or `helm-controller` for Flux), sent
  only to a kind the API server serves itself, which Kubernetes holds to the dry run. The
  Kubernetes plugin refuses a kind an aggregated API server serves, and refuses, before it leaves
  the process, any request that would change the cluster. No cluster or no permission to apply is
  a gap. See
  [Scopes](docs/reference.md#scopes) and [`applied`](docs/reference.md#applied).
- **Rules in YAML.** A rule reads values out of files, with [an extractor for each
  task](docs/handbook.md#the-extractors-by-task): structured and flat config files, the versions
  a repository pins, the variables CI jobs and scripts set, the prose, structure, comments and
  markers of documents and source files, and whether a file is there. It states that the values
  agree or that a [CEL](https://cel.dev) expression over them holds.
  An erratum names every value with the `file:line` it came from, or the file alone for whether a
  file is there and its size.
- **Generated files.** A generated check runs a generator, as a list of arguments and never
  through a shell, and fails when the committed file differs by a byte from what it prints,
  naming the first line and column that differ.
- **Output for people and for CI.** Readable text, JUnit XML that GitLab, GitHub Actions and
  Jenkins render per check, or SARIF that GitHub code scanning turns into alerts on the line that
  disagrees.
- **The suite as data.** `errata list --format json` prints every check as `errata check` loads
  it, defaults filled in, for a program that wants to know what errata will run.
- **Attested facts.** A value no API can read, such as a setting in a router's web interface, is
  recorded in a file with its source, the day it was read and how many days it is trusted. A rule
  tests the value, and a program check fails once the fact is older than its lifetime:
  [the worked example](docs/handbook.md#an-attested-fact-is-older-than-its-lifetime) holds both.
- **One static binary**, for Linux, macOS and Windows on amd64 and arm64, and a container image.

Designed and not built yet, in the order of [ROADMAP.md](ROADMAP.md):

- **Rules over the running system.** A rule over the objects a provider reads or predicts, through
  the extractors errata has, rather than a program check that reaches the system itself.
- **Fields git cannot remove.** A server-side apply dry run under the reconciler's field manager
  shows every field another manager keeps alive, and names that manager. No tool reports this
  today.
- **Verdicts, not drift.** A model of each reconciler (whether it runs, how often, whether it
  prunes, whether it repairs a hand edit) separates a difference that heals in three minutes from
  one that never will.

The words above have one meaning each, fixed in [GLOSSARY.md](GLOSSARY.md).

## What belongs in errata

errata checks a claim whose value comes from the repository's files, its git history or a running
system. A rule that needs a language's parser, imports or types belongs in that language's
linter, and schemas, admission and security policy belong in tools such as kubeconform and
Kyverno. [A claim worth checking](docs/handbook.md#a-claim-worth-checking) says which claims are
errata's.

## Documentation

- [docs/handbook.md](docs/handbook.md) teaches errata in the order a new user needs it, with four
  worked examples.
- [docs/reference.md](docs/reference.md) is the reference manual, for looking up every key,
  extractor, limit and output format, and [docs/cli.md](docs/cli.md) every command, flag and exit
  code, as `errata --help` prints it.
- [examples/errata.example.yaml](examples/errata.example.yaml) shows every feature twice, over the
  files of a made up service.
- [docs/plugin-protocol.md](docs/plugin-protocol.md) specifies the protocol errata speaks with a
  plugin, an executable of its own that provides an extractor kind or a provider.
- [docs/architecture.md](docs/architecture.md) draws how a run moves through the packages, the
  imports between them, the seams, the choices behind each one, and the tests and the gate.

## Local development

With Go 1.27 or later:

```bash
make tools    # the build and test tools into ./bin, pinned and checked against their releases
make build    # static binary at ./errata
./errata check
make check    # the whole gate
```

`make check` needs no credentials and no network beyond the Go module proxy. [Testing and
CI](docs/architecture.md#testing-and-ci) lists what it runs and what each part catches.
`docker build -t errata .` builds the image from the [Dockerfile](Dockerfile), and
[DOCKERHUB.md](DOCKERHUB.md#how-it-is-built) says how a release builds it, and
[Tags](DOCKERHUB.md#tags) when a nightly scan cuts a patch release.

## Contributing

Bug reports, questions and patches are welcome. **For anything larger than a small fix, open an
issue first**, because the reason behind a surprising choice is usually written down, and reading
it is cheaper than rediscovering it.

Run `make check` before proposing a change, and use the words in [GLOSSARY.md](GLOSSARY.md). A
reviewer applies [CODING_STANDARDS.md](CODING_STANDARDS.md). A change to output or exit codes
changes the API tests in `internal/cli/testdata/script`, which are the contract CI users rely on.
errata's own suite refuses a dash as punctuation, so a dash fails `make check`: use a colon, a
comma or a full stop instead.

## License

MIT, see [LICENSE](LICENSE).
