package cli

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/f-klement/errata/internal/report"
)

// The help of each command: what `errata <command> --help` prints, and so
// what docs/cli.md holds, since make cli-doc writes that file from it. It is
// the one home of the command line reference. Every line fits 80 columns,
// and TestHelpIsComplete fails on a command or flag the help leaves out.

// releaseTag is the shape of a release's tag, as the pipeline's workflow
// rule accepts it: vX.Y.Z or vX.Y.Z-rc.N. A pseudo-version, which Go records
// for a build in a checkout or a go install at a commit, is no tag.
var releaseTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$`)

// referenceURL is the address of docs/cli.md for the version that prints
// it: a release names its own tag, and any other build names main.
func referenceURL(version string) string {
	ref := "main"
	if releaseTag.MatchString(version) {
		ref = version
	}
	return "https://github.com/f-klement/errata/blob/" + ref + "/docs/cli.md"
}

// helpFooter is appended to every command's help. It reads the reference
// annotation of the root command, which Execute sets and make cli-doc
// leaves out, since docs/cli.md is the reference itself.
const helpFooter = `{{with .Root.Annotations.reference}}
The full command line reference is docs/cli.md:
{{.}}
{{end}}`

// orList joins names as a sentence does: "a, b or c".
func orList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

const rootLong = `errata checks the claims a repository makes about itself. Each check in the
config is a program errata runs, or a rule over values errata reads from the
repository's files. errata prints every claim shown false (an erratum) with
the reason the check was written, and says how many checks ran, how many it
skipped, and why it skipped each.

errata never applies anything. It reads files and runs the programs the
config names. The only files it writes itself are the ones a --output flag
of errata check names, each through a temporary file beside it, and the
plugins errata plugin install installs, with errata.lock.

The config
  errata check and errata list read errata.yaml in the repository root.
  --root names the root and defaults to the working directory. --config
  names another file in place of <root>/errata.yaml; errata looks for no
  other file and reads no environment variable to find one.

Flags
  --version (default off)
      Print the version of this errata binary and exit 0, the same line
      errata version prints.

Exit codes
  0  the command did what it was asked. For errata check, every check that
     ran found its claim true.
  1  errata check found at least one erratum or unknown, or, with
     --fail-on-skip, skipped at least one check, or, with
     --fail-on-pending, found at least one pending rule.
  2  bad flags or an unknown command, a config that does not load, or an
     --output file errata cannot write.

errata with no command prints this help and exits 0. errata help <command>
prints the help of one command, as errata <command> --help does, and exits
0 even for a command errata does not know.`

const rootExample = `  # Check the repository in the working directory.
  errata check

  # See which checks a config holds, with the defaults filled in.
  errata list --config ci/errata.yaml

  # Print the version, as errata version does.
  errata --version

  # Check the working directory with the image in place of a binary.
  docker run --rm -v "$PWD:/repo" -w /repo fklement/errata check`

func checkLong() string {
	return `Run every check in the config that errata can reach, skip the rest with the
reason, and print the errata and the coverage: how many checks ran, how many
it skipped, and the gap behind each skip.

A repo check runs on the files. A live or applied check names its provider,
the plugin that reaches the running system, and runs when that plugin is
installed and provides read (live) or predict (applied); a live rule that
names two runs when both are. Otherwise errata
skips it and prints a line naming the check, its scope and the gap, such as
"skipped pinned-image (live): no installed plugin provides read:
errata-ext-kubernetes is not installed; install it with errata plugin
install kubernetes". A program check
runs with the repository root as its working directory. When two or more
program or generated checks that last took a second or more can run at
once, each runs in a copy of the repository of its own, made in the user's
cache with the working tree's changes and ignored files on it, so nothing
one writes reaches the repository or another check; in_place: true keeps a
check in the repository. A repository whose ignored files hold more than
32 MiB runs every check in place.

errata check never applies anything. Outside the user's cache it writes no
file but the ones --output names; in the cache it keeps the copies while
they run and how long each check took. It prints the report whatever the
run found.

Flags
  --root DIR (default .)
      The repository root. Checks run with it, or a copy of it, as their
      working directory, and errata reads <root>/errata.yaml unless
      --config names a file.
  --config FILE, -c FILE (default <root>/errata.yaml)
      The config file. A relative FILE is read from the working directory,
      not from --root, as a shell redirect is. --root still sets where the
      checks run, so --root repo --config ci/errata.yaml reads the config
      from ci/ and runs the checks in repo.
  --format NAME, -f NAME (default text)
      What goes to stdout: ` + orList(report.FormatNames()) + `.
  --output FORMAT=PATH, -o FORMAT=PATH (default none, repeatable)
      Also write the report in FORMAT, any name --format takes, to the file
      PATH. --format still picks stdout, so --output junit=errata.xml
      --output sarif=errata.sarif writes both files and prints the text.
  --fail-on-skip (default off)
      A skipped check fails the run with exit code 1, as an unknown does.
  --fail-on-pending (default off)
      A pending rule fails the run with exit code 1, as an unknown does.
  --all-values (default off)
      A false assert prints every value its rule read. Without it, an assert
      that is an all over an extractor prints only the values the all found
      false, and counts the rest.
  --base REV (default detected in CI)
      The diff base: the commit the change under check starts from. A live
      rule judges its reconciler against it.
  --wait-for-reconciler DURATION (default 0s)
      Read the pending live rules again every 10 seconds, for up to
      DURATION, such as 5m, until the reconciler settles them. 0s reads
      once.
  --scope SCOPE (default none, repeatable)
      Run only the checks of SCOPE: repo, live or applied. Without it,
      the checks of every scope run.
  --only ID (default none, repeatable)
      Run only the check ID, and its witnesses. Without it, every check
      runs.

Exit codes
  0  every check that ran found its claim true.
  1  at least one erratum (a claim shown false) or unknown (a check that
     could not evaluate), or, with --fail-on-skip, at least one skip, or,
     with --fail-on-pending, at least one pending rule.
  2  bad flags, a config that does not load, a --scope or --only that
     chooses no check of it, a --base that names no commit the checkout
     has, or an --output file errata cannot write. errata runs no check
     when it exits 2 before the run.

--fail-on-skip
  A CI gate that must not pass on checks that never ran, such as live
  checks in a job with no cluster, runs errata check --fail-on-skip. A skip
  then fails the run as an unknown does: exit code 1, and no erratum, since
  the check showed no claim false. It stays a skip, with its gap under the
  coverage line, and every format marks it as a failure. The text coverage
  line ends "A skip fails this run.", JUnit writes the skip as an <error>
  whose message is "skipped: " and the gap, and SARIF writes its
  notification at level error and sets executionSuccessful to false.

--scope and --only
  One config holds every check, and --scope and --only run part of it. A
  CI job with no credentials runs errata check --scope repo
  --fail-on-skip, and a job that reaches the cluster runs the live checks
  with errata check --scope live --fail-on-skip. --only runs the checks it
  names, each with its witnesses, for work on one rule. Both flags
  repeat, and a check runs when it is of a scope --scope names and has an
  id --only names, each when the flag is given.
  A check the flags leave out is not run and not skipped: --fail-on-skip
  does not count it, and required is not held against it, since the
  config still holds it. The text coverage line counts such checks after
  the skips and names the flags, as "Coverage: ran 3, skipped 0, not
  selected 2 by --scope repo.", and a line under it names them for each
  scope, as "not selected (live): pinned-image, synced". SARIF names them
  in a note, and JUnit holds only the checks that ran and names the
  selection in its properties.
  These exit 2 before any check runs, naming what the config holds: a
  scope that is no scope, a scope no check of the config is of, an id no
  check has, and an id whose check --scope leaves out.

--fail-on-pending
  A live rule is pending when the live system differs from the files and
  the reconciler that applies the object, such as Argo CD, has not settled
  it yet: it has not applied the checked commit, or it will repair the
  change. A rule that is false on the values the reconciler has settled
  stays false. A pending rule is no erratum and passes the run. The text
  report prints it as PENDING with the reconciler's state, and the counts
  add "1 pending". JUnit writes it as a <skipped> whose message starts
  "pending: ", and SARIF as a result at level note whose properties hold
  verdict: pending. A deploy job that must not pass until the live system
  matches the files runs errata check --fail-on-skip --fail-on-pending. A
  pending rule then fails the run with exit code 1, the coverage line ends
  "A pending rule fails this run.", JUnit writes it as an <error> and SARIF
  writes its result at level error.

--base
  REV is a revision git rev-parse reads as one commit, such as a sha, a
  tag, origin/main or :/text. Without --base, errata takes the base from
  the CI system it runs in, and reads no other variable than these, in
  this order. In a GitLab merge request pipeline,
  CI_MERGE_REQUEST_PIPELINE_BASE_SHA, else
  CI_MERGE_REQUEST_TARGET_BRANCH_SHA, the commit a merged results
  pipeline or a merge train merges the change onto, else
  CI_MERGE_REQUEST_DIFF_BASE_SHA when CI_MERGE_REQUEST_EVENT_TYPE is
  neither merged_result nor merge_train. In GitHub Actions, the base sha
  in the payload at GITHUB_EVENT_PATH when GITHUB_EVENT_NAME is
  pull_request, pull_request_review, pull_request_review_comment or
  merge_group. In a Jenkins build of a change, CHANGE_TARGET, a branch,
  which errata reads as origin's copy of it, refs/remotes/origin/<branch>.
  The first that names a base decides.
  errata check prints the base and its source on stderr, such as "errata:
  diff base 1a2b... from CHANGE_TARGET (refs/remotes/origin/main)". A base
  the checkout does not have, as a shallow clone often does not, is never
  replaced by another commit: errata names the fetch that brings it. A
  base given with --base that names no commit here, or names a range or a
  tree, exits 2. A missing base that errata detected leaves the run
  without one, and the checks run.

--wait-for-reconciler
  A CI job that checks the live system right after a push races the
  reconciler: Argo CD may not have applied the checked commit yet, so a
  rule is pending. With --wait-for-reconciler errata reads the objects of
  each pending rule again every 10 seconds, through the plugin, until no
  rule is pending or DURATION runs out. On stderr it prints the interval
  and the bound once, and each reconciler it waits on with the checked
  commit once, such as "errata: waiting on Application argocd/web for the
  checked commit 1a2b... (HEAD)". It reads again a pending rule, and a
  rule that is unknown only until a reconciler compares the checked
  commit, such as the orphans of an Application that compared an
  ancestor of it; such a rule stays unknown when DURATION runs out. Any
  other rule that turns true, false or unknown during the wait keeps that
  verdict: a read the API server fails in the middle of the wait leaves
  the rule unknown, which fails the run. A read again that gives a skip,
  because the cluster is not reached or the reconciler now runs a later
  commit, leaves the rule pending, and its message says what the read
  found; a rule whose reconciler moved past the checked commit stays
  pending until DURATION runs out. A rule still pending when DURATION
  runs out stays pending, and --fail-on-pending decides whether it fails
  the run. A round of reads in progress when DURATION runs out ends
  first, so the wait can run past DURATION by one round: the time it
  takes to read every pending rule once more, where each read of a
  plugin stops at 60 seconds. The first read again comes 10 seconds
  after the first read, so a DURATION under 10 seconds reads nothing
  again. Without the flag errata reads once, so a local run never waits.

--all-values
  An assert such as addresses.all(a, a.endsWith('@example.com')), or
  by_file(fences).all(f, ...), is false because of some of its members. The
  message of such an assert, when false, shows the values of those members,
  each with its file and line: a value of addresses, or every value of the
  rule in a file of by_file(fences). A line then counts the values it left
  out. --all-values adds every value of the rule after them, which is what
  any other false assert shows. The verdicts are the same either way.

--output
  The exit code and each format's content are the same as without it, and
  errata writes every file whatever the run found. PATH is relative to the
  working directory, as a redirect's is. errata writes each file to a
  temporary file in its directory and renames it into place, so PATH holds
  the old file or the whole report, never part of one. A run that is
  killed leaves its temporary file, .<name>.<random>.tmp, beside PATH. A new
  file's mode is 0666 less the umask, and a file that is there keeps its
  mode.

  These exit 2 before any check runs: a value without =, a format errata
  does not know, a PATH another --output names, a PATH that is the config,
  and a file errata cannot create. An output is the config when it is the
  file the config was read from, through the config's symbolic links or a
  hard link. An output that is itself a symbolic link to the config is
  replaced, and the config is left alone. A file errata cannot write after
  the run exits 2 too, in place of 1, and errata still prints the report
  and writes every other file.

Control characters
  The text report writes every control character a file or a program's
  output holds, such as ESC or CR, as its escape (\x1b, \r), and every byte
  that is not UTF-8 as \xNN; it drops a CR before a newline. The direction
  controls (U+061C, U+200E, U+200F, U+202A to U+202E and U+2066 to U+2069)
  and the separators U+2028 and U+2029 are escapes too (\u202e). An error
  on stderr, which can quote the config, takes the same escapes. No file in
  the repository can clear the terminal, overwrite a line, reorder one or
  set a link in it. JUnit and SARIF write DEL, the C1 controls and the
  direction controls as character references (&#x9B;) in JUnit and as JSON
  escapes (\u009b) in SARIF, and a reader gets the text back as it was.`
}

const checkExample = `  # Check the repository in the working directory.
  errata check

  # Check another checkout, with a config kept outside it.
  errata check --root ../infra --config infra-errata.yaml

  # In CI: print the text report, keep JUnit for the test report, and
  # fail on a check that was skipped.
  errata check --output junit=errata.xml --fail-on-skip

  # In a deploy job: fail until the live system matches the files.
  errata check --fail-on-skip --fail-on-pending

  # Right after a push: give Argo CD up to 5 minutes to apply the commit.
  errata check --fail-on-pending --wait-for-reconciler 5m

  # SARIF on stdout, for GitHub code scanning.
  errata check -f sarif > errata.sarif

  # Print every value a false assert read, not only those its all found
  # false.
  errata check --all-values

  # Name the diff base, rather than take the one CI names.
  errata check --base origin/main

  # In a job with no cluster: run the repo checks of a config that also
  # holds live ones.
  errata check --scope repo --fail-on-skip

  # Run one check and its witnesses while working on it.
  errata check --only version-agrees`

func listLong() string {
	return `Print every check the config holds, as errata check loads it, with the
values errata check would run it with and the defaults filled in. A program
that needs to know what errata will run reads errata list --format json
instead of parsing errata.yaml itself.

errata list runs nothing and reads none of the files the checks name. It
reads the config with the loader errata check uses, so a config that check
refuses, list refuses with the same message.

Flags
  --root DIR (default .)
      The repository root. errata reads <root>/errata.yaml unless --config
      names a file.
  --config FILE, -c FILE (default <root>/errata.yaml)
      The config file. A relative FILE is read from the working directory,
      not from --root.
  --format NAME, -f NAME (default text)
      What goes to stdout: ` + orList(report.ListFormatNames()) + `.
  --scope SCOPE (default none, repeatable)
      List only the checks of SCOPE: repo, live or applied. Without it,
      the checks of every scope are listed.
  --only ID (default none, repeatable)
      List only the check ID. Without it, every check is listed.

--scope and --only choose the checks errata check runs with the same
flags, refused in the same cases. The listing then holds those checks, its
required list only their ids, and it counts and names the checks the flags
leave out; the JSON names them under not_selected.

Exit codes
  0  the config loaded, and errata printed its checks.
  2  bad flags, a config that does not load, or a --scope or --only that
     chooses no check of it.

Control characters
  The text format writes control characters, bytes that are not UTF-8 and
  the direction controls as escapes, as the text report of errata check
  does. The JSON writes DEL, the C1 controls and the direction controls as
  JSON escapes (\u009b), and a reader gets the text back as it was.`
}

const listExample = `  # The checks in <root>/errata.yaml, as text.
  errata list

  # The checks of another config, as JSON for a program.
  errata list --root ../infra -c infra-errata.yaml --format json

  # The checks errata check --scope live would run.
  errata list --scope live

  # One check as JSON, to read the values errata resolved for it.
  errata list --only version-agrees --format json`

const pluginLong = `Install the plugins a repository's checks read. A plugin is a program that
reads one more kind of file for errata, such as CSV. errata installs one
from errata's own GitHub releases, checks it against the checksums its
release published, and pins it in errata.lock; every run checks the plugin
against the lock before it starts it, and a run never downloads anything.
errata plugin sudo records in the lock the paths a provider reads as root,
and errata plugin record writes a live rule's replies into a witness.

errata plugin with no command prints this help.

Exit codes
  0  errata printed the help.
  2  a command or a flag errata does not know.`

const pluginExample = `  # Install the CSV plugin and pin it in errata.lock.
  errata plugin install csv

  # In CI, install every plugin errata.lock pins.
  errata plugin install`

const pluginInstallLong = `Install plugins into the user's cache and pin them in errata.lock.

errata plugin install csv downloads errata-ext-csv for this system from
errata's releases, tagged errata-ext-csv/v<version>, and checks it against
errata-ext-csv_checksums.txt of the same release. It sends the build the
plugin protocol's describe request, as a run does, keeps it in the cache
under its sha256, and writes the version and the sha256 of every platform's
build into errata.lock. Commit the lock. csv@0.1.0 names a version; without
one errata installs the version the lock pins, else the newest release that
is neither a draft nor a prerelease.

With no name, errata installs every plugin the lock pins, at the pinned
version: what a CI job runs before errata check. A plugin the lock pins from
a file cannot be fetched again, and errata stops on it unless the cache or
the vendored directory holds it.

Once a version is in the lock, errata refuses a release or a mirror that
serves other bytes, and never rewrites the pin: delete the plugin's lines
from errata.lock to pin it anew. errata writes errata.lock last, and only
when every plugin installed, in its own form: it keeps the comment lines at
the top of the file and drops every other comment. A failed install leaves
the lock as it was, at most files in the cache no lock pins, and in
.errata/plugins whole files git status shows. Every download is at most
256 MiB, and one fails when its server sends no answer within 30 s, or
nothing for 60 s while errata reads the body.

A run looks for plugins in .errata/plugins alone once the repository has
it, so while it is there every install vendors what it installs, as
--vendor does, and says so.

A provider plugin, which a live or applied check names, names in its
describe reply the variables of errata's environment its read and predict
requests get, such as KUBECONFIG. errata prints them, with the ones its
last pin did not record, and records them in errata.lock, so review of the
lock shows a release that asks for more. A run refuses a build that names
one the lock does not record; an install of it records it.

errata names no plugin it does not install from errata's releases. A plugin
from elsewhere comes from a file, or from an https URL with the sha256 you
give, which errata checks before it keeps the file; errata vouches only
that the bytes match. The first install of a URL is for this platform, and
names the plugin's version; --platform then adds another platform's build,
which errata checks and does not run.

Flags
  --root DIR (default .)
      The repository root, which holds errata.lock and .errata/plugins.
  --source URL (default $ERRATA_PLUGIN_SOURCE, else errata's releases)
      A mirror of errata's releases: https://<host>/<path>, or a directory
      as file:///<path>, holding each release's assets under its tag, such
      as errata-ext-csv/v0.1.0/. A mirror has no API, so name a version or
      pin one.
  --trust-source (default off)
      Pin a version the lock does not pin yet through --source or
      $ERRATA_PLUGIN_SOURCE. Without it errata refuses, since the mirror
      would serve the checksums file too and so choose the pin. Pin each
      version once from errata's releases instead, where you can.
  --vendor (default off, on when .errata/plugins exists)
      Also write every platform's build the lock pins, the release's notices
      file and errata's LICENSE into .errata/plugins, so CI with no network
      runs from the commit. errata never writes over a file there, and
      leaves a LICENSE or notices file that differs, saying so.
  --file PATH (default none)
      Install the build at PATH, named errata-ext-<name>, for this platform,
      and pin it as a file.
  --url URL (default none)
      Install the build at the https URL, checked against --sha256, and pin
      it with its URL.
  --sha256 HEX (default none)
      The sha256 of the build at --url, as 64 hex digits.
  --platform OS/ARCH (default the platform errata runs on)
      The platform the build at --url is for, such as darwin/arm64. Another
      platform than this one names the plugin, which the lock pins from a
      URL already.
  --replace (default off)
      Let --file or --url take the place of a release the lock pins.

Environment
  ERRATA_PLUGIN_SOURCE  the plugin source, when --source is not given.
  GITHUB_TOKEN          sent to api.github.com alone, when errata looks up
                        the newest release; never to a mirror or a URL.

Exit codes
  0  every plugin is installed, and errata.lock pins it.
  2  bad flags, or a plugin errata did not install; the lock is unchanged.`

const pluginSudoLong = `Record in errata.lock the paths the config reads as root.

A live entry asks its provider to read a file as root with sudo: true
beside file, as the baremetal plugin reads it through sudo -n -u root
cat, or to run one fixed command as root, as it runs a tool read's
command through sudo -n -u root; the lock records such a command by its
words. A run refuses such an entry while errata.lock does not record its
path for the provider, so a change to the config that widens what is read
as root changes the lock too, and its review shows it.

errata plugin sudo loads the config and sets the paths errata.lock
records for each provider to the ones its plugin declares its entries
read as root: it adds each new one, drops each that no entry reads any
longer, and prints both. Given --config more than once, it records the
paths of all the configs together, so a repository that runs errata over
two configs keeps both sets. It asks each provider plugin the config
names which paths its reads read as root (protocol 4's spec request), so
the plugins must be installed; it fetches nothing. Commit the lock. A
provider the lock does not pin, one not installed, and one that speaks
protocol 2 or 3 are refused; install a release that speaks 4 first.

With --check it changes nothing, and fails naming each path an entry
reads as root that the lock does not record, and each the lock records
that no entry reads. Run it in CI after errata plugin install and beside
errata check, with the same --config flags: a lock that has drifted from
the config in either direction then fails the pipeline, and a path
dropped from the config cannot come back later with no change to the
lock.

errata plugin install never records these paths, so a CI job that
installs the plugins before a run cannot widen them.

Flags
  --root DIR (default .)
      The repository root, which holds errata.lock.
  --config FILE, -c FILE (default none)
      A config whose live entries errata reads; give it once for each
      config errata runs over. With none, errata reads <root>/errata.yaml.
  --check (default off)
      Change nothing, and exit 1 naming each difference when errata.lock
      does not record exactly the paths the configs read as root.

Exit codes
  0  errata.lock records every path the configs read as root, and no
     other, or now does.
  1  with --check, errata.lock and the configs differ; each difference is
     named and the lock is unchanged.
  2  bad flags, a config that does not load (one with an object a plugin
     refuses among them), a provider plugin errata cannot ask, or a
     provider the lock does not pin; the lock is unchanged.`

const pluginRecordLong = `Record a live rule's replies into the fixture of a witness.

A witness of a live rule reads, in place of its provider, the replies its
fixture records: below .errata/witness/<name>/_live/<provider>/<entry>/,
each file of the reply the provider sends the live entry <entry> at the
path the provider gives it, or the empty file <entry>.none beside it for
a reply of no file. errata check then runs the witness with no plugin
asked to read and no system reached.

errata plugin record runs the rule <check-id> once against the live
system, with its plugin installed and its credentials, and writes the
reply each of its live entries read into the fixture of --witness. It
replaces what the fixture recorded for those entries and leaves its other
files. Unedited, the fixture holds the live system as it is, so plant in
the replies the break the rule must report false on, and copy beside them
the files of the repository the rule reads.

A fixture is committed, and a reply holds what the system held: review it
before you commit. errata refuses to record a Kubernetes Secret, whose
data would be committed with it. An entry with pinned or orphans reads
more than one reply and cannot be recorded. A rule that is skipped or
unknown on the live system records nothing.

Flags
  --root DIR (default .)
      The repository root, which holds .errata/witness.
  --config FILE, -c FILE (default <root>/errata.yaml)
      The config that holds the rule.
  --witness NAME (default none)
      The witness, whose fixture is .errata/witness/NAME; required.

Exit codes
  0  errata wrote the replies and printed each file.
  2  bad flags, a config that does not load, no live rule of that id, a
     rule skipped or unknown on the live system, or a reply errata
     refuses to write, such as a Secret or a symlink on the way into the
     fixture; nothing is written. A write that fails part way leaves the
     entries before it recorded anew, the one it failed on cleared or part
     written, and the rest as they were.`

const pluginRecordExample = `  # Record what the rule replicas-match reads into the witness drift.
  errata plugin record replicas-match --witness drift

  # Then plant the break in the reply, and commit the fixture.
  git add .errata/witness/drift

  # Record a rule of another config, in another repository.
  errata plugin record nas-arc --witness arc-drifts --root ../infra \
    --config ../infra/hosts.yaml`

const pluginSudoExample = `  # Record the paths the config reads as root, then commit the lock.
  errata plugin sudo

  # Record the paths of two configs together, in another repository.
  errata plugin sudo --root ../infra \
    --config ../infra/errata.yaml --config ../infra/hosts.yaml

  # In CI: fail when the lock and the configs differ.
  errata plugin sudo --check --config errata.yaml --config hosts.yaml`

const pluginInstallExample = `  # Install the newest CSV plugin, or the version errata.lock pins.
  errata plugin install csv

  # Install every plugin errata.lock pins, and commit them for CI.
  errata plugin install --vendor

  # Install a pinned version from a mirror; pin a new one from it.
  errata plugin install csv --source file:///srv/errata-plugins
  errata plugin install csv@0.2.0 --source https://m.example --trust-source

  # Install a build of your own, in place of the release.
  errata plugin install --file ./bin/errata-ext-csv --replace

  # Install a plugin from a URL with its sum, then another platform's.
  errata plugin install --url https://p.example/errata-ext-nginx \
    --sha256 <its sha256>
  errata plugin install nginx --platform darwin/arm64 \
    --url https://p.example/errata-ext-nginx_darwin_arm64 --sha256 <its sha256>

  # Install what another checkout's errata.lock pins.
  errata plugin install --root ../infra`

const versionLong = `Print the version of this errata binary on one line. A release build prints
its tag, such as v0.2.4, and make build prints what git describe gives, such
as v0.2.4-3-g8ade832 three commits after it. Any other build prints the
version Go records in the binary: the module version for go install at a
release, and a pseudo-version, such as v0.2.5-0.20261103212526-8ade832ca96d,
for a build in a git checkout or a go install at a commit, with +dirty when
the checkout has changes. A build without that record prints dev.

errata --version prints the same line. errata version reads no config, and
takes no argument and no flag but --help (-h).

Exit codes
  0  errata printed its version.
  2  an argument, or a flag other than --help.`

const versionExample = `  # The version of the binary on the PATH.
  errata version

  # The version of the image.
  docker run --rm fklement/errata version`

// helpWidth is the terminal width the help fits.
const helpWidth = 80

// wrapFlags is cobra's usage template with the flag tables wrapped to
// helpWidth, since a flag's usage line is longer than a terminal row.
func wrapFlags(tmpl string) string {
	for _, set := range []string{".LocalFlags", ".InheritedFlags"} {
		tmpl = strings.ReplaceAll(tmpl, set+".FlagUsages ", fmt.Sprintf("(%s.FlagUsagesWrapped %d) ", set, helpWidth))
	}
	return tmpl
}

// plainBools makes each bool flag of c and of every command below it,
// --help included, print in the help as --name with no value, as it did
// up to pflag v1.0.10. pflag v1.1.0 writes a bool flag whose value says
// IsBoolFlag as --name[=true|false]; plainBool hides that method, and
// NoOptDefVal "true", which pflag prints nothing for, keeps --name alone
// meaning true. Parsing is the same: --name, --name=false.
func plainBools(c *cobra.Command) {
	c.InitDefaultHelpFlag()
	c.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Value.Type() == "bool" {
			f.Value, f.NoOptDefVal = plainBool{f.Value}, "true"
		}
	})
	for _, sub := range c.Commands() {
		plainBools(sub)
	}
}

// plainBool is a bool flag's value without IsBoolFlag (plainBools).
type plainBool struct{ value pflag.Value }

func (b plainBool) String() string     { return b.value.String() }
func (b plainBool) Set(s string) error { return b.value.Set(s) }
func (b plainBool) Type() string       { return b.value.Type() }

// documentBuiltIns gives the help and completion commands cobra adds the
// same kind of help as errata's own: a Long text with the exit codes, and
// examples. root must hold both, as newRoot makes it.
func documentBuiltIns(root *cobra.Command) {
	for _, c := range root.Commands() {
		switch c.Name() {
		case "help":
			c.Short, c.Long, c.Example = "Print the help of a command", helpLong, helpExample
		case "completion":
			c.Short, c.Long, c.Example = "Print a shell's completion script for errata", completionLong, completionExample
			for _, sh := range c.Commands() {
				if s, ok := shells[sh.Name()]; ok {
					sh.Short, sh.Long, sh.Example = "Print the completion script for "+s.name, s.long(), s.example(sh.Name())
				}
			}
		}
	}
}

const helpLong = `Print the help of a command, as errata <command> --help does. errata help
with no command prints the help of errata, and a path of names, such as
errata help completion bash, names a command below another.

For a name errata does not know, errata help prints "Unknown help topic"
and the usage of errata, and still exits 0.

Exit codes
  0  errata printed help, for a name it does not know too.
  2  a flag other than --help.`

const helpExample = `  # The help of errata check.
  errata help check

  # The help of the bash completion script.
  errata help completion bash`

const completionLong = `Print a script that has a shell complete errata's commands and flags.
errata completion <shell> prints the script for one shell: bash, zsh, fish
or powershell. The script asks errata itself for the completions as you
type, so it follows the binary on the PATH. errata completion with no shell,
or with a name that is no shell, prints this help.

Exit codes
  0  errata printed the help, for a name that is no shell too.
  2  a flag other than --help.`

const completionExample = `  # Complete errata in this bash session.
  source <(errata completion bash)

  # Complete errata in every new fish session.
  errata completion fish > ~/.config/fish/completions/errata.fish`

// shell is the help of one shell's completion command, whose name is its
// key in shells.
type shell struct {
	name, needs, now string
	// short is now as the example writes it, where now with
	// --no-descriptions would pass 80 columns; empty means now.
	short  string
	always []string // each way to install the script for every session
}

var shells = map[string]shell{
	"bash": {
		name:  "bash",
		needs: "The script needs the bash-completion package.",
		now:   "source <(errata completion bash)",
		always: []string{
			"errata completion bash > /etc/bash_completion.d/errata",
			"errata completion bash > $(brew --prefix)/etc/bash_completion.d/errata",
		},
	},
	"zsh": {
		name: "zsh",
		needs: "The script needs completion turned on in zsh. If it is not, run once:\n" +
			"  echo \"autoload -U compinit; compinit\" >> ~/.zshrc",
		now: "source <(errata completion zsh)",
		always: []string{
			"errata completion zsh > \"${fpath[1]}/_errata\"",
			"errata completion zsh > $(brew --prefix)/share/zsh/site-functions/_errata",
		},
	},
	"fish": {
		name:   "fish",
		now:    "errata completion fish | source",
		always: []string{"errata completion fish > ~/.config/fish/completions/errata.fish"},
	},
	"powershell": {
		name:   "PowerShell",
		now:    "errata completion powershell | Out-String | Invoke-Expression",
		short:  "errata completion powershell | Out-String | iex",
		always: []string{"errata completion powershell >> $PROFILE"},
	},
}

func (s shell) long() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Print the completion script for %s on stdout.", s.name)
	if s.needs != "" {
		b.WriteString("\n\n" + s.needs)
	}
	fmt.Fprintf(&b, "\n\nTo complete errata in this session:\n  %s\n", s.now)
	b.WriteString("\nTo complete errata in every new session, run once, and start a new shell:\n")
	for _, a := range s.always {
		b.WriteString("  " + a + "\n")
	}
	if len(s.always) > 1 {
		b.WriteString("The first is for Linux, the second for macOS with Homebrew.\n")
	}
	b.WriteString(`
Flags
  --no-descriptions (default off)
      Complete the names alone, without the line that describes each.

Exit codes
  0  errata printed the script.
  2  an argument, or a flag errata does not know.`)
	return b.String()
}

// example is the help's examples for the shell named cmd.
func (s shell) example(cmd string) string {
	now := s.now
	if s.short != "" {
		now = s.short
	}
	return fmt.Sprintf("  # Complete errata in this %s session, the names alone.\n  %s\n\n"+
		"  # Complete errata in every new session.\n  %s",
		s.name, strings.Replace(now, "completion "+cmd, "completion "+cmd+" --no-descriptions", 1), s.always[0])
}
