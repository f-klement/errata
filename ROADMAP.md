# Roadmap

What each release will contain, in the order they ship. The words are defined in
[GLOSSARY.md](GLOSSARY.md). Plans change; a release is what its tag contains.

Each release has one theme. The v0.2 line ships as point releases. Integrations built as plugins
release on their own tags, apart from this list; the section on plugins says which those are.

## v0.1.0: the check runner

A complete tool for running checks in CI, with nothing yet that needs a running system.

- Program checks in any language, run through the check protocol.
- A required reason on every check, printed beside every failure.
- Fail closed: a check that cannot evaluate is unknown, and an unknown fails the run.
- Coverage on every run, with the gap behind each skipped check.
- Text and JUnit output; binaries for six platforms and a container image.
- Every pinned dependency, tool and base image kept current by Renovate, and a nightly scan of the
  released image that cuts a patch release when a fixable vulnerability appears.

## v0.2.0: the rule layer, the CI readers and env:

The baseline a checker of claims is compared on, and the release that makes most repo-scope checks
need no program at all.

- Rules: name extractors and state how their values relate.
  - `agree:` every value is equal, or with `compare: semver` every version agrees at the precision
    each one states, so `20`, `20.11.1` and `>=20` agree.
  - `assert:` a CEL expression holds, for relations beyond equality, such as a threshold that must
    lie between one backup interval and two.
  - A value a reader cannot read as written is not literal, and makes the rule unknown unless the
    rule leaves that extractor's not literal values out.
- Extractors for YAML, JSON and TOML paths, regex captures, and prose in Markdown matched after
  line wraps, backticks and emphasis are normalised. Every extractor returns a list of values with
  their locations, and an extractor that finds nothing is unknown.
  - YAML, JSON and TOML share one path syntax, part of JSONPath, with filters by equality.
  - XML through a subset of XPath 1.0, INI files (Ansible inventories, gitconfig, setup.cfg,
    tox.ini, php.ini), Java properties, toolchain version files such as `.tool-versions` and
    `.nvmrc`, and the package's own version in package.json, pyproject.toml, Cargo.toml and
    `VERSION`.
  - Environment variables where they are set: env files, shell scripts, GitLab CI, GitHub Actions
    and Jenkinsfiles. The CI readers return the value a job or step actually sees, resolved from
    local files only; a value that needs the network is unknown. An `env:` extractor asks every
    reader for one variable, so one rule checks that every place setting it agrees.
- SARIF output, for inline annotations on GitHub, and `errata list`, the checks a config loads as
  JSON.
- A gate that cannot pass on less than it should: a config names the check ids that must run and
  fails on a missing or extra one, and a flag turns a skipped check into a failed run.
- Program check defaults: one `run` for every program check, with the check's id substituted.
- Worked examples: a document naming the wrong host, a derived number that drifted, a runbook step
  whose prerequisite is gone.
- First real user: an existing suite of 64 invariant checks from a GitOps repository, moved under
  errata, then converted to rules where they fit.

## v0.2.1: claims across many files

The checks a GitOps repository still writes as programs because one file is not enough.

- Globs for the regex, YAML and JSON extractors, with the values kept per file, so one rule
  covers every Application or every manifest under a directory.
- CEL string functions: split, join and replace.
- Filters that test membership, existence and nesting, such as the item whose list holds a name.
- Paths into a YAML or TOML document carried inside a string, such as a config in a Helm value.
- A file's existence and its size as values, so a rule can say a file must not come back.
- Config loading cleaned up first: one decode of errata.yaml, and defaults applied while a
  check's own keys are still known, so a later default can tell an unset key from a set one.
- A rule's empty `run` is refused, as its `timeout` already is, since neither key does anything
  on a rule. This is a breaking change: a config that loads today with one is turned away.
- Version files that start with a byte order mark parse, as npm, Cargo and the version managers
  accept them.
- `errata check --output junit=errata.xml` writes a machine format to a file, repeatable, while
  the text report still goes to stdout, so one run feeds the pipeline and the log.

## v0.2.2: records and derived patterns

Claims about how values sit together, not only what they are.

- Lists of objects handed to CEL as maps, in file order, for rules where a later entry overrides
  an earlier one.
- Fields of one element kept together: a regex match's named groups, or several fields of one
  list item, as one record.
- A regex built from another extractor's values, each quoted as a literal.
- A regex match with the lines around it, so a rule can require or refuse a context. Go's regex
  engine has no lookaround, and this keeps matching in linear time.
- A generated file is current: a committed file equals what its generator prints. This is the one
  check kind besides a program check that runs anything, and an ADR sets its limits.

## v0.2.3: consolidation before plugins

The places where a new extractor, check kind or reader is added today each hold a case per kind;
this release makes each of them one table, so the readers of the later releases and the
plugins of v0.5.0 are added in one place. It also clears the backlog that has no other release,
which brings two features with it:

- A check may name a witness, a fixture on which it must report false, so a check that cannot
  fail is an erratum instead of a quiet pass.
- A rule can match a path or a name against a Renovate pattern the way Renovate reads it, a regex
  between slashes or else a minimatch glob, so a check can ask whether a Renovate manager reads
  every file it should.

The consolidation itself:

- Each kind of extractor is registered once, and a rule's extract entry finds its kind by its
  key, so a key no installed reader knows can be named in an unknown result.
- An extractor describes what it returns once (flat values, maps or records, which are not
  literal, which other extractors it reads), and config, rules and reports read that description.
- Where an extractor reads is one part every reader shares, and one read of a file serves every
  reader of it.
- The bounds on what an extractor returns hold where its values reach the rule, and extraction
  can be cancelled.
- One function starts every program errata runs, with its input, bounds, timeout and process
  group.
- A check's kind is decided once at load and dispatched from one table.
- The readers `env:` asks come from the registry of kinds.
- A file over its size limit is recognised by its error, not by the words of its message.
- CI's lists of readers and fuzz targets come from the tree, and mutation floors sit in one table.
- An erratum points at the value its rule blames, which the rule names, so no report decides a
  verdict again. Under `compare: semver`, SARIF points at the value that disagrees.
- Mutation counts a case expression as covered when its case runs, so code is not shaped around
  the measure and fewer packages keep a lowered floor.
- CI's own tests sit beside each script, under one shared harness.

The reviews of this release left smaller items it closes too:

- Case coverage fails when its root holds none of the profile's files, instead of skipping them
  all, and says which shapes it does not judge: a clause entered through `fallthrough` and a
  `//line` directive.
- The selector scanner dispatches on a byte with a switch.
- CI reports the memory a run holds, which is how a run is judged, beside its peak.
- An env reader is declared in one type.
- Two wrappers that only tests call are gone.
- The location check accepts Windows reserved file names, as it does on every other system, and
  refuses a path holding a newline, which could forge a line of the text report.
- The location check also refuses bidi controls and the Unicode line and paragraph separators,
  which a SARIF viewer would show decoded, and its doc names what it does not judge.
- A Windows reserved name in the git index is refused under its own name, not as a path outside
  the repository.
- A size test of the markdown reader compares a large input with a small one, instead of a wall
  clock bound a busy node can miss.
- `env:` reads an empty file without a buffer sized from its limit, and a glob with a literal
  directory is matched only against that part of the index. The env reader's declaration has a
  name that says what it holds.
- A push's mutation job runs its packages in parallel, and the weekly pass logs each package's
  working set beside its peak.
- Renovate's minimum release age holds a digest update too, not only a version update.

A last round before the release takes the findings of those reviews that were not quick fixes,
and two items from later releases that touch the same code:

- The git index refuses a Windows device name by Go's own check instead of a copied list, and
  refuses an entry such as `a/../../x` before a witness's fixture is cut from it. The refusal of
  an index out of git's order says how its globs were charged.
- A generated check's witness is unknown on a fixture that lacks the generated file, as a rule's
  is on a missing file.
- A check with an empty `run` is refused by the check's own validation, not by validating a copy
  with a placeholder.
- `renovate_match` charges compiling a glob and running a regex to the cost limit, and refuses
  a regex whose program is too large. Each call looks at the rule's timeout, so a rule stops
  within one regex match of it, at most about 120 ms.
  An evaluation compiles each glob once, within a bound of 256 globs and 65536 code units, and
  is charged for it once, so a rule over hundreds of files and a manager's entries keeps its
  verdict; a glob's match is charged by the steps it takes.
- When packages run mutation at once, a package left running alone takes the workers the others
  freed, and a stop ends every package running. The mutation floors follow a renamed or split
  package, and CI derives its list of slow tests from the tree.
- errata's own Renovate config is validated in CI, and an image whose registry gives no release
  time still gets its digest updates.
- A `renovate_match` call prices itself where it ran and returns that cost with its verdict.
  A regex and a glob sit behind one pattern interface with one cache per evaluation, and the
  glob engine's checks of the timeout and of its step bound live in one type.
- git's index is read in one place, which holds every rule on its entries, and every read of a
  witness goes through one tree that holds the fixture as a clone does, listing a directory
  included.

## v0.2.4: CI and supply chain

No new features. The pipeline that builds and releases errata is held to what errata asks of a
repository.

- Each credential reaches only the jobs that use it, and no job that runs repository or dependency
  code holds one.
- Job images are mirrored into the project's registry at their pinned digests, so an image the
  upstream registry deletes no longer breaks the pipeline.
- Pinned tool archives are verified against their release's checksums and signature, so a bump of
  those tools merges without a person.
- The README says that a program check is code errata runs with the job's environment, and how to
  run errata safely on a merge request from a fork.
- The cluster runner reuses the node's caches for the full local CI run, measures its run time,
  and states how it retries a run the memory limit killed.

## Before v0.2.5: follow-ups

No release of its own. These are the findings the reviews of v0.2.1 to v0.2.4 left open, fixed on
main before the docs claims work starts.

- Readers: a file set in a sparse checkout is unknown instead of passing on the files the checkout
  holds, and the GitLab CI, GitHub Actions and Jenkins readers refuse or resolve the forms their
  reviews found them reading wrong, local includes written with `*` and `**` among them.
- Rules, checks and the CLI: a misspelt record field, a bound literal's member an assert cannot
  match, and an extractor name that is not a CEL identifier are refused at load. A program check's
  output is bounded, and its process group is killed once its direct child exits. Semver ranges
  blame the range where the overlap ends, a regex's context and its search agree on a file's last
  line, and `--output` refuses the config file through a symbolic link too.
- Tests and CI: fuzzing checks that an embedded value's text is on its reported line, an end to
  end test pins the lines the YAML walker reports for block scalars, and a lowering line in the
  mutation floors excuses a drop for one release only. The README's XML parse times come from a
  repeated measurement.

## v0.2.5: docs claims

The claims documentation makes, read by its structure.

- Markdown by structure: HTML comments, the text under a heading, fenced code blocks by language,
  and table cells; the same for HTML, AsciiDoc and reStructuredText.
- Comments in source code, for the common language families, read by a lexer that knows each
  family's comment and string syntax.
- Markers: a claim tagged inline in a document or a comment, found anywhere in the repository and
  bound to the rule with the same id. A marker that no rule checks is an erratum.
- Attested facts: a documented convention for a value no tool can read, such as a setting in a
  device's web interface, recorded with its source and date, and an example check that fails
  once the fact is older than its stated lifetime.

## v0.3.0: literals and dependencies

Values written in code, and one version pinned in many places.

- Literal values in source code and in configuration written in a programming language, such as
  a version constant or a default port, read by one literal reader with a table row per
  language. errata reads configuration and never runs it, so no interpreter or runtime is added.
- The value one name a source file declares, such as a Go constant or a class's member, read
  through Go's own parser or the literal reader, and marked not literal where the program
  computes it.
- Dependency versions across manifests and lockfiles (Go, npm, pnpm, Yarn, Python, Cargo, Ruby,
  Composer, Maven, Gradle, NuGet), so one rule checks that a package pinned in several places
  agrees.
- A package's version read from the git tag on HEAD, and unknown on a shallow checkout that holds
  no tags.
- A TOML date written as a version is refused, as Cargo and the Python tools refuse it. A TOML
  date, a YAML timestamp or a binary value is not parsed as an embedded document.
- The rest of CEL's strings extension, each function with a guard on the size it builds or the
  work it does, bounded by the cost limit the rule runs under.
- Smaller items: an embedded step with no parser is refused, and fuzzing covers file sets with
  embedded steps.

## v0.4.0: host config and formats

The files a host is configured with, and the formats the earlier readers left open.

- systemd unit files, with drop-ins and timers.
- Unix configuration files: sshd, sysctl, fstab, hosts, sudoers and the rest of `/etc`.
- JSONC and JSON5: JSON with comments and trailing commas.
- A `syntax:` key on `compare: semver` reads ranges as npm, Cargo, PEP 440, Go or RubyGems does.
- INI and properties values read closer to their tools: fewer values marked not literal that a
  tool reads as written, template blocks that decide whether a key exists, and values the
  consuming tool computes marked as not literal.
- A SARIF result for a file that does not exist points at its check in errata.yaml.
- A `package_version` value that is not literal, such as a workspace version, reported as the
  file writes it or in one canonical spelling, whichever reads better beside the other values.
- errata's own review gate reports, for the reviewer to weigh and never as a failure, a change
  that weakened a Go test: a test or table row removed, a skip or a build constraint added, fewer
  assertions, or a wanted value changed beside the code it checks.
- The gate runs the tests a change adds or edits against the code before the change, and names
  each that passes there, since such a test does not show the change works.
- The gate reruns those tests under five shuffle seeds and names each whose result differs
  between the runs.

## Before v0.5.0: every function below CRAP 10

No release of its own and no new features. CRAP weighs a function's complexity by how little of it
the tests run, and errata holds every function below 10. The functions that scored higher when the
rule came in are listed in a file that only shrinks; this work empties it, splitting each into
small helpers behind the same interface, with no verdict changed.

## Before v0.5.0: faster checks

No new rule kinds. A trial that moved a project's test guards into errata found errata 1.8 to 9.5
times slower than the test runners it replaced. This work makes a run cheaper without changing
any verdict: a regular expression with no literal prefix is scanned for the literals every match
must hold before the expression runs; each file is read once per run and shared by every check
that names it; checks run at once on a bounded pool, with the report kept in config order; and a
failed assertion over many values prints the values that failed, not all of them. It also adds a
`regex` option that skips comments, so a pointer written in a comment is not an offender.

## v0.5.0: the plugin system

errata stays one small binary, and further integrations install on demand.

- A plugin is a separate executable, built and released from this repository, spoken to over
  stdin and stdout through a versioned protocol that an architecture decision record defines.
- `errata plugin install` fetches a plugin into an on-disk cache. `errata.lock` pins each plugin's
  version and checksum, so one commit always gives one verdict, and a vendored plugin directory
  lets CI run offline.
- Every plugin is checked against the checksums published with its release before it runs.
- A rule that needs a plugin that is not installed is unknown, naming the plugin.
- The plugin host decides which environment variables a plugin sees, and tells a run the caller
  cancelled apart from one that timed out.
- The CSV and HCL (Terraform, Packer, Nomad) extractors are the first two plugins.
- The html reader reads `<frameset>` and `<frame>` as a browser does, where it now reads them as
  ordinary elements and so takes text a browser drops.

## v0.6.0: container and manifest readers

The files that describe containers and clusters, read in core.

- Dockerfiles and Docker Compose (the effective service configuration).
- Kubernetes manifests read as objects: selected by kind, namespace and name across files, and
  containers by name. Kubernetes `env:` entries are one more reader for `env:`.
- Container image references parsed once for every place an image is named, with `compare: image`
  so a Dockerfile, a compose file, a manifest and Helm values agree on one image.
- Argo CD and Flux resources: sources, revisions and chart versions.
- Helm chart files as the chart states them: `Chart.yaml`, values files in their override order,
  and `Chart.lock`. Kustomize files as they state them: images, namespace, name prefix, generator
  literals and chart versions, through local resources and components. Neither renders anything.
- `--base`, the diff range, detected in GitLab, GitHub Actions and Jenkins.
- A YAML value under a tag the reader does not know, such as `!Ref`, `!ENV` or `!secret`, is not
  literal: the program that loads the file computes it. A plugin may still give a tag its meaning.
- An `encoding:` setting for Java properties files. By default a raw non-ASCII byte is refused,
  since `Properties.load` and Spring Boot read ISO-8859-1 where ResourceBundle reads UTF-8.
- PowerShell files for the comment, literal and marker readers.

## v0.6.1: fields git cannot remove

The feature no other tool ships.

- The `live` and `applied` scopes: errata runs a check that needs the running system through an
  installed provider plugin, and a check no installed plugin can run is skipped with its gap.
- Fields git cannot remove: every field another field manager keeps alive after git deleted it,
  with that manager named.
- Applies that cannot succeed: immutable field changes and admission rejections, before the push.
- A running image that is not the pinned image.
- Beside it, the errata-ext-kubernetes plugin v0.1.0: a Kubernetes provider that renders (Helm and
  Kustomize, in process), reads live objects, and predicts an apply with a server-side dry run.
  errata never applies anything.

## v0.7.0: drift verdicts

- The reconciler model. The Kubernetes provider reports, for each live object, the reconciler that
  applies it (Argo CD or Flux), the revision it last applied, whether it self-heals and prunes, and
  how its last sync ended. errata turns drift into a verdict from those facts: a field nobody will
  repair is an erratum, and a difference the reconciler is still applying is pending.
- Pending, a fourth verdict beside true, false and unknown. A pending rule exits 0 unless
  `--fail-on-pending` is given, and `--wait-for-reconciler` waits a bounded time for the
  reconciler to apply the commit errata checks.
- Orphans: objects an Argo CD application still runs that the checked commit no longer holds, an
  erratum where nothing prunes them.
- A `live` entry for any provider: the provider's own object, read with errata's readers.
- Beside it, the errata-ext-baremetal plugin: a provider that reads a host over the system `ssh`,
  with files, kernel state from `/proc`, `systemctl show` and installed package versions, and named
  paths through `sudo -n`. It reports no reconciler, so drift on a host is an erratum, with the
  operating system vendor as the competing writer.

## v0.8.0: refactor, hardening, and the gaps a survey found

Deepen what the earlier releases have bent, and harden what CI users depend on. The release
also takes the features a survey of one repository's invariant suite and host checks found
missing, chosen by how many of the surveyed rules each unblocks, and one feature the owner added
on 2026-12-09 (#345).

A rule run does less repeated work, with no value changed. A regex extractor over many files
compiles its pattern once rather than once per file, and a pattern that can only match at the
start of a file stops after its first search; together they take the rules of a large repository
from about 4.3 s to 2.5 s on a two core machine. git's index is read once for each generation of
the run rather than for every glob and every witness, which cuts a small config's rule time by
about 40 percent. The index is read again after every check that runs in the repository, so no
rule reads an index older than the files it reads.

One config holds every check. `errata check --scope` runs the checks of one scope and `--only`
the checks it names, each with its witnesses, so a job with no credentials runs `--scope repo
--fail-on-skip` and a job that reaches the cluster runs `--scope live --fail-on-skip`. The checks
a selection leaves out are neither run nor skipped, and every report names them. `errata list`
takes the same flags.

A manifest plugin reads what a chart or a kustomization renders. Plugin protocol 5 lets an
extractor plugin that reads Kubernetes objects say so, and an entry of its kind then names a
render, whose objects errata sends it in place of the committed files. The istio plugin's subset
rule and the prometheus plugin's rules then hold on what the reconciler applies.

## Plugins

The plugin protocol shipped in v0.5.0. Each plugin is released on its own tag, apart from the
releases above, and a plugin that is not scheduled has no release yet.

A plugin is built when a real repository needs it: one errata already checks, or one a user names
in an issue. Otherwise the plugin that reaches the most repositories for its size is built first.

These integrations are core and never need a plugin: YAML, JSON, TOML, regex, CEL (with globs,
records, string functions and the other features of v0.2.1 and v0.2.2), INI, XML, Java
properties, version files, package versions, Markdown prose, env files and `env:`, shell, the
GitLab CI, GitHub Actions and Jenkins readers, Markdown structure, code comments, markers, the
literal reader, source code literals, HTML, AsciiDoc and reStructuredText, dependency versions,
systemd units, Unix configuration files, JSONC and JSON5, Dockerfiles, Compose, Kubernetes
manifests and their `env:` entries, image references, GitOps resources, Helm chart and Kustomize
files as they are written, and Starlark.

Planned as plugins, with no release yet:

- Service and infrastructure configuration: nginx, Caddyfile and HAProxy; crontab schedules;
  OpenAPI documents; Protocol Buffers; SQL migrations; CODEOWNERS.
- Evaluated configuration: Jsonnet and CUE, evaluated without network access, and the literal
  values in Nix files with the pins in `flake.lock`.
- Build files: Makefiles, Justfile, Taskfile and Ninja, CMake and Meson, Gradle, Maven, MSBuild,
  Autotools, Bazel, and the literal values in sbt, SCons, Rakefile and setup.py.
- The configuration files of popular programming languages, read as the tool reads them:
  `tsconfig` and ESLint inheritance, Prettier and Babel, bundler and test runner configs written as
  code, Python tool settings in each tool's lookup order, Spring Boot profiles, EditorConfig, and
  the Go, Rust, Ruby, PHP, Swift and .NET toolchain files.
- The configuration of their most popular frameworks: Django, Flask, FastAPI and Celery; Next.js,
  Nuxt, Angular, SvelteKit, NestJS and Astro; Rails; Laravel and Symfony; ASP.NET Core; Play, Akka
  and Ktor through HOCON; Phoenix; Rocket and Tauri; Flutter, Android, iOS and React Native; the
  documentation site generators MkDocs, Docusaurus, Hugo, Jekyll and Sphinx; and vcpkg, Conan and
  qmake. A setting written in the framework's own language is read as a literal, never executed.
- Around Kubernetes: Helm template references (every value a template reads exists, and every
  value is read), Helmfile, Skaffold, Tilt and DevSpace, buildx bake files and `.dockerignore`,
  cluster configs (kind, k3d, minikube, k3s, kubeadm, Talos), Carvel ytt and OpenShift Templates,
  and the keys and recipients of SOPS files and Sealed Secrets, whose values are never decrypted.
- Infrastructure and operations: AWS CloudFormation and SAM templates, Terraform and OpenTofu lock
  files with provider and module versions, Azure Pipelines, Prometheus and Alertmanager rules,
  Grafana dashboards, Ansible playbooks and roles, Istio resources, and OPA Rego policies.
- Package manifests: Pipenv, conda, pixi, PDM and `setup.cfg`; pnpm catalogs, Bun and Deno; NuGet
  lock files; gemspecs; PowerShell module manifests; LuaRocks rockspecs and LÖVE's `conf.lua`.
- Data formats: Gettext PO catalogs, EDN, Turtle, JSON Lines, property lists, and `.env` files as
  the Node, Python, Ruby and Vite loaders each read them.

## Later

- Whether every check must prove it can fail, with a fixture on which it reports false.
