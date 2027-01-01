# Glossary

The words this project uses, each with one meaning. Use these words in code, in documents and in
output. Do not introduce a synonym for a word that is already here.

## Core

**Claim.** A statement the repository makes. It can be true or false. Examples: a sentence in a
README that names a host, a threshold in one file that depends on a schedule in another, a field in
git that is supposed to be absent from the live system.

**Check.** One test of one claim. A check has an identifier, a reason, a scope, and a result.

**Reason.** The text that says why a check exists and what breaks without it. Every check must have
one. A check without a reason does not load. Its author writes it. Why a check was skipped is a
gap, not a reason.

**Verdict.** The result of a check that ran: true, false, unknown or pending. A verdict says whether
the claim holds. It is not the same as an observation, which only says that a difference exists.

**Unknown.** The verdict of a check that could not evaluate. A program check is unknown when its
program crashed, did not finish in time, or could not be found. A generated check is unknown when
its generator exited with any status but 0, did not finish in time, could not be found or wrote more
than its bound, or when errata could not read its file (a file that is not there is no such case:
the check is false). A rule is unknown when an extractor could not read its file (a file that is not
there is no such case for `exists`, whose value it is: `false`), reached a limit such as the file
size or the regex time, or found no value while `allow_empty` does not list it. A rule is also
unknown when an extractor returned a not literal value while `skip_not_literal` does not list it. An
agree rule is also unknown when it has no value at all, or one value while no extractor that
`allow_empty` lists came back empty. An assert rule is also unknown when its expression could not
decide: an error anywhere in the expression while it ran, or its cost or time limit reached. The
claim was not shown false, so an unknown is not an erratum. It still fails the run, because a suite
that passes on what it could not test passes on a subset. Do not call it an error.

**Pending.** The verdict of a live rule that values the reconciler has not settled make false,
such as those of an object Argo CD has not yet synced to the checked commit. The state the provider
reports for the object's reconciler says when it has not settled them (ADR 0032). The claim was not
shown false, since the reconciler may still repair the drift, so a pending rule is not an erratum,
and it passes the run unless `errata check` is given `--fail-on-pending`. A rule that is still
false with those values set aside stays false, a rule its values make true stays true, and only a
live rule can be pending. Do not call it a warning.

**Required list.** The ids a config lists under its top-level `required` key: the checks it must
hold. A config whose checks are not exactly those ids does not load, so a check deleted from the
file stops the run before anything runs. It says which checks the config holds, not which ones
ran: a skipped check is still on it.

**Errata.** The output of a run: the claims its checks showed to be false. One of them is an
erratum. A witness on which its check held is an erratum of that check too: the check could not
be shown to fail. A run that ends with an unknown and no errata still fails.

**Witness.** A fixture under `.errata/witness/` that a check names, on which the check must
report false. It is a tree the repository commits, with a break planted in it. Every run runs the
check on each of its witnesses: one on which the check reports false holds, one on which it holds
is an erratum of that check, and one on which it is unknown, or whose fixture is not there, is an
unknown, as is a generated check's witness whose fixture holds no generated file. A rule reads
the fixture as its root; a program check and a generator start in the repository root with
`ERRATA_ROOT` at the fixture. A live rule's fixture also records, below `_live/`, the **reply**
each live entry's provider would send, which the entry reads there in place of the provider: a
witness never asks a provider to read. A witness is not a test fixture of errata's own; those live
in `testdata`.

## Scopes

A scope says what a check needs in order to run. Each check declares exactly one.

**Repo scope.** The check reads only files. It needs no access to any running system.

**Live scope.** The check reads the running system and compares it to the files.

**Applied scope.** The check asks what the running system would contain after an apply, and
compares that to the files. It never applies anything. A rule of this scope is false, an erratum,
when the running system says it would refuse the apply of an object the rule selects, for a reason
every retry of the apply meets again. For Kubernetes that is the API server's own refusal of a
change to an immutable field of a built-in kind. A refusal errata cannot vouch for, such as an
admission webhook's denial or any other validation refusal, or a refusal of an object the rule does
not select, makes the rule unknown.

## Systems

**Live system.** The running system a repository describes, such as a Kubernetes cluster, a set
of Docker containers or a host.

**Provider.** The plugin that talks to one kind of live system, such as `errata-ext-kubernetes`. A
provider implements up to three operations and declares which ones it has. A live or applied check
names its provider with `provider:`; a live rule that reads two systems lists both.

**Render.** The provider operation that turns the files into the objects they describe.

**Read.** The provider operation that fetches the current state of the live system.

**Predict.** The provider operation that reports what an apply would produce, without applying it.

**Attested fact.** A value that no interface can read, recorded by hand with a source and a date. A
check on an attested fact tests both the value and its age. Use this for a setting that exists only
in a vendor's web interface.

## Reconciliation

**Reconciler.** A program that reads git and changes the live system to match it. Argo CD and Flux
are reconcilers.

**Reconciler model.** The facts a provider's read reports about the reconciler of each object it
returns, and the one verdict table errata applies to them (ADR 0034). The facts are the reconciler's
kind and name; the repositories it applies, each with the revision it last applied from there (for
Argo CD, its newest completed sync's), the revision its last operation ran for and the one it last
compared; whether it syncs
on its own, whether it self-heals and whether it prunes; the object's own sync status, Synced or
OutOfSync; the phase of its last operation; and how often it reconciles, where the provider can read
it. An object no reconciler applies has none, and one whose reconciler the provider cannot read says
why. These facts turn drift into a verdict: false, pending, skipped or unknown.

**Checked commit.** The commit a live rule compares a reconciler's revision with: the diff base
when the run has one, from `--base` or a merge request or pull request pipeline, and HEAD
otherwise. A merge request's HEAD is a merge commit no reconciler applies.

**Drift.** The live system differs from the files. Drift alone is an observation. It becomes a
verdict only after the reconciler model is applied to it.

**Orphan.** An object a reconciler tracks in the live system that the checked commit no longer
holds. A reconciler that prunes deletes it at its next sync; one that does not leaves it running.
A `live` entry with `orphans` lists those of an Argo CD Application, from the entries of its
`status.resources` that require pruning, and only when the Application compared the checked
commit.

**Competing writer.** A second party that writes the same fact as git. Git can lose to it silently.
In Kubernetes it is another field manager. In Terraform it is a change made outside Terraform. On a
host it is the operating system vendor, whose update reverts a setting.

**Field manager.** The recorded name of the writer of one field on a Kubernetes object. Kubernetes
stores these names in `metadata.managedFields`. Two managers can own one field.

**Kept field.** A field of a predicted object that another field manager owns and the repository's
files do not write. An apply removes only what its own manager owns, so git cannot remove a kept
field. The `applied` kind reads them with `kept: true`.

## Rules

**Rule.** A check the user writes in YAML. It names extractors and states how their values must
relate: all agree, as text or as versions, or a CEL expression that must hold.

**Program check.** A check the user writes as a program, run through the check protocol. Every check
is a rule, a program check or a generated check. Do not call it a script, an exec check or a
command check.

**Generated check.** A check that names a committed file and its generator, runs the generator and
holds when what the generator prints on stdout equals the file byte for byte. Its verdict comes
from the comparison, never from the generator's exit status.

**Check kind.** What a check is: a program check, a rule or a generated check. errata decides it
once, when it loads the config, from the keys an entry writes: `run` makes a program check, any
of a rule's keys a rule, and `generated` a generated check. An entry that writes none of them is
a program check, which takes the default run. One that writes the keys of two kinds does not
load. Not to be confused with an extractor kind.

**Generator.** The program a generated check runs, as a list of arguments and never through a
shell, the way a program check's program runs. errata compares what it prints and never runs that.

**Default run.** The `run` a program check without one of its own takes, from the top level
`defaults` key, with the check's id put in for its placeholders. It is a program errata starts, as
any `run` is.

**Line.** Where a value stands in its file, counted from 1. A line ends at a LF, a CRLF or a lone
CR, as the HTML standard reads a file and an editor shows one, in every kind; `yaml` and the kinds
read through it also end one at NEL, LS and PS, as yaml.v3 does (ADR 0007). The rule is for lines
only: a kind that builds its own text from a file, such as `regex`, `text` or `html`, reads each
line end as one LF, and a kind that reads a format with a grammar of its own, such as `shell` or
`ini`, reads a CR in a value as its tool does.

**Extractor.** The part of a rule that gets values from one place. A YAML path, an XPath into an XML
file, a key in an INI, properties or env file, a regular expression capture, a sentence of Markdown
prose, a Markdown, AsciiDoc, reStructuredText or HTML comment, section, code block or table
cell, the value a marker tags, the versions of a tool in the files that pin it, the version a
package gives itself in each of its manifests, one package's range or resolved version in every
manifest and lockfile a rule lists, one variable in every file a rule lists, whether a
file is there and its size in bytes, an image digest, a field on a live object.

**Literal data.** The values a program's source writes as they are, with no code run to make
them: strings, numbers, booleans, null, lists, mappings, and calls whose arguments are all literal.
The `literal` extractor reads the literal data a file written in a programming language assigns
at its top, through one grammar for every language and one row of the lexer table for each
(ADR 0002). Anything else in a value's place is not literal.

**Declared name.** A name a source file gives a value: a Go `const` or `var` at the top of the
file, a module level assignment, or a member of a class such as `Config.PORT`. The `code`
extractor reads one, without compiling or running the program. A constant is a name the file
declares with a word that keeps the program from assigning it again, such as Go's `const`, Java's
`final` or Kotlin's `val`; `const:` reads only a constant.

**Marker.** A claim a document or a code comment tags inline with the id of the rule that checks
it: `<!-- errata: api-port -->8080<!-- /errata -->`. The text between the two HTML comments is
its value, which the `marker` extractor of the rule with that id reads, at its file and line.
errata finds markers in the files git tracks that the rules' `marker` extractors walk; a marker
there that no `marker` extractor of the rule it names reads is an erratum of the built-in check
`errata-unbound-markers`, and one it cannot read whole, such
as one no closer ends, makes every rule whose walk reads its file unknown. Do not call it a tag
or an annotation.

**Extractor kind.** The key an entry under a rule's `extract:` names, such as `yaml`, `regex` or
`ini`, and the reader that reads an entry of it: it decodes the entry, builds its extractor, gives
its place and its defaults, and describes what the extractor returns. Each entry names exactly
one. Not a check kind, which says whether a check is a program check, a rule or a generated
check.

**Env reader.** An extractor kind the `env` extractor asks for one variable in a file, such as
`envfile`, `shell` or `gitlab-ci`. A kind is one when it declares an env choice.

**Env choice.** How `env` chooses its reader for a file, as each env reader declares it (in code,
`check.EnvChoice`): its order among the readers, the test a file's name passes to choose it, and,
for a reader that sniffs, as `shell` does with a `#!` line, the test of a file's first bytes that
chooses it when no name test does. Of the readers a file chooses, the one of lowest order reads it;
a rule's `readers:` key overrides the choice.

**Image reader.** A reader the `image` extractor asks for every image reference in a file:
`dockerfile`, `helm-values`, `compose`, `gitlab-ci`, `github-actions` and `k8s`. A kind is one when it declares an image choice (in code,
`check.ImageChoice`), its order and the test a file's name passes to choose it; `helm-values` is
no kind, and the facade adds it. Unlike an env reader, every image reader a file chooses reads it,
since a chart's `values.yaml` and a `compose.yaml` are YAML too; a rule's `readers:` key gives a file one.

**Reference.** A `(?{name})` in a `regex` pattern, which stands for the values of another
extractor of the rule. The rule runs that extractor first, and the pattern is searched once for
each value, with the value in the reference's place, quoted as text unless `values_as: pattern`
reads it as RE2 syntax.

**Context.** The lines around a `regex` match that decide whether the extractor keeps it: the
match's own lines, `before` lines before and `after` lines after. A match is kept when `with`
matches in one of those lines and `without` matches in none, each searched in each line alone.

**Embedded document.** A document a string of another file holds, such as a runner's
`config.toml` in a Helm value or a JSON list in an env var's value. A `yaml`, `json` or `toml`
extractor reads one through its `embedded` steps, each naming the string's format and a path in
it. The last step may name a plugin's kind as its format, and the plugin then reads each string as
a file whose synthetic path is the outer file's followed by the string's key.

**File set.** The files an extractor's `files:` names: each entry a file, or a glob matched against
the files git tracks, where `**` matches any number of path segments. The extractor reads each file
as it would read one, and each value keeps its own file, which `by_file` groups by in an assert.

**Whole mapping.** A mapping a `yaml`, `json` or `toml` extractor with `as: map` hands assert
with every key and value under it, as a map in CEL, in file order. Its scalars are strings, as
values are, and each of its nodes keeps the file and line where it starts. A message shows it close
to JSON, cut at 256 bytes. Do not call it an object.

**Record.** The fields of one element of a file kept together, as a whole mapping whose keys are
the names a rule gives them: the paths of `fields` read from one node, with `as: record`, or the
named groups of one regex match. A field the element lacks is left out, so its keys are some of a
fixed set; a field no record holds makes the rule unknown unless `allow_empty` lists the extractor.
`agree` names one field of each record as `name.field`.

**Pin.** A file's statement of the version of a tool the repository uses, such as `20.11.1` in
`.nvmrc` or `nodejs 20.11.1` in `.tool-versions`. The `tool_version` extractor reads every pin of
one tool. A range a tool must satisfy, such as `"node": ">=20"` under `engines` in package.json, is
not a pin.

**Range.** A statement of the versions a tool accepts, such as `>=20` or `^20.1` under `engines`
in package.json, or `~> 3.2` in a Gemfile. An agree rule with `compare: semver` reads each value
as a version or a range: every version among the values must satisfy every range, and ranges
with no version beside them agree when one release satisfies them all. A manifest's statement of
the versions of a package it depends on, such as `"zod": "^3.22.0"` in package.json, is a range
too, and the `dependency` extractor marks it as one.

**Resolved version.** The version of a package that a lockfile records the package manager
installed, such as `3.22.4` for zod in package-lock.json, or that a go.mod requires, since Go keeps
no lockfile and its build selects the version the main module's go.mod requires; as against the
range a manifest asks for. The `dependency` extractor marks each value as a range or a resolved version, and its `only`
key keeps one of them.

**Precision.** How many numbers a version states. A version of one or two numbers, such as `20` or
`20.11`, stands for every release that starts with them, so under `compare: semver` it agrees with
any version that starts with the same numbers. A version of three numbers or more, or with a
pre-release, stands for itself, and under `syntax: go` every version does. Under `syntax: deb`
every version stands for itself too; under `syntax: rpm` a version stands for itself only with its
release, and `1.2.3` stands for every release of 1.2.3.

**Syntax.** The ecosystem whose rules an agree rule with `compare: semver` reads its values by:
npm, Cargo, PEP 440, Go, RubyGems, dpkg or rpm. A rule that names none reads the syntax of the first five, npm's
rules winning where they differ, so `>1.2` starts at 1.3.0; under `syntax: pep440` it admits
1.2.1, as pip does.

**Image reference.** The name of a container image as a Dockerfile's `FROM`, a manifest's container
or Helm values write it: a registry, a repository, a tag and a digest, such as
`ghcr.io/org/app:2.1@sha256:...`. errata reads one as docker does, so `nginx` is
`docker.io/library/nginx:latest`. An agree rule with `compare: image` reads each value as one, and
references agree when they name one repository and one tag, with one digest where both write one.
The `image` extractor returns every reference the files of a rule name. A `live` entry with
`pinned` compares the digest a pod's spec names, as its runtime confirms, with the one its
manifest's reference pins.

**Not literal.** A value a file only computes, such as `E_ALL` in php.ini, which PHP reads as a
number, or `{posargs}` in tox.ini. Its text is what the file wrote, not what the file means, so a
rule never compares it. A rule that lists the extractor in `skip_not_literal` leaves such values
out; any other rule with one is unknown. The `yaml` extractor marks a scalar under a tag it does not
know, such as `!Ref AmiId`, or below a mapping or a sequence under one, and so does every reader
built on YAML but `gitlab-ci`, which refuses a local tag as GitLab does. The `ini` extractor marks
them, `properties` a placeholder Spring Boot or Log4j fills in and a value in a template file,
`tool_version` a version such as `lts/*` or `system`, which a version manager resolves,
`package_version` a version the build computes, such as `dynamic = ["version"]` in pyproject.toml,
`dependency` a range or a version the file takes from elsewhere, such as `workspace:*` in
package.json, or a Go module version such as `v1`, which the go command reads as another version
(the latest v1 release a query finds in a go.mod, `v1.0.0` in a go.work), `envfile` a value whose
`${OTHER}` names a key the file does not set before it, `gitlab-ci` a variable that names another,
such as `$CI_COMMIT_SHA`, or a number GitLab's YAML loader retypes, such as `3.10`, `shell` a value
the shell computes and errata does not resolve, such as `$(git describe)` or `"$HOME/bin"`,
`github-actions` a `${{ }}` expression other than a matrix variable, or a number YAML retypes,
`jenkins` a value Groovy computes, such as `credentials('id')` or `"${BUILD_NUMBER}"`, `k8s-env` a
value from a ConfigMap, a Secret or the pod, or one the kubelet expands, such as `$(HOST)`,
`dockerfile` a value only the build knows, such as a build argument with no default or
`$TARGETARCH`, `kustomize` a Helm chart version that is a range, such as `~1.2.0`, a plain scalar
YAML 1.1 retypes, such as `yes`, or a value a patch may change, `etc` a value OpenSSH expands, such
as `%h/.ssh/keys`, `table` a cell of a template's line the engine writes or may leave out, `udev` a
value udev substitutes in, such as `disk/%k`, `k8s` a command, an arg, an env value or a subPathExpr
the kubelet expands, such as `$(PORT)`, `compose` a value that names a variable the project's `.env`
files do not set, such as `${TAG:-latest}`, `launch-settings` a value `dotnet run` expands, such as
`%HOME%/x`, or takes from a profile it does not apply, `helm` a value Helm's YAML 1.1 reads as other text, such
as `1.10`, a `{{` a chart's `tpl` may render, a value a template file computes, a value under a
subchart's `global`, and a version that names no one release, such as `~17.3.0`, `gitops` a
placeholder of an ApplicationSet that no list element fills, a template's `{{ }}` or a `${cluster}`
Flux substitutes, `literal` a value a program computes, such as `os.environ["PORT"]`, or a name the
file changes after it assigns it, `code` the same and a Go value only the running program knows,
such as `os.Getenv("PORT")` or a `var` the file assigns, `maven` a value Maven takes from the
machine, a profile or the command line, such as `${env.JAVA_HOME}` or `${revision}`, `env` any of
these that the reader of its file marks, and `image` a base image a build argument names, a chart's
image whose tag its template fills in, and any of these its reader marks.

**Condition.** What must hold for a value to be the one a reader names, for a reader that returns
one value for each case a file chooses between: a GitLab CI rule's `if $CI_COMMIT_TAG`, a
`parallel:matrix` instance such as `build: [a]`, a GitHub Actions matrix job such as
`test (ubuntu-latest, 18)`, the block of a Unix configuration file, such as sshd's
`Match User git`, or the match keys of a udev rule, such as `SUBSYSTEM=="usb"`. A rule compares the value as any other; a message
names its condition after its place.

**Check protocol.** The way errata runs a program check. errata runs the
program and reads its result. The program can be in any language.

**Plugin.** An executable named `errata-ext-<name>`, released from errata's repository on tags
of its own, that provides the extractor kind whose key is `<name>`. errata installs it on demand
and runs it from its cache or the repository's vendored directory, never from `PATH` (ADR 0020).
Not a Go plugin and not a module.

**Plugin protocol.** The way errata speaks to a plugin: one JSON request on stdin and one JSON
reply on stdout, a process for each request. Its three requests are describe (the plugin's name,
version and fields), build (each entry's spec checked and described) and extract (the values in
the files errata hands it). Specified in `docs/plugin-protocol.md`.

**Protocol version.** The integer version of the plugin protocol a plugin and errata speak. errata
offers every version it speaks in the describe request and the plugin chooses one; a plugin that
speaks none of them makes every rule with an entry of its kind unknown. Every change to a request
or a reply is a new version.

**Search.** A place the tool a plugin's entry stands for looks for its configuration, which the
entry's description declares in protocol 3: the names it tries in a start directory, and with
`up` in each directory above it to the root, until a directory that holds one of its stop names.
errata reads each searched path that exists and sends it in the extract request beside the
entry's own files; the plugin reads none itself (ADR 0030). A search's patterns match names made
from the entry's file, with a `*` and in any case, against what each directory holds; from
protocol 8 on a name `**` matches at any depth below, and the search's `dirs` names directories
errata reports when they are there (ADR 0045).

**Plugin host.** The part of errata that installs, verifies and runs plugins, and implements
`check.Extractor` for a plugin's kind, so a rule reads a plugin's values as it reads a built in
reader's. It is `internal/plugin`, and `internal/plugin/install` installs a plugin.

**Lock file.** `errata.lock`, at the top of a repository: the version of each plugin the
repository uses, the sha256 of its executable for each platform, and where the build came from.
errata runs only a build whose sha256 is the one the lock pins.

**Vendored plugin directory.** `.errata/plugins` in a repository: plugin builds the repository
carries, laid out as errata's plugin cache is. When it exists errata looks for plugins there and
not in the cache.

**Plugin source.** The place errata fetches a plugin's release from: errata's own GitHub releases,
or a mirror of them that takes their place. Once the lock pins a version, the source is only where
its bytes come from, and the pin vouches for them. A version's first pin comes from errata's
releases, or from a mirror only when the user trusts it explicitly, since that mirror would also
serve the checksums file (ADR 0021).

**Copy of the tree.** A throwaway git repository in the user's cache that holds what the
repository's working tree holds, ignored files included, and borrows its objects, in which errata
runs a program check or a generated check beside the others, so nothing it writes reaches the
repository or another check. A check with `in_place: true` runs in the repository instead, alone.

**Gap.** What a run lacks to reach a check's scope: the provider operation it needs, read for a live
check and predict for an applied one, which a provider the check names does not supply because it
is not installed or provides other operations. The gap names the operation and the plugin. A live or
applied rule's gap can also come from the read or the predict itself, when the provider reaches no
live system: no cluster is configured, or the cluster refuses the read or the dry run apply. A check
whose scope the run cannot reach is skipped, and its gap is printed in the coverage. A skip does not
fail the run unless `errata check` is given `--fail-on-skip`.

**Coverage.** The count of checks that ran and the count that were skipped, with the gap for each
skip, and, when a check names witnesses, the count of witnesses that held. A witness is not
counted as a check that ran. When `--scope` or `--only` chose the checks, it also counts the checks
they left out, which are neither run nor skipped, and names them. errata prints coverage on every
run.
