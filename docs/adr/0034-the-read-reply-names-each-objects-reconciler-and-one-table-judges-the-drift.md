# The read reply names each object's reconciler, and one table judges the drift

Drift alone is an observation. A live rule that finds the cluster's value differs from the files
does not know whether Argo CD will repair the difference in a minute or whether nobody will.
[ADR 0032](0032-pending-is-a-verdict-for-drift-the-reconciler-has-not-settled.md) added pending for
the first case and left open who says which case it is. This record settles it (owner,
2026-12-05).

## The provider reports the facts, and core judges them

A new protocol 4's read reply gains a member, `reconcilers`. Beside `files`, a read reply may list,
for each file of the reply whose objects a reconciler applies, that reconciler and its facts. A file
it does not name has none. errata's core applies one verdict table to those facts, the same for
every provider, so a provider never decides a verdict, and no config key names a reconciler: a live
rule over an Argo CD managed object gets its verdict from the table as it is. A provider with no
reconciler, such as a host's, names none, and drift there is false.

The facts of one reconciler, as `provider.Reconciler` holds them:

- its kind, namespace and name, such as Application `argocd/web`;
- `unread`, why the plugin could not read the reconciler the object names, such as no permission
  or an Application that is gone, in place of the other facts;
- its sources: each repository it applies, the revision it last applied from there, and the
  revision its last operation ran for;
- whether it syncs on its own, whether it self-heals and whether it prunes;
- the object's own sync status, Synced or OutOfSync;
- the phase of its last operation, such as Succeeded, Failed or Error;
- how often it reconciles, where the plugin can read it.

Protocol 4 is protocol 3 with that member and the spec request below (owner, 2026-12-07). The ticket
first put it in protocol 2's read reply, but every change to a reply is a new version, and errata
decodes a reply strictly: an errata from before the member refuses a reply that holds it, and every
live rule over a tracked object would be unknown, even one whose live value agrees with the files.
errata offers 1 to 4. `errata-ext-kubernetes` speaks 2 and 4, and sends the member only when the two
agree on 4. A plugin that chooses 2 or 3 sends no reconciler, and drift through it stays false, as
it was before this record. errata refuses the member in a reply of protocol 2 or 3.

These facts replace the four the provider interface held for the whole provider
(`ReconcilerModel`, which protocol 2 never carried): a cluster's objects have different
reconcilers, or none, so the facts belong to each object.

errata checks the member as it checks the files: only a read reply holds it, each entry names a
file of the reply that no other entry names, with a kind and a name, and its bytes count toward
`max_bytes` with the files', as Go's `encoding/json` writes them, the member's name included. A
byte of it costs the reply once, so the stdout bound of a reply is what it was.

## Which commit is checked

The checked commit is HEAD of the repository errata runs in, or the diff base when errata has one,
from `--base` or a merge request or pull request pipeline: a merge request's HEAD is a merge commit
no reconciler applies (owner, 2026-12-05). The engine hands the base to every check
(`check.WithBase`). Each pending message and each gap names the commit compared and which of the
two it is, `(HEAD)` or `(the diff base)`.

A reconciler's source is this repository when its repository and one of this repository's remotes
name the same repository as Argo CD compares them: in lower case, without the scheme, user, port,
a trailing `/` or `.git`, and with the `:` of an scp-like address made a `/`. An Application of
several sources (`sources:`) is judged by the source that is this repository; the revisions of its
other sources, a chart's or a values repository's, are not compared (owner, 2026-12-05).

## The verdict table

When the live value agrees with the files, the rule is true, whatever the reconciler's state. When
it differs:

| The object's reconciler | Verdict |
|---|---|
| none | false |
| its last operation ran for the checked commit and ended Failed or Error | false |
| has not applied the checked commit: its applied revision is an ancestor of the checked commit | pending |
| the same, and it may count its last operation, of another commit, as the checked commit's, after that operation failed, or succeeded without self-heal | unknown |
| applied the checked commit, and reports the object Synced | false: a field git does not write, or one the reconciler ignores |
| applied the checked commit, object OutOfSync, and it does not self-heal (or does not sync on its own) | false |
| applied the checked commit, object OutOfSync, and it self-heals | pending |
| the same, and it may count its last operation, of another commit, which failed, as the checked commit's | unknown |
| applied a revision that is neither the checked commit nor an ancestor of it (a later or an unrelated commit) | skipped, the gap names the revision the cluster runs |
| syncs from no repository that is this one | skipped, the gap names the Application and its repository |
| reports no repository for a source, or no revision it applied from this repository | unknown |
| the object names a reconciler the plugin cannot read (no permission, Application gone) | unknown |

The last four rows are the orchestrator's defaults, not the owner's. The failed operation is
tested first (owner, 2026-12-07): a sync of the checked commit that failed leaves the revision the
reconciler applied at an ancestor, and that drift is no one's to repair, so it stays false and
never reads as pending. A failed operation for another commit says nothing of the checked one.

The revision a reconciler applied is the one its newest completed sync applied (owner,
2026-12-07). Argo CD's `status.sync.revision` is not it: that is the revision of the last
comparison, which moves to a new commit at a refresh, before any sync. Read from it, an automated
Application without self-heal would make a run on the new commit false for the minute before Argo
CD syncs it, and a manual Application one commit behind would be false where it is pending. Read
from the history, a manual Application nobody syncs stays pending for as long as it is behind;
`--fail-on-pending` is for a pipeline that wants that to fail. When the newest entry of the history
gives no revision for the source, the revision of the last operation stands in for it if that
operation succeeded as a sync of every resource and no dry run, since it completed a sync; when
neither gives one, the drift is unknown. A
missing revision may be the checked commit or an ancestor of it, and so can never be the skip.

A revision that is no commit sha, or that the checkout does not have, as a shallow clone leaves old
commits out, is not an ancestor, so its row is the skip, and the gap says the checkout lacks it. In
a shallow clone that has both commits but not the history between them, git finds no ancestor, and
the gap says the clone may have cut the history in place of naming a later or an unrelated commit.
Every remote errata names in a gap is printed without its user and password: a CI checkout's remote
holds the job's token, and the gap goes into the JUnit and SARIF reports, which CI keeps. A
repository errata cannot read with git, or a diff base git cannot compare the revision with, makes
the drift unknown, since errata cannot tell which row the reconciler meets.

Pending rests on the reconciler syncing the checked commit on its own. Argo CD v3.7.0 does not
always: its auto-sync skips a revision it has already attempted (`alreadyAttemptedSync` in
`controller/appcontroller.go`), and it compares the last operation's revision with the new one only
when the new one may hold changes. Under the Application annotation
`argocd.argoproj.io/manifest-generate-paths` the repo server answers that, and the commits from the
revision Argo CD last compared to the new one that leave the annotation's paths alone hold none
(`evaluateRevisionChanges` in `controller/state.go`). Argo CD then compares the last operation's
source alone, and takes that operation for the new commit's. An operation that completed with no
`syncResult` counts as attempted whatever its revision. After such an operation failed, or succeeded
without self-heal, auto-sync never syncs again on its own. The plugin reports the fact as
`any_revision`, true for an Application with the annotation set to a path, or whose completed
operation has no `syncResult`, and the two rows of the table above read unknown: errata cannot ask
the repo server whether the paths changed (orchestrator, #340 F14). Before the reconciler has
compared the checked commit it has not decided, so the unknown awaits it, as below.

An unknown that is unknown only until the reconciler compares the checked commit awaits it
(`check.Awaiting`, `Result.Awaits`), as a pending result does: the ancestor row above while
`compared` is an ancestor of the checked commit, and the orphans of an Application that compared an
ancestor (Orphans, below). `errata check --wait-for-reconciler` reads such a rule again, and at the
bound it stays unknown, never pending and never a pass (orchestrator, #340 F4). A rule unknown for
any other reason as well, such as a failed read beside the awaiting one, is final, as every other
unknown is.

The live extractor of a kubernetes entry applies the table to each object it read, and wraps its
values in a `check.Unsettled` whose `Objects` gives each object's drift, pending, skipped or
unknown, and whose `Becomes` is the furthest of them. ADR 0032's machinery does the rest: a false
that the settled values give with the unsettled ones set aside stays false, and only a false the
unsettled values give becomes pending, a skip with the state as its gap, or an unknown.

## A read of several objects

The table judges one object, and a live entry may read several, each with its own reconciler or
none, as `object: {kind: Deployment, namespace: prod}` does in a namespace where Argo CD manages
some objects and not others. Each object meets its own row, and the rule sets aside only the values
of the objects whose row is not false (owner, 2026-12-06 and 2026-12-07: "false now, per object
later", the later part done in the same wave). The live extractor returns a `check.Unsettled` whose
`Objects` holds the drift of each such object by the file of its values. A value at a file it does
not name came from an object no reconciler applies, or one its reconciler will not repair, and it
is never set aside. An object with no reconciler facts is the first row, false, so it stays in the
comparison whatever the others say.

The rule combines the objects' verdicts. An object whose live value agrees with the files decides
nothing, whatever its row. Of the objects that differ:

- any whose row is false makes the rule false;
- else any whose row is unknown makes it unknown;
- else any whose row is skipped makes it a skip;
- else it is pending.

`rule.Run` reaches this by judging the rule again with fewer values set aside each time: every
unsettled value, then only the skipped and pending ones, then only the pending ones. The first of
these that is still false gives false, unknown or a skip, and pending when none is. For an agree,
that is the list above, since taking values out of an agree never makes it false. The same order
decides across the extractors of one rule, so a false rests on the extractors it needs, not on the
furthest drift of every unsettled one: an agree of a pending extractor that differs and an unread
one that agrees is pending.

Read alone, each row of the table means what it did. A read whose every object is unsettled and
differs takes the furthest drift of them, as it did. No rule is false now that was not false
before: the first judgement sets aside every unsettled value, as the old rule set aside a whole
unsettled read, and keeps every settled one, as the old rule kept a read with a settled object.
Two kinds of read change, and this is every read that does:

- A read that holds a settled object was false whenever any of its values differed. It is now
  false only when a settled object's value differs; when every value that differs is an unsettled
  object's, it takes the drift nearest false of those objects. A settled object decides nothing
  when it agrees with the files or has no value at the path. So an object Argo CD has not yet synced
  beside an object no reconciler applies is now pending when the untracked object agrees or has no
  value at the path, and still false when it differs; an unread object that differs beside an
  untracked one that agrees is now unknown, and one of another repository a skip. An object
  Argo CD reports Synced at the checked commit, or one whose sync failed, counts as untracked here.
- A read whose every object is unsettled, and the extractors of one rule, took the furthest drift
  of every unsettled object. An object or extractor further from false than the verdict, that
  agrees or has no value at the path, no longer decides it. A pending object that differs beside
  an unread one that agrees, or that has no value at the path, was unknown and is now pending;
  beside another repository's object that agrees it was a skip and is now pending. An extractor
  that reads a wholly unsettled read is set aside at the drift of what it reads, where it took the
  furthest drift of every unsettled extractor before.

An assert cannot set aside part of a list: CEL can make a variable unknown, not some of its items.
So an assert keeps whole every extractor whose read holds a settled object, which gives the false
it gave before this record, and sets aside a read whose every object is unsettled at its furthest
drift. An extractor that reads the values of an unsettled one is set aside whole with it, unless
that read holds a settled object, since an erratum may then have given its values. Two objects of
one reply file cannot be told apart by their values, so an unsettled object that shares its file
with a settled one is settled with it. Each of these errs toward reporting the false.

The line a pending, skipped or unknown rule prints for each unsettled extractor names its state,
which joins the states of its unsettled objects, each once. It names the verdict's drift when the
extractor's own is further from false, since the objects further from false did not decide it.

## Orphans

An entry with `orphans` reads the objects an Argo CD Application would prune: the entries of its
`status.resources` marked `requiresPruning` (#340). Argo CD writes that list from its last
comparison, against `status.sync.revision`, not from the revision it applied. So `compared`, the
revision of that comparison, gates the list: errata reads it as the checked commit's only when
`compared` is the checked commit. A list of an ancestor is unknown, awaiting the Application, and
one of a commit that is neither the checked commit nor an ancestor is skipped. Neither is ever no
orphans, with or without values. An empty list of another commit cannot be pending either: pending
says the reconciler will settle what errata found, and an empty list found nothing, so a pending
there would pass a rule on a list that may lack the checked commit's orphan.

Three things make an entry with `requiresPruning` something Argo CD never prunes, or make the list
not the checked commit's although `compared` is.

- **Hooks.** Argo CD marks a live hook `requiresPruning`, as it marks every live object no target
  took, but a sync never prunes a hook, and its default delete policy leaves the last run in the
  cluster until the next sync. The plugin leaves out an entry marked `hook`; read as an orphan, a
  PreSync Job would make the rule false on every run.
- **A spec the list is not of.** The list is of the spec in `status.sync.comparedTo`. A commit that
  moves an Application's `path`, in an app of apps, can reach it as a refresh at the new commit
  while it still compares the old spec. Argo CD compares again when `spec.source`, `spec.sources`
  or `spec.destination` differs from `comparedTo`, and until then the plugin replies with an error,
  so the rule is unknown. It compares each side without its zero values, since Argo CD compares
  typed structs and writes `comparedTo` without its empty fields.
- **An auto-sync that never runs.** An orphan is pending only when its Application is automated,
  prunes, applied an ancestor of the checked commit, and its auto-sync will run: the Application
  reports `OutOfSync`, since Argo CD syncs on its own only then, and either
  `automated.allowEmpty` is true or one entry of `status.resources` does not require pruning, since
  otherwise Argo CD refuses a sync that would delete all it tracks. A `Prune=false` or
  `Prune=confirm` keeps the orphan: the first `Prune=` option of its annotation, or else the first
  of the Application's `spec.syncPolicy.syncOptions`, which Argo CD gives each auto-sync. Each of
  these is false, an erratum, since nothing prunes the orphan on its own.

An orphan still in the cluster after its Application applied the checked commit meets the row of
drift there, `atChecked`: pending while the Application reports `OutOfSync` and self heals, and
false otherwise (owner, #340 Q1). Argo CD's self heal syncs a revision it already synced again,
with `prune` from the Application's policy and every resource that is not `Synced`, the orphan
among them. A manual sync without prune, or a sync of chosen resources, leaves such an orphan, and
the next self heal prunes it. The auto-sync conditions above hold for that sync too.

## Argo CD

`errata-ext-kubernetes` reads Argo CD. It finds an object's Application by its tracking annotation,
`argocd.argoproj.io/tracking-id`, which Argo CD v3 writes by default, as
`<app>:<group>/<kind>:<namespace>/<name>`, when the annotation names the object itself; an
annotation that names another object was copied and names nothing. Otherwise it reads the label
`app.kubernetes.io/instance`, which Argo CD v2 wrote by default. Either names the app as
`<namespace>_<name>`, or a name alone for an app in Argo CD's own namespace, which the plugin finds
by listing the Applications of that name in every namespace. An Application the label names counts
as the object's reconciler only when it lists the object among its `status.resources` (group,
kind, namespace and name); of two Applications of one bare name, the one that lists the object is
its reconciler, whichever mark names it (owner, 2026-12-07). Nobody writes the model in the config.

From the Application it reads `spec.source` or `spec.sources`, the newest entry of `status.history`
with its `revision` or `revisions`, `status.operationState.syncResult.revision` or `revisions`,
`spec.syncPolicy.automated` with its `selfHeal`, `prune` and `enabled`, the object's entry in
`status.resources`, `status.operationState.phase`, and for `any_revision` the annotation
`argocd.argoproj.io/manifest-generate-paths` and whether `status.operationState.syncResult` is
there. It reads each Application once a read. Argo CD's reconcile interval is a setting of its
controller, not of the Application, so the plugin leaves the interval out.

`app.kubernetes.io/instance` is also the label Helm charts write with the release's name. So the
plugin treats the two marks differently when it cannot find the Application. An Application the
annotation names that the cluster does not hold, or a cluster that serves no Application kind, as
when Argo CD runs in another cluster, is a reconciler the plugin cannot read: unknown. One the label
alone names that the cluster does not hold, or that does not list the object, is no reconciler: the
object is likely a Helm release's, and its drift is false (owner, 2026-12-07). Without the listing,
a Helm release `grafana` installed by hand beside an Argo CD Application `grafana` that deploys
elsewhere would take that Application's revision, and its real drift could read as pending. An
Application either names that the plugin may not read is unknown.

Flux reports the same facts, through the Kustomization that applies an object or its HelmRelease
([ADR 0035](0035-flux-reports-the-facts-of-the-reconciler-model-through-its-kustomization.md)).

## Protocol 4 also asks a provider at load

Protocol 4 adds one request beside the member: `spec`, which errata sends at load to each provider
plugin of protocol 4 that provides read, carrying each `live` entry that reads the provider's own
object, with the reader that reads the reply ([The spec
request](../plugin-protocol.md#the-spec-request)). The owner chose this on #24 (decision a), and
the note on #342 gives the root paths.

- A read request carries no reader, so only a request at load can refuse a reader that does not
  fit the object, such as `exists` over a file's bytes. A refusal is a config error. The read
  refuses the same objects again before it runs.
- A request that fails, or a reply errata refuses, leaves every entry it carried unknown, never
  taken, and errata reads none of their objects.
- `root` in each result declares the paths the read reads as root, which `errata.lock` records and
  a run checks against the lock.
- The own object form of `live` came with protocol 4, and no release offered it below 4, so an
  entry whose provider speaks 2 or 3 does not load: such a plugin could not be asked, and no lock
  could record what it reads as root.

## Considered options

- **The provider decides the verdict.** Every provider would write the table again, and two would
  disagree on the same facts. Not chosen (owner, 2026-12-05).
- **The config names the reconciler.** A rule writer would restate what the cluster already holds,
  and the statement goes stale when an Application moves. Not chosen (owner, 2026-12-05).
- **A provider-wide model** (`Reconciler()` on the provider). Objects of one cluster have different
  reconcilers. Removed.
- **The facts inside each object's data,** as `errata/not-literal` marks a rendered object. A rule
  would read them as the object's own fields. Not chosen.
- **A read of several objects is pending when any object is.** It hides an erratum behind another
  object's sync. Not chosen.
- **A read of several objects is false when any object is false by the table.** It is what this
  record first held (owner, 2026-12-07, "for now"). An object no reconciler applies that agrees
  with the files turned every other object's pending drift into an erratum. Replaced in the same
  wave by the per object set aside.

## Consequences

A live rule over an object Argo CD tracks is pending, skipped or unknown where the table says, with
no change to its config. A cluster with no Argo CD, or an object with no tracking, reads as before.
A rule over an object tracked by the annotation of an Application in another cluster is unknown
when it is false; that is the price of not guessing. The label pays a different price there: in a
hub and spoke setup, where an Argo CD in one cluster manages another with label tracking, the
spoke holds no Application, so drift there is false where Argo CD would heal it. A kubeconfig
that may not list `applications.argoproj.io` in a cluster that serves them makes every drifted
object with the label unknown, Helm releases included.

The table judges the kubernetes form of `live`, an entry's `object` selector read through the
provider. The `pinned` form compares a pod's digest and reads pods, which carry no tracking of
their own, so it is not judged by the table yet. Nor is the form that reads a provider's own
object, as `errata-ext-baremetal` reads its host: errata checks the member in that reply and does
not judge it yet, and that plugin reports no reconciler anyway, so its drift is false.
