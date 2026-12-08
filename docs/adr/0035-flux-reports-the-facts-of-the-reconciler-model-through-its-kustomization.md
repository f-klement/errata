# Flux reports the facts of the reconciler model through its Kustomization

[ADR 0034](0034-the-read-reply-names-each-objects-reconciler-and-one-table-judges-the-drift.md)
gave each object of a read its reconciler's facts and one verdict table, with Argo CD as the
first reconciler. Flux is the second (#339). It holds the same facts under other names, so
protocol 4's member is unchanged and no row of the table moves. This record says where
`errata-ext-kubernetes` reads each fact, and why the read of a HelmRelease goes through the
Kustomization that applied it.

## Which Flux object applies an object

kustomize-controller labels each object it applies with `kustomize.toolkit.fluxcd.io/name` and
`/namespace`, and helm-controller labels each object of a release with
`helm.toolkit.fluxcd.io/name` and `/namespace`. The plugin reads the Kustomization or HelmRelease
those labels name, in its stable version: `kustomize.toolkit.fluxcd.io/v1` and
`helm.toolkit.fluxcd.io/v2`. Flux's labels are Flux's own, unlike Argo CD's
`app.kubernetes.io/instance`, which Helm writes too. So a label that names a Flux object the
cluster does not hold, or one the plugin may not read, makes a reconciler the plugin cannot read,
and the drift is unknown. So does a cluster that serves neither kind in that version. A name
without its namespace label, the labels of a Kustomization and a HelmRelease together, or Flux's
labels beside Argo CD's tracking annotation, mean one mark was copied, and the plugin cannot tell
which: unknown too.

Both kinds keep a `status.inventory` of what they applied, as ids
`<namespace>_<name>_<group>_<kind>`, as `ObjMetadata.String` of `fluxcd/cli-utils` writes them: the
name of a `Role`, `ClusterRole`, `RoleBinding` or `ClusterRoleBinding` of
`rbac.authorization.k8s.io` has each `:` written `__`, so the ClusterRole `system:metrics-server`
is listed as `_system__metrics-server_rbac.authorization.k8s.io_ClusterRole`. An owner whose inventory does not list the object is not its
reconciler, so its drift is false: an object git dropped under `prune: false` keeps its labels and
Flux no longer applies it. An owner with no inventory, as one that has never applied, does not say,
and its revision decides. An inventory whose `entries` is no list says nothing either way, and the
owner is a reconciler the plugin cannot read: unknown.

## A Kustomization

| Fact | Where the plugin reads it |
|---|---|
| repository | `spec.sourceRef`, in the Kustomization's namespace when it names none: a `GitRepository`'s `spec.url`. Another kind, an `OCIRepository`, a `Bucket` or an `ExternalArtifact`, may hold an artifact built from any repository, this one included (`flux push artifact`), so it is a source with no repository: unknown, never the skip. So is a `sourceRef` with no kind or name, or a `GitRepository` with no `url`. A `GitRepository` the plugin cannot read makes the Kustomization one it cannot read |
| revision | `status.lastAppliedRevision`, the commit in `<ref>@sha1:<commit>` or `sha1:<commit>` (Flux v2.0 and later, `sha256` for a repository of SHA-256 objects) or `<ref>/<commit>` (before v2.0). An empty or absent field, or any other form, names no commit: `""`, which the table reads as unknown |
| operated | `status.lastAttemptedRevision`, in the same forms |
| phase | the `Ready` condition: `True` is `Succeeded`, `False` is `Failed` whatever its reason (`ReconciliationFailed`, `HealthCheckFailed`, `BuildFailed` and the others), `Unknown` is `Running`, and none is `""` |
| automated | `spec.suspend` is not true, and the object is not marked `kustomize.toolkit.fluxcd.io/reconcile: disabled` |
| self-heal | automated, and the object is not marked `kustomize.toolkit.fluxcd.io/ssa: IfNotPresent` or `Ignore`. Flux applies every object again at each interval, so a hand edit of a field it applies is repaired then |
| prune | `spec.prune`, unless the object is marked `kustomize.toolkit.fluxcd.io/prune: disabled` |
| sync | `OutOfSync` |
| interval | `spec.interval`, in seconds |

Flux reads each mark as a label or an annotation, and so does the plugin.

Flux reports no sync status for an object. The table reads `sync` only once it knows the live value
differs from the files, so the plugin reports `OutOfSync`, as the ticket says: the drift errata
found is the object's status.

A `Ready` of `False` counts as failed whatever its reason. The table asks it only together with
`operated`, the commit Flux last attempted. That is exact for a failed build or apply: the apply
returns before kustomize-controller records the inventory, and nothing of the checked commit
repairs the drift. It is strict for a failed prune or health check. The controller applies,
records the inventory, prunes and only then checks health, and it applies the whole build again at
`retryInterval`, so under `PruneFailed` or `HealthCheckFailed` Flux did apply the checked commit
and repairs a hand edit; the better verdict there would be pending. errata cannot tell whether the
object that failed is the drifted one, and a list of the reasons that still apply would have to
follow Flux's reasons as they change, so it reads every failure strictly: false fails the run, and
no drift passes. A `DependencyNotReady` attempts nothing, so `lastAttemptedRevision` stays at the
last commit Flux tried.

## A HelmRelease

A release's objects come from its spec, the chart and the values it names, and that spec is in
git only through the Kustomization that applies the HelmRelease. A HelmRelease's own status names
chart versions, not commits: helm-controller v2 has no `lastAppliedRevision`, and its
`lastAttemptedRevision` and `status.history` hold the chart version. So the plugin reads the
Kustomization whose labels the HelmRelease object carries, as it reads one for any object, and
takes its repository and revision, with the release's own state on top:

| Fact | Where the plugin reads it |
|---|---|
| repository | the Kustomization's |
| revision | the Kustomization's applied revision, when helm-controller has attempted the current spec (`status.lastAttemptedGeneration` equals `metadata.generation`) and `Ready` is `True`. While the release has not caught up, or after it failed, it runs an older spec of a commit no status names, so the revision is `""`: unknown. So is the revision of a release whose chart is built from a source's files, a `spec.chart.spec.sourceRef` of a `GitRepository` or a `Bucket`, or a `spec.chartRef` of a `HelmChart`: source-controller rebuilds such a chart only when its version changes (`reconcileStrategy` defaults to `ChartVersion`), so a commit that changes its templates alone is never released |
| operated | the Kustomization's applied revision, when the release attempted the current spec; the Kustomization's own `lastAttemptedRevision` when the Kustomization failed |
| phase | the HelmRelease's `Ready`, as for a Kustomization (`InstallFailed`, `UpgradeFailed` and the rest are `Failed`); `Failed` when the Kustomization failed |
| automated | neither the HelmRelease nor its Kustomization is suspended |
| self-heal | automated, `spec.driftDetection.mode` is `enabled` with no `ignore` rule, and the object is not marked `helm.toolkit.fluxcd.io/driftDetection: disabled`. helm-controller repairs no drift otherwise; an ignore rule may name the very field, which the plugin does not match, so it reads one as no self-heal |
| prune | true: a Helm upgrade deletes what the chart no longer renders |
| sync | `OutOfSync` |
| interval | the HelmRelease's `spec.interval`, in seconds |

A HelmRelease no Kustomization's labels mark, as one applied by hand, comes from no commit the
plugin can name, and is a reconciler it cannot read: unknown. So is one its Kustomization does not
list or the plugin cannot read.

## Which `${...}` Flux substitutes

A Kustomization with `spec.postBuild` replaces each `${name}`, and `${name:=default}`, in the
objects its build writes, where the name matches `^[_[:alpha:]][_[:alpha:][:digit:]]*$`, when
`substitute` or `substituteFrom` sets a variable or `substituteStrategy` is `Always`. `$${name}` is
the escape that writes `${name}`, so the file's text is not what the cluster holds there either.
An object marked `kustomize.toolkit.fluxcd.io/substitute: disabled` is left alone. That is the
decision #339 owed (owner's note of 2026-12-06).

The scope is the repository, not the Kustomization's `spec.path`. A build reaches files outside its
path (`resources: [../base]`), and Flux substitutes in the build's output, so a test on the path
misses every shared base; and a reader of one file cannot tell which builds reach it without reading
every kustomization file. So `core/gitopsres` scans the YAML files git tracks once a run
(`Substitutes`), and where one holds a Flux Kustomization whose `postBuild` substitutes, the `k8s`
reader, the `kustomize` reader and the `rendered` and `applied` kinds mark a value that holds a
`${name}` not literal: unknown by default, left out under `skip_not_literal`. The `k8s` reader and
the render path leave an object marked `substitute: disabled` literal; the `kustomize` reader marks
regardless, which errs toward not literal. A Kustomization file that does not parse, an
`apiVersion`, `kind`, `spec` or `postBuild` the file only computes, a file the scan cannot read (one
over the size a read allows, or one git tracks that the working tree lacks), and a root whose files
git's index cannot list each count as substituting, since nothing reads as no `postBuild` for want
of a read. None of them is an error: the scope is the repository, so an error would refuse a rule
over a file it never reads. Marking by repository errs toward not literal, and neither direction
passes a value the cluster does not hold. The `gitops` reader keeps marking every `${name}` in a
Flux object, since a Flux object is itself applied by a Kustomization.

A repository whose Kustomizations live in another repository, a fleet repository that points its
source at this one, has no `postBuild` here to find. Its `${name}` values stay literal unless the
config's top level `flux: {substitutes: true}` says Flux substitutes there: then the readers above
mark every `${name}` with no scan, honouring `substitute: disabled` where they do without the key.
`substitutes` is a bool as the loader reads `in_place`, so `yes` is true, and a quoted string or a
number does not load. Unlike `in_place`, `null` does not load either, since it would turn the key
off with the key still in the file. The key states a fact of the fleet that the repository cannot
show; without it the scan decides as above (owner's note on #339 of 2026-12-08).

## Considered options

- **Say Flux substitutes with a key on each rule** rather than the top level `flux.substitutes`.
  Whether Flux substitutes is a fact of the repository, not of a rule, and a rule added later
  without the key would read a `${name}` as literal. Not chosen.
- **Read the HelmRelease's own revision.** helm-controller v2 reports chart versions, and with
  `reconcileStrategy: Revision` a version suffix of a short digest, never a commit errata can place.
  Not chosen.
- **Read the commit of the chart's `GitRepository`** (the `HelmChart`'s
  `status.observedSourceArtifactRevision`). It covers a chart kept in this repository but not the
  values, which are in the HelmRelease's spec, and a chart from a Helm repository not at all. Not
  chosen. A release whose chart is built from a `GitRepository`, a `Bucket` or a `HelmChart` reports
  no revision, which is unknown: read at the Kustomization's commit, a commit that changes the
  chart's templates without its version would read pending with drift detection on, a pending
  that never settles, since helm-controller compares the cluster to the release it made from the
  old templates.
- **Read an `OCIRepository`'s origin.** An artifact pushed with `flux push artifact --source`
  carries the repository in `status.artifact.metadata["org.opencontainers.image.source"]`, and the
  Kustomization records its commit as `status.lastAppliedOriginRevision`. Not chosen for now: a
  source of another kind is unknown, which never passes a drift the table cannot place.
- **Report `Synced` for an object Flux does not repair** (an ssa `Ignore`) instead of turning
  self-heal off. Both make the drift false; self-heal names the reason. Chosen: self-heal.
- **A missing HelmRelease or Kustomization is no reconciler**, as for Argo CD's label. Flux's labels
  name nothing else, so a missing owner is a fact errata cannot read. Not chosen.

## Consequences

A live rule over an object Flux applies is pending, skipped or unknown where the table says, with
no change to its config. The kubeconfig's user needs to get `kustomizations`, `helmreleases` and
`gitrepositories` in Flux's groups. A cluster on Flux before v2.0's stable versions reads as one
without Flux: unknown for every drifted object Flux's labels mark. An `OCIRepository` built from
this repository with `flux push artifact` is unknown, though Flux records the commit it came from
as `lastAppliedOriginRevision`.
