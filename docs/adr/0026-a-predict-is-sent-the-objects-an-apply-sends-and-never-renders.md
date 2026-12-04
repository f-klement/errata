# A predict is sent the objects an apply sends, and never renders

[ADR 0023](0023-a-provider-is-a-plugin-that-speaks-protocol-2.md) gave protocol 2 a predict request
whose files are "the objects an apply would send", and left their source to the provider that first
predicts. A reconciler applies objects, never a chart: Argo CD renders a chart or a kustomization and
applies what it rendered, and a repository of plain manifests is applied as it is written. errata's
render request ([ADR 0024](0024-the-kubernetes-plugin-stays-offline-by-guards.md)) is the one that
turns sources into objects, and it runs offline, with no credentials. A predict reaches the cluster
with the variables its plugin names, through the package a read uses
([ADR 0025](0025-the-kubernetes-plugin-reads-a-cluster-through-a-package-render-cannot-link.md)). This record says what a predict is sent, and why the two
requests stay apart.

## What a predict is sent

An entry of the `applied` kind names its files. With no `dir`, those files are manifests, and errata
sends them to the predict as the repository holds them. With `dir`, errata first sends them to the
same plugin's render, as an entry of `rendered` does, and sends the predict the rendered objects, as
YAML documents under the template or resource each came from. The predict's reply holds the objects
the server would store under the same paths, so a value is placed at the file its object came from in
both cases.

A predict request never holds a chart's or a kustomization's sources, and the Kubernetes plugin never
renders in one. Render and predict are two requests, two processes:

- The render runs with protocol 1's environment and the guards of ADR 0024 (no `PATH`, the HTTP proxy
  at a closed port, `lookup` refused), so no credential reaches Helm's or Kustomize's code.
- The predict runs with the variables the plugin names, in `internal/ext/kubernetes/cluster`,
  which links no Helm or Kustomize code, as ADR 0025's read does. A chart's template that would
  reach out cannot run with the kubeconfig in its environment.

## The predict is a dry run under the reconciler's field manager

The Kubernetes plugin sends each object as a server-side apply with `dryRun=All` and `force=true`,
under the field manager its `field_manager` setting names: `argocd-controller` for Argo CD's
application controller, `kustomize-controller` or `helm-controller` for Flux's. The setting is
required and has no default. A default is right only for the users of one reconciler: a Flux user
who kept `argocd-controller` would get a prediction under the wrong manager, in which
kustomize-controller's entry survives the dry run and keeps the fields Flux's next apply removes,
so every value a rule reads from them would be wrong, silently. A predict with no `field_manager`
is refused, naming the three managers, before the cluster is asked. A namespaced object that names
no namespace goes to the one the `namespace` setting names, as a reconciler's destination
namespace is. A chart is applied in the namespace it is rendered for, and Helm's
`.Release.Namespace` defaults to `default`, so a chart that writes it would otherwise send the dry
run to an object the reconciler never touches. With `dir`,
errata tells the render the predict's settings and the predict the render's, and the plugin holds
them to each other: a chart renders for its own `namespace` setting, or the predict's when it names
none; a predict that names none applies in the render's; two that disagree, and a chart with
neither, are refused. A kustomization takes no setting and renders as it is. A namespaced object
with no namespace from either is an error: errata does not guess `default`.

errata itself knows no setting of either. Render and predict settings are the plugin's vocabulary,
which errata passes through as it does every spec (ADR 0023), and which of them say where the
objects go is the plugin's to know: a second provider whose render reads `namespace` in another
sense, or whose predict reads none, is not handed a setting errata copied across. The reply is the
object the API server would store, managed fields included, so the fields another manager keeps are
in view. `force` is what a reconciler's apply does, so the prediction is what the reconciler's apply
would store rather than a conflict.

The prediction is a server-side apply's, so it is exact only for a reconciler that applies server
side: Flux always does, and Argo CD does with `ServerSideApply=true`. Argo CD's default sync is a
client-side apply, a three-way merge against the `kubectl.kubernetes.io/last-applied-configuration`
annotation. It deletes a field the repository dropped, which a server-side apply under the same
manager keeps, and a merge patch replaces a custom resource's list whole where a server-side apply
merges it. Either would give a rule a wrong value. So the plugin refuses, as an error, an object
whose dry run shows a client-side apply: the annotation, or an `Update` entry of the field manager
in `managedFields`. The reply keeps the live copy's metadata, so both are in view without another
read. Both stay on an object after its reconciler switches to server-side apply, so the refusal's
message says to remove them then. An object the cluster does not hold yet shows neither, and its
prediction differs from a client-side create only in that annotation, which a rule reading
`metadata.annotations` would miss.

## What Kubernetes guarantees of a dry run

kube-apiserver holds a request with `dryRun=All` to it for every kind it serves itself, built in
kinds and custom resources alike. Admission is held too: a webhook is called on a dry run only when
its `sideEffects` is `None` or `NoneOnDryRun`, and the request is refused otherwise. A server too
old to honour `dryRun` refuses the request instead, since server-side apply's content type arrived
after dry run. Kubernetes guarantees nothing for a kind an aggregated API server serves, one whose
`APIService` names a service: kube-apiserver proxies the request, and that server's own code decides
whether it honours `dryRun`. So before the patch the plugin reads the kind's
`apiregistration.k8s.io/v1` `APIService`, `<version>.<group>`, with a `GET`, and refuses a kind whose
`APIService` names a service. A read of the `APIService` that fails or is refused is an error too,
never the gap: without it errata cannot vouch for the dry run.

errata never applies anything, on that condition: it sends a dry run only to a kind kube-apiserver
serves itself, and refuses every other kind before any patch. Four things make that a property of
the code rather than a promise:

- The `APIService` read above, before each group and version's first patch.
- The predict connects through ADR 0025's guarded transport with `DryRunOnly`, which refuses,
  before it leaves the process, any request but a `GET` and a `PATCH` whose query asks
  `dryRun=All`, and either one when it upgrades the connection, watches, follows a log or reaches
  past the objects of a resource, as `ReadOnly` refuses a read.
- `TestNoCodePathBuildsAnApplyThatIsNoDryRun` reads the package's source and fails on a call of a
  method that writes, among them net/http's `Post` and a REST client's `Post`, `Put`, `Verb` and
  `Do`; on a `Patch` whose options are not those `dryRun` builds; on options built anywhere else;
  on a `Connect` with another guard than `ReadOnly` or `DryRunOnly`; on a `connect` that is not
  `Connect`'s handing on its guard; and on a client built from a config anywhere but `connect`,
  which wraps the config's transport in the guard.
- `TestEveryRequestOfAPredictIsADryRun` fails if any request the fake API server receives, which
  stores an apply that is no dry run, is not a `PATCH` with `dryRun=All`.

## No cluster, no permission

A predict that cannot reach the cluster at all, or whose credentials the server refuses, replies
with a gap, which skips the rule, as a read does for a live rule (ADR 0025's `check.Unreached`). So
does the authorizer's refusal of the apply: a Status of reason `Forbidden` whose details name the
object's group and resource, with no cause, and whose message says the user cannot patch that
resource, or cannot create it, which an apply of an object the cluster does not hold asks too. Every
other 403 on the apply is an error that keeps the server's message: an admission webhook's denial, a
ValidatingAdmissionPolicy's, Pod Security's, an exceeded quota and a namespace being terminated each
say the reconciler's apply would be refused too, which is what an applied rule most needs to report,
and a skip would hide it. [ADR 0027](0027-an-apply-the-server-refuses-is-an-erratum.md) keeps them
errors, and makes a refusal by kube-apiserver's own validation of a built-in kind, a change to an
immutable field among them, an erratum rather than an error. A predict the server refuses for
another reason, such as an object in a namespace that does not exist, replies with an error too, which
makes the rule unknown: the system was reached, and errata could not tell.

## Considered options

- **Predict renders itself**, sent the chart's sources and the render's settings. One request
  instead of two, and the plugin would run Helm and Kustomize with the kubeconfig in its
  environment, undoing ADR 0024's split of offline from online. Not chosen.
- **Predict takes only manifests**, and a chart is rendered by hand first. Simpler, and a repository
  of charts, the common case, could not use the applied scope. Not chosen.
- **A client-side diff** of the files against a read of the cluster. It misses every default,
  mutation and admission the server applies, which is what a prediction is for. Not chosen.

## Consequences

An applied entry with `dir` costs two plugin requests, a render and a predict. The field manager is a
setting of the entry, since a repository with two reconcilers applies under two managers. A cluster
with no admission for server-side dry runs, such as a webhook without `sideEffects: None`, refuses
the dry run, and the rule is unknown with the server's message.
